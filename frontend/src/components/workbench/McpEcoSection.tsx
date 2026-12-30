import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  KeyRound,
  Link2,
  Link2Off,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  Store,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type {
  MCPHealthView,
  MCPMarketEntry,
  MCPMarketResponse,
  MCPToolPerm,
} from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import { cn } from '@/lib/utils';
import { McpErrorDetail } from '@/components/workbench/McpErrorDetail';

// MCP 生态区：市场（目录/搜索/分类/一键安装）+ 连接健康与工具级权限。
// 深锌底 + 琥珀点缀，中性卡片，风险只用小标签表达。

const RISK_LABEL: Record<string, { text: string; variant: 'success' | 'warning' | 'danger' }> = {
  low: { text: '低风险', variant: 'success' },
  medium: { text: '中风险', variant: 'warning' },
  high: { text: '高风险', variant: 'danger' },
};

const STATUS_LABEL: Record<string, { text: string; variant: 'success' | 'warning' | 'danger' | 'default' }> = {
  connected: { text: '已连接', variant: 'success' },
  connecting: { text: '连接中', variant: 'warning' },
  disconnected: { text: '已断开', variant: 'default' },
  error: { text: '错误', variant: 'danger' },
};

const PERM_OPTIONS: { value: MCPToolPerm; label: string; icon: React.ReactNode; title: string }[] = [
  { value: 'enabled', label: '启用', icon: <ShieldCheck className="h-3 w-3" />, title: '信任该工具，免审批直接执行' },
  { value: 'approval', label: '需审批', icon: <ShieldAlert className="h-3 w-3" />, title: '每次调用弹审批卡片确认' },
  { value: 'disabled', label: '禁用', icon: <ShieldOff className="h-3 w-3" />, title: '不注册给模型，调用被硬拦截' },
];

function fmtTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return '';
  return d.toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export function McpEcoSection() {
  const [market, setMarket] = useState<MCPMarketResponse | null>(null);
  const [health, setHealth] = useState<MCPHealthView[]>([]);
  const [storageNote, setStorageNote] = useState('');
  const [loadError, setLoadError] = useState<unknown>(null);
  const [query, setQuery] = useState('');
  const [category, setCategory] = useState('全部');
  const [busyId, setBusyId] = useState<string | null>(null);
  const [registryInput, setRegistryInput] = useState('');
  const [showRegistry, setShowRegistry] = useState(false);
  const [envInputs, setEnvInputs] = useState<Record<string, Record<string, string>>>({});
  const [oauthPaste, setOauthPaste] = useState<Record<string, string>>({});
  const [oauthAuthURL, setOauthAuthURL] = useState<Record<string, string>>({});
  const [oauthCfg, setOauthCfg] = useState<Record<string, { client_id: string; auth_url: string; token_url: string; scopes: string }>>({});

  const loadAll = useCallback(async (refreshMarket = false) => {
    try {
      const [m, h] = await Promise.all([api.getMCPMarket(refreshMarket), api.getMCPHealth()]);
      setMarket(m);
      setRegistryInput(m.registry_url || '');
      setHealth(h.servers || []);
      setStorageNote(h.storage_note || '');
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void loadAll();
    const off1 = onWailsEvent('workbench:mcp_status', () => void loadAll());
    const off2 = onWailsEvent<{ ok?: boolean; error?: string }>('workbench:mcp_oauth', (ev) => {
      if (ev?.ok) toast.success('OAuth 授权成功，正在连接服务');
      else if (ev?.error) toast.error('OAuth 授权失败：' + ev.error);
      void loadAll();
    });
    return () => {
      off1();
      off2();
    };
  }, [loadAll]);

  const entries = useMemo(() => {
    const all = market?.entries || [];
    const q = query.trim().toLowerCase();
    return all.filter((e) => {
      if (category !== '全部' && e.category !== category) return false;
      if (!q) return true;
      const hay = `${e.name} ${e.desc} ${e.category} ${(e.tags || []).join(' ')} ${e.id}`.toLowerCase();
      return hay.includes(q);
    });
  }, [market, query, category]);

  const handleInstall = async (entry: MCPMarketEntry) => {
    setBusyId(entry.id);
    try {
      const res = await api.installMCPMarketEntry(entry.id, envInputs[entry.id] || {});
      if (res.ok) {
        toast.success(`已安装并启动 ${entry.name}（挂载 ${res.server?.tools_count || 0} 个工具）`);
      } else if (res.installed) {
        toast.warning(
          `已安装 ${entry.name}，但启动自检未通过：${res.self_check?.error || res.error || ''}`
        );
      } else {
        toast.error('安装失败：' + (res.error || '未知错误'));
      }
      await loadAll();
    } catch (e) {
      toast.error('安装失败：' + (e as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleSaveRegistry = async () => {
    setBusyId('registry');
    try {
      await api.setMCPMarketRegistry(registryInput.trim());
      toast.success(registryInput.trim() ? '注册表 URL 已保存，正在拉取目录' : '已恢复内置精选目录');
      await loadAll(true);
    } catch (e) {
      toast.error('保存失败：' + (e as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleReconnect = async (sv: MCPHealthView) => {
    setBusyId(sv.id);
    try {
      const res = await api.reconnectMCPServer(sv.id);
      toast.success(`已重连 ${sv.name}（${res.server?.tools_count || 0} 个工具）`);
    } catch (e) {
      toast.error('重连失败：' + (e as Error).message);
    } finally {
      setBusyId(null);
      await loadAll();
    }
  };

  const handlePerm = async (sv: MCPHealthView, tool: string, perm: MCPToolPerm) => {
    setHealth((prev) =>
      prev.map((s) =>
        s.id === sv.id
          ? { ...s, tools: s.tools.map((t) => (t.name === tool ? { ...t, perm } : t)) }
          : s
      )
    );
    try {
      const res = await api.setMCPToolPermission(sv.id, tool, perm);
      if (res.note) toast.info(res.note);
    } catch (e) {
      toast.error('权限设置失败：' + (e as Error).message);
    } finally {
      await loadAll();
    }
  };

  const handleOAuthStart = async (sv: MCPHealthView) => {
    setBusyId(sv.id);
    try {
      const res = await api.startMCPOAuth(sv.id);
      setOauthAuthURL((prev) => ({ ...prev, [sv.id]: res.auth_url }));
      if (res.open_error) {
        toast.warning('未能自动打开浏览器，请复制下方授权链接手动打开');
      } else {
        toast.info('已在浏览器打开授权页，完成后自动连接；也可粘贴回调 code 兜底');
      }
    } catch (e) {
      toast.error('发起授权失败：' + (e as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleOAuthComplete = async (sv: MCPHealthView) => {
    const code = (oauthPaste[sv.id] || '').trim();
    if (!code) return;
    setBusyId(sv.id);
    try {
      const res = await api.completeMCPOAuth(sv.id, code);
      toast.success(res.started ? '授权成功，服务已连接' : '授权成功');
      setOauthPaste((prev) => ({ ...prev, [sv.id]: '' }));
      setOauthAuthURL((prev) => ({ ...prev, [sv.id]: '' }));
    } catch (e) {
      toast.error('授权完成失败：' + (e as Error).message);
    } finally {
      setBusyId(null);
      await loadAll();
    }
  };

  const handleOAuthDisconnect = async (sv: MCPHealthView) => {
    try {
      const res = await api.disconnectMCPOAuth(sv.id);
      toast.success('已断开授权' + (res.note ? '：' + res.note : ''));
      await loadAll();
    } catch (e) {
      toast.error('断开失败：' + (e as Error).message);
    }
  };

  const handleOAuthConfig = async (sv: MCPHealthView) => {
    const cfg = oauthCfg[sv.id] || { client_id: '', auth_url: '', token_url: '', scopes: '' };
    try {
      await api.setMCPOAuthConfig(sv.id, {
        client_id: cfg.client_id.trim(),
        auth_url: cfg.auth_url.trim(),
        token_url: cfg.token_url.trim(),
        scopes: cfg.scopes.split(/[\s,]+/).filter(Boolean),
      });
      toast.success('OAuth 配置已保存');
      await loadAll();
    } catch (e) {
      toast.error('保存失败：' + (e as Error).message);
    }
  };

  const sourceLabel =
    market?.source === 'registry'
      ? `注册表目录${market.catalog_name ? ' · ' + market.catalog_name : ''}`
      : market?.source === 'cache'
        ? '注册表本地缓存'
        : '内置精选目录';

  return (
    <div className="space-y-5">
      <PaneLoadError error={loadError} onRetry={() => void loadAll()} label="加载 MCP 市场/健康状态失败" />
      {/* ---------- MCP 市场 ---------- */}
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
            <Store className="h-3.5 w-3.5 text-[var(--accent)]" />
            MCP 市场
            <Badge variant="accent">{sourceLabel}</Badge>
            <span className="font-normal text-[var(--text-muted)]">共 {market?.total ?? 0} 个服务</span>
          </div>
          <div className="flex items-center gap-1.5">
            <Button variant="ghost" size="sm" onClick={() => setShowRegistry((v) => !v)}>
              注册表设置
            </Button>
            <Button variant="ghost" size="sm" disabled={busyId === 'refresh'} onClick={() => void loadAll(true)}>
              <RefreshCw className="h-3 w-3 mr-1" /> 刷新目录
            </Button>
          </div>
        </div>

        {market?.warning && (
          <div className="rounded-lg border border-[var(--warning)]/30 bg-[var(--warning)]/10 px-2.5 py-1.5 text-[11px] text-[var(--warning)]">
            {market.warning}
          </div>
        )}
        <div className="text-[11px] text-[var(--text-muted)]">{market?.source_note}</div>

        {showRegistry && (
          <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2">
            <div className="text-[11px] text-[var(--text-muted)]">
              自定义注册表 JSON 的 URL（格式见 docs 或留空恢复内置精选）。拉取失败自动降级本地缓存 / 内置精选。
            </div>
            <div className="flex items-center gap-2">
              <Input
                value={registryInput}
                onChange={(e) => setRegistryInput(e.target.value)}
                placeholder="https://example.com/mcp-registry.json"
                className="flex-1 font-mono text-xs"
              />
              <Button size="sm" disabled={busyId === 'registry'} onClick={() => void handleSaveRegistry()}>
                保存并拉取
              </Button>
            </div>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          <div className="relative min-w-40 flex-1">
            <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--text-muted)]" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索服务（名称 / 描述 / 标签）"
              className="pl-7"
            />
          </div>
          {['全部', ...(market?.categories || [])].map((c) => (
            <button
              key={c}
              onClick={() => setCategory(c)}
              className={cn(
                'rounded-full border px-2 py-0.5 text-[11px] transition-colors',
                category === c
                  ? 'border-[var(--accent)]/50 bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-base)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
              )}
            >
              {c}
            </button>
          ))}
        </div>

        <div className="space-y-1.5">
          {entries.length === 0 && (
            <div className="text-xs text-[var(--text-muted)]">没有匹配的服务，换个关键词或分类试试。</div>
          )}
          {entries.map((entry) => {
            const risk = RISK_LABEL[entry.risk || 'medium'] || RISK_LABEL.medium;
            const needsEnv = (entry.env_keys || []).length > 0 && !entry.installed;
            return (
              <div
                key={entry.id}
                className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-xs font-medium text-[var(--text-primary)]">{entry.name}</span>
                      <Badge>{entry.category}</Badge>
                      <Badge variant={risk.variant}>{risk.text}</Badge>
                      <Badge>{entry.transport === 'http' ? '远程 HTTP' : entry.command}</Badge>
                      {entry.oauth && <Badge variant="accent">OAuth</Badge>}
                      {entry.running && <Badge variant="success">运行中</Badge>}
                      {entry.installed && !entry.running && <Badge>已安装</Badge>}
                    </div>
                    <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">{entry.desc}</div>
                    <div className="mt-0.5 truncate font-mono text-[10px] text-[var(--text-muted)]">
                      {entry.transport === 'http'
                        ? entry.url
                        : `${entry.command} ${(entry.args || []).join(' ')}`}
                      {entry.source ? ` · 来源：${entry.source}` : ''}
                    </div>
                  </div>
                  <Button
                    size="sm"
                    variant={entry.installed ? 'secondary' : 'default'}
                    disabled={busyId === entry.id}
                    onClick={() => void handleInstall(entry)}
                    className="shrink-0"
                  >
                    {entry.running ? '已运行' : entry.installed ? '启动' : '一键安装'}
                  </Button>
                </div>
                {needsEnv && (
                  <div className="mt-2 flex flex-wrap items-center gap-1.5">
                    {(entry.env_keys || []).map((k) => (
                      <Input
                        key={k}
                        type="password"
                        placeholder={`${k}（安装时写入本机配置）`}
                        className="w-56 font-mono text-xs"
                        value={envInputs[entry.id]?.[k] || ''}
                        onChange={(e) =>
                          setEnvInputs((prev) => ({
                            ...prev,
                            [entry.id]: { ...(prev[entry.id] || {}), [k]: e.target.value },
                          }))
                        }
                      />
                    ))}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>

      {/* ---------- 连接健康与工具权限 ---------- */}
      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">
          连接健康与工具权限
          <span className="ml-2 font-normal text-[11px] text-[var(--text-muted)]">
            断开后自动退避重连（上限 5 次）；工具默认需审批，启用=信任直通，禁用=不暴露给模型
          </span>
        </div>
        {health.length === 0 && (
          <div className="text-xs text-[var(--text-muted)]">暂无已配置服务，从上方市场一键安装开始。</div>
        )}
        {health.map((sv) => {
          const st = STATUS_LABEL[sv.status] || STATUS_LABEL.disconnected;
          const nextRetry = fmtTime(sv.health.next_retry_at);
          const cfg = oauthCfg[sv.id] || { client_id: sv.oauth.client_id || '', auth_url: '', token_url: '', scopes: '' };
          return (
            <div
              key={sv.id}
              className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 space-y-2"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <span
                    className={cn(
                      'h-2 w-2 shrink-0 rounded-full',
                      sv.status === 'connected'
                        ? 'bg-[var(--success)]'
                        : sv.status === 'error'
                          ? 'bg-[var(--danger)]'
                          : sv.status === 'connecting'
                            ? 'bg-[var(--warning)]'
                            : 'bg-[var(--text-muted)]'
                    )}
                  />
                  <span className="truncate text-xs font-medium text-[var(--text-primary)]">{sv.name}</span>
                  <Badge variant={st.variant}>{st.text}</Badge>
                  <span className="text-[11px] text-[var(--text-muted)]">
                    工具 {sv.exposed_count}/{sv.tools_count} 已暴露
                  </span>
                  {sv.health.reconnect_attempts > 0 && nextRetry && (
                    <Badge variant="warning">
                      自动重连 {sv.health.reconnect_attempts}/5 · {nextRetry}
                    </Badge>
                  )}
                  {sv.transport === 'http' &&
                    (sv.oauth.connected ? (
                      <Badge variant="accent">
                        <KeyRound className="h-3 w-3" /> OAuth 已授权
                        {sv.oauth.expires_at ? ` · 至 ${fmtTime(sv.oauth.expires_at)}` : ''}
                      </Badge>
                    ) : (
                      <Badge>OAuth 未授权</Badge>
                    ))}
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  {sv.transport === 'http' &&
                    (sv.oauth.connected ? (
                      <Button variant="ghost" size="sm" onClick={() => void handleOAuthDisconnect(sv)}>
                        <Link2Off className="h-3 w-3 mr-1" /> 断开授权
                      </Button>
                    ) : (
                      <Button variant="secondary" size="sm" disabled={busyId === sv.id} onClick={() => void handleOAuthStart(sv)}>
                        <Link2 className="h-3 w-3 mr-1" /> 连接授权
                      </Button>
                    ))}
                  <Button variant="secondary" size="sm" disabled={busyId === sv.id} onClick={() => void handleReconnect(sv)}>
                    <RotateCcw className="h-3 w-3 mr-1" /> 重连
                  </Button>
                </div>
              </div>

              {sv.error && (
                <McpErrorDetail error={sv.error} hint={sv.error_hint} detail={sv.error_detail} />
              )}
              {sv.health.note && <div className="text-[11px] text-[var(--warning)]">{sv.health.note}</div>}

              {sv.transport === 'http' && !sv.oauth.connected && (
                <div className="space-y-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-2">
                  <div className="text-[11px] text-[var(--text-muted)]">
                    授权码 + PKCE：点「连接授权」在浏览器完成；回调被拦时把回调 URL 或 code 粘贴到下方兜底。{storageNote}
                  </div>
                  {oauthAuthURL[sv.id] && (
                    <div className="break-all font-mono text-[10px] text-[var(--text-secondary)]">
                      {oauthAuthURL[sv.id]}
                    </div>
                  )}
                  <div className="flex items-center gap-1.5">
                    <Input
                      value={oauthPaste[sv.id] || ''}
                      onChange={(e) => setOauthPaste((prev) => ({ ...prev, [sv.id]: e.target.value }))}
                      placeholder="粘贴回调 URL 或 code"
                      className="flex-1 font-mono text-xs"
                    />
                    <Button size="sm" disabled={busyId === sv.id || !(oauthPaste[sv.id] || '').trim()} onClick={() => void handleOAuthComplete(sv)}>
                      完成授权
                    </Button>
                  </div>
                  <details>
                    <summary className="cursor-pointer text-[11px] text-[var(--text-muted)]">
                      手动 OAuth 配置（自动发现失败时填写）
                    </summary>
                    <div className="mt-1.5 grid gap-1.5 sm:grid-cols-2">
                      <Input placeholder="Client ID" className="font-mono text-xs" value={cfg.client_id}
                        onChange={(e) => setOauthCfg((p) => ({ ...p, [sv.id]: { ...cfg, client_id: e.target.value } }))} />
                      <Input placeholder="Scopes（空格分隔）" className="font-mono text-xs" value={cfg.scopes}
                        onChange={(e) => setOauthCfg((p) => ({ ...p, [sv.id]: { ...cfg, scopes: e.target.value } }))} />
                      <Input placeholder="授权端点 auth_url" className="font-mono text-xs" value={cfg.auth_url}
                        onChange={(e) => setOauthCfg((p) => ({ ...p, [sv.id]: { ...cfg, auth_url: e.target.value } }))} />
                      <Input placeholder="令牌端点 token_url" className="font-mono text-xs" value={cfg.token_url}
                        onChange={(e) => setOauthCfg((p) => ({ ...p, [sv.id]: { ...cfg, token_url: e.target.value } }))} />
                    </div>
                    <div className="mt-1.5 flex justify-end">
                      <Button variant="secondary" size="sm" onClick={() => void handleOAuthConfig(sv)}>
                        保存 OAuth 配置
                      </Button>
                    </div>
                  </details>
                </div>
              )}

              {sv.tools.length > 0 ? (
                <div className="space-y-1">
                  {sv.tools.map((t) => (
                    <div key={t.name} className="flex items-center justify-between gap-2">
                      <span
                        className={cn(
                          'min-w-0 truncate font-mono text-[11px]',
                          t.perm === 'disabled' ? 'text-[var(--text-muted)] line-through' : 'text-[var(--text-secondary)]'
                        )}
                        title={t.exposed_to_model ? '已暴露给模型' : '未暴露给模型'}
                      >
                        {t.name}
                        {!t.exposed_to_model && t.perm !== 'disabled' && (
                          <span className="ml-1 font-sans text-[10px] text-[var(--text-muted)]">（服务未运行）</span>
                        )}
                      </span>
                      <div className="flex shrink-0 overflow-hidden rounded-md border border-[var(--border-subtle)]">
                        {PERM_OPTIONS.map((opt) => (
                          <button
                            key={opt.value}
                            title={opt.title}
                            onClick={() => void handlePerm(sv, t.name, opt.value)}
                            className={cn(
                              'flex items-center gap-1 px-1.5 py-0.5 text-[10px] transition-colors',
                              t.perm === opt.value
                                ? opt.value === 'disabled'
                                  ? 'bg-[var(--danger)]/15 text-[var(--danger)]'
                                  : opt.value === 'enabled'
                                    ? 'bg-[var(--success)]/15 text-[var(--success)]'
                                    : 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                                : 'bg-[var(--bg-surface)] text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                            )}
                          >
                            {opt.icon}
                            {opt.label}
                          </button>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="text-[11px] text-[var(--text-muted)]">
                  尚未发现工具（启动服务后在此逐个设置权限）。
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}
