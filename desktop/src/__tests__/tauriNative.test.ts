import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  isExternalHttpUrl,
  isNewChatDeepLink,
  openExternalUrl,
  parseNotificationOpenUri,
} from '../lib/tauriNative';

describe('tauriNative helpers', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('allows only http/https URLs in openExternalUrl web fallback', async () => {
    const openSpy = vi.spyOn(window, 'open').mockReturnValue(null);

    expect(isExternalHttpUrl('https://modex.io.vn/docs')).toBe(true);
    expect(isExternalHttpUrl('http://127.0.0.1:3000/test')).toBe(true);
    expect(isExternalHttpUrl('#section-heading')).toBe(false);
    expect(isExternalHttpUrl('/relative/path')).toBe(false);
    expect(isExternalHttpUrl('javascript:alert(1)')).toBe(false);

    expect(await openExternalUrl('https://modex.io.vn/docs')).toBe(true);
    expect(openSpy).toHaveBeenCalledWith('https://modex.io.vn/docs', '_blank', 'noopener,noreferrer');

    expect(await openExternalUrl('http://127.0.0.1:3000/test')).toBe(true);

    openSpy.mockClear();
    expect(await openExternalUrl('javascript:alert(1)')).toBe(false);
    expect(await openExternalUrl('file:///etc/passwd')).toBe(false);
    expect(await openExternalUrl('data:text/html,<script>alert(1)</script>')).toBe(false);
    expect(await openExternalUrl('not-a-url')).toBe(false);
    expect(openSpy).not.toHaveBeenCalled();
  });

  it('parses valid modex://open notification URIs and rejects invalid ones', () => {
    expect(parseNotificationOpenUri('modex://open?host=local&thread=cx-1&decision=d-9')).toEqual({
      host_id: 'local',
      thread_id: 'cx-1',
      orch_run_id: undefined,
      decision_id: 'd-9',
    });
    expect(parseNotificationOpenUri('modex://open?host=vps-1&orch_run=run-42')).toEqual({
      host_id: 'vps-1',
      thread_id: undefined,
      orch_run_id: 'run-42',
      decision_id: undefined,
    });
    expect(parseNotificationOpenUri('modex://open?')).toBeNull();
    expect(parseNotificationOpenUri('modex://pair/v1?h=1.2.3.4')).toBeNull();
    expect(parseNotificationOpenUri('https://evil.example/?host=local')).toBeNull();
    expect(parseNotificationOpenUri(`modex://open?host=${'a'.repeat(520)}`)).toBeNull();
  });

  it('matches only modex://new-chat deep links safely', () => {
    expect(isNewChatDeepLink('modex://new-chat')).toBe(true);
    expect(isNewChatDeepLink('MODEX://NEW-CHAT')).toBe(true);
    expect(isNewChatDeepLink('  modex://new-chat/  ')).toBe(true);
    expect(isNewChatDeepLink('modex://new-chat?  ')).toBe(true);
    expect(isNewChatDeepLink('modex://new-chat/?source=tray')).toBe(true);

    expect(isNewChatDeepLink('')).toBe(false);
    expect(isNewChatDeepLink('modex://open?host=local&thread=cx-1')).toBe(false);
    expect(isNewChatDeepLink('modex://open?thread=new-chat')).toBe(false);
    expect(isNewChatDeepLink('modex://new-chat-evil')).toBe(false);
    expect(isNewChatDeepLink('modex://new-chat.evil.example')).toBe(false);
    expect(isNewChatDeepLink('modex://new-chat/extra')).toBe(false);
    expect(isNewChatDeepLink('modex://new-chat:8080')).toBe(false);
    expect(isNewChatDeepLink('modex://user@new-chat')).toBe(false);
    expect(isNewChatDeepLink('modex://new-chat\\evil')).toBe(false);
    expect(isNewChatDeepLink('modex://new-chat\nbad')).toBe(false);
    expect(isNewChatDeepLink('modex:new-chat')).toBe(false);
    expect(isNewChatDeepLink('https://new-chat')).toBe(false);
    expect(isNewChatDeepLink(`modex://new-chat?pad=${'a'.repeat(520)}`)).toBe(false);
  });
});
