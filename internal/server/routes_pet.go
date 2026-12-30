package server

// pet 域路由：桌面伴侣状态与配置。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerPetRoutes 注册 pet 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerPetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pet/state", s.handlePetStateGet)
	mux.HandleFunc("POST /api/pet/config", s.handlePetConfigPost)
	mux.HandleFunc("POST /api/pet/toggle", s.handlePetToggle)
	mux.HandleFunc("POST /api/pet/open", s.handlePetOpen)
}
