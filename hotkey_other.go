//go:build !windows

package main

import "log"

// 非 Windows 平台降级：全局快捷键（Alt+Space/Alt+Shift+V）与前台窗口
// 探测暂未实现（macOS 需 Carbon RegisterEventHotKey / 辅助功能权限，
// 待真机验证后补齐）；快速问答仍可经托盘菜单唤起。日志明示降级。
func startGlobalHotkey(onTrigger func()) func() {
	log.Printf("当前平台全局快捷键未实现（降级）：请经托盘菜单唤起快速问答")
	return func() {}
}

func startGlobalHotkeys(onQuickBar func(), onClipboard func()) func() {
	log.Printf("当前平台全局快捷键未实现（降级）：请经托盘菜单唤起快速问答/剪贴板历史")
	return func() {}
}

func getForegroundWindowInfo() (string, string) {
	return "", ""
}
