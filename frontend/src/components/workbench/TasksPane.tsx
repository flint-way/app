import { useChatApproval, useChatStream, useUIStore } from '@/store/useFlintwayStore';
import { CheckCircle2, Circle } from 'lucide-react';
import { cn } from '@/lib/utils';

export function TasksPane() {
  const { liveSteps } = useChatStream();
  const { approvalHistory } = useChatApproval();
  const { taskHistory } = useUIStore();

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">当前任务进度</div>
        {liveSteps.length === 0 ? (
          <div className="text-[11px] text-[var(--text-muted)]">当前没有进行中的任务步骤</div>
        ) : (
          <div className="space-y-1.5">
            {liveSteps.map((s, idx) => (
              <div
                key={idx}
                className="flex items-center gap-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs"
              >
                {s.status === 'done' ? (
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-[var(--success)]" />
                ) : (
                  <Circle className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                )}
                <span className={cn(s.status === 'done' && 'line-through text-[var(--text-muted)]')}>
                  {s.title || s.text || `步骤 ${idx + 1}`}
                </span>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">本地命令历史</div>
        {taskHistory.length === 0 ? (
          <div className="text-[11px] text-[var(--text-muted)]">暂无命令记录</div>
        ) : (
          <div className="space-y-1">
            {taskHistory.map((h, i) => (
              <div
                key={i}
                className="flex items-center gap-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs"
              >
                <span className="font-mono text-[10px] text-[var(--text-muted)]">{h.at}</span>
                <span className="truncate">{h.name}</span>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">审批复核</div>
        {approvalHistory.length === 0 ? (
          <div className="text-[11px] text-[var(--text-muted)]">暂无审批记录</div>
        ) : (
          <div className="space-y-1">
            {approvalHistory.map((a, i) => (
              <div
                key={i}
                className="flex items-center gap-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs"
              >
                <span className="font-mono text-[10px] text-[var(--text-muted)]">{a.at}</span>
                <span className="truncate">
                  {a.tool} · {a.approved ? (a.always ? '本会话放行' : '允许本次') : '已拒绝'}
                  {a.reason ? ` · ${a.reason}` : ''}
                </span>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
