import { wailsCallAPI } from '../wails';
import { parseApiBody, parseApiError } from '../apiError';

export type { ApiError } from '../apiError';

/**
 * 统一请求收口：所有域文件（chat/personal/mcp/...）只声明
 * request(method, path, body)，不再手写 method/headers/JSON.stringify 样板。
 * body 为 undefined 时不发送请求体；其余值（含 {}）按 JSON 序列化，
 * 与拆分前 apiJSON 的行为一致（headers 原本就被桥接层忽略）。
 */
export async function request<T = Record<string, unknown>>(
  method: string,
  path: string,
  body?: unknown
): Promise<T> {
  const bodyStr = body === undefined ? '' : JSON.stringify(body);
  let text: string;
  try {
    text = await wailsCallAPI(method.toUpperCase(), path, bodyStr);
  } catch (e) {
    // 非 2xx：status/code/hint/detail/完整错误体一并透传给调用方展示。
    throw parseApiError(e);
  }
  // 2xx 但响应体异常（非 JSON）同样抛错，绝不伪装成空数据。
  return parseApiBody<T>(text);
}

/** 兼容旧签名（DesktopPet 等仍在用）；新代码请用 request()。 */
export async function apiJSON<T = Record<string, unknown>>(
  url: string,
  opts: RequestInit = {}
): Promise<T> {
  const method = (opts.method || 'GET').toUpperCase();
  const bodyStr = typeof opts.body === 'string' ? opts.body : '';
  let text: string;
  try {
    text = await wailsCallAPI(method, url, bodyStr);
  } catch (e) {
    throw parseApiError(e);
  }
  return parseApiBody<T>(text);
}

export function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = typeof reader.result === 'string' ? reader.result : '';
      const idx = res.indexOf(',');
      resolve(idx >= 0 ? res.slice(idx + 1) : res);
    };
    reader.onerror = () => reject(reader.error || new Error('读取文件失败'));
    reader.readAsDataURL(file);
  });
}
