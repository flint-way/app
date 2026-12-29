import React, { useEffect, useState } from 'react';
import {
  ArrowLeft,
  BellRing,
  Blocks,
  Bot,
  Clock,
  Cpu,
  Eye,
  Keyboard,
  Palette,
  Rabbit,
  Settings,
  SlidersHorizontal,
  Wrench,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import type { PermissionMode, SettingsSection } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/popover';
import { ModelsPane } from '@/components/workbench/ModelsPane';
import { PermissionsPane } from '@/components/workbench/PermissionsPane';
import { PerceptionPane } from '@/components/workbench/PerceptionPane';
import { PersonalPane } from '@/components/workbench/PersonalPane';
import { AutomationPane } from '@/components/workbench/AutomationPane';
import { SchedulesPane } from '@/components/workbench/SchedulesPane';
import { ExtensionsPane } from '@/components/workbench/ExtensionsPane';
import { ToolsPane } from '@/components/workbench/ToolsPane';
import { ClipboardPane } from '@/components/workbench/ClipboardPane';
import { LocalKnowledgeSection } from '@/components/workbench/LocalKnowledgeSection';
import { ConfigPane } from '@/components/workbench/ConfigPane';
import { MetricsPane } from '@/components/workbench/MetricsPane';
import { TasksPane } from '@/components/workbench/TasksPane';
import {
  BackgroundTasksSection,
  CacheStatsSection,
  ExperiencesSection,
  ModelHealthSection,
  PlatformCapabilitiesCard,
} from '@/components/workbench/SettingsSections';

/**
 * 完整设置：分类导航 + 内容区。不常用功能全部收进这里（功能不砍）：
 * 指标、安全、任务观测、剪贴板、知识库、模型中心、MCP 管理、感知面板
 * 都从一级导航移除，入口在对应分类内。所有偏好落 settings.json。
 */
const SECTIONS: Array<{ id: SettingsSection; label: string; icon: React.ReactNode; desc: string }> = [
  { id: 'general', label: '通用', icon: <Settings className="h-4 w-4" />, desc: '打开默认进哪、开机自启、新手引导' },
  { id: 'model', label: '模型', icon: <Cpu className="h-4 w-4" />, desc: '助理的大脑：选模型、填密钥、看健康状态' },
  { id: 'agent', label: '助理行为', icon: <Bot className="h-4 w-4" />, desc: '做事前要不要先问你、主人模式、自动反问' },
  { id: 'proactive', label: '主动唤醒', icon: <BellRing className="h-4 w-4" />, desc: '晨报、提醒、免打扰时段' },
  { id: 'perception', label: '感知与记忆', icon: <Eye className="h-4 w-4" />, desc: '它能感知什么、记住什么、知识库' },
  { id: 'automation', label: '自动化', icon: <Clock className="h-4 w-4" />, desc: '定时任务、事件触发、配方' },
  { id: 'extensions', label: '扩展 / MCP', icon: <Blocks className="h-4 w-4" />, desc: '给助理加本事：工具与外部服务' },
  { id: 'pet', label: '桌宠', icon: <Rabbit className="h-4 w-4" />, desc: '桌面上的余烬球小伙伴' },
  { id: 'appearance', label: '外观', icon: <Palette className="h-4 w-4" />, desc: '主题、字号、动效、高级模式' },
  { id: 'shortcuts', label: '快捷键', icon: <Keyboard className="h-4 w-4" />, desc: '键盘操作，可改' },
  { id: 'advanced', label: '高级', icon: <Wrench className="h-4 w-4" />, desc: '指标、任务观测、剪贴板、安全细节、配置文件' },
];

function Card({ title, desc, children }: { title?: string; desc?: string; children: React.ReactNode }) {
  return (
    <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-4">
      {title && <div className="text-xs font-semibold text-[var(--text-primary)]">{title}</div>}
      {desc && <p className="mt-0.5 text-[11px] leading-relaxed text-[var(--text-muted)]">{desc}</p>}
      <div className={cn(title && 'mt-3')}>{children}</div>
    </section>
  );
}

function Row({
  label,
  desc,
  children,
}: {
  label: string;
  desc?: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex items-center justify-between gap-4 py-1.5 text-xs">
      <div className="min-w-0">
        <div className="text-[var(--text-secondary)]">{label}</div>
        {desc && <div className="mt-0.5 text-[11px] leading-relaxed text-[var(--text-muted)]">{desc}</div>}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

function Segmented<T extends string>({
  value,
  options,
  onChange,
}: {
  value: T;
  options: Array<[T, string]>;
  onChange: (v: T) => void;
}) {
  return (
    <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
      {options.map(([v, label]) => (
        <button
          key={v}
          type="button"
          onClick={() => onChange(v)}
          aria-pressed={value === v}
          className={cn(
            'cursor-pointer rounded px-2.5 py-1 text-[11px] transition-colors',
            value === v
              ? 'bg-[var(--accent)] font-medium text-[var(--accent-fg)]'
              : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
          )}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

export function SettingsHost() {
  const {
    settingsSection,
    openSettings,
    closeSettings,
    appSettings,
    settingsPath,
    patchAppSettings,
    setOnboardingOpen,
    theme,
    setTheme,
    settings,
    updateSettings,
    openWorkbenchTab,
  } = useUIStore();
  const { permissionMode, setPermissionMode, hostAvailable, callNative } = useWorkbenchStore();
  const [petVisible, setPetVisible] = useState(false);
  const [autostart, setAutostart] = useState(false);

  useEffect(() => {
    void api
      .getPetState()
      .then((res) => setPetVisible(Boolean(res?.state?.visible)))
      .catch(() => {});
    if (hostAvailable) {
      void callNative('autostart.get').then((res) => {
        if (res?.ok) setAutostart(Boolean(res.enabled));
      });
    }
  }, [hostAvailable, callNative]);

  const st = appSettings;
  const meta = SECTIONS.find((s) => s.id === settingsSection) || SECTIONS[0];

  return (
    <main className="flex min-w-0 flex-1 overflow-hidden bg-[var(--bg-base)]">
      {/* 分类导航 */}
      <nav
        aria-label="设置分类"
        className="flex w-[168px] shrink-0 flex-col overflow-y-auto border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] px-2.5 py-3 sm:w-[196px]"
      >
        <div className="px-2 pb-2 text-sm font-semibold text-[var(--text-primary)]">设置</div>
        <div className="space-y-0.5">
          {SECTIONS.map((s) => (
            <button
              key={s.id}
              type="button"
              onClick={() => openSettings(s.id)}
              aria-current={settingsSection === s.id ? 'page' : undefined}
              className={cn(
                'relative flex w-full cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-[6px] text-[13px] transition-colors',
                settingsSection === s.id
                  ? 'bg-[var(--bg-elevated)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              )}
            >
              {settingsSection === s.id && (
                <span className="absolute bottom-1.5 left-0 top-1.5 w-0.5 rounded-r bg-[var(--accent)]" />
              )}
              <span
                className={cn(
                  'shrink-0',
                  settingsSection === s.id ? 'text-[var(--accent)]' : 'text-[var(--text-muted)]'
                )}
              >
                {s.icon}
              </span>
              {s.label}
            </button>
          ))}
        </div>
        <button
          type="button"
          onClick={closeSettings}
          className="mt-auto inline-flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-2 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <ArrowLeft className="h-3.5 w-3.5" /> 关闭设置
        </button>
      </nav>

      {/* 内容区 */}
      <div className="min-w-0 flex-1 overflow-y-auto p-4 sm:p-6">
        <div key={settingsSection} className="fw-view-in mx-auto w-full max-w-3xl space-y-5">
          <header>
            <h1 className="text-base font-semibold text-[var(--text-primary)]">{meta.label}</h1>
            <p className="mt-0.5 text-xs text-[var(--text-muted)]">{meta.desc}</p>
          </header>

          {!st && <p className="text-xs text-[var(--text-muted)]">正在读取设置…</p>}

          {st && settingsSection === 'general' && (
            <>
              <Card title="打开时先看什么">
                <Row label="默认打开" desc="「今天」是待办、提醒和运行中任务的一屏总览；也可以直接进对话。">
                  <Segmented
                    value={st.general.default_view}
                    options={[
                      ['today', '今天主页'],
                      ['chat', '对话'],
                    ]}
                    onChange={(v) => void patchAppSettings({ general: { default_view: v } })}
                  />
                </Row>
                <Row label="界面语言">
                  <Segmented
                    value={st.general.language}
                    options={[['zh-CN', '简体中文']]}
                    onChange={(v) => void patchAppSettings({ general: { language: v } })}
                  />
                </Row>
                {hostAvailable && (
                  <Row label="开机自动启动" desc="登录后静默驻留托盘，随时呼出。（重启/重新登录后生效）">
                    <Switch
                      checked={autostart}
                      onCheckedChange={(checked) => {
                        void callNative('autostart.set', { enabled: checked }).then((res) => {
                          if (res?.ok) {
                            setAutostart(Boolean(res.enabled));
                            void patchAppSettings({ general: { launch_at_login: Boolean(res.enabled) } });
                            toast.success(res.enabled ? '已开启开机自启' : '已关闭开机自启');
                          } else {
                            toast.error('设置开机自启失败');
                          }
                        });
                      }}
                    />
                  </Row>
                )}
              </Card>
              <Card title="新手引导" desc="选用途、配模型、授权文件夹、聊第一句。随时可以重跑一遍。">
                <Button size="sm" variant="secondary" onClick={() => setOnboardingOpen(true)}>
                  重新走一遍新手引导
                </Button>
              </Card>
              <Card
                title="设置文件"
                desc={`所有偏好都在一个文件里，可以直接手改，改完热生效（少数项标注需重启）。密钥等敏感信息不在这个文件里。${settingsPath ? `\n${settingsPath}` : ''}`}
              >
                <span className="break-all font-mono text-[11px] text-[var(--text-muted)]">{settingsPath}</span>
              </Card>
            </>
          )}

          {settingsSection === 'model' && (
            <>
              <ModelHealthSection />
              <Card>
                <ModelsPane />
              </Card>
            </>
          )}

          {st && settingsSection === 'agent' && (
            <>
              <Card title="做事前要不要先问你">
                <Row
                  label="默认权限"
                  desc="只读 = 只看不动；审批 = 动手前先问你（推荐）；快速/自动 = 少打扰、自己拿主意。"
                >
                  <Segmented
                    value={(st.agent.default_perm || permissionMode) as PermissionMode}
                    options={[
                      ['readonly', '只读'],
                      ['ask', '先问我'],
                      ['fast', '快速'],
                      ['auto', '自动'],
                    ]}
                    onChange={(m) => {
                      updateSettings({ defaultPerm: m });
                      void setPermissionMode(m);
                      void patchAppSettings({ agent: { default_perm: m } });
                    }}
                  />
                </Row>
                <Row
                  label="主人模式默认开启"
                  desc="关（推荐）：你中途发的话排队，等它说完再处理；开：你的话立刻打断它、改向重答。对话输入区随时可切换。"
                >
                  <Switch
                    checked={st.agent.master_mode_default}
                    onCheckedChange={(v) => void patchAppSettings({ agent: { master_mode_default: v } })}
                  />
                </Row>
                <Row
                  label="自动反问"
                  desc="开（推荐）：发送时它自己判断——任务模糊/高风险先反问几个贴合任务的问题、列出计划，你确认后再动手；明确的小事直接做。关：永远直接发送，不再先问。"
                >
                  <Switch
                    checked={st.agent.auto_interview !== false}
                    onCheckedChange={(v) => void patchAppSettings({ agent: { auto_interview: v } })}
                  />
                </Row>
                <Row
                  label="审批提醒"
                  desc="需要你确认时，在输入框上方浮出审批卡提醒（推荐，右栏收起时也不会错过）；关掉后审批只出现在对话流卡片和右栏步骤里。"
                >
                  <Switch
                    checked={st.agent.approval_reminder !== false}
                    onCheckedChange={(v) => void patchAppSettings({ agent: { approval_reminder: v } })}
                  />
                </Row>
              </Card>
              <Card title="安全与权限细节" desc="哪些操作放行过、审批记录都在这里。">
                <PermissionsPane />
              </Card>
            </>
          )}

          {st && settingsSection === 'proactive' && (
            <Card title="主动唤醒与免打扰">
              <Row label="允许主动找我" desc="晨报、待办提醒、发现值得说的事时主动消息。">
                <Switch
                  checked={st.proactive.enabled}
                  onCheckedChange={(v) => void patchAppSettings({ proactive: { enabled: v } })}
                />
              </Row>
              <Row label="打开时先看晨报" desc="配合「今天主页」使用。">
                <Switch
                  checked={st.proactive.start_on_briefing}
                  onCheckedChange={(v) => void patchAppSettings({ proactive: { start_on_briefing: v } })}
                />
              </Row>
              <Row label="专注免打扰" desc="开启后静默所有主动弹窗。">
                <Switch
                  checked={st.proactive.focus_dnd}
                  onCheckedChange={(v) => void patchAppSettings({ proactive: { focus_dnd: v } })}
                />
              </Row>
              <div className="flex flex-wrap items-center justify-between gap-2 py-1.5 text-xs">
                <div className="flex items-center gap-2">
                  <span className="text-[var(--text-secondary)]">夜间免打扰时段</span>
                  <input
                    type="time"
                    value={st.proactive.quiet_start}
                    onChange={(e) => void patchAppSettings({ proactive: { quiet_start: e.target.value } })}
                    className="rounded border border-[var(--border-subtle)] bg-[var(--bg-base)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--text-primary)]"
                  />
                  <span className="text-[var(--text-muted)]">-</span>
                  <input
                    type="time"
                    value={st.proactive.quiet_end}
                    onChange={(e) => void patchAppSettings({ proactive: { quiet_end: e.target.value } })}
                    className="rounded border border-[var(--border-subtle)] bg-[var(--bg-base)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--text-primary)]"
                  />
                </div>
                <Switch
                  checked={st.proactive.quiet_hours_enabled}
                  onCheckedChange={(v) => void patchAppSettings({ proactive: { quiet_hours_enabled: v } })}
                />
              </div>
            </Card>
          )}

          {settingsSection === 'perception' && (
            <>
              <PerceptionPane />
              <Card title="它记住的关于你的事" desc="画像、长期记忆、待办都在本地，可看可删。">
                <PersonalPane />
              </Card>
              <Card title="知识库" desc="把本地文档喂给它，聊天时能检索引用。">
                <LocalKnowledgeSection />
              </Card>
              <ExperiencesSection />
              <Card title="助理的做事风格（系统提示词）">
                <ConfigPane />
              </Card>
            </>
          )}

          {st && settingsSection === 'automation' && (
            <>
              <Card title="自动化总开关">
                <Row label="允许自动化任务" desc="定时/事件触发的任务到点自动跑。">
                  <Switch
                    checked={st.automation.enabled}
                    onCheckedChange={(v) => void patchAppSettings({ automation: { enabled: v } })}
                  />
                </Row>
                <Row label="剪贴板智能建议" desc="复制链接/报错/英文时，主动问你要不要处理。">
                  <Switch
                    checked={st.automation.clipboard_suggest}
                    onCheckedChange={(v) => void patchAppSettings({ automation: { clipboard_suggest: v } })}
                  />
                </Row>
              </Card>
              <AutomationPane />
              <SchedulesPane />
            </>
          )}

          {settingsSection === 'extensions' && (
            <>
              <Card title="工具">
                <ToolsPane />
              </Card>
              <Card title="扩展 / MCP 管理" desc="市场、已装服务、每个工具的权限都在这里。">
                <ExtensionsPane />
              </Card>
            </>
          )}

          {st && settingsSection === 'pet' && (
            <Card title="桌面余烬球" desc="透明置顶的小伙伴，随思考、干活、等审批切换火焰状态；点它能跳回对话。">
              <Row label="显示桌宠">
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
                      void patchAppSettings({ pet: { visible: Boolean(res.visible) } });
                      toast.success(res.visible ? '余烬球来了' : '余烬球先休息了');
                    });
                  }}
                >
                  {petVisible ? '让它休息' : '召唤它'}
                </Button>
              </Row>
              <Row label="气泡提醒" desc="有主动消息或任务完成时冒个泡。">
                <Switch
                  checked={st.pet.bubble_enabled}
                  onCheckedChange={(v) => {
                    void patchAppSettings({ pet: { bubble_enabled: v } });
                    void api.updatePetConfig({ bubble_enabled: v });
                  }}
                />
              </Row>
            </Card>
          )}

          {st && settingsSection === 'appearance' && (
            <Card title="外观">
              <Row label="主题">
                <Segmented
                  value={theme}
                  options={[
                    ['dark', '深色'],
                    ['light', '浅色'],
                  ]}
                  onChange={(t) => {
                    setTheme(t);
                    void patchAppSettings({ appearance: { theme: t } });
                  }}
                />
              </Row>
              <Row label="界面字号">
                <Segmented
                  value={String(settings.scale || 1)}
                  options={[
                    ['0.9', '小'],
                    ['1', '标准'],
                    ['1.15', '大'],
                  ]}
                  onChange={(v) => {
                    updateSettings({ scale: Number(v) });
                    void patchAppSettings({ appearance: { scale: Number(v) } });
                  }}
                />
              </Row>
              <Row label="减少动效">
                <Switch
                  checked={Boolean(settings.reduceMotion)}
                  onCheckedChange={(v) => {
                    updateSettings({ reduceMotion: v });
                    void patchAppSettings({ appearance: { reduce_motion: v } });
                  }}
                />
              </Row>
              <Row
                label="高级模式"
                desc="默认关，保持普通人界面；开启后右栏「更多」菜单里出现终端、时间旅行、轨迹回放等高级工具（每个里面都有通俗说明），底部出现状态栏。"
              >
                <Switch
                  checked={Boolean(settings.proMode)}
                  onCheckedChange={(v) => {
                    updateSettings({ proMode: v });
                    void patchAppSettings({ appearance: { pro_mode: v } });
                  }}
                />
              </Row>
            </Card>
          )}

          {st && settingsSection === 'shortcuts' && (
            <Card
              title="快捷键"
              desc="点输入框后直接按组合键即可改；全局速问是系统级热键，改完需重启生效。"
            >
              {(
                [
                  ['toggle_sidebar', '收起 / 展开左栏'],
                  ['new_chat', '新建对话'],
                  ['open_settings', '打开设置'],
                  ['command_palette', '命令面板'],
                  ['quick_ask', '全局速问（需重启）'],
                ] as const
              ).map(([key, label]) => (
                <Row key={key} label={label}>
                  <input
                    readOnly
                    value={st.shortcuts[key]}
                    aria-label={label}
                    onKeyDown={(e) => {
                      e.preventDefault();
                      if (['Control', 'Meta', 'Shift', 'Alt'].includes(e.key)) return;
                      const parts: string[] = [];
                      if (e.ctrlKey || e.metaKey) parts.push('ctrl');
                      if (e.altKey) parts.push('alt');
                      if (e.shiftKey) parts.push('shift');
                      parts.push(e.key.toLowerCase());
                      void patchAppSettings({ shortcuts: { [key]: parts.join('+') } });
                      toast.success(`「${label}」已改为 ${parts.join('+')}`);
                    }}
                    className="w-36 cursor-pointer rounded border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2 py-1 text-center font-mono text-[11px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
                  />
                </Row>
              ))}
              <p className="pt-2 text-[11px] text-[var(--text-muted)]">
                发送 Enter · 引用文件/指令 @ 或 /（输入区内固定，不可改）
              </p>
            </Card>
          )}

          {st && settingsSection === 'advanced' && (
            <>
              <PlatformCapabilitiesCard />
              <Card title="调试工具" desc="先在「外观」开启高级模式，再到对话右栏的「更多」菜单里打开；也可以点下面按钮直接去。每个工具里都有「这是什么、怎么用」说明。">
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" variant="secondary" onClick={() => openWorkbenchTab('terminal')}>
                    打开终端
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => openWorkbenchTab('timetravel')}>
                    时间旅行 & 预演
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => openWorkbenchTab('replay')}>
                    轨迹回放
                  </Button>
                </div>
              </Card>
              <Card title="任务观测" desc="后台进程、步骤历史与审批复核。">
                <div className="space-y-4">
                  <BackgroundTasksSection />
                  <TasksPane />
                </div>
              </Card>
              <Card title="剪贴板历史" desc="本地全文检索复制过的内容。">
                <ClipboardPane />
              </Card>
              <CacheStatsSection />
              <Card title="指标与观测" desc="延迟、用量与缓存命中。">
                <MetricsPane />
              </Card>
              <Card title="日志级别" desc="改完需重启生效。">
                <Segmented
                  value={st.advanced.log_level}
                  options={[
                    ['debug', '详细'],
                    ['info', '正常'],
                    ['warn', '安静'],
                  ]}
                  onChange={(v) => void patchAppSettings({ advanced: { log_level: v } })}
                />
              </Card>
              <Card title="设置文件" desc="手改热生效；密钥/token 不在这个文件里。">
                <span className="break-all font-mono text-[11px] text-[var(--text-muted)]">{settingsPath}</span>
              </Card>
              <div className="flex items-center gap-2 text-[11px] text-[var(--text-muted)]">
                <SlidersHorizontal className="h-3.5 w-3.5" />
                安全与权限在「助理行为」分类里。
              </div>
            </>
          )}
        </div>
      </div>
    </main>
  );
}

/**
 * 设置大弹框：约占窗口 90% 居中，左分类右内容，背景当前对话保留虚化。
 * Esc / 点遮罩 / 关闭按钮可关，关后回到原对话不丢状态；弹框内部滚动。
 * 所有入口（侧栏设置、命令面板、铃铛、旧视图重定向）都走 openSettings，
 * 可直达指定分类。动效 240ms expo，reduced-motion 由全局规则降级。
 */
export function SettingsModal() {
  const { settingsOpen, closeSettings } = useUIStore();

  useEffect(() => {
    if (!settingsOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        closeSettings();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [settingsOpen, closeSettings]);

  if (!settingsOpen) return null;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="设置"
      className="fixed inset-0 z-[60] flex items-center justify-center p-3 sm:p-5"
    >
      <button
        type="button"
        aria-label="关闭设置"
        onClick={closeSettings}
        className="fw-overlay-anim absolute inset-0 cursor-pointer bg-black/50 backdrop-blur-[3px]"
      />
      <div className="fw-settings-in relative flex h-[90dvh] w-[min(1180px,94vw)] overflow-hidden rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-base)] shadow-2xl">
        <button
          type="button"
          autoFocus
          onClick={closeSettings}
          title="关闭设置 (Esc)"
          aria-label="关闭设置"
          className="absolute right-3 top-3 z-10 flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <X className="h-4 w-4" />
        </button>
        <SettingsHost />
      </div>
    </div>
  );
}
