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

export interface TimelineScene {
  id: string;
  badge: string;
  caption: string;
  audioStartSec: number;
  audioEndSec: number;
  startFrame: number;
  durationFrames: number;
}

export interface LangTimeline {
  lang: 'en' | 'vi';
  format: 'landscape' | 'tiktok';
  voice: string;
  audioFile: string;
  fps: number;
  durationSec: number;
  totalFrames: number;
  scenes: TimelineScene[];
}

const FONT = 'Archivo, Inter, Roboto, system-ui, sans-serif';
const EASE_OUT = Easing.bezier(0.22, 1, 0.36, 1);

const BadgePill: React.FC<{ text: string; accent?: string }> = ({ text, accent = '#89b4fa' }) => (
  <div
    style={{
      position: 'absolute',
      left: 56,
      top: 38,
      zIndex: 35,
      padding: '10px 20px',
      borderRadius: 999,
      background: 'rgba(24,24,37,0.82)',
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

const CaptionBar: React.FC<{ caption: string; durationFrames: number }> = ({ caption, durationFrames }) => {
  const frame = useCurrentFrame();
  const fadeIn = interpolate(frame, [0, 10], [0, 1], { extrapolateRight: 'clamp' });
  const fadeOut = interpolate(frame, [durationFrames - 10, durationFrames], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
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
          boxShadow: '0 14px 36px -12px rgba(0,0,0,0.75)',
        }}
      >
        {caption}
      </div>
    </div>
  );
};

const HookScene: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const rise = interpolate(frame, [0, 26], [28, 0], { extrapolateRight: 'clamp', easing: EASE_OUT });
  const enterOp = interpolate(frame, [0, 14], [0, 1], { extrapolateRight: 'clamp' });
  const exitOp = interpolate(frame, [durationFrames - 10, durationFrames], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  const agents = [
    { name: 'Codex', icon: 'icons/codex.svg' },
    { name: 'Claude Code', icon: 'icons/claude.svg' },
    { name: 'OpenCode', icon: 'icons/opencode.svg' },
    { name: 'Antigravity', icon: 'icons/antigravity.svg' },
  ];
  return (
    <AbsoluteFill
      style={{
        display: 'flex',
        flexDirection: 'row',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '60px 96px 120px',
        opacity: Math.min(enterOp, exitOp),
      }}
    >
      <div style={{ width: 780, transform: `translateY(${rise}px)` }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 20, marginBottom: 26 }}>
          <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 72, height: 72, borderRadius: 18 }} />
          <div
            style={{
              padding: '8px 20px',
              borderRadius: 999,
              background: 'rgba(137,180,250,0.18)',
              border: '1px solid rgba(137,180,250,0.40)',
              color: '#89b4fa',
              fontFamily: FONT,
              fontSize: 21,
              fontWeight: 600,
            }}
          >
            v0.2.0-beta.1 · Zero-Trust BYO Host
          </div>
        </div>
        <h1
          style={{
            margin: 0,
            color: '#cdd6f4',
            fontFamily: FONT,
            fontSize: 64,
            fontWeight: 700,
            lineHeight: 1.08,
            letterSpacing: '-0.03em',
            whiteSpace: 'pre-line',
          }}
        >
          {lang === 'vi' ? 'Buồng lái coding agent\nxuyên mọi màn hình' : 'One cockpit for every\ncoding agent'}
        </h1>
        <p style={{ margin: '22px 0 32px', color: '#bac2de', fontFamily: FONT, fontSize: 24, lineHeight: 1.45, whiteSpace: 'nowrap' }}>
          Modex Desktop · Android Liquid Glass · Horizon TUI · Cloud Relay
        </p>
        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap' }}>
          {agents.map((a) => (
            <div
              key={a.name}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 10,
                padding: '10px 18px',
                borderRadius: 999,
                background: 'rgba(24,24,37,0.82)',
                border: '1px solid rgba(205,214,244,0.18)',
                color: '#cdd6f4',
                fontFamily: FONT,
                fontSize: 20,
                fontWeight: 600,
              }}
            >
              <Img src={staticFile(a.icon)} style={{ width: 22, height: 22 }} />
              <span>{a.name}</span>
            </div>
          ))}
        </div>
      </div>

      <div style={{ position: 'relative', width: 880, height: 610 }}>
        <div
          style={{
            position: 'absolute',
            right: 0,
            top: 44,
            width: 760,
            height: 454,
            borderRadius: 18,
            overflow: 'hidden',
            border: '1.5px solid rgba(205,214,244,0.22)',
            boxShadow: '0 32px 72px -20px rgba(0,0,0,0.82)',
            transform: `translateY(${rise * 0.8 + Math.sin(frame / 48) * 4}px)`,
          }}
        >
          <Img src={staticFile('screens/desktop_glass_chat.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
        </div>
        <div
          style={{
            position: 'absolute',
            left: 0,
            bottom: 6,
            transform: `translateY(${rise * 1.1 - Math.sin(frame / 48) * 4}px)`,
          }}
        >
          <PhoneFrame src="screens/android_glass_chat_dark.png" width={246} height={519} durationFrames={durationFrames} />
        </div>
      </div>
    </AbsoluteFill>
  );
};

const MobileGlassScene: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const safeDur = Math.max(1, durationFrames);
  const progress = frame / safeDur;
  const activeIdx = progress < 0.62 ? 0 : 1;
  const enterOp = interpolate(frame, [0, 12], [0, 1], { extrapolateRight: 'clamp' });
  const exitOp = interpolate(frame, [safeDur - 10, safeDur], [1, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });

  const cards =
    lang === 'vi'
      ? [
          {
            eyebrow: '01 · TRỌN KHUNG HÌNH',
            title: 'Dark & Light Liquid Glass',
            desc: 'Hiển thị nguyên vẹn không crop, chuyển mượt từ Catppuccin Mocha tối sang Latte sáng với thấu kính AGSL và lịch sử turn nén 3 tầng.',
            accent: '#89b4fa',
          },
          {
            eyebrow: '02 · ĐỒNG BỘ 3 THIẾT BỊ',
            title: '19 theme · 9 màu accent',
            desc: 'Đổi theme một lần trên điện thoại, tự động đồng bộ tức thì sang Modex Desktop và Horizon TUI qua ~/.config/modex/.',
            accent: '#cba6f7',
          },
        ]
      : [
          {
            eyebrow: '01 · FULL UNCROPPED FRAME',
            title: 'Dark & Light Liquid Glass',
            desc: 'Crisp uncropped portrait view shifting smoothly from Dark Mocha to Light Latte, backed by AGSL lenses and 3-tier compact turn history.',
            accent: '#89b4fa',
          },
          {
            eyebrow: '02 · SYNCED ACROSS CLIENTS',
            title: '19 themes · 9 accents',
            desc: 'Switch once inside Theme Picker and keep Android, Modex Desktop, and Horizon TUI visually aligned via ~/.config/modex/.',
            accent: '#cba6f7',
          },
        ];

  const phoneSrc = progress < 0.62 ? 'screens/android_glass_chat_dark.png' : 'screens/android_theme_picker.png';
  const phoneAlt = progress < 0.62 ? 'screens/android_glass_chat_light.png' : undefined;

  return (
    <AbsoluteFill style={{ opacity: Math.min(enterOp, exitOp) }}>
      <div style={{ position: 'absolute', left: 300, top: 102 }}>
        <PhoneFrame
          src={phoneSrc}
          altSrc={phoneAlt}
          crossfadeAt={progress < 0.62 ? 0.34 : undefined}
          width={384}
          height={811}
          durationFrames={safeDur}
          accent={activeIdx === 0 ? '#89b4fa' : '#cba6f7'}
        />
      </div>
      <div style={{ position: 'absolute', left: 790, top: 215, width: 830, display: 'flex', flexDirection: 'column', gap: 24 }}>
        {cards.map((c, idx) => {
          const on = idx === activeIdx;
          return (
            <div
              key={c.eyebrow}
              style={{
                padding: on ? '34px 38px' : '24px 32px',
                borderRadius: 24,
                background: on ? 'rgba(24,24,37,0.84)' : 'rgba(24,24,37,0.46)',
                border: on ? `1.5px solid ${c.accent}88` : '1px solid rgba(205,214,244,0.12)',
                opacity: on ? 1 : 0.56,
                boxShadow: on ? 'inset 0 1px 0 rgba(255,255,255,0.16), 0 26px 60px -22px rgba(0,0,0,0.8)' : 'none',
              }}
            >
              <div style={{ fontFamily: FONT, fontSize: 16, fontWeight: 700, letterSpacing: '0.08em', color: on ? c.accent : '#9399b2', marginBottom: 10 }}>
                {c.eyebrow}
              </div>
              <div style={{ fontFamily: FONT, fontSize: on ? 40 : 30, fontWeight: 700, color: '#cdd6f4', letterSpacing: '-0.02em', marginBottom: on ? 12 : 0 }}>
                {c.title}
              </div>
              {on && <p style={{ margin: 0, fontFamily: FONT, fontSize: 23, lineHeight: 1.46, color: '#bac2de' }}>{c.desc}</p>}
            </div>
          );
        })}
      </div>
    </AbsoluteFill>
  );
};

const DiffAndGateScene: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const fDesktop = Math.round(durationFrames * 0.62);
  const fMobile = durationFrames - fDesktop;
  const diffStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.16, x: 0.85, y: 0.56, scale: 1.54, cursorX: 0.912, cursorY: 0.558, click: true, label: lang === 'vi' ? 'Stage hunk một chạm' : 'One-click Stage hunk' },
    { at: 0.56, x: 0.82, y: 0.94, scale: 1.50, cursorX: 0.806, cursorY: 0.978, click: true, label: lang === 'vi' ? 'Sign-off (-s) & Commit' : 'DCO Sign-off & Commit' },
  ];
  return (
    <AbsoluteFill>
      <Sequence from={0} durationInFrames={fDesktop}>
        <DesktopCameraStage
          src="screens/desktop_glass_diff.png"
          durationFrames={fDesktop}
          canvasW={1920}
          canvasH={1080}
          boxW={1380}
          boxH={824}
          boxLeft={270}
          boxTop={100}
          keyframes={diffStops}
          accent="#cba6f7"
        />
      </Sequence>
      <Sequence from={fDesktop} durationInFrames={fMobile}>
        <AbsoluteFill>
          <div style={{ position: 'absolute', left: 300, top: 102 }}>
            <PhoneFrame src="screens/android_safety_gates.png" width={384} height={811} durationFrames={fMobile} accent="#f5c2e7" />
          </div>
          <div
            style={{
              position: 'absolute',
              left: 790,
              top: 290,
              width: 820,
              padding: '38px 42px',
              borderRadius: 26,
              background: 'rgba(24,24,37,0.84)',
              border: '1.5px solid rgba(245,194,231,0.45)',
              boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.16), 0 28px 64px -22px rgba(0,0,0,0.82)',
            }}
          >
            <div style={{ fontFamily: FONT, fontSize: 17, fontWeight: 700, letterSpacing: '0.08em', color: '#f5c2e7', marginBottom: 12 }}>
              {lang === 'vi' ? 'ANDROID · CỔNG DUYỆT AN TOÀN' : 'ANDROID · ZERO-TRUST GATE'}
            </div>
            <div style={{ fontFamily: FONT, fontSize: 42, fontWeight: 700, color: '#cdd6f4', letterSpacing: '-0.02em', marginBottom: 16 }}>
              {lang === 'vi' ? 'Duyệt một chạm kèm Git Checkpoint' : 'One-tap approval & Checkpoints'}
            </div>
            <p style={{ margin: 0, fontFamily: FONT, fontSize: 24, lineHeight: 1.48, color: '#bac2de' }}>
              {lang === 'vi'
                ? 'Mọi lệnh nhạy cảm dừng lại chờ bạn xác nhận ngay trên điện thoại. Trước mỗi lượt chạy đều tự chụp shadow Git để hoàn tác an toàn.'
                : 'Sensitive commands pause cleanly for phone approval. Every turn snapshots an isolated shadow Git checkpoint for safe one-tap undo.'}
            </p>
          </div>
        </AbsoluteFill>
      </Sequence>
    </AbsoluteFill>
  );
};

const RelayOutroScene: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const fRelay = Math.round(durationFrames * 0.44);
  const fOutro = durationFrames - fRelay;
  return (
    <AbsoluteFill>
      <Sequence from={0} durationInFrames={fRelay}>
        <AbsoluteFill style={{ display: 'flex', flexDirection: 'row', alignItems: 'center', justifyContent: 'center', gap: 40, padding: '80px 96px 110px' }}>
          <div style={{ width: 820, height: 512, borderRadius: 20, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.2)', boxShadow: '0 30px 72px -22px rgba(0,0,0,0.82)' }}>
            <Img src={staticFile('screens/relay_glass_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
          </div>
          <div style={{ width: 820, height: 512, borderRadius: 20, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.2)', boxShadow: '0 30px 72px -22px rgba(0,0,0,0.82)' }}>
            <Img src={staticFile('screens/relay_account_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
          </div>
        </AbsoluteFill>
      </Sequence>
      <Sequence from={fRelay} durationInFrames={fOutro}>
        <OutroCard lang={lang} durationFrames={fOutro} />
      </Sequence>
    </AbsoluteFill>
  );
};

const OutroCard: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const enterOp = interpolate(frame, [0, 14], [0, 1], { extrapolateRight: 'clamp' });
  const exitOp = interpolate(frame, [durationFrames - 10, durationFrames], [1, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const sc = interpolate(frame, [0, 20], [0.95, 1], { extrapolateRight: 'clamp', easing: EASE_OUT });
  return (
    <AbsoluteFill style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', paddingBottom: 80, opacity: Math.min(enterOp, exitOp), transform: `scale(${sc})` }}>
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          padding: '54px 74px',
          borderRadius: 28,
          background: 'rgba(24,24,37,0.84)',
          border: '1px solid rgba(205,214,244,0.20)',
          boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.16), 0 36px 90px -24px rgba(0,0,0,0.84)',
        }}
      >
        <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 88, height: 88, borderRadius: 22, marginBottom: 22 }} />
        <h2 style={{ margin: 0, color: '#cdd6f4', fontFamily: FONT, fontSize: 62, fontWeight: 700, letterSpacing: '-0.03em' }}>
          Modex v0.2.0-beta.1
        </h2>
        <p style={{ margin: '14px 0 30px', color: '#bac2de', fontFamily: FONT, fontSize: 27 }}>
          {lang === 'vi'
            ? '100% miễn phí · Mã nguồn mở AGPLv3 · Chạy trên máy bạn'
            : '100% free · Open source AGPLv3 · Strictly BYO Host'}
        </p>
        <div
          style={{
            padding: '16px 32px',
            borderRadius: 16,
            background: 'rgba(17,17,27,0.9)',
            border: '1px solid rgba(137,180,250,0.38)',
            color: '#a6e3a1',
            fontFamily: '"JetBrains Mono", "DejaVu Sans Mono", ui-monospace, monospace',
            fontSize: 27,
            marginBottom: 26,
          }}
        >
          curl -fsSL https://modex.io.vn/install.sh | sh
        </div>
        <div style={{ padding: '12px 32px', borderRadius: 999, background: '#89b4fa', color: '#11111b', fontFamily: FONT, fontSize: 25, fontWeight: 700 }}>
          modex.io.vn
        </div>
      </div>
    </AbsoluteFill>
  );
};

export const ModexDemo: React.FC<{ timeline: LangTimeline }> = ({ timeline }) => {
  const frame = useCurrentFrame();
  const progressPct = (frame / Math.max(1, timeline.totalFrames - 1)) * 100;
  const lang = timeline.lang;

  const desktopWorkspaceStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.22, x: 0.14, y: 0.42, scale: 1.44, cursorX: 0.10, cursorY: 0.26, click: true, label: lang === 'vi' ? 'Ghim phiên & gập Projects' : 'Pinned chats & Projects' },
    { at: 0.60, x: 0.40, y: 0.88, scale: 1.38, cursorX: 0.30, cursorY: 0.92, click: true, label: lang === 'vi' ? 'Chuyển nhanh 4 agent' : 'Switch across 4 agents' },
  ];

  const orchestratorStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.22, x: 0.55, y: 0.19, scale: 1.42, label: lang === 'vi' ? '4 vai trò · Git worktree cô lập' : '4 roles · Isolated worktree' },
    { at: 0.62, x: 0.84, y: 0.42, scale: 1.54, cursorX: 0.92, cursorY: 0.439, click: true, label: lang === 'vi' ? 'Duyệt 1 chạm trước khi merge' : '1-tap Deployer gate' },
  ];

  const desktopComputerStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.18, x: 0.38, y: 0.49, scale: 1.42, cursorX: 0.39, cursorY: 0.48, label: lang === 'vi' ? 'Gắn thẻ @tab Chrome thật' : 'Tag live Chrome @tab' },
    { at: 0.46, x: 0.77, y: 0.56, scale: 1.46, label: lang === 'vi' ? 'Stream trực tiếp trong buồng lái' : 'Live browser stream' },
    { at: 0.74, x: 0.74, y: 0.95, scale: 1.54, cursorX: 0.585, cursorY: 0.972, click: true, label: lang === 'vi' ? 'Take Over & Panic Stop tức thì' : 'Instant Take Over & Panic Stop' },
  ];

  const tuiStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.52, x: 0.5, y: 0.5, scale: 1.08, label: lang === 'vi' ? 'Ctrl+G · /prompts toàn phiên' : 'Ctrl+G · Full-session /prompts' },
  ];

  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e' }}>
      <AmbientBackdrop />
      <Audio src={staticFile(timeline.audioFile)} />

      {timeline.scenes.map((sc) => (
        <Sequence key={sc.id} from={sc.startFrame} durationInFrames={sc.durationFrames}>
          {sc.id === 'hook' && <HookScene lang={lang} durationFrames={sc.durationFrames} />}
          {sc.id === 'desktop_workspace' && (
            <DesktopCameraStage
              src="screens/desktop_glass_chat.png"
              durationFrames={sc.durationFrames}
              canvasW={1920}
              canvasH={1080}
              boxW={1380}
              boxH={824}
              boxLeft={270}
              boxTop={100}
              keyframes={desktopWorkspaceStops}
              accent="#89b4fa"
            />
          )}
          {sc.id === 'orchestrator' && (
            <DesktopCameraStage
              src="screens/desktop_glass_orchestrator.png"
              durationFrames={sc.durationFrames}
              canvasW={1920}
              canvasH={1080}
              boxW={1380}
              boxH={824}
              boxLeft={270}
              boxTop={100}
              keyframes={orchestratorStops}
              accent="#a6e3a1"
            />
          )}
          {sc.id === 'mobile_glass' && <MobileGlassScene lang={lang} durationFrames={sc.durationFrames} />}
          {sc.id === 'desktop_computer' && (
            <DesktopCameraStage
              src="screens/desktop_glass_computer_use.png"
              durationFrames={sc.durationFrames}
              canvasW={1920}
              canvasH={1080}
              boxW={1380}
              boxH={824}
              boxLeft={270}
              boxTop={100}
              keyframes={desktopComputerStops}
              accent="#89b4fa"
            />
          )}
          {sc.id === 'tui_horizon' && (
            <DesktopCameraStage
              src="screens/tui_horizon_prompts.png"
              altSrc="screens/tui_prompts_modal.png"
              crossfadeAt={0.48}
              durationFrames={sc.durationFrames}
              canvasW={1920}
              canvasH={1080}
              boxW={1440}
              boxH={820}
              boxLeft={240}
              boxTop={102}
              keyframes={tuiStops}
              accent="#a6e3a1"
            />
          )}
          {sc.id === 'desktop_diff_gate' && <DiffAndGateScene lang={lang} durationFrames={sc.durationFrames} />}
          {sc.id === 'relay_outro' && <RelayOutroScene lang={lang} durationFrames={sc.durationFrames} />}
          {sc.id !== 'hook' && sc.id !== 'relay_outro' && <BadgePill text={sc.badge} />}
          <CaptionBar caption={sc.caption} durationFrames={sc.durationFrames} />
        </Sequence>
      ))}

      <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: 6, background: 'rgba(205,214,244,0.12)' }}>
        <div style={{ height: '100%', width: `${progressPct}%`, background: '#89b4fa' }} />
      </div>
    </AbsoluteFill>
  );
};
