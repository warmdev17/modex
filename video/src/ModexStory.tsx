import React from 'react';
import {
  AbsoluteFill,
  Audio,
  Img,
  Sequence,
  interpolate,
  staticFile,
  useCurrentFrame,
} from 'remotion';
import {
  AmbientBackdrop,
  type Aspect,
  BadgePill,
  type CameraKeyframe,
  CaptionBar,
  DesktopCameraStage,
  EASE_STUDIO,
  FONT,
  KineticTitleCard,
  MicDropOutro,
  PhoneFrame,
  PortraitHeader,
  type TrackTimeline,
} from './CameraStage';

const HeroSplit: React.FC<{ aspect: Aspect; lang: 'en' | 'vi'; durationFrames: number }> = ({ aspect, lang, durationFrames }) => {
  const frame = useCurrentFrame();
  const rise = interpolate(frame, [0, 18], [22, 0], { extrapolateRight: 'clamp', easing: EASE_STUDIO });
  const agents = [
    { name: 'Codex', icon: 'icons/codex.svg' },
    { name: 'Claude Code', icon: 'icons/claude.svg' },
    { name: 'OpenCode', icon: 'icons/opencode.svg' },
    { name: 'Antigravity', icon: 'icons/antigravity.svg' },
  ];

  if (aspect === '9x16') {
    return (
      <AbsoluteFill>
        <PortraitHeader
          badge="Modex v0.2.0-beta.1"
          headline={lang === 'vi' ? 'Một mình bạn.\nCả đội 4 AI.' : 'Just you.\nA 4-agent team.'}
        />
        <div style={{ position: 'absolute', left: 0, right: 0, top: 342, display: 'flex', justifyContent: 'center', gap: 10, flexWrap: 'wrap' }}>
          {agents.map((a) => (
            <div key={a.name} style={{ display: 'flex', alignItems: 'center', gap: 7, padding: '7px 14px', borderRadius: 999, background: 'rgba(24,24,37,0.84)', border: '1px solid rgba(205,214,244,0.18)', color: '#cdd6f4', fontFamily: FONT, fontSize: 19, fontWeight: 600 }}>
              <Img src={staticFile(a.icon)} style={{ width: 18, height: 18 }} />
              <span>{a.name}</span>
            </div>
          ))}
        </div>
        <div style={{ position: 'absolute', left: 265, top: 430, transform: `translateY(${rise}px)` }}>
          <PhoneFrame src="screens/android_glass_chat_dark.png" width={500} height={1055} durationFrames={durationFrames} />
        </div>
      </AbsoluteFill>
    );
  }

  return (
    <AbsoluteFill
      style={{
        display: 'flex',
        flexDirection: 'row',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '60px 96px 120px',
      }}
    >
      <div style={{ width: 780, transform: `translateY(${rise}px)` }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 20, marginBottom: 24 }}>
          <Img src={staticFile('icons/modex-mark.svg')} style={{ width: 72, height: 72, borderRadius: 18 }} />
          <div style={{ padding: '8px 20px', borderRadius: 999, background: 'rgba(137,180,250,0.18)', border: '1px solid rgba(137,180,250,0.40)', color: '#89b4fa', fontFamily: FONT, fontSize: 21, fontWeight: 600 }}>
            v0.2.0-beta.1 · Zero-Trust BYO Host
          </div>
        </div>
        <h1 style={{ margin: 0, color: '#f0f4ff', fontFamily: FONT, fontSize: 66, fontWeight: 800, lineHeight: 1.07, letterSpacing: '-0.03em', whiteSpace: 'pre-line' }}>
          {lang === 'vi' ? 'Một mình bạn.\nCả một đội 4 AI.' : 'Just you.\nA 4-agent team.'}
        </h1>
        <p style={{ margin: '20px 0 30px', color: '#bac2de', fontFamily: FONT, fontSize: 24, whiteSpace: 'nowrap' }}>
          Modex Desktop · Android Liquid Glass · Horizon TUI · Cloud Relay
        </p>
        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap' }}>
          {agents.map((a) => (
            <div key={a.name} style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '10px 18px', borderRadius: 999, background: 'rgba(24,24,37,0.84)', border: '1px solid rgba(205,214,244,0.18)', color: '#cdd6f4', fontFamily: FONT, fontSize: 20, fontWeight: 600 }}>
              <Img src={staticFile(a.icon)} style={{ width: 22, height: 22 }} />
              <span>{a.name}</span>
            </div>
          ))}
        </div>
      </div>

      <div style={{ position: 'relative', width: 880, height: 610 }}>
        <div style={{ position: 'absolute', right: 0, top: 44, width: 760, height: 454, borderRadius: 18, overflow: 'hidden', border: '1.5px solid rgba(205,214,244,0.22)', boxShadow: '0 20px 42px -14px rgba(0,0,0,0.78)', transform: `translateY(${rise * 0.8}px)` }}>
          <Img src={staticFile('screens/desktop_glass_chat.png')} style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
        </div>
        <div style={{ position: 'absolute', left: 0, bottom: 6, transform: `translateY(${rise * 1.1}px)` }}>
          <PhoneFrame src="screens/android_glass_chat_dark.png" width={246} height={519} durationFrames={durationFrames} />
        </div>
      </div>
    </AbsoluteFill>
  );
};

export const ModexStory: React.FC<{ timeline: TrackTimeline; aspect: Aspect }> = ({ timeline, aspect }) => {
  const frame = useCurrentFrame();
  const progressPct = (frame / Math.max(1, timeline.totalFrames - 1)) * 100;
  const lang = timeline.lang;
  const isPort = aspect === '9x16';

  const orchStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.22, x: 0.55, y: 0.19, scale: 1.80, label: lang === 'vi' ? '4 vai trò · Worktree' : '4 roles · Worktree' },
        { at: 0.60, x: 0.85, y: 0.42, scale: 1.96, cursorX: 0.92, cursorY: 0.439, click: true, label: lang === 'vi' ? 'Duyệt 1 chạm' : '1-tap Approve' },
      ]
    : [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.22, x: 0.55, y: 0.19, scale: 1.42, label: lang === 'vi' ? '4 vai trò · Git worktree cô lập' : '4 roles · Isolated worktree' },
        { at: 0.60, x: 0.84, y: 0.42, scale: 1.54, cursorX: 0.92, cursorY: 0.439, click: true, label: lang === 'vi' ? 'Duyệt 1 chạm trước khi merge' : '1-tap Deployer gate' },
      ];

  const chromeStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.20, x: 0.38, y: 0.49, scale: 1.82, label: lang === 'vi' ? 'Tag @tab Chrome' : 'Tag live @tab' },
        { at: 0.48, x: 0.77, y: 0.56, scale: 1.88, label: lang === 'vi' ? 'Live stream' : 'Live stream' },
        { at: 0.74, x: 0.74, y: 0.94, scale: 2.02, cursorX: 0.88, cursorY: 0.972, click: true, label: 'Panic Stop' },
      ]
    : [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.18, x: 0.38, y: 0.49, scale: 1.42, label: lang === 'vi' ? 'Tag @tab Chrome thật' : 'Tag live Chrome @tab' },
        { at: 0.46, x: 0.77, y: 0.56, scale: 1.46, label: lang === 'vi' ? 'Stream trực tiếp' : 'Live browser stream' },
        { at: 0.74, x: 0.74, y: 0.95, scale: 1.54, cursorX: 0.585, cursorY: 0.972, click: true, label: 'Take Over / Panic Stop' },
      ];

  const diffStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.28, x: 0.86, y: 0.56, scale: 1.98, cursorX: 0.912, cursorY: 0.558, click: true, label: 'Stage hunk' },
      ]
    : [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.22, x: 0.85, y: 0.56, scale: 1.54, cursorX: 0.912, cursorY: 0.558, click: true, label: 'Stage hunk' },
        { at: 0.62, x: 0.82, y: 0.94, scale: 1.50, cursorX: 0.806, cursorY: 0.978, click: true, label: 'DCO Commit' },
      ];

  const tuiStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.48, x: 0.5, y: 0.5, scale: isPort ? 1.24 : 1.06, label: 'Ctrl+G · /prompts' },
  ];

  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e' }}>
      <AmbientBackdrop />
      <Audio src={staticFile(timeline.audioFile)} />

      {timeline.scenes.map((sc) => {
        const fKin = Math.round(sc.durationFrames * 0.36);
        const fHero = sc.durationFrames - fKin;
        const fDiff = Math.round(sc.durationFrames * 0.54);
        const fTui = sc.durationFrames - fDiff;
        const fTwist = Math.round(sc.durationFrames * 0.38);
        const fOutro = sc.durationFrames - fTwist;

        return (
          <Sequence key={sc.id} from={sc.startFrame} durationInFrames={sc.durationFrames}>
            {sc.id === 'hook_kinetic' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fKin}>
                  <KineticTitleCard
                    aspect={aspect}
                    eyebrow="Modex v0.2.0-beta.1"
                    headline={lang === 'vi' ? '4 AI.\n1 WORKTREE.\nMÁY CỦA BẠN.' : '4 AGENTS.\n1 WORKTREE.\nYOUR MACHINE.'}
                    subline={lang === 'vi' ? 'Claude · Codex · OpenCode · Antigravity' : 'Claude · Codex · OpenCode · Antigravity'}
                    accent="#89b4fa"
                    durationFrames={fKin}
                    sfx="whoosh"
                  />
                </Sequence>
                <Sequence from={fKin} durationInFrames={fHero}>
                  <HeroSplit aspect={aspect} lang={lang} durationFrames={fHero} />
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id === 'orchestrator' && (
              <AbsoluteFill>
                {isPort ? (
                  <PortraitHeader badge={sc.badge} headline={lang === 'vi' ? '4 AI chuyền bóng\ntrên worktree riêng' : '4 agents chained\nin one worktree'} accent="#a6e3a1" />
                ) : (
                  <BadgePill text={sc.badge} accent="#a6e3a1" />
                )}
                <DesktopCameraStage src="screens/desktop_glass_orchestrator.png" durationFrames={sc.durationFrames} aspect={aspect} keyframes={orchStops} accent="#a6e3a1" />
              </AbsoluteFill>
            )}

            {sc.id === 'mobile_pocket' && (
              <AbsoluteFill>
                {isPort ? (
                  <>
                    <PortraitHeader badge={sc.badge} headline={lang === 'vi' ? 'Rời bàn vẫn kiểm soát\ntừ túi quần' : 'Full control\nfrom your pocket'} accent="#cba6f7" />
                    <div style={{ position: 'absolute', left: 265, top: 410 }}>
                      <PhoneFrame src="screens/android_glass_chat_dark.png" altSrc="screens/android_safety_gates.png" crossfadeAt={0.48} width={500} height={1055} durationFrames={sc.durationFrames} accent="#cba6f7" />
                    </div>
                  </>
                ) : (
                  <>
                    <BadgePill text={sc.badge} accent="#cba6f7" />
                    <div style={{ position: 'absolute', left: 300, top: 102 }}>
                      <PhoneFrame src="screens/android_glass_chat_dark.png" altSrc="screens/android_safety_gates.png" crossfadeAt={0.46} width={384} height={811} durationFrames={sc.durationFrames} accent="#cba6f7" />
                    </div>
                    <div style={{ position: 'absolute', left: 790, top: 240, width: 830, display: 'flex', flexDirection: 'column', gap: 24 }}>
                      <div style={{ padding: '36px 40px', borderRadius: 24, background: 'rgba(24,24,37,0.86)', border: '1.5px solid rgba(203,166,247,0.45)', boxShadow: '0 16px 34px -12px rgba(0,0,0,0.75)' }}>
                        <div style={{ fontFamily: FONT, fontSize: 17, fontWeight: 700, letterSpacing: '0.08em', color: '#cba6f7', marginBottom: 10 }}>
                          {lang === 'vi' ? 'ĐỒNG BỘ TỨC THÌ · KHÔNG CROP' : 'SYNCED LIVE · FULL FRAME'}
                        </div>
                        <div style={{ fontFamily: FONT, fontSize: 44, fontWeight: 800, color: '#f0f4ff', letterSpacing: '-0.025em', marginBottom: 12 }}>
                          {lang === 'vi' ? 'Dark & Light Liquid Glass' : 'Dark & Light Liquid Glass'}
                        </div>
                        <p style={{ margin: 0, fontFamily: FONT, fontSize: 24, lineHeight: 1.46, color: '#bac2de' }}>
                          {lang === 'vi'
                            ? 'Đứng dậy đi lấy cà phê, phiên vẫn chạy sống ngay trên điện thoại. Mọi lệnh nhạy cảm dừng chờ duyệt 1 chạm kèm Git Checkpoint.'
                            : 'Grab coffee while the exact same turn keeps streaming. Sensitive actions pause for one-tap approval backed by Git checkpoints.'}
                        </p>
                      </div>
                    </div>
                  </>
                )}
              </AbsoluteFill>
            )}

            {sc.id === 'real_chrome' && (
              <AbsoluteFill>
                {isPort ? (
                  <PortraitHeader badge={sc.badge} headline={lang === 'vi' ? 'Tag thẳng tab\nChrome thật của bạn' : 'Drive your real\nChrome tab live'} />
                ) : (
                  <BadgePill text={sc.badge} />
                )}
                <DesktopCameraStage src="screens/desktop_glass_computer_use.png" durationFrames={sc.durationFrames} aspect={aspect} keyframes={chromeStops} accent="#89b4fa" />
              </AbsoluteFill>
            )}

            {sc.id === 'diff_and_tui' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fDiff}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Desktop · Git Diff" headline={lang === 'vi' ? 'Stage hunk & Commit\nchuẩn từng dòng' : 'Surgical diff &\nDCO commit'} accent="#cba6f7" />
                    ) : (
                      <BadgePill text="Desktop · Git Diff" accent="#cba6f7" />
                    )}
                    <DesktopCameraStage src="screens/desktop_glass_diff.png" durationFrames={fDiff} aspect={aspect} keyframes={diffStops} accent="#cba6f7" />
                  </AbsoluteFill>
                </Sequence>
                <Sequence from={fDiff} durationInFrames={fTui}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Horizon TUI · Pure Go" headline={lang === 'vi' ? 'Thuần phím siêu tốc\ntrong Terminal' : 'Keyboard-first\nover SSH'} accent="#a6e3a1" />
                    ) : (
                      <BadgePill text="Horizon TUI · Pure Go" accent="#a6e3a1" />
                    )}
                    <DesktopCameraStage src="screens/tui_horizon_prompts.png" altSrc="screens/tui_prompts_modal.png" crossfadeAt={0.42} durationFrames={fTui} aspect={aspect} keyframes={tuiStops} accent="#a6e3a1" isTui />
                  </AbsoluteFill>
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id === 'twist_outro' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fTwist}>
                  <KineticTitleCard
                    aspect={aspect}
                    eyebrow={lang === 'vi' ? 'Cú twist cuối cùng' : 'The plot twist'}
                    headline={lang === 'vi' ? 'KHÔNG CLOUD.\nKHÔNG GIỮ KEY.\n$0.' : 'NO PAYWALL.\nNO CLOUD KEYS.\n$0.'}
                    subline={lang === 'vi' ? '100% miễn phí · Mã nguồn mở AGPLv3' : '100% free · Open source AGPLv3'}
                    accent="#a6e3a1"
                    durationFrames={fTwist}
                    sfx="whoosh"
                  />
                </Sequence>
                <Sequence from={fTwist} durationInFrames={fOutro}>
                  <MicDropOutro aspect={aspect} lang={lang} durationFrames={fOutro} />
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id !== 'twist_outro' && <CaptionBar caption={sc.caption} durationFrames={sc.durationFrames} aspect={aspect} />}
          </Sequence>
        );
      })}

      <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: isPort ? 8 : 6, background: 'rgba(205,214,244,0.12)' }}>
        <div style={{ height: '100%', width: `${progressPct}%`, background: '#89b4fa' }} />
      </div>
    </AbsoluteFill>
  );
};
