import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

/** 会话标题人话化：内部 ID 标题（如 Fork from cp-1798…）不直接暴露给用户 */
export function humanizeSessionTitle(title?: string): string {
  const t = (title || '').trim();
  if (!t) return '新对话';
  const fork = t.match(/^Fork from\s+(.+)$/i);
  if (fork) {
    return /^cp[-_]/i.test(fork[1]) ? '分支：检查点对话' : `分支：${fork[1]}`;
  }
  if (/^cp[-_]\d/i.test(t)) return '检查点对话';
  return t;
}

export function formatMaybeJSON(s: string): string {
  try {
    return JSON.stringify(JSON.parse(s), null, 2);
  } catch {
    return s;
  }
}

export function fmtClock(ms: number): string {
  const d = new Date(ms);
  return d.toLocaleTimeString('zh-CN', { hour12: false });
}

export function fmtStepDur(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '0ms';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

export function extractToolFileTarget(
  name: string,
  args?: string
): { path: string; startLine: number | null; endLine: number | null } | null {
  if (name !== 'read_file' && name !== 'file_info') return null;
  if (!args) return null;
  let obj: Record<string, unknown>;
  try {
    const parsed = JSON.parse(args);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
    obj = parsed as Record<string, unknown>;
  } catch {
    return null;
  }
  const rawPath =
    typeof obj.path === 'string'
      ? obj.path
      : typeof obj.file_path === 'string'
      ? obj.file_path
      : '';
  const p = rawPath.trim().replace(/\\/g, '/');
  if (!p) return null;
  const startLine = Number(obj.start_line) > 0 ? Math.floor(Number(obj.start_line)) : null;
  const endLine = Number(obj.end_line) > 0 ? Math.floor(Number(obj.end_line)) : null;
  return { path: p, startLine, endLine };
}

export function toolMeta(name: string): { label: string; category: string } {
  const map: Record<string, { label: string; category: string }> = {
    read_file: { label: '读取文件', category: 'fs' },
    file_info: { label: '文件信息', category: 'fs' },
    write_file: { label: '写入文件', category: 'fs' },
    edit_file: { label: '编辑文件', category: 'fs' },
    delete_file: { label: '删除文件', category: 'fs' },
    mkdir: { label: '创建目录', category: 'fs' },
    list_dir: { label: '列出目录', category: 'fs' },
    find_files: { label: '查找文件', category: 'search' },
    grep_search: { label: '代码检索', category: 'search' },
    run_command: { label: '执行命令', category: 'exec' },
    search_knowledge: { label: '检索知识库', category: 'rag' },
    update_steps: { label: '更新任务进度', category: 'plan' },
    ask_user: { label: '向用户提问', category: 'hitl' },
    generate_image: { label: '生成图片', category: 'personal' },
    web_fetch: { label: '抓取网页', category: 'search' },
    weather: { label: '查天气', category: 'search' },
    search: { label: '联网搜索', category: 'search' },
    http_get: { label: '获取网页', category: 'search' },
    clipboard: { label: '剪贴板', category: 'pc' },
    open_target: { label: '打开文件/链接', category: 'pc' },
    pc_file_batch: { label: '批量整理文件', category: 'pc' },
    notify: { label: '发送通知', category: 'personal' },
    manage_todo: { label: '待办提醒', category: 'personal' },
    app_control: { label: '操作项目/对话', category: 'personal' },
    manage_mcp: { label: '接入 MCP', category: 'personal' },
  };
  return map[name] || { label: name, category: 'tool' };
}

export function toolBrief(args?: string, name?: string): string {
  if (!args) return '';
  try {
    const obj = JSON.parse(args) as Record<string, unknown>;
    if (!obj || typeof obj !== 'object') return '';
    if (typeof obj.command === 'string') return obj.command.slice(0, 64);
    if (typeof obj.path === 'string') {
      const p = obj.path.replace(/\\/g, '/');
      if (name === 'read_file' && (obj.start_line || obj.end_line)) {
        return `${p}:${obj.start_line || 1}-${obj.end_line || ''}`;
      }
      return p.length > 52 ? '…' + p.slice(-50) : p;
    }
    if (typeof obj.file_path === 'string') return obj.file_path.replace(/\\/g, '/');
    if (typeof obj.pattern === 'string') return obj.pattern;
    if (typeof obj.query === 'string') return obj.query;
    const firstKey = Object.keys(obj)[0];
    if (firstKey) {
      const v = String(obj[firstKey]);
      return v.length > 48 ? v.slice(0, 48) + '…' : v;
    }
  } catch {
    return args.slice(0, 48);
  }
  return '';
}

export function summarizeOutput(text: string, maxLines = 6, maxChars = 600): string {
  if (!text) return '';
  const lines = text.split('\n');
  let out = lines.slice(0, maxLines).join('\n');
  if (out.length > maxChars) out = out.slice(0, maxChars) + '…';
  else if (lines.length > maxLines) out += `\n… (共 ${lines.length} 行)`;
  return out;
}

export function guessLangFromPath(path: string): string {
  const ext = path.split('.').pop()?.toLowerCase() || '';
  const map: Record<string, string> = {
    go: 'go',
    ts: 'typescript',
    tsx: 'tsx',
    js: 'javascript',
    jsx: 'jsx',
    py: 'python',
    rs: 'rust',
    json: 'json',
    md: 'markdown',
    css: 'css',
    html: 'html',
    yml: 'yaml',
    yaml: 'yaml',
    sh: 'bash',
    ps1: 'powershell',
    sql: 'sql',
    toml: 'ini',
  };
  return map[ext] || 'plaintext';
}
