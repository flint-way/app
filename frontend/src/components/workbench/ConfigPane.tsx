import { useCallback, useEffect, useState } from 'react';
import { toast } from 'sonner';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { PaneLoadError } from '@/components/workbench/PaneLoadError';

export function ConfigPane() {
  const { refreshMeta } = useWorkbenchStore();
  const [ragDir, setRagDir] = useState('');
  const [docSource, setDocSource] = useState('');
  const [docPath, setDocPath] = useState('');
  const [docContent, setDocContent] = useState('');
  const [addingDoc, setAddingDoc] = useState(false);
  const [prompt, setPrompt] = useState('');
  const [savingRag, setSavingRag] = useState(false);
  const [savingPrompt, setSavingPrompt] = useState(false);

  const [loadError, setLoadError] = useState<unknown>(null);
  const load = useCallback(async () => {
    try {
      const [st, d] = await Promise.all([api.getRagStatus(), api.getPrompt()]);
      setRagDir(st.dir || '');
      setPrompt(d.prompt || '');
      setLoadError(null);
    } catch (e) {
      // 加载失败时输入框是空的，绝不能让用户误以为没配置就保存覆盖。
      setLoadError(e);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);

  const handleSaveRag = async () => {
    setSavingRag(true);
    try {
      await api.setRagDir(ragDir.trim());
      await refreshMeta();
      toast.success('知识库索引已更新');
    } catch (e) {
      toast.error('失败: ' + (e as Error).message);
    } finally {
      setSavingRag(false);
    }
  };

  const handleAddDoc = async () => {
    if (!docPath.trim() && !docContent.trim()) {
      toast.warning('请填写本地文件路径或直接粘贴文档内容');
      return;
    }
    setAddingDoc(true);
    try {
      const res = await api.addRagDocument({
        source: docSource.trim() || undefined,
        path: docPath.trim() || undefined,
        content: docContent.trim() || undefined,
      });
      setDocSource('');
      setDocPath('');
      setDocContent('');
      await refreshMeta();
      toast.success(`已增量索引 ${res.source}（${res.chunks} 个切片）`);
    } catch (e) {
      toast.error('增量索引失败: ' + (e as Error).message);
    } finally {
      setAddingDoc(false);
    }
  };

  const handleSavePrompt = async () => {
    setSavingPrompt(true);
    try {
      await api.setPrompt(prompt);
      toast.success('系统提示词已更新');
    } catch (e) {
      toast.error('保存失败: ' + (e as Error).message);
    } finally {
      setSavingPrompt(false);
    }
  };

  return (
    <div className="space-y-4">
      <PaneLoadError error={loadError} onRetry={() => void load()} label="加载知识库目录/系统提示词失败（下方为空不代表未配置，请勿直接保存覆盖）" />
      <div className="space-y-2">
        <label className="text-xs font-semibold text-[var(--text-primary)]">本地知识库目录</label>
        <div className="flex gap-2">
          <Input
            value={ragDir}
            onChange={(e) => setRagDir(e.target.value)}
            placeholder="留空默认 ./knowledge"
          />
          <Button size="sm" onClick={handleSaveRag} disabled={savingRag}>
            {savingRag ? '重建中…' : '重建索引'}
          </Button>
        </div>
      </div>

      <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-base)] p-3 space-y-2.5">
        <div>
          <div className="text-xs font-semibold text-[var(--text-primary)]">增量投喂文档</div>
          <div className="text-[11px] text-[var(--text-muted)]">
            按文件或文本片段增量写入本地知识库，无需全量重建
          </div>
        </div>
        <div className="grid gap-2 sm:grid-cols-2">
          <Input
            value={docSource}
            onChange={(e) => setDocSource(e.target.value)}
            placeholder="来源标识（可选，如：项目备忘）"
          />
          <Input
            value={docPath}
            onChange={(e) => setDocPath(e.target.value)}
            placeholder="本地文件路径（可选，与下方文本二选一）"
          />
        </div>
        <Textarea
          rows={4}
          value={docContent}
          onChange={(e) => setDocContent(e.target.value)}
          placeholder="直接粘贴要加入知识库的笔记或文档内容…"
        />
        <div className="flex justify-end">
          <Button size="sm" onClick={() => void handleAddDoc()} disabled={addingDoc}>
            {addingDoc ? '索引中…' : '增量加入知识库'}
          </Button>
        </div>
      </div>

      <div className="space-y-2">
        <label className="text-xs font-semibold text-[var(--text-primary)]">
          系统提示词 (System Prompt)
        </label>
        <Textarea
          rows={12}
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          placeholder="输入系统提示词…"
          className="font-mono leading-relaxed"
        />
        <div className="flex justify-end">
          <Button size="sm" onClick={handleSavePrompt} disabled={savingPrompt}>
            {savingPrompt ? '保存中…' : '保存提示词'}
          </Button>
        </div>
      </div>
    </div>
  );
}
