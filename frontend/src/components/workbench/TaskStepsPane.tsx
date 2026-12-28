import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronRight,
  FileText,
  PartyPopper,
  X,
} from 'lucide-react';
import { useFlintway } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import { buildTaskProgress, formatElapsed, type TaskStep } from '@/lib/taskSteps';
import { TasksPane } from '@/components/workbench/TasksPane';

/**
 * 右栏「任务」：工作步骤可视化（用户批准的设计稿形态）。
 * 顶部总进度条 + 第 x/y 步 + 已用时；步骤竖线串联——完成打勾变灰、
 * 当前步呼吸圆点高亮、未开始空心圆、等确认琥珀叹号 + 内嵌确认按钮；
 * 每步一句人话，可展开看思考过程（琥珀左竖线引用块，实时追加，
 * 当前步默认展开、完成步默认收起）；失败变红说明原因；
 * 全部完成收结果卡，产物可打开预览。
 */
function StepDot({ step }: { step: TaskStep }) {
  const base =
    'relative z-10 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border text-[10px]';
  switch (step.status) {
    case 'done':
      return (
        <span className={cn(base, 'border-[var(--success)]/50 bg-[var(--success)]/15 text-[var(--success)]')}>
          <svg className="fw-check-draw h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
            <path d="M4 12.5 L9.5 18 L20 6.5" />
          </svg>
        </span>
      );
    case 'skipped':
      return <span className={cn(base, 'border-[var(--border-strong)] bg-[var(--bg-elevated)] text-[var(--text-muted)]')}>–</span>;
    case 'current':
      return (
        <span className={cn(base, 'border-[var(--accent)] bg-[var(--accent-soft)]')}>
          <span className="fw-step-breathe h-2 w-2 rounded-full bg-[var(--accent)]" />
        </span>
      );
    case 'waiting':
      return (
        <span className={cn(base, 'border-[var(--warning)]/60 bg-[var(--warning)]/15 font-bold text-[var(--warning)]')}>
          !
        </span>
      );
    case 'failed':
      return (
        <span className={cn(base, 'border-[var(--danger)]/60 bg-[var(--danger)]/15 text-[var(--danger)]')}>
          <X className="h-3 w-3" />
        </span>
      );
    default:
      return <span className={cn(base, 'border-[var(--border-strong)] bg-[var(--bg-base)]')} />;
  }
}

export function TaskStepsPane() {
  const {
    entries,
    busy,
    liveSteps,
    stepMeta,
    pendingConfirm,
    pendingPlan,
    pendingAsk,
    submitConfirm,
    submitPlan,
    setActiveView,
    previewFile,
    openWorkbenchTab,
  } = useFlintway();
  const [now, setNow] = useState(Date.now());
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});

  useEffect(() => {
    if (!busy) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [busy]);

  const turn = useMemo(() => {
    for (let i = entries.length - 1; i >= 0; i--) {
      const e = entries[i];
      if (e.kind === 'assistant') return e.data;
    }
    return null;
  }, [entries]);

  const waitingReason = pendingConfirm
    ? `等你确认：${pendingConfirm.reason || '这一步需要你点头才能继续'}`
    : pendingPlan
      ? '计划已拟好，等你确认后开始'
      : pendingAsk
        ? '有个问题想问你，回答后继续'
        : undefined;

  const progress = useMemo(
    () => buildTaskProgress({ liveSteps, turn, busy, waitingReason, stepMeta, now }),
    [liveSteps, turn, busy, waitingReason, stepMeta, now]
  );

  if (progress.total === 0) {
    return (
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
        <div className="px-2 py-8 text-center">
          <div className="text-sm font-medium text-[var(--text-primary)]">还没有任务在跑</div>
          <p className="mx-auto mt-2 max-w-[260px] text-xs leading-relaxed text-[var(--text-muted)]">
            在中间跟助理说一件事——比如「帮我把下周去大理的行程排一下」——
            它会先列出步骤清单，每一步做到哪、想了什么，这里都能看到。
          </p>
        </div>
        <div className="mt-2 border-t border-[var(--border-subtle)] pt-3">
          <TasksPane />
        </div>
      </div>
    );
  }

  const elapsed =
    progress.startedAt !== undefined
      ? (busy ? now : progress.finishedAt ?? now) - progress.startedAt
      : 0;
  const pct = progress.total ? Math.round((progress.doneCount / progress.total) * 100) : 0;
  const finished = progress.state === 'done' || progress.state === 'failed' || progress.state === 'aborted';

  const isExpanded = (step: TaskStep) =>
    expanded[step.id] ?? (step.status === 'current' || step.status === 'waiting' || step.status === 'failed');

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto pr-0.5">
      {/* 总进度 */}
      <div className="shrink-0 pb-3">
        <div className="flex items-baseline justify-between gap-2">
          <span className="text-xs font-semibold text-[var(--text-primary)]">
            {progress.state === 'done'
              ? '全部做完了'
              : progress.state === 'failed'
                ? '有一步没做成'
                : progress.state === 'aborted'
                  ? '已停下'
                  : progress.state === 'waiting'
                    ? '等你确认'
                    : '正在帮你做…'}
          </span>
          <span className="text-[11px] text-[var(--text-muted)]">
            第 {progress.currentIndex}/{progress.total} 步 · 已用时 {formatElapsed(elapsed)}
          </span>
        </div>
        <div
          className="mt-2 h-1.5 overflow-hidden rounded-full bg-[var(--bg-muted)]"
          role="progressbar"
          aria-valuenow={pct}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-label="任务总进度"
        >
          <div
            className={cn(
              'h-full rounded-full transition-[width,background-color] duration-500 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]',
              progress.state === 'failed'
                ? 'bg-[var(--danger)]'
                : progress.state === 'waiting'
                  ? 'bg-[var(--warning)]'
                  : 'bg-[var(--accent)]'
            )}
            style={{ width: `${Math.max(pct, progress.state === 'running' ? 4 : 0)}%` }}
          />
        </div>
      </div>

      {/* 步骤竖线串联 */}
      <ol className="relative space-y-1">
        {progress.steps.map((step, idx) => {
          const open = isExpanded(step);
          const hasDetail = Boolean(step.thinking || step.tools.length > 0);
          const isLast = idx === progress.steps.length - 1;
          return (
            <li key={step.id} className="relative flex gap-2.5 pb-3">
              {!isLast && (
                <span
                  aria-hidden
                  className={cn(
                    'absolute left-[9px] top-6 bottom-0 w-px transition-colors duration-300',
                    step.status === 'done' ? 'bg-[var(--success)]/40' : 'bg-[var(--border-subtle)]'
                  )}
                />
              )}
              <StepDot step={step} />
              <div className="min-w-0 flex-1 pt-0.5">
                <button
                  type="button"
                  disabled={!hasDetail}
                  onClick={() => setExpanded((prev) => ({ ...prev, [step.id]: !open }))}
                  className={cn(
                    'flex w-full items-center gap-1 text-left',
                    hasDetail && 'cursor-pointer'
                  )}
                  aria-expanded={hasDetail ? open : undefined}
                >
                  <span
                    className={cn(
                      'min-w-0 flex-1 truncate text-[13px]',
                      step.status === 'done' || step.status === 'skipped'
                        ? 'text-[var(--text-muted)]'
                        : step.status === 'failed'
                          ? 'font-medium text-[var(--danger)]'
                          : step.status === 'current' || step.status === 'waiting'
                            ? 'font-semibold text-[var(--text-primary)]'
                            : 'text-[var(--text-secondary)]'
                    )}
                    title={step.title}
                  >
                    {step.title}
                  </span>
                  {step.durationMs !== undefined && step.durationMs >= 1000 && (
                    <span className="shrink-0 text-[10px] text-[var(--text-muted)]">
                      {formatElapsed(step.durationMs)}
                    </span>
                  )}
                  {hasDetail && (
                    <ChevronDown
                      data-open={open}
                      className="fw-chevron h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]"
                    />
                  )}
                </button>
                <p
                  className={cn(
                    'mt-0.5 text-[11px] leading-relaxed',
                    step.status === 'failed'
                      ? 'text-[var(--danger)]'
                      : step.status === 'waiting'
                        ? 'text-[var(--warning)]'
                        : 'text-[var(--text-muted)]'
                  )}
                >
                  {step.desc}
                </p>

                {step.status === 'waiting' && (
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    {pendingConfirm && (
                      <>
                        <button
                          type="button"
                          onClick={() => void submitConfirm(true)}
                          className="cursor-pointer rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]"
                        >
                          可以，继续
                        </button>
                        <button
                          type="button"
                          onClick={() => void submitConfirm(false)}
                          className="cursor-pointer rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
                        >
                          不行，停下
                        </button>
                      </>
                    )}
                    {pendingPlan && (
                      <>
                        <button
                          type="button"
                          onClick={() => void submitPlan(true, '')}
                          className="cursor-pointer rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]"
                        >
                          就按这个计划来
                        </button>
                        <button
                          type="button"
                          onClick={() => setActiveView('chat')}
                          className="cursor-pointer rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
                        >
                          去对话里改
                        </button>
                      </>
                    )}
                    {pendingAsk && (
                      <button
                        type="button"
                        onClick={() => setActiveView('chat')}
                        className="cursor-pointer rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]"
                      >
                        去回答问题
                      </button>
                    )}
                  </div>
                )}

                {hasDetail && (
                  <div className="fw-expand" data-open={open} aria-hidden={!open}>
                    <div>
                      <div className="mt-2 space-y-2">
                    {step.thinking && (
                      <blockquote className="whitespace-pre-wrap break-words border-l-2 border-[var(--warning)]/70 bg-[var(--warning)]/5 py-1.5 pl-2.5 pr-2 text-[11px] leading-relaxed text-[var(--text-secondary)]">
                        {step.thinking}
                      </blockquote>
                    )}
                    {step.tools.length > 0 && (
                      <ul className="space-y-1">
                        {step.tools.map((t) => (
                          <li
                            key={t.id}
                            className="flex items-center gap-1.5 rounded-md bg-[var(--bg-base)] px-2 py-1 text-[11px] text-[var(--text-secondary)]"
                          >
                            {t.phase === 'done' ? (
                              <Check className="h-3 w-3 shrink-0 text-[var(--success)]" />
                            ) : t.phase === 'error' || t.phase === 'denied' ? (
                              <AlertTriangle className="h-3 w-3 shrink-0 text-[var(--danger)]" />
                            ) : (
                              <span className="fw-step-breathe h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--accent)]" />
                            )}
                            <span className="min-w-0 flex-1 truncate" title={t.target || t.label}>
                              {t.label}
                              {t.target ? <span className="text-[var(--text-muted)]"> · {t.target}</span> : null}
                            </span>
                            {t.durationMs !== undefined && t.durationMs >= 100 && (
                              <span className="shrink-0 text-[10px] text-[var(--text-muted)]">
                                {formatElapsed(t.durationMs)}
                              </span>
                            )}
                          </li>
                        ))}
                      </ul>
                    )}
                      </div>
                    </div>
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ol>

      {/* 结果卡 */}
      {finished && (
        <section
          aria-label="结果"
          className={cn(
            'fw-msg-in mt-1 shrink-0 rounded-xl border p-3.5',
            progress.state === 'done'
              ? 'border-[var(--success)]/40 bg-[var(--success)]/8'
              : 'border-[var(--border-subtle)] bg-[var(--bg-base)]'
          )}
        >
          <div className="flex items-center gap-2 text-[13px] font-semibold text-[var(--text-primary)]">
            {progress.state === 'done' ? (
              <>
                <PartyPopper className="h-4 w-4 text-[var(--success)]" /> 做完了
              </>
            ) : progress.state === 'failed' ? (
              <>
                <AlertTriangle className="h-4 w-4 text-[var(--danger)]" /> 没完全做成
              </>
            ) : (
              '已停下'
            )}
            <span className="ml-auto text-[11px] font-normal text-[var(--text-muted)]">
              共用时 {formatElapsed(elapsed)}
            </span>
          </div>
          {progress.resultExcerpt && (
            <p className="mt-1.5 line-clamp-3 text-xs leading-relaxed text-[var(--text-secondary)]">
              {progress.resultExcerpt}
            </p>
          )}
          {progress.artifacts.length > 0 && (
            <div className="mt-2.5 space-y-1.5">
              <div className="text-[11px] font-medium text-[var(--text-muted)]">做出的东西</div>
              {progress.artifacts.map((path) => (
                <button
                  key={path}
                  type="button"
                  onClick={() => {
                    void previewFile(path);
                    openWorkbenchTab('preview');
                  }}
                  className="flex w-full cursor-pointer items-center gap-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-left text-xs text-[var(--text-primary)] hover:border-[var(--accent)]/50"
                  title={path}
                >
                  <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
                  <span className="min-w-0 flex-1 truncate">{path.split(/[\\/]/).pop() || path}</span>
                  <span className="shrink-0 text-[10px] text-[var(--text-muted)]">打开预览</span>
                </button>
              ))}
            </div>
          )}
          <button
            type="button"
            onClick={() => openWorkbenchTab('preview')}
            className="mt-2.5 cursor-pointer text-[11px] font-medium text-[var(--accent-hover)] hover:underline"
          >
            在「预览」里看完整成果 →
          </button>
        </section>
      )}
    </div>
  );
}
