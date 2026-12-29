import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowDown,
  Atom,
  BookOpen,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Copy,
  Cpu,
  FlaskConical,
  FileText,
  Globe,
  History,
  ListTodo,
  Loader2,
  PenLine,
  RotateCcw,
  Search,
  ShieldCheck,
  ShieldAlert,
  User,
  Wifi,
  XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import { useFlintway } from '@/store/useFlintwayStore';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import { ComposerDock } from '@/components/ComposerDock';
import {
  AskUserCard,
  BatchPreviewCard,
  ConfirmCard,
  PlanApprovalCard,
  ProactiveCard,
  ApprovalRecordCard,
} from '@/components/ApprovalCards';
import { InterviewCard } from '@/components/InterviewCard';
import { DotNav } from '@/components/DotNav';
import type { DotQuestion } from '@/components/DotNav';
import { FlintLogo } from '@/components/FlintLogo';
import { cn, fmtStepDur, formatMaybeJSON, humanizeSessionTitle, summarizeOutput, toolMeta } from '@/lib/utils';
import type { AssistantTurnData, DryRunNoticeData, ToolGroup, UserMessageData } from '@/lib/types';

const QUICK_PROMPTS = [
  {
    title: '规划今日待办与节奏',
    desc: '结合个人记忆梳理今天最重要的三件事',
    prompt: '帮我梳理今天的待办清单与优先级安排，给出可执行的推进节奏。',
    icon: ListTodo,
  },
  {
    title: '联网深研与方案对比',
    desc: '自动搜集最新资料并用表格总结差异',
    prompt: '帮我联网搜索并对比以下主题的核心差异，用 Markdown 表格给出结论：',
    icon: Globe,
  },
  {
    title: '本地文档提炼与问答',
    desc: '直接把文件拖进窗口，秒出重点与结论',
    prompt: '请帮我阅读并提炼本地文档的核心结论、关键数据与行动项：',
    icon: BookOpen,
  },
  {
    title: '深度写作与思路润色',
    desc: '起草邮件、方案、周报或精炼表达',
    prompt: '请帮我起草一份结构清晰、语言精炼的文稿，主题是：',
    icon: PenLine,
  },
];

function getEditorialGreeting(): string {
  const h = new Date().getHours();
  if (h < 6) return '夜深了，今天想一起梳理点什么？';
  if (h < 12) return '上午好，今天想先搞定什么？';
  if (h < 18) return '下午好，有什么可以帮你的？';
  return '晚上好，今天想聊点什么？';
}

function fmtZhElapsed(ms: number): string {
  const totalSec = Math.max(1, Math.round(ms / 1000));
  if (totalSec < 60) return `${totalSec}秒`;
  const min = Math.floor(totalSec / 60);
  const sec = totalSec % 60;
  return sec > 0 ? `${min}分${sec}秒` : `${min}分`;
}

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
      void previewFile(group.filePath, {
        startLine: group.startLine ?? lastCall?.startLine ?? null,
        endLine: group.endLine ?? lastCall?.endLine ?? null,
      });
      return;
    }
    setExpanded((v) => !v);
  };

  return (
    <div
      className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] transition-colors"
    >
      <button
        type="button"
        onClick={handleRowClick}
        className="flex w-full items-center justify-between gap-2 px-2.5 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)] cursor-pointer"
      >
        <div className="flex min-w-0 items-center gap-2">
          {phase === 'start' && <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--accent)]" />}
          {phase === 'confirm' && <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />}
          {phase === 'done' && <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-[var(--success)]" />}
          {phase === 'error' && <XCircle className="h-3.5 w-3.5 shrink-0 text-[var(--danger)]" />}
          {phase === 'denied' && <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warning)]" />}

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
            <FileText className="h-3 w-3 text-[var(--text-muted)]" />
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
    <div className="fw-msg-in group w-full" data-dotnav-anchor={data.id}>
      <div className="flex w-full flex-col items-start space-y-2">
        <div className="w-full rounded-2xl bg-[var(--bg-user-bubble)] px-4 py-3 text-[14px] leading-relaxed text-[var(--text-primary)] whitespace-pre-wrap break-words">
          {data.content}
        </div>
        {data.attachments?.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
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
        <div className="flex items-center gap-2 px-1 text-[11px] text-[var(--text-muted)]">
          <span className="inline-flex items-center gap-1">
            <User className="h-3 w-3" /> 你
          </span>
          {!busy && (
            <button
              type="button"
              onClick={() => void rollbackToTurn(data.turnIndex)}
              title="回退到此轮次之前"
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 opacity-0 transition-opacity hover:bg-[var(--bg-hover)] hover:text-[var(--accent)] group-hover:opacity-100 cursor-pointer"
            >
              <History className="h-3 w-3" /> 回退
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

// 预演事务通知条：暂存 / 提交 / 验证 / 回滚，来自 /api/native/events 的 dryrun 事件，
// 与聊天轮次解耦（侧栏点"提交并验证"也会出现在这里）。
function DryRunNotice({ data }: { data: DryRunNoticeData }) {
  const ev = data.event;
  const iconTone =
    ev.phase === 'rollback' || (ev.phase === 'verify' && !ev.verify?.ok)
      ? 'text-[var(--danger)]'
      : ev.phase === 'committed' || (ev.phase === 'verify' && ev.verify?.ok)
        ? 'text-[var(--success)]'
        : 'text-[var(--accent)]';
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
      <div className="flex max-w-[90%] flex-col gap-1 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-[11px] text-[var(--text-secondary)]">
        <div className="flex items-center gap-1.5">
          <Icon className={cn('h-3.5 w-3.5 shrink-0', iconTone)} />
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

function ProcessTimeline({ data }: { data: AssistantTurnData }) {
  const hasReasoning = Boolean(data.reasoning?.trim());
  const toolCount = data.toolGroups.length;
  const isStreaming = data.status === 'streaming';
  const isWorking = isStreaming && !data.content;

  const [open, setOpen] = useState(isWorking);
  const [toolsExpanded, setToolsExpanded] = useState(false);
  const [nowTick, setNowTick] = useState(() => Date.now());
  const userToggledRef = useRef(false);

  useEffect(() => {
    if (!isStreaming) return;
    const timer = window.setInterval(() => setNowTick(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [isStreaming]);

  useEffect(() => {
    if (userToggledRef.current) return;
    if (isWorking) {
      setOpen(true);
    } else if (!isStreaming) {
      setOpen(false);
    }
  }, [isWorking, isStreaming]);

  const totalToolMs = useMemo(
    () =>
      data.toolGroups.reduce(
        (acc, g) => acc + g.calls.reduce((s, c) => s + (c.durationMs || 0), 0),
        0
      ),
    [data.toolGroups]
  );

  const elapsedMs = useMemo(() => {
    if (isStreaming && data.startedAt) return Math.max(0, nowTick - data.startedAt);
    if (data.finishedAt && data.startedAt && data.finishedAt > data.startedAt) {
      return data.finishedAt - data.startedAt;
    }
    return totalToolMs;
  }, [isStreaming, nowTick, data.startedAt, data.finishedAt, totalToolMs]);

  const activeGroup = useMemo(
    () => [...data.toolGroups].reverse().find((g) => g.calls.some((c) => c.phase === 'start')),
    [data.toolGroups]
  );

  const hasError = useMemo(
    () => data.toolGroups.some((g) => g.calls.some((c) => c.phase === 'error')),
    [data.toolGroups]
  );

  const mergedToolSummary = useMemo(() => {
    if (data.toolGroups.length === 0) return '';
    if (activeGroup) {
      const meta = toolMeta(activeGroup.name);
      const brief = [...activeGroup.calls].reverse().find((c) => c.brief)?.brief;
      return brief ? `正在${meta.label} · ${brief}` : `正在${meta.label}…`;
    }
    const uniqueLabels: string[] = [];
    for (const g of data.toolGroups) {
      const label = toolMeta(g.name).label;
      if (!uniqueLabels.includes(label)) uniqueLabels.push(label);
    }
    const shown = uniqueLabels.slice(0, 3).map((l) => (l.startsWith('已') ? l : `已${l}`));
    const suffix = uniqueLabels.length > 3 || data.toolGroups.length > 3 ? '等' : '';
    return `${shown.join('，')}${suffix}`;
  }, [data.toolGroups, activeGroup]);

  const headerText = useMemo(() => {
    if (isWorking) {
      if (activeGroup) {
        const meta = toolMeta(activeGroup.name);
        return elapsedMs >= 1000
          ? `正在${meta.label}，已用时 ${fmtZhElapsed(elapsedMs)}`
          : `正在${meta.label}…`;
      }
      return elapsedMs >= 1000
        ? `深度思考中，已用时 ${fmtZhElapsed(elapsedMs)}`
        : '深度思考中…';
    }
    if (elapsedMs >= 1000) return `已完成，用时 ${fmtZhElapsed(elapsedMs)}`;
    return '已完成分析';
  }, [isWorking, activeGroup, elapsedMs]);

  return (
    <div className="mb-3">
      <button
        type="button"
        onClick={() => {
          userToggledRef.current = true;
          setOpen((v) => !v);
        }}
        className={cn(
          'group/hdr inline-flex items-center gap-1.5 py-0.5 text-[13px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)] cursor-pointer',
          hasError && !isWorking && 'text-[var(--danger)]'
        )}
      >
        <span className={cn('tabular-nums', isWorking && 'fw-thinking-shimmer text-[var(--text-secondary)]')}>
          {headerText}
        </span>
        <span className="text-[var(--text-muted)]/80 group-hover/hdr:text-[var(--text-primary)]">
          {open ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
        </span>
      </button>

      {open && (
        <div className="fw-msg-in mt-2 border-y border-[var(--border-subtle)]/75 py-3 space-y-2.5 text-[13px]">
          {hasReasoning && (
            <div className="space-y-2">
              <div className="flex items-center gap-2 text-[var(--text-muted)]">
                <Atom className={cn('h-3.5 w-3.5 shrink-0', isWorking && 'animate-spin [animation-duration:6s] text-[var(--accent)]')} />
                <span>{isWorking ? '正在分析…' : '已完成分析'}</span>
              </div>
              <div className="max-h-72 overflow-y-auto border-l-2 border-[var(--border-subtle)]/90 pl-3 whitespace-pre-wrap text-[12.5px] leading-[1.68] text-[var(--text-muted)]/85">
                {data.reasoning}
              </div>
            </div>
          )}

          {toolCount > 0 && (
            <div className="space-y-1">
              <button
                type="button"
                onClick={() => setToolsExpanded((v) => !v)}
                className="group/tools flex w-full items-center gap-2 rounded-md py-0.5 text-left text-[13px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)] cursor-pointer"
              >
                {activeGroup ? (
                  <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--accent)]" />
                ) : (
                  <Search className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                )}
                <span className="min-w-0 truncate">{mergedToolSummary}</span>
                {totalToolMs > 0 && !activeGroup && (
                  <span className="shrink-0 font-mono text-[11px] tabular-nums text-[var(--text-muted)]/80">
                    · {fmtStepDur(totalToolMs)}
                  </span>
                )}
                <span className="ml-auto shrink-0 text-[var(--text-muted)]/70 group-hover/tools:text-[var(--text-primary)]">
                  {toolsExpanded ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                </span>
              </button>
              {toolsExpanded && (
                <div className="fw-msg-in pl-4 pt-1 space-y-1.5">
                  {data.toolGroups.map((grp) => (
                    <ToolGroupRow key={grp.key} group={grp} />
                  ))}
                </div>
              )}
            </div>
          )}

          {data.retries.length > 0 && (
            <div className="space-y-1">
              {data.retries.map((r) => (
                <div key={r.id} className="flex items-center gap-2 text-[13px] text-[var(--text-muted)]">
                  <Wifi className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                  <span className="leading-snug">{r.message}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function AssistantBubble({ data }: { data: AssistantTurnData }) {
  const { sendMessage, busy } = useFlintway();
  const [copied, setCopied] = useState(false);
  const hasProcess = Boolean(data.reasoning?.trim() || data.toolGroups.length > 0 || data.retries.length > 0);

  const handleCopy = () => {
    void navigator.clipboard.writeText(data.content || '');
    setCopied(true);
    toast.success('已复制回复内容');
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className={cn('fw-msg-in group flex items-start gap-2.5', data.interrupted && 'opacity-60')}>
      <div className="fw-logo-trigger mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center text-[var(--text-primary)]">
        <FlintLogo className="h-5 w-5" active={data.status === 'streaming'} interactive />
      </div>
      <div className="min-w-0 flex-1 space-y-2">
        {hasProcess && <ProcessTimeline data={data} />}

        {/* Main Content */}
        {data.content ? (
          <MarkdownRenderer content={data.content} streaming={data.status === 'streaming'} />
        ) : data.status === 'streaming' && !hasProcess ? (
          <div className="flex items-center gap-2 py-1 text-xs text-[var(--text-muted)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--accent)]" />
            <span className="fw-thinking-shimmer font-medium">思考与检索中…</span>
          </div>
        ) : null}

        {data.status === 'error' && data.error && (
          <div className="flex items-start gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2 text-xs text-[var(--text-secondary)]">
            <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--danger)]" />
            <span>{data.error}</span>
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
                {copied ? <Check className="h-3 w-3 text-[var(--success)]" /> : <Copy className="h-3 w-3" />}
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
    currentModel,
    openSettings,
    openWorkbenchTab,
    switchSession,
    liveSteps,
    entries,
    sendMessage,
    interview,
    pendingConfirm,
    pendingPlan,
    pendingAsk,
  } = useFlintway();

  const [autoScroll, setAutoScroll] = useState(true);
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const scrollToBottom = () => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  };

  useEffect(() => {
    if (autoScroll) scrollToBottom();
  }, [entries, autoScroll, interview, pendingConfirm, pendingPlan, pendingAsk]);

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const near = el.scrollHeight - el.scrollTop - el.clientHeight < 90;
    setAutoScroll(near);
  };

  const visibleTabs = sessionTabs.filter((id) => sessions.some((s) => s.id === id));
  // 同名标签消歧：多个「新对话」标序号；当前标签自动滚入可视区
  const tabLabels = useMemo(() => {
    const counts = new Map<string, number>();
    for (const id of visibleTabs) {
      const title = humanizeSessionTitle(sessions.find((x) => x.id === id)?.title);
      counts.set(title, (counts.get(title) || 0) + 1);
    }
    const seen = new Map<string, number>();
    const labels = new Map<string, string>();
    for (const id of visibleTabs) {
      const title = humanizeSessionTitle(sessions.find((x) => x.id === id)?.title);
      const occ = (seen.get(title) || 0) + 1;
      seen.set(title, occ);
      labels.set(id, (counts.get(title) || 0) > 1 ? `${title} ·${occ}` : title);
    }
    return labels;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visibleTabs.join('|'), sessions]);
  const activeTabRef = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    activeTabRef.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [currentSessionId, visibleTabs.length]);

  // 圆点导航：一问一圆点。状态取该问之后的 assistant 轮次（失败/工具待审批/生成中）；
  // 审批/计划/提问/反问卡片是全局单例、渲染在对话流尾，归到最后一问标琥珀待处理。
  const dotQuestions = useMemo<DotQuestion[]>(() => {
    const qs: DotQuestion[] = [];
    for (const entry of entries) {
      if (entry.kind === 'user') {
        qs.push({ id: entry.data.id, content: entry.data.content, status: 'done' });
      } else if (entry.kind === 'assistant' && qs.length > 0) {
        const q = qs[qs.length - 1];
        if (!q.at && entry.data.startedAt) q.at = entry.data.startedAt;
        if (entry.data.status === 'error') q.status = 'failed';
        else if (entry.data.toolGroups.some((g) => g.calls.some((c) => c.phase === 'confirm')))
          q.status = 'pending';
        else if (entry.data.status === 'streaming' && q.status === 'done') q.status = 'streaming';
      }
    }
    if (qs.length > 0 && (pendingConfirm || pendingPlan || pendingAsk || interview)) {
      const last = qs[qs.length - 1];
      if (last.status !== 'failed') last.status = 'pending';
    }
    return qs;
  }, [entries, pendingConfirm, pendingPlan, pendingAsk, interview]);

  return (
    <div className="relative flex flex-1 flex-col overflow-hidden bg-[var(--bg-base)]">
      {/* Desktop Session Tabs */}
      {caps.appExtra && visibleTabs.length > 1 && (
        <div className="no-scrollbar flex h-8 shrink-0 flex-nowrap items-center gap-1 overflow-x-auto border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2">
          {visibleTabs.map((id) => {
            const s = sessions.find((x) => x.id === id);
            const active = id === currentSessionId;
            return (
              <button
                key={id}
                ref={active ? activeTabRef : undefined}
                type="button"
                title={humanizeSessionTitle(s?.title)}
                onClick={() => void switchSession(id)}
                className={cn(
                  'max-w-[180px] shrink-0 truncate whitespace-nowrap rounded-md px-2.5 py-1 text-[11px] transition-colors cursor-pointer',
                  active
                    ? 'bg-[var(--bg-elevated)] font-medium text-[var(--text-primary)] border border-[var(--border-subtle)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                )}
              >
                {tabLabels.get(id) || s?.title || id}
              </button>
            );
          })}
        </div>
      )}

      {/* 步骤进度入口：完整步骤清单在右栏「任务」 */}
      {liveSteps.length > 0 && (
        <div className="shrink-0 border-b border-[var(--border-subtle)] bg-[var(--bg-surface)] px-4 py-1.5">
          <button
            type="button"
            onClick={() => openWorkbenchTab('tasks')}
            className="flex w-full cursor-pointer items-center justify-between text-xs font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
          >
            <span className="flex items-center gap-1.5">
              <ListTodo className="h-3.5 w-3.5 text-[var(--accent)]" />
              <span>
                正在做：第{' '}
                {Math.min(
                  liveSteps.filter((x) => x.status === 'done').length + 1,
                  liveSteps.length
                )}
                /{liveSteps.length} 步
                {liveSteps.find((x) => x.status === 'in_progress')?.title
                  ? ` · ${liveSteps.find((x) => x.status === 'in_progress')?.title}`
                  : ''}
              </span>
            </span>
            <span className="text-[11px] text-[var(--accent-hover)]">看步骤 →</span>
          </button>
        </div>
      )}

      {/* Chat Scroll Area（外层 relative 供圆点导航轨道绝对定位） */}
      <div className="relative flex min-h-0 flex-1">
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        className="flex-1 overflow-y-auto px-4 py-6"
      >
        <div className="mx-auto max-w-[760px] space-y-6">
          {entries.length === 0 && !interview && !pendingConfirm && !pendingPlan && !pendingAsk ? (
            <section className="fw-msg-in fw-hero-glow flex flex-col items-center justify-center rounded-3xl py-10 text-center">
              <div
                title="悬停触发线性重绘 · 点击擦出火石火花"
                className="fw-logo-trigger fw-hero-float mb-5 flex h-14 w-14 items-center justify-center text-[var(--text-primary)]"
              >
                <FlintLogo className="h-12 w-12" animated interactive />
              </div>
              <h1 className="font-editorial text-[26px] sm:text-[30px] font-medium tracking-tight text-[var(--text-primary)]">
                {getEditorialGreeting()}
              </h1>
              <p className="mt-2 max-w-md text-xs leading-relaxed text-[var(--text-muted)]">
                按 <code className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono">Alt+Space</code> 随时呼出悬浮速问，直接拖入本地文件或输入{' '}
                <code className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono">/</code> 使用快捷指令。
              </p>

              {/* 首次使用极简模型配置引导（未配置模型时展示） */}
              {!currentModel && (
                <div className="mt-5 flex w-full max-w-lg items-center justify-between gap-3 rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-4 py-3 shadow-[var(--shadow-card)] text-left">
                  <div className="flex items-center gap-2.5">
                    <Cpu className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                    <div>
                      <div className="text-xs font-medium text-[var(--text-primary)]">欢迎使用 Flintway 个人全能助手</div>
                      <div className="text-[11px] text-[var(--text-secondary)]">先配置一个模型服务商和 API Key，即可开始对话</div>
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => openSettings('model')}
                    className="shrink-0 rounded-full bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-[var(--accent-fg)] transition-opacity hover:opacity-90 cursor-pointer"
                  >
                    去配置
                  </button>
                </div>
              )}

              {/* 居中大圆角悬浮输入框（与 web 一致） */}
              <div className="mt-7 w-full text-left">
                <ComposerDock centered />
              </div>

              <div className="mt-5 grid w-full grid-cols-1 gap-2.5 sm:grid-cols-2">
                {QUICK_PROMPTS.map((card) => {
                  const Icon = card.icon;
                  return (
                    <button
                      key={card.title}
                      type="button"
                      onClick={() => void sendMessage(card.prompt)}
                      className="fw-card-lift group rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 text-left hover:border-[var(--border-strong)] cursor-pointer"
                    >
                      <div className="flex items-center justify-between text-[13px] font-medium text-[var(--text-primary)]">
                        <span>{card.title}</span>
                        <Icon className="h-4 w-4 text-[var(--text-muted)] transition-colors group-hover:text-[var(--accent)]" />
                      </div>
                      <div className="mt-1 text-xs text-[var(--text-muted)]">{card.desc}</div>
                    </button>
                  );
                })}
              </div>
            </section>
          ) : (
            <>
              {entries.map((entry) => {
                if (entry.kind === 'dryrun') {
                  return <DryRunNotice key={entry.data.id} data={entry.data} />;
                }
                if (entry.kind === 'proactive') {
                  return <ProactiveCard key={entry.data.id} data={entry.data} />;
                }
                if (entry.kind === 'approval') {
                  return <ApprovalRecordCard key={entry.data.id} data={entry.data} />;
                }
                return entry.kind === 'user' ? (
                  <UserBubble key={entry.data.id} data={entry.data} />
                ) : (
                  <AssistantBubble key={entry.data.id} data={entry.data} />
                );
              })}
              {/* 反问/审批/计划/提问/批处理卡片进对话流（与 web 一致） */}
              <InterviewCard />
              <ConfirmCard />
              <PlanApprovalCard />
              <AskUserCard />
              <BatchPreviewCard />
            </>
          )}
        </div>
      </div>
      <DotNav
        questions={dotQuestions}
        scrollRef={scrollRef}
        onNavigate={() => setAutoScroll(false)}
      />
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
