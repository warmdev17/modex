import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Composer } from '../components/Composer';
import { stringsFor } from '../i18n/strings';
import {
  appendVoiceTranscript,
  loadVoiceLangPref,
  nextVoiceLangPref,
  resolveSpeechLocale,
  saveVoiceLangPref,
  type SpeechRecognitionErrorEventLike,
  type SpeechRecognitionEventLike,
} from '../lib/speech';

const EN = stringsFor('en');
const VI = stringsFor('vi');

class MockSpeechRecognition {
  static instances: MockSpeechRecognition[] = [];
  lang = '';
  continuous = false;
  interimResults = false;
  maxAlternatives = 1;
  onresult: ((ev: SpeechRecognitionEventLike) => void) | null = null;
  onerror: ((ev: SpeechRecognitionErrorEventLike) => void) | null = null;
  onend: (() => void) | null = null;
  start = vi.fn();
  stop = vi.fn();
  abort = vi.fn();

  constructor() {
    MockSpeechRecognition.instances.push(this);
  }

  emitResult(parts: Array<{ transcript: string; isFinal: boolean }>, resultIndex = 0) {
    const results = parts.map((p) => Object.assign([{ transcript: p.transcript }], { isFinal: p.isFinal, length: 1 }));
    this.onresult?.({ resultIndex, results });
  }

  emitError(error: string) {
    this.onerror?.({ error });
  }

  emitEnd() {
    this.onend?.();
  }
}

function makeComposerProps(overrides: Partial<React.ComponentProps<typeof Composer>> = {}): React.ComponentProps<typeof Composer> {
  return {
    t: EN,
    lang: 'en',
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

function setSpeechCtor(ctor: unknown) {
  Object.defineProperty(window, 'SpeechRecognition', {
    value: ctor,
    writable: true,
    configurable: true,
  });
  Object.defineProperty(window, 'webkitSpeechRecognition', {
    value: undefined,
    writable: true,
    configurable: true,
  });
}

const memoryStorage = new Map<string, string>();

beforeEach(() => {
  memoryStorage.clear();
  const storageStub = {
    getItem: (key: string) => memoryStorage.get(key) ?? null,
    setItem: (key: string, value: string) => {
      memoryStorage.set(key, String(value));
    },
    removeItem: (key: string) => {
      memoryStorage.delete(key);
    },
    clear: () => {
      memoryStorage.clear();
    },
    key: (index: number) => Array.from(memoryStorage.keys())[index] ?? null,
    get length() {
      return memoryStorage.size;
    },
  };
  vi.stubGlobal('localStorage', storageStub);
});

afterEach(() => {
  cleanup();
  MockSpeechRecognition.instances = [];
  memoryStorage.clear();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  setSpeechCtor(undefined);
  vi.restoreAllMocks();
});

describe('speech helpers', () => {
  it('appends voice transcripts cleanly with whitespace and newline preservation', () => {
    expect(appendVoiceTranscript('', 'xin chào')).toBe('xin chào');
    expect(appendVoiceTranscript('   ', '  xin chào  ')).toBe('xin chào');
    expect(appendVoiceTranscript('fix bug', 'login page')).toBe('fix bug login page');
    expect(appendVoiceTranscript('fix bug ', 'login page')).toBe('fix bug login page');
    expect(appendVoiceTranscript('line 1\n', 'line 2')).toBe('line 1\nline 2');
    expect(appendVoiceTranscript('keep me', '   ')).toBe('keep me');
  });

  it('resolves locale and cycles persisted preference', () => {
    expect(resolveSpeechLocale('vi', 'auto', 'en-US')).toBe('vi-VN');
    expect(resolveSpeechLocale('en', 'auto', 'fr-FR')).toBe('fr-FR');
    expect(resolveSpeechLocale('en', 'auto', '')).toBe('en-US');
    expect(resolveSpeechLocale('en', 'vi-VN', 'en-US')).toBe('vi-VN');
    expect(resolveSpeechLocale('vi', 'en-US', 'vi-VN')).toBe('en-US');

    expect(nextVoiceLangPref('auto')).toBe('vi-VN');
    expect(nextVoiceLangPref('vi-VN')).toBe('en-US');
    expect(nextVoiceLangPref('en-US')).toBe('auto');

    saveVoiceLangPref('vi-VN');
    expect(loadVoiceLangPref()).toBe('vi-VN');
  });
});

describe('Composer voice dictation', () => {
  it('starts in vi-VN when app language is vi, renders interim text without mutating draft, and appends final text', () => {
    setSpeechCtor(MockSpeechRecognition);
    const onChangeDraft = vi.fn();
    render(<Composer {...makeComposerProps({ t: VI, lang: 'vi', onChangeDraft })} />);

    const micBtn = screen.getByRole('button', { name: VI.voiceDictate });
    fireEvent.click(micBtn);

    expect(MockSpeechRecognition.instances).toHaveLength(1);
    const rec = MockSpeechRecognition.instances[0];
    expect(rec.lang).toBe('vi-VN');
    expect(rec.continuous).toBe(true);
    expect(rec.interimResults).toBe(true);
    expect(rec.start).toHaveBeenCalledTimes(1);

    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;
    act(() => {
      rec.emitResult([{ transcript: 'đang nói thử', isFinal: false }]);
    });
    expect(screen.getByText('đang nói thử')).toBeTruthy();
    expect(textarea.value).toBe('');
    expect(onChangeDraft).not.toHaveBeenCalled();

    act(() => {
      rec.emitResult([{ transcript: 'sửa nút đăng nhập', isFinal: true }]);
    });
    expect(textarea.value).toBe('sửa nút đăng nhập');
    expect(onChangeDraft).toHaveBeenCalledWith('sửa nút đăng nhập');
  });

  it('cycles language chip and restarts recognition with the new locale after hardware release delay', () => {
    vi.useFakeTimers();
    setSpeechCtor(MockSpeechRecognition);
    render(<Composer {...makeComposerProps()} />);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    expect(MockSpeechRecognition.instances).toHaveLength(1);
    const first = MockSpeechRecognition.instances[0];

    fireEvent.click(screen.getByRole('button', { name: `${EN.voiceLangCycleHint}: ${EN.voiceLangAuto}` }));
    expect(first.abort).toHaveBeenCalledTimes(1);
    expect(loadVoiceLangPref()).toBe('vi-VN');
    // Rapid second click before timer fires advances again to en-US cleanly.
    act(() => {
      vi.advanceTimersByTime(70);
    });
    expect(MockSpeechRecognition.instances).toHaveLength(2);
    expect(MockSpeechRecognition.instances[1].lang).toBe('vi-VN');
    vi.useRealTimers();
  });

  it('deduplicates cumulative final results when resultIndex is omitted or 0', () => {
    setSpeechCtor(MockSpeechRecognition);
    const onChangeDraft = vi.fn();
    render(<Composer {...makeComposerProps({ onChangeDraft })} />);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];

    act(() => {
      rec.onresult?.({
        results: [Object.assign([{ transcript: 'hello' }], { isFinal: true, length: 1 })],
      });
      rec.onresult?.({
        resultIndex: 0,
        results: [
          Object.assign([{ transcript: 'hello' }], { isFinal: true, length: 1 }),
          Object.assign([{ transcript: 'world' }], { isFinal: true, length: 1 }),
        ],
      });
    });

    expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe('hello world');
    expect(onChangeDraft).toHaveBeenLastCalledWith('hello world');
  });

  it('queues final voice text during active IME composition and flushes on compositionEnd', () => {
    setSpeechCtor(MockSpeechRecognition);
    const onChangeDraft = vi.fn();
    render(<Composer {...makeComposerProps({ onChangeDraft })} />);

    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;
    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];

    fireEvent.compositionStart(textarea);
    fireEvent.change(textarea, { target: { value: 'tiếng' } });
    act(() => {
      rec.emitResult([{ transcript: 'việt', isFinal: true }]);
    });
    // Mid-composition draft must not be overwritten.
    expect(textarea.value).toBe('tiếng');
    expect(onChangeDraft).not.toHaveBeenCalled();

    fireEvent.compositionEnd(textarea, { target: { value: 'tiếng' } });
    expect(textarea.value).toBe('tiếng việt');
    expect(onChangeDraft).toHaveBeenCalledWith('tiếng việt');
  });

  it('suppresses error toast during stopDictation and falls back to cancel on timeout or second Stop click', () => {
    vi.useFakeTimers();
    setSpeechCtor(MockSpeechRecognition);
    const onToast = vi.fn();
    render(<Composer {...makeComposerProps({ onToast })} />);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];

    fireEvent.click(screen.getAllByRole('button', { name: EN.voiceStop })[0]);
    expect(rec.stop).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('status').textContent).toBe(EN.voiceStopping);

    act(() => {
      rec.emitError('no-speech');
    });
    expect(onToast).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: EN.voiceStop })).toBeNull();
    vi.useRealTimers();
  });

  it('surfaces dedicated network error copy and handles missing abort() cleanly on unmount', () => {
    const onToast = vi.fn();
    class NoAbortRec {
      lang = '';
      continuous = false;
      interimResults = false;
      maxAlternatives = 1;
      onresult: ((ev: SpeechRecognitionEventLike) => void) | null = null;
      onerror: ((ev: SpeechRecognitionErrorEventLike) => void) | null = null;
      onend: (() => void) | null = null;
      start = vi.fn();
      stop = vi.fn();
    }
    const recs: NoAbortRec[] = [];
    setSpeechCtor(class extends NoAbortRec {
      constructor() {
        super();
        recs.push(this);
      }
    });

    const { unmount } = render(<Composer {...makeComposerProps({ onToast })} />);
    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    expect(recs).toHaveLength(1);
    act(() => {
      recs[0].onerror?.({ error: 'network' });
    });
    expect(onToast).toHaveBeenCalledWith(EN.voiceNetworkError, true);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    expect(recs).toHaveLength(2);
    unmount();
    expect(recs[1].stop).toHaveBeenCalledTimes(1);
  });

  it('cancels active dictation when pendingTurn flips true externally', () => {
    setSpeechCtor(MockSpeechRecognition);
    const { rerender } = render(<Composer {...makeComposerProps({ pendingTurn: false })} />);
    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];

    rerender(<Composer {...makeComposerProps({ pendingTurn: true })} />);
    expect(rec.abort).toHaveBeenCalledTimes(1);
  });

  it('aborts recognition on thread switch and ignores stale onresult callbacks', () => {
    setSpeechCtor(MockSpeechRecognition);
    const onChangeDraft = vi.fn();
    const { rerender } = render(<Composer {...makeComposerProps({ activeThreadId: 't-1', onChangeDraft })} />);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];
    const staleHandler = rec.onresult;

    rerender(<Composer {...makeComposerProps({ activeThreadId: 't-2', onChangeDraft })} />);
    expect(rec.abort).toHaveBeenCalledTimes(1);

    act(() => {
      staleHandler?.({ resultIndex: 0, results: [Object.assign([{ transcript: 'leaked' }], { isFinal: true, length: 1 })] });
    });
    expect(onChangeDraft).not.toHaveBeenCalled();
    expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe('');
  });

  it('aborts recognition before send so trailing onresult cannot refill the composer', () => {
    setSpeechCtor(MockSpeechRecognition);
    const onSend = vi.fn();
    const onChangeDraft = vi.fn();
    render(<Composer {...makeComposerProps({ draftText: 'hello', onSend, onChangeDraft })} />);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];
    const savedOnResult = rec.onresult;

    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;
    fireEvent.keyDown(textarea, { key: 'Enter' });

    expect(rec.abort).toHaveBeenCalledTimes(1);
    expect(onSend).toHaveBeenCalledWith('hello');

    act(() => {
      savedOnResult?.({ resultIndex: 0, results: [Object.assign([{ transcript: 'ghost' }], { isFinal: true, length: 1 })] });
    });
    expect(onChangeDraft).not.toHaveBeenCalled();
  });

  it('surfaces permission denied error and resets listening state', () => {
    setSpeechCtor(MockSpeechRecognition);
    const onToast = vi.fn();
    render(<Composer {...makeComposerProps({ onToast })} />);

    fireEvent.click(screen.getByRole('button', { name: EN.voiceDictate }));
    const rec = MockSpeechRecognition.instances[0];

    act(() => {
      rec.emitError('not-allowed');
    });
    expect(onToast).toHaveBeenCalledWith(EN.voicePermissionDenied, true);
    expect(screen.queryByRole('button', { name: EN.voiceStop })).toBeNull();
  });

  it('shows unsupported toast cleanly when SpeechRecognition is unavailable', () => {
    setSpeechCtor(undefined);
    const onToast = vi.fn();
    render(<Composer {...makeComposerProps({ onToast })} />);

    fireEvent.click(screen.getByRole('button', { name: `${EN.voiceDictate} — ${EN.unavailable}` }));
    expect(onToast).toHaveBeenCalledWith(EN.voiceUnsupportedToast, true);
  });
});
