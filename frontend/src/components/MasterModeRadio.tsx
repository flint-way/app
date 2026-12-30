import React from 'react';
import { Flame, ListOrdered } from 'lucide-react';
import { useChatStream } from '@/store/chatStore';
import { cn } from '@/lib/utils';

/**
 * 主人模式 radio（对话输入区）：默认关。
 * 关 = 排队：中途发的话等当前回答完成再处理（FollowUp）；
 * 开 = 主人抢占：立刻打断当前回答、按新话改向重答（Preempt）。
 */
export function MasterModeRadio({ compact = false }: { compact?: boolean }) {
  const { masterMode, toggleMasterMode } = useChatStream();
  const options = [
    {
      value: false,
      label: '排队',
      icon: <ListOrdered className="h-3 w-3 shrink-0" />,
      title: '排队（默认）：它忙的时候你发的话先排队，等它说完再处理',
    },
    {
      value: true,
      label: compact ? '抢占' : '主人抢占',
      icon: <Flame className="h-3 w-3 shrink-0" />,
      title: '主人模式：你一开口就打断它，立刻按新话改向重答',
    },
  ];
  return (
    <div
      role="radiogroup"
      aria-label="它忙的时候，你的话怎么处理"
      className="inline-flex h-7 shrink-0 flex-nowrap items-center whitespace-nowrap rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-0.5"
    >
      {options.map((opt) => {
        const active = masterMode === opt.value;
        return (
          <button
            key={String(opt.value)}
            type="button"
            role="radio"
            aria-checked={active}
            title={opt.title}
            onClick={() => {
              if (!active) void toggleMasterMode(opt.value);
            }}
            className={cn(
              'inline-flex h-full shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap rounded px-2 text-[11px] font-medium transition-colors',
              active
                ? opt.value
                  ? 'bg-[var(--accent)] text-[var(--accent-fg)]'
                  : 'bg-[var(--bg-hover)] text-[var(--text-primary)]'
                : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
            )}
          >
            {opt.icon}
            <span>{opt.label}</span>
          </button>
        );
      })}
    </div>
  );
}
