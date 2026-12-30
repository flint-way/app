import { useState } from 'react';
import { Search } from 'lucide-react';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { Input } from '@/components/ui/input';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

export function ToolsPane() {
  const { tools, loadTools, panelErrors } = useWorkbenchStore();
  const [q, setQ] = useState('');

  const filtered = tools.filter(
    (t) =>
      !q.trim() ||
      t.name.toLowerCase().includes(q.toLowerCase()) ||
      (t.description || '').toLowerCase().includes(q.toLowerCase())
  );

  return (
    <div className="space-y-3">
      <PaneLoadError error={panelErrors.tools} onRetry={() => void loadTools()} label="加载工具列表失败" />
      <div className="relative">
        <Search className="absolute left-2.5 top-2 h-3.5 w-3.5 text-[var(--text-muted)]" />
        <Input
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="搜索已注册工具…"
          className="pl-8"
        />
      </div>
      {filtered.length === 0 ? (
        <div className="py-8 text-center text-xs text-[var(--text-muted)]">暂无匹配工具</div>
      ) : (
        <div className="space-y-2">
          {filtered.map((t) => (
            <div
              key={t.name}
              className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5"
            >
              <div className="font-mono text-xs font-semibold text-[var(--text-primary)]">{t.name}</div>
              <div className="mt-1 text-[11px] leading-relaxed text-[var(--text-muted)]">
                {t.description || '无描述'}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
