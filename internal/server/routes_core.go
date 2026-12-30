package server

// core 域路由：静态资源与服务身份（meta/capabilities）。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"io/fs"
	"net/http"

	"github.com/flint-way/app/internal/ui"
)

// registerCoreRoutes 注册 core 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerCoreRoutes(mux *http.ServeMux) {
	subFS, err := fs.Sub(ui.Assets, "assets")
	if err == nil {
		fileServer := http.FileServer(http.FS(subFS))
		mux.Handle("GET /assets/", fileServer)
		mux.Handle("GET /brand.svg", fileServer)
		mux.Handle("GET /brand.png", fileServer)
	}
	mux.HandleFunc("GET /{$}", s.serveAsset("assets/index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/capabilities", s.handleCapabilities)
}
