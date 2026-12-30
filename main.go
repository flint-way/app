package main

import (
	"context"
	_ "embed"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/flint-way/app/internal/runtime"
	"github.com/flint-way/app/internal/server"
	"github.com/flint-way/app/internal/singleinstance"
	"github.com/flint-way/app/internal/tools"
	"github.com/flint-way/app/internal/ui"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed tray.png
var appIcon []byte

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	// 单实例锁：重复启动时唤起已有实例主窗口后退出，避免双实例
	// 抢同一批数据文件互相覆盖。锁机制故障时 fail-open 继续启动。
	inst, instErr := singleinstance.Acquire("")
	if errors.Is(instErr, singleinstance.ErrAlreadyRunning) {
		log.Printf("Flintway 已在运行，已唤起已有窗口，本次启动退出")
		return
	}
	if instErr != nil {
		log.Printf("单实例锁获取失败（继续启动）: %v", instErr)
	} else {
		defer inst.Close()
	}

	cfg := newConfigStore()
	snap := cfg.Snapshot()

	opts := runtime.DefaultOptions()
	// 零绑定默认启动：默认工作区收窄到 Flintway 自己的 workspace 目录，
	// 不得默认授权整个用户主目录；访问其他位置需用户显式选文件夹绑定项目。
	if dir, err := tools.DefaultWorkspaceDir(); err == nil && dir != "" {
		opts.WorkDir = dir
	}

	ag, bgTasks, err := runtime.NewAgent(context.Background(), opts)
	if err != nil {
		log.Fatalf("初始化 Agent 失败: %v", err)
	}

	// 全量走 Wails v3 AssetServer + Service + Events 桥接（不再监听本地 HTTP 端口）
	subFS, err := fs.Sub(ui.Assets, "assets")
	if err != nil {
		log.Fatalf("加载嵌入前端资源失败: %v", err)
	}
	srv := server.New(ag, "desktop")
	srv.SetBackgroundTasks(bgTasks)

	url := "/"
	host := &desktopHost{cfg: cfg, srv: srv, url: url}
	host.pinned.Store(snap.AlwaysOnTop)
	wailsBridge := server.NewWailsBridge(srv, host)

	width, height := snap.Width, snap.Height
	if width < 960 || height < 600 {
		width, height = 1280, 820
	}

	app := application.New(application.Options{
		Name:        "Flintway",
		Description: "Flintway — Desktop Workspace",
		Icon:        appIcon,
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(subFS),
		},
		Services: []application.Service{
			application.NewService(wailsBridge),
		},
		Mac: application.MacOptions{
			// 主窗口关闭只隐藏、托盘/桌宠常驻（见下方 WindowClosing
			// hook）：最后一个窗口关闭不退出进程，与 Windows 行为一致；
			// 真正退出走托盘菜单「退出 Flintway」/ Cmd+Q。
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	wailsBridge.SetEmitter(func(name string, data any) {
		app.Event.Emit(name, data)
	})

	silentStart := false
	for _, a := range os.Args[1:] {
		if a == "--silent" {
			silentStart = true
			break
		}
	}

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Flintway",
		Width:     width,
		Height:    height,
		MinWidth:  960,
		MinHeight: 600,
		Hidden:    silentStart,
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
	// 重复启动唤起：显示并聚焦主窗口（注册前的唤起会补发）。
	if inst != nil {
		inst.OnWake(func() {
			win.Show()
			win.Focus()
		})
	}
	// 零打扰默认启动：桌宠默认隐藏，仅在用户主动从设置或托盘召唤时创建并显示
	srv.SetPetVisible(false)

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
				"paths":         paths,
				"is_dir":        isDir,
				"composer_refs": server.FormatDroppedPathRefs(srv.CurrentWorkDir(), paths),
			},
		})
	})

	// 全局快捷键 Alt+Space（快速问答）与 Alt+Shift+V（剪贴板历史）
	stopHotkey := startGlobalHotkeys(
		func() { _, _ = host.Call("window.quickbar", nil) },
		func() { _, _ = host.Call("window.quickbar", map[string]any{"mode": "clipboard"}) },
	)

	// 后台智能伴侣监听：剪贴板感知 + 自动归档目录巡检 + 桌宠空闲打盹
	bgCtx, bgCancel := context.WithCancel(context.Background())
	srv.StartClipboardWatcherWithSource(bgCtx, func() (string, string) {
		if app.Clipboard == nil {
			return "", ""
		}
		txt, _ := app.Clipboard.Text()
		if txt == "" {
			return "", ""
		}
		_, proc := getForegroundWindowInfo()
		return txt, proc
	})
	srv.StartFolderWatcher(bgCtx)
	srv.StartPetIdleWatcher(bgCtx)
	srv.StartProactiveEngine(bgCtx)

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
	menu.Add("剪贴板历史 (Alt+Shift+V)").OnClick(func(ctx *application.Context) {
		_, _ = host.Call("window.quickbar", map[string]any{"mode": "clipboard"})
	})
	menu.Add("显示 / 隐藏桌面动漫伴侣").OnClick(func(ctx *application.Context) {
		_, _ = host.Call("window.pet", nil)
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

	// 系统信号（终端 Ctrl+C / kill）走与托盘退出相同的优雅关闭，
	// 不直接消亡留孤儿子进程。
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		host.quitting.Store(true)
		app.Quit()
	}()

	runErr := app.Run()

	// 优雅关闭（有界）：停常驻监听与热键，关 agent/后台任务整树/
	// MCP 子进程；超时阶段放弃等待强行退出。不能用 log.Fatal 跳过。
	bgCancel()
	stopHotkey()
	srv.Shutdown(10 * time.Second)
	if runErr != nil {
		log.Printf("应用运行错误: %v", runErr)
		os.Exit(1)
	}
}
