// 系统/设置/扩展/桌宠/原生桥。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import { wailsCallNative, wailsIsNative } from '../wails';
import type {
  AppStateResponse,
  ExtensionsResponse,
  MetaResponse,
  MetricsData,
  PetSkin,
  PetState,
  SettingsResponse,
  TaskHistoryItem,
  ToolDef,
} from '../types';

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

export const systemApi = {

  getCapabilities: () =>
    request<{ capabilities: CapabilityItem[]; state_note: string }>('GET', '/api/capabilities'),
  getMeta: () => request<MetaResponse>('GET', '/api/meta'),
  getAppState: () => request<AppStateResponse>('GET', '/api/app/state'),
  patchAppState: (patch: Partial<AppStateResponse>) =>
    request<AppStateResponse>('PATCH', '/api/app/state', patch),
  getSettings: () => request<SettingsResponse>('GET', '/api/settings'),
  patchSettings: (patch: Record<string, unknown>) =>
    request<SettingsResponse>('PATCH', '/api/settings', patch),
  addTaskHistory: (name: string) =>
    request<{ ok: boolean; task_history: TaskHistoryItem[] }>('POST', '/api/app/task-history', { name }),
  getExtensions: () => request<ExtensionsResponse>('GET', '/api/extensions'),
  toggleExtensionPreset: (id: string) =>
    request<{ ok: boolean; id: string; enabled: boolean; enabled_presets: string[] }>('POST', `/api/extensions/presets/${encodeURIComponent(id)}/toggle`),
  toggleExtensionTool: (name: string) =>
    request<{ ok: boolean; name: string; hidden: boolean; hidden_extensions: string[] }>('POST', `/api/extensions/tools/${encodeURIComponent(name)}/toggle`),
  // Desktop Anime Companion (Pet)
  getPetState: () => request<{ state: PetState; skins: PetSkin[] }>('GET', '/api/pet/state'),
  updatePetConfig: (patch: { skin_id?: string; bubble_enabled?: boolean; x?: number; y?: number }) =>
    request<{ ok: boolean; state: PetState }>('POST', '/api/pet/config', patch),
  togglePet: () =>
    request<{ ok: boolean; visible: boolean; error?: string; state: PetState }>('POST', '/api/pet/toggle'),
  getTools: () => request<{ tools: ToolDef[] }>('GET', '/api/tools'),
  getMetrics: () => request<MetricsData>('GET', '/api/metrics'),
  getPrompt: () => request<{ prompt: string }>('GET', '/api/prompt'),
  setPrompt: (prompt: string) =>
    request<{ ok: boolean }>('POST', '/api/prompt', { prompt }),
  desktopExec: (command: string) =>
    request<{ ok: boolean; stdout: string; stderr: string; exit_code: number; duration_ms: number }>('POST', '/api/desktop/exec', { command }),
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
};
