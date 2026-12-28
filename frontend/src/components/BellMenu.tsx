import { useCallback, useEffect, useRef, useState } from 'react';
import { Bell, CheckCircle2, Loader2, X } from 'lucide-react';
import { toast } from 'sonner';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { cn } from '@/lib/utils';
import type { BellNotice, BellResponse, BellRunningTask } from '@/lib/types';

/**
 * 标题栏铃铛：只展示运行中任务（状态/已用时实时跳/可取消）+ 完成提醒，
 * 不是任务中心。数据契约 GET /api/bell，Wails 事件 bell:update 触发刷新；
 * 打开面板即标已读（POST /api/bell/notices/read {all:true}）。
 */

function toMs(value: string | number): number {
  if (typeof value === 'number') return value < 1e12 ? value * 1000 : value;
  const t = Date.parse(value);
  if (!Number.isNaN(t)) return t;
  const n = Number(value);
  return n > 0 ? (n < 1e12 ? n * 1000 : n) : Date.now();
}

function fmtElapsed(ms: number): string {
  const totalSec = Math.max(0, Math.floor(ms / 1000));
  if (totalSec < 60) return `${totalSec} 秒`;
  const min = Math.floor(totalSec / 60);
  const sec = totalSec % 60;
  if (min < 60) return sec > 0 ? `${min} 分 ${sec} 秒` : `${min} 分`;
  const h = Math.floor(min / 60);
  return `${h} 小时 ${min % 60} 分`;
}

function fmtAgo(ms: number): string {
  const diff = Date.now() - ms;
  if (diff < 60_000) return '刚刚';
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前`;
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前`;
  return new Date(ms).toLocaleDateString('zh-CN', { month: 'numeric', day: 'numeric' });
}

const STATUS_LABEL: Record<string, string> = {
  running: '运行中',
  queued: '排队中',
  waiting: '等待中',
  waiting_approval: '等待审批',
  paused: '已暂停',
};

export function BellMenu() {
  const { setActiveView } = useUIStore();
  const { switchSession, currentSessionId } = useWorkbenchStore();
  const [open, setOpen] = useState(false);
  const [data, setData] = useState<BellResponse>({ running: [], notices: [], unread: 0 });
  const [loadError, setLoadError] = useState(false);
  const [cancelling, setCancelling] = useState<string>('');
  const [nowTick, setNowTick] = useState(() => Date.now());
  const openRef = useRef(open);
  openRef.current = open;

  const refresh = useCallback(async () => {
    try {
      const res = await api.getBell();
      setData({
        running: res.running || [],
        notices: res.notices || [],
        unread: typeof res.unread === 'number' ? res.unread : (res.notices || []).filter((n) => !n.read).length,
      });
      setLoadError(false);
    } catch {
      // 后端未就绪时静默降级：不弹错、不显示角标，面板内给出说明
      setLoadError(true);
    }
  }, []);

  useEffect(() => {
    void refresh();
    const off = onWailsEvent('bell:update', () => {
      void refresh();
    });
    // 事件丢失时兜底：面板打开期间每 15 秒拉一次
    const timer = window.setInterval(() => {
      if (openRef.current) void refresh();
    }, 15_000);
    return () => {
      off();
      window.clearInterval(timer);
    };
  }, [refresh]);

  // 运行中任务已用时实时跳（仅面板打开且有运行中任务时 tick）
  useEffect(() => {
    if (!open || data.running.length === 0) return;
    setNowTick(Date.now());
    const timer = window.setInterval(() => setNowTick(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, data.running.length]);

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (!next) return;
    void refresh();
    // 打开面板标已读
    if (data.unread > 0 || data.notices.some((n) => !n.read)) {
      setData((prev) => ({
        ...prev,
        unread: 0,
        notices: prev.notices.map((n) => ({ ...n, read: true })),
      }));
      void api.markBellNoticesRead().catch(() => {});
    }
  };

  const jumpToSession = (sessionId?: string) => {
    setOpen(false);
    setActiveView('chat');
    if (sessionId && sessionId !== currentSessionId) {
      void switchSession(sessionId);
    }
  };

  const cancelTask = async (task: BellRunningTask) => {
    if (cancelling) return;
    setCancelling(task.id);
    try {
      await api.cancelBellTask(task.id);
      toast.success('已取消任务');
      await refresh();
    } catch (e) {
      toast.error('取消失败: ' + (e as Error).message);
    } finally {
      setCancelling('');
    }
  };

  const unread = loadError ? 0 : data.unread;

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          type="button"
          title={unread > 0 ? `运行中任务与提醒（${unread} 条未读）` : '运行中任务与提醒'}
          aria-label="运行中任务与提醒"
          className={cn(
            'no-drag relative inline-flex h-7 w-7 items-center justify-center rounded-md transition-colors cursor-pointer',
            open || data.running.length > 0
              ? 'text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
              : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
          )}
        >
          <Bell className="h-4 w-4" />
          {unread > 0 && (
            <span
              key={unread}
              className="fw-badge-pop absolute -right-0.5 -top-0.5 flex h-3.5 min-w-3.5 items-center justify-center rounded-full bg-[var(--accent)] px-0.5 text-[9px] font-semibold leading-none text-[var(--accent-fg)]"
            >
              {unread > 99 ? '99+' : unread}
            </span>
          )}
          {unread === 0 && data.running.length > 0 && (
            <span className="fw-breathe-dot absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-[var(--accent)]" />
          )}
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="fw-popover-anim w-[340px] p-0">
        <div className="flex items-center justify-between border-b border-[var(--border-subtle)] px-3.5 py-2.5">
          <span className="text-xs font-semibold text-[var(--text-primary)]">运行中与提醒</span>
          {data.running.length > 0 && (
            <span className="rounded-full bg-[var(--accent-soft)] px-2 py-0.5 text-[10px] font-medium text-[var(--accent)]">
              {data.running.length} 个运行中
            </span>
          )}
        </div>

        <div className="max-h-[420px] overflow-y-auto">
          {loadError ? (
            <div className="px-3.5 py-6 text-center text-xs leading-relaxed text-[var(--text-muted)]">
              暂时获取不到任务状态
              <div className="mt-0.5 text-[11px]">后端铃铛接口未就绪或暂时不可用，稍后再打开看看</div>
            </div>
          ) : (
            <>
              {/* 运行中任务 */}
              <div className="px-1.5 py-1.5">
                <div className="px-2 pb-1 pt-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                  运行中
                </div>
                {data.running.length === 0 ? (
                  <div className="px-2 py-2 text-xs text-[var(--text-muted)]">现在没有正在跑的任务</div>
                ) : (
                  data.running.map((task) => (
                    <div
                      key={task.id}
                      className="group flex items-start gap-2 rounded-lg px-2 py-2 transition-colors hover:bg-[var(--bg-hover)]"
                    >
                      <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-[var(--accent)]" />
                      <button
                        type="button"
                        onClick={() => jumpToSession(task.session_id)}
                        title={task.session_id ? '跳到对应对话' : task.title}
                        className="min-w-0 flex-1 text-left cursor-pointer"
                      >
                        <span className="block truncate text-xs font-medium text-[var(--text-primary)]">
                          {task.title || '未命名任务'}
                        </span>
                        <span className="mt-0.5 block text-[11px] tabular-nums text-[var(--text-muted)]">
                          {STATUS_LABEL[task.status] || task.status || '运行中'} · 已用时{' '}
                          {fmtElapsed(nowTick - toMs(task.started_at))}
                        </span>
                      </button>
                      <button
                        type="button"
                        disabled={cancelling === task.id}
                        onClick={() => void cancelTask(task)}
                        title="取消这个任务"
                        className="shrink-0 rounded-md px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] transition-colors hover:bg-[var(--danger)]/12 hover:text-[var(--danger)] disabled:opacity-40 cursor-pointer"
                      >
                        {cancelling === task.id ? '取消中…' : '取消'}
                      </button>
                    </div>
                  ))
                )}
              </div>

              {/* 完成提醒 */}
              <div className="border-t border-[var(--border-subtle)] px-1.5 py-1.5">
                <div className="px-2 pb-1 pt-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                  提醒
                </div>
                {data.notices.length === 0 ? (
                  <div className="px-2 py-2 text-xs text-[var(--text-muted)]">暂无提醒</div>
                ) : (
                  data.notices.map((notice: BellNotice) => (
                    <button
                      key={notice.id}
                      type="button"
                      onClick={() => jumpToSession(notice.session_id)}
                      title={notice.session_id ? '跳到对应对话' : notice.title}
                      className="flex w-full items-start gap-2 rounded-lg px-2 py-2 text-left transition-colors hover:bg-[var(--bg-hover)] cursor-pointer"
                    >
                      {notice.kind === 'done' || notice.kind === 'completed' ? (
                        <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--success)]" />
                      ) : notice.kind === 'failed' || notice.kind === 'error' ? (
                        <X className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--danger)]" />
                      ) : (
                        <Bell className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
                      )}
                      <span className="min-w-0 flex-1">
                        <span className="flex items-baseline gap-1.5">
                          <span
                            className={cn(
                              'truncate text-xs',
                              notice.read
                                ? 'text-[var(--text-secondary)]'
                                : 'font-medium text-[var(--text-primary)]'
                            )}
                          >
                            {notice.title}
                          </span>
                          {!notice.read && (
                            <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--accent)]" />
                          )}
                          <span className="ml-auto shrink-0 text-[10px] text-[var(--text-muted)]">
                            {fmtAgo(toMs(notice.created_at))}
                          </span>
                        </span>
                        {notice.body && (
                          <span className="mt-0.5 line-clamp-2 block text-[11px] leading-relaxed text-[var(--text-muted)]">
                            {notice.body}
                          </span>
                        )}
                      </span>
                    </button>
                  ))
                )}
              </div>
            </>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
