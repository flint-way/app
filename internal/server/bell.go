package server

// 铃铛后端：右上角只展示运行中任务 + 完成提醒（不做任务/通知中心）。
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
	"encoding/json"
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
	ID        string `json:"id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`   // task | chat | proactive | schedule
	Status    string `json:"status"` // running | waiting_approval
	StartedAt int64  `json:"started_at"`
	SessionID string `json:"session_id,omitempty"`
}

// BellNotice 一条完成/失败/主动消息提醒。
type BellNotice struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body,omitempty"`
	Kind      string `json:"kind"` // task_done | task_failed | chat_done | chat_failed | proactive | schedule_done | schedule_failed
	CreatedAt int64  `json:"created_at"`
	SessionID string `json:"session_id,omitempty"`
	Read      bool   `json:"read"`
}

// BellState GET /api/bell 与 bell:update 事件的统一形态。
type BellState struct {
	Running []BellRunning `json:"running"`
	Notices []BellNotice  `json:"notices"`
	Unread  int           `json:"unread"`
}

// bellRunEntry 是 chat/proactive/schedule 在铃铛中的运行登记。
type bellRunEntry struct {
	info   BellRunning
	cancel func() bool // 取消实现；nil 表示不可取消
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
	if raw, err := os.ReadFile(s.resolveBellPath()); err == nil {
		var doc struct {
			Notices []BellNotice `json:"notices"`
		}
		if json.Unmarshal(raw, &doc) == nil && doc.Notices != nil {
			b.notices = doc.Notices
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
func (b *bellStore) saveLocked(s *Server) {
	writeJSONAtomically(s.resolveBellPath(), map[string]any{"notices": b.notices})
}

// addNotice 新增一条提醒、持久化并广播 bell:update。
func (s *Server) addNotice(kind, title, body, sessionID string) BellNotice {
	b := s.bell()
	n := BellNotice{
		ID:        newPersonalID("ntc"),
		Title:     truncateRunes(title, 80),
		Body:      truncateRunes(body, 300),
		Kind:      kind,
		CreatedAt: time.Now().UnixMilli(),
		SessionID: sessionID,
	}
	b.mu.Lock()
	b.loadLocked(s)
	b.notices = append([]BellNotice{n}, b.notices...)
	if len(b.notices) > bellMaxNotices {
		b.notices = b.notices[:bellMaxNotices]
	}
	b.saveLocked(s)
	b.mu.Unlock()
	s.emitBellUpdate()
	return n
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
	if s.agent != nil && s.agent.Tasks != nil {
		for _, t := range s.agent.Tasks.List() {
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
	}
	b := s.bell()
	b.mu.Lock()
	b.loadLocked(s)
	for _, e := range b.runs {
		running = append(running, e.info)
	}
	notices := append([]BellNotice(nil), b.notices...)
	b.mu.Unlock()

	sort.Slice(running, func(i, j int) bool { return running[i].StartedAt > running[j].StartedAt })
	unread := 0
	for _, n := range notices {
		if !n.Read {
			unread++
		}
	}
	if notices == nil {
		notices = []BellNotice{}
	}
	return BellState{Running: running, Notices: notices, Unread: unread}
}

func (s *Server) emitBellUpdate() {
	s.emitWailsEvent("bell:update", s.bellState())
}

// cancelBellRun 取消一条运行中任务：后台任务走 Tasks.Kill，
// chat/proactive/schedule 走登记的 cancel。返回是否找到并执行取消。
func (s *Server) cancelBellRun(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	b := s.bell()
	b.mu.Lock()
	entry, ok := b.runs[id]
	b.mu.Unlock()
	if ok {
		if entry.cancel == nil {
			return false
		}
		return entry.cancel()
	}
	if s.agent != nil && s.agent.Tasks != nil {
		if err := s.agent.Tasks.Kill(id); err == nil {
			s.emitBellUpdate()
			return true
		}
	}
	return false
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
	if s.agent == nil || s.agent.Tasks == nil {
		return
	}
	tasks := s.agent.Tasks.List()
	b := s.bell()
	type finished struct {
		info agent2.TaskInfo
	}
	var done []finished
	runningChanged := false
	b.mu.Lock()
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
	sessionID := ""
	if s.agent != nil {
		sessionID = s.agent.CurrentSessionID()
	}
	switch t.State {
	case agent2.TaskExited:
		if t.ExitCode == 0 {
			s.addNotice("task_done", "后台任务已完成", cmd, sessionID)
			s.SetPetStateActionIfIdle("celebrating", "后台任务搞定啦："+cmd, sessionID, "task")
			s.SchedulePetIdleReset(4 * time.Second)
			s.triggerProactiveTaskDone(t.ID, fmt.Sprintf("后台任务已完成：%s", cmd), nil)
		} else {
			body := fmt.Sprintf("%s（退出码 %d）", cmd, t.ExitCode)
			s.addNotice("task_failed", "后台任务失败", body, sessionID)
			s.SetPetStateActionIfIdle("confused", "后台任务失败了："+cmd, sessionID, "task")
			s.SchedulePetIdleReset(4 * time.Second)
			s.triggerProactiveTaskDone(t.ID, "后台任务失败："+body, fmt.Errorf("exit code %d", t.ExitCode))
		}
	case agent2.TaskFailed:
		body := cmd
		if t.Error != "" {
			body += "（" + truncateRunes(t.Error, 120) + "）"
		}
		s.addNotice("task_failed", "后台任务失败", body, sessionID)
		s.SetPetStateActionIfIdle("confused", "后台任务失败了："+cmd, sessionID, "task")
		s.SchedulePetIdleReset(4 * time.Second)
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
	if !s.cancelBellRun(id) {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "任务不存在或不可取消"})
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
