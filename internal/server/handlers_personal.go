package server

// 个人画像/记忆/待办的 HTTP handler：只做请求解析、参数校验与
// 响应组装；业务规则在 personal_service.go，数据存取在
// store.PersonalRepository（SQL 不进 handler）。保存失败一律
// 回 500 带可 toast 的 error，绝不静默。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/flint-way/core/tool"
)

func (s *Server) handlePersonalProfileGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.personal().profile())
}

func (s *Server) handlePersonalProfilePut(w http.ResponseWriter, r *http.Request) {
	var patch PersonalProfile
	if err := readJSONBody(r, &patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	prof, err := s.personal().updateProfile(patch)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存个人画像失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, prof)
}

func (s *Server) handlePersonalMemoriesList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	cat := strings.TrimSpace(r.URL.Query().Get("category"))
	writeJSON(w, http.StatusOK, map[string]any{"memories": s.personal().listMemories(q, cat)})
}

func (s *Server) handlePersonalMemoriesAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Category string   `json:"category"`
		Content  string   `json:"content"`
		Tags     []string `json:"tags"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "记忆内容不能为空"})
		return
	}
	mem, err := s.personal().addMemory(req.Category, req.Content, req.Tags, "manual", "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存记忆失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "memory": mem})
}

func (s *Server) handlePersonalMemoriesDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	found, err := s.personal().deleteMemory(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "删除记忆失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": found, "id": id})
}

func (s *Server) handlePersonalTodosList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"todos": s.personal().listTodos()})
}

func (s *Server) handlePersonalTodosCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title      string   `json:"title"`
		Notes      string   `json:"notes"`
		DueAt      string   `json:"due_at"`
		Priority   string   `json:"priority"`
		Recurrence string   `json:"recurrence"`
		Tags       []string `json:"tags"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "待办标题不能为空"})
		return
	}
	todo, err := s.personal().createTodo(req.Title, req.Notes, req.DueAt, req.Priority, req.Recurrence, req.Tags)
	if errors.Is(err, ErrInvalidReminderInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存待办失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "todo": todo})
}

func (s *Server) handlePersonalTodosUpdate(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req PersonalTodo
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	todo, err := s.personal().updateTodo(id, req)
	if errors.Is(err, ErrPersonalNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "待办不存在"})
		return
	}
	if errors.Is(err, ErrInvalidReminderInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存待办失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "todo": todo})
}

func (s *Server) handlePersonalTodosToggle(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	todo, err := s.personal().toggleTodo(id)
	if errors.Is(err, ErrPersonalNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "待办不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存待办失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "todo": todo})
}

func (s *Server) handlePersonalTodosDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	found, err := s.personal().deleteTodo(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "删除待办失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": found, "id": id})
}

func (s *Server) handlePersonalBriefing(w http.ResponseWriter, r *http.Request) {
	profile, memories, todos := s.personal().snapshot()
	pendingCount := 0
	doneCount := 0
	topTodos := make([]PersonalTodo, 0, 5)
	for _, t := range todos {
		if t.Status == "done" {
			doneCount++
		} else {
			pendingCount++
			if len(topTodos) < 5 {
				topTodos = append(topTodos, t)
			}
		}
	}
	schedCount := 0
	if s.sched != nil {
		schedCount = len(s.sched.List())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nickname":       profile.Nickname,
		"pending_todos":  pendingCount,
		"done_todos":     doneCount,
		"memories_count": len(memories),
		"schedules":      schedCount,
		"top_todos":      topTodos,
		"date":           time.Now().Format("2006-01-02"),
	})
}

// ---------------------------------------------------------------------------
// 内置个人助理工具：manage_personal_memory & manage_todo
// ---------------------------------------------------------------------------

type personalMemoryTool struct {
	srv *Server
}

func (t *personalMemoryTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *personalMemoryTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "manage_personal_memory",
		Description: "读写用户的长期个人偏好与记忆（100% 本地隐私存储）。当用户表达习惯、偏好或要求记住某些个人信息时调用。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"add", "list", "delete"},
					"description": "操作类型：add 添加记忆，list 列出记忆，delete 删除记忆",
				},
				"category": map[string]any{
					"type":        "string",
					"description": "分类：偏好 / 事实 / 工作 / 生活",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "记忆内容（add 时必填）",
				},
				"id": map[string]any{
					"type":        "string",
					"description": "要删除的记忆 ID（delete 时必填）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *personalMemoryTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action   string   `json:"action"`
		Category string   `json:"category"`
		Content  string   `json:"content"`
		ID       string   `json:"id"`
		Tags     []string `json:"tags"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	switch args.Action {
	case "add":
		if strings.TrimSpace(args.Content) == "" {
			return "", errors.New("content 不能为空")
		}
		mem, err := t.srv.upsertPersonalMemory(args.Category, args.Content, args.Tags, "auto")
		if err != nil {
			return "", fmt.Errorf("保存记忆失败: %w", err)
		}
		b, _ := json.Marshal(mem)
		return "已记住：" + string(b), nil
	case "list":
		_, memories, _ := t.srv.personal().snapshot()
		b, _ := json.Marshal(memories)
		return string(b), nil
	case "delete":
		if _, err := t.srv.personal().deleteMemory(args.ID); err != nil {
			return "", fmt.Errorf("删除记忆失败: %w", err)
		}
		return "已删除记忆 " + args.ID, nil
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}

type personalTodoTool struct {
	srv *Server
}

func (t *personalTodoTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *personalTodoTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "manage_todo",
		Description: "创建、查看、完成或稍后提醒（snooze）用户的个人待办与定时提醒：到点自动投递系统通知+铃铛+桌宠气泡，支持一次性时间与 Cron 周期。" +
			"与 manage_calendar 的边界：要做完的事（可勾完成）用待办；某段时间发生的日程（开会/航班）用日历。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"create", "list", "toggle", "snooze", "delete"},
					"description": "操作类型：create 新建，list 列出，toggle 切换完成，snooze 稍后提醒，delete 删除",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "待办标题（create 时必填）",
				},
				"notes": map[string]any{
					"type":        "string",
					"description": "补充备注",
				},
				"due_at": map[string]any{
					"type":        "string",
					"description": "提醒/截止时间，可写相对或口语说法：30分钟后、明天下午3点、周五 15:00、2026-12-26 15:00；到点自动提醒",
				},
				"priority": map[string]any{
					"type":        "string",
					"enum":        []string{"low", "normal", "high"},
					"description": "优先级",
				},
				"recurrence": map[string]any{
					"type":        "string",
					"description": "可选 5 段 Cron 表达式（如 '0 9 * * *' 表示每天 9 点提醒）",
				},
				"id": map[string]any{
					"type":        "string",
					"description": "待办 ID（toggle/snooze/delete 时必填）",
				},
				"snooze_minutes": map[string]any{
					"type":        "integer",
					"description": "snooze 时推迟多少分钟（默认 30）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *personalTodoTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action        string   `json:"action"`
		Title         string   `json:"title"`
		Notes         string   `json:"notes"`
		DueAt         string   `json:"due_at"`
		Priority      string   `json:"priority"`
		Recurrence    string   `json:"recurrence"`
		ID            string   `json:"id"`
		SnoozeMinutes int      `json:"snooze_minutes"`
		Tags          []string `json:"tags"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	switch args.Action {
	case "create":
		if strings.TrimSpace(args.Title) == "" {
			return "", errors.New("title 不能为空")
		}
		todo, err := t.srv.createPersonalTodo(args.Title, args.Notes, args.DueAt, args.Priority, args.Recurrence, args.Tags)
		if err != nil {
			return "", fmt.Errorf("保存待办失败: %w", err)
		}
		b, _ := json.Marshal(todo)
		return "已创建待办：" + string(b), nil
	case "list":
		_, _, todos := t.srv.personal().snapshot()
		b, _ := json.Marshal(todos)
		return string(b), nil
	case "toggle":
		todo, err := t.srv.personal().toggleTodo(args.ID)
		if errors.Is(err, ErrPersonalNotFound) {
			return "", fmt.Errorf("未找到待办: %s", args.ID)
		}
		if err != nil {
			return "", fmt.Errorf("保存待办失败: %w", err)
		}
		b, _ := json.Marshal(todo)
		return "已更新待办：" + string(b), nil
	case "snooze":
		minutes := args.SnoozeMinutes
		if minutes == 0 {
			minutes = 30
		}
		todo, err := t.srv.personal().snoozeTodo(args.ID, time.Duration(minutes)*time.Minute)
		if errors.Is(err, ErrPersonalNotFound) {
			return "", fmt.Errorf("未找到待办: %s", args.ID)
		}
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(todo)
		return "已稍后提醒：" + string(b), nil
	case "delete":
		found, err := t.srv.personal().deleteTodo(args.ID)
		if err != nil {
			return "", fmt.Errorf("删除待办失败: %w", err)
		}
		if !found {
			return "", fmt.Errorf("未找到待办: %s", args.ID)
		}
		return "已删除待办 " + args.ID, nil
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}

// handlePersonalTodosSnooze 稍后提醒：{minutes} 推迟分钟数（默认 30）。
func (s *Server) handlePersonalTodosSnooze(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Minutes int `json:"minutes"`
	}
	_ = readJSONBody(r, &req)
	if req.Minutes == 0 {
		req.Minutes = 30
	}
	todo, err := s.personal().snoozeTodo(id, time.Duration(req.Minutes)*time.Minute)
	if errors.Is(err, ErrPersonalNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "待办不存在"})
		return
	}
	if errors.Is(err, ErrInvalidReminderInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存待办失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "todo": todo})
}
