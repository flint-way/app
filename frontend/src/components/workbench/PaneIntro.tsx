import React from 'react';
import { CircleHelp } from 'lucide-react';

/**
 * 高级工具的通俗说明卡：这是什么 / 怎么用 / 举个例子。
 * 默认展开，读懂后可点标题折叠；文案必须与真实实现对应，不夸大。
 */
export function PaneIntro({
  title,
  what,
  steps,
  example,
}: {
  title: string;
  what: string;
  steps: string[];
  example: string;
}) {
  return (
    <details
      open
      className="group rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2.5 text-[11px] leading-relaxed text-[var(--text-muted)]"
    >
      <summary className="flex cursor-pointer list-none items-center gap-1.5 font-medium text-[var(--text-secondary)] [&::-webkit-details-marker]:hidden">
        <CircleHelp className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
        {title}：这是什么、怎么用
        <span className="ml-auto text-[10px] font-normal text-[var(--text-muted)] group-open:hidden">
          展开
        </span>
        <span className="ml-auto hidden text-[10px] font-normal text-[var(--text-muted)] group-open:inline">
          收起
        </span>
      </summary>
      <p className="mt-1.5">{what}</p>
      <ol className="mt-1.5 list-decimal space-y-0.5 pl-4">
        {steps.map((step) => (
          <li key={step}>{step}</li>
        ))}
      </ol>
      <p className="mt-1.5 rounded bg-[var(--bg-base)] px-2 py-1.5">
        <span className="font-medium text-[var(--text-secondary)]">举个例子：</span>
        {example}
      </p>
    </details>
  );
}
