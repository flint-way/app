package server

// 感知 + 记忆人格（feat/perception-memory）。
//
// 隐私红线（硬约束）：
//   - 感知默认全关，逐项授权开关（前台应用 / 剪贴板 / 屏幕 / 记忆抽取 /
//     主动提议各自独立），一键暂停全部感知（paused 覆盖一切）。
//   - 敏感应用黑名单（密码管理器 / 银行支付等 + 用户自定义）：命中即
//     不采集窗口标题、不读剪贴板，已有快照立即清空。
//   - 全部本地存储（perception.json 与既有 personal 目录同处），
//     感知快照只留内存中的最近状态，不落盘、不进历史。
//   - 面板明示正在采集什么（/api/perception/status）。
//
// 上下文注入：感知快照 + 相关性召回的记忆只进「上下文尾注」——
// RunMiddleware 在每次 Run 前把尾注作为 system 消息追加到消息列表
// 尾部、Run 结束后移除，绝不进稳定前缀（SystemPrompt），保 Prompt
// Cache；尾注不落会话历史（崩溃残留带 marker 可识别）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	agent2 "github.com/flint-way/core/agent"

	"github.com/flint-way/app/internal/capability"
)

// PerceptionSettings 感知逐项授权开关（默认全关）。
type PerceptionSettings struct {
	ForegroundEnabled    bool     `json:"foreground_enabled"`     // 前台应用 + 窗口标题
	ClipboardEnabled     bool     `json:"clipboard_enabled"`      // 剪贴板上下文（仅最近一条摘要）
	ScreenEnabled        bool     `json:"screen_enabled"`         // 允许桌宠/快捷入口触发截屏理解
	MemoryExtractEnabled bool     `json:"memory_extract_enabled"` // 从对话/感知沉淀记忆候选
	ProactiveEnabled     bool     `json:"proactive_enabled"`      // 基于感知主动提议（走既有门控）
	Paused               bool     `json:"paused"`                 // 一键暂停全部感知
	BlacklistExtra       []string `json:"blacklist_extra,omitempty"`
	DwellMinutes         int      `json:"dwell_minutes,omitempty"` // 长时间停留提议阈值，默认 45
}

// anyEnabled 是否有任一采集项开启（不含暂停判断）。
func (st PerceptionSettings) anyEnabled() bool {
	return st.ForegroundEnabled || st.ClipboardEnabled || st.ScreenEnabled ||
		st.MemoryExtractEnabled || st.ProactiveEnabled
}

// collecting 某项当前是否真的在采集（开关开且未暂停）。
func (st PerceptionSettings) collecting(on bool) bool { return on && !st.Paused }

// ForegroundSnapshot 前台应用感知快照（仅内存）。
type ForegroundSnapshot struct {
	App       string    `json:"app"`
	Title     string    `json:"title"`
	Since     time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// ClipboardSnapshot 剪贴板感知快照（仅最近一条摘要，仅内存）。
type ClipboardSnapshot struct {
	Kind      string    `json:"kind"`
	Preview   string    `json:"preview"`
	Hash      string    `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// perceptionState 感知运行时状态（percMu 保护）。
type perceptionState struct {
	settings     PerceptionSettings
	loaded       bool
	foreground   *ForegroundSnapshot
	clipboard    *ClipboardSnapshot
	blocked      bool   // 当前前台命中黑名单（不采集）
	blockedApp   string // 仅记类别提示，不记标题
	lastScreenAt time.Time
	// 主动提议去重：dwell 已提议的 app+日期、剪贴板报错已提议的 hash。
	dwellProposed map[string]bool
	clipProposed  map[string]bool
	// 感知沉淀候选去重：app -> 上次沉淀日期。
	appCandidateDay map[string]string
}

// defaultSensitiveApps 敏感应用黑名单（进程名/应用名子串，大小写不敏感）。
var defaultSensitiveApps = []string{
	// 密码管理器 / 钥匙串
	"1password", "keepass", "bitwarden", "lastpass", "enpass", "dashlane",
	"roboform", "authy", "keychain", "钥匙串", "密码管理器",
	// 银行 / 支付
	"银行", "bank", "alipay", "支付宝", "云闪付", "unionpay", "银联",
	"paypal", "venmo", "wise", "revolut",
	// 证券 / 加密钱包
	"同花顺", "东方财富", "metamask", "ledger", "trezor",
}

// sensitiveTitleKeywords 窗口标题强敏感词（命中即不采集标题与剪贴板）。
var sensitiveTitleKeywords = []string{
	"网上银行", "支付密码", "登录密码", "password manager",
	"1password", "keepass", "bitwarden",
}

// isSensitiveApp 判断前台应用/标题是否命中黑名单（默认 + 用户自定义）。
// app 匹配默认表与自定义表；title 只匹配强敏感词与自定义表，避免误伤。
func isSensitiveApp(app, title string, extra []string) bool {
	appLow := strings.ToLower(strings.TrimSpace(app))
	titleLow := strings.ToLower(strings.TrimSpace(title))
	for _, kw := range defaultSensitiveApps {
		if appLow != "" && strings.Contains(appLow, strings.ToLower(kw)) {
			return true
		}
	}
	for _, kw := range sensitiveTitleKeywords {
		if titleLow != "" && strings.Contains(titleLow, strings.ToLower(kw)) {
			return true
		}
	}
	for _, kw := range extra {
		kw = strings.ToLower(strings.TrimSpace(kw))
		if kw == "" {
			continue
		}
		if (appLow != "" && strings.Contains(appLow, kw)) ||
			(titleLow != "" && strings.Contains(titleLow, kw)) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// 设置加载/保存（本地 perception.json）
// ---------------------------------------------------------------------------

func (s *Server) loadPerceptionLocked() {
	if s.perc.loaded {
		return
	}
	s.perc.loaded = true
	s.perc.settings = PerceptionSettings{DwellMinutes: 45}
	raw, err := os.ReadFile(filepath.Join(s.resolvePersonalDir(), "perception.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &s.perc.settings)
	}
	if s.perc.settings.DwellMinutes <= 0 {
		s.perc.settings.DwellMinutes = 45
	}
	if s.perc.dwellProposed == nil {
		s.perc.dwellProposed = map[string]bool{}
	}
	if s.perc.clipProposed == nil {
		s.perc.clipProposed = map[string]bool{}
	}
	if s.perc.appCandidateDay == nil {
		s.perc.appCandidateDay = map[string]string{}
	}
}

func (s *Server) savePerceptionLocked() {
	writeJSONAtomically(filepath.Join(s.resolvePersonalDir(), "perception.json"), s.perc.settings)
}

// perceptionSettings 返回当前设置副本。
func (s *Server) perceptionSettings() PerceptionSettings {
	s.percMu.Lock()
	defer s.percMu.Unlock()
	s.loadPerceptionLocked()
	return s.perc.settings
}

func (s *Server) perceptionNow() time.Time {
	if s.percNow != nil {
		return s.percNow()
	}
	return time.Now()
}

// ---------------------------------------------------------------------------
// 宿主感知读取（前台窗口 / 剪贴板 / 截屏，经 Host 桥；无宿主明示降级）
// ---------------------------------------------------------------------------

// hostCallResult 调用宿主并取结果（callHost 的带返回值版本）。
func (s *Server) hostCallResult(action string, args map[string]any) (map[string]any, error) {
	h := s.currentHost()
	if h == nil || !h.Available() {
		return nil, ErrNativeUnavailable
	}
	return h.Call(action, args)
}

func hostString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// readForeground 经宿主读前台应用+窗口标题。supported=false 表示平台
// 暂不支持（降级明示），err 表示本次读取失败（如 macOS 辅助功能未授权）。
func (s *Server) readForeground() (app, title string, supported bool, err error) {
	if s.percForegroundFn != nil {
		return s.percForegroundFn()
	}
	res, err := s.hostCallResult("perception.foreground", nil)
	if err != nil {
		return "", "", false, err
	}
	if v, ok := res["supported"].(bool); ok && !v {
		return "", "", false, nil
	}
	return hostString(res, "process"), hostString(res, "title"), true, nil
}

func (s *Server) readClipboardText() (string, error) {
	if s.percClipboardFn != nil {
		return s.percClipboardFn()
	}
	res, err := s.hostCallResult("clipboard.read", nil)
	if err != nil {
		return "", err
	}
	return hostString(res, "text"), nil
}

// ---------------------------------------------------------------------------
// 感知巡检（单 tick 可测；watcher 周期调用）
// ---------------------------------------------------------------------------

// perceptionTick 执行一轮感知采集。门控顺序：暂停/开关 → 黑名单 → 采集。
// 黑名单命中时清空快照且不读剪贴板。
func (s *Server) perceptionTick() {
	st := s.perceptionSettings()
	if st.Paused || (!st.ForegroundEnabled && !st.ClipboardEnabled) {
		return
	}

	// 前台应用（剪贴板黑名单判断也需要它，故任一开启都先探前台；
	// 仅剪贴板开启时探到的应用名只用于黑名单过滤，不进快照/尾注）。
	app, title, supported, err := s.readForeground()
	blocked := false
	if err == nil && supported && (app != "" || title != "") {
		blocked = isSensitiveApp(app, title, st.BlacklistExtra)
	}

	now := s.perceptionNow()
	s.percMu.Lock()
	s.loadPerceptionLocked()
	if blocked {
		s.perc.blocked = true
		s.perc.blockedApp = "敏感应用（黑名单）"
		s.perc.foreground = nil
		s.perc.clipboard = nil
		s.percMu.Unlock()
		return
	}
	s.perc.blocked = false
	s.perc.blockedApp = ""
	if st.ForegroundEnabled && err == nil && supported && app != "" {
		if s.perc.foreground == nil || s.perc.foreground.App != app {
			s.perc.foreground = &ForegroundSnapshot{App: app, Title: title, Since: now, UpdatedAt: now}
		} else {
			s.perc.foreground.Title = title
			s.perc.foreground.UpdatedAt = now
		}
	} else if !st.ForegroundEnabled {
		s.perc.foreground = nil
	}
	s.percMu.Unlock()

	if st.ClipboardEnabled {
		s.perceptionClipboardTick(st, app)
	}
	s.perceptionProactiveCheck(st, now)
}

// perceptionClipboardTick 读剪贴板并更新摘要快照（敏感文本不采集）。
func (s *Server) perceptionClipboardTick(st PerceptionSettings, foregroundApp string) {
	text, err := s.readClipboardText()
	if err != nil {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 64*1024 {
		return
	}
	if isSensitiveClipboardText(text, foregroundApp) {
		return
	}
	sum := sha256.Sum256([]byte(text))
	hash := hex.EncodeToString(sum[:8])
	kind, _ := ClassifyClipboardText(text)
	preview := truncateRunes(strings.ReplaceAll(text, "\n", " "), 96)

	s.percMu.Lock()
	s.loadPerceptionLocked()
	changed := s.perc.clipboard == nil || s.perc.clipboard.Hash != hash
	if changed {
		s.perc.clipboard = &ClipboardSnapshot{
			Kind: kind, Preview: preview, Hash: hash, UpdatedAt: s.perceptionNow(),
		}
	}
	s.percMu.Unlock()

	// 剪贴板出现报错文本 → 主动提议帮忙（走既有 proactive 门控）。
	if changed && kind == "error" && st.collecting(st.ProactiveEnabled) {
		s.percMu.Lock()
		seen := s.perc.clipProposed[hash]
		if !seen {
			s.perc.clipProposed[hash] = true
		}
		s.percMu.Unlock()
		if !seen {
			s.TriggerProactive("event", "剪贴板出现报错文本", "",
				"看到你刚复制了一段报错信息，需要我帮你诊断原因并给出修复建议吗？打开 Flintway 把它发给我就行。",
				"需要帮忙看报错吗？", "")
			s.SetPetStateActionIfIdle("listening", "复制了报错？点我可以帮你看~", "", "proactive")
		}
	}
}

// perceptionProactiveCheck 长时间停留在同一应用 → 提议帮忙/休息 +
// 感知沉淀「常用应用」记忆候选（均受各自开关门控、按天去重）。
func (s *Server) perceptionProactiveCheck(st PerceptionSettings, now time.Time) {
	s.percMu.Lock()
	s.loadPerceptionLocked()
	fg := s.perc.foreground
	var app string
	var dwell time.Duration
	if fg != nil {
		app = fg.App
		dwell = now.Sub(fg.Since)
	}
	threshold := time.Duration(st.DwellMinutes) * time.Minute
	if app == "" || dwell < threshold {
		s.percMu.Unlock()
		return
	}
	day := now.Format("2006-01-02")
	key := app + "|" + day
	propose := st.collecting(st.ProactiveEnabled) && !s.perc.dwellProposed[key]
	if propose {
		s.perc.dwellProposed[key] = true
	}
	candidate := st.collecting(st.MemoryExtractEnabled) && s.perc.appCandidateDay[app] != day
	if candidate {
		s.perc.appCandidateDay[app] = day
	}
	s.percMu.Unlock()

	if propose {
		mins := int(dwell.Minutes())
		s.TriggerProactive("event", "长时间停留在同一应用", "",
			fmt.Sprintf("你已经在 %s 里待了约 %d 分钟，需要我帮忙处理手头的事，或者提醒你起来活动一下吗？", app, mins),
			"需要帮忙吗？", "")
		s.SetPetStateActionIfIdle("listening", fmt.Sprintf("在 %s 待了好久啦，需要帮忙吗？", app), "", "proactive")
	}
	if candidate {
		s.addMemoryCandidate("工作", "工作时常用应用："+app, "perception")
	}
}

// startPerception 启动感知 watcher + 注册尾注中间件（New 时调用）。
// watcher 常驻但每 tick 先查开关：全关/暂停时零采集、零宿主调用。
func (s *Server) startPerception() {
	if s.agent != nil {
		s.agent.UseRunMiddleware(s.perceptionTailMiddleware)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.percMu.Lock()
	s.percCancel = cancel
	s.percMu.Unlock()
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.perceptionTick()
			}
		}
	}()
}

func (s *Server) stopPerception() {
	s.percMu.Lock()
	cancel := s.percCancel
	s.percCancel = nil
	s.percMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ---------------------------------------------------------------------------
// 上下文尾注：感知快照 + 相关性召回记忆（绝不进稳定前缀）
// ---------------------------------------------------------------------------

const perceptionTailMarker = "[flintway:perception-tail]"

// buildTailNote 构造本轮尾注：功能开关动态状态（capability 清单的
// 动态部分，稳定清单本体在系统提示前缀）+ 感知快照 + 相关性召回记忆。
// 记忆召回与感知开关无关（记忆是用户已确认沉淀的数据），但暂停感知
// 时只保留记忆召回、不带感知快照。
func (s *Server) buildTailNote(input string) string {
	st := s.perceptionSettings()
	lines := []string{capability.StateNote(s.capabilityState(st))}

	if !st.Paused {
		s.percMu.Lock()
		fg := s.perc.foreground
		clip := s.perc.clipboard
		blocked := s.perc.blocked
		s.percMu.Unlock()
		if st.ForegroundEnabled && fg != nil && !blocked {
			line := "用户当前前台应用：" + fg.App
			if fg.Title != "" {
				line += "（窗口：" + truncateRunes(fg.Title, 80) + "）"
			}
			if dwell := s.perceptionNow().Sub(fg.Since); dwell >= time.Minute {
				line += fmt.Sprintf("，已停留约 %d 分钟", int(dwell.Minutes()))
			}
			lines = append(lines, line)
		}
		if st.ClipboardEnabled && clip != nil && !blocked {
			lines = append(lines, fmt.Sprintf("用户剪贴板最近复制了 %s 内容：%s", clip.Kind, clip.Preview))
		}
	}

	if recalled := s.recallMemories(input, 5); len(recalled) > 0 {
		lines = append(lines, "与本轮相关的长期记忆（用户已确认，可自然运用、不要逐条复述）：")
		for _, m := range recalled {
			lines = append(lines, fmt.Sprintf("- [%s] %s", m.Category, m.Content))
		}
	}

	return perceptionTailMarker + "\n【上下文尾注（仅本轮上下文，非用户发言）】\n" +
		strings.Join(lines, "\n")
}

// perceptionTailMiddleware 把尾注追加到消息列表尾部（system 角色），
// Run 结束后移除：稳定前缀（SystemPrompt + 历史）逐字节不变，
// 尾注不进会话历史。
func (s *Server) perceptionTailMiddleware(next agent2.RunNext) agent2.RunNext {
	return func(ctx context.Context, req *agent2.RunRequest) (*agent2.RunResult, error) {
		note := ""
		if req != nil {
			note = s.buildTailNote(req.Input)
		}
		if note == "" || s.agent == nil {
			res, err := next(ctx, req)
			s.afterChatExtract(req)
			return res, err
		}
		s.agent.Messages = append(s.agent.Messages, agent2.Message{
			Role:    "system",
			Message: note,
		})
		res, err := next(ctx, req)
		// 移除尾注（含崩溃残留的旧尾注一并清理），保持历史干净。
		msgs := s.agent.Messages[:0]
		for _, m := range s.agent.Messages {
			if m.Role == "system" && strings.HasPrefix(m.Message, perceptionTailMarker) {
				continue
			}
			msgs = append(msgs, m)
		}
		s.agent.Messages = msgs
		s.afterChatExtract(req)
		return res, err
	}
}

// ---------------------------------------------------------------------------
// 记忆相关性召回（本地规则打分，无模型依赖）
// ---------------------------------------------------------------------------

// tokenizeForRecall 切分召回词元：拉丁词 + CJK 二元组。
func tokenizeForRecall(text string) map[string]bool {
	out := map[string]bool{}
	var word []rune
	var cjk []rune
	flushWord := func() {
		if len(word) >= 2 {
			out[strings.ToLower(string(word))] = true
		}
		word = word[:0]
	}
	flushCJK := func() {
		for i := 0; i+1 < len(cjk); i++ {
			out[string(cjk[i:i+2])] = true
		}
		if len(cjk) == 1 {
			out[string(cjk)] = true
		}
		cjk = cjk[:0]
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			word = append(word, r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	return out
}

// recallMemories 按与输入的相关性召回记忆：词元重叠为主、权重为辅；
// 无相关命中时回退最近 3 条偏好/事实，保证「越用越懂」不断档。
func (s *Server) recallMemories(input string, limit int) []PersonalMemory {
	if limit <= 0 {
		limit = 5
	}
	s.personalMu.Lock()
	s.loadPersonalLocked()
	memories := append([]PersonalMemory(nil), s.memories...)
	s.personalMu.Unlock()
	if len(memories) == 0 {
		return nil
	}
	inputTokens := tokenizeForRecall(input)
	type scored struct {
		mem   PersonalMemory
		score int
		idx   int
	}
	var hits []scored
	for i, m := range memories {
		score := 0
		for tok := range tokenizeForRecall(m.Content + " " + m.Category + " " + strings.Join(m.Tags, " ")) {
			if inputTokens[tok] {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{mem: m, score: score*10 + m.Weight, idx: i})
		}
	}
	if len(hits) == 0 {
		// 回退：最近沉淀的偏好/事实（memories 按新→旧排列）。
		var out []PersonalMemory
		for _, m := range memories {
			if m.Category == "偏好" || m.Category == "事实" {
				out = append(out, m)
				if len(out) >= 3 {
					break
				}
			}
		}
		return out
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].idx < hits[j].idx
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]PersonalMemory, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.mem)
	}
	return out
}

// ---------------------------------------------------------------------------
// HTTP：/api/perception/*
// ---------------------------------------------------------------------------

func (s *Server) registerPerceptionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/perception/status", s.handlePerceptionStatus)
	mux.HandleFunc("PUT /api/perception/settings", s.handlePerceptionSettingsPut)
	mux.HandleFunc("POST /api/perception/pause", s.handlePerceptionPause)
	mux.HandleFunc("POST /api/perception/screen-look", s.handlePerceptionScreenLook)
	mux.HandleFunc("PUT /api/personal/memories/{id}", s.handlePersonalMemoryUpdate)
}

// perceptionCapabilities 平台能力明示（降级说明随状态一起返回）。
func (s *Server) perceptionCapabilities() map[string]any {
	hostOK := false
	if h := s.currentHost(); h != nil && h.Available() {
		hostOK = true
	}
	foreground := "unsupported"
	screen := "unsupported"
	switch runtime.GOOS {
	case "windows":
		foreground, screen = "supported", "supported"
	case "darwin":
		// 前台窗口需辅助功能权限、截屏需屏幕录制权限，未授权时读取失败并明示。
		foreground, screen = "permission_required", "permission_required"
	}
	if !hostOK {
		foreground, screen = "no_host", "no_host"
	}
	return map[string]any{
		"platform":   runtime.GOOS,
		"host":       hostOK,
		"foreground": foreground,
		"screen":     screen,
		"clipboard":  map[bool]string{true: "supported", false: "no_host"}[hostOK],
	}
}

// handlePerceptionStatus 面板状态：设置 + 正在采集什么 + 平台能力。
func (s *Server) handlePerceptionStatus(w http.ResponseWriter, r *http.Request) {
	st := s.perceptionSettings()
	s.percMu.Lock()
	fg, clip, blocked := s.perc.foreground, s.perc.clipboard, s.perc.blocked
	lastScreen := s.perc.lastScreenAt
	s.percMu.Unlock()

	collecting := []string{}
	if st.collecting(st.ForegroundEnabled) && !blocked {
		collecting = append(collecting, "foreground")
	}
	if st.collecting(st.ClipboardEnabled) && !blocked {
		collecting = append(collecting, "clipboard")
	}
	if st.collecting(st.MemoryExtractEnabled) {
		collecting = append(collecting, "memory_extract")
	}
	if st.collecting(st.ProactiveEnabled) {
		collecting = append(collecting, "proactive")
	}

	resp := map[string]any{
		"settings":     st,
		"collecting":   collecting,
		"blocked":      blocked,
		"capabilities": s.perceptionCapabilities(),
		"blacklist":    defaultSensitiveApps,
	}
	if fg != nil && st.collecting(st.ForegroundEnabled) {
		resp["foreground"] = map[string]any{
			"app":           fg.App,
			"title":         fg.Title,
			"since":         fg.Since.Format("15:04:05"),
			"dwell_minutes": int(s.perceptionNow().Sub(fg.Since).Minutes()),
		}
	}
	if clip != nil && st.collecting(st.ClipboardEnabled) {
		resp["clipboard"] = map[string]any{
			"kind":    clip.Kind,
			"preview": clip.Preview,
			"at":      clip.UpdatedAt.Format("15:04:05"),
		}
	}
	if !lastScreen.IsZero() {
		resp["last_screen_look_at"] = lastScreen.Format("2006-01-02 15:04:05")
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePerceptionSettingsPut(w http.ResponseWriter, r *http.Request) {
	var patch PerceptionSettings
	if err := readJSONBody(r, &patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.percMu.Lock()
	s.loadPerceptionLocked()
	if patch.DwellMinutes <= 0 {
		patch.DwellMinutes = s.perc.settings.DwellMinutes
	}
	// 清理自定义黑名单空项。
	extra := patch.BlacklistExtra[:0]
	for _, kw := range patch.BlacklistExtra {
		if strings.TrimSpace(kw) != "" {
			extra = append(extra, strings.TrimSpace(kw))
		}
	}
	patch.BlacklistExtra = extra
	s.perc.settings = patch
	s.savePerceptionLocked()
	// 关停/暂停立即清快照，不留残影。
	if patch.Paused || !patch.ForegroundEnabled {
		s.perc.foreground = nil
	}
	if patch.Paused || !patch.ClipboardEnabled {
		s.perc.clipboard = nil
	}
	st := s.perc.settings
	s.percMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": st})
}

// handlePerceptionPause 一键暂停/恢复全部感知。
func (s *Server) handlePerceptionPause(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paused *bool `json:"paused"`
	}
	_ = readJSONBody(r, &req)
	s.percMu.Lock()
	s.loadPerceptionLocked()
	if req.Paused != nil {
		s.perc.settings.Paused = *req.Paused
	} else {
		s.perc.settings.Paused = !s.perc.settings.Paused
	}
	if s.perc.settings.Paused {
		s.perc.foreground = nil
		s.perc.clipboard = nil
	}
	s.savePerceptionLocked()
	paused := s.perc.settings.Paused
	s.percMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": paused})
}

// handlePerceptionScreenLook 「看看我的屏幕」：用户主动触发（explicit）
// 视为单次授权；桌宠/快捷入口触发（explicit=false）需 screen 开关开启
// 且未暂停。截屏经宿主完成，图片作为附件回前端走既有多模态对话路径；
// 平台不支持/无权限时明示降级，不伪造理解结果。
func (s *Server) handlePerceptionScreenLook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Explicit bool   `json:"explicit"`
		Question string `json:"question"`
	}
	_ = readJSONBody(r, &req)
	st := s.perceptionSettings()
	if st.Paused {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "感知已一键暂停，恢复后才能截屏理解",
		})
		return
	}
	if !req.Explicit && !st.ScreenEnabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "屏幕感知未授权：请在感知面板开启「屏幕理解」，或点击「看看我的屏幕」单次授权",
		})
		return
	}
	// 敏感应用前台时拒绝截屏（黑名单红线同样适用于屏幕）。
	if app, title, supported, err := s.readForeground(); err == nil && supported &&
		isSensitiveApp(app, title, st.BlacklistExtra) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "当前前台是敏感应用（黑名单），已拒绝截屏",
		})
		return
	}
	res, err := s.hostCallResult("screen.capture", nil)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "截屏不可用（降级）：" + err.Error(),
		})
		return
	}
	url := hostString(res, "url")
	if url == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "截屏不可用（降级）：宿主未返回图片",
		})
		return
	}
	s.percMu.Lock()
	s.loadPerceptionLocked()
	s.perc.lastScreenAt = s.perceptionNow()
	s.percMu.Unlock()
	question := strings.TrimSpace(req.Question)
	if question == "" {
		question = "看看我的屏幕，我正在做什么？有什么可以帮我的？"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"question": question,
		"attachment": map[string]any{
			"url":  url,
			"name": hostString(res, "name"),
			"mime": "image/png",
			"type": "image",
		},
	})
}
