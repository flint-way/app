// 会话/项目/工作区/文件系统。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  ChatEntry,
  DiffFile,
  FSNode,
  ProjectItem,
  SessionItem,
  ViewMessage,
  WorkspaceBrowseData,
  WorkspaceProject,
} from '../types';

export const sessionsApi = {
  // Sessions & Dual-Track Projects
  listSessions: () =>
    request<{ sessions: SessionItem[]; current: string; active_project_id?: string }>('GET', '/api/sessions'),
  getSessionMessages: (id: string) =>
    request<{ messages: ViewMessage[]; entries?: ChatEntry[] }>('GET', `/api/sessions/${encodeURIComponent(id)}/messages`),
  createSession: (title: string, projectId?: string, dedupKey?: string) =>
    request<{ id: string; title: string; project_id?: string; existing?: boolean }>('POST', '/api/sessions', { title, project_id: projectId || '', dedup_key: dedupKey || '' }),
  switchSession: (id: string) =>
    request<{ ok?: boolean; id?: string; project_id?: string }>('POST', '/api/sessions/switch', { id }),
  moveSession: (sessionId: string, projectId: string) =>
    request<{ ok: boolean; session_id: string; project_id: string }>('POST', '/api/sessions/move', { session_id: sessionId, project_id: projectId }),
  pinSession: (sessionId: string, pinned: boolean) =>
    request<{ ok: boolean; session_id: string; pinned: boolean }>('POST', '/api/sessions/pin', { session_id: sessionId, pinned }),
  renameSession: (id: string, title: string) =>
    request<{ ok: boolean }>('POST', '/api/sessions/rename', { id, title }),
  archiveSession: (id: string, archived: boolean) =>
    request<{ ok: boolean }>('POST', '/api/sessions/archive', { id, archived }),
  deleteSession: (id: string) =>
    request<{ ok: boolean }>('DELETE', '/api/sessions', { id }),
  rollbackSession: (turnIndex: number) =>
    request<{ ok: boolean; content?: string; messages?: ViewMessage[]; entries?: ChatEntry[] }>('POST', '/api/sessions/rollback', { turn_index: turnIndex }),
  // FS & Workspace
  getFSTree: (path = '.', depth = 2) =>
    request<{ nodes: FSNode[] }>('GET', `/api/fs/tree?path=${encodeURIComponent(path)}&depth=${depth}`),
  getFSFiles: () => request<{ files: string[] }>('GET', '/api/fs/files'),
  readFSFile: (path: string) =>
    request<{ path: string; content: string }>('GET', `/api/fs/read?path=${encodeURIComponent(path)}`),
  // 图片内嵌预览通道：后端过 path_guard 后回 data_url（见 image_preview.go）。
  readFSImage: (path: string) =>
    request<{ path: string; mime: string; size: number; data_url: string }>(
      'GET',
      `/api/fs/image?path=${encodeURIComponent(path)}`
    ),
  getFSDiff: () => request<{ files: DiffFile[]; diff?: string }>('GET', '/api/fs/diff'),
  listProjects: () =>
    request<{ projects: ProjectItem[]; active_project_id: string; workdir: string }>('GET', '/api/projects'),
  importProject: (payload: { path?: string; name?: string; icon?: string; instructions?: string }) =>
    request<{ ok: boolean; project: ProjectItem; error?: string }>('POST', '/api/projects', payload),
  updateProject: (payload: { id: string; name?: string; icon?: string; instructions?: string; path?: string }) =>
    request<{ ok: boolean; project: ProjectItem; error?: string }>('PUT', '/api/projects', payload),
  cleanupProjects: (action: 'delete' | 'keep', ids?: string[]) =>
    request<{ ok: boolean; deleted: number; kept: number; error?: string }>('POST', '/api/projects/cleanup', { action, ids: ids || [] }),
  deleteProject: (id: string) =>
    request<{ ok: boolean; error?: string }>('DELETE', `/api/projects?id=${encodeURIComponent(id)}`),
  getProjects: () => request<{ projects: WorkspaceProject[]; current?: string }>('GET', '/api/workspace/projects'),
  browseWorkspace: (path?: string) =>
    request<WorkspaceBrowseData>('GET', '/api/workspace/browse' + (path ? `?path=${encodeURIComponent(path)}` : '')),
  changeWorkspace: (path: string) =>
    request<{ ok: boolean; path?: string; error?: string }>('POST', '/api/workspace/change', { path }),
  removeWorkspace: (path: string) =>
    request<{ ok: boolean; projects?: WorkspaceProject[]; error?: string }>('POST', '/api/workspace/remove', { path }),
};
