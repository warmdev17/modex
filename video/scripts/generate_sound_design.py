#!/usr/bin/env python3
"""Generate 100% royalty-free procedural UI SFX and warm dark-electronic ambient synth bed.

Outputs:
  - video/public/audio/sfx-click.wav   (90ms crisp trackpad click for UI button clicks)
  - video/public/audio/sfx-whoosh.wav  (260ms smooth low-mid sweep for kinetic title cuts)
  - video/public/audio/sfx-chime.wav   (550ms warm glass harmonic chord for $0 mic-drop)
  - video/out/sfx/bgm-ambient.wav      (120s lush Dm9->Bbmaj7->Fmaj7->C6/9 pad + soft pulse)
"""
from __future__ import annotations

import math
import pathlib
import random
import struct
import subprocess
import wave

SR = 44100
ROOT = pathlib.Path(__file__).resolve().parent.parent
PUB_AUDIO = ROOT / "public" / "audio"
SFX_TMP = ROOT / "out" / "sfx"


def write_stereo_wav(path: pathlib.Path, left: list[float], right: list[float]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    peak = max(max((abs(x) for x in left), default=0.0), max((abs(x) for x in right), default=0.0), 1e-6)
    with wave.open(str(path), "wb") as wf:
        wf.setnchannels(2)
        wf.setsampwidth(2)
        wf.setframerate(SR)
        buf = bytearray()
        for l_s, r_s in zip(left, right):
            lv = max(-1.0, min(1.0, l_s))
            rv = max(-1.0, min(1.0, r_s))
            buf.extend(struct.pack("<hh", int(lv * 32767), int(rv * 32767)))
        wf.writeframes(bytes(buf))
    print(f"WROTE {path} ({len(left)/SR:.3f}s, peak={peak:.3f})")


def normalize_peak(samples: list[float], target_db: float) -> list[float]:
    peak = max((abs(x) for x in samples), default=1e-6)
    target = 10 ** (target_db / 20.0)
    gain = target / peak
    return [x * gain for x in samples]


def gen_click() -> None:
    n = int(SR * 0.090)
    rng = random.Random(42)
    raw = []
    for i in range(n):
        t = i / SR
        # Sharp tactile trackpad transient + warm low body thump
        attack = min(1.0, t / 0.0008)
        hi = math.sin(2 * math.pi * 2400 * t) * math.exp(-t * 280.0) * 0.55
        mid = math.sin(2 * math.pi * 950 * t) * math.exp(-t * 170.0) * 0.50
        body = math.sin(2 * math.pi * 180 * t) * math.exp(-t * 80.0) * 0.65
        snap = (rng.random() * 2 - 1) * math.exp(-t * 520.0) * 0.35
        raw.append(attack * (hi + mid + body + snap))
    norm = normalize_peak(raw, -10.0)
    write_stereo_wav(PUB_AUDIO / "sfx-click.wav", norm, norm)


def gen_whoosh() -> None:
    n = int(SR * 0.260)
    rng = random.Random(101)
    raw_l, raw_r = [], []
    lp_l = lp_r = 0.0
    for i in range(n):
        t = i / SR
        p = t / 0.260
        env = math.sin(math.pi * p) ** 1.6
        # Time-varying low-pass cutoff sweeping smoothly up then down
        alpha = 0.03 + 0.14 * math.sin(math.pi * p)
        nl = rng.random() * 2 - 1
        nr = rng.random() * 2 - 1
        lp_l += alpha * (nl - lp_l)
        lp_r += alpha * (nr - lp_r)
        swell = math.sin(2 * math.pi * (72 + 48 * p) * t) * 0.22
        raw_l.append((lp_l * 1.4 + swell) * env)
        raw_r.append((lp_r * 1.4 + swell) * env)
    peak = max(max(abs(x) for x in raw_l), max(abs(x) for x in raw_r), 1e-6)
    gain = (10 ** (-14.0 / 20.0)) / peak
    write_stereo_wav(PUB_AUDIO / "sfx-whoosh.wav", [x * gain for x in raw_l], [x * gain for x in raw_r])


def gen_chime() -> None:
    dur = 0.550
    n = int(SR * dur)
    # Warm glass triad: D4, A4, F#5 (slight stereo detune for width)
    freqs = [(293.66, 1.0, 0.0), (440.00, 0.72, 0.012), (739.99, 0.45, 0.028)]
    raw_l, raw_r = [], []
    for i in range(n):
        t = i / SR
        l_acc = r_acc = 0.0
        for f, amp, delay in freqs:
            td = t - delay
            if td <= 0:
                continue
            env = min(1.0, td / 0.012) * math.exp(-td * 4.4)
            # Soft sine + tiny warm 2nd harmonic
            sl = math.sin(2 * math.pi * (f - 0.5) * td) + 0.16 * math.sin(4 * math.pi * (f - 0.5) * td)
            sr_ = math.sin(2 * math.pi * (f + 0.5) * td) + 0.16 * math.sin(4 * math.pi * (f + 0.5) * td)
            l_acc += sl * amp * env
            r_acc += sr_ * amp * env
        raw_l.append(l_acc)
        raw_r.append(r_acc)
    peak = max(max(abs(x) for x in raw_l), max(abs(x) for x in raw_r), 1e-6)
    gain = (10 ** (-13.0 / 20.0)) / peak
    write_stereo_wav(PUB_AUDIO / "sfx-chime.wav", [x * gain for x in raw_l], [x * gain for x in raw_r])


def gen_ambient_bgm() -> None:
    dur = 120.0
    n = int(SR * dur)
    chord_dur = 4.0  # 4-second chords -> 16-second loop
    # Warm Catppuccin midnight chords: Dm9 -> Bbmaj7 -> Fmaj7 -> C6/9
    chords = [
        [73.42, 146.83, 174.61, 220.00, 261.63, 329.63],  # Dm9
        [58.27, 116.54, 174.61, 220.00, 293.66],          # Bbmaj7
        [87.31, 174.61, 220.00, 261.63, 329.63],          # Fmaj7
        [65.41, 130.81, 164.81, 220.00, 293.66],          # C6/9
    ]
    # Precompute phase continuity helpers per sample efficiently
    raw_path = SFX_TMP / "bgm-raw.wav"
    out_path = SFX_TMP / "bgm-ambient.wav"
    SFX_TMP.mkdir(parents=True, exist_ok=True)
    with wave.open(str(raw_path), "wb") as wf:
        wf.setnchannels(2)
        wf.setsampwidth(2)
        wf.setframerate(SR)
        chunk_size = 4096
        for start in range(0, n, chunk_size):
            end = min(n, start + chunk_size)
            buf = bytearray()
            for i in range(start, end):
                t = i / SR
                c_pos = (t / chord_dur)
                c_idx = int(c_pos) % len(chords)
                next_idx = (c_idx + 1) % len(chords)
                frac = c_pos - int(c_pos)
                # Smooth crossfade across last 0.65s of each 4s chord
                xf = max(0.0, (frac - 0.8375) / 0.1625)
                w_cur = math.cos(xf * math.pi * 0.5)
                w_nxt = math.sin(xf * math.pi * 0.5)

                l_val = r_val = 0.0
                # Gentle 120 BPM-half-time warm sub pulse (every 0.5s softly breathing)
                pulse = 0.82 + 0.18 * math.sin(2 * math.pi * 0.5 * t)
                for idx_n, f in enumerate(chords[c_idx]):
                    det = (idx_n - 2) * 0.35
                    g = 0.24 if idx_n == 0 else (0.14 if idx_n == 1 else 0.095)
                    l_val += math.sin(2 * math.pi * (f - det) * t) * g * w_cur
                    r_val += math.sin(2 * math.pi * (f + det) * t) * g * w_cur
                    if idx_n >= 2:
                        l_val += 0.20 * math.sin(4 * math.pi * (f - det) * t) * g * w_cur
                        r_val += 0.20 * math.sin(4 * math.pi * (f + det) * t) * g * w_cur
                if xf > 0.0:
                    for idx_n, f in enumerate(chords[next_idx]):
                        det = (idx_n - 2) * 0.35
                        g = 0.24 if idx_n == 0 else (0.14 if idx_n == 1 else 0.095)
                        l_val += math.sin(2 * math.pi * (f - det) * t) * g * w_nxt
                        r_val += math.sin(2 * math.pi * (f + det) * t) * g * w_nxt
                        if idx_n >= 2:
                            l_val += 0.20 * math.sin(4 * math.pi * (f - det) * t) * g * w_nxt
                            r_val += 0.20 * math.sin(4 * math.pi * (f + det) * t) * g * w_nxt

                l_val *= pulse * 0.55
                r_val *= pulse * 0.55
                lv = max(-1.0, min(1.0, l_val))
                rv = max(-1.0, min(1.0, r_val))
                buf.extend(struct.pack("<hh", int(lv * 32767), int(rv * 32767)))
            wf.writeframes(bytes(buf))

    subprocess.check_call(
        [
            "ffmpeg", "-y", "-i", str(raw_path),
            "-af", "highpass=f=45,lowpass=f=1100,aecho=0.8:0.88:60|110:0.35|0.25",
            "-ar", str(SR), "-ac", "2", "-c:a", "pcm_s16le",
            str(out_path),
        ],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    raw_path.unlink(missing_ok=True)
    print(f"WROTE {out_path} ({dur:.1f}s, {out_path.stat().st_size} bytes)")


def main() -> None:
    gen_click()
    gen_whoosh()
    gen_chime()
    gen_ambient_bgm()


if __name__ == "__main__":
    main()
