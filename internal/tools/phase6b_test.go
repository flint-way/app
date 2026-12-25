package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flint-way/app/internal/store"
)

func TestPhase6B_DocumentWriteAndRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	ctx := context.Background()
	wt := &PCDocumentWriteTool{}

	// 1. XLSX write + ExtractDocumentText round-trip
	xlsxPath := filepath.Join(tmp, "expense.xlsx")
	_, err := wt.Execute(ctx, `{
		"format":"xlsx",
		"path":`+mustJSON(xlsxPath)+`,
		"title":"报销汇总",
		"rows":[["项目","金额"],["高铁票","350.5"],["住宿费","680"]]
	}`)
	if err != nil {
		t.Fatalf("write xlsx: %v", err)
	}
	text, err := ExtractDocumentText(ctx, xlsxPath, 4096)
	if err != nil || !strings.Contains(text, "高铁票") || !strings.Contains(text, "350.5") {
		t.Fatalf("xlsx round-trip failed: text=%q err=%v", text, err)
	}

	// 2. DOCX write + ExtractDocumentText round-trip
	docxPath := filepath.Join(tmp, "summary.docx")
	_, err = wt.Execute(ctx, `{
		"format":"docx",
		"path":`+mustJSON(docxPath)+`,
		"title":"周报总结",
		"paragraphs":["第一项：完成本地检索底座","第二项：完成审批卡片重构"]
	}`)
	if err != nil {
		t.Fatalf("write docx: %v", err)
	}
	text, err = ExtractDocumentText(ctx, docxPath, 4096)
	if err != nil || !strings.Contains(text, "周报总结") || !strings.Contains(text, "本地检索底座") {
		t.Fatalf("docx round-trip failed: text=%q err=%v", text, err)
	}

	// 3. PDF minimal fallback write
	pdfPath := filepath.Join(tmp, "note.pdf")
	if err := writeMinimalPDF(pdfPath, "Flintway Report", []string{"Line 1", "Line 2"}); err != nil {
		t.Fatalf("writeMinimalPDF: %v", err)
	}
	raw, err := os.ReadFile(pdfPath)
	if err != nil || !strings.HasPrefix(string(raw), "%PDF-1.4") {
		t.Fatalf("expected valid PDF header, err=%v", err)
	}
}

func TestPhase6B_FileBatchPreviewApplyUndo(t *testing.T) {
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "files")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(workDir, "a.txt")
	f2 := filepath.Join(workDir, "b.txt")
	_ = os.WriteFile(f1, []byte("same-content"), 0o644)
	_ = os.WriteFile(f2, []byte("same-content"), 0o644)

	db, err := store.OpenAssistantDB(filepath.Join(tmp, "assistant.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	bt := &PCFileBatchTool{
		SavePlanFn:     db.SaveBatchOp,
		GetPlanFn:      db.GetBatchOp,
		UpdateStatusFn: db.UpdateBatchOpStatus,
		TrashBaseDir:   filepath.Join(tmp, "trash"),
	}
	ctx := context.Background()

	// Preview dedupe
	out, err := bt.Execute(ctx, `{"phase":"preview","action":"dedupe","dir":`+mustJSON(workDir)+`}`)
	if err != nil {
		t.Fatalf("preview dedupe: %v", err)
	}
	var rec store.BatchOpRecord
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if len(rec.Items) != 1 || rec.Items[0].Action != "trash" {
		t.Fatalf("expected 1 duplicate item, got %+v", rec.Items)
	}

	// Apply dedupe
	if _, err := bt.Execute(ctx, `{"phase":"apply","op_id":`+mustJSON(rec.OpID)+`}`); err != nil {
		t.Fatalf("apply dedupe: %v", err)
	}
	if _, err := os.Stat(f2); !os.IsNotExist(err) {
		t.Fatalf("expected duplicate %s to be moved to trash", f2)
	}

	// Undo dedupe -> b.txt must be restored
	if _, err := bt.Execute(ctx, `{"phase":"undo","op_id":`+mustJSON(rec.OpID)+`}`); err != nil {
		t.Fatalf("undo dedupe: %v", err)
	}
	data, err := os.ReadFile(f2)
	if err != nil || string(data) != "same-content" {
		t.Fatalf("expected %s restored with original content, err=%v", f2, err)
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
