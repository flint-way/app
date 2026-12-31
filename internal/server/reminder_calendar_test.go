package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// reminderFakeHost 记录 host 调用（notify.send 三投递断言用）。
type reminderFakeHost struct {
	mu    sync.Mutex
	calls []string
}

func (h *reminderFakeHost) Available() bool { return true }
func (h *reminderFakeHost) Call(action string, args map[string]any) (map[string]any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, action)
	return map[string]any{"ok": true}, nil
}
func (h *reminderFakeHost) count(action string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		if c == action {
			n++
		}
	}
	return n
}

// newReminderTestServer 零值 Server + 临时目录 + 可控时钟
// （2026-12-30 周三 10:00，白天不在免打扰窗）。
func newReminderTestServer(t *testing.T) (*Server, *reminderFakeHost, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	srv := &Server{
		personalDir:  dir,
		bellPath:     filepath.Join(dir, "bell_notices.json"),
		petStatePath: filepath.Join(dir, "pet_state.json"),
		appStatePath: filepath.Join(dir, "app_state.json"),
	}
	srv.reminderNow = func() time.Time { return now }
	srv.proactiveNow = func() time.Time { return now }
	host := &reminderFakeHost{}
	srv.host.Store(hostBox{h: host})
	return srv, host, &now
}

func TestParseReminderTime(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local) // 周三
	cases := []struct{ in, want string }{
		{"30分钟后", "2026-12-30 10:30"},
		{"两小时后", "2026-12-30 12:00"},
		{"半小时后", "2026-12-30 10:30"},
		{"3天后", "2027-01-02 10:00"},
		{"in 45 minutes", "2026-12-30 10:45"},
		{"2h", "2026-12-30 12:00"},
		{"明天下午3点半", "2026-12-31 15:30"},
		{"明天", "2026-12-31 09:00"},
		{"后天晚上8点20分", "2027-01-01 20:20"},
		{"今天下午3点", "2026-12-30 15:00"},
		{"今晚", "2026-12-30 20:00"},
		{"周五 15:00", "2027-01-01 15:00"},
		{"周三 15:00", "2026-12-30 15:00"}, // 今天且未过
		{"周三 09:00", "2027-01-06 09:00"}, // 今天已过 -> 下周
		{"下周一 9:00", "2027-01-04 09:00"},
		{"15:04", "2026-12-30 15:04"},
		{"09:00", "2026-12-31 09:00"}, // 裸时刻已过顺延明天
		{"下午3点", "2026-12-30 15:00"},
		{"2027-01-15 15:00", "2027-01-15 15:00"},
		{"2027/1/15", "2027-01-15 09:00"},
		{"1月15日 下午2点", "2027-01-15 14:00"},
		{"12月25日", "2027-12-25 09:00"}, // 今年已过顺延明年
	}
	for _, c := range cases {
		got, err := parseReminderTime(c.in, now)
		if err != nil {
			t.Errorf("parse %q: %v", c.in, err)
			continue
		}
		if formatReminderTime(got) != c.want {
			t.Errorf("parse %q = %s, want %s", c.in, formatReminderTime(got), c.want)
		}
	}
	for _, bad := range []string{
		"", "随便什么时候", "2026-12-01 15:00", // 已过去
		"今天上午9点",                     // 今天已过
		"2035-01-01",                 // 太远
		"25:99", "0分钟后", "本周一 15:00", // 本周一已过
	} {
		if _, err := parseReminderTime(bad, now); err == nil {
			t.Errorf("parse %q 应报错", bad)
		}
	}
}

func TestTodoCreateValidatesAndNormalizes(t *testing.T) {
	srv, _, _ := newReminderTestServer(t)
	todo, err := srv.personal().createTodo("交房租", "", "30分钟后", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if todo.DueAt != "2026-12-30 10:30" {
		t.Fatalf("due_at 应规范化，got %q", todo.DueAt)
	}
	for _, bad := range []struct{ due, pri, rec string }{
		{"昨天", "", ""},
		{"", "urgent", ""},
		{"", "", "每天9点"}, // 不是 cron
		{"2020-01-01 09:00", "", ""},
	} {
		if _, err := srv.personal().createTodo("x", "", bad.due, bad.pri, bad.rec, nil); err == nil {
			t.Errorf("createTodo(%+v) 应报错", bad)
		}
	}
	if _, err := srv.personal().createTodo("晨会", "", "", "", "0 9 * * 1", nil); err != nil {
		t.Fatalf("合法 cron 应通过: %v", err)
	}
}

func TestReminderTripleDeliveryAndSnooze(t *testing.T) {
	srv, host, now := newReminderTestServer(t)
	todo, err := srv.personal().createTodo("交房租", "转账给房东", "30分钟后", "high", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := srv.scanReminders(*now); n != 0 {
		t.Fatalf("未到点不应投递，got %d", n)
	}
	*now = now.Add(31 * time.Minute)
	if n := srv.scanReminders(*now); n != 1 {
		t.Fatalf("到点应投递 1 条，got %d", n)
	}
	// 三投递：系统通知 + 铃铛 + 桌宠气泡。
	if host.count("notify.send") != 1 {
		t.Fatalf("notify.send 应调用 1 次，calls=%v", host.calls)
	}
	st := srv.bellState()
	if len(st.Notices) != 1 || st.Notices[0].Kind != "todo_reminder" {
		t.Fatalf("铃铛应有 todo_reminder: %+v", st.Notices)
	}
	srv.petMu.Lock()
	bubble := srv.petState.Bubble
	srv.petMu.Unlock()
	if !strings.Contains(bubble, "交房租") {
		t.Fatalf("桌宠气泡应含待办标题，got %q", bubble)
	}
	// 不重复投。
	if n := srv.scanReminders(*now); n != 0 {
		t.Fatalf("已投过不应重复，got %d", n)
	}
	// snooze 30 分钟后再次到点投递。
	snoozed, err := srv.personal().snoozeTodo(todo.ID, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if snoozed.RemindAt != "2026-12-30 11:01" {
		t.Fatalf("snooze remind_at=%q", snoozed.RemindAt)
	}
	if n := srv.scanReminders(*now); n != 0 {
		t.Fatalf("snooze 后未到点不应投，got %d", n)
	}
	*now = now.Add(31 * time.Minute)
	if n := srv.scanReminders(*now); n != 1 {
		t.Fatalf("snooze 到点应再投，got %d", n)
	}
	// 完成后再 snooze 报错。
	if _, err := srv.personal().toggleTodo(todo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.personal().snoozeTodo(todo.ID, time.Hour); err == nil {
		t.Fatal("已完成待办 snooze 应报错")
	}
}

func TestRecurringTodoNoDoubleFireButSnoozeFires(t *testing.T) {
	srv, _, now := newReminderTestServer(t)
	// 周期待办带 due_at：引擎跳过（调度器 job 负责），不双响。
	todo, err := srv.personal().createTodo("喝水", "", "30分钟后", "", "0 9 * * *", nil)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	if n := srv.scanReminders(*now); n != 0 {
		t.Fatalf("周期待办 due_at 不应由引擎投递，got %d", n)
	}
	if _, err := srv.personal().snoozeTodo(todo.ID, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(11 * time.Minute)
	if n := srv.scanReminders(*now); n != 1 {
		t.Fatalf("周期待办 snooze 应投递，got %d", n)
	}
}

func TestCalendarCreateListRemind(t *testing.T) {
	srv, host, now := newReminderTestServer(t)
	ev, err := srv.createCalendarEvent("产品评审", "带上原型", "3号会议室",
		"明天下午3点", "明天下午4点", false, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if ev.StartAt != "2026-12-31 15:00" || ev.EndAt != "2026-12-31 16:00" || ev.RemindBeforeMinutes != 15 {
		t.Fatalf("事件规范化错误: %+v", ev)
	}
	// 结束早于开始报错。
	if _, err := srv.createCalendarEvent("坏", "", "", "明天下午4点", "明天下午3点", false, nil, ""); err == nil {
		t.Fatal("结束<=开始应报错")
	}
	// 列表窗口（默认 7 天）能查到。
	from, to, err := srv.parseCalendarWindow("", "")
	if err != nil {
		t.Fatal(err)
	}
	events, err := srv.listCalendarEvents(from, to)
	if err != nil || len(events) != 1 {
		t.Fatalf("list=%v err=%v", events, err)
	}
	// 提前 15 分钟到点投递三件套。
	*now = time.Date(2026, 12, 31, 14, 46, 0, 0, time.Local)
	if n := srv.scanReminders(*now); n != 1 {
		t.Fatalf("日程提前提醒应投 1 条，got %d", n)
	}
	if host.count("notify.send") != 1 {
		t.Fatalf("notify.send calls=%v", host.calls)
	}
	st := srv.bellState()
	if len(st.Notices) != 1 || st.Notices[0].Kind != "calendar_reminder" ||
		!strings.Contains(st.Notices[0].Body, "3号会议室") {
		t.Fatalf("铃铛日程提醒错误: %+v", st.Notices)
	}
	if n := srv.scanReminders(*now); n != 0 {
		t.Fatalf("不应重复投，got %d", n)
	}
}

func TestCalendarRecurrenceExpansionAndEndedSkip(t *testing.T) {
	srv, _, now := newReminderTestServer(t)
	// 每周例会：未来 7 天窗口出现 1 场（下周三），更远窗口多场。
	if _, err := srv.createCalendarEvent("周会", "", "", "2027-01-06 10:00", "2027-01-06 11:00",
		false, nil, "weekly"); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 12, 30, 0, 0, 0, 0, time.Local)
	events, err := srv.listCalendarEvents(from, from.AddDate(0, 0, 35))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 {
		t.Fatalf("weekly 35 天应 4 场，got %d: %+v", len(events), events)
	}
	// 月度月末钳制：1月31日 -> 2月28日（2027 非闰年）。
	monthly := CalendarEvent{ID: "cal_x", Title: "月结", StartAt: "2027-01-31 09:00",
		EndAt: "2027-01-31 10:00", Recurrence: "monthly"}
	occs := calendarOccurrences(monthly,
		time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local),
		time.Date(2027, 4, 1, 0, 0, 0, 0, time.Local))
	if len(occs) != 3 || occs[1].StartAt != "2027-02-28 09:00" || occs[2].StartAt != "2027-03-31 09:00" {
		t.Fatalf("月度展开错误: %+v", occs)
	}
	// 已结束场次不补响：建一个马上开始、提醒已过但已结束的事件
	// 需绕过创建时间校验，直接落库模拟关机错过。
	srv.personalMu.Lock()
	repo, err := srv.calendarRepoLocked()
	if err != nil {
		t.Fatal(err)
	}
	err = repo.UpsertCalendarEvent(CalendarEvent{
		ID: "cal_missed", Title: "错过的会", StartAt: "2026-12-30 08:00",
		EndAt: "2026-12-30 09:00", RemindBeforeMinutes: 15,
		CreatedAt: "2026-12-29 10:00", UpdatedAt: "2026-12-29 10:00",
	})
	srv.personalMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if n := srv.scanReminders(*now); n != 0 {
		t.Fatalf("已结束日程不应补响，got %d", n)
	}
}

func TestCalendarAndTodoTools(t *testing.T) {
	srv, _, _ := newReminderTestServer(t)
	cal := &calendarTool{srv: srv}
	out, err := cal.Execute(context.Background(),
		`{"action":"create","title":"牙医","start_at":"后天上午10点","location":"口腔医院"}`)
	if err != nil || !strings.Contains(out, "2027-01-01 10:00") {
		t.Fatalf("manage_calendar create: %v %s", err, out)
	}
	out, err = cal.Execute(context.Background(), `{"action":"list"}`)
	if err != nil || !strings.Contains(out, "牙医") {
		t.Fatalf("manage_calendar list: %v %s", err, out)
	}
	todoTool := &personalTodoTool{srv: srv}
	out, err = todoTool.Execute(context.Background(),
		`{"action":"create","title":"买牛奶","due_at":"2小时后"}`)
	if err != nil || !strings.Contains(out, "2026-12-30 12:00") {
		t.Fatalf("manage_todo create 相对时间: %v %s", err, out)
	}
	_, _, todos := srv.personal().snapshot()
	if len(todos) != 1 {
		t.Fatalf("todos=%+v", todos)
	}
	out, err = todoTool.Execute(context.Background(),
		`{"action":"snooze","id":"`+todos[0].ID+`","snooze_minutes":45}`)
	if err != nil || !strings.Contains(out, "2026-12-30 10:45") {
		t.Fatalf("manage_todo snooze: %v %s", err, out)
	}
	// 工具描述带边界（防模型把日程建成待办/把云端抄进本地）。
	desc := cal.Definition().Description
	if !strings.Contains(desc, "manage_todo") || !strings.Contains(desc, "CalDAV") {
		t.Fatalf("日历工具描述缺边界: %s", desc)
	}
}

func TestReminderHTTP(t *testing.T) {
	srv, _, _ := newReminderTestServer(t)
	// 日历创建 + 列表。
	req := httptest.NewRequest(http.MethodPost, "/api/calendar/events",
		strings.NewReader(`{"title":"航班","start_at":"明天下午3点","remind_before_minutes":120}`))
	rec := httptest.NewRecorder()
	srv.handleCalendarEventsCreate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create calendar HTTP %d: %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/calendar/events", nil)
	rec = httptest.NewRecorder()
	srv.handleCalendarEventsList(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "航班") {
		t.Fatalf("list calendar HTTP %d: %s", rec.Code, rec.Body.String())
	}
	// 非法时间 400 人话错误。
	req = httptest.NewRequest(http.MethodPost, "/api/personal/todos",
		strings.NewReader(`{"title":"x","due_at":"昨天"}`))
	rec = httptest.NewRecorder()
	srv.handlePersonalTodosCreate(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 due_at 应 400，got %d: %s", rec.Code, rec.Body.String())
	}
	// snooze HTTP。
	todo, err := srv.personal().createTodo("交报告", "", "1小时后", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/personal/todos/"+todo.ID+"/snooze",
		strings.NewReader(`{"minutes":15}`))
	req.SetPathValue("id", todo.ID)
	rec = httptest.NewRecorder()
	srv.handlePersonalTodosSnooze(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "2026-12-30 10:15") {
		t.Fatalf("snooze HTTP %d: %s", rec.Code, rec.Body.String())
	}
}
