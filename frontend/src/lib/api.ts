import type {
  Attachment,
  BackgroundTask,
  CacheStats,
  CheckpointItem,
  DiffFile,
  DryRunState,
  CommitOutcome,
  VerifyState,
  ExperienceItem,
  FSNode,
  MetaResponse,
  MetricsData,
  ModelHealthItem,
  ModelsResponse,
  PermissionMode,
  ReplayDiff,
  ReplayOptions,
  ReplayResult,
  ReplaySummary,
  RAGStatus,
  ScheduleJob,
  SessionItem,
  ToolDef,
  ViewMessage,
  WorkspaceBrowseData,
  WorkspaceProject,
} from './types';

export async function apiJSON<T = Record<string, unknown>>(
  url: string,
  opts: RequestInit = {}
): Promise<T> {
  const res = await fetch(url, opts);
  const text = await res.text();
  let data: unknown = null;
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { raw: text };
  }
  if (!res.ok) {
    const obj = data as Record<string, unknown> | null;
    const msg =
      (obj && (typeof obj.error === 'string' ? obj.error : typeof obj.message === 'string' ? obj.message : '')) ||
      text ||
      `HTTP ${res.status}`;
    throw new Error(msg);
  }
  return data as T;
}

export const api = {
  getMeta: () => apiJSON<MetaResponse>('/api/meta'),
  getTools: () => apiJSON<{ tools: ToolDef[] }>('/api/tools'),
  getMetrics: () => apiJSON<MetricsData>('/api/metrics'),
  getRagStatus: () => apiJSON<RAGStatus>('/api/rag/status'),
  setRagDir: (dir: string) =>
    apiJSON<RAGStatus>('/api/rag/dir', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ dir }),
    }),
  getPrompt: () => apiJSON<{ prompt: string }>('/api/prompt'),
  setPrompt: (prompt: string) =>
    apiJSON<{ ok: boolean }>('/api/prompt', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ prompt }),
    }),

  // Models
  getModels: () => apiJSON<ModelsResponse>('/api/models'),
  setModel: (model: string) =>
    apiJSON<ModelsResponse>('/api/models', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model }),
    }),
  addModel: (model: string, base_url?: string, api_key?: string) =>
    apiJSON<ModelsResponse>('/api/models/add', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model, base_url, api_key }),
    }),
  removeModel: (model: string) =>
    apiJSON<ModelsResponse>('/api/models/remove', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model }),
    }),
  getRemoteModels: () =>
    apiJSON<{ models: Array<string | { id: string; name?: string; owned_by?: string }>; persistent?: boolean }>(
      '/api/models/remote'
    ),
  syncModels: () => apiJSON<ModelsResponse>('/api/models/sync', { method: 'POST' }),
  enableModelStore: () => apiJSON<ModelsResponse>('/api/models/store', { method: 'POST' }),
  fetchModelsFrom: (base_url: string, api_key: string) =>
    apiJSON<{ models: Array<string | { id: string; name?: string; owned_by?: string }> }>('/api/models/fetch', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ base_url, api_key }),
    }),
  upsertModelGroup: (group: {
    id?: string;
    name: string;
    base_url: string;
    api_key?: string;
    models: string[];
  }) =>
    apiJSON<ModelsResponse & { ok: boolean; group: import('./types').ModelGroup }>('/api/models/groups', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(group),
    }),
  deleteModelGroup: (id: string) =>
    apiJSON<ModelsResponse & { ok: boolean }>(`/api/models/groups/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  fetchModelGroup: (id: string) =>
    apiJSON<{ ok: boolean; models: string[]; count: number }>(
      `/api/models/groups/${encodeURIComponent(id)}/fetch`,
      { method: 'POST' }
    ),
  desktopExec: (command: string) =>
    apiJSON<{ ok: boolean; stdout: string; stderr: string; exit_code: number; duration_ms: number }>(
      '/api/desktop/exec',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ command }),
      }
    ),

  // Permissions
  setPermissions: (body: {
    mode?: PermissionMode;
    clear_session_allowed?: boolean;
    grant_fast_l1?: boolean;
  }) =>
    apiJSON<{
      mode: PermissionMode;
      fast_l1_granted?: boolean;
      session_allowed?: string[];
    }>('/api/permissions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),

  // Sessions
  listSessions: () => apiJSON<{ sessions: SessionItem[]; current: string }>('/api/sessions'),
  getSessionMessages: (id: string) =>
    apiJSON<{ messages: ViewMessage[] }>(`/api/sessions/${encodeURIComponent(id)}/messages`),
  createSession: (title: string) =>
    apiJSON<{ id: string; title: string }>('/api/sessions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title }),
    }),
  switchSession: (id: string) =>
    apiJSON<{ ok: boolean }>('/api/sessions/switch', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  renameSession: (id: string, title: string) =>
    apiJSON<{ ok: boolean }>('/api/sessions/rename', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, title }),
    }),
  archiveSession: (id: string, archived: boolean) =>
    apiJSON<{ ok: boolean }>('/api/sessions/archive', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, archived }),
    }),
  deleteSession: (id: string) =>
    apiJSON<{ ok: boolean }>('/api/sessions', {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  rollbackSession: (turnIndex: number) =>
    apiJSON<{ ok: boolean; messages?: ViewMessage[] }>('/api/sessions/rollback', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ turn_index: turnIndex }),
    }),

  // Chat & HITL
  queueSteer: (message: string, attachments: Attachment[]) =>
    apiJSON<{ queued: number; steered?: boolean }>('/api/chat/queue', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ message, attachments, mode: 'steer' }),
    }),
  clearQueue: () => apiJSON('/api/chat/queue', { method: 'DELETE' }),
  submitConfirm: (payload: {
    confirm_id: string;
    approved: boolean;
    reason?: string;
    always_allow?: boolean;
    fast_allow?: boolean;
  }) =>
    apiJSON<{ session_allowed?: string[]; fast_l1_granted?: boolean; fast_l1_applied?: boolean }>(
      '/api/confirm',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  submitAskUser: (ask_id: string, answers: Record<string, string>) =>
    apiJSON('/api/ask_user', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ask_id, answers }),
    }),
  submitPlanApproval: (plan_id: string, approved: boolean, feedback: string) =>
    apiJSON('/api/plan/approve', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan_id, approved, feedback }),
    }),
  uploadFiles: async (files: File[]): Promise<{ files: Attachment[] }> => {
    const form = new FormData();
    files.forEach((f) => form.append('files', f));
    return apiJSON<{ files: Attachment[] }>('/api/upload', { method: 'POST', body: form });
  },

  // FS & Workspace
  getFSTree: (path = '.', depth = 2) =>
    apiJSON<{ nodes: FSNode[] }>(`/api/fs/tree?path=${encodeURIComponent(path)}&depth=${depth}`),
  getFSFiles: () => apiJSON<{ files: string[] }>('/api/fs/files'),
  readFSFile: (path: string) =>
    apiJSON<{ path: string; content: string }>(`/api/fs/read?path=${encodeURIComponent(path)}`),
  getFSDiff: () => apiJSON<{ files: DiffFile[]; diff?: string }>('/api/fs/diff'),
  getProjects: () => apiJSON<{ projects: WorkspaceProject[]; current?: string }>('/api/workspace/projects'),
  browseWorkspace: (path?: string) =>
    apiJSON<WorkspaceBrowseData>('/api/workspace/browse' + (path ? `?path=${encodeURIComponent(path)}` : '')),
  changeWorkspace: (path: string) =>
    apiJSON<{ ok: boolean; path?: string; error?: string }>('/api/workspace/change', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    }),
  removeWorkspace: (path: string) =>
    apiJSON<{ ok: boolean; projects?: WorkspaceProject[]; error?: string }>('/api/workspace/remove', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    }),

  // Native Bridge
  nativePing: async (): Promise<boolean> => {
    try {
      const res = await fetch('/api/native/ping', { cache: 'no-store' });
      const data = await res.json().catch(() => ({}));
      return res.ok && data.native === true;
    } catch {
      return false;
    }
  },
  nativeCall: (action: string, args?: Record<string, unknown>) =>
    apiJSON<{ ok: boolean; error?: string; [key: string]: unknown }>('/api/native/call', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(args ? { action, args } : { action }),
    }),

  // Checkpoints (Time Travel)
  listCheckpoints: () => apiJSON<{ checkpoints: CheckpointItem[] }>('/api/checkpoints'),
  saveCheckpoint: (label: string) =>
    apiJSON<CheckpointItem>('/api/checkpoints', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ label }),
    }),
  restoreCheckpoint: (id: string) =>
    apiJSON<CheckpointItem>('/api/checkpoints/restore', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  forkCheckpoint: (id: string, title?: string) =>
    apiJSON<{ session_id: string }>('/api/checkpoints/fork', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, title: title || '' }),
    }),

  // DryRun (Shadow Sandbox)
  getDryRun: () => apiJSON<DryRunState>('/api/dryrun'),
  setDryRun: (enabled: boolean) =>
    apiJSON<DryRunState>('/api/dryrun', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled }),
    }),
  commitDryRun: () => apiJSON<CommitOutcome>('/api/dryrun/commit', { method: 'POST' }),
  discardDryRun: () => apiJSON<{ discarded: number }>('/api/dryrun/discard', { method: 'POST' }),

  // Verify（事务性提交：.flintway/verify.json）
  getVerify: () => apiJSON<VerifyState>('/api/verify'),
  reloadVerify: () => apiJSON<VerifyState>('/api/verify/reload', { method: 'POST' }),

  // Replay（轨迹回放与对比）
  listReplays: () =>
    apiJSON<{ runs: string[]; replays: ReplaySummary[] }>('/api/replay/list'),
  runReplay: (payload: ReplayOptions & { run_id: string }) =>
    apiJSON<ReplayResult>('/api/replay/run', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  getReplay: (id: string) =>
    apiJSON<ReplayResult>(`/api/replay/get?id=${encodeURIComponent(id)}`),
  compareReplay: (payload: ReplayOptions & { run_id: string }) =>
    apiJSON<{ base: ReplayResult; variant: ReplayResult; diff: ReplayDiff }>(
      '/api/replay/compare',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  diffReplay: (a: string, b?: string) =>
    apiJSON<ReplayDiff>('/api/replay/diff', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ a, b: b || '' }),
    }),

  // Experiences
  listExperiences: (q = '') =>
    apiJSON<{ experiences: ExperienceItem[] }>(
      '/api/experiences' + (q ? `?q=${encodeURIComponent(q)}` : '')
    ),
  addExperience: (payload: { title: string; content: string; scope?: string; tags?: string[] }) =>
    apiJSON<ExperienceItem>('/api/experiences', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deleteExperience: (id: string) =>
    apiJSON<{ deleted: boolean }>(`/api/experiences/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  // Background Tasks
  listTasks: () => apiJSON<{ tasks: BackgroundTask[] }>('/api/tasks'),
  getTaskStatus: (id: string) =>
    apiJSON<{ task: BackgroundTask; log: string }>(`/api/tasks/${encodeURIComponent(id)}`),
  killTask: (id: string) =>
    apiJSON<{ killed: string }>(`/api/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  // Cache & Model Health
  getCacheStats: () => apiJSON<CacheStats>('/api/cache/stats'),
  clearCache: () => apiJSON<CacheStats>('/api/cache', { method: 'DELETE' }),
  getModelHealth: () => apiJSON<{ models: ModelHealthItem[] }>('/api/health/models'),

  // Master Mode & Preempt
  getMasterMode: () => apiJSON<{ master_mode: boolean }>('/api/master'),
  setMasterMode: (enabled: boolean) =>
    apiJSON<{ ok: boolean; master_mode: boolean }>('/api/master', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled }),
    }),
  preemptChat: (message: string, attachments?: Attachment[]) =>
    apiJSON<{ ok: boolean; preempted: boolean; id: string; mode: string; queued: number }>(
      '/api/chat/preempt',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ message, attachments }),
      }
    ),

  // Incremental RAG
  addRagDocument: (payload: { source?: string; content?: string; path?: string }) =>
    apiJSON<{ ok: boolean; source: string; chunks: number; rag: RAGStatus }>('/api/rag/document', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  removeRagDocument: (source: string) =>
    apiJSON<{ ok: boolean; source: string; rag: RAGStatus }>(
      `/api/rag/document?source=${encodeURIComponent(source)}`,
      { method: 'DELETE' }
    ),

  // Local Schedules
  listSchedules: () => apiJSON<{ schedules: ScheduleJob[] }>('/api/schedules'),
  createSchedule: (payload: {
    id?: string;
    name: string;
    schedule: string;
    prompt: string;
    enabled?: boolean;
  }) =>
    apiJSON<{ ok: boolean; schedule: ScheduleJob }>('/api/schedules', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deleteSchedule: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(`/api/schedules/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  toggleSchedule: (id: string, enabled?: boolean) =>
    apiJSON<{ ok: boolean; schedule: ScheduleJob }>(
      `/api/schedules/${encodeURIComponent(id)}/toggle`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(enabled === undefined ? {} : { enabled }),
      }
    ),
  runScheduleNow: (id: string) =>
    apiJSON<{ ok: boolean; id: string; started: boolean }>(
      `/api/schedules/${encodeURIComponent(id)}/run`,
      { method: 'POST' }
    ),
};
