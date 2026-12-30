import { useEffect } from 'react';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

export function MetricsPane() {
  const { metrics, refreshMetrics, panelErrors } = useWorkbenchStore();

  useEffect(() => {
    void refreshMetrics();
  }, [refreshMetrics]);

  const cards = [
    { label: '总请求', val: metrics?.total_requests ?? 0 },
    { label: '失败数', val: metrics?.failed_requests ?? 0 },
    { label: '平均延迟', val: `${Math.round(metrics?.avg_latency_ms || 0)} ms` },
    { label: 'Total Tokens', val: metrics?.total_tokens ?? 0 },
    { label: '缓存命中 Tokens', val: metrics?.cached_prompt_tokens ?? 0 },
    { label: '缓存创建 Tokens', val: metrics?.cache_creation_tokens ?? 0 },
    { label: '缓存命中率', val: `${((metrics?.cache_hit_rate || 0) * 100).toFixed(1)}%` },
    { label: '会话成本', val: `$${(metrics?.cost_usd || 0).toFixed(4)}` },
  ];

  const toolEntries = Object.entries(metrics?.tools || {});
  const costEntries = Object.entries(metrics?.cost_by_model || {}).sort((a, b) => b[1] - a[1]);

  return (
    <div className="space-y-4">
      <PaneLoadError error={panelErrors.metrics} onRetry={() => void refreshMetrics()} label="加载运行指标失败（下方 0 不代表无调用）" />
      <div className="flex items-center justify-between">
        <span className="text-xs text-[var(--text-muted)]">运行时可观测性指标</span>
        <Button variant="secondary" size="sm" onClick={() => void refreshMetrics()}>
          刷新
        </Button>
      </div>

      <div className="grid grid-cols-2 gap-2">
        {cards.map((c) => (
          <div
            key={c.label}
            className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5"
          >
            <div className="text-[11px] text-[var(--text-muted)]">{c.label}</div>
            <div className="mt-1 font-mono text-sm font-semibold text-[var(--text-primary)]">
              {c.val}
            </div>
          </div>
        ))}
      </div>

      {costEntries.length > 0 && (
        <div className="space-y-2">
          <div className="text-xs font-semibold text-[var(--text-primary)]">按模型成本</div>
          <div className="space-y-1.5">
            {costEntries.map(([model, usd]) => (
              <div
                key={model}
                className="flex items-center justify-between rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-2"
              >
                <span className="font-mono text-xs text-[var(--text-primary)]">{model}</span>
                <span className="font-mono text-xs text-[var(--text-muted)]">${usd.toFixed(4)}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">工具调用统计</div>
        {toolEntries.length === 0 ? (
          <div className="text-[11px] text-[var(--text-muted)]">暂无调用记录</div>
        ) : (
          <div className="space-y-1.5">
            {toolEntries.map(([name, st]) => {
              const rate = st.calls > 0 ? Math.round((st.success / st.calls) * 100) : 100;
              return (
                <div
                  key={name}
                  className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-2"
                >
                  <div className="font-mono text-xs font-medium text-[var(--text-primary)]">{name}</div>
                  <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
                    调用 {st.calls} · 成功率 {rate}% · 平均 {Math.round(st.avg_duration_ms)} ms
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
