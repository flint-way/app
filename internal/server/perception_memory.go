package server

// 记忆人格沉淀：从对话/感知抽取偏好与事实 → 待审核候选（复用既有
// memory-candidates 审核流，采纳后进长期记忆）→ 对话时相关性召回进
// 尾注（perception.go recallMemories）。有模型走模型抽取，无模型
// 规则降级；手动添加/纠正/删除走既有 personal memories 接口 +
// 本文件新增的纠正接口。沉淀带来源（session_id 编码 src:*) 与时间。

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
	agent2 "github.com/flint-way/core/agent"
)

// memoryCandidateSource 把来源编码进候选 SessionID 字段（兼容既有表结构）：
// "src:perception" / "src:chat-model" / 真实 session id（规则抽取）。
func memoryCandidateSource(sessionID string) string {
	if strings.HasPrefix(sessionID, "src:") {
		return strings.TrimPrefix(sessionID, "src:")
	}
	return "chat"
}

// addMemoryCandidate 写入待审核记忆候选（与已有记忆/待审核候选去重）。
func (s *Server) addMemoryCandidate(category, content, source string) bool {
	content = strings.TrimSpace(content)
	if content == "" || len([]rune(content)) > 200 || s.assistantDB == nil {
		return false
	}
	if category == "" {
		category = "偏好"
	}
	// 与已沉淀记忆去重。
	s.personalMu.Lock()
	s.loadPersonalLocked()
	for _, m := range s.memories {
		if strings.EqualFold(strings.TrimSpace(m.Content), content) {
			s.personalMu.Unlock()
			return false
		}
	}
	s.personalMu.Unlock()
	// 与待审核候选去重。
	if pending, err := s.assistantDB.ListMemoryCandidates("pending", 50); err == nil {
		for _, c := range pending {
			if strings.EqualFold(strings.TrimSpace(c.Content), content) {
				return false
			}
		}
	}
	cand := store.MemoryCandidate{
		ID:        newPersonalID("mc"),
		Category:  category,
		Content:   content,
		SessionID: "src:" + source,
		Status:    "pending",
		CreatedAt: time.Now().Unix(),
	}
	if err := s.assistantDB.AddMemoryCandidate(cand); err != nil {
		return false
	}
	s.emitWailsEvent("personal:memory_candidate", cand)
	return true
}

// afterChatExtract 每轮对话后异步沉淀记忆候选。仅当用户开启
// 「记忆抽取」且未暂停感知时运行；有模型走模型抽取，无模型规则降级。
// 既有 CaptureMemoryCandidatesAsync 的规则捕获保持不变，去重在
// addMemoryCandidate 内完成，不会重复入队。
func (s *Server) afterChatExtract(req *agent2.RunRequest) {
	if req == nil {
		return
	}
	st := s.perceptionSettings()
	if !st.collecting(st.MemoryExtractEnabled) {
		return
	}
	input := strings.TrimSpace(req.Input)
	// 定时任务/系统提示类长输入不抽取，避免噪声沉淀。
	if input == "" || len([]rune(input)) > 500 {
		return
	}
	go s.extractMemoryCandidates(input)
}

// extractMemoryCandidates 同步抽取（可测）：模型优先，失败/无模型规则降级。
func (s *Server) extractMemoryCandidates(input string) int {
	if comp := s.completer(); comp != nil && comp.Configured() {
		if n := s.extractMemoryCandidatesWithModel(comp, input); n > 0 {
			return n
		}
		// 模型抽取无结果时仍走规则兜底（如「记住：…」显式指令）。
	}
	n := 0
	for _, d := range ExtractMemoryCandidates(input) {
		if s.addMemoryCandidate(d.Category, d.Content, "chat") {
			n++
		}
	}
	return n
}

func (s *Server) extractMemoryCandidatesWithModel(comp modelCompleter, input string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := comp.Complete(ctx,
		"你负责从用户发言中抽取值得长期记住的个人偏好与事实。"+
			"只抽取明确、稳定、可复用的信息（偏好/习惯/身份事实/工作方式），"+
			"不要抽取一次性任务、问题、情绪或敏感信息（密码、证件、财务数字）。"+
			"输出 JSON 数组，每项 {\"category\":\"偏好|事实|工作|生活\",\"content\":\"一句话记忆\"}，"+
			"最多 3 条；没有可抽取内容时输出 []。不要输出 JSON 以外的内容。",
		"用户发言：\n"+input)
	if err != nil {
		return 0
	}
	raw := extractJSON(out)
	if raw == "" {
		return 0
	}
	var items []struct {
		Category string `json:"category"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return 0
	}
	validCat := map[string]bool{"偏好": true, "事实": true, "工作": true, "生活": true}
	n := 0
	for _, it := range items {
		if n >= 3 {
			break
		}
		cat := strings.TrimSpace(it.Category)
		if !validCat[cat] {
			cat = "偏好"
		}
		if s.addMemoryCandidate(cat, it.Content, "chat-model") {
			n++
		}
	}
	return n
}

// handlePersonalMemoryUpdate 纠正一条长期记忆（分类/内容/标签）。
// 纠正后来源标记 manual-correct，更新时间刷新；记忆只进尾注召回，
// 不影响稳定前缀。
func (s *Server) handlePersonalMemoryUpdate(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Category string   `json:"category"`
		Content  string   `json:"content"`
		Tags     []string `json:"tags"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "记忆内容不能为空"})
		return
	}
	s.personalMu.Lock()
	s.loadPersonalLocked()
	for i := range s.memories {
		if s.memories[i].ID != id {
			continue
		}
		if strings.TrimSpace(req.Category) != "" {
			s.memories[i].Category = strings.TrimSpace(req.Category)
		}
		s.memories[i].Content = strings.TrimSpace(req.Content)
		if req.Tags != nil {
			s.memories[i].Tags = req.Tags
		}
		s.memories[i].SourceDetail = "manual-correct"
		s.memories[i].UpdatedAt = time.Now().Format("2006-01-02 15:04")
		mem := s.memories[i]
		if err := s.saveMemoriesLocked(); err != nil {
			s.personalMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存记忆失败: " + err.Error()})
			return
		}
		s.personalMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "memory": mem})
		return
	}
	s.personalMu.Unlock()
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "记忆不存在"})
}
