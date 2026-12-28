package server

import (
	"encoding/json"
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
}

func (s *Server) resolveProjectsFile() string {
	if s.projectsFile != "" {
		return s.projectsFile
	}
	return workspaceProjectsFile()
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
	raw, err := os.ReadFile(file)
	if err != nil {
		return
	}

	var envelope struct {
		Projects []json.RawMessage `json:"projects"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return
	}

	now := time.Now().Unix()
	seen := make(map[string]bool)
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
			key := strings.ToLower(p)
			if seen[key] {
				continue
			}
			if info, err := os.Stat(p); err != nil || !info.IsDir() {
				continue
			}
			seen[key] = true
			name := filepath.Base(p)
			if name == "." || name == string(filepath.Separator) || name == "" {
				name = p
			}
			list = append(list, ProjectSpec{
				ID:        newPersonalID("proj"),
				Name:      name,
				Path:      p,
				CreatedAt: now,
				UpdatedAt: now,
			})
			continue
		}

		var spec ProjectSpec
		if json.Unmarshal(itemRaw, &spec) == nil {
			// 旧数据兼容：只有 path 的记录照常迁移；无 path 的新项目（不绑文件夹）也保留。
			// 绑定的文件夹暂时不存在（移动硬盘未挂载等）时保留项目但不进工作区视图，
			// 避免用户以为项目和其下对话丢了。
			if strings.TrimSpace(spec.Path) != "" {
				p := filepath.Clean(strings.TrimSpace(spec.Path))
				if abs, err := filepath.Abs(p); err == nil {
					p = abs
				}
				key := "path:" + strings.ToLower(p)
				if seen[key] {
					continue
				}
				seen[key] = true
				spec.Path = p
				if strings.TrimSpace(spec.Name) == "" {
					spec.Name = filepath.Base(p)
				}
			}
			if strings.TrimSpace(spec.ID) == "" {
				spec.ID = newPersonalID("proj")
				migrated = true
			}
			if seen["id:"+spec.ID] {
				continue
			}
			seen["id:"+spec.ID] = true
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
		}
	}
	s.projects = list
	// 同步旧的 wsProjects 视图以兼容 /api/workspace/*
	s.wsMu.Lock()
	s.wsLoaded = true
	s.wsProjects = make([]string, 0, len(list))
	for _, item := range list {
		if item.Path == "" {
			continue
		}
		if info, err := os.Stat(item.Path); err == nil && info.IsDir() {
			s.wsProjects = append(s.wsProjects, item.Path)
		}
	}
	s.wsMu.Unlock()

	if migrated {
		s.saveProjectsLocked()
	}
}

func (s *Server) saveProjectsLocked() {
	file := s.resolveProjectsFile()
	if file == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(map[string]any{"projects": s.projects}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(file, raw, 0o644)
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
	clean := filepath.Clean(strings.TrimSpace(path))
	for i := range s.projects {
		if strings.EqualFold(filepath.Clean(s.projects[i].Path), clean) {
			return &s.projects[i]
		}
	}
	return nil
}

// applyProjectContext 根据 projectID 切换工作目录与项目专属 SystemPrompt；
// 当 projectID 为空时进入无绑定独立对话模式（默认 CWD 回到用户主目录）。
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
			if targetDir == "" {
				if home, err := os.UserHomeDir(); err == nil {
					targetDir = home
				}
			}
		} else {
			projectID = ""
		}
	}
	if projectID == "" {
		s.activeProjectID = ""
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			targetDir = home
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
	s.syncPersonalPromptLocked()
	s.personalMu.Unlock()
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
	copy(out, s.projects)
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
		if existing := s.findProjectByPathLocked(abs); existing != nil {
			if strings.TrimSpace(req.Name) != "" {
				existing.Name = strings.TrimSpace(req.Name)
			}
			if strings.TrimSpace(req.Icon) != "" {
				existing.Icon = strings.TrimSpace(req.Icon)
			}
			if req.Instructions != "" {
				existing.Instructions = req.Instructions
			}
			existing.UpdatedAt = now
			spec := *existing
			s.saveProjectsLocked()
			s.projMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "project": spec})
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
		ID:           newPersonalID("proj"),
		Name:         name,
		Path:         abs,
		Icon:         strings.TrimSpace(req.Icon),
		Instructions: req.Instructions,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	s.projects = append([]ProjectSpec{spec}, s.projects...)
	s.saveProjectsLocked()
	s.projMu.Unlock()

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
		}
	}
	p.UpdatedAt = time.Now().Unix()
	spec := *p
	isActive := s.activeProjectID == id
	s.saveProjectsLocked()
	s.projMu.Unlock()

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
	s.saveProjectsLocked()
	s.projMu.Unlock()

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
