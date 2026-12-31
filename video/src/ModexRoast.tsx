import React from 'react';
import {
  AbsoluteFill,
  Audio,
  Sequence,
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
  KineticTitleCard,
  MicDropOutro,
  PhoneFrame,
  PortraitHeader,
  type TrackTimeline,
} from './CameraStage';

export const ModexRoast: React.FC<{ timeline: TrackTimeline; aspect: Aspect }> = ({ timeline, aspect }) => {
  const frame = useCurrentFrame();
  const progressPct = (frame / Math.max(1, timeline.totalFrames - 1)) * 100;
  const lang = timeline.lang;
  const isPort = aspect === '9x16';

  const orchStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.22, x: 0.55, y: 0.19, scale: 1.80, label: lang === 'vi' ? '4 vai trò · Worktree' : '4 roles · Worktree' },
        { at: 0.58, x: 0.85, y: 0.42, scale: 1.96, cursorX: 0.92, cursorY: 0.439, click: true, label: lang === 'vi' ? 'Duyệt 1 chạm' : '1-tap Approve' },
      ]
    : [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.22, x: 0.55, y: 0.19, scale: 1.42, label: lang === 'vi' ? '4 AI · 1 Git worktree' : '4 agents · 1 worktree' },
        { at: 0.58, x: 0.84, y: 0.42, scale: 1.54, cursorX: 0.92, cursorY: 0.439, click: true, label: lang === 'vi' ? 'Duyệt 1 chạm' : '1-tap Approve' },
      ];

  const chromeStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.34, x: 0.77, y: 0.56, scale: 1.88, label: lang === 'vi' ? 'Chrome thật' : 'Live Chrome' },
        { at: 0.68, x: 0.74, y: 0.94, scale: 2.02, cursorX: 0.88, cursorY: 0.972, click: true, label: 'Panic Stop' },
      ]
    : [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.32, x: 0.77, y: 0.56, scale: 1.46, label: lang === 'vi' ? 'Chrome thật' : 'Live Chrome' },
        { at: 0.66, x: 0.74, y: 0.95, scale: 1.54, cursorX: 0.88, cursorY: 0.972, click: true, label: 'Panic Stop' },
      ];

  const tuiStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.48, x: 0.5, y: 0.5, scale: isPort ? 1.24 : 1.06, label: 'Ctrl+G · /prompts' },
  ];

  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e' }}>
      <AmbientBackdrop accent="#cba6f7" />
      <Audio src={staticFile(timeline.audioFile)} />

      {timeline.scenes.map((sc) => {
        const fPhone = Math.round(sc.durationFrames * 0.46);
        const fChrome = sc.durationFrames - fPhone;
        const fTui = Math.round(sc.durationFrames * 0.42);
        const fOutro = sc.durationFrames - fTui;

        return (
          <Sequence key={sc.id} from={sc.startFrame} durationInFrames={sc.durationFrames}>
            {sc.id === 'pain_hook' && (
              <KineticTitleCard
                aspect={aspect}
                eyebrow={lang === 'vi' ? 'Nghe quen không?' : 'Sound painfully familiar?'}
                headline={lang === 'vi' ? 'MỞ 4 TERMINAL\nĐỂ ĐỢI BẤM YES?' : '4 TERMINALS.\nSTILL FROZEN?'}
                chips={
                  lang === 'vi'
                    ? [
                        { label: '✕ 4 tab terminal rời rạc', color: '#f38ba8', strike: true },
                        { label: '✕ $20/tháng bọc cloud', color: '#fab387', strike: true },
                        { label: '✕ Kẹt chờ "Approve? [y/N]"', color: '#f38ba8', strike: true },
                      ]
                    : [
                        { label: '✕ 4 messy terminal tabs', color: '#f38ba8', strike: true },
                        { label: '✕ $20/mo cloud wrapper', color: '#fab387', strike: true },
                        { label: '✕ Frozen at "Approve? [y/N]"', color: '#f38ba8', strike: true },
                      ]
                }
                accent="#f38ba8"
                durationFrames={sc.durationFrames}
                sfx="whoosh"
              />
            )}

            {sc.id === 'orch_slam' && (
              <AbsoluteFill>
                {isPort ? (
                  <PortraitHeader badge="Multi-Agent Orchestrator" headline={lang === 'vi' ? 'Dẹp hỗn loạn.\n4 AI chung 1 pipeline.' : 'Kill the chaos.\n1 clean pipeline.'} accent="#a6e3a1" />
                ) : (
                  <BadgePill text="Multi-Agent Orchestrator" accent="#a6e3a1" />
                )}
                <DesktopCameraStage src="screens/desktop_glass_orchestrator.png" durationFrames={sc.durationFrames} aspect={aspect} keyframes={orchStops} accent="#a6e3a1" />
              </AbsoluteFill>
            )}

            {sc.id === 'phone_chrome' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fPhone}>
                  <AbsoluteFill>
                    {isPort ? (
                      <>
                        <PortraitHeader badge="Android · Liquid Glass" headline={lang === 'vi' ? 'Ra đường vẫn duyệt\n1 chạm' : 'Approve on the move\nin 1 tap'} accent="#cba6f7" />
                        <div style={{ position: 'absolute', left: 265, top: 410 }}>
                          <PhoneFrame src="screens/android_glass_chat_dark.png" altSrc="screens/android_safety_gates.png" crossfadeAt={0.44} width={500} height={1055} durationFrames={fPhone} accent="#cba6f7" />
                        </div>
                      </>
                    ) : (
                      <>
                        <BadgePill text="Android · Liquid Glass" accent="#cba6f7" />
                        <div style={{ position: 'absolute', left: 300, top: 102 }}>
                          <PhoneFrame src="screens/android_glass_chat_dark.png" altSrc="screens/android_safety_gates.png" crossfadeAt={0.44} width={384} height={811} durationFrames={fPhone} accent="#cba6f7" />
                        </div>
                        <div style={{ position: 'absolute', left: 790, top: 270, width: 820, padding: '38px 42px', borderRadius: 26, background: 'rgba(24,24,37,0.86)', border: '1.5px solid rgba(203,166,247,0.45)', boxShadow: '0 16px 34px -12px rgba(0,0,0,0.75)' }}>
                          <div style={{ color: '#cba6f7', fontSize: 18, fontWeight: 700, letterSpacing: '0.08em', marginBottom: 10, fontFamily: 'Archivo, Inter, sans-serif' }}>
                            {lang === 'vi' ? 'DUYỆT LỆNH TỪ TÚI QUẦN' : 'POCKET SAFETY GATES'}
                          </div>
                          <div style={{ color: '#f0f4ff', fontSize: 46, fontWeight: 800, letterSpacing: '-0.025em', lineHeight: 1.08, fontFamily: 'Archivo, Inter, sans-serif' }}>
                            {lang === 'vi' ? 'Không bao giờ kẹt chờ bấm Yes nữa.' : 'Never stall on [y/N] again.'}
                          </div>
                        </div>
                      </>
                    )}
                  </AbsoluteFill>
                </Sequence>
                <Sequence from={fPhone} durationInFrames={fChrome}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Computer Use v3" headline={lang === 'vi' ? 'AI bấm Chrome thật\nPanic Stop 1 giây' : 'Real Chrome QA\nInstant Panic Stop'} />
                    ) : (
                      <BadgePill text="Computer Use v3 · Live Chrome" />
                    )}
                    <DesktopCameraStage src="screens/desktop_glass_computer_use.png" durationFrames={fChrome} aspect={aspect} keyframes={chromeStops} accent="#89b4fa" />
                  </AbsoluteFill>
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id === 'tui_zero_twist' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fTui}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Horizon TUI · Pure Go" headline={lang === 'vi' ? 'Vẫn có Terminal\ncho dân mê phím' : 'Pure-Go TUI\nfor key lovers'} accent="#a6e3a1" />
                    ) : (
                      <BadgePill text="Horizon TUI · Pure Go" accent="#a6e3a1" />
                    )}
                    <DesktopCameraStage src="screens/tui_horizon_prompts.png" altSrc="screens/tui_prompts_modal.png" crossfadeAt={0.42} durationFrames={fTui} aspect={aspect} keyframes={tuiStops} accent="#a6e3a1" isTui />
                  </AbsoluteFill>
                </Sequence>
                <Sequence from={fTui} durationInFrames={fOutro}>
                  <MicDropOutro
                    aspect={aspect}
                    lang={lang}
                    durationFrames={fOutro}
                    headline={lang === 'vi' ? 'GIÁ BAO NHIÊU? 0 ĐỒNG.' : 'THE PRICE? $0 FOREVER.'}
                    subline={lang === 'vi' ? 'Không gói Basic/Plus/Pro · Mã nguồn mở AGPLv3' : 'No Basic/Plus/Pro paywalls · Open source AGPLv3'}
                    showRelay={!isPort}
                  />
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id !== 'tui_zero_twist' && <CaptionBar caption={sc.caption} durationFrames={sc.durationFrames} aspect={aspect} />}
          </Sequence>
        );
      })}

      <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: isPort ? 8 : 6, background: 'rgba(205,214,244,0.12)' }}>
        <div style={{ height: '100%', width: `${progressPct}%`, background: '#cba6f7' }} />
      </div>
    </AbsoluteFill>
  );
};
