package server

import (
	"context"
	"net/http"
	"strings"

	agent2 "github.com/flint-way/core/agent"

	"github.com/flint-way/app/internal/capability"
)

func (s *Server) modelsPayload(extra map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{
		"current":       s.agent.Model,
		"models":        s.agent.GetModels(),
		"endpoints":     s.agent.GetModelEndpoints(),
		"groups":        s.agent.GetModelGroups(),
		"persistent":    s.modelStoreOn.Load(),
		"pending_model": s.pendingModelName(),
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func (s *Server) handleModelsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.modelsPayload(nil))
}

func (s *Server) handleModelsAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model   string `json:"model"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if err := s.agent.AddModel(agent2.ModelEndpoint{
		Model:   req.Model,
		BaseURL: req.BaseURL,
		APIKey:  req.APIKey,
	}); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.modelsPayload(nil))
}

func (s *Server) handleModelsRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if !s.agent.RemoveModel(req.Model) {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "无法移除该模型（可能是当前使用中的模型或不存在）"})
		return
	}
	writeJSON(w, http.StatusOK, s.modelsPayload(nil))
}

func (s *Server) handleModelsSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "模型名称不能为空"})
		return
	}
	// SetModel 抢 core runMu：长 run 进行中旧实现无限阻塞、点击
	// 无反应。现走 agentRunMu 有界等待；超时则排队 pending，
	// run 结束后自动应用，点击立即得到「已排队」明确反馈。
	err := s.withAgentRunMu(func() error {
		// 本次切换是最新意图：清掉旧排队目标，防 withAgentRunMu
		// 收尾 drain 把旧 pending 覆盖到本次结果上。
		s.pendingModelMu.Lock()
		s.pendingModel = ""
		s.pendingModelMu.Unlock()
		return s.agent.SetModel(model)
	})
	if err != nil {
		if isAgentBusy(err) {
			s.queuePendingModel(model)
			writeJSON(w, http.StatusOK, s.modelsPayload(map[string]interface{}{
				"ok": true, "pending": true, "pending_model": model,
			}))
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	s.emitWailsEvent("models:update", map[string]any{"current": s.agent.Model})
	writeJSON(w, http.StatusOK, s.modelsPayload(map[string]interface{}{"ok": true, "pending": false}))
}

// handleRemoteModels 从当前生效的上游端点（GET /v1/models）拉取可用模型列表。
// 仅做协议转换：拉取逻辑由 Core 层 FetchRemoteModels 提供，错误文案已脱敏。
func (s *Server) handleRemoteModels(w http.ResponseWriter, r *http.Request) {
	items, err := s.agent.FetchRemoteModels(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"models":     items,
		"current":    s.agent.Model,
		"local":      s.agent.GetModels(),
		"count":      len(items),
		"persistent": s.modelStoreOn.Load(),
	})
}

// syncModels 把远端可用模型增量并入本地可选列表。
func (s *Server) syncModels(ctx context.Context) ([]string, error) {
	return s.agent.SyncRemoteModels(ctx)
}

// handleModelsSync 拉取远端模型并增量并入可选列表（不切换当前模型）。
func (s *Server) handleModelsSync(w http.ResponseWriter, r *http.Request) {
	added, err := s.syncModels(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.modelsPayload(map[string]interface{}{
		"ok":     true,
		"added":  len(added),
		"synced": added,
	}))
}

// handleModelsFetchFrom 从指定端点拉取模型列表（不改当前生效端点）。
// API Key 只在本次请求内使用，绝不回显到响应或写入日志。
func (s *Server) handleModelsFetchFrom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	base := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	low := strings.ToLower(base)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "接口地址必须以 http:// 或 https:// 开头"})
		return
	}
	items, err := s.agent.FetchRemoteModelsFrom(r.Context(), base, strings.TrimSpace(req.APIKey))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"models":   items,
		"count":    len(items),
		"base_url": base,
		"current":  s.agent.Model,
		"local":    s.agent.GetModels(),
	})
}

// handleModelsStore 启用 Core 的模型持久化（仅允许默认路径 ~/.flintway/models.json，不接受任意路径）。
func (s *Server) handleModelsStore(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.EnableModelStore(""); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	s.modelStoreOn.Store(true)
	writeJSON(w, http.StatusOK, s.modelsPayload(map[string]interface{}{
		"ok": true,
	}))
}

func (s *Server) handleModelGroupUpsert(w http.ResponseWriter, r *http.Request) {
	var req agent2.ModelGroup
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	saved, err := s.agent.UpsertModelGroup(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.modelsPayload(map[string]interface{}{
		"ok":    true,
		"group": saved,
	}))
}

func (s *Server) handleModelGroupDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.agent.DeleteModelGroup(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.modelsPayload(map[string]interface{}{
		"ok": true,
	}))
}

func (s *Server) handleModelGroupFetch(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	items, err := s.agent.FetchModelGroupRemote(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":     true,
		"models": items,
		"count":  len(items),
	})
}

func (s *Server) handlePromptGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"prompt": s.agent.SystemPrompt})
}

func (s *Server) handlePromptSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prompt string `json:"prompt"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	// 用户改提示词也不能把能力清单改没；同时更新 base，免得个人画像/
	// 项目指令同步时把用户的新提示词回滚成旧的。
	prompt := capability.Ensure(req.Prompt)
	// 与 run 互斥：等整轮 Run（含尾注移除）结束再改 Messages[0]，
	// 不与尾注注入/移除竞态；不持 personalMu 等待，避免锁环。
	err := s.withAgentRunMu(func() error {
		if err := s.agent.SetSystemPrompt(prompt); err != nil {
			return err
		}
		s.personalMu.Lock()
		s.baseSystemPrompt = prompt
		s.personalMu.Unlock()
		return nil
	})
	if err != nil {
		if writeAgentBusy(w, err) {
			return
		}
		writeInternalError(w, "保存系统提示词失败", err)
		return
	}
	// 重新拼入个人画像/项目指令后缀（释放 agentRunMu 后同步应用）。
	s.syncPersonalPrompt()
	writeJSON(w, http.StatusOK, map[string]interface{}{"prompt": s.agent.SystemPrompt})
}

func (s *Server) handleModelHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"models": s.agent.GetModelHealth()})
}
