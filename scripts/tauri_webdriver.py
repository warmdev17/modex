#!/usr/bin/env python3
"""Zero-dependency W3C WebDriver Classic smoke & inspection helper for Modex Desktop (Tauri)."""

from __future__ import annotations

import argparse
import base64
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import sys
import time
from typing import Any
from urllib import error as urlerror
from urllib import request as urlrequest


DEFAULT_PORT = 4444
DEFAULT_NATIVE_PORT = 4445
WAYLAND_SOCKET_RE = re.compile(r"^wayland-[0-9]+$")
X11_SOCKET_RE = re.compile(r"^X([0-9]+)$")
DEFAULT_APP_CANDIDATES = (
    Path("desktop/src-tauri/target/debug/modex-desktop"),
    Path("desktop/src-tauri/target/release/modex-desktop"),
    Path.home() / ".local" / "bin" / "modex-desktop",
)


def read_os_release() -> dict[str, str]:
    info: dict[str, str] = {}
    os_release = Path("/etc/os-release")
    if not os_release.is_file():
        return info
    try:
        for line in os_release.read_text(encoding="utf-8", errors="ignore").splitlines():
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            k, v = line.split("=", 1)
            info[k.strip()] = v.strip().strip('"').strip("'")
    except OSError:
        return {}
    return info


def webkit_webdriver_install_hint(
    os_info: dict[str, str] | None = None,
    has_brew: bool | None = None,
) -> str:
    info = os_info if os_info is not None else read_os_release()
    brew_available = shutil.which("brew") is not None if has_brew is None else has_brew
    brew_suffix = " (or no-sudo via Linuxbrew: brew install webkitgtk)" if brew_available else ""
    distro_tokens = " ".join([info.get("ID", ""), info.get("ID_LIKE", "")]).lower()
    if "arch" in distro_tokens or "manjaro" in distro_tokens or "endeavouros" in distro_tokens:
        return (
            "Arch Linux strips /usr/bin from webkit2gtk-4.1; install webkitgtk-6.0 for "
            f"/usr/bin/WebKitWebDriver: sudo pacman -S webkitgtk-6.0{brew_suffix}"
        )
    if "debian" in distro_tokens or "ubuntu" in distro_tokens or "pop" in distro_tokens:
        return f"Debian/Ubuntu: sudo apt install webkit2gtk-driver{brew_suffix}"
    if "fedora" in distro_tokens or "rhel" in distro_tokens or "centos" in distro_tokens:
        return f"Fedora: sudo dnf install webkit2gtk4.1-devel{brew_suffix}"
    return (
        "Install your distribution's WebKitWebDriver package "
        "(Arch: sudo pacman -S webkitgtk-6.0; Debian/Ubuntu: sudo apt install webkit2gtk-driver; "
        f"Fedora: sudo dnf install webkit2gtk4.1-devel){brew_suffix}."
    )


def detect_display_env(
    env: dict[str, str],
    runtime_dir: Path | None = None,
    x11_dir: Path = Path("/tmp/.X11-unix"),
) -> dict[str, str]:
    out = dict(env)
    if out.get("WAYLAND_DISPLAY") or out.get("DISPLAY"):
        return out

    rt = runtime_dir
    if rt is None:
        raw_rt = out.get("XDG_RUNTIME_DIR", "").strip()
        rt = Path(raw_rt) if raw_rt else Path(f"/run/user/{os.getuid()}")

    if rt.is_dir():
        try:
            wayland_sockets = sorted(
                entry.name for entry in rt.iterdir() if WAYLAND_SOCKET_RE.match(entry.name)
            )
            if wayland_sockets:
                out.setdefault("XDG_RUNTIME_DIR", str(rt))
                out["WAYLAND_DISPLAY"] = wayland_sockets[0]
        except OSError:
            pass

    if x11_dir.is_dir():
        try:
            x_nums = []
            for entry in x11_dir.iterdir():
                m = X11_SOCKET_RE.match(entry.name)
                if m:
                    x_nums.append(int(m.group(1)))
            if x_nums:
                out["DISPLAY"] = f":{min(x_nums)}"
        except OSError:
            pass

    return out


def build_driver_command(
    tauri_driver: str,
    port: int,
    native_port: int,
    isolated_dbus: bool = True,
    dbus_run_session: str | None = None,
) -> list[str]:
    base = [tauri_driver, "--port", str(port), "--native-port", str(native_port)]
    if isolated_dbus and dbus_run_session:
        return [dbus_run_session, "--", *base]
    return base


def resolve_app_binary(explicit: str | None) -> Path | None:
    if explicit:
        p = Path(explicit).expanduser().resolve()
        return p if p.is_file() else None
    for candidate in DEFAULT_APP_CANDIDATES:
        resolved = candidate.expanduser().resolve()
        if resolved.is_file():
            return resolved
    return None


def build_capabilities_payload(app_path: str | Path, args: list[str] | None = None) -> dict[str, Any]:
    tauri_opts: dict[str, Any] = {"application": str(Path(app_path).expanduser().resolve())}
    if args:
        tauri_opts["args"] = list(args)
    return {
        "capabilities": {
            "alwaysMatch": {
                "browserName": "wry",
                "tauri:options": tauri_opts,
            }
        }
    }


def session_url(base_url: str, session_id: str, suffix: str = "") -> str:
    clean_base = base_url.rstrip("/")
    clean_suffix = "/" + suffix.lstrip("/") if suffix else ""
    return f"{clean_base}/session/{session_id}{clean_suffix}"


def decode_screenshot_base64(payload: str) -> bytes:
    if not isinstance(payload, str) or not payload.strip():
        raise ValueError("empty WebDriver screenshot payload")
    return base64.b64decode(payload.strip(), validate=True)


def check_environment(app_override: str | None = None) -> dict[str, Any]:
    tauri_driver = shutil.which("tauri-driver")
    webkit_driver = shutil.which("WebKitWebDriver")
    app_path = resolve_app_binary(app_override)
    hints: list[str] = []
    if not tauri_driver:
        hints.append("Install tauri-driver via: cargo install tauri-driver --locked")
    if not webkit_driver:
        hints.append(webkit_webdriver_install_hint())
    if not app_path:
        hints.append("Build Modex Desktop first or pass --app /path/to/modex-desktop")
    return {
        "ok": bool(tauri_driver and webkit_driver and app_path),
        "tauri_driver": tauri_driver,
        "webkit_webdriver": webkit_driver,
        "app_binary": str(app_path) if app_path else None,
        "dbus_run_session": shutil.which("dbus-run-session"),
        "hints": hints,
    }


def _http_json(
    method: str,
    url: str,
    body: dict[str, Any] | None = None,
    timeout: float = 15.0,
) -> dict[str, Any]:
    data = json.dumps(body).encode("utf-8") if body is not None else None
    headers = {"Accept": "application/json"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urlrequest.Request(url, data=data, headers=headers, method=method)
    try:
        with urlrequest.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            return json.loads(raw) if raw.strip() else {}
    except urlerror.HTTPError as exc:
        detail = exc.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"WebDriver HTTP {exc.code} on {method} {url}: {detail}") from exc


def wait_for_port(host: str, port: int, timeout: float = 10.0) -> None:
    deadline = time.monotonic() + timeout
    last_err: Exception | None = None
    while time.monotonic() < deadline:
        try:
            with socket.create_connection((host, port), timeout=0.5):
                return
        except OSError as exc:
            last_err = exc
            time.sleep(0.1)
    raise RuntimeError(f"tauri-driver did not listen on {host}:{port} within {timeout:.1f}s: {last_err}")


class WebDriverSession:
    def __init__(self, base_url: str, session_id: str):
        self.base_url = base_url.rstrip("/")
        self.session_id = session_id

    @classmethod
    def create(cls, base_url: str, app_path: Path, args: list[str] | None = None, timeout: float = 20.0) -> "WebDriverSession":
        payload = build_capabilities_payload(app_path, args=args)
        resp = _http_json("POST", f"{base_url.rstrip('/')}/session", body=payload, timeout=timeout)
        value = resp.get("value", resp)
        sid = value.get("sessionId") or resp.get("sessionId")
        if not sid or not isinstance(sid, str):
            raise RuntimeError(f"WebDriver session response missing sessionId: {resp}")
        return cls(base_url, sid)

    def execute_script(self, script: str, args: list[Any] | None = None, timeout: float = 10.0) -> Any:
        resp = _http_json(
            "POST",
            session_url(self.base_url, self.session_id, "execute/sync"),
            body={"script": script, "args": args or []},
            timeout=timeout,
        )
        return resp.get("value")

    def find_element(self, css_selector: str, timeout: float = 10.0) -> str:
        resp = _http_json(
            "POST",
            session_url(self.base_url, self.session_id, "element"),
            body={"using": "css selector", "value": css_selector},
            timeout=timeout,
        )
        val = resp.get("value", {})
        if isinstance(val, dict):
            for key, elem_id in val.items():
                if key.startswith("element-") or key == "ELEMENT":
                    return str(elem_id)
        raise RuntimeError(f"WebDriver find_element({css_selector!r}) returned unexpected payload: {resp}")

    def click(self, css_selector: str, timeout: float = 10.0) -> None:
        elem_id = self.find_element(css_selector, timeout=timeout)
        _http_json(
            "POST",
            session_url(self.base_url, self.session_id, f"element/{elem_id}/click"),
            body={},
            timeout=timeout,
        )

    def screenshot_png(self, out_path: Path, timeout: float = 15.0) -> Path:
        resp = _http_json(
            "GET",
            session_url(self.base_url, self.session_id, "screenshot"),
            timeout=timeout,
        )
        raw = decode_screenshot_base64(resp.get("value", ""))
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_bytes(raw)
        return out_path

    def title(self, timeout: float = 10.0) -> str:
        resp = _http_json("GET", session_url(self.base_url, self.session_id, "title"), timeout=timeout)
        return str(resp.get("value") or "")

    def close(self) -> None:
        try:
            _http_json("DELETE", session_url(self.base_url, self.session_id), timeout=5.0)
        except Exception:
            pass


def start_tauri_driver(
    port: int,
    native_port: int,
    disable_dmabuf: bool = False,
    isolated_dbus: bool | None = None,
) -> subprocess.Popen[str]:
    tauri_driver = shutil.which("tauri-driver")
    if not tauri_driver:
        raise RuntimeError("tauri-driver not found in PATH")
    dbus_bin = shutil.which("dbus-run-session")
    use_isolated = (dbus_bin is not None) if isolated_dbus is None else isolated_dbus
    cmd = build_driver_command(
        tauri_driver,
        port,
        native_port,
        isolated_dbus=use_isolated,
        dbus_run_session=dbus_bin,
    )
    env = detect_display_env(os.environ.copy())
    if disable_dmabuf:
        env["WEBKIT_DISABLE_DMABUF_RENDERER"] = "1"
    return subprocess.Popen(
        cmd,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        start_new_session=True,
    )


def terminate_process_group(proc: subprocess.Popen[str], timeout: float = 5.0) -> str:
    if proc.poll() is None:
        try:
            os.killpg(proc.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            proc.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            proc.wait(timeout=timeout)
    stderr_out = ""
    if proc.stderr is not None:
        try:
            stderr_out = proc.stderr.read()
        except Exception:
            pass
    return stderr_out.strip()


def run_smoke(args: argparse.Namespace) -> int:
    status = check_environment(args.app)
    if not status["ok"]:
        print(json.dumps(status, indent=2), file=sys.stderr)
        return 2

    app_path = Path(status["app_binary"])
    base_url = f"http://127.0.0.1:{args.port}"
    isolated_dbus = None if args.isolated_dbus is None else args.isolated_dbus
    proc = start_tauri_driver(
        args.port,
        args.native_port,
        disable_dmabuf=args.disable_dmabuf,
        isolated_dbus=isolated_dbus,
    )
    session: WebDriverSession | None = None
    failed = False
    try:
        wait_for_port("127.0.0.1", args.port, timeout=min(args.timeout, 10.0))
        session = WebDriverSession.create(base_url, app_path, timeout=args.timeout)
        deadline = time.monotonic() + args.timeout
        root_len = 0
        while time.monotonic() < deadline:
            res = session.execute_script(
                "const r = document.querySelector('#root'); return r ? r.innerHTML.length : 0;"
            )
            root_len = int(res or 0)
            if root_len > 0:
                break
            time.sleep(0.25)
        if root_len <= 0:
            raise RuntimeError("Timed out waiting for #root content to mount inside Tauri WebView")
        title = session.title()
        out_shot: str | None = None
        if args.screenshot:
            out_shot = str(session.screenshot_png(Path(args.screenshot).expanduser().resolve()))
        print(json.dumps({"ok": True, "title": title, "root_html_len": root_len, "screenshot": out_shot}, indent=2))
        return 0
    except Exception:
        failed = True
        raise
    finally:
        if session is not None:
            session.close()
        stderr_tail = terminate_process_group(proc)
        if failed and stderr_tail:
            lines = stderr_tail.splitlines()[-20:]
            print("tauri-driver stderr:\n" + "\n".join(lines), file=sys.stderr)


def run_eval(args: argparse.Namespace) -> int:
    session = WebDriverSession(args.url, args.session_id)
    val = session.execute_script(args.script, timeout=args.timeout)
    print(json.dumps({"value": val}, indent=2))
    return 0


def run_click(args: argparse.Namespace) -> int:
    session = WebDriverSession(args.url, args.session_id)
    session.click(args.selector, timeout=args.timeout)
    print(json.dumps({"ok": True, "clicked": args.selector}, indent=2))
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Modex Desktop Tauri WebDriver Classic harness")
    sub = parser.add_subparsers(dest="command", required=True)

    p_check = sub.add_parser("check", help="Check tauri-driver, WebKitWebDriver, and app binary")
    p_check.add_argument("--app", help="Explicit path to modex-desktop binary")

    p_smoke = sub.add_parser("smoke", help="Launch app under tauri-driver and verify #root mounts")
    p_smoke.add_argument("--app", help="Explicit path to modex-desktop binary")
    p_smoke.add_argument("--port", type=int, default=DEFAULT_PORT)
    p_smoke.add_argument("--native-port", type=int, default=DEFAULT_NATIVE_PORT)
    p_smoke.add_argument("--screenshot", help="Optional PNG output path")
    p_smoke.add_argument("--timeout", type=float, default=20.0)
    p_smoke.add_argument("--disable-dmabuf", action="store_true", help="Set WEBKIT_DISABLE_DMABUF_RENDERER=1")
    dbus_grp = p_smoke.add_mutually_exclusive_group()
    dbus_grp.add_argument("--isolated-dbus", dest="isolated_dbus", action="store_true", default=None, help="Force dbus-run-session isolation")
    dbus_grp.add_argument("--no-isolated-dbus", dest="isolated_dbus", action="store_false", help="Share current session D-Bus")

    p_eval = sub.add_parser("eval", help="Execute JS inside an active WebDriver session")
    p_eval.add_argument("--url", default=f"http://127.0.0.1:{DEFAULT_PORT}")
    p_eval.add_argument("--session-id", required=True)
    p_eval.add_argument("--script", required=True)
    p_eval.add_argument("--timeout", type=float, default=10.0)

    p_click = sub.add_parser("click", help="Click a CSS selector inside an active WebDriver session")
    p_click.add_argument("--url", default=f"http://127.0.0.1:{DEFAULT_PORT}")
    p_click.add_argument("--session-id", required=True)
    p_click.add_argument("--selector", required=True)
    p_click.add_argument("--timeout", type=float, default=10.0)

    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    if args.command == "check":
        status = check_environment(args.app)
        print(json.dumps(status, indent=2))
        return 0 if status["ok"] else 1
    if args.command == "smoke":
        return run_smoke(args)
    if args.command == "eval":
        return run_eval(args)
    if args.command == "click":
        return run_click(args)
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
