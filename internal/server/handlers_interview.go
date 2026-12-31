package server

// 自动反问后端：接 core/interview Session 状态机。不是手动模式——
// 发送前先评估，agent 自己判断要不要反问：
//
//	POST /api/interview/assess     {goal, session_id, context?}
//	  -> {decision: direct|interview, reason, degraded?, degraded_reason?,
//	      interview_id?, stage?, question?, session_id?}
//	     一次模型调用同时产出判断+理由+（需要时）基于当前任务动态
//	     生成的 1-5 个决策点；direct 时前端直接发送，interview 时
//	     已建好访谈会话并返回首问。设置 auto_interview 关时直接
//	     direct 且不调用模型。
//	POST /api/interview/start      {goal, session_id}（兼容旧客户端：
//	     强制进入访谈，问题仍由模型动态生成）
//	POST /api/interview/answer     {interview_id, decision_id, value}
//	                               decision_id 必须与当前问题一致：重复提交
//	                               同题同值幂等返回当前视图，答错题 409。
//	POST /api/interview/view       {interview_id} -> 当前视图（409 后刷新）
//	POST /api/interview/just-do-it {interview_id}
//	  -> {interview_id, stage, question?, sheet?, plan?, reason?, session_id?}
//	     question = {decision_id, question, why, options:[{id,label,
//	     description}], terms, remaining, default}
//	POST /api/interview/confirm    {interview_id, approved, feedback}
//	  -> 确认：stage=ready + execution_prompt（可直接发给 agent 执行）
//	     否决：按 feedback 重新规划，stage 回到 confirming
//
// 没有模板题库：无模型配置/评估失败时降级为 direct 直接执行（普通
// 对话本身会澄清），响应标注 degraded + degraded_reason 供前端提示；
// 计划生成失败返回错误让用户重试或直接执行，不产出模板计划。
// 会话快照持久化到配置目录 flintway/interviews.json，可中断续问；
// 需求单确认后沉淀一条个人记忆。

import (
	"context"
	"encoding/json"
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

	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/interview"
)

var (
	errInterviewNotFound = errors.New("访谈会话不存在或已过期")
	errInterviewInvalid  = errors.New("访谈请求参数不合法")
)

// interviewStaleAnswerError 表示 decision_id 与当前问题不匹配
// （重复提交改值/答错题，HTTP 409）：答案未被记到别的题上。
type interviewStaleAnswerError struct{ CurrentDecisionID string }

func (e *interviewStaleAnswerError) Error() string {
	if e.CurrentDecisionID != "" {
		return "该题已提交或问题已更新，未把答案记到别的题上，请按当前问题重新作答"
	}
	return "该题已提交，访谈已进入下一阶段"
}

// interviewConflictError 表示当前阶段不允许该操作（HTTP 409）。
type interviewConflictError struct{ Stage string }

func (e *interviewConflictError) Error() string {
	return "当前阶段不能执行该操作: " + e.Stage
}

type interviewEntry struct {
	mu        sync.Mutex // Session 非并发安全，串行驱动
	session   *interview.Session
	sessionID string
	reason    string // 评估判定需要反问的理由，卡片上明示
}

// interviewService 是 interview 的服务层（内存 + 配置目录文件持久化）。
type interviewService struct {
	srv *Server

	mu      sync.Mutex
	entries map[string]*interviewEntry
	loaded  bool
	seq     uint64
}

func (s *Server) interviews() *interviewService {
	s.interviewMu.Lock()
	defer s.interviewMu.Unlock()
	if s.interviewSvc == nil {
		s.interviewSvc = &interviewService{
			srv:     s,
			entries: map[string]*interviewEntry{},
		}
	}
	return s.interviewSvc
}

func (s *Server) resolveInterviewPath() string {
	if s.interviewPath != "" {
		return s.interviewPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "interviews.json")
}

type persistedInterview struct {
	Snapshot  json.RawMessage `json:"snapshot"`
	SessionID string          `json:"session_id,omitempty"`
	Reason    string          `json:"reason,omitempty"`
}

func (svc *interviewService) ensureLoadedLocked() {
	if svc.loaded {
		return
	}
	svc.loaded = true
	var file map[string]persistedInterview
	if !svc.srv.loadJSONFile(svc.srv.resolveInterviewPath(), &file) {
		return
	}
	for id, p := range file {
		entry := &interviewEntry{sessionID: p.SessionID, reason: p.Reason}
		sess, err := interview.RestoreSnapshot(p.Snapshot, svc.config(entry))
		if err != nil {
			continue
		}
		entry.session = sess
		svc.entries[id] = entry
	}
}

// persist 把全部会话快照写入配置目录（只保留最近更新的 100 个）。
func (svc *interviewService) persist() {
	svc.mu.Lock()
	entries := make([]*interviewEntry, 0, len(svc.entries))
	for _, e := range svc.entries {
		entries = append(entries, e)
	}
	svc.mu.Unlock()

	type entryAt struct {
		entry     *interviewEntry
		updatedAt time.Time
	}
	stamped := make([]entryAt, 0, len(entries))
	for _, e := range entries {
		e.mu.Lock()
		stamped = append(stamped, entryAt{e, e.session.UpdatedAt})
		e.mu.Unlock()
	}
	sort.Slice(stamped, func(i, j int) bool { return stamped[i].updatedAt.After(stamped[j].updatedAt) })
	if len(stamped) > 100 {
		stamped = stamped[:100]
	}
	file := make(map[string]persistedInterview, len(stamped))
	for _, st := range stamped {
		e := st.entry
		e.mu.Lock()
		snap, err := e.session.Snapshot()
		reason := e.reason
		id := e.session.ID
		e.mu.Unlock()
		if err != nil {
			continue
		}
		file[id] = persistedInterview{Snapshot: snap, SessionID: e.sessionID, Reason: reason}
	}
	_ = svc.srv.writeJSONAtomically(svc.srv.resolveInterviewPath(), file)
}

func (svc *interviewService) get(id string) *interviewEntry {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	svc.ensureLoadedLocked()
	return svc.entries[strings.TrimSpace(id)]
}

// ---------------------------------------------------------------------------
// Planner
// ---------------------------------------------------------------------------

func (svc *interviewService) config(entry *interviewEntry) interview.Config {
	return interview.Config{
		Planner: interview.PlannerFuncs{
			OnDecompose: svc.decomposeGoal(entry),
			OnMakePlan:  svc.makePlan(entry),
		},
		MaxQuestions: 5, // 与评估产出上限一致（core MaxAssessQuestions）
		OnSheetConfirmed: func(sheet *interview.RequirementSheet) {
			// 需求单确认后沉淀到个人记忆（best-effort，不阻断确认流程）。
			if svc.srv != nil && sheet != nil {
				if _, err := svc.srv.upsertPersonalMemory("工作",
					"已确认需求："+truncateRunes(sheet.Goal, 120),
					[]string{"interview"}, "auto"); err != nil {
					slog.Error("failed to save interview memory", "error", err)
				}
			}
		},
	}
}

// decomposeGoal 强制访谈（旧 /start）时的拆解：问题只能由模型基于
// 当前任务动态生成；无模型/失败直接报错，不回退模板题库。
func (svc *interviewService) decomposeGoal(entry *interviewEntry) func(ctx context.Context, goal string) ([]interview.DecisionPoint, error) {
	return func(ctx context.Context, goal string) ([]interview.DecisionPoint, error) {
		if svc.srv.completer() == nil || !svc.srv.completer().Configured() {
			return nil, errors.New("未配置模型，无法生成贴合任务的反问问题；请先在设置→模型配置模型，或直接发送按普通对话处理")
		}
		points, err := svc.modelDecompose(ctx, goal, svc.assessContext(goal, entry.sessionID, ""))
		if err != nil {
			slog.Warn("interview 模型拆解决策点失败", "err", err)
			return nil, fmt.Errorf("生成反问问题失败：%w（可重试，或直接发送按普通对话处理）", err)
		}
		return points, nil
	}
}

// makePlan 计划只能由模型基于需求单生成；失败返回错误让用户重试或
// 直接执行，绝不产出模板计划冒充。
func (svc *interviewService) makePlan(entry *interviewEntry) func(ctx context.Context, sheet *interview.RequirementSheet) (*interview.Plan, error) {
	return func(ctx context.Context, sheet *interview.RequirementSheet) (*interview.Plan, error) {
		if svc.srv.completer() == nil || !svc.srv.completer().Configured() {
			return nil, errors.New("未配置模型，无法生成实施计划；请先在设置→模型配置模型，或放弃访谈直接执行")
		}
		feedback := ""
		if entry.session != nil {
			feedback = entry.session.Feedback
		}
		plan, err := svc.modelMakePlan(ctx, sheet, feedback)
		if err != nil {
			slog.Warn("interview 模型生成计划失败", "err", err)
			return nil, fmt.Errorf("生成实施计划失败：%w（可重试，或放弃访谈直接执行）", err)
		}
		return plan, nil
	}
}

// decisionPointSpec 评估/拆解共用的决策点 JSON 规格与生成要求。
const decisionPointSpec = `决策点格式：{"id":"英文小写下划线id","question":"问题","why":"为什么要问（一句话，点明它如何影响这个任务的结果）","importance":10,"options":[{"id":"选项id","label":"选项文案","description":"选它意味着什么（通俗话，结合本任务说）"}],"terms":{"术语":"通俗解释"},"default":"默认选项id"}
生成要求：
- 问题必须基于当前任务动态生成，问句和选项里要带本任务的具体对象/场景（如记账就问记谁的账、要不要分账、数据放哪），禁止套用与任务无关的通用模板题（如泛泛问「做到什么范围」「给谁用」「验收标准是什么」——除非把它们具体化到本任务）。
- 数量自适应：1-5 个，只问真正影响结果、且从上下文/个人记忆/项目信息推断不出的；能推断的不要问，宁可少问。
- 按重要性从高到低（importance 越大越重要）；每个问题 2-5 个选项；面向不熟悉该领域的用户，术语必须附通俗解释；default 必须是某个选项的 id。`

const assessSystemPrompt = `你是个人助理的「发送前评估」：用户刚发来一条消息，你判断应该直接做（direct），还是先反问几个关键问题、列实施计划确认后再做（interview）。

判断标准：
- interview：目标/范围/受众/约束/验收任一关键信息缺失且会实质影响结果（如只说「做个记账的东西」「帮我规划一下」）；或任务高风险/不可逆（删除数据、花钱、对外发送、发布、改重要配置）；或存在多个差异很大的做法、选错代价大。
- direct：指令明确、范围小、可逆、低风险（翻译、改写、总结已给文本、查信息、回答问题、明确的小修改）；上下文/记忆/项目信息已能补齐缺失信息；用户明说直接做/别问/你看着办；只是咨询聊天。
拿不准但影响不大时选 direct，不要为了问而问。

只输出 JSON，不要任何解释文字，格式：
{"decision":"direct 或 interview","reason":"一句话理由（说清为什么直接做/为什么要先问）","points":[决策点...]}
decision=direct 时 points 给空数组；decision=interview 时 points 给 1-5 个决策点。
` + decisionPointSpec

const decomposeSystemPrompt = `你是一个需求摸底助手。用户给出一个目标，你要拆出真正影响结果的关键决策点，逐个向用户确认。
只输出 JSON，不要任何解释文字，格式：{"points":[决策点...]}
` + decisionPointSpec

// assessResult 一次评估调用的产出（与 core interview.Assessment 同形；
// app 暂以本地类型承载，避免依赖未发布的 core 版本）。
type assessResult struct {
	Decision string // direct | interview
	Reason   string
	Points   []interview.DecisionPoint
}

// modelAssess 一次调用同时产出判断+理由+决策点。
func (svc *interviewService) modelAssess(ctx context.Context, goal, contextText string) (*assessResult, error) {
	user := "用户消息：" + goal
	if strings.TrimSpace(contextText) != "" {
		user += "\n\n【已知上下文（能从中推断的不要再问）】\n" + contextText
	}
	out, err := svc.srv.completer().Complete(ctx, assessSystemPrompt, user)
	if err != nil {
		return nil, err
	}
	raw := extractJSON(out)
	if raw == "" {
		return nil, errors.New("模型输出中没有 JSON")
	}
	var wrap struct {
		Decision  string          `json:"decision"`
		Reason    string          `json:"reason"`
		Points    json.RawMessage `json:"points"`
		Decisions json.RawMessage `json:"decisions"`
	}
	if err := json.Unmarshal([]byte(raw), &wrap); err != nil {
		return nil, err
	}
	res := &assessResult{
		Decision: strings.ToLower(strings.TrimSpace(wrap.Decision)),
		Reason:   strings.TrimSpace(wrap.Reason),
	}
	if res.Decision != "interview" {
		res.Decision = "direct"
		return res, nil
	}
	pointsRaw := wrap.Points
	if len(pointsRaw) == 0 {
		pointsRaw = wrap.Decisions
	}
	points, err := parseDecisionPoints(pointsRaw)
	if err != nil || len(points) == 0 {
		// 判定要问却没产出贴合任务的问题：不拿模板题库凑数，
		// 降为 direct，由普通对话澄清。
		res.Decision = "direct"
		return res, nil
	}
	res.Points = points
	return res, nil
}

func (svc *interviewService) modelDecompose(ctx context.Context, goal, contextText string) ([]interview.DecisionPoint, error) {
	user := "目标：" + goal
	if strings.TrimSpace(contextText) != "" {
		user += "\n\n【已知上下文（能从中推断的不要再问）】\n" + contextText
	}
	out, err := svc.srv.completer().Complete(ctx, decomposeSystemPrompt, user)
	if err != nil {
		return nil, err
	}
	raw := extractJSON(out)
	if raw == "" {
		return nil, errors.New("模型输出中没有 JSON")
	}
	if strings.HasPrefix(raw, "[") {
		return parseDecisionPoints(json.RawMessage(raw))
	}
	var wrap struct {
		Points    json.RawMessage `json:"points"`
		Decisions json.RawMessage `json:"decisions"`
	}
	if err := json.Unmarshal([]byte(raw), &wrap); err != nil {
		return nil, err
	}
	pointsRaw := wrap.Points
	if len(pointsRaw) == 0 {
		pointsRaw = wrap.Decisions
	}
	return parseDecisionPoints(pointsRaw)
}

// parseDecisionPoints 解析并收敛模型产出的决策点：去重、选项截断、
// 总数截断到 5（问题数自适应的上限）。
func parseDecisionPoints(raw json.RawMessage) ([]interview.DecisionPoint, error) {
	if len(raw) == 0 {
		return nil, errors.New("模型未产出决策点")
	}
	type optJSON struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		Description string `json:"description"`
		Explanation string `json:"explanation"`
	}
	type pointJSON struct {
		ID         string            `json:"id"`
		Question   string            `json:"question"`
		Why        string            `json:"why"`
		Importance int               `json:"importance"`
		Options    []optJSON         `json:"options"`
		Terms      map[string]string `json:"terms"`
		Default    string            `json:"default"`
	}
	var points []pointJSON
	if err := json.Unmarshal(raw, &points); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	result := make([]interview.DecisionPoint, 0, len(points))
	for _, p := range points {
		id := strings.TrimSpace(p.ID)
		question := strings.TrimSpace(p.Question)
		if id == "" || question == "" || seen[id] {
			continue
		}
		seen[id] = true
		dp := interview.DecisionPoint{
			ID:         id,
			Question:   question,
			Why:        strings.TrimSpace(p.Why),
			Importance: p.Importance,
			Terms:      p.Terms,
			Default:    strings.TrimSpace(p.Default),
		}
		for _, o := range p.Options {
			if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.Label) == "" {
				continue
			}
			expl := strings.TrimSpace(o.Description)
			if expl == "" {
				expl = strings.TrimSpace(o.Explanation)
			}
			dp.Options = append(dp.Options, interview.Option{
				ID:          strings.TrimSpace(o.ID),
				Label:       strings.TrimSpace(o.Label),
				Explanation: expl,
			})
			if len(dp.Options) >= 5 {
				break
			}
		}
		if dp.Default == "" && len(dp.Options) > 0 {
			dp.Default = dp.Options[0].ID
		}
		result = append(result, dp)
		if len(result) >= 5 {
			break
		}
	}
	if len(result) == 0 {
		return nil, errors.New("模型未产出有效决策点")
	}
	return result, nil
}

// assessContext 组装评估上下文：当前会话最近消息、所属项目、相关
// 个人记忆。能从中推断的信息评估模型就不该再问。全部 best-effort，
// 取不到就跳过，不阻断评估。
func (svc *interviewService) assessContext(goal, sessionID, extra string) string {
	s := svc.srv
	var parts []string
	if strings.TrimSpace(extra) != "" {
		parts = append(parts, "前端补充："+truncateRunes(extra, 1000))
	}
	// 项目：会话归属优先，其次当前激活项目。
	projectID := ""
	if sessionID != "" {
		_, _, projMap := s.sessionMetaSnapshot()
		projectID = projMap[sessionID]
	}
	if projectID == "" {
		projectID = s.getActiveProjectID()
	}
	if projectID != "" {
		s.projMu.Lock()
		s.loadProjectsLocked()
		if p := s.findProjectLocked(projectID); p != nil {
			line := "当前项目：" + p.Name
			if p.Path != "" {
				line += "（路径 " + p.Path + "）"
			}
			if strings.TrimSpace(p.Instructions) != "" {
				line += "；项目说明：" + truncateRunes(p.Instructions, 300)
			}
			parts = append(parts, line)
		}
		s.projMu.Unlock()
	}
	// 最近消息摘要（不含本条待评估消息，它尚未入会话）。
	if sessionID != "" && s.agent != nil {
		if msgs, err := s.agent.GetSessionMessages(sessionID); err == nil {
			var lines []string
			for _, m := range msgs {
				if (m.Role != "user" && m.Role != "assistant") || strings.TrimSpace(m.Message) == "" {
					continue
				}
				who := "用户"
				if m.Role == "assistant" {
					who = "助理"
				}
				lines = append(lines, who+"："+truncateRunes(strings.ReplaceAll(m.Message, "\n", " "), 200))
			}
			if len(lines) > 6 {
				lines = lines[len(lines)-6:]
			}
			if len(lines) > 0 {
				parts = append(parts, "当前会话最近消息：\n"+strings.Join(lines, "\n"))
			}
		}
	}
	// 相关个人记忆要点。
	if recalled := s.recallMemories(goal, 5); len(recalled) > 0 {
		var lines []string
		for _, m := range recalled {
			lines = append(lines, "- ["+m.Category+"] "+truncateRunes(m.Content, 150))
		}
		parts = append(parts, "个人记忆要点：\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n")
}

const planSystemPrompt = `你是一个实施计划助手。根据需求单生成结构化实施计划，只输出 JSON，不要任何解释文字，格式：
{"goal":"目标","in_scope":["要做的事"],"out_of_scope":["明确不做的事"],"steps":[{"title":"步骤标题","detail":"怎么做","acceptance":"这一步怎么验收"}],"tradeoffs":["取舍说明"],"acceptance":["整体验收方式"],"risks":["风险"]}
要求：步骤 3-8 步、按执行顺序、每步可独立验收；需求单中标注为默认值假设的决策要在 risks 里提示。`

func (svc *interviewService) modelMakePlan(ctx context.Context, sheet *interview.RequirementSheet, feedback string) (*interview.Plan, error) {
	user := sheet.Markdown()
	if strings.TrimSpace(feedback) != "" {
		user += "\n用户对上一版计划的反馈（请据此调整）：" + strings.TrimSpace(feedback)
	}
	out, err := svc.srv.completer().Complete(ctx, planSystemPrompt, user)
	if err != nil {
		return nil, err
	}
	raw := extractJSON(out)
	if raw == "" {
		return nil, errors.New("模型输出中没有 JSON")
	}
	var plan interview.Plan
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return nil, err
	}
	if strings.TrimSpace(plan.Goal) == "" {
		plan.Goal = sheet.Goal
	}
	steps := plan.Steps[:0]
	for _, st := range plan.Steps {
		if strings.TrimSpace(st.Title) != "" {
			steps = append(steps, st)
		}
	}
	plan.Steps = steps
	if len(plan.Steps) == 0 {
		return nil, errors.New("模型计划没有有效步骤")
	}
	return &plan, nil
}

// ---------------------------------------------------------------------------
// 响应形态与状态驱动
// ---------------------------------------------------------------------------

type interviewOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

type interviewQuestion struct {
	DecisionID string            `json:"decision_id"`
	Question   string            `json:"question"`
	Why        string            `json:"why,omitempty"`
	Options    []interviewOption `json:"options,omitempty"`
	Terms      map[string]string `json:"terms,omitempty"`
	Remaining  int               `json:"remaining"`
	Default    string            `json:"default,omitempty"`
}

type interviewResponse struct {
	// Decision/Reason/Degraded* 仅 assess 响应使用（Reason 在访谈
	// 进行中也随响应带回，卡片明示为什么先问）。
	Decision        string                      `json:"decision,omitempty"` // direct | interview
	Reason          string                      `json:"reason,omitempty"`
	Degraded        bool                        `json:"degraded,omitempty"`
	DegradedReason  string                      `json:"degraded_reason,omitempty"`
	InterviewID     string                      `json:"interview_id,omitempty"`
	Stage           string                      `json:"stage,omitempty"`
	Question        *interviewQuestion          `json:"question,omitempty"`
	Sheet           *interview.RequirementSheet `json:"sheet,omitempty"`
	Plan            *interview.Plan             `json:"plan,omitempty"`
	ExecutionPrompt string                      `json:"execution_prompt,omitempty"`
	SessionID       string                      `json:"session_id,omitempty"`
}

// viewLocked 组装响应：questioning 附当前问题（问完/达上限时 Next 自动
// 生成计划转 confirming），confirming/ready 附 sheet+plan。须持有 entry.mu。
func (svc *interviewService) viewLocked(ctx context.Context, entry *interviewEntry) (interviewResponse, error) {
	sess := entry.session
	resp := interviewResponse{
		InterviewID: sess.ID,
		Stage:       string(sess.Stage),
		Reason:      entry.reason,
		SessionID:   entry.sessionID,
	}
	if sess.Stage == interview.StageQuestioning {
		q, err := sess.Next(ctx)
		if err != nil {
			return resp, err
		}
		resp.Stage = string(sess.Stage)
		if q != nil {
			remaining := q.Total - q.Index + 1
			if remaining < 1 {
				remaining = 1
			}
			question := &interviewQuestion{
				DecisionID: q.Decision.ID,
				Question:   q.Decision.Question,
				Why:        q.Decision.Why,
				Terms:      q.Decision.Terms,
				Remaining:  remaining,
				Default:    q.Decision.Default,
			}
			for _, o := range q.Decision.Options {
				question.Options = append(question.Options, interviewOption{
					ID:          o.ID,
					Label:       o.Label,
					Description: o.Explanation,
					Explanation: o.Explanation,
				})
			}
			resp.Question = question
			return resp, nil
		}
	}
	resp.Sheet = sess.Sheet
	resp.Plan = sess.Plan
	if sess.Stage == interview.StageReady {
		// 幂等重复提交/view 刷新拿到 ready 时也带执行指令，
		// 前端可直接执行不卡在空卡片。
		resp.ExecutionPrompt = buildExecutionPrompt(sess)
	}
	return resp, nil
}

// assessModelTimeout 评估模型调用上限：前端后台静默评估 3 秒超时
// 自动直发（真机反馈发送太慢，评估不该让用户等 8 秒），后端同步
// 掐断，避免迟到结果建出无人接收的孤儿访谈。var 便于测试注入。
var assessModelTimeout = 3 * time.Second

// assess 发送前评估：设置关/无模型/评估失败一律 direct（失败标注
// degraded 供前端提示），判定 interview 时用评估产出的决策点直接
// 建访谈会话返回首问——全程一次模型调用。
func (svc *interviewService) assess(ctx context.Context, goal, sessionID, extraContext string) (interviewResponse, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return interviewResponse{}, fmt.Errorf("%w: goal 不能为空", errInterviewInvalid)
	}
	sessionID = strings.TrimSpace(sessionID)
	direct := func(reason string) interviewResponse {
		return interviewResponse{Decision: "direct", Reason: reason, SessionID: sessionID}
	}
	if !svc.srv.snapshotSettings().Agent.AutoInterview {
		return direct("自动反问已在设置中关闭"), nil
	}
	// 简单对话（问候/致谢/确认/能力询问）不跑评估模型调用：
	// 一句你好先等一次完整模型推理才发送，是真机「打招呼回复
	// 这么慢」的组成部分。判定与 core loop 直答共用同一白名单。
	if agent2.IsSimpleChatInput(goal) {
		return direct("简单对话，直接发送"), nil
	}
	if svc.srv.completer() == nil || !svc.srv.completer().Configured() {
		resp := direct("未配置模型，跳过自动反问")
		resp.Degraded = true
		resp.DegradedReason = "未配置模型，无法自动判断是否需要先确认，已直接发送；配置模型后模糊/高风险任务会先反问"
		return resp, nil
	}
	assessCtx, cancel := context.WithTimeout(ctx, assessModelTimeout)
	defer cancel()
	res, err := svc.modelAssess(assessCtx, goal, svc.assessContext(goal, sessionID, extraContext))
	if err != nil {
		slog.Warn("interview 自动反问评估失败，降级直接执行", "err", err)
		resp := direct("评估失败，直接执行")
		resp.Degraded = true
		resp.DegradedReason = "自动判断是否需要先确认失败（" + truncateRunes(err.Error(), 80) + "），已直接发送"
		return resp, nil
	}
	if res.Decision != "interview" {
		return direct(res.Reason), nil
	}
	resp, err := svc.startWithPoints(ctx, goal, sessionID, res.Points, res.Reason)
	if err != nil {
		return interviewResponse{}, err
	}
	resp.Decision = "interview"
	resp.Reason = res.Reason
	return resp, nil
}

func (svc *interviewService) start(ctx context.Context, goal, sessionID string) (interviewResponse, error) {
	return svc.startWithPoints(ctx, goal, sessionID, nil, "")
}

// startWithPoints 建访谈会话：points 非空（评估已产出）时跳过拆解
// 直接提问；为空时由 Planner 现场拆解（旧 /start 强制访谈路径）。
func (svc *interviewService) startWithPoints(ctx context.Context, goal, sessionID string, points []interview.DecisionPoint, reason string) (interviewResponse, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return interviewResponse{}, fmt.Errorf("%w: goal 不能为空", errInterviewInvalid)
	}
	svc.mu.Lock()
	svc.ensureLoadedLocked()
	svc.seq++
	id := fmt.Sprintf("iv_%d_%d", time.Now().UnixNano(), svc.seq)
	svc.mu.Unlock()

	entry := &interviewEntry{sessionID: strings.TrimSpace(sessionID), reason: reason}
	entry.session = interview.NewSession(id, goal, points, svc.config(entry))

	entry.mu.Lock()
	err := entry.session.Start(ctx)
	var resp interviewResponse
	if err == nil {
		resp, err = svc.viewLocked(ctx, entry)
	}
	entry.mu.Unlock()
	if err != nil {
		return interviewResponse{}, err
	}
	svc.mu.Lock()
	svc.entries[id] = entry
	svc.mu.Unlock()
	svc.persist()
	if svc.srv != nil {
		svc.srv.SetPetStateIfIdle("listening", "先确认几个关键问题~")
		svc.srv.SchedulePetIdleReset(8 * time.Second)
	}
	return resp, nil
}

// unstickPlanning 计划生成失败后会话可能停在 planning（旧版 core
// 不回退阶段）：有旧计划回 confirming（可再提修改意见），否则回
// questioning（Next/JustDoIt 重新触发生成），保证失败可重试。
// 须持有 entry.mu。
func unstickPlanning(entry *interviewEntry) {
	if entry.session.Stage != interview.StagePlanning {
		return
	}
	if entry.session.Plan != nil {
		entry.session.Stage = interview.StageConfirming
	} else {
		entry.session.Stage = interview.StageQuestioning
	}
}

// answer 提交一题答案。decisionID 幂等校验（防重复提交答错题）：
//   - decisionID 已答且 value 相同：重复提交，幂等返回当前视图，
//     绝不把同一答案再记到下一题；
//   - decisionID 已答但 value 不同 / 不是当前题：409 stale，
//     答案不落任何题，前端刷新当前问题后重答；
//   - decisionID 为空：400（旧客户端无幂等保护，明确拒绝）。
func (svc *interviewService) answer(ctx context.Context, id, decisionID, value string) (interviewResponse, error) {
	value = strings.TrimSpace(value)
	decisionID = strings.TrimSpace(decisionID)
	if value == "" {
		return interviewResponse{}, fmt.Errorf("%w: value 不能为空", errInterviewInvalid)
	}
	if decisionID == "" {
		return interviewResponse{}, fmt.Errorf("%w: decision_id 不能为空（请刷新问题后重新作答）", errInterviewInvalid)
	}
	entry := svc.get(id)
	if entry == nil {
		return interviewResponse{}, errInterviewNotFound
	}
	entry.mu.Lock()
	unstickPlanning(entry)
	// 已答题判定（含持久化恢复的 Answers）：同值幂等、异值 stale。
	if prev, answered := entry.session.Answers[decisionID]; answered {
		if prev.Value == value {
			resp, err := svc.viewLocked(ctx, entry)
			entry.mu.Unlock()
			if err != nil {
				return interviewResponse{}, err
			}
			return resp, nil
		}
		currentID := svc.currentDecisionIDLocked(ctx, entry)
		entry.mu.Unlock()
		return interviewResponse{}, &interviewStaleAnswerError{CurrentDecisionID: currentID}
	}
	if entry.session.Stage != interview.StageQuestioning {
		stage := string(entry.session.Stage)
		entry.mu.Unlock()
		return interviewResponse{}, &interviewConflictError{Stage: stage}
	}
	// 当前题校验：decisionID 必须是正在问的这道题。
	q, err := entry.session.Next(ctx)
	if err != nil {
		entry.mu.Unlock()
		return interviewResponse{}, err
	}
	if q == nil {
		// 问完自动出计划转 confirming：本次提交无题可答。
		stage := string(entry.session.Stage)
		entry.mu.Unlock()
		return interviewResponse{}, &interviewConflictError{Stage: stage}
	}
	if q.Decision.ID != decisionID {
		currentID := q.Decision.ID
		entry.mu.Unlock()
		return interviewResponse{}, &interviewStaleAnswerError{CurrentDecisionID: currentID}
	}
	err = entry.session.Answer(value)
	if err != nil {
		// 上一轮答完后计划生成失败：答案已落盘，本次提交视为重试出计划。
		err = entry.session.JustDoIt(ctx)
	}
	var resp interviewResponse
	if err == nil {
		resp, err = svc.viewLocked(ctx, entry)
	}
	entry.mu.Unlock()
	if err != nil {
		return interviewResponse{}, err
	}
	svc.persist()
	return resp, nil
}

// currentDecisionIDLocked 返回当前待答题 id（非 questioning 时为空）。
// 须持有 entry.mu。Next 在问完时会生成计划转阶段，此处仅 questioning 调用。
func (svc *interviewService) currentDecisionIDLocked(ctx context.Context, entry *interviewEntry) string {
	if entry.session.Stage != interview.StageQuestioning {
		return ""
	}
	q, err := entry.session.Next(ctx)
	if err != nil || q == nil {
		return ""
	}
	return q.Decision.ID
}

// view 返回当前访谈视图（answer 409 后前端刷新当前问题用）。
func (svc *interviewService) view(ctx context.Context, id string) (interviewResponse, error) {
	entry := svc.get(id)
	if entry == nil {
		return interviewResponse{}, errInterviewNotFound
	}
	entry.mu.Lock()
	unstickPlanning(entry)
	resp, err := svc.viewLocked(ctx, entry)
	entry.mu.Unlock()
	if err != nil {
		return interviewResponse{}, err
	}
	svc.persist()
	return resp, nil
}

// justDoIt 逃生口：剩余问题用默认值填充直接出计划；已在 confirming/ready
// 时幂等返回当前视图。
func (svc *interviewService) justDoIt(ctx context.Context, id string) (interviewResponse, error) {
	entry := svc.get(id)
	if entry == nil {
		return interviewResponse{}, errInterviewNotFound
	}
	entry.mu.Lock()
	unstickPlanning(entry)
	var err error
	if entry.session.Stage == interview.StageQuestioning {
		err = entry.session.JustDoIt(ctx)
	}
	var resp interviewResponse
	if err == nil {
		resp, err = svc.viewLocked(ctx, entry)
	}
	entry.mu.Unlock()
	if err != nil {
		return interviewResponse{}, err
	}
	svc.persist()
	return resp, nil
}

func (svc *interviewService) confirmPlan(ctx context.Context, id string, approved bool, feedback string) (interviewResponse, error) {
	entry := svc.get(id)
	if entry == nil {
		return interviewResponse{}, errInterviewNotFound
	}
	entry.mu.Lock()
	unstickPlanning(entry)
	if entry.session.Stage != interview.StageConfirming {
		stage := string(entry.session.Stage)
		entry.mu.Unlock()
		return interviewResponse{}, &interviewConflictError{Stage: stage}
	}
	var err error
	if approved {
		err = entry.session.ConfirmPlan()
	} else {
		err = entry.session.RejectPlan(ctx, strings.TrimSpace(feedback), true)
	}
	var resp interviewResponse
	if err == nil {
		resp, err = svc.viewLocked(ctx, entry)
	}
	if err == nil && approved {
		resp.ExecutionPrompt = buildExecutionPrompt(entry.session)
	}
	entry.mu.Unlock()
	if err != nil {
		return interviewResponse{}, err
	}
	svc.persist()
	return resp, nil
}

func buildExecutionPrompt(sess *interview.Session) string {
	var b strings.Builder
	fmt.Fprintf(&b, "请按以下已确认的需求单与实施计划执行，不要再追问澄清问题；遇到默认值假设项时按计划中的取舍处理并在结果中说明。\n\n目标：%s\n", sess.Goal)
	if sess.Sheet != nil {
		b.WriteString("\n")
		b.WriteString(sess.Sheet.Markdown())
	}
	if sess.Plan != nil {
		b.WriteString("\n")
		b.WriteString(sess.Plan.Markdown())
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// HTTP handlers
// ---------------------------------------------------------------------------

func writeInterviewError(w http.ResponseWriter, err error) {
	var conflict *interviewConflictError
	var stale *interviewStaleAnswerError
	switch {
	case errors.As(err, &stale):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": err.Error(), "code": "stale_decision",
			"current_decision_id": stale.CurrentDecisionID,
		})
	case errors.Is(err, errInterviewNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, errInterviewInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "stage": conflict.Stage})
	default:
		writeInternalError(w, "interview", err)
	}
}

func (s *Server) handleInterviewAssess(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Goal      string `json:"goal"`
		SessionID string `json:"session_id"`
		Context   string `json:"context"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	resp, err := s.interviews().assess(r.Context(), req.Goal, req.SessionID, req.Context)
	if err != nil {
		writeInterviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInterviewStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Goal      string `json:"goal"`
		SessionID string `json:"session_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	resp, err := s.interviews().start(r.Context(), req.Goal, req.SessionID)
	if err != nil {
		writeInterviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInterviewAnswer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InterviewID string `json:"interview_id"`
		DecisionID  string `json:"decision_id"`
		Value       string `json:"value"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	resp, err := s.interviews().answer(r.Context(), req.InterviewID, req.DecisionID, req.Value)
	if err != nil {
		writeInterviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInterviewView(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InterviewID string `json:"interview_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	resp, err := s.interviews().view(r.Context(), req.InterviewID)
	if err != nil {
		writeInterviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInterviewJustDoIt(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InterviewID string `json:"interview_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	resp, err := s.interviews().justDoIt(r.Context(), req.InterviewID)
	if err != nil {
		writeInterviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInterviewConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InterviewID string `json:"interview_id"`
		Approved    bool   `json:"approved"`
		Feedback    string `json:"feedback"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	resp, err := s.interviews().confirmPlan(r.Context(), req.InterviewID, req.Approved, req.Feedback)
	if err != nil {
		writeInterviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
