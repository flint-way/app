//go:build windows

package server

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

var (
	kernel32Health          = syscall.NewLazyDLL("kernel32.dll")
	procGlobalMemoryStatus  = kernel32Health.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW = kernel32Health.NewProc("GetDiskFreeSpaceExW")
)

func collectSystemHealth() SystemHealthSnapshot {
	snap := SystemHealthSnapshot{
		Status:    "ok",
		CheckedAt: time.Now().Unix(),
	}

	var mem memoryStatusEx
	mem.dwLength = uint32(unsafe.Sizeof(mem))
	if r1, _, _ := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&mem))); r1 != 0 && mem.ullTotalPhys > 0 {
		snap.MemUsedPct = float64(mem.dwMemoryLoad)
	}

	drive := "C:\\"
	if home, err := os.UserHomeDir(); err == nil && len(home) >= 2 {
		if vol := filepath.VolumeName(home); vol != "" {
			drive = vol + "\\"
		}
	}
	if p, err := syscall.UTF16PtrFromString(drive); err == nil {
		var freeAvail, totalBytes, totalFree uint64
		r1, _, _ := procGetDiskFreeSpaceExW.Call(
			uintptr(unsafe.Pointer(p)),
			uintptr(unsafe.Pointer(&freeAvail)),
			uintptr(unsafe.Pointer(&totalBytes)),
			uintptr(unsafe.Pointer(&totalFree)),
		)
		if r1 != 0 && totalBytes > 0 {
			snap.DiskFreePct = float64(freeAvail) * 100.0 / float64(totalBytes)
			snap.DiskFreeGB = float64(freeAvail) / (1024 * 1024 * 1024)
		}
	}

	if snap.DiskFreePct > 0 && snap.DiskFreePct < 10 {
		snap.Status = "warn"
		snap.Summary = fmt.Sprintf("系统盘剩余空间偏低（仅剩 %.1f GB / %.1f%%）", snap.DiskFreeGB, snap.DiskFreePct)
	} else if snap.MemUsedPct > 90 {
		snap.Status = "warn"
		snap.Summary = fmt.Sprintf("物理内存占用较高（%.0f%%）", snap.MemUsedPct)
	} else {
		snap.Summary = fmt.Sprintf("内存 %.0f%% · 磁盘剩余 %.1f GB", snap.MemUsedPct, snap.DiskFreeGB)
	}
	return snap
}
