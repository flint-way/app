package tools

import (
	"github.com/flint-way/core/localtools"

	"os"
	"path/filepath"
	"strings"
)

// DefaultWorkspaceDir 是零绑定（用户没选过任何文件夹）时的默认工作区：
// Flintway 自己配置目录下的 workspace 子目录，启动时自动创建。
//
// 以前默认工作区是整个用户主目录，等于没经用户选择就把 home 全部授权给
// 助理的文件工具，权限过大。现在收窄到这个专属目录；访问 home 其他位置
// 必须由用户显式选文件夹绑定项目（见 handlers_projects 的授权标记）。
func DefaultWorkspaceDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "flintway", "workspace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// defaultWorkspacePath 只算路径不建目录，供范围判定（meta/scope）使用。
func defaultWorkspacePath() string {
	base, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "flintway", "workspace")
}

// IsDefaultWorkspaceDir 判断 p 是否就是默认工作区（或其子目录）。
func IsDefaultWorkspaceDir(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	return localtools.PathMatchesPrefix(filepath.Clean(p), defaultWorkspacePath())
}

// IsHomeDir 判断 p 是否恰好是用户主目录本身（不含子目录）。
// 旧版本把 home 当默认工作区存进 projects.json 的记录靠它识别迁移。
func IsHomeDir(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(p), filepath.Clean(home))
}
