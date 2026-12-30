package server

// MCP 生态层（feat/mcp-ecosystem）：在既有 MCP 管理器（handlers_mcp.go）之上
// 增加工具级权限、连接健康与自动重连。市场目录见 mcp_market.go，远程
// OAuth 见 mcp_oauth.go。
//
// 工具权限三态（每 server 每 tool，持久化于 mcp_eco.json）：
//   - enabled（启用）：用户显式信任，Metadata 声明 L0，免审批直接执行；
//   - approval（需审批，默认）：Metadata 声明 L1，走 core 现有风控审批卡片；
//   - disabled（禁用）：不注册进 agent，模型看不到；若本会话内已注册过，
//     core 注册表没有注销 API，降级为 Metadata L3 硬拦截 + Execute 拒绝，
//     重启后不再注册（真正不暴露）。这是已知降级，见 README TODO。
//
// 代理工具：core Registry 不支持注销/替换，旧实现每次启动重复 Register
// 会失败并保留指向已关闭 client 的 wrapper。这里每 (server, tool) 只注册
// 一个代理，Execute 时动态取当前 client 并复查权限，重启/重连后自动生效。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	coremcp "github.com/flint-way/core/mcp"
	"github.com/flint-way/core/tool"
)

// 工具权限三态。
const (
	mcpPermEnabled  = "enabled"
	mcpPermApproval = "approval"
	mcpPermDisabled = "disabled"
)

// 自动重连退避表：上限 5 次，间隔封顶 5 分钟，之后等用户手动重连。
var mcpReconnectBackoff = []time.Duration{
	5 * time.Second, 15 * time.Second, 45 * time.Second,
	2 * time.Minute, 5 * time.Minute,
}

const (
	mcpProbeInterval  = 60 * time.Second // 运行中连接的健康探测间隔
	mcpSupervisorTick = 5 * time.Second
)

// mcpHealth 单个 server 的连接健康记录（内存态，不持久化）。
type mcpHealth struct {
	Desired         bool      `json:"desired"`        // 用户希望它运行（手动停止后为 false）
	EverConnected   bool      `json:"ever_connected"` // 本会话成功连接过（自动重连前提）
	Attempts        int       `json:"reconnect_attempts"`
	NextRetryAt     time.Time `json:"next_retry_at,omitempty"`
	ConnectedAt     time.Time `json:"connected_at,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	LastErrorCode   string    `json:"last_error_code,omitempty"`
	LastErrorHint   string    `json:"last_error_hint,omitempty"`
	LastErrorDetail string    `json:"last_error_detail,omitempty"` // 子进程 stderr 摘要
	LastChangeAt    time.Time `json:"last_change_at,omitempty"`
	Note            string    `json:"note,omitempty"` // 如工具名冲突未注册
	lastProbeAt     time.Time
	probing         bool
}

// mcpEcoState 生态层全部状态，自带锁；与 mcpMu 的锁序约定：
// 需要同时持有时先 mcpMu 后 eco.mu，eco 内部回调 startMCPServer 前必须释放 eco.mu。
type mcpEcoState struct {
	srv *Server

	mu          sync.Mutex
	loaded      bool
	registryURL string
	perms       map[string]map[string]string // serverID -> tool -> perm
	health      map[string]*mcpHealth
	proxies     map[string]*mcpProxyTool // serverID\x00tool -> proxy（已注册进 agent 的）

	tokensLoaded bool
	tokens       map[string]*mcpOAuthToken
	flows        map[string]*mcpOAuthFlow // serverID -> 进行中的授权流
	refreshMu    sync.Mutex               // 串行化 token 刷新，防 refresh_token 轮换竞态
	flowStartMu  sync.Map                 // serverID -> *sync.Mutex，串行化同服务授权流启动

	marketMu     sync.Mutex
	marketCache  *mcpMarketCacheFile
	marketLoaded bool

	supMu   sync.Mutex
	supStop chan struct{}
	supDone chan struct{}
	closed  bool

	// 测试注入缝。
	nowFn   func() time.Time
	startFn func(ctx context.Context, id string) (MCPServerStatus, error)
	probeFn func(ctx context.Context, cli coremcp.Client) error
	openURL func(ctx context.Context, url string) error
	httpDo  func(req *http.Request) (*http.Response, error)
}

func (s *Server) eco() *mcpEcoState {
	s.mcpEcoOnce.Do(func() {
		e := &mcpEcoState{
			srv:     s,
			perms:   make(map[string]map[string]string),
			health:  make(map[string]*mcpHealth),
			proxies: make(map[string]*mcpProxyTool),
			tokens:  make(map[string]*mcpOAuthToken),
			flows:   make(map[string]*mcpOAuthFlow),
			nowFn:   time.Now,
		}
		e.startFn = s.startMCPServer
		e.probeFn = func(ctx context.Context, cli coremcp.Client) error {
			_, err := cli.RefreshTools(ctx)
			return err
		}
		s.mcpEco = e
	})
	return s.mcpEco
}

func (e *mcpEcoState) now() time.Time { return e.nowFn() }

// ecoDir 与 mcp_servers.json 同目录。
func (e *mcpEcoState) ecoDir() string {
	return filepath.Dir(e.srv.resolveMCPConfigPath())
}

func (e *mcpEcoState) ecoConfigPath() string {
	return filepath.Join(e.ecoDir(), "mcp_eco.json")
}

type mcpEcoConfigFile struct {
	RegistryURL     string                       `json:"registry_url,omitempty"`
	ToolPermissions map[string]map[string]string `json:"tool_permissions,omitempty"`
}

// loadLocked 调用方须持有 e.mu。
func (e *mcpEcoState) loadLocked() {
	if e.loaded {
		return
	}
	e.loaded = true
	var doc mcpEcoConfigFile
	if !e.srv.loadJSONFile(e.ecoConfigPath(), &doc) {
		return
	}
	e.registryURL = strings.TrimSpace(doc.RegistryURL)
	for sid, tools := range doc.ToolPermissions {
		m := make(map[string]string, len(tools))
		for name, perm := range tools {
			if validMCPPerm(perm) {
				m[name] = perm
			}
		}
		if len(m) > 0 {
			e.perms[sid] = m
		}
	}
}

// saveLocked 调用方须持有 e.mu。权限与注册表 URL 非敏感，0644 即可。
func (e *mcpEcoState) saveLocked() error {
	return e.srv.writeJSONAtomically(e.ecoConfigPath(), mcpEcoConfigFile{
		RegistryURL:     e.registryURL,
		ToolPermissions: e.perms,
	})
}

func validMCPPerm(p string) bool {
	return p == mcpPermEnabled || p == mcpPermApproval || p == mcpPermDisabled
}

// perm 返回工具权限，未设置时默认需审批（与生态层上线前的 L1 行为一致）。
func (e *mcpEcoState) perm(serverID, toolName string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if m, ok := e.perms[serverID]; ok {
		if p, ok := m[toolName]; ok && validMCPPerm(p) {
			return p
		}
	}
	return mcpPermApproval
}

func (e *mcpEcoState) setPerm(serverID, toolName, perm string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if e.perms[serverID] == nil {
		e.perms[serverID] = make(map[string]string)
	}
	e.perms[serverID][toolName] = perm
	e.saveLocked()
}

func (e *mcpEcoState) healthLocked(serverID string) *mcpHealth {
	h, ok := e.health[serverID]
	if !ok {
		h = &mcpHealth{}
		e.health[serverID] = h
	}
	return h
}

// --- 代理工具 ---

type mcpProxyTool struct {
	eco      *mcpEcoState
	serverID string
	toolName string

	mu   sync.RWMutex
	spec coremcp.ToolSpec
}

var _ tool.Tool = (*mcpProxyTool)(nil)
var _ tool.MetadataProvider = (*mcpProxyTool)(nil)

func (p *mcpProxyTool) updateSpec(spec coremcp.ToolSpec) {
	p.mu.Lock()
	p.spec = spec
	p.mu.Unlock()
}

func (p *mcpProxyTool) Definition() tool.ToolDefinition {
	p.mu.RLock()
	defer p.mu.RUnlock()
	params := p.spec.InputSchema
	if params == nil {
		params = map[string]any{}
	}
	return tool.ToolDefinition{
		Name:        p.toolName,
		Description: p.spec.Description,
		Parameters:  params,
	}
}

// Metadata 按当前权限动态声明风险等级，core 风控据此决定免审批/审批卡片/硬拦截。
func (p *mcpProxyTool) Metadata() tool.ToolMetadata {
	switch p.eco.perm(p.serverID, p.toolName) {
	case mcpPermEnabled:
		// 用户显式信任该工具：L0 免审批。ReadOnly 在此表示"用户已授权直通"，
		// 并非断言工具本身只读，UI 文案会明示这一点。
		return tool.ToolMetadata{Category: tool.CategoryNetwork, ReadOnly: true, DefaultTier: "L0_SAFE"}
	case mcpPermDisabled:
		return tool.ToolMetadata{Category: tool.CategorySystem, SideEffect: true, DefaultTier: "L3_FORBIDDEN"}
	default:
		return tool.ToolMetadata{Category: tool.CategorySystem, SideEffect: true, DefaultTier: "L1_ELEVATED"}
	}
}

func (p *mcpProxyTool) Execute(ctx context.Context, arguments string) (string, error) {
	if p.eco.perm(p.serverID, p.toolName) == mcpPermDisabled {
		return "", fmt.Errorf("MCP 工具 %s 已被用户禁用", p.toolName)
	}
	cli := p.eco.srv.currentMCPClient(p.serverID)
	if cli == nil {
		return "", fmt.Errorf("MCP 服务未连接，工具 %s 暂不可用（可在扩展页手动重连）", p.toolName)
	}
	args := map[string]any{}
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &args); err != nil {
			return "", fmt.Errorf("invalid arguments JSON for %s: %w", p.toolName, err)
		}
	}
	out, err := cli.Call(ctx, p.toolName, args)
	if err != nil {
		p.eco.noteToolCallError(p.serverID, err)
	}
	return out, err
}

// currentMCPClient 返回运行中的 client，未运行返回 nil。
func (s *Server) currentMCPClient(id string) coremcp.Client {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	if rt, ok := s.mcpClients[id]; ok && rt != nil && rt.status == "running" {
		return rt.client
	}
	return nil
}

// registerMCPTools 把 server 的工具按权限注册为代理：禁用不注册，
// 已注册的只更新 spec。返回实际暴露给模型的工具数。
func (s *Server) registerMCPTools(sp MCPServerSpec, specs []coremcp.ToolSpec) int {
	e := s.eco()
	exposed := 0
	var conflicts []string
	for _, ts := range specs {
		if e.perm(sp.ID, ts.Name) == mcpPermDisabled {
			continue
		}
		key := sp.ID + "\x00" + ts.Name
		e.mu.Lock()
		proxy, exists := e.proxies[key]
		e.mu.Unlock()
		if exists {
			proxy.updateSpec(ts)
			exposed++
			continue
		}
		proxy = &mcpProxyTool{eco: e, serverID: sp.ID, toolName: ts.Name, spec: ts}
		if s.agent != nil {
			if err := s.agent.Register(proxy); err != nil {
				// 与内置工具或其他 server 同名：core 注册表先到先得，记录原因供 UI 展示。
				conflicts = append(conflicts, ts.Name)
				continue
			}
		}
		e.mu.Lock()
		e.proxies[key] = proxy
		e.mu.Unlock()
		exposed++
	}
	e.mu.Lock()
	h := e.healthLocked(sp.ID)
	if len(conflicts) > 0 {
		h.Note = "工具名冲突未注册（与已有工具同名）：" + strings.Join(conflicts, ", ")
	} else {
		h.Note = ""
	}
	e.mu.Unlock()
	return exposed
}

// exposedToModel 工具当前是否已注册进 agent（禁用且未注册过 => false）。
func (e *mcpEcoState) exposedToModel(serverID, toolName string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.proxies[serverID+"\x00"+toolName]
	return ok
}

// --- 健康与重连 ---

func (e *mcpEcoState) onStartSuccess(serverID string) {
	e.mu.Lock()
	h := e.healthLocked(serverID)
	h.Desired = true
	h.EverConnected = true
	h.Attempts = 0
	h.NextRetryAt = time.Time{}
	h.ConnectedAt = e.now()
	h.LastError = ""
	h.LastErrorCode = ""
	h.LastErrorHint = ""
	h.LastErrorDetail = ""
	h.LastChangeAt = e.now()
	h.lastProbeAt = e.now()
	e.mu.Unlock()
	e.ensureSupervisor()
}

func (e *mcpEcoState) onStartFailure(serverID string, err error) {
	se := asMCPStartError(err)
	e.mu.Lock()
	h := e.healthLocked(serverID)
	h.Desired = true
	h.LastError = se.Error()
	h.LastErrorCode = se.Code
	h.LastErrorHint = se.Hint
	h.LastErrorDetail = se.Detail
	h.LastChangeAt = e.now()
	e.scheduleRetryLocked(h)
	e.mu.Unlock()
	e.ensureSupervisor()
}

// scheduleRetryLocked 仅对本会话成功连接过的 server 自动重连：
// 首次启动就失败多半是配置/运行时问题，反复重试只会刷错误。
func (e *mcpEcoState) scheduleRetryLocked(h *mcpHealth) {
	if !h.Desired || !h.EverConnected || h.Attempts >= len(mcpReconnectBackoff) {
		h.NextRetryAt = time.Time{}
		return
	}
	h.NextRetryAt = e.now().Add(mcpReconnectBackoff[h.Attempts])
	h.Attempts++
}

func (e *mcpEcoState) onStop(serverID string) {
	e.mu.Lock()
	h := e.healthLocked(serverID)
	h.Desired = false
	h.Attempts = 0
	h.NextRetryAt = time.Time{}
	h.LastChangeAt = e.now()
	e.mu.Unlock()
}

func (e *mcpEcoState) onDelete(serverID string) {
	e.mu.Lock()
	e.loadLocked()
	delete(e.health, serverID)
	delete(e.perms, serverID)
	e.saveLocked()
	e.mu.Unlock()
	e.deleteToken(serverID)
	e.cancelFlow(serverID)
}

// noteToolCallError 工具调用失败时触发一次即时健康探测（节流 10s），
// 探测失败则走断开+退避重连。
func (e *mcpEcoState) noteToolCallError(serverID string, callErr error) {
	e.mu.Lock()
	h := e.healthLocked(serverID)
	if h.probing || e.now().Sub(h.lastProbeAt) < 10*time.Second {
		e.mu.Unlock()
		return
	}
	h.probing = true
	e.mu.Unlock()
	go e.probeServer(serverID)
}

func (e *mcpEcoState) ensureSupervisor() {
	e.supMu.Lock()
	defer e.supMu.Unlock()
	if e.closed || e.supStop != nil {
		return
	}
	e.supStop = make(chan struct{})
	e.supDone = make(chan struct{})
	go e.supervise(e.supStop, e.supDone)
}

func (e *mcpEcoState) close() {
	e.supMu.Lock()
	e.closed = true
	stop, done := e.supStop, e.supDone
	e.supStop, e.supDone = nil, nil
	e.supMu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	e.mu.Lock()
	flows := make([]*mcpOAuthFlow, 0, len(e.flows))
	for _, f := range e.flows {
		flows = append(flows, f)
	}
	e.flows = make(map[string]*mcpOAuthFlow)
	e.mu.Unlock()
	for _, f := range flows {
		f.shutdown()
	}
}

func (e *mcpEcoState) supervise(stop, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(mcpSupervisorTick)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			e.superviseOnce()
		}
	}
}

// superviseOnce 一轮监督：到期重连 + 运行中连接定期探测。
func (e *mcpEcoState) superviseOnce() {
	now := e.now()
	type action struct {
		id    string
		retry bool
	}
	var actions []action

	e.mu.Lock()
	for id, h := range e.health {
		if !h.Desired {
			continue
		}
		if !h.NextRetryAt.IsZero() && !now.Before(h.NextRetryAt) {
			h.NextRetryAt = time.Time{}
			actions = append(actions, action{id: id, retry: true})
			continue
		}
		if h.EverConnected && !h.probing && now.Sub(h.lastProbeAt) >= mcpProbeInterval {
			actions = append(actions, action{id: id})
		}
	}
	e.mu.Unlock()

	for _, a := range actions {
		if a.retry {
			// 仅当当前确实未运行时才重连，避免与手动启动竞态重复拉起。
			if e.srv.currentMCPClient(a.id) == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				_, _ = e.startFn(ctx, a.id)
				cancel()
			}
		} else {
			e.probeServer(a.id)
		}
	}
}

// probeServer 探测运行中连接；失败则标记断开并安排退避重连。
func (e *mcpEcoState) probeServer(serverID string) {
	cli := e.srv.currentMCPClient(serverID)
	e.mu.Lock()
	h := e.healthLocked(serverID)
	h.lastProbeAt = e.now()
	h.probing = false
	desired := h.Desired
	e.mu.Unlock()
	if cli == nil || !desired {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err := e.probeFn(ctx, cli)
	cancel()
	if err == nil {
		return
	}
	// 连接已断：关闭旧 client，状态置 error，安排退避重连。
	e.srv.markMCPDisconnected(serverID, cli, err)
	e.mu.Lock()
	h = e.healthLocked(serverID)
	h.LastError = err.Error()
	h.LastChangeAt = e.now()
	e.scheduleRetryLocked(h)
	e.mu.Unlock()
	e.srv.emitMCPStatus(serverID, e.srv.mcpServerName(serverID), "error", err.Error(), 0)
}

// markMCPDisconnected 标记断开：仅当当前 client 仍是被探测的那个
// 才生效——探测期间用户已重启/重连时，旧连接的失败不能误杀新连接。
func (s *Server) markMCPDisconnected(id string, cli coremcp.Client, err error) {
	s.mcpMu.Lock()
	rt, ok := s.mcpClients[id]
	if !ok || rt == nil || rt.client != cli {
		s.mcpMu.Unlock()
		return
	}
	s.mcpClients[id] = &mcpRuntimeEntry{status: "error", errMsg: err.Error(), tools: rt.tools, serverName: rt.serverName}
	s.mcpMu.Unlock()
	closeMCPClientBounded(cli)
}

func (s *Server) mcpServerName(id string) string {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.loadMCPLocked()
	if sp, ok := s.mcpSpecs[id]; ok {
		return sp.Name
	}
	return id
}

// --- 健康/权限 API ---

type mcpToolPermView struct {
	Name    string `json:"name"`
	Perm    string `json:"perm"` // enabled | approval | disabled
	Exposed bool   `json:"exposed_to_model"`
}

type mcpHealthView struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Transport    string            `json:"transport"`
	URL          string            `json:"url,omitempty"`
	Status       string            `json:"status"` // connected | connecting | disconnected | error
	RawStatus    string            `json:"raw_status"`
	Error        string            `json:"error,omitempty"`
	ErrorCode    string            `json:"error_code,omitempty"`
	ErrorHint    string            `json:"error_hint,omitempty"`
	ErrorDetail  string            `json:"error_detail,omitempty"`
	Health       *mcpHealth        `json:"health"`
	OAuth        mcpOAuthStatus    `json:"oauth"`
	Tools        []mcpToolPermView `json:"tools"`
	ToolsCount   int               `json:"tools_count"`
	ExposedCount int               `json:"exposed_count"`
}

func mcpHealthStatusLabel(raw string) string {
	switch raw {
	case "running":
		return "connected"
	case "starting":
		return "connecting"
	case "error":
		return "error"
	default:
		return "disconnected"
	}
}

func (s *Server) mcpHealthViews() []mcpHealthView {
	e := s.eco()
	s.mcpMu.Lock()
	s.loadMCPLocked()
	servers, _ := s.listMCPStatusLocked()
	s.mcpMu.Unlock()

	views := make([]mcpHealthView, 0, len(servers))
	for _, sv := range servers {
		e.mu.Lock()
		e.loadLocked()
		h := e.healthLocked(sv.ID)
		hCopy := *h
		e.mu.Unlock()

		// 工具清单：运行中以实际发现为准；未运行时展示已有权限记录，
		// 让用户能在启动前预设禁用。
		toolNames := append([]string(nil), sv.Tools...)
		if len(toolNames) == 0 {
			e.mu.Lock()
			for name := range e.perms[sv.ID] {
				toolNames = append(toolNames, name)
			}
			e.mu.Unlock()
			sort.Strings(toolNames)
		}
		tools := make([]mcpToolPermView, 0, len(toolNames))
		exposed := 0
		for _, name := range toolNames {
			perm := e.perm(sv.ID, name)
			exp := perm != mcpPermDisabled && e.exposedToModel(sv.ID, name)
			if exp {
				exposed++
			}
			tools = append(tools, mcpToolPermView{Name: name, Perm: perm, Exposed: exp})
		}
		errMsg := sv.Error
		if errMsg == "" {
			errMsg = hCopy.LastError
		}
		errCode, errHint, errDetail := sv.ErrorCode, sv.ErrorHint, sv.ErrorDetail
		if errCode == "" {
			errCode = hCopy.LastErrorCode
		}
		if errHint == "" {
			errHint = hCopy.LastErrorHint
		}
		if errDetail == "" {
			errDetail = hCopy.LastErrorDetail
		}
		views = append(views, mcpHealthView{
			ID: sv.ID, Name: sv.Name, Transport: sv.Transport, URL: sv.URL,
			Status: mcpHealthStatusLabel(sv.Status), RawStatus: sv.Status,
			Error: errMsg, ErrorCode: errCode, ErrorHint: errHint, ErrorDetail: errDetail,
			Health: &hCopy,
			OAuth:  e.oauthStatus(sv.MCPServerSpec),
			Tools:  tools, ToolsCount: len(tools), ExposedCount: exposed,
		})
	}
	return views
}

func (s *Server) handleMCPHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"servers":       s.mcpHealthViews(),
		"storage_note":  mcpTokenStorageNote,
		"max_reconnect": len(mcpReconnectBackoff),
	})
}

func (s *Server) handleMCPReconnect(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	e := s.eco()
	e.mu.Lock()
	h := e.healthLocked(id)
	h.Desired = true
	h.Attempts = 0
	h.NextRetryAt = time.Time{}
	e.mu.Unlock()
	st, err := s.startMCPServer(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "server": st})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "server": st})
}

func (s *Server) handleMCPToolPermission(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	toolName := strings.TrimSpace(r.PathValue("tool"))
	var req struct {
		Perm string `json:"perm"`
	}
	if err := readJSONBody(r, &req); err != nil || !validMCPPerm(req.Perm) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "perm 必须是 enabled / approval / disabled"})
		return
	}
	s.mcpMu.Lock()
	s.loadMCPLocked()
	sp, ok := s.mcpSpecs[id]
	s.mcpMu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到 MCP 服务: " + id})
		return
	}
	e := s.eco()
	e.setPerm(id, toolName, req.Perm)

	// 从禁用恢复且服务运行中：立即注册（此前被跳过注册的工具）。
	// 禁用已注册工具：core 无注销，靠 L3 硬拦截，重启后不再暴露。
	note := ""
	if req.Perm != mcpPermDisabled {
		if cli := s.currentMCPClient(id); cli != nil && !e.exposedToModel(id, toolName) {
			s.registerMCPTools(sp, cli.Tools())
		}
	} else if e.exposedToModel(id, toolName) {
		note = "已硬拦截该工具调用；其定义将在应用重启后从模型工具列表消失（core 注册表暂不支持注销）"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "server_id": id, "tool": toolName, "perm": req.Perm,
		"exposed_to_model": req.Perm != mcpPermDisabled && e.exposedToModel(id, toolName),
		"note":             note,
	})
}

// registerMCPEcoRoutes 生态层路由注册点（server.go 只加一行调用）。
func (s *Server) registerMCPEcoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mcp/market", s.handleMCPMarketList)
	mux.HandleFunc("PUT /api/mcp/market/registry", s.handleMCPMarketRegistry)
	mux.HandleFunc("POST /api/mcp/market/{id}/install", s.handleMCPMarketInstall)
	mux.HandleFunc("GET /api/mcp/health", s.handleMCPHealth)
	mux.HandleFunc("POST /api/mcp/servers/{id}/reconnect", s.handleMCPReconnect)
	mux.HandleFunc("PUT /api/mcp/servers/{id}/tools/{tool}/permission", s.handleMCPToolPermission)
	mux.HandleFunc("POST /api/mcp/servers/{id}/oauth/start", s.handleMCPOAuthStart)
	mux.HandleFunc("POST /api/mcp/servers/{id}/oauth/complete", s.handleMCPOAuthComplete)
	mux.HandleFunc("PUT /api/mcp/servers/{id}/oauth/config", s.handleMCPOAuthConfig)
	mux.HandleFunc("DELETE /api/mcp/servers/{id}/oauth", s.handleMCPOAuthDisconnect)
}
