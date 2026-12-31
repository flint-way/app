import type { TurnSegment } from '@/lib/types';

/**
 * 交错渲染段：reasoning/text/tool 按事件到达顺序记录，
 * 连续同类文本合并一段，工具组首次出现占一段（后续同组事件
 * 只更新 toolGroups 本体，段位置不变）。纯逻辑可测。
 */
export function appendTextSegment(
  segments: TurnSegment[] | undefined,
  kind: 'reasoning' | 'text',
  text: string
): TurnSegment[] {
  if (!text) return segments ?? [];
  const segs = segments ? [...segments] : [];
  const last = segs[segs.length - 1];
  if (last && last.kind === kind) {
    segs[segs.length - 1] = { kind, text: last.text + text };
  } else {
    segs.push({ kind, text });
  }
  return segs;
}

export function appendToolSegment(
  segments: TurnSegment[] | undefined,
  groupKey: string
): TurnSegment[] {
  const segs = segments ? [...segments] : [];
  if (segs.some((s) => s.kind === 'tool' && s.groupKey === groupKey)) return segs;
  segs.push({ kind: 'tool', groupKey });
  return segs;
}
