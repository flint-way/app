package server

// P1 组1 回归测试：铃铛取消防误杀、runMu 有界等待+切模型排队、
// 反问 decision_id 幂等、提醒去重建会话、quiet 气泡门控、
// 源对话删除降级、跨窗口 chat 守卫。

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flint-way/core/proactive"
)

// 1) 铃铛取消误杀：Interrupt 必须校验 runID，目标已结束/已切换
// 或还在排队时绝不中断当前运行，并给出明确原因。
func TestP1BellCancelDoesNotKillOtherRun(t *testing.T) {
	srv := newInteractionTestServer(t)
	var interrupts atomic.Int32
	srv.interruptFn = func(string) bool {
		interrupts.Add(1)
		return true
	}

	// 当前 active 是 run_B，取消 run_A 不得 Interrupt。
	srv.setActiveRun("run_B")
	if srv.interruptRun("run_A", "铃铛取消") {
		t.Fatal("runID 不匹配时 interruptRun 应返回 false")
	}
	if interrupts.Load() != 0 {
		t.Fatal("runID 不匹配时不得调用 Interrupt（误杀另一 run）")
	}
	if !srv.interruptRun("run_B", "铃铛取消") || interrupts.Load() != 1 {
		t.Fatal("runID 匹配时应 Interrupt 一次")
	}
	srv.clearActiveRun("run_B")

	// chat 定向停止：登记的是 chat_2，取消 chat_1 不得动 chat_2。
	ctx2, cancel2 := context.WithCancel(context.Background())
	srv.chatRunMu.Lock()
	srv.chatRunID = "chat_2"
	srv.chatRunCancel = cancel2
	srv.chatRunCtx = ctx2
	srv.chatRunMu.Unlock()
	if srv.StopChatRunID("chat_1", "铃铛取消") {
		t.Fatal("chatRunID 不匹配时 StopChatRunID 应返回 false")
	}
	select {
	case <-ctx2.Done():
		t.Fatal("误杀：chat_2 的 ctx 被旧取消闭包取消了")
	default:
	}
	// chat_2 还在排队（active 是定时任务）：只取消自己 ctx，
	// 不 Interrupt 正在跑的定时任务。
	srv.setActiveRun("schedule_X")
	if !srv.StopChatRunID("chat_2", "铃铛取消") {
		t.Fatal("定向停止 chat_2 应成功")
	}
	select {
	case <-ctx2.Done():
	default:
		t.Fatal("chat_2 ctx 应被取消")
	}
	if interrupts.Load() != 1 {
		t.Fatalf("排队 chat 取消不得 Interrupt 当前定时任务，interrupts=%d", interrupts.Load())
	}
	srv.clearActiveRun("schedule_X")

	// 铃铛条目已结束（cancel 闭包返回 false）：明确原因不误杀。
	unregister := srv.registerBellRun(BellRunning{
		ID: "schedule_done", Title: "已结束任务", Kind: "schedule",
	}, func() bool { return false })
	defer unregister()
	ok, reason := srv.cancelBellRun("schedule_done")
	if ok || !strings.Contains(reason, "未取消当前运行") {
		t.Fatalf("已结束任务取消应失败并说明未误杀: ok=%v reason=%q", ok, reason)
	}
	code, resp := postJSON(t, srv.Handler(), "/api/bell/tasks/schedule_done/cancel", map[string]any{})
	if code != http.StatusNotFound || !strings.Contains(resp["error"].(string), "未取消当前运行") {
		t.Fatalf("铃铛取消失败应 404+人话提示: code=%d resp=%v", code, resp)
	}

	// runAgent 真正执行时登记 active runID，结束后清除。
	_, err := srv.runAgent(withRunID(context.Background(), "chat_9"), "hi",
		func() (string, error) {
			if got := srv.activeRun(); got != "chat_9" {
				t.Errorf("runAgent 内 activeRun=%q want chat_9", got)
			}
			return "ok", nil
		})
	if err != nil {
		t.Fatalf("runAgent err=%v", err)
	}
	if got := srv.activeRun(); got != "" {
		t.Fatalf("run 结束后 activeRun 应清除，got %q", got)
	}
}

// 2) runMu 阻塞：长 run 进行中新建/删除/切换会话有界等待后
// 409 明确反馈；切模型排队 pending，run 结束后自动应用。
func TestP1SessionOpsBusyFeedbackAndModelQueue(t *testing.T) {
	srv := newInteractionTestServer(t)
	if err := srv.agent.EnableMemorySupport(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv.sessMetaFile = filepath.Join(t.TempDir(), "sessions_meta.json")
	srv.agentOpWaitTimeout = 60 * time.Millisecond
	srv.agent.Model = "m-old"
	h := srv.Handler()

	// 模拟长 run 持有 agentRunMu。
	srv.agentRunMu.Lock()
	start := time.Now()
	code, resp := postJSON(t, h, "/api/sessions", map[string]any{"title": "新对话"})
	if code != http.StatusConflict || resp["busy"] != true {
		t.Fatalf("长 run 中新建会话应 409 busy: code=%d resp=%v", code, resp)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("新建会话被长 run 阻塞 %v，应有界等待快速反馈", elapsed)
	}
	code, resp = postJSON(t, h, "/api/sessions/switch", map[string]any{"id": "whatever"})
	if code != http.StatusConflict || resp["busy"] != true {
		t.Fatalf("长 run 中切换会话应 409 busy: code=%d resp=%v", code, resp)
	}
	// 切模型不阻塞：排队 pending，当前模型不变。
	code, resp = postJSON(t, h, "/api/models", map[string]any{"model": "m-queued"})
	if code != http.StatusOK || resp["pending"] != true || resp["pending_model"] != "m-queued" {
		t.Fatalf("长 run 中切模型应排队: code=%d resp=%v", code, resp)
	}
	if srv.agent.Model != "m-old" {
		t.Fatalf("排队期间当前模型不应变，got %q", srv.agent.Model)
	}
	srv.agentRunMu.Unlock()

	// run 结束（下一轮 runAgent 收尾）自动应用排队模型。
	if _, err := srv.runAgent(context.Background(), "hi", func() (string, error) {
		return "ok", nil
	}); err != nil {
		t.Fatal(err)
	}
	if srv.agent.Model != "m-queued" {
		t.Fatalf("run 结束后排队模型应生效，got %q", srv.agent.Model)
	}
	if srv.pendingModelName() != "" {
		t.Fatal("pending 模型应用后应清除")
	}

	// 无 run 时新建会话恢复正常。
	code, resp = postJSON(t, h, "/api/sessions", map[string]any{"title": "新对话"})
	if code != http.StatusOK || resp["id"] == "" {
		t.Fatalf("空闲时新建会话应成功: code=%d resp=%v", code, resp)
	}
}

// 4) 反问 answer decision_id：重复提交同题同值幂等、异值/答错题
// 409 不落题、缺 decision_id 400。
func TestP1InterviewAnswerDecisionIDIdempotent(t *testing.T) {
	srv := newInteractionTestServer(t)
	srv.completerOverride = &seqCompleter{outs: []string{
		`{"points":[
		 {"id":"who","question":"记谁的账？","why":"决定分账","importance":20,"options":[{"id":"personal","label":"个人"},{"id":"shared","label":"多人"}],"default":"personal"},
		 {"id":"storage","question":"放本地还是同步？","why":"决定存储","importance":10,"options":[{"id":"local","label":"本地"},{"id":"sync","label":"同步"}],"default":"local"}]}`,
		planJSON, planJSON,
	}}
	h := srv.Handler()
	code, resp := postJSON(t, h, "/api/interview/start", map[string]any{"goal": "记账工具"})
	if code != http.StatusOK {
		t.Fatalf("start code=%d resp=%v", code, resp)
	}
	ivID := resp["interview_id"].(string)

	answer := func(decisionID, value string) (int, map[string]any) {
		return postJSON(t, h, "/api/interview/answer", map[string]any{
			"interview_id": ivID, "decision_id": decisionID, "value": value,
		})
	}
	// 答错题（当前 who，却提交 storage）：409，答案不落题。
	if code, resp = answer("storage", "local"); code != http.StatusConflict || resp["code"] != "stale_decision" {
		t.Fatalf("答错题应 409 stale: code=%d resp=%v", code, resp)
	}
	// 正常答 who -> 下一题 storage。
	if code, resp = answer("who", "personal"); code != http.StatusOK {
		t.Fatalf("answer who code=%d resp=%v", code, resp)
	}
	if q := resp["question"].(map[string]any); q["decision_id"] != "storage" {
		t.Fatalf("下一题应为 storage: %v", q)
	}
	// 重复提交 who 同值：幂等返回当前题，绝不把 personal 记到 storage。
	if code, resp = answer("who", "personal"); code != http.StatusOK {
		t.Fatalf("重复同值应幂等 200: code=%d resp=%v", code, resp)
	}
	if q := resp["question"].(map[string]any); q["decision_id"] != "storage" {
		t.Fatalf("幂等重复后仍应停在 storage: %v", q)
	}
	// 重复提交 who 异值：409，不改答、不落下一题。
	if code, _ = answer("who", "shared"); code != http.StatusConflict {
		t.Fatalf("重复异值应 409, got %d", code)
	}
	// 缺 decision_id：400 明确拒绝。
	code, _ = postJSON(t, h, "/api/interview/answer", map[string]any{
		"interview_id": ivID, "value": "local",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("缺 decision_id 应 400, got %d", code)
	}
	// view 刷新当前题。
	code, resp = postJSON(t, h, "/api/interview/view", map[string]any{"interview_id": ivID})
	if code != http.StatusOK || resp["question"].(map[string]any)["decision_id"] != "storage" {
		t.Fatalf("view 应返回当前题 storage: code=%d resp=%v", code, resp)
	}
	// 正常答完 -> confirming（证明前面重复提交没污染答案）。
	if code, resp = answer("storage", "local"); code != http.StatusOK || resp["stage"] != "confirming" {
		t.Fatalf("答完应 confirming: code=%d resp=%v", code, resp)
	}
}

// 5) 桌宠/铃铛重复点击：dedup_key 复用已建分析对话；已建对话被
// 删除后再次点击重新建（不死路）。
func TestP1NoticeDedupCreateSession(t *testing.T) {
	srv := newInteractionTestServer(t)
	if err := srv.agent.EnableMemorySupport(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv.sessMetaFile = filepath.Join(t.TempDir(), "sessions_meta.json")
	h := srv.Handler()

	code, first := postJSON(t, h, "/api/sessions", map[string]any{
		"title": "提醒分析", "dedup_key": "ntc_1",
	})
	if code != http.StatusOK || first["existing"] != false || first["id"] == "" {
		t.Fatalf("首次点击应新建: code=%d resp=%v", code, first)
	}
	code, second := postJSON(t, h, "/api/sessions", map[string]any{
		"title": "提醒分析", "dedup_key": "ntc_1",
	})
	if code != http.StatusOK || second["existing"] != true || second["id"] != first["id"] {
		t.Fatalf("重复点击应复用同一对话: code=%d first=%v second=%v", code, first, second)
	}
	// 不同提醒建不同对话。
	code, third := postJSON(t, h, "/api/sessions", map[string]any{
		"title": "另一提醒", "dedup_key": "ntc_2",
	})
	if code != http.StatusOK || third["id"] == first["id"] {
		t.Fatalf("不同提醒应建新对话: code=%d resp=%v", code, third)
	}
	// 删除已建分析对话后再次点击同一提醒：重新建，不跳死路。
	rec := doJSONReq(t, h, http.MethodDelete, "/api/sessions", map[string]any{"id": first["id"]})
	if rec.Code != http.StatusOK {
		t.Fatalf("删除会话 code=%d body=%s", rec.Code, rec.Body.String())
	}
	code, fourth := postJSON(t, h, "/api/sessions", map[string]any{
		"title": "提醒分析", "dedup_key": "ntc_1",
	})
	if code != http.StatusOK || fourth["existing"] != false || fourth["id"] == first["id"] {
		t.Fatalf("已建对话删除后应重新建: code=%d resp=%v", code, fourth)
	}
}

// 6) 主动气泡 quiet 门控：quiet 时段只进铃铛，气泡/toast 不投递；
// 白天正常投递。
func TestP1QuietBubbleGate(t *testing.T) {
	srv := newInteractionTestServer(t)
	host := &recordingHost{}
	srv.host.Store(hostBox{h: host})

	// 深夜 23:30（core 固定免打扰）：气泡不投，铃铛仍有提醒。
	srv.proactiveNow = func() time.Time {
		return time.Date(2026, 12, 28, 23, 30, 0, 0, time.Local)
	}
	n := srv.addNoticeOpts(noticeOptions{Kind: "task_done", Title: "后台任务已完成", Body: "x"})
	if srv.deliverPetNoticeBubble("celebrating", "搞定啦", "", "task", n.ID) {
		t.Fatal("quiet 时段气泡不应投递")
	}
	srv.petMu.Lock()
	bubble := srv.petState.Bubble
	srv.petMu.Unlock()
	if bubble != "" {
		t.Fatalf("quiet 时段桌宠气泡应为空，got %q", bubble)
	}
	if srv.bellState().Unread != 1 {
		t.Fatal("quiet 时段提醒仍应进铃铛")
	}
	// proactive 投递复检 quiet：只进铃铛，无 toast。
	err := srv.proactiveDeliver(context.Background(), proactive.Delivery{
		ID: "d1", Kind: "manual", Title: "周报提醒", Body: "记得提交周报",
		CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if host.has("notify.send") {
		t.Fatal("quiet 时段 proactive 不应发 toast")
	}
	if len(srv.bellState().Notices) != 2 {
		t.Fatalf("quiet 时段 proactive 应只进铃铛，notices=%d", len(srv.bellState().Notices))
	}

	// 白天：气泡正常投递。
	srv.proactiveNow = func() time.Time {
		return time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	}
	if !srv.deliverPetNoticeBubble("celebrating", "搞定啦", "", "task", n.ID) {
		t.Fatal("白天气泡应投递")
	}
	srv.petMu.Lock()
	bubble = srv.petState.Bubble
	srv.petMu.Unlock()
	if bubble == "" {
		t.Fatal("白天桌宠气泡应有文案")
	}
	// 专注免打扰（白天）同样抑制。
	srv.appState.FocusDND = true
	if srv.deliverPetNoticeBubble("celebrating", "又搞定啦", "", "task", n.ID) {
		t.Fatal("专注免打扰时气泡不应投递")
	}
}

// 7) 源对话删除后提醒点击：pet/open 降级无源路由并标记
// source_deleted，前端据此新建对话分析而非死路。
func TestP1PetOpenSourceDeleted(t *testing.T) {
	srv := newInteractionTestServer(t)
	if err := srv.agent.EnableMemorySupport(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv.sessMetaFile = filepath.Join(t.TempDir(), "sessions_meta.json")
	h := srv.Handler()

	// 建一个源对话再删掉，提醒仍指向它。
	code, created := postJSON(t, h, "/api/sessions", map[string]any{"title": "源对话"})
	if code != http.StatusOK {
		t.Fatalf("create code=%d resp=%v", code, created)
	}
	sourceID := created["id"].(string)
	n := srv.addNoticeOpts(noticeOptions{
		Kind: "proactive", Title: "源提醒", Body: "b", SourceConversationID: sourceID,
	})
	// 源存在时正常跳转。
	code, resp := postJSON(t, h, "/api/pet/open", map[string]any{"notice_id": n.ID, "kind": "proactive"})
	if code != http.StatusOK || resp["session_id"] != sourceID || resp["source_deleted"] != false {
		t.Fatalf("源存在应正常路由: code=%d resp=%v", code, resp)
	}
	// 删源对话（先切走再删，避免删当前会话的附带状态）。
	if err := srv.agent.NewSession("别的对话"); err != nil {
		t.Fatal(err)
	}
	if err := srv.agent.DeleteSession(sourceID); err != nil {
		t.Fatal(err)
	}
	code, resp = postJSON(t, h, "/api/pet/open", map[string]any{"notice_id": n.ID, "kind": "proactive"})
	if code != http.StatusOK || resp["source_deleted"] != true || resp["session_id"] != "" {
		t.Fatalf("源已删除应降级无源路由: code=%d resp=%v", code, resp)
	}
	// 切换已删会话：404 明确反馈（前端据此降级新建）。
	code, _ = postJSON(t, h, "/api/sessions/switch", map[string]any{"id": sourceID})
	if code != http.StatusNotFound {
		t.Fatalf("切换已删会话应 404, got %d", code)
	}
}

// 3) 跨窗口：已有 chat 运行未取消时，新 stream 明确 409，
// 不覆盖登记、不误停另一窗口的生成。
func TestP1ChatStreamCrossWindowGuard(t *testing.T) {
	srv := newInteractionTestServer(t)
	srv.agent.ApiKey = "k"
	srv.agent.BaseUrl = "http://127.0.0.1:1/v1"
	srv.agent.Model = "m"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.chatRunMu.Lock()
	srv.chatRunID = "chat_other_window"
	srv.chatRunCancel = cancel
	srv.chatRunCtx = ctx
	srv.chatRunMu.Unlock()

	code, resp := postJSON(t, srv.Handler(), "/api/chat/stream", map[string]any{"message": "hi"})
	if code != http.StatusConflict || resp["code"] != "chat_busy" {
		t.Fatalf("另一窗口生成中新 stream 应 409 chat_busy: code=%d resp=%v", code, resp)
	}
	select {
	case <-ctx.Done():
		t.Fatal("误停：另一窗口的 chat ctx 被取消了")
	default:
	}
	// 铃铛 running 是 busy 同步真相源：登记 chat 后 bell 可见。
	unregister := srv.registerBellRun(BellRunning{
		ID: "chat_other_window", Title: "hi", Kind: "chat",
	}, func() bool { return true })
	defer unregister()
	found := false
	for _, r := range srv.bellState().Running {
		if r.Kind == "chat" && r.ID == "chat_other_window" {
			found = true
		}
	}
	if !found {
		t.Fatal("铃铛 running 应包含 chat 运行（busy 跨窗口同步真相源）")
	}
}
