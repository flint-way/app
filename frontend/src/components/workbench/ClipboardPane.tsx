import { useCallback, useEffect, useState } from 'react';
import {
  Check,
  Copy,
  Pause,
  Pin,
  PinOff,
  Play,
  RefreshCw,
  Search,
  Send,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import type { ClipboardDBItem } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';

const KIND_FILTERS: Array<{ id: string; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'pinned', label: '已置顶' },
  { id: 'url', label: '链接' },
  { id: 'code', label: '代码' },
  { id: 'error', label: '报错' },
  { id: 'json', label: 'JSON' },
  { id: 'text', label: '文本' },
];

const KIND_LABEL: Record<string, string> = {
  url: '链接',
  code: '代码',
  error: '报错',
  json: 'JSON',
  english: '英文',
  text: '文本',
};

function formatUnixTime(ts: number): string {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function ClipboardPane() {
  const { setActiveView, insertIntoComposer } = useUIStore();
  const { callNative, caps } = useWorkbenchStore();

  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState('all');
  const [items, setItems] = useState<ClipboardDBItem[]>([]);
  const [watcherEnabled, setWatcherEnabled] = useState(true);
  const [loading, setLoading] = useState(false);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);

  const loadItems = useCallback(async () => {
    setLoading(true);
    try {
      const pinnedOnly = filter === 'pinned';
      const kind = pinnedOnly || filter === 'all' ? '' : filter;
      const [res, state] = await Promise.all([
        api.searchClipboard(query.trim(), kind, pinnedOnly, 60),
        api.getClipboardState(),
      ]);
      setItems(res.items || []);
      if (state && typeof state.enabled === 'boolean') {
        setWatcherEnabled(state.enabled);
      }
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    } finally {
      setLoading(false);
    }
  }, [query, filter]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadItems();
    }, 150);
    return () => window.clearTimeout(timer);
  }, [loadItems]);

  const handleToggleWatcher = async () => {
    try {
      const res = await api.toggleClipboardWatcher(!watcherEnabled);
      setWatcherEnabled(res.enabled);
      toast.success(res.enabled ? '已开启剪贴板监听' : '已暂停剪贴板监听');
    } catch (e) {
      toast.error('切换失败: ' + (e as Error).message);
    }
  };

  const handleCopy = async (item: ClipboardDBItem) => {
    try {
      if (caps.hostBridge) {
        await callNative('clipboard.write', { text: item.content });
      } else {
        await navigator.clipboard.writeText(item.content);
      }
      setCopiedId(item.id);
      window.setTimeout(() => setCopiedId((prev) => (prev === item.id ? null : prev)), 1500);
      toast.success('已复制到系统剪贴板');
    } catch (e) {
      toast.error('复制失败: ' + (e as Error).message);
    }
  };

  const handlePin = async (item: ClipboardDBItem) => {
    try {
      await api.pinClipboard(item.id, !item.pinned);
      await loadItems();
    } catch (e) {
      toast.error('操作失败: ' + (e as Error).message);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api.deleteClipboard(id);
      setItems((prev) => prev.filter((x) => x.id !== id));
    } catch (e) {
      toast.error('删除失败: ' + (e as Error).message);
    }
  };

  const handleClear = async () => {
    try {
      await api.clearClipboard(true);
      toast.success('已清空未置顶剪贴板记录');
      await loadItems();
    } catch (e) {
      toast.error('清空失败: ' + (e as Error).message);
    }
  };

  const handleSendToChat = (item: ClipboardDBItem) => {
    insertIntoComposer(item.content);
    setActiveView('chat');
  };

  return (
    <div className="space-y-4">
      <PaneLoadError error={loadError} onRetry={() => void loadItems()} label="加载剪贴板历史失败" />
      {/* Search & Controls */}
      <div className="flex flex-wrap items-center gap-2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-3">
        <div className="relative min-w-[220px] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--text-muted)]" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索历史剪贴板（支持中文、代码、链接、报错）…"
            className="pl-8 text-xs"
          />
        </div>
        <Button variant="outline" size="sm" onClick={() => void handleToggleWatcher()}>
          {watcherEnabled ? (
            <>
              <Pause className="mr-1 h-3.5 w-3.5" /> 暂停监听
            </>
          ) : (
            <>
              <Play className="mr-1 h-3.5 w-3.5" /> 恢复监听
            </>
          )}
        </Button>
        <Button variant="outline" size="sm" onClick={() => void loadItems()} disabled={loading}>
          <RefreshCw className={cn('mr-1 h-3.5 w-3.5', loading && 'animate-spin')} /> 刷新
        </Button>
        <Button variant="ghost" size="sm" onClick={() => void handleClear()}>
          <Trash2 className="mr-1 h-3.5 w-3.5" /> 清空非置顶
        </Button>
      </div>

      {/* Filter Pills */}
      <div className="flex flex-wrap items-center gap-1.5">
        {KIND_FILTERS.map((f) => {
          const active = filter === f.id;
          return (
            <button
              key={f.id}
              type="button"
              onClick={() => setFilter(f.id)}
              className={cn(
                'rounded-full border px-3 py-1 text-xs transition-colors cursor-pointer',
                active
                  ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-surface)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
              )}
            >
              {f.label}
            </button>
          );
        })}
        <span className="ml-auto text-[11px] text-[var(--text-muted)]">
          共 {items.length} 条 · 全局热键 Alt+Shift+V
        </span>
      </div>

      {/* List */}
      {items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-[var(--border-subtle)] bg-[var(--bg-surface)] p-10 text-center text-xs text-[var(--text-muted)]">
          {query ? '未找到匹配的剪贴板历史' : '暂无剪贴板记录，复制内容后将自动本地入库（已过滤密钥与密码管理器）'}
        </div>
      ) : (
        <div className="space-y-2">
          {items.map((item) => (
            <div
              key={item.id}
              className={cn(
                'group rounded-xl border bg-[var(--bg-surface)] p-3 transition-colors',
                item.pinned
                  ? 'border-[var(--accent)]/40'
                  : 'border-[var(--border-subtle)] hover:border-[var(--border-strong)]'
              )}
            >
              <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                <div className="flex items-center gap-1.5">
                  <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-medium text-[var(--text-secondary)]">
                    {KIND_LABEL[item.kind] || item.kind}
                  </span>
                  {item.source_app && (
                    <span className="rounded bg-[var(--bg-base)] px-1.5 py-0.5 font-mono text-[10px]">
                      {item.source_app}
                    </span>
                  )}
                  {item.pinned && (
                    <span className="inline-flex items-center gap-0.5 text-[var(--accent)]">
                      <Pin className="h-3 w-3" /> 已置顶
                    </span>
                  )}
                  <span>{formatUnixTime(item.used_at)}</span>
                </div>

                <div className="flex items-center gap-1">
                  <Button variant="ghost" size="sm" onClick={() => void handleCopy(item)}>
                    {copiedId === item.id ? (
                      <Check className="mr-1 h-3.5 w-3.5 text-[var(--success)]" />
                    ) : (
                      <Copy className="mr-1 h-3.5 w-3.5" />
                    )}
                    复制
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => handleSendToChat(item)}>
                    <Send className="mr-1 h-3.5 w-3.5" /> 发给助理
                  </Button>
                  <button
                    type="button"
                    onClick={() => void handlePin(item)}
                    title={item.pinned ? '取消置顶' : '置顶'}
                    className="rounded p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    {item.pinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDelete(item.id)}
                    title="删除"
                    className="rounded p-1.5 text-[var(--text-muted)] hover:bg-[var(--danger)]/10 hover:text-[var(--danger)] cursor-pointer"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>

              <pre className="mt-2 max-h-32 overflow-auto whitespace-pre-wrap break-all rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 font-mono text-xs text-[var(--text-primary)]">
                {item.content}
              </pre>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
