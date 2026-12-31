package server

// 远程 MCP OAuth：授权码 + PKCE（RFC 7636），按 MCP 授权规范做端点发现
// （RFC 9728 protected-resource / RFC 8414 authorization-server metadata）
// 与动态客户端注册（RFC 7591，服务商支持且未配置 client_id 时）。
//
// 流程：POST /oauth/start 生成 PKCE 与 state，本地 127.0.0.1 随机端口
// 监听 /callback，系统浏览器打开授权页；回调自动换 token。浏览器不在
// 本机/回调被拦时，可把回调 URL 或 code 粘贴到 POST /oauth/complete 兜底。
//
// Token 存储：系统钥匙串（Windows DPAPI / macOS Keychain，
// core/mcpsecure），Linux 显式降级明文 0600 且 UI 明示；旧版
// mcp_oauth_tokens.json 读到即迁移进钥匙串并清掉文件内 token。
// 断开授权即删本地 token（未调用服务商 revoke 端点，属已知降级）。
//
// 远程请求带 Bearer：startMCPServer 为 http server 注入带
// mcpBearerTransport 的 http.Client，每请求取最新 token，过期自动刷新
// （refresh_token grant），401 且请求体可重放时刷新后重试一次。

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/flint-way/core/mcpsecure"
	"github.com/flint-way/core/platform"
)

const (
	mcpOAuthFlowTTL      = 10 * time.Minute
	mcpOAuthRefreshAhead = 60 * time.Second
)

// mcpOAuthToken 持久化的授权结果（落盘时 access/refresh 经 protectSecret）。
type mcpOAuthToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	ClientID     string    `json:"client_id,omitempty"`
	TokenURL     string    `json:"token_url,omitempty"`
	ObtainedAt   time.Time `json:"obtained_at,omitempty"`
}

func (t *mcpOAuthToken) expired(now time.Time) bool {
	return t == nil || t.AccessToken == "" ||
		(!t.ExpiresAt.IsZero() && now.Add(mcpOAuthRefreshAhead).After(t.ExpiresAt))
}

// mcpOAuthStatus 供健康面板展示（不含 token 本身）。
type mcpOAuthStatus struct {
	Configured  bool      `json:"configured"` // http server 且（有 OAuth 配置或可发现）
	Connected   bool      `json:"connected"`
	ExpiresAt   time.Time `json:"expires_at,omitempty"`
	Scope       string    `json:"scope,omitempty"`
	ClientID    string    `json:"client_id,omitempty"`
	HasStatic   bool      `json:"has_static_token"`
	StorageNote string    `json:"storage_note"`
}

// --- PKCE ---

func newPKCEVerifier() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func newOAuthState() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// --- Token 存储 ---

func (e *mcpEcoState) tokenPath() string {
	return filepath.Join(e.ecoDir(), "mcp_oauth_tokens.json")
}

// loadTokensLocked 调用方须持有 e.mu。
// 钥匙串为主存储（account oauth:<id>，整 token JSON）；
// mcp_oauth_tokens.json 只作 id 索引 + 旧版迁移源：文件里读到
// 明文/DPAPI token 即迁入钥匙串，随后 saveTokensLocked 清空文件内 token。
func (e *mcpEcoState) loadTokensLocked() {
	if e.tokensLoaded {
		return
	}
	e.tokensLoaded = true
	securePrivateFile(e.tokenPath())
	var doc map[string]*mcpOAuthToken
	_ = e.srv.loadJSONFile(e.tokenPath(), &doc)
	migrated := false
	for id, tok := range doc {
		if raw, ok := e.srv.loadMCPSecret("oauth:" + id); ok {
			var stored mcpOAuthToken
			if json.Unmarshal([]byte(raw), &stored) == nil && stored.AccessToken != "" {
				cp := stored
				e.tokens[id] = &cp
				continue
			}
		}
		if tok == nil || tok.AccessToken == "" {
			continue // 仅索引项，钥匙串无此 token
		}
		tok.AccessToken = unprotectSecret(tok.AccessToken)
		tok.RefreshToken = unprotectSecret(tok.RefreshToken)
		e.tokens[id] = tok
		migrated = true
	}
	if migrated {
		_ = e.saveTokensLocked()
	}
}

// saveTokensLocked 调用方须持有 e.mu。token 进钥匙串；文件只留
// id 索引（空 token）。钥匙串不可用才回退旧 protectSecret 落盘。
func (e *mcpEcoState) saveTokensLocked() error {
	doc := make(map[string]*mcpOAuthToken, len(e.tokens))
	for id, tok := range e.tokens {
		raw, merr := json.Marshal(tok)
		if merr == nil && e.srv.storeMCPSecret("oauth:"+id, string(raw)) {
			doc[id] = &mcpOAuthToken{} // 索引项，不含 secret
			continue
		}
		cp := *tok
		cp.AccessToken = protectSecret(tok.AccessToken)
		cp.RefreshToken = protectSecret(tok.RefreshToken)
		doc[id] = &cp
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	// tmp+rename 原子替换（0600），失败返回 error，绝不直写目标文件。
	return e.srv.writeFileAtomically(e.tokenPath(), append(raw, '\n'), 0o600)
}

func (e *mcpEcoState) getToken(serverID string) *mcpOAuthToken {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadTokensLocked()
	if tok, ok := e.tokens[serverID]; ok && tok != nil {
		cp := *tok
		return &cp
	}
	return nil
}

func (e *mcpEcoState) setToken(serverID string, tok *mcpOAuthToken) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadTokensLocked()
	e.tokens[serverID] = tok
	e.saveTokensLocked()
}

func (e *mcpEcoState) deleteToken(serverID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadTokensLocked()
	e.srv.deleteMCPSecret("oauth:" + serverID)
	if _, ok := e.tokens[serverID]; ok {
		delete(e.tokens, serverID)
		e.saveTokensLocked()
	}
}

func (e *mcpEcoState) oauthStatus(sp MCPServerSpec) mcpOAuthStatus {
	st := mcpOAuthStatus{StorageNote: e.srv.mcpStorageNote(), HasStatic: sp.Token != ""}
	if !strings.EqualFold(sp.Transport, "http") {
		return st
	}
	st.Configured = true // http 远程服务均可尝试发现/配置 OAuth
	st.ClientID = sp.OAuthClientID
	if tok := e.getToken(sp.ID); tok != nil && tok.AccessToken != "" {
		st.Connected = true
		st.ExpiresAt = tok.ExpiresAt
		st.Scope = tok.Scope
		if st.ClientID == "" {
			st.ClientID = tok.ClientID
		}
	}
	return st
}

// --- 端点发现与动态注册 ---

type mcpOAuthEndpoints struct {
	AuthURL     string
	TokenURL    string
	RegisterURL string
}

func (e *mcpEcoState) httpGetJSON(ctx context.Context, u string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	do := e.httpDo
	if do == nil {
		do = http.DefaultClient.Do
	}
	resp, err := do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// discoverOAuthEndpoints spec 已配置则直接用；否则按 MCP 授权规范发现：
// 先 protected-resource metadata 找 authorization_servers，再取其
// authorization-server metadata；都失败则回退到端点同源 /.well-known。
func (e *mcpEcoState) discoverOAuthEndpoints(ctx context.Context, sp MCPServerSpec) (mcpOAuthEndpoints, error) {
	ep := mcpOAuthEndpoints{AuthURL: sp.OAuthAuthURL, TokenURL: sp.OAuthTokenURL}
	if ep.AuthURL != "" && ep.TokenURL != "" {
		return ep, nil
	}
	base, err := url.Parse(sp.URL)
	if err != nil || base.Host == "" {
		return ep, fmt.Errorf("远程 MCP URL 无效: %s", sp.URL)
	}
	origin := base.Scheme + "://" + base.Host

	authServer := origin
	var prm struct {
		AuthorizationServers []string `json:"authorization_servers"`
	}
	for _, u := range []string{
		origin + "/.well-known/oauth-protected-resource" + base.Path,
		origin + "/.well-known/oauth-protected-resource",
	} {
		if e.httpGetJSON(ctx, u, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			authServer = strings.TrimRight(prm.AuthorizationServers[0], "/")
			break
		}
	}

	var meta struct {
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
		RegistrationEndpoint  string `json:"registration_endpoint"`
	}
	found := false
	for _, u := range []string{
		authServer + "/.well-known/oauth-authorization-server",
		authServer + "/.well-known/openid-configuration",
	} {
		if e.httpGetJSON(ctx, u, &meta) == nil && meta.AuthorizationEndpoint != "" && meta.TokenEndpoint != "" {
			found = true
			break
		}
	}
	if !found {
		return ep, fmt.Errorf("未能自动发现 OAuth 端点（%s 无授权服务器元数据），请在健康面板手动填写授权/令牌端点与 Client ID", origin)
	}
	if ep.AuthURL == "" {
		ep.AuthURL = meta.AuthorizationEndpoint
	}
	if ep.TokenURL == "" {
		ep.TokenURL = meta.TokenEndpoint
	}
	ep.RegisterURL = meta.RegistrationEndpoint
	return ep, nil
}

// registerOAuthClient 动态客户端注册（RFC 7591），公共客户端 + PKCE。
func (e *mcpEcoState) registerOAuthClient(ctx context.Context, registerURL, redirectURI string, scopes []string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":                "Flintway",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      strings.Join(scopes, " "),
	})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registerURL, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	do := e.httpDo
	if do == nil {
		do = http.DefaultClient.Do
	}
	resp, err := do(req)
	if err != nil {
		return "", fmt.Errorf("动态客户端注册失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("动态客户端注册被拒（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if json.Unmarshal(raw, &out) != nil || out.ClientID == "" {
		return "", fmt.Errorf("动态客户端注册响应缺少 client_id")
	}
	return out.ClientID, nil
}

// --- 授权流 ---

type mcpOAuthFlow struct {
	serverID    string
	verifier    string
	state       string
	redirectURI string
	clientID    string
	tokenURL    string
	scopes      []string
	expiresAt   time.Time
	listener    net.Listener
	httpSrv     *http.Server
	done        chan struct{}
	once        sync.Once
}

func (f *mcpOAuthFlow) shutdown() {
	f.once.Do(func() {
		close(f.done)
		if f.httpSrv != nil {
			_ = f.httpSrv.Close()
		}
		if f.listener != nil {
			_ = f.listener.Close()
		}
	})
}

func (e *mcpEcoState) cancelFlow(serverID string) {
	e.mu.Lock()
	flow := e.flows[serverID]
	delete(e.flows, serverID)
	e.mu.Unlock()
	if flow != nil {
		flow.shutdown()
	}
}

// cancelFlowIfSame 仅当当前登记的仍是 flow 本身时才取消。
// TTL 到期 goroutine 必须用它：旧 flow 的定时器不得误杀后来
// 新启动的 flow（并发重启授权的竞态）。
func (e *mcpEcoState) cancelFlowIfSame(serverID string, flow *mcpOAuthFlow) {
	e.mu.Lock()
	if e.flows[serverID] != flow {
		e.mu.Unlock()
		return
	}
	delete(e.flows, serverID)
	e.mu.Unlock()
	flow.shutdown()
}

// claimFlow 原子认领 flow 的收尾权：仅当它仍是当前登记 flow 时
// 摘除并返回 true。回调与粘贴 code 并发、双击回调、已被新 flow
// 取代的旧回调都只有一方能认领，杜绝重复换 token/重复启动。
func (e *mcpEcoState) claimFlow(serverID string, flow *mcpOAuthFlow) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.flows[serverID] != flow {
		return false
	}
	delete(e.flows, serverID)
	return true
}

// flowStartLock 返回某服务的授权流启动串行锁。
func (e *mcpEcoState) flowStartLock(serverID string) *sync.Mutex {
	mu, _ := e.flowStartMu.LoadOrStore(serverID, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

func buildAuthorizeURL(authURL, clientID, redirectURI, state, challenge string, scopes []string) (string, error) {
	u, err := url.Parse(authURL)
	if err != nil {
		return "", fmt.Errorf("授权端点 URL 无效: %w", err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// startOAuthFlow 建流：发现端点 -> （必要时动态注册）-> 本地回调监听 -> 授权 URL。
func (s *Server) startOAuthFlow(ctx context.Context, sp MCPServerSpec) (authURL, redirectURI string, err error) {
	e := s.eco()
	// 同服务并发启动串行化：否则两条 flow 抢回调端口、互相覆盖
	// 登记，先返回的 auth_url 指向已被 shutdown 的死 flow。
	startMu := e.flowStartLock(sp.ID)
	startMu.Lock()
	defer startMu.Unlock()
	ep, err := e.discoverOAuthEndpoints(ctx, sp)
	if err != nil {
		return "", "", err
	}
	verifier, err := newPKCEVerifier()
	if err != nil {
		return "", "", err
	}
	flow := &mcpOAuthFlow{
		serverID:  sp.ID,
		verifier:  verifier,
		state:     newOAuthState(),
		tokenURL:  ep.TokenURL,
		scopes:    s.effectiveOAuthScopes(sp), // 只读默认，写 scope 二次授权后才带
		expiresAt: e.now().Add(mcpOAuthFlowTTL),
		done:      make(chan struct{}),
	}
	// 优先固定回调端口：动态注册的 client 只登记了一个 redirect_uri，
	// 端口稳定才能在重新授权时复用（严格校验的服务商不接受随机端口）。
	ln, err := net.Listen("tcp", "127.0.0.1:8765")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return "", "", fmt.Errorf("本地回调端口监听失败: %w", err)
	}
	flow.listener = ln
	flow.redirectURI = fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)

	clientID := strings.TrimSpace(sp.OAuthClientID)
	if tok := e.getToken(sp.ID); clientID == "" && tok != nil {
		clientID = tok.ClientID
	}
	if clientID == "" {
		if ep.RegisterURL == "" {
			_ = ln.Close()
			return "", "", fmt.Errorf("该服务未配置 Client ID 且不支持动态客户端注册，请在健康面板填写 Client ID 后重试")
		}
		clientID, err = e.registerOAuthClient(ctx, ep.RegisterURL, flow.redirectURI, flow.scopes)
		if err != nil {
			_ = ln.Close()
			return "", "", err
		}
		// 动态注册得到的 client_id 回写 spec，后续刷新/重连复用。
		s.persistOAuthClientID(sp.ID, clientID)
	}
	flow.clientID = clientID

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		state := r.URL.Query().Get("state")
		errParam := r.URL.Query().Get("error")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if errParam != "" {
			fmt.Fprintf(w, "<h3>授权失败：%s</h3><p>可关闭此页，回到 Flintway 重试。</p>", errParam)
			s.finishOAuthFlow(sp, flow, "", errParam)
			return
		}
		if code == "" || state != flow.state {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "<h3>授权回调无效（code/state 不匹配）</h3>")
			s.finishOAuthFlow(sp, flow, "", "回调 state 不匹配")
			return
		}
		fmt.Fprint(w, "<h3>授权成功 ✓</h3><p>可关闭此页，回到 Flintway 继续。</p>")
		go s.finishOAuthFlow(sp, flow, code, "")
	})
	flow.httpSrv = &http.Server{Handler: mux}

	// 原子替换旧 flow 并关停之（新 flow 先登记，旧回调认领不到）。
	e.mu.Lock()
	oldFlow := e.flows[sp.ID]
	e.flows[sp.ID] = flow
	e.mu.Unlock()
	if oldFlow != nil {
		oldFlow.shutdown()
	}
	go func() { _ = flow.httpSrv.Serve(ln) }()
	go func() {
		select {
		case <-flow.done:
		case <-time.After(mcpOAuthFlowTTL):
			e.cancelFlowIfSame(sp.ID, flow)
		}
	}()

	authURL, err = buildAuthorizeURL(ep.AuthURL, clientID, flow.redirectURI, flow.state, pkceChallengeS256(verifier), flow.scopes)
	if err != nil {
		e.cancelFlowIfSame(sp.ID, flow)
		return "", "", err
	}
	return authURL, flow.redirectURI, nil
}

func (s *Server) persistOAuthClientID(serverID, clientID string) {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.loadMCPLocked()
	if sp, ok := s.mcpSpecs[serverID]; ok {
		sp.OAuthClientID = clientID
		s.mcpSpecs[serverID] = sp
		s.saveMCPLocked()
	}
}

// finishOAuthFlow 回调/粘贴 code 共用的收尾：换 token、落盘、按需重启 server。
func (s *Server) finishOAuthFlow(sp MCPServerSpec, flow *mcpOAuthFlow, code, flowErr string) {
	e := s.eco()
	// 认领收尾权：并发回调/粘贴 code/已被取代的旧 flow 只有一方
	// 能继续换 token，其余直接返回（flow 由认领方或取代方 shutdown）。
	if !e.claimFlow(sp.ID, flow) {
		return
	}
	defer flow.shutdown()

	if flowErr != "" || code == "" {
		s.emitWailsEvent("workbench:mcp_oauth", map[string]any{
			"id": sp.ID, "ok": false, "error": flowErr,
		})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tok, err := e.exchangeOAuthCode(ctx, flow, code)
	if err != nil {
		s.emitWailsEvent("workbench:mcp_oauth", map[string]any{
			"id": sp.ID, "ok": false, "error": err.Error(),
		})
		return
	}
	e.setToken(sp.ID, tok)
	s.emitWailsEvent("workbench:mcp_oauth", map[string]any{"id": sp.ID, "ok": true})
	// 授权完成即尝试连接（用户点授权的意图就是要用它）。
	if s.currentMCPClient(sp.ID) == nil {
		_, _ = s.startMCPServer(ctx, sp.ID)
	}
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func (e *mcpEcoState) postTokenForm(ctx context.Context, tokenURL string, form url.Values) (*oauthTokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	do := e.httpDo
	if do == nil {
		do = http.DefaultClient.Do
	}
	resp, err := do(req)
	if err != nil {
		return nil, fmt.Errorf("请求令牌端点失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out oauthTokenResponse
	if json.Unmarshal(raw, &out) != nil {
		return nil, fmt.Errorf("令牌端点响应无法解析（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
		msg := out.ErrorDesc
		if msg == "" {
			msg = out.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("令牌交换失败: %s", msg)
	}
	return &out, nil
}

func (e *mcpEcoState) tokenFromResponse(resp *oauthTokenResponse, clientID, tokenURL, prevRefresh string) *mcpOAuthToken {
	tok := &mcpOAuthToken{
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		TokenType:    resp.TokenType,
		Scope:        resp.Scope,
		ClientID:     clientID,
		TokenURL:     tokenURL,
		ObtainedAt:   e.now(),
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = prevRefresh
	}
	if resp.ExpiresIn > 0 {
		tok.ExpiresAt = e.now().Add(time.Duration(resp.ExpiresIn) * time.Second)
	}
	return tok
}

func (e *mcpEcoState) exchangeOAuthCode(ctx context.Context, flow *mcpOAuthFlow, code string) (*mcpOAuthToken, error) {
	resp, err := e.postTokenForm(ctx, flow.tokenURL, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {flow.redirectURI},
		"client_id":     {flow.clientID},
		"code_verifier": {flow.verifier},
	})
	if err != nil {
		return nil, err
	}
	return e.tokenFromResponse(resp, flow.clientID, flow.tokenURL, ""), nil
}

// refreshOAuthToken 用 refresh_token 换新 access_token 并落盘。
func (e *mcpEcoState) refreshOAuthToken(ctx context.Context, serverID string, tok *mcpOAuthToken) (*mcpOAuthToken, error) {
	if tok == nil || tok.RefreshToken == "" || tok.TokenURL == "" {
		return nil, fmt.Errorf("无可用 refresh_token，请重新授权")
	}
	resp, err := e.postTokenForm(ctx, tok.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tok.RefreshToken},
		"client_id":     {tok.ClientID},
	})
	if err != nil {
		return nil, err
	}
	fresh := e.tokenFromResponse(resp, tok.ClientID, tok.TokenURL, tok.RefreshToken)
	e.setToken(serverID, fresh)
	return fresh, nil
}

// validAccessToken 返回未过期 access_token，临近过期自动刷新；
// 无 token 或刷新失败返回空串（请求将以无授权发出，由服务端 401 暴露问题）。
func (e *mcpEcoState) validAccessToken(ctx context.Context, serverID string) string {
	tok := e.getToken(serverID)
	if tok == nil || tok.AccessToken == "" {
		return ""
	}
	if !tok.expired(e.now()) {
		return tok.AccessToken
	}
	e.refreshMu.Lock()
	defer e.refreshMu.Unlock()
	// 等锁期间可能已被其他请求刷新。
	if tok2 := e.getToken(serverID); tok2 != nil && !tok2.expired(e.now()) {
		return tok2.AccessToken
	} else if tok2 != nil {
		tok = tok2
	}
	fresh, err := e.refreshOAuthToken(ctx, serverID, tok)
	if err != nil {
		e.mu.Lock()
		h := e.healthLocked(serverID)
		if te := mcpsecure.ClassifyTokenError(0, err, ""); te != nil {
			h.LastError = te.Error()
		} else {
			h.LastError = "OAuth token 刷新失败，请重新授权：" + err.Error()
		}
		e.mu.Unlock()
		// 刷新失败但旧 token 可能还没真过期（提前刷新窗口内）时仍可用。
		if tok.ExpiresAt.IsZero() || e.now().Before(tok.ExpiresAt) {
			return tok.AccessToken
		}
		return ""
	}
	return fresh.AccessToken
}

// --- Bearer 注入 ---

// mcpBearerTransport 每请求注入最新 Bearer（OAuth 优先，其次 spec 静态 token）。
type mcpBearerTransport struct {
	eco       *mcpEcoState
	serverID  string
	staticTok string
	base      http.RoundTripper
}

func (t *mcpBearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	token := t.eco.validAccessToken(req.Context(), t.serverID)
	if token == "" {
		token = t.staticTok
	}
	if token != "" && req.Header.Get("Authorization") == "" {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	// 401：可能是 token 已被服务端撤销/提前过期。强制刷新后重放一次
	// （仅当请求体可重放；MCP Streamable HTTP 的 POST 一般带 GetBody）。
	tok := t.eco.getToken(t.serverID)
	if tok == nil || tok.RefreshToken == "" || req.GetBody == nil {
		return resp, nil
	}
	fresh, rerr := t.eco.refreshOAuthToken(req.Context(), t.serverID, tok)
	if rerr != nil {
		return resp, nil
	}
	body, berr := req.GetBody()
	if berr != nil {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	retry := req.Clone(req.Context())
	retry.Body = body
	retry.Header.Set("Authorization", "Bearer "+fresh.AccessToken)
	return base.RoundTrip(retry)
}

// mcpHTTPClient 供 startMCPServer 注入 core HTTPConfig.HTTPClient。
func (s *Server) mcpHTTPClient(sp MCPServerSpec) *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &mcpBearerTransport{
			eco:       s.eco(),
			serverID:  sp.ID,
			staticTok: sp.Token,
		},
	}
}

// --- API handlers ---

func (s *Server) mcpSpecByID(id string) (MCPServerSpec, bool) {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.loadMCPLocked()
	sp, ok := s.mcpSpecs[id]
	return sp, ok
}

func (s *Server) handleMCPOAuthStart(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	sp, ok := s.mcpSpecByID(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到 MCP 服务: " + id})
		return
	}
	if !strings.EqualFold(sp.Transport, "http") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "仅远程 HTTP MCP 服务支持 OAuth 授权"})
		return
	}
	authURL, redirectURI, err := s.startOAuthFlow(r.Context(), sp)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// 系统浏览器打开授权页；失败不算流程失败，UI 可复制 auth_url 手动打开，
	// 并可粘贴回调 code 兜底完成。
	openErr := ""
	openFn := s.eco().openURL
	if openFn == nil {
		openFn = platform.OpenTarget
	}
	if err := openFn(r.Context(), authURL); err != nil {
		openErr = err.Error()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "auth_url": authURL, "redirect_uri": redirectURI,
		"open_error": openErr, "expires_in_sec": int(mcpOAuthFlowTTL.Seconds()),
	})
}

// parseOAuthCodeInput 接受裸 code 或完整回调 URL。
func parseOAuthCodeInput(input string) (code, state string) {
	input = strings.TrimSpace(input)
	if strings.Contains(input, "://") || strings.Contains(input, "code=") {
		if u, err := url.Parse(input); err == nil {
			q := u.Query()
			if q.Get("code") != "" {
				return q.Get("code"), q.Get("state")
			}
		}
		if vals, err := url.ParseQuery(strings.TrimPrefix(input, "?")); err == nil && vals.Get("code") != "" {
			return vals.Get("code"), vals.Get("state")
		}
	}
	return input, ""
}

func (s *Server) handleMCPOAuthComplete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	sp, ok := s.mcpSpecByID(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到 MCP 服务: " + id})
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	code, state := parseOAuthCodeInput(req.Code)
	e := s.eco()
	e.mu.Lock()
	flow := e.flows[id]
	e.mu.Unlock()
	if flow == nil || e.now().After(flow.expiresAt) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "授权流程不存在或已过期，请重新点「连接授权」"})
		return
	}
	if code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "code 不能为空"})
		return
	}
	if state != "" && state != flow.state {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "state 不匹配，请确认粘贴的是本次授权的回调"})
		return
	}
	// 同步完成换 token，响应直接告诉 UI 结果（回调路径则走事件通知）。
	// 认领收尾权：与浏览器回调并发时只有一方换 token。
	if !e.claimFlow(id, flow) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "授权流程已被处理（回调已到达或已重新发起），请查看连接状态"})
		return
	}
	defer flow.shutdown()
	tok, err := e.exchangeOAuthCode(r.Context(), flow, code)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	e.setToken(id, tok)
	started := false
	if s.currentMCPClient(id) == nil {
		if _, serr := s.startMCPServer(r.Context(), id); serr == nil {
			started = true
		}
	}
	_ = sp
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "connected": true, "started": started})
}

func (s *Server) handleMCPOAuthConfig(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		ClientID string   `json:"client_id"`
		AuthURL  string   `json:"auth_url"`
		TokenURL string   `json:"token_url"`
		Scopes   []string `json:"scopes"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.mcpMu.Lock()
	s.loadMCPLocked()
	sp, ok := s.mcpSpecs[id]
	if !ok {
		s.mcpMu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到 MCP 服务: " + id})
		return
	}
	sp.OAuthClientID = strings.TrimSpace(req.ClientID)
	sp.OAuthAuthURL = strings.TrimSpace(req.AuthURL)
	sp.OAuthTokenURL = strings.TrimSpace(req.TokenURL)
	sp.OAuthScopes = req.Scopes
	s.mcpSpecs[id] = sp
	s.saveMCPLocked()
	s.mcpMu.Unlock()
	// 写 scope 默认不生效：未二次授权时只提示待授权，授权流程只带只读。
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "effective_scopes": s.effectiveOAuthScopes(sp),
		"pending_write_scopes": s.pendingWriteScopes(sp),
	})
}

func (s *Server) handleMCPOAuthDisconnect(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if _, ok := s.mcpSpecByID(id); !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到 MCP 服务: " + id})
		return
	}
	e := s.eco()
	e.cancelFlow(id)
	e.deleteToken(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"note": "已删除本地 token（未调用服务商 revoke 端点，如需彻底撤销请到服务商账号设置中移除授权）",
	})
}
