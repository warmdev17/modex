# Modex Browser Companion (Chrome / Chromium / Brave)

Zero-build Manifest V3 extension (`v0.2.0`) that links your real browser tabs to `modex-host` over local **Native Messaging** (no exposed TCP debug port) so Modex agents can target tabs tagged with **`@tab:<slug>`**, stream live tabs into **Computer View**, and pick DOM elements directly into chat prompts.

## Install (3 steps)

1. Register the Native Messaging host on your computer:
   ```bash
   modex browser install-extension
   ```
2. Open `chrome://extensions` (or `brave://extensions` / `chromium://extensions`), toggle **Developer mode** ON, and click **Load unpacked**.
3. Select this folder: `extensions/chrome-companion/`.

The extension uses a deterministic public key in `manifest.json` so its unpacked ID is always **`hcigamnkpkhfdhjkeneogiapeobdceip`** — matching `modex browser install-extension` automatically.

## Features (v0.2.0)

- **Zero-Trust Domain Guard:** default fail-closed denylist for banking/vault hosts plus quick **Block / Unblock domain** and custom pattern management right from the popup; auto-detaches when a shared tab navigates onto a blocked domain.
- **Sensitive-Action Auto-Takeover:** overlays an amber **Take Over** frame when the host pauses before password, OTP, payment, or destructive actions.
- **Point-to-Prompt Element Picker:** click **Pick element** in the popup (or **Pick** in Computer View) to hover-highlight any element across Shadow DOM/same-origin iframes and attach its compact CSS selector + cropped thumbnail into the composer.
- **Overlay v4 Hot-Upgrade & Version Handshake:** auto-upgrades open tabs on reload and surfaces an amber banner if the loaded extension version differs from `modex-host`.
- **Sanitized Network Telemetry:** forwards header-free, body-free, query-redacted network metadata for `browser_network`.

## Packaging for Chrome Web Store

Build deterministic release ZIPs (validating the exact 5 permissions, PNG headers, and Extension ID derivation):

```bash
python3 scripts/package_extension.py
```

Outputs under `.modex/dist/chrome-companion/`:
- `modex-browser-companion-v0.2.0-cws.zip` — `"key"` stripped per Chrome Web Store upload requirements.
- `modex-browser-companion-v0.2.0-unpacked.zip` — `"key"` preserved for unpacked sideloading.
- `modex-browser-companion-v0.2.0.sha256` — SHA-256 checksums for both bundles.

## Security & Zero-Trust Boundaries

- **No open port:** communicates strictly through Chrome Native Messaging -> `modex __browser-bridge` -> mode-`0600` local socket `<stateDir>/browser-bridge.sock`.
- **Per-tab isolation:** only tabs you share (or explicitly tag with `@tab:` when **Auto-attach** is enabled) are ever attached with `chrome.debugger`.
- **Token-authenticated bindings & password redaction:** Stop and element-pick bindings verify per-tab session tokens and omit `<input type="password">` values.
- **Instant Panic Stop:** clicking **Detach all (Panic Stop)** in the popup or triggering Panic Stop on Android/Desktop immediately detaches every debugger target.
- **No private keys committed:** `manifest.json` contains only the public RSA-2048 key required for stable extension identity.
