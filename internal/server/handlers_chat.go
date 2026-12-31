package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/presenter"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConfirmID   string `json:"confirm_id"`
		Approved    bool   `json:"approved"`
		Reason      string `json:"reason"`
		AlwaysAllow bool   `json:"always_allow"`
		FastAllow   bool   `json:"fast_allow"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	s.confirmMu.Lock()
	entry, ok := s.confirms[req.ConfirmID]
	if ok {
		delete(s.confirms, req.ConfirmID)
	}
	s.confirmMu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "审批请求已过期或不存在"})
		return
	}
	s.unregisterApproval(req.ConfirmID)
	// L2_CRITICAL 极高危操作不受“本会话始终允许”和 fast 放行影响，必须逐次审批。
	if req.Approved && req.AlwaysAllow && entry.toolName != "" && entry.tier != agent2.RiskL2Critical {
		s.agent.AllowToolForSession(entry.toolName)
	}
	// fast_allow：批准非 L2 操作时一键放行本会话全部 L1_ELEVATED（ScopeFastL1）。
	fastApplied := false
	if req.Approved && req.FastAllow && entry.tier != agent2.RiskL2Critical {
		fastApplied = s.grantFastL1()
	}
	entry.ch <- confirmDecision{Approved: req.Approved, Reason: req.Reason, AlwaysAllow: req.AlwaysAllow}
	if req.Approved {
		s.SetPetState("working", "收到确认，继续执行…", entry.toolName, "")
	} else {
		s.SetPetState("thinking", "好的，重新调整方案…", "", "")
	}
	history := s.recordApproval(entry.toolName, req.Approved, req.AlwaysAllow || req.FastAllow, req.Reason)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":               true,
		"session_allowed":  s.agent.GetSessionAllowed(),
		"fast_l1_granted":  s.fastL1Granted(),
		"fast_l1_applied":  fastApplied,
		"approval_history": history,
	})
}

func (s *Server) handleChatQueue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Message     string              `json:"message"`
		Attachments []agent2.Attachment `json:"attachments,omitempty"`
		Mode        string              `json:"mode,omitempty"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "消息不能为空"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	var item agent2.QueuedInput
	var steered bool
	switch mode {
	case "":
		// 非主人模式普通发送 = 真排队：FollowUp 等当前回答完成再消费，
		// 不触发任何 cancel。Steer 本身是软打断语义，只能由明确传
		// mode=steer 的调用方使用；主人模式走 Preempt 立即打断。
		item, _ = s.agent.Enqueue(agent2.EnqueueRequest{
			Message:     req.Message,
			Attachments: req.Attachments,
			Mode:        agent2.InputModeFollowUp,
		})
	case string(agent2.InputModeSteer):
		item, steered = s.agent.Steer(req.Message, req.Attachments)
	case string(agent2.InputModePreempt):
		item, steered = s.agent.Preempt(req.Message, req.Attachments)
	case string(agent2.InputModeInject), string(agent2.InputModeFollowUp):
		item, _ = s.agent.Enqueue(agent2.EnqueueRequest{
			Message:     req.Message,
			Attachments: req.Attachments,
			Mode:        agent2.InputMode(mode),
		})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "不支持的队列模式"})
		return
	}
	s.presenterQueued(item)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"queued":  s.agent.QueuedCount(),
		"id":      item.ID,
		"mode":    item.Mode,
		"steered": steered,
	})
}

func (s *Server) handleMasterGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"master_mode": s.agent != nil && s.agent.IsMasterMode(),
	})
}

func (s *Server) handleMasterSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if s.agent != nil {
		s.agent.SetMasterMode(req.Enabled)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":          true,
		"master_mode": s.agent != nil && s.agent.IsMasterMode(),
	})
}

func (s *Server) handleChatPreempt(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Message     string              `json:"message"`
		Attachments []agent2.Attachment `json:"attachments,omitempty"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "消息不能为空"})
		return
	}
	// core Preempt 真中断当前 step（取消 step ctx）并把新消息以
	// InputModePreempt 入队，loop 消费后改向重新回答；审批等待的
	// confirmCtx 随 step 取消而释放。未在运行时仅入队（preempted=false）。
	item, preempted := s.agent.Preempt(req.Message, req.Attachments)
	s.presenterQueued(item)
	if preempted {
		s.SetPetState("thinking", "收到，立刻改向…", "", "")
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":        true,
		"preempted": preempted,
		"id":        item.ID,
		"mode":      item.Mode,
		"queued":    s.agent.QueuedCount(),
	})
}

// handleChatStop 真停止当前 chat stream：取消 runChatStream 的 ctx 并
// 硬中断 agent 当前运行（工具/审批等待随 ctx 释放）。无运行中对话时
// stopped=false 幂等返回。
func (s *Server) handleChatStop(w http.ResponseWriter, r *http.Request) {
	stopped := s.StopChatRun("用户停止")
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":      true,
		"stopped": stopped,
	})
}

// StopChatRun 停止当前 chat stream（HTTP stop / Wails
// StopChatStream 共用，用户显式点停止）。返回是否确实有运行被中断。
func (s *Server) StopChatRun(reason string) bool {
	s.chatRunMu.Lock()
	id := s.chatRunID
	s.chatRunMu.Unlock()
	if id == "" {
		return false
	}
	return s.StopChatRunID(id, reason)
}

// StopChatRunID 定向停止指定 chat run（铃铛取消用）：登记的
// chatRunID 与目标不一致（目标已结束、已是另一轮对话）时不做
// 任何动作返回 false，绝不误杀后来者。硬中断同样经
// interruptRun 校验 active run——本轮 chat 还在排队等
// agentRunMu 时只取消自己的 ctx，不 Interrupt 正在跑的
// 定时/自动化任务。
func (s *Server) StopChatRunID(expectedID, reason string) bool {
	s.chatRunMu.Lock()
	if expectedID == "" || s.chatRunID != expectedID {
		s.chatRunMu.Unlock()
		return false
	}
	cancel := s.chatRunCancel
	s.chatRunMu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	s.interruptRun(expectedID, reason)
	s.SetPetState("idle", "已停止", "", "")
	s.SchedulePetIdleReset(2 * time.Second)
	return true
}

// chatRunActive 返回当前登记的 chat run id 与其 ctx 是否已取消
// （停止 unwind 中）。跨窗口守卫：已有未取消的 chat 运行时新
// stream 应明确报错，而不是悄悄停掉另一窗口的生成。
func (s *Server) chatRunActive() (id string, cancelled bool) {
	s.chatRunMu.Lock()
	defer s.chatRunMu.Unlock()
	if s.chatRunID == "" {
		return "", false
	}
	return s.chatRunID, s.chatRunCtx != nil && s.chatRunCtx.Err() != nil
}

func (s *Server) handleChatQueueClear(w http.ResponseWriter, r *http.Request) {
	s.agent.ClearQueuedInputs()
	s.presenterQueueCleared()
	writeJSON(w, http.StatusOK, map[string]interface{}{"queued": 0})
}

func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Message     string              `json:"message"`
		Attachments []agent2.Attachment `json:"attachments,omitempty"`
	}
	if err := readJSONBody(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	if req.Message == "" {
		http.Error(w, "消息不能为空", http.StatusBadRequest)
		return
	}
	if s.agent.ApiKey == "" || s.agent.BaseUrl == "" || s.agent.Model == "" {
		http.Error(w, "未配置 BASE_URL / API_KEY / MODEL 环境变量", http.StatusBadRequest)
		return
	}
	// 跨窗口守卫：已有未取消的 chat 运行（可能在另一窗口）时明确
	// 409，不覆盖登记、不误停对方；已取消的 unwind 中运行放行排队。
	if id, cancelled := s.chatRunActive(); id != "" && !cancelled {
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok": false, "busy": true, "code": "chat_busy",
			"error": "已有对话正在生成中（可能在另一个窗口），请等它完成或先停止",
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	// 有界缓冲 SSE：生产者（agent 回调）非阻塞入队，writer goroutine
	// 带写 deadline 串行写 socket；慢客户端队列满丢弃，超限取消
	// 本轮 run 并断开，loop 永不被慢客户端同步阻塞。
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	rc := http.NewResponseController(w)
	sink := newSSESink(func(frame []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		if _, err := w.Write(frame); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}, cancel)
	sendEvent := func(eventName string, payload interface{}) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		sink.send([]byte(fmt.Sprintf("event: %s\ndata: %s\n\n", eventName, b)))
	}

	streamID := s.bindActiveStream(ctx, sendEvent)
	s.runChatStream(ctx, streamID, req.Message, req.Attachments, sendEvent)
	// 排空尾帧（metrics/done）后返回；慢连接最多多等 2s。
	sink.finish(2 * time.Second)
}

func (s *Server) runChatStream(
	parentCtx context.Context,
	streamID uint64,
	message string,
	attachments []agent2.Attachment,
	sendEvent func(eventName string, payload interface{}),
) {
	if streamID == 0 {
		streamID = s.bindActiveStream(parentCtx, sendEvent)
	}
	s.SetPetState("thinking", "正在思考你的问题…", "", "")
	var talkingMu sync.Mutex
	isTalking := false
	setNotTalking := func() {
		talkingMu.Lock()
		isTalking = false
		talkingMu.Unlock()
	}

	var toolSeen atomic.Bool
	unsub := s.agent.Subscribe(func(ev agent2.Event) {
		switch ev.Type {
		case agent2.EventTool:
			toolSeen.Store(true)
			td, ok := ev.Data.(agent2.ToolEventData)
			if !ok {
				return
			}
			toolName := td.Call.Function.Name
			toolArgs := td.Call.Function.Arguments
			targetPath, startLine, endLine := ExtractToolFileTarget(toolName, toolArgs)
			// generate_image 完成时从工具结果提取生成图的工作区相对
			// 路径作 file_path：前端据此内嵌缩略图、回合结束自动开
			// 右栏图片预览。groupKey 保持 single:<id> 不变（start 时
			// 还没有路径，换 key 会让前端建成第二个重复工具组）。
			if toolName == "generate_image" && td.Phase == "done" {
				if rel := generatedImageRelPath(td.Detail); rel != "" {
					targetPath = rel
				}
			}
			groupKey := "single:" + td.Call.ID
			if targetPath != "" && toolName != "generate_image" {
				groupKey = toolName + ":" + targetPath
			}
			label, category := ToolMeta(toolName)
			brief := ToolBrief(toolName, toolArgs)
			if td.Phase == "start" {
				setNotTalking()
				petSt, petBubble := PetStateForTool(toolName, brief)
				s.SetPetState(petSt, petBubble, toolName, brief)
			} else if td.Phase == "done" {
				setNotTalking()
				s.SetPetState("thinking", "整理结果中…", "", "")
			}
			sendEvent("tool", map[string]interface{}{
				"id":         td.Call.ID,
				"name":       toolName,
				"arguments":  toolArgs,
				"phase":      td.Phase,
				"detail":     td.Detail,
				"brief":      brief,
				"file_path":  targetPath,
				"start_line": intPtrIfPos(startLine),
				"end_line":   intPtrIfPos(endLine),
				"group_key":  groupKey,
				"label":      label,
				"category":   category,
			})
			if td.Phase == "done" {
				switch td.Call.Function.Name {
				case "write_file", "edit_file", "delete_file", "mkdir", "generate_image":
					sendEvent("fs_changed", map[string]string{"tool": td.Call.Function.Name})
				}
			}
		case agent2.EventReasoning:
			if chunk, ok := ev.Data.(string); ok {
				setNotTalking()
				s.SetPetState("thinking", "深度思考中…", "", "")
				sendEvent("reasoning", map[string]string{"text": chunk})
			}
		case agent2.EventSteps:
			if steps, ok := ev.Data.([]agent2.TaskStep); ok {
				s.presenterSteps(steps)
			}
			sendEvent("steps", map[string]interface{}{"steps": ev.Data})
		case agent2.EventInputInjected:
			if in, ok := ev.Data.(agent2.QueuedInput); ok {
				s.presenterInjected(in)
				sendEvent("injected", injectedEventPayload(in))
			}
		case agent2.EventFailover:
			setNotTalking()
			s.SetPetState("thinking", "正在切换备用模型…", "", "")
			sendEvent("failover", ev.Data)
		case agent2.EventRetry:
			setNotTalking()
			s.SetPetState("thinking", "正在重试连接…", "", "")
			sendEvent("retry", ev.Data)
		case agent2.EventTask:
			sendEvent("task", ev.Data)
		case agent2.EventPlan:
			sendEvent("plan", ev.Data)
		case agent2.EventAskUser:
			sendEvent("ask_user", ev.Data)
		case agent2.EventDryRun:
			sendEvent("dryrun", ev.Data)
		case agent2.EventCost:
			sendEvent("cost", ev.Data)
		case agent2.EventLesson:
			sendEvent("lesson", ev.Data)
		case agent2.EventSubAgent:
			sendEvent("subagent", ev.Data)
		case agent2.EventTodo:
			sendEvent("todo", ev.Data)
		case agent2.EventRunState:
			if st, ok := ev.Data.(agent2.RunStatus); ok {
				s.presenterRunState(st)
			}
			sendEvent("run_state", ev.Data)
		case agent2.EventQueue:
			sendEvent("queue", ev.Data)
		case agent2.EventPreempt:
			if data, ok := ev.Data.(agent2.PreemptEventData); ok {
				s.presenterPreempted(data)
			}
			sendEvent("preempt", ev.Data)
		case agent2.EventQueueDeferred:
			// 本轮结束但排队消息未被消费（模型错误/中断/预算等）：
			// core 已把剩余项随事件回吐且仍留在队列里，前端据此
			// 保留排队提示（不丢），下一轮发送时一并续跑。
			if data, ok := ev.Data.(agent2.QueueDeferredEventData); ok {
				s.presenterQueueDeferred(data)
				sendEvent("queue_deferred", queueDeferredPayload(data))
			}
		case agent2.EventTrace:
			sendEvent("trace", ev.Data)
		}
	})
	defer func() {
		unsub()
		s.unbindActiveStream(streamID)
		// 不清队列：未消费的排队输入由 core queue_deferred 回吐并
		// 保留在队列里等续跑（模型错误/中断时尤其不能静默丢弃）；
		// 用户放弃排队走显式 POST /api/chat/queue/clear。
	}()

	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Minute)
	defer cancel()

	// 登记铃铛运行态（kind=chat，可经铃铛/POST /api/chat/stop 取消）。
	// 铃铛取消定向本轮 chatRunID：本轮已结束/已切换到新一轮时
	// StopChatRunID 校验不匹配直接返回 false，绝不误杀后来者。
	runStarted := time.Now()
	chatRunID := fmt.Sprintf("chat_%d", streamID)
	ctx = withRunID(ctx, chatRunID)
	s.chatRunMu.Lock()
	s.chatRunID = chatRunID
	s.chatRunCancel = cancel
	s.chatRunCtx = ctx
	s.chatRunMu.Unlock()
	s.startPresenterTurn(s.agent.CurrentSessionID(), chatRunID)
	unregisterBell := s.registerBellRun(BellRunning{
		ID:        chatRunID,
		Title:     truncateRunes(message, 60),
		Kind:      "chat",
		SessionID: s.agent.CurrentSessionID(),
	}, func() bool { return s.StopChatRunID(chatRunID, "铃铛取消") })
	defer func() {
		unregisterBell()
		s.chatRunMu.Lock()
		if s.chatRunID == chatRunID {
			s.chatRunID = ""
			s.chatRunCancel = nil
			s.chatRunCtx = nil
		}
		s.chatRunMu.Unlock()
	}()

	output, err := s.runAgent(ctx, message, func() (string, error) {
		return s.agent.RunStreamWithAttachments(ctx, message, attachments, func(chunk string) {
			if chunk != "" {
				talkingMu.Lock()
				needSet := !isTalking
				if needSet {
					isTalking = true
				}
				talkingMu.Unlock()
				if needSet {
					s.SetPetState("talking", "正在回复你…", "", "")
				}
			}
			sendEvent("chunk", map[string]string{"text": chunk})
		})
	})
	// 空白回合兜底：done 但无任何文本、无工具执行 = 模型空转/网关
	// 截断，绝不静默成功（core 新版已按 empty_response 报错，此处
	// 防旧 core/中间件吞错）。半截文本后空转由 core 分类错误覆盖。
	blankTurn := err == nil && strings.TrimSpace(output) == "" && !toolSeen.Load()
	// 铃铛完成提醒：长任务（>=30s）完成才生成 chat_done notice，避免
	// 每轮对话都刷未读；失败无时长门槛，短任务失败也进铃铛。
	// 用户主动停止（ctx 取消）不算失败。
	stoppedByUser := err != nil && errors.Is(err, context.Canceled)
	if blankTurn {
		info := emptyChatErrorInfo()
		slog.Error("对话空白回合", "message", truncateRunes(message, 60))
		sendEvent("error", emptyChatErrorPayload())
		s.SetPetStateAction("confused", "好像出了点问题…", "", "", s.agent.CurrentSessionID(), "chat")
		s.SchedulePetIdleReset(3 * time.Second)
		s.addNotice("chat_failed", "对话执行失败："+info.Title,
			truncateRunes(message, 60)+"："+info.Suggestion, s.agent.CurrentSessionID())
	} else if err != nil && !stoppedByUser {
		info := classifyChatError(err)
		slog.Error("对话流式执行失败", "err", err, "category", info.Category)
		sendEvent("error", chatErrorPayload(err))
		s.SetPetStateAction("confused", "好像出了点问题…", "", "", s.agent.CurrentSessionID(), "chat")
		s.SchedulePetIdleReset(3 * time.Second)
		s.addNotice("chat_failed", "对话执行失败："+info.Title,
			truncateRunes(message, 60)+"："+info.Suggestion, s.agent.CurrentSessionID())
	} else if err != nil {
		sendEvent("error", chatErrorPayload(err))
	}
	s.callHost("tray.status", map[string]any{"tooltip": "Flintway"})
	if err == nil && !blankTurn {
		s.callHost("notify.send", map[string]any{
			"title":             "Flintway 任务已完成",
			"body":              "点击查看执行结果",
			"only_if_unfocused": true,
		})
		s.SetPetStateAction("celebrating", "搞定啦！", "", "", s.agent.CurrentSessionID(), "chat")
		s.SchedulePetIdleReset(3 * time.Second)
		s.CaptureMemoryCandidatesAsync(s.agent.CurrentSessionID(), message)
		if time.Since(runStarted) >= 30*time.Second {
			s.addNotice("chat_done", "对话任务已完成", truncateRunes(message, 80), s.agent.CurrentSessionID())
		}
	}
	// presenter 终局：错误卡（人话+建议+原始引用）与轮次结局
	// 走投影下发，前端错误卡薄渲染；chat:error 保留兼容旧客户端。
	switch {
	case blankTurn:
		s.presenterErrorRaised(chatRunID, emptyChatErrorInfo())
		s.presenterTurnFinished(presenter.OutcomeModelError, "empty_response")
	case err != nil && stoppedByUser:
		s.presenterErrorRaised(chatRunID, classifyChatError(err))
		s.presenterTurnFinished(presenter.OutcomeInterrupted, "用户停止")
	case err != nil:
		info := classifyChatError(err)
		s.presenterErrorRaised(chatRunID, info)
		s.presenterTurnFinished(presenter.OutcomeModelError, info.Category)
	default:
		s.presenterTurnFinished(presenter.OutcomeCompleted, "")
	}
	sendEvent("metrics", s.agent.GetMetrics())
	sendEvent("context", map[string]int{
		"tokens":     s.contextTokens(),
		"max_tokens": s.agent.MaxContextTokens,
	})
	// queued 带权威剩余排队数：queue_deferred 事件万一丢失，
	// 前端也能据 done 对账保留排队提示，不把保留消息显示成已消失。
	sendEvent("done", map[string]interface{}{
		"ok":     err == nil && !blankTurn,
		"queued": s.agent.QueuedCount(),
	})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	const maxSize = 20 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxSize)
	if err := r.ParseMultipartForm(maxSize); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "上传文件过大或解析失败: " + err.Error()})
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "没有文件"})
		return
	}
	type uploadResponse struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		Mime string `json:"mime"`
		Text string `json:"text,omitempty"`
	}
	var results []uploadResponse
	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			writeInternalError(w, "打开上传文件失败", err)
			return
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			writeInternalError(w, "读取上传文件失败", err)
			return
		}
		mimeType := mime.TypeByExtension(filepath.Ext(fh.Filename))
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		b64 := base64.StdEncoding.EncodeToString(data)
		var textContent string
		if len(data) <= 256*1024 && !strings.HasPrefix(mimeType, "image/") && utf8.Valid(data) && !strings.ContainsRune(string(data), '\x00') {
			textContent = string(data)
		}
		results = append(results, uploadResponse{
			URL:  "data:" + mimeType + ";base64," + b64,
			Name: fh.Filename,
			Mime: mimeType,
			Text: textContent,
		})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"files": results})
}

func (s *Server) handlePlanApprove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlanID   string `json:"plan_id"`
		Approved bool   `json:"approved"`
		Feedback string `json:"feedback"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	s.confirmMu.Lock()
	ch, ok := s.planApprovals[req.PlanID]
	if ok {
		delete(s.planApprovals, req.PlanID)
	}
	s.confirmMu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "规划审批请求已过期或不存在"})
		return
	}
	s.unregisterApproval(req.PlanID)
	ch <- planDecision{Approved: req.Approved, Feedback: req.Feedback}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAskUserSubmit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AskID   string            `json:"ask_id"`
		Answers map[string]string `json:"answers"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return
	}
	s.confirmMu.Lock()
	ch, ok := s.askUsers[req.AskID]
	if ok {
		delete(s.askUsers, req.AskID)
	}
	s.confirmMu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "提问请求已过期或不存在"})
		return
	}
	s.unregisterApproval(req.AskID)
	ch <- agent2.AskUserResponse{Answers: req.Answers}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// injectedEventPayload 构造 chat:injected 事件载荷。必须带 mode：主人模式
// 打断时 core 对同一新消息还会发 EventPreempt，前端据 mode=preempt 忽略
// 本事件、只由 preempt handler 建条目，避免新提问重复出现两次。
func injectedEventPayload(in agent2.QueuedInput) map[string]interface{} {
	return map[string]interface{}{
		"id":          in.ID,
		"mode":        string(in.Mode),
		"message":     in.Message,
		"attachments": in.Attachments,
	}
}

// queueDeferredPayload 构造 chat:queue_deferred 事件载荷：剩余排队项
// 逐条带 id+mode+message 供前端对账，queued 为总数。项仍留在 core
// 队列里，下一轮 Run 会消费续跑；前端只负责可见提示与计数，绝不
// 在本轮结束时把它们当已发送清掉。
func queueDeferredPayload(data agent2.QueueDeferredEventData) map[string]interface{} {
	items := make([]map[string]interface{}, 0, len(data.Items))
	for _, in := range data.Items {
		items = append(items, map[string]interface{}{
			"id":      in.ID,
			"mode":    string(in.Mode),
			"message": in.Message,
		})
	}
	return map[string]interface{}{
		"run_id": data.RunID,
		"reason": data.Reason,
		"error":  data.Error,
		"items":  items,
		"queued": len(items),
	}
}
