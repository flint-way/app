//go:build darwin

package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// foregroundWindowInfo macOS 前台窗口感知：经 osascript + System Events
// 读取 frontmost 应用名与 front window 标题。需要「辅助功能」权限
// （系统设置 → 隐私与安全性 → 辅助功能），未授权时 osascript 报错，
// 此处如实返回错误供面板明示降级，绝不伪造。
func foregroundWindowInfo() (title, process string, supported bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	script := `
tell application "System Events"
	set frontApp to first application process whose frontmost is true
	set appName to name of frontApp
	set winTitle to ""
	try
		set winTitle to name of front window of frontApp
	end try
	return appName & "\n" & winTitle
end tell`
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).Output()
	if err != nil {
		return "", "", true, fmt.Errorf("读取前台窗口失败（可能未授予辅助功能权限）: %w", err)
	}
	parts := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)
	process = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		title = strings.TrimSpace(parts[1])
	}
	return title, process, true, nil
}
