package server

// proactive 域路由：主动唤醒触发/简报/健康、记忆候选。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerProactiveRoutes 注册 proactive 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerProactiveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/proactive/trigger", s.handleProactiveTrigger)
	mux.HandleFunc("GET /api/proactive/briefing", s.handleProactiveBriefing)
	mux.HandleFunc("GET /api/proactive/health", s.handleProactiveHealth)
	mux.HandleFunc("GET /api/proactive/memory-candidates", s.handleMemoryCandidatesList)
	mux.HandleFunc("POST /api/proactive/memory-candidates/resolve", s.handleMemoryCandidateResolve)
}
