import { useEffect, useState } from 'react';
import {
  Check,
  Edit2,
  FolderPlus,
  KeyRound,
  Plus,
  RefreshCw,
  Server,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Input } from '@/components/ui/input';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { cn } from '@/lib/utils';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';
import type { ModelGroup } from '@/lib/types';

const PRESETS = [
  { name: 'DeepSeek', base_url: 'https://api.deepseek.com/v1' },
  { name: 'OpenAI', base_url: 'https://api.openai.com/v1' },
  { name: 'OpenRouter', base_url: 'https://openrouter.ai/api/v1' },
  { name: 'Ollama (本地)', base_url: 'http://127.0.0.1:11434/v1' },
  { name: '自定义', base_url: '' },
];

export function ModelsPane() {
  const { modelsData, loadModels, switchModel, panelErrors } = useWorkbenchStore();
  const [syncing, setSyncing] = useState(false);

  // Modal state for creating / editing a Model Group
  const [modalOpen, setModalOpen] = useState(false);
  const [editingGroupId, setEditingGroupId] = useState<string | undefined>(undefined);
  const [groupName, setGroupName] = useState('');
  const [groupBaseUrl, setGroupBaseUrl] = useState('');
  const [groupApiKey, setGroupApiKey] = useState('');
  const [groupHasKey, setGroupHasKey] = useState(false);
  const [groupModelsText, setGroupModelsText] = useState('');
  const [savingGroup, setSavingGroup] = useState(false);

  // Per-group remote fetch & inline model add state
  const [fetchingGroupId, setFetchingGroupId] = useState<string | null>(null);
  const [fetchedByGroup, setFetchedByGroup] = useState<Record<string, string[]>>({});
  const [filterByGroup, setFilterByGroup] = useState<Record<string, string>>({});
  const [inlineAddByGroup, setInlineAddByGroup] = useState<Record<string, string>>({});

  useEffect(() => {
    void loadModels();
  }, [loadModels]);

  const groups = modelsData.groups || [];
  const groupedModelSet = new Set(groups.flatMap((g) => g.models || []));
  const ungroupedModels = (modelsData.models || []).filter((m) => !groupedModelSet.has(m));

  const openCreateModal = () => {
    setEditingGroupId(undefined);
    setGroupName('');
    setGroupBaseUrl('');
    setGroupApiKey('');
    setGroupHasKey(false);
    setGroupModelsText('');
    setModalOpen(true);
  };

  const openEditModal = (g: ModelGroup) => {
    setEditingGroupId(g.id);
    setGroupName(g.name);
    setGroupBaseUrl(g.base_url || '');
    setGroupApiKey('');
    setGroupHasKey(Boolean(g.has_api_key));
    setGroupModelsText((g.models || []).join(', '));
    setModalOpen(true);
  };

  const handleSaveGroup = async () => {
    if (!groupName.trim()) {
      toast.info('请输入模型组名称');
      return;
    }
    const parsedModels = groupModelsText
      .split(/[\n,，]+/)
      .map((s) => s.trim())
      .filter(Boolean);

    setSavingGroup(true);
    try {
      await api.upsertModelGroup({
        id: editingGroupId,
        name: groupName.trim(),
        base_url: groupBaseUrl.trim(),
        api_key: groupApiKey.trim() || undefined,
        models: parsedModels,
      });
      await loadModels();
      setModalOpen(false);
      toast.success(editingGroupId ? '模型组已更新' : '模型组已创建');
    } catch (e) {
      toast.error('保存模型组失败: ' + (e as Error).message);
    } finally {
      setSavingGroup(false);
    }
  };

  const handleDeleteGroup = async (g: ModelGroup) => {
    try {
      await api.deleteModelGroup(g.id);
      await loadModels();
      toast.success(`已删除模型组：${g.name}`);
    } catch (e) {
      toast.error('删除失败: ' + (e as Error).message);
    }
  };

  const handleFetchGroupRemote = async (g: ModelGroup) => {
    setFetchingGroupId(g.id);
    try {
      const res = await api.fetchModelGroup(g.id);
      setFetchedByGroup((prev) => ({ ...prev, [g.id]: res.models || [] }));
      toast.success(`「${g.name}」获取到 ${res.models?.length || 0} 个远端模型`);
    } catch (e) {
      toast.error('拉取远端模型失败: ' + (e as Error).message);
    } finally {
      setFetchingGroupId(null);
    }
  };

  const toggleModelInGroup = async (g: ModelGroup, modelId: string, add: boolean) => {
    const nextModels = add
      ? Array.from(new Set([...(g.models || []), modelId]))
      : (g.models || []).filter((m) => m !== modelId);
    try {
      await api.upsertModelGroup({
        id: g.id,
        name: g.name,
        base_url: g.base_url,
        models: nextModels,
      });
      await loadModels();
    } catch (e) {
      toast.error('更新模型失败: ' + (e as Error).message);
    }
  };

  const handleInlineAddModel = async (g: ModelGroup) => {
    const val = (inlineAddByGroup[g.id] || '').trim();
    if (!val) return;
    await toggleModelInGroup(g, val, true);
    setInlineAddByGroup((prev) => ({ ...prev, [g.id]: '' }));
    toast.success(`已添加 ${val} 到「${g.name}」`);
  };

  const handleEnableStore = async () => {
    try {
      await api.enableModelStore();
      await loadModels();
      toast.success('已启用 models.json 持久化');
    } catch (e) {
      toast.error('启用持久化失败: ' + (e as Error).message);
    }
  };

  const handleSyncDefault = async () => {
    setSyncing(true);
    try {
      const d = await api.syncModels();
      await loadModels();
      toast.success(`已同步 ${d.added || 0} 个默认端点模型`);
    } catch (e) {
      toast.error('同步失败: ' + (e as Error).message);
    } finally {
      setSyncing(false);
    }
  };

  return (
    <div className="space-y-4">
      <PaneLoadError error={panelErrors.models} onRetry={() => void loadModels()} label="加载模型配置失败" />
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <div className="text-xs font-semibold text-[var(--text-primary)]">模型组管理</div>
          <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
            当前：<code>{modelsData.current || '未配置'}</code> ·{' '}
            {modelsData.persistent ? '已持久化' : '仅内存'}
          </div>
        </div>
        <div className="flex flex-wrap gap-1.5">
          <Button size="sm" onClick={openCreateModal}>
            <FolderPlus className="h-3.5 w-3.5" /> 新建模型组
          </Button>
          {!modelsData.persistent && (
            <Button variant="secondary" size="sm" onClick={handleEnableStore}>
              启用持久化
            </Button>
          )}
          <Button variant="ghost" size="sm" onClick={() => void loadModels()} title="刷新">
            <RefreshCw className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      {/* Model Groups List */}
      {groups.length === 0 ? (
        <div className="rounded-xl border border-dashed border-[var(--border-subtle)] bg-[var(--bg-base)] p-5 text-center space-y-2">
          <Server className="mx-auto h-6 w-6 text-[var(--text-muted)]" />
          <div className="text-xs font-medium text-[var(--text-primary)]">尚未创建任何模型组</div>
          <div className="text-[11px] text-[var(--text-muted)]">
            按供应商/端点（如 DeepSeek、OpenRouter、本地 Ollama）创建模型组，组内共享 Base URL 与 API Key。
          </div>
          <Button size="sm" onClick={openCreateModal}>
            <Plus className="h-3.5 w-3.5" /> 创建第一个模型组
          </Button>
        </div>
      ) : (
        <div className="space-y-3">
          {groups.map((g) => {
            const remoteList = fetchedByGroup[g.id] || [];
            const filterText = (filterByGroup[g.id] || '').trim().toLowerCase();
            const filteredRemote = remoteList
              .filter((id) => !filterText || id.toLowerCase().includes(filterText))
              .slice(0, 50);

            return (
              <div
                key={g.id}
                className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2.5"
              >
                {/* Group Header */}
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span className="text-xs font-semibold text-[var(--text-primary)]">{g.name}</span>
                      {g.has_api_key && (
                        <Badge variant="success">
                          <KeyRound className="h-2.5 w-2.5" /> 已配置密钥
                        </Badge>
                      )}
                    </div>
                    <div className="mt-0.5 truncate font-mono text-[10px] text-[var(--text-muted)]">
                      {g.base_url || '复用默认端点'}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      variant="secondary"
                      size="sm"
                      onClick={() => void handleFetchGroupRemote(g)}
                      disabled={fetchingGroupId === g.id}
                    >
                      {fetchingGroupId === g.id ? '拉取中…' : '拉取 /v1/models'}
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => openEditModal(g)}
                      title="编辑模型组"
                    >
                      <Edit2 className="h-3 w-3" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => void handleDeleteGroup(g)}
                      title="删除模型组"
                      className="text-[var(--danger)] hover:bg-[var(--danger)]/10"
                    >
                      <Trash2 className="h-3 w-3" />
                    </Button>
                  </div>
                </div>

                {/* Enabled Models Chips */}
                <div className="flex flex-wrap gap-1.5">
                  {(g.models || []).length === 0 ? (
                    <span className="text-[11px] text-[var(--text-muted)]">
                      组内暂无模型，可拉取列表勾选或在下方手动添加
                    </span>
                  ) : (
                    g.models.map((m) => {
                      const isCur = m === modelsData.current;
                      return (
                        <div
                          key={m}
                          className={cn(
                            'inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-mono transition-colors',
                            isCur
                              ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                              : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)]'
                          )}
                        >
                          <button
                            type="button"
                            onClick={async () => {
                              await switchModel(m);
                              await loadModels();
                            }}
                            title={isCur ? '当前使用中' : '点击切换为此模型'}
                            className="flex items-center gap-1 hover:text-[var(--text-primary)] cursor-pointer"
                          >
                            {isCur && <Check className="h-3 w-3" />}
                            <span>{m}</span>
                          </button>
                          {!isCur && (
                            <button
                              type="button"
                              onClick={() => void toggleModelInGroup(g, m, false)}
                              title="从组内移除"
                              className="ml-0.5 rounded hover:text-[var(--danger)] cursor-pointer"
                            >
                              <X className="h-3 w-3" />
                            </button>
                          )}
                        </div>
                      );
                    })
                  )}
                </div>

                {/* Inline Add Model Name */}
                <div className="flex gap-1.5">
                  <Input
                    value={inlineAddByGroup[g.id] || ''}
                    onChange={(e) =>
                      setInlineAddByGroup((prev) => ({ ...prev, [g.id]: e.target.value }))
                    }
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        void handleInlineAddModel(g);
                      }
                    }}
                    placeholder="快速添加模型 ID 到此组，如 deepseek-chat…"
                    className="h-7 text-[11px]"
                  />
                  <Button variant="secondary" size="sm" onClick={() => void handleInlineAddModel(g)}>
                    <Plus className="h-3 w-3" /> 添加
                  </Button>
                </div>

                {/* Fetched Remote Models Picker */}
                {remoteList.length > 0 && (
                  <div className="space-y-1.5 border-t border-[var(--border-subtle)] pt-2">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[11px] font-medium text-[var(--text-secondary)]">
                        远端可用模型 ({remoteList.length})
                      </span>
                      <Input
                        value={filterByGroup[g.id] || ''}
                        onChange={(e) =>
                          setFilterByGroup((prev) => ({ ...prev, [g.id]: e.target.value }))
                        }
                        placeholder="筛选模型…"
                        className="h-6 w-36 text-[11px]"
                      />
                    </div>
                    <div className="max-h-36 flex flex-wrap gap-1 overflow-y-auto">
                      {filteredRemote.map((rm) => {
                        const checked = (g.models || []).includes(rm);
                        return (
                          <button
                            key={rm}
                            type="button"
                            onClick={() => void toggleModelInGroup(g, rm, !checked)}
                            className={cn(
                              'inline-flex items-center gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px] cursor-pointer',
                              checked
                                ? 'border-[var(--success)]/40 bg-[var(--success)]/12 text-[var(--success)]'
                                : 'border-[var(--border-subtle)] bg-[var(--bg-surface)] text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                            )}
                          >
                            {checked ? <Check className="h-2.5 w-2.5" /> : <Plus className="h-2.5 w-2.5" />}
                            <span>{rm}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      {/* Default / Ungrouped Models */}
      {ungroupedModels.length > 0 && (
        <div className="space-y-2 border-t border-[var(--border-subtle)] pt-3">
          <div className="flex items-center justify-between">
            <span className="text-xs font-semibold text-[var(--text-primary)]">默认端点模型</span>
            <Button variant="ghost" size="sm" onClick={handleSyncDefault} disabled={syncing}>
              {syncing ? '同步中…' : '同步默认端点'}
            </Button>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {ungroupedModels.map((m) => {
              const isCur = m === modelsData.current;
              return (
                <button
                  key={m}
                  type="button"
                  onClick={async () => {
                    await switchModel(m);
                    await loadModels();
                  }}
                  className={cn(
                    'inline-flex items-center gap-1 rounded-md border px-2 py-1 font-mono text-[11px] cursor-pointer',
                    isCur
                      ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent-hover)] font-medium'
                      : 'border-[var(--border-subtle)] bg-[var(--bg-base)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                  )}
                >
                  {isCur && <Check className="h-3 w-3" />}
                  <span>{m}</span>
                </button>
              );
            })}
          </div>
        </div>
      )}

      {/* Create / Edit Model Group Dialog */}
      <Dialog open={modalOpen} onOpenChange={setModalOpen}>
        {/* z-[100]：本面板在设置层(z-[60])内，默认 z-50 会被设置遮挡 */}
        <DialogContent className="z-[100] max-h-[90vh] max-w-md overflow-y-auto" overlayClassName="z-[100]">
          <DialogHeader>
            <DialogTitle>{editingGroupId ? '编辑模型组' : '新建模型组'}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            {!editingGroupId && (
              <div className="flex flex-wrap gap-1.5">
                {PRESETS.map((p) => (
                  <button
                    key={p.name}
                    type="button"
                    onClick={() => {
                      setGroupName(p.name === '自定义' ? '' : p.name);
                      setGroupBaseUrl(p.base_url);
                    }}
                    className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:border-[var(--accent)] hover:text-[var(--text-primary)] cursor-pointer"
                  >
                    {p.name}
                  </button>
                ))}
              </div>
            )}

            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">组名称</label>
              <Input
                value={groupName}
                onChange={(e) => setGroupName(e.target.value)}
                placeholder="例如：DeepSeek 官方 / 公司内网代理"
              />
            </div>

            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">
                Base URL
              </label>
              <Input
                value={groupBaseUrl}
                onChange={(e) => setGroupBaseUrl(e.target.value)}
                placeholder="https://api.deepseek.com/v1"
              />
            </div>

            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">
                API Key {groupHasKey ? '（留空保持现有密钥不变）' : '（可选）'}
              </label>
              <Input
                type="password"
                value={groupApiKey}
                onChange={(e) => setGroupApiKey(e.target.value)}
                placeholder={groupHasKey ? '••••••••（留空不修改）' : 'sk-...'}
              />
            </div>

            <div className="space-y-1">
              <label className="text-xs font-medium text-[var(--text-secondary)]">
                模型列表（逗号或换行分隔，保存后也可一键拉取 /v1/models）
              </label>
              <Input
                value={groupModelsText}
                onChange={(e) => setGroupModelsText(e.target.value)}
                placeholder="deepseek-chat, deepseek-reasoner"
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setModalOpen(false)}>
              取消
            </Button>
            <Button onClick={handleSaveGroup} disabled={savingGroup}>
              {savingGroup ? '保存中…' : '保存模型组'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
