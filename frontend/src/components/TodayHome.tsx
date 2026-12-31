import React, { useCallback, useEffect, useState } from 'react';
import {
  AlarmClock,
  BellRing,
  CalendarDays,
  Check,
  ChevronRight,
  Clock,
  ListChecks,
  Loader2,
  Plus,
  Send,
  Sparkles,
  Sun,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useFlintway } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import type { BellResponse, CalendarEvent, PersonalTodo } from '@/lib/types';

/**
 * 今日主页：打开默认进这里——待办、提醒、主动消息、运行中任务一屏。
 * 可在设置「通用」改成默认打开对话。
 */
function greeting(): string {
  const h = new Date().getHours();
  if (h < 6) return '夜深了';
  if (h < 9) return '早上好';
  if (h < 12) return '上午好';
  if (h < 14) return '中午好';
  if (h < 18) return '下午好';
  return '晚上好';
}

function Section({
  title,
  icon,
  action,
  children,
}: {
  title: string;
  icon: React.ReactNode;
  action?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <section className="rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
      <div className="mb-3 flex items-center justify-between">
        <h2 className="flex items-center gap-2 text-[13px] font-semibold text-[var(--text-primary)]">
          <span className="text-[var(--text-muted)]">{icon}</span>
          {title}
        </h2>
        {action}
      </div>
      {children}
    </section>
  );
}

export function TodayHome() {
  const { setActiveView, sendMessage, busy, liveSteps, openSettings, openWorkbenchTab, createSession } =
    useFlintway();
  const [todos, setTodos] = useState<PersonalTodo[]>([]);
  const [events, setEvents] = useState<CalendarEvent[]>([]);
  const [bell, setBell] = useState<BellResponse | null>(null);
  const [newTodo, setNewTodo] = useState('');
  const [ask, setAsk] = useState('');

  const load = useCallback(async () => {
    const [td, bl, ev] = await Promise.allSettled([
      api.listPersonalTodos(),
      api.getBell(),
      api.listCalendarEvents(),
    ]);
    if (td.status === 'fulfilled') setTodos(td.value.todos || []);
    if (bl.status === 'fulfilled') setBell(bl.value);
    if (ev.status === 'fulfilled') setEvents(ev.value.events || []);
  }, []);

  useEffect(() => {
    void load();
    const t = window.setInterval(() => void load(), 30000);
    return () => window.clearInterval(t);
  }, [load]);

  const pending = todos.filter((t) => t.status !== 'done');
  const doneToday = todos.filter((t) => t.status === 'done').length;
  const notices = bell?.notices || [];
  const running = bell?.running || [];
  const dateLabel = new Date().toLocaleDateString('zh-CN', {
    month: 'long',
    day: 'numeric',
    weekday: 'long',
  });

  const toggleTodo = async (t: PersonalTodo) => {
    try {
      await api.togglePersonalTodo(t.id);
      await load();
    } catch (e) {
      toast.error('更新待办失败：' + (e as Error).message);
    }
  };

  const snoozeTodo = async (t: PersonalTodo) => {
    try {
      const r = await api.snoozePersonalTodo(t.id, 30);
      toast.success(
        `已推迟 30 分钟，${new Date(r.todo.remind_at || '').toLocaleTimeString('zh-CN', {
          hour: '2-digit',
          minute: '2-digit',
        })} 再提醒`,
      );
      await load();
    } catch (e) {
      toast.error('稍后提醒失败：' + (e as Error).message);
    }
  };

  const addTodo = async () => {
    const title = newTodo.trim();
    if (!title) return;
    try {
      await api.createPersonalTodo({ title });
      setNewTodo('');
      await load();
    } catch (e) {
      toast.error('添加待办失败：' + (e as Error).message);
    }
  };

  const askAssistant = () => {
    const text = ask.trim();
    if (!text) return;
    setAsk('');
    setActiveView('chat');
    void sendMessage(text);
  };

  return (
    <main className="min-w-0 flex-1 overflow-y-auto bg-[var(--bg-base)]">
      <div className="mx-auto max-w-4xl space-y-4 p-6">
        <header className="pt-2">
          <div className="flex items-center gap-2 text-xs text-[var(--text-muted)]">
            <Sun className="h-3.5 w-3.5 text-[var(--text-muted)]" />
            {dateLabel}
          </div>
          <h1 className="font-editorial mt-1 text-[26px] font-medium tracking-tight text-[var(--text-primary)]">
            {greeting()}，今天想让我帮你做什么？
          </h1>
          <div className="mt-4 flex items-center gap-2 rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-2 pl-4 shadow-sm focus-within:border-[var(--accent)]/60">
            <input
              value={ask}
              onChange={(e) => setAsk(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) askAssistant();
              }}
              placeholder="说一件事就行：排个行程、整理文件、写份汇报、提醒我交房租…"
              className="min-w-0 flex-1 bg-transparent text-sm text-[var(--text-primary)] outline-none placeholder:text-[var(--text-muted)]"
            />
            <button
              type="button"
              onClick={askAssistant}
              className="inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-xl bg-[var(--accent)] px-3.5 py-2 text-xs font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]"
            >
              <Send className="h-3.5 w-3.5" /> 交给助理
            </button>
          </div>
          <div className="mt-2.5 flex flex-wrap gap-1.5">
            {[
              '帮我把这周的事情排个优先级',
              '整理一下下载文件夹',
              '提醒我明天上午交材料',
              '根据我的待办，给今天做个计划',
            ].map((s) => (
              <button
                key={s}
                type="button"
                onClick={() => {
                  setActiveView('chat');
                  void sendMessage(s);
                }}
                className="cursor-pointer rounded-full border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)] hover:border-[var(--accent)]/50 hover:text-[var(--text-primary)]"
              >
                {s}
              </button>
            ))}
          </div>
        </header>

        {(busy || running.length > 0) && (
          <Section
            title="正在帮你做"
            icon={<Loader2 className="h-4 w-4 animate-spin" />}
            action={
              <button
                type="button"
                onClick={() => openWorkbenchTab('tasks')}
                className="inline-flex cursor-pointer items-center gap-0.5 text-[11px] text-[var(--accent-hover)] hover:underline"
              >
                看步骤 <ChevronRight className="h-3 w-3" />
              </button>
            }
          >
            <div className="space-y-2">
              {busy && (
                <button
                  type="button"
                  onClick={() => openWorkbenchTab('tasks')}
                  className="flex w-full cursor-pointer items-center justify-between rounded-lg bg-[var(--bg-base)] px-3 py-2 text-left text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <span>
                    对话里的任务
                    {liveSteps.length > 0 &&
                      ` · 第 ${Math.min(liveSteps.filter((s) => s.status === 'done').length + 1, liveSteps.length)}/${liveSteps.length} 步`}
                  </span>
                  <span className="text-[var(--text-muted)]">进行中</span>
                </button>
              )}
              {running.map((t) => (
                <div
                  key={t.id}
                  className="flex items-center justify-between rounded-lg bg-[var(--bg-base)] px-3 py-2 text-xs"
                >
                  <span className="min-w-0 truncate text-[var(--text-primary)]">{t.title}</span>
                  <span className="shrink-0 text-[var(--text-muted)]">{t.status}</span>
                </div>
              ))}
            </div>
          </Section>
        )}

        <div className="grid gap-4 md:grid-cols-2">
          <Section
            title={`待办${pending.length ? `（${pending.length}）` : ''}`}
            icon={<ListChecks className="h-4 w-4" />}
            action={
              doneToday > 0 ? (
                <span className="text-[11px] text-[var(--text-muted)]">已完成 {doneToday}</span>
              ) : undefined
            }
          >
            {pending.length === 0 ? (
              <p className="py-2 text-xs leading-relaxed text-[var(--text-muted)]">
                没有待办，清清爽爽。想到什么随手记一条，或者直接让助理帮你安排。
              </p>
            ) : (
              <ul className="space-y-1">
                {pending.slice(0, 8).map((t) => (
                  <li key={t.id} className="group flex items-center gap-2 rounded-lg px-1.5 py-1.5 hover:bg-[var(--bg-hover)]">
                    <button
                      type="button"
                      onClick={() => void toggleTodo(t)}
                      aria-label={`完成「${t.title}」`}
                      className="flex h-4.5 w-4.5 shrink-0 cursor-pointer items-center justify-center rounded-full border border-[var(--border-strong)] text-transparent hover:border-[var(--success)] hover:text-[var(--success)]"
                      style={{ width: 18, height: 18 }}
                    >
                      <Check className="h-3 w-3" />
                    </button>
                    <span className="min-w-0 flex-1 truncate text-[13px] text-[var(--text-primary)]">
                      {t.title}
                    </span>
                    {t.priority === 'high' && (
                      <span className="shrink-0 rounded bg-[var(--danger)]/12 px-1.5 py-0.5 text-[10px] text-[var(--danger)]">
                        重要
                      </span>
                    )}
                    {(t.due_at || t.remind_at) && (
                      <span className="inline-flex shrink-0 items-center gap-1 text-[11px] text-[var(--text-muted)]">
                        <Clock className="h-3 w-3" />
                        {new Date(t.remind_at || t.due_at || '').toLocaleString('zh-CN', {
                          month: 'numeric',
                          day: 'numeric',
                          hour: '2-digit',
                          minute: '2-digit',
                        })}
                      </span>
                    )}
                    <button
                      type="button"
                      onClick={() => void snoozeTodo(t)}
                      aria-label={`稍后提醒「${t.title}」`}
                      title="稍后提醒（推迟 30 分钟）"
                      className="shrink-0 cursor-pointer rounded-md p-1 text-[var(--text-muted)] opacity-0 transition-opacity hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] group-hover:opacity-100"
                    >
                      <AlarmClock className="h-3.5 w-3.5" />
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <div className="mt-3 flex items-center gap-2 border-t border-[var(--border-subtle)] pt-3">
              <Plus className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
              <input
                value={newTodo}
                onChange={(e) => setNewTodo(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.nativeEvent.isComposing) void addTodo();
                }}
                placeholder="记一条待办，回车添加"
                className="min-w-0 flex-1 bg-transparent text-xs text-[var(--text-primary)] outline-none placeholder:text-[var(--text-muted)]"
              />
            </div>
          </Section>

          <Section
            title="提醒与主动消息"
            icon={<BellRing className="h-4 w-4" />}
            action={
              <button
                type="button"
                onClick={() => openSettings('proactive')}
                className="cursor-pointer text-[11px] text-[var(--text-muted)] hover:text-[var(--text-primary)]"
              >
                主动唤醒设置
              </button>
            }
          >
            {notices.length === 0 ? (
              <p className="py-2 text-xs leading-relaxed text-[var(--text-muted)]">
                暂时没有提醒。它发现值得说的事——晨报、待办到期、任务完成——会出现在这里，
                铃铛上也会亮。
              </p>
            ) : (
              <ul className="space-y-2">
                {notices.slice(0, 6).map((n) => (
                  <li
                    key={n.id}
                    className={cn(
                      'rounded-lg px-3 py-2',
                      n.read ? 'bg-[var(--bg-base)]' : 'bg-[var(--accent-soft)]'
                    )}
                  >
                    <div className="flex items-center gap-2 text-xs font-medium text-[var(--text-primary)]">
                      {!n.read && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--accent)]" />}
                      <span className="min-w-0 truncate">{n.title}</span>
                    </div>
                    {n.body && (
                      <p className="mt-0.5 line-clamp-2 text-[11px] leading-relaxed text-[var(--text-secondary)]">
                        {n.body}
                      </p>
                    )}
                  </li>
                ))}
              </ul>
            )}
            <button
              type="button"
              onClick={() => {
                setActiveView('chat');
                void createSession('新对话');
              }}
              className="mt-3 inline-flex cursor-pointer items-center gap-1.5 text-[11px] font-medium text-[var(--accent-hover)] hover:underline"
            >
              <Sparkles className="h-3.5 w-3.5" /> 开个新对话聊聊
            </button>
          </Section>
        </div>

        <Section title="今日日程" icon={<CalendarDays className="h-4 w-4" />}>
          {events.length === 0 ? (
            <p className="py-2 text-xs leading-relaxed text-[var(--text-muted)]">
              未来 7 天没有日程。直接跟助理说「明天下午3点开会，提前15分钟提醒我」就能记上；
              要做完的事记待办，发生的事记日历。
            </p>
          ) : (
            <ul className="space-y-1">
              {events.slice(0, 8).map((ev) => (
                <li
                  key={ev.id + ev.start_at}
                  className="flex items-center gap-2 rounded-lg px-1.5 py-1.5 text-[13px] hover:bg-[var(--bg-hover)]"
                >
                  <span className="shrink-0 text-[11px] text-[var(--text-muted)]">
                    {ev.all_day
                      ? new Date(ev.start_at).toLocaleDateString('zh-CN', {
                          month: 'numeric',
                          day: 'numeric',
                        }) + ' 全天'
                      : new Date(ev.start_at).toLocaleString('zh-CN', {
                          month: 'numeric',
                          day: 'numeric',
                          hour: '2-digit',
                          minute: '2-digit',
                        })}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-[var(--text-primary)]">{ev.title}</span>
                  {ev.location && (
                    <span className="shrink-0 text-[11px] text-[var(--text-muted)]">{ev.location}</span>
                  )}
                  {ev.remind_before_minutes >= 0 && (
                    <span className="inline-flex shrink-0 items-center gap-1 text-[11px] text-[var(--text-muted)]">
                      <AlarmClock className="h-3 w-3" />
                      提前{ev.remind_before_minutes}分
                    </span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Section>
      </div>
    </main>
  );
}
