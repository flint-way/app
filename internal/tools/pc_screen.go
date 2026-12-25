package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/flint-way/core/tool"
)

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
		Name:        "pc_screen_inspect",
		Description: "查看当前电脑前台窗口标题/进程，或截取当前主屏幕画面保存为 PNG 文件路径。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"active_window", "capture"},
					"description": "active_window 获取当前焦点窗口信息；capture 截取屏幕并输出图片路径",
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
		outPath := filepath.Join(os.TempDir(), fmt.Sprintf("flintway-screen-%d.png", time.Now().Unix()))
		ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$bmp = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
$bmp.Save('%s', [System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose()
$bmp.Dispose()
[PSCustomObject]@{
  path = '%s'
  width = $bounds.Width
  height = $bounds.Height
} | ConvertTo-Json -Compress
`, outPath, outPath)
		return runPS(ctx, ps)

	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
