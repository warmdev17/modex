#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO="$(cd "$ROOT/.." && pwd)"
PREVIEWS="$REPO/.modex/previews"
RAW_DIR="$ROOT/out/v3_raw"
SITE_VIDEO="$REPO/site/assets/video"

mkdir -p "$PREVIEWS" "$RAW_DIR" "$SITE_VIDEO"

render_one() {
  local comp="$1"
  local out_name="$2"
  local raw="$RAW_DIR/${out_name}.raw.mp4"
  local dst="$PREVIEWS/${out_name}"
  echo "=== RENDER $comp -> $out_name ==="
  pnpm --dir "$ROOT" exec remotion render src/index.ts "$comp" "$raw" \
    --concurrency=12 \
    --crf=23 \
    --x264-preset=fast \
    --pixel-format=yuv420p \
    --audio-codec=aac \
    --audio-bitrate=128k \
    --jpeg-quality=85 \
    --browser-executable /usr/sbin/google-chrome-stable
  echo "=== FASTSTART $out_name ==="
  ffmpeg -y -i "$raw" -c copy -movflags +faststart "$dst" >/dev/null 2>&1
  rm -f "$raw"
  echo "=== DONE $out_name ($(stat -c%s "$dst") bytes) ==="
}

# Teasers first (shortest), then Roasts, then Stories
render_one ModexTeaser16x9VI modex-teaser-16x9-vi.mp4
render_one ModexTeaser16x9EN modex-teaser-16x9-en.mp4
render_one ModexTeaser9x16VI modex-teaser-9x16-vi.mp4
render_one ModexTeaser9x16EN modex-teaser-9x16-en.mp4

render_one ModexRoast16x9VI modex-demo-vi.mp4
cp -f "$PREVIEWS/modex-demo-vi.mp4" "$PREVIEWS/modex-roast-16x9-vi.mp4"
render_one ModexRoast16x9EN modex-demo-en.mp4
cp -f "$PREVIEWS/modex-demo-en.mp4" "$PREVIEWS/modex-roast-16x9-en.mp4"
render_one ModexRoast9x16VI modex-tiktok-vi.mp4
render_one ModexRoast9x16EN modex-tiktok-en.mp4

render_one ModexStory16x9VI modex-story-16x9-vi.mp4
render_one ModexStory16x9EN modex-story-16x9-en.mp4
render_one ModexStory9x16VI modex-story-9x16-vi.mp4
render_one ModexStory9x16EN modex-story-9x16-en.mp4

# Refresh Showcase WebP posters from official Roast 16:9 hook (t=2.5s)
echo "=== POSTERS ==="
ffmpeg -y -ss 2.5 -i "$PREVIEWS/modex-demo-vi.mp4" -frames:v 1 "$RAW_DIR/poster-vi.png" >/dev/null 2>&1
ffmpeg -y -ss 2.5 -i "$PREVIEWS/modex-demo-en.mp4" -frames:v 1 "$RAW_DIR/poster-en.png" >/dev/null 2>&1
cwebp -q 78 "$RAW_DIR/poster-vi.png" -o "$SITE_VIDEO/poster-vi.webp" >/dev/null 2>&1
cwebp -q 78 "$RAW_DIR/poster-en.png" -o "$SITE_VIDEO/poster-en.webp" >/dev/null 2>&1
rm -f "$RAW_DIR/poster-vi.png" "$RAW_DIR/poster-en.png"

ls -lh "$PREVIEWS"/modex-*.mp4 "$SITE_VIDEO"/poster-*.webp
echo "ALL_12_V3_VIDEOS_DONE"
