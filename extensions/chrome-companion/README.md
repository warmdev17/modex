# Modex Browser Companion (Chrome / Chromium / Brave)

Zero-build Manifest V3 extension that links your real browser tabs to `modex-host` over local **Native Messaging** (no exposed TCP debug port) so Modex agents can target tabs tagged with **`@tab:<slug>`** and stream the active tab straight into **Computer View**.

## Install (3 steps)

1. Register the Native Messaging host on your computer:
   ```bash
   modex browser install-extension
   ```
2. Open `chrome://extensions` (or `brave://extensions` / `chromium://extensions`), toggle **Developer mode** ON, and click **Load unpacked**.
3. Select this folder: `extensions/chrome-companion/`.

The extension uses a deterministic public key in `manifest.json` so its unpacked ID is always **`hcigamnkpkhfdhjkeneogiapeobdceip`** — matching `modex browser install-extension` automatically.

## Security & Zero-Trust Controls

- **No open port:** communicates strictly through Chrome Native Messaging -> `modex __browser-bridge` -> mode-`0600` local socket `<stateDir>/browser-bridge.sock`.
- **Per-tab isolation:** only tabs you share (or explicitly tag with `@tab:` when **Auto-attach** is enabled) are ever attached with `chrome.debugger`.
- **Instant Panic Stop:** clicking **Detach all (Panic Stop)** in the extension popup or triggering Panic Stop on Android/Desktop immediately detaches every debugger target.
- **No private keys committed:** `manifest.json` contains only the public RSA-2048 key required for stable extension identity.
