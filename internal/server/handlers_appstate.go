package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ApprovalRecord 记录一次工具审批决策。
type ApprovalRecord struct {
	Tool     string `json:"tool"`
	Approved bool   `json:"approved"`
	Always   bool   `json:"always"`
	Reason   string `json:"reason,omitempty"`
	At       string `json:"at"`
}

// TaskHistoryItem 记录快捷任务或指令使用历史。
type TaskHistoryItem struct {
	Name string `json:"name"`
	At   string `json:"at"`
}

// AppState 是由 Go 后端统一持久化到用户配置目录的应用状态。
type AppState struct {
	Theme             string            `json:"theme"`
	Scale             float64           `json:"scale"`
	ReduceMotion      bool              `json:"reduce_motion"`
	ProMode           bool              `json:"pro_mode"`
	DefaultPerm       string            `json:"default_perm"`
	HiddenExtensions  []string          `json:"hidden_extensions"`
	EnabledPresets    []string          `json:"enabled_presets"`
	SessionTabs       []string          `json:"session_tabs"`
	ApprovalHistory   []ApprovalRecord  `json:"approval_history"`
	TaskHistory       []TaskHistoryItem `json:"task_history"`
	QuietHoursEnabled bool              `json:"quiet_hours_enabled"`
	QuietStart        string            `json:"quiet_start"`
	QuietEnd          string            `json:"quiet_end"`
	FocusDND          bool              `json:"focus_dnd"`
	StartOnBriefing   bool              `json:"start_on_briefing"`
}

func defaultAppState() AppState {
	return AppState{
		Theme:            "dark",
		Scale:            1,
		DefaultPerm:      "ask",
		HiddenExtensions: []string{},
		EnabledPresets:   []string{"web-search"},
		SessionTabs:      []string{},
		ApprovalHistory:  []ApprovalRecord{},
		TaskHistory:      []TaskHistoryItem{},
		QuietStart:       "22:30",
		QuietEnd:         "08:00",
	}
}

func (s *Server) resolveAppStatePath() string {
	if s.appStatePath != "" {
		return s.appStatePath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "app_state.json")
}

func (s *Server) normalizeAppStateLocked() {
	if s.appState.Theme != "light" {
		s.appState.Theme = "dark"
	}
	if s.appState.Scale <= 0 {
		s.appState.Scale = 1
	}
	if s.appState.DefaultPerm == "" {
		s.appState.DefaultPerm = "ask"
	}
	if s.appState.HiddenExtensions == nil {
		s.appState.HiddenExtensions = []string{}
	}
	if s.appState.EnabledPresets == nil {
		s.appState.EnabledPresets = []string{"web-search"}
	}
	if s.appState.SessionTabs == nil {
		s.appState.SessionTabs = []string{}
	}
	if s.appState.ApprovalHistory == nil {
		s.appState.ApprovalHistory = []ApprovalRecord{}
	}
	if s.appState.TaskHistory == nil {
		s.appState.TaskHistory = []TaskHistoryItem{}
	}
	if strings.TrimSpace(s.appState.QuietStart) == "" {
		s.appState.QuietStart = "22:30"
	}
	if strings.TrimSpace(s.appState.QuietEnd) == "" {
		s.appState.QuietEnd = "08:00"
	}
}

func (s *Server) loadAppStateLocked() {
	if s.appStateLoaded {
		return
	}
	s.appStateLoaded = true
	s.appState = defaultAppState()
	// 损坏时 loadJSONFile 备份原文件+告警，内存用默认值，绝不覆盖原文件。
	if !s.loadJSONFile(s.resolveAppStatePath(), &s.appState) {
		s.appState = defaultAppState()
		return
	}
	s.normalizeAppStateLocked()
}

func (s *Server) saveAppStateLocked() error {
	path := s.resolveAppStatePath()
	if path == "" {
		return nil
	}
	return s.writeJSONAtomically(path, s.appState)
}

func (s *Server) snapshotAppState() AppState {
	s.appStateMu.Lock()
	defer s.appStateMu.Unlock()
	s.loadAppStateLocked()
	cp := s.appState
	cp.HiddenExtensions = append([]string(nil), s.appState.HiddenExtensions...)
	cp.EnabledPresets = append([]string(nil), s.appState.EnabledPresets...)
	cp.SessionTabs = append([]string(nil), s.appState.SessionTabs...)
	cp.ApprovalHistory = append([]ApprovalRecord(nil), s.appState.ApprovalHistory...)
	cp.TaskHistory = append([]TaskHistoryItem(nil), s.appState.TaskHistory...)
	return cp
}

func (s *Server) recordApproval(tool string, approved, always bool, reason string) []ApprovalRecord {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		tool = "未命名工具"
	}
	s.appStateMu.Lock()
	defer s.appStateMu.Unlock()
	s.loadAppStateLocked()
	rec := ApprovalRecord{
		Tool:     tool,
		Approved: approved,
		Always:   always,
		Reason:   strings.TrimSpace(reason),
		At:       time.Now().Format("15:04:05"),
	}
	next := make([]ApprovalRecord, 0, len(s.appState.ApprovalHistory)+1)
	next = append(next, rec)
	next = append(next, s.appState.ApprovalHistory...)
	if len(next) > 20 {
		next = next[:20]
	}
	s.appState.ApprovalHistory = next
	s.saveAppStateLocked()
	return append([]ApprovalRecord(nil), s.appState.ApprovalHistory...)
}

func (s *Server) recordTaskHistory(name string) []TaskHistoryItem {
	name = strings.TrimSpace(name)
	if name == "" {
		return s.snapshotAppState().TaskHistory
	}
	s.appStateMu.Lock()
	defer s.appStateMu.Unlock()
	s.loadAppStateLocked()
	rec := TaskHistoryItem{
		Name: name,
		At:   time.Now().Format("15:04:05"),
	}
	next := make([]TaskHistoryItem, 0, len(s.appState.TaskHistory)+1)
	next = append(next, rec)
	next = append(next, s.appState.TaskHistory...)
	if len(next) > 20 {
		next = next[:20]
	}
	s.appState.TaskHistory = next
	s.saveAppStateLocked()
	return append([]TaskHistoryItem(nil), s.appState.TaskHistory...)
}

func (s *Server) touchSessionTab(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	s.appStateMu.Lock()
	defer s.appStateMu.Unlock()
	s.loadAppStateLocked()
	next := make([]string, 0, 5)
	next = append(next, id)
	for _, x := range s.appState.SessionTabs {
		if x != "" && x != id {
			next = append(next, x)
			if len(next) >= 5 {
				break
			}
		}
	}
	s.appState.SessionTabs = next
	s.saveAppStateLocked()
}

func (s *Server) handleAppStateGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.snapshotAppState())
}

func (s *Server) handleAppStatePatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Theme             *string  `json:"theme"`
		Scale             *float64 `json:"scale"`
		ReduceMotion      *bool    `json:"reduce_motion"`
		ProMode           *bool    `json:"pro_mode"`
		DefaultPerm       *string  `json:"default_perm"`
		HiddenExtensions  []string `json:"hidden_extensions"`
		EnabledPresets    []string `json:"enabled_presets"`
		SessionTabs       []string `json:"session_tabs"`
		QuietHoursEnabled *bool    `json:"quiet_hours_enabled"`
		QuietStart        *string  `json:"quiet_start"`
		QuietEnd          *string  `json:"quiet_end"`
		FocusDND          *bool    `json:"focus_dnd"`
		StartOnBriefing   *bool    `json:"start_on_briefing"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	if req.DefaultPerm != nil && strings.TrimSpace(*req.DefaultPerm) != "" && s.agent != nil {
		_ = s.agent.SetPermissionMode(strings.TrimSpace(*req.DefaultPerm))
	}

	s.appStateMu.Lock()
	s.loadAppStateLocked()
	if req.Theme != nil {
		if *req.Theme == "light" {
			s.appState.Theme = "light"
		} else {
			s.appState.Theme = "dark"
		}
	}
	if req.Scale != nil && *req.Scale > 0 {
		s.appState.Scale = *req.Scale
	}
	if req.ReduceMotion != nil {
		s.appState.ReduceMotion = *req.ReduceMotion
	}
	if req.ProMode != nil {
		s.appState.ProMode = *req.ProMode
	}
	if req.DefaultPerm != nil && strings.TrimSpace(*req.DefaultPerm) != "" {
		s.appState.DefaultPerm = strings.TrimSpace(*req.DefaultPerm)
	}
	if req.HiddenExtensions != nil {
		s.appState.HiddenExtensions = append([]string(nil), req.HiddenExtensions...)
	}
	if req.EnabledPresets != nil {
		s.appState.EnabledPresets = append([]string(nil), req.EnabledPresets...)
	}
	if req.SessionTabs != nil {
		tabs := make([]string, 0, 5)
		seen := map[string]bool{}
		for _, id := range req.SessionTabs {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				tabs = append(tabs, id)
				if len(tabs) >= 5 {
					break
				}
			}
		}
		s.appState.SessionTabs = tabs
	}
	if req.QuietHoursEnabled != nil {
		s.appState.QuietHoursEnabled = *req.QuietHoursEnabled
	}
	if req.QuietStart != nil && strings.TrimSpace(*req.QuietStart) != "" {
		s.appState.QuietStart = strings.TrimSpace(*req.QuietStart)
	}
	if req.QuietEnd != nil && strings.TrimSpace(*req.QuietEnd) != "" {
		s.appState.QuietEnd = strings.TrimSpace(*req.QuietEnd)
	}
	if req.FocusDND != nil {
		s.appState.FocusDND = *req.FocusDND
	}
	if req.StartOnBriefing != nil {
		s.appState.StartOnBriefing = *req.StartOnBriefing
	}
	s.normalizeAppStateLocked()
	saveErr := s.saveAppStateLocked()
	s.appStateMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存应用状态失败：" + saveErr.Error()})
		return
	}

	snap := s.snapshotAppState()
	// 旧入口改的值同步进 settings.json，不丢数据
	s.mirrorAppStateToSettings(snap)
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleTaskHistoryAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "任务名称不能为空"})
		return
	}
	history := s.recordTaskHistory(req.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_history": history})
}

// IsQuietNow 判断当前是否处于专注免打扰或夜间免打扰时段。
// 时钟走 proactiveClock（测试可注入，与 proactive 门控同一时钟）。
func (s *Server) IsQuietNow() bool {
	st := s.snapshotAppState()
	if st.FocusDND {
		return true
	}
	if !st.QuietHoursEnabled {
		return false
	}
	return isTimeInQuietWindow(s.proactiveClock(), st.QuietStart, st.QuietEnd)
}

// proactiveQuietNow 主动投递的完整 quiet 门控：用户专注/夜间设置
// （IsQuietNow）+ core RuleGate 的固定免打扰 23:00–07:00，与
// proactiveJudge 同一口径。桌宠气泡、toast 等主动提醒层必须走
// 这里，旧实现气泡直投旁路 quiet、半夜照样蹦出来打扰。
func (s *Server) proactiveQuietNow() bool {
	if s.IsQuietNow() {
		return true
	}
	return isTimeInQuietWindow(s.proactiveClock(), "23:00", "07:00")
}

func isTimeInQuietWindow(now time.Time, startHHMM, endHHMM string) bool {
	startT, err1 := time.Parse("15:04", strings.TrimSpace(startHHMM))
	endT, err2 := time.Parse("15:04", strings.TrimSpace(endHHMM))
	if err1 != nil || err2 != nil {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	startMin := startT.Hour()*60 + startT.Minute()
	endMin := endT.Hour()*60 + endT.Minute()
	if startMin == endMin {
		return false
	}
	if startMin < endMin {
		return cur >= startMin && cur < endMin
	}
	return cur >= startMin || cur < endMin
}
