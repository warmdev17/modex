#!/usr/bin/env python3
"""Generate 6 shared v3 launch-pack voiceover tracks with sidechain-ducked ambient synth BGM.

Tracks (each shared cleanly across 16:9 AND 9:16 compositions):
  - video/public/audio/story-vi.mp3   (Volo AI VieNeu `minh_quan_pro`) + site/assets/video/modex-demo-vi.vtt
  - video/public/audio/story-en.mp3   (Edge `en-US-AndrewNeural`)      + site/assets/video/modex-demo-en.vtt
  - video/public/audio/roast-vi.mp3   (Volo AI VieNeu `minh_quan_pro`)
  - video/public/audio/roast-en.mp3   (Edge `en-US-AndrewNeural`)
  - video/public/audio/teaser-vi.mp3  (Volo AI VieNeu `minh_quan_pro`)
  - video/public/audio/teaser-en.mp3  (Edge `en-US-AndrewNeural`)

Volo AI sidecar writes exclusively to /tmp/volo_tmp_data (with models symlinked to
~/.tts-mcp/models) so ~/.tts-mcp/volo.db history stays completely clean.
"""
from __future__ import annotations

import hashlib
import json
import os
import pathlib
import subprocess
import sys
import time

FPS = 30
ROOT = pathlib.Path(__file__).resolve().parent.parent
REPO = ROOT.parent
AUDIO_OUT = ROOT / "public" / "audio"
SITE_VIDEO_OUT = REPO / "site" / "assets" / "video"
OUT_DIR = ROOT / "out"
BGM_WAV = OUT_DIR / "sfx" / "bgm-ambient.wav"
TIMELINE_OUT = ROOT / "src" / "timeline.json"
TMP_DIR = OUT_DIR / "tts_tmp_v3"

APPIMAGE = pathlib.Path.home() / ".local" / "share" / "volo-ai" / "volo-ai.AppImage"
VOLO_EXTRACT = pathlib.Path("/tmp/volo_inspect")
VOLO_SIDECAR = VOLO_EXTRACT / "squashfs-root" / "usr" / "lib" / "Volo AI" / "sidecar" / "tts-sidecar"
VOLO_AUDIOCPP = VOLO_EXTRACT / "squashfs-root" / "usr" / "lib" / "Volo AI" / "sidecar" / "audiocpp-cli-x86_64-unknown-linux-gnu"
VOLO_TMP_DATA = pathlib.Path("/tmp/volo_tmp_data")
VI_VOICE = "minh_quan_pro"
EN_VOICE = "en-US-AndrewNeural"

# Pronunciation rules verified via Volo AI VieNeu:
#   - "Mô-dex" reads cleanly as "mô đéc" matching "Codex"
#   - Domain: "Mô-dex chấm i o chấm v n" reads crisply with zero "mót éc"
#   - On-screen text and .vtt captions ALWAYS keep clean "Modex" / "Codex" / "modex.io.vn"
TRACKS = {
    "story_vi": {
        "backend": "volo",
        "lang": "vi",
        "direction": "story",
        "voice": f"vieneu:{VI_VOICE}",
        "audio_file": "audio/story-vi.mp3",
        "vtt_file": OUT_DIR / "modex-story-vi.vtt",
        "gap": 0.34,
        "intro": 0.30,
        "outro": 1.30,
        "segments": [
            {
                "id": "hook_kinetic",
                "badge": "v0.2.0-beta.1 · Public Beta",
                "spoken": "Một mình bạn. Nhưng phía sau là cả một đội bốn AI — chạy trên đúng máy tính của bạn.",
                "caption": "Một mình bạn — phía sau là đội 4 AI chạy trên đúng máy tính của bạn.",
            },
            {
                "id": "orchestrator",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Giao một tính năng trên Mô-dex Desktop. Claude lập kế hoạch, Codex viết code, OpenCode review, Antigravity sẵn sàng deploy — tách biệt trong Git worktree riêng, dừng đúng cổng duyệt.",
                "caption": "Multi-Agent Orchestrator: Claude → Codex → OpenCode → Antigravity trên Git worktree riêng, dừng đúng cổng duyệt.",
            },
            {
                "id": "mobile_pocket",
                "badge": "Android · Liquid Glass",
                "spoken": "Rời bàn đi lấy cà phê? Phiên vẫn chạy sống sang Android Liquid Glass — mượt cả tối lẫn sáng, duyệt lệnh nhạy cảm một chạm ngay trong túi quần.",
                "caption": "Rời bàn đi cà phê? Android Liquid Glass vẫn đồng bộ sống, duyệt lệnh nhạy cảm 1 chạm.",
            },
            {
                "id": "real_chrome",
                "badge": "Computer Use v3 · Live Chrome",
                "spoken": "Không phải hộp cát giả lập. Tag thẳng tab Chrome thật ngay trong chat, xem AI thao tác trực tiếp, và giật lại quyền bất cứ lúc nào bằng Take Over hay Panic Stop.",
                "caption": "Tag @tab Chrome thật trong chat, xem stream trực tiếp, Take Over & Panic Stop tức thì.",
            },
            {
                "id": "diff_and_tui",
                "badge": "Git Diff · Horizon TUI",
                "spoken": "Cần soát từng dòng? Stage hunk và commit DCO trên Desktop. Ưa thuần phím? Horizon TUI bằng Go đồng bộ thẳng trong SSH với Ctrl G nhảy prompt tức thì.",
                "caption": "Stage hunk & commit DCO trên Desktop · Horizon TUI thuần Go đồng bộ thẳng trong SSH.",
            },
            {
                "id": "twist_outro",
                "badge": "$0 · AGPLv3 · modex.io.vn",
                "spoken": "Không thuê cloud. Không giữ API key. Miễn phí hoàn toàn và mã nguồn mở — cài Mô-dex ngay tại Mô-dex chấm i o chấm v n.",
                "caption": "Không thuê cloud · Không giữ API key · 100% miễn phí AGPLv3 — modex.io.vn.",
            },
        ],
    },
    "story_en": {
        "backend": "edge",
        "lang": "en",
        "direction": "story",
        "voice": EN_VOICE,
        "audio_file": "audio/story-en.mp3",
        "vtt_file": OUT_DIR / "modex-story-en.vtt",
        "gap": 0.34,
        "intro": 0.30,
        "outro": 1.30,
        "segments": [
            {
                "id": "hook_kinetic",
                "badge": "v0.2.0-beta.1 · Public Beta",
                "spoken": "Just you — backed by a four-agent engineering team, running strictly on your own hardware.",
                "caption": "Just you — backed by a 4-agent team running strictly on your own hardware.",
            },
            {
                "id": "orchestrator",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Drop one task into Modex Desktop. Claude plans, Codex builds, OpenCode reviews, and Antigravity stages deploy — isolated in a Git worktree, paused cleanly at your gate.",
                "caption": "Multi-Agent Orchestrator: Claude → Codex → OpenCode → Antigravity in an isolated Git worktree.",
            },
            {
                "id": "mobile_pocket",
                "badge": "Android · Liquid Glass",
                "spoken": "Step away for coffee? The exact same live turn rides along on Android Liquid Glass — crisp in dark and light mode, with one-tap approvals right from your pocket.",
                "caption": "Step away for coffee? Android Liquid Glass stays live with 1-tap approvals from your pocket.",
            },
            {
                "id": "real_chrome",
                "badge": "Computer Use v3 · Live Chrome",
                "spoken": "Not a sterile toy browser. Tag your live Chrome tab straight inside chat, watch the stream side by side, and snap control back anytime with Take Over or Panic Stop.",
                "caption": "Tag your real Chrome @tab in chat, stream live, and snap back control with Take Over or Panic Stop.",
            },
            {
                "id": "diff_and_tui",
                "badge": "Git Diff · Horizon TUI",
                "spoken": "Want surgical review? Stage single hunks and DCO commit on Desktop. Keyboard-first? Pure-Go Horizon TUI stays synced over SSH with instant Control G prompt jumping.",
                "caption": "Stage hunk & DCO commit on Desktop · Pure-Go Horizon TUI synced live over SSH.",
            },
            {
                "id": "twist_outro",
                "badge": "$0 · AGPLv3 · modex.io.vn",
                "spoken": "No monthly paywall. No cloud holding your API keys. One hundred percent free and open source — install Modex today at modex.io.vn.",
                "caption": "No paywall · No cloud keys · 100% free & open source (AGPLv3) — modex.io.vn.",
            },
        ],
    },
    "roast_vi": {
        "backend": "volo",
        "lang": "vi",
        "direction": "roast",
        "voice": f"vieneu:{VI_VOICE}",
        "audio_file": "audio/roast-vi.mp3",
        "vtt_file": SITE_VIDEO_OUT / "modex-demo-vi.vtt",
        "gap": 0.24,
        "intro": 0.22,
        "outro": 1.05,
        "segments": [
            {
                "id": "pain_hook",
                "badge": "Chuyện quen thuộc?",
                "spoken": "Mở bốn tab terminal cho bốn con AI, trả thêm hai mươi đô mỗi tháng mua bọc cloud, vừa ra khỏi bàn là agent đứng hình chờ bấm Yes?",
                "caption": "4 terminal · $20/tháng bọc cloud · đứng hình chờ bấm Yes?",
            },
            {
                "id": "orch_slam",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Dẹp đi. Mô-dex ghép cả bốn AI thành một dây chuyền tự chia việc trên Git worktree riêng — xong bước nào dừng chờ bạn gật đầu bước đó.",
                "caption": "Dẹp đi. Modex ghép 4 AI trên Git worktree riêng · Duyệt đúng bước.",
            },
            {
                "id": "phone_chrome",
                "badge": "Android · Live Chrome",
                "spoken": "Đi ngoài đường vẫn duyệt một chạm trên Android Liquid Glass. Cần test web? AI bấm thẳng trên tab Chrome thật, muốn dừng chỉ một cú Panic Stop.",
                "caption": "Duyệt 1 chạm trên Android · AI bấm tab Chrome thật · Panic Stop.",
            },
            {
                "id": "tui_zero_twist",
                "badge": "$0 · AGPLv3 · modex.io.vn",
                "spoken": "Cộng thêm Horizon TUI thuần Go cho dân mê phím. Và đố bạn giá bao nhiêu? Không đồng. Mã nguồn mở, chạy đúng trên máy bạn — tải tại Mô-dex chấm i o chấm v n!",
                "caption": "Horizon TUI thuần Go · Giá: 0 đồng · Mã nguồn mở — modex.io.vn!",
            },
        ],
    },
    "roast_en": {
        "backend": "edge",
        "lang": "en",
        "direction": "roast",
        "voice": EN_VOICE,
        "audio_file": "audio/roast-en.mp3",
        "vtt_file": SITE_VIDEO_OUT / "modex-demo-en.vtt",
        "gap": 0.24,
        "intro": 0.22,
        "outro": 1.05,
        "segments": [
            {
                "id": "pain_hook",
                "badge": "Sound familiar?",
                "spoken": "Four terminals for four coding agents, twenty bucks a month for a cloud wrapper, and your build freezes the second you grab coffee?",
                "caption": "4 terminals · $20/mo cloud wrapper · frozen waiting for [y/N]?",
            },
            {
                "id": "orch_slam",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Drop the chaos. Modex chains all four agents into one isolated worktree pipeline — pausing right when it's time for your sign-off.",
                "caption": "Drop the chaos. 4 agents in 1 isolated worktree pipeline.",
            },
            {
                "id": "phone_chrome",
                "badge": "Android · Live Chrome",
                "spoken": "Approve from the street on Android Liquid Glass. Need live QA? It drives your real Chrome tab — with a one-click Panic Stop.",
                "caption": "1-tap Android approvals · Real Chrome tab · Instant Panic Stop.",
            },
            {
                "id": "tui_zero_twist",
                "badge": "$0 · AGPLv3 · modex.io.vn",
                "spoken": "Plus pure-Go Horizon TUI for terminal purists. And the price? Zero dollars. Open source, strictly on your own machine — grab it at modex.io.vn!",
                "caption": "Pure-Go Horizon TUI · Price: $0 · Open source — modex.io.vn!",
            },
        ],
    },
    "teaser_vi": {
        "backend": "volo",
        "lang": "vi",
        "direction": "teaser",
        "voice": f"vieneu:{VI_VOICE}",
        "audio_file": "audio/teaser-vi.mp3",
        "vtt_file": OUT_DIR / "modex-teaser-vi.vtt",
        "gap": 0.18,
        "intro": 0.18,
        "outro": 0.90,
        "segments": [
            {
                "id": "agents_4",
                "badge": "Modex v0.2.0-beta.1",
                "spoken": "Bốn AI. Một buồng lái. Claude lên plan. Codex viết code. OpenCode review. Antigravity deploy.",
                "caption": "4 AI · 1 buồng lái: Claude · Codex · OpenCode · Antigravity.",
            },
            {
                "id": "mobile_chrome",
                "badge": "Android · Live Chrome",
                "spoken": "Duyệt một chạm trên Android Liquid Glass. Điều khiển tab Chrome thật với Panic Stop tức thì.",
                "caption": "Android Liquid Glass · Tab Chrome thật · Panic Stop tức thì.",
            },
            {
                "id": "tui_zero",
                "badge": "$0 · AGPLv3",
                "spoken": "Đồng bộ thẳng Horizon TUI. Không thuê cloud. Không giữ key. Miễn phí hoàn toàn — Mô-dex chấm i o chấm v n.",
                "caption": "Horizon TUI · $0 · AGPLv3 — modex.io.vn",
            },
        ],
    },
    "teaser_en": {
        "backend": "edge",
        "lang": "en",
        "direction": "teaser",
        "voice": EN_VOICE,
        "audio_file": "audio/teaser-en.mp3",
        "vtt_file": OUT_DIR / "modex-teaser-en.vtt",
        "gap": 0.18,
        "intro": 0.18,
        "outro": 0.90,
        "segments": [
            {
                "id": "agents_4",
                "badge": "Modex v0.2.0-beta.1",
                "spoken": "Four agents. One cockpit. Claude plans. Codex builds. OpenCode reviews. Antigravity deploys.",
                "caption": "4 agents · 1 cockpit: Claude · Codex · OpenCode · Antigravity.",
            },
            {
                "id": "mobile_chrome",
                "badge": "Android · Live Chrome",
                "spoken": "One-tap approvals on Android Liquid Glass. Real Chrome control with instant Panic Stop.",
                "caption": "Android Liquid Glass · Real Chrome · Instant Panic Stop.",
            },
            {
                "id": "tui_zero",
                "badge": "$0 · AGPLv3",
                "spoken": "Synced with pure-Go Horizon TUI. Zero cloud lock-in. Zero paywalls. Free and open source — modex.io.vn.",
                "caption": "Horizon TUI · $0 · AGPLv3 — modex.io.vn",
            },
        ],
    },
}


def ensure_volo_sidecar() -> None:
    if VOLO_SIDECAR.is_file() and VOLO_AUDIOCPP.is_file():
        return
    if not APPIMAGE.is_file():
        raise FileNotFoundError(f"Volo AI AppImage not found at {APPIMAGE}")
    VOLO_EXTRACT.mkdir(parents=True, exist_ok=True)
    subprocess.check_call(
        [str(APPIMAGE), "--appimage-extract", "usr/lib/*"],
        cwd=VOLO_EXTRACT,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )


class WarmVoloClient:
    def __init__(self) -> None:
        ensure_volo_sidecar()
        VOLO_TMP_DATA.mkdir(parents=True, exist_ok=True)
        models_link = VOLO_TMP_DATA / "models"
        if not models_link.exists():
            models_link.symlink_to(pathlib.Path.home() / ".tts-mcp" / "models")
        env = {
            **os.environ,
            "TTS_MCP_DATA_DIR": str(VOLO_TMP_DATA),
            "TTS_MCP_AUDIOCPP_PATH": str(VOLO_AUDIOCPP),
        }
        self.proc = subprocess.Popen(
            [str(VOLO_SIDECAR)],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            env=env,
        )
        self._seq = 0

    def synthesize(self, text: str, out_wav: pathlib.Path) -> None:
        self._seq += 1
        req_id = f"modex-v3-{self._seq}"
        payload = {
            "id": req_id,
            "type": "synthesize",
            "provider": "vieneu",
            "language": "vi",
            "voice": "preset",
            "preset_id": VI_VOICE,
            "format": "wav",
            "text": text,
        }
        assert self.proc.stdin is not None and self.proc.stdout is not None
        self.proc.stdin.write(json.dumps(payload, ensure_ascii=False) + "\n")
        self.proc.stdin.flush()
        while True:
            line = self.proc.stdout.readline()
            if not line:
                err = self.proc.stderr.read() if self.proc.stderr else ""
                raise RuntimeError(f"Volo sidecar exited unexpectedly: {err[-400:]}")
            msg = json.loads(line)
            if msg.get("event") == "progress":
                continue
            if not msg.get("ok"):
                raise RuntimeError(f"Volo synthesis failed: {msg}")
            audio_path = pathlib.Path(msg["result"]["audio_path"])
            out_wav.parent.mkdir(parents=True, exist_ok=True)
            out_wav.write_bytes(audio_path.read_bytes())
            audio_path.unlink(missing_ok=True)
            return

    def close(self) -> None:
        try:
            if self.proc.stdin:
                self.proc.stdin.close()
            self.proc.wait(timeout=10)
        except Exception:
            self.proc.kill()


def synthesize_edge(voice: str, text: str, out_mp3: pathlib.Path, attempts: int = 8) -> None:
    for i in range(1, attempts + 1):
        out_mp3.unlink(missing_ok=True)
        res = subprocess.run(
            ["uvx", "edge-tts", "--voice", voice, "--text", text, "--write-media", str(out_mp3)],
            capture_output=True,
            text=True,
        )
        if res.returncode == 0 and out_mp3.is_file() and out_mp3.stat().st_size > 1000:
            print(f"  EDGE OK[{i}] {out_mp3.name} ({out_mp3.stat().st_size} bytes)")
            return
        print(f"  EDGE RETRY[{i}] {out_mp3.name}: {res.stderr.strip()[-120:]}")
        time.sleep(1.5 * i)
    raise RuntimeError(f"edge-tts failed after {attempts} attempts for {out_mp3.name}")


def ffprobe_duration(path: pathlib.Path) -> float:
    out = subprocess.check_output(
        [
            "ffprobe", "-v", "error", "-show_entries", "format=duration",
            "-of", "default=noprint_wrappers=1:nokey=1", str(path),
        ],
        text=True,
    ).strip()
    return float(out)


def fmt_vtt(sec: float) -> str:
    ms = int(round(sec * 1000))
    h, ms = divmod(ms, 3_600_000)
    m, ms = divmod(ms, 60_000)
    s, ms = divmod(ms, 1000)
    return f"{h:02d}:{m:02d}:{s:02d}.{ms:03d}"


def make_silence_wav(path: pathlib.Path, dur_sec: float) -> None:
    subprocess.check_call(
        [
            "ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo",
            "-t", f"{dur_sec:.3f}", "-c:a", "pcm_s16le", str(path),
        ],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )


def normalize_to_wav(src: pathlib.Path, dst: pathlib.Path) -> None:
    subprocess.check_call(
        [
            "ffmpeg", "-y", "-i", str(src), "-ar", "44100", "-ac", "2",
            "-c:a", "pcm_s16le", str(dst),
        ],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )


def build_track(track_key: str, cfg: dict, volo: WarmVoloClient | None) -> dict:
    if not BGM_WAV.is_file():
        raise FileNotFoundError(f"Missing {BGM_WAV}; run generate_sound_design.py first")
    print(f"=== Building {track_key} ({cfg['backend']} / {cfg['voice']}) ===")
    tdir = TMP_DIR / track_key
    tdir.mkdir(parents=True, exist_ok=True)
    intro_wav = tdir / "intro.wav"
    gap_wav = tdir / "gap.wav"
    outro_wav = tdir / "outro.wav"
    make_silence_wav(intro_wav, cfg["intro"])
    make_silence_wav(gap_wav, cfg["gap"])
    make_silence_wav(outro_wav, cfg["outro"])

    concat_list = [intro_wav]
    cursor = cfg["intro"]
    scenes_meta = []
    vtt_lines = ["WEBVTT", ""]

    for idx, seg in enumerate(cfg["segments"]):
        text_hash = hashlib.sha1(seg["spoken"].encode("utf-8")).hexdigest()[:8]
        seg_wav = tdir / f"{seg['id']}_{text_hash}.wav"
        if seg_wav.is_file() and seg_wav.stat().st_size > 4000:
            print(f"  CACHE {seg_wav.name} ({seg_wav.stat().st_size} bytes)")
        elif cfg["backend"] == "volo":
            assert volo is not None
            raw_wav = tdir / f"{seg['id']}_{text_hash}.raw.wav"
            t0 = time.monotonic()
            volo.synthesize(seg["spoken"], raw_wav)
            normalize_to_wav(raw_wav, seg_wav)
            raw_wav.unlink(missing_ok=True)
            print(f"  VOLO OK {seg_wav.name} ({time.monotonic() - t0:.2f}s, {seg_wav.stat().st_size} bytes)")
        else:
            raw_mp3 = tdir / f"{seg['id']}_{text_hash}.raw.mp3"
            synthesize_edge(cfg["voice"], seg["spoken"], raw_mp3)
            normalize_to_wav(raw_mp3, seg_wav)
            raw_mp3.unlink(missing_ok=True)

        dur = ffprobe_duration(seg_wav)
        start_sec = cursor
        end_sec = start_sec + dur
        scene_start = 0.0 if idx == 0 else start_sec
        scenes_meta.append({
            "id": seg["id"],
            "badge": seg["badge"],
            "caption": seg["caption"],
            "audioStartSec": round(start_sec, 3),
            "audioEndSec": round(end_sec, 3),
            "startFrame": int(round(scene_start * FPS)),
            "durationFrames": 1,
        })
        vtt_lines.append(f"{idx + 1}")
        vtt_lines.append(f"{fmt_vtt(start_sec)} --> {fmt_vtt(end_sec)}")
        vtt_lines.append(seg["caption"])
        vtt_lines.append("")

        concat_list.append(seg_wav)
        cursor = end_sec
        if idx < len(cfg["segments"]) - 1:
            concat_list.append(gap_wav)
            cursor += cfg["gap"]

    concat_list.append(outro_wav)
    total_sec = cursor + cfg["outro"]
    total_frames = int(round(total_sec * FPS))
    for i, sm in enumerate(scenes_meta):
        if i + 1 < len(scenes_meta):
            sm["durationFrames"] = scenes_meta[i + 1]["startFrame"] - sm["startFrame"]
        else:
            sm["durationFrames"] = total_frames - sm["startFrame"]

    list_file = tdir / "concat.txt"
    list_file.write_text("\n".join(f"file '{p.resolve()}'" for p in concat_list) + "\n", encoding="utf-8")
    voice_raw = tdir / "voice_raw.wav"
    subprocess.check_call(
        ["ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", str(list_file), "-c:a", "pcm_s16le", str(voice_raw)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    AUDIO_OUT.mkdir(parents=True, exist_ok=True)
    final_mp3 = ROOT / "public" / cfg["audio_file"]
    fade_out_st = max(0.0, total_sec - 1.2)
    # Sidechain-duck ambient synth beneath voice so BGM sits softly around -25 dB during speech
    # and gently blooms on pauses/outro, finished with broadcast loudnorm.
    filter_complex = (
        f"[0:a]asplit=2[vox_mix][vox_sc];"
        f"[1:a]atrim=0:{total_sec:.3f},asetpts=PTS-STARTPTS,"
        f"volume=0.22,afade=t=in:st=0:d=0.40,afade=t=out:st={fade_out_st:.3f}:d=1.20[bgm_pre];"
        f"[bgm_pre][vox_sc]sidechaincompress=threshold=0.02:ratio=6:attack=20:release=320[bgm_duck];"
        f"[vox_mix][bgm_duck]amix=inputs=2:duration=first:normalize=0,"
        f"loudnorm=I=-15:TP=-1.5:LRA=10[out]"
    )
    subprocess.check_call(
        [
            "ffmpeg", "-y", "-i", str(voice_raw), "-i", str(BGM_WAV),
            "-filter_complex", filter_complex, "-map", "[out]",
            "-ar", "44100", "-ac", "2", "-c:a", "libmp3lame", "-b:a", "128k",
            str(final_mp3),
        ],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    cfg["vtt_file"].parent.mkdir(parents=True, exist_ok=True)
    cfg["vtt_file"].write_text("\n".join(vtt_lines), encoding="utf-8")

    actual_dur = ffprobe_duration(final_mp3)
    print(f"  FINAL {final_mp3.name}: {actual_dur:.2f}s ({total_frames} frames @ {FPS}fps)")
    return {
        "lang": cfg["lang"],
        "direction": cfg["direction"],
        "voice": cfg["voice"],
        "audioFile": cfg["audio_file"],
        "fps": FPS,
        "durationSec": round(actual_dur, 3),
        "totalFrames": total_frames,
        "scenes": scenes_meta,
    }


def main() -> None:
    TMP_DIR.mkdir(parents=True, exist_ok=True)
    only = set(sys.argv[1:])
    need_volo = any(cfg["backend"] == "volo" and (not only or k in only) for k, cfg in TRACKS.items())
    volo = WarmVoloClient() if need_volo else None
    existing = {}
    if only and TIMELINE_OUT.is_file():
        existing = json.loads(TIMELINE_OUT.read_text(encoding="utf-8"))
    try:
        timeline = dict(existing)
        for key, cfg in TRACKS.items():
            if only and key not in only:
                continue
            timeline[key] = build_track(key, cfg, volo)
    finally:
        if volo is not None:
            volo.close()
    TIMELINE_OUT.write_text(json.dumps(timeline, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"Wrote {TIMELINE_OUT}")


if __name__ == "__main__":
    main()
