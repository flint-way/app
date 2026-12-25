//go:build windows

package main

import (
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	modAlt                        = 0x0001
	modShift                      = 0x0004
	vkSpace                       = 0x20
	vkV                           = 0x56
	wmHotkey                      = 0x0312
	wmQuit                        = 0x0012
	hotkeyIDMain                  = 1
	hotkeyIDClipboard             = 2
	processQueryLimitedInformation = 0x1000
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	procRegisterHotKey           = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey         = user32.NewProc("UnregisterHotKey")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procPostThreadMsgW           = user32.NewProc("PostThreadMessageW")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentThread         = kernel32.NewProc("GetCurrentThreadId")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procQueryFullProcessImageW   = kernel32.NewProc("QueryFullProcessImageNameW")
)

type winMSG struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// startGlobalHotkey 注册全局快捷键 Alt+Space，并在按下时触发 onTrigger。
func startGlobalHotkey(onTrigger func()) func() {
	return startGlobalHotkeys(onTrigger, nil)
}

// startGlobalHotkeys 注册 Alt+Space（QuickBar）与 Alt+Shift+V（剪贴板历史）。
func startGlobalHotkeys(onQuickBar func(), onClipboard func()) func() {
	tidCh := make(chan uint32, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentThread.Call()
		tidCh <- uint32(tid)

		r1, _, _ := procRegisterHotKey.Call(0, hotkeyIDMain, modAlt, vkSpace)
		if r1 != 0 {
			defer procUnregisterHotKey.Call(0, hotkeyIDMain)
		}
		var r2 uintptr
		if onClipboard != nil {
			r2, _, _ = procRegisterHotKey.Call(0, hotkeyIDClipboard, modAlt|modShift, vkV)
			if r2 != 0 {
				defer procUnregisterHotKey.Call(0, hotkeyIDClipboard)
			}
		}
		if r1 == 0 && r2 == 0 {
			return
		}

		var msg winMSG
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			if msg.message == wmHotkey {
				switch msg.wParam {
				case hotkeyIDMain:
					if onQuickBar != nil {
						onQuickBar()
					}
				case hotkeyIDClipboard:
					if onClipboard != nil {
						onClipboard()
					}
				}
			}
		}
	}()

	tid := <-tidCh
	return func() {
		if tid != 0 {
			_, _, _ = procPostThreadMsgW.Call(uintptr(tid), wmQuit, 0, 0)
		}
	}
}

// getForegroundWindowInfo 获取当前前台活动窗口标题与进程名。
func getForegroundWindowInfo() (title string, processName string) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return "", ""
	}
	titleBuf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	if n > 0 {
		title = syscall.UTF16ToString(titleBuf[:n])
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != 0 {
		hProc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
		if hProc != 0 {
			defer procCloseHandle.Call(hProc)
			exeBuf := make([]uint16, 512)
			size := uint32(len(exeBuf))
			ok, _, _ := procQueryFullProcessImageW.Call(hProc, 0, uintptr(unsafe.Pointer(&exeBuf[0])), uintptr(unsafe.Pointer(&size)))
			if ok != 0 && size > 0 {
				processName = filepath.Base(syscall.UTF16ToString(exeBuf[:size]))
			}
		}
	}
	return title, processName
}
