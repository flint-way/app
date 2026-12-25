//go:build !windows

package server

import "strings"

func isSensitiveEnvKey(key string) bool {
	up := strings.ToUpper(strings.TrimSpace(key))
	for _, kw := range []string{"PASS", "TOKEN", "SECRET", "KEY", "AUTH"} {
		if strings.Contains(up, kw) {
			return true
		}
	}
	return false
}

func protectSecret(plain string) string {
	return plain
}

func unprotectSecret(val string) string {
	return val
}
