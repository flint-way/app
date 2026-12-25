package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/flint-way/app/internal/runtime"
	"github.com/flint-way/app/internal/server"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed tray.png
var appIcon []byte

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	cfg := newConfigStore()
	snap := cfg.Snapshot()

	opts := runtime.DefaultOptions()
	// 恢复上次使用的工作区（由 bridge 的 WorkspaceChangeListener 持久化）
	if snap.LastWorkspace != "" {
		if info, err := os.Stat(snap.LastWorkspace); err == nil && info.IsDir() {
			opts.WorkDir = snap.LastWorkspace
		}
	}

	ag, err := runtime.NewAgent(context.Background(), opts)
	if err != nil {
		log.Fatalf("初始化 Agent 失败: %v", err)
	}

	// 在本地随机可用端口启动统一 HTTP + SSE 服务，与 Web UI 共用同一套前端与能力
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("监听本地端口失败: %v", err)
	}
	srv := server.New(ag, "desktop")
	// 挂统一宿主桥：/api/native/* 由 server.WithHost 分发给 Wails 宿主，其余透传给统一服务。
	url := fmt.Sprintf("http://%s/", ln.Addr().String())
	host := &desktopHost{cfg: cfg, srv: srv, url: url}
	host.pinned.Store(snap.AlwaysOnTop)
	httpSrv := &http.Server{Handler: srv.WithHost(host)}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("本地 UI 服务异常退出: %v", err)
		}
	}()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()
	defer srv.Close()

	width, height := snap.Width, snap.Height
	if width < 960 || height < 600 {
		width, height = 1280, 820
	}

	app := application.New(application.Options{
		Name:        "Flintway",
		Description: "Flintway — Desktop Workspace",
		Icon:        appIcon,
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:    "Flintway",
		Width:    width,
		Height:   height,
		MinWidth: 960,
		MinHeight: 600,
		// 无边框：使用页面内的 .titlebar 作为标题栏（含品牌、会话路径与窗控按钮），
		// 由 ui/assets 里的 --wails-draggable 拖拽区负责移动窗口。
		Frameless:        true,
		AlwaysOnTop:      snap.AlwaysOnTop,
		InitialPosition:  application.WindowCentered,
		BackgroundType:   application.BackgroundTypeTranslucent,
		BackgroundColour: application.NewRGBA(10, 10, 12, 235),
		EnableFileDrop:   true,
		DevToolsEnabled:  true,
		URL:              url,
		Windows: application.WindowsWindow{
			BackdropType: application.Mica,
			Theme:        application.SystemDefault,
		},
	})
	// 窗口创建完成后注入宿主引用，之后前端的 window.* / workspace.pick 才可用。
	host.attach(app, win)

	// 原生文件/文件夹拖拽（零拷贝真实路径，不走浏览器 20MB 上传）
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		paths := e.Context().DroppedFiles()
		if len(paths) == 0 {
			return
		}
		isDir := false
		if len(paths) == 1 {
			if info, err := os.Stat(paths[0]); err == nil && info.IsDir() {
				isDir = true
			}
		}
		srv.EmitNativeEvent(server.NativeEvent{
			Type: "file_drop",
			Data: map[string]any{
				"paths":  paths,
				"is_dir": isDir,
			},
		})
	})

	// 全局快捷键 Alt+Space：呼出或隐藏 Quick-Ask 快速问答浮窗
	stopHotkey := startGlobalHotkey(func() {
		_, _ = host.Call("window.quickbar", nil)
	})
	defer stopHotkey()

	// 关闭窗口不退出：隐藏到系统托盘，托盘菜单「退出 Flintway」才真正结束进程
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if host.quitting.Load() {
			return
		}
		if w, h := win.Size(); w > 0 && h > 0 && !win.IsMaximised() {
			host.cfg.Update(func(c *desktopConfig) {
				c.Width = w
				c.Height = h
			})
		}
		e.Cancel()
		win.Hide()
	})

	// 系统托盘（桌面端专属）
	tray := app.SystemTray.New()
	host.setTray(tray)
	tray.SetIcon(appIcon)
	tray.SetTooltip("Flintway")
	menu := app.NewMenu()
	menu.Add("快速问答浮窗 (Alt+Space)").OnClick(func(ctx *application.Context) {
		_, _ = host.Call("window.quickbar", nil)
	})
	menu.Add("显示 / 隐藏主窗口").OnClick(func(ctx *application.Context) {
		if win.IsVisible() {
			win.Hide()
		} else {
			win.Show()
			win.Focus()
		}
	})
	menu.Add("新建独立窗口").OnClick(func(ctx *application.Context) {
		_, _ = host.Call("window.new", nil)
	})
	menu.Add("切换窗口置顶").OnClick(func(ctx *application.Context) {
		_, _ = host.Call("window.pin", nil)
	})
	menu.AddSeparator()
	menu.Add("退出 Flintway").OnClick(func(ctx *application.Context) {
		if w, h := win.Size(); w > 0 && h > 0 && !win.IsMaximised() {
			host.cfg.Update(func(c *desktopConfig) {
				c.Width = w
				c.Height = h
			})
		}
		host.quitting.Store(true)
		app.Quit()
	})
	tray.SetMenu(menu)
	tray.OnClick(func() {
		win.Show()
		win.Focus()
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
