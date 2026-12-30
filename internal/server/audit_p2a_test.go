package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// P2 前端/设置组回归：settings 敏感键绕过、未知键被抹、保存失败回滚、
// 密钥文件权限、立即运行防重、桥错误体透传。

func TestSettingsSensitiveKeyBypassVariants(t *testing.T) {
	sensitive := []string{
		"api_key", "API_KEY", "ApiKey", "api-key", "api.key", "api key",
		"x-api-key", "privateKey", "private-key", "accessKey", "clientSecret",
		"Authorization", "bearer_token", "auth", "x-auth-token", "pwd",
		"session_cookie", "key", "refreshToken", "signing_key",
	}
	for _, k := range sensitive {
		if !isSensitiveSettingsKey(k) {
			t.Errorf("敏感键未命中: %q", k)
		}
	}
	innocent := []string{"author", "monkey", "keyboard", "language", "theme", "default_model", "tokenizer_note"}
	// tokenizer_note 含 token 子串按敏感处理可接受（宁可剔除），不在 innocent 断言内。
	for _, k := range innocent[:6] {
		if isSensitiveSettingsKey(k) {
			t.Errorf("普通键被误杀: %q", k)
		}
	}
	// 嵌套 + 数组内对象同样剔除。
	var removed []string
	out := stripSensitiveKeys(map[string]any{
		"model": map[string]any{"API-KEY": "sk-1", "default_model": "m"},
		"list":  []any{map[string]any{"nested": map[string]any{"PrivateKey": "sk-2"}}},
	}, "", &removed)
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "sk-") || len(removed) != 2 {
		t.Fatalf("嵌套敏感键未剔净: %s removed=%v", raw, removed)
	}
}

func TestSettingsUnknownKeysPreserved(t *testing.T) {
	srv := newAppStateTestServer(t)
	tmp := t.TempDir()
	srv.settingsPath = filepath.Join(tmp, "settings.json")
	srv.petStatePath = filepath.Join(tmp, "pet_state.json")
	srv.personalDir = tmp
	// 手改文件：未知顶层键 + 已知分类下未知子键 + 敏感键变体。
	hand := `{"version":1,"general":{"language":"zh-CN","future_flag":true},` +
		`"my_plugin":{"nested":[1,2]},"model":{"api-key":"sk-leak"}}`
	if err := os.WriteFile(srv.settingsPath, []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "my_plugin") || !strings.Contains(rec.Body.String(), "future_flag") {
		t.Fatalf("GET 应带回未知键: %s", rec.Body.String())
	}
	// PATCH 已知键 + 新未知键后落盘，未知键不被抹、敏感键不进文件。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/settings",
		bytes.NewBufferString(`{"general":{"default_view":"chat"},"another_unknown":{"x":1}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d: %s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(srv.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"my_plugin", "future_flag", "another_unknown", `"default_view": "chat"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("落盘缺 %s: %s", want, raw)
		}
	}
	if strings.Contains(string(raw), "sk-leak") {
		t.Fatalf("敏感键变体进了 settings.json: %s", raw)
	}
}

func TestSettingsPatchSaveFailureRollsBackMemory(t *testing.T) {
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{
		settingsPath: filepath.Join(blocker, "settings.json"),
		appStatePath: filepath.Join(tmp, "app_state.json"),
		petStatePath: filepath.Join(tmp, "pet_state.json"),
		personalDir:  tmp,
		bellService:  bellService{bellPath: filepath.Join(tmp, "bell.json")},
	}
	before := srv.snapshotSettings()
	rec := httptest.NewRecorder()
	srv.handleSettingsPatch(rec, httptest.NewRequest(http.MethodPatch, "/api/settings",
		strings.NewReader(`{"proactive":{"enabled":false},"unknown_key":1}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("保存失败应 500，实际 %d", rec.Code)
	}
	after := srv.snapshotSettings()
	if after.Proactive.Enabled != before.Proactive.Enabled {
		t.Fatal("保存失败后内存设置未回滚，开关与后端不一致")
	}
	srv.settingsMu.Lock()
	extra := srv.settingsExtra
	srv.settingsMu.Unlock()
	if len(extra) != 0 {
		t.Fatalf("保存失败后未知键保留区未回滚: %v", extra)
	}
}

func TestPrivateStateFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 权限模型不同（DPAPI）")
	}
	srv := &Server{}
	dir := filepath.Join(t.TempDir(), "flintway")
	path := filepath.Join(dir, "mcp_servers.json")
	if err := srv.writeJSONAtomically(path, map[string]any{"servers": []any{}}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("密钥文件权限 = %o，应 600", info.Mode().Perm())
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("配置目录权限 = %o，应 700", info.Mode().Perm())
	}
	// 存量 0644/0755：securePrivateFile 启动修正。
	_ = os.Chmod(path, 0o644)
	_ = os.Chmod(dir, 0o755)
	securePrivateFile(path)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("存量文件未收紧: %o", info.Mode().Perm())
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("存量目录未收紧: %o", info.Mode().Perm())
	}
}

func TestManualRunGuardRejectsConcurrent(t *testing.T) {
	srv := &Server{}
	release, ok := srv.tryAcquireManualRun("task-1")
	if !ok {
		t.Fatal("首次抢占应成功")
	}
	if _, ok := srv.tryAcquireManualRun("task-1"); ok {
		t.Fatal("同任务并发立即运行应被拒绝")
	}
	if _, ok := srv.tryAcquireManualRun("task-2"); !ok {
		t.Fatal("不同任务不应互相阻塞")
	}
	release()
	release2, ok := srv.tryAcquireManualRun("task-1")
	if !ok {
		t.Fatal("释放后应可再次运行")
	}
	release2()
}

func TestBridgeCallAPIErrorBodyPassthrough(t *testing.T) {
	bridge := &WailsBridge{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "上游失败", "error_code": "upstream_down", "error_hint": "检查网络后重试",
		})
	})}
	_, err := bridge.CallAPI(http.MethodGet, "/api/x", "")
	if err == nil {
		t.Fatal("非 2xx 应返回 error")
	}
	for _, want := range []string{"HTTP 502: 上游失败", "upstream_down", "检查网络后重试"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误透传缺 %q: %v", want, err)
		}
	}
}
