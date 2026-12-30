package server

// 铃铛后端：任务中心 + 主动消息统一路由落点。
//
// 路由规则：有源对话（source_conversation_id 非空）铃铛+对应对话双投；
// 无源全局消息只进铃铛，点击新建对话自动发送 prompt 让 agent 分析。
//
//	GET  /api/bell -> {running:[{id,title,kind,status,started_at,session_id}],
//	                   notices:[{id,title,body,kind,created_at,session_id,read}],
//	                   unread}
//	POST /api/bell/tasks/{id}/cancel
//	POST /api/bell/notices/read {all:true} 或 {ids:[...]}
//
// started_at / created_at 为 unix 毫秒（与 pet:state 的 updated_at 一致）。
// running 来源：agent.Tasks 后台任务（kind=task）+ 当前 chat stream
// （kind=chat）+ proactive 运行（kind=proactive）+ 定时任务运行
// （kind=schedule）。完成/失败生成 notice 并 emitWailsEvent("bell:update",
// 同 GET 形态)。notices 持久化到配置目录 flintway/bell_notices.json，
// 上限 200 条裁剪。后台任务完成由低频轮询 watcher 侦测状态跃迁
// （core TaskManager 无完成回调），同时触发 proactive task_done 与桌宠气泡。

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	agent2 "github.com/flint-way/core/agent"
)

const bellMaxNotices = 200

// BellRunning 一条运行中任务（铃铛下拉展示）。
type BellRunning struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Kind          string `json:"kind"`   // task | chat | proactive | schedule
	Status        string `json:"status"` // running | waiting_approval
	StartedAt     int64  `json:"started_at"`
	SessionID     string `json:"session_id,omitempty"`
	Summary       string `json:"summary,omitempty"`
	NeedsApproval bool   `json:"needs_approval,omitempty"`
	Cancellable   bool   `json:"cancellable,omitempty"`
}

// BellNotice 一条完成/失败/主动消息提醒。
type BellNotice struct {
	ID                   string `json:"id"`
	Title                string `json:"title"`
	Body                 string `json:"body,omitempty"`
	Kind                 string `json:"kind"` // task_done | task_failed | chat_done | chat_failed | proactive | schedule_done | schedule_failed
	CreatedAt            int64  `json:"created_at"`
	SessionID            string `json:"session_id,omitempty"`
	Read                 bool   `json:"read"`
	SourceConversationID string `json:"source_conversation_id,omitempty"`
	ProjectID            string `json:"project_id,omitempty"`
	Prompt               string `json:"prompt,omitempty"`
	DedupKey             string `json:"dedup_key,omitempty"`
}

// noticeOptions 统一投递入参：SourceConversationID 空 = 无源全局，只进铃铛。
type noticeOptions struct {
	Kind, Title, Body, SourceConversationID, ProjectID, Prompt, DedupKey string
}

// analyzePrompt 无源消息点击开新对话时的默认自动发送文案。
func analyzePrompt(title, body string) string {
	p := "系统主动提醒：" + strings.TrimSpace(title)
	if b := strings.TrimSpace(body); b != "" {
		p += "\n" + b
	}
	return p + "\n\n请分析这条提醒：说明原因和影响，并给出可执行的处理建议；需要我确认的先问我。"
}

// BellState GET /api/bell 与 bell:update 事件的统一形态。
type BellState struct {
	Running []BellRunning `json:"running"`
	Notices []BellNotice  `json:"notices"`
	Unread  int           `json:"unread"`
	// PendingApprovals 待审批数（审批登记表，approval.go）：计入
	// Unread 角标；前端「全部已读」后据此保留审批角标。
	PendingApprovals int `json:"pending_approvals"`
}

// bellRunEntry 是 chat/proactive/schedule 在铃铛中的运行登记。
type bellRunEntry struct {
	info   BellRunning
	cancel func() bool // 取消实现；nil 表示不可取消
}

// bellService 是铃铛域的状态与锁（嵌入 Server，s.bellMu 等经提升
// 访问）。bellStore 在 New 构造期实例化；bellPath 仅测试注入。
type bellService struct {
	bellMu    sync.Mutex
	bellStore *bellStore
	bellPath  string
	bellCtx   context.Context
	bellStop  context.CancelFunc
}

type bellStore struct {
	mu       sync.Mutex
	loaded   bool
	notices  []BellNotice // 新 -> 旧
	runs     map[string]*bellRunEntry
	seenTask map[string]agent2.TaskState // watcher 已见的后台任务状态
	noticed  map[string]bool             // 已生成完成 notice 的后台任务
}

func (s *Server) bell() *bellStore {
	s.bellMu.Lock()
	defer s.bellMu.Unlock()
	if s.bellStore == nil {
		s.bellStore = &bellStore{
			runs:     map[string]*bellRunEntry{},
			seenTask: map[string]agent2.TaskState{},
			noticed:  map[string]bool{},
		}
	}
	return s.bellStore
}

func (s *Server) resolveBellPath() string {
	if s.bellPath != "" {
		return s.bellPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "bell_notices.json")
}

// loadLocked 懒加载 notices（须持有 b.mu）。
func (b *bellStore) loadLocked(s *Server) {
	if b.loaded {
		return
	}
	b.loaded = true
	// 损坏时备份+排队告警（queueCorruptNotice 异步投递，不会在 b.mu 内自死锁）。
	var doc struct {
		Notices []BellNotice `json:"notices"`
	}
	if s.loadJSONFile(s.resolveBellPath(), &doc) && doc.Notices != nil {
		b.notices = doc.Notices
	}
	for i := range b.notices {
		if b.notices[i].SourceConversationID == "" {
			b.notices[i].SourceConversationID = b.notices[i].SessionID
		}
		if b.notices[i].SourceConversationID == "" && b.notices[i].Prompt == "" {
			b.notices[i].Prompt = analyzePrompt(b.notices[i].Title, b.notices[i].Body)
		}
	}
	if len(b.notices) > bellMaxNotices {
		b.notices = b.notices[:bellMaxNotices]
	}
	if b.notices == nil {
		b.notices = []BellNotice{}
	}
}

// saveLocked 持久化 notices（须持有 b.mu）。
func (b *bellStore) saveLocked(s *Server) error {
	return s.writeJSONAtomically(s.resolveBellPath(), map[string]any{"notices": b.notices})
}

// addNotice 兼容入口：sessionID 非空视为有源对话。
func (s *Server) addNotice(kind, title, body, sessionID string) BellNotice {
	return s.addNoticeOpts(noticeOptions{Kind: kind, Title: title, Body: body, SourceConversationID: sessionID})
}

// addNoticeOpts 统一路由投递：持久化 + bell:update；DedupKey 命中返回
// 已有条目不重复计数（铃铛/对话双投同一事件只算一条）。
func (s *Server) addNoticeOpts(o noticeOptions) BellNotice {
	b := s.bell()
	b.mu.Lock()
	b.loadLocked(s)
	if o.DedupKey != "" {
		for _, ex := range b.notices {
			if ex.DedupKey == o.DedupKey {
				b.mu.Unlock()
				return ex
			}
		}
	}
	prompt := strings.TrimSpace(o.Prompt)
	if o.SourceConversationID == "" && prompt == "" {
		prompt = analyzePrompt(o.Title, o.Body)
	}
	n := BellNotice{
		ID: newPersonalID("ntc"), Title: truncateRunes(o.Title, 80),
		Body: truncateRunes(o.Body, 300), Kind: o.Kind,
		CreatedAt: time.Now().UnixMilli(), SessionID: o.SourceConversationID,
		SourceConversationID: o.SourceConversationID, ProjectID: o.ProjectID,
		Prompt: truncateRunes(prompt, 1200), DedupKey: o.DedupKey,
	}
	b.notices = append([]BellNotice{n}, b.notices...)
	if len(b.notices) > bellMaxNotices {
		b.notices = b.notices[:bellMaxNotices]
	}
	b.saveLocked(s)
	b.mu.Unlock()
	s.emitBellUpdate()
	return n
}

// bellNoticeByID 按 id 取提醒（桌宠/铃铛点击路由用）。
func (s *Server) bellNoticeByID(id string) (BellNotice, bool) {
	b := s.bell()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.loadLocked(s)
	for _, n := range b.notices {
		if n.ID == id {
			return n, true
		}
	}
	return BellNotice{}, false
}

// registerBellRun 登记一条运行中任务（chat/proactive/schedule），返回注销函数。
func (s *Server) registerBellRun(info BellRunning, cancel func() bool) func() {
	if info.StartedAt == 0 {
		info.StartedAt = time.Now().UnixMilli()
	}
	if info.Status == "" {
		info.Status = "running"
	}
	b := s.bell()
	b.mu.Lock()
	b.runs[info.ID] = &bellRunEntry{info: info, cancel: cancel}
	b.mu.Unlock()
	s.emitBellUpdate()
	return func() {
		b.mu.Lock()
		delete(b.runs, info.ID)
		b.mu.Unlock()
		s.emitBellUpdate()
	}
}

// bellState 组装当前铃铛状态（running 新->旧按开始时间倒序，notices 新->旧）。
func (s *Server) bellState() BellState {
	running := []BellRunning{}
	for _, t := range s.backgroundTaskList() {
		if t.State != agent2.TaskRunning {
			continue
		}
		running = append(running, BellRunning{
			ID:        t.ID,
			Title:     truncateRunes(t.Command, 80),
			Kind:      "task",
			Status:    "running",
			StartedAt: t.StartedAt.UnixMilli(),
		})
	}
	b := s.bell()
	b.mu.Lock()
	b.loadLocked(s)
	for _, e := range b.runs {
		info := e.info
		info.Cancellable = e.cancel != nil
		running = append(running, info)
	}
	notices := append([]BellNotice(nil), b.notices...)
	b.mu.Unlock()

	// needs_approval 来自审批登记表（approval.go），不借道桌宠
	// pet 状态：后台自动化/定时运行等审批时同样要标记（旧逻辑
	// 只标 chat 运行，后台审批在铃铛里毫无提示）。agent 同一
	// 时刻只跑一轮，标记全部 agent 类运行（chat/schedule/
	// proactive），shell 后台任务（task）不会等审批不标记。
	pending := s.pendingApprovals()
	approvalTitle := ""
	if len(pending) > 0 {
		approvalTitle = pending[0].Title
	}
	marked := false
	for i := range running {
		r := &running[i]
		if r.Kind == "task" {
			r.Cancellable = true
		}
		if len(pending) > 0 && r.Kind != "task" {
			r.Status = "waiting_approval"
			r.NeedsApproval = true
			marked = true
		}
		if r.Summary == "" {
			switch {
			case r.NeedsApproval:
				r.Summary = "等你确认后继续：" + approvalTitle
			case r.Kind == "chat":
				r.Summary = "正在对话里处理：" + r.Title
			case r.Kind == "schedule":
				r.Summary = "自动化/定时任务运行中：" + r.Title
			case r.Kind == "proactive":
				r.Summary = "主动唤醒生成中：" + r.Title
			default:
				r.Summary = "后台任务运行中：" + r.Title
			}
		}
	}
	// 没有可标记的运行条目时（审批来自未登记铃铛运行的路径），
	// 每条待审批合成一条运行条目，铃铛仍能提示并跳转确认。
	if len(pending) > 0 && !marked {
		for _, e := range pending {
			running = append(running, BellRunning{
				ID:            "approval:" + e.ID,
				Title:         truncateRunes(e.Title, 80),
				Kind:          "approval",
				Status:        "waiting_approval",
				StartedAt:     e.CreatedAt.UnixMilli(),
				SessionID:     e.SessionID,
				Summary:       "等你确认后继续：" + e.Title,
				NeedsApproval: true,
			})
		}
	}
	sort.Slice(running, func(i, j int) bool { return running[i].StartedAt > running[j].StartedAt })
	unread := 0
	for _, n := range notices {
		if !n.Read {
			unread++
		}
	}
	// 角标按待审批条数计（一条审批一个角标，不因标记了多个
	// 运行条目重复计数）。
	unread += len(pending)
	if notices == nil {
		notices = []BellNotice{}
	}
	return BellState{Running: running, Notices: notices, Unread: unread, PendingApprovals: len(pending)}
}

func (s *Server) emitBellUpdate() {
	s.emitWailsEvent("bell:update", s.bellState())
}

// cancelBellRun 取消一条运行中任务：后台任务走 Tasks.Kill，
// chat/proactive/schedule 走登记的定向 cancel（闭包内校验
// runID/token，目标已结束或已切换到新 run 时不误杀当前运行）。
// 返回是否取消成功及失败原因（供前端明确提示，绝不静默）。
func (s *Server) cancelBellRun(id string) (bool, string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, "任务不存在或不可取消"
	}
	b := s.bell()
	b.mu.Lock()
	entry, ok := b.runs[id]
	b.mu.Unlock()
	if ok {
		if entry.cancel == nil {
			return false, "该任务不可取消"
		}
		if entry.cancel() {
			return true, ""
		}
		// 定向校验未通过：目标 run 已结束/已切换，未动当前运行。
		s.emitBellUpdate()
		return false, "该任务已结束或已切换到新的运行，未取消当前运行"
	}
	if err := s.killBackgroundTask(id); err == nil {
		s.emitBellUpdate()
		return true, ""
	}
	return false, "任务不存在或已结束，未取消当前运行"
}

// ---------------------------------------------------------------------------
// 后台任务完成 watcher
// ---------------------------------------------------------------------------

// startBellWatcher 低频轮询 agent.Tasks，侦测 running -> 终态跃迁：
// 生成 notice、桌宠气泡、proactive task_done 触发、bell:update 广播。
// Server 启动即跑，Close 停（ctx 取消）。
func (s *Server) startBellWatcher(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.pollBackgroundTasks()
			}
		}
	}()
}

func (s *Server) pollBackgroundTasks() {
	tasks := s.backgroundTaskList()
	b := s.bell()
	type finished struct {
		info agent2.TaskInfo
	}
	var done []finished
	runningChanged := false
	b.mu.Lock()
	// 任务表回收后 id 消失：同步清理 watcher 记录，防 seen/noticed 无界增长。
	present := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		present[t.ID] = true
	}
	for id := range b.seenTask {
		if !present[id] {
			delete(b.seenTask, id)
			delete(b.noticed, id)
		}
	}
	for _, t := range tasks {
		prev, seen := b.seenTask[t.ID]
		b.seenTask[t.ID] = t.State
		if t.State == agent2.TaskRunning {
			if !seen {
				runningChanged = true
			}
			continue
		}
		// 终态：已通知过则跳过；服务启动前就结束的历史任务不补通知。
		if b.noticed[t.ID] {
			continue
		}
		wasRunning := seen && prev == agent2.TaskRunning
		endedAfterStart := !t.EndedAt.IsZero() && !t.EndedAt.Before(s.startedAt)
		if wasRunning || endedAfterStart {
			b.noticed[t.ID] = true
			done = append(done, finished{info: t})
			runningChanged = true
		} else {
			b.noticed[t.ID] = true
		}
	}
	b.mu.Unlock()

	for _, d := range done {
		s.onBackgroundTaskFinished(d.info)
	}
	if runningChanged && len(done) == 0 {
		s.emitBellUpdate()
	}
}

// onBackgroundTaskFinished 后台任务终态的统一处理：铃铛 notice +
// 桌宠气泡 + proactive task_done 触发（经门控投递 toast）。
func (s *Server) onBackgroundTaskFinished(t agent2.TaskInfo) {
	cmd := truncateRunes(t.Command, 60)
	// 后台任务无源对话归属：只进铃铛，点击开新对话分析（不挂当前对话）。
	sessionID := ""
	switch t.State {
	case agent2.TaskExited:
		if t.ExitCode == 0 {
			n := s.addNoticeOpts(noticeOptions{Kind: "task_done", Title: "后台任务已完成", Body: cmd, DedupKey: "task:" + t.ID + ":done"})
			if s.deliverPetNoticeBubble("celebrating", "后台任务搞定啦："+cmd, sessionID, "task", n.ID) {
				s.SchedulePetIdleReset(4 * time.Second)
			}
			s.triggerProactiveTaskDone(t.ID, fmt.Sprintf("后台任务已完成：%s", cmd), nil)
		} else {
			body := fmt.Sprintf("%s（退出码 %d）", cmd, t.ExitCode)
			n := s.addNoticeOpts(noticeOptions{Kind: "task_failed", Title: "后台任务失败", Body: body, DedupKey: "task:" + t.ID + ":failed"})
			if s.deliverPetNoticeBubble("confused", "后台任务失败了："+cmd, sessionID, "task", n.ID) {
				s.SchedulePetIdleReset(4 * time.Second)
			}
			s.triggerProactiveTaskDone(t.ID, "后台任务失败："+body, fmt.Errorf("exit code %d", t.ExitCode))
		}
	case agent2.TaskFailed:
		body := cmd
		if t.Error != "" {
			body += "（" + truncateRunes(t.Error, 120) + "）"
		}
		n := s.addNoticeOpts(noticeOptions{Kind: "task_failed", Title: "后台任务失败", Body: body, DedupKey: "task:" + t.ID + ":failed"})
		if s.deliverPetNoticeBubble("confused", "后台任务失败了："+cmd, sessionID, "task", n.ID) {
			s.SchedulePetIdleReset(4 * time.Second)
		}
		s.triggerProactiveTaskDone(t.ID, "后台任务失败："+body, fmt.Errorf("%s", t.Error))
	case agent2.TaskKilled:
		// 用户主动取消（铃铛/任务面板）不算失败提醒，只刷新铃铛。
		s.emitBellUpdate()
	}
}

// ---------------------------------------------------------------------------
// HTTP handlers
// ---------------------------------------------------------------------------

func (s *Server) handleBellGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.bellState())
}

func (s *Server) handleBellTaskCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok, reason := s.cancelBellRun(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": reason})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled": id})
}

func (s *Server) handleBellNoticesRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		All bool     `json:"all"`
		IDs []string `json:"ids"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	b := s.bell()
	b.mu.Lock()
	b.loadLocked(s)
	if req.All {
		for i := range b.notices {
			b.notices[i].Read = true
		}
	} else {
		want := map[string]bool{}
		for _, id := range req.IDs {
			want[strings.TrimSpace(id)] = true
		}
		for i := range b.notices {
			if want[b.notices[i].ID] {
				b.notices[i].Read = true
			}
		}
	}
	b.saveLocked(s)
	b.mu.Unlock()
	state := s.bellState()
	s.emitWailsEvent("bell:update", state)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unread": state.Unread})
}
