import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useCallback, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ChatTranscript } from '../components/ChatTranscript';
import { Composer } from '../components/Composer';
import * as MarkdownView from '../components/MarkdownView';
import { stringsFor } from '../i18n/strings';
import type { ChatMessage } from '../lib/types';

const EN = stringsFor('en');

function makeComposerProps(overrides: Partial<React.ComponentProps<typeof Composer>> = {}): React.ComponentProps<typeof Composer> {
  return {
    t: EN,
    client: null,
    activeThreadId: 't-1',
    activeAgent: 'codex',
    agents: [{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }],
    workspace: '/repo',
    models: [],
    activeModel: '',
    activeEffort: '',
    activeMode: 'default',
    availableModes: ['default', 'plan'],
    modeOptions: [],
    thoughtOptions: [],
    plannerOption: null,
    executorOption: null,
    permissionState: null,
    activeTurnId: '',
    turnStartedAt: 0,
    pendingTurn: false,
    stoppingTurn: false,
    draftText: '',
    attachments: [],
    slashCommands: [],
    onChangeDraft: vi.fn(),
    onChangeAttachments: vi.fn(),
    onSend: vi.fn(),
    onInterrupt: vi.fn(),
    onChangeModel: vi.fn(),
    onChangeEffort: vi.fn(),
    onChangeMode: vi.fn(),
    onChangeOption: vi.fn(),
    onLoadPermissions: vi.fn(),
    onChangePermissionProfile: vi.fn(),
    onChangeDetail: vi.fn(),
    onToggleTerminal: vi.fn(),
    onToggleInspector: vi.fn(),
    onOpenSettings: vi.fn(),
    onPreviewImage: vi.fn(),
    onToast: vi.fn(),
    ...overrides,
  };
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('Composer performance & Vietnamese IME guards', () => {
  it('guards Vietnamese IME composition from premature Enter submit or mid-composition sync', () => {
    vi.useFakeTimers();
    const onChangeDraft = vi.fn();
    const onSend = vi.fn();
    render(<Composer {...makeComposerProps({ onChangeDraft, onSend })} />);
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;

    fireEvent.compositionStart(textarea);
    fireEvent.change(textarea, { target: { value: 'tieng' } });
    fireEvent.change(textarea, { target: { value: 'tiếng' } });
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(textarea.value).toBe('tiếng');
    expect(onChangeDraft).not.toHaveBeenCalled();

    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSend).not.toHaveBeenCalled();

    // Even keyCode 229 (WebKitGTK IME processing) blocks submit.
    fireEvent.compositionEnd(textarea, { target: { value: 'tiếng' } });
    fireEvent.keyDown(textarea, { key: 'Enter', keyCode: 229 });
    expect(onSend).not.toHaveBeenCalled();

    // Once composition ends, Enter flushes and sends the exact final text.
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onChangeDraft).toHaveBeenCalledWith('tiếng');
    expect(onSend).toHaveBeenCalledWith('tiếng');
  });

  it('debounces draft sync, flushes outgoing thread on switch, and accepts external draft updates', () => {
    vi.useFakeTimers();
    const thread1Sync = vi.fn();
    const thread2Sync = vi.fn();

    const { rerender } = render(
      <Composer {...makeComposerProps({ activeThreadId: 't-1', draftText: '', onChangeDraft: thread1Sync })} />,
    );
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;

    fireEvent.change(textarea, { target: { value: 'x' } });
    fireEvent.change(textarea, { target: { value: 'xin' } });
    fireEvent.change(textarea, { target: { value: 'xin chào' } });
    expect(textarea.value).toBe('xin chào');
    expect(thread1Sync).not.toHaveBeenCalled();

    // Switching threads before debounce expires flushes outgoing draft into thread 1's handler.
    rerender(
      <Composer {...makeComposerProps({ activeThreadId: 't-2', draftText: '', onChangeDraft: thread2Sync })} />,
    );
    expect(thread1Sync).toHaveBeenCalledTimes(1);
    expect(thread1Sync).toHaveBeenCalledWith('xin chào');
    expect(textarea.value).toBe('');

    // External draft insertion (e.g. @mention) updates local textarea value immediately.
    rerender(
      <Composer {...makeComposerProps({ activeThreadId: 't-2', draftText: '@App.tsx ', onChangeDraft: thread2Sync })} />,
    );
    expect(textarea.value).toBe('@App.tsx ');

    // After debounce window, typed text syncs to store.
    fireEvent.change(textarea, { target: { value: '@App.tsx check' } });
    expect(thread2Sync).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(thread2Sync).toHaveBeenCalledWith('@App.tsx check');
  });

  it('does not re-render ChatTranscript / MarkdownChunk when typing updates unrelated parent state', () => {
    const mdSpy = vi.spyOn(MarkdownView, 'useModexMarkdownComponents');
    const messages: ChatMessage[] = [
      {
        id: 'm1',
        role: 'assistant',
        text: 'Hello **world** with [README.md](file:///repo/README.md).',
        attachments: [],
        tools: [],
        createdAt: 1,
      },
    ];

    function Harness() {
      const [typing, setTyping] = useState('');
      const onLoadOlder = useCallback(() => undefined, []);
      const onPreviewImage = useCallback(() => undefined, []);
      const onOpenFileLink = useCallback(() => undefined, []);
      return (
        <div>
          <input aria-label="typing" value={typing} onChange={(e) => setTyping(e.target.value)} />
          <ChatTranscript
            t={EN}
            threadId="t-1"
            messages={messages}
            loadingThread={false}
            historyCursor={null}
            detail="vibe"
            client={null}
            onLoadOlder={onLoadOlder}
            onPreviewImage={onPreviewImage}
            onOpenFileLink={onOpenFileLink}
          />
        </div>
      );
    }

    render(<Harness />);
    const initialCalls = mdSpy.mock.calls.length;
    expect(initialCalls).toBeGreaterThan(0);

    const input = screen.getByLabelText('typing');
    fireEvent.change(input, { target: { value: 'a' } });
    fireEvent.change(input, { target: { value: 'ab' } });
    fireEvent.change(input, { target: { value: 'abc' } });

    expect(mdSpy.mock.calls.length).toBe(initialCalls);
  });
});
