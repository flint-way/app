package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// 通用个人助理定位：项目 = 一件事，可绑文件夹也可不绑；旧 projects.json 迁移不丢。
func TestProjectsUnboundAndMigration(t *testing.T) {
	srv := newAppStateTestServer(t)
	tmp := t.TempDir()
	projFile := filepath.Join(tmp, "projects.json")
	boundDir := filepath.Join(tmp, "装修资料")
	if err := os.MkdirAll(boundDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 旧格式混合：字符串路径 + 带 path 对象 + 不绑文件夹的新项目 + 文件夹已消失的项目
	legacy := map[string]any{"projects": []any{
		boundDir,
		map[string]any{"id": "proj_trip", "name": "去大理旅行", "instructions": "预算 5000"},
		map[string]any{"id": "proj_gone", "name": "旧汇报", "path": filepath.Join(tmp, "不存在了")},
	}}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(projFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	srv.projectsFile = projFile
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

	got := list()
	if len(got) != 3 {
		t.Fatalf("迁移后应保留 3 个项目，实际 %d: %+v", len(got), got)
	}
	byName := map[string]ProjectSpec{}
	for _, p := range got {
		byName[p.Name] = p
		if p.ID == "" {
			t.Fatalf("项目缺 id: %+v", p)
		}
	}
	if byName["去大理旅行"].Path != "" {
		t.Fatalf("不绑文件夹的项目 path 应为空: %+v", byName["去大理旅行"])
	}
	if byName["旧汇报"].Path == "" {
		t.Fatalf("文件夹消失的项目应保留记录待重绑: %+v", byName["旧汇报"])
	}

	// 新建不绑文件夹的项目
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects",
		bytes.NewBufferString(`{"name":"季度汇报"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST 无 path 项目 = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Project ProjectSpec `json:"project"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Project.Path != "" || created.Project.Name != "季度汇报" {
		t.Fatalf("新建项目异常: %+v", created.Project)
	}

	// 给它绑文件夹，再解绑；项目本身都在
	put := func(body string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/projects", bytes.NewBufferString(body)))
		return rec.Code
	}
	otherDir := filepath.Join(tmp, "汇报素材")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"id": created.Project.ID, "path": otherDir})
	if code := put(string(body)); code != http.StatusOK {
		t.Fatalf("绑定文件夹 = %d", code)
	}
	body, _ = json.Marshal(map[string]any{"id": created.Project.ID, "path": ""})
	if code := put(string(body)); code != http.StatusOK {
		t.Fatalf("解绑文件夹 = %d", code)
	}
	// 绑到已被别的项目占用的文件夹应冲突
	body, _ = json.Marshal(map[string]any{"id": created.Project.ID, "path": boundDir})
	if code := put(string(body)); code != http.StatusConflict {
		t.Fatalf("重复绑定应 409，实际 %d", code)
	}
	if len(list()) != 4 {
		t.Fatalf("绑定/解绑不应增删项目: %+v", list())
	}
}
