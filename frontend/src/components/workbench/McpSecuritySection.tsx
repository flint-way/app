import { useCallback, useEffect, useState } from 'react';
import { ShieldAlert, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type { MCPSecurityResponse } from '@/lib/types';
import { bannerVisible, connectorSecurityView } from '@/lib/mcpSecurity';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/popover';

/**
 * E2 四防线 UI（后端门禁见 internal/server/mcp_security.go）：
 * ①开发者模式开启强提示确认 ②逐连接器授权 ③首次启动二次确认
 * ④常驻红字横幅。冷石墨卡面，风险只用红/琥珀小标签与横幅，
 * 与审批 dock 同风格（中性卡 + 小标签，不整框染色）。
 */
export function McpSecuritySection({ onChanged }: { onChanged?: () => void }) {
  const [sec, setSec] = useState<MCPSecurityResponse | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [confirmingEnable, setConfirmingEnable] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setSec(await api.getMCPSecurity());
      setLoadError(null);
    } catch (e) {
      setLoadError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    void load();
    return onWailsEvent('workbench:mcp_status', () => void load());
  }, [load]);

  const run = async (key: string, fn: () => Promise<unknown>, okMsg: string) => {
    setBusy(key);
    try {
      await fn();
      toast.success(okMsg);
      await load();
      onChanged?.();
    } catch (e) {
      toast.error('操作失败: ' + (e as Error).message);
      await load();
    } finally {
      setBusy(null);
    }
  };

  if (loadError) {
    return (
      <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 text-[11px] text-[var(--danger)]">
        MCP 安全状态加载失败：{loadError}
        <Button variant="ghost" size="sm" className="ml-2" onClick={() => void load()}>重试</Button>
      </div>
    );
  }
  if (!sec) return null;

  const gated = sec.connectors.filter((c) => connectorSecurityView(c).gated);
  const remote = sec.connectors.filter((c) => c.transport === 'http');

  return (
    <div className="space-y-2">
      {/* 防线四：常驻红字，开发者模式开着就不消失 */}
      {bannerVisible(sec.banner) && (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-lg border border-[var(--danger)]/40 bg-[var(--danger)]/10 px-2.5 py-2 text-[11px] font-medium text-[var(--danger)]"
        >
          <ShieldAlert className="mt-px h-3.5 w-3.5 shrink-0" />
          <span>
            {sec.banner.text}
            {(sec.banner.stdio_connectors?.length ?? 0) > 0 &&
              `（已授权 ${sec.banner.stdio_connectors!.length} 个本地连接器）`}
          </span>
        </div>
      )}

      <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 space-y-2">
        <div className="flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="text-xs font-semibold text-[var(--text-primary)]">本地连接器安全</span>
              {sec.developer_mode ? (
                <Badge variant="danger">高风险开发者模式已开启</Badge>
              ) : (
                <Badge variant="success">开发者模式关闭</Badge>
              )}
            </div>
            <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
              第三方本地 stdio 连接器默认不运行；远程 MCP 服务不受此限。凭证存储：{sec.storage_note}
              {sec.secret_degraded && <span className="text-[var(--warning)]">（降级存储）</span>}
            </div>
          </div>
          <Switch
            checked={sec.developer_mode}
            disabled={busy === 'devmode'}
            aria-label="高风险开发者模式"
            onCheckedChange={(on) => {
              if (on) {
                // 防线一：先弹强提示，确认后才带 acknowledge_risk 调 API。
                setConfirmingEnable(true);
              } else {
                void run('devmode', () => api.setMCPDeveloperMode(false), '已关闭开发者模式，本地连接器将被拦截');
              }
            }}
          />
        </div>

        {confirmingEnable && !sec.developer_mode && (
          <div className="rounded-lg border border-[var(--warning)]/40 bg-[var(--warning)]/10 p-2.5 space-y-2">
            <div className="flex items-start gap-2 text-[11px] leading-relaxed text-[var(--text-secondary)]">
              <ShieldAlert className="mt-px h-3.5 w-3.5 shrink-0 text-[var(--warning)]" />
              <span>{sec.developer_mode_warning}</span>
            </div>
            <div className="flex justify-end gap-1.5">
              <Button variant="ghost" size="sm" onClick={() => setConfirmingEnable(false)}>取消</Button>
              <Button
                variant="destructive"
                size="sm"
                disabled={busy === 'devmode'}
                onClick={() =>
                  void run('devmode', async () => {
                    const res = await api.setMCPDeveloperMode(true, true);
                    if (!res.ok) throw new Error(res.error || res.warning || '开启失败');
                    setConfirmingEnable(false);
                  }, '已开启高风险开发者模式，请逐个授权连接器')
                }
              >
                我已了解风险，开启
              </Button>
            </div>
          </div>
        )}

        {gated.length === 0 && remote.length === 0 && (
          <div className="flex items-center gap-1.5 text-[11px] text-[var(--text-muted)]">
            <ShieldCheck className="h-3.5 w-3.5" /> 暂无第三方本地连接器，当前无高风险面。
          </div>
        )}

        {[...gated, ...remote].map((c) => {
          const v = connectorSecurityView(c);
          return (
            <div
              key={c.id}
              className="flex items-center justify-between gap-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2.5 py-2"
            >
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="truncate text-xs font-medium text-[var(--text-primary)]">{c.name}</span>
                  <Badge variant={v.tone}>{v.label}</Badge>
                  {c.pending_write_scopes && c.pending_write_scopes.length > 0 && (
                    <Badge variant="warning">写权限待授权：{c.pending_write_scopes.join('、')}</Badge>
                  )}
                </div>
                {!c.decision.allowed && (c.decision.message || c.decision.hint) && (
                  <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
                    {c.decision.message}
                    {c.decision.hint && <span className="block">{c.decision.hint}</span>}
                  </div>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {v.action === 'enable_developer_mode' && (
                  <Button size="sm" variant="secondary" onClick={() => setConfirmingEnable(true)}>
                    {v.actionLabel}
                  </Button>
                )}
                {v.action === 'authorize_connector' && (
                  <Button
                    size="sm"
                    disabled={busy === c.id}
                    onClick={() => void run(c.id, () => api.authorizeMCPConnector(c.id), `已单独授权「${c.name}」，首次启动还需再确认一次`)}
                  >
                    {v.actionLabel}
                  </Button>
                )}
                {v.action === 'confirm_first_launch' && (
                  <Button
                    size="sm"
                    variant="destructive"
                    disabled={busy === c.id}
                    onClick={() => void run(c.id, () => api.confirmMCPFirstLaunch(c.id), `已确认首次启动「${c.name}」，现在可以启动了`)}
                  >
                    {v.actionLabel}
                  </Button>
                )}
                {v.action === 'authorize_write_scope' && (
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={busy === c.id}
                    onClick={() => void run(c.id, () => api.setMCPWriteScope(c.id, true), `已授权「${c.name}」写权限，重新连接后生效`)}
                  >
                    {v.actionLabel}
                  </Button>
                )}
                {v.canRevoke && (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy === c.id}
                    onClick={() => void run(c.id, () => api.revokeMCPConnector(c.id), `已撤销「${c.name}」的全部安全授权`)}
                  >
                    撤销授权
                  </Button>
                )}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
