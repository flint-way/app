// E2 四防线纯逻辑：把后端 decision 映射成 UI 状态与下一步动作。
// 组件只渲染，这里可单测（tests/mcp-security.test.mjs 镜像断言）。
import type { MCPSecurityConnector } from './types';

export type SecurityAction =
  | 'enable_developer_mode'
  | 'authorize_connector'
  | 'confirm_first_launch'
  | 'authorize_write_scope'
  | 'none';

export interface ConnectorSecurityView {
  /** 是否受四防线约束（第三方本地 stdio）；内置预设/远程不走。 */
  gated: boolean;
  /** 状态标签文案。 */
  label: string;
  tone: 'danger' | 'warning' | 'success' | 'default';
  /** 下一步可点动作（none=无需动作或只能改配置）。 */
  action: SecurityAction;
  actionLabel: string;
  /** 已授权可撤销。 */
  canRevoke: boolean;
}

export function connectorSecurityView(c: MCPSecurityConnector): ConnectorSecurityView {
  const gated = c.transport === 'stdio' && c.origin !== 'builtin_preset';
  const canRevoke = Boolean(c.grant?.authorized || c.grant?.write_scope_authorized);
  if (!gated) {
    if (c.transport === 'http' && (c.pending_write_scopes?.length ?? 0) > 0) {
      return {
        gated, label: '只读（写权限待授权）', tone: 'warning',
        action: 'authorize_write_scope', actionLabel: '授权写权限', canRevoke,
      };
    }
    return {
      gated,
      label: c.transport === 'http' ? '远程服务' : '官方内置',
      tone: 'default', action: 'none', actionLabel: '', canRevoke,
    };
  }
  if (c.decision.allowed) {
    return {
      gated, label: '已授权 · 高风险', tone: 'danger',
      action: 'none', actionLabel: '', canRevoke,
    };
  }
  switch (c.decision.requires) {
    case 'enable_developer_mode':
      return { gated, label: '已拦截 · 开发者模式未开', tone: 'warning', action: 'enable_developer_mode', actionLabel: '开启开发者模式', canRevoke };
    case 'authorize_connector':
      return { gated, label: '已拦截 · 未授权', tone: 'warning', action: 'authorize_connector', actionLabel: '单独授权此连接器', canRevoke };
    case 'confirm_first_launch':
      return { gated, label: '待首次启动确认', tone: 'warning', action: 'confirm_first_launch', actionLabel: '确认首次启动', canRevoke };
    default:
      return { gated, label: '已拦截', tone: 'danger', action: 'none', actionLabel: '', canRevoke };
  }
}

/** 常驻红字是否展示：后端 banner 为准，前端不自行推断。 */
export function bannerVisible(banner?: { visible: boolean }): boolean {
  return Boolean(banner?.visible);
}
