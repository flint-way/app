package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
)

func newAutomationPetTestServer(t *testing.T) *Server {
	t.Helper()
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(&localtools.Time{})
	srv := New(ag, "desktop")
	tmp := t.TempDir()
	srv.appStatePath = filepath.Join(tmp, "app_state.json")
	srv.schedPath = filepath.Join(tmp, "schedules.json")
	srv.automationDir = tmp
	srv.petStatePath = filepath.Join(tmp, "pet_state.json")
	t.Cleanup(srv.Close)
	return srv
}

func TestClipboardClassifierAndHistory(t *testing.T) {
	srv := newAutomationPetTestServer(t)

	if kind, _ := ClassifyClipboardText("https://github.com/flint-way/app"); kind != "url" {
		t.Fatalf("expected url, got %s", kind)
	}
	if kind, _ := ClassifyClipboardText("panic: runtime error: invalid memory address"); kind != "error" {
		t.Fatalf("expected error, got %s", kind)
	}
	if kind, _ := ClassifyClipboardText(`{"hello":"world"}`); kind != "json" {
		t.Fatalf("expected json, got %s", kind)
	}
	en := strings.Repeat("This is a long English paragraph for testing automatic translation suggestion. ", 3)
	if kind, _ := ClassifyClipboardText(en); kind != "english" {
		t.Fatalf("expected english, got %s", kind)
	}

	var mu sync.Mutex
	var events []string
	srv.SetEventSink(func(name string, data any) {
		mu.Lock()
		events = append(events, name)
		mu.Unlock()
	})
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/automation/clipboard/toggle", bytes.NewBufferString(`{"enabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle clipboard = %d", rec.Code)
	}

	entry, added := srv.ProcessClipboardText("https://example.com/docs")
	if !added || entry.Kind != "url" {
		t.Fatalf("expected added url entry, got added=%v %+v", added, entry)
	}
	// 相同文本应去重
	if _, dup := srv.ProcessClipboardText("https://example.com/docs"); dup {
		t.Fatalf("expected duplicate clipboard text ignored")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 || events[0] != "desktop:clipboard_suggest" {
		t.Fatalf("expected desktop:clipboard_suggest event, got %+v", events)
	}
}

func TestFolderArchiverAndUndo(t *testing.T) {
	srv := newAutomationPetTestServer(t)
	h := srv.Handler()

	srcDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(srcDir, "report.pdf"), []byte("pdf"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "photo.png"), []byte("png"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "partial.crdownload"), []byte("tmp"), 0o644)

	body, _ := json.Marshal(map[string]any{
		"name":       "测试下载归档",
		"source_dir": srcDir,
		"auto_watch": false,
		"enabled":    true,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/automation/archive/rules", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert rule = %d: %s", rec.Code, rec.Body.String())
	}
	var ruleResp struct {
		Rule ArchiveRule `json:"rule"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ruleResp)

	// 1. Dry-run 不移动真实文件
	dryOp, err := srv.RunArchiveRule(ruleResp.Rule.ID, true)
	if err != nil || len(dryOp.Moves) != 2 {
		t.Fatalf("expected 2 dry-run moves, got %d (%v)", len(dryOp.Moves), err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "report.pdf")); err != nil {
		t.Fatalf("dry-run should not move report.pdf")
	}

	// 2. 真实归档（跳过 .crdownload）
	op, err := srv.RunArchiveRule(ruleResp.Rule.ID, false)
	if err != nil || len(op.Moves) != 2 {
		t.Fatalf("expected 2 moves, got %d (%v)", len(op.Moves), err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "文档", "report.pdf")); err != nil {
		t.Fatalf("expected report.pdf moved to 文档/")
	}
	if _, err := os.Stat(filepath.Join(srcDir, "partial.crdownload")); err != nil {
		t.Fatalf("expected .crdownload untouched")
	}

	// 3. 一键撤回
	restored, err := srv.UndoArchiveOperation(op.ID)
	if err != nil || restored != 2 {
		t.Fatalf("expected 2 restored, got %d (%v)", restored, err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "report.pdf")); err != nil {
		t.Fatalf("expected report.pdf restored to original path")
	}
}

func TestPetStateMachineAndToolMapping(t *testing.T) {
	srv := newAutomationPetTestServer(t)

	st, bubble := PetStateForTool("read_file", "main.go:1-20")
	if st != "reading" || !strings.Contains(bubble, "main.go") {
		t.Fatalf("unexpected reading mapping: %s %q", st, bubble)
	}
	st, _ = PetStateForTool("run_command", "go test")
	if st != "working" {
		t.Fatalf("expected working, got %s", st)
	}

	var mu sync.Mutex
	var lastEvent string
	srv.SetEventSink(func(name string, data any) {
		mu.Lock()
		lastEvent = name
		mu.Unlock()
	})
	srv.SetPetState("thinking", "思考中…", "", "")

	mu.Lock()
	ev := lastEvent
	mu.Unlock()
	if ev != "pet:state" {
		t.Fatalf("expected pet:state event, got %q", ev)
	}
}
