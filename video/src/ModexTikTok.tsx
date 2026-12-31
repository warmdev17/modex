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
import { AmbientBackdrop, CameraKeyframe, DesktopCameraStage, PhoneFrame } from './CameraStage';
import type { LangTimeline } from './ModexDemo';

const FONT = 'Archivo, Inter, Roboto, system-ui, sans-serif';
const EASE_OUT = Easing.bezier(0.22, 1, 0.36, 1);

const TopHeader: React.FC<{ badge: string; headline: string; accent?: string }> = ({
  badge,
  headline,
  accent = '#89b4fa',
}) => {
  const frame = useCurrentFrame();
  const op = interpolate(frame, [0, 10], [0, 1], { extrapolateRight: 'clamp' });
  const ty = interpolate(frame, [0, 14], [14, 0], { extrapolateRight: 'clamp', easing: EASE_OUT });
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
          background: 'rgba(24,24,37,0.82)',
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

// TikTok / Reels / Shorts safe zone: keep captions well above bottom UI (y ≈ 1530..1690)
const TikTokCaption: React.FC<{ caption: string; durationFrames: number }> = ({ caption, durationFrames }) => {
  const frame = useCurrentFrame();
  const fadeIn = interpolate(frame, [0, 8], [0, 1], { extrapolateRight: 'clamp' });
  const fadeOut = interpolate(frame, [durationFrames - 8, durationFrames], [1, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  return (
    <div
      style={{
        position: 'absolute',
        left: 64,
        right: 110, // clear of right-side TikTok action buttons
        top: 1560,
        display: 'flex',
        justifyContent: 'center',
        opacity: Math.min(fadeIn, fadeOut),
        zIndex: 40,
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
          fontSize: 30,
          lineHeight: 1.32,
          fontWeight: 600,
          textAlign: 'center',
          boxShadow: '0 16px 36px -14px rgba(0,0,0,0.8)',
        }}
      >
        {caption}
      </div>
    </div>
  );
};

const TikTokHook: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const rise = interpolate(frame, [0, 20], [26, 0], { extrapolateRight: 'clamp', easing: EASE_OUT });
  const agents = [
    { name: 'Codex', icon: 'icons/codex.svg' },
    { name: 'Claude', icon: 'icons/claude.svg' },
    { name: 'OpenCode', icon: 'icons/opencode.svg' },
    { name: 'Agy', icon: 'icons/antigravity.svg' },
  ];
  return (
    <AbsoluteFill>
      <TopHeader
        badge="Modex v0.2.0-beta.1"
        headline={lang === 'vi' ? 'AI code kẹt khi ra ngoài?' : 'Agent stuck while away?'}
      />
      <div style={{ position: 'absolute', left: 0, right: 0, top: 340, display: 'flex', justifyContent: 'center', gap: 12 }}>
        {agents.map((a) => (
          <div
            key={a.name}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '8px 16px',
              borderRadius: 999,
              background: 'rgba(24,24,37,0.82)',
              border: '1px solid rgba(205,214,244,0.18)',
              color: '#cdd6f4',
              fontFamily: FONT,
              fontSize: 21,
              fontWeight: 600,
            }}
          >
            <Img src={staticFile(a.icon)} style={{ width: 20, height: 20 }} />
            <span>{a.name}</span>
          </div>
        ))}
      </div>
      <div style={{ position: 'absolute', left: 265, top: 430, transform: `translateY(${rise}px)` }}>
        <PhoneFrame src="screens/android_glass_chat_dark.png" width={500} height={1055} durationFrames={durationFrames} />
      </div>
    </AbsoluteFill>
  );
};

export const ModexTikTok: React.FC<{ timeline: LangTimeline }> = ({ timeline }) => {
  const frame = useCurrentFrame();
  const progressPct = (frame / Math.max(1, timeline.totalFrames - 1)) * 100;
  const lang = timeline.lang;

  // Purposeful Desktop zoom inside 9:16 portrait window (968×578 centered at y=620)
  const orchestratorStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.22, x: 0.55, y: 0.19, scale: 1.80, label: lang === 'vi' ? '4 vai trò · Worktree' : '4 roles · Worktree' },
    { at: 0.60, x: 0.85, y: 0.42, scale: 1.96, cursorX: 0.92, cursorY: 0.439, click: true, label: lang === 'vi' ? 'Duyệt 1 chạm' : '1-tap Approve' },
  ];

  const computerStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.16, x: 0.38, y: 0.49, scale: 1.82, cursorX: 0.39, cursorY: 0.48, label: lang === 'vi' ? 'Tag @tab Chrome' : 'Tag live @tab' },
    { at: 0.46, x: 0.77, y: 0.56, scale: 1.90, label: lang === 'vi' ? 'Live stream' : 'Live stream' },
    { at: 0.72, x: 0.74, y: 0.94, scale: 2.02, cursorX: 0.88, cursorY: 0.972, click: true, label: 'Panic Stop' },
  ];

  const diffStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.22, x: 0.86, y: 0.56, scale: 1.98, cursorX: 0.912, cursorY: 0.558, click: true, label: 'Stage hunk' },
    { at: 0.62, x: 0.83, y: 0.94, scale: 1.92, cursorX: 0.806, cursorY: 0.978, click: true, label: 'DCO Commit' },
  ];

  const calloutTop: React.CSSProperties = {
    right: 60,
    top: 440,
    fontSize: 22,
  };

  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e' }}>
      <AmbientBackdrop />
      <Audio src={staticFile(timeline.audioFile)} />

      {timeline.scenes.map((sc) => (
        <Sequence key={sc.id} from={sc.startFrame} durationInFrames={sc.durationFrames}>
          {sc.id === 'hook' && <TikTokHook lang={lang} durationFrames={sc.durationFrames} />}

          {sc.id === 'orchestrator' && (
            <AbsoluteFill>
              <TopHeader
                badge="Multi-Agent Orchestrator"
                headline={lang === 'vi' ? '4 AI chia việc\ntrên Git worktree riêng' : '4 agents in one\nisolated worktree'}
                accent="#a6e3a1"
              />
              <DesktopCameraStage
                src="screens/desktop_glass_orchestrator.png"
                durationFrames={sc.durationFrames}
                canvasW={1080}
                canvasH={1920}
                boxW={968}
                boxH={578}
                boxLeft={56}
                boxTop={620}
                keyframes={orchestratorStops}
                accent="#a6e3a1"
                labelStyle={calloutTop}
              />
            </AbsoluteFill>
          )}

          {sc.id === 'desktop_computer' && (
            <AbsoluteFill>
              <TopHeader
                badge="Computer Use v3"
                headline={lang === 'vi' ? 'Điều khiển Chrome thật\nngay trên Desktop' : 'Drive live Chrome\ninside Desktop'}
              />
              <DesktopCameraStage
                src="screens/desktop_glass_computer_use.png"
                durationFrames={sc.durationFrames}
                canvasW={1080}
                canvasH={1920}
                boxW={968}
                boxH={578}
                boxLeft={56}
                boxTop={620}
                keyframes={computerStops}
                labelStyle={calloutTop}
              />
            </AbsoluteFill>
          )}

          {sc.id === 'mobile_glass' && (
            <AbsoluteFill>
              <TopHeader
                badge="Android · Liquid Glass"
                headline={lang === 'vi' ? 'Mượt Dark & Light\n19 theme đồng bộ' : 'Dark & Light Glass\n19 synced themes'}
                accent="#cba6f7"
              />
              <div style={{ position: 'absolute', left: 265, top: 410 }}>
                <PhoneFrame
                  src="screens/android_glass_chat_dark.png"
                  altSrc="screens/android_glass_chat_light.png"
                  crossfadeAt={0.44}
                  width={500}
                  height={1055}
                  durationFrames={sc.durationFrames}
                  accent="#cba6f7"
                />
              </div>
            </AbsoluteFill>
          )}

          {sc.id === 'desktop_diff_tui' && (
            <TikTokDiffTui lang={lang} durationFrames={sc.durationFrames} diffStops={diffStops} calloutTop={calloutTop} />
          )}

          {sc.id === 'outro' && (
            <AbsoluteFill>
              <TopHeader
                badge="Cloud Relay · Free AGPLv3"
                headline={lang === 'vi' ? 'Mã nguồn mở\nChạy trên máy bạn' : 'Open Source\nYour Own Hardware'}
                accent="#a6e3a1"
              />
              <div
                style={{
                  position: 'absolute',
                  left: 72,
                  right: 72,
                  top: 430,
                  display: 'flex',
                  flexDirection: 'column',
                  alignItems: 'center',
                  gap: 28,
                }}
              >
                <div style={{ width: 936, height: 585, borderRadius: 22, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.2)', boxShadow: '0 28px 64px -20px rgba(0,0,0,0.8)' }}>
                  <Img src={staticFile('screens/relay_glass_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
                </div>
                <div
                  style={{
                    padding: '18px 34px',
                    borderRadius: 18,
                    background: 'rgba(17,17,27,0.9)',
                    border: '1px solid rgba(166,227,161,0.4)',
                    color: '#a6e3a1',
                    fontFamily: '"JetBrains Mono", "DejaVu Sans Mono", ui-monospace, monospace',
                    fontSize: 28,
                  }}
                >
                  curl -fsSL https://modex.io.vn/install.sh | sh
                </div>
                <div style={{ padding: '14px 44px', borderRadius: 999, background: '#89b4fa', color: '#11111b', fontFamily: FONT, fontSize: 34, fontWeight: 700 }}>
                  modex.io.vn
                </div>
              </div>
            </AbsoluteFill>
          )}

          <TikTokCaption caption={sc.caption} durationFrames={sc.durationFrames} />
        </Sequence>
      ))}

      <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: 8, background: 'rgba(205,214,244,0.14)' }}>
        <div style={{ height: '100%', width: `${progressPct}%`, background: '#89b4fa' }} />
      </div>
    </AbsoluteFill>
  );
};

const TikTokDiffTui: React.FC<{
  lang: 'en' | 'vi';
  durationFrames: number;
  diffStops: CameraKeyframe[];
  calloutTop: React.CSSProperties;
}> = ({ lang, durationFrames, diffStops, calloutTop }) => {
  const fDiff = Math.round(durationFrames * 0.56);
  const fTui = durationFrames - fDiff;
  const tuiStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.42, x: 0.5, y: 0.48, scale: 1.32, label: 'Ctrl+G · /prompts' },
  ];
  return (
    <AbsoluteFill>
      <Sequence from={0} durationInFrames={fDiff}>
        <AbsoluteFill>
          <TopHeader
            badge="Desktop · Git Diff"
            headline={lang === 'vi' ? 'Stage hunk & Commit DCO\nchỉ một chạm' : 'Stage hunk & DCO\nin one click'}
            accent="#cba6f7"
          />
          <DesktopCameraStage
            src="screens/desktop_glass_diff.png"
            durationFrames={fDiff}
            canvasW={1080}
            canvasH={1920}
            boxW={968}
            boxH={578}
            boxLeft={56}
            boxTop={620}
            keyframes={diffStops}
            accent="#cba6f7"
            labelStyle={calloutTop}
          />
        </AbsoluteFill>
      </Sequence>
      <Sequence from={fDiff} durationInFrames={fTui}>
        <AbsoluteFill>
          <TopHeader
            badge="Horizon TUI · Pure Go"
            headline={lang === 'vi' ? 'Gõ phím siêu tốc\ntrong Terminal' : 'Keyboard-first\nin your Terminal'}
            accent="#a6e3a1"
          />
          <DesktopCameraStage
            src="screens/tui_horizon_prompts.png"
            altSrc="screens/tui_prompts_modal.png"
            crossfadeAt={0.35}
            durationFrames={fTui}
            canvasW={1080}
            canvasH={1920}
            boxW={968}
            boxH={551}
            boxLeft={56}
            boxTop={620}
            keyframes={tuiStops}
            accent="#a6e3a1"
            labelStyle={calloutTop}
          />
        </AbsoluteFill>
      </Sequence>
    </AbsoluteFill>
  );
};
