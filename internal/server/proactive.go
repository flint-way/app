package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
)

// SystemHealthSnapshot 描述本机轻量健康巡检状态。
type SystemHealthSnapshot struct {
	MemUsedPct  float64 `json:"mem_used_pct"`
	DiskFreePct float64 `json:"disk_free_pct"`
	DiskFreeGB  float64 `json:"disk_free_gb"`
	Status      string  `json:"status"` // ok | warn
	Summary     string  `json:"summary"`
	CheckedAt   int64   `json:"checked_at"`
}

// MorningBriefing 聚合每日晨报看板数据。
type MorningBriefing struct {
	Date              string               `json:"date"`
	Nickname          string               `json:"nickname"`
	PendingTodos      int                  `json:"pending_todos"`
	DoneTodos         int                  `json:"done_todos"`
	MemoriesCount     int                  `json:"memories_count"`
	PendingCandidates int                  `json:"pending_candidates"`
	Schedules         int                  `json:"schedules"`
	TopTodos          []PersonalTodo       `json:"top_todos"`
	RecentArchive     string               `json:"recent_archive,omitempty"`
	MailMCPConnected  bool                 `json:"mail_mcp_connected"`
	Health            SystemHealthSnapshot `json:"health"`
}

// MemoryCandidateDraft 表示从对话中抽取的待审核记忆草稿。
type MemoryCandidateDraft struct {
	Category string
	Content  string
}

// ExtractMemoryCandidates 基于零 LLM 成本规则从用户输入中识别可沉淀的长期个人事实与偏好。
func ExtractMemoryCandidates(userMsg string) []MemoryCandidateDraft {
	msg := strings.TrimSpace(userMsg)
	runes := []rune(msg)
	if len(runes) < 6 || len(runes) > 200 {
		return nil
	}
	if strings.HasSuffix(msg, "?") || strings.HasSuffix(msg, "？") {
		return nil
	}

	rules := []struct {
		prefix   string
		category string
	}{
		{"记住：", "偏好"},
		{"记住:", "偏好"},
		{"请记住", "偏好"},
		{"以后请", "偏好"},
		{"我喜欢", "偏好"},
		{"我习惯", "偏好"},
		{"叫我", "事实"},
		{"我的常用目录", "工作"},
		{"默认用", "偏好"},
	}

	var out []MemoryCandidateDraft
	for _, r := range rules {
		if strings.Contains(msg, r.prefix) {
			content := strings.TrimSpace(strings.TrimPrefix(msg, r.prefix))
			if content == "" {
				content = msg
			}
			out = append(out, MemoryCandidateDraft{
				Category: r.category,
				Content:  content,
			})
			break
		}
	}
	return out
}

// CaptureMemoryCandidatesAsync 在后台将对话中的可复用偏好写入待审核记忆队列。
func (s *Server) CaptureMemoryCandidatesAsync(sessionID, userMsg string) {
	if s.assistantDB == nil {
		return
	}
	drafts := ExtractMemoryCandidates(userMsg)
	if len(drafts) == 0 {
		return
	}
	go func() {
		now := time.Now().Unix()
		for _, d := range drafts {
			cand := store.MemoryCandidate{
				ID:        newPersonalID("mc"),
				Category:  d.Category,
				Content:   d.Content,
				SessionID: sessionID,
				Status:    "pending",
				CreatedAt: now,
			}
			if err := s.assistantDB.AddMemoryCandidate(cand); err == nil {
				s.emitWailsEvent("personal:memory_candidate", cand)
			}
		}
	}()
}

// BuildMorningBriefing 汇总今日待办、归档回执、MCP 邮件状态、候选记忆与电脑健康快照。
func (s *Server) BuildMorningBriefing() MorningBriefing {
	s.personalMu.Lock()
	s.loadPersonalLocked()
	nickname := s.profile.Nickname
	memoriesCount := len(s.memories)
	pending, done := 0, 0
	var topTodos []PersonalTodo
	for _, t := range s.todos {
		if t.Status == "done" {
			done++
		} else {
			pending++
			if len(topTodos) < 5 {
				topTodos = append(topTodos, t)
			}
		}
	}
	s.personalMu.Unlock()

	schedules := 0
	if s.sched != nil {
		schedules = len(s.sched.List())
	}

	recentArchive := ""
	s.autoMu.Lock()
	s.loadAutomationLocked()
	if len(s.archiveHistory) > 0 {
		op := s.archiveHistory[0]
		recentArchive = fmt.Sprintf("%s（移动 %d 个文件）", op.RuleName, len(op.Moves))
	}
	s.autoMu.Unlock()

	mailRunning := false
	s.mcpMu.Lock()
	s.loadMCPLocked()
	for _, sp := range s.mcpSpecs {
		if sp.PresetID == "mail-calendar" || sp.PresetID == "calendar-caldav" {
			if rt, ok := s.mcpClients[sp.ID]; ok && rt.status == "running" {
				mailRunning = true
				break
			}
		}
	}
	s.mcpMu.Unlock()

	pendingCandidates := 0
	if s.assistantDB != nil {
		if cands, err := s.assistantDB.ListMemoryCandidates("pending", 50); err == nil {
			pendingCandidates = len(cands)
		}
	}

	return MorningBriefing{
		Date:              time.Now().Format("2006-01-02"),
		Nickname:          nickname,
		PendingTodos:      pending,
		DoneTodos:         done,
		MemoriesCount:     memoriesCount,
		PendingCandidates: pendingCandidates,
		Schedules:         schedules,
		TopTodos:          topTodos,
		RecentArchive:     recentArchive,
		MailMCPConnected:  mailRunning,
		Health:            collectSystemHealth(),
	}
}

// StartProactiveEngine 启动每日开机晨报推送与后台低频系统健康预警。
// 通知投递统一走 core proactive Engine（proactive_engine.go）的门控
// 管线（免打扰/去重/频控 + toast/托盘/桌宠/铃铛），本函数只负责
// 触发时机与 desktop:briefing_ready / desktop:proactive_alert 事件；
// 每日定点晨报另有 Engine 内的 morning-briefing cron 触发源，
// 两者同文案会被 24h 内容去重合并，不会重复打扰。
func (s *Server) StartProactiveEngine(ctx context.Context) {
	go func() {
		lastBriefingDay := ""
		var lastAlertAt time.Time

		// 启动后稍作稳定再触发当天首次晨报
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}

		checkOnce := func() {
			today := time.Now().Format("2006-01-02")
			if today != lastBriefingDay {
				lastBriefingDay = today
				brief := s.BuildMorningBriefing()
				s.emitWailsEvent("desktop:briefing_ready", brief)
				if brief.PendingTodos > 0 || brief.Health.Status == "warn" {
					s.TriggerProactive("cron", "生成今日晨报", "",
						morningBriefingBody(brief), "Flintway 今日晨报", "")
				}
			}

			health := collectSystemHealth()
			if health.Status == "warn" && time.Since(lastAlertAt) >= 30*time.Minute {
				lastAlertAt = time.Now()
				s.emitWailsEvent("desktop:proactive_alert", health)
				s.TriggerProactive("event", "系统健康预警", "",
					health.Summary, "Flintway 系统健康预警", "")
			}
		}

		checkOnce()
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkOnce()
			}
		}
	}()
}

// --- /api/proactive/* HTTP handlers ---

func (s *Server) handleProactiveBriefing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.BuildMorningBriefing())
}

func (s *Server) handleProactiveHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, collectSystemHealth())
}

func (s *Server) handleMemoryCandidatesList(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"candidates": []store.MemoryCandidate{}})
		return
	}
	cands, err := s.assistantDB.ListMemoryCandidates("pending", 30)
	if err != nil {
		writeInternalError(w, "list memory candidates", err)
		return
	}
	if cands == nil {
		cands = []store.MemoryCandidate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands})
}

func (s *Server) handleMemoryCandidateResolve(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	var req struct {
		ID     string `json:"id"`
		Action string `json:"action"` // accept | dismiss
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(req.ID)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if id == "" || (action != "accept" && action != "dismiss") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "参数无效（需要 id 与 accept/dismiss）"})
		return
	}
	status := "dismissed"
	if action == "accept" {
		status = "accepted"
	}
	cand, err := s.assistantDB.ResolveMemoryCandidate(id, status)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	if action == "accept" && cand != nil {
		mem, err := s.upsertPersonalMemory(cand.Category, cand.Content, []string{"auto"}, "auto")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存记忆失败: " + err.Error()})
			return
		}
		// 回填沉淀来源明细（chat / chat-model / perception），面板可溯源。
		s.personalMu.Lock()
		for i := range s.memories {
			if s.memories[i].ID == mem.ID {
				s.memories[i].SourceDetail = memoryCandidateSource(cand.SessionID)
				break
			}
		}
		if err := s.saveMemoriesLocked(); err != nil {
			s.personalMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存记忆失败: " + err.Error()})
			return
		}
		s.personalMu.Unlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "candidate": cand})
}
