package server

// presenter 接入回归：审批四结局、后台审批不被聊天轮终局误杀、
// 排队/deferred/打断、步骤树 diff、错误卡、快照重启恢复。

import (
	"path/filepath"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/presenter"
)

func newPresenterTestServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{presenterPath: filepath.Join(t.TempDir(), "presenter_snapshot.json")}
	// 捕获 presenter 信封，断言下发通道。
	s.SetEventSink(func(name string, data any) {})
	return s
}

func chatView(t *testing.T, s *Server) presenter.TurnView {
	t.Helper()
	p := s.presenter()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(s)
	return p.views[presenterViewChat].Clone()
}

func bgView(t *testing.T, s *Server) presenter.TurnView {
	t.Helper()
	p := s.presenter()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(s)
	return p.views[presenterViewBackground].Clone()
}

func TestPresenterApprovalFourOutcomes(t *testing.T) {
	s := newPresenterTestServer(t)
	now := time.Now()
	// 无活跃 stream -> background 视图。
	for _, id := range []string{"cfm_1", "cfm_2", "cfm_3", "cfm_4"} {
		entry := approvalEntry{Kind: approvalKindConfirm, ID: id, Title: "write_file", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
		s.presenterConfirmRequested(entry, agent2.ToolCall{ID: "tc", Function: agent2.Function{Name: "write_file", Arguments: `{"path":"a.txt"}`}},
			agent2.PolicyDecision{Tier: agent2.RiskL1Elevated, Reason: "写文件", AllowSessionTrust: true})
	}
	s.presenterApprovalResolved("cfm_1", presenter.ApprovalApproved, "", true)
	s.presenterApprovalResolved("cfm_2", presenter.ApprovalRejected, "不要", false)
	s.presenterApprovalResolved("cfm_3", presenter.ApprovalTimedOut, "审批超时", false)
	s.presenterApprovalResolved("cfm_4", presenter.ApprovalCancelled, "运行已中断", false)

	v := bgView(t, s)
	want := map[string]presenter.ApprovalStatus{
		"cfm_1": presenter.ApprovalApproved,
		"cfm_2": presenter.ApprovalRejected,
		"cfm_3": presenter.ApprovalTimedOut,
		"cfm_4": presenter.ApprovalCancelled,
	}
	if len(v.Approvals) != 4 {
		t.Fatalf("approvals=%d want 4", len(v.Approvals))
	}
	for _, a := range v.Approvals {
		if a.Status != want[a.ID] {
			t.Errorf("%s status=%s want %s", a.ID, a.Status, want[a.ID])
		}
	}
	if len(v.PendingApprovals()) != 0 {
		t.Errorf("pending=%d want 0", len(v.PendingApprovals()))
	}
	// 重复结局幂等：首个结局为准。
	s.presenterApprovalResolved("cfm_1", presenter.ApprovalRejected, "迟到", false)
	if got := bgView(t, s).Approvals[0].Status; got != presenter.ApprovalApproved {
		t.Errorf("duplicate outcome overwrote: %s", got)
	}
}

func TestPresenterChatFinishDoesNotCancelBackgroundApproval(t *testing.T) {
	s := newPresenterTestServer(t)
	now := time.Now()
	entry := approvalEntry{Kind: approvalKindConfirm, ID: "cfm_bg", Title: "run_command", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	s.presenterConfirmRequested(entry, agent2.ToolCall{Function: agent2.Function{Name: "run_command", Arguments: "{}"}},
		agent2.PolicyDecision{Tier: agent2.RiskL2Critical})
	// 聊天轮开始并结束：background 审批必须仍待处理。
	s.startPresenterTurn("sess", "chat_1")
	s.presenterTurnFinished(presenter.OutcomeCompleted, "")
	v := bgView(t, s)
	if len(v.PendingApprovals()) != 1 {
		t.Fatalf("background approval killed by chat finish: %+v", v.Approvals)
	}
	if v.Approvals[0].Rememberable {
		t.Errorf("L2 approval must not be rememberable")
	}
}

func TestPresenterQueueDeferredPreemptStepsError(t *testing.T) {
	s := newPresenterTestServer(t)
	s.startPresenterTurn("sess", "chat_1")
	s.presenterQueued(agent2.QueuedInput{ID: "q1", Mode: agent2.InputModeFollowUp, Message: "排队一"})
	s.presenterQueued(agent2.QueuedInput{ID: "q2", Mode: agent2.InputModePreempt, Message: "打断"})
	if got := len(chatView(t, s).WaitingQueue()); got != 2 {
		t.Fatalf("waiting=%d want 2", got)
	}
	s.presenterPreempted(agent2.PreemptEventData{
		Step: 3, DiscardedPartial: true,
		Items: []agent2.PreemptItem{{ID: "q2", Mode: agent2.InputModePreempt, Message: "打断"}},
	})
	v := chatView(t, s)
	if v.Preempt == nil || !v.Preempt.DiscardedPartial {
		t.Fatalf("preempt state missing: %+v", v.Preempt)
	}
	if got := len(v.WaitingQueue()); got != 1 {
		t.Fatalf("waiting after preempt=%d want 1", got)
	}
	// deferred：未消费项保留并记录出口原因。
	s.presenterQueueDeferred(agent2.QueueDeferredEventData{
		Reason: "model_error",
		Items:  []agent2.QueuedInput{{ID: "q1", Mode: agent2.InputModeFollowUp, Message: "排队一"}},
	})
	v = chatView(t, s)
	if got := len(v.DeferredQueue()); got != 1 || v.DeferredReason != "model_error" {
		t.Fatalf("deferred=%+v reason=%q", v.DeferredQueue(), v.DeferredReason)
	}
	// 新一轮接管 deferred 续跑。
	s.startPresenterTurn("sess", "chat_2")
	if got := len(chatView(t, s).WaitingQueue()); got != 1 {
		t.Fatalf("waiting after new turn=%d want 1", got)
	}
	// 步骤树全量 -> 投影节点（位置派生 ID）。
	s.presenterSteps([]agent2.TaskStep{
		{Title: "调研", Status: "done"},
		{Title: "实现", Status: "in_progress"},
	})
	v = chatView(t, s)
	if len(v.Steps) != 2 || v.Steps[0].Status != presenter.StepDone {
		t.Fatalf("steps=%+v", v.Steps)
	}
	if done, total := v.StepProgress(); done != 1 || total != 2 {
		t.Fatalf("progress=%d/%d want 1/2", done, total)
	}
	// 错误卡：人话标题 + 可重试。
	s.presenterErrorRaised("chat_2", chatErrorInfo{Category: "connection", Title: "连不上模型服务", Suggestion: "检查网络后重试", Detail: "dial tcp refused"})
	v = chatView(t, s)
	if len(v.Errors) != 1 || v.Errors[0].Title != "连不上模型服务" || !v.Errors[0].Retryable {
		t.Fatalf("errors=%+v", v.Errors)
	}
	s.presenterTurnFinished(presenter.OutcomeModelError, "connection")
	if got := chatView(t, s).Outcome; got != presenter.OutcomeModelError {
		t.Fatalf("outcome=%s", got)
	}
}

func TestPresenterSnapshotRestartRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "presenter_snapshot.json")
	s1 := &Server{presenterPath: path}
	now := time.Now()
	entry := approvalEntry{Kind: approvalKindConfirm, ID: "cfm_restart", Title: "delete_file", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	s1.presenterConfirmRequested(entry, agent2.ToolCall{Function: agent2.Function{Name: "delete_file", Arguments: "{}"}},
		agent2.PolicyDecision{Tier: agent2.RiskL2Critical})

	// 模拟重启：新 Server 读同一快照，待处理审批以取消收口。
	s2 := &Server{presenterPath: path}
	v := bgView(t, s2)
	if len(v.Approvals) != 1 {
		t.Fatalf("approvals=%+v", v.Approvals)
	}
	if v.Approvals[0].Status != presenter.ApprovalCancelled {
		t.Fatalf("restart pending approval status=%s want cancelled", v.Approvals[0].Status)
	}
	if len(v.PendingApprovals()) != 0 {
		t.Fatalf("restart must not resurrect pending approval")
	}
}
