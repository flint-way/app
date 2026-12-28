//go:build darwin

package main

import (
	"log"
	"os/exec"
	"strings"
)

// sendNativeNotification macOS 原生通知：经 osascript display notification
// 投递（无需签名/通知中心 entitlement 的降级实现；通知归属为
// Script Editor，标题/正文正常展示）。Windows 走 Toast
// （notify_windows.go），其他平台见 notify_other.go 的降级说明。
func sendNativeNotification(title, body string) error {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Flintway"
	}
	esc := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		s = strings.ReplaceAll(s, "\n", " ")
		return s
	}
	script := `display notification "` + esc(strings.TrimSpace(body)) +
		`" with title "` + esc(t) + `"`
	cmd := exec.Command("osascript", "-e", script)
	if err := cmd.Start(); err != nil {
		log.Printf("macOS 原生通知投递失败（降级为仅应用内提醒）: %v", err)
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
