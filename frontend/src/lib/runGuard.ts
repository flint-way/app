/** 「立即运行」防重（纯逻辑，可单测）：同一任务在途时重复点击
 * 直接拒绝，不同任务互不阻塞；后端另有 409 兜底。 */
export class RunGuard {
  private running = new Set<string>();

  /** 抢占运行槽；已在跑返回 false。成功后必须 release。 */
  tryAcquire(id: string): boolean {
    if (this.running.has(id)) return false;
    this.running.add(id);
    return true;
  }

  release(id: string): void {
    this.running.delete(id);
  }

  isRunning(id: string): boolean {
    return this.running.has(id);
  }
}
