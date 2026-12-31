// MCP 服务器与生态（市场/OAuth/权限/健康）。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  MCPHealthResponse,
  MCPMarketResponse,
  MCPSecurityDecision,
  MCPSecurityResponse,
  MCPSelfCheck,
  MCPServerStatus,
  MCPServersResponse,
  MCPToolPerm,
} from '../types';

export const mcpApi = {
  // Standard MCP Manager
  getMCPServers: () => request<MCPServersResponse>('GET', '/api/mcp/servers'),
  installMCPPreset: (id: string, env?: Record<string, string>) =>
    request<{ ok: boolean; installed: boolean; error?: string; error_code?: string; error_hint?: string; self_check?: MCPSelfCheck; server: MCPServerStatus }>('POST', `/api/mcp/presets/${encodeURIComponent(id)}/install`, { env: env || {}, auto_start: true }),
  upsertMCPServer: (spec: {
    id?: string;
    name: string;
    transport: string;
    command?: string;
    args?: string[];
    url?: string;
    // 编辑时留空表示保留已存凭据（列表接口不回明文）。
    token?: string;
    env?: Record<string, string>;
    auto_start?: boolean;
  }) =>
    request<{ ok: boolean; server: MCPServerStatus; error?: string }>('POST', '/api/mcp/servers', spec),
  deleteMCPServer: (id: string) =>
    request<{ ok: boolean; id: string; error?: string }>('DELETE', `/api/mcp/servers/${encodeURIComponent(id)}`),
  startMCPServer: (id: string) =>
    request<{ ok: boolean; server: MCPServerStatus }>('POST', `/api/mcp/servers/${encodeURIComponent(id)}/start`),
  stopMCPServer: (id: string) =>
    request<{ ok: boolean; id: string }>('POST', `/api/mcp/servers/${encodeURIComponent(id)}/stop`),
  // MCP 生态：市场 / OAuth / 工具权限 / 健康重连
  getMCPMarket: (refresh = false) =>
    request<MCPMarketResponse>('GET', `/api/mcp/market${refresh ? '?refresh=1' : ''}`),
  setMCPMarketRegistry: (url: string) =>
    request<{ ok: boolean; registry_url: string }>('PUT', '/api/mcp/market/registry', { url }),
  installMCPMarketEntry: (id: string, env?: Record<string, string>) =>
    request<{ ok: boolean; installed: boolean; already?: boolean; error?: string; hint?: string; error_code?: string; self_check?: MCPSelfCheck; server?: MCPServerStatus }>('POST', `/api/mcp/market/${encodeURIComponent(id)}/install`, { env: env || {}, auto_start: true }),
  getMCPHealth: () => request<MCPHealthResponse>('GET', '/api/mcp/health'),
  reconnectMCPServer: (id: string) =>
    request<{ ok: boolean; server: MCPServerStatus }>('POST', `/api/mcp/servers/${encodeURIComponent(id)}/reconnect`),
  setMCPToolPermission: (serverId: string, tool: string, perm: MCPToolPerm) =>
    request<{ ok: boolean; perm: MCPToolPerm; exposed_to_model: boolean; note?: string }>('PUT', `/api/mcp/servers/${encodeURIComponent(serverId)}/tools/${encodeURIComponent(tool)}/permission`, { perm }),
  startMCPOAuth: (id: string) =>
    request<{ ok: boolean; auth_url: string; redirect_uri: string; open_error?: string; error?: string }>('POST', `/api/mcp/servers/${encodeURIComponent(id)}/oauth/start`),
  completeMCPOAuth: (id: string, code: string) =>
    request<{ ok: boolean; connected: boolean; started: boolean; error?: string }>('POST', `/api/mcp/servers/${encodeURIComponent(id)}/oauth/complete`, { code }),
  setMCPOAuthConfig: (
    id: string,
    cfg: { client_id: string; auth_url: string; token_url: string; scopes: string[] }
  ) =>
    request<{ ok: boolean }>('PUT', `/api/mcp/servers/${encodeURIComponent(id)}/oauth/config`, cfg),
  disconnectMCPOAuth: (id: string) =>
    request<{ ok: boolean; note?: string }>('DELETE', `/api/mcp/servers/${encodeURIComponent(id)}/oauth`),
  // E2 安全四防线：开发者模式 / 逐连接器授权 / 首次确认 / 写 scope / 撤销
  getMCPSecurity: () => request<MCPSecurityResponse>('GET', '/api/mcp/security'),
  setMCPDeveloperMode: (enabled: boolean, acknowledgeRisk = false) =>
    request<{ ok: boolean; developer_mode: boolean; error?: string; warning?: string }>(
      'POST',
      '/api/mcp/security/developer-mode',
      { enabled, acknowledge_risk: acknowledgeRisk }
    ),
  authorizeMCPConnector: (id: string) =>
    request<{ ok: boolean; decision: MCPSecurityDecision; error?: string }>(
      'POST',
      `/api/mcp/servers/${encodeURIComponent(id)}/security/authorize`
    ),
  confirmMCPFirstLaunch: (id: string) =>
    request<{ ok: boolean; decision: MCPSecurityDecision; error?: string }>(
      'POST',
      `/api/mcp/servers/${encodeURIComponent(id)}/security/confirm-first-launch`
    ),
  setMCPWriteScope: (id: string, authorized: boolean) =>
    request<{ ok: boolean; decision: MCPSecurityDecision; error?: string }>(
      'POST',
      `/api/mcp/servers/${encodeURIComponent(id)}/security/write-scope`,
      { authorized }
    ),
  revokeMCPConnector: (id: string) =>
    request<{ ok: boolean; decision: MCPSecurityDecision; error?: string }>(
      'POST',
      `/api/mcp/servers/${encodeURIComponent(id)}/security/revoke`
    ),
};
