// 运维：检查点/预演/验证/回放/后台任务。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  BackgroundTask,
  CheckpointItem,
  CommitOutcome,
  DryRunState,
  ReplayDiff,
  ReplayOptions,
  ReplayResult,
  ReplaySummary,
  VerifyState,
} from '../types';

export const opsApi = {
  // Checkpoints (Time Travel)
  listCheckpoints: () => request<{ checkpoints: CheckpointItem[] }>('GET', '/api/checkpoints'),
  saveCheckpoint: (label: string) =>
    request<CheckpointItem>('POST', '/api/checkpoints', { label }),
  restoreCheckpoint: (id: string) =>
    request<CheckpointItem>('POST', '/api/checkpoints/restore', { id }),
  forkCheckpoint: (id: string, title?: string) =>
    request<{ session_id: string }>('POST', '/api/checkpoints/fork', { id, title: title || '' }),
  // DryRun (Shadow Sandbox)
  getDryRun: () => request<DryRunState>('GET', '/api/dryrun'),
  setDryRun: (enabled: boolean) =>
    request<DryRunState>('POST', '/api/dryrun', { enabled }),
  commitDryRun: () => request<CommitOutcome>('POST', '/api/dryrun/commit'),
  discardDryRun: () => request<{ discarded: number }>('POST', '/api/dryrun/discard'),
  // Verify（事务性提交：.flintway/verify.json）
  getVerify: () => request<VerifyState>('GET', '/api/verify'),
  reloadVerify: () => request<VerifyState>('POST', '/api/verify/reload'),
  // Replay（轨迹回放与对比）
  listReplays: () =>
    request<{ runs: string[]; replays: ReplaySummary[] }>('GET', '/api/replay/list'),
  runReplay: (payload: ReplayOptions & { run_id: string }) =>
    request<ReplayResult>('POST', '/api/replay/run', payload),
  getReplay: (id: string) =>
    request<ReplayResult>('GET', `/api/replay/get?id=${encodeURIComponent(id)}`),
  compareReplay: (payload: ReplayOptions & { run_id: string }) =>
    request<{ base: ReplayResult; variant: ReplayResult; diff: ReplayDiff }>('POST', '/api/replay/compare', payload),
  diffReplay: (a: string, b?: string) =>
    request<ReplayDiff>('POST', '/api/replay/diff', { a, b: b || '' }),
  // Background Tasks
  listTasks: () => request<{ tasks: BackgroundTask[] }>('GET', '/api/tasks'),
  getTaskStatus: (id: string) =>
    request<{ task: BackgroundTask; log: string }>('GET', `/api/tasks/${encodeURIComponent(id)}`),
  killTask: (id: string) =>
    request<{ killed: string }>('DELETE', `/api/tasks/${encodeURIComponent(id)}`),
};
