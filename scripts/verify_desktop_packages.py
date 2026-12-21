#!/usr/bin/env python3
"""Verify built Modex Desktop packages without executing platform installers."""
from __future__ import annotations

import argparse
from pathlib import Path
import subprocess
import sys
import tarfile


def _normalize_pkg_path(raw: str) -> str:
    clean = raw.strip()
    if clean.startswith("./"):
        clean = clean[1:]
    elif not clean.startswith("/"):
        clean = "/" + clean
    return clean


def verify(
    root: Path,
    *,
    platform: str,
    arch: str,
    version: str,
    min_bytes: int = 1024 * 1024,
) -> None:
    ver = version.strip().lstrip("v")
    if platform == "linux":
        deb_path = root / f"modex-desktop_{ver}_linux_{arch}.deb"
        rpm_path = root / f"modex-desktop_{ver}_linux_{arch}.rpm"
        tar_path = root / f"modex-desktop_{ver}_linux_{arch}.tar.gz"
        for p in (deb_path, rpm_path, tar_path):
            if not p.is_file() or p.stat().st_size < min_bytes:
                raise ValueError(f"missing or undersized Linux desktop artifact: {p}")

        pkg_name = subprocess.check_output(["dpkg-deb", "-f", str(deb_path), "Package"], text=True).strip()
        if pkg_name != "modex-desktop":
            raise ValueError(f"expected DEB Package=modex-desktop (to avoid CLI modex collision), got {pkg_name!r}")

        deb_listing = subprocess.check_output(["dpkg-deb", "-c", str(deb_path)], text=True)
        deb_paths: set[str] = set()
        for line in deb_listing.splitlines():
            parts = line.split()
            if parts:
                deb_paths.add(_normalize_pkg_path(parts[-1]))
        if "/usr/bin/modex-desktop" not in deb_paths or "/usr/bin/modex-bridge" not in deb_paths or "/usr/bin/modex-desktop-host" not in deb_paths:
            raise ValueError(f"DEB missing /usr/bin/modex-desktop, /usr/bin/modex-bridge, or /usr/bin/modex-desktop-host: {sorted(deb_paths)}")
        if "/usr/bin/modex" in deb_paths or "/usr/bin/modex-host" in deb_paths:
            raise ValueError("DEB must not ship /usr/bin/modex or /usr/bin/modex-host")

        rpm_listing = subprocess.check_output(["bsdtar", "-tf", str(rpm_path)], text=True)
        rpm_paths = {_normalize_pkg_path(line) for line in rpm_listing.splitlines() if line.strip()}
        if "/usr/bin/modex-desktop" not in rpm_paths or "/usr/bin/modex-bridge" not in rpm_paths or "/usr/bin/modex-desktop-host" not in rpm_paths:
            raise ValueError(f"RPM missing /usr/bin/modex-desktop, /usr/bin/modex-bridge, or /usr/bin/modex-desktop-host: {sorted(rpm_paths)}")
        if "/usr/bin/modex" in rpm_paths or "/usr/bin/modex-host" in rpm_paths:
            raise ValueError("RPM must not ship /usr/bin/modex or /usr/bin/modex-host")

        with tarfile.open(tar_path, "r:gz") as tar:
            members = {m.name: m for m in tar.getmembers()}
            for bin_name in ("modex-desktop", "modex-bridge", "modex-desktop-host"):
                m = members.get(bin_name)
                if m is None or not m.isfile() or (m.mode & 0o111) == 0:
                    raise ValueError(f"Linux tarball missing executable {bin_name}")
            if "modex-desktop.desktop" not in members:
                raise ValueError("Linux tarball missing modex-desktop.desktop")

        print(f"Verified Linux desktop .deb, .rpm, and .tar.gz for v{ver} ({arch})")
        return

    if platform == "darwin":
        dmg_path = root / f"modex-desktop_{ver}_darwin_{arch}.dmg"
        if not dmg_path.is_file() or dmg_path.stat().st_size < min_bytes:
            raise ValueError(f"missing or undersized macOS DMG: {dmg_path}")
        print(f"Verified macOS desktop DMG for v{ver} ({arch})")
        return

    if platform == "windows":
        exe_path = root / f"modex-desktop_{ver}_windows_{arch}-setup.exe"
        if not exe_path.is_file() or exe_path.stat().st_size < min_bytes:
            raise ValueError(f"missing or undersized Windows NSIS installer: {exe_path}")
        with exe_path.open("rb") as fh:
            magic = fh.read(2)
        if magic != b"MZ":
            raise ValueError(f"Windows installer lacks MZ PE header: {exe_path}")
        print(f"Verified Windows desktop NSIS setup.exe for v{ver} ({arch})")
        return

    raise ValueError(f"unsupported platform: {platform!r}")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify Modex Desktop release packages")
    parser.add_argument("--os", dest="platform", choices=("linux", "darwin", "windows"), required=True)
    parser.add_argument("--arch", choices=("amd64", "arm64"), required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--min-bytes", type=int, default=1024 * 1024)
    parser.add_argument("directory", type=Path)
    args = parser.parse_args(argv)
    verify(
        args.directory,
        platform=args.platform,
        arch=args.arch,
        version=args.version,
        min_bytes=args.min_bytes,
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
