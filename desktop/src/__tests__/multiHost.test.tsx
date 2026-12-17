import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { HostsSection } from '../components/HostsSection';
import { SettingsModal } from '../components/SettingsModal';
import { TopBar } from '../components/TopBar';
import { stringsFor } from '../i18n/strings';
import type { HostProfile, HostSaveInput } from '../lib/types';

const t = stringsFor('en');

const SAMPLE_HOSTS: HostProfile[] = [
  {
    id: 'local',
    local: true,
    name: 'This computer',
    mode: 'local',
    platform: 'linux/amd64',
    key_source: 'none',
    has_key: false,
    has_relay_token: false,
  },
  {
    id: 'host_remote_1',
    name: 'Workstation',
    mode: 'auto',
    platform: 'posix',
    host: '100.80.1.5',
    port: 2222,
    user: 'warmdev',
    host_fingerprint: 'SHA256:' + 'A'.repeat(43),
    identity_path: '~/.ssh/id_ed25519',
    key_source: 'file',
    has_key: true,
    relay_url: 'https://relay.modex.io.vn',
    relay_host_id: 'h-work-1',
    has_relay_token: true,
  },
];

describe('Multi-Host TopBar Switcher, HostsSection, and SettingsModal', () => {
  it('shows remote host identity badge in TopBar, switches hosts, and closes on modex:close-popovers', () => {
    const onSelectHost = vi.fn();
    const onManageHosts = vi.fn();

    render(
      <TopBar
        t={t}
        sidebarOpen={false}
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        detail="vibe"
        onChangeDetail={vi.fn()}
        activeThreadId=""
        sessionTitle=""
        activeAgent=""
        workspacePath=""
        usage={null}
        onRefreshUsage={vi.fn()}
        hubStatus={{ connected: true }}
        hosts={SAMPLE_HOSTS}
        activeHostId="host_remote_1"
        activeHostName="Workstation"
        activeHostTransport="relay"
        onSelectHost={onSelectHost}
        onManageHosts={onManageHosts}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );

    const trigger = screen.getByRole('button', { name: t.hostsTab });
    expect(trigger.className).toContain('remote');
    expect(trigger.textContent).toContain('Workstation');
    expect(trigger.textContent).toContain('Relay');

    fireEvent.click(trigger);
    expect(screen.getByRole('menu', { name: t.hostsTab })).toBeTruthy();

    fireEvent.click(screen.getByRole('menuitemradio', { name: /This computer/i }));
    expect(onSelectHost).toHaveBeenCalledWith('local');

    fireEvent.click(trigger);
    fireEvent(window, new Event('modex:close-popovers'));
    expect(screen.queryByRole('menu', { name: t.hostsTab })).toBeNull();

    fireEvent.click(trigger);
    fireEvent.click(screen.getByRole('menuitem', { name: t.manageHosts }));
    expect(onManageHosts).toHaveBeenCalledTimes(1);
  });

  it('renders HostsSection skeleton when loading, runs Test, imports modex://pair URI, discovers Cloud Relay hosts, and confirms Delete', async () => {
    const skelView = render(
      <HostsSection
        t={t}
        hosts={[]}
        activeHostId="local"
        loading={true}
        switchingHost={false}
        onConnectHost={vi.fn(async () => undefined)}
        onSaveHost={vi.fn(async (x) => ({
          id: 'new',
          name: x.name,
          mode: x.mode,
          platform: x.platform,
          key_source: 'file',
          has_key: true,
          has_relay_token: false,
        }))}
        onDeleteHost={vi.fn(async () => ({ ok: true, active_host_id: 'local' }))}
        onTestHost={vi.fn(async () => ({ ok: true, latency_ms: 0 }))}
        onParsePairUri={vi.fn()}
        onDiscoverRelayHosts={vi.fn(async () => [])}
        onToast={vi.fn()}
      />,
    );
    expect(skelView.getByLabelText('Loading hosts')).toBeTruthy();
    skelView.unmount();

    const onSaveHost = vi.fn(async (x: HostSaveInput): Promise<HostProfile> => ({
      id: 'host_saved_2',
      name: x.name,
      mode: x.mode,
      platform: x.platform,
      host: x.host,
      port: x.port,
      user: x.user,
      host_fingerprint: x.host_fingerprint,
      key_source: 'file',
      has_key: true,
      has_relay_token: Boolean(x.relay_token),
    }));
    const onDeleteHost = vi.fn(async () => ({ ok: true, active_host_id: 'local' }));
    const onTestHost = vi.fn(async () => ({
      ok: true,
      transport: 'direct',
      latency_ms: 14,
      remote_version: 'modex-host 0.1.0-dev.98',
    }));
    const onParsePairUri = vi.fn(async () => ({
      name: 'StudioBox',
      host: '100.77.2.9',
      port: 2222,
      user: 'dev',
      host_fingerprint: 'SHA256:' + 'B'.repeat(43),
      platform: 'posix' as const,
    }));
    const onDiscoverRelayHosts = vi.fn(async () => [
      {
        host_id: 'cloud-win-1',
        name: 'WinBox',
        kind: 'windows',
        online: true,
        ssh_user: 'hieu',
        ssh_host_pin: 'SHA256:' + 'C'.repeat(43),
      },
    ]);

    render(
      <HostsSection
        t={t}
        hosts={SAMPLE_HOSTS}
        activeHostId="local"
        loading={false}
        switchingHost={false}
        onConnectHost={vi.fn(async () => undefined)}
        onSaveHost={onSaveHost}
        onDeleteHost={onDeleteHost}
        onTestHost={onTestHost}
        onParsePairUri={onParsePairUri}
        onDiscoverRelayHosts={onDiscoverRelayHosts}
        onToast={vi.fn()}
      />,
    );

    // Run Test on saved remote host.
    const testBtns = screen.getAllByRole('button', { name: t.testHost });
    fireEvent.click(testBtns[1]);
    await waitFor(() => expect(onTestHost).toHaveBeenCalledWith('host_remote_1'));
    expect(screen.getByText(/modex-host 0\.1\.0-dev\.98/)).toBeTruthy();

    // Confirmed delete on Workstation.
    fireEvent.click(screen.getByRole('button', { name: 'Delete Workstation' }));
    expect(screen.getByText(/Remove host "Workstation"\?/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.deleteAction }));
    await waitFor(() => expect(onDeleteHost).toHaveBeenCalledWith('host_remote_1'));

    // Add remote host + import modex://pair + Cloud Relay discover + Save.
    fireEvent.click(screen.getByRole('button', { name: t.addHost }));
    fireEvent.change(screen.getByLabelText(t.importPairUri), {
      target: { value: 'modex://pair/v1?h=100.77.2.9&u=dev' },
    });
    fireEvent.click(screen.getByRole('button', { name: t.importPairUri }));
    await waitFor(() => expect(onParsePairUri).toHaveBeenCalledTimes(1));

    // Switch mode to Cloud Relay, discover host, click prefill, and save.
    fireEvent.click(screen.getByRole('button', { name: t.hostModeRelay }));
    const tokenInput = screen.getByPlaceholderText('Bearer token');
    fireEvent.change(tokenInput, { target: { value: 'relay-secret-tok' } });
    fireEvent.click(screen.getByRole('button', { name: t.discoverRelay }));
    await waitFor(() => expect(onDiscoverRelayHosts).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByText('WinBox'));
    fireEvent.click(screen.getByRole('button', { name: t.save }));
    await waitFor(() => expect(onSaveHost).toHaveBeenCalledTimes(1));
    expect(onSaveHost.mock.calls[0][0].relay_host_id).toBe('cloud-win-1');
  });

  it('keeps SettingsModal card height fixed when opening the 4th Hosts tab', () => {
    const view = render(
      <SettingsModal
        t={t}
        open={true}
        initialTab="hosts"
        client={null}
        hosts={SAMPLE_HOSTS}
        activeHostId="local"
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    const card = view.container.querySelector('.mx-modal-card') as HTMLElement | null;
    expect(card?.style.height).toBe('min(680px, 84vh)');
    expect(screen.getByRole('button', { name: t.addHost })).toBeTruthy();
  });
});
