//go:build darwin

package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// captureScreenPNG macOS 截屏：系统 screencapture 静默模式。
// 需要「屏幕录制」权限（系统设置 → 隐私与安全性 → 屏幕录制），
// 未授权时命令失败或产出空文件，如实报错明示降级。
func captureScreenPNG() (string, error) {
	tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("flintway_shot_%d.png", os.Getpid()))
	_ = os.Remove(tmpFile)
	defer func() { _ = os.Remove(tmpFile) }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "screencapture", "-x", tmpFile).CombinedOutput(); err != nil {
		return "", fmt.Errorf("截屏失败（可能未授予屏幕录制权限）: %w (%s)", err, string(out))
	}
	data, err := os.ReadFile(tmpFile)
	if err != nil || len(data) == 0 {
		return "", fmt.Errorf("截屏失败（可能未授予屏幕录制权限）：未生成图片")
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), nil
}
