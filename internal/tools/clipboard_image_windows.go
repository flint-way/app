//go:build windows

package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Windows 剪贴板图片：PowerShell + System.Windows.Forms.Clipboard。
// 文件路径经环境变量传入，避免脚本拼接注入；-STA 是 WinForms
// 剪贴板 API 的硬性要求。
func runClipboardPS(ctx context.Context, script, imgPath string) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-STA", "-WindowStyle", "Hidden",
		"-Command", script)
	cmd.Env = append(os.Environ(), "FLINTWAY_CLIP_IMG="+imgPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func readClipboardImagePNG(ctx context.Context) ([]byte, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("flintway-clip-read-%d.png", os.Getpid()))
	_ = os.Remove(tmp)
	defer func() { _ = os.Remove(tmp) }()
	script := `
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$img = [System.Windows.Forms.Clipboard]::GetImage()
if ($null -eq $img) { exit 3 }
$img.Save($env:FLINTWAY_CLIP_IMG, [System.Drawing.Imaging.ImageFormat]::Png)
$img.Dispose()
`
	out, err := runClipboardPS(ctx, script, tmp)
	if err != nil {
		if cmdErr, ok := err.(*exec.ExitError); ok && cmdErr.ExitCode() == 3 {
			return nil, ErrNoClipboardImage
		}
		return nil, fmt.Errorf("读取剪贴板图片失败：%v（%s）", err, out)
	}
	data, err := os.ReadFile(tmp)
	if err != nil || len(data) == 0 {
		return nil, ErrNoClipboardImage
	}
	return data, nil
}

func writeClipboardImagePNG(ctx context.Context, pngData []byte) error {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("flintway-clip-write-%d.png", os.Getpid()))
	if err := os.WriteFile(tmp, pngData, 0o600); err != nil {
		return fmt.Errorf("准备剪贴板图片失败：%w", err)
	}
	defer func() { _ = os.Remove(tmp) }()
	script := `
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$img = [System.Drawing.Image]::FromFile($env:FLINTWAY_CLIP_IMG)
[System.Windows.Forms.Clipboard]::SetImage($img)
$img.Dispose()
`
	out, err := runClipboardPS(ctx, script, tmp)
	if err != nil {
		return fmt.Errorf("写入剪贴板图片失败：%v（%s）", err, out)
	}
	return nil
}
