package server

// schedules 域路由：旧版定时任务（core scheduler 镜像，见 automation 注释）。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerSchedulesRoutes 注册 schedules 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerSchedulesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/schedules", s.handleSchedulesList)
	mux.HandleFunc("POST /api/schedules", s.handleScheduleUpsert)
	mux.HandleFunc("DELETE /api/schedules/{id}", s.handleScheduleDelete)
	mux.HandleFunc("POST /api/schedules/{id}/toggle", s.handleScheduleToggle)
	mux.HandleFunc("POST /api/schedules/{id}/run", s.handleScheduleRun)
}
