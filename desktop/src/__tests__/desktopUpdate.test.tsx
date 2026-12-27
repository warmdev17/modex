import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DesktopUpdateCard } from '../components/settings/DesktopUpdateCard';
import { settingsStringsFor } from '../i18n/settingsStrings';
import * as bridgeConfig from '../lib/bridgeConfig';
import * as tauriNative from '../lib/tauriNative';
import type { DesktopUpdateCheck, DesktopUpdateDownloadResult } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('DesktopUpdateCard', () => {
  it('checks updates, switches Linux format, verifies download, and opens/reveals installer in Tauri', async () => {
    const st = settingsStringsFor('en');
    vi.spyOn(bridgeConfig, 'isTauriRuntime').mockReturnValue(true);
    const openSpy = vi.spyOn(tauriNative, 'openDownloadedInstaller').mockResolvedValue(true);
    const toastSpy = vi.fn();

    const debInfo: DesktopUpdateCheck = {
      current_version: 'v0.1.0-dev.113',
      latest_version: 'v0.1.0-dev.114',
      update_available: true,
      is_dev_build: false,
      prerelease: true,
      release_url: 'https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.114',
      published_at: '2026-12-23T14:00:00Z',
      release_notes: 'Desktop updater shipped!',
      asset_name: 'modex-desktop_0.1.0-dev.114_linux_amd64.deb',
      asset_size: 25 * 1024 * 1024,
      platform: 'linux/amd64',
      supported: true,
      available_formats: ['deb', 'rpm', 'tar.gz'],
      selected_format: 'deb',
    };
    const rpmInfo: DesktopUpdateCheck = {
      ...debInfo,
      selected_format: 'rpm',
      asset_name: 'modex-desktop_0.1.0-dev.114_linux_amd64.rpm',
    };
    const downloaded: DesktopUpdateDownloadResult = {
      version: 'v0.1.0-dev.114',
      asset_name: rpmInfo.asset_name!,
      format: 'rpm',
      file_path: '/home/u/.cache/modex/desktop-updates/modex-desktop_0.1.0-dev.114_linux_amd64.rpm',
      sha256: 'deadbeef00112233445566778899aabbccddeeff00112233445566778899aabb',
      size: 25 * 1024 * 1024,
      install_hint: 'Install with rpm',
    };

    const checkDesktopUpdate = vi.fn(async (opts?: { force?: boolean; format?: string }) =>
      opts?.format === 'rpm' ? rpmInfo : debInfo,
    );
    const downloadDesktopUpdate = vi.fn(async () => downloaded);
    const client = { checkDesktopUpdate, downloadDesktopUpdate } as unknown as ModexWSClient;

    render(<DesktopUpdateCard st={st} client={client} onToast={toastSpy} />);

    fireEvent.click(screen.getByRole('button', { name: st.desktopUpdateCheck }));
    await waitFor(() => expect(checkDesktopUpdate).toHaveBeenCalledWith({ force: true, format: undefined }));
    expect(await screen.findByText(/modex-desktop_0\.1\.0-dev\.114_linux_amd64\.deb/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '.rpm' }));
    await waitFor(() => expect(checkDesktopUpdate).toHaveBeenCalledWith({ force: false, format: 'rpm' }));
    expect(await screen.findByText(/modex-desktop_0\.1\.0-dev\.114_linux_amd64\.rpm/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: st.desktopUpdateDownload }));
    await waitFor(() =>
      expect(downloadDesktopUpdate).toHaveBeenCalledWith({ version: 'v0.1.0-dev.114', format: 'rpm' }),
    );
    expect(await screen.findByText(/deadbeef0011/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: st.desktopUpdateOpenInstaller }));
    await waitFor(() => expect(openSpy).toHaveBeenCalledWith(downloaded.file_path, false));

    fireEvent.click(screen.getByRole('button', { name: st.desktopUpdateRevealFolder }));
    await waitFor(() => expect(openSpy).toHaveBeenCalledWith(downloaded.file_path, true));
  });

  it('keeps previous format on failed switch and surfaces plain-string Tauri errors', async () => {
    const st = settingsStringsFor('en');
    vi.spyOn(bridgeConfig, 'isTauriRuntime').mockReturnValue(true);
    vi.spyOn(tauriNative, 'openDownloadedInstaller').mockRejectedValue('refusing to open installer outside cache');
    const toastSpy = vi.fn();

    const debInfo: DesktopUpdateCheck = {
      current_version: 'v0.1.0-dev.113',
      latest_version: 'v0.1.0-dev.114',
      update_available: true,
      is_dev_build: false,
      prerelease: true,
      release_url: 'https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.114',
      asset_name: 'modex-desktop_0.1.0-dev.114_linux_amd64.deb',
      platform: 'linux/amd64',
      supported: true,
      available_formats: ['deb', 'rpm', 'tar.gz'],
      selected_format: 'deb',
    };
    const downloaded: DesktopUpdateDownloadResult = {
      version: 'v0.1.0-dev.114',
      asset_name: debInfo.asset_name!,
      format: 'deb',
      file_path: '/home/u/.cache/modex/desktop-updates/modex-desktop_0.1.0-dev.114_linux_amd64.deb',
      sha256: 'deadbeef00112233445566778899aabbccddeeff00112233445566778899aabb',
      size: 1024,
      install_hint: 'Install with dpkg',
    };

    const checkDesktopUpdate = vi.fn(async (opts?: { force?: boolean; format?: string }) => {
      if (opts?.format === 'rpm') throw new Error('network down');
      return debInfo;
    });
    const downloadDesktopUpdate = vi.fn(async () => downloaded);
    const client = { checkDesktopUpdate, downloadDesktopUpdate } as unknown as ModexWSClient;

    render(<DesktopUpdateCard st={st} client={client} initialInfo={debInfo} onToast={toastSpy} />);

    fireEvent.click(screen.getByRole('button', { name: '.rpm' }));
    await waitFor(() => expect(toastSpy).toHaveBeenCalledWith('network down', true));

    // Download must still request 'deb' because the '.rpm' check failed.
    fireEvent.click(screen.getByRole('button', { name: st.desktopUpdateDownload }));
    await waitFor(() => expect(downloadDesktopUpdate).toHaveBeenCalledWith({ version: 'v0.1.0-dev.114', format: 'deb' }));

    fireEvent.click(await screen.findByRole('button', { name: st.desktopUpdateOpenInstaller }));
    await waitFor(() => expect(toastSpy).toHaveBeenCalledWith('refusing to open installer outside cache', true));
  });
});
