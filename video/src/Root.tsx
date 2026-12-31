import React from 'react';
import { Composition } from 'remotion';
import { ModexDemo, type LangTimeline } from './ModexDemo';
import { ModexTikTok } from './ModexTikTok';
import timelineData from './timeline.json';

const tl = timelineData as unknown as {
  landscape_en: LangTimeline;
  landscape_vi: LangTimeline;
  tiktok_en: LangTimeline;
  tiktok_vi: LangTimeline;
};

export const RemotionRoot: React.FC = () => {
  return (
    <>
      <Composition
        id="ModexDemoEN"
        component={ModexDemo}
        durationInFrames={tl.landscape_en.totalFrames}
        fps={tl.landscape_en.fps}
        width={1920}
        height={1080}
        defaultProps={{ timeline: tl.landscape_en }}
      />
      <Composition
        id="ModexDemoVI"
        component={ModexDemo}
        durationInFrames={tl.landscape_vi.totalFrames}
        fps={tl.landscape_vi.fps}
        width={1920}
        height={1080}
        defaultProps={{ timeline: tl.landscape_vi }}
      />
      <Composition
        id="ModexTikTokVI"
        component={ModexTikTok}
        durationInFrames={tl.tiktok_vi.totalFrames}
        fps={tl.tiktok_vi.fps}
        width={1080}
        height={1920}
        defaultProps={{ timeline: tl.tiktok_vi }}
      />
      <Composition
        id="ModexTikTokEN"
        component={ModexTikTok}
        durationInFrames={tl.tiktok_en.totalFrames}
        fps={tl.tiktok_en.fps}
        width={1080}
        height={1920}
        defaultProps={{ timeline: tl.tiktok_en }}
      />
    </>
  );
};
