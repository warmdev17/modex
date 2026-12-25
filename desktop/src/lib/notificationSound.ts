export type ModexSoundKind = 'notify' | 'chime';

const SOUND_COOLDOWN_MS = 400;

let sharedAudioCtx: AudioContext | null = null;
let lastPlayedAtMs = 0;

function resolveAudioContext(): AudioContext | null {
  if (typeof window === 'undefined') return null;
  const Ctor =
    window.AudioContext ??
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (typeof Ctor !== 'function') return null;
  if (!sharedAudioCtx) {
    try {
      sharedAudioCtx = new Ctor();
    } catch {
      return null;
    }
  }
  if (sharedAudioCtx.state === 'suspended') {
    void sharedAudioCtx.resume?.().catch(() => {});
  }
  return sharedAudioCtx;
}

export function playModexSound(kind: ModexSoundKind): boolean {
  const nowMs = Date.now();
  if (lastPlayedAtMs > 0 && nowMs - lastPlayedAtMs < SOUND_COOLDOWN_MS) return true;
  const ctx = resolveAudioContext();
  if (!ctx) return false;
  lastPlayedAtMs = nowMs;

  const isNotify = kind === 'notify';
  const notes = isNotify
    ? [
        { freq: 987.77, start: 0, dur: 0.105, decay: 9.5 },
        { freq: 1318.51, start: 0.123, dur: 0.147, decay: 10.5 },
      ]
    : [
        { freq: 783.99, start: 0, dur: 0.082, decay: 12.0 },
        { freq: 987.77, start: 0.094, dur: 0.096, decay: 13.5 },
      ];
  const peak = isNotify ? 0.24 : 0.13;
  const harmonicRatio = isNotify ? 0.16 : 0.1;

  try {
    const t0 = ctx.currentTime;
    for (const note of notes) {
      const master = ctx.createGain();
      master.connect(ctx.destination);
      const start = t0 + note.start;
      const end = start + note.dur;
      master.gain.setValueAtTime(0.0001, start);
      master.gain.linearRampToValueAtTime(peak, start + 0.008);
      master.gain.exponentialRampToValueAtTime(0.0001, end);

      const osc1 = ctx.createOscillator();
      osc1.type = 'sine';
      osc1.frequency.setValueAtTime(note.freq, start);
      const g1 = ctx.createGain();
      g1.gain.setValueAtTime(1 / (1 + harmonicRatio), start);
      osc1.connect(g1).connect(master);

      const osc2 = ctx.createOscillator();
      osc2.type = 'sine';
      osc2.frequency.setValueAtTime(note.freq * 2, start);
      const g2 = ctx.createGain();
      g2.gain.setValueAtTime(harmonicRatio / (1 + harmonicRatio), start);
      osc2.connect(g2).connect(master);

      osc1.start(start);
      osc2.start(start);
      osc1.stop(end + 0.01);
      osc2.stop(end + 0.01);
    }
    return ctx.state === 'running';
  } catch {
    // Ignore Web Audio runtime restrictions.
    return false;
  }
}

export function resetModexSoundStateForTests(): void {
  lastPlayedAtMs = 0;
  sharedAudioCtx = null;
}
