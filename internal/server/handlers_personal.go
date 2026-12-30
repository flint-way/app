package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flint-way/core/scheduler"
	"github.com/flint-way/core/tool"
)

// PersonalProfile 存储个人画像与常用偏好（100% 本地存储）。
type PersonalProfile struct {
	Nickname       string `json:"nickname"`
	Language       string `json:"language"`
	ReplyStyle     string `json:"reply_style"`
	WorkHours      string `json:"work_hours"`
	NotesDir       string `json:"notes_dir"`
	DownloadsDir   string `json:"downloads_dir"`
	Bio            string `json:"bio"`
	MorningBriefAt string `json:"morning_brief_at"`
}

// PersonalMemory 表示一条长期个人记忆。
type PersonalMemory struct {
	ID       string   `json:"id"`
	Category string   `json:"category"` // 偏好 | 事实 | 工作 | 生活
	Content  string   `json:"content"`
	Tags     []string `json:"tags,omitempty"`
	Weight   int      `json:"weight"`
	Source   string   `json:"source"` // manual | auto
	// SourceDetail 沉淀来源明细：chat | chat-model | perception | manual-correct。
	SourceDetail string `json:"source_detail,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

// PersonalTodo 表示个人待办与提醒事项。
type PersonalTodo struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Notes      string   `json:"notes,omitempty"`
	DueAt      string   `json:"due_at,omitempty"`
	RemindAt   string   `json:"remind_at,omitempty"`
	Priority   string   `json:"priority"` // low | normal | high
	Status     string   `json:"status"`   // pending | done
	Tags       []string `json:"tags,omitempty"`
	Recurrence string   `json:"recurrence,omitempty"` // Cron 表达式（如 "0 9 * * *"）
	CronJobID  string   `json:"cron_job_id,omitempty"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
}

func newPersonalID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *Server) resolvePersonalDir() string {
	if s.personalDir != "" {
		return s.personalDir
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "flintway")
}

func (s *Server) loadPersonalLocked() {
	if s.personalLoaded {
		return
	}
	s.personalLoaded = true
	dir := s.resolvePersonalDir()
	if dir == "" {
		slog.Error("personal dir unavailable, skip load")
		s.profile = PersonalProfile{Language: "zh-CN", ReplyStyle: "简洁清晰", MorningBriefAt: "09:00"}
		s.memories = []PersonalMemory{}
		s.todos = []PersonalTodo{}
		return
	}
	// 损坏文件由 loadJSONFile 备份+告警，内存用默认值，绝不空状态覆盖原文件。
	s.profile = PersonalProfile{Language: "zh-CN", ReplyStyle: "简洁清晰", MorningBriefAt: "09:00"}
	profile := s.profile
	if s.loadJSONFile(filepath.Join(dir, "profile.json"), &profile) {
		s.profile = profile
	}
	var memDoc struct {
		Memories []PersonalMemory `json:"memories"`
	}
	if s.loadJSONFile(filepath.Join(dir, "memories.json"), &memDoc) && memDoc.Memories != nil {
		s.memories = memDoc.Memories
	}
	var todoDoc struct {
		Todos []PersonalTodo `json:"todos"`
	}
	if s.loadJSONFile(filepath.Join(dir, "todos.json"), &todoDoc) && todoDoc.Todos != nil {
		s.todos = todoDoc.Todos
	}
	if s.memories == nil {
		s.memories = []PersonalMemory{}
	}
	if s.todos == nil {
		s.todos = []PersonalTodo{}
	}
}

// 原子写统一走 jsonstore.go 的 writeJSONAtomically（tmp+rename，无直写回退）。
func (s *Server) saveProfileLocked() error {
	dir := s.resolvePersonalDir()
	if dir == "" {
		return errors.New("personal dir unavailable")
	}
	return s.writeJSONAtomically(filepath.Join(dir, "profile.json"), s.profile)
}

func (s *Server) saveMemoriesLocked() error {
	dir := s.resolvePersonalDir()
	if dir == "" {
		return errors.New("personal dir unavailable")
	}
	return s.writeJSONAtomically(filepath.Join(dir, "memories.json"), map[string]any{"memories": s.memories})
}

func (s *Server) saveTodosLocked() error {
	dir := s.resolvePersonalDir()
	if dir == "" {
		return errors.New("personal dir unavailable")
	}
	return s.writeJSONAtomically(filepath.Join(dir, "todos.json"), map[string]any{"todos": s.todos})
}

// personalPromptLocked 计算拼入个人画像 + 项目指令后的 SystemPrompt
// （调用方须持有 personalMu）。实际同步走 syncPersonalPrompt
// （agent_run.go）：释放 personalMu 后才 SetSystemPrompt，避免与
// run 内工具形成 personalMu -> core runMu 锁环自死锁。
// 长期记忆不再进 SystemPrompt（稳定前缀）：改为对话时按相关性召回进
// 上下文尾注（perception.go buildTailNote），记忆增删不击穿 Prompt Cache。
func (s *Server) personalPromptLocked() string {
	var parts []string
	if s.profile.Nickname != "" {
		parts = append(parts, "用户称呼："+s.profile.Nickname)
	}
	if s.profile.ReplyStyle != "" {
		parts = append(parts, "偏好回复风格："+s.profile.ReplyStyle)
	}
	if s.profile.WorkHours != "" {
		parts = append(parts, "作息时间："+s.profile.WorkHours)
	}
	if s.profile.Bio != "" {
		parts = append(parts, "个人背景："+s.profile.Bio)
	}
	prompt := s.baseSystemPrompt
	if len(parts) > 0 {
		prompt += "\n\n【个人画像（100% 本地隐私）】\n" + strings.Join(parts, "\n")
	}
	if s.activeProjectInstructions != "" {
		prompt += "\n\n【当前项目专属指令】\n" + s.activeProjectInstructions
	}
	return prompt
}

func (s *Server) syncTodoScheduleLocked(todo *PersonalTodo) {
	if s.sched == nil || todo == nil {
		return
	}
	if todo.Status == "done" || strings.TrimSpace(todo.Recurrence) == "" {
		if todo.CronJobID != "" {
			s.sched.Remove(todo.CronJobID)
			s.saveSchedules()
			todo.CronJobID = ""
		}
		return
	}
	jobID := todo.CronJobID
	if jobID == "" {
		jobID = "todo_" + todo.ID
	}
	spec := scheduler.JobSpec{
		ID:       jobID,
		Name:     "待办提醒: " + todo.Title,
		Schedule: strings.TrimSpace(todo.Recurrence),
		Prompt:   "请用简短友好的语气提醒用户处理待办事项：「" + todo.Title + "」。" + todo.Notes,
		Enabled:  true,
	}
	if err := s.sched.Add(spec); err == nil {
		todo.CronJobID = jobID
		s.saveSchedules()
	}
}

func (s *Server) upsertPersonalMemory(category, content string, tags []string, source string) (PersonalMemory, error) {
	category = strings.TrimSpace(category)
	if category == "" {
		category = "偏好"
	}
	if source == "" {
		source = "manual"
	}
	s.personalMu.Lock()
	s.loadPersonalLocked()
	oldMemories := append([]PersonalMemory(nil), s.memories...)
	now := time.Now().Format("2006-01-02 15:04")
	mem := PersonalMemory{
		ID:        newPersonalID("mem"),
		Category:  category,
		Content:   strings.TrimSpace(content),
		Tags:      tags,
		Weight:    1,
		Source:    source,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.memories = append([]PersonalMemory{mem}, s.memories...)
	if err := s.saveMemoriesLocked(); err != nil {
		s.memories = oldMemories
		s.personalMu.Unlock()
		slog.Error("failed to save personal memories", "error", err)
		return PersonalMemory{}, err
	}
	s.personalMu.Unlock()
	// 释放 personalMu 后再同步 prompt：工具在 run 内调用时不形成锁环。
	s.syncPersonalPrompt()
	return mem, nil
}

func (s *Server) createPersonalTodo(title, notes, dueAt, priority, recurrence string, tags []string) (PersonalTodo, error) {
	if priority == "" {
		priority = "normal"
	}
	now := time.Now().Format("2006-01-02 15:04")
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	s.loadPersonalLocked()
	todo := PersonalTodo{
		ID:         newPersonalID("td"),
		Title:      strings.TrimSpace(title),
		Notes:      strings.TrimSpace(notes),
		DueAt:      strings.TrimSpace(dueAt),
		Priority:   priority,
		Status:     "pending",
		Tags:       tags,
		Recurrence: strings.TrimSpace(recurrence),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	s.syncTodoScheduleLocked(&todo)
	oldTodos := s.todos
	s.todos = append([]PersonalTodo{todo}, s.todos...)
	if err := s.saveTodosLocked(); err != nil {
		s.todos = oldTodos
		slog.Error("failed to save personal todos", "error", err)
		return PersonalTodo{}, err
	}
	return todo, nil
}

func (s *Server) handlePersonalProfileGet(w http.ResponseWriter, r *http.Request) {
	s.personalMu.Lock()
	s.loadPersonalLocked()
	prof := s.profile
	s.personalMu.Unlock()
	writeJSON(w, http.StatusOK, prof)
}

func (s *Server) handlePersonalProfilePut(w http.ResponseWriter, r *http.Request) {
	var patch PersonalProfile
	if err := readJSONBody(r, &patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.personalMu.Lock()
	s.loadPersonalLocked()
	oldProfile := s.profile
	s.profile = patch
	if err := s.saveProfileLocked(); err != nil {
		s.profile = oldProfile
		s.personalMu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存个人画像失败: " + err.Error()})
		return
	}
	prof := s.profile
	s.personalMu.Unlock()
	s.syncPersonalPrompt()
	writeJSON(w, http.StatusOK, prof)
}

func (s *Server) handlePersonalMemoriesList(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	cat := strings.TrimSpace(r.URL.Query().Get("category"))
	s.personalMu.Lock()
	s.loadPersonalLocked()
	out := make([]PersonalMemory, 0, len(s.memories))
	for _, m := range s.memories {
		if cat != "" && m.Category != cat {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(m.Content), q) && !strings.Contains(strings.ToLower(m.Category), q) {
			continue
		}
		out = append(out, m)
	}
	s.personalMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"memories": out})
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
	mem, err := s.upsertPersonalMemory(req.Category, req.Content, req.Tags, "manual")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存记忆失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "memory": mem})
}

func (s *Server) handlePersonalMemoriesDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	s.personalMu.Lock()
	s.loadPersonalLocked()
	next := make([]PersonalMemory, 0, len(s.memories))
	found := false
	for _, m := range s.memories {
		if m.ID == id {
			found = true
			continue
		}
		next = append(next, m)
	}
	oldMemories := s.memories
	s.memories = next
	if found {
		if err := s.saveMemoriesLocked(); err != nil {
			s.memories = oldMemories
			s.personalMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "删除记忆失败: " + err.Error()})
			return
		}
	}
	s.personalMu.Unlock()
	if found {
		s.syncPersonalPrompt()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": found, "id": id})
}

func (s *Server) handlePersonalTodosList(w http.ResponseWriter, r *http.Request) {
	s.personalMu.Lock()
	s.loadPersonalLocked()
	out := append([]PersonalTodo(nil), s.todos...)
	s.personalMu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Status != out[j].Status {
			return out[i].Status != "done"
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	writeJSON(w, http.StatusOK, map[string]any{"todos": out})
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
	todo, err := s.createPersonalTodo(req.Title, req.Notes, req.DueAt, req.Priority, req.Recurrence, req.Tags)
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
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	s.loadPersonalLocked()
	for i := range s.todos {
		if s.todos[i].ID == id {
			if strings.TrimSpace(req.Title) != "" {
				s.todos[i].Title = strings.TrimSpace(req.Title)
			}
			s.todos[i].Notes = req.Notes
			s.todos[i].DueAt = req.DueAt
			if req.Priority != "" {
				s.todos[i].Priority = req.Priority
			}
			if req.Status != "" {
				s.todos[i].Status = req.Status
			}
			s.todos[i].Recurrence = strings.TrimSpace(req.Recurrence)
			s.todos[i].UpdatedAt = time.Now().Format("2006-01-02 15:04")
			s.syncTodoScheduleLocked(&s.todos[i])
			if err := s.saveTodosLocked(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存待办失败: " + err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "todo": s.todos[i]})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "待办不存在"})
}

func (s *Server) handlePersonalTodosToggle(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	s.loadPersonalLocked()
	for i := range s.todos {
		if s.todos[i].ID == id {
			if s.todos[i].Status == "done" {
				s.todos[i].Status = "pending"
			} else {
				s.todos[i].Status = "done"
			}
			s.todos[i].UpdatedAt = time.Now().Format("2006-01-02 15:04")
			s.syncTodoScheduleLocked(&s.todos[i])
			if err := s.saveTodosLocked(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存待办失败: " + err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "todo": s.todos[i]})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "待办不存在"})
}

func (s *Server) handlePersonalTodosDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	s.personalMu.Lock()
	s.loadPersonalLocked()
	next := make([]PersonalTodo, 0, len(s.todos))
	found := false
	for _, t := range s.todos {
		if t.ID == id {
			found = true
			t.Status = "done"
			s.syncTodoScheduleLocked(&t)
			continue
		}
		next = append(next, t)
	}
	oldTodos := s.todos
	s.todos = next
	if found {
		if err := s.saveTodosLocked(); err != nil {
			s.todos = oldTodos
			s.personalMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "删除待办失败: " + err.Error()})
			return
		}
	}
	s.personalMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": found, "id": id})
}

func (s *Server) handlePersonalBriefing(w http.ResponseWriter, r *http.Request) {
	s.personalMu.Lock()
	s.loadPersonalLocked()
	pendingCount := 0
	doneCount := 0
	topTodos := make([]PersonalTodo, 0, 5)
	for _, t := range s.todos {
		if t.Status == "done" {
			doneCount++
		} else {
			pendingCount++
			if len(topTodos) < 5 {
				topTodos = append(topTodos, t)
			}
		}
	}
	memCount := len(s.memories)
	nick := s.profile.Nickname
	s.personalMu.Unlock()

	schedCount := 0
	if s.sched != nil {
		schedCount = len(s.sched.List())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nickname":       nick,
		"pending_todos":  pendingCount,
		"done_todos":     doneCount,
		"memories_count": memCount,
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
		t.srv.personalMu.Lock()
		t.srv.loadPersonalLocked()
		b, _ := json.Marshal(t.srv.memories)
		t.srv.personalMu.Unlock()
		return string(b), nil
	case "delete":
		t.srv.personalMu.Lock()
		t.srv.loadPersonalLocked()
		next := make([]PersonalMemory, 0, len(t.srv.memories))
		for _, m := range t.srv.memories {
			if m.ID != args.ID {
				next = append(next, m)
			}
		}
		oldMemories := t.srv.memories
		t.srv.memories = next
		if err := t.srv.saveMemoriesLocked(); err != nil {
			t.srv.memories = oldMemories
			t.srv.personalMu.Unlock()
			return "", fmt.Errorf("删除记忆失败: %w", err)
		}
		t.srv.personalMu.Unlock()
		t.srv.syncPersonalPrompt()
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
		Name:        "manage_todo",
		Description: "创建、查看或完成用户的个人待办与定时提醒（支持绑定 Cron 周期表达式自动触发系统通知）。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"create", "list", "toggle"},
					"description": "操作类型：create 新建待办，list 列出待办，toggle 切换完成状态",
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
					"description": "截止时间描述（如 2026-12-26 15:00）",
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
					"description": "待办 ID（toggle 时必填）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *personalTodoTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action     string   `json:"action"`
		Title      string   `json:"title"`
		Notes      string   `json:"notes"`
		DueAt      string   `json:"due_at"`
		Priority   string   `json:"priority"`
		Recurrence string   `json:"recurrence"`
		ID         string   `json:"id"`
		Tags       []string `json:"tags"`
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
		t.srv.personalMu.Lock()
		t.srv.loadPersonalLocked()
		b, _ := json.Marshal(t.srv.todos)
		t.srv.personalMu.Unlock()
		return string(b), nil
	case "toggle":
		t.srv.personalMu.Lock()
		defer t.srv.personalMu.Unlock()
		t.srv.loadPersonalLocked()
		for i := range t.srv.todos {
			if t.srv.todos[i].ID == args.ID {
				if t.srv.todos[i].Status == "done" {
					t.srv.todos[i].Status = "pending"
				} else {
					t.srv.todos[i].Status = "done"
				}
				t.srv.todos[i].UpdatedAt = time.Now().Format("2006-01-02 15:04")
				t.srv.syncTodoScheduleLocked(&t.srv.todos[i])
				if err := t.srv.saveTodosLocked(); err != nil {
					return "", fmt.Errorf("保存待办失败: %w", err)
				}
				b, _ := json.Marshal(t.srv.todos[i])
				return "已更新待办：" + string(b), nil
			}
		}
		return "", fmt.Errorf("未找到待办: %s", args.ID)
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
