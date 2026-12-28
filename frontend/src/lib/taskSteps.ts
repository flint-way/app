import type {
  AssistantTurnData,
  LiveStep,
  ToolCallItem,
} from './types';
import { formatToolIntent } from './toolIntent';

/**
 * 工作步骤可视化的 app 层聚合：core/agent 已有事件（chat:steps 计划、
 * chat:tool 工具、reasoning 思考、confirm/plan/ask 等审批）足够，
 * 缺的「每步起止时刻 / 思考文本归属」由 chatStore 的 stepMeta 补齐，
 * 这里只做纯聚合，不改 core 公共 API。
 */

export type TaskStepStatus = 'done' | 'current' | 'pending' | 'waiting' | 'failed' | 'skipped';

export interface StepMeta {
  startedAt?: number;
  finishedAt?: number;
  /** 本步开始时 turn.reasoning 的长度，思考文本按此切片归属到步 */
  reasoningStart?: number;
}

export interface TaskStepTool {
  id: string;
  label: string;
  target?: string;
  phase: ToolCallItem['phase'];
  detail?: string;
  durationMs?: number;
  filePath?: string;
}

export interface TaskStep {
  id: string;
  title: string;
  /** 一句人话说明 */
  desc: string;
  status: TaskStepStatus;
  startedAt?: number;
  durationMs?: number;
  /** 本步的思考过程文本（实时追加） */
  thinking: string;
  tools: TaskStepTool[];
  failReason?: string;
}

export interface TaskProgress {
  steps: TaskStep[];
  total: number;
  doneCount: number;
  /** 第 x/y 步（1-based，全部完成时 = total） */
  currentIndex: number;
  startedAt?: number;
  finishedAt?: number;
  state: 'idle' | 'running' | 'waiting' | 'done' | 'failed' | 'aborted';
  /** 结果卡：产物文件路径（可打开预览） */
  artifacts: string[];
  resultExcerpt: string;
}

function humanTool(call: ToolCallItem, filePath?: string): TaskStepTool {
  const intent = formatToolIntent(call.name, call.arguments || '');
  return {
    id: call.id,
    label: call.brief || intent.summary || intent.verb,
    target: intent.target,
    phase: call.phase,
    detail: call.detail,
    durationMs: call.durationMs,
    filePath,
  };
}

function collectArtifacts(turn: AssistantTurnData | null): string[] {
  if (!turn) return [];
  const out: string[] = [];
  for (const g of turn.toolGroups) {
    for (const c of g.calls) {
      if ((c.name === 'write_file' || c.name === 'edit_file') && c.phase === 'done') {
        const p = g.filePath || safePathArg(c.arguments);
        if (p && !out.includes(p)) out.push(p);
      }
    }
  }
  return out;
}

function safePathArg(args: string): string | undefined {
  try {
    const o = JSON.parse(args || '{}') as Record<string, unknown>;
    const v = o.path ?? o.file_path;
    return typeof v === 'string' && v ? v : undefined;
  } catch {
    return undefined;
  }
}

export interface BuildTaskStepsInput {
  liveSteps: LiveStep[];
  turn: AssistantTurnData | null;
  busy: boolean;
  waitingReason?: string;
  stepMeta: Record<number, StepMeta>;
  now: number;
}

export function buildTaskProgress(input: BuildTaskStepsInput): TaskProgress {
  const { liveSteps, turn, busy, waitingReason, stepMeta, now } = input;
  const reasoning = turn?.reasoning || '';
  const allTools: Array<{ tool: TaskStepTool; startedAt: number }> = [];
  if (turn) {
    for (const g of turn.toolGroups) {
      for (const c of g.calls) {
        if (c.name === 'update_steps') continue;
        allTools.push({ tool: humanTool(c, g.filePath), startedAt: c.startedAt });
      }
    }
  }

  const thinkingFor = (idx: number, total: number): string => {
    const start = stepMeta[idx]?.reasoningStart;
    if (start === undefined) return idx === total - 1 || total === 1 ? reasoning : '';
    let end = reasoning.length;
    for (let j = idx + 1; j < total; j++) {
      const s = stepMeta[j]?.reasoningStart;
      if (s !== undefined) {
        end = s;
        break;
      }
    }
    return reasoning.slice(start, Math.max(start, end)).trim();
  };

  const toolsFor = (idx: number, total: number): TaskStepTool[] => {
    const meta = stepMeta[idx];
    if (!meta?.startedAt) {
      // 没有时间窗信息时，工具归到当前/最后一步，避免丢信息
      return idx === total - 1 ? allTools.map((t) => t.tool) : [];
    }
    const end = meta.finishedAt ?? Number.POSITIVE_INFINITY;
    return allTools
      .filter((t) => t.startedAt >= (meta.startedAt as number) - 500 && t.startedAt <= end + 500)
      .map((t) => t.tool);
  };

  let steps: TaskStep[] = [];

  if (liveSteps.length > 0) {
    steps = liveSteps.map((s, idx) => {
      const meta = stepMeta[idx] || {};
      let status: TaskStepStatus =
        s.status === 'done'
          ? 'done'
          : s.status === 'failed'
            ? 'failed'
            : s.status === 'skipped'
              ? 'skipped'
              : s.status === 'in_progress'
                ? 'current'
                : 'pending';
      const tools = toolsFor(idx, liveSteps.length);
      const failedTool = tools.find((t) => t.phase === 'error');
      if (status === 'current' && waitingReason) status = 'waiting';
      if (!busy && turn?.status === 'error' && status === 'current') status = 'failed';
      if (!busy && turn?.status === 'done' && (status === 'current' || status === 'pending')) {
        // 计划没来得及更新但回答已完成：按完成收尾，不留假进度
        status = 'done';
      }
      const title = (s.title || s.text || `第 ${idx + 1} 步`).trim();
      const desc =
        status === 'waiting'
          ? waitingReason || '等你确认一下再继续'
          : status === 'failed'
            ? failedTool?.detail || turn?.error || '这一步没做成，可以让我换个办法重试'
            : status === 'done'
              ? '已完成'
              : status === 'current'
                ? '正在做这一步…'
                : status === 'skipped'
                  ? '跳过了这一步'
                  : '还没开始';
      return {
        id: `step-${idx}-${title}`,
        title,
        desc,
        status,
        startedAt: meta.startedAt,
        durationMs:
          meta.startedAt !== undefined
            ? (meta.finishedAt ?? (status === 'current' || status === 'waiting' ? now : meta.startedAt)) -
              meta.startedAt
            : undefined,
        thinking: thinkingFor(idx, liveSteps.length),
        tools,
        failReason: status === 'failed' ? desc : undefined,
      };
    });
  } else if (turn && (busy || turn.toolGroups.length > 0 || turn.status !== 'done' || reasoning)) {
    // 没有显式计划时，用实际发生的工具调用合成步骤清单（普通任务也看得见进度）
    const synth: Array<{ title: string; desc: string; status: TaskStepStatus; tools: TaskStepTool[] }> = [
      {
        title: '理解你的需求',
        desc: busy && allTools.length === 0 ? '正在想怎么帮你…' : '已想清楚要做什么',
        status: busy && allTools.length === 0 ? 'current' : 'done',
        tools: [],
      },
    ];
    for (const g of turn.toolGroups) {
      const calls = g.calls.filter((c) => c.name !== 'update_steps');
      if (calls.length === 0) continue;
      const first = humanTool(calls[0], g.filePath);
      const anyError = calls.some((c) => c.phase === 'error');
      const anyRunning = calls.some((c) => c.phase === 'start' || c.phase === 'confirm');
      synth.push({
        title: first.label,
        desc: anyError
          ? calls.find((c) => c.phase === 'error')?.detail || '这一步没做成'
          : anyRunning
            ? '正在做这一步…'
            : '已完成',
        status: anyError ? 'failed' : anyRunning ? (waitingReason ? 'waiting' : 'current') : 'done',
        tools: calls.map((c) => humanTool(c, g.filePath)),
      });
    }
    if (busy && !synth.some((s) => s.status === 'current' || s.status === 'waiting')) {
      synth.push({ title: '整理结果', desc: '正在把结果整理好…', status: 'current', tools: [] });
    }
    if (!busy && turn.status === 'done') {
      synth.push({ title: '整理结果', desc: '已完成', status: 'done', tools: [] });
    }
    if (!busy && turn.status === 'error' && !synth.some((s) => s.status === 'failed')) {
      synth.push({
        title: '整理结果',
        desc: turn.error || '中途出错了，可以让我重试',
        status: 'failed',
        tools: [],
      });
    }
    steps = synth.map((s, idx) => ({
      id: `synth-${idx}-${s.title}`,
      title: s.title,
      desc: s.status === 'waiting' ? waitingReason || s.desc : s.desc,
      status: s.status,
      startedAt: idx === 0 ? turn.startedAt : undefined,
      thinking: idx === synth.length - 1 || s.status === 'current' ? reasoning.trim() : '',
      tools: s.tools,
      failReason: s.status === 'failed' ? s.desc : undefined,
    }));
  }

  const total = steps.length;
  const doneCount = steps.filter((s) => s.status === 'done' || s.status === 'skipped').length;
  const currentIdx = steps.findIndex(
    (s) => s.status === 'current' || s.status === 'waiting' || s.status === 'failed'
  );
  const state: TaskProgress['state'] =
    total === 0
      ? 'idle'
      : steps.some((s) => s.status === 'failed')
        ? 'failed'
        : steps.some((s) => s.status === 'waiting')
          ? 'waiting'
          : busy
            ? 'running'
            : turn?.status === 'aborted'
              ? 'aborted'
              : 'done';

  return {
    steps,
    total,
    doneCount,
    currentIndex: total === 0 ? 0 : currentIdx >= 0 ? currentIdx + 1 : total,
    startedAt: turn?.startedAt,
    finishedAt: turn?.finishedAt,
    state,
    artifacts: collectArtifacts(turn),
    resultExcerpt: (turn?.content || '').replace(/\s+/g, ' ').trim().slice(0, 160),
  };
}

export function formatElapsed(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '0 秒';
  const sec = Math.floor(ms / 1000);
  if (sec < 60) return `${sec} 秒`;
  const min = Math.floor(sec / 60);
  const rest = sec % 60;
  if (min < 60) return rest ? `${min} 分 ${rest} 秒` : `${min} 分钟`;
  const hr = Math.floor(min / 60);
  return `${hr} 小时 ${min % 60} 分`;
}
