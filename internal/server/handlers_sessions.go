package server

import (
	agent2 "github.com/flint-way/core/agent"
	"encoding/json"
	"errors"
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
	raw, err := os.ReadFile(s.sessionMetaPath())
	if err != nil {
		return
	}
	var meta struct {
		Archived        []string          `json:"archived"`
		Pinned          []string          `json:"pinned"`
		SessionProjects map[string]string `json:"session_projects"`
	}
	if json.Unmarshal(raw, &meta) != nil {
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
}

func (s *Server) saveSessionMetaLocked() {
	path := s.sessionMetaPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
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

	raw, err := json.MarshalIndent(map[string]any{
		"archived":         archivedIDs,
		"pinned":           pinnedIDs,
		"session_projects": projMap,
	}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, raw, 0o644)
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
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return os.WriteFile(path, raw, 0o644)
	}
	return nil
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
	if archived && req.ID == s.agent.CurrentSessionID() {
		if next := s.pickNextActiveSession(req.ID); next != "" {
			_ = s.agent.SwitchSession(next)
		} else if err := s.agent.NewSession("新会话"); err != nil {
			writeInternalError(w, "切换会话失败", err)
			return
		}
	}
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
		"context_tokens": s.agent.EstimateContextTokens(),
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
	rolledText, err := s.agent.RollbackToUserTurn(req.TurnIndex)
	if err != nil {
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
		"context_tokens": s.agent.EstimateContextTokens(),
	})
}

func (s *Server) handleNewSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title     string `json:"title"`
		ProjectID string `json:"project_id"`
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
	if err := s.agent.NewSession(title); err != nil {
		writeInternalError(w, "创建会话失败", err)
		return
	}
	sid := s.agent.CurrentSessionID()
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	if s.sessProjects == nil {
		s.sessProjects = make(map[string]string)
	}
	if pid != "" {
		s.sessProjects[sid] = pid
		s.saveSessionMetaLocked()
	}
	s.sessMu.Unlock()

	s.applyProjectContext(pid)
	s.touchSessionTab(sid)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"id":         sid,
		"title":      title,
		"project_id": pid,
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
	if err := s.agent.SwitchSession(req.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	sid := s.agent.CurrentSessionID()
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	pid := s.sessProjects[sid]
	s.sessMu.Unlock()

	s.applyProjectContext(pid)
	s.touchSessionTab(sid)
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
	if err := s.agent.DeleteSession(req.ID); err != nil {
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
	if changed {
		s.saveSessionMetaLocked()
	}
	s.sessMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{"deleted": req.ID})
}
