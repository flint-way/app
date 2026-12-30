package server

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flint-way/core/proactive"
)

// SSE 慢客户端不阻塞生产者：writer 卡死时 send 仍立即返回，
// 丢弃超限触发 onSlow（断开慢连接）。
func TestSSESinkSlowClientDoesNotBlockProducer(t *testing.T) {
	release := make(chan struct{})
	var slowFired atomic.Int64
	sink := newSSESink(func(frame []byte) error {
		<-release // 模拟慢客户端 socket 写卡死
		return nil
	}, func() { slowFired.Add(1) })

	start := time.Now()
	for i := 0; i < sseQueueSize+int(sseDropLimit)+50; i++ {
		sink.send([]byte("event: chunk\ndata: {}\n\n"))
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("生产者被慢 SSE 客户端阻塞 %v", elapsed)
	}
	if sink.dropped.Load() == 0 {
		t.Fatal("队列满应丢弃计数")
	}
	if slowFired.Load() != 1 {
		t.Fatalf("丢弃超限应触发一次 onSlow，got %d", slowFired.Load())
	}
	close(release)
	sink.finish(2 * time.Second)
}

// SSE 正常路径：帧有序送达，finish 排空尾帧。
func TestSSESinkDeliversInOrderAndDrains(t *testing.T) {
	var mu sync.Mutex
	var got []string
	sink := newSSESink(func(frame []byte) error {
		mu.Lock()
		got = append(got, string(frame))
		mu.Unlock()
		return nil
	}, nil)
	for i := 0; i < 10; i++ {
		sink.send([]byte{byte('0' + i)})
	}
	sink.finish(2 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 10 {
		t.Fatalf("应送达 10 帧，got %d", len(got))
	}
	for i := 0; i < 10; i++ {
		if got[i] != string([]byte{byte('0' + i)}) {
			t.Fatalf("帧序错误 at %d: %q", i, got[i])
		}
	}
}

// OAuth flow 认领：并发收尾只有一方成功；旧 flow 的 TTL 取消
// 不得误杀新 flow；被取代的旧 flow 认领失败。
func TestOAuthFlowClaimConcurrency(t *testing.T) {
	srv := &Server{}
	e := srv.eco()
	oldFlow := &mcpOAuthFlow{serverID: "svc", done: make(chan struct{})}
	newFlow := &mcpOAuthFlow{serverID: "svc", done: make(chan struct{})}
	e.mu.Lock()
	e.flows["svc"] = oldFlow
	e.mu.Unlock()

	// 新 flow 取代旧 flow（模拟 startOAuthFlow 原子替换）。
	e.mu.Lock()
	e.flows["svc"] = newFlow
	e.mu.Unlock()
	oldFlow.shutdown()

	// 旧 flow 的 TTL 到期不得误杀 newFlow。
	e.cancelFlowIfSame("svc", oldFlow)
	e.mu.Lock()
	cur := e.flows["svc"]
	e.mu.Unlock()
	if cur != newFlow {
		t.Fatal("旧 flow TTL 误杀了新 flow")
	}
	// 旧 flow 回调认领失败。
	if e.claimFlow("svc", oldFlow) {
		t.Fatal("已被取代的旧 flow 不应认领成功")
	}
	// 并发认领 newFlow：恰一方成功。
	var wins atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e.claimFlow("svc", newFlow) {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("并发认领应恰一方成功，got %d", wins.Load())
	}
	newFlow.shutdown()
}

// proactive 投递历史持久化：重启（新 store 实例）后同一
// DedupKey/内容被门控抑制，不重复投递。
func TestProactiveStoreRestartDedup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proactive_deliveries.json")
	now := time.Now()
	st := newProactiveFileStore(path)
	d := proactive.Delivery{
		ID: "d1", Title: "晨报", Body: "今日晨报内容", Source: "morning-briefing",
		Kind: "cron", DedupKey: "morning-briefing@2026-12-29",
		Hash: proactive.ContentHash("今日晨报内容"), CreatedAt: now,
	}
	if err := st.Append(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	// 模拟重启。
	st2 := newProactiveFileStore(path)
	history, err := st2.Recent(context.Background(), 200)
	if err != nil || len(history) != 1 || history[0].DedupKey != d.DedupKey || history[0].Body != d.Body {
		t.Fatalf("重启后历史丢失: %+v err=%v", history, err)
	}
	// 同 DedupKey 正文微变 → 抑制（避开免打扰时段影响：用历史时刻后 1h，
	// 若落在 23-7 仍是抑制，断言只看 Allow=false 即可；放行用例改用
	// 中午时刻构造）。
	dec := proactiveGateDecision(proactive.Candidate{
		Wakeup:  proactive.Wakeup{TriggerID: "morning-briefing", DedupKey: d.DedupKey, Kind: "cron"},
		Output:  "今日晨报内容（微变）",
		Now:     now.Add(time.Hour),
		History: history,
	})
	if dec.Allow {
		t.Fatalf("重启后同 DedupKey 应抑制，got %+v", dec)
	}
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	dec = proactiveGateDecision(proactive.Candidate{
		Wakeup:  proactive.Wakeup{TriggerID: "morning-briefing", DedupKey: "morning-briefing@next", Kind: "cron"},
		Output:  "全新内容",
		Now:     noon.Add(48 * time.Hour),
		History: history,
	})
	if !dec.Allow {
		t.Fatalf("新 key 新内容应放行，got %+v", dec)
	}
}
