//go:build !windows

package server

import (
	"fmt"
	"runtime"
	"time"
)

func collectSystemHealth() SystemHealthSnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return SystemHealthSnapshot{
		Status:    "ok",
		Summary:   fmt.Sprintf("运行正常 · 进程堆 %.1f MB", float64(ms.HeapAlloc)/(1024*1024)),
		CheckedAt: time.Now().Unix(),
	}
}
