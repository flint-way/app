package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// seqCompleter 按序返回预置输出/错误，并记录调用次数与 prompt。
type seqCompleter struct {
	mu      sync.Mutex
	outs    []string
	errs    []error
	calls   int
	systems []string
	users   []string
}

func (c *seqCompleter) Configured() bool { return true }
func (c *seqCompleter) Complete(_ context.Context, system, user string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.systems = append(c.systems, system)
	c.users = append(c.users, user)
	i := c.calls
	c.calls++
	if i < len(c.errs) && c.errs[i] != nil {
		return "", c.errs[i]
	}
	if i < len(c.outs) {
		return c.outs[i], nil
	}
	return "", errors.New("seqCompleter: 无更多预置输出")
}

const assessInterviewJSON = `{"decision":"interview","reason":"记账对象与数据存放未定，做错要返工","points":[
{"id":"who","question":"这个记账工具是记你个人的账，还是和家人/室友分账？","why":"决定要不要做分账与成员","importance":20,"options":[{"id":"personal","label":"我个人记账","description":"只记自己的收支"},{"id":"shared","label":"多人分账","description":"要算谁欠谁多少"}],"default":"personal"},
{"id":"storage","question":"账目数据放本地文件，还是要多设备同步？","why":"决定记账数据的存储方式","importance":10,"options":[{"id":"local","label":"本地就行","description":"数据不出这台电脑"},{"id":"sync","label":"要同步","description":"手机电脑都能看"}],"default":"local"}]}`

const planJSON = `{"goal":"记账工具","in_scope":["记一笔收支"],"steps":[{"title":"做记账表单","detail":"金额/分类/日期","acceptance":"能记一笔并看到列表"}],"acceptance":["记账后列表可见"]}`

// TestAssessVagueInterviewsWithTaskSpecificQuestions 模糊任务 -> interview，
// 首问贴任务（带记账关键词），答完出模型计划，确认后给执行指令。
func TestAssessVagueInterviewsWithTaskSpecificQuestions(t *testing.T) {
	srv := newInteractionTestServer(t)
	comp := &seqCompleter{outs: []string{assessInterviewJSON, planJSON}}
	srv.completerOverride = comp
	h := srv.Handler()

	code, resp := postJSON(t, h, "/api/interview/assess", map[string]any{
		"goal": "帮我做个记账的东西", "session_id": "sess-1",
	})
	if code != http.StatusOK || resp["decision"] != "interview" {
		t.Fatalf("assess code=%d resp=%v", code, resp)
	}
	if resp["reason"] == "" || resp["stage"] != "questioning" {
		t.Fatalf("应带 reason + questioning: %v", resp)
	}
	q, _ := resp["question"].(map[string]any)
	if q == nil || !strings.Contains(q["question"].(string), "记账") {
		t.Fatalf("首问应贴任务含「记账」: %v", q)
	}
	if q["remaining"] != float64(2) {
		t.Fatalf("remaining=%v want 2", q["remaining"])
	}
	// 评估 prompt 必须带判断标准与任务原文，且只调用一次。
	if comp.calls != 1 || !strings.Contains(comp.systems[0], "高风险") ||
		!strings.Contains(comp.users[0], "帮我做个记账的东西") {
		t.Fatalf("评估应一次调用且 prompt 带标准/任务: calls=%d", comp.calls)
	}
	ivID := resp["interview_id"].(string)

	if code, resp = postJSON(t, h, "/api/interview/answer", map[string]any{
		"interview_id": ivID, "decision_id": "who", "value": "personal",
	}); code != http.StatusOK || resp["stage"] != "questioning" {
		t.Fatalf("answer1 code=%d resp=%v", code, resp)
	}
	code, resp = postJSON(t, h, "/api/interview/answer", map[string]any{
		"interview_id": ivID, "decision_id": "storage", "value": "local",
	})
	if code != http.StatusOK || resp["stage"] != "confirming" || resp["plan"] == nil {
		t.Fatalf("答完应出计划 confirming: code=%d resp=%v", code, resp)
	}
	code, resp = postJSON(t, h, "/api/interview/confirm", map[string]any{
		"interview_id": ivID, "approved": true,
	})
	if code != http.StatusOK || resp["stage"] != "ready" ||
		!strings.Contains(resp["execution_prompt"].(string), "记账") {
		t.Fatalf("confirm code=%d resp=%v", code, resp)
	}
}

// TestAssessExplicitDirect 明确小事 -> direct，不建访谈。
func TestAssessExplicitDirect(t *testing.T) {
	srv := newInteractionTestServer(t)
	srv.completerOverride = &seqCompleter{outs: []string{
		`{"decision":"direct","reason":"翻译指令明确","points":[]}`,
	}}
	code, resp := postJSON(t, srv.Handler(), "/api/interview/assess", map[string]any{
		"goal": "把这句话翻译成英文：今天天气不错",
	})
	if code != http.StatusOK || resp["decision"] != "direct" || resp["interview_id"] != nil {
		t.Fatalf("assess code=%d resp=%v", code, resp)
	}
	if resp["degraded"] == true {
		t.Fatalf("正常 direct 不应标 degraded: %v", resp)
	}
}

// TestAssessNoModelDegradesDirect 无模型/评估失败 -> direct + degraded，
// 绝不回退模板题库。
func TestAssessNoModelDegradesDirect(t *testing.T) {
	srv := newInteractionTestServer(t) // 无 completerOverride、无模型配置
	code, resp := postJSON(t, srv.Handler(), "/api/interview/assess", map[string]any{
		"goal": "帮我做个记账的东西",
	})
	if code != http.StatusOK || resp["decision"] != "direct" || resp["degraded"] != true {
		t.Fatalf("无模型应 direct degraded: code=%d resp=%v", code, resp)
	}
	if !strings.Contains(resp["degraded_reason"].(string), "未配置模型") || resp["question"] != nil {
		t.Fatalf("degraded_reason 应说明未配置模型且无模板问题: %v", resp)
	}

	srv2 := newInteractionTestServer(t)
	srv2.completerOverride = &seqCompleter{errs: []error{errors.New("429 too many requests")}}
	code, resp = postJSON(t, srv2.Handler(), "/api/interview/assess", map[string]any{
		"goal": "帮我做个记账的东西",
	})
	if code != http.StatusOK || resp["decision"] != "direct" || resp["degraded"] != true ||
		!strings.Contains(resp["degraded_reason"].(string), "429") {
		t.Fatalf("评估失败应 direct degraded 带原因: code=%d resp=%v", code, resp)
	}
}

// TestAssessSettingsOffSkipsModel 设置关自动反问 -> 不评估、不调模型。
func TestAssessSettingsOffSkipsModel(t *testing.T) {
	srv := newInteractionTestServer(t)
	comp := &seqCompleter{outs: []string{assessInterviewJSON}}
	srv.completerOverride = comp
	h := srv.Handler()
	if code, _ := postJSON(t, h, "/api/settings", map[string]any{
		"agent": map[string]any{"auto_interview": false},
	}); code != http.StatusOK {
		t.Fatalf("patch settings code=%d", code)
	}
	code, resp := postJSON(t, h, "/api/interview/assess", map[string]any{
		"goal": "帮我做个记账的东西",
	})
	if code != http.StatusOK || resp["decision"] != "direct" || comp.calls != 0 {
		t.Fatalf("设置关应 direct 且零模型调用: code=%d resp=%v calls=%d", code, resp, comp.calls)
	}
}

// TestAutoInterviewLegacyKeyMigration 旧键 interview_default 迁移，
// 新键优先，都缺席保留默认开。
func TestAutoInterviewLegacyKeyMigration(t *testing.T) {
	var a AgentSettings
	if err := json.Unmarshal([]byte(`{"interview_default":false}`), &a); err != nil || a.AutoInterview {
		t.Fatalf("旧键 false 应迁移为关: %+v err=%v", a, err)
	}
	a = AgentSettings{AutoInterview: true}
	if err := json.Unmarshal([]byte(`{}`), &a); err != nil || !a.AutoInterview {
		t.Fatalf("都缺席应保留默认开: %+v err=%v", a, err)
	}
	if err := json.Unmarshal([]byte(`{"auto_interview":true,"interview_default":false}`), &a); err != nil || !a.AutoInterview {
		t.Fatalf("新键应优先: %+v err=%v", a, err)
	}
	if !defaultSettings().Agent.AutoInterview {
		t.Fatal("自动反问默认应开")
	}
}

// TestInterviewPlanFailureRetryable 计划生成失败报错（无模板计划），
// 状态可重试：just-do-it 再次触发生成成功。
func TestInterviewPlanFailureRetryable(t *testing.T) {
	srv := newInteractionTestServer(t)
	comp := &seqCompleter{
		outs: []string{assessInterviewJSON, "", planJSON},
		errs: []error{nil, errors.New("boom")},
	}
	srv.completerOverride = comp
	h := srv.Handler()
	_, resp := postJSON(t, h, "/api/interview/assess", map[string]any{"goal": "帮我做个记账的东西"})
	ivID := resp["interview_id"].(string)
	// 直接做 -> 出计划时模型失败 -> 500，无模板计划。
	code, resp := postJSON(t, h, "/api/interview/just-do-it", map[string]any{"interview_id": ivID})
	if code != http.StatusInternalServerError || resp["plan"] != nil {
		t.Fatalf("计划失败应报错且无模板计划: code=%d resp=%v", code, resp)
	}
	// 重试成功。
	code, resp = postJSON(t, h, "/api/interview/just-do-it", map[string]any{"interview_id": ivID})
	if code != http.StatusOK || resp["stage"] != "confirming" || resp["plan"] == nil {
		t.Fatalf("重试应出计划: code=%d resp=%v", code, resp)
	}
}

// TestAssessSimpleChatSkipsModel 问候等简单对话不跑评估模型调用，
// 直接 direct 发送（真机：打招呼先等一次评估推理）。
func TestAssessSimpleChatSkipsModel(t *testing.T) {
	srv := newInteractionTestServer(t)
	comp := &seqCompleter{outs: []string{assessInterviewJSON}}
	srv.completerOverride = comp
	for _, goal := range []string{"你好", "？", "谢谢", "你能做什么"} {
		code, resp := postJSON(t, srv.Handler(), "/api/interview/assess", map[string]any{
			"goal": goal,
		})
		if code != http.StatusOK || resp["decision"] != "direct" {
			t.Fatalf("goal %q 应 direct: code=%d resp=%v", goal, code, resp)
		}
	}
	if comp.calls != 0 {
		t.Fatalf("简单对话应零评估模型调用, calls=%d", comp.calls)
	}
}

// blockingCompleter 模拟慢模型：只等 ctx 取消。
type blockingCompleter struct{}

func (blockingCompleter) Configured() bool { return true }
func (blockingCompleter) Complete(ctx context.Context, _, _ string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// TestAssessModelTimeoutDirects 评估模型超时 -> direct 自动直发，
// 不建孤儿访谈（前端后台静默评估超时直发的后端对应）。
func TestAssessModelTimeoutDirects(t *testing.T) {
	old := assessModelTimeout
	assessModelTimeout = 50 * time.Millisecond
	defer func() { assessModelTimeout = old }()

	srv := newInteractionTestServer(t)
	srv.completerOverride = blockingCompleter{}
	start := time.Now()
	code, resp := postJSON(t, srv.Handler(), "/api/interview/assess", map[string]any{
		"goal": "帮我做个记账的东西",
	})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("评估超时应快速直发, elapsed=%v", elapsed)
	}
	if code != http.StatusOK || resp["decision"] != "direct" || resp["interview_id"] != nil {
		t.Fatalf("超时应 direct 且不建访谈: code=%d resp=%v", code, resp)
	}
	if resp["degraded"] != true {
		t.Fatalf("超时 direct 应标 degraded: %v", resp)
	}
}
