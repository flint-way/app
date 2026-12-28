package server

// 模型补全抽象：interview Planner 与 proactive Runner 共用的一次性非流式
// 调用，不进会话历史、不挂工具。借鉴 web/internal/interaction/model.go。
//
// 与 core agent 的模型语义保持一致：Agent.BaseUrl/ApiKey/Model 走
// OpenAI 兼容协议（core/agent 内部同样只用 provider.NewOpenAI），
// 因此 Anthropic/Gemini 原生端点需经 OpenAI 兼容网关接入，
// 否则 Planner/Runner 调用失败并走降级路径（通用决策点/抑制投递）。

import (
	"context"
	"errors"
	"strings"
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/provider"
	"github.com/flint-way/core/types"
)

// modelCompleter 是 Planner / Runner 共用的模型补全接口。
type modelCompleter interface {
	// Configured 返回当前是否有可调用的模型配置（BaseUrl+Model；
	// ApiKey 可为空，兼容 Ollama 等本地免密端点）。
	Configured() bool
	Complete(ctx context.Context, system, user string) (string, error)
}

// agentCompleter 用 Agent 当前的模型配置经 core/provider 发起补全。
// 每次调用时读取 Agent 字段，模型切换后自动跟随。
type agentCompleter struct {
	agent *agent2.Agent
}

func (c agentCompleter) Configured() bool {
	return c.agent != nil &&
		strings.TrimSpace(c.agent.BaseUrl) != "" &&
		strings.TrimSpace(c.agent.Model) != ""
}

// openAICompatBaseURL 把 Agent.BaseUrl 语义（主机根或含 /v1）归一为
// provider 语义，与 core agent 内部处理保持一致。
func openAICompatBaseURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" || strings.HasSuffix(strings.ToLower(base), "/v1") ||
		strings.HasSuffix(strings.ToLower(base), "/chat/completions") {
		return base
	}
	return base + "/v1"
}

func (c agentCompleter) Complete(ctx context.Context, system, user string) (string, error) {
	if !c.Configured() {
		return "", errors.New("未配置模型（Base URL / Model）")
	}
	prov := provider.NewOpenAI(provider.OpenAIConfig{
		BaseURL: openAICompatBaseURL(c.agent.BaseUrl),
		APIKey:  c.agent.ApiKey,
	})
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	resp, err := prov.Complete(ctx, &provider.Request{
		Model:             c.agent.Model,
		SystemBlocks:      []provider.SystemBlock{{Text: system}},
		Messages:          []types.Message{{Role: "user", Message: user}},
		HistoryCacheIndex: -1, // 单轮补全无滚动缓存断点（零值 0 会打在首条消息）
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Message.Message), nil
}

// extractJSON 从模型输出中提取第一个 JSON 对象/数组（容忍代码围栏与前后缀文字）。
func extractJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)
	start := strings.IndexAny(raw, "{[")
	if start < 0 {
		return ""
	}
	open, closeCh := raw[start], byte('}')
	if open == '[' {
		closeCh = ']'
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(raw); i++ {
		ch := raw[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case ch == '\\':
				esc = true
			case ch == '"':
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case open:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				return raw[start : i+1]
			}
		}
	}
	return ""
}

// truncateRunes 按 rune 截断并加省略号（通知/铃铛标题等短文案用）。
func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
