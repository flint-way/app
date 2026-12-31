package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	coremcp "github.com/flint-way/core/mcp"
	"github.com/flint-way/core/mcpsecure"
)

// mcpService 是 MCP 域的状态与锁（嵌入 Server）：服务规格、运行中
// client、启停代际与生态层。生态层在 New 构造期实例化；规格文件
// 首用加载（mcpConfigPath 是测试注入缝，New 后可改指）。
type mcpService struct {
	mcpMu         sync.Mutex
	mcpLoaded     bool
	mcpConfigPath string
	mcpSpecs      map[string]MCPServerSpec
	mcpClients    map[string]*mcpRuntimeEntry
	// MCP 启停代际：每次 start/stop/delete/close 递增代际并取消
	// 在途启动，迟到完成的连接按代际校验丢弃并关闭，防并发启停
	// 泄漏子进程、删除后复活。gen 表保留墓碑不删（同 id 重建时
	// 防旧代际撞号）。
	mcpGen         map[string]uint64
	mcpStartCancel map[string]context.CancelFunc
	mcpClosed      bool
	// MCP 连接缝（测试注入阻塞式 fake 连接编排竞态）；nil 用真实连接。
	mcpConnectFn func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error)
	mcpEco       *mcpEcoState // MCP 生态层（市场/OAuth/工具权限/健康，见 mcp_eco.go）
	mcpEcoOnce   sync.Once
	// E2 安全状态（开发者模式四防线/钥匙串，见 mcp_security.go）。
	mcpSecuritySt   *mcpSecurityState
	mcpSecurityOnce sync.Once
}

// MCPServerSpec 描述一个标准 MCP 服务配置（stdio 子进程或 Streamable HTTP）。
type MCPServerSpec struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	PresetID  string            `json:"preset_id,omitempty"`
	MarketID  string            `json:"market_id,omitempty"` // 市场目录项 id（生态层）
	Transport string            `json:"transport"`           // stdio | http
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Token     string            `json:"token,omitempty"`
	AutoStart bool              `json:"auto_start"`
	Enabled   bool              `json:"enabled"`
	// 远程 OAuth 配置（生态层，见 mcp_oauth.go）；端点为空时自动发现。
	OAuthClientID string   `json:"oauth_client_id,omitempty"`
	OAuthAuthURL  string   `json:"oauth_auth_url,omitempty"`
	OAuthTokenURL string   `json:"oauth_token_url,omitempty"`
	OAuthScopes   []string `json:"oauth_scopes,omitempty"`
}

// MCPServerStatus 描述运行中的 MCP 服务状态。
// 出站 JSON 经 MarshalJSON 脱敏：绝不回传 Token / Env 明文，
// 只给 has_token 与 env_keys（见 mcpServerStatusDTO）。
type MCPServerStatus struct {
	MCPServerSpec
	Status      string   `json:"status"`          // stopped | starting | running | error
	Error       string   `json:"error,omitempty"` // 人话原因 + 可操作修复（toast 直接展示）
	ErrorCode   string   `json:"error_code,omitempty"`
	ErrorHint   string   `json:"error_hint,omitempty"`
	ErrorDetail string   `json:"error_detail,omitempty"` // 子进程 stderr 摘要（前端折叠日志）
	ToolsCount  int      `json:"tools_count"`
	Tools       []string `json:"tools,omitempty"`
	ServerName  string   `json:"server_name,omitempty"`
	HasToken    bool     `json:"has_token"`
	EnvKeys     []string `json:"env_keys,omitempty"`
}

// mcpServerStatusDTO 是 MCP 服务状态的出站 DTO：无 token/env 字段，
// 凭据只以 has_token / env_keys 形式告知前端「已配置」。
type mcpServerStatusDTO struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	PresetID      string   `json:"preset_id,omitempty"`
	MarketID      string   `json:"market_id,omitempty"`
	Transport     string   `json:"transport"`
	Command       string   `json:"command,omitempty"`
	Args          []string `json:"args,omitempty"`
	URL           string   `json:"url,omitempty"`
	HasToken      bool     `json:"has_token"`
	EnvKeys       []string `json:"env_keys,omitempty"`
	AutoStart     bool     `json:"auto_start"`
	Enabled       bool     `json:"enabled"`
	OAuthClientID string   `json:"oauth_client_id,omitempty"`
	OAuthAuthURL  string   `json:"oauth_auth_url,omitempty"`
	OAuthTokenURL string   `json:"oauth_token_url,omitempty"`
	OAuthScopes   []string `json:"oauth_scopes,omitempty"`
	Status        string   `json:"status"`
	Error         string   `json:"error,omitempty"`
	ErrorCode     string   `json:"error_code,omitempty"`
	ErrorHint     string   `json:"error_hint,omitempty"`
	ErrorDetail   string   `json:"error_detail,omitempty"`
	ToolsCount    int      `json:"tools_count"`
	Tools         []string `json:"tools,omitempty"`
	ServerName    string   `json:"server_name,omitempty"`
}

// envKeysOf 返回 Env 的键名（排序），不含任何值。
func envKeysOf(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// MarshalJSON 脱敏出站：任何路径回传 MCPServerStatus 都不会带出
// Token / Env 明文（落盘走 MCPServerSpec，不受影响）。
func (st MCPServerStatus) MarshalJSON() ([]byte, error) {
	return json.Marshal(mcpServerStatusDTO{
		ID:            st.ID,
		Name:          st.Name,
		PresetID:      st.PresetID,
		MarketID:      st.MarketID,
		Transport:     st.Transport,
		Command:       st.Command,
		Args:          st.Args,
		URL:           st.URL,
		HasToken:      st.Token != "",
		EnvKeys:       envKeysOf(st.Env),
		AutoStart:     st.AutoStart,
		Enabled:       st.Enabled,
		OAuthClientID: st.OAuthClientID,
		OAuthAuthURL:  st.OAuthAuthURL,
		OAuthTokenURL: st.OAuthTokenURL,
		OAuthScopes:   st.OAuthScopes,
		Status:        st.Status,
		Error:         st.Error,
		ErrorCode:     st.ErrorCode,
		ErrorHint:     st.ErrorHint,
		ErrorDetail:   st.ErrorDetail,
		ToolsCount:    st.ToolsCount,
		Tools:         st.Tools,
		ServerName:    st.ServerName,
	})
}

// mergeMCPEnv 编辑保存时合并 Env：next 为 nil（请求未带 env）整体
// 保留旧值；next 非 nil 时以 next 为准，但空值回填旧值（前端编辑
// 表单只回传 env_keys + 空值表示「不改」），缺席的键视为删除。
func mergeMCPEnv(prev, next map[string]string) map[string]string {
	if next == nil {
		return prev
	}
	out := make(map[string]string, len(next))
	for k, v := range next {
		if v == "" {
			v = prev[k]
		}
		out[k] = v
	}
	return out
}

// MCPPresetSpec 描述一键安装的预置标准 MCP 能力目录项。
type MCPPresetSpec struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Desc      string            `json:"desc"`
	Icon      string            `json:"icon"`
	Transport string            `json:"transport"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	EnvKeys   []string          `json:"env_keys,omitempty"`
	Guide     string            `json:"guide"`
	Installed bool              `json:"installed"`
	Running   bool              `json:"running"`
	ServerID  string            `json:"server_id,omitempty"`
	Defaults  map[string]string `json:"-"`
}

// RuntimeInfo 描述单个外部 MCP 运行时（node/npx/python/uvx）的探测结果。
type RuntimeInfo struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
}

// RuntimeCheckResult 汇总本机标准 MCP 运行时环境。
type RuntimeCheckResult struct {
	Node   RuntimeInfo `json:"node"`
	Npx    RuntimeInfo `json:"npx"`
	Python RuntimeInfo `json:"python"`
	Uvx    RuntimeInfo `json:"uvx"`
}

type mcpRuntimeEntry struct {
	client     coremcp.Client
	status     string
	errMsg     string
	errCode    string
	errHint    string
	errDetail  string // 最近一次启动失败的子进程 stderr 摘要
	tools      []string
	serverName string
}

var builtinMCPPresets = []MCPPresetSpec{
	{
		ID:        "web-search",
		Name:      "联网搜索与网页抓取 (Fetch)",
		Desc:      "标准 MCP 网页抓取与公开信息检索，适合事实核查与资料收集",
		Icon:      "globe",
		Transport: "stdio",
		Command:   "uvx",
		Args:      []string{"mcp-server-fetch"},
		Guide:     "请帮我使用已挂载的网页抓取 MCP 工具检索并总结最新网页内容。",
	},
	{
		ID:        "browser",
		Name:      "浏览器自动化 (Playwright MCP)",
		Desc:      "浏览器操作走 MCP 预设（无原生 CDP）：自动打开网页、点击交互与提取页面内容。启用：点「安装并启动」即可，需本机有 Node.js（npx），首次启动会下载 Playwright MCP",
		Icon:      "compass",
		Transport: "stdio",
		Command:   "npx",
		Args:      []string{"-y", "@playwright/mcp@latest"},
		Guide:     "请使用已启用的浏览器自动化（Playwright MCP）预设打开网页并帮我提取关键信息；如果预设还没安装或没运行，请告诉我去设置→扩展 / MCP 里启用。",
	},
	{
		ID:        "documents",
		Name:      "个人文档与目录 (Filesystem MCP)",
		Desc:      "标准 Filesystem MCP，安全授权访问个人文档/下载目录",
		Icon:      "file-text",
		Transport: "stdio",
		Command:   "npx",
		Args:      []string{"-y", "@modelcontextprotocol/server-filesystem", "."},
		Guide:     "请使用 Filesystem MCP 帮我整理和总结指定目录中的文档。",
	},
	{
		ID:        "notes",
		Name:      "本地笔记库 (Notes / Markdown MCP)",
		Desc:      "读写个人 Markdown / Obsidian 笔记库与知识卡片",
		Icon:      "file-text",
		Transport: "stdio",
		Command:   "npx",
		Args:      []string{"-y", "@modelcontextprotocol/server-filesystem", "."},
		Guide:     "请帮我检索并整理我的本地 Markdown 笔记库。",
	},
	{
		ID:        "mail-calendar",
		Name:      "邮件与日程 (IMAP / SMTP MCP)",
		Desc:      "邮件走 MCP 预设（无原生 IMAP）：支持 Gmail (imap.gmail.com)、Outlook (outlook.office365.com)、QQ (imap.qq.com)、163 (imap.163.com)。启用：点「配置并安装」，填 IMAP_HOST/IMAP_USER/IMAP_PASS（邮箱授权码，不是登录密码；需本机有 uvx），凭据在 Windows 上通过 DPAPI 加密落盘",
		Icon:      "mail",
		Transport: "stdio",
		Command:   "uvx",
		Args:      []string{"mcp-server-email"},
		EnvKeys:   []string{"IMAP_HOST", "IMAP_USER", "IMAP_PASS"},
		Guide:     "请使用已启用的邮件（IMAP / SMTP MCP）预设帮我查看最近未读的重要邮件并整理成今日待办；如果预设还没安装或没运行，请告诉我去设置→扩展 / MCP 里配置启用。",
	},
	{
		ID:        "calendar-caldav",
		Name:      "个人日历同步 (CalDAV / ICS MCP)",
		Desc:      "连接云端 CalDAV（iCloud / 飞书 / Nextcloud）或本地 .ics，用于晨报汇总当日日程。注意：与内置本地日历（manage_calendar）互不镜像——本地日程不会推到云端，云端日程也不会落进本地表",
		Icon:      "calendar",
		Transport: "stdio",
		Command:   "uvx",
		Args:      []string{"mcp-server-caldav"},
		EnvKeys:   []string{"CALDAV_URL", "CALDAV_USER", "CALDAV_PASS"},
		Guide:     "请帮我汇总今天的日历安排并提醒重要会议。",
	},
}

func newMCPServerID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "mcp_" + hex.EncodeToString(b[:])
}

func (s *Server) resolveMCPConfigPath() string {
	if s.mcpConfigPath != "" {
		return s.mcpConfigPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "mcp_servers.json")
}

func (s *Server) loadMCPLocked() {
	if s.mcpLoaded {
		return
	}
	s.mcpLoaded = true
	securePrivateFile(s.resolveMCPConfigPath()) // 旧版 0644 明文 token 启动即收紧
	if s.mcpSpecs == nil {
		s.mcpSpecs = make(map[string]MCPServerSpec)
	}
	if s.mcpClients == nil {
		s.mcpClients = make(map[string]*mcpRuntimeEntry)
	}
	var doc struct {
		Servers []MCPServerSpec `json:"servers"`
	}
	if !s.loadJSONFile(s.resolveMCPConfigPath(), &doc) {
		return
	}
	for _, sp := range doc.Servers {
		if sp.ID != "" {
			if sp.Transport == "" {
				sp.Transport = "stdio"
			}
			sp.Token = unprotectSecret(sp.Token)
			if sp.Token == "" {
				// 静态 token 已迁钥匙串（见 saveMCPLocked），文件里只剩空值。
				if tok, ok := s.loadMCPSecret("static:" + sp.ID); ok {
					sp.Token = tok
				}
			}
			if len(sp.Env) > 0 {
				envCopy := make(map[string]string, len(sp.Env))
				for k, v := range sp.Env {
					envCopy[k] = unprotectSecret(v)
				}
				sp.Env = envCopy
			}
			s.mcpSpecs[sp.ID] = sp
		}
	}
}

func (s *Server) saveMCPLocked() error {
	path := s.resolveMCPConfigPath()
	if path == "" {
		return nil
	}
	list := make([]MCPServerSpec, 0, len(s.mcpSpecs))
	for _, sp := range s.mcpSpecs {
		cp := sp
		// 静态 token 进钥匙串（Win DPAPI/mac Keychain/Linux 显式降级），
		// 配置文件不再落 token；钥匙串不可用才回退旧 protectSecret 落盘。
		if sp.Token != "" && s.storeMCPSecret("static:"+sp.ID, sp.Token) {
			cp.Token = ""
		} else {
			if sp.Token == "" {
				s.deleteMCPSecret("static:" + sp.ID)
			}
			cp.Token = protectSecret(sp.Token)
		}
		if len(sp.Env) > 0 {
			envCopy := make(map[string]string, len(sp.Env))
			for k, v := range sp.Env {
				if isSensitiveEnvKey(k) {
					envCopy[k] = protectSecret(v)
				} else {
					envCopy[k] = v
				}
			}
			cp.Env = envCopy
		}
		list = append(list, cp)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return s.writeJSONAtomically(path, map[string]any{"servers": list})
}

func resolveCommandPath(cmd string) (string, bool) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", false
	}
	if p, err := exec.LookPath(cmd); err == nil {
		return p, true
	}
	// GUI 进程的 PATH 常不含用户级安装目录（Windows .local\bin、
	// macOS ~/.local/bin），按已知落点兜底探测；含应用自管 uv 目录。
	if base := commandBaseName(cmd); base == "uvx" || base == "uv" {
		exe := base
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		candidates := []string{filepath.Join(managedUVDir(), exe)}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidates = append(candidates,
				filepath.Join(home, ".local", "bin", exe),
				filepath.Join(home, ".cargo", "bin", exe),
			)
		}
		for _, c := range candidates {
			if fileExists(c) {
				return c, true
			}
		}
	}
	if runtime.GOOS == "windows" {
		for _, ext := range []string{".exe", ".cmd", ".bat"} {
			if !strings.HasSuffix(strings.ToLower(cmd), ext) {
				if p, err := exec.LookPath(cmd + ext); err == nil {
					return p, true
				}
			}
		}
		home, _ := os.UserHomeDir()
		localApp := os.Getenv("LOCALAPPDATA")
		appData := os.Getenv("APPDATA")
		progFiles := os.Getenv("ProgramFiles")
		var candidates []string
		switch strings.ToLower(cmd) {
		case "uvx", "uv":
			exe := strings.ToLower(cmd) + ".exe"
			if home != "" {
				candidates = append(candidates,
					filepath.Join(home, ".local", "bin", exe),
					filepath.Join(home, ".cargo", "bin", exe),
				)
			}
			if localApp != "" {
				candidates = append(candidates, filepath.Join(localApp, "Programs", "uv", exe))
			}
		case "npx", "node":
			bin := strings.ToLower(cmd)
			if bin == "npx" {
				bin = "npx.cmd"
			} else {
				bin = "node.exe"
			}
			if progFiles != "" {
				candidates = append(candidates, filepath.Join(progFiles, "nodejs", bin))
			}
			if appData != "" {
				candidates = append(candidates, filepath.Join(appData, "npm", bin))
			}
			if home != "" {
				candidates = append(candidates,
					filepath.Join(home, "scoop", "shims", bin),
					filepath.Join(home, ".volta", "bin", bin),
				)
			}
			if localApp != "" {
				candidates = append(candidates, filepath.Join(localApp, "Programs", "nodejs", bin))
			}
		}
		for _, c := range candidates {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				return c, true
			}
		}
	}
	return "", false
}

func checkRuntimeBin(names ...string) RuntimeInfo {
	for _, n := range names {
		if p, ok := resolveCommandPath(n); ok {
			return RuntimeInfo{Name: n, Available: true, Path: p}
		}
	}
	return RuntimeInfo{Name: names[0], Available: false}
}

func checkMCPRuntimes() RuntimeCheckResult {
	return RuntimeCheckResult{
		Node:   checkRuntimeBin("node"),
		Npx:    checkRuntimeBin("npx", "npx.cmd"),
		Python: checkRuntimeBin("python", "python3"),
		Uvx:    checkRuntimeBin("uvx", "uv"), // uv 在即可经 uv tool run 充当 uvx
	}
}

func (s *Server) emitMCPStatus(id, name, status, errMsg string, toolsCount int) {
	s.emitWailsEvent("workbench:mcp_status", map[string]any{
		"id":          id,
		"name":        name,
		"status":      status,
		"error":       errMsg,
		"tools_count": toolsCount,
	})
}

// emitMCPStartError 状态事件带结构化错误（人话原因/修复建议/stderr 摘要）。
func (s *Server) emitMCPStartError(id, name string, se *mcpStartError) {
	s.emitWailsEvent("workbench:mcp_status", map[string]any{
		"id":           id,
		"name":         name,
		"status":       "error",
		"error":        se.Error(),
		"error_code":   se.Code,
		"error_hint":   se.Hint,
		"error_detail": se.Detail,
		"tools_count":  0,
	})
}

func (s *Server) listMCPStatusLocked() ([]MCPServerStatus, []MCPPresetSpec) {
	servers := make([]MCPServerStatus, 0, len(s.mcpSpecs))
	presetToServer := make(map[string]MCPServerStatus)
	for _, sp := range s.mcpSpecs {
		st := MCPServerStatus{
			MCPServerSpec: sp,
			Status:        "stopped",
			HasToken:      sp.Token != "",
			EnvKeys:       envKeysOf(sp.Env),
		}
		if rt, ok := s.mcpClients[sp.ID]; ok && rt != nil {
			st.Status = rt.status
			st.Error = rt.errMsg
			st.ErrorCode = rt.errCode
			st.ErrorHint = rt.errHint
			st.ErrorDetail = rt.errDetail
			st.ToolsCount = len(rt.tools)
			st.Tools = append([]string(nil), rt.tools...)
			st.ServerName = rt.serverName
		}
		servers = append(servers, st)
		if sp.PresetID != "" {
			presetToServer[sp.PresetID] = st
		}
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })

	presets := make([]MCPPresetSpec, 0, len(builtinMCPPresets))
	for _, p := range builtinMCPPresets {
		if st, ok := presetToServer[p.ID]; ok {
			p.Installed = true
			p.Running = st.Status == "running"
			p.ServerID = st.ID
		}
		presets = append(presets, p)
	}
	return servers, presets
}

// --- MCP 启停生命周期：代际校验防并发泄漏/复活 ---
//
// 历史问题：start 在连接期间（最长 60s+）不持锁且无代际校验——
// 并发两次 start 各拉一个子进程，后完成者覆盖 map，先完成者泄漏
// 永不关闭；start 期间 stop/delete，完成后仍写回 running +
// Enabled=true，删除的服务「复活」并落盘；client.Close 在 mcpMu
// 内串行无超时，一个挂死子进程堵住全部 MCP 操作与退出。
//
// 修复：每次 start/stop/delete/upsert/close 递增该 server 的代际
// 并取消在途启动的 ctx；连接完成提交时校验代际仍为当前、spec
// 仍存在、未关闭，过期结果关闭其 client 后丢弃（不写状态、不
// 注册工具、不触发自动重连）；Close 一律锁外有界执行。

var errMCPStartSuperseded = errors.New("MCP 启动已被停止/删除/新的启动取代")

// mcpClientCloseTimeout 单个 client Close 的最长等待（测试可调小）。
var mcpClientCloseTimeout = 5 * time.Second

// closeMCPClientBounded 有界关闭 client：挂死的子进程不拖住
// 启停 handler 与应用退出（超时放弃等待，进程退出兜底）。
func closeMCPClientBounded(cli coremcp.Client) {
	if cli == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cli.Close()
	}()
	select {
	case <-done:
	case <-time.After(mcpClientCloseTimeout):
	}
}

// bumpMCPGenLocked 递增代际并取消在途启动，返回新代际。持 mcpMu 调用。
func (s *Server) bumpMCPGenLocked(id string) uint64 {
	if s.mcpGen == nil {
		s.mcpGen = make(map[string]uint64)
	}
	if s.mcpStartCancel == nil {
		s.mcpStartCancel = make(map[string]context.CancelFunc)
	}
	s.mcpGen[id]++
	if cancel, ok := s.mcpStartCancel[id]; ok {
		cancel()
		delete(s.mcpStartCancel, id)
	}
	return s.mcpGen[id]
}

// mcpGenCurrentLocked 代际仍当前、spec 仍存在且未关闭才可提交。持 mcpMu 调用。
func (s *Server) mcpGenCurrentLocked(id string, gen uint64) bool {
	if s.mcpClosed || s.mcpGen[id] != gen {
		return false
	}
	_, ok := s.mcpSpecs[id]
	return ok
}

func (s *Server) mcpGenCurrent(id string, gen uint64) bool {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	return s.mcpGenCurrentLocked(id, gen)
}

// mcpStatusSnapshotLocked 当前状态快照（不存在返回 stopped 占位）。持 mcpMu 调用。
func (s *Server) mcpStatusSnapshotLocked(id string, fallback MCPServerSpec) MCPServerStatus {
	servers, _ := s.listMCPStatusLocked()
	for _, item := range servers {
		if item.ID == id {
			return item
		}
	}
	return MCPServerStatus{MCPServerSpec: fallback, Status: "stopped"}
}

// connectMCPServer 真实连接（http/stdio），start 的连接缝默认实现。
func (s *Server) connectMCPServer(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error) {
	id := sp.ID
	var cli coremcp.Client
	var err error
	if strings.EqualFold(sp.Transport, "http") {
		// Bearer 经 mcpBearerTransport 每请求注入（OAuth token 过期自动
		// 刷新，静态 token 兜底），不再把 token 固定在连接配置里。
		cli, err = coremcp.NewHTTPClient(ctx, coremcp.HTTPConfig{
			Endpoint:   sp.URL,
			HTTPClient: s.mcpHTTPClient(sp),
		})
	} else {
		// 预设授权目录失效（"."、已删除）先自动修复并持久化，
		// 用户点一次重连即可恢复；修不好再报人话错误，不白拉子进程。
		if repairPresetFilesystemDirs(&sp, defaultAuthorizedDir(s.currentWorkDir())) {
			s.mcpMu.Lock()
			if cur, exists := s.mcpSpecs[id]; exists {
				cur.Args = sp.Args
				s.mcpSpecs[id] = cur
				s.saveMCPLocked()
			}
			s.mcpMu.Unlock()
		}
		if verr := validateStdioSpec(sp); verr != nil {
			err = verr
		}
		var cmd stdioCommand
		if err == nil {
			cmd, err = resolveStdioCommand(sp)
			if err != nil && (commandBaseName(sp.Command) == "uvx" || commandBaseName(sp.Command) == "uv") {
				// uv/uvx 都没有才自动安装（已有 uv 时 resolve 已复用，
				// 不会走到这里去和占用进程抢文件）；安装互斥见 mcp_start.go。
				s.emitMCPStatus(sp.ID, sp.Name, "starting", "未检测到 uv，正在自动安装 uv 运行时…", 0)
				if _, instErr := installUVRuntime(ctx); instErr != nil {
					err = instErr
				} else {
					cmd, err = resolveStdioCommand(sp)
				}
			}
		}
		if err == nil {
			envList := make([]string, 0, len(sp.Env))
			for k, v := range sp.Env {
				if strings.TrimSpace(k) != "" {
					envList = append(envList, k+"="+v)
				}
			}
			cli, err = coremcp.NewStdioClient(ctx, coremcp.StdioConfig{
				Command: cmd.Command,
				Args:    cmd.Args,
				Env:     envList,
				// 首次启动 npx/uvx 要联网下载包，30s 在慢网络下不够。
				InitTimeout: 60 * time.Second,
			})
			if err != nil {
				// core 吞子进程 stderr，只剩 transport closed；
				// 同 argv 探针重跑一次抓 stderr，翻译成人话原因。
				stderrText, probeNote := probeStdioFailure(ctx, cmd, envList)
				err = classifyStdioFailure(sp, cmd, err, stderrText, probeNote)
			}
		}
	}

	return cli, err
}

func (s *Server) startMCPServer(ctx context.Context, id string) (MCPServerStatus, error) {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	sp, ok := s.mcpSpecs[id]
	if !ok {
		s.mcpMu.Unlock()
		return MCPServerStatus{}, fmt.Errorf("未找到 MCP 服务: %s", id)
	}
	if s.mcpClosed {
		s.mcpMu.Unlock()
		return MCPServerStatus{}, fmt.Errorf("应用正在退出，不再启动 MCP 服务")
	}
	// E2 安全门禁：第三方 stdio 四防线 / 远程 https+scope。
	// 锁序 mcpMu -> 安全状态锁（叶子锁），与 markMCPLaunched 一致。
	if decision := s.checkMCPStartSecurity(sp); !decision.Allowed {
		se := &mcpStartError{Code: decision.Code, Message: decision.Message, Hint: decision.Hint}
		s.mcpClients[id] = &mcpRuntimeEntry{
			status: "error", errMsg: se.Error(), errCode: se.Code, errHint: se.Hint,
		}
		st := s.mcpStatusSnapshotLocked(id, sp)
		s.mcpMu.Unlock()
		s.emitMCPStartError(sp.ID, sp.Name, se)
		return st, se
	}
	// 新代际取代在途启动（取消其 ctx）；旧 client 摘下锁外关闭，
	// 不在 mcpMu 内等子进程退出。
	gen := s.bumpMCPGenLocked(id)
	startCtx, cancel := context.WithCancel(ctx)
	s.mcpStartCancel[id] = cancel
	var prev coremcp.Client
	if rt, exists := s.mcpClients[id]; exists && rt != nil {
		prev = rt.client
	}
	s.mcpClients[id] = &mcpRuntimeEntry{status: "starting"}
	s.mcpMu.Unlock()
	defer func() {
		cancel()
		s.mcpMu.Lock()
		if s.mcpGen[id] == gen {
			delete(s.mcpStartCancel, id)
		}
		s.mcpMu.Unlock()
	}()

	s.emitMCPStatus(sp.ID, sp.Name, "starting", "", 0)
	closeMCPClientBounded(prev)
	if !s.mcpGenCurrent(id, gen) {
		// 关闭旧 client 期间被 stop/delete/新 start 取代：不再拉子进程。
		s.mcpMu.Lock()
		st := s.mcpStatusSnapshotLocked(id, sp)
		s.mcpMu.Unlock()
		return st, errMCPStartSuperseded
	}

	connect := s.mcpConnectFn
	if connect == nil {
		connect = s.connectMCPServer
	}
	cli, err := connect(startCtx, sp)

	if err != nil {
		se := asMCPStartError(err)
		if strings.EqualFold(sp.Transport, "http") && se.Code == "start_failed" {
			// token 失效类先翻译成人话（过期/撤销/权限不足），不甩原始报错。
			if te := mcpsecure.ClassifyTokenError(0, err, sp.Name); te != nil {
				se = &mcpStartError{Code: te.Code, Message: te.Message, Hint: te.Hint, cause: err}
			} else {
				se = &mcpStartError{
					Code:    "http_failed",
					Message: "远程 MCP 连接失败：" + err.Error(),
					Hint:    "请检查服务 URL 与网络；若需要 OAuth 授权，请先在健康面板点「连接授权」再重连",
					cause:   err,
				}
			}
		}
		s.mcpMu.Lock()
		if !s.mcpGenCurrentLocked(id, gen) {
			st := s.mcpStatusSnapshotLocked(id, sp)
			s.mcpMu.Unlock()
			return st, errMCPStartSuperseded
		}
		s.mcpClients[id] = &mcpRuntimeEntry{
			status: "error", errMsg: se.Error(),
			errCode: se.Code, errHint: se.Hint, errDetail: se.Detail,
		}
		cur := s.mcpSpecs[id]
		cur.Enabled = false
		s.mcpSpecs[id] = cur
		s.saveMCPLocked()
		st := s.mcpStatusSnapshotLocked(id, sp)
		// eco 回调与提交同持 mcpMu（锁序 mcpMu -> eco.mu），
		// 防 stop 的 onStop 与此处 onStartFailure 乱序复活自动重连。
		s.eco().onStartFailure(id, se)
		s.mcpMu.Unlock()
		s.emitMCPStartError(sp.ID, sp.Name, se)
		return st, se
	}

	specs := cli.Tools()
	toolNames := make([]string, 0, len(specs))
	for _, ts := range specs {
		toolNames = append(toolNames, ts.Name)
	}
	info := cli.ServerInfo()

	s.mcpMu.Lock()
	if !s.mcpGenCurrentLocked(id, gen) {
		// 已被 stop/delete/新 start/close 取代：关闭刚拉起的子进程，
		// 不写状态、不注册工具、不落盘——删除后不复活、并发不泄漏。
		st := s.mcpStatusSnapshotLocked(id, sp)
		s.mcpMu.Unlock()
		closeMCPClientBounded(cli)
		return st, errMCPStartSuperseded
	}
	s.mcpClients[id] = &mcpRuntimeEntry{
		client:     cli,
		status:     "running",
		tools:      toolNames,
		serverName: info.Name,
	}
	cur := s.mcpSpecs[id]
	cur.Enabled = true
	s.mcpSpecs[id] = cur
	s.saveMCPLocked()
	st := s.mcpStatusSnapshotLocked(id, sp)
	// 工具注册与 eco 回调在代际校验同一临界区内完成（锁序
	// mcpMu -> eco.mu）：stop/delete 无法插入校验与注册之间。
	s.registerMCPTools(cur, specs)
	s.eco().onStartSuccess(id)
	s.markMCPLaunched(cur)
	s.mcpMu.Unlock()

	s.emitMCPStatus(sp.ID, sp.Name, "running", "", len(toolNames))
	return st, nil
}

func (s *Server) stopMCPServer(id string) error {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	sp, ok := s.mcpSpecs[id]
	if !ok {
		s.mcpMu.Unlock()
		return fmt.Errorf("未找到 MCP 服务: %s", id)
	}
	// 代际递增 + 取消在途启动：迟到完成的连接将被丢弃并关闭，
	// 不会把已停止的服务写回 running。
	s.bumpMCPGenLocked(id)
	var cli coremcp.Client
	if rt, exists := s.mcpClients[id]; exists && rt != nil {
		cli = rt.client
	}
	s.mcpClients[id] = &mcpRuntimeEntry{status: "stopped"}
	sp.Enabled = false
	s.mcpSpecs[id] = sp
	s.saveMCPLocked()
	s.mcpMu.Unlock()

	closeMCPClientBounded(cli)
	s.eco().onStop(id) // 手动停止后不再自动重连
	s.emitMCPStatus(sp.ID, sp.Name, "stopped", "", 0)
	return nil
}

// closeAllMCPServers 关闭全部 MCP：标记 closed 拒绝新启动，代际
// 失效全部在途启动并取消，并行有界关闭已连接 client。
func (s *Server) closeAllMCPServers() {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	s.mcpClosed = true
	ids := make(map[string]bool)
	for id := range s.mcpSpecs {
		ids[id] = true
	}
	for id := range s.mcpClients {
		ids[id] = true
	}
	for id := range s.mcpStartCancel {
		ids[id] = true
	}
	var clients []coremcp.Client
	for id := range ids {
		s.bumpMCPGenLocked(id)
	}
	for id, rt := range s.mcpClients {
		if rt != nil && rt.client != nil {
			clients = append(clients, rt.client)
			rt.client = nil
			rt.status = "stopped"
			s.mcpClients[id] = rt
		}
	}
	s.mcpMu.Unlock()

	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Add(1)
		go func(cli coremcp.Client) {
			defer wg.Done()
			closeMCPClientBounded(cli)
		}(c)
	}
	wg.Wait()
}

func (s *Server) handleMCPRuntimes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, checkMCPRuntimes())
}

func (s *Server) handleMCPRuntimeInstall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Runtime string `json:"runtime"`
	}
	_ = readJSONBody(r, &req)
	rt := strings.ToLower(strings.TrimSpace(req.Runtime))
	if rt == "" || rt == "uvx" || rt == "uv" {
		p, err := installUVRuntime(r.Context())
		if err != nil {
			se := asMCPStartError(err)
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok": false, "error": se.Error(),
				"error_code": se.Code, "error_hint": se.Hint, "error_detail": se.Detail,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"path":     p,
			"runtimes": checkMCPRuntimes(),
		})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "暂不支持自动安装运行时: " + req.Runtime})
}

func (s *Server) handleMCPServersList(w http.ResponseWriter, r *http.Request) {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	servers, presets := s.listMCPStatusLocked()
	s.mcpMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"runtimes": checkMCPRuntimes(),
		"servers":  servers,
		"presets":  presets,
	})
}

func (s *Server) handleMCPServerUpsert(w http.ResponseWriter, r *http.Request) {
	var sp MCPServerSpec
	if err := readJSONBody(r, &sp); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sp.Name = strings.TrimSpace(sp.Name)
	if sp.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "服务名称不能为空"})
		return
	}
	if sp.Transport == "" {
		sp.Transport = "stdio"
	}
	if sp.Transport == "stdio" && strings.TrimSpace(sp.Command) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "stdio 命令不能为空"})
		return
	}
	if sp.Transport == "http" && strings.TrimSpace(sp.URL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "HTTP 端点 URL 不能为空"})
		return
	}
	if strings.TrimSpace(sp.ID) == "" {
		sp.ID = newMCPServerID()
	}

	s.mcpMu.Lock()
	s.loadMCPLocked()
	// 编辑既有服务时保留生态层字段（市场来源 / OAuth 配置），前端表单不回传它们。
	if prev, ok := s.mcpSpecs[sp.ID]; ok {
		if sp.MarketID == "" {
			sp.MarketID = prev.MarketID
		}
		if sp.OAuthClientID == "" {
			sp.OAuthClientID = prev.OAuthClientID
		}
		if sp.OAuthAuthURL == "" {
			sp.OAuthAuthURL = prev.OAuthAuthURL
		}
		if sp.OAuthTokenURL == "" {
			sp.OAuthTokenURL = prev.OAuthTokenURL
		}
		if len(sp.OAuthScopes) == 0 {
			sp.OAuthScopes = prev.OAuthScopes
		}
		// 凭据空值保留旧值：列表 API 已脱敏，前端编辑时 token/env
		// 只回传空值表示「不改」，不能把已存凭据清掉。
		if sp.Token == "" {
			sp.Token = prev.Token
		}
		sp.Env = mergeMCPEnv(prev.Env, sp.Env)
	}
	if _, exists := s.mcpSpecs[sp.ID]; exists {
		// 配置已变更：取消按旧配置在途的启动，迟到结果按代际丢弃。
		// 运行中 client 不强停（重启后新配置生效，与历史行为一致）。
		s.bumpMCPGenLocked(sp.ID)
	}
	s.mcpSpecs[sp.ID] = sp
	saveErr := s.saveMCPLocked()
	servers, _ := s.listMCPStatusLocked()
	s.mcpMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存 MCP 服务配置失败：" + saveErr.Error()})
		return
	}

	var out MCPServerStatus
	for _, item := range servers {
		if item.ID == sp.ID {
			out = item
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "server": out})
}

func (s *Server) handleMCPServerDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 id"})
		return
	}
	s.mcpMu.Lock()
	s.loadMCPLocked()
	// 代际递增 + 取消在途启动：启动迟到完成时按代际丢弃并关闭
	// 子进程，删除的服务不复活、不落盘。gen 墓碑保留防同 id 重建撞号。
	s.bumpMCPGenLocked(id)
	var cli coremcp.Client
	if rt, ok := s.mcpClients[id]; ok && rt != nil {
		cli = rt.client
	}
	delete(s.mcpClients, id)
	delete(s.mcpSpecs, id)
	saveErr := s.saveMCPLocked()
	s.mcpMu.Unlock()
	closeMCPClientBounded(cli)
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存 MCP 服务配置失败：" + saveErr.Error()})
		return
	}
	s.eco().onDelete(id) // 清权限记录与 OAuth token
	s.deleteMCPSecret("static:" + id)
	s.mcpSecurityActionRevoke(id) // 清安全授权，防同 id 重建继承旧授权
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleMCPServerStart(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	st, err := s.startMCPServer(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "server": st})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "server": st})
}

func (s *Server) handleMCPServerStop(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.stopMCPServer(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleMCPPresetInstall(w http.ResponseWriter, r *http.Request) {
	presetID := strings.TrimSpace(r.PathValue("id"))
	var found *MCPPresetSpec
	for i := range builtinMCPPresets {
		if builtinMCPPresets[i].ID == presetID {
			found = &builtinMCPPresets[i]
			break
		}
	}
	if found == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知 MCP 预设: " + presetID})
		return
	}

	var req struct {
		Env       map[string]string `json:"env,omitempty"`
		AutoStart *bool             `json:"auto_start,omitempty"`
		Dir       string            `json:"dir,omitempty"` // Filesystem 预设授权目录（可选）
	}
	_ = readJSONBody(r, &req)

	sp := MCPServerSpec{
		ID:        "preset_" + found.ID,
		Name:      found.Name,
		PresetID:  found.ID,
		Transport: found.Transport,
		Command:   found.Command,
		Args:      append([]string(nil), found.Args...),
		Env:       req.Env,
		AutoStart: true,
	}
	if (found.ID == "documents" || found.ID == "notes") && len(sp.Args) > 0 && sp.Args[len(sp.Args)-1] == "." {
		// 授权目录：显式选择 > 当前工作区 > ~/Documents > 家目录。
		// 都不可用时保留 "."，启动自检会报「请先选择目录」人话错误，
		// 而不是拉起子进程死于 transport closed。
		dir := strings.TrimSpace(req.Dir)
		if dir == "" {
			dir = defaultAuthorizedDir(s.currentWorkDir())
		}
		if dir != "" {
			sp.Args[len(sp.Args)-1] = dir
		}
	}

	s.mcpMu.Lock()
	s.loadMCPLocked()
	// 重装预设不丢已存凭据：请求未带 env/token 时保留旧值。
	if prev, ok := s.mcpSpecs[sp.ID]; ok {
		if sp.Token == "" {
			sp.Token = prev.Token
		}
		sp.Env = mergeMCPEnv(prev.Env, sp.Env)
	}
	s.mcpSpecs[sp.ID] = sp
	saveErr := s.saveMCPLocked()
	s.mcpMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存 MCP 服务配置失败：" + saveErr.Error()})
		return
	}

	startNow := true
	if req.AutoStart != nil {
		startNow = *req.AutoStart
	}
	if startNow {
		// 安装后立即试启动自检，结果随响应返回（self_check）。
		st, err := s.startMCPServer(r.Context(), sp.ID)
		check := selfCheckFromStart(st, err)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": false, "installed": true, "error": err.Error(),
				"error_code": check.ErrorCode, "error_hint": check.ErrorHint,
				"self_check": check, "server": st,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installed": true, "self_check": check, "server": st})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "installed": true,
		"self_check": mcpSelfCheck{Checked: false},
		"server":     MCPServerStatus{MCPServerSpec: sp, Status: "stopped"},
	})
}
