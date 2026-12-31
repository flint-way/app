package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/flint-way/core/tool"
)

// ScreenCapturePath 生成截屏文件路径（临时目录 flintway-screen-*.png，
// 带毫秒防同秒覆盖）。前端「截屏直接问」与 server 附件端点靠这个
// 命名约定识别可入对话的截屏文件。
func ScreenCapturePath() string {
	return filepath.Join(os.TempDir(),
		fmt.Sprintf("flintway-screen-%s.png", time.Now().Format("20060102-150405.000")))
}

// psQuote 把路径转成 PowerShell 单引号字面量（内部单引号双写转义）。
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// screenAttachmentJSON 截屏结果里附带的附件描述：前端工具结果卡据此
// 渲染「截屏直接问」按钮，一键把图片加入对话附件。
func screenAttachmentJSON(path string) string {
	return fmt.Sprintf(
		`attachment = @{ path = %s; name = %s; mime = 'image/png'; type = 'image' }`,
		psQuote(path), psQuote(filepath.Base(path)))
}

// PCScreenInspectTool 查看当前前台活动窗口信息或截取主屏幕保存为图片。
type PCScreenInspectTool struct{}

func (t *PCScreenInspectTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *PCScreenInspectTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "pc_screen_inspect",
		Description: "查看当前电脑前台窗口标题/进程、读取前台窗口 UIA 控件树，或截取主屏幕画面（含上下文）。" +
			"截屏结果带 attachment 字段，用户可在工具结果卡点「截屏直接问」一键把截屏加入对话附件再提问；" +
			"你自己看不到图片内容时不要编造画面，提示用户点该按钮或用视觉模型。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"active_window", "capture", "capture_context", "ui_tree"},
					"description": "active_window 获取当前焦点窗口；capture 截屏；capture_context 截屏并附带前台窗口上下文；ui_tree 读取当前前台窗口语义控件树",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *PCScreenInspectTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("当前屏幕感知仅支持 Windows")
	}

	switch args.Action {
	case "active_window":
		ps := `
Add-Type @"
using System;
using System.Text;
using System.Runtime.InteropServices;
public class ActiveWin {
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")] public static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int count);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint pid);
}
"@
Add-Type -AssemblyName System.Windows.Forms
$hwnd = [ActiveWin]::GetForegroundWindow()
$sb = New-Object System.Text.StringBuilder 512
[ActiveWin]::GetWindowText($hwnd, $sb, $sb.Capacity) | Out-Null
[uint32]$pid = 0
[ActiveWin]::GetWindowThreadProcessId($hwnd, [ref]$pid) | Out-Null
$proc = Get-Process -Id $pid -ErrorAction SilentlyContinue
$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
[PSCustomObject]@{
  title = $sb.ToString()
  process = if ($proc) { $proc.Name } else { "" }
  pid = $pid
  screen_width = $bounds.Width
  screen_height = $bounds.Height
} | ConvertTo-Json -Compress
`
		return runPS(ctx, ps)

	case "capture":
		outPath := ScreenCapturePath()
		ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$bmp = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
$bmp.Save(%s, [System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose()
$bmp.Dispose()
[PSCustomObject]@{
  path = %s
  mime = 'image/png'
  width = $bounds.Width
  height = $bounds.Height
  %s
  ask_hint = '点工具结果卡上的「截屏直接问」，可把这张截屏一键加入对话附件'
} | ConvertTo-Json -Depth 3 -Compress
`, psQuote(outPath), psQuote(outPath), screenAttachmentJSON(outPath))
		return runPS(ctx, ps)

	case "capture_context":
		outPath := ScreenCapturePath()
		ps := fmt.Sprintf(`
Add-Type @"
using System;
using System.Text;
using System.Runtime.InteropServices;
public class ActiveWinCtx {
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")] public static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int count);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint pid);
}
"@
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$hwnd = [ActiveWinCtx]::GetForegroundWindow()
$sb = New-Object System.Text.StringBuilder 512
[ActiveWinCtx]::GetWindowText($hwnd, $sb, $sb.Capacity) | Out-Null
[uint32]$pid = 0
[ActiveWinCtx]::GetWindowThreadProcessId($hwnd, [ref]$pid) | Out-Null
$proc = Get-Process -Id $pid -ErrorAction SilentlyContinue
$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$bmp = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
$bmp.Save(%s, [System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose()
$bmp.Dispose()
[PSCustomObject]@{
  path = %s
  mime = 'image/png'
  width = $bounds.Width
  height = $bounds.Height
  title = $sb.ToString()
  process = if ($proc) { $proc.Name } else { "" }
  pid = $pid
  %s
  ask_hint = '点工具结果卡上的「截屏直接问」，可把这张截屏一键加入对话附件'
} | ConvertTo-Json -Depth 3 -Compress
`, psQuote(outPath), psQuote(outPath), screenAttachmentJSON(outPath))
		return runPS(ctx, ps)

	case "ui_tree":
		ps := `
Add-Type @"
using System;
using System.Runtime.InteropServices;
public class WinUIA {
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
}
"@
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$hwnd = [WinUIA]::GetForegroundWindow()
if ($hwnd -eq [IntPtr]::Zero) { '{"nodes":[]}'; exit }
$root = [System.Windows.Automation.AutomationElement]::FromHandle($hwnd)
$nodes = New-Object System.Collections.Generic.List[object]
function Walk-Element($el, $depth) {
  if ($null -eq $el -or $depth -gt 4 -or $nodes.Count -ge 80) { return }
  $cur = $el.Current
  $val = ""
  $vp = $null
  if ($el.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
    $val = $vp.Current.Value
    if ($val.Length -gt 120) { $val = $val.Substring(0, 120) }
  }
  $ct = $cur.ControlType.ProgrammaticName -replace '^ControlType\.', ''
  if ($cur.Name -ne "" -or $val -ne "") {
    $nodes.Add([PSCustomObject]@{
      depth = $depth
      type = $ct
      name = $cur.Name
      value = $val
    })
  }
  $walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
  $child = $walker.GetFirstChild($el)
  while ($null -ne $child -and $nodes.Count -lt 80) {
    Walk-Element $child ($depth + 1)
    $child = $walker.GetNextSibling($child)
  }
}
Walk-Element $root 0
[PSCustomObject]@{
  window_title = $root.Current.Name
  count = $nodes.Count
  nodes = $nodes
} | ConvertTo-Json -Depth 4 -Compress
`
		return runPS(ctx, ps)

	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
