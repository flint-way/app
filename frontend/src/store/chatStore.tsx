import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { extractToolFileTarget, toolBrief } from '@/lib/utils';
import { describeDryRunPhase, mapHistoryMessages, readStoredJSON } from './helpers';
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
  const [approvalHistory, setApprovalHistory] = useState<ApprovalRecord[]>(() =>
    readStoredJSON('flintway_approvals', [])
  );

  const abortRef = useRef<AbortController | null>(null);
  const busyRef = useRef(false);
  busyRef.current = busy;

  const loadSessionMessages = useCallback(async (id: string) => {
    try {
      const data = await api.getSessionMessages(id);
      setEntries(mapHistoryMessages(data.messages || []));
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
        if (res.messages) {
          setEntries(mapHistoryMessages(res.messages));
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
    abortRef.current?.abort();
  }, []);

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
      let activeTurnId = `a_${Date.now()}`;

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

      const ctrl = new AbortController();
      abortRef.current = ctrl;
      setBusy(true);

      const updateTurn = (turnId: string, updater: (t: AssistantTurnData) => AssistantTurnData) => {
        setEntries((prev) =>
          prev.map((item) =>
            item.kind === 'assistant' && item.data.id === turnId
              ? { kind: 'assistant', data: updater(item.data) }
              : item
          )
        );
      };

      const dispatchEvent = (eventName: string, dataStr: string) => {
        if (!dataStr) return;
        let payload: Record<string, unknown> = {};
        try {
          payload = JSON.parse(dataStr);
        } catch {
          return;
        }
        switch (eventName) {
          case 'reasoning':
            if (typeof payload.text === 'string' && payload.text) {
              updateTurn(activeTurnId, (t) => ({ ...t, reasoning: t.reasoning + payload.text }));
            }
            break;
          case 'chunk':
            if (typeof payload.text === 'string' && payload.text) {
              updateTurn(activeTurnId, (t) => ({ ...t, content: t.content + payload.text }));
            }
            break;
          case 'tool': {
            const id = String(payload.id || `tc_${Date.now()}`);
            const name = String(payload.name || 'tool');
            const args = String(payload.arguments || '{}');
            const phase = (payload.phase as ToolCallItem['phase']) || 'start';
            const detail = typeof payload.detail === 'string' ? payload.detail : undefined;
            const brief = toolBrief(args, name);
            const target = extractToolFileTarget(name, args);
            updateTurn(activeTurnId, (t) => {
              const groups = t.toolGroups.map((g) => ({ ...g, calls: [...g.calls] }));
              let grp: ToolGroup | undefined;
              if (target) {
                grp = groups.find((g) => g.key === `${name}:${target.path}`);
              } else {
                grp = groups.find((g) => g.calls.some((c) => c.id === id));
              }
              if (!grp) {
                grp = {
                  key: target ? `${name}:${target.path}` : `single:${id}`,
                  name,
                  filePath: target?.path,
                  calls: [],
                };
                groups.push(grp);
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
                  startedAt: Date.now(),
                });
              }
              return { ...t, toolGroups: groups };
            });
            break;
          }
          case 'failover':
          case 'retry': {
            const msg =
              typeof payload.message === 'string'
                ? payload.message
                : typeof payload.reason === 'string'
                ? payload.reason
                : '模型重试/故障切换中…';
            updateTurn(activeTurnId, (t) => ({
              ...t,
              retries: [...t.retries, { id: `r_${Date.now()}_${Math.random()}`, message: msg }],
            }));
            break;
          }
          case 'steps':
            if (Array.isArray(payload.steps)) {
              setLiveSteps(payload.steps as LiveStep[]);
            }
            break;
          case 'fs_changed':
            void loadChanges();
            void loadFileTree();
            void loadWorkspaceFiles();
            break;
          case 'injected': {
            const msg = typeof payload.message === 'string' ? payload.message : '';
            const injAtts = (payload.attachments as Attachment[]) || [];
            const finishedId = activeTurnId;
            const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
            activeTurnId = nextTurnId;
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
                  turnIndex: turnIdx + 1,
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
            break;
          }
          case 'preempt': {
            const msg = typeof payload.new_message === 'string' ? payload.new_message : '';
            if (!msg) break;
            const finishedId = activeTurnId;
            const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
            activeTurnId = nextTurnId;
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
                  turnIndex: turnIdx + 1,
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
            break;
          }
          case 'confirm': {
            const cp = payload as unknown as ConfirmPayload;
            if (cp.permission_mode) setPermissionModeState(cp.permission_mode);
            if (typeof cp.fast_l1_granted === 'boolean') setFastL1Granted(cp.fast_l1_granted);
            setPendingConfirm(cp);
            if (hostAvailableRef.current) {
              void api.nativeCall('tray.status', { tooltip: `Flintway · 等待审批 (${cp.name})` });
              if (document.hidden || !document.hasFocus()) {
                void api.nativeCall('notify.send', {
                  title: 'Flintway 需要你的审批',
                  body: `工具 ${cp.name} 等待确认执行`,
                });
              }
            }
            break;
          }
          case 'ask_user':
            setPendingAsk(payload as unknown as AskUserPayload);
            if (hostAvailableRef.current && (document.hidden || !document.hasFocus())) {
              void api.nativeCall('notify.send', {
                title: 'Flintway 向你提问',
                body: '请回到窗口选择或输入回答',
              });
            }
            break;
          case 'plan':
            if (payload.phase === 'approval_required' && payload.plan_id) {
              setPendingPlan(payload as unknown as PlanApprovalPayload);
              if (hostAvailableRef.current && (document.hidden || !document.hasFocus())) {
                void api.nativeCall('notify.send', {
                  title: 'Flintway 规划待审批',
                  body: '请确认实施计划后继续执行',
                });
              }
            }
            break;
          case 'metrics':
            setMetrics(payload as unknown as MetricsData);
            break;
          case 'context':
            setContextTokens(Number(payload.tokens || 0));
            setMaxContextTokens(Number(payload.max_tokens || 24000));
            break;
          case 'error':
            updateTurn(activeTurnId, (t) => ({
              ...t,
              status: 'error',
              error: String(payload.error || '执行出错'),
              finishedAt: Date.now(),
            }));
            if (hostAvailableRef.current) {
              void api.nativeCall('tray.status', { tooltip: 'Flintway' });
            }
            break;
          case 'done':
            updateTurn(activeTurnId, (t) => ({
              ...t,
              status: t.status === 'error' ? 'error' : 'done',
              finishedAt: Date.now(),
            }));
            if (hostAvailableRef.current) {
              void api.nativeCall('tray.status', { tooltip: 'Flintway' });
              if (document.hidden || !document.hasFocus()) {
                void api.nativeCall('notify.send', {
                  title: 'Flintway 任务已完成',
                  body: '点击查看执行结果',
                });
              }
            }
            break;
        }
      };

      try {
        const res = await fetch('/api/chat/stream', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ message: text, attachments: atts }),
          signal: ctrl.signal,
        });
        if (!res.ok) {
          throw new Error((await res.text()) || `HTTP ${res.status}`);
        }
        const reader = res.body?.getReader();
        if (!reader) throw new Error('浏览器不支持流式响应');
        const decoder = new TextDecoder('utf-8');
        let buf = '';
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buf += decoder.decode(value, { stream: true });
          const blocks = buf.split('\n\n');
          buf = blocks.pop() || '';
          for (const block of blocks) {
            let eventName = 'message';
            const dataLines: string[] = [];
            for (const line of block.split('\n')) {
              if (line.startsWith('event:')) eventName = line.slice(6).trim();
              else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
            }
            if (dataLines.length > 0) dispatchEvent(eventName, dataLines.join('\n'));
          }
        }
        updateTurn(activeTurnId, (t) => ({
          ...t,
          status: t.status === 'streaming' ? 'done' : t.status,
          finishedAt: t.finishedAt || Date.now(),
        }));
      } catch (e) {
        const err = e as Error;
        if (err.name === 'AbortError') {
          updateTurn(activeTurnId, (t) => ({ ...t, status: 'aborted', finishedAt: Date.now() }));
        } else {
          updateTurn(activeTurnId, (t) => ({
            ...t,
            status: 'error',
            error: `请求失败：${err.message}`,
            finishedAt: Date.now(),
          }));
        }
      } finally {
        setBusy(false);
        abortRef.current = null;
        setPendingConfirm(null);
        setPendingAsk(null);
        setPendingPlan(null);
        setQueuedCount(0);
        setSteered(false);
        void loadSessions();
      }
    },
    [
      attachments,
      busy,
      entries,
      hostAvailableRef,
      loadChanges,
      loadFileTree,
      loadSessions,
      loadWorkspaceFiles,
      setContextTokens,
      setFastL1Granted,
      setMaxContextTokens,
      setMetrics,
      setPermissionModeState,
    ]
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
        setApprovalHistory((prev) => {
          const next: ApprovalRecord[] = [
            {
              tool: toolName || '未命名工具',
              approved,
              always: alwaysAllow || fastAllow,
              reason,
              at: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
            },
            ...prev,
          ].slice(0, 12);
          localStorage.setItem('flintway_approvals', JSON.stringify(next));
          return next;
        });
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
    const es = new EventSource('/api/native/events');
    es.addEventListener('fs_changed', () => {
      void loadChanges();
      void loadFileTree();
      void loadWorkspaceFiles();
    });
    es.addEventListener('dryrun', (ev) => {
      try {
        const payload = JSON.parse((ev as MessageEvent).data || '{}') as DryRunEventData;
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
      } catch {
        // ignore
      }
    });
    es.addEventListener('cost', (ev) => {
      try {
        const c = JSON.parse((ev as MessageEvent).data || '{}') as CostEventData;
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
      } catch {
        // ignore
      }
    });
    es.addEventListener('file_drop', (ev) => {
      try {
        const data = JSON.parse((ev as MessageEvent).data || '{}') as {
          paths?: string[];
          is_dir?: boolean;
        };
        const paths = data.paths || [];
        if (!paths.length) return;
        if (data.is_dir && paths.length === 1) {
          void changeWorkspace(paths[0]);
          return;
        }
        const wd = workdirRef.current.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
        const refs = paths
          .map((p) => {
            const norm = p.replace(/\\/g, '/');
            if (wd && norm.toLowerCase().startsWith(wd + '/')) {
              return `@${norm.slice(wd.length + 1)}`;
            }
            return `@${norm}`;
          })
          .join(' ');
        insertIntoComposer(refs + ' ');
        toast.success(`已零拷贝引用 ${paths.length} 个本地路径`);
      } catch {
        // ignore
      }
    });
    return () => es.close();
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
