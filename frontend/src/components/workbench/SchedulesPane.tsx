import { useCallback, useEffect, useState } from 'react';
import { Clock, Play, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type { ScheduleJob } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Switch } from '@/components/ui/popover';
import { cn } from '@/lib/utils';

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

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listSchedules();
      setJobs(res.schedules || []);
    } catch {
      setJobs([]);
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
    try {
      await api.runScheduleNow(id);
      toast.success('已触发立即执行，完成后将发送系统通知');
    } catch (e) {
      toast.error('触发失败: ' + (e as Error).message);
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
                            ? 'bg-emerald-500/15 text-emerald-400'
                            : 'bg-red-500/15 text-red-400'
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
                      title="立即运行一次"
                      className="inline-flex h-7 items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      <Play className="h-3 w-3" />
                      <span>立即执行</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleDelete(job.id)}
                      title="删除任务"
                      className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-red-500/15 hover:text-red-400 cursor-pointer"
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
                    {job.last_error && <span className="text-red-400">错误: {job.last_error}</span>}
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
