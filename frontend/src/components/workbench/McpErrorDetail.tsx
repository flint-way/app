import { useState } from 'react';
import { ChevronDown, ChevronRight } from 'lucide-react';

// MCP 启动失败展示：人话原因（error 已含修复建议）+ 可展开的子进程
// stderr 日志摘要。替代过去只有一行 transport closed 无从下手。
export function McpErrorDetail({
  error,
  hint,
  detail,
}: {
  error?: string;
  hint?: string;
  detail?: string;
}) {
  const [open, setOpen] = useState(false);
  if (!error && !detail) return null;
  // error 后端已拼「原因。修复建议」，hint 单独存在时避免重复展示。
  const showHint = hint && error && !error.includes(hint);
  return (
    <div className="space-y-1">
      {error && <div className="text-[11px] leading-relaxed text-[var(--danger)]">{error}</div>}
      {showHint && <div className="text-[11px] text-[var(--text-secondary)]">{hint}</div>}
      {detail && (
        <div>
          <button
            type="button"
            onClick={() => setOpen((v) => !v)}
            className="inline-flex items-center gap-0.5 text-[10px] text-[var(--text-muted)] hover:text-[var(--text-primary)]"
          >
            {open ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}
            查看启动日志
          </button>
          {open && (
            <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-2 font-mono text-[10px] leading-relaxed text-[var(--text-secondary)]">
              {detail}
            </pre>
          )}
        </div>
      )}
    </div>
  );
}
