import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { describeDryRunPhase } from './helpers';
import { formatToolIntent } from '@/lib/toolIntent';
import { acceptOnce, shouldHandleInjected } from './injectDedup';
import type { StepMeta } from '@/lib/taskSteps';
import { useUIStore } from './uiStore';
import { useWorkbenchStore } from './workbenchStore';
import type {
  ApprovalRecord,
  AskUserPayload,
  AssistantTurnData,
  Attachment,
  ChatEntry,
  ConfirmPayload,
  CostEventData,
  DryRunEventData,
  InterviewPlan,
  InterviewResponse,
  InterviewState,
  LiveStep,
  MetricsData,
  PlanApprovalPayload,
  ProactiveMessageData,
  RequirementSheet,
  ToolCallItem,
  ToolGroup,
} from '@/lib/types';


const PROACTIVE_SEEN_STORAGE_KEY = 'flintway_proactive_seen_ids';

/** confirm 未返回 execution_prompt 时，按计划/需求单在前端合成执行指令（与 web 一致）。 */
function synthesizeExecutionPrompt(
  goal: string,
  plan?: InterviewPlan | null,
  sheet?: RequirementSheet | null
): string {
  const lines: string[] = [`请按以下已确认的实施计划执行：${plan?.goal || sheet?.goal || goal}`];
  if (sheet?.decisions?.length) {
    lines.push('', '需求单（已确认的决策）：');
    for (const d of sheet.decisions) lines.push(`- ${d.label || d.value}`);
  }
  if (sheet?.undecided?.length) {
    lines.push(`- 以下为默认值假设，如不合适可调整：${sheet.undecided.join('、')}`);
  }
  if (plan?.in_scope?.length) lines.push('', '范围（做）：', ...plan.in_scope.map((x) => `- ${x}`));
  if (plan?.out_of_scope?.length) lines.push('', '范围（不做）：', ...plan.out_of_scope.map((x) => `- ${x}`));
  if (plan?.steps?.length) {
    lines.push('', '步骤：');
    plan.steps.forEach((st, i) => {
      lines.push(`${i + 1}. ${st.title}${st.detail ? `：${st.detail}` : ''}${st.acceptance ? `（验收：${st.acceptance}）` : ''}`);
    });
  }
  if (plan?.tradeoffs?.length) lines.push('', '取舍：', ...plan.tradeoffs.map((x) => `- ${x}`));
  if (plan?.acceptance?.length) lines.push('', '验收方式：', ...plan.acceptance.map((x) => `- ${x}`));
  if (plan?.risks?.length) lines.push('', '风险：', ...plan.risks.map((x) => `- ${x}`));
  return lines.join('\n');
}

/** 事件时间归一化：ISO 字符串 / epoch 秒 / epoch 毫秒 -> 毫秒。 */
function normalizeTsMs(value: unknown): number {
  if (typeof value === 'number' && value > 0) return value < 1e12 ? value * 1000 : value;
  if (typeof value === 'string' && value) {
    const t = Date.parse(value);
    if (!Number.isNaN(t)) return t;
    const n = Number(value);
    if (n > 0) return n < 1e12 ? n * 1000 : n;
  }
  return Date.now();
}

export interface ChatContextValue {
  entries: ChatEntry[];
  busy: boolean;
  masterMode: boolean;
  toggleMasterMode: (next?: boolean) => Promise<void>;
  captureScreenshot: () => Promise<void>;
  queuedCount: number;
  steered: boolean;
  liveSteps: LiveStep[];
  /** 每步起止时刻与思考文本归属（app 层聚合，喂给右栏「任务」） */
  stepMeta: Record<number, StepMeta>;
  lastDryRun: DryRunEventData | null;
  attachments: Attachment[];
  setAttachments: React.Dispatch<React.SetStateAction<Attachment[]>>;
  uploadFiles: (files: File[]) => Promise<void>;
  pickAttachments: () => Promise<void>;
  sendMessage: (overrideText?: string) => Promise<void>;
  /** 铃铛/桌宠提醒点击路由：有源跳对应对话，无源新建对话自动发送分析 */
  openBellNotice: (notice: {
    id: string;
    title: string;
    body?: string;
    source_conversation_id?: string;
    session_id?: string;
    project_id?: string;
    prompt?: string;
  }) => Promise<void>;
  stopStreaming: () => void;
  clearQueue: () => Promise<void>;
  rollbackToTurn: (turnIndex: number) => Promise<void>;

  pendingConfirm: ConfirmPayload | null;
  /** 排队中的工具审批总数（含当前这个），停靠卡显示「还有 N 个待确认」 */
  confirmQueueCount: number;
  submitConfirm: (approved: boolean, alwaysAllow?: boolean, fastAllow?: boolean, reason?: string) => Promise<void>;
  pendingAsk: AskUserPayload | null;
  submitAsk: (answers: Record<string, string>) => Promise<void>;
  pendingPlan: PlanApprovalPayload | null;
  planQueueCount: number;
  submitPlan: (approved: boolean, feedback: string) => Promise<void>;
  approvalHistory: ApprovalRecord[];

  /** 自动反问评估中（发送前判断是否需要先确认）；可取消改直接发送 */
  assessing: boolean;
  cancelAssessAndSend: () => void;
  interview: InterviewState | null;
  /** 放弃访谈并把原目标直接发送（计划生成失败等逃生口） */
  abandonInterviewAndSend: () => Promise<void>;
  answerInterview: (value: string) => Promise<void>;
  justDoItInterview: () => Promise<void>;
  confirmInterviewPlan: (approved: boolean, feedback?: string) => Promise<void>;
  dismissInterview: () => void;
}

const ChatContext = createContext<ChatContextValue | null>(null);

export function ChatProvider({ children }: { children: React.ReactNode }) {
  const { insertIntoComposer, setActiveView, appSettings } = useUIStore();
  const {
    caps,
    callNative,
    hostAvailableRef,
    workdir,
    currentSessionId,
    loadSessions,
    loadChanges,
    loadFileTree,
    loadWorkspaceFiles,
    changeWorkspace,
    refreshMetrics,
    setMetrics,
    setContextTokens,
    setMaxContextTokens,
    setPermissionModeState,
    setFastL1Granted,
    setSessionAllowed,
    registerChatBridge,
    switchSession,
    createSession,
    previewFile,
  } = useWorkbenchStore();

  const [entries, setEntries] = useState<ChatEntry[]>([]);
  const [busy, setBusy] = useState(false);
  const [masterMode, setMasterMode] = useState(false);
  const [queuedCount, setQueuedCount] = useState(0);
  const [steered, setSteered] = useState(false);
  const [lastDryRun, setLastDryRun] = useState<DryRunEventData | null>(null);
  const [liveSteps, setLiveSteps] = useState<LiveStep[]>([]);
  const [stepMeta, setStepMeta] = useState<Record<number, StepMeta>>({});
  const liveStepsRef = useRef<LiveStep[]>([]);
  const reasoningLenRef = useRef(0);
  /** 计划步骤状态变化时记录起止时刻与思考偏移，供步骤可视化聚合。 */
  const applyLiveSteps = useCallback((next: LiveStep[]) => {
    const prev = liveStepsRef.current;
    const now = Date.now();
    setStepMeta((meta) => {
      const out = { ...meta };
      next.forEach((step, idx) => {
        const before = prev[idx]?.status;
        const cur = { ...(out[idx] || {}) };
        if (step.status === 'in_progress' && before !== 'in_progress' && cur.startedAt === undefined) {
          cur.startedAt = now;
          cur.reasoningStart = reasoningLenRef.current;
        }
        if ((step.status === 'done' || step.status === 'failed' || step.status === 'skipped') && cur.finishedAt === undefined) {
          if (cur.startedAt === undefined) {
            cur.startedAt = now;
            cur.reasoningStart = reasoningLenRef.current;
          }
          cur.finishedAt = now;
        }
        out[idx] = cur;
      });
      return out;
    });
    liveStepsRef.current = next;
    setLiveSteps(next);
  }, []);
  const resetSteps = useCallback(() => {
    liveStepsRef.current = [];
    reasoningLenRef.current = 0;
    setLiveSteps([]);
    setStepMeta({});
  }, []);
  /** 反问实施计划确认后，先把步骤清单摆到右栏「任务」，执行中再由 chat:steps 更新状态。 */
  const seedPlanSteps = useCallback(
    (plan?: InterviewPlan | null) => {
      if (!plan?.steps?.length) return;
      resetSteps();
      applyLiveSteps(
        plan.steps.map((st, i) => ({
          title: st.title,
          text: st.detail || st.acceptance || '',
          status: i === 0 ? ('in_progress' as const) : ('pending' as const),
        }))
      );
    },
    [applyLiveSteps, resetSteps]
  );
  const [attachments, setAttachments] = useState<Attachment[]>([]);

  // 审批排队：并行工具调用可能同时来多个确认，逐个处理不丢单。
  // pendingConfirm/pendingPlan 永远是队首，停靠卡/内嵌卡/右栏读同一份状态。
  const [confirmQueue, setConfirmQueue] = useState<ConfirmPayload[]>([]);
  const [pendingAsk, setPendingAsk] = useState<AskUserPayload | null>(null);
  const [planQueue, setPlanQueue] = useState<PlanApprovalPayload[]>([]);
  const pendingConfirm = confirmQueue[0] ?? null;
  const pendingPlan = planQueue[0] ?? null;
  /** 已提交的审批 id，防停靠卡/内嵌卡/右栏三处重复处理同一个 */
  const submittedApprovalIdsRef = useRef<Set<string>>(new Set());
  const [approvalHistory, setApprovalHistory] = useState<ApprovalRecord[]>([]);

  const [interview, setInterview] = useState<InterviewState | null>(null);
  const interviewRef = useRef<InterviewState | null>(null);
  interviewRef.current = interview;
  // 自动反问评估：assessing 期间 Composer 显示轻量状态；代次令牌让
  // 取消/超时后迟到的评估结果作废（Wails 桥无 abort）。
  const [assessing, setAssessing] = useState(false);
  const assessSeqRef = useRef(0);
  const assessingGoalRef = useRef('');

  const currentSessionIdRef = useRef('');
  currentSessionIdRef.current = currentSessionId;
  const proactiveSeenRef = useRef<Set<string>>(
    (() => {
      try {
        return new Set(JSON.parse(localStorage.getItem(PROACTIVE_SEEN_STORAGE_KEY) || '[]') as string[]);
      } catch {
        return new Set<string>();
      }
    })()
  );
  /** 非当前会话的主动消息先缓冲，切到该会话时并入对话流（按 id 去重）。 */
  const proactiveBufferRef = useRef<Map<string, ProactiveMessageData[]>>(new Map());

  const activeTurnIdRef = useRef<string | null>(null);
  /** injected/preempt 建条目去重（内容 -> 首次接受时间），防双事件重复提问。 */
  const injectSeenRef = useRef<Map<string, number>>(new Map());
  const turnIdxRef = useRef(0);
  const busyRef = useRef(false);
  busyRef.current = busy;

  const loadSessionMessages = useCallback(async (id: string) => {
    try {
      const data = await api.getSessionMessages(id);
      const history = data.entries || [];
      const buffered = proactiveBufferRef.current.get(id) || [];
      const fresh = buffered.filter(
        (m) => !history.some((e) => e.kind === 'proactive' && e.data.id === m.id)
      );
      setEntries([...history, ...fresh.map((m) => ({ kind: 'proactive' as const, data: m }))]);
    } catch {
      setEntries([]);
    }
  }, []);

  const defaultsAppliedRef = useRef(false);
  useEffect(() => {
    if (!appSettings || defaultsAppliedRef.current) return;
    defaultsAppliedRef.current = true;
    // settings.json 里的默认：主人模式默认关（排队），除非用户改过。
    // 自动反问无本地开关状态，发送时直接读 appSettings.agent.auto_interview。
    if (appSettings.agent.master_mode_default) {
      void api.setMasterMode(true).then((res) => setMasterMode(Boolean(res.master_mode))).catch(() => {});
    }
  }, [appSettings]);

  useEffect(() => {
    void api
      .getMasterMode()
      .then((res) => setMasterMode(Boolean(res.master_mode)))
      .catch(() => {});
    void api
      .getAppState()
      .then((st) => setApprovalHistory(st.approval_history || []))
      .catch(() => {});
  }, []);

  const toggleMasterMode = useCallback(
    async (next?: boolean) => {
      const target = typeof next === 'boolean' ? next : !masterMode;
      try {
        const res = await api.setMasterMode(target);
        setMasterMode(Boolean(res.master_mode));
        toast.success(res.master_mode ? '已开启主人模式：随时输入可立即打断重答' : '已关闭主人模式');
      } catch (e) {
        toast.error('切换主人模式失败: ' + (e as Error).message);
      }
    },
    [masterMode]
  );

  const captureScreenshot = useCallback(async () => {
    const res = await callNative('screen.capture');
    if (!res?.ok || typeof res.url !== 'string') {
      toast.error('截屏失败: ' + String(res?.error || '原生桥接不可用'));
      return;
    }
    const att: Attachment = {
      url: res.url,
      name: typeof res.name === 'string' ? res.name : 'screenshot.png',
      mime: typeof res.mime === 'string' ? res.mime : 'image/png',
      type: 'image',
    };
    setAttachments((prev) => [...prev, att].slice(0, 8));
    toast.success('已截取屏幕并添加到附件');
  }, [callNative]);

  const rollbackToTurn = useCallback(
    async (turnIndex: number) => {
      if (busy) {
        toast.info('当前有任务正在执行，请先停止');
        return;
      }
      try {
        const res = await api.rollbackSession(turnIndex);
        if (res.entries) {
          setEntries(res.entries);
        } else if (currentSessionId) {
          await loadSessionMessages(currentSessionId);
        }
        toast.success('已回退到该轮次');
      } catch (e) {
        toast.error('回退失败: ' + (e as Error).message);
      }
    },
    [busy, currentSessionId, loadSessionMessages]
  );

  const uploadFiles = useCallback(async (files: File[]) => {
    if (!files.length) return;
    try {
      const data = await api.uploadFiles(files);
      if (data.files?.length) {
        setAttachments((prev) => [...prev, ...data.files].slice(0, 8));
        toast.success(`已添加 ${data.files.length} 个附件`);
      }
    } catch (e) {
      toast.error('上传附件失败: ' + (e as Error).message);
    }
  }, []);

  const pickAttachments = useCallback(async () => {
    if (caps.nativeFiles) {
      const res = await callNative('files.pick');
      const picked = (res?.files as Attachment[] | undefined) || [];
      if (picked.length) {
        setAttachments((prev) => [...prev, ...picked].slice(0, 8));
        toast.success(`已添加 ${picked.length} 个附件`);
      }
      return;
    }
    const input = document.createElement('input');
    input.type = 'file';
    input.multiple = true;
    input.accept = 'image/*,.txt,.md,.json,.go,.py,.js,.ts,.tsx,.css,.html';
    input.onchange = () => {
      const files = Array.from(input.files || []);
      if (files.length) void uploadFiles(files);
    };
    input.click();
  }, [caps.nativeFiles, callNative, uploadFiles]);

  const clearQueue = useCallback(async () => {
    try {
      await api.clearQueue();
      setQueuedCount(0);
      setSteered(false);
    } catch {
      // ignore
    }
  }, []);

  /** 流结束统一清理：done/error/aborted 三条路径共用，busy 绝不卡死。 */
  const clearStreamState = useCallback(() => {
    activeTurnIdRef.current = null;
    setBusy(false);
    setConfirmQueue([]);
    setPendingAsk(null);
    setPlanQueue([]);
    setQueuedCount(0);
    setSteered(false);
  }, []);

  const stopStreaming = useCallback(() => {
    void api.stopChatStream().catch(() => {});
    const turnId = activeTurnIdRef.current;
    if (turnId) {
      setEntries((prev) =>
        prev.map((item) =>
          item.kind === 'assistant' && item.data.id === turnId && item.data.status === 'streaming'
            ? {
                kind: 'assistant',
                data: { ...item.data, status: 'aborted', finishedAt: Date.now() },
              }
            : item
        )
      );
    }
    // 清 activeTurnId：迟到的 chunk/done 不再命中已中止的回合，
    // 也不会误伤切换后新开的回合。
    clearStreamState();
    void loadSessions();
  }, [clearStreamState, loadSessions]);

  useEffect(() => {
    registerChatBridge({
      setEntries,
      clearLiveSteps: resetSteps,
      isBusy: () => busyRef.current,
      loadMessages: loadSessionMessages,
      stopStreaming,
    });
  }, [registerChatBridge, loadSessionMessages, resetSteps, stopStreaming]);

  useEffect(() => {
    const updateTurn = (turnId: string, updater: (t: AssistantTurnData) => AssistantTurnData) => {
      setEntries((prev) =>
        prev.map((item) =>
          item.kind === 'assistant' && item.data.id === turnId
            ? { kind: 'assistant', data: updater(item.data) }
            : item
        )
      );
    };

    const finishStream = () => {
      clearStreamState();
      void loadSessions();
    };

    const unsubs = [
      onWailsEvent<{ text?: string }>('chat:reasoning', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (turnId && typeof payload.text === 'string' && payload.text) {
          reasoningLenRef.current += payload.text.length;
          updateTurn(turnId, (t) => ({ ...t, reasoning: t.reasoning + payload.text }));
        }
      }),
      onWailsEvent<{ text?: string }>('chat:chunk', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (turnId && typeof payload.text === 'string' && payload.text) {
          updateTurn(turnId, (t) => ({ ...t, content: t.content + payload.text }));
        }
      }),
      onWailsEvent<Record<string, unknown>>('chat:tool', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (!turnId) return;
        const id = String(payload.id || `tc_${Date.now()}`);
        const name = String(payload.name || 'tool');
        const args = String(payload.arguments || '{}');
        const phase = (payload.phase as ToolCallItem['phase']) || 'start';
        const detail = typeof payload.detail === 'string' ? payload.detail : undefined;
        const brief = typeof payload.brief === 'string' ? payload.brief : '';
        const filePath = typeof payload.file_path === 'string' && payload.file_path ? payload.file_path : undefined;
        const startLine = typeof payload.start_line === 'number' ? payload.start_line : null;
        const endLine = typeof payload.end_line === 'number' ? payload.end_line : null;
        const groupKey =
          typeof payload.group_key === 'string' && payload.group_key
            ? payload.group_key
            : filePath
            ? `${name}:${filePath}`
            : `single:${id}`;
        updateTurn(turnId, (t) => {
          const groups = t.toolGroups.map((g) => ({ ...g, calls: [...g.calls] }));
          let grp = filePath
            ? groups.find((g) => g.key === groupKey)
            : groups.find((g) => g.calls.some((c) => c.id === id));
          if (!grp) {
            grp = {
              key: groupKey,
              name,
              filePath,
              startLine,
              endLine,
              calls: [],
            };
            groups.push(grp);
          } else {
            if (startLine !== null) grp.startLine = startLine;
            if (endLine !== null) grp.endLine = endLine;
          }
          const existingIdx = grp.calls.findIndex((c) => c.id === id);
          if (existingIdx >= 0) {
            const prevCall = grp.calls[existingIdx];
            grp.calls[existingIdx] = {
              ...prevCall,
              phase,
              detail: detail ?? prevCall.detail,
              arguments: args || prevCall.arguments,
              brief: brief || prevCall.brief,
              startLine: startLine ?? prevCall.startLine,
              endLine: endLine ?? prevCall.endLine,
              durationMs:
                phase === 'done' || phase === 'error' || phase === 'denied'
                  ? Date.now() - prevCall.startedAt
                  : prevCall.durationMs,
            };
          } else {
            grp.calls.push({
              id,
              name,
              arguments: args,
              phase,
              detail,
              brief,
              startLine,
              endLine,
              startedAt: Date.now(),
            });
          }
          return { ...t, toolGroups: groups };
        });
      }),
      onWailsEvent<{ message?: string; reason?: string }>('chat:failover', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (!turnId) return;
        const msg = payload.message || payload.reason || '模型重试/故障切换中…';
        updateTurn(turnId, (t) => ({
          ...t,
          retries: [...t.retries, { id: `r_${Date.now()}_${Math.random()}`, message: msg }],
        }));
      }),
      onWailsEvent<{ message?: string; reason?: string }>('chat:retry', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (!turnId) return;
        const msg = payload.message || payload.reason || '模型重试/故障切换中…';
        updateTurn(turnId, (t) => ({
          ...t,
          retries: [...t.retries, { id: `r_${Date.now()}_${Math.random()}`, message: msg }],
        }));
      }),
      onWailsEvent<{ steps?: LiveStep[] }>('chat:steps', (payload) => {
        if (Array.isArray(payload.steps)) {
          applyLiveSteps(payload.steps);
        }
      }),
      onWailsEvent('chat:fs_changed', () => {
        void loadChanges();
        void loadFileTree();
        void loadWorkspaceFiles();
      }),
      onWailsEvent<{ message?: string; mode?: string; attachments?: Attachment[] }>('chat:injected', (payload) => {
        // 主人模式打断时 core 对同一新消息还会发 chat:preempt，
        // mode=preempt 的 injected 忽略，由 preempt handler 建条目并标记旧回答。
        if (!shouldHandleInjected(payload.mode)) return;
        const msg = typeof payload.message === 'string' ? payload.message : '';
        if (msg && !acceptOnce(injectSeenRef.current, msg, Date.now())) return;
        const injAtts = payload.attachments || [];
        const finishedId = activeTurnIdRef.current;
        const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
        activeTurnIdRef.current = nextTurnId;
        turnIdxRef.current += 1;
        setQueuedCount((c) => Math.max(0, c - 1));
        setEntries((prev) => [
          ...prev.map((item) =>
            item.kind === 'assistant' && item.data.id === finishedId
              ? {
                  kind: 'assistant' as const,
                  data: { ...item.data, status: 'done' as const, finishedAt: Date.now() },
                }
              : item
          ),
          {
            kind: 'user',
            data: {
              id: `u_inj_${Date.now()}`,
              content: msg,
              attachments: injAtts,
              turnIndex: turnIdxRef.current,
            },
          },
          {
            kind: 'assistant',
            data: {
              id: nextTurnId,
              promptForRetry: msg,
              reasoning: '',
              content: '',
              toolGroups: [],
              retries: [],
              status: 'streaming',
              startedAt: Date.now(),
            },
          },
        ]);
      }),
      onWailsEvent<{ new_message?: string }>('chat:preempt', (payload) => {
        const msg = typeof payload.new_message === 'string' ? payload.new_message : '';
        if (!msg) return;
        if (!acceptOnce(injectSeenRef.current, msg, Date.now())) return;
        const finishedId = activeTurnIdRef.current;
        const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
        activeTurnIdRef.current = nextTurnId;
        turnIdxRef.current += 1;
        setEntries((prev) => [
          ...prev.map((item) =>
            item.kind === 'assistant' && item.data.id === finishedId
              ? {
                  kind: 'assistant' as const,
                  data: {
                    ...item.data,
                    status: 'aborted' as const,
                    interrupted: true,
                    finishedAt: Date.now(),
                  },
                }
              : item
          ),
          {
            kind: 'user',
            data: {
              id: `u_pre_${Date.now()}`,
              content: msg,
              attachments: [],
              turnIndex: turnIdxRef.current,
            },
          },
          {
            kind: 'assistant',
            data: {
              id: nextTurnId,
              promptForRetry: msg,
              reasoning: '',
              content: '',
              toolGroups: [],
              retries: [],
              status: 'streaming',
              startedAt: Date.now(),
            },
          },
        ]);
      }),
      onWailsEvent<ConfirmPayload>('chat:confirm', (cp) => {
        if (cp.permission_mode) setPermissionModeState(cp.permission_mode);
        if (typeof cp.fast_l1_granted === 'boolean') setFastL1Granted(cp.fast_l1_granted);
        setConfirmQueue((prev) =>
          prev.some((x) => x.confirm_id === cp.confirm_id) ? prev : [...prev, cp]
        );
      }),
      onWailsEvent<AskUserPayload>('chat:ask_user', (payload) => {
        setPendingAsk(payload);
      }),
      onWailsEvent<PlanApprovalPayload>('chat:plan', (payload) => {
        if (payload.phase === 'approval_required' && payload.plan_id) {
          setPlanQueue((prev) =>
            prev.some((x) => x.plan_id === payload.plan_id) ? prev : [...prev, payload]
          );
        }
      }),
      onWailsEvent<MetricsData>('chat:metrics', (payload) => {
        setMetrics(payload);
      }),
      onWailsEvent<{ tokens?: number; max_tokens?: number }>('chat:context', (payload) => {
        setContextTokens(Number(payload.tokens || 0));
        setMaxContextTokens(Number(payload.max_tokens || 24000));
      }),
      onWailsEvent<{
        error?: string;
        category?: string;
        title?: string;
        suggestion?: string;
        detail?: string;
        status_code?: number;
      }>('chat:error', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (turnId) {
          updateTurn(turnId, (t) => ({
            ...t,
            status: payload.category === 'canceled' ? 'aborted' : 'error',
            error: String(payload.error || payload.title || '执行出错'),
            errorDetail: {
              category: payload.category,
              title: payload.title,
              suggestion: payload.suggestion,
              detail: payload.detail,
              status_code: payload.status_code,
            },
            finishedAt: Date.now(),
          }));
        }
        // error 是终态：立即清 busy 等状态，不能只等 chat:done
        //（done 丢失时 busy 卡死会让左侧/铃铛点击全灭）。随后若
        // done 到达，turnId 已清、finishStream 幂等，无副作用。
        finishStream();
      }),
      onWailsEvent('chat:done', () => {
        const turnId = activeTurnIdRef.current;
        if (turnId) {
          updateTurn(turnId, (t) => ({
            ...t,
            status: t.status === 'error' ? 'error' : t.status === 'aborted' ? 'aborted' : 'done',
            finishedAt: Date.now(),
          }));
        }
        finishStream();
      }),
    ];
    return () => {
      unsubs.forEach((off) => off());
    };
  }, [
    clearStreamState,
    loadChanges,
    loadFileTree,
    loadSessions,
    loadWorkspaceFiles,
    setContextTokens,
    setFastL1Granted,
    setMaxContextTokens,
    setMetrics,
    setPermissionModeState,
  ]);

  const dispatchSend = useCallback(
    async (overrideText?: string) => {
      const text = (overrideText ?? '').trim();
      if (!text) return;

      const atts = [...attachments];
      setAttachments([]);

      if (busy) {
        try {
          if (masterMode) {
            await api.preemptChat(text, atts);
            toast.success('已打断当前回复，重新生成中');
          } else {
            const res = await api.queueFollowUp(text, atts);
            setQueuedCount(res.queued || 1);
            setSteered(Boolean(res.steered));
          }
        } catch (e) {
          toast.error((masterMode ? '打断失败: ' : '排队失败: ') + (e as Error).message);
        }
        return;
      }

      const turnIdx = entries.filter((e) => e.kind === 'user').length + 1;
      const userId = `u_${Date.now()}`;
      const activeTurnId = `a_${Date.now()}`;
      turnIdxRef.current = turnIdx;
      activeTurnIdRef.current = activeTurnId;

      setEntries((prev) => [
        ...prev,
        { kind: 'user', data: { id: userId, content: text, attachments: atts, turnIndex: turnIdx } },
        {
          kind: 'assistant',
          data: {
            id: activeTurnId,
            promptForRetry: text,
            reasoning: '',
            content: '',
            toolGroups: [],
            retries: [],
            status: 'streaming',
            startedAt: Date.now(),
          },
        },
      ]);

      // 不自动唤起右栏：步骤进度看对话内时间线/铃铛任务中心；
      // 仅有文件产出时才自动打开预览（见 artifact effect）。
      if (liveStepsRef.current.length === 0) resetSteps();
      setBusy(true);
      try {
        await api.startChatStream(text, atts);
      } catch (e) {
        const err = e as Error;
        activeTurnIdRef.current = null;
        setEntries((prev) =>
          prev.map((item) =>
            item.kind === 'assistant' && item.data.id === activeTurnId
              ? {
                  kind: 'assistant',
                  data: {
                    ...item.data,
                    status: 'error',
                    error: `请求失败：${err.message}`,
                    finishedAt: Date.now(),
                  },
                }
              : item
          )
        );
        setBusy(false);
        setConfirmQueue([]);
        setPendingAsk(null);
        setPlanQueue([]);
        setQueuedCount(0);
        setSteered(false);
      }
    },
    [attachments, busy, entries, masterMode, resetSteps]
  );


  /* ---------- 自动反问（interview）：发送前评估，模糊/高风险才问 ---------- */

  /** 把后端访谈响应落到卡片状态；已就绪且带执行指令时直接发出执行。 */
  const applyInterviewResponse = useCallback(
    (goal: string, res: InterviewResponse) => {
      if (res.stage === 'aborted') {
        setInterview(null);
        toast.info('访谈已结束');
        return;
      }
      if (res.stage === 'ready' && res.execution_prompt) {
        setInterview(null);
        void dispatchSend(res.execution_prompt);
        return;
      }
      setInterview({
        interviewId: res.interview_id,
        goal,
        stage: res.stage,
        question: res.question || null,
        sheet: res.sheet || null,
        plan: res.plan || null,
        reason: res.reason || interviewRef.current?.reason,
        busy: false,
      });
    },
    [dispatchSend]
  );

  /**
   * 发送前评估：一次后端调用判断 direct / interview。
   * direct（含无模型/评估失败的降级）直接发送，降级时 toast 说明；
   * interview 进入反问卡片（问题已由模型基于任务动态生成）。
   * 评估本身失败/超时也不丢消息，一律改直接发送。
   */
  const assessAndSend = useCallback(
    async (goal: string) => {
      const text = goal.trim();
      if (!text) return;
      const seq = ++assessSeqRef.current;
      assessingGoalRef.current = text;
      setAssessing(true);
      try {
        const res = await Promise.race([
          api.interviewAssess(text, currentSessionIdRef.current || undefined),
          new Promise<never>((_, reject) =>
            setTimeout(() => reject(new Error('评估超时')), 45_000)
          ),
        ]);
        if (seq !== assessSeqRef.current) return; // 已取消/超时作废
        setAssessing(false);
        if (res.decision === 'interview' && res.interview_id) {
          applyInterviewResponse(text, res);
          return;
        }
        if (res.degraded && res.degraded_reason) toast.warning(res.degraded_reason);
        await dispatchSend(text);
      } catch (e) {
        if (seq !== assessSeqRef.current) return;
        setAssessing(false);
        toast.warning(`自动判断是否需要先确认失败（${(e as Error).message}），已直接发送`);
        await dispatchSend(text);
      }
    },
    [applyInterviewResponse, dispatchSend]
  );

  /** 取消评估、直接发送（Composer 评估状态条上的按钮）。 */
  const cancelAssessAndSend = useCallback(() => {
    const text = assessingGoalRef.current;
    assessSeqRef.current += 1; // 迟到的评估结果作废
    setAssessing(false);
    if (text) void dispatchSend(text);
  }, [dispatchSend]);

  const runInterviewStep = useCallback(
    async (fn: (id: string) => Promise<InterviewResponse>, failLabel: string) => {
      const cur = interviewRef.current;
      if (!cur || !cur.interviewId || cur.busy) return;
      setInterview({ ...cur, busy: true, error: undefined });
      try {
        const res = await fn(cur.interviewId);
        applyInterviewResponse(cur.goal, res);
      } catch (e) {
        setInterview({ ...cur, busy: false, error: `${failLabel}失败：${(e as Error).message}` });
      }
    },
    [applyInterviewResponse]
  );

  const answerInterview = useCallback(
    (value: string) => runInterviewStep((id) => api.interviewAnswer(id, value), '提交回答'),
    [runInterviewStep]
  );
  const justDoItInterview = useCallback(
    () => runInterviewStep((id) => api.interviewJustDoIt(id), '跳过提问'),
    [runInterviewStep]
  );

  const confirmInterviewPlan = useCallback(
    async (approved: boolean, feedback = '') => {
      const cur = interviewRef.current;
      if (!cur || !cur.interviewId || cur.busy) return;
      setInterview({ ...cur, busy: true, error: undefined });
      try {
        const res = await api.interviewConfirm(cur.interviewId, approved, feedback);
        if (approved) {
          const prompt =
            res.execution_prompt ||
            synthesizeExecutionPrompt(cur.goal, res.plan || cur.plan, res.sheet || cur.sheet);
          setInterview(null);
          seedPlanSteps(res.plan || cur.plan);
          toast.success('计划已确认，开始执行');
          await dispatchSend(prompt);
          return;
        }
        // 提修改意见：后端应返回修订后的计划（stage 仍为 confirming）
        applyInterviewResponse(cur.goal, res);
        if (res.stage !== 'aborted') toast.info('已按修改意见更新计划，请再次确认');
      } catch (e) {
        if (approved) {
          // 确认接口不可用时仍按当前卡片上的计划执行，不让已确认的计划卡死
          const prompt = synthesizeExecutionPrompt(cur.goal, cur.plan, cur.sheet);
          setInterview(null);
          seedPlanSteps(cur.plan);
          toast.warning(`确认接口暂不可用（${(e as Error).message}），已按当前计划直接执行`);
          await dispatchSend(prompt);
          return;
        }
        setInterview({ ...cur, busy: false, error: `提交修改意见失败：${(e as Error).message}` });
      }
    },
    [applyInterviewResponse, dispatchSend, seedPlanSteps]
  );

  const dismissInterview = useCallback(() => setInterview(null), []);

  const abandonInterviewAndSend = useCallback(async () => {
    const cur = interviewRef.current;
    setInterview(null);
    if (cur?.goal) await dispatchSend(cur.goal);
  }, [dispatchSend]);

  const sendMessage = useCallback(
    async (overrideText?: string) => {
      const text = (overrideText ?? '').trim();
      // 自动反问：空闲、无附件、设置未关时先评估再决定直接做还是
      // 先反问；生成中的插话/排队、带附件发送仍走普通 chat。
      // 设置未加载完时默认评估，后端会按设置再把关一次。
      const autoInterview = appSettings?.agent.auto_interview !== false;
      if (
        autoInterview &&
        text &&
        attachments.length === 0 &&
        !busy &&
        !interviewRef.current &&
        !assessing
      ) {
        await assessAndSend(text);
        return;
      }
      await dispatchSend(overrideText);
    },
    [appSettings, assessing, assessAndSend, attachments.length, busy, dispatchSend]
  );

  // 有文件产出才唤起右栏预览：回合刚完成且工具产出了文件时自动打开，
  // 历史回合（finishedAt 久远）不触发，用户手动关掉后同回合不重开。
  const artifactOpenedRef = useRef<Set<string>>(new Set());
  useEffect(() => {
    for (const e of entries) {
      if (e.kind !== 'assistant' || e.data.status !== 'done') continue;
      if (artifactOpenedRef.current.has(e.data.id)) continue;
      const fresh = e.data.finishedAt && Date.now() - e.data.finishedAt < 10_000;
      const fileGroup = e.data.toolGroups.find(
        (g) => g.filePath && /write|create|edit|save|export|generate/i.test(g.name)
      );
      if (fresh && fileGroup?.filePath) {
        artifactOpenedRef.current.add(e.data.id);
        void previewFile(fileGroup.filePath);
      } else if (!fresh) {
        artifactOpenedRef.current.add(e.data.id);
      }
    }
  }, [entries, previewFile]);

  const openBellNotice = useCallback(
    async (notice: {
      id: string;
      title: string;
      body?: string;
      source_conversation_id?: string;
      session_id?: string;
      project_id?: string;
      prompt?: string;
    }) => {
      void api.markBellNoticesRead([notice.id]).catch(() => {});
      setActiveView('chat');
      const source = notice.source_conversation_id || notice.session_id || '';
      if (source) {
        if (source !== currentSessionIdRef.current) await switchSession(source);
        return;
      }
      // 无源全局：新建对话（标题取提醒主题），自动发送分析指令。
      const title = (notice.title || '主动提醒').replace(/^Flintway\s*/, '').slice(0, 40);
      await createSession(title, notice.project_id || undefined);
      const prompt =
        notice.prompt ||
        `系统主动提醒：${notice.title}${notice.body ? '\n' + notice.body : ''}\n\n请分析这条提醒：说明原因和影响，并给出可执行的处理建议；需要我确认的先问我。`;
      await dispatchSend(prompt);
    },
    [createSession, dispatchSend, setActiveView, switchSession]
  );

  /* ---------- 主动消息进对话流 + 桌宠唤起定位 ---------- */
  useEffect(() => {
    const insertProactive = (msg: ProactiveMessageData) => {
      if (!msg.id || proactiveSeenRef.current.has(msg.id)) return;
      proactiveSeenRef.current.add(msg.id);
      try {
        localStorage.setItem(
          PROACTIVE_SEEN_STORAGE_KEY,
          JSON.stringify(Array.from(proactiveSeenRef.current).slice(-200))
        );
      } catch {
        // ignore storage errors
      }
      const target = msg.source_conversation_id || msg.session_id || '';
      // 无源全局主动消息只进铃铛，绝不插进当前对话。
      if (!target) return;
      const list = proactiveBufferRef.current.get(target) || [];
      proactiveBufferRef.current.set(target, [...list, msg].slice(-50));
      if (target === currentSessionIdRef.current) {
        setEntries((prev) =>
          prev.some((e) => e.kind === 'proactive' && e.data.id === msg.id)
            ? prev
            : [...prev, { kind: 'proactive' as const, data: msg }]
        );
      }
    };

    const focusApprovalCard = () => {
      // 会话切换/渲染是异步的，分几次重试定位审批卡并闪烁高亮。
      // 优先停靠卡（常驻输入框上方，无需滚动）；没有时再滚到对话流内嵌卡。
      [80, 300, 700].forEach((delay) => {
        window.setTimeout(() => {
          const dock = document.querySelector('[data-approval-dock]');
          const el = dock ?? document.querySelector('[data-approval-card]');
          if (!el) return;
          if (!dock) el.scrollIntoView({ block: 'center', behavior: 'smooth' });
          el.classList.remove('fw-approval-flash');
          // 强制 reflow 以重启动画
          void (el as HTMLElement).offsetWidth;
          el.classList.add('fw-approval-flash');
          window.setTimeout(() => el.classList.remove('fw-approval-flash'), 2600);
        }, delay);
      });
    };

    const unsubs = [
      onWailsEvent<{
        id?: string;
        title?: string;
        body?: string;
        session_id?: string;
        source_conversation_id?: string;
        notice_id?: string;
        created_at?: string | number;
      }>('proactive:message', (payload) => {
        const at = normalizeTsMs(payload.created_at);
        insertProactive({
          id: String(payload.id || `proactive_${at}_${payload.title || ''}`),
          title: payload.title || '',
          body: payload.body || '',
          session_id: payload.session_id || undefined,
          source_conversation_id: payload.source_conversation_id || payload.session_id || undefined,
          notice_id: payload.notice_id || undefined,
          at,
        });
      }),
      onWailsEvent<{ session_id?: string; kind?: string; notice_id?: string }>(
        'app:navigate',
        (payload) => {
          setActiveView('chat');
          if (payload.notice_id) {
            // 桌宠气泡点击与铃铛一致：查提醒后按源路由（无源开新对话分析）。
            void api
              .getBell()
              .then((bell) => {
                const notice = (bell.notices || []).find((n) => n.id === payload.notice_id);
                if (notice) return openBellNotice(notice);
                const sid = payload.session_id || '';
                if (sid && sid !== currentSessionIdRef.current) return switchSession(sid);
                return undefined;
              })
              .catch(() => {});
          } else {
            const sid = payload.session_id || '';
            if (sid && sid !== currentSessionIdRef.current) {
              void switchSession(sid);
            }
          }
          if (payload.kind === 'approval') focusApprovalCard();
        }
      ),
    ];
    return () => {
      unsubs.forEach((off) => off());
    };
  }, [openBellNotice, setActiveView, switchSession]);

  const submitConfirm = useCallback(
    async (approved: boolean, alwaysAllow = false, fastAllow = false, reason = '') => {
      if (!pendingConfirm) return;
      const toolName = pendingConfirm.name;
      const confirmId = pendingConfirm.confirm_id;
      if (submittedApprovalIdsRef.current.has(confirmId)) return;
      submittedApprovalIdsRef.current.add(confirmId);
      const intentSummary = formatToolIntent(toolName, pendingConfirm.arguments || '{}').summary;
      setConfirmQueue((prev) => prev.filter((x) => x.confirm_id !== confirmId));
      try {
        const res = await api.submitConfirm({
          confirm_id: confirmId,
          approved,
          reason,
          always_allow: alwaysAllow,
          fast_allow: fastAllow,
        });
        if (res.session_allowed) setSessionAllowed(res.session_allowed);
        if (typeof res.fast_l1_granted === 'boolean') {
          setFastL1Granted(res.fast_l1_granted);
          if (res.fast_l1_applied) toast.success('已放行本会话全部非高危操作');
        }
        if (res.approval_history) {
          setApprovalHistory(res.approval_history);
        } else {
          setApprovalHistory((prev) => [
            {
              tool: toolName || '未命名工具',
              approved,
              always: alwaysAllow || fastAllow,
              reason,
              at: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
            },
            ...prev,
          ].slice(0, 20));
        }
        // 对话流里留一条审批记录卡（无论从停靠卡/内嵌卡/右栏哪处处理的）
        setEntries((prev) => [
          ...prev,
          {
            kind: 'approval' as const,
            data: {
              id: `appr_${confirmId}`,
              source: 'tool' as const,
              summary: intentSummary,
              approved,
              always: alwaysAllow || fastAllow,
              reason,
              at: Date.now(),
            },
          },
        ]);
      } catch (e) {
        toast.error('审批提交失败: ' + (e as Error).message);
      }
    },
    [pendingConfirm, setFastL1Granted, setSessionAllowed]
  );

  const submitAsk = useCallback(
    async (answers: Record<string, string>) => {
      if (!pendingAsk) return;
      const askId = pendingAsk.ask_id;
      setPendingAsk(null);
      try {
        await api.submitAskUser(askId, answers);
      } catch (e) {
        toast.error('提交回答失败: ' + (e as Error).message);
      }
    },
    [pendingAsk]
  );

  const submitPlan = useCallback(
    async (approved: boolean, feedback: string) => {
      if (!pendingPlan) return;
      const planId = pendingPlan.plan_id;
      if (submittedApprovalIdsRef.current.has(planId)) return;
      submittedApprovalIdsRef.current.add(planId);
      setPlanQueue((prev) => prev.filter((x) => x.plan_id !== planId));
      try {
        await api.submitPlanApproval(planId, approved, feedback);
        setEntries((prev) => [
          ...prev,
          {
            kind: 'approval' as const,
            data: {
              id: `appr_${planId}`,
              source: 'plan' as const,
              summary: approved ? '实施计划已批准' : '实施计划已打回',
              approved,
              reason: feedback,
              at: Date.now(),
            },
          },
        ]);
      } catch (e) {
        toast.error('提交规划审批失败: ' + (e as Error).message);
      }
    },
    [pendingPlan]
  );

  const workdirRef = useRef(workdir);
  workdirRef.current = workdir;
  useEffect(() => {
    const unsubs = [
      onWailsEvent('native:fs_changed', () => {
        void loadChanges();
        void loadFileTree();
        void loadWorkspaceFiles();
      }),
      onWailsEvent<DryRunEventData>('native:dryrun', (payload) => {
        setLastDryRun(payload);
        const notice: ChatEntry = {
          kind: 'dryrun',
          data: {
            id: `dr_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
            event: payload,
            at: Date.now(),
          },
        };
        setEntries((prev) => [...prev, notice]);
        if (payload.phase === 'committing' || payload.phase === 'staged') {
          toast.message('预演：' + describeDryRunPhase(payload));
        } else if (payload.phase === 'committed' || (payload.phase === 'verify' && payload.verify?.ok)) {
          toast.success('预演提交已通过验证并写入');
        } else if (payload.phase === 'rollback') {
          toast.error(
            `预演提交验证失败，已回滚 ${payload.rollback_details?.length ?? 0} 个文件` +
              (payload.rollback_errors?.length ? `（${payload.rollback_errors.length} 项回滚出错）` : '')
          );
        } else if (payload.phase === 'verify' && !payload.verify?.ok) {
          toast.warning(
            '预演提交验证失败：' +
              (payload.verify?.err || payload.verify?.output?.slice(0, 120) || 'exit ' + payload.verify?.exit_code)
          );
        }
        void loadChanges();
        void loadFileTree();
      }),
      onWailsEvent<CostEventData>('native:cost', (c) => {
        if (c.phase === 'soft_limit') {
          toast.warning(`成本提醒：会话已用 $${c.session_cost.toFixed(4)}，超过软限 $${(c.soft_limit || 0).toFixed(4)}`);
        } else if (c.phase === 'hard_limit') {
          toast.error(`成本硬限：会话已用 $${c.session_cost.toFixed(4)} ≥ $${(c.hard_limit || 0).toFixed(4)}，下一轮将被拒绝`);
        } else if (c.phase === 'per_run') {
          toast.error(`本次 Run 成本超限：$${c.run_cost.toFixed(4)} ≥ $${(c.per_run_limit || 0).toFixed(4)}`);
        }
        if (c.unmapped) {
          toast.warning(`模型 ${c.model ?? ''} 无价目，成本按 0 计；请在 ~/.flintway/pricing.json 添加`);
        }
        void refreshMetrics();
      }),
      onWailsEvent<{ paths?: string[]; is_dir?: boolean; composer_refs?: string }>('native:file_drop', (data) => {
        const paths = data.paths || [];
        if (!paths.length) return;
        if (data.is_dir && paths.length === 1) {
          void changeWorkspace(paths[0]);
          return;
        }
        if (data.composer_refs) {
          insertIntoComposer(data.composer_refs);
          toast.success(`已零拷贝引用 ${paths.length} 个本地路径`);
        }
      }),
    ];
    return () => {
      unsubs.forEach((off) => off());
    };
  }, [loadChanges, loadFileTree, loadWorkspaceFiles, changeWorkspace, insertIntoComposer, refreshMetrics]);

  const value = useMemo<ChatContextValue>(
    () => ({
      entries,
      busy,
      masterMode,
      toggleMasterMode,
      captureScreenshot,
      queuedCount,
      steered,
      liveSteps,
      stepMeta,
      lastDryRun,
      attachments,
      setAttachments,
      uploadFiles,
      pickAttachments,
      sendMessage,
      openBellNotice,
      stopStreaming,
      clearQueue,
      rollbackToTurn,
      pendingConfirm,
      confirmQueueCount: confirmQueue.length,
      submitConfirm,
      pendingAsk,
      submitAsk,
      pendingPlan,
      planQueueCount: planQueue.length,
      submitPlan,
      approvalHistory,
      assessing,
      cancelAssessAndSend,
      interview,
      abandonInterviewAndSend,
      answerInterview,
      justDoItInterview,
      confirmInterviewPlan,
      dismissInterview,
    }),
    [
      entries,
      busy,
      masterMode,
      toggleMasterMode,
      captureScreenshot,
      queuedCount,
      steered,
      liveSteps,
      stepMeta,
      lastDryRun,
      attachments,
      uploadFiles,
      pickAttachments,
      sendMessage,
      openBellNotice,
      stopStreaming,
      clearQueue,
      rollbackToTurn,
      pendingConfirm,
      confirmQueue,
      submitConfirm,
      pendingAsk,
      submitAsk,
      pendingPlan,
      planQueue,
      submitPlan,
      approvalHistory,
      assessing,
      cancelAssessAndSend,
      interview,
      abandonInterviewAndSend,
      answerInterview,
      justDoItInterview,
      confirmInterviewPlan,
      dismissInterview,
    ]
  );

  return <ChatContext.Provider value={value}>{children}</ChatContext.Provider>;
}

export function useChatStore(): ChatContextValue {
  const ctx = useContext(ChatContext);
  if (!ctx) throw new Error('useChatStore must be used within ChatProvider');
  return ctx;
}
