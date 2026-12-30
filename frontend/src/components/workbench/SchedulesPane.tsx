import { useCallback, useEffect, useRef, useState } from 'react';
import { Clock, FolderInput, Play, Plus, RefreshCw, RotateCcw, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type { ArchiveOperation, ArchiveRule, SceneSpecItem, ScheduleJob } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Switch } from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import { RunGuard } from '@/lib/runGuard';
import { apiErrorText } from '@/lib/apiError';

const PRESETS = [
  { label: '每日 09:00 早报', name: '每日早报总结', schedule: '0 9 * * *', prompt: '请整理今日工作待办与重点资讯摘要。' },
  { label: '每 30 分钟巡检', name: '每 30 分钟巡检', schedule: '@every 30m', prompt: '检查当前工作区变更或待处理事项并简要汇报。' },
  { label: '每周一 09:00 周报', name: '每周一自动周报', schedule: '0 9 * * 1', prompt: '根据近期工作记录生成本周工作计划与上周总结草稿。' },
  { label: '每小时整点提醒', name: '整点健康与进度提醒', schedule: '@hourly', prompt: '给出一条简短的专注与休息提醒。' },
];

export function SchedulesPane() {
  const [jobs, setJobs] = useState<ScheduleJob[]>([]);
  const [loading, setLoading] = useState(false);
  const [name, setName] = useState('');
  const [schedule, setSchedule] = useState('0 9 * * *');
  const [prompt, setPrompt] = useState('');
  const [saving, setSaving] = useState(false);

  const [clipEnabled, setClipEnabled] = useState(true);
  const [archiveRules, setArchiveRules] = useState<ArchiveRule[]>([]);
  const [archiveHistory, setArchiveHistory] = useState<ArchiveOperation[]>([]);
  const [ruleName, setRuleName] = useState('自动整理下载目录');
  const [ruleDir, setRuleDir] = useState('~/Downloads');
  const [ruleAutoWatch, setRuleAutoWatch] = useState(true);
  const [scenes, setScenes] = useState<SceneSpecItem[]>([]);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [runningIds, setRunningIds] = useState<Set<string>>(new Set());
  const runGuardRef = useRef(new RunGuard());
  const [runningSceneId, setRunningSceneId] = useState<string | null>(null);

  const loadAutomation = useCallback(async () => {
    try {
      const [clip, arch, sc] = await Promise.all([
        api.getClipboardState(),
        api.listArchiveRules(),
        api.listScenes(),
      ]);
      setClipEnabled(clip.enabled);
      setArchiveRules(arch.rules || []);
      setArchiveHistory(arch.history || []);
      setScenes(sc.scenes || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  const handleRunScene = async (id: string) => {
    setRunningSceneId(id);
    try {
      const res = await api.runScene(id);
      toast.success(res.summary || '场景已执行');
    } catch (e) {
      toast.error('执行场景失败: ' + (e as Error).message);
    } finally {
      setRunningSceneId(null);
    }
  };

  useEffect(() => {
    void loadAutomation();
  }, [loadAutomation]);

  const handleToggleClipboard = async (enabled: boolean) => {
    try {
      const res = await api.toggleClipboardWatcher(enabled);
      setClipEnabled(res.enabled);
      toast.success(res.enabled ? '已开启剪贴板智能感知' : '已关闭剪贴板智能感知');
    } catch (e) {
      toast.error('操作失败: ' + (e as Error).message);
    }
  };

  const handleCreateRule = async () => {
    if (!ruleName.trim() || !ruleDir.trim()) return;
    try {
      await api.upsertArchiveRule({
        name: ruleName.trim(),
        source_dir: ruleDir.trim(),
        auto_watch: ruleAutoWatch,
        enabled: true,
      });
      toast.success('已保存自动归档规则');
      await loadAutomation();
    } catch (e) {
      toast.error('保存失败: ' + (e as Error).message);
    }
  };

  const handleRunRule = async (id: string, dryRun: boolean) => {
    try {
      const res = await api.runArchiveRule(id, dryRun);
      const count = res.operation?.moves?.length || 0;
      toast.success(dryRun ? `预演完成：将归档 ${count} 个文件` : `已归档 ${count} 个文件（支持一键撤回）`);
      await loadAutomation();
    } catch (e) {
      toast.error('执行失败: ' + (e as Error).message);
    }
  };

  const handleUndoArchive = async (opId: string) => {
    try {
      const res = await api.undoArchiveOperation(opId);
      toast.success(`已撤回归档，恢复 ${res.restored} 个文件`);
      await loadAutomation();
    } catch (e) {
      toast.error('撤回失败: ' + (e as Error).message);
    }
  };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listSchedules();
      setJobs(res.schedules || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e); // 不清空成「暂无定时任务」伪装空数据
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleCreate = async () => {
    if (!schedule.trim() || !prompt.trim()) {
      toast.warning('请填写触发周期与执行提示词');
      return;
    }
    setSaving(true);
    try {
      await api.createSchedule({
        name: name.trim() || schedule.trim(),
        schedule: schedule.trim(),
        prompt: prompt.trim(),
        enabled: true,
      });
      setName('');
      setPrompt('');
      toast.success('定时任务已创建并启用');
      await load();
    } catch (e) {
      toast.error('创建失败: ' + (e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const handleToggle = async (id: string, enabled: boolean) => {
    try {
      await api.toggleSchedule(id, enabled);
      await load();
    } catch (e) {
      toast.error('切换失败: ' + (e as Error).message);
    }
  };

  const handleRunNow = async (id: string) => {
    if (!runGuardRef.current.tryAcquire(id)) {
      toast.info('该任务正在运行中，请等本轮结束');
      return;
    }
    setRunningIds((prev) => new Set(prev).add(id));
    try {
      await api.runScheduleNow(id);
      toast.success('已触发立即执行，完成后将发送系统通知');
    } catch (e) {
      toast.error('触发失败: ' + apiErrorText(e));
    } finally {
      runGuardRef.current.release(id);
      setRunningIds((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api.deleteSchedule(id);
      toast.success('已删除定时任务');
      await load();
    } catch (e) {
      toast.error('删除失败: ' + (e as Error).message);
    }
  };

  return (
    <div className="space-y-5">
      <PaneLoadError
        error={loadError}
        onRetry={() => {
          void load();
          void loadAutomation();
        }}
        label="加载定时/自动化数据失败"
      />
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center justify-between">
          <div>
            <div className="text-xs font-semibold text-[var(--text-primary)]">新建本地定时任务</div>
            <div className="text-[11px] text-[var(--text-muted)]">
              支持标准 5 段 Cron（如 `0 9 * * *`）与 `@every 30m` / `@hourly` / `@daily`
            </div>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {PRESETS.map((p) => (
              <button
                key={p.label}
                type="button"
                onClick={() => {
                  setName(p.name);
                  setSchedule(p.schedule);
                  setPrompt(p.prompt);
                }}
                className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                {p.label}
              </button>
            ))}
          </div>
        </div>

        <div className="grid gap-2.5 sm:grid-cols-2">
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="任务名称（如：每日早报）"
          />
          <Input
            value={schedule}
            onChange={(e) => setSchedule(e.target.value)}
            placeholder="Cron / 周期（如：0 9 * * * 或 @every 30m）"
            className="font-mono"
          />
        </div>
        <Textarea
          rows={3}
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          placeholder="到点后让 Flintway 自动执行的指令…"
        />
        <div className="flex justify-end">
          <Button size="sm" onClick={() => void handleCreate()} disabled={saving}>
            <Plus className="h-3.5 w-3.5" />
            <span>{saving ? '保存中…' : '创建定时任务'}</span>
          </Button>
        </div>
      </section>

      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
            <Clock className="h-3.5 w-3.5 text-[var(--accent)]" />
            <span>已配置任务 ({jobs.length})</span>
          </div>
          <button
            type="button"
            onClick={() => void load()}
            className="inline-flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <RefreshCw className={cn('h-3 w-3', loading && 'animate-spin')} />
            <span>刷新</span>
          </button>
        </div>

        {jobs.length === 0 ? (
          <div className="py-6 text-center text-xs text-[var(--text-muted)]">
            暂无定时任务，点击上方预设模板即可快速创建
          </div>
        ) : (
          <div className="space-y-2">
            {jobs.map((job) => (
              <div
                key={job.id}
                className={cn(
                  'rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-1.5',
                  !job.enabled && 'opacity-60'
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="truncate text-xs font-semibold text-[var(--text-primary)]">
                      {job.name}
                    </span>
                    <code className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-secondary)]">
                      {job.schedule}
                    </code>
                    {job.last_status && (
                      <span
                        className={cn(
                          'rounded px-1.5 py-0.5 text-[10px]',
                          job.last_status === 'ok'
                            ? 'bg-[var(--success)]/15 text-[var(--success)]'
                            : 'bg-[var(--danger)]/15 text-[var(--danger)]'
                        )}
                      >
                        {job.last_status === 'ok' ? '成功' : '异常'}
                      </span>
                    )}
                  </div>
                  <div className="flex items-center gap-2 shrink-0">
                    <Switch
                      checked={job.enabled}
                      onCheckedChange={(checked) => void handleToggle(job.id, checked)}
                    />
                    <button
                      type="button"
                      onClick={() => void handleRunNow(job.id)}
                      title={runningIds.has(job.id) ? '运行中…' : '立即运行一次'}
                      disabled={runningIds.has(job.id)}
                      className="inline-flex h-7 items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      <Play className="h-3 w-3" />
                      <span>{runningIds.has(job.id) ? '运行中…' : '立即执行'}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleDelete(job.id)}
                      title="删除任务"
                      className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-[var(--danger)]/15 hover:text-[var(--danger)] cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                <div className="text-[11px] text-[var(--text-secondary)] line-clamp-2">
                  {job.prompt}
                </div>
                {(job.next_run_at || job.last_error) && (
                  <div className="flex flex-wrap items-center gap-3 text-[10px] text-[var(--text-muted)]">
                    {job.next_run_at && <span>下次执行: {new Date(job.next_run_at).toLocaleString()}</span>}
                    {job.last_error && <span className="text-[var(--danger)]">错误: {job.last_error}</span>}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 自动管家：剪贴板智能感知 & 目录自动归档 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2">
            <FolderInput className="h-4 w-4 text-[var(--accent)]" />
            <div>
              <div className="text-xs font-semibold text-[var(--text-primary)]">自动管家（剪贴板感知 + 目录自动归档）</div>
              <div className="text-[11px] text-[var(--text-muted)]">
                复制英文/链接/报错自动提示处理；指定目录全自动分类归档（支持一键撤回，绝不删文件）
              </div>
            </div>
          </div>
          <div className="flex items-center gap-2 text-xs">
            <span className="text-[var(--text-secondary)]">剪贴板智能感知</span>
            <Switch checked={clipEnabled} onCheckedChange={(v) => void handleToggleClipboard(v)} />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5">
          <Input
            value={ruleName}
            onChange={(e) => setRuleName(e.target.value)}
            placeholder="规则名称"
            className="w-40 text-xs"
          />
          <Input
            value={ruleDir}
            onChange={(e) => setRuleDir(e.target.value)}
            placeholder="监听目录（如 ~/Downloads）"
            className="flex-1 min-w-[180px] font-mono text-xs"
          />
          <label className="flex items-center gap-1.5 text-[11px] text-[var(--text-secondary)]">
            <input
              type="checkbox"
              checked={ruleAutoWatch}
              onChange={(e) => setRuleAutoWatch(e.target.checked)}
            />
            后台自动监听
          </label>
          <Button size="sm" onClick={() => void handleCreateRule()}>
            <Plus className="h-3.5 w-3.5 mr-1" /> 添加规则
          </Button>
        </div>

        {archiveRules.length > 0 && (
          <div className="space-y-1.5">
            {archiveRules.map((r) => (
              <div
                key={r.id}
                className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
              >
                <div className="min-w-0">
                  <div className="font-medium text-[var(--text-primary)]">{r.name}</div>
                  <div className="truncate font-mono text-[10px] text-[var(--text-muted)]">
                    {r.source_dir} {r.auto_watch ? '· 自动监听中' : '· 手动触发'}
                  </div>
                </div>
                <div className="flex items-center gap-1.5 shrink-0">
                  <Button variant="ghost" size="sm" onClick={() => void handleRunRule(r.id, true)}>
                    预演
                  </Button>
                  <Button variant="secondary" size="sm" onClick={() => void handleRunRule(r.id, false)}>
                    立即整理
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => void api.deleteArchiveRule(r.id).then(loadAutomation)}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}

        {archiveHistory.length > 0 && (
          <div className="space-y-1">
            <div className="text-[11px] font-medium text-[var(--text-secondary)]">最近归档记录</div>
            {archiveHistory.slice(0, 5).map((op) => (
              <div
                key={op.id}
                className="flex items-center justify-between rounded border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1.5 text-[11px]"
              >
                <span className="text-[var(--text-secondary)]">
                  {op.rule_name} · 移动 {op.moves.length} 个文件 ({op.at})
                </span>
                {op.undone ? (
                  <span className="text-[10px] text-[var(--text-muted)]">已撤回</span>
                ) : (
                  <Button variant="ghost" size="sm" onClick={() => void handleUndoArchive(op.id)}>
                    <RotateCcw className="h-3 w-3 mr-1" /> 撤回
                  </Button>
                )}
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 桌面场景宏可视化卡片 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center justify-between">
          <div>
            <div className="text-xs font-semibold text-[var(--text-primary)]">桌面场景宏 (Scene Macros)</div>
            <div className="text-[11px] text-[var(--text-muted)]">
              一键串联启动应用、窗口分屏、打开目录、快捷键与助理指令（QuickBar 输入 &gt; 可秒搜触发）
            </div>
          </div>
        </div>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {scenes.map((sc) => (
            <div
              key={sc.id}
              className="flex flex-col justify-between rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2.5"
            >
              <div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-[var(--text-primary)]">{sc.name}</span>
                  <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                    {sc.steps.length} 步
                  </span>
                </div>
                {sc.desc && (
                  <p className="mt-1 text-[11px] text-[var(--text-secondary)]">{sc.desc}</p>
                )}
                <div className="mt-2 flex flex-wrap gap-1">
                  {sc.steps.map((st, idx) => (
                    <span
                      key={idx}
                      className="rounded border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-muted)]"
                    >
                      {st.type}{st.target ? `: ${st.target}` : ''}
                    </span>
                  ))}
                </div>
              </div>
              <div className="flex items-center justify-end gap-1.5 pt-1">
                <Button
                  size="sm"
                  onClick={() => void handleRunScene(sc.id)}
                  disabled={runningSceneId === sc.id}
                >
                  <Play className="mr-1 h-3 w-3" />
                  {runningSceneId === sc.id ? '执行中…' : '立即运行'}
                </Button>
              </div>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
