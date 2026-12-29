import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api, apiJSON } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import type { PetActionState, PetState } from '@/lib/types';
import { EmberOrb } from './EmberOrb';
import './pet.css';

/**
 * 桌面宠物「火焰精灵」：水滴形半透明火焰身体——轮廓噪声摇曳、内芯发光、
 * 上升火花、两个圆点眼睛（Canvas 2D 程序化绘制，见 EmberOrb.tsx）。
 * 10 个状态靠火焰形态 + 表情表达；状态名与后端 pet:state 事件保持一致。
 *
 * 皮肤取舍：火焰精灵（flint-flame）为默认形象；上一代余烬球（flint-ember）
 * 保留为可选皮肤，显式选它才渲染球体。旧火花团子（flint-spark）/ chibi
 * （flint-chibi）及未知 skin_id 一律回落火焰精灵，不破坏类型与配置兼容。
 *
 * 联动：点气泡/精灵调 POST /api/pet/open {session_id, kind} 唤起主窗口并跳对应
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
  notice_id?: string;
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
  const noticeId = typeof r.notice_id === 'string' ? r.notice_id : '';
  if (!sessionId && !noticeId && kind === 'chat') return null;
  return { session_id: sessionId, kind, notice_id: noticeId || undefined };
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
    skin_id: typeof r.skin_id === 'string' && r.skin_id ? r.skin_id : 'flint-flame',
    bubble_enabled: r.bubble_enabled !== false,
    visible: r.visible !== false,
    x: typeof r.x === 'number' ? r.x : undefined,
    y: typeof r.y === 'number' ? r.y : undefined,
    updated_at: typeof r.updated_at === 'number' ? r.updated_at : Date.now(),
  };
  return { pet, action };
}

/** 任务完成/失败类气泡判定：状态或 action.kind 任一命中即蹦/晃提醒（完成另爆一圈火花）。 */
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

export function DesktopPet() {
  const [pet, setPet] = useState<PetState>({
    state: 'idle',
    skin_id: 'flint-flame',
    bubble_enabled: true,
    visible: true,
    updated_at: Date.now(),
  });
  const [bubbleAction, setBubbleAction] = useState<PetBubbleAction | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [docked, setDocked] = useState<'left' | 'right' | ''>('right');
  const [peeking, setPeeking] = useState(false);
  const [transient, setTransient] = useState<TransientAnim>('');
  const [burstKey, setBurstKey] = useState(0);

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
    if (kind === 'celebrate') setBurstKey((v) => v + 1); // 完成提醒：爆一圈火花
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
  // 点击防抖：连点桌宠/气泡只发一次 pet/open，避免重复触发
  // app:navigate 重复建分析对话（后端 dedup_key 再兜底一层）。
  const lastOpenRef = useRef(0);
  const openPet = useCallback((action: PetBubbleAction | null) => {
    const now = Date.now();
    if (now - lastOpenRef.current < 1000) return;
    lastOpenRef.current = now;
    const payload = action ?? DEFAULT_ACTION;
    void apiJSON<{ ok?: boolean }>('/api/pet/open', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: payload.session_id, kind: payload.kind, notice_id: payload.notice_id || '' }),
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
      tiltRef.current.style.transform = `rotate(${tilt.toFixed(1)}deg) scale(1.06, 0.94)`;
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
      ? 'ember-peek-left'
      : docked === 'right'
      ? 'ember-peek-right'
      : 'ember-peek-none'
    : 'ember-peek-none';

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
          className="ember-bubble"
        >
          <span className="ember-bubble-dot" aria-hidden="true" />
          <span>{pet.bubble}</span>
        </div>
      )}

      {menuOpen && (
        <div className="absolute top-2 right-2 z-20 w-32 rounded-xl border border-white/10 bg-[#1f242d]/95 p-1 text-[11px] text-[#e6eaf0] shadow-xl backdrop-blur-md">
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
        className="ember-drag cursor-grab active:cursor-grabbing"
      >
        <div className={peekClass}>
          <div ref={tiltRef} className="ember-tilt">
            <div
              className={transient ? `ember-transient-${transient}` : undefined}
              onAnimationEnd={(e) => {
                if (e.animationName.startsWith('ember-transient')) setTransient('');
              }}
            >
              <EmberOrb state={pet.state} skinId={pet.skin_id} burstKey={burstKey} ariaLabel={`Flint ${pet.skin_id === 'flint-ember' ? '余烬球' : '火焰精灵'}（${STATE_LABEL[pet.state] || pet.state}）`} />
            </div>
          </div>
        </div>
      </div>

      {isActive && !peeking && (
        <div className="ember-status-pill">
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
