package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flint-way/app/internal/capability"
	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/app/internal/tools"
	"github.com/flint-way/app/internal/ui"
	agent2 "github.com/flint-way/core/agent"
	coremcp "github.com/flint-way/core/mcp"
	"github.com/flint-way/core/proactive"
	"github.com/flint-way/core/scheduler"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type confirmDecision struct {
	Approved    bool   `json:"approved"`
	Reason      string `json:"reason"`
	AlwaysAllow bool   `json:"always_allow"`
}

type confirmEntry struct {
	toolName string
	tier     string
	ch       chan confirmDecision
}

// fastL1Granted 查询核心当前会话是否已一键放行全部 L1_ELEVATED 非高危操作。
func (s *Server) fastL1Granted() bool {
	return s.agent != nil && s.agent.IsFastL1Granted()
}

// grantFastL1 调用核心一键放行全部 L1_ELEVATED 操作（不影响 L2_CRITICAL / L3_FORBIDDEN）。
func (s *Server) grantFastL1() bool {
	if s.agent == nil {
		return false
	}
	s.agent.GrantFastL1ForSession()
	return true
}

// riskTierLabel 返回风控等级的展示文案（与 UI 保持一致）。
func riskTierLabel(tier string) string {
	switch tier {
	case agent2.RiskL0Safe:
		return "安全操作"
	case agent2.RiskL1Elevated:
		return "可控风险"
	case agent2.RiskL2Critical:
		return "极高危操作"
	case agent2.RiskL3Forbidden:
		return "禁止操作"
	default:
		return "待评估"
	}
}

type planDecision struct {
	Approved bool   `json:"approved"`
	Feedback string `json:"feedback"`
}

// Server 为 Web 与 Desktop 提供统一的 HTTP REST + 结构化 SSE 接口及共享静态资源。
type Server struct {
	agent         *agent2.Agent
	mode          string
	workDir       string
	sandbox       *tools.FileSandbox
	confirmMu     sync.Mutex
	confirms      map[string]confirmEntry
	confirmID     atomic.Uint64
	planApprovals map[string]chan planDecision
	askUsers      map[string]chan agent2.AskUserResponse
	// 审批登记表（approval.go）：三类待审批统一登记，铃铛
	// needs_approval 与过期广播据此，不借道桌宠状态。
	approvals map[string]approvalEntry
	// 审批等待时长覆盖（0 = 默认；仅测试注入短时长验过期）。
	confirmTimeout time.Duration
	planTimeout    time.Duration
	askTimeout     time.Duration

	// 最近项目（工作区）列表：/api/workspace/* 维护，持久化到用户配置目录。
	// wsMu 同时保护 workDir 与 sandbox 的并发读写替换。
	wsMu       sync.Mutex
	wsProjects []string
	wsLoaded   bool

	// 活跃聊天 SSE 流槽位：InteractionHandler 常驻注册一次，交互事件投递到当前活跃流，
	// 消除多连接并发时覆写 Agent.InteractionHandler 的竞态。
	streamMu         sync.Mutex
	activeStreamID   uint64
	activeStreamSend func(eventName string, payload interface{})
	activeStreamCtx  context.Context
	streamSeq        atomic.Uint64

	// 会话扩展元数据（归档标记 + 置顶 + 项目归属 + 占位标题自动生成）：桥接层维护，不改变核心会话文件格式。
	sessMu       sync.Mutex
	sessArchived map[string]bool
	sessPinned   map[string]bool
	sessProjects map[string]string
	// sessNoticeSessions 提醒 -> 已为其新建的分析对话（铃铛/桌宠
	// 重复点击去重，跨窗口同源；持久化在 sessions_meta.json）。
	sessNoticeSessions map[string]string
	sessMetaLoaded     bool
	sessMetaFile       string // 仅测试注入：覆盖默认的 axis/sessions_meta.json 路径
	// noticeDedupMu 串行化带 dedup_key 的新建会话（查映射+建会话+
	// 记映射原子化，防两窗口同时点同一提醒建两个对话）。
	noticeDedupMu sync.Mutex

	// Project + Conversation 双轨组织模型
	projMu          sync.Mutex
	projLoaded      bool
	projectsFile    string // 仅测试注入：覆盖默认的 flintway/projects.json 路径
	projects        []ProjectSpec
	activeProjectID string

	// 模型持久化是否启用：桥接层记录，Core 的 EnableModelStore 合入后由 POST /api/models/store 点亮。
	modelStoreOn atomic.Bool

	// 桌面端原生事件广播（拖拽文件路径、工作区变更监听、快捷键等）
	nativeEvMu   sync.Mutex
	nativeSubs   map[uint64]chan RawNativeEvent
	nativeSubSeq atomic.Uint64
	nativeUnsub  func() // 常驻订阅：预演 / 成本 / 经验 / 子智能体 / todo / 运行态 → /api/native/events

	// 本地定时任务调度器与宿主引用
	sched     *scheduler.Scheduler
	schedPath string
	host      atomic.Value

	// 自动化任务中枢（feat/automation）：统一任务/历史/配方/事件触发，
	// 见 automation_tasks.go。automationPath/…Override 仅测试注入。
	automationMu                sync.Mutex
	automationStore             *automationStore
	automationPath              string
	automationCtx               context.Context
	automationStop              context.CancelFunc
	automationBootDelayOverride time.Duration
	automationPollOverride      time.Duration

	// 统一应用状态持久化（主题、字号、扩展开关、审批与任务历史、会话标签）
	appStateMu     sync.Mutex
	appStateLoaded bool
	appState       AppState
	appStatePath   string

	// 完整本地设置 settings.json（见 settings.go）
	settingsMu     sync.Mutex
	settingsLoaded bool
	settings       Settings
	// settingsExtra 保存 settings.json 里结构体不认识的未知键（手改/未来版本），
	// 落盘与 GET 时原样带回，绝不被一次保存抹掉。
	settingsExtra map[string]any
	settingsPath  string
	settingsMtime time.Time

	// Wails v3 事件推送槽位（Zero Local HTTP/SSE 模式）
	eventSinkMu sync.RWMutex
	eventSink   func(name string, data any)

	// app 侧后台任务管理器（runtime 注入；nil 时回退 core agent.Tasks，
	// 供直接构造 agent 的测试/宿主）。关闭时整树回收。
	bgTasks *tools.BackgroundTasks

	// 标准 MCP 进程与服务管理器
	mcpMu         sync.Mutex
	mcpLoaded     bool
	mcpConfigPath string
	mcpSpecs      map[string]MCPServerSpec
	mcpClients    map[string]*mcpRuntimeEntry
	// MCP 启停代际（handlers_mcp.go）：每次 start/stop/delete/close
	// 递增代际并取消在途启动，迟到完成的连接按代际校验丢弃并关闭，
	// 防并发启停泄漏子进程、删除后复活。gen 表保留墓碑不删（同 id
	// 重建时防旧代际撞号）。
	mcpGen         map[string]uint64
	mcpStartCancel map[string]context.CancelFunc
	mcpClosed      bool
	// MCP 连接缝（测试注入阻塞式 fake 连接编排竞态）；nil 用真实连接。
	mcpConnectFn func(ctx context.Context, sp MCPServerSpec) (coremcp.Client, error)
	mcpEco       *mcpEcoState // MCP 生态层（市场/OAuth/工具权限/健康，见 mcp_eco.go）
	mcpEcoOnce   sync.Once

	// 全局 run 互斥（agent_run.go）：串行化所有 agent.Run* 入口与
	// 尾注注入/移除；promptMu 保护系统提示 pending 状态。
	agentRunMu          sync.Mutex
	promptMu            sync.Mutex
	promptRequested     bool
	lastRequestedPrompt string
	pendingPrompt       string
	pendingPromptSet    bool
	promptDrainerActive bool
	contextTokensCache  atomic.Int64
	// agentOpWaitTimeout 用户操作（新建/删除会话、切模型等）等
	// agentRunMu 的上限（0 = 默认 2s；仅测试注入短时长）。超时
	// 返回 errAgentBusy 明确反馈，绝不被长 run 无限阻塞。
	agentOpWaitTimeout time.Duration
	// 当前真正在 agentRunMu 内执行的 run 登记（铃铛 run id）：
	// Interrupt 前校验 runID 匹配，防取消已结束/排队的任务时
	// 误杀后来者（见 agent_run.go interruptRun）。
	activeRunMu    sync.Mutex
	activeRunID    string
	interruptFn    func(reason string) bool // 仅测试注入：替代 agent.Interrupt 观测调用
	pendingModelMu sync.Mutex
	pendingModel   string // run 进行中排队的切模型，run 结束后应用

	// 个人画像、长期记忆与待办中枢
	personalMu                sync.Mutex
	personalLoaded            bool
	personalDir               string
	baseSystemPrompt          string
	activeProjectInstructions string
	profile                   PersonalProfile
	memories                  []PersonalMemory
	todos                     []PersonalTodo

	// 剪贴板智能感知与目录自动归档
	autoMu         sync.Mutex
	autoLoaded     bool
	automationDir  string
	clipEnabled    bool
	lastClipHash   string
	clipHistory    []ClipboardEntry
	archiveRules   []ArchiveRule
	archiveHistory []ArchiveOperation

	// 桌面动漫伴侣行为状态机
	petMu         sync.Mutex
	petLoaded     bool
	petStatePath  string
	petState      PetState
	petLastActive time.Time

	// 本地统一检索库 (assistant.db) 与增量索引器
	assistantDB     *store.AssistantDB
	assistantDBPath string
	indexer         *PersonalIndexer

	// 反问+计划（core/interview）：懒初始化，interviewPath 仅测试注入。
	interviewMu   sync.Mutex
	interviewSvc  *interviewService
	interviewPath string

	// 铃铛（运行中任务 + 完成提醒）：bellPath 仅测试注入。
	bellMu    sync.Mutex
	bellStore *bellStore
	bellPath  string

	// 损坏 JSON 隔离（见 jsonstore.go）：待投铃铛的损坏提醒队列，
	// 以及备份改名失败、拒绝被保存覆盖的路径集合。
	corruptMu      sync.Mutex
	corruptQueue   []corruptNotice
	corruptBlocked map[string]bool
	corruptFlushMu sync.Mutex
	startedAt      time.Time
	bellCtx        context.Context
	bellStop       context.CancelFunc

	// 主动唤醒（core/proactive Engine）：Server 启动即跑，Close 停。
	proactiveMu                sync.Mutex
	proactiveEngine            *proactive.Engine
	proactiveEventTrig         *proactive.EventTrigger
	proactiveTaskTrig          *proactive.TaskDoneTrigger
	proactiveNow               func() time.Time // 仅测试注入时钟
	proactiveStorePathOverride string           // 仅测试注入投递历史路径
	completerOverride          modelCompleter   // 仅测试注入模型补全器

	// 当前 chat stream 运行登记（铃铛展示 + 停止/取消）。
	chatRunMu     sync.Mutex
	chatRunID     string
	chatRunCancel context.CancelFunc
	chatRunCtx    context.Context

	// 感知+记忆（perception.go）：默认全关，逐项授权；尾注注入不进前缀。
	percMu           sync.Mutex
	perc             perceptionState
	percCancel       context.CancelFunc
	percNow          func() time.Time // 仅测试注入时钟
	closeOnce        sync.Once        // Shutdown/Close 幂等
	percForegroundFn func() (app, title string, supported bool, err error)
	percClipboardFn  func() (string, error)
}

// New 创建统一服务实例，mode 通常为 "web" 或 "desktop"。
func New(ag *agent2.Agent, mode string) *Server {
	wd := ""
	if ag != nil && ag.WorkDir != "" {
		wd = ag.WorkDir
	}
	if wd == "" {
		wd, _ = os.Getwd()
	}
	s := &Server{
		agent:         ag,
		mode:          mode,
		workDir:       wd,
		sandbox:       tools.NewFileSandbox(wd),
		confirms:      make(map[string]confirmEntry),
		planApprovals: make(map[string]chan planDecision),
		askUsers:      make(map[string]chan agent2.AskUserResponse),
		approvals:     make(map[string]approvalEntry),
		sessArchived:  make(map[string]bool),
	}
	if ag != nil {
		ag.SetInteractionHandler(s.newInteractionHandler())
	}
	// 以下事件与具体聊天轮次无关（侧栏触发、后台子任务、成本闸门、经验沉淀），
	// 必须在服务生命周期内常驻订阅并转发到 /api/native/events，否则前端只能在
	// 聊天 SSE 期间收到它们。
	nativeEventTypes := map[agent2.EventType]bool{
		agent2.EventDryRun:        true,
		agent2.EventCost:          true,
		agent2.EventLesson:        true,
		agent2.EventSubAgent:      true,
		agent2.EventTodo:          true,
		agent2.EventRunState:      true,
		agent2.EventQueue:         true,
		agent2.EventPreempt:       true,
		agent2.EventQueueDeferred: true,
		agent2.EventSchedule:      true,
	}
	if ag != nil && ag.Events != nil {
		s.nativeUnsub = ag.Subscribe(func(ev agent2.Event) {
			if !nativeEventTypes[ev.Type] {
				return
			}
			s.EmitNativeRaw(RawNativeEvent{Type: string(ev.Type), Payload: marshalNative(ev.Data)})
		})
	}
	s.initScheduler()
	s.initAssistantStore()
	if ag != nil {
		// 能力清单兜底注入：无论 agent 从哪条路径构造（env 覆盖/测试/
		// 其它宿主），系统提示稳定前缀里都必须有清单，agent 才不会
		// 对自家功能说「不知道/没有」。已注入时 Ensure 幂等无操作。
		s.baseSystemPrompt = capability.Ensure(ag.SystemPrompt)
		if s.baseSystemPrompt != ag.SystemPrompt {
			_ = ag.SetSystemPrompt(s.baseSystemPrompt)
		}
		_ = ag.Register(&personalMemoryTool{srv: s})
		_ = ag.Register(&personalTodoTool{srv: s})
	}
	// 主动唤醒常驻后台 + 铃铛后台任务 watcher：Server 启动即跑，Close 停。
	s.startedAt = time.Now()
	s.bellCtx, s.bellStop = context.WithCancel(context.Background())
	s.startBellWatcher(s.bellCtx)
	s.startProactiveCore()
	s.startAutomation()
	s.startPerception()
	return s
}

// Close/Shutdown 见 shutdown.go（有界优雅关闭，含 agent 与子进程整树回收）。

func (s *Server) currentWorkDir() string {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.workDir
}

// CurrentWorkDir 返回当前工作区目录（供桌面宿主层使用）。
func (s *Server) CurrentWorkDir() string {
	return s.currentWorkDir()
}

func (s *Server) callHost(action string, args map[string]any) {
	if h := s.currentHost(); h != nil && h.Available() {
		_, _ = h.Call(action, args)
	}
}

// SetEventSink 注册 Wails v3 事件推送回调（如 app.Event.Emit）。
func (s *Server) SetEventSink(fn func(name string, data any)) {
	s.eventSinkMu.Lock()
	s.eventSink = fn
	s.eventSinkMu.Unlock()
}

func (s *Server) emitWailsEvent(name string, data any) {
	s.eventSinkMu.RLock()
	fn := s.eventSink
	s.eventSinkMu.RUnlock()
	if fn != nil {
		fn(name, data)
	}
}

func (s *Server) currentSandbox() *tools.FileSandbox {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.sandbox
}

func (s *Server) setWorkDir(abs string) {
	s.wsMu.Lock()
	s.workDir = abs
	s.sandbox = tools.NewFileSandbox(abs)
	s.wsMu.Unlock()
}

func (s *Server) bindActiveStream(ctx context.Context, send func(string, interface{})) uint64 {
	id := s.streamSeq.Add(1)
	s.streamMu.Lock()
	s.activeStreamID = id
	s.activeStreamSend = send
	s.activeStreamCtx = ctx
	s.streamMu.Unlock()
	return id
}

func (s *Server) unbindActiveStream(id uint64) {
	s.streamMu.Lock()
	if s.activeStreamID == id {
		s.activeStreamID = 0
		s.activeStreamSend = nil
		s.activeStreamCtx = nil
	}
	s.streamMu.Unlock()
}

func (s *Server) currentStreamSink() (func(string, interface{}), context.Context) {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	return s.activeStreamSend, s.activeStreamCtx
}

// emitInteractiveEvent 投递交互审批事件（confirm/plan/ask_user/
// approval_expired）。有活跃 chat stream 时走 stream（Wails 桥加
// chat: 前缀、HTTP 走 SSE）；无 stream（自动化/定时等后台运行）
// 时统一发 chat: 前缀 Wails 事件，与聊天内审批进前端同一队列——
// 旧实现发 native: 前缀前端无监听，后台审批卡永不出现。
// 同时给 native SSE 订阅者一份（Web 端 /api/native/events）。
func (s *Server) emitInteractiveEvent(eventName string, payload interface{}) {
	send, _ := s.currentStreamSink()
	if send != nil {
		send(eventName, payload)
		return
	}
	s.emitWailsEvent("chat:"+eventName, payload)
	s.emitNativeRaw(RawNativeEvent{Type: eventName, Payload: marshalNative(payload)})
}

func (s *Server) newInteractionHandler() agent2.InteractionHandler {
	return agent2.InteractionFuncs{
		OnConfirmTool: func(confirmCtx context.Context, call agent2.ToolCall) (bool, string) {
			cid := fmt.Sprintf("cfm_%d", s.confirmID.Add(1))
			ch := make(chan confirmDecision, 1)
			risk := s.agent.EvaluateToolRisk(call)
			now := time.Now()
			entry := approvalEntry{
				Kind: approvalKindConfirm, ID: cid, Title: call.Function.Name,
				SessionID: s.agent.CurrentSessionID(), CreatedAt: now,
				ExpiresAt: now.Add(s.confirmApprovalTimeout()),
			}
			s.confirmMu.Lock()
			s.confirms[cid] = confirmEntry{toolName: call.Function.Name, tier: risk.Tier, ch: ch}
			s.confirmMu.Unlock()
			s.registerApproval(entry)

			s.emitInteractiveEvent("confirm", map[string]interface{}{
				"confirm_id":      cid,
				"tool_call_id":    call.ID,
				"name":            call.Function.Name,
				"arguments":       call.Function.Arguments,
				"tier":            risk.Tier,
				"tier_label":      riskTierLabel(risk.Tier),
				"reason":          risk.Reason,
				"permission_mode": s.agent.GetPermissionMode(),
				"fast_l1_granted": s.fastL1Granted(),
				"expires_at":      entry.ExpiresAt.UnixMilli(),
				"background":      !s.hasActiveStream(),
			})
			s.callHost("tray.status", map[string]any{
				"tooltip": "Flintway · 等待审批 (" + call.Function.Name + ")",
			})
			s.callHost("notify.send", map[string]any{
				"title":             "Flintway 需要你的审批",
				"body":              "工具 " + call.Function.Name + " 等待确认执行",
				"only_if_unfocused": true,
			})
			s.SetPetStateAction("waiting_approval", "需要你确认："+call.Function.Name, call.Function.Name, "", s.agent.CurrentSessionID(), "approval")
			defer s.callHost("tray.status", map[string]any{"tooltip": "Flintway"})

			cleanup := func() {
				s.confirmMu.Lock()
				delete(s.confirms, cid)
				s.confirmMu.Unlock()
				s.unregisterApproval(cid)
			}
			// 不绑定聊天 stream 的 ctx：后台运行的审批不该因无关
			// 对话流结束被误杀；本轮运行取消经 confirmCtx 传播。
			select {
			case dec := <-ch:
				s.unregisterApproval(cid)
				return dec.Approved, dec.Reason
			case <-confirmCtx.Done():
				cleanup()
				s.broadcastApprovalExpired(entry, "interrupted")
				return false, "运行已中断或被新指令接管"
			case <-time.After(time.Until(entry.ExpiresAt)):
				cleanup()
				s.broadcastApprovalExpired(entry, "timeout")
				return false, "审批超时"
			}
		},
		OnApprovePlan: func(planCtx context.Context, plan string) (bool, string) {
			pid := fmt.Sprintf("plan_%d", s.confirmID.Add(1))
			ch := make(chan planDecision, 1)
			now := time.Now()
			entry := approvalEntry{
				Kind: approvalKindPlan, ID: pid, Title: "实施计划",
				SessionID: s.agent.CurrentSessionID(), CreatedAt: now,
				ExpiresAt: now.Add(s.planApprovalTimeout()),
			}
			s.confirmMu.Lock()
			s.planApprovals[pid] = ch
			s.confirmMu.Unlock()
			s.registerApproval(entry)

			s.emitInteractiveEvent("plan", map[string]interface{}{
				"plan_id":    pid,
				"phase":      "approval_required",
				"plan":       plan,
				"expires_at": entry.ExpiresAt.UnixMilli(),
				"background": !s.hasActiveStream(),
			})
			s.callHost("notify.send", map[string]any{
				"title":             "Flintway 规划待审批",
				"body":              "请确认实施计划后继续执行",
				"only_if_unfocused": true,
			})
			s.SetPetStateAction("waiting_approval", "计划已就绪，请审批~", "", "", s.agent.CurrentSessionID(), "approval")
			cleanup := func() {
				s.confirmMu.Lock()
				delete(s.planApprovals, pid)
				s.confirmMu.Unlock()
				s.unregisterApproval(pid)
			}
			select {
			case dec := <-ch:
				s.unregisterApproval(pid)
				return dec.Approved, dec.Feedback
			case <-planCtx.Done():
				cleanup()
				s.broadcastApprovalExpired(entry, "interrupted")
				return false, "运行已中断"
			case <-time.After(time.Until(entry.ExpiresAt)):
				cleanup()
				s.broadcastApprovalExpired(entry, "timeout")
				return false, "规划审批超时"
			}
		},
		OnAskUser: func(askCtx context.Context, askReq agent2.AskUserRequest) (agent2.AskUserResponse, error) {
			aid := fmt.Sprintf("ask_%d", s.confirmID.Add(1))
			ch := make(chan agent2.AskUserResponse, 1)
			now := time.Now()
			title := "交互提问"
			if len(askReq.Questions) > 0 && askReq.Questions[0].Question != "" {
				title = askReq.Questions[0].Question
			}
			entry := approvalEntry{
				Kind: approvalKindAsk, ID: aid, Title: title,
				SessionID: s.agent.CurrentSessionID(), CreatedAt: now,
				ExpiresAt: now.Add(s.askApprovalTimeout()),
			}
			s.confirmMu.Lock()
			s.askUsers[aid] = ch
			s.confirmMu.Unlock()
			s.registerApproval(entry)

			s.emitInteractiveEvent("ask_user", map[string]interface{}{
				"ask_id":     aid,
				"questions":  askReq.Questions,
				"expires_at": entry.ExpiresAt.UnixMilli(),
				"background": !s.hasActiveStream(),
			})
			s.callHost("notify.send", map[string]any{
				"title":             "Flintway 向你提问",
				"body":              "请回到窗口选择或输入回答",
				"only_if_unfocused": true,
			})
			s.SetPetStateAction("waiting_approval", "有个问题想问你~", "ask_user", "", s.agent.CurrentSessionID(), "approval")
			cleanup := func() {
				s.confirmMu.Lock()
				delete(s.askUsers, aid)
				s.confirmMu.Unlock()
				s.unregisterApproval(aid)
			}
			select {
			case resp := <-ch:
				s.unregisterApproval(aid)
				return resp, nil
			case <-askCtx.Done():
				cleanup()
				s.broadcastApprovalExpired(entry, "interrupted")
				return agent2.AskUserResponse{}, askCtx.Err()
			case <-time.After(time.Until(entry.ExpiresAt)):
				cleanup()
				s.broadcastApprovalExpired(entry, "timeout")
				return agent2.AskUserResponse{}, fmt.Errorf("等待用户回答超时")
			}
		},
	}
}

// Handler 返回注册了所有静态资源与 API 路由的 http.Handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	subFS, err := fs.Sub(ui.Assets, "assets")
	if err == nil {
		fileServer := http.FileServer(http.FS(subFS))
		mux.Handle("GET /assets/", fileServer)
		mux.Handle("GET /brand.svg", fileServer)
		mux.Handle("GET /brand.png", fileServer)
	}
	mux.HandleFunc("GET /{$}", s.serveAsset("assets/index.html", "text/html; charset=utf-8"))

	mux.HandleFunc("POST /api/chat/stream", s.handleChatStream)
	mux.HandleFunc("POST /api/chat/queue", s.handleChatQueue)
	mux.HandleFunc("POST /api/chat/preempt", s.handleChatPreempt)
	mux.HandleFunc("POST /api/chat/stop", s.handleChatStop)
	mux.HandleFunc("POST /api/interview/assess", s.handleInterviewAssess)
	mux.HandleFunc("POST /api/interview/start", s.handleInterviewStart)
	mux.HandleFunc("POST /api/interview/answer", s.handleInterviewAnswer)
	mux.HandleFunc("POST /api/interview/view", s.handleInterviewView)
	mux.HandleFunc("POST /api/interview/just-do-it", s.handleInterviewJustDoIt)
	mux.HandleFunc("POST /api/interview/confirm", s.handleInterviewConfirm)
	mux.HandleFunc("GET /api/bell", s.handleBellGet)
	mux.HandleFunc("POST /api/bell/tasks/{id}/cancel", s.handleBellTaskCancel)
	mux.HandleFunc("POST /api/bell/notices/read", s.handleBellNoticesRead)
	mux.HandleFunc("DELETE /api/chat/queue", s.handleChatQueueClear)
	mux.HandleFunc("GET /api/master", s.handleMasterGet)
	mux.HandleFunc("POST /api/master", s.handleMasterSet)
	mux.HandleFunc("POST /api/confirm", s.handleConfirm)
	mux.HandleFunc("POST /api/upload", s.handleUpload)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/capabilities", s.handleCapabilities)
	mux.HandleFunc("GET /api/app/state", s.handleAppStateGet)
	mux.HandleFunc("PATCH /api/app/state", s.handleAppStatePatch)
	mux.HandleFunc("POST /api/app/state", s.handleAppStatePatch)
	mux.HandleFunc("POST /api/app/task-history", s.handleTaskHistoryAdd)
	mux.HandleFunc("GET /api/settings", s.handleSettingsGet)
	mux.HandleFunc("PATCH /api/settings", s.handleSettingsPatch)
	mux.HandleFunc("POST /api/settings", s.handleSettingsPatch)
	mux.HandleFunc("GET /api/extensions", s.handleExtensionsGet)
	mux.HandleFunc("POST /api/extensions/presets/{id}/toggle", s.handleExtensionPresetToggle)
	mux.HandleFunc("POST /api/extensions/tools/{name}/toggle", s.handleExtensionToolToggle)
	mux.HandleFunc("GET /api/mcp/runtimes", s.handleMCPRuntimes)
	mux.HandleFunc("POST /api/mcp/runtimes/install", s.handleMCPRuntimeInstall)
	mux.HandleFunc("GET /api/mcp/servers", s.handleMCPServersList)
	mux.HandleFunc("POST /api/mcp/servers", s.handleMCPServerUpsert)
	mux.HandleFunc("DELETE /api/mcp/servers/{id}", s.handleMCPServerDelete)
	mux.HandleFunc("POST /api/mcp/servers/{id}/start", s.handleMCPServerStart)
	mux.HandleFunc("POST /api/mcp/servers/{id}/stop", s.handleMCPServerStop)
	mux.HandleFunc("POST /api/mcp/presets/{id}/install", s.handleMCPPresetInstall)
	s.registerMCPEcoRoutes(mux) // MCP 生态：市场 / OAuth / 工具权限 / 健康重连
	mux.HandleFunc("GET /api/personal/profile", s.handlePersonalProfileGet)
	mux.HandleFunc("PUT /api/personal/profile", s.handlePersonalProfilePut)
	mux.HandleFunc("GET /api/personal/memories", s.handlePersonalMemoriesList)
	mux.HandleFunc("POST /api/personal/memories", s.handlePersonalMemoriesAdd)
	mux.HandleFunc("DELETE /api/personal/memories/{id}", s.handlePersonalMemoriesDelete)
	mux.HandleFunc("GET /api/personal/todos", s.handlePersonalTodosList)
	mux.HandleFunc("POST /api/personal/todos", s.handlePersonalTodosCreate)
	mux.HandleFunc("PUT /api/personal/todos/{id}", s.handlePersonalTodosUpdate)
	mux.HandleFunc("POST /api/personal/todos/{id}/toggle", s.handlePersonalTodosToggle)
	mux.HandleFunc("DELETE /api/personal/todos/{id}", s.handlePersonalTodosDelete)
	mux.HandleFunc("GET /api/personal/briefing", s.handlePersonalBriefing)
	mux.HandleFunc("GET /api/automation/clipboard", s.handleClipboardGet)
	mux.HandleFunc("POST /api/automation/clipboard/toggle", s.handleClipboardToggle)
	mux.HandleFunc("GET /api/clipboard/search", s.handleClipboardSearch)
	mux.HandleFunc("POST /api/clipboard/pin", s.handleClipboardPin)
	mux.HandleFunc("POST /api/clipboard/delete", s.handleClipboardDelete)
	mux.HandleFunc("POST /api/clipboard/clear", s.handleClipboardClear)
	mux.HandleFunc("GET /api/knowledge/sources", s.handleKnowledgeSourcesList)
	mux.HandleFunc("POST /api/knowledge/sources", s.handleKnowledgeSourceUpsert)
	mux.HandleFunc("DELETE /api/knowledge/sources", s.handleKnowledgeSourceDelete)
	mux.HandleFunc("POST /api/knowledge/reindex", s.handleKnowledgeReindex)
	mux.HandleFunc("GET /api/knowledge/search", s.handleKnowledgeSearch)
	mux.HandleFunc("POST /api/proactive/trigger", s.handleProactiveTrigger)
	mux.HandleFunc("GET /api/proactive/briefing", s.handleProactiveBriefing)
	mux.HandleFunc("GET /api/proactive/health", s.handleProactiveHealth)
	mux.HandleFunc("GET /api/proactive/memory-candidates", s.handleMemoryCandidatesList)
	mux.HandleFunc("POST /api/proactive/memory-candidates/resolve", s.handleMemoryCandidateResolve)
	mux.HandleFunc("GET /api/scenes", s.handleScenesList)
	mux.HandleFunc("POST /api/scenes", s.handleSceneUpsert)
	mux.HandleFunc("DELETE /api/scenes/{id}", s.handleSceneDelete)
	mux.HandleFunc("POST /api/scenes/{id}/run", s.handleSceneRun)
	mux.HandleFunc("GET /api/batch", s.handleBatchList)
	mux.HandleFunc("POST /api/batch/apply", s.handleBatchApply)
	mux.HandleFunc("POST /api/batch/undo", s.handleBatchUndo)
	mux.HandleFunc("GET /api/automation/archive/rules", s.handleArchiveRulesList)
	mux.HandleFunc("POST /api/automation/archive/rules", s.handleArchiveRuleUpsert)
	mux.HandleFunc("DELETE /api/automation/archive/rules/{id}", s.handleArchiveRuleDelete)
	mux.HandleFunc("POST /api/automation/archive/rules/{id}/run", s.handleArchiveRuleRun)
	mux.HandleFunc("POST /api/automation/archive/undo/{id}", s.handleArchiveUndo)
	mux.HandleFunc("GET /api/pet/state", s.handlePetStateGet)
	mux.HandleFunc("POST /api/pet/config", s.handlePetConfigPost)
	mux.HandleFunc("POST /api/pet/toggle", s.handlePetToggle)
	mux.HandleFunc("POST /api/pet/open", s.handlePetOpen)
	mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/cost", s.handleCost)
	mux.HandleFunc("GET /api/tools", s.handleTools)
	mux.HandleFunc("GET /api/models", s.handleModelsGet)
	mux.HandleFunc("POST /api/models", s.handleModelsSet)
	mux.HandleFunc("POST /api/models/add", s.handleModelsAdd)
	mux.HandleFunc("POST /api/models/remove", s.handleModelsRemove)
	mux.HandleFunc("GET /api/models/remote", s.handleRemoteModels)
	mux.HandleFunc("POST /api/models/sync", s.handleModelsSync)
	mux.HandleFunc("POST /api/models/fetch", s.handleModelsFetchFrom)
	mux.HandleFunc("POST /api/models/store", s.handleModelsStore)
	mux.HandleFunc("POST /api/models/groups", s.handleModelGroupUpsert)
	mux.HandleFunc("DELETE /api/models/groups/{id}", s.handleModelGroupDelete)
	mux.HandleFunc("POST /api/models/groups/{id}/fetch", s.handleModelGroupFetch)
	mux.HandleFunc("GET /api/permissions", s.handlePermissionsGet)
	mux.HandleFunc("POST /api/permissions", s.handlePermissionsSet)
	mux.HandleFunc("GET /api/projects", s.handleProjectsList)
	mux.HandleFunc("POST /api/projects", s.handleProjectImport)
	mux.HandleFunc("PUT /api/projects", s.handleProjectUpdate)
	mux.HandleFunc("DELETE /api/projects", s.handleProjectDelete)
	mux.HandleFunc("POST /api/projects/cleanup", s.handleProjectsCleanup)
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.handleSessionMessages)
	mux.HandleFunc("POST /api/sessions", s.handleNewSession)
	mux.HandleFunc("POST /api/sessions/switch", s.handleSwitchSession)
	mux.HandleFunc("POST /api/sessions/rename", s.handleRenameSession)
	mux.HandleFunc("POST /api/sessions/archive", s.handleArchiveSession)
	mux.HandleFunc("POST /api/sessions/move", s.handleMoveSession)
	mux.HandleFunc("POST /api/sessions/pin", s.handlePinSession)
	mux.HandleFunc("POST /api/sessions/rollback", s.handleRollback)
	mux.HandleFunc("DELETE /api/sessions", s.handleDeleteSession)
	mux.HandleFunc("GET /api/rag/status", s.handleRAGStatus)
	mux.HandleFunc("POST /api/rag/dir", s.handleRAGSetDir)
	mux.HandleFunc("POST /api/rag/document", s.handleRAGAddDocument)
	mux.HandleFunc("DELETE /api/rag/document", s.handleRAGDeleteDocument)
	mux.HandleFunc("GET /api/schedules", s.handleSchedulesList)
	mux.HandleFunc("POST /api/schedules", s.handleScheduleUpsert)
	mux.HandleFunc("DELETE /api/schedules/{id}", s.handleScheduleDelete)
	mux.HandleFunc("POST /api/schedules/{id}/toggle", s.handleScheduleToggle)
	mux.HandleFunc("POST /api/schedules/{id}/run", s.handleScheduleRun)
	s.registerAutomationRoutes(mux)
	mux.HandleFunc("GET /api/prompt", s.handlePromptGet)
	mux.HandleFunc("POST /api/prompt", s.handlePromptSet)
	mux.HandleFunc("GET /api/fs/tree", s.handleFSTree)
	mux.HandleFunc("GET /api/fs/files", s.handleFSFiles)
	mux.HandleFunc("GET /api/fs/read", s.handleFSRead)
	mux.HandleFunc("GET /api/fs/diff", s.handleFSDiff)

	mux.HandleFunc("GET /api/health/models", s.handleModelHealth)
	mux.HandleFunc("GET /api/cache/stats", s.handleCacheStats)
	mux.HandleFunc("DELETE /api/cache", s.handleCacheClear)
	mux.HandleFunc("GET /api/experiences", s.handleExperiencesGet)
	mux.HandleFunc("POST /api/experiences", s.handleExperiencesAdd)
	mux.HandleFunc("DELETE /api/experiences/{id}", s.handleExperiencesDelete)
	mux.HandleFunc("GET /api/checkpoints", s.handleCheckpointsList)
	mux.HandleFunc("POST /api/checkpoints", s.handleCheckpointsSave)
	mux.HandleFunc("POST /api/checkpoints/restore", s.handleCheckpointsRestore)
	mux.HandleFunc("POST /api/checkpoints/fork", s.handleCheckpointsFork)
	mux.HandleFunc("GET /api/dryrun", s.handleDryRunGet)
	mux.HandleFunc("POST /api/dryrun", s.handleDryRunSet)
	mux.HandleFunc("POST /api/dryrun/commit", s.handleDryRunCommit)
	mux.HandleFunc("POST /api/dryrun/discard", s.handleDryRunDiscard)
	mux.HandleFunc("GET /api/replay/list", s.handleReplayList)
	mux.HandleFunc("POST /api/replay/run", s.handleReplayRun)
	mux.HandleFunc("GET /api/replay/get", s.handleReplayGet)
	mux.HandleFunc("POST /api/replay/compare", s.handleReplayCompare)
	mux.HandleFunc("POST /api/replay/diff", s.handleReplayDiff)
	mux.HandleFunc("GET /api/verify", s.handleVerifyGet)
	mux.HandleFunc("POST /api/verify/reload", s.handleVerifyReload)
	mux.HandleFunc("GET /api/tasks", s.handleTasksList)
	mux.HandleFunc("GET /api/tasks/{id}", s.handleTaskStatus)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.handleTaskKill)
	mux.HandleFunc("GET /api/mode", s.handleModeGet)
	mux.HandleFunc("POST /api/mode", s.handleModeSet)
	mux.HandleFunc("POST /api/plan/approve", s.handlePlanApprove)
	mux.HandleFunc("POST /api/ask_user", s.handleAskUserSubmit)
	mux.HandleFunc("GET /api/policy/replay", s.handlePolicyReplay)
	s.registerPerceptionRoutes(mux)

	return mux
}

func (s *Server) serveAsset(assetPath, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := ui.Assets.ReadFile(assetPath)
		if err != nil {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(data)
	}
}

func readJSONBody(r *http.Request, dst interface{}) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("读取请求失败: %w", err)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("解析请求失败: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// sanitizeClientError 兜底过滤内部网络/URL/运行时错误细节，避免直接暴露给前端用户。
func sanitizeClientError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "请求已取消"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "请求处理超时，请稍后重试"
	}
	var urlErr *url.Error
	var netOpErr *net.OpError
	if errors.As(err, &urlErr) || errors.As(err, &netOpErr) {
		return "模型服务连接异常，请稍后重试"
	}
	msg := strings.TrimSpace(err.Error())
	low := strings.ToLower(msg)
	for _, kw := range []string{
		"http://", "https://", "post \"", "get \"",
		"dial tcp", "lookup ", "x509:", "tls:",
		"connection refused", "connection reset", "eof",
		"runtime error:", "goroutine ",
	} {
		if strings.Contains(low, kw) {
			return "模型服务连接异常，请稍后重试"
		}
	}
	return msg
}

// chatErrorInfo 是 chat:error 事件的结构化载荷：分类 + 人话标题 +
// 建议动作 + 脱敏原始错误。前端错误卡据此展示，禁止再把连接异常
// 一律压成「请稍后重试」丢掉分类。category 与 core
// agent.ModelErrorCategory 同口径（跨端契约）。
type chatErrorInfo struct {
	Category   string `json:"category"`
	Title      string `json:"title"`
	Suggestion string `json:"suggestion"`
	Detail     string `json:"detail,omitempty"`
	StatusCode int    `json:"status_code,omitempty"`
}

// chatErrorPayload 构造 chat:error 载荷。error 字段保留兼容旧前端
// （人话标题 + 友好文案），新字段供错误卡分层展示。
func chatErrorPayload(err error) map[string]interface{} {
	info := classifyChatError(err)
	return map[string]interface{}{
		"error":       info.Title + "：" + sanitizeClientError(err),
		"category":    info.Category,
		"title":       info.Title,
		"suggestion":  info.Suggestion,
		"detail":      info.Detail,
		"status_code": info.StatusCode,
	}
}

// emptyChatErrorInfo 空白回合（done 但无内容无工具）的异常载荷。
func emptyChatErrorInfo() chatErrorInfo {
	return chatErrorInfo{
		Category:   "empty_response",
		Title:      "模型没有返回内容",
		Suggestion: "模型这次没有产出任何内容，直接重试原任务即可；反复出现可切换模型。",
		Detail:     "本轮已结束，但没有收到模型文本，也没有工具执行记录",
	}
}

func emptyChatErrorPayload() map[string]interface{} {
	info := emptyChatErrorInfo()
	return map[string]interface{}{
		"error":       info.Title,
		"category":    info.Category,
		"title":       info.Title,
		"suggestion":  info.Suggestion,
		"detail":      info.Detail,
		"status_code": 0,
	}
}

var httpStatusInErrorRe = regexp.MustCompile(`HTTP (\d{3})`)

// classifyChatError 把 core 返回的错误归类。优先读 core ModelError
// 的鸭子类型接口（ErrorCategory/ModelStatusCode，core 升级后自动
// 生效）；旧 core 则从错误链与文案推断（HTTP 码/连接类关键词），
// 保证分类不丢。
func classifyChatError(err error) chatErrorInfo {
	if err == nil {
		return chatErrorInfo{Category: "unknown", Title: "模型请求失败", Suggestion: "重试原任务。"}
	}
	msg := err.Error()
	low := strings.ToLower(msg)

	category, status := "", 0
	var catIface interface{ ErrorCategory() string }
	if errors.As(err, &catIface) {
		category = catIface.ErrorCategory()
	}
	var statusIface interface{ ModelStatusCode() int }
	if errors.As(err, &statusIface) {
		status = statusIface.ModelStatusCode()
	}
	if status == 0 {
		if m := httpStatusInErrorRe.FindStringSubmatch(msg); m != nil {
			status, _ = strconv.Atoi(m[1])
		}
	}
	if category == "" || category == "unknown" {
		category = inferChatErrorCategory(err, low, status)
	}
	if status == 0 {
		status = statusForChatCategory(category)
	}
	return chatErrorInfo{
		Category:   category,
		Title:      chatErrorTitle(category, status),
		Suggestion: chatErrorSuggestion(category),
		Detail:     sanitizeErrorDetail(msg),
		StatusCode: status,
	}
}

func inferChatErrorCategory(err error, low string, status int) string {
	if errors.Is(err, context.Canceled) || strings.Contains(low, "请求已取消") {
		return "canceled"
	}
	switch {
	case status == 400:
		return "bad_request"
	case status == 401:
		return "auth"
	case status == 402:
		return "quota"
	case status == 403:
		return "forbidden"
	case status == 404:
		return "not_found"
	case status == 408:
		return "timeout"
	case status == 429:
		return "rate_limit"
	case status >= 500:
		return "server"
	}
	var urlErr *url.Error
	var netOpErr *net.OpError
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded),
		strings.Contains(low, "响应超时"), strings.Contains(low, "流式响应超时"),
		strings.Contains(low, "请求处理超时"):
		return "timeout"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case strings.Contains(low, "模型没有返回内容"), strings.Contains(low, "empty_response"):
		return "empty_response"
	case strings.Contains(low, "输出被截断"), strings.Contains(low, "truncated"),
		strings.Contains(low, "finish_reason=length"), strings.Contains(low, "finish_reason=max_tokens"):
		return "truncated"
	case strings.Contains(low, "api 密钥无效"), strings.Contains(low, "api key"):
		return "auth"
	case strings.Contains(low, "无权访问"):
		return "forbidden"
	case strings.Contains(low, "额度不足"):
		return "quota"
	case strings.Contains(low, "模型名称或接口地址"), strings.Contains(low, "不存在"):
		return "not_found"
	case strings.Contains(low, "限流"), strings.Contains(low, "过于频繁"):
		return "rate_limit"
	case errors.As(err, &urlErr), errors.As(err, &netOpErr),
		strings.Contains(low, "无法连接到"), strings.Contains(low, "意外中断"),
		strings.Contains(low, "连接异常"), strings.Contains(low, "网络异常"),
		strings.Contains(low, "connection refused"), strings.Contains(low, "connection reset"),
		strings.Contains(low, "no such host"), strings.Contains(low, "dial tcp"),
		strings.Contains(low, "x509:"), strings.Contains(low, "tls:"), strings.Contains(low, "eof"):
		return "connection"
	}
	return "unknown"
}

func statusForChatCategory(category string) int {
	switch category {
	case "bad_request":
		return 400
	case "auth":
		return 401
	case "quota":
		return 402
	case "forbidden":
		return 403
	case "not_found":
		return 404
	case "rate_limit":
		return 429
	}
	return 0
}

// chatErrorTitle 与 core agent.ModelErrorTitle 同口径。
func chatErrorTitle(category string, status int) string {
	switch category {
	case "connection":
		return "连不上模型服务"
	case "timeout":
		return "模型服务响应超时"
	case "auth":
		return "API Key 无效（401）"
	case "forbidden":
		return "无权访问该模型（403）"
	case "quota":
		return "模型账户额度不足（402）"
	case "not_found":
		return "模型或接口地址不存在（404）"
	case "rate_limit":
		return "请求被限流（429）"
	case "server":
		if status > 0 {
			return fmt.Sprintf("模型服务暂时不可用（%d）", status)
		}
		return "模型服务暂时不可用"
	case "bad_request":
		return "请求不被当前模型支持（400）"
	case "empty_response":
		return "模型没有返回内容"
	case "truncated":
		return "模型输出被截断"
	case "canceled":
		return "已停止生成"
	default:
		if status > 0 {
			return fmt.Sprintf("模型请求失败（HTTP %d）", status)
		}
		return "模型请求失败"
	}
}

// chatErrorSuggestion 与 core agent.ModelErrorSuggestion 同口径。
func chatErrorSuggestion(category string) string {
	switch category {
	case "connection":
		return "检查网络与模型服务地址（BASE_URL）后重试；服务商宕机时可切换备用模型。"
	case "timeout":
		return "稍后重试，或换一个响应更快的模型；长任务可拆小再发。"
	case "auth":
		return "到设置里检查 API Key 是否填对、是否已过期，修正后重试。"
	case "forbidden":
		return "确认该 Key 有权访问所选模型、所在地区不受限，或切换其他模型。"
	case "quota":
		return "充值或切换到免费/有额度的模型后重试。"
	case "not_found":
		return "检查模型名称与接口地址（BASE_URL）是否正确，修正后重试。"
	case "rate_limit":
		return "等一会儿再重试，或切换到其他模型分担请求。"
	case "server":
		return "上游服务暂时不可用，稍后重试；持续失败可切换备用模型。"
	case "bad_request":
		return "调整输入或附件格式后重试，或换一个支持该输入的模型。"
	case "empty_response":
		return "模型这次没有产出任何内容，直接重试原任务即可；反复出现可切换模型。"
	case "truncated":
		return "输出达到模型单次上限被截断，已生成部分不完整；可让模型分段续写、缩短要求，或换输出上限更大的模型。"
	case "canceled":
		return "需要时点重试即可继续原任务。"
	default:
		return "重试原任务；持续失败时展开原始错误排查，或切换模型。"
	}
}

var (
	errorURLRe    = regexp.MustCompile(`https?://[^\s"']+`)
	errorAPIKeyRe = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9_\-]{8,}|api[_-]?key["'=:\s]+[^\s"',}]+|bearer\s+[^\s"',}]+)`)
)

// sanitizeErrorDetail 原始错误脱敏后供前端折叠展示：URL 只留
// scheme://host（去路径/查询，防密钥与内网路径外泄），密钥打码，
// 超长截断。保留连接类细节（refused/EOF/域名）便于排查——这正是
// 旧 sanitizeClientError 一刀切压没、用户无从判断的部分。
func sanitizeErrorDetail(msg string) string {
	msg = strings.TrimSpace(msg)
	msg = errorURLRe.ReplaceAllStringFunc(msg, func(u string) string {
		if parsed, err := url.Parse(u); err == nil && parsed.Host != "" {
			return parsed.Scheme + "://" + parsed.Host
		}
		return "[接口地址]"
	})
	msg = errorAPIKeyRe.ReplaceAllString(msg, "***")
	if r := []rune(msg); len(r) > 500 {
		msg = string(r[:500]) + "…"
	}
	return msg
}

func writeInternalError(w http.ResponseWriter, op string, err error) {
	slog.Error(op, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"error": "服务器内部错误，请稍后重试"})
}
