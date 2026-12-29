package server

// MCP 市场：目录浏览 / 搜索 / 分类 / 一键安装。
//
// 目录源三级降级：
//  1. 可配置注册表 JSON（URL 存 mcp_eco.json，PUT /api/mcp/market/registry 修改）；
//  2. 本地缓存（上次成功拉取，mcp_market_cache.json，TTL 6h）；
//  3. 内置精选目录（下方 builtinMCPMarket，注明来源）。
// 注册表拉取失败时依次降级并在响应里标明 source 与 warning，绝不让市场空白。
//
// 注册表 JSON 格式（对象或裸数组均可）：
//   {"version":1,"name":"我的注册表","servers":[
//     {"id":"github","name":"GitHub","desc":"...","category":"开发工具",
//      "tags":["git"],"transport":"http","url":"https://.../mcp",
//      "risk":"medium","homepage":"https://...",
//      "oauth":{"client_id":"","auth_url":"","token_url":"","scopes":["repo"]}},
//     {"id":"fetch","name":"网页抓取","transport":"stdio","command":"uvx",
//      "args":["mcp-server-fetch"],"env_keys":[],"risk":"low"}]}
// 安装走既有 server spec 持久化（mcp_servers.json）与启停流程。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const mcpMarketCacheTTL = 6 * time.Hour

// MCPMarketEntry 市场目录项。Risk: low | medium | high（UI 小标签）。
type MCPMarketEntry struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Desc      string          `json:"desc"`
	Category  string          `json:"category"`
	Tags      []string        `json:"tags,omitempty"`
	Transport string          `json:"transport"` // stdio | http
	Command   string          `json:"command,omitempty"`
	Args      []string        `json:"args,omitempty"`
	EnvKeys   []string        `json:"env_keys,omitempty"`
	URL       string          `json:"url,omitempty"`
	Homepage  string          `json:"homepage,omitempty"`
	Source    string          `json:"source,omitempty"`
	Risk      string          `json:"risk,omitempty"`
	Guide     string          `json:"guide,omitempty"`
	OAuth     *MCPMarketOAuth `json:"oauth,omitempty"`
	Installed bool            `json:"installed"`
	Running   bool            `json:"running"`
	ServerID  string          `json:"server_id,omitempty"`
}

// MCPMarketOAuth 目录项声明的 OAuth 配置（远程 server）。
type MCPMarketOAuth struct {
	ClientID string   `json:"client_id,omitempty"`
	AuthURL  string   `json:"auth_url,omitempty"`
	TokenURL string   `json:"token_url,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
}

type mcpMarketCatalog struct {
	Version   int              `json:"version,omitempty"`
	Name      string           `json:"name,omitempty"`
	UpdatedAt string           `json:"updated_at,omitempty"`
	Servers   []MCPMarketEntry `json:"servers"`
}

type mcpMarketCacheFile struct {
	URL       string           `json:"url"`
	FetchedAt time.Time        `json:"fetched_at"`
	Catalog   mcpMarketCatalog `json:"catalog"`
}

// 内置精选目录。来源：modelcontextprotocol/servers 官方参考实现仓库、
// 各服务商官方远程 MCP 端点（GitHub / Notion / Linear），2026-12 整理。
// 仅为降级兜底与开箱体验；配置注册表 URL 后以注册表为准。
var builtinMCPMarket = mcpMarketCatalog{
	Version: 1,
	Name:    "内置精选",
	Servers: []MCPMarketEntry{
		{ID: "fetch", Name: "网页抓取 Fetch", Desc: "抓取公开网页并转 Markdown，适合事实核查与资料收集", Category: "搜索与网页", Tags: []string{"web", "抓取"}, Transport: "stdio", Command: "uvx", Args: []string{"mcp-server-fetch"}, Risk: "low", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/fetch", Guide: "请用 Fetch 抓取这个网页并总结要点："},
		{ID: "playwright", Name: "浏览器自动化 Playwright", Desc: "打开网页、点击、填表、提取内容，真实浏览器操作", Category: "自动化", Tags: []string{"browser", "浏览器"}, Transport: "stdio", Command: "npx", Args: []string{"-y", "@playwright/mcp@latest"}, Risk: "high", Source: "microsoft/playwright-mcp", Homepage: "https://github.com/microsoft/playwright-mcp", Guide: "请用 Playwright 打开网页帮我查一下："},
		{ID: "filesystem", Name: "本地文件 Filesystem", Desc: "在你授权的目录内读写文件（默认当前工作区）", Category: "文件与笔记", Tags: []string{"files", "文件"}, Transport: "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-filesystem", "."}, Risk: "medium", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/filesystem", Guide: "请帮我整理这个目录里的文档："},
		{ID: "memory", Name: "知识图谱记忆 Memory", Desc: "本地知识图谱长期记忆，实体与关系可检索", Category: "文件与笔记", Tags: []string{"memory", "记忆"}, Transport: "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-memory"}, Risk: "low", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/memory"},
		{ID: "sequential-thinking", Name: "分步思考 Sequential Thinking", Desc: "结构化多步推理工具，复杂问题拆解", Category: "开发工具", Tags: []string{"thinking", "推理"}, Transport: "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-sequential-thinking"}, Risk: "low", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/sequentialthinking"},
		{ID: "git", Name: "Git 仓库", Desc: "查看提交历史、diff、分支与仓库状态", Category: "开发工具", Tags: []string{"git", "代码"}, Transport: "stdio", Command: "uvx", Args: []string{"mcp-server-git", "--repository", "."}, Risk: "medium", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/git"},
		{ID: "time", Name: "时间与时区 Time", Desc: "当前时间与跨时区换算", Category: "效率协作", Tags: []string{"time", "时间"}, Transport: "stdio", Command: "uvx", Args: []string{"mcp-server-time"}, Risk: "low", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/time"},
		{ID: "brave-search", Name: "Brave 联网搜索", Desc: "Brave Search API 网页/本地搜索，需自备 API Key", Category: "搜索与网页", Tags: []string{"search", "搜索"}, Transport: "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-brave-search"}, EnvKeys: []string{"BRAVE_API_KEY"}, Risk: "low", Source: "modelcontextprotocol/servers（已归档，社区维护）", Homepage: "https://github.com/modelcontextprotocol/servers-archived/tree/main/src/brave-search"},
		{ID: "github-remote", Name: "GitHub（远程）", Desc: "GitHub 官方远程 MCP：仓库、Issue、PR、Actions", Category: "开发工具", Tags: []string{"github", "代码"}, Transport: "http", URL: "https://api.githubcopilot.com/mcp/", Risk: "medium", Source: "GitHub 官方远程端点", Homepage: "https://github.com/github/github-mcp-server", OAuth: &MCPMarketOAuth{Scopes: []string{"repo", "read:org"}}, Guide: "请用 GitHub MCP 看一下我最近的 PR 状态"},
		{ID: "notion-remote", Name: "Notion（远程）", Desc: "Notion 官方远程 MCP：搜索、读取与创建页面", Category: "效率协作", Tags: []string{"notion", "笔记"}, Transport: "http", URL: "https://mcp.notion.com/mcp", Risk: "medium", Source: "Notion 官方远程端点", Homepage: "https://developers.notion.com/docs/mcp", OAuth: &MCPMarketOAuth{}},
		{ID: "linear-remote", Name: "Linear（远程）", Desc: "Linear 官方远程 MCP：Issue、项目与周期管理", Category: "效率协作", Tags: []string{"linear", "任务"}, Transport: "http", URL: "https://mcp.linear.app/mcp", Risk: "medium", Source: "Linear 官方远程端点", Homepage: "https://linear.app/docs/mcp", OAuth: &MCPMarketOAuth{}},
		{ID: "everything", Name: "Everything（协议演示）", Desc: "官方协议演示 server，验证 MCP 连接与工具权限的沙盒", Category: "开发工具", Tags: []string{"demo", "测试"}, Transport: "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-everything"}, Risk: "low", Source: "modelcontextprotocol/servers", Homepage: "https://github.com/modelcontextprotocol/servers/tree/main/src/everything"},
	},
}

const builtinMCPMarketSourceNote = "内置精选：modelcontextprotocol/servers 官方参考实现 + GitHub/Notion/Linear 官方远程端点（2026-12 整理）"

// parseMCPMarketCatalog 解析注册表 JSON（对象或裸数组），跳过无效项并按 id 去重。
func parseMCPMarketCatalog(raw []byte) (mcpMarketCatalog, error) {
	trimmed := strings.TrimSpace(string(raw))
	var cat mcpMarketCatalog
	if strings.HasPrefix(trimmed, "[") {
		var arr []MCPMarketEntry
		if err := json.Unmarshal(raw, &arr); err != nil {
			return cat, fmt.Errorf("注册表 JSON 解析失败: %w", err)
		}
		cat.Servers = arr
	} else {
		if err := json.Unmarshal(raw, &cat); err != nil {
			return cat, fmt.Errorf("注册表 JSON 解析失败: %w", err)
		}
	}
	seen := make(map[string]bool)
	out := cat.Servers[:0]
	for _, e := range cat.Servers {
		e.ID = strings.TrimSpace(e.ID)
		e.Name = strings.TrimSpace(e.Name)
		if e.ID == "" || e.Name == "" || seen[e.ID] {
			continue
		}
		if e.Transport == "" {
			if e.URL != "" {
				e.Transport = "http"
			} else {
				e.Transport = "stdio"
			}
		}
		if e.Transport == "stdio" && strings.TrimSpace(e.Command) == "" {
			continue
		}
		if e.Transport == "http" && strings.TrimSpace(e.URL) == "" {
			continue
		}
		if e.Category == "" {
			e.Category = "其他"
		}
		switch e.Risk {
		case "low", "medium", "high":
		default:
			e.Risk = "medium"
		}
		e.Installed, e.Running, e.ServerID = false, false, ""
		seen[e.ID] = true
		out = append(out, e)
	}
	cat.Servers = out
	if len(cat.Servers) == 0 {
		return cat, fmt.Errorf("注册表目录为空或全部条目无效")
	}
	return cat, nil
}

// filterMCPMarket 按关键词与分类过滤（服务端搜索，UI 亦可本地过滤）。
func filterMCPMarket(entries []MCPMarketEntry, q, category string) []MCPMarketEntry {
	q = strings.ToLower(strings.TrimSpace(q))
	category = strings.TrimSpace(category)
	out := make([]MCPMarketEntry, 0, len(entries))
	for _, e := range entries {
		if category != "" && category != "全部" && e.Category != category {
			continue
		}
		if q != "" {
			hay := strings.ToLower(e.Name + " " + e.Desc + " " + e.Category + " " + strings.Join(e.Tags, " ") + " " + e.ID)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func mcpMarketCategories(entries []MCPMarketEntry) []string {
	seen := map[string]bool{}
	var cats []string
	for _, e := range entries {
		if !seen[e.Category] {
			seen[e.Category] = true
			cats = append(cats, e.Category)
		}
	}
	sort.Strings(cats)
	return cats
}

func (e *mcpEcoState) marketCachePath() string {
	return filepath.Join(e.ecoDir(), "mcp_market_cache.json")
}

func (e *mcpEcoState) loadMarketCacheLocked() {
	if e.marketLoaded {
		return
	}
	e.marketLoaded = true
	raw, err := os.ReadFile(e.marketCachePath())
	if err != nil {
		return
	}
	var cache mcpMarketCacheFile
	if json.Unmarshal(raw, &cache) == nil && len(cache.Catalog.Servers) > 0 {
		e.marketCache = &cache
	}
}

func (e *mcpEcoState) saveMarketCache(cache mcpMarketCacheFile) {
	e.marketMu.Lock()
	e.marketCache = &cache
	e.marketLoaded = true
	e.marketMu.Unlock()
	if err := os.MkdirAll(e.ecoDir(), 0o755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(cache, "", "  "); err == nil {
		_ = os.WriteFile(e.marketCachePath(), raw, 0o644)
	}
}

func (e *mcpEcoState) fetchMarketRegistry(ctx context.Context, registryURL string) (mcpMarketCatalog, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, registryURL, nil)
	if err != nil {
		return mcpMarketCatalog{}, err
	}
	req.Header.Set("Accept", "application/json")
	do := e.httpDo
	if do == nil {
		do = http.DefaultClient.Do
	}
	resp, err := do(req)
	if err != nil {
		return mcpMarketCatalog{}, fmt.Errorf("拉取注册表失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return mcpMarketCatalog{}, fmt.Errorf("注册表返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return mcpMarketCatalog{}, err
	}
	return parseMCPMarketCatalog(raw)
}

type mcpMarketResult struct {
	Catalog   mcpMarketCatalog
	Source    string // registry | cache | builtin
	Warning   string
	FetchedAt time.Time
}

// marketCatalog 三级降级取目录。forceRefresh 跳过 TTL 强制拉取。
func (e *mcpEcoState) marketCatalog(ctx context.Context, forceRefresh bool) mcpMarketResult {
	e.mu.Lock()
	e.loadLocked()
	registryURL := e.registryURL
	e.mu.Unlock()

	if registryURL == "" {
		return mcpMarketResult{Catalog: builtinMCPMarket, Source: "builtin"}
	}

	e.marketMu.Lock()
	e.loadMarketCacheLocked()
	cache := e.marketCache
	e.marketMu.Unlock()

	if !forceRefresh && cache != nil && cache.URL == registryURL &&
		e.now().Sub(cache.FetchedAt) < mcpMarketCacheTTL {
		return mcpMarketResult{Catalog: cache.Catalog, Source: "cache", FetchedAt: cache.FetchedAt}
	}

	cat, err := e.fetchMarketRegistry(ctx, registryURL)
	if err == nil {
		now := e.now()
		e.saveMarketCache(mcpMarketCacheFile{URL: registryURL, FetchedAt: now, Catalog: cat})
		return mcpMarketResult{Catalog: cat, Source: "registry", FetchedAt: now}
	}
	if cache != nil && cache.URL == registryURL {
		return mcpMarketResult{
			Catalog: cache.Catalog, Source: "cache", FetchedAt: cache.FetchedAt,
			Warning: "注册表拉取失败，已使用本地缓存：" + err.Error(),
		}
	}
	return mcpMarketResult{
		Catalog: builtinMCPMarket, Source: "builtin",
		Warning: "注册表拉取失败且无本地缓存，已降级内置精选：" + err.Error(),
	}
}

func (s *Server) handleMCPMarketList(w http.ResponseWriter, r *http.Request) {
	e := s.eco()
	res := e.marketCatalog(r.Context(), r.URL.Query().Get("refresh") == "1")

	// 标注安装/运行状态（按 market_id 关联既有 spec）。
	s.mcpMu.Lock()
	s.loadMCPLocked()
	byMarket := make(map[string]MCPServerStatus)
	servers, _ := s.listMCPStatusLocked()
	for _, sv := range servers {
		if sv.MarketID != "" {
			byMarket[sv.MarketID] = sv
		}
	}
	s.mcpMu.Unlock()

	entries := make([]MCPMarketEntry, len(res.Catalog.Servers))
	copy(entries, res.Catalog.Servers)
	for i := range entries {
		if sv, ok := byMarket[entries[i].ID]; ok {
			entries[i].Installed = true
			entries[i].Running = sv.Status == "running"
			entries[i].ServerID = sv.ID
		}
	}
	categories := mcpMarketCategories(entries)
	filtered := filterMCPMarket(entries, r.URL.Query().Get("q"), r.URL.Query().Get("category"))

	e.mu.Lock()
	e.loadLocked()
	registryURL := e.registryURL
	e.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"entries":      filtered,
		"categories":   categories,
		"source":       res.Source,
		"source_note":  builtinMCPMarketSourceNote,
		"catalog_name": res.Catalog.Name,
		"registry_url": registryURL,
		"warning":      res.Warning,
		"fetched_at":   res.FetchedAt,
		"total":        len(entries),
	})
}

func (s *Server) handleMCPMarketRegistry(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	u := strings.TrimSpace(req.URL)
	if u != "" {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "注册表 URL 必须是 http(s) 地址（留空恢复内置精选）"})
			return
		}
	}
	e := s.eco()
	e.mu.Lock()
	e.loadLocked()
	e.registryURL = u
	e.saveLocked()
	e.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "registry_url": u})
}

func (s *Server) handleMCPMarketInstall(w http.ResponseWriter, r *http.Request) {
	entryID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Env       map[string]string `json:"env,omitempty"`
		AutoStart *bool             `json:"auto_start,omitempty"`
		Dir       string            `json:"dir,omitempty"` // Filesystem 类授权目录（可选）
	}
	_ = readJSONBody(r, &req)

	e := s.eco()
	res := e.marketCatalog(r.Context(), false)
	var entry *MCPMarketEntry
	for i := range res.Catalog.Servers {
		if res.Catalog.Servers[i].ID == entryID {
			entry = &res.Catalog.Servers[i]
			break
		}
	}
	if entry == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "市场目录中未找到: " + entryID})
		return
	}

	// 已安装则幂等返回（不重复创建 spec），仅按需启动。
	s.mcpMu.Lock()
	s.loadMCPLocked()
	for _, sp := range s.mcpSpecs {
		if sp.MarketID == entryID {
			s.mcpMu.Unlock()
			startNow := req.AutoStart == nil || *req.AutoStart
			if startNow && s.currentMCPClient(sp.ID) == nil {
				st, err := s.startMCPServer(r.Context(), sp.ID)
				writeJSON(w, http.StatusOK, map[string]any{"ok": err == nil, "installed": true, "already": true, "server": st, "error": errString(err)})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installed": true, "already": true, "server_id": sp.ID})
			return
		}
	}
	s.mcpMu.Unlock()

	sp := MCPServerSpec{
		ID:        "market_" + entry.ID,
		Name:      entry.Name,
		MarketID:  entry.ID,
		Transport: entry.Transport,
		Command:   entry.Command,
		Args:      append([]string(nil), entry.Args...),
		Env:       req.Env,
		URL:       entry.URL,
		AutoStart: true,
	}
	// filesystem/git 等以 "." 占位授权目录：显式选择 > 当前工作区 >
	// ~/Documents > 家目录（与预设一致）；都不可用时保留 "."，
	// 启动自检报「请先选择目录」而非 transport closed。
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir = defaultAuthorizedDir(s.currentWorkDir())
	}
	for i, a := range sp.Args {
		if a == "." && dir != "" {
			sp.Args[i] = dir
		}
	}
	if entry.OAuth != nil {
		sp.OAuthClientID = entry.OAuth.ClientID
		sp.OAuthAuthURL = entry.OAuth.AuthURL
		sp.OAuthTokenURL = entry.OAuth.TokenURL
		sp.OAuthScopes = append([]string(nil), entry.OAuth.Scopes...)
	}

	s.mcpMu.Lock()
	s.loadMCPLocked()
	s.mcpSpecs[sp.ID] = sp
	s.saveMCPLocked()
	s.mcpMu.Unlock()

	startNow := req.AutoStart == nil || *req.AutoStart
	if !startNow {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "installed": true, "self_check": mcpSelfCheck{Checked: false},
			"server": MCPServerStatus{MCPServerSpec: sp, Status: "stopped"},
		})
		return
	}
	// 安装后立即试启动自检，结果随响应返回（self_check）。
	st, err := s.startMCPServer(r.Context(), sp.ID)
	check := selfCheckFromStart(st, err)
	if err != nil {
		// 远程 OAuth 服务首次启动大概率因未授权失败：安装仍成功，引导去授权。
		hint := ""
		if entry.Transport == "http" {
			hint = "若该服务需要 OAuth 授权，请在下方健康面板点「连接授权」后再启动"
		}
		if hint == "" {
			hint = check.ErrorHint
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "installed": true, "error": err.Error(), "hint": hint,
			"error_code": check.ErrorCode, "self_check": check, "server": st,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installed": true, "self_check": check, "server": st})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
