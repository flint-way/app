package server

import (
	agent2 "github.com/flint-way/core/agent"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleCheckpointsList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"checkpoints": s.agent.ListCheckpoints()})
}

func (s *Server) handleCheckpointsSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	_ = readJSONBody(r, &req)
	var cp agent2.CheckpointSummary
	if err := s.withAgentRunMu(func() error { cp = s.agent.SaveCheckpoint(req.Label); return nil }); err != nil {
		if writeAgentBusy(w, err) {
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, cp)
}

func (s *Server) handleCheckpointsRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSONBody(r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
		http.Error(w, "请提供检查点 id", http.StatusBadRequest)
		return
	}
	var cp agent2.CheckpointSummary
	err := s.withAgentRunMu(func() error {
		var rerr error
		cp, rerr = s.agent.RestoreCheckpoint(req.ID)
		return rerr
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, cp)
}

func (s *Server) handleCheckpointsFork(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := readJSONBody(r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
		http.Error(w, "请提供检查点 id", http.StatusBadRequest)
		return
	}
	// 内部 ID 不上 UI：标题为空或带检查点 ID（如 Fork from cp-…）时，
	// 后端生成人话名「分支：<检查点标签>」。
	title := strings.TrimSpace(req.Title)
	if title == "" || strings.HasPrefix(strings.ToLower(title), "fork from") || strings.Contains(title, req.ID) {
		label := "当前对话"
		for _, cp := range s.agent.ListCheckpoints() {
			if cp.ID == req.ID && strings.TrimSpace(cp.Label) != "" {
				label = strings.TrimSpace(cp.Label)
				break
			}
		}
		title = "分支：" + label
	}
	var newID string
	err := s.withAgentRunMu(func() error {
		var rerr error
		newID, rerr = s.agent.ForkFromCheckpoint(req.ID, title)
		return rerr
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"session_id": newID})
}

func (s *Server) handleDryRunGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"enabled": s.agent.IsDryRun(),
		"staged":  s.agent.ListStaged(),
	})
}

func (s *Server) handleDryRunSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSONBody(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.agent.SetDryRun(req.Enabled)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"enabled": s.agent.IsDryRun(),
		"staged":  s.agent.ListStaged(),
	})
}

// handleReplayList 返回最近轨迹 run id 列表 + 已存回放摘要。
func (s *Server) handleReplayList(w http.ResponseWriter, r *http.Request) {
	runs, err := s.agent.ListRecentTraces(20)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	type replaySummary struct {
		ReplayID   string  `json:"replay_id"`
		OriginRun  string  `json:"origin_run"`
		Model      string  `json:"model"`
		Steps      int     `json:"steps"`
		Tokens     int64   `json:"tokens"`
		CostUSD    float64 `json:"cost_usd"`
		StopReason string  `json:"stop_reason"`
		CreatedAt  string  `json:"created_at"`
	}
	summaries := make([]replaySummary, 0)
	for _, id := range s.agent.ListReplays(20) {
		res, ok := s.agent.GetReplay(id)
		if !ok {
			continue
		}
		summaries = append(summaries, replaySummary{
			ReplayID:   res.ReplayID,
			OriginRun:  res.OriginRun,
			Model:      res.Model,
			Steps:      res.Steps,
			Tokens:     res.Tokens,
			CostUSD:    res.CostUSD,
			StopReason: res.StopReason,
			CreatedAt:  res.CreatedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"runs":    runs,
		"replays": summaries,
	})
}

// handleReplayRun 回放一条轨迹：POST {"run_id":"...","model":"...","system_prompt":"...","tools":["a","b"],"max_steps":N,"worktree":bool,"keep_worktree":bool}
func (s *Server) handleReplayRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RunID        string   `json:"run_id"`
		Model        string   `json:"model"`
		SystemPrompt string   `json:"system_prompt"`
		Tools        []string `json:"tools"`
		MaxSteps     int      `json:"max_steps"`
		Worktree     bool     `json:"worktree"`
		KeepWorktree bool     `json:"keep_worktree"`
	}
	if err := readJSONBody(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.RunID) == "" {
		http.Error(w, "请提供 run_id", http.StatusBadRequest)
		return
	}
	opt := agent2.ReplayOptions{Model: req.Model, SystemPrompt: req.SystemPrompt, ToolSet: req.Tools,
		MaxSteps: req.MaxSteps, Worktree: req.Worktree, KeepWorktree: req.KeepWorktree}
	var res *agent2.ReplayResult
	err := s.withAgentRunMu(func() error {
		var rerr error
		res, rerr = s.agent.ReplayTrace(r.Context(), req.RunID, opt)
		return rerr
	})
	if err != nil {
		if res != nil {
			writeJSON(w, http.StatusOK, res)
		} else {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleReplayGet 返回一条已存回放的完整详情。
func (s *Server) handleReplayGet(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "请提供 id", http.StatusBadRequest)
		return
	}
	res, ok := s.agent.GetReplay(id)
	if !ok {
		http.Error(w, "未找到回放", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleReplayCompare 原参数回放 + 变体回放，返回 base/variant/diff。
func (s *Server) handleReplayCompare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RunID        string   `json:"run_id"`
		Model        string   `json:"model"`
		SystemPrompt string   `json:"system_prompt"`
		Tools        []string `json:"tools"`
		MaxSteps     int      `json:"max_steps"`
		Worktree     bool     `json:"worktree"`
		KeepWorktree bool     `json:"keep_worktree"`
	}
	if err := readJSONBody(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.RunID) == "" {
		http.Error(w, "请提供 run_id", http.StatusBadRequest)
		return
	}
	opt := agent2.ReplayOptions{Model: req.Model, SystemPrompt: req.SystemPrompt, ToolSet: req.Tools,
		MaxSteps: req.MaxSteps, Worktree: req.Worktree, KeepWorktree: req.KeepWorktree}
	var base, variant *agent2.ReplayResult
	var diff *agent2.ReplayDiff
	err := s.withAgentRunMu(func() error {
		var rerr error
		base, variant, diff, rerr = s.agent.ReplayAndCompare(r.Context(), req.RunID, opt)
		return rerr
	})
	if err != nil {
		if base != nil {
			writeJSON(w, http.StatusOK, map[string]interface{}{"base": base, "variant": nil, "diff": nil, "error": err.Error()})
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"base": base, "variant": variant, "diff": diff})
}

// handleReplayDiff 对比两条回放，或回放 vs 原始 run。
func (s *Server) handleReplayDiff(w http.ResponseWriter, r *http.Request) {
	var req struct {
		A string `json:"a"`
		B string `json:"b"`
	}
	if err := readJSONBody(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.A == "" {
		http.Error(w, "请提供 a", http.StatusBadRequest)
		return
	}
	x, ok := s.agent.GetReplay(req.A)
	if !ok {
		http.Error(w, "未找到回放 a", http.StatusNotFound)
		return
	}
	if req.B != "" {
		y, ok2 := s.agent.GetReplay(req.B)
		if !ok2 {
			http.Error(w, "未找到回放 b", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, agent2.DiffReplays(x, y))
		return
	}
	diff, err := s.agent.ReplayDiffOrigin(x)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// handleDryRunCommit 处理事务性提交。
func (s *Server) handleDryRunCommit(w http.ResponseWriter, r *http.Request) {
	outcome, err := s.agent.CommitStagedVerified(r.Context())
	if err != nil {
		writeInternalError(w, "提交预演变更失败", err)
		return
	}
	if outcome == nil {
		outcome = &agent2.CommitOutcome{}
	}
	writeJSON(w, http.StatusOK, outcome)
}

// handleVerifyGet 返回当前生效的提交验证配置（.flintway/verify.json），未配置时 configured=false。
func (s *Server) handleVerifyGet(w http.ResponseWriter, _ *http.Request) {
	resp := map[string]interface{}{
		"configured": s.agent.VerifierConfigured(),
		"verifier":   s.agent.DescribeVerifier(),
	}
	if cfg := s.agent.VerifierConfig(); cfg != nil {
		resp["config"] = cfg
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleVerifyReload 重新读取 .flintway/verify.json（编辑配置后无需重启）。
func (s *Server) handleVerifyReload(w http.ResponseWriter, _ *http.Request) {
	if s.agent.ReloadVerifier != nil {
		s.agent.ReloadVerifier()
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"configured": s.agent.VerifierConfigured(),
		"verifier":   s.agent.DescribeVerifier(),
		"config":     s.agent.VerifierConfig(),
	})
}

// handlePolicyReplay 把 audit.jsonl 里的历史工具调用重过一遍当前策略，返回策略回归报告。
// 用于改策略前后对比：哪些过去放行的现在被收紧、哪些过去拦的现在放宽。
func (s *Server) handlePolicyReplay(w http.ResponseWriter, _ *http.Request) {
	rep, err := s.agent.ReplayPolicyHistory()
	if err != nil {
		writeInternalError(w, "policy replay", err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleDryRunDiscard(w http.ResponseWriter, r *http.Request) {
	n := s.agent.DiscardStaged()
	writeJSON(w, http.StatusOK, map[string]int{"discarded": n})
}
