import {
  wailsCallAPI,
  wailsCallNative,
  wailsIsNative,
  wailsStartChatStream,
  wailsStopChatStream,
  wailsUploadFiles,
} from './wails';
import type {
  AppStateResponse,
  ApprovalRecord,
  ArchiveOperation,
  ArchiveRule,
  Attachment,
  BackgroundTask,
  BellResponse,
  BatchOpRecord,
  CacheStats,
  ChatEntry,
  CheckpointItem,
  ClipboardDBItem,
  ClipboardEntry,
  DiffFile,
  DocSearchHitItem,
  DocSourceItem,
  DryRunState,
  CommitOutcome,
  VerifyState,
  ExperienceItem,
  ExtensionsResponse,
  IndexStatsItem,
  FSNode,
  InterviewResponse,
  MCPHealthResponse,
  MCPSelfCheck,
  MCPMarketResponse,
  MCPPresetSpec,
  MCPServerStatus,
  MCPServersResponse,
  MCPToolPerm,
  MemoryCandidateItem,
  MetaResponse,
  MetricsData,
  ModelHealthItem,
  ModelsResponse,
  MorningBriefingData,
  PermissionMode,
  PersonalBriefing,
  PerceptionSettings,
  PerceptionStatus,
  PersonalMemory,
  PersonalProfile,
  PersonalTodo,
  PetSkin,
  PetState,
  ReplayDiff,
  ReplayOptions,
  ReplayResult,
  ReplaySummary,
  RAGStatus,
  AutomationRecipe,
  AutomationRun,
  AutomationTask,
  NLParseResult,
  ScheduleJob,
  SessionItem,
  TaskHistoryItem,
  ToolDef,
  ViewMessage,
  ProjectItem,
  WorkspaceBrowseData,
  WorkspaceProject,
  SceneSpecItem,
  SettingsResponse,
} from './types';

/** 带 HTTP 状态码的 API 错误（后端 CallAPI 以 "HTTP <code>: <msg>" 透传）。 */
export interface ApiError extends Error {
  status?: number;
}

export async function apiJSON<T = Record<string, unknown>>(
  url: string,
  opts: RequestInit = {}
): Promise<T> {
  const method = (opts.method || 'GET').toUpperCase();
  const bodyStr = typeof opts.body === 'string' ? opts.body : '';
  let text: string;
  try {
    text = await wailsCallAPI(method, url, bodyStr);
  } catch (e) {
    const raw = e instanceof Error ? e.message : String(e);
    const m = /^HTTP (\d{3}):\s*([\s\S]*)$/.exec(raw);
    if (m) {
      const err = new Error(m[2] || raw) as ApiError;
      err.status = Number(m[1]);
      throw err;
    }
    throw e;
  }
  if (!text) return {} as T;
  try {
    return JSON.parse(text) as T;
  } catch {
    return { raw: text } as unknown as T;
  }
}

function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = typeof reader.result === 'string' ? reader.result : '';
      const idx = res.indexOf(',');
      resolve(idx >= 0 ? res.slice(idx + 1) : res);
    };
    reader.onerror = () => reject(reader.error || new Error('读取文件失败'));
    reader.readAsDataURL(file);
  });
}

/** 能力清单条目：单一事实源在后端 internal/capability（系统提示里的
 * 清单同源生成）。设置页/高级功能「这是什么」等说明请用 getCapabilities
 * 渲染，不要在前端再抄一份功能列表，避免与实现脱节。 */
export interface CapabilityItem {
  id: string;
  name: string;
  category: string;
  entry: string;
  usage: string;
}

export const api = {
  getCapabilities: () =>
    apiJSON<{ capabilities: CapabilityItem[]; state_note: string }>('/api/capabilities'),
  getMeta: () => apiJSON<MetaResponse>('/api/meta'),
  getAppState: () => apiJSON<AppStateResponse>('/api/app/state'),
  patchAppState: (patch: Partial<AppStateResponse>) =>
    apiJSON<AppStateResponse>('/api/app/state', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }),
  getSettings: () => apiJSON<SettingsResponse>('/api/settings'),
  patchSettings: (patch: Record<string, unknown>) =>
    apiJSON<SettingsResponse>('/api/settings', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }),
  addTaskHistory: (name: string) =>
    apiJSON<{ ok: boolean; task_history: TaskHistoryItem[] }>('/api/app/task-history', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name }),
    }),
  getExtensions: () => apiJSON<ExtensionsResponse>('/api/extensions'),
  toggleExtensionPreset: (id: string) =>
    apiJSON<{ ok: boolean; id: string; enabled: boolean; enabled_presets: string[] }>(
      `/api/extensions/presets/${encodeURIComponent(id)}/toggle`,
      { method: 'POST' }
    ),
  toggleExtensionTool: (name: string) =>
    apiJSON<{ ok: boolean; name: string; hidden: boolean; hidden_extensions: string[] }>(
      `/api/extensions/tools/${encodeURIComponent(name)}/toggle`,
      { method: 'POST' }
    ),

  // Standard MCP Manager
  getMCPServers: () => apiJSON<MCPServersResponse>('/api/mcp/servers'),
  installMCPPreset: (id: string, env?: Record<string, string>) =>
    apiJSON<{ ok: boolean; installed: boolean; error?: string; error_code?: string; error_hint?: string; self_check?: MCPSelfCheck; server: MCPServerStatus }>(
      `/api/mcp/presets/${encodeURIComponent(id)}/install`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ env: env || {}, auto_start: true }),
      }
    ),
  upsertMCPServer: (spec: {
    id?: string;
    name: string;
    transport: string;
    command?: string;
    args?: string[];
    url?: string;
    // 编辑时留空表示保留已存凭据（列表接口不回明文）。
    token?: string;
    env?: Record<string, string>;
    auto_start?: boolean;
  }) =>
    apiJSON<{ ok: boolean; server: MCPServerStatus; error?: string }>('/api/mcp/servers', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(spec),
    }),
  deleteMCPServer: (id: string) =>
    apiJSON<{ ok: boolean; id: string; error?: string }>(`/api/mcp/servers/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  startMCPServer: (id: string) =>
    apiJSON<{ ok: boolean; server: MCPServerStatus }>(
      `/api/mcp/servers/${encodeURIComponent(id)}/start`,
      { method: 'POST' }
    ),
  stopMCPServer: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(
      `/api/mcp/servers/${encodeURIComponent(id)}/stop`,
      { method: 'POST' }
    ),

  // MCP 生态：市场 / OAuth / 工具权限 / 健康重连
  getMCPMarket: (refresh = false) =>
    apiJSON<MCPMarketResponse>(`/api/mcp/market${refresh ? '?refresh=1' : ''}`),
  setMCPMarketRegistry: (url: string) =>
    apiJSON<{ ok: boolean; registry_url: string }>('/api/mcp/market/registry', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ url }),
    }),
  installMCPMarketEntry: (id: string, env?: Record<string, string>) =>
    apiJSON<{ ok: boolean; installed: boolean; already?: boolean; error?: string; hint?: string; error_code?: string; self_check?: MCPSelfCheck; server?: MCPServerStatus }>(
      `/api/mcp/market/${encodeURIComponent(id)}/install`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ env: env || {}, auto_start: true }),
      }
    ),
  getMCPHealth: () => apiJSON<MCPHealthResponse>('/api/mcp/health'),
  reconnectMCPServer: (id: string) =>
    apiJSON<{ ok: boolean; server: MCPServerStatus }>(
      `/api/mcp/servers/${encodeURIComponent(id)}/reconnect`,
      { method: 'POST' }
    ),
  setMCPToolPermission: (serverId: string, tool: string, perm: MCPToolPerm) =>
    apiJSON<{ ok: boolean; perm: MCPToolPerm; exposed_to_model: boolean; note?: string }>(
      `/api/mcp/servers/${encodeURIComponent(serverId)}/tools/${encodeURIComponent(tool)}/permission`,
      {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ perm }),
      }
    ),
  startMCPOAuth: (id: string) =>
    apiJSON<{ ok: boolean; auth_url: string; redirect_uri: string; open_error?: string; error?: string }>(
      `/api/mcp/servers/${encodeURIComponent(id)}/oauth/start`,
      { method: 'POST' }
    ),
  completeMCPOAuth: (id: string, code: string) =>
    apiJSON<{ ok: boolean; connected: boolean; started: boolean; error?: string }>(
      `/api/mcp/servers/${encodeURIComponent(id)}/oauth/complete`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code }),
      }
    ),
  setMCPOAuthConfig: (
    id: string,
    cfg: { client_id: string; auth_url: string; token_url: string; scopes: string[] }
  ) =>
    apiJSON<{ ok: boolean }>(`/api/mcp/servers/${encodeURIComponent(id)}/oauth/config`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(cfg),
    }),
  disconnectMCPOAuth: (id: string) =>
    apiJSON<{ ok: boolean; note?: string }>(`/api/mcp/servers/${encodeURIComponent(id)}/oauth`, {
      method: 'DELETE',
    }),

  // Personal Profile, Memories & Todos
  getPersonalProfile: () => apiJSON<PersonalProfile>('/api/personal/profile'),
  updatePersonalProfile: (patch: PersonalProfile) =>
    apiJSON<PersonalProfile>('/api/personal/profile', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }),
  listPersonalMemories: (q = '') =>
    apiJSON<{ memories: PersonalMemory[] }>(
      '/api/personal/memories' + (q ? `?q=${encodeURIComponent(q)}` : '')
    ),
  addPersonalMemory: (payload: { category: string; content: string; tags?: string[] }) =>
    apiJSON<{ ok: boolean; memory: PersonalMemory }>('/api/personal/memories', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deletePersonalMemory: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(
      `/api/personal/memories/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    ),
  listPersonalTodos: () => apiJSON<{ todos: PersonalTodo[] }>('/api/personal/todos'),
  createPersonalTodo: (payload: {
    title: string;
    notes?: string;
    due_at?: string;
    priority?: string;
    recurrence?: string;
  }) =>
    apiJSON<{ ok: boolean; todo: PersonalTodo }>('/api/personal/todos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  togglePersonalTodo: (id: string) =>
    apiJSON<{ ok: boolean; todo: PersonalTodo }>(
      `/api/personal/todos/${encodeURIComponent(id)}/toggle`,
      { method: 'POST' }
    ),
  deletePersonalTodo: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(
      `/api/personal/todos/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    ),
  getPersonalBriefing: () => apiJSON<PersonalBriefing>('/api/personal/briefing'),

  // Clipboard Watcher & Auto Folder Archiver
  getClipboardState: () => apiJSON<{ enabled: boolean; history: ClipboardEntry[] }>('/api/automation/clipboard'),
  toggleClipboardWatcher: (enabled?: boolean) =>
    apiJSON<{ ok: boolean; enabled: boolean }>('/api/automation/clipboard/toggle', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(enabled === undefined ? {} : { enabled }),
    }),
  listArchiveRules: () =>
    apiJSON<{ rules: ArchiveRule[]; history: ArchiveOperation[] }>('/api/automation/archive/rules'),
  upsertArchiveRule: (rule: {
    id?: string;
    name: string;
    source_dir: string;
    auto_watch: boolean;
    enabled: boolean;
  }) =>
    apiJSON<{ ok: boolean; rule: ArchiveRule }>('/api/automation/archive/rules', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(rule),
    }),
  deleteArchiveRule: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(`/api/automation/archive/rules/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  runArchiveRule: (id: string, dry_run = false) =>
    apiJSON<{ ok: boolean; operation: ArchiveOperation }>(
      `/api/automation/archive/rules/${encodeURIComponent(id)}/run`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ dry_run }),
      }
    ),
  undoArchiveOperation: (opId: string) =>
    apiJSON<{ ok: boolean; restored: number }>(
      `/api/automation/archive/undo/${encodeURIComponent(opId)}`,
      { method: 'POST' }
    ),

  // Clipboard History DB (SQLite FTS5)
  searchClipboard: (q = '', kind = '', pinned = false, limit = 50) => {
    const params = new URLSearchParams();
    if (q) params.set('q', q);
    if (kind && kind !== 'all') params.set('kind', kind);
    if (pinned) params.set('pinned', 'true');
    params.set('limit', String(limit));
    return apiJSON<{ items: ClipboardDBItem[] }>(`/api/clipboard/search?${params.toString()}`);
  },
  pinClipboard: (id: string, pinned: boolean) =>
    apiJSON<{ ok: boolean }>('/api/clipboard/pin', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, pinned }),
    }),
  deleteClipboard: (id: string) =>
    apiJSON<{ ok: boolean }>('/api/clipboard/delete', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  clearClipboard: (keepPinned = true) =>
    apiJSON<{ ok: boolean }>('/api/clipboard/clear', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ keep_pinned: keepPinned }),
    }),

  // Local Knowledge Indexer (SQLite FTS5)
  listKnowledgeSources: () => apiJSON<{ sources: DocSourceItem[] }>('/api/knowledge/sources'),
  upsertKnowledgeSource: (payload: {
    id?: string;
    name?: string;
    root_path: string;
    source_type: 'notes' | 'personal_dir';
    enabled?: boolean;
  }) =>
    apiJSON<{ ok: boolean; source: DocSourceItem }>('/api/knowledge/sources', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deleteKnowledgeSource: (id: string) =>
    apiJSON<{ ok: boolean }>(`/api/knowledge/sources?id=${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  reindexKnowledge: (id = '') =>
    apiJSON<{ ok: boolean; stats: IndexStatsItem[] }>('/api/knowledge/reindex', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  searchKnowledge: (q: string, sourceType = '', limit = 20) => {
    const params = new URLSearchParams();
    params.set('q', q);
    if (sourceType && sourceType !== 'all') params.set('source_type', sourceType);
    params.set('limit', String(limit));
    return apiJSON<{ hits: DocSearchHitItem[] }>(`/api/knowledge/search?${params.toString()}`);
  },

  // Proactive Butler, Morning Briefing & Memory Candidates
  getProactiveBriefing: () => apiJSON<MorningBriefingData>('/api/proactive/briefing'),
  listMemoryCandidates: () =>
    apiJSON<{ candidates: MemoryCandidateItem[] }>('/api/proactive/memory-candidates'),
  resolveMemoryCandidate: (id: string, action: 'accept' | 'dismiss') =>
    apiJSON<{ ok: boolean }>('/api/proactive/memory-candidates/resolve', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, action }),
    }),

  // Scene Macros & Two-Phase File Batch
  listScenes: () => apiJSON<{ scenes: SceneSpecItem[] }>('/api/scenes'),
  saveScene: (spec: SceneSpecItem) =>
    apiJSON<{ ok: boolean; scene: SceneSpecItem }>('/api/scenes', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(spec),
    }),
  deleteScene: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(`/api/scenes/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  runScene: (id: string) =>
    apiJSON<{ ok: boolean; summary: string; agent_prompts?: string[] }>(
      `/api/scenes/${encodeURIComponent(id)}/run`,
      { method: 'POST' }
    ),
  listBatchOps: () => apiJSON<{ ops: BatchOpRecord[] }>('/api/batch'),
  applyBatchOp: (opId: string) =>
    apiJSON<{ ok: boolean; op: BatchOpRecord }>('/api/batch/apply', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ op_id: opId }),
    }),
  undoBatchOp: (opId: string) =>
    apiJSON<{ ok: boolean; op: BatchOpRecord }>('/api/batch/undo', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ op_id: opId }),
    }),

  // Desktop Anime Companion (Pet)
  getPetState: () => apiJSON<{ state: PetState; skins: PetSkin[] }>('/api/pet/state'),
  updatePetConfig: (patch: { skin_id?: string; bubble_enabled?: boolean; x?: number; y?: number }) =>
    apiJSON<{ ok: boolean; state: PetState }>('/api/pet/config', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }),
  togglePet: () =>
    apiJSON<{ ok: boolean; visible: boolean; error?: string; state: PetState }>('/api/pet/toggle', {
      method: 'POST',
    }),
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

  // Sessions & Dual-Track Projects
  listSessions: () =>
    apiJSON<{ sessions: SessionItem[]; current: string; active_project_id?: string }>('/api/sessions'),
  getSessionMessages: (id: string) =>
    apiJSON<{ messages: ViewMessage[]; entries?: ChatEntry[] }>(
      `/api/sessions/${encodeURIComponent(id)}/messages`
    ),
  createSession: (title: string, projectId?: string, dedupKey?: string) =>
    apiJSON<{ id: string; title: string; project_id?: string; existing?: boolean }>('/api/sessions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title, project_id: projectId || '', dedup_key: dedupKey || '' }),
    }),
  switchSession: (id: string) =>
    apiJSON<{ ok?: boolean; id?: string; project_id?: string }>('/api/sessions/switch', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  moveSession: (sessionId: string, projectId: string) =>
    apiJSON<{ ok: boolean; session_id: string; project_id: string }>('/api/sessions/move', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: sessionId, project_id: projectId }),
    }),
  pinSession: (sessionId: string, pinned: boolean) =>
    apiJSON<{ ok: boolean; session_id: string; pinned: boolean }>('/api/sessions/pin', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: sessionId, pinned }),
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
    apiJSON<{ ok: boolean; messages?: ViewMessage[]; entries?: ChatEntry[] }>(
      '/api/sessions/rollback',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ turn_index: turnIndex }),
      }
    ),

  // Chat & HITL
  queueFollowUp: (message: string, attachments: Attachment[]) =>
    apiJSON<{ queued: number; steered?: boolean }>('/api/chat/queue', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ message, attachments, mode: 'followup' }),
    }),
  clearQueue: () => apiJSON('/api/chat/queue', { method: 'DELETE' }),
  submitConfirm: (payload: {
    confirm_id: string;
    approved: boolean;
    reason?: string;
    always_allow?: boolean;
    fast_allow?: boolean;
  }) =>
    apiJSON<{
      session_allowed?: string[];
      fast_l1_granted?: boolean;
      fast_l1_applied?: boolean;
      approval_history?: ApprovalRecord[];
    }>(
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
  startChatStream: (message: string, attachments: Attachment[]) =>
    wailsStartChatStream(message, attachments),
  stopChatStream: () => wailsStopChatStream(),
  uploadFiles: async (files: File[]): Promise<{ files: Attachment[] }> => {
    const payload = await Promise.all(
      files.map(async (f) => ({
        name: f.name,
        mime: f.type || '',
        base64: await fileToBase64(f),
      }))
    );
    const raw = await wailsUploadFiles(payload);
    return JSON.parse(raw) as { files: Attachment[] };
  },

  // FS & Workspace
  getFSTree: (path = '.', depth = 2) =>
    apiJSON<{ nodes: FSNode[] }>(`/api/fs/tree?path=${encodeURIComponent(path)}&depth=${depth}`),
  getFSFiles: () => apiJSON<{ files: string[] }>('/api/fs/files'),
  readFSFile: (path: string) =>
    apiJSON<{ path: string; content: string }>(`/api/fs/read?path=${encodeURIComponent(path)}`),
  getFSDiff: () => apiJSON<{ files: DiffFile[]; diff?: string }>('/api/fs/diff'),
  listProjects: () =>
    apiJSON<{ projects: ProjectItem[]; active_project_id: string; workdir: string }>('/api/projects'),
  importProject: (payload: { path?: string; name?: string; icon?: string; instructions?: string }) =>
    apiJSON<{ ok: boolean; project: ProjectItem; error?: string }>('/api/projects', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  updateProject: (payload: { id: string; name?: string; icon?: string; instructions?: string; path?: string }) =>
    apiJSON<{ ok: boolean; project: ProjectItem; error?: string }>('/api/projects', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  cleanupProjects: (action: 'delete' | 'keep', ids?: string[]) =>
    apiJSON<{ ok: boolean; deleted: number; kept: number; error?: string }>('/api/projects/cleanup', {
      method: 'POST',
      body: JSON.stringify({ action, ids: ids || [] }),
    }),
  deleteProject: (id: string) =>
    apiJSON<{ ok: boolean; error?: string }>(`/api/projects?id=${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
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

  // 自动反问（interview）：发送前 assess 判断 direct/interview，
  // interview 时响应已带首问；answer/just-do-it/confirm 推进访谈。
  interviewAssess: (goal: string, sessionId?: string) =>
    apiJSON<InterviewResponse>('/api/interview/assess', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ goal, session_id: sessionId || '' }),
    }),
  interviewStart: (goal: string, sessionId?: string) =>
    apiJSON<InterviewResponse>('/api/interview/start', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ goal, session_id: sessionId || '' }),
    }),
  interviewAnswer: (interviewId: string, decisionId: string, value: string) =>
    apiJSON<InterviewResponse>('/api/interview/answer', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ interview_id: interviewId, decision_id: decisionId, value }),
    }),
  interviewView: (interviewId: string) =>
    apiJSON<InterviewResponse>('/api/interview/view', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ interview_id: interviewId }),
    }),
  interviewJustDoIt: (interviewId: string) =>
    apiJSON<InterviewResponse>('/api/interview/just-do-it', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ interview_id: interviewId }),
    }),
  interviewConfirm: (interviewId: string, approved: boolean, feedback = '') =>
    apiJSON<InterviewResponse>('/api/interview/confirm', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ interview_id: interviewId, approved, feedback }),
    }),

  // 铃铛：运行中任务 + 完成提醒（只展示，不做任务中心）
  getBell: () => apiJSON<BellResponse>('/api/bell'),
  cancelBellTask: (id: string) =>
    apiJSON<{ ok: boolean }>(`/api/bell/tasks/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
    }),
  markBellNoticesRead: (ids?: string[]) =>
    apiJSON<{ ok: boolean; unread?: number }>('/api/bell/notices/read', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(ids && ids.length ? { ids } : { all: true }),
    }),

  // Native Bridge
  nativePing: async (): Promise<boolean> => {
    try {
      return await wailsIsNative();
    } catch {
      return false;
    }
  },
  nativeCall: (action: string, args?: Record<string, unknown>) =>
    wailsCallNative(action, args) as Promise<{
      ok: boolean;
      error?: string;
      [key: string]: unknown;
    }>,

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

  // Automation tasks (feat/automation)
  listAutomationTasks: () =>
    apiJSON<{ tasks: AutomationTask[]; recipes: AutomationRecipe[]; model_configured: boolean }>(
      '/api/automation/tasks'
    ),
  parseAutomationNL: (text: string) =>
    apiJSON<{ ok: boolean; parsed: NLParseResult }>('/api/automation/parse', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    }),
  createAutomationTaskNL: (payload: {
    text: string;
    name?: string;
    schedule?: string;
    once_at?: string;
    prompt?: string;
  }) =>
    apiJSON<{ ok: boolean; task: AutomationTask; parsed: NLParseResult }>(
      '/api/automation/tasks/nl',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  // Perception + Memory （感知默认全关，逐项授权）
  getPerceptionStatus: () => apiJSON<PerceptionStatus>('/api/perception/status'),
  updatePerceptionSettings: (settings: PerceptionSettings) =>
    apiJSON<{ ok: boolean; settings: PerceptionSettings }>('/api/perception/settings', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(settings),
    }),
  pausePerception: (paused: boolean) =>
    apiJSON<{ ok: boolean; paused: boolean }>('/api/perception/pause', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paused }),
    }),
  screenLook: (explicit: boolean, question?: string) =>
    apiJSON<{
      ok: boolean;
      question: string;
      attachment: { url: string; name: string; mime: string; type: string };
      error?: string;
    }>('/api/perception/screen-look', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ explicit, question }),
    }),
  updatePersonalMemory: (id: string, payload: { category: string; content: string }) =>
    apiJSON<{ ok: boolean; memory: PersonalMemory }>(
      `/api/personal/memories/${encodeURIComponent(id)}`,
      {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  upsertAutomationTask: (payload: Partial<AutomationTask>) =>
    apiJSON<{ ok: boolean; task: AutomationTask }>(
      payload.id
        ? `/api/automation/tasks/${encodeURIComponent(payload.id)}`
        : '/api/automation/tasks',
      {
        method: payload.id ? 'PUT' : 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  deleteAutomationTask: (id: string) =>
    apiJSON<{ ok: boolean; id: string }>(`/api/automation/tasks/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  toggleAutomationTask: (id: string, enabled: boolean) =>
    apiJSON<{ ok: boolean; task: AutomationTask }>(
      `/api/automation/tasks/${encodeURIComponent(id)}/toggle`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ enabled }),
      }
    ),
  runAutomationTask: (id: string) =>
    apiJSON<{ ok: boolean; id: string; started: boolean }>(
      `/api/automation/tasks/${encodeURIComponent(id)}/run`,
      { method: 'POST' }
    ),
  listAutomationRuns: (taskId?: string) =>
    apiJSON<{ runs: AutomationRun[] }>(
      taskId ? `/api/automation/runs?task_id=${encodeURIComponent(taskId)}` : '/api/automation/runs'
    ),
  enableAutomationRecipe: (id: string) =>
    apiJSON<{ ok: boolean; task: AutomationTask; existing?: boolean }>(
      `/api/automation/recipes/${encodeURIComponent(id)}/enable`,
      { method: 'POST' }
    ),
};
