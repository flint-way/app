package server

// 提醒/日程时间解析与校验（P1 提醒体验闭环）。
//
// 背景：manage_todo 的 due_at 以前是自由文本，原样落库、从不解析，
// 「30分钟后提醒我」建出来的待办永远不会到点触发。本文件把用户/
// 模型给的时间描述统一解析成规范化本地时间 "2006-01-02 15:04"
// 再落库，解析不了或已过去时返回人话错误（绝不静默存一个永远
// 不响的提醒）。
//
// 支持的说法（本地时区）：
//   - 相对：30分钟后 / 2小时后 / 3天后 / 半小时后 / 一刻钟后 /
//     in 30 minutes / 30m / 2h / +45m
//   - 日期词：今天 / 明天 / 后天 / 大后天，可带时刻（明天下午3点半）
//   - 星期：周五 / 星期五 / 本周五 / 下周一，可带时刻
//   - 时刻：15:04 / 下午3点 / 晚上8点20分 / 中午12点（裸时刻已
//     过则顺延到明天——「3点提醒我」在 3 点之后说指明天 3 点）
//   - 绝对：2026-12-31 15:00 / 2026/12/31 / 12月31日 / 12-31 15:00 /
//     RFC3339（带时区则换算到本地）
//   - 只有日期：默认当天 09:00
//
// 校验：带明确日期且已过去 -> 报错；超过 5 年 -> 报错（多半是
// 打错年份）；解析不了 -> 报错并给出可接受的例子。

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidReminderInput 时间/周期等用户输入不合法（handler 据此回 400）。
var ErrInvalidReminderInput = errors.New("提醒参数不合法")

// reminderTimeLayout 落库规范化格式（与既有 due_at/created_at 同口径）。
const reminderTimeLayout = "2006-01-02 15:04"

func formatReminderTime(t time.Time) string {
	return t.Format(reminderTimeLayout)
}

// parseStoredReminderTime 解析已落库的规范化时间（及历史自由文本里
// 恰好可解析的绝对格式）；解析不了返回 ok=false，调用方跳过该条
// （历史脏数据不响也不报错，编辑时会被重新校验）。
func parseStoredReminderTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{reminderTimeLayout, "2006-01-02 15:04:05", time.RFC3339, "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

var (
	reReminderRelativeCN = regexp.MustCompile(`^([0-9]+|[一二两三四五六七八九十]+)\s*(分钟|分|小时|钟头|天|日)后$`)
	reReminderRelativeEN = regexp.MustCompile(`^(?:in\s+|\+)?\s*([0-9]+)\s*(m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days)$`)
	reReminderAbsDate    = regexp.MustCompile(`^(\d{4})[-/](\d{1,2})[-/](\d{1,2})(?:[ T](.+))?$`)
	reReminderMonthDay   = regexp.MustCompile(`^(?:(\d{1,2})月(\d{1,2})[日号]|(\d{1,2})-(\d{1,2}))(?:\s*(.+))?$`)
	reReminderClockColon = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?::\d{2})?$`)
	reReminderClockCN    = regexp.MustCompile(`^(\d{1,2}|[一二两三四五六七八九十]+)点(?:(半)|(\d{1,2}|[一二两三四五六七八九十]+)分?)?$`)
)

var reminderCNNumerals = map[rune]int{
	'一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5,
	'六': 6, '七': 7, '八': 8, '九': 9, '十': 10,
}

// parseReminderCNNumber 解析阿拉伯数字或简单中文数字（一~九十九）。
func parseReminderCNNumber(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	runes := []rune(s)
	switch len(runes) {
	case 1:
		n, ok := reminderCNNumerals[runes[0]]
		return n, ok
	case 2: // 十X / X十
		if runes[0] == '十' {
			if n, ok := reminderCNNumerals[runes[1]]; ok {
				return 10 + n, true
			}
		}
		if runes[1] == '十' {
			if n, ok := reminderCNNumerals[runes[0]]; ok {
				return n * 10, true
			}
		}
	case 3: // X十Y
		if runes[1] == '十' {
			a, okA := reminderCNNumerals[runes[0]]
			b, okB := reminderCNNumerals[runes[2]]
			if okA && okB {
				return a*10 + b, true
			}
		}
	}
	return 0, false
}

// dayPeriods 时段词 -> 小时调整。返回调整后的小时与是否命中。
func applyReminderDayPeriod(period string, hour int) (int, bool) {
	switch period {
	case "凌晨", "早上", "上午", "清晨", "早晨":
		if hour == 12 {
			return 0, true
		}
		return hour, true
	case "中午":
		if hour < 11 {
			return hour + 12, true
		}
		return hour, true
	case "下午", "傍晚":
		if hour < 12 {
			return hour + 12, true
		}
		return hour, true
	case "晚上", "夜里", "夜晚":
		if hour == 12 {
			return 0, true // 晚上12点 = 午夜（次日 0 点由日期进位处理需调用方注意，见 parseReminderClockPart）
		}
		if hour < 12 {
			return hour + 12, true
		}
		return hour, true
	}
	return hour, false
}

var reminderDayPeriodWords = []string{"凌晨", "清晨", "早晨", "早上", "上午", "中午", "下午", "傍晚", "晚上", "夜里", "夜晚"}

// parseReminderClockPart 解析时刻部分（可带时段词）：15:04 / 下午3点半 /
// 晚上8点20分。返回时、分与是否解析成功。晚上12点按 24 点返回，
// 由调用方用 time.Date 归一化进位到次日。
func parseReminderClockPart(s string) (hour, minute int, ok bool) {
	s = strings.TrimSpace(s)
	period := ""
	for _, w := range reminderDayPeriodWords {
		if strings.HasPrefix(s, w) {
			period = w
			s = strings.TrimSpace(strings.TrimPrefix(s, w))
			break
		}
	}
	if m := reReminderClockColon.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		if h > 24 || mi > 59 {
			return 0, 0, false
		}
		if period != "" {
			h, _ = applyReminderDayPeriod(period, h)
			if period == "晚上" && h == 0 {
				h = 24
			}
		}
		return h, mi, true
	}
	if m := reReminderClockCN.FindStringSubmatch(s); m != nil {
		h, okH := parseReminderCNNumber(m[1])
		if !okH || h > 24 {
			return 0, 0, false
		}
		mi := 0
		if m[2] == "半" {
			mi = 30
		} else if m[3] != "" {
			v, okM := parseReminderCNNumber(m[3])
			if !okM || v > 59 {
				return 0, 0, false
			}
			mi = v
		}
		if period != "" {
			h, _ = applyReminderDayPeriod(period, h)
			if (period == "晚上" || period == "夜里" || period == "夜晚") && h == 0 {
				h = 24
			}
		}
		return h, mi, true
	}
	return 0, 0, false
}

func invalidTimeErr(input, why string) error {
	return fmt.Errorf("%w：%s（收到的是「%s」）。可以这样写：30分钟后、明天下午3点、周五 15:00、2026-12-31 15:00",
		ErrInvalidReminderInput, why, input)
}

// parseReminderTime 把时间描述解析为本地时间并校验（见文件头）。
// now 由调用方注入（测试可控时钟）。
func parseReminderTime(input string, now time.Time) (time.Time, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return time.Time{}, invalidTimeErr(input, "时间不能为空")
	}
	s := strings.Join(strings.Fields(raw), " ")
	loc := now.Location()
	validate := func(t time.Time, explicitDate bool) (time.Time, error) {
		if t.After(now.AddDate(5, 0, 0)) {
			return time.Time{}, invalidTimeErr(raw, "时间太远了（超过 5 年），是不是年份写错了")
		}
		if explicitDate && !t.After(now) {
			return time.Time{}, invalidTimeErr(raw, "这个时间已经过去了")
		}
		return t, nil
	}

	// 相对时间。
	if s == "半小时后" || s == "半个小时后" {
		return now.Add(30 * time.Minute), nil
	}
	if s == "一刻钟后" {
		return now.Add(15 * time.Minute), nil
	}
	if m := reReminderRelativeCN.FindStringSubmatch(s); m != nil {
		n, ok := parseReminderCNNumber(m[1])
		if !ok || n <= 0 {
			return time.Time{}, invalidTimeErr(raw, "相对时间数值不合法")
		}
		switch m[2] {
		case "分钟", "分":
			return validate(now.Add(time.Duration(n)*time.Minute), false)
		case "小时", "钟头":
			return validate(now.Add(time.Duration(n)*time.Hour), false)
		case "天", "日":
			return validate(now.AddDate(0, 0, n), false)
		}
	}
	if m := reReminderRelativeEN.FindStringSubmatch(strings.ToLower(s)); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n <= 0 {
			return time.Time{}, invalidTimeErr(raw, "相对时间数值不合法")
		}
		switch m[2][0] {
		case 'm':
			return validate(now.Add(time.Duration(n)*time.Minute), false)
		case 'h':
			return validate(now.Add(time.Duration(n)*time.Hour), false)
		case 'd':
			return validate(now.AddDate(0, 0, n), false)
		}
	}

	// RFC3339（带时区）。
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return validate(t.In(loc), true)
	}

	// 日期词 + 可选时刻。
	dayWords := []struct {
		word string
		days int
	}{{"大后天", 3}, {"后天", 2}, {"明天", 1}, {"今天", 0}, {"今晚", 0}}
	for _, dw := range dayWords {
		if !strings.HasPrefix(s, dw.word) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(s, dw.word))
		base := time.Date(now.Year(), now.Month(), now.Day()+dw.days, 9, 0, 0, 0, loc)
		if dw.word == "今晚" && rest == "" {
			base = time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc)
		}
		if rest == "" {
			// 「今天」默认 09:00 已过则报错让用户补时刻，不擅自顺延。
			return validate(base, true)
		}
		h, mi, ok := parseReminderClockPart(rest)
		if !ok {
			return time.Time{}, invalidTimeErr(raw, "时刻没看懂")
		}
		t := time.Date(base.Year(), base.Month(), base.Day(), h, mi, 0, 0, loc)
		return validate(t, true)
	}

	// 星期词 + 可选时刻。
	if t, handled, err := parseWeekdayTime(s, now); handled {
		if err != nil {
			return time.Time{}, err
		}
		return validate(t, true)
	}

	// 绝对日期 + 可选时刻。
	if m := reReminderAbsDate.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		h, mi := 9, 0
		if strings.TrimSpace(m[4]) != "" {
			ch, cm, ok := parseReminderClockPart(m[4])
			if !ok {
				return time.Time{}, invalidTimeErr(raw, "时刻没看懂")
			}
			h, mi = ch, cm
		}
		t := time.Date(y, time.Month(mo), d, h, mi, 0, 0, loc)
		if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
			return time.Time{}, invalidTimeErr(raw, "日期不合法")
		}
		return validate(t, true)
	}
	if m := reReminderMonthDay.FindStringSubmatch(s); m != nil {
		moStr, dStr := m[1], m[2]
		if moStr == "" {
			moStr, dStr = m[3], m[4]
		}
		mo, _ := strconv.Atoi(moStr)
		d, _ := strconv.Atoi(dStr)
		h, mi := 9, 0
		if strings.TrimSpace(m[5]) != "" {
			ch, cm, ok := parseReminderClockPart(m[5])
			if !ok {
				return time.Time{}, invalidTimeErr(raw, "时刻没看懂")
			}
			h, mi = ch, cm
		}
		t := time.Date(now.Year(), time.Month(mo), d, h, mi, 0, 0, loc)
		if int(t.Month()) != mo || t.Day() != d {
			return time.Time{}, invalidTimeErr(raw, "日期不合法")
		}
		if !t.After(now) {
			// 「1月5日」在今年已过时多半指明年，顺延一年而非报错。
			t = t.AddDate(1, 0, 0)
		}
		return validate(t, false)
	}

	// 裸时刻：今天该时刻，已过顺延明天。
	if h, mi, ok := parseReminderClockPart(s); ok {
		t := time.Date(now.Year(), now.Month(), now.Day(), h, mi, 0, 0, loc)
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return validate(t, false)
	}

	return time.Time{}, invalidTimeErr(raw, "没看懂这个时间")
}

var reminderWeekdayNames = map[string]time.Weekday{
	"一": time.Monday, "二": time.Tuesday, "三": time.Wednesday,
	"四": time.Thursday, "五": time.Friday, "六": time.Saturday,
	"日": time.Sunday, "天": time.Sunday,
}

var reReminderWeekday = regexp.MustCompile(`^(?:(本周|这周|下周|下星期)|(?:周|星期))([一二三四五六日天])\s*(.*)$`)

// parseWeekdayTime 解析「周五 / 本周五下午3点 / 下周一 9:00」。
// 裸「周X」取最近的未来该星期（今天且时刻未过算今天）；
// 「本周X」若已过则报错（用户明确说了本周）；「下周X」取下个
// 自然周（周一起算）的该星期。
func parseWeekdayTime(s string, now time.Time) (time.Time, bool, error) {
	m := reReminderWeekday.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false, nil
	}
	prefix, wdName, rest := m[1], m[2], strings.TrimSpace(m[3])
	target := reminderWeekdayNames[wdName]
	h, mi := 9, 0
	if rest != "" {
		ch, cm, ok := parseReminderClockPart(rest)
		if !ok {
			return time.Time{}, true, invalidTimeErr(s, "时刻没看懂")
		}
		h, mi = ch, cm
	}
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), h, mi, 0, 0, loc)
	diff := (int(target) - int(now.Weekday()) + 7) % 7
	switch prefix {
	case "下周", "下星期":
		// 距下周一的天数 + 目标星期在周内的偏移。
		toNextMonday := (8 - int(now.Weekday())) % 7
		if toNextMonday == 0 {
			toNextMonday = 7
		}
		offset := (int(target) + 6) % 7 // 周一=0 … 周日=6
		return today.AddDate(0, 0, toNextMonday+offset), true, nil
	case "本周", "这周":
		// 本周该星期（周一起算）可能已过，交 validate 报错。
		mondayOffset := (int(now.Weekday()) + 6) % 7
		targetOffset := (int(target) + 6) % 7
		return today.AddDate(0, 0, targetOffset-mondayOffset), true, nil
	default:
		t := today.AddDate(0, 0, diff)
		if !t.After(now) {
			t = t.AddDate(0, 0, 7)
		}
		return t, true, nil
	}
}

// normalizeReminderInput 把用户/模型给的时间描述规范化为落库
// 字符串；空输入返回空（无提醒）。now 注入便于测试。
func normalizeReminderInput(input string, now time.Time) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", nil
	}
	t, err := parseReminderTime(input, now)
	if err != nil {
		return "", err
	}
	return formatReminderTime(t), nil
}
