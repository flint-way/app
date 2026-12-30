// 自动化：剪贴板监听/归档/场景/批处理/定时/感知。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  ArchiveOperation,
  ArchiveRule,
  AutomationRecipe,
  AutomationRun,
  AutomationTask,
  BatchOpRecord,
  ClipboardEntry,
  NLParseResult,
  PerceptionSettings,
  PerceptionStatus,
  SceneSpecItem,
  ScheduleJob,
} from '../types';

export const automationApi = {
  // Clipboard Watcher & Auto Folder Archiver
  getClipboardState: () => request<{ enabled: boolean; history: ClipboardEntry[] }>('GET', '/api/automation/clipboard'),
  toggleClipboardWatcher: (enabled?: boolean) =>
    request<{ ok: boolean; enabled: boolean }>('POST', '/api/automation/clipboard/toggle', enabled === undefined ? {} : { enabled }),
  listArchiveRules: () =>
    request<{ rules: ArchiveRule[]; history: ArchiveOperation[] }>('GET', '/api/automation/archive/rules'),
  upsertArchiveRule: (rule: {
    id?: string;
    name: string;
    source_dir: string;
    auto_watch: boolean;
    enabled: boolean;
  }) =>
    request<{ ok: boolean; rule: ArchiveRule }>('POST', '/api/automation/archive/rules', rule),
  deleteArchiveRule: (id: string) =>
    request<{ ok: boolean; id: string }>('DELETE', `/api/automation/archive/rules/${encodeURIComponent(id)}`),
  runArchiveRule: (id: string, dry_run = false) =>
    request<{ ok: boolean; operation: ArchiveOperation }>('POST', `/api/automation/archive/rules/${encodeURIComponent(id)}/run`, { dry_run }),
  undoArchiveOperation: (opId: string) =>
    request<{ ok: boolean; restored: number }>('POST', `/api/automation/archive/undo/${encodeURIComponent(opId)}`),
  // Scene Macros & Two-Phase File Batch
  listScenes: () => request<{ scenes: SceneSpecItem[] }>('GET', '/api/scenes'),
  saveScene: (spec: SceneSpecItem) =>
    request<{ ok: boolean; scene: SceneSpecItem }>('POST', '/api/scenes', spec),
  deleteScene: (id: string) =>
    request<{ ok: boolean; id: string }>('DELETE', `/api/scenes/${encodeURIComponent(id)}`),
  runScene: (id: string) =>
    request<{ ok: boolean; summary: string; agent_prompts?: string[] }>('POST', `/api/scenes/${encodeURIComponent(id)}/run`),
  listBatchOps: () => request<{ ops: BatchOpRecord[] }>('GET', '/api/batch'),
  applyBatchOp: (opId: string) =>
    request<{ ok: boolean; op: BatchOpRecord }>('POST', '/api/batch/apply', { op_id: opId }),
  undoBatchOp: (opId: string) =>
    request<{ ok: boolean; op: BatchOpRecord }>('POST', '/api/batch/undo', { op_id: opId }),
  // Local Schedules
  listSchedules: () => request<{ schedules: ScheduleJob[] }>('GET', '/api/schedules'),
  createSchedule: (payload: {
    id?: string;
    name: string;
    schedule: string;
    prompt: string;
    enabled?: boolean;
  }) =>
    request<{ ok: boolean; schedule: ScheduleJob }>('POST', '/api/schedules', payload),
  deleteSchedule: (id: string) =>
    request<{ ok: boolean; id: string }>('DELETE', `/api/schedules/${encodeURIComponent(id)}`),
  toggleSchedule: (id: string, enabled?: boolean) =>
    request<{ ok: boolean; schedule: ScheduleJob }>('POST', `/api/schedules/${encodeURIComponent(id)}/toggle`, enabled === undefined ? {} : { enabled }),
  runScheduleNow: (id: string) =>
    request<{ ok: boolean; id: string; started: boolean }>('POST', `/api/schedules/${encodeURIComponent(id)}/run`),
  // Automation tasks (feat/automation)
  listAutomationTasks: () =>
    request<{ tasks: AutomationTask[]; recipes: AutomationRecipe[]; model_configured: boolean }>('GET', '/api/automation/tasks'),
  parseAutomationNL: (text: string) =>
    request<{ ok: boolean; parsed: NLParseResult }>('POST', '/api/automation/parse', { text }),
  createAutomationTaskNL: (payload: {
    text: string;
    name?: string;
    schedule?: string;
    once_at?: string;
    prompt?: string;
  }) =>
    request<{ ok: boolean; task: AutomationTask; parsed: NLParseResult }>('POST', '/api/automation/tasks/nl', payload),
  // Perception + Memory （感知默认全关，逐项授权）
  getPerceptionStatus: () => request<PerceptionStatus>('GET', '/api/perception/status'),
  updatePerceptionSettings: (settings: PerceptionSettings) =>
    request<{ ok: boolean; settings: PerceptionSettings }>('PUT', '/api/perception/settings', settings),
  pausePerception: (paused: boolean) =>
    request<{ ok: boolean; paused: boolean }>('POST', '/api/perception/pause', { paused }),
  screenLook: (explicit: boolean, question?: string) =>
    request<{
      ok: boolean;
      question: string;
      attachment: { url: string; name: string; mime: string; type: string };
      error?: string;
    }>('POST', '/api/perception/screen-look', { explicit, question }),
  upsertAutomationTask: (payload: Partial<AutomationTask>) =>
    request<{ ok: boolean; task: AutomationTask }>(payload.id ? 'PUT' : 'POST', payload.id
        ? `/api/automation/tasks/${encodeURIComponent(payload.id)}`
        : '/api/automation/tasks', payload),
  deleteAutomationTask: (id: string) =>
    request<{ ok: boolean; id: string }>('DELETE', `/api/automation/tasks/${encodeURIComponent(id)}`),
  toggleAutomationTask: (id: string, enabled: boolean) =>
    request<{ ok: boolean; task: AutomationTask }>('POST', `/api/automation/tasks/${encodeURIComponent(id)}/toggle`, { enabled }),
  runAutomationTask: (id: string) =>
    request<{ ok: boolean; id: string; started: boolean }>('POST', `/api/automation/tasks/${encodeURIComponent(id)}/run`),
  listAutomationRuns: (taskId?: string) =>
    request<{ runs: AutomationRun[] }>('GET', taskId ? `/api/automation/runs?task_id=${encodeURIComponent(taskId)}` : '/api/automation/runs'),
  enableAutomationRecipe: (id: string) =>
    request<{ ok: boolean; task: AutomationTask; existing?: boolean }>('POST', `/api/automation/recipes/${encodeURIComponent(id)}/enable`),
};
