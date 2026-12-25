import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import type { PermissionMode } from '@/lib/types';

const PERM_CARDS: Array<{ mode: PermissionMode; title: string; desc: string }> = [
  {
    mode: 'readonly',
    title: '只读模式 (Read-Only)',
    desc: '拦截所有写入文件与命令执行工具，仅允许分析与检索。',
  },
  {
    mode: 'ask',
    title: '人工审批 (Ask)',
    desc: '高风险操作悬浮条审批，支持单次放行或本会话始终允许。',
  },
  {
    mode: 'fast',
    title: '快速审查 (Fast)',
    desc: '非高危操作首次确认后本会话自动放行；极高危（L2）仍逐次审批。',
  },
  {
    mode: 'auto',
    title: '自动放行 (Auto)',
    desc: '跳过人工确认，高风险工具直接执行（极高危仍逐次确认）。',
  },
];

export function PermissionsPane() {
  const {
    permissionMode,
    setPermissionMode,
    fastL1Granted,
    grantFastL1,
    sessionAllowed,
    clearAllowlist,
    riskyTools,
  } = useWorkbenchStore();

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">执行权限模式</div>
        <div className="grid gap-2">
          {PERM_CARDS.map((c) => {
            const active = permissionMode === c.mode;
            return (
              <button
                key={c.mode}
                type="button"
                onClick={() => void setPermissionMode(c.mode)}
                className={cn(
                  'rounded-lg border p-2.5 text-left transition-colors cursor-pointer',
                  active
                    ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-base)] hover:bg-[var(--bg-hover)]'
                )}
              >
                <div className="text-xs font-medium text-[var(--text-primary)]">{c.title}</div>
                <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">{c.desc}</div>
              </button>
            );
          })}
        </div>
      </div>

      <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2">
        <div className="flex items-center justify-between">
          <span className="text-xs font-semibold text-[var(--text-primary)]">快速放行（会话级）</span>
          <Badge variant={fastL1Granted ? 'success' : 'default'}>
            {fastL1Granted ? '已放行' : '未放行'}
          </Badge>
        </div>
        <div className="text-[11px] text-[var(--text-muted)]">
          放行本会话全部 L1 非高危操作，无需逐次确认；极高危 L2 仍强制逐次审批，禁止类 L3 继续拦截。
        </div>
        <Button size="sm" onClick={() => void grantFastL1()} disabled={fastL1Granted}>
          {fastL1Granted ? '本会话已放行非高危' : '一键放行全部非高危'}
        </Button>
      </div>

      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <span className="text-xs font-semibold text-[var(--text-primary)]">本会话已免审批白名单</span>
          <Button variant="ghost" size="sm" onClick={() => void clearAllowlist()}>
            重置
          </Button>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {sessionAllowed.length === 0 ? (
            <span className="text-[11px] text-[var(--text-muted)]">暂无</span>
          ) : (
            sessionAllowed.map((t) => (
              <Badge key={t} variant="accent" className="font-mono">
                {t}
              </Badge>
            ))
          )}
        </div>
      </div>

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">受控高风险工具</div>
        <div className="flex flex-wrap gap-1.5">
          {riskyTools.length === 0 ? (
            <span className="text-[11px] text-[var(--text-muted)]">暂无</span>
          ) : (
            riskyTools.map((t) => (
              <Badge key={t} variant="warning" className="font-mono">
                {t}
              </Badge>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
