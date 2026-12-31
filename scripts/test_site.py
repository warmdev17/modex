"""Integrity checks for static showcase assets, installers, and bilingual i18n parity."""
from html.parser import HTMLParser
from pathlib import Path
import re
import shutil
import subprocess
import unittest

REPO_ROOT = Path(__file__).resolve().parent.parent
SITE_DIR = REPO_ROOT / "site"
SCRIPTS_DIR = REPO_ROOT / "scripts"


class _SiteHTMLInspector(HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.refs: list[str] = []
        self.i18n_keys: list[str] = []
        self.release_links: list[str] = []
        self.in_release_ver = False
        self.release_vers: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        attr_map = dict(attrs)
        for attr in ("src", "href"):
            val = attr_map.get(attr)
            if val:
                self.refs.append(val)
        key = attr_map.get("data-i18n")
        if key:
            self.i18n_keys.append(key)
        if "data-release-link" in attr_map and attr_map.get("href"):
            self.release_links.append(attr_map["href"])
        if "data-release-ver" in attr_map:
            self.in_release_ver = True

    def handle_data(self, data: str) -> None:
        if self.in_release_ver:
            text = data.strip()
            if text:
                self.release_vers.append(text)

    def handle_endtag(self, tag: str) -> None:
        self.in_release_ver = False


def _extract_lang_keys(i18n_src: str, lang: str) -> set[str]:
    marker = re.search(rf"^\s*{lang}\s*:\s*\{{", i18n_src, re.MULTILINE)
    if marker is None:
        raise AssertionError(f"missing language block {lang!r} in site/i18n.js")
    tail = i18n_src[marker.end():]
    # Scan line by line until matching closing brace at top indent level (2 spaces).
    keys: set[str] = set()
    for line in tail.splitlines():
        if re.match(r"^\s{2}\},?\s*$", line):
            break
        m = re.match(r"^\s+(?:'([^']+)'|([A-Za-z0-9_.]+))\s*:", line)
        if m:
            keys.add(m.group(1) or m.group(2))
    return keys


class SiteIntegrityTests(unittest.TestCase):
    def test_local_asset_links_and_screens_referenced(self):
        html = (SITE_DIR / "index.html").read_text(encoding="utf-8")
        inspector = _SiteHTMLInspector()
        inspector.feed(html)

        referenced_screens: set[str] = set()
        for ref in inspector.refs:
            if ref.startswith(("http://", "https://", "#", "mailto:")):
                continue
            clean = ref.split("#", 1)[0].split("?", 1)[0]
            if not clean:
                continue
            target = SITE_DIR / clean
            self.assertTrue(target.is_file(), f"missing site asset referenced by index.html: {clean}")
            if clean.startswith("assets/screens/"):
                referenced_screens.add(Path(clean).name)

        actual_screens = {p.name for p in (SITE_DIR / "assets" / "screens").glob("*.png")}
        self.assertEqual(referenced_screens, actual_screens, "orphan or missing screenshots in site/assets/screens")

    def test_bilingual_i18n_parity_and_no_stale_references(self):
        html = (SITE_DIR / "index.html").read_text(encoding="utf-8")
        i18n_src = (SITE_DIR / "i18n.js").read_text(encoding="utf-8")

        inspector = _SiteHTMLInspector()
        inspector.feed(html)

        vi_keys = _extract_lang_keys(i18n_src, "vi")
        en_keys = _extract_lang_keys(i18n_src, "en")
        self.assertEqual(vi_keys, en_keys, "vi and en i18n dictionaries drifted")
        for key in inspector.i18n_keys:
            self.assertIn(key, vi_keys, f"missing i18n key {key!r} for html data-i18n")

        self.assertNotIn("v0.1.0-dev.90", html)
        self.assertNotIn("v0.1.0-dev.90", i18n_src)
        self.assertNotIn("v0.1.0-dev.91", html)
        self.assertNotIn("v0.1.0-dev.93", html)
        self.assertNotIn("v0.1.0-dev.101", html)
        self.assertNotIn("v0.1.0-dev.103", html)
        self.assertNotIn("v0.1.0-dev.104", html)
        self.assertIn("https://modex.io.vn/install.sh", html)
        self.assertIn("https://modex.io.vn/install.ps1", (SITE_DIR / "app.js").read_text(encoding="utf-8"))
        # w1.desc must advertise native Windows without requiring WSL2.
        w1_vi = re.search(r"'w1\.desc':\s*'([^']+)'", i18n_src)
        w1_en = re.search(r"'w1\.desc':\s*'([^']+)'", i18n_src[i18n_src.index("  en:"):])
        self.assertIsNotNone(w1_vi)
        self.assertIsNotNone(w1_en)
        self.assertIn("không cần WSL2", w1_vi.group(1))
        self.assertIn("no WSL2", w1_en.group(1))

    def test_cname_and_synced_installers(self):
        self.assertEqual((SITE_DIR / "CNAME").read_text(encoding="utf-8").strip(), "modex.io.vn")
        self.assertEqual(
            (SITE_DIR / "install.sh").read_bytes(),
            (SCRIPTS_DIR / "install.sh").read_bytes(),
        )
        self.assertEqual(
            (SITE_DIR / "install.ps1").read_bytes(),
            (SCRIPTS_DIR / "install.ps1").read_bytes(),
        )

    def test_video_assets_and_release_tag_consistency(self):
        current_release = "v0.2.0-beta.1"
        video_dir = SITE_DIR / "assets" / "video"
        for name in ("poster-en.webp", "poster-vi.webp", "modex-demo-en.vtt", "modex-demo-vi.vtt"):
            target = video_dir / name
            self.assertTrue(target.is_file(), f"missing video asset: {target}")
            self.assertGreater(target.stat().st_size, 0, f"empty video asset: {target}")

        html = (SITE_DIR / "index.html").read_text(encoding="utf-8")
        video_match = re.search(r"<video\b([^>]*)>(.*?)</video>", html, re.DOTALL | re.IGNORECASE)
        self.assertIsNotNone(video_match, "missing <video> element in site/index.html")
        video_attrs, video_body = video_match.group(1), video_match.group(2)
        self.assertNotIn("crossorigin", video_attrs.lower(), "<video> must not set crossorigin for GitHub 302 asset streaming")
        poster_match = re.search(r'poster="([^"]+)"', video_attrs)
        self.assertIsNotNone(poster_match, "missing poster attribute on <video>")
        self.assertTrue((SITE_DIR / poster_match.group(1)).is_file(), f"missing poster file: {poster_match.group(1)}")
        self.assertIn(f"releases/download/{current_release}/modex-demo-", video_body)

    def test_release_tag_consistency_and_js_syntax(self):
        current_release = "v0.2.0-beta.1"
        html = (SITE_DIR / "index.html").read_text(encoding="utf-8")
        inspector = _SiteHTMLInspector()
        inspector.feed(html)
        self.assertGreaterEqual(len(inspector.release_vers), 3)
        self.assertEqual(set(inspector.release_vers), {current_release})
        expected_url = f"https://github.com/warmdev17/modex/releases/tag/{current_release}"
        self.assertGreaterEqual(len(inspector.release_links), 2)
        self.assertEqual(set(inspector.release_links), {expected_url})

        changelog = REPO_ROOT / "CHANGELOG.md"
        self.assertTrue(changelog.is_file(), "CHANGELOG.md is missing at repo root")
        self.assertIn(f"## [{current_release}]", changelog.read_text(encoding="utf-8"))

        node = shutil.which("node")
        if node is not None:
            for js_file in ("app.js", "i18n.js"):
                subprocess.check_call([node, "--check", str(SITE_DIR / js_file)])


if __name__ == "__main__":
    unittest.main()
