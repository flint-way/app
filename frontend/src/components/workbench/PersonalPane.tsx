import { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  Check,
  Clock,
  Mail,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  User,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type {
  MemoryCandidateItem,
  MorningBriefingData,
  PersonalBriefing,
  PersonalMemory,
  PersonalProfile,
  PersonalTodo,
} from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

export function PersonalPane() {
  const [briefing, setBriefing] = useState<PersonalBriefing | null>(null);
  const [morningBriefing, setMorningBriefing] = useState<MorningBriefingData | null>(null);
  const [candidates, setCandidates] = useState<MemoryCandidateItem[]>([]);
  const [profile, setProfile] = useState<PersonalProfile>({
    nickname: '',
    language: 'zh-CN',
    reply_style: '简洁清晰',
    work_hours: '',
    notes_dir: '',
    downloads_dir: '',
    bio: '',
    morning_brief_at: '09:00',
  });
  const [todos, setTodos] = useState<PersonalTodo[]>([]);
  const [memories, setMemories] = useState<PersonalMemory[]>([]);
  const [loadError, setLoadError] = useState<unknown>(null);

  const [todoTitle, setTodoTitle] = useState('');
  const [todoDue, setTodoDue] = useState('');
  const [todoCron, setTodoCron] = useState('');
  const [todoPriority, setTodoPriority] = useState<'low' | 'normal' | 'high'>('normal');

  const [memQuery, setMemQuery] = useState('');
  const [memCat, setMemCat] = useState('偏好');
  const [memContent, setMemContent] = useState('');

  const loadAll = useCallback(async () => {
    try {
      const [b, p, td, mem, mb, mc] = await Promise.all([
        api.getPersonalBriefing(),
        api.getPersonalProfile(),
        api.listPersonalTodos(),
        api.listPersonalMemories(memQuery),
        api.getProactiveBriefing(),
        api.listMemoryCandidates(),
      ]);
      setBriefing(b);
      setProfile(p);
      setTodos(td.todos || []);
      setMemories(mem.memories || []);
      if (mb) setMorningBriefing(mb);
      setCandidates(mc?.candidates || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, [memQuery]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const handleSaveProfile = async () => {
    try {
      const saved = await api.updatePersonalProfile(profile);
      setProfile(saved);
      toast.success('个人画像已保存到本地');
    } catch (e) {
      toast.error('保存失败: ' + (e as Error).message);
    }
  };

  const handleAddTodo = async () => {
    if (!todoTitle.trim()) return;
    try {
      await api.createPersonalTodo({
        title: todoTitle.trim(),
        due_at: todoDue.trim(),
        priority: todoPriority,
        recurrence: todoCron.trim(),
      });
      setTodoTitle('');
      setTodoDue('');
      setTodoCron('');
      toast.success(todoCron.trim() ? '已创建待办并绑定定时提醒' : '已添加待办');
      await loadAll();
    } catch (e) {
      toast.error('创建待办失败: ' + (e as Error).message);
    }
  };

  const handleToggleTodo = async (id: string) => {
    try {
      await api.togglePersonalTodo(id);
      await loadAll();
    } catch (e) {
      toast.error('更新失败: ' + (e as Error).message);
    }
  };

  const handleDeleteTodo = async (id: string) => {
    try {
      await api.deletePersonalTodo(id);
      await loadAll();
    } catch (e) {
      toast.error('删除失败: ' + (e as Error).message);
    }
  };

  const handleAddMemory = async () => {
    if (!memContent.trim()) return;
    try {
      await api.addPersonalMemory({ category: memCat, content: memContent.trim() });
      setMemContent('');
      toast.success('已记住并同步至对话上下文');
      await loadAll();
    } catch (e) {
      toast.error('添加失败: ' + (e as Error).message);
    }
  };

  const handleDeleteMemory = async (id: string) => {
    try {
      await api.deletePersonalMemory(id);
      await loadAll();
    } catch (e) {
      toast.error('删除失败: ' + (e as Error).message);
    }
  };

  const handleResolveCandidate = async (id: string, action: 'accept' | 'dismiss') => {
    try {
      await api.resolveMemoryCandidate(id, action);
      toast.success(action === 'accept' ? '已采纳为正式长期记忆' : '已忽略该建议');
      await loadAll();
    } catch (e) {
      toast.error('处理失败: ' + (e as Error).message);
    }
  };

  return (
    <div className="space-y-5">
      <PaneLoadError error={loadError} onRetry={() => void loadAll()} label="加载画像/记忆/待办失败" />
      {/* 今日总览 / 晨报看板 */}
      {morningBriefing && (
        <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Sparkles className="h-4 w-4 text-[var(--accent)]" />
              <div>
                <div className="text-sm font-semibold text-[var(--text-primary)]">
                  {morningBriefing.nickname ? `${morningBriefing.nickname}，` : ''}今日总览 · {morningBriefing.date}
                </div>
                <div className="text-[11px] text-[var(--text-muted)]">
                  {morningBriefing.recent_archive
                    ? `最近自动归档：${morningBriefing.recent_archive}`
                    : '主动管家与本地状态实时聚合'}
                </div>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <span
                className={cn(
                  'inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px]',
                  morningBriefing.health.status === 'warn'
                    ? 'border-[var(--warning)]/40 bg-[var(--warning)]/10 text-[var(--warning)]'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-base)] text-[var(--text-secondary)]'
                )}
              >
                <Activity className="h-3 w-3" />
                {morningBriefing.health.summary}
              </span>
              <span
                className={cn(
                  'inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px]',
                  morningBriefing.mail_mcp_connected
                    ? 'border-[var(--success)]/40 bg-[var(--success)]/10 text-[var(--success)]'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-base)] text-[var(--text-muted)]'
                )}
              >
                <Mail className="h-3 w-3" />
                {morningBriefing.mail_mcp_connected ? '邮件/日程 MCP 已连接' : '邮件 MCP 未连接'}
              </span>
              <Button variant="ghost" size="sm" onClick={() => void loadAll()}>
                <RefreshCw className="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>

          {candidates.length > 0 && (
            <div className="space-y-1.5 border-t border-[var(--border-subtle)] pt-2.5">
              <div className="text-[11px] font-medium text-[var(--accent-hover)]">
                待审核记忆（从近期对话中自动提取，采纳后将持续生效）
              </div>
              {candidates.map((c) => (
                <div
                  key={c.id}
                  className="flex items-center justify-between gap-2 rounded-lg border border-[var(--accent)]/30 bg-[var(--bg-base)] px-3 py-2 text-xs"
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <Badge>{c.category}</Badge>
                    <span className="truncate text-[var(--text-primary)]">{c.content}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      size="sm"
                      onClick={() => void handleResolveCandidate(c.id, 'accept')}
                    >
                      <Check className="mr-1 h-3 w-3" /> 采纳
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => void handleResolveCandidate(c.id, 'dismiss')}
                    >
                      <X className="mr-1 h-3 w-3" /> 忽略
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>
      )}
      {briefing && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-3">
            <div className="text-[11px] text-[var(--text-muted)]">待办事项</div>
            <div className="mt-1 text-lg font-semibold text-[var(--text-primary)]">{briefing.pending_todos}</div>
          </div>
          <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-3">
            <div className="text-[11px] text-[var(--text-muted)]">已完成</div>
            <div className="mt-1 text-lg font-semibold text-[var(--success)]">{briefing.done_todos}</div>
          </div>
          <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-3">
            <div className="text-[11px] text-[var(--text-muted)]">长期记忆</div>
            <div className="mt-1 text-lg font-semibold text-[var(--text-primary)]">{briefing.memories_count}</div>
          </div>
          <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-3">
            <div className="text-[11px] text-[var(--text-muted)]">定时提醒</div>
            <div className="mt-1 text-lg font-semibold text-[var(--accent-hover)]">{briefing.schedules}</div>
          </div>
        </div>
      )}

      <div className="grid gap-5 lg:grid-cols-2">
        <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
          <div className="flex items-center justify-between">
            <div>
              <div className="text-xs font-semibold text-[var(--text-primary)]">今日待办与定时提醒</div>
              <div className="text-[11px] text-[var(--text-muted)]">
                支持绑定 Cron 周期表达式（如 0 9 * * *）自动触发系统通知
              </div>
            </div>
          </div>

          <div className="space-y-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5">
            <Input
              value={todoTitle}
              onChange={(e) => setTodoTitle(e.target.value)}
              placeholder="输入待办事项，如：提交本周报销单"
              onKeyDown={(e) => {
                if (e.key === 'Enter') void handleAddTodo();
              }}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Input
                value={todoDue}
                onChange={(e) => setTodoDue(e.target.value)}
                placeholder="截止时间（可选）"
                className="h-7 flex-1 min-w-[120px] text-[11px]"
              />
              <Input
                value={todoCron}
                onChange={(e) => setTodoCron(e.target.value)}
                placeholder="Cron（如 0 9 * * *）"
                className="h-7 flex-1 min-w-[120px] font-mono text-[11px]"
              />
              <select
                value={todoPriority}
                onChange={(e) => setTodoPriority(e.target.value as 'low' | 'normal' | 'high')}
                className="h-7 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 text-[11px] text-[var(--text-primary)]"
              >
                <option value="low">低优先级</option>
                <option value="normal">普通</option>
                <option value="high">高优先级</option>
              </select>
              <Button size="sm" onClick={() => void handleAddTodo()}>
                <Plus className="h-3.5 w-3.5 mr-1" /> 添加
              </Button>
            </div>
          </div>

          <div className="space-y-1.5 max-h-80 overflow-y-auto">
            {todos.length === 0 ? (
              <div className="py-6 text-center text-xs text-[var(--text-muted)]">暂无待办，可在对话中直接让我帮你记待办</div>
            ) : (
              todos.map((t) => {
                const done = t.status === 'done';
                return (
                  <div
                    key={t.id}
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2',
                      done && 'opacity-55'
                    )}
                  >
                    <button
                      type="button"
                      onClick={() => void handleToggleTodo(t.id)}
                      className="flex min-w-0 flex-1 items-center gap-2.5 text-left cursor-pointer"
                    >
                      <span
                        className={cn(
                          'flex h-4 w-4 shrink-0 items-center justify-center rounded border',
                          done
                            ? 'border-[var(--success)] bg-[var(--success)] text-white'
                            : 'border-[var(--border-strong)]'
                        )}
                      >
                        {done && <Check className="h-3 w-3" />}
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className={cn('truncate text-xs text-[var(--text-primary)]', done && 'line-through')}>
                          {t.title}
                        </div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[10px] text-[var(--text-muted)]">
                          {t.priority === 'high' && <Badge variant="danger">高优</Badge>}
                          {t.due_at && <span>截止 {t.due_at}</span>}
                          {t.recurrence && (
                            <span className="inline-flex items-center gap-0.5 font-mono text-[var(--accent-hover)]">
                              <Clock className="h-2.5 w-2.5" /> {t.recurrence}
                            </span>
                          )}
                        </div>
                      </div>
                    </button>
                    <Button variant="ghost" size="sm" onClick={() => void handleDeleteTodo(t.id)}>
                      <Trash2 className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                    </Button>
                  </div>
                );
              })
            )}
          </div>
        </section>

        <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
          <div className="flex items-center gap-2">
            <User className="h-4 w-4 text-[var(--accent)]" />
            <div>
              <div className="text-xs font-semibold text-[var(--text-primary)]">个人画像（100% 本地隐私）</div>
              <div className="text-[11px] text-[var(--text-muted)]">自动注入对话上下文，让助理更懂你的习惯</div>
            </div>
          </div>

          <div className="grid gap-2.5 text-xs">
            <div className="grid grid-cols-2 gap-2">
              <div>
                <div className="mb-1 text-[11px] text-[var(--text-muted)]">称呼</div>
                <Input
                  value={profile.nickname}
                  onChange={(e) => setProfile((p) => ({ ...p, nickname: e.target.value }))}
                  placeholder="怎么称呼你"
                />
              </div>
              <div>
                <div className="mb-1 text-[11px] text-[var(--text-muted)]">偏好回复风格</div>
                <Input
                  value={profile.reply_style}
                  onChange={(e) => setProfile((p) => ({ ...p, reply_style: e.target.value }))}
                  placeholder="如：简洁直接、分点输出"
                />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-2">
              <div>
                <div className="mb-1 text-[11px] text-[var(--text-muted)]">作息时间</div>
                <Input
                  value={profile.work_hours}
                  onChange={(e) => setProfile((p) => ({ ...p, work_hours: e.target.value }))}
                  placeholder="如：09:30 - 18:30"
                />
              </div>
              <div>
                <div className="mb-1 text-[11px] text-[var(--text-muted)]">常用笔记目录</div>
                <Input
                  value={profile.notes_dir}
                  onChange={(e) => setProfile((p) => ({ ...p, notes_dir: e.target.value }))}
                  placeholder="如：D:\\Notes"
                />
              </div>
            </div>
            <div>
              <div className="mb-1 text-[11px] text-[var(--text-muted)]">个人背景 / 常用说明</div>
              <Input
                value={profile.bio}
                onChange={(e) => setProfile((p) => ({ ...p, bio: e.target.value }))}
                placeholder="职业、关注领域或常用工作流"
              />
            </div>
            <div className="flex justify-end">
              <Button size="sm" onClick={() => void handleSaveProfile()}>
                保存画像
              </Button>
            </div>
          </div>
        </section>
      </div>

      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-xs font-semibold text-[var(--text-primary)]">长期个人记忆</div>
            <div className="text-[11px] text-[var(--text-muted)]">
              支持手动添加或在聊天中直接说「记住……」自动沉淀
            </div>
          </div>
          <div className="relative w-56">
            <Search className="absolute left-2.5 top-2 h-3.5 w-3.5 text-[var(--text-muted)]" />
            <Input
              value={memQuery}
              onChange={(e) => setMemQuery(e.target.value)}
              placeholder="检索记忆…"
              className="h-7 pl-8 text-xs"
            />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <select
            value={memCat}
            onChange={(e) => setMemCat(e.target.value)}
            className="h-8 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2 text-xs text-[var(--text-primary)]"
          >
            <option value="偏好">偏好</option>
            <option value="工作">工作</option>
            <option value="生活">生活</option>
            <option value="事实">事实</option>
          </select>
          <Input
            value={memContent}
            onChange={(e) => setMemContent(e.target.value)}
            placeholder="新增一条个人记忆，如：周报固定按「进展/问题/下周计划」三段输出"
            className="flex-1 min-w-[220px]"
            onKeyDown={(e) => {
              if (e.key === 'Enter') void handleAddMemory();
            }}
          />
          <Button size="sm" onClick={() => void handleAddMemory()}>
            <Plus className="h-3.5 w-3.5 mr-1" /> 记住
          </Button>
        </div>

        <div className="space-y-1.5">
          {memories.length === 0 ? (
            <div className="py-4 text-center text-xs text-[var(--text-muted)]">暂无个人记忆</div>
          ) : (
            memories.map((m) => (
              <div
                key={m.id}
                className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2"
              >
                <div className="flex min-w-0 items-center gap-2">
                  <Badge>{m.category}</Badge>
                  <span className="truncate text-xs text-[var(--text-primary)]">{m.content}</span>
                  <span className="shrink-0 text-[10px] text-[var(--text-muted)]">{m.updated_at}</span>
                </div>
                <Button variant="ghost" size="sm" onClick={() => void handleDeleteMemory(m.id)}>
                  <Trash2 className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                </Button>
              </div>
            ))
          )}
        </div>
      </section>
    </div>
  );
}
