import { useCallback, useEffect, useState } from 'react';
import { Calendar, Compass, FileText, Globe, Mail, Play, Plus, Square, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type {
  ExtensionToolItem,
  MCPPresetSpec,
  MCPServerStatus,
  RuntimeCheckResult,
} from '@/lib/types';
import { useUIStore } from '@/store/useFlintwayStore';
import { McpEcoSection } from '@/components/workbench/McpEcoSection';
import { McpSecuritySection } from '@/components/workbench/McpSecuritySection';
import { McpErrorDetail } from '@/components/workbench/McpErrorDetail';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

// 邮件/浏览器没有原生工具，统一走 MCP 预设；这里把启用路径写在卡片上，
// 用户不用猜、助理也不会误报「做不了」。
const PRESET_SETUP_HINTS: Record<string, string> = {
  browser:
    '浏览器走 MCP 预设（Playwright）：点「安装并启动」即可，需本机有 Node.js（npx），首次启动会下载；运行后回对话让助理打开网页。',
  'mail-calendar':
    '邮件走 MCP 预设（IMAP/SMTP）：点「配置并安装」填邮箱授权码（不是登录密码），需本机有 uvx；运行后回对话让助理查邮件。',
};

const PRESET_ICONS: Record<string, React.ReactNode> = {
  globe: <Globe className="h-4 w-4" />,
  compass: <Compass className="h-4 w-4" />,
  'file-text': <FileText className="h-4 w-4" />,
  mail: <Mail className="h-4 w-4" />,
  calendar: <Calendar className="h-4 w-4" />,
};

export function ExtensionsPane() {
  const { toggleExtensionHidden, insertIntoComposer, setActiveView } = useUIStore();
  const [runtimes, setRuntimes] = useState<RuntimeCheckResult | null>(null);
  const [presets, setPresets] = useState<MCPPresetSpec[]>([]);
  const [servers, setServers] = useState<MCPServerStatus[]>([]);
  const [tools, setTools] = useState<ExtensionToolItem[]>([]);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [envFormId, setEnvFormId] = useState<string | null>(null);
  const [envValues, setEnvValues] = useState<Record<string, string>>({});
  const [loadError, setLoadError] = useState<unknown>(null);

  const [showCustom, setShowCustom] = useState(false);
  const [customName, setCustomName] = useState('');
  const [customTransport, setCustomTransport] = useState<'stdio' | 'http'>('stdio');
  const [customCmd, setCustomCmd] = useState('npx');
  const [customArgs, setCustomArgs] = useState('');
  const [customURL, setCustomURL] = useState('');
  const [customToken, setCustomToken] = useState('');
  const [customEnv, setCustomEnv] = useState('');

  const loadAll = useCallback(async () => {
    try {
      const [mcpRes, extRes] = await Promise.all([
        api.getMCPServers(),
        api.getExtensions(),
      ]);
      setRuntimes(mcpRes.runtimes);
      setPresets(mcpRes.presets || []);
      setServers(mcpRes.servers || []);
      setTools(extRes.tools || []);
      setLoadError(null);
    } catch (e) {
      setLoadError(e);
    }
  }, []);

  useEffect(() => {
    void loadAll();
    return onWailsEvent('workbench:mcp_status', () => {
      void loadAll();
    });
  }, [loadAll]);

  const handleInstallPreset = async (p: MCPPresetSpec, env?: Record<string, string>) => {
    setBusyId(p.id);
    try {
      const res = await api.installMCPPreset(p.id, env);
      if (res.ok) setEnvFormId(null);
      if (res.ok) {
        toast.success(`已安装并启动 ${p.name}（挂载 ${res.server?.tools_count || 0} 个工具）`);
      } else {
        // 自检失败：toast 给人话原因+修复，详情日志在下方服务卡片展开。
        toast.warning(
          `已安装 ${p.name}，但启动自检未通过：${res.self_check?.error || res.error || '请检查本机运行时环境'}`
        );
      }
      await loadAll();
    } catch (e) {
      toast.error('操作失败: ' + (e as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleStart = async (id: string) => {
    setBusyId(id);
    try {
      const res = await api.startMCPServer(id);
      toast.success(`已启动服务（挂载 ${res.server?.tools_count || 0} 个工具）`);
      await loadAll();
    } catch (e) {
      toast.error('启动失败: ' + (e as Error).message);
      await loadAll();
    } finally {
      setBusyId(null);
    }
  };

  const handleStop = async (id: string) => {
    setBusyId(id);
    try {
      await api.stopMCPServer(id);
      toast.success('已停止 MCP 服务');
      await loadAll();
    } catch (e) {
      toast.error('停止失败: ' + (e as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      const res = await api.deleteMCPServer(id);
      if (res.error) throw new Error(res.error);
      toast.success('已移除 MCP 服务');
      await loadAll();
    } catch (e) {
      toast.error('移除失败: ' + (e as Error).message);
    }
  };

  const handleAddCustom = async () => {
    if (!customName.trim()) return;
    try {
      const res = await api.upsertMCPServer({
        name: customName.trim(),
        transport: customTransport,
        command: customTransport === 'stdio' ? customCmd.trim() : undefined,
        args:
          customTransport === 'stdio'
            ? customArgs
                .split(/\s+/)
                .map((x) => x.trim())
                .filter(Boolean)
            : undefined,
        url: customTransport === 'http' ? customURL.trim() : undefined,
        token: customTransport === 'http' && customToken.trim() ? customToken.trim() : undefined,
        env:
          customTransport === 'stdio' && customEnv.trim()
            ? Object.fromEntries(
                customEnv
                  .split(/\n+/)
                  .map((line) => line.trim())
                  .filter((line) => line.includes('='))
                  .map((line) => {
                    const i = line.indexOf('=');
                    return [line.slice(0, i).trim(), line.slice(i + 1).trim()];
                  })
                  .filter(([k]) => k)
              )
            : undefined,
      });
      if (res.error) throw new Error(res.error);
      setCustomName('');
      setCustomArgs('');
      setCustomURL('');
      setCustomToken('');
      setCustomEnv('');
      setShowCustom(false);
      toast.success('已添加自定义 MCP 服务');
      await loadAll();
    } catch (e) {
      toast.error('添加失败: ' + (e as Error).message);
    }
  };

  const handleToggleTool = (name: string) => {
    setTools((prev) =>
      prev.map((t) => (t.name === name ? { ...t, hidden: !t.hidden } : t))
    );
    toggleExtensionHidden(name);
  };

  return (
    <div className="space-y-4">
      <PaneLoadError error={loadError} onRetry={() => void loadAll()} label="加载扩展/MCP 失败" />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="text-xs font-semibold text-[var(--text-primary)]">标准 MCP 能力中心</div>
          <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
            Go 进程管理器直接拉起 stdio / Streamable HTTP MCP 服务并热插拔工具
          </div>
        </div>
        {runtimes && (
          <div className="flex flex-wrap items-center gap-1.5">
            {([
              ['node', runtimes.node.available],
              ['npx', runtimes.npx.available],
              ['python', runtimes.python.available],
              ['uvx', runtimes.uvx.available],
            ] as const).map(([label, ok]) => (
              <Badge key={label} variant={ok ? 'success' : 'default'}>
                {label}: {ok ? '就绪' : '未安装'}
              </Badge>
            ))}
          </div>
        )}
      </div>

      {/* E2 四防线：常驻红字 + 开发者模式 + 逐连接器授权/首次确认 */}
      <McpSecuritySection onChanged={() => void loadAll()} />

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">一键标准 MCP 预设</div>
        <div className="space-y-1.5">
          {presets.map((p) => {
            const busy = busyId === p.id || (p.server_id && busyId === p.server_id);
            const setupHint = PRESET_SETUP_HINTS[p.id];
            const runtimeMissing =
              runtimes &&
              ((p.command === 'npx' && !runtimes.npx.available) ||
                (p.command === 'uvx' && !runtimes.uvx.available));
            const needsEnvForm = p.id === 'mail-calendar' && !p.running;
            return (
              <div
                key={p.id}
                className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5"
              >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-start gap-2">
                  <div className="mt-0.5 shrink-0 text-[var(--text-secondary)]">
                    {PRESET_ICONS[p.icon] || <Globe className="h-4 w-4" />}
                  </div>
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span className="text-xs font-medium text-[var(--text-primary)]">{p.name}</span>
                      <Badge>{p.command}</Badge>
                      {p.running && <Badge variant="success">运行中</Badge>}
                    </div>
                    <div className="text-[11px] text-[var(--text-muted)]">{p.desc}</div>
                  </div>
                </div>
                <div className="flex items-center gap-1.5 shrink-0">
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      if (!p.running) {
                        toast.warning(
                          `「${p.name}」还没启用：先点右侧${needsEnvForm ? '「配置并安装」填好授权码' : '「安装并启动」'}，运行后再回对话试用`
                        );
                        return;
                      }
                      insertIntoComposer(p.guide);
                      setActiveView('chat');
                    }}
                  >
                    试用
                  </Button>
                  {p.installed && p.server_id ? (
                    p.running ? (
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={Boolean(busy)}
                        onClick={() => void handleStop(p.server_id!)}
                      >
                        <Square className="h-3 w-3 mr-1" /> 停止
                      </Button>
                    ) : (
                      <Button
                        size="sm"
                        disabled={Boolean(busy)}
                        onClick={() => void handleStart(p.server_id!)}
                      >
                        <Play className="h-3 w-3 mr-1" /> 启动
                      </Button>
                    )
                  ) : needsEnvForm ? (
                    <Button
                      size="sm"
                      disabled={Boolean(busy)}
                      onClick={() => setEnvFormId(envFormId === p.id ? null : p.id)}
                    >
                      配置并安装
                    </Button>
                  ) : (
                    <Button
                      size="sm"
                      disabled={Boolean(busy)}
                      onClick={() => void handleInstallPreset(p)}
                    >
                      安装并启动
                    </Button>
                  )}
                </div>
              </div>
              {setupHint && !p.running && (
                <div className="mt-1.5 text-[11px] leading-relaxed text-[var(--text-muted)]">
                  {setupHint}
                  {runtimeMissing && (
                    <span className="text-[var(--warning)]">
                      {' '}
                      当前未检测到 {p.command}，请先安装{p.command === 'npx' ? ' Node.js' : ' uv（提供 uvx）'}再启用。
                    </span>
                  )}
                </div>
              )}
              {needsEnvForm && envFormId === p.id && (
                <div className="mt-2 space-y-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-2">
                  {(p.env_keys || []).map((k) => (
                    <label key={k} className="flex items-center gap-2 text-[11px] text-[var(--text-secondary)]">
                      <span className="w-24 shrink-0 font-mono">{k}</span>
                      <Input
                        type={k.includes('PASS') ? 'password' : 'text'}
                        value={envValues[k] || ''}
                        onChange={(e) => setEnvValues((prev) => ({ ...prev, [k]: e.target.value }))}
                        placeholder={
                          k === 'IMAP_HOST'
                            ? '如 imap.qq.com / imap.gmail.com / imap.163.com'
                            : k === 'IMAP_USER'
                              ? '邮箱地址'
                              : '邮箱授权码（不是登录密码）'
                        }
                        className="h-7 flex-1 text-xs"
                      />
                    </label>
                  ))}
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] text-[var(--text-muted)]">
                      授权码在邮箱设置→POP3/IMAP 里生成；凭据加密落盘，不回显。
                    </span>
                    <Button
                      size="sm"
                      disabled={Boolean(busy)}
                      onClick={() => {
                        const env = Object.fromEntries(
                          (p.env_keys || []).map((k) => [k, (envValues[k] || '').trim()])
                        );
                        if (Object.values(env).some((v) => !v)) {
                          toast.warning('请填完 IMAP_HOST / IMAP_USER / IMAP_PASS 再安装');
                          return;
                        }
                        void handleInstallPreset(p, env);
                      }}
                    >
                      保存并启动
                    </Button>
                  </div>
                </div>
              )}
              </div>
            );
          })}
        </div>
      </div>

      {/* MCP 生态：市场 / OAuth / 工具权限 / 健康重连 */}
      <McpEcoSection />

      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <div className="text-xs font-semibold text-[var(--text-primary)]">已配置 MCP 服务 ({servers.length})</div>
          <Button variant="secondary" size="sm" onClick={() => setShowCustom((v) => !v)}>
            <Plus className="h-3.5 w-3.5 mr-1" /> 自定义服务
          </Button>
        </div>

        {showCustom && (
          <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2">
            <div className="flex items-center gap-2">
              <Input
                value={customName}
                onChange={(e) => setCustomName(e.target.value)}
                placeholder="服务名称，如：GitHub MCP"
                className="flex-1"
              />
              <select
                value={customTransport}
                onChange={(e) => setCustomTransport(e.target.value as 'stdio' | 'http')}
                className="h-8 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 text-xs text-[var(--text-primary)]"
              >
                <option value="stdio">stdio 子进程</option>
                <option value="http">Streamable HTTP</option>
              </select>
            </div>
            {customTransport === 'stdio' ? (
              <div className="flex items-center gap-2">
                <Input
                  value={customCmd}
                  onChange={(e) => setCustomCmd(e.target.value)}
                  placeholder="命令（npx / uvx）"
                  className="w-28 font-mono text-xs"
                />
                <Input
                  value={customArgs}
                  onChange={(e) => setCustomArgs(e.target.value)}
                  placeholder="参数（空格分隔，如 -y @modelcontextprotocol/server-github）"
                  className="flex-1 font-mono text-xs"
                />
              </div>
            ) : (
              <Input
                value={customURL}
                onChange={(e) => setCustomURL(e.target.value)}
                placeholder="https://example.com/mcp"
                className="font-mono text-xs"
              />
            )}
            {customTransport === 'http' ? (
              <Input
                type="password"
                value={customToken}
                onChange={(e) => setCustomToken(e.target.value)}
                placeholder="Bearer 令牌（可选，保存后不再回显）"
                className="font-mono text-xs"
              />
            ) : (
              <textarea
                value={customEnv}
                onChange={(e) => setCustomEnv(e.target.value)}
                placeholder={'环境变量（可选，每行 KEY=VALUE，保存后只显示键名）'}
                rows={2}
                className="w-full rounded-md border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-2 py-1.5 font-mono text-xs text-[var(--text-primary)]"
              />
            )}
            {customTransport === 'stdio' && (
              <div className="text-[11px] text-[var(--warning)]">
                本地 stdio 连接器等同在本机运行外部程序：保存后需在上方「本地连接器安全」开启开发者模式并逐个授权、首次启动再确认，才能运行。
              </div>
            )}
            <div className="flex justify-end gap-1.5">
              <Button variant="ghost" size="sm" onClick={() => setShowCustom(false)}>取消</Button>
              <Button size="sm" onClick={() => void handleAddCustom()}>保存</Button>
            </div>
          </div>
        )}

        {servers.length > 0 && (
          <div className="space-y-1.5">
            {servers.map((sv) => (
              <div
                key={sv.id}
                className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5"
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate text-xs font-medium text-[var(--text-primary)]">{sv.name}</span>
                    <Badge variant={sv.status === 'running' ? 'success' : sv.status === 'error' ? 'danger' : 'default'}>
                      {sv.status === 'running' ? `运行中 · ${sv.tools_count} 工具` : sv.status}
                    </Badge>
                    {sv.has_token && <Badge>已配置令牌</Badge>}
                    {(sv.env_keys || []).map((k) => (
                      <Badge key={k}>{k}</Badge>
                    ))}
                  </div>
                  <div className="mt-0.5 truncate font-mono text-[10px] text-[var(--text-muted)]">
                    {sv.transport === 'http' ? sv.url : `${sv.command} ${(sv.args || []).join(' ')}`}
                  </div>
                  {sv.error && (
                    <div className="mt-0.5">
                      <McpErrorDetail error={sv.error} hint={sv.error_hint} detail={sv.error_detail} />
                    </div>
                  )}
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {sv.status === 'running' ? (
                    <Button variant="secondary" size="sm" disabled={busyId === sv.id} onClick={() => void handleStop(sv.id)}>
                      停止
                    </Button>
                  ) : (
                    <Button size="sm" disabled={busyId === sv.id} onClick={() => void handleStart(sv.id)}>
                      启动
                    </Button>
                  )}
                  <Button variant="ghost" size="sm" onClick={() => void handleDelete(sv.id)}>
                    <Trash2 className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">已挂载工具 ({tools.length})</div>
        {tools.length === 0 ? (
          <div className="text-xs text-[var(--text-muted)]">暂无已注册工具</div>
        ) : (
          tools.map((t) => (
            <div
              key={t.name}
              className={cn(
                'rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 transition-opacity',
                t.hidden && 'opacity-50'
              )}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0">
                  <span className="truncate font-mono text-xs font-semibold text-[var(--text-primary)]">
                    {t.name}
                  </span>
                  <Badge>{t.source}</Badge>
                </div>
                <Button variant="ghost" size="sm" onClick={() => handleToggleTool(t.name)}>
                  {t.hidden ? '显示' : '隐藏'}
                </Button>
              </div>
              <div className="mt-1 text-[11px] text-[var(--text-muted)]">{t.description}</div>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
