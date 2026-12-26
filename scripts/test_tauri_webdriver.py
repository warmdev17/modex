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
        arch_hint = tw.webkit_webdriver_install_hint({"ID": "arch"}, has_brew=True)
        self.assertIn("webkitgtk-6.0", arch_hint)
        self.assertIn("webkit2gtk-4.1", arch_hint)
        self.assertIn("brew install webkitgtk", arch_hint)

        deb_hint = tw.webkit_webdriver_install_hint({"ID": "ubuntu", "ID_LIKE": "debian"}, has_brew=False)
        self.assertIn("webkit2gtk-driver", deb_hint)
        self.assertNotIn("brew install webkitgtk", deb_hint)

        fed_hint = tw.webkit_webdriver_install_hint({"ID": "fedora"}, has_brew=False)
        self.assertIn("webkit2gtk4.1-devel", fed_hint)

    def test_detect_display_env_ignores_aux_sockets_and_respects_existing(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            rt = Path(tmp) / "run"
            x11 = Path(tmp) / "x11"
            rt.mkdir()
            x11.mkdir()
            (rt / "wayland-1.lock").touch()
            (rt / "wayland-1-awww-daemon.sock").touch()
            (rt / "wayland-1").touch()
            (x11 / "X2").touch()
            (x11 / "X0").touch()
            (x11 / "Xfoo").touch()

            detected = tw.detect_display_env({}, runtime_dir=rt, x11_dir=x11)
            self.assertEqual(detected["WAYLAND_DISPLAY"], "wayland-1")
            self.assertEqual(detected["DISPLAY"], ":0")
            self.assertEqual(detected["XDG_RUNTIME_DIR"], str(rt))

            explicit = tw.detect_display_env({"WAYLAND_DISPLAY": "wayland-9"}, runtime_dir=rt, x11_dir=x11)
            self.assertEqual(explicit["WAYLAND_DISPLAY"], "wayland-9")
            self.assertNotIn("DISPLAY", explicit)

    def test_build_driver_command_with_and_without_dbus_isolation(self) -> None:
        self.assertEqual(
            tw.build_driver_command("/bin/tauri-driver", 4444, 4445, isolated_dbus=True, dbus_run_session="/bin/dbus-run-session"),
            ["/bin/dbus-run-session", "--", "/bin/tauri-driver", "--port", "4444", "--native-port", "4445"],
        )
        self.assertEqual(
            tw.build_driver_command("/bin/tauri-driver", 4444, 4445, isolated_dbus=False, dbus_run_session="/bin/dbus-run-session"),
            ["/bin/tauri-driver", "--port", "4444", "--native-port", "4445"],
        )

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

    def test_evaluate_e2e_report_catches_regressions(self) -> None:
        import e2e_desktop

        clean = {
            "checks": {
                "sidebar_before_filter": {"projects": 10},
                "filter_chip_clicked": "Running 1",
                "sidebar_filtered": {"projectsVisible": 1},
                "queue": {
                    "status": "ran",
                    "strip": {
                        "present": True,
                        "textareaAfterEnqueue": "",
                        "toasts": ["Queued after current turn"],
                    },
                    "reorder": {"attempted": True, "swapped": True},
                    "edit_and_clear": {
                        "edit_clicked": True,
                        "reloaded_text": "__e2e_queue_probe_2__",
                        "clear_clicked": True,
                        "strip_after_clear": False,
                    },
                },
                "overlays": {
                    "settings": {"opened": True, "modalVisible": True, "overflowX": 0},
                    "search": {"overflowX": 0},
                    "inspector": {"overflowX": 0},
                },
                "audit": {"docOverflowX": 0, "missingAriaIconBtns": 0, "consoleErrors": []},
            },
            "errors": [],
        }
        self.assertEqual(e2e_desktop.evaluate_e2e_report(clean), [])

        bad = {
            "checks": {
                "sidebar_before_filter": {"projects": 10},
                "filter_chip_clicked": "Running 1",
                "sidebar_filtered": {"projectsVisible": 10},
                "queue": {
                    "status": "ran",
                    "strip": {
                        "present": True,
                        "textareaAfterEnqueue": "stuck",
                        "toasts": ["Hàng đợi đã đầy (tối đa 10 prompt)"],
                    },
                    "reorder": {"attempted": True, "swapped": False},
                    "edit_and_clear": {"clear_clicked": True, "strip_after_clear": True},
                },
                "overlays": {"settings": {"opened": True, "modalVisible": False, "overflowX": 12}},
                "audit": {"docOverflowX": 4, "missingAriaIconBtns": 2, "consoleErrors": ["boom"]},
            },
            "errors": [],
        }
        reasons = "\n".join(e2e_desktop.evaluate_e2e_report(bad))
        for expected in (
            "layout_overflow_x",
            "missing_aria_icon_btns",
            "console_errors",
            "sidebar_2level_filter_did_not_collapse",
            "queue_textarea_not_cleared",
            "bogus_queue_full_toast",
            "queue_reorder_failed",
            "queue_strip_remained_after_clear",
            "settings_overflow_x",
            "settings_modal_not_rendered",
        ):
            self.assertIn(expected, reasons)


if __name__ == "__main__":
    unittest.main()
