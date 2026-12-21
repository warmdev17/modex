"""Unit tests for Web UI staging, Tauri sidecar/bundle collection, and desktop package checks."""
from __future__ import annotations

import json
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock

import prepare_tauri_release as ptr
import stage_webui_assets as swa
import verify_desktop_packages as vdp


class DesktopPackagingTests(unittest.TestCase):
    def test_stage_webui_assets_copies_cleanly_clears_stale_and_rejects_symlinks(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            src = root / "desktop-dist"
            (src / "assets").mkdir(parents=True)
            (src / "index.html").write_text('<!doctype html><div id="root"></div>', encoding="utf-8")
            (src / "assets" / "app.js").write_text("console.log(1)", encoding="utf-8")

            dest = root / "embed" / "dist"
            (dest / "stale").mkdir(parents=True)
            (dest / "stale" / "old.js").write_text("old", encoding="utf-8")

            count = swa.stage_assets(src, dest)
            self.assertEqual(count, 2)
            self.assertFalse((dest / "stale").exists())
            self.assertTrue((dest / "index.html").is_file())
            self.assertTrue((dest / "assets" / "app.js").is_file())

            # Missing index.html fails.
            bad_src = root / "bad-dist"
            (bad_src / "assets").mkdir(parents=True)
            with self.assertRaises(ValueError):
                swa.stage_assets(bad_src, dest)

            # Symlink inside source fails.
            sym_src = root / "sym-dist"
            (sym_src / "assets").mkdir(parents=True)
            (sym_src / "index.html").write_text("<div>ok</div>", encoding="utf-8")
            os.symlink("/etc/passwd", sym_src / "assets" / "leak.txt")
            with self.assertRaises(ValueError):
                swa.stage_assets(sym_src, dest)

            # Non-"dist" destination and symlinked destination fail safely.
            with self.assertRaises(ValueError):
                swa.stage_assets(src, root / "other-dir")
            sym_dest = root / "sym-wrap" / "dist"
            sym_dest.parent.mkdir(parents=True)
            os.symlink(str(root), sym_dest)
            with self.assertRaises(ValueError):
                swa.stage_assets(src, sym_dest)

    def test_stage_sidecar_and_validation(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tauri_dir = root / "src-tauri"
            tauri_dir.mkdir()
            bridge = root / "modex-bridge"
            bridge.write_bytes(b"ELF-bridge")
            host = root / "modex-desktop-host"
            host.write_bytes(b"ELF-host")
            cfg_out = root / "overlay.json"

            staged = ptr.stage_sidecar(
                version="v0.1.0-dev.99",
                triple="x86_64-unknown-linux-gnu",
                bridge_bin=bridge,
                host_bin=host,
                tauri_dir=tauri_dir,
                config_out=cfg_out,
            )
            self.assertEqual(staged.name, "modex-bridge-x86_64-unknown-linux-gnu")
            self.assertEqual(staged.read_bytes(), b"ELF-bridge")
            staged_host = tauri_dir / "binaries" / "modex-desktop-host-x86_64-unknown-linux-gnu"
            self.assertEqual(staged_host.read_bytes(), b"ELF-host")
            cfg = json.loads(cfg_out.read_text(encoding="utf-8"))
            self.assertEqual(cfg["version"], "0.1.0-dev.99")
            self.assertEqual(cfg["bundle"]["externalBin"], ["binaries/modex-bridge", "binaries/modex-desktop-host"])

            win_staged = ptr.stage_sidecar(
                version="0.1.0",
                triple="x86_64-pc-windows-msvc",
                bridge_bin=bridge,
                host_bin=host,
                tauri_dir=tauri_dir,
                config_out=root / "win.json",
            )
            self.assertEqual(win_staged.name, "modex-bridge-x86_64-pc-windows-msvc.exe")
            self.assertTrue((tauri_dir / "binaries" / "modex-desktop-host-x86_64-pc-windows-msvc.exe").is_file())

            with self.assertRaises(ValueError):
                ptr.stage_sidecar(
                    version="not-a-semver",
                    triple="x86_64-unknown-linux-gnu",
                    bridge_bin=bridge,
                    tauri_dir=tauri_dir,
                    config_out=cfg_out,
                )
            with self.assertRaises(ValueError):
                ptr.stage_sidecar(
                    version="0.1.0",
                    triple="../evil",
                    bridge_bin=bridge,
                    tauri_dir=tauri_dir,
                    config_out=cfg_out,
                )

    def test_collect_and_verify_linux_macos_windows_bundles(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            # Linux bundles
            lin_bundle = root / "lin-bundle"
            (lin_bundle / "deb").mkdir(parents=True)
            (lin_bundle / "rpm").mkdir(parents=True)
            (lin_bundle / "deb" / "Modex Desktop_0.1.0-dev.99_amd64.deb").write_bytes(b"deb")
            (lin_bundle / "rpm" / "Modex Desktop-0.1.0-1.x86_64.rpm").write_bytes(b"rpm")
            bin_dir = root / "lin-rel"
            bin_dir.mkdir()
            (bin_dir / "modex-desktop").write_bytes(b"desktop-elf")
            bridge = root / "modex-bridge-lin"
            bridge.write_bytes(b"bridge-elf")
            host_lin = root / "modex-desktop-host-lin"
            host_lin.write_bytes(b"host-elf")
            icon = root / "icon.png"
            icon.write_bytes(b"png")
            lin_out = root / "out-linux"

            ptr.collect_bundles(
                bundle_dir=lin_bundle,
                binary_dir=bin_dir,
                bridge_bin=bridge,
                host_bin=host_lin,
                platform="linux",
                arch="amd64",
                version="0.1.0-dev.99",
                out_dir=lin_out,
                icon_path=icon,
            )

            tar_path = lin_out / "modex-desktop_0.1.0-dev.99_linux_amd64.tar.gz"
            self.assertTrue(tar_path.is_file())
            with tarfile.open(tar_path, "r:gz") as tar:
                self.assertEqual(
                    set(tar.getnames()),
                    {"modex-desktop", "modex-bridge", "modex-desktop-host", "modex-desktop.desktop", "modex-desktop.png"},
                )

            def fake_subproc_ok(cmd, text=True):
                if cmd[:2] == ["dpkg-deb", "-f"]:
                    return "modex-desktop\n"
                if cmd[:2] == ["dpkg-deb", "-c"]:
                    return "-rwxr-xr-x ./usr/bin/modex-desktop\n-rwxr-xr-x ./usr/bin/modex-bridge\n-rwxr-xr-x ./usr/bin/modex-desktop-host\n"
                if cmd[0] == "bsdtar":
                    return "usr/bin/modex-desktop\nusr/bin/modex-bridge\nusr/bin/modex-desktop-host\n"
                raise AssertionError(f"unexpected cmd: {cmd}")

            with mock.patch("verify_desktop_packages.subprocess.check_output", side_effect=fake_subproc_ok):
                vdp.verify(lin_out, platform="linux", arch="amd64", version="0.1.0-dev.99", min_bytes=1)

            def fake_subproc_missing_host(cmd, text=True):
                if cmd[:2] == ["dpkg-deb", "-c"]:
                    return "-rwxr-xr-x ./usr/bin/modex-desktop\n-rwxr-xr-x ./usr/bin/modex-bridge\n"
                return fake_subproc_ok(cmd, text=text)

            with mock.patch("verify_desktop_packages.subprocess.check_output", side_effect=fake_subproc_missing_host):
                with self.assertRaises(ValueError):
                    vdp.verify(lin_out, platform="linux", arch="amd64", version="0.1.0-dev.99", min_bytes=1)

            # Collision with CLI /usr/bin/modex fails verification cleanly.
            def fake_subproc_collide(cmd, text=True):
                if cmd[:2] == ["dpkg-deb", "-f"]:
                    return "modex\n"
                return fake_subproc_ok(cmd, text=text)

            with mock.patch("verify_desktop_packages.subprocess.check_output", side_effect=fake_subproc_collide):
                with self.assertRaises(ValueError):
                    vdp.verify(lin_out, platform="linux", arch="amd64", version="0.1.0-dev.99", min_bytes=1)

            def fake_subproc_bin_collide(cmd, text=True):
                if cmd[:2] == ["dpkg-deb", "-c"]:
                    return "-rwxr-xr-x ./usr/bin/modex-desktop\n-rwxr-xr-x ./usr/bin/modex\n"
                return fake_subproc_ok(cmd, text=text)

            with mock.patch("verify_desktop_packages.subprocess.check_output", side_effect=fake_subproc_bin_collide):
                with self.assertRaises(ValueError):
                    vdp.verify(lin_out, platform="linux", arch="amd64", version="0.1.0-dev.99", min_bytes=1)

            # macOS DMG
            mac_bundle = root / "mac-bundle"
            (mac_bundle / "dmg").mkdir(parents=True)
            (mac_bundle / "dmg" / "Modex Desktop_0.1.0_aarch64.dmg").write_bytes(b"dmgdata")
            mac_out = root / "out-mac"
            ptr.collect_bundles(
                bundle_dir=mac_bundle,
                binary_dir=bin_dir,
                bridge_bin=bridge,
                platform="darwin",
                arch="arm64",
                version="0.1.0",
                out_dir=mac_out,
            )
            vdp.verify(mac_out, platform="darwin", arch="arm64", version="0.1.0", min_bytes=1)

            # Windows NSIS setup.exe
            win_bundle = root / "win-bundle"
            (win_bundle / "nsis").mkdir(parents=True)
            (win_bundle / "nsis" / "Modex Desktop_0.1.0_x64-setup.exe").write_bytes(b"MZ" + b"\x00" * 64)
            win_out = root / "out-win"
            ptr.collect_bundles(
                bundle_dir=win_bundle,
                binary_dir=bin_dir,
                bridge_bin=bridge,
                platform="windows",
                arch="amd64",
                version="0.1.0",
                out_dir=win_out,
            )
            vdp.verify(win_out, platform="windows", arch="amd64", version="0.1.0", min_bytes=1)

            # Non-MZ Windows installer fails.
            (win_out / "modex-desktop_0.1.0_windows_amd64-setup.exe").write_bytes(b"NOTMZ")
            with self.assertRaises(ValueError):
                vdp.verify(win_out, platform="windows", arch="amd64", version="0.1.0", min_bytes=1)


if __name__ == "__main__":
    unittest.main()
