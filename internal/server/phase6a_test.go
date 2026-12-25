package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flint-way/app/internal/tools"
	agent2 "github.com/flint-way/core/agent"
)

func newPhase6ATestServer(t *testing.T) (*Server, http.Handler, string) {
	t.Helper()
	tmp := t.TempDir()
	ag := agent2.NewAgent()
	ag.WorkDir = tmp
	_ = ag.SetSystemPrompt("BASE_PROMPT")
	_ = ag.EnableMemorySupport(filepath.Join(tmp, "sessions"))
	ag.ChangeWorkDir = func(dir string) (string, error) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		ag.WorkDir = abs
		return abs, nil
	}

	srv := New(ag, "desktop")
	srv.assistantDBPath = filepath.Join(tmp, "assistant.db")
	srv.projectsFile = filepath.Join(tmp, "projects.json")
	srv.sessMetaFile = filepath.Join(tmp, "sessions_meta.json")
	srv.personalDir = filepath.Join(tmp, "personal")
	srv.automationDir = filepath.Join(tmp, "automation")
	srv.initAssistantStore()
	t.Cleanup(func() { srv.Close() })

	handler := srv.WithHost(NoopHost{})
	return srv, handler, tmp
}

func doJSONReq(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPhase6A_ZeroBindingAndDualTrackProjects(t *testing.T) {
	srv, h, tmp := newPhase6ATestServer(t)

	// 1. Zero-binding startup: workDir must NOT be auto-added to projects
	rec := doJSONReq(t, h, http.MethodGet, "/api/projects", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/projects status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Projects        []ProjectSpec `json:"projects"`
		ActiveProjectID string        `json:"active_project_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode /api/projects: %v", err)
	}
	if len(listResp.Projects) != 0 || listResp.ActiveProjectID != "" {
		t.Fatalf("expected 0 auto-bound projects on startup, got %+v", listResp)
	}

	// 2. Import a project with custom instructions
	projDir := filepath.Join(tmp, "my_project")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec = doJSONReq(t, h, http.MethodPost, "/api/projects", map[string]any{
		"path":         projDir,
		"name":         "我的项目",
		"icon":         "folder",
		"instructions": "请始终使用 Go 1.27 风格回复",
	})
	if rec.Code != 200 {
		t.Fatalf("POST /api/projects status=%d body=%s", rec.Code, rec.Body.String())
	}
	var importResp struct {
		OK      bool        `json:"ok"`
		Project ProjectSpec `json:"project"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &importResp)
	projID := importResp.Project.ID
	if projID == "" || importResp.Project.Name != "我的项目" {
		t.Fatalf("unexpected imported project: %+v", importResp)
	}

	// 3. Create a project-bound session & an independent conversation
	rec = doJSONReq(t, h, http.MethodPost, "/api/sessions", map[string]any{
		"title":      "项目内会话",
		"project_id": projID,
	})
	if rec.Code != 200 {
		t.Fatalf("POST /api/sessions (project) status=%d body=%s", rec.Code, rec.Body.String())
	}
	var projSess struct {
		ID        string `json:"id"`
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &projSess)
	if srv.getActiveProjectID() != projID || !strings.EqualFold(srv.CurrentWorkDir(), projDir) {
		t.Fatalf("expected activeProjectID=%s and workdir=%s, got %s / %s", projID, projDir, srv.getActiveProjectID(), srv.CurrentWorkDir())
	}
	if !strings.Contains(srv.agent.SystemPrompt, "请始终使用 Go 1.27 风格回复") {
		t.Fatalf("expected project instructions in SystemPrompt, got: %s", srv.agent.SystemPrompt)
	}

	rec = doJSONReq(t, h, http.MethodPost, "/api/sessions", map[string]any{
		"title": "独立个人对话",
	})
	if rec.Code != 200 {
		t.Fatalf("POST /api/sessions (independent) status=%d body=%s", rec.Code, rec.Body.String())
	}
	var indSess struct {
		ID        string `json:"id"`
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &indSess)
	if indSess.ProjectID != "" || srv.getActiveProjectID() != "" {
		t.Fatalf("expected unbound independent session, got activeProjectID=%s", srv.getActiveProjectID())
	}
	if strings.Contains(srv.agent.SystemPrompt, "请始终使用 Go 1.27 风格回复") {
		t.Fatalf("project instructions leaked into independent session prompt: %s", srv.agent.SystemPrompt)
	}

	// 4. Pin and move independent session into project, then delete project (must detach, not delete session)
	rec = doJSONReq(t, h, http.MethodPost, "/api/sessions/pin", map[string]any{
		"session_id": indSess.ID,
		"pinned":     true,
	})
	if rec.Code != 200 {
		t.Fatalf("POST /api/sessions/pin status=%d", rec.Code)
	}
	rec = doJSONReq(t, h, http.MethodPost, "/api/sessions/move", map[string]any{
		"session_id": indSess.ID,
		"project_id": projID,
	})
	if rec.Code != 200 || srv.getActiveProjectID() != projID {
		t.Fatalf("expected activeProjectID=%s after move, got %s", projID, srv.getActiveProjectID())
	}

	// Delete project -> session detached back to independent
	rec = doJSONReq(t, h, http.MethodDelete, "/api/projects?id="+projID, nil)
	if rec.Code != 200 {
		t.Fatalf("DELETE /api/projects status=%d", rec.Code)
	}
	if srv.getActiveProjectID() != "" {
		t.Fatalf("expected activeProjectID cleared after project delete")
	}
}

func TestPhase6A_LegacyProjectsMigration(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "legacy_repo")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	projectsFile := filepath.Join(tmp, "projects.json")
	legacyJSON, _ := json.Marshal(map[string]any{"projects": []string{projDir}})
	if err := os.WriteFile(projectsFile, legacyJSON, 0o644); err != nil {
		t.Fatal(err)
	}

	ag := agent2.NewAgent()
	srv := New(ag, "desktop")
	srv.projectsFile = projectsFile
	srv.assistantDBPath = filepath.Join(tmp, "assistant.db")
	srv.initAssistantStore()
	defer srv.Close()

	srv.projMu.Lock()
	srv.loadProjectsLocked()
	got := srv.projects
	srv.projMu.Unlock()

	if len(got) != 1 || got[0].Name != "legacy_repo" || got[0].ID == "" {
		t.Fatalf("expected migrated legacy project, got %+v", got)
	}
}

func TestPhase6A_ClipboardPrivacyAndTools(t *testing.T) {
	srv, h, _ := newPhase6ATestServer(t)

	// Sensitive token & password manager must be filtered
	if _, ok := srv.ProcessClipboardTextWithSource("sk-abcdefghijklmnopqrstuvwxyz123456", "chrome.exe"); ok {
		t.Fatal("expected API key to be filtered")
	}
	if _, ok := srv.ProcessClipboardTextWithSource("my normal text", "1Password.exe"); ok {
		t.Fatal("expected password manager clipboard to be filtered")
	}

	// Normal Chinese & URL entries should persist
	entry, ok := srv.ProcessClipboardTextWithSource("出差高铁报销发票已归档", "notepad.exe")
	if !ok || entry.ID == "" {
		t.Fatal("expected normal text to be accepted")
	}

	rec := doJSONReq(t, h, http.MethodGet, "/api/clipboard/search?q=发票", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "出差高铁报销发票已归档") {
		t.Fatalf("expected clipboard search hit, got %d %s", rec.Code, rec.Body.String())
	}

	// Agent tool: search_clipboard_history
	clipTool := &clipboardSearchTool{srv: srv}
	out, err := clipTool.Execute(context.Background(), `{"query":"报销"}`)
	if err != nil || !strings.Contains(out, "出差高铁报销发票已归档") {
		t.Fatalf("clipboardSearchTool failed: out=%s err=%v", out, err)
	}
}

func TestPhase6A_KnowledgeIndexerAndNoteTools(t *testing.T) {
	srv, h, tmp := newPhase6ATestServer(t)

	notesDir := filepath.Join(tmp, "obsidian_vault")
	if err := os.MkdirAll(filepath.Join(notesDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notesDir, "周报模板.md"), []byte("# 周报\n本周重点完成差旅报销系统联调。"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Hidden .git file must be skipped
	if err := os.WriteFile(filepath.Join(notesDir, ".git", "secret.md"), []byte("差旅报销秘密"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := doJSONReq(t, h, http.MethodPost, "/api/knowledge/sources", map[string]any{
		"name":        "Obsidian",
		"root_path":   notesDir,
		"source_type": "notes",
	})
	if rec.Code != 200 {
		t.Fatalf("POST /api/knowledge/sources status=%d body=%s", rec.Code, rec.Body.String())
	}
	var srcResp struct {
		Source struct {
			ID string `json:"id"`
		} `json:"source"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &srcResp)

	// Synchronous reindex (async initial index may already have indexed it, so scanned==1)
	rec = doJSONReq(t, h, http.MethodPost, "/api/knowledge/reindex", map[string]any{
		"id": srcResp.Source.ID,
	})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"scanned":1`) {
		t.Fatalf("expected 1 scanned file (skipping .git), got %d %s", rec.Code, rec.Body.String())
	}

	// Search via HTTP
	rec = doJSONReq(t, h, http.MethodGet, "/api/knowledge/search?q=差旅报销", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "周报模板.md") {
		t.Fatalf("expected 周报模板.md in search results, got %d %s", rec.Code, rec.Body.String())
	}

	// Search via PCFileSearchTool(mode="content")
	pcSearch := &tools.PCFileSearchTool{ContentSearchFn: srv.searchIndexedDocsForTool}
	searchOut, err := pcSearch.Execute(context.Background(), `{"query":"联调","mode":"content"}`)
	if err != nil || !strings.Contains(searchOut, "周报模板.md") {
		t.Fatalf("PCFileSearchTool content mode failed: out=%s err=%v", searchOut, err)
	}

	// Write note tool + traversal guard
	noteTool := &personalNoteWriteTool{srv: srv}
	if _, err := noteTool.Execute(context.Background(), `{"relative_path":"../escape.md","content":"bad"}`); err == nil {
		t.Fatal("expected path traversal error")
	}
	writeOut, err := noteTool.Execute(context.Background(), `{"relative_path":"会议/架构评审","content":"确定采用 SQLite FTS5 方案"}`)
	if err != nil || !strings.Contains(writeOut, `"ok":true`) {
		t.Fatalf("write_personal_note failed: out=%s err=%v", writeOut, err)
	}

	// Newly written note must be immediately searchable
	knowTool := &personalKnowledgeSearchTool{srv: srv}
	knowOut, err := knowTool.Execute(context.Background(), `{"query":"架构评审"}`)
	if err != nil || !strings.Contains(knowOut, "架构评审.md") {
		t.Fatalf("expected newly written note in search results, got out=%s err=%v", knowOut, err)
	}
}
