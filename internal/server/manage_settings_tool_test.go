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
