package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

// captureWailsEvents 收集 SetEventSink 的全部 Wails 事件。
type capturedEvent struct {
	name string
	data any
}

func captureWailsEvents(srv *Server) func() []capturedEvent {
	var mu sync.Mutex
	var events []capturedEvent
	srv.SetEventSink(func(name string, data any) {
		mu.Lock()
		events = append(events, capturedEvent{name: name, data: data})
		mu.Unlock()
	})
	return func() []capturedEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedEvent(nil), events...)
	}
}

func findEvent(events []capturedEvent, name string) (map[string]interface{}, bool) {
	for _, e := range events {
		if e.name == name {
			if m, ok := e.data.(map[string]interface{}); ok {
				return m, true
			}
			return nil, true
		}
	}
	return nil, false
}

func waitForEvent(t *testing.T, get func() []capturedEvent, name string) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if m, ok := findEvent(get(), name); ok {
			return m
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("未收到事件 %s，已收到: %v", name, get())
	return nil
}

func testToolCall(name string) agent2.ToolCall {
	var call agent2.ToolCall
	call.ID = "call_1"
	call.Function.Name = name
	call.Function.Arguments = `{"path":"/tmp/x"}`
	return call
}

// 非聊天运行（无活跃 stream）审批必须发 chat:confirm（前端同一队列），
// 带 expires_at + background 标记，铃铛 schedule 运行标 needs_approval；
// 提交后登记表清空、铃铛标记消失。
func TestBackgroundApprovalEmitsChatPrefixAndBellMark(t *testing.T) {
	srv := newInteractionTestServer(t)
	get := captureWailsEvents(srv)
	unregister := srv.registerBellRun(BellRunning{
		ID: "schedule_1", Title: "每日整理", Kind: "schedule",
	}, func() bool { return true })
	defer unregister()

	handler := srv.newInteractionHandler()
	type result struct {
		approved bool
		reason   string
	}
	done := make(chan result, 1)
	go func() {
		ok, reason := handler.ConfirmTool(context.Background(), testToolCall("delete_file"))
		done <- result{ok, reason}
	}()

	payload := waitForEvent(t, get, "chat:confirm")
	if _, bad := findEvent(get(), "native:confirm"); bad {
		t.Fatal("后台审批不应再发 native:confirm（前端无监听）")
	}
	cid, _ := payload["confirm_id"].(string)
	if cid == "" {
		t.Fatalf("chat:confirm 缺 confirm_id: %v", payload)
	}
	if bg, _ := payload["background"].(bool); !bg {
		t.Fatalf("无 stream 审批应标 background=true: %v", payload)
	}
	if exp, _ := payload["expires_at"].(int64); exp <= time.Now().UnixMilli() {
		t.Fatalf("expires_at 应为未来 unix 毫秒: %v", payload["expires_at"])
	}

	st := srv.bellState()
	if st.PendingApprovals != 1 || st.Unread < 1 {
		t.Fatalf("铃铛应计待审批角标: %+v", st)
	}
	marked := false
	for _, r := range st.Running {
		if r.ID == "schedule_1" && r.NeedsApproval && r.Status == "waiting_approval" {
			marked = true
		}
	}
	if !marked {
		t.Fatalf("schedule 运行应标 needs_approval: %+v", st.Running)
	}

	code, _ := postJSON(t, srv.Handler(), "/api/confirm", map[string]any{
		"confirm_id": cid, "approved": true,
	})
	if code != http.StatusOK {
		t.Fatalf("提交审批应 200，got %d", code)
	}
	select {
	case res := <-done:
		if !res.approved {
			t.Fatalf("应批准通过: %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("审批提交后运行未唤醒")
	}
	if pending := srv.pendingApprovals(); len(pending) != 0 {
		t.Fatalf("提交后登记表应清空: %v", pending)
	}
	st = srv.bellState()
	if st.PendingApprovals != 0 {
		t.Fatalf("提交后铃铛待审批应清零: %+v", st)
	}
	for _, r := range st.Running {
		if r.NeedsApproval {
			t.Fatalf("提交后不应再标 needs_approval: %+v", r)
		}
	}
}

// 审批超时：后端广播 chat:approval_expired（前端摘卡），登记表清空，
// 之后提交返回 404（前端据此不恢复卡片）。
func TestApprovalExpiryBroadcastsExpired(t *testing.T) {
	srv := newInteractionTestServer(t)
	srv.confirmTimeout = 60 * time.Millisecond
	get := captureWailsEvents(srv)

	handler := srv.newInteractionHandler()
	ok, reason := handler.ConfirmTool(context.Background(), testToolCall("delete_file"))
	if ok || !strings.Contains(reason, "超时") {
		t.Fatalf("超时应拒绝: ok=%v reason=%q", ok, reason)
	}
	payload := waitForEvent(t, get, "chat:approval_expired")
	if payload["kind"] != "confirm" || payload["reason"] != "timeout" {
		t.Fatalf("expired 载荷应 kind=confirm reason=timeout: %v", payload)
	}
	cid, _ := payload["confirm_id"].(string)
	if cid == "" || payload["id"] != cid {
		t.Fatalf("expired 应带 confirm_id/id: %v", payload)
	}
	if pending := srv.pendingApprovals(); len(pending) != 0 {
		t.Fatalf("超时后登记表应清空: %v", pending)
	}
	code, _ := postJSON(t, srv.Handler(), "/api/confirm", map[string]any{
		"confirm_id": cid, "approved": true,
	})
	if code != http.StatusNotFound {
		t.Fatalf("过期后提交应 404，got %d", code)
	}
}

// ask_user / plan 后台同样走 chat: 前缀 + 过期广播。
func TestAskAndPlanBackgroundExpiry(t *testing.T) {
	srv := newInteractionTestServer(t)
	srv.askTimeout = 60 * time.Millisecond
	srv.planTimeout = 60 * time.Millisecond
	get := captureWailsEvents(srv)
	handler := srv.newInteractionHandler()

	_, err := handler.AskUser(context.Background(), agent2.AskUserRequest{
		Questions: []agent2.UserQuestion{{Question: "选哪个？", Options: []string{"A", "B"}}},
	})
	if err == nil {
		t.Fatal("ask 超时应报错")
	}
	askPayload := waitForEvent(t, get, "chat:ask_user")
	if askPayload["ask_id"] == "" || askPayload["expires_at"] == nil {
		t.Fatalf("chat:ask_user 应带 ask_id/expires_at: %v", askPayload)
	}

	ok, _ := handler.ApprovePlan(context.Background(), "计划正文")
	if ok {
		t.Fatal("plan 超时应打回")
	}
	planPayload := waitForEvent(t, get, "chat:plan")
	if planPayload["plan_id"] == "" || planPayload["expires_at"] == nil {
		t.Fatalf("chat:plan 应带 plan_id/expires_at: %v", planPayload)
	}

	kinds := map[string]bool{}
	for _, e := range get() {
		if e.name != "chat:approval_expired" {
			continue
		}
		if m, isMap := e.data.(map[string]interface{}); isMap {
			kinds[m["kind"].(string)] = true
		}
	}
	if !kinds["ask_user"] || !kinds["plan"] {
		t.Fatalf("ask/plan 超时都应广播 expired: %v", kinds)
	}
	if pending := srv.pendingApprovals(); len(pending) != 0 {
		t.Fatalf("登记表应清空: %v", pending)
	}
}

// 铃铛 needs_approval 只认登记表，不借道 pet 状态；无运行条目时
// 合成审批条目保证铃铛仍提示。
func TestBellNeedsApprovalFromRegistryNotPet(t *testing.T) {
	srv := newInteractionTestServer(t)
	unregister := srv.registerBellRun(BellRunning{
		ID: "chat_1", Title: "整理文件", Kind: "chat", SessionID: "sess-1",
	}, func() bool { return true })
	defer unregister()

	srv.petMu.Lock()
	srv.petState.State = "waiting_approval"
	srv.petMu.Unlock()
	st := srv.bellState()
	if st.Running[0].NeedsApproval || st.PendingApprovals != 0 {
		t.Fatalf("pet 状态不应再驱动 needs_approval: %+v", st)
	}

	now := time.Now()
	srv.registerApproval(approvalEntry{
		Kind: approvalKindConfirm, ID: "cfm_x", Title: "delete_file",
		SessionID: "sess-1", CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	})
	st = srv.bellState()
	if !st.Running[0].NeedsApproval || st.PendingApprovals != 1 || st.Unread != 1 {
		t.Fatalf("登记表应驱动标记与角标: %+v", st)
	}
	srv.unregisterApproval("cfm_x")

	// 无运行条目：合成 approval 条目
	unregister()
	srv.registerApproval(approvalEntry{
		Kind: approvalKindAsk, ID: "ask_x", Title: "选哪个？",
		SessionID: "sess-2", CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	})
	defer srv.unregisterApproval("ask_x")
	st = srv.bellState()
	found := false
	for _, r := range st.Running {
		if r.Kind == "approval" && r.NeedsApproval && r.SessionID == "sess-2" {
			found = true
		}
	}
	if !found {
		t.Fatalf("无运行条目时应合成审批条目: %+v", st.Running)
	}
}

// 有活跃 stream 时仍走 stream 通道（不重复发 Wails chat: 事件）。
func TestEmitInteractiveEventWithActiveStream(t *testing.T) {
	srv := newInteractionTestServer(t)
	get := captureWailsEvents(srv)
	var streamEvents []string
	id := srv.bindActiveStream(context.Background(), func(name string, payload interface{}) {
		streamEvents = append(streamEvents, name)
	})
	defer srv.unbindActiveStream(id)

	srv.emitInteractiveEvent("confirm", map[string]interface{}{"confirm_id": "cfm_1"})
	if len(streamEvents) != 1 || streamEvents[0] != "confirm" {
		t.Fatalf("有 stream 应走 stream: %v", streamEvents)
	}
	if _, dup := findEvent(get(), "chat:confirm"); dup {
		t.Fatal("有 stream 时不应再发 Wails chat:confirm（双投）")
	}
}

// CallAPI 错误带 HTTP 状态前缀，前端据此区分 404。
func TestCallAPIErrorCarriesStatus(t *testing.T) {
	srv := newInteractionTestServer(t)
	bridge := NewWailsBridge(srv, NoopHost{})
	_, err := bridge.CallAPI("POST", "/api/confirm", `{"confirm_id":"missing","approved":true}`)
	if err == nil || !strings.HasPrefix(err.Error(), "HTTP 404: ") {
		t.Fatalf("CallAPI 404 应带状态前缀: %v", err)
	}
}
