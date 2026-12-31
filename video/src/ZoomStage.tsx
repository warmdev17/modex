import React from 'react';
import {
  AbsoluteFill,
  Img,
  interpolate,
  spring,
  staticFile,
  useCurrentFrame,
  useVideoConfig,
} from 'remotion';

export interface FocusStop {
  /** Normalized progress within the scene [0..1] when the camera begins moving here. */
  at: number;
  /** Target X inside the media frame [0..1]. */
  x: number;
  /** Target Y inside the media frame [0..1]. */
  y: number;
  /** Zoom magnification factor (1.0 = full frame). */
  scale: number;
  /** Optional click/tap ripple pulse when arriving at this stop. */
  click?: boolean;
  /** Optional floating glass pill label describing this zoomed action. */
  label?: string;
}

interface ZoomStageProps {
  src: string;
  aspect: 'landscape' | 'portrait';
  durationFrames: number;
  stops: FocusStop[];
  /** Secondary media frame to crossfade to at `crossfadeAt` (0..1) inside the scene. */
  altSrc?: string;
  crossfadeAt?: number;
  /** Optional override for left offset of the container on the 1920px canvas. */
  boxLeftOverride?: number;
  /** Optional window/device subtitle on the bezel. */
  title?: string;
  accent?: string;
}

export const AmbientAura: React.FC<{ accent?: string }> = ({ accent = '#89b4fa' }) => {
  const frame = useCurrentFrame();
  const driftA = Math.sin(frame / 70) * 24;
  const driftB = Math.cos(frame / 85) * 20;
  return (
    <AbsoluteFill
      style={{
        backgroundColor: '#1e1e2e',
        overflow: 'hidden',
      }}
    >
      <div
        style={{
          position: 'absolute',
          inset: '-15%',
          background: `
            radial-gradient(56% 42% at ${82 + driftA * 0.12}% ${14 + driftB * 0.1}%, ${accent}47 0%, transparent 70%),
            radial-gradient(64% 46% at ${16 - driftA * 0.1}% ${86 - driftB * 0.1}%, rgba(203,166,247,0.34) 0%, transparent 72%),
            radial-gradient(48% 34% at ${88 - driftB * 0.1}% ${84 + driftA * 0.08}%, rgba(166,227,161,0.20) 0%, transparent 72%),
            radial-gradient(36% 28% at 10% 24%, rgba(245,194,231,0.18) 0%, transparent 72%)
          `,
        }}
      />
    </AbsoluteFill>
  );
};

export const ZoomStage: React.FC<ZoomStageProps> = ({
  src,
  aspect,
  durationFrames,
  stops,
  altSrc,
  crossfadeAt,
  boxLeftOverride,
  accent = '#89b4fa',
}) => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  const progress = Math.max(0, Math.min(1, frame / Math.max(1, durationFrames)));

  // Determine active stop index & interpolate camera with damped spring transitions
  let activeIdx = 0;
  for (let i = 0; i < stops.length; i++) {
    if (progress >= stops[i].at) activeIdx = i;
  }

  const cur = stops[activeIdx] ?? { at: 0, x: 0.5, y: 0.5, scale: 1 };
  const prev = stops[Math.max(0, activeIdx - 1)] ?? cur;
  const startFrame = Math.round(cur.at * durationFrames);
  const moveSpring =
    activeIdx === 0
      ? 1
      : spring({
          frame: Math.max(0, frame - startFrame),
          fps,
          config: { damping: 20, stiffness: 90, mass: 0.9 },
        });

  const fx = interpolate(moveSpring, [0, 1], [prev.x, cur.x]);
  const fy = interpolate(moveSpring, [0, 1], [prev.y, cur.y]);
  const scale = interpolate(moveSpring, [0, 1], [prev.scale, cur.scale]);

  // Frame entrance fade + gentle scale settle
  const enterOpacity = interpolate(frame, [0, 12], [0, 1], { extrapolateRight: 'clamp' });
  const exitOpacity = interpolate(frame, [durationFrames - 10, durationFrames], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  const opacity = Math.min(enterOpacity, exitOpacity);

  // Dimensions of the unzoomed media container inside the 1920x1080 canvas
  // Clear of top pills (y <= 88) and bottom CaptionBar (y >= 950)
  const boxW = aspect === 'portrait' ? 392 : 1480;
  const boxH = aspect === 'portrait' ? 820 : 820;
  const topOffset = 104;
  const boxLeft = boxLeftOverride ?? (1920 - boxW) / 2;

  // Pan so normalized (fx, fy) moves smoothly toward container center
  const rawTx = (0.5 - fx) * boxW * scale;
  const rawTy = (0.5 - fy) * boxH * scale;
  const maxTx = Math.max(0, (boxW * (scale - 1)) / 2);
  const maxTy = Math.max(0, (boxH * (scale - 1)) / 2);
  const tx = Math.max(-maxTx, Math.min(maxTx, rawTx));
  const ty = Math.max(-maxTy, Math.min(maxTy, rawTy));

  // Crossfade opacity for optional secondary image
  let altOpacity = 0;
  if (altSrc && typeof crossfadeAt === 'number') {
    const cfFrame = Math.round(crossfadeAt * durationFrames);
    altOpacity = interpolate(frame, [cfFrame, cfFrame + 16], [0, 1], {
      extrapolateLeft: 'clamp',
      extrapolateRight: 'clamp',
    });
  }

  // Click / touch ripple right after camera settles
  const sinceStop = frame - startFrame;
  const showRipple = Boolean(cur.click) && sinceStop >= 10 && sinceStop <= 48;
  const rippleT = showRipple ? (sinceStop - 10) / 38 : 0;
  const pointerX = boxLeft + boxW / 2 + (fx - 0.5) * boxW * scale + tx;
  const pointerY = topOffset + boxH / 2 + (fy - 0.5) * boxH * scale + ty;

  const pillOpacity = cur.label
    ? interpolate(sinceStop, [6, 18], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 0;

  return (
    <AbsoluteFill style={{ opacity }}>
      <div
        style={{
          position: 'absolute',
          left: boxLeft,
          top: topOffset,
          width: boxW,
          height: boxH,
          borderRadius: aspect === 'portrait' ? 42 : 22,
          overflow: 'hidden',
          border: '1.5px solid rgba(205,214,244,0.22)',
          backgroundColor: 'rgba(17,17,27,0.85)',
          boxShadow: `0 36px 90px -28px rgba(0,0,0,0.82), inset 0 1px 0 rgba(255,255,255,0.16)`,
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
              objectFit: 'cover',
              objectPosition: 'center center',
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
                objectFit: 'cover',
                objectPosition: 'center center',
                opacity: altOpacity,
              }}
            />
          )}
        </div>
      </div>

      {/* Crisp pointer / touch ring tracking the zoomed focus point */}
      {showRipple && (
        <div
          style={{
            position: 'absolute',
            left: pointerX,
            top: pointerY,
            width: 0,
            height: 0,
            pointerEvents: 'none',
          }}
        >
          <div
            style={{
              position: 'absolute',
              left: -26 - rippleT * 36,
              top: -26 - rippleT * 36,
              width: 52 + rippleT * 72,
              height: 52 + rippleT * 72,
              borderRadius: '50%',
              border: `3px solid ${accent}`,
              opacity: 1 - rippleT,
              boxShadow: `0 0 22px ${accent}88`,
            }}
          />
          <div
            style={{
              position: 'absolute',
              left: -10,
              top: -10,
              width: 20,
              height: 20,
              borderRadius: '50%',
              background: '#ffffff',
              border: `3px solid ${accent}`,
              opacity: interpolate(rippleT, [0, 0.75, 1], [1, 1, 0]),
            }}
          />
        </div>
      )}

      {/* Floating glass callout describing the current zoomed interaction */}
      {cur.label && (
        <div
          style={{
            position: 'absolute',
            right: 56,
            top: 40,
            zIndex: 10,
            opacity: pillOpacity,
            transform: `translateY(${interpolate(pillOpacity, [0, 1], [8, 0])}px)`,
            padding: '10px 20px',
            borderRadius: 999,
            background: 'rgba(24,24,37,0.82)',
            border: '1px solid rgba(205,214,244,0.22)',
            color: '#cdd6f4',
            fontFamily: 'Archivo, Inter, Roboto, sans-serif',
            fontSize: 20,
            fontWeight: 600,
            letterSpacing: '-0.01em',
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.14), 0 16px 36px -14px rgba(0,0,0,0.68)',
          }}
        >
          <span style={{ width: 10, height: 10, borderRadius: 99, background: accent }} />
          <span>{cur.label}</span>
        </div>
      )}
    </AbsoluteFill>
  );
};
