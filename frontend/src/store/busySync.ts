/**
 * busy 看门狗 + 跨窗口同步的纯判定逻辑。
 *
 * 背景：busy 原先只靠本窗口 chat:done/chat:error 清除。事件丢失
 * 时 busy 卡死（发送/切换全灭）；多窗口时另一窗口在生成、本窗口
 * 却显示空闲，点发送会误停对方或重复开 run。
 *
 * 后端铃铛 running（kind=chat）是跨窗口唯一真相：chatStore 订阅
 * bell:update 即时同步 + 定时轮询 /api/bell 兜底事件丢失，据本
 * 函数判定动作：
 *  - clear-stuck：本地 busy 但后端已无 chat 运行（done 丢失）或
 *    busy 超过后端 chat 上限（10 分钟）+ 余量，自愈清除；
 *  - set-remote：本地空闲但后端有 chat 运行（另一窗口在生成），
 *    本窗口同步显示 busy（发送走排队/打断语义，不新开 run）；
 *  - clear-remote：远端 busy 结束，同步清除；
 *  - keep：维持现状（含后端状态查不到时不乱动）。
 */

export type BusySyncAction = 'keep' | 'clear-stuck' | 'set-remote' | 'clear-remote';

export interface BusySyncInput {
  /** 本窗口当前 busy */
  localBusy: boolean;
  /** 本窗口 busy 是否由远端同步而来（非本窗口发起的生成） */
  remoteBusy: boolean;
  /** 后端铃铛是否有 chat 运行；null = 查不到，不作判定 */
  backendChatRunning: boolean | null;
  /** 本窗口 busy 已持续毫秒 */
  busyAgeMs: number;
  /** 启动宽限：刚点发送、后端铃铛登记未到时不误判卡死 */
  graceMs?: number;
  /** busy 绝对上限（后端 chat ctx 10 分钟 + 余量） */
  maxBusyMs?: number;
}

export const BUSY_GRACE_MS = 4_000;
export const BUSY_MAX_MS = 11 * 60_000;

export function decideBusySync(input: BusySyncInput): BusySyncAction {
  const graceMs = input.graceMs ?? BUSY_GRACE_MS;
  const maxBusyMs = input.maxBusyMs ?? BUSY_MAX_MS;
  if (input.localBusy) {
    // 超过后端 chat 上限仍 busy：终态事件必已丢失，自愈。
    if (input.busyAgeMs > maxBusyMs) return 'clear-stuck';
    if (input.backendChatRunning === false && input.busyAgeMs > graceMs) {
      return input.remoteBusy ? 'clear-remote' : 'clear-stuck';
    }
    return 'keep';
  }
  if (input.backendChatRunning === true) return 'set-remote';
  return 'keep';
}

/** 从铃铛 running 列表判定后端是否有 chat 运行。 */
export function hasBackendChatRun(
  running: Array<{ kind?: string }> | undefined | null
): boolean {
  return (running || []).some((t) => t.kind === 'chat');
}
