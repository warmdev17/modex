import { invoke } from '@tauri-apps/api/core';
import type { BridgeConfig } from './types';

const SESSION_CONFIG_KEY = 'modex_bridge_session_config';

export function isTauriRuntime(): boolean {
  return typeof window !== 'undefined' && Boolean((window as unknown as { __TAURI_INTERNALS__?: unknown }).__TAURI_INTERNALS__);
}

export async function resolveBridgeConfig(): Promise<BridgeConfig> {
  if (isTauriRuntime()) {
    return invoke<BridgeConfig>('get_bridge_config');
  }

  const hash = window.location.hash;
  if (hash && hash.includes('token=')) {
    const params = new URLSearchParams(hash.slice(1));
    const token = params.get('token')?.trim() ?? '';
    if (token) {
      const origin = window.location.origin;
      const wsOrigin = origin.replace(/^http/i, 'ws');
      const cfg: BridgeConfig = {
        url: origin,
        ws_url: `${wsOrigin}/api/ws`,
        token,
      };
      try {
        sessionStorage.setItem(SESSION_CONFIG_KEY, JSON.stringify(cfg));
      } catch {
        // Ignore private browsing storage restriction
      }
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
      return cfg;
    }
  }

  try {
    const saved = sessionStorage.getItem(SESSION_CONFIG_KEY);
    if (saved) {
      const parsed = JSON.parse(saved) as BridgeConfig;
      if (parsed.token && parsed.ws_url) {
        return parsed;
      }
    }
  } catch {
    // Ignore parse error
  }

  const devUrl = (import.meta.env.VITE_MODEX_BRIDGE_URL as string | undefined)?.trim();
  const devToken = (import.meta.env.VITE_MODEX_BRIDGE_TOKEN as string | undefined)?.trim();
  if (devUrl && devToken) {
    return {
      url: devUrl,
      ws_url: `${devUrl.replace(/^http/i, 'ws')}/api/ws`,
      token: devToken,
    };
  }

  throw new Error('Missing Modex UI bridge session token. Open via `modex ui` or launch Modex Desktop.');
}

export async function restartTauriBridge(): Promise<BridgeConfig> {
  return invoke<BridgeConfig>('restart_bridge');
}

export async function focusTauriMainWindow(): Promise<void> {
  if (!isTauriRuntime()) return;
  try {
    await invoke('focus_main_window');
  } catch {
    // Ignore window focus failures on restricted compositors
  }
}
