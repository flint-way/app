package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

func waitTaskState(t *testing.T, m *BackgroundTasks, id string, want agent2.TaskState, timeout time.Duration) agent2.TaskInfo {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		info, _, err := m.Status(id, 8192)
		if err == nil && info.State == want {
			return info
		}
		time.Sleep(20 * time.Millisecond)
	}
	info, logText, _ := m.Status(id, 8192)
	t.Fatalf("task %s state=%s want %s log=%q", id, info.State, want, logText)
	return info
}

// 进程树清理：根 shell 派生孙进程写心跳文件，Kill 后心跳必须停
// （只杀根进程时孙进程变孤儿继续写）。Unix/Windows 同断言。
func TestBackgroundTaskKillReapsProcessTree(t *testing.T) {
	m := NewBackgroundTasks()
	defer m.Close()
	dir := t.TempDir()
	heartbeat := filepath.Join(dir, "heartbeat.txt")

	var spec agent2.TaskSpec
	if runtime.GOOS == "windows" {
		// cmd 派生 powershell 孙进程循环写心跳，根 cmd 等待。
		script := filepath.Join(dir, "child.ps1")
		body := "while ($true) { Add-Content -Path '" + heartbeat + "' -Value 'x'; Start-Sleep -Milliseconds 100 }"
		if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		spec = agent2.TaskSpec{
			Command:  `powershell -NoProfile -ExecutionPolicy Bypass -File "` + script + `"`,
			IsDaemon: true,
		}
	} else {
		spec = agent2.TaskSpec{
			Command:  `(while true; do echo x >> "` + heartbeat + `"; sleep 0.1; done) & wait`,
			IsDaemon: true,
		}
	}
	info, _, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	// 等孙进程开始写心跳。
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := os.ReadFile(heartbeat); err == nil && len(data) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("grandchild never wrote heartbeat")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := m.Kill(info.ID); err != nil {
		t.Fatalf("kill: %v", err)
	}
	waitTaskState(t, m, info.ID, agent2.TaskKilled, 5*time.Second)

	size := func() int64 {
		fi, err := os.Stat(heartbeat)
		if err != nil {
			return 0
		}
		return fi.Size()
	}
	// 给在途写入落盘的余量后，心跳文件大小必须稳定。
	time.Sleep(300 * time.Millisecond)
	before := size()
	time.Sleep(700 * time.Millisecond)
	if after := size(); after != before {
		t.Fatalf("grandchild survived kill: heartbeat grew %d -> %d", before, after)
	}
}

// 根进程自然退出但孙进程握着 stdout：任务应及时定终态且孙进程被回收。
func TestBackgroundTaskRootExitReapsLeftover(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell 语义差异，Windows 由 Kill 树清理用例覆盖")
	}
	m := NewBackgroundTasks()
	defer m.Close()
	dir := t.TempDir()
	heartbeat := filepath.Join(dir, "heartbeat.txt")
	info, _, err := m.Start(context.Background(), agent2.TaskSpec{
		Command: `(while true; do echo x >> "` + heartbeat + `"; sleep 0.1; done) & echo root-done`,
		WaitMs:  5000,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitTaskState(t, m, info.ID, agent2.TaskExited, 8*time.Second)
	time.Sleep(300 * time.Millisecond)
	fi1, _ := os.Stat(heartbeat)
	time.Sleep(700 * time.Millisecond)
	fi2, _ := os.Stat(heartbeat)
	var s1, s2 int64
	if fi1 != nil {
		s1 = fi1.Size()
	}
	if fi2 != nil {
		s2 = fi2.Size()
	}
	if s2 != s1 {
		t.Fatalf("leftover grandchild survived root exit: %d -> %d", s1, s2)
	}
}

// 任务表回收：终态超条数/TTL 裁剪，运行中永不裁。
func TestBackgroundTasksPruneTerminal(t *testing.T) {
	m := NewBackgroundTasks()
	defer m.Close()
	m.maxRetained = 3
	m.terminalTTL = time.Hour

	// 一个长运行任务占位（不得被裁）。
	longCmd := "sleep 30"
	if runtime.GOOS == "windows" {
		longCmd = "ping -n 31 127.0.0.1 > nul"
	}
	running, _, err := m.Start(context.Background(), agent2.TaskSpec{Command: longCmd, IsDaemon: true})
	if err != nil {
		t.Fatalf("start running: %v", err)
	}
	for i := 0; i < 6; i++ {
		info, _, err := m.Start(context.Background(), agent2.TaskSpec{
			Command: "echo " + strconv.Itoa(i), WaitMs: 5000,
		})
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		waitTaskState(t, m, info.ID, agent2.TaskExited, 5*time.Second)
	}
	list := m.List()
	terminal := 0
	foundRunning := false
	for _, info := range list {
		if info.State == agent2.TaskRunning {
			foundRunning = info.ID == running.ID
		} else {
			terminal++
		}
	}
	if terminal > 3 {
		t.Fatalf("terminal retained=%d, want <=3 (list=%v)", terminal, list)
	}
	if !foundRunning {
		t.Fatal("running task was pruned")
	}

	// TTL 过期：时钟推进后终态全裁。
	base := time.Now()
	m.nowFn = func() time.Time { return base.Add(2 * time.Hour) }
	list = m.List()
	for _, info := range list {
		if info.State != agent2.TaskRunning {
			t.Fatalf("expired terminal task retained: %+v", info)
		}
	}
}

// Close 后拒绝新任务且回收运行中整树。
func TestBackgroundTasksCloseRejectsAndKills(t *testing.T) {
	m := NewBackgroundTasks()
	longCmd := "sleep 30"
	if runtime.GOOS == "windows" {
		longCmd = "ping -n 31 127.0.0.1 > nul"
	}
	info, _, err := m.Start(context.Background(), agent2.TaskSpec{Command: longCmd, IsDaemon: true})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	m.Close()
	waitTaskState(t, m, info.ID, agent2.TaskKilled, 5*time.Second)
	if _, _, err := m.Start(context.Background(), agent2.TaskSpec{Command: "echo hi"}); err == nil {
		t.Fatal("start after Close should fail")
	}
	// 工具层同名同 schema 冒烟。
	tool := &RunBackgroundTaskTool{Tasks: m}
	if tool.Definition().Name != "run_background_task" {
		t.Fatal("tool name mismatch")
	}
	if !strings.Contains((&ManageTaskTool{Tasks: m}).Definition().Name, "manage_task") {
		t.Fatal("manage tool name mismatch")
	}
}
