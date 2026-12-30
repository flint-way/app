import { useCallback, useEffect, useState } from 'react';
import {
  BookMarked,
  FolderOpen,
  FolderPlus,
  RefreshCw,
  Search,
  Send,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import type { DocSearchHitItem, DocSourceItem } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

function formatScanTime(ts: number): string {
  if (!ts) return '尚未扫描';
  const d = new Date(ts * 1000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function LocalKnowledgeSection() {
  const { setActiveView, insertIntoComposer } = useUIStore();
  const { caps, callNative } = useWorkbenchStore();

  const [sources, setSources] = useState<DocSourceItem[]>([]);
  const [newPath, setNewPath] = useState('');
  const [newName, setNewName] = useState('');
  const [newType, setNewType] = useState<'notes' | 'personal_dir'>('notes');
  const [indexingId, setIndexingId] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);

  const [query, setQuery] = useState('');
  const [hits, setHits] = useState<DocSearchHitItem[]>([]);
  const [searching, setSearching] = useState(false);

  const loadSources = useCallback(async () => {
    try {
      const res = await api.listKnowledgeSources();
      setSources(res.sources || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void loadSources();
  }, [loadSources]);

  const handlePickDir = async () => {
    if (!caps.hostBridge) return;
    const res = await callNative('workspace.pick');
    if (res?.ok && typeof res.path === 'string' && res.path) {
      setNewPath(res.path);
      if (!newName.trim()) {
        const parts = res.path.replace(/[\\/]+$/, '').split(/[\\/]/);
        setNewName(parts[parts.length - 1] || '');
      }
    }
  };

  const handleAddSource = async () => {
    const p = newPath.trim();
    if (!p) {
      toast.warning('请输入或选择本地目录路径');
      return;
    }
    try {
      const res = await api.upsertKnowledgeSource({
        root_path: p,
        name: newName.trim() || undefined,
        source_type: newType,
        enabled: true,
      });
      setNewPath('');
      setNewName('');
      toast.success('已添加知识源，正在后台增量索引…');
      await loadSources();
      if (res.source?.id) {
        window.setTimeout(() => void loadSources(), 1500);
      }
    } catch (e) {
      toast.error('添加失败: ' + (e as Error).message);
    }
  };

  const handleReindex = async (id: string) => {
    setIndexingId(id);
    try {
      const res = await api.reindexKnowledge(id);
      const st = res.stats?.[0];
      toast.success(
        st
          ? `索引完成：扫描 ${st.scanned}，更新 ${st.indexed}，跳过 ${st.skipped}`
          : '索引完成'
      );
      await loadSources();
    } catch (e) {
      toast.error('索引失败: ' + (e as Error).message);
    } finally {
      setIndexingId(null);
    }
  };

  const handleDeleteSource = async (id: string) => {
    try {
      await api.deleteKnowledgeSource(id);
      toast.success('已移除知识源及其索引');
      await loadSources();
    } catch (e) {
      toast.error('移除失败: ' + (e as Error).message);
    }
  };

  const handleSearch = async () => {
    const q = query.trim();
    if (!q) {
      setHits([]);
      return;
    }
    setSearching(true);
    try {
      const res = await api.searchKnowledge(q, '', 20);
      setHits(res.hits || []);
    } catch (e) {
      toast.error('检索失败: ' + (e as Error).message);
    } finally {
      setSearching(false);
    }
  };

  const handleAskWithHit = (hit: DocSearchHitItem) => {
    insertIntoComposer(`请结合本地文档 @${hit.path} 回答：`);
    setActiveView('chat');
  };

  return (
    <section className="space-y-4 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
      <PaneLoadError error={loadError} onRetry={() => void loadSources()} label="加载知识源失败" />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <BookMarked className="h-4 w-4 text-[var(--accent)]" />
          <div>
            <h2 className="text-sm font-semibold text-[var(--text-primary)]">
              本地多目录知识库与文档正文索引（FTS5）
            </h2>
            <p className="text-[11px] text-[var(--text-muted)]">
              零侵入按需绑定 Obsidian 笔记库或常用文档目录，支持 .md / .txt / .docx / .xlsx / .pptx / .pdf 正文检索
            </p>
          </div>
        </div>
        <Button variant="outline" size="sm" onClick={() => void handleReindex('')}>
          <RefreshCw className={cn('mr-1 h-3.5 w-3.5', indexingId === '' && 'animate-spin')} />
          全部增量索引
        </Button>
      </div>

      {/* Add Source */}
      <div className="flex flex-wrap items-center gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5">
        <Input
          value={newPath}
          onChange={(e) => setNewPath(e.target.value)}
          placeholder="输入本地目录路径（如 D:\Notes\Obsidian）"
          className="min-w-[220px] flex-1 text-xs"
        />
        {caps.hostBridge && (
          <Button variant="outline" size="sm" onClick={() => void handlePickDir()}>
            <FolderOpen className="mr-1 h-3.5 w-3.5" /> 选择目录
          </Button>
        )}
        <Input
          value={newName}
          onChange={(e) => setNewName(e.target.value)}
          placeholder="别名（可选）"
          className="w-32 text-xs"
        />
        <select
          value={newType}
          onChange={(e) => setNewType(e.target.value as 'notes' | 'personal_dir')}
          className="h-8 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 text-xs text-[var(--text-primary)] outline-none"
        >
          <option value="notes">笔记库 (支持写入)</option>
          <option value="personal_dir">个人文档目录</option>
        </select>
        <Button size="sm" onClick={() => void handleAddSource()}>
          <FolderPlus className="mr-1 h-3.5 w-3.5" /> 添加并索引
        </Button>
      </div>

      {/* Sources List */}
      {sources.length === 0 ? (
        <div className="rounded-lg border border-dashed border-[var(--border-subtle)] p-4 text-center text-xs text-[var(--text-muted)]">
          尚未添加任何本地知识目录
        </div>
      ) : (
        <div className="space-y-1.5">
          {sources.map((src) => (
            <div
              key={src.id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="font-medium text-[var(--text-primary)]">{src.name}</span>
                  <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
                    {src.source_type === 'notes' ? '笔记库' : '个人目录'}
                  </span>
                  <span className="text-[11px] text-[var(--text-muted)]">
                    最近扫描：{formatScanTime(src.last_scan)}
                  </span>
                </div>
                <div className="truncate font-mono text-[11px] text-[var(--text-muted)]">
                  {src.root_path}
                </div>
              </div>
              <div className="flex items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => void handleReindex(src.id)}
                  disabled={indexingId === src.id}
                >
                  <RefreshCw
                    className={cn('mr-1 h-3.5 w-3.5', indexingId === src.id && 'animate-spin')}
                  />
                  索引
                </Button>
                <button
                  type="button"
                  onClick={() => void handleDeleteSource(src.id)}
                  title="移除知识源"
                  className="rounded p-1.5 text-[var(--text-muted)] hover:bg-[var(--danger)]/10 hover:text-[var(--danger)] cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Search Docs */}
      <div className="space-y-2 border-t border-[var(--border-subtle)] pt-3">
        <div className="flex items-center gap-2">
          <div className="relative flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--text-muted)]" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void handleSearch();
              }}
              placeholder="全文检索已索引的本地文档与笔记内容…"
              className="pl-8 text-xs"
            />
          </div>
          <Button size="sm" onClick={() => void handleSearch()} disabled={searching}>
            {searching ? '检索中…' : '全文检索'}
          </Button>
        </div>

        {hits.length > 0 && (
          <div className="space-y-1.5 pt-1">
            {hits.map((h) => (
              <div
                key={h.path}
                className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 text-xs"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="truncate font-medium text-[var(--text-primary)]">
                      {h.file_name}
                    </span>
                    <span className="shrink-0 rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-muted)]">
                      {h.ext}
                    </span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {caps.desktopShell && (
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => void callNative('shell.reveal', { path: h.path })}
                      >
                        定位文件
                      </Button>
                    )}
                    <Button variant="ghost" size="sm" onClick={() => handleAskWithHit(h)}>
                      <Send className="mr-1 h-3 w-3" /> 发给助理
                    </Button>
                  </div>
                </div>
                <div className="mt-1 truncate font-mono text-[10px] text-[var(--text-muted)]">
                  {h.path}
                </div>
                {h.snippet && (
                  <p className="mt-1.5 line-clamp-2 text-[11px] text-[var(--text-secondary)]">
                    {h.snippet}
                  </p>
                )}
              </div>
            ))}
          </div>
        )}
      </div>
    </section>
  );
}
