import React, { useEffect, useState } from 'react';
import {
  Code2,
  GitCompareArrows,
  History,
  Sparkles,
  Terminal as TerminalIcon,
  X,
} from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import type { WorkbenchTab } from '@/lib/types';
import { PreviewPane } from '@/components/workbench/PreviewPane';
import { ArtifactPane } from '@/components/workbench/ArtifactPane';
import { TimeTravelPane } from '@/components/workbench/TimeTravelPane';
import { ReplayPane } from '@/components/workbench/ReplayPane';
import { TerminalPane } from '@/components/workbench/TerminalPane';

const TABS: Array<{
  id: WorkbenchTab;
  label: string;
  icon: React.ReactNode;
  desktopOnly?: boolean;
  requiresTerminal?: boolean;
  proOnly?: boolean;
}> = [
  { id: 'preview', label: '代码 / Diff', icon: <Code2 className="h-3.5 w-3.5" />, desktopOnly: true, proOnly: true },
  { id: 'artifact', label: 'Artifact 画布', icon: <Sparkles className="h-3.5 w-3.5" /> },
  { id: 'timetravel', label: '时间旅行 & 预演', icon: <History className="h-3.5 w-3.5" />, proOnly: true },
  { id: 'replay', label: '轨迹回放', icon: <GitCompareArrows className="h-3.5 w-3.5" />, proOnly: true },
  {
    id: 'terminal',
    label: '终端',
    icon: <TerminalIcon className="h-3.5 w-3.5" />,
    desktopOnly: true,
    requiresTerminal: true,
    proOnly: true,
  },
];

export function RightWorkbench() {
  const { activeView, rightOpen, setRightOpen, workbenchTab, openWorkbenchTab, proMode } = useUIStore();
  const { caps, platformMode } = useWorkbenchStore();
  const [width, setWidth] = useState(440);
  const [dragging, setDragging] = useState(false);

  useEffect(() => {
    if (!dragging) return;
    const onMove = (e: MouseEvent) => {
      const next = Math.min(760, Math.max(320, window.innerWidth - e.clientX));
      setWidth(next);
    };
    const onUp = () => setDragging(false);
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    return () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
  }, [dragging]);

  if (activeView !== 'chat' || !rightOpen) return null;

  const isDesktop = platformMode === 'desktop';
  const visibleTabs = TABS.filter(
    (tab) =>
      (!tab.proOnly || proMode) &&
      (!tab.desktopOnly || isDesktop) &&
      (!tab.requiresTerminal || caps.desktopShell)
  );
  const currentTab = visibleTabs.some((t) => t.id === workbenchTab)
    ? workbenchTab
    : visibleTabs[0]?.id || 'artifact';

  return (
    <aside
      style={{ width: `${width}px` }}
      className="relative flex h-full shrink-0 flex-col border-l border-[var(--border-subtle)] bg-[var(--bg-surface)]"
    >
      {/* Resize Handle */}
      <div
        onMouseDown={() => setDragging(true)}
        className="absolute left-0 top-0 bottom-0 z-10 w-1 cursor-col-resize hover:bg-[var(--accent)]/60"
      />

      {/* Tabs Header */}
      <div className="flex h-10 shrink-0 items-center justify-between border-b border-[var(--border-subtle)] px-2 gap-1">
        <div className="flex flex-1 items-center gap-0.5 overflow-x-auto no-scrollbar">
          {visibleTabs.map((tab) => {
            const active = currentTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => openWorkbenchTab(tab.id)}
                className={cn(
                  'inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-[11px] font-medium transition-colors cursor-pointer',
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
        </div>
        <button
          type="button"
          onClick={() => setRightOpen(false)}
          title="收起工作台"
          className="shrink-0 rounded-md p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>

      {/* Body */}
      <div className="flex-1 overflow-y-auto p-3">
        {currentTab === 'preview' && <PreviewPane />}
        {currentTab === 'artifact' && <ArtifactPane />}
        {currentTab === 'timetravel' && <TimeTravelPane />}
        {currentTab === 'replay' && <ReplayPane />}
        {currentTab === 'terminal' && <TerminalPane />}
      </div>
    </aside>
  );
}
