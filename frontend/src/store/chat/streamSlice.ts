import { useCallback, useEffect, useRef, useState } from 'react';
import type { MutableRefObject } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { decideBusySync, hasBackendChatRun } from '../busySync';
import {
  confirmOptimistic,
  finalizeStreamingTurns,
  makeOptimisticEntry,
  mergePendingIntoHistory,
  removeOptimistic,
  resetAssistantForRetry,
  setOptimisticPhase,
  type SendPhase,
} from '@/lib/optimistic';
import type { StepMeta } from '@/lib/taskSteps';
import type { UIContextValue } from '../uiStore';
import type { WorkbenchContextValue } from '../workbenchStore';
import type {
  Attachment,
  ChatEntry,
  DryRunEventData,
  InterviewPlan,
  LiveStep,
  ProactiveMessageData,
} from '@/lib/types';

export interface StreamSliceDeps
  extends Pick<
      WorkbenchContextValue,
      'caps' | 'callNative' | 'currentSessionId' | 'loadSessions' | 'registerChatBridge' | 'previewFile'
    >,
    Pick<UIContextValue, 'appSettings' | 'insertIntoComposer'> {
  /** 非当前会话的主动消息缓冲（notice 域写入，历史加载时并入）。 */
  proactiveBufferRef: MutableRefObject<Map<string, ProactiveMessageData[]>>;
}

/**
 * 对话流域 slice：条目/生成/排队/步骤/附件/发送与历史加载。
 * chat:* 事件订阅在 ./streamEvents，审批/反问/提醒各有 slice。
 */
export function useStreamSlice(deps: StreamSliceDeps) {
  const {
    caps,
    callNative,
    currentSessionId,
    loadSessions,
    registerChatBridge,
    previewFile,
    appSettings,
    insertIntoComposer,
    proactiveBufferRef,
  } = deps;

  const [entries, setEntries] = useState<ChatEntry[]>([]);
  const entriesRef = useRef<ChatEntry[]>([]);
  entriesRef.current = entries;
  const [busy, setBusy] = useState(false);
  const [masterMode, setMasterMode] = useState(false);
  const [queuedCount, setQueuedCount] = useState(0);
  const [queuedDeferred, setQueuedDeferred] = useState(0);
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

  const activeTurnIdRef = useRef<string | null>(null);
  /** injected/preempt 建条目去重（内容 -> 首次接受时间），防双事件重复提问。 */
  const injectSeenRef = useRef<Map<string, number>>(new Map());
  /** 已建条目的排队项 id（injected/preempt 按 id 对账，混排不丢不重）。 */
  const seenQueueIdsRef = useRef<Set<string>>(new Set());
  const turnIdxRef = useRef(0);
  const busyRef = useRef(false);
  busyRef.current = busy;
  /** busy 起始时刻 + 是否远端同步（看门狗/跨窗口同步用，见 busySync） */
  const busySinceRef = useRef(0);
  const busyRemoteRef = useRef(false);

  const loadSessionMessages = useCallback(async (id: string) => {
    try {
      const data = await api.getSessionMessages(id);
      const history = data.entries || [];
      const buffered = proactiveBufferRef.current.get(id) || [];
      const fresh = buffered.filter(
        (m) => !history.some((e) => e.kind === 'proactive' && e.data.id === m.id)
      );
      turnIdxRef.current = history.filter((e) => e.kind === 'user').length;
      // 历史刷新不冲掉尚未确认的乐观气泡（评估/排队中）。
      setEntries((prev) =>
        mergePendingIntoHistory(
          [...history, ...fresh.map((m) => ({ kind: 'proactive' as const, data: m }))],
          prev
        )
      );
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

  /**
   * 回退语义（明确截断）：删除第 turnIndex 条用户消息及其后全部对话
   * （后端上下文同步截断），原文放回输入框供改后重发——不是只藏 UI，
   * 也不会自动重跑。turnIndex 全链路 0-based。
   */
  const rollbackToTurn = useCallback(
    async (turnIndex: number, opts?: { skipConfirm?: boolean; skipDraft?: boolean }) => {
      if (busyRef.current) {
        toast.info('当前有任务正在执行，请先停止');
        return false;
      }
      if (
        !opts?.skipConfirm &&
        !window.confirm('回退将删除这条消息及之后的全部对话，原文放回输入框。继续？')
      ) {
        return false;
      }
      try {
        const res = await api.rollbackSession(turnIndex);
        if (res.entries) {
          setEntries(res.entries);
          turnIdxRef.current = res.entries.filter((e) => e.kind === 'user').length;
        } else if (currentSessionId) {
          await loadSessionMessages(currentSessionId);
        }
        if (!opts?.skipDraft && res.content) insertIntoComposer(res.content, { replace: true });
        toast.success('已回退：该条及之后的对话已删除，原文已放回输入框');
        return true;
      } catch (e) {
        toast.error('回退失败: ' + (e as Error).message);
        return false;
      }
    },
    [currentSessionId, insertIntoComposer, loadSessionMessages]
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
    // 排队态以 presenter 投影为准：后端 cleared Patch 到达后
    // streamEvents 同步清零，这里不本地猜测。
    try {
      await api.clearQueue();
    } catch {
      // ignore
    }
  }, []);

  /** 流结束统一清理：done/error/aborted 三条路径共用，busy 绝不卡死。 */
  const clearStreamState = useCallback(() => {
    activeTurnIdRef.current = null;
    busyRemoteRef.current = false;
    busySinceRef.current = 0;
    busyRef.current = false;
    setBusy(false);
    // 不清审批/排队态：两者都由 presenter 投影驱动（后台审批与
    // 本轮聊天无关，deferred 排队项保留等续跑），流结束不本地清零。
  }, []);

  const stopStreaming = useCallback(() => {
    void api.stopChatStream().catch(() => {});
    // 停止即收尾全部 streaming 条目，不只 active 那条，防残留转圈。
    setEntries((prev) =>
      finalizeStreamingTurns(prev, { outcome: 'aborted', now: Date.now() })
    );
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

  // busy 看门狗 + 跨窗口同步：后端铃铛 running 是真相源。
  // bell:update 即时同步（另一窗口开始/结束生成本窗口立刻跟随），
  // 5s 轮询兜底事件丢失；本地 busy 卡死（done 丢失/超上限）自愈
  // 清除并把流式回合收尾，绝不让发送/切换永久无反应。
  useEffect(() => {
    const applySync = (backendChatRunning: boolean | null) => {
      const action = decideBusySync({
        localBusy: busyRef.current,
        remoteBusy: busyRemoteRef.current,
        backendChatRunning,
        busyAgeMs: busySinceRef.current ? Date.now() - busySinceRef.current : 0,
      });
      if (action === 'set-remote') {
        busyRemoteRef.current = true;
        busySinceRef.current = Date.now();
        busyRef.current = true;
        setBusy(true);
      } else if (action === 'clear-remote') {
        // 后端已无 chat run：本地 streaming 条目一并收尾，不残留思考态。
        setEntries((prev) =>
          finalizeStreamingTurns(prev, { outcome: 'superseded', now: Date.now() })
        );
        busyRemoteRef.current = false;
        busySinceRef.current = 0;
        busyRef.current = false;
        setBusy(false);
        void loadSessions();
      } else if (action === 'clear-stuck') {
        setEntries((prev) =>
          finalizeStreamingTurns(prev, { outcome: 'superseded', now: Date.now() })
        );
        clearStreamState();
        void loadSessions();
        toast.info('生成状态已同步重置，可以继续发送');
      }
    };
    const offBell = onWailsEvent<{ running?: Array<{ kind?: string }> }>('bell:update', (payload) => {
      if (!Array.isArray(payload.running)) return;
      applySync(hasBackendChatRun(payload.running));
    });
    const timer = window.setInterval(() => {
      void api
        .getBell()
        .then((bell) => applySync(hasBackendChatRun(bell.running)))
        .catch(() => applySync(null));
    }, 5_000);
    return () => {
      offBell();
      window.clearInterval(timer);
    };
  }, [clearStreamState, loadSessions]);

  /** 乐观气泡：点击发送立即上屏，评估/后端确认后对账转正。 */
  const addOptimisticUser = useCallback(
    (text: string, atts: Attachment[] = [], phase: SendPhase = 'sending') => {
      const id = `u_opt_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
      const count = entriesRef.current.filter((e) => e.kind === 'user').length;
      const turnIndex = Math.max(turnIdxRef.current, count);
      turnIdxRef.current = turnIndex + 1;
      setEntries((prev) => [...prev, makeOptimisticEntry(id, text, atts, turnIndex, phase)]);
      return id;
    },
    []
  );
  const setOptimisticPhaseById = useCallback((id: string, phase: SendPhase) => {
    setEntries((prev) => setOptimisticPhase(prev, id, phase));
  }, []);
  const confirmOptimisticUser = useCallback(
    (id: string, opts?: { reconciled?: boolean }) => {
      setEntries((prev) => confirmOptimistic(prev, id, opts));
    },
    []
  );
  const removeOptimisticUser = useCallback((id: string) => {
    setEntries((prev) => removeOptimistic(prev, id));
  }, []);

  const dispatchSend = useCallback(
    async (
      overrideText?: string,
      opts?: { optimisticId?: string; hideUserEntry?: boolean; retryEntryId?: string }
    ) => {
      const text = (overrideText ?? '').trim();
      if (!text) return;

      const atts = [...attachments];
      setAttachments([]);
      // 乐观气泡先上屏（评估路径已提前建好则复用）；执行指令
      // （反问确认）hideUserEntry 不建气泡，目标气泡已在流里。
      // 原地重试：复用失败的 assistant 条目，不建用户气泡/新一轮；
      // 生成中直接提示，绝不排队成一条新消息。
      if (opts?.retryEntryId && busyRef.current) {
        toast.info('已有对话正在生成中，等它完成或先停止后再重试');
        return;
      }
      const optimisticId =
        opts?.optimisticId ||
        (opts?.hideUserEntry || opts?.retryEntryId
          ? undefined
          : addOptimisticUser(text, atts));

      // 用 busyRef 而非渲染期 busy：评估队列里前一条刚启动生成时，
      // 后一条必须走排队/打断，不能误判空闲再开一轮。
      if (busyRef.current) {
        // 进度阶段先上屏：抢占=已发出打断，排队=等当前回复。
        if (optimisticId) {
          setOptimisticPhaseById(optimisticId, masterMode ? 'sending' : 'queued');
        }
        try {
          if (masterMode) {
            await api.preemptChat(text, atts);
            toast.success('已打断当前回复，重新生成中');
          } else {
            // 排队计数由 presenter Patch 同步，不用响应值本地猜测。
            await api.queueFollowUp(text, atts);
          }
          // 气泡保持 pending，injected/preempt 事件到达时对账转正；
          // 若事件先到已转正，这里无副作用。
        } catch (e) {
          if (optimisticId) removeOptimisticUser(optimisticId);
          toast.error((masterMode ? '打断失败: ' : '排队失败: ') + (e as Error).message);
        }
        return;
      }

      if (optimisticId) confirmOptimisticUser(optimisticId);
      const activeTurnId = opts?.retryEntryId || `a_${Date.now()}`;
      activeTurnIdRef.current = activeTurnId;

      if (opts?.retryEntryId) {
        let found = false;
        setEntries((prev) => {
          const r = resetAssistantForRetry(prev, activeTurnId, text, Date.now());
          found = r.found;
          return found
            ? finalizeStreamingTurns(r.entries, {
                exceptId: activeTurnId,
                outcome: 'superseded',
                now: Date.now(),
              })
            : r.entries;
        });
        if (!found) {
          activeTurnIdRef.current = null;
          toast.error('找不到要重试的回复，已取消（不会新建对话）');
          return;
        }
      } else {
        // 新回合开始：上一条思考状态必须先收尾，至多一条 streaming。
        setEntries((prev) => [
          ...finalizeStreamingTurns(prev, { outcome: 'superseded', now: Date.now() }),
          {
            kind: 'assistant',
            data: {
              id: activeTurnId,
              promptForRetry: text,
              turnIndex: Math.max(0, turnIdxRef.current - 1),
              reasoning: '',
              content: '',
              toolGroups: [],
              retries: [],
              status: 'streaming',
              startedAt: Date.now(),
            },
          },
        ]);
      }

      // 不自动唤起右栏：步骤进度看对话内时间线/铃铛任务中心；
      // 仅有文件产出时才自动打开预览（见 artifact effect）。
      if (liveStepsRef.current.length === 0) resetSteps();
      // deferred 排队项由新一轮 presenter 视图接管为等待态，
      // 计数随 Patch 同步，这里不清零。
      busyRemoteRef.current = false;
      busySinceRef.current = Date.now();
      busyRef.current = true;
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
        busyRemoteRef.current = false;
        busySinceRef.current = 0;
        busyRef.current = false;
        setBusy(false);
        // 同 clearStreamState：审批/排队态由 presenter 投影驱动，不本地清零。
      }
    },
    [addOptimisticUser, attachments, confirmOptimisticUser, masterMode, removeOptimisticUser, resetSteps, setOptimisticPhaseById]
  );

  /**
   * 任意一条可重试：最后一条原地重跑；非最后一条先回退截断到该轮
   * （删其后对话，确认后）再重发同一 prompt，上下文与 UI 一致，
   * 不会出现旧对话还在、回复却接在末尾的错位。
   */
  const retryMessage = useCallback(
    async (entryId: string, prompt: string, turnIndex?: number) => {
      if (!prompt.trim()) return;
      if (busyRef.current) {
        toast.info('已有对话正在生成中，等它完成或先停止后再重试');
        return;
      }
      const idx = entriesRef.current.findIndex(
        (e) => e.kind === 'assistant' && e.data.id === entryId
      );
      const hasLater = idx >= 0 && entriesRef.current.slice(idx + 1).length > 0;
      if (hasLater && turnIndex !== undefined && turnIndex >= 0) {
        if (!window.confirm('重试这条将删除它之后的全部对话并从这里重跑。继续？')) return;
        const ok = await rollbackToTurn(turnIndex, { skipConfirm: true, skipDraft: true });
        if (!ok) return;
        await dispatchSend(prompt);
        return;
      }
      await dispatchSend(prompt, { retryEntryId: entryId });
    },
    [dispatchSend, rollbackToTurn]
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


  return {
    // 对外（StreamSlice，sendMessage 由 Provider 组装后补入）
    entries,
    busy,
    masterMode,
    toggleMasterMode,
    captureScreenshot,
    queuedCount,
    queuedDeferred,
    steered,
    liveSteps,
    stepMeta,
    lastDryRun,
    attachments,
    setAttachments,
    uploadFiles,
    pickAttachments,
    stopStreaming,
    clearQueue,
    rollbackToTurn,
    retryMessage,
    // 内部：供其它 slice / 事件订阅使用，不进 Context
    setEntries,
    setBusy,
    setQueuedCount,
    setQueuedDeferred,
    setSteered,
    setLastDryRun,
    applyLiveSteps,
    seedPlanSteps,
    dispatchSend,
    addOptimisticUser,
    confirmOptimisticUser,
    removeOptimisticUser,
    setOptimisticPhaseById,
    clearStreamState,
    loadSessionMessages,
    entriesRef,
    activeTurnIdRef,
    injectSeenRef,
    seenQueueIdsRef,
    turnIdxRef,
    busyRef,
    busySinceRef,
    busyRemoteRef,
    reasoningLenRef,
  };
}

export type StreamSliceInternal = ReturnType<typeof useStreamSlice>;
