import { useEffect, useRef, useState } from 'react';
import { Loader2, Mic, Square } from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/utils';
import { voiceApi } from '@/lib/api/voice';
import { apiErrorText } from '@/lib/apiError';
import {
  getSpeechRecognitionCtor,
  voiceInputErrorText,
  type SpeechRecognitionLike,
} from '@/lib/voice';

type MicState = 'idle' | 'listening' | 'transcribing';

/**
 * 输入区麦克风：优先系统听写（Web Speech API，免费即时、出中间结果），
 * 不可用时录音走后端供应商 STT（/api/voice/transcribe）。
 * 转好的文字经 onText 追加进输入框（不自动发送，用户可改）。
 * 任何失败都 toast 人话原因 + 降级建议，绝不静默。
 */
export function VoiceMicButton({ onText }: { onText: (text: string) => void }) {
  const [state, setState] = useState<MicState>('idle');
  const recognitionRef = useRef<SpeechRecognitionLike | null>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const finalTextRef = useRef('');

  const cleanupStream = () => {
    streamRef.current?.getTracks().forEach((t) => t.stop());
    streamRef.current = null;
    recorderRef.current = null;
  };

  useEffect(
    () => () => {
      recognitionRef.current?.abort();
      if (recorderRef.current?.state === 'recording') recorderRef.current.stop();
      cleanupStream();
    },
    []
  );

  const deliver = (text: string) => {
    const clean = text.trim();
    if (!clean) {
      toast.error('没听清（没有识别到文字）。靠近麦克风再说一遍，或用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）');
      return;
    }
    onText(clean);
  };

  const startRecording = async () => {
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
      toast.error('当前环境不支持录音。可以用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）把话打进输入框。');
      return;
    }
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch (e) {
      toast.error(voiceInputErrorText(e));
      return;
    }
    streamRef.current = stream;
    const mimeType = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg']
      .find((m) => MediaRecorder.isTypeSupported(m));
    const recorder = new MediaRecorder(stream, mimeType ? { mimeType } : undefined);
    recorderRef.current = recorder;
    const chunks: Blob[] = [];
    recorder.ondataavailable = (e) => {
      if (e.data.size > 0) chunks.push(e.data);
    };
    recorder.onstop = () => {
      const type = recorder.mimeType || mimeType || 'audio/webm';
      cleanupStream();
      const blob = new Blob(chunks, { type });
      if (blob.size === 0) {
        setState('idle');
        toast.error('没录到声音。检查麦克风后重试，或用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）');
        return;
      }
      setState('transcribing');
      void (async () => {
        try {
          const buf = await blob.arrayBuffer();
          let binary = '';
          const bytes = new Uint8Array(buf);
          for (let i = 0; i < bytes.length; i += 0x8000) {
            binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
          }
          const res = await voiceApi.voiceTranscribe({
            audio_base64: btoa(binary),
            mime_type: type,
            language: (navigator.language || 'zh').split('-')[0],
          });
          deliver(res.text);
        } catch (e) {
          toast.error(apiErrorText(e));
        } finally {
          setState('idle');
        }
      })();
    };
    recorder.start();
    setState('listening');
  };

  const startDictation = (Ctor: new () => SpeechRecognitionLike) => {
    const recognition = new Ctor();
    recognitionRef.current = recognition;
    recognition.lang = navigator.language || 'zh-CN';
    recognition.interimResults = true;
    recognition.continuous = true;
    finalTextRef.current = '';
    let fellBack = false;
    recognition.onresult = (event) => {
      for (let i = event.resultIndex; i < event.results.length; i += 1) {
        const result = event.results[i];
        if (result.isFinal) finalTextRef.current += result[0].transcript;
      }
    };
    recognition.onerror = (event) => {
      // 系统听写服务不可用（常见于桌面 WebView）→ 自动降级录音+供应商 STT；
      // 权限被拒则直接人话提示，录音同样用不了麦克风，不折腾。
      if (event.error === 'service-not-allowed' || event.error === 'network') {
        fellBack = true;
        recognitionRef.current = null;
        void startRecording();
        return;
      }
      if (event.error !== 'aborted') {
        toast.error(voiceInputErrorText(new Error(event.error)));
      }
      recognitionRef.current = null;
      setState('idle');
    };
    recognition.onend = () => {
      if (fellBack) return;
      recognitionRef.current = null;
      setState('idle');
      if (finalTextRef.current.trim()) deliver(finalTextRef.current);
    };
    try {
      recognition.start();
      setState('listening');
    } catch {
      recognitionRef.current = null;
      void startRecording();
    }
  };

  const toggle = () => {
    if (state === 'transcribing') return;
    if (state === 'listening') {
      if (recognitionRef.current) recognitionRef.current.stop();
      else if (recorderRef.current?.state === 'recording') recorderRef.current.stop();
      return;
    }
    const Ctor = getSpeechRecognitionCtor();
    if (Ctor) startDictation(Ctor);
    else void startRecording();
  };

  return (
    <button
      type="button"
      onClick={toggle}
      disabled={state === 'transcribing'}
      title={
        state === 'listening'
          ? '正在听…点击停止并转成文字'
          : state === 'transcribing'
            ? '正在把录音转成文字…'
            : '语音输入：点一下说话，再点一下停止（优先系统听写，否则走供应商语音识别）'
      }
      aria-label="语音输入"
      className={cn(
        'inline-flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors disabled:cursor-wait',
        state === 'listening'
          ? 'animate-pulse bg-[var(--danger)]/12 text-[var(--danger)]'
          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
      )}
    >
      {state === 'transcribing' ? (
        <Loader2 className="h-3.5 w-3.5 animate-spin" />
      ) : state === 'listening' ? (
        <Square className="h-3 w-3 fill-current" />
      ) : (
        <Mic className="h-3.5 w-3.5" />
      )}
    </button>
  );
}
