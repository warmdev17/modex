import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { CloudAccountSection } from '../components/CloudAccountSection';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import type { CloudStatusResponse, HostProfile } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');
const st = settingsStringsFor('en');

function makeMockClient(overrides: Partial<Record<keyof ModexWSClient, unknown>> = {}): ModexWSClient {
  return {
    getCloudStatus: vi.fn().mockResolvedValue({
      signed_in: false,
      default_server_url: 'https://relay.modex.io.vn',
      hosts: [],
      providers: {
        password: false,
        password_registration: false,
        google: false,
        github: true,
        registration_open: true,
      },
      local_relay: { linked: false },
    } satisfies CloudStatusResponse),
    getCloudLoginStatus: vi.fn().mockResolvedValue({ status: 'idle' }),
    getCloudHostLinkStatus: vi.fn().mockResolvedValue({ status: 'idle', local_relay: { linked: false } }),
    startCloudLogin: vi.fn().mockResolvedValue({
      status: 'pending',
      server_url: 'https://relay.modex.io.vn',
      user_code: 'ABCD-EFGH',
      verification_url: 'https://relay.modex.io.vn/auth/device?code=ABCD-EFGH',
      expires_in: 600,
      browser_opened: true,
    }),
    cancelCloudLogin: vi.fn().mockResolvedValue({ status: 'cancelled' }),
    loginCloudPassword: vi.fn(),
    logoutCloud: vi.fn().mockResolvedValue({ ok: true, active_host_id: 'local' }),
    connectCloudHost: vi.fn().mockResolvedValue({
      ok: true,
      host_id: 'cloud_h1',
      host_name: 'Studio PC',
      host_transport: 'relay',
    }),
    testCloudHost: vi.fn().mockResolvedValue({
      ok: true,
      transport: 'relay',
      latency_ms: 42,
      remote_version: '0.1.0-dev.106',
    }),
    unlinkCloudHost: vi.fn().mockResolvedValue({ ok: true, active_host_id: 'local', hosts: [] }),
    startCloudHostLink: vi.fn().mockResolvedValue({
      status: 'approved',
      auto_approved: true,
      local_relay: {
        linked: true,
        host_id: 'h_local',
        host_name: 'Arch Box',
      },
    }),
    cancelCloudHostLink: vi.fn().mockResolvedValue({ status: 'cancelled' }),
    ...overrides,
  } as unknown as ModexWSClient;
}

describe('CloudAccountSection', () => {
  it('starts browser login, hides password form when disabled, displays code, and cancels cleanly', async () => {
    const client = makeMockClient();
    const onToast = vi.fn();

    render(
      <CloudAccountSection
        t={t}
        st={st}
        client={client}
        hosts={[]}
        activeHostId="local"
        switchingHost={false}
        onToast={onToast}
      />,
    );

    const signInBtn = await screen.findByRole('button', { name: st.cloudSignInBrowser });
    expect(screen.queryByText(st.cloudUsePasswordToggle)).toBeNull();

    fireEvent.click(signInBtn);
    await waitFor(() => {
      expect(screen.getByText('ABCD-EFGH')).toBeTruthy();
      expect(screen.getByText(st.cloudWaitingApproval)).toBeTruthy();
    });
    expect(client.startCloudLogin).toHaveBeenCalledWith({ server_url: 'https://relay.modex.io.vn' });

    fireEvent.click(screen.getByRole('button', { name: t.cancel }));
    await waitFor(() => {
      expect(client.cancelCloudLogin).toHaveBeenCalled();
      expect(screen.queryByText('ABCD-EFGH')).toBeNull();
    });
  });

  it('shows password login form only when relay enables password auth', async () => {
    const signedInResp: CloudStatusResponse = {
      signed_in: true,
      default_server_url: 'https://relay.example.com',
      server_url: 'https://relay.example.com',
      account: {
        owner_id: 'o1',
        email: 'dev@example.com',
        display_name: 'Dev User',
        hosts_count: 0,
        ssh_keys_count: 1,
      },
      device_key_fingerprint: 'SHA256:' + 'A'.repeat(43),
      hosts: [],
      local_relay: { linked: false },
    };
    const client = makeMockClient({
      getCloudStatus: vi.fn().mockResolvedValue({
        signed_in: false,
        default_server_url: 'https://relay.example.com',
        hosts: [],
        providers: {
          password: true,
          password_registration: true,
          google: false,
          github: false,
          registration_open: true,
        },
        local_relay: { linked: false },
      } satisfies CloudStatusResponse),
      loginCloudPassword: vi.fn().mockResolvedValue(signedInResp),
    });

    render(
      <CloudAccountSection
        t={t}
        st={st}
        client={client}
        hosts={[]}
        activeHostId="local"
        switchingHost={false}
        onToast={vi.fn()}
      />,
    );

    const toggle = await screen.findByRole('button', { name: st.cloudUsePasswordToggle });
    fireEvent.click(toggle);
    fireEvent.change(screen.getByLabelText(st.cloudEmailPlaceholder), { target: { value: 'dev@example.com' } });
    fireEvent.change(screen.getByLabelText(st.cloudPasswordPlaceholder), { target: { value: 'secret1234' } });
    fireEvent.click(screen.getByRole('button', { name: st.cloudSignInPassword }));

    await waitFor(() => {
      expect(client.loginCloudPassword).toHaveBeenCalledWith({
        server_url: 'https://relay.example.com',
        email: 'dev@example.com',
        password: 'secret1234',
      });
      expect(screen.getByText('Dev User')).toBeTruthy();
    });
  });

  it('renders signed-in Cloud hosts, connects, tests, links this computer, unlinks, and signs out with confirmation', async () => {
    const signedInStatus: CloudStatusResponse = {
      signed_in: true,
      default_server_url: 'https://relay.modex.io.vn',
      server_url: 'https://relay.modex.io.vn',
      account: {
        owner_id: 'o1',
        email: 'bradar@example.com',
        display_name: 'Bradar',
        hosts_count: 1,
        ssh_keys_count: 1,
      },
      device_key_id: 'k1',
      device_key_fingerprint: 'SHA256:' + 'B'.repeat(43),
      hosts: [
        {
          host_id: 'h1',
          name: 'Studio PC',
          online: true,
          ssh_user: 'warmdev',
          ssh_host_pin: 'SHA256:' + 'C'.repeat(43),
          home_pop: 'pop-vn-1',
        },
      ],
      local_relay: { linked: false },
    };
    const hosts: HostProfile[] = [];
    const onCloudHostConnected = vi.fn();
    const onCloudStateChanged = vi.fn();
    const onSubDialogChange = vi.fn();
    const client = makeMockClient({
      getCloudStatus: vi.fn().mockResolvedValue(signedInStatus),
    });

    render(
      <CloudAccountSection
        t={t}
        st={st}
        client={client}
        hosts={hosts}
        activeHostId="local"
        switchingHost={false}
        onCloudHostConnected={onCloudHostConnected}
        onCloudStateChanged={onCloudStateChanged}
        onSubDialogChange={onSubDialogChange}
        onToast={vi.fn()}
      />,
    );

    await screen.findByText('Studio PC');
    fireEvent.click(screen.getByRole('button', { name: `${t.testHost} Studio PC` }));
    await waitFor(() => expect(screen.getByText(/42 ms/)).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: t.connectHost }));
    await waitFor(() => {
      expect(client.connectCloudHost).toHaveBeenCalledWith('h1');
      expect(onCloudHostConnected).toHaveBeenCalledWith({
        ok: true,
        host_id: 'cloud_h1',
        host_name: 'Studio PC',
        host_transport: 'relay',
      });
    });

    fireEvent.click(screen.getByRole('button', { name: st.cloudLinkThisComputer }));
    await waitFor(() => expect(client.startCloudHostLink).toHaveBeenCalled());

    fireEvent.click(screen.getByRole('button', { name: `${st.cloudUnlinkHost} Studio PC` }));
    expect(onSubDialogChange).toHaveBeenCalledWith(true);
    fireEvent.click(screen.getByRole('button', { name: st.cloudUnlinkHost }));
    await waitFor(() => expect(client.unlinkCloudHost).toHaveBeenCalledWith('h1'));

    fireEvent.click(screen.getByRole('button', { name: st.cloudSignOut }));
    const confirmBtns = screen.getAllByRole('button', { name: st.cloudSignOut });
    fireEvent.click(confirmBtns[confirmBtns.length - 1]);
    await waitFor(() => {
      expect(client.logoutCloud).toHaveBeenCalled();
      expect(onCloudStateChanged).toHaveBeenCalledWith('local');
    });
  });
});
