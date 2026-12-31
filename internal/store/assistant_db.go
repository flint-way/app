package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

// ClipboardItem represents a persisted clipboard history entry in assistant.db.
type ClipboardItem struct {
	ID        string `json:"id"`
	Hash      string `json:"hash"`
	Kind      string `json:"kind"`
	Content   string `json:"content"`
	Preview   string `json:"preview"`
	SourceApp string `json:"source_app,omitempty"`
	Pinned    bool   `json:"pinned"`
	CreatedAt int64  `json:"created_at"`
	UsedAt    int64  `json:"used_at"`
}

// DocSource represents a configured local knowledge or personal directory root.
type DocSource struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RootPath   string `json:"root_path"`
	SourceType string `json:"source_type"` // notes | personal_dir
	Enabled    bool   `json:"enabled"`
	LastScan   int64  `json:"last_scan"`
}

// DocFile represents an indexed document's extracted text and metadata.
type DocFile struct {
	Path      string `json:"path"`
	SourceID  string `json:"source_id"`
	FileName  string `json:"file_name"`
	Ext       string `json:"ext"`
	MTime     int64  `json:"mtime"`
	SizeBytes int64  `json:"size_bytes"`
	Content   string `json:"content"`
}

// DocFileMeta holds lightweight incremental-scan state for a file.
type DocFileMeta struct {
	MTime     int64
	SizeBytes int64
}

// DocSearchHit represents a full-text document search result.
type DocSearchHit struct {
	Path       string `json:"path"`
	FileName   string `json:"file_name"`
	Ext        string `json:"ext"`
	SourceID   string `json:"source_id"`
	SourceType string `json:"source_type"`
	Snippet    string `json:"snippet"`
	MTime      int64  `json:"mtime"`
}

// MemoryCandidate represents an auto-extracted personal memory awaiting user review.
type MemoryCandidate struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Content   string `json:"content"`
	SessionID string `json:"session_id"`
	Status    string `json:"status"` // pending | accepted | dismissed
	CreatedAt int64  `json:"created_at"`
}

// BatchOpItem represents a single file action inside a two-phase batch operation.
type BatchOpItem struct {
	Action     string `json:"action"` // rename | move | trash
	Src        string `json:"src"`
	Dst        string `json:"dst,omitempty"`
	BackupPath string `json:"backup_path,omitempty"`
	SizeBytes  int64  `json:"size_bytes,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// BatchOpRecord represents a persisted preview/applied/undone batch operation.
type BatchOpRecord struct {
	OpID      string        `json:"op_id"`
	Title     string        `json:"title"`
	Items     []BatchOpItem `json:"items"`
	Status    string        `json:"status"` // pending | applied | undone
	CreatedAt int64         `json:"created_at"`
}

// AssistantDB wraps the unified pure-Go SQLite FTS5 store (assistant.db).
//
// 存储归属（P3）：本库只放 app 业务表（剪贴板/文档索引/
// 个人画像/记忆/待办，清单见 core store.AppBusinessTables）；
// 会话/Run/presenter 快照等运行态归 core，经 store.Bundle
// 窄接口访问，不在此建表、不直连 core 表。新业务功能进
// 本库，新运行态功能走 Bundle，存量不迁移。
type AssistantDB struct {
	db *sql.DB
	mu sync.Mutex
}

// OpenAssistantDB opens or initializes the SQLite FTS5 database at dbPath.
func OpenAssistantDB(dbPath string) (*AssistantDB, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, fmt.Errorf("assistant_db: empty path")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("assistant_db: mkdir: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("assistant_db: open: %w", err)
	}
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("assistant_db: %s: %w", p, err)
		}
	}

	// 剪贴板/记忆等私有数据：db 及 WAL/SHM 一律 0600，存量文件打开即修正。
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(dbPath + suffix); err == nil && info.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(dbPath+suffix, 0o600)
		}
	}
	if err := initAssistantSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("assistant_db: init schema: %w", err)
	}
	return &AssistantDB{db: db}, nil
}

// Close closes the underlying SQLite connection.
func (a *AssistantDB) Close() error {
	if a == nil || a.db == nil {
		return nil
	}
	return a.db.Close()
}

func initAssistantSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS clipboard_items (
			id         TEXT PRIMARY KEY,
			hash       TEXT UNIQUE NOT NULL,
			kind       TEXT NOT NULL,
			content    TEXT NOT NULL,
			preview    TEXT NOT NULL,
			source_app TEXT DEFAULT '',
			pinned     INTEGER DEFAULT 0,
			created_at INTEGER NOT NULL,
			used_at    INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_clipboard_used ON clipboard_items(pinned DESC, used_at DESC);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS clipboard_fts USING fts5(
			item_id UNINDEXED,
			tokens,
			tokenize='unicode61'
		);`,
		`CREATE TABLE IF NOT EXISTS doc_sources (
			id          TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			root_path   TEXT UNIQUE NOT NULL,
			source_type TEXT NOT NULL,
			enabled     INTEGER DEFAULT 1,
			last_scan   INTEGER DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS doc_files (
			path       TEXT PRIMARY KEY,
			source_id  TEXT NOT NULL,
			file_name  TEXT NOT NULL,
			ext        TEXT NOT NULL,
			mtime      INTEGER NOT NULL,
			size_bytes INTEGER NOT NULL,
			content    TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_doc_files_source ON doc_files(source_id);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS doc_files_fts USING fts5(
			path UNINDEXED,
			tokens,
			tokenize='unicode61'
		);`,
		`CREATE TABLE IF NOT EXISTS memory_candidates (
			id         TEXT PRIMARY KEY,
			category   TEXT NOT NULL,
			content    TEXT NOT NULL,
			session_id TEXT NOT NULL,
			status     TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS batch_ops (
			op_id      TEXT PRIMARY KEY,
			title      TEXT NOT NULL,
			items_json TEXT NOT NULL,
			status     TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);`,
	}
	// 个人画像/记忆/待办表 + schema_version（见 personal.go）。
	stmts = append(stmts, personalSchemaStmts...)
	// 本地日历表 + 存量 personal_todos 补 reminded_at 列（见 calendar.go）。
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}
	return ensureCalendarSchema(db)
}

// ExpandCJKForFTS preprocesses text for FTS5(unicode61): ASCII/alphanumeric words
// are kept intact (lowercased), while contiguous Han character runs are expanded
// into space-separated 2-grams so 2+ char Chinese queries match via FTS5 BM25.
func ExpandCJKForFTS(text string) string {
	if text == "" {
		return ""
	}
	var out []string
	var asciiBuf []rune
	var cjkBuf []rune

	flushASCII := func() {
		if len(asciiBuf) > 0 {
			out = append(out, strings.ToLower(string(asciiBuf)))
			asciiBuf = asciiBuf[:0]
		}
	}
	flushCJK := func() {
		n := len(cjkBuf)
		if n == 0 {
			return
		}
		if n == 1 {
			out = append(out, string(cjkBuf))
		} else {
			for i := 0; i < n-1; i++ {
				out = append(out, string(cjkBuf[i:i+2]))
			}
		}
		cjkBuf = cjkBuf[:0]
	}

	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkBuf = append(cjkBuf, r)
		case (r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))) || r == '_':
			flushCJK()
			asciiBuf = append(asciiBuf, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return strings.Join(out, " ")
}

func buildFTSQuery(raw string) (ftsMatch string, useLike bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	runes := []rune(trimmed)
	if len(runes) == 1 {
		return "", true
	}
	expanded := ExpandCJKForFTS(trimmed)
	parts := strings.Fields(expanded)
	if len(parts) == 0 {
		return "", true
	}
	quoted := make([]string, 0, len(parts))
	for _, p := range parts {
		escaped := strings.ReplaceAll(p, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, " "), false
}

// UpsertClipboardItem inserts or refreshes a clipboard item by hash and updates its FTS index.
func (a *AssistantDB) UpsertClipboardItem(item ClipboardItem) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	now := time.Now().Unix()
	if item.CreatedAt == 0 {
		item.CreatedAt = now
	}
	if item.UsedAt == 0 {
		item.UsedAt = now
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingID string
	err = tx.QueryRow(`SELECT id FROM clipboard_items WHERE hash = ?`, item.Hash).Scan(&existingID)
	if err == nil && existingID != "" {
		item.ID = existingID
		_, err = tx.Exec(
			`UPDATE clipboard_items SET kind = ?, content = ?, preview = ?, source_app = ?, used_at = ? WHERE id = ?`,
			item.Kind, item.Content, item.Preview, item.SourceApp, item.UsedAt, existingID,
		)
	} else {
		pinnedInt := 0
		if item.Pinned {
			pinnedInt = 1
		}
		_, err = tx.Exec(
			`INSERT INTO clipboard_items (id, hash, kind, content, preview, source_app, pinned, created_at, used_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			item.ID, item.Hash, item.Kind, item.Content, item.Preview, item.SourceApp, pinnedInt, item.CreatedAt, item.UsedAt,
		)
	}
	if err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM clipboard_fts WHERE item_id = ?`, item.ID); err != nil {
		return err
	}
	tokens := ExpandCJKForFTS(item.Preview + " " + item.Content)
	if tokens != "" {
		if _, err := tx.Exec(`INSERT INTO clipboard_fts (item_id, tokens) VALUES (?, ?)`, item.ID, tokens); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SearchClipboard searches clipboard history with FTS5 (or LIKE for 1-char queries).
func (a *AssistantDB) SearchClipboard(query, kind string, pinnedOnly bool, limit int) ([]ClipboardItem, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	var where []string
	var args []any
	joinFTS := false

	trimmed := strings.TrimSpace(query)
	if trimmed != "" {
		ftsQ, useLike := buildFTSQuery(trimmed)
		if useLike {
			where = append(where, `(c.content LIKE ? OR c.preview LIKE ?)`)
			pat := "%" + trimmed + "%"
			args = append(args, pat, pat)
		} else if ftsQ != "" {
			joinFTS = true
			where = append(where, `clipboard_fts MATCH ?`)
			args = append(args, ftsQ)
		}
	}
	if strings.TrimSpace(kind) != "" && kind != "all" {
		where = append(where, `c.kind = ?`)
		args = append(args, strings.TrimSpace(kind))
	}
	if pinnedOnly {
		where = append(where, `c.pinned = 1`)
	}

	var qb strings.Builder
	qb.WriteString(`SELECT c.id, c.hash, c.kind, c.content, c.preview, c.source_app, c.pinned, c.created_at, c.used_at FROM clipboard_items c `)
	if joinFTS {
		qb.WriteString(`JOIN clipboard_fts ON clipboard_fts.item_id = c.id `)
	}
	if len(where) > 0 {
		qb.WriteString(`WHERE `)
		qb.WriteString(strings.Join(where, " AND "))
		qb.WriteByte(' ')
	}
	if joinFTS {
		qb.WriteString(`ORDER BY c.pinned DESC, bm25(clipboard_fts), c.used_at DESC LIMIT ?`)
	} else {
		qb.WriteString(`ORDER BY c.pinned DESC, c.used_at DESC LIMIT ?`)
	}
	args = append(args, limit)

	rows, err := a.db.Query(qb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []ClipboardItem
	for rows.Next() {
		var it ClipboardItem
		var pinnedInt int
		if err := rows.Scan(&it.ID, &it.Hash, &it.Kind, &it.Content, &it.Preview, &it.SourceApp, &pinnedInt, &it.CreatedAt, &it.UsedAt); err != nil {
			return nil, err
		}
		it.Pinned = pinnedInt != 0
		items = append(items, it)
	}
	return items, rows.Err()
}

// PinClipboard toggles the pinned status of a clipboard item.
func (a *AssistantDB) PinClipboard(id string, pinned bool) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	v := 0
	if pinned {
		v = 1
	}
	res, err := a.db.Exec(`UPDATE clipboard_items SET pinned = ? WHERE id = ?`, v, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("clipboard item not found: %s", id)
	}
	return nil
}

// DeleteClipboard removes a single clipboard item and its FTS entry.
func (a *AssistantDB) DeleteClipboard(id string) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM clipboard_fts WHERE item_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM clipboard_items WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearClipboard clears clipboard history, optionally keeping pinned items.
func (a *AssistantDB) ClearClipboard(keepPinned bool) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if keepPinned {
		if _, err := tx.Exec(`DELETE FROM clipboard_fts WHERE item_id IN (SELECT id FROM clipboard_items WHERE pinned = 0)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM clipboard_items WHERE pinned = 0`); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`DELETE FROM clipboard_fts`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM clipboard_items`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListDocSources returns all configured local document/knowledge sources.
func (a *AssistantDB) ListDocSources() ([]DocSource, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rows, err := a.db.Query(`SELECT id, name, root_path, source_type, enabled, last_scan FROM doc_sources ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocSource
	for rows.Next() {
		var s DocSource
		var enabled int
		if err := rows.Scan(&s.ID, &s.Name, &s.RootPath, &s.SourceType, &enabled, &s.LastScan); err != nil {
			return nil, err
		}
		s.Enabled = enabled != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpsertDocSource inserts or updates a document source by ID or root_path.
func (a *AssistantDB) UpsertDocSource(src DocSource) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	en := 0
	if src.Enabled {
		en = 1
	}
	_, err := a.db.Exec(
		`INSERT INTO doc_sources (id, name, root_path, source_type, enabled, last_scan)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(root_path) DO UPDATE SET
		   name = excluded.name,
		   source_type = excluded.source_type,
		   enabled = excluded.enabled`,
		src.ID, src.Name, src.RootPath, src.SourceType, en, src.LastScan,
	)
	return err
}

// DeleteDocSource deletes a document source and cascades removal of its indexed files.
func (a *AssistantDB) DeleteDocSource(id string) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM doc_files_fts WHERE path IN (SELECT path FROM doc_files WHERE source_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM doc_files WHERE source_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM doc_sources WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateDocSourceLastScan records the last completed scan timestamp for a source.
func (a *AssistantDB) UpdateDocSourceLastScan(id string, ts int64) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.db.Exec(`UPDATE doc_sources SET last_scan = ? WHERE id = ?`, ts, id)
	return err
}

// GetDocFileMtimes returns indexed path -> (mtime, size_bytes) for incremental indexing.
func (a *AssistantDB) GetDocFileMtimes(sourceID string) (map[string]DocFileMeta, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rows, err := a.db.Query(`SELECT path, mtime, size_bytes FROM doc_files WHERE source_id = ?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]DocFileMeta)
	for rows.Next() {
		var p string
		var m DocFileMeta
		if err := rows.Scan(&p, &m.MTime, &m.SizeBytes); err != nil {
			return nil, err
		}
		out[p] = m
	}
	return out, rows.Err()
}

// UpsertDocFile inserts or updates a document file and refreshes its FTS5 tokens.
func (a *AssistantDB) UpsertDocFile(doc DocFile) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec(
		`INSERT INTO doc_files (path, source_id, file_name, ext, mtime, size_bytes, content)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(path) DO UPDATE SET
		   source_id = excluded.source_id,
		   file_name = excluded.file_name,
		   ext = excluded.ext,
		   mtime = excluded.mtime,
		   size_bytes = excluded.size_bytes,
		   content = excluded.content`,
		doc.Path, doc.SourceID, doc.FileName, doc.Ext, doc.MTime, doc.SizeBytes, doc.Content,
	)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM doc_files_fts WHERE path = ?`, doc.Path); err != nil {
		return err
	}
	tokens := ExpandCJKForFTS(doc.FileName + " " + doc.Content)
	if tokens != "" {
		if _, err := tx.Exec(`INSERT INTO doc_files_fts (path, tokens) VALUES (?, ?)`, doc.Path, tokens); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteDocFilesByPaths removes stale document files and their FTS entries.
func (a *AssistantDB) DeleteDocFilesByPaths(paths []string) error {
	if a == nil || a.db == nil || len(paths) == 0 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range paths {
		if _, err := tx.Exec(`DELETE FROM doc_files_fts WHERE path = ?`, p); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM doc_files WHERE path = ?`, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SearchDocs searches indexed document filenames and contents via FTS5 (or LIKE for 1-char queries).
func (a *AssistantDB) SearchDocs(query, sourceType string, limit int) ([]DocSearchHit, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	var where []string
	var args []any
	joinFTS := false

	trimmed := strings.TrimSpace(query)
	if trimmed != "" {
		ftsQ, useLike := buildFTSQuery(trimmed)
		if useLike {
			where = append(where, `(d.file_name LIKE ? OR d.content LIKE ?)`)
			pat := "%" + trimmed + "%"
			args = append(args, pat, pat)
		} else if ftsQ != "" {
			joinFTS = true
			where = append(where, `doc_files_fts MATCH ?`)
			args = append(args, ftsQ)
		}
	}
	if strings.TrimSpace(sourceType) != "" && sourceType != "all" {
		where = append(where, `s.source_type = ?`)
		args = append(args, strings.TrimSpace(sourceType))
	}

	var qb strings.Builder
	qb.WriteString(`SELECT d.path, d.file_name, d.ext, d.source_id, COALESCE(s.source_type, ''), d.content, d.mtime FROM doc_files d LEFT JOIN doc_sources s ON s.id = d.source_id `)
	if joinFTS {
		qb.WriteString(`JOIN doc_files_fts ON doc_files_fts.path = d.path `)
	}
	if len(where) > 0 {
		qb.WriteString(`WHERE `)
		qb.WriteString(strings.Join(where, " AND "))
		qb.WriteByte(' ')
	}
	if joinFTS {
		qb.WriteString(`ORDER BY bm25(doc_files_fts), d.mtime DESC LIMIT ?`)
	} else {
		qb.WriteString(`ORDER BY d.mtime DESC LIMIT ?`)
	}
	args = append(args, limit)

	rows, err := a.db.Query(qb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []DocSearchHit
	for rows.Next() {
		var h DocSearchHit
		var content string
		if err := rows.Scan(&h.Path, &h.FileName, &h.Ext, &h.SourceID, &h.SourceType, &content, &h.MTime); err != nil {
			return nil, err
		}
		h.Snippet = extractDocSnippet(content, trimmed, 180)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func extractDocSnippet(content, query string, maxRunes int) string {
	if content == "" {
		return ""
	}
	runes := []rune(content)
	if len(runes) <= maxRunes {
		return strings.TrimSpace(content)
	}
	if query != "" {
		lowerContent := strings.ToLower(content)
		lowerQ := strings.ToLower(query)
		if byteIdx := strings.Index(lowerContent, lowerQ); byteIdx >= 0 {
			runeIdx := len([]rune(content[:byteIdx]))
			start := runeIdx - maxRunes/3
			if start < 0 {
				start = 0
			}
			end := start + maxRunes
			if end > len(runes) {
				end = len(runes)
			}
			prefix := ""
			suffix := ""
			if start > 0 {
				prefix = "…"
			}
			if end < len(runes) {
				suffix = "…"
			}
			return prefix + strings.TrimSpace(string(runes[start:end])) + suffix
		}
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

// AddMemoryCandidate inserts a pending memory candidate if identical content isn't already pending or accepted.
func (a *AssistantDB) AddMemoryCandidate(c MemoryCandidate) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	if strings.TrimSpace(c.Content) == "" {
		return nil
	}
	if c.CreatedAt == 0 {
		c.CreatedAt = time.Now().Unix()
	}
	if c.Status == "" {
		c.Status = "pending"
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	// 统一去重：已沉淀的长期记忆 + 待审核/已采纳候选都不再重复入队
	// （与 MemoryContentKnown 同口径；此处已持 a.mu，直接查）。
	var count int
	if err := a.db.QueryRow(
		`SELECT
		   (SELECT COUNT(*) FROM personal_memories WHERE content_norm = ?) +
		   (SELECT COUNT(*) FROM memory_candidates
		     WHERE lower(trim(content)) = ? AND status IN ('pending', 'accepted'))`,
		NormalizeMemoryContent(c.Content), NormalizeMemoryContent(c.Content),
	).Scan(&count); err == nil && count > 0 {
		return nil
	}
	_, err := a.db.Exec(
		`INSERT INTO memory_candidates (id, category, content, session_id, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		c.ID, c.Category, c.Content, c.SessionID, c.Status, c.CreatedAt,
	)
	return err
}

// ListMemoryCandidates returns memory candidates filtered by status (or all if empty).
func (a *AssistantDB) ListMemoryCandidates(status string, limit int) ([]MemoryCandidate, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	if limit <= 0 {
		limit = 30
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	var rows *sql.Rows
	var err error
	if strings.TrimSpace(status) != "" {
		rows, err = a.db.Query(
			`SELECT id, category, content, session_id, status, created_at FROM memory_candidates WHERE status = ? ORDER BY created_at DESC LIMIT ?`,
			strings.TrimSpace(status), limit,
		)
	} else {
		rows, err = a.db.Query(
			`SELECT id, category, content, session_id, status, created_at FROM memory_candidates ORDER BY created_at DESC LIMIT ?`,
			limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemoryCandidate
	for rows.Next() {
		var m MemoryCandidate
		if err := rows.Scan(&m.ID, &m.Category, &m.Content, &m.SessionID, &m.Status, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ResolveMemoryCandidate updates a candidate's status to accepted or dismissed and returns it.
func (a *AssistantDB) ResolveMemoryCandidate(id, status string) (*MemoryCandidate, error) {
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
	if _, err := a.db.Exec(`UPDATE memory_candidates SET status = ? WHERE id = ?`, status, id); err != nil {
		return nil, err
	}
	m.Status = status
	return &m, nil
}

// SaveBatchOp persists a batch operation plan for apply/undo.
func (a *AssistantDB) SaveBatchOp(rec BatchOpRecord) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	if rec.CreatedAt == 0 {
		rec.CreatedAt = time.Now().Unix()
	}
	if rec.Status == "" {
		rec.Status = "pending"
	}
	raw, err := json.Marshal(rec.Items)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err = a.db.Exec(
		`INSERT INTO batch_ops (op_id, title, items_json, status, created_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(op_id) DO UPDATE SET
		   title = excluded.title,
		   items_json = excluded.items_json,
		   status = excluded.status`,
		rec.OpID, rec.Title, string(raw), rec.Status, rec.CreatedAt,
	)
	return err
}

// GetBatchOp retrieves a batch operation record by op_id.
func (a *AssistantDB) GetBatchOp(opID string) (*BatchOpRecord, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var rec BatchOpRecord
	var itemsJSON string
	err := a.db.QueryRow(
		`SELECT op_id, title, items_json, status, created_at FROM batch_ops WHERE op_id = ?`,
		opID,
	).Scan(&rec.OpID, &rec.Title, &itemsJSON, &rec.Status, &rec.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("batch op not found: %s", opID)
	}
	_ = json.Unmarshal([]byte(itemsJSON), &rec.Items)
	return &rec, nil
}

// UpdateBatchOpStatus updates the status of a batch operation.
func (a *AssistantDB) UpdateBatchOpStatus(opID, status string) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("assistant_db: not open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.db.Exec(`UPDATE batch_ops SET status = ? WHERE op_id = ?`, status, opID)
	return err
}

// ListBatchOps returns recent batch operations ordered by created_at DESC.
func (a *AssistantDB) ListBatchOps(limit int) ([]BatchOpRecord, error) {
	if a == nil || a.db == nil {
		return nil, fmt.Errorf("assistant_db: not open")
	}
	if limit <= 0 {
		limit = 20
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rows, err := a.db.Query(
		`SELECT op_id, title, items_json, status, created_at FROM batch_ops ORDER BY created_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BatchOpRecord
	for rows.Next() {
		var rec BatchOpRecord
		var itemsJSON string
		if err := rows.Scan(&rec.OpID, &rec.Title, &itemsJSON, &rec.Status, &rec.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(itemsJSON), &rec.Items)
		out = append(out, rec)
	}
	return out, rows.Err()
}
