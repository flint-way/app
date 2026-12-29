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
	"strings"

	agent2 "github.com/flint-way/core/agent"
)

// runAgent 串行执行一轮 Agent Run：尾注注入与移除都在 agentRunMu
// 临界区内完成，run 结束顺带应用期间积压的系统提示变更。
func (s *Server) runAgent(ctx context.Context, input string, run func() (string, error)) (string, error) {
	s.agentRunMu.Lock()
	defer s.agentRunMu.Unlock()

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
	s.refreshContextTokensLocked()
	s.afterChatExtract(&agent2.RunRequest{Input: input})
	return out, err
}

// withAgentRunMu 在全局 run 互斥下执行 fn（Replay、会话切换等同样
// 会触碰 Messages 的入口，避免与尾注注入/移除竞态）。
func (s *Server) withAgentRunMu(fn func() error) error {
	s.agentRunMu.Lock()
	defer s.agentRunMu.Unlock()
	err := fn()
	s.drainPendingPromptLocked()
	s.refreshContextTokensLocked()
	return err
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
