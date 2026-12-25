import { Call, Events } from '@wailsio/runtime';
import type { Attachment } from './types';

const BRIDGE_PREFIX = 'github.com/flint-way/app/internal/server.WailsBridge.';

export interface UploadFilePayload {
  name: string;
  mime: string;
  base64: string;
}

export function wailsCallAPI(method: string, path: string, bodyJSON = ''): Promise<string> {
  return Call.ByName(`${BRIDGE_PREFIX}CallAPI`, method, path, bodyJSON);
}

export function wailsUploadFiles(files: UploadFilePayload[]): Promise<string> {
  return Call.ByName(`${BRIDGE_PREFIX}UploadFiles`, files);
}

export function wailsStartChatStream(message: string, attachments: Attachment[]): Promise<void> {
  return Call.ByName(`${BRIDGE_PREFIX}StartChatStream`, message, attachments);
}

export function wailsStopChatStream(): Promise<void> {
  return Call.ByName(`${BRIDGE_PREFIX}StopChatStream`);
}

export function wailsCallNative(
  action: string,
  args?: Record<string, unknown>
): Promise<Record<string, unknown>> {
  return Call.ByName(`${BRIDGE_PREFIX}CallNative`, action, args ?? {});
}

export function wailsIsNative(): Promise<boolean> {
  return Call.ByName(`${BRIDGE_PREFIX}IsNative`);
}

export function onWailsEvent<T = Record<string, unknown>>(
  name: string,
  handler: (data: T) => void
): () => void {
  return Events.On(name, (ev) => {
    const raw = ev?.data;
    const payload = Array.isArray(raw) && raw.length === 1 ? raw[0] : raw;
    handler((payload ?? {}) as T);
  });
}
