import { useEffect, useMemo, useState } from 'react';
import { Code2, Copy, Download, Eye, Sparkles } from 'lucide-react';
import { toast } from 'sonner';
import { useFlintway, useUIStore } from '@/store/useFlintwayStore';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import {
  PREVIEW_KIND_LABEL,
  SandboxedPreviewFrame,
  previewKindForLang,
  type PreviewKind,
} from '@/components/PreviewCard';
import { cn } from '@/lib/utils';

interface ExtractedArtifact {
  id: string;
  lang: string;
  title: string;
  content: string;
  previewKind: PreviewKind | null;
  previewable: boolean;
}

function extractArtifactsFromContent(turnId: string, text: string): ExtractedArtifact[] {
  const results: ExtractedArtifact[] = [];
  const regex = /```([a-zA-Z0-9_-]*)\n([\s\S]*?)```/g;
  let match: RegExpExecArray | null;
  let idx = 0;
  while ((match = regex.exec(text)) !== null) {
    const lang = (match[1] || 'text').toLowerCase();
    const content = (match[2] || '').trim();
    if (!content) continue;
    idx += 1;
    const previewKind = previewKindForLang(lang);
    const previewable = previewKind !== null;
    const firstLine = content.split('\n')[0]?.slice(0, 36) || '';
    results.push({
      id: `${turnId}_${idx}`,
      lang,
      title: `${lang.toUpperCase()} #${idx}${firstLine ? ` · ${firstLine}` : ''}`,
      content,
      previewKind,
      previewable,
    });
  }
  return results;
}

export function ArtifactPane() {
  const { entries } = useFlintway();
  const { requestedArtifact } = useUIStore();

  const artifacts = useMemo(() => {
    const list: ExtractedArtifact[] = [];
    for (const entry of entries) {
      if (entry.kind !== 'assistant' || !entry.data.content) continue;
      list.push(...extractArtifactsFromContent(entry.data.id, entry.data.content));
    }
    return list;
  }, [entries]);

  const [selectedId, setSelectedId] = useState<string>('');
  const [viewMode, setViewMode] = useState<'preview' | 'code'>('preview');

  useEffect(() => {
    if (artifacts.length === 0) {
      setSelectedId('');
      return;
    }
    if (!artifacts.some((a) => a.id === selectedId)) {
      const latest = artifacts[artifacts.length - 1];
      setSelectedId(latest.id);
      setViewMode(latest.previewable ? 'preview' : 'code');
    }
  }, [artifacts, selectedId]);

  // 对话流预览卡片「在右侧面板打开」：按内容定位到对应 artifact
  useEffect(() => {
    if (!requestedArtifact) return;
    const found = [...artifacts].reverse().find((a) => a.content === requestedArtifact.content.trim());
    if (found) {
      setSelectedId(found.id);
      setViewMode(found.previewable ? 'preview' : 'code');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestedArtifact?.seq]);

  const current = artifacts.find((a) => a.id === selectedId) || artifacts[artifacts.length - 1];

  if (!current) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-2 py-12 text-center">
        <Sparkles className="h-8 w-8 text-[var(--text-muted)] opacity-50" />
        <div className="text-xs font-medium text-[var(--text-secondary)]">暂无 Artifact 产出物</div>
        <div className="max-w-[240px] text-[11px] leading-relaxed text-[var(--text-muted)]">
          当助手在回复中输出 HTML、SVG、Mermaid、Markdown 或代码块时，可在此实时沙箱渲染预览、复制或导出到本地。
        </div>
      </div>
    );
  }

  const handleSelect = (art: ExtractedArtifact) => {
    setSelectedId(art.id);
    setViewMode(art.previewable ? 'preview' : 'code');
  };

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(current.content);
      toast.success('已复制 Artifact 内容');
    } catch {
      toast.error('复制失败');
    }
  };

  const handleDownload = () => {
    const ext = current.lang === 'htm' ? 'html' : current.lang || 'txt';
    const blob = new Blob([current.content], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `artifact.${ext}`;
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="flex h-full flex-col gap-2.5">
      <div className="flex items-center justify-between gap-2">
        <select
          value={current.id}
          onChange={(e) => {
            const found = artifacts.find((a) => a.id === e.target.value);
            if (found) handleSelect(found);
          }}
          className="min-w-0 flex-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2 py-1 text-[11px] text-[var(--text-primary)] outline-none"
        >
          {artifacts.map((art) => (
            <option key={art.id} value={art.id}>
              {art.title}
            </option>
          ))}
        </select>

        <div className="flex shrink-0 items-center gap-1">
          {current.previewable && (
            <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
              <button
                type="button"
                onClick={() => setViewMode('preview')}
                className={cn(
                  'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] cursor-pointer',
                  viewMode === 'preview'
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                <Eye className="h-3 w-3" />
                预览
              </button>
              <button
                type="button"
                onClick={() => setViewMode('code')}
                className={cn(
                  'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] cursor-pointer',
                  viewMode === 'code'
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                <Code2 className="h-3 w-3" />
                源码
              </button>
            </div>
          )}
          <button
            type="button"
            onClick={() => void handleCopy()}
            title="复制源码"
            className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-1 text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <Copy className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={handleDownload}
            title="下载文件"
            className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-1 text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <Download className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {current.previewable && viewMode === 'preview' && current.previewKind ? (
        current.previewKind === 'markdown' ? (
          <div className="min-h-[320px] flex-1 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
            <MarkdownRenderer content={current.content} disablePreviewCards />
          </div>
        ) : (
          <SandboxedPreviewFrame
            kind={current.previewKind}
            code={current.content}
            title={PREVIEW_KIND_LABEL[current.previewKind]}
            className={cn(
              'min-h-[360px] w-full flex-1 rounded-lg border border-[var(--border-subtle)]',
              current.previewKind === 'html' ? 'bg-white' : 'bg-[var(--bg-base)]'
            )}
          />
        )
      ) : (
        <pre className="min-h-[320px] flex-1 overflow-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 font-mono text-[11px] leading-relaxed text-[var(--text-primary)]">
          <code>{current.content}</code>
        </pre>
      )}
    </div>
  );
}
