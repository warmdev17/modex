#!/usr/bin/env python3
"""Non-destructive WebKitGTK WebDriver E2E regression suite for Modex Desktop (Tauri)."""

from __future__ import annotations

import argparse
import json
import sys
import time
from pathlib import Path
from typing import Any

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))
import tauri_webdriver as tw  # noqa: E402

QUEUE_FULL_PATTERNS = ("queue is full", "hàng đợi đã đầy")


def evaluate_e2e_report(report: dict[str, Any]) -> list[str]:
    """Validate a collected E2E report dict and return concrete failure messages."""
    failures: list[str] = []
    checks = report.get("checks") or {}
    if report.get("errors"):
        for err in report["errors"]:
            failures.append(f"runner_error: {err}")

    audit = checks.get("audit") or {}
    if audit.get("docOverflowX", 0) != 0:
        failures.append(f"layout_overflow_x: {audit.get('docOverflowX')}")
    if audit.get("missingAriaIconBtns", 0) != 0:
        failures.append(f"missing_aria_icon_btns: {audit.get('missingAriaIconBtns')}")
    console_errors = audit.get("consoleErrors") or []
    if console_errors:
        failures.append(f"console_errors: {console_errors[:3]}")

    filt = checks.get("sidebar_filtered") or {}
    if checks.get("filter_chip_clicked") and filt.get("projectsVisible", 0) > 0:
        before_projs = (checks.get("sidebar_before_filter") or {}).get("projects", 0)
        if before_projs > 1 and filt["projectsVisible"] >= before_projs:
            failures.append(
                f"sidebar_2level_filter_did_not_collapse: {filt['projectsVisible']} >= {before_projs}"
            )

    queue = checks.get("queue") or {}
    if queue and queue.get("status") != "skipped_no_running_turn":
        strip = queue.get("strip") or {}
        if not strip.get("present"):
            failures.append("queue_strip_not_rendered")
        if strip.get("textareaAfterEnqueue") not in ("", None):
            failures.append(f"queue_textarea_not_cleared: {strip.get('textareaAfterEnqueue')!r}")
        for toast in strip.get("toasts") or []:
            low = str(toast).lower()
            if any(pat in low for pat in QUEUE_FULL_PATTERNS):
                failures.append(f"bogus_queue_full_toast: {toast}")
        reorder = queue.get("reorder") or {}
        if reorder.get("attempted") and not reorder.get("swapped"):
            failures.append(f"queue_reorder_failed: {reorder}")
        edit_clear = queue.get("edit_and_clear") or {}
        if edit_clear.get("edit_clicked") and edit_clear.get("reloaded_text") != "__e2e_queue_probe_2__":
            if edit_clear.get("reloaded_text") not in ("__e2e_queue_probe__", "__e2e_queue_probe_2__"):
                failures.append(f"queue_edit_mismatch: {edit_clear.get('reloaded_text')!r}")
        if edit_clear.get("clear_clicked") and edit_clear.get("strip_after_clear"):
            failures.append("queue_strip_remained_after_clear")

    overlays = checks.get("overlays") or {}
    for name in ("settings", "search", "inspector"):
        entry = overlays.get(name) or {}
        if entry.get("overflowX", 0) != 0:
            failures.append(f"{name}_overflow_x: {entry.get('overflowX')}")
        if name == "settings" and entry.get("opened") and entry.get("modalVisible") is False:
            failures.append("settings_modal_not_rendered")

    return failures


def wait_for(session: tw.WebDriverSession, script: str, timeout: float = 20.0, interval: float = 0.25) -> Any:
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        last = session.execute_script(script)
        if last:
            return last
        time.sleep(interval)
    return last


def run_suite(
    app_path: Path,
    out_dir: Path | None,
    port: int,
    native_port: int,
) -> dict[str, Any]:
    if out_dir is not None:
        out_dir.mkdir(parents=True, exist_ok=True)
    proc = tw.start_tauri_driver(
        port=port,
        native_port=native_port,
        disable_dmabuf=True,
        isolated_dbus=True,
    )
    session: tw.WebDriverSession | None = None
    sidebar_was_closed = False
    report: dict[str, Any] = {"checks": {}, "errors": []}
    try:
        base_url = f"http://127.0.0.1:{port}"
        tw.wait_for_port("127.0.0.1", port, timeout=15.0)
        last_exc: Exception | None = None
        for _ in range(4):
            try:
                session = tw.WebDriverSession.create(base_url, app_path, timeout=25.0)
                break
            except Exception as exc:
                last_exc = exc
                time.sleep(0.6)
        if session is None:
            raise RuntimeError(f"Failed to start WebDriver session: {last_exc}")

        session.execute_script(
            """
            window.__e2eErrors = [];
            const origErr = console.error;
            console.error = function(...a) { window.__e2eErrors.push(a.map(String).join(' ')); origErr.apply(console, a); };
            window.addEventListener('error', (e) => window.__e2eErrors.push(String(e.message || e.error || e)));
            window.addEventListener('unhandledrejection', (e) => window.__e2eErrors.push(String(e.reason || e)));
            return true;
            """
        )

        topbar_ready = wait_for(
            session,
            "return Boolean(document.querySelector('.mx-topbar'));",
            timeout=15.0,
        )
        if not topbar_ready:
            raise RuntimeError("Modex Desktop TopBar did not render within 15s")
        sidebar_was_closed = not bool(
            session.execute_script("return Boolean(document.querySelector('.mx-sidebar'));")
        )
        if sidebar_was_closed:
            session.execute_script(
                "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'b', code: 'KeyB', ctrlKey: true, bubbles: true, cancelable: true }));"
            )
            wait_for(session, "return Boolean(document.querySelector('.mx-sidebar'));", timeout=5.0)

        ready = wait_for(
            session,
            "return document.querySelectorAll('.mx-session-row, .mx-project-row').length > 0;",
            timeout=25.0,
        )
        report["checks"]["hydrated_sessions"] = bool(ready)
        if not ready:
            raise RuntimeError("Modex Desktop did not hydrate sessions within 25s")
        time.sleep(0.8)

        # Open a running session if present, else the first available row.
        opened = session.execute_script(
            """
            const rows = Array.from(document.querySelectorAll('.mx-session-row'));
            const running = rows.find((el) => el.querySelector('.mx-session-running-dot, .mx-session-spinner'));
            const match = running || rows[0];
            if (match) { match.click(); return { label: (match.textContent || '').replace(/\\s+/g, ' ').trim().slice(0, 80), isRunning: Boolean(running) }; }
            return null;
            """
        )
        report["checks"]["opened_active_chat"] = opened
        time.sleep(1.2)

        before_filter = session.execute_script(
            """
            return {
                projects: document.querySelectorAll('.mx-project-row').length,
                sessions: document.querySelectorAll('.mx-session-row').length,
                chips: Array.from(document.querySelectorAll('.mx-sidebar-chip')).map(c => (c.textContent || '').replace(/\\s+/g, ' ').trim()),
            };
            """
        )
        report["checks"]["sidebar_before_filter"] = before_filter

        # 2-level sidebar filter check (Running -> restore All)
        filter_clicked = session.execute_script(
            """
            const chips = Array.from(document.querySelectorAll('.mx-sidebar-chip'));
            const chip = chips.find((b) => /(Đang chạy|Running)/i.test((b.textContent || '').trim()));
            if (chip) { chip.click(); return (chip.textContent || '').replace(/\\s+/g, ' ').trim(); }
            return null;
            """
        )
        report["checks"]["filter_chip_clicked"] = filter_clicked
        time.sleep(0.5)
        if filter_clicked:
            report["checks"]["sidebar_filtered"] = session.execute_script(
                """
                const projs = Array.from(document.querySelectorAll('.mx-project-name')).map(e => (e.textContent || '').trim());
                return {
                    projectsVisible: document.querySelectorAll('.mx-project-row').length,
                    sessionsVisible: document.querySelectorAll('.mx-session-row').length,
                    projectNames: projs,
                };
                """
            )
            if out_dir is not None:
                session.screenshot_png(out_dir / "01-sidebar-2level.png")
            session.execute_script(
                """
                const chips = Array.from(document.querySelectorAll('.mx-sidebar-chip'));
                const allChip = chips.find((b) => /^(Tất cả|All)/i.test((b.textContent || '').trim()));
                if (allChip) allChip.click();
                """
            )
            time.sleep(0.4)

        # MRU Ctrl+Tab quick-switch
        before_mru = session.execute_script(
            "return (document.querySelector('header, .mx-topbar')?.innerText || '').replace(/\\s+/g, ' ').trim().slice(0, 120);"
        )
        second_opened = session.execute_script(
            """
            const items = Array.from(document.querySelectorAll('.mx-session-row'));
            const alt = items.find((el) => !el.classList.contains('active'));
            if (alt) { alt.click(); return (alt.textContent || '').replace(/\\s+/g, ' ').trim().slice(0, 80); }
            return null;
            """
        )
        time.sleep(0.8)
        after_second = session.execute_script(
            "return (document.querySelector('header, .mx-topbar')?.innerText || '').replace(/\\s+/g, ' ').trim().slice(0, 120);"
        )
        session.execute_script(
            "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', code: 'Tab', ctrlKey: true, bubbles: true, cancelable: true }));"
        )
        time.sleep(0.8)
        after_ctrl_tab = session.execute_script(
            "return (document.querySelector('header, .mx-topbar')?.innerText || '').replace(/\\s+/g, ' ').trim().slice(0, 120);"
        )
        report["checks"]["mru"] = {
            "before": before_mru,
            "second_clicked": second_opened,
            "after_second": after_second,
            "after_ctrl_tab": after_ctrl_tab,
        }

        # Non-destructive Follow-up Queue check (strictly only when a Queue button exists — NEVER click Send!)
        type_and_queue = """
            const text = arguments[0];
            const ta = document.querySelector('textarea');
            if (!ta) return { status: 'no_textarea' };
            const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value').set;
            setter.call(ta, text);
            ta.dispatchEvent(new Event('input', { bubbles: true }));
            return { status: 'typed' };
        """
        prev_draft = session.execute_script("return document.querySelector('textarea')?.value ?? '';") or ""
        restore_draft = "" if ("__e2e_queue_probe__" in prev_draft) else prev_draft
        try:
            session.execute_script(type_and_queue, ["__e2e_queue_probe__"])
            time.sleep(0.25)
            q_btn_state = session.execute_script(
                """
                const qBtn = document.querySelector('.mx-composer-outer button[aria-label*="Xếp hàng"], .mx-composer-outer button[aria-label*="Queue after turn"]');
                if (!qBtn) return { found: false };
                const r = qBtn.getBoundingClientRect();
                if (!qBtn.disabled && r.width > 0 && r.height > 0) {
                    qBtn.click();
                    return { found: true, clicked: true };
                }
                return { found: true, clicked: false, disabled: qBtn.disabled };
                """
            )
            if not (q_btn_state and q_btn_state.get("clicked")):
                report["checks"]["queue"] = {"status": "skipped_no_running_turn", "button": q_btn_state}
            else:
                time.sleep(0.35)
                strip_info = session.execute_script(
                    """
                    const strip = document.querySelector('.mx-followup-strip');
                    const ta = document.querySelector('textarea');
                    const toasts = Array.from(document.querySelectorAll('.mx-toast, [role="status"], [role="alert"]')).map(el => (el.innerText || '').replace(/\\s+/g, ' ').trim()).filter(Boolean);
                    return {
                        present: Boolean(strip),
                        text: strip ? (strip.innerText || '').replace(/\\s+/g, ' ').trim() : '',
                        rows: strip ? strip.querySelectorAll('.mx-followup-row').length : 0,
                        textareaAfterEnqueue: ta ? ta.value : null,
                        toasts,
                    };
                    """
                )
                # Enqueue 2nd item and verify Move Up swaps order
                session.execute_script(type_and_queue, ["__e2e_queue_probe_2__"])
                time.sleep(0.25)
                session.execute_script(
                    """
                    const qBtn = document.querySelector('.mx-composer-outer button[aria-label*="Xếp hàng"], .mx-composer-outer button[aria-label*="Queue after turn"]');
                    if (qBtn && !qBtn.disabled) qBtn.click();
                    """
                )
                time.sleep(0.3)
                before_order = session.execute_script(
                    "return Array.from(document.querySelectorAll('.mx-followup-text')).map(e => (e.textContent || '').trim());"
                )
                moved = session.execute_script(
                    """
                    const ups = Array.from(document.querySelectorAll('.mx-followup-strip button[aria-label*="Đẩy lên"], .mx-followup-strip button[aria-label*="Move up"]'));
                    if (ups.length >= 2 && !ups[1].disabled) { ups[1].click(); return true; }
                    return false;
                    """
                )
                time.sleep(0.25)
                after_order = session.execute_script(
                    "return Array.from(document.querySelectorAll('.mx-followup-text')).map(e => (e.textContent || '').trim());"
                )
                if out_dir is not None:
                    session.screenshot_png(out_dir / "02-followup-queue-reorder.png")
                edit_clicked = session.execute_script(
                    """
                    const btn = document.querySelector('.mx-followup-strip button[aria-label*="Sửa"], .mx-followup-strip button[aria-label*="Edit queued prompt"]');
                    if (btn) { btn.click(); return true; }
                    return false;
                    """
                )
                reloaded = wait_for(
                    session,
                    "return (document.querySelector('textarea')?.value || '').trim();",
                    timeout=3.0,
                    interval=0.1,
                ) or ""
                clear_clicked = session.execute_script(
                    """
                    const btns = Array.from(document.querySelectorAll('.mx-followup-strip button'));
                    const clr = btns.find(b => /(Xoá hết|Clear)/i.test((b.textContent || '').trim()));
                    if (clr) { clr.click(); return true; }
                    return false;
                    """
                )
                time.sleep(0.25)
                strip_after_clear = bool(session.execute_script("return Boolean(document.querySelector('.mx-followup-strip'));"))
                report["checks"]["queue"] = {
                    "status": "ran",
                    "strip": strip_info,
                    "reorder": {
                        "attempted": bool(moved),
                        "before": before_order,
                        "after": after_order,
                        "swapped": bool(moved and before_order != after_order and len(after_order) == 2),
                    },
                    "edit_and_clear": {
                        "edit_clicked": bool(edit_clicked),
                        "reloaded_text": reloaded,
                        "clear_clicked": bool(clear_clicked),
                        "strip_after_clear": strip_after_clear,
                    },
                }
        finally:
            # Always restore prior non-probe draft (or clear probe text) and allow debounced persistence to flush.
            session.execute_script(
                """
                const restore = arguments[0];
                const ta = document.querySelector('textarea');
                if (ta) {
                    const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value').set;
                    setter.call(ta, restore);
                    ta.dispatchEvent(new Event('input', { bubbles: true }));
                }
                """,
                [restore_draft],
            )
            time.sleep(0.3)

        # Overlay checks: Transcript search (Ctrl+F), Settings, Inspector
        overlays: dict[str, Any] = {}
        session.execute_script(
            "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'f', code: 'KeyF', ctrlKey: true, bubbles: true, cancelable: true }));"
        )
        time.sleep(0.35)
        overlays["search"] = {
            "overflowX": session.execute_script(
                "return Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);"
            )
        }
        session.execute_script("window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));")
        time.sleep(0.2)

        opened_settings = session.execute_script(
            """
            const btn = document.querySelector('button[aria-label*="Cài đặt"], button[aria-label*="Settings"]');
            if (btn) { btn.click(); return true; }
            return false;
            """
        )
        modal_visible = False
        if opened_settings:
            modal_visible = bool(
                wait_for(
                    session,
                    'return Boolean(document.querySelector(\'.mx-modal-card:not([aria-busy="true"])\'));',
                    timeout=5.0,
                    interval=0.1,
                )
            )
        overlays["settings"] = {
            "opened": bool(opened_settings),
            "modalVisible": modal_visible,
            "overflowX": session.execute_script(
                "return Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);"
            ),
        }
        if out_dir is not None and opened_settings:
            session.screenshot_png(out_dir / "03-settings.png")
        session.execute_script("window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));")
        time.sleep(0.25)

        overlays["inspector"] = {
            "overflowX": session.execute_script(
                "return Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);"
            )
        }
        report["checks"]["overlays"] = overlays

        report["checks"]["audit"] = session.execute_script(
            """
            const docOverflowX = Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);
            const iconBtns = Array.from(document.querySelectorAll('button')).filter(b => {
                const r = b.getBoundingClientRect();
                if (r.width === 0 || r.height === 0) return false;
                return (b.textContent || '').trim() === '' && Boolean(b.querySelector('svg'));
            });
            const missingAria = iconBtns.filter(b => !(b.getAttribute('aria-label') || '').trim() && !(b.getAttribute('title') || '').trim());
            return {
                docOverflowX,
                totalVisibleIconBtns: iconBtns.length,
                missingAriaIconBtns: missingAria.length,
                consoleErrors: window.__e2eErrors || [],
            };
            """
        )
    except Exception as exc:
        report["errors"].append(str(exc))
    finally:
        if session is not None:
            try:
                session.execute_script(
                    """
                    const ta = document.querySelector('textarea');
                    if (ta && ta.value.includes('__e2e_queue_probe')) {
                        const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value').set;
                        setter.call(ta, '');
                        ta.dispatchEvent(new Event('input', { bubbles: true }));
                    }
                    const scrub = (obj) => {
                        if (!obj || typeof obj !== 'object') return false;
                        let changed = false;
                        if (Array.isArray(obj)) {
                            for (let i = 0; i < obj.length; i += 1) {
                                if (typeof obj[i] === 'string' && obj[i].includes('__e2e_queue_probe')) {
                                    obj[i] = '';
                                    changed = true;
                                } else if (scrub(obj[i])) {
                                    changed = true;
                                }
                            }
                        } else {
                            for (const k of Object.keys(obj)) {
                                const v = obj[k];
                                if (typeof v === 'string' && v.includes('__e2e_queue_probe')) {
                                    obj[k] = '';
                                    changed = true;
                                } else if (scrub(v)) {
                                    changed = true;
                                }
                            }
                        }
                        return changed;
                    };
                    for (const k of Object.keys(localStorage)) {
                        const raw = localStorage.getItem(k);
                        if (!raw || !raw.includes('__e2e_queue_probe')) continue;
                        try {
                            const parsed = JSON.parse(raw);
                            if (scrub(parsed)) localStorage.setItem(k, JSON.stringify(parsed));
                        } catch {
                            if (raw.includes('__e2e_queue_probe')) localStorage.removeItem(k);
                        }
                    }
                    """
                )
                if sidebar_was_closed:
                    session.execute_script(
                        "if (document.querySelector('.mx-sidebar')) window.dispatchEvent(new KeyboardEvent('keydown', { key: 'b', code: 'KeyB', ctrlKey: true, bubbles: true, cancelable: true }));"
                    )
                time.sleep(0.25)
            except Exception:
                pass
            session.close()
        tw.terminate_process_group(proc)
    return report


def main() -> int:
    parser = argparse.ArgumentParser(description="Non-destructive Modex Desktop WebKitGTK E2E suite")
    parser.add_argument("--app", help="Path to modex-desktop binary")
    parser.add_argument("--out-dir", help="Optional directory to save verification PNGs")
    parser.add_argument("--port", type=int, default=4464)
    parser.add_argument("--native-port", type=int, default=4465)
    parser.add_argument("--json", action="store_true", help="Print JSON report only")
    args = parser.parse_args()

    app = tw.resolve_app_binary(args.app)
    if app is None:
        print("Could not find modex-desktop binary; pass --app", file=sys.stderr)
        return 2
    out_dir = Path(args.out_dir) if args.out_dir else None
    report = run_suite(app, out_dir, args.port, args.native_port)
    failures = evaluate_e2e_report(report)
    report["failures"] = failures
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 1 if failures else 0


if __name__ == "__main__":
    raise SystemExit(main())
