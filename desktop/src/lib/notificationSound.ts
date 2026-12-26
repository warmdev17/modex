export type ModexSoundKind = 'notify' | 'chime';

export interface CustomModexSoundSource {
  key: string;
  loadBytes: () => Promise<ArrayBuffer | null>;
}

export interface PlayModexSoundResult {
  ok: boolean;
  usedFallback: boolean;
  error?: string;
}

const SOUND_COOLDOWN_MS = 400;
const PREVIEW_COOLDOWN_MS = 120;
const MAX_CUSTOM_SOUND_DURATION_SEC = 5.0;

let sharedAudioCtx: AudioContext | null = null;
let lastPlayedAtMs = 0;

let customSource: CustomModexSoundSource | null = null;
let cachedCustomKey = '';
let cachedCustomBuffer: AudioBuffer | null = null;
let failedCustomKey = '';
let lastCustomError = '';
let inflightLoadKey = '';
let inflightLoadPromise: Promise<AudioBuffer | null> | null = null;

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

export function configureCustomModexSound(source: CustomModexSoundSource | null): void {
  const nextKey = source?.key.trim() ?? '';
  const prevKey = customSource?.key.trim() ?? '';
  if (!source || !nextKey) {
    customSource = null;
    cachedCustomKey = '';
    cachedCustomBuffer = null;
    failedCustomKey = '';
    lastCustomError = '';
    inflightLoadKey = '';
    inflightLoadPromise = null;
    return;
  }
  customSource = { key: nextKey, loadBytes: source.loadBytes };
  if (nextKey !== prevKey) {
    cachedCustomKey = '';
    cachedCustomBuffer = null;
    failedCustomKey = '';
    lastCustomError = '';
    inflightLoadKey = '';
    inflightLoadPromise = null;
  }
}

async function ensureCustomBufferLoaded(ctx: AudioContext): Promise<AudioBuffer | null> {
  const active = customSource;
  if (!active) return null;
  const targetKey = active.key;
  if (cachedCustomKey === targetKey && cachedCustomBuffer) {
    return cachedCustomBuffer;
  }
  if (failedCustomKey === targetKey) {
    return null;
  }
  if (inflightLoadKey === targetKey && inflightLoadPromise) {
    return inflightLoadPromise;
  }
  inflightLoadKey = targetKey;
  const promise = (async (): Promise<AudioBuffer | null> => {
    try {
      const raw = await active.loadBytes();
      if (!raw || raw.byteLength === 0) {
        if (customSource?.key === targetKey) {
          failedCustomKey = targetKey;
          lastCustomError = 'Custom sound file is unavailable.';
        }
        return null;
      }
      const copy = raw.slice(0);
      const decoded = await ctx.decodeAudioData(copy);
      if (customSource?.key === targetKey) {
        cachedCustomKey = targetKey;
        cachedCustomBuffer = decoded;
        failedCustomKey = '';
        lastCustomError = '';
      }
      return decoded;
    } catch (err) {
      if (customSource?.key === targetKey) {
        failedCustomKey = targetKey;
        lastCustomError = err instanceof Error ? err.message : 'Unable to decode custom sound file.';
      }
      return null;
    } finally {
      if (inflightLoadKey === targetKey) {
        inflightLoadKey = '';
        inflightLoadPromise = null;
      }
    }
  })();
  inflightLoadPromise = promise;
  return promise;
}

function playDecodedBuffer(ctx: AudioContext, buf: AudioBuffer, kind: ModexSoundKind): boolean {
  try {
    const src = ctx.createBufferSource();
    src.buffer = buf;
    const gain = ctx.createGain();
    gain.gain.setValueAtTime(kind === 'notify' ? 0.85 : 0.45, ctx.currentTime);
    src.connect(gain).connect(ctx.destination);
    const dur = Number.isFinite(buf.duration) && buf.duration > 0
      ? Math.min(buf.duration, MAX_CUSTOM_SOUND_DURATION_SEC)
      : MAX_CUSTOM_SOUND_DURATION_SEC;
    src.start(ctx.currentTime, 0, dur);
    return ctx.state === 'running';
  } catch {
    return false;
  }
}

function playSynthesizedModexSound(ctx: AudioContext, kind: ModexSoundKind): boolean {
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

export function playModexSound(kind: ModexSoundKind): boolean {
  const nowMs = Date.now();
  if (lastPlayedAtMs > 0 && nowMs - lastPlayedAtMs < SOUND_COOLDOWN_MS) return true;
  const ctx = resolveAudioContext();
  if (!ctx) return false;

  if (customSource) {
    const activeKey = customSource.key;
    if (cachedCustomKey === activeKey && cachedCustomBuffer && ctx.state === 'running') {
      lastPlayedAtMs = nowMs;
      return playDecodedBuffer(ctx, cachedCustomBuffer, kind);
    }
    if (failedCustomKey === activeKey) {
      lastPlayedAtMs = nowMs;
      return playSynthesizedModexSound(ctx, kind);
    }
    void ensureCustomBufferLoaded(ctx).then((buf) => {
      if (kind === 'chime' && buf && customSource?.key === activeKey && ctx.state === 'running') {
        lastPlayedAtMs = Date.now();
        playDecodedBuffer(ctx, buf, 'chime');
      }
    });
    // Return false for 'notify' so dispatchOSAlert can play the custom file natively without double-beeping.
    return false;
  }

  lastPlayedAtMs = nowMs;
  return playSynthesizedModexSound(ctx, kind);
}

export async function playModexSoundAsync(
  kind: ModexSoundKind,
  opts?: { ignoreCooldown?: boolean },
): Promise<PlayModexSoundResult> {
  const nowMs = Date.now();
  const minGap = opts?.ignoreCooldown ? PREVIEW_COOLDOWN_MS : SOUND_COOLDOWN_MS;
  if (lastPlayedAtMs > 0 && nowMs - lastPlayedAtMs < minGap) {
    return { ok: true, usedFallback: false };
  }
  const ctx = resolveAudioContext();
  if (!ctx) {
    return { ok: false, usedFallback: false, error: 'Web Audio unavailable' };
  }
  if (ctx.state === 'suspended' && typeof ctx.resume === 'function') {
    try {
      await ctx.resume();
    } catch {
      // Proceed and let play check report running state.
    }
  }
  if (customSource) {
    if (failedCustomKey === customSource.key) {
      failedCustomKey = '';
      lastCustomError = '';
    }
    const buf = await ensureCustomBufferLoaded(ctx);
    lastPlayedAtMs = Date.now();
    if (buf) {
      const ok = playDecodedBuffer(ctx, buf, kind);
      return { ok, usedFallback: false };
    }
    const ok = playSynthesizedModexSound(ctx, kind);
    return { ok, usedFallback: true, error: lastCustomError || 'Custom sound unavailable' };
  }
  lastPlayedAtMs = Date.now();
  const ok = playSynthesizedModexSound(ctx, kind);
  return { ok, usedFallback: false };
}

export function resetModexSoundStateForTests(): void {
  lastPlayedAtMs = 0;
  sharedAudioCtx = null;
  customSource = null;
  cachedCustomKey = '';
  cachedCustomBuffer = null;
  failedCustomKey = '';
  lastCustomError = '';
  inflightLoadKey = '';
  inflightLoadPromise = null;
}
