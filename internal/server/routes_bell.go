package server

// bell 域路由：铃铛：运行中任务 + 完成提醒。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerBellRoutes 注册 bell 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerBellRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bell", s.handleBellGet)
	mux.HandleFunc("POST /api/bell/tasks/{id}/cancel", s.handleBellTaskCancel)
	mux.HandleFunc("POST /api/bell/notices/read", s.handleBellNoticesRead)
}
