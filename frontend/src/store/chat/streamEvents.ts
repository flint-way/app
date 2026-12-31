import { useEffect } from 'react';
import { toast } from 'sonner';
import { onWailsEvent } from '@/lib/wails';
import { acceptOnce, shouldHandleInjected } from '../injectDedup';
import { reconcilePendingByContent } from '@/lib/optimistic';
import { appendTextSegment, appendToolSegment } from '@/lib/segments';
import type { WorkbenchContextValue } from '../workbenchStore';
import {
  activeError,
  liveSteps as presenterLiveSteps,
  queueState,
  type PresenterEnvelope,
} from '@/lib/presenter';
import type { PresenterSliceInternal } from './presenterSlice';
import type { StreamSliceInternal } from './streamSlice';
import type { AssistantTurnData, Attachment, MetricsData, ToolCallItem } from '@/lib/types';

export interface ChatStreamEventsDeps
  extends Pick<
    WorkbenchContextValue,
    | 'loadChanges'
    | 'loadFileTree'
    | 'loadSessions'
    | 'loadWorkspaceFiles'
    | 'setMetrics'
    | 'setContextTokens'
    | 'setMaxContextTokens'
  > {
  stream: StreamSliceInternal;
  presenter: PresenterSliceInternal;
}

/**
 * chat:* 事件订阅：流式 chunk/工具/排队注入/终态落到 stream slice，
 * 审批事件转发 approval slice，指标转发 workbench。
 * 逻辑与拆分前 chatStore 内的单一 effect 一致，仅改读 deps。
 */
export function useChatStreamEvents(deps: ChatStreamEventsDeps) {
  const {
    loadChanges,
    loadFileTree,
    loadSessions,
    loadWorkspaceFiles,
    setMetrics,
    setContextTokens,
    setMaxContextTokens,
    presenter,
  } = deps;
  const {
    entriesRef,
    setEntries,
    setQueuedCount,
    setQueuedDeferred,
    setSteered,
    applyLiveSteps,
    clearStreamState,
    activeTurnIdRef,
    injectSeenRef,
    seenQueueIdsRef,
    turnIdxRef,
    reasoningLenRef,
  } = deps.stream;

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
          updateTurn(turnId, (t) => ({ ...t, reasoning: t.reasoning + payload.text, segments: appendTextSegment(t.segments, 'reasoning', payload.text!) }));
        }
      }),
      onWailsEvent<{ text?: string }>('chat:chunk', (payload) => {
        const turnId = activeTurnIdRef.current;
        if (turnId && typeof payload.text === 'string' && payload.text) {
          updateTurn(turnId, (t) => ({ ...t, content: t.content + payload.text, segments: appendTextSegment(t.segments, 'text', payload.text!) }));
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
          // 先按 call id 找已有组：generate_image 的 file_path 只在
          // done 事件才有（生成后才知道路径），若按 filePath 找组会
          // 与 start 时建的组错开、重复出一个工具组。
          let grp =
            groups.find((g) => g.calls.some((c) => c.id === id)) ||
            (filePath ? groups.find((g) => g.key === groupKey) : undefined);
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
            if (filePath) grp.filePath = filePath;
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
          return { ...t, toolGroups: groups, segments: appendToolSegment(t.segments, grp.key) };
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
      onWailsEvent('chat:fs_changed', () => {
        void loadChanges();
        void loadFileTree();
        void loadWorkspaceFiles();
      }),
      onWailsEvent<{ id?: string; message?: string; mode?: string; attachments?: Attachment[] }>('chat:injected', (payload) => {
        // 主人模式打断时 core 对同一新消息还会发 chat:preempt，
        // mode=preempt 的 injected 忽略，由 preempt handler 建条目并标记旧回答。
        if (!shouldHandleInjected(payload.mode)) return;
        if (payload.id) {
          if (seenQueueIdsRef.current.has(payload.id)) return;
          seenQueueIdsRef.current.add(payload.id);
        }
        const msg = typeof payload.message === 'string' ? payload.message : '';
        // 乐观气泡已上屏：事件只对账转正，不重复建条（同内容
        // 连发两条也逐条匹配，不被内容去重误杀）。
        const reconciled = msg
          ? reconcilePendingByContent(entriesRef.current, msg).matched
          : false;
        if (!reconciled && msg && !acceptOnce(injectSeenRef.current, msg, Date.now())) return;
        const injAtts = payload.attachments || [];
        const finishedId = activeTurnIdRef.current;
        const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
        activeTurnIdRef.current = nextTurnId;
        if (!reconciled) turnIdxRef.current += 1;
        const injTurnIndex = turnIdxRef.current;
        setEntries((prev) => [
          ...reconcilePendingByContent(prev, msg).entries.map((item) =>
            item.kind === 'assistant' && item.data.id === finishedId
              ? {
                  kind: 'assistant' as const,
                  data: { ...item.data, status: 'done' as const, finishedAt: Date.now() },
                }
              : item
          ),
          ...(reconciled
            ? []
            : [
                {
                  kind: 'user' as const,
                  data: {
                    id: `u_inj_${Date.now()}`,
                    content: msg,
                    attachments: injAtts,
                    turnIndex: injTurnIndex,
                  },
                },
              ]),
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
      onWailsEvent<{
        new_message?: string;
        items?: Array<{ id?: string; mode?: string; message?: string }>;
      }>('chat:preempt', (payload) => {
        // 按 Items 对账：本次 drain 的全部混排项（steer/inject/preempt）
        // 逐条建条目，steer/inject 已由 injected 建过的按 id 跳过，
        // 其余（尤其多个 preempt）一条不漏；旧 core 无 items 时退回
        // new_message 单条 + 内容去重。
        const items =
          Array.isArray(payload.items) && payload.items.length > 0
            ? payload.items
            : payload.new_message
              ? [{ message: payload.new_message, mode: 'preempt' }]
              : [];
        const fresh = items.filter((it) => {
          if (!it.message) return false;
          if (it.id) {
            if (seenQueueIdsRef.current.has(it.id)) return false;
            seenQueueIdsRef.current.add(it.id);
            return true;
          }
          // 有乐观气泡待对账时不走内容去重（同内容连发不误杀）。
          if (reconcilePendingByContent(entriesRef.current, it.message).matched) return true;
          return acceptOnce(injectSeenRef.current, it.message, Date.now());
        });
        if (fresh.length === 0) return;
        const finishedId = activeTurnIdRef.current;
        const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
        activeTurnIdRef.current = nextTurnId;
        setEntries((prev) => {
          const next = prev.map((item) =>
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
          );
          fresh.forEach((it) => {
            // 乐观气泡已上屏的只对账转正，不重复建条。
            const rec = reconcilePendingByContent(next, it.message as string);
            if (rec.matched) {
              next.splice(0, next.length, ...rec.entries);
              return;
            }
            turnIdxRef.current += 1;
            next.push({
              kind: 'user',
              data: {
                id: it.id ? `u_pre_${it.id}` : `u_pre_${Date.now()}_${turnIdxRef.current}`,
                content: it.message as string,
                attachments: [],
                turnIndex: turnIdxRef.current,
              },
            });
          });
          next.push({
            kind: 'assistant',
            data: {
              id: nextTurnId,
              promptForRetry: fresh[fresh.length - 1].message as string,
              reasoning: '',
              content: '',
              toolGroups: [],
              retries: [],
              status: 'streaming',
              startedAt: Date.now(),
            },
          });
          return next;
        });
      }),
      onWailsEvent<PresenterEnvelope>('chat:presenter', (payload) => {
        // presenter 投影薄渲染：审批 dock 由 approval slice 从投影
        // 派生；这里同步排队/打断态、步骤树与错误卡到 stream 域。
        const prev = presenter.onEnvelope(payload);
        const next = presenter.stateRef.current;
        const q = queueState(next);
        const prevQ = queueState(prev);
        setQueuedCount(q.queuedCount);
        setQueuedDeferred(q.queuedDeferred);
        setSteered(q.steered);
        if (q.queuedDeferred > prevQ.queuedDeferred && q.queuedDeferred > 0) {
          const reason = next.views['chat']?.deferred_reason;
          toast.warning(
            reason === 'interrupted'
              ? `已停止生成，${q.queuedDeferred} 条排队消息已保留：发送任意消息将一并处理，或点清空放弃`
              : `本轮已结束，${q.queuedDeferred} 条排队消息已保留（未丢失）：发送任意消息将一并处理，或点清空放弃`
          );
        }
        const steps = presenterLiveSteps(next);
        const prevSteps = presenterLiveSteps(prev);
        // 空步骤不覆盖：反问计划种子步骤先摆右栏，新轮视图到达
        // 时 core 步骤尚未产生，覆盖会让种子闪没（旧行为同此）。
        if (steps.length > 0 && JSON.stringify(steps) !== JSON.stringify(prevSteps)) {
          applyLiveSteps(steps);
        }
        const err = activeError(next);
        const prevErr = activeError(prev);
        if (err && err.id !== prevErr?.id) {
          const turnId = activeTurnIdRef.current;
          if (turnId) {
            updateTurn(turnId, (t) => ({
              ...t,
              status: err.category === 'canceled' ? 'aborted' : 'error',
              error: err.title,
              errorDetail: {
                category: err.category,
                title: err.title,
                suggestion: err.suggestion,
                detail: next.contents[err.id]?.detail ?? err.detail_ref?.preview,
                status_code: err.status_code,
              },
              finishedAt: Date.now(),
            }));
          }
          // 错误卡是终态：立即清 busy，不能只等 chat:done。
          finishStream();
        }
      }),
      onWailsEvent<MetricsData>('chat:metrics', (payload) => {
        setMetrics(payload);
      }),
      onWailsEvent<{ tokens?: number; max_tokens?: number }>('chat:context', (payload) => {
        setContextTokens(Number(payload.tokens || 0));
        setMaxContextTokens(Number(payload.max_tokens || 24000));
      }),
      onWailsEvent('chat:done', () => {
        // 终局对账：presenter Patch 万一丢失，done 时全量拉回
        // （排队 deferred/审批结局以投影为准，不靠 done 载荷猜）。
        void presenter.reconcile();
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
    presenter,
    clearStreamState,
    loadChanges,
    loadFileTree,
    loadSessions,
    loadWorkspaceFiles,
    setContextTokens,
    setMaxContextTokens,
    setMetrics,
  ]);
}
