package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManageSettingsPersonaRoundTrip(t *testing.T) {
	srv := &Server{settingsPath: filepath.Join(t.TempDir(), "settings.json")}
	tool := &manageSettingsTool{srv: srv}
	ctx := context.Background()

	out, err := tool.Execute(ctx, `{"action":"get"}`)
	if err != nil || !strings.Contains(out, "未设置") {
		t.Fatalf("get empty persona: %q %v", out, err)
	}
	if _, err := tool.Execute(ctx, `{"action":"set_persona","persona":"你叫小花，回复先给结论。"}`); err != nil {
		t.Fatal(err)
	}
	// 落盘 settings.json 且重启（新 Server 读同一文件）仍在。
	raw, err := os.ReadFile(srv.settingsPath)
	if err != nil || !strings.Contains(string(raw), "小花") {
		t.Fatalf("persona not persisted: %s %v", raw, err)
	}
	srv2 := &Server{settingsPath: srv.settingsPath}
	if got := srv2.snapshotSettings().Agent.Persona; !strings.Contains(got, "小花") {
		t.Fatalf("persona not reloaded: %q", got)
	}
	// 注入系统提示。
	srv2.baseSystemPrompt = "BASE"
	if prompt := srv2.personalPromptLocked(); !strings.Contains(prompt, "用户自定义人设") || !strings.Contains(prompt, "小花") {
		t.Fatalf("persona not in system prompt: %s", prompt)
	}
	// 清除恢复默认。
	if _, err := tool.Execute(ctx, `{"action":"clear_persona"}`); err != nil {
		t.Fatal(err)
	}
	if got := srv.snapshotSettings().Agent.Persona; got != "" {
		t.Fatalf("persona not cleared: %q", got)
	}
	// 空人设与未知 action 明确报错，不静默。
	if _, err := tool.Execute(ctx, `{"action":"set_persona","persona":"  "}`); err == nil {
		t.Fatal("empty persona must error")
	}
	if _, err := tool.Execute(ctx, `{"action":"bogus"}`); err == nil {
		t.Fatal("unknown action must error")
	}
	// 自动反问开关。
	if _, err := tool.Execute(ctx, `{"action":"set_auto_interview","enabled":false}`); err != nil {
		t.Fatal(err)
	}
	if srv.snapshotSettings().Agent.AutoInterview {
		t.Fatal("auto_interview not turned off")
	}
}

func TestManageSettingsSelfModify(t *testing.T) {
	srv := &Server{settingsPath: filepath.Join(t.TempDir(), "settings.json"), defaultBaseSystemPrompt: "DEFAULT_BASE"}
	tool := &manageSettingsTool{srv: srv}
	ctx := context.Background()
	tool.Execute(ctx, `{"action":"set_persona","persona":"规则一"}`)
	if _, err := tool.Execute(ctx, `{"action":"append_persona","persona":"规则二"}`); err != nil { t.Fatal(err) }
	if got := srv.snapshotSettings().Agent.Persona; got != "规则一\n规则二" { t.Fatalf("append: %q", got) }
	if _, err := tool.Execute(ctx, `{"action":"set_system_prompt","system_prompt":"CUSTOM_BASE"}`); err != nil { t.Fatal(err) }
	srv2 := &Server{settingsPath: srv.settingsPath}
	if got := srv2.snapshotSettings().Agent.SystemPrompt; got != "CUSTOM_BASE" { t.Fatalf("persist: %q", got) }
	if !strings.Contains(srv.baseSystemPrompt, "CUSTOM_BASE") { t.Fatalf("base not applied: %q", srv.baseSystemPrompt) }
	if _, err := tool.Execute(ctx, `{"action":"clear_system_prompt"}`); err != nil { t.Fatal(err) }
	if srv.baseSystemPrompt != "DEFAULT_BASE" || srv.snapshotSettings().Agent.SystemPrompt != "" { t.Fatal("clear not restored") }
	if _, err := tool.Execute(ctx, `{"action":"set_setting","key":"appearance.theme","value":"light"}`); err != nil { t.Fatal(err) }
	if srv.snapshotSettings().Appearance.Theme != "light" { t.Fatal("theme not set") }
	if _, err := tool.Execute(ctx, `{"action":"set_setting","key":"model.api_key","value":"x"}`); err == nil { t.Fatal("secret key must reject") }
	if !strings.Contains(tool.Definition().Description, "请求权限") { t.Fatal("description must say request permission") }
	if tool.Metadata().DefaultTier != "L1_ELEVATED" { t.Fatal("must be approval tier") }
}
