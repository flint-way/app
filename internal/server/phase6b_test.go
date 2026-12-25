package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flint-way/app/internal/store"
)

func TestPhase6B_ScenesAndBatchHTTP(t *testing.T) {
	srv, h, tmp := newPhase6ATestServer(t)

	// 1. Scenes list
	rec := doJSONReq(t, h, http.MethodGet, "/api/scenes", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "上班模式") {
		t.Fatalf("GET /api/scenes failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Batch apply + undo via HTTP
	workDir := filepath.Join(tmp, "batch_dir")
	_ = os.MkdirAll(workDir, 0o755)
	src := filepath.Join(workDir, "draft.txt")
	dst := filepath.Join(workDir, "v2_draft.txt")
	_ = os.WriteFile(src, []byte("hello"), 0o644)

	bt := srv.newBatchTool()
	previewOut, err := bt.Execute(t.Context(), `{"phase":"preview","action":"rename","dir":`+mustJSONStr(workDir)+`,"prefix":"v2_"}`)
	if err != nil {
		t.Fatal(err)
	}
	var previewRec store.BatchOpRecord
	_ = json.Unmarshal([]byte(previewOut), &previewRec)

	rec = doJSONReq(t, h, http.MethodPost, "/api/batch/apply", map[string]any{"op_id": previewRec.OpID})
	if rec.Code != 200 {
		t.Fatalf("POST /api/batch/apply failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("expected %s after apply: %v", dst, err)
	}

	rec = doJSONReq(t, h, http.MethodPost, "/api/batch/undo", map[string]any{"op_id": previewRec.OpID})
	if rec.Code != 200 {
		t.Fatalf("POST /api/batch/undo failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected %s restored after undo: %v", src, err)
	}
}

func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
