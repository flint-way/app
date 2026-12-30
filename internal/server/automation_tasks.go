package server

// 自动化任务中枢（feat/automation）：统一任务模型 + 历史 + 配方 + CRUD。
//
// 设计：不另起炉灶——
//   - 定时任务镜像进 core scheduler（s.sched），到点由既有 runner 执行
//     （agent 带当前会话记忆后台跑），铃铛 notice + 桌宠气泡 +
//     proactive task_done 门控投递（toast/对话流）全部复用既有链路；
//     本文件只在 runner 上挂两个钩子：direct 输出（无模型配方）与
//     历史记录/一次性停用。
//   - 事件任务（文件 watch / 剪贴板 / 应用启动）见 automation_watch.go，
//     触发后走同一套 runAutomationTask 投递，并先过免打扰门控与冷却。
//   - 旧 /api/schedules 任务在列表里合并展示（source=legacy），其
//     暂停/删除/立即运行仍走旧端点，行为不变。
//   - 晨报：既有 proactive 晨报 cron 不动；配方「每日晨报」是可选的
//     显式任务（direct 输出，不依赖模型），两者同时开启会各投递一份，
//     UI 已注明。
//
// 持久化：配置目录 flintway/automation_tasks.json（任务+历史，历史上限
// 200 条）。平台差异：文件 watch 用轮询快照（Win/Mac 一致，无 fsnotify
// 依赖）；剪贴板依赖既有 watcher（宿主注入读函数，web 模式无宿主时
// 剪贴板任务不会触发，UI 明示）。

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flint-way/core/scheduler"
)

// AutomationTask 统一自动化任务。
type AutomationTask struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"` // nl | recipe | manual | legacy
	Kind   string `json:"kind"`   // schedule | file | clipboard | app_start
	Prompt string `json:"prompt"`
	// schedule 类
	Schedule string     `json:"schedule,omitempty"`
	OnceAt   *time.Time `json:"once_at,omitempty"`
	// file 类
	WatchDir    string `json:"watch_dir,omitempty"`
	DebounceSec int    `json:"debounce_sec,omitempty"`
	// clipboard 类：命中的内容类型（url|code|error|json|english|text），空=全部
	ClipboardKinds []string `json:"clipboard_kinds,omitempty"`
	CooldownSec    int      `json:"cooldown_sec,omitempty"`
	// 配方/direct
	RecipeID   string `json:"recipe_id,omitempty"`
	DirectKind string `json:"direct_kind,omitempty"` // morning_brief | downloads_digest
	ParseNote  string `json:"parse_note,omitempty"`

	Enabled   bool      `json:"enabled"`
	Legacy    bool      `json:"legacy,omitempty"`
	Human     string    `json:"human"`
	NextRunAt time.Time `json:"next_run_at,omitempty"`
	LastRunAt time.Time `json:"last_run_at,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AutomationRun 一次运行历史。
type AutomationRun struct {
	ID         string    `json:"id"`
	TaskID     string    `json:"task_id"`
	TaskName   string    `json:"task_name"`
	Trigger    string    `json:"trigger"` // schedule | manual | file | clipboard | app_start
	Status     string    `json:"status"`  // ok | error | suppressed
	Summary    string    `json:"summary"`
	Output     string    `json:"output,omitempty"`
	SessionID  string    `json:"session_id,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
}

// AutomationRecipe 预置配方模板（一键启用生成可编辑任务）。
type AutomationRecipe struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Kind          string `json:"kind"`
	Human         string `json:"human"`
	NeedsModel    bool   `json:"needs_model"`
	EnabledTaskID string `json:"enabled_task_id,omitempty"`
}

func automationRecipes() []AutomationRecipe {
	return []AutomationRecipe{
		{ID: "morning-brief", Name: "每日晨报", Kind: "schedule", Human: "每天 09:00",
			Description: "待办、记忆审核与健康摘要（本地聚合，无需模型）。与既有主动晨报相互独立，同时开启会各收到一份。"},
		{ID: "downloads-digest", Name: "下载文件夹整理建议", Kind: "schedule", Human: "每天 18:00",
			Description: "扫描 ~/Downloads 按类型统计并给出归档建议，只建议不移动文件（无需模型）。"},
		{ID: "clipboard-summary", Name: "剪贴板摘要", Kind: "clipboard", Human: "复制链接/代码时",
			Description: "复制链接或代码片段时自动摘要要点（5 分钟冷却防打扰）。", NeedsModel: true},
		{ID: "github-daily", Name: "每日 GitHub 动态", Kind: "schedule", Human: "每天 09:00",
			Description: "汇总你关注仓库的提交、PR 与 Issue 动态。", NeedsModel: true},
	}
}

// recipeTask 把配方实例化为任务（启用即生成，之后可编辑）。
func recipeTask(recipeID string) (AutomationTask, bool) {
	base := AutomationTask{Source: "recipe", RecipeID: recipeID, Enabled: true}
	switch recipeID {
	case "morning-brief":
		base.Name, base.Kind, base.Schedule = "每日晨报", "schedule", "0 9 * * *"
		base.DirectKind = "morning_brief"
		base.Prompt = "生成今日晨报：待办、记忆审核与健康摘要。"
	case "downloads-digest":
		base.Name, base.Kind, base.Schedule = "下载文件夹整理建议", "schedule", "0 18 * * *"
		base.DirectKind = "downloads_digest"
		base.Prompt = "扫描下载文件夹，按类型统计并给出整理建议（只建议，不移动文件）。"
	case "clipboard-summary":
		base.Name, base.Kind = "剪贴板摘要", "clipboard"
		base.ClipboardKinds = []string{"url", "code"}
		base.CooldownSec = 300
		base.Prompt = "请用简洁中文摘要以下剪贴板内容的核心要点（链接先抓取正文，代码说明用途与关键点）：\n{{content}}"
	case "github-daily":
		base.Name, base.Kind, base.Schedule = "每日 GitHub 动态", "schedule", "0 9 * * *"
		base.Prompt = "总结我关注的 GitHub 仓库近 24 小时动态：重要提交、PR、Issue 与 Release，按仓库分组、只列值得看的。"
	default:
		return AutomationTask{}, false
	}
	return base, true
}

const automationMaxRuns = 200

type automationStore struct {
	mu     sync.Mutex
	loaded bool
	tasks  []AutomationTask
	runs   []AutomationRun // 新 -> 旧
	// 事件运行态（不持久化）
	lastEventRun map[string]time.Time
	lastClipHash string
	watchers     map[string]*fileWatcherState
	// manualRunning 「立即运行」in-flight 集合：防连点/并发重复触发同一任务。
	manualRunning map[string]bool
}

// tryAcquireManualRun 抢占任务的手动运行槽；已在跑返回 nil,false。
// 成功时返回释放函数，运行结束必须调用。
func (s *Server) tryAcquireManualRun(id string) (func(), bool) {
	st := s.automation()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.manualRunning == nil {
		st.manualRunning = map[string]bool{}
	}
	if st.manualRunning[id] {
		return nil, false
	}
	st.manualRunning[id] = true
	return func() {
		st.mu.Lock()
		delete(st.manualRunning, id)
		st.mu.Unlock()
	}, true
}

func (s *Server) automation() *automationStore {
	s.automationMu.Lock()
	defer s.automationMu.Unlock()
	if s.automationStore == nil {
		s.automationStore = &automationStore{
			lastEventRun: map[string]time.Time{},
			watchers:     map[string]*fileWatcherState{},
		}
	}
	return s.automationStore
}

func (s *Server) automationTasksPath() string {
	if s.automationPath != "" {
		return s.automationPath
	}
	return filepath.Join(s.resolveAutomationDir(), "automation_tasks.json")
}

// loadAutomationTasksLocked 懒加载（调用方持有 store.mu）。
func (s *Server) loadAutomationTasksLocked(st *automationStore) {
	if st.loaded {
		return
	}
	st.loaded = true
	var doc struct {
		Tasks []AutomationTask `json:"tasks"`
		Runs  []AutomationRun  `json:"runs"`
	}
	if s.loadJSONFile(s.automationTasksPath(), &doc) {
		st.tasks, st.runs = doc.Tasks, doc.Runs
	}
	if st.tasks == nil {
		st.tasks = []AutomationTask{}
	}
	if st.runs == nil {
		st.runs = []AutomationRun{}
	}
}

func (s *Server) saveAutomationTasksLocked(st *automationStore) error {
	return s.writeJSONAtomically(s.automationTasksPath(), map[string]any{
		"tasks": st.tasks,
		"runs":  st.runs,
	})
}

func newAutomationID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "auto_" + hex.EncodeToString(b[:])
}

// startAutomation 启动时：加载任务、把定时任务镜像进 core scheduler、
// 过期一次性任务补跑、启动文件 watch 轮询与应用启动触发。
// 在 New() 里于 initScheduler/startProactiveCore 之后调用。
func (s *Server) startAutomation() {
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	tasks := append([]AutomationTask(nil), st.tasks...)
	st.mu.Unlock()

	var overdue []AutomationTask
	now := time.Now()
	for _, t := range tasks {
		if t.Kind == "schedule" {
			s.syncScheduleTask(t)
			if t.Enabled && t.OnceAt != nil && !t.OnceAt.After(now) {
				overdue = append(overdue, t)
			}
		}
	}
	s.automationCtx, s.automationStop = context.WithCancel(context.Background())
	go s.fileWatchLoop(s.automationCtx)
	go func() {
		// 应用启动触发 + 过期一次性补跑：稍等宿主/模型就绪，仍过门控。
		select {
		case <-s.automationCtx.Done():
			return
		case <-time.After(s.automationBootDelay()):
		}
		for _, t := range overdue {
			s.runAutomationTaskAsync(t, "schedule", "")
		}
		s.fireAppStartTasks()
	}()
}

func (s *Server) automationBootDelay() time.Duration {
	if s.automationBootDelayOverride > 0 {
		return s.automationBootDelayOverride
	}
	return 20 * time.Second
}

func (s *Server) stopAutomation() {
	if s.automationStop != nil {
		s.automationStop()
		s.automationStop = nil
	}
}

// syncScheduleTask 把定时类任务镜像进 core scheduler（同 ID 覆盖）。
func (s *Server) syncScheduleTask(t AutomationTask) {
	if s.sched == nil || t.Kind != "schedule" {
		return
	}
	expr := t.Schedule
	if t.OnceAt != nil {
		expr = onceCron(*t.OnceAt)
	}
	if expr == "" {
		return
	}
	err := s.sched.Add(scheduler.JobSpec{
		ID:       t.ID,
		Name:     t.Name,
		Schedule: expr,
		Prompt:   t.Prompt,
		Enabled:  t.Enabled,
		Metadata: map[string]string{"automation_id": t.ID, "source": t.Source},
	})
	if err != nil {
		slog.Warn("自动化任务同步到调度器失败", "id", t.ID, "err", err)
		return
	}
	s.saveSchedules()
}

func (s *Server) unsyncScheduleTask(id string) {
	if s.sched != nil && s.sched.Remove(id) {
		s.saveSchedules()
	}
}

// getAutomationTask 按 ID 查任务快照。
func (s *Server) getAutomationTask(id string) (AutomationTask, bool) {
	st := s.automation()
	st.mu.Lock()
	defer st.mu.Unlock()
	s.loadAutomationTasksLocked(st)
	for _, t := range st.tasks {
		if t.ID == id {
			return t, true
		}
	}
	return AutomationTask{}, false
}

// upsertAutomationTask 校验并保存任务（新建或编辑），同步调度器。
func (s *Server) upsertAutomationTask(t AutomationTask) (AutomationTask, error) {
	t.Name = strings.TrimSpace(t.Name)
	t.Prompt = strings.TrimSpace(t.Prompt)
	if t.Prompt == "" {
		return t, fmt.Errorf("任务提示词 prompt 不能为空")
	}
	switch t.Kind {
	case "schedule":
		if t.OnceAt != nil {
			if !t.OnceAt.After(time.Now()) {
				return t, fmt.Errorf("一次性时间已过去")
			}
			t.Schedule = ""
		} else {
			if _, err := scheduler.ParseSchedule(t.Schedule); err != nil {
				return t, err
			}
		}
	case "file":
		t.WatchDir = expandHome(strings.TrimSpace(t.WatchDir))
		if t.WatchDir == "" {
			return t, fmt.Errorf("文件触发需要指定目录 watch_dir")
		}
		if info, err := os.Stat(t.WatchDir); err != nil || !info.IsDir() {
			return t, fmt.Errorf("watch 目录不存在: %s", t.WatchDir)
		}
		if t.DebounceSec <= 0 {
			t.DebounceSec = 10
		}
	case "clipboard":
		if t.CooldownSec <= 0 {
			t.CooldownSec = 300
		}
	case "app_start":
	default:
		return t, fmt.Errorf("未知任务类型: %s", t.Kind)
	}
	if t.Name == "" {
		t.Name = truncateRunes(t.Prompt, 24)
	}
	if t.Source == "" {
		t.Source = "manual"
	}
	now := time.Now()
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	if t.ID == "" {
		t.ID = newAutomationID()
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	found := false
	for i := range st.tasks {
		if st.tasks[i].ID == t.ID {
			t.CreatedAt = st.tasks[i].CreatedAt
			t.LastRunAt = st.tasks[i].LastRunAt
			st.tasks[i] = t
			found = true
			break
		}
	}
	if !found {
		if t.CreatedAt.IsZero() {
			t.CreatedAt = now
		}
		st.tasks = append(st.tasks, t)
	}
	s.saveAutomationTasksLocked(st)
	st.mu.Unlock()

	if t.Kind == "schedule" {
		s.syncScheduleTask(t)
	} else {
		s.unsyncScheduleTask(t.ID)
	}
	if t.Kind == "clipboard" && t.Enabled {
		s.ensureClipboardWatcherEnabled()
	}
	s.emitAutomationUpdate()
	return s.decorateTask(t), nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	return p
}

// ensureClipboardWatcherEnabled 启用剪贴板任务时打开既有剪贴板感知开关
// （watcher 本体由宿主注入读函数；web 模式无宿主则不会触发）。
func (s *Server) ensureClipboardWatcherEnabled() {
	s.autoMu.Lock()
	s.loadAutomationLocked()
	if !s.clipEnabled {
		s.clipEnabled = true
		s.saveArchiveRulesLocked()
	}
	s.autoMu.Unlock()
}

// decorateTask 补 Human/NextRunAt 展示字段。
func (s *Server) decorateTask(t AutomationTask) AutomationTask {
	switch t.Kind {
	case "schedule":
		t.Human = humanSchedule(t.Schedule, t.OnceAt)
		if s.sched != nil {
			if job, ok := s.sched.Get(t.ID); ok {
				t.NextRunAt = job.NextRunAt
				if t.LastRunAt.IsZero() {
					t.LastRunAt = job.LastRunAt
				}
			}
		}
	case "file":
		t.Human = "文件变化 · " + t.WatchDir
	case "clipboard":
		kinds := "全部内容"
		if len(t.ClipboardKinds) > 0 {
			kinds = strings.Join(t.ClipboardKinds, "/")
		}
		t.Human = "剪贴板变化 · " + kinds
	case "app_start":
		t.Human = "应用启动时"
	}
	return t
}

// listAutomationTasks 全部任务：自动化任务 + 旧 schedules（legacy 标记）。
func (s *Server) listAutomationTasks() []AutomationTask {
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	tasks := append([]AutomationTask(nil), st.tasks...)
	st.mu.Unlock()

	owned := map[string]bool{}
	out := make([]AutomationTask, 0, len(tasks))
	for _, t := range tasks {
		owned[t.ID] = true
		out = append(out, s.decorateTask(t))
	}
	if s.sched != nil {
		for _, job := range s.sched.List() {
			if owned[job.ID] {
				continue
			}
			legacy := AutomationTask{
				ID: job.ID, Name: job.Name, Source: "legacy", Kind: "schedule",
				Prompt: job.Prompt, Schedule: job.Schedule, Enabled: job.Enabled,
				Legacy: true, NextRunAt: job.NextRunAt, LastRunAt: job.LastRunAt,
			}
			out = append(out, s.decorateTask(legacy))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Enabled != out[j].Enabled {
			return out[i].Enabled
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (s *Server) emitAutomationUpdate() {
	s.emitWailsEvent("automation:update", map[string]any{"at": time.Now().UnixMilli()})
}

// recordRun 写一条历史并广播。
func (s *Server) recordRun(run AutomationRun) {
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	if run.ID == "" {
		run.ID = "run_" + newAutomationID()[5:]
	}
	st.runs = append([]AutomationRun{run}, st.runs...)
	if len(st.runs) > automationMaxRuns {
		st.runs = st.runs[:automationMaxRuns]
	}
	for i := range st.tasks {
		if st.tasks[i].ID == run.TaskID {
			st.tasks[i].LastRunAt = run.StartedAt
		}
	}
	s.saveAutomationTasksLocked(st)
	st.mu.Unlock()
	s.emitAutomationUpdate()
}

// automationDirectOutput 定时 runner 钩子：direct 配方（晨报/下载建议）
// 本地聚合输出，无需模型。返回 (输出, 是否 direct)。
func (s *Server) automationDirectOutput(job scheduler.JobSpec) (string, bool) {
	if job.Metadata == nil || job.Metadata["automation_id"] == "" {
		return "", false
	}
	t, ok := s.getAutomationTask(job.ID)
	if !ok || t.DirectKind == "" {
		return "", false
	}
	out, err := s.runDirectKind(t)
	if err != nil {
		return "（本地聚合失败：" + err.Error() + "）", true
	}
	return out, true
}

func (s *Server) runDirectKind(t AutomationTask) (string, error) {
	switch t.DirectKind {
	case "morning_brief":
		return morningBriefingBody(s.BuildMorningBriefing()), nil
	case "downloads_digest":
		dir := t.WatchDir
		if dir == "" {
			home, _ := os.UserHomeDir()
			dir = filepath.Join(home, "Downloads")
		}
		return downloadsDigest(dir)
	}
	return "", fmt.Errorf("未知 direct 类型: %s", t.DirectKind)
}

// recordAutomationScheduleRun 定时 runner 完成钩子：写历史；一次性任务
// 跑完自动停用（cron 编码的一次性靠此收尾）。
func (s *Server) recordAutomationScheduleRun(job scheduler.JobSpec, out string, runErr error, started time.Time) {
	if job.Metadata == nil || job.Metadata["automation_id"] == "" {
		return
	}
	t, ok := s.getAutomationTask(job.ID)
	if !ok {
		return
	}
	status, summary := "ok", truncateRunes(strings.TrimSpace(out), 160)
	if runErr != nil {
		status, summary = "error", runErr.Error()
	}
	sessionID := ""
	if s.agent != nil {
		sessionID = s.agent.CurrentSessionID()
	}
	s.recordRun(AutomationRun{
		TaskID: t.ID, TaskName: t.Name, Trigger: "schedule", Status: status,
		Summary: summary, Output: out, SessionID: sessionID,
		StartedAt: started, FinishedAt: time.Now(),
	})
	if t.OnceAt != nil && t.Enabled {
		t.Enabled = false
		_, _ = s.upsertAutomationTaskKeepOnce(t)
	}
}

// upsertAutomationTaskKeepOnce 停用一次性任务时绕过「时间已过去」校验。
func (s *Server) upsertAutomationTaskKeepOnce(t AutomationTask) (AutomationTask, error) {
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	for i := range st.tasks {
		if st.tasks[i].ID == t.ID {
			st.tasks[i].Enabled = t.Enabled
			st.tasks[i].UpdatedAt = time.Now()
			t = st.tasks[i]
		}
	}
	s.saveAutomationTasksLocked(st)
	st.mu.Unlock()
	s.syncScheduleTask(t)
	s.emitAutomationUpdate()
	return t, nil
}

// runAutomationTaskAsync 后台执行（事件/手动/补跑）。
func (s *Server) runAutomationTaskAsync(t AutomationTask, trigger, eventContext string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		_ = s.runAutomationTask(ctx, t, trigger, eventContext)
	}()
}

// runAutomationTask 事件/手动执行：门控（事件触发且免打扰 → suppressed
// 只记历史不打扰）→ 冷却 → direct 或 agent 带记忆运行 → 铃铛 notice +
// 桌宠气泡 + proactive task_done 门控投递（toast + 对话流）→ 历史。
// 定时类手动运行走 core scheduler RunNow（复用既有 runner 全链路），
// 不进这里（见 handleAutomationTaskRun）。
func (s *Server) runAutomationTask(ctx context.Context, t AutomationTask, trigger, eventContext string) error {
	started := time.Now()
	isEvent := trigger == "file" || trigger == "clipboard" || trigger == "app_start"
	if isEvent && s.IsQuietNow() {
		s.recordRun(AutomationRun{
			TaskID: t.ID, TaskName: t.Name, Trigger: trigger, Status: "suppressed",
			Summary:   "处于免打扰时段，已跳过本次触发（未打扰）",
			StartedAt: started, FinishedAt: time.Now(),
		})
		return nil
	}
	if isEvent && t.CooldownSec > 0 {
		st := s.automation()
		st.mu.Lock()
		last := st.lastEventRun[t.ID]
		if !last.IsZero() && started.Sub(last) < time.Duration(t.CooldownSec)*time.Second {
			st.mu.Unlock()
			s.recordRun(AutomationRun{
				TaskID: t.ID, TaskName: t.Name, Trigger: trigger, Status: "suppressed",
				Summary:   fmt.Sprintf("冷却期内（%d 秒），已跳过本次触发", t.CooldownSec),
				StartedAt: started, FinishedAt: time.Now(),
			})
			return nil
		}
		st.lastEventRun[t.ID] = started
		st.mu.Unlock()
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// 定向取消：token 已结束返回 false 不误杀；排队中只取消自己
	// ctx，interruptRun 校验 active runID 后才硬中断。
	runID := fmt.Sprintf("automation_%s_%d", t.ID, started.UnixNano())
	tok := &runToken{id: runID}
	runCtx = withRunID(runCtx, runID)
	unregister := s.registerBellRun(BellRunning{
		ID:    runID,
		Title: truncateRunes(t.Name, 60),
		Kind:  "schedule",
	}, func() bool {
		if tok.done.Load() {
			return false
		}
		cancel()
		s.interruptRun(runID, "铃铛取消自动化任务")
		return true
	})
	defer func() {
		tok.finish()
		unregister()
	}()

	prompt := t.Prompt
	if strings.Contains(prompt, "{{content}}") {
		prompt = strings.ReplaceAll(prompt, "{{content}}", eventContext)
	} else if strings.TrimSpace(eventContext) != "" {
		prompt = prompt + "\n\n触发上下文：\n" + eventContext
	}

	var out string
	var runErr error
	switch {
	case t.DirectKind != "":
		out, runErr = s.runDirectKind(t)
	case s.agent == nil:
		runErr = errors.New("agent 未初始化（未配置模型时仅 direct 配方可运行）")
	default:
		out, runErr = s.runAgent(runCtx, prompt, func() (string, error) { return s.agent.Run(runCtx, prompt) })
	}

	sessionID := ""
	if s.agent != nil {
		sessionID = s.agent.CurrentSessionID()
	}
	summary := truncateRunes(strings.TrimSpace(out), 160)
	if runErr != nil {
		summary = runErr.Error()
	}
	status := "ok"
	if runErr != nil {
		status = "error"
	}
	s.recordRun(AutomationRun{
		TaskID: t.ID, TaskName: t.Name, Trigger: trigger, Status: status,
		Summary: summary, Output: out, SessionID: sessionID,
		StartedAt: started, FinishedAt: time.Now(),
	})
	if t.OnceAt != nil && t.Enabled {
		t.Enabled = false
		_, _ = s.upsertAutomationTaskKeepOnce(t)
	}
	// 投递：与定时 runner 同款（铃铛 + 桌宠 + 门控 toast/对话流）。
	if runErr == nil {
		n := s.addNoticeOpts(noticeOptions{Kind: "schedule_done", Title: "自动化完成：" + t.Name, Body: summary})
		if s.deliverPetNoticeBubble("celebrating", "自动化完成："+truncateRunes(t.Name, 30), "", "schedule", n.ID) {
			s.SchedulePetIdleReset(4 * time.Second)
		}
		s.triggerProactiveTaskDone("automation:"+t.ID+":"+fmt.Sprint(started.Unix()),
			"自动化完成："+t.Name+"。"+summary, nil)
	} else {
		n := s.addNoticeOpts(noticeOptions{Kind: "schedule_failed", Title: "自动化失败：" + t.Name, Body: summary})
		if s.deliverPetNoticeBubble("confused", "自动化失败："+truncateRunes(t.Name, 30), "", "schedule", n.ID) {
			s.SchedulePetIdleReset(4 * time.Second)
		}
		s.triggerProactiveTaskDone("automation:"+t.ID+":"+fmt.Sprint(started.Unix()),
			"自动化失败："+t.Name, runErr)
	}
	return runErr
}

// ---------------------------------------------------------------------------
// HTTP
// ---------------------------------------------------------------------------

func (s *Server) registerAutomationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/automation/tasks", s.handleAutomationTasksList)
	mux.HandleFunc("POST /api/automation/tasks", s.handleAutomationTaskUpsert)
	mux.HandleFunc("POST /api/automation/parse", s.handleAutomationParse)
	mux.HandleFunc("POST /api/automation/tasks/nl", s.handleAutomationTaskNL)
	mux.HandleFunc("PUT /api/automation/tasks/{id}", s.handleAutomationTaskUpsert)
	mux.HandleFunc("DELETE /api/automation/tasks/{id}", s.handleAutomationTaskDelete)
	mux.HandleFunc("POST /api/automation/tasks/{id}/toggle", s.handleAutomationTaskToggle)
	mux.HandleFunc("POST /api/automation/tasks/{id}/run", s.handleAutomationTaskRun)
	mux.HandleFunc("GET /api/automation/runs", s.handleAutomationRunsList)
	mux.HandleFunc("POST /api/automation/recipes/{id}/enable", s.handleAutomationRecipeEnable)
}

func (s *Server) handleAutomationTasksList(w http.ResponseWriter, r *http.Request) {
	tasks := s.listAutomationTasks()
	recipes := automationRecipes()
	for i := range recipes {
		for _, t := range tasks {
			if t.RecipeID == recipes[i].ID {
				recipes[i].EnabledTaskID = t.ID
			}
		}
	}
	comp := s.completer()
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":            tasks,
		"recipes":          recipes,
		"model_configured": comp != nil && comp.Configured(),
	})
}

func (s *Server) handleAutomationTaskUpsert(w http.ResponseWriter, r *http.Request) {
	var req AutomationTask
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if id := strings.TrimSpace(r.PathValue("id")); id != "" {
		req.ID = id
		if existing, ok := s.getAutomationTask(id); ok {
			// 编辑时保留来源/配方/direct 标记（前端不回传也不丢）。
			if req.Source == "" {
				req.Source = existing.Source
			}
			if req.RecipeID == "" {
				req.RecipeID = existing.RecipeID
			}
			if req.DirectKind == "" {
				req.DirectKind = existing.DirectKind
			}
		}
	}
	saved, err := s.upsertAutomationTask(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": saved})
}

func (s *Server) handleAutomationParse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	res, err := s.parseNL(r.Context(), req.Text)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "parsed": res})
}

// handleAutomationTaskNL 一句话建任务：解析（可带前端确认后的覆盖字段）。
func (s *Server) handleAutomationTaskNL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text     string     `json:"text"`
		Name     string     `json:"name"`
		Schedule string     `json:"schedule"`
		OnceAt   *time.Time `json:"once_at"`
		Prompt   string     `json:"prompt"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	parsed, err := s.parseNL(r.Context(), req.Text)
	if err != nil && req.Prompt == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	t := AutomationTask{
		Source: "nl", Kind: "schedule", Enabled: true,
		Name: parsed.Name, Schedule: parsed.Schedule, OnceAt: parsed.OnceAt,
		Prompt: parsed.Prompt, ParseNote: parsed.ParseNote,
	}
	if parsed.ParseSource == "rule" && t.ParseNote == "" {
		t.ParseNote = "规则解析"
	}
	if req.Name != "" {
		t.Name = req.Name
	}
	if req.Prompt != "" {
		t.Prompt = req.Prompt
	}
	if req.Schedule != "" {
		t.Schedule, t.OnceAt = req.Schedule, nil
	}
	if req.OnceAt != nil {
		t.OnceAt, t.Schedule = req.OnceAt, ""
	}
	saved, err := s.upsertAutomationTask(t)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": saved, "parsed": parsed})
}

func (s *Server) handleAutomationTaskDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	found := false
	kept := st.tasks[:0]
	for _, t := range st.tasks {
		if t.ID == id {
			found = true
			continue
		}
		kept = append(kept, t)
	}
	st.tasks = kept
	if found {
		s.saveAutomationTasksLocked(st)
	}
	st.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该自动化任务（旧定时任务请走 /api/schedules）"})
		return
	}
	s.unsyncScheduleTask(id)
	s.emitAutomationUpdate()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleAutomationTaskToggle(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, ok := s.getAutomationTask(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该自动化任务"})
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if r.Body != nil {
		_ = readJSONBody(r, &req)
	}
	next := !t.Enabled
	if req.Enabled != nil {
		next = *req.Enabled
	}
	t.Enabled = next
	// 一次性任务重新启用且时间已过：顺延到明天同一时刻，避免建不起来。
	if next && t.OnceAt != nil && !t.OnceAt.After(time.Now()) {
		at := t.OnceAt.AddDate(0, 0, 1)
		for !at.After(time.Now()) {
			at = at.AddDate(0, 0, 1)
		}
		t.OnceAt = &at
	}
	saved, err := s.upsertAutomationTask(t)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": saved})
}

func (s *Server) handleAutomationTaskRun(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, ok := s.getAutomationTask(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该自动化任务"})
		return
	}
	release, acquired := s.tryAcquireManualRun(id)
	if !acquired {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "该任务正在运行中，请等本轮结束后再立即运行"})
		return
	}
	if t.Kind == "schedule" && s.sched != nil {
		// 复用 core scheduler runner 全链路（铃铛/桌宠/门控/历史钩子）。
		go func() {
			defer release()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			_, _ = s.sched.RunNow(ctx, id)
		}()
	} else {
		go func() {
			defer release()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			_ = s.runAutomationTask(ctx, t, "manual", "")
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "started": true})
}

func (s *Server) handleAutomationRunsList(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	runs := make([]AutomationRun, 0, len(st.runs))
	for _, run := range st.runs {
		if taskID == "" || run.TaskID == taskID {
			runs = append(runs, run)
		}
	}
	st.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleAutomationRecipeEnable(w http.ResponseWriter, r *http.Request) {
	recipeID := strings.TrimSpace(r.PathValue("id"))
	// 幂等：已启用过返回已有任务（可编辑，不重复建）。
	for _, t := range s.listAutomationTasks() {
		if t.RecipeID == recipeID {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": t, "existing": true})
			return
		}
	}
	t, ok := recipeTask(recipeID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该配方"})
		return
	}
	saved, err := s.upsertAutomationTask(t)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": saved})
}
