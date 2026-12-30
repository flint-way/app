import React, { useCallback, useEffect, useState } from 'react';
import {
  Database,
  Laptop,
  Plus,
  RefreshCw,
  Square,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import type {
  BackgroundTask,
  CacheStats,
  ExperienceItem,
  ModelHealthItem,
} from '@/lib/types';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

/** 设置页复用的观测/知识区块（原一级视图内容，入口已收进设置）。 */

export function BackgroundTasksSection() {
  const [tasks, setTasks] = useState<BackgroundTask[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listTasks();
      setTasks(res.tasks || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const kill = async (id: string) => {
    try {
      await api.killTask(id);
      toast.success(`已终止任务 ${id}`);
      await load();
    } catch (e) {
      toast.error(`终止失败：${(e as Error).message}`);
    }
  };

  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
      <div className="flex items-center justify-between">
        <div className="text-xs font-semibold text-[var(--text-primary)]">后台运行进程 (Tasks)</div>
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <RefreshCw className={cn('h-3 w-3', loading && 'animate-spin')} />
          刷新
        </button>
      </div>
      <PaneLoadError error={loadError} onRetry={() => void load()} label="加载后台任务失败" />
      {tasks.length === 0 && !loadError ? (
        <div className="py-4 text-center text-xs text-[var(--text-muted)]">当前无后台进程任务</div>
      ) : (
        <div className="space-y-2">
          {tasks.map((t) => (
            <div
              key={t.id}
              className="flex items-center justify-between gap-3 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2"
            >
              <div className="min-w-0">
                <div className="truncate font-mono text-xs font-medium text-[var(--text-primary)]">
                  {t.command || t.id}
                </div>
                <div className="mt-0.5 flex items-center gap-2 text-[11px] text-[var(--text-muted)]">
                  <span>ID: {t.id}</span>
                  <span>状态: {t.status || 'unknown'}</span>
                </div>
              </div>
              {t.status === 'running' && (
                <button
                  type="button"
                  onClick={() => void kill(t.id)}
                  className="inline-flex shrink-0 items-center gap-1 rounded-md border border-[var(--danger)]/40 bg-[var(--danger)]/10 px-2 py-1 text-[11px] text-[var(--danger)] hover:bg-[var(--danger)]/20 cursor-pointer"
                >
                  <Square className="h-3 w-3" />
                  终止
                </button>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

export function ExperiencesSection() {
  const [items, setItems] = useState<ExperienceItem[]>([]);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [title, setTitle] = useState('');
  const [content, setContent] = useState('');
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listExperiences();
      setItems(res.experiences || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim() || !content.trim()) {
      toast.error('请填写经验标题与内容');
      return;
    }
    try {
      await api.addExperience({ title: title.trim(), content: content.trim() });
      setTitle('');
      setContent('');
      toast.success('已写入跨会话经验库');
      await load();
    } catch (err) {
      toast.error(`添加失败：${(err as Error).message}`);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api.deleteExperience(id);
      toast.success('已删除经验条目');
      await load();
    } catch (err) {
      toast.error(`删除失败：${(err as Error).message}`);
    }
  };

  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
      <div className="flex items-center justify-between">
        <div className="text-xs font-semibold text-[var(--text-primary)]">跨会话避坑经验库 (Experiences)</div>
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <RefreshCw className={cn('h-3 w-3', loading && 'animate-spin')} />
          刷新
        </button>
      </div>
      <PaneLoadError error={loadError} onRetry={() => void load()} label="加载经验库失败" />

      <form onSubmit={(e) => void handleAdd(e)} className="grid gap-2 sm:grid-cols-[1fr_2fr_auto]">
        <input
          type="text"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          placeholder="经验标题（如：Windows PowerShell 语法）"
          className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
        />
        <input
          type="text"
          value={content}
          onChange={(e) => setContent(e.target.value)}
          placeholder="具体经验内容，后续对话将按相关性自动召回注入..."
          className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
        />
        <button
          type="submit"
          className="inline-flex items-center justify-center gap-1 rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)] cursor-pointer"
        >
          <Plus className="h-3.5 w-3.5" />
          记录经验
        </button>
      </form>

      {items.length === 0 ? (
        <div className="py-4 text-center text-xs text-[var(--text-muted)]">暂无经验记录</div>
      ) : (
        <div className="max-h-72 space-y-2 overflow-y-auto">
          {items.map((exp) => (
            <div
              key={exp.id}
              className="flex items-start justify-between gap-3 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3"
            >
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <span className="text-xs font-medium text-[var(--text-primary)]">
                    {exp.title || exp.id}
                  </span>
                  {exp.scope && (
                    <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                      {exp.scope}
                    </span>
                  )}
                </div>
                <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
                  {exp.content || exp.lesson || ''}
                </p>
              </div>
              <button
                type="button"
                onClick={() => void handleDelete(exp.id)}
                title="删除"
                className="shrink-0 rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--danger)] cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

export function ModelHealthSection() {
  const [health, setHealth] = useState<ModelHealthItem[]>([]);
  const [loadError, setLoadError] = useState<unknown>(null);

  const load = useCallback(async () => {
    try {
      const res = await api.getModelHealth();
      setHealth(res.models || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  if (health.length === 0 && !loadError) return null;
  if (loadError) {
    return (
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
        <PaneLoadError error={loadError} onRetry={() => void load()} label="加载模型健康状态失败" />
      </section>
    );
  }

  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-2.5">
      <div className="flex items-center justify-between">
        <span className="text-xs font-semibold text-[var(--text-primary)]">模型路由健康状态</span>
        <button
          type="button"
          onClick={() => void load()}
          className="text-[11px] text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          刷新
        </button>
      </div>
      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        {health.map((m) => {
          const ok = m.healthy !== false && m.status !== 'cooldown';
          return (
            <div
              key={m.model}
              className="flex items-center justify-between rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
            >
              <span className="truncate font-mono text-[var(--text-primary)]">{m.model}</span>
              <span
                className={cn(
                  'shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium',
                  ok
                    ? 'bg-[var(--success)]/15 text-[var(--success)]'
                    : 'bg-[var(--danger)]/15 text-[var(--danger)]'
                )}
              >
                {ok ? '健康' : m.status || '冷却中'}
              </span>
            </div>
          );
        })}
      </div>
    </section>
  );
}

export function CacheStatsSection() {
  const [stats, setStats] = useState<CacheStats | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);

  const load = useCallback(async () => {
    try {
      const res = await api.getCacheStats();
      setStats(res);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleClear = async () => {
    try {
      const res = await api.clearCache();
      setStats(res);
      toast.success('已清空只读工具缓存');
    } catch (e) {
      toast.error(`清空失败：${(e as Error).message}`);
    }
  };

  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
      <PaneLoadError error={loadError} onRetry={() => void load()} label="加载缓存统计失败（下方 0 不代表无缓存）" />
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <Database className="h-4 w-4 text-[var(--accent)]" />
          <div>
            <div className="text-xs font-semibold text-[var(--text-primary)]">L0 只读工具缓存</div>
            <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
              条目数：{stats?.entries ?? stats?.size ?? 0} · 命中：{stats?.hits ?? 0} · 未命中：{stats?.misses ?? 0}
            </div>
          </div>
        </div>
        <button
          type="button"
          onClick={() => void handleClear()}
          className="inline-flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2.5 py-1.5 text-xs text-[var(--text-secondary)] hover:text-[var(--danger)] cursor-pointer"
        >
          <Trash2 className="h-3.5 w-3.5" />
          清空缓存
        </button>
      </div>
    </section>
  );
}

export function PlatformCapabilitiesCard() {
  const { platformMode, hostAvailable, caps } = useWorkbenchStore();

  const items = [
    { label: '访问本机文件', sub: 'Unrestricted FS', enabled: caps.unrestrictedFS },
    { label: '运行本机命令', sub: 'Allow Shell', enabled: caps.allowShell },
    { label: '内嵌终端', sub: 'Desktop Terminal', enabled: caps.desktopShell },
    { label: '窗口置顶与多开', sub: 'Native Window', enabled: caps.nativeWindow },
    { label: '系统桥接（截图等）', sub: 'Host Bridge', enabled: caps.hostBridge },
    { label: '原生文件选择与剪贴板', sub: 'Native OS', enabled: caps.nativeFiles },
  ];

  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <Laptop className="h-4 w-4 shrink-0 text-[var(--accent)]" />
          <span className="truncate whitespace-nowrap text-xs font-semibold text-[var(--text-primary)]">
            这台设备上助理能用的能力（{platformMode === 'desktop' ? '桌面版' : '网页版'}）
          </span>
        </div>
        <span className="shrink-0 whitespace-nowrap rounded-full border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-0.5 text-[11px] text-[var(--text-secondary)]">
          桌面桥接：{hostAvailable ? '已连接' : '未连接（网页沙箱）'}
          <span className="ml-1 text-[9px] text-[var(--text-muted)]">Native Bridge</span>
        </span>
      </div>
      <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {items.map((cap) => (
          <div
            key={cap.label}
            className="flex min-w-0 items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
          >
            <span className="min-w-0">
              <span className="block truncate whitespace-nowrap text-[var(--text-secondary)]">{cap.label}</span>
              <span className="block truncate text-[9px] text-[var(--text-muted)]">{cap.sub}</span>
            </span>
            <span
              className={cn(
                'shrink-0 whitespace-nowrap rounded px-1.5 py-0.5 text-[10px] font-medium',
                cap.enabled
                  ? 'bg-[var(--success)]/15 text-[var(--success)]'
                  : 'bg-[var(--bg-elevated)] text-[var(--text-muted)]'
              )}
            >
              {cap.enabled ? '已开启' : '受限'}
            </span>
          </div>
        ))}
      </div>
    </section>
  );
}

