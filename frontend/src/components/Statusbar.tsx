import { BookOpen, Cpu, Folder, Shield, Wrench, Coins } from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';

const PERM_LABEL: Record<string, string> = {
  readonly: '只读',
  ask: 'Ask',
  fast: 'Fast',
  auto: 'Auto',
};

export function Statusbar() {
  const { openWorkbenchTab, setWorkspaceModalOpen } = useUIStore();
  const {
    workdir,
    permissionMode,
    platformMode,
    ragStatus,
    tools,
    metrics,
    caps,
    callNative,
    changeWorkspace,
  } = useWorkbenchStore();

  const handleWorkdirClick = async () => {
    if (platformMode === 'desktop' && caps.hostBridge) {
      const res = await callNative('workspace.pick');
      if (res?.ok && typeof res.path === 'string' && res.path) {
        await changeWorkspace(res.path);
      }
      return;
    }
    setWorkspaceModalOpen(true);
  };

  return (
    <footer className="flex h-6 shrink-0 items-center justify-between border-t border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 text-[11px] text-[var(--text-muted)] select-none">
      <div className="flex min-w-0 items-center gap-2.5">
        {platformMode === 'desktop' ? (
          <>
            <button
              type="button"
              onClick={handleWorkdirClick}
              title={workdir || '点击切换工作区'}
              className="inline-flex max-w-[280px] items-center gap-1 truncate hover:text-[var(--text-primary)] cursor-pointer"
            >
              <Folder className="h-3 w-3 shrink-0 text-[var(--text-muted)]" />
              <span className="truncate">{workdir || 'workspace'}</span>
            </button>
            <span className="text-[var(--border-strong)]">·</span>
          </>
        ) : (
          <>
            <span className="inline-flex items-center gap-1 text-[var(--text-secondary)]">
              <Cpu className="h-3 w-3 text-[var(--text-muted)]" />
              <span>Web 沙箱</span>
            </span>
            <span className="text-[var(--border-strong)]">·</span>
          </>
        )}
        <button
          type="button"
          onClick={() => openWorkbenchTab('permissions')}
          className="inline-flex items-center gap-1 hover:text-[var(--text-primary)] cursor-pointer"
        >
          <Shield className="h-3 w-3 text-[var(--success)]" />
          <span>权限: {PERM_LABEL[permissionMode] || permissionMode}</span>
        </button>
        {platformMode === 'desktop' && (
          <>
            <span className="hidden sm:inline text-[var(--border-strong)]">·</span>
            <span className="hidden sm:inline-flex items-center gap-1">
              <Cpu className="h-3 w-3" />
              <span>本地宿主</span>
            </span>
          </>
        )}
      </div>

      <div className="flex items-center gap-2.5">
        <button
          type="button"
          onClick={() => openWorkbenchTab('config')}
          className="hidden sm:inline-flex items-center gap-1 hover:text-[var(--text-primary)] cursor-pointer"
        >
          <BookOpen className="h-3 w-3" />
          <span>{ragStatus?.enable ? `RAG · ${ragStatus.chunks} 片段` : 'RAG 关闭'}</span>
        </button>
        <span className="hidden sm:inline text-[var(--border-strong)]">·</span>
        <button
          type="button"
          onClick={() => openWorkbenchTab('tools')}
          className="inline-flex items-center gap-1 hover:text-[var(--text-primary)] cursor-pointer"
        >
          <Wrench className="h-3 w-3" />
          <span>工具: {tools.length}</span>
        </button>
        <span className="text-[var(--border-strong)]">·</span>
        <button
          type="button"
          onClick={() => openWorkbenchTab('metrics')}
          className="inline-flex items-center gap-1 font-mono hover:text-[var(--text-primary)] cursor-pointer"
        >
          <Coins className="h-3 w-3" />
          <span>Tokens: {metrics?.total_tokens || 0}</span>
        </button>
      </div>
    </footer>
  );
}
