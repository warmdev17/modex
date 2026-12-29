import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ComputerViewPane } from '../components/ComputerViewPane';
import { ComputerUseTab } from '../components/settings/ComputerUseTab';
import { stringsFor } from '../i18n/strings';
import { mapClientPointToNorm, type ComputerUseStatus } from '../lib/computerUse';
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

    // Actions drawer renders red-dot thumbnail card.
    fireEvent.click(screen.getByRole('button', { name: /Actions \(1\)/i }));
    expect(screen.getByAltText('click (500, 500)')).toBeTruthy();
  });
});
