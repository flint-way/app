package server

import (
	"encoding/json"
	"github.com/flint-way/app/internal/tools"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ProjectSpec 描述「一件事」：如一次旅行、一场装修、一份季度汇报。
// Path 可选：绑定本地文件夹后该文件夹即默认工作区；不绑则只是把对话与说明收拢在一起。
type ProjectSpec struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Path         string `json:"path,omitempty"`
	Icon         string `json:"icon,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	// PathAuthorized 表示绑定路径是用户显式选文件夹授权的。
	// 旧版本曾把整个用户主目录当默认工作区存下来：这类记录没有显式授权，
	// 加载时标 NeedsReauth 并收回访问（工作区回落默认目录），等用户重新选。
	PathAuthorized bool `json:"path_authorized,omitempty"`
	NeedsReauth    bool `json:"needs_reauth,omitempty"`
	// Source: manual=用户显式新建/编辑认领；auto=旧版本自动创建；
	// 空=来源未知存量，按启发式判断是否疑似自动项目（AutoCandidate）。
	Source string `json:"source,omitempty"`
	// AutoCandidate 是计算字段（不落盘）：疑似旧版本自动建的项目，
	// 前端据此弹一次性清理提示，用户确认后才删，保留则认领为 manual。
	AutoCandidate bool `json:"auto_candidate,omitempty"`
}

// isAutoCandidateProject 判断存量项目是否疑似旧版本自动创建：
// 来源未知/自动、绑了文件夹、名字就是文件夹名、且没有用户写过的
// 说明或图标。手动建但恰好同名的也会命中，所以只作清理提示候选，
// 绝不自动删除；用户点「保留」即认领为 manual，以后不再提示。
func isAutoCandidateProject(p ProjectSpec) bool {
	if p.Source == "manual" {
		return false
	}
	if p.Source == "auto" {
		return true
	}
	if strings.TrimSpace(p.Path) == "" || strings.TrimSpace(p.Instructions) != "" || strings.TrimSpace(p.Icon) != "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(p.Name), filepath.Base(filepath.Clean(p.Path)))
}

func withAutoCandidate(p ProjectSpec) ProjectSpec {
	p.AutoCandidate = isAutoCandidateProject(p)
	return p
}

func (s *Server) resolveProjectsFile() string {
	if s.projectsFile != "" {
		return s.projectsFile
	}
	return workspaceProjectsFile()
}

// projectPathKey 是「同一文件夹」的判定键：绝对路径 + 清理 + 解析符号链接
// （存在时）+ 统一斜杠 + 大小写不敏感。Windows 上 C:\\Foo\\server、
// c:/foo/server/、经 junction 指过去的路径都算同一个文件夹。
func projectPathKey(path string) string {
	p := filepath.Clean(strings.TrimSpace(path))
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return "path:" + strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
}

// mergeProjectInto 把重复项目 src 的信息并进保留项目 dst（同路径合并策略）：
// 说明/图标取非空者，授权取并集，创建时间取最早、更新时间取最晚。
// 对话归属的迁移在 loadProjectsLocked 里按 id 重映射完成，对话不丢。
func mergeProjectInto(dst *ProjectSpec, src ProjectSpec) {
	if strings.TrimSpace(dst.Instructions) == "" {
		dst.Instructions = src.Instructions
	}
	if strings.TrimSpace(dst.Icon) == "" {
		dst.Icon = src.Icon
	}
	if src.Source == "manual" {
		dst.Source = "manual"
	}
	dst.PathAuthorized = dst.PathAuthorized || src.PathAuthorized
	dst.NeedsReauth = dst.NeedsReauth && src.NeedsReauth && !dst.PathAuthorized
	if src.CreatedAt != 0 && (dst.CreatedAt == 0 || src.CreatedAt < dst.CreatedAt) {
		dst.CreatedAt = src.CreatedAt
	}
	if src.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = src.UpdatedAt
	}
}

func (s *Server) loadProjectsLocked() {
	if s.projLoaded {
		return
	}
	s.projLoaded = true
	file := s.resolveProjectsFile()
	if file == "" {
		return
	}
	var envelope struct {
		Projects []json.RawMessage `json:"projects"`
	}
	// 损坏时 loadJSONFile 已备份原文件+告警：内存空列表继续，
	// 后续保存写新文件，绝不拿空状态覆盖损坏的原文件。
	if !s.loadJSONFile(file, &envelope) {
		s.syncWorkspaceProjectsViewLocked(nil)
		return
	}

	now := time.Now().Unix()
	// 同路径重复项目合并策略（旧版本切换工作区会自动建项目，同一文件夹
	// 可能被建成多个项目）：保留第一条，其余并入它（mergeProjectInto），
	// 被并掉项目下的对话按 remap 迁到保留项目，不丢对话、不自动删
	// 不同路径的同名项目（那可能是两个真不同的文件夹，界面显示路径消歧）。
	// keptByPathKey / keptByID 只登记真正 append 进 list 的项目下标：
	// 重复 ID 检查必须在登记路径索引之前，否则被跳过的重复条目会留下
	// 悬空索引，后续同路径条目 merge 时下标越界 panic / 并错项目。
	keptByPathKey := make(map[string]int)
	keptByID := make(map[string]int)
	remap := make(map[string]string)
	var list []ProjectSpec
	migrated := false

	for _, itemRaw := range envelope.Projects {
		// 兼容旧版 string 列表格式
		var legacyPath string
		if json.Unmarshal(itemRaw, &legacyPath) == nil && strings.TrimSpace(legacyPath) != "" {
			migrated = true
			p := filepath.Clean(strings.TrimSpace(legacyPath))
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			key := projectPathKey(p)
			if _, dup := keptByPathKey[key]; dup {
				continue
			}
			name := filepath.Base(p)
			if name == "." || name == string(filepath.Separator) || name == "" {
				name = p
			}
			// 路径不存在（移动硬盘未挂载/文件夹被移走）也保留项目，
			// 标 NeedsReauth 等用户重新选，绝不静默删除（对话归属还在它下面）。
			needsReauth := tools.IsHomeDir(p)
			if info, err := os.Stat(p); err != nil || !info.IsDir() {
				needsReauth = true
			}
			list = append(list, ProjectSpec{
				ID:          newPersonalID("proj"),
				Name:        name,
				Path:        p,
				CreatedAt:   now,
				UpdatedAt:   now,
				NeedsReauth: needsReauth,
				Source:      "auto",
			})
			keptByPathKey[key] = len(list) - 1
			keptByID[list[len(list)-1].ID] = len(list) - 1
			continue
		}

		var spec ProjectSpec
		if err := json.Unmarshal(itemRaw, &spec); err != nil {
			// 单条记录损坏：整文件隔离备份，不静默丢条目后把残缺列表写回覆盖。
			s.quarantineCorruptFile(file, err)
			s.projects = nil
			s.syncWorkspaceProjectsViewLocked(nil)
			return
		}
		// 重复 ID 检查前置（在登记路径索引之前）：同 ID 后续条目并入
		// 第一条保留项目，不留悬空索引、也不丢它的说明/图标/授权。
		if strings.TrimSpace(spec.ID) == "" {
			spec.ID = newPersonalID("proj")
			migrated = true
		}
		if keptIdx, dup := keptByID[spec.ID]; dup {
			mergeProjectInto(&list[keptIdx], spec)
			migrated = true
			continue
		}
		// 旧数据兼容：只有 path 的记录照常迁移；无 path 的新项目（不绑文件夹）也保留。
		// 绑定的文件夹暂时不存在（移动硬盘未挂载等）时保留项目但不进工作区视图，
		// 避免用户以为项目和其下对话丢了。
		pathKey := ""
		if strings.TrimSpace(spec.Path) != "" {
			p := filepath.Clean(strings.TrimSpace(spec.Path))
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			pathKey = projectPathKey(p)
			if keptIdx, dup := keptByPathKey[pathKey]; dup {
				mergeProjectInto(&list[keptIdx], spec)
				if spec.ID != list[keptIdx].ID {
					remap[spec.ID] = list[keptIdx].ID
				}
				migrated = true
				continue
			}
			spec.Path = p
			if strings.TrimSpace(spec.Name) == "" {
				spec.Name = filepath.Base(p)
			}
			// 迁移旧默认：绑的是整个主目录又没有显式授权记录 →
			// 不静默保留大权限，标记需重新授权（applyProjectContext 不会再进 home）。
			if tools.IsHomeDir(p) && !spec.PathAuthorized && !spec.NeedsReauth {
				spec.NeedsReauth = true
				migrated = true
			}
		}
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = "未命名项目"
			migrated = true
		}
		if spec.CreatedAt == 0 {
			spec.CreatedAt = now
		}
		if spec.UpdatedAt == 0 {
			spec.UpdatedAt = now
		}
		list = append(list, spec)
		keptByID[spec.ID] = len(list) - 1
		if pathKey != "" {
			keptByPathKey[pathKey] = len(list) - 1
		}
	}
	s.projects = list
	if len(remap) > 0 {
		// 对话迁移：被合并项目下的对话改归保留项目。锁序 projMu -> sessMu，
		// 全仓没有反向嵌套（会话 handler 都是先放 projMu 再拿 sessMu）。
		s.sessMu.Lock()
		s.ensureSessionMetaLocked()
		changed := false
		for sid, pid := range s.sessProjects {
			if kept, ok := remap[pid]; ok {
				s.sessProjects[sid] = kept
				changed = true
			}
		}
		if changed {
			_ = s.saveSessionMetaLocked()
		}
		s.sessMu.Unlock()
	}
	s.syncWorkspaceProjectsViewLocked(list)

	if migrated {
		_ = s.saveProjectsLocked()
	}
}

// syncWorkspaceProjectsViewLocked 同步旧的 wsProjects 视图以兼容 /api/workspace/*
// （调用方持有 projMu；内部取 wsMu，锁序 projMu -> wsMu）。
func (s *Server) syncWorkspaceProjectsViewLocked(list []ProjectSpec) {
	s.wsMu.Lock()
	s.wsLoaded = true
	s.wsProjects = make([]string, 0, len(list))
	for _, item := range list {
		if item.Path == "" || item.NeedsReauth {
			continue
		}
		if info, err := os.Stat(item.Path); err == nil && info.IsDir() {
			s.wsProjects = append(s.wsProjects, item.Path)
		}
	}
	s.wsMu.Unlock()
}

func (s *Server) saveProjectsLocked() error {
	file := s.resolveProjectsFile()
	if file == "" {
		return nil
	}
	projects := s.projects
	if projects == nil {
		projects = []ProjectSpec{}
	}
	return s.writeJSONAtomically(file, map[string]any{"projects": projects})
}

func (s *Server) findProjectLocked(id string) *ProjectSpec {
	for i := range s.projects {
		if s.projects[i].ID == id {
			return &s.projects[i]
		}
	}
	return nil
}

func (s *Server) findProjectByPathLocked(path string) *ProjectSpec {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	key := projectPathKey(path)
	for i := range s.projects {
		if s.projects[i].Path != "" && projectPathKey(s.projects[i].Path) == key {
			return &s.projects[i]
		}
	}
	return nil
}

// applyProjectContext 根据 projectID 切换工作目录与项目专属 SystemPrompt；
// 当 projectID 为空（或项目没绑文件夹/待重新授权）时回落到 Flintway 自己的
// 默认工作区，绝不默认进入整个用户主目录。
func (s *Server) applyProjectContext(projectID string) {
	projectID = strings.TrimSpace(projectID)

	var targetDir string
	var instructions string

	s.projMu.Lock()
	s.loadProjectsLocked()
	if projectID != "" {
		if p := s.findProjectLocked(projectID); p != nil {
			// 绑了文件夹：默认工作区就是该文件夹；没绑：工作区回落到用户主目录，
			// 但项目归属保留（对话仍收拢在该项目下）。
			targetDir = p.Path
			instructions = p.Instructions
			s.activeProjectID = p.ID
			if targetDir == "" || p.NeedsReauth {
				// 没绑文件夹，或旧默认 home 授权已被收回待重新授权：
				// 只给默认工作区，不进 home。
				if dir, err := tools.DefaultWorkspaceDir(); err == nil {
					targetDir = dir
				}
			}
		} else {
			projectID = ""
		}
	}
	if projectID == "" {
		s.activeProjectID = ""
		if dir, err := tools.DefaultWorkspaceDir(); err == nil && dir != "" {
			targetDir = dir
		}
	}
	s.projMu.Unlock()

	if targetDir != "" {
		if s.agent != nil && s.agent.ChangeWorkDir != nil {
			if abs, err := s.agent.ChangeWorkDir(targetDir); err == nil && abs != "" {
				targetDir = abs
			}
		}
		s.setWorkDir(targetDir)
	}

	s.personalMu.Lock()
	s.loadPersonalLocked()
	s.activeProjectInstructions = strings.TrimSpace(instructions)
	s.personalMu.Unlock()
	// 释放 personalMu 后再同步 prompt（run 中则 pending 到 run 结束）。
	s.syncPersonalPrompt()
}

func (s *Server) getActiveProjectID() string {
	s.projMu.Lock()
	defer s.projMu.Unlock()
	return s.activeProjectID
}

// --- /api/projects & /api/sessions/move|pin HTTP handlers ---

func (s *Server) handleProjectsList(w http.ResponseWriter, r *http.Request) {
	s.projMu.Lock()
	s.loadProjectsLocked()
	out := make([]ProjectSpec, len(s.projects))
	for i, p := range s.projects {
		out[i] = withAutoCandidate(p)
	}
	activeID := s.activeProjectID
	s.projMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"projects":          out,
		"active_project_id": activeID,
		"workdir":           s.currentWorkDir(),
	})
}

func (s *Server) handleProjectImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path         string `json:"path"`
		Name         string `json:"name"`
		Icon         string `json:"icon"`
		Instructions string `json:"instructions"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// path 可选：不给就是建一个不绑文件夹的项目（只收拢对话与说明）。
	abs := ""
	if strings.TrimSpace(req.Path) != "" {
		resolved, err := resolveUserPath(req.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "文件夹不存在或不可访问"})
			return
		}
		abs = resolved
	}

	now := time.Now().Unix()
	s.projMu.Lock()
	s.loadProjectsLocked()
	if abs != "" {
		// 同一文件夹只能绑一个项目：重复建直接冲突报错并指出已有项目，
		// 不静默改名/覆盖已有项目（前端也会提前提示）。
		if existing := s.findProjectByPathLocked(abs); existing != nil {
			spec := *existing
			s.projMu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "这个文件夹已经是项目「" + spec.Name + "」了，不能重复建项目",
				"project": spec,
			})
			return
		}
	}

	name := strings.TrimSpace(req.Name)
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
		Icon:           strings.TrimSpace(req.Icon),
		Instructions:   req.Instructions,
		CreatedAt:      now,
		UpdatedAt:      now,
		PathAuthorized: abs != "",
		Source:         "manual",
	}
	s.projects = append([]ProjectSpec{spec}, s.projects...)
	saveErr := s.saveProjectsLocked()
	s.projMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存项目失败：" + saveErr.Error()})
		return
	}

	if abs != "" {
		s.wsMu.Lock()
		s.wsLoaded = true
		s.wsProjects = append([]string{abs}, s.wsProjects...)
		s.wsMu.Unlock()
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "project": spec})
}

func (s *Server) handleProjectUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           string  `json:"id"`
		Name         *string `json:"name"`
		Icon         *string `json:"icon"`
		Instructions *string `json:"instructions"`
		// Path 非 nil 时绑定/解绑文件夹：空字符串 = 解绑（项目与对话保留）。
		Path *string `json:"path"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}

	s.projMu.Lock()
	s.loadProjectsLocked()
	p := s.findProjectLocked(id)
	if p == nil {
		s.projMu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "项目不存在"})
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		p.Name = strings.TrimSpace(*req.Name)
	}
	if req.Icon != nil {
		p.Icon = strings.TrimSpace(*req.Icon)
	}
	if req.Instructions != nil {
		p.Instructions = *req.Instructions
	}
	if req.Path != nil {
		next := strings.TrimSpace(*req.Path)
		if next == "" {
			p.Path = ""
			p.PathAuthorized = false
			p.NeedsReauth = false
		} else {
			abs, err := resolveUserPath(next)
			if err != nil {
				s.projMu.Unlock()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if info, err := os.Stat(abs); err != nil || !info.IsDir() {
				s.projMu.Unlock()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "文件夹不存在或不可访问"})
				return
			}
			if other := s.findProjectByPathLocked(abs); other != nil && other.ID != id {
				s.projMu.Unlock()
				writeJSON(w, http.StatusConflict, map[string]any{"error": "这个文件夹已经绑在项目「" + other.Name + "」上了"})
				return
			}
			p.Path = abs
			// 显式选文件夹（含重新授权旧 home 记录）= 明确授权
			p.PathAuthorized = true
			p.NeedsReauth = false
		}
	}
	p.Source = "manual" // 用户编辑过 = 认领，不再进自动清理候选
	p.UpdatedAt = time.Now().Unix()
	spec := *p
	isActive := s.activeProjectID == id
	saveErr := s.saveProjectsLocked()
	s.projMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存项目失败：" + saveErr.Error()})
		return
	}

	if isActive {
		// 绑定/解绑文件夹后默认工作区随之切换；说明同步注入。
		s.applyProjectContext(id)
	}
	// 同步旧工作区视图（仅含已绑定且存在的文件夹）
	s.projMu.Lock()
	bound := make([]string, 0, len(s.projects))
	for _, item := range s.projects {
		if item.Path != "" {
			if info, err := os.Stat(item.Path); err == nil && info.IsDir() {
				bound = append(bound, item.Path)
			}
		}
	}
	s.projMu.Unlock()
	s.wsMu.Lock()
	s.wsLoaded = true
	s.wsProjects = bound
	s.wsMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "project": spec})
}

func (s *Server) handleProjectDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		var req struct {
			ID string `json:"id"`
		}
		_ = readJSONBody(r, &req)
		id = strings.TrimSpace(req.ID)
	}
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}

	var removedPath string
	s.projMu.Lock()
	s.loadProjectsLocked()
	next := make([]ProjectSpec, 0, len(s.projects))
	for _, p := range s.projects {
		if p.ID == id {
			removedPath = p.Path
			continue
		}
		next = append(next, p)
	}
	s.projects = next
	wasActive := s.activeProjectID == id
	saveErr := s.saveProjectsLocked()
	s.projMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存项目失败：" + saveErr.Error()})
		return
	}

	if removedPath != "" {
		s.wsMu.Lock()
		wsNext := make([]string, 0, len(s.wsProjects))
		for _, wp := range s.wsProjects {
			if !strings.EqualFold(filepath.Clean(wp), filepath.Clean(removedPath)) {
				wsNext = append(wsNext, wp)
			}
		}
		s.wsProjects = wsNext
		s.wsMu.Unlock()
	}

	// 将关联会话恢复为独立对话（不删除历史会话与磁盘文件）
	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	changed := false
	for sid, pid := range s.sessProjects {
		if pid == id {
			delete(s.sessProjects, sid)
			changed = true
		}
	}
	if changed {
		s.saveSessionMetaLocked()
	}
	s.sessMu.Unlock()

	if wasActive {
		s.applyProjectContext("")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleProjectsCleanup 处理存量自动项目的一次性清理提示：
// action=delete 只删仍是自动候选的项目（对话回对话区，不丢）；
// action=keep 把它们认领为 manual，以后不再提示。手动项目永不受影响。
func (s *Server) handleProjectsCleanup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.Action != "delete" && req.Action != "keep" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "action 必须是 delete 或 keep"})
		return
	}
	want := make(map[string]bool, len(req.IDs))
	for _, id := range req.IDs {
		want[strings.TrimSpace(id)] = true
	}
	var removedIDs []string
	kept := 0
	s.projMu.Lock()
	s.loadProjectsLocked()
	next := make([]ProjectSpec, 0, len(s.projects))
	for _, p := range s.projects {
		targeted := len(want) == 0 || want[p.ID]
		if targeted && isAutoCandidateProject(p) {
			if req.Action == "delete" {
				removedIDs = append(removedIDs, p.ID)
				continue
			}
			p.Source = "manual"
			p.UpdatedAt = time.Now().Unix()
			kept++
		}
		next = append(next, p)
	}
	s.projects = next
	wasActive := false
	for _, id := range removedIDs {
		if s.activeProjectID == id {
			wasActive = true
		}
	}
	saveErr := s.saveProjectsLocked()
	s.projMu.Unlock()
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存项目失败：" + saveErr.Error()})
		return
	}

	if len(removedIDs) > 0 {
		removed := make(map[string]bool, len(removedIDs))
		for _, id := range removedIDs {
			removed[id] = true
		}
		s.sessMu.Lock()
		s.ensureSessionMetaLocked()
		changed := false
		for sid, pid := range s.sessProjects {
			if removed[pid] {
				delete(s.sessProjects, sid)
				changed = true
			}
		}
		if changed {
			s.saveSessionMetaLocked()
		}
		s.sessMu.Unlock()
		if wasActive {
			s.applyProjectContext("")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(removedIDs), "kept": kept})
}

func (s *Server) handleMoveSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"session_id"`
		ProjectID string `json:"project_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sid := strings.TrimSpace(req.SessionID)
	pid := strings.TrimSpace(req.ProjectID)
	if sid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "session_id 不能为空"})
		return
	}
	if pid != "" {
		s.projMu.Lock()
		s.loadProjectsLocked()
		exists := s.findProjectLocked(pid) != nil
		s.projMu.Unlock()
		if !exists {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "目标项目不存在"})
			return
		}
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
	s.saveSessionMetaLocked()
	s.sessMu.Unlock()

	if s.agent != nil && s.agent.CurrentSessionID() == sid {
		s.applyProjectContext(pid)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session_id": sid, "project_id": pid})
}

func (s *Server) handlePinSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"session_id"`
		Pinned    bool   `json:"pinned"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "session_id 不能为空"})
		return
	}

	s.sessMu.Lock()
	s.ensureSessionMetaLocked()
	if s.sessPinned == nil {
		s.sessPinned = make(map[string]bool)
	}
	if req.Pinned {
		s.sessPinned[sid] = true
	} else {
		delete(s.sessPinned, sid)
	}
	s.saveSessionMetaLocked()
	s.sessMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session_id": sid, "pinned": req.Pinned})
}
