import { useEffect } from 'react';
import { toast } from 'sonner';
import { onWailsEvent } from '@/lib/wails';
import { acceptOnce, shouldHandleInjected } from '../injectDedup';
import type { WorkbenchContextValue } from '../workbenchStore';
import type { ApprovalSliceInternal } from './approvalSlice';
import type { StreamSliceInternal } from './streamSlice';
import type {
  ApprovalExpiredPayload,
  AskUserPayload,
  AssistantTurnData,
  Attachment,
  ConfirmPayload,
  LiveStep,
  MetricsData,
  PlanApprovalPayload,
  ToolCallItem,
} from '@/lib/types';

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
  approval: ApprovalSliceInternal;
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
    approval,
  } = deps;
  const {
    setEntries,
    setQueuedCount,
    setQueuedDeferred,
    setSteered,
    applyLiveSteps,
    clearStreamState,
    activeTurnIdRef,
    injectSeenRef,
    seenQueueIdsRef,
    queuedDeferredRef,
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
      onWailsEvent<{ id?: string; message?: string; mode?: string; attachments?: Attachment[] }>('chat:injected', (payload) => {
        // 主人模式打断时 core 对同一新消息还会发 chat:preempt，
        // mode=preempt 的 injected 忽略，由 preempt handler 建条目并标记旧回答。
        if (!shouldHandleInjected(payload.mode)) return;
        if (payload.id) {
          if (seenQueueIdsRef.current.has(payload.id)) return;
          seenQueueIdsRef.current.add(payload.id);
        }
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
          return acceptOnce(injectSeenRef.current, it.message, Date.now());
        });
        if (fresh.length === 0) return;
        const finishedId = activeTurnIdRef.current;
        const nextTurnId = `a_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
        activeTurnIdRef.current = nextTurnId;
        setQueuedCount((c) => Math.max(0, c - fresh.length));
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
      onWailsEvent<{
        reason?: string;
        queued?: number;
        items?: Array<{ id?: string; mode?: string; message?: string }>;
      }>('chat:queue_deferred', (payload) => {
        // 本轮结束但排队消息未消费（模型错误/中断/预算）：core 已
        // 保留在队列里，保留提示计数等下一轮续跑，绝不静默消失。
        const n =
          typeof payload.queued === 'number'
            ? payload.queued
            : Array.isArray(payload.items)
              ? payload.items.length
              : 0;
        if (n <= 0) return;
        queuedDeferredRef.current = n;
        setQueuedDeferred(n);
        setQueuedCount(n);
        setSteered(false);
        toast.warning(
          payload.reason === 'interrupted'
            ? `已停止生成，${n} 条排队消息已保留：发送任意消息将一并处理，或点清空放弃`
            : `本轮已结束，${n} 条排队消息已保留（未丢失）：发送任意消息将一并处理，或点清空放弃`
        );
      }),
      onWailsEvent<ConfirmPayload>('chat:confirm', approval.onConfirm),
      onWailsEvent<AskUserPayload>('chat:ask_user', approval.onAsk),
      onWailsEvent<PlanApprovalPayload>('chat:plan', approval.onPlan),
      onWailsEvent<ApprovalExpiredPayload>('chat:approval_expired', approval.onExpired),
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
      onWailsEvent<{ queued?: number }>('chat:done', (payload) => {
        // done 带权威剩余排队数：queue_deferred 万一丢失也据此对账。
        if (typeof payload?.queued === 'number') {
          queuedDeferredRef.current = payload.queued;
          setQueuedDeferred(payload.queued);
        }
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
    approval.onAsk,
    approval.onConfirm,
    approval.onExpired,
    approval.onPlan,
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
