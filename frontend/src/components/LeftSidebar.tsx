import React, { useMemo, useState } from 'react';
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  Edit2,
  FileCode2,
  Folder,
  FolderGit2,
  FolderOpen,
  FolderOutput,
  FolderPlus,
  GitBranch,
  MessageSquare,
  MoreHorizontal,
  Pin,
  PinOff,
  Plus,
  RefreshCw,
  Settings,
  Shield,
  Sparkles,
  Terminal,
  Trash2,
} from 'lucide-react';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { cn } from '@/lib/utils';
import type { FSNode, ProjectItem, SessionItem } from '@/lib/types';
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

function normPath(p: string) {
  return String(p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
}

function FileTreeItem({ node, depth }: { node: FSNode; depth: number }) {
  const { previewFile } = useWorkbenchStore();
  const [open, setOpen] = useState(false);
  const [children, setChildren] = useState<FSNode[] | undefined>(node.children);
  const [loading, setLoading] = useState(false);

  const toggle = async () => {
    if (!node.is_dir) {
      await previewFile(node.path);
      return;
    }
    const next = !open;
    setOpen(next);
    if (next && !children) {
      setLoading(true);
      try {
        const res = await api.getFSTree(node.path, 1);
        setChildren(res.nodes || []);
      } catch {
        setChildren([]);
      } finally {
        setLoading(false);
      }
    }
  };

  return (
    <div>
      <button
        type="button"
        onClick={toggle}
        style={{ paddingLeft: `${8 + depth * 12}px` }}
        className="flex w-full items-center gap-1.5 rounded-md py-1 pr-2 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
        title={node.path}
      >
        {node.is_dir ? (
          <>
            {open ? (
              <ChevronDown className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
            )}
            {open ? (
              <FolderOpen className="h-3.5 w-3.5 shrink-0 text-[var(--warning)]/90" />
            ) : (
              <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--warning)]/80" />
            )}
          </>
        ) : (
          <>
            <span className="w-3.5 shrink-0" />
            <FileCode2 className="h-3.5 w-3.5 shrink-0 text-[var(--accent-hover)]" />
          </>
        )}
        <span className="truncate">{node.name}</span>
      </button>
      {node.is_dir && open && (
        <div>
          {loading ? (
            <div
              style={{ paddingLeft: `${24 + depth * 12}px` }}
              className="py-1 text-[11px] text-[var(--text-muted)]"
            >
              加载中…
            </div>
          ) : (
            (children || []).map((c) => <FileTreeItem key={c.path} node={c} depth={depth + 1} />)
          )}
        </div>
      )}
    </div>
  );
}

export function LeftSidebar() {
  const {
    leftCollapsed,
    leftView,
    setLeftView,
    setDeleteSessionTarget,
    setWorkspaceModalOpen,
    openWorkbenchTab,
  } = useUIStore();
  const {
    projectItems,
    activeProjectId,
    loadProjects,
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
    fileTree,
    loadFileTree,
    changes,
    loadChanges,
    previewDiff,
    currentModel,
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

  const sortByPinned = (list: SessionItem[]) =>
    [...list].sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)));

  const independentSessions = useMemo(
    () => sortByPinned(sessions.filter((s) => !s.archived && !s.project_id)),
    [sessions]
  );
  const archivedSessions = useMemo(() => sessions.filter((s) => s.archived), [sessions]);

  const openProjectPicker = async () => {
    if (platformMode === 'desktop' && caps.hostBridge) {
      const res = await callNative('workspace.pick');
      if (res?.ok && typeof res.path === 'string' && res.path) {
        await importProject({ path: res.path });
      }
      return;
    }
    setWorkspaceModalOpen(true);
  };

  const isDesktop = platformMode === 'desktop';
  const hasActiveProject = Boolean(activeProjectId);
  const effectiveView = isDesktop && hasActiveProject ? leftView : 'sessions';

  if (leftCollapsed) return null;

  const submitRename = async (s: SessionItem) => {
    const next = renameText.trim();
    setRenamingId(null);
    if (next && next !== s.title) {
      await renameSession(s.id, next);
    }
  };

  const isProjExpanded = (pid: string) => {
    if (pid in expandedProjects) return expandedProjects[pid];
    return pid === activeProjectId;
  };

  const toggleProjectExpand = (pid: string) => {
    setExpandedProjects((prev) => ({ ...prev, [pid]: !isProjExpanded(pid) }));
  };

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

  const renderSessionRow = (s: SessionItem, inProject: boolean) => {
    const active = s.id === currentSessionId;
    const isRenaming = renamingId === s.id;
    return (
      <div
        key={s.id}
        onClick={() => {
          if (!isRenaming) void switchSession(s.id);
        }}
        className={cn(
          'group flex items-center justify-between rounded-md px-2 py-1.5 text-xs transition-colors cursor-pointer',
          active
            ? 'bg-[var(--bg-elevated)] text-[var(--text-primary)] font-medium border border-[var(--border-subtle)]'
            : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] border border-transparent'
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
              <span className="truncate">{s.title || s.id}</span>
            </div>
            <div
              className="flex items-center opacity-0 group-hover:opacity-100 transition-opacity"
              onClick={(e) => e.stopPropagation()}
            >
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <button
                    type="button"
                    className="rounded p-0.5 hover:bg-[var(--bg-muted)] cursor-pointer"
                  >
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
                  {inProject ? (
                    <DropdownMenuItem onClick={() => void moveSession(s.id, '')}>
                      <FolderOutput className="h-3.5 w-3.5" /> 移出为独立对话
                    </DropdownMenuItem>
                  ) : (
                    projectItems.length > 0 && (
                      <>
                        <DropdownMenuSeparator />
                        {projectItems.map((proj) => (
                          <DropdownMenuItem
                            key={proj.id}
                            onClick={() => void moveSession(s.id, proj.id)}
                          >
                            <Folder className="h-3.5 w-3.5" /> 移入「{proj.name}」
                          </DropdownMenuItem>
                        ))}
                      </>
                    )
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

  return (
    <aside className="flex h-full w-64 shrink-0 flex-col overflow-hidden border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
      {isDesktop && hasActiveProject && (
        <div className="grid grid-cols-3 gap-1 border-b border-[var(--border-subtle)] p-1.5">
          <button
            type="button"
            onClick={() => setLeftView('sessions')}
            className={cn(
              'flex items-center justify-center gap-1 rounded-md py-1 text-[11px] font-medium transition-colors cursor-pointer',
              effectiveView === 'sessions'
                ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            )}
          >
            <MessageSquare className="h-3 w-3" />
            <span>会话</span>
          </button>
          <button
            type="button"
            onClick={() => setLeftView('explorer')}
            className={cn(
              'flex items-center justify-center gap-1 rounded-md py-1 text-[11px] font-medium transition-colors cursor-pointer',
              effectiveView === 'explorer'
                ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            )}
          >
            <Folder className="h-3 w-3" />
            <span>文件</span>
          </button>
          <button
            type="button"
            onClick={() => setLeftView('changes')}
            className={cn(
              'flex items-center justify-center gap-1 rounded-md py-1 text-[11px] font-medium transition-colors cursor-pointer',
              effectiveView === 'changes'
                ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            )}
          >
            <GitBranch className="h-3 w-3" />
            <span>Git{changes.length > 0 ? ` (${changes.length})` : ''}</span>
          </button>
        </div>
      )}

          {effectiveView === 'sessions' && (
            <div className="flex flex-1 flex-col overflow-hidden">
              <div className="flex-1 overflow-y-auto px-1.5 py-2 space-y-3">
                {/* 1. Independent Conversations Track */}
                <div>
                  <div className="flex items-center justify-between px-1.5 pb-1">
                    <span className="flex items-center gap-1.5 text-[11px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                      <MessageSquare className="h-3.5 w-3.5" />
                      对话
                    </span>
                    <button
                      type="button"
                      onClick={() => void createSession('新对话')}
                      title="新建独立对话 (Ctrl+K)"
                      className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                  <div className="space-y-0.5">
                    {independentSessions.length === 0 ? (
                      <div className="px-2 py-2 text-[11px] text-[var(--text-muted)]">
                        点击 + 开始个人助理对话
                      </div>
                    ) : (
                      independentSessions.map((s) => renderSessionRow(s, false))
                    )}
                  </div>
                </div>

                {/* 2. Projects Track */}
                <div className="border-t border-[var(--border-subtle)] pt-2">
                  <div className="flex items-center justify-between px-1.5 pb-1">
                    <span className="flex items-center gap-1.5 text-[11px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                      <FolderGit2 className="h-3.5 w-3.5" />
                      项目
                    </span>
                    <div className="flex items-center gap-0.5">
                      <button
                        type="button"
                        onClick={() => void loadProjects()}
                        title="刷新项目列表"
                        className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                      >
                        <RefreshCw className="h-3 w-3" />
                      </button>
                      <button
                        type="button"
                        onClick={openProjectPicker}
                        title="导入本地项目目录"
                        className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                      >
                        <FolderPlus className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>

                  {projectItems.length === 0 ? (
                    <div className="px-2 py-2 text-[11px] text-[var(--text-muted)]">
                      暂无绑定项目，按需点击右上角导入
                    </div>
                  ) : (
                    <div className="space-y-1">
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
                              title={p.path}
                              className={cn(
                                'group flex items-center justify-between rounded-md px-1.5 py-1.5 text-xs transition-colors cursor-pointer',
                                active
                                  ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                              )}
                            >
                              <div className="flex min-w-0 items-center gap-1">
                                {expanded ? (
                                  <ChevronDown className="h-3 w-3 shrink-0 opacity-70" />
                                ) : (
                                  <ChevronRight className="h-3 w-3 shrink-0 opacity-70" />
                                )}
                                <Folder className="h-3.5 w-3.5 shrink-0 opacity-85" />
                                <span className="truncate">{p.name}</span>
                              </div>
                              <div
                                className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 transition-opacity"
                                onClick={(e) => e.stopPropagation()}
                              >
                                <button
                                  type="button"
                                  onClick={() => {
                                    setExpandedProjects((prev) => ({ ...prev, [p.id]: true }));
                                    void createSession('新对话', p.id);
                                  }}
                                  title="在此项目中新建对话"
                                  className="rounded p-0.5 hover:bg-[var(--bg-muted)] cursor-pointer"
                                >
                                  <Plus className="h-3.5 w-3.5" />
                                </button>
                                <DropdownMenu>
                                  <DropdownMenuTrigger asChild>
                                    <button
                                      type="button"
                                      className="rounded p-0.5 hover:bg-[var(--bg-muted)] cursor-pointer"
                                      title="项目操作"
                                    >
                                      <MoreHorizontal className="h-3.5 w-3.5" />
                                    </button>
                                  </DropdownMenuTrigger>
                                  <DropdownMenuContent>
                                    <DropdownMenuItem onClick={() => openEditProject(p)}>
                                      <Edit2 className="h-3.5 w-3.5" /> 编辑名称与指令
                                    </DropdownMenuItem>
                                    {caps.desktopShell && (
                                      <>
                                        <DropdownMenuSeparator />
                                        <DropdownMenuItem
                                          onClick={() => void callNative('shell.reveal', { path: p.path })}
                                        >
                                          <FolderOpen className="h-3.5 w-3.5" /> 在文件管理器中显示
                                        </DropdownMenuItem>
                                        <DropdownMenuItem
                                          onClick={() => void callNative('shell.openTerminal', { path: p.path })}
                                        >
                                          <Terminal className="h-3.5 w-3.5" /> 在终端中打开
                                        </DropdownMenuItem>
                                      </>
                                    )}
                                    <DropdownMenuSeparator />
                                    <DropdownMenuItem danger onClick={() => void deleteProject(p.id)}>
                                      <Trash2 className="h-3.5 w-3.5" /> 移除项目
                                    </DropdownMenuItem>
                                  </DropdownMenuContent>
                                </DropdownMenu>
                              </div>
                            </div>

                            {expanded && (
                              <div className="ml-3 border-l border-[var(--border-subtle)] pl-1.5 space-y-0.5">
                                {projSessions.length === 0 ? (
                                  <button
                                    type="button"
                                    onClick={() => void createSession('新对话', p.id)}
                                    className="w-full rounded px-2 py-1 text-left text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                                  >
                                    + 新建项目对话
                                  </button>
                                ) : (
                                  projSessions.map((s) => renderSessionRow(s, true))
                                )}
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>

                {/* 3. Archived Sessions */}
                {archivedSessions.length > 0 && (
                  <div className="border-t border-[var(--border-subtle)] pt-2">
                    <button
                      type="button"
                      onClick={() => setArchivedOpen((v) => !v)}
                      className="flex w-full items-center gap-1 px-1.5 py-1 text-[11px] font-medium text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      {archivedOpen ? (
                        <ChevronDown className="h-3 w-3" />
                      ) : (
                        <ChevronRight className="h-3 w-3" />
                      )}
                      <span>已归档 ({archivedSessions.length})</span>
                    </button>
                    {archivedOpen && (
                      <div className="mt-0.5 space-y-0.5">
                        {archivedSessions.map((s) => (
                          <div
                            key={s.id}
                            onClick={() => void switchSession(s.id)}
                            className="group flex items-center justify-between rounded-md px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                          >
                            <span className="truncate">{s.title || s.id}</span>
                            <div
                              className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100"
                              onClick={(e) => e.stopPropagation()}
                            >
                              <button
                                type="button"
                                onClick={() => void archiveSession(s.id, false)}
                                title="取消归档"
                                className="rounded p-0.5 hover:bg-[var(--bg-muted)] cursor-pointer"
                              >
                                <ArchiveRestore className="h-3 w-3" />
                              </button>
                              <button
                                type="button"
                                onClick={() => setDeleteSessionTarget(s)}
                                title="删除"
                                className="rounded p-0.5 text-[var(--danger)] hover:bg-[var(--danger)]/10 cursor-pointer"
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
              </div>
            </div>
          )}

          {/* Edit Project Dialog */}
          <Dialog open={Boolean(editingProject)} onOpenChange={(open) => !open && setEditingProject(null)}>
            <DialogContent className="max-w-md">
              <DialogHeader>
                <DialogTitle>编辑项目设置</DialogTitle>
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
                    项目专属指令（切入该项目对话时自动注入上下文）
                  </label>
                  <textarea
                    rows={4}
                    value={editProjInstructions}
                    onChange={(e) => setEditProjInstructions(e.target.value)}
                    placeholder="例如：本项目是 Go + Wails v3 桌面端，修改代码后优先运行 go test ./..."
                    className="w-full rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-2 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
                  />
                </div>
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

          {isDesktop && effectiveView === 'explorer' && (
            <div className="flex flex-1 flex-col overflow-hidden">
              <div className="flex items-center justify-between border-b border-[var(--border-subtle)] px-3 py-2">
                <span className="text-[11px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                  资源管理器
                </span>
                <button
                  type="button"
                  onClick={() => void loadFileTree()}
                  title="刷新文件树"
                  className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                >
                  <RefreshCw className="h-3 w-3" />
                </button>
              </div>
              <div className="flex-1 overflow-y-auto p-1.5">
                {fileTree.length === 0 ? (
                  <div className="p-3 text-center text-xs text-[var(--text-muted)]">工作区暂无文件</div>
                ) : (
                  fileTree.map((node) => <FileTreeItem key={node.path} node={node} depth={0} />)
                )}
              </div>
            </div>
          )}

          {isDesktop && effectiveView === 'changes' && (
            <div className="flex flex-1 flex-col overflow-hidden">
              <div className="flex items-center justify-between border-b border-[var(--border-subtle)] px-3 py-2">
                <span className="text-[11px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                  源码变更
                </span>
                <button
                  type="button"
                  onClick={() => void loadChanges()}
                  title="刷新 Git 状态"
                  className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                >
                  <RefreshCw className="h-3 w-3" />
                </button>
              </div>
              <div className="flex-1 overflow-y-auto p-1.5 space-y-0.5">
                {changes.length === 0 ? (
                  <div className="p-4 text-center text-xs text-[var(--text-muted)]">
                    工作区干净，暂无未提交变更
                  </div>
                ) : (
                  changes.map((c) => (
                    <button
                      key={c.path}
                      type="button"
                      onClick={() => previewDiff(c)}
                      title={c.path}
                      className="flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      <span className="truncate">{c.path}</span>
                      <span className="shrink-0 rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] font-semibold text-[var(--warning)]">
                        {c.status}
                      </span>
                    </button>
                  ))
                )}
              </div>
            </div>
          )}

          {/* Sidebar Footer */}
          <div className="border-t border-[var(--border-subtle)] p-2 space-y-1">
            <button
              type="button"
              onClick={() => openWorkbenchTab('models')}
              className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <Sparkles className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
              <div className="min-w-0 flex-1">
                <div className="text-[11px] font-medium leading-tight">模型配置</div>
                <div className="truncate text-[10px] text-[var(--text-muted)]">
                  {currentModel || '未配置'}
                </div>
              </div>
            </button>
            <div className="grid grid-cols-2 gap-1">
              <button
                type="button"
                onClick={() => openWorkbenchTab('permissions')}
                className="flex items-center justify-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <Shield className="h-3 w-3" />
                <span>权限审批</span>
              </button>
              <button
                type="button"
                onClick={() => openWorkbenchTab('settings')}
                className="flex items-center justify-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] py-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <Settings className="h-3 w-3" />
                <span>设置</span>
              </button>
            </div>
          </div>
    </aside>
  );
}
