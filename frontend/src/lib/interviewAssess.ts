import type { InterviewResponse } from '@/lib/types';

/**
 * 自动反问评估的纯逻辑：后台静默进行，不阻塞输入、不占输入框。
 * - 明确任务（direct）直接发送；模糊/高风险（interview）才出反问卡；
 * - 评估超时/失败一律自动直发，迟到的评估结果作废（绝不事后弹卡）；
 * - 多条消息先后发送时评估串行排队，保证发送顺序不乱。
 */

/** 评估上限：超过就自动直发。后端模型调用同为 3 秒上限。
 * 真机反馈发送太慢：评估只是判断要不要先确认，不值得等 8 秒。 */
export const ASSESS_TIMEOUT_MS = 3_000;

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

/**
 * 评估触发启发式：评估是模型调用，绝不能挡在每条消息前面
 * （真机：回车到真正发出等满 8 秒超时，主人抢占也排在评估后
 * 面毫无意义）。默认直发——回车即真正发出；只有明显模糊或
 * 高风险的任务才先评估（问题仍由模型动态生成，不是模板题）。
 * 判定保守：拿不准就直发，对话本身会澄清，慢比漏问更伤。
 */
const HIGH_RISK =
  /(删除|删掉|清空|格式化|卸载|关机|重启电脑|付款|转账|打款|发给所有|群发|发布上线|部署到生产|drop\s+table|delete\s+from|rm\s+-rf)/i;
const VAGUE_VERB = /(优化一下|改进一下|处理一下|弄一下|搞一下|改一下|看看怎么办|想想办法|随便|你看着办|都行)/;
const GENERIC_BUILD =
  /(帮我|给我|我想|我要|做|写|开发|设计|建|搭).{0,6}(一个|个|一套)?(应用|app|网站|系统|平台|工具|方案|计划|游戏|小程序)/i;
const QUESTION = /[?？]|(吗|呢|什么|怎么|为什么|能不能|可不可以|是不是|有没有|多少|几点|哪[个里些])\s*$/;
const CONCRETE = /(\/|\\|\.|https?:|「|『|"|“|\d)/;

export function needsAssess(text: string): boolean {
  const t = text.trim();
  if (!t) return false;
  // 高风险动作无论长短先评估（审批卡之外再加一道确认）。
  if (HIGH_RISK.test(t)) return true;
  // 提问/闲聊不是任务，直接发。
  if (QUESTION.test(t)) return false;
  // 带路径/链接/数字/引号具体对象的，目标已明确，直接发。
  if (CONCRETE.test(t)) return false;
  // 长需求通常已写清约束，直接发。
  if (t.length > 60) return false;
  // 短且含糊动词、或「做个XX」式无约束泛任务，才评估。
  if (VAGUE_VERB.test(t)) return true;
  if (GENERIC_BUILD.test(t) && t.length <= 30) return true;
  return false;
}
