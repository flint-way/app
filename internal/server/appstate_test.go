package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
)

func newAppStateTestServer(t *testing.T) *Server {
	t.Helper()
	ag := agent2.NewAgent()
	ag.Model = "test-model"
	_ = ag.EnableMemorySupport(t.TempDir())
	_ = ag.Register(&localtools.Time{})
	srv := New(ag, "desktop")
	srv.appStatePath = filepath.Join(t.TempDir(), "app_state.json")
	srv.schedPath = filepath.Join(t.TempDir(), "schedules.json")
	t.Cleanup(srv.Close)
	return srv
}

func TestAppStatePersistenceAndTaskHistory(t *testing.T) {
	srv := newAppStateTestServer(t)
	h := srv.Handler()

	// 1. 初始默认值
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/app/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/app/state = %d: %s", rec.Code, rec.Body.String())
	}
	var st AppState
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Theme != "dark" || st.Scale != 1 || st.DefaultPerm != "ask" {
		t.Fatalf("unexpected defaults: %+v", st)
	}

	// 2. PATCH 更新并重新加载验证持久化
	patchBody := `{"theme":"light","scale":1.15,"pro_mode":true,"default_perm":"fast","session_tabs":["s1","s2","s1"]}`
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/app/state", bytes.NewBufferString(patchBody))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/app/state = %d: %s", rec.Code, rec.Body.String())
	}

	// 强制重置内存缓存，验证从磁盘读取
	srv.appStateMu.Lock()
	srv.appStateLoaded = false
	srv.appStateMu.Unlock()

	got := srv.snapshotAppState()
	if got.Theme != "light" || got.Scale != 1.15 || !got.ProMode || got.DefaultPerm != "fast" {
		t.Fatalf("persisted state mismatch: %+v", got)
	}
	if len(got.SessionTabs) != 2 || got.SessionTabs[0] != "s1" || got.SessionTabs[1] != "s2" {
		t.Fatalf("unexpected session tabs: %+v", got.SessionTabs)
	}

	// 3. 记录任务历史
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/app/task-history", bytes.NewBufferString(`{"name":"代码审查"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/app/task-history = %d: %s", rec.Code, rec.Body.String())
	}
	if hist := srv.snapshotAppState().TaskHistory; len(hist) != 1 || hist[0].Name != "代码审查" {
		t.Fatalf("unexpected task history: %+v", hist)
	}
}

func TestExtensionsHubAPI(t *testing.T) {
	srv := newAppStateTestServer(t)
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/extensions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/extensions = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Presets []ExtensionPreset   `json:"presets"`
		Tools   []ExtensionToolItem `json:"tools"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Presets) != 5 || len(resp.Tools) == 0 {
		t.Fatalf("unexpected presets/tools count: %d / %d", len(resp.Presets), len(resp.Tools))
	}

	// 切换预设
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/extensions/presets/browser/toggle", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle preset = %d: %s", rec.Code, rec.Body.String())
	}
	var presetRes struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &presetRes)
	if !presetRes.Enabled {
		t.Fatalf("expected browser preset enabled")
	}

	// 切换工具隐藏
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/extensions/tools/time/toggle", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle tool = %d: %s", rec.Code, rec.Body.String())
	}
	var toolRes struct {
		Hidden bool `json:"hidden"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &toolRes)
	if !toolRes.Hidden {
		t.Fatalf("expected time tool hidden")
	}
}

func TestChatViewModelAndHelpers(t *testing.T) {
	p, sl, el := ExtractToolFileTarget("read_file", `{"path":"a\\b.go","start_line":10,"end_line":40}`)
	if p != "a/b.go" || sl != 10 || el != 40 {
		t.Fatalf("ExtractToolFileTarget mismatch: %q %d %d", p, sl, el)
	}
	if brief := ToolBrief("read_file", `{"path":"a\\b.go","start_line":10,"end_line":40}`); brief != "a/b.go:10-40" {
		t.Fatalf("ToolBrief mismatch: %q", brief)
	}
	if refs := FormatDroppedPathRefs(`D:\repo\app`, []string{`D:\repo\app\main.go`, `C:\other\note.md`}); refs != "@main.go @C:/other/note.md " {
		t.Fatalf("FormatDroppedPathRefs mismatch: %q", refs)
	}

	entries := BuildChatEntries([]agent2.Message{
		{Role: "user", Message: "看看 main.go"},
		{
			Role:      "assistant",
			Reasoning: "先读文件",
			ToolCalls: []agent2.ToolCall{
				{ID: "tc1", Function: agent2.Function{Name: "read_file", Arguments: `{"path":"main.go","start_line":1,"end_line":20}`}},
				{ID: "tc2", Function: agent2.Function{Name: "read_file", Arguments: `{"path":"main.go","start_line":21,"end_line":40}`}},
			},
		},
		{Role: "assistant", Message: "看完了"},
	})
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	raw, _ := json.Marshal(entries[1].Data)
	var turn AssistantTurnVM
	_ = json.Unmarshal(raw, &turn)
	if len(turn.ToolGroups) != 1 || len(turn.ToolGroups[0].Calls) != 2 {
		t.Fatalf("expected 1 grouped read_file with 2 calls, got %+v", turn.ToolGroups)
	}
	if turn.Content != "看完了" || turn.Reasoning != "先读文件" {
		t.Fatalf("unexpected turn content/reasoning: %+v", turn)
	}
}
