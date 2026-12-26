#!/usr/bin/env python3
"""Unit tests for scripts/tauri_webdriver.py (no display or WebKitWebDriver required)."""

import base64
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import tauri_webdriver as tw  # noqa: E402


class TauriWebDriverTests(unittest.TestCase):
    def test_build_capabilities_payload(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "modex-desktop"
            app.write_bytes(b"bin")
            payload = tw.build_capabilities_payload(app, args=["--test"])
            always = payload["capabilities"]["alwaysMatch"]
            self.assertEqual(always["browserName"], "wry")
            self.assertEqual(always["tauri:options"]["application"], str(app.resolve()))
            self.assertEqual(always["tauri:options"]["args"], ["--test"])

    def test_session_url_normalization(self) -> None:
        self.assertEqual(
            tw.session_url("http://127.0.0.1:4444/", "abc-123", "/screenshot"),
            "http://127.0.0.1:4444/session/abc-123/screenshot",
        )
        self.assertEqual(
            tw.session_url("http://127.0.0.1:4444", "abc-123"),
            "http://127.0.0.1:4444/session/abc-123",
        )

    def test_webkit_install_hints_by_distro(self) -> None:
        arch_hint = tw.webkit_webdriver_install_hint({"ID": "arch"})
        self.assertIn("webkitgtk-6.0", arch_hint)
        self.assertIn("webkit2gtk-4.1", arch_hint)

        deb_hint = tw.webkit_webdriver_install_hint({"ID": "ubuntu", "ID_LIKE": "debian"})
        self.assertIn("webkit2gtk-driver", deb_hint)

        fed_hint = tw.webkit_webdriver_install_hint({"ID": "fedora"})
        self.assertIn("webkit2gtk4.1-devel", fed_hint)

    def test_decode_screenshot_base64(self) -> None:
        png_magic = b"\x89PNG\r\n\x1a\n"
        encoded = base64.b64encode(png_magic).decode("ascii")
        self.assertEqual(tw.decode_screenshot_base64(encoded), png_magic)
        with self.assertRaises(ValueError):
            tw.decode_screenshot_base64("   ")

    def test_check_environment_missing_drivers_reports_hints(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "modex-desktop"
            app.write_bytes(b"bin")
            with mock.patch("tauri_webdriver.shutil.which", return_value=None), mock.patch(
                "tauri_webdriver.read_os_release", return_value={"ID": "arch"}
            ):
                status = tw.check_environment(str(app))
            self.assertFalse(status["ok"])
            self.assertIsNone(status["tauri_driver"])
            self.assertIsNone(status["webkit_webdriver"])
            self.assertEqual(status["app_binary"], str(app.resolve()))
            joined = "\n".join(status["hints"])
            self.assertIn("cargo install tauri-driver", joined)
            self.assertIn("webkitgtk-6.0", joined)


if __name__ == "__main__":
    unittest.main()
