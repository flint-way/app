import React, { useEffect, useRef, useState } from 'react';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type { PetActionState, PetState } from '@/lib/types';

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

function ChibiCharacter({
  state,
  tiltClass,
}: {
  state: PetActionState;
  tiltClass?: string;
}) {
  const isSleeping = state === 'sleeping';
  const isListening = state === 'listening';
  const isThinking = state === 'thinking';
  const isReading = state === 'reading';
  const isWorking = state === 'working';
  const isTalking = state === 'talking';
  const isApproval = state === 'waiting_approval';
  const isCelebrating = state === 'celebrating';
  const isConfused = state === 'confused';

  const bodyAnim = isCelebrating
    ? 'pet-jump'
    : isConfused
    ? 'pet-shake'
    : 'pet-breathe';

  const headAnim = isThinking || isListening ? 'pet-think-head' : '';

  return (
    <svg
      viewBox="0 0 180 190"
      className={`h-36 w-36 drop-shadow-[0_10px_18px_rgba(0,0,0,0.45)] transition-transform duration-300 ${tiltClass || ''}`}
      aria-label={`Flint 酱 (${STATE_LABEL[state] || state})`}
    >
      <defs>
        <linearGradient id="flintHair" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="#6366f1" />
          <stop offset="100%" stopColor="#3b82f6" />
        </linearGradient>
        <linearGradient id="flintHoodie" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#1e293b" />
          <stop offset="100%" stopColor="#0f172a" />
        </linearGradient>
      </defs>

      <ellipse cx="90" cy="176" rx="46" ry="8" fill="rgba(0,0,0,0.28)" />

      <g className={bodyAnim}>
        {/* 身体 */}
        <path
          d="M52 122 C52 106, 128 106, 128 122 L134 166 C134 172, 46 172, 46 166 Z"
          fill="url(#flintHoodie)"
          stroke="#475569"
          strokeWidth="2"
        />
        <circle cx="90" cy="142" r="9" fill="#38bdf8" opacity="0.22" />
        <path
          d="M90 135 L92 140 L97 140 L93 143 L94.5 148 L90 145 L85.5 148 L87 143 L83 140 L88 140 Z"
          fill="#38bdf8"
        />

        {/* 手臂动作：举手求审批 / 庆祝 / 打字 / 托腮思考 / 翻书 / 待机 */}
        {isApproval ? (
          <>
            <g className="pet-wave">
              <path d="M52 126 L28 90" stroke="#1e293b" strokeWidth="14" strokeLinecap="round" />
              <circle cx="27" cy="88" r="8" fill="#fde6d8" />
            </g>
            <path d="M128 126 L144 144" stroke="#1e293b" strokeWidth="14" strokeLinecap="round" />
            <circle cx="145" cy="145" r="7" fill="#fde6d8" />
          </>
        ) : isCelebrating ? (
          <>
            <g className="pet-wave">
              <path d="M52 124 L26 92" stroke="#1e293b" strokeWidth="14" strokeLinecap="round" />
              <circle cx="25" cy="90" r="8" fill="#fde6d8" />
            </g>
            <path d="M128 124 L154 92" stroke="#1e293b" strokeWidth="14" strokeLinecap="round" />
            <circle cx="155" cy="90" r="8" fill="#fde6d8" />
          </>
        ) : isWorking ? (
          <>
            <g className="pet-type-left">
              <path d="M52 126 L62 144" stroke="#1e293b" strokeWidth="12" strokeLinecap="round" />
              <circle cx="64" cy="146" r="6.5" fill="#fde6d8" />
            </g>
            <g className="pet-type-right">
              <path d="M128 126 L118 144" stroke="#1e293b" strokeWidth="12" strokeLinecap="round" />
              <circle cx="116" cy="146" r="6.5" fill="#fde6d8" />
            </g>
          </>
        ) : isThinking ? (
          <>
            <path d="M52 126 L40 146" stroke="#1e293b" strokeWidth="13" strokeLinecap="round" />
            <circle cx="39" cy="147" r="7" fill="#fde6d8" />
            <path d="M128 126 L116 105" stroke="#1e293b" strokeWidth="12" strokeLinecap="round" />
            <circle cx="114" cy="103" r="6.5" fill="#fde6d8" />
          </>
        ) : (
          <>
            <path d="M52 126 L38 146" stroke="#1e293b" strokeWidth="13" strokeLinecap="round" />
            <circle cx="37" cy="147" r="7" fill="#fde6d8" />
            <path d="M128 126 L142 146" stroke="#1e293b" strokeWidth="13" strokeLinecap="round" />
            <circle cx="143" cy="147" r="7" fill="#fde6d8" />
          </>
        )}

        {/* 头部 */}
        <g className={headAnim}>
          <circle cx="90" cy="70" r="48" fill="url(#flintHair)" />
          <g className="pet-ahoge">
            <path
              d="M90 22 C86 6, 106 4, 102 22"
              fill="none"
              stroke="#6366f1"
              strokeWidth="5"
              strokeLinecap="round"
            />
          </g>
          <path d="M50 42 L42 18 L66 30 Z" fill="#4f46e5" />
          <path d="M130 42 L138 18 L114 30 Z" fill="#4f46e5" />
          <path d="M50 38 L46 24 L61 31 Z" fill="#f472b6" opacity="0.7" />
          <path d="M130 38 L134 24 L119 31 Z" fill="#f472b6" opacity="0.7" />

          <ellipse cx="90" cy="76" rx="40" ry="36" fill="#fde6d8" />
          <path
            d="M48 64 C54 38, 126 38, 132 64 C120 54, 106 60, 96 52 C86 62, 72 54, 60 62 Z"
            fill="url(#flintHair)"
          />
          <ellipse cx="64" cy="86" rx="6" ry="3.2" fill="#fb7185" opacity="0.45" />
          <ellipse cx="116" cy="86" rx="6" ry="3.2" fill="#fb7185" opacity="0.45" />

          {/* 眼睛 */}
          {isSleeping ? (
            <>
              <path d="M64 76 Q71 82 78 76" fill="none" stroke="#1e293b" strokeWidth="3" strokeLinecap="round" />
              <path d="M102 76 Q109 82 116 76" fill="none" stroke="#1e293b" strokeWidth="3" strokeLinecap="round" />
            </>
          ) : isCelebrating ? (
            <>
              <path d="M64 78 Q71 69 78 78" fill="none" stroke="#1e293b" strokeWidth="3" strokeLinecap="round" />
              <path d="M102 78 Q109 69 116 78" fill="none" stroke="#1e293b" strokeWidth="3" strokeLinecap="round" />
            </>
          ) : isConfused ? (
            <>
              <path d="M64 72 L76 80 M76 72 L64 80" stroke="#1e293b" strokeWidth="2.8" strokeLinecap="round" />
              <path d="M104 72 L116 80 M116 72 L104 80" stroke="#1e293b" strokeWidth="2.8" strokeLinecap="round" />
              <path className="pet-bubble-float" d="M126 56 C130 56, 132 64, 128 68 C124 64, 124 56, 126 56 Z" fill="#38bdf8" />
            </>
          ) : (
            <g className="pet-blink">
              <ellipse cx="71" cy="76" rx="6.5" ry="8" fill="#1e293b" />
              <ellipse cx="109" cy="76" rx="6.5" ry="8" fill="#1e293b" />
              <g className={isReading ? 'pet-read-scan' : ''}>
                <circle cx="73" cy="73" r="2.4" fill="#ffffff" />
                <circle cx="111" cy="73" r="2.4" fill="#ffffff" />
                <circle cx="69" cy="79" r="1.2" fill="#38bdf8" />
                <circle cx="107" cy="79" r="1.2" fill="#38bdf8" />
              </g>
            </g>
          )}

          {/* 嘴巴 */}
          {isCelebrating ? (
            <path d="M83 90 Q90 99 97 90 Z" fill="#f43f5e" />
          ) : isTalking ? (
            <ellipse className="pet-talk-mouth" cx="90" cy="92" rx="4.5" ry="4" fill="#f43f5e" />
          ) : isThinking || isConfused ? (
            <circle cx="91" cy="92" r="3" fill="#be123c" opacity="0.7" />
          ) : (
            <path d="M84 91 Q90 96 96 91" fill="none" stroke="#be123c" strokeWidth="2.3" strokeLinecap="round" />
          )}
        </g>

        {/* 状态道具：翻书 / 笔记本电脑 / 思考气泡 / 睡眠 Zzz / 求审批 */}
        {isReading && (
          <g className="pet-read-scan" transform="translate(52, 132)">
            <rect x="0" y="4" width="36" height="26" rx="3" fill="#fef3c7" stroke="#d97706" strokeWidth="2" />
            <rect x="38" y="4" width="36" height="26" rx="3" fill="#fef3c7" stroke="#d97706" strokeWidth="2" />
            <line x1="8" y1="12" x2="28" y2="12" stroke="#92400e" strokeWidth="2" />
            <line x1="8" y1="18" x2="26" y2="18" stroke="#92400e" strokeWidth="2" />
            <line x1="46" y1="12" x2="66" y2="12" stroke="#92400e" strokeWidth="2" />
            <line x1="46" y1="18" x2="62" y2="18" stroke="#92400e" strokeWidth="2" />
          </g>
        )}
        {isWorking && (
          <g transform="translate(54, 140)">
            <rect x="4" y="0" width="64" height="30" rx="4" fill="#334155" stroke="#38bdf8" strokeWidth="2" />
            <circle cx="36" cy="15" r="4.5" fill="#38bdf8" opacity="0.85" />
          </g>
        )}
      </g>

      {isThinking && (
        <g className="pet-bubble-float">
          <circle cx="144" cy="46" r="4" fill="#e2e8f0" />
          <circle cx="154" cy="34" r="6" fill="#e2e8f0" />
          <circle cx="164" cy="20" r="9" fill="#f8fafc" />
        </g>
      )}
      {isSleeping && (
        <g className="pet-bubble-float">
          <text x="136" y="46" fontSize="14" fontWeight="bold" fill="#93c5fd">Z</text>
          <text x="148" y="32" fontSize="17" fontWeight="bold" fill="#bfdbfe">z</text>
          <text x="160" y="18" fontSize="13" fontWeight="bold" fill="#dbeafe">z</text>
        </g>
      )}
      {isApproval && (
        <g className="pet-bubble-float" transform="translate(14, 54)">
          <rect x="0" y="0" width="30" height="24" rx="6" fill="#f59e0b" />
          <text x="15" y="17" textAnchor="middle" fontSize="16" fontWeight="bold" fill="#ffffff">
            !
          </text>
        </g>
      )}
    </svg>
  );
}

export function DesktopPet() {
  const [pet, setPet] = useState<PetState>({
    state: 'idle',
    skin_id: 'flint-chibi',
    bubble_enabled: true,
    visible: true,
    updated_at: Date.now(),
  });
  const [menuOpen, setMenuOpen] = useState(false);
  const [docked, setDocked] = useState<'left' | 'right' | ''>('right');
  const [peeking, setPeeking] = useState(false);

  const dragRef = useRef<{
    active: boolean;
    moved: boolean;
    startX: number;
    startY: number;
    rafId: number | null;
    pendingDx: number;
    pendingDy: number;
  }>({
    active: false,
    moved: false,
    startX: 0,
    startY: 0,
    rafId: null,
    pendingDx: 0,
    pendingDy: 0,
  });
  const hideTimerRef = useRef<number | null>(null);

  useEffect(() => {
    void api
      .getPetState()
      .then((res) => {
        if (res?.state) setPet(res.state);
      })
      .catch(() => {});
    return onWailsEvent<PetState>('pet:state', (next) => {
      if (next && next.state) {
        setPet(next);
        if (next.state !== 'idle' && next.state !== 'sleeping') {
          setPeeking(false);
        }
      }
    });
  }, []);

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

    if (d.moved) {
      void api.nativeCall('pet.dragEnd').then((res) => {
        const nextDock = (res?.docked as 'left' | 'right' | '') || '';
        setDocked(nextDock);
        setPeeking(false);
        if (nextDock) {
          scheduleHalfHide(nextDock);
        }
      });
      return;
    }

    void api.nativeCall('window.showMain');
  };

  const handleDockSide = (side: 'left' | 'right') => {
    setMenuOpen(false);
    void api.nativeCall('pet.dock', { side }).then(() => {
      setDocked(side);
      setPeeking(false);
    });
  };

  const tiltClass =
    peeking && docked === 'left'
      ? 'rotate-12'
      : peeking && docked === 'right'
      ? '-rotate-12'
      : '';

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
          onClick={() => {
            void api.nativeCall('window.showMain');
          }}
          className="mb-1 max-w-[195px] cursor-pointer rounded-xl border border-white/15 bg-slate-900/90 px-2.5 py-1.5 text-center text-[11px] font-medium text-slate-100 shadow-lg backdrop-blur-md"
        >
          {pet.bubble}
        </div>
      )}

      {menuOpen && (
        <div className="absolute top-2 right-2 z-20 w-32 rounded-lg border border-white/15 bg-slate-900/95 p-1 text-[11px] text-slate-100 shadow-xl backdrop-blur-md">
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.nativeCall('window.showMain');
            }}
            className="block w-full rounded px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            打开主窗口
          </button>
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.nativeCall('window.quickbar');
            }}
            className="block w-full rounded px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            快速问答条
          </button>
          <button
            type="button"
            onClick={() => handleDockSide('left')}
            className="block w-full rounded px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            贴靠左边隐藏
          </button>
          <button
            type="button"
            onClick={() => handleDockSide('right')}
            className="block w-full rounded px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            贴靠右边隐藏
          </button>
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.updatePetConfig({ bubble_enabled: !pet.bubble_enabled });
            }}
            className="block w-full rounded px-2 py-1 text-left hover:bg-white/10 cursor-pointer"
          >
            {pet.bubble_enabled ? '关闭气泡提示' : '开启气泡提示'}
          </button>
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false);
              void api.togglePet();
            }}
            className="block w-full rounded px-2 py-1 text-left text-rose-300 hover:bg-white/10 cursor-pointer"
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
        className="cursor-grab active:cursor-grabbing transition-transform hover:scale-105"
      >
        <ChibiCharacter state={pet.state} tiltClass={tiltClass} />
      </div>

      {isActive && !peeking && (
        <div className="mt-0.5 flex items-center gap-1 rounded-full border border-white/10 bg-slate-900/80 px-2 py-0.5 text-[10px] font-medium text-slate-200 backdrop-blur-sm">
          <span
            className={`h-1.5 w-1.5 rounded-full ${
              pet.state === 'waiting_approval'
                ? 'bg-amber-400 animate-ping'
                : pet.state === 'confused'
                ? 'bg-rose-400'
                : pet.state === 'celebrating'
                ? 'bg-emerald-400'
                : 'bg-sky-400 animate-pulse'
            }`}
          />
          <span>{STATE_LABEL[pet.state] || pet.state}</span>
        </div>
      )}
    </div>
  );
}
