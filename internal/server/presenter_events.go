package server

// presenter 事件翻译：现有产生点（interaction handler、chat
// stream 事件总线、队列 handler）到 presenter.Event 的适配。
// 每类离散状态只在这里翻译一次，前端不再重复映射；四结局
// （批准/拒绝/超时/取消）与 web/cli 共用 presenter 口径。

import (
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/presenter"
)

// presenterApprovalViewID 审批产生时的视图路由：有活跃 chat
// stream 的审批属本轮聊天，否则是后台运行（自动化/定时）。
func (s *Server) presenterApprovalViewID() string {
	if s.hasActiveStream() {
		return presenterViewChat
	}
	return presenterViewBackground
}

// presenterConfirmRequested 工具审批产生。参数全文走 contents
// 侧车（ref=confirm_id），presenter 只带预览；tier_label/
// permission_mode 等 app 展示字段也随侧车下发，dock 外观不变。
func (s *Server) presenterConfirmRequested(entry approvalEntry, call agent2.ToolCall, risk agent2.PolicyDecision) {
	permissionMode := ""
	if s.agent != nil {
		permissionMode = s.agent.GetPermissionMode()
	}
	s.applyPresenterEvent(s.presenterApprovalViewID(), presenter.Event{
		Kind: presenter.EventApprovalRequested,
		At:   entry.CreatedAt,
		Approval: &presenter.PendingApproval{
			ID:           entry.ID,
			Kind:         presenter.ApprovalTool,
			ToolName:     call.Function.Name,
			Title:        call.Function.Name,
			Summary:      risk.Reason,
			ArgsRef:      presenter.Ref{Kind: presenter.RefToolArgs, ID: entry.ID, Preview: call.Function.Arguments, SizeBytes: int64(len(call.Function.Arguments))},
			RiskTier:     presenter.RiskTier(risk.Tier),
			Rememberable: risk.AllowSessionTrust && risk.Tier != agent2.RiskL2Critical,
			RequestedAt:  entry.CreatedAt,
			ExpiresAt:    entry.ExpiresAt,
		},
	}, map[string]any{
		entry.ID: map[string]any{
			"arguments":       call.Function.Arguments,
			"tool_call_id":    call.ID,
			"tier_label":      riskTierLabel(risk.Tier),
			"permission_mode": permissionMode,
			"fast_l1_granted": s.fastL1Granted(),
			"background":      !s.hasActiveStream(),
		},
	}, true)
}

// presenterPlanRequested 计划审批产生（与工具审批同一队列语义）。
func (s *Server) presenterPlanRequested(entry approvalEntry, plan string) {
	s.applyPresenterEvent(s.presenterApprovalViewID(), presenter.Event{
		Kind: presenter.EventApprovalRequested,
		At:   entry.CreatedAt,
		Approval: &presenter.PendingApproval{
			ID:          entry.ID,
			Kind:        presenter.ApprovalPlan,
			Title:       entry.Title,
			ArgsRef:     presenter.Ref{Kind: presenter.RefPlan, ID: entry.ID, Preview: plan, SizeBytes: int64(len(plan))},
			RequestedAt: entry.CreatedAt,
			ExpiresAt:   entry.ExpiresAt,
		},
	}, map[string]any{
		entry.ID: map[string]any{
			"plan":       plan,
			"background": !s.hasActiveStream(),
		},
	}, true)
}

// presenterAskRequested 交互提问产生。问题与选项是语义内容
// 本身，直接进 AskCard（与 presenter 设计一致）。
func (s *Server) presenterAskRequested(entry approvalEntry, req agent2.AskUserRequest) {
	questions := make([]presenter.AskQuestion, len(req.Questions))
	for i, q := range req.Questions {
		questions[i] = presenter.AskQuestion{
			Question:    q.Question,
			Options:     q.Options,
			MultiSelect: q.MultiSelect,
		}
	}
	s.applyPresenterEvent(s.presenterApprovalViewID(), presenter.Event{
		Kind: presenter.EventAskRequested,
		At:   entry.CreatedAt,
		Ask: &presenter.AskCard{
			ID:        entry.ID,
			Questions: questions,
			AskedAt:   entry.CreatedAt,
		},
	}, map[string]any{
		entry.ID: map[string]any{
			"expires_at": entry.ExpiresAt.UnixMilli(),
			"background": !s.hasActiveStream(),
		},
	}, true)
}

// presenterApprovalResolved 审批四结局收口。只在 interaction
// handler 的 select 分支调用（单一真相点）：用户决策=批准/拒绝，
// 超时=timed_out，运行中断=取消，与 web/cli 同口径。
func (s *Server) presenterApprovalResolved(id string, status presenter.ApprovalStatus, reason string, remembered bool) {
	s.applyPresenterEvent(s.presenterViewOfApproval(id), presenter.Event{
		Kind:           presenter.EventApprovalResolved,
		ApprovalID:     id,
		ApprovalStatus: status,
		Reason:         reason,
		Remembered:     remembered,
	}, nil, true)
}

// presenterAskResolved 提问收口：回答=answered，超时/中断=取消。
func (s *Server) presenterAskResolved(id string, status presenter.AskStatus, answers map[string]string) {
	s.applyPresenterEvent(s.presenterViewOfApproval(id), presenter.Event{
		Kind:      presenter.EventAskResolved,
		AskID:     id,
		AskStatus: status,
		Answers:   answers,
	}, nil, true)
}

// presenterQueued 排队输入产生（chat 视图）。消息全文与附件走
// contents 侧车，presenter 只带预览引用。
func (s *Server) presenterQueued(item agent2.QueuedInput) {
	if item.ID == "" {
		return
	}
	at := item.CreatedAt
	if at.IsZero() {
		at = time.Now()
	}
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind: presenter.EventInputQueued,
		At:   at,
		Queued: &presenter.QueuedItem{
			ID:       item.ID,
			Mode:     presenter.InputMode(item.Mode),
			Ref:      presenter.Ref{Kind: presenter.RefMessage, ID: item.ID, Preview: item.Message, SizeBytes: int64(len(item.Message))},
			QueuedAt: at,
		},
	}, map[string]any{
		item.ID: map[string]any{
			"message":     item.Message,
			"attachments": item.Attachments,
		},
	}, false)
}

// presenterQueueCleared 用户清空排队：chat 视图内全部等待/
// deferred 项以 cleared 收口（不静默消失，前端据 Patch 摘除）。
func (s *Server) presenterQueueCleared() {
	p := s.presenter()
	p.mu.Lock()
	p.loadLocked(s)
	var ids []string
	for _, q := range p.views[presenterViewChat].Queue {
		if q.Status == presenter.QueuedWaiting || q.Status == presenter.QueuedDeferred {
			ids = append(ids, q.ID)
		}
	}
	p.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind:      presenter.EventInputCleared,
		QueuedIDs: ids,
	}, nil, true)
}

// presenterInjected 排队项被消费注入（steer/inject）。preempt
// 模式的消费由 presenterPreempted 统一标记，避免双重收口。
func (s *Server) presenterInjected(in agent2.QueuedInput) {
	if in.ID == "" || in.Mode == agent2.InputModePreempt {
		return
	}
	how := presenter.ConsumedInjected
	if in.Mode == agent2.InputModeSteer {
		how = presenter.ConsumedSteered
	}
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind:        presenter.EventInputConsumed,
		QueuedID:    in.ID,
		ConsumedHow: how,
	}, nil, false)
}

// presenterPreempted 主人打断：drain 项逐项消费 + 打断态进
// meta（前端据此渲染「已被打断」标记，空正文也有标记）。
func (s *Server) presenterPreempted(data agent2.PreemptEventData) {
	ids := make([]string, 0, len(data.Items))
	for _, it := range data.Items {
		if it.ID != "" {
			ids = append(ids, it.ID)
		}
	}
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind: presenter.EventPreempted,
		Preempt: &presenter.PreemptState{
			Step:              data.Step,
			ConsumedIDs:       ids,
			DiscardedPartial:  data.DiscardedPartial,
			ClearedQueueCount: data.ClearedQueueCount,
		},
	}, nil, false)
}

// presenterQueueDeferred 本轮结束仍未消费的排队项标记 deferred
// 并记录出口原因（绝不静默消失，下一轮续跑）。
func (s *Server) presenterQueueDeferred(data agent2.QueueDeferredEventData) {
	ids := make([]string, 0, len(data.Items))
	for _, in := range data.Items {
		if in.ID != "" {
			ids = append(ids, in.ID)
		}
	}
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind:      presenter.EventQueueDeferred,
		QueuedIDs: ids,
		Reason:    data.Reason,
	}, nil, true)
}

// presenterSteps 步骤树全量清单（core update_steps 出口无 ID，
// presenter 按位置派生稳定 ID 并 diff 出净 Patch）。
func (s *Server) presenterSteps(steps []agent2.TaskStep) {
	nodes := make([]presenter.StepNode, len(steps))
	for i, st := range steps {
		nodes[i] = presenter.StepNode{
			Title:  st.Title,
			Status: presenter.StepStatus(st.Status),
		}
	}
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind:      presenter.EventStepsSnapshot,
		StepNodes: nodes,
	}, nil, false)
}

// presenterRunState 运行阶段同步（phase/step 与 core 同口径）。
func (s *Server) presenterRunState(st agent2.RunStatus) {
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind:    presenter.EventRunState,
		RunID:   st.RunID,
		Phase:   presenter.TurnPhase(st.Phase),
		Step:    st.Step,
		MaxStep: st.MaxStep,
	}, nil, false)
}

// presenterErrorRaised 错误卡产生：人话标题+建议+原始错误引用
// （脱敏详情走 contents 侧车折叠展示），失败必须出声。
func (s *Server) presenterErrorRaised(turnID string, info chatErrorInfo) {
	id := "err_" + turnID
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind: presenter.EventErrorRaised,
		Error: &presenter.ErrorCard{
			ID:         id,
			Category:   presenter.ErrorCategory(info.Category),
			Title:      info.Title,
			Suggestion: info.Suggestion,
			DetailRef:  presenter.Ref{Kind: presenter.RefErrorRaw, ID: id, Preview: info.Detail},
			StatusCode: info.StatusCode,
			Retryable:  info.Category != "canceled",
		},
	}, map[string]any{
		id: map[string]any{"detail": info.Detail},
	}, true)
}

// presenterTurnFinished 聊天轮终局：结局与 core 出口原因同口径；
// 视图内仍待处理的本轮审批由 presenter 以取消结局收口。
func (s *Server) presenterTurnFinished(outcome presenter.TurnOutcome, reason string) {
	s.applyPresenterEvent(presenterViewChat, presenter.Event{
		Kind:    presenter.EventTurnFinished,
		Outcome: outcome,
		Reason:  reason,
	}, nil, true)
}
