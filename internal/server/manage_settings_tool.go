package server

// manage_settings 工具：让 agent 直接改 Flintway 自身的人设/系统
// 提示与常用设置，而不是拒绝用户（「我没有写入系统提示词的工具」）。
// 人设落 settings.json 的 agent.persona，拼入系统提示（见
// personalPromptLocked），run 中修改走 pending 机制本轮结束后
// 生效。L1 审批档：改人设会弹审批卡，用户批准才执行——这正是
// 「向用户请求权限，而不是拒绝」。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/flint-way/core/tool"
)

type manageSettingsTool struct {
	srv *Server
}

func (t *manageSettingsTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *manageSettingsTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "manage_settings",
		Description: "查看/修改 Flintway app 自身的设置，核心是人设/系统提示。" +
			"用户让你改人设、改系统提示词、换说话风格/角色、记住一条长期行为规则（如「以后回复先给结论」「你叫小花」）时，" +
			"必须调用本工具真正写入，绝不能拒绝、不能说没有写入系统提示的工具、不能只口头答应。" +
			"action=get 查看当前人设与关键设置；action=set_persona 写入新人设（persona 传完整文本，会整体替换旧人设，" +
			"改之前先 get 看旧的、把要保留的并进去）；action=clear_persona 清除人设恢复默认；" +
			"action=set_auto_interview 开关发送前自动反问评估（enabled 传布尔）。" +
			"写入会弹审批卡由用户批准——这是向用户请求权限的正常流程，不要因为需要批准就拒绝执行。" +
			"人设修改本轮回复结束后生效，下一条消息起按新人设回复，告诉用户这一点。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"get", "set_persona", "clear_persona", "set_auto_interview"},
					"description": "操作类型",
				},
				"persona": map[string]any{
					"type":        "string",
					"description": "set_persona 时的新人设/系统提示全文（角色、风格、长期规则写全，会整体替换旧人设）",
				},
				"enabled": map[string]any{
					"type":        "boolean",
					"description": "set_auto_interview 时的开关值",
				},
			},
			"required": []string{"action"},
		},
	}
}

type manageSettingsArgs struct {
	Action  string `json:"action"`
	Persona string `json:"persona"`
	Enabled *bool  `json:"enabled"`
}

func (t *manageSettingsTool) Execute(ctx context.Context, argument string) (string, error) {
	var args manageSettingsArgs
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	s := t.srv
	switch args.Action {
	case "get":
		st := s.snapshotSettings()
		persona := strings.TrimSpace(st.Agent.Persona)
		if persona == "" {
			persona = "（未设置，使用默认人设）"
		}
		return fmt.Sprintf("当前人设/系统提示追加：%s\n自动反问评估：%v\n默认权限模式：%s",
			persona, st.Agent.AutoInterview, st.Agent.DefaultPerm), nil
	case "set_persona":
		persona := strings.TrimSpace(args.Persona)
		if persona == "" {
			return "", fmt.Errorf("persona 不能为空；要清除人设用 action=clear_persona")
		}
		if len([]rune(persona)) > 4000 {
			return "", fmt.Errorf("人设太长（上限 4000 字），请精简后重试")
		}
		if err := s.updatePersona(persona); err != nil {
			return "", fmt.Errorf("保存人设失败：%w", err)
		}
		return "人设已写入 settings.json（agent.persona），本轮回复结束后生效，下一条消息起按新人设回复。", nil
	case "clear_persona":
		if err := s.updatePersona(""); err != nil {
			return "", fmt.Errorf("清除人设失败：%w", err)
		}
		return "人设已清除，恢复默认人设，本轮回复结束后生效。", nil
	case "set_auto_interview":
		if args.Enabled == nil {
			return "", fmt.Errorf("enabled 必填（true/false）")
		}
		s.settingsMu.Lock()
		s.loadSettingsLocked()
		prev := s.settings.Agent.AutoInterview
		s.settings.Agent.AutoInterview = *args.Enabled
		if err := s.saveSettingsLocked(); err != nil {
			s.settings.Agent.AutoInterview = prev
			s.settingsMu.Unlock()
			return "", fmt.Errorf("保存设置失败：%w", err)
		}
		s.settingsMu.Unlock()
		return fmt.Sprintf("自动反问评估已%s。", map[bool]string{true: "开启", false: "关闭（发送不再评估、直接发）"}[*args.Enabled]), nil
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
