import type { HubStatusMsg } from './wsClient';

export type OfflineBannerMode = 'none' | 'starting' | 'offline';

export const SILENT_RECONNECT_BANNER_GRACE_MS = 2500;

export function resolveOfflineBannerMode(args: {
  bridgeError: string;
  isClientOfflineForRemote: boolean;
  activeHostId: string;
  hubStatus: HubStatusMsg;
  startingLocalHost: boolean;
  silentReconnectTimedOut: boolean;
}): OfflineBannerMode {
  const {
    bridgeError,
    isClientOfflineForRemote,
    activeHostId,
    hubStatus,
    startingLocalHost,
    silentReconnectTimedOut,
  } = args;
  if (isClientOfflineForRemote || Boolean(bridgeError)) {
    return 'offline';
  }
  if (hubStatus.connected) {
    return 'none';
  }
  if (activeHostId === 'local' && (hubStatus.local_host_starting || startingLocalHost)) {
    return 'starting';
  }
  if (Boolean(hubStatus.local_host_error) || Boolean(hubStatus.error) || !hubStatus.reconnecting) {
    return 'offline';
  }
  return silentReconnectTimedOut ? 'offline' : 'none';
}
