import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { RefObject } from 'react';
import { cn } from '@/lib/utils';

/**
 * 对话圆点导航（灵感 Antigravity）：对话区左侧一问一圆点。
 * - 用户消息为锚点（ChatPane 给其元素加 data-dotnav-anchor），当前问高亮放大，
 *   hover 出预览卡（摘要 + i/n + 时间），点击平滑定位并短暂高亮目标消息。
 * - 密度自适应：≤~30 问一问一圆点（14px 间距）；更多时压缩间距进刻度模式，
 *   hover 时 Dock 式放大镜展开附近圆点；拖拽 scrub 实时滚动定位 + 预览卡跟随。
 * - 状态编码：琥珀呼吸 = 该轮有审批/反问待处理，红 = 失败，灰 = 普通已完成；
 *   当前问靠放大 + 描边环区分（普通当前问琥珀填充）。
 * - 键盘 Alt+↑/↓ 跳上/下一问（输入框聚焦时不劫持）。
 * 性能：圆点绝对定位，hover/scrub 时直接写 DOM transform/opacity，不触发 React 重渲染
 * （仅预览卡序号变化时 setState）；scrub 用 pointer events + setPointerCapture。
 */

export type DotStatus = 'done' | 'pending' | 'failed' | 'streaming';

export interface DotQuestion {
  id: string;
  content: string;
  /** 提问时间（ms epoch）；用户消息本身无时间戳，由 ChatPane 用该轮 assistant 的 startedAt 填充 */
  at?: number;
  status: DotStatus;
}

const PITCH_MAX = 14; // 常规模式圆点间距
const DENSE_PITCH = 9; // 小于此间距进刻度（Dock 放大镜）模式
const TICK_PITCH = 6.5; // 小于此间距圆点变刻度短线
const RAIL_PAD = 14; // 轨道上下留白（命中区）

function fmtTime(at?: number): string {
  if (!at) return '';
  const d = new Date(at);
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  const today = new Date();
  const sameDay =
    d.getFullYear() === today.getFullYear() &&
    d.getMonth() === today.getMonth() &&
    d.getDate() === today.getDate();
  return sameDay ? `${hh}:${mm}` : `${d.getMonth() + 1}月${d.getDate()}日 ${hh}:${mm}`;
}

function summarize(content: string): string {
  const text = content.replace(/\s+/g, ' ').trim();
  return text || '（空提问）';
}

const STATUS_TAG: Partial<Record<DotStatus, { label: string; cls: string }>> = {
  pending: { label: '待处理 · 审批/反问', cls: 'bg-[var(--warning)]/12 text-[var(--warning)]' },
  failed: { label: '本轮失败', cls: 'bg-[color-mix(in_srgb,var(--danger)_14%,transparent)] text-[var(--danger)]' },
  streaming: { label: '生成中', cls: 'bg-[var(--bg-elevated)] text-[var(--text-secondary)]' },
};

export function DotNav({
  questions,
  scrollRef,
  onNavigate,
}: {
  questions: DotQuestion[];
  scrollRef: RefObject<HTMLDivElement | null>;
  /** 用户主动定位时回调（ChatPane 据此关闭自动滚底） */
  onNavigate?: () => void;
}) {
  const n = questions.length;
  const rootRef = useRef<HTMLDivElement | null>(null);
  const railRef = useRef<HTMLDivElement | null>(null);
  const dotRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const [containerH, setContainerH] = useState(0);
  const [paneW, setPaneW] = useState(0);
  const [current, setCurrent] = useState(() => Math.max(0, n - 1));
  const [hover, setHover] = useState<number | null>(null);
  const [scrubbing, setScrubbing] = useState(false);

  const currentRef = useRef(current);
  currentRef.current = current;
  const questionsRef = useRef(questions);
  questionsRef.current = questions;
  const hoverFloatRef = useRef<number | null>(null);
  const dragRef = useRef<{ pointerId: number; startY: number; moved: boolean } | null>(null);
  const scrubRafRef = useRef(0);
  const flashTimerRef = useRef(0);

  // 轨道高度随对话区高度自适应：间距 = min(14, 可用高/(n-1))
  // 注意首挂时 entries 可能未加载（n<3 不渲染 root），visible 变化时需重新挂 RO。
  // 对话区太窄（右栏打开/窗口小）时圆点会压到消息气泡上，直接隐藏，
  // 键盘 Alt+↑/↓ 跳问不受影响。
  const visible = n >= 3 && paneW >= 860;
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setPaneW(el.clientWidth));
    ro.observe(el);
    setPaneW(el.clientWidth);
    return () => ro.disconnect();
  }, [scrollRef]);
  useEffect(() => {
    const el = rootRef.current;
    if (!el || !visible) return;
    const ro = new ResizeObserver(() => setContainerH(el.clientHeight));
    ro.observe(el);
    setContainerH(el.clientHeight);
    return () => ro.disconnect();
  }, [visible]);

  const { pitch, railH, dense, tick } = useMemo(() => {
    const maxRail = Math.max(48, containerH - 128);
    const h = n > 1 ? Math.min((n - 1) * PITCH_MAX, maxRail) : 0;
    const p = n > 1 ? h / (n - 1) : PITCH_MAX;
    return { pitch: p, railH: h, dense: p < DENSE_PITCH, tick: p < TICK_PITCH };
  }, [n, containerH]);
  const pitchRef = useRef(pitch);
  pitchRef.current = pitch;
  const denseRef = useRef(dense);
  denseRef.current = dense;

  const anchors = useCallback((): HTMLElement[] => {
    const root = scrollRef.current;
    if (!root) return [];
    return Array.from(root.querySelectorAll<HTMLElement>('[data-dotnav-anchor]'));
  }, [scrollRef]);

  /** 直接写 DOM transform/opacity：Dock 放大 + 邻居让位（translateY 展开），无布局抖动 */
  const applyTransforms = useCallback(() => {
    const h = hoverFloatRef.current;
    const p = pitchRef.current;
    const isDense = denseRef.current;
    const cur = currentRef.current;
    const amp = isDense ? 1.45 : 0.85;
    const sigma = isDense ? 2.4 : 1.5;
    for (let i = 0; i < dotRefs.current.length; i++) {
      const el = dotRefs.current[i];
      if (!el) continue;
      let scale = i === cur ? 1.2 : 1;
      let spread = 0;
      // 无 hover 时普通已完成圆点半透明退后，状态色/当前问保持醒目
      let opacity =
        i === cur || questionsRef.current[i]?.status !== 'done' ? 1 : 0.35;
      if (h != null) {
        const d = i - h;
        const g = Math.exp(-((d / sigma) ** 2));
        scale += amp * g;
        spread =
          Math.sign(d) *
          (isDense ? Math.min(11, p * 2.4) : 2.5) *
          Math.exp(-Math.abs(d) / 2.6);
        opacity = 0.45 + 0.55 * Math.exp(-((d / 2.2) ** 2));
        if (i === cur) opacity = Math.max(opacity, 0.9);
      }
      el.style.transform = `translate(-50%, ${i * p + spread}px) translateY(-50%) scale(${scale.toFixed(3)})`;
      el.style.opacity = opacity.toFixed(3);
    }
  }, []);

  // current / 密度变化后按当前 hover 浮点位置重刷变换
  useEffect(() => {
    applyTransforms();
  }, [applyTransforms, current, pitch, n, questions]);

  const flash = useCallback(
    (idx: number, delayMs: number) => {
      window.clearTimeout(flashTimerRef.current);
      flashTimerRef.current = window.setTimeout(() => {
        const el = anchors()[idx];
        if (!el) return;
        el.classList.remove('fw-dotnav-flash');
        // 强制 reflow 以重启动画
        void el.offsetWidth;
        el.classList.add('fw-dotnav-flash');
        window.setTimeout(() => el.classList.remove('fw-dotnav-flash'), 1500);
      }, delayMs);
    },
    [anchors]
  );

  const navigate = useCallback(
    (idx: number, smooth: boolean) => {
      const el = anchors()[idx];
      if (!el) return;
      onNavigate?.();
      setCurrent(idx);
      const reduceMotion = document.documentElement.dataset.reduceMotion === '1';
      el.scrollIntoView({
        behavior: smooth && !reduceMotion ? 'smooth' : 'auto',
        block: 'start',
      });
      flash(idx, smooth && !reduceMotion ? 280 : 0);
    },
    [anchors, flash, onNavigate]
  );

  /** scrub 实时定位：直接设 scrollTop（rAF 节流），预览卡同步显示目标提问 */
  const scrubTo = useCallback(
    (idx: number) => {
      cancelAnimationFrame(scrubRafRef.current);
      scrubRafRef.current = requestAnimationFrame(() => {
        const root = scrollRef.current;
        const el = anchors()[idx];
        if (!root || !el) return;
        onNavigate?.();
        const top =
          el.getBoundingClientRect().top - root.getBoundingClientRect().top + root.scrollTop - 20;
        root.scrollTop = Math.max(0, top);
      });
    },
    [anchors, onNavigate, scrollRef]
  );

  // IntersectionObserver 跟踪当前位置：滚动容器为 root，锚点穿过上部 1/3 参考带时
  // 重算「最后一个已越过参考带的提问」为当前问（长回答内无锚点穿越时保持不变）。
  const idsSig = questions.map((q) => q.id).join('|');
  useEffect(() => {
    const root = scrollRef.current;
    if (!root || n < 3) return;
    const recompute = () => {
      const els = anchors();
      if (els.length === 0) return;
      const bandY = root.getBoundingClientRect().top + root.clientHeight * 0.32;
      let idx = 0;
      for (let i = 0; i < els.length; i++) {
        if (els[i].getBoundingClientRect().top <= bandY) idx = i;
        else break;
      }
      setCurrent((prev) => (prev === idx ? prev : idx));
    };
    const io = new IntersectionObserver(recompute, {
      root,
      rootMargin: '-32% 0px -60% 0px',
      threshold: 0,
    });
    anchors().forEach((el) => io.observe(el));
    recompute();
    return () => io.disconnect();
    // idsSig 变化 = 提问集合变化，需重新观察锚点
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [idsSig, n, anchors, scrollRef]);

  // 键盘 Alt+↑/↓ 跳上/下一问（现有快捷键 Ctrl/Cmd+K/B/,/Shift+P、Alt+Space、Alt+Shift+V 均不冲突；
  // 输入框/文本域/可编辑区聚焦时不劫持，保留 Alt+方向键的词间移动等原生行为）
  useEffect(() => {
    if (n < 3) return;
    const onKey = (e: KeyboardEvent) => {
      if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.isComposing) return;
      if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
      const t = e.target as HTMLElement | null;
      if (
        t &&
        (t.tagName === 'INPUT' ||
          t.tagName === 'TEXTAREA' ||
          t.tagName === 'SELECT' ||
          t.isContentEditable)
      ) {
        return;
      }
      e.preventDefault();
      const next =
        e.key === 'ArrowUp'
          ? Math.max(0, currentRef.current - 1)
          : Math.min(n - 1, currentRef.current + 1);
      if (next !== currentRef.current) navigate(next, true);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [n, navigate]);

  if (!visible) return null;

  const idxFromClientY = (clientY: number): { idx: number; float: number } => {
    const rail = railRef.current;
    if (!rail) return { idx: 0, float: 0 };
    const rect = rail.getBoundingClientRect();
    const y = clientY - rect.top - RAIL_PAD;
    const float = pitch > 0 ? y / pitch : 0;
    const clamped = Math.max(0, Math.min(n - 1, float));
    return { idx: Math.round(clamped), float: clamped };
  };

  const onPointerMove = (e: React.PointerEvent) => {
    const { idx, float } = idxFromClientY(e.clientY);
    hoverFloatRef.current = float;
    applyTransforms();
    setHover((prev) => (prev === idx ? prev : idx));
    const drag = dragRef.current;
    if (drag && e.pointerId === drag.pointerId) {
      if (!drag.moved && Math.abs(e.clientY - drag.startY) > 4) {
        drag.moved = true;
        setScrubbing(true);
      }
      if (drag.moved) {
        setCurrent(idx);
        scrubTo(idx);
      }
    }
  };

  const onPointerDown = (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    railRef.current?.setPointerCapture(e.pointerId);
    dragRef.current = { pointerId: e.pointerId, startY: e.clientY, moved: false };
    const { idx, float } = idxFromClientY(e.clientY);
    hoverFloatRef.current = float;
    applyTransforms();
    setHover(idx);
  };

  const onPointerUp = (e: React.PointerEvent) => {
    const drag = dragRef.current;
    if (!drag || e.pointerId !== drag.pointerId) return;
    const { idx } = idxFromClientY(e.clientY);
    dragRef.current = null;
    setScrubbing(false);
    if (drag.moved) {
      // scrub 松手：已实时定位，补一次目标高亮
      setCurrent(idx);
      flash(idx, 0);
    } else {
      // 单击：平滑滚动定位
      navigate(idx, true);
    }
  };

  const onPointerLeave = () => {
    if (dragRef.current) return; // scrub 中已 capture，不清 hover
    hoverFloatRef.current = null;
    applyTransforms();
    setHover(null);
  };

  const previewIdx = hover;
  const preview = previewIdx != null ? questions[previewIdx] : null;
  const railTop = containerH > 0 ? (containerH - railH) / 2 : 0;
  const previewTop =
    previewIdx != null
      ? Math.max(64, Math.min(Math.max(64, containerH - 64), railTop + previewIdx * pitch))
      : 0;
  const tag = preview ? STATUS_TAG[preview.status] : undefined;

  return (
    <div
      ref={rootRef}
      className="pointer-events-none absolute inset-y-0 z-20 w-7"
      style={{ left: 'max(2px, calc(50% - 414px))' }}
    >
      <nav
        ref={railRef}
        aria-label="对话导航（Alt+↑/↓ 跳转提问）"
        className={cn(
          'pointer-events-auto absolute left-0 w-full touch-none select-none',
          scrubbing ? 'cursor-grabbing' : 'cursor-pointer'
        )}
        style={{
          top: `calc(50% - ${railH / 2 + RAIL_PAD}px)`,
          height: railH + RAIL_PAD * 2,
        }}
        onPointerMove={onPointerMove}
        onPointerDown={onPointerDown}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        onPointerLeave={onPointerLeave}
      >
        {/* 中性细线轨道，两端渐隐 */}
        <div
          aria-hidden
          className="absolute left-1/2 w-px -translate-x-1/2 opacity-50 bg-[linear-gradient(to_bottom,transparent,var(--border-strong)_12%,var(--border-strong)_88%,transparent)]"
          style={{ top: RAIL_PAD, height: railH }}
        />
        {questions.map((q, i) => {
          const isCurrent = i === current;
          return (
            <button
              key={q.id}
              ref={(el) => {
                dotRefs.current[i] = el;
              }}
              type="button"
              tabIndex={isCurrent ? 0 : -1}
              aria-label={`第 ${i + 1} / ${n} 问：${summarize(q.content)}`}
              aria-current={isCurrent ? 'true' : undefined}
              onFocus={() => {
                hoverFloatRef.current = i;
                applyTransforms();
                setHover(i);
              }}
              onBlur={() => {
                hoverFloatRef.current = null;
                applyTransforms();
                setHover(null);
              }}
              onClick={() => navigate(i, true)}
              className={cn(
                'pointer-events-none absolute left-1/2 top-0 rounded-full will-change-transform',
                tick ? 'h-[2.5px] w-[8px]' : 'h-[6px] w-[6px]',
                q.status === 'failed'
                  ? 'bg-[var(--danger)]'
                  : q.status === 'pending'
                    ? 'fw-dotnav-pending bg-[var(--warning)]'
                    : isCurrent
                      ? 'bg-[var(--accent)]'
                      : 'bg-[var(--text-muted)]',
                // 当前问：雾蓝描边环 + 光晕，与状态色（琥珀待处理/红失败）可区分
                isCurrent &&
                  'shadow-[0_0_0_1.5px_var(--bg-base),0_0_0_2.5px_color-mix(in_srgb,var(--accent)_60%,transparent)]'
              )}
              style={{
                top: RAIL_PAD,
                transform: `translate(-50%, ${i * pitch}px) translateY(-50%) scale(${isCurrent ? 1.2 : 1})`,
              }}
            />
          );
        })}
      </nav>

      {/* hover / scrub 预览卡 */}
      {preview && previewIdx != null && (
        <div
          aria-hidden
          className="fw-popover-anim pointer-events-none absolute left-[calc(100%+8px)] w-[248px] -translate-y-1/2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-2.5 shadow-[var(--shadow-card)] backdrop-blur-xl"
          style={{ top: previewTop }}
        >
          <div className="flex items-center gap-2 text-[10.5px] text-[var(--text-muted)]">
            <span className="font-mono tabular-nums">
              第 {previewIdx + 1} / {n} 问
            </span>
            {fmtTime(preview.at) && <span className="font-mono tabular-nums">{fmtTime(preview.at)}</span>}
            {tag && (
              <span className={cn('ml-auto rounded-full px-1.5 py-px text-[10px] font-medium', tag.cls)}>
                {tag.label}
              </span>
            )}
          </div>
          <p className="mt-1 line-clamp-3 text-[12.5px] leading-snug text-[var(--text-primary)]">
            {summarize(preview.content)}
          </p>
          {dense && (
            <div className="mt-1.5 text-[10px] text-[var(--text-muted)]">
              {scrubbing ? '松手停在此问' : '拖拽轨道可快速定位 · Alt+↑/↓ 跳问'}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
