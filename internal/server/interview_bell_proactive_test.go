package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/proactive"
)

// newInteractionTestServer 构造隔离配置目录的测试 Server（无模型配置，
// interview 无模型时 assess 降级 direct、start 报错，除非注入 completerOverride）。
func newInteractionTestServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ag := agent2.NewAgent()
	srv := New(ag, "desktop")
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	srv.interviewPath = filepath.Join(dir, "interviews.json")
	srv.bellPath = filepath.Join(dir, "bell_notices.json")
	srv.appStatePath = filepath.Join(dir, "app_state.json")
	srv.personalDir = dir
	srv.petStatePath = filepath.Join(dir, "pet_state.json")
	return srv
}

func postJSON(t *testing.T, h http.Handler, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("POST %s: 响应非 JSON (%d): %s", path, rec.Code, rec.Body.String())
	}
	return rec.Code, out
}

// TestInterviewModelFlow 强制访谈（旧 /start）全流程：问题与计划都由
// 模型动态生成，会话持久化后可中断续问；无模型时报错而非模板题库。
func TestInterviewModelFlow(t *testing.T) {
	srv := newInteractionTestServer(t)
	comp := &seqCompleter{outs: []string{
		`{"points":[
		 {"id":"who","question":"记账工具记谁的账？","why":"决定分账","importance":20,"options":[{"id":"personal","label":"个人"},{"id":"shared","label":"多人分账"}],"default":"personal"},
		 {"id":"storage","question":"账目放本地还是同步？","why":"决定存储","importance":10,"options":[{"id":"local","label":"本地"},{"id":"sync","label":"同步"}],"default":"local"}]}`,
		planJSON, planJSON,
	}}
	srv.completerOverride = comp
	h := srv.Handler()

	code, resp := postJSON(t, h, "/api/interview/start", map[string]any{
		"goal": "帮我做个记账工具", "session_id": "sess-1",
	})
	if code != http.StatusOK || resp["stage"] != "questioning" {
		t.Fatalf("start code=%d resp=%v", code, resp)
	}
	q, _ := resp["question"].(map[string]any)
	if q == nil || q["decision_id"] != "who" {
		t.Fatalf("首问应为模型产出的 who: %v", resp)
	}
	ivID, _ := resp["interview_id"].(string)
	if ivID == "" {
		t.Fatal("缺 interview_id")
	}

	// 回答一题后模拟中断：新 service 从同一持久化文件恢复续问。
	code, resp = postJSON(t, h, "/api/interview/answer", map[string]any{
		"interview_id": ivID, "decision_id": "who", "value": "personal",
	})
	if code != http.StatusOK || resp["stage"] != "questioning" {
		t.Fatalf("answer code=%d resp=%v", code, resp)
	}
	srv.interviewMu.Lock()
	srv.interviewSvc = nil // 强制从文件重载
	srv.interviewMu.Unlock()

	// 逃生口直接出模型计划。
	code, resp = postJSON(t, h, "/api/interview/just-do-it", map[string]any{
		"interview_id": ivID,
	})
	if code != http.StatusOK || resp["stage"] != "confirming" {
		t.Fatalf("just-do-it code=%d resp=%v", code, resp)
	}
	if resp["plan"] == nil || resp["sheet"] == nil {
		t.Fatalf("confirming 应带 sheet+plan: %v", resp)
	}

	// 否决 + feedback 重规划，仍回 confirming。
	code, resp = postJSON(t, h, "/api/interview/confirm", map[string]any{
		"interview_id": ivID, "approved": false, "feedback": "步骤再细一点",
	})
	if code != http.StatusOK || resp["stage"] != "confirming" {
		t.Fatalf("reject code=%d resp=%v", code, resp)
	}

	// 确认 -> ready + execution_prompt。
	code, resp = postJSON(t, h, "/api/interview/confirm", map[string]any{
		"interview_id": ivID, "approved": true,
	})
	if code != http.StatusOK || resp["stage"] != "ready" {
		t.Fatalf("confirm code=%d resp=%v", code, resp)
	}
	prompt, _ := resp["execution_prompt"].(string)
	if !strings.Contains(prompt, "记账工具") || !strings.Contains(prompt, "实施计划") {
		t.Fatalf("execution_prompt 应含目标与计划: %q", prompt)
	}

	// 错误映射：不存在 404，阶段冲突 409，空 goal 400。
	if code, _ := postJSON(t, h, "/api/interview/answer", map[string]any{
		"interview_id": "nope", "decision_id": "who", "value": "x",
	}); code != http.StatusNotFound {
		t.Fatalf("不存在会话应 404, got %d", code)
	}
	if code, _ := postJSON(t, h, "/api/interview/answer", map[string]any{
		"interview_id": ivID, "decision_id": "storage", "value": "x",
	}); code != http.StatusConflict {
		t.Fatalf("ready 后 answer 应 409, got %d", code)
	}
	if code, _ := postJSON(t, h, "/api/interview/start", map[string]any{
		"goal": "  ",
	}); code != http.StatusBadRequest {
		t.Fatalf("空 goal 应 400, got %d", code)
	}

	// 无模型强制访谈：报错，不产出模板问题。
	srv.completerOverride = nil
	if code, resp := postJSON(t, h, "/api/interview/start", map[string]any{
		"goal": "帮我做个记账工具",
	}); code == http.StatusOK || resp["question"] != nil {
		t.Fatalf("无模型 start 应报错且无模板问题: code=%d resp=%v", code, resp)
	}
}

// TestBellNoticesAndRunning 铃铛形态、已读、裁剪与运行取消。
func TestBellNoticesAndRunning(t *testing.T) {
	srv := newInteractionTestServer(t)
	h := srv.Handler()

	n1 := srv.addNotice("task_done", "后台任务已完成", "make build", "sess-1")
	srv.addNotice("proactive", "主动提醒", "记得喝水", "sess-1")

	req := httptest.NewRequest(http.MethodGet, "/api/bell", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bell code=%d", rec.Code)
	}
	var state BellState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Unread != 2 || len(state.Notices) != 2 {
		t.Fatalf("unread=%d notices=%d, want 2/2", state.Unread, len(state.Notices))
	}
	if state.Notices[0].Kind != "proactive" {
		t.Fatalf("notices 应新->旧: %+v", state.Notices)
	}

	// 按 ids 已读。
	code, resp := postJSON(t, h, "/api/bell/notices/read", map[string]any{
		"ids": []string{n1.ID},
	})
	if code != http.StatusOK || resp["unread"] != float64(1) {
		t.Fatalf("read ids code=%d resp=%v", code, resp)
	}
	// 全部已读。
	code, resp = postJSON(t, h, "/api/bell/notices/read", map[string]any{"all": true})
	if code != http.StatusOK || resp["unread"] != float64(0) {
		t.Fatalf("read all code=%d resp=%v", code, resp)
	}

	// 上限裁剪：塞满 200 后再加一条仍为 200 且最新在前。
	b := srv.bell()
	b.mu.Lock()
	b.loadLocked(srv)
	for len(b.notices) < bellMaxNotices {
		b.notices = append(b.notices, BellNotice{ID: fmt.Sprintf("fill-%d", len(b.notices))})
	}
	b.mu.Unlock()
	srv.addNotice("task_done", "最新一条", "", "")
	if got := srv.bellState(); len(got.Notices) != bellMaxNotices || got.Notices[0].Title != "最新一条" {
		t.Fatalf("裁剪后 notices=%d first=%q", len(got.Notices), got.Notices[0].Title)
	}

	// 运行登记 + 铃铛取消。
	cancelled := false
	unregister := srv.registerBellRun(BellRunning{
		ID: "chat_test", Title: "写周报", Kind: "chat", SessionID: "sess-1",
	}, func() bool { cancelled = true; return true })
	defer unregister()
	found := false
	for _, r := range srv.bellState().Running {
		if r.ID == "chat_test" && r.Kind == "chat" && r.Status == "running" {
			found = true
		}
	}
	if !found {
		t.Fatal("running 应含登记的 chat 任务")
	}
	code, _ = postJSON(t, h, "/api/bell/tasks/chat_test/cancel", map[string]any{})
	if code != http.StatusOK || !cancelled {
		t.Fatalf("cancel code=%d cancelled=%v", code, cancelled)
	}
	if code, _ := postJSON(t, h, "/api/bell/tasks/不存在/cancel", map[string]any{}); code != http.StatusNotFound {
		t.Fatalf("取消不存在任务应 404, got %d", code)
	}
}

// TestProactiveGateDecision 门控：免打扰 23-7、去重、最小间隔、空抑制。
func TestProactiveGateDecision(t *testing.T) {
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	night := time.Date(2026, 12, 28, 23, 30, 0, 0, time.Local)
	early := time.Date(2026, 12, 28, 6, 59, 0, 0, time.Local)

	mk := func(kind, output string, now time.Time, history []proactive.Delivery) proactive.Candidate {
		return proactive.Candidate{
			Wakeup:  proactive.Wakeup{Kind: kind, Reason: "测试"},
			Output:  output,
			Now:     now,
			History: history,
		}
	}

	if d := proactiveGateDecision(mk("manual", "有事", day, nil)); !d.Allow {
		t.Fatalf("白天无历史应放行: %+v", d)
	}
	if d := proactiveGateDecision(mk("manual", "有事", night, nil)); d.Allow || d.Code != "quiet_hours" {
		t.Fatalf("23:30 应免打扰抑制: %+v", d)
	}
	if d := proactiveGateDecision(mk("task_done", "任务完成", early, nil)); d.Allow || d.Code != "quiet_hours" {
		t.Fatalf("task_done 凌晨也应免打扰: %+v", d)
	}
	if d := proactiveGateDecision(mk("manual", "  ", day, nil)); d.Allow || d.Code != "empty" {
		t.Fatalf("空输出应抑制: %+v", d)
	}

	history := []proactive.Delivery{{
		Body: "有事", Hash: proactive.ContentHash("有事"), CreatedAt: day.Add(-time.Hour),
	}}
	if d := proactiveGateDecision(mk("manual", "有事", day, history)); d.Allow || d.Code != "duplicate" {
		t.Fatalf("24h 内同内容应去重: %+v", d)
	}

	recent := []proactive.Delivery{{
		Body: "上一条", Hash: proactive.ContentHash("上一条"), CreatedAt: day.Add(-5 * time.Minute),
	}}
	if d := proactiveGateDecision(mk("manual", "新内容", day, recent)); d.Allow || d.Code != "min_interval" {
		t.Fatalf("最小间隔内应抑制: %+v", d)
	}
	if d := proactiveGateDecision(mk("task_done", "任务完成", day, recent)); !d.Allow {
		t.Fatalf("task_done 应豁免最小间隔: %+v", d)
	}
}

type recordingHost struct {
	mu    sync.Mutex
	calls []string
}

func (h *recordingHost) Available() bool { return true }
func (h *recordingHost) Call(action string, args map[string]any) (map[string]any, error) {
	h.mu.Lock()
	h.calls = append(h.calls, action)
	h.mu.Unlock()
	return map[string]any{"ok": true}, nil
}
func (h *recordingHost) has(action string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.calls {
		if c == action {
			return true
		}
	}
	return false
}

// TestProactiveEngineDelivery Engine 全链路：触发 -> 门控 -> toast/事件/
// 铃铛/桌宠；同内容二次触发被去重。
func TestProactiveEngineDelivery(t *testing.T) {
	srv := newInteractionTestServer(t)
	// 固定白天时钟，避开免打扰。
	srv.proactiveNow = func() time.Time {
		return time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	}
	host := &recordingHost{}
	srv.host.Store(hostBox{h: host})

	var evMu sync.Mutex
	events := map[string]any{}
	srv.SetEventSink(func(name string, data any) {
		evMu.Lock()
		events[name] = data
		evMu.Unlock()
	})

	if !srv.TriggerProactive("manual", "测试提醒", "", "记得提交周报", "周报提醒", "sess-9") {
		t.Fatal("TriggerProactive 应入队成功")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if srv.bellState().Unread >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("proactive 投递未在 3s 内写入铃铛")
		}
		time.Sleep(20 * time.Millisecond)
	}
	state := srv.bellState()
	if state.Notices[0].Kind != "proactive" || state.Notices[0].Title != "周报提醒" {
		t.Fatalf("铃铛 notice 不符: %+v", state.Notices[0])
	}
	if !host.has("notify.send") || !host.has("tray.status") {
		t.Fatalf("应调用 notify.send + tray.status, calls=%v", host.calls)
	}
	evMu.Lock()
	msg, _ := events["proactive:message"].(map[string]any)
	pet, _ := events["pet:state"].(PetState)
	evMu.Unlock()
	if msg == nil || msg["title"] != "周报提醒" || msg["session_id"] != "sess-9" || msg["created_at"] == nil {
		t.Fatalf("proactive:message 事件不符: %v", msg)
	}
	if pet.ActionSessionID != "sess-9" || pet.ActionKind != "proactive" || pet.Bubble == "" {
		t.Fatalf("桌宠气泡应带 action: %+v", pet)
	}

	// 同内容再触发：去重/最小间隔抑制，铃铛不新增。
	srv.TriggerProactive("manual", "测试提醒", "", "记得提交周报", "周报提醒", "sess-9")
	time.Sleep(400 * time.Millisecond)
	if got := len(srv.bellState().Notices); got != 1 {
		t.Fatalf("重复内容应被门控抑制, notices=%d", got)
	}
}

// TestPetOpenAndChatStop 桌宠打开跳对话 + chat 停止真中断。
func TestPetOpenAndChatStop(t *testing.T) {
	srv := newInteractionTestServer(t)
	host := &recordingHost{}
	srv.host.Store(hostBox{h: host})
	var evMu sync.Mutex
	var nav map[string]any
	srv.SetEventSink(func(name string, data any) {
		if name == "app:navigate" {
			evMu.Lock()
			nav, _ = data.(map[string]any)
			evMu.Unlock()
		}
	})

	code, resp := postJSON(t, srv.Handler(), "/api/pet/open", map[string]any{
		"session_id": "sess-7", "kind": "proactive",
	})
	if code != http.StatusOK || resp["ok"] != true {
		t.Fatalf("pet/open code=%d resp=%v", code, resp)
	}
	if !host.has("window.showMain") {
		t.Fatal("pet/open 应调用 host window.showMain")
	}
	evMu.Lock()
	defer evMu.Unlock()
	if nav == nil || nav["session_id"] != "sess-7" || nav["kind"] != "proactive" {
		t.Fatalf("app:navigate 事件不符: %v", nav)
	}

	// chat 停止：登记的 cancel 被调用；无运行登记时幂等 false。
	ctx, cancel := context.WithCancel(context.Background())
	srv.chatRunMu.Lock()
	srv.chatRunID = "chat_test"
	srv.chatRunCancel = cancel
	srv.chatRunMu.Unlock()
	code, resp = postJSON(t, srv.Handler(), "/api/chat/stop", map[string]any{})
	if code != http.StatusOK || resp["stopped"] != true {
		t.Fatalf("chat/stop code=%d resp=%v", code, resp)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("chat/stop 应取消运行 ctx")
	}
	srv.chatRunMu.Lock()
	srv.chatRunCancel = nil
	srv.chatRunMu.Unlock()
	if srv.StopChatRun("再次停止") {
		t.Fatal("无运行登记时 StopChatRun 应返回 false")
	}
}
