import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { apiErrorText } from '@/lib/apiError';
import type {
  ActiveView,
  LeftView,
  AppSettings,
  SessionItem,
  SettingsSection,
  TaskHistoryItem,
  ThemeMode,
  UserSettings,
  WorkbenchTab,
} from '@/lib/types';

export interface UIContextValue {
  theme: ThemeMode;
  setTheme: (t: ThemeMode) => void;
  toggleTheme: (origin?: { x: number; y: number }) => void;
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
  /** 右栏宽度（可拖拽，持久化） */
  rightWidth: number;
  setRightWidth: (w: number) => void;
  /** 左栏「项目 / 对话」双区折叠状态（持久化） */
  projectsSectionOpen: boolean;
  setProjectsSectionOpen: (v: boolean) => void;
  chatsSectionOpen: boolean;
  setChatsSectionOpen: (v: boolean) => void;
  /** 设置页当前分类；不常用功能入口都在设置内 */
  settingsSection: SettingsSection;
  /** 设置大弹框开关：打开不切走当前视图，关后回到原对话不丢状态 */
  settingsOpen: boolean;
  openSettings: (section?: SettingsSection) => void;
  closeSettings: () => void;

  settings: UserSettings;
  updateSettings: (patch: Partial<UserSettings>) => void;
  /** settings.json 全集（null = 还没加载完） */
  appSettings: AppSettings | null;
  settingsPath: string;
  patchAppSettings: (patch: Record<string, unknown>) => Promise<void>;
  /** 新手引导是否打开（首次/设置重跑） */
  onboardingOpen: boolean;
  setOnboardingOpen: (v: boolean) => void;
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
  composerDraftInsert: { text: string; seq: number; replace?: boolean } | null;
  insertIntoComposer: (text: string, opts?: { replace?: boolean }) => void;
  /** 对话流预览卡片「在右侧面板打开」时请求 ArtifactPane 定位的代码块 */
  requestedArtifact: { content: string; seq: number } | null;
  previewArtifactCode: (code: string) => void;
}

const UIContext = createContext<UIContextValue | null>(null);

export function UIProvider({ children }: { children: React.ReactNode }) {
  const [theme, setThemeState] = useState<ThemeMode>('dark');
  const [leftCollapsed, setLeftCollapsedState] = useState<boolean>(() => {
    try {
      return window.localStorage.getItem('flintway.leftCollapsed') === '1';
    } catch {
      return false;
    }
  });
  const setLeftCollapsed = useCallback<React.Dispatch<React.SetStateAction<boolean>>>((action) => {
    setLeftCollapsedState((prev) => {
      const next = typeof action === 'function' ? (action as (v: boolean) => boolean)(prev) : action;
      try {
        window.localStorage.setItem('flintway.leftCollapsed', next ? '1' : '0');
      } catch {}
      return next;
    });
  }, []);
  const [leftView, setLeftView] = useState<LeftView>('sessions');
  const lsGet = (k: string) => {
    try { return window.localStorage.getItem(k); } catch { return null; }
  };
  const lsSet = (k: string, v: string) => {
    try { window.localStorage.setItem(k, v); } catch {}
  };
  const [rightOpen, setRightOpenState] = useState<boolean>(() => lsGet('flintway.rightOpen') === '1');
  const setRightOpen = useCallback<React.Dispatch<React.SetStateAction<boolean>>>((action) => {
    setRightOpenState((prev) => {
      const next = typeof action === 'function' ? (action as (v: boolean) => boolean)(prev) : action;
      lsSet('flintway.rightOpen', next ? '1' : '0');
      return next;
    });
  }, []);
  const [rightWidth, setRightWidthState] = useState<number>(() => {
    const v = Number(lsGet('flintway.rightWidth'));
    return v >= 300 && v <= 760 ? v : 400;
  });
  const setRightWidth = useCallback((w: number) => {
    const next = Math.min(760, Math.max(300, Math.round(w)));
    setRightWidthState(next);
    lsSet('flintway.rightWidth', String(next));
  }, []);
  const [projectsSectionOpen, setProjectsSectionOpenState] = useState(() => lsGet('flintway.projectsOpen') !== '0');
  const setProjectsSectionOpen = useCallback((v: boolean) => {
    setProjectsSectionOpenState(v);
    lsSet('flintway.projectsOpen', v ? '1' : '0');
  }, []);
  const [chatsSectionOpen, setChatsSectionOpenState] = useState(() => lsGet('flintway.chatsOpen') !== '0');
  const setChatsSectionOpen = useCallback((v: boolean) => {
    setChatsSectionOpenState(v);
    lsSet('flintway.chatsOpen', v ? '1' : '0');
  }, []);
  const [activeView, setActiveView] = useState<ActiveView>('chat');
  const [settingsSection, setSettingsSection] = useState<SettingsSection>('general');
  const [settingsOpen, setSettingsOpen] = useState(false);
  const openSettings = useCallback(
    (section: SettingsSection = 'general') => {
      setSettingsSection(section);
      setSettingsOpen(true);
      // 旧一级视图（指标/剪贴板等）重定向进来时，背景落回对话，不留空白页
      setActiveView((v) => (v === 'chat' || v === 'today' ? v : 'chat'));
    },
    []
  );
  const closeSettings = useCallback(() => setSettingsOpen(false), []);
  const [workbenchTab, setWorkbenchTabState] = useState<WorkbenchTab>(() => {
    const v = lsGet('flintway.rightTab') as WorkbenchTab | null;
    return v && ['preview', 'tasks', 'files', 'artifact'].includes(v) ? v : 'tasks';
  });
  const setWorkbenchTab = useCallback<React.Dispatch<React.SetStateAction<WorkbenchTab>>>((action) => {
    setWorkbenchTabState((prev) => {
      const next = typeof action === 'function' ? (action as (v: WorkbenchTab) => WorkbenchTab)(prev) : action;
      lsSet('flintway.rightTab', next);
      return next;
    });
  }, []);

  const [settings, setSettings] = useState<UserSettings>({});
  const settingsRef = useRef<UserSettings>({});
  settingsRef.current = settings;
  const themeRef = useRef<ThemeMode>('dark');
  themeRef.current = theme;
  const [appSettings, setAppSettings] = useState<AppSettings | null>(null);
  const [settingsPath, setSettingsPath] = useState('');
  const [onboardingOpen, setOnboardingOpen] = useState(false);
  const settingsLoadedRef = useRef(false);
  const [hiddenExtensions, setHiddenExtensions] = useState<string[]>([]);
  const [taskHistory, setTaskHistory] = useState<TaskHistoryItem[]>([]);

  const [cmdPaletteOpen, setCmdPaletteOpen] = useState(false);
  const [workspaceModalOpen, setWorkspaceModalOpen] = useState(false);
  const [newSessionModalOpen, setNewSessionModalOpen] = useState(false);
  const [deleteSessionTarget, setDeleteSessionTarget] = useState<SessionItem | null>(null);
  const [composerDraftInsert, setComposerDraftInsert] = useState<{ text: string; seq: number; replace?: boolean } | null>(null);

  useEffect(() => {
    let alive = true;
    void api
      .getAppState()
      .then((st) => {
        if (!alive) return;
        setThemeState(st.theme === 'light' ? 'light' : 'dark');
        setSettings({
          scale: st.scale || 1,
          reduceMotion: Boolean(st.reduce_motion),
          defaultPerm: st.default_perm || 'ask',
          proMode: Boolean(st.pro_mode),
        });
        setHiddenExtensions(st.hidden_extensions || []);
        setTaskHistory(st.task_history || []);
      })
      .catch(() => {});
    void api
      .getSettings()
      .then((res) => {
        if (!alive || !res.settings) return;
        const st = res.settings;
        setAppSettings(st);
        setSettingsPath(res.path || '');
        settingsLoadedRef.current = true;
        // settings.json 是全集：外观/布局/默认视图以它为准（手改热生效靠重新拉取）
        setThemeState(st.appearance.theme === 'light' ? 'light' : 'dark');
        setSettings({
          scale: st.appearance.scale || 1,
          reduceMotion: Boolean(st.appearance.reduce_motion),
          defaultPerm: st.agent.default_perm || 'ask',
          proMode: Boolean(st.appearance.pro_mode),
        });
        setLeftCollapsedState(Boolean(st.layout.left_collapsed));
        setRightOpenState(Boolean(st.layout.right_open));
        if (st.layout.right_width >= 300 && st.layout.right_width <= 760) {
          setRightWidthState(st.layout.right_width);
        }
        if (['preview', 'tasks', 'files'].includes(st.layout.right_tab)) {
          setWorkbenchTabState(st.layout.right_tab as WorkbenchTab);
        }
        setProjectsSectionOpenState(st.layout.projects_open !== false);
        setChatsSectionOpenState(st.layout.chats_open !== false);
        setActiveView(st.general.default_view === 'chat' ? 'chat' : 'today');
        if (!st.general.onboarded) setOnboardingOpen(true);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  const setTheme = useCallback((t: ThemeMode) => {
    const prev = themeRef.current;
    setThemeState(t);
    document.documentElement.setAttribute('data-theme', t);
    document.documentElement.classList.toggle('dark', t === 'dark');
    void api.patchAppState({ theme: t }).catch((e) => {
      // 保存失败：主题恢复为后端已保存值并 toast 说明，不能假装已保存。
      setThemeState(prev);
      document.documentElement.setAttribute('data-theme', prev);
      document.documentElement.classList.toggle('dark', prev === 'dark');
      toast.error(`保存主题失败，已恢复原主题：${apiErrorText(e)}`);
    });
  }, []);

  // 主题切换圆形扩散：以点击点为圆心，新主题 clip-path circle 扩散覆盖。
  // 兼容检测 document.startViewTransition（WebView2 支持、旧 WKWebView 可能没有）；
  // 不支持 / 减少动效 / 无点击点（命令面板）时直接切换，持久化路径不变。
  const toggleTheme = useCallback(
    (origin?: { x: number; y: number }) => {
      const next: ThemeMode = theme === 'dark' ? 'light' : 'dark';
      const reduceMotion =
        document.documentElement.dataset.reduceMotion === '1' ||
        window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
      const startViewTransition = (
        document as Document & {
          startViewTransition?: (cb: () => void) => { finished: Promise<void> };
        }
      ).startViewTransition?.bind(document);
      if (!origin || reduceMotion || !startViewTransition) {
        setTheme(next);
        return;
      }
      const { x, y } = origin;
      const radius = Math.hypot(
        Math.max(x, window.innerWidth - x),
        Math.max(y, window.innerHeight - y)
      );
      const root = document.documentElement;
      root.style.setProperty('--theme-x', `${x}px`);
      root.style.setProperty('--theme-y', `${y}px`);
      root.style.setProperty('--theme-r', `${radius}px`);
      root.classList.add('fw-theme-vt');
      try {
        const vt = startViewTransition(() => {
          // flushSync 让新主题在快照前完成渲染
          flushSync(() => setTheme(next));
        });
        void vt.finished.finally(() => root.classList.remove('fw-theme-vt'));
      } catch {
        root.classList.remove('fw-theme-vt');
        setTheme(next);
      }
    },
    [theme, setTheme]
  );

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    document.documentElement.classList.toggle('dark', theme === 'dark');
  }, [theme]);

  useEffect(() => {
    document.documentElement.style.setProperty('--ui-scale', String(settings.scale || 1));
    document.documentElement.dataset.reduceMotion = settings.reduceMotion ? '1' : '0';
  }, [settings]);

  const updateSettings = useCallback((patch: Partial<UserSettings>) => {
    const prev = settingsRef.current;
    setSettings((p) => ({ ...p, ...patch }));
    void api
      .patchAppState({
        scale: patch.scale,
        reduce_motion: patch.reduceMotion,
        pro_mode: patch.proMode,
        default_perm: patch.defaultPerm,
      })
      .catch((e) => {
        // 保存失败：开关弹回后端已保存状态 + toast 说明原因。
        setSettings(prev);
        toast.error(`保存设置失败，开关已恢复原状态：${apiErrorText(e)}`);
      });
  }, []);

  const patchAppSettings = useCallback(async (patch: Record<string, unknown>) => {
    try {
      const res = await api.patchSettings(patch);
      if (res.error) {
        toast.error(`保存设置失败，开关已恢复原状态：${res.error}`);
        return;
      }
      if (res.settings) {
        setAppSettings(res.settings);
        setSettingsPath(res.path || '');
        setThemeState(res.settings.appearance.theme === 'light' ? 'light' : 'dark');
        setSettings({
          scale: res.settings.appearance.scale || 1,
          reduceMotion: Boolean(res.settings.appearance.reduce_motion),
          defaultPerm: res.settings.agent.default_perm || 'ask',
          proMode: Boolean(res.settings.appearance.pro_mode),
        });
      }
    } catch (e) {
      // 未乐观更新 appSettings：开关保持后端已保存状态（弹回），
      // toast 必须说明失败原因，不能无提示弹回。
      toast.error(`保存设置失败，开关已恢复原状态：${apiErrorText(e)}`);
    }
  }, []);

  // 布局状态持久化进 settings.json（防抖，避免拖拽时刷接口）
  const layoutTimerRef = useRef<number | undefined>(undefined);
  useEffect(() => {
    if (!settingsLoadedRef.current) return;
    window.clearTimeout(layoutTimerRef.current);
    layoutTimerRef.current = window.setTimeout(() => {
      void api
        .patchSettings({
          layout: {
            left_collapsed: leftCollapsed,
            right_open: rightOpen,
            right_width: rightWidth,
            right_tab: workbenchTab,
            projects_open: projectsSectionOpen,
            chats_open: chatsSectionOpen,
          },
        })
        .catch((e) => toast.error(`保存布局设置失败：${apiErrorText(e)}`));
    }, 600);
  }, [leftCollapsed, rightOpen, rightWidth, workbenchTab, projectsSectionOpen, chatsSectionOpen]);

  const proMode = Boolean(settings.proMode);
  const toggleProMode = useCallback(() => {
    updateSettings({ proMode: !proMode });
  }, [proMode, updateSettings]);

  const openWorkbenchTab = useCallback(
    (tab: WorkbenchTab) => {
      // 不常用功能不再占一级界面：旧入口一律落到设置对应分类，功能不砍。
      const sectionMap: Partial<Record<WorkbenchTab, SettingsSection>> = {
        schedules: 'automation',
        config: 'perception',
        tools: 'extensions',
        extensions: 'extensions',
        models: 'model',
        permissions: 'agent',
        metrics: 'advanced',
        settings: 'general',
      };
      const section = sectionMap[tab];
      if (section) {
        openSettings(section);
        return;
      }
      setActiveView('chat');
      setWorkbenchTab(tab === 'artifact' ? 'preview' : tab);
      setRightOpen(true);
    },
    [openSettings, setRightOpen, setWorkbenchTab]
  );

  const toggleExtensionHidden = useCallback((name: string) => {
    let prevList: string[] = [];
    setHiddenExtensions((prev) => {
      prevList = prev;
      return prev.includes(name) ? prev.filter((x) => x !== name) : [...prev, name];
    });
    void api
      .toggleExtensionTool(name)
      .then((res) => setHiddenExtensions(res.hidden_extensions || []))
      .catch((e) => {
        setHiddenExtensions(prevList);
        toast.error(`保存扩展开关失败，已恢复原状态：${apiErrorText(e)}`);
      });
  }, []);

  const recordTaskHistory = useCallback((name: string) => {
    void api
      .addTaskHistory(name)
      .then((res) => setTaskHistory(res.task_history || []))
      .catch(() => {});
  }, []);

  const insertIntoComposer = useCallback((text: string, opts?: { replace?: boolean }) => {
    setComposerDraftInsert((prev) => ({ text, seq: (prev?.seq || 0) + 1, replace: opts?.replace }));
  }, []);

  const [requestedArtifact, setRequestedArtifact] = useState<{ content: string; seq: number } | null>(null);
  const previewArtifactCode = useCallback((code: string) => {
    setRequestedArtifact((prev) => ({ content: code, seq: (prev?.seq || 0) + 1 }));
    setActiveView('chat');
    setWorkbenchTab('preview');
    setRightOpen(true);
  }, []);

  useEffect(() => {
    const matchShortcut = (spec: string | undefined, fallback: string) => {
      const parts = (spec || fallback).toLowerCase().split('+').map((x) => x.trim());
      const key = parts[parts.length - 1];
      return (e: KeyboardEvent) =>
        e.key.toLowerCase() === key &&
        (parts.includes('ctrl') || parts.includes('cmd') || parts.includes('meta')
          ? e.ctrlKey || e.metaKey
          : !e.ctrlKey && !e.metaKey) &&
        (parts.includes('shift') ? e.shiftKey : !e.shiftKey) &&
        (parts.includes('alt') ? e.altKey : !e.altKey);
    };
    const sc = appSettings?.shortcuts;
    const onKeyDown = (e: KeyboardEvent) => {
      if (matchShortcut(sc?.command_palette, 'ctrl+shift+p')(e)) {
        e.preventDefault();
        setCmdPaletteOpen((v) => !v);
      } else if (matchShortcut(sc?.new_chat, 'ctrl+k')(e)) {
        e.preventDefault();
        setNewSessionModalOpen(true);
      } else if (matchShortcut(sc?.toggle_sidebar, 'ctrl+b')(e)) {
        e.preventDefault();
        setLeftCollapsed((v) => !v);
      } else if (matchShortcut(sc?.open_settings, 'ctrl+,')(e)) {
        e.preventDefault();
        openSettings();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [openSettings, setLeftCollapsed, appSettings?.shortcuts]);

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
      rightWidth,
      setRightWidth,
      projectsSectionOpen,
      setProjectsSectionOpen,
      chatsSectionOpen,
      setChatsSectionOpen,
      settingsSection,
      settingsOpen,
      openSettings,
      closeSettings,
      settings,
      updateSettings,
      appSettings,
      settingsPath,
      patchAppSettings,
      onboardingOpen,
      setOnboardingOpen,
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
      requestedArtifact,
      previewArtifactCode,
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
      rightWidth,
      setRightWidth,
      projectsSectionOpen,
      setProjectsSectionOpen,
      chatsSectionOpen,
      setChatsSectionOpen,
      settingsSection,
      settingsOpen,
      openSettings,
      closeSettings,
      settings,
      updateSettings,
      appSettings,
      settingsPath,
      patchAppSettings,
      onboardingOpen,
      setOnboardingOpen,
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
      requestedArtifact,
      previewArtifactCode,
    ]
  );

  return <UIContext.Provider value={value}>{children}</UIContext.Provider>;
}

export function useUIStore(): UIContextValue {
  const ctx = useContext(UIContext);
  if (!ctx) throw new Error('useUIStore must be used within UIProvider');
  return ctx;
}
