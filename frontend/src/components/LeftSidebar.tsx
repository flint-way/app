import React, { useState } from 'react';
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
  FolderPlus,
  GitBranch,
  MessageSquare,
  MoreHorizontal,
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
import type { FSNode, SessionItem } from '@/lib/types';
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
              <FolderOpen className="h-3.5 w-3.5 shrink-0 text-amber-400/90" />
            ) : (
              <Folder className="h-3.5 w-3.5 shrink-0 text-amber-400/80" />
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
    setNewSessionModalOpen,
    setDeleteSessionTarget,
    setWorkspaceModalOpen,
    openWorkbenchTab,
  } = useUIStore();
  const {
    projects,
    workdir,
    loadProjects,
    changeWorkspace,
    removeProject,
    sessions,
    currentSessionId,
    switchSession,
    renameSession,
    archiveSession,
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

  const activeSessions = sessions.filter((s) => !s.archived);
  const archivedSessions = sessions.filter((s) => s.archived);

  const openWorkspacePicker = async () => {
    if (platformMode === 'desktop' && caps.hostBridge) {
      const res = await callNative('workspace.pick');
      if (res?.ok && typeof res.path === 'string' && res.path) {
        await changeWorkspace(res.path);
      }
      return;
    }
    setWorkspaceModalOpen(true);
  };

  const isDesktop = platformMode === 'desktop';
  const effectiveView = isDesktop ? leftView : 'sessions';

  if (leftCollapsed) return null;

  const submitRename = async (s: SessionItem) => {
    const next = renameText.trim();
    setRenamingId(null);
    if (next && next !== s.title) {
      await renameSession(s.id, next);
    }
  };

  return (
    <aside className="flex h-full w-64 shrink-0 flex-col overflow-hidden border-r border-[var(--border-subtle)] bg-[var(--bg-surface)]">
      {isDesktop && (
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
              {/* Projects Section (Desktop only) */}
              {isDesktop && (
              <div className="flex max-h-[38%] flex-col border-b border-[var(--border-subtle)]">
                <div className="flex items-center justify-between px-3 py-2">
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
                      onClick={openWorkspacePicker}
                      title="添加项目（选择工作区目录）"
                      className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      <FolderPlus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                <div className="flex-1 overflow-y-auto px-1.5 pb-2 space-y-0.5">
                  {projects.length === 0 ? (
                    <div className="px-2 py-3 text-center text-[11px] text-[var(--text-muted)]">
                      暂无项目，点击右上角添加
                    </div>
                  ) : (
                    projects.map((p) => {
                      const active = normPath(p.path) === normPath(workdir);
                      return (
                        <div
                          key={p.path}
                          onClick={() => {
                            if (!active) void changeWorkspace(p.path);
                          }}
                          title={p.path}
                          className={cn(
                            'group flex items-center justify-between rounded-md px-2 py-1.5 text-xs transition-colors cursor-pointer',
                            active
                              ? 'bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                              : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                          )}
                        >
                          <div className="flex min-w-0 items-center gap-1.5">
                            <Folder className="h-3.5 w-3.5 shrink-0 opacity-80" />
                            <span className="truncate">{p.name || p.path}</span>
                          </div>
                          <div
                            className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 transition-opacity"
                            onClick={(e) => e.stopPropagation()}
                          >
                            <DropdownMenu>
                              <DropdownMenuTrigger asChild>
                                <button
                                  type="button"
                                  className="rounded p-0.5 hover:bg-[var(--bg-muted)] cursor-pointer"
                                  title="更多操作"
                                >
                                  <MoreHorizontal className="h-3.5 w-3.5" />
                                </button>
                              </DropdownMenuTrigger>
                              <DropdownMenuContent>
                                {!active && (
                                  <DropdownMenuItem onClick={() => void changeWorkspace(p.path)}>
                                    <Folder className="h-3.5 w-3.5" /> 切换到此项目
                                  </DropdownMenuItem>
                                )}
                                <DropdownMenuItem
                                  onClick={async () => {
                                    if (!active) await changeWorkspace(p.path);
                                    setNewSessionModalOpen(true);
                                  }}
                                >
                                  <Plus className="h-3.5 w-3.5" /> 新建对话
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
                                {!active && (
                                  <>
                                    <DropdownMenuSeparator />
                                    <DropdownMenuItem
                                      danger
                                      onClick={() => void removeProject(p.path)}
                                    >
                                      <Trash2 className="h-3.5 w-3.5" /> 从列表移除
                                    </DropdownMenuItem>
                                  </>
                                )}
                              </DropdownMenuContent>
                            </DropdownMenu>
                          </div>
                        </div>
                      );
                    })
                  )}
                </div>
              </div>
              )}

              {/* Conversations Section */}
              <div className="flex flex-1 flex-col overflow-hidden">
                <div className="flex items-center justify-between px-3 py-2">
                  <span className="flex items-center gap-1.5 text-[11px] font-semibold tracking-wider text-[var(--text-muted)] uppercase">
                    <MessageSquare className="h-3.5 w-3.5" />
                    对话
                  </span>
                  <button
                    type="button"
                    onClick={() => setNewSessionModalOpen(true)}
                    title="新建对话 (Ctrl+K)"
                    className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    <Plus className="h-3.5 w-3.5" />
                  </button>
                </div>

                <div className="flex-1 overflow-y-auto px-1.5 pb-2 space-y-0.5">
                  {activeSessions.map((s) => {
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
                            <span className="truncate">{s.title || s.id}</span>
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
                                  <DropdownMenuItem
                                    onClick={() => {
                                      setRenamingId(s.id);
                                      setRenameText(s.title || '');
                                    }}
                                  >
                                    <Edit2 className="h-3.5 w-3.5" /> 重命名
                                  </DropdownMenuItem>
                                  <DropdownMenuItem onClick={() => void archiveSession(s.id, true)}>
                                    <Archive className="h-3.5 w-3.5" /> 归档
                                  </DropdownMenuItem>
                                  <DropdownMenuSeparator />
                                  <DropdownMenuItem
                                    danger
                                    onClick={() => setDeleteSessionTarget(s)}
                                  >
                                    <Trash2 className="h-3.5 w-3.5" /> 删除
                                  </DropdownMenuItem>
                                </DropdownMenuContent>
                              </DropdownMenu>
                            </div>
                          </>
                        )}
                      </div>
                    );
                  })}

                  {archivedSessions.length > 0 && (
                    <div className="pt-2">
                      <button
                        type="button"
                        onClick={() => setArchivedOpen((v) => !v)}
                        className="flex w-full items-center gap-1 px-2 py-1 text-[11px] font-medium text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
                      >
                        {archivedOpen ? (
                          <ChevronDown className="h-3 w-3" />
                        ) : (
                          <ChevronRight className="h-3 w-3" />
                        )}
                        <span>已归档 ({archivedSessions.length})</span>
                      </button>
                      {archivedOpen &&
                        archivedSessions.map((s) => (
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
                                className="rounded p-0.5 text-[var(--danger)] hover:bg-red-500/10 cursor-pointer"
                              >
                                <Trash2 className="h-3 w-3" />
                              </button>
                            </div>
                          </div>
                        ))}
                    </div>
                  )}
                </div>
              </div>
            </div>
          )}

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
                      <span className="shrink-0 rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] font-semibold text-amber-400">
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
