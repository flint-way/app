import React from 'react';
import {
  ChevronLeft,
  ChevronRight,
  MessageSquare,
  Plus,
  Settings,
  Sun,
} from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import type { ActiveView } from '@/lib/types';
import { cn } from '@/lib/utils';
import { FlintLogo } from '@/components/FlintLogo';
import { LeftSidebar } from '@/components/LeftSidebar';

/**
 * 左栏：外面只留「今天 / 项目 / 对话 / 设置」。
 * 指标、安全、任务观测、剪贴板、知识库、模型中心、MCP 管理、感知面板等
 * 不常用功能全部收进设置内（功能不砍），不再占一级导航。
 */
export function Sidebar() {
  const { activeView, setActiveView, leftCollapsed, setLeftCollapsed, openSettings, settingsOpen } = useUIStore();
  const { createSession } = useWorkbenchStore();
  // 设置是大弹框（背景对话虚化保留），主侧栏不收起、不与设置分类栏并排。
  const collapsed = leftCollapsed;
  const toggle = () => setLeftCollapsed((v) => !v);

  const navBtn = (view: ActiveView, label: string, icon: React.ReactNode, onClick?: () => void) => {
    const active = view === 'settings' ? settingsOpen : activeView === view;
    if (collapsed) {
      return (
        <button
          key={view}
          type="button"
          onClick={onClick ?? (() => setActiveView(view))}
          aria-label={label}
          title={label}
          className={cn(
            'fw-menu-iconbtn relative flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg',
            active
              ? 'bg-[var(--bg-elevated)] text-[var(--text-primary)]'
              : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
          )}
        >
          {active && <span className="fw-indicator-in absolute bottom-2 left-0 top-2 w-0.5 rounded-r bg-[var(--accent)]" />}
          {icon}
        </button>
      );
    }
    return (
      <button
        key={view}
        type="button"
        onClick={onClick ?? (() => setActiveView(view))}
        aria-label={label}
        className={cn(
          'fw-menu-item relative flex w-full cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-[6px] text-[13px]',
          active
            ? 'bg-[var(--bg-elevated)] font-medium text-[var(--text-primary)]'
            : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
        )}
      >
        {active && <span className="fw-indicator-in absolute bottom-1.5 left-0 top-1.5 w-0.5 rounded-r bg-[var(--accent)]" />}
        <span className={cn('fw-menu-icon shrink-0', active ? 'text-[var(--accent)]' : 'text-[var(--text-muted)]')}>
          {icon}
        </span>
        <span className="min-w-0 flex-1 truncate text-left">{label}</span>
      </button>
    );
  };

  return (
    <aside
      aria-label="主导航"
      className={cn(
        'group/sidebar relative flex h-full shrink-0 select-none flex-col overflow-visible border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] transition-[width] duration-240 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]',
        collapsed ? 'w-[52px]' : 'w-[248px]'
      )}
    >
      <button
        type="button"
        onClick={toggle}
        title={collapsed ? '展开侧栏 (Ctrl+B)' : '收起侧栏 (Ctrl+B)'}
        aria-label={collapsed ? '展开侧栏' : '收起侧栏'}
        className="absolute -right-3 top-1/2 z-40 flex h-10 w-3 -translate-y-1/2 cursor-pointer items-center justify-center rounded-r-md border border-l-0 border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-muted)] opacity-0 transition-opacity duration-150 hover:text-[var(--text-primary)] group-hover/sidebar:opacity-100"
      >
        {collapsed ? <ChevronRight className="h-3 w-3" /> : <ChevronLeft className="h-3 w-3" />}
      </button>

      {collapsed ? (
        <div key="collapsed" className="fw-view-in flex min-h-0 flex-1 flex-col items-center overflow-y-auto overflow-x-visible py-2.5">
          <button
            type="button"
            onClick={() => setActiveView('today')}
            title="Flintway · 今天"
            aria-label="Flintway 今天"
            className="mb-2 flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg hover:bg-[var(--bg-hover)]"
          >
            <FlintLogo className="h-5 w-5" animated interactive />
          </button>
          <nav className="flex flex-col items-center gap-1">
            {navBtn('today', '今天', <Sun className="h-4 w-4" />)}
            {navBtn('chat', '对话', <MessageSquare className="h-4 w-4" />)}
            <button
              type="button"
              onClick={() => {
                setActiveView('chat');
                void createSession('新对话');
              }}
              title="新建对话"
              aria-label="新建对话"
              className="flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Plus className="h-4 w-4" />
            </button>
          </nav>
          <div className="mt-auto flex flex-col items-center gap-1 pt-2">
            {navBtn('settings', '设置', <Settings className="h-4 w-4" />, () => openSettings())}
            <button
              type="button"
              onClick={toggle}
              title="展开侧栏 (Ctrl+B)"
              aria-label="展开侧栏"
              className="flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <ChevronRight className="h-4 w-4" />
            </button>
          </div>
        </div>
      ) : (
        <div key="expanded" className="fw-view-in flex min-h-0 w-[248px] flex-1 flex-col overflow-hidden">
          <div className="flex items-center gap-2 px-3.5 pb-1 pt-3">
            <FlintLogo className="h-5 w-5" animated interactive />
            <span className="text-[13px] font-semibold tracking-wide text-[var(--text-primary)]">
              Flintway
            </span>
            <span className="text-[11px] text-[var(--text-muted)]">你的个人助理</span>
          </div>

          <nav className="shrink-0 space-y-0.5 px-2.5 py-1.5">
            {navBtn('today', '今天', <Sun className="h-4 w-4" />)}
            {navBtn('chat', '对话', <MessageSquare className="h-4 w-4" />)}
          </nav>

          <div className="flex min-h-0 flex-1 flex-col border-t border-[var(--border-subtle)]">
            <LeftSidebar />
          </div>

          <div className="flex shrink-0 items-center gap-1 border-t border-[var(--border-subtle)] px-2.5 py-2">
            <div className="min-w-0 flex-1">{navBtn('settings', '设置', <Settings className="h-4 w-4" />, () => openSettings())}</div>
            <button
              type="button"
              onClick={toggle}
              title="收起侧栏 (Ctrl+B)"
              aria-label="收起侧栏"
              className="flex h-8 w-8 shrink-0 cursor-pointer items-center justify-center rounded-lg text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <ChevronLeft className="h-4 w-4" />
            </button>
          </div>
        </div>
      )}
    </aside>
  );
}
