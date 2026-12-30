import { useCallback, useEffect, useState } from 'react';
import {
  Brain,
  Check,
  ClipboardList,
  Eye,
  Monitor,
  PauseCircle,
  PlayCircle,
  Plus,
  ScanEye,
  ShieldAlert,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type {
  MemoryCandidateItem,
  PerceptionSettings,
  PerceptionStatus,
  PersonalMemory,
} from '@/lib/types';
import { useChatStream, useUIStore } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

const SOURCE_LABEL: Record<string, string> = {
  manual: '手动添加',
  'manual-correct': '手动纠正',
  chat: '对话沉淀',
  'chat-model': '模型抽取',
  perception: '感知沉淀',
  auto: '自动沉淀',
};

function sourceLabel(m: PersonalMemory): string {
  return SOURCE_LABEL[m.source_detail || ''] || SOURCE_LABEL[m.source] || m.source;
}

function candidateSource(c: MemoryCandidateItem): string {
  const raw = c.session_id || '';
  if (raw.startsWith('src:')) return SOURCE_LABEL[raw.slice(4)] || raw.slice(4);
  return '对话沉淀';
}

function Toggle({
  on,
  disabled,
  onChange,
  label,
}: {
  on: boolean;
  disabled?: boolean;
  onChange: (v: boolean) => void;
  label: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!on)}
      className={cn(
        'relative h-5 w-9 shrink-0 rounded-full transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed',
        on ? 'bg-[var(--accent)]' : 'bg-[var(--bg-muted)]'
      )}
    >
      <span
        className={cn(
          'absolute top-0.5 h-4 w-4 rounded-full bg-white transition-all',
          on ? 'left-[18px]' : 'left-0.5'
        )}
      />
    </button>
  );
}

const CAP_LABEL: Record<string, string> = {
  supported: '可用',
  permission_required: '需系统授权',
  unsupported: '当前平台不支持',
  no_host: 'Web 端不可用（需桌面端）',
};

export function PerceptionPane() {
  const { setActiveView, insertIntoComposer } = useUIStore();
  const { setAttachments } = useChatStream();
  const [status, setStatus] = useState<PerceptionStatus | null>(null);
  const [memories, setMemories] = useState<PersonalMemory[]>([]);
  const [candidates, setCandidates] = useState<MemoryCandidateItem[]>([]);
  const [memCat, setMemCat] = useState('偏好');
  const [memContent, setMemContent] = useState('');
  const [editingId, setEditingId] = useState('');
  const [editContent, setEditContent] = useState('');
  const [blacklistText, setBlacklistText] = useState('');
  const [looking, setLooking] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);

  const load = useCallback(async () => {
    try {
      const [st, mem, cand] = await Promise.all([
        api.getPerceptionStatus(),
        api.listPersonalMemories(),
        api.listMemoryCandidates(),
      ]);
      setStatus(st);
      setMemories(mem.memories || []);
      setCandidates(cand.candidates || []);
      setBlacklistText((st.settings.blacklist_extra || []).join('，'));
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => {
      api
        .getPerceptionStatus()
        .then(setStatus)
        .catch(() => undefined);
    }, 3000);
    return () => window.clearInterval(timer);
  }, [load]);

  const settings: PerceptionSettings = status?.settings || {
    foreground_enabled: false,
    clipboard_enabled: false,
    screen_enabled: false,
    memory_extract_enabled: false,
    proactive_enabled: false,
    paused: false,
  };

  const saveSettings = async (patch: Partial<PerceptionSettings>) => {
    const next = { ...settings, ...patch };
    try {
      const res = await api.updatePerceptionSettings(next);
      setStatus((prev) => (prev ? { ...prev, settings: res.settings } : prev));
      void load();
    } catch (e) {
      toast.error('保存失败：' + (e as Error).message);
    }
  };

  const togglePause = async () => {
    try {
      const res = await api.pausePerception(!settings.paused);
      toast.success(res.paused ? '已暂停全部感知' : '已恢复感知');
      void load();
    } catch (e) {
      toast.error('操作失败：' + (e as Error).message);
    }
  };

  const screenLook = async () => {
    setLooking(true);
    try {
      const res = await api.screenLook(true);
      if (!res.ok || !res.attachment) {
        toast.error(res.error || '截屏失败');
        return;
      }
      setAttachments((prev) =>
        [...prev, { ...res.attachment, type: 'image' }].slice(0, 8)
      );
      insertIntoComposer(res.question || '看看我的屏幕，我正在做什么？');
      setActiveView('chat');
      toast.success('已截取屏幕，确认后发送即可让我理解');
    } catch (e) {
      toast.error('截屏失败：' + (e as Error).message);
    } finally {
      setLooking(false);
    }
  };

  const addMemory = async () => {
    if (!memContent.trim()) return;
    try {
      await api.addPersonalMemory({ category: memCat, content: memContent.trim() });
      setMemContent('');
      toast.success('已记住（本地存储，对话时按相关性召回）');
      void load();
    } catch (e) {
      toast.error('添加失败：' + (e as Error).message);
    }
  };

  const saveEdit = async (m: PersonalMemory) => {
    if (!editContent.trim()) return;
    try {
      await api.updatePersonalMemory(m.id, { category: m.category, content: editContent.trim() });
      setEditingId('');
      toast.success('记忆已纠正');
      void load();
    } catch (e) {
      toast.error('纠正失败：' + (e as Error).message);
    }
  };

  const collecting = status?.collecting || [];
  const cap = status?.capabilities;

  const rows: Array<{
    key: keyof PerceptionSettings;
    icon: React.ReactNode;
    title: string;
    desc: string;
    capNote?: string;
  }> = [
    {
      key: 'foreground_enabled',
      icon: <Monitor className="h-4 w-4 text-[var(--accent)]" />,
      title: '前台应用感知',
      desc: '知道你正在用哪个应用、哪个窗口，对话时只进上下文尾注，不进稳定前缀。',
      capNote: cap ? CAP_LABEL[cap.foreground] : undefined,
    },
    {
      key: 'clipboard_enabled',
      icon: <ClipboardList className="h-4 w-4 text-[var(--accent)]" />,
      title: '剪贴板上下文',
      desc: '仅保留最近一条复制内容的摘要（类型+预览），敏感文本不采集。',
      capNote: cap ? CAP_LABEL[cap.clipboard] : undefined,
    },
    {
      key: 'screen_enabled',
      icon: <ScanEye className="h-4 w-4 text-[var(--accent)]" />,
      title: '屏幕理解授权',
      desc: '允许桌宠/快捷入口触发截屏理解；「看看我的屏幕」按钮为单次授权，不依赖此开关。',
      capNote: cap ? CAP_LABEL[cap.screen] : undefined,
    },
    {
      key: 'memory_extract_enabled',
      icon: <Brain className="h-4 w-4 text-[var(--accent)]" />,
      title: '记忆沉淀',
      desc: '从对话/感知抽取偏好与事实进待审核队列（有模型走模型抽取，无模型规则降级），你采纳后才生效。',
    },
    {
      key: 'proactive_enabled',
      icon: <Sparkles className="h-4 w-4 text-[var(--accent)]" />,
      title: '主动提议',
      desc: '长时间停留在某应用、剪贴板出现报错时提议帮忙；走既有免打扰/去重/频控门控，投递到气泡与铃铛。',
    },
  ];

  return (
    <div className="space-y-5">
      <PaneLoadError error={loadError} onRetry={() => void load()} label="加载感知状态失败（开关显示的可能不是后端真实状态）" />
      {/* 隐私总览 + 一键暂停 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2 text-sm font-semibold text-[var(--text-primary)]">
            <Eye className="h-4 w-4 text-[var(--accent)]" />
            感知与记忆
            {settings.paused ? (
              <Badge>已暂停全部感知</Badge>
            ) : collecting.length > 0 ? (
              <Badge className="bg-[var(--accent-soft)] text-[var(--accent-hover)]">
                正在采集：{collecting.join(' / ')}
              </Badge>
            ) : (
              <Badge>未开启任何感知</Badge>
            )}
            {status?.blocked && (
              <Badge className="text-[var(--accent-hover)]">
                <ShieldAlert className="mr-1 h-3 w-3" />
                敏感应用黑名单命中，已停止采集
              </Badge>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={() => void screenLook()} disabled={looking}>
              <ScanEye className="mr-1.5 h-3.5 w-3.5" />
              {looking ? '截屏中…' : '看看我的屏幕'}
            </Button>
            <Button
              size="sm"
              variant={settings.paused ? 'default' : 'outline'}
              onClick={() => void togglePause()}
            >
              {settings.paused ? (
                <PlayCircle className="mr-1.5 h-3.5 w-3.5" />
              ) : (
                <PauseCircle className="mr-1.5 h-3.5 w-3.5" />
              )}
              {settings.paused ? '恢复感知' : '一键暂停全部'}
            </Button>
          </div>
        </div>
        <p className="text-xs leading-relaxed text-[var(--text-muted)]">
          感知默认全关、逐项授权、100% 本地存储。密码管理器/银行支付等敏感应用命中黑名单即不采集标题与剪贴板；
          感知与召回记忆只进对话上下文尾注，绝不进稳定前缀（保 Prompt Cache）。
          {cap && ` 当前平台：${cap.platform}。`}
          {status?.last_screen_look_at && ` 上次截屏理解：${status.last_screen_look_at}。`}
        </p>
        {(status?.foreground || status?.clipboard) && (
          <div className="grid gap-2 text-xs text-[var(--text-secondary)] sm:grid-cols-2">
            {status.foreground && (
              <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2">
                前台：<span className="text-[var(--text-primary)]">{status.foreground.app}</span>
                {status.foreground.title && ` · ${status.foreground.title}`}
                <span className="text-[var(--text-muted)]">
                  {' '}
                  （自 {status.foreground.since}，约 {status.foreground.dwell_minutes} 分钟）
                </span>
              </div>
            )}
            {status.clipboard && (
              <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2">
                剪贴板最近一条（{status.clipboard.kind} · {status.clipboard.at}）：
                <span className="text-[var(--text-primary)]">{status.clipboard.preview}</span>
              </div>
            )}
          </div>
        )}
      </section>

      {/* 逐项授权 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-1">
        {rows.map((row) => (
          <div
            key={row.key}
            className="flex items-center justify-between gap-4 border-b border-[var(--border-subtle)] py-3 last:border-0"
          >
            <div className="flex min-w-0 items-start gap-3">
              <div className="mt-0.5">{row.icon}</div>
              <div className="min-w-0">
                <div className="flex items-center gap-2 text-xs font-semibold text-[var(--text-primary)]">
                  {row.title}
                  {row.capNote && row.capNote !== '可用' && (
                    <span className="font-normal text-[var(--accent-hover)]">{row.capNote}</span>
                  )}
                </div>
                <p className="mt-0.5 text-[11px] leading-relaxed text-[var(--text-muted)]">{row.desc}</p>
              </div>
            </div>
            <Toggle
              label={row.title}
              on={Boolean(settings[row.key])}
              disabled={settings.paused}
              onChange={(v) => void saveSettings({ [row.key]: v })}
            />
          </div>
        ))}
        <div className="flex flex-wrap items-center gap-3 pt-3 text-xs text-[var(--text-secondary)]">
          <label className="flex items-center gap-2">
            长时间停留提议阈值（分钟）
            <Input
              type="number"
              min={5}
              className="h-7 w-20"
              value={settings.dwell_minutes || 45}
              onChange={(e) =>
                void saveSettings({ dwell_minutes: Math.max(5, Number(e.target.value) || 45) })
              }
            />
          </label>
        </div>
      </section>

      {/* 黑名单 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center gap-2 text-xs font-semibold text-[var(--text-primary)]">
          <ShieldAlert className="h-4 w-4 text-[var(--accent)]" />
          敏感应用黑名单（命中即不采集）
        </div>
        <div className="flex flex-wrap gap-1.5">
          {(status?.blacklist || []).map((kw) => (
            <Badge key={kw} className="text-[10px]">
              {kw}
            </Badge>
          ))}
        </div>
        <div className="flex items-center gap-2">
          <Input
            className="h-8 flex-1 text-xs"
            placeholder="自定义黑名单关键词，逗号分隔（如：公司内网系统，某个应用名）"
            value={blacklistText}
            onChange={(e) => setBlacklistText(e.target.value)}
          />
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              void saveSettings({
                blacklist_extra: blacklistText
                  .split(/[,，]/)
                  .map((s) => s.trim())
                  .filter(Boolean),
              })
            }
          >
            保存黑名单
          </Button>
        </div>
      </section>

      {/* 待审核候选 */}
      {candidates.length > 0 && (
        <section className="rounded-xl border border-[var(--accent)]/30 bg-[var(--bg-surface)] p-4 space-y-2">
          <div className="text-xs font-semibold text-[var(--accent-hover)]">
            待审核记忆（沉淀候选，采纳后才生效）
          </div>
          {candidates.map((c) => (
            <div
              key={c.id}
              className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
            >
              <div className="min-w-0">
                <Badge className="mr-2">
                  {c.category}
                </Badge>
                <span className="text-[var(--text-primary)]">{c.content}</span>
                <span className="ml-2 text-[10px] text-[var(--text-muted)]">
                  {candidateSource(c)}
                  {c.created_at
                    ? ` · ${new Date(c.created_at * 1000).toLocaleString('zh-CN')}`
                    : ''}
                </span>
              </div>
              <div className="flex shrink-0 gap-1">
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-7 px-2"
                  onClick={() =>
                    void api.resolveMemoryCandidate(c.id, 'accept').then(() => load())
                  }
                >
                  <Check className="h-3.5 w-3.5" /> 采纳
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-7 px-2"
                  onClick={() =>
                    void api.resolveMemoryCandidate(c.id, 'dismiss').then(() => load())
                  }
                >
                  <X className="h-3.5 w-3.5" /> 忽略
                </Button>
              </div>
            </div>
          ))}
        </section>
      )}

      {/* 记忆面板 */}
      <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4 space-y-3">
        <div className="flex items-center gap-2 text-xs font-semibold text-[var(--text-primary)]">
          <Brain className="h-4 w-4 text-[var(--accent)]" />
          长期记忆（{memories.length} 条 · 对话时按相关性召回进尾注）
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <select
            className="h-8 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-xs text-[var(--text-primary)]"
            value={memCat}
            onChange={(e) => setMemCat(e.target.value)}
          >
            {['偏好', '事实', '工作', '生活'].map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <Input
            className="h-8 min-w-48 flex-1 text-xs"
            placeholder="手动添加一条记忆，如：周报用三段式"
            value={memContent}
            onChange={(e) => setMemContent(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void addMemory();
            }}
          />
          <Button size="sm" onClick={() => void addMemory()}>
            <Plus className="mr-1 h-3.5 w-3.5" /> 添加
          </Button>
        </div>
        <div className="space-y-1.5">
          {memories.length === 0 && (
            <p className="py-4 text-center text-xs text-[var(--text-muted)]">
              还没有记忆。开启「记忆沉淀」后会从对话/感知中自动提议，或在上方手动添加。
            </p>
          )}
          {memories.map((m) => (
            <div
              key={m.id}
              className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2 text-xs"
            >
              {editingId === m.id ? (
                <>
                  <Input
                    className="h-7 flex-1 text-xs"
                    value={editContent}
                    onChange={(e) => setEditContent(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') void saveEdit(m);
                    }}
                  />
                  <Button size="sm" variant="ghost" className="h-7 px-2" onClick={() => void saveEdit(m)}>
                    <Check className="h-3.5 w-3.5" /> 保存
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    className="h-7 px-2"
                    onClick={() => setEditingId('')}
                  >
                    <X className="h-3.5 w-3.5" />
                  </Button>
                </>
              ) : (
                <>
                  <div className="min-w-0">
                    <Badge className="mr-2">
                      {m.category}
                    </Badge>
                    <span className="text-[var(--text-primary)]">{m.content}</span>
                    <span className="ml-2 text-[10px] text-[var(--text-muted)]">
                      {sourceLabel(m)} · {m.created_at || m.updated_at}
                    </span>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    <Button
                      size="sm"
                      variant="ghost"
                      className="h-7 px-2"
                      onClick={() => {
                        setEditingId(m.id);
                        setEditContent(m.content);
                      }}
                    >
                      纠正
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      className="h-7 px-2"
                      onClick={() =>
                        void api.deletePersonalMemory(m.id).then(() => load())
                      }
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                </>
              )}
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
