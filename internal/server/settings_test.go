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
	"time"
)

func TestSettingsGenerateMigrateAndHotReload(t *testing.T) {
	srv := newAppStateTestServer(t)
	tmp := t.TempDir()
	srv.settingsPath = filepath.Join(tmp, "settings.json")
	srv.petStatePath = filepath.Join(tmp, "pet_state.json")
	srv.personalDir = tmp
	h := srv.Handler()

	// 老用户散落配置：app_state 里已有偏好
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/app/state",
		bytes.NewBufferString(`{"theme":"light","scale":1.15,"pro_mode":true,"quiet_hours_enabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch app state = %d: %s", rec.Code, rec.Body.String())
	}

	// 首次 GET 生成完整 settings.json 并迁入旧值
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Settings              Settings `json:"settings"`
		Path                  string   `json:"path"`
		RestartRequiredFields []string `json:"restart_required_fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Settings.Appearance.Theme != "light" || resp.Settings.Appearance.Scale != 1.15 ||
		!resp.Settings.Appearance.ProMode || !resp.Settings.Proactive.QuietHoursEnabled {
		t.Fatalf("旧配置未迁入: %+v", resp.Settings)
	}
	if !resp.Settings.General.Onboarded {
		t.Fatal("老用户应自动标记已引导，不弹新手向导")
	}
	if resp.Settings.General.DefaultView != "today" || resp.Settings.Shortcuts.QuickAsk == "" ||
		resp.Settings.Layout.RightTab == "" {
		t.Fatalf("默认值不完整: %+v", resp.Settings)
	}
	if len(resp.RestartRequiredFields) == 0 {
		t.Fatal("应标注需重启字段")
	}
	raw, err := os.ReadFile(srv.settingsPath)
	if err != nil {
		t.Fatal("settings.json 未落盘:", err)
	}
	for _, key := range []string{`"general"`, `"model"`, `"agent"`, `"proactive"`, `"perception"`,
		`"automation"`, `"extensions"`, `"pet"`, `"appearance"`, `"shortcuts"`, `"advanced"`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("settings.json 缺分类 %s", key)
		}
	}

	// PATCH 分类补丁 + 敏感项剔除
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/settings",
		bytes.NewBufferString(`{"general":{"default_view":"chat"},"model":{"default_model":"m1","api_key":"sk-secret"},"agent":{"master_mode_default":true}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings = %d: %s", rec.Code, rec.Body.String())
	}
	raw, _ = os.ReadFile(srv.settingsPath)
	if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "api_key") {
		t.Fatal("敏感项进了 settings.json 明文")
	}
	st := srv.snapshotSettings()
	if st.General.DefaultView != "chat" || st.Model.DefaultModel != "m1" || !st.Agent.MasterModeDefault {
		t.Fatalf("补丁未生效: %+v", st)
	}

	// 手改文件热生效
	var edited map[string]any
	_ = json.Unmarshal(raw, &edited)
	edited["appearance"].(map[string]any)["theme"] = "dark"
	edited["general"].(map[string]any)["default_view"] = "today"
	out, _ := json.MarshalIndent(edited, "", "  ")
	if err := os.WriteFile(srv.settingsPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(srv.settingsPath, future, future)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	st = srv.snapshotSettings()
	if st.Appearance.Theme != "dark" || st.General.DefaultView != "today" {
		t.Fatalf("手改未热生效: %+v", st.Appearance)
	}
	// 镜像回 app_state
	if app := srv.snapshotAppState(); app.Theme != "dark" {
		t.Fatalf("未镜像回 app_state: %+v", app)
	}
}

func TestSettingsApprovalReminderDefaultOnLegacyKeyAndToggle(t *testing.T) {
	srv := newAppStateTestServer(t)
	tmp := t.TempDir()
	srv.settingsPath = filepath.Join(tmp, "settings.json")
	srv.petStatePath = filepath.Join(tmp, "pet_state.json")
	srv.personalDir = tmp
	h := srv.Handler()

	// settings.json 没有审批提醒键时，默认开（右栏非常驻）
	if err := os.WriteFile(srv.settingsPath, []byte(`{"version":1,"agent":{"default_perm":"ask"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := srv.snapshotSettings(); !st.Agent.ApprovalReminder {
		t.Fatal("settings.json 缺 approval_reminder 时应默认开")
	}

	// 旧键 approval_modal 仍可读（迁移兼容），且落盘只写新键
	srv2 := newAppStateTestServer(t)
	srv2.settingsPath = filepath.Join(tmp, "settings-legacy.json")
	srv2.petStatePath = filepath.Join(tmp, "pet_state.json")
	srv2.personalDir = tmp
	if err := os.WriteFile(srv2.settingsPath, []byte(`{"version":1,"agent":{"approval_modal":false}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := srv2.snapshotSettings(); st.Agent.ApprovalReminder {
		t.Fatal("旧键 approval_modal=false 应迁移为 approval_reminder=false")
	}

	// 关掉后落盘且不被 normalize 顶回去（PATCH 旧键同样翻译）
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/settings",
		bytes.NewBufferString(`{"agent":{"approval_modal":false}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings = %d: %s", rec.Code, rec.Body.String())
	}
	if st := srv.snapshotSettings(); st.Agent.ApprovalReminder {
		t.Fatal("PATCH 旧键 approval_modal=false 未生效")
	}
	raw, err := os.ReadFile(srv.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"approval_reminder": false`) {
		t.Fatalf("approval_reminder 未落盘: %s", raw)
	}
	if strings.Contains(string(raw), "approval_modal") {
		t.Fatalf("落盘不应再写旧键 approval_modal: %s", raw)
	}
}
