//go:build !windows

package main

func startGlobalHotkey(onTrigger func()) func() {
	return func() {}
}
