import React, { useEffect } from 'react';
import {
  Activity,
  Blocks,
  BookOpen,
  ClipboardList,
  Clock,
  Command,
  Cpu,
  Eye,
  ListChecks,
  MessageSquare,
  Settings,
  Shield,
  Sparkles,
} from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import type { ActiveView } from '@/lib/types';
import { cn } from '@/lib/utils';

const NAV_ITEMS: Array<{
  id: ActiveView;
  label: string;
  icon: React.ReactNode;
  proOnly?: boolean;
}> = [
  { id: 'chat', label: '对话工作区', icon: <MessageSquare className="h-4 w-4" /> },
  { id: 'personal', label: '今日待办与个人记忆', icon: <Sparkles className="h-4 w-4" /> },
  { id: 'perception', label: '感知与记忆', icon: <Eye className="h-4 w-4" /> },
  { id: 'clipboard', label: '剪贴板历史库', icon: <ClipboardList className="h-4 w-4" /> },
  { id: 'schedules', label: '定时任务与自动化', icon: <Clock className="h-4 w-4" /> },
  { id: 'knowledge', label: '知识库、经验与提示词', icon: <BookOpen className="h-4 w-4" /> },
  { id: 'extensions', label: '工具、MCP 与技能扩展', icon: <Blocks className="h-4 w-4" /> },
  { id: 'models', label: '模型与路由中心', icon: <Cpu className="h-4 w-4" /> },
  { id: 'tasks', label: '任务与后台进程', icon: <ListChecks className="h-4 w-4" />, proOnly: true },
  { id: 'security', label: '安全、权限与预演', icon: <Shield className="h-4 w-4" />, proOnly: true },
  { id: 'metrics', label: '指标、缓存与观测', icon: <Activity className="h-4 w-4" />, proOnly: true },
  { id: 'settings', label: '系统设置与端能力', icon: <Settings className="h-4 w-4" /> },
];

export function ActivityRail() {
  const { activeView, setActiveView, setCmdPaletteOpen, proMode } = useUIStore();
  const { platformMode } = useWorkbenchStore();

  const visibleItems = NAV_ITEMS.filter((item) => !item.proOnly || proMode);

  useEffect(() => {
    const cur = NAV_ITEMS.find((i) => i.id === activeView);
    if (cur?.proOnly && !proMode) {
      setActiveView('chat');
    }
  }, [activeView, proMode, setActiveView]);

  return (
    <nav
      aria-label="主功能导航"
      className="flex w-12 shrink-0 flex-col items-center justify-between border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] py-2 select-none"
    >
      <div className="flex flex-col items-center gap-1.5">
        {visibleItems.map((item) => {
          const active = activeView === item.id;
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => setActiveView(item.id)}
              title={item.label}
              aria-label={item.label}
              className={cn(
                'relative flex h-9 w-9 items-center justify-center rounded-lg transition-colors cursor-pointer',
                active
                  ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              )}
            >
              {active && (
                <span className="absolute left-0 top-2 bottom-2 w-0.5 rounded-r bg-[var(--accent)]" />
              )}
              {item.icon}
            </button>
          );
        })}
      </div>

      <div className="flex flex-col items-center gap-2">
        <button
          type="button"
          onClick={() => setCmdPaletteOpen(true)}
          title="命令面板 (Ctrl+K)"
          aria-label="命令面板"
          className="flex h-8 w-8 items-center justify-center rounded-lg text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <Command className="h-3.5 w-3.5" />
        </button>
        <span
          title={platformMode === 'desktop' ? '当前运行于 Desktop 宿主环境' : '当前运行于 Web 沙箱环境'}
          className={cn(
            'rounded px-1 py-0.5 font-mono text-[9px] font-semibold tracking-tight uppercase',
            platformMode === 'desktop'
              ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
              : 'bg-[var(--bg-elevated)] text-[var(--text-muted)]'
          )}
        >
          {platformMode === 'desktop' ? 'APP' : 'WEB'}
        </span>
      </div>
    </nav>
  );
}
