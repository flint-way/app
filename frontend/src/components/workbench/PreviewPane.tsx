import { useEffect, useMemo, useRef, useState } from 'react';
import hljs from 'highlight.js';
import { AtSign, Code2, ExternalLink, Eye, FileCode2, GitCompare } from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import { SandboxedPreviewFrame, previewKindForLang } from '@/components/PreviewCard';
import { GeneratedImagePreview } from '@/components/GeneratedImagePreview';
import { cn, guessLangFromPath } from '@/lib/utils';

export function PreviewPane() {
  const { insertIntoComposer } = useUIStore();
  const { preview, caps, openInEditor } = useWorkbenchStore();
  const targetRef = useRef<HTMLDivElement | null>(null);
  const [renderMode, setRenderMode] = useState<'preview' | 'code'>('preview');

  // md/html/svg 文件可在右侧面板渲染预览（沙箱 iframe + CSP），也可切回源码
  const filePreviewKind =
    preview.kind === 'file'
      ? previewKindForLang(preview.path.split('.').pop() || '')
      : null;
  const showRendered = Boolean(filePreviewKind) && renderMode === 'preview' && !preview.startLine;

  const lines = useMemo(() => {
    // image 的 content 是 data_url，不能按文本切行/高亮。
    if (preview.kind === 'empty' || preview.kind === 'image') return [];
    return (preview.content || '').split('\n');
  }, [preview]);

  const highlightedLines = useMemo(() => {
    if (preview.kind !== 'file') return [];
    const lang = guessLangFromPath(preview.path);
    const hasLang = hljs.getLanguage(lang);
    return lines.map((line) => {
      try {
        return hasLang
          ? hljs.highlight(line, { language: lang }).value
          : hljs.highlightAuto(line).value;
      } catch {
        return line;
      }
    });
  }, [preview.kind, preview.path, lines]);

  useEffect(() => {
    if (preview.startLine && targetRef.current) {
      targetRef.current.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  }, [preview.path, preview.startLine]);

  if (preview.kind === 'empty') {
    return (
      <div className="flex h-full flex-col items-center justify-center py-16 text-center text-xs text-[var(--text-muted)]">
        <FileCode2 className="mb-2 h-8 w-8 opacity-40" />
        <div>暂无打开的文件或 Diff</div>
        <div className="mt-1 text-[11px]">在左侧点击文件、Git 变更，或点击对话中的读文件记录即可预览</div>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col gap-2">
      <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2.5 py-1.5">
        <div className="flex min-w-0 items-center gap-1.5 text-xs">
          {preview.kind === 'diff' ? (
            <GitCompare className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
          ) : (
            <FileCode2 className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
          )}
          <span className="truncate font-mono text-[11px] font-medium text-[var(--text-primary)]" title={preview.path}>
            {preview.path}
          </span>
          {preview.startLine && (
            <span className="shrink-0 rounded bg-[var(--accent-soft)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--accent-hover)]">
              L{preview.startLine}
              {preview.endLine ? `-${preview.endLine}` : ''}
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {filePreviewKind && (
            <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
              <button
                type="button"
                onClick={() => setRenderMode('preview')}
                className={cn(
                  'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] cursor-pointer',
                  renderMode === 'preview'
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                <Eye className="h-3 w-3" /> 预览
              </button>
              <button
                type="button"
                onClick={() => setRenderMode('code')}
                className={cn(
                  'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] cursor-pointer',
                  renderMode === 'code'
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                <Code2 className="h-3 w-3" /> 源码
              </button>
            </div>
          )}
          {caps.desktopShell && (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void openInEditor(preview.path, preview.startLine)}
              title="在 VSCode / 外部编辑器中打开"
            >
              <ExternalLink className="h-3 w-3" /> VSCode
            </Button>
          )}
          <Button
            variant="secondary"
            size="sm"
            onClick={() => insertIntoComposer(`@${preview.path}`)}
          >
            <AtSign className="h-3 w-3" /> 引用到对话
          </Button>
        </div>
      </div>

      {preview.kind === 'image' ? (
        <div className="flex-1 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3">
          <GeneratedImagePreview path={preview.path} presetDataUrl={preview.content} variant="pane" />
          <div className="mt-2 text-center text-[11px] text-[var(--text-muted)]">
            点击图片查看大图
          </div>
        </div>
      ) : showRendered && filePreviewKind ? (
        filePreviewKind === 'markdown' ? (
          <div className="flex-1 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
            <MarkdownRenderer content={preview.content} disablePreviewCards />
          </div>
        ) : (
          <SandboxedPreviewFrame
            kind={filePreviewKind}
            code={preview.content}
            title={preview.path}
            className={cn(
              'min-h-[320px] w-full flex-1 rounded-lg border border-[var(--border-subtle)]',
              filePreviewKind === 'html' ? 'bg-white' : 'bg-[var(--bg-base)]'
            )}
          />
        )
      ) : (
      <div className="flex-1 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2 font-mono text-[11px] leading-relaxed">
        {preview.kind === 'diff' ? (
          lines.map((line, i) => {
            const cls = line.startsWith('+') && !line.startsWith('+++')
              ? 'bg-[var(--success)]/10 text-[var(--success)]'
              : line.startsWith('-') && !line.startsWith('---')
              ? 'bg-[var(--danger)]/10 text-[var(--danger)]'
              : line.startsWith('@@')
              ? 'bg-[var(--accent-soft)] text-[var(--text-primary)]'
              : 'text-[var(--text-secondary)]';
            return (
              <div key={i} className={cn('px-2 whitespace-pre', cls)}>
                {line || ' '}
              </div>
            );
          })
        ) : (
          highlightedLines.map((html, idx) => {
            const lineNo = idx + 1;
            const inRange =
              preview.startLine != null &&
              lineNo >= preview.startLine &&
              lineNo <= (preview.endLine || preview.startLine);
            const isFirstTarget = preview.startLine === lineNo;
            return (
              <div
                key={lineNo}
                ref={isFirstTarget ? targetRef : undefined}
                className={cn(
                  'flex items-start gap-3 px-1.5 whitespace-pre',
                  inRange && 'bg-[var(--accent-soft)]'
                )}
              >
                <span className="w-9 shrink-0 select-none text-right text-[10px] text-[var(--text-muted)]">
                  {lineNo}
                </span>
                <span
                  className="hljs flex-1"
                  dangerouslySetInnerHTML={{ __html: html || ' ' }}
                />
              </div>
            );
          })
        )}
      </div>
      )}
    </div>
  );
}
