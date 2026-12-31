package server

// app 自操作工具 app_control：让 agent 直接操作 Flintway 自身的
// 项目/对话（新建项目、切换项目、新建/切换/移动/重命名对话），
// 走与 UI 相同的后端逻辑，而不是让用户自己去点左栏的 +。
//
// 时序约束：工具在 run 内执行，core 的 NewSession/SwitchSession
// 取 core runMu（本轮 Run 持有），直接调用会自死锁。因此
// create_conversation / switch_conversation 只登记 pending 动作，
// 由 runAgent 在本轮结束后应用（见 drainPendingAppActionLocked），
// 前端经 sessions:update(follow) 跟随切换视图。项目类动作不碰
// Messages，可立即执行；切换项目的工作区/prompt 变更走既有
// applyProjectContext（prompt 同步本身有 pending 机制）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flint-way/core/tool"
)

// pendingAppAction 是 run 结束后要应用的对话切换动作。
type pendingAppAction struct {
	kind      string // create_conversation | switch_conversation
	title     string
	projectID string
	sessionID string
}

type appControlTool struct {
	srv *Server
}

func (t *appControlTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *appControlTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "app_control",
		Description: "直接操作 Flintway app 自身的项目与对话（等同于用户在左栏点击，不需要用户手动操作 UI）。" +
			"用户让你新建项目/对话、切换项目/对话、把对话移入项目、重命名对话时必须调用本工具真正执行，" +
			"绝不能回复「我无法点击 UI/做不了」再教用户自己点。" +
			"create_project 建项目（可绑本地文件夹 path、可写项目说明 instructions，默认建完切到该项目）；" +
			"list_projects / switch_project / update_project 查、切、改项目；" +
			"create_conversation 新建对话（本轮回复结束后自动切过去）；" +
			"list_conversations / switch_conversation / move_conversation / rename_conversation 查、切、移动、重命名对话。" +
			"项目与对话可用 id 或准确名称/标题指代；不确定 id 时先 list。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type": "string",
					"enum": []string{
						"create_project", "list_projects", "switch_project", "update_project",
						"create_conversation", "list_conversations", "switch_conversation",
						"move_conversation", "rename_conversation",
					},
					"description": "操作类型",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "项目名称（create_project 必填；switch/update 也可用名称指代项目）",
				},
				"project_id": map[string]any{
					"type":        "string",
					"description": "项目 id（switch/update/move/create_conversation 时可用；move 时传空字符串=移出项目）",
				},
				"path": map[string]any{
					"type":        "string",
					"description": "可选：项目绑定的本地文件夹路径（create_project 时用户明确给出才填，不要编造）",
				},
				"instructions": map[string]any{
					"type":        "string",
					"description": "可选：项目专属说明（该项目下对话都会带上）",
				},
				"icon": map[string]any{
					"type":        "string",
					"description": "可选：项目图标（单个 emoji）",
				},
				"switch_to": map[string]any{
					"type":        "boolean",
					"description": "create_project 后是否切到该项目（默认 true）",
				},
				"move_current_conversation": map[string]any{
					"type":        "boolean",
					"description": "create_project 时是否把当前对话移入新项目（默认 false；用户说「把这次对话放进新项目」时传 true）",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "对话标题（create_conversation 可选；rename_conversation 为新标题；switch_conversation 可用准确标题指代）",
				},
				"conversation_id": map[string]any{
					"type":        "string",
					"description": "对话 id（switch/move/rename 时可用；move/rename 不传=当前对话）",
				},
			},
			"required": []string{"action"},
		},
	}
}

type appControlArgs struct {
	Action                  string `json:"action"`
	Name                    string `json:"name"`
	ProjectID               string `json:"project_id"`
	Path                    string `json:"path"`
	Instructions            string `json:"instructions"`
	Icon                    string `json:"icon"`
	SwitchTo                *bool  `json:"switch_to"`
	MoveCurrentConversation bool   `json:"move_current_conversation"`
	Title                   string `json:"title"`
	ConversationID          string `json:"conversation_id"`
}

func (t *appControlTool) Execute(ctx context.Context, argument string) (string, error) {
	var args appControlArgs
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	s := t.srv
	switch args.Action {
	case "create_project":
		return s.appCreateProject(args)
	case "list_projects":
		return s.appListProjects()
	case "switch_project":
		return s.appSwitchProject(args)
	case "update_project":
		return s.appUpdateProject(args)
	case "create_conversation":
		return s.appCreateConversation(args)
	case "list_conversations":
		return s.appListConversations()
	case "switch_conversation":
		return s.appSwitchConversation(args)
	case "move_conversation":
		return s.appMoveConversation(args)
	case "rename_conversation":
		return s.appRenameConversation(args)
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}

// --- 项目 ---

// createProject 建项目核心逻辑（HTTP handler 与 app_control 共用）。
// path 非空时必须是已存在的文件夹；同一文件夹重复绑项目返回冲突错误。
func (s *Server) createProject(name, path, icon, instructions string) (ProjectSpec, error) {
	abs := ""
	if strings.TrimSpace(path) != "" {
		resolved, err := resolveUserPath(path)
		if err != nil {
			return ProjectSpec{}, err
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			return ProjectSpec{}, errors.New("文件夹不存在或不可访问")
		}
		abs = resolved
	}
	now := time.Now().Unix()
	s.projMu.Lock()
	s.loadProjectsLocked()
	if abs != "" {
		if existing := s.findProjectByPathLocked(abs); existing != nil {
			spec := *existing
			s.projMu.Unlock()
			return spec, fmt.Errorf("这个文件夹已经是项目「%s」了，不能重复建项目", spec.Name)
		}
	}
	name = strings.TrimSpace(name)
	if name == "" && abs != "" {
		name = filepath.Base(abs)
		if name == "." || name == string(filepath.Separator) || name == "" {
			name = abs
		}
	}
	if name == "" {
		name = "新项目"
	}
	spec := ProjectSpec{
		ID:             newPersonalID("proj"),
		Name:           name,
		Path:           abs,
		Icon:           strings.TrimSpace(icon),
		Instructions:   instructions,
		CreatedAt:      now,
		UpdatedAt:      now,
		PathAuthorized: abs != "",
		Source:         "manual",
	}
	s.projects = append([]ProjectSpec{spec}, s.projects...)
	saveErr := s.saveProjectsLocked()
	s.projMu.Unlock()
	if saveErr != nil {
		return ProjectSpec{}, fmt.Errorf("保存项目失败：%w", saveErr)
	}
	if abs != "" {
		s.wsMu.Lock()
		s.wsLoaded = true
		s.wsProjects = append([]string{abs}, s.wsProjects...)
		s.wsMu.Unlock()
	}
	return spec, nil
}

// resolveProject 按 id 或准确名称找项目；找不到返回 nil。
func (s *Server) resolveProject(idOrName string) *ProjectSpec {
	key := strings.TrimSpace(idOrName)
	if key == "" {
		return nil
	}
	s.projMu.Lock()
	defer s.projMu.Unlock()
	s.loadProjectsLocked()
	if p := s.findProjectLocked(key); p != nil {
		cp := *p
		return &cp
	}
	for i := range s.projects {
		if strings.EqualFold(strings.TrimSpace(s.projects[i].Name), key) {
			cp := s.projects[i]
			return &cp
		}
	}
	return nil
}

func (s *Server) emitProjectsUpdate() {
	s.emitWailsEvent("projects:update", map[string]any{"active_project_id": s.getActiveProjectID()})
}

func (s *Server) appCreateProject(args appControlArgs) (string, error) {
	if strings.TrimSpace(args.Name) == "" && strings.TrimSpace(args.Path) == "" {
		return "", errors.New("name 不能为空（要建什么项目？）")
	}
	spec, err := s.createProject(args.Name, args.Path, args.Icon, args.Instructions)
	if err != nil {
		return "", err
	}
	switched := args.SwitchTo == nil || *args.SwitchTo
	moved := false
	if args.MoveCurrentConversation && s.agent != nil {
		if sid := s.agent.CurrentSessionID(); sid != "" {
			if err := s.moveSessionToProject(sid, spec.ID); err == nil {
				moved = true
			}
		}
	}
	if switched {
		s.applyProjectContext(spec.ID)
	}
	s.emitProjectsUpdate()
	s.emitSessionsUpdate()
	b, _ := json.Marshal(spec)
	return fmt.Sprintf("已建好项目：%s（已切换到该项目=%v，当前对话已移入=%v）。左栏「项目」下能看到它，直接告诉用户建好了，不要再教用户手动点 +。",
		string(b), switched, moved), nil
}

func (s *Server) appListProjects() (string, error) {
	s.projMu.Lock()
	s.loadProjectsLocked()
	out := make([]ProjectSpec, len(s.projects))
	copy(out, s.projects)
	activeID := s.activeProjectID
	s.projMu.Unlock()
	b, _ := json.Marshal(map[string]any{"projects": out, "active_project_id": activeID})
	return string(b), nil
}

func (s *Server) appSwitchProject(args appControlArgs) (string, error) {
	key := strings.TrimSpace(args.ProjectID)
	if key == "" {
		key = strings.TrimSpace(args.Name)
	}
	if key == "" {
		s.applyProjectContext("")
		s.emitProjectsUpdate()
		return "已退出当前项目，回到普通对话区。", nil
	}
	p := s.resolveProject(key)
	if p == nil {
		return "", fmt.Errorf("找不到项目「%s」，先 list_projects 看有哪些", key)
	}
	s.applyProjectContext(p.ID)
	s.emitProjectsUpdate()
	return fmt.Sprintf("已切换到项目「%s」。后续对话在该项目下进行。", p.Name), nil
}

func (s *Server) appUpdateProject(args appControlArgs) (string, error) {
	key := strings.TrimSpace(args.ProjectID)
	if key == "" {
		key = strings.TrimSpace(args.Name)
	}
	p := s.resolveProject(key)
	if p == nil {
		return "", fmt.Errorf("找不到项目「%s」，先 list_projects 看有哪些", key)
	}
	s.projMu.Lock()
	s.loadProjectsLocked()
	cur := s.findProjectLocked(p.ID)
	if cur == nil {
		s.projMu.Unlock()
		return "", errors.New("项目不存在")
	}
	// name 在 update 里既可能是指代也可能是新名：只有同时给了
	// project_id 时 name 才当新名，避免把指代名写回去的歧义。
	if strings.TrimSpace(args.ProjectID) != "" && strings.TrimSpace(args.Name) != "" {
		cur.Name = strings.TrimSpace(args.Name)
	}
	if args.Instructions != "" {
		cur.Instructions = args.Instructions
	}
	if args.Icon != "" {
		cur.Icon = strings.TrimSpace(args.Icon)
	}
	cur.Source = "manual"
	cur.UpdatedAt = time.Now().Unix()
	spec := *cur
	isActive := s.activeProjectID == spec.ID
	saveErr := s.saveProjectsLocked()
	s.projMu.Unlock()
	if saveErr != nil {
		return "", fmt.Errorf("保存项目失败：%w", saveErr)
	}
	if isActive {
		s.applyProjectContext(spec.ID)
	}
	s.emitProjectsUpdate()
	b, _ := json.Marshal(spec)
	return "已更新项目：" + string(b), nil
}

// --- 对话 ---

func (s *Server) moveSessionToProject(sid, pid string) error {
	if pid != "" && s.resolveProject(pid) == nil {
		return errors.New("目标项目不存在")
	}
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	if s.sessProjects == nil {
		s.sessProjects = make(map[string]string)
	}
	if pid == "" {
		delete(s.sessProjects, sid)
	} else {
		s.sessProjects[sid] = pid
	}
	err := s.saveSessionMetaLocked()
	s.sessMu.Unlock()
	return err
}

func (s *Server) appCreateConversation(args appControlArgs) (string, error) {
	title := strings.TrimSpace(args.Title)
	if title == "" {
		title = "新会话"
	}
	pid := ""
	if key := strings.TrimSpace(args.ProjectID); key != "" {
		p := s.resolveProject(key)
		if p == nil {
			return "", fmt.Errorf("找不到项目「%s」，先 list_projects 看有哪些", key)
		}
		pid = p.ID
	} else if key := strings.TrimSpace(args.Name); key != "" {
		p := s.resolveProject(key)
		if p == nil {
			return "", fmt.Errorf("找不到项目「%s」，先 list_projects 看有哪些", key)
		}
		pid = p.ID
	}
	s.queuePendingAppAction(pendingAppAction{kind: "create_conversation", title: title, projectID: pid})
	return fmt.Sprintf("已安排新建对话「%s」：本轮回复结束后界面会自动切到新对话。告诉用户已建好即可。", title), nil
}

func (s *Server) appListConversations() (string, error) {
	if s.agent == nil {
		return "", errors.New("agent 未就绪")
	}
	current := s.agent.CurrentSessionID()
	sessions := s.agent.ListSessions()
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	archived, pinned, projMap := s.sessionMetaSnapshot()
	type item struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		ProjectID string `json:"project_id,omitempty"`
		Archived  bool   `json:"archived,omitempty"`
		Pinned    bool   `json:"pinned,omitempty"`
		Current   bool   `json:"current,omitempty"`
	}
	list := make([]item, 0, len(sessions))
	for _, se := range sessions {
		if se.ID != current && !hasConversation(se.Messages) && sessionPlaceholderTitle(se.Title) {
			continue
		}
		list = append(list, item{
			ID: se.ID, Title: se.Title, ProjectID: projMap[se.ID],
			Archived: archived[se.ID], Pinned: pinned[se.ID], Current: se.ID == current,
		})
		if len(list) >= 50 {
			break
		}
	}
	b, _ := json.Marshal(map[string]any{"conversations": list, "current": current})
	return string(b), nil
}

// resolveConversation 按 id 或准确标题找对话 id；多义/找不到报错说明。
func (s *Server) resolveConversation(idOrTitle string) (string, error) {
	key := strings.TrimSpace(idOrTitle)
	if key == "" {
		if s.agent != nil {
			return s.agent.CurrentSessionID(), nil
		}
		return "", errors.New("没有当前对话")
	}
	if s.sessionExists(key) && s.agent != nil && s.agent.MemoryStore != nil {
		if _, ok := s.agent.MemoryStore.Get(key); ok {
			return key, nil
		}
	}
	var matches []string
	for _, se := range s.agent.ListSessions() {
		if strings.EqualFold(strings.TrimSpace(se.Title), key) {
			matches = append(matches, se.ID)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("找不到对话「%s」，先 list_conversations 看有哪些", key)
	default:
		return "", fmt.Errorf("有 %d 个对话都叫「%s」，请用 conversation_id 指代（list_conversations 可查）", len(matches), key)
	}
}

func (s *Server) appSwitchConversation(args appControlArgs) (string, error) {
	key := strings.TrimSpace(args.ConversationID)
	if key == "" {
		key = strings.TrimSpace(args.Title)
	}
	if key == "" {
		return "", errors.New("要切换到哪个对话？给 conversation_id 或准确标题")
	}
	sid, err := s.resolveConversation(key)
	if err != nil {
		return "", err
	}
	if s.agent != nil && sid == s.agent.CurrentSessionID() {
		return "已经在这个对话里了。", nil
	}
	s.queuePendingAppAction(pendingAppAction{kind: "switch_conversation", sessionID: sid})
	return "已安排切换对话：本轮回复结束后界面会自动切过去。告诉用户已切换即可。", nil
}

func (s *Server) appMoveConversation(args appControlArgs) (string, error) {
	sid, err := s.resolveConversation(args.ConversationID)
	if err != nil {
		return "", err
	}
	pid := strings.TrimSpace(args.ProjectID)
	if pid == "" && strings.TrimSpace(args.Name) != "" {
		p := s.resolveProject(args.Name)
		if p == nil {
			return "", fmt.Errorf("找不到项目「%s」，先 list_projects 看有哪些", args.Name)
		}
		pid = p.ID
	} else if pid != "" {
		p := s.resolveProject(pid)
		if p == nil {
			return "", fmt.Errorf("找不到项目「%s」，先 list_projects 看有哪些", pid)
		}
		pid = p.ID
	}
	if err := s.moveSessionToProject(sid, pid); err != nil {
		return "", err
	}
	if s.agent != nil && s.agent.CurrentSessionID() == sid {
		s.applyProjectContext(pid)
	}
	s.emitProjectsUpdate()
	s.emitSessionsUpdate()
	if pid == "" {
		return "已把对话移出项目，回到对话区。", nil
	}
	return "已把对话移入项目。", nil
}

func (s *Server) appRenameConversation(args appControlArgs) (string, error) {
	title := strings.Join(strings.Fields(strings.TrimSpace(args.Title)), " ")
	if title == "" {
		return "", errors.New("新标题不能为空")
	}
	if runes := []rune(title); len(runes) > 60 {
		title = string(runes[:60])
	}
	sid, err := s.resolveConversation(args.ConversationID)
	if err != nil {
		return "", err
	}
	if s.agent == nil || !s.agent.EnableMemory || s.agent.MemoryStore == nil {
		return "", errors.New("记忆功能未启用")
	}
	if err := s.agent.MemoryStore.UpdateTitle(sid, title); err != nil {
		return "", fmt.Errorf("重命名对话失败：%w", err)
	}
	s.emitSessionsUpdate()
	return fmt.Sprintf("已把对话重命名为「%s」。", title), nil
}

// --- pending 对话切换（run 结束后应用，防 core runMu 自死锁）---

func (s *Server) queuePendingAppAction(a pendingAppAction) {
	s.pendingAppMu.Lock()
	s.pendingAppAction = &a
	s.pendingAppMu.Unlock()
	// 竞态兜底：不在 run 中时（工具被 run 外调用）立即应用。
	if s.agentRunMu.TryLock() {
		s.drainPendingAppActionLocked()
		s.agentRunMu.Unlock()
	}
}

// drainPendingAppActionLocked 应用排队的新建/切换对话。
// 调用方须持有 agentRunMu（run 已结束，core runMu 不会阻塞）。
func (s *Server) drainPendingAppActionLocked() {
	s.pendingAppMu.Lock()
	a := s.pendingAppAction
	s.pendingAppAction = nil
	s.pendingAppMu.Unlock()
	if a == nil || s.agent == nil {
		return
	}
	switch a.kind {
	case "create_conversation":
		if err := s.agent.NewSession(a.title); err != nil {
			return
		}
		sid := s.agent.CurrentSessionID()
		if a.projectID != "" {
			_ = s.moveSessionToProject(sid, a.projectID)
		}
		s.applyProjectContext(a.projectID)
		s.touchSessionTab(sid)
	case "switch_conversation":
		if err := s.agent.SwitchSession(a.sessionID); err != nil {
			return
		}
		sid := s.agent.CurrentSessionID()
		s.sessMu.Lock()
		s.ensureSessionMetaLocked()
		pid := s.sessProjects[sid]
		s.sessMu.Unlock()
		s.applyProjectContext(pid)
		s.touchSessionTab(sid)
	default:
		return
	}
	// follow=true：前端跟随切到后端当前对话（区别于其它窗口的
	// sessions:update 只刷列表不抢视图）。
	s.emitWailsEvent("sessions:update", map[string]any{
		"current": s.agent.CurrentSessionID(),
		"follow":  true,
	})
	s.emitProjectsUpdate()
}
