package server

// 数据安全回归：
// 1. 损坏 JSON 不再静默变空+被空状态覆盖：原文件改名 *.corrupt-<ts>
//    备份（内容原样）、铃铛 notice 告警，后续保存写新文件不动备份。
// 2. projects.json 重复 ID 不再留悬空路径索引 panic；legacy string
//    路径不存在保留项目标 NeedsReauth，不静默删除。
// 3. 保存失败 handler 回 500（前端 toast），不假装成功。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func corruptBackups(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestCorruptProjectsFileBackedUpNotOverwritten(t *testing.T) {
	tmp := t.TempDir()
	projFile := filepath.Join(tmp, "projects.json")
	corrupt := `{"projects":[{"id":"proj_x","name":"旅行"` // 半截 JSON
	if err := os.WriteFile(projFile, []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{projectsFile: projFile, bellService: bellService{bellPath: filepath.Join(tmp, "bell_notices.json")}}

	srv.projMu.Lock()
	srv.loadProjectsLocked()
	if len(srv.projects) != 0 {
		srv.projMu.Unlock()
		t.Fatalf("损坏文件应以空列表继续，实际 %+v", srv.projects)
	}
	// 后续保存（空状态）只能写新文件，绝不能覆盖被备份的原内容。
	if err := srv.saveProjectsLocked(); err != nil {
		srv.projMu.Unlock()
		t.Fatalf("备份后保存新文件应成功: %v", err)
	}
	srv.projMu.Unlock()

	backups := corruptBackups(t, projFile)
	if len(backups) != 1 {
		t.Fatalf("应恰有一份 .corrupt- 备份，实际 %v", backups)
	}
	raw, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != corrupt {
		t.Fatalf("备份内容被改动: %q", raw)
	}
	raw, err = os.ReadFile(projFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"projects": []`) {
		t.Fatalf("新 projects.json 应为空列表，实际 %s", raw)
	}

	// 铃铛 notice 已投递（同步 flush 等异步队列排空）。
	srv.flushCorruptNotices()
	state := srv.bellState()
	if len(state.Notices) != 1 || !strings.Contains(state.Notices[0].Title, "损坏") ||
		!strings.Contains(state.Notices[0].Body, filepath.Base(backups[0])) {
		t.Fatalf("应有一条损坏备份铃铛提醒，实际 %+v", state.Notices)
	}
}

func TestCorruptSettingsAndMCPFilesBackedUp(t *testing.T) {
	tmp := t.TempDir()
	settingsFile := filepath.Join(tmp, "settings.json")
	mcpFile := filepath.Join(tmp, "mcp_servers.json")
	for _, f := range []string{settingsFile, mcpFile} {
		if err := os.WriteFile(f, []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := &Server{
		settingsPath: settingsFile,
		mcpService:   mcpService{mcpConfigPath: mcpFile},
		bellService:  bellService{bellPath: filepath.Join(tmp, "bell_notices.json")},
	}

	srv.settingsMu.Lock()
	srv.loadSettingsLocked()
	srv.settingsMu.Unlock()
	if got := corruptBackups(t, settingsFile); len(got) != 1 {
		t.Fatalf("settings.json 应被备份，实际 %v", got)
	}

	srv.mcpMu.Lock()
	srv.loadMCPLocked()
	if len(srv.mcpSpecs) != 0 {
		srv.mcpMu.Unlock()
		t.Fatalf("损坏 mcp_servers.json 应以空列表继续，实际 %+v", srv.mcpSpecs)
	}
	if err := srv.saveMCPLocked(); err != nil {
		srv.mcpMu.Unlock()
		t.Fatalf("备份后保存应成功: %v", err)
	}
	srv.mcpMu.Unlock()
	if got := corruptBackups(t, mcpFile); len(got) != 1 {
		t.Fatalf("mcp_servers.json 应被备份，实际 %v", got)
	}
	raw, err := os.ReadFile(corruptBackups(t, mcpFile)[0])
	if err != nil || string(raw) != "{not json" {
		t.Fatalf("mcp 备份内容应原样保留，实际 %q err=%v", raw, err)
	}
	srv.flushCorruptNotices()
	if got := len(srv.bellState().Notices); got != 2 {
		t.Fatalf("两份损坏文件应各有一条铃铛提醒，实际 %d 条", got)
	}
}

func TestProjectsDuplicateIDNoPanic(t *testing.T) {
	tmp := t.TempDir()
	dirA := filepath.Join(tmp, "a")
	dirB := filepath.Join(tmp, "b")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	projFile := filepath.Join(tmp, "projects.json")
	// 重复 ID（不同路径）后跟一条同路径 B 的正常项目：
	// 旧实现给被跳过的重复条目登记了悬空路径索引，
	// 第三条 merge 时 list[keptIdx] 越界 panic。
	content := `{"projects":[` +
		`{"id":"proj_dup","name":"A","path":` + quoteJSON(dirA) + `,"path_authorized":true},` +
		`{"id":"proj_dup","name":"B","path":` + quoteJSON(dirB) + `,"instructions":"重复条目的说明","path_authorized":true},` +
		`{"id":"proj_b","name":"B2","path":` + quoteJSON(dirB) + `,"path_authorized":true}` +
		`]}`
	if err := os.WriteFile(projFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{projectsFile: projFile, bellService: bellService{bellPath: filepath.Join(tmp, "bell.json")}}
	srv.projMu.Lock()
	srv.loadProjectsLocked() // 不得 panic
	projects := append([]ProjectSpec(nil), srv.projects...)
	srv.projMu.Unlock()

	if len(projects) != 2 {
		t.Fatalf("重复 ID 应合并、路径 B 项目保留，共 2 个，实际 %+v", projects)
	}
	if projects[0].ID != "proj_dup" || projects[0].Instructions != "重复条目的说明" {
		t.Fatalf("重复 ID 条目信息应并入保留项目，实际 %+v", projects[0])
	}
	if projects[1].ID != "proj_b" {
		t.Fatalf("路径 B 项目应正常保留，实际 %+v", projects[1])
	}
}

func TestProjectsLegacyMissingPathKeptNeedsReauth(t *testing.T) {
	tmp := t.TempDir()
	projFile := filepath.Join(tmp, "projects.json")
	missing := filepath.Join(tmp, "gone", "trip")
	content := `{"projects":[` + quoteJSON(missing) + `]}`
	if err := os.WriteFile(projFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{projectsFile: projFile, bellService: bellService{bellPath: filepath.Join(tmp, "bell.json")}}
	srv.projMu.Lock()
	srv.loadProjectsLocked()
	projects := append([]ProjectSpec(nil), srv.projects...)
	srv.projMu.Unlock()

	if len(projects) != 1 {
		t.Fatalf("legacy 路径不存在应保留项目，实际 %+v", projects)
	}
	if !projects[0].NeedsReauth || projects[0].Path != missing {
		t.Fatalf("保留项目应标 NeedsReauth 且路径不变，实际 %+v", projects[0])
	}
	// 迁移落盘后项目仍在（不被空列表覆盖删除）。
	raw, err := os.ReadFile(projFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "trip") {
		t.Fatalf("落盘后项目不应消失，实际 %s", raw)
	}
}

func TestSettingsPatchSaveFailureReturns500(t *testing.T) {
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{
		// 父路径是普通文件：MkdirAll/写临时文件必然失败。
		settingsPath: filepath.Join(blocker, "settings.json"),
		appStatePath: filepath.Join(tmp, "app_state.json"),
		petStatePath: filepath.Join(tmp, "pet_state.json"),
		personalDir:  tmp,
		bellService:  bellService{bellPath: filepath.Join(tmp, "bell.json")},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/settings",
		strings.NewReader(`{"general":{"language":"en"}}`))
	srv.handleSettingsPatch(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("保存失败应回 500，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "保存设置失败") {
		t.Fatalf("500 应带可 toast 的 error，实际 %s", rec.Body.String())
	}
}

func quoteJSON(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}
