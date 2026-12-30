package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// desktopConfig 是桌面端在多个启动周期之间保留的轻量配置，
// 保存在用户配置目录（如 %AppData%\flintway\config.json）。
type desktopConfig struct {
	LastWorkspace string `json:"last_workspace,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	AlwaysOnTop   bool   `json:"always_on_top,omitempty"`
}

type configStore struct {
	mu   sync.Mutex
	path string
	data desktopConfig
	// blocked 为 true 表示 config.json 损坏且备份改名失败：
	// 拒绝保存覆盖原文件（与 internal/server jsonstore 同一策略；
	// main 包无法用未导出的 server helper，这里本地实现一份）。
	blocked bool
}

func newConfigStore() *configStore {
	c := &configStore{}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return c
	}
	c.path = filepath.Join(dir, "flintway", "config.json")
	// 旧版 0644/0755 存量文件启动即收紧（与 server securePrivateFile 同口径）。
	if info, err := os.Stat(c.path); err == nil && info.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(c.path, 0o600)
	}
	if info, err := os.Stat(filepath.Dir(c.path)); err == nil && info.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(filepath.Dir(c.path), 0o700)
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Error("读取桌面配置失败，已拦截保存以免覆盖原文件", "path", c.path, "err", err)
			c.blocked = true
		}
		return c
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		c.quarantine(errors.New("文件为空"))
		return c
	}
	if err := json.Unmarshal(raw, &c.data); err != nil {
		// 损坏绝不静默变空：原文件改名备份，内存用默认值，
		// 后续保存写新文件，覆盖不到被备份的原内容。
		c.data = desktopConfig{}
		c.quarantine(err)
	}
	return c
}

// quarantine 把损坏的 config.json 改名为 *.corrupt-<ts> 备份并 slog.Error。
// 改名失败则置 blocked，后续 Update 拒绝覆盖原文件。
func (c *configStore) quarantine(cause error) {
	ts := time.Now().Format("20060102-150405")
	for i := 0; ; i++ {
		backup := c.path + ".corrupt-" + ts
		if i > 0 {
			backup = fmt.Sprintf("%s-%d", backup, i)
		}
		if _, err := os.Stat(backup); err == nil {
			continue
		}
		if err := os.Rename(c.path, backup); err != nil {
			slog.Error("桌面配置损坏且备份改名失败，已拦截保存以免覆盖原文件",
				"path", c.path, "err", cause, "backup_err", err)
			c.blocked = true
			return
		}
		slog.Error("桌面配置损坏，已备份原文件并以默认配置继续",
			"path", c.path, "backup", backup, "err", cause)
		return
	}
}

func (c *configStore) Snapshot() desktopConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data
}

func (c *configStore) Update(fn func(*desktopConfig)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(&c.data)
	if c.path == "" || c.blocked {
		return
	}
	raw, err := json.MarshalIndent(c.data, "", "  ")
	if err != nil {
		slog.Error("序列化桌面配置失败", "path", c.path, "err", err)
		return
	}
	if err := writeFileAtomically(c.path, append(raw, '\n')); err != nil {
		slog.Error("保存桌面配置失败", "path", c.path, "err", err)
	}
}

// writeFileAtomically 同目录 tmp + fsync + rename 原子替换，
// 失败直接返回 error，绝不回退直写目标文件。
func writeFileAtomically(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
