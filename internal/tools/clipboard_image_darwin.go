//go:build darwin

package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// macOS 剪贴板图片：osascript 读写 PNGf 类剪贴板数据。
// 路径经 argv 传入，避免脚本拼接注入。
func readClipboardImagePNG(ctx context.Context) ([]byte, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("flintway-clip-read-%d.png", os.Getpid()))
	_ = os.Remove(tmp)
	defer func() { _ = os.Remove(tmp) }()
	script := `
on run argv
	set outPath to item 1 of argv
	try
		set pngData to the clipboard as «class PNGf»
	on error
		return "NO_IMAGE"
	end try
	set f to open for access (POSIX file outPath) with write permission
	set eof f to 0
	write pngData to f
	close access f
	return "OK"
end run`
	out, err := exec.CommandContext(ctx, "osascript", "-e", script, tmp).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("读取剪贴板图片失败：%v（%s）", err, strings.TrimSpace(string(out)))
	}
	if strings.TrimSpace(string(out)) == "NO_IMAGE" {
		return nil, ErrNoClipboardImage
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
on run argv
	set the clipboard to (read (POSIX file (item 1 of argv)) as «class PNGf»)
end run`
	out, err := exec.CommandContext(ctx, "osascript", "-e", script, tmp).CombinedOutput()
	if err != nil {
		return fmt.Errorf("写入剪贴板图片失败：%v（%s）", err, strings.TrimSpace(string(out)))
	}
	return nil
}
