// 本地知识：剪贴板库/知识索引/RAG。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  ClipboardDBItem,
  DocSearchHitItem,
  DocSourceItem,
  IndexStatsItem,
  RAGStatus,
} from '../types';

export const knowledgeApi = {
  // Clipboard History DB (SQLite FTS5)
  searchClipboard: (q = '', kind = '', pinned = false, limit = 50) => {
    const params = new URLSearchParams();
    if (q) params.set('q', q);
    if (kind && kind !== 'all') params.set('kind', kind);
    if (pinned) params.set('pinned', 'true');
    params.set('limit', String(limit));
    return request<{ items: ClipboardDBItem[] }>('GET', `/api/clipboard/search?${params.toString()}`);
  },
  pinClipboard: (id: string, pinned: boolean) =>
    request<{ ok: boolean }>('POST', '/api/clipboard/pin', { id, pinned }),
  deleteClipboard: (id: string) =>
    request<{ ok: boolean }>('POST', '/api/clipboard/delete', { id }),
  clearClipboard: (keepPinned = true) =>
    request<{ ok: boolean }>('POST', '/api/clipboard/clear', { keep_pinned: keepPinned }),
  // Local Knowledge Indexer (SQLite FTS5)
  listKnowledgeSources: () => request<{ sources: DocSourceItem[] }>('GET', '/api/knowledge/sources'),
  upsertKnowledgeSource: (payload: {
    id?: string;
    name?: string;
    root_path: string;
    source_type: 'notes' | 'personal_dir';
    enabled?: boolean;
  }) =>
    request<{ ok: boolean; source: DocSourceItem }>('POST', '/api/knowledge/sources', payload),
  deleteKnowledgeSource: (id: string) =>
    request<{ ok: boolean }>('DELETE', `/api/knowledge/sources?id=${encodeURIComponent(id)}`),
  reindexKnowledge: (id = '') =>
    request<{ ok: boolean; stats: IndexStatsItem[] }>('POST', '/api/knowledge/reindex', { id }),
  searchKnowledge: (q: string, sourceType = '', limit = 20) => {
    const params = new URLSearchParams();
    params.set('q', q);
    if (sourceType && sourceType !== 'all') params.set('source_type', sourceType);
    params.set('limit', String(limit));
    return request<{ hits: DocSearchHitItem[] }>('GET', `/api/knowledge/search?${params.toString()}`);
  },
  getRagStatus: () => request<RAGStatus>('GET', '/api/rag/status'),
  setRagDir: (dir: string) =>
    request<RAGStatus>('POST', '/api/rag/dir', { dir }),
  // Incremental RAG
  addRagDocument: (payload: { source?: string; content?: string; path?: string }) =>
    request<{ ok: boolean; source: string; chunks: number; rag: RAGStatus }>('POST', '/api/rag/document', payload),
  removeRagDocument: (source: string) =>
    request<{ ok: boolean; source: string; rag: RAGStatus }>('DELETE', `/api/rag/document?source=${encodeURIComponent(source)}`),
};
