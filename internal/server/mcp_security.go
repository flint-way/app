package server

// E2 MCP 安全接线（策略本体在 core/mcpsecure）：
//   - 远程 Streamable HTTP 一等公民：https 必需、只读 scope 默认、
//     写 scope 二次授权、token 进钥匙串、失效人话错误。
//   - 第三方本地 stdio 四防线：开发者模式强提示、逐连接器授权、
//     首次启动二次确认、常驻红字后端状态（GET /api/mcp/security
//     的 banner，设置页常驻展示）。内置预设是官方 E0，不受此限。
//
// 安全状态持久化 mcp_security.json（与 mcp_servers.json 同目录）。

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/flint-way/core/mcpsecure"
)

type mcpSecurityState struct {
	mu     sync.Mutex
	loaded bool
	policy *mcpsecure.Policy
	store  mcpsecure.SecretStore
}

// mcpSecurity 懒初始化安全状态（零值 Server 可用）。
func (s *Server) mcpSecurity() *mcpSecurityState {
	s.mcpSecurityOnce.Do(func() {
		s.mcpSecuritySt = &mcpSecurityState{policy: mcpsecure.NewPolicy()}
	})
	return s.mcpSecuritySt
}

func (s *Server) mcpSecurityPath() string {
	return filepath.Join(filepath.Dir(s.resolveMCPConfigPath()), "mcp_security.json")
}

// loadLocked 调用方须持有 st.mu。
func (st *mcpSecurityState) loadLocked(s *Server) {
	if st.loaded {
		return
	}
	st.loaded = true
	var p mcpsecure.Policy
	if s.loadJSONFile(s.mcpSecurityPath(), &p) {
		st.policy = &p
	}
}

// saveLocked 调用方须持有 st.mu。0600 原子写。
func (st *mcpSecurityState) saveLocked(s *Server) error {
	raw, err := json.MarshalIndent(st.policy, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFileAtomically(s.mcpSecurityPath(), append(raw, '\n'), 0o600)
}

// mcpConnectorOf 把 spec 映射为策略连接器。scope 用有效集
// （未二次授权写权限时只读），启动不因请求了写 scope 被整拦，
// 而是降为只读运行——写权限走二次授权 + 重新授权流程。
func (s *Server) mcpConnectorOf(sp MCPServerSpec) mcpsecure.Connector {
	c := mcpsecure.Connector{
		ID: sp.ID, Name: sp.Name, Command: sp.Command,
		Args: append([]string(nil), sp.Args...), URL: sp.URL,
	}
	if strings.EqualFold(sp.Transport, "http") {
		c.Transport = mcpsecure.TransportRemoteHTTP
		c.Origin = mcpsecure.OriginRemoteVendor
		c.Scopes = s.effectiveOAuthScopes(sp)
		return c
	}
	c.Transport = mcpsecure.TransportLocalStdio
	switch {
	case sp.PresetID != "":
		c.Origin = mcpsecure.OriginBuiltinPreset
	case sp.MarketID != "":
		c.Origin = mcpsecure.OriginMarket
	default:
		c.Origin = mcpsecure.OriginCustom
	}
	return c
}

// checkMCPStartSecurity 启动前安全判定（startMCPServer 调用）。
func (s *Server) checkMCPStartSecurity(sp MCPServerSpec) mcpsecure.Decision {
	c := s.mcpConnectorOf(sp) // 先算连接器（内含 scope 判定要拿锁），避免嵌套锁
	st := s.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked(s)
	return st.policy.CheckStart(c)
}

// markMCPLaunched 成功启动后记录（首次启动确认的完成态）。
func (s *Server) markMCPLaunched(sp MCPServerSpec) {
	c := s.mcpConnectorOf(sp)
	st := s.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked(s)
	st.policy.MarkLaunched(c)
	_ = st.saveLocked(s)
}

// effectiveOAuthScopes 实际向授权服务器请求的 scope：只读默认，
// 写 scope 仅在二次授权后才带上。
func (s *Server) effectiveOAuthScopes(sp MCPServerSpec) []string {
	st := s.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked(s)
	writeAuthorized := false
	if g := st.policy.GrantOf(sp.ID); g != nil {
		writeAuthorized = g.WriteScopeAuthorized
	}
	return mcpsecure.EffectiveScopes(sp.OAuthScopes, writeAuthorized)
}

// pendingWriteScopes 请求了但尚未二次授权的写 scope（UI 提示用）。
func (s *Server) pendingWriteScopes(sp MCPServerSpec) []string {
	st := s.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked(s)
	if g := st.policy.GrantOf(sp.ID); g != nil && g.WriteScopeAuthorized {
		return nil
	}
	return mcpsecure.WriteScopes(sp.OAuthScopes)
}

// --- 凭证钥匙串 ---

// mcpSecretStore 平台凭证存储：Win DPAPI / mac Keychain /
// Linux 显式降级明文 0600（health/security API 明示 note，
// 故此处显式 AllowDegraded——降级不静默，用户看得见）。
func (s *Server) mcpSecretStore() mcpsecure.SecretStore {
	st := s.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.store == nil {
		dir := filepath.Dir(s.resolveMCPConfigPath())
		store, err := mcpsecure.NewSecretStore(dir, mcpsecure.SecretOptions{AllowDegraded: true})
		if err == nil {
			st.store = store
		}
	}
	return st.store
}

// mcpStorageNote 当前平台凭证存储人话说明（UI 明示）。
func (s *Server) mcpStorageNote() string {
	if store := s.mcpSecretStore(); store != nil {
		return store.Note()
	}
	return mcpTokenStorageNote
}

func (s *Server) storeMCPSecret(account, secret string) bool {
	store := s.mcpSecretStore()
	if store == nil {
		return false
	}
	return store.Set(account, secret) == nil
}

func (s *Server) loadMCPSecret(account string) (string, bool) {
	store := s.mcpSecretStore()
	if store == nil {
		return "", false
	}
	v, err := store.Get(account)
	return v, err == nil
}

func (s *Server) deleteMCPSecret(account string) {
	if store := s.mcpSecretStore(); store != nil {
		_ = store.Delete(account)
	}
}

// --- API handlers ---

type mcpConnectorSecurityView struct {
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	Transport          string             `json:"transport"`
	Origin             string             `json:"origin"`
	Decision           mcpsecure.Decision `json:"decision"`
	Grant              *mcpsecure.Grant   `json:"grant,omitempty"`
	PendingWriteScopes []string           `json:"pending_write_scopes,omitempty"`
}

// handleMCPSecurity GET /api/mcp/security：开发者模式状态 +
// 常驻红字 banner + 每连接器判定 + 凭证存储方式。
func (s *Server) handleMCPSecurity(w http.ResponseWriter, r *http.Request) {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	specs := make([]MCPServerSpec, 0, len(s.mcpSpecs))
	for _, sp := range s.mcpSpecs {
		specs = append(specs, sp)
	}
	s.mcpMu.Unlock()

	st := s.mcpSecurity()
	st.mu.Lock()
	st.loadLocked(s)
	policy := st.policy
	st.mu.Unlock()

	views := make([]mcpConnectorSecurityView, 0, len(specs))
	for _, sp := range specs {
		c := s.mcpConnectorOf(sp)
		views = append(views, mcpConnectorSecurityView{
			ID: sp.ID, Name: sp.Name, Transport: string(c.Transport),
			Origin: string(c.Origin), Decision: policy.CheckStart(c),
			Grant: policy.GrantOf(sp.ID), PendingWriteScopes: s.pendingWriteScopes(sp),
		})
	}
	store := s.mcpSecretStore()
	backend, degraded := "", false
	if store != nil {
		backend, degraded = store.Backend(), store.Degraded()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"developer_mode":         policy.IsDeveloperMode(),
		"developer_mode_warning": mcpsecure.DeveloperModeWarning,
		"banner":                 policy.Banner(),
		"secret_backend":         backend,
		"secret_degraded":        degraded,
		"storage_note":           s.mcpStorageNote(),
		"connectors":             views,
	})
}

// handleMCPDeveloperMode POST /api/mcp/security/developer-mode
// 开启必须 acknowledge_risk=true（防线一强提示确认）。
func (s *Server) handleMCPDeveloperMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled         bool `json:"enabled"`
		AcknowledgeRisk bool `json:"acknowledge_risk"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	st := s.mcpSecurity()
	st.mu.Lock()
	st.loadLocked(s)
	var err error
	if req.Enabled {
		err = st.policy.EnableDeveloperMode(req.AcknowledgeRisk)
	} else {
		st.policy.DisableDeveloperMode()
	}
	if err == nil {
		err = st.saveLocked(s)
	}
	banner := st.policy.Banner()
	enabled := st.policy.IsDeveloperMode()
	st.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": err.Error(),
			"warning": mcpsecure.DeveloperModeWarning,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "developer_mode": enabled, "banner": banner,
	})
}

// mcpSecurityAction 逐连接器动作的公共骨架。
func (s *Server) mcpSecurityAction(w http.ResponseWriter, r *http.Request,
	act func(p *mcpsecure.Policy, c mcpsecure.Connector) error) {
	id := strings.TrimSpace(r.PathValue("id"))
	sp, ok := s.mcpSpecByID(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到 MCP 服务: " + id})
		return
	}
	c := s.mcpConnectorOf(sp)
	st := s.mcpSecurity()
	st.mu.Lock()
	st.loadLocked(s)
	err := act(st.policy, c)
	if err == nil {
		err = st.saveLocked(s)
	}
	decision := st.policy.CheckStart(c)
	banner := st.policy.Banner()
	st.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "decision": decision, "banner": banner,
	})
}

// handleMCPConnectorAuthorize 防线二：逐连接器授权。
func (s *Server) handleMCPConnectorAuthorize(w http.ResponseWriter, r *http.Request) {
	s.mcpSecurityAction(w, r, func(p *mcpsecure.Policy, c mcpsecure.Connector) error {
		return p.AuthorizeConnector(c)
	})
}

// handleMCPConnectorConfirmFirstLaunch 防线三：首次启动二次确认。
func (s *Server) handleMCPConnectorConfirmFirstLaunch(w http.ResponseWriter, r *http.Request) {
	s.mcpSecurityAction(w, r, func(p *mcpsecure.Policy, c mcpsecure.Connector) error {
		return p.ConfirmFirstLaunch(c)
	})
}

// handleMCPConnectorWriteScope 写 scope 二次授权/撤销。
func (s *Server) handleMCPConnectorWriteScope(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Authorized bool `json:"authorized"`
	}
	_ = readJSONBody(r, &req)
	s.mcpSecurityAction(w, r, func(p *mcpsecure.Policy, c mcpsecure.Connector) error {
		p.SetWriteScopeAuthorized(c.ID, req.Authorized)
		return nil
	})
}

// handleMCPConnectorRevoke 撤销连接器全部安全授权。
func (s *Server) handleMCPConnectorRevoke(w http.ResponseWriter, r *http.Request) {
	s.mcpSecurityAction(w, r, func(p *mcpsecure.Policy, c mcpsecure.Connector) error {
		p.RevokeConnector(c.ID)
		return nil
	})
}

// mcpSecurityActionRevoke 删除连接器时清安全授权（非 HTTP 路径）。
func (s *Server) mcpSecurityActionRevoke(id string) {
	st := s.mcpSecurity()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked(s)
	st.policy.RevokeConnector(id)
	_ = st.saveLocked(s)
}
