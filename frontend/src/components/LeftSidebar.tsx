import React, { useMemo, useState } from 'react';
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  Edit2,
  Folder,
  FolderOpen,
  FolderOutput,
  FolderPlus,
  Link2,
  Link2Off,
  MessageSquare,
  MoreHorizontal,
  Pin,
  PinOff,
  Plus,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';
import type { ProjectItem, SessionItem } from '@/lib/types';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';

/**
 * 左栏双区（上「项目」下「对话」）：
 * - 项目 = 一件事（旅行/装修/季度汇报），可绑本地文件夹也可不绑；
 *   绑了默认工作区就是该文件夹，助理在里面干活；对话收拢在项目下。
 * - 对话区列全部会话并标注所属项目；无项目归「未归属」。
 * 双区各自可折叠，状态持久化（uiStore）。
 */
export function LeftSidebar() {
  const {
    setDeleteSessionTarget,
    setWorkspaceModalOpen,
    setActiveView,
    projectsSectionOpen,
    setProjectsSectionOpen,
    chatsSectionOpen,
    setChatsSectionOpen,
  } = useUIStore();
  const {
    projectItems,
    activeProjectId,
    importProject,
    updateProject,
    deleteProject,
    sessions,
    currentSessionId,
    switchSession,
    createSession,
    renameSession,
    archiveSession,
    moveSession,
    pinSession,
    caps,
    callNative,
    platformMode,
  } = useWorkbenchStore();

  const [archivedOpen, setArchivedOpen] = useState(false);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState('');
  const [expandedProjects, setExpandedProjects] = useState<Record<string, boolean>>({});
  const [editingProject, setEditingProject] = useState<ProjectItem | null>(null);
  const [editProjName, setEditProjName] = useState('');
  const [editProjInstructions, setEditProjInstructions] = useState('');
  const [creatingProject, setCreatingProject] = useState(false);
  const [newProjName, setNewProjName] = useState('');
  const [newProjPath, setNewProjPath] = useState('');

  const sortByPinned = (list: SessionItem[]) =>
    [...list].sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)));

  const allSessions = useMemo(
    () => sortByPinned(sessions.filter((s) => !s.archived)),
    [sessions]
  );
  const archivedSessions = useMemo(() => sessions.filter((s) => s.archived), [sessions]);
  const projectName = (pid?: string) =>
    pid ? projectItems.find((p) => p.id === pid)?.name : undefined;

  const pickFolder = async (): Promise<string> => {
    if (platformMode === 'desktop' && caps.hostBridge) {
      const res = await callNative('workspace.pick');
      if (res?.ok && typeof res.path === 'string') return res.path;
    }
    setWorkspaceModalOpen(true);
    return '';
  };

  const openChat = (id: string) => {
    setActiveView('chat');
    void switchSession(id);
  };

  const submitRename = async (s: SessionItem) => {
    const next = renameText.trim();
    setRenamingId(null);
    if (next && next !== s.title) await renameSession(s.id, next);
  };

  const isProjExpanded = (pid: string) =>
    pid in expandedProjects ? expandedProjects[pid] : pid === activeProjectId;
  const toggleProjectExpand = (pid: string) =>
    setExpandedProjects((prev) => ({ ...prev, [pid]: !isProjExpanded(pid) }));

  const openEditProject = (p: ProjectItem) => {
    setEditingProject(p);
    setEditProjName(p.name || '');
    setEditProjInstructions(p.instructions || '');
  };

  const saveEditProject = async () => {
    if (!editingProject) return;
    const ok = await updateProject({
      id: editingProject.id,
      name: editProjName.trim() || editingProject.name,
      instructions: editProjInstructions,
    });
    if (ok) setEditingProject(null);
  };

  const bindFolder = async (p: ProjectItem) => {
    const path = await pickFolder();
    if (path) await updateProject({ id: p.id, path });
  };

  const submitCreateProject = async () => {
    const name = newProjName.trim();
    if (!name && !newProjPath.trim()) return;
    const created = await importProject({
      name: name || undefined,
      path: newProjPath.trim() || undefined,
    });
    if (created) {
      setCreatingProject(false);
      setNewProjName('');
      setNewProjPath('');
      setExpandedProjects((prev) => ({ ...prev, [created.id]: true }));
    }
  };

  const renderSessionRow = (s: SessionItem, opts: { showProjectTag?: boolean } = {}) => {
    const active = s.id === currentSessionId;
    const isRenaming = renamingId === s.id;
    const tag = opts.showProjectTag ? projectName(s.project_id) : undefined;
    return (
      <div
        key={s.id}
        onClick={() => {
          if (!isRenaming) openChat(s.id);
        }}
        className={cn(
          'group flex cursor-pointer items-center justify-between rounded-md border px-2 py-1.5 text-xs transition-colors',
          active
            ? 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] font-medium text-[var(--text-primary)]'
            : 'border-transparent text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
        )}
      >
        {isRenaming ? (
          <input
            autoFocus
            value={renameText}
            onChange={(e) => setRenameText(e.target.value)}
            onBlur={() => void submitRename(s)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void submitRename(s);
              if (e.key === 'Escape') setRenamingId(null);
            }}
            onClick={(e) => e.stopPropagation()}
            className="w-full rounded border border-[var(--accent)] bg-[var(--bg-base)] px-1.5 py-0.5 text-xs text-[var(--text-primary)] outline-none"
          />
        ) : (
          <>
            <div className="flex min-w-0 items-center gap-1.5">
              {s.pinned && <Pin className="h-3 w-3 shrink-0 text-[var(--accent)]" />}
              <span className="truncate">{s.title || '未命名对话'}</span>
              {opts.showProjectTag && (
                <span
                  className={cn(
                    'shrink-0 rounded px-1 py-px text-[9px]',
                    tag
                      ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                      : 'bg-[var(--bg-elevated)] text-[var(--text-muted)]'
                  )}
                >
                  {tag || '未归属'}
                </span>
              )}
            </div>
            <div
              className="flex items-center opacity-0 transition-opacity group-hover:opacity-100"
              onClick={(e) => e.stopPropagation()}
            >
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <button type="button" className="cursor-pointer rounded p-0.5 hover:bg-[var(--bg-muted)]">
                    <MoreHorizontal className="h-3.5 w-3.5" />
                  </button>
                </DropdownMenuTrigger>
                <DropdownMenuContent>
                  <DropdownMenuItem onClick={() => void pinSession(s.id, !s.pinned)}>
                    {s.pinned ? (
                      <>
                        <PinOff className="h-3.5 w-3.5" /> 取消置顶
                      </>
                    ) : (
                      <>
                        <Pin className="h-3.5 w-3.5" /> 置顶对话
                      </>
                    )}
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onClick={() => {
                      setRenamingId(s.id);
                      setRenameText(s.title || '');
                    }}
                  >
                    <Edit2 className="h-3.5 w-3.5" /> 重命名
                  </DropdownMenuItem>
                  {s.project_id ? (
                    <DropdownMenuItem onClick={() => void moveSession(s.id, '')}>
                      <FolderOutput className="h-3.5 w-3.5" /> 移出项目（归到未归属）
                    </DropdownMenuItem>
                  ) : null}
                  {projectItems.length > 0 && (
                    <>
                      <DropdownMenuSeparator />
                      {projectItems
                        .filter((proj) => proj.id !== s.project_id)
                        .map((proj) => (
                          <DropdownMenuItem key={proj.id} onClick={() => void moveSession(s.id, proj.id)}>
                            <Folder className="h-3.5 w-3.5" /> 移入「{proj.name}」
                          </DropdownMenuItem>
                        ))}
                    </>
                  )}
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => void archiveSession(s.id, true)}>
                    <Archive className="h-3.5 w-3.5" /> 归档
                  </DropdownMenuItem>
                  <DropdownMenuItem danger onClick={() => setDeleteSessionTarget(s)}>
                    <Trash2 className="h-3.5 w-3.5" /> 删除
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          </>
        )}
      </div>
    );
  };

  const sectionHeader = (
    title: string,
    icon: React.ReactNode,
    open: boolean,
    setOpen: (v: boolean) => void,
    action: React.ReactNode
  ) => (
    <div className="flex items-center justify-between px-1.5 pb-1">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="flex cursor-pointer items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--text-muted)] hover:text-[var(--text-primary)]"
      >
        <ChevronDown data-open={open} className="fw-chevron h-3 w-3" />
        {icon}
        {title}
      </button>
      {action}
    </div>
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-1.5 py-2">
        {/* 上：项目 */}
        <section aria-label="项目">
          {sectionHeader(
            '项目',
            <Sparkles className="h-3.5 w-3.5" />,
            projectsSectionOpen,
            setProjectsSectionOpen,
            <button
              type="button"
              onClick={() => setCreatingProject(true)}
              title="新建项目（一件事，如旅行、装修、季度汇报）"
              className="cursor-pointer rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          )}
          {projectsSectionOpen &&
            (projectItems.length === 0 ? (
              <button
                type="button"
                onClick={() => setCreatingProject(true)}
                className="w-full cursor-pointer rounded-md px-2 py-2 text-left text-[11px] leading-relaxed text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                把一件事建成项目：旅行、装修、季度汇报…
                <br />
                可以绑一个文件夹，也可以不绑。点这里新建。
              </button>
            ) : (
              <div className="fw-list-in space-y-1">
                {projectItems.map((p) => {
                  const expanded = isProjExpanded(p.id);
                  const active = p.id === activeProjectId;
                  const projSessions = sortByPinned(
                    sessions.filter((s) => !s.archived && s.project_id === p.id)
                  );
                  return (
                    <div key={p.id} className="space-y-0.5">
                      <div
                        onClick={() => toggleProjectExpand(p.id)}
                        title={p.path ? `绑定的文件夹：${p.path}` : '没绑文件夹的项目'}
                        className={cn(
                          'group flex cursor-pointer items-center justify-between rounded-md px-1.5 py-1.5 text-xs transition-colors',
                          active
                            ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent-hover)]'
                            : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-1">
                          <ChevronDown data-open={expanded} className="fw-chevron h-3 w-3 shrink-0 opacity-70" />
                          <Folder className="h-3.5 w-3.5 shrink-0 opacity-85" />
                          <span className="truncate">{p.name}</span>
                          {!p.path && (
                            <span className="shrink-0 rounded bg-[var(--bg-elevated)] px-1 py-px text-[9px] text-[var(--text-muted)]">
                              未绑文件夹
                            </span>
                          )}
                        </div>
                        <div
                          className="flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <button
                            type="button"
                            onClick={() => {
                              setExpandedProjects((prev) => ({ ...prev, [p.id]: true }));
                              setActiveView('chat');
                              void createSession('新对话', p.id);
                            }}
                            title="在这个项目里新建对话"
                            className="cursor-pointer rounded p-0.5 hover:bg-[var(--bg-muted)]"
                          >
                            <Plus className="h-3.5 w-3.5" />
                          </button>
                          <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                              <button
                                type="button"
                                className="cursor-pointer rounded p-0.5 hover:bg-[var(--bg-muted)]"
                                title="项目操作"
                              >
                                <MoreHorizontal className="h-3.5 w-3.5" />
                              </button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent>
                              <DropdownMenuItem onClick={() => openEditProject(p)}>
                                <Edit2 className="h-3.5 w-3.5" /> 编辑名称与说明
                              </DropdownMenuItem>
                              {p.path ? (
                                <>
                                  {caps.desktopShell && (
                                    <DropdownMenuItem
                                      onClick={() => void callNative('shell.reveal', { path: p.path })}
                                    >
                                      <FolderOpen className="h-3.5 w-3.5" /> 打开绑定的文件夹
                                    </DropdownMenuItem>
                                  )}
                                  <DropdownMenuItem onClick={() => void bindFolder(p)}>
                                    <Link2 className="h-3.5 w-3.5" /> 换绑另一个文件夹
                                  </DropdownMenuItem>
                                  <DropdownMenuItem onClick={() => void updateProject({ id: p.id, path: '' })}>
                                    <Link2Off className="h-3.5 w-3.5" /> 解绑文件夹（对话保留）
                                  </DropdownMenuItem>
                                </>
                              ) : (
                                <DropdownMenuItem onClick={() => void bindFolder(p)}>
                                  <FolderPlus className="h-3.5 w-3.5" /> 绑定一个文件夹
                                </DropdownMenuItem>
                              )}
                              <DropdownMenuSeparator />
                              <DropdownMenuItem danger onClick={() => void deleteProject(p.id)}>
                                <Trash2 className="h-3.5 w-3.5" /> 删除项目（对话归到未归属）
                              </DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </div>
                      </div>
                      <div className="fw-expand" data-open={expanded} aria-hidden={!expanded}>
                        <div>
                          <div className="ml-3 space-y-0.5 border-l border-[var(--border-subtle)] pl-1.5">
                          {projSessions.length === 0 ? (
                            <button
                              type="button"
                              onClick={() => {
                                setActiveView('chat');
                                void createSession('新对话', p.id);
                              }}
                              className="w-full cursor-pointer rounded px-2 py-1 text-left text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                            >
                              + 在这个项目里聊第一句
                            </button>
                          ) : (
                            projSessions.map((s) => renderSessionRow(s))
                          )}
                          </div>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            ))}
        </section>

        {/* 下：对话（全部会话，标注所属项目） */}
        <section aria-label="对话" className="border-t border-[var(--border-subtle)] pt-2">
          {sectionHeader(
            '对话',
            <MessageSquare className="h-3.5 w-3.5" />,
            chatsSectionOpen,
            setChatsSectionOpen,
            <button
              type="button"
              onClick={() => {
                setActiveView('chat');
                void createSession('新对话');
              }}
              title="新建对话"
              className="cursor-pointer rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          )}
          {chatsSectionOpen && (
            <div className="fw-list-in space-y-0.5">
              {allSessions.length === 0 ? (
                <div className="px-2 py-2 text-[11px] text-[var(--text-muted)]">
                  还没有对话，点 + 和助理聊第一句
                </div>
              ) : (
                allSessions.map((s) => renderSessionRow(s, { showProjectTag: true }))
              )}
              {archivedSessions.length > 0 && (
                <div className="pt-1">
                  <button
                    type="button"
                    onClick={() => setArchivedOpen((v) => !v)}
                    className="flex w-full cursor-pointer items-center gap-1 px-1.5 py-1 text-[11px] font-medium text-[var(--text-muted)] hover:text-[var(--text-primary)]"
                  >
                    <ChevronDown data-open={archivedOpen} className="fw-chevron h-3 w-3" />
                    <span>已归档 ({archivedSessions.length})</span>
                  </button>
                  {archivedOpen &&
                    archivedSessions.map((s) => (
                      <div
                        key={s.id}
                        onClick={() => openChat(s.id)}
                        className="group flex cursor-pointer items-center justify-between rounded-md px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <span className="truncate">{s.title || '未命名对话'}</span>
                        <div
                          className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <button
                            type="button"
                            onClick={() => void archiveSession(s.id, false)}
                            title="取消归档"
                            className="cursor-pointer rounded p-0.5 hover:bg-[var(--bg-muted)]"
                          >
                            <ArchiveRestore className="h-3 w-3" />
                          </button>
                          <button
                            type="button"
                            onClick={() => setDeleteSessionTarget(s)}
                            title="删除"
                            className="cursor-pointer rounded p-0.5 text-[var(--danger)] hover:bg-[var(--danger)]/10"
                          >
                            <Trash2 className="h-3 w-3" />
                          </button>
                        </div>
                      </div>
                    ))}
                </div>
              )}
            </div>
          )}
        </section>
      </div>

      {/* 新建项目 */}
      <Dialog open={creatingProject} onOpenChange={(open) => !open && setCreatingProject(false)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>新建项目</DialogTitle>
          </DialogHeader>
          <div className="space-y-3 pt-1">
            <p className="text-xs leading-relaxed text-[var(--text-muted)]">
              项目就是一件事：一次旅行、一场装修、一份季度汇报。相关对话会收拢在它下面。
            </p>
            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">这件事叫什么</label>
              <Input
                autoFocus
                value={newProjName}
                onChange={(e) => setNewProjName(e.target.value)}
                placeholder="例如：去大理旅行 / 新房装修 / Q3 汇报"
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void submitCreateProject();
                }}
              />
            </div>
            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">
                绑定文件夹（可选）
              </label>
              <div className="flex gap-2">
                <Input
                  value={newProjPath}
                  onChange={(e) => setNewProjPath(e.target.value)}
                  placeholder="不绑也可以，之后随时能绑"
                  className="flex-1"
                />
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={async () => {
                    const path = await pickFolder();
                    if (path) setNewProjPath(path);
                  }}
                >
                  选择…
                </Button>
              </div>
              <p className="text-[11px] text-[var(--text-muted)]">
                绑了之后，助理默认就在这个文件夹里干活、找资料、放成果。
              </p>
            </div>
            <div className="flex justify-end gap-2 pt-1">
              <Button variant="ghost" size="sm" onClick={() => setCreatingProject(false)}>
                取消
              </Button>
              <Button size="sm" onClick={() => void submitCreateProject()}>
                建好项目
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>

      {/* 编辑项目 */}
      <Dialog open={Boolean(editingProject)} onOpenChange={(open) => !open && setEditingProject(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>编辑项目</DialogTitle>
          </DialogHeader>
          <div className="space-y-3 pt-1">
            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">项目名称</label>
              <Input
                value={editProjName}
                onChange={(e) => setEditProjName(e.target.value)}
                placeholder="输入项目名称"
              />
            </div>
            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">
                给助理的说明（在这个项目里聊天时它会记住）
              </label>
              <textarea
                rows={4}
                value={editProjInstructions}
                onChange={(e) => setEditProjInstructions(e.target.value)}
                placeholder="例如：预算 5000 以内；同行有老人，行程别太赶；汇报对象是部门总监，风格要简洁。"
                className="w-full rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-2 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
              />
            </div>
            {editingProject?.path && (
              <p className="truncate text-[11px] text-[var(--text-muted)]" title={editingProject.path}>
                绑定的文件夹：{editingProject.path}
              </p>
            )}
            <div className="flex justify-end gap-2 pt-1">
              <Button variant="ghost" size="sm" onClick={() => setEditingProject(null)}>
                取消
              </Button>
              <Button size="sm" onClick={() => void saveEditProject()}>
                保存
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
