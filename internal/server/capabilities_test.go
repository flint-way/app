package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agent2 "github.com/flint-way/core/agent"

	"github.com/flint-way/app/internal/capability"
)

// 系统提示组装必须包含能力清单（轨迹回放条目在内），无论 agent
// 构造时提示词是什么。
func TestSystemPromptContainsCapabilityManifest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ag := agent2.NewAgent()
	_ = ag.SetSystemPrompt("BASE_PROMPT")
	srv := New(ag, "desktop")
	t.Cleanup(srv.Close)
	for _, want := range []string{capability.PromptMarker, "轨迹回放", "右栏「轨迹回放」", "铃铛任务中心"} {
		if !strings.Contains(ag.SystemPrompt, want) {
			t.Errorf("system prompt missing %q", want)
		}
		if !strings.Contains(srv.baseSystemPrompt, want) {
			t.Errorf("base system prompt missing %q", want)
		}
	}
	// 个人画像/项目指令同步后清单仍在（base 带清单）。
	srv.personalMu.Lock()
	srv.profile.Nickname = "阿哲"
	srv.syncPersonalPromptLocked()
	srv.personalMu.Unlock()
	if !strings.Contains(ag.SystemPrompt, "轨迹回放") || !strings.Contains(ag.SystemPrompt, "阿哲") {
		t.Fatalf("manifest lost after personal sync: %s", ag.SystemPrompt)
	}
}

// 用户改系统提示词不能把清单改没，且 base 同步更新不回滚。
func TestPromptSetKeepsManifest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ag := agent2.NewAgent()
	_ = ag.SetSystemPrompt("BASE_PROMPT")
	srv := New(ag, "desktop")
	t.Cleanup(srv.Close)

	req := httptest.NewRequest(http.MethodPost, "/api/prompt",
		strings.NewReader(`{"prompt":"只用一句话回答"}`))
	rec := httptest.NewRecorder()
	srv.handlePromptSet(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("prompt set status %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(ag.SystemPrompt, "只用一句话回答") ||
		!strings.Contains(ag.SystemPrompt, "轨迹回放") {
		t.Fatalf("manifest lost after user prompt edit: %s", ag.SystemPrompt)
	}
	srv.personalMu.Lock()
	srv.syncPersonalPromptLocked()
	srv.personalMu.Unlock()
	if !strings.Contains(ag.SystemPrompt, "只用一句话回答") {
		t.Fatalf("user prompt rolled back by personal sync: %s", ag.SystemPrompt)
	}
}

// 尾注带动态开关状态，稳定前缀不含动态状态。
func TestTailNoteCarriesCapabilityState(t *testing.T) {
	srv := newPerceptionTestServer(t)
	note := srv.buildTailNote("轨迹回放怎么用")
	for _, want := range []string{"功能开关当前状态", "高级模式=关", "设置→外观开启", "感知=全关"} {
		if !strings.Contains(note, want) {
			t.Errorf("tail note missing %q: %s", want, note)
		}
	}
	if strings.Contains(srv.agent.SystemPrompt, "高级模式=关") {
		t.Fatal("dynamic state leaked into stable prefix")
	}
}

// /api/capabilities 与系统提示同源：含轨迹回放条目（入口+用法）。
func TestCapabilitiesEndpoint(t *testing.T) {
	srv := newPerceptionTestServer(t)
	rec := httptest.NewRecorder()
	srv.handleCapabilities(rec, httptest.NewRequest(http.MethodGet, "/api/capabilities", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Capabilities []capability.Capability `json:"capabilities"`
		StateNote    string                  `json:"state_note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Capabilities) != len(capability.Manifest) {
		t.Fatalf("endpoint returned %d, manifest %d", len(body.Capabilities), len(capability.Manifest))
	}
	var replay *capability.Capability
	for i := range body.Capabilities {
		if body.Capabilities[i].ID == "replay" {
			replay = &body.Capabilities[i]
		}
	}
	if replay == nil || !strings.Contains(replay.Entry, "轨迹回放") || replay.Usage == "" {
		t.Fatalf("replay entry wrong: %+v", replay)
	}
	if body.StateNote == "" {
		t.Fatal("state_note empty")
	}
}
