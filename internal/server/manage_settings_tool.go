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

	"github.com/flint-way/app/internal/capability"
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
			"action=append_persona 在现有人设后追加一条长期规则（persona 传要追加的文本，不覆盖旧的）；" +
			"action=set_system_prompt 整体替换基础系统提示（system_prompt 传全文，能力清单仍会强制注入，重启后保留；优先用 set_persona/append_persona，确需重写默认提示才用）；" +
			"action=clear_system_prompt 恢复默认基础系统提示；" +
			"action=set_setting 改常用设置（key/value：agent.default_perm=readonly|ask|fast|auto、agent.master_mode_default、agent.approval_reminder、appearance.theme=dark|light、appearance.reduce_motion、pet.visible、pet.bubble_enabled、proactive.enabled、automation.enabled）；" +
			"action=set_auto_interview 开关发送前自动反问评估（enabled 传布尔）。" +
			"没有权限或需要批准时，正确做法是调用本工具发起审批卡向用户请求权限，绝不能直接拒绝或说改不了自己；用户批准即执行，拒绝才停下。" +
			"写入会弹审批卡由用户批准——这是向用户请求权限的正常流程，不要因为需要批准就拒绝执行。" +
			"人设修改本轮回复结束后生效，下一条消息起按新人设回复，告诉用户这一点。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"get", "set_persona", "append_persona", "clear_persona", "set_system_prompt", "clear_system_prompt", "set_setting", "set_auto_interview"},
					"description": "操作类型",
				},
				"persona": map[string]any{
					"type":        "string",
					"description": "set_persona 时的新人设/系统提示全文（角色、风格、长期规则写全，会整体替换旧人设）",
				},
				"system_prompt": map[string]any{"type": "string", "description": "set_system_prompt 时的基础系统提示全文"},
				"key":           map[string]any{"type": "string", "description": "set_setting 的设置键（见工具描述白名单）"},
				"value":         map[string]any{"description": "set_setting 的值（布尔或字符串）"},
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
	Enabled      *bool           `json:"enabled"`
	SystemPrompt string          `json:"system_prompt"`
	Key          string          `json:"key"`
	Value        json.RawMessage `json:"value"`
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
		sp := strings.TrimSpace(st.Agent.SystemPrompt)
		if sp == "" {
			sp = "（默认基础系统提示）"
		}
		return fmt.Sprintf("当前人设/系统提示追加：%s\n基础系统提示：%s\n自动反问评估：%v\n默认权限模式：%s\n主人模式默认：%v\n主题：%s",
			persona, sp, st.Agent.AutoInterview, st.Agent.DefaultPerm, st.Agent.MasterModeDefault, st.Appearance.Theme), nil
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
	case "append_persona":
		add := strings.TrimSpace(args.Persona)
		if add == "" {
			return "", fmt.Errorf("persona 不能为空")
		}
		cur := strings.TrimSpace(s.snapshotSettings().Agent.Persona)
		next := add
		if cur != "" {
			next = cur + "\n" + add
		}
		if len([]rune(next)) > 4000 {
			return "", fmt.Errorf("追加后人设超 4000 字，请先 get 精简")
		}
		if err := s.updatePersona(next); err != nil {
			return "", fmt.Errorf("保存人设失败：%w", err)
		}
		return "长期规则已追加到人设，下一条消息起生效。", nil
	case "set_system_prompt", "clear_system_prompt":
		sp := strings.TrimSpace(args.SystemPrompt)
		if args.Action == "set_system_prompt" && sp == "" {
			return "", fmt.Errorf("system_prompt 不能为空；恢复默认用 clear_system_prompt")
		}
		if len([]rune(sp)) > 20000 {
			return "", fmt.Errorf("系统提示太长（上限 20000 字）")
		}
		if err := s.updateSystemPrompt(sp); err != nil {
			return "", fmt.Errorf("保存系统提示失败：%w", err)
		}
		if sp == "" {
			return "已恢复默认基础系统提示，下一条消息起生效（重启后仍为默认）。", nil
		}
		return "基础系统提示已写入 settings.json，能力清单仍强制注入，下一条消息起生效，重启后保留。", nil
	case "set_setting":
		if err := s.updateSettingByKey(args.Key, args.Value); err != nil {
			return "", err
		}
		return fmt.Sprintf("设置 %s 已更新。", args.Key), nil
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


// updateSystemPrompt 持久化基础系统提示并同步（run 中 pending）。
func (s *Server) updateSystemPrompt(sp string) error {
	s.settingsMu.Lock()
	s.loadSettingsLocked()
	prev := s.settings.Agent.SystemPrompt
	s.settings.Agent.SystemPrompt = sp
	if err := s.saveSettingsLocked(); err != nil {
		s.settings.Agent.SystemPrompt = prev
		s.settingsMu.Unlock()
		return err
	}
	s.settingsMu.Unlock()
	s.personalMu.Lock()
	if sp == "" {
		if s.defaultBaseSystemPrompt != "" {
			s.baseSystemPrompt = s.defaultBaseSystemPrompt
		} else {
			s.baseSystemPrompt = capability.Ensure("你是 Flintway 个人助理。")
		}
	} else {
		s.baseSystemPrompt = capability.Ensure(sp)
	}
	s.personalMu.Unlock()
	s.syncPersonalPrompt()
	return nil
}

func (s *Server) updateSettingByKey(key string, raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("value 必填")
	}
	var b bool
	var str string
	isBool := json.Unmarshal(raw, &b) == nil
	isStr := json.Unmarshal(raw, &str) == nil
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	s.loadSettingsLocked()
	prev := s.settings
	switch key {
	case "agent.default_perm":
		if !isStr || (str != "readonly" && str != "ask" && str != "fast" && str != "auto") {
			return fmt.Errorf("agent.default_perm 只能是 readonly|ask|fast|auto")
		}
		s.settings.Agent.DefaultPerm = str
	case "agent.master_mode_default":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Agent.MasterModeDefault = b
	case "agent.approval_reminder":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Agent.ApprovalReminder = b
	case "appearance.theme":
		if !isStr || (str != "dark" && str != "light") { return fmt.Errorf("appearance.theme 只能 dark|light") }
		s.settings.Appearance.Theme = str
	case "appearance.reduce_motion":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Appearance.ReduceMotion = b
	case "pet.visible":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Pet.Visible = b
	case "pet.bubble_enabled":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Pet.BubbleEnabled = b
	case "proactive.enabled":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Proactive.Enabled = b
	case "automation.enabled":
		if !isBool { return fmt.Errorf("value 需布尔") }
		s.settings.Automation.Enabled = b
	default:
		return fmt.Errorf("不支持的设置键 %s（白名单见工具描述）；密钥/模型端点不能经此改", key)
	}
	if err := s.saveSettingsLocked(); err != nil {
		s.settings = prev
		return fmt.Errorf("保存设置失败：%w", err)
	}
	return nil
}
