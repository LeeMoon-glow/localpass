import { useId } from 'react';

/**
 * 应用标识：与 build/appicon.svg 同一套几何。
 * 盾牌 + 锁孔挖空，锁孔透出底板渐变，保证与 Dock 图标完全一致。
 */
export default function BrandMark({
  size = 30,
  title = 'LocalPass',
  decorative = false,
}: {
  size?: number;
  title?: string;
  decorative?: boolean;
}) {
  const uid = useId().replace(/:/g, '');
  const gBg = `bm-bg-${uid}`;
  const gShield = `bm-shield-${uid}`;
  const mKey = `bm-key-${uid}`;

  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 1024 1024"
      role={decorative ? undefined : 'img'}
      aria-label={decorative ? undefined : title}
      aria-hidden={decorative || undefined}
      focusable="false"
    >
      <defs>
        <linearGradient id={gBg} x1="0.08" y1="0" x2="0.92" y2="1">
          <stop offset="0" stopColor="#4C81F8" />
          <stop offset="0.46" stopColor="#2563EB" />
          <stop offset="1" stopColor="#0F2A70" />
        </linearGradient>
        <linearGradient id={gShield} x1="0.5" y1="0" x2="0.5" y2="1">
          <stop offset="0" stopColor="#FFFFFF" />
          <stop offset="0.68" stopColor="#F2F6FF" />
          <stop offset="1" stopColor="#E2EAF9" />
        </linearGradient>
        <mask id={mKey}>
          <rect width="1024" height="1024" fill="#FFFFFF" />
          <g transform="translate(512 500) scale(1.1) translate(-512 -500)">
            <circle cx="512" cy="444" r="100" fill="#000000" />
            <path
              d="M 512 416 C 552 416 570 450 566 484 L 574 634
                 A 62 62 0 0 1 450 634 L 458 484
                 C 454 450 472 416 512 416 Z"
              fill="#000000"
            />
          </g>
        </mask>
      </defs>

      <rect x="40" y="40" width="944" height="944" rx="224" fill={`url(#${gBg})`} />
      <path
        d="M 512 170 L 704 170 A 104 104 0 0 1 808 274 L 808 330
           C 808 662 706 814 512 892 C 318 814 216 662 216 330
           L 216 274 A 104 104 0 0 1 320 170 Z"
        fill={`url(#${gShield})`}
        mask={`url(#${mKey})`}
      />
    </svg>
  );
}
