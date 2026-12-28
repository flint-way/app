import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api, apiJSON } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type { PetActionState, PetState } from '@/lib/types';
import './pet.css';

/**
 * 桌面宠物「火花团子」：圆滚滚的琥珀色团子 + 头顶小火苗，呼应 flint 火石与品牌琥珀色。
 * 纯 SVG 手绘（轮廓全圆角曲线），状态靠表情 + 火苗大小/姿态 + 弹性动画区分（见 pet.css）。
 *
 * 皮肤取舍：旧二次元 chibi（flint-chibi）退役并移除渲染代码；团子是唯一/默认形象。
 * skin_id 仍原样透传、不做校验——旧配置里存的 flint-chibi 也照常渲染团子，不破坏
 * 类型与配置兼容；后端 skins 列表若后续要做多皮肤，再在此按 skin_id 分发渲染器。
 *
 * 联动：点气泡/团子调 POST /api/pet/open {session_id, kind} 唤起主窗口并跳对应
 * 对话/审批；pet:state 的 bubble 可带 action {session_id, kind}（兼容多种载荷形态，
 * 见 normalizePetPayload），无 action 时 session_id 传空、kind 传 "chat"。
 */

const STATE_LABEL: Record<PetActionState, string> = {
  idle: '待命中',
  sleeping: '打盹中…',
  listening: '正在倾听',
  thinking: '思考中…',
  reading: '翻看文件中',
  working: '努力干活中',
  talking: '回复中…',
  waiting_approval: '等你确认！',
  celebrating: '完成啦！',
  confused: '出了点状况',
};

interface PetBubbleAction {
  session_id: string;
  kind: string;
}

const DEFAULT_ACTION: PetBubbleAction = { session_id: '', kind: 'chat' };

function asRecord(v: unknown): Record<string, unknown> | null {
  return v && typeof v === 'object' ? (v as Record<string, unknown>) : null;
}

function parseAction(v: unknown): PetBubbleAction | null {
  const r = asRecord(v);
  if (!r) return null;
  const sessionId = typeof r.session_id === 'string' ? r.session_id : '';
  const kind = typeof r.kind === 'string' && r.kind ? r.kind : 'chat';
  if (!sessionId && kind === 'chat') return null;
  return { session_id: sessionId, kind };
}

/**
 * 兼容读取 pet:state / GET /api/pet/state 的载荷：
 * - 现状：{ state, bubble: string, skin_id, ... }
 * - 联动后：bubble 旁带 action {session_id, kind}，或 bubble 本身是 {text, action} 对象。
 * 统一归一成 PetState（bubble 为字符串）+ PetBubbleAction | null。
 */
function normalizePetPayload(raw: unknown): { pet: PetState; action: PetBubbleAction | null } | null {
  const r = asRecord(raw);
  if (!r || typeof r.state !== 'string') return null;

  let bubble: string | undefined;
  let action = parseAction(r.action) ?? parseAction(r.bubble_action);
  if (typeof r.bubble === 'string') {
    bubble = r.bubble || undefined;
  } else {
    const b = asRecord(r.bubble);
    if (b) {
      bubble = typeof b.text === 'string' && b.text ? b.text : undefined;
      action = action ?? parseAction(b.action);
    }
  }

  const pet: PetState = {
    state: r.state as PetActionState,
    bubble,
    tool_name: typeof r.tool_name === 'string' ? r.tool_name : undefined,
    detail: typeof r.detail === 'string' ? r.detail : undefined,
    skin_id: typeof r.skin_id === 'string' ? r.skin_id : 'flint-spark',
    bubble_enabled: r.bubble_enabled !== false,
    visible: r.visible !== false,
    x: typeof r.x === 'number' ? r.x : undefined,
    y: typeof r.y === 'number' ? r.y : undefined,
    updated_at: typeof r.updated_at === 'number' ? r.updated_at : Date.now(),
  };
  return { pet, action };
}

/** 任务完成/失败类气泡判定：状态或 action.kind 任一命中即蹦/晃提醒。 */
function bubbleAlertKind(
  state: PetActionState,
  action: PetBubbleAction | null
): 'celebrate' | 'confused' | null {
  if (state === 'celebrating') return 'celebrate';
  if (state === 'confused') return 'confused';
  const kind = action?.kind ?? '';
  if (/done|complete|finish|success/i.test(kind)) return 'celebrate';
  if (/fail|error|confus/i.test(kind)) return 'confused';
  return null;
}

type TransientAnim = '' | 'celebrate' | 'confused' | 'pop' | 'landed';

/** 四角星火花（庆祝时四溅）。 */
function Spark({ x, y, s, delay }: { x: number; y: number; s: number; delay: string }) {
  // 外层 g 负责定位，内层 path 负责 CSS 动画（动画 transform 会覆盖 transform 属性，不能同元素混用）
  return (
    <g transform={`translate(${x} ${y}) scale(${s})`}>
      <path
        className="pet2-spark"
        style={{ animationDelay: delay }}
        d="M0 -9 C1.5 -3, 3 -1.5, 9 0 C3 1.5, 1.5 3, 0 9 C-1.5 3, -3 1.5, -9 0 C-3 -1.5, -1.5 -3, 0 -9 Z"
        fill="#fbbf24"
      />
    </g>
  );
}

function SparkDango({ state }: { state: PetActionState }) {
  const isSleeping = state === 'sleeping';
  const isListening = state === 'listening';
  const isThinking = state === 'thinking';
  const isReading = state === 'reading';
  const isWorking = state === 'working';
  const isTalking = state === 'talking';
  const isApproval = state === 'waiting_approval';
  const isCelebrating = state === 'celebrating';
  const isConfused = state === 'confused';

  const armStroke = '#d97706'; // amber-600，与身体同色系的小手
  const handFill = '#f59e0b'; // amber-500
  const faceStroke = '#451a03'; // 深棕，配琥珀身体
  const cheekOpacity = isSleeping ? 0.3 : isCelebrating || isApproval ? 0.75 : 0.55;

  return (
    <svg
      viewBox="0 0 180 190"
      data-state={state}
      className="pet2 pet2-svg h-36 w-36 drop-shadow-[0_10px_18px_rgba(0,0,0,0.4)]"
      role="img"
      aria-label={`Flint 火花团子（${STATE_LABEL[state] || state}）`}
    >
      <defs>
        <radialGradient id="dangoBody" cx="38%" cy="30%" r="85%">
          <stop offset="0%" stopColor="#fde68a" />
          <stop offset="45%" stopColor="#fbbf24" />
          <stop offset="100%" stopColor="#f59e0b" />
        </radialGradient>
        <linearGradient id="dangoFlame" x1="0" y1="1" x2="0" y2="0">
          <stop offset="0%" stopColor="#ea580c" />
          <stop offset="55%" stopColor="#f59e0b" />
          <stop offset="100%" stopColor="#fcd34d" />
        </linearGradient>
        <linearGradient id="dangoFlameCore" x1="0" y1="1" x2="0" y2="0">
          <stop offset="0%" stopColor="#f59e0b" />
          <stop offset="100%" stopColor="#fef3c7" />
        </linearGradient>
      </defs>

      <ellipse className="pet2-shadow" cx="90" cy="173" rx="42" ry="7" fill="rgba(0,0,0,0.3)" />

      <g className="pet2-body">
        {/* 头顶小火苗（先画，根部被身体盖住，像从头顶冒出来） */}
        <g className="pet2-flame">
          <g className="pet2-flame-flicker">
            <path
              d="M90 12 C97 24, 107 31, 107 42 C107 53, 99 60, 90 60 C81 60, 73 53, 73 42 C73 34, 79 27, 83 21 C84 27, 87 30, 89 31 C88 24, 88 18, 90 12 Z"
              fill="url(#dangoFlame)"
            />
            <path
              d="M90 32 C94 38, 98 41, 98 46 C98 52, 94 55, 90 55 C86 55, 82 52, 82 46 C82 41, 86 37, 90 32 Z"
              fill="url(#dangoFlameCore)"
            />
          </g>
        </g>

        {/* 小脚 */}
        <ellipse cx="67" cy="165" rx="13" ry="7" fill="#b45309" />
        <ellipse cx="113" cy="165" rx="13" ry="7" fill="#b45309" />

        {/* 圆团身体：全圆角曲线 + 径向渐变 + 高光 = 软胶体积感 */}
        <path
          d="M90 50 C125 50, 143 81, 143 113 C143 146, 121 167, 90 167 C59 167, 37 146, 37 113 C37 81, 55 50, 90 50 Z"
          fill="url(#dangoBody)"
          stroke="rgba(146,64,14,0.28)"
          strokeWidth="2"
        />
        <ellipse cx="90" cy="140" rx="29" ry="23" fill="#fef3c7" opacity="0.5" />
        <ellipse
          cx="64"
          cy="80"
          rx="17"
          ry="10"
          fill="#ffffff"
          opacity="0.45"
          transform="rotate(-24 64 80)"
        />
        <circle cx="52" cy="98" r="4" fill="#ffffff" opacity="0.35" />

        {/* 腮红 */}
        <ellipse cx="57" cy="115" rx="7.5" ry="4.2" fill="#fb7185" opacity={cheekOpacity} />
        <ellipse cx="123" cy="115" rx="7.5" ry="4.2" fill="#fb7185" opacity={cheekOpacity} />

        {/* 眉毛：专注 / 困惑 / 求确认时出现 */}
        {isWorking && (
          <>
            <path d="M63 89 L79 94" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
            <path d="M117 89 L101 94" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
          </>
        )}
        {isConfused && (
          <>
            <path d="M63 92 L79 87" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
            <path d="M117 87 L101 92" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
          </>
        )}
        {(isApproval || isThinking) && (
          <>
            <path d="M64 90 Q72 85 80 89" fill="none" stroke={faceStroke} strokeWidth="3" strokeLinecap="round" />
            <path d="M100 89 Q108 85 116 90" fill="none" stroke={faceStroke} strokeWidth="3" strokeLinecap="round" />
          </>
        )}

        {/* 眼睛 */}
        {isSleeping ? (
          <>
            <path d="M64 103 Q72 110 80 103" fill="none" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
            <path d="M100 103 Q108 110 116 103" fill="none" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
          </>
        ) : isCelebrating ? (
          <>
            <path d="M64 106 Q72 97 80 106" fill="none" stroke={faceStroke} strokeWidth="3.4" strokeLinecap="round" />
            <path d="M100 106 Q108 97 116 106" fill="none" stroke={faceStroke} strokeWidth="3.4" strokeLinecap="round" />
          </>
        ) : isConfused ? (
          <>
            <path d="M66 97 L78 109 M78 97 L66 109" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
            <path d="M102 97 L114 109 M114 97 L102 109" stroke={faceStroke} strokeWidth="3.2" strokeLinecap="round" />
          </>
        ) : (
          <g className="pet2-blink">
            <ellipse cx="72" cy="103" rx={isListening || isApproval ? 6.5 : 5.5} ry={isListening || isApproval ? 8.5 : 7.5} fill="#27272a" />
            <ellipse cx="108" cy="103" rx={isListening || isApproval ? 6.5 : 5.5} ry={isListening || isApproval ? 8.5 : 7.5} fill="#27272a" />
            <g className={isThinking ? 'pet2-look-up' : isReading ? 'pet2-look-scan' : ''}>
              <circle cx="74" cy="100" r="2.3" fill="#ffffff" />
              <circle cx="110" cy="100" r="2.3" fill="#ffffff" />
              <circle cx="70" cy="106" r="1.2" fill="#fde68a" />
              <circle cx="106" cy="106" r="1.2" fill="#fde68a" />
            </g>
          </g>
        )}

        {/* 嘴巴 */}
        {isCelebrating ? (
          <path d="M81 115 Q90 127 99 115 Q90 120 81 115 Z" fill="#9a3412" />
        ) : isTalking ? (
          <ellipse className="pet2-talk-mouth" cx="90" cy="118" rx="5" ry="5.5" fill="#9a3412" />
        ) : isConfused ? (
          <path
            d="M82 119 Q86 115 90 119 Q94 123 98 119"
            fill="none"
            stroke={faceStroke}
            strokeWidth="2.6"
            strokeLinecap="round"
          />
        ) : isThinking || isListening || isSleeping ? (
          <circle cx="90" cy="118" r="3.2" fill="#9a3412" opacity="0.85" />
        ) : isApproval ? (
          <ellipse cx="90" cy="118" rx="4.2" ry="5" fill="#9a3412" />
        ) : (
          <path d="M83 116 Q90 122 97 116" fill="none" stroke={faceStroke} strokeWidth="2.6" strokeLinecap="round" />
        )}

        {/* 道具：翻看的书 / 干活的笔记本（深锌机身 + 琥珀标识） */}
        {isReading && (
          <g transform="translate(50 136)">
            <path d="M2 6 C14 1, 30 1, 40 7 L40 30 C30 24, 14 24, 2 29 Z" fill="#fffbeb" stroke="#d97706" strokeWidth="2" strokeLinejoin="round" />
            <path d="M78 6 C66 1, 50 1, 40 7 L40 30 C50 24, 66 24, 78 29 Z" fill="#fef3c7" stroke="#d97706" strokeWidth="2" strokeLinejoin="round" />
            <path d="M9 11 C17 8, 27 8, 34 11 M9 17 C17 14, 27 14, 34 17 M46 11 C53 8, 63 8, 71 11 M46 17 C53 14, 63 14, 71 17" fill="none" stroke="#a1a1aa" strokeWidth="2" strokeLinecap="round" />
          </g>
        )}
        {isWorking && (
          <g transform="translate(55 138)">
            <rect x="2" y="0" width="66" height="30" rx="7" fill="#27272a" stroke="#52525b" strokeWidth="2" />
            <rect x="8" y="5" width="54" height="20" rx="4" fill="#18181b" />
            <path
              d="M35 9 C37.5 12.5, 40 14, 40 17 C40 20, 37.8 21.5, 35 21.5 C32.2 21.5, 30 20, 30 17 C30 14.5, 32.5 12.5, 35 9 Z"
              fill="#f59e0b"
            />
            <rect x="0" y="30" width="70" height="5" rx="2.5" fill="#3f3f46" />
          </g>
        )}

        {/* 小手：按状态摆姿势 */}
        {isApproval ? (
          <>
            <g className="pet2-arm-wave-l">
              <path d="M46 118 L27 88" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
              <circle cx="26" cy="86" r="8" fill={handFill} />
            </g>
            <path d="M134 122 L148 140" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
            <circle cx="149" cy="142" r="7.5" fill={handFill} />
          </>
        ) : isCelebrating ? (
          <>
            <g className="pet2-arm-wave-l">
              <path d="M46 116 L25 88" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
              <circle cx="24" cy="86" r="8" fill={handFill} />
            </g>
            <g className="pet2-arm-wave-r">
              <path d="M134 116 L155 88" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
              <circle cx="156" cy="86" r="8" fill={handFill} />
            </g>
          </>
        ) : isWorking ? (
          <>
            <g className="pet2-type-l">
              <path d="M48 124 L66 140" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
              <circle cx="68" cy="142" r="7" fill={handFill} />
            </g>
            <g className="pet2-type-r">
              <path d="M132 124 L114 140" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
              <circle cx="112" cy="142" r="7" fill={handFill} />
            </g>
          </>
        ) : isReading ? (
          <>
            <path d="M46 122 L54 146" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
            <circle cx="55" cy="148" r="7" fill={handFill} />
            <path d="M134 122 L126 146" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
            <circle cx="125" cy="148" r="7" fill={handFill} />
          </>
        ) : isThinking ? (
          <>
            <path d="M46 122 L34 142" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
            <circle cx="33" cy="144" r="7.5" fill={handFill} />
            {/* 托腮 */}
            <path d="M134 124 L108 126" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
            <circle cx="105" cy="126" r="7.5" fill={handFill} />
          </>
        ) : isListening ? (
          <>
            <path d="M46 122 L34 142" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
            <circle cx="33" cy="144" r="7.5" fill={handFill} />
            {/* 手拢在耳边听 */}
            <path d="M136 120 L148 104" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
            <circle cx="149" cy="102" r="7.5" fill={handFill} />
          </>
        ) : isTalking ? (
          <>
            <path d="M46 122 L34 142" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
            <circle cx="33" cy="144" r="7.5" fill={handFill} />
            <g className="pet2-gesture">
              <path d="M134 120 L150 106" stroke={armStroke} strokeWidth="12" strokeLinecap="round" />
              <circle cx="151" cy="104" r="7.5" fill={handFill} />
            </g>
          </>
        ) : isConfused ? (
          <>
            {/* 摊手耸肩 */}
            <path d="M46 120 L24 108" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
            <circle cx="22" cy="107" r="7.5" fill={handFill} />
            <path d="M134 120 L156 108" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
            <circle cx="158" cy="107" r="7.5" fill={handFill} />
          </>
        ) : (
          <>
            <g className="pet2-arm-sway">
              <path d="M46 122 L34 142" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
              <circle cx="33" cy="144" r="7.5" fill={handFill} />
            </g>
            <g className="pet2-arm-sway" style={{ animationDelay: '-1.6s' }}>
              <path d="M134 122 L146 142" stroke={armStroke} strokeWidth="13" strokeLinecap="round" />
              <circle cx="147" cy="144" r="7.5" fill={handFill} />
            </g>
          </>
        )}

        {/* 状态装饰 */}
        {isSleeping && (
          <g fontWeight="bold" fill="#d4d4d8">
            <text className="pet2-zzz" x="128" y="62" fontSize="13">Z</text>
            <text className="pet2-zzz" style={{ animationDelay: '-0.9s' }} x="141" y="46" fontSize="17" fill="#fcd34d">z</text>
            <text className="pet2-zzz" style={{ animationDelay: '-1.8s' }} x="155" y="30" fontSize="12">z</text>
          </g>
        )}
        {isThinking && (
          <g fill="#e4e4e7">
            <circle className="pet2-thought" cx="140" cy="66" r="3.5" opacity="0.8" />
            <circle className="pet2-thought" style={{ animationDelay: '-0.7s' }} cx="151" cy="52" r="5" opacity="0.9" />
            <circle className="pet2-thought" style={{ animationDelay: '-1.4s' }} cx="163" cy="36" r="7.5" />
          </g>
        )}
        {isListening && (
          <g fill="none" stroke="#f59e0b" strokeWidth="3" strokeLinecap="round">
            <path className="pet2-sound" d="M26 90 Q17 103 26 116" />
            <path className="pet2-sound" style={{ animationDelay: '-0.45s' }} d="M15 82 Q2 103 15 124" />
            <path className="pet2-sound" style={{ animationDelay: '-0.2s' }} d="M154 90 Q163 103 154 116" />
            <path className="pet2-sound" style={{ animationDelay: '-0.65s' }} d="M165 82 Q178 103 165 124" />
          </g>
        )}
        {isApproval && (
          <g className="pet2-badge">
            <circle cx="150" cy="62" r="12" fill="#f59e0b" stroke="#27272a" strokeWidth="2.5" />
            <text x="150" y="68" textAnchor="middle" fontSize="16" fontWeight="bold" fill="#ffffff">!</text>
          </g>
        )}
        {isConfused && (
          <text className="pet2-question" x="146" y="66" fontSize="26" fontWeight="bold" fill="#fbbf24">?</text>
        )}
        {isCelebrating && (
          <>
            <Spark x={32} y={62} s={1} delay="0s" />
            <Spark x={148} y={54} s={1.15} delay="-0.3s" />
            <Spark x={158} y={110} s={0.8} delay="-0.55s" />
            <Spark x={24} y={112} s={0.85} delay="-0.15s" />
            <Spark x={90} y={30} s={0.7} delay="-0.45s" />
          </>
        )}
      </g>
    </svg>
  );
}

export function DesktopPet() {
  const [pet, setPet] = useState<PetState>({
    state: 'idle',
    skin_id: 'flint-spark',
    bubble_enabled: true,
    visible: true,
    updated_at: Date.now(),
  });
  const [bubbleAction, setBubbleAction] = useState<PetBubbleAction | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [docked, setDocked] = useState<'left' | 'right' | ''>('right');
  const [peeking, setPeeking] = useState(false);
  const [transient, setTransient] = useState<TransientAnim>('');

  const dragRef = useRef<{
    active: boolean;
    moved: boolean;
    startX: number;
    startY: number;
    lastX: number;
    lastT: number;
    rafId: number | null;
    pendingDx: number;
    pendingDy: number;
  }>({
    active: false,
    moved: false,
    startX: 0,
    startY: 0,
    lastX: 0,
    lastT: 0,
    rafId: null,
    pendingDx: 0,
    pendingDy: 0,
  });
  const hideTimerRef = useRef<number | null>(null);
  const tiltRef = useRef<HTMLDivElement | null>(null);
  const transientTimerRef = useRef<number | null>(null);
  const bubbleSigRef = useRef<string>('');

  /** 一次性弹性动画（蹦/晃/点击弹/落地回弹），同类可重复触发。 */
  const triggerTransient = useCallback((kind: Exclude<TransientAnim, ''>) => {
    if (transientTimerRef.current !== null) window.clearTimeout(transientTimerRef.current);
    setTransient('');
    window.requestAnimationFrame(() => {
      setTransient(kind);
      transientTimerRef.current = window.setTimeout(() => setTransient(''), 900);
    });
  }, []);

  useEffect(
    () => () => {
      if (transientTimerRef.current !== null) window.clearTimeout(transientTimerRef.current);
      if (hideTimerRef.current !== null) window.clearTimeout(hideTimerRef.current);
    },
    []
  );

  /**
   * 唤起主窗口并跳对应对话/审批：POST /api/pet/open {session_id, kind}。
   * 无 action 时 session_id 传空、kind 传 "chat"。接口未就绪/失败时回退原生
   * window.showMain，保证点击至少能把主窗口唤起来。
   */
  const openPet = useCallback((action: PetBubbleAction | null) => {
    const payload = action ?? DEFAULT_ACTION;
    void apiJSON<{ ok?: boolean }>('/api/pet/open', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: payload.session_id, kind: payload.kind }),
    })
      .then((res) => {
        if (res && res.ok === false) void api.nativeCall('window.showMain');
      })
      .catch(() => {
        void api.nativeCall('window.showMain');
      });
  }, []);

  useEffect(() => {
    void api
      .getPetState()
      .then((res) => {
        const norm = normalizePetPayload(res?.state);
        if (norm) {
          setPet(norm.pet);
          setBubbleAction(norm.action);
          // 初始载荷只记签名不蹦，避免一打开就误报
          bubbleSigRef.current = norm.pet.bubble
            ? `${norm.pet.state}|${norm.pet.bubble}|${norm.action?.session_id ?? ''}`
            : '';
        }
      })
      .catch(() => {});
    return onWailsEvent<unknown>('pet:state', (raw) => {
      const norm = normalizePetPayload(raw);
      if (!norm) return;
      setPet(norm.pet);
      setBubbleAction(norm.action);
      if (norm.pet.state !== 'idle' && norm.pet.state !== 'sleeping') {
        setPeeking(false);
      }
      // 新气泡出现且是任务完成/失败类 → 蹦/晃一下提醒（同签名重复推送不重复蹦）
      const sig = norm.pet.bubble
        ? `${norm.pet.state}|${norm.pet.bubble}|${norm.action?.session_id ?? ''}`
        : '';
      if (sig && sig !== bubbleSigRef.current) {
        const alert = bubbleAlertKind(norm.pet.state, norm.action);
        if (alert) triggerTransient(alert);
      }
      bubbleSigRef.current = sig;
    });
  }, [triggerTransient]);

  const clearHideTimer = () => {
    if (hideTimerRef.current !== null) {
      window.clearTimeout(hideTimerRef.current);
      hideTimerRef.current = null;
    }
  };

  const scheduleHalfHide = (targetDocked = docked) => {
    clearHideTimer();
    if (!targetDocked || dragRef.current.active || menuOpen) return;
    if (pet.state !== 'idle' && pet.state !== 'sleeping') return;
    hideTimerRef.current = window.setTimeout(() => {
      void api.nativeCall('pet.peek', { peek: true }).then((res) => {
        if (res?.ok) setPeeking(Boolean(res.peeking));
      });
    }, 650);
  };

  const handleMouseEnter = () => {
    clearHideTimer();
    if (peeking) {
      setPeeking(false);
      void api.nativeCall('pet.peek', { peek: false });
    }
  };

  const handleMouseLeave = () => {
    scheduleHalfHide();
  };

  const handlePointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    clearHideTimer();
    setMenuOpen(false);
    e.currentTarget.setPointerCapture(e.pointerId);
    dragRef.current = {
      active: true,
      moved: false,
      startX: e.screenX,
      startY: e.screenY,
      lastX: e.screenX,
      lastT: performance.now(),
      rafId: null,
      pendingDx: 0,
      pendingDy: 0,
    };
    void api.nativeCall('pet.dragStart');
  };

  const handlePointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d.active) return;
    const dx = Math.round(e.screenX - d.startX);
    const dy = Math.round(e.screenY - d.startY);
    if (!d.moved && Math.hypot(dx, dy) > 4) {
      d.moved = true;
    }
    if (!d.moved) return;
    d.pendingDx = dx;
    d.pendingDy = dy;
    // 拖拽倾斜惯性：按水平速度倾斜 + 轻微压扁，transition 制造滞后感
    const now = performance.now();
    const dt = Math.max(now - d.lastT, 1);
    const vx = (e.screenX - d.lastX) / dt; // px/ms
    d.lastX = e.screenX;
    d.lastT = now;
    if (tiltRef.current) {
      const tilt = Math.max(-16, Math.min(16, vx * 10));
      tiltRef.current.style.transform = `rotate(${tilt.toFixed(1)}deg) scale(1.03, 0.97)`;
    }
    if (d.rafId === null) {
      d.rafId = window.requestAnimationFrame(() => {
        d.rafId = null;
        if (d.active) {
          void api.nativeCall('pet.dragMove', { dx: d.pendingDx, dy: d.pendingDy });
        }
      });
    }
  };

  const handlePointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d.active) return;
    d.active = false;
    if (d.rafId !== null) {
      window.cancelAnimationFrame(d.rafId);
      d.rafId = null;
    }
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId);
    }
    if (tiltRef.current) {
      tiltRef.current.style.transform = 'rotate(0deg) scale(1, 1)';
    }

    if (d.moved) {
      triggerTransient('landed'); // 落地回弹
      void api
        .nativeCall('pet.dragEnd')
        .then((res) => {
          const nextDock = (res?.docked as 'left' | 'right' | '') || '';
          setDocked(nextDock);
          setPeeking(false);
          if (nextDock) {
            scheduleHalfHide(nextDock);
          }
        })
        .catch(() => {});
      return;
    }

    triggerTransient('pop');
    openPet(bubbleAction);
  };

  const handleDockSide = (side: 'left' | 'right') => {
    setMenuOpen(false);
    void api.nativeCall('pet.dock', { side }).then(() => {
      setDocked(side);
      setPeeking(false);
    });
  };

  const peekClass = peeking
    ? docked === 'left'
      ? 'pet2-peek-left'
      : docked === 'right'
      ? 'pet2-peek-right'
      : 'pet2-peek-none'
    : 'pet2-peek-none';

  const isActive = pet.state !== 'idle' && pet.state !== 'sleeping';

  return (
    <div
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
      onContextMenu={(e) => {
        e.preventDefault();
        setMenuOpen((v) => !v);
      }}
      className="relative flex h-screen w-screen flex-col items-center justify-end select-none bg-transparent pb-2"
    >
      {pet.bubble_enabled && pet.bubble && !peeking && (
        <div
          key={`${pet.state}|${pet.bubble}`}
          onClick={() => openPet(bubbleAction)}
          title="点击打开对应对话"
          className="pet2-bubble"
        >
          <span className="pet2-bubble-dot" aria-hidden="true" />
          <span>{pet.bubble}</span>
        </div>
      )}

      {menuOpen && (
        <div className="absolute top-2 right-2 z-20 w-32 rounded-xl border border-white/10 bg-zinc-900/95 p-1 text-[11px] text-zinc-100 shadow-xl backdrop-blur-md">
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.nativeCall('window.showMain');
            }}
            className="block w-full rounded-lg px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            打开主窗口
          </button>
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.nativeCall('window.quickbar');
            }}
            className="block w-full rounded-lg px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            快速问答条
          </button>
          <button
            type="button"
            onClick={() => handleDockSide('left')}
            className="block w-full rounded-lg px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            贴靠左边隐藏
          </button>
          <button
            type="button"
            onClick={() => handleDockSide('right')}
            className="block w-full rounded-lg px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            贴靠右边隐藏
          </button>
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.updatePetConfig({ bubble_enabled: !pet.bubble_enabled });
            }}
            className="block w-full rounded-lg px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            {pet.bubble_enabled ? '关闭气泡提示' : '开启气泡提示'}
          </button>
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.togglePet();
            }}
            className="block w-full rounded-lg px-2 py-1 text-left text-rose-300 hover:bg-white/10 cursor-pointer"
          >
            隐藏桌面伴侣
          </button>
        </div>
      )}

      <div
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        title="按住拖拽（拖到屏幕左右边缘自动靠边隐藏一半）/ 单击唤起主窗口 / 右键菜单"
        className="pet2-drag cursor-grab active:cursor-grabbing"
      >
        <div className={peekClass}>
          <div ref={tiltRef} className="pet2-tilt">
            <div
              className={transient ? `pet2-transient-${transient}` : undefined}
              onAnimationEnd={(e) => {
                if (e.animationName.startsWith('pet2-transient')) setTransient('');
              }}
            >
              <SparkDango state={pet.state} />
            </div>
          </div>
        </div>
      </div>

      {isActive && !peeking && (
        <div className="mt-0.5 flex items-center gap-1.5 rounded-full border border-white/10 bg-zinc-900/85 px-2 py-0.5 text-[10px] font-medium text-zinc-200 backdrop-blur-sm">
          <span
            className={`h-1.5 w-1.5 rounded-full ${
              pet.state === 'waiting_approval'
                ? 'bg-amber-400 animate-ping'
                : pet.state === 'confused'
                ? 'bg-rose-400'
                : pet.state === 'celebrating'
                ? 'bg-emerald-400'
                : 'bg-amber-400 animate-pulse'
            }`}
          />
          <span>{STATE_LABEL[pet.state] || pet.state}</span>
        </div>
      )}
    </div>
  );
}
