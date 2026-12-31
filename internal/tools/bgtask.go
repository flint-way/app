package tools

// app 侧后台任务管理器，替代 core 的 agent.TaskManager 注册进 agent
// （工具名/schema 与 core 完全一致，模型与前端无感知）。替代原因：
// core 在 Windows 上 PrepareCommand 为空操作、Kill 只杀 cmd.exe 根
// 进程，子进程树变孤儿；任务表只增不减（每条日志上限 256KB，
// 长会话无界增长）。本实现：
//   - 进程树清理：Windows Job Object / Darwin·Linux 进程组
//     （见 proctree_*.go），Kill 与根进程自然退出都回收整树；
//   - 任务表回收：终态任务按 TTL + 条数上限裁剪，运行中永不裁；
//   - 输出经 writer 收集 + WaitDelay，孙进程握管道不悬挂 Wait。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

const (
	bgTaskMaxLogBytes = 256 * 1024
	bgTaskMaxRetained = 50 // 终态任务最多保留条数（运行中不计）
	bgTaskTerminalTTL = 30 * time.Minute
	bgTaskKillGrace   = 2 * time.Second // SIGTERM 后宽限，超时强杀整树
	bgTaskWaitDelay   = 2 * time.Second // 根退出后管道复制的最长等待
)

type bgTask struct {
	mu     sync.Mutex
	info   agent2.TaskInfo
	cmd    *exec.Cmd
	tree   *localtools.ProcessTree
	stdin  io.WriteCloser
	logBuf []byte
	doneCh chan struct{}
	killed bool
}

func (t *bgTask) appendLog(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.logBuf = append(t.logBuf, p...)
	if len(t.logBuf) > bgTaskMaxLogBytes {
		t.logBuf = append([]byte(nil), t.logBuf[len(t.logBuf)-bgTaskMaxLogBytes:]...)
	}
}

func (t *bgTask) tailLog(tailBytes int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	data := t.logBuf
	if tailBytes > 0 && len(data) > tailBytes {
		data = data[len(data)-tailBytes:]
	}
	return string(data)
}

func (t *bgTask) snapshot() agent2.TaskInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info
}

type bgLogWriter struct{ t *bgTask }

func (w bgLogWriter) Write(p []byte) (int, error) {
	w.t.appendLog(p)
	return len(p), nil
}

// BackgroundTasks 后台命令进程管理器。零值不可用，用 NewBackgroundTasks。
type BackgroundTasks struct {
	mu     sync.Mutex
	seq    atomic.Int64
	tasks  map[string]*bgTask
	closed bool

	// 回收策略（测试可调小）。
	maxRetained int
	terminalTTL time.Duration
	nowFn       func() time.Time
}

func NewBackgroundTasks() *BackgroundTasks {
	return &BackgroundTasks{
		tasks:       make(map[string]*bgTask),
		maxRetained: bgTaskMaxRetained,
		terminalTTL: bgTaskTerminalTTL,
		nowFn:       time.Now,
	}
}

// pruneLocked 回收终态任务：超 TTL 的删；仍超条数上限的按结束
// 时间从旧到新删。运行中任务永不回收。调用方持有 m.mu。
func (m *BackgroundTasks) pruneLocked() {
	now := m.nowFn()
	var terminal []*bgTask
	for id, t := range m.tasks {
		info := t.snapshot()
		if info.State == agent2.TaskRunning {
			continue
		}
		if m.terminalTTL > 0 && !info.EndedAt.IsZero() && now.Sub(info.EndedAt) > m.terminalTTL {
			delete(m.tasks, id)
			continue
		}
		terminal = append(terminal, t)
	}
	if m.maxRetained >= 0 && len(terminal) > m.maxRetained {
		sort.Slice(terminal, func(i, j int) bool {
			return terminal[i].snapshot().EndedAt.Before(terminal[j].snapshot().EndedAt)
		})
		for _, t := range terminal[:len(terminal)-m.maxRetained] {
			delete(m.tasks, t.snapshot().ID)
		}
	}
}

func (m *BackgroundTasks) prune() {
	m.mu.Lock()
	m.pruneLocked()
	m.mu.Unlock()
}

// Start 启动命令；waitMs 内结束直接返回完整输出，否则转后台返回 taskID。
// 语义与 core TaskManager.Start 一致（Windows cmd /c、其它 sh -c）。
func (m *BackgroundTasks) Start(ctx context.Context, spec agent2.TaskSpec) (agent2.TaskInfo, string, error) {
	rawCmd := strings.TrimSpace(spec.Command)
	if rawCmd == "" {
		return agent2.TaskInfo{}, "", fmt.Errorf("command 不能为空")
	}
	fullLine := rawCmd
	if strings.TrimSpace(spec.Args) != "" {
		fullLine = rawCmd + " " + strings.TrimSpace(spec.Args)
	}

	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return agent2.TaskInfo{}, "", fmt.Errorf("应用正在退出，不再启动后台任务")
	}

	// CommandContext(Background)：ctx 永不取消（生命周期由 Kill/Close
	// 显式管理），仅为满足 cmd.Cancel 的构造要求（进程树强杀）。
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(context.Background(), "cmd", "/c", fullLine)
	} else {
		cmd = exec.CommandContext(context.Background(), "sh", "-c", fullLine)
	}
	if strings.TrimSpace(spec.WorkDir) != "" {
		cmd.Dir = spec.WorkDir
	}
	tree := localtools.PrepareProcessTree(cmd)
	// 孙进程握着 stdout/stderr 管道时，根退出后 Wait 不无限等复制。
	cmd.WaitDelay = bgTaskWaitDelay

	id := fmt.Sprintf("task-%d", m.seq.Add(1))
	mt := &bgTask{
		info: agent2.TaskInfo{
			ID: id, Command: fullLine, WorkDir: spec.WorkDir,
			State: agent2.TaskRunning, IsDaemon: spec.IsDaemon,
			StartedAt: m.nowFn(),
		},
		cmd: cmd, tree: tree, doneCh: make(chan struct{}),
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		tree.Release()
		return agent2.TaskInfo{}, "", fmt.Errorf("创建 stdin 管道失败: %w", err)
	}
	mt.stdin = stdin
	cmd.Stdout = bgLogWriter{mt}
	cmd.Stderr = bgLogWriter{mt}

	if err := cmd.Start(); err != nil {
		tree.Release()
		return agent2.TaskInfo{}, "", fmt.Errorf("启动进程失败: %w", err)
	}
	// Windows：根进程纳入 Job Object（失败不阻断，Kill 有 taskkill 兜底）。
	_ = tree.Attach()

	m.mu.Lock()
	if m.closed {
		// 与 Close 竞态：刚拉起的进程树立即回收，不登记。
		m.mu.Unlock()
		_ = tree.Kill()
		_ = cmd.Wait()
		tree.Release()
		return agent2.TaskInfo{}, "", fmt.Errorf("应用正在退出，不再启动后台任务")
	}
	m.pruneLocked()
	m.tasks[id] = mt
	m.mu.Unlock()

	go func() {
		waitErr := cmd.Wait()
		// 根已退出：回收残留子孙（握管道/端口的孤儿），再定终态。
		tree.Release()
		mt.mu.Lock()
		mt.info.EndedAt = m.nowFn()
		switch {
		case mt.killed:
			mt.info.State = agent2.TaskKilled
		case errors.Is(waitErr, exec.ErrWaitDelay):
			// 根进程已正常退出，只是孙进程握管道触发 WaitDelay；
			// 残留已由 tree.Release 回收，按正常退出定终态。
			mt.info.State = agent2.TaskExited
			mt.info.ExitCode = 0
		case waitErr != nil:
			mt.info.State = agent2.TaskFailed
			mt.info.Error = waitErr.Error()
			if exitErr, ok := waitErr.(*exec.ExitError); ok {
				mt.info.ExitCode = exitErr.ExitCode()
			} else {
				mt.info.ExitCode = -1
			}
		default:
			mt.info.State = agent2.TaskExited
			mt.info.ExitCode = 0
		}
		mt.mu.Unlock()
		close(mt.doneCh)
		m.prune()
	}()

	waitDur := time.Duration(spec.WaitMs) * time.Millisecond
	if waitDur > 0 && !spec.IsDaemon {
		select {
		case <-mt.doneCh:
			return mt.snapshot(), mt.tailLog(16384), nil
		case <-time.After(waitDur):
		case <-ctx.Done():
		}
	}
	return mt.snapshot(), mt.tailLog(4096), nil
}

// List 返回按启动时间倒序的任务快照（先回收过期终态）。
func (m *BackgroundTasks) List() []agent2.TaskInfo {
	m.mu.Lock()
	m.pruneLocked()
	items := make([]*bgTask, 0, len(m.tasks))
	for _, t := range m.tasks {
		items = append(items, t)
	}
	m.mu.Unlock()
	out := make([]agent2.TaskInfo, 0, len(items))
	for _, t := range items {
		out = append(out, t.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// Status 查询单个任务状态与最近日志。
func (m *BackgroundTasks) Status(id string, tailBytes int) (agent2.TaskInfo, string, error) {
	m.mu.Lock()
	mt, ok := m.tasks[strings.TrimSpace(id)]
	m.mu.Unlock()
	if !ok {
		return agent2.TaskInfo{}, "", fmt.Errorf("未找到任务: %s", id)
	}
	if tailBytes <= 0 {
		tailBytes = 8192
	}
	return mt.snapshot(), mt.tailLog(tailBytes), nil
}

// SendInput 向运行中的任务写入标准输入。
func (m *BackgroundTasks) SendInput(id, input string) error {
	m.mu.Lock()
	mt, ok := m.tasks[strings.TrimSpace(id)]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("未找到任务: %s", id)
	}
	mt.mu.Lock()
	defer mt.mu.Unlock()
	if mt.info.State != agent2.TaskRunning || mt.stdin == nil {
		return fmt.Errorf("任务 %s 未在运行", id)
	}
	_, err := io.WriteString(mt.stdin, input)
	return err
}

// Kill 终止任务整棵进程树：先关 stdin + SIGTERM 整组（Windows
// 直接 Job 强杀），宽限内未退出再强杀整组；等 Wait 回收确认。
func (m *BackgroundTasks) Kill(id string) error {
	m.mu.Lock()
	mt, ok := m.tasks[strings.TrimSpace(id)]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("未找到任务: %s", id)
	}
	mt.mu.Lock()
	if mt.info.State != agent2.TaskRunning {
		mt.mu.Unlock()
		return nil
	}
	mt.killed = true
	stdin := mt.stdin
	mt.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	_ = mt.tree.Terminate()
	select {
	case <-mt.doneCh:
		return nil
	case <-time.After(bgTaskKillGrace):
	}
	_ = mt.tree.Kill()
	select {
	case <-mt.doneCh:
	case <-time.After(bgTaskKillGrace):
	}
	return nil
}

// KillAll 并行终止全部运行中任务（退出路径用，总时长约一个宽限期
// 而非逐个串行累加）。
func (m *BackgroundTasks) KillAll() {
	if m == nil {
		return
	}
	var wg sync.WaitGroup
	for _, info := range m.List() {
		if info.State != agent2.TaskRunning {
			continue
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_ = m.Kill(id)
		}(info.ID)
	}
	wg.Wait()
}

// Close 标记关闭（拒绝新任务）并回收全部运行中任务整树。幂等。
func (m *BackgroundTasks) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.KillAll()
}

// --- agent 工具（与 core 同名同 schema） ---

// RunBackgroundTaskTool 启动后台命令/守护进程。
type RunBackgroundTaskTool struct {
	Tasks   *BackgroundTasks
	WorkDir func() string // 动态取当前工作区（ChangeWorkDir 后跟随）
}

func (t *RunBackgroundTaskTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{Category: tool.CategoryExec, SideEffect: true}
}

func (t *RunBackgroundTaskTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "run_background_task",
		Description: "启动后台命令或守护进程（如 dev server / 长耗时测试）。超过 wait_ms 未退出则转入后台并返回 task_id，后续可通过 manage_task 查看日志或终止。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"command":   map[string]interface{}{"type": "string", "description": "要执行的命令"},
				"args":      map[string]interface{}{"type": "string", "description": "命令参数"},
				"wait_ms":   map[string]interface{}{"type": "integer", "description": "等待毫秒数（默认 1000；is_daemon=true 时忽略）"},
				"is_daemon": map[string]interface{}{"type": "boolean", "description": "是否为常驻守护进程"},
			},
			"required": []string{"command"},
		},
	}
}

func (t *RunBackgroundTaskTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Command  string `json:"command"`
		Args     string `json:"args"`
		WaitMs   int    `json:"wait_ms"`
		IsDaemon bool   `json:"is_daemon"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", fmt.Errorf("参数解析失败: %w", err)
	}
	if args.WaitMs <= 0 && !args.IsDaemon {
		args.WaitMs = 1000
	}
	wd := ""
	if t.WorkDir != nil {
		wd = t.WorkDir()
	}
	info, tail, err := t.Tasks.Start(ctx, agent2.TaskSpec{
		Command: args.Command, Args: args.Args, WorkDir: wd,
		WaitMs: args.WaitMs, IsDaemon: args.IsDaemon,
	})
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]interface{}{"task": info, "log": tail})
	return string(b), nil
}

// ManageTaskTool 管理后台任务：list / status / send_input / kill。
type ManageTaskTool struct {
	Tasks *BackgroundTasks
}

func (t *ManageTaskTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{Category: tool.CategoryControl, SideEffect: true}
}

func (t *ManageTaskTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "manage_task",
		Description: "管理后台任务：list 列出所有任务，status 查看指定任务状态与日志，send_input 向进程发送输入，kill 终止任务。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"action":     map[string]interface{}{"type": "string", "enum": []string{"list", "status", "send_input", "kill"}},
				"task_id":    map[string]interface{}{"type": "string", "description": "目标任务 ID（status/send_input/kill 必填）"},
				"input":      map[string]interface{}{"type": "string", "description": "send_input 发送的内容"},
				"tail_bytes": map[string]interface{}{"type": "integer", "description": "status 返回日志尾部字节数，默认 8192"},
			},
			"required": []string{"action"},
		},
	}
}

func (t *ManageTaskTool) Execute(_ context.Context, argument string) (string, error) {
	var args struct {
		Action    string `json:"action"`
		TaskID    string `json:"task_id"`
		Input     string `json:"input"`
		TailBytes int    `json:"tail_bytes"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", fmt.Errorf("参数解析失败: %w", err)
	}
	switch args.Action {
	case "list":
		b, _ := json.Marshal(map[string]interface{}{"tasks": t.Tasks.List()})
		return string(b), nil
	case "status":
		info, logText, err := t.Tasks.Status(args.TaskID, args.TailBytes)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(map[string]interface{}{"task": info, "log": logText})
		return string(b), nil
	case "send_input":
		if err := t.Tasks.SendInput(args.TaskID, args.Input); err != nil {
			return "", err
		}
		return `{"ok":true}`, nil
	case "kill":
		if err := t.Tasks.Kill(args.TaskID); err != nil {
			return "", err
		}
		return `{"ok":true}`, nil
	default:
		return "", fmt.Errorf("不支持的 action: %s", args.Action)
	}
}
