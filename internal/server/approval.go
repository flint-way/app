package server

// 审批登记表：confirm / plan / ask_user 三类交互审批的统一登记。
//
// 背景：非聊天运行（自动化/定时/主动唤醒）触发审批时没有活跃 chat
// stream，旧 emitInteractiveEvent 把事件发成 native:confirm 等，
// 前端只监听 chat: 前缀，审批卡永不出现、运行白等到超时被拒。
// 现在无 stream 时统一发 chat: 前缀（与聊天内审批同一队列），
// 并在登记表里记下待审批项：铃铛 needs_approval 据此标记
// （不再借道桌宠 pet 状态——pet 是展示层，且只标 chat 运行，
// 后台 schedule 运行等审批时铃铛毫无提示）。
//
// 过期：payload 带 expires_at（unix 毫秒），前端卡片倒计时；
// 后端超时/运行中断时广播 chat:approval_expired，前端摘卡并
// 提示已按拒绝处理，不再留一张提交必 404 的僵尸卡。

import (
	"sort"
	"time"
)

// 审批种类（approval_expired 事件 kind 字段与前端队列对应）。
const (
	approvalKindConfirm = "confirm"
	approvalKindPlan    = "plan"
	approvalKindAsk     = "ask_user"
)

// 默认审批等待时长（Server 字段为 0 时用；测试可注入短时长）。
const (
	defaultConfirmApprovalTimeout = 2 * time.Minute
	defaultPlanApprovalTimeout    = 3 * time.Minute
	defaultAskApprovalTimeout     = 3 * time.Minute
)

// approvalEntry 一条待审批登记（铃铛标记 + 过期广播用）。
type approvalEntry struct {
	Kind      string
	ID        string
	Title     string
	SessionID string
	CreatedAt time.Time
	ExpiresAt time.Time
}

func (s *Server) confirmApprovalTimeout() time.Duration {
	if s.confirmTimeout > 0 {
		return s.confirmTimeout
	}
	return defaultConfirmApprovalTimeout
}

func (s *Server) planApprovalTimeout() time.Duration {
	if s.planTimeout > 0 {
		return s.planTimeout
	}
	return defaultPlanApprovalTimeout
}

func (s *Server) askApprovalTimeout() time.Duration {
	if s.askTimeout > 0 {
		return s.askTimeout
	}
	return defaultAskApprovalTimeout
}

// registerApproval 登记一条待审批并刷新铃铛（needs_approval 角标）。
func (s *Server) registerApproval(e approvalEntry) {
	s.confirmMu.Lock()
	if s.approvals == nil {
		s.approvals = make(map[string]approvalEntry)
	}
	s.approvals[e.ID] = e
	s.confirmMu.Unlock()
	s.emitBellUpdate()
}

// unregisterApproval 注销登记（提交成功/过期/中断后）；返回是否原本存在。
func (s *Server) unregisterApproval(id string) bool {
	s.confirmMu.Lock()
	_, ok := s.approvals[id]
	if ok {
		delete(s.approvals, id)
	}
	s.confirmMu.Unlock()
	if ok {
		s.emitBellUpdate()
	}
	return ok
}

// pendingApprovals 当前待审批快照（按登记时间升序）。
func (s *Server) pendingApprovals() []approvalEntry {
	s.confirmMu.Lock()
	out := make([]approvalEntry, 0, len(s.approvals))
	for _, e := range s.approvals {
		out = append(out, e)
	}
	s.confirmMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// broadcastApprovalExpired 审批失效广播：前端据 kind+id 摘卡并提示
// 已按拒绝处理。reason: timeout | interrupted。无论有无活跃 stream
// 都走 emitInteractiveEvent 的统一通道（chat: 前缀）。
func (s *Server) broadcastApprovalExpired(e approvalEntry, reason string) {
	payload := map[string]interface{}{
		"kind":       e.Kind,
		"id":         e.ID,
		"title":      e.Title,
		"reason":     reason,
		"expires_at": e.ExpiresAt.UnixMilli(),
	}
	// 带上各类 id 字段名，前端/旧客户端可直接按字段摘卡。
	switch e.Kind {
	case approvalKindConfirm:
		payload["confirm_id"] = e.ID
	case approvalKindPlan:
		payload["plan_id"] = e.ID
	case approvalKindAsk:
		payload["ask_id"] = e.ID
	}
	s.emitInteractiveEvent("approval_expired", payload)
}

// hasActiveStream 当前是否有活跃 chat stream（审批 payload 的
// background 标记用：无 stream = 后台运行触发，前端卡片标注来源）。
func (s *Server) hasActiveStream() bool {
	send, _ := s.currentStreamSink()
	return send != nil
}
