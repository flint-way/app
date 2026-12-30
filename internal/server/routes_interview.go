package server

// interview 域路由：反问+计划（core/interview）。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
	"sync"
)

// registerInterviewRoutes 注册 interview 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerInterviewRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/interview/assess", s.handleInterviewAssess)
	mux.HandleFunc("POST /api/interview/start", s.handleInterviewStart)
	mux.HandleFunc("POST /api/interview/answer", s.handleInterviewAnswer)
	mux.HandleFunc("POST /api/interview/view", s.handleInterviewView)
	mux.HandleFunc("POST /api/interview/just-do-it", s.handleInterviewJustDoIt)
	mux.HandleFunc("POST /api/interview/confirm", s.handleInterviewConfirm)
}

// interviewState 是 interview 域在 Server 上的状态持有者：懒初始化的
// interviewService（handlers_interview.go，内存+文件持久化）与其锁、
// 测试注入路径。嵌入 Server，字段经提升访问（s.interviewMu 等不变）。
type interviewState struct {
	interviewMu   sync.Mutex
	interviewSvc  *interviewService
	interviewPath string // 仅测试注入
}
