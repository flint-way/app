import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import { useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';

export function ConfigPane() {
  const { refreshMeta } = useWorkbenchStore();
  const [ragDir, setRagDir] = useState('');
  const [prompt, setPrompt] = useState('');
  const [savingRag, setSavingRag] = useState(false);
  const [savingPrompt, setSavingPrompt] = useState(false);

  useEffect(() => {
    void api.getRagStatus().then((st) => setRagDir(st.dir || '')).catch(() => {});
    void api.getPrompt().then((d) => setPrompt(d.prompt || '')).catch(() => {});
  }, []);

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
