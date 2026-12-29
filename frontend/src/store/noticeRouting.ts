/**
 * 铃铛/桌宠提醒点击路由的纯判定逻辑。
 *
 *  - current：源对话就是当前对话，无需动作；
 *  - switch：源对话仍存在，跳过去；
 *  - create：无源全局提醒，新建对话自动发送分析指令
 *    （带 dedup_key，重复点击复用已建对话）；
 *  - create-source-deleted：源对话已被删除，降级新建对话分析
 *    并明确提示，绝不跳到不存在的会话死路。
 */

export type NoticeRoute = 'current' | 'switch' | 'create' | 'create-source-deleted';

export interface NoticeRouteInput {
  /** 提醒的源对话 id（空 = 无源全局） */
  sourceId: string;
  currentSessionId: string;
  /** 已知会话 id 集合；null = 列表查不到，不误判删除、按 switch 走 */
  knownSessionIds: ReadonlySet<string> | null;
}

export function decideNoticeRoute(input: NoticeRouteInput): NoticeRoute {
  const source = (input.sourceId || '').trim();
  if (!source) return 'create';
  if (source === input.currentSessionId) return 'current';
  if (input.knownSessionIds && !input.knownSessionIds.has(source)) {
    return 'create-source-deleted';
  }
  return 'switch';
}
