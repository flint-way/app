package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

// newPerceptionTestServer 隔离目录的感知测试 Server。
func newPerceptionTestServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ag := agent2.NewAgent()
	_ = ag.SetSystemPrompt("BASE_PROMPT")
	srv := New(ag, "desktop")
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	srv.personalDir = dir
	srv.bellPath = filepath.Join(dir, "bell.json")
	srv.petStatePath = filepath.Join(dir, "pet.json")
	srv.appStatePath = filepath.Join(dir, "app_state.json")
	return srv
}

func setPerceptionSettings(srv *Server, st PerceptionSettings) {
	srv.percMu.Lock()
	srv.loadPerceptionLocked()
	if st.DwellMinutes <= 0 {
		st.DwellMinutes = 45
	}
	srv.perc.settings = st
	srv.percMu.Unlock()
}

func TestPerceptionBlacklist(t *testing.T) {
	cases := []struct {
		app, title string
		extra      []string
		want       bool
	}{
		{"1Password.exe", "保险库", nil, true},
		{"KeePassXC", "", nil, true},
		{"工商银行", "账户总览", nil, true},
		{"Alipay", "", nil, true},
		{"Code.exe", "main.go - VS Code", nil, false},
		{"Chrome", "网上银行登录", nil, true},
		{"Chrome", "如何选择银行理财 - 知乎", nil, false}, // 标题泛词不误伤
		{"MySecretApp", "", []string{"mysecret"}, true},
		{"Code.exe", "notes - MySecret 项目", []string{"mysecret"}, true},
		{"", "", nil, false},
	}
	for _, c := range cases {
		if got := isSensitiveApp(c.app, c.title, c.extra); got != c.want {
			t.Errorf("isSensitiveApp(%q,%q,%v)=%v want %v", c.app, c.title, c.extra, got, c.want)
		}
	}
}

func TestPerceptionDefaultOffAndGating(t *testing.T) {
	srv := newPerceptionTestServer(t)
	if st := srv.perceptionSettings(); st.anyEnabled() || st.Paused {
		t.Fatalf("perception must default all-off, got %+v", st)
	}
	reads := 0
	srv.percForegroundFn = func() (string, string, bool, error) {
		reads++
		return "Code.exe", "main.go", true, nil
	}
	srv.percClipboardFn = func() (string, error) { return "panic: boom error:", nil }

	// 全关：tick 零采集、零宿主读取。
	srv.perceptionTick()
	if reads != 0 {
		t.Fatalf("foreground read while all-off: %d", reads)
	}
	if note := srv.buildTailNote("你好"); strings.Contains(note, "Code.exe") {
		t.Fatalf("tail note leaked perception while off: %s", note)
	}

	// 开启前台+剪贴板：采集进快照与尾注。
	setPerceptionSettings(srv, PerceptionSettings{ForegroundEnabled: true, ClipboardEnabled: true})
	srv.perceptionTick()
	note := srv.buildTailNote("帮我看看")
	if !strings.Contains(note, "Code.exe") || !strings.Contains(note, "main.go") {
		t.Fatalf("tail note missing foreground: %s", note)
	}
	if !strings.Contains(note, "error") {
		t.Fatalf("tail note missing clipboard kind: %s", note)
	}

	// 一键暂停：不再采集，尾注不带感知。
	setPerceptionSettings(srv, PerceptionSettings{ForegroundEnabled: true, ClipboardEnabled: true, Paused: true})
	before := reads
	srv.perceptionTick()
	if reads != before {
		t.Fatalf("foreground read while paused")
	}
	if note := srv.buildTailNote("帮我看看"); strings.Contains(note, "Code.exe") {
		t.Fatalf("tail note leaked perception while paused: %s", note)
	}
}

func TestPerceptionBlacklistBlocksCollection(t *testing.T) {
	srv := newPerceptionTestServer(t)
	setPerceptionSettings(srv, PerceptionSettings{ForegroundEnabled: true, ClipboardEnabled: true})
	clipReads := 0
	srv.percClipboardFn = func() (string, error) { clipReads++; return "secret text", nil }

	// 先在正常应用采集，再切到密码管理器：快照清空、剪贴板不读。
	srv.percForegroundFn = func() (string, string, bool, error) { return "Code.exe", "a.go", true, nil }
	srv.perceptionTick()
	if srv.perc.foreground == nil || srv.perc.clipboard == nil {
		t.Fatalf("expected snapshots before blacklist")
	}
	clipReads = 0
	srv.percForegroundFn = func() (string, string, bool, error) { return "1Password.exe", "保险库", true, nil }
	srv.perceptionTick()
	if srv.perc.foreground != nil || srv.perc.clipboard != nil {
		t.Fatalf("blacklist must clear snapshots")
	}
	if !srv.perc.blocked {
		t.Fatalf("expected blocked state")
	}
	if clipReads != 0 {
		t.Fatalf("clipboard read while blacklisted")
	}
	if note := srv.buildTailNote("hi"); strings.Contains(note, "1Password") || strings.Contains(note, "保险库") {
		t.Fatalf("tail note leaked blacklisted app: %s", note)
	}
}

func TestTailNoteMiddlewareKeepsPrefixStable(t *testing.T) {
	srv := newPerceptionTestServer(t)
	setPerceptionSettings(srv, PerceptionSettings{ForegroundEnabled: true})
	srv.percForegroundFn = func() (string, string, bool, error) { return "GoLand", "core/agent", true, nil }
	srv.perceptionTick()
	srv.upsertPersonalMemory("偏好", "回复请先给结论再展开", nil, "manual")

	prefixBefore := srv.agent.SystemPrompt
	srv.agent.Messages = []agent2.Message{
		{Role: "system", Message: "BASE_PROMPT"},
		{Role: "user", Message: "上一轮问题"},
		{Role: "assistant", Message: "上一轮回答"},
	}
	var seen []agent2.Message
	next := func(ctx context.Context, req *agent2.RunRequest) (*agent2.RunResult, error) {
		seen = append([]agent2.Message(nil), srv.agent.Messages...)
		// 模拟 core 在 Run 内追加 user/assistant。
		srv.agent.Messages = append(srv.agent.Messages,
			agent2.Message{Role: "user", Message: req.Input},
			agent2.Message{Role: "assistant", Message: "好的"})
		return &agent2.RunResult{Output: "好的"}, nil
	}
	if _, err := srv.perceptionTailMiddleware(next)(context.Background(),
		&agent2.RunRequest{Input: "回复风格按老规矩来"}); err != nil {
		t.Fatal(err)
	}
	// Run 内：尾注在消息尾部，前缀逐条不变。
	if len(seen) != 4 {
		t.Fatalf("expected tail note appended, seen=%d", len(seen))
	}
	if seen[0].Message != "BASE_PROMPT" || seen[1].Message != "上一轮问题" || seen[2].Message != "上一轮回答" {
		t.Fatalf("prefix mutated: %+v", seen[:3])
	}
	if !strings.HasPrefix(seen[3].Message, perceptionTailMarker) ||
		!strings.Contains(seen[3].Message, "GoLand") ||
		!strings.Contains(seen[3].Message, "回复请先给结论") {
		t.Fatalf("tail note content wrong: %s", seen[3].Message)
	}
	// Run 后：尾注移除，不进历史；SystemPrompt 不变。
	for _, m := range srv.agent.Messages {
		if strings.HasPrefix(m.Message, perceptionTailMarker) {
			t.Fatalf("tail note persisted into history")
		}
	}
	if srv.agent.SystemPrompt != prefixBefore {
		t.Fatalf("system prompt mutated by perception/memory")
	}
}

func TestRecallMemoriesRelevanceAndFallback(t *testing.T) {
	srv := newPerceptionTestServer(t)
	srv.upsertPersonalMemory("偏好", "周报用三段式结构", nil, "manual")
	srv.upsertPersonalMemory("工作", "常用目录在 workspace/repos", nil, "manual")
	srv.upsertPersonalMemory("生活", "不吃香菜", nil, "manual")

	hits := srv.recallMemories("帮我写这周的周报", 5)
	if len(hits) == 0 || !strings.Contains(hits[0].Content, "周报") {
		t.Fatalf("expected 周报 memory first, got %+v", hits)
	}
	// 无相关命中：回退最近偏好/事实，不回退生活类。
	fallback := srv.recallMemories("今天天气怎么样", 5)
	for _, m := range fallback {
		if m.Category == "生活" {
			t.Fatalf("fallback should only include 偏好/事实, got %+v", fallback)
		}
	}
	if len(fallback) == 0 {
		t.Fatalf("expected fallback memories")
	}
}

type perceptionFakeCompleter struct{ out string }

func (f perceptionFakeCompleter) Configured() bool { return true }
func (f perceptionFakeCompleter) Complete(ctx context.Context, system, user string) (string, error) {
	return f.out, nil
}

func TestMemoryExtractionModelAndRuleAndDedup(t *testing.T) {
	srv := newPerceptionTestServer(t)
	if srv.assistantDB == nil {
		t.Skip("assistantDB unavailable")
	}
	// 模型抽取。
	srv.completerOverride = perceptionFakeCompleter{out: `[{"category":"偏好","content":"代码注释用中文"},{"category":"事实","content":"在杭州工作"}]`}
	if n := srv.extractMemoryCandidates("注释写中文，人也在杭州"); n != 2 {
		t.Fatalf("model extract n=%d", n)
	}
	// 重复抽取去重。
	if n := srv.extractMemoryCandidates("注释写中文，人也在杭州"); n != 0 {
		t.Fatalf("dedup failed n=%d", n)
	}
	// 无模型规则降级。
	srv.completerOverride = nil
	if n := srv.extractMemoryCandidates("记住：发布前先跑全量测试"); n != 1 {
		t.Fatalf("rule extract n=%d", n)
	}
	cands, err := srv.assistantDB.ListMemoryCandidates("pending", 10)
	if err != nil || len(cands) != 3 {
		t.Fatalf("candidates=%v err=%v", cands, err)
	}
	sources := map[string]bool{}
	for _, c := range cands {
		sources[memoryCandidateSource(c.SessionID)] = true
		if c.CreatedAt == 0 {
			t.Fatalf("candidate missing created_at: %+v", c)
		}
	}
	if !sources["chat-model"] || !sources["chat"] {
		t.Fatalf("candidate sources missing: %v", sources)
	}
}

func TestMemoryUpdateEndpoint(t *testing.T) {
	srv := newPerceptionTestServer(t)
	h := srv.Handler()
	mem := srv.upsertPersonalMemory("偏好", "旧内容", nil, "manual")

	req := httptest.NewRequest(http.MethodPut, "/api/personal/memories/"+mem.ID,
		strings.NewReader(`{"category":"事实","content":"纠正后的内容"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update code=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Memory PersonalMemory `json:"memory"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Memory.Content != "纠正后的内容" || resp.Memory.Category != "事实" ||
		resp.Memory.SourceDetail != "manual-correct" || resp.Memory.CreatedAt == "" {
		t.Fatalf("updated memory wrong: %+v", resp.Memory)
	}
	// 不存在 → 404。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/personal/memories/nope",
		strings.NewReader(`{"content":"x"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

type fakeHost struct {
	calls map[string]map[string]any
}

func (f *fakeHost) Available() bool { return true }
func (f *fakeHost) Call(action string, args map[string]any) (map[string]any, error) {
	if res, ok := f.calls[action]; ok {
		return res, nil
	}
	return map[string]any{"ok": true}, nil
}

func TestScreenLookGating(t *testing.T) {
	srv := newPerceptionTestServer(t)
	srv.WithHost(&fakeHost{calls: map[string]map[string]any{
		"screen.capture": {"ok": true, "url": "data:image/png;base64,AAA", "name": "s.png"},
	}})
	h := srv.Handler()
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/perception/screen-look",
			strings.NewReader(body)))
		return rec
	}
	srv.percForegroundFn = func() (string, string, bool, error) { return "Code.exe", "a.go", true, nil }

	// 未授权的非主动触发 → 403。
	if rec := post(`{"explicit":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without screen toggle, got %d", rec.Code)
	}
	// 用户主动触发（单次授权）→ 成功返回附件。
	rec := post(`{"explicit":true}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data:image/png") {
		t.Fatalf("explicit screen-look failed: %d %s", rec.Code, rec.Body.String())
	}
	// 暂停后连主动触发也拒绝。
	setPerceptionSettings(srv, PerceptionSettings{Paused: true, ScreenEnabled: true})
	if rec := post(`{"explicit":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 while paused, got %d", rec.Code)
	}
	// 敏感应用前台拒绝截屏。
	setPerceptionSettings(srv, PerceptionSettings{ScreenEnabled: true})
	srv.percForegroundFn = func() (string, string, bool, error) { return "Bitwarden", "保险库", true, nil }
	if rec := post(`{"explicit":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on sensitive app, got %d", rec.Code)
	}
}

func TestPerceptionProactiveDwellAndClipboardError(t *testing.T) {
	srv := newPerceptionTestServer(t)
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.Local)
	srv.percNow = func() time.Time { return now }
	setPerceptionSettings(srv, PerceptionSettings{
		ForegroundEnabled: true, ClipboardEnabled: true,
		ProactiveEnabled: true, MemoryExtractEnabled: true, DwellMinutes: 45,
	})
	srv.percForegroundFn = func() (string, string, bool, error) { return "GoLand", "core", true, nil }
	srv.percClipboardFn = func() (string, error) { return "hello", nil }
	srv.perceptionTick()
	if srv.perc.dwellProposed["GoLand|2026-12-28"] {
		t.Fatalf("dwell proposed too early")
	}
	// 停留满 46 分钟 → 提议标记 + 常用应用候选沉淀。
	now = now.Add(46 * time.Minute)
	srv.perceptionTick()
	if !srv.perc.dwellProposed["GoLand|2026-12-28"] {
		t.Fatalf("dwell proposal not triggered")
	}
	if srv.assistantDB != nil {
		cands, _ := srv.assistantDB.ListMemoryCandidates("pending", 10)
		found := false
		for _, c := range cands {
			if strings.Contains(c.Content, "GoLand") && memoryCandidateSource(c.SessionID) == "perception" {
				found = true
			}
		}
		if !found {
			t.Fatalf("perception app candidate not created: %+v", cands)
		}
	}
	// 剪贴板报错 → 提议标记（同 hash 只一次）。
	srv.percClipboardFn = func() (string, error) { return "panic: runtime error: index out of range", nil }
	srv.perceptionTick()
	if len(srv.perc.clipProposed) != 1 {
		t.Fatalf("clipboard error proposal not triggered: %v", srv.perc.clipProposed)
	}
	srv.perceptionTick()
	if len(srv.perc.clipProposed) != 1 {
		t.Fatalf("clipboard error proposed twice")
	}
}

func TestPerceptionSettingsEndpointClearsSnapshot(t *testing.T) {
	srv := newPerceptionTestServer(t)
	h := srv.Handler()
	setPerceptionSettings(srv, PerceptionSettings{ForegroundEnabled: true})
	srv.percForegroundFn = func() (string, string, bool, error) { return "Code.exe", "a.go", true, nil }
	srv.perceptionTick()
	if srv.perc.foreground == nil {
		t.Fatalf("expected foreground snapshot")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/perception/settings",
		strings.NewReader(`{"foreground_enabled":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("settings PUT %d %s", rec.Code, rec.Body.String())
	}
	if srv.perc.foreground != nil {
		t.Fatalf("disabling foreground must clear snapshot")
	}
	// 状态接口明示采集项与能力。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/perception/status", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "capabilities") {
		t.Fatalf("status failed: %d %s", rec.Code, rec.Body.String())
	}
}
