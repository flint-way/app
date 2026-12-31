package runtime

import (
	"strings"
	"testing"
)

// TestDesktopPromptCoversP0Tools 桌面系统提示必须点名已注册的 P0
// 工具及用法（clipboard/open_target/manage_todo 提醒/pc_file_batch/
// notify），并带「绝不能说做不了」句式，防 agent 对自家工具装不会。
func TestDesktopPromptCoversP0Tools(t *testing.T) {
	p := composeDesktopPrompt("/tmp/ws")
	for _, want := range []string{
		"clipboard", "open_target", "pc_file_batch", "notify",
		"manage_todo", "due_at", "recurrence",
		"app_control", "generate_image", "manage_mcp",
		"绝不能说做不了",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("desktop prompt missing %q", want)
		}
	}
}
