import type { AskUserPayload, ConfirmPayload } from '@/lib/types';

/**
 * 审批队列纯逻辑（confirm/plan/ask_user 共用）：入队去重、摘卡、
 * 提交失败恢复。抽成纯函数便于 node 回归测试（tests/approval-queue.test.mjs）。
 */

/** 入队（同 id 已在队列则原样返回，防 stream + 后台广播双投重复卡）。 */
export function enqueueApproval<T>(queue: T[], item: T, idOf: (x: T) => string): T[] {
  const id = idOf(item);
  if (!id || queue.some((x) => idOf(x) === id)) return queue;
  return [...queue, item];
}

/** 按 id 摘卡；不在队列返回原引用（调用方据此判断是否真摘掉）。 */
export function removeApproval<T>(queue: T[], id: string, idOf: (x: T) => string): T[] {
  if (!queue.some((x) => idOf(x) === id)) return queue;
  return queue.filter((x) => idOf(x) !== id);
}

/** 提交失败恢复到队首（已在队列则不重复）；保持原相对顺序在其后。 */
export function restoreApprovalFront<T>(queue: T[], item: T, idOf: (x: T) => string): T[] {
  const id = idOf(item);
  if (!id || queue.some((x) => idOf(x) === id)) return queue;
  return [item, ...queue];
}

/** payload 是否已过 expires_at（无 expires_at 视为未过期，兼容旧后端）。 */
export function isApprovalExpired(expiresAt: number | undefined, now: number): boolean {
  return typeof expiresAt === 'number' && expiresAt > 0 && expiresAt <= now;
}

/** 提交错误是否为 404 已过期/不存在（摘卡不恢复）；兼容无 status 的旧文案。 */
export function isApprovalNotFoundError(e: unknown): boolean {
  const err = e as { status?: number; message?: string } | null;
  if (!err) return false;
  if (err.status === 404) return true;
  return /已过期或不存在/.test(err.message || '');
}

/**
 * 提交失败是否恢复卡片可重试：404（后端已无此审批）不恢复；
 * 已过 expires_at 不恢复（后端马上广播 expired 摘卡）；其余恢复。
 */
export function shouldRestoreApproval(
  e: unknown,
  expiresAt: number | undefined,
  now: number
): boolean {
  if (isApprovalNotFoundError(e)) return false;
  if (isApprovalExpired(expiresAt, now)) return false;
  return true;
}

/** chat:confirm 有效性：必须带 confirm_id（过滤中间态/通知事件）。 */
export function isValidConfirmPayload(cp: Partial<ConfirmPayload> | null | undefined): cp is ConfirmPayload {
  return Boolean(cp && typeof cp.confirm_id === 'string' && cp.confirm_id);
}

/**
 * chat:ask_user 有效性：必须带 ask_id 且有问题。core EventBus 还会
 * 广播一条不含 ask_id 的中间态通知事件，旧单槽实现会被它覆盖成
 * 空卡/吞掉真提问，必须过滤。
 */
export function isValidAskPayload(p: Partial<AskUserPayload> | null | undefined): p is AskUserPayload {
  return Boolean(
    p && typeof p.ask_id === 'string' && p.ask_id && Array.isArray(p.questions) && p.questions.length > 0
  );
}
