package server

// 主动唤醒后端：接 core/proactive Engine，常驻后台（Server 启动即跑，
// Close 停），与既有晨报/健康巡检（proactive.go 的 StartProactiveEngine）
// 共存：晨报与健康预警的通知改走本 Engine 的门控+投递管线，
// /api/proactive/* 既有接口不变。
//
// 触发源：
//   - cron：每日晨报（时刻取个人画像 MorningBriefAt，默认 09:00）；
//     现有 schedules 定时任务完成时也经 task_done 触发（复用调度器）。
//   - 事件：EventTrigger（PushProactiveEvent）+ 手动 TriggerProactive。
//   - 后台任务完成：TaskDoneTrigger（铃铛 watcher 侦测终态后触发）。
//
// 打扰门控：免打扰 23:00–07:00 + 用户专注/夜间免打扰设置（IsQuietNow）、
// 24h 内容去重、最小间隔 30 分钟（task_done 豁免最小间隔，但仍受
// 免打扰与去重约束）、每小时投递上限。
//
// Runner：带 direct_body 元数据或 task_done/晨报触发时直接用预置文案
// （无模型也能投递）；其余触发用现有 agent/provider 模型生成通知文案，
// 无模型配置时返回空，门控抑制投递（不打扰）。
//
// 投递：host notify.send（原生 toast）+ tray.status + Wails 事件
// proactive:message {id,title,body,session_id,created_at}（created_at
// 为 unix 毫秒）+ 桌宠气泡（带 action session_id/kind）+ 铃铛 notices
// （task_done 的 notice 已由铃铛 watcher 生成，此处不重复）。

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flint-way/core/proactive"
)

// proactiveService 是主动唤醒域的状态与锁（嵌入 Server）。
// Engine 在 New 构造期创建并启动（startProactiveCore），Close 停。
type proactiveService struct {
	proactiveMu                sync.Mutex
	proactiveEngine            *proactive.Engine
	proactiveEventTrig         *proactive.EventTrigger
	proactiveTaskTrig          *proactive.TaskDoneTrigger
	proactiveNow               func() time.Time // 仅测试注入时钟
	proactiveStorePathOverride string           // 仅测试注入投递历史路径
}

// completer 返回当前模型补全器（测试可注入 override）。
func (s *Server) completer() modelCompleter {
	if s.completerOverride != nil {
		return s.completerOverride
	}
	return agentCompleter{agent: s.agent}
}

func (s *Server) proactiveClock() time.Time {
	if s.proactiveNow != nil {
		return s.proactiveNow()
	}
	return time.Now()
}

// morningCronSpec 把画像里的晨报时刻 "HH:MM" 转成 cron 表达式，非法回退 09:00。
func morningCronSpec(hhmm string) string {
	parts := strings.Split(strings.TrimSpace(hhmm), ":")
	if len(parts) == 2 {
		h, errH := strconv.Atoi(parts[0])
		m, errM := strconv.Atoi(parts[1])
		if errH == nil && errM == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59 {
			return fmt.Sprintf("%d %d * * *", m, h)
		}
	}
	return "0 9 * * *"
}

// startProactiveCore 创建并启动 core proactive Engine（幂等，New 时调用）。
func (s *Server) startProactiveCore() {
	s.proactiveMu.Lock()
	if s.proactiveEngine != nil {
		s.proactiveMu.Unlock()
		return
	}
	s.proactiveMu.Unlock()

	eng, err := proactive.NewEngine(proactive.Config{
		// 持久化投递历史：重启后去重/限频不失效，不重复投递。
		Store:           newProactiveFileStore(s.proactiveStorePath()),
		Runner:          proactive.RunnerFunc(s.proactiveRun),
		Deliverer:       proactive.DelivererFunc(s.proactiveDeliver),
		Judge:           proactive.JudgeFunc(s.proactiveJudge),
		ContextProvider: proactive.ContextProviderFunc(s.proactiveContext),
		Now:             s.proactiveClock,
		RunTimeout:      2 * time.Minute,
		TitleFunc: func(w proactive.Wakeup, output string) string {
			if w.Metadata != nil {
				if t := strings.TrimSpace(w.Metadata["title"]); t != "" {
					return t
				}
			}
			if w.TriggerID == "morning-briefing" {
				return "Flintway 今日晨报"
			}
			if w.Kind == "task_done" && strings.TrimSpace(w.Payload) != "" {
				return truncateRunes(strings.SplitN(w.Payload, "\n", 2)[0], 60)
			}
			return ""
		},
		OnEvent: func(ev proactive.Event) {
			switch ev.Kind {
			case proactive.EventSuppressed:
				slog.Debug("proactive 投递被门控抑制", "trigger", ev.TriggerID, "detail", ev.Detail)
			case proactive.EventRunFailed, proactive.EventDeliveryFailed:
				slog.Warn("proactive 运行/投递失败", "kind", string(ev.Kind), "trigger", ev.TriggerID, "err", ev.Err)
			}
		},
	})
	if err != nil {
		slog.Error("proactive Engine 创建失败", "err", err)
		return
	}

	// 触发源：晨报 cron + 事件 + 后台任务完成。
	s.personalMu.Lock()
	s.loadPersonalLocked()
	morningAt := s.profile.MorningBriefAt
	s.personalMu.Unlock()
	if cron, err := proactive.NewCronTrigger("morning-briefing", morningCronSpec(morningAt), "生成今日晨报"); err == nil {
		_ = eng.AddTrigger(cron)
	} else {
		slog.Warn("proactive 晨报 cron 触发源创建失败", "err", err)
	}
	eventTrig, err := proactive.NewEventTrigger("app-events", "应用事件", 10*time.Minute)
	if err == nil {
		_ = eng.AddTrigger(eventTrig)
	}
	taskTrig, err := proactive.NewTaskDoneTrigger("task-done", "后台任务完成")
	if err == nil {
		_ = eng.AddTrigger(taskTrig)
	}

	if err := eng.Start(context.Background()); err != nil {
		slog.Error("proactive Engine 启动失败", "err", err)
		return
	}
	s.proactiveMu.Lock()
	if s.proactiveEngine == nil {
		s.proactiveEngine = eng
		s.proactiveEventTrig = eventTrig
		s.proactiveTaskTrig = taskTrig
		s.proactiveMu.Unlock()
	} else {
		s.proactiveMu.Unlock()
		eng.Stop()
	}
}

// stopProactiveCore 停止 Engine（Close 时调用）。
func (s *Server) stopProactiveCore() {
	s.proactiveMu.Lock()
	eng := s.proactiveEngine
	s.proactiveEngine = nil
	s.proactiveEventTrig = nil
	s.proactiveTaskTrig = nil
	s.proactiveMu.Unlock()
	if eng != nil {
		eng.Stop()
	}
}

func (s *Server) proactiveEngineRef() (*proactive.Engine, *proactive.EventTrigger, *proactive.TaskDoneTrigger) {
	s.proactiveMu.Lock()
	defer s.proactiveMu.Unlock()
	return s.proactiveEngine, s.proactiveEventTrig, s.proactiveTaskTrig
}

// TriggerProactive 手动/事件触发一次主动唤醒（异步经门控投递）。
// directBody 非空时跳过模型直接投递该文案（仍过门控）。
func (s *Server) TriggerProactive(kind, reason, payload, directBody, title, sessionID string) bool {
	eng, _, _ := s.proactiveEngineRef()
	if eng == nil {
		return false
	}
	if strings.TrimSpace(kind) == "" {
		kind = "manual"
	}
	if strings.TrimSpace(reason) == "" {
		reason = "手动触发"
	}
	md := map[string]string{}
	if directBody != "" {
		md["direct_body"] = directBody
	}
	if title != "" {
		md["title"] = title
	}
	if sessionID != "" {
		md["session_id"] = sessionID
	}
	return eng.TriggerNow(proactive.Wakeup{
		Kind:     kind,
		Reason:   reason,
		Payload:  payload,
		Metadata: md,
	})
}

// PushProactiveEvent 经事件触发源推送（带去重键）。
func (s *Server) PushProactiveEvent(key, reason, payload string) bool {
	_, eventTrig, _ := s.proactiveEngineRef()
	if eventTrig == nil {
		return false
	}
	return eventTrig.Push(proactive.PushEvent{Key: key, Reason: reason, Payload: payload})
}

// triggerProactiveTaskDone 后台任务/定时任务完成时触发（铃铛 watcher 与
// schedules runner 调用）。result 为人类可读完成文案。
func (s *Server) triggerProactiveTaskDone(taskID, result string, err error) bool {
	_, _, taskTrig := s.proactiveEngineRef()
	if taskTrig == nil {
		return false
	}
	return taskTrig.Done(taskID, result, err)
}

// ---------------------------------------------------------------------------
// Runner / Judge / Deliverer
// ---------------------------------------------------------------------------

// proactiveRun 是 Engine 的 Runner：登记铃铛运行态（可取消），
// 预置文案直接返回，其余走模型生成。
func (s *Server) proactiveRun(ctx context.Context, w proactive.Wakeup) (string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	sessionID := ""
	if w.Metadata != nil {
		sessionID = w.Metadata["session_id"]
	}
	runID := "proactive_" + w.ID
	if w.ID == "" {
		runID = fmt.Sprintf("proactive_%d", time.Now().UnixNano())
	}
	// 定向取消：闭包只取消本轮自己的 ctx（旧实现读全局
	// proactiveRunCancel，本轮已结束、下一轮已开始时会误杀下一轮）。
	tok := &runToken{id: runID}
	unregister := s.registerBellRun(BellRunning{
		ID:        runID,
		Title:     truncateRunes(firstLine(w.Reason), 60),
		Kind:      "proactive",
		SessionID: sessionID,
	}, func() bool {
		if tok.done.Load() {
			return false
		}
		cancel()
		return true
	})
	defer func() {
		tok.finish()
		unregister()
	}()

	// 预置文案路径：无模型也能投递（晨报/健康/任务完成/定时任务）。
	if w.Metadata != nil {
		if body := strings.TrimSpace(w.Metadata["direct_body"]); body != "" {
			return body, nil
		}
	}
	if w.TriggerID == "morning-briefing" {
		brief := s.BuildMorningBriefing()
		return morningBriefingBody(brief), nil
	}
	if w.Kind == "task_done" {
		return strings.TrimSpace(w.Payload), nil
	}

	comp := s.completer()
	if comp == nil || !comp.Configured() {
		return "", nil // 无模型：返回空，门控抑制，不打扰
	}
	var user strings.Builder
	user.WriteString("触发原因：")
	user.WriteString(strings.TrimSpace(w.Reason))
	if strings.TrimSpace(w.Payload) != "" {
		user.WriteString("\n\n附加信息：\n")
		user.WriteString(strings.TrimSpace(w.Payload))
	}
	if strings.TrimSpace(w.Context) != "" {
		user.WriteString("\n\n背景上下文：\n")
		user.WriteString(strings.TrimSpace(w.Context))
	}
	out, err := comp.Complete(runCtx,
		"你是主动助手。用户没有发消息，是系统在特定时机唤醒你。"+
			"如果确实有值得现在告诉用户的内容，用简洁中文写一条通知正文（不要标题、不要寒暄）；"+
			"如果没什么值得打扰用户的，只输出 NONE。",
		user.String())
	if err != nil {
		return "", err
	}
	if strings.EqualFold(strings.TrimSpace(out), "NONE") {
		return "", nil
	}
	return out, nil
}

func firstLine(s string) string {
	return strings.SplitN(strings.TrimSpace(s), "\n", 2)[0]
}

// morningBriefingBody 把晨报聚合转成通知正文（含日期，保证跨天不被去重）。
func morningBriefingBody(brief MorningBriefing) string {
	body := fmt.Sprintf("%s · 待办 %d 项（已完成 %d）· %s",
		brief.Date, brief.PendingTodos, brief.DoneTodos, brief.Health.Summary)
	if brief.PendingCandidates > 0 {
		body += fmt.Sprintf(" · %d 条记忆待审核", brief.PendingCandidates)
	}
	return body
}

// proactiveContext 注入个人上下文（称呼/待办）供模型 Runner 参考。
func (s *Server) proactiveContext(_ context.Context, _ proactive.Wakeup) (string, error) {
	s.personalMu.Lock()
	s.loadPersonalLocked()
	nickname := s.profile.Nickname
	var pending []string
	for _, t := range s.todos {
		if t.Status != "done" && len(pending) < 5 {
			pending = append(pending, t.Title)
		}
	}
	s.personalMu.Unlock()
	var parts []string
	if nickname != "" {
		parts = append(parts, "用户称呼："+nickname)
	}
	if len(pending) > 0 {
		parts = append(parts, "待办："+strings.Join(pending, "；"))
	}
	return strings.Join(parts, "\n"), nil
}

// proactiveJudge 打扰门控：用户专注/夜间免打扰优先，其余走 core RuleGate
// （免打扰 23–7、24h 去重、最小间隔、频控）。
func (s *Server) proactiveJudge(_ context.Context, c proactive.Candidate) proactive.Decision {
	if s.IsQuietNow() {
		return proactive.Decision{Code: "quiet_hours", Reason: "处于用户免打扰时段（专注/夜间设置）"}
	}
	return proactiveGateDecision(c)
}

// proactiveGateDecision 纯规则门控（可单测）：task_done 豁免最小间隔。
func proactiveGateDecision(c proactive.Candidate) proactive.Decision {
	// DedupKey 去重：同一触发源同一 key 已投递（历史已持久化，
	// 重启后仍有效）则抑制，即使正文微变。24h 窗口与内容去重一致。
	if key := c.Wakeup.DedupKey; key != "" {
		for _, d := range c.History {
			if d.DedupKey != key {
				continue
			}
			if d.Source != "" && c.Wakeup.TriggerID != "" && d.Source != c.Wakeup.TriggerID {
				continue
			}
			if c.Now.Sub(d.CreatedAt) <= 24*time.Hour {
				return proactive.Decision{Code: "duplicate", Reason: "同一 DedupKey 已投递（key 去重）"}
			}
		}
	}
	minInterval := 30 * time.Minute
	if c.Wakeup.Kind == "task_done" {
		minInterval = 0
	}
	gate := proactive.NewRuleGate(proactive.GateConfig{
		QuietHours:  &proactive.QuietHours{StartHour: 23, EndHour: 7},
		MinInterval: minInterval,
		DedupWindow: 24 * time.Hour,
		RateLimit:   12,
		RateWindow:  time.Hour,
	})
	return gate.Judge(context.Background(), c)
}

// proactiveDeliver 统一路由投递：
//   - 有源（metadata session_id 非空）：铃铛 + 对应对话双投（proactive:message
//     带 source_conversation_id，前端只插进该对话）；
//   - 无源全局（晨报/系统健康/感知等）：只进铃铛，不进任何现有对话，
//     点击铃铛/桌宠气泡新建对话自动发送 prompt 分析。
//
// toast/托盘保留作提醒层，点击行为以铃铛/桌宠为准。
func (s *Server) proactiveDeliver(_ context.Context, d proactive.Delivery) error {
	sourceID := ""
	if d.Metadata != nil {
		sourceID = strings.TrimSpace(d.Metadata["session_id"])
	}
	// 投递时复检 quiet：Judge 通过后、投递前进入免打扰（或用户
	// 刚开专注）时，只进铃铛不打扰——toast/托盘/气泡/对话插入
	// 全部抑制，与气泡门控同一口径。
	quiet := s.proactiveQuietNow()
	if !quiet {
		s.callHost("notify.send", map[string]any{
			"title": d.Title,
			"body":  d.Body,
		})
		s.callHost("tray.status", map[string]any{
			"tooltip": "Flintway · " + truncateRunes(d.Title, 40),
		})
	}
	// task_done 的铃铛 notice 已由 watcher/schedules/automation 生成，避免重复。
	var notice BellNotice
	if d.Kind != "task_done" {
		notice = s.addNoticeOpts(noticeOptions{
			Kind: "proactive", Title: d.Title, Body: d.Body,
			SourceConversationID: sourceID,
			DedupKey:             "proactive:" + d.ID,
		})
	} else {
		s.emitBellUpdate()
	}
	if quiet {
		return nil
	}
	if sourceID != "" {
		s.emitWailsEvent("proactive:message", map[string]any{
			"id":                     notice.ID,
			"title":                  d.Title,
			"body":                   d.Body,
			"session_id":             sourceID,
			"source_conversation_id": sourceID,
			"notice_id":              notice.ID,
			"created_at":             d.CreatedAt.UnixMilli(),
		})
	}
	if s.deliverPetNoticeBubble("talking", truncateRunes(d.Body, 60), sourceID, "proactive", notice.ID) {
		s.SchedulePetIdleReset(6 * time.Second)
	}
	return nil
}

// ---------------------------------------------------------------------------
// HTTP：手动触发（额外端点，前端可做「测试主动消息」；既有
// /api/proactive/briefing|health|memory-candidates 不变）
// ---------------------------------------------------------------------------

func (s *Server) handleProactiveTrigger(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason    string `json:"reason"`
		Payload   string `json:"payload"`
		SessionID string `json:"session_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	queued := s.TriggerProactive("manual", req.Reason, req.Payload, "", "", req.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": queued})
}
