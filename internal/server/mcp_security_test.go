package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	coremcp "github.com/flint-way/core/mcp"
)

// authorizeStdioForTest 走完四防线前三道（开开发者模式+逐个授权+
// 首次确认），供既有 stdio 生命周期测试复用。
func authorizeStdioForTest(t *testing.T, srv *Server, sp MCPServerSpec) {
	t.Helper()
	st := srv.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked(srv)
	if err := st.policy.EnableDeveloperMode(true); err != nil {
		t.Fatal(err)
	}
	c := srv.mcpConnectorOf(sp)
	if err := st.policy.AuthorizeConnector(c); err != nil {
		t.Fatal(err)
	}
	if err := st.policy.ConfirmFirstLaunch(c); err != nil {
		t.Fatal(err)
	}
	if err := st.saveLocked(srv); err != nil {
		t.Fatal(err)
	}
}

func securityRequest(t *testing.T, srv *Server, method, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestMCPSecurityGateAndAPI(t *testing.T) {
	srv := newEcoTestServer(t)
	sp := MCPServerSpec{ID: "custom1", Name: "第三方", Transport: "stdio", Command: "npx", Args: []string{"-y", "x-mcp"}}
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs[sp.ID] = sp
	srv.mcpMu.Unlock()
	srv.mcpConnectFn = func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error) {
		return &fakeMCPClient{}, nil
	}

	// 防线一：开发者模式关，启动被拦且人话错误带 code。
	if _, err := srv.startMCPServer(context.Background(), sp.ID); err == nil ||
		!strings.Contains(err.Error(), "本地 stdio") {
		t.Fatalf("stdio should be blocked by default: %v", err)
	}
	// 开启必须确认强提示。
	if code, _ := securityRequest(t, srv, http.MethodPost, "/api/mcp/security/developer-mode",
		`{"enabled":true}`); code != http.StatusBadRequest {
		t.Fatalf("enable without ack = %d, want 400", code)
	}
	if code, out := securityRequest(t, srv, http.MethodPost, "/api/mcp/security/developer-mode",
		`{"enabled":true,"acknowledge_risk":true}`); code != http.StatusOK ||
		out["banner"].(map[string]any)["visible"] != true {
		t.Fatalf("enable with ack: %d %+v", code, out)
	}
	// 防线二/三：逐个授权、首次确认缺一不可。
	if _, err := srv.startMCPServer(context.Background(), sp.ID); err == nil {
		t.Fatal("unauthorized connector must not start")
	}
	if code, _ := securityRequest(t, srv, http.MethodPost,
		"/api/mcp/servers/custom1/security/authorize", `{}`); code != http.StatusOK {
		t.Fatalf("authorize = %d", code)
	}
	if _, err := srv.startMCPServer(context.Background(), sp.ID); err == nil {
		t.Fatal("first launch unconfirmed must not start")
	}
	if code, _ := securityRequest(t, srv, http.MethodPost,
		"/api/mcp/servers/custom1/security/confirm-first-launch", `{}`); code != http.StatusOK {
		t.Fatalf("confirm = %d", code)
	}
	if _, err := srv.startMCPServer(context.Background(), sp.ID); err != nil {
		t.Fatalf("fully gated connector should start: %v", err)
	}
	// 防线四：常驻红字后端状态。
	code, out := securityRequest(t, srv, http.MethodGet, "/api/mcp/security", "")
	banner := out["banner"].(map[string]any)
	if code != http.StatusOK || banner["visible"] != true || banner["level"] != "danger" {
		t.Fatalf("banner state: %d %+v", code, out)
	}
	if out["storage_note"] == "" || out["secret_backend"] == "" {
		t.Fatalf("storage backend must be explicit: %+v", out)
	}
}

func TestMCPRemoteHTTPSAndScopeGate(t *testing.T) {
	srv := newEcoTestServer(t)
	plain := MCPServerSpec{ID: "r1", Name: "远程", Transport: "http", URL: "http://vendor.example/mcp"}
	if d := srv.checkMCPStartSecurity(plain); d.Allowed || d.Code != "remote_url_not_https" {
		t.Fatalf("remote http must block: %+v", d)
	}
	sp := MCPServerSpec{ID: "r2", Name: "远程", Transport: "http",
		URL: "https://vendor.example/mcp", OAuthScopes: []string{"files:read", "files:write"}}
	if d := srv.checkMCPStartSecurity(sp); !d.Allowed {
		t.Fatalf("remote https should start read-only by default: %+v", d)
	}
	if got := srv.effectiveOAuthScopes(sp); len(got) != 1 || got[0] != "files:read" {
		t.Fatalf("effective scopes read-only default: %v", got)
	}
	if got := srv.pendingWriteScopes(sp); len(got) != 1 {
		t.Fatalf("pending write scopes: %v", got)
	}
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs[sp.ID] = sp
	srv.mcpMu.Unlock()
	if code, _ := securityRequest(t, srv, http.MethodPost,
		"/api/mcp/servers/r2/security/write-scope", `{"authorized":true}`); code != http.StatusOK {
		t.Fatalf("write-scope authorize = %d", code)
	}
	if got := srv.effectiveOAuthScopes(sp); len(got) != 2 {
		t.Fatalf("after second auth write scope included: %v", got)
	}
}

func TestMCPTokenInSecretStoreNotConfigFiles(t *testing.T) {
	srv := newEcoTestServer(t)
	dir := filepath.Dir(srv.mcpConfigPath)
	sp := MCPServerSpec{ID: "r1", Name: "远程", Transport: "http",
		URL: "https://vendor.example/mcp", Token: "static-secret-xyz"}
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs[sp.ID] = sp
	if err := srv.saveMCPLocked(); err != nil {
		t.Fatal(err)
	}
	srv.mcpMu.Unlock()

	raw, err := os.ReadFile(srv.mcpConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "static-secret-xyz") {
		t.Fatal("static token must not land in mcp_servers.json")
	}
	if tok, ok := srv.loadMCPSecret("static:r1"); !ok || tok != "static-secret-xyz" {
		t.Fatalf("static token should be in secret store: %q %v", tok, ok)
	}

	// OAuth token 同理：文件只留索引。
	e := srv.eco()
	e.setToken("r1", &mcpOAuthToken{AccessToken: "oauth-secret-abc", RefreshToken: "refresh-abc"})
	raw, err = os.ReadFile(filepath.Join(dir, "mcp_oauth_tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "oauth-secret-abc") || strings.Contains(string(raw), "refresh-abc") {
		t.Fatalf("oauth token must not land in token file: %s", raw)
	}
	if tok := e.getToken("r1"); tok == nil || tok.AccessToken != "oauth-secret-abc" {
		t.Fatalf("oauth token round trip via secret store: %+v", tok)
	}
	e.deleteToken("r1")
	if _, ok := srv.loadMCPSecret("oauth:r1"); ok {
		t.Fatal("deleted oauth token must leave secret store")
	}
}
