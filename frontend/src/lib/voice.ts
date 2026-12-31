/**
 * 语音播放控制与系统听写探测（纯逻辑在 ./voiceText，可单测）：
 * - speakText / stopSpeaking：全局单例朗读，再点一次或播新段落自动停旧的
 * - getSpeechRecognitionCtor：系统听写（Web Speech API）可用性探测
 */
import { voiceApi } from './api/voice';
import { stripMarkdownForSpeech, chunkTextForSpeech } from './voiceText';

export {
  stripMarkdownForSpeech,
  chunkTextForSpeech,
  voiceInputErrorText,
} from './voiceText';

// ---- 全局单例朗读播放 ----

let speakToken = 0;
let currentAudio: HTMLAudioElement | null = null;

export function isSpeaking(): boolean {
  return currentAudio !== null;
}

export function stopSpeaking(): void {
  speakToken += 1;
  if (currentAudio) {
    currentAudio.pause();
    currentAudio.src = '';
    currentAudio = null;
  }
}

/**
 * 朗读一段回复：分段逐段向后端合成并播放。
 * onState 回调 loading/playing/done，供按钮切换图标；失败抛人话错误。
 * 返回的 promise 在全部播完（或被 stopSpeaking 打断）时 resolve。
 */
export async function speakText(
  rawText: string,
  onState?: (state: 'loading' | 'playing' | 'done') => void
): Promise<void> {
  const text = stripMarkdownForSpeech(rawText);
  if (!text) throw new Error('这条回复没有可朗读的文字内容');
  stopSpeaking();
  const token = speakToken;
  const chunks = chunkTextForSpeech(text);
  try {
    for (const chunk of chunks) {
      if (token !== speakToken) return;
      onState?.('loading');
      const res = await voiceApi.voiceSpeech({ text: chunk });
      if (token !== speakToken) return;
      const audio = new Audio(
        `data:${res.mime_type || 'audio/mpeg'};base64,${res.audio_base64}`
      );
      currentAudio = audio;
      onState?.('playing');
      await new Promise<void>((resolve, reject) => {
        audio.onended = () => resolve();
        audio.onerror = () =>
          reject(new Error('音频播放失败（格式不被当前环境支持）。换个朗读模型再试'));
        audio.play().catch(reject);
      });
      if (currentAudio === audio) currentAudio = null;
    }
  } finally {
    if (token === speakToken) {
      currentAudio = null;
      onState?.('done');
    }
  }
}

// ---- 系统听写（Web Speech API） ----

export interface SpeechRecognitionLike {
  lang: string;
  interimResults: boolean;
  continuous: boolean;
  onresult:
    | ((event: {
        resultIndex: number;
        results: ArrayLike<{ isFinal: boolean; 0: { transcript: string } }>;
      }) => void)
    | null;
  onerror: ((event: { error: string }) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort: () => void;
}

export function getSpeechRecognitionCtor():
  | (new () => SpeechRecognitionLike)
  | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as Record<string, unknown>;
  const ctor = w.SpeechRecognition || w.webkitSpeechRecognition;
  return typeof ctor === 'function'
    ? (ctor as new () => SpeechRecognitionLike)
    : null;
}

