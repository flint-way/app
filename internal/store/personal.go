package store

// 个人画像 / 长期记忆 / 待办的 SQLite 仓储（阶段1 持久化合并）。
//
// 分层约定：本文件是 store 层，只管数据存取，全部 SQL 只出现在这里
// （及 assistant_db.go）；业务规则（默认值、去重口径、回滚、调度同步）
// 在 server 的 personal service；handler 只管 HTTP。
//
// 迁移：旧版 profile.json / memories.json / todos.json 在启动时一次性
// 迁入 personal_* 表，成功后在 schema_version 记版本 1；JSON 文件保留
// 只读一个版本周期（不再写入），作为回退/人工恢复来源。迁移是合并式
// INSERT OR IGNORE（按 id / content_norm 去重），重复执行与「回退期已
// 往 DB 写了新数据」都不会覆盖已有行；整个迁移一个事务，失败整体
// 回滚且不记版本，下次启动/保存重试，绝不静默丢数据。

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PersonalProfile 存储个人画像与常用偏好（100% 本地存储）。
type PersonalProfile struct {
	Nickname       string `json:"nickname"`
	Language       string `json:"language"`
	ReplyStyle     string `json:"reply_style"`
	WorkHours      string `json:"work_hours"`
	NotesDir       string `json:"notes_dir"`
	DownloadsDir   string `json:"downloads_dir"`
	Bio            string `json:"bio"`
	MorningBriefAt string `json:"morning_brief_at"`
}

// PersonalMemory 表示一条长期个人记忆。
type PersonalMemory struct {
	ID       string   `json:"id"`
	Category string   `json:"category"` // 偏好 | 事实 | 工作 | 生活
	Content  string   `json:"content"`
	Tags     []string `json:"tags,omitempty"`
	Weight   int      `json:"weight"`
	Source   string   `json:"source"` // manual | auto
	// SourceDetail 沉淀来源明细：chat | chat-model | perception | manual-correct。
	SourceDetail string `json:"source_detail,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

// PersonalTodo 表示个人待办与提醒事项。
type PersonalTodo struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Notes      string   `json:"notes,omitempty"`
	DueAt      string   `json:"due_at,omitempty"`
	RemindAt   string   `json:"remind_at,omitempty"`
	Priority   string   `json:"priority"` // low | normal | high
	Status     string   `json:"status"`   // pending | done
	Tags       []string `json:"tags,omitempty"`
	Recurrence string   `json:"recurrence,omitempty"` // Cron 表达式（如 "0 9 * * *"）
	CronJobID  string   `json:"cron_job_id,omitempty"`
	// RemindedAt 最近一次已投递到点提醒的生效提醒时间（规范化
	// "2006-01-02 15:04"），提醒引擎跨重启去重用；snooze 时清空。
	RemindedAt string `json:"reminded_at,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

// PersonalSchemaVersionV1 是 JSON -> SQLite 个人数据迁移的版本号。
const PersonalSchemaVersionV1 = 1

// PersonalRepository 是个人数据仓储接口：service 层只依赖它，
// 不感知 SQL；测试可注入失败实现验证保存失败的报错与回滚语义。
type PersonalRepository interface {
	// PersonalSchemaVersion 返回已应用的最大迁移版本（0 = 未迁移）。
	PersonalSchemaVersion() (int, error)
	// MigratePersonalLegacy 一次性把旧 JSON 数据合并迁入并记版本；
	// 已迁移（版本 >= 1）时为空操作。profile 为 nil 表示无旧画像文件。
	MigratePersonalLegacy(profile *PersonalProfile, memories []PersonalMemory, todos []PersonalTodo) error
	// LoadPersonal 读回全部个人数据；profile 为 nil 表示库里尚无画像行。
	LoadPersonal() (profile *PersonalProfile, memories []PersonalMemory, todos []PersonalTodo, err error)
	SavePersonalProfile(p PersonalProfile) error
	// UpsertPersonalMemory 按 id 插入或更新；新行排到列表最前，
	// 更新已有行保持原排序位置。content_norm 唯一冲突时返回错误。
	UpsertPersonalMemory(m PersonalMemory) error
	DeletePersonalMemory(id string) (bool, error)
	UpsertPersonalTodo(t PersonalTodo) error
	DeletePersonalTodo(id string) (bool, error)
	// MemoryContentKnown 统一去重查询：同一规范化内容是否已存在于
	// 长期记忆，或待审核/已采纳的自动候选中（手动与自动两条来源
	// 共用这一处判定，不再各查各的）。
	MemoryContentKnown(content string) (bool, error)
}

// NormalizeMemoryContent 是记忆去重的统一规范化口径：去首尾空白、
// 折叠内部连续空白、ASCII 大小写不敏感（中文不受影响）。
func NormalizeMemoryContent(content string) string {
	return strings.ToLower(strings.Join(strings.Fields(content), " "))
}

var personalSchemaStmts = []string{
	`CREATE TABLE IF NOT EXISTS schema_version (
		version    INTEGER PRIMARY KEY,
		applied_at INTEGER NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS personal_profile (
		id               INTEGER PRIMARY KEY CHECK (id = 1),
		nickname         TEXT NOT NULL DEFAULT '',
		language         TEXT NOT NULL DEFAULT '',
		reply_style      TEXT NOT NULL DEFAULT '',
		work_hours       TEXT NOT NULL DEFAULT '',
		notes_dir        TEXT NOT NULL DEFAULT '',
		downloads_dir    TEXT NOT NULL DEFAULT '',
		bio              TEXT NOT NULL DEFAULT '',
		morning_brief_at TEXT NOT NULL DEFAULT ''
	);`,
	`CREATE TABLE IF NOT EXISTS personal_memories (
		id            TEXT PRIMARY KEY,
		category      TEXT NOT NULL DEFAULT '',
		content       TEXT NOT NULL,
		content_norm  TEXT NOT NULL,
		tags_json     TEXT NOT NULL DEFAULT 'null',
		weight        INTEGER NOT NULL DEFAULT 1,
		source        TEXT NOT NULL DEFAULT 'manual',
		source_detail TEXT NOT NULL DEFAULT '',
		created_at    TEXT NOT NULL DEFAULT '',
		updated_at    TEXT NOT NULL DEFAULT '',
		sort_order    INTEGER NOT NULL DEFAULT 0
	);`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_personal_memories_norm ON personal_memories(content_norm);`,
	`CREATE INDEX IF NOT EXISTS idx_personal_memories_order ON personal_memories(sort_order ASC);`,
	`CREATE TABLE IF NOT EXISTS personal_todos (
		id          TEXT PRIMARY KEY,
		title       TEXT NOT NULL,
		notes       TEXT NOT NULL DEFAULT '',
		due_at      TEXT NOT NULL DEFAULT '',
		remind_at   TEXT NOT NULL DEFAULT '',
		priority    TEXT NOT NULL DEFAULT 'normal',
		status      TEXT NOT NULL DEFAULT 'pending',
		tags_json   TEXT NOT NULL DEFAULT 'null',
		recurrence  TEXT NOT NULL DEFAULT '',
		cron_job_id TEXT NOT NULL DEFAULT '',
		reminded_at TEXT NOT NULL DEFAULT '',
		created_at  TEXT NOT NULL DEFAULT '',
		updated_at  TEXT NOT NULL DEFAULT '',
		sort_order  INTEGER NOT NULL DEFAULT 0
	);`,
	`CREATE INDEX IF NOT EXISTS idx_personal_todos_order ON personal_todos(sort_order ASC);`,
	`CREATE INDEX IF NOT EXISTS idx_personal_todos_status ON personal_todos(status);`,
}

func (a *AssistantDB) personalDB() (*sql.DB, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	return a.db, nil
}

func marshalTags(tags []string) string {
	raw, err := json.Marshal(tags)
	if err != nil {
		return "null"
	}
	return string(raw)
}

func unmarshalTags(raw string) []string {
	var tags []string
	if err := json.Unmarshal([]byte(raw), &tags); err != nil {
		return nil
	}
	return tags
}

func (a *AssistantDB) PersonalSchemaVersion() (int, error) {
	db, err := a.personalDB()
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var v sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v); err != nil {
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

// MigratePersonalLegacy 见 PersonalRepository 接口注释。合并式写入：
// 画像仅在无行时写入，记忆按 id/content_norm 去重跳过，待办按 id
// 跳过；旧数据排在库里已有行之后（回退期新写的数据不被旧 JSON 顶掉）。
func (a *AssistantDB) MigratePersonalLegacy(profile *PersonalProfile, memories []PersonalMemory, todos []PersonalTodo) error {
	db, err := a.personalDB()
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var v sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	if v.Valid && v.Int64 >= PersonalSchemaVersionV1 {
		return nil // 已迁移：一次性语义，重复调用为空操作
	}

	if profile != nil {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO personal_profile
			 (id, nickname, language, reply_style, work_hours, notes_dir, downloads_dir, bio, morning_brief_at)
			 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)`,
			profile.Nickname, profile.Language, profile.ReplyStyle, profile.WorkHours,
			profile.NotesDir, profile.DownloadsDir, profile.Bio, profile.MorningBriefAt,
		); err != nil {
			return fmt.Errorf("migrate personal profile: %w", err)
		}
	}

	var memBase int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(sort_order), -1) + 1 FROM personal_memories`).Scan(&memBase); err != nil {
		return err
	}
	for i, m := range memories {
		if strings.TrimSpace(m.ID) == "" || NormalizeMemoryContent(m.Content) == "" {
			continue // 无 id/空内容的旧条目无法寻址与去重，跳过（service 层已先行补 id 并告警）
		}
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO personal_memories
			 (id, category, content, content_norm, tags_json, weight, source, source_detail, created_at, updated_at, sort_order)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.ID, m.Category, m.Content, NormalizeMemoryContent(m.Content), marshalTags(m.Tags),
			m.Weight, m.Source, m.SourceDetail, m.CreatedAt, m.UpdatedAt, memBase+int64(i),
		); err != nil {
			return fmt.Errorf("migrate personal memory %s: %w", m.ID, err)
		}
	}

	var todoBase int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(sort_order), -1) + 1 FROM personal_todos`).Scan(&todoBase); err != nil {
		return err
	}
	for i, t := range todos {
		if strings.TrimSpace(t.ID) == "" {
			continue
		}
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO personal_todos
			 (id, title, notes, due_at, remind_at, priority, status, tags_json, recurrence, cron_job_id, reminded_at, created_at, updated_at, sort_order)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.Title, t.Notes, t.DueAt, t.RemindAt, t.Priority, t.Status,
			marshalTags(t.Tags), t.Recurrence, t.CronJobID, t.RemindedAt, t.CreatedAt, t.UpdatedAt, todoBase+int64(i),
		); err != nil {
			return fmt.Errorf("migrate personal todo %s: %w", t.ID, err)
		}
	}

	if _, err := tx.Exec(
		`INSERT INTO schema_version (version, applied_at) VALUES (?, ?)`,
		PersonalSchemaVersionV1, time.Now().Unix(),
	); err != nil {
		return fmt.Errorf("record schema_version: %w", err)
	}
	return tx.Commit()
}

func (a *AssistantDB) LoadPersonal() (*PersonalProfile, []PersonalMemory, []PersonalTodo, error) {
	db, err := a.personalDB()
	if err != nil {
		return nil, nil, nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	var profile *PersonalProfile
	var p PersonalProfile
	err = db.QueryRow(
		`SELECT nickname, language, reply_style, work_hours, notes_dir, downloads_dir, bio, morning_brief_at
		 FROM personal_profile WHERE id = 1`,
	).Scan(&p.Nickname, &p.Language, &p.ReplyStyle, &p.WorkHours, &p.NotesDir, &p.DownloadsDir, &p.Bio, &p.MorningBriefAt)
	switch {
	case err == nil:
		profile = &p
	case errors.Is(err, sql.ErrNoRows):
		profile = nil
	default:
		return nil, nil, nil, err
	}

	memories := []PersonalMemory{}
	rows, err := db.Query(
		`SELECT id, category, content, tags_json, weight, source, source_detail, created_at, updated_at
		 FROM personal_memories ORDER BY sort_order ASC, rowid ASC`,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	for rows.Next() {
		var m PersonalMemory
		var tagsJSON string
		if err := rows.Scan(&m.ID, &m.Category, &m.Content, &tagsJSON, &m.Weight, &m.Source, &m.SourceDetail, &m.CreatedAt, &m.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, nil, nil, err
		}
		m.Tags = unmarshalTags(tagsJSON)
		memories = append(memories, m)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, nil, err
	}
	_ = rows.Close()

	todos := []PersonalTodo{}
	trows, err := db.Query(
		`SELECT id, title, notes, due_at, remind_at, priority, status, tags_json, recurrence, cron_job_id, reminded_at, created_at, updated_at
		 FROM personal_todos ORDER BY sort_order ASC, rowid ASC`,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { _ = trows.Close() }()
	for trows.Next() {
		var t PersonalTodo
		var tagsJSON string
		if err := trows.Scan(&t.ID, &t.Title, &t.Notes, &t.DueAt, &t.RemindAt, &t.Priority, &t.Status, &tagsJSON, &t.Recurrence, &t.CronJobID, &t.RemindedAt, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, nil, nil, err
		}
		t.Tags = unmarshalTags(tagsJSON)
		todos = append(todos, t)
	}
	if err := trows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return profile, memories, todos, nil
}

func (a *AssistantDB) SavePersonalProfile(p PersonalProfile) error {
	db, err := a.personalDB()
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err = db.Exec(
		`INSERT INTO personal_profile
		 (id, nickname, language, reply_style, work_hours, notes_dir, downloads_dir, bio, morning_brief_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   nickname = excluded.nickname,
		   language = excluded.language,
		   reply_style = excluded.reply_style,
		   work_hours = excluded.work_hours,
		   notes_dir = excluded.notes_dir,
		   downloads_dir = excluded.downloads_dir,
		   bio = excluded.bio,
		   morning_brief_at = excluded.morning_brief_at`,
		p.Nickname, p.Language, p.ReplyStyle, p.WorkHours, p.NotesDir, p.DownloadsDir, p.Bio, p.MorningBriefAt,
	)
	return err
}

func (a *AssistantDB) UpsertPersonalMemory(m PersonalMemory) error {
	db, err := a.personalDB()
	if err != nil {
		return err
	}
	if strings.TrimSpace(m.ID) == "" {
		return fmt.Errorf("personal memory: empty id")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// 新行 sort_order = 现有最小值 - 1（列表最前，与旧 JSON 的
	// prepend 语义一致）；冲突更新不触碰 sort_order，保持原位置。
	_, err = db.Exec(
		`INSERT INTO personal_memories
		 (id, category, content, content_norm, tags_json, weight, source, source_detail, created_at, updated_at, sort_order)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		         (SELECT COALESCE(MIN(sort_order), 0) - 1 FROM personal_memories))
		 ON CONFLICT(id) DO UPDATE SET
		   category = excluded.category,
		   content = excluded.content,
		   content_norm = excluded.content_norm,
		   tags_json = excluded.tags_json,
		   weight = excluded.weight,
		   source = excluded.source,
		   source_detail = excluded.source_detail,
		   created_at = excluded.created_at,
		   updated_at = excluded.updated_at`,
		m.ID, m.Category, m.Content, NormalizeMemoryContent(m.Content), marshalTags(m.Tags),
		m.Weight, m.Source, m.SourceDetail, m.CreatedAt, m.UpdatedAt,
	)
	return err
}

func (a *AssistantDB) DeletePersonalMemory(id string) (bool, error) {
	db, err := a.personalDB()
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	res, err := db.Exec(`DELETE FROM personal_memories WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (a *AssistantDB) UpsertPersonalTodo(t PersonalTodo) error {
	db, err := a.personalDB()
	if err != nil {
		return err
	}
	if strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("personal todo: empty id")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err = db.Exec(
		`INSERT INTO personal_todos
		 (id, title, notes, due_at, remind_at, priority, status, tags_json, recurrence, cron_job_id, reminded_at, created_at, updated_at, sort_order)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		         (SELECT COALESCE(MIN(sort_order), 0) - 1 FROM personal_todos))
		 ON CONFLICT(id) DO UPDATE SET
		   title = excluded.title,
		   notes = excluded.notes,
		   due_at = excluded.due_at,
		   remind_at = excluded.remind_at,
		   priority = excluded.priority,
		   status = excluded.status,
		   tags_json = excluded.tags_json,
		   recurrence = excluded.recurrence,
		   cron_job_id = excluded.cron_job_id,
		   reminded_at = excluded.reminded_at,
		   created_at = excluded.created_at,
		   updated_at = excluded.updated_at`,
		t.ID, t.Title, t.Notes, t.DueAt, t.RemindAt, t.Priority, t.Status,
		marshalTags(t.Tags), t.Recurrence, t.CronJobID, t.RemindedAt, t.CreatedAt, t.UpdatedAt,
	)
	return err
}

func (a *AssistantDB) DeletePersonalTodo(id string) (bool, error) {
	db, err := a.personalDB()
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	res, err := db.Exec(`DELETE FROM personal_todos WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (a *AssistantDB) MemoryContentKnown(content string) (bool, error) {
	db, err := a.personalDB()
	if err != nil {
		return false, err
	}
	norm := NormalizeMemoryContent(content)
	if norm == "" {
		return false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var count int
	// 候选表没有规范化列：按 trim+lower 近似匹配（内部多空白的
	// 候选由 service 层缓存/列表复核兜底，见 addMemoryCandidate）。
	if err := db.QueryRow(
		`SELECT
		   (SELECT COUNT(*) FROM personal_memories WHERE content_norm = ?) +
		   (SELECT COUNT(*) FROM memory_candidates
		     WHERE lower(trim(content)) = ? AND status IN ('pending', 'accepted'))`,
		norm, norm,
	).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetMemoryCandidate 按 id 读一条候选（采纳流程先落记忆再改状态，
// 需要在 Resolve 之前拿到内容）。
func (a *AssistantDB) GetMemoryCandidate(id string) (*MemoryCandidate, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var m MemoryCandidate
	err := a.db.QueryRow(
		`SELECT id, category, content, session_id, status, created_at FROM memory_candidates WHERE id = ?`,
		id,
	).Scan(&m.ID, &m.Category, &m.Content, &m.SessionID, &m.Status, &m.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("memory candidate not found: %s", id)
	}
	return &m, nil
}
