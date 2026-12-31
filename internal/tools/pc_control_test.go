package tools

import (
	"context"
	"os"
	"testing"
)

// TestCloseAppProtectedProcesses 原位于 path_guard_test.go，随
// path_guard 迁入 core/localtools 时拆回：closeApp 是 app 专属
// PC 控制实现，其拦截断言留在 app 侧。
func TestCloseAppProtectedProcesses(t *testing.T) {
	if _, err := closeApp(context.Background(), "explorer", 0); err == nil {
		t.Fatal("expected closeApp(explorer) to be blocked")
	}
	if _, err := closeApp(context.Background(), "", os.Getpid()); err == nil {
		t.Fatal("expected closeApp(self pid) to be blocked")
	}
	if _, err := closeApp(context.Background(), "a", 0); err == nil {
		t.Fatal("expected 1-char process name to be rejected")
	}
}
