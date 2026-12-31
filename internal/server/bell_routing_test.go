package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/flint-way/core/proactive"
)

// TestBellRoutingGlobalOnlyBell 无源全局主动消息（系统 CPU）只进铃铛：
// 不发 proactive:message 进任何对话，带自动分析 prompt，点击开新对话用。
func TestBellRoutingGlobalOnlyBell(t *testing.T) {
	srv := newInteractionTestServer(t)
	// 钉白天时钟：23:00-07:00 免打扰时段投递会被抑制，
	// 不钉时钟则本测试在夜间跑会测不到路由本身。
	srv.proactiveNow = func() time.Time {
		return time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	}
	var events []string
	srv.eventSinkMu.Lock()
	srv.eventSink = func(name string, data any) { events = append(events, name) }
	srv.eventSinkMu.Unlock()

	err := srv.proactiveDeliver(context.Background(), proactive.Delivery{
		ID: "d1", Kind: "event", Title: "Flintway 系统健康预警",
		Body: "CPU 占用 92%", CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e == "proactive:message" {
			t.Fatal("无源全局消息不应发 proactive:message 进对话")
		}
	}
	st := srv.bellState()
	if len(st.Notices) != 1 {
		t.Fatalf("铃铛应有 1 条: %+v", st.Notices)
	}
	n := st.Notices[0]
	if n.SourceConversationID != "" || n.SessionID != "" {
		t.Fatalf("无源消息不应挂会话: %+v", n)
	}
	if !strings.Contains(n.Prompt, "CPU 占用 92%") || !strings.Contains(n.Prompt, "请分析") {
		t.Fatalf("应带自动分析 prompt: %q", n.Prompt)
	}
	if st.Unread != 1 {
		t.Fatalf("unread=%d want 1", st.Unread)
	}
	// 同事件重复投递去重，不重复计数。
	_ = srv.proactiveDeliver(context.Background(), proactive.Delivery{
		ID: "d1", Kind: "event", Title: "Flintway 系统健康预警",
		Body: "CPU 占用 92%", CreatedAt: time.Now(),
	})
	if st2 := srv.bellState(); len(st2.Notices) != 1 || st2.Unread != 1 {
		t.Fatalf("去重失败: %+v unread=%d", st2.Notices, st2.Unread)
	}
}

// TestBellRoutingSourcedDualDeliver 有源主动消息双投：铃铛 + 对应对话
// （proactive:message 带 source_conversation_id），读状态单条计数。
func TestBellRoutingSourcedDualDeliver(t *testing.T) {
	srv := newInteractionTestServer(t)
	// 同上钉白天时钟：夜间免打扰会抑制 proactive:message 双投。
	srv.proactiveNow = func() time.Time {
		return time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	}
	var payload map[string]any
	srv.eventSinkMu.Lock()
	srv.eventSink = func(name string, data any) {
		if name == "proactive:message" {
			payload, _ = data.(map[string]any)
		}
	}
	srv.eventSinkMu.Unlock()

	err := srv.proactiveDeliver(context.Background(), proactive.Delivery{
		ID: "d2", Kind: "event", Title: "任务有进展", Body: "已完成一半",
		CreatedAt: time.Now(), Metadata: map[string]string{"session_id": "sess-9"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload == nil || payload["source_conversation_id"] != "sess-9" {
		t.Fatalf("有源应发 proactive:message 带源对话: %v", payload)
	}
	st := srv.bellState()
	if len(st.Notices) != 1 || st.Notices[0].SourceConversationID != "sess-9" {
		t.Fatalf("铃铛应有有源条目: %+v", st.Notices)
	}
	if payload["notice_id"] != st.Notices[0].ID {
		t.Fatalf("双投应同一 notice id: %v vs %s", payload["notice_id"], st.Notices[0].ID)
	}
}

// TestBellRunningSummary 运行任务带审核摘要/可取消；等审批计入角标。
func TestBellRunningSummary(t *testing.T) {
	srv := newInteractionTestServer(t)
	unregister := srv.registerBellRun(BellRunning{
		ID: "chat_1", Title: "整理下载文件夹", Kind: "chat", SessionID: "sess-1",
	}, func() bool { return true })
	defer unregister()
	st := srv.bellState()
	if len(st.Running) != 1 || st.Running[0].Summary == "" || !st.Running[0].Cancellable {
		t.Fatalf("运行任务应带摘要与可取消: %+v", st.Running)
	}
	// needs_approval 来自审批登记表（approval.go），不再借道 pet 状态
	now := time.Now()
	srv.registerApproval(approvalEntry{
		Kind: approvalKindConfirm, ID: "cfm_bell", Title: "delete_file",
		SessionID: "sess-1", CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	})
	defer srv.unregisterApproval("cfm_bell")
	st = srv.bellState()
	if !st.Running[0].NeedsApproval || st.Unread != 1 || st.PendingApprovals != 1 {
		t.Fatalf("等审批应标记并计角标: %+v unread=%d", st.Running[0], st.Unread)
	}
}
