package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
	coremcp "github.com/flint-way/core/mcp"
)

func newEcoTestServer(t *testing.T) *Server {
	t.Helper()
	ag := agent2.NewAgent()
	srv := New(ag, "desktop")
	tmp := t.TempDir()
	srv.mcpConfigPath = filepath.Join(tmp, "mcp_servers.json")
	srv.appStatePath = filepath.Join(tmp, "app_state.json")
	srv.schedPath = filepath.Join(tmp, "schedules.json")
	t.Cleanup(srv.Close)
	return srv
}

// --- 市场目录解析 / 搜索 / 分类 ---

func TestMCPMarketParseAndFilter(t *testing.T) {
	raw := []byte(`{"version":1,"name":"测试注册表","servers":[
		{"id":"a","name":"Alpha 搜索","desc":"网页搜索","category":"搜索与网页","tags":["web"],"transport":"stdio","command":"uvx","args":["x"],"risk":"low"},
		{"id":"b","name":"Beta 笔记","desc":"笔记同步","category":"文件与笔记","transport":"http","url":"https://example.com/mcp"},
		{"id":"a","name":"重复 id 应去重","transport":"stdio","command":"uvx"},
		{"id":"","name":"无 id 跳过","transport":"stdio","command":"uvx"},
		{"id":"c","name":"stdio 无命令跳过","transport":"stdio"},
		{"id":"d","name":"http 无 URL 跳过","transport":"http"}
	]}`)
	cat, err := parseMCPMarketCatalog(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(cat.Servers) != 2 {
		t.Fatalf("expected 2 valid entries, got %d: %+v", len(cat.Servers), cat.Servers)
	}
	if cat.Servers[1].Risk != "medium" {
		t.Fatalf("missing risk should default medium, got %q", cat.Servers[1].Risk)
	}

	// 裸数组格式
	arr, err := parseMCPMarketCatalog([]byte(`[{"id":"x","name":"X","command":"npx"}]`))
	if err != nil || len(arr.Servers) != 1 || arr.Servers[0].Transport != "stdio" || arr.Servers[0].Category != "其他" {
		t.Fatalf("bare array parse: %+v err=%v", arr, err)
	}
	if _, err := parseMCPMarketCatalog([]byte(`{"servers":[]}`)); err == nil {
		t.Fatal("empty catalog should error")
	}

	if got := filterMCPMarket(cat.Servers, "搜索", ""); len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("keyword filter: %+v", got)
	}
	if got := filterMCPMarket(cat.Servers, "", "文件与笔记"); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("category filter: %+v", got)
	}
	if got := filterMCPMarket(cat.Servers, "不存在的词", "全部"); len(got) != 0 {
		t.Fatalf("no-match filter: %+v", got)
	}
	cats := mcpMarketCategories(cat.Servers)
	if len(cats) != 2 {
		t.Fatalf("categories: %v", cats)
	}
}

// --- 注册表拉取 / 缓存 / 降级 ---

func TestMCPMarketRegistryFallback(t *testing.T) {
	srv := newEcoTestServer(t)
	e := srv.eco()

	// 未配置注册表 -> 内置精选
	res := e.marketCatalog(context.Background(), false)
	if res.Source != "builtin" || len(res.Catalog.Servers) == 0 {
		t.Fatalf("default should be builtin: %+v", res.Source)
	}

	// 注册表可达 -> registry + 写缓存
	var fail atomic.Bool
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"name":"远程注册表","servers":[{"id":"r1","name":"远程工具","transport":"stdio","command":"uvx","args":["r"]}]}`))
	}))
	defer reg.Close()
	e.mu.Lock()
	e.loadLocked()
	e.registryURL = reg.URL
	e.saveLocked()
	e.mu.Unlock()

	res = e.marketCatalog(context.Background(), true)
	if res.Source != "registry" || len(res.Catalog.Servers) != 1 {
		t.Fatalf("registry fetch: source=%s n=%d warn=%s", res.Source, len(res.Catalog.Servers), res.Warning)
	}
	if _, err := os.Stat(e.marketCachePath()); err != nil {
		t.Fatalf("cache file should exist: %v", err)
	}

	// 注册表挂了 -> 本地缓存 + warning
	fail.Store(true)
	res = e.marketCatalog(context.Background(), true)
	if res.Source != "cache" || res.Warning == "" || len(res.Catalog.Servers) != 1 {
		t.Fatalf("cache fallback: source=%s warn=%q", res.Source, res.Warning)
	}

	// 缓存也清掉 -> 内置精选 + warning
	e.marketMu.Lock()
	e.marketCache = nil
	e.marketMu.Unlock()
	_ = os.Remove(e.marketCachePath())
	res = e.marketCatalog(context.Background(), true)
	if res.Source != "builtin" || res.Warning == "" {
		t.Fatalf("builtin fallback: source=%s warn=%q", res.Source, res.Warning)
	}
}

func TestMCPMarketInstall(t *testing.T) {
	srv := newEcoTestServer(t)
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/market/fetch/install",
		strings.NewReader(`{"auto_start":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("install = %d: %s", rec.Code, rec.Body.String())
	}
	sp, ok := srv.mcpSpecByID("market_fetch")
	if !ok || sp.MarketID != "fetch" || sp.Command != "uvx" {
		t.Fatalf("installed spec: %+v ok=%v", sp, ok)
	}

	// 幂等：重复安装不产生第二份 spec
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/market/fetch/install",
		strings.NewReader(`{"auto_start":false}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"already":true`) {
		t.Fatalf("reinstall should be idempotent: %d %s", rec.Code, rec.Body.String())
	}

	// 市场列表标注已安装 + 搜索过滤
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/market?q=Fetch", nil))
	var list struct {
		Entries []MCPMarketEntry `json:"entries"`
		Source  string           `json:"source"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if list.Source != "builtin" || len(list.Entries) != 1 || !list.Entries[0].Installed {
		t.Fatalf("market list: %+v", list)
	}
}

// --- PKCE ---

func TestPKCEChallengeVector(t *testing.T) {
	// RFC 7636 附录 B 测试向量
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := pkceChallengeS256(verifier); got != want {
		t.Fatalf("S256 challenge = %s, want %s", got, want)
	}
	v, err := newPKCEVerifier()
	if err != nil || len(v) < 43 {
		t.Fatalf("verifier len=%d err=%v", len(v), err)
	}
	u, err := buildAuthorizeURL("https://example.com/authorize?x=1", "cid", "http://127.0.0.1:1234/callback", "st", want, []string{"repo", "read:org"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(u)
	q := parsed.Query()
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") != want || q.Get("scope") != "repo read:org" || q.Get("x") != "1" {
		t.Fatalf("authorize URL params: %s", u)
	}
}

// --- OAuth 换 token / 刷新 / Bearer 注入（mock 令牌端点） ---

func mockTokenServer(t *testing.T, grants *[]url.Values) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		*grants = append(*grants, r.Form)
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code_verifier") == "" || r.Form.Get("code") != "good-code" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"bad code"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","token_type":"Bearer","scope":"repo","expires_in":3600}`))
		case "refresh_token":
			if r.Form.Get("refresh_token") != "rt-1" && r.Form.Get("refresh_token") != "rt-2" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"at-2","refresh_token":"rt-2","token_type":"Bearer","expires_in":3600}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
}

func TestOAuthExchangeRefreshAndBearer(t *testing.T) {
	srv := newEcoTestServer(t)
	e := srv.eco()
	var grants []url.Values
	ts := mockTokenServer(t, &grants)
	defer ts.Close()

	flow := &mcpOAuthFlow{
		serverID: "svc", verifier: "verifier-xyz", state: "st",
		redirectURI: "http://127.0.0.1:9999/callback",
		clientID:    "cid", tokenURL: ts.URL + "/token",
	}
	tok, err := e.exchangeOAuthCode(context.Background(), flow, "good-code")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if tok.AccessToken != "at-1" || tok.RefreshToken != "rt-1" || tok.ExpiresAt.IsZero() {
		t.Fatalf("token: %+v", tok)
	}
	e.setToken("svc", tok)

	// token 文件权限 0600
	if runtime.GOOS != "windows" {
		info, err := os.Stat(e.tokenPath())
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("token file perm = %v err=%v, want 0600", info.Mode().Perm(), err)
		}
	}

	// 未过期：直接用，不刷新
	if got := e.validAccessToken(context.Background(), "svc"); got != "at-1" {
		t.Fatalf("valid token = %q", got)
	}
	// 过期：自动刷新并落盘新 token
	tok.ExpiresAt = time.Now().Add(-time.Minute)
	e.setToken("svc", tok)
	if got := e.validAccessToken(context.Background(), "svc"); got != "at-2" {
		t.Fatalf("refreshed token = %q", got)
	}
	if stored := e.getToken("svc"); stored == nil || stored.RefreshToken != "rt-2" {
		t.Fatalf("stored after refresh: %+v", stored)
	}

	// Bearer transport 注入
	var seenAuth string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer backend.Close()
	cli := srv.mcpHTTPClient(MCPServerSpec{ID: "svc", Transport: "http"})
	resp, err := cli.Post(backend.URL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seenAuth != "Bearer at-2" {
		t.Fatalf("Authorization = %q, want Bearer at-2", seenAuth)
	}

	// 断开授权删除 token
	e.deleteToken("svc")
	if e.getToken("svc") != nil {
		t.Fatal("token should be deleted")
	}
	if len(grants) != 2 {
		t.Fatalf("expected exchange+refresh grants, got %d", len(grants))
	}
}

func TestOAuthPasteCodeParse(t *testing.T) {
	code, state := parseOAuthCodeInput("http://127.0.0.1:8765/callback?code=abc123&state=xyz")
	if code != "abc123" || state != "xyz" {
		t.Fatalf("url parse: %q %q", code, state)
	}
	code, state = parseOAuthCodeInput("  bare-code  ")
	if code != "bare-code" || state != "" {
		t.Fatalf("bare parse: %q %q", code, state)
	}
}

// --- 工具权限过滤 ---

type fakeMCPClient struct {
	tools []coremcp.ToolSpec
	calls atomic.Int32
}

func (f *fakeMCPClient) ServerInfo() coremcp.ServerInfo { return coremcp.ServerInfo{Name: "fake"} }
func (f *fakeMCPClient) Tools() []coremcp.ToolSpec      { return f.tools }
func (f *fakeMCPClient) RefreshTools(context.Context) ([]coremcp.ToolSpec, error) {
	return f.tools, nil
}
func (f *fakeMCPClient) Call(_ context.Context, name string, _ map[string]any) (string, error) {
	f.calls.Add(1)
	return "ok:" + name, nil
}
func (f *fakeMCPClient) Close() error { return nil }

func agentToolNames(srv *Server) map[string]bool {
	names := map[string]bool{}
	for _, d := range srv.agent.GetAllToolDefinitions() {
		names[d.Function.Name] = true
	}
	return names
}

func TestMCPToolPermissions(t *testing.T) {
	srv := newEcoTestServer(t)
	e := srv.eco()
	sp := MCPServerSpec{ID: "svc1", Name: "Svc", Transport: "stdio", Command: "fake"}
	specs := []coremcp.ToolSpec{
		{Name: "read_thing", Description: "read", InputSchema: map[string]any{"type": "object"}},
		{Name: "write_thing", Description: "write", InputSchema: map[string]any{"type": "object"}},
		{Name: "danger_thing", Description: "danger", InputSchema: map[string]any{"type": "object"}},
	}
	e.setPerm("svc1", "read_thing", mcpPermEnabled)
	e.setPerm("svc1", "danger_thing", mcpPermDisabled)
	// write_thing 未设置 -> 默认 approval

	fake := &fakeMCPClient{tools: specs}
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs["svc1"] = sp
	srv.mcpClients["svc1"] = &mcpRuntimeEntry{client: fake, status: "running", tools: []string{"read_thing", "write_thing", "danger_thing"}}
	srv.mcpMu.Unlock()

	exposed := srv.registerMCPTools(sp, specs)
	if exposed != 2 {
		t.Fatalf("exposed = %d, want 2 (disabled not registered)", exposed)
	}
	names := agentToolNames(srv)
	if names["danger_thing"] {
		t.Fatal("disabled tool must not be exposed to model")
	}
	if !names["read_thing"] || !names["write_thing"] {
		t.Fatalf("enabled/approval tools should be exposed: %v", names)
	}

	// 风险等级：enabled=L0 免审批，approval=L1 走审批卡片
	riskOf := func(name string) string {
		return srv.agent.EvaluateToolRisk(agent2.ToolCall{
			Function: agent2.Function{Name: name, Arguments: "{}"},
		}).Tier
	}
	if tier := riskOf("read_thing"); tier != "L0_SAFE" {
		t.Fatalf("enabled tier = %s, want L0_SAFE", tier)
	}
	if tier := riskOf("write_thing"); tier != "L1_ELEVATED" {
		t.Fatalf("approval tier = %s, want L1_ELEVATED", tier)
	}

	// 权限持久化：重读 eco 配置
	e.mu.Lock()
	e.loaded = false
	e.perms = map[string]map[string]string{}
	e.mu.Unlock()
	if e.perm("svc1", "danger_thing") != mcpPermDisabled || e.perm("svc1", "read_thing") != mcpPermEnabled {
		t.Fatal("permissions should persist in mcp_eco.json")
	}

	// 运行中禁用已注册工具：L3 硬拦截 + Execute 拒绝（core 无注销的降级）
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/mcp/servers/svc1/tools/write_thing/permission",
		strings.NewReader(`{"perm":"disabled"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("set perm = %d: %s", rec.Code, rec.Body.String())
	}
	if tier := riskOf("write_thing"); tier != "L3_FORBIDDEN" {
		t.Fatalf("disabled-after-register tier = %s, want L3_FORBIDDEN", tier)
	}
	e.mu.Lock()
	proxy := e.proxies["svc1\x00write_thing"]
	e.mu.Unlock()
	if _, err := proxy.Execute(context.Background(), "{}"); err == nil {
		t.Fatal("disabled proxy Execute should fail")
	}
	if fake.calls.Load() != 0 {
		t.Fatal("disabled tool must not reach MCP server")
	}

	// 恢复启用：可正常调用当前 client
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/mcp/servers/svc1/tools/danger_thing/permission",
		strings.NewReader(`{"perm":"approval"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable = %d: %s", rec.Code, rec.Body.String())
	}
	if !agentToolNames(srv)["danger_thing"] {
		t.Fatal("re-enabled tool should be registered while server running")
	}
	e.mu.Lock()
	proxy = e.proxies["svc1\x00danger_thing"]
	e.mu.Unlock()
	out, err := proxy.Execute(context.Background(), "{}")
	if err != nil || out != "ok:danger_thing" {
		t.Fatalf("proxy execute: %q err=%v", out, err)
	}
}

// --- 健康 / 自动重连退避 ---

func TestMCPReconnectBackoffCap(t *testing.T) {
	srv := newEcoTestServer(t)
	e := srv.eco()
	now := time.Now()
	e.nowFn = func() time.Time { return now }

	var starts atomic.Int32
	e.startFn = func(_ context.Context, id string) (MCPServerStatus, error) {
		starts.Add(1)
		err := fmt.Errorf("connection refused")
		e.onStartFailure(id, err) // 与真实 startMCPServer 失败路径一致
		return MCPServerStatus{}, err
	}

	// 首次连接成功后断开 -> 进入退避重连
	e.onStartSuccess("svc")
	e.mu.Lock()
	h := e.healthLocked("svc")
	h.LastError = "dropped"
	e.scheduleRetryLocked(h)
	e.mu.Unlock()

	for i := 0; i < len(mcpReconnectBackoff)+3; i++ {
		now = now.Add(10 * time.Minute) // 快进到下次重试之后
		e.superviseOnce()
	}
	if got := starts.Load(); got != int32(len(mcpReconnectBackoff)) {
		t.Fatalf("auto-reconnect attempts = %d, want cap %d", got, len(mcpReconnectBackoff))
	}
	e.mu.Lock()
	h = e.healthLocked("svc")
	if !h.NextRetryAt.IsZero() {
		t.Fatal("after cap, no further retry should be scheduled")
	}
	e.mu.Unlock()

	// 手动停止后不再自动重连
	e.onStop("svc")
	now = now.Add(time.Hour)
	e.superviseOnce()
	if starts.Load() != int32(len(mcpReconnectBackoff)) {
		t.Fatal("stopped server must not auto-reconnect")
	}

	// 从未成功连接过的 server 启动失败不自动重连（多半是配置问题）
	e.onStartFailure("never", fmt.Errorf("missing uvx"))
	e.mu.Lock()
	never := e.healthLocked("never")
	scheduled := !never.NextRetryAt.IsZero()
	e.mu.Unlock()
	if scheduled {
		t.Fatal("never-connected server should not schedule auto-reconnect")
	}
}

func TestMCPHealthProbeMarksDisconnected(t *testing.T) {
	srv := newEcoTestServer(t)
	e := srv.eco()
	fake := &fakeMCPClient{}
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs["svc"] = MCPServerSpec{ID: "svc", Name: "Svc", Transport: "http", URL: "https://example.com/mcp"}
	srv.mcpClients["svc"] = &mcpRuntimeEntry{client: fake, status: "running"}
	srv.mcpMu.Unlock()
	e.onStartSuccess("svc")

	e.probeFn = func(context.Context, coremcp.Client) error { return fmt.Errorf("EOF") }
	e.probeServer("svc")

	if srv.currentMCPClient("svc") != nil {
		t.Fatal("failed probe should mark disconnected")
	}
	views := srv.mcpHealthViews()
	if len(views) != 1 || views[0].Status != "error" || views[0].Error != "EOF" {
		t.Fatalf("health view: %+v", views)
	}
	if views[0].Health.NextRetryAt.IsZero() {
		t.Fatal("disconnect after success should schedule reconnect")
	}
	// 健康接口可达且含存储说明
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "storage_note") {
		t.Fatalf("health endpoint: %d %s", rec.Code, rec.Body.String())
	}
	_ = io.Discard
}
