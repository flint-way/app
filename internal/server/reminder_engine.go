package server

// 到点提醒引擎（P1 提醒体验闭环）：常驻低频扫描待办与本地日历，
// 到点统一三投递——系统通知（host notify.send）+ 铃铛 notice +
// 桌宠气泡（deliverPetNoticeBubble，与 proactive 同一 quiet 门控：
// 专注/夜间免打扰时只进铃铛，不弹 toast、不蹦桌宠，铃铛里不丢）。
//
// 投递对象：
//   - 待办：生效提醒时间 = remind_at（snooze 写入）优先，否则
//     due_at；pending 且到点且未投过（reminded_at 标记）才投。
//     周期待办（recurrence cron）的主提醒仍走调度器 job（见
//     syncTodoScheduleLocked，runner 直投文案不依赖模型），本引擎
//     只管它的一次性 due/snooze，避免双响：带 recurrence 且无
//     remind_at 时跳过 due_at。
//   - 日历事件：每场开始前 remind_before_minutes 投递（全天事件
//     当天 09:00）；last_reminded_for 标记场次，跨重启去重。
//
// 防重与防刷屏：投递前先把标记落库（落库失败不投、下轮重试），
// 崩溃/重启不重复响；关机期间错过超过 7 天的待办只进铃铛补记
// 一条、不弹 toast/桌宠；已结束的日程场次直接标记跳过不补响。

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// reminderService 提醒引擎状态（嵌入 Server）。
type reminderService struct {
	reminderMu       sync.Mutex
	reminderStop     context.CancelFunc
	reminderNow      func() time.Time // 仅测试注入时钟
	reminderInterval time.Duration    // 仅测试注入扫描间隔
}

func (s *Server) reminderClock() time.Time {
	if s.reminderNow != nil {
		return s.reminderNow()
	}
	if s.proactiveNow != nil {
		return s.proactiveNow()
	}
	return time.Now()
}

// startReminderEngine 启动常驻扫描（New 时调用，幂等；Close 停）。
func (s *Server) startReminderEngine() {
	s.reminderMu.Lock()
	if s.reminderStop != nil {
		s.reminderMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.reminderStop = cancel
	s.reminderMu.Unlock()

	interval := s.reminderInterval
	if interval <= 0 {
		interval = 20 * time.Second
	}
	go func() {
		// 启动后稍等再首扫：关机期间到点的提醒补投（铃铛去重
		// 兜底）；延迟也避开构造期目录改指（测试注入 personalDir）
		// 与首扫加载缓存的竞态。
		first := 2 * time.Second
		if interval < first {
			first = interval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(first):
		}
		s.scanReminders(s.reminderClock())
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.scanReminders(s.reminderClock())
			}
		}
	}()
}

func (s *Server) stopReminderEngine() {
	s.reminderMu.Lock()
	stop := s.reminderStop
	s.reminderStop = nil
	s.reminderMu.Unlock()
	if stop != nil {
		stop()
	}
}

// reminderDelivery 一条待投递提醒（标记已落库后组装，锁外投递）。
type reminderDelivery struct {
	kind     string // todo_reminder | calendar_reminder
	title    string
	body     string
	prompt   string
	dedupKey string
	// bellOnly 关机错过太久：只进铃铛补记，不弹 toast/桌宠。
	bellOnly bool
}

// deliverReminder 三投递：铃铛必达；toast/桌宠过 quiet 门控
// （与 proactive 投递同一口径，见 deliverPetNoticeBubble 注释）。
func (s *Server) deliverReminder(d reminderDelivery) {
	notice := s.addNoticeOpts(noticeOptions{
		Kind: d.kind, Title: d.title, Body: d.body,
		Prompt: d.prompt, DedupKey: d.dedupKey,
	})
	if d.bellOnly || s.proactiveQuietNow() {
		return
	}
	s.callHost("notify.send", map[string]any{"title": d.title, "body": d.body})
	if s.deliverPetNoticeBubble("talking", truncateRunes(d.body, 60), "", "reminder", notice.ID) {
		s.SchedulePetIdleReset(6 * time.Second)
	}
}

// scanReminders 扫一轮到点提醒并投递，返回投递条数（测试断言用）。
func (s *Server) scanReminders(now time.Time) int {
	deliveries := s.collectDueReminders(now)
	for _, d := range deliveries {
		s.deliverReminder(d)
	}
	return len(deliveries)
}

// collectDueReminders 在 personalMu 内判定到点并先落去重标记，
// 返回锁外投递清单。标记落库失败的条目本轮不投（下轮重试），
// 绝不先投后记导致重启重复响。
func (s *Server) collectDueReminders(now time.Time) []reminderDelivery {
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.repoForSaveLocked()
	if err != nil {
		// 仓储不可用（测试零值 Server / DB 关闭）：本轮静默跳过，
		// 保存路径会明确报错，引擎不刷日志。
		return nil
	}
	var out []reminderDelivery

	// ---- 待办 ----
	for i := range s.todos {
		t := s.todos[i]
		if t.Status == "done" {
			continue
		}
		effective := strings.TrimSpace(t.RemindAt)
		if effective == "" {
			if strings.TrimSpace(t.Recurrence) != "" {
				continue // 周期提醒走调度器 job，不双响
			}
			effective = strings.TrimSpace(t.DueAt)
		}
		at, ok := parseStoredReminderTime(effective)
		if !ok || at.After(now) {
			continue
		}
		if t.RemindedAt == formatReminderTime(at) {
			continue // 这一档已投过
		}
		next := t
		next.RemindedAt = formatReminderTime(at)
		if strings.TrimSpace(t.RemindAt) != "" {
			next.RemindAt = "" // snooze 一次性，投完清掉
		}
		if err := repo.UpsertPersonalTodo(next); err != nil {
			slog.Error("提醒标记落库失败，本轮不投递", "todo", t.ID, "err", err)
			continue
		}
		s.todos[i] = next
		body := "待办「" + t.Title + "」到时间了（" + formatReminderTime(at) + "）"
		if t.Notes != "" {
			body += "。" + t.Notes
		}
		out = append(out, reminderDelivery{
			kind:  "todo_reminder",
			title: "⏰ 提醒：" + t.Title,
			body:  body,
			prompt: fmt.Sprintf("提醒我处理待办「%s」（id=%s，原定 %s）。先简短确认这件事，然后问我想现在做、稍后提醒（snooze）还是标记完成；我说了算，不要替我勾完成。",
				t.Title, t.ID, formatReminderTime(at)),
			dedupKey: "reminder:todo:" + t.ID + ":" + formatReminderTime(at),
			bellOnly: now.Sub(at) > 7*24*time.Hour,
		})
	}

	// ---- 本地日历 ----
	cs, ok := repo.(calendarStore)
	if !ok {
		return out
	}
	events, err := cs.ListCalendarEvents()
	if err != nil {
		slog.Error("日历提醒扫描失败", "err", err)
		return out
	}
	for _, ev := range events {
		if ev.RemindBeforeMinutes < 0 {
			continue
		}
		// 只看最近一场未结束的场次（窗口：过去 1 天 ~ 未来 8 天，
		// 覆盖最大提前量 7 天）。
		occs := calendarOccurrences(ev, now.Add(-24*time.Hour), now.AddDate(0, 0, 8))
		for _, occ := range occs {
			start, _ := parseStoredReminderTime(occ.StartAt)
			end, _ := parseStoredReminderTime(occ.EndAt)
			remindAt := calendarRemindAt(occ, start)
			if remindAt.After(now) {
				continue
			}
			if ev.LastRemindedFor == occ.StartAt {
				continue
			}
			// 场次已结束：标记跳过不补响（错过的会议不用再喊）。
			// 仍在进行/未开始：正常投递。
			ended := !end.After(now)
			next := ev
			next.LastRemindedFor = occ.StartAt
			if err := cs.UpsertCalendarEvent(next); err != nil {
				slog.Error("日历提醒标记落库失败，本轮不投递", "event", ev.ID, "err", err)
				continue
			}
			ev = next
			if ended {
				continue
			}
			when := formatReminderTime(start)
			if occ.AllDay {
				when = start.Format("2006-01-02") + " 全天"
			}
			body := "日程「" + ev.Title + "」" + when + " 开始"
			if ev.Location != "" {
				body += "，地点：" + ev.Location
			}
			if ev.Notes != "" {
				body += "。" + ev.Notes
			}
			out = append(out, reminderDelivery{
				kind:  "calendar_reminder",
				title: "📅 日程提醒：" + ev.Title,
				body:  body,
				prompt: fmt.Sprintf("日程「%s」（id=%s）%s 开始。帮我快速过一下这件事的要点和需要准备的东西，没有更多信息就简短提醒即可。",
					ev.Title, ev.ID, when),
				dedupKey: "reminder:calendar:" + ev.ID + ":" + occ.StartAt,
			})
		}
	}
	return out
}

// calendarRemindAt 场次提醒时刻：全天事件当天 09:00（提前量对
// 全天事件无意义，统一早上提醒；remind_before=-1 已在上层过滤），
// 其余开始前 remind_before_minutes。
func calendarRemindAt(occ CalendarEvent, start time.Time) time.Time {
	if occ.AllDay {
		return time.Date(start.Year(), start.Month(), start.Day(), 9, 0, 0, 0, start.Location())
	}
	return start.Add(-time.Duration(occ.RemindBeforeMinutes) * time.Minute)
}
