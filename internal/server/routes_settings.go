package server

// settings 域路由：应用状态、settings.json、扩展开关、权限模式。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerSettingsRoutes 注册 settings 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/app/state", s.handleAppStateGet)
	mux.HandleFunc("PATCH /api/app/state", s.handleAppStatePatch)
	mux.HandleFunc("POST /api/app/state", s.handleAppStatePatch)
	mux.HandleFunc("POST /api/app/task-history", s.handleTaskHistoryAdd)
	mux.HandleFunc("GET /api/settings", s.handleSettingsGet)
	mux.HandleFunc("PATCH /api/settings", s.handleSettingsPatch)
	mux.HandleFunc("POST /api/settings", s.handleSettingsPatch)
	mux.HandleFunc("GET /api/extensions", s.handleExtensionsGet)
	mux.HandleFunc("POST /api/extensions/presets/{id}/toggle", s.handleExtensionPresetToggle)
	mux.HandleFunc("POST /api/extensions/tools/{name}/toggle", s.handleExtensionToolToggle)
	mux.HandleFunc("GET /api/permissions", s.handlePermissionsGet)
	mux.HandleFunc("POST /api/permissions", s.handlePermissionsSet)
}
