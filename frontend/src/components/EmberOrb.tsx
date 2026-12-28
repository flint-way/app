import { useEffect, useRef } from 'react';
import type { PetActionState } from '@/lib/types';

/**
 * 极简余烬球：无脸无肢，一颗悬浮的琥珀余烬。10 个状态全靠火焰物理与光表达，
 * 状态名与后端 pet:state 事件一一对应（见 handlers_pet.go），接口不变。
 *
 * 实现选型 Canvas 2D（而非 WebGL shader）：
 * - 画布仅 ~176px，径向渐变 + 预渲染噪声火纹 + 少量粒子，CPU 占用可忽略；
 * - 透明无边框 Wails WebView 里 WebGL 上下文丢失/驱动差异是真实风险，
 *   shader 编译与常驻 GPU 上下文对一颗球纯属过度工程；
 * - Canvas 2D 在 Windows WebView2 / macOS WKWebView 行为一致，无降级分支。
 *
 * 性能策略（桌面常驻）：
 * - rAF 节流分档帧率：sleeping 10fps / idle 15fps / 活跃态 24–30fps；
 *   状态切换过渡、点击/悬停交互时短暂提升到 60fps，之后自动回落；
 * - 页面不可见（document.hidden）直接停 rAF，可见时恢复；
 * - DPR 上限 2；噪声纹理只生成一次；粒子池有上限；
 * - prefers-reduced-motion 时只绘制静态一帧，状态变化时重绘。
 *
 * 状态切换不跳变：每帧把当前参数（光晕/内芯/火苗/流速/色温…）以指数平滑
 * 逼近目标状态参数，火纹相位连续累积，颜色在琥珀↔暗红间插值。
 */

interface EmberParams {
  glow: number; // 光晕强度 0..~1.1
  core: number; // 内芯亮度
  flame: number; // 火苗高度（相对半径）
  lean: number; // 火苗/球体倾斜（弧度，正 = 向右歪）
  flow: number; // 火纹流动速度
  red: number; // 色温偏移 0=琥珀 1=暗红
  scale: number; // 球体缩放
  bobAmp: number; // 悬浮浮动幅度 px
  bobHz: number; // 浮动频率
  breathAmp: number; // 呼吸明暗幅度
  breathHz: number; // 呼吸频率
  pulseAmp: number; // 明暗脉动幅度（talking/waiting）
  pulseHz: number; // 脉动频率
  flicker: number; // 火苗不规则抖动幅度
  particleRate: number; // 火花粒子生成速率（个/秒）
  ripple: number; // 光晕扩散波纹 0..1（listening）
  scan: number; // 光点扫描 0..1（reading）
  badge: number; // 感叹光标 0..1（waiting_approval）
  fps: number; // 该状态的稳态帧率上限
}

const STATE_PARAMS: Record<PetActionState, EmberParams> = {
  // 微呼吸浮动，小火苗，偶尔飘一颗余烬
  idle: {
    glow: 0.55, core: 0.82, flame: 0.44, lean: 0, flow: 0.25, red: 0, scale: 1,
    bobAmp: 3, bobHz: 0.22, breathAmp: 0.07, breathHz: 0.26, pulseAmp: 0, pulseHz: 1,
    flicker: 0.05, particleRate: 0.35, ripple: 0, scan: 0, badge: 0, fps: 15,
  },
  // 余烬微光，缓慢深呼吸，火苗几乎熄成一点
  sleeping: {
    glow: 0.2, core: 0.36, flame: 0.1, lean: 0.04, flow: 0.05, red: 0.15, scale: 0.94,
    bobAmp: 1.2, bobHz: 0.12, breathAmp: 0.16, breathHz: 0.14, pulseAmp: 0, pulseHz: 1,
    flicker: 0.02, particleRate: 0, ripple: 0, scan: 0, badge: 0, fps: 10,
  },
  // 光晕一圈圈扩散波纹，像在接收信号
  listening: {
    glow: 0.8, core: 0.92, flame: 0.42, lean: 0.07, flow: 0.4, red: 0, scale: 1.01,
    bobAmp: 2, bobHz: 0.3, breathAmp: 0.05, breathHz: 0.4, pulseAmp: 0.06, pulseHz: 0.9,
    flicker: 0.05, particleRate: 0.6, ripple: 1, scan: 0, badge: 0, fps: 30,
  },
  // 火苗拉长摇曳，火纹加速流动
  thinking: {
    glow: 0.72, core: 0.98, flame: 0.88, lean: 0, flow: 1.15, red: 0, scale: 1,
    bobAmp: 2.4, bobHz: 0.35, breathAmp: 0.04, breathHz: 0.5, pulseAmp: 0, pulseHz: 1,
    flicker: 0.1, particleRate: 1.2, ripple: 0, scan: 0, badge: 0, fps: 30,
  },
  // 一颗克制的光点在球面左右扫描
  reading: {
    glow: 0.6, core: 0.86, flame: 0.3, lean: -0.03, flow: 0.35, red: 0, scale: 1,
    bobAmp: 1.6, bobHz: 0.25, breathAmp: 0.05, breathHz: 0.35, pulseAmp: 0, pulseHz: 1,
    flicker: 0.04, particleRate: 0.3, ripple: 0, scan: 1, badge: 0, fps: 24,
  },
  // 内芯高亮，火花粒子持续上升
  working: {
    glow: 0.98, core: 1.18, flame: 0.56, lean: 0, flow: 0.95, red: 0, scale: 1.02,
    bobAmp: 1.6, bobHz: 0.7, breathAmp: 0.03, breathHz: 0.8, pulseAmp: 0.05, pulseHz: 1.6,
    flicker: 0.09, particleRate: 15, ripple: 0, scan: 0, badge: 0, fps: 30,
  },
  // 明暗随语流脉动
  talking: {
    glow: 0.78, core: 1.02, flame: 0.46, lean: 0.03, flow: 0.55, red: 0, scale: 1.01,
    bobAmp: 2.2, bobHz: 0.45, breathAmp: 0.03, breathHz: 0.6, pulseAmp: 0.2, pulseHz: 2.6,
    flicker: 0.07, particleRate: 1.5, ripple: 0, scan: 0, badge: 0, fps: 30,
  },
  // 火苗窜高 + 琥珀闪烁 + 感叹光标
  waiting_approval: {
    glow: 1.05, core: 1.12, flame: 1.08, lean: 0, flow: 0.8, red: 0, scale: 1.03,
    bobAmp: 2.6, bobHz: 0.9, breathAmp: 0.02, breathHz: 0.9, pulseAmp: 0.26, pulseHz: 1.5,
    flicker: 0.12, particleRate: 3.5, ripple: 0, scan: 0, badge: 1, fps: 30,
  },
  // 爆一圈火花（进入状态时触发）+ 持续星屑
  celebrating: {
    glow: 1.12, core: 1.22, flame: 0.72, lean: 0, flow: 1.0, red: 0, scale: 1.04,
    bobAmp: 5, bobHz: 1.1, breathAmp: 0.02, breathHz: 1, pulseAmp: 0.1, pulseHz: 2.2,
    flicker: 0.1, particleRate: 16, ripple: 0, scan: 0, badge: 0, fps: 30,
  },
  // 火苗歪斜，光色转暗红，明暗不稳
  confused: {
    glow: 0.42, core: 0.56, flame: 0.58, lean: 0.58, flow: 0.3, red: 0.88, scale: 0.97,
    bobAmp: 1.4, bobHz: 0.4, breathAmp: 0.06, breathHz: 0.5, pulseAmp: 0.1, pulseHz: 1.1,
    flicker: 0.2, particleRate: 0.7, ripple: 0, scan: 0, badge: 0, fps: 24,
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

/** 预渲染一张 fbm 值噪声纹理（灰度），作球面火纹；只生成一次。 */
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
  /** 自增触发一圈火花爆发（任务完成提醒等一次性事件）。 */
  burstKey?: number;
  /** CSS 像素边长（正方形画布）。 */
  size?: number;
  ariaLabel?: string;
}

export function EmberOrb({ state, burstKey = 0, size = 176, ariaLabel }: EmberOrbProps) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const stateRef = useRef(state);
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
    const cur: EmberParams = { ...STATE_PARAMS[stateRef.current] };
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

    const R = size * 0.262; // 球半径（CSS px）
    const cx = size / 2;
    const cyBase = size * 0.545;

    function burst(strength = 1) {
      const cy = cyBase;
      const n = Math.round(34 * strength);
      for (let i = 0; i < n && particles.length < MAX_PARTICLES; i++) {
        const ang = (i / n) * Math.PI * 2 + Math.random() * 0.35;
        const sp = (55 + Math.random() * 85) * strength;
        particles.push({
          x: cx + Math.cos(ang) * R * 0.55,
          y: cy + Math.sin(ang) * R * 0.55,
          vx: Math.cos(ang) * sp,
          vy: Math.sin(ang) * sp - 26,
          life: 0,
          maxLife: 0.75 + Math.random() * 0.8,
          size: 1.1 + Math.random() * 1.9,
        });
      }
    }

    function draw(now: number, dt: number) {
      tAcc += dt;
      const t = tAcc;
      const target = STATE_PARAMS[stateRef.current];

      // 参数平滑过渡（指数逼近，时间常数 ~0.22s）
      const k = reduced ? 1 : 1 - Math.exp(-dt * 4.6);
      (Object.keys(cur) as (keyof EmberParams)[]).forEach((key) => {
        cur[key] += (target[key] - cur[key]) * k;
      });
      flowPhase += cur.flow * dt;

      if (pendingBurst) {
        pendingBurst = false;
        burst(1);
      }

      const breath = 1 + Math.sin(t * cur.breathHz * Math.PI * 2) * cur.breathAmp;
      const pulse = 1 + Math.sin(t * cur.pulseHz * Math.PI * 2) * cur.pulseAmp;
      const brightness = cur.core * breath * pulse;
      const bob = reduced ? 0 : Math.sin(t * cur.bobHz * Math.PI * 2) * cur.bobAmp;
      const cy = cyBase + bob;
      const r = R * cur.scale * (1 + (breath - 1) * 0.35);

      const coreC = mix(PALETTE.core[0], PALETTE.core[1], cur.red);
      const midC = mix(PALETTE.mid[0], PALETTE.mid[1], cur.red);
      const edgeC = mix(PALETTE.edge[0], PALETTE.edge[1], cur.red);
      const haloC = mix(PALETTE.halo[0], PALETTE.halo[1], cur.red);
      const sparkC = mix(PALETTE.spark[0], PALETTE.spark[1], cur.red);

      ctx!.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx!.clearRect(0, 0, size, size);

      // ---- 柔和光晕 ----
      const haloR = Math.min(r * (1.85 + cur.glow * 0.45) * (1 + (pulse - 1) * 0.5), size * 0.495);
      const halo = ctx!.createRadialGradient(cx, cy, r * 0.4, cx, cy, haloR);
      halo.addColorStop(0, rgba(haloC, 0.34 * cur.glow * breath));
      halo.addColorStop(0.55, rgba(haloC, 0.13 * cur.glow));
      halo.addColorStop(1, rgba(haloC, 0));
      ctx!.fillStyle = halo;
      ctx!.fillRect(cx - haloR, cy - haloR, haloR * 2, haloR * 2);

      // ---- listening 扩散波纹 ----
      if (cur.ripple > 0.02) {
        for (let i = 0; i < 3; i++) {
          const phase = (t * 0.55 + i / 3) % 1;
          const rr = r * (1.12 + phase * 1.05);
          ctx!.beginPath();
          ctx!.arc(cx, cy, rr, 0, Math.PI * 2);
          ctx!.strokeStyle = rgba(haloC, (1 - phase) * 0.4 * cur.ripple);
          ctx!.lineWidth = 1.6;
          ctx!.stroke();
        }
      }

      // ---- 地面光晕投影（悬浮感：越亮越大、随浮动反向缩放） ----
      const groundY = cyBase + R * 1.62;
      const groundScale = 1 - bob / (R * 2.4);
      ctx!.save();
      ctx!.translate(cx, groundY);
      ctx!.scale(groundScale, groundScale * 0.24);
      const ground = ctx!.createRadialGradient(0, 0, 0, 0, 0, r * 1.25);
      ground.addColorStop(0, rgba(haloC, 0.3 * cur.glow * breath));
      ground.addColorStop(1, rgba(haloC, 0));
      ctx!.fillStyle = ground;
      ctx!.beginPath();
      ctx!.arc(0, 0, r * 1.25, 0, Math.PI * 2);
      ctx!.fill();
      ctx!.restore();

      // ---- 火苗（球体后方，根部被球盖住） ----
      const sway =
        Math.sin(t * 2.1) * 0.05 +
        Math.sin(t * 3.7 + 1.3) * 0.035 +
        (stateRef.current === 'thinking' ? Math.sin(t * 1.6) * 0.14 : 0) +
        (stateRef.current === 'confused' ? Math.sin(t * 2.3) * 0.09 : 0);
      const lean = cur.lean + sway * (0.5 + cur.flicker * 3);
      const flick = 1 + (Math.sin(t * 9.3) * 0.5 + Math.sin(t * 15.7 + 2) * 0.5) * cur.flicker;
      const flameH = r * cur.flame * flick * (1 + (pulse - 1) * 0.6);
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
          // 下部外鼓、上部收尖弯向 lean 方向 = 水滴形火苗而非锥体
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
        // 三层叠加软化边缘（外晕 -> 主体 -> 内芯）
        drawFlame(1.35, 1.12, 0.1 * brightness, haloC);
        drawFlame(1, 1, 0.36 * brightness, haloC);
        drawFlame(0.56, 0.7, 0.6 * brightness, mix(midC, coreC, 0.5));
        ctx!.restore();
      }

      // ---- 球体 ----
      ctx!.save();
      // 倾斜（confused 歪斜 / listening 微倾）：绕球心旋转，火纹随之歪
      ctx!.translate(cx, cy);
      ctx!.rotate(lean * 0.35);
      ctx!.translate(-cx, -cy);

      const dim = clamp01(1 - brightness); // 亮度不足时颜色向深棕沉降，而非变透明
      const bodyCore = mix(coreC, midC, dim * 0.75);
      const bodyMid = mix(midC, [92, 38, 6], dim * 0.62);
      const bodyEdge = mix(edgeC, [38, 14, 3], dim * 0.5);
      const body = ctx!.createRadialGradient(
        cx - r * 0.32, cy - r * 0.38, r * 0.06,
        cx, cy, r * 1.05
      );
      body.addColorStop(0, rgba(bodyCore, 1));
      body.addColorStop(0.3, rgba(mix(bodyCore, bodyMid, 0.62), 1));
      body.addColorStop(0.68, rgba(bodyMid, 1));
      body.addColorStop(0.93, rgba(bodyEdge, 1));
      body.addColorStop(1, rgba(mix(bodyEdge, [24, 10, 2], 0.6), 1));
      ctx!.beginPath();
      ctx!.arc(cx, cy, r, 0, Math.PI * 2);
      ctx!.fillStyle = body;
      ctx!.fill();

      // 火纹：两层噪声反向缓慢旋转 + 上浮漂移，overlay/soft-light 叠出流动熔岩感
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
      drawNoise(flowPhase * 0.22, Math.sin(flowPhase * 0.9) * r * 0.12, 0.5 * Math.min(1, brightness + 0.3), 'overlay');
      drawNoise(-flowPhase * 0.13 + 2.1, Math.cos(flowPhase * 0.7) * r * 0.1, 0.36, 'soft-light');
      drawNoise(flowPhase * 0.09 + 4.4, 0, 0.16, 'multiply'); // 深色余烬 crust 斑块

      // 内芯辉光（偏左上，与主光一致）
      ctx!.globalCompositeOperation = 'lighter';
      const coreGlow = ctx!.createRadialGradient(
        cx - r * 0.3, cy - r * 0.36, 0,
        cx - r * 0.3, cy - r * 0.36, r * 0.95
      );
      coreGlow.addColorStop(0, rgba(coreC, 0.36 * brightness));
      coreGlow.addColorStop(1, rgba(coreC, 0));
      ctx!.fillStyle = coreGlow;
      ctx!.fillRect(cx - r, cy - r, r * 2, r * 2);
      ctx!.globalCompositeOperation = 'source-over';

      // 底部余烬沉积：下半球略深，增加体积
      const shade = ctx!.createLinearGradient(0, cy - r * 0.2, 0, cy + r);
      shade.addColorStop(0, 'rgba(0,0,0,0)');
      shade.addColorStop(1, `rgba(30,8,0,${0.34 - cur.red * 0.1})`);
      ctx!.fillStyle = shade;
      ctx!.fillRect(cx - r, cy - r, r * 2, r * 2);
      ctx!.restore();

      // 轮廓与左上轮廓光
      ctx!.beginPath();
      ctx!.arc(cx, cy, r - 0.5, 0, Math.PI * 2);
      ctx!.strokeStyle = `rgba(69,26,3,${0.35 + cur.red * 0.2})`;
      ctx!.lineWidth = 1;
      ctx!.stroke();
      ctx!.beginPath();
      ctx!.arc(cx, cy, r - 1.2, Math.PI * 1.08, Math.PI * 1.58);
      ctx!.strokeStyle = rgba(coreC, 0.55 * brightness);
      ctx!.lineWidth = 1.6;
      ctx!.lineCap = 'round';
      ctx!.stroke();

      // ---- reading 光点扫描（克制：一颗光点 +  faint 轨迹） ----
      if (cur.scan > 0.02) {
        const scanPhase = (Math.sin(t * 1.5) + 1) / 2; // 0..1 往返
        const sx = cx + (scanPhase * 2 - 1) * r * 0.58;
        const sy = cy + r * 0.18 + Math.sin(scanPhase * Math.PI) * r * 0.1;
        ctx!.save();
        ctx!.globalCompositeOperation = 'lighter';
        ctx!.beginPath();
        ctx!.moveTo(cx - r * 0.58, sy);
        ctx!.lineTo(cx + r * 0.58, sy);
        ctx!.strokeStyle = rgba(coreC, 0.1 * cur.scan);
        ctx!.lineWidth = 1;
        ctx!.stroke();
        const dot = ctx!.createRadialGradient(sx, sy, 0, sx, sy, r * 0.3);
        dot.addColorStop(0, rgba([255, 255, 255], 0.95 * cur.scan));
        dot.addColorStop(0.35, rgba(coreC, 0.55 * cur.scan));
        dot.addColorStop(1, rgba(coreC, 0));
        ctx!.fillStyle = dot;
        ctx!.beginPath();
        ctx!.arc(sx, sy, r * 0.3, 0, Math.PI * 2);
        ctx!.fill();
        ctx!.restore();
      }

      // ---- 火花粒子 ----
      spawnAcc += cur.particleRate * dt;
      while (spawnAcc >= 1) {
        spawnAcc -= 1;
        if (particles.length >= MAX_PARTICLES) break;
        if (stateRef.current === 'celebrating') {
          const ang = Math.random() * Math.PI * 2;
          particles.push({
            x: cx + Math.cos(ang) * r * 0.95,
            y: cy + Math.sin(ang) * r * 0.95,
            vx: Math.cos(ang) * (22 + Math.random() * 34),
            vy: Math.sin(ang) * (22 + Math.random() * 34) - 18,
            life: 0,
            maxLife: 0.7 + Math.random() * 0.8,
            size: 0.9 + Math.random() * 1.7,
          });
          continue;
        }
        const ang = -Math.PI / 2 + (Math.random() - 0.5) * 1.5;
        particles.push({
          x: cx + (Math.random() - 0.5) * r * 1.15,
          y: cy - r * (0.55 + Math.random() * 0.4),
          vx: Math.cos(ang) * (6 + Math.random() * 16),
          vy: -(26 + Math.random() * 42),
          life: 0,
          maxLife: 0.8 + Math.random() * 0.9,
          size: 0.9 + Math.random() * 1.7,
        });
      }
      ctx!.save();
      ctx!.globalCompositeOperation = 'lighter';
      for (let i = particles.length - 1; i >= 0; i--) {
        const p = particles[i];
        p.life += dt;
        if (p.life >= p.maxLife) {
          particles.splice(i, 1);
          continue;
        }
        p.vy -= 14 * dt; // 热气流上浮加速
        p.vx += Math.sin((t + i) * 6) * 9 * dt; // 飘摇
        p.x += p.vx * dt;
        p.y += p.vy * dt;
        const lifeT = p.life / p.maxLife;
        const alpha = Math.sin(Math.min(lifeT, 1) * Math.PI) * 0.9;
        const pr = p.size * (1 - lifeT * 0.55);
        const pg = ctx!.createRadialGradient(p.x, p.y, 0, p.x, p.y, pr * 3.2);
        pg.addColorStop(0, rgba([255, 255, 240], alpha));
        pg.addColorStop(0.4, rgba(sparkC, alpha * 0.8));
        pg.addColorStop(1, rgba(sparkC, 0));
        ctx!.fillStyle = pg;
        ctx!.beginPath();
        ctx!.arc(p.x, p.y, pr * 3.2, 0, Math.PI * 2);
        ctx!.fill();
      }
      ctx!.restore();

      // ---- waiting_approval 感叹光标（毛玻璃小徽章，随闪烁脉动） ----
      if (cur.badge > 0.02) {
        const bx = cx + r * 0.92;
        const by = cy - r * 0.98 + bob * 0.4;
        const br = 11 * (1 + Math.sin(t * cur.pulseHz * Math.PI * 2) * 0.1) * cur.badge;
        if (br > 1) {
          ctx!.save();
          ctx!.globalAlpha = cur.badge;
          ctx!.shadowColor = rgba(haloC, 0.65);
          ctx!.shadowBlur = 12;
          ctx!.beginPath();
          ctx!.arc(bx, by, br, 0, Math.PI * 2);
          ctx!.fillStyle = 'rgba(24,24,27,0.82)'; // zinc-900 毛玻璃底
          ctx!.fill();
          ctx!.shadowBlur = 0;
          ctx!.strokeStyle = rgba(haloC, 0.9);
          ctx!.lineWidth = 1.2;
          ctx!.stroke();
          ctx!.fillStyle = rgba(mix(coreC, haloC, 0.35), 1);
          ctx!.font = `700 ${br * 1.25}px system-ui, sans-serif`;
          ctx!.textAlign = 'center';
          ctx!.textBaseline = 'middle';
          ctx!.fillText('!', bx, by + 0.5);
          ctx!.restore();
        }
      }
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
    // size 变化时重建画布；state/burst 经 ref 传入，不重建循环
  }, [size]);

  const boost = () => {
    boostUntilRef.current = performance.now() + 700;
    wakeRef.current?.();
  };

  return (
    <canvas
      ref={canvasRef}
      data-state={state}
      className="ember-canvas"
      style={{ width: size, height: size }}
      role="img"
      aria-label={ariaLabel ?? 'Flint 余烬球'}
      onPointerEnter={boost}
      onPointerDown={boost}
    />
  );
}
