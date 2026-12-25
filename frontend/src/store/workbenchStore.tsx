import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { computeCaps, readStoredJSON } from './helpers';
import { useUIStore } from './uiStore';
import type {
  ChatEntry,
  DiffFile,
  FSNode,
  MetricsData,
  ModelsResponse,
  PermissionMode,
  PlatformCaps,
  PlatformMode,
  PreviewState,
  RAGStatus,
  SessionItem,
  ToolDef,
  WorkspaceProject,
} from '@/lib/types';

export interface ChatBridgeCallbacks {
  setEntries: React.Dispatch<React.SetStateAction<ChatEntry[]>>;
  clearLiveSteps: () => void;
  isBusy: () => boolean;
  loadMessages: (id: string) => Promise<void>;
}

export interface WorkbenchContextValue {
  platformMode: PlatformMode;
  hostAvailable: boolean;
  hostAvailableRef: React.MutableRefObject<boolean>;
  caps: PlatformCaps;
  hasCap: (name: string) => boolean;
  callNative: (action: string, args?: Record<string, unknown>) => Promise<Record<string, unknown> | null>;
  windowMaximized: boolean;
  windowPinned: boolean;
  syncWindowState: () => Promise<void>;
  toggleWindowPin: () => Promise<void>;
  openNewWindow: () => Promise<void>;
  readClipboardToComposer: () => Promise<void>;
  openInEditor: (path: string, line?: number | null) => Promise<void>;
  notifyDesktop: (title: string, body: string) => void;

  workdir: string;
  projects: WorkspaceProject[];
  loadProjects: () => Promise<void>;
  changeWorkspace: (path: string) => Promise<boolean>;
  removeProject: (path: string) => Promise<void>;
  workspaceFiles: string[];
  loadWorkspaceFiles: () => Promise<void>;
  fileTree: FSNode[];
  loadFileTree: () => Promise<void>;
  changes: DiffFile[];
  loadChanges: () => Promise<void>;
  preview: PreviewState;
  previewFile: (path: string, opts?: { startLine?: number | null; endLine?: number | null }) => Promise<void>;
  previewDiff: (file: DiffFile) => void;

  sessions: SessionItem[];
  currentSessionId: string;
  currentSessionTitle: string;
  sessionTabs: string[];
  loadSessions: () => Promise<string>;
  switchSession: (id: string) => Promise<void>;
  createSession: (title: string) => Promise<void>;
  renameSession: (id: string, title: string) => Promise<void>;
  archiveSession: (id: string, archived: boolean) => Promise<void>;
  deleteSession: (id: string) => Promise<void>;

  currentModel: string;
  models: string[];
  modelsData: ModelsResponse;
  loadModels: () => Promise<void>;
  switchModel: (m: string) => Promise<void>;
  permissionMode: PermissionMode;
  setPermissionModeState: React.Dispatch<React.SetStateAction<PermissionMode>>;
  fastL1Granted: boolean;
  setFastL1Granted: React.Dispatch<React.SetStateAction<boolean>>;
  riskyTools: string[];
  sessionAllowed: string[];
  setSessionAllowed: React.Dispatch<React.SetStateAction<string[]>>;
  setPermissionMode: (mode: PermissionMode) => Promise<void>;
  grantFastL1: () => Promise<void>;
  clearAllowlist: () => Promise<void>;

  tools: ToolDef[];
  metrics: MetricsData | null;
  setMetrics: React.Dispatch<React.SetStateAction<MetricsData | null>>;
  refreshMetrics: () => Promise<void>;
  contextTokens: number;
  setContextTokens: React.Dispatch<React.SetStateAction<number>>;
  maxContextTokens: number;
  setMaxContextTokens: React.Dispatch<React.SetStateAction<number>>;
  ragStatus: RAGStatus | null;
  refreshMeta: () => Promise<void>;

  registerChatBridge: (cb: ChatBridgeCallbacks) => void;
}

const WorkbenchContext = createContext<WorkbenchContextValue | null>(null);

export function WorkbenchProvider({ children }: { children: React.ReactNode }) {
  const { openWorkbenchTab, setLeftView, setWorkbenchTab, insertIntoComposer } = useUIStore();

  const [platformMode, setPlatformMode] = useState<PlatformMode>('web');
  const [hostAvailable, setHostAvailable] = useState(false);
  const [windowMaximized, setWindowMaximized] = useState(false);
  const [windowPinned, setWindowPinned] = useState(false);

  const [workdir, setWorkdir] = useState('');
  const [projects, setProjects] = useState<WorkspaceProject[]>([]);
  const [workspaceFiles, setWorkspaceFiles] = useState<string[]>([]);
  const [fileTree, setFileTree] = useState<FSNode[]>([]);
  const [changes, setChanges] = useState<DiffFile[]>([]);
  const [preview, setPreview] = useState<PreviewState>({ kind: 'empty', path: '', content: '' });

  const [sessions, setSessions] = useState<SessionItem[]>([]);
  const [currentSessionId, setCurrentSessionId] = useState('');
  const [sessionTabs, setSessionTabs] = useState<string[]>(() => readStoredJSON('flintway_tabs', []));

  const [currentModel, setCurrentModel] = useState('');
  const [models, setModels] = useState<string[]>([]);
  const [modelsData, setModelsData] = useState<ModelsResponse>({ current: '', models: [] });
  const [permissionMode, setPermissionModeState] = useState<PermissionMode>('ask');
  const [fastL1Granted, setFastL1Granted] = useState(false);
  const [riskyTools, setRiskyTools] = useState<string[]>([]);
  const [sessionAllowed, setSessionAllowed] = useState<string[]>([]);

  const [tools, setTools] = useState<ToolDef[]>([]);
  const [metrics, setMetrics] = useState<MetricsData | null>(null);
  const [contextTokens, setContextTokens] = useState(0);
  const [maxContextTokens, setMaxContextTokens] = useState(24000);
  const [ragStatus, setRagStatus] = useState<RAGStatus | null>(null);

  const hostAvailableRef = useRef(false);
  hostAvailableRef.current = hostAvailable;

  const chatBridgeRef = useRef<ChatBridgeCallbacks | null>(null);
  const registerChatBridge = useCallback((cb: ChatBridgeCallbacks) => {
    chatBridgeRef.current = cb;
  }, []);

  const caps = useMemo(() => computeCaps(platformMode, hostAvailable), [platformMode, hostAvailable]);

  const hasCap = useCallback(
    (name: string) => {
      const camel = name.replace(/-([a-z])/g, (_, c: string) => c.toUpperCase());
      return Boolean(
        (caps as unknown as Record<string, boolean>)[camel] ||
          (caps as unknown as Record<string, boolean>)[name]
      );
    },
    [caps]
  );

  const syncWindowState = useCallback(async () => {
    if (!hostAvailableRef.current) return;
    try {
      const res = await api.nativeCall('window.state');
      if (res && res.ok) setWindowMaximized(Boolean(res.maximized));
    } catch {
      // ignore
    }
  }, []);

  const callNative = useCallback(async (action: string, args?: Record<string, unknown>) => {
    if (!hostAvailableRef.current) {
      toast.info(`原生能力不可用（需桌面宿主）：${action}`);
      return null;
    }
    try {
      const res = await api.nativeCall(action, args);
      if (!res.ok && res.error) toast.error(`宿主调用失败：${res.error}`);
      return res;
    } catch (e) {
      toast.error(`宿主调用失败：${(e as Error).message}`);
      return null;
    }
  }, []);

  const refreshMeta = useCallback(async () => {
    try {
      const meta = await api.getMeta();
      const mode: PlatformMode = meta.mode === 'desktop' ? 'desktop' : 'web';
      setPlatformMode(mode);
      if (mode === 'web') {
        setLeftView('sessions');
        setWorkbenchTab((prev) => (prev === 'preview' ? 'artifact' : prev));
      }
      document.documentElement.dataset.platform = mode;
      setWorkdir(meta.workdir || '');
      setCurrentModel(meta.model || '');
      setModels(meta.models || []);
      setPermissionModeState(meta.permission_mode || 'ask');
      setFastL1Granted(Boolean(meta.fast_l1_granted));
      setRiskyTools(meta.risky_tools || []);
      setSessionAllowed(meta.session_allowed || []);
      if (meta.rag) setRagStatus(meta.rag);
      if (meta.metrics) setMetrics(meta.metrics);
      setContextTokens(meta.context_tokens || 0);
      setMaxContextTokens(meta.max_context_tokens || 24000);
    } catch {
      // ignore
    }
  }, [setLeftView, setWorkbenchTab]);

  const loadTools = useCallback(async () => {
    try {
      const res = await api.getTools();
      setTools(res.tools || []);
    } catch {
      // ignore
    }
  }, []);

  const refreshMetrics = useCallback(async () => {
    try {
      const m = await api.getMetrics();
      setMetrics(m);
    } catch {
      // ignore
    }
  }, []);

  const loadModels = useCallback(async () => {
    try {
      const d = await api.getModels();
      setModelsData(d);
      setCurrentModel(d.current || '');
      setModels(d.models || []);
    } catch (e) {
      toast.error('读取模型配置失败: ' + (e as Error).message);
    }
  }, []);

  const switchModel = useCallback(async (modelName: string) => {
    const m = modelName.trim();
    if (!m) return;
    try {
      const data = await api.setModel(m);
      setCurrentModel(data.current);
      setModels(data.models || []);
      setModelsData((prev) => ({ ...prev, current: data.current, models: data.models || prev.models }));
      toast.success(`已切换模型：${data.current}`);
    } catch (e) {
      toast.error('切换模型失败: ' + (e as Error).message);
    }
  }, []);

  const setPermissionMode = useCallback(async (mode: PermissionMode) => {
    try {
      const res = await api.setPermissions({ mode });
      setPermissionModeState(res.mode);
      if (typeof res.fast_l1_granted === 'boolean') setFastL1Granted(res.fast_l1_granted);
      if (res.session_allowed) setSessionAllowed(res.session_allowed);
      toast.success(`权限模式已切换为：${res.mode}`);
    } catch (e) {
      toast.error('切换权限失败: ' + (e as Error).message);
    }
  }, []);

  const grantFastL1 = useCallback(async () => {
    try {
      const res = await api.setPermissions({ grant_fast_l1: true });
      setFastL1Granted(Boolean(res.fast_l1_granted));
      toast.success('已放行本会话全部非高危操作');
    } catch (e) {
      toast.error('操作失败: ' + (e as Error).message);
    }
  }, []);

  const clearAllowlist = useCallback(async () => {
    try {
      const res = await api.setPermissions({ clear_session_allowed: true });
      setSessionAllowed(res.session_allowed || []);
      setFastL1Granted(Boolean(res.fast_l1_granted));
      toast.success('已清空本会话免审批白名单');
    } catch (e) {
      toast.error('重置失败: ' + (e as Error).message);
    }
  }, []);

  const loadFileTree = useCallback(async () => {
    try {
      const d = await api.getFSTree('.', 2);
      setFileTree(d.nodes || []);
    } catch {
      // ignore
    }
  }, []);

  const loadWorkspaceFiles = useCallback(async () => {
    try {
      const d = await api.getFSFiles();
      setWorkspaceFiles(d.files || []);
    } catch {
      // ignore
    }
  }, []);

  const loadChanges = useCallback(async () => {
    try {
      const d = await api.getFSDiff();
      setChanges(d.files || []);
    } catch {
      // ignore
    }
  }, []);

  const loadProjects = useCallback(async () => {
    try {
      const d = await api.getProjects();
      setProjects(d.projects || []);
      if (d.current) setWorkdir(d.current);
    } catch {
      // ignore
    }
  }, []);

  const previewFile = useCallback(
    async (relPath: string, opts?: { startLine?: number | null; endLine?: number | null }) => {
      try {
        const data = await api.readFSFile(relPath);
        setPreview({
          kind: 'file',
          path: data.path || relPath,
          content: data.content || '',
          startLine: opts?.startLine ?? null,
          endLine: opts?.endLine ?? null,
        });
        openWorkbenchTab('preview');
      } catch (e) {
        toast.error('读取文件失败: ' + (e as Error).message);
      }
    },
    [openWorkbenchTab]
  );

  const previewDiff = useCallback(
    (file: DiffFile) => {
      setPreview({
        kind: 'diff',
        path: file.path,
        content: file.diff || '(无文本差异)',
      });
      openWorkbenchTab('preview');
    },
    [openWorkbenchTab]
  );

  const loadSessions = useCallback(async () => {
    try {
      const data = await api.listSessions();
      const list = data.sessions || [];
      setSessions(list);
      const cur = data.current || (list[0]?.id ?? '');
      setCurrentSessionId(cur);
      if (cur) {
        setSessionTabs((prev) => {
          const next = [cur, ...prev.filter((x) => x !== cur)].slice(0, 5);
          localStorage.setItem('flintway_tabs', JSON.stringify(next));
          return next;
        });
      }
      return cur;
    } catch {
      return '';
    }
  }, []);

  const switchSession = useCallback(async (id: string) => {
    if (!id || chatBridgeRef.current?.isBusy()) return;
    try {
      await api.switchSession(id);
      setCurrentSessionId(id);
      setSessionTabs((prev) => {
        const next = [id, ...prev.filter((x) => x !== id)].slice(0, 5);
        localStorage.setItem('flintway_tabs', JSON.stringify(next));
        return next;
      });
      chatBridgeRef.current?.clearLiveSteps();
      await chatBridgeRef.current?.loadMessages(id);
    } catch (e) {
      toast.error('切换会话失败: ' + (e as Error).message);
    }
  }, []);

  const createSession = useCallback(
    async (title: string) => {
      try {
        const res = await api.createSession(title || '新会话');
        await loadSessions();
        setCurrentSessionId(res.id);
        chatBridgeRef.current?.setEntries([]);
        chatBridgeRef.current?.clearLiveSteps();
        toast.success('已创建新会话');
      } catch (e) {
        toast.error('创建会话失败: ' + (e as Error).message);
      }
    },
    [loadSessions]
  );

  const renameSession = useCallback(
    async (id: string, title: string) => {
      try {
        await api.renameSession(id, title);
        await loadSessions();
        toast.success('已重命名会话');
      } catch (e) {
        toast.error('重命名失败: ' + (e as Error).message);
      }
    },
    [loadSessions]
  );

  const archiveSession = useCallback(
    async (id: string, archived: boolean) => {
      try {
        await api.archiveSession(id, archived);
        await loadSessions();
        toast.success(archived ? '已归档会话' : '已取消归档');
      } catch (e) {
        toast.error('操作失败: ' + (e as Error).message);
      }
    },
    [loadSessions]
  );

  const deleteSession = useCallback(
    async (id: string) => {
      try {
        await api.deleteSession(id);
        const remaining = sessions.filter((s) => s.id !== id);
        if (id === currentSessionId) {
          const next = remaining.find((s) => !s.archived) || remaining[0];
          if (next) {
            await api.switchSession(next.id);
            await chatBridgeRef.current?.loadMessages(next.id);
          } else {
            await api.createSession('新会话');
            chatBridgeRef.current?.setEntries([]);
          }
        }
        await loadSessions();
        toast.success('已删除会话');
      } catch (e) {
        toast.error('删除失败: ' + (e as Error).message);
      }
    },
    [sessions, currentSessionId, loadSessions]
  );

  const changeWorkspace = useCallback(
    async (path: string) => {
      if (!path) return false;
      try {
        const res = await api.changeWorkspace(path);
        if (!res.ok) {
          toast.error('切换工作区失败：' + (res.error || '未知错误'));
          return false;
        }
        await refreshMeta();
        await Promise.all([loadFileTree(), loadChanges(), loadWorkspaceFiles(), loadProjects()]);
        toast.success('工作区已切换：' + (res.path || path));
        return true;
      } catch (e) {
        toast.error('切换工作区失败：' + (e as Error).message);
        return false;
      }
    },
    [refreshMeta, loadFileTree, loadChanges, loadWorkspaceFiles, loadProjects]
  );

  const removeProject = useCallback(async (path: string) => {
    try {
      const res = await api.removeWorkspace(path);
      if (!res.ok) {
        toast.error(res.error || '移除失败');
        return;
      }
      setProjects(res.projects || []);
      toast.success('已从项目列表移除');
    } catch (e) {
      toast.error('移除失败: ' + (e as Error).message);
    }
  }, []);

  const toggleWindowPin = useCallback(async () => {
    const res = await callNative('window.pin');
    if (res?.ok) {
      const pinned = Boolean(res.pinned);
      setWindowPinned(pinned);
      toast.success(pinned ? '窗口已置顶' : '已取消窗口置顶');
    }
  }, [callNative]);

  const openNewWindow = useCallback(async () => {
    await callNative('window.new');
  }, [callNative]);

  const readClipboardToComposer = useCallback(async () => {
    const res = await callNative('clipboard.read');
    const txt = typeof res?.text === 'string' ? res.text.trim() : '';
    if (!txt) {
      toast.info('剪贴板为空');
      return;
    }
    insertIntoComposer(`请分析以下剪贴板内容：\n\`\`\`\n${txt}\n\`\`\`\n`);
    toast.success('已从剪贴板导入内容');
  }, [callNative, insertIntoComposer]);

  const openInEditor = useCallback(
    async (path: string, line?: number | null) => {
      if (!path) return;
      const abs =
        workdir && !/^[a-zA-Z]:[\\/]/.test(path) && !path.startsWith('/')
          ? `${workdir.replace(/[\\/]+$/, '')}/${path.replace(/^[\\/]+/, '')}`
          : path;
      const res = await callNative('editor.open', { path: abs, line: line || 0 });
      if (res?.ok) toast.success('已在外部编辑器打开');
    },
    [callNative, workdir]
  );

  const notifyDesktop = useCallback((title: string, body: string) => {
    if (!hostAvailableRef.current) return;
    void api.nativeCall('notify.send', { title, body });
  }, []);

  useEffect(() => {
    let alive = true;
    (async () => {
      const [, , curSid] = await Promise.all([
        refreshMeta(),
        loadTools(),
        loadSessions(),
        loadModels(),
        loadProjects(),
        loadWorkspaceFiles(),
        loadChanges(),
        loadFileTree(),
      ]);
      if (!alive) return;
      let ok = await api.nativePing();
      if (!ok) {
        await new Promise((r) => setTimeout(r, 250));
        ok = await api.nativePing();
      }
      if (!alive) return;
      setHostAvailable(ok);
      if (ok) {
        try {
          const st = await api.nativeCall('window.state');
          if (st?.ok) {
            setWindowMaximized(Boolean(st.maximized));
            setWindowPinned(Boolean(st.pinned));
          }
        } catch {
          // ignore
        }
      }
      if (curSid) {
        await chatBridgeRef.current?.loadMessages(curSid);
      }
    })();
    return () => {
      alive = false;
    };
  }, [
    refreshMeta,
    loadTools,
    loadSessions,
    loadModels,
    loadProjects,
    loadWorkspaceFiles,
    loadChanges,
    loadFileTree,
  ]);

  const currentSessionTitle = useMemo(() => {
    const found = sessions.find((s) => s.id === currentSessionId);
    return found?.title || '默认会话';
  }, [sessions, currentSessionId]);

  const value = useMemo<WorkbenchContextValue>(
    () => ({
      platformMode,
      hostAvailable,
      hostAvailableRef,
      caps,
      hasCap,
      callNative,
      windowMaximized,
      windowPinned,
      syncWindowState,
      toggleWindowPin,
      openNewWindow,
      readClipboardToComposer,
      openInEditor,
      notifyDesktop,
      workdir,
      projects,
      loadProjects,
      changeWorkspace,
      removeProject,
      workspaceFiles,
      loadWorkspaceFiles,
      fileTree,
      loadFileTree,
      changes,
      loadChanges,
      preview,
      previewFile,
      previewDiff,
      sessions,
      currentSessionId,
      currentSessionTitle,
      sessionTabs,
      loadSessions,
      switchSession,
      createSession,
      renameSession,
      archiveSession,
      deleteSession,
      currentModel,
      models,
      modelsData,
      loadModels,
      switchModel,
      permissionMode,
      setPermissionModeState,
      fastL1Granted,
      setFastL1Granted,
      riskyTools,
      sessionAllowed,
      setSessionAllowed,
      setPermissionMode,
      grantFastL1,
      clearAllowlist,
      tools,
      metrics,
      setMetrics,
      refreshMetrics,
      contextTokens,
      setContextTokens,
      maxContextTokens,
      setMaxContextTokens,
      ragStatus,
      refreshMeta,
      registerChatBridge,
    }),
    [
      platformMode,
      hostAvailable,
      caps,
      hasCap,
      callNative,
      windowMaximized,
      windowPinned,
      syncWindowState,
      toggleWindowPin,
      openNewWindow,
      readClipboardToComposer,
      openInEditor,
      notifyDesktop,
      workdir,
      projects,
      loadProjects,
      changeWorkspace,
      removeProject,
      workspaceFiles,
      loadWorkspaceFiles,
      fileTree,
      loadFileTree,
      changes,
      loadChanges,
      preview,
      previewFile,
      previewDiff,
      sessions,
      currentSessionId,
      currentSessionTitle,
      sessionTabs,
      loadSessions,
      switchSession,
      createSession,
      renameSession,
      archiveSession,
      deleteSession,
      currentModel,
      models,
      modelsData,
      loadModels,
      switchModel,
      permissionMode,
      fastL1Granted,
      riskyTools,
      sessionAllowed,
      setPermissionMode,
      grantFastL1,
      clearAllowlist,
      tools,
      metrics,
      refreshMetrics,
      contextTokens,
      maxContextTokens,
      ragStatus,
      refreshMeta,
      registerChatBridge,
    ]
  );

  return <WorkbenchContext.Provider value={value}>{children}</WorkbenchContext.Provider>;
}

export function useWorkbenchStore(): WorkbenchContextValue {
  const ctx = useContext(WorkbenchContext);
  if (!ctx) throw new Error('useWorkbenchStore must be used within WorkbenchProvider');
  return ctx;
}
