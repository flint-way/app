//go:build windows

package main

// foregroundWindowInfo Windows 前台窗口感知：复用 hotkey_windows.go 的
// GetForegroundWindow 实现，无需额外权限。
func foregroundWindowInfo() (title, process string, supported bool, err error) {
	title, process = getForegroundWindowInfo()
	return title, process, true, nil
}
