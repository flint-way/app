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

export type RenderBlock =
  | { kind: 'process'; segments: TurnSegment[]; reasoningCount: number; toolCount: number }
  | { kind: 'text'; text: string };

/** 连续 reasoning+tool 合并为一个过程组，text 段分隔交错。 */
export function groupProcessSegments(segments: TurnSegment[]): RenderBlock[] {
  const blocks: RenderBlock[] = [];
  for (const seg of segments) {
    if (seg.kind === 'text') { blocks.push({ kind: 'text', text: seg.text }); continue; }
    const last = blocks[blocks.length - 1];
    if (last?.kind === 'process') {
      last.segments.push(seg);
      if (seg.kind === 'reasoning') last.reasoningCount++;
      else last.toolCount++;
    } else {
      blocks.push({ kind: 'process', segments: [seg],
        reasoningCount: seg.kind === 'reasoning' ? 1 : 0,
        toolCount: seg.kind === 'tool' ? 1 : 0 });
    }
  }
  return blocks;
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
