package server

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/flint-way/app/internal/tools"
	agent2 "github.com/flint-way/core/agent"
)

// Shutdown：后台任务整树回收、MCP 关闭、幂等、挂死组件不拖住退出。
func TestServerShutdownReapsBackgroundAndMCP(t *testing.T) {
	srv := New(agent2.NewAgent(), "desktop")
	bg := tools.NewBackgroundTasks()
	srv.SetBackgroundTasks(bg)

	longCmd := "sleep 30"
	if runtime.GOOS == "windows" {
		longCmd = "ping -n 31 127.0.0.1 > nul"
	}
	info, _, err := bg.Start(context.Background(), agent2.TaskSpec{Command: longCmd, IsDaemon: true})
	if err != nil {
		t.Fatalf("start bg: %v", err)
	}
	// 铃铛/工作台应能看到 app 侧后台任务。
	found := false
	for _, task := range srv.backgroundTaskList() {
		if task.ID == info.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("background task not visible via server helper")
	}

	hang := make(chan struct{})
	cli := &lifecycleFakeClient{closeHang: hang}
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs["svc"] = MCPServerSpec{ID: "svc", Name: "Svc", Transport: "stdio", Command: "fake"}
	srv.mcpClients["svc"] = &mcpRuntimeEntry{client: cli, status: "running"}
	srv.mcpMu.Unlock()

	old := mcpClientCloseTimeout
	mcpClientCloseTimeout = 100 * time.Millisecond
	defer func() { mcpClientCloseTimeout = old }()

	start := time.Now()
	srv.Shutdown(3 * time.Second)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("shutdown exceeded budget: %v", elapsed)
	}
	close(hang)

	got, _, err := bg.Status(info.ID, 1024)
	if err != nil || got.State != agent2.TaskKilled {
		t.Fatalf("bg task state=%s err=%v, want killed", got.State, err)
	}
	if _, _, err := bg.Start(context.Background(), agent2.TaskSpec{Command: "echo hi"}); err == nil {
		t.Fatal("bg start after shutdown should fail")
	}
	if _, err := srv.startMCPServer(context.Background(), "svc"); err == nil {
		t.Fatal("mcp start after shutdown should fail")
	}
	// 幂等：重复 Close 立即返回。
	srv.Close()
	srv.Shutdown(time.Second)
}
