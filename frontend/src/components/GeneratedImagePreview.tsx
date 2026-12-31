import { useEffect, useState } from 'react';
import { ImageOff, Loader2, X } from 'lucide-react';
import { api } from '@/lib/api';
import { cn } from '@/lib/utils';

// 图片内嵌预览：对话内缩略图（可点开大图）与右栏预览共用。
// 数据走后端 /api/fs/image（path_guard 校验后回 data_url），
// 模块级缓存避免同一张图在对话/右栏重复拉取；失败明示原因，
// 不静默留空白（图被删/超限/路径越界都要让用户看见）。

const imageCache = new Map<string, string>();

export function useWorkspaceImage(path: string, presetDataUrl?: string) {
  const [dataUrl, setDataUrl] = useState<string>(
    presetDataUrl || imageCache.get(path) || ''
  );
  const [error, setError] = useState('');
  useEffect(() => {
    if (presetDataUrl) {
      setDataUrl(presetDataUrl);
      setError('');
      return;
    }
    const cached = imageCache.get(path);
    if (cached) {
      setDataUrl(cached);
      setError('');
      return;
    }
    let alive = true;
    setError('');
    api
      .readFSImage(path)
      .then((res) => {
        imageCache.set(path, res.data_url);
        if (alive) setDataUrl(res.data_url);
      })
      .catch((e) => {
        if (alive) setError((e as Error).message || '图片加载失败');
      });
    return () => {
      alive = false;
    };
  }, [path, presetDataUrl]);
  return { dataUrl, error };
}

function ImageLightbox({
  dataUrl,
  path,
  onClose,
}: {
  dataUrl: string;
  path: string;
  onClose: () => void;
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);
  return (
    <div
      className="fixed inset-0 z-[90] flex items-center justify-center bg-black/80 p-6"
      role="dialog"
      aria-label={`查看大图 ${path}`}
      onClick={onClose}
    >
      <button
        type="button"
        onClick={onClose}
        className="absolute right-4 top-4 rounded-full bg-white/10 p-2 text-white hover:bg-white/20 cursor-pointer"
        aria-label="关闭大图"
      >
        <X className="h-5 w-5" />
      </button>
      <figure className="flex max-h-full max-w-full flex-col items-center gap-2">
        <img
          src={dataUrl}
          alt={path}
          className="max-h-[calc(100vh-6rem)] max-w-full rounded-lg object-contain shadow-2xl"
          onClick={(e) => e.stopPropagation()}
        />
        <figcaption className="max-w-full truncate font-mono text-[11px] text-white/70">
          {path}
        </figcaption>
      </figure>
    </div>
  );
}

/**
 * 工作区图片预览块。variant=thumb 对话内缩略图；variant=pane 右栏大预览。
 * 两者点击都打开全屏大图。presetDataUrl 已有 data_url 时不再拉取。
 */
export function GeneratedImagePreview({
  path,
  presetDataUrl,
  variant = 'thumb',
  className,
}: {
  path: string;
  presetDataUrl?: string;
  variant?: 'thumb' | 'pane';
  className?: string;
}) {
  const { dataUrl, error } = useWorkspaceImage(path, presetDataUrl);
  const [lightbox, setLightbox] = useState(false);

  if (error) {
    return (
      <div
        className={cn(
          'flex items-center gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2 text-[11px] text-[var(--text-muted)]',
          className
        )}
      >
        <ImageOff className="h-3.5 w-3.5 shrink-0 text-[var(--danger)]" />
        <span className="min-w-0 truncate" title={`${path}：${error}`}>
          图片预览失败（{path}）：{error}
        </span>
      </div>
    );
  }
  if (!dataUrl) {
    return (
      <div
        className={cn(
          'flex items-center gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2 text-[11px] text-[var(--text-muted)]',
          className
        )}
      >
        <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
        正在加载图片预览…
      </div>
    );
  }
  return (
    <>
      <button
        type="button"
        onClick={() => setLightbox(true)}
        title={`点击查看大图：${path}`}
        className={cn(
          'group block overflow-hidden rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-surface)] cursor-zoom-in',
          variant === 'thumb' ? 'max-w-[320px]' : 'w-full',
          className
        )}
      >
        <img
          src={dataUrl}
          alt={path}
          loading="lazy"
          className={cn(
            'w-full object-contain transition-transform group-hover:scale-[1.01]',
            variant === 'thumb' ? 'max-h-[240px]' : 'max-h-[calc(100vh-16rem)]'
          )}
        />
      </button>
      {lightbox && (
        <ImageLightbox dataUrl={dataUrl} path={path} onClose={() => setLightbox(false)} />
      )}
    </>
  );
}
