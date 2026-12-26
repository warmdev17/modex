import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { LocalHostPairCard } from '../components/LocalHostPairCard';
import { HostDiagnosticsTab } from '../components/settings/HostDiagnosticsTab';
import { useHostDiagnostics } from '../components/settings/useHostDiagnostics';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import type { ModexWSClient } from '../lib/wsClient';

function HostDiagHarness({ client }: { client: ModexWSClient }) {
  const t = stringsFor('en');
  const st = settingsStringsFor('en');
  const diag = useHostDiagnostics({
    open: true,
    active: true,
    activeHostId: 'local',
    client,
    onToast: vi.fn(),
  });
  return <HostDiagnosticsTab t={t} st={st} client={client} activeHostId="local" diag={diag} />;
}

describe('Local host controls and QR pairing UI', () => {
  it('displays local host PID, toggles logs viewer, and confirms stop/restart', async () => {
    const mockClient = {
      call: vi.fn().mockResolvedValue({
        total_bytes: 1024,
        attachments: { count: 0, bytes: 0 },
        checkpoints: { checkpoint_count: 0, bytes: 0 },
        opencode_bytes: 0,
      }),
      getLocalHostStatus: vi.fn().mockResolvedValue({
        available: true,
        binary_kind: 'bundled',
        running: true,
        pid: 9876,
        workspace: '/home/dev/modex',
        starting: false,
      }),
      getLocalHostLogs: vi.fn().mockResolvedValue({
        lines: ['supervisor ready', 'listening ok'],
        source: 'local-host.log',
      }),
      stopLocalHost: vi.fn().mockResolvedValue({
        stopped: true,
        status: { available: true, running: false, starting: false },
      }),
      restartLocalHost: vi.fn().mockResolvedValue({
        restarted: true,
        status: { available: true, running: false, starting: true },
      }),
    } as unknown as ModexWSClient;

    render(<HostDiagHarness client={mockClient} />);

    await waitFor(() => {
      expect(screen.getByText(/PID 9876/)).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Logs' }));
    await waitFor(() => {
      expect(screen.getByText(/supervisor ready/)).toBeTruthy();
    });

    // Stop opens confirmation dialog before invoking RPC.
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    expect(mockClient.stopLocalHost).not.toHaveBeenCalled();
    const confirmBtns = screen.getAllByRole('button', { name: 'Stop' });
    fireEvent.click(confirmBtns[confirmBtns.length - 1]!);
    await waitFor(() => {
      expect(mockClient.stopLocalHost).toHaveBeenCalledTimes(1);
    });
  });

  it('starts phone pairing QR rendered safely as SVG data URI img and transitions to paired', async () => {
    const t = stringsFor('en');
  const st = settingsStringsFor('en');
    const getPhonePairStatus = vi
      .fn()
      .mockResolvedValueOnce({ status: 'idle' })
      .mockResolvedValue({
        status: 'paired',
        result: { device_name: 'Pixel 9', key_fingerprint: 'SHA256:abc123' },
      });
    const mockClient = {
      getPhonePairStatus,
      startPhonePair: vi.fn().mockResolvedValue({
        status: 'waiting',
        mode: 'key_exchange',
        uri: 'modex://pair/v1?h=10.0.0.2',
        qr_svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><path d="M0 0h1v1h-1z"/></svg>',
        expires_at: new Date(Date.now() + 180_000).toISOString(),
        payload: { host: '10.0.0.2', ssh_port: 22, ssh_user: 'dev', ssh_pin: 'SHA256:pin' },
      }),
      cancelPhonePair: vi.fn().mockResolvedValue({ status: 'cancelled' }),
    } as unknown as ModexWSClient;

    render(<LocalHostPairCard t={t} st={st} client={mockClient} onToast={vi.fn()} />);

    fireEvent.click(screen.getByRole('button', { name: 'Generate QR' }));
    const img = await screen.findByAltText('Modex pairing QR code');
    expect(img.getAttribute('src')?.startsWith('data:image/svg+xml;charset=utf-8,')).toBe(true);

    // Wait for status poll transition to paired.
    await waitFor(
      () => {
        expect(screen.getByText('Phone paired successfully')).toBeTruthy();
        expect(screen.getByText(/Pixel 9/)).toBeTruthy();
      },
      { timeout: 3000 },
    );
  });
});
