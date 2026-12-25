import React from 'react';
import {
  AppWindow,
  Copy,
  Layers,
  Minus,
  Moon,
  PanelLeft,
  PanelRight,
  Pin,
  PinOff,
  Sparkles,
  Square,
  Sun,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';

export function Titlebar() {
  const {
    theme,
    toggleTheme,
    leftCollapsed,
    setLeftCollapsed,
    rightOpen,
    setRightOpen,
    proMode,
    toggleProMode,
  } = useUIStore();
  const {
    platformMode,
    currentSessionTitle,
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
      className="titlebar flex h-10 shrink-0 items-center justify-between border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 select-none"
    >
      <div className="flex min-w-0 items-center gap-2">
        <button
          type="button"
          onClick={() => setLeftCollapsed((v) => !v)}
          title="切换左侧栏 (Ctrl+B)"
          className={cn(
            'no-drag inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer',
            !leftCollapsed && 'text-[var(--text-primary)]'
          )}
        >
          <PanelLeft className="h-4 w-4" />
        </button>

        <div className="flex items-center gap-1.5">
          <img
            src="/brand.svg"
            alt="Flintway"
            className="h-4 w-4 rounded-sm object-contain"
          />
          <span className="text-xs font-semibold tracking-wider text-[var(--text-primary)]">
            Flintway
          </span>
          <span className="rounded border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[9px] font-semibold tracking-wider text-[var(--text-secondary)] uppercase">
            {platformMode === 'desktop' ? 'DESKTOP' : 'WEB'}
          </span>
        </div>

        <span className="text-[var(--border-strong)]">/</span>
        <span
          className="max-w-[240px] truncate text-xs font-medium text-[var(--text-secondary)]"
          title={currentSessionTitle}
        >
          {currentSessionTitle}
        </span>
      </div>

      <div className="flex items-center gap-1.5">
        {proMode && (
          <div
            className="no-drag hidden sm:flex items-center gap-2 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)]"
            title={`当前上下文窗口估算用量 (${pct}%)`}
          >
            <span className="h-1.5 w-14 overflow-hidden rounded-full bg-[var(--bg-muted)]">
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
            <span className="font-mono text-[10px]">{ctxLabel}</span>
          </div>
        )}

        <button
          type="button"
          onClick={() => {
            void api
              .togglePet()
              .then((res) => {
                if (!res.ok) {
                  toast.error(res.error || '切换桌面伴侣失败');
                } else {
                  toast.success(res.visible ? '已召唤桌面动漫伴侣' : '已隐藏桌面动漫伴侣');
                }
              })
              .catch((e) => toast.error('切换失败: ' + (e as Error).message));
          }}
          title="召唤 / 隐藏桌面动漫伴侣 (Flint 酱)"
          className="no-drag inline-flex h-7 items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:text-[var(--text-primary)] cursor-pointer"
        >
          <Sparkles className="h-3.5 w-3.5 text-indigo-400" />
          <span className="hidden sm:inline">伴侣</span>
        </button>

        <button
          type="button"
          onClick={toggleProMode}
          title={proMode ? '切换为精简个人助手视图' : '开启专业工作台 (显示终端、预演、回放、指标)'}
          className={cn(
            'no-drag inline-flex h-7 items-center gap-1 rounded-md border px-2 text-xs font-medium transition-colors cursor-pointer',
            proMode
              ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent-hover)]'
              : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
          )}
        >
          <Layers className="h-3.5 w-3.5" />
          <span className="hidden sm:inline">{proMode ? 'Pro' : '助手'}</span>
        </button>

        <button
          type="button"
          onClick={() => setRightOpen((v) => !v)}
          title="切换右侧工作台面板"
          className={cn(
            'no-drag inline-flex h-7 items-center gap-1.5 rounded-md border px-2 text-xs font-medium transition-colors cursor-pointer',
            rightOpen
              ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent-hover)]'
              : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
          )}
        >
          <PanelRight className="h-3.5 w-3.5" />
          <span className="hidden sm:inline">工作台</span>
        </button>

        <button
          type="button"
          onClick={toggleTheme}
          title={theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'}
          className="no-drag inline-flex h-7 items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:text-[var(--text-primary)] cursor-pointer"
        >
          {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          <span className="hidden sm:inline">{theme === 'dark' ? '浅色' : '深色'}</span>
        </button>

        {caps.nativeWindow && (
          <div className="no-drag ml-1 flex items-center gap-0.5 border-l border-[var(--border-subtle)] pl-1.5">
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
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-red-500/20 hover:text-red-400 cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}
      </div>
    </header>
  );
}
