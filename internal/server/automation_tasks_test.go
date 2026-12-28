package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flint-way/core/scheduler"
)

func newAutomationTestServer(t *testing.T) *Server {
	t.Helper()
	srv := New(nil, "web")
	tmp := t.TempDir()
	srv.appStatePath = filepath.Join(tmp, "app_state.json")
	srv.schedPath = filepath.Join(tmp, "schedules.json")
	srv.automationDir = tmp
	srv.automationPath = filepath.Join(tmp, "automation_tasks.json")
	srv.automationStore = nil // 丢弃 New 时按默认路径加载的状态
	srv.petStatePath = filepath.Join(tmp, "pet_state.json")
	srv.bellPath = filepath.Join(tmp, "bell_notices.json")
	srv.personalDir = tmp
	t.Cleanup(srv.Close)
	return srv
}

func waitForRuns(t *testing.T, srv *Server, taskID string, n int) []AutomationRun {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := srv.automation()
		st.mu.Lock()
		srv.loadAutomationTasksLocked(st)
		var runs []AutomationRun
		for _, r := range st.runs {
			if taskID == "" || r.TaskID == taskID {
				runs = append(runs, r)
			}
		}
		st.mu.Unlock()
		if len(runs) >= n {
			return runs
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待任务 %s 历史 %d 条超时", taskID, n)
	return nil
}

func TestParseNLRule(t *testing.T) {
	now := time.Date(2026, 12, 28, 8, 0, 0, 0, time.Local) // 周一
	cases := []struct {
		text     string
		schedule string
		once     string // 期望 OnceAt 格式化，空=周期
		promptIn string
	}{
		{"每天9点总结GitHub动态", "0 9 * * *", "", "总结GitHub动态"},
		{"每天晚上八点半提醒我复盘", "30 20 * * *", "", "复盘"},
		{"工作日早上9:30整理待办", "30 9 * * 1-5", "", "整理待办"},
		{"每周一10点写周报", "0 10 * * 1", "", "写周报"},
		{"每月1号9点汇总账单", "0 9 1 * *", "", "汇总账单"},
		{"每30分钟检查一次构建状态", "@every 30m", "", "检查一次构建状态"},
		{"每两小时巡检服务", "@every 2h", "", "巡检服务"},
		{"每半小时喝水提醒", "@every 30m", "", "喝水"},
		{"每小时汇报进度", "@hourly", "", "汇报进度"},
		{"明天10点准备会议材料", "", "2026-12-29 10:00", "准备会议材料"},
		{"今晚8点整理笔记", "", "2026-12-28 20:00", "整理笔记"},
		{"30分钟后提醒我开会", "", "2026-12-28 08:30", "开会"},
		{"2小时后检查部署结果", "", "2026-12-28 10:00", "检查部署结果"},
		{"2026-12-30 14:00 发布版本", "", "2026-12-30 14:00", "发布版本"},
		{"每天整理下载文件夹", "0 9 * * *", "", "整理下载文件夹"},
	}
	for _, c := range cases {
		res, err := parseNLRule(c.text, now)
		if err != nil {
			t.Errorf("%q 解析失败: %v", c.text, err)
			continue
		}
		if res.Schedule != c.schedule {
			t.Errorf("%q schedule=%q 期望 %q", c.text, res.Schedule, c.schedule)
		}
		if c.once == "" && res.OnceAt != nil {
			t.Errorf("%q 不应是一次性: %v", c.text, res.OnceAt)
		}
		if c.once != "" {
			if res.OnceAt == nil || res.OnceAt.Format("2006-01-02 15:04") != c.once {
				t.Errorf("%q once=%v 期望 %s", c.text, res.OnceAt, c.once)
			}
		}
		if !strings.Contains(res.Prompt, c.promptIn) {
			t.Errorf("%q prompt=%q 应含 %q", c.text, res.Prompt, c.promptIn)
		}
		if res.ParseSource != "rule" || res.Human == "" || res.Name == "" {
			t.Errorf("%q 元数据不全: %+v", c.text, res)
		}
	}
	if _, err := parseNLRule("随便聊聊", now); err == nil {
		t.Error("无触发时机应报错")
	}
	if _, err := parseNLRule("今天7点开会", now); err == nil {
		t.Error("今天已过去的时刻应报错")
	}
}

type fakeCompleter struct {
	out string
	err error
}

func (f fakeCompleter) Configured() bool { return true }
func (f fakeCompleter) Complete(context.Context, string, string) (string, error) {
	return f.out, f.err
}

func TestParseNLModelAndFallback(t *testing.T) {
	srv := newAutomationTestServer(t)

	// 模型解析成功
	srv.completerOverride = fakeCompleter{out: "```json\n{\"name\":\"GitHub动态\",\"schedule\":\"0 9 * * *\",\"prompt\":\"总结GitHub动态\"}\n```"}
	res, err := srv.parseNL(context.Background(), "每天9点总结GitHub动态")
	if err != nil || res.ParseSource != "model" || res.Schedule != "0 9 * * *" {
		t.Fatalf("模型解析: %+v err=%v", res, err)
	}

	// 模型失败 → 规则降级并明示
	srv.completerOverride = fakeCompleter{err: errors.New("boom")}
	res, err = srv.parseNL(context.Background(), "每天9点总结GitHub动态")
	if err != nil || res.ParseSource != "rule" || !strings.Contains(res.ParseNote, "降级") {
		t.Fatalf("降级解析: %+v err=%v", res, err)
	}

	// 模型给非法 schedule → 降级
	srv.completerOverride = fakeCompleter{out: `{"name":"x","schedule":"not cron","prompt":"做事"}`}
	res, err = srv.parseNL(context.Background(), "每30分钟做事")
	if err != nil || res.Schedule != "@every 30m" || res.ParseSource != "rule" {
		t.Fatalf("非法 schedule 降级: %+v err=%v", res, err)
	}

	// 无模型 → 规则 + 明示
	srv.completerOverride = nil
	res, err = srv.parseNL(context.Background(), "每天9点总结GitHub动态")
	if err != nil || !strings.Contains(res.ParseNote, "未配置模型") {
		t.Fatalf("无模型明示: %+v err=%v", res, err)
	}
}

func TestAutomationCRUDAndSchedulerSync(t *testing.T) {
	srv := newAutomationTestServer(t)
	h := srv.Handler()

	// NL 建任务（无模型规则解析）
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/automation/tasks/nl",
		bytes.NewBufferString(`{"text":"每天9点总结GitHub动态"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("NL 建任务 = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Task   AutomationTask `json:"task"`
		Parsed NLParseResult  `json:"parsed"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	task := created.Task
	if task.Source != "nl" || task.Schedule != "0 9 * * *" || task.Human != "每天 09:00" {
		t.Fatalf("NL 任务异常: %+v", task)
	}
	// 已镜像进 core scheduler
	job, ok := srv.sched.Get(task.ID)
	if !ok || job.Metadata["automation_id"] != task.ID || !job.Enabled {
		t.Fatalf("scheduler 镜像缺失: %+v ok=%v", job, ok)
	}

	// 旧 schedule 合并展示为 legacy
	_ = srv.sched.Add(scheduler.JobSpec{ID: "sch_legacy", Name: "旧任务", Schedule: "@hourly", Prompt: "巡检", Enabled: true})
	tasks := srv.listAutomationTasks()
	var legacy *AutomationTask
	for i := range tasks {
		if tasks[i].ID == "sch_legacy" {
			legacy = &tasks[i]
		}
	}
	if legacy == nil || !legacy.Legacy || legacy.Source != "legacy" {
		t.Fatalf("legacy 合并失败: %+v", tasks)
	}

	// 暂停 → scheduler 同步停用
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/automation/tasks/"+task.ID+"/toggle",
		bytes.NewBufferString(`{"enabled":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle = %d %s", rec.Code, rec.Body.String())
	}
	if job, _ := srv.sched.Get(task.ID); job.Enabled {
		t.Fatal("暂停未同步到 scheduler")
	}

	// 编辑 prompt/schedule
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/automation/tasks/"+task.ID,
		bytes.NewBufferString(`{"name":"改名","kind":"schedule","schedule":"0 10 * * *","prompt":"新提示","enabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("编辑 = %d %s", rec.Code, rec.Body.String())
	}
	if job, _ := srv.sched.Get(task.ID); job.Schedule != "0 10 * * *" || job.Prompt != "新提示" {
		t.Fatalf("编辑未同步: %+v", job)
	}
	if got, _ := srv.getAutomationTask(task.ID); got.Source != "nl" {
		t.Fatalf("编辑应保留来源: %+v", got)
	}

	// 删除 → scheduler 移除
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/automation/tasks/"+task.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("删除 = %d", rec.Code)
	}
	if _, ok := srv.sched.Get(task.ID); ok {
		t.Fatal("删除未同步到 scheduler")
	}

	// 校验：非法 cron / 不存在的 watch 目录
	if _, err := srv.upsertAutomationTask(AutomationTask{Kind: "schedule", Schedule: "bad", Prompt: "x"}); err == nil {
		t.Fatal("非法 cron 应报错")
	}
	if _, err := srv.upsertAutomationTask(AutomationTask{Kind: "file", WatchDir: "/no/such/dir/xyz", Prompt: "x"}); err == nil {
		t.Fatal("不存在的 watch 目录应报错")
	}
}

func TestAutomationRecipeDirectRunAndHistory(t *testing.T) {
	srv := newAutomationTestServer(t)
	h := srv.Handler()

	// 启用下载整理配方（幂等）
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/automation/recipes/downloads-digest/enable", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("启用配方 = %d %s", rec.Code, rec.Body.String())
		}
	}
	tasks := srv.listAutomationTasks()
	if len(tasks) != 1 || tasks[0].Source != "recipe" || tasks[0].DirectKind != "downloads_digest" {
		t.Fatalf("配方任务异常: %+v", tasks)
	}
	task := tasks[0]

	// 指向临时下载目录并放文件（编辑保留 direct 标记）
	dl := t.TempDir()
	_ = os.WriteFile(filepath.Join(dl, "a.pdf"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dl, "b.zip"), []byte("yy"), 0o644)
	task.WatchDir = dl
	if _, err := srv.upsertAutomationTask(task); err != nil {
		t.Fatal(err)
	}

	// 立即运行：无 agent 也能 direct 跑，历史 ok 且含分类建议
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/automation/tasks/"+task.ID+"/run", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("立即运行 = %d", rec.Code)
	}
	runs := waitForRuns(t, srv, task.ID, 1)
	if runs[0].Status != "ok" || !strings.Contains(runs[0].Output, "文档") || !strings.Contains(runs[0].Output, "压缩包") {
		t.Fatalf("direct 运行历史异常: %+v", runs[0])
	}
	// 铃铛 notice 已投递
	found := false
	for _, n := range srv.bellState().Notices {
		if strings.Contains(n.Title, "下载文件夹整理建议") {
			found = true
		}
	}
	if !found {
		t.Fatal("铃铛 notice 缺失")
	}
}

func TestAutomationOnceDisablesAfterRun(t *testing.T) {
	srv := newAutomationTestServer(t)
	at := time.Now().Add(time.Hour)
	task, err := srv.upsertAutomationTask(AutomationTask{
		Source: "nl", Kind: "schedule", OnceAt: &at, Prompt: "一次性事", Enabled: true,
		DirectKind: "morning_brief",
	})
	if err != nil {
		t.Fatal(err)
	}
	if job, ok := srv.sched.Get(task.ID); !ok || job.Schedule != onceCron(at) {
		t.Fatalf("一次性 cron 编码异常: %+v", job)
	}
	if _, err := srv.sched.RunNow(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := srv.getAutomationTask(task.ID)
	if got.Enabled {
		t.Fatal("一次性任务跑完应自动停用")
	}
	runs := waitForRuns(t, srv, task.ID, 1)
	if runs[0].Status != "ok" {
		t.Fatalf("一次性历史异常: %+v", runs[0])
	}
}

func TestDebouncer(t *testing.T) {
	d := &debouncer{quiet: 10 * time.Second}
	t0 := time.Now()
	d.feed([]string{"新增 a.txt"}, t0)
	if _, fire := d.due(t0.Add(5 * time.Second)); fire {
		t.Fatal("静默期未满不应触发")
	}
	d.feed([]string{"新增 b.txt", "新增 a.txt"}, t0.Add(6*time.Second)) // 去重 + 重置静默
	if _, fire := d.due(t0.Add(15 * time.Second)); fire {
		t.Fatal("新变化应重置静默期")
	}
	changes, fire := d.due(t0.Add(17 * time.Second))
	if !fire || len(changes) != 2 {
		t.Fatalf("防抖触发异常: %v %v", changes, fire)
	}
	if _, fire := d.due(t0.Add(time.Hour)); fire {
		t.Fatal("触发后应清空")
	}
}

func TestFileWatchTrigger(t *testing.T) {
	srv := newAutomationTestServer(t)
	dir := t.TempDir()
	task, err := srv.upsertAutomationTask(AutomationTask{
		Kind: "file", WatchDir: dir, Prompt: "总结变化", Enabled: true, DebounceSec: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	srv.pollFileWatchers(t0) // 建基线
	_ = os.WriteFile(filepath.Join(dir, "new.md"), []byte("hi"), 0o644)
	srv.pollFileWatchers(t0.Add(time.Second)) // 发现变化进防抖
	srv.pollFileWatchers(t0.Add(1500 * time.Millisecond))
	if runs := waitRunsCount(srv, task.ID); runs != 0 {
		t.Fatal("防抖静默期未满不应运行")
	}
	srv.pollFileWatchers(t0.Add(3 * time.Second)) // 静默满 → 触发（无 agent → error 历史）
	runs := waitForRuns(t, srv, task.ID, 1)
	if runs[0].Trigger != "file" || runs[0].Status != "error" {
		t.Fatalf("文件触发历史异常: %+v", runs[0])
	}
}

func waitRunsCount(srv *Server, taskID string) int {
	st := srv.automation()
	st.mu.Lock()
	defer st.mu.Unlock()
	srv.loadAutomationTasksLocked(st)
	n := 0
	for _, r := range st.runs {
		if r.TaskID == taskID {
			n++
		}
	}
	return n
}

func TestClipboardTriggerFilterCooldownAndQuiet(t *testing.T) {
	srv := newAutomationTestServer(t)
	task, err := srv.upsertAutomationTask(AutomationTask{
		Kind: "clipboard", ClipboardKinds: []string{"url"}, Prompt: "摘要 {{content}}",
		Enabled: true, CooldownSec: 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 代码内容不命中 url 过滤
	srv.ProcessClipboardText("func main() { println(\"x\") }\npackage main")
	time.Sleep(100 * time.Millisecond)
	if n := waitRunsCount(srv, task.ID); n != 0 {
		t.Fatalf("类型过滤失效，runs=%d", n)
	}
	// 链接命中（无 agent → error，但证明触发）
	srv.ProcessClipboardText("https://example.com/article")
	runs := waitForRuns(t, srv, task.ID, 1)
	if runs[0].Trigger != "clipboard" {
		t.Fatalf("剪贴板触发异常: %+v", runs[0])
	}
	// 冷却期内第二条 → suppressed
	srv.ProcessClipboardText("https://example.com/other")
	runs = waitForRuns(t, srv, task.ID, 2)
	if runs[0].Status != "suppressed" || !strings.Contains(runs[0].Summary, "冷却") {
		t.Fatalf("冷却抑制异常: %+v", runs[0])
	}

	// 免打扰：事件触发只记 suppressed
	srv.appStateMu.Lock()
	srv.appStateLoaded = true
	srv.appState.FocusDND = true
	srv.appStateMu.Unlock()
	quietTask, err := srv.upsertAutomationTask(AutomationTask{
		Kind: "app_start", Prompt: "启动简报", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.runAutomationTask(context.Background(), quietTask, "app_start", "")
	runs = waitForRuns(t, srv, quietTask.ID, 1)
	if runs[0].Status != "suppressed" || !strings.Contains(runs[0].Summary, "免打扰") {
		t.Fatalf("免打扰抑制异常: %+v", runs[0])
	}
	// 手动运行不受免打扰拦截（无 agent → error）
	_ = srv.runAutomationTask(context.Background(), quietTask, "manual", "")
	runs = waitForRuns(t, srv, quietTask.ID, 2)
	if runs[0].Status != "error" {
		t.Fatalf("手动运行不应被免打扰抑制: %+v", runs[0])
	}
}

func TestDownloadsDigestEmptyAndMissing(t *testing.T) {
	out, err := downloadsDigest(t.TempDir())
	if err != nil || !strings.Contains(out, "很干净") {
		t.Fatalf("空目录: %q %v", out, err)
	}
	if _, err := downloadsDigest(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("目录不存在应报错明示")
	}
}
