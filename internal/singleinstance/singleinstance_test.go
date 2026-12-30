package singleinstance

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// 第二次 Acquire 应判定已有实例、唤起首实例并返回 ErrAlreadyRunning；
// Close 后可重新成为首实例。
func TestSingleInstanceWakeAndRelease(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(dir)
	if err != nil {
		t.Fatalf("首实例 Acquire 失败: %v", err)
	}
	var wakes atomic.Int64
	first.OnWake(func() { wakes.Add(1) })

	second, err := Acquire(dir)
	if !errors.Is(err, ErrAlreadyRunning) || second != nil {
		t.Fatalf("第二实例应返回 ErrAlreadyRunning，got inst=%v err=%v", second, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for wakes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if wakes.Load() != 1 {
		t.Fatalf("首实例应被唤起一次，got %d", wakes.Load())
	}

	first.Close()
	third, err := Acquire(dir)
	if err != nil {
		t.Fatalf("释放后应可重新 Acquire: %v", err)
	}
	third.Close()
	third.Close() // 幂等
}

// handler 注册前的唤起不丢失，注册时补发。
func TestSingleInstancePendingWake(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := Acquire(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("期望 ErrAlreadyRunning，got %v", err)
	}
	// 等唤起到达（pending 置位）。
	deadline := time.Now().Add(2 * time.Second)
	for {
		first.mu.Lock()
		p := first.pending
		first.mu.Unlock()
		if p || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var wakes atomic.Int64
	first.OnWake(func() { wakes.Add(1) })
	if wakes.Load() != 1 {
		t.Fatalf("pending 唤起应补发，got %d", wakes.Load())
	}
}
