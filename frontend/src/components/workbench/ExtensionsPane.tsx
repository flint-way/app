import { useState } from 'react';
import { Calendar, Compass, FileText, Globe, Mail } from 'lucide-react';
import { toast } from 'sonner';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/popover';
import { cn } from '@/lib/utils';

const MCP_PRESETS = [
  {
    id: 'web-search',
    name: '联网搜索 (Web Search)',
    desc: '实时检索公开网页与最新资讯，适合事实核查与资料收集',
    icon: <Globe className="h-4 w-4" />,
    guide: '请帮我配置并启用联网搜索 MCP 服务，以便在回答时检索实时网页资料。',
  },
  {
    id: 'browser',
    name: '浏览器助手 (Browser)',
    desc: '自动打开网页、填写表单与提取页面内容',
    icon: <Compass className="h-4 w-4" />,
    guide: '请帮我检查或接入无头浏览器 MCP 扩展，支持网页抓取与自动化操作。',
  },
  {
    id: 'notes',
    name: '本地笔记 (Notes / Obsidian)',
    desc: '读写个人 Markdown 笔记库与知识卡片',
    icon: <FileText className="h-4 w-4" />,
    guide: '请帮我把我的本地笔记目录接入知识库或 MCP 文件服务。',
  },
  {
    id: 'email',
    name: '邮件收发 (Email)',
    desc: '草拟、摘要与整理重要邮件',
    icon: <Mail className="h-4 w-4" />,
    guide: '请帮我生成安全只读优先的邮件 MCP 接入引导配置。',
  },
  {
    id: 'calendar',
    name: '日程日历 (Calendar)',
    desc: '读取今日日程、创建会议提醒与时间规划',
    icon: <Calendar className="h-4 w-4" />,
    guide: '请帮我配置本地或云端日历 MCP 能力，并结合定时任务做每日提醒。',
  },
];

export function ExtensionsPane() {
  const { hiddenExtensions, toggleExtensionHidden, insertIntoComposer, setActiveView } = useUIStore();
  const { tools } = useWorkbenchStore();
  const [enabledPresets, setEnabledPresets] = useState<string[]>(() => {
    try {
      return JSON.parse(localStorage.getItem('flintway_mcp_presets') || '["web-search"]');
    } catch {
      return ['web-search'];
    }
  });

  const togglePreset = (id: string, name: string) => {
    setEnabledPresets((prev) => {
      const next = prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id];
      localStorage.setItem('flintway_mcp_presets', JSON.stringify(next));
      toast.success(next.includes(id) ? `已启用 ${name}` : `已停用 ${name}`);
      return next;
    });
  };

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

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">一键能力预设 (No-Code MCP Hub)</div>
        <div className="space-y-1.5">
          {MCP_PRESETS.map((p) => {
            const on = enabledPresets.includes(p.id);
            return (
              <div
                key={p.id}
                className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5"
              >
                <div className="flex min-w-0 items-start gap-2">
                  <div className="mt-0.5 shrink-0 text-[var(--text-secondary)]">{p.icon}</div>
                  <div className="min-w-0">
                    <div className="text-xs font-medium text-[var(--text-primary)]">{p.name}</div>
                    <div className="text-[11px] text-[var(--text-muted)]">{p.desc}</div>
                  </div>
                </div>
                <div className="flex items-center gap-2 shrink-0">
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      insertIntoComposer(p.guide);
                      setActiveView('chat');
                      toast.info('已填入配置向导提示词');
                    }}
                  >
                    向导
                  </Button>
                  <Switch checked={on} onCheckedChange={() => togglePreset(p.id, p.name)} />
                </div>
              </div>
            );
          })}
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
