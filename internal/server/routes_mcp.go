package server

// mcp 域路由：MCP 服务管理 + 生态（市场/OAuth/工具权限/健康）。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerMCPRoutes 注册 mcp 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerMCPRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mcp/runtimes", s.handleMCPRuntimes)
	mux.HandleFunc("POST /api/mcp/runtimes/install", s.handleMCPRuntimeInstall)
	mux.HandleFunc("GET /api/mcp/servers", s.handleMCPServersList)
	mux.HandleFunc("POST /api/mcp/servers", s.handleMCPServerUpsert)
	mux.HandleFunc("DELETE /api/mcp/servers/{id}", s.handleMCPServerDelete)
	mux.HandleFunc("POST /api/mcp/servers/{id}/start", s.handleMCPServerStart)
	mux.HandleFunc("POST /api/mcp/servers/{id}/stop", s.handleMCPServerStop)
	mux.HandleFunc("POST /api/mcp/presets/{id}/install", s.handleMCPPresetInstall)
	// MCP 生态：市场 / OAuth / 工具权限 / 健康重连（原 mcp_eco.go）
	mux.HandleFunc("GET /api/mcp/market", s.handleMCPMarketList)
	mux.HandleFunc("PUT /api/mcp/market/registry", s.handleMCPMarketRegistry)
	mux.HandleFunc("POST /api/mcp/market/{id}/install", s.handleMCPMarketInstall)
	mux.HandleFunc("GET /api/mcp/health", s.handleMCPHealth)
	mux.HandleFunc("POST /api/mcp/servers/{id}/reconnect", s.handleMCPReconnect)
	mux.HandleFunc("PUT /api/mcp/servers/{id}/tools/{tool}/permission", s.handleMCPToolPermission)
	mux.HandleFunc("POST /api/mcp/servers/{id}/oauth/start", s.handleMCPOAuthStart)
	mux.HandleFunc("POST /api/mcp/servers/{id}/oauth/complete", s.handleMCPOAuthComplete)
	mux.HandleFunc("PUT /api/mcp/servers/{id}/oauth/config", s.handleMCPOAuthConfig)
	mux.HandleFunc("DELETE /api/mcp/servers/{id}/oauth", s.handleMCPOAuthDisconnect)
	// E2 安全：开发者模式四防线 + 写 scope 二次授权（mcp_security.go）
	mux.HandleFunc("GET /api/mcp/security", s.handleMCPSecurity)
	mux.HandleFunc("POST /api/mcp/security/developer-mode", s.handleMCPDeveloperMode)
	mux.HandleFunc("POST /api/mcp/servers/{id}/security/authorize", s.handleMCPConnectorAuthorize)
	mux.HandleFunc("POST /api/mcp/servers/{id}/security/confirm-first-launch", s.handleMCPConnectorConfirmFirstLaunch)
	mux.HandleFunc("POST /api/mcp/servers/{id}/security/write-scope", s.handleMCPConnectorWriteScope)
	mux.HandleFunc("POST /api/mcp/servers/{id}/security/revoke", s.handleMCPConnectorRevoke)
}
