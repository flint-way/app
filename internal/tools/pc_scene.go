package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flint-way/core/tool"
)

// PCSceneStep 描述场景宏中的单步动作。
type PCSceneStep struct {
	Type   string `json:"type"`   // launch_app | open_url | mute | lock
	Target string `json:"target"` // 应用名或 URL
}

// PCSceneSpec 描述一个自定义电脑场景模式。
type PCSceneSpec struct {
	ID    string        `json:"id"`
	Name  string        `json:"name"`
	Desc  string        `json:"desc"`
	Steps []PCSceneStep `json:"steps"`
}

// PCSceneMacroTool 支持一键执行、保存和列举个人电脑场景模式（如上班模式/专注模式）。
type PCSceneMacroTool struct {
	ConfigPath string
}

func (t *PCSceneMacroTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategorySystem,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *PCSceneMacroTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_scene_macro",
		Description: "个人电脑场景模式宏：一键执行或自定义组合动作（如「上班模式」「专注模式」「下班模式」）。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list", "run", "save", "delete"},
					"description": "操作类型：list 列出场景，run 执行场景，save 保存场景，delete 删除场景",
				},
				"id": map[string]any{
					"type":        "string",
					"description": "场景 ID（如 work / focus / offwork）",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "场景名称（save 时必填）",
				},
				"desc": map[string]any{
					"type":        "string",
					"description": "场景说明",
				},
				"steps": map[string]any{
					"type":        "array",
					"description": "动作步骤数组（type: launch_app|open_url|mute|lock, target: 目标）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func defaultScenes() []PCSceneSpec {
	return []PCSceneSpec{
		{
			ID:   "work",
			Name: "上班模式",
			Desc: "打开常用办公浏览器与工作区",
			Steps: []PCSceneStep{
				{Type: "open_url", Target: "https://github.com"},
			},
		},
		{
			ID:   "focus",
			Name: "专注模式",
			Desc: "一键静音，进入免打扰专注工作",
			Steps: []PCSceneStep{
				{Type: "mute"},
			},
		},
		{
			ID:   "offwork",
			Name: "下班锁定",
			Desc: "一键锁屏离开工位",
			Steps: []PCSceneStep{
				{Type: "lock"},
			},
		},
	}
}

func (t *PCSceneMacroTool) resolvePath() string {
	if t.ConfigPath != "" {
		return t.ConfigPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "scenes.json")
}

func (t *PCSceneMacroTool) loadScenes() []PCSceneSpec {
	raw, err := os.ReadFile(t.resolvePath())
	if err != nil {
		return defaultScenes()
	}
	var doc struct {
		Scenes []PCSceneSpec `json:"scenes"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Scenes) == 0 {
		return defaultScenes()
	}
	return doc.Scenes
}

func (t *PCSceneMacroTool) saveScenes(scenes []PCSceneSpec) error {
	p := t.resolvePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(map[string]any{"scenes": scenes}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, raw, 0o644)
}

func (t *PCSceneMacroTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action string        `json:"action"`
		ID     string        `json:"id"`
		Name   string        `json:"name"`
		Desc   string        `json:"desc"`
		Steps  []PCSceneStep `json:"steps"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}

	scenes := t.loadScenes()
	switch args.Action {
	case "list":
		b, _ := json.MarshalIndent(map[string]any{"scenes": scenes}, "", "  ")
		return string(b), nil
	case "save":
		id := strings.TrimSpace(args.ID)
		if id == "" || strings.TrimSpace(args.Name) == "" {
			return "", fmt.Errorf("id 和 name 不能为空")
		}
		spec := PCSceneSpec{ID: id, Name: strings.TrimSpace(args.Name), Desc: args.Desc, Steps: args.Steps}
		replaced := false
		for i := range scenes {
			if scenes[i].ID == id {
				scenes[i] = spec
				replaced = true
				break
			}
		}
		if !replaced {
			scenes = append(scenes, spec)
		}
		if err := t.saveScenes(scenes); err != nil {
			return "", err
		}
		return "已保存场景模式: " + spec.Name, nil
	case "delete":
		id := strings.TrimSpace(args.ID)
		next := make([]PCSceneSpec, 0, len(scenes))
		for _, s := range scenes {
			if s.ID != id {
				next = append(next, s)
			}
		}
		if err := t.saveScenes(next); err != nil {
			return "", err
		}
		return "已删除场景: " + id, nil
	case "run":
		id := strings.TrimSpace(args.ID)
		var target *PCSceneSpec
		for i := range scenes {
			if scenes[i].ID == id || strings.EqualFold(scenes[i].Name, id) {
				target = &scenes[i]
				break
			}
		}
		if target == nil {
			return "", fmt.Errorf("未找到场景: %s", id)
		}
		sysCtrl := &PCSystemControlTool{}
		var logs []string
		for _, st := range target.Steps {
			switch st.Type {
			case "launch_app":
				msg, err := launchAppByName(st.Target)
				if err != nil {
					logs = append(logs, fmt.Sprintf("启动 %s 失败: %v", st.Target, err))
				} else {
					logs = append(logs, msg)
				}
			case "open_url":
				msg, err := sysCtrl.Execute(ctx, fmt.Sprintf(`{"action":"open_url","url":%q}`, st.Target))
				if err != nil {
					logs = append(logs, fmt.Sprintf("打开 %s 失败: %v", st.Target, err))
				} else {
					logs = append(logs, msg)
				}
			case "mute":
				msg, _ := sysCtrl.Execute(ctx, `{"action":"volume_mute"}`)
				logs = append(logs, msg)
			case "lock":
				msg, _ := sysCtrl.Execute(ctx, `{"action":"lock"}`)
				logs = append(logs, msg)
			}
		}
		return fmt.Sprintf("已执行场景「%s」:\n- %s", target.Name, strings.Join(logs, "\n- ")), nil
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
