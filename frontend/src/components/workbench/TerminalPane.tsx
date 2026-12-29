import { useState } from 'react';
import { Play, Send, Terminal as TerminalIcon, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { useUIStore, useWorkbenchStore } from '@/store/useFlintwayStore';
import { api } from '@/lib/api';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';
import { PaneIntro } from '@/components/workbench/PaneIntro';

interface ExecRecord {
  id: number;
  command: string;
  ok: boolean;
  stdout: string;
  stderr: string;
  exit_code: number;
  duration_ms: number;
}

export function TerminalPane() {
  const { insertIntoComposer } = useUIStore();
  const { workdir } = useWorkbenchStore();
  const [cmd, setCmd] = useState('');
  const [running, setRunning] = useState(false);
  const [records, setRecords] = useState<ExecRecord[]>([]);

  const runCommand = async () => {
    const trimmed = cmd.trim();
    if (!trimmed || running) return;
    setRunning(true);
    try {
      const res = await api.desktopExec(trimmed);
      setRecords((prev) => [
        {
          id: Date.now(),
          command: trimmed,
          ok: res.ok,
          stdout: res.stdout,
          stderr: res.stderr,
          exit_code: res.exit_code,
          duration_ms: res.duration_ms,
        },
        ...prev.slice(0, 19),
      ]);
      setCmd('');
    } catch (e) {
      toast.error('执行失败: ' + (e as Error).message);
    } finally {
      setRunning(false);
    }
  };

  const sendOutputToFlintway = (r: ExecRecord) => {
    const combined = [r.stdout, r.stderr].filter(Boolean).join('\n').trim();
    insertIntoComposer(
      `我在本地终端执行了 \`${r.command}\`（退出码 ${r.exit_code}），请帮我分析输出：\n\`\`\`\n${combined.slice(
        0,
        3000
      )}\n\`\`\`\n`
    );
    toast.success('已将终端输出填入对话输入框');
  };

  return (
    <div className="flex h-full flex-col gap-3">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--text-primary)]">
          <TerminalIcon className="h-3.5 w-3.5 text-[var(--accent)]" />
          <span>桌面本地终端</span>
        </div>
        {records.length > 0 && (
          <Button variant="ghost" size="sm" onClick={() => setRecords([])}>
            <Trash2 className="h-3 w-3" /> 清空
          </Button>
        )}
      </div>

      <PaneIntro
        title="终端"
        what="在当前授权文件夹里直接运行电脑命令的小窗口，和你自己开系统终端敲命令是一回事。命令会真实执行，删改文件等操作不会再二次确认，不懂的命令别乱粘贴运行。"
        steps={[
          '在输入框打命令（如 git status），回车或点「运行」。',
          '输出会显示在下方，带退出码（0 一般表示成功）。',
          '看不懂报错，点那条记录的「发给 Flintway」，输出会自动填进对话输入框，让助理帮你分析。',
        ]}
        example="项目跑不起来时先在这里运行一遍构建命令，把报错一键发给助理定位问题。"
      />

      <div className="truncate font-mono text-[10px] text-[var(--text-muted)]" title={workdir}>
        目录：{workdir || 'workspace'}
      </div>

      <div className="flex gap-1.5">
        <Input
          value={cmd}
          onChange={(e) => setCmd(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              void runCommand();
            }
          }}
          placeholder="输入命令，如 git status / go test ./..."
          className="font-mono"
        />
        <Button size="sm" onClick={() => void runCommand()} disabled={running || !cmd.trim()}>
          <Play className="h-3 w-3" />
          {running ? '执行中' : '运行'}
        </Button>
      </div>

      <div className="flex-1 space-y-2.5 overflow-y-auto">
        {records.length === 0 ? (
          <div className="py-12 text-center text-xs text-[var(--text-muted)]">
            还没运行过命令。输入一条命令试试，或把报错一键发给 Flintway 分析。
          </div>
        ) : (
          records.map((r) => (
            <div
              key={r.id}
              className={cn(
                'rounded-lg border bg-[var(--bg-base)] p-2.5 space-y-1.5',
                r.ok ? 'border-[var(--border-subtle)]' : 'border-[var(--danger)]/35'
              )}
            >
              <div className="flex items-center justify-between gap-2 text-[11px]">
                <code className="truncate font-mono font-semibold text-[var(--text-primary)]">
                  $ {r.command}
                </code>
                <div className="flex shrink-0 items-center gap-2">
                  <span
                    className={cn(
                      'font-mono text-[10px]',
                      r.ok ? 'text-[var(--success)]' : 'text-[var(--danger)]'
                    )}
                  >
                    exit {r.exit_code} · {r.duration_ms}ms
                  </span>
                  <button
                    type="button"
                    onClick={() => sendOutputToFlintway(r)}
                    title="发给 Flintway 分析"
                    className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-[var(--accent-hover)] hover:bg-[var(--accent-soft)] cursor-pointer"
                  >
                    <Send className="h-2.5 w-2.5" /> 发给 Flintway
                  </button>
                </div>
              </div>
              {r.stdout && (
                <pre className="max-h-44 overflow-auto rounded bg-[var(--bg-elevated)] p-2 font-mono text-[11px] text-[var(--text-secondary)] whitespace-pre-wrap">
                  {r.stdout}
                </pre>
              )}
              {r.stderr && (
                <pre className="max-h-36 overflow-auto rounded bg-[var(--danger)]/10 p-2 font-mono text-[11px] text-[var(--danger)] whitespace-pre-wrap">
                  {r.stderr}
                </pre>
              )}
            </div>
          ))
        )}
      </div>
    </div>
  );
}
