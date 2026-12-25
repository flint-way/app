//go:build !windows

package main

import "fmt"

func isAutostartEnabled() bool {
	return false
}

func setAutostartEnabled(enabled bool) error {
	return fmt.Errorf("当前操作系统暂不支持自动注册开机启动")
}
