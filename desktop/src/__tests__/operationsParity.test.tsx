import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AccountsSection } from '../components/AccountsSection';
import { GitPanel } from '../components/GitPanel';
import { OrchestratorPanel } from '../components/OrchestratorPanel';
import { SettingsModal } from '../components/SettingsModal';
import { Sidebar } from '../components/Sidebar';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';

function makeMockClient(callImpl: (method: string, params?: Record<string, unknown>, timeoutMs?: number) => Promise<unknown>) {
  const listeners = new Set<(ev: HubEventMsg) => void>();
  return {
    client: {
      call: vi.fn(callImpl),
      onEvent: vi.fn((fn: (ev: HubEventMsg) => void) => {
        listeners.add(fn);
        return () => listeners.delete(fn);
      }),
    } as unknown as ModexWSClient,
    emit: (event: string, params: Record<string, unknown>) => {
      for (const fn of listeners) fn({ seq: 1, event, params });
    },
  };
}

describe('Đợt 2 Host Operations Parity UI Contracts', () => {
  const t = stringsFor('en');
  const st = settingsStringsFor('en');

  it('supports Accounts CRUD, device login + cancel, integration switch, and live updates', async () => {
    const { client, emit } = makeMockClient(async (method) => {
      if (method === 'accounts/list') {
        return {
          data: [
            {
              agent: 'codex',
              label: 'Codex',
              multi_account: true,
              installed: true,
              ready: true,
              auth_status: 'signed_in',
              active_account_id: 'default',
              accounts: [
                { id: 'default', label: 'Host default', active: true, ready: true, removable: false },
                { id: 'work', label: 'Work', active: false, ready: true, removable: true },
              ],
            },
            {
              agent: 'opencode',
              label: 'OpenCode',
              multi_account: true,
              installed: true,
              ready: true,
              auth_status: 'signed_in',
              accounts: [
                { id: 'cred-1', label: 'Anthropic Work', active: false, ready: true, integration: 'anthropic', removable: false },
              ],
            },
          ],
        };
      }
      if (method === 'accounts/login/start') {
        return {
          login_id: 'login-99',
          mode: 'device_code',
          agent: 'codex',
          account_id: 'work',
          verification_url: 'https://auth.openai.com/device',
          user_code: 'WXYZ-9876',
        };
      }
      return { ok: true };
    });

    const onChanged = vi.fn();
    render(<AccountsSection t={t} st={st} client={client} workspace="/repo" onAccountsChanged={onChanged} onToast={vi.fn()} />);

    await screen.findByText('Work');

    // Switch OpenCode profile includes integration field
    const switchBtns = screen.getAllByRole('button', { name: st.switchAccount });
    fireEvent.click(switchBtns[1]);
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('accounts/switch', {
        agent: 'opencode',
        account_id: 'cred-1',
        integration: 'anthropic',
      });
    });

    // Device login flow + cancel
    const signInBtns = screen.getAllByRole('button', { name: st.signInAction });
    fireEvent.click(signInBtns[1]);
    await screen.findByText('WXYZ-9876');
    fireEvent.click(screen.getByRole('button', { name: st.cancelSignIn }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('accounts/login/cancel', { login_id: 'login-99' });
    });

    // Create profile via ConfirmDialog prompt
    fireEvent.click(screen.getByRole('button', { name: st.addProfile }));
    const labelInput = await screen.findByPlaceholderText(st.profileLabelPlaceholder);
    fireEvent.change(labelInput, { target: { value: 'Personal' } });
    fireEvent.click(screen.getByRole('button', { name: t.create }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('accounts/create', { agent: 'codex', label: 'Personal' });
    });

    // Live accounts/login/updated clears card & notifies
    act(() => {
      emit('accounts/login/updated', { login_id: 'login-99', agent: 'codex', account_id: 'work', status: 'completed' });
    });
    expect(onChanged).toHaveBeenCalled();
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('accounts/list', { workspace: '/repo', refresh: true });
    });
  });

  it('requires confirmation and uses 130s timeout for host/update/apply', async () => {
    const { client } = makeMockClient(async (method) => {
      if (method === 'storage/status') {
        return { state_dir: '/state', total_bytes: 0, opencode_bytes: 0, attachments: { bytes: 0, count: 0 }, checkpoints: { available: true, bytes: 0, checkpoint_count: 0, workspace_count: 0, orphan_repo_count: 0 } };
      }
      if (method === 'host/update/check') {
        return {
          current_version: '0.1.0-dev.98',
          latest_version: 'v0.1.0-dev.99',
          update_available: true,
          reload_supported: true,
          release_url: 'https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.99',
        };
      }
      if (method === 'host/update/apply') {
        return {
          updated: true,
          current_version: '0.1.0-dev.98',
          target_version: 'v0.1.0-dev.99',
          install_dir: '/usr/local/bin',
          asset_name: 'modex.tar.gz',
          sha256: 'abc',
          reload_supported: true,
          reload_armed: true,
          reload_note: 'Host reload armed.',
        };
      }
      return {};
    });

    render(
      <SettingsModal
        t={t}
        open
        initialTab="host"
        workspace="/repo"
        client={client}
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

    fireEvent.click(screen.getByRole('button', { name: 'Check updates' }));
    const applyBtn = await screen.findByRole('button', { name: st.hostUpdateApply });
    fireEvent.click(applyBtn);

    await screen.findByText(st.hostUpdateConfirmTitle);
    const confirmBtns = screen.getAllByRole('button', { name: st.hostUpdateApply });
    fireEvent.click(confirmBtns[confirmBtns.length - 1]);

    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith(
        'host/update/apply',
        { version: 'v0.1.0-dev.99', reload: true },
        130_000,
      );
    });
    await screen.findByText('Host reload armed.');
  });

  it('edits canonical 4 Orchestrator roles and handles retry, followup, cleanup, and live run updates', async () => {
    const { client, emit } = makeMockClient(async (method) => {
      if (method === 'orchestrator/run/list') {
        return {
          data: [
            {
              id: 'orch_0123456789abcdef',
              title: 'Sync Pass',
              goal: 'Sync everything',
              status: 'failed',
              workspace: '/repo',
              worktree_path: '/repo/.wt',
              worktree_branch: 'orch/sync',
              error: 'lint failed',
              steps: [],
            },
          ],
        };
      }
      if (method === 'orchestrator/config/get' || method === 'orchestrator/config/set') {
        return {
          version: 1,
          roles: [
            { role: 'planner', agent: 'antigravity', account_id: 'default', ready: true, is_default: true },
            { role: 'implementer', agent: 'codex', account_id: 'default', ready: true, is_default: false },
            { role: 'reviewer', agent: 'claude', account_id: 'default', ready: true, is_default: true },
            { role: 'deployer', agent: 'codex', account_id: 'default', ready: true, is_default: true },
          ],
          worktree_isolation: true,
          require_plan_approval: true,
          require_deploy_approval: true,
          reuse_role_threads: true,
          soft_token_budget: 0,
        };
      }
      if (method === 'accounts/list') return { data: [] };
      if (method === 'models/list') return { data: [{ id: 'gpt-5-codex', display_name: 'GPT-5 Codex' }] };
      return {};
    });

    render(
      <OrchestratorPanel
        t={t}
        client={client}
        activeThreadId="cx-1"
        workspace="/repo"
        agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
        onToast={vi.fn()}
      />,
    );

    await screen.findByText('Sync Pass');
    fireEvent.click(screen.getByRole('button', { name: t.orchRetryRun }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('orchestrator/run/retry', { run_id: 'orch_0123456789abcdef' });
    });

    const fuInput = screen.getByPlaceholderText(t.orchFollowUpPlaceholder);
    fireEvent.change(fuInput, { target: { value: 'Fix tests too' } });
    fireEvent.click(screen.getByRole('button', { name: t.orchSendFollowUp }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('orchestrator/run/followup', {
        run_id: 'orch_0123456789abcdef',
        message: 'Fix tests too',
        replan: false,
      });
    });

    fireEvent.click(screen.getByRole('button', { name: t.orchCleanupWorktree }));
    const confirmCleanupBtns = screen.getAllByRole('button', { name: t.orchCleanupWorktree });
    fireEvent.click(confirmCleanupBtns[confirmCleanupBtns.length - 1]);
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('orchestrator/run/cleanup', { run_id: 'orch_0123456789abcdef' });
    });

    // Live run update
    act(() => {
      emit('orchestrator/run/updated', {
        run: {
          id: 'orch_0123456789abcdef',
          title: 'Sync Pass Live',
          goal: 'Sync everything',
          status: 'completed',
          workspace: '/repo',
          steps: [],
        },
      });
    });
    await screen.findByText('Sync Pass Live');

    // Confirmed delete run from panel + live orchestrator/run/deleted event.
    fireEvent.click(screen.getByRole('button', { name: t.orchDeleteRun }));
    const confirmDeleteBtns = screen.getAllByRole('button', { name: t.orchDeleteRun });
    fireEvent.click(confirmDeleteBtns[confirmDeleteBtns.length - 1]);
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('orchestrator/run/delete', { run_id: 'orch_0123456789abcdef' });
    });
    await waitFor(() => {
      expect(screen.queryByText('Sync Pass Live')).toBeNull();
    });

    // Switch to Roles sub-tab and save canonical role map
    fireEvent.click(screen.getByRole('button', { name: t.orchRolesTab }));
    await screen.findByText('planner');
    await screen.findByText('implementer');
    await screen.findByText('reviewer');
    await screen.findByText('deployer');

    fireEvent.click(screen.getByRole('button', { name: t.orchSaveRoles }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith(
        'orchestrator/config/set',
        expect.objectContaining({
          workspace: '/repo',
          roles: { implementer: { agent: 'codex', account_id: 'default' } },
        }),
      );
    });
  });

  it('manages Git Stashes using exact save/pop/confirmed drop contracts', async () => {
    const { client } = makeMockClient(async (method) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          branch: 'main',
          staged_files: [],
          unstaged_files: [{ path: 'a.ts', status: 'M', staged: false, added: 1, removed: 0 }],
          total_files: 1,
          stash_count: 1,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'main', current: true }] };
      if (method === 'git/stashes') {
        return { stashes: [{ ref: 'stash@{0}', message: 'WIP before test' }] };
      }
      return {};
    });

    render(<GitPanel t={t} client={client} activeThreadId="cx-1" workspace="/repo" onToast={vi.fn()} />);

    await screen.findByText('WIP before test');
    fireEvent.change(screen.getByPlaceholderText(t.gitStashPlaceholder), { target: { value: 'Save point' } });
    fireEvent.click(screen.getByRole('button', { name: t.gitStashBtn }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('git/stash', {
        workspace: '/repo',
        thread_id: 'cx-1',
        action: 'save',
        message: 'Save point',
        include_untracked: true,
      });
    });

    fireEvent.click(screen.getByRole('button', { name: t.gitStashPop }));
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('git/stash', {
        workspace: '/repo',
        thread_id: 'cx-1',
        action: 'pop',
        ref: 'stash@{0}',
      });
    });

    fireEvent.click(screen.getByTitle(t.gitStashDrop));
    const dropConfirmBtns = screen.getAllByRole('button', { name: t.gitStashDrop });
    fireEvent.click(dropConfirmBtns[dropConfirmBtns.length - 1]);
    await waitFor(() => {
      expect(client.call).toHaveBeenCalledWith('git/stash', {
        workspace: '/repo',
        thread_id: 'cx-1',
        action: 'drop',
        ref: 'stash@{0}',
        confirm: true,
      });
    });
  });

  it('offers session takeover in Sidebar menu only for takeover-capable agents and confirms first', async () => {
    const onTakeover = vi.fn().mockResolvedValue(true);
    render(
      <Sidebar
        t={t}
        client={null}
        agents={[
          { id: 'codex', label: 'Codex', ready: true, capabilities: ['takeover'] },
          { id: 'claude', label: 'Claude', ready: true, capabilities: [] },
        ]}
        projects={[]}
        sessions={[
          { id: 'cx-1', agent: 'codex', title: 'Codex Task', workspace: '/repo', projectId: '', updatedAt: 200 },
          { id: 'cc-1', agent: 'claude', title: 'Claude Task', workspace: '/repo', projectId: '', updatedAt: 100 },
        ]}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        hostname="host"
        versionStr="v1"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onTakeoverSession={onTakeover}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const actionButtons = screen.getAllByLabelText('Session actions');
    // Claude row: no takeover item
    fireEvent.click(actionButtons[1]);
    expect(screen.queryByText(t.takeoverAction)).toBeNull();

    // Codex row: shows takeover item & requires ConfirmDialog
    fireEvent.click(actionButtons[0]);
    fireEvent.click(await screen.findByText(t.takeoverAction));
    await screen.findByText(t.takeoverConfirmTitle);
    const takeoverConfirmBtns = screen.getAllByRole('button', { name: t.takeoverAction });
    fireEvent.click(takeoverConfirmBtns[takeoverConfirmBtns.length - 1]);

    await waitFor(() => {
      expect(onTakeover).toHaveBeenCalledWith(expect.objectContaining({ id: 'cx-1' }));
    });
  });

  it('clears busy state when switching thread mid-mutation in GitPanel', async () => {
    let resolveStageA!: (val: unknown) => void;
    const stagePromiseA = new Promise((r) => {
      resolveStageA = r;
    });
    const { client } = makeMockClient(async (method) => {
      if (method === 'git/stage') return stagePromiseA;
      if (method === 'git/status') {
        return {
          is_repo: true,
          branch: 'main',
          staged_files: [],
          unstaged_files: [{ path: 'file.ts', status: 'M', staged: false, added: 1, removed: 0 }],
          total_files: 1,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'main', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      return {};
    });

    const { rerender } = render(<GitPanel t={t} client={client} activeThreadId="t-A" workspace="/repoA" onToast={vi.fn()} />);
    await screen.findByText('file.ts');
    const stageAllBtn = screen.getByRole('button', { name: t.gitStageAll });
    fireEvent.click(stageAllBtn);
    expect((stageAllBtn as HTMLButtonElement).disabled).toBe(true);

    // Switch to thread B in workspace B before t-A's git/stage resolves
    rerender(<GitPanel t={t} client={client} activeThreadId="t-B" workspace="/repoB" onToast={vi.fn()} />);
    await waitFor(() => {
      expect((screen.getByRole('button', { name: t.gitStageAll }) as HTMLButtonElement).disabled).toBe(false);
    });

    // Resolving stale t-A mutation afterwards must not disrupt t-B
    await act(async () => {
      resolveStageA({});
    });
    expect((screen.getByRole('button', { name: t.gitStageAll }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('clears busy state when switching workspace mid-mutation in OrchestratorPanel', async () => {
    let resolveRetryA!: (val: unknown) => void;
    const retryPromiseA = new Promise((r) => {
      resolveRetryA = r;
    });
    const onToast = vi.fn();
    const { client } = makeMockClient(async (method, params) => {
      const ws = (params as { workspace?: string } | undefined)?.workspace ?? '/repoA';
      if (method === 'orchestrator/run/retry') return retryPromiseA;
      if (method === 'orchestrator/run/list') {
        return {
          data: [
            {
              id: ws === '/repoB' ? 'orch_bbbb' : 'orch_aaaa',
              title: ws === '/repoB' ? 'Run B' : 'Run A',
              goal: 'Sync everything',
              status: 'failed',
              workspace: ws,
              error: 'failed step',
              steps: [],
            },
          ],
        };
      }
      if (method === 'orchestrator/config/get') {
        return {
          version: 1,
          roles: [
            { role: 'planner', agent: 'codex', account_id: 'default', ready: true, is_default: true },
            { role: 'implementer', agent: 'codex', account_id: 'default', ready: true, is_default: true },
            { role: 'reviewer', agent: 'codex', account_id: 'default', ready: true, is_default: true },
            { role: 'deployer', agent: 'codex', account_id: 'default', ready: true, is_default: true },
          ],
          worktree_isolation: true,
          require_plan_approval: true,
          require_deploy_approval: true,
          reuse_role_threads: true,
          soft_token_budget: 0,
        };
      }
      if (method === 'accounts/list') return { data: [] };
      return {};
    });

    const { rerender } = render(
      <OrchestratorPanel
        t={t}
        client={client}
        activeThreadId="cx-1"
        workspace="/repoA"
        agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
        onToast={onToast}
      />,
    );

    await screen.findByText('Run A');
    const retryBtnA = screen.getByRole('button', { name: t.orchRetryRun }) as HTMLButtonElement;
    fireEvent.click(retryBtnA);
    expect(retryBtnA.disabled).toBe(true);

    // Switch to workspace B before repoA's retry resolves
    rerender(
      <OrchestratorPanel
        t={t}
        client={client}
        activeThreadId="cx-1"
        workspace="/repoB"
        agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
        onToast={onToast}
      />,
    );
    await screen.findByText('Run B');
    await waitFor(() => {
      expect((screen.getByRole('button', { name: t.orchRetryRun }) as HTMLButtonElement).disabled).toBe(false);
    });

    // Resolving stale repoA mutation must not re-disable controls or fire error toast for repoB
    await act(async () => {
      resolveRetryA({});
    });
    expect((screen.getByRole('button', { name: t.orchRetryRun }) as HTMLButtonElement).disabled).toBe(false);
    expect(onToast).not.toHaveBeenCalled();
  });
});
