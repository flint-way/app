import { useCallback, useRef, useState } from 'react';
import type { MutableRefObject } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { createSerialQueue, runAssess } from '@/lib/interviewAssess';
import { InterviewGuard } from '../interviewGuard';
import type { StreamSliceInternal } from './streamSlice';
import type {
  InterviewPlan,
  InterviewResponse,
  InterviewState,
  RequirementSheet,
} from '@/lib/types';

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

export interface InterviewSliceDeps {
  dispatchSend: StreamSliceInternal['dispatchSend'];
  seedPlanSteps: StreamSliceInternal['seedPlanSteps'];
  currentSessionIdRef: MutableRefObject<string>;
  addOptimisticUser: StreamSliceInternal['addOptimisticUser'];
  confirmOptimisticUser: StreamSliceInternal['confirmOptimisticUser'];
  removeOptimisticUser: StreamSliceInternal['removeOptimisticUser'];
}

/**
 * 反问域 slice：发送前评估（assessAndSend）+ 访谈推进。
 * sendMessage 的「是否先评估」判定在 Provider 组装（需读 stream 状态）。
 */
export function useInterviewSlice(deps: InterviewSliceDeps) {
  const {
    dispatchSend,
    seedPlanSteps,
    currentSessionIdRef,
    addOptimisticUser,
    confirmOptimisticUser,
    removeOptimisticUser,
  } = deps;

  const [interview, setInterview] = useState<InterviewState | null>(null);
  const interviewRef = useRef<InterviewState | null>(null);
  interviewRef.current = interview;
  // 迟到结果守卫：放弃/结束后在途 answer/confirm 返回不得复活卡片。
  const interviewGuardRef = useRef(new InterviewGuard());
  // 自动反问评估在后台静默串行进行：不显示状态条、不占输入框、
  // 不阻塞继续打字/发送；明确任务直发，模糊才出卡，超时自动直发。
  const assessQueueRef = useRef(createSerialQueue());
  // 评估取消代际：主人抢占/停止时作废在途评估，其消息不再发出、
  // 气泡撤回，新消息立即真正发送（评估绝不挡抢占）。
  const assessGenRef = useRef(0);
  const pendingAssessBubblesRef = useRef<Set<string>>(new Set());
  const cancelPendingAssess = useCallback(() => {
    assessGenRef.current += 1;
    for (const id of pendingAssessBubblesRef.current) removeOptimisticUser(id);
    pendingAssessBubblesRef.current.clear();
  }, [removeOptimisticUser]);

  /* ---------- 自动反问（interview）：发送前评估，模糊/高风险才问 ---------- */

  /** 把后端访谈响应落到卡片状态；已就绪且带执行指令时直接发出执行。 */
  const applyInterviewResponse = useCallback(
    (goal: string, res: InterviewResponse, optimisticId?: string) => {
      const bubbleId = optimisticId || interviewRef.current?.optimisticId;
      if (res.stage === 'aborted') {
        interviewGuardRef.current.end();
        setInterview(null);
        // 访谈放弃：目标从未真正发送，撤回乐观气泡不留假消息。
        if (bubbleId) removeOptimisticUser(bubbleId);
        toast.info('访谈已结束');
        return;
      }
      if (res.stage === 'ready' && res.execution_prompt) {
        interviewGuardRef.current.end();
        setInterview(null);
        if (bubbleId) confirmOptimisticUser(bubbleId);
        // 执行指令不建气泡：目标气泡已在流里，避免双气泡。
        void dispatchSend(res.execution_prompt, { hideUserEntry: true });
        return;
      }
      if (res.interview_id) interviewGuardRef.current.begin(res.interview_id);
      setInterview({
        interviewId: res.interview_id,
        goal,
        stage: res.stage,
        question: res.question || null,
        sheet: res.sheet || null,
        plan: res.plan || null,
        reason: res.reason || interviewRef.current?.reason,
        busy: false,
        optimisticId: bubbleId,
      });
    },
    [confirmOptimisticUser, dispatchSend, removeOptimisticUser]
  );

  /**
   * 后台静默评估：一次后端调用判断 direct / interview，全程无 UI 占用。
   * direct（含无模型/评估失败的降级）直接发送；interview 才出反问卡
   * （问题已由模型基于任务动态生成）；评估超时/失败自动直发、不提示。
   * 多条消息串行排队评估，发送顺序不乱；排队期间已出反问卡的，
   * 后续消息不再评估、直接发送（不覆盖正在答的卡，消息也不丢）。
   */
  const assessAndSend = useCallback(
    (goal: string) => {
      const text = goal.trim();
      if (!text) return Promise.resolve();
      const sessionId = currentSessionIdRef.current || undefined;
      // 乐观气泡同步上屏并标明阶段：正在判断是否需要先确认。
      const optimisticId = addOptimisticUser(text, [], 'assessing');
      const gen = assessGenRef.current;
      pendingAssessBubblesRef.current.add(optimisticId);
      return assessQueueRef.current.enqueue(async () => {
        try {
          if (gen !== assessGenRef.current) return; // 已被抢占作废
          if (interviewRef.current) {
            await dispatchSend(text, { optimisticId });
            return;
          }
          const outcome = await runAssess(() => api.interviewAssess(text, sessionId));
          if (gen !== assessGenRef.current) return; // 评估期间被抢占
          if (outcome.kind === 'interview') {
          // 出卡先转正显示，但不对账：放弃访谈直接执行时若走排队，
          // injected 事件仍要能匹配这条气泡去重。
            confirmOptimisticUser(optimisticId, { reconciled: false });
            applyInterviewResponse(text, outcome.response, optimisticId);
            return;
          }
          await dispatchSend(text, { optimisticId });
        } finally {
          pendingAssessBubblesRef.current.delete(optimisticId);
        }
      });
    },
    [addOptimisticUser, applyInterviewResponse, confirmOptimisticUser, currentSessionIdRef, dispatchSend]
  );

  const runInterviewStep = useCallback(
    async (fn: (id: string) => Promise<InterviewResponse>, failLabel: string) => {
      const cur = interviewRef.current;
      if (!cur || !cur.interviewId || cur.busy) return;
      const token = interviewGuardRef.current.capture(cur.interviewId);
      setInterview({ ...cur, busy: true, error: undefined });
      try {
        const res = await fn(cur.interviewId);
        if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return; // 已放弃/结束，迟到结果作废
        applyInterviewResponse(cur.goal, res);
      } catch (e) {
        if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return;
        setInterview({ ...cur, busy: false, error: `${failLabel}失败：${(e as Error).message}` });
      }
    },
    [applyInterviewResponse]
  );

  const answerInterview = useCallback(
    async (value: string) => {
      const cur = interviewRef.current;
      const decisionId = cur?.question?.decision_id || '';
      if (!cur || !cur.interviewId || cur.busy) return;
      if (!decisionId) {
        toast.warning('问题已更新，请按当前问题重新作答');
        return;
      }
      const token = interviewGuardRef.current.capture(cur.interviewId);
      setInterview({ ...cur, busy: true, error: undefined });
      try {
        // 带 decision_id 幂等校验：重复提交同题同值后端返回当前
        // 视图，答错题 409，绝不把答案记到下一题。
        const res = await api.interviewAnswer(cur.interviewId, decisionId, value);
        if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return;
        applyInterviewResponse(cur.goal, res);
      } catch (e) {
        if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return;
        const status = (e as { status?: number }).status;
        if (status === 409) {
          // 问题已更新（另一窗口已答/重复提交改值）：刷新当前题重答。
          try {
            const view = await api.interviewView(cur.interviewId);
            if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return;
            applyInterviewResponse(cur.goal, view);
            toast.warning('该题已提交或问题已更新，已刷新到当前问题');
            return;
          } catch {
            // 刷新失败落到通用错误展示。
          }
        }
        setInterview({ ...cur, busy: false, error: `提交回答失败：${(e as Error).message}` });
      }
    },
    [applyInterviewResponse]
  );
  const justDoItInterview = useCallback(
    () => runInterviewStep((id) => api.interviewJustDoIt(id), '跳过提问'),
    [runInterviewStep]
  );

  const confirmInterviewPlan = useCallback(
    async (approved: boolean, feedback = '') => {
      const cur = interviewRef.current;
      if (!cur || !cur.interviewId || cur.busy) return;
      const token = interviewGuardRef.current.capture(cur.interviewId);
      setInterview({ ...cur, busy: true, error: undefined });
      try {
        const res = await api.interviewConfirm(cur.interviewId, approved, feedback);
        if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return; // 已放弃，迟到确认不得执行
        interviewGuardRef.current.end();
        if (approved) {
          const prompt =
            res.execution_prompt ||
            synthesizeExecutionPrompt(cur.goal, res.plan || cur.plan, res.sheet || cur.sheet);
          setInterview(null);
          seedPlanSteps(res.plan || cur.plan);
          toast.success('计划已确认，开始执行');
          await dispatchSend(prompt, { hideUserEntry: true });
          return;
        }
        // 提修改意见：后端应返回修订后的计划（stage 仍为 confirming）
        applyInterviewResponse(cur.goal, res);
        if (res.stage !== 'aborted') toast.info('已按修改意见更新计划，请再次确认');
      } catch (e) {
        if (!interviewGuardRef.current.isCurrent(token, cur.interviewId)) return;
        if (approved) {
          interviewGuardRef.current.end();
          // 确认接口不可用时仍按当前卡片上的计划执行，不让已确认的计划卡死
          const prompt = synthesizeExecutionPrompt(cur.goal, cur.plan, cur.sheet);
          setInterview(null);
          seedPlanSteps(cur.plan);
          toast.warning(`确认接口暂不可用（${(e as Error).message}），已按当前计划直接执行`);
          await dispatchSend(prompt, { hideUserEntry: true });
          return;
        }
        setInterview({ ...cur, busy: false, error: `提交修改意见失败：${(e as Error).message}` });
      }
    },
    [applyInterviewResponse, dispatchSend, seedPlanSteps]
  );

  const dismissInterview = useCallback(() => {
    const cur = interviewRef.current;
    interviewGuardRef.current.end();
    setInterview(null);
    // 放弃访谈且不执行：目标未发送，撤回乐观气泡。
    if (cur?.optimisticId) removeOptimisticUser(cur.optimisticId);
  }, [removeOptimisticUser]);

  const abandonInterviewAndSend = useCallback(async () => {
    const cur = interviewRef.current;
    interviewGuardRef.current.end();
    setInterview(null);
    if (cur?.goal) {
      // 复用目标气泡直接执行，不再建第二条；转正由 dispatchSend
      // 或排队事件对账完成（提前转正会让排队事件重复建条）。
      await dispatchSend(cur.goal, { optimisticId: cur.optimisticId });
    }
  }, [dispatchSend]);

  const hasActiveInterview = useCallback(() => Boolean(interviewRef.current), []);

  return {
    interview,
    abandonInterviewAndSend,
    answerInterview,
    justDoItInterview,
    confirmInterviewPlan,
    dismissInterview,
    // 内部
    assessAndSend,
    cancelPendingAssess,
    hasActiveInterview,
  };
}

export type InterviewSliceInternal = ReturnType<typeof useInterviewSlice>;
