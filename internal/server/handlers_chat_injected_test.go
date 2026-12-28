package server

import (
	"testing"

	agent2 "github.com/flint-way/core/agent"
)

// 回归：主人模式打断后新提问重复两次。core 对同一新消息先后发
// EventInputInjected 与 EventPreempt，前端靠 injected 载荷里的
// mode=preempt 忽略前者；载荷丢 mode 就会复现重复。
func TestInjectedEventPayloadCarriesMode(t *testing.T) {
	p := injectedEventPayload(agent2.QueuedInput{
		ID:      "q1",
		Mode:    agent2.InputModePreempt,
		Message: "换个方向",
	})
	if p["mode"] != "preempt" {
		t.Fatalf("mode = %v, want preempt", p["mode"])
	}
	if p["message"] != "换个方向" || p["id"] != "q1" {
		t.Fatalf("payload = %v", p)
	}

	p = injectedEventPayload(agent2.QueuedInput{Mode: agent2.InputModeSteer, Message: "补充一句"})
	if p["mode"] != "steer" {
		t.Fatalf("mode = %v, want steer", p["mode"])
	}
}
