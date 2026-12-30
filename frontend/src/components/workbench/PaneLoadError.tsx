import { AlertTriangle, RefreshCw } from 'lucide-react';
import { apiErrorText } from '@/lib/apiError';

/** 面板加载失败的显式错误态：与「真的没有数据」的空状态严格区分，
 * 带失败原因与重试按钮，绝不把加载失败伪装成空数据误导用户。 */
export function PaneLoadError({
  error,
  onRetry,
  label = '加载失败',
}: {
  error: unknown;
  onRetry: () => void;
  label?: string;
}) {
  if (!error) return null;
  return (
    <div
      role="alert"
      className="flex flex-wrap items-center gap-2 rounded-lg border border-[var(--danger)]/40 bg-[var(--danger)]/10 px-3 py-2.5 text-xs text-[var(--text-primary)]"
    >
      <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-[var(--danger)]" />
      <span className="min-w-0 flex-1">
        {label}：{apiErrorText(error)}。这不是没有数据，请重试。
      </span>
      <button
        type="button"
        onClick={onRetry}
        className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
      >
        <RefreshCw className="h-3 w-3" />
        重试
      </button>
    </div>
  );
}
