//go:build windows

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

const (
	modAlt       = 0x0001
	vkSpace      = 0x20
	wmHotkey     = 0x0312
	wmQuit       = 0x0012
	hotkeyIDMain = 1
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procPostThreadMsgW   = user32.NewProc("PostThreadMessageW")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentThread = kernel32.NewProc("GetCurrentThreadId")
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
// 返回停止函数用于应用退出时注销热键。
func startGlobalHotkey(onTrigger func()) func() {
	tidCh := make(chan uint32, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentThread.Call()
		tidCh <- uint32(tid)

		r1, _, _ := procRegisterHotKey.Call(0, hotkeyIDMain, modAlt, vkSpace)
		if r1 == 0 {
			return
		}
		defer procUnregisterHotKey.Call(0, hotkeyIDMain)

		var msg winMSG
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			if msg.message == wmHotkey && msg.wParam == hotkeyIDMain && onTrigger != nil {
				onTrigger()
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
