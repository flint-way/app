package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flint-way/app/internal/server"
	"github.com/flint-way/app/internal/tools"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// desktopHost 实现 server.Host：把统一桥接层的原生动作委派给 Wails 窗口与对话框。
// HTTP 服务先于窗口启动，故用带锁的延迟注入（attach）。
type desktopHost struct {
	mu            sync.RWMutex
	app           *application.App
	win           application.Window
	quickWin      application.Window
	petWin        application.Window
	tray          *application.SystemTray
	srv           *server.Server
	url           string
	cfg           *configStore
	pinned        atomic.Bool
	quitting      atomic.Bool // 托盘「退出」置位，放行 WindowClosing 钩子
	petDragStartX int
	petDragStartY int
	petDocked     string // "" | "left" | "right"
	petPeeking    bool
}

func (h *desktopHost) attach(app *application.App, win application.Window) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.app = app
	h.win = win
}

func (h *desktopHost) setTray(tray *application.SystemTray) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tray = tray
}

func (h *desktopHost) ensurePetWindow() application.Window {
	h.mu.Lock()
	if h.petWin != nil {
		pw := h.petWin
		h.mu.Unlock()
		return pw
	}
	app := h.app
	url := h.url
	if app == nil || url == "" {
		h.mu.Unlock()
		return nil
	}
	pw := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Flintway Companion",
		Width:            220,
		Height:           260,
		MinWidth:         180,
		MinHeight:        220,
		Frameless:        true,
		AlwaysOnTop:      true,
		DisableResize:    true,
		InitialPosition:  application.WindowCentered,
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		DevToolsEnabled:  true,
		URL:              url + "?mode=pet",
		Windows: application.WindowsWindow{
			BackdropType:                      application.None,
			DisableFramelessWindowDecorations: true,
			HiddenOnTaskbar:                   true,
		},
	})
	pw.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if h.quitting.Load() {
			return
		}
		e.Cancel()
		pw.Hide()
	})
	wa := h.petWorkArea(pw)
	pw.SetPosition(wa.X+wa.Width-220, wa.Y+wa.Height-280)
	h.petDocked = "right"
	h.petWin = pw
	h.mu.Unlock()
	return pw
}

func (h *desktopHost) petWorkArea(pw application.Window) application.Rect {
	if pw != nil {
		if scr, err := pw.GetScreen(); err == nil && scr != nil {
			if scr.WorkArea.Width > 0 && scr.WorkArea.Height > 0 {
				return scr.WorkArea
			}
			if scr.Bounds.Width > 0 && scr.Bounds.Height > 0 {
				return scr.Bounds
			}
		}
	}
	return application.Rect{X: 0, Y: 0, Width: 1920, Height: 1040}
}

func (h *desktopHost) Available() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.app != nil && h.win != nil
}

// OnWorkspaceChange 实现 server.WorkspaceChangeListener：记住上次工作区，下次启动恢复。
func (h *desktopHost) OnWorkspaceChange(path string) {
	if h.cfg != nil {
		h.cfg.Update(func(c *desktopConfig) { c.LastWorkspace = path })
	}
}

// Call 返回 map[string]any，由 server/bridge.go 统一编码为 JSON 响应。
// 业务失败返回 error（bridge 会转成 200 + {"ok":false,"error":...}）。
func (h *desktopHost) Call(action string, args map[string]any) (map[string]any, error) {
	h.mu.RLock()
	app, win := h.app, h.win
	h.mu.RUnlock()
	if app == nil {
		return nil, fmt.Errorf("宿主尚未就绪")
	}

	switch action {
	case "window.minimize":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		win.Minimise()
	case "window.maximize":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		if win.IsMaximised() {
			win.UnMaximise()
		} else {
			win.Maximise()
		}
	case "window.close":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		// 关闭动作会走 WindowClosing 钩子 → 隐藏到系统托盘（托盘菜单「退出」才真正退出）
		win.Close()
	case "window.focus":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		win.Focus()
	case "window.hide":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		win.Hide()
	case "window.state":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		return map[string]any{"ok": true, "maximized": win.IsMaximised(), "pinned": h.pinned.Load()}, nil
	case "window.pin":
		if win == nil {
			return nil, fmt.Errorf("窗口尚未就绪")
		}
		next := !h.pinned.Load()
		if v, ok := args["pinned"].(bool); ok {
			next = v
		}
		h.pinned.Store(next)
		win.SetAlwaysOnTop(next)
		if h.cfg != nil {
			h.cfg.Update(func(c *desktopConfig) { c.AlwaysOnTop = next })
		}
		return map[string]any{"ok": true, "pinned": next}, nil
	case "window.new":
		if h.url == "" {
			return nil, fmt.Errorf("服务地址尚未就绪")
		}
		app.Window.NewWithOptions(application.WebviewWindowOptions{
			Title:            "Flintway",
			Width:            1180,
			Height:           760,
			MinWidth:         960,
			MinHeight:        600,
			Frameless:        true,
			InitialPosition:  application.WindowCentered,
			BackgroundType:   application.BackgroundTypeTranslucent,
			BackgroundColour: application.NewRGBA(10, 10, 12, 235),
			EnableFileDrop:   true,
			DevToolsEnabled:  true,
			URL:              h.url,
			Windows: application.WindowsWindow{
				BackdropType: application.Mica,
				Theme:        application.SystemDefault,
			},
		})
		return map[string]any{"ok": true}, nil
	case "window.quickbar":
		if h.url == "" {
			return nil, fmt.Errorf("服务地址尚未就绪")
		}
		mode := strings.TrimSpace(argString(args, "mode"))
		emitActiveCtx := func() {
			title, proc := getForegroundWindowInfo()
			if title != "" {
				app.Event.Emit("desktop:active_context", map[string]any{
					"title":   title,
					"process": proc,
				})
			}
		}
		h.mu.Lock()
		qw := h.quickWin
		if qw == nil {
			emitActiveCtx()
			qw = app.Window.NewWithOptions(application.WebviewWindowOptions{
				Title:            "Flintway Quick Ask",
				Width:            680,
				Height:           360,
				MinWidth:         560,
				MinHeight:        200,
				Frameless:        true,
				AlwaysOnTop:      true,
				InitialPosition:  application.WindowCentered,
				BackgroundType:   application.BackgroundTypeTranslucent,
				BackgroundColour: application.NewRGBA(10, 10, 12, 240),
				DevToolsEnabled:  true,
				URL:              h.url + "?mode=quickbar",
				Windows: application.WindowsWindow{
					BackdropType:    application.Mica,
					Theme:           application.SystemDefault,
					HiddenOnTaskbar: true,
				},
			})
			h.quickWin = qw
			h.mu.Unlock()
			qw.Show()
			qw.Focus()
			if mode != "" {
				app.Event.Emit("desktop:quickbar_mode", map[string]any{"mode": mode})
			}
			return map[string]any{"ok": true, "visible": true}, nil
		}
		h.mu.Unlock()
		if qw.IsVisible() && qw.IsFocused() && mode == "" {
			qw.Hide()
			return map[string]any{"ok": true, "visible": false}, nil
		}
		if !qw.IsVisible() {
			emitActiveCtx()
		}
		qw.Show()
		qw.Focus()
		if mode != "" {
			app.Event.Emit("desktop:quickbar_mode", map[string]any{"mode": mode})
		}
		return map[string]any{"ok": true, "visible": true}, nil
	case "window.showMain":
		h.mu.RLock()
		qw := h.quickWin
		h.mu.RUnlock()
		if qw != nil {
			qw.Hide()
		}
		if win != nil {
			if win.IsMinimised() {
				win.UnMinimise()
			}
			win.Show()
			win.Focus()
		}
		return map[string]any{"ok": true}, nil
	case "window.pet":
		if h.url == "" {
			return nil, fmt.Errorf("服务地址尚未就绪")
		}
		pw := h.ensurePetWindow()
		if pw == nil {
			return nil, fmt.Errorf("伴侣窗口创建失败")
		}
		if pw.IsVisible() {
			pw.Hide()
			return map[string]any{"ok": true, "visible": false}, nil
		}
		pw.Show()
		pw.Focus()
		return map[string]any{"ok": true, "visible": true}, nil
	case "pet.dragStart":
		pw := h.ensurePetWindow()
		if pw == nil {
			return nil, fmt.Errorf("伴侣窗口尚未就绪")
		}
		x, y := pw.Position()
		h.mu.Lock()
		h.petDragStartX = x
		h.petDragStartY = y
		h.petPeeking = false
		h.mu.Unlock()
		return map[string]any{"ok": true, "x": x, "y": y}, nil
	case "pet.dragMove":
		pw := h.ensurePetWindow()
		if pw == nil {
			return nil, fmt.Errorf("伴侣窗口尚未就绪")
		}
		dx, dy := 0, 0
		if v, ok := args["dx"].(float64); ok {
			dx = int(v)
		}
		if v, ok := args["dy"].(float64); ok {
			dy = int(v)
		}
		h.mu.RLock()
		nx, ny := h.petDragStartX+dx, h.petDragStartY+dy
		h.mu.RUnlock()
		pw.SetPosition(nx, ny)
		return map[string]any{"ok": true, "x": nx, "y": ny}, nil
	case "pet.dragEnd":
		pw := h.ensurePetWindow()
		if pw == nil {
			return nil, fmt.Errorf("伴侣窗口尚未就绪")
		}
		x, y := pw.Position()
		w, hh := pw.Size()
		wa := h.petWorkArea(pw)
		if y < wa.Y {
			y = wa.Y
		} else if y+hh > wa.Y+wa.Height {
			y = wa.Y + wa.Height - hh
		}
		docked := ""
		const snapThreshold = 56
		if x <= wa.X+snapThreshold {
			docked = "left"
			x = wa.X
		} else if x+w >= wa.X+wa.Width-snapThreshold {
			docked = "right"
			x = wa.X + wa.Width - w
		}
		pw.SetPosition(x, y)
		h.mu.Lock()
		h.petDocked = docked
		h.petPeeking = false
		h.mu.Unlock()
		return map[string]any{"ok": true, "x": x, "y": y, "docked": docked}, nil
	case "pet.dock":
		pw := h.ensurePetWindow()
		if pw == nil {
			return nil, fmt.Errorf("伴侣窗口尚未就绪")
		}
		side := argString(args, "side")
		_, y := pw.Position()
		w, hh := pw.Size()
		wa := h.petWorkArea(pw)
		if y < wa.Y {
			y = wa.Y
		} else if y+hh > wa.Y+wa.Height {
			y = wa.Y + wa.Height - hh
		}
		x := wa.X + wa.Width - w
		if side == "left" {
			x = wa.X
		} else {
			side = "right"
		}
		pw.SetPosition(x, y)
		h.mu.Lock()
		h.petDocked = side
		h.petPeeking = false
		h.mu.Unlock()
		return map[string]any{"ok": true, "x": x, "y": y, "docked": side}, nil
	case "pet.peek":
		pw := h.ensurePetWindow()
		if pw == nil {
			return nil, fmt.Errorf("伴侣窗口尚未就绪")
		}
		peek, _ := args["peek"].(bool)
		h.mu.RLock()
		docked := h.petDocked
		h.mu.RUnlock()
		if docked == "" {
			return map[string]any{"ok": true, "docked": "", "peeking": false}, nil
		}
		_, y := pw.Position()
		w, _ := pw.Size()
		wa := h.petWorkArea(pw)
		var x int
		if docked == "left" {
			if peek {
				x = wa.X - w/2
			} else {
				x = wa.X
			}
		} else {
			if peek {
				x = wa.X + wa.Width - w/2
			} else {
				x = wa.X + wa.Width - w
			}
		}
		pw.SetPosition(x, y)
		h.mu.Lock()
		h.petPeeking = peek
		h.mu.Unlock()
		return map[string]any{"ok": true, "docked": docked, "peeking": peek}, nil
	case "screen.capture":
		dataURL, err := captureScreenPNG()
		if err != nil {
			return nil, err
		}
		name := fmt.Sprintf("screenshot-%s.png", time.Now().Format("20060102-150405"))
		return map[string]any{
			"ok":   true,
			"url":  dataURL,
			"name": name,
			"mime": "image/png",
		}, nil
	case "notify.send":
		if onlyUnfocused, ok := args["only_if_unfocused"].(bool); ok && onlyUnfocused {
			if win != nil && win.IsVisible() && win.IsFocused() {
				return map[string]any{"ok": true, "skipped": true}, nil
			}
		}
		title := argString(args, "title")
		body := argString(args, "body")
		if err := sendNativeNotification(title, body); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "tray.status":
		h.mu.RLock()
		tray := h.tray
		h.mu.RUnlock()
		if tray != nil {
			tip := strings.TrimSpace(argString(args, "tooltip"))
			if tip == "" {
				tip = "Flintway"
			}
			tray.SetTooltip(tip)
		}
		return map[string]any{"ok": true}, nil
	case "perception.foreground":
		// 前台应用+窗口标题感知（Win 原生 / Mac osascript 需辅助功能权限 /
		// 其他平台 supported=false 明示降级）。黑名单过滤在 server 层。
		title, proc, supported, err := foregroundWindowInfo()
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok": true, "supported": supported, "title": title, "process": proc,
		}, nil
	case "clipboard.read":
		if app.Clipboard == nil {
			return nil, fmt.Errorf("剪贴板服务不可用")
		}
		txt, ok := app.Clipboard.Text()
		if !ok {
			txt = ""
		}
		return map[string]any{"ok": true, "text": txt}, nil
	case "clipboard.write":
		if app.Clipboard == nil {
			return nil, fmt.Errorf("剪贴板服务不可用")
		}
		app.Clipboard.SetText(argString(args, "text"))
		return map[string]any{"ok": true}, nil
	case "clipboard.read_image":
		// 剪贴板图片 → 对话附件形状（data URL）。无图片/平台不支持
		// 时返回人话错误，前端据此回退到文本读取，不静默。
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		data, err := tools.ReadClipboardImagePNG(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":   true,
			"url":  "data:image/png;base64," + base64.StdEncoding.EncodeToString(data),
			"name": fmt.Sprintf("clipboard-%s.png", time.Now().Format("20060102-150405")),
			"mime": "image/png",
			"type": "image",
		}, nil
	case "clipboard.write_image":
		// 本地图片文件 → 剪贴板（path 参数；data URL 超桥接体积上限不走这里）。
		path := strings.TrimSpace(argString(args, "path"))
		if path == "" {
			return nil, fmt.Errorf("缺少 path 参数（本地图片文件路径）")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		argJSON, _ := json.Marshal(map[string]string{
			"action": "write_image", "input_path": path,
		})
		if _, err := (&tools.ClipboardTool{}).Execute(ctx, string(argJSON)); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "path": path}, nil
	case "editor.open":
		path := strings.TrimSpace(argString(args, "path"))
		if path == "" {
			return nil, fmt.Errorf("缺少 path 参数")
		}
		line := 0
		if v, ok := args["line"].(float64); ok && v > 0 {
			line = int(v)
		}
		if err := openInExternalEditor(path, line); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "path": path}, nil
	case "workspace.pick":
		path, err := pickWorkspace(app, win)
		if err != nil {
			return nil, err
		}
		// 用户取消原生对话框返回空路径：显式 cancelled，前端据此
		// 静默返回，绝不误弹工作区浏览器弹窗。
		return map[string]any{"ok": true, "path": path, "cancelled": path == ""}, nil
	case "files.pick":
		paths, err := pickAttachments(app, win)
		if err != nil {
			return nil, err
		}
		files := make([]attachFile, 0, len(paths))
		if len(paths) > 0 {
			files, err = readFilesAsAttachments(paths)
			if err != nil {
				return nil, err
			}
		}
		return map[string]any{"ok": true, "files": files}, nil
	case "shell.reveal":
		path := strings.TrimSpace(argString(args, "path"))
		if path == "" {
			return nil, fmt.Errorf("缺少 path 参数")
		}
		if err := revealInFileManager(path); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "path": path}, nil
	case "shell.openTerminal":
		path := strings.TrimSpace(argString(args, "path"))
		if path == "" {
			return nil, fmt.Errorf("缺少 path 参数")
		}
		if err := openTerminalAt(path); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "path": path}, nil
	case "autostart.get":
		return map[string]any{"ok": true, "enabled": isAutostartEnabled()}, nil
	case "autostart.set":
		enabled, _ := args["enabled"].(bool)
		if err := setAutostartEnabled(enabled); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "enabled": isAutostartEnabled()}, nil
	default:
		return nil, fmt.Errorf("未知动作: %s", action)
	}
	return map[string]any{"ok": true, "action": action}, nil
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// pickWorkspace 调起原生目录选择对话框。用户取消时返回空路径与 nil 错误。
func pickWorkspace(app *application.App, win application.Window) (string, error) {
	dialog := app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(false).
		SetButtonText("选择工作区")
	if win != nil {
		dialog.AttachToWindow(win)
	}
	path, err := dialog.PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	return path, nil
}

// pickAttachments 调起原生文件多选对话框（桌面端专属附件入口）。
func pickAttachments(app *application.App, win application.Window) ([]string, error) {
	dialog := app.Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		SetTitle("选择附件").
		SetButtonText("添加附件")
	if win != nil {
		dialog.AttachToWindow(win)
	}
	paths, err := dialog.PromptForMultipleSelection()
	if err != nil {
		return nil, err
	}
	return paths, nil
}

const (
	maxAttachFiles = 8
	maxAttachTotal = 20 << 20 // 与 /api/upload 保持一致：总上限 20MB
)

type attachFile struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Mime string `json:"mime"`
}

// readFilesAsAttachments 把本地文件读成与 /api/upload 相同形状的 data URL。
func readFilesAsAttachments(paths []string) ([]attachFile, error) {
	if len(paths) > maxAttachFiles {
		paths = paths[:maxAttachFiles]
	}
	total := int64(0)
	out := make([]attachFile, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		total += info.Size()
		if total > maxAttachTotal {
			return nil, fmt.Errorf("附件总大小超过 20MB 上限")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("读取文件失败: %s", filepath.Base(p))
		}
		mimeType := mime.TypeByExtension(filepath.Ext(p))
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		out = append(out, attachFile{
			URL:  "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
			Name: filepath.Base(p),
			Mime: mimeType,
		})
	}
	return out, nil
}

// revealInFileManager 在系统文件管理器中打开目录，或定位到指定文件。
func revealInFileManager(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("路径不存在: %s", abs)
	}
	switch runtime.GOOS {
	case "windows":
		if info.IsDir() {
			return exec.Command("explorer.exe", abs).Start()
		}
		return exec.Command("explorer.exe", "/select,"+abs).Start()
	case "darwin":
		if info.IsDir() {
			return exec.Command("open", abs).Start()
		}
		return exec.Command("open", "-R", abs).Start()
	default:
		dir := abs
		if !info.IsDir() {
			dir = filepath.Dir(abs)
		}
		return exec.Command("xdg-open", dir).Start()
	}
}

// openTerminalAt 在系统终端中打开指定目录（Windows 优先 Windows Terminal）。
func openTerminalAt(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("不是有效目录: %s", abs)
	}
	switch runtime.GOOS {
	case "windows":
		if wt, err := exec.LookPath("wt.exe"); err == nil {
			return exec.Command(wt, "-d", abs).Start()
		}
		return exec.Command("cmd.exe", "/c", "start", "", "cmd.exe", "/K", "cd", "/d", abs).Start()
	case "darwin":
		return exec.Command("open", "-a", "Terminal", abs).Start()
	default:
		if term, err := exec.LookPath("x-terminal-emulator"); err == nil {
			return exec.Command(term, "-e", "bash", "-lc", fmt.Sprintf("cd %q && exec bash", abs)).Start()
		}
		return exec.Command("gnome-terminal", "--working-directory="+abs).Start()
	}
}

// openInExternalEditor 优先尝试在 VSCode / Cursor 中打开文件并定位到指定行，回退至系统文件管理器。
func openInExternalEditor(path string, line int) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	target := abs
	if line > 0 {
		target = fmt.Sprintf("%s:%d", abs, line)
	}
	for _, bin := range []string{"code", "code.cmd", "cursor", "cursor.cmd"} {
		if exe, err := exec.LookPath(bin); err == nil {
			if line > 0 {
				return exec.Command(exe, "--goto", target).Start()
			}
			return exec.Command(exe, abs).Start()
		}
	}
	return revealInFileManager(abs)
}
