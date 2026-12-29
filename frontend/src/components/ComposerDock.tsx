import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  Camera,
  Check,
  ChevronUp,
  ClipboardPaste,
  Clock,
  CornerDownLeft,
  Eye,
  FileText,
  Flame,
  Folder,
  FolderPlus,
  MessagesSquare,
  MoreHorizontal,
  Paperclip,
  Shield,
  Square,
  X,
  Zap,
} from 'lucide-react';
import { toast } from 'sonner';
import { extractClipboardFiles, isImageAttachment } from '@flint-way/utils';
import { useFlintway } from '@/store/useFlintwayStore';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import type { PermissionMode } from '@/lib/types';
import { MasterModeRadio } from '@/components/MasterModeRadio';
import { ApprovalDock } from '@/components/ApprovalCards';

const PERM_OPTIONS: Array<{
  mode: PermissionMode;
  label: string;
  short: string;
  desc: string;
  icon: React.ReactNode;
}> = [
  {
    mode: 'readonly',
    label: '只读模式',
    short: '只读',
    desc: '仅阅读与规划，不写文件、不执行命令',
    icon: <Eye className="h-3.5 w-3.5" />,
  },
  {
    mode: 'ask',
    label: '审批模式',
    short: '审批',
    desc: '高风险操作执行前先在输入框上方确认',
    icon: <Shield className="h-3.5 w-3.5" />,
  },
  {
    mode: 'fast',
    label: '快速模式',
    short: '快速',
    desc: '首次确认后，本会话自动放行非高危操作',
    icon: <Zap className="h-3.5 w-3.5" />,
  },
  {
    mode: 'auto',
    label: '自动模式',
    short: '自动',
    desc: '工具调用直接放行，无需确认',
    icon: <Zap className="h-3.5 w-3.5 text-[var(--accent)]" />,
  },
];

export function ComposerDock({ centered = false }: { centered?: boolean } = {}) {
  const {
    attachments,
    setAttachments,
    uploadFiles,
    pickAttachments,
    busy,
    masterMode,
    captureScreenshot,
    queuedCount,
    steered,
    clearQueue,
    sendMessage,
    stopStreaming,
    permissionMode,
    setPermissionMode,
    currentModel,
    models,
    modelsData,
    switchModel,
    workspaceFiles,
    setNewSessionModalOpen,
    composerDraftInsert,
    caps,
    readClipboardToComposer,
    interviewMode,
    setInterviewMode,
    interview,
    pendingAsk,
    projectItems,
    sessions,
    currentSessionId,
    moveSession,
    importProject,
    createSession,
  } = useFlintway();

  const [input, setInput] = useState('');
  const [permOpen, setPermOpen] = useState(false);
  const [modelOpen, setModelOpen] = useState(false);
  const [customModel, setCustomModel] = useState('');
  const [mentionIdx, setMentionIdx] = useState(0);
  const [moreOpen, setMoreOpen] = useState(false);
  const [projOpen, setProjOpen] = useState(false);
  const [newProjName, setNewProjName] = useState('');
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  // 工具栏按输入框自身宽度分档收敛（右栏开/关、窗口缩放都会改变它），
  // 而不是按视口宽度：<720 紧凑（短标签/图标化），<600 次要控件进「更多」菜单。
  const boxRef = useRef<HTMLDivElement | null>(null);
  const [boxW, setBoxW] = useState(760);
  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setBoxW(el.clientWidth));
    ro.observe(el);
    setBoxW(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  const compact = boxW < 720;
  const narrow = boxW < 600;

  const slashCommands = useMemo(
    () => [
      {
        name: '/plan',
        desc: '切换为只读规划模式 (Read-Only)',
        run: () => void setPermissionMode('readonly'),
      },
      {
        name: '/ask',
        desc: '切换为人工审批模式 (Ask)',
        run: () => void setPermissionMode('ask'),
      },
      {
        name: '/fast',
        desc: '切换为快速审查模式 (Fast)',
        run: () => void setPermissionMode('fast'),
      },
      {
        name: '/auto',
        desc: '切换为自动放行模式 (Auto)',
        run: () => void setPermissionMode('auto'),
      },
      {
        name: '/review',
        desc: '审查当前 Git 变更与潜在风险',
        prompt: '请先调用 run_command 执行 git diff 或查看变更文件，然后对当前改动做严格的代码审查。',
      },
      {
        name: '/test',
        desc: '运行全量 go test ./... 并分析结果',
        prompt: '请运行 go test ./... 并汇报测试结果，如有失败请定位原因。',
      },
      {
        name: '/clear',
        desc: '清空当前上下文并新建会话',
        run: () => setNewSessionModalOpen(true),
      },
    ],
    [setPermissionMode, setNewSessionModalOpen]
  );

  // External insertion (e.g. from @引用到对话 or Extensions createPrompt)
  useEffect(() => {
    if (!composerDraftInsert) return;
    setInput((prev) => (prev ? `${prev} ${composerDraftInsert.text}` : composerDraftInsert.text));
    textareaRef.current?.focus();
  }, [composerDraftInsert]);

  // Auto-resize textarea
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [input]);

  // Compute autocomplete matches
  const mentionState = useMemo(() => {
    const slashMatch = input.match(/^\/([^\s]*)$/);
    if (slashMatch) {
      const q = slashMatch[1].toLowerCase();
      const items = slashCommands
        .filter((c) => c.name.toLowerCase().includes(q) || c.desc.toLowerCase().includes(q))
        .map((c) => ({ kind: 'slash' as const, label: c.name, desc: c.desc, cmd: c }));
      return items.length ? { mode: 'slash' as const, items } : null;
    }
    const atMatch = input.match(/(^|\s)@([^\s]*)$/);
    if (atMatch) {
      const q = atMatch[2].toLowerCase();
      const items = workspaceFiles
        .filter((f) => f.toLowerCase().includes(q))
        .slice(0, 12)
        .map((f) => ({ kind: 'file' as const, label: f, desc: '工作区文件' }));
      return items.length ? { mode: 'file' as const, items } : null;
    }
    return null;
  }, [input, slashCommands, workspaceFiles]);

  useEffect(() => {
    setMentionIdx(0);
  }, [mentionState?.mode, mentionState?.items.length]);

  const applyMention = (idx: number) => {
    if (!mentionState) return;
    const item = mentionState.items[idx];
    if (!item) return;
    if (item.kind === 'slash') {
      setInput('');
      if (item.cmd.run) item.cmd.run();
      else if (item.cmd.prompt) void sendMessage(item.cmd.prompt);
      return;
    }
    setInput((prev) => prev.replace(/@([^\s]*)$/, `@${item.label} `));
    textareaRef.current?.focus();
  };

  const handleSend = () => {
    const trimmed = input.trim();
    if (!trimmed) return;
    const exactSlash = slashCommands.find((c) => c.name === trimmed);
    if (exactSlash) {
      setInput('');
      if (exactSlash.run) exactSlash.run();
      else if (exactSlash.prompt) void sendMessage(exactSlash.prompt);
      return;
    }
    setInput('');
    void sendMessage(trimmed);
  };

  const currentProject = projectItems.find(
    (proj) => proj.id === sessions.find((sess) => sess.id === currentSessionId)?.project_id
  );
  const chooseProject = async (projectId: string) => {
    // 还没有当前对话时先建一个并归属所选项目，发送即在该项目里
    if (currentSessionId) await moveSession(currentSessionId, projectId);
    else await createSession('新对话', projectId || undefined);
  };
  const createProjectAndMove = async () => {
    const name = newProjName.trim();
    if (!name) return;
    const created = await importProject({ name });
    if (created) {
      await chooseProject(created.id);
      setNewProjName('');
      setProjOpen(false);
    }
  };

  const activePerm = PERM_OPTIONS.find((p) => p.mode === permissionMode) || PERM_OPTIONS[1];

  return (
    <div
      className={
        centered
          ? 'w-full'
          : 'shrink-0 bg-gradient-to-t from-[var(--bg-base)] via-[var(--bg-base)] to-transparent px-4 pb-4 pt-2'
      }
    >
      <div className={centered ? 'relative w-full' : 'relative mx-auto max-w-[760px]'}>
        {/* 审批停靠卡：浮在输入区正上方，不遮罩，对话可滚动、输入可继续打字 */}
        <ApprovalDock />
        {/* Steer Queue Strip */}
        {queuedCount > 0 && (
          <div className="fw-msg-in mb-2 flex items-center justify-between rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-1.5 text-xs text-[var(--text-secondary)] shadow-[var(--shadow-card)]">
            <div className="flex min-w-0 items-center gap-2">
              <span className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-[var(--accent)]" />
              <span className="truncate">
                {steered
                  ? queuedCount > 1
                    ? `已发送 ${queuedCount} 条插话，正在打断当前步骤并转向…`
                    : '已发送插话，正在打断当前步骤并转向…'
                  : `已排队 ${queuedCount} 条消息，将在当前回复完成后发送（想立即改向可开主人模式插话，或点停止）`}
              </span>
            </div>
            <button
              type="button"
              onClick={() => void clearQueue()}
              className="shrink-0 whitespace-nowrap rounded-md px-2 py-0.5 text-[11px] hover:bg-[var(--bg-hover)] cursor-pointer"
            >
              清空
            </button>
          </div>
        )}

        {/* @file / /slash Autocomplete Popover */}
        {mentionState && (
          <div className="mb-1.5 max-h-56 overflow-y-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-1 shadow-xl">
            {mentionState.items.map((item, i) => (
              <button
                key={item.label}
                type="button"
                onClick={() => applyMention(i)}
                className={cn(
                  'flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer',
                  i === mentionIdx
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                )}
              >
                <span className="font-mono font-medium">{item.label}</span>
                <span className="truncate text-[11px] text-[var(--text-muted)]">{item.desc}</span>
              </button>
            ))}
          </div>
        )}

        {/* Main Composer Box */}
        <div
          ref={boxRef}
          className={cn(
            'rounded-[24px] border border-[var(--border-subtle)] bg-[var(--bg-surface)] shadow-[var(--shadow-composer)] transition-all duration-200 focus-within:border-[var(--accent)]/40 focus-within:ring-4 focus-within:ring-[var(--accent)]/10',
            centered ? 'p-4' : 'px-3.5 py-3'
          )}
        >
          {/* Attachment Strip */}
          {attachments.length > 0 && (
            <div className="mb-2 flex flex-wrap gap-1.5 px-1">
              {attachments.map((att, idx) => {
                const isImg = isImageAttachment(att) && Boolean(att.url);
                return (
                  <div
                    key={idx}
                    className="flex items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)]"
                  >
                    {isImg ? (
                      <img
                        src={att.url}
                        alt={att.name || 'image'}
                        className="h-7 w-7 rounded object-cover border border-[var(--border-subtle)]"
                      />
                    ) : (
                      <FileText className="h-3 w-3 shrink-0 text-[var(--accent)]" />
                    )}
                    <span className="max-w-[140px] truncate">{att.name || '附件'}</span>
                    <button
                      type="button"
                      onClick={() => setAttachments((prev) => prev.filter((_, i) => i !== idx))}
                      className="rounded hover:text-[var(--danger)] cursor-pointer"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </div>
                );
              })}
            </div>
          )}

          <textarea
            ref={textareaRef}
            rows={centered ? 2 : 1}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onPaste={(e) => {
              const { files, rejected } = extractClipboardFiles(e.clipboardData, {
                maxFileSizeBytes: 20 * 1024 * 1024,
              });
              if (files.length > 0) {
                e.preventDefault();
                void uploadFiles(files);
              }
              if (rejected.length > 0) {
                toast.error(`有 ${rejected.length} 个粘贴文件超过 20MB 限制，已跳过`);
              }
            }}
            onKeyDown={(e) => {
              if (mentionState) {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  setMentionIdx((i) => (i + 1) % mentionState.items.length);
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  setMentionIdx((i) => (i - 1 + mentionState.items.length) % mentionState.items.length);
                  return;
                }
                if (e.key === 'Enter' || e.key === 'Tab') {
                  e.preventDefault();
                  applyMention(mentionIdx);
                  return;
                }
                if (e.key === 'Escape') {
                  e.preventDefault();
                  setInput('');
                  return;
                }
              }
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                handleSend();
              }
            }}
            placeholder={
              pendingAsk
                ? '上方有待你确认的问题，提交回答后将在当前回复中继续…'
                : interview
                  ? '访谈进行中：请在上方卡片里回答，或点「直接做」跳过提问…'
                  : busy
                    ? masterMode
                      ? '生成中：直接输入即可插话打断并转向'
                      : '生成中：发送将排队等待（开主人抢占可立即改向）'
                    : interviewMode
                      ? '先问清再做：描述你的目标，我会逐个确认关键决策，再出实施计划…'
                      : '输入指令…（Ctrl+V 粘贴图片 · @ 引用文件 · / 快捷命令）'
            }
            className="w-full resize-none bg-transparent px-2 py-1 text-[13px] text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none"
          />

          <div className="mt-1.5 flex flex-nowrap items-center justify-between gap-2 px-1">
            <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-1.5">
              <button
                type="button"
                onClick={() => void pickAttachments()}
                title={caps.nativeFiles ? '添加附件（桌面原生文件选择）' : '添加附件'}
                className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <Paperclip className="h-3.5 w-3.5" />
              </button>
              {caps.hostBridge && !narrow && (
                <>
                  <button
                    type="button"
                    onClick={() => void readClipboardToComposer()}
                    title="读取系统剪贴板并导入提问"
                    className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <ClipboardPaste className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => void captureScreenshot()}
                    title="截取屏幕并添加到提问附件"
                    className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Camera className="h-3.5 w-3.5" />
                  </button>
                </>
              )}

              {narrow && (
                <Popover open={moreOpen} onOpenChange={setMoreOpen}>
                  <PopoverTrigger asChild>
                    <button
                      type="button"
                      title="更多输入工具（剪贴板 / 截图 / 先问清再做）"
                      aria-label="更多输入工具"
                      className={cn(
                        'inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md cursor-pointer',
                        interviewMode
                          ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                      )}
                    >
                      <MoreHorizontal className="h-4 w-4" />
                    </button>
                  </PopoverTrigger>
                  <PopoverContent side="top" align="start" className="w-56 p-1.5">
                    {caps.hostBridge && (
                      <>
                        <button
                          type="button"
                          onClick={() => { setMoreOpen(false); void readClipboardToComposer(); }}
                          className="flex w-full cursor-pointer items-center gap-2 whitespace-nowrap rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <ClipboardPaste className="h-3.5 w-3.5 shrink-0" /> 读取剪贴板
                        </button>
                        <button
                          type="button"
                          onClick={() => { setMoreOpen(false); void captureScreenshot(); }}
                          className="flex w-full cursor-pointer items-center gap-2 whitespace-nowrap rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <Camera className="h-3.5 w-3.5 shrink-0" /> 截取屏幕
                        </button>
                      </>
                    )}
                    <button
                      type="button"
                      onClick={() => { setInterviewMode(!interviewMode); setMoreOpen(false); }}
                      className="flex w-full cursor-pointer items-center gap-2 whitespace-nowrap rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                    >
                      <MessagesSquare className="h-3.5 w-3.5 shrink-0" />
                      <span className="flex-1">先问清再做</span>
                      {interviewMode && <Check className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />}
                    </button>
                  </PopoverContent>
                </Popover>
              )}


              {/* 项目选择器：当前对话归属哪个项目，点选即改（已有对话也生效） */}
              <Popover open={projOpen} onOpenChange={setProjOpen}>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    title={
                      currentProject
                        ? `当前对话在项目「${currentProject.name}」里，点击切换归属`
                        : '当前对话未归属项目，点击选择项目'
                    }
                    className={cn(
                      'inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-2 text-[11px] font-medium transition-colors cursor-pointer',
                      currentProject
                        ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                        : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                    )}
                  >
                    <Folder className="h-3 w-3 shrink-0" />
                    {!compact && (
                      <span className="max-w-[96px] truncate">{currentProject ? currentProject.name : '选择项目'}</span>
                    )}
                    <ChevronUp className="h-3 w-3 shrink-0 opacity-60" />
                  </button>
                </PopoverTrigger>
                <PopoverContent side="top" align="start" className="w-60 p-1.5">
                  <div className="px-2 py-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    当前对话归属
                  </div>
                  <button
                    type="button"
                    onClick={() => { void chooseProject(''); setProjOpen(false); }}
                    className={cn(
                      'flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs',
                      !currentProject ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                    )}
                  >
                    <MessagesSquare className="h-3.5 w-3.5 shrink-0" />
                    <span className="flex-1">不归属（对话区）</span>
                    {!currentProject && <Check className="h-3.5 w-3.5 shrink-0" />}
                  </button>
                  <div className="max-h-48 overflow-y-auto">
                    {projectItems.map((proj) => (
                      <button
                        key={proj.id}
                        type="button"
                        onClick={() => { void chooseProject(proj.id); setProjOpen(false); }}
                        className={cn(
                          'flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs',
                          currentProject?.id === proj.id ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                        )}
                      >
                        <Folder className="h-3.5 w-3.5 shrink-0" />
                        <span className="min-w-0 flex-1 truncate">{proj.name}</span>
                        {currentProject?.id === proj.id && <Check className="h-3.5 w-3.5 shrink-0" />}
                      </button>
                    ))}
                    {projectItems.length === 0 && (
                      <div className="px-2 py-1.5 text-[11px] text-[var(--text-muted)]">还没有项目，在下面新建一个</div>
                    )}
                  </div>
                  <div className="mt-1.5 flex items-center gap-1.5 border-t border-[var(--border-subtle)] pt-1.5">
                    <Input
                      value={newProjName}
                      onChange={(e) => setNewProjName(e.target.value)}
                      onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void createProjectAndMove(); } }}
                      placeholder="新项目名，回车创建"
                      className="h-7 flex-1 text-xs"
                    />
                    <button
                      type="button"
                      onClick={() => void createProjectAndMove()}
                      title="新建项目并把当前对话移进去"
                      className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md bg-[var(--accent)] px-2 text-[11px] font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]"
                    >
                      <FolderPlus className="h-3.5 w-3.5" /> 新建
                    </button>
                  </div>
                </PopoverContent>
              </Popover>

              <MasterModeRadio compact={compact} />

              {/* 先问清再做（反问式需求摸底）开关；窄宽时收进「更多」菜单 */}
              {!narrow && (
              <button
                type="button"
                onClick={() => setInterviewMode(!interviewMode)}
                title={
                  interviewMode
                    ? '已开启「先问清再做」：发送后先逐个确认关键决策、生成实施计划，确认后再执行（点击关闭，恢复直接发送）'
                    : '开启「先问清再做」：适合不熟悉的领域，发送后先反问摸清需求再出计划，不直接开干'
                }
                className={cn(
                  'inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-2 text-[11px] font-medium transition-colors cursor-pointer',
                  interviewMode
                    ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                )}
              >
                <MessagesSquare
                  className={cn('h-3 w-3 shrink-0', interviewMode ? 'text-[var(--accent)]' : 'text-[var(--text-muted)]')}
                />
                {!compact && <span className="whitespace-nowrap">先问清再做</span>}
              </button>
              )}

              {/* Permission Picker */}
              <Popover open={permOpen} onOpenChange={setPermOpen}>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    title="切换执行权限模式"
                    className="inline-flex h-7 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-[11px] font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    {activePerm.icon}
                    <span>{compact ? activePerm.short : activePerm.label}</span>
                    <ChevronUp className="h-3 w-3 shrink-0 opacity-60" />
                  </button>
                </PopoverTrigger>
                <PopoverContent side="top" className="w-64 p-1.5">
                  <div className="px-2 py-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    执行权限
                  </div>
                  {PERM_OPTIONS.map((opt) => (
                    <button
                      key={opt.mode}
                      type="button"
                      onClick={() => {
                        void setPermissionMode(opt.mode);
                        setPermOpen(false);
                      }}
                      className={cn(
                        'flex w-full items-start gap-2 rounded-md px-2 py-1.5 text-left transition-colors cursor-pointer',
                        opt.mode === permissionMode
                          ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                          : 'hover:bg-[var(--bg-hover)]'
                      )}
                    >
                      <span className="mt-0.5 shrink-0">{opt.icon}</span>
                      <div className="min-w-0 flex-1">
                        <div className="text-xs font-medium">{opt.label}</div>
                        <div className="text-[10px] text-[var(--text-muted)]">{opt.desc}</div>
                      </div>
                    </button>
                  ))}
                </PopoverContent>
              </Popover>

              {/* Model Picker */}
              <Popover open={modelOpen} onOpenChange={setModelOpen}>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    title={currentModel ? `当前模型：${currentModel}（点击切换）` : '未配置模型，点击切换'}
                    className="inline-flex h-7 min-w-[64px] max-w-[190px] flex-1 items-center gap-1.5 whitespace-nowrap rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 text-[11px] font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--success)]" />
                    <span className="truncate">{currentModel || '未配置模型'}</span>
                    <ChevronUp className="h-3 w-3 shrink-0 opacity-60" />
                  </button>
                </PopoverTrigger>
                <PopoverContent side="top" className="w-64 p-1.5">
                  <div className="px-2 py-1 text-[10px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    切换模型
                  </div>
                  <div className="max-h-56 overflow-y-auto space-y-1.5">
                    {(modelsData.groups || []).map((g) => (
                      <div key={g.id} className="space-y-0.5">
                        <div className="px-2 pt-1 text-[10px] font-semibold text-[var(--text-muted)]">
                          {g.name}
                        </div>
                        {(g.models || []).map((m) => (
                          <button
                            key={`${g.id}:${m}`}
                            type="button"
                            onClick={() => {
                              void switchModel(m);
                              setModelOpen(false);
                            }}
                            className={cn(
                              'flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs cursor-pointer',
                              m === currentModel
                                ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                            )}
                          >
                            <span className="truncate">{m}</span>
                            {m === currentModel && <Check className="h-3.5 w-3.5 shrink-0" />}
                          </button>
                        ))}
                      </div>
                    ))}
                    {(() => {
                      const grouped = new Set((modelsData.groups || []).flatMap((g) => g.models || []));
                      const rest = models.filter((m) => !grouped.has(m));
                      if (!rest.length) return null;
                      return (
                        <div className="space-y-0.5">
                          {(modelsData.groups || []).length > 0 && (
                            <div className="px-2 pt-1 text-[10px] font-semibold text-[var(--text-muted)]">
                              默认端点
                            </div>
                          )}
                          {rest.map((m) => (
                            <button
                              key={m}
                              type="button"
                              onClick={() => {
                                void switchModel(m);
                                setModelOpen(false);
                              }}
                              className={cn(
                                'flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs cursor-pointer',
                                m === currentModel
                                  ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                              )}
                            >
                              <span className="truncate">{m}</span>
                              {m === currentModel && <Check className="h-3.5 w-3.5 shrink-0" />}
                            </button>
                          ))}
                        </div>
                      );
                    })()}
                  </div>
                  <div className="mt-1.5 border-t border-[var(--border-subtle)] pt-1.5">
                    <Input
                      value={customModel}
                      onChange={(e) => setCustomModel(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' && customModel.trim()) {
                          e.preventDefault();
                          void switchModel(customModel.trim());
                          setCustomModel('');
                          setModelOpen(false);
                        }
                      }}
                      placeholder="输入模型名回车…"
                    />
                  </div>
                </PopoverContent>
              </Popover>
            </div>

            <div className="flex shrink-0 flex-nowrap items-center gap-1.5">
              {busy && (
                <button
                  type="button"
                  onClick={stopStreaming}
                  title="停止生成（真中断当前任务；也可直接在输入框打字插话改向）"
                  className="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md bg-[var(--danger)]/12 px-2.5 text-xs font-medium text-[var(--danger)] transition-colors hover:bg-[var(--danger)]/20 cursor-pointer"
                >
                  <Square className="h-2.5 w-2.5 shrink-0 fill-current" />
                  <span>停止</span>
                </button>
              )}
              <button
                type="button"
                onClick={handleSend}
                disabled={!input.trim()}
                title={
                  busy
                    ? masterMode
                      ? '插话改向：立即打断当前步骤并转向 (Enter)'
                      : '排队等待：当前回复完成后自动发送 (Enter)'
                    : interviewMode && !interview
                      ? '开始访谈：先问清关键决策再出计划 (Enter)'
                      : '发送 (Enter)'
                }
                className={cn(
                  'inline-flex h-7 shrink-0 items-center justify-center whitespace-nowrap rounded-md bg-[var(--accent)] text-[var(--accent-fg)] shadow-xs transition-all hover:bg-[var(--accent-hover)] active:scale-95 disabled:bg-[var(--bg-muted)] disabled:text-[var(--text-muted)] disabled:shadow-none cursor-pointer',
                  busy && input.trim() ? 'gap-1 px-2.5 text-xs font-medium' : 'w-7'
                )}
              >
                {busy && input.trim() ? (
                  masterMode ? (
                    <>
                      <CornerDownLeft className="h-3.5 w-3.5" />
                      <span>插话</span>
                    </>
                  ) : (
                    <>
                      <Clock className="h-3.5 w-3.5" />
                      <span>排队</span>
                    </>
                  )
                ) : (
                  <ArrowUp className="h-4 w-4" />
                )}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
