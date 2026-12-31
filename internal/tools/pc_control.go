package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

// PCAppControlTool 管理本机软件的列举、启动、切换焦点与关闭。
type PCAppControlTool struct{}

func (t *PCAppControlTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategorySystem,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *PCAppControlTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_app_control",
		Description: "电脑软件控制：查找已安装应用、查看当前打开的窗口、启动软件、切换窗口到前台或关闭指定软件。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list_installed", "list_windows", "launch", "focus", "close", "arrange"},
					"description": "操作类型：list_installed 已安装软件，list_windows 打开的窗口，launch 启动，focus 切到前台，close 关闭，arrange 分屏排版",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "应用名称、关键字或进程名（如 微信、Chrome、notepad）",
				},
				"pid": map[string]any{
					"type":        "integer",
					"description": "可选进程 PID（用于 close / focus / arrange）",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "list_installed 时的筛选关键字",
				},
				"layout": map[string]any{
					"type":        "string",
					"enum":        []string{"left", "right", "center", "maximize"},
					"description": "arrange 分屏布局：left 左半屏、right 右半屏、center 居中、maximize 最大化",
				},
				"monitor": map[string]any{
					"type":        "integer",
					"description": "可选显示器编号（0 开始，默认主屏 0）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *PCAppControlTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action  string `json:"action"`
		Name    string `json:"name"`
		PID     int    `json:"pid"`
		Query   string `json:"query"`
		Layout  string `json:"layout"`
		Monitor int    `json:"monitor"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	switch args.Action {
	case "list_installed":
		items := scanInstalledShortcuts(args.Query)
		if len(items) > 40 {
			items = items[:40]
		}
		b, _ := json.MarshalIndent(map[string]any{"count": len(items), "apps": items}, "", "  ")
		return string(b), nil
	case "list_windows":
		if runtime.GOOS != "windows" {
			return "仅支持 Windows 窗口列举", nil
		}
		ps := `Get-Process | Where-Object { $_.MainWindowTitle -ne '' } | Select-Object Name, Id, MainWindowTitle | ConvertTo-Json -Compress`
		out, err := runPS(ctx, ps)
		if err != nil {
			return "", err
		}
		return out, nil
	case "launch":
		return launchAppByName(args.Name)
	case "focus":
		return focusWindow(ctx, args.Name, args.PID)
	case "close":
		return closeApp(ctx, args.Name, args.PID)
	case "arrange":
		return arrangeWindow(ctx, args.Name, args.PID, args.Layout, args.Monitor)
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}

func arrangeWindow(ctx context.Context, name string, pid int, layout string, monitor int) (string, error) {
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("窗口分屏排版仅支持 Windows")
	}
	layout = strings.ToLower(strings.TrimSpace(layout))
	if layout == "" {
		layout = "left"
	}
	if monitor < 0 {
		monitor = 0
	}
	ps := fmt.Sprintf(`
Add-Type @"
using System;
using System.Runtime.InteropServices;
public class WinArrange {
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern bool MoveWindow(IntPtr hWnd, int X, int Y, int nWidth, int nHeight, bool bRepaint);
}
"@
Add-Type -AssemblyName System.Windows.Forms
$pidVal = %d
$nameVal = '%s'
$p = $null
if ($pidVal -gt 0) {
  $p = Get-Process -Id $pidVal -ErrorAction SilentlyContinue
} elseif ($nameVal -ne '') {
  $p = Get-Process | Where-Object { $_.MainWindowHandle -ne 0 -and ($_.Name -like "*$nameVal*" -or $_.MainWindowTitle -like "*$nameVal*") } | Select-Object -First 1
}
if ($null -eq $p -or $p.MainWindowHandle -eq 0) { throw "未找到可排版的窗口" }
$screens = [System.Windows.Forms.Screen]::AllScreens
$idx = %d
if ($idx -ge $screens.Length) { $idx = 0 }
$area = $screens[$idx].WorkingArea
$hwnd = $p.MainWindowHandle
$layout = '%s'
if ($layout -eq 'maximize') {
  [WinArrange]::ShowWindow($hwnd, 3) | Out-Null
} else {
  [WinArrange]::ShowWindow($hwnd, 9) | Out-Null
  $x = $area.X; $y = $area.Y; $w = $area.Width; $h = $area.Height
  switch ($layout) {
    'left'   { $w = [int]($area.Width / 2) }
    'right'  { $w = [int]($area.Width / 2); $x = $area.X + $w }
    'center' { $w = [int]($area.Width * 0.72); $h = [int]($area.Height * 0.82); $x = $area.X + [int](($area.Width - $w) / 2); $y = $area.Y + [int](($area.Height - $h) / 2) }
  }
  [WinArrange]::MoveWindow($hwnd, $x, $y, $w, $h, $true) | Out-Null
}
[WinArrange]::SetForegroundWindow($hwnd) | Out-Null
"已将 $($p.Name) 窗口排版为 $layout (显示器 #$idx)"
`, pid, strings.ReplaceAll(name, "'", "''"), monitor, layout)
	return runPS(ctx, ps)
}

type shortcutItem struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func scanInstalledShortcuts(query string) []shortcutItem {
	q := strings.ToLower(strings.TrimSpace(query))
	var roots []string
	if appData := os.Getenv("APPDATA"); appData != "" {
		roots = append(roots, filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	if progData := os.Getenv("ProgramData"); progData != "" {
		roots = append(roots, filepath.Join(progData, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	var out []shortcutItem
	seen := map[string]bool{}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".lnk") {
				return nil
			}
			name := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			if q != "" && !strings.Contains(strings.ToLower(name), q) {
				return nil
			}
			key := strings.ToLower(name)
			if seen[key] {
				return nil
			}
			seen[key] = true
			out = append(out, shortcutItem{Name: name, Path: p})
			return nil
		})
	}
	return out
}

func launchAppByName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("应用名称不能为空")
	}
	if strings.ContainsAny(name, "&|;`$><\r\n") {
		return "", fmt.Errorf("应用名称包含非法字符")
	}
	if runtime.GOOS == "windows" {
		matches := scanInstalledShortcuts(name)
		if len(matches) > 0 {
			target := matches[0].Path
			if err := exec.Command("cmd.exe", "/c", "start", "", target).Start(); err != nil {
				return "", err
			}
			return fmt.Sprintf("已启动 %s (%s)", matches[0].Name, target), nil
		}
		if err := exec.Command("cmd.exe", "/c", "start", "", name).Start(); err != nil {
			return "", fmt.Errorf("启动 %s 失败: %w", name, err)
		}
		return "已尝试启动 " + name, nil
	}
	if err := exec.Command(name).Start(); err != nil {
		return "", err
	}
	return "已启动 " + name, nil
}

func focusWindow(ctx context.Context, name string, pid int) (string, error) {
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("仅支持 Windows 窗口切换")
	}
	filter := ""
	if pid > 0 {
		filter = fmt.Sprintf("$_.Id -eq %d", pid)
	} else if strings.TrimSpace(name) != "" {
		safe := strings.ReplaceAll(strings.TrimSpace(name), "'", "''")
		filter = fmt.Sprintf("($_.Name -like '*%s*' -or $_.MainWindowTitle -like '*%s*') -and $_.MainWindowHandle -ne 0", safe, safe)
	} else {
		return "", fmt.Errorf("请提供 name 或 pid")
	}
	ps := fmt.Sprintf(`
Add-Type @"
using System;
using System.Runtime.InteropServices;
public class WinFocus {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
}
"@
$p = Get-Process | Where-Object { %s } | Select-Object -First 1
if ($null -eq $p) { throw "未找到匹配的窗口" }
[WinFocus]::ShowWindow($p.MainWindowHandle, 9) | Out-Null
[WinFocus]::SetForegroundWindow($p.MainWindowHandle) | Out-Null
"已切换到: $($p.Name) ($($p.MainWindowTitle))"
`, filter)
	return runPS(ctx, ps)
}

func closeApp(ctx context.Context, name string, pid int) (string, error) {
	if pid > 0 {
		if pid <= 4 || pid == os.Getpid() {
			return "", fmt.Errorf("安全拦截：禁止终止系统关键进程或当前应用自身 (PID %d)", pid)
		}
		if runtime.GOOS != "windows" {
			return "已发送终止信号", exec.CommandContext(ctx, "kill", strconv.Itoa(pid)).Run()
		}
		ps := fmt.Sprintf(`$p = Get-Process -Id %d -ErrorAction Stop; Stop-Process -Id %d -ErrorAction Stop; "已关闭 $($p.Name) (PID %d)"`, pid, pid, pid)
		return runPS(ctx, ps)
	}
	trimmed := strings.TrimSpace(name)
	if len([]rune(trimmed)) < 2 {
		return "", fmt.Errorf("进程名至少需要 2 个字符，禁止模糊误杀")
	}
	if localtools.IsProtectedProcessName(trimmed) {
		return "", fmt.Errorf("安全拦截：禁止终止受保护的系统或自身进程 (%s)", trimmed)
	}
	if runtime.GOOS != "windows" {
		return "已关闭 " + trimmed, exec.CommandContext(ctx, "pkill", "-x", trimmed).Run()
	}
	safe := strings.ReplaceAll(strings.TrimSuffix(trimmed, ".exe"), "'", "''")
	ps := fmt.Sprintf(`$ps = Get-Process | Where-Object { $_.Name -ieq '%s' }; if (-not $ps) { throw "未找到运行中的进程: %s" }; $ps | Stop-Process -ErrorAction Stop; "已关闭 $($ps.Count) 个 %s 进程"`, safe, safe, safe)
	return runPS(ctx, ps)
}

// PCSystemControlTool 提供音量调节、锁屏、睡眠、关机及打开网页等系统控制能力。
type PCSystemControlTool struct{}

func (t *PCSystemControlTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategorySystem,
		SideEffect:  true,
		DefaultTier: "L2_CRITICAL",
	}
}

func (t *PCSystemControlTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_system_control",
		Description: "电脑系统控制：调节音量/静音、锁屏、睡眠、定时关机/取消关机，或在默认浏览器打开网页。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"volume_up", "volume_down", "volume_mute", "lock", "sleep", "shutdown", "cancel_shutdown", "open_url"},
					"description": "控制动作",
				},
				"url": map[string]any{
					"type":        "string",
					"description": "open_url 时必填",
				},
				"delay_seconds": map[string]any{
					"type":        "integer",
					"description": "shutdown 延迟秒数（默认 60）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *PCSystemControlTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action       string `json:"action"`
		URL          string `json:"url"`
		DelaySeconds int    `json:"delay_seconds"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		if args.Action == "open_url" && args.URL != "" {
			return "已打开网页", exec.Command("xdg-open", args.URL).Start()
		}
		return "", fmt.Errorf("当前系统控制动作 %s 仅支持 Windows", args.Action)
	}

	switch args.Action {
	case "volume_up":
		_, err := runPS(ctx, `(New-Object -ComObject WScript.Shell).SendKeys([char]175)`)
		return "已调高系统音量", err
	case "volume_down":
		_, err := runPS(ctx, `(New-Object -ComObject WScript.Shell).SendKeys([char]174)`)
		return "已调低系统音量", err
	case "volume_mute":
		_, err := runPS(ctx, `(New-Object -ComObject WScript.Shell).SendKeys([char]173)`)
		return "已切换系统静音", err
	case "lock":
		return "已锁定电脑屏幕", exec.Command("rundll32.exe", "user32.dll,LockWorkStation").Start()
	case "sleep":
		return "正在进入睡眠模式", exec.Command("rundll32.exe", "powrprof.dll,SetSuspendState", "0,1,0").Start()
	case "shutdown":
		delay := args.DelaySeconds
		if delay <= 0 {
			delay = 60
		}
		if err := exec.Command("shutdown.exe", "/s", "/t", strconv.Itoa(delay)).Run(); err != nil {
			return "", err
		}
		return fmt.Sprintf("已安排 %d 秒后关机（可用 cancel_shutdown 取消）", delay), nil
	case "cancel_shutdown":
		if err := exec.Command("shutdown.exe", "/a").Run(); err != nil {
			return "", err
		}
		return "已取消计划关机", nil
	case "open_url":
		u := strings.TrimSpace(args.URL)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return "", fmt.Errorf("仅允许打开 http/https 链接")
		}
		return "已在默认浏览器打开: " + u, exec.Command("cmd.exe", "/c", "start", "", u).Start()
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
