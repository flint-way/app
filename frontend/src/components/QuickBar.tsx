import React, { useEffect, useRef, useState } from 'react';
import {
  ArrowUp,
  Camera,
  ClipboardPaste,
  ExternalLink,
  Flame,
  Loader2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import type { ClipboardEntry } from '@/lib/types';
import { useFlintway } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';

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
  const [input, setInput] = useState('');
  const [clipHistory, setClipHistory] = useState<ClipboardEntry[]>([]);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    inputRef.current?.focus();
    void api
      .getClipboardState()
      .then((res) => setClipHistory((res.history || []).slice(0, 3)))
      .catch(() => {});
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        void callNative('window.quickbar');
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [callNative]);

  const latestAssistant = [...entries].reverse().find((e) => e.kind === 'assistant');
  const replyText =
    latestAssistant && latestAssistant.kind === 'assistant'
      ? latestAssistant.data.content
      : '';

  const handleSubmit = (e?: React.FormEvent) => {
    e?.preventDefault();
    const text = input.trim();
    if (!text) return;
    setInput('');
    void sendMessage(text);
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

  return (
    <div className="flex h-screen w-screen flex-col justify-between overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-base)]/95 p-3 text-[var(--text-primary)] backdrop-blur-xl">
      <form
        onSubmit={handleSubmit}
        className="titlebar flex items-center gap-2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2 shadow-sm"
      >
        <img src="/brand.svg" alt="Flintway" className="h-5 w-5 shrink-0 rounded-sm" />
        <input
          ref={inputRef}
          value={input}
          onChange={(e) => setInput(e.target.value)}
          placeholder={
            busy && masterMode
              ? '主人模式：输入并回车立即打断重答…'
              : '随时提问、粘贴内容或截图… (Esc 隐藏)'
          }
          className="no-drag min-w-0 flex-1 bg-transparent text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none"
        />

        <div className="no-drag flex items-center gap-1">
          <button
            type="button"
            onClick={() => void toggleMasterMode()}
            title={masterMode ? '主人模式已开启（随时打断）' : '开启主人模式'}
            className={cn(
              'inline-flex h-7 w-7 items-center justify-center rounded-md transition-colors cursor-pointer',
              masterMode
                ? 'bg-amber-500/20 text-amber-400'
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

      <div className="mt-1.5 flex-1 overflow-y-auto px-1 text-xs text-[var(--text-secondary)] leading-relaxed">
        {replyText ? (
          <div className="line-clamp-3 whitespace-pre-wrap">{replyText}</div>
        ) : (
          <div className="text-[11px] text-[var(--text-muted)]">
            Alt+Space 全局呼出 · Enter 立即发送 · Esc 收起
          </div>
        )}
      </div>
    </div>
  );
}
