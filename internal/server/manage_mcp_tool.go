package server

// MCP 自接入工具 manage_mcp：用户把 MCP 地址/命令给助理时，
// 助理直接添加并连接（远程 Streamable HTTP 或本地 stdio），
// 走与设置页相同的后端逻辑与 E2 安全门禁（startMCPServer 内
// checkMCPStartSecurity），而不是让用户自己去设置里填表单。
//
// 安全边界（四防线不因 agent 接入而打折）：
//   - 本工具只做「添加配置 + 尝试连接」，绝不代替用户开启
//     开发者模式、逐连接器授权或首次启动确认；第三方 stdio
//     被门禁拦下时，如实转达人话原因并指路设置→扩展/MCP
//     的安全区由用户本人完成授权。
//   - 远程 HTTP 必须是 https（门禁判定），token 经
//     saveMCPLocked 进钥匙串，工具结果永不回显 token/env 值。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	coremcp "github.com/flint-way/core/mcp"
	"github.com/flint-way/core/tool"
)

type manageMCPTool struct {
	srv *Server
}

func (t *manageMCPTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *manageMCPTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "manage_mcp",
		Description: "管理 Flintway 的 MCP 服务器：添加并连接、断开、删除、查看已接入的 MCP（等同于用户在设置→扩展/MCP 里操作，不需要用户手动填表单）。" +
			"用户给出 MCP 地址（https://… 的远程 Streamable HTTP）或本地命令（如 npx/uvx 启动的 stdio 服务）让你接入/连接时，必须调用本工具 action=add 真正添加并连接，" +
			"绝不能回复「我无法自己接入 MCP」再教用户自己去设置里填。" +
			"add：填 name（没给就从地址/命令推一个）+ url（远程）或 command+args（本地 stdio），有 token/headers 凭据填 token、env 填环境变量；默认添加后立即连接（connect=false 只保存不连接）。" +
			"list 查看已接入服务与运行状态/工具数；connect/disconnect/remove 按 id 或准确名称连接、断开、删除。" +
			"注意安全门禁：第三方本地 stdio 需用户本人在设置→扩展/MCP 安全区开启开发者模式并逐个授权+首次确认，本工具不能代替用户授权——被拦下时如实转达原因并指路，不要反复重试。" +
			"远程服务若需 OAuth 浏览器授权，连接失败时指路设置→扩展/MCP 健康面板点「连接授权」。" +
			"连接成功后该 MCP 的工具即注册可用（当前这轮若工具列表未刷新，下一条消息起可用）。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"add", "list", "connect", "disconnect", "remove"},
					"description": "操作类型",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "服务名称（add 时用户给了就用用户的，没给可省略自动推导；connect/disconnect/remove 也可用准确名称指代）",
				},
				"id": map[string]any{
					"type":        "string",
					"description": "服务 id（connect/disconnect/remove 时可用；不确定先 list）",
				},
				"transport": map[string]any{
					"type":        "string",
					"enum":        []string{"http", "stdio"},
					"description": "传输方式（add 时可省略：给了 url 自动 http，给了 command 自动 stdio）",
				},
				"url": map[string]any{
					"type":        "string",
					"description": "远程 MCP 端点 URL（https://…，用户给的地址原样填，不要编造或改写）",
				},
				"token": map[string]any{
					"type":        "string",
					"description": "可选：远程服务的 Bearer token（用户明确给出才填；会进系统钥匙串，不回显）",
				},
				"command": map[string]any{
					"type":        "string",
					"description": "本地 stdio 启动命令（如 npx、uvx、node，用户给的原样填）",
				},
				"args": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "本地 stdio 启动参数（如 [\"-y\", \"@scope/pkg\"]）",
				},
				"env": map[string]any{
					"type":                 "object",
					"additionalProperties": map[string]any{"type": "string"},
					"description":          "可选：stdio 环境变量（用户明确给出才填；敏感值加密落盘，不回显）",
				},
				"connect": map[string]any{
					"type":        "boolean",
					"description": "add 后是否立即连接（默认 true；用户只说先保存/先别连时传 false）",
				},
				"auto_start": map[string]any{
					"type":        "boolean",
					"description": "是否随 app 启动自动连接（默认 true）",
				},
			},
			"required": []string{"action"},
		},
	}
}

type manageMCPArgs struct {
	Action    string            `json:"action"`
	Name      string            `json:"name"`
	ID        string            `json:"id"`
	Transport string            `json:"transport"`
	URL       string            `json:"url"`
	Token     string            `json:"token"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Connect   *bool             `json:"connect"`
	AutoStart *bool             `json:"auto_start"`
}

func (t *manageMCPTool) Execute(ctx context.Context, argument string) (string, error) {
	var args manageMCPArgs
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	s := t.srv
	switch args.Action {
	case "add":
		return s.mcpToolAdd(ctx, args)
	case "list":
		return s.mcpToolList()
	case "connect":
		return s.mcpToolConnect(ctx, args)
	case "disconnect":
		return s.mcpToolDisconnect(args)
	case "remove":
		return s.mcpToolRemove(args)
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}

// upsertMCPServer 保存/更新 MCP 服务配置（HTTP handler 与
// manage_mcp 共用）：编辑既有服务保留生态层字段与未回传的
// 凭据，配置变更取消按旧配置在途的启动。
func (s *Server) upsertMCPServer(sp MCPServerSpec) (MCPServerStatus, error) {
	sp.Name = strings.TrimSpace(sp.Name)
	if sp.Name == "" {
		return MCPServerStatus{}, errors.New("服务名称不能为空")
	}
	if sp.Transport == "" {
		sp.Transport = "stdio"
	}
	if sp.Transport == "stdio" && strings.TrimSpace(sp.Command) == "" {
		return MCPServerStatus{}, errors.New("stdio 命令不能为空")
	}
	if sp.Transport == "http" && strings.TrimSpace(sp.URL) == "" {
		return MCPServerStatus{}, errors.New("HTTP 端点 URL 不能为空")
	}
	if strings.TrimSpace(sp.ID) == "" {
		sp.ID = newMCPServerID()
	}

	s.mcpMu.Lock()
	s.loadMCPLocked()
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
		if sp.Token == "" {
			sp.Token = prev.Token
		}
		sp.Env = mergeMCPEnv(prev.Env, sp.Env)
	}
	if _, exists := s.mcpSpecs[sp.ID]; exists {
		s.bumpMCPGenLocked(sp.ID)
	}
	s.mcpSpecs[sp.ID] = sp
	saveErr := s.saveMCPLocked()
	st := s.mcpStatusSnapshotLocked(sp.ID, sp)
	s.mcpMu.Unlock()
	if saveErr != nil {
		return MCPServerStatus{}, fmt.Errorf("保存 MCP 服务配置失败：%w", saveErr)
	}
	return st, nil
}

// deleteMCPServer 删除 MCP 服务（HTTP handler 与 manage_mcp
// 共用）：停在途启动、关 client、清权限/OAuth/安全授权。
func (s *Server) deleteMCPServer(id string) error {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	if _, ok := s.mcpSpecs[id]; !ok {
		s.mcpMu.Unlock()
		return fmt.Errorf("未找到 MCP 服务: %s", id)
	}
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
		return fmt.Errorf("保存 MCP 服务配置失败：%w", saveErr)
	}
	s.eco().onDelete(id)
	s.deleteMCPSecret("static:" + id)
	s.mcpSecurityActionRevoke(id)
	return nil
}

// resolveMCPServer 按 id 或准确名称找服务；多义/找不到报错说明。
func (s *Server) resolveMCPServer(idOrName string) (MCPServerSpec, error) {
	key := strings.TrimSpace(idOrName)
	if key == "" {
		return MCPServerSpec{}, errors.New("要操作哪个 MCP 服务？给 id 或准确名称，不确定先 list")
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.loadMCPLocked()
	if sp, ok := s.mcpSpecs[key]; ok {
		return sp, nil
	}
	var matches []MCPServerSpec
	for _, sp := range s.mcpSpecs {
		if strings.EqualFold(strings.TrimSpace(sp.Name), key) {
			matches = append(matches, sp)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return MCPServerSpec{}, fmt.Errorf("找不到 MCP 服务「%s」，先 list 看有哪些", key)
	default:
		return MCPServerSpec{}, fmt.Errorf("有 %d 个 MCP 服务都叫「%s」，请用 id 指代（list 可查）", len(matches), key)
	}
}

func (s *Server) mcpToolList() (string, error) {
	s.mcpMu.Lock()
	s.loadMCPLocked()
	servers, _ := s.listMCPStatusLocked()
	s.mcpMu.Unlock()
	// MCPServerStatus 出站经 MarshalJSON 脱敏（无 token/env 值）。
	b, _ := json.Marshal(map[string]any{"servers": servers})
	return string(b), nil
}

// deriveMCPName 用户没给名称时从 URL 主机/命令推一个可读名。
func deriveMCPName(args manageMCPArgs) string {
	if name := strings.TrimSpace(args.Name); name != "" {
		return name
	}
	if u := strings.TrimSpace(args.URL); u != "" {
		host := u
		if i := strings.Index(host, "://"); i >= 0 {
			host = host[i+3:]
		}
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
		if host != "" {
			return host + " MCP"
		}
	}
	// stdio：取最后一个像包名的参数（如 @scope/pkg、mcp-server-x）。
	for i := len(args.Args) - 1; i >= 0; i-- {
		a := strings.TrimSpace(args.Args[i])
		if a != "" && !strings.HasPrefix(a, "-") {
			return a
		}
	}
	if cmd := strings.TrimSpace(args.Command); cmd != "" {
		return cmd + " MCP"
	}
	return "MCP 服务"
}

func (s *Server) mcpToolAdd(ctx context.Context, args manageMCPArgs) (string, error) {
	transport := strings.ToLower(strings.TrimSpace(args.Transport))
	url := strings.TrimSpace(args.URL)
	command := strings.TrimSpace(args.Command)
	if transport == "" {
		switch {
		case url != "":
			transport = "http"
		case command != "":
			transport = "stdio"
		default:
			return "", errors.New("要接入的 MCP 是什么？给远程地址 url（https://…）或本地启动命令 command（如 npx/uvx + args）")
		}
	}
	if transport != "http" && transport != "stdio" {
		return "", fmt.Errorf("不支持的 transport: %s（只能 http 或 stdio）", transport)
	}
	if transport == "http" && url == "" {
		return "", errors.New("远程 MCP 需要 url（用户给的 https 地址）")
	}
	if transport == "stdio" && command == "" {
		return "", errors.New("本地 MCP 需要 command（启动命令）")
	}

	sp := MCPServerSpec{
		Name:      deriveMCPName(args),
		Transport: transport,
		URL:       url,
		Token:     strings.TrimSpace(args.Token),
		Command:   command,
		Args:      args.Args,
		Env:       args.Env,
		AutoStart: args.AutoStart == nil || *args.AutoStart,
	}
	// 同名已存在则更新那一条（保留 id/凭据合并），不堆重复配置。
	if existing, err := s.resolveMCPServer(sp.Name); err == nil {
		sp.ID = existing.ID
		if sp.PresetID == "" {
			sp.PresetID = existing.PresetID
		}
	}
	st, err := s.upsertMCPServer(sp)
	if err != nil {
		return "", err
	}
	s.emitMCPStatus(st.ID, st.Name, st.Status, "", st.ToolsCount)

	if args.Connect != nil && !*args.Connect {
		b, _ := json.Marshal(st)
		return fmt.Sprintf("已保存 MCP 服务（未连接）：%s。用户说连接时用 manage_mcp action=connect。", string(b)), nil
	}
	return s.mcpToolStart(ctx, st.ID, "已添加并连接")
}

func (s *Server) mcpToolConnect(ctx context.Context, args manageMCPArgs) (string, error) {
	key := strings.TrimSpace(args.ID)
	if key == "" {
		key = strings.TrimSpace(args.Name)
	}
	sp, err := s.resolveMCPServer(key)
	if err != nil {
		return "", err
	}
	return s.mcpToolStart(ctx, sp.ID, "已连接")
}

// mcpToolStart 走 startMCPServer（含 E2 门禁）并把结果翻译成
// 给模型的人话：成功报工具清单；被门禁拦/连接失败不抛错吞掉
// 配置已保存的事实，而是明确下一步由谁做什么。
func (s *Server) mcpToolStart(ctx context.Context, id, verb string) (string, error) {
	st, err := s.startMCPServer(ctx, id)
	if err != nil {
		b, _ := json.Marshal(st)
		return fmt.Sprintf("MCP 服务已保存但还没连上：%s\n原因：%s\n"+
			"如实告诉用户原因与下一步：第三方本地 stdio 需用户本人在设置→扩展/MCP 安全区开启开发者模式、逐个授权并确认首次启动（你不能代替授权，不要反复重试）；"+
			"远程服务需 OAuth 时指路设置→扩展/MCP 健康面板点「连接授权」；地址/网络问题请用户核对后你再 connect。",
			string(b), err.Error()), nil
	}
	b, _ := json.Marshal(st)
	return fmt.Sprintf("%s MCP 服务：%s。它的工具已注册可用（本轮工具列表若未刷新，下一条消息起可用），直接告诉用户接好了、有哪些工具，不要再教用户去设置里填。",
		verb, string(b)), nil
}

func (s *Server) mcpToolDisconnect(args manageMCPArgs) (string, error) {
	key := strings.TrimSpace(args.ID)
	if key == "" {
		key = strings.TrimSpace(args.Name)
	}
	sp, err := s.resolveMCPServer(key)
	if err != nil {
		return "", err
	}
	if err := s.stopMCPServer(sp.ID); err != nil {
		return "", err
	}
	return fmt.Sprintf("已断开 MCP 服务「%s」（配置保留，connect 可重连）。", sp.Name), nil
}

func (s *Server) mcpToolRemove(args manageMCPArgs) (string, error) {
	key := strings.TrimSpace(args.ID)
	if key == "" {
		key = strings.TrimSpace(args.Name)
	}
	sp, err := s.resolveMCPServer(key)
	if err != nil {
		return "", err
	}
	if err := s.deleteMCPServer(sp.ID); err != nil {
		return "", err
	}
	s.emitMCPStatus(sp.ID, sp.Name, "stopped", "", 0)
	return fmt.Sprintf("已删除 MCP 服务「%s」及其授权/凭据。", sp.Name), nil
}
