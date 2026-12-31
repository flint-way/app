package server

// MCP 启停并发回归：用阻塞式 fake 连接编排竞态，验证
// 并发 start 不泄漏、stop/delete 后迟到完成不复活、
// closeAll 后拒绝新启动、挂死 client Close 有界。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
	coremcp "github.com/flint-way/core/mcp"
)

type lifecycleFakeClient struct {
	closed    atomic.Int32
	closeHang chan struct{} // 非 nil 时 Close 阻塞至其关闭
}

func (f *lifecycleFakeClient) ServerInfo() coremcp.ServerInfo {
	return coremcp.ServerInfo{Name: "fake"}
}
func (f *lifecycleFakeClient) Tools() []coremcp.ToolSpec { return nil }
func (f *lifecycleFakeClient) RefreshTools(context.Context) ([]coremcp.ToolSpec, error) {
	return nil, nil
}
func (f *lifecycleFakeClient) Call(context.Context, string, map[string]any) (string, error) {
	return "", nil
}
func (f *lifecycleFakeClient) Close() error {
	f.closed.Add(1)
	if f.closeHang != nil {
		<-f.closeHang
	}
	return nil
}

func newLifecycleTestServer(t *testing.T) *Server {
	t.Helper()
	srv := New(agent2.NewAgent(), "desktop")
	srv.mcpConfigPath = filepath.Join(t.TempDir(), "mcp_servers.json")
	t.Cleanup(srv.Close)
	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	srv.mcpSpecs["svc"] = MCPServerSpec{
		ID: "svc", Name: "Svc", Transport: "stdio", Command: "fake",
	}
	srv.mcpMu.Unlock()
	// 第三方 stdio 四防线：测试连接器先走完授权+首次确认。
	authorizeStdioForTest(t, srv, srv.mcpSpecs["svc"])
	return srv
}

// blockingConnect 返回连接缝：每次连接阻塞在 release 上（或 ctx 取消
// 时仍返回 client，模拟 core 未及时响应取消、迟到完成的最坏情况）。
func blockingConnect(release <-chan struct{}, clients *[]*lifecycleFakeClient, mu *sync.Mutex, entered chan<- struct{}) func(context.Context, MCPServerSpec) (coremcp.Client, error) {
	return func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error) {
		cli := &lifecycleFakeClient{}
		mu.Lock()
		*clients = append(*clients, cli)
		mu.Unlock()
		entered <- struct{}{}
		<-release // 故意不看 ctx：迟到完成必须靠代际校验兜底
		return cli, nil
	}
}

func TestMCPConcurrentStartNoLeak(t *testing.T) {
	srv := newLifecycleTestServer(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	var mu sync.Mutex
	var clients []*lifecycleFakeClient
	srv.mcpConnectFn = blockingConnect(release, &clients, &mu, entered)

	results := make(chan error, 2)
	go func() { _, err := srv.startMCPServer(context.Background(), "svc"); results <- err }()
	<-entered
	go func() { _, err := srv.startMCPServer(context.Background(), "svc"); results <- err }()
	<-entered
	close(release)

	var superseded, succeeded int
	for i := 0; i < 2; i++ {
		err := <-results
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, errMCPStartSuperseded):
			superseded++
		default:
			t.Fatalf("unexpected start error: %v", err)
		}
	}
	if succeeded != 1 || superseded != 1 {
		t.Fatalf("succeeded=%d superseded=%d, want 1/1", succeeded, superseded)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(clients) != 2 {
		t.Fatalf("clients=%d, want 2", len(clients))
	}
	closed := 0
	for _, c := range clients {
		closed += int(c.closed.Load())
	}
	if closed != 1 {
		t.Fatalf("exactly the superseded client must be closed, closed=%d", closed)
	}
	if srv.currentMCPClient("svc") == nil {
		t.Fatal("winning client should be running")
	}
}

func TestMCPStopDuringStartNoResurrect(t *testing.T) {
	srv := newLifecycleTestServer(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	var mu sync.Mutex
	var clients []*lifecycleFakeClient
	srv.mcpConnectFn = blockingConnect(release, &clients, &mu, entered)

	done := make(chan error, 1)
	go func() { _, err := srv.startMCPServer(context.Background(), "svc"); done <- err }()
	<-entered
	if err := srv.stopMCPServer("svc"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	close(release)
	if err := <-done; !errors.Is(err, errMCPStartSuperseded) {
		t.Fatalf("start after stop should be superseded, got %v", err)
	}
	if srv.currentMCPClient("svc") != nil {
		t.Fatal("stopped server resurrected to running")
	}
	srv.mcpMu.Lock()
	sp := srv.mcpSpecs["svc"]
	status := srv.mcpClients["svc"].status
	srv.mcpMu.Unlock()
	if sp.Enabled || status != "stopped" {
		t.Fatalf("enabled=%v status=%s, want false/stopped", sp.Enabled, status)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(clients) != 1 || clients[0].closed.Load() != 1 {
		t.Fatalf("late client must be closed exactly once: %+v", clients)
	}
	// 手动停止后不得被自动重连复活。
	srv.eco().mu.Lock()
	desired := srv.eco().health["svc"].Desired
	srv.eco().mu.Unlock()
	if desired {
		t.Fatal("eco Desired resurrected after stop")
	}
}

func TestMCPDeleteDuringStartNoResurrect(t *testing.T) {
	srv := newLifecycleTestServer(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	var mu sync.Mutex
	var clients []*lifecycleFakeClient
	srv.mcpConnectFn = blockingConnect(release, &clients, &mu, entered)

	done := make(chan error, 1)
	go func() { _, err := srv.startMCPServer(context.Background(), "svc"); done <- err }()
	<-entered

	// 走真实删除 handler 逻辑的等价路径：代际递增 + 删 spec/entry。
	srv.mcpMu.Lock()
	srv.bumpMCPGenLocked("svc")
	delete(srv.mcpClients, "svc")
	delete(srv.mcpSpecs, "svc")
	_ = srv.saveMCPLocked()
	srv.mcpMu.Unlock()

	close(release)
	if err := <-done; !errors.Is(err, errMCPStartSuperseded) {
		t.Fatalf("start after delete should be superseded, got %v", err)
	}
	srv.mcpMu.Lock()
	_, specExists := srv.mcpSpecs["svc"]
	_, entryExists := srv.mcpClients["svc"]
	srv.mcpMu.Unlock()
	if specExists || entryExists {
		t.Fatalf("deleted server resurrected: spec=%v entry=%v", specExists, entryExists)
	}
	// 落盘文件也不得含该服务。
	data, err := os.ReadFile(srv.mcpConfigPath)
	if err == nil && len(data) > 0 && contains(string(data), `"svc"`) {
		t.Fatalf("deleted server persisted back: %s", data)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(clients) != 1 || clients[0].closed.Load() != 1 {
		t.Fatalf("late client must be closed exactly once")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestMCPCloseAllRejectsStartAndBoundedClose(t *testing.T) {
	srv := newLifecycleTestServer(t)
	hang := make(chan struct{})
	cli := &lifecycleFakeClient{closeHang: hang}
	srv.mcpMu.Lock()
	srv.mcpClients["svc"] = &mcpRuntimeEntry{client: cli, status: "running"}
	srv.mcpMu.Unlock()

	old := mcpClientCloseTimeout
	mcpClientCloseTimeout = 100 * time.Millisecond
	defer func() { mcpClientCloseTimeout = old }()

	start := time.Now()
	srv.closeAllMCPServers()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("closeAll blocked on hung client: %v", elapsed)
	}
	close(hang)

	if _, err := srv.startMCPServer(context.Background(), "svc"); err == nil {
		t.Fatal("start after closeAll should be rejected")
	}
}

func TestMCPMarkDisconnectedIgnoresStaleClient(t *testing.T) {
	srv := newLifecycleTestServer(t)
	oldCli := &lifecycleFakeClient{}
	newCli := &lifecycleFakeClient{}
	srv.mcpMu.Lock()
	srv.mcpClients["svc"] = &mcpRuntimeEntry{client: newCli, status: "running"}
	srv.mcpMu.Unlock()

	srv.markMCPDisconnected("svc", oldCli, errors.New("probe failed"))
	if srv.currentMCPClient("svc") != coremcp.Client(newCli) {
		t.Fatal("stale probe failure killed the new connection")
	}
	if newCli.closed.Load() != 0 {
		t.Fatal("new client must not be closed by stale probe")
	}
}
