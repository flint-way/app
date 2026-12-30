// Package singleinstance 实现桌面端单实例锁：重复启动时检测已有
// 实例、经回环 TCP 唤起其主窗口后退出，避免双实例抢同一批数据
// 文件（settings/sessions/schedules 等）互相覆盖。
//
// 机制：dir/instance.lock 文件锁（flock/LockFileEx，进程死亡自动
// 释放，无陈旧锁问题）判定首实例；首实例在锁文件写入回环监听
// 地址+随机 token，后续实例读之发送 token 唤起。token 防本机
// 其他进程误触发（锁文件 0600，仅同用户可读）。
package singleinstance

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const lockFileName = "instance.lock"

// ErrAlreadyRunning 表示已有实例在运行（且已尝试唤起）。
var ErrAlreadyRunning = errors.New("singleinstance: 已有实例在运行")

type lockInfo struct {
	PID   int    `json:"pid"`
	Addr  string `json:"addr"`
	Token string `json:"token"`
}

// Instance 是首实例句柄；Close 释放锁并停监听。
type Instance struct {
	file     *os.File
	listener net.Listener
	token    string

	mu      sync.Mutex
	onWake  func()
	pending bool // handler 设置前收到的唤起
	closed  bool
}

// Acquire 尝试成为首实例。
//   - 成功：返回 Instance（调用方 defer Close，OnWake 注册唤起回调）。
//   - 已有实例：唤起它并返回 ErrAlreadyRunning（调用方应直接退出）。
//   - 其他错误：锁机制本身故障，调用方宜 fail-open 继续启动并告警。
func Acquire(dir string) (*Instance, error) {
	if dir == "" {
		cfg, err := os.UserConfigDir()
		if err != nil || cfg == "" {
			return nil, fmt.Errorf("singleinstance: 无法定位配置目录: %w", err)
		}
		dir = filepath.Join(cfg, "flintway")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, lockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	locked, err := tryLock(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !locked {
		// 已有实例：读其唤起地址并通知（首实例可能刚拿到锁还没
		// 写完地址，短暂重试）。
		_ = f.Close()
		wakeExisting(path)
		return nil, ErrAlreadyRunning
	}

	inst := &Instance{file: f, token: newToken()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		// 监听失败不影响单实例判定本身：仍持锁，只是无法被唤起。
		ln = nil
	}
	inst.listener = ln
	info := lockInfo{PID: os.Getpid(), Token: inst.token}
	if ln != nil {
		info.Addr = ln.Addr().String()
	}
	if err := writeLockInfo(f, info); err != nil {
		inst.Close()
		return nil, err
	}
	if ln != nil {
		go inst.serve()
	}
	return inst, nil
}

func newToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func writeLockInfo(f *os.File, info lockInfo) error {
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.WriteAt(data, 0); err != nil {
		return err
	}
	return f.Sync()
}

// wakeExisting 读取已有实例信息并发送唤起 token（尽力而为）。
func wakeExisting(path string) {
	for attempt := 0; attempt < 10; attempt++ {
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			var info lockInfo
			if json.Unmarshal(data, &info) == nil && info.Addr != "" && info.Token != "" {
				conn, err := net.DialTimeout("tcp", info.Addr, 500*time.Millisecond)
				if err == nil {
					_, _ = fmt.Fprintf(conn, "%s\n", info.Token)
					_ = conn.Close()
					return
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (i *Instance) serve() {
	for {
		conn, err := i.listener.Accept()
		if err != nil {
			return
		}
		go i.handleConn(conn)
	}
}

func (i *Instance) handleConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return
	}
	// token 比对（去空白）。
	got := line
	for len(got) > 0 && (got[len(got)-1] == '\n' || got[len(got)-1] == '\r') {
		got = got[:len(got)-1]
	}
	if got != i.token {
		return
	}
	i.mu.Lock()
	fn := i.onWake
	if fn == nil {
		i.pending = true
	}
	i.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// OnWake 注册唤起回调（重复启动时调用，通常显示并聚焦主窗口）。
// 注册前已收到的唤起会立即补发一次。
func (i *Instance) OnWake(fn func()) {
	if i == nil {
		return
	}
	i.mu.Lock()
	i.onWake = fn
	pending := i.pending
	i.pending = false
	i.mu.Unlock()
	if pending && fn != nil {
		fn()
	}
}

// Close 释放单实例锁并停止唤起监听。幂等。
func (i *Instance) Close() {
	if i == nil {
		return
	}
	i.mu.Lock()
	if i.closed {
		i.mu.Unlock()
		return
	}
	i.closed = true
	i.mu.Unlock()
	if i.listener != nil {
		_ = i.listener.Close()
	}
	if i.file != nil {
		unlock(i.file)
		_ = i.file.Close()
	}
}
