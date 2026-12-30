package server

// models 域路由：模型配置/分组/远程拉取、系统提示、模型健康。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerModelsRoutes 注册 models 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerModelsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/models", s.handleModelsGet)
	mux.HandleFunc("POST /api/models", s.handleModelsSet)
	mux.HandleFunc("POST /api/models/add", s.handleModelsAdd)
	mux.HandleFunc("POST /api/models/remove", s.handleModelsRemove)
	mux.HandleFunc("GET /api/models/remote", s.handleRemoteModels)
	mux.HandleFunc("POST /api/models/sync", s.handleModelsSync)
	mux.HandleFunc("POST /api/models/fetch", s.handleModelsFetchFrom)
	mux.HandleFunc("POST /api/models/store", s.handleModelsStore)
	mux.HandleFunc("POST /api/models/groups", s.handleModelGroupUpsert)
	mux.HandleFunc("DELETE /api/models/groups/{id}", s.handleModelGroupDelete)
	mux.HandleFunc("POST /api/models/groups/{id}/fetch", s.handleModelGroupFetch)
	mux.HandleFunc("GET /api/prompt", s.handlePromptGet)
	mux.HandleFunc("POST /api/prompt", s.handlePromptSet)
	mux.HandleFunc("GET /api/health/models", s.handleModelHealth)
}
