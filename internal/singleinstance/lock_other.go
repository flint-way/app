//go:build !windows && !darwin && !linux && !freebsd && !netbsd && !openbsd

package singleinstance

import "os"

// 其他平台无文件锁原语时 fail-open：视为首实例（不阻断启动）。
func tryLock(f *os.File) (bool, error) { return true, nil }

func unlock(f *os.File) {}
