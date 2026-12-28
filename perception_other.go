//go:build !windows && !darwin

package main

// foregroundWindowInfo 其他平台暂不支持前台窗口感知，明示降级。
func foregroundWindowInfo() (title, process string, supported bool, err error) {
	return "", "", false, nil
}
