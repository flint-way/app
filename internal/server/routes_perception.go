package server

// perception 域路由：感知+记忆（默认全关，逐项授权）。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerPerceptionRoutes 注册 perception 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerPerceptionRoutes(mux *http.ServeMux) {
	// 感知（原 perception.go；含 PUT /api/personal/memories/{id}，历史归属保留）
	mux.HandleFunc("GET /api/perception/status", s.handlePerceptionStatus)
	mux.HandleFunc("PUT /api/perception/settings", s.handlePerceptionSettingsPut)
	mux.HandleFunc("POST /api/perception/pause", s.handlePerceptionPause)
	mux.HandleFunc("POST /api/perception/screen-look", s.handlePerceptionScreenLook)
	mux.HandleFunc("PUT /api/personal/memories/{id}", s.handlePersonalMemoryUpdate)
}
