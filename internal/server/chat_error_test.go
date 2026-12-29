package server

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// chat:error 载荷分类映射：连接异常不得再被压成「请稍后重试」丢分类，
// 401/429/404/5xx/空响应都要带 category + 人话标题 + 建议 + 脱敏 detail。

func TestClassifyChatErrorCategories(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		category string
		titleHas string
		status   int
	}{
		{"connection url", &url.Error{Op: "Post", URL: "https://gw.example.com/v1/chat/completions?key=secret", Err: errors.New("dial tcp: connection refused")}, "connection", "连不上模型服务", 0},
		{"connection friendly", errors.New("无法连接到上游模型服务，请检查网络或服务状态后重试"), "connection", "连不上", 0},
		{"stream interrupted", errors.New("上游模型流式响应意外中断，请稍后重试"), "connection", "连不上", 0},
		{"timeout", context.DeadlineExceeded, "timeout", "超时", 0},
		{"canceled", context.Canceled, "canceled", "已停止", 0},
		{"401", errors.New("LLM API 错误 (HTTP 401): API 密钥无效或已过期，请检查 .env 中的 API_KEY"), "auth", "401", 401},
		{"403", errors.New("LLM API 错误 (HTTP 403): 无权访问该模型或地区受限"), "forbidden", "403", 403},
		{"404", errors.New("LLM API 错误 (HTTP 404): 模型名称或接口地址（BASE_URL）不存在"), "not_found", "404", 404},
		{"429 wrapped retry", fmt.Errorf("重试 2 次后仍失败: %w", errors.New("LLM API 错误 (HTTP 429): 请求过于频繁或触发限流")), "rate_limit", "429", 429},
		{"502", errors.New("LLM API 错误 (HTTP 502): 上游模型服务暂时不可用，请稍后重试"), "server", "502", 502},
		{"400", errors.New("LLM API 错误 (HTTP 400): 请求参数或附件格式不被当前模型支持"), "bad_request", "400", 400},
		{"empty", errors.New("模型没有返回内容"), "empty_response", "没有返回内容", 0},
		{"truncated", errors.New("模型输出被截断"), "truncated", "输出被截断", 0},
		{"truncated detail", errors.New("模型工具调用生成到一半被输出上限截断（finish_reason=length），参数不完整，未执行该工具"), "truncated", "输出被截断", 0},
	}
	for _, c := range cases {
		info := classifyChatError(c.err)
		if info.Category != c.category {
			t.Errorf("%s: category=%s want %s", c.name, info.Category, c.category)
		}
		if !strings.Contains(info.Title, c.titleHas) {
			t.Errorf("%s: title=%q want contains %q", c.name, info.Title, c.titleHas)
		}
		if info.StatusCode != c.status {
			t.Errorf("%s: status=%d want %d", c.name, info.StatusCode, c.status)
		}
		if info.Suggestion == "" {
			t.Errorf("%s: suggestion empty", c.name)
		}
		if strings.Contains(info.Detail, "secret") || strings.Contains(info.Detail, "/v1/chat") {
			t.Errorf("%s: detail leaked URL path/query: %q", c.name, info.Detail)
		}
	}
}

type fakeModelError struct {
	cat    string
	status int
}

func (e *fakeModelError) Error() string         { return "model failed" }
func (e *fakeModelError) ErrorCategory() string { return e.cat }
func (e *fakeModelError) ModelStatusCode() int  { return e.status }

func TestClassifyChatErrorDuckTypedCoreCategory(t *testing.T) {
	// core ModelError 经鸭子类型接口直达分类，不靠文案推断。
	err := fmt.Errorf("重试 2 次后仍失败: %w", &fakeModelError{cat: "rate_limit", status: 429})
	info := classifyChatError(err)
	if info.Category != "rate_limit" || info.StatusCode != 429 {
		t.Fatalf("duck-typed category lost: %+v", info)
	}
	// core 新增 truncated 分类经鸭子类型直达，错误卡标题/建议不落 unknown。
	info = classifyChatError(&fakeModelError{cat: "truncated"})
	if info.Category != "truncated" || info.Title != "模型输出被截断" || !strings.Contains(info.Suggestion, "分段续写") {
		t.Fatalf("truncated mapping lost: %+v", info)
	}
}

func TestChatErrorPayloadShape(t *testing.T) {
	payload := chatErrorPayload(errors.New("LLM API 错误 (HTTP 429): 请求过于频繁或触发限流，请稍后再试"))
	for _, k := range []string{"error", "category", "title", "suggestion", "detail", "status_code"} {
		if _, ok := payload[k]; !ok {
			t.Fatalf("payload missing %q: %v", k, payload)
		}
	}
	if payload["category"] != "rate_limit" {
		t.Fatalf("category=%v", payload["category"])
	}
	if !strings.Contains(payload["error"].(string), "429") {
		t.Fatalf("legacy error field should carry classification: %v", payload["error"])
	}
	empty := emptyChatErrorPayload()
	if empty["category"] != "empty_response" || empty["title"] != "模型没有返回内容" {
		t.Fatalf("empty payload: %v", empty)
	}
}

func TestSanitizeErrorDetailRedactsSecrets(t *testing.T) {
	got := sanitizeErrorDetail(`Post "https://gw.example.com/v1/chat/completions": dial tcp connection refused, key sk-abcdefgh12345678`)
	if strings.Contains(got, "sk-abcdefgh") || strings.Contains(got, "/v1/chat") {
		t.Fatalf("detail leaked secret/path: %q", got)
	}
	if !strings.Contains(got, "connection refused") || !strings.Contains(got, "gw.example.com") {
		t.Fatalf("detail should keep diagnosable parts: %q", got)
	}
}
