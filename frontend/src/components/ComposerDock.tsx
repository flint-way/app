import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  Camera,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  ClipboardPaste,
  Eye,
  FileText,
  Flame,
  Paperclip,
  Shield,
  Square,
  X,
  Zap,
} from 'lucide-react';
import { toast } from 'sonner';
import { extractClipboardFiles, isImageAttachment } from '@flint-way/utils';
import { useFlintway } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { formatToolIntent } from '@/lib/toolIntent';
import { cn, formatMaybeJSON } from '@/lib/utils';
import type { BatchOpRecord, PermissionMode } from '@/lib/types';

const PERM_OPTIONS: Array<{
  mode: PermissionMode;
  label: string;
  desc: string;
  icon: React.ReactNode;
}> = [
  {
    mode: 'readonly',
    label: '只读模式',
    desc: '仅阅读与规划，不写文件、不执行命令',
    icon: <Eye className="h-3.5 w-3.5" />,
  },
  {
    mode: 'ask',
    label: '审批模式',
    desc: '高风险操作执行前先弹窗确认',
    icon: <Shield className="h-3.5 w-3.5" />,
  },
  {
    mode: 'fast',
    label: '快速模式',
    desc: '首次确认后，本会话自动放行非高危操作',
    icon: <Zap className="h-3.5 w-3.5" />,
  },
  {
    mode: 'auto',
    label: '自动模式',
    desc: '工具调用直接放行，无需确认',
    icon: <Zap className="h-3.5 w-3.5 text-amber-400" />,
  },
];

function isEditableFocus(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || target.isContentEditable;
}

function ConfirmCard() {
  const { pendingConfirm, submitConfirm, fastL1Granted } = useFlintway();
  const [denyOpen, setDenyOpen] = useState(false);
  const [denyReason, setDenyReason] = useState('');
  const [detailsOpen, setDetailsOpen] = useState(false);

  useEffect(() => {
    setDenyOpen(false);
    setDenyReason('');
    setDetailsOpen(false);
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

  if (!pendingConfirm) return null;
  const isL2 = pendingConfirm.tier === 'L2_CRITICAL';
  const intent = formatToolIntent(pendingConfirm.name, pendingConfirm.arguments || '{}');
  const riskPill = isL2 ? '极高危' : pendingConfirm.tier_label || '可控风险';

  return (
    <div
      className={cn(
        'mb-2 rounded-xl border border-[var(--border-subtle)] border-l-[3px] bg-[var(--bg-surface)] px-3.5 py-3 shadow-lg transition-all',
        isL2 ? 'border-l-rose-500' : 'border-l-amber-500'
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="text-[13px] font-medium text-[var(--text-primary)] leading-snug">
            {intent.summary}
          </div>
          {intent.target && (
            <div className="mt-1.5 inline-flex max-w-full items-center rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2 py-0.5 font-mono text-[11px] text-[var(--text-secondary)]">
              <span className="truncate">{intent.target}</span>
            </div>
          )}
        </div>
        <span
          className={cn(
            'shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium',
            isL2
              ? 'bg-rose-500/15 text-rose-400'
              : 'bg-amber-500/15 text-amber-400'
          )}
        >
          {riskPill}
        </span>
      </div>

      <div className="mt-2">
        <button
          type="button"
          onClick={() => setDetailsOpen((v) => !v)}
          className="inline-flex items-center gap-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text-secondary)] cursor-pointer"
        >
          {detailsOpen ? (
            <ChevronDown className="h-3 w-3" />
          ) : (
            <ChevronRight className="h-3 w-3" />
          )}
          <span>查看详情 ({pendingConfirm.name})</span>
        </button>
        {detailsOpen && (
          <div className="mt-1.5 space-y-1.5">
            {pendingConfirm.reason && (
              <div className="text-[11px] text-[var(--text-secondary)]">
                风控说明：{pendingConfirm.reason}
              </div>
            )}
            <pre className="max-h-36 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2 font-mono text-[11px] text-[var(--text-secondary)]">
              {formatMaybeJSON(pendingConfirm.arguments || '{}')}
            </pre>
          </div>
        )}
      </div>

      {denyOpen && (
        <div className="mt-2.5 flex items-center gap-1.5">
          <Input
            autoFocus
            value={denyReason}
            onChange={(e) => setDenyReason(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void submitConfirm(false, false, false, denyReason.trim());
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
            onClick={() => void submitConfirm(false, false, false, denyReason.trim())}
          >
            确认拒绝
          </Button>
        </div>
      )}

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void submitConfirm(false, false, false, '')}
            className="text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
          >
            拒绝
          </Button>
          {!denyOpen && (
            <button
              type="button"
              onClick={() => setDenyOpen(true)}
              className="px-1.5 py-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text-secondary)] cursor-pointer"
            >
              拒绝并说明
            </button>
          )}
        </div>

        <div className="flex items-center">
          <Button
            size="sm"
            onClick={() => void submitConfirm(true, false, false, '')}
            className={!isL2 ? 'rounded-r-none pr-2.5' : undefined}
          >
            允许
          </Button>
          {!isL2 && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  size="sm"
                  className="rounded-l-none border-l border-white/15 px-1.5"
                  title="更多放行选项"
                >
                  <ChevronDown className="h-3.5 w-3.5" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem onClick={() => void submitConfirm(true, true, false, '')}>
                  本会话记住同类操作
                </DropdownMenuItem>
                {!fastL1Granted && (
                  <DropdownMenuItem onClick={() => void submitConfirm(true, false, true, '')}>
                    放行全部非高危操作
                  </DropdownMenuItem>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </div>
    </div>
  );
}

function AskUserCard() {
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
    <div className="mb-2 rounded-xl border border-[var(--border-subtle)] border-l-[3px] border-l-[var(--accent)] bg-[var(--bg-surface)] px-3.5 py-3 shadow-lg">
      <div className="mb-2.5 flex items-center justify-between gap-2">
        <span className="text-[13px] font-medium text-[var(--text-primary)]">需要你的补充确认</span>
        <span className="rounded-full bg-[var(--accent-soft)] px-2 py-0.5 text-[10px] font-medium text-[var(--accent-hover)]">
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
                          : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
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

function PlanApprovalCard() {
  const { pendingPlan, submitPlan } = useFlintway();
  const [rejectOpen, setRejectOpen] = useState(false);
  const [feedback, setFeedback] = useState('');

  useEffect(() => {
    setRejectOpen(false);
    setFeedback('');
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

  return (
    <div className="mb-2 rounded-xl border border-[var(--border-subtle)] border-l-[3px] border-l-[var(--accent)] bg-[var(--bg-surface)] px-3.5 py-3 shadow-lg">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[13px] font-medium text-[var(--text-primary)]">请确认实施计划</span>
        <span className="rounded-full bg-[var(--accent-soft)] px-2 py-0.5 text-[10px] font-medium text-[var(--accent-hover)]">
          规划审批
        </span>
      </div>
      <pre className="mt-2 max-h-44 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 font-mono text-[11px] text-[var(--text-secondary)] whitespace-pre-wrap">
        {pendingPlan.plan}
      </pre>
      {rejectOpen && (
        <div className="mt-2.5 flex items-center gap-1.5">
          <Input
            autoFocus
            value={feedback}
            onChange={(e) => setFeedback(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void submitPlan(false, feedback.trim());
              } else if (e.key === 'Escape') {
                e.preventDefault();
                setRejectOpen(false);
              }
            }}
            placeholder="输入修改意见（按 Enter 打回）"
            className="h-7 flex-1 text-xs"
          />
          <Button
            variant="destructive"
            size="sm"
            onClick={() => void submitPlan(false, feedback.trim())}
          >
            确认打回
          </Button>
        </div>
      )}
      <div className="mt-3 flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void submitPlan(false, '')}
            className="text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
          >
            打回
          </Button>
          {!rejectOpen && (
            <button
              type="button"
              onClick={() => setRejectOpen(true)}
              className="px-1.5 py-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text-secondary)] cursor-pointer"
            >
              提出修改意见
            </button>
          )}
        </div>
        <Button size="sm" onClick={() => void submitPlan(true, '')}>
          批准并执行
        </Button>
      </div>
    </div>
  );
}

function BatchPreviewCard() {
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
    <div className="mb-2 rounded-xl border border-[var(--border-subtle)] border-l-[3px] border-l-amber-500 bg-[var(--bg-surface)] px-3.5 py-3 shadow-lg">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[13px] font-medium text-[var(--text-primary)]">
          {batchOp.title}（{batchOp.items.length} 项变更）
        </span>
        <span className="rounded-full bg-amber-500/15 px-2 py-0.5 text-[10px] font-medium text-amber-400">
          {batchOp.status === 'applied' ? '已执行' : batchOp.status === 'undone' ? '已撤回' : '待确认'}
        </span>
      </div>
      <div className="mt-2 max-h-36 space-y-1 overflow-y-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2 font-mono text-[11px]">
        {batchOp.items.slice(0, 30).map((it, i) => (
          <div key={i} className="truncate text-[var(--text-secondary)]">
            <span className="text-amber-400">[{it.action}]</span> {it.src}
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

export function ComposerDock({ centered = false }: { centered?: boolean } = {}) {
  const {
    attachments,
    setAttachments,
    uploadFiles,
    pickAttachments,
    busy,
    masterMode,
    toggleMasterMode,
    captureScreenshot,
    queuedCount,
    steered,
    clearQueue,
    sendMessage,
    stopStreaming,
    permissionMode,
    setPermissionMode,
    currentModel,
    models,
    modelsData,
    switchModel,
    workspaceFiles,
    setNewSessionModalOpen,
    composerDraftInsert,
    caps,
    readClipboardToComposer,
  } = useFlintway();

  const [input, setInput] = useState('');
  const [permOpen, setPermOpen] = useState(false);
  const [modelOpen, setModelOpen] = useState(false);
  const [customModel, setCustomModel] = useState('');
  const [mentionIdx, setMentionIdx] = useState(0);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const slashCommands = useMemo(
    () => [
      {
        name: '/plan',
        desc: '切换为只读规划模式 (Read-Only)',
        run: () => void setPermissionMode('readonly'),
      },
      {
        name: '/ask',
        desc: '切换为人工审批模式 (Ask)',
        run: () => void setPermissionMode('ask'),
      },
      {
        name: '/fast',
        desc: '切换为快速审查模式 (Fast)',
        run: () => void setPermissionMode('fast'),
      },
      {
        name: '/auto',
        desc: '切换为自动放行模式 (Auto)',
        run: () => void setPermissionMode('auto'),
      },
      {
        name: '/review',
        desc: '审查当前 Git 变更与潜在风险',
        prompt: '请先调用 run_command 执行 git diff 或查看变更文件，然后对当前改动做严格的代码审查。',
      },
      {
        name: '/test',
        desc: '运行全量 go test ./... 并分析结果',
        prompt: '请运行 go test ./... 并汇报测试结果，如有失败请定位原因。',
      },
      {
        name: '/clear',
        desc: '清空当前上下文并新建会话',
        run: () => setNewSessionModalOpen(true),
      },
    ],
    [setPermissionMode, setNewSessionModalOpen]
  );

  // External insertion (e.g. from @引用到对话 or Extensions createPrompt)
  useEffect(() => {
    if (!composerDraftInsert) return;
    setInput((prev) => (prev ? `${prev} ${composerDraftInsert.text}` : composerDraftInsert.text));
    textareaRef.current?.focus();
  }, [composerDraftInsert]);

  // Auto-resize textarea
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [input]);

  // Compute autocomplete matches
  const mentionState = useMemo(() => {
    const slashMatch = input.match(/^\/([^\s]*)$/);
    if (slashMatch) {
      const q = slashMatch[1].toLowerCase();
      const items = slashCommands
        .filter((c) => c.name.toLowerCase().includes(q) || c.desc.toLowerCase().includes(q))
        .map((c) => ({ kind: 'slash' as const, label: c.name, desc: c.desc, cmd: c }));
      return items.length ? { mode: 'slash' as const, items } : null;
    }
    const atMatch = input.match(/(^|\s)@([^\s]*)$/);
    if (atMatch) {
      const q = atMatch[2].toLowerCase();
      const items = workspaceFiles
        .filter((f) => f.toLowerCase().includes(q))
        .slice(0, 12)
        .map((f) => ({ kind: 'file' as const, label: f, desc: '工作区文件' }));
      return items.length ? { mode: 'file' as const, items } : null;
    }
    return null;
  }, [input, slashCommands, workspaceFiles]);

  useEffect(() => {
    setMentionIdx(0);
  }, [mentionState?.mode, mentionState?.items.length]);

  const applyMention = (idx: number) => {
    if (!mentionState) return;
    const item = mentionState.items[idx];
    if (!item) return;
    if (item.kind === 'slash') {
      setInput('');
      if (item.cmd.run) item.cmd.run();
      else if (item.cmd.prompt) void sendMessage(item.cmd.prompt);
      return;
    }
    setInput((prev) => prev.replace(/@([^\s]*)$/, `@${item.label} `));
    textareaRef.current?.focus();
  };

  const handleSend = () => {
    const trimmed = input.trim();
    if (!trimmed) return;
    const exactSlash = slashCommands.find((c) => c.name === trimmed);
    if (exactSlash) {
      setInput('');
      if (exactSlash.run) exactSlash.run();
      else if (exactSlash.prompt) void sendMessage(exactSlash.prompt);
      return;
    }
    setInput('');
    void sendMessage(trimmed);
  };

  const activePerm = PERM_OPTIONS.find((p) => p.mode === permissionMode) || PERM_OPTIONS[1];

  return (
    <div
      className={
        centered
          ? 'w-full'
          : 'shrink-0 bg-gradient-to-t from-[var(--bg-base)] via-[var(--bg-base)] to-transparent px-4 pb-4 pt-2'
      }
    >
      <div className={centered ? 'relative w-full' : 'relative mx-auto max-w-[760px]'}>
        <ConfirmCard />
        <AskUserCard />
        <PlanApprovalCard />
        <BatchPreviewCard />

        {/* Steer Queue Strip */}
        {queuedCount > 0 && (
          <div className="fw-msg-in mb-2 flex items-center justify-between rounded-xl border border-[var(--accent)]/35 bg-[var(--accent-soft)] px-3 py-1.5 text-xs text-[var(--accent-hover)]">
            <div className="flex items-center gap-2">
              <span className="h-2 w-2 animate-pulse rounded-full bg-[var(--accent)]" />
              <span>
                {steered
                  ? queuedCount > 1
                    ? `已发送 ${queuedCount} 条插话，正在打断当前步骤并转向…`
                    : '已发送插话，正在打断当前步骤并转向…'
                  : `已排队 ${queuedCount} 条插队引导消息，将在当前步骤后注入`}
              </span>
            </div>
            <button
              type="button"
              onClick={() => void clearQueue()}
              className="rounded-md px-2 py-0.5 text-[11px] hover:bg-[var(--bg-hover)] cursor-pointer"
            >
              清空
            </button>
          </div>
        )}

        {/* @file / /slash Autocomplete Popover */}
        {mentionState && (
          <div className="mb-1.5 max-h-56 overflow-y-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-1 shadow-xl">
            {mentionState.items.map((item, i) => (
              <button
                key={item.label}
                type="button"
                onClick={() => applyMention(i)}
                className={cn(
                  'flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer',
                  i === mentionIdx
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                )}
              >
                <span className="font-mono font-medium">{item.label}</span>
                <span className="truncate text-[11px] text-[var(--text-muted)]">{item.desc}</span>
              </button>
            ))}
          </div>
        )}

        {/* Main Composer Box */}
        <div
          className={cn(
            'rounded-[24px] border border-[var(--border-subtle)] bg-[var(--bg-surface)] shadow-[var(--shadow-composer)] transition-all duration-200 focus-within:border-[var(--accent)]/40 focus-within:ring-4 focus-within:ring-[var(--accent)]/10',
            centered ? 'p-4' : 'px-3.5 py-3'
          )}
        >
          {/* Attachment Strip */}
          {attachments.length > 0 && (
            <div className="mb-2 flex flex-wrap gap-1.5 px-1">
              {attachments.map((att, idx) => {
                const isImg = isImageAttachment(att) && Boolean(att.url);
                return (
                  <div
                    key={idx}
                    className="flex items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)]"
                  >
                    {isImg ? (
                      <img
                        src={att.url}
                        alt={att.name || 'image'}
                        className="h-7 w-7 rounded object-cover border border-[var(--border-subtle)]"
                      />
                    ) : (
                      <FileText className="h-3 w-3 shrink-0 text-[var(--accent)]" />
                    )}
                    <span className="max-w-[140px] truncate">{att.name || '附件'}</span>
                    <button
                      type="button"
                      onClick={() => setAttachments((prev) => prev.filter((_, i) => i !== idx))}
                      className="rounded hover:text-[var(--danger)] cursor-pointer"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </div>
                );
              })}
            </div>
          )}

          <textarea
            ref={textareaRef}
            rows={centered ? 2 : 1}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onPaste={(e) => {
              const { files, rejected } = extractClipboardFiles(e.clipboardData, {
                maxFileSizeBytes: 20 * 1024 * 1024,
              });
              if (files.length > 0) {
                e.preventDefault();
                void uploadFiles(files);
              }
              if (rejected.length > 0) {
                toast.error(`有 ${rejected.length} 个粘贴文件超过 20MB 限制，已跳过`);
              }
            }}
            onKeyDown={(e) => {
              if (mentionState) {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  setMentionIdx((i) => (i + 1) % mentionState.items.length);
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  setMentionIdx((i) => (i - 1 + mentionState.items.length) % mentionState.items.length);
                  return;
                }
                if (e.key === 'Enter' || e.key === 'Tab') {
                  e.preventDefault();
                  applyMention(mentionIdx);
                  return;
                }
                if (e.key === 'Escape') {
                  e.preventDefault();
                  setInput('');
                  return;
                }
              }
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                handleSend();
              }
            }}
            placeholder={
              busy && masterMode
                ? '主人模式已开启：随时输入并回车，立即打断并重新回答…'
                : '输入指令…（Ctrl+V 粘贴图片 · @ 引用文件 · / 快捷命令 · 运行中可直接插队）'
            }
            className="w-full resize-none bg-transparent px-2 py-1 text-[13px] text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none"
          />

          <div className="mt-1.5 flex items-center justify-between gap-2 px-1">
            <div className="flex items-center gap-1.5">
              <button
                type="button"
                onClick={() => void pickAttachments()}
                title={caps.nativeFiles ? '添加附件（桌面原生文件选择）' : '添加附件'}
                className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <Paperclip className="h-3.5 w-3.5" />
              </button>
              {caps.hostBridge && (
                <>
                  <button
                    type="button"
                    onClick={() => void readClipboardToComposer()}
                    title="读取系统剪贴板并导入提问"
                    className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <ClipboardPaste className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => void captureScreenshot()}
                    title="截取屏幕并添加到提问附件"
                    className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Camera className="h-3.5 w-3.5" />
                  </button>
                </>
              )}

              <button
                type="button"
                onClick={() => void toggleMasterMode()}
                title={masterMode ? '主人模式已开启：输入可立即打断当前回答' : '开启主人模式（随时打断重答）'}
                className={cn(
                  'inline-flex h-7 items-center gap-1 rounded-md border px-2 text-[11px] font-medium transition-colors cursor-pointer',
                  masterMode
                    ? 'border-amber-500/40 bg-amber-500/15 text-amber-400'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                )}
              >
                <Flame className="h-3 w-3" />
                <span>主人模式</span>
              </button>

              {/* Permission Picker */}
              <Popover open={permOpen} onOpenChange={setPermOpen}>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    title="切换执行权限模式"
                    className="inline-flex h-7 items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-[11px] font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    {activePerm.icon}
                    <span>{activePerm.label}</span>
                    <ChevronUp className="h-3 w-3 opacity-60" />
                  </button>
                </PopoverTrigger>
                <PopoverContent side="top" className="w-64 p-1.5">
                  <div className="px-2 py-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    执行权限
                  </div>
                  {PERM_OPTIONS.map((opt) => (
                    <button
                      key={opt.mode}
                      type="button"
                      onClick={() => {
                        void setPermissionMode(opt.mode);
                        setPermOpen(false);
                      }}
                      className={cn(
                        'flex w-full items-start gap-2 rounded-md px-2 py-1.5 text-left transition-colors cursor-pointer',
                        opt.mode === permissionMode
                          ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                          : 'hover:bg-[var(--bg-hover)]'
                      )}
                    >
                      <span className="mt-0.5 shrink-0">{opt.icon}</span>
                      <div className="min-w-0 flex-1">
                        <div className="text-xs font-medium">{opt.label}</div>
                        <div className="text-[10px] text-[var(--text-muted)]">{opt.desc}</div>
                      </div>
                    </button>
                  ))}
                </PopoverContent>
              </Popover>

              {/* Model Picker */}
              <Popover open={modelOpen} onOpenChange={setModelOpen}>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    className="inline-flex h-7 max-w-[180px] items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-[11px] font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-400" />
                    <span className="truncate">{currentModel || '未配置模型'}</span>
                    <ChevronUp className="h-3 w-3 shrink-0 opacity-60" />
                  </button>
                </PopoverTrigger>
                <PopoverContent side="top" className="w-64 p-1.5">
                  <div className="px-2 py-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    切换模型
                  </div>
                  <div className="max-h-56 overflow-y-auto space-y-1.5">
                    {(modelsData.groups || []).map((g) => (
                      <div key={g.id} className="space-y-0.5">
                        <div className="px-2 pt-1 text-[10px] font-semibold text-[var(--text-muted)]">
                          {g.name}
                        </div>
                        {(g.models || []).map((m) => (
                          <button
                            key={`${g.id}:${m}`}
                            type="button"
                            onClick={() => {
                              void switchModel(m);
                              setModelOpen(false);
                            }}
                            className={cn(
                              'flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs cursor-pointer',
                              m === currentModel
                                ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                            )}
                          >
                            <span className="truncate">{m}</span>
                            {m === currentModel && <Check className="h-3.5 w-3.5 shrink-0" />}
                          </button>
                        ))}
                      </div>
                    ))}
                    {(() => {
                      const grouped = new Set((modelsData.groups || []).flatMap((g) => g.models || []));
                      const rest = models.filter((m) => !grouped.has(m));
                      if (!rest.length) return null;
                      return (
                        <div className="space-y-0.5">
                          {(modelsData.groups || []).length > 0 && (
                            <div className="px-2 pt-1 text-[10px] font-semibold text-[var(--text-muted)]">
                              默认端点
                            </div>
                          )}
                          {rest.map((m) => (
                            <button
                              key={m}
                              type="button"
                              onClick={() => {
                                void switchModel(m);
                                setModelOpen(false);
                              }}
                              className={cn(
                                'flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs cursor-pointer',
                                m === currentModel
                                  ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                              )}
                            >
                              <span className="truncate">{m}</span>
                              {m === currentModel && <Check className="h-3.5 w-3.5 shrink-0" />}
                            </button>
                          ))}
                        </div>
                      );
                    })()}
                  </div>
                  <div className="mt-1.5 border-t border-[var(--border-subtle)] pt-1.5">
                    <Input
                      value={customModel}
                      onChange={(e) => setCustomModel(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' && customModel.trim()) {
                          e.preventDefault();
                          void switchModel(customModel.trim());
                          setCustomModel('');
                          setModelOpen(false);
                        }
                      }}
                      placeholder="输入模型名回车…"
                    />
                  </div>
                </PopoverContent>
              </Popover>
            </div>

            <div className="flex items-center gap-1.5">
              {busy && (
                <button
                  type="button"
                  onClick={stopStreaming}
                  className="inline-flex h-7 items-center gap-1 rounded-md border border-red-500/35 bg-red-500/15 px-2.5 text-xs font-medium text-red-400 hover:bg-red-500/25 cursor-pointer"
                >
                  <Square className="h-2.5 w-2.5 fill-current" />
                  <span>停止</span>
                </button>
              )}
              <button
                type="button"
                onClick={handleSend}
                disabled={!input.trim()}
                title={busy ? (masterMode ? '立即打断并重新回答' : '发送插队引导') : '发送'}
                className={cn(
                  'inline-flex h-7 items-center justify-center rounded-md transition-colors disabled:opacity-40 cursor-pointer',
                  busy && masterMode
                    ? 'gap-1 bg-amber-500 px-2.5 text-xs font-medium text-zinc-950 hover:bg-amber-400'
                    : 'w-7 bg-[var(--accent)] text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]'
                )}
              >
                <ArrowUp className="h-4 w-4" />
                {busy && masterMode && <span>立即打断</span>}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
