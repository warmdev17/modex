#!/usr/bin/env python3
"""Non-destructive WebKitGTK WebDriver E2E regression suite for Modex Desktop (Tauri)."""

from __future__ import annotations

import argparse
import json
import re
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

    gs = checks.get("global_search")
    if gs:
        if not gs.get("opened") or not gs.get("dialogVisible"):
            failures.append("global_search_dialog_not_rendered")
        if gs.get("overflowX", 0) != 0:
            failures.append(f"global_search_overflow_x: {gs.get('overflowX')}")
        if gs.get("renderedCleanly") is False:
            failures.append("global_search_body_empty")
        gs_errors = gs.get("consoleErrorsDelta") or []
        if gs_errors:
            failures.append(f"global_search_console_errors: {gs_errors[:3]}")
        if gs.get("closedOnEscape") is False:
            failures.append("global_search_did_not_close_on_escape")

    sp = checks.get("split_pane")
    if sp:
        if not sp.get("opened"):
            failures.append("split_pane_not_rendered")
        if sp.get("overflowX", 0) != 0:
            failures.append(f"split_pane_overflow_x: {sp.get('overflowX')}")
        if sp.get("symmetricHeaders") is False:
            failures.append(
                f"split_pane_headers_not_symmetric: primary={sp.get('primaryHeaderHeight')} secondary={sp.get('secondaryHeaderHeight')}"
            )
        if sp.get("closedCleanly") is False:
            failures.append("split_pane_did_not_close")

    ins = checks.get("session_insights")
    if ins and ins.get("status") != "skipped_no_active_thread":
        if not ins.get("inspectorOpened"):
            failures.append("session_insights_inspector_not_opened")
        if not ins.get("present"):
            failures.append("session_insights_card_not_rendered")
        if ins.get("overflowX", 0) != 0:
            failures.append(f"session_insights_overflow_x: {ins.get('overflowX')}")
        if ins.get("cardOverflowX", 0) != 0:
            failures.append(f"session_insights_card_overflow_x: {ins.get('cardOverflowX')}")
        if ins.get("hasContent") is False:
            failures.append("session_insights_empty_card")

    gt = checks.get("git_diff_toggle")
    if gt and not str(gt.get("status", "")).startswith("skipped_"):
        if not gt.get("toggleFound"):
            failures.append("git_diff_toggle_not_rendered")
        if gt.get("splitPressed") is False:
            failures.append("git_diff_split_toggle_failed")
        if gt.get("splitGridVisible") is False:
            failures.append("git_diff_split_grid_not_rendered")
        if gt.get("splitOverflowX", 0) != 0:
            failures.append(f"git_diff_split_overflow_x: {gt.get('splitOverflowX')}")
        if gt.get("unifiedPressed") is False:
            failures.append("git_diff_unified_restore_failed")
        if gt.get("splitGridHiddenAfterRestore") is False:
            failures.append("git_diff_split_grid_remained_after_unified")
        gt_errors = gt.get("consoleErrorsDelta") or []
        if gt_errors:
            failures.append(f"git_diff_console_errors: {gt_errors[:3]}")

    ap = checks.get("appearance_switch")
    if ap:
        if not ap.get("opened") or ap.get("appearanceTabActive") is False:
            failures.append("appearance_tab_not_opened")
        if ap.get("overflowX", 0) != 0:
            failures.append(f"appearance_overflow_x: {ap.get('overflowX')}")
        if ap.get("accentChanged") is False:
            failures.append("appearance_accent_var_did_not_update")
        if ap.get("baseChanged") is False:
            failures.append("appearance_base_var_did_not_update")
        if ap.get("restoredOk") is False:
            failures.append(
                f"appearance_restore_failed: accent={ap.get('restoredAccentVar')}!={ap.get('origAccentVar')} "
                f"base={ap.get('restoredBaseVar')}!={ap.get('origBaseVar')}"
            )

    return failures


def _overflow_x(session: tw.WebDriverSession) -> int:
    return int(
        session.execute_script(
            "return Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);"
        )
        or 0
    )


def _error_count(session: tw.WebDriverSession) -> int:
    return int(session.execute_script("return (window.__e2eErrors || []).length;") or 0)


def _error_slice(session: tw.WebDriverSession, start_idx: int) -> list[str]:
    res = session.execute_script("return (window.__e2eErrors || []).slice(arguments[0]);", [start_idx])
    return list(res) if isinstance(res, list) else []


def _check_appearance_switch(
    session: tw.WebDriverSession,
    out_dir: Path | None,
) -> tuple[dict[str, Any], dict[str, Any]]:
    opened_settings = bool(
        session.execute_script(
            """
            const btn = document.querySelector('button[aria-label*="Cài đặt"], button[aria-label*="Settings"]');
            if (btn) { btn.click(); return true; }
            return false;
            """
        )
    )
    modal_visible = False
    if opened_settings:
        modal_visible = bool(
            wait_for(
                session,
                'return Boolean(document.querySelector(\'.mx-modal-card:not([aria-busy="true"])\'));',
                timeout=12.0,
                interval=0.5,
            )
        )
    settings_overlay: dict[str, Any] = {
        "opened": opened_settings,
        "modalVisible": modal_visible,
        "overflowX": _overflow_x(session),
    }
    if opened_settings and not modal_visible:
        settings_overlay["diag"] = (
            session.execute_script(
                """
                return {
                    busyCount: document.querySelectorAll('.mx-modal-card[aria-busy="true"]').length,
                    modalCount: document.querySelectorAll('.mx-modal-card').length,
                    consoleErrors: (window.__e2eErrors || []).slice(-5),
                };
                """
            )
            or {}
        )
        session.execute_script(
            "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));"
        )
        time.sleep(0.2)
    appearance: dict[str, Any] = {
        "opened": opened_settings and modal_visible,
        "appearanceTabActive": False,
        "origAccentVar": "",
        "origBaseVar": "",
        "switchedAccentVar": "",
        "accentChanged": False,
        "switchedBaseVar": "",
        "baseChanged": False,
        "restoredAccentVar": "",
        "restoredBaseVar": "",
        "restoredOk": False,
        "modalCardBg": "",
        "modalBackdropBg": "",
        "overflowX": settings_overlay["overflowX"],
    }
    if not (opened_settings and modal_visible):
        return settings_overlay, appearance

    try:
        appearance_tab_active = bool(
            session.execute_script(
                """
                const items = Array.from(document.querySelectorAll('.mx-settings-nav-item'));
                const target = items.find((el) => /(Appearance|Giao diện)/i.test((el.textContent || '').trim())) || items[0];
                if (!target) return false;
                if (!target.classList.contains('active')) target.click();
                return true;
                """
            )
        )
        time.sleep(0.2)
        appearance["appearanceTabActive"] = appearance_tab_active
        appearance["overflowX"] = _overflow_x(session)
        settings_overlay["overflowX"] = appearance["overflowX"]

        if out_dir is not None:
            session.screenshot_png(out_dir / "03-settings.png")

        snap = session.execute_script(
            """
            const root = document.documentElement;
            const cs = getComputedStyle(root);
            const card = document.querySelector('.mx-modal-card');
            const backdrop = document.querySelector('.mx-modal-backdrop');
            const content = document.querySelector('.mx-settings-content');
            const accentLabel = content
                ? Array.from(content.querySelectorAll('span')).find((el) => /^(Accent override|Màu nhấn phụ)$/i.test((el.textContent || '').trim()))
                : null;
            const accentWrap = accentLabel ? accentLabel.parentElement : null;
            const accentBtns = accentWrap ? Array.from(accentWrap.querySelectorAll(':scope > div > button.mx-btn')) : [];
            const origAccentBtnIdx = accentBtns.findIndex((b) => b.classList.contains('mx-btn-primary'));
            const hexInput = accentWrap ? accentWrap.querySelector('input[type="text"]') : null;
            const origCustomHex = hexInput ? String(hexInput.value || '').trim() : '';

            const isLight = root.style.colorScheme === 'light';
            const cardContainers = content
                ? Array.from(new Set(Array.from(content.querySelectorAll('.mx-agent-card')).map((el) => el.parentElement).filter(Boolean)))
                : [];
            const gridIdx = isLight ? 1 : 0;
            const activeGrid = cardContainers[gridIdx] || cardContainers[0] || null;
            const themeCards = activeGrid ? Array.from(activeGrid.querySelectorAll('.mx-agent-card')) : [];
            const origThemeCardIdx = themeCards.findIndex((el) => el.classList.contains('selected'));

            return {
                origAccentVar: cs.getPropertyValue('--mx-accent').trim().toLowerCase(),
                origBaseVar: cs.getPropertyValue('--mx-base').trim().toLowerCase(),
                modalCardBg: card ? getComputedStyle(card).backgroundColor : '',
                modalBackdropBg: backdrop ? getComputedStyle(backdrop).backgroundColor : '',
                accentBtnCount: accentBtns.length,
                origAccentBtnIdx,
                origCustomHex,
                gridIdx,
                themeCardCount: themeCards.length,
                origThemeCardIdx,
            };
            """
        ) or {}
        orig_accent = str(snap.get("origAccentVar") or "")
        orig_base = str(snap.get("origBaseVar") or "")
        orig_accent_btn_idx = int(snap.get("origAccentBtnIdx", -1))
        orig_custom_hex = str(snap.get("origCustomHex") or "")
        accent_btn_count = int(snap.get("accentBtnCount", 0))
        grid_idx = int(snap.get("gridIdx", 0))
        theme_card_count = int(snap.get("themeCardCount", 0))
        orig_theme_card_idx = int(snap.get("origThemeCardIdx", -1))

        appearance["origAccentVar"] = orig_accent
        appearance["origBaseVar"] = orig_base
        appearance["modalCardBg"] = str(snap.get("modalCardBg") or "")
        appearance["modalBackdropBg"] = str(snap.get("modalBackdropBg") or "")

        try:
            for idx in range(accent_btn_count):
                if idx == orig_accent_btn_idx:
                    continue
                session.execute_script(
                    """
                    const targetIdx = arguments[0];
                    const content = document.querySelector('.mx-settings-content');
                    const label = content
                        ? Array.from(content.querySelectorAll('span')).find((el) => /^(Accent override|Màu nhấn phụ)$/i.test((el.textContent || '').trim()))
                        : null;
                    const btns = label && label.parentElement
                        ? Array.from(label.parentElement.querySelectorAll(':scope > div > button.mx-btn'))
                        : [];
                    if (btns[targetIdx]) btns[targetIdx].click();
                    """,
                    [idx],
                )
                time.sleep(0.12)
                cur_accent = str(
                    session.execute_script(
                        "return getComputedStyle(document.documentElement).getPropertyValue('--mx-accent').trim().toLowerCase();"
                    )
                    or ""
                )
                appearance["switchedAccentVar"] = cur_accent
                if cur_accent and cur_accent != orig_accent:
                    appearance["accentChanged"] = True
                    break

            tried_themes = 0
            for idx in range(theme_card_count):
                if idx == orig_theme_card_idx:
                    continue
                if tried_themes >= 4:
                    break
                tried_themes += 1
                session.execute_script(
                    """
                    const [gIdx, tIdx] = arguments;
                    const content = document.querySelector('.mx-settings-content');
                    const grids = content
                        ? Array.from(new Set(Array.from(content.querySelectorAll('.mx-agent-card')).map((el) => el.parentElement).filter(Boolean)))
                        : [];
                    const grid = grids[gIdx] || grids[0] || null;
                    const cards = grid ? Array.from(grid.querySelectorAll('.mx-agent-card')) : [];
                    if (cards[tIdx]) cards[tIdx].click();
                    """,
                    [grid_idx, idx],
                )
                time.sleep(0.12)
                cur_base = str(
                    session.execute_script(
                        "return getComputedStyle(document.documentElement).getPropertyValue('--mx-base').trim().toLowerCase();"
                    )
                    or ""
                )
                appearance["switchedBaseVar"] = cur_base
                if cur_base and cur_base != orig_base:
                    appearance["baseChanged"] = True
                    break
        finally:
            session.execute_script(
                """
                const [origAccentIdx, origCustomHex, gIdx, origThemeIdx] = arguments;
                const content = document.querySelector('.mx-settings-content');
                if (content) {
                    const label = Array.from(content.querySelectorAll('span')).find((el) => /^(Accent override|Màu nhấn phụ)$/i.test((el.textContent || '').trim()));
                    const wrap = label ? label.parentElement : null;
                    if (wrap) {
                        if (origAccentIdx >= 0) {
                            const btns = Array.from(wrap.querySelectorAll(':scope > div > button.mx-btn'));
                            if (btns[origAccentIdx]) btns[origAccentIdx].click();
                        } else if (origCustomHex) {
                            const hexInput = wrap.querySelector('input[type="text"]');
                            if (hexInput) {
                                const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set;
                                setter.call(hexInput, origCustomHex);
                                hexInput.dispatchEvent(new Event('input', { bubbles: true }));
                            }
                        }
                    }
                    if (origThemeIdx >= 0) {
                        const grids = Array.from(new Set(Array.from(content.querySelectorAll('.mx-agent-card')).map((el) => el.parentElement).filter(Boolean)));
                        const grid = grids[gIdx] || grids[0] || null;
                        const cards = grid ? Array.from(grid.querySelectorAll('.mx-agent-card')) : [];
                        if (cards[origThemeIdx]) cards[origThemeIdx].click();
                    }
                }
                """,
                [orig_accent_btn_idx, orig_custom_hex, grid_idx, orig_theme_card_idx],
            )
            time.sleep(0.4)
            restored = session.execute_script(
                """
                const cs = getComputedStyle(document.documentElement);
                return {
                    accent: cs.getPropertyValue('--mx-accent').trim().toLowerCase(),
                    base: cs.getPropertyValue('--mx-base').trim().toLowerCase(),
                };
                """
            ) or {}
            restored_accent = str(restored.get("accent") or "")
            restored_base = str(restored.get("base") or "")
            appearance["restoredAccentVar"] = restored_accent
            appearance["restoredBaseVar"] = restored_base
            appearance["restoredOk"] = bool(
                orig_accent and orig_base and restored_accent == orig_accent and restored_base == orig_base
            )
    finally:
        session.execute_script("window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));")
        time.sleep(0.25)

    return settings_overlay, appearance


def _check_global_search(
    session: tw.WebDriverSession,
    out_dir: Path | None,
    opened_active_chat: dict[str, Any] | None,
) -> dict[str, Any]:
    err_start = _error_count(session)
    dialog_query = (
        'document.querySelector(\'[role="dialog"][aria-label="Search across sessions"], '
        '[role="dialog"][aria-label="Tìm kiếm xuyên phiên"]\')'
    )
    trigger: str | None = None
    session.execute_script(
        "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'F', code: 'KeyF', ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true }));"
    )
    dialog_visible = bool(wait_for(session, f"return Boolean({dialog_query});", timeout=1.5, interval=0.1))
    if dialog_visible:
        trigger = "shortcut"
    else:
        clicked = bool(
            session.execute_script(
                """
                const btn = document.querySelector('button[aria-label="Search across sessions"], button[aria-label="Tìm kiếm xuyên phiên"]');
                if (btn) { btn.click(); return true; }
                return false;
                """
            )
        )
        if clicked:
            dialog_visible = bool(wait_for(session, f"return Boolean({dialog_query});", timeout=2.5, interval=0.1))
            if dialog_visible:
                trigger = "button"

    raw_label = str((opened_active_chat or {}).get("label") or "")
    tokens = re.findall(r"[A-Za-z0-9]{2,}", raw_label)
    safe_query = tokens[0] if tokens else "modex"

    result: dict[str, Any] = {
        "opened": dialog_visible,
        "trigger": trigger,
        "dialogVisible": dialog_visible,
        "overflowX": 0,
        "query": safe_query,
        "resultCount": 0,
        "emptyStateVisible": False,
        "renderedCleanly": False,
        "consoleErrorsDelta": [],
        "closedOnEscape": False,
    }
    if not dialog_visible:
        result["consoleErrorsDelta"] = _error_slice(session, err_start)
        return result

    try:
        result["overflowX"] = _overflow_x(session)
        session.execute_script(
            f"""
            const q = arguments[0];
            const dialog = {dialog_query};
            const input = dialog ? dialog.querySelector('input[type="text"], input') : null;
            if (input) {{
                input.focus();
                const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set;
                setter.call(input, q);
                input.dispatchEvent(new Event('input', {{ bubbles: true }}));
            }}
            """,
            [safe_query],
        )
        time.sleep(0.3)
        state = session.execute_script(
            f"""
            const dialog = {dialog_query};
            if (!dialog) return {{ count: 0, emptyVisible: false }};
            const list = dialog.querySelector('[role="listbox"]');
            const count = list ? list.querySelectorAll('[role="option"]').length : 0;
            const listText = list ? (list.textContent || '') : '';
            const emptyVisible = /(No matching sessions or messages|Không tìm thấy phiên hoặc tin nhắn)/i.test(listText);
            return {{ count, emptyVisible }};
            """
        ) or {}
        count = int(state.get("count", 0))
        empty_visible = bool(state.get("emptyVisible"))
        result["resultCount"] = count
        result["emptyStateVisible"] = empty_visible
        result["renderedCleanly"] = count > 0 or empty_visible
        if out_dir is not None:
            session.screenshot_png(out_dir / "04-global-search.png")
    finally:
        session.execute_script(
            f"""
            const dialog = {dialog_query};
            const target = (dialog && dialog.querySelector('input[type="text"], input')) || document.activeElement || window;
            target.dispatchEvent(new KeyboardEvent('keydown', {{ key: 'Escape', code: 'Escape', bubbles: true, cancelable: true }}));
            """
        )
        closed = bool(wait_for(session, f"return !({dialog_query});", timeout=2.0, interval=0.1))
        result["closedOnEscape"] = closed
        if not closed:
            session.execute_script(
                f"""
                const dialog = {dialog_query};
                const closeBtn = dialog ? dialog.querySelector('button[aria-label="Close"], button[aria-label="Đóng"]') : null;
                if (closeBtn) closeBtn.click();
                """
            )
            time.sleep(0.2)

    result["consoleErrorsDelta"] = _error_slice(session, err_start)
    return result


def _check_split_pane(
    session: tw.WebDriverSession,
    out_dir: Path | None,
) -> dict[str, Any]:
    split_was_open = bool(session.execute_script("return Boolean(document.querySelector('.mx-split-pane'));"))
    trigger: str | None = "already_open" if split_was_open else None
    opened = split_was_open
    if not split_was_open:
        session.execute_script(
            "window.dispatchEvent(new KeyboardEvent('keydown', { key: '\\\\', code: 'Backslash', ctrlKey: true, bubbles: true, cancelable: true }));"
        )
        opened = bool(wait_for(session, "return Boolean(document.querySelector('.mx-split-pane'));", timeout=4.0, interval=0.1))
        if opened:
            trigger = "shortcut"
        else:
            btn_state = session.execute_script(
                """
                const btn = document.querySelector('button[aria-label="Split pane"], button[aria-label="Chia khung"]');
                if (!btn) return 'missing';
                if (btn.getAttribute('aria-pressed') === 'true') return 'already_pressed';
                btn.click();
                return 'clicked';
                """
            )
            if btn_state == "already_pressed":
                opened = bool(wait_for(session, "return Boolean(document.querySelector('.mx-split-pane'));", timeout=10.0, interval=0.1))
                if opened:
                    trigger = "shortcut"
            elif btn_state == "clicked":
                opened = bool(wait_for(session, "return Boolean(document.querySelector('.mx-split-pane'));", timeout=8.0, interval=0.1))
                if opened:
                    trigger = "button"

    result: dict[str, Any] = {
        "opened": opened,
        "trigger": trigger,
        "overflowX": 0,
        "primaryHeaderHeight": 0,
        "secondaryHeaderHeight": 0,
        "symmetricHeaders": False,
        "closedCleanly": split_was_open,
    }
    if not opened:
        result["diag"] = session.execute_script(
            """
            const stage = document.querySelector('.mx-split-stage');
            const btn = document.querySelector('button[aria-label="Split pane"], button[aria-label="Chia khung"]');
            const overlays = Array.from(document.querySelectorAll(
                '.mx-modal-backdrop, .mx-menu-popover, .mx-popup-menu, .mx-popover, .mx-cascade-anchor, .mx-lightbox-backdrop, .mx-mermaid-modal-backdrop, .mx-preview-annotate-overlay'
            )).map(el => el.className);
            const fallback = document.querySelector('.mx-split-stage .mx-pane-fallback, .mx-split-splitter');
            const stageChildren = stage
                ? Array.from(stage.children).map(c => ({
                    tag: c.tagName,
                    cls: c.className,
                    ariaBusy: c.getAttribute('aria-busy'),
                    ariaLabel: c.getAttribute('aria-label'),
                }))
                : [];
            return {
                splitStageClass: stage ? stage.className : null,
                btnFound: Boolean(btn),
                btnPressed: btn ? btn.getAttribute('aria-pressed') : null,
                hasSuspenseFallback: Boolean(fallback),
                stageChildren,
                domOverlays: overlays,
                innerWidth: window.innerWidth,
                consoleErrors: (window.__e2eErrors || []).slice(-5),
            };
            """
        ) or {}
        return result

    try:
        time.sleep(0.35)
        metrics = session.execute_script(
            """
            const pHead = document.querySelector('.mx-split-pane-head-primary');
            const sHead = document.querySelector('.mx-split-pane .mx-split-pane-head');
            const pH = pHead ? Math.round(pHead.getBoundingClientRect().height) : 0;
            const sH = sHead ? Math.round(sHead.getBoundingClientRect().height) : 0;
            return {
                overflowX: Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth),
                primaryHeaderHeight: pH,
                secondaryHeaderHeight: sH,
                symmetricHeaders: Boolean(pHead && sHead && pH > 0 && sH > 0 && Math.abs(pH - sH) <= 2),
            };
            """
        ) or {}
        result["overflowX"] = int(metrics.get("overflowX", 0))
        result["primaryHeaderHeight"] = int(metrics.get("primaryHeaderHeight", 0))
        result["secondaryHeaderHeight"] = int(metrics.get("secondaryHeaderHeight", 0))
        result["symmetricHeaders"] = bool(metrics.get("symmetricHeaders"))
        if out_dir is not None:
            session.screenshot_png(out_dir / "05-split-pane.png")
    finally:
        if not split_was_open:
            session.execute_script(
                "window.dispatchEvent(new KeyboardEvent('keydown', { key: '\\\\', code: 'Backslash', ctrlKey: true, bubbles: true, cancelable: true }));"
            )
            closed = bool(wait_for(session, "return !document.querySelector('.mx-split-pane');", timeout=3.0, interval=0.1))
            if not closed:
                session.execute_script(
                    """
                    const btn = document.querySelector('button[aria-label="Split pane"], button[aria-label="Chia khung"]');
                    if (btn && btn.getAttribute('aria-pressed') === 'true') btn.click();
                    """
                )
                closed = bool(wait_for(session, "return !document.querySelector('.mx-split-pane');", timeout=2.5, interval=0.1))
            result["closedCleanly"] = closed

    return result


def _check_inspector_insights_and_git(
    session: tw.WebDriverSession,
    opened_active_chat: dict[str, Any] | None,
) -> tuple[dict[str, Any], dict[str, Any], dict[str, Any]]:
    insp_state = session.execute_script(
        """
        const insp = document.querySelector('.mx-inspector');
        const tabs = Array.from(document.querySelectorAll('.mx-inspector-head [role="tab"]'));
        const activeIdx = tabs.findIndex((el) => el.getAttribute('aria-selected') === 'true');
        return { open: Boolean(insp), activeIdx };
        """
    ) or {}
    inspector_was_open = bool(insp_state.get("open"))
    orig_tab_idx = int(insp_state.get("activeIdx", -1))

    inspector_opened = inspector_was_open
    if not inspector_was_open:
        clicked = bool(
            session.execute_script(
                """
                const btn = document.querySelector('button[aria-label^="Inspector"], button[aria-label^="Bảng điều khiển"]');
                if (btn) { btn.click(); return true; }
                return false;
                """
            )
        )
        if clicked:
            inspector_opened = bool(
                wait_for(
                    session,
                    """return Boolean(document.querySelector('.mx-inspector-head [role="tab"]'));""",
                    timeout=5.0,
                    interval=0.1,
                )
            )
            time.sleep(0.25)
    else:
        wait_for(
            session,
            """return Boolean(document.querySelector('.mx-inspector-head [role="tab"]'));""",
            timeout=3.0,
            interval=0.1,
        )

    inspector_overlay = {"overflowX": _overflow_x(session)}
    if not opened_active_chat:
        insights: dict[str, Any] = {"status": "skipped_no_active_thread"}
        git_toggle: dict[str, Any] = {"status": "skipped_no_active_thread"}
    elif not inspector_opened:
        insights = {
            "status": "ran",
            "inspectorOpened": False,
            "tabClicked": False,
            "present": False,
            "overflowX": inspector_overlay["overflowX"],
            "cardOverflowX": 0,
            "hasContent": False,
            "isEmptyState": False,
        }
        git_toggle = {"status": "skipped_inspector_not_opened"}
    else:
        try:
            tab_clicked = bool(
                session.execute_script(
                    """
                    const tabs = Array.from(document.querySelectorAll('.mx-inspector-head [role="tab"]'));
                    const target = tabs.find((el) => /(Session|Phiên)/i.test((el.getAttribute('aria-label') || '').trim())) || tabs[0];
                    if (!target) return false;
                    target.click();
                    return true;
                    """
                )
            )
            card_sel = (
                '.mx-insights-card, '
                '.mx-card[aria-label="Session insights"], '
                '.mx-card[aria-label="Phân tích phiên"]'
            )
            card_present = bool(wait_for(session, f"return Boolean(document.querySelector('{card_sel}'));", timeout=2.5, interval=0.1))
            card_info = session.execute_script(
                f"""
                const card = document.querySelector('{card_sel}');
                const docOverflow = Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);
                if (!card) return {{ present: false, docOverflow, cardOverflow: 0, text: '' }};
                return {{
                    present: true,
                    docOverflow,
                    cardOverflow: Math.max(0, card.scrollWidth - card.clientWidth),
                    text: (card.innerText || card.textContent || '').replace(/\\s+/g, ' ').trim(),
                }};
                """
            ) or {}
            card_text = str(card_info.get("text") or "")
            insights = {
                "status": "ran",
                "inspectorOpened": True,
                "tabClicked": tab_clicked,
                "present": card_present,
                "overflowX": int(card_info.get("docOverflow", 0)),
                "cardOverflowX": int(card_info.get("cardOverflow", 0)),
                "hasContent": bool(card_text),
                "isEmptyState": bool(re.search(r"(No turn metrics|Chưa có dữ liệu)", card_text, re.I)),
            }

            err_start = _error_count(session)
            git_tab_clicked = bool(
                session.execute_script(
                    """
                    const tabs = Array.from(document.querySelectorAll('.mx-inspector-head [role="tab"]'));
                    const target = tabs.find((el) => /^Git$/i.test((el.getAttribute('aria-label') || '').trim())) || tabs[2];
                    if (!target) return false;
                    target.click();
                    return true;
                    """
                )
            )
            if not git_tab_clicked:
                git_toggle = {"status": "skipped_git_tab_missing"}
            else:
                wait_for(
                    session,
                    """
                    const loading = Boolean(document.querySelector('[aria-busy="true"][aria-label="Loading git status"]'));
                    const hasCard = Boolean(document.querySelector('.mx-inspector-body .mx-card'));
                    return !loading && hasCard;
                    """,
                    timeout=8.0,
                    interval=0.2,
                )
                git_state = session.execute_script(
                    """
                    const body = document.querySelector('.mx-inspector-body');
                    const text = body ? (body.innerText || body.textContent || '') : '';
                    const isNotRepo = /(not a git repository|không phải.*git)/i.test(text);
                    const isClean = /(Working tree clean|Working tree sạch bóng)/i.test(text);
                    const opBtns = body ? Array.from(body.querySelectorAll('button[aria-label^="Stage "], button[aria-label^="Unstage "]')) : [];
                    let clickedFile = null;
                    for (const op of opBtns) {
                        const row = op.parentElement;
                        if (!row) continue;
                        const fileBtn = row.querySelector('button.mx-btn-sm[title]');
                        if (fileBtn && !fileBtn.getAttribute('aria-label')) {
                            clickedFile = fileBtn.getAttribute('title') || '';
                            fileBtn.click();
                            break;
                        }
                    }
                    return { isNotRepo, isClean, clickedFile };
                    """
                ) or {}
                if git_state.get("isNotRepo"):
                    git_toggle = {"status": "skipped_not_git_repo"}
                elif git_state.get("clickedFile") is None:
                    git_toggle = {
                        "status": "skipped_clean_tree" if git_state.get("isClean") else "skipped_no_modified_files"
                    }
                else:
                    toggle_sel = '[role="group"][aria-label="Diff view mode"], [role="group"][aria-label="Chế độ xem diff"]'
                    toggle_found = bool(
                        wait_for(session, f"return Boolean(document.querySelector('{toggle_sel}'));", timeout=6.0, interval=0.15)
                    )
                    git_toggle = {
                        "status": "ran",
                        "filePath": str(git_state.get("clickedFile") or ""),
                        "toggleFound": toggle_found,
                        "splitPressed": False,
                        "splitGridVisible": False,
                        "splitOverflowX": 0,
                        "unifiedPressed": False,
                        "splitGridHiddenAfterRestore": False,
                        "consoleErrorsDelta": [],
                    }
                    if toggle_found:
                        try:
                            split_clicked = bool(
                                session.execute_script(
                                    f"""
                                    const grp = document.querySelector('{toggle_sel}');
                                    const btn = grp ? Array.from(grp.querySelectorAll('button')).find((b) => /(Split|Song song)/i.test((b.textContent || '').trim())) : null;
                                    if (btn) {{ btn.click(); return true; }}
                                    return false;
                                    """
                                )
                            )
                            split_grid = bool(
                                wait_for(
                                    session,
                                    'return Boolean(document.querySelector(\'[data-testid="mx-diff-split-grid"]\'));',
                                    timeout=2.0,
                                    interval=0.1,
                                )
                            )
                            split_pressed = bool(
                                split_clicked
                                and session.execute_script(
                                    f"""
                                    const grp = document.querySelector('{toggle_sel}');
                                    const btn = grp ? Array.from(grp.querySelectorAll('button')).find((b) => /(Split|Song song)/i.test((b.textContent || '').trim())) : null;
                                    return btn ? btn.getAttribute('aria-pressed') === 'true' : false;
                                    """
                                )
                            )
                            git_toggle["splitPressed"] = split_pressed
                            git_toggle["splitGridVisible"] = split_grid
                            git_toggle["splitOverflowX"] = _overflow_x(session)
                        finally:
                            unified_clicked = bool(
                                session.execute_script(
                                    f"""
                                    const grp = document.querySelector('{toggle_sel}');
                                    const btn = grp ? Array.from(grp.querySelectorAll('button')).find((b) => /(Unified|Gộp)/i.test((b.textContent || '').trim())) : null;
                                    if (btn) {{ btn.click(); return true; }}
                                    return false;
                                    """
                                )
                            )
                            hidden = bool(
                                wait_for(
                                    session,
                                    'return !document.querySelector(\'[data-testid="mx-diff-split-grid"]\');',
                                    timeout=1.5,
                                    interval=0.1,
                                )
                            )
                            unified_pressed = bool(
                                unified_clicked
                                and session.execute_script(
                                    f"""
                                    const grp = document.querySelector('{toggle_sel}');
                                    const btn = grp ? Array.from(grp.querySelectorAll('button')).find((b) => /(Unified|Gộp)/i.test((b.textContent || '').trim())) : null;
                                    return btn ? btn.getAttribute('aria-pressed') === 'true' : false;
                                    """
                                )
                            )
                            git_toggle["unifiedPressed"] = unified_pressed
                            git_toggle["splitGridHiddenAfterRestore"] = hidden
                    git_toggle["consoleErrorsDelta"] = _error_slice(session, err_start)
        finally:
            if inspector_was_open:
                if orig_tab_idx >= 0:
                    session.execute_script(
                        """
                        const idx = arguments[0];
                        const tabs = Array.from(document.querySelectorAll('.mx-inspector-head [role="tab"]'));
                        if (tabs[idx]) tabs[idx].click();
                        """,
                        [orig_tab_idx],
                    )
            else:
                session.execute_script(
                    """
                    const insp = document.querySelector('.mx-inspector');
                    if (insp) {
                        const btn = document.querySelector('button[aria-label^="Inspector"], button[aria-label^="Bảng điều khiển"]');
                        if (btn) btn.click();
                    }
                    """
                )
            time.sleep(0.2)

    return inspector_overlay, insights, git_toggle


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
    split_initially_open = False
    inspector_initially_open = False
    inspector_initial_tab = -1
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
        init_ui = session.execute_script(
            """
            const tabs = Array.from(document.querySelectorAll('.mx-inspector-head [role="tab"]'));
            return {
                sidebarOpen: Boolean(document.querySelector('.mx-sidebar')),
                splitOpen: Boolean(document.querySelector('.mx-split-pane')),
                inspectorOpen: Boolean(document.querySelector('.mx-inspector')),
                inspectorTab: tabs.findIndex((el) => el.getAttribute('aria-selected') === 'true'),
            };
            """
        ) or {}
        sidebar_was_closed = not bool(init_ui.get("sidebarOpen"))
        split_initially_open = bool(init_ui.get("splitOpen"))
        inspector_initially_open = bool(init_ui.get("inspectorOpen"))
        inspector_initial_tab = int(init_ui.get("inspectorTab", -1))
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

        # Overlay checks: Transcript search (Ctrl+F), Settings → Appearance + live switch/restore
        overlays: dict[str, Any] = {}
        session.execute_script(
            "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'f', code: 'KeyF', ctrlKey: true, bubbles: true, cancelable: true }));"
        )
        time.sleep(0.35)
        overlays["search"] = {"overflowX": _overflow_x(session)}
        session.execute_script("window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));")
        time.sleep(0.2)

        overlays["settings"], report["checks"]["appearance_switch"] = _check_appearance_switch(session, out_dir)

        # v0.1.0-dev.124 checks: Global Search, Split-Pane, Inspector Insights, Git Unified/Split toggle
        report["checks"]["global_search"] = _check_global_search(session, out_dir, opened)
        report["checks"]["split_pane"] = _check_split_pane(session, out_dir)
        overlays["inspector"], report["checks"]["session_insights"], report["checks"]["git_diff_toggle"] = (
            _check_inspector_insights_and_git(session, opened)
        )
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
                session.execute_script(
                    """
                    const gs = document.querySelector('[role="dialog"][aria-label="Search across sessions"], [role="dialog"][aria-label="Tìm kiếm xuyên phiên"]');
                    if (gs) {
                        const closeBtn = gs.querySelector('button[aria-label="Close"], button[aria-label="Đóng"]');
                        if (closeBtn) closeBtn.click();
                    }
                    """
                )
                if not split_initially_open:
                    session.execute_script(
                        """
                        if (document.querySelector('.mx-split-pane')) {
                            const btn = document.querySelector('button[aria-label="Split pane"], button[aria-label="Chia khung"]');
                            if (btn) btn.click();
                        }
                        """
                    )
                if inspector_initially_open:
                    session.execute_script(
                        """
                        const idx = arguments[0];
                        if (!document.querySelector('.mx-inspector')) {
                            const btn = document.querySelector('button[aria-label^="Inspector"], button[aria-label^="Bảng điều khiển"]');
                            if (btn) btn.click();
                        }
                        if (idx >= 0) {
                            const tabs = Array.from(document.querySelectorAll('.mx-inspector-head [role="tab"]'));
                            if (tabs[idx]) tabs[idx].click();
                        }
                        """,
                        [inspector_initial_tab],
                    )
                else:
                    session.execute_script(
                        """
                        if (document.querySelector('.mx-inspector')) {
                            const btn = document.querySelector('button[aria-label^="Inspector"], button[aria-label^="Bảng điều khiển"]');
                            if (btn) btn.click();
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
