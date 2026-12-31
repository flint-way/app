package tools

import (
	"github.com/flint-way/core/localtools"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultWorkspaceDir_NarrowAndGuardExemption(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg) // Linux UserConfigDir；其他平台跳过路径断言
	dir, err := DefaultWorkspaceDir()
	if err != nil {
		t.Fatalf("DefaultWorkspaceDir: %v", err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("default workspace not created: %s err=%v", dir, err)
	}
	if !strings.HasSuffix(filepath.ToSlash(dir), "flintway/workspace") {
		t.Fatalf("default workspace should be <config>/flintway/workspace, got %s", dir)
	}
	if IsHomeDir(dir) {
		t.Fatalf("default workspace must not be the home dir: %s", dir)
	}
	if !IsDefaultWorkspaceDir(dir) || !IsDefaultWorkspaceDir(filepath.Join(dir, "a.txt")) {
		t.Fatalf("IsDefaultWorkspaceDir should match dir and children: %s", dir)
	}
	// 默认工作区内可读可写（path_guard 对配置目录的拦截只豁免 workspace 子树）
	if _, err := localtools.ValidateSafeReadPath(filepath.Join(dir, "note.md")); err != nil {
		t.Fatalf("default workspace file should be readable: %v", err)
	}
	if _, err := localtools.ValidateSafeWritePath(filepath.Join(dir, "note.md")); err != nil {
		t.Fatalf("default workspace file should be writable: %v", err)
	}
	// 同级配置/凭据仍被拦
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		secret := filepath.Join(cfgDir, "flintway", "settings.json")
		if _, err := localtools.ValidateSafeReadPath(secret); err == nil {
			t.Fatalf("flintway config outside workspace must stay blocked: %s", secret)
		}
	}
}

func TestIsHomeDir_ExactOnly(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir")
	}
	if !IsHomeDir(home) {
		t.Fatalf("IsHomeDir(%s) = false", home)
	}
	if IsHomeDir(filepath.Join(home, "Documents")) {
		t.Fatal("home subdir must not count as home itself")
	}
	if IsHomeDir("") {
		t.Fatal("empty path must not count as home")
	}
}
