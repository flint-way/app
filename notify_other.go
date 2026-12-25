//go:build !windows

package main

func sendNativeNotification(title, body string) error {
	return nil
}
