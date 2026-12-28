import React, { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  ArrowLeft,
  Blocks,
  BookOpen,
  ClipboardList,
  Clock,
  Cpu,
  Database,
  FlaskConical,
  Laptop,
  ListChecks,
  Plus,
  RefreshCw,
  Settings,
  Shield,
  Sparkles,
  Square,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import type {
  ActiveView,
  BackgroundTask,
  CacheStats,
  ExperienceItem,
  ModelHealthItem,
} from '@/lib/types';
import { ToolsPane } from '@/components/workbench/ToolsPane';
import { ModelsPane } from '@/components/workbench/ModelsPane';
import { PermissionsPane } from '@/components/workbench/PermissionsPane';
import { MetricsPane } from '@/components/workbench/MetricsPane';
import { ConfigPane } from '@/components/workbench/ConfigPane';
import { ExtensionsPane } from '@/components/workbench/ExtensionsPane';
import { TasksPane } from '@/components/workbench/TasksPane';
import { SchedulesPane } from '@/components/workbench/SchedulesPane';
import { AutomationPane } from '@/components/workbench/AutomationPane';
import { SettingsPane } from '@/components/workbench/SettingsPane';
import { PersonalPane } from '@/components/workbench/PersonalPane';
import { PerceptionPane } from '@/components/workbench/PerceptionPane';
import { ClipboardPane } from '@/components/workbench/ClipboardPane';
import { LocalKnowledgeSection } from '@/components/workbench/LocalKnowledgeSection';
import { cn } from '@/lib/utils';

const VIEW_META: Record<
  Exclude<ActiveView, 'chat'>,
  { title: string; desc: string; icon: React.ReactNode }
> = {
  tasks: {
    title: '任务与后台进程中心',
    desc: '查看工具执行历史与后台长耗时进程状态，支持实时中止进程。',
    icon: <ListChecks className="h-4 w-4 text-[var(--accent)]" />,
  },
  personal: {
    title: '今日待办与个人记忆中枢',
    desc: '管理日常待办、定时提醒、个人画像与长期记忆（100% 本地隐私存储）。',
    icon: <Sparkles className="h-4 w-4 text-[var(--accent)]" />,
  },
  perception: {
    title: '感知与记忆',
    desc: '逐项授权感知（默认全关）：前台应用、剪贴板、屏幕理解、记忆沉淀与主动提议，黑名单与一键暂停保隐私。',
    icon: <Sparkles className="h-4 w-4 text-[var(--accent)]" />,
  },
  clipboard: {
    title: '本地剪贴板历史库',
    desc: '全文检索历史复制内容（支持中文、代码、链接与报错），一键回填或发给助理。',
    icon: <ClipboardList className="h-4 w-4 text-[var(--accent)]" />,
  },
  schedules: {
    title: '本地定时任务与自动化',
    desc: '配置本地 Cron 周期任务与自动通知，按计划执行日常总结与巡检。',
    icon: <Clock className="h-4 w-4 text-[var(--accent)]" />,
  },
  knowledge: {
    title: '知识库、跨会话经验与提示词',
    desc: '管理本地 RAG 知识目录、跨会话避坑经验库以及 System Prompt。',
    icon: <BookOpen className="h-4 w-4 text-[var(--accent)]" />,
  },
  extensions: {
    title: '工具、MCP 与技能扩展中心',
    desc: '查看已注册工具、MCP 服务状态与渐进式 Skills 扩展。',
    icon: <Blocks className="h-4 w-4 text-[var(--accent)]" />,
  },
  models: {
    title: '模型与路由中心',
    desc: '管理多模型端点分组、远端模型拉取同步、持久化配置与健康探测状态。',
    icon: <Cpu className="h-4 w-4 text-[var(--accent)]" />,
  },
  security: {
    title: '安全、权限与预演沙箱',
    desc: '配置四级风控模式（readonly / ask / fast / auto）、会话白名单与审批记录。',
    icon: <Shield className="h-4 w-4 text-[var(--accent)]" />,
  },
  metrics: {
    title: '可观测指标与只读缓存',
    desc: '监控请求延迟、Token 与 Prompt Cache 命中率，以及 L0 工具缓存管理。',
    icon: <Activity className="h-4 w-4 text-[var(--accent)]" />,
  },
  settings: {
    title: '系统设置与端能力矩阵',
    desc: '管理外观偏好，并查看当前 Web / Desktop 宿主运行边界与差异化能力。',
    icon: <Settings className="h-4 w-4 text-[var(--accent)]" />,
  },
};

function BackgroundTasksSection() {
  const [tasks, setTasks] = useState<BackgroundTask[]>([]);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listTasks();
      setTasks(res.tasks || []);
    } catch {
      setTasks([]);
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
      {tasks.length === 0 ? (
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

function ExperiencesSection() {
  const [items, setItems] = useState<ExperienceItem[]>([]);
  const [title, setTitle] = useState('');
  const [content, setContent] = useState('');
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listExperiences();
      setItems(res.experiences || []);
    } catch {
      setItems([]);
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

function ModelHealthSection() {
  const [health, setHealth] = useState<ModelHealthItem[]>([]);

  const load = useCallback(async () => {
    try {
      const res = await api.getModelHealth();
      setHealth(res.models || []);
    } catch {
      setHealth([]);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  if (health.length === 0) return null;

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

function CacheStatsSection() {
  const [stats, setStats] = useState<CacheStats | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await api.getCacheStats();
      setStats(res);
    } catch {
      setStats(null);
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
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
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

function PlatformCapabilitiesCard() {
  const { platformMode, hostAvailable, caps } = useWorkbenchStore();

  const items = [
    { label: '本地全盘访问 (Unrestricted FS)', enabled: caps.unrestrictedFS },
    { label: '本机 Shell 执行 (Allow Shell)', enabled: caps.allowShell },
    { label: '桌面内嵌终端 (Desktop Terminal)', enabled: caps.desktopShell },
    { label: '原生窗口置顶与多开 (Native Window)', enabled: caps.nativeWindow },
    { label: '宿主系统桥接 (Host Bridge)', enabled: caps.hostBridge },
    { label: '本地文件选择器与剪贴板 (Native OS)', enabled: caps.nativeFiles },
  ];

  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <Laptop className="h-4 w-4 text-[var(--accent)]" />
          <span className="text-xs font-semibold text-[var(--text-primary)]">
            当前运行端与能力协商矩阵 ({platformMode.toUpperCase()})
          </span>
        </div>
        <span className="rounded-full border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-0.5 text-[11px] text-[var(--text-secondary)]">
          Native Bridge: {hostAvailable ? '已连接' : 'Web 沙箱模式'}
        </span>
      </div>
      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        {items.map((cap) => (
          <div
            key={cap.label}
            className="flex items-center justify-between rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
          >
            <span className="text-[var(--text-secondary)]">{cap.label}</span>
            <span
              className={cn(
                'rounded px-1.5 py-0.5 text-[10px] font-medium',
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

export function MainViewHost() {
  const { activeView, setActiveView, openWorkbenchTab } = useUIStore();

  if (activeView === 'chat') return null;

  const meta = VIEW_META[activeView];

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-hidden bg-[var(--bg-base)]">
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-5">
        <div className="flex min-w-0 items-center gap-2.5">
          {meta.icon}
          <div className="min-w-0">
            <h1 className="truncate text-sm font-semibold text-[var(--text-primary)]">{meta.title}</h1>
            <p className="truncate text-[11px] text-[var(--text-muted)]">{meta.desc}</p>
          </div>
        </div>
        <button
          type="button"
          onClick={() => setActiveView('chat')}
          className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-3 py-1.5 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:text-[var(--text-primary)] cursor-pointer"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          返回对话
        </button>
      </header>

      <div className="flex-1 overflow-y-auto p-6">
        <div className="mx-auto max-w-5xl space-y-5">
          {activeView === 'tasks' && (
            <>
              <BackgroundTasksSection />
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <TasksPane />
              </div>
            </>
          )}

          {activeView === 'personal' && <PersonalPane />}

          {activeView === 'perception' && <PerceptionPane />}

          {activeView === 'clipboard' && <ClipboardPane />}

          {activeView === 'schedules' && (
            <>
              <AutomationPane />
              <SchedulesPane />
            </>
          )}

          {activeView === 'knowledge' && (
            <>
              <LocalKnowledgeSection />
              <ExperiencesSection />
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <ConfigPane />
              </div>
            </>
          )}

          {activeView === 'extensions' && (
            <div className="grid gap-5 lg:grid-cols-2">
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <ToolsPane />
              </div>
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <ExtensionsPane />
              </div>
            </div>
          )}

          {activeView === 'models' && (
            <>
              <ModelHealthSection />
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <ModelsPane />
              </div>
            </>
          )}

          {activeView === 'security' && (
            <>
              <div className="flex items-center justify-between rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-4 py-3">
                <div className="flex items-center gap-2 text-xs text-[var(--text-secondary)]">
                  <FlaskConical className="h-4 w-4 text-[var(--accent)]" />
                  需要预演暂存写操作或回退检查点？
                </div>
                <button
                  type="button"
                  onClick={() => openWorkbenchTab('timetravel')}
                  className="rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)] cursor-pointer"
                >
                  打开时间旅行 & 预演面板
                </button>
              </div>
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <PermissionsPane />
              </div>
            </>
          )}

          {activeView === 'metrics' && (
            <>
              <CacheStatsSection />
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <MetricsPane />
              </div>
            </>
          )}

          {activeView === 'settings' && (
            <>
              <PlatformCapabilitiesCard />
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
                <SettingsPane />
              </div>
            </>
          )}
        </div>
      </div>
    </main>
  );
}
