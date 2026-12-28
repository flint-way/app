import { useEffect } from 'react';
import { Toaster, toast } from 'sonner';
import { onWailsEvent } from '@/lib/wails';
import type { ClipboardEntry } from '@/lib/types';
import { FlintwayProvider, useFlintway } from '@/store/useFlintwayStore';
import { Titlebar } from '@/components/Titlebar';
import { ActivityRail } from '@/components/ActivityRail';
import { LeftSidebar } from '@/components/LeftSidebar';
import { ChatPane } from '@/components/ChatPane';
import { ComposerDock } from '@/components/ComposerDock';
import { MainViewHost } from '@/components/MainViewHost';
import { RightWorkbench } from '@/components/RightWorkbench';
import { Statusbar } from '@/components/Statusbar';
import { QuickBar } from '@/components/QuickBar';
import { DesktopPet } from '@/components/DesktopPet';
import {
  CommandPalette,
  DeleteSessionModal,
  DragDropOverlay,
  NewSessionModal,
  WorkspaceBrowserModal,
} from '@/components/Modals';

function WorkspaceShell() {
  const { theme, caps, activeView, entries, proMode, sendMessage, setActiveView, interview, pendingConfirm, pendingPlan, pendingAsk } =
    useFlintway();
  const hasMessages =
    entries.some((e) => e.kind === 'user' || e.kind === 'assistant' || e.kind === 'proactive') ||
    Boolean(interview || pendingConfirm || pendingPlan || pendingAsk);

  useEffect(() => {
    return onWailsEvent<ClipboardEntry>('desktop:clipboard_suggest', (entry) => {
      const firstAction = entry.actions?.[0];
      if (!firstAction) return;
      toast.info(`剪贴板检测到${entry.kind === 'url' ? '链接' : entry.kind === 'error' ? '报错' : entry.kind === 'json' ? 'JSON' : '英文内容'}`, {
        description: entry.preview,
        action: {
          label: firstAction.label,
          onClick: () => {
            setActiveView('chat');
            void sendMessage(firstAction.prompt);
          },
        },
      });
    });
  }, [sendMessage, setActiveView]);

  return (
    <div
      data-file-drop-target={caps.hostBridge ? 'true' : undefined}
      className="flex h-screen w-screen flex-col overflow-hidden bg-[var(--bg-base)] text-[var(--text-primary)]"
    >
      <Titlebar />
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <ActivityRail />
        {activeView === 'chat' && <LeftSidebar />}
        {activeView === 'chat' ? (
          <main className="flex min-w-0 flex-1 flex-col overflow-hidden">
            <ChatPane />
            {hasMessages && <ComposerDock />}
          </main>
        ) : (
          <MainViewHost />
        )}
        <RightWorkbench />
      </div>
      {proMode && <Statusbar />}

      <CommandPalette />
      <WorkspaceBrowserModal />
      <NewSessionModal />
      <DeleteSessionModal />
      <DragDropOverlay />
      <Toaster theme={theme} position="bottom-right" richColors closeButton />
    </div>
  );
}

export default function App() {
  const mode =
    typeof window !== 'undefined'
      ? new URLSearchParams(window.location.search).get('mode')
      : null;

  if (mode === 'pet') {
    if (typeof document !== 'undefined') {
      document.documentElement.dataset.mode = 'pet';
    }
    return <DesktopPet />;
  }

  return (
    <FlintwayProvider>
      {mode === 'quickbar' ? <QuickBar /> : <WorkspaceShell />}
    </FlintwayProvider>
  );
}
