package server

// 本地 JSON 状态文件的安全读写（数据安全统一入口）：
//
//   - 读：loadJSONFile 解析失败绝不静默变空。原文件先改名
//     *.corrupt-<ts> 备份（内容原样保留，可手工修复后改名回来），
//     slog.Error 记录，并排一条铃铛 notice 告知用户；内存里用默认值
//     继续运行，后续保存写的是新文件，永远覆盖不到被备份的原内容。
//     备份改名也失败时把路径记入 corruptBlocked，之后所有保存拒绝
//     覆盖该路径（宁可报错，不可把空状态写到损坏但可恢复的原文件上）。
//   - 写：writeFileAtomically 一律同目录 tmp + fsync + rename，
//     失败直接返回 error，绝不回退直写目标文件（直写中途崩溃会把
//     好文件写成半截，正是损坏 JSON 的主要来源）。handler 拿到 error
//     回 500，前端 toast；内部调用方至少有 slog.Error 兜底记录。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// corruptNotice 是一条待投递的「配置文件损坏已备份」铃铛提醒。
// 加载常发生在持有各 store 锁时（如 bell 自身的 loadLocked），
// 直接 addNotice 会自死锁，所以只入队、异步 flush。
type corruptNotice struct {
	path   string
	backup string // 备份后的完整路径；空 = 备份改名失败，保存已被拦截
	err    error
}

// loadJSONFile 读取 path 并解析到 dst。返回 true 表示解析成功。
// 文件不存在返回 false 且不告警（首次启动常态）；其它读错误或解析
// 失败走 quarantineCorruptFile 备份 + 告警，同样返回 false，
// 调用方用默认值/空状态继续，但原内容已被保住、不会被空状态覆盖。
func (s *Server) loadJSONFile(path string, dst any) bool {
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		slog.Error("读取本地状态文件失败，已拦截后续保存以免覆盖原文件", "path", path, "err", err)
		s.blockCorruptPath(path)
		s.queueCorruptNotice(corruptNotice{path: path, err: err})
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		s.quarantineCorruptFile(path, errors.New("文件为空"))
		return false
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		s.quarantineCorruptFile(path, err)
		return false
	}
	return true
}

// quarantineCorruptFile 把损坏文件改名备份并告警。适用于 loadJSONFile
// 之外才发现的损坏（如 settings 泛型解析通过但类型不对、schedules
// 条目校验失败、projects 单条记录损坏）。
func (s *Server) quarantineCorruptFile(path string, cause error) {
	if path == "" {
		return
	}
	backup, err := backupCorruptFile(path)
	if err != nil {
		// 改名失败：原文件还在原地，必须拦住后续保存覆盖它。
		slog.Error("本地状态文件损坏且备份改名失败，已拦截后续保存以免覆盖原文件",
			"path", path, "err", cause, "backup_err", err)
		s.blockCorruptPath(path)
		s.queueCorruptNotice(corruptNotice{path: path, err: cause})
		return
	}
	slog.Error("本地状态文件损坏，已备份原文件并以默认状态继续",
		"path", path, "backup", backup, "err", cause)
	s.queueCorruptNotice(corruptNotice{path: path, backup: backup, err: cause})
}

// backupCorruptFile 把 path 改名为 path.corrupt-<时间戳>（同秒冲突加序号）。
func backupCorruptFile(path string) (string, error) {
	ts := time.Now().Format("20060102-150405")
	for i := 0; ; i++ {
		backup := path + ".corrupt-" + ts
		if i > 0 {
			backup = fmt.Sprintf("%s-%d", backup, i)
		}
		if _, err := os.Stat(backup); err == nil {
			continue // 已有同名备份，换下一个序号，绝不覆盖旧备份
		}
		if err := os.Rename(path, backup); err != nil {
			return "", err
		}
		return backup, nil
	}
}

func (s *Server) blockCorruptPath(path string) {
	s.corruptMu.Lock()
	defer s.corruptMu.Unlock()
	if s.corruptBlocked == nil {
		s.corruptBlocked = map[string]bool{}
	}
	s.corruptBlocked[filepath.Clean(path)] = true
}

func (s *Server) isCorruptBlocked(path string) bool {
	s.corruptMu.Lock()
	defer s.corruptMu.Unlock()
	return s.corruptBlocked[filepath.Clean(path)]
}

func (s *Server) queueCorruptNotice(n corruptNotice) {
	s.corruptMu.Lock()
	s.corruptQueue = append(s.corruptQueue, n)
	s.corruptMu.Unlock()
	go s.flushCorruptNotices()
}

// flushCorruptNotices 把排队的损坏提醒投进铃铛。corruptFlushMu 串行化
// 整个 flush，测试可同步调用它等投递完成。
func (s *Server) flushCorruptNotices() {
	s.corruptFlushMu.Lock()
	defer s.corruptFlushMu.Unlock()
	for {
		s.corruptMu.Lock()
		if len(s.corruptQueue) == 0 {
			s.corruptMu.Unlock()
			return
		}
		queue := s.corruptQueue
		s.corruptQueue = nil
		s.corruptMu.Unlock()
		for _, n := range queue {
			name := filepath.Base(n.path)
			var body string
			if n.backup != "" {
				body = fmt.Sprintf("%s 解析失败（%v），原文件已备份为 %s，未被覆盖；当前以默认状态继续。可修复备份文件后改名回来恢复。", name, n.err, filepath.Base(n.backup))
			} else {
				body = fmt.Sprintf("%s 解析失败（%v）且备份改名失败，已拦截后续保存以免覆盖原文件；请检查文件权限后重启。", name, n.err)
			}
			s.addNoticeOpts(noticeOptions{
				Kind:     "proactive",
				Title:    "本地数据文件损坏，已备份：" + name,
				Body:     body,
				DedupKey: "corrupt:" + n.path + ":" + n.backup,
			})
		}
	}
}

// writeJSONAtomically 把 v 序列化后原子落盘；失败返回 error 并 slog.Error。
// 本地状态一律 0600：其中含 MCP token/env、OAuth 凭据等敏感项，非
// Windows 上 protectSecret 是明文降级，文件权限是唯一屏障，不能用 0644。
func (s *Server) writeJSONAtomically(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		slog.Error("序列化本地状态失败", "path", path, "err", err)
		return err
	}
	return s.writeFileAtomically(path, append(raw, '\n'), 0o600)
}

// securePrivateFile 把已有密钥/状态文件收紧为 0600、其 flintway 配置
// 目录收紧为 0700（旧版本以 0644/0755 写出的文件启动加载时修正，
// 不必等下一次保存）。Windows 上 Chmod 仅映射只读位、无害；失败只记
// 日志不阻断加载。只动名为 flintway 的目录，避免误改用户工作区权限。
func securePrivateFile(path string) {
	if path == "" {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			slog.Error("收紧本地状态文件权限失败", "path", path, "err", err)
		}
	}
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "flintway" {
		if info, err := os.Stat(dir); err == nil && info.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(dir, 0o700); err != nil {
				slog.Error("收紧配置目录权限失败", "path", dir, "err", err)
			}
		}
	}
}

// writeFileAtomically 同目录临时文件 + fsync + rename 原子替换 path。
// 任一步失败都返回 error 并清理临时文件，绝不回退直写 path。
// path 被损坏拦截（备份失败）时直接拒绝写入。
func (s *Server) writeFileAtomically(path string, raw []byte, perm os.FileMode) error {
	if path == "" {
		return errors.New("保存路径为空")
	}
	if s.isCorruptBlocked(path) {
		err := fmt.Errorf("%s 损坏且未能备份，已拒绝覆盖原文件", filepath.Base(path))
		slog.Error("拒绝保存到损坏未备份的文件", "path", path)
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		slog.Error("创建本地状态目录失败", "path", path, "err", err)
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		slog.Error("创建临时文件失败", "path", path, "err", err)
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后该路径已不存在，Remove 无害
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		slog.Error("写入临时文件失败", "path", path, "err", err)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		slog.Error("设置临时文件权限失败", "path", path, "err", err)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		slog.Error("同步临时文件失败", "path", path, "err", err)
		return err
	}
	if err := tmp.Close(); err != nil {
		slog.Error("关闭临时文件失败", "path", path, "err", err)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		slog.Error("原子替换本地状态文件失败", "path", path, "err", err)
		return err
	}
	if perm&0o077 == 0 {
		securePrivateFile(path)
	}
	return nil
}
