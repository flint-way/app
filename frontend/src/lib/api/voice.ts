// 语音输入转写 / 回复朗读。统一经 request(method, path, body) 收口，见 ./request。
// 后端复用当前供应商 OpenAI 兼容 /audio 接口；不支持时抛人话 ApiError，调用方 toast。
import { request } from './request';

export const voiceApi = {
  voiceTranscribe: (body: {
    audio_base64: string;
    mime_type?: string;
    filename?: string;
    language?: string;
  }) =>
    request<{ ok: boolean; text: string; model: string }>(
      'POST',
      '/api/voice/transcribe',
      body
    ),
  voiceSpeech: (body: { text: string; voice?: string }) =>
    request<{
      ok: boolean;
      audio_base64: string;
      mime_type: string;
      model: string;
      voice: string;
    }>('POST', '/api/voice/speech', body),
};
