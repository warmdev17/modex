#!/usr/bin/env python3
"""Generate EN and VI neural voiceovers, WebVTT captions, and frame-aligned timeline.json for Remotion."""
from __future__ import annotations

import json
import pathlib
import subprocess
import sys
import time

FPS = 30
GAP_SEC = 0.40
ROOT = pathlib.Path(__file__).resolve().parent.parent
REPO = ROOT.parent
AUDIO_OUT = ROOT / "public" / "audio"
VTT_OUT = REPO / "site" / "assets" / "video"
TIMELINE_OUT = ROOT / "src" / "timeline.json"
TMP_DIR = ROOT / "out" / "tts_tmp"

# Exact pronunciation verified by listening directly:
# - EN (en-US-AndrewNeural): "Modex" sounds cleanly like "MOH-dex" matching "Codex".
# - VI (vi-VN-NamMinhNeural): "Mô-đéc" sounds cleanly like "mô đéc" matching "Cô-đéc" (never "mót éc").
# Subtitles (.vtt) and on-screen copy always restore clean "Modex" and "Codex".
SCENES = {
    "en": {
        "voice": "en-US-AndrewNeural",
        "segments": [
            {
                "id": "hook",
                "spoken": "Meet Modex zero point two beta. One Zero-Trust cockpit to drive Codex, Claude Code, OpenCode, and Antigravity across your phone, desktop, and terminal.",
                "caption": "Meet Modex v0.2.0-beta.1 — one Zero-Trust cockpit for Codex, Claude Code, OpenCode, and Antigravity across phone, desktop, and terminal.",
                "badge": "v0.2.0-beta.1 · Public Beta",
            },
            {
                "id": "mobile",
                "spoken": "On Android, Liquid Glass keeps every conversation crisp in both dark and light mode. Scroll effortlessly through long sessions with compact turn history, switch between nineteen synced themes, and approve sensitive diffs before the agent moves on.",
                "caption": "On Android, Liquid Glass keeps every chat crisp in Dark and Light mode. Compact turn history, 19 synced themes, and one-tap approval gates.",
                "badge": "Android · Liquid Glass",
            },
            {
                "id": "computer",
                "spoken": "With Computer Use v3 and the Chrome Companion extension, tag any live browser tab, watch real-time streaming inside your workspace, and keep full control with instant Take Over and Panic Stop.",
                "caption": "Computer Use v3 + Chrome Companion: tag any live tab, stream in real time, and stay in control with Take Over and Panic Stop.",
                "badge": "Computer Use v3 · Chrome Companion",
            },
            {
                "id": "desktop",
                "spoken": "On Modex Desktop, a built-in host launches silently on Linux, macOS, and Windows. Pin active chats, inspect files and git diffs with one-click hunk staging, and run multiple agents side by side without leaving one frosted workspace.",
                "caption": "Modex Desktop ships with a built-in host on Linux, macOS, and Windows — pinned sessions, hunk-level Git diffs, and multi-agent workflows.",
                "badge": "Desktop · Built-in Host & Diff",
            },
            {
                "id": "tui_relay",
                "spoken": "Prefer the keyboard? Horizon TUI runs purely in Go right inside your terminal, with instant prompt jumping via Control G and slash computer controls. And the redesigned Liquid Glass Cloud Relay connects every device with end-to-end encrypted SSH.",
                "caption": "Horizon TUI runs natively in your terminal with /prompts (Ctrl+G) and /computer — paired with the Liquid Glass Zero-Trust Cloud Relay.",
                "badge": "Horizon TUI · Cloud Relay",
            },
            {
                "id": "outro",
                "spoken": "Free, open source, and strictly on your own hardware. Install Modex in one line and grab the v0.2.0 beta today at modex.io.vn.",
                "caption": "Free, open source (AGPLv3), and strictly BYO Host. Try Modex v0.2.0-beta.1 today at modex.io.vn.",
                "badge": "AGPLv3 · modex.io.vn",
            },
        ],
    },
    "vi": {
        "voice": "vi-VN-NamMinhNeural",
        "segments": [
            {
                "id": "hook",
                "spoken": "Đây là Mô-đéc phiên bản không chấm hai beta. Một buồng lái Zero-Trust duy nhất để điều khiển Cô-đéc, Claude Code, OpenCode và Antigravity xuyên suốt điện thoại, desktop và terminal.",
                "caption": "Modex v0.2.0-beta.1 — buồng lái Zero-Trust duy nhất cho Codex, Claude Code, OpenCode và Antigravity trên điện thoại, desktop và terminal.",
                "badge": "v0.2.0-beta.1 · Public Beta",
            },
            {
                "id": "mobile",
                "spoken": "Trên Android, giao diện Liquid Glass giữ mọi cuộc trò chuyện sắc nét ở cả nền tối lẫn nền sáng. Lịch sử turn gọn nhẹ mượt mà, đồng bộ 19 theme, và duyệt kỹ từng thay đổi quan trọng ngay trước khi agent tiếp tục.",
                "caption": "Android Liquid Glass sắc nét cả Dark lẫn Light: lịch sử turn gọn nhẹ, 19 theme đồng bộ và cổng duyệt lệnh an toàn.",
                "badge": "Android · Liquid Glass",
            },
            {
                "id": "computer",
                "spoken": "Nhờ Computer Use v3 và tiện ích Chrome Companion, bạn chỉ cần gắn thẻ tab trình duyệt thật, xem luồng trực tiếp ngay trong buồng lái, và luôn nắm quyền với nút Take Over cùng Panic Stop tức thì.",
                "caption": "Computer Use v3 + Chrome Companion: gắn thẻ tab thật, xem trực tiếp, và làm chủ tức thì với Take Over & Panic Stop.",
                "badge": "Computer Use v3 · Chrome Companion",
            },
            {
                "id": "desktop",
                "spoken": "Trên Mô-đéc Desktop, local host được tích hợp sẵn và tự bật ngầm trên Linux, mac OS và Windows. Ghim phiên quan trọng, soi Git diff và stage từng hunk chỉ một chạm trong cùng một không gian kính mờ.",
                "caption": "Modex Desktop tích hợp sẵn local host trên Linux, macOS và Windows — ghim phiên, soi Git diff và stage từng hunk một chạm.",
                "badge": "Desktop · Built-in Host & Diff",
            },
            {
                "id": "tui_relay",
                "spoken": "Nếu mê bàn phím, Horizon TUI thuần Go chạy thẳng trong terminal với phím tắt nhảy prompt bằng Control G và lệnh gạch chéo computer. Đi kèm là cổng Cloud Relay Liquid Glass kết nối mọi thiết bị qua SSH mã hóa đầu cuối.",
                "caption": "Horizon TUI thuần Go với /prompts (Ctrl+G) và /computer — kết nối xuyên thiết bị qua Cloud Relay Liquid Glass mã hóa đầu cuối.",
                "badge": "Horizon TUI · Cloud Relay",
            },
            {
                "id": "outro",
                "spoken": "Miễn phí hoàn toàn, mã nguồn mở, và chạy đúng trên máy của bạn. Cài Mô-đéc chỉ với một dòng lệnh và trải nghiệm beta ngay tại Mô-đéc chấm i-ô chấm vê-en.",
                "caption": "Miễn phí, mã nguồn mở (AGPLv3), BYO Host. Cài Modex v0.2.0-beta.1 chỉ một dòng lệnh tại modex.io.vn.",
                "badge": "AGPLv3 · modex.io.vn",
            },
        ],
    },
}


def synthesize_with_retry(voice: str, text: str, out_mp3: pathlib.Path, attempts: int = 8) -> None:
    for i in range(1, attempts + 1):
        out_mp3.unlink(missing_ok=True)
        res = subprocess.run(
            ["uvx", "edge-tts", "--voice", voice, "--text", text, "--write-media", str(out_mp3)],
            capture_output=True,
            text=True,
        )
        if res.returncode == 0 and out_mp3.is_file() and out_mp3.stat().st_size > 1000:
            print(f"  OK[{i}] {out_mp3.name} ({out_mp3.stat().st_size} bytes)")
            return
        print(f"  RETRY[{i}] {out_mp3.name}: {res.stderr.strip()[-120:]}")
        time.sleep(1.5 * i)
    raise RuntimeError(f"edge-tts failed after {attempts} attempts for {out_mp3.name}")


def ffprobe_duration(path: pathlib.Path) -> float:
    out = subprocess.check_output(
        ["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", str(path)],
        text=True,
    ).strip()
    return float(out)


def fmt_vtt(sec: float) -> str:
    ms = int(round(sec * 1000))
    h, ms = divmod(ms, 3_600_000)
    m, ms = divmod(ms, 60_000)
    s, ms = divmod(ms, 1000)
    return f"{h:02d}:{m:02d}:{s:02d}.{ms:03d}"


def build_lang(lang: str, cfg: dict) -> dict:
    print(f"=== Generating {lang.upper()} ({cfg['voice']}) ===")
    lang_tmp = TMP_DIR / lang
    lang_tmp.mkdir(parents=True, exist_ok=True)
    silence = lang_tmp / "silence.mp3"
    subprocess.check_call(
        ["ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=24000:cl=mono", "-t", f"{GAP_SEC:.2f}", "-c:a", "libmp3lame", "-q:a", "4", str(silence)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    intro_pad = lang_tmp / "intro.mp3"
    subprocess.check_call(
        ["ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=24000:cl=mono", "-t", "0.35", "-c:a", "libmp3lame", "-q:a", "4", str(intro_pad)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    outro_pad = lang_tmp / "outro.mp3"
    subprocess.check_call(
        ["ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=24000:cl=mono", "-t", "1.40", "-c:a", "libmp3lame", "-q:a", "4", str(outro_pad)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    concat_list = [intro_pad]
    cursor = 0.35
    scenes_meta = []
    vtt_lines = ["WEBVTT", ""]

    for idx, seg in enumerate(cfg["segments"]):
        mp3 = lang_tmp / f"{idx:02d}_{seg['id']}.mp3"
        if not (mp3.is_file() and mp3.stat().st_size > 1000):
            synthesize_with_retry(cfg["voice"], seg["spoken"], mp3)
        else:
            print(f"  CACHE {mp3.name} ({mp3.stat().st_size} bytes)")
        dur = ffprobe_duration(mp3)
        start_sec = cursor
        end_sec = start_sec + dur
        # Scene visual window holds slightly past voice end (gap or outro hold)
        hold_after = 1.40 if idx == len(cfg["segments"]) - 1 else GAP_SEC
        scene_dur = dur + hold_after + (0.35 if idx == 0 else 0.0)
        scene_start = 0.0 if idx == 0 else start_sec
        scenes_meta.append({
            "id": seg["id"],
            "badge": seg["badge"],
            "caption": seg["caption"],
            "audioStartSec": round(start_sec, 3),
            "audioEndSec": round(end_sec, 3),
            "startFrame": int(round(scene_start * FPS)),
            "durationFrames": max(1, int(round(scene_dur * FPS))),
        })
        vtt_lines.append(f"{idx + 1}")
        vtt_lines.append(f"{fmt_vtt(start_sec)} --> {fmt_vtt(end_sec)}")
        vtt_lines.append(seg["caption"])
        vtt_lines.append("")

        concat_list.append(mp3)
        cursor = end_sec
        if idx < len(cfg["segments"]) - 1:
            concat_list.append(silence)
            cursor += GAP_SEC
    concat_list.append(outro_pad)
    total_sec = cursor + 1.40

    # Recompute exact contiguous startFrame/durationFrames summing to totalFrames
    total_frames = int(round(total_sec * FPS))
    for i, sm in enumerate(scenes_meta):
        if i + 1 < len(scenes_meta):
            next_start = scenes_meta[i + 1]["startFrame"]
            sm["durationFrames"] = next_start - sm["startFrame"]
        else:
            sm["durationFrames"] = total_frames - sm["startFrame"]

    list_file = lang_tmp / "concat.txt"
    list_file.write_text("\n".join(f"file '{p.resolve()}'" for p in concat_list) + "\n", encoding="utf-8")
    AUDIO_OUT.mkdir(parents=True, exist_ok=True)
    final_mp3 = AUDIO_OUT / f"narration-{lang}.mp3"
    subprocess.check_call(
        ["ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", str(list_file), "-ar", "44100", "-ac", "2", "-c:a", "libmp3lame", "-b:a", "128k", str(final_mp3)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    VTT_OUT.mkdir(parents=True, exist_ok=True)
    vtt_path = VTT_OUT / f"modex-demo-{lang}.vtt"
    vtt_path.write_text("\n".join(vtt_lines), encoding="utf-8")

    actual_dur = ffprobe_duration(final_mp3)
    print(f"  FINAL {final_mp3.name}: {actual_dur:.2f}s ({total_frames} frames @ {FPS}fps)")
    return {
        "lang": lang,
        "voice": cfg["voice"],
        "audioFile": f"audio/narration-{lang}.mp3",
        "fps": FPS,
        "durationSec": round(actual_dur, 3),
        "totalFrames": total_frames,
        "scenes": scenes_meta,
    }


def main() -> None:
    TMP_DIR.mkdir(parents=True, exist_ok=True)
    timeline = {lang: build_lang(lang, cfg) for lang, cfg in SCENES.items()}
    TIMELINE_OUT.write_text(json.dumps(timeline, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"Wrote {TIMELINE_OUT}")


if __name__ == "__main__":
    main()
