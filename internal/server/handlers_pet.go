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

// PetSkin 描述一个桌面动漫伴侣皮肤。
type PetSkin struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Renderer string `json:"renderer"` // svg | image | live2d
	Author   string `json:"author,omitempty"`
}

// PetState 描述桌面动漫伴侣的当前动作与配置状态。
type PetState struct {
	State         string `json:"state"` // idle | sleeping | listening | thinking | reading | working | waiting_approval | celebrating | confused
	Bubble        string `json:"bubble,omitempty"`
	ToolName      string `json:"tool_name,omitempty"`
	Detail        string `json:"detail,omitempty"`
	SkinID        string `json:"skin_id"`
	BubbleEnabled bool   `json:"bubble_enabled"`
	Visible       bool   `json:"visible"`
	X             int    `json:"x,omitempty"`
	Y             int    `json:"y,omitempty"`
	UpdatedAt     int64  `json:"updated_at"`
}

func defaultPetState() PetState {
	return PetState{
		State:         "idle",
		SkinID:        "flint-chibi",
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
	if raw, err := os.ReadFile(s.resolvePetPath()); err == nil {
		var saved struct {
			SkinID        string `json:"skin_id"`
			BubbleEnabled *bool  `json:"bubble_enabled"`
			X             int    `json:"x"`
			Y             int    `json:"y"`
		}
		if json.Unmarshal(raw, &saved) == nil {
			if saved.SkinID != "" {
				s.petState.SkinID = saved.SkinID
			}
			if saved.BubbleEnabled != nil {
				s.petState.BubbleEnabled = *saved.BubbleEnabled
			}
			s.petState.X = saved.X
			s.petState.Y = saved.Y
		}
	}
}

func (s *Server) savePetLocked() {
	writeJSONAtomically(s.resolvePetPath(), map[string]any{
		"skin_id":        s.petState.SkinID,
		"bubble_enabled": s.petState.BubbleEnabled,
		"x":              s.petState.X,
		"y":              s.petState.Y,
	})
}

func (s *Server) listPetSkins() []PetSkin {
	skins := []PetSkin{
		{ID: "flint-chibi", Name: "Flint 酱（内置 Q 版）", Renderer: "svg", Author: "Flintway"},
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

// SetPetState 更新桌面动漫伴侣行为状态并推送给前端（带高频防抖）。
func (s *Server) SetPetState(state, bubble, toolName, detail string) {
	now := time.Now()
	s.petMu.Lock()
	s.loadPetLocked()
	nextBubble := bubble
	if !s.petState.BubbleEnabled {
		nextBubble = ""
	}
	if s.petState.State == state && s.petState.Bubble == nextBubble && s.petState.ToolName == toolName &&
		now.Sub(s.petLastActive) < 300*time.Millisecond {
		s.petMu.Unlock()
		return
	}
	s.petState.State = state
	s.petState.Bubble = nextBubble
	s.petState.ToolName = toolName
	s.petState.Detail = detail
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

// SetPetStateIfIdle 仅在当前处于待机或打盹时触发提示动作，不打断进行中的任务动作。
func (s *Server) SetPetStateIfIdle(state, bubble string) {
	s.petMu.Lock()
	s.loadPetLocked()
	cur := s.petState.State
	s.petMu.Unlock()
	if cur == "idle" || cur == "sleeping" {
		s.SetPetState(state, bubble, "", "")
	}
}

// SchedulePetIdleReset 在完成/报错后延时恢复为 idle，避免动作一闪而过。
func (s *Server) SchedulePetIdleReset(delay time.Duration) {
	go func() {
		time.Sleep(delay)
		s.petMu.Lock()
		s.loadPetLocked()
		cur := s.petState.State
		s.petMu.Unlock()
		if cur == "celebrating" || cur == "confused" || cur == "listening" {
			s.SetPetState("idle", "", "", "")
		}
	}()
}

// PetStateForTool 把工具调用映射到桌面动漫伴侣的行为状态与气泡文案。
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

// StartPetIdleWatcher 监听空闲时长，超过 5 分钟无活动自动进入打盹状态。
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
