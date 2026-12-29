import React from 'react';
import {
  AppWindow,
  Copy,
  Minus,
  Moon,
  PanelRight,
  Pin,
  PinOff,
  Square,
  Sun,
  X,
} from 'lucide-react';
import { BellMenu } from '@/components/BellMenu';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn, humanizeSessionTitle } from '@/lib/utils';

export function Titlebar() {
  const {
    theme,
    toggleTheme,
    rightOpen,
    setRightOpen,
    proMode,
  } = useUIStore();
  const {
    currentSessionTitle,
    sessionTabs,
    contextTokens,
    maxContextTokens,
    caps,
    callNative,
    windowMaximized,
    windowPinned,
    syncWindowState,
    toggleWindowPin,
    openNewWindow,
  } = useWorkbenchStore();

  const pct = Math.min(100, Math.round((contextTokens / Math.max(1, maxContextTokens)) * 100));
  const ctxLabel = `${contextTokens >= 1000 ? (contextTokens / 1000).toFixed(1) + 'k' : contextTokens} / ${Math.round(
    maxContextTokens / 1000
  )}k`;

  // 多标签时当前对话标题已在标签栏，顶栏不再重复显示；单对话时才在这里显示
  const showSessionTitle = !(caps.appExtra && sessionTabs.length > 1);

  const handleDoubleClick = async (e: React.MouseEvent<HTMLElement>) => {
    if (!caps.nativeWindow) return;
    const target = e.target as HTMLElement;
    if (target.closest('button, a, input, .no-drag')) return;
    await callNative('window.maximize');
    setTimeout(() => void syncWindowState(), 60);
  };

  return (
    <header
      onDoubleClick={handleDoubleClick}
      className="titlebar flex h-10 shrink-0 flex-nowrap items-center justify-between gap-2 border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 select-none"
    >
      {/* 品牌只在侧栏出现一处；标题栏左侧只放当前对话的人话标题
          （多标签时标题在标签栏，这里留空作拖拽区，不重复展示） */}
      <div className="flex min-w-0 flex-1 items-center gap-2 px-1">
        {showSessionTitle && (
          <span
            className="min-w-0 max-w-[320px] truncate text-xs font-medium text-[var(--text-secondary)]"
            title={humanizeSessionTitle(currentSessionTitle)}
          >
            {humanizeSessionTitle(currentSessionTitle)}
          </span>
        )}
      </div>

      <div className="flex shrink-0 flex-nowrap items-center gap-1.5">
        {proMode && (
          <div
            className="no-drag hidden shrink-0 items-center gap-2 whitespace-nowrap rounded-full border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)] md:flex"
            title={`当前上下文窗口估算用量 (${pct}%)`}
          >
            <span className="hidden h-1.5 w-10 overflow-hidden rounded-full bg-[var(--bg-muted)] xl:block">
              <span
                className={cn(
                  'block h-full rounded-full transition-all duration-300',
                  pct > 85
                    ? 'bg-[var(--danger)]'
                    : pct > 65
                    ? 'bg-[var(--warning)]'
                    : 'bg-[var(--accent)]'
                )}
                style={{ width: `${pct}%` }}
              />
            </span>
            <span className="whitespace-nowrap font-mono text-[10px]">{ctxLabel}</span>
          </div>
        )}



        <BellMenu />

        <button
          type="button"
          onClick={() => setRightOpen((v) => !v)}
          title="切换右侧功能区（预览 / 任务 / 资料）"
          aria-label="切换右侧功能区"
          className={cn(
            'no-drag inline-flex h-7 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border px-2 text-xs font-medium transition-colors cursor-pointer',
            rightOpen
              ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent-hover)]'
              : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
          )}
        >
          <PanelRight className="h-3.5 w-3.5" />
          <span className="hidden min-[1440px]:inline">功能区</span>
        </button>

        <button
          type="button"
          onClick={(e) => toggleTheme({ x: e.clientX, y: e.clientY })}
          title={theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'}
          aria-label={theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'}
          className="no-drag inline-flex h-7 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:text-[var(--text-primary)] cursor-pointer"
        >
          <span key={theme} className="fw-theme-icon inline-flex">
            {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </span>
          <span className="hidden min-[1440px]:inline">{theme === 'dark' ? '浅色' : '深色'}</span>
        </button>

        {caps.nativeWindow && (
          <div className="no-drag ml-1 flex shrink-0 flex-nowrap items-center gap-0.5 border-l border-[var(--border-subtle)] pl-1.5">
            <button
              type="button"
              onClick={() => void toggleWindowPin()}
              title={windowPinned ? '取消窗口置顶' : '窗口置顶 (Always on Top)'}
              className={cn(
                'inline-flex h-7 w-7 items-center justify-center rounded-md transition-colors cursor-pointer',
                windowPinned
                  ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              )}
            >
              {windowPinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
            </button>
            <button
              type="button"
              onClick={() => void openNewWindow()}
              title="新建独立窗口"
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <AppWindow className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              onClick={() => void callNative('window.minimize')}
              title="最小化 (Alt+Space 随时呼出)"
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <Minus className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              onClick={async () => {
                await callNative('window.maximize');
                setTimeout(() => void syncWindowState(), 60);
              }}
              title={windowMaximized ? '还原' : '最大化'}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              {windowMaximized ? <Copy className="h-3 w-3" /> : <Square className="h-3 w-3" />}
            </button>
            <button
              type="button"
              onClick={() => void callNative('window.close')}
              title="最小化到系统托盘"
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--danger)]/15 hover:text-[var(--danger)] cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}
      </div>
    </header>
  );
}
