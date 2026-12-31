import type {
  AskUserPayload,
  ConfirmPayload,
  LiveStep,
  PermissionMode,
  PlanApprovalPayload,
} from './types';

/**
 * presenter 投影前端契约（与 core/presenter JSON 同口径，跨端
 * 一致）：后端归约离散状态机（审批四结局/排队打断/步骤树/
 * 错误卡/反问卡）后以 Patch 下发，前端只做薄渲染——本文件是
 * 纯函数归约 + 派生选择器，不持有 React 状态，便于 node 回归
 * 测试。流式 delta 不在此契约内（chat:chunk 热路径直通）。
 *
 * 双视图槽：chat = 当前聊天轮，background = 后台运行审批。
 * contents 侧车按 ref ID 存大块内容（工具参数/计划正文等），
 * presenter 本体只带引用与预览。
 */

export type ApprovalStatus = 'pending' | 'approved' | 'rejected' | 'timed_out' | 'cancelled';
export type QueuedStatus = 'queued' | 'consumed' | 'deferred' | 'cleared';
export type StepStatus = 'pending' | 'in_progress' | 'done' | 'failed' | 'skipped';

export interface PresenterRef {
  kind: string;
  id: string;
  preview?: string;
  size_bytes?: number;
  missing?: boolean;
}

export interface PendingApproval {
  id: string;
  kind: 'tool' | 'plan';
  tool_name?: string;
  title: string;
  summary?: string;
  args_ref?: PresenterRef;
  risk_tier?: string;
  rememberable?: boolean;
  status: ApprovalStatus;
  reason?: string;
  remembered?: boolean;
  requested_at?: string;
  expires_at?: string;
  resolved_at?: string;
}

export interface QueuedItem {
  id: string;
  mode: 'steer' | 'inject' | 'followup' | 'preempt';
  ref?: PresenterRef;
  status: QueuedStatus;
  consumed_how?: string;
  queued_at?: string;
  resolved_at?: string;
}

export interface StepNode {
  id: string;
  parent_id?: string;
  parent_missing?: boolean;
  title: string;
  status: StepStatus;
  updated_at?: string;
}

export interface ErrorCard {
  id: string;
  category: string;
  title: string;
  suggestion?: string;
  detail_ref?: PresenterRef;
  status_code?: number;
  retryable?: boolean;
  status: 'active' | 'retried' | 'dismissed';
  raised_at?: string;
  resolved_at?: string;
}

export interface AskCard {
  id: string;
  questions: Array<{ id: string; question: string; options?: string[]; multi_select?: boolean }>;
  status: 'pending' | 'answered' | 'cancelled';
  answers?: Record<string, string>;
  asked_at?: string;
  answered_at?: string;
}

export interface PreemptState {
  at?: string;
  step?: number;
  consumed_ids?: string[];
  discarded_partial?: boolean;
  cleared_queue_count?: number;
}

export interface TurnView {
  session_id?: string;
  turn_id?: string;
  run_id?: string;
  revision: number;
  phase: string;
  outcome: string;
  step?: number;
  max_step?: number;
  reasoning: { present?: boolean; folded: boolean };
  approvals?: PendingApproval[];
  queue?: QueuedItem[];
  steps?: StepNode[];
  errors?: ErrorCard[];
  asks?: AskCard[];
  preempt?: PreemptState;
  interrupted?: boolean;
  interrupt_reason?: string;
  deferred_reason?: string;
  started_at?: string;
  finished_at?: string;
}

export interface PresenterPatch {
  revision: number;
  op: 'upsert' | 'remove' | 'meta';
  entity: 'turn' | 'approval' | 'queued' | 'step' | 'error' | 'ask';
  id?: string;
  meta?: Partial<TurnView>;
  approval?: PendingApproval;
  queued?: QueuedItem;
  step?: StepNode;
  error?: ErrorCard;
  ask?: AskCard;
}

/** contents 侧车单项：字段随 ref 类别而定（参数/计划/消息/错误详情）。 */
export interface PresenterContent {
  arguments?: string;
  tool_call_id?: string;
  tier_label?: string;
  permission_mode?: PermissionMode;
  fast_l1_granted?: boolean;
  plan?: string;
  message?: string;
  attachments?: unknown[];
  detail?: string;
  expires_at?: number;
  background?: boolean;
}

export interface PresenterEnvelope {
  view_id?: string;
  patches?: PresenterPatch[];
  view?: TurnView;
  contents?: Record<string, PresenterContent>;
}

export interface PresenterViewsPayload {
  views?: Record<string, TurnView>;
  contents?: Record<string, PresenterContent>;
}

export interface PresenterState {
  views: Record<string, TurnView>;
  contents: Record<string, PresenterContent>;
}

export const emptyPresenterState: PresenterState = { views: {}, contents: {} };

export const CHAT_VIEW = 'chat';
export const BACKGROUND_VIEW = 'background';

function upsertById<T extends { id: string }>(list: T[] | undefined, item: T): T[] {
  const out = list ? [...list] : [];
  const idx = out.findIndex((x) => x.id === item.id);
  if (idx >= 0) out[idx] = item;
  else out.push(item);
  return out;
}

function removeById<T extends { id: string }>(list: T[] | undefined, id: string): T[] {
  return (list || []).filter((x) => x.id !== id);
}

/**
 * 归约一个信封：全量 view 整组替换该视图槽；patches 按
 * revision 对账——旧/重复 revision 直接忽略（幂等），跳号
 * 返回 gap=true 由调用方请求全量对账，不猜测中间状态。
 */
export function applyPresenterEnvelope(
  state: PresenterState,
  env: PresenterEnvelope
): { state: PresenterState; gap: boolean } {
  const contents = env.contents ? { ...state.contents, ...env.contents } : state.contents;
  const viewId = env.view_id || CHAT_VIEW;
  if (env.view) {
    return {
      state: { views: { ...state.views, [viewId]: env.view }, contents },
      gap: false,
    };
  }
  const patches = env.patches || [];
  if (patches.length === 0) {
    return { state: contents === state.contents ? state : { ...state, contents }, gap: false };
  }
  const cur = state.views[viewId];
  const curRevision = cur?.revision ?? 0;
  const patchRevision = patches[0].revision;
  if (cur && patchRevision <= curRevision) {
    return { state, gap: false }; // 已应用/乱序旧包，幂等忽略
  }
  const gap = !!cur && patchRevision > curRevision + 1;
  let view: TurnView = cur
    ? { ...cur }
    : { revision: 0, phase: 'idle', outcome: 'running', reasoning: { folded: true } };
  for (const p of patches) {
    switch (p.entity) {
      case 'turn':
        if (p.meta) view = { ...view, ...p.meta };
        break;
      case 'approval':
        view.approvals =
          p.op === 'remove' ? removeById(view.approvals, p.id || '') : upsertById(view.approvals, p.approval!);
        break;
      case 'queued':
        view.queue =
          p.op === 'remove' ? removeById(view.queue, p.id || '') : upsertById(view.queue, p.queued!);
        break;
      case 'step':
        view.steps =
          p.op === 'remove' ? removeById(view.steps, p.id || '') : upsertById(view.steps, p.step!);
        break;
      case 'error':
        view.errors =
          p.op === 'remove' ? removeById(view.errors, p.id || '') : upsertById(view.errors, p.error!);
        break;
      case 'ask':
        view.asks = p.op === 'remove' ? removeById(view.asks, p.id || '') : upsertById(view.asks, p.ask!);
        break;
    }
  }
  view.revision = patchRevision;
  return { state: { views: { ...state.views, [viewId]: view }, contents }, gap };
}

/** 全量对账载荷（GET /api/presenter/view）整组替换。 */
export function applyPresenterViews(
  payload: { views?: Record<string, TurnView>; contents?: Record<string, PresenterContent> }
): PresenterState {
  return { views: payload.views || {}, contents: payload.contents || {} };
}

/* ---------- 派生选择器：投影 -> 现有 UI 载荷（外观/交互不变） ---------- */

function byRequestedAt<T extends { requested_at?: string; asked_at?: string }>(a: T, b: T): number {
  const ta = Date.parse(a.requested_at || a.asked_at || '') || 0;
  const tb = Date.parse(b.requested_at || b.asked_at || '') || 0;
  return ta - tb;
}

/** 全部待处理审批（双视图合并、按产生顺序 = 队列序）。 */
export function pendingApprovals(state: PresenterState): PendingApproval[] {
  const out: PendingApproval[] = [];
  for (const v of Object.values(state.views)) {
    for (const a of v.approvals || []) {
      if (a.status === 'pending') out.push(a);
    }
  }
  return out.sort(byRequestedAt);
}

export function pendingAsks(state: PresenterState): AskCard[] {
  const out: AskCard[] = [];
  for (const v of Object.values(state.views)) {
    for (const a of v.asks || []) {
      if (a.status === 'pending') out.push(a);
    }
  }
  return out.sort(byRequestedAt);
}

function expiresMs(iso?: string): number | undefined {
  if (!iso) return undefined;
  const t = Date.parse(iso);
  return Number.isNaN(t) ? undefined : t;
}

export function toConfirmPayload(a: PendingApproval, content?: PresenterContent): ConfirmPayload {
  return {
    confirm_id: a.id,
    tool_call_id: content?.tool_call_id,
    name: a.tool_name || a.title,
    arguments: content?.arguments ?? a.args_ref?.preview ?? '{}',
    tier: a.risk_tier,
    tier_label: content?.tier_label,
    reason: a.summary,
    permission_mode: content?.permission_mode,
    fast_l1_granted: content?.fast_l1_granted,
    expires_at: expiresMs(a.expires_at),
    background: content?.background,
  };
}

export function toPlanPayload(a: PendingApproval, content?: PresenterContent): PlanApprovalPayload {
  return {
    plan_id: a.id,
    phase: 'approval_required',
    plan: content?.plan ?? a.args_ref?.preview ?? '',
    expires_at: expiresMs(a.expires_at),
    background: content?.background,
  };
}

export function toAskPayload(a: AskCard, content?: PresenterContent): AskUserPayload {
  return {
    ask_id: a.id,
    questions: (a.questions || []).map((q) => ({
      question: q.question,
      options: q.options,
      multi_select: q.multi_select,
    })),
    expires_at: content?.expires_at,
    background: content?.background,
  };
}

/** 排队态（chat 视图）：等待数 / deferred 数 / 是否插话打断中。 */
export function queueState(state: PresenterState): {
  queuedCount: number;
  queuedDeferred: number;
  steered: boolean;
} {
  const q = state.views[CHAT_VIEW]?.queue || [];
  const waiting = q.filter((x) => x.status === 'queued');
  const deferred = q.filter((x) => x.status === 'deferred');
  return {
    queuedCount: waiting.length + deferred.length,
    queuedDeferred: deferred.length,
    steered: waiting.some((x) => x.mode === 'steer' || x.mode === 'preempt'),
  };
}

/** 步骤树 -> 现有 LiveStep 列表（根层顺序即投影顺序）。 */
export function liveSteps(state: PresenterState): LiveStep[] {
  const steps = state.views[CHAT_VIEW]?.steps || [];
  return steps.map((s) => ({ title: s.title, status: s.status }));
}

/** chat 视图最新活跃错误卡（错误卡薄渲染来源）。 */
export function activeError(state: PresenterState): ErrorCard | null {
  const errors = state.views[CHAT_VIEW]?.errors || [];
  for (let i = errors.length - 1; i >= 0; i--) {
    if (errors[i].status === 'active') return errors[i];
  }
  return null;
}

/**
 * 乐观本地收口（提交审批时先摘卡）：构造与后端同口径的
 * upsert Patch 走同一归约；后端真 Patch 到达时 revision 更大
 * 整项覆盖，失败恢复则把 pending 原项再 upsert 回去。
 */
export function optimisticApprovalPatch(
  state: PresenterState,
  approval: PendingApproval,
  status: ApprovalStatus
): PresenterEnvelope {
  const viewId =
    Object.entries(state.views).find(([, v]) => (v.approvals || []).some((a) => a.id === approval.id))?.[0] ||
    CHAT_VIEW;
  const revision = (state.views[viewId]?.revision ?? 0) + 1;
  return {
    view_id: viewId,
    patches: [
      {
        revision,
        op: 'upsert',
        entity: 'approval',
        id: approval.id,
        approval: { ...approval, status },
      },
    ],
  };
}

export function optimisticAskPatch(
  state: PresenterState,
  ask: AskCard,
  status: AskCard['status']
): PresenterEnvelope {
  const viewId =
    Object.entries(state.views).find(([, v]) => (v.asks || []).some((a) => a.id === ask.id))?.[0] ||
    CHAT_VIEW;
  const revision = (state.views[viewId]?.revision ?? 0) + 1;
  return {
    view_id: viewId,
    patches: [
      { revision, op: 'upsert', entity: 'ask', id: ask.id, ask: { ...ask, status } },
    ],
  };
}
