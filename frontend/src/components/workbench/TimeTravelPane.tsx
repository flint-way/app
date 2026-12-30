import { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  FlaskConical,
  GitFork,
  History,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { PaneIntro } from '@/components/workbench/PaneIntro';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import type { CheckpointItem, CommitOutcome, DryRunState, VerifyState } from '@/lib/types';
import { cn } from '@/lib/utils';

const EMPTY_VERIFY: VerifyState = { configured: false, verifier: 'none' };

function formatDuration(ms: number) {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

export function TimeTravelPane() {
  const { loadSessions, switchSession } = useWorkbenchStore();
  const [dryRun, setDryRun] = useState<DryRunState>({ enabled: false, staged: [] });
  const [checkpoints, setCheckpoints] = useState<CheckpointItem[]>([]);
  const [verify, setVerify] = useState<VerifyState>(EMPTY_VERIFY);
  const [lastOutcome, setLastOutcome] = useState<CommitOutcome | null>(null);
  const [label, setLabel] = useState('');
  const [loading, setLoading] = useState(false);
  const [committing, setCommitting] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      const [dr, cp, vf] = await Promise.all([api.getDryRun(), api.listCheckpoints(), api.getVerify()]);
      setDryRun({ enabled: !!dr.enabled, staged: dr.staged || [] });
      setCheckpoints(cp.checkpoints || []);
      setVerify({ configured: !!vf.configured, verifier: vf.verifier || 'none', config: vf.config });
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const toggleDryRun = async () => {
    try {
      const res = await api.setDryRun(!dryRun.enabled);
      setDryRun({ enabled: !!res.enabled, staged: res.staged || [] });
      toast.success(res.enabled ? '已开启预演沙箱（写操作将暂存不落盘）' : '已关闭预演沙箱');
    } catch (e) {
      toast.error(`切换失败：${(e as Error).message}`);
    }
  };

  const reloadVerify = async () => {
    try {
      const res = await api.reloadVerify();
      setVerify({ configured: !!res.configured, verifier: res.verifier || 'none', config: res.config });
      toast.success(res.configured ? `验证命令已加载：${res.verifier}` : '未找到 .flintway/verify.json，验证已关闭');
    } catch (e) {
      toast.error(`重载失败：${(e as Error).message}`);
    }
  };

  const commitStaged = async () => {
    setCommitting(true);
    try {
      const outcome = await api.commitDryRun();
      setLastOutcome(outcome);
      const v = outcome.verify;
      if (!v || !v.configured) {
        toast.success(`已按顺序提交 ${outcome.results.length} 个暂存操作（未配置验证）`);
      } else if (v.ok) {
        toast.success(`已提交 ${outcome.results.length} 个操作，验证通过（${formatDuration(v.duration_ms)}）`);
      } else if (outcome.rolled_back) {
        toast.warning(`验证失败，已回滚 ${outcome.rollback_details?.length ?? 0} 个文件到提交前`);
      } else if ((outcome.rollback_errors?.length ?? 0) > 0) {
        toast.error(`验证失败且回滚不完整：${outcome.rollback_errors?.length} 个文件需人工处理`);
      } else {
        toast.warning(`验证失败（${v.err ?? 'unknown'}），按配置保留改动`);
      }
      await refresh();
    } catch (e) {
      toast.error(`提交失败：${(e as Error).message}`);
    } finally {
      setCommitting(false);
    }
  };

  const discardStaged = async () => {
    try {
      const res = await api.discardDryRun();
      toast.success(`已丢弃 ${res.discarded || 0} 条暂存操作`);
      await refresh();
    } catch (e) {
      toast.error(`丢弃失败：${(e as Error).message}`);
    }
  };

  const saveCheckpoint = async () => {
    try {
      await api.saveCheckpoint(label.trim());
      setLabel('');
      toast.success('检查点已保存');
      await refresh();
    } catch (e) {
      toast.error(`保存检查点失败：${(e as Error).message}`);
    }
  };

  const restoreCheckpoint = async (id: string) => {
    try {
      await api.restoreCheckpoint(id);
      toast.success('已回退到该检查点');
      await loadSessions();
      await refresh();
    } catch (e) {
      toast.error(`回退失败：${(e as Error).message}`);
    }
  };

  const forkCheckpoint = async (id: string) => {
    try {
      const cp = checkpoints.find((c) => c.id === id);
      const res = await api.forkCheckpoint(
        id,
        cp?.label ? `分支：${cp.label}` : '分支：当前对话'
      );
      toast.success('已从检查点分叉新会话');
      await loadSessions();
      if (res.session_id) {
        await switchSession(res.session_id);
      }
      await refresh();
    } catch (e) {
      toast.error(`分叉失败：${(e as Error).message}`);
    }
  };

  return (
    <div className="space-y-4">
      <PaneLoadError error={loadError} onRetry={() => void refresh()} label="加载时间旅行状态失败" />
      <PaneIntro
        title="时间旅行"
        what="给对话存档、随时读档的地方，外加一个「先预演再动手」的保险开关。检查点存的是对话进度（聊到哪、步骤到哪），不是文件备份；回退后文件不会跟着变回去。"
        steps={[
          '想留个退路时，在下方输入框写个名字（如「改版前」），点「打点」存档。',
          '聊跑偏了，点某个存档的「回退」，对话就回到存档那一刻（回退前会自动再存一份，方便反悔）。',
          '想从某个存档另开一条思路，点「分叉」，会新开一个对话，原对话不受影响。',
          '不放心助理直接改文件，先开「预演沙箱」：它的写入和命令先排队给你看，点「提交全部」才真正执行，点「丢弃」就当没发生。',
        ]}
        example="让助理大改一份方案前先打个点叫「原稿」，改完不满意，一键回退到原稿那轮对话重新来。"
      />
      {/* 预演沙箱 */}
      <section className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            <FlaskConical className="h-3.5 w-3.5 text-[var(--accent)]" />
            <span className="text-xs font-semibold text-[var(--text-primary)]">预演沙箱 (Dry-Run)</span>
          </div>
          <button
            type="button"
            onClick={() => void toggleDryRun()}
            className={cn(
              'rounded-md px-2 py-1 text-[11px] font-medium transition-colors cursor-pointer',
              dryRun.enabled
                ? 'bg-[var(--warning)]/20 text-[var(--warning)] border border-[var(--warning)]/40'
                : 'border border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
            )}
          >
            {dryRun.enabled ? '已开启 · 点击关闭' : '未开启 · 点击启用'}
          </button>
        </div>

        <p className="text-[11px] leading-relaxed text-[var(--text-muted)]">
          开启后助理的写入和命令不会立刻执行，而是先排队暂存；你看过没问题再点「提交全部」一次性执行，不对劲就「丢弃」。
        </p>

        {/* 提交验证（事务性提交）：.flintway/verify.json */}
        <div className="flex items-center justify-between gap-2 rounded border border-dashed border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1.5">
          <div className="flex min-w-0 items-center gap-1.5">
            {verify.configured ? (
              <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--success)]" />
            ) : (
              <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
            )}
            <div className="min-w-0 text-[11px]">
              <div className="text-[var(--text-secondary)]">
                {verify.configured ? '提交后验证' : '未配置提交验证'}
              </div>
              <div className="truncate font-mono text-[10px] text-[var(--text-muted)]" title={verify.verifier}>
                {verify.configured ? verify.verifier : '.flintway/verify.json'}
              </div>
            </div>
          </div>
          <button
            type="button"
            onClick={() => void reloadVerify()}
            title="重新读取 .flintway/verify.json"
            className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <RefreshCw className="h-3.5 w-3.5" />
          </button>
        </div>

        {lastOutcome && (
          <div
            className={cn(
              'rounded border px-2.5 py-2 text-[11px] space-y-1',
              !lastOutcome.verify?.configured
                ? 'border-[var(--border-subtle)] bg-[var(--bg-surface)]'
                : lastOutcome.verify.ok
                  ? 'border-[var(--success)]/40 bg-[var(--success)]/10'
                  : lastOutcome.rolled_back
                    ? 'border-[var(--warning)]/40 bg-[var(--warning)]/10'
                    : 'border-[var(--danger)]/40 bg-[var(--danger)]/10',
            )}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="font-medium text-[var(--text-primary)]">
                上次提交：{lastOutcome.results.length} 个操作
                {lastOutcome.verify?.configured && (
                  <>
                    {' · 验证'}
                    {lastOutcome.verify.ok ? '通过' : lastOutcome.verify.timed_out ? '超时' : '失败'}
                    {` (${formatDuration(lastOutcome.verify.duration_ms)})`}
                  </>
                )}
              </span>
              {lastOutcome.rolled_back && (
                <span className="rounded bg-[var(--warning)]/20 px-1.5 py-0.5 text-[10px] text-[var(--warning)]">
                  已回滚 {lastOutcome.rollback_details?.length ?? 0} 文件
                </span>
              )}
            </div>
            {lastOutcome.verify?.configured && !lastOutcome.verify.ok && lastOutcome.verify.err && (
              <div className="font-mono text-[10px] text-[var(--text-secondary)]">{lastOutcome.verify.err}</div>
            )}
            {(lastOutcome.rollback_errors?.length ?? 0) > 0 && (
              <ul className="list-disc space-y-0.5 pl-4 text-[10px] text-[var(--danger)]">
                {lastOutcome.rollback_errors?.map((e) => (
                  <li key={e}>{e}</li>
                ))}
              </ul>
            )}
            {lastOutcome.verify?.configured && !lastOutcome.verify.ok && lastOutcome.verify.output && (
              <pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all rounded bg-[var(--bg-base)] p-1.5 font-mono text-[10px] text-[var(--text-muted)]">
                {lastOutcome.verify.output.split('\n').slice(-25).join('\n')}
              </pre>
            )}
          </div>
        )}

        {dryRun.staged.length > 0 ? (
          <div className="space-y-2">
            <div className="max-h-40 space-y-1.5 overflow-y-auto">
              {dryRun.staged.map((item, idx) => (
                <div
                  key={item.id || idx}
                  className="rounded border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-[11px]"
                >
                  <div className="font-mono font-medium text-[var(--text-primary)]">
                    {item.tool || item.name || `操作 #${idx + 1}`}
                  </div>
                  {item.arguments && (
                    <div className="mt-0.5 truncate font-mono text-[10px] text-[var(--text-muted)]">
                      {item.arguments}
                    </div>
                  )}
                </div>
              ))}
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => void commitStaged()}
                disabled={committing}
                className="inline-flex flex-1 items-center justify-center gap-1 rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)] disabled:opacity-60 cursor-pointer disabled:cursor-wait"
              >
                <CheckCircle2 className={cn('h-3.5 w-3.5', committing && 'animate-spin')} />
                {committing ? '提交并验证中…' : `提交全部 (${dryRun.staged.length})`}
              </button>
              <button
                type="button"
                onClick={() => void discardStaged()}
                className="inline-flex items-center justify-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--danger)] cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
                丢弃
              </button>
            </div>
          </div>
        ) : (
          <div className="rounded border border-dashed border-[var(--border-subtle)] py-3 text-center text-[11px] text-[var(--text-muted)]">
            当前暂无暂存操作
          </div>
        )}
      </section>

      {/* 检查点时间旅行 */}
      <section className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            <History className="h-3.5 w-3.5 text-[var(--accent)]" />
            <span className="text-xs font-semibold text-[var(--text-primary)]">检查点 (Checkpoints)</span>
          </div>
          <button
            type="button"
            onClick={() => void refresh()}
            disabled={loading}
            title="刷新"
            className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <RefreshCw className={cn('h-3.5 w-3.5', loading && 'animate-spin')} />
          </button>
        </div>

        <div className="flex gap-1.5">
          <input
            type="text"
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            placeholder="输入检查点标签（可选）..."
            className="min-w-0 flex-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1 text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
          <button
            type="button"
            onClick={() => void saveCheckpoint()}
            className="inline-flex shrink-0 items-center gap-1 rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)] cursor-pointer"
          >
            <Plus className="h-3.5 w-3.5" />
            打点
          </button>
        </div>

        <div className="max-h-72 space-y-1.5 overflow-y-auto">
          {checkpoints.length === 0 ? (
            <div className="py-4 text-center text-[11px] leading-relaxed text-[var(--text-muted)]">还没有存档。给上面输入框起个名字、点「打点」，就能把当前对话进度存下来。</div>
          ) : (
            checkpoints.map((cp) => (
              <div
                key={cp.id}
                className="flex items-center justify-between gap-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-2"
              >
                <div className="min-w-0">
                  <div className="truncate text-[11px] font-medium text-[var(--text-primary)]">
                    {cp.label || cp.id}
                  </div>
                  <div className="mt-0.5 flex items-center gap-2 font-mono text-[10px] text-[var(--text-muted)]">
                    <span>{cp.id}</span>
                    {typeof cp.message_count === 'number' && <span>{cp.message_count} msgs</span>}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    onClick={() => void restoreCheckpoint(cp.id)}
                    title="回退到此检查点"
                    className="inline-flex items-center gap-0.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <RotateCcw className="h-3 w-3" />
                    回退
                  </button>
                  <button
                    type="button"
                    onClick={() => void forkCheckpoint(cp.id)}
                    title="从此检查点分叉新会话"
                    className="inline-flex items-center gap-0.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)] hover:text-[var(--accent-hover)] cursor-pointer"
                  >
                    <GitFork className="h-3 w-3" />
                    分叉
                  </button>
                </div>
              </div>
            ))
          )}
        </div>
      </section>
    </div>
  );
}
