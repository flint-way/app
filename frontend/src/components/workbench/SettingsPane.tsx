import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import type { PermissionMode } from '@/lib/types';

export function SettingsPane() {
  const { theme, setTheme, settings, updateSettings } = useUIStore();
  const { permissionMode, setPermissionMode, hostAvailable } = useWorkbenchStore();
  const [petVisible, setPetVisible] = useState(false);
  const [petBubble, setPetBubble] = useState(true);

  useEffect(() => {
    void api
      .getPetState()
      .then((res) => {
        if (res?.state) {
          setPetVisible(Boolean(res.state.visible));
          setPetBubble(Boolean(res.state.bubble_enabled));
        }
      })
      .catch(() => {});
  }, []);

  const scale = Number(settings.scale || 1);

  return (
    <div className="space-y-5">
      <div className="space-y-2.5">
        <div className="text-xs font-semibold text-[var(--text-primary)]">外观</div>
        <div className="flex items-center justify-between text-xs">
          <span className="text-[var(--text-secondary)]">主题</span>
          <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
            {(['dark', 'light'] as const).map((t) => (
              <button
                key={t}
                type="button"
                onClick={() => setTheme(t)}
                className={cn(
                  'rounded px-2.5 py-1 text-[11px] cursor-pointer',
                  theme === t
                    ? 'bg-[var(--accent)] text-[var(--accent-fg)] font-medium'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                {t === 'dark' ? '深色' : '浅色'}
              </button>
            ))}
          </div>
        </div>

        <div className="flex items-center justify-between text-xs">
          <span className="text-[var(--text-secondary)]">界面字号</span>
          <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
            {[
              { v: 0.9, l: '小' },
              { v: 1, l: '标准' },
              { v: 1.15, l: '大' },
            ].map((item) => (
              <button
                key={item.v}
                type="button"
                onClick={() => updateSettings({ scale: item.v })}
                className={cn(
                  'rounded px-2.5 py-1 text-[11px] cursor-pointer',
                  scale === item.v
                    ? 'bg-[var(--accent)] text-[var(--accent-fg)] font-medium'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                {item.l}
              </button>
            ))}
          </div>
        </div>

        <div className="flex items-center justify-between text-xs">
          <span className="text-[var(--text-secondary)]">减少动效</span>
          <Switch
            checked={Boolean(settings.reduceMotion)}
            onCheckedChange={(checked) => updateSettings({ reduceMotion: checked })}
          />
        </div>

        <div className="flex items-center justify-between gap-4 text-xs">
          <div>
            <div className="text-[var(--text-secondary)]">开发者模式（高级调试工作台）</div>
            <div className="text-[10px] text-[var(--text-muted)]">
              默认关闭以保持极简个人助手视图；开启后显示终端、时间旅行、轨迹回放、风控权限与指标面板
            </div>
          </div>
          <Switch
            checked={Boolean(settings.proMode)}
            onCheckedChange={(checked) => updateSettings({ proMode: checked })}
          />
        </div>

        <div className="flex items-center justify-between gap-4 text-xs">
          <div>
            <div className="text-[var(--text-secondary)]">桌面动漫伴侣（Flint 酱）</div>
            <div className="text-[10px] text-[var(--text-muted)]">
              透明置顶悬浮小窗，随思考、翻看文件、执行与待审批实时切换动作
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                void api.togglePet().then((res) => {
                  if (!res.ok) {
                    toast.error(res.error || '召唤失败');
                    return;
                  }
                  setPetVisible(Boolean(res.visible));
                  toast.success(res.visible ? '已召唤桌面动漫伴侣' : '已隐藏桌面动漫伴侣');
                });
              }}
            >
              {petVisible ? '隐藏伴侣' : '召唤伴侣'}
            </Button>
            <Switch
              checked={petBubble}
              onCheckedChange={(checked) => {
                setPetBubble(checked);
                void api.updatePetConfig({ bubble_enabled: checked });
              }}
            />
          </div>
        </div>
      </div>

      <div className="space-y-2.5">
        <div className="text-xs font-semibold text-[var(--text-primary)]">执行</div>
        <div className="flex items-center justify-between text-xs">
          <span className="text-[var(--text-secondary)]">默认权限模式</span>
          <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
            {(
              [
                ['readonly', '只读'],
                ['ask', '审批'],
                ['fast', '快速'],
                ['auto', '自动'],
              ] as Array<[PermissionMode, string]>
            ).map(([m, label]) => (
              <button
                key={m}
                type="button"
                onClick={() => {
                  updateSettings({ defaultPerm: m });
                  void setPermissionMode(m);
                }}
                className={cn(
                  'rounded px-2 py-1 text-[11px] cursor-pointer',
                  (settings.defaultPerm || permissionMode) === m
                    ? 'bg-[var(--accent)] text-[var(--accent-fg)] font-medium'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                )}
              >
                {label}
              </button>
            ))}
          </div>
        </div>
      </div>

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">快捷键</div>
        <div className="space-y-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 text-xs">
          {[
            ['命令面板', 'Ctrl+Shift+P'],
            ['新建会话', 'Ctrl+K'],
            ['切换左栏', 'Ctrl+B'],
            ['发送', 'Enter'],
            ['引用文件 / 指令', '@ / /'],
          ].map(([k, v]) => (
            <div key={k} className="flex items-center justify-between">
              <span className="text-[var(--text-secondary)]">{k}</span>
              <kbd className="rounded border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px]">
                {v}
              </kbd>
            </div>
          ))}
        </div>
      </div>

      <div className="space-y-2">
        <div className="text-xs font-semibold text-[var(--text-primary)]">桌面增强</div>
        <div className="space-y-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-2.5 text-xs">
          {[
            '全局快捷键呼出 (Alt+Space) 与窗口置顶',
            '审批 / 完工 Windows 原生系统通知',
            '零拷贝本地文件/文件夹拖拽 (EnableFileDrop)',
            'VSCode 行级跳转、剪贴板速问与多窗口',
            '实时文件监听与内嵌桌面终端',
            'Windows 11 Mica 原生毛玻璃材质',
            '无边框窗口、系统托盘与工作区记忆',
          ].map((item) => (
            <div key={item} className="flex items-center justify-between">
              <span className="text-[var(--text-secondary)]">{item}</span>
              <Badge variant={hostAvailable ? 'success' : 'default'}>
                {hostAvailable ? '已启用' : '仅桌面端'}
              </Badge>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
