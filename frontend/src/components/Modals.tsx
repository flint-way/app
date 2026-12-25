import React, { useEffect, useMemo, useState } from 'react';
import { Command } from 'cmdk';
import { ArrowUp, Folder, FolderOpen, Search, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { useFlintway } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { cn } from '@/lib/utils';
import type { WorkspaceBrowseData } from '@/lib/types';

export function CommandPalette() {
  const {
    cmdPaletteOpen,
    setCmdPaletteOpen,
    setNewSessionModalOpen,
    toggleTheme,
    setPermissionMode,
    grantFastL1,
    setLeftView,
    setLeftCollapsed,
    openWorkbenchTab,
    loadFileTree,
    loadChanges,
    refreshMetrics,
    clearQueue,
    insertIntoComposer,
    pickAttachments,
    setWorkspaceModalOpen,
    platformMode,
    caps,
    hasCap,
    callNative,
    changeWorkspace,
    workdir,
    recordTaskHistory,
    toggleWindowPin,
    openNewWindow,
    readClipboardToComposer,
  } = useFlintway();

  const commands = useMemo(
    () => [
      {
        name: '新建会话',
        hint: 'Ctrl+K',
        run: () => setNewSessionModalOpen(true),
      },
      {
        name: '切换深 / 浅主题',
        hint: '外观',
        run: () => toggleTheme(),
      },
      {
        name: '权限：只读',
        hint: 'Read-Only',
        run: () => void setPermissionMode('readonly'),
      },
      {
        name: '权限：人工审批',
        hint: 'Ask',
        run: () => void setPermissionMode('ask'),
      },
      {
        name: '权限：快速模式',
        hint: 'Fast',
        run: () => void setPermissionMode('fast'),
      },
      {
        name: '权限：自动放行',
        hint: 'Auto',
        run: () => void setPermissionMode('auto'),
      },
      {
        name: '权限：一键放行全部非高危',
        hint: 'Fast Allow',
        run: () => void grantFastL1(),
      },
      {
        name: '左栏：项目与对话',
        hint: 'View',
        run: () => {
          setLeftView('sessions');
          setLeftCollapsed(false);
        },
      },
      {
        name: '左栏：资源管理器',
        hint: 'View',
        run: () => {
          setLeftView('explorer');
          setLeftCollapsed(false);
        },
      },
      {
        name: '左栏：源码变更',
        hint: 'View',
        run: () => {
          setLeftView('changes');
          setLeftCollapsed(false);
        },
      },
      { name: '工作台：代码 / Diff', hint: 'Workbench', run: () => openWorkbenchTab('preview') },
      { name: '工作台：工具', hint: 'Workbench', run: () => openWorkbenchTab('tools') },
      { name: '工作台：模型配置', hint: 'Workbench', run: () => openWorkbenchTab('models') },
      { name: '工作台：权限', hint: 'Workbench', run: () => openWorkbenchTab('permissions') },
      { name: '工作台：指标', hint: 'Workbench', run: () => openWorkbenchTab('metrics') },
      { name: '工作台：知识库与提示词', hint: 'Workbench', run: () => openWorkbenchTab('config') },
      { name: '工作台：扩展', hint: 'Workbench', run: () => openWorkbenchTab('extensions') },
      { name: '工作台：任务中心', hint: 'Workbench', run: () => openWorkbenchTab('tasks') },
      { name: '工作台：本地终端', hint: '桌面', cap: 'desktop-shell', run: () => openWorkbenchTab('terminal') },
      { name: '工作台：设置', hint: 'Workbench', run: () => openWorkbenchTab('settings') },
      { name: '刷新文件树', hint: 'Explorer', run: () => void loadFileTree() },
      { name: '刷新 Git 变更', hint: 'Changes', run: () => void loadChanges() },
      { name: '刷新运行指标', hint: 'Metrics', run: () => void refreshMetrics() },
      { name: '清空插队队列', hint: 'Queue', run: () => void clearQueue() },
      {
        name: '扩展：生成一个新插件方案',
        hint: '创造模式',
        run: () => {
          insertIntoComposer(
            '请基于现有 tool.Tool 接口，帮我设计一个新的内置插件：说明用途、入参 JSON schema、执行逻辑、风险等级，以及需要写进 tools_config.json 的配置项。'
          );
          toast.success('已填入创造模式提示词');
        },
      },
      {
        name: '添加附件',
        hint: caps.nativeFiles ? '原生选择' : '上传',
        run: () => void pickAttachments(),
      },
      {
        name: '切换工作区目录',
        hint: '工作区',
        run: async () => {
          if (platformMode === 'desktop' && caps.hostBridge) {
            const res = await callNative('workspace.pick');
            if (res?.ok && typeof res.path === 'string' && res.path) {
              await changeWorkspace(res.path);
            }
          } else {
            setWorkspaceModalOpen(true);
          }
        },
      },
      {
        name: '工作区：在文件管理器中显示',
        hint: '桌面',
        cap: 'desktop-shell',
        run: () => void callNative('shell.reveal', { path: workdir }),
      },
      {
        name: '工作区：在终端中打开',
        hint: '桌面',
        cap: 'desktop-shell',
        run: () => void callNative('shell.openTerminal', { path: workdir }),
      },
      {
        name: '窗口：最小化',
        hint: '桌面',
        cap: 'native-window',
        run: () => void callNative('window.minimize'),
      },
      {
        name: '窗口：最大化',
        hint: '桌面',
        cap: 'native-window',
        run: () => void callNative('window.maximize'),
      },
      {
        name: '窗口：切换置顶 (Always on Top)',
        hint: '桌面',
        cap: 'native-window',
        run: () => void toggleWindowPin(),
      },
      {
        name: '窗口：新建独立窗口',
        hint: '桌面',
        cap: 'native-window',
        run: () => void openNewWindow(),
      },
      {
        name: '剪贴板：读取并导入提问',
        hint: '桌面',
        cap: 'host-bridge',
        run: () => void readClipboardToComposer(),
      },
      {
        name: '关于 Flintway',
        hint: '品牌',
        run: () => toast.info('Flintway · 自主推演、沙盒执行与多智能体编排工作台'),
      },
    ],
    [
      setNewSessionModalOpen,
      toggleTheme,
      setPermissionMode,
      grantFastL1,
      setLeftView,
      setLeftCollapsed,
      openWorkbenchTab,
      loadFileTree,
      loadChanges,
      refreshMetrics,
      clearQueue,
      insertIntoComposer,
      caps.nativeFiles,
      caps.hostBridge,
      pickAttachments,
      platformMode,
      callNative,
      changeWorkspace,
      setWorkspaceModalOpen,
      workdir,
    ]
  );

  return (
    <Dialog open={cmdPaletteOpen} onOpenChange={setCmdPaletteOpen}>
      <DialogContent className="max-w-lg overflow-hidden p-0">
        <Command className="flex flex-col bg-[var(--bg-surface)] text-[var(--text-primary)]">
          <div className="flex items-center border-b border-[var(--border-subtle)] px-3">
            <Search className="mr-2 h-4 w-4 shrink-0 text-[var(--text-muted)]" />
            <Command.Input
              autoFocus
              placeholder="搜索命令…"
              className="h-10 w-full bg-transparent text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none"
            />
          </div>
          <Command.List className="max-h-72 overflow-y-auto p-1.5">
            <Command.Empty className="py-6 text-center text-xs text-[var(--text-muted)]">
              没有匹配的命令
            </Command.Empty>
            {commands.map((c) => {
              const off = Boolean(c.cap && !hasCap(c.cap));
              return (
                <Command.Item
                  key={c.name}
                  value={`${c.name} ${c.hint}`}
                  onSelect={() => {
                    setCmdPaletteOpen(false);
                    if (off) {
                      toast.info('该命令需要桌面端宿主支持');
                      return;
                    }
                    c.run();
                    recordTaskHistory(c.name);
                  }}
                  className={cn(
                    'flex cursor-pointer items-center justify-between rounded-md px-2.5 py-2 text-xs aria-selected:bg-[var(--accent-soft)] aria-selected:text-[var(--accent-hover)]',
                    off && 'opacity-45'
                  )}
                >
                  <span>{c.name}</span>
                  <span className="text-[11px] text-[var(--text-muted)]">
                    {off ? '需桌面端' : c.hint}
                  </span>
                </Command.Item>
              );
            })}
          </Command.List>
          <div className="flex items-center justify-between border-t border-[var(--border-subtle)] px-3 py-1.5 text-[10px] text-[var(--text-muted)]">
            <span>↑↓ 选择 · Enter 执行 · Esc 关闭</span>
            <span>Ctrl+Shift+P</span>
          </div>
        </Command>
      </DialogContent>
    </Dialog>
  );
}

export function WorkspaceBrowserModal() {
  const { workspaceModalOpen, setWorkspaceModalOpen, workdir, changeWorkspace } = useFlintway();
  const [pathInput, setPathInput] = useState('');
  const [data, setData] = useState<WorkspaceBrowseData | null>(null);
  const [loading, setLoading] = useState(false);

  const browse = async (target?: string) => {
    setLoading(true);
    try {
      const res = await api.browseWorkspace(target);
      if (!res.ok) throw new Error(res.error || '无法读取目录');
      setData(res);
      setPathInput(res.path);
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (workspaceModalOpen) {
      void browse(workdir || '');
    }
  }, [workspaceModalOpen, workdir]);

  const handleChoose = async () => {
    if (!data?.path) return;
    const ok = await changeWorkspace(data.path);
    if (ok) setWorkspaceModalOpen(false);
  };

  return (
    <Dialog open={workspaceModalOpen} onOpenChange={setWorkspaceModalOpen}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>选择工作区目录</DialogTitle>
        </DialogHeader>
        <div className="space-y-2.5">
          <div className="flex gap-2">
            <Input
              value={pathInput}
              onChange={(e) => setPathInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void browse(pathInput.trim());
                }
              }}
              placeholder="输入目录路径，回车前往"
            />
            <Button variant="secondary" size="sm" onClick={() => void browse(pathInput.trim())}>
              前往
            </Button>
          </div>

          {data?.roots && data.roots.length > 0 && (
            <div className="flex flex-wrap gap-1.5">
              {data.roots.map((r) => (
                <button
                  key={r.path}
                  type="button"
                  onClick={() => void browse(r.path)}
                  className={cn(
                    'rounded-md border px-2 py-0.5 text-[11px] cursor-pointer',
                    r.path === data.path
                      ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent-hover)]'
                      : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)]'
                  )}
                >
                  {r.name}
                </button>
              ))}
            </div>
          )}

          <div className="h-56 overflow-y-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-1.5 space-y-0.5">
            {loading ? (
              <div className="py-10 text-center text-xs text-[var(--text-muted)]">读取目录中…</div>
            ) : (
              <>
                {data?.parent && (
                  <button
                    type="button"
                    onClick={() => void browse(data.parent)}
                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
                  >
                    <ArrowUp className="h-3.5 w-3.5" />
                    <span>上一级</span>
                  </button>
                )}
                {(data?.dirs || []).map((d) => (
                  <button
                    key={d.path}
                    type="button"
                    onClick={() => void browse(d.path)}
                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
                  >
                    <Folder className="h-3.5 w-3.5 text-amber-400" />
                    <span className="truncate">{d.name}</span>
                  </button>
                ))}
                {!data?.parent && (!data?.dirs || data.dirs.length === 0) && (
                  <div className="py-10 text-center text-xs text-[var(--text-muted)]">
                    没有可进入的子目录
                  </div>
                )}
              </>
            )}
          </div>
        </div>
        <DialogFooter className="justify-between">
          <span className="max-w-[240px] truncate font-mono text-[11px] text-[var(--text-muted)]">
            {data?.path || ''}
          </span>
          <div className="flex gap-2">
            <Button variant="ghost" onClick={() => setWorkspaceModalOpen(false)}>
              取消
            </Button>
            <Button onClick={handleChoose}>选择此目录</Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function NewSessionModal() {
  const { newSessionModalOpen, setNewSessionModalOpen, createSession } = useFlintway();
  const [title, setTitle] = useState('');

  useEffect(() => {
    if (newSessionModalOpen) setTitle('');
  }, [newSessionModalOpen]);

  const handleCreate = async () => {
    setNewSessionModalOpen(false);
    await createSession(title.trim() || '新会话');
  };

  return (
    <Dialog open={newSessionModalOpen} onOpenChange={setNewSessionModalOpen}>
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle>新建对话</DialogTitle>
        </DialogHeader>
        <div className="space-y-2">
          <label className="text-xs text-[var(--text-secondary)]">会话标题</label>
          <Input
            autoFocus
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                void handleCreate();
              }
            }}
            placeholder="例如：核心引擎重构"
          />
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={() => setNewSessionModalOpen(false)}>
            取消
          </Button>
          <Button onClick={handleCreate}>创建</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function DeleteSessionModal() {
  const { deleteSessionTarget, setDeleteSessionTarget, deleteSession } = useFlintway();

  return (
    <Dialog
      open={Boolean(deleteSessionTarget)}
      onOpenChange={(open) => {
        if (!open) setDeleteSessionTarget(null);
      }}
    >
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle>删除会话</DialogTitle>
        </DialogHeader>
        <p className="text-xs text-[var(--text-secondary)]">
          确定删除会话「{deleteSessionTarget?.title || deleteSessionTarget?.id}」吗？此操作不可恢复。
        </p>
        <DialogFooter>
          <Button variant="ghost" onClick={() => setDeleteSessionTarget(null)}>
            取消
          </Button>
          <Button
            variant="destructive"
            onClick={async () => {
              const target = deleteSessionTarget;
              setDeleteSessionTarget(null);
              if (target) await deleteSession(target.id);
            }}
          >
            删除
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function DragDropOverlay() {
  const { uploadFiles, caps } = useFlintway();
  const [active, setActive] = useState(false);

  useEffect(() => {
    if (caps.hostBridge) return; // 桌面端由 Wails EnableFileDrop 零拷贝接管
    let depth = 0;
    const hasFiles = (e: DragEvent) =>
      Boolean(e.dataTransfer && Array.from(e.dataTransfer.types || []).includes('Files'));

    const onEnter = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth += 1;
      setActive(true);
    };
    const onLeave = () => {
      depth = Math.max(0, depth - 1);
      if (depth === 0) setActive(false);
    };
    const onOver = (e: DragEvent) => {
      if (hasFiles(e)) e.preventDefault();
    };
    const onDrop = (e: DragEvent) => {
      e.preventDefault();
      depth = 0;
      setActive(false);
      const files = Array.from(e.dataTransfer?.files || []);
      if (files.length) void uploadFiles(files);
    };

    window.addEventListener('dragenter', onEnter);
    window.addEventListener('dragleave', onLeave);
    window.addEventListener('dragover', onOver);
    window.addEventListener('drop', onDrop);
    return () => {
      window.removeEventListener('dragenter', onEnter);
      window.removeEventListener('dragleave', onLeave);
      window.removeEventListener('dragover', onOver);
      window.removeEventListener('drop', onDrop);
    };
  }, [uploadFiles, caps.hostBridge]);

  if (!active) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs">
      <div className="flex flex-col items-center gap-2 rounded-2xl border border-dashed border-[var(--accent)] bg-[var(--bg-surface)] px-10 py-8 text-center shadow-2xl">
        <Upload className="h-8 w-8 text-[var(--accent)]" />
        <div className="text-sm font-semibold text-[var(--text-primary)]">松开以添加附件</div>
        <div className="text-xs text-[var(--text-muted)]">支持图片、代码与文本文件</div>
      </div>
    </div>
  );
}
