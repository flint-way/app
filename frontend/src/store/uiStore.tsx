import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { readStoredJSON } from './helpers';
import type {
  ActiveView,
  LeftView,
  SessionItem,
  TaskHistoryItem,
  ThemeMode,
  UserSettings,
  WorkbenchTab,
} from '@/lib/types';

export interface UIContextValue {
  theme: ThemeMode;
  setTheme: (t: ThemeMode) => void;
  toggleTheme: () => void;
  leftCollapsed: boolean;
  setLeftCollapsed: React.Dispatch<React.SetStateAction<boolean>>;
  leftView: LeftView;
  setLeftView: (v: LeftView) => void;
  rightOpen: boolean;
  setRightOpen: React.Dispatch<React.SetStateAction<boolean>>;
  activeView: ActiveView;
  setActiveView: (v: ActiveView) => void;
  workbenchTab: WorkbenchTab;
  setWorkbenchTab: React.Dispatch<React.SetStateAction<WorkbenchTab>>;
  openWorkbenchTab: (tab: WorkbenchTab) => void;

  settings: UserSettings;
  updateSettings: (patch: Partial<UserSettings>) => void;
  proMode: boolean;
  toggleProMode: () => void;
  hiddenExtensions: string[];
  toggleExtensionHidden: (name: string) => void;
  taskHistory: TaskHistoryItem[];
  recordTaskHistory: (name: string) => void;

  cmdPaletteOpen: boolean;
  setCmdPaletteOpen: React.Dispatch<React.SetStateAction<boolean>>;
  workspaceModalOpen: boolean;
  setWorkspaceModalOpen: React.Dispatch<React.SetStateAction<boolean>>;
  newSessionModalOpen: boolean;
  setNewSessionModalOpen: React.Dispatch<React.SetStateAction<boolean>>;
  deleteSessionTarget: SessionItem | null;
  setDeleteSessionTarget: React.Dispatch<React.SetStateAction<SessionItem | null>>;
  composerDraftInsert: { text: string; seq: number } | null;
  insertIntoComposer: (text: string) => void;
}

const UIContext = createContext<UIContextValue | null>(null);

export function UIProvider({ children }: { children: React.ReactNode }) {
  const [theme, setThemeState] = useState<ThemeMode>(
    () => (localStorage.getItem('flintway_theme') === 'light' ? 'light' : 'dark')
  );
  const [leftCollapsed, setLeftCollapsed] = useState(false);
  const [leftView, setLeftView] = useState<LeftView>('sessions');
  const [rightOpen, setRightOpen] = useState(false);
  const [activeView, setActiveView] = useState<ActiveView>('chat');
  const [workbenchTab, setWorkbenchTab] = useState<WorkbenchTab>('preview');

  const [settings, setSettings] = useState<UserSettings>(() => readStoredJSON('flintway_settings', {}));
  const [hiddenExtensions, setHiddenExtensions] = useState<string[]>(() =>
    readStoredJSON('flintway_ext_hidden', [])
  );
  const [taskHistory, setTaskHistory] = useState<TaskHistoryItem[]>(() =>
    readStoredJSON('flintway_task_history', [])
  );

  const [cmdPaletteOpen, setCmdPaletteOpen] = useState(false);
  const [workspaceModalOpen, setWorkspaceModalOpen] = useState(false);
  const [newSessionModalOpen, setNewSessionModalOpen] = useState(false);
  const [deleteSessionTarget, setDeleteSessionTarget] = useState<SessionItem | null>(null);
  const [composerDraftInsert, setComposerDraftInsert] = useState<{ text: string; seq: number } | null>(null);

  const setTheme = useCallback((t: ThemeMode) => {
    setThemeState(t);
    localStorage.setItem('flintway_theme', t);
    document.documentElement.setAttribute('data-theme', t);
    document.documentElement.classList.toggle('dark', t === 'dark');
  }, []);

  const toggleTheme = useCallback(() => {
    setTheme(theme === 'dark' ? 'light' : 'dark');
  }, [theme, setTheme]);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    document.documentElement.classList.toggle('dark', theme === 'dark');
  }, [theme]);

  useEffect(() => {
    document.documentElement.style.setProperty('--ui-scale', String(settings.scale || 1));
    document.documentElement.dataset.reduceMotion = settings.reduceMotion ? '1' : '0';
  }, [settings]);

  const updateSettings = useCallback((patch: Partial<UserSettings>) => {
    setSettings((prev) => {
      const next = { ...prev, ...patch };
      localStorage.setItem('flintway_settings', JSON.stringify(next));
      return next;
    });
  }, []);

  const proMode = Boolean(settings.proMode);
  const toggleProMode = useCallback(() => {
    updateSettings({ proMode: !proMode });
  }, [proMode, updateSettings]);

  const openWorkbenchTab = useCallback((tab: WorkbenchTab) => {
    const viewMap: Partial<Record<WorkbenchTab, ActiveView>> = {
      tasks: 'tasks',
      schedules: 'schedules',
      config: 'knowledge',
      tools: 'extensions',
      extensions: 'extensions',
      models: 'models',
      permissions: 'security',
      metrics: 'metrics',
      settings: 'settings',
    };
    const targetView = viewMap[tab];
    if (targetView) {
      setActiveView(targetView);
      return;
    }
    setActiveView('chat');
    setWorkbenchTab(tab);
    setRightOpen(true);
  }, []);

  const toggleExtensionHidden = useCallback((name: string) => {
    setHiddenExtensions((prev) => {
      const next = prev.includes(name) ? prev.filter((x) => x !== name) : [...prev, name];
      localStorage.setItem('flintway_ext_hidden', JSON.stringify(next));
      return next;
    });
  }, []);

  const recordTaskHistory = useCallback((name: string) => {
    setTaskHistory((prev) => {
      const next = [
        { name, at: new Date().toLocaleTimeString('zh-CN', { hour12: false }) },
        ...prev,
      ].slice(0, 12);
      localStorage.setItem('flintway_task_history', JSON.stringify(next));
      return next;
    });
  }, []);

  const insertIntoComposer = useCallback((text: string) => {
    setComposerDraftInsert((prev) => ({ text, seq: (prev?.seq || 0) + 1 }));
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === 'p') {
        e.preventDefault();
        setCmdPaletteOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setNewSessionModalOpen(true);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        setLeftCollapsed((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key === ',') {
        e.preventDefault();
        openWorkbenchTab('settings');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [openWorkbenchTab]);

  const value = useMemo<UIContextValue>(
    () => ({
      theme,
      setTheme,
      toggleTheme,
      leftCollapsed,
      setLeftCollapsed,
      leftView,
      setLeftView,
      rightOpen,
      setRightOpen,
      activeView,
      setActiveView,
      workbenchTab,
      setWorkbenchTab,
      openWorkbenchTab,
      settings,
      updateSettings,
      proMode,
      toggleProMode,
      hiddenExtensions,
      toggleExtensionHidden,
      taskHistory,
      recordTaskHistory,
      cmdPaletteOpen,
      setCmdPaletteOpen,
      workspaceModalOpen,
      setWorkspaceModalOpen,
      newSessionModalOpen,
      setNewSessionModalOpen,
      deleteSessionTarget,
      setDeleteSessionTarget,
      composerDraftInsert,
      insertIntoComposer,
    }),
    [
      theme,
      setTheme,
      toggleTheme,
      leftCollapsed,
      leftView,
      rightOpen,
      activeView,
      workbenchTab,
      openWorkbenchTab,
      settings,
      updateSettings,
      proMode,
      toggleProMode,
      hiddenExtensions,
      toggleExtensionHidden,
      taskHistory,
      recordTaskHistory,
      cmdPaletteOpen,
      workspaceModalOpen,
      newSessionModalOpen,
      deleteSessionTarget,
      composerDraftInsert,
      insertIntoComposer,
    ]
  );

  return <UIContext.Provider value={value}>{children}</UIContext.Provider>;
}

export function useUIStore(): UIContextValue {
  const ctx = useContext(UIContext);
  if (!ctx) throw new Error('useUIStore must be used within UIProvider');
  return ctx;
}
