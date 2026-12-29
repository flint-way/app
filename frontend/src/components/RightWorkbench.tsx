import React, { useEffect, useState } from 'react';
import {
  Check,
  ChevronDown,
  Eye,
  FolderOpen,
  GitCompareArrows,
  History,
  ListChecks,
  MoreHorizontal,
  Terminal as TerminalIcon,
  X,
} from 'lucide-react';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { useUIStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import type { WorkbenchTab } from '@/lib/types';
import { PreviewPane } from '@/components/workbench/PreviewPane';
import { ArtifactPane } from '@/components/workbench/ArtifactPane';
import { FilesPane } from '@/components/workbench/FilesPane';
import { TaskStepsPane } from '@/components/workbench/TaskStepsPane';
import { TimeTravelPane } from '@/components/workbench/TimeTravelPane';
import { ReplayPane } from '@/components/workbench/ReplayPane';
import { TerminalPane } from '@/components/workbench/TerminalPane';

/**
 * 右栏功能区：普通人只需要三个标签——预览 / 任务 / 资料。
 * 时间旅行、轨迹回放、终端是高级工具：只在设置里开启高级模式后，
 * 收在「更多」菜单里出现，不占一级标签。可拖宽、可收起，状态持久化。
 */
const TABS: Array<{
  id: WorkbenchTab;
  label: string;
  icon: React.ReactNode;
  proOnly?: boolean;
}> = [
  { id: 'preview', label: '预览', icon: <Eye className="h-3.5 w-3.5" /> },
  { id: 'tasks', label: '任务', icon: <ListChecks className="h-3.5 w-3.5" /> },
  { id: 'files', label: '资料', icon: <FolderOpen className="h-3.5 w-3.5" /> },
  { id: 'timetravel', label: '时间旅行', icon: <History className="h-3.5 w-3.5" />, proOnly: true },
  { id: 'replay', label: '轨迹回放', icon: <GitCompareArrows className="h-3.5 w-3.5" />, proOnly: true },
  { id: 'terminal', label: '终端', icon: <TerminalIcon className="h-3.5 w-3.5" />, proOnly: true },
];

function PreviewTab() {
  const [seg, setSeg] = useState<'artifact' | 'file'>('artifact');
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="mb-2 flex shrink-0 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
        {(
          [
            ['artifact', '助理做出的东西'],
            ['file', '文件内容'],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            onClick={() => setSeg(id)}
            className={cn(
              'flex-1 cursor-pointer truncate whitespace-nowrap rounded px-2 py-1 text-[11px] transition-colors',
              seg === id
                ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent-hover)]'
                : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
            )}
          >
            {label}
          </button>
        ))}
      </div>
      <div key={seg} className="fw-tab-in flex min-h-0 flex-1 flex-col overflow-y-auto">
        {seg === 'artifact' ? <ArtifactPane /> : <PreviewPane />}
      </div>
    </div>
  );
}

export function RightWorkbench() {
  const { activeView, rightOpen, setRightOpen, workbenchTab, openWorkbenchTab, proMode, rightWidth, setRightWidth } =
    useUIStore();
  const [dragging, setDragging] = useState(false);

  useEffect(() => {
    if (!dragging) return;
    const onMove = (e: MouseEvent) => setRightWidth(window.innerWidth - e.clientX);
    const onUp = () => setDragging(false);
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    return () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
  }, [dragging, setRightWidth]);

  if (activeView !== 'chat' || !rightOpen) return null;

  const primaryTabs = TABS.filter((tab) => !tab.proOnly);
  const proTabs = proMode ? TABS.filter((tab) => tab.proOnly) : [];
  const allVisible = [...primaryTabs, ...proTabs];
  const currentTab = allVisible.some((t) => t.id === workbenchTab) ? workbenchTab : 'tasks';
  const currentProTab = proTabs.find((t) => t.id === currentTab);

  return (
    <aside
      style={{ width: `${rightWidth}px` }}
      aria-label="功能区"
      className="fw-rail-in relative flex h-full shrink-0 flex-col border-l border-[var(--border-subtle)] bg-[var(--bg-surface)]"
    >
      <div
        onMouseDown={() => setDragging(true)}
        title="拖动调整宽度"
        className={cn(
          'absolute bottom-0 left-0 top-0 z-10 w-1 cursor-col-resize hover:bg-[var(--accent)]/60',
          dragging && 'bg-[var(--accent)]/60'
        )}
      />
      <div className="flex h-10 shrink-0 items-center justify-between gap-1 border-b border-[var(--border-subtle)] px-2">
        <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-0.5">
          {primaryTabs.map((tab) => {
            const active = currentTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => openWorkbenchTab(tab.id)}
                aria-pressed={active}
                className={cn(
                  'inline-flex shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap rounded-md px-2 py-1 text-[11px] font-medium transition-colors',
                  active
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                )}
              >
                {tab.icon}
                <span>{tab.label}</span>
              </button>
            );
          })}
          {proTabs.length > 0 && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <button
                  type="button"
                  title="高级工具：时间旅行 / 轨迹回放 / 终端（每个里面都有通俗说明）"
                  aria-label="更多高级工具"
                  className={cn(
                    'inline-flex shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap rounded-md px-2 py-1 text-[11px] font-medium transition-colors',
                    currentProTab
                      ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                      : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                  )}
                >
                  {currentProTab ? currentProTab.icon : <MoreHorizontal className="h-3.5 w-3.5" />}
                  <span>{currentProTab ? currentProTab.label : '更多'}</span>
                  <ChevronDown className="h-3 w-3 opacity-60" />
                </button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <div className="px-2 py-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)]">
                  高级工具
                </div>
                {proTabs.map((tab) => (
                  <DropdownMenuItem key={tab.id} onClick={() => openWorkbenchTab(tab.id)}>
                    {tab.icon}
                    <span className="flex-1">{tab.label}</span>
                    {currentTab === tab.id && <Check className="h-3.5 w-3.5 text-[var(--accent)]" />}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
        <button
          type="button"
          onClick={() => setRightOpen(false)}
          title="收起功能区"
          aria-label="收起功能区"
          className="shrink-0 cursor-pointer rounded-md p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>

      <div key={currentTab} className="fw-tab-in flex min-h-0 flex-1 flex-col p-3">
        {currentTab === 'preview' && <PreviewTab />}
        {currentTab === 'tasks' && <TaskStepsPane />}
        {currentTab === 'files' && <FilesPane />}
        {currentTab === 'timetravel' && (
          <div className="min-h-0 flex-1 overflow-y-auto">
            <TimeTravelPane />
          </div>
        )}
        {currentTab === 'replay' && (
          <div className="min-h-0 flex-1 overflow-y-auto">
            <ReplayPane />
          </div>
        )}
        {currentTab === 'terminal' && (
          <div className="min-h-0 flex-1 overflow-y-auto">
            <TerminalPane />
          </div>
        )}
      </div>
    </aside>
  );
}
