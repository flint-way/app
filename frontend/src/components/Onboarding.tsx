import React, { useState } from 'react';
import {
  ArrowLeft,
  ArrowRight,
  Briefcase,
  Check,
  Cpu,
  FolderPlus,
  Heart,
  Home,
  MessageSquare,
  Plane,
  Sparkles,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { useFlintway } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import { decidePickFolder } from '@/lib/pickFolder';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { FlintLogo } from '@/components/FlintLogo';

/**
 * 新手引导：反问式向导（选用途 → 配模型给现成选项 → 可选授权文件夹 → 第一句话）。
 * 可跳过；设置「通用」里可重跑。完成/跳过都写 settings.general.onboarded。
 */
const PURPOSES = [
  { id: 'life', label: '生活琐事', desc: '提醒、清单、查资料、安排日程', icon: <Heart className="h-4 w-4" /> },
  { id: 'work', label: '工作汇报', desc: '写材料、整理数据、做汇报', icon: <Briefcase className="h-4 w-4" /> },
  { id: 'travel', label: '旅行规划', desc: '行程、预算、订票提醒', icon: <Plane className="h-4 w-4" /> },
  { id: 'home', label: '家里大小事', desc: '装修、采购、文件整理', icon: <Home className="h-4 w-4" /> },
  { id: 'study', label: '学习成长', desc: '读书笔记、计划复盘', icon: <Sparkles className="h-4 w-4" /> },
  { id: 'chat', label: '先聊聊看', desc: '还没想好，边用边发现', icon: <MessageSquare className="h-4 w-4" /> },
];

const MODEL_PRESETS = [
  {
    id: 'openai',
    label: 'OpenAI',
    desc: 'GPT 系列，填你的 API Key 就能用',
    baseUrl: 'https://api.openai.com/v1',
    model: 'gpt-4o-mini',
    needsKey: true,
  },
  {
    id: 'anthropic',
    label: 'Anthropic Claude',
    desc: '擅长长文与细致活，填 API Key',
    baseUrl: 'https://api.anthropic.com/v1',
    model: 'claude-sonnet-4-5',
    needsKey: true,
  },
  {
    id: 'gemini',
    label: 'Google Gemini',
    desc: '多模态，填 API Key',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai',
    model: 'gemini-2.5-flash',
    needsKey: true,
  },
  {
    id: 'ollama',
    label: '本地模型（Ollama）',
    desc: '数据不出电脑，先装好 Ollama 并拉一个模型',
    baseUrl: 'http://127.0.0.1:11434/v1',
    model: 'qwen3:8b',
    needsKey: false,
  },
  {
    id: 'later',
    label: '稍后再配',
    desc: '先逛逛，之后在设置「模型」里配',
    baseUrl: '',
    model: '',
    needsKey: false,
  },
];

const FIRST_LINES: Record<string, string> = {
  life: '帮我把这周要做的事列个清单，按重要程度排一下',
  work: '帮我把这周的工作整理成一份简洁的汇报提纲',
  travel: '我想找个周末去周边玩两天，帮我出个行程想法',
  home: '帮我想想家里文件怎么整理分类比较好',
  study: '帮我做一个这周的学习计划，每天一小时',
  chat: '你好，你能帮我做些什么？举几个生活里的例子',
};

export function Onboarding() {
  const {
    onboardingOpen,
    setOnboardingOpen,
    patchAppSettings,
    setActiveView,
    sendMessage,
    importProject,
    createSession,
    caps,
    callNative,
    platformMode,
    setWorkspaceModalOpen,
  } = useFlintway();
  const [step, setStep] = useState(0);
  const [purposes, setPurposes] = useState<string[]>([]);
  const [presetId, setPresetId] = useState('later');
  const [apiKey, setApiKey] = useState('');
  const [folderPath, setFolderPath] = useState('');
  const [projectName, setProjectName] = useState('');
  const [firstLine, setFirstLine] = useState('');
  const [saving, setSaving] = useState(false);

  if (!onboardingOpen) return null;

  const preset = MODEL_PRESETS.find((p) => p.id === presetId) || MODEL_PRESETS[MODEL_PRESETS.length - 1];
  const steps = ['你想让它帮你做什么？', '给它选个大脑', '要不要授权一个文件夹？', '聊第一句'];

  const finish = async (sendFirst: boolean) => {
    setSaving(true);
    try {
      await patchAppSettings({
        general: { onboarded: true, onboarding_purposes: purposes },
      });
      setOnboardingOpen(false);
      setStep(0);
      if (sendFirst) {
        const text = firstLine.trim() || FIRST_LINES[purposes[0] || 'chat'] || FIRST_LINES.chat;
        setActiveView('chat');
        void sendMessage(text);
      } else {
        setActiveView('today');
      }
    } finally {
      setSaving(false);
    }
  };

  const skip = () => void finish(false);

  const nextFromModel = async () => {
    if (preset.id !== 'later') {
      if (preset.needsKey && !apiKey.trim()) {
        toast.info('填上 API Key，或者选「稍后再配」');
        return;
      }
      try {
        await api.addModel(preset.model, preset.baseUrl, apiKey.trim() || undefined);
        await patchAppSettings({ model: { default_model: preset.model } });
        toast.success(`已配好 ${preset.label}`);
      } catch (e) {
        toast.warning(`模型没配上（${(e as Error).message}），可以稍后在设置「模型」里再配`);
      }
    }
    setStep(2);
  };

  const nextFromFolder = async () => {
    if (folderPath.trim()) {
      const created = await importProject({
        name: projectName.trim() || undefined,
        path: folderPath.trim(),
      });
      if (created) {
        await createSession('新对话', created.id);
        toast.success(`已建好项目「${created.name}」，助理会在这个文件夹里干活`);
      }
    }
    setFirstLine(FIRST_LINES[purposes[0] || 'chat'] || FIRST_LINES.chat);
    setStep(3);
  };

  const pickFolder = async () => {
    const nativeAvailable = platformMode === 'desktop' && caps.hostBridge;
    const res = nativeAvailable ? await callNative('workspace.pick') : null;
    const outcome = decidePickFolder(nativeAvailable, res);
    if (outcome.kind === 'path') {
      setFolderPath(outcome.path);
      return;
    }
    if (outcome.kind === 'fallback') setWorkspaceModalOpen(true);
    // cancelled：用户取消原生选择，留在引导页，不弹工作区弹窗。
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="新手引导"
      className="fixed inset-0 z-[90] flex items-center justify-center bg-black/55 p-4 backdrop-blur-sm"
    >
      <div className="fw-dialog-anim flex max-h-[92vh] w-full max-w-[560px] flex-col overflow-hidden rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] shadow-2xl">
        <div className="flex items-center justify-between px-6 pt-5">
          <div className="flex items-center gap-2">
            <FlintLogo className="h-6 w-6" animated interactive />
            <span className="text-sm font-semibold text-[var(--text-primary)]">认识一下你的助理</span>
          </div>
          <button
            type="button"
            onClick={skip}
            className="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            跳过 <X className="h-3.5 w-3.5" />
          </button>
        </div>

        <div className="flex items-center gap-1.5 px-6 pt-4" aria-label={`第 ${step + 1} 步，共 ${steps.length} 步`}>
          {steps.map((_, i) => (
            <span
              key={i}
              className={cn(
                'h-1 flex-1 rounded-full transition-colors',
                i <= step ? 'bg-[var(--accent)]' : 'bg-[var(--bg-muted)]'
              )}
            />
          ))}
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
          <h2 className="font-editorial text-xl font-medium text-[var(--text-primary)]">{steps[step]}</h2>

          {step === 0 && (
            <>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--text-muted)]">
                可以多选。它会照着这些场景更懂你，之后随时能改。
              </p>
              <div className="mt-4 grid grid-cols-2 gap-2">
                {PURPOSES.map((p) => {
                  const active = purposes.includes(p.id);
                  return (
                    <button
                      key={p.id}
                      type="button"
                      aria-pressed={active}
                      onClick={() =>
                        setPurposes((prev) =>
                          active ? prev.filter((x) => x !== p.id) : [...prev, p.id]
                        )
                      }
                      className={cn(
                        'cursor-pointer rounded-xl border p-3 text-left transition-colors',
                        active
                          ? 'border-[var(--accent)]/60 bg-[var(--accent-soft)]'
                          : 'border-[var(--border-subtle)] bg-[var(--bg-base)] hover:border-[var(--border-strong)]'
                      )}
                    >
                      <span className="flex items-center justify-between text-[var(--accent)]">
                        {p.icon}
                        {active && <Check className="h-3.5 w-3.5" />}
                      </span>
                      <span className="mt-1.5 block text-[13px] font-medium text-[var(--text-primary)]">
                        {p.label}
                      </span>
                      <span className="mt-0.5 block text-[11px] leading-relaxed text-[var(--text-muted)]">
                        {p.desc}
                      </span>
                    </button>
                  );
                })}
              </div>
            </>
          )}

          {step === 1 && (
            <>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--text-muted)]">
                选一个现成的就行，密钥只存在你电脑上。拿不准就选「稍后再配」。
              </p>
              <div className="mt-4 space-y-2">
                {MODEL_PRESETS.map((p) => (
                  <button
                    key={p.id}
                    type="button"
                    aria-pressed={presetId === p.id}
                    onClick={() => setPresetId(p.id)}
                    className={cn(
                      'flex w-full cursor-pointer items-center gap-3 rounded-xl border p-3 text-left transition-colors',
                      presetId === p.id
                        ? 'border-[var(--accent)]/60 bg-[var(--accent-soft)]'
                        : 'border-[var(--border-subtle)] bg-[var(--bg-base)] hover:border-[var(--border-strong)]'
                    )}
                  >
                    <Cpu className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                    <span className="min-w-0 flex-1">
                      <span className="block text-[13px] font-medium text-[var(--text-primary)]">{p.label}</span>
                      <span className="block text-[11px] text-[var(--text-muted)]">{p.desc}</span>
                    </span>
                    {presetId === p.id && <Check className="h-4 w-4 shrink-0 text-[var(--accent)]" />}
                  </button>
                ))}
              </div>
              {preset.needsKey && (
                <div className="mt-3 space-y-1">
                  <label className="text-xs font-medium text-[var(--text-secondary)]">
                    {preset.label} API Key
                  </label>
                  <Input
                    type="password"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                    placeholder="粘贴你的密钥（只存本机，不进 settings.json）"
                    autoComplete="off"
                  />
                </div>
              )}
            </>
          )}

          {step === 2 && (
            <>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--text-muted)]">
                授权一个文件夹，它就能在里面找资料、放成果——比如「装修资料」或「工作文档」。
                不授权也完全能用，之后在左侧「项目」里随时绑。
              </p>
              <div className="mt-4 space-y-3">
                <div className="space-y-1">
                  <label className="text-xs font-medium text-[var(--text-secondary)]">这件事叫什么（可选）</label>
                  <Input
                    value={projectName}
                    onChange={(e) => setProjectName(e.target.value)}
                    placeholder="例如：新房装修 / 季度汇报"
                  />
                </div>
                <div className="space-y-1">
                  <label className="text-xs font-medium text-[var(--text-secondary)]">文件夹</label>
                  <div className="flex gap-2">
                    <Input
                      value={folderPath}
                      onChange={(e) => setFolderPath(e.target.value)}
                      placeholder="还没想好就留空，下一步"
                      className="flex-1"
                    />
                    <Button variant="secondary" size="sm" onClick={() => void pickFolder()}>
                      <FolderPlus className="h-3.5 w-3.5" /> 选择…
                    </Button>
                  </div>
                </div>
              </div>
            </>
          )}

          {step === 3 && (
            <>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--text-muted)]">
                就这么简单。把第一句话交给它，右边的「任务」会一步步给你看它在做什么。
              </p>
              <textarea
                value={firstLine}
                onChange={(e) => setFirstLine(e.target.value)}
                rows={3}
                className="mt-4 w-full rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] px-3 py-2.5 text-sm text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
                placeholder="想让它先帮你做什么？"
              />
            </>
          )}
        </div>

        <div className="flex items-center justify-between border-t border-[var(--border-subtle)] px-6 py-4">
          <Button
            variant="ghost"
            size="sm"
            disabled={step === 0 || saving}
            onClick={() => setStep((s) => Math.max(0, s - 1))}
          >
            <ArrowLeft className="h-3.5 w-3.5" /> 上一步
          </Button>
          {step === 0 && (
            <Button size="sm" onClick={() => setStep(1)}>
              下一步 <ArrowRight className="h-3.5 w-3.5" />
            </Button>
          )}
          {step === 1 && (
            <Button size="sm" onClick={() => void nextFromModel()}>
              下一步 <ArrowRight className="h-3.5 w-3.5" />
            </Button>
          )}
          {step === 2 && (
            <Button size="sm" onClick={() => void nextFromFolder()}>
              {folderPath.trim() ? '就这个文件夹' : '先不授权'} <ArrowRight className="h-3.5 w-3.5" />
            </Button>
          )}
          {step === 3 && (
            <div className="flex gap-2">
              <Button variant="secondary" size="sm" disabled={saving} onClick={() => void finish(false)}>
                先去看看今天主页
              </Button>
              <Button size="sm" disabled={saving} onClick={() => void finish(true)}>
                开始聊 <ArrowRight className="h-3.5 w-3.5" />
              </Button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
