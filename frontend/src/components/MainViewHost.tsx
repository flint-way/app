import { useEffect } from 'react';
import { useUIStore } from '@/store/useFlintwayStore';
import type { ActiveView, SettingsSection } from '@/lib/types';
import { TodayHome } from '@/components/TodayHome';
import { SettingsHost } from '@/components/SettingsHost';

/**
 * 中栏非对话视图宿主：今天主页 / 设置。
 * 旧一级视图（指标/安全/剪贴板/知识库/模型/MCP/感知…）入口已收进设置，
 * 这里只做重定向，保证任何旧入口都落到设置对应分类，功能不砍。
 */

const LEGACY_VIEW_SECTION: Partial<Record<ActiveView, SettingsSection>> = {
  personal: 'perception',
  perception: 'perception',
  clipboard: 'advanced',
  schedules: 'automation',
  tasks: 'advanced',
  knowledge: 'perception',
  extensions: 'extensions',
  models: 'model',
  security: 'agent',
  metrics: 'advanced',
};

export function MainViewHost() {
  const { activeView, openSettings } = useUIStore();

  // 旧一级视图入口一律落到设置对应分类（功能不砍，入口收进设置）
  useEffect(() => {
    const section = LEGACY_VIEW_SECTION[activeView];
    if (section) openSettings(section);
  }, [activeView, openSettings]);

  if (activeView === 'chat') return null;
  if (activeView === 'settings') return <SettingsHost />;
  if (activeView === 'today') return <TodayHome />;
  return null;
}
