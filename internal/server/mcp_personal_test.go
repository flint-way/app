package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
)

func newMCPPersonalTestServer(t *testing.T) *Server {
	t.Helper()
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	ag.SystemPrompt = "Base system prompt"
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(&localtools.Time{})
	srv := New(ag, "desktop")
	tmp := t.TempDir()
	srv.appStatePath = filepath.Join(tmp, "app_state.json")
	srv.schedPath = filepath.Join(tmp, "schedules.json")
	srv.mcpConfigPath = filepath.Join(tmp, "mcp_servers.json")
	srv.personalDir = tmp
	t.Cleanup(srv.Close)
	return srv
}

func TestMCPManagerConfigAndPresets(t *testing.T) {
	srv := newMCPPersonalTestServer(t)
	h := srv.Handler()

	// 1. 探测本机运行时
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/runtimes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/runtimes = %d", rec.Code)
	}

	// 2. 安装预设（不立即启动外部进程，测试配置持久化）
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/presets/web-search/install", bytes.NewBufferString(`{"auto_start":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("install preset = %d: %s", rec.Code, rec.Body.String())
	}

	// 3. 添加自定义 HTTP MCP 并重启加载验证持久化
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp/servers", bytes.NewBufferString(`{"name":"Custom HTTP","transport":"http","url":"http://127.0.0.1:9999/mcp"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert server = %d: %s", rec.Code, rec.Body.String())
	}
	var upsertResp struct {
		Server MCPServerStatus `json:"server"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &upsertResp)
	if upsertResp.Server.ID == "" {
		t.Fatalf("expected generated server ID")
	}

	srv.mcpMu.Lock()
	srv.mcpLoaded = false
	srv.mcpSpecs = nil
	srv.mcpMu.Unlock()

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil))
	var listResp struct {
		Servers []MCPServerStatus `json:"servers"`
		Presets []MCPPresetSpec   `json:"presets"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Servers) != 2 || len(listResp.Presets) != len(builtinMCPPresets) {
		t.Fatalf("unexpected servers/presets count: %d / %d", len(listResp.Servers), len(listResp.Presets))
	}

	// 4. 删除自定义服务
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/mcp/servers/"+upsertResp.Server.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete server = %d", rec.Code)
	}
}

func TestPersonalHubProfileMemoriesTodosAndTools(t *testing.T) {
	srv := newMCPPersonalTestServer(t)
	h := srv.Handler()

	// 1. 更新个人画像 -> 验证注入 SystemPrompt
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/personal/profile", bytes.NewBufferString(`{"nickname":"阿哲","reply_style":"直接分点"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT profile = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(srv.agent.SystemPrompt, "阿哲") {
		t.Fatalf("expected nickname in SystemPrompt, got: %s", srv.agent.SystemPrompt)
	}

	// 2. 通过内置工具写入长期记忆
	memTool := &personalMemoryTool{srv: srv}
	out, err := memTool.Execute(context.Background(), `{"action":"add","category":"偏好","content":"周报分三段写"}`)
	if err != nil || !strings.Contains(out, "已记住") {
		t.Fatalf("personalMemoryTool failed: %v %s", err, out)
	}
	// 记忆不再进 SystemPrompt（稳定前缀），改走尾注相关性召回（perception.go）。
	if strings.Contains(srv.agent.SystemPrompt, "周报分三段写") {
		t.Fatalf("memory must not pollute stable prefix SystemPrompt, got: %s", srv.agent.SystemPrompt)
	}
	if note := srv.buildTailNote("帮我写周报"); !strings.Contains(note, "周报分三段写") {
		t.Fatalf("expected memory recalled into tail note, got: %s", note)
	}

	// 3. 通过内置工具创建绑定 Cron 的待办 -> 验证 scheduler 自动注册任务
	todoTool := &personalTodoTool{srv: srv}
	out, err = todoTool.Execute(context.Background(), `{"action":"create","title":"交报销单","priority":"high","recurrence":"0 9 * * *"}`)
	if err != nil || !strings.Contains(out, "已创建待办") {
		t.Fatalf("personalTodoTool create failed: %v %s", err, out)
	}
	if jobs := srv.sched.List(); len(jobs) != 1 {
		t.Fatalf("expected 1 linked cron job, got %d", len(jobs))
	}

	// 4. 完成待办 -> 验证 Cron 自动解除
	srv.personalMu.Lock()
	todoID := srv.todos[0].ID
	srv.personalMu.Unlock()

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/personal/todos/"+todoID+"/toggle", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle todo = %d: %s", rec.Code, rec.Body.String())
	}
	if jobs := srv.sched.List(); len(jobs) != 0 {
		t.Fatalf("expected linked cron job removed on done, got %d", len(jobs))
	}

	// 5. 每日简报接口
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/personal/briefing", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET briefing = %d", rec.Code)
	}
	var brief map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &brief)
	if brief["nickname"] != "阿哲" || int(brief["done_todos"].(float64)) != 1 {
		t.Fatalf("unexpected briefing: %+v", brief)
	}
}
