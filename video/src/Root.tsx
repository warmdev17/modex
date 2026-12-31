import React from 'react';
import { Composition } from 'remotion';
import type { Aspect, TrackTimeline } from './CameraStage';
import { ModexRoast } from './ModexRoast';
import { ModexStory } from './ModexStory';
import { ModexTeaser } from './ModexTeaser';
import timelineData from './timeline.json';

const tl = timelineData as unknown as Record<string, TrackTimeline>;

const STORY_COMP: React.FC<{ timeline: TrackTimeline; aspect: Aspect }> = ModexStory;
const ROAST_COMP: React.FC<{ timeline: TrackTimeline; aspect: Aspect }> = ModexRoast;
const TEASER_COMP: React.FC<{ timeline: TrackTimeline; aspect: Aspect }> = ModexTeaser;

export const RemotionRoot: React.FC = () => {
  const entries: Array<{
    id: string;
    comp: React.FC<{ timeline: TrackTimeline; aspect: Aspect }>;
    key: string;
    aspect: Aspect;
  }> = [
    // Direction 1: Cinematic Story (16:9 + 9:16 × VI + EN)
    { id: 'ModexStory16x9VI', comp: STORY_COMP, key: 'story_vi', aspect: '16x9' },
    { id: 'ModexStory16x9EN', comp: STORY_COMP, key: 'story_en', aspect: '16x9' },
    { id: 'ModexStory9x16VI', comp: STORY_COMP, key: 'story_vi', aspect: '9x16' },
    { id: 'ModexStory9x16EN', comp: STORY_COMP, key: 'story_en', aspect: '9x16' },
    // Direction 2: Dev-Pain Roast (16:9 + 9:16 × VI + EN)
    { id: 'ModexRoast16x9VI', comp: ROAST_COMP, key: 'roast_vi', aspect: '16x9' },
    { id: 'ModexRoast16x9EN', comp: ROAST_COMP, key: 'roast_en', aspect: '16x9' },
    { id: 'ModexRoast9x16VI', comp: ROAST_COMP, key: 'roast_vi', aspect: '9x16' },
    { id: 'ModexRoast9x16EN', comp: ROAST_COMP, key: 'roast_en', aspect: '9x16' },
    // Direction 3: Kinetic Teaser (16:9 + 9:16 × VI + EN)
    { id: 'ModexTeaser16x9VI', comp: TEASER_COMP, key: 'teaser_vi', aspect: '16x9' },
    { id: 'ModexTeaser16x9EN', comp: TEASER_COMP, key: 'teaser_en', aspect: '16x9' },
    { id: 'ModexTeaser9x16VI', comp: TEASER_COMP, key: 'teaser_vi', aspect: '9x16' },
    { id: 'ModexTeaser9x16EN', comp: TEASER_COMP, key: 'teaser_en', aspect: '9x16' },
  ];

  return (
    <>
      {entries.map((e) => {
        const track = tl[e.key];
        const width = e.aspect === '16x9' ? 1920 : 1080;
        const height = e.aspect === '16x9' ? 1080 : 1920;
        return (
          <Composition
            key={e.id}
            id={e.id}
            component={e.comp}
            durationInFrames={track.totalFrames}
            fps={track.fps}
            width={width}
            height={height}
            defaultProps={{ timeline: track, aspect: e.aspect }}
          />
        );
      })}
    </>
  );
};
