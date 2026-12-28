import React, { useEffect, useRef, useState } from 'react';
import {
  AppWindow,
  ArrowUp,
  BookOpen,
  Camera,
  ClipboardList,
  ClipboardPaste,
  Copy,
  ExternalLink,
  Flame,
  FolderOpen,
  Loader2,
  MessageSquare,
  Send,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type { ClipboardDBItem, ClipboardEntry, DocSearchHitItem, SceneSpecItem } from '@/lib/types';
import { useFlintway } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';

type QuickBarMode = 'ask' | 'clipboard' | 'docs' | 'scenes';

interface ActiveWindowCtx {
  title: string;
  process: string;
}

export function QuickBar() {
  const {
    sendMessage,
    busy,
    masterMode,
    toggleMasterMode,
    captureScreenshot,
    attachments,
    setAttachments,
    entries,
    callNative,
    caps,
  } = useFlintway();

  const [mode, setMode] = useState<QuickBarMode>('ask');
  const [input, setInput] = useState('');
  const [clipHistory, setClipHistory] = useState<ClipboardEntry[]>([]);
  const [clipResults, setClipResults] = useState<ClipboardDBItem[]>([]);
  const [docResults, setDocResults] = useState<DocSearchHitItem[]>([]);
  const [sceneResults, setSceneResults] = useState<SceneSpecItem[]>([]);
  const [activeCtx, setActiveCtx] = useState<ActiveWindowCtx | null>(null);
  const [attachCtx, setAttachCtx] = useState(false);

  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    inputRef.current?.focus();
    void api
      .getClipboardState()
      .then((res) => setClipHistory((res.history || []).slice(0, 3)))
      .catch(() => {});

    const unsubCtx = onWailsEvent<ActiveWindowCtx>('desktop:active_context', (data) => {
      if (data && data.title) {
        setActiveCtx({ title: data.title, process: data.process || '' });
      }
    });
    const unsubMode = onWailsEvent<{ mode?: QuickBarMode }>('desktop:quickbar_mode', (data) => {
      if (data?.mode === 'ask' || data?.mode === 'clipboard' || data?.mode === 'docs') {
        setMode(data.mode);
        setInput('');
        window.setTimeout(() => inputRef.current?.focus(), 30);
      }
    });

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        void callNative('window.quickbar');
      }
    };
    window.addEventListener('keydown', onKey);
    return () => {
      unsubCtx();
      unsubMode();
      window.removeEventListener('keydown', onKey);
    };
  }, [callNative]);

  // Live search in clipboard / docs mode
  useEffect(() => {
    if (mode === 'ask') return;
    const timer = window.setTimeout(() => {
      if (mode === 'clipboard') {
        void api
          .searchClipboard(input.trim(), '', false, 20)
          .then((res) => setClipResults(res.items || []))
          .catch(() => setClipResults([]));
      } else if (mode === 'scenes') {
        void api
          .listScenes()
          .then((res) => {
            const q = input.trim().toLowerCase();
            const all = res.scenes || [];
            setSceneResults(
              q ? all.filter((s) => s.name.toLowerCase().includes(q) || s.desc.toLowerCase().includes(q)) : all
            );
          })
          .catch(() => setSceneResults([]));
      } else if (mode === 'docs') {
        const q = input.trim();
        if (!q) {
          setDocResults([]);
          return;
        }
        void api
          .searchKnowledge(q, '', 15)
          .then((res) => setDocResults(res.hits || []))
          .catch(() => setDocResults([]));
      }
    }, 120);
    return () => window.clearTimeout(timer);
  }, [mode, input]);

  const latestAssistant = [...entries].reverse().find((e) => e.kind === 'assistant');
  const replyText =
    latestAssistant && latestAssistant.kind === 'assistant'
      ? latestAssistant.data.content
      : '';

  const handleInputChange = (val: string) => {
    if (mode === 'ask') {
      if (val.startsWith('v ')) {
        setMode('clipboard');
        setInput(val.slice(2));
        return;
      }
      if (val.startsWith('@')) {
        setMode('docs');
        setInput(val.slice(1));
        return;
      }
      if (val.startsWith('>')) {
        setMode('scenes');
        setInput(val.slice(1));
        return;
      }
    }
    setInput(val);
  };

  const handleSubmit = (e?: React.FormEvent) => {
    e?.preventDefault();
    if (mode !== 'ask') return;
    const text = input.trim();
    if (!text) return;
    const finalMsg =
      attachCtx && activeCtx
        ? `[当前窗口: ${activeCtx.title}${activeCtx.process ? ` (${activeCtx.process})` : ''}]\n${text}`
        : text;
    setInput('');
    void sendMessage(finalMsg);
  };

  const handleClipboard = async () => {
    const res = await callNative('clipboard.read');
    const txt = typeof res?.text === 'string' ? res.text.trim() : '';
    if (!txt) {
      toast.info('剪贴板为空');
      return;
    }
    setInput((prev) => (prev ? `${prev} ${txt}` : txt));
    inputRef.current?.focus();
  };

  const copyBackAndHide = async (text: string) => {
    try {
      if (caps.hostBridge) {
        await callNative('clipboard.write', { text });
        void callNative('window.quickbar');
      } else {
        await navigator.clipboard.writeText(text);
      }
      toast.success('已复制到剪贴板');
    } catch (e) {
      toast.error('复制失败: ' + (e as Error).message);
    }
  };

  const askWithText = (text: string) => {
    setMode('ask');
    setInput(text);
    window.setTimeout(() => inputRef.current?.focus(), 20);
  };

  return (
    <div className="flex h-screen w-screen flex-col overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-base)]/95 p-3 text-[var(--text-primary)] backdrop-blur-xl">
      {/* Top Mode Pills + Context Toggle */}
      <div className="mb-1.5 flex items-center justify-between gap-2 px-0.5">
        <div className="flex items-center gap-1">
          {(
            [
              { id: 'ask', label: '提问', icon: <MessageSquare className="h-3 w-3" /> },
              { id: 'clipboard', label: '剪贴板 (v )', icon: <ClipboardList className="h-3 w-3" /> },
              { id: 'docs', label: '文档 (@)', icon: <BookOpen className="h-3 w-3" /> },
              { id: 'scenes', label: '场景 (>)', icon: <Flame className="h-3 w-3" /> },
            ] as const
          ).map((tab) => (
            <button
              key={tab.id}
              type="button"
              onClick={() => {
                setMode(tab.id);
                setInput('');
                inputRef.current?.focus();
              }}
              className={cn(
                'inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer',
                mode === tab.id
                  ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              )}
            >
              {tab.icon}
              <span>{tab.label}</span>
            </button>
          ))}
        </div>

        {mode === 'ask' && activeCtx && (
          <button
            type="button"
            onClick={() => setAttachCtx((v) => !v)}
            title={activeCtx.title}
            className={cn(
              'inline-flex max-w-[260px] items-center gap-1 rounded-md border px-2 py-0.5 text-[10px] transition-colors cursor-pointer',
              attachCtx
                ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-surface)] text-[var(--text-muted)] hover:text-[var(--text-primary)]'
            )}
          >
            <AppWindow className="h-3 w-3 shrink-0" />
            <span className="truncate">
              {attachCtx ? '已附带窗口：' : '附带窗口：'}
              {activeCtx.title}
            </span>
          </button>
        )}
      </div>

      {/* Main Input Bar */}
      <form
        onSubmit={handleSubmit}
        className="titlebar flex items-center gap-2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2 shadow-sm"
      >
        <img src="/brand.svg" alt="Flintway" className="h-5 w-5 shrink-0 rounded-sm" />
        <input
          ref={inputRef}
          value={input}
          onChange={(e) => handleInputChange(e.target.value)}
          placeholder={
            mode === 'clipboard'
              ? '搜索本地剪贴板历史（点击即复制）…'
              : mode === 'docs'
              ? '输入关键词全文检索已索引的本地文档与笔记…'
              : mode === 'scenes'
              ? '筛选桌面场景宏（点击立即运行）…'
              : busy && masterMode
              ? '主人模式：输入并回车立即打断重答…'
              : '随时提问，或输入 v 搜剪贴板 / @ 搜文档 / > 运行场景… (Esc 隐藏)'
          }
          className="no-drag min-w-0 flex-1 bg-transparent text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none"
        />

        <div className="no-drag flex items-center gap-1">
          {mode === 'ask' && (
            <>
              <button
                type="button"
                onClick={() => void toggleMasterMode()}
                title={masterMode ? '主人模式已开启（随时打断）' : '开启主人模式'}
                className={cn(
                  'inline-flex h-7 w-7 items-center justify-center rounded-md transition-colors cursor-pointer',
                  masterMode
                    ? 'bg-[var(--warning)]/20 text-[var(--warning)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                )}
              >
                <Flame className="h-3.5 w-3.5" />
              </button>

              {caps.hostBridge && (
                <>
                  <button
                    type="button"
                    onClick={() => void handleClipboard()}
                    title="读取剪贴板"
                    className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <ClipboardPaste className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => void captureScreenshot()}
                    title="截屏并提问"
                    className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Camera className="h-3.5 w-3.5" />
                  </button>
                </>
              )}

              <button
                type="submit"
                disabled={!input.trim()}
                className="inline-flex h-7 w-7 items-center justify-center rounded-md bg-[var(--accent)] text-[var(--accent-fg)] hover:bg-[var(--accent-hover)] disabled:opacity-40 cursor-pointer"
              >
                {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ArrowUp className="h-3.5 w-3.5" />}
              </button>
            </>
          )}

          <button
            type="button"
            onClick={() => void callNative('window.showMain')}
            title="打开完整主窗口"
            className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <ExternalLink className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={() => void api.nativeCall('window.quickbar')}
            title="隐藏浮窗 (Esc)"
            className="inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      </form>

      {/* Body Area by Mode */}
      {mode === 'ask' && (
        <>
          {clipHistory.length > 0 && !input && (
            <div className="mt-1.5 flex items-center gap-1.5 overflow-x-auto px-1">
              <span className="shrink-0 text-[10px] text-[var(--text-muted)]">最近剪贴板:</span>
              {clipHistory.map((c) => (
                <button
                  key={c.id}
                  type="button"
                  onClick={() => {
                    setInput(c.actions?.[0]?.prompt || c.text);
                    inputRef.current?.focus();
                  }}
                  className="max-w-[180px] shrink-0 truncate rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-0.5 text-[10px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                >
                  {c.actions?.[0] ? `${c.actions[0].label}: ` : ''}
                  {c.preview}
                </button>
              ))}
            </div>
          )}

          {attachments.length > 0 && (
            <div className="mt-1.5 flex items-center gap-1.5 overflow-x-auto px-1">
              {attachments.map((a, idx) => (
                <span
                  key={idx}
                  className="inline-flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)]"
                >
                  <span className="max-w-[120px] truncate">{a.name || '附件'}</span>
                  <button
                    type="button"
                    onClick={() => setAttachments((prev) => prev.filter((_, i) => i !== idx))}
                    className="text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              ))}
            </div>
          )}

          <div className="mt-2 flex-1 overflow-y-auto px-1 text-xs text-[var(--text-secondary)] leading-relaxed">
            {replyText ? (
              <div className="whitespace-pre-wrap">{replyText}</div>
            ) : (
              <div className="text-[11px] text-[var(--text-muted)]">
                Alt+Space 全局呼出 · Alt+Shift+V 剪贴板历史 · Enter 发送 · Esc 收起
              </div>
            )}
          </div>
        </>
      )}

      {mode === 'clipboard' && (
        <div className="mt-2 flex-1 overflow-y-auto space-y-1 pr-0.5">
          {clipResults.length === 0 ? (
            <div className="py-8 text-center text-xs text-[var(--text-muted)]">
              {input.trim() ? '没有匹配的剪贴板记录' : '暂无剪贴板历史'}
            </div>
          ) : (
            clipResults.map((item) => (
              <div
                key={item.id}
                onClick={() => void copyBackAndHide(item.content)}
                className="group flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-xs hover:border-[var(--accent)]/50 cursor-pointer"
              >
                <div className="min-w-0 flex-1">
                  <div className="truncate font-mono text-[11px] text-[var(--text-primary)]">
                    {item.preview || item.content}
                  </div>
                  <div className="mt-0.5 flex items-center gap-2 text-[10px] text-[var(--text-muted)]">
                    <span>{item.kind}</span>
                    {item.source_app && <span>{item.source_app}</span>}
                  </div>
                </div>
                <div
                  className="flex shrink-0 items-center gap-1 opacity-0 group-hover:opacity-100"
                  onClick={(e) => e.stopPropagation()}
                >
                  <button
                    type="button"
                    onClick={() => void copyBackAndHide(item.content)}
                    title="复制并关闭"
                    className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Copy className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => askWithText(item.content)}
                    title="发给助理"
                    className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Send className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))
          )}
        </div>
      )}

      {mode === 'docs' && (
        <div className="mt-2 flex-1 overflow-y-auto space-y-1 pr-0.5">
          {!input.trim() ? (
            <div className="py-8 text-center text-xs text-[var(--text-muted)]">
              输入关键词以检索已索引的本地笔记与文档正文
            </div>
          ) : docResults.length === 0 ? (
            <div className="py-8 text-center text-xs text-[var(--text-muted)]">
              未找到匹配文档（请确认已在「知识库」页添加并索引目录）
            </div>
          ) : (
            docResults.map((hit) => (
              <div
                key={hit.path}
                className="group flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-xs hover:border-[var(--accent)]/50"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate font-medium text-[var(--text-primary)]">
                      {hit.file_name}
                    </span>
                    <span className="rounded bg-[var(--bg-elevated)] px-1 py-0.5 font-mono text-[10px] text-[var(--text-muted)]">
                      {hit.ext}
                    </span>
                  </div>
                  {hit.snippet && (
                    <div className="mt-0.5 truncate text-[11px] text-[var(--text-secondary)]">
                      {hit.snippet}
                    </div>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  {caps.desktopShell && (
                    <button
                      type="button"
                      onClick={() => void callNative('shell.reveal', { path: hit.path })}
                      title="打开所在目录"
                      className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      <FolderOpen className="h-3.5 w-3.5" />
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => askWithText(`请阅读并总结 @${hit.path} 的核心内容`)}
                    title="让助理总结"
                    className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Send className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))
          )}
        </div>
      )}

      {mode === 'scenes' && (
        <div className="mt-2 flex-1 overflow-y-auto space-y-1 pr-0.5">
          {sceneResults.length === 0 ? (
            <div className="py-8 text-center text-xs text-[var(--text-muted)]">没有匹配的桌面场景宏</div>
          ) : (
            sceneResults.map((sc) => (
              <div
                key={sc.id}
                onClick={() => {
                  void api
                    .runScene(sc.id)
                    .then((res) => {
                      toast.success(res.summary || `已运行场景「${sc.name}」`);
                      void callNative('window.quickbar');
                    })
                    .catch((e) => toast.error((e as Error).message));
                }}
                className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-2 text-xs hover:border-[var(--accent)]/50 cursor-pointer"
              >
                <div className="min-w-0 flex-1">
                  <div className="font-medium text-[var(--text-primary)]">{sc.name}</div>
                  {sc.desc && (
                    <div className="truncate text-[11px] text-[var(--text-muted)]">{sc.desc}</div>
                  )}
                </div>
                <span className="shrink-0 rounded bg-[var(--accent-soft)] px-2 py-0.5 text-[10px] font-medium text-[var(--accent-hover)]">
                  运行 ({sc.steps.length}步)
                </span>
              </div>
            ))
          )}
        </div>
      )}
    </div>
  );
}
