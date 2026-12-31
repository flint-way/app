package server

// chat 域路由：聊天流、队列/接管、审批提交（confirm/plan/ask_user）、上传。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerChatRoutes 注册 chat 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerChatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/chat/stream", s.handleChatStream)
	mux.HandleFunc("POST /api/chat/queue", s.handleChatQueue)
	mux.HandleFunc("POST /api/chat/preempt", s.handleChatPreempt)
	mux.HandleFunc("POST /api/chat/stop", s.handleChatStop)
	mux.HandleFunc("DELETE /api/chat/queue", s.handleChatQueueClear)
	mux.HandleFunc("GET /api/master", s.handleMasterGet)
	mux.HandleFunc("POST /api/master", s.handleMasterSet)
	mux.HandleFunc("POST /api/confirm", s.handleConfirm)
	mux.HandleFunc("POST /api/upload", s.handleUpload)
	mux.HandleFunc("POST /api/screen/attachment", s.handleScreenAttachment)
	mux.HandleFunc("POST /api/plan/approve", s.handlePlanApprove)
	mux.HandleFunc("POST /api/ask_user", s.handleAskUserSubmit)
	mux.HandleFunc("GET /api/presenter/view", s.handlePresenterView)
}
