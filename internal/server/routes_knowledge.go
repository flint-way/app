package server

// knowledge 域路由：知识库来源/检索 + RAG 文档。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerKnowledgeRoutes 注册 knowledge 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerKnowledgeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/knowledge/sources", s.handleKnowledgeSourcesList)
	mux.HandleFunc("POST /api/knowledge/sources", s.handleKnowledgeSourceUpsert)
	mux.HandleFunc("DELETE /api/knowledge/sources", s.handleKnowledgeSourceDelete)
	mux.HandleFunc("POST /api/knowledge/reindex", s.handleKnowledgeReindex)
	mux.HandleFunc("GET /api/knowledge/search", s.handleKnowledgeSearch)
	mux.HandleFunc("GET /api/rag/status", s.handleRAGStatus)
	mux.HandleFunc("POST /api/rag/dir", s.handleRAGSetDir)
	mux.HandleFunc("POST /api/rag/document", s.handleRAGAddDocument)
	mux.HandleFunc("DELETE /api/rag/document", s.handleRAGDeleteDocument)
}
