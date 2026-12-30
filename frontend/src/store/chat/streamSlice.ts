import { useCallback, useEffect, useRef, useState } from 'react';
import type { MutableRefObject } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { decideBusySync, hasBackendChatRun } from '../busySync';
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
    Pick<UIContextValue, 'appSettings'> {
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
  /** queue_deferred 保留数镜像：流结束清理时据此保留排队提示不清零。 */
  const queuedDeferredRef = useRef(0);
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
      queuedDeferredRef.current = 0;
      setQueuedDeferred(0);
      setQueuedCount(0);
      setSteered(false);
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
    // 不清审批队列：后台运行（自动化/定时）的审批与本轮聊天无关，
    // 聊天结束误清会让后台卡消失、运行白等超时。审批卡生命周期由
    // 提交摘卡 + 后端 approval_expired 广播管理。
    // 保留 queue_deferred 的排队数：本轮结束未消费的排队消息还在
    // core 队列里等续跑，提示清零会让它看起来像已消失。
    setQueuedCount(queuedDeferredRef.current);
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
        busyRemoteRef.current = false;
        busySinceRef.current = 0;
        busyRef.current = false;
        setBusy(false);
        void loadSessions();
      } else if (action === 'clear-stuck') {
        const turnId = activeTurnIdRef.current;
        if (turnId) {
          setEntries((prev) =>
            prev.map((item) =>
              item.kind === 'assistant' && item.data.id === turnId && item.data.status === 'streaming'
                ? { kind: 'assistant' as const, data: { ...item.data, status: 'done' as const, finishedAt: Date.now() } }
                : item
            )
          );
        }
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

      const turnIdx = entriesRef.current.filter((e) => e.kind === 'user').length + 1;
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
      // 新一轮会消费此前 queue_deferred 保留的排队项（injected 逐条
      // 扣减计数）；先清 deferred 标记，本轮再 deferred 会重新置位。
      queuedDeferredRef.current = 0;
      setQueuedDeferred(0);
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
        // 同 clearStreamState：不清审批队列，后台审批卡不受聊天失败影响；
        // 排队提示保留 deferred 数，不把保留消息显示成已消失。
        setQueuedCount(queuedDeferredRef.current);
        setSteered(false);
      }
    },
    [attachments, busy, masterMode, resetSteps]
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
    clearStreamState,
    loadSessionMessages,
    activeTurnIdRef,
    injectSeenRef,
    seenQueueIdsRef,
    queuedDeferredRef,
    turnIdxRef,
    busyRef,
    busySinceRef,
    busyRemoteRef,
    reasoningLenRef,
  };
}

export type StreamSliceInternal = ReturnType<typeof useStreamSlice>;
