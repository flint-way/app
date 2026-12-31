import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { formatToolIntent } from '@/lib/toolIntent';
import {
  optimisticApprovalPatch,
  optimisticAskPatch,
  pendingApprovals,
  pendingAsks,
  toAskPayload,
  toConfirmPayload,
  toPlanPayload,
  type PendingApproval,
} from '@/lib/presenter';
import { shouldRestoreApproval } from '../approvalQueue';
import type { WorkbenchContextValue } from '../workbenchStore';
import type { PresenterSliceInternal } from './presenterSlice';
import type { StreamSliceInternal } from './streamSlice';
import type { ApprovalRecord } from '@/lib/types';

export interface ApprovalSliceDeps
  extends Pick<WorkbenchContextValue, 'setSessionAllowed' | 'setFastL1Granted' | 'setPermissionModeState'> {
  setEntries: StreamSliceInternal['setEntries'];
  presenter: PresenterSliceInternal;
}

/**
 * 审批域 slice：confirm/ask/plan 三队列全部从 presenter 投影
 * 派生（队首即 pending*，双视图合并按产生顺序），不再自维护
 * 队列状态机。提交时乐观本地收口（同一归约函数），后端真
 * Patch 到达整项覆盖；提交失败恢复 pending 可重试。超时/取消
 * 结局由投影跃迁检测并提示已按拒绝，不留僵尸卡。
 */
export function useApprovalSlice(deps: ApprovalSliceDeps) {
  const { setEntries, setSessionAllowed, setFastL1Granted, setPermissionModeState, presenter } = deps;
  const { state } = presenter;

  const approvals = useMemo(() => pendingApprovals(state), [state]);
  const confirms = useMemo(() => approvals.filter((a) => a.kind === 'tool'), [approvals]);
  const plans = useMemo(() => approvals.filter((a) => a.kind === 'plan'), [approvals]);
  const asks = useMemo(() => pendingAsks(state), [state]);

  const pendingConfirm = useMemo(
    () => (confirms[0] ? toConfirmPayload(confirms[0], state.contents[confirms[0].id]) : null),
    [confirms, state.contents]
  );
  const pendingPlan = useMemo(
    () => (plans[0] ? toPlanPayload(plans[0], state.contents[plans[0].id]) : null),
    [plans, state.contents]
  );
  const pendingAsk = useMemo(
    () => (asks[0] ? toAskPayload(asks[0], state.contents[asks[0].id]) : null),
    [asks, state.contents]
  );

  /** 已提交的审批 id，防停靠卡/内嵌卡/右栏三处重复处理同一个 */
  const submittedApprovalIdsRef = useRef<Set<string>>(new Set());
  const [approvalHistory, setApprovalHistory] = useState<ApprovalRecord[]>([]);

  useEffect(() => {
    void api
      .getAppState()
      .then((st) => setApprovalHistory(st.approval_history || []))
      .catch(() => {});
  }, []);

  // 队首 confirm 的权限模式/fast 放行态同步到 workbench（旧
  // chat:confirm 事件的副作用，现从投影 contents 读）。
  useEffect(() => {
    if (!pendingConfirm) return;
    if (pendingConfirm.permission_mode) setPermissionModeState(pendingConfirm.permission_mode);
    if (typeof pendingConfirm.fast_l1_granted === 'boolean') {
      setFastL1Granted(pendingConfirm.fast_l1_granted);
    }
  }, [pendingConfirm, setFastL1Granted, setPermissionModeState]);

  // 超时/取消结局提示：pending -> timed_out/cancelled 跃迁时
  // 摘卡已由投影完成，这里只负责出声（已按拒绝/跳过处理）。
  const prevPendingRef = useRef<Map<string, PendingApproval>>(new Map());
  useEffect(() => {
    const prev = prevPendingRef.current;
    const next = new Map(approvals.map((a) => [a.id, a]));
    for (const [id, before] of prev) {
      if (next.has(id)) continue;
      // 在投影里查结局；查不到（视图重置）不猜测提示。
      let status: string | undefined;
      for (const v of Object.values(state.views)) {
        status = (v.approvals || []).find((a) => a.id === id)?.status ?? status;
      }
      if (status === 'timed_out') {
        toast.warning('审批已超时，已按拒绝处理' + (before.title ? `（${before.title}）` : ''));
      } else if (status === 'cancelled' && !submittedApprovalIdsRef.current.has(id)) {
        toast.warning('运行已中断，待确认项已取消（按拒绝处理）');
      }
      submittedApprovalIdsRef.current.delete(id);
    }
    prevPendingRef.current = next;
  }, [approvals, state.views]);

  const submitConfirm = useCallback(
    async (approved: boolean, alwaysAllow = false, fastAllow = false, reason = ''): Promise<boolean> => {
      const head = confirms[0];
      if (!head || !pendingConfirm) return false;
      const payload = pendingConfirm;
      const confirmId = head.id;
      if (submittedApprovalIdsRef.current.has(confirmId)) return false;
      submittedApprovalIdsRef.current.add(confirmId);
      const intentSummary = formatToolIntent(payload.name, payload.arguments || '{}').summary;
      presenter.onEnvelope(
        optimisticApprovalPatch(presenter.stateRef.current, head, approved ? 'approved' : 'rejected')
      );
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
              tool: payload.name || '未命名工具',
              approved,
              always: alwaysAllow || fastAllow,
              reason,
              at: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
            },
            ...prev,
          ].slice(0, 20));
        }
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
          presenter.onEnvelope(optimisticApprovalPatch(presenter.stateRef.current, head, 'pending'));
          toast.error('审批提交失败，卡片已恢复，可重试: ' + (e as Error).message);
        } else {
          toast.warning('审批已过期，已按拒绝处理');
        }
        return false;
      }
    },
    [confirms, pendingConfirm, presenter, setEntries, setFastL1Granted, setSessionAllowed]
  );

  const submitAsk = useCallback(
    async (answers: Record<string, string>): Promise<boolean> => {
      const head = asks[0];
      if (!head || !pendingAsk) return false;
      const payload = pendingAsk;
      const askId = head.id;
      if (submittedApprovalIdsRef.current.has(askId)) return false;
      submittedApprovalIdsRef.current.add(askId);
      presenter.onEnvelope(optimisticAskPatch(presenter.stateRef.current, head, 'answered'));
      try {
        await api.submitAskUser(askId, answers);
        return true;
      } catch (e) {
        submittedApprovalIdsRef.current.delete(askId);
        if (shouldRestoreApproval(e, payload.expires_at, Date.now())) {
          presenter.onEnvelope(optimisticAskPatch(presenter.stateRef.current, head, 'pending'));
          toast.error('提交回答失败，卡片已恢复，可重试: ' + (e as Error).message);
        } else {
          toast.warning('提问已过期，已按跳过处理');
        }
        return false;
      }
    },
    [asks, pendingAsk, presenter]
  );

  const submitPlan = useCallback(
    async (approved: boolean, feedback: string): Promise<boolean> => {
      const head = plans[0];
      if (!head || !pendingPlan) return false;
      const payload = pendingPlan;
      const planId = head.id;
      if (submittedApprovalIdsRef.current.has(planId)) return false;
      submittedApprovalIdsRef.current.add(planId);
      presenter.onEnvelope(
        optimisticApprovalPatch(presenter.stateRef.current, head, approved ? 'approved' : 'rejected')
      );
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
          presenter.onEnvelope(optimisticApprovalPatch(presenter.stateRef.current, head, 'pending'));
          toast.error('提交规划审批失败，卡片已恢复，可重试: ' + (e as Error).message);
        } else {
          toast.warning('规划审批已过期，已按打回处理');
        }
        return false;
      }
    },
    [plans, pendingPlan, presenter, setEntries]
  );

  return {
    pendingConfirm,
    confirmQueueCount: confirms.length,
    submitConfirm,
    pendingAsk,
    askQueueCount: asks.length,
    submitAsk,
    pendingPlan,
    planQueueCount: plans.length,
    submitPlan,
    approvalHistory,
  };
}

export type ApprovalSliceInternal = ReturnType<typeof useApprovalSlice>;
