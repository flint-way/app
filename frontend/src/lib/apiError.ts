/** API 错误透传（纯逻辑，可单测）：后端桥把非 2xx 以
 * "HTTP <code>: <msg>\n<完整错误体 JSON>" 抛回，这里解析出
 * status/code/hint/detail/body 挂到 Error 上，调用方 toast 时
 * 能展示修复提示，而不是只剩一句笼统失败。 */
export interface ApiError extends Error {
  status?: number;
  code?: string;
  hint?: string;
  detail?: string;
  body?: unknown;
}

export function parseApiError(raw: unknown): ApiError {
  const text = raw instanceof Error ? raw.message : String(raw ?? '');
  const m = /^HTTP (\d{3}):\s*([^\n]*)(?:\n([\s\S]*))?$/.exec(text);
  if (!m) {
    return (raw instanceof Error ? raw : new Error(text || '请求失败')) as ApiError;
  }
  const err = new Error(m[2] || text) as ApiError;
  err.status = Number(m[1]);
  const bodyText = (m[3] || '').trim();
  if (bodyText) {
    try {
      const body = JSON.parse(bodyText) as Record<string, unknown>;
      err.body = body;
      if (typeof body.error_code === 'string') err.code = body.error_code;
      else if (typeof body.code === 'string') err.code = body.code;
      if (typeof body.error_hint === 'string') err.hint = body.error_hint;
      else if (typeof body.hint === 'string') err.hint = body.hint;
      if (typeof body.error_detail === 'string') err.detail = body.error_detail;
      else if (typeof body.detail === 'string') err.detail = body.detail;
    } catch {
      err.detail = bodyText;
    }
  }
  return err;
}

/** 给 toast 用的完整文案：主消息 + 修复提示（有则附上）。 */
export function apiErrorText(e: unknown): string {
  const err = parseApiError(e);
  return err.hint && !err.message.includes(err.hint)
    ? `${err.message}（${err.hint}）`
    : err.message;
}

/** 解析 2xx 响应体：空体按 {}（无内容成功）；非 JSON 体是异常响应，
 * 必须抛错透传原文，绝不能伪装成 {raw} 让面板显示空数据。 */
export function parseApiBody<T>(text: string): T {
  if (!text || !text.trim()) return {} as T;
  try {
    return JSON.parse(text) as T;
  } catch {
    const err = new Error(`服务返回了无法解析的响应：${text.slice(0, 200)}`) as ApiError;
    err.detail = text;
    throw err;
  }
}
