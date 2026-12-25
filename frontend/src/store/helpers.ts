import { extractToolFileTarget, toolBrief } from '@/lib/utils';
import type {
  AssistantTurnData,
  ChatEntry,
  DryRunEventData,
  PlatformCaps,
  PlatformMode,
  ViewMessage,
} from '@/lib/types';

export function computeCaps(mode: PlatformMode, hostAvailable: boolean): PlatformCaps {
  const app = mode === 'desktop';
  const bridged = app && hostAvailable;
  return {
    hostFS: bridged,
    nativeWindow: bridged,
    desktopShell: bridged,
    nativeFiles: bridged,
    appExtra: app,
    allowShell: app,
    unrestrictedFS: app,
    hostBridge: hostAvailable,
  };
}

export function readStoredJSON<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback;
  }
}

export function describeDryRunPhase(ev: DryRunEventData): string {
  const n = ev.commit_count ?? ev.staged?.length ?? 0;
  switch (ev.phase) {
    case 'staged':
      return `已暂存 ${ev.staged?.[0]?.tool ?? '操作'}（${ev.staged?.[0]?.summary ?? ''}）`;
    case 'committing':
      return `开始执行 ${n} 项暂存操作`;
    case 'verify':
      return ev.verify?.ok
        ? `验证通过（${ev.verify.duration_ms}ms）`
        : `验证失败：${ev.verify?.err || 'exit ' + ev.verify?.exit_code}`;
    case 'rollback':
      return `验证失败，已回滚 ${ev.rollback_details?.length ?? 0} 个文件`;
    case 'committed':
      return `提交完成：${n} 项已写入`;
    default:
      return String(ev.phase);
  }
}

export function mapHistoryMessages(msgs: ViewMessage[]): ChatEntry[] {
  const out: ChatEntry[] = [];
  let userTurnCount = 0;
  let pendingTurn: AssistantTurnData | null = null;

  const flushPending = () => {
    if (pendingTurn) {
      out.push({ kind: 'assistant', data: pendingTurn });
      pendingTurn = null;
    }
  };

  for (let i = 0; i < msgs.length; i++) {
    const m = msgs[i];
    if (m.role === 'user') {
      flushPending();
      userTurnCount += 1;
      out.push({
        kind: 'user',
        data: {
          id: `hist_u_${i}`,
          content: m.content || '',
          attachments: m.attachments || [],
          turnIndex: userTurnCount,
        },
      });
    } else if (m.role === 'assistant') {
      if (!pendingTurn) {
        pendingTurn = {
          id: `hist_a_${i}`,
          reasoning: '',
          content: '',
          toolGroups: [],
          retries: [],
          status: 'done',
          startedAt: Date.now(),
        };
      }
      if (m.reasoning) {
        pendingTurn.reasoning += (pendingTurn.reasoning ? '\n\n' : '') + m.reasoning;
      }
      if (m.tool_calls && m.tool_calls.length > 0) {
        for (const tc of m.tool_calls) {
          const name = tc.function?.name || 'tool';
          const args = tc.function?.arguments || '{}';
          const target = extractToolFileTarget(name, args);
          const key = target ? `${name}:${target.path}` : `single:${tc.id || Math.random()}`;
          let grp = target ? pendingTurn.toolGroups.find((g) => g.key === key) : undefined;
          if (!grp) {
            grp = { key, name, filePath: target?.path, calls: [] };
            pendingTurn.toolGroups.push(grp);
          }
          grp.calls.push({
            id: tc.id || `tc_${Math.random()}`,
            name,
            arguments: args,
            phase: 'done',
            brief: toolBrief(args, name),
            startedAt: Date.now(),
          });
        }
      }
      if (m.content) {
        pendingTurn.content += (pendingTurn.content ? '\n\n' : '') + m.content;
      }
    }
  }
  flushPending();
  return out;
}
