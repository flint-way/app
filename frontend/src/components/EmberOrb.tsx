import { useEffect, useRef } from 'react';
import type { PetActionState } from '@/lib/types';

/**
 * 桌面宠物形象（Canvas 2D 程序化绘制，零模型/图片依赖）：
 *
 * - 默认皮肤「火焰精灵」（flint-flame）：水滴形半透明火焰身体，轮廓由
 *   参数化曲线 + 噪声扰动生成（边缘不规则摇曳、两侧小火舌），内芯低位
 *   发光，上升火花粒子，两个圆点眼睛。10 个状态靠火焰形态 + 表情区分：
 *   思考拉长摇曳、工作火花上升、等审批窜高 + 叹号徽标、完成爆火花 +
 *   笑眼、睡觉变小变暗闭眼飘 Zzz、困惑倾斜歪眼、说话嘴部开合、
 *   倾听扩散波纹、阅读眼珠左右扫。
 * - 可选皮肤「余烬球」（flint-ember）：上一代琥珀球体形象，保留可选；
 *   未知/旧 skin_id 一律回落火焰精灵（见 resolveSkin）。
 *
 * 状态名与后端 pet:state 事件一一对应（见 handlers_pet.go），接口不变。
 *
 * 实现选型 Canvas 2D（而非 WebGL shader）：画布仅 ~176px，参数化轮廓 +
 * 渐变 + 少量粒子 CPU 占用可忽略；透明无边框 Wails WebView 里 WebGL
 * 上下文丢失/驱动差异是真实风险，Canvas 2D 在 Windows WebView2 /
 * macOS WKWebView 行为一致，无降级分支。身体填充用普通合成 + 足够饱和度
 * 与不透明度（不用 lighter 叠亮），保证浅色壁纸上不发白消失。
 *
 * 性能策略（桌面常驻）：
 * - rAF 节流分档帧率：sleeping 10fps / idle 15fps / 活跃态 30fps；
 *   状态切换过渡、点击/悬停交互时短暂提升到 60fps，之后自动回落；
 * - 页面不可见（document.hidden）直接停 rAF，可见时恢复；
 * - DPR 上限 2；噪声纹理只生成一次；粒子池有上限；
 * - prefers-reduced-motion 时只绘制静态一帧，状态变化时重绘。
 *
 * 状态切换不跳变：每帧把当前参数（火焰高度/倾斜/眼睑/嘴/色温…）以指数
 * 平滑逼近目标状态参数，流动相位连续累积。
 */

export type PetSkinKind = 'flame' | 'ember';

/** skin_id -> 绘制路径。仅显式 flint-ember 用余烬球，其余（含旧皮肤）火焰精灵。 */
export function resolveSkin(skinId?: string | null): PetSkinKind {
  return skinId === 'flint-ember' ? 'ember' : 'flame';
}

interface PetParams {
  glow: number; // 光晕强度 0..~1.1
  core: number; // 内芯亮度
  flame: number; // 余烬球头顶火苗高度（相对半径）；火焰精灵用作尖端活跃度
  height: number; // 火焰身体高度倍率（思考/等审批拉长，睡觉压扁）
  lean: number; // 倾斜（弧度，正 = 向右歪）
  flow: number; // 火焰流动速度
  red: number; // 色温偏移 0=琥珀 1=暗红
  scale: number; // 整体缩放
  bobAmp: number; // 悬浮浮动幅度 px
  bobHz: number; // 浮动频率
  breathAmp: number; // 呼吸明暗幅度
  breathHz: number; // 呼吸频率
  pulseAmp: number; // 明暗脉动幅度（talking/waiting）
  pulseHz: number; // 脉动频率
  flicker: number; // 轮廓不规则抖动幅度
  particleRate: number; // 火花粒子生成速率（个/秒）
  ripple: number; // 光晕扩散波纹 0..1（listening）
  scan: number; // 阅读扫视 0..1（reading，眼珠/光点左右扫）
  badge: number; // 感叹徽标 0..1（waiting_approval）
  eyeOpen: number; // 眼睑开合 0=闭眼 ~1.15=瞪大
  eyeHappy: number; // 笑眼（^ ^）0..1（celebrating）
  gazeX: number; // 视线偏移 -1..1
  gazeY: number; // 视线偏移 -1(上)..1(下)
  brow: number; // 眉毛：正=认真下压，负=困惑不对称
  mouth: number; // 嘴部表现量 0..1（形状由状态决定）
  fps: number; // 该状态的稳态帧率上限
}

const STATE_PARAMS: Record<PetActionState, PetParams> = {
  // 微呼吸浮动，尖端轻轻摇曳，偶尔飘一颗火花，偶尔眨眼
  idle: {
    glow: 0.55, core: 0.9, flame: 0.44, height: 1, lean: 0, flow: 0.35, red: 0, scale: 1,
    bobAmp: 3, bobHz: 0.22, breathAmp: 0.06, breathHz: 0.26, pulseAmp: 0, pulseHz: 1,
    flicker: 0.05, particleRate: 0.8, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 1, eyeHappy: 0, gazeX: 0, gazeY: 0, brow: 0, mouth: 0.25, fps: 15,
  },
  // 变小变暗压扁，闭眼，缓慢深呼吸，飘 Zzz
  sleeping: {
    glow: 0.22, core: 0.42, flame: 0.1, height: 0.74, lean: 0.05, flow: 0.08, red: 0.12, scale: 0.9,
    bobAmp: 1.2, bobHz: 0.12, breathAmp: 0.16, breathHz: 0.14, pulseAmp: 0, pulseHz: 1,
    flicker: 0.02, particleRate: 0, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 0, eyeHappy: 0, gazeX: 0, gazeY: 0.2, brow: 0, mouth: 0.3, fps: 10,
  },
  // 身体微伸长朝向声源，光晕一圈圈扩散波纹
  listening: {
    glow: 0.8, core: 0.95, flame: 0.42, height: 1.04, lean: 0.06, flow: 0.5, red: 0, scale: 1.01,
    bobAmp: 2, bobHz: 0.3, breathAmp: 0.05, breathHz: 0.4, pulseAmp: 0.06, pulseHz: 0.9,
    flicker: 0.05, particleRate: 1, ripple: 1, scan: 0, badge: 0,
    eyeOpen: 1.05, eyeHappy: 0, gazeX: 0.15, gazeY: -0.3, brow: 0, mouth: 0.2, fps: 30,
  },
  // 火焰拉长左右摇曳，火纹加速上流，眼珠上瞟
  thinking: {
    glow: 0.72, core: 1, flame: 0.88, height: 1.16, lean: 0, flow: 1.2, red: 0, scale: 1,
    bobAmp: 2.4, bobHz: 0.35, breathAmp: 0.04, breathHz: 0.5, pulseAmp: 0, pulseHz: 1,
    flicker: 0.1, particleRate: 1.6, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 0.92, eyeHappy: 0, gazeX: 0.45, gazeY: -0.55, brow: 0.3, mouth: 0.35, fps: 30,
  },
  // 身体微收，眼珠左右扫视
  reading: {
    glow: 0.6, core: 0.9, flame: 0.3, height: 0.97, lean: -0.02, flow: 0.4, red: 0, scale: 1,
    bobAmp: 1.6, bobHz: 0.25, breathAmp: 0.05, breathHz: 0.35, pulseAmp: 0, pulseHz: 1,
    flicker: 0.04, particleRate: 0.5, ripple: 0, scan: 1, badge: 0,
    eyeOpen: 0.95, eyeHappy: 0, gazeX: 0, gazeY: 0.35, brow: 0.1, mouth: 0.15, fps: 30,
  },
  // 内芯高亮，火花持续上升，认真眉 + 抿嘴
  working: {
    glow: 0.98, core: 1.18, flame: 0.56, height: 0.99, lean: 0, flow: 1.1, red: 0, scale: 1.02,
    bobAmp: 1.6, bobHz: 0.7, breathAmp: 0.03, breathHz: 0.8, pulseAmp: 0.05, pulseHz: 1.6,
    flicker: 0.09, particleRate: 15, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 0.9, eyeHappy: 0, gazeX: 0, gazeY: 0.15, brow: 0.8, mouth: 0.5, fps: 30,
  },
  // 嘴部随语流开合，身体明暗脉动
  talking: {
    glow: 0.78, core: 1.02, flame: 0.46, height: 1.03, lean: 0.03, flow: 0.65, red: 0, scale: 1.01,
    bobAmp: 2.2, bobHz: 0.45, breathAmp: 0.03, breathHz: 0.6, pulseAmp: 0.16, pulseHz: 2.6,
    flicker: 0.07, particleRate: 1.8, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 1, eyeHappy: 0, gazeX: 0, gazeY: 0, brow: 0, mouth: 1, fps: 30,
  },
  // 火焰窜高 + 瞪大眼看向叹号徽标 + 小圆嘴
  waiting_approval: {
    glow: 1.05, core: 1.12, flame: 1.08, height: 1.24, lean: 0, flow: 0.9, red: 0, scale: 1.03,
    bobAmp: 2.6, bobHz: 0.9, breathAmp: 0.02, breathHz: 0.9, pulseAmp: 0.22, pulseHz: 1.5,
    flicker: 0.12, particleRate: 3.5, ripple: 0, scan: 0, badge: 1,
    eyeOpen: 1.15, eyeHappy: 0, gazeX: 0.4, gazeY: -0.6, brow: 0.35, mouth: 0.55, fps: 30,
  },
  // 爆一圈火花（进入状态时触发）+ 笑眼张嘴 + 上下蹦
  celebrating: {
    glow: 1.12, core: 1.22, flame: 0.72, height: 1.1, lean: 0, flow: 1.1, red: 0, scale: 1.04,
    bobAmp: 5, bobHz: 1.1, breathAmp: 0.02, breathHz: 1, pulseAmp: 0.1, pulseHz: 2.2,
    flicker: 0.1, particleRate: 16, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 1, eyeHappy: 1, gazeX: 0, gazeY: -0.1, brow: 0, mouth: 1, fps: 30,
  },
  // 身体倾斜，色温转暗红，歪眼波浪嘴，明暗不稳
  confused: {
    glow: 0.45, core: 0.6, flame: 0.58, height: 0.92, lean: 0.5, flow: 0.35, red: 0.55, scale: 0.97,
    bobAmp: 1.4, bobHz: 0.4, breathAmp: 0.06, breathHz: 0.5, pulseAmp: 0.08, pulseHz: 1.1,
    flicker: 0.2, particleRate: 0.8, ripple: 0, scan: 0, badge: 0,
    eyeOpen: 0.85, eyeHappy: 0, gazeX: -0.4, gazeY: -0.2, brow: -0.6, mouth: 0.7, fps: 30,
  },
};

type RGB = [number, number, number];
const PALETTE: Record<'core' | 'mid' | 'edge' | 'halo' | 'spark', [RGB, RGB]> = {
  core: [[255, 243, 199], [254, 202, 170]],
  mid: [[245, 158, 11], [153, 27, 27]],
  edge: [[154, 52, 18], [69, 10, 10]],
  halo: [[245, 158, 11], [153, 27, 27]],
  spark: [[253, 224, 71], [248, 113, 113]],
};

function mix(a: RGB, b: RGB, t: number): RGB {
  return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];
}
function rgba(c: RGB, alpha: number): string {
  return `rgba(${c[0] | 0},${c[1] | 0},${c[2] | 0},${Math.max(0, Math.min(1, alpha))})`;
}
const clamp01 = (v: number) => Math.max(0, Math.min(1, v));

/** 预渲染一张 fbm 值噪声纹理（灰度），作体内火纹；只生成一次。 */
function makeNoiseTexture(): HTMLCanvasElement {
  const size = 256;
  const c = document.createElement('canvas');
  c.width = size;
  c.height = size;
  const ctx = c.getContext('2d')!;
  ctx.fillStyle = '#808080';
  ctx.fillRect(0, 0, size, size);
  // 多倍频随机小图放大叠加 = 平滑的云状噪声；wrap 绘制避免接缝
  let seed = 1234567;
  const rand = () => {
    seed = (seed * 1103515245 + 12345) & 0x7fffffff;
    return seed / 0x7fffffff;
  };
  for (const cells of [4, 8, 16, 32]) {
    const small = document.createElement('canvas');
    small.width = cells;
    small.height = cells;
    const sctx = small.getContext('2d')!;
    const img = sctx.createImageData(cells, cells);
    for (let i = 0; i < img.data.length; i += 4) {
      const v = 40 + rand() * 190;
      img.data[i] = img.data[i + 1] = img.data[i + 2] = v;
      img.data[i + 3] = 255;
    }
    sctx.putImageData(img, 0, 0);
    ctx.globalAlpha = cells === 4 ? 0.55 : 0.32;
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = 'high';
    for (const dx of [-size, 0, size]) {
      for (const dy of [-size, 0, size]) {
        ctx.drawImage(small, dx, dy, size, size);
      }
    }
  }
  ctx.globalAlpha = 1;
  return c;
}

let noiseTexture: HTMLCanvasElement | null = null;

interface Particle {
  x: number;
  y: number;
  vx: number;
  vy: number;
  life: number;
  maxLife: number;
  size: number;
}

const MAX_PARTICLES = 90;

interface EmberOrbProps {
  state: PetActionState;
  /** 皮肤 id（flint-flame 默认 / flint-ember 可选）；未知值回落火焰精灵。 */
  skinId?: string;
  /** 自增触发一圈火花爆发（任务完成提醒等一次性事件）。 */
  burstKey?: number;
  /** CSS 像素边长（正方形画布）。 */
  size?: number;
  ariaLabel?: string;
}

export function EmberOrb({ state, skinId, burstKey = 0, size = 176, ariaLabel }: EmberOrbProps) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const stateRef = useRef(state);
  const skinRef = useRef<PetSkinKind>(resolveSkin(skinId));
  const burstKeyRef = useRef(burstKey);
  const boostUntilRef = useRef(0);
  const wakeRef = useRef<((kind?: string) => void) | null>(null);

  useEffect(() => {
    const prev = stateRef.current;
    stateRef.current = state;
    if (state !== prev) {
      // 过渡期提帧，保证参数平滑逼近不卡顿
      boostUntilRef.current = performance.now() + 900;
      wakeRef.current?.();
    }
  }, [state]);

  useEffect(() => {
    const next = resolveSkin(skinId);
    if (next !== skinRef.current) {
      skinRef.current = next;
      boostUntilRef.current = performance.now() + 700;
      wakeRef.current?.();
    }
  }, [skinId]);

  useEffect(() => {
    if (burstKey !== burstKeyRef.current) {
      burstKeyRef.current = burstKey;
      boostUntilRef.current = performance.now() + 1000;
      wakeRef.current?.('burst');
    }
  }, [burstKey]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    if (!noiseTexture) noiseTexture = makeNoiseTexture();
    const noise = noiseTexture;

    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    canvas.width = Math.round(size * dpr);
    canvas.height = Math.round(size * dpr);

    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

    // 当前参数（平滑逼近目标）；初始直接取当前状态，避免打开时从 idle 渐变
    const cur: PetParams = { ...STATE_PARAMS[stateRef.current] };
    const particles: Particle[] = [];
    let spawnAcc = 0;
    let flowPhase = Math.random() * 10;
    let rafId: number | null = null;
    let lastDraw = 0;
    let lastT = performance.now();
    let tAcc = Math.random() * 20; // 累积动画时钟，暂停/节流不跳相位
    let pendingBurst = stateRef.current === 'celebrating';
    let prevState = stateRef.current;
    let destroyed = false;

    const R = size * 0.262; // 基准半径（CSS px）
    const cx = size / 2;
    const cyBase = size * 0.545;

    function burst(strength = 1) {
      const n = Math.round(34 * strength);
      for (let i = 0; i < n && particles.length < MAX_PARTICLES; i++) {
        const ang = (i / n) * Math.PI * 2 + Math.random() * 0.35;
        const sp = (55 + Math.random() * 85) * strength;
        particles.push({
          x: cx + Math.cos(ang) * R * 0.55,
          y: cyBase + Math.sin(ang) * R * 0.55,
          vx: Math.cos(ang) * sp,
          vy: Math.sin(ang) * sp - 26,
          life: 0,
          maxLife: 0.75 + Math.random() * 0.8,
          size: 1.1 + Math.random() * 1.9,
        });
      }
    }

    interface Frame {
      t: number;
      dt: number;
      cy: number;
      bob: number;
      breath: number;
      pulse: number;
      brightness: number;
      lean: number;
      coreC: RGB;
      midC: RGB;
      edgeC: RGB;
      haloC: RGB;
      sparkC: RGB;
    }

    /** 光晕 + 倾听波纹 + 地面光晕投影（两皮肤共用）。 */
    function drawAmbience(f: Frame) {
      const r = R * cur.scale;
      const haloR = Math.min(r * (2 + cur.glow * 0.5) * (1 + (f.pulse - 1) * 0.5), size * 0.495);
      const halo = ctx!.createRadialGradient(cx, f.cy, r * 0.4, cx, f.cy, haloR);
      halo.addColorStop(0, rgba(f.haloC, 0.26 * cur.glow * f.breath));
      halo.addColorStop(0.55, rgba(f.haloC, 0.12 * cur.glow));
      halo.addColorStop(1, rgba(f.haloC, 0));
      ctx!.fillStyle = halo;
      ctx!.fillRect(cx - haloR, f.cy - haloR, haloR * 2, haloR * 2);

      if (cur.ripple > 0.02) {
        for (let i = 0; i < 3; i++) {
          const phase = (f.t * 0.55 + i / 3) % 1;
          const rr = r * (1.15 + phase * 1.1);
          ctx!.beginPath();
          ctx!.arc(cx, f.cy, rr, 0, Math.PI * 2);
          ctx!.strokeStyle = rgba(f.haloC, (1 - phase) * 0.4 * cur.ripple);
          ctx!.lineWidth = 1.6;
          ctx!.stroke();
        }
      }

      // 地面光晕投影（悬浮感：随浮动反向缩放）
      const groundY = cyBase + R * 1.5;
      const groundScale = 1 - f.bob / (R * 2.4);
      ctx!.save();
      ctx!.translate(cx, groundY);
      ctx!.scale(groundScale, groundScale * 0.24);
      const ground = ctx!.createRadialGradient(0, 0, 0, 0, 0, r * 1.3);
      ground.addColorStop(0, rgba(f.haloC, 0.19 * cur.glow * f.breath));
      ground.addColorStop(1, rgba(f.haloC, 0));
      ctx!.fillStyle = ground;
      ctx!.beginPath();
      ctx!.arc(0, 0, r * 1.3, 0, Math.PI * 2);
      ctx!.fill();
      ctx!.restore();
    }

    // ---------------- 火焰精灵（默认皮肤） ----------------

    interface Outline {
      left: [number, number][];
      right: [number, number][];
      centerXAt: (v: number) => number;
      baseY: number;
      h: number;
      w: number;
    }

    /**
     * 水滴形火焰轮廓：v=0 底部收尖微卷，v≈0.37 最宽，v=1 尖端。
     * 半宽 = sin(π·v^0.68)^0.72 的水滴剖面，叠加：
     * - 中心线弯曲（尖端随 lean/摇曳弯得最多，底部反向微卷）；
     * - 两侧小火舌（高斯凸起，左右相位不同、随时间涨落）；
     * - 噪声扰动（双频正弦沿 v 上行，模拟边缘不规则摇曳）。
     */
    function flameOutline(
      f: Frame,
      baseY: number,
      w: number,
      h: number,
      bend: number,
      noiseAmp: number
    ): Outline {
      const centerXAt = (v: number) =>
        cx +
        bend * Math.pow(v, 2) -
        bend * 0.16 * Math.pow(1 - v, 3) -
        w * 0.17 * Math.pow(v, 3.2) + // 尖端常驻左勾（概念图标志性弯钩）
        w * 0.05 * Math.pow(1 - v, 3) + // 底部小尖反向微卷
        Math.sin(v * 3.2 - flowPhase * 2.2) * w * 0.045 * v;
      const halfWidth = (v: number, side: number) => {
        let hw = w * Math.pow(Math.max(Math.sin(Math.PI * Math.pow(v, 0.62)), 0), 0.86);
        // 小火舌：左右在不同高度探出，随流动涨落（右侧另有一簇高位小舌）
        const lickV = side < 0 ? 0.52 : 0.66;
        const lick = Math.exp(-Math.pow((v - lickV) / 0.085, 2));
        hw += w * 0.2 * lick * (0.5 + 0.5 * Math.sin(flowPhase * 3.1 + side * 2.4));
        if (side > 0) {
          hw += w * 0.11 * Math.exp(-Math.pow((v - 0.82) / 0.06, 2)) *
            (0.5 + 0.5 * Math.sin(flowPhase * 4.3 + 1.2));
        }
        // 边缘噪声扰动（中段最明显，尖端/底部收敛保证闭合）
        const n =
          Math.sin(v * 11 - flowPhase * 4.2 + side * 2.1) * 0.62 +
          Math.sin(v * 23 - flowPhase * 7.3 + side * 4.7) * 0.38;
        hw *= 1 + noiseAmp * n * Math.sin(Math.PI * v);
        return Math.max(hw, 0);
      };
      const N = 56;
      const left: [number, number][] = [];
      const right: [number, number][] = [];
      for (let i = 0; i <= N; i++) {
        const v = i / N;
        const y = baseY - v * h;
        const cxx = centerXAt(v);
        left.push([cxx - halfWidth(v, -1), y]);
        right.push([cxx + halfWidth(v, 1), y]);
      }
      return { left, right, centerXAt, baseY, h, w };
    }

    function traceOutline(o: Outline) {
      ctx!.beginPath();
      ctx!.moveTo(o.right[0][0], o.right[0][1]);
      for (const [x, y] of o.right) ctx!.lineTo(x, y);
      for (let i = o.left.length - 1; i >= 0; i--) ctx!.lineTo(o.left[i][0], o.left[i][1]);
      ctx!.closePath();
    }

    function drawFlameSpirit(f: Frame) {
      const state = stateRef.current;
      // 尖端摇曳：慢摆 + 快抖；思考时摆幅加大，困惑时歪斜不稳
      const sway = reduced
        ? 0
        : Math.sin(f.t * 1.9) * 0.16 +
          Math.sin(f.t * 3.4 + 1.3) * 0.09 +
          (state === 'thinking' ? Math.sin(f.t * 1.5) * 0.34 : 0) +
          (state === 'confused' ? Math.sin(f.t * 2.3) * 0.14 : 0);
      const bend = (f.lean + sway * (0.4 + cur.flicker * 2.4)) * R * 0.85;
      const flick = 1 + (Math.sin(f.t * 9.3) * 0.5 + Math.sin(f.t * 15.7 + 2) * 0.5) * cur.flicker * 0.55;
      const squash = 1 + (f.pulse - 1) * 0.25;
      const h = R * 2.28 * cur.height * cur.scale * flick * squash;
      const w = R * 0.94 * cur.scale * (2 - squash) * (1 + (f.breath - 1) * 0.3);
      const baseY = f.cy + h * 0.4;
      const topY = baseY - h;
      const noiseAmp = 0.045 + cur.flicker * 0.7;

      const dim = clamp01(1 - f.brightness); // 变暗时向深棕沉降而非变透明（浅色壁纸可读）
      const tipC = mix(mix([255, 206, 112], f.coreC, 0.3), [196, 132, 72], dim * 0.55);
      const upperC = mix(mix([250, 164, 40], f.midC, 0.3), [168, 92, 36], dim * 0.6);
      const lowerC = mix(mix([242, 110, 24], f.midC, 0.25), [138, 66, 24], dim * 0.62);
      const baseC = mix(mix([214, 72, 12], f.edgeC, 0.3), [104, 44, 16], dim * 0.6);

      // 外层火晕剪影（两层放大轮廓代替 shadowBlur，软化边缘）
      for (const [ws, hs, alpha] of [
        [1.22, 1.07, 0.1],
        [1.11, 1.035, 0.14],
      ] as const) {
        const o = flameOutline(f, baseY + h * (hs - 1) * 0.4, w * ws, h * hs, bend * 1.05, noiseAmp * 1.3);
        traceOutline(o);
        const g = ctx!.createLinearGradient(0, topY, 0, baseY);
        g.addColorStop(0, rgba(f.haloC, 0));
        g.addColorStop(0.55, rgba(f.haloC, alpha * cur.glow));
        g.addColorStop(1, rgba(f.haloC, alpha * 1.25 * cur.glow));
        ctx!.fillStyle = g;
        ctx!.fill();
      }

      // 主体：半透明水滴火焰，纵向渐变（尖端浅黄 -> 底部深橙）
      const body = flameOutline(f, baseY, w, h, bend, noiseAmp);
      traceOutline(body);
      const bodyGrad = ctx!.createLinearGradient(0, topY, 0, baseY);
      bodyGrad.addColorStop(0, rgba(tipC, 0.86));
      bodyGrad.addColorStop(0.34, rgba(upperC, 0.92));
      bodyGrad.addColorStop(0.7, rgba(lowerC, 0.95));
      bodyGrad.addColorStop(1, rgba(baseC, 0.97));
      ctx!.fillStyle = bodyGrad;
      ctx!.fill();

      // 体内：内芯辉光 + 内层火焰 + 上行火纹 + 噪声质感（全部裁剪在轮廓内）
      ctx!.save();
      traceOutline(body);
      ctx!.clip();

      const coreY = baseY - h * 0.26;
      const coreGlow = ctx!.createRadialGradient(cx, coreY, 0, cx, coreY, w * 0.94);
      coreGlow.addColorStop(0, rgba([255, 252, 230], 0.82 * Math.min(f.brightness, 1.15)));
      coreGlow.addColorStop(0.38, rgba(f.coreC, 0.46 * f.brightness));
      coreGlow.addColorStop(1, rgba(f.coreC, 0));
      ctx!.fillStyle = coreGlow;
      ctx!.fillRect(cx - w * 1.3, topY, w * 2.6, h);

      // 内层小火焰（更亮更透，尖端随主体弯曲）
      const inner = flameOutline(f, baseY - h * 0.015, w * 0.56, h * 0.68, bend * 0.72, noiseAmp * 0.8);
      traceOutline(inner);
      const innerGrad = ctx!.createLinearGradient(0, baseY - h * 0.68, 0, baseY);
      innerGrad.addColorStop(0, rgba([255, 236, 180], 0.05 * f.brightness));
      innerGrad.addColorStop(0.6, rgba([255, 214, 120], 0.2 * f.brightness));
      innerGrad.addColorStop(1, rgba([255, 190, 84], 0.26 * f.brightness));
      ctx!.fillStyle = innerGrad;
      ctx!.fill();

      // 上行火纹：蜿蜒亮线随流动相位上升，模拟火焰内部对流
      ctx!.lineCap = 'round';
      for (let i = 0; i < 5; i++) {
        const phase = (flowPhase * 0.32 + i / 5) % 1;
        const xOff = (i - 2) * w * 0.3;
        const y0 = baseY - h * (0.08 + phase * 0.55);
        const len = h * 0.3;
        ctx!.beginPath();
        ctx!.moveTo(cx + xOff, y0);
        ctx!.quadraticCurveTo(
          cx + xOff + Math.sin(flowPhase * 3 + i * 1.7) * w * 0.14,
          y0 - len * 0.55,
          cx + xOff * 0.55 + bend * 0.35,
          y0 - len
        );
        ctx!.strokeStyle = rgba([255, 240, 200], Math.sin(phase * Math.PI) * 0.16 * f.brightness);
        ctx!.lineWidth = 2.4;
        ctx!.stroke();
      }

      // 噪声质感（低透明度，避免回到「橘子皮」）
      const texSize = w * 3.4;
      ctx!.save();
      ctx!.globalCompositeOperation = 'overlay';
      ctx!.globalAlpha = 0.1;
      ctx!.translate(cx, f.cy);
      ctx!.rotate(flowPhase * 0.05);
      ctx!.drawImage(noise, -texSize / 2, -texSize / 2 - (flowPhase % 1) * 6, texSize, texSize);
      ctx!.restore();

      // 底部沉积阴影，增加体积
      const shade = ctx!.createLinearGradient(0, baseY - h * 0.34, 0, baseY);
      shade.addColorStop(0, 'rgba(0,0,0,0)');
      shade.addColorStop(1, `rgba(80,26,0,${0.22 - cur.red * 0.06})`);
      ctx!.fillStyle = shade;
      ctx!.fillRect(cx - w * 1.3, topY, w * 2.6, h);
      ctx!.restore();

      // 轮廓描边 + 左侧轮廓光（浅色背景上勾出形体）
      traceOutline(body);
      ctx!.strokeStyle = rgba(mix(baseC, [120, 40, 4], 0.5), 0.42);
      ctx!.lineWidth = 1.3;
      ctx!.lineJoin = 'round';
      ctx!.stroke();
      ctx!.beginPath();
      const hlFrom = Math.floor(body.left.length * 0.3);
      const hlTo = Math.floor(body.left.length * 0.86);
      ctx!.moveTo(body.left[hlFrom][0] + 1.4, body.left[hlFrom][1]);
      for (let i = hlFrom + 1; i <= hlTo; i++) ctx!.lineTo(body.left[i][0] + 1.4, body.left[i][1]);
      ctx!.strokeStyle = rgba([255, 244, 214], 0.55 * Math.min(f.brightness, 1));
      ctx!.lineWidth = 2;
      ctx!.lineCap = 'round';
      ctx!.stroke();

      drawFace(f, body);
    }

    /** 圆点眼睛 + 眉毛 + 嘴：表情随状态，位置跟随身体中心线弯曲。 */
    function drawFace(f: Frame, body: Outline) {
      const state = stateRef.current;
      const { baseY, h, w } = body;
      const eyeV = 0.365;
      const faceCx = body.centerXAt(eyeV);
      const eyeY = baseY - h * eyeV;
      const eyeDx = w * 0.34;
      const eyeR = Math.max(w * 0.088, 2.6);

      // 阅读扫视：眼珠左右往返；其余状态用 gaze 参数
      const scanX = cur.scan > 0.02 ? Math.sin(f.t * 1.6) * cur.scan : 0;
      const gx = (cur.gazeX + scanX) * eyeR * 0.85;
      const gy = cur.gazeY * eyeR * 0.7;

      // 眨眼（每 ~3.9s 一次，笑眼/闭眼/减动效时跳过）
      let open = cur.eyeOpen;
      if (!reduced && cur.eyeHappy < 0.5 && open > 0.4) {
        const blinkPhase = f.t % 3.9;
        if (blinkPhase < 0.16) open *= 0.12 + 0.88 * Math.abs(blinkPhase / 0.16 - 0.5) * 2;
      }

      const ink: RGB = [58, 28, 5];
      ctx!.lineCap = 'round';
      for (const side of [-1, 1] as const) {
        const ex = faceCx + side * eyeDx + gx;
        const ey = eyeY + gy + (state === 'confused' && side > 0 ? eyeR * 0.34 : 0);
        const asym = state === 'confused' && side > 0 ? 0.68 : 1; // 困惑：一只眼眯小
        if (cur.eyeHappy > 0.5) {
          // 笑眼 ^ ^
          ctx!.beginPath();
          ctx!.arc(ex, ey + eyeR * 0.55, eyeR * 1.05, Math.PI * 1.12, Math.PI * 1.88);
          ctx!.strokeStyle = rgba(ink, 0.92);
          ctx!.lineWidth = eyeR * 0.52;
          ctx!.stroke();
        } else if (open < 0.18) {
          // 闭眼：向下弯的弧线
          ctx!.beginPath();
          ctx!.arc(ex, ey - eyeR * 0.7, eyeR * 1.05, Math.PI * 0.18, Math.PI * 0.82);
          ctx!.strokeStyle = rgba(ink, 0.88);
          ctx!.lineWidth = eyeR * 0.46;
          ctx!.stroke();
        } else {
          ctx!.beginPath();
          ctx!.ellipse(ex, ey, eyeR * asym, eyeR * 1.12 * open * asym, 0, 0, Math.PI * 2);
          ctx!.fillStyle = rgba(ink, 0.94);
          ctx!.fill();
          // 高光小点（瞪大/常态时）
          if (open > 0.55) {
            ctx!.beginPath();
            ctx!.arc(ex - eyeR * 0.32, ey - eyeR * 0.42, eyeR * 0.3, 0, Math.PI * 2);
            ctx!.fillStyle = 'rgba(255,252,240,0.9)';
            ctx!.fill();
          }
        }

        // 眉毛：认真下压（内低外高）/ 困惑不对称（一高一低）
        if (Math.abs(cur.brow) > 0.12 && cur.eyeHappy < 0.5) {
          const browY = ey - eyeR * 2.15;
          let innerDy = 0;
          let outerDy = 0;
          if (cur.brow > 0) {
            innerDy = cur.brow * eyeR * 0.55;
            outerDy = -cur.brow * eyeR * 0.3;
          } else if (side < 0) {
            outerDy = cur.brow * eyeR * 0.9; // 左眉外侧抬高（brow 为负）
          } else {
            innerDy = -cur.brow * eyeR * 0.5;
          }
          ctx!.beginPath();
          ctx!.moveTo(ex - side * eyeR * 1.15, browY + innerDy);
          ctx!.lineTo(ex + side * eyeR * 1.15, browY + outerDy);
          ctx!.strokeStyle = rgba(ink, 0.55);
          ctx!.lineWidth = eyeR * 0.42;
          ctx!.stroke();
        }
      }

      // 嘴：形状由状态决定，幅度 cur.mouth 平滑过渡
      const mouthY = eyeY + w * 0.36;
      const m = cur.mouth;
      if (m > 0.04) {
        ctx!.strokeStyle = rgba(ink, 0.85);
        ctx!.fillStyle = rgba([122, 44, 8], 0.88);
        ctx!.lineWidth = eyeR * 0.44;
        if (state === 'talking') {
          const openAmt = m * (0.4 + 0.6 * Math.abs(Math.sin(f.t * 7.3) + Math.sin(f.t * 11.1) * 0.4));
          ctx!.beginPath();
          ctx!.ellipse(faceCx, mouthY, eyeR * 0.78, eyeR * (0.25 + openAmt * 0.85), 0, 0, Math.PI * 2);
          ctx!.fill();
        } else if (state === 'celebrating') {
          ctx!.beginPath();
          ctx!.arc(faceCx, mouthY - eyeR * 0.5, eyeR * 1.25 * m, Math.PI * 0.15, Math.PI * 0.85);
          ctx!.closePath();
          ctx!.fill();
        } else if (state === 'confused') {
          ctx!.beginPath();
          const mw = eyeR * 1.5 * m;
          ctx!.moveTo(faceCx - mw, mouthY);
          ctx!.quadraticCurveTo(faceCx - mw * 0.5, mouthY - eyeR * 0.55, faceCx, mouthY);
          ctx!.quadraticCurveTo(faceCx + mw * 0.5, mouthY + eyeR * 0.55, faceCx + mw, mouthY);
          ctx!.stroke();
        } else if (state === 'sleeping' || state === 'waiting_approval') {
          ctx!.beginPath();
          ctx!.arc(faceCx, mouthY, eyeR * 0.52 * m + 0.8, 0, Math.PI * 2);
          ctx!.fill();
        } else if (state === 'working' || state === 'thinking') {
          ctx!.beginPath();
          ctx!.moveTo(faceCx - eyeR * 0.95 * m, mouthY);
          ctx!.lineTo(faceCx + eyeR * 0.95 * m, mouthY - (state === 'thinking' ? eyeR * 0.22 : 0));
          ctx!.stroke();
        } else {
          // idle / listening / reading：小微笑
          ctx!.beginPath();
          ctx!.arc(faceCx, mouthY - eyeR * 0.85, eyeR * 1.05, Math.PI * 0.28, Math.PI * 0.72);
          ctx!.stroke();
        }
      }

      // 睡觉 Zzz / 困惑 ?：小符号上飘淡出
      const mark = state === 'sleeping' ? 'Z' : state === 'confused' ? '?' : '';
      if (mark && !reduced) {
        for (let i = 0; i < 2; i++) {
          const phase = (f.t * 0.32 + i * 0.5) % 1;
          const mx = faceCx + w * (0.52 + phase * 0.3);
          const my = eyeY - h * 0.16 - phase * h * 0.3;
          ctx!.save();
          ctx!.globalAlpha = Math.sin(phase * Math.PI) * 0.9;
          ctx!.fillStyle = rgba(mix(f.haloC, [255, 240, 210], 0.3), 1);
          ctx!.font = `700 ${9 + phase * 7}px system-ui, sans-serif`;
          ctx!.textAlign = 'center';
          ctx!.textBaseline = 'middle';
          ctx!.fillText(mark, mx, my);
          ctx!.restore();
        }
      }
    }

    // ---------------- 余烬球（可选皮肤，上一代形象） ----------------

    function drawEmberOrb(f: Frame) {
      const r = R * cur.scale * (1 + (f.breath - 1) * 0.35);
      const cy = f.cy;

      // 头顶火苗（球体后方，根部被球盖住）
      const sway =
        Math.sin(f.t * 2.1) * 0.05 +
        Math.sin(f.t * 3.7 + 1.3) * 0.035 +
        (stateRef.current === 'thinking' ? Math.sin(f.t * 1.6) * 0.14 : 0) +
        (stateRef.current === 'confused' ? Math.sin(f.t * 2.3) * 0.09 : 0);
      const lean = cur.lean + sway * (0.5 + cur.flicker * 3);
      const flick = 1 + (Math.sin(f.t * 9.3) * 0.5 + Math.sin(f.t * 15.7 + 2) * 0.5) * cur.flicker;
      const flameH = r * cur.flame * flick * (1 + (f.pulse - 1) * 0.6);
      if (flameH > r * 0.05) {
        ctx!.save();
        ctx!.globalCompositeOperation = 'lighter';
        const drawFlame = (wScale: number, hScale: number, alpha: number, color: RGB) => {
          const baseY = cy - r * 0.3;
          const tipX = cx + Math.sin(lean) * flameH * hScale * 1.3;
          const tipY = baseY - flameH * hScale - r * 0.62;
          const bw = r * 0.62 * wScale;
          const grad = ctx!.createLinearGradient(0, baseY, 0, tipY);
          grad.addColorStop(0, rgba(color, alpha));
          grad.addColorStop(0.55, rgba(color, alpha * 0.42));
          grad.addColorStop(1, rgba(color, 0));
          ctx!.fillStyle = grad;
          ctx!.beginPath();
          ctx!.moveTo(cx - bw, baseY);
          ctx!.bezierCurveTo(
            cx - bw * 1.12, baseY - flameH * hScale * 0.34,
            tipX - bw * 0.52, tipY + flameH * hScale * 0.52,
            tipX, tipY
          );
          ctx!.bezierCurveTo(
            tipX + bw * 0.55, tipY + flameH * hScale * 0.55,
            cx + bw * 1.1, baseY - flameH * hScale * 0.3,
            cx + bw, baseY
          );
          ctx!.quadraticCurveTo(cx, baseY + r * 0.22, cx - bw, baseY);
          ctx!.closePath();
          ctx!.fill();
        };
        drawFlame(1.35, 1.12, 0.1 * f.brightness, f.haloC);
        drawFlame(1, 1, 0.36 * f.brightness, f.haloC);
        drawFlame(0.56, 0.7, 0.6 * f.brightness, mix(f.midC, f.coreC, 0.5));
        ctx!.restore();
      }

      // 球体
      ctx!.save();
      ctx!.translate(cx, cy);
      ctx!.rotate(lean * 0.35);
      ctx!.translate(-cx, -cy);

      const dim = clamp01(1 - f.brightness);
      const bodyCore = mix(f.coreC, f.midC, dim * 0.75);
      const bodyMid = mix(f.midC, [92, 38, 6], dim * 0.62);
      const bodyEdge = mix(f.edgeC, [38, 14, 3], dim * 0.5);
      const body = ctx!.createRadialGradient(cx - r * 0.32, cy - r * 0.38, r * 0.06, cx, cy, r * 1.05);
      body.addColorStop(0, rgba(bodyCore, 1));
      body.addColorStop(0.3, rgba(mix(bodyCore, bodyMid, 0.62), 1));
      body.addColorStop(0.68, rgba(bodyMid, 1));
      body.addColorStop(0.93, rgba(bodyEdge, 1));
      body.addColorStop(1, rgba(mix(bodyEdge, [24, 10, 2], 0.6), 1));
      ctx!.beginPath();
      ctx!.arc(cx, cy, r, 0, Math.PI * 2);
      ctx!.fillStyle = body;
      ctx!.fill();

      ctx!.clip();
      const texSize = r * 3.1;
      const drawNoise = (rot: number, driftY: number, alpha: number, mode: GlobalCompositeOperation) => {
        ctx!.save();
        ctx!.globalCompositeOperation = mode;
        ctx!.globalAlpha = alpha;
        ctx!.translate(cx, cy + driftY);
        ctx!.rotate(rot);
        ctx!.drawImage(noise, -texSize / 2, -texSize / 2, texSize, texSize);
        ctx!.restore();
      };
      drawNoise(flowPhase * 0.22, Math.sin(flowPhase * 0.9) * r * 0.12, 0.5 * Math.min(1, f.brightness + 0.3), 'overlay');
      drawNoise(-flowPhase * 0.13 + 2.1, Math.cos(flowPhase * 0.7) * r * 0.1, 0.36, 'soft-light');
      drawNoise(flowPhase * 0.09 + 4.4, 0, 0.16, 'multiply');

      ctx!.globalCompositeOperation = 'lighter';
      const coreGlow = ctx!.createRadialGradient(cx - r * 0.3, cy - r * 0.36, 0, cx - r * 0.3, cy - r * 0.36, r * 0.95);
      coreGlow.addColorStop(0, rgba(f.coreC, 0.36 * f.brightness));
      coreGlow.addColorStop(1, rgba(f.coreC, 0));
      ctx!.fillStyle = coreGlow;
      ctx!.fillRect(cx - r, cy - r, r * 2, r * 2);
      ctx!.globalCompositeOperation = 'source-over';

      const shade = ctx!.createLinearGradient(0, cy - r * 0.2, 0, cy + r);
      shade.addColorStop(0, 'rgba(0,0,0,0)');
      shade.addColorStop(1, `rgba(30,8,0,${0.34 - cur.red * 0.1})`);
      ctx!.fillStyle = shade;
      ctx!.fillRect(cx - r, cy - r, r * 2, r * 2);
      ctx!.restore();

      ctx!.beginPath();
      ctx!.arc(cx, cy, r - 0.5, 0, Math.PI * 2);
      ctx!.strokeStyle = `rgba(69,26,3,${0.35 + cur.red * 0.2})`;
      ctx!.lineWidth = 1;
      ctx!.stroke();
      ctx!.beginPath();
      ctx!.arc(cx, cy, r - 1.2, Math.PI * 1.08, Math.PI * 1.58);
      ctx!.strokeStyle = rgba(f.coreC, 0.55 * f.brightness);
      ctx!.lineWidth = 1.6;
      ctx!.lineCap = 'round';
      ctx!.stroke();

      // reading 光点扫描（余烬球无脸，用光点表达）
      if (cur.scan > 0.02) {
        const scanPhase = (Math.sin(f.t * 1.5) + 1) / 2;
        const sx = cx + (scanPhase * 2 - 1) * r * 0.58;
        const sy = cy + r * 0.18 + Math.sin(scanPhase * Math.PI) * r * 0.1;
        ctx!.save();
        ctx!.globalCompositeOperation = 'lighter';
        ctx!.beginPath();
        ctx!.moveTo(cx - r * 0.58, sy);
        ctx!.lineTo(cx + r * 0.58, sy);
        ctx!.strokeStyle = rgba(f.coreC, 0.1 * cur.scan);
        ctx!.lineWidth = 1;
        ctx!.stroke();
        const dot = ctx!.createRadialGradient(sx, sy, 0, sx, sy, r * 0.3);
        dot.addColorStop(0, rgba([255, 255, 255], 0.95 * cur.scan));
        dot.addColorStop(0.35, rgba(f.coreC, 0.55 * cur.scan));
        dot.addColorStop(1, rgba(f.coreC, 0));
        ctx!.fillStyle = dot;
        ctx!.beginPath();
        ctx!.arc(sx, sy, r * 0.3, 0, Math.PI * 2);
        ctx!.fill();
        ctx!.restore();
      }
    }

    // ---------------- 共用：粒子 + 徽标 + 主绘制 ----------------

    function drawParticles(f: Frame) {
      spawnAcc += cur.particleRate * f.dt;
      while (spawnAcc >= 1) {
        spawnAcc -= 1;
        if (particles.length >= MAX_PARTICLES) break;
        if (stateRef.current === 'celebrating') {
          const ang = Math.random() * Math.PI * 2;
          particles.push({
            x: cx + Math.cos(ang) * R * 0.95,
            y: f.cy + Math.sin(ang) * R * 0.95,
            vx: Math.cos(ang) * (22 + Math.random() * 34),
            vy: Math.sin(ang) * (22 + Math.random() * 34) - 18,
            life: 0,
            maxLife: 0.7 + Math.random() * 0.8,
            size: 0.9 + Math.random() * 1.7,
          });
          continue;
        }
        // 火花从火焰两侧/尖端附近生成并上升
        const side = Math.random() < 0.5 ? -1 : 1;
        particles.push({
          x: cx + side * R * (0.35 + Math.random() * 0.55),
          y: f.cy - R * (0.1 + Math.random() * 0.95),
          vx: side * (3 + Math.random() * 9),
          vy: -(26 + Math.random() * 42),
          life: 0,
          maxLife: 0.8 + Math.random() * 0.9,
          size: 0.9 + Math.random() * 1.7,
        });
      }
      ctx!.save();
      // lighter 在深色壁纸上发光；浅色上靠粒子自身的饱和核心仍可见
      ctx!.globalCompositeOperation = 'lighter';
      for (let i = particles.length - 1; i >= 0; i--) {
        const p = particles[i];
        p.life += f.dt;
        if (p.life >= p.maxLife) {
          particles.splice(i, 1);
          continue;
        }
        p.vy -= 14 * f.dt; // 热气流上浮加速
        p.vx += Math.sin((f.t + i) * 6) * 9 * f.dt; // 飘摇
        p.x += p.vx * f.dt;
        p.y += p.vy * f.dt;
        const lifeT = p.life / p.maxLife;
        const alpha = Math.sin(Math.min(lifeT, 1) * Math.PI) * 0.9;
        const pr = p.size * (1 - lifeT * 0.55);
        const pg = ctx!.createRadialGradient(p.x, p.y, 0, p.x, p.y, pr * 3.2);
        pg.addColorStop(0, rgba([255, 255, 240], alpha));
        pg.addColorStop(0.4, rgba(f.sparkC, alpha * 0.8));
        pg.addColorStop(1, rgba(f.sparkC, 0));
        ctx!.fillStyle = pg;
        ctx!.beginPath();
        ctx!.arc(p.x, p.y, pr * 3.2, 0, Math.PI * 2);
        ctx!.fill();
      }
      ctx!.restore();
    }

    function drawBadge(f: Frame) {
      if (cur.badge <= 0.02) return;
      const bx = cx + R * 1.02;
      const by = f.cy - R * 1.32 + f.bob * 0.4;
      const br = 11 * (1 + Math.sin(f.t * cur.pulseHz * Math.PI * 2) * 0.1) * cur.badge;
      if (br <= 1) return;
      ctx!.save();
      ctx!.globalAlpha = cur.badge;
      ctx!.shadowColor = rgba(f.haloC, 0.65);
      ctx!.shadowBlur = 12;
      ctx!.beginPath();
      ctx!.arc(bx, by, br, 0, Math.PI * 2);
      ctx!.fillStyle = 'rgba(24,24,27,0.82)'; // zinc-900 毛玻璃底
      ctx!.fill();
      ctx!.shadowBlur = 0;
      ctx!.strokeStyle = rgba(f.haloC, 0.9);
      ctx!.lineWidth = 1.2;
      ctx!.stroke();
      ctx!.fillStyle = rgba(mix(f.coreC, f.haloC, 0.35), 1);
      ctx!.font = `700 ${br * 1.25}px system-ui, sans-serif`;
      ctx!.textAlign = 'center';
      ctx!.textBaseline = 'middle';
      ctx!.fillText('!', bx, by + 0.5);
      ctx!.restore();
    }

    function draw(now: number, dt: number) {
      void now;
      tAcc += dt;
      const t = tAcc;
      const target = STATE_PARAMS[stateRef.current];

      // 参数平滑过渡（指数逼近，时间常数 ~0.22s）
      const k = reduced ? 1 : 1 - Math.exp(-dt * 4.6);
      (Object.keys(cur) as (keyof PetParams)[]).forEach((key) => {
        cur[key] += (target[key] - cur[key]) * k;
      });
      flowPhase += cur.flow * dt;

      if (pendingBurst) {
        pendingBurst = false;
        burst(1);
      }

      const breath = 1 + Math.sin(t * cur.breathHz * Math.PI * 2) * cur.breathAmp;
      const pulse = 1 + Math.sin(t * cur.pulseHz * Math.PI * 2) * cur.pulseAmp;
      const bob = reduced ? 0 : Math.sin(t * cur.bobHz * Math.PI * 2) * cur.bobAmp;
      const f: Frame = {
        t,
        dt,
        cy: cyBase + bob,
        bob,
        breath,
        pulse,
        brightness: cur.core * breath * pulse,
        lean: cur.lean,
        coreC: mix(PALETTE.core[0], PALETTE.core[1], cur.red),
        midC: mix(PALETTE.mid[0], PALETTE.mid[1], cur.red),
        edgeC: mix(PALETTE.edge[0], PALETTE.edge[1], cur.red),
        haloC: mix(PALETTE.halo[0], PALETTE.halo[1], cur.red),
        sparkC: mix(PALETTE.spark[0], PALETTE.spark[1], cur.red),
      };

      ctx!.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx!.clearRect(0, 0, size, size);

      drawAmbience(f);
      if (skinRef.current === 'ember') drawEmberOrb(f);
      else drawFlameSpirit(f);
      drawParticles(f);
      drawBadge(f);
    }

    function frame(now: number) {
      if (destroyed) return;
      rafId = window.requestAnimationFrame(frame);
      const target = STATE_PARAMS[stateRef.current];
      const fps = now < boostUntilRef.current ? 60 : target.fps;
      const interval = 1000 / fps;
      if (now - lastDraw < interval - 1) return;
      const dt = Math.min((now - lastT) / 1000, 0.1);
      lastT = now;
      lastDraw = now;

      // 进入 celebrating 自动爆一圈
      if (stateRef.current !== prevState) {
        if (stateRef.current === 'celebrating') pendingBurst = true;
        prevState = stateRef.current;
      }
      draw(now, Math.max(dt, 1 / 240));
    }

    function start() {
      if (rafId !== null || destroyed || document.hidden) return;
      lastT = performance.now();
      lastDraw = 0;
      if (reduced) {
        // 静态一帧：参数直接到位（draw 内 k=1），不启动循环
        draw(performance.now(), 1 / 30);
        return;
      }
      rafId = window.requestAnimationFrame(frame);
    }
    function stop() {
      if (rafId !== null) {
        window.cancelAnimationFrame(rafId);
        rafId = null;
      }
    }
    const onVisibility = () => {
      if (document.hidden) stop();
      else start();
    };
    document.addEventListener('visibilitychange', onVisibility);

    wakeRef.current = (kind?: string) => {
      if (kind === 'burst') pendingBurst = true;
      if (reduced) {
        draw(performance.now(), 1 / 30);
        return;
      }
      start();
    };

    start();
    return () => {
      destroyed = true;
      stop();
      document.removeEventListener('visibilitychange', onVisibility);
      wakeRef.current = null;
    };
    // size 变化时重建画布；state/skin/burst 经 ref 传入，不重建循环
  }, [size]);

  const boost = () => {
    boostUntilRef.current = performance.now() + 700;
    wakeRef.current?.();
  };

  return (
    <canvas
      ref={canvasRef}
      data-state={state}
      data-skin={resolveSkin(skinId)}
      className="ember-canvas"
      style={{ width: size, height: size }}
      role="img"
      aria-label={ariaLabel ?? 'Flint 火焰精灵'}
      onPointerEnter={boost}
      onPointerDown={boost}
    />
  );
}
