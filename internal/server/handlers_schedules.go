package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/scheduler"
)

type hostBox struct {
	h Host
}

func defaultSchedulesPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "schedules.json")
}

func newScheduleID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "sch_" + hex.EncodeToString(b[:])
}

func (s *Server) currentHost() Host {
	if v := s.host.Load(); v != nil {
		if box, ok := v.(hostBox); ok {
			return box.h
		}
	}
	return nil
}

func (s *Server) initScheduler() {
	if s.schedPath == "" {
		s.schedPath = defaultSchedulesPath()
	}
	runner := func(ctx context.Context, job scheduler.JobSpec) (string, error) {
		// 周期待办提醒直投文案：提醒不该依赖模型配置，没配模型也
		// 必须响（铃铛+桌宠+proactive toast 在下方统一投递）。
		isTodoReminder := job.Metadata["kind"] == "todo_reminder"
		// direct 配方（自动化晨报/下载建议）无 agent 也能跑；其余需要 agent。
		if s.agent == nil && !isTodoReminder {
			if _, isDirect := s.automationDirectOutput(job); !isDirect {
				s.recordAutomationScheduleRun(job, "", errors.New("agent not initialized"), time.Now())
				return "", errors.New("agent not initialized")
			}
		}
		runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		sessionID := ""
		if s.agent != nil {
			sessionID = s.agent.CurrentSessionID()
		}
		// 铃铛运行态（kind=schedule）；取消定向本轮 runID：已结束
		// 返回 false 不误杀，排队中只取消自己 ctx 不 Interrupt
		// 正在跑的其它 run（见 interruptRun）。
		runID := fmt.Sprintf("schedule_%s_%d", job.ID, time.Now().UnixNano())
		tok := &runToken{id: runID}
		runCtx = withRunID(runCtx, runID)
		unregisterBell := s.registerBellRun(BellRunning{
			ID:        runID,
			Title:     truncateRunes(job.Name, 60),
			Kind:      "schedule",
			SessionID: sessionID,
		}, func() bool {
			if tok.done.Load() {
				return false
			}
			cancel()
			s.interruptRun(runID, "铃铛取消定时任务")
			return true
		})
		defer func() {
			tok.finish()
			unregisterBell()
		}()
		started := time.Now()
		// 自动化 direct 配方（晨报/下载建议）本地聚合，无需模型；
		// 其余任务 agent 带当前会话记忆后台跑。
		out, isDirect := s.automationDirectOutput(job)
		var err error
		if isTodoReminder {
			out, isDirect = job.Prompt, true
		}
		if !isDirect {
			out, err = s.runAgent(runCtx, job.Prompt, func() (string, error) { return s.agent.Run(runCtx, job.Prompt) })
		}
		s.recordAutomationScheduleRun(job, out, err, started)
		summary := strings.TrimSpace(out)
		if len([]rune(summary)) > 160 {
			summary = string([]rune(summary)[:160]) + "..."
		}
		if err != nil {
			summary = err.Error()
		}
		s.EmitNativeEvent(NativeEvent{
			Type: "schedule_result",
			Data: map[string]any{
				"job_id":   job.ID,
				"job_name": job.Name,
				"ok":       err == nil,
				"summary":  summary,
			},
		})
		// 完成提醒：铃铛 notice + 桌宠气泡 + proactive task_done 触发
		// （toast 经门控投递，免打扰时段只进铃铛不打扰）。
		if s.agent != nil {
			sessionID = s.agent.CurrentSessionID()
		}
		if err == nil {
			n := s.addNoticeOpts(noticeOptions{Kind: "schedule_done", Title: "定时任务完成：" + job.Name, Body: summary})
			if s.deliverPetNoticeBubble("celebrating", "定时任务完成："+truncateRunes(job.Name, 30), "", "schedule", n.ID) {
				s.SchedulePetIdleReset(4 * time.Second)
			}
			s.triggerProactiveTaskDone("schedule:"+job.ID+":"+fmt.Sprint(time.Now().Unix()),
				"定时任务完成："+job.Name+"。"+summary, nil)
		} else {
			n := s.addNoticeOpts(noticeOptions{Kind: "schedule_failed", Title: "定时任务失败：" + job.Name, Body: summary})
			if s.deliverPetNoticeBubble("confused", "定时任务失败："+truncateRunes(job.Name, 30), "", "schedule", n.ID) {
				s.SchedulePetIdleReset(4 * time.Second)
			}
			s.triggerProactiveTaskDone("schedule:"+job.ID+":"+fmt.Sprint(time.Now().Unix()),
				"定时任务失败："+job.Name, err)
		}
		return out, err
	}

	sched := scheduler.New(runner)
	sched.SetOnEvent(func(ev scheduler.Event) {
		s.EmitNativeRaw(RawNativeEvent{
			Type:    string(agent2.EventSchedule),
			Payload: marshalNative(ev),
		})
		if ev.Phase == "done" || ev.Phase == "error" {
			s.saveSchedules()
		}
	})
	// 不用 core 的 sched.Load：损坏 JSON 要先备份+告警，绝不静默变空后被空状态覆盖。
	var jobs []scheduler.JobSpec
	if s.loadJSONFile(s.schedPath, &jobs) {
		for _, job := range jobs {
			if err := sched.Add(job); err != nil {
				// 条目本身非法（如 schedule 表达式坏了）同样隔离备份原文件，
				// 已成功加载的任务保留，后续保存写新文件不覆盖备份。
				s.quarantineCorruptFile(s.schedPath, err)
				break
			}
		}
	}
	s.sched = sched
	sched.Start(context.Background(), 5*time.Second)
}

func (s *Server) saveSchedules() error {
	if s.sched == nil || s.schedPath == "" {
		return nil
	}
	// 不用 core 的 sched.Save（直写目标文件，崩溃即半截损坏）：
	// 自己序列化后 tmp+rename 原子替换。
	return s.writeJSONAtomically(s.schedPath, s.sched.List())
}

func (s *Server) handleSchedulesList(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, http.StatusOK, map[string]any{"schedules": []scheduler.JobSpec{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": s.sched.List()})
}

func (s *Server) handleScheduleUpsert(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "调度器尚未初始化"})
		return
	}
	var req struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Schedule string `json:"schedule"`
		Spec     string `json:"spec"`
		Prompt   string `json:"prompt"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	expr := strings.TrimSpace(req.Schedule)
	if expr == "" {
		expr = strings.TrimSpace(req.Spec)
	}
	if expr == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "schedule 表达式不能为空"})
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "任务提示词 prompt 不能为空"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = expr
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = newScheduleID()
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	job := scheduler.JobSpec{
		ID:       id,
		Name:     name,
		Schedule: expr,
		Prompt:   prompt,
		Enabled:  enabled,
	}
	if err := s.sched.Add(job); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.saveSchedules(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存定时任务失败：" + err.Error()})
		return
	}
	saved, _ := s.sched.Get(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": saved})
}

func (s *Server) handleScheduleDelete(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "调度器尚未初始化"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少任务 ID"})
		return
	}
	if !s.sched.Remove(id) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该定时任务"})
		return
	}
	if err := s.saveSchedules(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存定时任务失败：" + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleScheduleToggle(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "调度器尚未初始化"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	cur, ok := s.sched.Get(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该定时任务"})
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if r.Body != nil {
		_ = readJSONBody(r, &req)
	}
	next := !cur.Enabled
	if req.Enabled != nil {
		next = *req.Enabled
	}
	if err := s.sched.SetEnabled(id, next); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.saveSchedules(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存定时任务失败：" + err.Error()})
		return
	}
	updated, _ := s.sched.Get(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": updated})
}

func (s *Server) handleScheduleRun(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "调度器尚未初始化"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if _, ok := s.sched.Get(id); !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("未找到任务: %s", id)})
		return
	}
	release, acquired := s.tryAcquireManualRun(id)
	if !acquired {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "该任务正在运行中，请等本轮结束后再立即运行"})
		return
	}
	go func() {
		defer release()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		_, _ = s.sched.RunNow(ctx, id)
	}()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "started": true})
}
