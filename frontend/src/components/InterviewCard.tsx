import { useEffect, useState } from 'react';
import {
  AlertCircle,
  BookOpenText,
  Check,
  ClipboardList,
  Loader2,
  MessagesSquare,
  Play,
  Scale,
  Target,
  X,
  Zap,
} from 'lucide-react';
import { toast } from 'sonner';
import { useChatInterview, useChatStream } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import type { InterviewPlan, RequirementSheet } from '@/lib/types';

const STAGE_LABEL: Record<string, string> = {
  intake: '收到目标',
  decompose: '拆解决策点中',
  questioning: '逐个确认中',
  planning: '生成计划中',
  confirming: '等待你确认计划',
  ready: '计划已确认',
  aborted: '已放弃',
};

function SheetSummary({ sheet }: { sheet: RequirementSheet }) {
  const decisions = sheet.decisions || [];
  if (!decisions.length && !sheet.undecided?.length) return null;
  return (
    <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2.5">
      <div className="mb-1.5 text-[11px] font-semibold text-[var(--text-secondary)]">已确认的需求单</div>
      {decisions.length > 0 && (
        <ul className="space-y-1 text-xs text-[var(--text-secondary)]">
          {decisions.map((d, i) => (
            <li key={`${d.decision_id}-${i}`} className="flex gap-1.5">
              <Check className="mt-0.5 h-3 w-3 shrink-0 text-[var(--success)]" />
              <span>
                {d.label || d.value}
                {d.source === 'assumed' && (
                  <span className="ml-1 text-[10px] text-[var(--text-muted)]">（默认值假设）</span>
                )}
                {d.source === 'free' && (
                  <span className="ml-1 text-[10px] text-[var(--text-muted)]">（你的补充）</span>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
      {sheet.undecided && sheet.undecided.length > 0 && (
        <div className="mt-1.5 text-[11px] text-[var(--text-muted)]">
          以下为默认值假设，执行中如不合适可随时调整：{sheet.undecided.join('、')}
        </div>
      )}
    </div>
  );
}

function PlanSection({
  title,
  items,
  icon,
}: {
  title: string;
  items?: string[];
  icon?: React.ReactNode;
}) {
  if (!items?.length) return null;
  return (
    <div>
      <div className="mb-1 flex items-center gap-1.5 text-[11px] font-semibold text-[var(--text-secondary)]">
        {icon}
        {title}
      </div>
      <ul className="space-y-0.5 pl-1 text-xs leading-relaxed text-[var(--text-secondary)]">
        {items.map((it, i) => (
          <li key={i} className="flex gap-1.5">
            <span className="shrink-0 text-[var(--text-muted)]">·</span>
            <span>{it}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function PlanChecklist({ plan }: { plan: InterviewPlan }) {
  const [checked, setChecked] = useState<Record<number, boolean>>({});
  const steps = plan.steps || [];
  return (
    <div className="space-y-3">
      {(plan.in_scope?.length || plan.out_of_scope?.length) && (
        <div className="grid gap-3 sm:grid-cols-2">
          <PlanSection title="范围 · 做" items={plan.in_scope} icon={<Target className="h-3 w-3 text-[var(--accent)]" />} />
          <PlanSection title="范围 · 不做" items={plan.out_of_scope} icon={<X className="h-3 w-3 text-[var(--text-muted)]" />} />
        </div>
      )}

      <div>
        <div className="mb-1.5 flex items-center justify-between text-[11px] font-semibold text-[var(--text-secondary)]">
          <span className="flex items-center gap-1.5">
            <ClipboardList className="h-3 w-3 text-[var(--accent)]" />
            实施步骤
          </span>
          <span className="font-normal text-[var(--text-muted)]">
            可勾选核对 {Object.values(checked).filter(Boolean).length}/{steps.length}
          </span>
        </div>
        <ol className="space-y-1.5">
          {steps.map((st, i) => {
            const on = Boolean(checked[i]);
            return (
              <li key={i}>
                <button
                  type="button"
                  onClick={() => setChecked((p) => ({ ...p, [i]: !p[i] }))}
                  className={cn(
                    'flex w-full items-start gap-2.5 rounded-xl border px-3 py-2 text-left transition-colors cursor-pointer',
                    on
                      ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)]'
                      : 'border-[var(--border-subtle)] bg-[var(--bg-base)] hover:border-[var(--border-strong)]'
                  )}
                >
                  <span
                    className={cn(
                      'mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border',
                      on
                        ? 'border-[var(--accent)] bg-[var(--accent)] text-[var(--accent-fg)]'
                        : 'border-[var(--border-strong)] text-transparent'
                    )}
                  >
                    <Check className="h-3 w-3" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span
                      className={cn(
                        'block text-[13px] font-medium',
                        on ? 'text-[var(--text-muted)] line-through' : 'text-[var(--text-primary)]'
                      )}
                    >
                      {i + 1}. {st.title}
                    </span>
                    {st.detail && (
                      <span className="mt-0.5 block text-xs leading-relaxed text-[var(--text-secondary)]">
                        {st.detail}
                      </span>
                    )}
                    {st.acceptance && (
                      <span className="mt-0.5 block text-[11px] text-[var(--text-muted)]">
                        验收：{st.acceptance}
                      </span>
                    )}
                  </span>
                </button>
              </li>
            );
          })}
        </ol>
      </div>

      <PlanSection title="取舍" items={plan.tradeoffs} icon={<Scale className="h-3 w-3 text-[var(--accent)]" />} />
      <PlanSection title="验收方式" items={plan.acceptance} icon={<Check className="h-3 w-3 text-[var(--success)]" />} />
      <PlanSection title="风险" items={plan.risks} icon={<AlertCircle className="h-3 w-3 text-[var(--danger)]" />} />
    </div>
  );
}

/**
 * 自动反问卡片：评估判定任务模糊/高风险后出现，问题由模型基于当前
 * 任务动态生成；逐个确认（选项/自由补充/直接做逃生口）→ 实施计划
 * 清单 → 确认执行。状态由 chatStore.interview 驱动。
 */
export function InterviewCard() {
  const {
    interview,
    answerInterview,
    justDoItInterview,
    confirmInterviewPlan,
    dismissInterview,
    abandonInterviewAndSend,
  } = useChatInterview();
  const { busy } = useChatStream();
  const [selected, setSelected] = useState<string>('');
  const [freeText, setFreeText] = useState('');
  const [feedbackOpen, setFeedbackOpen] = useState(false);
  const [feedback, setFeedback] = useState('');

  const question = interview?.question || null;
  useEffect(() => {
    setSelected('');
    setFreeText('');
  }, [question?.decision_id, interview?.interviewId]);
  useEffect(() => {
    setFeedbackOpen(false);
    setFeedback('');
  }, [interview?.plan]);

  if (!interview) return null;

  const plan = interview.plan || null;
  const sheet = interview.sheet || null;
  const showPlan = Boolean(plan) || interview.stage === 'confirming';
  const remaining = question?.remaining;

  const submitAnswer = () => {
    const free = freeText.trim();
    const value = free || selected;
    if (!value) {
      toast.warning('请先选择一个选项，或填写自由补充');
      return;
    }
    void answerInterview(value);
  };

  const submitFeedback = () => {
    const text = feedback.trim();
    if (!text) {
      toast.warning('请先写下修改意见');
      return;
    }
    void confirmInterviewPlan(false, text);
  };

  return (
    <div className="fw-msg-in rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 shadow-[var(--shadow-card)]">
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <MessagesSquare className="h-4 w-4 text-[var(--accent)]" />
          <span className="text-xs font-semibold text-[var(--text-primary)]">先确认几个关键问题</span>
          <span className="rounded-full bg-[var(--bg-elevated)] px-2 py-0.5 text-[10px] text-[var(--text-muted)]">
            {STAGE_LABEL[interview.stage] || interview.stage}
          </span>
        </div>
        {!showPlan && typeof remaining === 'number' && remaining > 0 && (
          <span className="text-[11px] text-[var(--text-muted)]">还剩约 {remaining} 个问题</span>
        )}
        <button
          type="button"
          onClick={dismissInterview}
          title="放弃本次访谈（不影响普通对话）"
          className="rounded-md p-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>

      {interview.reason && (
        <div className="mb-3 flex items-start gap-2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs leading-relaxed text-[var(--text-secondary)]">
          <MessagesSquare className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
          <span>
            <span className="font-medium text-[var(--text-primary)]">为什么先问你：</span>
            {interview.reason}
          </span>
        </div>
      )}

      <div className="mb-3 text-[13px] leading-relaxed text-[var(--text-primary)]">
        <span className="text-[var(--text-muted)]">目标：</span>
        {plan?.goal || sheet?.goal || interview.goal}
      </div>

      {interview.error && (
        <div className="mb-3 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs text-[var(--text-secondary)]">
          <div className="flex items-start gap-2">
            <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{interview.error}</span>
          </div>
          <div className="mt-2 flex flex-wrap justify-end gap-2">
            <button
              type="button"
              onClick={() => void abandonInterviewAndSend()}
              className="rounded-lg px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              放弃访谈，直接执行
            </button>
            {!showPlan && (
              <button
                type="button"
                onClick={() => void justDoItInterview()}
                className="rounded-lg border border-[var(--accent)]/40 px-3.5 py-1.5 text-xs font-medium text-[var(--accent-hover)] transition-colors hover:bg-[var(--accent-soft)] cursor-pointer"
              >
                重试生成计划
              </button>
            )}
          </div>
        </div>
      )}

      {interview.busy ? (
        <div className="flex items-center gap-2.5 py-2 text-xs text-[var(--text-secondary)]">
          <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--accent)]" />
          <span>{showPlan ? '正在处理你的确认…' : question ? '正在整理下一个问题…' : '正在整理问题…'}</span>
        </div>
      ) : showPlan ? (
        <div className="space-y-3">
          {sheet && <SheetSummary sheet={sheet} />}
          {plan ? (
            <PlanChecklist plan={plan} />
          ) : (
            <div className="text-xs text-[var(--text-secondary)]">
              需求已摸清，确认后将按需求单直接开始执行。
            </div>
          )}

          {feedbackOpen && (
            <textarea
              value={feedback}
              onChange={(e) => setFeedback(e.target.value)}
              rows={3}
              autoFocus
              placeholder="说说哪里要改：范围、步骤顺序、取舍、验收方式都可以…"
              className="w-full resize-none rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs leading-relaxed text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:border-[var(--accent)] focus:outline-none"
            />
          )}

          <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
            {feedbackOpen ? (
              <>
                <button
                  type="button"
                  onClick={() => setFeedbackOpen(false)}
                  className="rounded-lg px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] cursor-pointer"
                >
                  取消
                </button>
                <button
                  type="button"
                  onClick={submitFeedback}
                  className="rounded-lg border border-[var(--accent)]/40 px-3.5 py-1.5 text-xs font-medium text-[var(--accent-hover)] transition-colors hover:bg-[var(--accent-soft)] cursor-pointer"
                >
                  提交修改意见
                </button>
              </>
            ) : (
              <button
                type="button"
                onClick={() => setFeedbackOpen(true)}
                className="rounded-lg px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                提修改意见
              </button>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() => void confirmInterviewPlan(true)}
              title={busy ? '当前有任务正在执行，请先停止或等它完成' : '按此计划开始执行'}
              className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--accent)] px-3.5 py-1.5 text-xs font-medium text-[var(--accent-fg)] shadow-xs transition-colors hover:bg-[var(--accent-hover)] disabled:opacity-40 cursor-pointer"
            >
              <Play className="h-3 w-3 fill-current" />
              确认执行
            </button>
          </div>
        </div>
      ) : question ? (
        <div className="space-y-3">
          <div className="text-[14px] font-medium leading-relaxed text-[var(--text-primary)]">
            {question.question}
          </div>
          {question.why && (
            <div className="text-xs leading-relaxed text-[var(--text-secondary)]">
              <span className="font-medium text-[var(--accent-hover)]">为什么问这个：</span>
              {question.why}
            </div>
          )}
          {question.terms && Object.keys(question.terms).length > 0 && (
            <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2">
              <div className="mb-1 flex items-center gap-1.5 text-[11px] font-semibold text-[var(--text-secondary)]">
                <BookOpenText className="h-3 w-3 text-[var(--accent)]" />
                术语通俗解释
              </div>
              <ul className="space-y-0.5 text-xs leading-relaxed text-[var(--text-secondary)]">
                {Object.entries(question.terms).map(([term, explain]) => (
                  <li key={term}>
                    <span className="font-medium text-[var(--text-primary)]">{term}</span>
                    <span className="text-[var(--text-muted)]"> — </span>
                    {explain}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {question.options && question.options.length > 0 && (
            <div className="grid gap-1.5 sm:grid-cols-2">
              {question.options.slice(0, 5).map((opt) => {
                const desc = opt.description || opt.explanation;
                const isSel = selected === opt.id && !freeText.trim();
                return (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => setSelected(opt.id)}
                    className={cn(
                      'rounded-xl border px-3 py-2 text-left transition-colors cursor-pointer',
                      isSel
                        ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                        : 'border-[var(--border-subtle)] bg-[var(--bg-base)] hover:border-[var(--border-strong)]'
                    )}
                  >
                    <span className="flex items-center gap-1.5 text-[13px] font-medium text-[var(--text-primary)]">
                      {isSel && <Check className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />}
                      {opt.label}
                      {question.default === opt.id && (
                        <span className="rounded-full bg-[var(--bg-elevated)] px-1.5 py-px text-[10px] font-normal text-[var(--text-muted)]">
                          推荐默认
                        </span>
                      )}
                    </span>
                    {desc && (
                      <span className="mt-0.5 block text-[11px] leading-relaxed text-[var(--text-muted)]">
                        {desc}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}

          <input
            type="text"
            value={freeText}
            onChange={(e) => setFreeText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault();
                submitAnswer();
              }
            }}
            placeholder={
              question.options?.length
                ? '或其他想法（填写后以补充内容为准，回车提交）'
                : '请输入你的回答（回车提交）'
            }
            className="w-full rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] transition-colors focus:border-[var(--accent)] focus:outline-none"
          />

          <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
            <button
              type="button"
              onClick={() => void justDoItInterview()}
              title="跳过剩余问题，未定项用默认值假设，直接出计划"
              className="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <Zap className="h-3.5 w-3.5 text-[var(--accent)]" />
              直接做，别问了
            </button>
            <button
              type="button"
              onClick={submitAnswer}
              className="rounded-lg bg-[var(--accent)] px-3.5 py-1.5 text-xs font-medium text-[var(--accent-fg)] shadow-xs transition-colors hover:bg-[var(--accent-hover)] cursor-pointer"
            >
              {typeof remaining === 'number' && remaining <= 1 ? '提交并出计划' : '提交并继续'}
            </button>
          </div>
        </div>
      ) : (
        <div className="py-1 text-xs text-[var(--text-secondary)]">
          访谈状态异常（阶段：{interview.stage}），可点右上角放弃后改用普通对话。
        </div>
      )}
    </div>
  );
}
