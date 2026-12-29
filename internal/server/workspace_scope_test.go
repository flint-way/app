package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/flint-way/app/internal/tools"
)

// 旧版本把整个主目录当默认工作区存进 projects.json（无显式授权记录）：
// 加载时必须标记需重新授权，applyProjectContext 不得再进 home；
// 用户显式重新绑定后恢复授权。
func TestLegacyHomeProjectNeedsReauth(t *testing.T) {
	srv, h, tmp := newPhase6ATestServer(t)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir")
	}
	legacy := map[string]any{"projects": []map[string]any{
		{"id": "proj-legacy", "name": "12643", "path": home, "created_at": 1, "updated_at": 1},
		{"id": "proj-explicit", "name": "home-explicit", "path": filepath.Join(tmp, "sub"), "path_authorized": true, "created_at": 1, "updated_at": 1},
	}}
	if err := os.MkdirAll(filepath.Join(tmp, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(srv.projectsFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// 模拟重启后首次加载（New 时已加载过空列表）
	srv.projMu.Lock()
	srv.projLoaded = false
	srv.projects = nil
	srv.projMu.Unlock()

	rec := doJSONReq(t, h, http.MethodGet, "/api/projects", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/projects status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Projects []ProjectSpec `json:"projects"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var legacyProj *ProjectSpec
	for i := range listResp.Projects {
		if listResp.Projects[i].ID == "proj-legacy" {
			legacyProj = &listResp.Projects[i]
		}
	}
	if legacyProj == nil || !legacyProj.NeedsReauth {
		t.Fatalf("legacy home project must be marked needs_reauth, got %+v", legacyProj)
	}

	// 切到该项目：工作区回落默认目录，绝不进 home
	srv.applyProjectContext("proj-legacy")
	if wd := srv.currentWorkDir(); tools.IsHomeDir(wd) || !tools.IsDefaultWorkspaceDir(wd) {
		t.Fatalf("needs-reauth project must fall back to default workspace, got %s", wd)
	}
	// 无项目独立对话：同样回落默认目录
	srv.applyProjectContext("")
	if wd := srv.currentWorkDir(); tools.IsHomeDir(wd) || !tools.IsDefaultWorkspaceDir(wd) {
		t.Fatalf("zero-binding must use default workspace, got %s", wd)
	}

	// 用户显式重新绑定（哪怕还是 home）= 明确授权，清除标记
	rec = doJSONReq(t, h, http.MethodPut, "/api/projects", map[string]any{
		"id": "proj-legacy", "path": home,
	})
	if rec.Code != 200 {
		t.Fatalf("POST /api/projects/update status=%d body=%s", rec.Code, rec.Body.String())
	}
	var upd struct {
		Project ProjectSpec `json:"project"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &upd); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	if upd.Project.NeedsReauth || !upd.Project.PathAuthorized {
		t.Fatalf("explicit re-bind must authorize, got %+v", upd.Project)
	}
}
