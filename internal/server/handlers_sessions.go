package server

import (
	"encoding/json"
	"errors"
	agent2 "github.com/flint-way/core/agent"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if !s.agent.EnableMemory || s.agent.MemoryStore == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"sessions": []interface{}{}, "current": s.agent.CurrentSessionID()})
		return
	}
	current := s.agent.CurrentSessionID()
	sessions := s.agent.ListSessions()
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	archived, pinned, projMap := s.sessionMetaSnapshot()
	type sessionInfo struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		CreatedAt string `json:"created_at"`
		UpdatedAt string `json:"updated_at"`
		Count     int    `json:"count"`
		Archived  bool   `json:"archived"`
		Pinned    bool   `json:"pinned"`
		ProjectID string `json:"project_id,omitempty"`
	}
	list := make([]sessionInfo, 0, len(sessions))
	for _, se := range sessions {
		// 占位标题（「默认会话」「新会话」等）且已有对话时，按首条用户消息自动生成标题。
		if sessionPlaceholderTitle(se.Title) {
			if t := deriveSessionTitle(se.Messages); t != "" {
				se.Title = t
				_ = s.writeSessionFile(se)
			}
		}
		// 过滤每次启动由核心新建的空占位会话（非当前会话、无对话内容）。
		if se.ID != current && !hasConversation(se.Messages) && sessionPlaceholderTitle(se.Title) {
			continue
		}
		list = append(list, sessionInfo{
			ID:        se.ID,
			Title:     se.Title,
			CreatedAt: se.CreatedAt.Format("2006-01-02 15:04:05"),
			UpdatedAt: se.UpdatedAt.Format("01-02 15:04"),
			Count:     len(se.Messages),
			Archived:  archived[se.ID],
			Pinned:    pinned[se.ID],
			ProjectID: projMap[se.ID],
		})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"sessions":          list,
		"current":           current,
		"active_project_id": s.getActiveProjectID(),
	})
}

// sessionPlaceholderTitle 判断会话标题是否为默认占位名称。
func sessionPlaceholderTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "默认会话", "新会话", "未命名会话", "Untitled":
		return true
	}
	return false
}

// hasConversation 判断会话中是否存在实际的用户/助手消息。
func hasConversation(msgs []agent2.Message) bool {
	for _, m := range msgs {
		if m.Role == "user" || m.Role == "assistant" {
			return true
		}
	}
	return false
}

// deriveSessionTitle 从会话消息中提取首条用户消息作为标题（首行、压缩空白、超长截断）。
func deriveSessionTitle(msgs []agent2.Message) string {
	for _, m := range msgs {
		if m.Role != "user" {
			continue
		}
		text := strings.TrimSpace(m.Message)
		if text == "" {
			continue
		}
		if i := strings.IndexAny(text, "\r\n"); i >= 0 {
			text = text[:i]
		}
		text = strings.Join(strings.Fields(text), " ")
		// 去掉常见的 markdown 前缀，避免标题以 #/-/` 开头
		text = strings.TrimLeft(text, "#>-*` ")
		if text == "" {
			continue
		}
		runes := []rune(text)
		if len(runes) > 28 {
			text = string(runes[:28]) + "…"
		}
		return text
	}
	return ""
}

// sessionMetaPath 返回会话扩展元数据文件路径（用户配置目录 flintway/sessions_meta.json）。
func (s *Server) sessionMetaPath() string {
	if s.sessMetaFile != "" {
		return s.sessMetaFile
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "flintway", "sessions_meta.json")
}

// ensureSessionMetaLocked 首次访问时加载归档、置顶与项目归属元数据（调用方需持有 sessMu）。
func (s *Server) ensureSessionMetaLocked() {
	if s.sessMetaLoaded {
		return
	}
	s.sessMetaLoaded = true
	if s.sessArchived == nil {
		s.sessArchived = make(map[string]bool)
	}
	if s.sessPinned == nil {
		s.sessPinned = make(map[string]bool)
	}
	if s.sessProjects == nil {
		s.sessProjects = make(map[string]string)
	}
	if s.sessNoticeSessions == nil {
		s.sessNoticeSessions = make(map[string]string)
	}
	var meta struct {
		Archived        []string          `json:"archived"`
		Pinned          []string          `json:"pinned"`
		SessionProjects map[string]string `json:"session_projects"`
		NoticeSessions  map[string]string `json:"notice_sessions"`
	}
	if !s.loadJSONFile(s.sessionMetaPath(), &meta) {
		return
	}
	for _, id := range meta.Archived {
		if strings.TrimSpace(id) != "" {
			s.sessArchived[id] = true
		}
	}
	for _, id := range meta.Pinned {
		if strings.TrimSpace(id) != "" {
			s.sessPinned[id] = true
		}
	}
	for sid, pid := range meta.SessionProjects {
		if strings.TrimSpace(sid) != "" && strings.TrimSpace(pid) != "" {
			s.sessProjects[sid] = strings.TrimSpace(pid)
		}
	}
	for nid, sid := range meta.NoticeSessions {
		if strings.TrimSpace(nid) != "" && strings.TrimSpace(sid) != "" {
			s.sessNoticeSessions[nid] = strings.TrimSpace(sid)
		}
	}
}

func (s *Server) saveSessionMetaLocked() error {
	path := s.sessionMetaPath()
	if path == "" {
		return nil
	}
	archivedIDs := make([]string, 0, len(s.sessArchived))
	for id, on := range s.sessArchived {
		if on {
			archivedIDs = append(archivedIDs, id)
		}
	}
	sort.Strings(archivedIDs)

	pinnedIDs := make([]string, 0, len(s.sessPinned))
	for id, on := range s.sessPinned {
		if on {
			pinnedIDs = append(pinnedIDs, id)
		}
	}
	sort.Strings(pinnedIDs)

	projMap := make(map[string]string, len(s.sessProjects))
	for sid, pid := range s.sessProjects {
		if strings.TrimSpace(sid) != "" && strings.TrimSpace(pid) != "" {
			projMap[sid] = pid
		}
	}

	noticeMap := make(map[string]string, len(s.sessNoticeSessions))
	for nid, sid := range s.sessNoticeSessions {
		if strings.TrimSpace(nid) != "" && strings.TrimSpace(sid) != "" {
			noticeMap[nid] = sid
		}
	}

	return s.writeJSONAtomically(path, map[string]any{
		"archived":         archivedIDs,
		"pinned":           pinnedIDs,
		"session_projects": projMap,
		"notice_sessions":  noticeMap,
	})
}

func (s *Server) sessionMetaSnapshot() (archived map[string]bool, pinned map[string]bool, projMap map[string]string) {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	s.ensureSessionMetaLocked()
	archived = make(map[string]bool, len(s.sessArchived))
	for id, on := range s.sessArchived {
		if on {
			archived[id] = true
		}
	}
	pinned = make(map[string]bool, len(s.sessPinned))
	for id, on := range s.sessPinned {
		if on {
			pinned[id] = true
		}
	}
	projMap = make(map[string]string, len(s.sessProjects))
	for sid, pid := range s.sessProjects {
		if pid != "" {
			projMap[sid] = pid
		}
	}
	return archived, pinned, projMap
}

// sessionArchivedSet 返回当前归档会话 ID 集合副本。
func (s *Server) sessionArchivedSet() map[string]bool {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	s.ensureSessionMetaLocked()
	out := make(map[string]bool, len(s.sessArchived))
	for id, on := range s.sessArchived {
		if on {
			out[id] = true
		}
	}
	return out
}

// sessionExists 会话是否仍存在（记忆未启用时无法判定，返回 true
// 不误判删除；当前会话恒存在）。
func (s *Server) sessionExists(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	if s.agent == nil || !s.agent.EnableMemory || s.agent.MemoryStore == nil {
		return true
	}
	if id == s.agent.CurrentSessionID() {
		return true
	}
	_, ok := s.agent.MemoryStore.Get(id)
	return ok
}

// emitSessionsUpdate 跨窗口同步：会话增删/切换后广播，其它窗口
// 据此刷新会话列表（不抢当前视图，见前端 workbenchStore）。
func (s *Server) emitSessionsUpdate() {
	current := ""
	if s.agent != nil {
		current = s.agent.CurrentSessionID()
	}
	s.emitWailsEvent("sessions:update", map[string]any{"current": current})
}

// writeSessionFile 把会话写回核心会话目录（保持 UpdatedAt 不变，用于重命名与自动标题）。
func (s *Server) writeSessionFile(se *agent2.Session) error {
	if se == nil || s.agent.MemoryStore == nil {
		return errors.New("会话存储未启用")
	}
	raw, err := json.MarshalIndent(se, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(s.agent.MemoryStore.Dir, se.ID+".json")
	// tmp+rename 原子替换，失败直接报错，绝不回退直写会话文件。
	return s.writeFileAtomically(path, raw, 0o600) // 会话含对话全文，私有文件
}

func (s *Server) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	title := strings.Join(strings.Fields(strings.TrimSpace(req.Title)), " ")
	if title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "会话标题不能为空"})
		return
	}
	if runes := []rune(title); len(runes) > 60 {
		title = string(runes[:60])
	}
	if !s.agent.EnableMemory || s.agent.MemoryStore == nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "记忆功能未启用"})
		return
	}
	se, ok := s.agent.MemoryStore.Get(req.ID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "会话不存在"})
		return
	}
	se.Title = title
	if err := s.writeSessionFile(se); err != nil {
		writeInternalError(w, "重命名会话失败", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "id": se.ID, "title": title})
}

func (s *Server) handleArchiveSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Archived *bool  `json:"archived"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "缺少会话 id"})
		return
	}
	if !s.agent.EnableMemory || s.agent.MemoryStore == nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "记忆功能未启用"})
		return
	}
	if _, ok := s.agent.MemoryStore.Get(req.ID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "会话不存在"})
		return
	}
	archived := true
	if req.Archived != nil {
		archived = *req.Archived
	}
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	if archived {
		s.sessArchived[req.ID] = true
	} else {
		delete(s.sessArchived, req.ID)
	}
	s.saveSessionMetaLocked()
	s.sessMu.Unlock()

	// 归档当前会话时自动切换：优先切到最近的非归档会话，没有则新建一个会话。
	// 长 run 进行中切换会等锁超时 -> 409 明确反馈（归档标记已保存，
	// 用户停任务后可手动切换），绝不静默吞掉。
	if archived && req.ID == s.agent.CurrentSessionID() {
		var err error
		if next := s.pickNextActiveSession(req.ID); next != "" {
			err = s.withAgentRunMu(func() error { return s.agent.SwitchSession(next) })
		} else {
			err = s.withAgentRunMu(func() error { return s.agent.NewSession("新会话") })
		}
		if err != nil {
			if writeAgentBusy(w, err) {
				return
			}
			writeInternalError(w, "切换会话失败", err)
			return
		}
	}
	s.emitSessionsUpdate()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":       true,
		"archived": archived,
		"current":  s.agent.CurrentSessionID(),
	})
}

// pickNextActiveSession 返回除 skipID 外最近更新的未归档且有内容的会话 ID。
func (s *Server) pickNextActiveSession(skipID string) string {
	archived := s.sessionArchivedSet()
	sessions := s.agent.ListSessions()
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	for _, se := range sessions {
		if se.ID == skipID || archived[se.ID] {
			continue
		}
		if !hasConversation(se.Messages) && sessionPlaceholderTitle(se.Title) {
			continue
		}
		return se.ID
	}
	return ""
}

type viewMsg struct {
	Role        string              `json:"role"`
	Content     string              `json:"content"`
	Reasoning   string              `json:"reasoning,omitempty"`
	TurnIndex   int                 `json:"turn_index"`
	Attachments []agent2.Attachment `json:"attachments,omitempty"`
}

func buildViewMessages(msgs []agent2.Message) []viewMsg {
	out := make([]viewMsg, 0, len(msgs))
	turn := 0
	for _, m := range msgs {
		if m.Role == "user" {
			out = append(out, viewMsg{
				Role:        m.Role,
				Content:     m.Message,
				TurnIndex:   turn,
				Attachments: m.Attachments,
			})
			turn++
		} else if m.Role == "assistant" && (strings.TrimSpace(m.Message) != "" || strings.TrimSpace(m.Reasoning) != "") {
			out = append(out, viewMsg{
				Role:      m.Role,
				Content:   m.Message,
				Reasoning: m.Reasoning,
				TurnIndex: -1,
			})
		}
	}
	return out
}

func (s *Server) handleSessionMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msgs, err := s.agent.GetSessionMessages(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"messages":       buildViewMessages(msgs),
		"entries":        BuildChatEntries(msgs),
		"context_tokens": s.contextTokens(),
	})
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TurnIndex int `json:"turn_index"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	var rolledText string
	err := s.withAgentRunMu(func() error {
		var rerr error
		rolledText, rerr = s.agent.RollbackToUserTurn(req.TurnIndex)
		return rerr
	})
	if err != nil {
		if writeAgentBusy(w, err) {
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	var msgs []viewMsg
	var entries []ChatEntryVM
	if id := s.agent.CurrentSessionID(); id != "" {
		if raw, gErr := s.agent.GetSessionMessages(id); gErr == nil {
			msgs = buildViewMessages(raw)
			entries = BuildChatEntries(raw)
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"content":        rolledText,
		"messages":       msgs,
		"entries":        entries,
		"context_tokens": s.contextTokens(),
	})
}

func (s *Server) handleNewSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title     string `json:"title"`
		ProjectID string `json:"project_id"`
		// DedupKey 提醒 id：铃铛/桌宠重复点击同一提醒时，已建的
		// 分析对话直接复用跳转（existing=true），不重复建会话、
		// 不重复发送分析指令。跨窗口同源去重。
		DedupKey string `json:"dedup_key"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "新会话"
	}
	pid := strings.TrimSpace(req.ProjectID)
	if pid != "" {
		s.projMu.Lock()
		s.loadProjectsLocked()
		exists := s.findProjectLocked(pid) != nil
		s.projMu.Unlock()
		if !exists {
			writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "目标项目不存在"})
			return
		}
	}
	dedupKey := strings.TrimSpace(req.DedupKey)
	if dedupKey != "" {
		// 查映射+建会话+记映射串行化：两窗口同时点同一提醒也只建一个。
		s.noticeDedupMu.Lock()
		defer s.noticeDedupMu.Unlock()
		s.sessMu.Lock()
		s.ensureSessionMetaLocked()
		existingID := s.sessNoticeSessions[dedupKey]
		s.sessMu.Unlock()
		if existingID != "" && s.sessionExists(existingID) {
			// 已有分析对话：切过去复用。已是当前会话则免切换
			// （run 进行中也不阻塞）；切换等锁超时给 409 反馈。
			if existingID != s.agent.CurrentSessionID() {
				if err := s.withAgentRunMu(func() error { return s.agent.SwitchSession(existingID) }); err != nil {
					if writeAgentBusy(w, err) {
						return
					}
					writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
					return
				}
			}
			s.sessMu.Lock()
			s.ensureSessionMetaLocked()
			existingPID := s.sessProjects[existingID]
			s.sessMu.Unlock()
			s.applyProjectContext(existingPID)
			s.touchSessionTab(existingID)
			s.emitSessionsUpdate()
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"id":         existingID,
				"title":      title,
				"project_id": existingPID,
				"existing":   true,
			})
			return
		}
		// 映射指向的会话已被删除：清映射后按新建走（提醒点击不死路）。
		if existingID != "" {
			s.sessMu.Lock()
			s.ensureSessionMetaLocked()
			delete(s.sessNoticeSessions, dedupKey)
			s.saveSessionMetaLocked()
			s.sessMu.Unlock()
		}
	}
	if err := s.withAgentRunMu(func() error { return s.agent.NewSession(title) }); err != nil {
		if writeAgentBusy(w, err) {
			return
		}
		writeInternalError(w, "创建会话失败", err)
		return
	}
	sid := s.agent.CurrentSessionID()
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	if s.sessProjects == nil {
		s.sessProjects = make(map[string]string)
	}
	changed := false
	if pid != "" {
		s.sessProjects[sid] = pid
		changed = true
	}
	if dedupKey != "" {
		if s.sessNoticeSessions == nil {
			s.sessNoticeSessions = make(map[string]string)
		}
		s.sessNoticeSessions[dedupKey] = sid
		changed = true
	}
	if changed {
		s.saveSessionMetaLocked()
	}
	s.sessMu.Unlock()

	s.applyProjectContext(pid)
	s.touchSessionTab(sid)
	s.emitSessionsUpdate()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"id":         sid,
		"title":      title,
		"project_id": pid,
		"existing":   false,
	})
}

func (s *Server) handleSwitchSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if err := s.withAgentRunMu(func() error { return s.agent.SwitchSession(req.ID) }); err != nil {
		if writeAgentBusy(w, err) {
			return
		}
		// 源对话已删除等：404 + 人话，前端据此降级新建而非死路。
		status := http.StatusBadRequest
		if !s.sessionExists(req.ID) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]interface{}{"error": err.Error()})
		return
	}
	sid := s.agent.CurrentSessionID()
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	pid := s.sessProjects[sid]
	s.sessMu.Unlock()

	s.applyProjectContext(pid)
	s.touchSessionTab(sid)
	s.emitSessionsUpdate()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"id":         sid,
		"project_id": pid,
	})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if err := s.withAgentRunMu(func() error { return s.agent.DeleteSession(req.ID) }); err != nil {
		if writeAgentBusy(w, err) {
			return
		}
		writeInternalError(w, "删除会话失败", err)
		return
	}
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	changed := false
	if s.sessArchived[req.ID] {
		delete(s.sessArchived, req.ID)
		changed = true
	}
	if s.sessPinned[req.ID] {
		delete(s.sessPinned, req.ID)
		changed = true
	}
	if _, ok := s.sessProjects[req.ID]; ok {
		delete(s.sessProjects, req.ID)
		changed = true
	}
	// 清掉指向已删会话的提醒去重映射：下次点该提醒重新建分析
	// 对话，而不是跳到不存在的会话死路。
	for nid, sid := range s.sessNoticeSessions {
		if sid == req.ID {
			delete(s.sessNoticeSessions, nid)
			changed = true
		}
	}
	if changed {
		s.saveSessionMetaLocked()
	}
	s.sessMu.Unlock()
	s.emitSessionsUpdate()
	writeJSON(w, http.StatusOK, map[string]interface{}{"deleted": req.ID})
}
