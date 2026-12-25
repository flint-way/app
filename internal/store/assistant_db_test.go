package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAssistantDB_ClipboardSearchAndLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "assistant.db")
	db, err := OpenAssistantDB(dbPath)
	if err != nil {
		t.Fatalf("OpenAssistantDB: %v", err)
	}
	defer db.Close()

	now := time.Now().Unix()
	items := []ClipboardItem{
		{
			ID:        "clip_1",
			Hash:      "h1",
			Kind:      "text",
			Content:   "2026年3月差旅发票汇总表需要周五前提交",
			Preview:   "2026年3月差旅发票汇总表",
			SourceApp: "wps.exe",
			CreatedAt: now - 30,
			UsedAt:    now - 30,
		},
		{
			ID:        "clip_2",
			Hash:      "h2",
			Kind:      "url",
			Content:   "https://example.com/invoice/2026-03",
			Preview:   "https://example.com/invoice/2026-03",
			CreatedAt: now - 20,
			UsedAt:    now - 20,
		},
		{
			ID:        "clip_3",
			Hash:      "h3",
			Kind:      "text",
			Content:   "增值税专票税率核对记录",
			Preview:   "增值税专票税率核对记录",
			CreatedAt: now - 10,
			UsedAt:    now - 10,
		},
	}
	for _, it := range items {
		if err := db.UpsertClipboardItem(it); err != nil {
			t.Fatalf("UpsertClipboardItem(%s): %v", it.ID, err)
		}
	}

	// 1. 2-char Chinese query via FTS5 CJK 2-gram
	res, err := db.SearchClipboard("发票", "", false, 10)
	if err != nil || len(res) != 1 || res[0].ID != "clip_1" {
		t.Fatalf("expected clip_1 for '发票', got %+v, err=%v", res, err)
	}

	// 2. Multi-char Chinese query
	res, err = db.SearchClipboard("差旅发票", "", false, 10)
	if err != nil || len(res) != 1 || res[0].ID != "clip_1" {
		t.Fatalf("expected clip_1 for '差旅发票', got %+v, err=%v", res, err)
	}

	// 3. 1-char query LIKE fallback
	res, err = db.SearchClipboard("税", "", false, 10)
	if err != nil || len(res) != 1 || res[0].ID != "clip_3" {
		t.Fatalf("expected clip_3 for 1-char '税', got %+v, err=%v", res, err)
	}

	// 4. English query
	res, err = db.SearchClipboard("invoice", "url", false, 10)
	if err != nil || len(res) != 1 || res[0].ID != "clip_2" {
		t.Fatalf("expected clip_2 for 'invoice', got %+v, err=%v", res, err)
	}

	// 5. Special FTS5 punctuation in query must not error
	if _, err := db.SearchClipboard(`https://example.com/invoice-2026:test*`, "", false, 10); err != nil {
		t.Fatalf("special punctuation query failed: %v", err)
	}

	// 6. Deduplicate by hash & pin + clear(keepPinned=true)
	if err := db.UpsertClipboardItem(ClipboardItem{
		ID:      "clip_dup",
		Hash:    "h1",
		Kind:    "text",
		Content: "2026年3月差旅发票汇总表需要周五前提交",
		Preview: "2026年3月差旅发票汇总表",
		UsedAt:  now + 10,
	}); err != nil {
		t.Fatalf("Upsert duplicate hash: %v", err)
	}
	if err := db.PinClipboard("clip_1", true); err != nil {
		t.Fatalf("PinClipboard: %v", err)
	}
	if err := db.ClearClipboard(true); err != nil {
		t.Fatalf("ClearClipboard: %v", err)
	}
	res, err = db.SearchClipboard("", "", false, 10)
	if err != nil || len(res) != 1 || res[0].ID != "clip_1" || !res[0].Pinned {
		t.Fatalf("expected only pinned clip_1 after ClearClipboard(true), got %+v, err=%v", res, err)
	}
}

func TestAssistantDB_DocSourcesAndCascadeDelete(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "assistant.db")
	db, err := OpenAssistantDB(dbPath)
	if err != nil {
		t.Fatalf("OpenAssistantDB: %v", err)
	}
	defer db.Close()

	src := DocSource{
		ID:         "src_notes",
		Name:       "Obsidian",
		RootPath:   `D:\Notes`,
		SourceType: "notes",
		Enabled:    true,
	}
	if err := db.UpsertDocSource(src); err != nil {
		t.Fatalf("UpsertDocSource: %v", err)
	}
	if err := db.UpsertDocFile(DocFile{
		Path:      `D:\Notes\报销规范.md`,
		SourceID:  "src_notes",
		FileName:  "报销规范.md",
		Ext:       ".md",
		MTime:     1000,
		SizeBytes: 512,
		Content:   "差旅报销需要在每月25日前提交电子发票与审批单。",
	}); err != nil {
		t.Fatalf("UpsertDocFile: %v", err)
	}

	hits, err := db.SearchDocs("报销", "notes", 10)
	if err != nil || len(hits) != 1 || hits[0].FileName != "报销规范.md" {
		t.Fatalf("expected 1 doc hit for '报销', got %+v, err=%v", hits, err)
	}

	if err := db.DeleteDocSource("src_notes"); err != nil {
		t.Fatalf("DeleteDocSource: %v", err)
	}
	hits, err = db.SearchDocs("报销", "", 10)
	if err != nil || len(hits) != 0 {
		t.Fatalf("expected 0 hits after cascade delete, got %+v, err=%v", hits, err)
	}
}
