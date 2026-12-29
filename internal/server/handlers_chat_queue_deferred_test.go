package server

import (
	"encoding/json"
	"strings"
	"testing"

	agent2 "github.com/flint-way/core/agent"
)

// queue_deferred 载荷必须逐条带 id+mode+message 与总数，前端据此
// 保留排队提示对账；丢项就等于排队消息在 UI 静默消失。
func TestQueueDeferredPayloadCarriesAllItems(t *testing.T) {
	p := queueDeferredPayload(agent2.QueueDeferredEventData{
		RunID:  "run_1",
		Reason: "model_error",
		Error:  "boom",
		Items: []agent2.QueuedInput{
			{ID: "q1", Mode: agent2.InputModeFollowUp, Message: "排队一"},
			{ID: "q2", Mode: agent2.InputModeSteer, Message: "排队二"},
		},
	})
	if p["reason"] != "model_error" || p["queued"] != 2 {
		t.Fatalf("payload = %v", p)
	}
	items, ok := p["items"].([]map[string]interface{})
	if !ok || len(items) != 2 {
		t.Fatalf("items = %v", p["items"])
	}
	if items[0]["id"] != "q1" || items[0]["mode"] != "followup" || items[0]["message"] != "排队一" {
		t.Fatalf("items[0] = %v", items[0])
	}
	if items[1]["id"] != "q2" || items[1]["mode"] != "steer" {
		t.Fatalf("items[1] = %v", items[1])
	}
}

// 抢占事件直传 ev.Data：混排 drain 的全部项必须随 items 到达前端
// （id+mode+message），只剩 new_message 会让其余项在 UI 丢失。
func TestPreemptEventDataJSONCarriesAllItems(t *testing.T) {
	b, err := json.Marshal(agent2.PreemptEventData{
		NewMessage: "改向一",
		Items: []agent2.PreemptItem{
			{ID: "q1", Mode: agent2.InputModeSteer, Message: "补充"},
			{ID: "q2", Mode: agent2.InputModePreempt, Message: "改向一"},
			{ID: "q3", Mode: agent2.InputModePreempt, Message: "改向二"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"items"`, `"id":"q1"`, `"mode":"steer"`, `"id":"q3"`, "改向二"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("preempt JSON missing %s: %s", want, b)
		}
	}
}
