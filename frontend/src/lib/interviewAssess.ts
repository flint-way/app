import type { InterviewResponse } from '@/lib/types';

/**
 * 自动反问评估的纯逻辑：后台静默进行，不阻塞输入、不占输入框。
 * - 明确任务（direct）直接发送；模糊/高风险（interview）才出反问卡；
 * - 评估超时/失败一律自动直发，迟到的评估结果作废（绝不事后弹卡）；
 * - 多条消息先后发送时评估串行排队，保证发送顺序不乱。
 */

/** 评估上限：超过就自动直发。后端模型调用同为 8 秒上限。 */
export const ASSESS_TIMEOUT_MS = 8_000;

export type AssessOutcome =
  | { kind: 'direct' }
  | { kind: 'interview'; response: InterviewResponse };

/**
 * 跑一次评估并收敛为二选一结果：只有明确判定 interview 且带
 * interview_id 才进反问卡，其余（direct/降级/超时/失败）都直发。
 * 不抛错、不弹提示——静默是刻意的，消息本身照常发出。
 */
export async function runAssess(
  assess: () => Promise<InterviewResponse>,
  timeoutMs: number = ASSESS_TIMEOUT_MS
): Promise<AssessOutcome> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const res = await Promise.race([
      assess(),
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(new Error('assess timeout')), timeoutMs);
      }),
    ]);
    if (res.decision === 'interview' && res.interview_id) {
      return { kind: 'interview', response: res };
    }
    return { kind: 'direct' };
  } catch {
    // 超时/失败：自动直发。迟到的评估结果无人接收，自然作废。
    return { kind: 'direct' };
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
}

/**
 * 串行队列：评估在后台一条条跑，后发的消息排队等前一条定案
 * （直发或出卡）后再评估，避免并发评估导致发送顺序错乱、
 * 或两张反问卡互相覆盖。单条失败不堵死队列。
 */
export function createSerialQueue() {
  let tail: Promise<void> = Promise.resolve();
  return {
    enqueue(task: () => Promise<void>): Promise<void> {
      const run = tail.then(task, task);
      // 队列尾巴吞掉异常，保证后续任务照常执行；调用方仍能拿到 run。
      tail = run.catch(() => undefined);
      return run;
    },
  };
}
