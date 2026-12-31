package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

// PCSceneStep 描述场景宏中的单步动作。
type PCSceneStep struct {
	Type       string `json:"type"`                  // launch_app | open_url | mute | lock | wait_window | arrange_window | open_path | send_hotkey | agent_prompt
	Target     string `json:"target"`                // 应用名、URL、路径、快捷键或提示词
	Layout     string `json:"layout,omitempty"`      // arrange_window 布局: left | right | center | maximize
	TimeoutSec int    `json:"timeout_sec,omitempty"` // wait_window 超时秒数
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
		DefaultTier: "L2_CRITICAL",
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
					"description": "动作步骤数组（type: launch_app|open_url|mute|lock|wait_window|arrange_window|open_path|send_hotkey|agent_prompt, target: 目标, layout?: 布局）",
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

// ListScenes 返回当前所有已配置场景。
func (t *PCSceneMacroTool) ListScenes() []PCSceneSpec {
	return t.loadScenes()
}

// SaveScene 新增或更新场景。
func (t *PCSceneMacroTool) SaveScene(spec PCSceneSpec) error {
	spec.ID = strings.TrimSpace(spec.ID)
	spec.Name = strings.TrimSpace(spec.Name)
	if spec.ID == "" || spec.Name == "" {
		return fmt.Errorf("id 和 name 不能为空")
	}
	scenes := t.loadScenes()
	replaced := false
	for i := range scenes {
		if scenes[i].ID == spec.ID {
			scenes[i] = spec
			replaced = true
			break
		}
	}
	if !replaced {
		scenes = append(scenes, spec)
	}
	return t.saveScenes(scenes)
}

// DeleteScene 删除指定场景。
func (t *PCSceneMacroTool) DeleteScene(id string) error {
	id = strings.TrimSpace(id)
	scenes := t.loadScenes()
	next := make([]PCSceneSpec, 0, len(scenes))
	for _, s := range scenes {
		if s.ID != id {
			next = append(next, s)
		}
	}
	return t.saveScenes(next)
}

// RunScene 执行指定场景并返回执行日志与待触发的 agent_prompts。
func (t *PCSceneMacroTool) RunScene(ctx context.Context, id string) (string, []string, error) {
	id = strings.TrimSpace(id)
	scenes := t.loadScenes()
	var target *PCSceneSpec
	for i := range scenes {
		if scenes[i].ID == id || strings.EqualFold(scenes[i].Name, id) {
			target = &scenes[i]
			break
		}
	}
	if target == nil {
		return "", nil, fmt.Errorf("未找到场景: %s", id)
	}
	sysCtrl := &PCSystemControlTool{}
	var logs []string
	var prompts []string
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
		case "wait_window":
			timeout := st.TimeoutSec
			if timeout <= 0 {
				timeout = 10
			}
			deadline := time.Now().Add(time.Duration(timeout) * time.Second)
			found := false
			for time.Now().Before(deadline) {
				if runtime.GOOS != "windows" {
					break
				}
				ps := fmt.Sprintf(`(Get-Process | Where-Object { $_.MainWindowHandle -ne 0 -and ($_.Name -like "*%s*" -or $_.MainWindowTitle -like "*%s*") } | Measure-Object).Count`, strings.ReplaceAll(st.Target, "'", "''"), strings.ReplaceAll(st.Target, "'", "''"))
				if out, err := runPS(ctx, ps); err == nil && strings.TrimSpace(out) != "0" {
					found = true
					break
				}
				select {
				case <-ctx.Done():
					break
				case <-time.After(500 * time.Millisecond):
				}
			}
			if found {
				logs = append(logs, fmt.Sprintf("窗口 %s 已就绪", st.Target))
			} else {
				logs = append(logs, fmt.Sprintf("等待窗口 %s 超时", st.Target))
			}
		case "arrange_window":
			msg, err := arrangeWindow(ctx, st.Target, 0, st.Layout, 0)
			if err != nil {
				logs = append(logs, fmt.Sprintf("排版 %s 失败: %v", st.Target, err))
			} else {
				logs = append(logs, msg)
			}
		case "open_path":
			targetPath, err := localtools.ValidateSafeOpenPath(st.Target)
			if err != nil {
				logs = append(logs, fmt.Sprintf("打开路径 %s 被拦截: %v", st.Target, err))
				continue
			}
			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				cmd = exec.Command("cmd", "/c", "start", "", targetPath)
			} else {
				cmd = exec.Command("xdg-open", targetPath)
			}
			if err := cmd.Start(); err != nil {
				logs = append(logs, fmt.Sprintf("打开路径 %s 失败: %v", targetPath, err))
			} else {
				logs = append(logs, "已打开路径: "+targetPath)
			}
		case "send_hotkey":
			if err := localtools.ValidateSafeHotkey(st.Target); err != nil {
				logs = append(logs, fmt.Sprintf("发送快捷键被拦截: %v", err))
				continue
			}
			if runtime.GOOS == "windows" && strings.TrimSpace(st.Target) != "" {
				ps := fmt.Sprintf(`Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.SendKeys]::SendWait('%s')`, strings.ReplaceAll(st.Target, "'", "''"))
				if _, err := runPS(ctx, ps); err != nil {
					logs = append(logs, fmt.Sprintf("发送快捷键失败: %v", err))
				} else {
					logs = append(logs, "已发送快捷键: "+st.Target)
				}
			}
		case "agent_prompt":
			if strings.TrimSpace(st.Target) != "" {
				prompts = append(prompts, strings.TrimSpace(st.Target))
				logs = append(logs, "已触发助理指令: "+strings.TrimSpace(st.Target))
			}
		}
	}
	return fmt.Sprintf("已执行场景「%s」:\n- %s", target.Name, strings.Join(logs, "\n- ")), prompts, nil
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

	switch args.Action {
	case "list":
		b, _ := json.MarshalIndent(map[string]any{"scenes": t.ListScenes()}, "", "  ")
		return string(b), nil
	case "save":
		spec := PCSceneSpec{ID: strings.TrimSpace(args.ID), Name: strings.TrimSpace(args.Name), Desc: args.Desc, Steps: args.Steps}
		if err := t.SaveScene(spec); err != nil {
			return "", err
		}
		return "已保存场景模式: " + spec.Name, nil
	case "delete":
		if err := t.DeleteScene(args.ID); err != nil {
			return "", err
		}
		return "已删除场景: " + strings.TrimSpace(args.ID), nil
	case "run":
		summary, _, err := t.RunScene(ctx, args.ID)
		return summary, err
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
