package capability

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestWellFormed(t *testing.T) {
	if len(Manifest) < 20 {
		t.Fatalf("manifest too small: %d entries", len(Manifest))
	}
	seen := map[string]bool{}
	for _, c := range Manifest {
		if c.ID == "" || c.Name == "" || c.Category == "" || c.Entry == "" || c.Usage == "" || c.Anchor == "" {
			t.Errorf("incomplete entry: %+v", c)
		}
		if seen[c.ID] {
			t.Errorf("duplicate id %q", c.ID)
		}
		seen[c.ID] = true
	}
	// 任务点名的功能必须在清单里。
	for _, id := range []string{
		"time-travel", "replay", "bell", "master-mode", "interview",
		"automation", "perception-memory", "extensions-mcp", "pet",
		"settings", "projects", "conversations", "approval", "steps",
		"right-rail", "preview", "terminal",
		// P0 工具补齐：已注册工具必须在清单里有入口与用法。
		"clipboard", "open-target", "todo-reminder", "file-batch", "notify", "image-gen",
	} {
		if ByID(id) == nil {
			t.Errorf("missing capability %q", id)
		}
	}
}

func TestPromptContainsReplayEntryAndRules(t *testing.T) {
	p := Prompt()
	for _, want := range []string{
		PromptMarker,
		"轨迹回放", "高级模式", "右栏「轨迹回放」", // 入口
		"历史运行轨迹", "对比", // 用法
		"时间旅行", "铃铛任务中心", "主人模式", "先问清再做",
		"绝不能说没有",  // 清单内功能不得否认
		"绝不能说做不了", // 有工具必须直接调用，不得推给用户手动
		"clipboard", "open_target", "manage_todo", "pc_file_batch", "notify", "generate_image", "manage_mcp",
		"due_at", "recurrence", // 提醒用法
		"不要断言",       // 清单外不得断言不存在
		"默认不自动唤起",    // 右栏默认不唤起
		"产出文件时才自动打开", // 有文件产出才开预览
		"设置大弹框",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	// 稳定前缀必须逐字稳定：两次生成一致。
	if Prompt() != p {
		t.Fatal("Prompt() not deterministic")
	}
}

func TestEnsureIdempotent(t *testing.T) {
	once := Ensure("BASE")
	if !strings.HasPrefix(once, "BASE") || !strings.Contains(once, "轨迹回放") {
		t.Fatalf("Ensure did not append manifest: %q", once[:min(80, len(once))])
	}
	if Ensure(once) != once {
		t.Fatal("Ensure not idempotent")
	}
	if got := Ensure(""); !strings.Contains(got, PromptMarker) {
		t.Fatal("Ensure on empty prompt lost manifest")
	}
}

func TestStateNote(t *testing.T) {
	note := StateNote(State{ProMode: false, MasterMode: true, DefaultPerm: "ask",
		PerceptionOn: []string{"前台应用"}})
	for _, want := range []string{"高级模式=关", "设置→外观开启", "主人模式=开", "感知=前台应用"} {
		if !strings.Contains(note, want) {
			t.Errorf("state note missing %q: %s", want, note)
		}
	}
	if note := StateNote(State{}); !strings.Contains(note, "感知=全关") {
		t.Errorf("empty state should report perception all-off: %s", note)
	}
}

// TestAnchorsExistInFrontend 防清单与实现脱节：每条功能的入口标识
// 必须真实存在于 frontend/src。入口改名/删除时这里失败，提醒同步清单。
func TestAnchorsExistInFrontend(t *testing.T) {
	root := filepath.Join("..", "..", "frontend", "src")
	var corpus strings.Builder
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !(strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".ts")) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		corpus.Write(raw)
		corpus.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatalf("read frontend src: %v", err)
	}
	src := corpus.String()
	if len(src) == 0 {
		t.Fatal("frontend corpus empty")
	}
	for _, c := range Manifest {
		if !strings.Contains(src, c.Anchor) {
			t.Errorf("capability %q anchor %q not found in frontend/src — 入口已改名/删除？同步更新 manifest", c.ID, c.Anchor)
		}
	}
}
