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
	// Persona 用户自定义人设/系统提示追加：拼入系统提示（见
	// personalPromptLocked），agent 经 manage_settings 工具修改
	// （L1 审批），也可手改 settings.json。空=默认人设。
	Persona string `json:"persona,omitempty"`
	// SystemPrompt 用户/agent 自定义基础系统提示（整体替换默认桌面
	// 提示，能力清单仍强制注入）。空=默认。manage_settings 审批后写入。
	SystemPrompt string `json:"system_prompt,omitempty"`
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

// isSensitiveSettingsKey 判断键名是否敏感。先归一化再匹配，防大小写/
// 分隔符/驼峰绕过：API-KEY、api.key、apiKey、PrivateKey、x-auth-token
// 都要命中；同时按词元匹配避免误伤 author/monkey 这类含子串的普通键。
func isSensitiveSettingsKey(key string) bool {
	// 驼峰拆词 + 非字母数字作分隔符，统一小写词元。
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	var prev rune
	for _, r := range key {
		switch {
		case r >= 'A' && r <= 'Z':
			if prev >= 'a' && prev <= 'z' {
				flush()
			}
			cur.WriteRune(r)
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			cur.WriteRune(r)
		default:
			flush()
		}
		prev = r
	}
	flush()
	joined := strings.Join(tokens, "")
	for _, hint := range []string{
		"apikey", "accesstoken", "refreshtoken", "authtoken", "idtoken",
		"privatekey", "accesskey", "secretkey", "clientsecret",
		"authorization", "bearer", "credential", "credentials",
		"password", "passwd", "passphrase", "token", "secret",
	} {
		if strings.Contains(joined, hint) {
			return true
		}
	}
	for _, tok := range tokens {
		switch tok {
		case "auth", "pwd", "cookie", "session", "signing", "encryption":
			return true
		}
	}
	// 裸 key 本身（如 {"key": "sk-..."}）也按敏感处理。
	return joined == "key"
}

// stripSensitiveKeys 递归剔除敏感键（任意嵌套层级/数组内对象），
// 返回被剔除的键路径。
func stripSensitiveKeys(v any, prefix string, removed *[]string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if isSensitiveSettingsKey(k) {
				*removed = append(*removed, prefix+k)
				continue
			}
			out[k] = stripSensitiveKeys(val, prefix+k+".", removed)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = stripSensitiveKeys(t[i], prefix, removed)
		}
		return out
	default:
		return v
	}
}

// extractUnknownSettings 从已剔敏感键的通用 map 里摘出结构体不认识的
// 未知键（含已知分类下的未知子键），供落盘/GET 原样保留。已知键集合
// 以 defaultSettings 序列化结果为准，与结构体定义自动同步。
func extractUnknownSettings(generic map[string]any) map[string]any {
	raw, _ := json.Marshal(defaultSettings())
	var known map[string]any
	_ = json.Unmarshal(raw, &known)
	// 旧键由 UnmarshalJSON 迁移，不算未知、也不保留。
	if agent, ok := known["agent"].(map[string]any); ok {
		agent["approval_modal"] = nil
		agent["interview_default"] = nil
	}
	var walk func(g, k map[string]any) map[string]any
	walk = func(g, k map[string]any) map[string]any {
		var extra map[string]any
		for key, val := range g {
			kv, isKnown := k[key]
			if !isKnown {
				if extra == nil {
					extra = map[string]any{}
				}
				extra[key] = val
				continue
			}
			gm, gIsMap := val.(map[string]any)
			km, kIsMap := kv.(map[string]any)
			if gIsMap && kIsMap {
				if sub := walk(gm, km); len(sub) > 0 {
					if extra == nil {
						extra = map[string]any{}
					}
					extra[key] = sub
				}
			}
		}
		return extra
	}
	return walk(generic, known)
}

// settingsDocumentLocked 当前设置的完整文档：已知字段 + 未知键保留区。
// 调用方须持有 settingsMu。
func (s *Server) settingsDocumentLocked() map[string]any {
	doc := map[string]any{}
	if len(s.settingsExtra) > 0 {
		raw, _ := json.Marshal(s.settingsExtra)
		_ = json.Unmarshal(raw, &doc) // 深拷贝，防调用方改动保留区
	}
	raw, _ := json.Marshal(s.settings)
	var known map[string]any
	_ = json.Unmarshal(raw, &known)
	deepMerge(doc, known) // 已知字段覆盖同名未知键，嵌套未知子键保留
	return doc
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
	if info, err := os.Stat(path); err == nil {
		s.settingsMtime = info.ModTime()
	}
	// 手改写坏了：loadJSONFile 把原文件备份为 *.corrupt-<ts> 并铃铛告警，
	// 内存里保留上一份可用设置，绝不拿默认设置覆盖损坏的原文件。
	var generic any
	if !s.loadJSONFile(path, &generic) {
		return
	}
	var removed []string
	generic = stripSensitiveKeys(generic, "", &removed)
	if gm, ok := generic.(map[string]any); ok {
		s.settingsExtra = extractUnknownSettings(gm)
	}
	clean, err := json.Marshal(generic)
	if err != nil {
		return
	}
	st := defaultSettings()
	if err := json.Unmarshal(clean, &st); err != nil {
		// 语法对但字段类型不对（如 version 写成字符串）同样算损坏：备份告警。
		s.quarantineCorruptFile(path, err)
		return
	}
	st.normalize()
	s.settings = st
	if len(removed) > 0 {
		// 把剔除敏感项后的版本写回，避免明文留在文件里
		_ = s.saveSettingsLocked()
	}
}

func (s *Server) saveSettingsLocked() error {
	path := s.resolveSettingsPath()
	if err := s.writeJSONAtomically(path, s.settingsDocumentLocked()); err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil {
		s.settingsMtime = info.ModTime()
	} else {
		s.settingsMtime = time.Now()
	}
	return nil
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
	s.personaCache.Store(s.settings.Agent.Persona)
	return s.settings
}

// updatePersona 改人设并落盘（manage_settings 工具用）：失败回滚
// 内存，成功刷新缓存并同步系统提示（run 中走 pending 机制，
// 本轮结束后生效，不阻塞工具执行）。
func (s *Server) updatePersona(persona string) error {
	s.settingsMu.Lock()
	s.loadSettingsLocked()
	prev := s.settings.Agent.Persona
	s.settings.Agent.Persona = persona
	if err := s.saveSettingsLocked(); err != nil {
		s.settings.Agent.Persona = prev
		s.settingsMu.Unlock()
		return err
	}
	s.personaCache.Store(persona)
	s.settingsMu.Unlock()
	s.syncPersonalPrompt()
	return nil
}

func (s *Server) settingsResponse(extra map[string]any) map[string]any {
	s.settingsMu.Lock()
	s.loadSettingsLocked()
	doc := s.settingsDocumentLocked()
	s.settingsMu.Unlock()
	out := map[string]any{
		"settings":                doc,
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
	// PATCH 里的未知键进保留区（已剔敏感键），不被这次保存抹掉。
	prevSettings, prevExtra := s.settings, s.settingsExtra
	if unknown := extractUnknownSettings(patch); len(unknown) > 0 {
		merged := map[string]any{}
		if len(prevExtra) > 0 {
			raw, _ := json.Marshal(prevExtra)
			_ = json.Unmarshal(raw, &merged)
		}
		deepMerge(merged, unknown)
		s.settingsExtra = merged
	}
	s.settings = next
	saveErr := s.saveSettingsLocked()
	if saveErr != nil {
		// 落盘失败回滚内存：开关状态必须与后端已保存状态一致，
		// 不能内存里已改、文件里没改，下次 GET 又弹回/串值。
		s.settings, s.settingsExtra = prevSettings, prevExtra
	}
	s.settingsMu.Unlock()
	if saveErr != nil {
		// 落盘失败必须让用户知道（前端 toast），不能假装保存成功。
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存设置失败：" + saveErr.Error()})
		return
	}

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
