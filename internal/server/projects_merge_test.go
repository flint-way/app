package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 项目归属三修：
// 1. 新用户零默认项目；切换工作区不自动建项目（旧逻辑按目录名自动建，
//    切过 app/web/server 就冒出同名项目）。
// 2. 同路径重复项目加载时合并，对话迁移到保留项目不丢；
//    不同路径的同名项目保留（界面显示路径消歧）。
// 3. 同路径重复建项目 409，不静默覆盖。
func TestProjectsNoAutoCreateAndSamePathMerge(t *testing.T) {
	srv := newAppStateTestServer(t)
	tmp := t.TempDir()
	projFile := filepath.Join(tmp, "projects.json")
	metaFile := filepath.Join(tmp, "sessions_meta.json")
	srv.projectsFile = projFile
	srv.sessMetaFile = metaFile
	h := srv.Handler()

	list := func() []ProjectSpec {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/projects = %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Projects []ProjectSpec `json:"projects"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Projects
	}

	// 新用户：没有 projects.json → 零项目，没有任何默认项目。
	if got := list(); len(got) != 0 {
		t.Fatalf("新用户应零项目，实际 %+v", got)
	}

	// 切换工作区不自动建项目。
	workDir := filepath.Join(tmp, "server")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srv.rememberWorkspace(workDir)
	if got := list(); len(got) != 0 {
		t.Fatalf("切换工作区不应自动建项目，实际 %+v", got)
	}
	if srv.getActiveProjectID() != "" {
		t.Fatalf("未绑项目的目录切换后当前项目应为空，实际 %q", srv.getActiveProjectID())
	}

	// 旧数据：同一文件夹两个项目（大小写/尾斜杠差异）+ 另一个同名不同路径。
	otherServer := filepath.Join(tmp, "other", "server")
	if err := os.MkdirAll(otherServer, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{"projects": []any{
		map[string]any{"id": "proj_keep", "name": "server", "path": workDir, "created_at": 100},
		map[string]any{"id": "proj_dup", "name": "server", "path": strings.ToUpper(workDir) + string(filepath.Separator),
			"instructions": "重复项目上的说明", "created_at": 50},
		map[string]any{"id": "proj_other", "name": "server", "path": otherServer},
	}}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(projFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{
		"session_projects": map[string]string{"sess_a": "proj_dup", "sess_b": "proj_other"},
	})
	if err := os.WriteFile(metaFile, meta, 0o644); err != nil {
		t.Fatal(err)
	}
	// 模拟重启后首次加载。
	srv.projMu.Lock()
	srv.projLoaded = false
	srv.projects = nil
	srv.projMu.Unlock()
	srv.sessMu.Lock()
	srv.sessMetaLoaded = false
	srv.sessProjects = nil
	srv.sessMu.Unlock()

	got := list()
	if len(got) != 2 {
		t.Fatalf("同路径应合并为 1 个、不同路径同名保留，共 2 个，实际 %d: %+v", len(got), got)
	}
	var kept *ProjectSpec
	for i := range got {
		if got[i].ID == "proj_keep" {
			kept = &got[i]
		}
		if got[i].ID == "proj_dup" {
			t.Fatalf("重复项目应被合并掉: %+v", got)
		}
	}
	if kept == nil || kept.Instructions != "重复项目上的说明" || kept.CreatedAt != 50 {
		t.Fatalf("合并应保留说明与最早创建时间: %+v", kept)
	}
	// 对话迁移：proj_dup 下的对话改归 proj_keep，proj_other 的不动。
	srv.sessMu.Lock()
	srv.ensureSessionMetaLocked()
	if srv.sessProjects["sess_a"] != "proj_keep" || srv.sessProjects["sess_b"] != "proj_other" {
		t.Fatalf("对话迁移异常: %+v", srv.sessProjects)
	}
	srv.sessMu.Unlock()

	// 切到已绑项目目录：标为当前项目，不新建。
	srv.rememberWorkspace(workDir)
	if srv.getActiveProjectID() != "proj_keep" || len(list()) != 2 {
		t.Fatalf("切到已绑目录应激活已有项目: active=%q list=%+v", srv.getActiveProjectID(), list())
	}

	// 同路径重复建项目 → 409 并指出已有项目，不静默改名。
	body, _ := json.Marshal(map[string]any{"name": "又一个 server", "path": workDir})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects", bytes.NewBuffer(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("同路径重复建应 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "不能重复建项目") {
		t.Fatalf("409 应说明原因: %s", rec.Body.String())
	}
	for _, p := range list() {
		if p.ID == "proj_keep" && p.Name != "server" {
			t.Fatalf("重复建不应改已有项目名: %+v", p)
		}
	}
}
