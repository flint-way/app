package server

// personal 域路由：个人画像/记忆/待办（仅路由注册行搬家，handler 实现归持久化组）。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerPersonalRoutes 注册 personal 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerPersonalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/personal/profile", s.handlePersonalProfileGet)
	mux.HandleFunc("PUT /api/personal/profile", s.handlePersonalProfilePut)
	mux.HandleFunc("GET /api/personal/memories", s.handlePersonalMemoriesList)
	mux.HandleFunc("POST /api/personal/memories", s.handlePersonalMemoriesAdd)
	mux.HandleFunc("DELETE /api/personal/memories/{id}", s.handlePersonalMemoriesDelete)
	mux.HandleFunc("GET /api/personal/todos", s.handlePersonalTodosList)
	mux.HandleFunc("POST /api/personal/todos", s.handlePersonalTodosCreate)
	mux.HandleFunc("PUT /api/personal/todos/{id}", s.handlePersonalTodosUpdate)
	mux.HandleFunc("POST /api/personal/todos/{id}/toggle", s.handlePersonalTodosToggle)
	mux.HandleFunc("DELETE /api/personal/todos/{id}", s.handlePersonalTodosDelete)
	mux.HandleFunc("POST /api/personal/todos/{id}/snooze", s.handlePersonalTodosSnooze)
	mux.HandleFunc("GET /api/personal/briefing", s.handlePersonalBriefing)
	// 本地日历（calendar.go）：与待办同域注册，云端 CalDAV 走 MCP 预设。
	mux.HandleFunc("GET /api/calendar/events", s.handleCalendarEventsList)
	mux.HandleFunc("POST /api/calendar/events", s.handleCalendarEventsCreate)
	mux.HandleFunc("PUT /api/calendar/events/{id}", s.handleCalendarEventsUpdate)
	mux.HandleFunc("DELETE /api/calendar/events/{id}", s.handleCalendarEventsDelete)
}
