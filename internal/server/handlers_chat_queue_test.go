package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	agent2 "github.com/flint-way/core/agent"
)

// 非主人模式普通发送（mode="" 或 followup）必须真排队：
// 入队为 FollowUp、steered=false，不触发 Steer 的软打断。
// 主人模式 preempt 仍走抢占入队。
func TestChatQueueModesDoNotSteerByDefault(t *testing.T) {
	ag := agent2.NewAgent()
	ag.Model = "gpt-4o"
	_ = ag.EnableMemorySupport(t.TempDir())
	h := New(ag, "web").Handler()

	post := func(path, body string) map[string]interface{} {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s code=%d body=%s", path, rec.Code, rec.Body.String())
		}
		var out map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("POST %s invalid json: %v", path, err)
		}
		return out
	}

	// mode="" → followup 真排队，不打断
	out := post("/api/chat/queue", `{"message":"排队的问题"}`)
	if out["mode"] != string(agent2.InputModeFollowUp) {
		t.Fatalf("empty mode: got mode=%v want followup", out["mode"])
	}
	if steered, _ := out["steered"].(bool); steered {
		t.Fatalf("empty mode must not steer/interrupt")
	}
	if ag.QueuedCount() != 1 {
		t.Fatalf("followup should be queued, count=%d", ag.QueuedCount())
	}

	// 显式 followup 同样真排队
	out = post("/api/chat/queue", `{"message":"第二条","mode":"followup"}`)
	if out["mode"] != string(agent2.InputModeFollowUp) {
		t.Fatalf("followup mode: got %v", out["mode"])
	}
	if steered, _ := out["steered"].(bool); steered {
		t.Fatalf("followup must not steer/interrupt")
	}

	// 主人模式 preempt 仍抢占入队（未运行时 preempted=false，仅入队）
	out = post("/api/chat/preempt", `{"message":"立刻改向"}`)
	if out["mode"] != string(agent2.InputModePreempt) {
		t.Fatalf("preempt mode: got %v want preempt", out["mode"])
	}
}
