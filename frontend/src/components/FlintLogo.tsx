import { useId, useState } from 'react';
import { cn } from '@/lib/utils';

interface FlintLogoProps {
  className?: string;
  /** 开启常态微光闪烁（适用于顶栏与欢迎页大 Logo） */
  animated?: boolean;
  /** 活跃思考/流式生成态，火花加速脉动并发出暖琥珀光晕 */
  active?: boolean;
  /** 点击触发燧石星芒迸发交互动效 */
  interactive?: boolean;
  onClick?: () => void;
}

export function FlintLogo({
  className,
  animated = false,
  active = false,
  interactive = false,
  onClick,
}: FlintLogoProps) {
  const uid = useId().replace(/:/g, '');
  const idSpark = `${uid}-spark`;
  const [burstKey, setBurstKey] = useState(0);

  const triggerBurst = () => {
    if (interactive || onClick) {
      setBurstKey((k) => k + 1);
      onClick?.();
    }
  };

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 64 64"
      fill="none"
      aria-label="Flintway"
      onClick={interactive || onClick ? triggerBurst : undefined}
      className={cn(
        'fw-logo-svg shrink-0 overflow-visible select-none transition-transform duration-300 ease-out',
        (interactive || onClick) && 'cursor-pointer active:scale-95',
        className
      )}
    >
      <defs>
        <linearGradient id={idSpark} x1="38" y1="10" x2="58" y2="30" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#f59e0b" />
          <stop offset="55%" stopColor="#d97757" />
          <stop offset="100%" stopColor="#c96442" />
        </linearGradient>
      </defs>

      {/* 点击触发的星芒涟漪扩散环 */}
      {burstKey > 0 && (
        <g key={burstKey} className="pointer-events-none">
          <circle
            cx="47"
            cy="19"
            r="10"
            stroke="var(--accent)"
            strokeWidth="1.9"
            className="fw-logo-burst-ring"
          />
          <g className="fw-logo-burst-rays" stroke="var(--accent)" strokeWidth="1.9" strokeLinecap="round">
            <line x1="47" y1="4" x2="47" y2="8" />
            <line x1="58" y1="9" x2="55.2" y2="11.8" />
            <line x1="61" y1="19" x2="57" y2="19" />
            <line x1="57.5" y1="29.5" x2="54.8" y2="26.8" />
            <line x1="36.5" y1="9" x2="39.3" y2="11.8" />
          </g>
        </g>
      )}

      {/* 纯线性无边框燧石轮廓（悬停时触发线性描边重绘） */}
      <g
        className={cn(
          animated && 'fw-logo-shard',
          burstKey > 0 && 'fw-logo-shard-pop'
        )}
        key={`shard-${burstKey}`}
      >
        <path
          d="M28 8L12 24L18 51L31 56L45 45L43 33L36 29L42 21L28 8Z"
          pathLength={100}
          stroke="currentColor"
          strokeWidth="2.6"
          strokeLinecap="round"
          strokeLinejoin="round"
          className="fw-logo-path fw-logo-outline"
        />
        <path
          d="M28 8L29.5 31L31 56"
          pathLength={100}
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
          strokeOpacity="0.55"
          className="fw-logo-path fw-logo-ridge-1"
        />
        <path
          d="M12 24L29.5 31L36 29"
          pathLength={100}
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
          strokeOpacity="0.45"
          className="fw-logo-path fw-logo-ridge-2"
        />
      </g>

      {/* 纯线性火石星芒 */}
      <g
        key={`spark-${burstKey}`}
        className={cn(
          'fw-logo-spark',
          burstKey > 0 && 'fw-logo-spark-burst',
          active && 'fw-logo-spark-active',
          !active && animated && burstKey === 0 && 'fw-logo-spark-idle'
        )}
      >
        <path
          d="M47 9.5L49.4 16.6L56.5 19L49.4 21.4L47 28.5L44.6 21.4L37.5 19L44.6 16.6L47 9.5Z"
          pathLength={100}
          stroke={`url(#${idSpark})`}
          strokeWidth="2.3"
          strokeLinecap="round"
          strokeLinejoin="round"
          className="fw-logo-path fw-logo-spark-path"
        />
      </g>
    </svg>
  );
}
