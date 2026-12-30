#!/usr/bin/env python3
"""Deterministic release packager for Modex Browser Companion (Chrome Web Store + unpacked)."""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import pathlib
import sys
import zipfile

EXPECTED_EXTENSION_ID = "hcigamnkpkhfdhjkeneogiapeobdceip"
EXPECTED_PERMISSIONS = ["debugger", "tabs", "activeTab", "nativeMessaging", "storage"]
ALLOWLISTED_FILES = [
    "background.js",
    "icons/icon128.png",
    "icons/icon16.png",
    "icons/icon32.png",
    "icons/icon48.png",
    "manifest.json",
    "overlay.js",
    "popup.css",
    "popup.html",
    "popup.js",
]
PNG_MAGIC = b"\x89PNG\r\n\x1a\n"
FIXED_ZIP_TIME = (2026, 1, 1, 0, 0, 0)


def derive_extension_id(public_key_b64: str) -> str:
    """Derive Chromium Extension ID from base64-encoded SPKI DER public key."""
    der = base64.b64decode(public_key_b64, validate=True)
    digest = hashlib.sha256(der).digest()[:16]
    return "".join(chr(ord("a") + (b >> 4)) + chr(ord("a") + (b & 0xF)) for b in digest)


def validate_extension_dir(ext_dir: pathlib.Path) -> tuple[dict, str]:
    manifest_path = ext_dir / "manifest.json"
    if not manifest_path.is_file():
        raise ValueError(f"missing manifest.json in {ext_dir}")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    if manifest.get("manifest_version") != 3:
        raise ValueError(f"expected manifest_version=3, got {manifest.get('manifest_version')!r}")
    version = str(manifest.get("version") or "").strip()
    if not version:
        raise ValueError("manifest.json version must be non-empty")
    perms = manifest.get("permissions")
    if perms != EXPECTED_PERMISSIONS:
        raise ValueError(f"unexpected permissions: {perms!r} (expected {EXPECTED_PERMISSIONS!r})")
    key = str(manifest.get("key") or "").strip()
    if not key:
        raise ValueError("manifest.json must include fixed public 'key'")
    ext_id = derive_extension_id(key)
    if ext_id != EXPECTED_EXTENSION_ID:
        raise ValueError(f"extension ID mismatch: derived {ext_id}, expected {EXPECTED_EXTENSION_ID}")

    for rel in ALLOWLISTED_FILES:
        fpath = ext_dir / rel
        if not fpath.is_file():
            raise ValueError(f"missing required extension file: {rel}")
        raw = fpath.read_bytes()
        if not raw:
            raise ValueError(f"extension file is empty: {rel}")
        if rel.endswith(".png") and not raw.startswith(PNG_MAGIC):
            raise ValueError(f"invalid PNG header in {rel}")
    return manifest, version


def write_deterministic_zip(ext_dir: pathlib.Path, out_path: pathlib.Path, manifest: dict, strip_key: bool) -> str:
    out_path.parent.mkdir(parents=True, exist_ok=True)
    m_copy = dict(manifest)
    if strip_key:
        m_copy.pop("key", None)
    manifest_bytes = (json.dumps(m_copy, indent=2) + "\n").encode("utf-8")

    with zipfile.ZipFile(out_path, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as zf:
        for rel in sorted(ALLOWLISTED_FILES):
            data = manifest_bytes if rel == "manifest.json" else (ext_dir / rel).read_bytes()
            zi = zipfile.ZipInfo(filename=rel, date_time=FIXED_ZIP_TIME)
            zi.compress_type = zipfile.ZIP_DEFLATED
            zi.external_attr = (0o644 << 16)
            zf.writestr(zi, data)
    return hashlib.sha256(out_path.read_bytes()).hexdigest()


def package_extension(ext_dir: pathlib.Path, out_dir: pathlib.Path) -> dict[str, tuple[pathlib.Path, str]]:
    manifest, version = validate_extension_dir(ext_dir)
    cws_path = out_dir / f"modex-browser-companion-v{version}-cws.zip"
    unpacked_path = out_dir / f"modex-browser-companion-v{version}-unpacked.zip"
    cws_sha = write_deterministic_zip(ext_dir, cws_path, manifest, strip_key=True)
    unpacked_sha = write_deterministic_zip(ext_dir, unpacked_path, manifest, strip_key=False)
    sha_file = out_dir / f"modex-browser-companion-v{version}.sha256"
    sha_file.write_text(
        f"{cws_sha}  {cws_path.name}\n{unpacked_sha}  {unpacked_path.name}\n",
        encoding="utf-8",
    )
    return {
        "cws": (cws_path, cws_sha),
        "unpacked": (unpacked_path, unpacked_sha),
        "sha256": (sha_file, hashlib.sha256(sha_file.read_bytes()).hexdigest()),
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Package Modex Browser Companion MV3 extension")
    parser.add_argument(
        "--ext-dir",
        type=pathlib.Path,
        default=pathlib.Path("extensions/chrome-companion"),
        help="Path to extensions/chrome-companion",
    )
    parser.add_argument(
        "--out-dir",
        type=pathlib.Path,
        default=pathlib.Path(".modex/dist/chrome-companion"),
        help="Output directory for CWS and unpacked ZIP artifacts",
    )
    args = parser.parse_args(argv)
    results = package_extension(args.ext_dir, args.out_dir)
    print(f"Extension ID: {EXPECTED_EXTENSION_ID}")
    for kind in ("cws", "unpacked", "sha256"):
        p, digest = results[kind]
        print(f"{kind}: {p}  sha256={digest}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
