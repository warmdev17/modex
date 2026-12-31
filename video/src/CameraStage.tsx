import React from 'react';
import {
  AbsoluteFill,
  Easing,
  Img,
  interpolate,
  staticFile,
  useCurrentFrame,
} from 'remotion';

export interface CameraKeyframe {
  /** Normalized progress within the scene [0..1] when the camera begins moving to this target. */
  at: number;
  /** Target X inside the media frame [0..1]. */
  x: number;
  /** Target Y inside the media frame [0..1]. */
  y: number;
  /** Magnification factor (1.0 = full uncropped view). */
  scale: number;
  /** Optional cursor target inside the media frame [0..1]. Defaults to (x, y) when click=true. */
  cursorX?: number;
  cursorY?: number;
  /** Perform a clean cursor click dip + single ripple ring upon arrival. */
  click?: boolean;
  /** Optional callout pill shown in the top corner opposite the scene badge. */
  label?: string;
}

const EASE_STUDIO = Easing.bezier(0.22, 1, 0.36, 1);

export const AmbientBackdrop: React.FC<{ accent?: string }> = ({ accent = '#89b4fa' }) => {
  const frame = useCurrentFrame();
  const dx = Math.sin(frame / 95) * 14;
  const dy = Math.cos(frame / 110) * 12;
  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e', overflow: 'hidden' }}>
      <div
        style={{
          position: 'absolute',
          inset: '-12%',
          transform: `translate3d(${dx.toFixed(2)}px, ${dy.toFixed(2)}px, 0)`,
          willChange: 'transform',
          background: `
            radial-gradient(54% 40% at 82% 14%, ${accent}42 0%, transparent 72%),
            radial-gradient(62% 46% at 16% 86%, rgba(203,166,247,0.30) 0%, transparent 74%),
            radial-gradient(46% 32% at 88% 84%, rgba(166,227,161,0.18) 0%, transparent 74%),
            radial-gradient(34% 26% at 10% 22%, rgba(245,194,231,0.16) 0%, transparent 72%)
          `,
        }}
      />
    </AbsoluteFill>
  );
};

const PointerCursor: React.FC<{ x: number; y: number; clickScale: number; opacity: number }> = ({
  x,
  y,
  clickScale,
  opacity,
}) => {
  if (opacity <= 0.01) return null;
  return (
    <div
      style={{
        position: 'absolute',
        left: x,
        top: y,
        width: 0,
        height: 0,
        pointerEvents: 'none',
        opacity,
        zIndex: 30,
      }}
    >
      <svg
        width="36"
        height="36"
        viewBox="0 0 24 24"
        style={{
          transform: `translate(-3px, -2px) scale(${clickScale})`,
          transformOrigin: '3px 2px',
          filter: 'drop-shadow(0 6px 12px rgba(0,0,0,0.65))',
        }}
      >
        <path
          d="M4.5 3.2L19.2 10.6L12.1 12.7L9.9 19.8L4.5 3.2Z"
          fill="#ffffff"
          stroke="#11111b"
          strokeWidth="1.6"
          strokeLinejoin="round"
        />
      </svg>
    </div>
  );
};

export interface DesktopCameraStageProps {
  src: string;
  altSrc?: string;
  crossfadeAt?: number;
  durationFrames: number;
  canvasW: number;
  canvasH: number;
  boxW: number;
  boxH: number;
  boxLeft: number;
  boxTop: number;
  keyframes: CameraKeyframe[];
  accent?: string;
  /** Optional placement override for the floating action callout pill. */
  labelStyle?: React.CSSProperties;
}

/**
 * Screen-Studio-style camera stage built exclusively for wide Desktop/TUI frames.
 * Moves smoothly with cubic ease-out, never bounces, and locks the vector cursor
 * and click ripple mathematically to the exact zoomed UI button pixel.
 */
export const DesktopCameraStage: React.FC<DesktopCameraStageProps> = ({
  src,
  altSrc,
  crossfadeAt,
  durationFrames,
  boxW,
  boxH,
  boxLeft,
  boxTop,
  keyframes,
  accent = '#89b4fa',
  labelStyle,
}) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const progress = Math.max(0, Math.min(1, frame / safeDur));

  let activeIdx = 0;
  for (let i = 0; i < keyframes.length; i++) {
    if (progress >= keyframes[i].at) activeIdx = i;
  }

  const cur = keyframes[activeIdx] ?? { at: 0, x: 0.5, y: 0.5, scale: 1 };
  const prev = keyframes[Math.max(0, activeIdx - 1)] ?? cur;
  const moveStartFrame = Math.round(cur.at * safeDur);
  const moveLen = Math.max(16, Math.min(34, Math.round(safeDur * 0.14)));
  const tMove =
    activeIdx === 0
      ? 1
      : interpolate(frame - moveStartFrame, [0, moveLen], [0, 1], {
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
          easing: EASE_STUDIO,
        });

  const fx = interpolate(tMove, [0, 1], [prev.x, cur.x]);
  const fy = interpolate(tMove, [0, 1], [prev.y, cur.y]);
  const scale = interpolate(tMove, [0, 1], [prev.scale, cur.scale]);

  // Compute clamped pan inside the framed window so edges never expose empty background
  const rawTx = (0.5 - fx) * boxW * scale;
  const rawTy = (0.5 - fy) * boxH * scale;
  const maxTx = Math.max(0, (boxW * (scale - 1)) / 2);
  const maxTy = Math.max(0, (boxH * (scale - 1)) / 2);
  const tx = Math.max(-maxTx, Math.min(maxTx, rawTx));
  const ty = Math.max(-maxTy, Math.min(maxTy, rawTy));

  // Vector cursor tracks (cursorX, cursorY) independently so it hits exact button pixels even near edges
  const prevCx = prev.cursorX ?? prev.x;
  const prevCy = prev.cursorY ?? prev.y;
  const curCx = cur.cursorX ?? cur.x;
  const curCy = cur.cursorY ?? cur.y;
  const cx = interpolate(tMove, [0, 1], [prevCx, curCx]);
  const cy = interpolate(tMove, [0, 1], [prevCy, curCy]);
  const pointerScreenX = boxLeft + boxW / 2 + (cx - 0.5) * boxW * scale + tx;
  const pointerScreenY = boxTop + boxH / 2 + (cy - 0.5) * boxH * scale + ty;

  const sinceArrival = frame - (moveStartFrame + moveLen);
  const hasCursor = Boolean(cur.click) || (typeof cur.cursorX === 'number' && cur.scale > 1.05);
  const cursorOpacity = hasCursor
    ? interpolate(frame - moveStartFrame, [2, 12], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 0;
  const clickScale =
    Boolean(cur.click) && sinceArrival >= 0 && sinceArrival <= 14
      ? interpolate(sinceArrival, [0, 5, 14], [1, 0.84, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
      : 1;
  const showRipple = Boolean(cur.click) && sinceArrival >= 2 && sinceArrival <= 32;
  const rippleT = showRipple ? (sinceArrival - 2) / 30 : 0;

  let altOpacity = 0;
  if (altSrc && typeof crossfadeAt === 'number') {
    const cfStart = Math.round(crossfadeAt * safeDur);
    altOpacity = interpolate(frame, [cfStart, cfStart + 18], [0, 1], {
      extrapolateLeft: 'clamp',
      extrapolateRight: 'clamp',
      easing: EASE_STUDIO,
    });
  }

  const enterOpacity = interpolate(frame, [0, 10], [0, 1], { extrapolateRight: 'clamp' });
  const exitOpacity = interpolate(frame, [safeDur - 10, safeDur], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  const sceneOpacity = Math.min(enterOpacity, exitOpacity);

  const labelOpacity = cur.label
    ? interpolate(frame - moveStartFrame, [6, 18], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 0;

  return (
    <AbsoluteFill style={{ opacity: sceneOpacity }}>
      <div
        style={{
          position: 'absolute',
          left: boxLeft,
          top: boxTop,
          width: boxW,
          height: boxH,
          borderRadius: 20,
          overflow: 'hidden',
          border: '1.5px solid rgba(205,214,244,0.20)',
          backgroundColor: '#11111b',
          boxShadow: '0 36px 90px -28px rgba(0,0,0,0.85), inset 0 1px 0 rgba(255,255,255,0.14)',
        }}
      >
        <div
          style={{
            width: '100%',
            height: '100%',
            position: 'relative',
            transform: `translate3d(${tx}px, ${ty}px, 0) scale(${scale})`,
            transformOrigin: '50% 50%',
          }}
        >
          <Img
            src={staticFile(src)}
            style={{
              position: 'absolute',
              inset: 0,
              width: '100%',
              height: '100%',
              objectFit: 'contain',
              backgroundColor: '#11111b',
            }}
          />
          {altSrc && altOpacity > 0 && (
            <Img
              src={staticFile(altSrc)}
              style={{
                position: 'absolute',
                inset: 0,
                width: '100%',
                height: '100%',
                objectFit: 'contain',
                backgroundColor: '#11111b',
                opacity: altOpacity,
              }}
            />
          )}
        </div>
      </div>

      {/* Crisp single ripple impact ring */}
      {showRipple && (
        <div
          style={{
            position: 'absolute',
            left: pointerScreenX,
            top: pointerScreenY,
            width: 0,
            height: 0,
            pointerEvents: 'none',
            zIndex: 25,
          }}
        >
          <div
            style={{
              position: 'absolute',
              left: -18 - rippleT * 32,
              top: -18 - rippleT * 32,
              width: 36 + rippleT * 64,
              height: 36 + rippleT * 64,
              borderRadius: '50%',
              border: `2.5px solid ${accent}`,
              opacity: (1 - rippleT) * 0.9,
              boxShadow: `0 0 18px ${accent}66`,
            }}
          />
        </div>
      )}

      <PointerCursor x={pointerScreenX} y={pointerScreenY} clickScale={clickScale} opacity={cursorOpacity} />

      {cur.label && (
        <div
          style={{
            position: 'absolute',
            right: 56,
            top: 38,
            zIndex: 35,
            opacity: labelOpacity,
            transform: `translateY(${interpolate(labelOpacity, [0, 1], [6, 0])}px)`,
            padding: '10px 20px',
            borderRadius: 999,
            background: 'rgba(24,24,37,0.84)',
            border: '1px solid rgba(205,214,244,0.22)',
            color: '#e6ecff',
            fontFamily: 'Archivo, Inter, Roboto, sans-serif',
            fontSize: 20,
            fontWeight: 600,
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.14), 0 14px 30px -12px rgba(0,0,0,0.68)',
            ...labelStyle,
          }}
        >
          <span style={{ width: 9, height: 9, borderRadius: 99, background: accent }} />
          <span>{cur.label}</span>
        </div>
      )}
    </AbsoluteFill>
  );
};

/**
 * Full uncropped portrait phone frame — zero aggressive zooming or side clipping.
 */
export const PhoneFrame: React.FC<{
  src: string;
  altSrc?: string;
  crossfadeAt?: number;
  width: number;
  height: number;
  durationFrames: number;
  accent?: string;
}> = ({ src, altSrc, crossfadeAt, width, height, durationFrames, accent = '#89b4fa' }) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const drift = interpolate(frame, [0, safeDur], [1.0, 1.02], { extrapolateRight: 'clamp' });
  let altOpacity = 0;
  if (altSrc && typeof crossfadeAt === 'number') {
    const cfStart = Math.round(crossfadeAt * safeDur);
    altOpacity = interpolate(frame, [cfStart, cfStart + 20], [0, 1], {
      extrapolateLeft: 'clamp',
      extrapolateRight: 'clamp',
      easing: EASE_STUDIO,
    });
  }
  return (
    <div
      style={{
        width,
        height,
        borderRadius: Math.round(width * 0.115),
        overflow: 'hidden',
        border: `2px solid rgba(205,214,244,0.28)`,
        backgroundColor: '#11111b',
        boxShadow: `0 36px 88px -22px rgba(0,0,0,0.88), 0 0 0 1px ${accent}22, inset 0 1px 0 rgba(255,255,255,0.20)`,
        transform: `scale(${drift})`,
        position: 'relative',
      }}
    >
      <Img
        src={staticFile(src)}
        style={{ position: 'absolute', inset: 0, width: '100%', height: '100%', objectFit: 'cover' }}
      />
      {altSrc && altOpacity > 0 && (
        <Img
          src={staticFile(altSrc)}
          style={{
            position: 'absolute',
            inset: 0,
            width: '100%',
            height: '100%',
            objectFit: 'cover',
            opacity: altOpacity,
          }}
        />
      )}
    </div>
  );
};
