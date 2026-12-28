import { useEffect, useMemo, useState } from 'react';
import {
  Bell,
  ChevronDown,
  ClipboardCheck,
  FlaskConical,
  MessageCircleQuestion,
  ShieldAlert,
} from 'lucide-react';
import { toast } from 'sonner';
import { useFlintway } from '@/store/useFlintwayStore';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { formatToolIntent } from '@/lib/toolIntent';
import { cn, formatMaybeJSON } from '@/lib/utils';
import type { BatchOpRecord, ProactiveMessageData } from '@/lib/types';

/**
 * 对话流内嵌卡片（与 web ApprovalCards 对齐）：中性卡面（细边框、无整框红/琥珀描边），
 * 风险只用小标签；审批先讲人话，原始 JSON 收进「查看详情」。
 */
const CARD_CLASS =
  'fw-msg-in rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 shadow-[var(--shadow-card)]';

/** 主动唤醒消息：中性卡面，仅用小标签与图标作琥珀强调。 */
export function ProactiveCard({ data }: { data: ProactiveMessageData }) {
  const time = data.at
    ? new Date(data.at).toLocaleString('zh-CN', {
        month: 'numeric',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
      })
    : '';
  return (
    <div className={CARD_CLASS}>
      <div className="mb-1.5 flex flex-wrap items-center gap-2">
        <span className="inline-flex items-center gap-1 rounded-full bg-[var(--accent-soft)] px-2 py-0.5 text-[10px] font-semibold text-[var(--accent)]">
          <Bell className="h-3 w-3" />
          主动消息
        </span>
        {data.title && (
          <span className="text-[13px] font-medium text-[var(--text-primary)]">{data.title}</span>
        )}
        {time && <span className="ml-auto text-[10px] text-[var(--text-muted)]">{time}</span>}
      </div>
      {data.body && (
        <div className="text-[13px] leading-relaxed text-[var(--text-secondary)]">
          <MarkdownRenderer content={data.body} />
        </div>
      )}
    </div>
  );
}

type ParsedArgs = Record<string, unknown>;

function parseArgs(raw: string): ParsedArgs | null {
  try {
    const value = JSON.parse(raw) as unknown;
    return value && typeof value === 'object' && !Array.isArray(value)
      ? (value as ParsedArgs)
      : null;
  } catch {
    return null;
  }
}

function textArg(args: ParsedArgs | null, keys: string[]): string {
  if (!args) return '';
  for (const key of keys) {
    const value = args[key];
    if (typeof value === 'string' && value.trim()) return value.trim();
    if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  }
  return '';
}

function truncate(value: string, max = 120): string {
  const oneLine = value.replace(/\s+/g, ' ').trim();
  return oneLine.length > max ? `${oneLine.slice(0, max - 1)}…` : oneLine;
}

function contentSummary(value: string): string {
  if (!value) return '';
  const lines = value.split('\n').length;
  return `${lines} 行 · ${value.length.toLocaleString()} 字符`;
}

/** 影响说明 + 关键参数 + diff（移植 web summarizeConfirm 的后半部分）。 */
function summarizeImpact(name: string, rawArgs: string) {
  const args = parseArgs(rawArgs);
  const path = textArg(args, ['path', 'file_path', 'filepath', 'filename', 'file', 'target']);
  const mode = textArg(args, ['mode', 'operation', 'action']);
  const content = textArg(args, ['content', 'text', 'body', 'new_text', 'replacement']);
  const patch = textArg(args, ['patch', 'diff', 'unified_diff']);
  const oldText = textArg(args, ['old_text', 'oldText', 'search_text', 'find']);
  const normalized = name.toLowerCase();
  const details: Array<[string, string]> = [];

  let impact = '执行前需要你的确认。';
  if (/(write|edit|patch|create|save).*file|file.*(write|edit|patch|create|save)/.test(normalized)) {
    impact = '这会改变工作区中的文件内容。';
    if (mode)
      details.push([
        '写入方式',
        (
          {
            patch: '补丁修改',
            overwrite: '覆盖写入',
            append: '追加写入',
            create: '新建文件',
          } as Record<string, string>
        )[mode.toLowerCase()] || mode,
      ]);
  } else if (/(delete|remove|unlink)/.test(normalized)) {
    impact = '删除后可能无法直接恢复，请确认目标无误。';
  } else if (/(shell|exec|command|terminal|run_command)/.test(normalized)) {
    impact = '命令将在当前环境中执行，可能修改文件或系统状态。';
  } else if (/(read|open|cat).*file|file.*(read|open)/.test(normalized)) {
    impact = '只读取内容，不会修改文件。';
  } else if (/(fetch|request|http|url)/.test(normalized)) {
    impact = '将向外部地址发送请求并读取返回内容。';
  } else if (/(search|query)/.test(normalized)) {
    impact = '将使用给定关键词检索信息。';
  }

  if (path) details.push(['路径', path]);
  if (content) details.push(['内容规模', contentSummary(content)]);
  if (oldText) details.push(['替换原文', contentSummary(oldText)]);
  if (patch) {
    const added = patch.split('\n').filter((line) => line.startsWith('+') && !line.startsWith('+++')).length;
    const removed = patch.split('\n').filter((line) => line.startsWith('-') && !line.startsWith('---')).length;
    details.push(['变更规模', `+${added} / -${removed} 行`]);
  }

  // 补少量可读的关键参数，避免把完整 JSON 摊给用户。
  if (args) {
    const skip = new Set([
      'path', 'file_path', 'filepath', 'filename', 'file', 'target', 'mode', 'operation', 'action',
      'command', 'cmd', 'script', 'url', 'uri', 'href', 'query', 'keyword', 'keywords', 'search',
      'content', 'text', 'body', 'new_text', 'replacement', 'patch', 'diff', 'unified_diff',
      'old_text', 'oldText', 'search_text', 'find',
    ]);
    for (const [key, value] of Object.entries(args)) {
      if (details.length >= 4 || skip.has(key)) continue;
      if (typeof value === 'string' && value.trim() && value.length <= 80) {
        details.push([key, truncate(value, 80)]);
      } else if (typeof value === 'number' || typeof value === 'boolean') {
        details.push([key, String(value)]);
      }
    }
  }

  const looksLikeDiff = /(^|\n)(diff --git|@@ |--- |\+\+\+ )/.test(patch);
  return { impact, details, diff: looksLikeDiff ? patch : '' };
}

function tierBadgeClass(tier: string): string {
  const normalized = tier.toUpperCase();
  if (normalized.includes('L3') || normalized.includes('L2') || normalized.includes('FORBIDDEN')) {
    return 'bg-[var(--danger)]/12 text-[var(--danger)]';
  }
  if (normalized.includes('L1')) {
    return 'bg-[var(--accent-soft)] text-[var(--accent)]';
  }
  return 'bg-[var(--bg-elevated)] text-[var(--text-muted)]';
}

function isEditableFocus(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || target.isContentEditable;
}

/** 工具调用审批卡片：先讲人话（摘要+影响+关键参数），原始参数默认折叠。 */
export function ConfirmCard() {
  const { pendingConfirm, submitConfirm, fastL1Granted } = useFlintway();
  const [submitting, setSubmitting] = useState(false);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [denyOpen, setDenyOpen] = useState(false);
  const [denyReason, setDenyReason] = useState('');

  useEffect(() => {
    setSubmitting(false);
    setDetailsOpen(false);
    setDenyOpen(false);
    setDenyReason('');
  }, [pendingConfirm?.confirm_id]);

  useEffect(() => {
    if (!pendingConfirm) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || isEditableFocus(e.target)) return;
      if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        void submitConfirm(true, false, false, '');
      } else if (e.key === 'Escape') {
        e.preventDefault();
        void submitConfirm(false, false, false, '');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [pendingConfirm, submitConfirm]);

  const summary = useMemo(
    () => (pendingConfirm ? summarizeImpact(pendingConfirm.name, pendingConfirm.arguments) : null),
    [pendingConfirm]
  );
  const intent = useMemo(
    () =>
      pendingConfirm
        ? formatToolIntent(pendingConfirm.name, pendingConfirm.arguments || '{}')
        : null,
    [pendingConfirm]
  );
  if (!pendingConfirm || !summary || !intent) return null;

  const act = async (approved: boolean, alwaysAllow = false, fastAllow = false, reason = '') => {
    if (submitting) return;
    setSubmitting(true);
    try {
      await submitConfirm(approved, alwaysAllow, fastAllow, reason);
    } finally {
      setSubmitting(false);
    }
  };

  const isL2 = pendingConfirm.tier === 'L2_CRITICAL';
  const tier = isL2 ? '极高危' : pendingConfirm.tier_label || pendingConfirm.tier || '';

  return (
    <div data-approval-card className={CARD_CLASS}>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <ShieldAlert className="h-4 w-4 text-[var(--accent)]" />
        <span className="text-xs font-semibold text-[var(--text-primary)]">需要确认</span>
        <span className="font-mono text-[11px] text-[var(--text-muted)]">{pendingConfirm.name}</span>
        {tier && (
          <span className={cn('rounded-full px-2 py-0.5 text-[10px] font-medium', tierBadgeClass(tier))}>
            {tier}
          </span>
        )}
      </div>

      <div className="text-[13.5px] font-medium leading-relaxed text-[var(--text-primary)]">
        {intent.summary}
      </div>
      {intent.target && (
        <div className="mt-1.5 inline-flex max-w-full items-center rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2 py-0.5 font-mono text-[11px] text-[var(--text-secondary)]">
          <span className="truncate">{intent.target}</span>
        </div>
      )}
      <div className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
        {summary.impact}
        {pendingConfirm.reason && !/风控|阈值|tier/i.test(pendingConfirm.reason)
          ? ` ${pendingConfirm.reason}`
          : ''}
      </div>

      {summary.details.length > 0 && (
        <dl className="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-[11px] leading-relaxed">
          {summary.details.map(([label, value]) => (
            <div key={`${label}-${value}`} className="flex min-w-0 items-baseline gap-1.5">
              <dt className="shrink-0 text-[var(--text-muted)]">{label}</dt>
              <dd className="min-w-0 break-all font-mono text-[var(--text-secondary)]">{value}</dd>
            </div>
          ))}
        </dl>
      )}

      {summary.diff && (
        <pre className="mt-3 max-h-44 overflow-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 font-mono text-[11px] leading-relaxed text-[var(--text-secondary)]">
          {summary.diff
            .split('\n')
            .slice(0, 80)
            .map((line, index) => (
              <span
                key={index}
                className={cn(
                  'block whitespace-pre-wrap break-all',
                  line.startsWith('+') && !line.startsWith('+++') && 'text-[var(--success)]/90',
                  line.startsWith('-') && !line.startsWith('---') && 'text-[var(--danger)]/90'
                )}
              >
                {line || ' '}
              </span>
            ))}
        </pre>
      )}

      {pendingConfirm.arguments && (
        <div className="mt-3">
          <button
            type="button"
            aria-expanded={detailsOpen}
            onClick={() => setDetailsOpen((open) => !open)}
            className="inline-flex items-center gap-1 rounded-md px-1 py-0.5 text-[11px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <ChevronDown
              className={cn('h-3.5 w-3.5 transition-transform', detailsOpen && 'rotate-180')}
            />
            {detailsOpen ? '收起详情' : '查看详情'}
          </button>
          {detailsOpen && (
            <div className="mt-2 space-y-1.5">
              {pendingConfirm.reason && (
                <div className="text-[11px] text-[var(--text-secondary)]">
                  风控说明：{pendingConfirm.reason}
                </div>
              )}
              <pre className="max-h-40 overflow-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 font-mono text-[11px] leading-relaxed text-[var(--text-secondary)]">
                {formatMaybeJSON(pendingConfirm.arguments)}
              </pre>
            </div>
          )}
        </div>
      )}

      {denyOpen && (
        <div className="mt-3 flex items-center gap-1.5">
          <Input
            autoFocus
            value={denyReason}
            onChange={(e) => setDenyReason(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void act(false, false, false, denyReason.trim());
              } else if (e.key === 'Escape') {
                e.preventDefault();
                setDenyOpen(false);
              }
            }}
            placeholder="输入拒绝原因（按 Enter 提交）"
            className="h-7 flex-1 text-xs"
          />
          <Button
            variant="destructive"
            size="sm"
            disabled={submitting}
            onClick={() => void act(false, false, false, denyReason.trim())}
          >
            确认拒绝
          </Button>
        </div>
      )}

      <div className="mt-3 flex flex-wrap items-center gap-2">
        <button
          type="button"
          disabled={submitting}
          onClick={() => void act(false)}
          className="rounded-lg px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-40 cursor-pointer"
        >
          拒绝
        </button>
        {!denyOpen && (
          <button
            type="button"
            onClick={() => setDenyOpen(true)}
            className="px-1 py-1.5 text-[11px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-secondary)] cursor-pointer"
          >
            拒绝并说明
          </button>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {!isL2 && !fastL1Granted && (
            <button
              type="button"
              disabled={submitting}
              onClick={() => void act(true, false, true)}
              title="本会话内非高危操作不再逐个确认"
              className="px-1 py-1.5 text-[11px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-secondary)] disabled:opacity-40 cursor-pointer"
            >
              放行全部非高危
            </button>
          )}
          {!isL2 && (
            <button
              type="button"
              disabled={submitting}
              onClick={() => void act(true, true)}
              className="rounded-lg border border-[var(--border-subtle)] px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-40 cursor-pointer"
            >
              本会话总是允许
            </button>
          )}
          <button
            type="button"
            disabled={submitting}
            onClick={() => void act(true)}
            className="rounded-lg bg-[var(--accent)] px-3.5 py-1.5 text-xs font-medium text-[var(--accent-fg)] shadow-xs transition-colors hover:bg-[var(--accent-hover)] disabled:opacity-40 cursor-pointer"
          >
            允许一次
          </button>
        </div>
      </div>
    </div>
  );
}

/** 计划审批卡片（pendingPlan）：批准执行 / 带反馈提出修改。 */
export function PlanApprovalCard() {
  const { pendingPlan, submitPlan } = useFlintway();
  const [feedback, setFeedback] = useState('');
  const [rejectOpen, setRejectOpen] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    setFeedback('');
    setRejectOpen(false);
    setSubmitting(false);
  }, [pendingPlan?.plan_id]);

  useEffect(() => {
    if (!pendingPlan) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || isEditableFocus(e.target)) return;
      if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        void submitPlan(true, '');
      } else if (e.key === 'Escape') {
        e.preventDefault();
        void submitPlan(false, '');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [pendingPlan, submitPlan]);

  if (!pendingPlan) return null;

  const act = async (approved: boolean, fb: string) => {
    if (submitting) return;
    setSubmitting(true);
    try {
      await submitPlan(approved, fb);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div data-approval-card className={CARD_CLASS}>
      <div className="mb-2 flex items-center gap-2">
        <ClipboardCheck className="h-4 w-4 text-[var(--accent)]" />
        <span className="text-xs font-semibold text-[var(--text-primary)]">计划待确认</span>
        {pendingPlan.phase && pendingPlan.phase !== 'approval_required' && (
          <span className="rounded-full bg-[var(--bg-elevated)] px-2 py-0.5 text-[10px] text-[var(--text-muted)]">
            {pendingPlan.phase}
          </span>
        )}
      </div>
      {pendingPlan.plan && (
        <div className="mb-3 max-h-72 overflow-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2.5 text-[13px] leading-relaxed">
          <MarkdownRenderer content={pendingPlan.plan} />
        </div>
      )}
      {rejectOpen && (
        <input
          type="text"
          autoFocus
          value={feedback}
          onChange={(e) => setFeedback(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void act(false, feedback.trim());
            } else if (e.key === 'Escape') {
              e.preventDefault();
              setRejectOpen(false);
            }
          }}
          placeholder="修改意见（按 Enter 打回）"
          className="mb-3 w-full rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:border-[var(--accent)] focus:outline-none"
        />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          disabled={submitting}
          onClick={() => void act(false, '')}
          className="rounded-lg px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-40 cursor-pointer"
        >
          打回
        </button>
        {!rejectOpen && (
          <button
            type="button"
            onClick={() => setRejectOpen(true)}
            className="px-1 py-1.5 text-[11px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-secondary)] cursor-pointer"
          >
            提出修改意见
          </button>
        )}
        <button
          type="button"
          disabled={submitting}
          onClick={() => void act(true, '')}
          className="ml-auto rounded-lg bg-[var(--accent)] px-3.5 py-1.5 text-xs font-medium text-[var(--accent-fg)] shadow-xs transition-colors hover:bg-[var(--accent-hover)] disabled:opacity-40 cursor-pointer"
        >
          批准执行
        </button>
      </div>
    </div>
  );
}

/** 交互提问卡片（pendingAsk）：选项 + 自由补充，中性卡面。 */
export function AskUserCard() {
  const { pendingAsk, submitAsk } = useFlintway();
  const [selected, setSelected] = useState<Record<number, string[]>>({});
  const [custom, setCustom] = useState<Record<number, string>>({});

  useEffect(() => {
    setSelected({});
    setCustom({});
  }, [pendingAsk?.ask_id]);

  if (!pendingAsk) return null;

  const toggleOpt = (qIdx: number, opt: string, multi?: boolean) => {
    setSelected((prev) => {
      const cur = prev[qIdx] || [];
      if (multi) {
        return {
          ...prev,
          [qIdx]: cur.includes(opt) ? cur.filter((x) => x !== opt) : [...cur, opt],
        };
      }
      return { ...prev, [qIdx]: cur.includes(opt) ? [] : [opt] };
    });
  };

  const handleSubmit = (skip: boolean) => {
    const answers: Record<string, string> = {};
    let hasAny = false;
    pendingAsk.questions.forEach((q, idx) => {
      const key = q.question || `问题 ${idx + 1}`;
      if (skip) {
        answers[key] = '跳过，请按合理默认决定';
        return;
      }
      const sel = selected[idx] || [];
      const cus = (custom[idx] || '').trim();
      const combined = cus ? (sel.length ? [...sel, cus].join('、') : cus) : sel.join('、');
      if (combined) hasAny = true;
      answers[key] = combined;
    });
    if (!skip && !hasAny) {
      toast.warning('请至少选择一个选项或填写回答');
      return;
    }
    void submitAsk(answers);
  };

  return (
    <div className={CARD_CLASS}>
      <div className="mb-2.5 flex items-center gap-2">
        <MessageCircleQuestion className="h-4 w-4 text-[var(--accent)]" />
        <span className="text-xs font-semibold text-[var(--text-primary)]">需要你的补充确认</span>
        <span className="rounded-full bg-[var(--bg-elevated)] px-2 py-0.5 text-[10px] text-[var(--text-muted)]">
          交互提问
        </span>
      </div>
      <div className="max-h-56 space-y-3 overflow-y-auto pr-1">
        {pendingAsk.questions.map((q, qIdx) => (
          <div key={qIdx} className="space-y-1.5">
            <div className="flex items-center justify-between text-xs font-medium text-[var(--text-primary)]">
              <span>{q.question || `问题 ${qIdx + 1}`}</span>
              <span className="text-[10px] text-[var(--text-muted)]">
                {q.multi_select ? '多选' : '单选'}
              </span>
            </div>
            {q.options && q.options.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {q.options.map((opt) => {
                  const isSel = (selected[qIdx] || []).includes(opt);
                  return (
                    <button
                      key={opt}
                      type="button"
                      onClick={() => toggleOpt(qIdx, opt, q.multi_select)}
                      className={cn(
                        'rounded-md border px-2.5 py-1 text-[11px] transition-colors cursor-pointer',
                        isSel
                          ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                          : 'border-[var(--border-subtle)] bg-[var(--bg-base)] text-[var(--text-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--text-primary)]'
                      )}
                    >
                      {opt}
                    </button>
                  );
                })}
              </div>
            )}
            <Input
              value={custom[qIdx] || ''}
              onChange={(e) => setCustom((p) => ({ ...p, [qIdx]: e.target.value }))}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  handleSubmit(false);
                }
              }}
              placeholder={q.options?.length ? '或其他补充说明（可选）' : '请输入你的回答'}
            />
          </div>
        ))}
      </div>
      <div className="mt-3 flex justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={() => handleSubmit(true)}>
          跳过 / 由你决定
        </Button>
        <Button size="sm" onClick={() => handleSubmit(false)}>
          提交回答
        </Button>
      </div>
    </div>
  );
}

/** 文件批处理预览卡片：中性卡面，状态用小标签。 */
export function BatchPreviewCard() {
  const [batchOp, setBatchOp] = useState<BatchOpRecord | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    return onWailsEvent<BatchOpRecord>('chat:batch_preview', (data) => {
      if (data && data.op_id) {
        setBatchOp(data);
      }
    });
  }, []);

  if (!batchOp || batchOp.items.length === 0) return null;

  const handleApply = async () => {
    setBusy(true);
    try {
      const res = await api.applyBatchOp(batchOp.op_id);
      setBatchOp(res.op);
      toast.success('批处理已执行（可随时一键撤回）');
    } catch (e) {
      toast.error('执行失败: ' + (e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const handleUndo = async () => {
    setBusy(true);
    try {
      const res = await api.undoBatchOp(batchOp.op_id);
      setBatchOp(res.op);
      toast.success('已撤回批处理操作');
    } catch (e) {
      toast.error('撤回失败: ' + (e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className={CARD_CLASS}>
      <div className="flex items-center gap-2">
        <FlaskConical className="h-4 w-4 text-[var(--accent)]" />
        <span className="text-xs font-semibold text-[var(--text-primary)]">
          {batchOp.title}（{batchOp.items.length} 项变更）
        </span>
        <span className="rounded-full bg-[var(--bg-elevated)] px-2 py-0.5 text-[10px] text-[var(--text-muted)]">
          {batchOp.status === 'applied' ? '已执行' : batchOp.status === 'undone' ? '已撤回' : '待确认'}
        </span>
      </div>
      <div className="mt-2.5 max-h-36 space-y-1 overflow-y-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2 font-mono text-[11px]">
        {batchOp.items.slice(0, 30).map((it, i) => (
          <div key={i} className="truncate text-[var(--text-secondary)]">
            <span className="text-[var(--accent)]">[{it.action}]</span> {it.src}
            {it.dst ? ` → ${it.dst}` : it.reason ? ` (${it.reason})` : ''}
          </div>
        ))}
      </div>
      <div className="mt-3 flex items-center justify-end gap-2">
        {batchOp.status === 'pending' && (
          <>
            <Button variant="ghost" size="sm" onClick={() => setBatchOp(null)} disabled={busy}>
              取消
            </Button>
            <Button size="sm" onClick={() => void handleApply()} disabled={busy}>
              确认执行
            </Button>
          </>
        )}
        {batchOp.status === 'applied' && (
          <>
            <Button variant="ghost" size="sm" onClick={() => setBatchOp(null)} disabled={busy}>
              关闭
            </Button>
            <Button variant="secondary" size="sm" onClick={() => void handleUndo()} disabled={busy}>
              一键撤回
            </Button>
          </>
        )}
        {batchOp.status === 'undone' && (
          <Button variant="ghost" size="sm" onClick={() => setBatchOp(null)}>
            关闭
          </Button>
        )}
      </div>
    </div>
  );
}
