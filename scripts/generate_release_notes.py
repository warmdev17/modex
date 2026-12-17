"""Generate Markdown release notes from tag, commits, and SHA-256 checksums."""
from __future__ import annotations

import argparse
from pathlib import Path
import re
import subprocess
import sys

TAG_RE = re.compile(r"^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$")
SHA256_RE = re.compile(r"^[0-9a-fA-F]{64}$")
CODE_SPAN_RE = re.compile(r"(`[^`]*`)")
MAX_COMMIT_LINES = 30


def validate_tag(tag: str) -> str:
    clean = tag.strip()
    if not TAG_RE.fullmatch(clean):
        raise ValueError(f"invalid release tag: {tag!r}")
    return clean


def _strip_ctrl(value: str) -> str:
    return "".join(ch for ch in value if ord(ch) >= 32 and ord(ch) != 127).strip()


def _escape_commit_subject(text: str) -> str:
    parts = CODE_SPAN_RE.split(text)
    for idx in range(0, len(parts), 2):
        parts[idx] = parts[idx].replace("<", "&lt;").replace(">", "&gt;")
    return "".join(parts)


def parse_checksums(raw: str) -> list[tuple[str, str]]:
    rows: list[tuple[str, str]] = []
    for line in raw.splitlines():
        trimmed = line.strip()
        if not trimmed or trimmed.startswith("#"):
            continue
        parts = trimmed.split(None, 1)
        if len(parts) != 2:
            raise ValueError(f"invalid checksum line: {trimmed!r}")
        digest, name = _strip_ctrl(parts[0]), _strip_ctrl(parts[1])
        if name.startswith("*"):
            name = name[1:]
        if name.startswith("./"):
            name = name[2:]
        if not SHA256_RE.fullmatch(digest) or not name:
            raise ValueError(f"invalid SHA-256 entry: {trimmed!r}")
        rows.append((name, digest.lower()))
    return rows


def parse_commit_lines(raw: str, limit: int = MAX_COMMIT_LINES) -> list[str]:
    out: list[str] = []
    for line in raw.splitlines():
        clean = _strip_ctrl(line)
        if not clean:
            continue
        if clean.startswith("- ") or clean.startswith("* "):
            clean = clean[2:].strip()
        if clean:
            out.append(clean)
        if len(out) >= limit:
            break
    return out


def collect_git_commits(git_dir: Path, tag: str, prev_tag: str = "", limit: int = MAX_COMMIT_LINES) -> list[str]:
    clean_tag = validate_tag(tag)
    base = prev_tag.strip()
    if base:
        base = validate_tag(base)
    try:
        if not base:
            try:
                base = subprocess.check_output(
                    ["git", "describe", "--tags", "--abbrev=0", f"{clean_tag}^"],
                    cwd=git_dir,
                    stderr=subprocess.DEVNULL,
                    text=True,
                ).strip()
            except (subprocess.CalledProcessError, OSError):
                base = ""
        rev_range = f"{base}..{clean_tag}" if base else clean_tag
        raw = subprocess.check_output(
            ["git", "log", "--no-merges", f"-n{limit}", "--pretty=format:%s (%h)", rev_range, "--"],
            cwd=git_dir,
            stderr=subprocess.DEVNULL,
            text=True,
        )
        return parse_commit_lines(raw, limit=limit)
    except (subprocess.CalledProcessError, FileNotFoundError, OSError):
        return []


def render_release_notes(
    *,
    tag: str,
    version_code: int | None = None,
    checksums: list[tuple[str, str]] | None = None,
    commits: list[str] | None = None,
) -> str:
    clean_tag = validate_tag(tag)
    version = clean_tag[1:] if clean_tag.startswith("v") else clean_tag
    is_prerelease = "-" in clean_tag

    lines: list[str] = [f"## Modex {clean_tag}", ""]
    if is_prerelease:
        lines.extend([
            f"> Pre-release build (`{clean_tag}`). Verify signatures/checksums before upgrading.",
            "",
        ])

    lines.extend([
        "### Quick Install",
        "",
        "- **Linux / macOS (host CLI + supervisor):**",
        "  ```sh",
        "  curl -fsSL https://modex.io.vn/install.sh | sh",
        "  modex doctor",
        "  ```",
        "- **Windows 10 / 11 PowerShell (native, no WSL2/Admin required):**",
        "  ```powershell",
        "  irm https://modex.io.vn/install.ps1 | iex",
        "  modex doctor",
        "  ```",
        f"- **Self-hosted Cloud Relay:** Grab `modex-cloud_{version}_linux_{{amd64,arm64}}.tar.gz` or use `scripts/deploy_modex_cloud.sh`.",
        "",
        "### Android APK",
        "",
    ])

    apk_meta = f"`modex-{version}.apk` (Android 8.0+)"
    if version_code is not None:
        apk_meta += f" · `versionCode {version_code}`"
    lines.extend([
        "- Download {0}.".format(apk_meta),
        "- Installs cleanly in place over earlier official builds while preserving your existing signing identity and encrypted host profiles.",
        "",
        "### Desktop App & Web UI",
        "",
        "- **Self-contained Web UI (`modex ui`):** Prebuilt `modex` archives embed the desktop Web UI directly—run `modex ui` immediately without separate frontend assets.",
        "- **Native Tauri v2 Desktop (`modex-desktop`):** Ships with an isolated loopback bridge sidecar (`modex-bridge`):",
        f"  - **Linux (`x86_64`):** `modex-desktop_{version}_linux_amd64.deb`, `modex-desktop_{version}_linux_amd64.rpm`, or `modex-desktop_{version}_linux_amd64.tar.gz` (installs `modex-desktop` safely alongside CLI `modex`).",
        f"  - **macOS (`Apple Silicon`):** `modex-desktop_{version}_darwin_arm64.dmg` (unsigned/ad-hoc).",
        f"  - **Windows (`x64`):** `modex-desktop_{version}_windows_amd64-setup.exe` (NSIS installer, unsigned).",
        "",
    ])

    commit_items = parse_commit_lines("\n".join(commits or []))
    if commit_items:
        lines.extend(["### Changes", ""])
        for item in commit_items:
            lines.append(f"- {_escape_commit_subject(item)}")
        lines.append("")

    if checksums:
        lines.extend([
            "### SHA-256 Checksums",
            "",
            "| File | SHA-256 |",
            "| --- | --- |",
        ])
        for name, digest in checksums:
            safe_name = name.replace("`", "").replace("|", "\\|")
            safe_digest = digest.replace("`", "").replace("|", "\\|")
            lines.append(f"| `{safe_name}` | `{safe_digest}` |")
        lines.append("")

    return "\n".join(lines).rstrip() + "\n"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Generate Markdown release notes for Modex")
    parser.add_argument("--tag", required=True, help="Release tag (e.g. v0.1.0-dev.92)")
    parser.add_argument("--checksums", type=Path, help="Path to sha256sum checksums.txt")
    parser.add_argument("--version-code", type=int, help="Android versionCode embedded in APK")
    parser.add_argument("--prev-tag", default="", help="Optional previous git tag for changelog range")
    parser.add_argument("--commits-file", type=Path, help="Optional file of commit lines")
    parser.add_argument("--git-dir", type=Path, default=Path("."), help="Git directory when deriving commits")
    parser.add_argument("--output", type=Path, help="Optional output Markdown path (defaults to stdout)")
    args = parser.parse_args(argv)

    tag = validate_tag(args.tag)
    if args.prev_tag.strip():
        validate_tag(args.prev_tag)

    checksum_rows: list[tuple[str, str]] = []
    if args.checksums is not None:
        if not args.checksums.is_file():
            parser.error(f"checksums file not found: {args.checksums}")
        checksum_rows = parse_checksums(args.checksums.read_text(encoding="utf-8"))

    commits: list[str] = []
    if args.commits_file is not None:
        if not args.commits_file.is_file():
            parser.error(f"commits file not found: {args.commits_file}")
        commits = parse_commit_lines(args.commits_file.read_text(encoding="utf-8"))
    elif args.git_dir is not None and (args.git_dir / ".git").exists():
        commits = collect_git_commits(args.git_dir, tag, prev_tag=args.prev_tag)

    rendered = render_release_notes(
        tag=tag,
        version_code=args.version_code,
        checksums=checksum_rows,
        commits=commits,
    )
    if args.output is not None:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(rendered, encoding="utf-8")
    else:
        sys.stdout.write(rendered)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
