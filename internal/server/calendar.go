package server

// 本地日历（P1）：SQLite 事件表 + manage_calendar 工具 + HTTP。
//
// 边界（写进工具描述与能力清单，模型与用户都按此分工）：
//   - 日历事件 = 某段时间发生的事（开会、航班、生日），有起止、
//     可有地点，开始前提前提醒；
//   - 待办（manage_todo）= 要做完的事（交报告、买牛奶），可有
//     截止时间与周期提醒，做完勾掉；
//   - 云端日历（CalDAV / iCloud / 飞书 / Nextcloud）不在本地表里，
//     走设置→扩展/MCP 的 calendar-caldav 预设接入；本地日历
//     100% 本地、不与云端同步，两边互不镜像。
//
// 提醒联动：事件的 remind_before_minutes 到点由 reminder_engine
// 统一投递（系统通知 + 铃铛 + 桌宠气泡），与待办同一管线。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/core/tool"
)

// CalendarEvent 本地日历事件（领域类型在 store 层）。
type CalendarEvent = store.CalendarEvent

// calendarStore 日历仓储窄接口（AssistantDB 实现；个人数据测试
// 假仓储不实现它时日历明确报错，不静默降级）。
type calendarStore interface {
	UpsertCalendarEvent(ev CalendarEvent) error
	ListCalendarEvents() ([]CalendarEvent, error)
	GetCalendarEvent(id string) (*CalendarEvent, error)
	DeleteCalendarEvent(id string) (bool, error)
}

// calendarRepoLocked 解析日历仓储（调用方持有 personalMu，与个人
// 数据共用 assistant.db 与目录改指语义）。
func (s *Server) calendarRepoLocked() (calendarStore, error) {
	repo, err := s.repoForSaveLocked()
	if err != nil {
		return nil, err
	}
	cs, ok := repo.(calendarStore)
	if !ok {
		return nil, errors.New("当前仓储不支持本地日历")
	}
	return cs, nil
}

var calendarRecurrences = map[string]bool{"": true, "daily": true, "weekly": true, "monthly": true}

// validateCalendarEvent 规范化并校验一条待落库事件（start/end 已是
// 规范化字符串）。返回人话错误（ErrInvalidReminderInput）。
func validateCalendarEvent(ev *CalendarEvent) error {
	ev.Title = strings.TrimSpace(ev.Title)
	if ev.Title == "" {
		return fmt.Errorf("%w：日程标题不能为空", ErrInvalidReminderInput)
	}
	start, okS := parseStoredReminderTime(ev.StartAt)
	end, okE := parseStoredReminderTime(ev.EndAt)
	if !okS || !okE {
		return fmt.Errorf("%w：日程起止时间不合法（start=%q end=%q）", ErrInvalidReminderInput, ev.StartAt, ev.EndAt)
	}
	if ev.AllDay {
		// 全天事件按日期存：开始日 00:00，结束日（含）00:00。
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
		end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location())
		if end.Before(start) {
			return fmt.Errorf("%w：结束日期不能早于开始日期", ErrInvalidReminderInput)
		}
	} else if !end.After(start) {
		return fmt.Errorf("%w：结束时间必须晚于开始时间", ErrInvalidReminderInput)
	}
	ev.StartAt = formatReminderTime(start)
	ev.EndAt = formatReminderTime(end)
	if ev.RemindBeforeMinutes < -1 || ev.RemindBeforeMinutes > 7*24*60 {
		return fmt.Errorf("%w：提前提醒分钟数应在 -1（不提醒）到 %d 之间", ErrInvalidReminderInput, 7*24*60)
	}
	ev.Recurrence = strings.TrimSpace(strings.ToLower(ev.Recurrence))
	if !calendarRecurrences[ev.Recurrence] {
		return fmt.Errorf("%w：日程重复只支持 daily/weekly/monthly（收到 %q）", ErrInvalidReminderInput, ev.Recurrence)
	}
	return nil
}

// createCalendarEvent 新建事件。startInput/endInput 是用户/模型给的
// 时间描述（相对时间可解析，见 reminder_time.go）；end 为空默认
// 开始后 1 小时（全天默认同一天）；remindBefore 为 nil 默认提前
// 15 分钟（全天默认当天 09:00 提醒，即提前量按开始日 00:00 算
// 不合适——全天事件 remindBefore 语义改为「开始日 09:00 提醒」，
// 见 reminder_engine 的 calendarRemindAt）。
func (s *Server) createCalendarEvent(title, notes, location, startInput, endInput string, allDay bool, remindBefore *int, recurrence string) (CalendarEvent, error) {
	now := s.reminderClock()
	start, err := parseReminderTime(startInput, now)
	if err != nil {
		return CalendarEvent{}, err
	}
	end := start.Add(time.Hour)
	if allDay {
		end = start
	}
	if strings.TrimSpace(endInput) != "" {
		end, err = parseReminderTime(endInput, now)
		if err != nil {
			// 结束时间可能是「下午5点」这类裸时刻且早于开始的
			// 解析结果（顺延到了明天）——先按原样报错更误导，
			// 这里直接透传解析错误即可。
			return CalendarEvent{}, err
		}
	}
	remind := 15
	if remindBefore != nil {
		remind = *remindBefore
	}
	ev := CalendarEvent{
		ID: newPersonalID("cal"), Title: title, Notes: strings.TrimSpace(notes),
		Location: strings.TrimSpace(location),
		StartAt:  formatReminderTime(start), EndAt: formatReminderTime(end),
		AllDay: allDay, RemindBeforeMinutes: remind, Recurrence: recurrence,
		CreatedAt: formatReminderTime(now), UpdatedAt: formatReminderTime(now),
	}
	if err := validateCalendarEvent(&ev); err != nil {
		return CalendarEvent{}, err
	}
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.calendarRepoLocked()
	if err != nil {
		return CalendarEvent{}, err
	}
	if err := repo.UpsertCalendarEvent(ev); err != nil {
		return CalendarEvent{}, fmt.Errorf("保存日程失败: %w", err)
	}
	return ev, nil
}

// updateCalendarEvent 按 id 更新：patch 里非空字段覆盖（时间字段
// 是时间描述，先解析再落库）；remindBefore 非 nil 时覆盖。
// 改了开始时间/重复规则则清空已提醒标记，重新按新时间提醒。
func (s *Server) updateCalendarEvent(id string, patch CalendarEvent, remindBefore *int) (CalendarEvent, error) {
	now := s.reminderClock()
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.calendarRepoLocked()
	if err != nil {
		return CalendarEvent{}, err
	}
	cur, err := repo.GetCalendarEvent(id)
	if err != nil {
		return CalendarEvent{}, err
	}
	if cur == nil {
		return CalendarEvent{}, ErrPersonalNotFound
	}
	next := *cur
	if strings.TrimSpace(patch.Title) != "" {
		next.Title = patch.Title
	}
	if patch.Notes != "" {
		next.Notes = patch.Notes
	}
	if patch.Location != "" {
		next.Location = patch.Location
	}
	scheduleChanged := false
	if strings.TrimSpace(patch.StartAt) != "" {
		t, err := parseReminderTime(patch.StartAt, now)
		if err != nil {
			return CalendarEvent{}, err
		}
		next.StartAt = formatReminderTime(t)
		scheduleChanged = true
	}
	if strings.TrimSpace(patch.EndAt) != "" {
		t, err := parseReminderTime(patch.EndAt, now)
		if err != nil {
			return CalendarEvent{}, err
		}
		next.EndAt = formatReminderTime(t)
		scheduleChanged = true
	}
	if patch.Recurrence != "" {
		next.Recurrence = patch.Recurrence
		scheduleChanged = true
	}
	if remindBefore != nil {
		next.RemindBeforeMinutes = *remindBefore
	}
	if scheduleChanged {
		next.LastRemindedFor = ""
	}
	next.UpdatedAt = formatReminderTime(now)
	if err := validateCalendarEvent(&next); err != nil {
		return CalendarEvent{}, err
	}
	if err := repo.UpsertCalendarEvent(next); err != nil {
		return CalendarEvent{}, fmt.Errorf("保存日程失败: %w", err)
	}
	return next, nil
}

func (s *Server) deleteCalendarEvent(id string) (bool, error) {
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	repo, err := s.calendarRepoLocked()
	if err != nil {
		return false, err
	}
	return repo.DeleteCalendarEvent(id)
}

// calendarOccurrences 把一条事件在 [from,to) 窗口内展开成场次
// （周期事件逐场生成，单次事件至多一场）。场次的 StartAt/EndAt
// 是该场起止，其余字段同原事件。
func calendarOccurrences(ev CalendarEvent, from, to time.Time) []CalendarEvent {
	start, okS := parseStoredReminderTime(ev.StartAt)
	end, okE := parseStoredReminderTime(ev.EndAt)
	if !okS || !okE {
		return nil
	}
	dur := end.Sub(start)
	if ev.AllDay {
		dur = end.Sub(start) + 24*time.Hour // 结束日含当天
	}
	advance := func(t time.Time, n int) time.Time {
		switch ev.Recurrence {
		case "daily":
			return t.AddDate(0, 0, n)
		case "weekly":
			return t.AddDate(0, 0, 7*n)
		case "monthly":
			// 月末钳制：1月31日月度事件在 2 月落到 28/29 日，
			// 不漂移到 3 月（AddDate 的溢出语义不合日历直觉）。
			y, m, d := t.Date()
			total := int(m) - 1 + n
			ny, nm := y+total/12, time.Month(total%12+1)
			last := time.Date(ny, nm+1, 0, 0, 0, 0, 0, t.Location()).Day()
			if d > last {
				d = last
			}
			return time.Date(ny, nm, d, t.Hour(), t.Minute(), 0, 0, t.Location())
		}
		return t
	}
	var out []CalendarEvent
	for n := 0; n < 1000; n++ {
		occStart := advance(start, n)
		if !occStart.Before(to) {
			break
		}
		occEnd := occStart.Add(dur)
		if occEnd.After(from) {
			occ := ev
			occ.StartAt = formatReminderTime(occStart)
			occ.EndAt = formatReminderTime(occEnd)
			out = append(out, occ)
		}
		if ev.Recurrence == "" {
			break
		}
		// 长周期旧事件快进：场次远在窗口之前时大步跳（仍逐场
		// 校验上限 1000，足够覆盖 daily 一年窗口）。
		if occEnd.Before(from.Add(-48*time.Hour)) && ev.Recurrence == "daily" {
			skip := int(from.Sub(occStart).Hours() / 24)
			if skip > 1 {
				n += skip - 1
			}
		}
	}
	return out
}

// listCalendarEvents 列窗口内场次（按开始时间升序）。
func (s *Server) listCalendarEvents(from, to time.Time) ([]CalendarEvent, error) {
	s.personalMu.Lock()
	repo, err := s.calendarRepoLocked()
	if err != nil {
		s.personalMu.Unlock()
		return nil, err
	}
	all, err := repo.ListCalendarEvents()
	s.personalMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []CalendarEvent{}
	for _, ev := range all {
		out = append(out, calendarOccurrences(ev, from, to)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartAt < out[j].StartAt })
	return out, nil
}

// parseCalendarWindow 解析 list 窗口：空 from=今天 00:00，空 to=
// from+7 天；接受规范化日期/时间与「今天/明天」。
func (s *Server) parseCalendarWindow(fromInput, toInput string) (time.Time, time.Time, error) {
	now := s.reminderClock()
	dayStart := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	}
	parse := func(input string) (time.Time, bool) {
		switch strings.TrimSpace(input) {
		case "今天":
			return dayStart(now), true
		case "明天":
			return dayStart(now.AddDate(0, 0, 1)), true
		}
		return parseStoredReminderTime(input)
	}
	from := dayStart(now)
	if strings.TrimSpace(fromInput) != "" {
		t, ok := parse(fromInput)
		if !ok {
			return time.Time{}, time.Time{}, invalidTimeErr(fromInput, "窗口开始时间没看懂")
		}
		from = t
	}
	to := from.AddDate(0, 0, 7)
	if strings.TrimSpace(toInput) != "" {
		t, ok := parse(toInput)
		if !ok {
			return time.Time{}, time.Time{}, invalidTimeErr(toInput, "窗口结束时间没看懂")
		}
		to = t
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("%w：窗口结束必须晚于开始", ErrInvalidReminderInput)
	}
	if to.Sub(from) > 366*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("%w：一次最多查一年日程", ErrInvalidReminderInput)
	}
	return from, to, nil
}

// ---------------------------------------------------------------------------
// HTTP：/api/calendar/events
// ---------------------------------------------------------------------------

type calendarEventRequest struct {
	Title               string `json:"title"`
	Notes               string `json:"notes"`
	Location            string `json:"location"`
	StartAt             string `json:"start_at"`
	EndAt               string `json:"end_at"`
	AllDay              bool   `json:"all_day"`
	RemindBeforeMinutes *int   `json:"remind_before_minutes"`
	Recurrence          string `json:"recurrence"`
}

func writeCalendarErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidReminderInput):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, ErrPersonalNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "日程不存在"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

func (s *Server) handleCalendarEventsList(w http.ResponseWriter, r *http.Request) {
	from, to, err := s.parseCalendarWindow(r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		writeCalendarErr(w, err)
		return
	}
	events, err := s.listCalendarEvents(from, to)
	if err != nil {
		writeCalendarErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events": events, "from": formatReminderTime(from), "to": formatReminderTime(to),
	})
}

func (s *Server) handleCalendarEventsCreate(w http.ResponseWriter, r *http.Request) {
	var req calendarEventRequest
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	ev, err := s.createCalendarEvent(req.Title, req.Notes, req.Location, req.StartAt, req.EndAt,
		req.AllDay, req.RemindBeforeMinutes, req.Recurrence)
	if err != nil {
		writeCalendarErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": ev})
}

func (s *Server) handleCalendarEventsUpdate(w http.ResponseWriter, r *http.Request) {
	var req calendarEventRequest
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	ev, err := s.updateCalendarEvent(strings.TrimSpace(r.PathValue("id")), CalendarEvent{
		Title: req.Title, Notes: req.Notes, Location: req.Location,
		StartAt: req.StartAt, EndAt: req.EndAt, Recurrence: req.Recurrence,
	}, req.RemindBeforeMinutes)
	if err != nil {
		writeCalendarErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": ev})
}

func (s *Server) handleCalendarEventsDelete(w http.ResponseWriter, r *http.Request) {
	found, err := s.deleteCalendarEvent(strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		writeCalendarErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": found, "id": r.PathValue("id")})
}

// ---------------------------------------------------------------------------
// 工具：manage_calendar
// ---------------------------------------------------------------------------

type calendarTool struct{ srv *Server }

func (t *calendarTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category: tool.CategoryWrite, ReadOnly: false, SideEffect: true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *calendarTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "manage_calendar",
		Description: "本地日历：记录有明确起止时间的日程（开会、航班、生日、预约），开始前自动提前提醒（系统通知+铃铛+桌宠）。" +
			"与 manage_todo 的边界：某段时间发生的事用日历；要做完的事（可勾完成）用待办。" +
			"本地日历 100% 本地、不与云端同步；用户要连 iCloud/飞书/Nextcloud 等云端日历（CalDAV）时，引导他去设置→扩展/MCP 启用「个人日历同步 (CalDAV / ICS MCP)」预设，不要把云端日程抄进本地表冒充同步。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type": "string", "enum": []string{"create", "list", "update", "delete"},
					"description": "create 新建日程，list 查日程（默认未来 7 天），update 改日程，delete 删除",
				},
				"title":    map[string]any{"type": "string", "description": "日程标题（create 必填）"},
				"notes":    map[string]any{"type": "string", "description": "补充备注"},
				"location": map[string]any{"type": "string", "description": "地点"},
				"start_at": map[string]any{
					"type":        "string",
					"description": "开始时间，可写相对/口语说法：明天下午3点、周五 15:00、30分钟后、2026-12-31 15:00（create 必填）",
				},
				"end_at": map[string]any{
					"type":        "string",
					"description": "结束时间（同上格式）；不填默认开始后 1 小时",
				},
				"all_day": map[string]any{"type": "boolean", "description": "全天日程（如生日）"},
				"remind_before_minutes": map[string]any{
					"type":        "integer",
					"description": "提前多少分钟提醒：默认 15，0=开始时，-1=不提醒",
				},
				"recurrence": map[string]any{
					"type": "string", "enum": []string{"", "daily", "weekly", "monthly"},
					"description": "重复规则：每天/每周/每月，空=单次",
				},
				"from": map[string]any{"type": "string", "description": "list 窗口开始（日期或 今天/明天，默认今天）"},
				"to":   map[string]any{"type": "string", "description": "list 窗口结束（默认开始后 7 天）"},
				"id":   map[string]any{"type": "string", "description": "日程 ID（update/delete 必填）"},
			},
			"required": []string{"action"},
		},
	}
}

func (t *calendarTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action              string `json:"action"`
		Title               string `json:"title"`
		Notes               string `json:"notes"`
		Location            string `json:"location"`
		StartAt             string `json:"start_at"`
		EndAt               string `json:"end_at"`
		AllDay              bool   `json:"all_day"`
		RemindBeforeMinutes *int   `json:"remind_before_minutes"`
		Recurrence          string `json:"recurrence"`
		From                string `json:"from"`
		To                  string `json:"to"`
		ID                  string `json:"id"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	switch args.Action {
	case "create":
		ev, err := t.srv.createCalendarEvent(args.Title, args.Notes, args.Location,
			args.StartAt, args.EndAt, args.AllDay, args.RemindBeforeMinutes, args.Recurrence)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(ev)
		return "已创建日程：" + string(b), nil
	case "list":
		from, to, err := t.srv.parseCalendarWindow(args.From, args.To)
		if err != nil {
			return "", err
		}
		events, err := t.srv.listCalendarEvents(from, to)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(events)
		return string(b), nil
	case "update":
		if strings.TrimSpace(args.ID) == "" {
			return "", errors.New("id 不能为空")
		}
		ev, err := t.srv.updateCalendarEvent(args.ID, CalendarEvent{
			Title: args.Title, Notes: args.Notes, Location: args.Location,
			StartAt: args.StartAt, EndAt: args.EndAt, Recurrence: args.Recurrence,
		}, args.RemindBeforeMinutes)
		if errors.Is(err, ErrPersonalNotFound) {
			return "", fmt.Errorf("未找到日程: %s", args.ID)
		}
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(ev)
		return "已更新日程：" + string(b), nil
	case "delete":
		if strings.TrimSpace(args.ID) == "" {
			return "", errors.New("id 不能为空")
		}
		found, err := t.srv.deleteCalendarEvent(args.ID)
		if err != nil {
			return "", err
		}
		if !found {
			return "", fmt.Errorf("未找到日程: %s", args.ID)
		}
		return "已删除日程 " + args.ID, nil
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}
