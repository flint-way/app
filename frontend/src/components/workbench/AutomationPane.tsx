import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Bot,
  CheckCircle2,
  ChevronDown,
  ClipboardPaste,
  Clock,
  FolderSearch,
  History,
  MessageSquare,
  Pause,
  Play,
  Power,
  RefreshCw,
  Rocket,
  Sparkles,
  Trash2,
  XCircle,
  Zap,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type { AutomationRecipe, AutomationRun, AutomationTask, NLParseResult } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Switch } from '@/components/ui/popover';
import { onWailsEvent } from '@/lib/wails';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import { RunGuard } from '@/lib/runGuard';
import { apiErrorText } from '@/lib/apiError';

/**
 * 自动化中枢（feat/automation）：一句话建定时任务（模型/规则解析明示）、
 * 配方一键启用、全部任务（定时/事件/配方/旧定时）暂停恢复删除立即运行、
 * 运行历史（摘要展开全文 / 跳对话）。结果投递走铃铛+桌宠+门控 toast。
 */

const SOURCE_LABEL: Record<string, string> = {
  nl: '一句话',
  recipe: '配方',
  manual: '手动',
  legacy: '旧定时',
};

const KIND_ICON: Record<string, React.ReactNode> = {
  schedule: <Clock className="h-3.5 w-3.5 text-[var(--accent)]" />,
  file: <FolderSearch className="h-3.5 w-3.5 text-[var(--accent)]" />,
  clipboard: <ClipboardPaste className="h-3.5 w-3.5 text-[var(--accent)]" />,
  app_start: <Rocket className="h-3.5 w-3.5 text-[var(--accent)]" />,
};

const TRIGGER_LABEL: Record<string, string> = {
  schedule: '定时',
  manual: '手动',
  file: '文件变化',
  clipboard: '剪贴板',
  app_start: '应用启动',
};

function fmtTime(iso?: string): string {
  if (!iso || iso.startsWith('0001')) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export function AutomationPane() {
  const { setActiveView } = useUIStore();
  const { switchSession } = useWorkbenchStore();
  const [tasks, setTasks] = useState<AutomationTask[]>([]);
  const [recipes, setRecipes] = useState<AutomationRecipe[]>([]);
  const [runs, setRuns] = useState<AutomationRun[]>([]);
  const [modelConfigured, setModelConfigured] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [runningIds, setRunningIds] = useState<Set<string>>(new Set());
  const runGuardRef = useRef(new RunGuard());
  const [expandedRun, setExpandedRun] = useState<string>('');
  const [editingId, setEditingId] = useState<string>('');
  const [editPrompt, setEditPrompt] = useState('');

  // 一句话建任务
  const [nlText, setNlText] = useState('');
  const [parsed, setParsed] = useState<NLParseResult | null>(null);
  const [parsing, setParsing] = useState(false);
  const [editName, setEditName] = useState('');
  const [editSchedule, setEditSchedule] = useState('');
  const [editNLPrompt, setEditNLPrompt] = useState('');

  // 事件任务快速创建
  const [eventKind, setEventKind] = useState<'file' | 'clipboard' | 'app_start'>('file');
  const [watchDir, setWatchDir] = useState('~/Downloads');
  const [clipKinds, setClipKinds] = useState('url,code');
  const [eventPrompt, setEventPrompt] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [t, r] = await Promise.all([api.listAutomationTasks(), api.listAutomationRuns()]);
      setTasks(t.tasks || []);
      setRecipes(t.recipes || []);
      setModelConfigured(!!t.model_configured);
      setRuns(r.runs || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e); // 显式错误态+重试，不伪装成「还没有任务」
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
    const off = onWailsEvent('automation:update', () => void load());
    return off;
  }, [load]);

  const handleParse = async () => {
    if (!nlText.trim()) return;
    setParsing(true);
    try {
      const res = await api.parseAutomationNL(nlText.trim());
      setParsed(res.parsed);
      setEditName(res.parsed.name);
      setEditSchedule(res.parsed.schedule || '');
      setEditNLPrompt(res.parsed.prompt);
    } catch (e) {
      toast.error('解析失败: ' + (e as Error).message);
    } finally {
      setParsing(false);
    }
  };

  const handleCreateNL = async () => {
    if (!parsed) return;
    try {
      await api.createAutomationTaskNL({
        text: nlText.trim(),
        name: editName.trim() || undefined,
        schedule: parsed.once_at ? undefined : editSchedule.trim() || undefined,
        once_at: parsed.once_at,
        prompt: editNLPrompt.trim() || undefined,
      });
      toast.success('自动化任务已创建，到点自动执行');
      setNlText('');
      setParsed(null);
      await load();
    } catch (e) {
      toast.error('创建失败: ' + (e as Error).message);
    }
  };

  const handleEnableRecipe = async (recipe: AutomationRecipe) => {
    try {
      const res = await api.enableAutomationRecipe(recipe.id);
      toast.success(res.existing ? `「${recipe.name}」已在任务列表中` : `配方「${recipe.name}」已启用`);
      await load();
    } catch (e) {
      toast.error('启用失败: ' + (e as Error).message);
    }
  };

  const handleCreateEvent = async () => {
    if (!eventPrompt.trim()) {
      toast.warning('请填写触发后要做的事');
      return;
    }
    try {
      await api.upsertAutomationTask({
        kind: eventKind,
        prompt: eventPrompt.trim(),
        enabled: true,
        watch_dir: eventKind === 'file' ? watchDir.trim() : undefined,
        clipboard_kinds:
          eventKind === 'clipboard'
            ? clipKinds.split(',').map((s) => s.trim()).filter(Boolean)
            : undefined,
      });
      toast.success('事件任务已创建（免打扰时段自动跳过）');
      setEventPrompt('');
      await load();
    } catch (e) {
      toast.error('创建失败: ' + (e as Error).message);
    }
  };

  const handleToggle = async (task: AutomationTask, enabled: boolean) => {
    try {
      if (task.legacy) await api.toggleSchedule(task.id, enabled);
      else await api.toggleAutomationTask(task.id, enabled);
      await load();
    } catch (e) {
      toast.error('切换失败: ' + (e as Error).message);
    }
  };

  const handleRun = async (task: AutomationTask) => {
    // 防重复点击/并发触发：同任务在途直接拒绝（后端 409 兜底）。
    if (!runGuardRef.current.tryAcquire(task.id)) {
      toast.info('该任务正在运行中，请等本轮结束');
      return;
    }
    setRunningIds((prev) => new Set(prev).add(task.id));
    try {
      if (task.legacy) await api.runScheduleNow(task.id);
      else await api.runAutomationTask(task.id);
      toast.success('已立即运行，完成后进铃铛与对话流');
      window.setTimeout(() => void load(), 1500);
    } catch (e) {
      toast.error('运行失败: ' + apiErrorText(e));
    } finally {
      runGuardRef.current.release(task.id);
      setRunningIds((prev) => {
        const next = new Set(prev);
        next.delete(task.id);
        return next;
      });
    }
  };

  const handleDelete = async (task: AutomationTask) => {
    try {
      if (task.legacy) await api.deleteSchedule(task.id);
      else await api.deleteAutomationTask(task.id);
      toast.success('已删除任务');
      await load();
    } catch (e) {
      toast.error('删除失败: ' + (e as Error).message);
    }
  };

  const handleSavePrompt = async (task: AutomationTask) => {
    try {
      await api.upsertAutomationTask({ ...task, prompt: editPrompt.trim() });
      toast.success('已保存');
      setEditingId('');
      await load();
    } catch (e) {
      toast.error('保存失败: ' + (e as Error).message);
    }
  };

  const jumpToChat = (run: AutomationRun) => {
    setActiveView('chat');
    if (run.session_id) void switchSession(run.session_id);
  };

  return (
    <div className="space-y-5">
      <PaneLoadError error={loadError} onRetry={() => void load()} label="加载自动化任务失败" />
      {/* 一句话建任务 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div>
          <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
            <Sparkles className="h-3.5 w-3.5 text-[var(--accent)]" />
            一句话建自动化
            <span className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] font-normal text-[var(--text-muted)]">
              {modelConfigured ? '模型解析' : '未配置模型 · 规则解析'}
            </span>
          </div>
          <div className="text-[11px] text-[var(--text-muted)]">
            例：「每天9点总结GitHub动态」「每30分钟检查构建状态」「明天10点准备会议材料」。到点带记忆后台执行，结果进铃铛、桌宠与对话流。
          </div>
        </div>
        <div className="flex gap-2">
          <Input
            value={nlText}
            onChange={(e) => setNlText(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && void handleParse()}
            placeholder="每天9点总结GitHub动态"
            className="flex-1"
          />
          <Button size="sm" onClick={() => void handleParse()} disabled={parsing || !nlText.trim()}>
            {parsing ? '解析中…' : '解析'}
          </Button>
        </div>
        {parsed && (
          <div className="space-y-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-3">
            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--text-secondary)]">
              <Zap className="h-3 w-3 text-[var(--accent)]" />
              <span>{parsed.human}</span>
              <span className="rounded-md border border-[var(--border-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                {parsed.parse_source === 'model' ? '模型解析' : '规则解析（降级）'}
              </span>
              {parsed.parse_note && <span className="text-[var(--text-muted)]">{parsed.parse_note}</span>}
            </div>
            <div className="grid gap-2 sm:grid-cols-2">
              <Input value={editName} onChange={(e) => setEditName(e.target.value)} placeholder="任务名" />
              {parsed.once_at ? (
                <Input value={fmtTime(parsed.once_at)} disabled />
              ) : (
                <Input
                  value={editSchedule}
                  onChange={(e) => setEditSchedule(e.target.value)}
                  placeholder="cron / @every 30m"
                  className="font-mono"
                />
              )}
            </div>
            <Textarea rows={2} value={editNLPrompt} onChange={(e) => setEditNLPrompt(e.target.value)} />
            <div className="flex justify-end gap-2">
              <Button size="sm" variant="ghost" onClick={() => setParsed(null)}>
                取消
              </Button>
              <Button size="sm" onClick={() => void handleCreateNL()}>
                创建并启用
              </Button>
            </div>
          </div>
        )}
      </section>

      {/* 配方 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
          <Bot className="h-3.5 w-3.5 text-[var(--accent)]" />
          配方模板（一键启用，启用后可编辑）
        </div>
        <div className="grid gap-2 sm:grid-cols-2">
          {recipes.map((recipe) => (
            <div
              key={recipe.id}
              className="space-y-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-3"
            >
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-[var(--text-primary)]">{recipe.name}</span>
                <span className="text-[10px] text-[var(--text-muted)]">
                  {recipe.human}
                  {recipe.needs_model ? ' · 需模型' : ' · 无需模型'}
                </span>
              </div>
              <p className="text-[11px] leading-relaxed text-[var(--text-muted)]">{recipe.description}</p>
              <Button
                size="sm"
                variant={recipe.enabled_task_id ? 'ghost' : 'default'}
                onClick={() => void handleEnableRecipe(recipe)}
              >
                {recipe.enabled_task_id ? '已启用' : '一键启用'}
              </Button>
            </div>
          ))}
        </div>
      </section>

      {/* 事件任务 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="text-xs font-semibold text-[var(--text-primary)]">事件触发</div>
        <div className="flex flex-wrap gap-1.5">
          {(
            [
              ['file', '文件变化'],
              ['clipboard', '剪贴板变化'],
              ['app_start', '应用启动'],
            ] as const
          ).map(([kind, label]) => (
            <button
              key={kind}
              type="button"
              onClick={() => setEventKind(kind)}
              className={cn(
                'rounded-md border px-2 py-1 text-[11px] cursor-pointer',
                eventKind === kind
                  ? 'border-[var(--accent)] text-[var(--accent)]'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)]'
              )}
            >
              {label}
            </button>
          ))}
        </div>
        {eventKind === 'file' && (
          <Input value={watchDir} onChange={(e) => setWatchDir(e.target.value)} placeholder="监听目录，如 ~/Downloads（变化防抖 10 秒）" />
        )}
        {eventKind === 'clipboard' && (
          <div className="space-y-1">
            <Input value={clipKinds} onChange={(e) => setClipKinds(e.target.value)} placeholder="内容类型过滤：url,code,error,json,english,text（空=全部）" />
            <div className="text-[10px] text-[var(--text-muted)]">桌面端剪贴板感知开启后生效，5 分钟冷却防打扰；web 模式无宿主不触发。</div>
          </div>
        )}
        <Textarea
          rows={2}
          value={eventPrompt}
          onChange={(e) => setEventPrompt(e.target.value)}
          placeholder={
            eventKind === 'clipboard'
              ? '触发后要做的事，可用 {{content}} 引用剪贴板内容…'
              : '触发后要做的事，变化上下文会自动附带…'
          }
        />
        <div className="flex justify-end">
          <Button size="sm" onClick={() => void handleCreateEvent()}>
            创建事件任务
          </Button>
        </div>
      </section>

      {/* 全部任务 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
            <Zap className="h-3.5 w-3.5 text-[var(--accent)]" />
            全部自动化任务 ({tasks.length})
          </div>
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
          <div className="py-6 text-center text-xs text-[var(--text-muted)]">
            还没有自动化任务 — 上面一句话创建，或启用一个配方，让它在你不在时也干活
          </div>
        ) : (
          <div className="space-y-2">
            {tasks.map((task) => (
              <div
                key={task.id}
                className={cn(
                  'space-y-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-3',
                  !task.enabled && 'opacity-60'
                )}
              >
                <div className="flex items-center gap-2">
                  {KIND_ICON[task.kind]}
                  <span className="text-xs font-medium text-[var(--text-primary)]">{task.name}</span>
                  <span className="rounded-md border border-[var(--border-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                    {SOURCE_LABEL[task.source] || task.source}
                  </span>
                  <span className="text-[11px] text-[var(--text-muted)]">{task.human}</span>
                  <div className="ml-auto flex items-center gap-1.5">
                    <button
                      type="button"
                      title={runningIds.has(task.id) ? '运行中…' : '立即运行'}
                      disabled={runningIds.has(task.id)}
                      onClick={() => void handleRun(task)}
                      className="rounded-md border border-[var(--border-subtle)] p-1.5 text-[var(--text-secondary)] hover:text-[var(--accent)] cursor-pointer disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      <Play className="h-3 w-3" />
                    </button>
                    {!task.legacy && (
                      <button
                        type="button"
                        title="编辑提示词"
                        onClick={() => {
                          setEditingId(editingId === task.id ? '' : task.id);
                          setEditPrompt(task.prompt);
                        }}
                        className="rounded-md border border-[var(--border-subtle)] p-1.5 text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                      >
                        <ChevronDown className="h-3 w-3" />
                      </button>
                    )}
                    <button
                      type="button"
                      title="删除"
                      onClick={() => void handleDelete(task)}
                      className="rounded-md border border-[var(--border-subtle)] p-1.5 text-[var(--text-secondary)] hover:text-red-400 cursor-pointer"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                    <Switch checked={task.enabled} onCheckedChange={(v) => void handleToggle(task, v)} />
                  </div>
                </div>
                <div className="flex flex-wrap gap-x-3 text-[10px] text-[var(--text-muted)]">
                  <span className="inline-flex items-center gap-1">
                    {task.enabled ? <Power className="h-3 w-3" /> : <Pause className="h-3 w-3" />}
                    {task.enabled ? '已启用' : '已暂停'}
                  </span>
                  {task.next_run_at && <span>下次 {fmtTime(task.next_run_at)}</span>}
                  {task.last_run_at && <span>上次 {fmtTime(task.last_run_at)}</span>}
                  {task.parse_note && <span>{task.parse_note}</span>}
                </div>
                <p className="line-clamp-2 text-[11px] text-[var(--text-muted)]">{task.prompt}</p>
                {editingId === task.id && (
                  <div className="space-y-2">
                    <Textarea rows={3} value={editPrompt} onChange={(e) => setEditPrompt(e.target.value)} />
                    <div className="flex justify-end gap-2">
                      <Button size="sm" variant="ghost" onClick={() => setEditingId('')}>
                        取消
                      </Button>
                      <Button size="sm" onClick={() => void handleSavePrompt(task)}>
                        保存
                      </Button>
                    </div>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 历史 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
          <History className="h-3.5 w-3.5 text-[var(--accent)]" />
          运行历史 ({runs.length})
        </div>
        {runs.length === 0 ? (
          <div className="py-4 text-center text-xs text-[var(--text-muted)]">暂无运行记录</div>
        ) : (
          <div className="space-y-1.5">
            {runs.slice(0, 30).map((run) => (
              <div key={run.id} className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-2.5">
                <button
                  type="button"
                  onClick={() => setExpandedRun(expandedRun === run.id ? '' : run.id)}
                  className="flex w-full items-center gap-2 text-left cursor-pointer"
                >
                  {run.status === 'ok' ? (
                    <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-400" />
                  ) : run.status === 'suppressed' ? (
                    <Pause className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                  ) : (
                    <XCircle className="h-3.5 w-3.5 shrink-0 text-red-400" />
                  )}
                  <span className="text-[11px] font-medium text-[var(--text-primary)]">{run.task_name}</span>
                  <span className="text-[10px] text-[var(--text-muted)]">
                    {TRIGGER_LABEL[run.trigger] || run.trigger} · {fmtTime(run.started_at)}
                  </span>
                  <span className="ml-auto line-clamp-1 max-w-[45%] text-[11px] text-[var(--text-muted)]">
                    {run.summary}
                  </span>
                </button>
                {expandedRun === run.id && (
                  <div className="mt-2 space-y-2">
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap rounded-md bg-[var(--bg-surface)] p-2.5 text-[11px] leading-relaxed text-[var(--text-secondary)]">
                      {run.output || run.summary}
                    </pre>
                    <Button size="sm" variant="ghost" onClick={() => jumpToChat(run)}>
                      <MessageSquare className="h-3.5 w-3.5" />
                      跳到对话
                    </Button>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
