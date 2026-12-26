import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { CheckpointsPanel, formatCheckpointShortId } from '../components/CheckpointsPanel';
import { CommandPalette } from '../components/CommandPalette';
import { classifyFile } from '../components/FilesPanel';
import { HostsSection } from '../components/HostsSection';
import { NewOrchestratorModal } from '../components/NewOrchestratorModal';
import { ProjectModal } from '../components/ProjectModal';
import { SessionInspector } from '../components/SessionInspector';
import { ExtensionsTab, formatRuntimeLabel } from '../components/settings/ExtensionsTab';
import { ShortcutsTab } from '../components/settings/ShortcutsTab';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import {
  DEFAULT_DESKTOP_KEYBINDINGS,
  VISIBLE_DESKTOP_KEYBINDING_KEYS,
} from '../lib/keybindings';
import type { ModexWSClient } from '../lib/wsClient';

describe('Desktop UI sweep polish', () => {
  it('keeps EN and VI string dictionaries in exact key parity', () => {
    const enKeys = Object.keys(stringsFor('en')).sort();
    const viKeys = Object.keys(stringsFor('vi')).sort();
    expect(viKeys).toEqual(enKeys);
    expect(Object.keys(settingsStringsFor('vi')).sort()).toEqual(Object.keys(settingsStringsFor('en')).sort());
  });

  it('formats checkpoint short IDs uniquely for shared chk_ prefixes and preserves short IDs', () => {
    const idA = 'chk_1798245123456_a1b2c3';
    const idB = 'chk_1798245999999_d4e5f6';
    expect(formatCheckpointShortId(idA)).toBe('chk_…a1b2c3');
    expect(formatCheckpointShortId(idB)).toBe('chk_…d4e5f6');
    expect(formatCheckpointShortId(idA)).not.toBe(formatCheckpointShortId(idB));
    expect(formatCheckpointShortId('short-id')).toBe('short-id');
    expect(formatCheckpointShortId('1234567890abcdef')).toBe('…90abcdef');
    expect(formatCheckpointShortId('')).toBe('');
  });

  it('classifies file badges cleanly without truncating javascript to JAVA or mislabeling dotfiles', () => {
    expect(classifyFile('src/app.js')).toEqual({ icon: 'code', badge: 'JS' });
    expect(classifyFile('src/app.ts')).toEqual({ icon: 'code', badge: 'TS' });
    expect(classifyFile('README.md')).toEqual({ icon: 'code', badge: 'MD' });
    expect(classifyFile('MainActivity.kt')).toEqual({ icon: 'code', badge: 'KT' });
    expect(classifyFile('.gitignore')).toEqual({ icon: 'code', badge: 'GIT' });
    expect(classifyFile('.gitattributes')).toEqual({ icon: 'code', badge: 'GIT' });
    expect(classifyFile('dir/.gitmodules')).toEqual({ icon: 'code', badge: 'GIT' });
  });

  it('hides deprecated toggle_detail from visible shortcuts while preserving default config key', () => {
    expect(DEFAULT_DESKTOP_KEYBINDINGS.toggle_detail).toBe('ctrl+d');
    expect(VISIBLE_DESKTOP_KEYBINDING_KEYS).not.toContain('toggle_detail');
    expect(VISIBLE_DESKTOP_KEYBINDING_KEYS).toContain('toggle_mode');

    const tEn = stringsFor('en');
    render(
      <ShortcutsTab
        t={tEn}
        keybindings={DEFAULT_DESKTOP_KEYBINDINGS}
        capturingAction={null}
        shortcutLabel={(action) => (action === 'toggle_detail' ? tEn.kbToggleDetail : action)}
        onToggleCapture={vi.fn()}
        onResetAction={vi.fn()}
        onResetAll={vi.fn()}
      />,
    );
    expect(screen.queryByText(/Vibe \/ Tech/i)).toBeNull();
    expect(screen.getByText('toggle_mode')).toBeTruthy();
  });

  it('renders localized Vietnamese copy and accessible close buttons across polished modals and panels', async () => {
    const tVi = stringsFor('vi');
    const stVi = settingsStringsFor('vi');

    const { unmount: unmountSession } = render(
      <SessionInspector
        t={tVi}
        client={null}
        activeThreadId=""
        activeAgent="codex"
        activeWorkspace="/tmp/ws"
        activeModel=""
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        usage={null}
        goal={null}
        onGoalChanged={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(screen.getByText(tVi.sessionInfoTitle)).toBeTruthy();
    expect(screen.getByText(tVi.sessionInfoEmpty)).toBeTruthy();
    unmountSession();

    const { unmount: unmountPalette } = render(
      <CommandPalette
        t={tVi}
        open
        agents={[]}
        sessions={[]}
        onClose={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleThemeMode={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    expect(screen.getByLabelText(tVi.close)).toBeTruthy();
    expect(screen.getByText(tVi.paletteNewChatHint)).toBeTruthy();
    expect(screen.getByText(tVi.paletteHostTitle)).toBeTruthy();
    expect(screen.getByText(tVi.paletteSettingsHint)).toBeTruthy();
    unmountPalette();

    const { unmount: unmountProject } = render(
      <ProjectModal
        t={tVi}
        open
        client={null}
        defaultWorkspace="/tmp"
        onClose={vi.fn()}
        onCreated={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(screen.getByLabelText(tVi.close)).toBeTruthy();
    unmountProject();

    const { unmount: unmountOrch } = render(
      <NewOrchestratorModal
        t={tVi}
        open
        projects={[]}
        defaultWorkspace="/tmp"
        onClose={vi.fn()}
        onStart={vi.fn().mockResolvedValue(null)}
      />,
    );
    expect(screen.getByText(tVi.orchGoalLabel)).toBeTruthy();
    expect(screen.getByPlaceholderText(tVi.orchGoalPlaceholder)).toBeTruthy();
    unmountOrch();

    const { unmount: unmountHosts } = render(
      <HostsSection
        t={tVi}
        st={stVi}
        hosts={[]}
        activeHostId="local"
        loading={false}
        switchingHost={false}
        onConnectHost={vi.fn().mockResolvedValue(undefined)}
        onSaveHost={vi.fn()}
        onDeleteHost={vi.fn()}
        onTestHost={vi.fn()}
        onParsePairUri={vi.fn()}
        onDiscoverRelayHosts={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: stVi.addHost }));
    expect(screen.getByText(stVi.hostDisplayName)).toBeTruthy();
    expect(screen.getByText(stVi.hostPlatform)).toBeTruthy();
    expect(screen.getByText(stVi.hostTransportMode)).toBeTruthy();
    expect(screen.getByText(stVi.hostKeyModePath)).toBeTruthy();
    expect(screen.getByText(stVi.hostKeyModePaste)).toBeTruthy();
    const cancelBtn = screen.getByRole('button', { name: tVi.cancel });
    expect(cancelBtn.className).toContain('mx-btn-outlined');
    unmountHosts();

    const { unmount: unmountCheckpoints } = render(
      <CheckpointsPanel
        t={tVi}
        client={null}
        activeThreadId=""
        workspace="/tmp"
        onToast={vi.fn()}
      />,
    );
    expect(screen.getByText(tVi.checkpointsNoSession)).toBeTruthy();
    unmountCheckpoints();

    expect(formatRuntimeLabel('antigravity')).toBe('Antigravity');
    expect(formatRuntimeLabel('claude')).toBe('Claude Code');
    expect(formatRuntimeLabel('claude-code')).toBe('Claude Code');
    expect(formatRuntimeLabel('codex')).toBe('Codex');
    expect(formatRuntimeLabel('opencode')).toBe('OpenCode');

    const mockClient = {
      call: vi.fn().mockResolvedValue({
        workspace: '/tmp/ws',
        mcp_servers: [
          {
            id: 'srv-1',
            name: 'gitnexus',
            runtime: 'antigravity',
            scope: 'user',
            transport: 'stdio',
            summary: 'npx',
            enabled: true,
            mutable: true,
            has_env: false,
          },
          {
            id: 'srv-2',
            name: 'brave',
            runtime: 'claude',
            scope: 'user',
            transport: 'stdio',
            summary: 'npx',
            enabled: true,
            mutable: true,
            has_env: false,
          },
        ],
        skills: [],
      }),
    } as unknown as ModexWSClient;

    render(
      <ExtensionsTab
        t={tVi}
        st={stVi}
        client={mockClient}
        workspace="/tmp/ws"
        active
        onToast={vi.fn()}
      />,
    );
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Antigravity' })).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Claude Code' })).toBeTruthy();
      expect(screen.getByText('Antigravity · user')).toBeTruthy();
      expect(screen.getByText('Claude Code · user')).toBeTruthy();
    });
  });
});
