import React from 'react';
import {
  AbsoluteFill,
  Audio,
  Img,
  Sequence,
  interpolate,
  spring,
  staticFile,
  useCurrentFrame,
  useVideoConfig,
} from 'remotion';
import { AmbientAura, FocusStop, ZoomStage } from './ZoomStage';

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
  voice: string;
  audioFile: string;
  fps: number;
  durationSec: number;
  totalFrames: number;
  scenes: TimelineScene[];
}

const FONT = 'Archivo, Inter, Roboto, system-ui, sans-serif';

const BadgePill: React.FC<{ text: string; accent?: string }> = ({ text, accent = '#89b4fa' }) => (
  <div
    style={{
      position: 'absolute',
      left: 56,
      top: 40,
      padding: '10px 20px',
      borderRadius: 999,
      background: 'rgba(24,24,37,0.78)',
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
        bottom: 34,
        display: 'flex',
        justifyContent: 'center',
        opacity: Math.min(fadeIn, fadeOut),
        padding: '0 80px',
        pointerEvents: 'none',
      }}
    >
      <div
        style={{
          maxWidth: 1520,
          padding: '14px 28px',
          borderRadius: 18,
          background: 'rgba(17,17,27,0.82)',
          border: '1px solid rgba(205,214,244,0.16)',
          color: '#e6ecff',
          fontFamily: FONT,
          fontSize: 26,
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
  const { fps } = useVideoConfig();
  const pop = spring({ frame, fps, config: { damping: 18, stiffness: 85 } });
  const lift = interpolate(pop, [0, 1], [32, 0]);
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
        padding: '80px 100px 130px',
        opacity: exitOp,
      }}
    >
      <div style={{ width: 820, transform: `translateY(${lift}px)` }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 22, marginBottom: 28 }}>
          <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 76, height: 76, borderRadius: 20 }} />
          <div
            style={{
              padding: '8px 20px',
              borderRadius: 999,
              background: 'rgba(137,180,250,0.18)',
              border: '1px solid rgba(137,180,250,0.4)',
              color: '#89b4fa',
              fontFamily: FONT,
              fontSize: 22,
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
            fontSize: 78,
            fontWeight: 700,
            lineHeight: 1.04,
            letterSpacing: '-0.03em',
          }}
        >
          {lang === 'vi' ? 'Buồng lái coding agent\nxuyên mọi màn hình' : 'One cockpit for every\ncoding agent'}
        </h1>
        <p
          style={{
            margin: '24px 0 34px',
            color: '#bac2de',
            fontFamily: FONT,
            fontSize: 29,
            lineHeight: 1.45,
          }}
        >
          {lang === 'vi'
            ? 'Android Liquid Glass · Modex Desktop · Horizon TUI · Cloud Relay'
            : 'Android Liquid Glass · Modex Desktop · Horizon TUI · Cloud Relay'}
        </p>
        <div style={{ display: 'flex', gap: 14, flexWrap: 'wrap' }}>
          {agents.map((a) => (
            <div
              key={a.name}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 10,
                padding: '10px 20px',
                borderRadius: 999,
                background: 'rgba(24,24,37,0.78)',
                border: '1px solid rgba(205,214,244,0.16)',
                color: '#cdd6f4',
                fontFamily: FONT,
                fontSize: 21,
                fontWeight: 600,
              }}
            >
              <Img src={staticFile(a.icon)} style={{ width: 22, height: 22 }} />
              <span>{a.name}</span>
            </div>
          ))}
        </div>
      </div>

      {/* Floating glass multi-device preview */}
      <div style={{ position: 'relative', width: 820, height: 640 }}>
        <div
          style={{
            position: 'absolute',
            right: 0,
            top: 40,
            width: 720,
            height: 430,
            borderRadius: 20,
            overflow: 'hidden',
            border: '1.5px solid rgba(205,214,244,0.22)',
            boxShadow: '0 32px 72px -20px rgba(0,0,0,0.78)',
            transform: `translateY(${interpolate(pop, [0, 1], [40, 0]) + Math.sin(frame / 40) * 6}px)`,
          }}
        >
          <Img src={staticFile('screens/desktop_glass_chat.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
        </div>
        <div
          style={{
            position: 'absolute',
            left: -20,
            bottom: 0,
            width: 245,
            height: 516,
            borderRadius: 30,
            overflow: 'hidden',
            border: '2px solid rgba(205,214,244,0.28)',
            boxShadow: '0 34px 80px -18px rgba(0,0,0,0.88)',
            transform: `translateY(${interpolate(pop, [0, 1], [65, 0]) - Math.sin(frame / 40) * 6}px)`,
          }}
        >
          <Img src={staticFile('screens/android_glass_chat_dark.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
        </div>
      </div>
    </AbsoluteFill>
  );
};

const OutroScene: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();
  const pop = spring({ frame, fps, config: { damping: 18, stiffness: 80 } });
  const exitOp = interpolate(frame, [durationFrames - 12, durationFrames], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  return (
    <AbsoluteFill
      style={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        paddingBottom: 90,
        opacity: Math.min(pop, exitOp),
        transform: `scale(${interpolate(pop, [0, 1], [0.94, 1])})`,
      }}
    >
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          padding: '58px 76px',
          borderRadius: 28,
          background: 'rgba(24,24,37,0.78)',
          border: '1px solid rgba(205,214,244,0.2)',
          boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.16), 0 36px 90px -24px rgba(0,0,0,0.82)',
        }}
      >
        <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 92, height: 92, borderRadius: 24, marginBottom: 26 }} />
        <h2
          style={{
            margin: 0,
            color: '#cdd6f4',
            fontFamily: FONT,
            fontSize: 64,
            fontWeight: 700,
            letterSpacing: '-0.03em',
          }}
        >
          Modex v0.2.0-beta.1
        </h2>
        <p style={{ margin: '16px 0 34px', color: '#bac2de', fontFamily: FONT, fontSize: 28 }}>
          {lang === 'vi'
            ? '100% miễn phí · Mã nguồn mở AGPLv3 · Chạy trên máy bạn'
            : '100% free · Open source AGPLv3 · Runs on your own hardware'}
        </p>
        <div
          style={{
            padding: '18px 34px',
            borderRadius: 16,
            background: 'rgba(17,17,27,0.85)',
            border: '1px solid rgba(137,180,250,0.38)',
            color: '#a6e3a1',
            fontFamily: '"JetBrains Mono", "DejaVu Sans Mono", ui-monospace, monospace',
            fontSize: 28,
            marginBottom: 28,
          }}
        >
          curl -fsSL https://modex.io.vn/install.sh | sh
        </div>
        <div
          style={{
            padding: '12px 30px',
            borderRadius: 999,
            background: '#89b4fa',
            color: '#11111b',
            fontFamily: FONT,
            fontSize: 26,
            fontWeight: 700,
          }}
        >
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

  const computerStops: FocusStop[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.16, x: 0.36, y: 0.48, scale: 1.78, click: true, label: lang === 'vi' ? 'Gắn thẻ @tab Chrome thật' : 'Tag live Chrome @tab' },
    { at: 0.46, x: 0.78, y: 0.56, scale: 1.88, label: lang === 'vi' ? 'Viền chiếm quyền & live stream' : 'Live stream & control border' },
    { at: 0.76, x: 0.74, y: 0.94, scale: 2.05, click: true, label: lang === 'vi' ? 'Take Over & Panic Stop tức thì' : 'Instant Take Over & Panic Stop' },
  ];

  const desktopStops: FocusStop[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.18, x: 0.12, y: 0.34, scale: 1.9, click: true, label: lang === 'vi' ? 'Ghim phiên & gập/mở Projects' : 'Pinned chats & collapsible Projects' },
    { at: 0.48, x: 0.87, y: 0.56, scale: 2.05, click: true, label: lang === 'vi' ? 'Stage hunk một chạm' : 'One-click hunk staging' },
    { at: 0.78, x: 0.87, y: 0.92, scale: 1.95, label: lang === 'vi' ? 'Commit kèm DCO (-s)' : 'DCO-signed commit' },
  ];

  const tuiStops: FocusStop[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.20, x: 0.52, y: 0.42, scale: 1.65, label: lang === 'vi' ? 'Horizon TUI · /computer status' : 'Horizon TUI · /computer status' },
    { at: 0.56, x: 0.5, y: 0.5, scale: 1.08 },
    { at: 0.68, x: 0.5, y: 0.48, scale: 1.45, click: true, label: lang === 'vi' ? 'Cloud Relay · Liquid Glass' : 'Cloud Relay · Liquid Glass' },
  ];

  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e' }}>
      <AmbientAura />
      <Audio src={staticFile(timeline.audioFile)} />

      {timeline.scenes.map((sc) => (
        <Sequence key={sc.id} from={sc.startFrame} durationInFrames={sc.durationFrames}>
          {sc.id === 'hook' && <HookScene lang={lang} durationFrames={sc.durationFrames} />}
          {sc.id === 'mobile' && (
            <>
              <MobileSceneWrapper lang={lang} durationFrames={sc.durationFrames} />
            </>
          )}
          {sc.id === 'computer' && (
            <ZoomStage
              src="screens/desktop_glass_computer_use.png"
              aspect="landscape"
              durationFrames={sc.durationFrames}
              stops={computerStops}
              accent="#89b4fa"
            />
          )}
          {sc.id === 'desktop' && (
            <ZoomStage
              src="screens/desktop_glass_diff.png"
              aspect="landscape"
              durationFrames={sc.durationFrames}
              stops={desktopStops}
              accent="#cba6f7"
            />
          )}
          {sc.id === 'tui_relay' && (
            <ZoomStage
              src="screens/tui_horizon_prompts.png"
              altSrc="screens/relay_glass_dark.png"
              crossfadeAt={0.54}
              aspect="landscape"
              durationFrames={sc.durationFrames}
              stops={tuiStops}
              accent="#a6e3a1"
            />
          )}
          {sc.id === 'outro' && <OutroScene lang={lang} durationFrames={sc.durationFrames} />}
          {sc.id !== 'hook' && sc.id !== 'outro' && <BadgePill text={sc.badge} />}
          <CaptionBar caption={sc.caption} durationFrames={sc.durationFrames} />
        </Sequence>
      ))}

      {/* Subtle bottom progress bar */}
      <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: 6, background: 'rgba(205,214,244,0.12)' }}>
        <div style={{ height: '100%', width: `${progressPct}%`, background: '#89b4fa' }} />
      </div>
    </AbsoluteFill>
  );
};

const MobileHighlightPanel: React.FC<{
  lang: 'en' | 'vi';
  activeIndex: 0 | 1 | 2;
  totalDurationFrames: number;
}> = ({ lang, activeIndex, totalDurationFrames }) => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();
  const enter = spring({ frame, fps, config: { damping: 20, stiffness: 90 } });
  const exit = interpolate(frame, [totalDurationFrames - 10, totalDurationFrames], [1, 0], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  const items =
    lang === 'vi'
      ? [
          {
            eyebrow: '01 · GIAO DIỆN KÍNH MỜ',
            title: 'Dark & Light Liquid Glass',
            desc: 'Lớp kính mờ có thấu kính AGSL, giữ độ tương phản rõ ràng trên cả Mocha tối lẫn Latte sáng và cuộn lịch sử turn gọn nhẹ.',
            accent: '#89b4fa',
            chips: ['AGSL Lens', 'Compact History', '60fps Smooth'],
          },
          {
            eyebrow: '02 · HỆ MÀU ĐỒNG BỘ',
            title: '19 theme · 9 accent',
            desc: 'Chọn phong cách một lần trong bảng Theme Picker, tự động đồng bộ tức thì xuyên Android, Modex Desktop và Horizon TUI.',
            accent: '#cba6f7',
            chips: ['WCAG Checked', '~/.config/modex/', 'Dark & Light'],
          },
          {
            eyebrow: '03 · CỔNG DUYỆT ZERO-TRUST',
            title: 'Duyệt diff trước khi chạy',
            desc: 'Mọi lệnh nhạy cảm dừng lại chờ bạn gật đầu một chạm ngay trên điện thoại, kèm Checkpoint Git để hoàn tác an toàn.',
            accent: '#f5c2e7',
            chips: ['One-Tap Approve', 'Git Checkpoint', 'Zero Keys'],
          },
        ]
      : [
          {
            eyebrow: '01 · FROSTED INTERFACE',
            title: 'Dark & Light Liquid Glass',
            desc: 'AGSL frosted glass keeps conversations razor crisp across Dark Mocha and Light Latte, paired with compact turn history scrolling.',
            accent: '#89b4fa',
            chips: ['AGSL Lens', 'Compact History', '60fps Smooth'],
          },
          {
            eyebrow: '02 · SYNCED PALETTE',
            title: '19 themes · 9 accents',
            desc: 'Pick once inside Theme Picker and stay visually consistent across Android, Modex Desktop, and Horizon TUI in real time.',
            accent: '#cba6f7',
            chips: ['WCAG Checked', '~/.config/modex/', 'Dark & Light'],
          },
          {
            eyebrow: '03 · ZERO-TRUST GATES',
            title: 'One-tap approval gates',
            desc: 'Sensitive diffs and commands pause cleanly for phone approval, backed by isolated Git checkpoints for instant undo.',
            accent: '#f5c2e7',
            chips: ['One-Tap Approve', 'Git Checkpoint', 'Zero Keys'],
          },
        ];

  return (
    <div
      style={{
        position: 'absolute',
        left: 790,
        top: 180,
        width: 810,
        opacity: Math.min(enter, exit),
        transform: `translateY(${interpolate(enter, [0, 1], [24, 0])}px)`,
        display: 'flex',
        flexDirection: 'column',
        gap: 20,
      }}
    >
      {items.map((item, idx) => {
        const isActive = idx === activeIndex;
        return (
          <div
            key={item.eyebrow}
            style={{
              padding: isActive ? '30px 34px' : '22px 28px',
              borderRadius: 24,
              background: isActive ? 'rgba(24,24,37,0.82)' : 'rgba(24,24,37,0.46)',
              border: isActive ? `1.5px solid ${item.accent}88` : '1px solid rgba(205,214,244,0.12)',
              boxShadow: isActive
                ? `inset 0 1px 0 rgba(255,255,255,0.16), 0 28px 64px -22px rgba(0,0,0,0.78)`
                : 'none',
              opacity: isActive ? 1 : 0.56,
              transform: `scale(${isActive ? 1 : 0.97})`,
              transformOrigin: 'left center',
            }}
          >
            <div
              style={{
                fontFamily: FONT,
                fontSize: 16,
                fontWeight: 700,
                letterSpacing: '0.08em',
                color: isActive ? item.accent : '#9399b2',
                marginBottom: 8,
              }}
            >
              {item.eyebrow}
            </div>
            <div
              style={{
                fontFamily: FONT,
                fontSize: isActive ? 38 : 28,
                fontWeight: 700,
                letterSpacing: '-0.02em',
                color: '#cdd6f4',
                marginBottom: isActive ? 12 : 0,
              }}
            >
              {item.title}
            </div>
            {isActive && (
              <>
                <p
                  style={{
                    margin: '0 0 18px',
                    fontFamily: FONT,
                    fontSize: 22,
                    lineHeight: 1.45,
                    color: '#bac2de',
                  }}
                >
                  {item.desc}
                </p>
                <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
                  {item.chips.map((chip) => (
                    <span
                      key={chip}
                      style={{
                        padding: '7px 16px',
                        borderRadius: 999,
                        background: `${item.accent}22`,
                        border: `1px solid ${item.accent}55`,
                        color: '#e6ecff',
                        fontFamily: FONT,
                        fontSize: 17,
                        fontWeight: 600,
                      }}
                    >
                      {chip}
                    </span>
                  ))}
                </div>
              </>
            )}
          </div>
        );
      })}
    </div>
  );
};

// Use clean Sequence offsets inside MobileScene so each sub-shot animates from frame 0
const MobileSceneWrapper: React.FC<{ lang: 'en' | 'vi'; durationFrames: number }> = ({ lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const f1 = Math.round(durationFrames * 0.48);
  const f2 = Math.round(durationFrames * 0.26);
  const f3 = durationFrames - f1 - f2;
  const activeIndex: 0 | 1 | 2 = frame < f1 ? 0 : frame < f1 + f2 ? 1 : 2;
  return (
    <AbsoluteFill>
      <MobileHighlightPanel lang={lang} activeIndex={activeIndex} totalDurationFrames={durationFrames} />
      <Sequence from={0} durationInFrames={f1}>
        <ZoomStage
          src="screens/android_glass_chat_dark.png"
          altSrc="screens/android_glass_chat_light.png"
          crossfadeAt={0.52}
          aspect="portrait"
          boxLeftOverride={320}
          durationFrames={f1}
          accent="#89b4fa"
          stops={[
            { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
            { at: 0.20, x: 0.5, y: 0.16, scale: 1.72, click: true, label: lang === 'vi' ? 'Kính mờ + thấu kính AGSL' : 'Frosted blur + AGSL lens' },
            { at: 0.56, x: 0.5, y: 0.88, scale: 1.65, label: lang === 'vi' ? 'Light Latte Liquid Glass' : 'Light Latte Liquid Glass' },
          ]}
        />
      </Sequence>
      <Sequence from={f1} durationInFrames={f2}>
        <ZoomStage
          src="screens/android_theme_picker.png"
          aspect="portrait"
          boxLeftOverride={320}
          durationFrames={f2}
          accent="#f5c2e7"
          stops={[
            { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
            { at: 0.18, x: 0.5, y: 0.62, scale: 1.56, click: true, label: lang === 'vi' ? '19 theme · 9 accent đồng bộ' : '19 synced themes · 9 accents' },
          ]}
        />
      </Sequence>
      <Sequence from={f1 + f2} durationInFrames={f3}>
        <ZoomStage
          src="screens/android_safety_gates.png"
          aspect="portrait"
          boxLeftOverride={320}
          durationFrames={f3}
          accent="#f5c2e7"
          stops={[
            { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
            { at: 0.18, x: 0.58, y: 0.64, scale: 1.62, click: true, label: lang === 'vi' ? 'Duyệt diff trước khi tiếp tục' : 'One-tap approval gate' },
          ]}
        />
      </Sequence>
    </AbsoluteFill>
  );
};
