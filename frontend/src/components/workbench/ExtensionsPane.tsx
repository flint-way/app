import { toast } from 'sonner';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';

export function ExtensionsPane() {
  const { hiddenExtensions, toggleExtensionHidden, insertIntoComposer } = useUIStore();
  const { tools } = useWorkbenchStore();

  const handleCreatePrompt = () => {
    insertIntoComposer(
      '请基于现有 tool.Tool 接口，帮我设计一个新的内置插件：说明用途、入参 JSON schema、执行逻辑、风险等级，以及需要写进 tools_config.json 的配置项。'
    );
    toast.success('已填入创造模式提示词，可修改后发送');
  };

  return (
    <div className="space-y-4">
      <div>
        <div className="text-xs font-semibold text-[var(--text-primary)]">扩展与插件</div>
        <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
          能力即插件 · 开关仅影响本地视图
        </div>
      </div>

      <div className="rounded-lg border border-[var(--accent)]/30 bg-[var(--accent-soft)] p-3 space-y-2">
        <div className="text-xs font-semibold text-[var(--accent-hover)]">创造模式</div>
        <div className="text-[11px] text-[var(--text-secondary)]">
          像聊天一样描述你想要的插件，让 Flintway 给出实现方案
        </div>
        <Button size="sm" onClick={handleCreatePrompt}>
          生成扩展方案
        </Button>
      </div>

      <div className="space-y-2">
        {tools.length === 0 ? (
          <div className="text-xs text-[var(--text-muted)]">暂无已注册工具</div>
        ) : (
          tools.map((t) => {
            const src = /^mcp[_.]/i.test(t.name)
              ? 'MCP'
              : /^(sub_?agent|agent_|spawn)/i.test(t.name)
              ? '子代理'
              : '内置';
            const off = hiddenExtensions.includes(t.name);
            return (
              <div
                key={t.name}
                className={cn(
                  'rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 transition-opacity',
                  off && 'opacity-50'
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-1.5 min-w-0">
                    <span className="truncate font-mono text-xs font-semibold text-[var(--text-primary)]">
                      {t.name}
                    </span>
                    <Badge>{src}</Badge>
                  </div>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => toggleExtensionHidden(t.name)}
                  >
                    {off ? '显示' : '隐藏'}
                  </Button>
                </div>
                <div className="mt-1 text-[11px] text-[var(--text-muted)]">{t.description}</div>
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
