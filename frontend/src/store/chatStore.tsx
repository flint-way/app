import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { describeDryRunPhase } from './helpers';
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
  LiveStep,
  MetricsData,
  PlanApprovalPayload,
  ToolCallItem,
  ToolGroup,
} from '@/lib/types';

export interface ChatContextValue {
  entries: ChatEntry[];
  busy: boolean;
  masterMode: boolean;
  toggleMasterMode: (next?: boolean) => Promise<void>;
  captureScreenshot: () => Promise<void>;
  queuedCount: number;
  steered: boolean;
  liveSteps: LiveStep[];
  lastDryRun: DryRunEventData | null;
  attachments: Attachment[];
  setAttachments: React.Dispatch<React.SetStateAction<Attachment[]>>;
  uploadFiles: (files: File[]) => Promise<void>;
  pickAttachments: () => Promise<void>;
  sendMessage: (overrideText?: string) => Promise<void>;
  stopStreaming: () => void;
  clearQueue: () => Promise<void>;
  rollbackToTurn: (turnIndex: number) => Promise<void>;

  pendingConfirm: ConfirmPayload | null;
  submitConfirm: (approved: boolean, alwaysAllow?: boolean, fastAllow?: boolean, reason?: string) => Promise<void>;
  pendingAsk: AskUserPayload | null;
  submitAsk: (answers: Record<string, string>) => Promise<void>;
  pendingPlan: PlanApprovalPayload | null;
  submitPlan: (approved: boolean, feedback: string) => Promise<void>;
  approvalHistory: ApprovalRecord[];
}

const ChatContext = createContext<ChatContextValue | null>(null);

export function ChatProvider({ children }: { children: React.ReactNode }) {
  const { insertIntoComposer } = useUIStore();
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
  } = useWorkbenchStore();

  const [entries, setEntries] = useState<ChatEntry[]>([]);
  const [busy, setBusy] = useState(false);
  const [masterMode, setMasterMode] = useState(false);
  const [queuedCount, setQueuedCount] = useState(0);
  const [steered, setSteered] = useState(false);
  const [lastDryRun, setLastDryRun] = useState<DryRunEventData | null>(null);
  const [liveSteps, setLiveSteps] = useState<LiveStep[]>([]);
  const [attachments, setAttachments] = useState<Attachment[]>([]);

  const [pendingConfirm, setPendingConfirm] = useState<ConfirmPayload | null>(null);
  const [pendingAsk, setPendingAsk] = useState<AskUserPayload | null>(null);
  const [pendingPlan, setPendingPlan] = useState<PlanApprovalPayload | null>(null);
  const [approvalHistory, setApprovalHistory] = useState<ApprovalRecord[]>([]);

  const activeTurnIdRef = useRef<string | null>(null);
  const turnIdxRef = useRef(0);
  const busyRef = useRef(false);
  busyRef.current = busy;

  const loadSessionMessages = useCallback(async (id: string) => {
    try {
      const data = await api.getSessionMessages(id);
      setEntries(data.entries || []);
    } catch {
      setEntries([]);
    }
  }, []);

  useEffect(() => {
    registerChatBridge({
      setEntries,
      clearLiveSteps: () => setLiveSteps([]),
      isBusy: () => busyRef.current,
      loadMessages: loadSessionMessages,
    });
  }, [registerChatBridge, loadSessionMessages]);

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
    setBusy(false);
    setPendingConfirm(null);
    setPendingAsk(null);
    setPendingPlan(null);
  }, []);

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
      activeTurnIdRef.current = null;
      setBusy(false);
      setPendingConfirm(null);
      setPendingAsk(null);
      setPendingPlan(null);
      setQueuedCount(0);
      setSteered(false);
      void loadSessions();
    };

    const unsubs = [
      onWailsEvent<{ text?: string }>('chat:reasoning', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (turnId && typeof payload.text === 'string' && payload.text) {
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
          setLiveSteps(payload.steps);
        }
      }),
      onWailsEvent('chat:fs_changed', () => {
        void loadChanges();
        void loadFileTree();
        void loadWorkspaceFiles();
      }),
      onWailsEvent<{ message?: string; attachments?: Attachment[] }>('chat:injected', (payload) => {
        const msg = typeof payload.message === 'string' ? payload.message : '';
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
        setPendingConfirm(cp);
      }),
      onWailsEvent<AskUserPayload>('chat:ask_user', (payload) => {
        setPendingAsk(payload);
      }),
      onWailsEvent<PlanApprovalPayload>('chat:plan', (payload) => {
        if (payload.phase === 'approval_required' && payload.plan_id) {
          setPendingPlan(payload);
        }
      }),
      onWailsEvent<MetricsData>('chat:metrics', (payload) => {
        setMetrics(payload);
      }),
      onWailsEvent<{ tokens?: number; max_tokens?: number }>('chat:context', (payload) => {
        setContextTokens(Number(payload.tokens || 0));
        setMaxContextTokens(Number(payload.max_tokens || 24000));
      }),
      onWailsEvent<{ error?: string }>('chat:error', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (turnId) {
          updateTurn(turnId, (t) => ({
            ...t,
            status: 'error',
            error: String(payload.error || '执行出错'),
            finishedAt: Date.now(),
          }));
        }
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

  const sendMessage = useCallback(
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
            const res = await api.queueSteer(text, atts);
            setQueuedCount(res.queued || 1);
            setSteered(Boolean(res.steered));
          }
        } catch (e) {
          toast.error((masterMode ? '打断失败: ' : '插队失败: ') + (e as Error).message);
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
        setPendingConfirm(null);
        setPendingAsk(null);
        setPendingPlan(null);
        setQueuedCount(0);
        setSteered(false);
      }
    },
    [attachments, busy, entries, masterMode]
  );

  const submitConfirm = useCallback(
    async (approved: boolean, alwaysAllow = false, fastAllow = false, reason = '') => {
      if (!pendingConfirm) return;
      const toolName = pendingConfirm.name;
      const confirmId = pendingConfirm.confirm_id;
      setPendingConfirm(null);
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
      setPendingPlan(null);
      try {
        await api.submitPlanApproval(planId, approved, feedback);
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
      lastDryRun,
      attachments,
      setAttachments,
      uploadFiles,
      pickAttachments,
      sendMessage,
      stopStreaming,
      clearQueue,
      rollbackToTurn,
      pendingConfirm,
      submitConfirm,
      pendingAsk,
      submitAsk,
      pendingPlan,
      submitPlan,
      approvalHistory,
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
      lastDryRun,
      attachments,
      uploadFiles,
      pickAttachments,
      sendMessage,
      stopStreaming,
      clearQueue,
      rollbackToTurn,
      pendingConfirm,
      submitConfirm,
      pendingAsk,
      submitAsk,
      pendingPlan,
      submitPlan,
      approvalHistory,
    ]
  );

  return <ChatContext.Provider value={value}>{children}</ChatContext.Provider>;
}

export function useChatStore(): ChatContextValue {
  const ctx = useContext(ChatContext);
  if (!ctx) throw new Error('useChatStore must be used within ChatProvider');
  return ctx;
}
