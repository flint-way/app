/** 访谈迟到结果守卫（纯逻辑，可单测）。
 * 访谈进行中用户点放弃/关闭后，在途的 answer/confirm/just-do-it
 * 请求迟到返回，绝不能把已结束的卡片重新打开、更不能迟到执行。
 * 做法：每次开启/结束访谈推进 epoch；发请求前捕获 token，
 * 落地前校验 token 仍是当前访谈。 */
export class InterviewGuard {
  private epoch = 0;
  private currentId: string | null = null;

  /** 新访谈开启（或评估结果落地）时登记，返回其 token。 */
  begin(interviewId: string): number {
    this.currentId = interviewId;
    return ++this.epoch;
  }

  /** 访谈结束/取消/放弃：作废一切在途请求。 */
  end(): void {
    this.currentId = null;
    this.epoch += 1;
  }

  /** 在途请求发出前捕获 token（须与当前访谈 id 匹配）。 */
  capture(interviewId: string): number | null {
    return this.currentId === interviewId ? this.epoch : null;
  }

  /** 迟到结果落地前校验：token 仍有效且访谈未被结束/替换。 */
  isCurrent(token: number | null, interviewId: string): boolean {
    return token !== null && token === this.epoch && this.currentId === interviewId;
  }
}
