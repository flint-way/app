import { useCallback, useEffect, useState } from 'react';
import { GitCompareArrows, History, Play, RefreshCw, Repeat } from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type { ReplayDiff, ReplayResult, ReplaySummary } from '@/lib/types';
import { cn } from '@/lib/utils';
import { PaneIntro } from '@/components/workbench/PaneIntro';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

function fmtCost(c: number) {
  const sign = c < 0 ? '-' : '';
  return `${sign}$${Math.abs(c).toFixed(6)}`;
}

function fmtDuration(ms: number) {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

function fmtSigned(n: number) {
  return n >= 0 ? `+${n}` : `${n}`;
}

export function ReplayPane() {
  const [runs, setRuns] = useState<string[]>([]);
  const [replays, setReplays] = useState<ReplaySummary[]>([]);
  const [selectedRun, setSelectedRun] = useState('');
  const [model, setModel] = useState('');
  const [prompt, setPrompt] = useState('');
  const [tools, setTools] = useState('');
  const [maxSteps, setMaxSteps] = useState('');
  const [worktree, setWorktree] = useState(false);
  const [keepWorktree, setKeepWorktree] = useState(false);
  const [busy, setBusy] = useState<'run' | 'compare' | null>(null);
  const [last, setLast] = useState<ReplayResult | null>(null);
  const [lastDiff, setLastDiff] = useState<ReplayDiff | null>(null);
  const [lastBase, setLastBase] = useState<ReplayResult | null>(null);
  const [compareMode, setCompareMode] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);

  const refresh = useCallback(async () => {
    try {
      const res = await api.listReplays();
      setRuns(res.runs || []);
      setReplays(res.replays || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const buildPayload = () => ({
    run_id: selectedRun,
    model: model.trim() || undefined,
    system_prompt: prompt.trim() || undefined,
    tools: tools.trim()
      ? tools
          .split(',')
          .map((t) => t.trim())
          .filter(Boolean)
      : undefined,
    max_steps: maxSteps.trim() ? Number(maxSteps) : undefined,
    worktree,
    keep_worktree: keepWorktree,
  });

  const doRun = async () => {
    if (!selectedRun) {
      toast.error('请先选择一条轨迹');
      return;
    }
    setBusy('run');
    setCompareMode(false);
    try {
      const res = await api.runReplay(buildPayload());
      setLast(res);
      setLastDiff(null);
      setLastBase(null);
      toast.success(`回放完成：${res.steps} 步 · ${res.tokens} tokens · ${fmtCost(res.cost_usd)}`);
      await refresh();
    } catch (e) {
      toast.error(`回放失败：${(e as Error).message}`);
    } finally {
      setBusy(null);
    }
  };

  const doCompare = async () => {
    if (!selectedRun) {
      toast.error('请先选择一条轨迹');
      return;
    }
    setBusy('compare');
    try {
      const res = await api.compareReplay(buildPayload());
      setLastBase(res.base);
      setLast(res.variant);
      setLastDiff(res.diff);
      setCompareMode(true);
      toast.success(
        `对比完成：Δsteps=${fmtSigned(res.diff.steps_delta)} · Δcost=${fmtCost(res.diff.cost_delta)}`
      );
      await refresh();
    } catch (e) {
      toast.error(`对比失败：${(e as Error).message}`);
    } finally {
      setBusy(null);
    }
  };

  const pickReplay = async (id: string) => {
    try {
      const res = await api.getReplay(id);
      setLast(res);
      setLastDiff(null);
      setLastBase(null);
      setCompareMode(false);
    } catch (e) {
      toast.error(`读取回放失败：${(e as Error).message}`);
    }
  };

  return (
    <div className="space-y-4">
      <PaneLoadError error={loadError} onRetry={() => void refresh()} label="加载回放列表失败" />
      <PaneIntro
        title="轨迹回放"
        what="把助理之前某次干活的过程（它想了什么、用了哪些工具、改了哪些文件）原样重跑一遍，或者换个模型/换套说法再跑一遍，对比哪种更好。这是给爱折腾的人调教助理用的，日常聊天用不上；回放会真实调用模型，产生费用。"
        steps={[
          '在下拉框里选一条最近的轨迹（助理每次干活都会留一条记录）。',
          '什么都不改，点「原样回放」：用同样的条件再跑一遍，看结果稳不稳定。',
          '想试新模型或新指令，就在下面填模型名/替换提示词，点「对比变体」：会把原版和新版各跑一遍，比步数、花了多少 token 和钱、工具用得一不一样。',
          '怕回放改动你的文件，勾上「在 worktree 隔离运行」，它会在隔离副本里跑。',
        ]}
        example="助理上次整理文件用了 12 步还绕了路，换个更便宜的模型回放对比，看能不能又快又省地做完。"
      />
      {/* 选择轨迹 + 变体参数 */}
      <section className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            <History className="h-3.5 w-3.5 text-[var(--accent)]" />
            <span className="text-xs font-semibold text-[var(--text-primary)]">轨迹回放 (Replay)</span>
          </div>
          <button
            type="button"
            onClick={() => void refresh()}
            title="刷新"
            className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <RefreshCw className="h-3.5 w-3.5" />
          </button>
        </div>

        <select
          value={selectedRun}
          onChange={(e) => setSelectedRun(e.target.value)}
          className="w-full rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1 text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
        >
          <option value="">选择最近轨迹…</option>
          {runs.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>

        <div className="grid grid-cols-2 gap-1.5">
          <input
            type="text"
            value={model}
            onChange={(e) => setModel(e.target.value)}
            placeholder="模型（留空=沿用）"
            className="col-span-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1 text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
          <input
            type="text"
            value={tools}
            onChange={(e) => setTools(e.target.value)}
            placeholder="工具集 a,b,c（留空=原样）"
            className="col-span-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1 text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
          <input
            type="number"
            value={maxSteps}
            onChange={(e) => setMaxSteps(e.target.value)}
            placeholder="最大步数"
            className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1 text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
          <div className="flex items-center gap-1 text-[11px] text-[var(--text-secondary)]">
            <input
              id="rp-worktree"
              type="checkbox"
              checked={worktree}
              onChange={(e) => setWorktree(e.target.checked)}
              className="accent-[var(--accent)]"
            />
            <label htmlFor="rp-worktree" className="cursor-pointer">
              在 worktree 隔离运行
            </label>
          </div>
          <textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder="替换 system prompt（留空=沿用）"
            rows={3}
            className="col-span-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1 font-mono text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
        </div>

        {worktree && (
          <label className="flex items-center gap-1 text-[11px] text-[var(--text-secondary)]">
            <input
              type="checkbox"
              checked={keepWorktree}
              onChange={(e) => setKeepWorktree(e.target.checked)}
              className="accent-[var(--accent)]"
            />
            保留 worktree 供事后检查
          </label>
        )}

        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => void doRun()}
            disabled={!!busy || !selectedRun}
            className="inline-flex flex-1 items-center justify-center gap-1 rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)] disabled:opacity-60 cursor-pointer"
          >
            <Play className={cn('h-3.5 w-3.5', busy === 'run' && 'animate-pulse')} />
            {busy === 'run' ? '回放中…' : '原样回放'}
          </button>
          <button
            type="button"
            onClick={() => void doCompare()}
            disabled={!!busy || !selectedRun}
            className="inline-flex flex-1 items-center justify-center gap-1 rounded-md border border-[var(--accent)]/50 bg-[var(--accent-soft)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-hover)] hover:bg-[var(--accent)]/20 disabled:opacity-60 cursor-pointer"
          >
            <GitCompareArrows className={cn('h-3.5 w-3.5', busy === 'compare' && 'animate-pulse')} />
            {busy === 'compare' ? '对比中…' : '对比变体'}
          </button>
        </div>
      </section>

      {/* 对比结果 */}
      {compareMode && lastBase && last && lastDiff && (
        <section className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2">
          <div className="flex items-center gap-1.5">
            <GitCompareArrows className="h-3.5 w-3.5 text-[var(--accent)]" />
            <span className="text-xs font-semibold text-[var(--text-primary)]">对比：基线 vs 变体</span>
          </div>
          <div className="grid grid-cols-2 gap-2 text-[11px]">
            <div className="rounded border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-2">
              <div className="text-[10px] text-[var(--text-muted)]">基线（原参数）</div>
              <div className="mt-1 font-mono text-[var(--text-primary)]">
                {lastBase.steps} 步 · {lastBase.tokens} tok · {fmtCost(lastBase.cost_usd)}
              </div>
              <div className="mt-0.5 font-mono text-[10px] text-[var(--text-muted)]">{lastBase.stop_reason}</div>
            </div>
            <div className="rounded border border-[var(--accent)]/40 bg-[var(--accent-soft)] p-2">
              <div className="text-[10px] text-[var(--text-muted)]">变体</div>
              <div className="mt-1 font-mono text-[var(--text-primary)]">
                {last.steps} 步 · {last.tokens} tok · {fmtCost(last.cost_usd)}
              </div>
              <div className="mt-0.5 font-mono text-[10px] text-[var(--text-muted)]">{last.stop_reason}</div>
            </div>
          </div>

          <div className="rounded border border-dashed border-[var(--border-subtle)] bg-[var(--bg-surface)] p-2 text-[11px] space-y-1">
            <div>
              <span className="text-[var(--text-muted)]">工具序列：</span>
              {lastDiff.diverge_step < 0 ? (
                <span className="text-[var(--success)]">完全一致</span>
              ) : (
                <span className="text-[var(--warning)]">从第 {lastDiff.diverge_step} 步分叉</span>
              )}
            </div>
            {lastDiff.tool_seq_only_a?.length ? (
              <div className="font-mono text-[10px] text-[var(--text-secondary)]">
                仅基线：{lastDiff.tool_seq_only_a.join(', ')}
              </div>
            ) : null}
            {lastDiff.tool_seq_only_b?.length ? (
              <div className="font-mono text-[10px] text-[var(--text-secondary)]">
                仅变体：{lastDiff.tool_seq_only_b.join(', ')}
              </div>
            ) : null}
            <div>
              <span className="text-[var(--text-muted)]">文件集合：</span>
              <span className={lastDiff.same_files ? 'text-[var(--success)]' : 'text-[var(--warning)]'}>
                {lastDiff.same_files ? '一致' : '不同'}
              </span>
            </div>
            <div className="font-mono text-[10px] text-[var(--text-muted)]">
              Δsteps {fmtSigned(lastDiff.steps_delta)} · Δtokens {fmtSigned(lastDiff.tokens_delta)} · Δcost{' '}
              {fmtCost(lastDiff.cost_delta)}
            </div>
            <div className="font-mono text-[10px] text-[var(--text-muted)]">
              同停止原因={String(lastDiff.same_stop_reason)} · 答案相似度={lastDiff.answer_similarity.toFixed(2)}
            </div>
          </div>
        </section>
      )}

      {/* 结果卡片 */}
      {last && !compareMode && (
        <section className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              <Play className="h-3.5 w-3.5 text-[var(--accent)]" />
              <span className="text-xs font-semibold text-[var(--text-primary)]">回放结果</span>
            </div>
            <div className="font-mono text-[10px] text-[var(--text-muted)]">{last.replay_id}</div>
          </div>
          <div className="grid grid-cols-2 gap-1.5 text-[11px]">
            <div>
              <span className="text-[var(--text-muted)]">模型：</span>
              <span className="font-mono text-[var(--text-primary)]">{last.model}</span>
            </div>
            <div>
              <span className="text-[var(--text-muted)]">耗时：</span>
              <span className="font-mono text-[var(--text-primary)]">{fmtDuration(last.duration_ms)}</span>
            </div>
            <div>
              <span className="text-[var(--text-muted)]">步数：</span>
              <span className="font-mono text-[var(--text-primary)]">{last.steps}</span>
            </div>
            <div>
              <span className="text-[var(--text-muted)]">tokens：</span>
              <span className="font-mono text-[var(--text-primary)]">{last.tokens}</span>
            </div>
            <div className="col-span-2">
              <span className="text-[var(--text-muted)]">成本：</span>
              <span className="font-mono text-[var(--text-primary)]">{fmtCost(last.cost_usd)}</span>
            </div>
          </div>
          {last.tool_seq?.length ? (
            <div>
              <div className="text-[10px] text-[var(--text-muted)]">工具序列</div>
              <div className="mt-0.5 flex flex-wrap gap-1">
                {last.tool_seq.map((t, i) => (
                  <span
                    key={`${t}-${i}`}
                    className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-secondary)]"
                  >
                    {i + 1}. {t}
                  </span>
                ))}
              </div>
            </div>
          ) : null}
          {last.files_touched?.length ? (
            <div>
              <div className="text-[10px] text-[var(--text-muted)]">改动文件</div>
              <div className="mt-0.5 space-y-0.5">
                {last.files_touched.map((f) => (
                  <div key={f} className="truncate font-mono text-[10px] text-[var(--text-secondary)]" title={f}>
                    {f}
                  </div>
                ))}
              </div>
            </div>
          ) : null}
          {last.answer ? (
            <div>
              <div className="text-[10px] text-[var(--text-muted)]">回答摘要</div>
              <pre className="mt-0.5 max-h-32 overflow-auto whitespace-pre-wrap break-all rounded bg-[var(--bg-surface)] p-1.5 font-mono text-[10px] text-[var(--text-secondary)]">
                {last.answer}
              </pre>
            </div>
          ) : null}
        </section>
      )}

      {/* 已存回放 */}
      <section className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2">
        <div className="flex items-center gap-1.5">
          <Repeat className="h-3.5 w-3.5 text-[var(--accent)]" />
          <span className="text-xs font-semibold text-[var(--text-primary)]">已存回放</span>
        </div>
        <div className="max-h-56 space-y-1.5 overflow-y-auto">
          {replays.length === 0 ? (
            <div className="py-3 text-center text-[11px] leading-relaxed text-[var(--text-muted)]">还没有回放记录。先在上面选一条轨迹、点「原样回放」，结果会存到这里。</div>
          ) : (
            replays.map((r) => (
              <button
                type="button"
                key={r.replay_id}
                onClick={() => void pickReplay(r.replay_id)}
                className="w-full rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-left hover:border-[var(--accent)] cursor-pointer"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="truncate font-mono text-[11px] font-medium text-[var(--text-primary)]">
                    {r.replay_id}
                  </span>
                  <span className="shrink-0 font-mono text-[10px] text-[var(--text-muted)]">
                    {r.steps}步 · {fmtCost(r.cost_usd)}
                  </span>
                </div>
                <div className="mt-0.5 truncate font-mono text-[10px] text-[var(--text-muted)]">
                  ← {r.origin_run} · {r.model}
                </div>
              </button>
            ))
          )}
        </div>
      </section>
    </div>
  );
}
