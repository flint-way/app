import React, { useMemo, useRef, useState, useSyncExternalStore } from 'react';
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
  GripVertical,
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
import { createDragToTarget, dragTransition } from '@flint-way/utils';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { cn, humanizeSessionTitle } from '@/lib/utils';
import { decidePickFolder } from '@/lib/pickFolder';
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
 *   绑了默认工作区就是该文件夹，助理在里面干活；归属项目的对话
 *   只出现在项目内。
 * - 对话区只列还没归属任何项目的对话——它本身就是「未归属」，
 *   所以行上不再打「未归属」徽标（项目徽标同理：这里没有项目对话）。
 * - 拖拽归属：对话拖到项目上 = 移入；拖回对话区 = 移出。
 *   拖拽状态机来自 @flint-way/utils 的 createDragToTarget。
 * 双区各自可折叠，状态持久化（uiStore）。
 */
/** 对话区落点的哨兵 id：落到这里 = 移出项目。 */
const CHATS_TARGET = '__chats__';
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
    projectItems: rawProjectItems,
    activeProjectId,
    importProject,
    updateProject,
    deleteProject,
    cleanupAutoProjects,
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

  // 对话区 = 未归属对话；已归属的只在各自项目内出现，不重复列。
  const unassignedSessions = useMemo(
    () => sortByPinned(sessions.filter((s) => !s.archived && !s.project_id)),
    [sessions]
  );
  const archivedSessions = useMemo(() => sessions.filter((s) => s.archived), [sessions]);

  // 项目去重：同路径（大小写/斜杠差异不算不同）只留第一条，
  // 避免旧数据里同一文件夹绑出两个同名项目（如两个 server）。
  const projectItems = useMemo(() => {
    const seen = new Set<string>();
    return rawProjectItems.filter((proj) => {
      const key = proj.path
        ? 'path:' + proj.path.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
        : 'id:' + proj.id;
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    });
  }, [rawProjectItems]);

  // 同名项目消歧：显示路径尾巴，如 server · …/agent/server
  const projectNameCounts = useMemo(() => {
    const m = new Map<string, number>();
    for (const proj of projectItems) m.set(proj.name, (m.get(proj.name) || 0) + 1);
    return m;
  }, [projectItems]);
  const pathHint = (path?: string) => {
    if (!path) return '';
    const segs = path.split(/[\\/]/).filter(Boolean);
    if (segs.length <= 2) return path;
    return '…/' + segs.slice(-2).join('/');
  };
  const projectLabel = (proj: ProjectItem) =>
    (projectNameCounts.get(proj.name) || 0) > 1 && proj.path
      ? `${proj.name}（${pathHint(proj.path)}）`
      : proj.name;

  // 同名会话消歧序号（多个「新对话」时标 ·1 ·2…）
  const sessionDupSuffix = useMemo(() => {
    const groups = new Map<string, string[]>();
    for (const sess of sessions) {
      if (sess.archived) continue;
      const title = (sess.title || '未命名对话').trim();
      groups.set(title, [...(groups.get(title) || []), sess.id]);
    }
    const suffix = new Map<string, number>();
    for (const ids of groups.values()) {
      if (ids.length > 1) ids.forEach((id, i) => suffix.set(id, i + 1));
    }
    return suffix;
  }, [sessions]);

  // 拖拽归属控制器（utils）：canDrop/onDrop 读最新 sessions/moveSession，
  // 用 ref 桥接，避免控制器随渲染重建丢拖拽状态。
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const moveSessionRef = useRef(moveSession);
  moveSessionRef.current = moveSession;
  const dnd = useMemo(
    () =>
      createDragToTarget<string, string>({
        type: 'session',
        canDrop: (sessionId, targetId) => {
          const sess = sessionsRef.current.find((x) => x.id === sessionId);
          if (!sess || sess.archived) return false;
          // 落回自己所在的项目 / 本就未归属时落对话区：无意义，拒绝并给提示态。
          return (sess.project_id || CHATS_TARGET) !== targetId;
        },
        onDrop: (sessionId, targetId) => {
          void moveSessionRef.current(sessionId, targetId === CHATS_TARGET ? '' : targetId);
        },
      }),
    []
  );
  const drag = useSyncExternalStore(dnd.subscribe, dnd.getState);
  const draggingSession = drag.draggingId
    ? sessions.find((x) => x.id === drag.draggingId)
    : undefined;

  const pickFolder = async (): Promise<string> => {
    const nativeAvailable = platformMode === 'desktop' && caps.hostBridge;
    const res = nativeAvailable ? await callNative('workspace.pick') : null;
    const outcome = decidePickFolder(nativeAvailable, res);
    if (outcome.kind === 'path') return outcome.path;
    // 原生对话框取消/失败：静默返回，绝不误弹工作区弹窗；
    // 只有网页版无原生桥才回退工作区弹窗手动选。
    if (outcome.kind === 'fallback') setWorkspaceModalOpen(true);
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

  // 同一文件夹只能绑一个项目：输入路径已绑在别的项目上时提前提示并拦住提交
  // （后端也会 409 校验，这里只是不让人白填）。
  const normalizePath = (path: string) =>
    path.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
  const dupPathProject = newProjPath.trim()
    ? projectItems.find(
        (proj) => proj.path && normalizePath(proj.path) === normalizePath(newProjPath.trim())
      )
    : undefined;

  const submitCreateProject = async () => {
    if (dupPathProject) return;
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

  const renderSessionRow = (s: SessionItem) => {
    const active = s.id === currentSessionId;
    const isRenaming = renamingId === s.id;
    const isDragging = drag.draggingId === s.id;
    return (
      <div
        key={s.id}
        data-session-row={s.id}
        {...dnd.draggableProps(s.id, { disabled: isRenaming })}
        title="点击打开对话；拖到项目上归属，拖回「对话」区移出项目"
        onClick={() => {
          if (!isRenaming) openChat(s.id);
        }}
        style={{ transition: dragTransition(['opacity', 'transform', 'background-color']) }}
        className={cn(
          'fw-menu-item group flex cursor-grab items-center justify-between rounded-md border px-2 py-1.5 text-xs active:cursor-grabbing',
          active
            ? 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] font-medium text-[var(--text-primary)]'
            : 'border-transparent text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]',
          isDragging && 'scale-[0.98] opacity-40'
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
              <GripVertical className="h-3 w-3 shrink-0 text-[var(--text-muted)] opacity-0 transition-opacity duration-200 group-hover:opacity-60" />
              {s.pinned && <Pin className="h-3 w-3 shrink-0 text-[var(--accent)]" />}
              <span className="truncate" title={humanizeSessionTitle(s.title)}>
                {humanizeSessionTitle(s.title)}
              </span>
              {sessionDupSuffix.has(s.id) && (
                <span className="shrink-0 text-[10px] text-[var(--text-muted)]">
                  ·{sessionDupSuffix.get(s.id)}
                </span>
              )}
            </div>
            <div
              className="fw-menu-actions flex items-center"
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
                      <FolderOutput className="h-3.5 w-3.5" /> 移出项目（回到对话区）
                    </DropdownMenuItem>
                  ) : null}
                  {projectItems.length > 0 && (
                    <>
                      <DropdownMenuSeparator />
                      {projectItems
                        .filter((proj) => proj.id !== s.project_id)
                        .map((proj) => (
                          <DropdownMenuItem key={proj.id} onClick={() => void moveSession(s.id, proj.id)}>
                            <Folder className="h-3.5 w-3.5" /> 移入「{projectLabel(proj)}」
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
        className="fw-menu-item flex cursor-pointer items-center gap-1.5 rounded px-0.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--text-muted)] hover:text-[var(--text-primary)]"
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
          {projectsSectionOpen && projectItems.some((p) => p.auto_candidate) && (
            <div className="mx-1 mb-1.5 rounded-lg border border-[var(--warning)]/35 bg-[var(--warning)]/8 px-2.5 py-2 text-[11px] leading-relaxed text-[var(--text-secondary)]">
              <div>
                发现 {projectItems.filter((p) => p.auto_candidate).length} 个旧版本自动创建的项目（
                {projectItems.filter((p) => p.auto_candidate).map((p) => p.name).join('、')}
                ），不是你手动建的。删掉后里面的对话会回到对话区，不会丢。
              </div>
              <div className="mt-1.5 flex gap-1.5">
                <button
                  type="button"
                  onClick={() => void cleanupAutoProjects('delete')}
                  className="cursor-pointer rounded-md bg-[var(--accent)] px-2 py-1 font-medium text-[var(--accent-fg)] hover:bg-[var(--accent-hover)]"
                >
                  一键清理
                </button>
                <button
                  type="button"
                  onClick={() => void cleanupAutoProjects('keep')}
                  className="cursor-pointer rounded-md border border-[var(--border-subtle)] px-2 py-1 hover:bg-[var(--bg-hover)]"
                >
                  保留，别再提示
                </button>
              </div>
            </div>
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
                  const dropProps = dnd.dropTargetProps(p.id);
                  const isDropOver = drag.overTargetId === p.id;
                  const isDropActive = Boolean(dropProps['data-drop-active']);
                  return (
                    <div
                      key={p.id}
                      {...dropProps}
                      onDragEnter={(e) => {
                        dropProps.onDragEnter(e);
                        // 拖到项目上先展开，让人看清会落进哪里。
                        if (draggingSession && draggingSession.project_id !== p.id) {
                          setExpandedProjects((prev) =>
                            prev[p.id] ? prev : { ...prev, [p.id]: true }
                          );
                        }
                      }}
                      style={{
                        transition: dragTransition(['background-color', 'box-shadow', 'border-color']),
                      }}
                      className={cn(
                        'space-y-0.5 rounded-md border border-transparent',
                        isDropActive && !isDropOver && 'border-dashed border-[var(--accent)]/50',
                        isDropOver &&
                          'border-[var(--accent)] bg-[var(--accent-soft)] shadow-[inset_0_0_0_1px_var(--accent)]'
                      )}
                    >
                      <div
                        onClick={() => toggleProjectExpand(p.id)}
                        title={p.path ? `绑定的文件夹：${p.path}` : '没绑文件夹的项目'}
                        className={cn(
                          'fw-menu-item group flex cursor-pointer items-center justify-between rounded-md px-1.5 py-1.5 text-xs',
                          active
                            ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent-hover)]'
                            : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-1">
                          <ChevronDown data-open={expanded} className="fw-chevron h-3 w-3 shrink-0 opacity-70" />
                          <Folder className="h-3.5 w-3.5 shrink-0 opacity-85" />
                          <span className="truncate">{p.name}</span>
                          {(projectNameCounts.get(p.name) || 0) > 1 && p.path && (
                            <span className="min-w-0 truncate text-[10px] font-normal text-[var(--text-muted)]">
                              · {pathHint(p.path)}
                            </span>
                          )}
                          {isDropOver && (
                            <span className="shrink-0 rounded bg-[var(--accent)] px-1 py-px text-[9px] font-medium text-[var(--accent-fg)]">
                              松开移入
                            </span>
                          )}
                          {p.needs_reauth && (
                            <span className="shrink-0 rounded bg-[var(--warning)]/15 px-1 py-px text-[9px] font-medium text-[var(--warning)]">
                              需重新授权
                            </span>
                          )}
                          {!p.path && (
                            <span className="shrink-0 rounded bg-[var(--bg-elevated)] px-1 py-px text-[9px] text-[var(--text-muted)]">
                              未绑文件夹
                            </span>
                          )}
                        </div>
                        <div
                          className="fw-menu-actions flex items-center gap-0.5"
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
                                    <Link2 className="h-3.5 w-3.5" />{' '}
                                    {p.needs_reauth ? '重新选择文件夹授权' : '换绑另一个文件夹'}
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
                                <Trash2 className="h-3.5 w-3.5" /> 删除项目（对话回到对话区）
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

        {/* 下：对话（只列未归属对话；拖到这里 = 移出项目） */}
        <section
          aria-label="对话"
          {...dnd.dropTargetProps(CHATS_TARGET)}
          style={{ transition: dragTransition(['background-color', 'box-shadow', 'border-color']) }}
          className={cn(
            'rounded-md border border-transparent border-t-[var(--border-subtle)] px-0.5 pt-2',
            drag.draggingId &&
              draggingSession?.project_id &&
              drag.overTargetId !== CHATS_TARGET &&
              'border-dashed border-[var(--accent)]/50',
            drag.overTargetId === CHATS_TARGET &&
              'border-[var(--accent)] bg-[var(--accent-soft)] shadow-[inset_0_0_0_1px_var(--accent)]'
          )}
        >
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
          {drag.overTargetId === CHATS_TARGET && (
            <div className="px-2 pb-1 text-[11px] font-medium text-[var(--accent-hover)]">
              松开移出项目，回到对话区
            </div>
          )}
          {chatsSectionOpen && (
            <div className="fw-list-in space-y-0.5">
              {unassignedSessions.length === 0 ? (
                <div className="px-2 py-2 text-[11px] leading-relaxed text-[var(--text-muted)]">
                  {sessions.some((x) => !x.archived && x.project_id)
                    ? '对话都在项目里了。把对话拖到这里，可以移出项目。'
                    : '还没有对话，点 + 和助理聊第一句'}
                </div>
              ) : (
                unassignedSessions.map((s) => renderSessionRow(s))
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
                        className="fw-menu-item group flex cursor-pointer items-center justify-between rounded-md px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <span className="truncate">{s.title || '未命名对话'}</span>
                        <div
                          className="fw-menu-actions flex items-center gap-0.5"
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
              {dupPathProject && (
                <p className="text-[11px] font-medium text-[var(--warning)]">
                  这个文件夹已经是项目「{dupPathProject.name}」了，不能重复建。想换个名字去编辑那个项目。
                </p>
              )}
              <p className="text-[11px] leading-relaxed text-[var(--text-muted)]">
                切换工作区不会自动建项目，项目只由你新建。旧版本自动建出的同文件夹重复项目会在启动时自动合并，里面的对话会迁到保留的项目里，不会丢。
              </p>
            </div>
            <div className="flex justify-end gap-2 pt-1">
              <Button variant="ghost" size="sm" onClick={() => setCreatingProject(false)}>
                取消
              </Button>
              <Button
                size="sm"
                disabled={Boolean(dupPathProject)}
                onClick={() => void submitCreateProject()}
              >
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
