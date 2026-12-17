#!/usr/bin/env python3
"""Validate and stage built frontend Web UI assets for Go embed compilation."""
from __future__ import annotations

import argparse
from pathlib import Path
import shutil
import sys


def stage_assets(source: Path, dest: Path) -> int:
    if source.is_symlink() or not source.is_dir():
        raise ValueError(f"source directory does not exist or is a symlink: {source}")
    index_html = source / "index.html"
    if index_html.is_symlink() or not index_html.is_file() or index_html.stat().st_size == 0:
        raise ValueError(f"source lacks a non-empty regular index.html: {index_html}")
    assets_dir = source / "assets"
    if assets_dir.is_symlink() or not assets_dir.is_dir():
        raise ValueError(f"source lacks an assets/ directory: {assets_dir}")

    dest_abs = dest.resolve(strict=False)
    if len(dest_abs.parts) <= 1 or dest_abs.name != "dist":
        raise ValueError(f"refusing unsafe destination (must end cleanly in .../dist): {dest}")
    if dest.is_symlink():
        raise ValueError(f"destination must not be a symlink: {dest}")

    # Validate zero symlinks inside source before touching dest.
    files_to_copy: list[tuple[Path, Path]] = []
    for root_dir in [source]:
        for entry in root_dir.rglob("*"):
            if entry.is_symlink():
                raise ValueError(f"refusing symlink inside Web UI source assets: {entry}")
            if entry.is_file():
                rel = entry.relative_to(source)
                files_to_copy.append((entry, rel))

    if dest.exists():
        if not dest.is_dir():
            raise ValueError(f"destination exists and is not a directory: {dest}")
        shutil.rmtree(dest)
    dest.mkdir(parents=True, exist_ok=True)

    for src_file, rel in files_to_copy:
        out_file = dest / rel
        out_file.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(src_file, out_file)

    return len(files_to_copy)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Stage built Web UI assets into internal/webui/dist")
    parser.add_argument("--source", type=Path, default=Path("desktop/dist"), help="Built frontend dist directory")
    parser.add_argument("--dest", type=Path, default=Path("internal/webui/dist"), help="Go embed destination directory")
    args = parser.parse_args(argv)
    count = stage_assets(args.source, args.dest)
    print(f"Staged {count} Web UI asset files from {args.source} to {args.dest}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
