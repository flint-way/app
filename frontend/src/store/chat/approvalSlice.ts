import { useCallback, useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { formatToolIntent } from '@/lib/toolIntent';
import {
  enqueueApproval,
  isValidAskPayload,
  isValidConfirmPayload,
  removeApproval,
  restoreApprovalFront,
  shouldRestoreApproval,
} from '../approvalQueue';
import type { WorkbenchContextValue } from '../workbenchStore';
import type { StreamSliceInternal } from './streamSlice';
import type {
  ApprovalExpiredPayload,
  ApprovalRecord,
  AskUserPayload,
  ConfirmPayload,
  PlanApprovalPayload,
} from '@/lib/types';

export interface ApprovalSliceDeps
  extends Pick<WorkbenchContextValue, 'setSessionAllowed' | 'setFastL1Granted' | 'setPermissionModeState'> {
  setEntries: StreamSliceInternal['setEntries'];
}

/**
 * 审批域 slice：confirm/ask/plan 三队列（队首即 pending*）、
 * 提交失败恢复、过期摘卡、审批历史。事件入口 onConfirm/onAsk/
 * onPlan/onExpired 由 streamEvents 订阅 chat:* 后转发。
 */
export function useApprovalSlice(deps: ApprovalSliceDeps) {
  const { setEntries, setSessionAllowed, setFastL1Granted, setPermissionModeState } = deps;

  // 审批排队：并行工具调用/后台运行可能同时来多个确认，逐个处理不丢单。
  // pendingConfirm/pendingPlan/pendingAsk 永远是队首，停靠卡/内嵌卡/右栏
  // 读同一份状态。ask 旧实现是单槽，后来的提问直接覆盖先前的（先前
  // 运行白等超时），现与 confirm/plan 一样排队。
  const [confirmQueue, setConfirmQueue] = useState<ConfirmPayload[]>([]);
  const [askQueue, setAskQueue] = useState<AskUserPayload[]>([]);
  const [planQueue, setPlanQueue] = useState<PlanApprovalPayload[]>([]);
  const pendingConfirm = confirmQueue[0] ?? null;
  const pendingAsk = askQueue[0] ?? null;
  const pendingPlan = planQueue[0] ?? null;
  // 队列镜像 ref：过期广播/提交失败恢复时同步判断卡是否还在队列。
  const confirmQueueRef = useRef<ConfirmPayload[]>([]);
  confirmQueueRef.current = confirmQueue;
  const askQueueRef = useRef<AskUserPayload[]>([]);
  askQueueRef.current = askQueue;
  const planQueueRef = useRef<PlanApprovalPayload[]>([]);
  planQueueRef.current = planQueue;
  /** 已提交的审批 id，防停靠卡/内嵌卡/右栏三处重复处理同一个 */
  const submittedApprovalIdsRef = useRef<Set<string>>(new Set());
  const [approvalHistory, setApprovalHistory] = useState<ApprovalRecord[]>([]);

  useEffect(() => {
    void api
      .getAppState()
      .then((st) => setApprovalHistory(st.approval_history || []))
      .catch(() => {});
  }, []);

  const onConfirm = useCallback(
    (cp: ConfirmPayload) => {
        if (!isValidConfirmPayload(cp)) return;
        if (cp.permission_mode) setPermissionModeState(cp.permission_mode);
        if (typeof cp.fast_l1_granted === 'boolean') setFastL1Granted(cp.fast_l1_granted);
        setConfirmQueue((prev) => enqueueApproval(prev, cp, (x) => x.confirm_id));
    },
    [setFastL1Granted, setPermissionModeState]
  );
  const onAsk = useCallback((payload: AskUserPayload) => {
        // 过滤无 ask_id 的中间态通知事件（core EventBus 也广播一条），
        // 否则会覆盖/吞掉带 ask_id 的真提问。
        if (!isValidAskPayload(payload)) return;
        setAskQueue((prev) => enqueueApproval(prev, payload, (x) => x.ask_id));
  }, []);
  const onPlan = useCallback((payload: PlanApprovalPayload) => {
        if (payload.phase === 'approval_required' && payload.plan_id) {
          setPlanQueue((prev) => enqueueApproval(prev, payload, (x) => x.plan_id));
        }
  }, []);
  const onExpired = useCallback((payload: ApprovalExpiredPayload) => {
        // 后端超时/运行中断广播：摘卡 + 提示已按拒绝，不留僵尸卡。
        const id = payload.id || payload.confirm_id || payload.plan_id || payload.ask_id || '';
        if (!id) return;
        submittedApprovalIdsRef.current.delete(id);
        let removed = false;
        if (payload.kind === 'confirm' || payload.confirm_id) {
          removed = confirmQueueRef.current.some((x) => x.confirm_id === id);
          setConfirmQueue((prev) => removeApproval(prev, id, (x) => x.confirm_id));
        } else if (payload.kind === 'plan' || payload.plan_id) {
          removed = planQueueRef.current.some((x) => x.plan_id === id);
          setPlanQueue((prev) => removeApproval(prev, id, (x) => x.plan_id));
        } else if (payload.kind === 'ask_user' || payload.ask_id) {
          removed = askQueueRef.current.some((x) => x.ask_id === id);
          setAskQueue((prev) => removeApproval(prev, id, (x) => x.ask_id));
        }
        if (removed) {
          toast.warning(
            payload.reason === 'interrupted'
              ? '运行已中断，待确认项已取消（按拒绝处理）'
              : '审批已超时，已按拒绝处理' + (payload.title ? `（${payload.title}）` : '')
          );
        }
  }, []);

  // 提交失败恢复：乐观摘卡后 API 失败（非 404、未过期）把卡恢复到
  // 队首可重试，并解除已提交标记；404 = 后端已无此审批（已过期），
  // 不恢复，提示已按拒绝。旧实现失败只 toast，卡没了、运行却还
  // 在等（或已超时被拒），用户无从重试。
  const submitConfirm = useCallback(
    async (approved: boolean, alwaysAllow = false, fastAllow = false, reason = ''): Promise<boolean> => {
      if (!pendingConfirm) return false;
      const payload = pendingConfirm;
      const toolName = payload.name;
      const confirmId = payload.confirm_id;
      if (submittedApprovalIdsRef.current.has(confirmId)) return false;
      submittedApprovalIdsRef.current.add(confirmId);
      const intentSummary = formatToolIntent(toolName, payload.arguments || '{}').summary;
      setConfirmQueue((prev) => removeApproval(prev, confirmId, (x) => x.confirm_id));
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
        return true;
      } catch (e) {
        submittedApprovalIdsRef.current.delete(confirmId);
        if (shouldRestoreApproval(e, payload.expires_at, Date.now())) {
          setConfirmQueue((prev) => restoreApprovalFront(prev, payload, (x) => x.confirm_id));
          toast.error('审批提交失败，卡片已恢复，可重试: ' + (e as Error).message);
        } else {
          toast.warning('审批已过期，已按拒绝处理');
        }
        return false;
      }
    },
    [pendingConfirm, setFastL1Granted, setSessionAllowed]
  );

  const submitAsk = useCallback(
    async (answers: Record<string, string>): Promise<boolean> => {
      if (!pendingAsk) return false;
      const payload = pendingAsk;
      const askId = payload.ask_id;
      if (submittedApprovalIdsRef.current.has(askId)) return false;
      submittedApprovalIdsRef.current.add(askId);
      setAskQueue((prev) => removeApproval(prev, askId, (x) => x.ask_id));
      try {
        await api.submitAskUser(askId, answers);
        return true;
      } catch (e) {
        submittedApprovalIdsRef.current.delete(askId);
        if (shouldRestoreApproval(e, payload.expires_at, Date.now())) {
          setAskQueue((prev) => restoreApprovalFront(prev, payload, (x) => x.ask_id));
          toast.error('提交回答失败，卡片已恢复，可重试: ' + (e as Error).message);
        } else {
          toast.warning('提问已过期，已按跳过处理');
        }
        return false;
      }
    },
    [pendingAsk]
  );

  const submitPlan = useCallback(
    async (approved: boolean, feedback: string): Promise<boolean> => {
      if (!pendingPlan) return false;
      const payload = pendingPlan;
      const planId = payload.plan_id;
      if (submittedApprovalIdsRef.current.has(planId)) return false;
      submittedApprovalIdsRef.current.add(planId);
      setPlanQueue((prev) => removeApproval(prev, planId, (x) => x.plan_id));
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
        return true;
      } catch (e) {
        submittedApprovalIdsRef.current.delete(planId);
        if (shouldRestoreApproval(e, payload.expires_at, Date.now())) {
          setPlanQueue((prev) => restoreApprovalFront(prev, payload, (x) => x.plan_id));
          toast.error('提交规划审批失败，卡片已恢复，可重试: ' + (e as Error).message);
        } else {
          toast.warning('规划审批已过期，已按打回处理');
        }
        return false;
      }
    },
    [pendingPlan]
  );

  return {
    pendingConfirm,
    confirmQueueCount: confirmQueue.length,
    submitConfirm,
    pendingAsk,
    askQueueCount: askQueue.length,
    submitAsk,
    pendingPlan,
    planQueueCount: planQueue.length,
    submitPlan,
    approvalHistory,
    // 内部事件入口
    onConfirm,
    onAsk,
    onPlan,
    onExpired,
  };
}

export type ApprovalSliceInternal = ReturnType<typeof useApprovalSlice>;
