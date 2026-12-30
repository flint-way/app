import { useCallback, useEffect, useRef, useState } from 'react';
import { AlertTriangle, Bell, CheckCircle2, Loader2, Sparkles, X } from 'lucide-react';
import { toast } from 'sonner';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { useChatNotice, useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { cn } from '@/lib/utils';
import type { BellNotice, BellResponse, BellRunningTask } from '@/lib/types';

/**
 * 标题栏铃铛 = 任务中心 + 主动消息统一入口。
 * 路由：有源提醒点击跳对应对话；无源全局提醒（系统健康/晨报/感知等）
 * 只在这里出现，点击「分析一下」新建对话自动发送让 agent 分析，
 * 绝不插进当前对话。打开面板不标已读，点条目或「全部已读」才标。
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
  waiting_approval: '等你确认',
  paused: '已暂停',
};

const isFailed = (n: BellNotice) => /failed|error/.test(n.kind || '');
const isDone = (n: BellNotice) => /done|completed/.test(n.kind || '');
const sourceOf = (n: BellNotice) => n.source_conversation_id || n.session_id || '';

export function BellMenu() {
  const { setActiveView } = useUIStore();
  const { switchSession, currentSessionId } = useWorkbenchStore();
  const { openBellNotice } = useChatNotice();
  const [open, setOpen] = useState(false);
  const [data, setData] = useState<BellResponse>({ running: [], notices: [], unread: 0 });
  const [loadError, setLoadError] = useState(false);
  const [cancelling, setCancelling] = useState<string>('');
  const [opening, setOpening] = useState<string>('');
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
        pending_approvals: res.pending_approvals,
      });
      setLoadError(false);
    } catch {
      setLoadError(true);
    }
  }, []);

  useEffect(() => {
    void refresh();
    const off = onWailsEvent('bell:update', () => {
      void refresh();
    });
    const timer = window.setInterval(() => {
      if (openRef.current) void refresh();
    }, 15_000);
    return () => {
      off();
      window.clearInterval(timer);
    };
  }, [refresh]);

  useEffect(() => {
    if (!open || data.running.length === 0) return;
    setNowTick(Date.now());
    const timer = window.setInterval(() => setNowTick(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, data.running.length]);

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (next) void refresh();
  };

  const markAllRead = () => {
    setData((prev) => ({
      ...prev,
      // 角标保留待审批数（后端登记表口径），提醒已读不消除审批提示
      unread: prev.pending_approvals ?? prev.running.filter((r) => r.needs_approval).length,
      notices: prev.notices.map((n) => ({ ...n, read: true })),
    }));
    void api.markBellNoticesRead().catch(() => {});
  };

  const jumpToSession = (sessionId?: string) => {
    // 先关面板再切换：switchSession 在 WorkbenchProvider 里执行，
    // PopoverContent 卸载不会打断它（busy 时停生成+切换见 workbenchStore）。
    setOpen(false);
    setActiveView('chat');
    if (!sessionId) {
      toast.info('这个任务没有关联的对话');
      return;
    }
    if (sessionId === currentSessionId) {
      toast.info('已在该对话中');
      return;
    }
    void switchSession(sessionId);
  };

  const openNotice = async (notice: BellNotice) => {
    if (opening) {
      toast.info('正在打开上一条提醒…');
      return;
    }
    setOpening(notice.id);
    setData((prev) => ({
      ...prev,
      notices: prev.notices.map((n) => (n.id === notice.id ? { ...n, read: true } : n)),
      unread: Math.max(0, prev.unread - (notice.read ? 0 : 1)),
    }));
    setOpen(false);
    try {
      await openBellNotice(notice);
    } finally {
      setOpening('');
      void refresh();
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
  const proactiveNotices = data.notices.filter((n) => !isDone(n) && !isFailed(n));
  const finishedNotices = data.notices.filter((n) => isDone(n) || isFailed(n));
  const hasUnreadNotice = data.notices.some((n) => !n.read);

  const renderNotice = (notice: BellNotice) => {
    const source = sourceOf(notice);
    return (
      <div
        key={notice.id}
        className="flex items-start gap-2 rounded-lg px-2 py-2 transition-colors hover:bg-[var(--bg-hover)]"
      >
        {isDone(notice) ? (
          <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--success)]" />
        ) : isFailed(notice) ? (
          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--danger)]" />
        ) : (
          <Sparkles className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
        )}
        <button
          type="button"
          disabled={Boolean(opening)}
          onClick={() => void openNotice(notice)}
          title={source ? '跳到对应对话' : '新建对话，让 agent 分析这条提醒'}
          className="min-w-0 flex-1 text-left cursor-pointer"
        >
          <span className="flex items-baseline gap-1.5">
            <span
              className={cn(
                'truncate text-xs',
                notice.read ? 'text-[var(--text-secondary)]' : 'font-medium text-[var(--text-primary)]'
              )}
            >
              {notice.title}
            </span>
            {!notice.read && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--accent)]" />}
            <span className="ml-auto shrink-0 text-[10px] text-[var(--text-muted)]">
              {fmtAgo(toMs(notice.created_at))}
            </span>
          </span>
          {notice.body && (
            <span className="mt-0.5 line-clamp-2 block text-[11px] leading-relaxed text-[var(--text-muted)]">
              {notice.body}
            </span>
          )}
        </button>
        <button
          type="button"
          disabled={opening === notice.id}
          onClick={() => void openNotice(notice)}
          className={cn(
            'shrink-0 rounded-md px-2 py-1 text-[11px] font-medium transition-colors disabled:opacity-40 cursor-pointer',
            source
              ? 'text-[var(--text-secondary)] hover:bg-[var(--bg-muted)]'
              : 'bg-[var(--accent)] text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]'
          )}
        >
          {opening === notice.id ? '打开中…' : source ? '查看对话' : '分析一下'}
        </button>
      </div>
    );
  };

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          type="button"
          title={unread > 0 ? `任务与提醒（${unread} 条需要你看）` : '任务与提醒'}
          aria-label="任务与提醒"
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
      <PopoverContent align="end" className="fw-popover-anim w-[360px] p-0">
        <div className="flex items-center justify-between border-b border-[var(--border-subtle)] px-3.5 py-2.5">
          <span className="text-xs font-semibold text-[var(--text-primary)]">任务与提醒</span>
          <span className="flex items-center gap-2">
            {data.running.length > 0 && (
              <span className="rounded-full bg-[var(--accent-soft)] px-2 py-0.5 text-[10px] font-medium text-[var(--accent)]">
                {data.running.length} 个运行中
              </span>
            )}
            {hasUnreadNotice && (
              <button
                type="button"
                onClick={markAllRead}
                className="text-[11px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)] cursor-pointer"
              >
                全部已读
              </button>
            )}
          </span>
        </div>

        <div className="max-h-[480px] overflow-y-auto">
          {loadError ? (
            <div className="px-3.5 py-6 text-center text-xs leading-relaxed text-[var(--text-muted)]">
              暂时获取不到任务状态
              <div className="mt-0.5 text-[11px]">后端铃铛接口未就绪或暂时不可用，稍后再打开看看</div>
            </div>
          ) : (
            <>
              <div className="px-1.5 py-1.5">
                <div className="px-2 pb-1 pt-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                  正在运行
                </div>
                {data.running.length === 0 ? (
                  <div className="px-2 py-2 text-xs text-[var(--text-muted)]">现在没有正在跑的任务</div>
                ) : (
                  data.running.map((task) => (
                    <div
                      key={task.id}
                      className="flex items-start gap-2 rounded-lg px-2 py-2 transition-colors hover:bg-[var(--bg-hover)]"
                    >
                      {task.needs_approval ? (
                        <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--warning)]" />
                      ) : (
                        <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-[var(--accent)]" />
                      )}
                      <div className="min-w-0 flex-1">
                        <span className="block truncate text-xs font-medium text-[var(--text-primary)]">
                          {task.title || '未命名任务'}
                        </span>
                        <span className="mt-0.5 line-clamp-2 block text-[11px] leading-relaxed text-[var(--text-muted)]">
                          {task.summary || STATUS_LABEL[task.status] || '运行中'}
                        </span>
                        <span className="mt-0.5 block text-[11px] tabular-nums text-[var(--text-muted)]">
                          {STATUS_LABEL[task.status] || task.status || '运行中'} · 已用时{' '}
                          {fmtElapsed(nowTick - toMs(task.started_at))}
                        </span>
                      </div>
                      <span className="flex shrink-0 flex-col items-end gap-1">
                        {task.session_id && (
                          <button
                            type="button"
                            onClick={() => jumpToSession(task.session_id)}
                            className={cn(
                              'rounded-md px-2 py-1 text-[11px] font-medium transition-colors cursor-pointer',
                              task.needs_approval
                                ? 'bg-[var(--warning)] text-black hover:opacity-90'
                                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-muted)]'
                            )}
                          >
                            {task.needs_approval ? '去确认' : '查看对话'}
                          </button>
                        )}
                        {task.cancellable && (
                          <button
                            type="button"
                            disabled={cancelling === task.id}
                            onClick={() => void cancelTask(task)}
                            className="rounded-md px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] transition-colors hover:bg-[var(--danger)]/12 hover:text-[var(--danger)] disabled:opacity-40 cursor-pointer"
                          >
                            {cancelling === task.id ? '取消中…' : '取消'}
                          </button>
                        )}
                      </span>
                    </div>
                  ))
                )}
              </div>

              <div className="border-t border-[var(--border-subtle)] px-1.5 py-1.5">
                <div className="px-2 pb-1 pt-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                  主动提醒
                </div>
                {proactiveNotices.length === 0 ? (
                  <div className="px-2 py-2 text-xs text-[var(--text-muted)]">暂无主动提醒</div>
                ) : (
                  proactiveNotices.map(renderNotice)
                )}
              </div>

              {finishedNotices.length > 0 && (
                <div className="border-t border-[var(--border-subtle)] px-1.5 py-1.5">
                  <div className="px-2 pb-1 pt-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    已完成与失败
                  </div>
                  {finishedNotices.map(renderNotice)}
                </div>
              )}
            </>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
