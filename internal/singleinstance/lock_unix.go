//go:build darwin || linux || freebsd || netbsd || openbsd

package singleinstance

import (
	"errors"
	"os"
	"syscall"
)

// tryLock 非阻塞独占 flock；已被占用返回 (false, nil)。
func tryLock(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return false, err
}

func unlock(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
