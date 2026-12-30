/** 原生选文件夹结果判定（纯逻辑，可单测）。
 * 关键区分：桌面端原生对话框已弹出时，用户取消/出错都应静默
 * 返回，绝不能再弹工作区浏览器弹窗；只有无原生桥（网页版）
 * 才回退到工作区弹窗手动选。 */
export type PickFolderOutcome =
  | { kind: 'path'; path: string }
  | { kind: 'cancelled' }
  | { kind: 'fallback' };

export function decidePickFolder(
  nativeAvailable: boolean,
  res: { ok?: boolean; path?: unknown; cancelled?: unknown; error?: unknown } | null | undefined
): PickFolderOutcome {
  if (!nativeAvailable) return { kind: 'fallback' };
  if (res?.ok && typeof res.path === 'string' && res.path) {
    return { kind: 'path', path: res.path };
  }
  // 原生已处理：取消（cancelled/空路径）或失败都不回退弹窗。
  return { kind: 'cancelled' };
}
