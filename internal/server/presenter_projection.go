package server

// presenter 投影接入（阶段 1A app 端）：app server 是当前离散
// 状态的产生端（core 产生端对接并行进行中），把审批/排队/打断/
// 步骤树/错误卡翻译成 core/presenter 的离散语义事件，经 Reducer
// 归约成 TurnView 后以 Patch 下发（chat:presenter）。前端只做薄
// 渲染，不再各写一份状态机。流式 delta（chunk/reasoning）是热
// 路径，永不进 presenter，继续走 chat:chunk 直通。
//
// 双视图槽：chat 视图承载当前聊天轮（审批/排队/步骤/错误），
// background 视图承载后台运行（自动化/定时/主动唤醒）的审批与
// 提问。分开的原因是 presenter 语义里 turn_finished 会把视图内
// 待处理审批以取消结局收口——聊天轮结束绝不能误杀后台审批。
// app 全局 agentRunMu 串行化所有 run，同一时刻至多一个运行在
// 等审批，产生时按有无活跃 chat stream 路由到对应视图即可。
//
// 引用制：presenter 只带 Ref（ID+截断预览），工具参数/计划正文/
// 排队消息全文等大块内容由 contents 侧车随信封下发（refID ->
// 内容），前端按 ref 对账渲染现有 dock 外观。快照只落 presenter
// 语义（TurnViewSnapshot），不存正文副本；重启恢复时待处理审批
// 按 presenter.Restore 语义以取消结局收口，绝不假装仍可批准。
//
// 假设（core 产生端就绪后替换）：事件由本文件适配层从现有
// interaction handler / agent 事件总线翻译；core 若直接产出
// presenter.Event，只需把 applyPresenterEvent 的调用方换掉，
// 前端契约（chat:presenter 信封 + GET /api/presenter/view）不变。

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/flint-way/core/presenter"
)

// 视图槽 ID（信封 view_id，前端按此分开对账、合并渲染队列）。
const (
	presenterViewChat       = "chat"
	presenterViewBackground = "background"
)

// presenterEnvelope 是 chat:presenter 事件载荷：增量 Patch 或
// 全量 View（二选一），contents 为本批引用内容的侧车。
type presenterEnvelope struct {
	ViewID   string                     `json:"view_id,omitempty"`
	Patches  []presenter.Patch          `json:"patches,omitempty"`
	View     *presenter.TurnView        `json:"view,omitempty"`
	Contents map[string]json.RawMessage `json:"contents,omitempty"`
}

// presenterViewsEnvelope 是 GET /api/presenter/view 的全量对账载荷。
type presenterViewsEnvelope struct {
	Views    map[string]presenter.TurnView `json:"views"`
	Contents map[string]json.RawMessage    `json:"contents,omitempty"`
}

type presenterState struct {
	mu       sync.Mutex
	reducer  *presenter.Reducer
	views    map[string]presenter.TurnView
	contents map[string]json.RawMessage
	loaded   bool
}

func (s *Server) presenter() *presenterState {
	s.presenterOnce.Do(func() {
		s.presenterSt = &presenterState{
			reducer: presenter.DefaultReducer(),
			views: map[string]presenter.TurnView{
				presenterViewChat:       presenter.NewTurnView("", ""),
				presenterViewBackground: presenter.NewTurnView("", presenterViewBackground),
			},
			contents: make(map[string]json.RawMessage),
		}
	})
	return s.presenterSt
}

func (s *Server) resolvePresenterPath() string {
	if s.presenterPath != "" {
		return s.presenterPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "presenter_snapshot.json")
}

// loadLocked 懒加载上次快照并做重启恢复（须持有 p.mu）：待处理
// 审批/提问以取消结局收口（四结局之重启恢复），已解决项保留
// 结局供前端对账。损坏快照不阻塞启动：记日志后从空视图开始，
// 失败出声不静默假装恢复成功。
func (p *presenterState) loadLocked(s *Server) {
	if p.loaded {
		return
	}
	p.loaded = true
	data, err := os.ReadFile(s.resolvePresenterPath())
	if err != nil {
		return // 首次运行无快照，正常
	}
	var doc struct {
		Views map[string]json.RawMessage `json:"views"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		slog.Warn("presenter 快照损坏，忽略并从空投影开始", "err", err)
		return
	}
	for id, raw := range doc.Views {
		if _, ok := p.views[id]; !ok {
			continue
		}
		snap, err := presenter.DecodeSnapshot(raw)
		if err != nil {
			slog.Warn("presenter 快照损坏，忽略该视图", "view", id, "err", err)
			continue
		}
		p.views[id] = snap.Restore(presenter.RestoreOptions{Now: time.Now()})
	}
}

// saveLocked 落盘双视图快照（须持有 p.mu）。只在离散状态变化
// 时调用（审批产生/结局、轮次结束、错误、deferred），不在热路径。
func (p *presenterState) saveLocked(s *Server) {
	doc := struct {
		Views map[string]json.RawMessage `json:"views"`
	}{Views: make(map[string]json.RawMessage, len(p.views))}
	for id, v := range p.views {
		snap := presenter.Snapshot(v)
		if snap.TurnID == "" {
			snap.TurnID = id
		}
		raw, err := presenter.EncodeSnapshot(snap)
		if err != nil {
			slog.Warn("presenter 快照编码失败", "view", id, "err", err)
			return
		}
		doc.Views[id] = raw
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return
	}
	path := s.resolvePresenterPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		slog.Warn("presenter 快照目录创建失败", "err", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		slog.Warn("presenter 快照写入失败", "err", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		slog.Warn("presenter 快照落盘失败", "err", err)
	}
}

// applyPresenterEvent 归约一个离散事件到指定视图并下发 Patch
// 信封。contents 为本事件新产生的引用内容（可为 nil）；persist
// 为真时同步落盘快照（审批/终局类事件，重启恢复靠它）。
func (s *Server) applyPresenterEvent(viewID string, ev presenter.Event, contents map[string]any, persist bool) {
	p := s.presenter()
	p.mu.Lock()
	p.loadLocked(s)
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	next, patches, err := p.reducer.Apply(p.views[viewID], ev)
	if err != nil {
		p.mu.Unlock()
		// 归约失败必须出声：状态机与产生端漂移时宁可日志暴露，
		// 也不静默丢弃让前端卡片与后端真相不一致。
		slog.Warn("presenter 归约失败", "view", viewID, "kind", ev.Kind, "err", err)
		return
	}
	p.views[viewID] = next
	env := presenterEnvelope{ViewID: viewID, Patches: patches}
	if len(contents) > 0 {
		env.Contents = make(map[string]json.RawMessage, len(contents))
		for id, c := range contents {
			raw, merr := json.Marshal(c)
			if merr != nil {
				continue
			}
			p.contents[id] = raw
			env.Contents[id] = raw
		}
	}
	if persist && len(patches) > 0 {
		p.saveLocked(s)
	}
	p.mu.Unlock()
	if len(patches) == 0 && len(env.Contents) == 0 {
		return
	}
	s.emitInteractiveEvent("presenter", env)
}

// presenterViewOfApproval 返回审批/提问所在视图槽（结局事件
// 路由用）；找不到时按当前有无活跃 stream 猜测（墓碑落点）。
func (s *Server) presenterViewOfApproval(id string) string {
	p := s.presenter()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(s)
	for viewID, v := range p.views {
		for _, a := range v.Approvals {
			if a.ID == id {
				return viewID
			}
		}
		for _, a := range v.Asks {
			if a.ID == id {
				return viewID
			}
		}
	}
	if s.hasActiveStream() {
		return presenterViewChat
	}
	return presenterViewBackground
}

// startPresenterTurn 开新一轮 chat 投影：重置轮次级状态（步骤/
// 错误/结局），保留未消费排队项（deferred 续跑）与仍待处理的
// 审批/提问（上一轮异常死亡未收口时不静默丢卡，其结局由
// interaction handler 的 ctx 取消/超时事件随后收口）。
// 下发全量 View 供前端对账。
func (s *Server) startPresenterTurn(sessionID, turnID string) {
	p := s.presenter()
	p.mu.Lock()
	p.loadLocked(s)
	old := p.views[presenterViewChat]
	next := presenter.NewTurnView(sessionID, turnID)
	next.Revision = old.Revision + 1
	next.StartedAt = time.Now()
	for _, a := range old.Approvals {
		if a.Status == presenter.ApprovalPending {
			next.Approvals = append(next.Approvals, a)
		}
	}
	for _, a := range old.Asks {
		if a.Status == presenter.AskPending {
			next.Asks = append(next.Asks, a)
		}
	}
	for _, q := range old.Queue {
		if q.Status == presenter.QueuedWaiting || q.Status == presenter.QueuedDeferred {
			q.Status = presenter.QueuedWaiting // deferred 被新一轮接管续跑
			next.Queue = append(next.Queue, q)
		}
	}
	if len(next.Approvals) > 0 {
		next.Phase = presenter.PhaseWaitingConfirm
	}
	p.views[presenterViewChat] = next
	env := presenterEnvelope{ViewID: presenterViewChat, View: &next, Contents: p.contents}
	p.mu.Unlock()
	s.emitInteractiveEvent("presenter", env)
}

// handlePresenterView GET /api/presenter/view：前端启动/丢包
// （Patch revision 跳号）时全量对账，重启恢复后的取消结局也
// 从这里读到，不靠事件重放猜测。
func (s *Server) handlePresenterView(w http.ResponseWriter, r *http.Request) {
	p := s.presenter()
	p.mu.Lock()
	p.loadLocked(s)
	views := make(map[string]presenter.TurnView, len(p.views))
	for id, v := range p.views {
		views[id] = v.Clone()
	}
	env := presenterViewsEnvelope{Views: views, Contents: p.contents}
	p.mu.Unlock()
	writeJSON(w, http.StatusOK, env)
}
