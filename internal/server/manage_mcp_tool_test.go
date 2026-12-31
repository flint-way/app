package server

import (
	"context"
	"strings"
	"testing"

	coremcp "github.com/flint-way/core/mcp"
)

// TestManageMCPToolAddRemoteConnects 用户给远程地址时 agent
// 直接添加并连接；token 不回显；list/disconnect/remove 全链路。
func TestManageMCPToolAddRemoteConnects(t *testing.T) {
	srv := newEcoTestServer(t)
	srv.mcpConnectFn = func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error) {
		return &fakeMCPClient{tools: []coremcp.ToolSpec{
			{Name: "remote_read", Description: "read", InputSchema: map[string]any{"type": "object"}},
		}}, nil
	}
	tool := &manageMCPTool{srv: srv}

	out, err := tool.Execute(context.Background(),
		`{"action":"add","name":"远程搜索","url":"https://mcp.example.com/mcp","token":"secret-token-123"}`)
	if err != nil {
		t.Fatalf("add remote: %v", err)
	}
	if !strings.Contains(out, "已添加并连接") || !strings.Contains(out, "remote_read") {
		t.Fatalf("add output missing connected/tools: %s", out)
	}
	if strings.Contains(out, "secret-token-123") {
		t.Fatalf("token leaked in tool output: %s", out)
	}
	// 工具已注册进 agent。
	if !agentToolNames(srv)["remote_read"] {
		t.Fatal("remote MCP tool not registered in agent")
	}
	// manage_mcp 本身已注册（New 路径）。
	if !agentToolNames(srv)["manage_mcp"] {
		t.Fatal("manage_mcp not registered in agent")
	}

	out, err = tool.Execute(context.Background(), `{"action":"list"}`)
	if err != nil || !strings.Contains(out, "远程搜索") || !strings.Contains(out, `"running"`) {
		t.Fatalf("list: %v %s", err, out)
	}
	if strings.Contains(out, "secret-token-123") {
		t.Fatalf("token leaked in list: %s", out)
	}

	out, err = tool.Execute(context.Background(), `{"action":"disconnect","name":"远程搜索"}`)
	if err != nil || !strings.Contains(out, "已断开") {
		t.Fatalf("disconnect: %v %s", err, out)
	}
	out, err = tool.Execute(context.Background(), `{"action":"connect","name":"远程搜索"}`)
	if err != nil || !strings.Contains(out, "已连接") {
		t.Fatalf("connect: %v %s", err, out)
	}
	out, err = tool.Execute(context.Background(), `{"action":"remove","name":"远程搜索"}`)
	if err != nil || !strings.Contains(out, "已删除") {
		t.Fatalf("remove: %v %s", err, out)
	}
	if _, err := tool.Execute(context.Background(), `{"action":"connect","name":"远程搜索"}`); err == nil {
		t.Fatal("connect removed server should error")
	}
}

// TestManageMCPToolStdioGateNotBypassed 第三方 stdio 添加后
// 被 E2 四防线拦下：配置保存、连接不成功、agent 不得自授权；
// 用户走完授权后 connect 成功。
func TestManageMCPToolStdioGateNotBypassed(t *testing.T) {
	srv := newEcoTestServer(t)
	srv.mcpConnectFn = func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error) {
		return &fakeMCPClient{}, nil
	}
	tool := &manageMCPTool{srv: srv}

	out, err := tool.Execute(context.Background(),
		`{"action":"add","name":"第三方本地","command":"npx","args":["-y","x-mcp"],"env":{"API_KEY":"env-secret"}}`)
	if err != nil {
		t.Fatalf("add stdio should save config, not hard-error: %v", err)
	}
	if !strings.Contains(out, "已保存但还没连上") || !strings.Contains(out, "开发者模式") {
		t.Fatalf("stdio gate guidance missing: %s", out)
	}
	if strings.Contains(out, "env-secret") {
		t.Fatalf("env value leaked: %s", out)
	}
	// 未授权不得 running。
	sp, err := srv.resolveMCPServer("第三方本地")
	if err != nil {
		t.Fatalf("resolve saved stdio: %v", err)
	}
	srv.mcpMu.Lock()
	servers, _ := srv.listMCPStatusLocked()
	srv.mcpMu.Unlock()
	for _, st := range servers {
		if st.ID == sp.ID && st.Status == "running" {
			t.Fatal("unauthorized stdio must not be running")
		}
	}

	// 用户本人走完四防线后，agent connect 成功。
	authorizeStdioForTest(t, srv, sp)
	out, err = tool.Execute(context.Background(), `{"action":"connect","name":"第三方本地"}`)
	if err != nil || !strings.Contains(out, "已连接") {
		t.Fatalf("connect after authorize: %v %s", err, out)
	}
}

// TestManageMCPToolValidation 参数校验与同名更新不堆重复。
func TestManageMCPToolValidation(t *testing.T) {
	srv := newEcoTestServer(t)
	srv.mcpConnectFn = func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error) {
		return &fakeMCPClient{}, nil
	}
	tool := &manageMCPTool{srv: srv}

	if _, err := tool.Execute(context.Background(), `{"action":"add"}`); err == nil {
		t.Fatal("add without url/command should error")
	}
	if _, err := tool.Execute(context.Background(), `{"action":"bogus"}`); err == nil {
		t.Fatal("unknown action should error")
	}
	// 无名称远程地址自动推导 + connect=false 只保存。
	out, err := tool.Execute(context.Background(),
		`{"action":"add","url":"https://api.example.org/mcp","connect":false}`)
	if err != nil || !strings.Contains(out, "api.example.org MCP") || !strings.Contains(out, "未连接") {
		t.Fatalf("derive name/save only: %v %s", err, out)
	}
	// 同名再 add 更新同一条，不新增。
	if _, err := tool.Execute(context.Background(),
		`{"action":"add","url":"https://api.example.org/mcp2","connect":false}`); err != nil {
		t.Fatal(err)
	}
	srv.mcpMu.Lock()
	n := len(srv.mcpSpecs)
	srv.mcpMu.Unlock()
	if n != 1 {
		t.Fatalf("same-name add should update in place, specs=%d", n)
	}
}
