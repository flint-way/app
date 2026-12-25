//go:build !windows

package main

func startGlobalHotkey(onTrigger func()) func() {
	return func() {}
}

func startGlobalHotkeys(onQuickBar func(), onClipboard func()) func() {
	return func() {}
}

func getForegroundWindowInfo() (string, string) {
	return "", ""
}
