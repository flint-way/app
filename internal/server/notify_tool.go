package server

// 通知工具 notify：把宿主 notify.send（原生 toast）+ 铃铛任务中心
// 暴露成 agent 可调用的工具。此前宿主通道只供 proactive/自动化等
// 系统路径内部使用，agent 被要求「通知我」时无工具可用。
//
// 门控口径与 proactive 投递一致：
//   - 免打扰（proactiveQuietNow：专注/夜间设置 + 固定 23:00–07:00）
//     时只进铃铛，不弹 toast、不蹦桌宠气泡；
//   - 限频：最小间隔 + 滑动窗口上限，防 agent 循环连发刷屏；
//   - 无桌面宿主（web/测试）时 toast 明示降级为仅铃铛，不假装已弹。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/flint-way/core/tool"
)

const (
	// notifyMinInterval 两条 notify 之间的最小间隔。
	notifyMinInterval = 5 * time.Second
	// notifyWindow / notifyWindowMax 滑动窗口限频：窗口内最多条数。
	notifyWindow    = 10 * time.Minute
	notifyWindowMax = 10
)

type notifyTool struct {
	srv *Server
	// now 仅测试注入时钟（限频与免打扰判定共用，免打扰经
	// proactiveClock 读同一注入点时保持一致）。
	now func() time.Time

	mu   sync.Mutex
	sent []time.Time // 已投递时刻（新→旧裁剪到窗口内）
}

func (t *notifyTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategorySystem,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *notifyTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "notify",
		Description: "立刻给用户发一条系统通知：原生 toast 弹窗 + 进铃铛任务中心（点击跳回当前对话）。" +
			"用户让你「通知我/提醒我一下（立即）」、或长任务完成/需要用户注意时调用，绝不能回复「我做不了/无法发通知」。" +
			"免打扰时段（专注/夜间）只进铃铛不弹窗，工具结果会说明。有限频（最小间隔 5 秒、10 分钟最多 10 条），不要连发刷屏。" +
			"注意：这是立即通知；定点或周期提醒请改用 manage_todo（due_at / recurrence），不要用本工具冒充定时。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "通知标题（一句话，如「构建完成」）",
				},
				"body": map[string]any{
					"type":        "string",
					"description": "通知正文（可选，补充细节）",
				},
			},
			"required": []string{"title"},
		},
	}
}

func (t *notifyTool) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// checkRateLimit 限频判定并登记本次投递；超限返回人话错误（不登记）。
func (t *notifyTool) checkRateLimit(now time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	kept := t.sent[:0]
	for _, at := range t.sent {
		if now.Sub(at) < notifyWindow {
			kept = append(kept, at)
		}
	}
	t.sent = kept
	if len(t.sent) > 0 {
		if gap := now.Sub(t.sent[len(t.sent)-1]); gap < notifyMinInterval {
			return fmt.Errorf("通知太频繁：距上一条仅 %s，请至少间隔 %s 再发（避免刷屏打扰用户）",
				gap.Round(time.Second), notifyMinInterval)
		}
	}
	if len(t.sent) >= notifyWindowMax {
		return fmt.Errorf("通知已达限频上限（%s 内最多 %d 条），请稍后再发或把多条合并成一条",
			notifyWindow, notifyWindowMax)
	}
	t.sent = append(t.sent, now)
	return nil
}

func (t *notifyTool) Execute(_ context.Context, argument string) (string, error) {
	var args struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	title := strings.TrimSpace(args.Title)
	body := strings.TrimSpace(args.Body)
	if title == "" && body == "" {
		return "", errors.New("title 不能为空（要通知用户什么？）")
	}
	if title == "" {
		title = "Flintway 通知"
	}
	if t.srv == nil {
		return "", errors.New("通知服务未就绪（server 未注入）")
	}
	if err := t.checkRateLimit(t.clock()); err != nil {
		return "", err
	}

	// 先进铃铛（持久化、点击跳回当前对话），再按免打扰决定是否弹窗。
	sourceID := ""
	if t.srv.agent != nil {
		sourceID = strings.TrimSpace(t.srv.agent.CurrentSessionID())
	}
	notice := t.srv.addNoticeOpts(noticeOptions{
		Kind: "notify", Title: title, Body: body,
		SourceConversationID: sourceID,
	})
	_ = notice

	if t.srv.proactiveQuietNow() {
		return fmt.Sprintf("已记入铃铛任务中心（当前处于免打扰时段，未弹系统通知，避免打扰）：%s", title), nil
	}
	if _, err := t.srv.hostCallResult("notify.send", map[string]any{
		"title": title,
		"body":  body,
	}); err != nil {
		// 无桌面宿主或原生通知失败：铃铛已送达，如实说明降级，不假装已弹。
		return fmt.Sprintf("已记入铃铛任务中心（系统通知未弹出：%v）：%s", err, title), nil
	}
	return fmt.Sprintf("已发送系统通知并记入铃铛：%s", title), nil
}
