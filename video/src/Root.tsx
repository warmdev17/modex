import React from 'react';
import { Composition } from 'remotion';
import { ModexDemo, type LangTimeline } from './ModexDemo';
import timelineData from './timeline.json';

const tl = timelineData as unknown as { en: LangTimeline; vi: LangTimeline };

export const RemotionRoot: React.FC = () => {
  return (
    <>
      <Composition
        id="ModexDemoEN"
        component={ModexDemo}
        durationInFrames={tl.en.totalFrames}
        fps={tl.en.fps}
        width={1920}
        height={1080}
        defaultProps={{ timeline: tl.en }}
      />
      <Composition
        id="ModexDemoVI"
        component={ModexDemo}
        durationInFrames={tl.vi.totalFrames}
        fps={tl.vi.fps}
        width={1920}
        height={1080}
        defaultProps={{ timeline: tl.vi }}
      />
    </>
  );
};
