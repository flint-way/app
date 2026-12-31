package server

// 优雅关闭与后台任务访问助手。
//
// 历史问题：Server.Close 从不关 agent（core MCP 子进程、core 后台
// 任务、stores 全靠进程退出带走，Windows 上子进程变孤儿）；MCP
// client.Close 串行无超时，一个挂死的子进程能让退出无限悬挂；
// main 里 log.Fatal 还会跳过 defer 的 Close。
//
// Shutdown 分阶段有界执行：先停新工作与常驻循环，取消进行中的
// agent 运行，再并行回收 MCP 子进程与后台任务整树，最后关 agent
// 与数据库；任一阶段超时即放弃等待（强杀语义：后台任务已发整树
// 强杀、Windows Job Object 随进程退出关闭句柄带走整树），保证
// 退出不被挂死组件拖住。

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/flint-way/app/internal/tools"
	agent2 "github.com/flint-way/core/agent"
)

// SetBackgroundTasks 注入 app 侧后台任务管理器（runtime 构造、
// 工具注册同一实例）。未注入时回退 core agent.Tasks。
func (s *Server) SetBackgroundTasks(m *tools.BackgroundTasks) {
	s.bgTasks = m
}

func (s *Server) backgroundTaskList() []agent2.TaskInfo {
	if s.bgTasks != nil {
		return s.bgTasks.List()
	}
	if s.agent != nil && s.agent.Tasks != nil {
		return s.agent.Tasks.List()
	}
	return []agent2.TaskInfo{}
}

func (s *Server) backgroundTaskStatus(id string, tailBytes int) (agent2.TaskInfo, string, error) {
	if s.bgTasks != nil {
		return s.bgTasks.Status(id, tailBytes)
	}
	if s.agent != nil && s.agent.Tasks != nil {
		return s.agent.Tasks.Status(id, tailBytes)
	}
	return agent2.TaskInfo{}, "", fmt.Errorf("任务管理器未启用")
}

func (s *Server) killBackgroundTask(id string) error {
	if s.bgTasks != nil {
		return s.bgTasks.Kill(id)
	}
	if s.agent != nil && s.agent.Tasks != nil {
		return s.agent.Tasks.Kill(id)
	}
	return fmt.Errorf("任务管理器未启用")
}

const defaultShutdownTimeout = 10 * time.Second

// Close 释放服务持有的后台订阅、数据库、MCP 与后台任务子进程、
// agent 本体。幂等；等价于 Shutdown(defaultShutdownTimeout)。
func (s *Server) Close() {
	s.Shutdown(defaultShutdownTimeout)
}

// Shutdown 在 timeout 内优雅关闭；超时阶段放弃等待并继续后续
// 阶段（最终进程退出兜底强杀）。timeout<=0 用默认值。幂等。
func (s *Server) Shutdown(timeout time.Duration) {
	if timeout <= 0 {
		timeout = defaultShutdownTimeout
	}
	s.closeOnce.Do(func() {
		deadline := time.Now().Add(timeout)
		remaining := func() time.Duration {
			if d := time.Until(deadline); d > 0 {
				return d
			}
			return 0
		}
		runBounded := func(name string, fn func()) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				fn()
			}()
			wait := remaining()
			if wait == 0 {
				wait = 200 * time.Millisecond // 已超总预算仍给强杀动作留一瞬
			}
			select {
			case <-done:
			case <-time.After(wait):
				slog.Warn("shutdown 阶段超时，放弃等待继续退出", "stage", name)
			}
		}

		// 1. 停常驻循环与新工作入口（自动化/感知/主动唤醒/铃铛 watcher/
		//    MCP 健康监督），取消进行中的 chat 运行。
		s.stopAutomation()
		s.stopPerception()
		s.stopProactiveCore()
		s.stopReminderEngine()
		if s.bellStop != nil {
			s.bellStop()
			s.bellStop = nil
		}
		s.chatRunMu.Lock()
		cancelChat := s.chatRunCancel
		s.chatRunMu.Unlock()
		if cancelChat != nil {
			cancelChat()
		}
		runBounded("eco", func() { s.eco().close() })

		// 2. 并行回收子进程：MCP（代际失效 + 取消在途启动 + 并行有界
		//    Close）与后台任务整树（Job Object/进程组强杀）。
		runBounded("mcp", s.closeAllMCPServers)
		if s.bgTasks != nil {
			runBounded("background-tasks", s.bgTasks.Close)
		}

		// 3. 关 agent 本体：core 后台任务、core MCP 子进程、OTLP、stores。
		//    历史上从未调用，退出全靠进程消亡带走（Windows 孤儿进程）。
		if s.agent != nil {
			runBounded("agent", func() { _ = s.agent.Close() })
		}

		// 4. 调度器、事件订阅、数据库。
		if s.sched != nil {
			s.sched.Stop()
		}
		if s.nativeUnsub != nil {
			s.nativeUnsub()
			s.nativeUnsub = nil
		}
		if s.assistantDB != nil {
			_ = s.assistantDB.Close()
			s.assistantDB = nil
			s.assistantDBOpenedPath = ""
			// 关闭后个人数据保存明确报错，不再把 DB 重新打开复活。
			s.assistantDBClosed = true
		}
	})
}
