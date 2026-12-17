import type { CSSProperties } from 'react';

interface SkeletonProps {
  width?: number | string;
  height?: number | string;
  radius?: number | string;
  circle?: boolean;
  className?: string;
  style?: CSSProperties;
}

export function Skeleton({
  width = '100%',
  height = 12,
  radius,
  circle = false,
  className = '',
  style,
}: SkeletonProps) {
  const resolvedRadius = circle ? '999px' : (radius ?? 6);
  return (
    <span
      className={`mx-skeleton ${className}`.trim()}
      aria-hidden="true"
      style={{
        width,
        height,
        borderRadius: resolvedRadius,
        flexShrink: circle ? 0 : undefined,
        ...style,
      }}
    />
  );
}

interface SkeletonLinesProps {
  widths: Array<number | string>;
  height?: number;
  gap?: number;
  radius?: number | string;
}

export function SkeletonLines({ widths, height = 11, gap = 7, radius = 5 }: SkeletonLinesProps) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap }}>
      {widths.map((w, idx) => (
        <Skeleton key={idx} width={w} height={height} radius={radius} />
      ))}
    </div>
  );
}
