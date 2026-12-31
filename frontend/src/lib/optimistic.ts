import type { Attachment, ChatEntry } from '@/lib/types';

/**
 * 乐观气泡纯逻辑：点击发送立即上屏用户消息（pending），
 * 评估/后端确认后对账转正，绝不重复建第二条。
 * - direct：dispatchSend 带 optimisticId，只补 assistant 条目；
 * - interview：目标气泡转正留在流里，执行指令不再建气泡（不双气泡）；
 * - 排队/打断：injected/preempt 事件按内容匹配 pending 气泡转正，
 *   匹配不到（其它窗口发的）才新建；
 * - 历史加载：pending 气泡若历史里还没有，保留在尾部不被冲掉。
 */

export function makeOptimisticEntry(
  id: string,
  content: string,
  attachments: Attachment[],
  turnIndex: number
): ChatEntry {
  return {
    kind: 'user',
    data: { id, content, attachments, turnIndex, pending: true, optimistic: true },
  };
}

/** 确认转正：去掉 pending 标记；找不到原样返回。 */
export function confirmOptimistic(
  entries: ChatEntry[],
  id: string,
  opts?: { reconciled?: boolean }
): ChatEntry[] {
  const reconciled = opts?.reconciled !== false;
  return entries.map((e) =>
    e.kind === 'user' && e.data.id === id
      ? {
          kind: 'user' as const,
          data: { ...e.data, pending: false, reconciled: reconciled || e.data.reconciled },
        }
      : e
  );
}

/** 撤回乐观气泡（发送失败/放弃访谈）：只删 pending 的那条。 */
export function removeOptimistic(entries: ChatEntry[], id: string): ChatEntry[] {
  return entries.filter(
    (e) => !(e.kind === 'user' && e.data.id === id && e.data.optimistic)
  );
}

/**
 * injected/preempt 对账：找最早一条内容相同的 pending 气泡转正。
 * 返回 matched=false 表示没有本地乐观气泡，调用方按旧逻辑新建。
 */
export function reconcilePendingByContent(
  entries: ChatEntry[],
  content: string
): { entries: ChatEntry[]; matched: boolean } {
  const target = entries.find(
    (e) =>
      e.kind === 'user' &&
      e.data.optimistic &&
      !e.data.reconciled &&
      e.data.content === content
  );
  if (!target || target.kind !== 'user') return { entries, matched: false };
  return { entries: confirmOptimistic(entries, target.data.id), matched: true };
}

/**
 * 历史加载合并：保留尚未被后端历史收录的 pending 气泡（评估中/
 * 排队中切会话再切回、或历史刷新抢跑），已收录的按内容计数抵消，
 * 同内容多条时逐条抵消不误杀。
 */
export function mergePendingIntoHistory(
  history: ChatEntry[],
  current: ChatEntry[]
): ChatEntry[] {
  const pending = current.filter((e) => e.kind === 'user' && e.data.pending);
  if (pending.length === 0) return history;
  const historyCounts = new Map<string, number>();
  for (const e of history) {
    if (e.kind === 'user') {
      historyCounts.set(e.data.content, (historyCounts.get(e.data.content) || 0) + 1);
    }
  }
  // 当前流里已转正的同内容气泡也占一个历史名额，避免 pending 被误抵消。
  for (const e of current) {
    if (e.kind === 'user' && !e.data.pending) {
      const n = historyCounts.get(e.data.content) || 0;
      if (n > 0) historyCounts.set(e.data.content, n - 1);
    }
  }
  const keep = pending.filter((e) => {
    if (e.kind !== 'user') return false;
    const n = historyCounts.get(e.data.content) || 0;
    if (n > 0) {
      historyCounts.set(e.data.content, n - 1);
      return false;
    }
    return true;
  });
  return keep.length ? [...history, ...keep] : history;
}

/**
 * 原地重试：把失败的 assistant 条目重置为 streaming 复用同一条，
 * 不新建用户气泡、不新建一轮对话。找不到条目原样返回（调用方放弃，
 * 绝不退化成普通发送新建对话）。
 */
export function resetAssistantForRetry(
  entries: ChatEntry[],
  entryId: string,
  prompt: string,
  now: number
): { entries: ChatEntry[]; found: boolean } {
  let found = false;
  const next = entries.map((e) => {
    if (e.kind !== 'assistant' || e.data.id !== entryId) return e;
    found = true;
    return {
      kind: 'assistant' as const,
      data: {
        ...e.data,
        promptForRetry: prompt,
        reasoning: '',
        content: '',
        toolGroups: [],
        segments: undefined,
        retries: [],
        status: 'streaming' as const,
        error: undefined,
        errorDetail: undefined,
        interrupted: undefined,
        startedAt: now,
        finishedAt: undefined,
      },
    };
  });
  return { entries: found ? next : entries, found };
}
