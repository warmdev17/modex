import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../App';
import { Composer } from '../components/Composer';
import { OrchestratorView } from '../components/OrchestratorView';
import { SettingsModal } from '../components/SettingsModal';
import { TerminalDrawer } from '../components/TerminalDrawer';
import { TopBar } from '../components/TopBar';
import { CHAT_ICON_NAMES, ChatGlyph } from '../components/icons/ChatGlyph';
import { resolveThemeAndSyntax } from '../theme/catalog';
import { stringsFor } from '../i18n/strings';
import {
  DEFAULT_DESKTOP_KEYBINDINGS,
  eventToKeySpec,
  findKeybindingConflict,
  formatKeySpecLabel,
  matchesKeySpec,
  normalizeDesktopKeybindings,
  normalizeKeySpec,
} from '../lib/keybindings';
import { defaultDesktopPrefsSlice, type PersistedPrefs } from '../state/useModexStore';
import { DEFAULT_NOTIFICATION_PREFS } from '../lib/notifications';
import { applyDesktopDisplaySettings } from '../theme/applyTheme';
import type { ModexWSClient } from '../lib/wsClient';

const xtermMocks = vi.hoisted(() => {
  const instances: Array<{ options: Record<string, unknown>; dispose: ReturnType<typeof vi.fn>; write: ReturnType<typeof vi.fn>; cols: number; rows: number }> = [];
  const fits = vi.fn();
  class MockTerminal {
    options: Record<string, unknown>;
    cols = 100;
    rows = 24;
    write = vi.fn();
    open = vi.fn();
    loadAddon = vi.fn();
    onData = vi.fn(() => ({ dispose: vi.fn() }));
    dispose = vi.fn();
    constructor(opts: Record<string, unknown>) {
      this.options = { ...opts };
      instances.push(this);
    }
  }
  class MockFitAddon {
    fit = fits;
  }
  return { instances, fits, MockTerminal, MockFitAddon };
});

vi.mock('@xterm/xterm', () => ({
  Terminal: xtermMocks.MockTerminal,
}));

vi.mock('@xterm/addon-fit', () => ({
  FitAddon: xtermMocks.MockFitAddon,
}));

const t = stringsFor('en');

function makePrefs(overrides: Partial<PersistedPrefs> = {}): PersistedPrefs {
  return {
    themeMode: 'dark',
    darkThemeId: 'catppuccin-mocha',
    lightThemeId: 'catppuccin-latte',
    accentId: 'theme',
    lang: 'en',
    detail: 'vibe',
    defaultAgent: '',
    defaultModels: {},
    notifications: { ...DEFAULT_NOTIFICATION_PREFS },
    ...defaultDesktopPrefsSlice(),
    ...overrides,
  };
}

describe('Wave 3 Desktop Android Parity & Full Settings', () => {
  afterEach(() => {
    delete document.body.dataset.mxCapturingShortcut;
    vi.restoreAllMocks();
  });

  it('renders all 45 Android ChatGlyph geometric SVG strokes on 24x24 viewBox', () => {
    expect(CHAT_ICON_NAMES.length).toBe(45);
    const { container } = render(
      <div>
        {CHAT_ICON_NAMES.map((name) => (
          <ChatGlyph key={name} name={name} size={18} />
        ))}
      </div>,
    );
    const svgs = container.querySelectorAll('svg[data-chat-glyph]');
    expect(svgs.length).toBe(45);
    for (const svg of Array.from(svgs)) {
      expect(svg.getAttribute('viewBox')).toBe('0 0 24 24');
      expect(svg.querySelectorAll('path, circle, rect, line, polyline, polygon').length).toBeGreaterThan(0);
    }
  });

  it('validates keybindings identically to Go backend, converts KeyboardEvents, matches Ctrl++, and detects conflicts', () => {
    expect(normalizeKeySpec('ctrl+plus')).toBe('ctrl+=');
    expect(normalizeKeySpec('CTRL+K')).toBe('ctrl+k');
    expect(normalizeKeySpec('shift+tab')).toBe('shift+tab');
    expect(normalizeKeySpec('alt+enter')).toBe('alt+enter');
    expect(normalizeKeySpec('ctrl+shift+l')).toBe('ctrl+shift+l');
    expect(normalizeKeySpec('f12')).toBe('f12');
    expect(normalizeKeySpec('ctrl+c')).toBeNull();
    expect(normalizeKeySpec('esc')).toBeNull();
    expect(normalizeKeySpec('enter')).toBeNull();
    expect(normalizeKeySpec('tab')).toBeNull();
    expect(normalizeKeySpec('ctrl+')).toBeNull();
    expect(normalizeKeySpec('ctrl++')).toBeNull();
    expect(normalizeKeySpec('ctrl+shift+plus')).toBeNull();

    const norm = normalizeDesktopKeybindings({ palette: 'ctrl+c', toggle_sidebar: 'ctrl+\\' });
    expect(norm.palette).toBe(DEFAULT_DESKTOP_KEYBINDINGS.palette);
    expect(norm.toggle_sidebar).toBe('ctrl+\\');

    expect(eventToKeySpec({ key: 'Control', code: 'ControlLeft', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false })).toBeNull();
    expect(eventToKeySpec({ key: 'Tab', code: 'Tab', ctrlKey: false, metaKey: false, altKey: false, shiftKey: true })).toBe('shift+tab');
    expect(eventToKeySpec({ key: ')', code: 'Digit0', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false })).toBe('ctrl+0');
    expect(eventToKeySpec({ key: '+', code: 'Equal', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false })).toBe('ctrl+=');
    expect(eventToKeySpec({ key: 'L', code: 'KeyL', ctrlKey: true, metaKey: false, altKey: false, shiftKey: true })).toBe('ctrl+shift+l');

    const shiftedPlusEv = { key: '+', code: 'Equal', ctrlKey: true, metaKey: false, altKey: false, shiftKey: true };
    expect(matchesKeySpec(shiftedPlusEv, 'ctrl+=', false)).toBe(false);
    expect(matchesKeySpec(shiftedPlusEv, 'ctrl+=', true)).toBe(true);
    expect(formatKeySpecLabel('ctrl+shift+l')).toBe('Ctrl+Shift+L');

    expect(findKeybindingConflict(DEFAULT_DESKTOP_KEYBINDINGS, 'toggle_sidebar', 'ctrl+k')).toBe('palette');
    expect(findKeybindingConflict(DEFAULT_DESKTOP_KEYBINDINGS, 'palette', 'ctrl+k')).toBeNull();
  });

  it('applies display variables, zoom scale, wide viewport default, density, sidebar dock, and transparent composer attributes', () => {
    applyDesktopDisplaySettings({
      zoom: 120,
      uiFont: 'inter',
      uiFontSize: 15,
      monoFont: 'fira-code',
      monoFontSize: 14,
      terminalFontSize: 14,
      chatWidth: 'wide',
      density: 'compact',
      sidebarPosition: 'right',
      transparentComposer: true,
    });

    const root = document.documentElement;
    expect(root.style.getPropertyValue('--mx-zoom-scale')).toBe('1.200');
    expect(root.style.getPropertyValue('--mx-font-sans')).toContain("'Inter'");
    expect(root.style.getPropertyValue('--mx-font-mono')).toContain("'Fira Code'");
    expect(root.style.getPropertyValue('--mx-ui-size')).toBe('18.00px');
    expect(root.style.getPropertyValue('--mx-mono-size')).toBe('16.80px');
    expect(root.style.getPropertyValue('--mx-chat-max-width')).toBe('1120px');
    expect(root.style.getPropertyValue('--mx-topbar-height')).toBe('55px');
    expect(root.dataset.mxDensity).toBe('compact');
    expect(root.dataset.mxSidebarPosition).toBe('right');
    expect(root.dataset.mxTransparentComposer).toBe('true');

    applyDesktopDisplaySettings({
      zoom: 100,
      uiFont: 'roboto',
      uiFontSize: 14,
      monoFont: 'jetbrains-mono',
      monoFontSize: 13,
      terminalFontSize: 13,
      chatWidth: 'full',
      density: 'comfortable',
      sidebarPosition: 'left',
      transparentComposer: false,
    });
    expect(root.style.getPropertyValue('--mx-chat-max-width')).toBe('100%');
    expect(root.style.getPropertyValue('--mx-font-sans')).toContain("'Roboto'");
    expect(root.style.getPropertyValue('--mx-topbar-height')).toBe('52px');
  });

  it('honors transparentComposer, sendOnEnter=false (Ctrl+Enter submits), and hides idle Composer hints while preserving busy status', () => {
    const onSend = vi.fn();
    const { container, rerender } = render(
      <Composer
        t={t}
        client={null}
        activeThreadId="th-1"
        activeAgent="antigravity"
        agents={[{ id: 'antigravity', label: 'Antigravity', ready: true, capabilities: ['plan_mode'] }]}
        workspace="/repo"
        models={[]}
        activeModel=""
        activeEffort=""
        activeMode="default"
        availableModes={['default', 'plan']}
        modeOptions={[
          { id: 'default', label: 'Default' },
          { id: 'plan', label: 'Plan' },
        ]}
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        permissionState={null}
        activeTurnId=""
        turnStartedAt={0}
        pendingTurn={false}
        stoppingTurn={false}
        draftText="hello"
        attachments={[]}
        slashCommands={[]}
        transparentComposer
        sendOnEnter={false}
        showComposerHints={false}
        onChangeDraft={vi.fn()}
        onChangeAttachments={vi.fn()}
        onSend={onSend}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onChangeDetail={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(container.querySelector('.mx-composer-card.transparent')).toBeTruthy();
    expect(screen.queryByText(/Ctrl\+V image/i)).toBeNull();

    const textarea = screen.getByRole('textbox');
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSend).not.toHaveBeenCalled();

    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true });
    expect(onSend).toHaveBeenCalledTimes(1);

    rerender(
      <Composer
        t={t}
        client={null}
        activeThreadId="th-1"
        activeAgent="antigravity"
        agents={[{ id: 'antigravity', label: 'Antigravity', ready: true, capabilities: ['plan_mode'] }]}
        workspace="/repo"
        models={[]}
        activeModel=""
        activeEffort=""
        activeMode="default"
        availableModes={['default', 'plan']}
        modeOptions={[
          { id: 'default', label: 'Default' },
          { id: 'plan', label: 'Plan' },
        ]}
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        permissionState={null}
        activeTurnId="turn-9"
        turnStartedAt={Date.now()}
        pendingTurn={false}
        stoppingTurn={false}
        draftText="hello"
        attachments={[]}
        slashCommands={[]}
        transparentComposer
        sendOnEnter={false}
        showComposerHints={false}
        onChangeDraft={vi.fn()}
        onChangeAttachments={vi.fn()}
        onSend={onSend}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onChangeDetail={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(screen.getByText(t.interruptHint)).toBeTruthy();
  });

  it('honors TopBar showUsage, showWorkspacePath, and dynamic paletteShortcut', () => {
    render(
      <TopBar
        t={t}
        sidebarOpen
        sidebarPosition="right"
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        activeThreadId="th-1"
        sessionTitle="Parity chat"
        activeAgent="codex"
        workspacePath="/home/dev/hidden-path"
        showUsage={false}
        showWorkspacePath={false}
        paletteShortcut="f1"
        usage={null}
        onRefreshUsage={vi.fn()}
        hubStatus={{ connected: true, reconnecting: false }}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );

    expect(screen.queryByTitle(`${t.contextWindow} & ${t.quotaUsage}`)).toBeNull();
    expect(screen.queryByText('/home/dev/hidden-path')).toBeNull();
    expect(screen.getByRole('button', { name: `${t.commandPalette} (F1)` })).toBeTruthy();
  });

  it('supports Display & Layout controls plus Shortcuts interactive capture, conflict guard, Escape cancel, and reset in SettingsModal', () => {
    function Harness({ onClose }: { onClose: () => void }) {
      const [prefs, setPrefs] = React.useState<PersistedPrefs>(() => makePrefs());
      const [toasts, setToasts] = React.useState<Array<{ msg: string; err?: boolean }>>([]);
      return (
        <div>
          <SettingsModal
            t={t}
            open
            initialTab="layout"
            client={null}
            themeMode={prefs.themeMode}
            darkThemeId={prefs.darkThemeId}
            lightThemeId={prefs.lightThemeId}
            accentId={prefs.accentId}
            lang={prefs.lang}
            configDir="/home/tester/.config/modex"
            prefs={prefs}
            onUpdatePrefs={setPrefs}
            onChangeThemeMode={vi.fn()}
            onSelectTheme={vi.fn()}
            onSelectAccent={vi.fn()}
            onChangeLang={vi.fn()}
            onClose={onClose}
            onToast={(msg, err) => setToasts((prev) => [...prev, { msg, err }])}
          />
          <div data-testid="state-probe">
            {`${prefs.zoom}|${prefs.chatWidth}|${prefs.density}|${prefs.sidebarPosition}|${prefs.transparentComposer}|${prefs.sendOnEnter}|${prefs.keybindings.toggle_sidebar}|${toasts.map((x) => x.msg).join(';')}`}
          </div>
        </div>
      );
    }

    const onClose = vi.fn();
    render(<Harness onClose={onClose} />);

    // Display & Layout controls
    fireEvent.click(screen.getByRole('button', { name: `Increase ${t.uiZoom}` }));
    fireEvent.click(screen.getByRole('button', { name: t.chatWidthFull }));
    fireEvent.click(screen.getByRole('button', { name: t.densityCompact }));
    fireEvent.click(screen.getByRole('button', { name: t.sidebarRight }));
    fireEvent.click(screen.getByRole('switch', { name: t.transparentComposer }));
    fireEvent.click(screen.getByRole('switch', { name: t.sendOnEnter }));

    expect(screen.getByTestId('state-probe').textContent).toContain('110|full|compact|right|true|false|ctrl+b');

    // Shortcuts tab: capture + conflict + Escape cancel + valid rebind + reset
    fireEvent.click(screen.getByRole('button', { name: t.shortcutsTab }));

    const sidebarKeyBtn = screen.getByRole('button', { name: new RegExp(`^${t.kbToggleSidebar}:`, 'i') });
    fireEvent.click(sidebarKeyBtn);
    expect(document.body.dataset.mxCapturingShortcut).toBe('true');

    // Escape cancels capture without closing modal
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    expect(document.body.dataset.mxCapturingShortcut).toBeUndefined();

    // Conflict with palette ('ctrl+k') rejected
    fireEvent.click(screen.getByRole('button', { name: new RegExp(`^${t.kbToggleSidebar}:`, 'i') }));
    fireEvent.keyDown(window, { key: 'k', code: 'KeyK', ctrlKey: true });
    expect(screen.getByTestId('state-probe').textContent).toContain(t.shortcutConflictError);
    expect(document.body.dataset.mxCapturingShortcut).toBe('true');

    // Valid chord ('ctrl+shift+\\') accepted and exits capture mode ('ctrl+\\' is default for Split Pane)
    fireEvent.keyDown(window, { key: '\\', code: 'Backslash', ctrlKey: true, shiftKey: true });
    expect(document.body.dataset.mxCapturingShortcut).toBeUndefined();
    expect(screen.getByTestId('state-probe').textContent).toContain('|ctrl+shift+\\|');

    // Per-row reset restores default 'ctrl+b'
    fireEvent.click(screen.getByRole('button', { name: `${t.resetShortcut} ${t.kbToggleSidebar}` }));
    expect(screen.getByTestId('state-probe').textContent).toContain('|ctrl+b|');

    // Switch to Display tab and verify ModexSelect portal opens with .in-modal elevation class
    fireEvent.click(screen.getByRole('button', { name: t.layoutTab }));
    const uiFontBtn = screen.getByRole('button', { name: t.uiFont });
    fireEvent.click(uiFontBtn);
    const uiFontList = document.body.querySelector('.mx-popover.mx-popover-portal[role="listbox"]');
    expect(uiFontList?.classList.contains('in-modal')).toBe(true);
  });

  it('submits Composer on Ctrl+Enter even when @ autocomplete popup is visible and sendOnEnter is false', async () => {
    const onSend = vi.fn();
    const mockClient = {
      call: vi.fn().mockResolvedValue({ files: [{ relative_path: 'src/App.tsx', name: 'App.tsx' }] }),
    } as unknown as ModexWSClient;

    render(
      <Composer
        t={t}
        client={mockClient}
        activeThreadId="th-1"
        activeAgent="codex"
        agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
        workspace="/repo"
        models={[]}
        activeModel=""
        activeEffort=""
        activeMode="default"
        availableModes={['default']}
        modeOptions={[]}
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        permissionState={null}
        activeTurnId=""
        turnStartedAt={0}
        pendingTurn={false}
        stoppingTurn={false}
        draftText="@App"
        attachments={[]}
        slashCommands={[]}
        sendOnEnter={false}
        onChangeDraft={vi.fn()}
        onChangeAttachments={vi.fn()}
        onSend={onSend}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onChangeDetail={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    await screen.findByText('App.tsx');
    const textarea = screen.getByRole('textbox');
    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true });
    expect(onSend).toHaveBeenCalledTimes(1);
  });

  it('updates TerminalDrawer fontSize and fontFamily live without recreating xterm or re-reading PTY buffer', async () => {
    xtermMocks.instances.length = 0;
    xtermMocks.fits.mockClear();
    const calls: string[] = [];
    const mockClient = {
      call: vi.fn().mockImplementation((method: string) => {
        calls.push(method);
        if (method === 'term/list') {
          return Promise.resolve({ terms: [{ term_id: 'tm-1', title: 'Shell 1', status: 'running' }] });
        }
        if (method === 'term/read') {
          return Promise.resolve({ data_b64: '', next_offset: 0 });
        }
        return Promise.resolve({});
      }),
      onEvent: vi.fn(() => () => undefined),
    } as unknown as ModexWSClient;

    const { palette, syntax } = resolveThemeAndSyntax('catppuccin-mocha', 'theme');

    const { rerender } = render(
      <TerminalDrawer
        t={t}
        open
        client={mockClient}
        workspace="/repo"
        palette={palette}
        syntax={syntax}
        fontSize={13}
        fontFamily="'JetBrains Mono', monospace"
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    await vi.waitFor(() => expect(xtermMocks.instances.length).toBe(1));
    const readsAfterMount = calls.filter((m) => m === 'term/read').length;
    expect(readsAfterMount).toBe(1);

    rerender(
      <TerminalDrawer
        t={t}
        open
        client={mockClient}
        workspace="/repo"
        palette={palette}
        syntax={syntax}
        fontSize={17}
        fontFamily="'Fira Code', monospace"
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(xtermMocks.instances.length).toBe(1);
    expect(xtermMocks.instances[0].options.fontSize).toBe(17);
    expect(xtermMocks.instances[0].options.fontFamily).toBe("'Fira Code', monospace");
    expect(xtermMocks.instances[0].dispose).not.toHaveBeenCalled();
    expect(calls.filter((m) => m === 'term/read').length).toBe(1);
    expect(calls.filter((m) => m === 'term/resize').length).toBeGreaterThanOrEqual(1);
  });

  it('honors transparentComposer, sendOnEnter=false, and circular send glyph in OrchestratorView follow-up composer', async () => {
    const onSendFollowUp = vi.fn().mockResolvedValue(true);
    const { container } = render(
      <OrchestratorView
        t={t}
        client={null}
        run={{
          id: 'run-1',
          title: 'Build feature',
          goal: 'Ship Wave 3',
          workspace: '/repo/modex',
          status: 'completed',
          currentStepId: '',
          steps: [],
        }}
        loading={false}
        actionBusy={false}
        connected
        decisions={[]}
        transparentComposer
        sendOnEnter={false}
        onRefresh={vi.fn()}
        onOpenRoles={vi.fn()}
        onOpenStepThread={vi.fn()}
        onApproveGate={vi.fn()}
        onCancelRun={vi.fn()}
        onRetryRun={vi.fn()}
        onSendFollowUp={onSendFollowUp}
        onCleanupWorktree={vi.fn()}
        onDecisionResolved={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(container.querySelector('.mx-composer-card.transparent')).toBeTruthy();
    const sendBtn = screen.getByRole('button', { name: t.orchSendFollowUp });
    expect(sendBtn.classList.contains('mx-send-icon-btn')).toBe(true);
    expect(sendBtn.querySelector('svg[data-chat-glyph="send"]')).toBeTruthy();

    const textarea = screen.getByPlaceholderText(t.orchFollowUpPlaceholder);
    fireEvent.change(textarea, { target: { value: 'polish ui' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSendFollowUp).not.toHaveBeenCalled();

    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true });
    expect(onSendFollowUp).toHaveBeenCalledWith('polish ui', false);
  });

  it('guards <App /> keybindings behind open modals and inside TerminalDrawer, and docks right sidebar after main', async () => {
    const origFetch = globalThis.fetch;
    const origWS = globalThis.WebSocket;
    const origMatchMedia = window.matchMedia;
    try {
      window.history.replaceState(null, '', '/#token=tok-app');
      window.matchMedia = vi.fn().mockImplementation(() => ({
        matches: true,
        media: '(prefers-color-scheme: dark)',
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })) as unknown as typeof window.matchMedia;

      class NoopWS {
        readyState = 1;
        close = vi.fn();
        send = vi.fn();
      }
      globalThis.WebSocket = NoopWS as unknown as typeof WebSocket;

      const diskBundle = {
        config_dir: '/home/tester/.config/modex',
        shared_exists: true,
        desktop_exists: true,
        tui_exists: false,
        shared: {
          version: 1,
          theme_mode: 'dark',
          dark_theme: 'catppuccin-mocha',
          light_theme: 'catppuccin-latte',
          accent: 'theme',
          lang: 'en',
          detail_mode: 'vibe',
          notifications: { ...DEFAULT_NOTIFICATION_PREFS },
        },
        desktop: {
          zoom: 100,
          ui_font: 'roboto',
          ui_font_size: 14,
          mono_font: 'jetbrains-mono',
          mono_font_size: 13,
          terminal_font_size: 13,
          chat_width: 'wide',
          density: 'comfortable',
          sidebar_position: 'right',
          sidebar_open: true,
          inspector_open: false,
          inspector_tab: 'session',
          terminal_open: true,
          transparent_composer: false,
          send_on_enter: true,
          show_topbar_usage: true,
          show_topbar_path: true,
          show_composer_hints: true,
          expanded_projects: [],
          keybindings: { ...DEFAULT_DESKTOP_KEYBINDINGS },
        },
      };

      globalThis.fetch = vi.fn().mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/api/config')) {
          return Promise.resolve(new Response(JSON.stringify(diskBundle), { status: 200 }));
        }
        if (url.endsWith('/api/hosts') && !init?.method) {
          return Promise.resolve(new Response(JSON.stringify({ hosts: [], active_host_id: 'local' }), { status: 200 }));
        }
        return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
      }) as unknown as typeof fetch;

      const { container } = render(<App />);

      await act(async () => {
        await Promise.resolve();
        await Promise.resolve();
      });

      // Wait for disk config hydration placing Sidebar on the right after <main>
      await vi.waitFor(() => {
        const body = container.querySelector('.mx-workspace-body');
        const children = body ? Array.from(body.children) : [];
        const mainIdx = children.findIndex((el) => el.tagName === 'MAIN' || Boolean(el.querySelector('main')));
        const sideIdx = children.findIndex((el) => el.classList.contains('mx-sidebar') && el.classList.contains('right'));
        expect(mainIdx).toBeGreaterThanOrEqual(0);
        expect(sideIdx).toBeGreaterThan(mainIdx);
      });

      // Focus inside terminal drawer: Ctrl+K must NOT open CommandPalette, Ctrl+` toggles terminal closed
      const termSection = container.querySelector('.mx-term-drawer') as HTMLElement | null;
      expect(termSection).toBeTruthy();
      const termFocusBtn = termSection!.querySelector('button:not(:disabled)') as HTMLButtonElement;
      termFocusBtn.focus();
      expect(document.activeElement).toBe(termFocusBtn);

      fireEvent.keyDown(termFocusBtn, { key: 'k', code: 'KeyK', ctrlKey: true });
      expect(screen.queryByRole('dialog', { name: t.commandPalette })).toBeNull();

      fireEvent.keyDown(termFocusBtn, { key: '`', code: 'Backquote', ctrlKey: true });
      expect(container.querySelector('.mx-term-drawer')).toBeNull();

      // Open SettingsModal, then press Ctrl+K: CommandPalette MUST stay closed behind modal
      fireEvent.click(screen.getByRole('button', { name: t.settings }));
      expect(await screen.findByRole('dialog', { name: t.settings }, { timeout: 5000 })).toBeTruthy();

      fireEvent.keyDown(window, { key: 'k', code: 'KeyK', ctrlKey: true });
      expect(screen.queryByRole('dialog', { name: t.commandPalette })).toBeNull();
    } finally {
      globalThis.fetch = origFetch;
      globalThis.WebSocket = origWS;
      window.matchMedia = origMatchMedia;
      window.localStorage?.clear?.();
      window.sessionStorage?.clear?.();
      window.history.replaceState(null, '', '/');
    }
  });
});
