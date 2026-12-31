/**
 * pc_screen_inspect 截屏结果 → 对话附件的解析（纯函数，可单测）。
 *
 * 工具 capture/capture_context 的输出 JSON 带 attachment{path,name,
 * mime,type}；旧结果只有 path+mime=image/png。两者都认，其余
 * （active_window/ui_tree/非 JSON）返回 null，按钮不渲染。
 */
export interface ScreenAttachmentRef {
  path: string;
  name: string;
}

export function parseScreenAttachment(detail: string | undefined | null): ScreenAttachmentRef | null {
  if (!detail) return null;
  let obj: unknown;
  try {
    obj = JSON.parse(detail);
  } catch {
    return null;
  }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return null;
  const rec = obj as Record<string, unknown>;
  const att = rec.attachment;
  if (att && typeof att === 'object' && !Array.isArray(att)) {
    const a = att as Record<string, unknown>;
    if (typeof a.path === 'string' && a.path.trim()) {
      return {
        path: a.path.trim(),
        name: typeof a.name === 'string' && a.name.trim() ? a.name.trim() : 'screenshot.png',
      };
    }
  }
  if (
    typeof rec.path === 'string' &&
    rec.path.trim() &&
    typeof rec.mime === 'string' &&
    rec.mime.startsWith('image/')
  ) {
    const base = rec.path.trim().split(/[\\/]/).pop() || 'screenshot.png';
    return { path: rec.path.trim(), name: base };
  }
  return null;
}
