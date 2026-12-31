package server

// app 层全局 run 互斥 + 尾注注入 + 系统提示同步（P0 修复）。
//
// 背景：core 的 RunMiddleware 在 core runMu 之外执行，旧尾注中间件
// 直接改 agent.Messages，与并发 Run / SetSystemPrompt 竞态；且工具在
// run 内执行时（core runMu 已被本轮 Run 持有），personal_memory
// add/delete 持 personalMu 调 SetSystemPrompt（再抢 core runMu）
// 自死锁。
//
// 修复：
//   - 所有 agent.Run* 入口统一走 runAgent：agentRunMu 串行化整轮
//     Run，尾注在临界区内注入/移除，不再用 RunMiddleware 碰
//     Messages。Replay / 会话切换 / 改系统提示同样取 agentRunMu。
//   - 系统提示同步 syncPersonalPrompt 先在 personalMu 内算好
//     prompt、释放 personalMu 后再 SetSystemPrompt；run 进行中
//     （含工具在 run 内调用）不阻塞等待 core runMu，而是记为
//     pending，run 结束后由 drainer 应用，杜绝锁环。

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

// errAgentBusy 用户操作等 agentRunMu 超时：当前有长 run 在执行。
// handler 据此返回 409 + 人话提示，点击永不无反应地挂住。
var errAgentBusy = errors.New("当前有任务正在执行，请先停止或等它完成后再操作")

// ---------------------------------------------------------------------------
// run 登记与定向中断（铃铛取消防误杀）
//
// 背景：core Interrupt 无条件中断「当前」运行。铃铛取消闭包若在
// 目标 run 已结束、另一 run（chat/定时/自动化）已开始后才执行，
// 或目标 run 还在 agentRunMu 队列里等（真正在跑的是别人），无条件
// Interrupt 就会误杀无辜 run。
//
// 修复：每个铃铛 run 有唯一 id，runAgent 在真正拿到 agentRunMu
// 执行时把 id 登记为 activeRunID（经 ctx 传入）；取消时先校验
// activeRunID 与目标一致才 Interrupt，不一致只取消目标自己的 ctx
// （排队中的 run 随后自然退出），并向用户说明未误伤当前运行。
// ---------------------------------------------------------------------------

type runIDCtxKey struct{}

// withRunID 把铃铛 run id 绑到 ctx，runAgent 据此登记 active run。
func withRunID(ctx context.Context, runID string) context.Context {
	if strings.TrimSpace(runID) == "" {
		return ctx
	}
	return context.WithValue(ctx, runIDCtxKey{}, runID)
}

func runIDFromCtx(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(runIDCtxKey{}).(string)
	return id
}

// runToken 一条铃铛 run 的生命周期令牌：finish 后取消闭包据此
// 判定「已结束」，不再对当前运行做任何动作。
type runToken struct {
	id   string
	done atomic.Bool
}

func (t *runToken) finish() { t.done.Store(true) }

// interruptRun 定向中断：仅当 runID 正是当前 active run 时才
// Interrupt。校验与 Interrupt 在同一把锁内完成，防校验后 run
// 切换的竞态窗口。返回是否真的触发了硬中断。
func (s *Server) interruptRun(runID, reason string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.activeRunMu.Lock()
	defer s.activeRunMu.Unlock()
	if s.activeRunID != runID {
		return false
	}
	if s.interruptFn != nil {
		return s.interruptFn(reason)
	}
	if s.agent == nil {
		return false
	}
	return s.agent.Interrupt(reason)
}

// activeRun 返回当前 active run id（无 run 执行时为空）。
func (s *Server) activeRun() string {
	s.activeRunMu.Lock()
	defer s.activeRunMu.Unlock()
	return s.activeRunID
}

func (s *Server) setActiveRun(runID string) {
	s.activeRunMu.Lock()
	s.activeRunID = runID
	s.activeRunMu.Unlock()
}

func (s *Server) clearActiveRun(runID string) {
	s.activeRunMu.Lock()
	if s.activeRunID == runID {
		s.activeRunID = ""
	}
	s.activeRunMu.Unlock()
}

func isAgentBusy(err error) bool { return errors.Is(err, errAgentBusy) }

// writeAgentBusy 把 errAgentBusy 映射为 409 响应；非 busy 错误
// 返回 false 由调用方按原路径处理。
func writeAgentBusy(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, errAgentBusy) {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"ok": false, "busy": true, "code": "agent_busy", "error": err.Error(),
	})
	return true
}

// runAgent 串行执行一轮 Agent Run：尾注注入与移除都在 agentRunMu
// 临界区内完成，run 结束顺带应用期间积压的系统提示变更。
func (s *Server) runAgent(ctx context.Context, input string, run func() (string, error)) (string, error) {
	s.agentRunMu.Lock()
	defer s.agentRunMu.Unlock()

	// 登记 active run：铃铛取消据此定向 Interrupt（见 interruptRun）。
	// ctx 已取消（排队期间被取消）时不登记，避免取消闭包误判。
	runID := runIDFromCtx(ctx)
	if runID != "" && ctx.Err() == nil {
		s.setActiveRun(runID)
		defer s.clearActiveRun(runID)
	}

	if s.agent != nil {
		if note := s.buildTailNote(input); note != "" {
			s.agent.Messages = append(s.agent.Messages, agent2.Message{
				Role:    "system",
				Message: note,
			})
		}
	}
	out, err := run()
	if s.agent != nil {
		// 移除尾注（含崩溃残留的旧尾注一并清理），保持历史干净。
		msgs := s.agent.Messages[:0]
		for _, m := range s.agent.Messages {
			if m.Role == "system" && strings.HasPrefix(m.Message, perceptionTailMarker) {
				continue
			}
			msgs = append(msgs, m)
		}
		s.agent.Messages = msgs
	}
	s.drainPendingPromptLocked()
	s.drainPendingModelLocked()
	s.drainPendingAppActionLocked()
	s.refreshContextTokensLocked()
	s.afterChatExtract(&agent2.RunRequest{Input: input})
	return out, err
}

// withAgentRunMu 在全局 run 互斥下执行 fn（Replay、会话切换等同样
// 会触碰 Messages 的入口，避免与尾注注入/移除竞态）。
//
// 有界等待：长 run（chat 最长 10 分钟）进行中时，新建/删除会话、
// 切换会话等用户操作只等 agentOpWaitTimeout（默认 2s，覆盖停生成
// 后的短暂 unwind），超时返回 errAgentBusy 由 handler 给 409
// 明确反馈——旧实现无限等锁，点击几分钟无反应像死机。
func (s *Server) withAgentRunMu(fn func() error) error {
	wait := s.agentOpWaitTimeout
	if wait <= 0 {
		wait = 2 * time.Second
	}
	deadline := time.Now().Add(wait)
	for !s.agentRunMu.TryLock() {
		if time.Now().After(deadline) {
			return errAgentBusy
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer s.agentRunMu.Unlock()
	err := fn()
	s.drainPendingPromptLocked()
	s.drainPendingModelLocked()
	s.drainPendingAppActionLocked()
	s.refreshContextTokensLocked()
	return err
}

// queuePendingModel run 进行中切模型：记为 pending，run 结束后由
// drainPendingModelLocked 应用（最新值胜出），点击立即有反馈、
// 不阻塞、也不打断当前运行。返回排队的模型名。
func (s *Server) queuePendingModel(model string) string {
	s.pendingModelMu.Lock()
	s.pendingModel = model
	s.pendingModelMu.Unlock()
	// 竞态兜底：run 恰在排队前结束时立即应用，不等下一轮 run。
	if s.agentRunMu.TryLock() {
		s.drainPendingModelLocked()
		s.agentRunMu.Unlock()
	}
	return model
}

func (s *Server) pendingModelName() string {
	s.pendingModelMu.Lock()
	defer s.pendingModelMu.Unlock()
	return s.pendingModel
}

// drainPendingModelLocked 应用排队的切模型。调用方须持有
// agentRunMu（无 run 并发，SetModel 的 core runMu 不会阻塞）。
func (s *Server) drainPendingModelLocked() {
	s.pendingModelMu.Lock()
	model := s.pendingModel
	s.pendingModel = ""
	s.pendingModelMu.Unlock()
	if model == "" || s.agent == nil {
		return
	}
	if err := s.agent.SetModel(model); err == nil {
		// 跨窗口同步：其它窗口据此刷新当前模型显示。
		s.emitWailsEvent("models:update", map[string]any{"current": s.agent.Model})
	}
}

// syncPersonalPrompt 将个人画像 + 项目指令拼入 Agent SystemPrompt。
// 长期记忆不进 SystemPrompt（稳定前缀），走尾注相关性召回，记忆
// 增删算出的 prompt 不变时直接返回、不触碰 SetSystemPrompt。
//
// 锁序：promptMu -> personalMu（仅计算）；SetSystemPrompt 在两把锁
// 之外执行。run 进行中时改为 pending + 后台 drainer，调用方（含
// run 内执行的工具）永不阻塞在 core runMu 上。
func (s *Server) syncPersonalPrompt() {
	if s.agent == nil {
		return
	}
	s.promptMu.Lock()
	s.personalMu.Lock()
	s.loadPersonalLocked()
	prompt := s.personalPromptLocked()
	s.personalMu.Unlock()
	if s.promptRequested && prompt == s.lastRequestedPrompt {
		s.promptMu.Unlock()
		return
	}
	s.lastRequestedPrompt = prompt
	s.promptRequested = true
	s.pendingPrompt = prompt
	s.pendingPromptSet = true
	s.promptMu.Unlock()
	s.applyPendingPrompt()
}

// applyPendingPrompt 同步快路径：无 run 进行时立即应用 pending
// prompt（保持画像/项目切换的即时生效语义）；run 进行中则交给
// 后台 drainer 在 run 结束后应用。
func (s *Server) applyPendingPrompt() {
	if s.agentRunMu.TryLock() {
		s.drainPendingPromptLocked()
		s.agentRunMu.Unlock()
	}
	s.ensurePromptDrainer()
}

// ensurePromptDrainer 保证至多一个后台 drainer 在等 agentRunMu，
// 把 run 期间积压的 pending prompt 应用掉（最新值胜出）。
func (s *Server) ensurePromptDrainer() {
	s.promptMu.Lock()
	if !s.pendingPromptSet || s.promptDrainerActive {
		s.promptMu.Unlock()
		return
	}
	s.promptDrainerActive = true
	s.promptMu.Unlock()
	go func() {
		for {
			s.agentRunMu.Lock()
			s.drainPendingPromptLocked()
			s.agentRunMu.Unlock()
			s.promptMu.Lock()
			if !s.pendingPromptSet {
				s.promptDrainerActive = false
				s.promptMu.Unlock()
				return
			}
			s.promptMu.Unlock()
		}
	}()
}

// drainPendingPromptLocked 应用 pending prompt。调用方须持有
// agentRunMu（保证无 run / 尾注注入并发触碰 Messages）。
func (s *Server) drainPendingPromptLocked() {
	s.promptMu.Lock()
	prompt, ok := s.pendingPrompt, s.pendingPromptSet
	s.pendingPrompt, s.pendingPromptSet = "", false
	s.promptMu.Unlock()
	if ok && s.agent != nil {
		_ = s.agent.SetSystemPrompt(prompt)
	}
}

// refreshContextTokensLocked 在 agentRunMu 内刷新 context token
// 缓存（此时无尾注注入并发，EstimateContextTokens 的 core runMu
// 读与尾注写不竞态）。
func (s *Server) refreshContextTokensLocked() {
	if s.agent != nil {
		s.contextTokensCache.Store(int64(s.agent.EstimateContextTokens()))
	}
}

// contextTokens 返回当前上下文 token 估算：无 run 进行时实时计算
// 并刷新缓存；run 进行中返回最近缓存，避免 EstimateContextTokens
// （core runMu 读 Messages）与尾注注入/移除竞态，也不阻塞 meta
// 等高频只读接口等整轮 Run。
func (s *Server) contextTokens() int {
	if s.agent == nil {
		return 0
	}
	if s.agentRunMu.TryLock() {
		s.refreshContextTokensLocked()
		s.agentRunMu.Unlock()
	}
	return int(s.contextTokensCache.Load())
}
