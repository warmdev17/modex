import { describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import * as bridgeConfig from '../lib/bridgeConfig';
import { useModexStore } from '../state/useModexStore';

type RpcHandler = (method: string, params: Record<string, unknown>) => { error?: string; result?: unknown };

async function setupHook(rpcHandler: RpcHandler) {
  const calls: Array<{ method: string; params: Record<string, unknown> }> = [];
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
      const msg = JSON.parse(raw) as { type: string; id?: number; method?: string; params?: Record<string, unknown> };
      if (msg.type === 'auth') {
        queueMicrotask(() => {
          this.onmessage?.({
            data: JSON.stringify({
              type: 'auth_ok',
              connected: true,
              host_id: 'local',
              host_name: 'This computer',
              host_transport: 'local',
              workspace: '/repo/modex',
            }),
          });
        });
        return;
      }
      if (msg.type === 'rpc' && typeof msg.id === 'number') {
        const method = msg.method || '';
        const params = msg.params ?? {};
        calls.push({ method, params });
        let reply: { error?: string; result?: unknown };
        if (method === 'agents/list') {
          reply = {
            result: {
              data: [
                {
                  id: 'codex',
                  label: 'Codex',
                  ready: true,
                  capabilities: ['takeover', 'permission_profiles'],
                },
              ],
            },
          };
        } else if (method === 'projects/list') {
          reply = { result: { data: [{ id: 'p1', name: 'Modex', root: '/repo/modex' }] } };
        } else if (method === 'threads/list') {
          reply = {
            result: {
              data: [
                {
                  id: 'cx-1',
                  agent: 'codex',
                  name: 'Codex Chat',
                  workspace: '/repo/modex',
                  updated_at_ms: 100,
                },
              ],
            },
          };
        } else if (method === 'models/list') {
          reply = { result: { data: [{ id: 'gpt-5', name: 'GPT-5', is_default: true }] } };
        } else if (method === 'decisions/list' || method === 'threads/commands') {
          reply = { result: { data: [] } };
        } else {
          reply = rpcHandler(method, params);
        }
        queueMicrotask(() => {
          if (reply.error) {
            this.onmessage?.({
              data: JSON.stringify({ type: 'rpc_err', id: msg.id, error: reply.error }),
            });
          } else {
            this.onmessage?.({
              data: JSON.stringify({ type: 'rpc_res', id: msg.id, result: reply.result ?? {} }),
            });
          }
        });
      }
    });
    close = vi.fn();
    constructor() {
      queueMicrotask(() => this.onopen?.());
    }
  }

  vi.stubGlobal('WebSocket', MockWebSocket as unknown as typeof WebSocket);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      if (input.endsWith('/api/hosts')) {
        return new Response(
          JSON.stringify({ active_host_id: 'local', active_host_name: 'This computer', hosts: [] }),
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

  const hook = renderHook(() => useModexStore());
  await waitFor(() => expect(hook.result.current.sessions.length).toBe(1));

  const teardown = () => {
    hook.unmount();
    spyCfg.mockRestore();
    vi.stubGlobal('WebSocket', origWS);
    vi.stubGlobal('fetch', origFetch);
    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      writable: true,
      value: origMatchMedia,
    });
  };

  return { ...hook, calls, teardown };
}

describe('Desktop Codex unloaded-thread auto-resume', () => {
  it('auto-resumes once on openThread when thread.status is notLoaded and hydrates status/permissions', async () => {
    let resumed = false;
    const ctx = await setupHook((method) => {
      if (method === 'threads/read') {
        return {
          result: {
            thread: { id: 'cx-1', agent: 'codex', status: { type: 'notLoaded' } },
            messages: [],
          },
        };
      }
      if (method === 'threads/resume') {
        resumed = true;
        return {
          result: {
            thread: { id: 'cx-1', agent: 'codex' },
            model: 'gpt-5-codex',
            collaboration_mode: 'plan',
            effort: 'high',
            permission_profile: ':workspace-write',
          },
        };
      }
      if (method === 'threads/status') {
        if (!resumed) return { error: 'session_not_owned: reload session' };
        return {
          result: {
            session: {
              thread: { id: 'cx-1', model: 'gpt-5-codex' },
              model: 'gpt-5-codex',
              collaboration_mode: 'plan',
              effort: 'high',
            },
          },
        };
      }
      if (method === 'threads/permissions') {
        if (!resumed) return { error: 'session_not_owned: reload session' };
        return {
          result: {
            permission_profile: ':workspace-write',
            profiles: [{ id: ':workspace-write', label: 'Workspace write', allowed: true }],
          },
        };
      }
      return { result: {} };
    });

    try {
      await act(async () => {
        await ctx.result.current.openThread('cx-1', { agent: 'codex', workspace: '/repo/modex' });
      });

      await waitFor(() => expect(ctx.result.current.loadingUsage).toBe(false));
      await waitFor(() => expect(ctx.result.current.permissionState?.profiles.length).toBe(1));

      expect(ctx.calls.filter((c) => c.method === 'threads/resume').length).toBe(1);
      expect(ctx.result.current.activeModel).toBe('gpt-5-codex');
      expect(ctx.result.current.activeMode).toBe('plan');
      expect(ctx.result.current.activeEffort).toBe('high');
      expect(ctx.result.current.permissionState?.profile).toBe(':workspace-write');
      expect(ctx.result.current.takeoverPrompt).toBeNull();
    } finally {
      ctx.teardown();
    }
  });

  it('auto-resumes once and retries threads/status when status reports session_not_owned', async () => {
    let statusCalls = 0;
    const ctx = await setupHook((method) => {
      if (method === 'threads/read') {
        return { result: { thread: { id: 'cx-1', agent: 'codex' }, messages: [] } };
      }
      if (method === 'threads/status') {
        statusCalls++;
        if (statusCalls === 1) return { error: 'session_not_owned: reload session' };
        return {
          result: {
            session: { thread: { id: 'cx-1' }, model: 'gpt-5-resumed', collaboration_mode: 'default', effort: 'medium' },
          },
        };
      }
      if (method === 'threads/resume') {
        return { result: { thread: { id: 'cx-1' }, model: 'gpt-5-resumed' } };
      }
      if (method === 'threads/permissions') {
        return { result: { profiles: [] } };
      }
      return { result: {} };
    });

    try {
      await act(async () => {
        await ctx.result.current.openThread('cx-1', { agent: 'codex', workspace: '/repo/modex' });
      });

      await waitFor(() => expect(ctx.result.current.loadingUsage).toBe(false));
      expect(ctx.calls.filter((c) => c.method === 'threads/resume').length).toBe(1);
      expect(statusCalls).toBe(2);
      expect(ctx.result.current.activeModel).toBe('gpt-5-resumed');
      expect(ctx.result.current.activeEffort).toBe('medium');
    } finally {
      ctx.teardown();
    }
  });

  it('auto-resumes and retries turn/start once when Codex returns thread_not_found', async () => {
    let turnCalls = 0;
    const ctx = await setupHook((method) => {
      if (method === 'threads/read') {
        return { result: { thread: { id: 'cx-1', agent: 'codex' }, messages: [] } };
      }
      if (method === 'threads/status') {
        return { result: { session: { thread: { id: 'cx-1' }, model: 'gpt-5' } } };
      }
      if (method === 'threads/permissions') {
        return { result: { profiles: [] } };
      }
      if (method === 'threads/resume') {
        return { result: { thread: { id: 'cx-1' }, model: 'gpt-5' } };
      }
      if (method === 'turn/start') {
        turnCalls++;
        if (turnCalls === 1) return { error: 'Codex request failed: thread_not_found' };
        return { result: { turn: { id: 'turn-42', status: 'inProgress' } } };
      }
      return { result: {} };
    });

    try {
      await act(async () => {
        await ctx.result.current.openThread('cx-1', { agent: 'codex', workspace: '/repo/modex' });
      });
      await waitFor(() => expect(ctx.result.current.loadingUsage).toBe(false));

      act(() => {
        ctx.result.current.setDraftText('hello after idle');
      });
      await act(async () => {
        await ctx.result.current.sendPrompt();
      });

      expect(turnCalls).toBe(2);
      expect(ctx.calls.filter((c) => c.method === 'threads/resume').length).toBe(1);
      expect(ctx.result.current.activeTurnId).toBe('turn-42');
      expect(ctx.result.current.messages.some((m) => m.role === 'user' && m.text === 'hello after idle')).toBe(true);
      expect(ctx.result.current.draftText).toBe('');
      expect(ctx.result.current.takeoverPrompt).toBeNull();
    } finally {
      ctx.teardown();
    }
  });

  it('rolls back draft and shows takeoverPrompt when resume fails with active_writer on turn/start', async () => {
    const ctx = await setupHook((method) => {
      if (method === 'threads/read') {
        return { result: { thread: { id: 'cx-1', agent: 'codex' }, messages: [] } };
      }
      if (method === 'threads/status') {
        return { result: { session: { thread: { id: 'cx-1' }, model: 'gpt-5' } } };
      }
      if (method === 'threads/permissions') {
        return { result: { profiles: [] } };
      }
      if (method === 'turn/start') {
        return { error: 'Codex request failed: thread_not_found' };
      }
      if (method === 'threads/resume') {
        return { error: 'Codex request failed: active_writer' };
      }
      return { result: {} };
    });

    try {
      await act(async () => {
        await ctx.result.current.openThread('cx-1', { agent: 'codex', workspace: '/repo/modex' });
      });
      await waitFor(() => expect(ctx.result.current.loadingUsage).toBe(false));

      act(() => {
        ctx.result.current.setDraftText('keep my draft');
      });
      await act(async () => {
        await ctx.result.current.sendPrompt();
      });

      expect(ctx.result.current.messages.some((m) => m.text === 'keep my draft')).toBe(false);
      expect(ctx.result.current.draftText).toBe('keep my draft');
      expect(ctx.result.current.activeTurnId).toBe('');
      expect(ctx.result.current.pendingTurn).toBe(false);
      expect(ctx.result.current.takeoverPrompt?.reason).toContain('active_writer');
    } finally {
      ctx.teardown();
    }
  });

  it('auto-resumes and retries threads/mode once when mode switch returns session_not_owned', async () => {
    let modeCalls = 0;
    const ctx = await setupHook((method) => {
      if (method === 'threads/read') {
        return { result: { thread: { id: 'cx-1', agent: 'codex' }, messages: [] } };
      }
      if (method === 'threads/status') {
        return { result: { session: { thread: { id: 'cx-1' }, model: 'gpt-5', collaboration_mode: 'default' } } };
      }
      if (method === 'threads/permissions') {
        return { result: { profiles: [] } };
      }
      if (method === 'threads/resume') {
        return { result: { thread: { id: 'cx-1' }, model: 'gpt-5' } };
      }
      if (method === 'threads/mode') {
        modeCalls++;
        if (modeCalls === 1) return { error: 'session_not_owned: reload session' };
        return { result: { collaboration_mode: 'plan' } };
      }
      return { result: {} };
    });

    try {
      await act(async () => {
        await ctx.result.current.openThread('cx-1', { agent: 'codex', workspace: '/repo/modex' });
      });
      await waitFor(() => expect(ctx.result.current.loadingUsage).toBe(false));

      await act(async () => {
        await ctx.result.current.changeMode('plan');
      });

      expect(modeCalls).toBe(2);
      expect(ctx.calls.filter((c) => c.method === 'threads/resume').length).toBe(1);
      expect(ctx.result.current.activeMode).toBe('plan');
      expect(ctx.result.current.takeoverPrompt).toBeNull();
    } finally {
      ctx.teardown();
    }
  });
});
