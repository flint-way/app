package server

// sessions 域路由：会话列表/切换/归档/置顶/移动/回滚。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerSessionsRoutes 注册 sessions 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerSessionsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.handleSessionMessages)
	mux.HandleFunc("POST /api/sessions", s.handleNewSession)
	mux.HandleFunc("POST /api/sessions/switch", s.handleSwitchSession)
	mux.HandleFunc("POST /api/sessions/rename", s.handleRenameSession)
	mux.HandleFunc("POST /api/sessions/archive", s.handleArchiveSession)
	mux.HandleFunc("POST /api/sessions/move", s.handleMoveSession)
	mux.HandleFunc("POST /api/sessions/pin", s.handlePinSession)
	mux.HandleFunc("POST /api/sessions/rollback", s.handleRollback)
	mux.HandleFunc("DELETE /api/sessions", s.handleDeleteSession)
}
