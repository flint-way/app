import React, { useEffect, useState } from 'react';
import {
  AlertTriangle,
  ChevronDown,
  ChevronRight,
  File,
  Folder,
  FolderOpen,
  RefreshCw,
  ShieldCheck,
} from 'lucide-react';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import { apiErrorText } from '@/lib/apiError';
import type { FSNode } from '@/lib/types';

/**
 * 右栏「资料」：当前项目绑定的文件夹里的文件 + 最近改动。
 * 普通人语义——不叫资源管理器/文件树/Git 变更；没绑文件夹时说明怎么绑。
 */
function FileItem({ node, depth }: { node: FSNode; depth: number }) {
  const { previewFile } = useWorkbenchStore();
  const [open, setOpen] = useState(false);
  const [children, setChildren] = useState<FSNode[] | undefined>(node.children);
  const [loading, setLoading] = useState(false);
  const [childError, setChildError] = useState<unknown>(null);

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
        setChildError(null);
      } catch (e) {
        setChildError(e); // 不伪装成空目录；children 保持 undefined 可重试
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
        className="flex w-full cursor-pointer items-center gap-1.5 rounded-md py-1 pr-2 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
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
            <File className="h-3.5 w-3.5 shrink-0 text-[var(--accent-hover)]" />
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
          ) : childError ? (
            <div
              style={{ paddingLeft: `${24 + depth * 12}px` }}
              className="py-1 text-[11px] text-[var(--danger)]"
            >
              读取目录失败：{apiErrorText(childError)}（收起再展开重试）
            </div>
          ) : (
            (children || []).map((c) => <FileItem key={c.path} node={c} depth={depth + 1} />)
          )}
        </div>
      )}
    </div>
  );
}

export function FilesPane() {
  const {
    projectItems,
    activeProjectId,
    fileTree,
    loadFileTree,
    changes,
    loadChanges,
    previewDiff,
    workdir,
    workspaceScope,
    panelErrors,
  } = useWorkbenchStore();
  const [showChanges, setShowChanges] = useState(true);
  const activeProject = projectItems.find((p) => p.id === activeProjectId);

  useEffect(() => {
    void loadFileTree();
    void loadChanges();
  }, [loadFileTree, loadChanges, activeProjectId]);

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <PaneLoadError
        error={panelErrors.files || panelErrors.changes || panelErrors.projects}
        onRetry={() => {
          void loadFileTree();
          void loadChanges();
        }}
        label="加载文件/最近改动失败"
      />
      <div className="flex items-center justify-between gap-2 pb-2">
        <div className="min-w-0">
          <div className="truncate text-xs font-medium text-[var(--text-primary)]">
            {activeProject?.needs_reauth
              ? `「${activeProject.name}」需重新授权`
              : activeProject
                ? activeProject.path
                  ? `「${activeProject.name}」的文件夹`
                  : `「${activeProject.name}」还没绑文件夹`
                : workspaceScope === 'default'
                  ? '默认工作区'
                  : '我的资料'}
          </div>
          <div className="truncate text-[11px] text-[var(--text-muted)]" title={workdir}>
            {activeProject && !activeProject.path
              ? '在左侧项目菜单里可以绑一个文件夹，助理就会在里面干活'
              : workdir || '助理当前干活的地方'}
          </div>
        </div>
        <button
          type="button"
          onClick={() => {
            void loadFileTree();
            void loadChanges();
          }}
          title="刷新"
          className="shrink-0 cursor-pointer rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <RefreshCw className="h-3.5 w-3.5" />
        </button>
      </div>

      {/* 授权范围明示：助理现在到底能访问哪里，一眼看清 */}
      {activeProject?.needs_reauth ? (
        <div className="mb-2 shrink-0 rounded-lg border border-[var(--warning)]/40 bg-[var(--warning)]/10 px-2.5 py-2 text-[11px] leading-relaxed text-[var(--text-secondary)]">
          <div className="flex items-center gap-1.5 font-medium text-[var(--warning)]">
            <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
            旧默认授权已收回，需重新授权
          </div>
          <p className="mt-1">
            旧版本曾把你的整个用户目录（{activeProject.path}）当默认工作区，你并没有选过。现在已收回：
            助理暂时只能用它自己的默认工作区。想让它处理某个文件夹，在左侧项目菜单里重新选择文件夹授权。
          </p>
        </div>
      ) : (
        <div className="mb-2 shrink-0 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] px-2.5 py-2 text-[11px] leading-relaxed text-[var(--text-muted)]">
          <div className="flex items-center gap-1.5 font-medium text-[var(--text-secondary)]">
            <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--success)]" />
            {workspaceScope === 'default'
              ? '授权范围：仅默认工作区'
              : workspaceScope === 'home'
                ? '授权范围：整个用户目录（你显式授权）'
                : '授权范围：你绑定的这个文件夹'}
          </div>
          <p className="mt-1 break-all font-mono text-[10px]">{workdir}</p>
          <p className="mt-1">
            {workspaceScope === 'default'
              ? '这是 Flintway 自己的工作目录，你没有授权任何个人文件夹，助理看不到你的用户目录。想让它处理其他文件，在左侧建项目并绑一个文件夹即可。'
              : workspaceScope === 'home'
                ? '范围较大：助理能访问你用户目录下的文件。若非有意，建议在左侧项目菜单改绑一个具体文件夹。'
                : '助理只能在这个文件夹里读写。换文件夹或解绑，在左侧项目菜单里操作。'}
          </p>
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto">
        {fileTree.length === 0 ? (
          <div className="px-2 py-6 text-center text-xs leading-relaxed text-[var(--text-muted)]">
            这里还空着。
            <br />
            {workspaceScope === 'default'
              ? '让助理写一份东西，成果会先放在这个默认工作区里；要处理你自己的文件，先绑一个文件夹授权。'
              : '让助理写一份东西、整理一批文件，成果会出现在这里。'}
          </div>
        ) : (
          fileTree.map((node) => <FileItem key={node.path} node={node} depth={0} />)
        )}
      </div>

      {changes.length > 0 && (
        <div className="mt-2 shrink-0 border-t border-[var(--border-subtle)] pt-2">
          <button
            type="button"
            onClick={() => setShowChanges((v) => !v)}
            className="flex w-full cursor-pointer items-center gap-1 px-1 py-1 text-[11px] font-medium text-[var(--text-muted)] hover:text-[var(--text-primary)]"
          >
            {showChanges ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}
            最近改动（{changes.length}）
          </button>
          {showChanges && (
            <div className="max-h-44 space-y-0.5 overflow-y-auto">
              {changes.map((c) => (
                <button
                  key={c.path}
                  type="button"
                  onClick={() => previewDiff(c)}
                  title={c.path}
                  className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <span className="truncate">{c.path}</span>
                  <span
                    className={cn(
                      'shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium',
                      'bg-[var(--bg-elevated)] text-[var(--warning)]'
                    )}
                  >
                    已改动
                  </span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
