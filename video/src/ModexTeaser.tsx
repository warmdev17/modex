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

export const ModexTeaser: React.FC<{ timeline: TrackTimeline; aspect: Aspect }> = ({ timeline, aspect }) => {
  const frame = useCurrentFrame();
  const progressPct = (frame / Math.max(1, timeline.totalFrames - 1)) * 100;
  const lang = timeline.lang;
  const isPort = aspect === '9x16';

  const orchStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.34, x: 0.85, y: 0.42, scale: 1.96, cursorX: 0.92, cursorY: 0.439, click: true, label: 'Approve' },
      ]
    : [
        { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
        { at: 0.32, x: 0.84, y: 0.42, scale: 1.54, cursorX: 0.92, cursorY: 0.439, click: true, label: '1-tap Approve' },
      ];

  const chromeStops: CameraKeyframe[] = isPort
    ? [
        { at: 0, x: 0.77, y: 0.56, scale: 1.80 },
        { at: 0.45, x: 0.74, y: 0.94, scale: 2.02, cursorX: 0.88, cursorY: 0.972, click: true, label: 'Panic Stop' },
      ]
    : [
        { at: 0, x: 0.77, y: 0.56, scale: 1.38 },
        { at: 0.42, x: 0.74, y: 0.95, scale: 1.54, cursorX: 0.88, cursorY: 0.972, click: true, label: 'Panic Stop' },
      ];

  const tuiStops: CameraKeyframe[] = [
    { at: 0, x: 0.5, y: 0.5, scale: 1.0 },
    { at: 0.42, x: 0.5, y: 0.5, scale: isPort ? 1.18 : 1.05, label: 'Ctrl+G' },
  ];

  return (
    <AbsoluteFill style={{ backgroundColor: '#1e1e2e' }}>
      <AmbientBackdrop accent="#a6e3a1" />
      <Audio src={staticFile(timeline.audioFile)} />

      {timeline.scenes.map((sc) => {
        const fFlash = Math.round(sc.durationFrames * 0.34);
        const fOrch = sc.durationFrames - fFlash;
        const fPhone = Math.round(sc.durationFrames * 0.45);
        const fChrome = sc.durationFrames - fPhone;
        const fTui = Math.round(sc.durationFrames * 0.36);
        const fFinal = sc.durationFrames - fTui;

        return (
          <Sequence key={sc.id} from={sc.startFrame} durationInFrames={sc.durationFrames}>
            {sc.id === 'agents_4' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fFlash}>
                  <KineticTitleCard
                    aspect={aspect}
                    eyebrow="Modex v0.2.0-beta.1"
                    headline={lang === 'vi' ? '4 AI.\n1 BUỒNG LÁI.' : '4 AGENTS.\n1 COCKPIT.'}
                    chips={[
                      { label: 'Claude · Plan', color: '#fab387' },
                      { label: 'Codex · Build', color: '#89b4fa' },
                      { label: 'OpenCode · Review', color: '#cba6f7' },
                      { label: 'Antigravity · Deploy', color: '#a6e3a1' },
                    ]}
                    accent="#89b4fa"
                    durationFrames={fFlash}
                    sfx="whoosh"
                  />
                </Sequence>
                <Sequence from={fFlash} durationInFrames={fOrch}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Multi-Agent Orchestrator" headline={lang === 'vi' ? '1 Git worktree.\nDuyệt 1 chạm.' : '1 worktree.\n1-tap approve.'} accent="#a6e3a1" />
                    ) : (
                      <BadgePill text="Multi-Agent Orchestrator" accent="#a6e3a1" />
                    )}
                    <DesktopCameraStage src="screens/desktop_glass_orchestrator.png" durationFrames={fOrch} aspect={aspect} keyframes={orchStops} accent="#a6e3a1" />
                  </AbsoluteFill>
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id === 'mobile_chrome' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fPhone}>
                  <AbsoluteFill>
                    {isPort ? (
                      <>
                        <PortraitHeader badge="Android · Liquid Glass" headline="Dark & Light Glass" accent="#cba6f7" />
                        <div style={{ position: 'absolute', left: 265, top: 410 }}>
                          <PhoneFrame src="screens/android_glass_chat_dark.png" altSrc="screens/android_glass_chat_light.png" crossfadeAt={0.42} width={500} height={1055} durationFrames={fPhone} accent="#cba6f7" />
                        </div>
                      </>
                    ) : (
                      <>
                        <BadgePill text="Android · Liquid Glass" accent="#cba6f7" />
                        <div style={{ position: 'absolute', left: 300, top: 102 }}>
                          <PhoneFrame src="screens/android_glass_chat_dark.png" altSrc="screens/android_glass_chat_light.png" crossfadeAt={0.42} width={384} height={811} durationFrames={fPhone} accent="#cba6f7" />
                        </div>
                        <div style={{ position: 'absolute', left: 790, top: 310, width: 820, color: '#f0f4ff', fontFamily: 'Archivo, Inter, sans-serif', fontSize: 64, fontWeight: 800, lineHeight: 1.08, letterSpacing: '-0.03em', whiteSpace: 'pre-line' }}>
                          {lang === 'vi' ? 'Duyệt 1 chạm.\nMượt cả tối lẫn sáng.' : '1-tap approvals.\nDark & Light Glass.'}
                        </div>
                      </>
                    )}
                  </AbsoluteFill>
                </Sequence>
                <Sequence from={fPhone} durationInFrames={fChrome}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Live Chrome" headline={lang === 'vi' ? 'Chrome thật.\nPanic Stop tức thì.' : 'Real Chrome.\nInstant Stop.'} />
                    ) : (
                      <BadgePill text="Computer Use v3 · Live Chrome" />
                    )}
                    <DesktopCameraStage src="screens/desktop_glass_computer_use.png" durationFrames={fChrome} aspect={aspect} keyframes={chromeStops} accent="#89b4fa" />
                  </AbsoluteFill>
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id === 'tui_zero' && (
              <AbsoluteFill>
                <Sequence from={0} durationInFrames={fTui}>
                  <AbsoluteFill>
                    {isPort ? (
                      <PortraitHeader badge="Horizon TUI" headline={lang === 'vi' ? 'Đồng bộ Terminal' : 'Pure-Go TUI'} accent="#a6e3a1" />
                    ) : (
                      <BadgePill text="Horizon TUI · Pure Go" accent="#a6e3a1" />
                    )}
                    <DesktopCameraStage src="screens/tui_horizon_prompts.png" durationFrames={fTui} aspect={aspect} keyframes={tuiStops} accent="#a6e3a1" isTui />
                  </AbsoluteFill>
                </Sequence>
                <Sequence from={fTui} durationInFrames={fFinal}>
                  <MicDropOutro
                    aspect={aspect}
                    lang={lang}
                    durationFrames={fFinal}
                    headline="$0 · AGPLv3 · modex.io.vn"
                    subline={lang === 'vi' ? 'Không thuê cloud · Không giữ API key' : 'Zero cloud lock-in · Zero paywalls'}
                    showRelay={false}
                  />
                </Sequence>
              </AbsoluteFill>
            )}

            {sc.id !== 'tui_zero' && <CaptionBar caption={sc.caption} durationFrames={sc.durationFrames} aspect={aspect} />}
          </Sequence>
        );
      })}

      <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: isPort ? 8 : 6, background: 'rgba(205,214,244,0.12)' }}>
        <div style={{ height: '100%', width: `${progressPct}%`, background: '#a6e3a1' }} />
      </div>
    </AbsoluteFill>
  );
};
