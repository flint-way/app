package store

// 本地日历事件仓储（P1 提醒+日历）：assistant.db 的 calendar_events 表。
//
// 边界：这是 100% 本地日历，不与任何云端同步。云端日历（CalDAV /
// iCloud / 飞书 / Nextcloud）走 MCP 预设 calendar-caldav 接入，
// 两者互不镜像——本地事件不会推到云端，云端日程也不会落进本表。
// 与待办（personal_todos）的边界：日历事件是「某段时间发生的事」
// （有起止、可有地点），待办是「要做完的事」（可有截止/周期提醒）。
//
// 时间一律存本地时区规范化字符串 "2006-01-02 15:04"（与待办
// due_at 同口径，前端 new Date 可直接解析）；相对时间解析与校验
// 在 server 层（reminder_time.go），store 只存已规范化的值。

import (
	"database/sql"
	"fmt"
	"strings"
)

// CalendarEvent 一条本地日历事件。
type CalendarEvent struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Notes string `json:"notes,omitempty"`
	// Location 地点（可空）。
	Location string `json:"location,omitempty"`
	// StartAt / EndAt 规范化 "2006-01-02 15:04"；AllDay 时 EndAt
	// 为结束日（含）当天的 23:59 语义由 server 展开时处理，
	// 存储仍是日期当天的 00:00 起止。
	StartAt string `json:"start_at"`
	EndAt   string `json:"end_at"`
	AllDay  bool   `json:"all_day,omitempty"`
	// RemindBeforeMinutes 提前提醒分钟数：-1 = 不提醒，0 = 开始时。
	RemindBeforeMinutes int `json:"remind_before_minutes"`
	// Recurrence "" | daily | weekly | monthly（按 StartAt 锚点展开）。
	Recurrence string `json:"recurrence,omitempty"`
	// LastRemindedFor 最近一次已投递提醒的场次开始时间（规范化
	// 字符串），提醒引擎靠它跨重启去重；空 = 从未提醒。
	LastRemindedFor string `json:"last_reminded_for,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

var calendarSchemaStmts = []string{
	`CREATE TABLE IF NOT EXISTS calendar_events (
		id                    TEXT PRIMARY KEY,
		title                 TEXT NOT NULL,
		notes                 TEXT NOT NULL DEFAULT '',
		location              TEXT NOT NULL DEFAULT '',
		start_at              TEXT NOT NULL,
		end_at                TEXT NOT NULL,
		all_day               INTEGER NOT NULL DEFAULT 0,
		remind_before_minutes INTEGER NOT NULL DEFAULT 15,
		recurrence            TEXT NOT NULL DEFAULT '',
		last_reminded_for     TEXT NOT NULL DEFAULT '',
		created_at            TEXT NOT NULL DEFAULT '',
		updated_at            TEXT NOT NULL DEFAULT ''
	);`,
	`CREATE INDEX IF NOT EXISTS idx_calendar_events_start ON calendar_events(start_at);`,
}

// ensureCalendarSchema 建日历表，并给存量 personal_todos 补
// reminded_at 列（提醒引擎的跨重启去重标记；CREATE TABLE IF NOT
// EXISTS 对已有表不加列，SQLite 也没有 ADD COLUMN IF NOT EXISTS，
// 故 PRAGMA 探列后补）。在 initAssistantSchema 里调用。
func ensureCalendarSchema(db *sql.DB) error {
	for _, stmt := range calendarSchemaStmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	rows, err := db.Query(`PRAGMA table_info(personal_todos)`)
	if err != nil {
		return err
	}
	hasRemindedAt := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if name == "reminded_at" {
			hasRemindedAt = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if !hasRemindedAt {
		if _, err := db.Exec(
			`ALTER TABLE personal_todos ADD COLUMN reminded_at TEXT NOT NULL DEFAULT ''`,
		); err != nil {
			return fmt.Errorf("add personal_todos.reminded_at: %w", err)
		}
	}
	return nil
}

const calendarEventCols = `id, title, notes, location, start_at, end_at, all_day,
	remind_before_minutes, recurrence, last_reminded_for, created_at, updated_at`

func scanCalendarEvent(rows interface{ Scan(...any) error }) (CalendarEvent, error) {
	var ev CalendarEvent
	var allDay int
	err := rows.Scan(&ev.ID, &ev.Title, &ev.Notes, &ev.Location, &ev.StartAt, &ev.EndAt,
		&allDay, &ev.RemindBeforeMinutes, &ev.Recurrence, &ev.LastRemindedFor,
		&ev.CreatedAt, &ev.UpdatedAt)
	ev.AllDay = allDay != 0
	return ev, err
}

// UpsertCalendarEvent 按 id 插入或更新一条日历事件。
func (a *AssistantDB) UpsertCalendarEvent(ev CalendarEvent) error {
	db, err := a.personalDB()
	if err != nil {
		return err
	}
	if strings.TrimSpace(ev.ID) == "" {
		return fmt.Errorf("calendar event: empty id")
	}
	allDay := 0
	if ev.AllDay {
		allDay = 1
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err = db.Exec(
		`INSERT INTO calendar_events (`+calendarEventCols+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   title = excluded.title,
		   notes = excluded.notes,
		   location = excluded.location,
		   start_at = excluded.start_at,
		   end_at = excluded.end_at,
		   all_day = excluded.all_day,
		   remind_before_minutes = excluded.remind_before_minutes,
		   recurrence = excluded.recurrence,
		   last_reminded_for = excluded.last_reminded_for,
		   created_at = excluded.created_at,
		   updated_at = excluded.updated_at`,
		ev.ID, ev.Title, ev.Notes, ev.Location, ev.StartAt, ev.EndAt, allDay,
		ev.RemindBeforeMinutes, ev.Recurrence, ev.LastRemindedFor, ev.CreatedAt, ev.UpdatedAt,
	)
	return err
}

// ListCalendarEvents 列出全部事件（按 start_at 升序）。本地日历
// 量级小，窗口过滤与周期展开在 server 层做，store 不猜语义。
func (a *AssistantDB) ListCalendarEvents() ([]CalendarEvent, error) {
	db, err := a.personalDB()
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rows, err := db.Query(`SELECT ` + calendarEventCols + ` FROM calendar_events ORDER BY start_at ASC, rowid ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CalendarEvent{}
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// GetCalendarEvent 按 id 取一条；不存在返回 (nil, nil)。
func (a *AssistantDB) GetCalendarEvent(id string) (*CalendarEvent, error) {
	db, err := a.personalDB()
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ev, err := scanCalendarEvent(db.QueryRow(
		`SELECT `+calendarEventCols+` FROM calendar_events WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ev, nil
}

// DeleteCalendarEvent 按 id 删除，返回是否删到了行。
func (a *AssistantDB) DeleteCalendarEvent(id string) (bool, error) {
	db, err := a.personalDB()
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	res, err := db.Exec(`DELETE FROM calendar_events WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
