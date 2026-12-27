import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { HostsSection } from '../components/HostsSection';
import { SettingsModal } from '../components/SettingsModal';
import { TopBar } from '../components/TopBar';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import * as bridgeConfig from '../lib/bridgeConfig';
import { useModexStore } from '../state/useModexStore';
import type { HostProfile, HostSaveInput } from '../lib/types';

const t = stringsFor('en');
const st = settingsStringsFor('en');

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
        st={st}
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
        st={st}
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
    fireEvent.click(screen.getByRole('button', { name: `${t.testHost} Workstation` }));
    await waitFor(() => expect(onTestHost).toHaveBeenCalledWith('host_remote_1'));
    expect(screen.getByText(/modex-host 0\.1\.0-dev\.98/)).toBeTruthy();

    // Confirmed delete on Workstation.
    fireEvent.click(screen.getByRole('button', { name: 'Delete Workstation' }));
    expect(screen.getByText(/Remove host "Workstation"\?/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.deleteAction }));
    await waitFor(() => expect(onDeleteHost).toHaveBeenCalledWith('host_remote_1'));

    // Add remote host + import modex://pair + Cloud Relay discover + Save.
    fireEvent.click(screen.getByRole('button', { name: st.addHost }));
    fireEvent.change(screen.getByLabelText(st.importPairUri), {
      target: { value: 'modex://pair/v1?h=100.77.2.9&u=dev' },
    });
    fireEvent.click(screen.getByRole('button', { name: st.importPairUri }));
    await waitFor(() => expect(onParsePairUri).toHaveBeenCalledTimes(1));

    // Switch mode to Cloud Relay, discover host, click prefill, and save.
    fireEvent.click(screen.getByRole('button', { name: st.hostModeRelay }));
    const tokenInput = screen.getByPlaceholderText('Bearer token');
    fireEvent.change(tokenInput, { target: { value: 'relay-secret-tok' } });
    fireEvent.click(screen.getByRole('button', { name: st.discoverRelay }));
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
    expect(screen.getByRole('button', { name: st.addHost })).toBeTruthy();
  });

  it('handles HostsSection negative flows, delete cancel, and clear_managed_key on path mode', async () => {
    const managedHost: HostProfile = {
      id: 'host_managed_1',
      name: 'ManagedBox',
      mode: 'direct',
      platform: 'posix',
      host: '100.80.1.9',
      port: 22,
      user: 'dev',
      host_fingerprint: 'SHA256:' + 'D'.repeat(43),
      key_source: 'managed',
      has_key: true,
      has_relay_token: false,
    };
    const onSaveHost = vi
      .fn()
      .mockRejectedValueOnce(new Error('save rejected by server'))
      .mockImplementation(async (x: HostSaveInput) => ({
        ...managedHost,
        name: x.name,
        key_source: 'file',
        identity_path: x.identity_path,
      }));
    const onDeleteHost = vi.fn(async () => ({ ok: true, active_host_id: 'local' }));
    const onTestHost = vi.fn(async () => ({
      ok: false,
      latency_ms: 9,
      error: 'SSH host key mismatch',
    }));
    const onParsePairUri = vi.fn(async () => {
      throw new Error('Malformed modex://pair URI');
    });

    render(
      <HostsSection
        t={t}
        st={st}
        hosts={[SAMPLE_HOSTS[0], managedHost]}
        activeHostId="local"
        loading={false}
        switchingHost={false}
        onConnectHost={vi.fn(async () => undefined)}
        onSaveHost={onSaveHost}
        onDeleteHost={onDeleteHost}
        onTestHost={onTestHost}
        onParsePairUri={onParsePairUri}
        onDiscoverRelayHosts={vi.fn(async () => [])}
        onToast={vi.fn()}
      />,
    );

    // Failed Test shows error panel cleanly.
    fireEvent.click(screen.getByRole('button', { name: `${t.testHost} ManagedBox` }));
    await waitFor(() => expect(screen.getByText(/SSH host key mismatch/)).toBeTruthy());

    // Delete Cancel leaves host intact and closes dialog.
    fireEvent.click(screen.getByRole('button', { name: 'Delete ManagedBox' }));
    expect(screen.getByText(/Remove host "ManagedBox"\?/)).toBeTruthy();
    fireEvent.click(screen.getAllByRole('button', { name: t.cancel }).find((b) => b.textContent?.trim() === t.cancel)!);
    expect(onDeleteHost).not.toHaveBeenCalled();

    // Edit managed key -> type text in Paste key -> switch to Key file path -> Save error -> retry Save.
    fireEvent.click(screen.getByRole('button', { name: 'Edit ManagedBox' }));
    fireEvent.change(screen.getByLabelText(st.importPairUri), {
      target: { value: 'modex://pair/bad' },
    });
    fireEvent.click(screen.getByRole('button', { name: st.importPairUri }));
    await waitFor(() => expect(screen.getByText('Malformed modex://pair URI')).toBeTruthy());

    fireEvent.change(screen.getByPlaceholderText(/Managed key saved locally/i), {
      target: { value: 'stale-pem-draft' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Key file path' }));
    fireEvent.change(screen.getByPlaceholderText('~/.ssh/id_ed25519'), {
      target: { value: '~/.ssh/custom_ed25519' },
    });

    fireEvent.click(screen.getByRole('button', { name: t.save }));
    await waitFor(() => expect(screen.getByText('save rejected by server')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: t.save }));
    await waitFor(() => expect(onSaveHost).toHaveBeenCalledTimes(2));
    expect(onSaveHost.mock.calls[1][0].clear_managed_key).toBe(true);
    expect(onSaveHost.mock.calls[1][0].private_key_pem).toBeUndefined();
    expect(onSaveHost.mock.calls[1][0].identity_path).toBe('~/.ssh/custom_ed25519');
  });

  it('resets SettingsModal host storage panel when activeHostId changes', async () => {
    const call = vi.fn(async (method: string) => {
      if (method === 'storage/status') {
        return {
          state_dir: call.mock.calls.length <= 1 ? '/local/state' : '/remote/state',
          total_bytes: call.mock.calls.length <= 1 ? 1024 : 5 * 1024 * 1024,
          opencode_bytes: 0,
          attachments: { bytes: 0, count: 0 },
          checkpoints: { available: false, bytes: 0, checkpoint_count: 0, workspace_count: 0, orphan_repo_count: 0 },
        };
      }
      return {};
    });
    const fakeClient = { call } as never;

    const view = render(
      <SettingsModal
        t={t}
        open={true}
        initialTab="host"
        client={fakeClient}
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

    await waitFor(() => expect(screen.getByText('1.0 KB')).toBeTruthy());

    view.rerender(
      <SettingsModal
        t={t}
        open={true}
        initialTab="host"
        client={fakeClient}
        hosts={SAMPLE_HOSTS}
        activeHostId="host_remote_1"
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

    await waitFor(() => expect(screen.getByText('5.0 MB')).toBeTruthy());
    expect(screen.queryByText('1.0 KB')).toBeNull();
  });

  it('resets useModexStore home selections, sessions, and __home__ draft on host_switched WS frame', async () => {
    const sockets: Array<{
      onopen: (() => void) | null;
      onmessage: ((ev: { data: string }) => void) | null;
      onclose: ((ev: { code?: number }) => void) | null;
      onerror: (() => void) | null;
      readyState: number;
      send: ReturnType<typeof vi.fn>;
      close: ReturnType<typeof vi.fn>;
    }> = [];
    const origWS = globalThis.WebSocket;
    const origFetch = globalThis.fetch;
    const origMatchMedia = window.matchMedia;
    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      writable: true,
      value: vi.fn((query: string) => ({
        matches: query.includes('dark'),
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    });

    class MockWebSocket {
      static OPEN = 1;
      static CONNECTING = 0;
      static CLOSING = 2;
      static CLOSED = 3;
      onopen: (() => void) | null = null;
      onmessage: ((ev: { data: string }) => void) | null = null;
      onclose: ((ev: { code?: number }) => void) | null = null;
      onerror: (() => void) | null = null;
      readyState = 1;
      send = vi.fn((raw: string) => {
        const msg = JSON.parse(raw) as { type: string; id?: number; method?: string };
        if (msg.type === 'auth') {
          queueMicrotask(() => {
            this.onmessage?.({
              data: JSON.stringify({
                type: 'auth_ok',
                connected: true,
                host_id: 'local',
                host_name: 'This computer',
                host_transport: 'local',
                workspace: '/local/ws',
              }),
            });
          });
        } else if (msg.type === 'rpc' && typeof msg.id === 'number') {
          const resultByMethod: Record<string, unknown> = {
            'agents/list': { data: [{ id: 'codex', label: 'Codex', ready: true }] },
            'projects/list': { data: [{ id: 'p1', name: 'ProjLocal', root: '/local/ws' }] },
            'threads/list': { data: [{ id: 'th-local', agent: 'codex', name: 'LocalChat', workspace: '/local/ws', updated_at_ms: 100 }] },
            'models/list': { data: [] },
            'decisions/list': { data: [] },
          };
          queueMicrotask(() => {
            this.onmessage?.({
              data: JSON.stringify({ type: 'rpc_res', id: msg.id, result: resultByMethod[msg.method || ''] ?? {} }),
            });
          });
        }
      });
      close = vi.fn();
      constructor() {
        sockets.push(this);
        queueMicrotask(() => this.onopen?.());
      }
    }

    vi.stubGlobal('WebSocket', MockWebSocket as unknown as typeof WebSocket);
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: string) => {
        if (input.endsWith('/api/hosts')) {
          return new Response(
            JSON.stringify({ active_host_id: 'local', active_host_name: 'This computer', hosts: SAMPLE_HOSTS }),
            { status: 200 },
          );
        }
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }),
    );
    const spyCfg = vi.spyOn(bridgeConfig, 'resolveBridgeConfig').mockResolvedValue({
      url: 'http://127.0.0.1:41999',
      ws_url: 'ws://127.0.0.1:41999/ws',
      token: 'tok-test',
      version: '0.1.0-test',
    });

    try {
      const { result, unmount } = renderHook(() => useModexStore());
      await waitFor(() => expect(result.current.sessions.length).toBe(1));

      act(() => {
        result.current.setHomeModel('gpt-test');
        result.current.setHomeEffort('high');
        result.current.setDraftText('local stale draft');
      });
      expect(result.current.draftText).toBe('local stale draft');

      act(() => {
        sockets[0]?.onmessage?.({
          data: JSON.stringify({
            type: 'host_switched',
            host_id: 'host_remote_1',
            host_name: 'Workstation',
            host_transport: 'relay',
          }),
        });
      });

      expect(result.current.activeHostId).toBe('host_remote_1');
      expect(result.current.activeHostName).toBe('Workstation');
      expect(result.current.activeHostTransport).toBe('relay');
      expect(result.current.sessions).toEqual([]);
      expect(result.current.projects).toEqual([]);
      expect(result.current.homeModel).toBe('');
      expect(result.current.homeEffort).toBe('');
      expect(result.current.draftText).toBe('');
      unmount();
    } finally {
      spyCfg.mockRestore();
      vi.stubGlobal('WebSocket', origWS);
      vi.stubGlobal('fetch', origFetch);
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: origMatchMedia,
      });
    }
  });
});
