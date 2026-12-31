import React from 'react';
import {
  AbsoluteFill,
  Audio,
  Easing,
  Img,
  Sequence,
  interpolate,
  staticFile,
  useCurrentFrame,
} from 'remotion';

export const FONT = 'Archivo, Inter, Roboto, system-ui, sans-serif';
export const MONO = '"JetBrains Mono", "DejaVu Sans Mono", ui-monospace, monospace';
export const EASE_STUDIO = Easing.bezier(0.22, 1, 0.36, 1);

export type Aspect = '16x9' | '9x16';

export interface TimelineScene {
  id: string;
  badge: string;
  caption: string;
  audioStartSec: number;
  audioEndSec: number;
  startFrame: number;
  durationFrames: number;
}

export interface TrackTimeline {
  lang: 'en' | 'vi';
  direction: 'story' | 'roast' | 'teaser';
  voice: string;
  audioFile: string;
  fps: number;
  durationSec: number;
  totalFrames: number;
  scenes: TimelineScene[];
}

export interface CameraKeyframe {
  at: number;
  x: number;
  y: number;
  scale: number;
  cursorX?: number;
  cursorY?: number;
  click?: boolean;
  label?: string;
}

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

export const BadgePill: React.FC<{ text: string; accent?: string }> = ({ text, accent = '#89b4fa' }) => (
  <div
    style={{
      position: 'absolute',
      left: 56,
      top: 38,
      zIndex: 35,
      padding: '10px 20px',
      borderRadius: 999,
      background: 'rgba(24,24,37,0.84)',
      border: '1px solid rgba(205,214,244,0.18)',
      color: '#cdd6f4',
      fontFamily: FONT,
      fontSize: 20,
      fontWeight: 600,
      display: 'flex',
      alignItems: 'center',
      gap: 10,
      boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.14)',
    }}
  >
    <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 24, height: 24, borderRadius: 6 }} />
    <span style={{ color: accent }}>Modex</span>
    <span style={{ opacity: 0.4 }}>·</span>
    <span>{text}</span>
  </div>
);

export const PortraitHeader: React.FC<{ badge: string; headline: string; accent?: string }> = ({
  badge,
  headline,
  accent = '#89b4fa',
}) => {
  const frame = useCurrentFrame();
  const op = interpolate(frame, [0, 8], [0, 1], { extrapolateRight: 'clamp' });
  const ty = interpolate(frame, [0, 12], [12, 0], { extrapolateRight: 'clamp', easing: EASE_STUDIO });
  return (
    <div
      style={{
        position: 'absolute',
        left: 56,
        right: 56,
        top: 132,
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        textAlign: 'center',
        gap: 14,
        opacity: op,
        transform: `translateY(${ty}px)`,
        zIndex: 35,
      }}
    >
      <div
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 10,
          padding: '8px 20px',
          borderRadius: 999,
          background: 'rgba(24,24,37,0.84)',
          border: `1px solid ${accent}66`,
          color: accent,
          fontFamily: FONT,
          fontSize: 22,
          fontWeight: 700,
        }}
      >
        <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 22, height: 22, borderRadius: 5 }} />
        <span>{badge}</span>
      </div>
      <div
        style={{
          color: '#e6ecff',
          fontFamily: FONT,
          fontSize: 48,
          fontWeight: 700,
          lineHeight: 1.12,
          letterSpacing: '-0.025em',
          whiteSpace: 'pre-line',
        }}
      >
        {headline}
      </div>
    </div>
  );
};

export const CaptionBar: React.FC<{
  caption: string;
  durationFrames: number;
  aspect: Aspect;
}> = ({ caption, durationFrames, aspect }) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const fadeIn = interpolate(frame, [0, 8], [0, 1], { extrapolateRight: 'clamp' });
  const fadeOut = interpolate(frame, [safeDur - 8, safeDur], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  if (aspect === '9x16') {
    return (
      <div
        style={{
          position: 'absolute',
          left: 64,
          right: 110,
          top: 1560,
          display: 'flex',
          justifyContent: 'center',
          opacity: Math.min(fadeIn, fadeOut),
          zIndex: 40,
          pointerEvents: 'none',
        }}
      >
        <div
          style={{
            padding: '16px 26px',
            borderRadius: 18,
            background: 'rgba(17,17,27,0.88)',
            border: '1px solid rgba(205,214,244,0.18)',
            color: '#f0f4ff',
            fontFamily: FONT,
            fontSize: 29,
            lineHeight: 1.32,
            fontWeight: 600,
            textAlign: 'center',
            boxShadow: '0 14px 28px -10px rgba(0,0,0,0.72)',
          }}
        >
          {caption}
        </div>
      </div>
    );
  }
  return (
    <div
      style={{
        position: 'absolute',
        left: 0,
        right: 0,
        bottom: 28,
        display: 'flex',
        justifyContent: 'center',
        opacity: Math.min(fadeIn, fadeOut),
        padding: '0 80px',
        pointerEvents: 'none',
        zIndex: 40,
      }}
    >
      <div
        style={{
          maxWidth: 1520,
          padding: '12px 26px',
          borderRadius: 16,
          background: 'rgba(17,17,27,0.86)',
          border: '1px solid rgba(205,214,244,0.16)',
          color: '#e6ecff',
          fontFamily: FONT,
          fontSize: 24,
          lineHeight: 1.38,
          fontWeight: 500,
          textAlign: 'center',
          boxShadow: '0 12px 26px -10px rgba(0,0,0,0.7)',
        }}
      >
        {caption}
      </div>
    </div>
  );
};

export const KineticTitleCard: React.FC<{
  aspect: Aspect;
  eyebrow: string;
  headline: string;
  subline?: string;
  chips?: Array<{ label: string; color?: string; strike?: boolean }>;
  accent?: string;
  durationFrames: number;
  sfx?: 'whoosh' | 'chime' | 'none';
}> = ({ aspect, eyebrow, headline, subline, chips, accent = '#89b4fa', durationFrames, sfx = 'whoosh' }) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const enter = interpolate(frame, [0, 14], [0, 1], { extrapolateRight: 'clamp', easing: EASE_STUDIO });
  const exit = interpolate(frame, [safeDur - 8, safeDur], [1, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const scale = interpolate(frame, [0, 16], [0.94, 1], { extrapolateRight: 'clamp', easing: EASE_STUDIO });
  const isPort = aspect === '9x16';

  return (
    <AbsoluteFill
      style={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        padding: isPort ? '120px 64px 280px' : '60px 110px 110px',
        textAlign: 'center',
        opacity: Math.min(enter, exit),
        transform: `scale(${scale})`,
      }}
    >
      {sfx === 'whoosh' && (
        <Sequence from={0} durationInFrames={10}>
          <Audio src={staticFile('audio/sfx-whoosh.wav')} volume={0.34} />
        </Sequence>
      )}
      {sfx === 'chime' && (
        <Sequence from={0} durationInFrames={18}>
          <Audio src={staticFile('audio/sfx-chime.wav')} volume={0.48} />
        </Sequence>
      )}

      <div
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 10,
          padding: isPort ? '10px 24px' : '9px 22px',
          borderRadius: 999,
          background: `${accent}20`,
          border: `1.5px solid ${accent}66`,
          color: accent,
          fontFamily: FONT,
          fontSize: isPort ? 24 : 21,
          fontWeight: 700,
          letterSpacing: '0.07em',
          textTransform: 'uppercase',
          marginBottom: isPort ? 30 : 24,
        }}
      >
        <Img src={staticFile('icons/modex-mark.svg')} style={{ width: isPort ? 26 : 24, height: isPort ? 26 : 24, borderRadius: 6 }} />
        <span>{eyebrow}</span>
      </div>

      <h1
        style={{
          margin: 0,
          color: '#f0f4ff',
          fontFamily: FONT,
          fontSize: isPort ? 78 : 96,
          fontWeight: 800,
          lineHeight: 1.04,
          letterSpacing: '-0.035em',
          whiteSpace: 'pre-line',
        }}
      >
        {headline}
      </h1>

      {subline && (
        <p
          style={{
            margin: isPort ? '26px 0 0' : '22px 0 0',
            color: '#bac2de',
            fontFamily: FONT,
            fontSize: isPort ? 32 : 30,
            lineHeight: 1.38,
            maxWidth: isPort ? 860 : 1220,
            whiteSpace: 'pre-line',
          }}
        >
          {subline}
        </p>
      )}

      {chips && chips.length > 0 && (
        <div
          style={{
            marginTop: isPort ? 44 : 36,
            display: 'flex',
            flexDirection: isPort ? 'column' : 'row',
            flexWrap: 'wrap',
            justifyContent: 'center',
            alignItems: 'center',
            gap: isPort ? 16 : 14,
          }}
        >
          {chips.map((c, idx) => {
            const delay = 6 + idx * 7;
            const cOp = interpolate(frame - delay, [0, 9], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
            const cY = interpolate(frame - delay, [0, 10], [18, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp', easing: EASE_STUDIO });
            const tint = c.color || accent;
            return (
              <div
                key={c.label}
                style={{
                  opacity: cOp,
                  transform: `translateY(${cY}px)`,
                  padding: isPort ? '16px 30px' : '12px 24px',
                  borderRadius: 999,
                  background: 'rgba(24,24,37,0.88)',
                  border: `1.5px solid ${tint}77`,
                  color: c.strike ? '#f38ba8' : '#e6ecff',
                  textDecoration: c.strike && frame > safeDur * 0.62 ? 'line-through' : 'none',
                  fontFamily: FONT,
                  fontSize: isPort ? 30 : 23,
                  fontWeight: 700,
                  boxShadow: '0 12px 26px -12px rgba(0,0,0,0.72)',
                }}
              >
                {c.label}
              </div>
            );
          })}
        </div>
      )}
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
          filter: 'drop-shadow(0 4px 8px rgba(0,0,0,0.65))',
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
  aspect: Aspect;
  keyframes: CameraKeyframe[];
  accent?: string;
  labelStyle?: React.CSSProperties;
  isTui?: boolean;
}

export const DesktopCameraStage: React.FC<DesktopCameraStageProps> = ({
  src,
  altSrc,
  crossfadeAt,
  durationFrames,
  aspect,
  keyframes,
  accent = '#89b4fa',
  labelStyle,
  isTui = false,
}) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const progress = Math.max(0, Math.min(1, frame / safeDur));

  const isPort = aspect === '9x16';
  const boxW = isPort ? 968 : isTui ? 1440 : 1380;
  const boxH = isPort ? (isTui ? 551 : 578) : isTui ? 820 : 824;
  const boxLeft = isPort ? 56 : isTui ? 240 : 270;
  const boxTop = isPort ? 620 : isTui ? 102 : 100;

  let activeIdx = 0;
  for (let i = 0; i < keyframes.length; i++) {
    if (progress >= keyframes[i].at) activeIdx = i;
  }

  const cur = keyframes[activeIdx] ?? { at: 0, x: 0.5, y: 0.5, scale: 1 };
  const prev = keyframes[Math.max(0, activeIdx - 1)] ?? cur;
  const moveStartFrame = Math.round(cur.at * safeDur);
  const moveLen = Math.max(12, Math.min(28, Math.round(safeDur * 0.14)));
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

  const rawTx = (0.5 - fx) * boxW * scale;
  const rawTy = (0.5 - fy) * boxH * scale;
  const maxTx = Math.max(0, (boxW * (scale - 1)) / 2);
  const maxTy = Math.max(0, (boxH * (scale - 1)) / 2);
  const tx = Math.max(-maxTx, Math.min(maxTx, rawTx));
  const ty = Math.max(-maxTy, Math.min(maxTy, rawTy));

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
    ? interpolate(frame - moveStartFrame, [2, 10], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 0;
  const clickScale =
    Boolean(cur.click) && sinceArrival >= 0 && sinceArrival <= 12
      ? interpolate(sinceArrival, [0, 4, 12], [1, 0.84, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
      : 1;
  const showRipple = Boolean(cur.click) && sinceArrival >= 2 && sinceArrival <= 28;
  const rippleT = showRipple ? (sinceArrival - 2) / 26 : 0;

  let altOpacity = 0;
  if (altSrc && typeof crossfadeAt === 'number') {
    const cfStart = Math.round(crossfadeAt * safeDur);
    altOpacity = interpolate(frame, [cfStart, cfStart + 14], [0, 1], {
      extrapolateLeft: 'clamp',
      extrapolateRight: 'clamp',
      easing: EASE_STUDIO,
    });
  }

  const enterOpacity = interpolate(frame, [0, 7], [0, 1], { extrapolateRight: 'clamp' });
  const exitOpacity = interpolate(frame, [safeDur - 7, safeDur], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  const sceneOpacity = Math.min(enterOpacity, exitOpacity);

  const labelOpacity = cur.label
    ? interpolate(frame - moveStartFrame, [4, 14], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 0;

  const defaultLabelStyle: React.CSSProperties = isPort
    ? { right: 56, top: 440, fontSize: 22 }
    : { right: 56, top: 38, fontSize: 20 };

  return (
    <AbsoluteFill style={{ opacity: sceneOpacity }}>
      {/* Tactile click SFX locked to exact cursor arrival frame */}
      {keyframes.map((kf, idx) => {
        if (!kf.click) return null;
        const startF = Math.round(kf.at * safeDur) + moveLen + 2;
        if (startF >= safeDur) return null;
        return (
          <Sequence key={`click-${idx}`} from={startF} durationInFrames={6}>
            <Audio src={staticFile('audio/sfx-click.wav')} volume={0.52} />
          </Sequence>
        );
      })}

      <div
        style={{
          position: 'absolute',
          left: boxLeft,
          top: boxTop,
          width: boxW,
          height: boxH,
          borderRadius: 20,
          overflow: 'hidden',
          border: '1.5px solid rgba(205,214,244,0.22)',
          backgroundColor: '#11111b',
          boxShadow: '0 18px 38px -12px rgba(0,0,0,0.75), inset 0 1px 0 rgba(255,255,255,0.14)',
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
              left: -18 - rippleT * 30,
              top: -18 - rippleT * 30,
              width: 36 + rippleT * 60,
              height: 36 + rippleT * 60,
              borderRadius: '50%',
              border: `2.5px solid ${accent}`,
              opacity: (1 - rippleT) * 0.92,
              boxShadow: `0 0 14px ${accent}66`,
            }}
          />
        </div>
      )}

      <PointerCursor x={pointerScreenX} y={pointerScreenY} clickScale={clickScale} opacity={cursorOpacity} />

      {cur.label && (
        <div
          style={{
            position: 'absolute',
            zIndex: 35,
            opacity: labelOpacity,
            transform: `translateY(${interpolate(labelOpacity, [0, 1], [6, 0])}px)`,
            padding: '10px 20px',
            borderRadius: 999,
            background: 'rgba(24,24,37,0.86)',
            border: '1px solid rgba(205,214,244,0.22)',
            color: '#e6ecff',
            fontFamily: FONT,
            fontWeight: 600,
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.14), 0 10px 22px -10px rgba(0,0,0,0.68)',
            ...defaultLabelStyle,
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
    altOpacity = interpolate(frame, [cfStart, cfStart + 16], [0, 1], {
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
        border: '2px solid rgba(205,214,244,0.28)',
        backgroundColor: '#11111b',
        boxShadow: `0 18px 40px -14px rgba(0,0,0,0.78), 0 0 0 1px ${accent}22, inset 0 1px 0 rgba(255,255,255,0.18)`,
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

export const MicDropOutro: React.FC<{
  aspect: Aspect;
  lang: 'en' | 'vi';
  durationFrames: number;
  headline?: string;
  subline?: string;
  showRelay?: boolean;
}> = ({ aspect, lang, durationFrames, headline, subline, showRelay = true }) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const enter = interpolate(frame, [0, 12], [0, 1], { extrapolateRight: 'clamp', easing: EASE_STUDIO });
  const isPort = aspect === '9x16';
  return (
    <AbsoluteFill
      style={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        padding: isPort ? '120px 64px 280px' : '50px 96px 100px',
        opacity: enter,
      }}
    >
      <Sequence from={0} durationInFrames={18}>
        <Audio src={staticFile('audio/sfx-chime.wav')} volume={0.48} />
      </Sequence>

      {showRelay && !isPort && (
        <div style={{ display: 'flex', flexDirection: 'row', gap: 28, marginBottom: 34 }}>
          <div style={{ width: 520, height: 325, borderRadius: 16, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.2)', boxShadow: '0 16px 34px -12px rgba(0,0,0,0.75)' }}>
            <Img src={staticFile('screens/relay_glass_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
          </div>
          <div style={{ width: 520, height: 325, borderRadius: 16, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.2)', boxShadow: '0 16px 34px -12px rgba(0,0,0,0.75)' }}>
            <Img src={staticFile('screens/relay_account_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
          </div>
        </div>
      )}

      {showRelay && isPort && (
        <div style={{ width: 880, height: 550, borderRadius: 20, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.22)', boxShadow: '0 16px 34px -12px rgba(0,0,0,0.75)', marginBottom: 42 }}>
          <Img src={staticFile('screens/relay_glass_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
        </div>
      )}

      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          textAlign: 'center',
          padding: isPort ? '34px 38px' : '28px 54px',
          borderRadius: 26,
          background: 'rgba(24,24,37,0.88)',
          border: '1.5px solid rgba(166,227,161,0.36)',
          boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.14), 0 18px 36px -14px rgba(0,0,0,0.78)',
          transform: `scale(${interpolate(frame, [0, safeDur * 0.25], [0.95, 1], { extrapolateRight: 'clamp', easing: EASE_STUDIO })})`,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 14, marginBottom: 12 }}>
          <Img src={staticFile('icons/modex-mark.svg')} style={{ width: isPort ? 52 : 44, height: isPort ? 52 : 44, borderRadius: 12 }} />
          <span style={{ color: '#a6e3a1', fontFamily: FONT, fontSize: isPort ? 30 : 24, fontWeight: 700, letterSpacing: '0.06em', textTransform: 'uppercase' }}>
            {lang === 'vi' ? '$0 · Mã nguồn mở AGPLv3' : '$0 · Open Source AGPLv3'}
          </span>
        </div>
        <div style={{ color: '#f0f4ff', fontFamily: FONT, fontSize: isPort ? 52 : 46, fontWeight: 800, letterSpacing: '-0.03em', lineHeight: 1.08 }}>
          {headline || 'Modex v0.2.0-beta.1'}
        </div>
        <div style={{ color: '#bac2de', fontFamily: FONT, fontSize: isPort ? 26 : 22, marginTop: 8, marginBottom: 20 }}>
          {subline || (lang === 'vi' ? 'Không thuê cloud · Không giữ API key · Chạy trên máy bạn' : 'No cloud lock-in · No hosted keys · Strictly BYO Host')}
        </div>
        <div
          style={{
            padding: isPort ? '14px 26px' : '12px 26px',
            borderRadius: 14,
            background: 'rgba(17,17,27,0.92)',
            border: '1px solid rgba(137,180,250,0.38)',
            color: '#a6e3a1',
            fontFamily: MONO,
            fontSize: isPort ? 25 : 22,
            marginBottom: 18,
          }}
        >
          curl -fsSL https://modex.io.vn/install.sh | sh
        </div>
        <div style={{ padding: isPort ? '12px 38px' : '10px 32px', borderRadius: 999, background: '#89b4fa', color: '#11111b', fontFamily: FONT, fontSize: isPort ? 29 : 23, fontWeight: 800 }}>
          modex.io.vn
        </div>
      </div>
    </AbsoluteFill>
  );
};
