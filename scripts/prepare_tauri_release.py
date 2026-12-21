#!/usr/bin/env python3
"""Prepare Tauri v2 sidecars/config overlays and collect cross-OS release bundles."""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import sys
import tarfile

SEMVER_RE = re.compile(r"^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$")
TRIPLE_RE = re.compile(r"^[A-Za-z0-9_.-]+$")
ALLOWED_OS = ("linux", "darwin", "windows")
ALLOWED_ARCH = ("amd64", "arm64")


def validate_semver(raw: str) -> str:
    clean = raw.strip().lstrip("v")
    if not SEMVER_RE.fullmatch(clean):
        raise ValueError(f"invalid SemVer version: {raw!r}")
    return clean


def validate_triple(raw: str) -> str:
    clean = raw.strip()
    if not TRIPLE_RE.fullmatch(clean):
        raise ValueError(f"invalid Rust target triple: {raw!r}")
    return clean


def stage_sidecar(
    *,
    version: str,
    triple: str,
    bridge_bin: Path,
    host_bin: Path | None = None,
    tauri_dir: Path,
    config_out: Path,
) -> Path:
    ver = validate_semver(version)
    tr = validate_triple(triple)
    if bridge_bin.is_symlink() or not bridge_bin.is_file() or bridge_bin.stat().st_size == 0:
        raise ValueError(f"bridge binary missing or invalid: {bridge_bin}")
    if host_bin is not None and (host_bin.is_symlink() or not host_bin.is_file() or host_bin.stat().st_size == 0):
        raise ValueError(f"host binary missing or invalid: {host_bin}")
    if not tauri_dir.is_dir():
        raise ValueError(f"tauri directory missing: {tauri_dir}")

    ext = ".exe" if "windows" in tr.lower() else ""
    binaries_dir = tauri_dir / "binaries"
    binaries_dir.mkdir(parents=True, exist_ok=True)
    sidecar_dest = binaries_dir / f"modex-bridge-{tr}{ext}"
    shutil.copy2(bridge_bin, sidecar_dest)
    if ext == "":
        sidecar_dest.chmod(0o755)

    external_bins = ["binaries/modex-bridge"]
    if host_bin is not None:
        host_dest = binaries_dir / f"modex-desktop-host-{tr}{ext}"
        shutil.copy2(host_bin, host_dest)
        if ext == "":
            host_dest.chmod(0o755)
        external_bins.append("binaries/modex-desktop-host")

    overlay = {
        "version": ver,
        "bundle": {
            "active": True,
            "externalBin": external_bins,
        },
    }
    config_out.parent.mkdir(parents=True, exist_ok=True)
    config_out.write_text(json.dumps(overlay, indent=2) + "\n", encoding="utf-8")
    return sidecar_dest


def _find_unique(root: Path, pattern: str) -> Path:
    matches = sorted(p for p in root.rglob(pattern) if p.is_file() and not p.is_symlink())
    if len(matches) != 1:
        raise ValueError(f"expected exactly 1 {pattern} under {root}, found {len(matches)}: {matches}")
    return matches[0]


def _desktop_entry_text() -> str:
    return (
        "[Desktop Entry]\n"
        "Type=Application\n"
        "Name=Modex\n"
        "Comment=Zero-Trust Desktop Cockpit for Coding Agents\n"
        "Exec=modex-desktop %u\n"
        "Icon=modex-desktop\n"
        "Terminal=false\n"
        "Categories=Development;\n"
        "MimeType=x-scheme-handler/modex;\n"
    )


def collect_bundles(
    *,
    bundle_dir: Path,
    binary_dir: Path,
    bridge_bin: Path,
    host_bin: Path | None = None,
    platform: str,
    arch: str,
    version: str,
    out_dir: Path,
    icon_path: Path | None = None,
) -> list[Path]:
    ver = validate_semver(version)
    if platform not in ALLOWED_OS:
        raise ValueError(f"unsupported platform: {platform!r}")
    if arch not in ALLOWED_ARCH:
        raise ValueError(f"unsupported arch: {arch!r}")
    if not bundle_dir.is_dir():
        raise ValueError(f"bundle directory missing: {bundle_dir}")

    out_dir.mkdir(parents=True, exist_ok=True)
    produced: list[Path] = []

    if platform == "linux":
        deb_root = bundle_dir / "deb" if (bundle_dir / "deb").is_dir() else bundle_dir
        rpm_root = bundle_dir / "rpm" if (bundle_dir / "rpm").is_dir() else bundle_dir
        deb_src = _find_unique(deb_root, "*.deb")
        rpm_src = _find_unique(rpm_root, "*.rpm")

        deb_dest = out_dir / f"modex-desktop_{ver}_linux_{arch}.deb"
        rpm_dest = out_dir / f"modex-desktop_{ver}_linux_{arch}.rpm"
        shutil.copy2(deb_src, deb_dest)
        shutil.copy2(rpm_src, rpm_dest)
        produced.extend([deb_dest, rpm_dest])

        desktop_bin = binary_dir / "modex-desktop"
        if desktop_bin.is_symlink() or not desktop_bin.is_file() or desktop_bin.stat().st_size == 0:
            raise ValueError(f"linux release binary missing: {desktop_bin}")
        if bridge_bin.is_symlink() or not bridge_bin.is_file() or bridge_bin.stat().st_size == 0:
            raise ValueError(f"linux bridge binary missing: {bridge_bin}")
        if host_bin is not None and (host_bin.is_symlink() or not host_bin.is_file() or host_bin.stat().st_size == 0):
            raise ValueError(f"linux host binary missing: {host_bin}")

        tar_entries = [(desktop_bin, "modex-desktop"), (bridge_bin, "modex-bridge")]
        if host_bin is not None:
            tar_entries.append((host_bin, "modex-desktop-host"))

        tar_dest = out_dir / f"modex-desktop_{ver}_linux_{arch}.tar.gz"
        with tarfile.open(tar_dest, "w:gz") as tar:
            for bin_src, arc_name in tar_entries:
                info = tar.gettarinfo(str(bin_src), arcname=arc_name)
                info.mode = 0o755
                info.uid = 0
                info.gid = 0
                info.uname = "root"
                info.gname = "root"
                with bin_src.open("rb") as fh:
                    tar.addfile(info, fh)

            import io
            desktop_bytes = _desktop_entry_text().encode("utf-8")
            d_info = tarfile.TarInfo("modex-desktop.desktop")
            d_info.size = len(desktop_bytes)
            d_info.mode = 0o644
            tar.addfile(d_info, io.BytesIO(desktop_bytes))

            if icon_path is not None and icon_path.is_file() and not icon_path.is_symlink():
                i_info = tar.gettarinfo(str(icon_path), arcname="modex-desktop.png")
                i_info.mode = 0o644
                i_info.uid = 0
                i_info.gid = 0
                i_info.uname = "root"
                i_info.gname = "root"
                with icon_path.open("rb") as fh:
                    tar.addfile(i_info, fh)
        produced.append(tar_dest)

    elif platform == "darwin":
        dmg_root = bundle_dir / "dmg" if (bundle_dir / "dmg").is_dir() else bundle_dir
        dmg_src = _find_unique(dmg_root, "*.dmg")
        dmg_dest = out_dir / f"modex-desktop_{ver}_darwin_{arch}.dmg"
        shutil.copy2(dmg_src, dmg_dest)
        produced.append(dmg_dest)

    elif platform == "windows":
        nsis_root = bundle_dir / "nsis" if (bundle_dir / "nsis").is_dir() else bundle_dir
        exe_src = _find_unique(nsis_root, "*-setup.exe")
        exe_dest = out_dir / f"modex-desktop_{ver}_windows_{arch}-setup.exe"
        shutil.copy2(exe_src, exe_dest)
        produced.append(exe_dest)

    return produced


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Prepare and collect Tauri v2 desktop release bundles")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_stage = sub.add_parser("stage-sidecar", help="Stage modex-bridge and optional modex-desktop-host sidecars and write Tauri config overlay")
    p_stage.add_argument("--version", required=True)
    p_stage.add_argument("--triple", required=True)
    p_stage.add_argument("--bridge-bin", type=Path, required=True)
    p_stage.add_argument("--host-bin", type=Path, default=None)
    p_stage.add_argument("--tauri-dir", type=Path, default=Path("desktop/src-tauri"))
    p_stage.add_argument("--config-out", type=Path, required=True)

    p_collect = sub.add_parser("collect-bundles", help="Collect built installers into canonical asset names")
    p_collect.add_argument("--bundle-dir", type=Path, required=True)
    p_collect.add_argument("--binary-dir", type=Path, required=True)
    p_collect.add_argument("--bridge-bin", type=Path, required=True)
    p_collect.add_argument("--host-bin", type=Path, default=None)
    p_collect.add_argument("--os", dest="platform", choices=ALLOWED_OS, required=True)
    p_collect.add_argument("--arch", choices=ALLOWED_ARCH, required=True)
    p_collect.add_argument("--version", required=True)
    p_collect.add_argument("--out-dir", type=Path, required=True)
    p_collect.add_argument("--icon-path", type=Path, default=None)

    args = parser.parse_args(argv)
    if args.cmd == "stage-sidecar":
        dest = stage_sidecar(
            version=args.version,
            triple=args.triple,
            bridge_bin=args.bridge_bin,
            host_bin=args.host_bin,
            tauri_dir=args.tauri_dir,
            config_out=args.config_out,
        )
        print(f"Staged sidecar at {dest} and overlay config at {args.config_out}")
        return 0

    if args.cmd == "collect-bundles":
        items = collect_bundles(
            bundle_dir=args.bundle_dir,
            binary_dir=args.binary_dir,
            bridge_bin=args.bridge_bin,
            host_bin=args.host_bin,
            platform=args.platform,
            arch=args.arch,
            version=args.version,
            out_dir=args.out_dir,
            icon_path=args.icon_path,
        )
        print(f"Collected {len(items)} desktop bundle artifacts in {args.out_dir}")
        return 0

    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
