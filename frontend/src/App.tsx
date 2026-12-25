import { Toaster } from 'sonner';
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
import {
  CommandPalette,
  DeleteSessionModal,
  DragDropOverlay,
  NewSessionModal,
  WorkspaceBrowserModal,
} from '@/components/Modals';

function WorkspaceShell() {
  const { theme, caps, activeView } = useFlintway();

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
            <ComposerDock />
          </main>
        ) : (
          <MainViewHost />
        )}
        <RightWorkbench />
      </div>
      <Statusbar />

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
  const isQuickBar =
    typeof window !== 'undefined' &&
    new URLSearchParams(window.location.search).get('mode') === 'quickbar';

  return (
    <FlintwayProvider>
      {isQuickBar ? <QuickBar /> : <WorkspaceShell />}
    </FlintwayProvider>
  );
}
