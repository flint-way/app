// 主人模式打断时 core 会对同一条新消息先后发 EventInputInjected 与
// EventPreempt 两个事件；宿主只能消费一次，否则新提问在对话流里出现两次。
// 约定：mode=preempt 的 injected 事件忽略，由 preempt handler 建条目
// （它负责把旧回答标记为已被打断）；其余 mode（steer/inject/followup）
// 由 injected handler 建条目。再叠加内容+时间窗去重，防事件重放。

export const INJECT_DEDUP_WINDOW_MS = 3000;

/** injected 事件是否应建条目：preempt 交给 preempt handler，其余接受。 */
export function shouldHandleInjected(mode: string | undefined): boolean {
  return mode !== 'preempt';
}

/**
 * 内容+时间窗去重：同一内容在窗口内第二次到达视为重复事件，返回 false。
 * seen 记录内容 -> 首次接受时间戳，由调用方持有（ref）。
 */
export function acceptOnce(
  seen: Map<string, number>,
  content: string,
  now: number,
  windowMs: number = INJECT_DEDUP_WINDOW_MS,
): boolean {
  const prev = seen.get(content);
  if (prev !== undefined && now - prev < windowMs) return false;
  seen.set(content, now);
  // 顺手清理过期项，避免长会话无限增长。
  for (const [k, t] of seen) {
    if (now - t >= windowMs) seen.delete(k);
  }
  seen.set(content, now);
  return true;
}
