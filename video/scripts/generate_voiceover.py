#!/usr/bin/env python3
"""Generate Volo AI (VieNeu) VI + Edge Neural EN voiceovers, WebVTT captions, and timeline.json.

Produces 4 broadcast-normalized MP3 tracks:
  - video/public/audio/narration-vi.mp3  (16:9 Product Tour, Volo AI VieNeu `minh_quan_pro`)
  - video/public/audio/narration-en.mp3  (16:9 Product Tour, Edge Neural `en-US-AndrewNeural`)
  - video/public/audio/tiktok-vi.mp3     (9:16 TikTok/Reels/Shorts, Volo AI VieNeu `minh_quan_pro`)
  - video/public/audio/tiktok-en.mp3     (9:16 TikTok/Reels/Shorts, Edge Neural `en-US-AndrewNeural`)

Volo AI sidecar writes exclusively to /tmp/volo_tmp_data (with models symlinked to
~/.tts-mcp/models) so the user's ~/.tts-mcp/volo.db history stays completely clean.
"""
from __future__ import annotations

import hashlib
import json
import os
import pathlib
import shutil
import subprocess
import sys
import time

FPS = 30
GAP_LANDSCAPE = 0.38
GAP_TIKTOK = 0.24
INTRO_PAD_LANDSCAPE = 0.30
INTRO_PAD_TIKTOK = 0.20
OUTRO_PAD_LANDSCAPE = 1.25
OUTRO_PAD_TIKTOK = 0.90

ROOT = pathlib.Path(__file__).resolve().parent.parent
REPO = ROOT.parent
AUDIO_OUT = ROOT / "public" / "audio"
SITE_VIDEO_OUT = REPO / "site" / "assets" / "video"
OUT_DIR = ROOT / "out"
TIMELINE_OUT = ROOT / "src" / "timeline.json"
TMP_DIR = OUT_DIR / "tts_tmp_v2"

APPIMAGE = pathlib.Path.home() / ".local" / "share" / "volo-ai" / "volo-ai.AppImage"
VOLO_EXTRACT = pathlib.Path("/tmp/volo_inspect")
VOLO_SIDECAR = VOLO_EXTRACT / "squashfs-root" / "usr" / "lib" / "Volo AI" / "sidecar" / "tts-sidecar"
VOLO_AUDIOCPP = VOLO_EXTRACT / "squashfs-root" / "usr" / "lib" / "Volo AI" / "sidecar" / "audiocpp-cli-x86_64-unknown-linux-gnu"
VOLO_TMP_DATA = pathlib.Path("/tmp/volo_tmp_data")
VI_VOICE = "minh_quan_pro"
EN_VOICE = "en-US-AndrewNeural"

# Pronunciation rules verified directly via read_file on Volo AI VieNeu output:
#   - VI: "Mô-dex" reads cleanly as "mô đéc" matching "Codex" while keeping English
#         tech terms (Claude Code, OpenCode, Antigravity, Desktop, Terminal, Computer Use,
#         Stage hunk, Cloud Relay) sounding crisp and natural.
#   - Domain: "Mô-dex chấm i o chấm v n" reads cleanly with zero "mót éc".
#   - On-screen text and .vtt captions ALWAYS keep clean "Modex" / "Codex" / "modex.io.vn".
TRACKS = {
    "landscape_vi": {
        "backend": "volo",
        "lang": "vi",
        "format": "landscape",
        "voice": f"vieneu:{VI_VOICE}",
        "audio_file": "audio/narration-vi.mp3",
        "vtt_file": SITE_VIDEO_OUT / "modex-demo-vi.vtt",
        "gap": GAP_LANDSCAPE,
        "intro": INTRO_PAD_LANDSCAPE,
        "outro": OUTRO_PAD_LANDSCAPE,
        "segments": [
            {
                "id": "hook",
                "badge": "v0.2.0-beta.1 · Public Beta",
                "spoken": "Gặp Mô-dex phiên bản không chấm hai beta. Một buồng lái Zero-Trust duy nhất để điều khiển Codex, Claude Code, OpenCode và Antigravity xuyên suốt Desktop, Android và Terminal.",
                "caption": "Modex v0.2.0-beta.1 — buồng lái Zero-Trust cho Codex, Claude Code, OpenCode & Antigravity trên Desktop, Android và Terminal.",
            },
            {
                "id": "desktop_workspace",
                "badge": "Desktop · Built-in Host",
                "spoken": "Trên Mô-dex Desktop, local host được tích hợp sẵn trên Linux, macOS và Windows. Ghim phiên đang chạy, gập gọn từng project, và chuyển đổi mượt giữa bốn coding agent ngay trong một không gian kính mờ.",
                "caption": "Modex Desktop tích hợp sẵn local host — ghim phiên, gập gọn Projects và chuyển mượt giữa 4 coding agent.",
            },
            {
                "id": "orchestrator",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Cần xử lý tính năng lớn? Multi-Agent Orchestrator điều phối chuỗi bốn vai trò Planner, Implementer, Reviewer và Deployer qua Claude Code, Codex, OpenCode và Antigravity trên Git worktree tách biệt, dừng lại chờ bạn duyệt một chạm trước khi hợp nhất.",
                "caption": "Multi-Agent Orchestrator: chuỗi 4 vai trò Planner → Implementer → Reviewer → Deployer trên Git worktree cô lập & duyệt 1 chạm.",
            },
            {
                "id": "mobile_glass",
                "badge": "Android · Liquid Glass",
                "spoken": "Rời bàn làm việc, mọi phiên vẫn đồng bộ tức thì sang Android với giao diện Liquid Glass sắc nét ở cả nền tối lẫn nền sáng, đi kèm mười chín theme đồng bộ và lịch sử turn cực gọn.",
                "caption": "Android Liquid Glass trọn khung hình — Dark Mocha, Light Latte, 19 theme đồng bộ và lịch sử turn gọn nhẹ.",
            },
            {
                "id": "desktop_computer",
                "badge": "Desktop · Computer Use v3",
                "spoken": "Quay lại Desktop với Computer Use v3. Bạn chỉ cần gắn thẻ tab Chrome thật ngay trong khung chat, xem luồng trực tiếp bên phải, và luôn làm chủ với nút Take Over cùng Panic Stop tức thì.",
                "caption": "Computer Use v3 + Chrome Companion: gắn thẻ @tab thật, xem stream trực tiếp, Take Over & Panic Stop tức thì.",
            },
            {
                "id": "tui_horizon",
                "badge": "Horizon TUI · Pure Go",
                "spoken": "Ưa dùng bàn phím? Horizon TUI thuần Go chạy thẳng trong Terminal. Mọi prompt được hiển thị sạch sẽ, bấm Ctrl G mở danh sách nhảy prompt toàn phiên và gõ lệnh computer để kiểm soát trình duyệt.",
                "caption": "Horizon TUI thuần Go: prompt sạch gọn, Ctrl+G (/prompts) nhảy toàn phiên và lệnh /computer status|stop.",
            },
            {
                "id": "desktop_diff_gate",
                "badge": "Diff & Safety Gates",
                "spoken": "Khi duyệt code trên Desktop, bạn soi Git diff trực quan, bấm Stage hunk từng phần, tick Sign-off và commit sạch sẽ. Còn khi cầm điện thoại, mọi lệnh nhạy cảm đều dừng lại chờ bạn duyệt một chạm kèm Git Checkpoint.",
                "caption": "Desktop: soi Unified Diff, Stage hunk & commit DCO (-s). Android: cổng duyệt an toàn 1 chạm & Git Checkpoint.",
            },
            {
                "id": "relay_outro",
                "badge": "Cloud Relay · modex.io.vn",
                "spoken": "Kết nối mọi thiết bị qua Cloud Relay Liquid Glass mã hóa đầu cuối, không JavaScript ngoài. Miễn phí hoàn toàn và mã nguồn mở — tải Mô-dex ngay tại Mô-dex chấm i o chấm v n.",
                "caption": "Cloud Relay Liquid Glass mã hóa E2E SSH. Miễn phí, mã nguồn mở (AGPLv3) — tải Modex v0.2.0-beta.1 tại modex.io.vn.",
            },
        ],
    },
    "landscape_en": {
        "backend": "edge",
        "lang": "en",
        "format": "landscape",
        "voice": EN_VOICE,
        "audio_file": "audio/narration-en.mp3",
        "vtt_file": SITE_VIDEO_OUT / "modex-demo-en.vtt",
        "gap": GAP_LANDSCAPE,
        "intro": INTRO_PAD_LANDSCAPE,
        "outro": OUTRO_PAD_LANDSCAPE,
        "segments": [
            {
                "id": "hook",
                "badge": "v0.2.0-beta.1 · Public Beta",
                "spoken": "Meet Modex zero point two beta. One Zero-Trust cockpit to drive Codex, Claude Code, OpenCode, and Antigravity across Desktop, Android, and Terminal.",
                "caption": "Modex v0.2.0-beta.1 — one Zero-Trust cockpit for Codex, Claude Code, OpenCode & Antigravity across Desktop, Android, and Terminal.",
            },
            {
                "id": "desktop_workspace",
                "badge": "Desktop · Built-in Host",
                "spoken": "On Modex Desktop, a built-in local host runs silently on Linux, macOS, and Windows. Pin active chats, collapse projects, and switch effortlessly between four coding agents in one frosted workspace.",
                "caption": "Modex Desktop ships a built-in local host — pinned chats, collapsible Projects, and seamless 4-agent switching.",
            },
            {
                "id": "orchestrator",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Tackling a big feature? Multi-Agent Orchestrator coordinates four distinct roles — Planner, Implementer, Reviewer, and Deployer — across Claude Code, Codex, OpenCode, and Antigravity inside an isolated Git worktree, pausing for one-tap approval before merge.",
                "caption": "Multi-Agent Orchestrator: 4-role Planner → Implementer → Reviewer → Deployer pipeline in an isolated Git worktree with 1-tap gate.",
            },
            {
                "id": "mobile_glass",
                "badge": "Android · Liquid Glass",
                "spoken": "Step away from your desk and every thread stays live on Android, rendered in crisp Liquid Glass across both dark and light modes, with nineteen synced themes and compact turn history.",
                "caption": "Android Liquid Glass in full frame — Dark Mocha, Light Latte, 19 synced themes, and compact turn history.",
            },
            {
                "id": "desktop_computer",
                "badge": "Desktop · Computer Use v3",
                "spoken": "Back on Desktop with Computer Use v3, tag any real Chrome tab right inside chat, stream the live view alongside your code, and keep full control with instant Take Over and Panic Stop.",
                "caption": "Computer Use v3 + Chrome Companion: tag live @tab entries, stream side by side, instant Take Over & Panic Stop.",
            },
            {
                "id": "tui_horizon",
                "badge": "Horizon TUI · Pure Go",
                "spoken": "Prefer the keyboard? Horizon TUI runs purely in Go right inside your terminal, with spotless prompt bubbles, Control G full-session prompt jumping, and slash computer browser controls.",
                "caption": "Horizon TUI in pure Go: clean prompt badges, Ctrl+G (/prompts) jump overlay, and /computer status|stop.",
            },
            {
                "id": "desktop_diff_gate",
                "badge": "Diff & Safety Gates",
                "spoken": "Review code straight on Desktop with unified Git diffs, one-click Stage hunk, and DCO sign-off commits. And on mobile, sensitive commands pause for one-tap approval backed by isolated Git checkpoints.",
                "caption": "Desktop: Unified Diff, one-click Stage hunk & DCO commit. Android: one-tap approval gates & Git checkpoints.",
            },
            {
                "id": "relay_outro",
                "badge": "Cloud Relay · modex.io.vn",
                "spoken": "Connect every device through the zero-JS Liquid Glass Cloud Relay over end-to-end encrypted SSH. Free, open source, and strictly on your own hardware — grab Modex today at modex.io.vn.",
                "caption": "Zero-JS Liquid Glass Cloud Relay over E2E SSH. Free & open source (AGPLv3) — try Modex v0.2.0-beta.1 at modex.io.vn.",
            },
        ],
    },
    "tiktok_vi": {
        "backend": "volo",
        "lang": "vi",
        "format": "tiktok",
        "voice": f"vieneu:{VI_VOICE}",
        "audio_file": "audio/tiktok-vi.mp3",
        "vtt_file": OUT_DIR / "modex-tiktok-vi.vtt",
        "gap": GAP_TIKTOK,
        "intro": INTRO_PAD_TIKTOK,
        "outro": OUTRO_PAD_TIKTOK,
        "segments": [
            {
                "id": "hook",
                "badge": "Modex v0.2.0-beta.1",
                "spoken": "Đang ra ngoài mà AI code trên máy tính bị kẹt? Gặp Mô-dex bản 0.2 beta — một buồng lái duy nhất cho Codex, Claude Code, OpenCode và Antigravity.",
                "caption": "Ra ngoài mà AI code bị kẹt? Gặp Modex v0.2.0-beta.1!",
            },
            {
                "id": "orchestrator",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Muốn bốn AI tự chia việc? Orchestrator ghép Planner, Implementer, Reviewer và Deployer trên Git worktree riêng, xong việc dừng lại chờ bạn bấm duyệt một chạm.",
                "caption": "Multi-Agent Orchestrator: 4 AI chia việc trên Git worktree riêng · Duyệt 1 chạm.",
            },
            {
                "id": "desktop_computer",
                "badge": "Computer Use v3",
                "spoken": "Trên Desktop, gắn thẻ tab Chrome thật ngay trong chat, xem luồng trực tiếp bên phải, muốn lấy lại chuột chỉ cần bấm Take Over hoặc Panic Stop.",
                "caption": "Tag @tab Chrome thật · Live stream · Take Over & Panic Stop.",
            },
            {
                "id": "mobile_glass",
                "badge": "Android Liquid Glass",
                "spoken": "Mở điện thoại lên là giao diện Liquid Glass mượt mà cả tối lẫn sáng, đồng bộ mười chín theme, và duyệt lệnh nhạy cảm chỉ bằng một chạm.",
                "caption": "Android Liquid Glass Dark/Light · 19 theme · Duyệt lệnh 1 chạm.",
            },
            {
                "id": "desktop_diff_tui",
                "badge": "Git Diff · Horizon TUI",
                "spoken": "Duyệt code siêu nhanh với Stage hunk và commit DCO trên Desktop, hoặc bật Horizon TUI thuần Go trong Terminal với Ctrl G nhảy prompt tức thì.",
                "caption": "Stage hunk + DCO trên Desktop · Horizon TUI Ctrl+G trong Terminal.",
            },
            {
                "id": "outro",
                "badge": "Free · AGPLv3",
                "spoken": "Hoàn toàn miễn phí, mã nguồn mở, chạy đúng trên máy bạn. Tải ngay tại Mô-dex chấm i o chấm v n!",
                "caption": "Miễn phí · AGPLv3 · BYO Host — modex.io.vn",
            },
        ],
    },
    "tiktok_en": {
        "backend": "edge",
        "lang": "en",
        "format": "tiktok",
        "voice": EN_VOICE,
        "audio_file": "audio/tiktok-en.mp3",
        "vtt_file": OUT_DIR / "modex-tiktok-en.vtt",
        "gap": GAP_TIKTOK,
        "intro": INTRO_PAD_TIKTOK,
        "outro": OUTRO_PAD_TIKTOK,
        "segments": [
            {
                "id": "hook",
                "badge": "Modex v0.2.0-beta.1",
                "spoken": "Away from your desk while your coding agent gets stuck? Meet Modex zero point two beta — one cockpit for Codex, Claude Code, OpenCode, and Antigravity.",
                "caption": "Coding agent stuck while you're away? Meet Modex v0.2.0-beta.1!",
            },
            {
                "id": "orchestrator",
                "badge": "Multi-Agent Orchestrator",
                "spoken": "Need four agents working as one team? Orchestrator chains Planner, Implementer, Reviewer, and Deployer in an isolated Git worktree, pausing for your one-tap approve.",
                "caption": "Multi-Agent Orchestrator: 4 agents in an isolated worktree · 1-tap approve.",
            },
            {
                "id": "desktop_computer",
                "badge": "Computer Use v3",
                "spoken": "On Desktop, tag any live Chrome tab inside chat, watch the real-time stream, and grab back control instantly with Take Over or Panic Stop.",
                "caption": "Tag live @tab · Real-time stream · Take Over & Panic Stop.",
            },
            {
                "id": "mobile_glass",
                "badge": "Android Liquid Glass",
                "spoken": "Open your phone for crisp Liquid Glass in dark and light mode, nineteen synced themes, and one-tap approval gates before anything risky runs.",
                "caption": "Android Liquid Glass Dark/Light · 19 themes · 1-tap approvals.",
            },
            {
                "id": "desktop_diff_tui",
                "badge": "Git Diff · Horizon TUI",
                "spoken": "Stage single hunks and sign off commits on Desktop, or fly through Terminal with pure-Go Horizon TUI and Control G prompt jumping.",
                "caption": "Stage hunk + DCO on Desktop · Horizon TUI Ctrl+G in Terminal.",
            },
            {
                "id": "outro",
                "badge": "Free · AGPLv3",
                "spoken": "One hundred percent free, open source, strictly on your hardware. Grab Modex today at modex.io.vn!",
                "caption": "100% Free · AGPLv3 · BYO Host — modex.io.vn",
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
        req_id = f"modex-{self._seq}"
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
            "ffprobe",
            "-v",
            "error",
            "-show_entries",
            "format=duration",
            "-of",
            "default=noprint_wrappers=1:nokey=1",
            str(path),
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
            "ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono",
            "-t", f"{dur_sec:.3f}", "-c:a", "pcm_s16le", str(path),
        ],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )


def normalize_to_wav(src: pathlib.Path, dst: pathlib.Path) -> None:
    subprocess.check_call(
        [
            "ffmpeg", "-y", "-i", str(src), "-ar", "44100", "-ac", "1",
            "-c:a", "pcm_s16le", str(dst),
        ],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )


def build_track(track_key: str, cfg: dict, volo: WarmVoloClient | None) -> dict:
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
        if not (seg_wav.is_file() and seg_wav.stat().st_size > 4000):
            # Migrate any pre-hash cached WAV matching this exact segment id
            legacy_matches = sorted(tdir.glob(f"[0-9][0-9]_{seg['id']}.wav"))
            if legacy_matches and legacy_matches[0].stat().st_size > 4000:
                shutil.copy2(legacy_matches[0], seg_wav)
        if seg_wav.is_file() and seg_wav.stat().st_size > 4000:
            print(f"  CACHE {seg_wav.name} ({seg_wav.stat().st_size} bytes)")
        elif cfg["backend"] == "volo":
            assert volo is not None
            raw_wav = tdir / f"{idx:02d}_{seg['id']}.raw.wav"
            t0 = time.monotonic()
            volo.synthesize(seg["spoken"], raw_wav)
            normalize_to_wav(raw_wav, seg_wav)
            raw_wav.unlink(missing_ok=True)
            print(f"  VOLO OK {seg_wav.name} ({time.monotonic() - t0:.2f}s, {seg_wav.stat().st_size} bytes)")
        else:
            raw_mp3 = tdir / f"{idx:02d}_{seg['id']}.raw.mp3"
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
    AUDIO_OUT.mkdir(parents=True, exist_ok=True)
    final_mp3 = ROOT / "public" / cfg["audio_file"]
    subprocess.check_call(
        [
            "ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", str(list_file),
            "-af", "loudnorm=I=-16:TP=-1.5:LRA=11",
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
        "format": cfg["format"],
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
