package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCalendarEventCRUD(t *testing.T) {
	db, err := OpenAssistantDB(filepath.Join(t.TempDir(), "assistant.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ev := CalendarEvent{
		ID: "cal_1", Title: "评审", Location: "会议室",
		StartAt: "2026-12-31 15:00", EndAt: "2026-12-31 16:00",
		RemindBeforeMinutes: 15, Recurrence: "weekly",
		CreatedAt: "2026-12-30 10:00", UpdatedAt: "2026-12-30 10:00",
	}
	if err := db.UpsertCalendarEvent(ev); err != nil {
		t.Fatal(err)
	}
	ev.LastRemindedFor = "2026-12-31 15:00"
	if err := db.UpsertCalendarEvent(ev); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetCalendarEvent("cal_1")
	if err != nil || got == nil || got.LastRemindedFor != "2026-12-31 15:00" || got.Recurrence != "weekly" {
		t.Fatalf("get=%+v err=%v", got, err)
	}
	list, err := db.ListCalendarEvents()
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	found, err := db.DeleteCalendarEvent("cal_1")
	if err != nil || !found {
		t.Fatalf("delete found=%v err=%v", found, err)
	}
	if got, _ := db.GetCalendarEvent("cal_1"); got != nil {
		t.Fatalf("删除后应查不到: %+v", got)
	}
}

// TestPersonalTodosRemindedAtColumnMigration 存量库 personal_todos
// 没有 reminded_at 列时，打开 DB 应自动补列且旧行可读。
func TestPersonalTodosRemindedAtColumnMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assistant.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// 旧版 personal_todos（无 reminded_at）+ 一行存量数据。
	if _, err := raw.Exec(`CREATE TABLE personal_todos (
		id TEXT PRIMARY KEY, title TEXT NOT NULL, notes TEXT NOT NULL DEFAULT '',
		due_at TEXT NOT NULL DEFAULT '', remind_at TEXT NOT NULL DEFAULT '',
		priority TEXT NOT NULL DEFAULT 'normal', status TEXT NOT NULL DEFAULT 'pending',
		tags_json TEXT NOT NULL DEFAULT 'null', recurrence TEXT NOT NULL DEFAULT '',
		cron_job_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL DEFAULT '', sort_order INTEGER NOT NULL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO personal_todos (id, title, due_at) VALUES ('td_old', '旧待办', '2026-12-30 11:00')`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	db, err := OpenAssistantDB(path)
	if err != nil {
		t.Fatalf("存量库打开应自动补列: %v", err)
	}
	defer func() { _ = db.Close() }()
	_, _, todos, err := db.LoadPersonal()
	if err != nil || len(todos) != 1 || todos[0].Title != "旧待办" || todos[0].RemindedAt != "" {
		t.Fatalf("todos=%+v err=%v", todos, err)
	}
	todos[0].RemindedAt = "2026-12-30 11:00"
	if err := db.UpsertPersonalTodo(todos[0]); err != nil {
		t.Fatal(err)
	}
	_, _, todos, err = db.LoadPersonal()
	if err != nil || todos[0].RemindedAt != "2026-12-30 11:00" {
		t.Fatalf("reminded_at 应落库: %+v err=%v", todos, err)
	}
}
