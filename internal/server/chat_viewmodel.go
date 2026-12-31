package server

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

// ChatEntryVM 是前端可直接渲染的对话条目视图模型（user | assistant）。
type ChatEntryVM struct {
	Kind string `json:"kind"`
	Data any    `json:"data"`
}

// UserMessageVM 对应前端 UserMessageData。
type UserMessageVM struct {
	ID          string              `json:"id"`
	Content     string              `json:"content"`
	Attachments []agent2.Attachment `json:"attachments"`
	TurnIndex   int                 `json:"turnIndex"`
}

// ToolCallVM 对应前端 ToolCallItem。
type ToolCallVM struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Phase     string `json:"phase"`
	Detail    string `json:"detail,omitempty"`
	Brief     string `json:"brief,omitempty"`
	StartLine *int   `json:"startLine,omitempty"`
	EndLine   *int   `json:"endLine,omitempty"`
	StartedAt int64  `json:"startedAt"`
}

// ToolGroupVM 对应前端 ToolGroup。
type ToolGroupVM struct {
	Key       string       `json:"key"`
	Name      string       `json:"name"`
	FilePath  string       `json:"filePath,omitempty"`
	StartLine *int         `json:"startLine,omitempty"`
	EndLine   *int         `json:"endLine,omitempty"`
	Calls     []ToolCallVM `json:"calls"`
}

// AssistantTurnVM 对应前端 AssistantTurnData。
type AssistantTurnVM struct {
	ID             string        `json:"id"`
	PromptForRetry string        `json:"promptForRetry,omitempty"`
	TurnIndex      int           `json:"turnIndex"`
	Reasoning      string        `json:"reasoning"`
	Content        string        `json:"content"`
	ToolGroups     []ToolGroupVM `json:"toolGroups"`
	Retries        []any         `json:"retries"`
	Status         string        `json:"status"`
	StartedAt      int64         `json:"startedAt"`
}

// ToolMeta 返回工具的中文标签与分类，供前端与扩展中心共用。
func ToolMeta(name string) (label, category string) {
	switch name {
	case "read_file":
		return "读取文件", "fs"
	case "file_info":
		return "文件信息", "fs"
	case "write_file":
		return "写入文件", "fs"
	case "edit_file":
		return "编辑文件", "fs"
	case "delete_file":
		return "删除文件", "fs"
	case "mkdir":
		return "创建目录", "fs"
	case "list_dir":
		return "列出目录", "fs"
	case "find_files":
		return "查找文件", "search"
	case "grep_search":
		return "代码检索", "search"
	case "run_command":
		return "执行命令", "exec"
	case "search_knowledge":
		return "检索知识库", "rag"
	case "update_steps":
		return "更新任务进度", "plan"
	case "ask_user":
		return "向用户提问", "hitl"
	case "pc_system_info":
		return "电脑体检", "pc"
	case "pc_app_control":
		return "软件控制", "pc"
	case "pc_system_control":
		return "系统控制", "pc"
	case "pc_screen_inspect":
		return "屏幕感知", "pc"
	case "pc_file_search":
		return "全盘找文件", "pc"
	case "pc_read_document":
		return "读取文档", "pc"
	case "pc_file_convert":
		return "文件转换", "pc"
	case "clipboard":
		return "剪贴板", "pc"
	case "pc_scene_macro":
		return "场景模式", "pc"
	case "manage_personal_memory":
		return "个人记忆", "personal"
	case "manage_todo":
		return "待办提醒", "personal"
	case "manage_calendar":
		return "本地日历", "personal"
	case "app_control":
		return "操作项目/对话", "personal"
	case "generate_image":
		return "生成图片", "personal"
	case "open_target":
		return "打开文件/链接", "pc"
	case "pc_file_batch":
		return "批量整理文件", "pc"
	case "notify":
		return "发送通知", "personal"
	case "manage_mcp":
		return "接入 MCP", "personal"
	case "manage_settings":
		return "修改人设/设置", "personal"
	default:
		return name, "tool"
	}
}

func parseJSONObject(args string) map[string]any {
	if strings.TrimSpace(args) == "" {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(args), &obj); err != nil {
		return nil
	}
	return obj
}

func toPositiveInt(v any) int {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return int(n)
		}
	case int:
		if n > 0 {
			return n
		}
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 0
}

// ExtractToolFileTarget 从 read_file / file_info 参数中提取文件路径与行号范围。
func ExtractToolFileTarget(name, args string) (path string, startLine, endLine int) {
	if name != "read_file" && name != "file_info" {
		return "", 0, 0
	}
	obj := parseJSONObject(args)
	if obj == nil {
		return "", 0, 0
	}
	rawPath, _ := obj["path"].(string)
	if rawPath == "" {
		rawPath, _ = obj["file_path"].(string)
	}
	p := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	if p == "" {
		return "", 0, 0
	}
	return p, toPositiveInt(obj["start_line"]), toPositiveInt(obj["end_line"])
}

// ToolBrief 生成单行工具调用摘要，统一在 Go 端计算。
func ToolBrief(name, args string) string {
	if strings.TrimSpace(args) == "" {
		return ""
	}
	obj := parseJSONObject(args)
	if obj == nil {
		runes := []rune(args)
		if len(runes) > 48 {
			return string(runes[:48])
		}
		return args
	}
	if cmd, ok := obj["command"].(string); ok && cmd != "" {
		runes := []rune(cmd)
		if len(runes) > 64 {
			return string(runes[:64])
		}
		return cmd
	}
	if p, ok := obj["path"].(string); ok && p != "" {
		p = strings.ReplaceAll(p, "\\", "/")
		sl := toPositiveInt(obj["start_line"])
		el := toPositiveInt(obj["end_line"])
		if name == "read_file" && (sl > 0 || el > 0) {
			if sl == 0 {
				sl = 1
			}
			elStr := ""
			if el > 0 {
				elStr = strconv.Itoa(el)
			}
			return fmt.Sprintf("%s:%d-%s", p, sl, elStr)
		}
		runes := []rune(p)
		if len(runes) > 52 {
			return "…" + string(runes[len(runes)-50:])
		}
		return p
	}
	if fp, ok := obj["file_path"].(string); ok && fp != "" {
		return strings.ReplaceAll(fp, "\\", "/")
	}
	if pat, ok := obj["pattern"].(string); ok && pat != "" {
		return pat
	}
	if q, ok := obj["query"].(string); ok && q != "" {
		return q
	}
	for _, v := range obj {
		s := fmt.Sprint(v)
		runes := []rune(s)
		if len(runes) > 48 {
			return string(runes[:48]) + "…"
		}
		return s
	}
	return ""
}

func intPtrIfPos(v int) *int {
	if v <= 0 {
		return nil
	}
	x := v
	return &x
}

// BuildChatEntries 将会话历史消息归组为前端可直接渲染的 ChatEntryVM 列表。
func BuildChatEntries(msgs []agent2.Message) []ChatEntryVM {
	out := make([]ChatEntryVM, 0, len(msgs))
	userTurnCount := 0 // 下一条用户消息的 0-based 轮次索引（与 core RollbackToUserTurn 同口径）
	lastUserText := ""
	lastUserTurn := -1
	var pending *AssistantTurnVM
	now := time.Now().UnixMilli()

	flush := func() {
		if pending != nil {
			out = append(out, ChatEntryVM{Kind: "assistant", Data: pending})
			pending = nil
		}
	}

	for i, m := range msgs {
		switch m.Role {
		case "tool":
			// 工具结果回填：generate_image 的结果带生成图相对路径，
			// 写回对应工具组 FilePath，历史会话重开也能内嵌预览图
			// （与流式 tool 事件 file_path 同口径）。其余工具结果
			// 不进视图模型（保持原行为）。
			if pending == nil || m.ToolCallID == "" {
				continue
			}
			for gi := range pending.ToolGroups {
				grp := &pending.ToolGroups[gi]
				if grp.Name != "generate_image" {
					continue
				}
				for ci := range grp.Calls {
					if grp.Calls[ci].ID == m.ToolCallID {
						if rel := generatedImageRelPath(m.Message); rel != "" {
							grp.FilePath = rel
						}
						grp.Calls[ci].Detail = m.Message
					}
				}
			}
		case "user":
			flush()
			lastUserText = m.Message
			lastUserTurn = userTurnCount
			userTurnCount++
			atts := m.Attachments
			if atts == nil {
				atts = []agent2.Attachment{}
			}
			out = append(out, ChatEntryVM{
				Kind: "user",
				Data: UserMessageVM{
					ID:          fmt.Sprintf("hist_u_%d", i),
					Content:     m.Message,
					Attachments: atts,
					TurnIndex:   lastUserTurn,
				},
			})
		case "assistant":
			hasText := strings.TrimSpace(m.Message) != "" || strings.TrimSpace(m.Reasoning) != ""
			if !hasText && len(m.ToolCalls) == 0 {
				continue
			}
			if pending == nil {
				pending = &AssistantTurnVM{
					ID:             fmt.Sprintf("hist_a_%d", i),
					PromptForRetry: lastUserText,
					TurnIndex:      lastUserTurn,
					ToolGroups:     []ToolGroupVM{},
					Retries:        []any{},
					Status:         "done",
					StartedAt:      now,
				}
			}
			if m.Reasoning != "" {
				if pending.Reasoning != "" {
					pending.Reasoning += "\n\n"
				}
				pending.Reasoning += m.Reasoning
			}
			for j, tc := range m.ToolCalls {
				name := tc.Function.Name
				if name == "" {
					name = "tool"
				}
				args := tc.Function.Arguments
				if args == "" {
					args = "{}"
				}
				targetPath, sl, el := ExtractToolFileTarget(name, args)
				tcID := tc.ID
				if tcID == "" {
					tcID = fmt.Sprintf("tc_%d_%d", i, j)
				}
				key := "single:" + tcID
				if targetPath != "" {
					key = name + ":" + targetPath
				}
				grpIdx := -1
				if targetPath != "" {
					for k := range pending.ToolGroups {
						if pending.ToolGroups[k].Key == key {
							grpIdx = k
							break
						}
					}
				}
				if grpIdx < 0 {
					pending.ToolGroups = append(pending.ToolGroups, ToolGroupVM{
						Key:       key,
						Name:      name,
						FilePath:  targetPath,
						StartLine: intPtrIfPos(sl),
						EndLine:   intPtrIfPos(el),
						Calls:     []ToolCallVM{},
					})
					grpIdx = len(pending.ToolGroups) - 1
				} else {
					if sl > 0 {
						pending.ToolGroups[grpIdx].StartLine = intPtrIfPos(sl)
					}
					if el > 0 {
						pending.ToolGroups[grpIdx].EndLine = intPtrIfPos(el)
					}
				}
				pending.ToolGroups[grpIdx].Calls = append(pending.ToolGroups[grpIdx].Calls, ToolCallVM{
					ID:        tcID,
					Name:      name,
					Arguments: args,
					Phase:     "done",
					Brief:     ToolBrief(name, args),
					StartLine: intPtrIfPos(sl),
					EndLine:   intPtrIfPos(el),
					StartedAt: now,
				})
			}
			if m.Message != "" {
				if pending.Content != "" {
					pending.Content += "\n\n"
				}
				pending.Content += m.Message
			}
		}
	}
	flush()
	return out
}

// isWindowsPath 判断路径是否为 Windows 盘符/UNC 形式。这类路径在
// 非 Windows 平台上 filepath 不认反斜杠分隔符，需单独归一化，
// 否则拖拽引用在 Linux/macOS 上会原样带反斜杠且相对化失败。
func isWindowsPath(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 &&
		((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) &&
		p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// normalizeDroppedPath 把拖拽路径归一化为正斜杠形式：Windows 路径
// 按 Windows 语义处理反斜杠，其余走本机 filepath（POSIX 文件名
// 中的反斜杠是合法字符，不动）。
func normalizeDroppedPath(p string) string {
	if isWindowsPath(p) {
		slash := strings.ReplaceAll(p, `\`, "/")
		if strings.HasPrefix(slash, "//") { // UNC：保留双斜杠前缀，path.Clean 会压成单斜杠
			return "//" + strings.TrimPrefix(path.Clean(slash), "/")
		}
		return path.Clean(slash)
	}
	return filepath.ToSlash(filepath.Clean(p))
}

// FormatDroppedPathRefs 将拖拽进窗口的本地路径归一化为输入框 @引用 字符串。
func FormatDroppedPathRefs(workDir string, paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	wdNorm := strings.TrimRight(normalizeDroppedPath(workDir), "/")
	// Windows 路径大小写不敏感；POSIX 路径必须精确匹配，
	// 不能把仅大小写不同的目录误判为工作目录内。
	wdCmp := wdNorm
	if isWindowsPath(workDir) {
		wdCmp = strings.ToLower(wdNorm)
	}
	refs := make([]string, 0, len(paths))
	for _, p := range paths {
		norm := normalizeDroppedPath(p)
		cmp := norm
		if isWindowsPath(p) {
			cmp = strings.ToLower(norm)
		}
		if wdCmp != "" && strings.HasPrefix(cmp, wdCmp+"/") {
			refs = append(refs, "@"+norm[len(wdNorm)+1:])
		} else {
			refs = append(refs, "@"+norm)
		}
	}
	return strings.Join(refs, " ") + " "
}
