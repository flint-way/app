package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PetSkin 描述一个桌面伴侣皮肤。
type PetSkin struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Renderer string `json:"renderer"` // svg | image | live2d
	Author   string `json:"author,omitempty"`
}

// PetState 描述桌面伴侣（火焰精灵，余烬球为可选皮肤）的当前状态与配置。
type PetState struct {
	State         string `json:"state"` // idle | sleeping | listening | thinking | reading | working | talking | waiting_approval | celebrating | confused
	Bubble        string `json:"bubble,omitempty"`
	ToolName      string `json:"tool_name,omitempty"`
	Detail        string `json:"detail,omitempty"`
	SkinID        string `json:"skin_id"`
	BubbleEnabled bool   `json:"bubble_enabled"`
	Visible       bool   `json:"visible"`
	X             int    `json:"x,omitempty"`
	Y             int    `json:"y,omitempty"`
	UpdatedAt     int64  `json:"updated_at"`
	// 气泡点击动作：点气泡/精灵时经 POST /api/pet/open 唤起主窗口并
	// 跳到对应对话。kind: proactive | task | chat | schedule。
	// 嵌套 action 为前端契约形态，扁平字段为兼容冗余。
	Action          *PetAction `json:"action,omitempty"`
	ActionSessionID string     `json:"action_session_id,omitempty"`
	ActionKind      string     `json:"action_kind,omitempty"`
	ActionNoticeID  string     `json:"action_notice_id,omitempty"`
}

// PetAction 桌宠气泡点击动作（跳对应对话）。
type PetAction struct {
	SessionID string `json:"session_id"`
	Kind      string `json:"kind"`
	NoticeID  string `json:"notice_id,omitempty"`
}

func defaultPetState() PetState {
	return PetState{
		State:         "idle",
		SkinID:        "flint-flame",
		BubbleEnabled: true,
		Visible:       false,
		UpdatedAt:     time.Now().UnixMilli(),
	}
}

func (s *Server) resolvePetPath() string {
	if s.petStatePath != "" {
		return s.petStatePath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "pet_state.json")
}

func (s *Server) loadPetLocked() {
	if s.petLoaded {
		return
	}
	s.petLoaded = true
	s.petState = defaultPetState()
	s.petLastActive = time.Now()
	var saved struct {
		SkinID        string `json:"skin_id"`
		BubbleEnabled *bool  `json:"bubble_enabled"`
		X             int    `json:"x"`
		Y             int    `json:"y"`
		// SkinDefaultV2 标记已完成「默认皮肤切换火焰精灵」的一次性迁移。
		SkinDefaultV2 bool `json:"skin_default_v2"`
	}
	if s.loadJSONFile(s.resolvePetPath(), &saved) {
		if saved.SkinID != "" {
			s.petState.SkinID = saved.SkinID
		}
		// 一次性迁移：火焰精灵成为默认形象之前，flint-ember 是唯一/默认
		// 皮肤且无选择入口，存量配置里的它视为「未选择」而非显式偏好，
		// 迁到 flint-flame 并落标记；迁移后经 /api/pet/config 显式选回
		// 余烬球会持久保留，不再被覆盖。
		if !saved.SkinDefaultV2 && (saved.SkinID == "" || saved.SkinID == "flint-ember" ||
			saved.SkinID == "flint-spark" || saved.SkinID == "flint-chibi") {
			s.petState.SkinID = "flint-flame"
		}
		if saved.BubbleEnabled != nil {
			s.petState.BubbleEnabled = *saved.BubbleEnabled
		}
		s.petState.X = saved.X
		s.petState.Y = saved.Y
	}
}

func (s *Server) savePetLocked() error {
	return s.writeJSONAtomically(s.resolvePetPath(), map[string]any{
		"skin_id":         s.petState.SkinID,
		"bubble_enabled":  s.petState.BubbleEnabled,
		"x":               s.petState.X,
		"y":               s.petState.Y,
		"skin_default_v2": true,
	})
}

func (s *Server) listPetSkins() []PetSkin {
	skins := []PetSkin{
		{ID: "flint-flame", Name: "Flint 火焰精灵（内置·默认）", Renderer: "canvas", Author: "Flintway"},
		{ID: "flint-ember", Name: "Flint 余烬球（内置）", Renderer: "canvas", Author: "Flintway"},
	}
	dir := filepath.Join(filepath.Dir(s.resolvePetPath()), "skins")
	if entries, err := os.ReadDir(dir); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			metaPath := filepath.Join(dir, ent.Name(), "skin.json")
			if raw, err := os.ReadFile(metaPath); err == nil {
				var sk PetSkin
				if json.Unmarshal(raw, &sk) == nil && sk.ID != "" {
					skins = append(skins, sk)
				}
			}
		}
	}
	return skins
}

// SetPetState 更新桌面伴侣行为状态并推送给前端（带高频防抖）。
// 普通状态更新会清掉气泡点击动作；带动作的提醒用 SetPetStateAction。
func (s *Server) SetPetState(state, bubble, toolName, detail string) {
	s.setPetState(state, bubble, toolName, detail, "", "", "")
}

// SetPetStateAction 同 SetPetState，并给气泡挂点击动作（跳对应对话）。
func (s *Server) SetPetStateAction(state, bubble, toolName, detail, actionSessionID, actionKind string) {
	s.setPetState(state, bubble, toolName, detail, actionSessionID, actionKind, "")
}

// SetPetStateActionNoticeIfIdle 气泡带铃铛提醒 id：无源消息点击开新对话分析，
// 有源跳对应对话（与铃铛点击行为一致）。
func (s *Server) SetPetStateActionNoticeIfIdle(state, bubble, actionSessionID, actionKind, noticeID string) {
	s.petMu.Lock()
	s.loadPetLocked()
	cur := s.petState.State
	s.petMu.Unlock()
	if cur == "idle" || cur == "sleeping" || cur == "celebrating" || cur == "confused" || cur == "talking" {
		s.setPetState(state, bubble, "", "", actionSessionID, actionKind, noticeID)
	}
}

// deliverPetNoticeBubble 主动提醒气泡的统一门控投递：与 proactive
// toast 同一 quiet 门控（proactiveQuietNow）。quiet 时段只进铃铛
// （调用方已 addNotice），气泡不投、桌宠不蹦；返回是否已投递，
// 调用方据此决定是否安排 idle 复位。后台任务/定时/自动化完成、
// proactive 投递都必须走这里，禁止直调 SetPetStateActionNoticeIfIdle
// 旁路门控。用户主动发起的对话完成/审批等待不走这里（非主动打扰）。
func (s *Server) deliverPetNoticeBubble(state, bubble, actionSessionID, actionKind, noticeID string) bool {
	if s.proactiveQuietNow() {
		return false
	}
	s.SetPetStateActionNoticeIfIdle(state, bubble, actionSessionID, actionKind, noticeID)
	return true
}

// deliverPetBubbleGated 无 notice 的主动建议气泡（感知/剪贴板等）
// 同样过 quiet 门控。
func (s *Server) deliverPetBubbleGated(state, bubble, actionSessionID, actionKind string) bool {
	if s.proactiveQuietNow() {
		return false
	}
	s.SetPetStateActionIfIdle(state, bubble, actionSessionID, actionKind)
	return true
}

func (s *Server) setPetState(state, bubble, toolName, detail, actionSessionID, actionKind, actionNoticeID string) {
	now := time.Now()
	s.petMu.Lock()
	s.loadPetLocked()
	nextBubble := bubble
	if !s.petState.BubbleEnabled {
		nextBubble = ""
	}
	if s.petState.State == state && s.petState.Bubble == nextBubble && s.petState.ToolName == toolName &&
		s.petState.ActionSessionID == actionSessionID && s.petState.ActionKind == actionKind && s.petState.ActionNoticeID == actionNoticeID &&
		now.Sub(s.petLastActive) < 300*time.Millisecond {
		s.petMu.Unlock()
		return
	}
	s.petState.State = state
	s.petState.Bubble = nextBubble
	s.petState.ToolName = toolName
	s.petState.Detail = detail
	s.petState.ActionSessionID = actionSessionID
	s.petState.ActionKind = actionKind
	s.petState.ActionNoticeID = actionNoticeID
	if actionSessionID != "" || actionKind != "" || actionNoticeID != "" {
		s.petState.Action = &PetAction{SessionID: actionSessionID, Kind: actionKind, NoticeID: actionNoticeID}
	} else {
		s.petState.Action = nil
	}
	s.petState.UpdatedAt = now.UnixMilli()
	s.petLastActive = now
	snap := s.petState
	s.petMu.Unlock()

	switch state {
	case "thinking", "reading", "working", "talking", "waiting_approval", "celebrating", "confused":
		s.callHost("pet.peek", map[string]any{"peek": false})
	}

	s.emitWailsEvent("pet:state", snap)
}

// SetPetVisible 更新桌面伴侣窗口的初始/当前可见状态。
func (s *Server) SetPetVisible(visible bool) {
	s.petMu.Lock()
	s.loadPetLocked()
	s.petState.Visible = visible
	s.petState.UpdatedAt = time.Now().UnixMilli()
	s.petMu.Unlock()
}

// SetPetStateIfIdle 仅在当前处于待机或打盹时触发提示状态，不打断进行中的任务状态。
func (s *Server) SetPetStateIfIdle(state, bubble string) {
	s.petMu.Lock()
	s.loadPetLocked()
	cur := s.petState.State
	s.petMu.Unlock()
	if cur == "idle" || cur == "sleeping" {
		s.SetPetState(state, bubble, "", "")
	}
}

// SetPetStateActionIfIdle 同 SetPetStateIfIdle，气泡带点击动作
// （proactive 气泡、后台任务完成提醒等不打断进行中动作的场景）。
func (s *Server) SetPetStateActionIfIdle(state, bubble, actionSessionID, actionKind string) {
	s.petMu.Lock()
	s.loadPetLocked()
	cur := s.petState.State
	s.petMu.Unlock()
	if cur == "idle" || cur == "sleeping" || cur == "celebrating" || cur == "confused" || cur == "talking" {
		s.SetPetStateAction(state, bubble, "", "", actionSessionID, actionKind)
	}
}

// SchedulePetIdleReset 在完成/报错后延时恢复为 idle，避免状态一闪而过。
func (s *Server) SchedulePetIdleReset(delay time.Duration) {
	go func() {
		time.Sleep(delay)
		s.petMu.Lock()
		s.loadPetLocked()
		cur := s.petState.State
		s.petMu.Unlock()
		if cur == "celebrating" || cur == "confused" || cur == "listening" || cur == "talking" {
			s.SetPetState("idle", "", "", "")
		}
	}()
}

// PetStateForTool 把工具调用映射到桌面伴侣的行为状态与气泡文案。
func PetStateForTool(name, brief string) (string, string) {
	low := strings.ToLower(strings.TrimSpace(name))
	target := strings.TrimSpace(brief)
	if target == "" {
		target = name
	}
	switch low {
	case "read_file", "file_info", "list_dir", "find_files", "grep_search", "search_knowledge":
		return "reading", "正在翻看 " + target + "…"
	case "pc_system_info":
		return "reading", "正在帮电脑做体检…"
	case "pc_file_search":
		return "reading", "正在全盘找文件…"
	case "pc_read_document":
		return "reading", "正在翻看文档 " + target + "…"
	case "pc_screen_inspect":
		return "reading", "正在查看屏幕状态…"
	case "pc_app_control", "pc_system_control", "pc_scene_macro":
		return "working", "正在帮你操控电脑…"
	}
	if strings.Contains(low, "fetch") || strings.Contains(low, "search") || strings.Contains(low, "read") {
		return "reading", "正在查阅 " + target + "…"
	}
	return "working", "正在执行 " + name + "…"
}

// StartPetIdleWatcher 监听空闲时长，超过 5 分钟无活动自动进入打盹（余烬微光）状态。
func (s *Server) StartPetIdleWatcher(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.petMu.Lock()
				s.loadPetLocked()
				shouldSleep := s.petState.State == "idle" && time.Since(s.petLastActive) > 5*time.Minute
				s.petMu.Unlock()
				if shouldSleep {
					s.SetPetState("sleeping", "Zzz…", "", "")
				}
			}
		}
	}()
}

func (s *Server) handlePetStateGet(w http.ResponseWriter, r *http.Request) {
	s.petMu.Lock()
	s.loadPetLocked()
	snap := s.petState
	s.petMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"state": snap,
		"skins": s.listPetSkins(),
	})
}

func (s *Server) handlePetConfigPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SkinID        *string `json:"skin_id"`
		BubbleEnabled *bool   `json:"bubble_enabled"`
		X             *int    `json:"x"`
		Y             *int    `json:"y"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.petMu.Lock()
	s.loadPetLocked()
	if req.SkinID != nil && strings.TrimSpace(*req.SkinID) != "" {
		s.petState.SkinID = strings.TrimSpace(*req.SkinID)
	}
	if req.BubbleEnabled != nil {
		s.petState.BubbleEnabled = *req.BubbleEnabled
		if !s.petState.BubbleEnabled {
			s.petState.Bubble = ""
		}
	}
	if req.X != nil {
		s.petState.X = *req.X
	}
	if req.Y != nil {
		s.petState.Y = *req.Y
	}
	s.petState.UpdatedAt = time.Now().UnixMilli()
	s.savePetLocked()
	snap := s.petState
	s.petMu.Unlock()

	s.emitWailsEvent("pet:state", snap)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": snap})
}

func (s *Server) handlePetToggle(w http.ResponseWriter, r *http.Request) {
	h := s.currentHost()
	if h == nil || !h.Available() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "仅桌面端支持显示桌面伴侣"})
		return
	}
	res, err := h.Call("window.pet", nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	visible, _ := res["visible"].(bool)
	s.petMu.Lock()
	s.loadPetLocked()
	s.petState.Visible = visible
	s.petState.UpdatedAt = time.Now().UnixMilli()
	snap := s.petState
	s.petMu.Unlock()
	s.emitWailsEvent("pet:state", snap)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "visible": visible, "state": snap})
}

// handlePetOpen 点桌宠气泡/余烬球：唤起主窗口并通知前端跳到对应对话。
// POST /api/pet/open {session_id, kind}
// kind: proactive | task | chat | schedule（可空）。无桌面宿主时仍发
// app:navigate 事件（Web 端前端可据此跳转），ok 恒 true。
func (s *Server) handlePetOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"session_id"`
		Kind      string `json:"kind"`
		NoticeID  string `json:"notice_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sessionID := strings.TrimSpace(req.SessionID)
	kind := strings.TrimSpace(req.Kind)
	noticeID := strings.TrimSpace(req.NoticeID)
	// 未带参数时回退到当前气泡动作（前端只点球不传参也能跳）。
	if sessionID == "" && kind == "" && noticeID == "" {
		s.petMu.Lock()
		s.loadPetLocked()
		sessionID = s.petState.ActionSessionID
		kind = s.petState.ActionKind
		noticeID = s.petState.ActionNoticeID
		s.petMu.Unlock()
	}
	// 无源提醒：前端据 notice_id 开新对话自动分析；有源跳对应对话。
	if noticeID != "" && sessionID == "" {
		if n, ok := s.bellNoticeByID(noticeID); ok {
			sessionID = n.SourceConversationID
		}
	}
	// 源对话已删除：降级为无源路由（前端新建对话分析并提示），
	// 绝不把用户带到不存在的会话死路。审批跳转不降级（审批卡
	// 在当前窗口停靠区，session 只是定位辅助）。
	sourceDeleted := false
	if sessionID != "" && kind != "approval" && !s.sessionExists(sessionID) {
		sourceDeleted = true
		sessionID = ""
	}
	s.callHost("window.showMain", nil)
	s.emitWailsEvent("app:navigate", map[string]any{
		"session_id":     sessionID,
		"kind":           kind,
		"notice_id":      noticeID,
		"source_deleted": sourceDeleted,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"session_id":     sessionID,
		"kind":           kind,
		"notice_id":      noticeID,
		"source_deleted": sourceDeleted,
	})
}
