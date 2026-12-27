import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ExtensionsTab } from '../components/settings/ExtensionsTab';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import type { ModexWSClient } from '../lib/wsClient';

const EN = stringsFor('en');
const ST = settingsStringsFor('en');

function makeClient(callImpl: (method: string, params?: Record<string, unknown>) => Promise<unknown>): ModexWSClient {
  return { call: vi.fn(callImpl) } as unknown as ModexWSClient;
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('ExtensionsTab (Skills & MCP manager)', () => {
  it('loads extensions/list, toggles MCP server and Skill, and respects immutable symlink state', async () => {
    const onToast = vi.fn();
    const client = makeClient(async (method, params) => {
      if (method === 'extensions/list') {
        return {
          workspace: '/repo',
          mcp_servers: [
            {
              id: 'codex:user:gitnexus',
              runtime: 'codex',
              name: 'gitnexus',
              scope: 'user',
              transport: 'stdio',
              summary: 'gitnexus',
              enabled: true,
              mutable: true,
              source: '~/.codex/config.toml',
              has_env: true,
            },
          ],
          skills: [
            {
              id: 'shared:real-skill',
              name: 'Real Skill',
              dir_name: 'real-skill',
              description: 'Helps test',
              scope: 'shared',
              enabled: true,
              mutable: true,
              symlink: false,
              source: '~/.agents/skills/real-skill',
            },
            {
              id: 'claude:alias-skill',
              name: 'Alias Skill',
              dir_name: 'alias-skill',
              description: 'Read only symlink',
              scope: 'claude',
              enabled: true,
              mutable: false,
              immutable_reason: 'Symlink alias — toggle the source skill instead',
              symlink: true,
              source: '~/.claude/skills/alias-skill',
            },
          ],
        };
      }
      if (method === 'extensions/mcp/toggle') {
        return {
          item: {
            id: params?.id,
            runtime: 'codex',
            name: 'gitnexus',
            scope: 'user',
            transport: 'stdio',
            summary: 'gitnexus',
            enabled: false,
            mutable: true,
            source: '~/.codex/config.toml',
            has_env: true,
          },
          mcp_servers: [
            {
              id: 'codex:user:gitnexus',
              runtime: 'codex',
              name: 'gitnexus',
              scope: 'user',
              transport: 'stdio',
              summary: 'gitnexus',
              enabled: false,
              mutable: true,
              source: '~/.codex/config.toml',
              has_env: true,
            },
          ],
          note: 'Applies to new sessions.',
        };
      }
      if (method === 'extensions/skill/toggle') {
        return {
          item: {
            id: params?.id,
            name: 'Real Skill',
            dir_name: 'real-skill',
            description: 'Helps test',
            scope: 'shared',
            enabled: false,
            mutable: true,
            symlink: false,
            source: '~/.agents/skills/real-skill',
          },
          skills: [
            {
              id: 'shared:real-skill',
              name: 'Real Skill',
              dir_name: 'real-skill',
              description: 'Helps test',
              scope: 'shared',
              enabled: false,
              mutable: true,
              symlink: false,
              source: '~/.agents/skills/real-skill',
            },
          ],
          note: 'Applies to new sessions.',
        };
      }
      throw new Error(`unexpected method ${method}`);
    });

    render(<ExtensionsTab t={EN} st={ST} client={client} workspace="/repo" active onToast={onToast} />);

    await waitFor(() => expect(screen.getByText('gitnexus')).toBeTruthy());
    expect(screen.getByText(ST.extensionsEnvConfiguredBadge)).toBeTruthy();

    const mcpSwitch = screen.getByRole('switch', { name: 'gitnexus (codex user)' });
    expect(mcpSwitch.getAttribute('aria-checked')).toBe('true');
    fireEvent.click(mcpSwitch);
    await waitFor(() => expect(mcpSwitch.getAttribute('aria-checked')).toBe('false'));
    expect(client.call).toHaveBeenCalledWith('extensions/mcp/toggle', {
      id: 'codex:user:gitnexus',
      enabled: false,
      workspace: '/repo',
    });

    fireEvent.click(screen.getByRole('tab', { name: /Skills/ }));
    await waitFor(() => expect(screen.getByText('Real Skill')).toBeTruthy());
    const aliasSwitch = screen.getByRole('switch', { name: 'Alias Skill (claude)' }) as HTMLButtonElement;
    expect(aliasSwitch.disabled).toBe(true);
    expect(screen.getByText('Symlink alias — toggle the source skill instead')).toBeTruthy();

    const realSwitch = screen.getByRole('switch', { name: 'Real Skill (shared)' });
    fireEvent.click(realSwitch);
    await waitFor(() => expect(realSwitch.getAttribute('aria-checked')).toBe('false'));
    expect(onToast).toHaveBeenCalledWith('Disabled Real Skill');
  });

  it('shows unsupported message for older modex-host and ignores stale workspace responses', async () => {
    const firstDeferred: { resolve?: (v: unknown) => void } = {};
    const client = makeClient((method, params) => {
      if (method === 'extensions/list' && params?.workspace === '/old') {
        return new Promise((resolve) => {
          firstDeferred.resolve = resolve;
        });
      }
      if (method === 'extensions/list' && params?.workspace === '/new') {
        return Promise.reject(new Error('unsupported modex command'));
      }
      return Promise.reject(new Error('unexpected'));
    });

    const { rerender } = render(<ExtensionsTab t={EN} st={ST} client={client} workspace="/old" active onToast={vi.fn()} />);
    rerender(<ExtensionsTab t={EN} st={ST} client={client} workspace="/new" active onToast={vi.fn()} />);

    await waitFor(() => expect(screen.getByText(ST.extensionsUnsupported)).toBeTruthy());

    await act(async () => {
      firstDeferred.resolve?.({
        workspace: '/old',
        mcp_servers: [
          {
            id: 'codex:user:stale',
            runtime: 'codex',
            name: 'stale-server',
            scope: 'user',
            transport: 'stdio',
            summary: 'stale',
            enabled: true,
            mutable: true,
            source: '~/.codex/config.toml',
            has_env: false,
          },
        ],
        skills: [],
      });
    });

    expect(screen.queryByText('stale-server')).toBeNull();
    expect(screen.getByText(ST.extensionsUnsupported)).toBeTruthy();
  });
});
