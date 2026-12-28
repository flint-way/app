package server

// 自然语言定时任务解析：「每天9点总结GitHub动态」→ schedule + prompt。
//
// 有模型配置时走模型解析（completer，JSON 输出，schedule 经 core
// scheduler.ParseSchedule 校验）；无模型或模型解析失败时降级为本地规则
// 解析，并在 ParseNote 里明示降级原因，前端据此展示「规则解析」徽标。
// 规则解析覆盖：每天/工作日/每周X/每月N号 + 时刻、每N分钟/小时、
// 每小时、今天/明天/今晚 + 时刻（一次性）、N分钟/小时后（一次性）、
// 显式日期时间。中文数字（一~十、两）与 9点半/晚上8点 等口语时刻可识别。

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flint-way/core/scheduler"
)

// NLParseResult 自然语言解析结果（预览与建任务共用）。
type NLParseResult struct {
	Name        string     `json:"name"`
	Schedule    string     `json:"schedule,omitempty"` // cron / @every；一次性为空
	OnceAt      *time.Time `json:"once_at,omitempty"`
	Prompt      string     `json:"prompt"`
	ParseSource string     `json:"parse_source"` // model | rule
	ParseNote   string     `json:"parse_note,omitempty"`
	Human       string     `json:"human"` // 人类可读的触发描述
}

var cnDigits = map[rune]int{
	'零': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
	'五': 5, '六': 6, '七': 7, '八': 8, '九': 9, '十': 10,
}

// parseCNNumber 解析阿拉伯数字或简单中文数字（0~59，含「十五」「二十」「二十五」）。
func parseCNNumber(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	runes := []rune(s)
	if len(runes) == 1 {
		if v, ok := cnDigits[runes[0]]; ok {
			return v, true
		}
		return 0, false
	}
	// 十X / X十 / X十Y
	tenIdx := -1
	for i, r := range runes {
		if r == '十' {
			tenIdx = i
			break
		}
	}
	if tenIdx < 0 {
		return 0, false
	}
	tens := 1
	if tenIdx > 0 {
		v, ok := cnDigits[runes[tenIdx-1]]
		if !ok || tenIdx != 1 {
			return 0, false
		}
		tens = v
	}
	ones := 0
	if tenIdx+1 < len(runes) {
		if tenIdx+2 != len(runes) {
			return 0, false
		}
		v, ok := cnDigits[runes[tenIdx+1]]
		if !ok {
			return 0, false
		}
		ones = v
	}
	return tens*10 + ones, true
}

const numPat = `([0-9]{1,2}|[零一二两三四五六七八九十]{1,3})`

var (
	reEveryInterval = regexp.MustCompile(`每\s*` + numPat + `\s*(分钟|分|小时|个小时)`)
	reEveryHalfHour = regexp.MustCompile(`每半(个)?小时`)
	reEveryHour     = regexp.MustCompile(`每(个)?小时`)
	reAfterDur      = regexp.MustCompile(numPat + `\s*(分钟|分|小时|个小时)后`)
	reExplicitDT    = regexp.MustCompile(`(\d{4})[-/](\d{1,2})[-/](\d{1,2})[日\s]+(\d{1,2})[:：](\d{2})`)
	reClockColon    = regexp.MustCompile(`(\d{1,2})[:：](\d{2})`)
	reClockDian     = regexp.MustCompile(numPat + `\s*点\s*(半|` + numPat + `\s*分?)?`)
	reWeekly        = regexp.MustCompile(`每(周|星期|礼拜)([一二三四五六日天])`)
	reMonthly       = regexp.MustCompile(`每月\s*` + numPat + `\s*[号日]`)
	reWorkday       = regexp.MustCompile(`(每个)?工作日|周一到周五|星期一到星期五`)
	reDaily         = regexp.MustCompile(`每天|每日|天天`)
	reTomorrow      = regexp.MustCompile(`明天|明日`)
	reToday         = regexp.MustCompile(`今天|今日|今晚|今早|今晨`)
)

// clockHit 一次时刻命中：时/分 + 原文片段（用于从 prompt 里剥离）。
type clockHit struct {
	hour, min int
	span      string
}

// findClock 在文本里找第一个时刻（HH:MM 或 N点[半|M分]），结合
// 上午/下午/晚上/今晚 等时段词修正 12 小时制。
func findClock(text string) (clockHit, bool) {
	hour, min := -1, 0
	span := ""
	if m := reClockColon.FindStringSubmatch(text); m != nil {
		hour, _ = strconv.Atoi(m[1])
		min, _ = strconv.Atoi(m[2])
		span = m[0]
	} else if m := reClockDian.FindStringSubmatch(text); m != nil {
		h, ok := parseCNNumber(m[1])
		if !ok {
			return clockHit{}, false
		}
		hour = h
		span = m[0]
		if m[2] == "半" {
			min = 30
		} else if m[3] != "" {
			if v, ok := parseCNNumber(m[3]); ok {
				min = v
			}
		}
	} else {
		return clockHit{}, false
	}
	if hour < 0 || hour > 23 || min < 0 || min > 59 {
		return clockHit{}, false
	}
	// 时段词修正：下午/晚上/今晚 + 1~11 点 → +12；中午 12 点保持；
	// 凌晨/早上/上午 12 点 → 0。
	switch {
	case containsAny(text, "下午", "晚上", "今晚", "傍晚", "夜里"):
		if hour >= 1 && hour <= 11 {
			hour += 12
		}
	case containsAny(text, "凌晨", "早上", "上午", "今早", "今晨"):
		if hour == 12 {
			hour = 0
		}
	case strings.Contains(text, "中午"):
		if hour >= 1 && hour <= 10 {
			hour += 12
		}
	}
	return clockHit{hour: hour, min: min, span: span}, true
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

var weekdayCN = map[string]int{"日": 0, "天": 0, "一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6}
var weekdayName = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// stripPhrases 从原文剥离调度短语，剩余即 prompt（再做口语清理）。
func stripPhrases(text string, spans ...string) string {
	out := text
	for _, sp := range spans {
		if sp != "" {
			out = strings.Replace(out, sp, " ", 1)
		}
	}
	for _, w := range []string{
		"每天", "每日", "天天", "每个工作日", "工作日", "周一到周五", "星期一到星期五",
		"明天", "明日", "今天", "今日", "今晚", "今早", "今晨",
		"上午", "下午", "晚上", "傍晚", "凌晨", "早上", "中午", "夜里",
		"请帮我", "帮我", "请", "提醒我", "记得", "自动",
	} {
		out = strings.ReplaceAll(out, w, " ")
	}
	out = strings.Trim(out, " \t，。,.、:：;；!！?？的了")
	out = strings.Join(strings.Fields(out), " ")
	return out
}

// parseNLRule 本地规则解析。now 注入便于单测。
func parseNLRule(text string, now time.Time) (NLParseResult, error) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return NLParseResult{}, fmt.Errorf("描述不能为空")
	}
	res := NLParseResult{ParseSource: "rule"}
	var spans []string

	finish := func(human string) (NLParseResult, error) {
		prompt := stripPhrases(raw, spans...)
		if prompt == "" {
			prompt = raw
		}
		res.Prompt = prompt
		res.Name = truncateRunes(prompt, 24)
		res.Human = human
		return res, nil
	}

	// 1) 间隔：每半小时 / 每N分钟|小时 / 每小时
	if m := reEveryHalfHour.FindString(raw); m != "" {
		res.Schedule = "@every 30m"
		spans = append(spans, m)
		return finish("每 30 分钟")
	}
	if m := reEveryInterval.FindStringSubmatch(raw); m != nil {
		n, ok := parseCNNumber(m[1])
		if ok && n > 0 {
			spans = append(spans, m[0])
			if strings.HasPrefix(m[2], "小时") || strings.HasPrefix(m[2], "个小时") {
				res.Schedule = fmt.Sprintf("@every %dh", n)
				return finish(fmt.Sprintf("每 %d 小时", n))
			}
			res.Schedule = fmt.Sprintf("@every %dm", n)
			return finish(fmt.Sprintf("每 %d 分钟", n))
		}
	}
	if m := reEveryHour.FindString(raw); m != "" {
		res.Schedule = "@hourly"
		spans = append(spans, m)
		return finish("每小时整点")
	}

	// 2) 一次性相对：N分钟/小时后
	if m := reAfterDur.FindStringSubmatch(raw); m != nil {
		if n, ok := parseCNNumber(m[1]); ok && n > 0 {
			d := time.Duration(n) * time.Minute
			if strings.Contains(m[2], "小时") {
				d = time.Duration(n) * time.Hour
			}
			at := now.Add(d)
			res.OnceAt = &at
			spans = append(spans, m[0])
			return finish("一次性 · " + at.Format("01-02 15:04"))
		}
	}

	// 3) 显式日期时间
	if m := reExplicitDT.FindStringSubmatch(raw); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		h, _ := strconv.Atoi(m[4])
		mi, _ := strconv.Atoi(m[5])
		at := time.Date(y, time.Month(mo), d, h, mi, 0, 0, now.Location())
		if !at.After(now) {
			return NLParseResult{}, fmt.Errorf("一次性时间 %s 已过去", at.Format("2006-01-02 15:04"))
		}
		res.OnceAt = &at
		spans = append(spans, m[0])
		return finish("一次性 · " + at.Format("2006-01-02 15:04"))
	}

	clock, hasClock := findClock(raw)
	if hasClock {
		spans = append(spans, clock.span)
	}
	hour, min := 9, 0 // 无时刻时默认 09:00（note 明示）
	if hasClock {
		hour, min = clock.hour, clock.min
	} else {
		res.ParseNote = "未识别到具体时刻，默认 09:00，可在创建前修改"
	}
	hm := fmt.Sprintf("%02d:%02d", hour, min)

	// 4) 每周X / 每月N号 / 工作日 / 每天
	if m := reWeekly.FindStringSubmatch(raw); m != nil {
		dow := weekdayCN[m[2]]
		res.Schedule = fmt.Sprintf("%d %d * * %d", min, hour, dow)
		spans = append(spans, m[0])
		return finish(fmt.Sprintf("每%s %s", weekdayName[dow], hm))
	}
	if m := reMonthly.FindStringSubmatch(raw); m != nil {
		if dom, ok := parseCNNumber(m[1]); ok && dom >= 1 && dom <= 28 {
			res.Schedule = fmt.Sprintf("%d %d %d * *", min, hour, dom)
			spans = append(spans, m[0])
			return finish(fmt.Sprintf("每月 %d 号 %s", dom, hm))
		}
	}
	if m := reWorkday.FindString(raw); m != "" {
		res.Schedule = fmt.Sprintf("%d %d * * 1-5", min, hour)
		spans = append(spans, m)
		return finish("工作日 " + hm)
	}
	if reDaily.MatchString(raw) {
		res.Schedule = fmt.Sprintf("%d %d * * *", min, hour)
		return finish("每天 " + hm)
	}

	// 5) 一次性：今天/明天/今晚 + 时刻（无日期词但有时刻 → 下一个该时刻）
	if hasClock || reTomorrow.MatchString(raw) || reToday.MatchString(raw) {
		day := time.Date(now.Year(), now.Month(), now.Day(), hour, min, 0, 0, now.Location())
		switch {
		case reTomorrow.MatchString(raw):
			day = day.AddDate(0, 0, 1)
		case reToday.MatchString(raw):
			if !day.After(now) {
				return NLParseResult{}, fmt.Errorf("今天 %s 已过去，换个时间或说「明天」", hm)
			}
		default:
			if !day.After(now) {
				day = day.AddDate(0, 0, 1)
			}
		}
		res.OnceAt = &day
		return finish("一次性 · " + day.Format("01-02 15:04"))
	}

	return NLParseResult{}, fmt.Errorf("没听懂触发时机，试试「每天9点…」「每30分钟…」「明天10点…」")
}

// parseNLModel 模型解析：要求输出严格 JSON，schedule/once_at 二选一。
func (s *Server) parseNLModel(ctx context.Context, text string, now time.Time) (NLParseResult, error) {
	comp := s.completer()
	if comp == nil || !comp.Configured() {
		return NLParseResult{}, fmt.Errorf("未配置模型")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := comp.Complete(ctx,
		"你是定时任务解析器。把用户的一句话解析为 JSON，只输出 JSON，不要解释。"+
			"字段：name（≤20字任务名）、schedule（5段cron或@every 30m/@hourly，周期任务填）、"+
			"once_at（RFC3339，一次性任务填）、prompt（去掉时间短语后要执行的事）。"+
			"schedule 与 once_at 恰好填一个。当前时间："+now.Format(time.RFC3339),
		text)
	if err != nil {
		return NLParseResult{}, err
	}
	// 容忍模型包一层代码块/前后缀。
	start, end := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		return NLParseResult{}, fmt.Errorf("模型未返回 JSON")
	}
	var doc struct {
		Name     string `json:"name"`
		Schedule string `json:"schedule"`
		OnceAt   string `json:"once_at"`
		Prompt   string `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(out[start:end+1]), &doc); err != nil {
		return NLParseResult{}, fmt.Errorf("模型 JSON 解析失败: %w", err)
	}
	res := NLParseResult{
		Name:        strings.TrimSpace(doc.Name),
		Prompt:      strings.TrimSpace(doc.Prompt),
		ParseSource: "model",
	}
	if res.Prompt == "" {
		return NLParseResult{}, fmt.Errorf("模型未给出 prompt")
	}
	if sched := strings.TrimSpace(doc.Schedule); sched != "" {
		if _, err := scheduler.ParseSchedule(sched); err != nil {
			return NLParseResult{}, fmt.Errorf("模型 schedule 无效: %w", err)
		}
		res.Schedule = sched
		res.Human = "周期 · " + sched
	} else if doc.OnceAt != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(doc.OnceAt))
		if err != nil {
			return NLParseResult{}, fmt.Errorf("模型 once_at 无效: %w", err)
		}
		if !at.After(now) {
			return NLParseResult{}, fmt.Errorf("模型给出的一次性时间已过去")
		}
		res.OnceAt = &at
		res.Human = "一次性 · " + at.Format("01-02 15:04")
	} else {
		return NLParseResult{}, fmt.Errorf("模型未给出触发时机")
	}
	if res.Name == "" {
		res.Name = truncateRunes(res.Prompt, 24)
	}
	return res, nil
}

// parseNL 有模型走模型，失败/无模型降级规则解析并在 note 明示。
func (s *Server) parseNL(ctx context.Context, text string) (NLParseResult, error) {
	now := time.Now()
	if comp := s.completer(); comp != nil && comp.Configured() {
		if res, err := s.parseNLModel(ctx, text, now); err == nil {
			return res, nil
		} else if res, rerr := parseNLRule(text, now); rerr == nil {
			res.ParseNote = joinNote(res.ParseNote, "模型解析失败（"+truncateRunes(err.Error(), 60)+"），已降级规则解析")
			return res, nil
		} else {
			return NLParseResult{}, rerr
		}
	}
	res, err := parseNLRule(text, now)
	if err == nil {
		res.ParseNote = joinNote(res.ParseNote, "未配置模型，使用本地规则解析")
	}
	return res, err
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

// onceCron 把一次性时刻编码为 core scheduler 可执行的 cron（到点后由
// 运行钩子自动停用，见 recordAutomationScheduleRun）。
func onceCron(at time.Time) string {
	return fmt.Sprintf("%d %d %d %d *", at.Minute(), at.Hour(), at.Day(), int(at.Month()))
}

// humanSchedule 把 cron/@every 转人类可读（列表展示，尽力而为）。
func humanSchedule(sched string, onceAt *time.Time) string {
	if onceAt != nil {
		return "一次性 · " + onceAt.Format("01-02 15:04")
	}
	s := strings.TrimSpace(sched)
	switch {
	case s == "@hourly":
		return "每小时整点"
	case strings.HasPrefix(s, "@every "):
		return "每 " + strings.TrimPrefix(s, "@every ")
	}
	f := strings.Fields(s)
	if len(f) == 5 {
		hm := ""
		if h, err1 := strconv.Atoi(f[1]); err1 == nil {
			if m, err2 := strconv.Atoi(f[0]); err2 == nil {
				hm = fmt.Sprintf(" %02d:%02d", h, m)
			}
		}
		switch {
		case f[2] == "*" && f[3] == "*" && f[4] == "*":
			return "每天" + hm
		case f[4] == "1-5":
			return "工作日" + hm
		case len(f[4]) == 1 && f[4][0] >= '0' && f[4][0] <= '6':
			return "每" + weekdayName[f[4][0]-'0'] + hm
		case f[2] != "*" && f[4] == "*":
			return "每月 " + f[2] + " 号" + hm
		}
	}
	return s
}
