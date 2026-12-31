import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { computeCaps } from './helpers';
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
  ProjectItem,
  RAGStatus,
  SessionItem,
  ToolDef,
  WorkspaceProject,
} from '@/lib/types';

export interface ChatBridgeCallbacks {
  setEntries: React.Dispatch<React.SetStateAction<ChatEntry[]>>;
  clearLiveSteps: () => void;
  isBusy: () => boolean;
  /** 本地停生成：清 busy + 标记 aborted（chatStore.stopStreaming）。 */
  stopStreaming?: () => void;
  loadMessages: (id: string) => Promise<void>;
}

/** 切换对话前处理 busy 的结果：idle=本来没在生成；stopped=停生成后 busy 已清；
 * forced=busy 卡死（后端已无 chat 运行或等超时）仍放行切换，自愈不拦截点击。 */
export type BusySwitchOutcome = 'idle' | 'stopped' | 'forced';

export interface StopBeforeSwitchDeps {
  isBusy: () => boolean;
  stopStream: () => Promise<unknown>;
  /** 后端是否还有 chat 运行（铃铛 running 里 kind=chat）；null=查不到，不作判定。 */
  hasBackendChatRun?: () => Promise<boolean | null>;
  timeoutMs?: number;
  pollMs?: number;
  sleep?: (ms: number) => Promise<void>;
}

/**
 * 切换对话前先停掉当前生成，绝不因 busy 静默吞掉点击。
 * busy 只靠 chat:done 清除（chatStore.finishStream），事件丢失或
 * chat:error 后无 done 时 busy 会卡死——此时后端铃铛里已无 chat
 * 运行，据此判定卡死并立即放行；查不到后端状态则等 busy 清除，
 * 超时同样放行（loadMessages 会覆盖条目，迟到 chunk 按 turnId
 * 匹配不到新条目、无副作用）。
 */
export async function stopGenerationBeforeSwitch(
  deps: StopBeforeSwitchDeps
): Promise<BusySwitchOutcome> {
  if (!deps.isBusy()) return 'idle';
  const sleep = deps.sleep ?? ((ms: number) => new Promise<void>((r) => setTimeout(r, ms)));
  const timeoutMs = deps.timeoutMs ?? 1500;
  const pollMs = deps.pollMs ?? 50;
  try {
    await deps.stopStream();
  } catch {
    // 停生成失败也继续走自愈判定，不能把点击吞掉。
  }
  if (!deps.isBusy()) return 'stopped';
  if (deps.hasBackendChatRun) {
    try {
      const running = await deps.hasBackendChatRun();
      if (!deps.isBusy()) return 'stopped';
      if (running === false) return 'forced';
    } catch {
      // 查不到就落到超时等待。
    }
  }
  const deadline = Date.now() + timeoutMs;
  while (deps.isBusy() && Date.now() < deadline) {
    await sleep(pollMs);
  }
  return deps.isBusy() ? 'forced' : 'stopped';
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
  workspaceScope: 'default' | 'folder' | 'home' | '';
  projects: WorkspaceProject[];
  projectItems: ProjectItem[];
  activeProjectId: string;
  loadProjects: () => Promise<void>;
  importProject: (payload: { path?: string; name?: string; icon?: string; instructions?: string }) => Promise<ProjectItem | null>;
  updateProject: (payload: { id: string; name?: string; icon?: string; instructions?: string; path?: string }) => Promise<boolean>;
  deleteProject: (id: string) => Promise<void>;
  cleanupAutoProjects: (action: 'delete' | 'keep') => Promise<void>;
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
  switchSession: (id: string, opts?: { quietError?: boolean }) => Promise<boolean>;
  createSession: (
    title: string,
    projectId?: string,
    dedupKey?: string
  ) => Promise<{ id: string; existing: boolean } | null>;
  renameSession: (id: string, title: string) => Promise<void>;
  archiveSession: (id: string, archived: boolean) => Promise<void>;
  moveSession: (sessionId: string, projectId: string) => Promise<void>;
  pinSession: (sessionId: string, pinned: boolean) => Promise<void>;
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
  loadTools: () => Promise<void>;
  /** 各面板加载失败原因（key: meta/tools/metrics/files/changes/projects/models），
   * 面板据此显示显式错误态+重试，不把失败伪装成空数据。 */
  panelErrors: Record<string, unknown>;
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
  const [workspaceScope, setWorkspaceScope] = useState<'default' | 'folder' | 'home' | ''>('');
  const [projects, setProjects] = useState<WorkspaceProject[]>([]);
  const [projectItems, setProjectItems] = useState<ProjectItem[]>([]);
  const [activeProjectId, setActiveProjectId] = useState('');
  const [workspaceFiles, setWorkspaceFiles] = useState<string[]>([]);
  const [fileTree, setFileTree] = useState<FSNode[]>([]);
  const [changes, setChanges] = useState<DiffFile[]>([]);
  const [preview, setPreview] = useState<PreviewState>({ kind: 'empty', path: '', content: '' });

  const [sessions, setSessions] = useState<SessionItem[]>([]);
  const [currentSessionId, setCurrentSessionId] = useState('');
  const [sessionTabs, setSessionTabs] = useState<string[]>([]);

  const [currentModel, setCurrentModel] = useState('');
  const [models, setModels] = useState<string[]>([]);
  const [modelsData, setModelsData] = useState<ModelsResponse>({ current: '', models: [] });
  const [permissionMode, setPermissionModeState] = useState<PermissionMode>('ask');
  const [fastL1Granted, setFastL1Granted] = useState(false);
  const [riskyTools, setRiskyTools] = useState<string[]>([]);
  const [sessionAllowed, setSessionAllowed] = useState<string[]>([]);

  const [tools, setTools] = useState<ToolDef[]>([]);
  const [panelErrors, setPanelErrors] = useState<Record<string, unknown>>({});
  const setPanelError = useCallback((key: string, err: unknown) => {
    setPanelErrors((prev) => {
      if (!err && !(key in prev)) return prev;
      const next = { ...prev };
      if (err) next[key] = err;
      else delete next[key];
      return next;
    });
  }, []);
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
  const currentSessionIdRef = useRef('');
  currentSessionIdRef.current = currentSessionId;
  // 切换序号：连点多个对话时只让最后一次生效，避免停生成等待期间旧切换后到覆盖。
  const switchSeqRef = useRef(0);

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
      setWorkspaceScope(meta.workspace_scope || '');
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
      setPanelError('meta', null);
    } catch (e) {
      setPanelError('meta', e);
    }
  }, [setLeftView, setWorkbenchTab, setPanelError]);

  const loadTools = useCallback(async () => {
    try {
      const res = await api.getTools();
      setTools(res.tools || []);
      setPanelError('tools', null);
    } catch (e) {
      setPanelError('tools', e);
    }
  }, [setPanelError]);

  const refreshMetrics = useCallback(async () => {
    try {
      const m = await api.getMetrics();
      setMetrics(m);
      setPanelError('metrics', null);
    } catch (e) {
      setPanelError('metrics', e);
    }
  }, [setPanelError]);

  const loadModels = useCallback(async () => {
    try {
      const d = await api.getModels();
      setModelsData(d);
      setCurrentModel(d.current || '');
      setModels(d.models || []);
      setPanelError('models', null);
    } catch (e) {
      setPanelError('models', e);
      toast.error('读取模型配置失败: ' + (e as Error).message);
    }
  }, [setPanelError]);

  const switchModel = useCallback(async (modelName: string) => {
    const m = modelName.trim();
    if (!m) return;
    try {
      const data = await api.setModel(m);
      setCurrentModel(data.current);
      setModels(data.models || []);
      setModelsData((prev) => ({
        ...prev,
        current: data.current,
        models: data.models || prev.models,
        pending: data.pending,
        pending_model: data.pending_model,
      }));
      if (data.pending) {
        // 长 run 进行中：后端已排队，任务结束后自动切换，点击不阻塞。
        toast.info(`当前任务正在执行，模型已排队：任务结束后切换到 ${data.pending_model || m}`);
      } else {
        toast.success(`已切换模型：${data.current}`);
      }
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
      setPanelError('files', null);
    } catch (e) {
      setPanelError('files', e);
    }
  }, [setPanelError]);

  const loadWorkspaceFiles = useCallback(async () => {
    try {
      const d = await api.getFSFiles();
      setWorkspaceFiles(d.files || []);
      setPanelError('files', null);
    } catch (e) {
      setPanelError('files', e);
    }
  }, [setPanelError]);

  const loadChanges = useCallback(async () => {
    try {
      const d = await api.getFSDiff();
      setChanges(d.files || []);
      setPanelError('changes', null);
    } catch (e) {
      setPanelError('changes', e);
    }
  }, [setPanelError]);

  const loadProjects = useCallback(async () => {
    try {
      const d = await api.listProjects();
      const items = d.projects || [];
      setProjectItems(items);
      setProjects(items.filter((p) => p.path).map((p) => ({ name: p.name, path: p.path as string })));
      setActiveProjectId(d.active_project_id || '');
      if (d.workdir) setWorkdir(d.workdir);
      setPanelError('projects', null);
    } catch {
      try {
        const d = await api.getProjects();
        setProjects(d.projects || []);
        if (d.current) setWorkdir(d.current);
        setPanelError('projects', null);
      } catch (e) {
        setPanelError('projects', e);
      }
    }
  }, [setPanelError]);

  const importProject = useCallback(
    async (payload: { path?: string; name?: string; icon?: string; instructions?: string }) => {
      try {
        const res = await api.importProject(payload);
        if (res.error) throw new Error(res.error);
        await loadProjects();
        toast.success('已建好项目：' + res.project.name);
        return res.project;
      } catch (e) {
        toast.error('建项目失败: ' + (e as Error).message);
        return null;
      }
    },
    [loadProjects]
  );

  const updateProject = useCallback(
    async (payload: { id: string; name?: string; icon?: string; instructions?: string; path?: string }) => {
      try {
        const res = await api.updateProject(payload);
        if (res.error) throw new Error(res.error);
        await loadProjects();
        toast.success('项目设置已更新');
        return true;
      } catch (e) {
        toast.error('更新项目失败: ' + (e as Error).message);
        return false;
      }
    },
    [loadProjects]
  );

  const deleteProject = useCallback(
    async (id: string) => {
      try {
        const res = await api.deleteProject(id);
        if (res.error) throw new Error(res.error);
        await Promise.all([loadProjects(), loadSessions()]);
        if (activeProjectId === id) {
          setActiveProjectId('');
          setLeftView('sessions');
        }
        toast.success('已删除项目（里面的对话已保留，回到对话区）');
      } catch (e) {
        toast.error('移除项目失败: ' + (e as Error).message);
      }
    },
    [activeProjectId, loadProjects, setLeftView]
  );

  const cleanupAutoProjects = useCallback(
    async (action: 'delete' | 'keep') => {
      try {
        const res = await api.cleanupProjects(action);
        if (res.error) throw new Error(res.error);
        await Promise.all([loadProjects(), loadSessions()]);
        toast.success(
          action === 'delete'
            ? `已清理 ${res.deleted} 个自动项目，里面的对话已回到对话区`
            : '已保留这些项目，以后不再提示'
        );
      } catch (e) {
        toast.error('处理失败: ' + (e as Error).message);
      }
    },
    [loadProjects]
  );

  const previewFile = useCallback(
    async (relPath: string, opts?: { startLine?: number | null; endLine?: number | null }) => {
      try {
        // 图片走图片预览通道（data_url），不按文本读（会乱码/超限）。
        if (/\.(png|jpe?g|webp|gif|bmp)$/i.test(relPath)) {
          const img = await api.readFSImage(relPath);
          setPreview({ kind: 'image', path: img.path || relPath, content: img.data_url });
          openWorkbenchTab('preview');
          return;
        }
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
      if (typeof data.active_project_id === 'string') {
        setActiveProjectId(data.active_project_id);
      }
      const cur = data.current || (list[0]?.id ?? '');
      setCurrentSessionId(cur);
      if (cur) {
        setSessionTabs((prev) => [cur, ...prev.filter((x) => x !== cur)].slice(0, 5));
      }
      return cur;
    } catch {
      return '';
    }
  }, []);

  const switchSession = useCallback(
    async (id: string, opts?: { quietError?: boolean }): Promise<boolean> => {
      if (!id) {
        if (!opts?.quietError) toast.error('无法切换：这个对话不存在或已失效');
        return false;
      }
      const seq = ++switchSeqRef.current;
      // 生成中点别的对话（左侧列表 / 铃铛跳转 / 标签页都走这里）：
      // 先停当前生成再切换并明确提示，绝不静默无反应。busy 卡死
      // （chat:done 丢失）时 stopGenerationBeforeSwitch 会自愈放行。
      if (chatBridgeRef.current?.isBusy()) {
        if (id === currentSessionIdRef.current) {
          toast.info('当前对话正在生成中');
          return true;
        }
        toast.info('已停止当前生成，正在切换对话');
        const outcome = await stopGenerationBeforeSwitch({
          isBusy: () => Boolean(chatBridgeRef.current?.isBusy()),
          stopStream: async () => {
            // 本地先清 busy（防 chat:done 丢失卡死），再停后端流。
            chatBridgeRef.current?.stopStreaming?.();
            await api.stopChatStream();
          },
          hasBackendChatRun: async () => {
            const bell = await api.getBell();
            return (bell.running || []).some((t) => t.kind === 'chat');
          },
        });
        if (seq !== switchSeqRef.current) return false; // 已被更新的点击取代
        if (outcome === 'forced') {
          toast.info('生成状态已重置，已为你切换对话');
        }
      }
      try {
        const res = await api.switchSession(id);
        if (seq !== switchSeqRef.current) return false;
        const nextPid = res.project_id || '';
        setCurrentSessionId(id);
        setActiveProjectId(nextPid);
        if (!nextPid) {
          setLeftView('sessions');
        }
        setSessionTabs((prev) => {
          const next = [id, ...prev.filter((x) => x !== id)].slice(0, 5);
          void api.patchAppState({ session_tabs: next }).catch(() => {});
          return next;
        });
        chatBridgeRef.current?.clearLiveSteps();
        await chatBridgeRef.current?.loadMessages(id);
        await loadProjects();
        if (nextPid) {
          void Promise.all([loadFileTree(), loadChanges(), loadWorkspaceFiles()]);
        }
        return true;
      } catch (e) {
        // 后端长 run 占锁时 409 明确反馈（自动化/定时运行中切换），
        // 源对话已删除时 404，调用方可据返回值降级新建。
        if (!opts?.quietError) toast.error('切换会话失败: ' + (e as Error).message);
        return false;
      }
    },
    [loadProjects, setLeftView]
  );

  const createSession = useCallback(
    async (
      title: string,
      projectId?: string,
      dedupKey?: string
    ): Promise<{ id: string; existing: boolean } | null> => {
      // 生成中点新建：与切换一致先停当前生成并明确提示，不被后端
      // runMu 无限阻塞（旧实现点击几分钟无反应）。自动化/定时长
      // run 占锁时后端 409，toast 明确说明。
      if (chatBridgeRef.current?.isBusy()) {
        toast.info('已停止当前生成，正在新建对话');
        await stopGenerationBeforeSwitch({
          isBusy: () => Boolean(chatBridgeRef.current?.isBusy()),
          stopStream: async () => {
            chatBridgeRef.current?.stopStreaming?.();
            await api.stopChatStream();
          },
          hasBackendChatRun: async () => {
            const bell = await api.getBell();
            return (bell.running || []).some((t) => t.kind === 'chat');
          },
        });
      }
      try {
        const res = await api.createSession(title || '新会话', projectId, dedupKey);
        const existing = Boolean(res.existing);
        const nextPid = res.project_id || projectId || '';
        setActiveProjectId(nextPid);
        if (!nextPid) {
          setLeftView('sessions');
        }
        await Promise.all([loadSessions(), loadProjects()]);
        setCurrentSessionId(res.id);
        if (existing) {
          // 提醒重复点击复用已建分析对话：加载已有消息跳转，
          // 不清屏、不重复发送分析指令。
          await chatBridgeRef.current?.loadMessages(res.id);
          toast.info('已打开这条提醒之前的分析对话');
        } else {
          chatBridgeRef.current?.setEntries([]);
          toast.success(nextPid ? '已在项目里新建对话' : '已新建对话');
        }
        chatBridgeRef.current?.clearLiveSteps();
        if (nextPid) {
          void Promise.all([loadFileTree(), loadChanges(), loadWorkspaceFiles()]);
        }
        return { id: res.id, existing };
      } catch (e) {
        toast.error('创建会话失败: ' + (e as Error).message);
        return null;
      }
    },
    [loadSessions, loadProjects, setLeftView]
  );

  const moveSession = useCallback(
    async (sessionId: string, projectId: string) => {
      try {
        await api.moveSession(sessionId, projectId);
        await Promise.all([loadSessions(), loadProjects()]);
        if (sessionId === currentSessionId) {
          setActiveProjectId(projectId);
          if (!projectId) {
            setLeftView('sessions');
          } else {
            void Promise.all([loadFileTree(), loadChanges(), loadWorkspaceFiles()]);
          }
        }
        toast.success(projectId ? '已移入项目' : '已移出项目');
      } catch (e) {
        toast.error('移动会话失败: ' + (e as Error).message);
      }
    },
    [currentSessionId, loadSessions, loadProjects, setLeftView]
  );

  const pinSession = useCallback(
    async (sessionId: string, pinned: boolean) => {
      try {
        await api.pinSession(sessionId, pinned);
        await loadSessions();
      } catch (e) {
        toast.error('置顶操作失败: ' + (e as Error).message);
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
      // 删除当前对话且生成中：先停生成再删；删除其它对话时若有
      // 长 run 占锁，后端 409 明确反馈，不无限阻塞无反应。
      if (id === currentSessionId && chatBridgeRef.current?.isBusy()) {
        toast.info('已停止当前生成，正在删除对话');
        await stopGenerationBeforeSwitch({
          isBusy: () => Boolean(chatBridgeRef.current?.isBusy()),
          stopStream: async () => {
            chatBridgeRef.current?.stopStreaming?.();
            await api.stopChatStream();
          },
          hasBackendChatRun: async () => {
            const bell = await api.getBell();
            return (bell.running || []).some((t) => t.kind === 'chat');
          },
        });
      }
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
      const [appState, , , curSid] = await Promise.all([
        api.getAppState().catch(() => null),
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
      if (appState?.session_tabs?.length) {
        setSessionTabs(appState.session_tabs);
      }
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

  // 跨窗口状态同步：其它窗口新建/删除/切换会话、切换模型（含排队
  // 模型生效）后广播，本窗口刷新列表/模型显示。会话只刷新列表不
  // 抢当前视图；本窗口当前对话被其它窗口删除时才跟随后端当前。
  // 例外：agent 经 app_control 新建/切换对话时带 follow=true，
  // 本窗口跟随切到新对话（用户刚在对话里让它这么做）。
  // projects:update：agent 新建/切换项目后刷新左栏项目列表。
  useEffect(() => {
    const offSessions = onWailsEvent<{ current?: string; follow?: boolean }>('sessions:update', (payload) => {
      void (async () => {
        try {
          const data = await api.listSessions();
          const list = data.sessions || [];
          setSessions(list);
          const localCurrent = currentSessionIdRef.current;
          const followTarget = payload.follow ? payload.current || data.current : '';
          if (followTarget && followTarget !== localCurrent && list.some((s) => s.id === followTarget)) {
            setCurrentSessionId(followTarget);
            await chatBridgeRef.current?.loadMessages(followTarget);
            void loadProjects();
          } else if (localCurrent && !list.some((s) => s.id === localCurrent)) {
            const next = payload.current || data.current || list[0]?.id || '';
            if (next && next !== localCurrent) {
              toast.info('当前对话已在另一个窗口删除，已为你切换');
              setCurrentSessionId(next);
              await chatBridgeRef.current?.loadMessages(next);
            }
          }
        } catch {
          // 刷新失败保持现状，下次事件/手动操作再同步。
        }
      })();
    });
    const offProjects = onWailsEvent('projects:update', () => {
      void loadProjects();
      void loadSessions();
    });
    const offModels = onWailsEvent('models:update', () => {
      void loadModels();
    });
    return () => {
      offSessions();
      offProjects();
      offModels();
    };
  }, [loadModels, loadProjects, loadSessions]);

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
      workspaceScope,
      projects,
      projectItems,
      activeProjectId,
      loadProjects,
      importProject,
      updateProject,
      deleteProject,
      cleanupAutoProjects,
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
      moveSession,
      pinSession,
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
      loadTools,
      panelErrors,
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
      workspaceScope,
      projects,
      projectItems,
      activeProjectId,
      loadProjects,
      importProject,
      updateProject,
      deleteProject,
      cleanupAutoProjects,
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
      moveSession,
      pinSession,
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
      loadTools,
      panelErrors,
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
