package server

import (
	"context"
	"github.com/flint-way/app/internal/tools"
	agent2 "github.com/flint-way/core/agent"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	wd := s.currentWorkDir()
	// 授权范围明示：default=Flintway 自己的默认工作区（没授权任何用户文件夹），
	// folder=用户显式绑定的文件夹，home=整个用户主目录（仅显式授权后才会出现）。
	scope := "folder"
	switch {
	case wd == "":
		scope = ""
	case tools.IsDefaultWorkspaceDir(wd):
		scope = "default"
	case tools.IsHomeDir(wd):
		scope = "home"
	}
	defaultWS, _ := tools.DefaultWorkspaceDir()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"mode":               s.mode,
		"model":              s.agent.Model,
		"models":             s.agent.GetModels(),
		"workdir":            wd,
		"workspace_scope":    scope,
		"default_workspace":  defaultWS,
		"rag":                s.agent.RAGStatus(),
		"metrics":            s.agent.GetMetrics(),
		"permission_mode":    s.agent.GetPermissionMode(),
		"fast_l1_granted":    s.fastL1Granted(),
		"risky_tools":        s.agent.GetRiskyTools(),
		"session_allowed":    s.agent.GetSessionAllowed(),
		"context_tokens":     s.agent.EstimateContextTokens(),
		"max_context_tokens": s.agent.MaxContextTokens,
		"dry_run":            s.agent.IsDryRun(),
		"model_store":        s.modelStoreOn.Load(),
		"staged_count":       len(s.agent.ListStaged()),
		"cache_stats":        s.agent.ToolCacheStats(),
		"master_mode":        s.agent.IsMasterMode(),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agent.GetMetrics())
}

// handleCost 返回会话 / Run 的美元成本累计、预算阈值与价目来源。
func (s *Server) handleCost(w http.ResponseWriter, r *http.Request) {
	snap := s.agent.GetMetrics()
	out := map[string]interface{}{
		"enabled":        s.agent.Cost != nil,
		"session_cost":   snap.CostUSD,
		"cost_by_model":  snap.CostByModel,
		"requests":       snap.TotalRequests,
		"pricing_source": "builtin",
	}
	if s.agent.Cost != nil {
		cs := s.agent.Cost.Snapshot()
		out["session_cost"] = cs.SessionCost
		out["run_cost"] = cs.RunCost
		out["limits"] = s.agent.Cost.Limits()
		out["soft_fired"] = cs.Phase == "soft_limit"
		out["pricing_source"] = s.agent.Cost.PricerSource()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePermissionsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"mode":            s.agent.GetPermissionMode(),
		"risky_tools":     s.agent.GetRiskyTools(),
		"session_allowed": s.agent.GetSessionAllowed(),
		"fast_l1_granted": s.fastL1Granted(),
	})
}

func (s *Server) handlePermissionsSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode                string   `json:"mode"`
		ClearSessionAllowed bool     `json:"clear_session_allowed"`
		RiskyTools          []string `json:"risky_tools,omitempty"`
		GrantFastL1         bool     `json:"grant_fast_l1"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if req.Mode != "" {
		if err := s.agent.SetPermissionMode(req.Mode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
			return
		}
	}
	if req.ClearSessionAllowed {
		s.agent.ClearSessionAllowed()
	}
	if req.RiskyTools != nil {
		s.agent.SetRiskyTools(req.RiskyTools)
	}
	if req.GrantFastL1 {
		s.grantFastL1()
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"mode":            s.agent.GetPermissionMode(),
		"risky_tools":     s.agent.GetRiskyTools(),
		"session_allowed": s.agent.GetSessionAllowed(),
		"fast_l1_granted": s.fastL1Granted(),
	})
}

func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	defs := s.agent.GetAllToolDefinitions()
	type toolInfo struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	tools := make([]toolInfo, 0, len(defs))
	for _, d := range defs {
		tools = append(tools, toolInfo{
			Name:        d.Function.Name,
			Description: d.Function.Description,
		})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	writeJSON(w, http.StatusOK, map[string]interface{}{"tools": tools})
}

func (s *Server) handleRAGStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agent.RAGStatus())
}

func (s *Server) handleRAGSetDir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := s.agent.EnableRAGSupport(ctx, req.Dir); err != nil {
		writeInternalError(w, "更新 RAG 知识库目录失败", err)
		return
	}
	writeJSON(w, http.StatusOK, s.agent.RAGStatus())
}

func (s *Server) handleRAGAddDocument(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source  string `json:"source"`
		Content string `json:"content"`
		Path    string `json:"path"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	source := strings.TrimSpace(req.Source)
	content := req.Content
	if p := strings.TrimSpace(req.Path); p != "" && strings.TrimSpace(content) == "" {
		resolved, err := resolveUserPath(p)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
			return
		}
		info, err := os.Stat(resolved)
		if err != nil || info.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "目标文件不存在或为目录"})
			return
		}
		if info.Size() > 2<<20 {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "单文件不能超过 2MB"})
			return
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "读取文件失败: " + err.Error()})
			return
		}
		content = string(data)
		if source == "" {
			source = resolved
		}
	}
	if source == "" {
		source = "note_" + time.Now().Format("20060102_150405")
	}
	if strings.TrimSpace(content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "文档内容不能为空"})
		return
	}
	chunks, err := s.agent.AddRAGDocument(r.Context(), source, content)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":     true,
		"source": source,
		"chunks": chunks,
		"rag":    s.agent.RAGStatus(),
	})
}

func (s *Server) handleRAGDeleteDocument(w http.ResponseWriter, r *http.Request) {
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" && r.Body != nil {
		var req struct {
			Source string `json:"source"`
		}
		_ = readJSONBody(r, &req)
		source = strings.TrimSpace(req.Source)
	}
	if source == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "source 不能为空"})
		return
	}
	if err := s.agent.RemoveRAGSource(r.Context(), source); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":     true,
		"source": source,
		"rag":    s.agent.RAGStatus(),
	})
}

func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agent.ToolCacheStats())
}

func (s *Server) handleCacheClear(w http.ResponseWriter, r *http.Request) {
	if s.agent.ToolCache != nil {
		s.agent.ToolCache.InvalidateAll("api")
	}
	writeJSON(w, http.StatusOK, s.agent.ToolCacheStats())
}

func (s *Server) handleExperiencesGet(w http.ResponseWriter, r *http.Request) {
	if s.agent.ExperienceStore == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"experiences": []interface{}{}})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	var items []agent2.Experience
	if q != "" {
		items = s.agent.ExperienceStore.Recall(q, 20)
	} else {
		items = s.agent.ExperienceStore.List("")
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"experiences": items})
}

func (s *Server) handleExperiencesAdd(w http.ResponseWriter, r *http.Request) {
	if s.agent.ExperienceStore == nil {
		http.Error(w, "经验记忆功能未启用", http.StatusBadRequest)
		return
	}
	var req agent2.Experience
	if err := readJSONBody(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	saved, err := s.agent.ExperienceStore.Remember(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleExperiencesDelete(w http.ResponseWriter, r *http.Request) {
	if s.agent.ExperienceStore == nil {
		http.Error(w, "经验记忆功能未启用", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	if !s.agent.ExperienceStore.Forget(id) {
		http.Error(w, "经验不存在", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleTasksList(w http.ResponseWriter, r *http.Request) {
	if s.agent.Tasks == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"tasks": []agent2.TaskInfo{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"tasks": s.agent.Tasks.List()})
}

func (s *Server) handleTaskStatus(w http.ResponseWriter, r *http.Request) {
	if s.agent.Tasks == nil {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "任务管理器未启用"})
		return
	}
	id := r.PathValue("id")
	info, logText, err := s.agent.Tasks.Status(id, 8192)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"task": info, "log": logText})
}

func (s *Server) handleTaskKill(w http.ResponseWriter, r *http.Request) {
	if s.agent.Tasks == nil {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "任务管理器未启用"})
		return
	}
	id := r.PathValue("id")
	if err := s.agent.Tasks.Kill(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"killed": id})
}

func (s *Server) handleModeGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"mode":      s.agent.GetRunMode(),
		"last_plan": s.agent.LastPlan,
	})
}

func (s *Server) handleModeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if err := s.agent.SetRunMode(req.Mode); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"mode": s.agent.GetRunMode()})
}
