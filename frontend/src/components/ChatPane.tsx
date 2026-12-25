import { useEffect, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowDown,
  Bot,
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  FlaskConical,
  FileText,
  History,
  ListTodo,
  Loader2,
  RotateCcw,
  ShieldCheck,
  ShieldAlert,
  Sparkles,
  User,
  Wrench,
  XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import { useFlintway } from '@/store/useFlintwayStore';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import { cn, extractToolFileTarget, fmtStepDur, formatMaybeJSON, summarizeOutput, toolMeta } from '@/lib/utils';
import type { AssistantTurnData, DryRunNoticeData, ToolGroup, UserMessageData } from '@/lib/types';

const QUICK_PROMPTS = [
  {
    title: '代码库架构导览',
    desc: '自动检索项目文件并汇总核心链路',
    prompt: '用 find_files 和 grep_search 梳理当前项目的核心架构与模块分工。',
  },
  {
    title: '运行全量测试',
    desc: '审批后执行受控测试并解读报告',
    prompt: '帮我运行 go test ./... 并分析所有测试结果。',
  },
  {
    title: '带任务清单的深度巡检',
    desc: '实时展示 Live Task Checklist 推进进度',
    prompt: '请先使用 update_steps 制定 4 步计划，然后检查 server/ 和 agent/ 是否有潜在边界问题。',
  },
  {
    title: '知识库检索问答',
    desc: '按需调用 search_knowledge 获取依据',
    prompt: '检索本地知识库，说明 Flintway 的工具安全与权限机制。',
  },
];

function ToolGroupRow({ group }: { group: ToolGroup }) {
  const { previewFile } = useFlintway();
  const [expanded, setExpanded] = useState(false);

  const calls = group.calls;
  let phase: 'start' | 'confirm' | 'error' | 'denied' | 'done' = 'done';
  if (calls.some((c) => c.phase === 'confirm')) phase = 'confirm';
  else if (calls.some((c) => c.phase === 'start')) phase = 'start';
  else if (calls.some((c) => c.phase === 'error')) phase = 'error';
  else if (calls.some((c) => c.phase === 'denied')) phase = 'denied';

  const totalMs = calls.reduce((acc, c) => acc + (c.durationMs || 0), 0);
  const lastBrief = [...calls].reverse().find((c) => c.brief)?.brief || group.filePath || '';
  const isFilePreview =
    (group.name === 'read_file' || group.name === 'file_info') &&
    Boolean(group.filePath) &&
    phase !== 'error' &&
    phase !== 'denied';

  const handleRowClick = () => {
    if (isFilePreview && group.filePath) {
      const lastCall = calls[calls.length - 1];
      const target = extractToolFileTarget(group.name, lastCall?.arguments);
      void previewFile(group.filePath, {
        startLine: target?.startLine,
        endLine: target?.endLine,
      });
      return;
    }
    setExpanded((v) => !v);
  };

  return (
    <div
      className={cn(
        'rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] transition-colors',
        phase === 'error' && 'border-red-500/30 bg-red-500/5',
        phase === 'denied' && 'border-amber-500/30 bg-amber-500/5'
      )}
    >
      <button
        type="button"
        onClick={handleRowClick}
        className="flex w-full items-center justify-between gap-2 px-2.5 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)] cursor-pointer"
      >
        <div className="flex min-w-0 items-center gap-2">
          {phase === 'start' && <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--accent)]" />}
          {phase === 'confirm' && <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-amber-400" />}
          {phase === 'done' && <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-400" />}
          {phase === 'error' && <XCircle className="h-3.5 w-3.5 shrink-0 text-red-400" />}
          {phase === 'denied' && <AlertCircle className="h-3.5 w-3.5 shrink-0 text-amber-400" />}

          <span className="font-medium text-[var(--text-primary)]">{toolMeta(group.name).label}</span>
          {calls.length > 1 && (
            <span className="rounded bg-[var(--bg-elevated)] px-1 py-0.5 font-mono text-[10px] text-[var(--text-secondary)]">
              ×{calls.length}
            </span>
          )}
          {lastBrief && (
            <span className="truncate font-mono text-[11px] text-[var(--text-muted)]">
              {lastBrief}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-2 text-[11px] text-[var(--text-muted)]">
          <span className="font-mono">
            {phase === 'start'
              ? '执行中'
              : phase === 'confirm'
              ? '待审批'
              : phase === 'denied'
              ? '已拒绝'
              : phase === 'error'
              ? '失败'
              : fmtStepDur(totalMs)}
          </span>
          {isFilePreview ? (
            <FileText className="h-3 w-3 text-[var(--accent)]" />
          ) : expanded ? (
            <ChevronDown className="h-3 w-3" />
          ) : (
            <ChevronRight className="h-3 w-3" />
          )}
        </div>
      </button>

      {expanded && (
        <div className="border-t border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 space-y-2 text-[11px]">
          {calls.map((c, idx) => (
            <div key={c.id || idx} className="space-y-1">
              <div className="font-mono text-[10px] text-[var(--text-muted)]">参数</div>
              <pre className="max-h-40 overflow-auto rounded bg-[var(--bg-elevated)] p-2 font-mono text-[11px] text-[var(--text-secondary)]">
                {formatMaybeJSON(c.arguments || '{}')}
              </pre>
              {c.detail && (
                <>
                  <div className="font-mono text-[10px] text-[var(--text-muted)]">输出</div>
                  <pre className="max-h-44 overflow-auto rounded bg-[var(--bg-elevated)] p-2 font-mono text-[11px] text-[var(--text-secondary)] whitespace-pre-wrap">
                    {summarizeOutput(c.detail, 12, 1200)}
                  </pre>
                </>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function UserBubble({ data }: { data: UserMessageData }) {
  const { rollbackToTurn, busy } = useFlintway();
  return (
    <div className="group flex justify-end">
      <div className="max-w-[82%] space-y-1.5">
        <div className="flex items-center justify-end gap-2 text-[11px] text-[var(--text-muted)]">
          {!busy && (
            <button
              type="button"
              onClick={() => void rollbackToTurn(data.turnIndex)}
              title="回退到此轮次之前"
              className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 opacity-0 transition-opacity hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] group-hover:opacity-100 cursor-pointer"
            >
              <History className="h-3 w-3" /> 回退
            </button>
          )}
          <span className="flex items-center gap-1">
            你 <User className="h-3 w-3" />
          </span>
        </div>
        <div className="rounded-2xl rounded-tr-sm border border-[var(--accent)]/25 bg-[var(--accent-soft)] px-3.5 py-2.5 text-[13px] text-[var(--text-primary)] whitespace-pre-wrap break-words">
          {data.content}
        </div>
        {data.attachments?.length > 0 && (
          <div className="flex flex-wrap justify-end gap-1.5">
            {data.attachments.map((att, i) =>
              att.mime?.startsWith('image/') ? (
                <img
                  key={i}
                  src={att.url}
                  alt={att.name || 'attachment'}
                  className="h-16 w-16 rounded-lg border border-[var(--border-subtle)] object-cover"
                />
              ) : (
                <span
                  key={i}
                  className="inline-flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)]"
                >
                  <FileText className="h-3 w-3" />
                  {att.name || '附件'}
                </span>
              )
            )}
          </div>
        )}
      </div>
    </div>
  );
}

// 预演事务通知条：暂存 / 提交 / 验证 / 回滚，来自 /api/native/events 的 dryrun 事件，
// 与聊天轮次解耦（侧栏点"提交并验证"也会出现在这里）。
function DryRunNotice({ data }: { data: DryRunNoticeData }) {
  const ev = data.event;
  const tone =
    ev.phase === 'rollback'
      ? 'border-red-500/30 bg-red-500/10 text-red-300'
      : ev.phase === 'committed' || (ev.phase === 'verify' && ev.verify?.ok)
        ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
        : ev.phase === 'verify'
          ? 'border-red-500/30 bg-red-500/10 text-red-300'
          : 'border-sky-500/30 bg-sky-500/10 text-sky-300';
  const Icon =
    ev.phase === 'rollback' || (ev.phase === 'verify' && !ev.verify?.ok)
      ? ShieldAlert
      : ev.phase === 'committed' || (ev.phase === 'verify' && ev.verify?.ok)
        ? ShieldCheck
        : FlaskConical;
  const n = ev.commit_count ?? ev.staged?.length ?? 0;
  const title =
    ev.phase === 'staged'
      ? `预演暂存 +1（${ev.staged?.[0]?.tool ?? 'tool'}）`
      : ev.phase === 'committing'
        ? `预演提交：开始执行 ${n} 项暂存操作`
        : ev.phase === 'verify'
          ? ev.verify?.ok
            ? `提交验证通过（${ev.verify.duration_ms}ms）`
            : `提交验证失败（exit ${ev.verify?.exit_code ?? '-'}，${ev.verify?.duration_ms ?? 0}ms）`
          : ev.phase === 'rollback'
            ? `验证失败，已回滚 ${ev.rollback_details?.length ?? 0} 个文件`
            : `预演提交完成：${n} 项已写入`;
  return (
    <div className="flex justify-center">
      <div className={cn('flex max-w-[90%] flex-col gap-1 rounded-lg border px-2.5 py-1.5 text-[11px]', tone)}>
        <div className="flex items-center gap-1.5">
          <Icon className="h-3.5 w-3.5 shrink-0" />
          <span>{title}</span>
        </div>
        {(ev.rollback_errors?.length ?? 0) > 0 && (
          <ul className="ml-5 list-disc text-[10.5px] opacity-90">
            {ev.rollback_errors!.map((e, i) => (
              <li key={i}>{e}</li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

function AssistantBubble({ data }: { data: AssistantTurnData }) {
  const { sendMessage, busy } = useFlintway();
  const [reasonOpen, setReasonOpen] = useState(false);
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    void navigator.clipboard.writeText(data.content || '');
    setCopied(true);
    toast.success('已复制回复内容');
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className={cn('group flex items-start gap-2.5', data.interrupted && 'opacity-60')}>
      <div className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--accent-hover)]">
        <Bot className="h-3.5 w-3.5" />
      </div>
      <div className="min-w-0 flex-1 space-y-2">
        {/* Reasoning Block */}
        {data.reasoning && (
          <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)]">
            <button
              type="button"
              onClick={() => setReasonOpen((v) => !v)}
              className="flex w-full items-center justify-between px-2.5 py-1.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
            >
              <span className="flex items-center gap-1.5 font-medium">
                <Brain className="h-3.5 w-3.5 text-[var(--accent)]" />
                深度思考过程
              </span>
              {reasonOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
            </button>
            {reasonOpen && (
              <div className="border-t border-[var(--border-subtle)] px-3 py-2 text-xs leading-relaxed text-[var(--text-muted)] whitespace-pre-wrap">
                {data.reasoning}
              </div>
            )}
          </div>
        )}

        {/* Retry / Failover notices */}
        {data.retries.map((r) => (
          <div
            key={r.id}
            className="flex items-center gap-1.5 rounded-md border border-amber-500/30 bg-amber-500/10 px-2.5 py-1 text-[11px] text-amber-300"
          >
            <AlertCircle className="h-3.5 w-3.5 shrink-0" />
            <span>{r.message}</span>
          </div>
        ))}

        {/* Tool Groups */}
        {data.toolGroups.length > 0 && (
          <div className="space-y-1.5">
            {data.toolGroups.map((grp) => (
              <ToolGroupRow key={grp.key} group={grp} />
            ))}
          </div>
        )}

        {/* Main Content */}
        {data.content ? (
          <MarkdownRenderer content={data.content} streaming={data.status === 'streaming'} />
        ) : data.status === 'streaming' ? (
          <div className="flex items-center gap-2 py-1 text-xs text-[var(--text-muted)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--accent)]" />
            <span>思考与编排中…</span>
          </div>
        ) : null}

        {data.status === 'error' && data.error && (
          <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-400">
            {data.error}
          </div>
        )}

        {data.status === 'aborted' && (
          <div className="inline-flex items-center gap-1.5 text-[11px] text-[var(--text-muted)]">
            <span>{data.interrupted ? '已被主人模式打断，已切换至新回答' : '已停止生成'}</span>
          </div>
        )}

        {/* Actions */}
        {data.status !== 'streaming' && (
          <div className="flex items-center gap-1.5 pt-0.5 opacity-0 transition-opacity group-hover:opacity-100">
            {data.content && (
              <button
                type="button"
                onClick={handleCopy}
                className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                {copied ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
                <span>复制</span>
              </button>
            )}
            {data.promptForRetry && !busy && (
              <button
                type="button"
                onClick={() => void sendMessage(data.promptForRetry)}
                className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <RotateCcw className="h-3 w-3" />
                <span>重试</span>
              </button>
            )}
            {data.finishedAt && (
              <span className="ml-auto font-mono text-[10px] text-[var(--text-muted)]">
                {fmtStepDur(data.finishedAt - data.startedAt)}
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

export function ChatPane() {
  const {
    caps,
    sessions,
    sessionTabs,
    currentSessionId,
    switchSession,
    liveSteps,
    entries,
    sendMessage,
  } = useFlintway();

  const [stepsOpen, setStepsOpen] = useState(true);
  const [autoScroll, setAutoScroll] = useState(true);
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const scrollToBottom = () => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  };

  useEffect(() => {
    if (autoScroll) scrollToBottom();
  }, [entries, autoScroll]);

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const near = el.scrollHeight - el.scrollTop - el.clientHeight < 90;
    setAutoScroll(near);
  };

  const visibleTabs = sessionTabs.filter((id) => sessions.some((s) => s.id === id));

  return (
    <div className="relative flex flex-1 flex-col overflow-hidden bg-[var(--bg-base)]">
      {/* Desktop Session Tabs */}
      {caps.appExtra && visibleTabs.length > 0 && (
        <div className="flex h-8 shrink-0 items-center gap-1 overflow-x-auto border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2">
          {visibleTabs.map((id) => {
            const s = sessions.find((x) => x.id === id);
            const active = id === currentSessionId;
            return (
              <button
                key={id}
                type="button"
                onClick={() => void switchSession(id)}
                className={cn(
                  'max-w-[160px] truncate rounded-md px-2.5 py-1 text-[11px] transition-colors cursor-pointer',
                  active
                    ? 'bg-[var(--bg-elevated)] font-medium text-[var(--text-primary)] border border-[var(--border-subtle)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                )}
              >
                {s?.title || id}
              </button>
            );
          })}
        </div>
      )}

      {/* Live Steps Bar */}
      {liveSteps.length > 0 && (
        <div className="shrink-0 border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-4 py-1.5">
          <button
            type="button"
            onClick={() => setStepsOpen((v) => !v)}
            className="flex w-full items-center justify-between text-xs font-medium text-[var(--text-secondary)] cursor-pointer"
          >
            <span className="flex items-center gap-1.5">
              <ListTodo className="h-3.5 w-3.5 text-[var(--accent)]" />
              <span>
                任务进度 ({liveSteps.filter((s) => s.status === 'done').length}/{liveSteps.length})
              </span>
            </span>
            {stepsOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
          </button>
          {stepsOpen && (
            <div className="mt-1.5 grid gap-1 pb-1">
              {liveSteps.map((st, idx) => (
                <div key={idx} className="flex items-center gap-2 text-xs">
                  {st.status === 'done' ? (
                    <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-400" />
                  ) : st.status === 'in_progress' ? (
                    <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--accent)]" />
                  ) : st.status === 'failed' ? (
                    <XCircle className="h-3.5 w-3.5 shrink-0 text-red-400" />
                  ) : (
                    <span className="h-3.5 w-3.5 shrink-0 rounded-full border border-[var(--border-strong)]" />
                  )}
                  <span
                    className={cn(
                      st.status === 'done'
                        ? 'text-[var(--text-muted)] line-through'
                        : st.status === 'in_progress'
                        ? 'font-medium text-[var(--text-primary)]'
                        : 'text-[var(--text-secondary)]'
                    )}
                  >
                    {st.title || st.text || `步骤 ${idx + 1}`}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Chat Scroll Area */}
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        className="flex-1 overflow-y-auto px-4 py-6"
      >
        <div className="mx-auto max-w-3xl space-y-6">
          {entries.length === 0 ? (
            <section className="flex flex-col items-center justify-center py-12 text-center">
              <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] shadow-sm">
                <img src="/brand.svg" alt="Flintway" className="h-7 w-7 object-contain" />
              </div>
              <div className="mb-1.5 flex items-center gap-1.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-0.5 text-[11px] font-medium text-[var(--text-secondary)]">
                <Sparkles className="h-3 w-3 text-[var(--accent)]" />
                <span>Flintway · Agentic Workspace</span>
              </div>
              <h1 className="mt-2 text-xl font-semibold tracking-tight text-[var(--text-primary)]">
                想一起构建或排查什么？
              </h1>
              <p className="mt-1.5 max-w-md text-xs leading-relaxed text-[var(--text-muted)]">
                输入 <code className="rounded bg-[var(--bg-elevated)] px-1 py-0.5 font-mono">@文件名</code>{' '}
                引用工作区文件，输入{' '}
                <code className="rounded bg-[var(--bg-elevated)] px-1 py-0.5 font-mono">/</code>{' '}
                使用快捷指令，按{' '}
                <code className="rounded bg-[var(--bg-elevated)] px-1 py-0.5 font-mono">Ctrl+Shift+P</code>{' '}
                打开命令面板。
              </p>

              <div className="mt-7 grid w-full grid-cols-1 gap-2.5 sm:grid-cols-2">
                {QUICK_PROMPTS.map((card) => (
                  <button
                    key={card.title}
                    type="button"
                    onClick={() => void sendMessage(card.prompt)}
                    className="group rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-3.5 text-left transition-all hover:border-[var(--accent)]/50 hover:bg-[var(--bg-elevated)] cursor-pointer"
                  >
                    <div className="flex items-center justify-between text-xs font-medium text-[var(--text-primary)]">
                      <span>{card.title}</span>
                      <Wrench className="h-3.5 w-3.5 text-[var(--text-muted)] transition-colors group-hover:text-[var(--accent)]" />
                    </div>
                    <div className="mt-1 text-[11px] text-[var(--text-muted)]">{card.desc}</div>
                  </button>
                ))}
              </div>
            </section>
          ) : (
            entries.map((entry) => {
              if (entry.kind === 'dryrun') {
                return <DryRunNotice key={entry.data.id} data={entry.data} />;
              }
              return entry.kind === 'user' ? (
                <UserBubble key={entry.data.id} data={entry.data} />
              ) : (
                <AssistantBubble key={entry.data.id} data={entry.data} />
              );
            })
          )}
        </div>
      </div>

      {!autoScroll && entries.length > 0 && (
        <button
          type="button"
          onClick={() => {
            setAutoScroll(true);
            scrollToBottom();
          }}
          title="回到底部"
          className="absolute bottom-4 right-5 flex h-8 w-8 items-center justify-center rounded-full border border-[var(--border-subtle)] bg-[var(--bg-surface)] text-[var(--text-secondary)] shadow-lg hover:bg-[var(--bg-elevated)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <ArrowDown className="h-4 w-4" />
        </button>
      )}
    </div>
  );
}
