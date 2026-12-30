// 模型与模型组/健康/缓存。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  CacheStats,
  ModelGroup,
  ModelHealthItem,
  ModelsResponse,
} from '../types';

export const modelsApi = {
  // Models
  getModels: () => request<ModelsResponse>('GET', '/api/models'),
  setModel: (model: string) =>
    request<ModelsResponse>('POST', '/api/models', { model }),
  addModel: (model: string, base_url?: string, api_key?: string) =>
    request<ModelsResponse>('POST', '/api/models/add', { model, base_url, api_key }),
  removeModel: (model: string) =>
    request<ModelsResponse>('POST', '/api/models/remove', { model }),
  getRemoteModels: () =>
    request<{ models: Array<string | { id: string; name?: string; owned_by?: string }>; persistent?: boolean }>('GET', '/api/models/remote'),
  syncModels: () => request<ModelsResponse>('POST', '/api/models/sync'),
  enableModelStore: () => request<ModelsResponse>('POST', '/api/models/store'),
  fetchModelsFrom: (base_url: string, api_key: string) =>
    request<{ models: Array<string | { id: string; name?: string; owned_by?: string }> }>('POST', '/api/models/fetch', { base_url, api_key }),
  upsertModelGroup: (group: {
    id?: string;
    name: string;
    base_url: string;
    api_key?: string;
    models: string[];
  }) =>
    request<ModelsResponse & { ok: boolean; group: import('../types').ModelGroup }>('POST', '/api/models/groups', group),
  deleteModelGroup: (id: string) =>
    request<ModelsResponse & { ok: boolean }>('DELETE', `/api/models/groups/${encodeURIComponent(id)}`),
  fetchModelGroup: (id: string) =>
    request<{ ok: boolean; models: string[]; count: number }>('POST', `/api/models/groups/${encodeURIComponent(id)}/fetch`),
  // Cache & Model Health
  getCacheStats: () => request<CacheStats>('GET', '/api/cache/stats'),
  clearCache: () => request<CacheStats>('DELETE', '/api/cache'),
  getModelHealth: () => request<{ models: ModelHealthItem[] }>('GET', '/api/health/models'),
};
