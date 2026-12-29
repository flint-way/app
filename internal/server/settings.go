package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Settings 是完整本地设置，落盘为配置目录下的 settings.json：
// 首次启动生成完整默认值，可手改；GET 时按 mtime 热重载手改内容。
// token / api_key / password 等敏感项永不进 settings.json 明文——
// 模型密钥、MCP 凭据继续留在各自的受保护存储里，这里只存非敏感偏好。
// 散落的旧配置（app_state.json / pet_state.json / perception.json）
// 首次生成时迁入，之后双向镜像，保证旧入口改的值不丢、新入口是全集。
type Settings struct {
	Version int `json:"version"`

	General struct {
		// DefaultView 打开默认进哪：today（今天主页）| chat（对话）
		DefaultView string `json:"default_view"`
		Language    string `json:"language"`
		// LaunchAtLogin 开机自启（需重启/重新登录后生效，见 restart_required_fields）
		LaunchAtLogin bool `json:"launch_at_login"`
		// Onboarded 是否走完/跳过新手引导；老用户迁移时自动为 true
		Onboarded          bool     `json:"onboarded"`
		OnboardingPurposes []string `json:"onboarding_purposes,omitempty"`
	} `json:"general"`

	Model struct {
		// DefaultModel 仅记录偏好名；端点与密钥在模型中心受保护存储，不进此文件
		DefaultModel string `json:"default_model,omitempty"`
	} `json:"model"`

	Agent AgentSettings `json:"agent"`

	Proactive struct {
		Enabled           bool   `json:"enabled"`
		QuietHoursEnabled bool   `json:"quiet_hours_enabled"`
		QuietStart        string `json:"quiet_start"`
		QuietEnd          string `json:"quiet_end"`
		FocusDND          bool   `json:"focus_dnd"`
		StartOnBriefing   bool   `json:"start_on_briefing"`
	} `json:"proactive"`

	Perception PerceptionSettings `json:"perception"`

	Automation struct {
		Enabled          bool `json:"enabled"`
		ClipboardSuggest bool `json:"clipboard_suggest"`
	} `json:"automation"`

	Extensions struct {
		HiddenExtensions []string `json:"hidden_extensions"`
		EnabledPresets   []string `json:"enabled_presets"`
	} `json:"extensions"`

	Pet struct {
		Visible       bool   `json:"visible"`
		BubbleEnabled bool   `json:"bubble_enabled"`
		SkinID        string `json:"skin_id"`
	} `json:"pet"`

	Appearance struct {
		Theme        string  `json:"theme"`
		Scale        float64 `json:"scale"`
		ReduceMotion bool    `json:"reduce_motion"`
		// ProMode 高级模式：显示终端/时间旅行/轨迹回放等调试工具
		ProMode bool `json:"pro_mode"`
	} `json:"appearance"`

	Shortcuts struct {
		ToggleSidebar  string `json:"toggle_sidebar"`
		NewChat        string `json:"new_chat"`
		OpenSettings   string `json:"open_settings"`
		CommandPalette string `json:"command_palette"`
		// QuickAsk 全局速问热键（系统级注册，需重启生效）
		QuickAsk string `json:"quick_ask"`
	} `json:"shortcuts"`

	Layout struct {
		LeftCollapsed bool   `json:"left_collapsed"`
		RightOpen     bool   `json:"right_open"`
		RightWidth    int    `json:"right_width"`
		RightTab      string `json:"right_tab"`
		ProjectsOpen  bool   `json:"projects_open"`
		ChatsOpen     bool   `json:"chats_open"`
	} `json:"layout"`

	Advanced struct {
		LogLevel string `json:"log_level"` // 需重启生效
	} `json:"advanced"`
}

// AgentSettings 助理行为设置。
type AgentSettings struct {
	DefaultPerm       string `json:"default_perm"` // readonly|ask|fast|auto
	MasterModeDefault bool   `json:"master_mode_default"`
	// AutoInterview 自动反问：发送前由模型判断任务是否模糊/高风险，
	// 需要时先反问确认再出计划；明确小事直接做。默认开，可关。
	// 旧键 interview_default（手动「先问清再做」默认开关）迁移到此。
	AutoInterview bool `json:"auto_interview"`
	// ApprovalReminder 审批提醒：默认开。需要确认时审批卡停靠在
	// 输入框上方（不再全屏弹框）；关掉后审批只出现在对话流
	// 内嵌卡片与右栏步骤树里。
	ApprovalReminder bool `json:"approval_reminder"`
}

// UnmarshalJSON 兼容旧键 approval_modal / interview_default：新键缺席
// 时读旧键，落盘只写新键，老用户的开关状态不丢。新旧都缺席时保留
// 调用方预置的默认值（defaultSettings 里自动反问默认开）。
func (a *AgentSettings) UnmarshalJSON(raw []byte) error {
	type alias AgentSettings
	aux := struct {
		*alias
		ApprovalReminder *bool `json:"approval_reminder"`
		ApprovalModal    *bool `json:"approval_modal"`
		AutoInterview    *bool `json:"auto_interview"`
		InterviewDefault *bool `json:"interview_default"`
	}{alias: (*alias)(a)}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return err
	}
	switch {
	case aux.ApprovalReminder != nil:
		a.ApprovalReminder = *aux.ApprovalReminder
	case aux.ApprovalModal != nil:
		a.ApprovalReminder = *aux.ApprovalModal
	}
	switch {
	case aux.AutoInterview != nil:
		a.AutoInterview = *aux.AutoInterview
	case aux.InterviewDefault != nil:
		a.AutoInterview = *aux.InterviewDefault
	}
	return nil
}

// restartRequiredFields 手改/设置后需重启才生效的字段，其余热生效。
var restartRequiredFields = []string{
	"general.launch_at_login",
	"shortcuts.quick_ask",
	"advanced.log_level",
}

func defaultSettings() Settings {
	var st Settings
	st.Version = 1
	st.General.DefaultView = "today"
	st.General.Language = "zh-CN"
	st.Agent.DefaultPerm = "ask"
	st.Agent.AutoInterview = true
	st.Agent.ApprovalReminder = true
	st.Proactive.Enabled = true
	st.Proactive.QuietStart = "22:30"
	st.Proactive.QuietEnd = "08:00"
	st.Perception = PerceptionSettings{DwellMinutes: 45}
	st.Automation.Enabled = true
	st.Automation.ClipboardSuggest = true
	st.Extensions.HiddenExtensions = []string{}
	st.Extensions.EnabledPresets = []string{"web-search"}
	st.Pet.BubbleEnabled = true
	st.Pet.SkinID = "flint-flame"
	st.Appearance.Theme = "dark"
	st.Appearance.Scale = 1
	st.Shortcuts.ToggleSidebar = "ctrl+b"
	st.Shortcuts.NewChat = "ctrl+k"
	st.Shortcuts.OpenSettings = "ctrl+,"
	st.Shortcuts.CommandPalette = "ctrl+shift+p"
	st.Shortcuts.QuickAsk = "alt+space"
	st.Layout.RightWidth = 400
	st.Layout.RightTab = "tasks"
	st.Layout.ProjectsOpen = true
	st.Layout.ChatsOpen = true
	st.Advanced.LogLevel = "info"
	return st
}

func (s *Server) resolveSettingsPath() string {
	if s.settingsPath != "" {
		return s.settingsPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "settings.json")
}

var sensitiveKeyHints = []string{"token", "secret", "password", "passwd", "api_key", "apikey", "credential", "private_key", "access_key"}

// stripSensitiveKeys 递归剔除敏感键，返回被剔除的键路径。
func stripSensitiveKeys(v any, prefix string, removed *[]string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			low := strings.ToLower(k)
			sensitive := false
			for _, hint := range sensitiveKeyHints {
				if strings.Contains(low, hint) {
					sensitive = true
					break
				}
			}
			if sensitive {
				*removed = append(*removed, prefix+k)
				continue
			}
			out[k] = stripSensitiveKeys(val, prefix+k+".", removed)
		}
		return out
	case []any:
		for i := range t {
			t[i] = stripSensitiveKeys(t[i], prefix, removed)
		}
		return t
	default:
		return v
	}
}

func (st *Settings) normalize() {
	d := defaultSettings()
	if st.Version <= 0 {
		st.Version = 1
	}
	if st.General.DefaultView != "chat" {
		st.General.DefaultView = "today"
	}
	if st.General.Language == "" {
		st.General.Language = d.General.Language
	}
	if st.Agent.DefaultPerm == "" {
		st.Agent.DefaultPerm = "ask"
	}
	if st.Proactive.QuietStart == "" {
		st.Proactive.QuietStart = d.Proactive.QuietStart
	}
	if st.Proactive.QuietEnd == "" {
		st.Proactive.QuietEnd = d.Proactive.QuietEnd
	}
	if st.Perception.DwellMinutes <= 0 {
		st.Perception.DwellMinutes = 45
	}
	if st.Extensions.HiddenExtensions == nil {
		st.Extensions.HiddenExtensions = []string{}
	}
	if st.Extensions.EnabledPresets == nil {
		st.Extensions.EnabledPresets = []string{"web-search"}
	}
	if st.Pet.SkinID == "" {
		st.Pet.SkinID = d.Pet.SkinID
	}
	if st.Appearance.Theme != "light" {
		st.Appearance.Theme = "dark"
	}
	if st.Appearance.Scale <= 0 {
		st.Appearance.Scale = 1
	}
	if st.Shortcuts.ToggleSidebar == "" {
		st.Shortcuts = d.Shortcuts
	}
	if st.Layout.RightWidth < 300 || st.Layout.RightWidth > 760 {
		st.Layout.RightWidth = 400
	}
	if st.Layout.RightTab == "" {
		st.Layout.RightTab = "tasks"
	}
	if st.Advanced.LogLevel == "" {
		st.Advanced.LogLevel = "info"
	}
}

// migrateLegacyIntoSettings 首次生成 settings.json 时把散落配置迁入（不丢数据）。
func (s *Server) migrateLegacyIntoSettings(st *Settings) {
	// app_state.json：主题/字号/权限/高级模式/免打扰/扩展/预设
	if _, err := os.Stat(s.resolveAppStatePath()); err == nil {
		// 老用户：已用过 app，不再弹新手引导
		st.General.Onboarded = true
	}
	app := s.snapshotAppState()
	st.Appearance.Theme = app.Theme
	st.Appearance.Scale = app.Scale
	st.Appearance.ReduceMotion = app.ReduceMotion
	st.Appearance.ProMode = app.ProMode
	st.Agent.DefaultPerm = app.DefaultPerm
	st.Proactive.QuietHoursEnabled = app.QuietHoursEnabled
	st.Proactive.QuietStart = app.QuietStart
	st.Proactive.QuietEnd = app.QuietEnd
	st.Proactive.FocusDND = app.FocusDND
	st.Proactive.StartOnBriefing = app.StartOnBriefing
	st.Extensions.HiddenExtensions = app.HiddenExtensions
	st.Extensions.EnabledPresets = app.EnabledPresets

	// pet_state.json：桌宠气泡/皮肤
	s.petMu.Lock()
	s.loadPetLocked()
	st.Pet.BubbleEnabled = s.petState.BubbleEnabled
	st.Pet.SkinID = s.petState.SkinID
	st.Pet.Visible = s.petState.Visible
	s.petMu.Unlock()

	// perception.json：感知开关（默认全关的授权状态原样迁入）
	st.Perception = s.perceptionSettings()
}

func (s *Server) loadSettingsLocked() {
	if s.settingsLoaded {
		// 手改热生效：mtime 变了就重读
		if info, err := os.Stat(s.resolveSettingsPath()); err == nil &&
			info.ModTime().After(s.settingsMtime) {
			s.readSettingsFileLocked()
		}
		return
	}
	s.settingsLoaded = true
	path := s.resolveSettingsPath()
	if _, err := os.Stat(path); err != nil {
		st := defaultSettings()
		s.migrateLegacyIntoSettings(&st)
		st.normalize()
		s.settings = st
		s.saveSettingsLocked()
		return
	}
	s.settings = defaultSettings()
	s.readSettingsFileLocked()
}

func (s *Server) readSettingsFileLocked() {
	path := s.resolveSettingsPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if info, err := os.Stat(path); err == nil {
		s.settingsMtime = info.ModTime()
	}
	var generic any
	if json.Unmarshal(raw, &generic) != nil {
		return // 手改写坏了：保留内存中的上一份可用设置，不覆盖文件
	}
	var removed []string
	generic = stripSensitiveKeys(generic, "", &removed)
	clean, err := json.Marshal(generic)
	if err != nil {
		return
	}
	st := defaultSettings()
	if json.Unmarshal(clean, &st) != nil {
		return
	}
	st.normalize()
	s.settings = st
	if len(removed) > 0 {
		// 把剔除敏感项后的版本写回，避免明文留在文件里
		s.saveSettingsLocked()
	}
}

func (s *Server) saveSettingsLocked() {
	path := s.resolveSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		_ = os.WriteFile(path, raw, 0o644)
	} else if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		_ = os.WriteFile(path, raw, 0o644)
	}
	if info, err := os.Stat(path); err == nil {
		s.settingsMtime = info.ModTime()
	} else {
		s.settingsMtime = time.Now()
	}
}

// mirrorSettingsToLegacy 把 settings 中与旧文件重叠的字段同步回去，
// 让仍读 app_state/pet/perception 的既有逻辑热生效、不丢数据。
func (s *Server) mirrorSettingsToLegacy(st Settings) {
	s.appStateMu.Lock()
	s.loadAppStateLocked()
	s.appState.Theme = st.Appearance.Theme
	s.appState.Scale = st.Appearance.Scale
	s.appState.ReduceMotion = st.Appearance.ReduceMotion
	s.appState.ProMode = st.Appearance.ProMode
	s.appState.DefaultPerm = st.Agent.DefaultPerm
	s.appState.QuietHoursEnabled = st.Proactive.QuietHoursEnabled
	s.appState.QuietStart = st.Proactive.QuietStart
	s.appState.QuietEnd = st.Proactive.QuietEnd
	s.appState.FocusDND = st.Proactive.FocusDND
	s.appState.StartOnBriefing = st.Proactive.StartOnBriefing
	s.appState.HiddenExtensions = append([]string(nil), st.Extensions.HiddenExtensions...)
	s.appState.EnabledPresets = append([]string(nil), st.Extensions.EnabledPresets...)
	s.normalizeAppStateLocked()
	s.saveAppStateLocked()
	s.appStateMu.Unlock()

	s.petMu.Lock()
	s.loadPetLocked()
	s.petState.BubbleEnabled = st.Pet.BubbleEnabled
	// settings.json 里的 flint-ember 是旧默认（无选择入口时写入），不覆盖
	// pet_state.json 已迁移/显式选择的皮肤；显式选余烬球走 /api/pet/config。
	if st.Pet.SkinID != "" && st.Pet.SkinID != "flint-ember" {
		s.petState.SkinID = st.Pet.SkinID
	}
	s.savePetLocked()
	s.petMu.Unlock()

	s.percMu.Lock()
	s.loadPerceptionLocked()
	s.perc.settings = st.Perception
	s.savePerceptionLocked()
	s.percMu.Unlock()

	if s.agent != nil && st.Agent.DefaultPerm != "" {
		_ = s.agent.SetPermissionMode(st.Agent.DefaultPerm)
	}
}

// mirrorAppStateToSettings 旧入口（PATCH /api/app/state）改的值同步进 settings.json。
func (s *Server) mirrorAppStateToSettings(app AppState) {
	s.settingsMu.Lock()
	s.loadSettingsLocked()
	s.settings.Appearance.Theme = app.Theme
	s.settings.Appearance.Scale = app.Scale
	s.settings.Appearance.ReduceMotion = app.ReduceMotion
	s.settings.Appearance.ProMode = app.ProMode
	s.settings.Agent.DefaultPerm = app.DefaultPerm
	s.settings.Proactive.QuietHoursEnabled = app.QuietHoursEnabled
	s.settings.Proactive.QuietStart = app.QuietStart
	s.settings.Proactive.QuietEnd = app.QuietEnd
	s.settings.Proactive.FocusDND = app.FocusDND
	s.settings.Proactive.StartOnBriefing = app.StartOnBriefing
	s.settings.Extensions.HiddenExtensions = append([]string(nil), app.HiddenExtensions...)
	s.settings.Extensions.EnabledPresets = append([]string(nil), app.EnabledPresets...)
	s.settings.normalize()
	s.saveSettingsLocked()
	s.settingsMu.Unlock()
}

func (s *Server) snapshotSettings() Settings {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	s.loadSettingsLocked()
	return s.settings
}

func (s *Server) settingsResponse(extra map[string]any) map[string]any {
	out := map[string]any{
		"settings":                s.snapshotSettings(),
		"path":                    s.resolveSettingsPath(),
		"restart_required_fields": restartRequiredFields,
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	// GET 触发手改热重载并镜像到旧存储
	st := s.snapshotSettings()
	s.mirrorSettingsToLegacy(st)
	writeJSON(w, http.StatusOK, s.settingsResponse(nil))
}

func (s *Server) handleSettingsPatch(w http.ResponseWriter, r *http.Request) {
	var generic map[string]any
	if err := readJSONBody(r, &generic); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// 允许 {settings:{...}} 或直接传分类补丁
	if inner, ok := generic["settings"].(map[string]any); ok {
		generic = inner
	}
	var removed []string
	cleaned := stripSensitiveKeys(generic, "", &removed)
	patchRaw, err := json.Marshal(cleaned)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	s.settingsMu.Lock()
	s.loadSettingsLocked()
	// 深合并：先把现有设置序列化，再用补丁覆盖对应键，最后整体反序列化
	baseRaw, _ := json.Marshal(s.settings)
	var base map[string]any
	_ = json.Unmarshal(baseRaw, &base)
	var patch map[string]any
	_ = json.Unmarshal(patchRaw, &patch)
	// 旧客户端/手改补丁里的旧键翻译成新键（新键优先）
	if agentPatch, ok := patch["agent"].(map[string]any); ok {
		for legacyKey, newKey := range map[string]string{
			"approval_modal":    "approval_reminder",
			"interview_default": "auto_interview",
		} {
			if legacy, hasLegacy := agentPatch[legacyKey]; hasLegacy {
				if _, hasNew := agentPatch[newKey]; !hasNew {
					agentPatch[newKey] = legacy
				}
				delete(agentPatch, legacyKey)
			}
		}
	}
	deepMerge(base, patch)
	mergedRaw, _ := json.Marshal(base)
	var next Settings
	if err := json.Unmarshal(mergedRaw, &next); err != nil {
		s.settingsMu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "设置格式不对：" + err.Error()})
		return
	}
	next.normalize()
	s.settings = next
	s.saveSettingsLocked()
	s.settingsMu.Unlock()

	s.mirrorSettingsToLegacy(next)
	extra := map[string]any{"ok": true}
	if len(removed) > 0 {
		extra["ignored_sensitive_keys"] = removed
	}
	writeJSON(w, http.StatusOK, s.settingsResponse(extra))
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if vm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				deepMerge(dm, vm)
				continue
			}
		}
		dst[k] = v
	}
}
