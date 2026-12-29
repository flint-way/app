package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// 存量自动项目清理：疑似自动建的（名字=文件夹名、无说明）进候选，
// 手动/有说明的不进；一键删只删候选且对话回对话区；保留即认领不再提示。
func TestProjectsCleanupAutoCandidates(t *testing.T) {
	srv, h, tmp := newPhase6ATestServer(t)
	mk := func(name string) string {
		d := filepath.Join(tmp, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	legacy := map[string]any{"projects": []map[string]any{
		{"id": "p-app", "name": "app", "path": mk("app")},
		{"id": "p-web", "name": "web", "path": mk("web")},
		{"id": "p-manual", "name": "季度汇报", "path": mk("report"), "source": "manual"},
		{"id": "p-noted", "name": "notes", "path": mk("notes"), "instructions": "我的说明"},
		{"id": "p-topic", "name": "大理旅行"},
	}}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(srv.projectsFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	srv.projLoaded = false
	srv.projects = nil

	list := func() []ProjectSpec {
		rec := doJSONReq(t, h, http.MethodGet, "/api/projects", nil)
		if rec.Code != 200 {
			t.Fatalf("list %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Projects []ProjectSpec `json:"projects"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Projects
	}
	cands := map[string]bool{}
	for _, p := range list() {
		if p.AutoCandidate {
			cands[p.ID] = true
		}
	}
	if !cands["p-app"] || !cands["p-web"] || len(cands) != 2 {
		t.Fatalf("candidates=%v want only p-app/p-web", cands)
	}

	// 对话挂在自动项目下，清理后应回对话区不丢
	srv.sessMu.Lock()
	srv.ensureSessionMetaLocked()
	srv.sessProjects["s1"] = "p-app"
	srv.saveSessionMetaLocked()
	srv.sessMu.Unlock()

	// 先保留 web（认领），再一键删剩余候选
	rec := doJSONReq(t, h, http.MethodPost, "/api/projects/cleanup", map[string]any{"action": "keep", "ids": []string{"p-web"}})
	if rec.Code != 200 {
		t.Fatalf("keep %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSONReq(t, h, http.MethodPost, "/api/projects/cleanup", map[string]any{"action": "delete"})
	if rec.Code != 200 {
		t.Fatalf("delete %d %s", rec.Code, rec.Body.String())
	}
	ids := map[string]ProjectSpec{}
	for _, p := range list() {
		ids[p.ID] = p
		if p.AutoCandidate {
			t.Fatalf("candidate remains after cleanup: %+v", p)
		}
	}
	if _, ok := ids["p-app"]; ok {
		t.Fatal("p-app should be deleted")
	}
	for _, id := range []string{"p-web", "p-manual", "p-noted", "p-topic"} {
		if _, ok := ids[id]; !ok {
			t.Fatalf("%s must survive cleanup", id)
		}
	}
	if ids["p-web"].Source != "manual" {
		t.Fatalf("kept project must be claimed manual, got %+v", ids["p-web"])
	}
	srv.sessMu.Lock()
	pid := srv.sessProjects["s1"]
	srv.sessMu.Unlock()
	if pid != "" {
		t.Fatalf("session must detach to chats, got project %q", pid)
	}
}
