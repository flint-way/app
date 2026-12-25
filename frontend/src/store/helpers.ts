import type {
  DryRunEventData,
  PlatformCaps,
  PlatformMode,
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
