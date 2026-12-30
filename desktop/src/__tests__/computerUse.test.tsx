import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ActivitySteps, LiveTurnActivity } from '../components/ActivitySteps';
import { Composer } from '../components/Composer';
import { ComputerViewPane } from '../components/ComputerViewPane';
import { MessageBubble } from '../components/MessageBubble';
import { ComputerUseTab } from '../components/settings/ComputerUseTab';
import { stringsFor } from '../i18n/strings';
import {
  appendPickedElementsBlock,
  browserTabDisplayName,
  isBrowserTabStreamable,
  isComputerUseToolText,
  mapClientPointToNorm,
  normalizeExtensionTabCloseAction,
  parseBrowserStatus,
  parseBrowserTargetBlock,
  parseComputerStatus,
  parsePickedBrowserElement,
  resolveLiveBrowserPreview,
  resolveTurnBrowserPreviews,
  selectBrowserPreviewFilmstrip,
  shouldShowBrowserTabCloseButton,
  type ComputerUseAction,
  type ComputerUseStatus,
} from '../lib/computerUse';
import type { ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');

const baseStatus: ComputerUseStatus = {
  config: {
    enabled: false,
    width: 1280,
    height: 720,
    idle_timeout_sec: 900,
    max_steps_per_turn: 60,
    rate_limit_per_sec: 6,
    use_window_manager: true,
    stream_max_fps: 6,
    stream_idle_fps: 1,
    stream_jpeg_quality: 68,
    max_frame_bytes: 153600,
  },
  diagnostics: {
    os: 'linux',
    ready: true,
    tools: [
      { name: 'Xvfb', available: true, path: '/usr/sbin/Xvfb', required: true },
      { name: 'xclip', available: false, required: false, install_hint: 'Install xclip' },
    ],
  },
  session: null,
  mcp_command: { command: '/usr/local/bin/modex', args: ['__computer-mcp', '--socket', '/tmp/cu.sock'] },
  recent_actions: [],
};

describe('Computer Use desktop helpers & UI', () => {
  it('maps pointer offsets cleanly to 0..1000 and rejects zero rects', () => {
    expect(mapClientPointToNorm(0, 0, 1280, 720)).toEqual({ x: 0, y: 0 });
    expect(mapClientPointToNorm(640, 360, 1280, 720)).toEqual({ x: 500, y: 500 });
    expect(mapClientPointToNorm(1500, -10, 1280, 720)).toEqual({ x: 1000, y: 0 });
    expect(mapClientPointToNorm(10, 10, 0, 720)).toBeNull();
  });

  it('renders ComputerUseTab diagnostics, MCP command, and toggles config', async () => {
    const call = vi.fn(async (method: string) => {
      if (method === 'computer/status') return baseStatus;
      if (method === 'computer/config/set') return { config: { ...baseStatus.config, enabled: true } };
      return {};
    });
    const fakeClient = { call } as unknown as ModexWSClient;
    render(
      <ComputerUseTab
        t={t}
        connected={true}
        client={fakeClient}
        computerSupported={true}
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByText('Xvfb')).toBeTruthy());
    expect(screen.getByText('Install xclip')).toBeTruthy();
    expect(screen.getByText(/__computer-mcp/)).toBeTruthy();

    fireEvent.click(screen.getByRole('switch', { name: t.computerUseEnableLabel }));
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('computer/config/set', { enabled: true }),
    );
  });

  it('maps clicks only during takeover and fires panic stop', async () => {
    const onSendInput = vi.fn(async () => undefined);
    const onPanicStop = vi.fn(async () => undefined);
    const liveStatus: ComputerUseStatus = {
      ...baseStatus,
      config: { ...baseStatus.config, enabled: true },
      session: {
        id: 'cu-1',
        mode: 'virtual_sandbox',
        state: 'running',
        display: ':99',
        width: 1280,
        height: 720,
        lease_owner: 'agent',
        window_manager: 'i3',
        started_at: 1,
        last_activity_at: 1,
        action_count: 1,
        step_count: 1,
        viewer_count: 1,
        stream_paused: false,
      },
    };
    const frame = {
      seq: 1,
      session_id: 'cu-1',
      mime_type: 'image/jpeg',
      width: 1280,
      height: 720,
      data_base64: 'AAAA',
      byte_size: 3,
      timestamp_ms: 1,
    };

    const { rerender } = render(
      <ComputerViewPane
        t={t}
        open={true}
        connected={true}
        widthPct={46}
        maximized={false}
        status={liveStatus}
        frame={frame}
        recentActions={[]}
        busy={false}
        error=""
        onStartSandbox={vi.fn(async () => undefined)}
        onStopSandbox={vi.fn(async () => undefined)}
        onLaunchApp={vi.fn(async () => undefined)}
        onSetTakeover={vi.fn(async () => undefined)}
        onPanicStop={onPanicStop}
        onSendInput={onSendInput}
        onClipboardGet={vi.fn(async () => '')}
        onClipboardSet={vi.fn(async () => true)}
        onOpenSettings={vi.fn()}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
      />,
    );

    const img = screen.getByAltText(t.computerViewTitle);
    Object.defineProperty(img, 'getBoundingClientRect', {
      configurable: true,
      value: () => ({ left: 0, top: 0, width: 1000, height: 500 }),
    });
    // Not in takeover -> click must NOT dispatch input.
    fireEvent.click(img, { clientX: 500, clientY: 250 });
    expect(onSendInput).not.toHaveBeenCalled();

    rerender(
      <ComputerViewPane
        t={t}
        open={true}
        connected={true}
        widthPct={46}
        maximized={false}
        status={{ ...liveStatus, session: { ...liveStatus.session!, state: 'takeover', lease_owner: 'user' } }}
        frame={frame}
        recentActions={[{ seq: 1, session_id: 'cu-1', actor: 'agent', kind: 'click', x: 500, y: 500, summary: 'click (500, 500)', thumbnail_base64: 'BBBB', timestamp_ms: 1 }]}
        busy={false}
        error=""
        onStartSandbox={vi.fn(async () => undefined)}
        onStopSandbox={vi.fn(async () => undefined)}
        onLaunchApp={vi.fn(async () => undefined)}
        onSetTakeover={vi.fn(async () => undefined)}
        onPanicStop={onPanicStop}
        onSendInput={onSendInput}
        onClipboardGet={vi.fn(async () => '')}
        onClipboardSet={vi.fn(async () => true)}
        onOpenSettings={vi.fn()}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
      />,
    );

    const interactiveImg = screen.getByAltText(t.computerViewTitle);
    Object.defineProperty(interactiveImg, 'getBoundingClientRect', {
      configurable: true,
      value: () => ({ left: 0, top: 0, width: 1000, height: 500 }),
    });
    fireEvent.click(interactiveImg, { clientX: 250, clientY: 125 });
    await waitFor(() =>
      expect(onSendInput).toHaveBeenCalledWith({ kind: 'click', x: 250, y: 250, button: 'left', count: 1 }),
    );

    fireEvent.click(screen.getByRole('button', { name: t.computerPanicStop }));
    await waitFor(() => expect(onPanicStop).toHaveBeenCalledWith(false));

    // Action log button and strip have been removed.
    expect(screen.queryByRole('button', { name: /Actions \(\d+\)/i })).toBeNull();
  });

  it('switches to Browser mode, renders tabs, and triggers navigation & internal start', async () => {
    const onSetViewSource = vi.fn(async () => undefined);
    const onSelectBrowserTab = vi.fn(async () => undefined);
    const onNavigateBrowserTab = vi.fn(async () => undefined);
    const onStartInternalBrowser = vi.fn(async () => undefined);
    const browserStatus: ComputerUseStatus = {
      ...baseStatus,
      config: { ...baseStatus.config, enabled: true, persistent_browser_profile: true, browser_extension_enabled: true },
      browser: {
        internal_running: true,
        extension_connected: true,
        extension_clients: 1,
        active_tab_id: 'ext:42',
        view_source: 'browser',
        persistent_profile: true,
        profile_exists: true,
        tabs: [
          { id: 'ext:42', source: 'extension', slug: 'ext-42-github-com', marker: '@tab:ext-42-github-com', title: 'GitHub', url: 'https://github.com', shared: true, attached: true, active: true },
          { id: 'int:1', source: 'internal', slug: 'int-1-localhost-3000', marker: '@tab:int-1-localhost-3000', title: 'App', url: 'http://localhost:3000', shared: true, attached: true, active: false },
        ],
      },
    };
    const { rerender } = render(
      <ComputerViewPane
        t={t}
        open={true}
        connected={true}
        widthPct={46}
        maximized={false}
        status={browserStatus}
        frame={null}
        recentActions={[]}
        busy={false}
        error=""
        onStartSandbox={vi.fn(async () => undefined)}
        onStopSandbox={vi.fn(async () => undefined)}
        onLaunchApp={vi.fn(async () => undefined)}
        onSetTakeover={vi.fn(async () => undefined)}
        onPanicStop={vi.fn(async () => undefined)}
        onSendInput={vi.fn(async () => undefined)}
        onClipboardGet={vi.fn(async () => '')}
        onClipboardSet={vi.fn(async () => true)}
        onStartInternalBrowser={onStartInternalBrowser}
        onSelectBrowserTab={onSelectBrowserTab}
        onNavigateBrowserTab={onNavigateBrowserTab}
        onSetViewSource={onSetViewSource}
        onOpenSettings={vi.fn()}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
      />,
    );

    expect(screen.getByText('GitHub')).toBeTruthy();
    expect(document.querySelector('[data-browser-brand="chrome"]')).toBeTruthy();
    fireEvent.click(screen.getByText('App'));
    expect(onSelectBrowserTab).toHaveBeenCalledWith('int:1');
    fireEvent.click(screen.getByRole('tab', { name: t.computerSourceDesktop }));
    expect(onSetViewSource).toHaveBeenCalledWith('sandbox');

    const urlInput = screen.getByPlaceholderText(t.computerLaunchUrlPlaceholder);
    fireEvent.change(urlInput, { target: { value: 'https://example.com' } });
    fireEvent.click(screen.getByRole('button', { name: t.computerBrowserGo }));
    expect(onNavigateBrowserTab).toHaveBeenCalledWith('https://example.com', 'ext:42');

    // Empty browser state shows Start Internal Browser CTA.
    rerender(
      <ComputerViewPane
        t={t}
        open={true}
        connected={true}
        widthPct={46}
        maximized={false}
        status={{
          ...browserStatus,
          browser: { ...browserStatus.browser!, internal_running: false, extension_connected: false, tabs: [] },
        }}
        frame={null}
        recentActions={[]}
        busy={false}
        error=""
        onStartSandbox={vi.fn(async () => undefined)}
        onStopSandbox={vi.fn(async () => undefined)}
        onLaunchApp={vi.fn(async () => undefined)}
        onSetTakeover={vi.fn(async () => undefined)}
        onPanicStop={vi.fn(async () => undefined)}
        onSendInput={vi.fn(async () => undefined)}
        onClipboardGet={vi.fn(async () => '')}
        onClipboardSet={vi.fn(async () => true)}
        onStartInternalBrowser={onStartInternalBrowser}
        onSetViewSource={onSetViewSource}
        onOpenSettings={vi.fn()}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.computerBrowserStart }));
    expect(onStartInternalBrowser).toHaveBeenCalled();
  });

  it('parses browser brands & installed browsers, invokes connect RPC, and shows brand icons in @tab', async () => {
    const parsed = parseBrowserStatus({
      internal_running: false,
      extension_connected: true,
      extension_clients: 1,
      view_source: 'browser',
      persistent_profile: true,
      profile_exists: false,
      extension_path: '/repo/extensions/chrome-companion',
      tabs: [
        { id: 'ext:9', source: 'extension', brand: 'brave', slug: 'ext-9-github-com', marker: '@tab:ext-9-github-com', title: 'PR', url: 'https://github.com', shared: true, attached: true, active: true },
      ],
      installed_browsers: [
        { id: 'chrome', name: 'Google Chrome', binary: '/usr/sbin/google-chrome-stable', manifest_installed: true, connected: true, tab_count: 1 },
        { id: 'brave', name: 'Brave', binary: '/usr/sbin/brave', manifest_installed: false, connected: false, tab_count: 0 },
      ],
    });
    expect(parsed?.tabs[0].brand).toBe('brave');
    expect(parsed?.installed_browsers).toHaveLength(2);

    const call = vi.fn(async (method: string, params?: Record<string, unknown>) => {
      if (method === 'computer/status') return { ...baseStatus, browser: parsed };
      if (method === 'computer/browser/connect') {
        return {
          ok: true,
          browser_id: params?.browser_id,
          browser_name: 'Brave',
          manifest_installed: true,
          launched: true,
          opened_url: 'brave://extensions',
          extension_path: '/repo/extensions/chrome-companion',
          browser: parsed,
        };
      }
      return {};
    });
    const fakeClient = { call } as unknown as ModexWSClient;
    render(
      <ComputerUseTab
        t={t}
        connected={true}
        client={fakeClient}
        computerSupported={true}
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByText('Brave')).toBeTruthy());
    expect(screen.getByText('Google Chrome')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.computerBrowserConnectBtn }));
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('computer/browser/connect', { browser_id: 'brave' }),
    );

    const { container } = render(
      <Composer
        t={t}
        client={fakeClient}
        activeThreadId="t1"
        activeAgent="codex"
        agents={[]}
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
        pendingTurn={false}
        stoppingTurn={false}
        draftText="@tab"
        attachments={[]}
        slashCommands={[]}
        browserTabs={parsed?.tabs ?? []}
        onChangeDraft={vi.fn()}
        onChangeAttachments={vi.fn()}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(container.querySelector('[data-browser-brand="brave"]')).toBeTruthy();
  });

  it('parses mcp_agents and invokes computer/mcp/register for single and all agents', async () => {
    const initialAgents = [
      { agent: 'antigravity', label: 'Antigravity', installed: true, registered: false, config_path: '~/.gemini/antigravity/mcp_config.json' },
      { agent: 'codex', label: 'Codex', installed: true, registered: true, config_path: '~/.codex/config.toml' },
      { agent: 'claude', label: 'Claude Code', installed: true, registered: false, disabled: true, config_path: '~/.claude.json' },
      { agent: 'opencode', label: 'OpenCode', installed: false, registered: false, config_path: '~/.config/opencode/opencode.json' },
    ];
    const parsed = parseComputerStatus({ ...baseStatus, mcp_agents: initialAgents });
    expect(parsed?.mcp_agents).toHaveLength(4);

    const call = vi.fn(async (method: string, params?: Record<string, unknown>) => {
      if (method === 'computer/status') return { ...baseStatus, mcp_agents: initialAgents };
      if (method === 'computer/mcp/register') {
        return {
          ok: true,
          agent: params?.agent,
          enabled: params?.enabled,
          changed: params?.agent === 'all' ? ['antigravity', 'claude'] : [params?.agent],
          note: 'Applies to new sessions.',
          agents: initialAgents.map((a) =>
            params?.agent === 'all' && a.installed
              ? { ...a, registered: true, disabled: false }
              : a.agent === params?.agent
                ? { ...a, registered: Boolean(params?.enabled), disabled: false }
                : a,
          ),
        };
      }
      return {};
    });
    const fakeClient = { call } as unknown as ModexWSClient;
    render(
      <ComputerUseTab
        t={t}
        connected={true}
        client={fakeClient}
        computerSupported={true}
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByText('Antigravity')).toBeTruthy());
    expect(screen.getByText('Codex')).toBeTruthy();
    expect(screen.getByText('Claude Code')).toBeTruthy();
    expect(screen.getByText('OpenCode')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: t.computerMcpRegisterAll }));
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('computer/mcp/register', { agent: 'all', enabled: true }),
    );

    fireEvent.click(screen.getByRole('button', { name: t.computerMcpDisconnectBtn }));
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('computer/mcp/register', { agent: 'codex', enabled: false }),
    );
  });

  it('parses and hides [Modex Browser Target] block and uses clean browser tab chips in Composer and MessageBubble', () => {
    const legacy = `@tab:ext-116862-facebook-com xem bài viết này\n\n[Modex Browser Target]\nThe user tagged these live browser tab(s). Use Modex browser MCP tools targeting the exact tab_id below:\n- @tab:ext-116862-facebook-com -> tab_id=ext:1168621563 source=extension title="1. (1) \\"Facebook\\"" url=https://www.facebook.com/story.php?story_fbid=123\n`;
    const parsedLegacy = parseBrowserTargetBlock(legacy);
    expect(parsedLegacy.cleanText).toBe('xem bài viết này');
    expect(parsedLegacy.tabs).toHaveLength(1);
    expect(parsedLegacy.tabs[0].brand).toBe('chrome');
    expect(parsedLegacy.tabs[0].title).toBe('1. (1) "Facebook"');

    const withBrand = `Check page\n\n[Modex Browser Target]\nHint:\n- @tab:ext-9-google-com -> tab_id=ext:9 source=extension brand=brave title="Google" url=https://www.google.com/\n`;
    const parsedBrand = parseBrowserTargetBlock(withBrand);
    expect(parsedBrand.cleanText).toBe('Check page');
    expect(parsedBrand.tabs[0].brand).toBe('brave');
    expect(browserTabDisplayName('', 'https://www.google.com/search?q=hi', 'ext-9-google-com')).toBe('google.com');

    const onSend = vi.fn();
    const fakeClient = { call: vi.fn(async () => ({})) } as unknown as ModexWSClient;
    render(
      <Composer
        t={t}
        client={fakeClient}
        activeThreadId="t1"
        activeAgent="codex"
        agents={[]}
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
        pendingTurn={false}
        stoppingTurn={false}
        draftText="Summarize @tab"
        attachments={[]}
        slashCommands={[]}
        browserTabs={[
          { id: 'ext:9', source: 'extension', brand: 'brave', slug: 'ext-9-google-com', marker: '@tab:ext-9-google-com', title: 'Google', url: 'https://www.google.com/', shared: true, attached: true, active: true },
        ]}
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
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    // Autocomplete shows clean tab title, NOT raw @tab:ext-... marker.
    expect(screen.queryByText('@tab:ext-9-google-com')).toBeNull();
    fireEvent.mouseDown(screen.getByText('Google'));
    expect(screen.getByRole('button', { name: 'Remove tab Google' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: t.send }));
    expect(onSend).toHaveBeenCalledWith(
      'Summarize',
      expect.arrayContaining([expect.objectContaining({ id: 'ext:9', title: 'Google' })]),
    );

    render(
      <MessageBubble
        t={t}
        msg={{
          id: 'm-user-1',
          role: 'user',
          text: withBrand,
          attachments: [],
          tools: [],
          createdAt: Date.now(),
        }}
        client={fakeClient}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(screen.getByText('Check page')).toBeTruthy();
    expect(screen.queryByText(/\[Modex Browser Target\]/)).toBeNull();
    expect(screen.getAllByText('Google').length).toBeGreaterThanOrEqual(1);

    const blankUrl = `Check new tab\n\n[Modex Browser Target]\nHint:\n- @tab:ext-10-new-tab -> tab_id=ext:10 source=extension brand=chrome title="New Tab" url=\n`;
    const parsedBlank = parseBrowserTargetBlock(blankUrl);
    expect(parsedBlank.cleanText).toBe('Check new tab');
    expect(parsedBlank.tabs).toHaveLength(1);
    expect(parsedBlank.tabs[0].title).toBe('New Tab');
    expect(parsedBlank.tabs[0].url).toBe('');
  });

  it('keeps browser tab chip and enables tab-only send when picking tab from empty @ prompt', () => {
    const onSend = vi.fn();
    const onChangeDraft = vi.fn();
    const fakeClient = { call: vi.fn(async () => ({})) } as unknown as ModexWSClient;
    render(
      <Composer
        t={t}
        client={fakeClient}
        activeThreadId="t1"
        activeAgent="codex"
        agents={[]}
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
        pendingTurn={false}
        stoppingTurn={false}
        draftText="@"
        attachments={[]}
        slashCommands={[]}
        browserTabs={[
          { id: 'ext:11', source: 'extension', brand: 'chrome', slug: 'ext-11-google-com', marker: '@tab:ext-11-google-com', title: 'Google', url: 'https://www.google.com/', shared: true, attached: true, active: true },
        ]}
        onChangeDraft={onChangeDraft}
        onChangeAttachments={vi.fn()}
        onSend={onSend}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    fireEvent.mouseDown(screen.getByText('Google'));
    expect(screen.getByRole('button', { name: 'Remove tab Google' })).toBeTruthy();
    expect(onChangeDraft).toHaveBeenCalledWith('');
    const sendBtn = screen.getByRole('button', { name: t.send }) as HTMLButtonElement;
    expect(sendBtn.disabled).toBe(false);
    fireEvent.click(sendBtn);
    expect(onSend).toHaveBeenCalledWith(
      '',
      expect.arrayContaining([expect.objectContaining({ id: 'ext:11', title: 'Google' })]),
    );
  });

  it('deduplicates filmstrip, scopes turn previews, and renders inline preview + expanded filmstrip', () => {
    const baseAction: ComputerUseAction = {
      seq: 10,
      session_id: 'ext:42',
      actor: 'agent',
      kind: 'click',
      x: 500,
      y: 300,
      summary: 'click @e1',
      thumbnail_base64: 'AQID',
      timestamp_ms: 1_000,
      tab_url: 'https://example.test/page',
      tab_title: 'Example Page',
      brand: 'brave',
    };
    const many: ComputerUseAction[] = [
      baseAction,
      { ...baseAction, seq: 11, timestamp_ms: 1_100 }, // adjacent dup
      { ...baseAction, seq: 12, kind: 'navigate', summary: 'nav 2', thumbnail_base64: 'B', timestamp_ms: 1_500 },
      { ...baseAction, seq: 13, kind: 'type', summary: 'type 3', thumbnail_base64: 'C', timestamp_ms: 2_000 },
      { ...baseAction, seq: 14, kind: 'select', summary: 'sel 4', thumbnail_base64: 'D', timestamp_ms: 2_500 },
      { ...baseAction, seq: 15, kind: 'fill_form', summary: 'form 5', thumbnail_base64: 'E', timestamp_ms: 3_000 },
      { ...baseAction, seq: 16, kind: 'observe', summary: 'obs 6', thumbnail_base64: 'F', timestamp_ms: 3_500 },
    ];
    const strip = selectBrowserPreviewFilmstrip(many, 4);
    expect(strip).toHaveLength(4);
    expect(strip[0].seq).toBe(10);
    expect(strip[3].seq).toBe(16);

    const msgs = [
      { id: 'u1', role: 'user', text: 'Click @tab:ext-42', createdAt: 900 },
      { id: 'a1', role: 'assistant', createdAt: 4_000, durationMs: 3_000, tools: [{ title: 'mcp__modex-computer__browser_click' }] },
      { id: 'u2', role: 'user', text: 'Check @tab:ext-42', createdAt: 10_000 },
      { id: 'a2', role: 'assistant', createdAt: 13_000, durationMs: 2_500, tools: [{ title: 'mcp__modex-computer__browser_observe' }] },
    ];
    const turn2Act: ComputerUseAction = {
      ...baseAction,
      seq: 20,
      timestamp_ms: 11_000,
      tab_title: 'Second Tab',
      thumbnail_base64: 'Z',
    };
    const previews = resolveTurnBrowserPreviews(msgs, [...many, turn2Act], baseStatus.browser);
    expect(previews.get('a1')?.steps).toHaveLength(4);
    expect(previews.get('a2')?.latestAction.seq).toBe(20);
    expect(previews.get('a2')?.title).toBe('Second Tab');
    expect(previews.get('a2')?.host).toBe('example.test');

    const onOpen = vi.fn();
    const onTakeOver = vi.fn();
    const onPanicStop = vi.fn();
    const livePreview = { ...previews.get('a1')!, isLive: true };
    const { unmount } = render(
      <LiveTurnActivity
        t={t}
        tools={[]}
        turnStartedAt={900}
        browserPreview={livePreview}
        onOpenComputerView={onOpen}
        onTakeOverComputer={onTakeOver}
        onPanicStopComputer={onPanicStop}
      />,
    );
    expect(screen.getByText('Example Page')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.computerViewTitle }));
    expect(onOpen).toHaveBeenCalledTimes(1);
    const takeOverBtn = screen.getByRole('button', { name: t.computerTakeOver });
    expect(takeOverBtn.style.flex).toBe('');
    fireEvent.click(takeOverBtn);
    expect(onTakeOver).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: t.computerPanicStop }));
    expect(onPanicStop).toHaveBeenCalledTimes(1);
    unmount();

    const { container } = render(
      <ActivitySteps
        t={t}
        tools={[{ id: 'tool-1', kind: 'thought', title: 'Checked page', status: 'completed' }]}
        durationMs={2_000}
        browserPreview={previews.get('a1')!}
        onOpenComputerView={onOpen}
      />,
    );
    expect(container.querySelector('.mx-browser-summary-thumb')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /Checked page/i }));
    expect(screen.getByText(t.computerPreviewSnapshots)).toBeTruthy();
    expect(container.querySelectorAll('.mx-browser-filmstrip-item')).toHaveLength(4);
  });

  it('shows extension version mismatch alert and saves domain guard policy', async () => {
    const calls: Array<{ method: string; params: unknown }> = [];
    const mockClient = {
      call: vi.fn(async (method: string, params: unknown) => {
        calls.push({ method, params });
        if (method === 'computer/status') {
          return {
            ...baseStatus,
            config: {
              ...baseStatus.config,
              enabled: true,
              auto_takeover_sensitive: true,
              domain_denylist: ['*.chase.com'],
              domain_allowlist: ['github.com'],
            },
            browser: {
              internal_running: false,
              extension_connected: true,
              extension_clients: 1,
              view_source: 'browser',
              tabs: [],
              persistent_profile: true,
              profile_exists: false,
              extension_version: '0.1.0',
              expected_extension_version: '0.2.0',
              extension_version_mismatch: true,
            },
          };
        }
        return { ok: true };
      }),
    } as unknown as ModexWSClient;

    render(
      <ComputerUseTab
        t={t}
        connected={true}
        client={mockClient}
        computerSupported={true}
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('0.1.0');
      expect(screen.getByRole('alert').textContent).toContain('0.2.0');
    });

    const denyInput = screen.getByLabelText(t.computerDenylistLabel) as HTMLInputElement;
    fireEvent.change(denyInput, { target: { value: '*.chase.com, *.paypal.com' } });
    fireEvent.click(screen.getByRole('button', { name: t.computerGuardSaveBtn }));
    await waitFor(() => {
      expect(calls).toContainEqual({
        method: 'computer/config/set',
        params: {
          domain_denylist: ['*.chase.com', '*.paypal.com'],
          domain_allowlist: ['github.com'],
        },
      });
    });

    fireEvent.click(screen.getByRole('switch', { name: t.computerAutoTakeoverLabel }));
    await waitFor(() => {
      expect(calls).toContainEqual({
        method: 'computer/config/set',
        params: { auto_takeover_sensitive: false },
      });
    });

    fireEvent.click(screen.getByRole('button', { name: t.computerExtTabCloseClose }));
    await waitFor(() => {
      expect(calls).toContainEqual({
        method: 'computer/config/set',
        params: { extension_tab_close_action: 'close' },
      });
    });

    fireEvent.click(screen.getByRole('button', { name: t.computerExtReloadBtn }));
    await waitFor(() => {
      expect(calls).toContainEqual({
        method: 'computer/browser/reload_extension',
        params: {},
      });
    });
  });

  it('parses picked elements alongside browser targets and triggers pick without Take Over', () => {
    const el = parsePickedBrowserElement({
      id: 'pick-9',
      tab_id: 'ext:55',
      tag: 'button',
      role: 'button',
      name: 'Deploy now',
      selector: '#deploy-btn',
      text_excerpt: 'Deploy now',
      x: 240,
      y: 180,
      width: 120,
      height: 44,
      thumbnail_base64: 'AQID',
    });
    expect(el).not.toBeNull();
    const combined =
      `${appendPickedElementsBlock('Turn this green @tab:ext-55-app', [el!])}\n\n[Modex Browser Target]\n` +
      `- @tab:ext-55-app -> tab_id=ext:55 source=extension brand=chrome title="App" url=https://app.test`;
    const parsed = parseBrowserTargetBlock(combined);
    expect(parsed.cleanText).toBe('Turn this green');
    expect(parsed.tabs).toHaveLength(1);
    expect(parsed.pickedElements).toHaveLength(1);
    expect(parsed.pickedElements[0].selector).toBe('#deploy-btn');

    const onlyPicked = parseBrowserTargetBlock(appendPickedElementsBlock('Fix padding', [el!]));
    expect(onlyPicked.cleanText).toBe('Fix padding');
    expect(onlyPicked.tabs).toHaveLength(0);
    expect(onlyPicked.pickedElements).toHaveLength(1);

    const onPick = vi.fn().mockResolvedValue(null);
    const onInput = vi.fn().mockResolvedValue(null);
    render(
      <ComputerViewPane
        t={t}
        open={true}
        connected={true}
        widthPct={45}
        maximized={false}
        status={{
          ...baseStatus,
          config: { ...baseStatus.config, enabled: true },
          browser: {
            internal_running: false,
            extension_connected: true,
            extension_clients: 1,
            active_tab_id: 'ext:55',
            view_source: 'browser',
            persistent_profile: true,
            profile_exists: false,
            tabs: [
              {
                id: 'ext:55',
                source: 'extension',
                brand: 'chrome',
                slug: 'ext-55-app',
                marker: '@tab:ext-55-app',
                title: 'App',
                url: 'https://app.test',
                shared: true,
                attached: true,
                active: true,
              },
            ],
          },
        }}
        frame={{
          seq: 1,
          session_id: 'ext:55',
          mime_type: 'image/jpeg',
          width: 1280,
          height: 720,
          data_base64: 'AQID',
          byte_size: 3,
          timestamp_ms: 1,
        }}
        busy={false}
        error=""
        browserTakeover={false}
        onStartSandbox={vi.fn().mockResolvedValue(null)}
        onStopSandbox={vi.fn().mockResolvedValue(null)}
        onLaunchApp={vi.fn().mockResolvedValue(null)}
        onSetTakeover={vi.fn().mockResolvedValue(null)}
        onPanicStop={vi.fn().mockResolvedValue(null)}
        onSendInput={onInput}
        onClipboardGet={vi.fn().mockResolvedValue('')}
        onClipboardSet={vi.fn().mockResolvedValue(true)}
        onPickElement={onPick}
        onOpenSettings={vi.fn()}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: t.computerPickElement }));
    const img = screen.getByAltText(t.computerViewTitle) as HTMLImageElement;
    vi.spyOn(img, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: 0,
      left: 0,
      top: 0,
      right: 1000,
      bottom: 500,
      width: 1000,
      height: 500,
      toJSON: () => ({}),
    });
    fireEvent.click(img, { clientX: 250, clientY: 250 });
    expect(onPick).toHaveBeenCalledWith(250, 500, 'ext:55');
    expect(onInput).not.toHaveBeenCalled();
  });

  it('shows Share & View button for unshared extension tab and calls onAttachBrowserTab', () => {
    const onAttach = vi.fn().mockResolvedValue(undefined);
    render(
      <ComputerViewPane
        t={t}
        open={true}
        connected={true}
        widthPct={45}
        maximized={false}
        status={{
          config: {
            enabled: true,
            width: 1280,
            height: 720,
            idle_timeout_sec: 900,
            max_steps_per_turn: 60,
            rate_limit_per_sec: 6,
            use_window_manager: true,
            stream_max_fps: 6,
            stream_idle_fps: 1,
            stream_jpeg_quality: 68,
            max_frame_bytes: 153600,
          },
          diagnostics: { os: 'linux', ready: true, tools: [] },
          session: null,
          browser: {
            internal_running: false,
            extension_connected: true,
            extension_clients: 1,
            active_tab_id: 'ext:10',
            view_source: 'browser',
            persistent_profile: true,
            profile_exists: false,
            tabs: [
              {
                id: 'ext:10',
                source: 'extension',
                brand: 'chrome',
                slug: 'ext-10-new-tab',
                marker: '@tab:ext-10-new-tab',
                title: 'New Tab',
                url: 'https://example.test',
                shared: false,
                attached: false,
                active: true,
              },
            ],
          },
          recent_actions: [],
        }}
        frame={null}
        busy={false}
        error=""
        browserTakeover={false}
        onStartSandbox={vi.fn().mockResolvedValue(null)}
        onStopSandbox={vi.fn().mockResolvedValue(null)}
        onLaunchApp={vi.fn().mockResolvedValue(null)}
        onSetTakeover={vi.fn().mockResolvedValue(null)}
        onPanicStop={vi.fn().mockResolvedValue(null)}
        onSendInput={vi.fn().mockResolvedValue(null)}
        onClipboardGet={vi.fn().mockResolvedValue('')}
        onClipboardSet={vi.fn().mockResolvedValue(true)}
        onAttachBrowserTab={onAttach}
        onOpenSettings={vi.fn()}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
      />,
    );

    expect(screen.getByText(t.computerBrowserTabNotSharedTitle)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.computerBrowserShareAndView }));
    expect(onAttach).toHaveBeenCalledWith('ext:10');
  });

  it('scopes live browser preview to browser-using turns and dismisses on stop/freeze/detach', () => {
    const liveStatus: ComputerUseStatus = {
      ...baseStatus,
      browser: {
        internal_running: false,
        extension_connected: true,
        extension_clients: 1,
        active_tab_id: 'ext:42',
        view_source: 'browser',
        persistent_profile: true,
        profile_exists: false,
        tabs: [
          {
            id: 'ext:42',
            source: 'extension',
            brand: 'chrome',
            slug: 'ext-42-gh',
            marker: '@tab:ext-42-gh',
            title: 'GitHub',
            url: 'https://github.com',
            shared: true,
            attached: true,
            active: true,
          },
        ],
      },
    };
    const act: ComputerUseAction = {
      seq: 1,
      session_id: 'ext:42',
      actor: 'agent',
      kind: 'observe',
      x: -1,
      y: -1,
      summary: 'observe GitHub',
      thumbnail_base64: 'AQID',
      timestamp_ms: 5_000,
    };
    expect(resolveLiveBrowserPreview(liveStatus, null, [act], 1_000, false)).toBeNull();
    expect(resolveLiveBrowserPreview(liveStatus, null, [act], 1_000, true)).not.toBeNull();
    expect(
      resolveLiveBrowserPreview(
        { ...liveStatus, browser: { ...liveStatus.browser!, frozen: true } },
        null,
        [act],
        1_000,
        true,
      ),
    ).toBeNull();
    expect(
      resolveLiveBrowserPreview(
        {
          ...liveStatus,
          browser: {
            ...liveStatus.browser!,
            tabs: liveStatus.browser!.tabs.map((tb) => ({ ...tb, shared: false, attached: false })),
          },
        },
        null,
        [act],
        1_000,
        true,
      ),
    ).toBeNull();
    expect(
      resolveLiveBrowserPreview(
        liveStatus,
        null,
        [act, { ...act, seq: 2, kind: 'panic_stop', timestamp_ms: 6_000 }],
        1_000,
        true,
      ),
    ).toBeNull();
    expect(isBrowserTabStreamable({ ...liveStatus.browser!.tabs[0], shared: false, attached: false })).toBe(false);
  });

  it('controls Chrome tab close button visibility and labels per extension_tab_close_action', () => {
    expect(normalizeExtensionTabCloseAction(undefined)).toBe('detach');
    expect(normalizeExtensionTabCloseAction('CLOSE')).toBe('close');
    expect(normalizeExtensionTabCloseAction('bogus')).toBe('detach');

    const unsharedExt = { source: 'extension' as const, shared: false, attached: false };
    const sharedExt = { source: 'extension' as const, shared: true, attached: false };
    const internalTab = { source: 'internal' as const, shared: false, attached: false };
    expect(shouldShowBrowserTabCloseButton(unsharedExt, 'detach')).toBe(false);
    expect(shouldShowBrowserTabCloseButton(sharedExt, 'detach')).toBe(true);
    expect(shouldShowBrowserTabCloseButton(internalTab, 'detach')).toBe(true);
    expect(shouldShowBrowserTabCloseButton(unsharedExt, 'close')).toBe(true);

    const tabs = [
      {
        id: 'ext:10',
        source: 'extension' as const,
        brand: 'chrome',
        slug: 'ext-10-unshared',
        marker: '@tab:ext-10-unshared',
        title: 'Unshared',
        url: 'https://unshared.test',
        shared: false,
        attached: false,
        active: true,
      },
      {
        id: 'ext:11',
        source: 'extension' as const,
        brand: 'chrome',
        slug: 'ext-11-shared',
        marker: '@tab:ext-11-shared',
        title: 'Shared',
        url: 'https://shared.test',
        shared: true,
        attached: true,
        active: false,
      },
      {
        id: 'int:1',
        source: 'internal' as const,
        brand: 'internal',
        slug: 'int-1-docs',
        marker: '@tab:int-1-docs',
        title: 'Docs',
        url: 'https://docs.test',
        shared: true,
        attached: true,
        active: false,
      },
    ];
    const baseProps = {
      t,
      open: true,
      connected: true,
      widthPct: 45,
      maximized: false,
      viewSource: 'browser' as const,
      frame: null,
      busy: false,
      error: '',
      browserTakeover: false,
      onStartSandbox: vi.fn().mockResolvedValue(null),
      onStopSandbox: vi.fn().mockResolvedValue(null),
      onLaunchApp: vi.fn().mockResolvedValue(null),
      onSetTakeover: vi.fn().mockResolvedValue(null),
      onPanicStop: vi.fn().mockResolvedValue(null),
      onSendInput: vi.fn().mockResolvedValue(null),
      onClipboardGet: vi.fn().mockResolvedValue(''),
      onClipboardSet: vi.fn().mockResolvedValue(true),
      onCloseBrowserTab: vi.fn().mockResolvedValue(null),
      onOpenSettings: vi.fn(),
      onToggleMaximize: vi.fn(),
      onClosePane: vi.fn(),
    };

    const { rerender } = render(
      <ComputerViewPane
        {...baseProps}
        status={{
          ...baseStatus,
          config: { ...baseStatus.config, enabled: true, extension_tab_close_action: 'detach' },
          browser: {
            internal_running: true,
            extension_connected: true,
            extension_clients: 1,
            active_tab_id: 'ext:10',
            view_source: 'browser',
            persistent_profile: true,
            profile_exists: false,
            tabs,
          },
          recent_actions: [],
        }}
      />,
    );
    expect(screen.queryByRole('button', { name: /ext-10-unshared/ })).toBeNull();
    expect(screen.getByRole('button', { name: `${t.computerTabStopSharing} ext-11-shared` })).toBeTruthy();
    expect(screen.getByRole('button', { name: `${t.computerTabClose} int-1-docs` })).toBeTruthy();

    rerender(
      <ComputerViewPane
        {...baseProps}
        status={{
          ...baseStatus,
          config: { ...baseStatus.config, enabled: true, extension_tab_close_action: 'close' },
          browser: {
            internal_running: true,
            extension_connected: true,
            extension_clients: 1,
            active_tab_id: 'ext:10',
            view_source: 'browser',
            persistent_profile: true,
            profile_exists: false,
            tabs,
          },
          recent_actions: [],
        }}
      />,
    );
    expect(screen.getByRole('button', { name: `${t.computerTabClose} ext-10-unshared` })).toBeTruthy();
    expect(screen.getByRole('button', { name: `${t.computerTabClose} ext-11-shared` })).toBeTruthy();
    expect(screen.getByRole('button', { name: `${t.computerTabClose} int-1-docs` })).toBeTruthy();
    expect(isComputerUseToolText('mcp__modex-computer__browser_batch')).toBe(true);
  });
});
