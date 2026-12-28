//go:build !windows && !darwin

package main

import "fmt"

func captureScreenPNG() (string, error) {
	return "", fmt.Errorf("当前平台暂不支持原生截屏")
}
