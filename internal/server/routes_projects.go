package server

// projects 域路由：项目（工作区）列表与导入/清理。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerProjectsRoutes 注册 projects 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerProjectsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects", s.handleProjectsList)
	mux.HandleFunc("POST /api/projects", s.handleProjectImport)
	mux.HandleFunc("PUT /api/projects", s.handleProjectUpdate)
	mux.HandleFunc("DELETE /api/projects", s.handleProjectDelete)
	mux.HandleFunc("POST /api/projects/cleanup", s.handleProjectsCleanup)
}
