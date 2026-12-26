import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { buildHighlightedSnippet } from '../lib/highlightMatches';
import { ChatTranscript } from '../components/ChatTranscript';
import { MessageBubble } from '../components/MessageBubble';
import { PromptJumpModal } from '../components/PromptJumpModal';
import { TopBar } from '../components/TopBar';
import { TranscriptSearchBar, findTranscriptMatches } from '../components/TranscriptSearchBar';
import { useDesktopShortcuts } from '../hooks/useDesktopShortcuts';
import { stringsFor } from '../i18n/strings';
import { DEFAULT_DESKTOP_KEYBINDINGS } from '../lib/keybindings';
import type { ChatMessage } from '../lib/types';

const t = stringsFor('en');

function makeMsg(overrides: Partial<ChatMessage> & { id: string; role: ChatMessage['role'] }): ChatMessage {
  return {
    text: '',
    attachments: [],
    tools: [],
    createdAt: 1,
    ...overrides,
  };
}

function ShortcutHarness({
  activeThreadId = 'th-1',
  transcriptSearchOpen = false,
  promptJumpOpen = false,
  activeTurnId = '',
  onOpenTranscriptSearch,
  onOpenPromptJump,
  onInterruptTurn,
}: {
  activeThreadId?: string;
  transcriptSearchOpen?: boolean;
  promptJumpOpen?: boolean;
  activeTurnId?: string;
  onOpenTranscriptSearch: () => void;
  onOpenPromptJump: () => void;
  onInterruptTurn: () => void;
}) {
  useDesktopShortcuts({
    keybindings: DEFAULT_DESKTOP_KEYBINDINGS,
    previewSupported: false,
    paletteOpen: false,
    projectModalOpen: false,
    orchModalOpen: false,
    settingsOpen: false,
    takeoverConfirmOpen: false,
    lightboxOpen: false,
    activeThreadId,
    transcriptSearchOpen,
    promptJumpOpen,
    activeOrchRunId: '',
    activeTurnId,
    pendingTurn: false,
    cycleModeListLength: 0,
    cycleMode: vi.fn(),
    setPaletteOpen: vi.fn(),
    setPreviewOpen: vi.fn(),
    onOpenTranscriptSearch,
    onOpenPromptJump,
    onToggleTerminal: vi.fn(),
    onToggleSidebar: vi.fn(),
    onToggleInspector: vi.fn(),
    onAdjustZoom: vi.fn(),
    onResetZoom: vi.fn(),
    onResetToHome: vi.fn(),
    onInterruptTurn,
  });
  return null;
}

describe('findTranscriptMatches', () => {
  it('returns ordered case-insensitive non-overlapping matches with per-message indices', () => {
    const msgs: ChatMessage[] = [
      makeMsg({ id: 'm1', role: 'user', text: 'Check Alpha and alpha again' }),
      makeMsg({ id: 'm2', role: 'assistant', text: 'No match here' }),
      makeMsg({ id: 'm3', role: 'assistant', text: 'ALPHA aaa' }),
    ];
    expect(findTranscriptMatches(msgs, '')).toEqual([]);
    expect(findTranscriptMatches(msgs, '   ')).toEqual([]);
    expect(findTranscriptMatches(msgs, 'alpha')).toEqual([
      { messageId: 'm1', matchIndexInMessage: 0 },
      { messageId: 'm1', matchIndexInMessage: 1 },
      { messageId: 'm3', matchIndexInMessage: 0 },
    ]);
    expect(findTranscriptMatches(msgs, 'aa')).toEqual([
      { messageId: 'm3', matchIndexInMessage: 0 },
    ]);
  });
});

describe('TranscriptSearchBar', () => {
  it('auto-focuses, navigates with Enter / Shift+Enter, shows 0 matches, and closes on Esc', () => {
    const onChangeQuery = vi.fn();
    const onNext = vi.fn();
    const onPrev = vi.fn();
    const onClose = vi.fn();

    const { rerender } = render(
      <TranscriptSearchBar
        t={t}
        open
        query="alpha"
        matchCount={3}
        activeMatchIndex={1}
        focusNonce={1}
        onChangeQuery={onChangeQuery}
        onNext={onNext}
        onPrev={onPrev}
        onClose={onClose}
      />,
    );

    const input = screen.getByRole('textbox', { name: t.transcriptSearchLabel }) as HTMLInputElement;
    expect(document.activeElement).toBe(input);
    expect(screen.getByText('2 / 3')).toBeTruthy();

    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onNext).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true });
    expect(onPrev).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(input, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);

    rerender(
      <TranscriptSearchBar
        t={t}
        open
        query="zzz"
        matchCount={0}
        activeMatchIndex={0}
        focusNonce={1}
        onChangeQuery={onChangeQuery}
        onNext={onNext}
        onPrev={onPrev}
        onClose={onClose}
      />,
    );

    expect(screen.getByText(t.transcriptSearchNoMatches)).toBeTruthy();
    expect((screen.getByRole('button', { name: t.transcriptSearchPrev }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: t.transcriptSearchNext }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('PromptJumpModal', () => {
  it('lists user prompts with indices, filters, and supports keyboard navigation', () => {
    const onSelectPrompt = vi.fn();
    const onClose = vi.fn();
    const msgs: ChatMessage[] = [
      makeMsg({ id: 'u1', role: 'user', text: 'Explain the auth flow' }),
      makeMsg({ id: 'a1', role: 'assistant', text: 'Auth uses Ed25519 keys.' }),
      makeMsg({ id: 'u2', role: 'user', text: 'Fix the transcript scroll jump' }),
      makeMsg({
        id: 'u3',
        role: 'user',
        text: '',
        attachments: [{ path: '/tmp/shot.png', name: 'shot.png', kind: 'image' }],
      }),
    ];

    render(
      <PromptJumpModal
        t={t}
        open
        messages={msgs}
        onSelectPrompt={onSelectPrompt}
        onClose={onClose}
      />,
    );

    expect(screen.getByText('#1')).toBeTruthy();
    expect(screen.getByText('#2')).toBeTruthy();
    expect(screen.getByText('#3')).toBeTruthy();
    expect(screen.getByText('shot.png')).toBeTruthy();
    expect(screen.queryByText('Auth uses Ed25519 keys.')).toBeNull();

    const input = screen.getByRole('textbox', { name: t.promptJumpPlaceholder });
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onSelectPrompt).toHaveBeenCalledWith('u2');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('shows empty and no-match states and closes on Escape', () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <PromptJumpModal
        t={t}
        open
        messages={[makeMsg({ id: 'a1', role: 'assistant', text: 'only assistant' })]}
        onSelectPrompt={vi.fn()}
        onClose={onClose}
      />,
    );
    expect(screen.getByText(t.promptJumpEmpty)).toBeTruthy();

    rerender(
      <PromptJumpModal
        t={t}
        open
        messages={[makeMsg({ id: 'u1', role: 'user', text: 'Deploy relay' })]}
        onSelectPrompt={vi.fn()}
        onClose={onClose}
      />,
    );
    const input = screen.getByRole('textbox', { name: t.promptJumpPlaceholder });
    fireEvent.change(input, { target: { value: 'nonexistent' } });
    expect(screen.getByText(t.promptJumpNoMatches)).toBeTruthy();
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('highlights matching keywords in PromptJumpModal and centers snippets past 160 chars', () => {
    const longPrompt = `${'intro '.repeat(35)}DeepKeyword target inside a long prompt ${'tail '.repeat(12)}`;
    const { container } = render(
      <PromptJumpModal
        t={t}
        open
        messages={[
          makeMsg({ id: 'u1', role: 'user', text: 'First short prompt' }),
          makeMsg({ id: 'u2', role: 'user', text: longPrompt }),
        ]}
        onSelectPrompt={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const input = screen.getByRole('textbox', { name: t.promptJumpPlaceholder });
    fireEvent.change(input, { target: { value: 'deepkeyword' } });

    const marks = container.querySelectorAll('mark.mx-search-hl');
    expect(marks).toHaveLength(1);
    expect(marks[0].textContent).toBe('DeepKeyword');
    expect(marks[0].classList.contains('active')).toBe(true);
    const textSpan = container.querySelector('.mx-prompt-jump-text');
    expect(textSpan?.textContent?.startsWith('…')).toBe(true);
    expect(textSpan?.textContent).toContain('DeepKeyword');
  });

  it('keeps emoji surrogate pairs and NFD Vietnamese marks intact near the 160-char snippet boundary', () => {
    const nfdCluster = 'hoa\u0300';
    const text = `${'🚀'.repeat(45)} ${nfdCluster.repeat(18)} target ${'✨'.repeat(20)} end`;
    const snippet = buildHighlightedSnippet(text, 'target', 160);
    // Must not contain lone UTF-16 surrogates.
    expect(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/.test(snippet)).toBe(false);
    // Must not start with a stray combining mark right after ellipsis.
    const bodyAfterEllipsis = snippet.startsWith('…') ? snippet.slice(1) : snippet;
    expect(/^\p{M}/u.test(bodyAfterEllipsis)).toBe(false);
    expect(snippet).toContain('target');
  });

  it('highlights keywords inline in matching ChatTranscript messages and omits marks when empty', () => {
    const msgs: ChatMessage[] = [
      makeMsg({ id: 'u1', role: 'user', text: 'Check Relay token refresh' }),
      makeMsg({
        id: 'a1',
        role: 'assistant',
        text: 'Found **relay** handling and `relayToken` in:\n\n```ts\nconst relayUrl = "wss://example";\n```',
      }),
      makeMsg({ id: 'a2', role: 'assistant', text: 'No hit here.' }),
    ];

    const { container, rerender } = render(
      <ChatTranscript
        t={t}
        threadId="thr-hl"
        messages={msgs}
        loadingThread={false}
        historyCursor={null}
        matchingMessageIds={new Set(['u1', 'a1'])}
        activeSearchMessageId="a1"
        searchQuery="relay"
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    const userMarks = container.querySelectorAll('[data-message-id="u1"] mark.mx-search-hl');
    expect(userMarks).toHaveLength(1);
    expect(userMarks[0].classList.contains('active')).toBe(false);
    expect(userMarks[0].textContent).toBe('Relay');

    const assistantMarks = container.querySelectorAll('[data-message-id="a1"] mark.mx-search-hl.active');
    expect(assistantMarks.length).toBeGreaterThanOrEqual(3);
    expect(container.querySelectorAll('[data-message-id="a2"] mark.mx-search-hl')).toHaveLength(0);

    rerender(
      <ChatTranscript
        t={t}
        threadId="thr-hl"
        messages={msgs}
        loadingThread={false}
        historyCursor={null}
        matchingMessageIds={new Set()}
        activeSearchMessageId=""
        searchQuery=""
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(container.querySelectorAll('mark.mx-search-hl')).toHaveLength(0);
  });
});

describe('ChatTranscript search highlight, prompt jump, and Previous prompt pill', () => {
  it('adds data-message-id, applies match/active classes, scrolls targets, and shows Previous prompt pill', () => {
    const msgs: ChatMessage[] = [
      makeMsg({ id: 'u1', role: 'user', text: 'First prompt' }),
      makeMsg({ id: 'a1', role: 'assistant', text: 'Matching answer one' }),
      makeMsg({ id: 'u2', role: 'user', text: 'Second prompt' }),
      makeMsg({ id: 'a2', role: 'assistant', text: 'Matching answer two' }),
    ];

    const { container, rerender } = render(
      <ChatTranscript
        t={t}
        threadId="thr-1"
        messages={msgs}
        loadingThread={false}
        historyCursor={null}
        matchingMessageIds={new Set(['a1', 'a2'])}
        activeSearchMessageId="a2"
        searchJumpNonce={1}
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    const a1El = container.querySelector('[data-message-id="a1"]') as HTMLElement;
    const a2El = container.querySelector('[data-message-id="a2"]') as HTMLElement;
    const u1El = container.querySelector('[data-message-id="u1"]') as HTMLElement;
    const u2El = container.querySelector('[data-message-id="u2"]') as HTMLElement;
    expect(a1El.classList.contains('mx-msg-search-match')).toBe(true);
    expect(a2El.classList.contains('mx-msg-search-active')).toBe(true);

    const scrollIntoViewMock = vi.fn();
    u1El.scrollIntoView = scrollIntoViewMock;
    u2El.scrollIntoView = scrollIntoViewMock;
    a2El.scrollIntoView = scrollIntoViewMock;

    const scroller = container.querySelector('.mx-transcript-scroll') as HTMLDivElement;
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1400 });
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 400 });
    Object.defineProperty(scroller, 'scrollTop', { configurable: true, writable: true, value: 980 });
    Object.defineProperty(u1El, 'offsetTop', { configurable: true, value: 40 });
    Object.defineProperty(u2El, 'offsetTop', { configurable: true, value: 480 });

    // While at/near bottom (distance < 72), Previous prompt must stay hidden.
    fireEvent.scroll(scroller);
    expect(screen.queryByRole('button', { name: new RegExp(`^${t.previousPrompt}`) })).toBeNull();
    expect(screen.queryByRole('button', { name: t.jumpToBottom })).toBeNull();

    // Scrolled up past prompt u2: Previous prompt renders at top-center with preview,
    // while bottom-right floating actions contain ONLY Jump to latest.
    scroller.scrollTop = 650;
    fireEvent.scroll(scroller);

    const prevPromptBtn = screen.getByRole('button', { name: new RegExp(`^${t.previousPrompt}: Second prompt$`) });
    const jumpLatestBtn = screen.getByRole('button', { name: t.jumpToBottom });
    expect(prevPromptBtn).toBeTruthy();
    expect(jumpLatestBtn).toBeTruthy();
    expect(jumpLatestBtn.textContent?.trim()).toBe('');
    expect(jumpLatestBtn.getAttribute('title')).toBe(t.jumpToBottom);
    expect(jumpLatestBtn.classList.contains('mx-btn-outlined')).toBe(true);
    expect(jumpLatestBtn.classList.contains('mx-jump-latest-btn')).toBe(true);
    expect(container.querySelector('.mx-transcript-top-stack')?.contains(prevPromptBtn)).toBe(true);
    expect(container.querySelector('.mx-transcript-floating-actions')?.contains(prevPromptBtn)).toBe(false);
    expect(container.querySelector('.mx-transcript-floating-actions')?.contains(jumpLatestBtn)).toBe(true);

    // Clicking Previous prompt scrolls to target and clears the pill immediately.
    fireEvent.click(prevPromptBtn);
    expect(scrollIntoViewMock).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' });
    expect(screen.queryByRole('button', { name: new RegExp(`^${t.previousPrompt}`) })).toBeNull();

    scrollIntoViewMock.mockClear();
    rerender(
      <ChatTranscript
        t={t}
        threadId="thr-1"
        messages={msgs}
        loadingThread={false}
        historyCursor={null}
        matchingMessageIds={new Set(['a1', 'a2'])}
        activeSearchMessageId="a2"
        searchJumpNonce={1}
        jumpTargetMessageId="u1"
        jumpTargetNonce={1}
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(scrollIntoViewMock).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' });
  });
});

describe('Shortcuts and TopBar transcript controls', () => {
  it('handles Ctrl/Cmd+F and Ctrl/Cmd+G outside .xterm and guards Escape while search is open', () => {
    const onOpenTranscriptSearch = vi.fn();
    const onOpenPromptJump = vi.fn();
    const onInterruptTurn = vi.fn();

    const { container, rerender } = render(
      <div>
        <div className="xterm">
          <textarea data-testid="term-input" />
        </div>
        <button type="button" data-testid="chat-btn">Chat</button>
        <ShortcutHarness
          activeThreadId="th-1"
          activeTurnId="turn-1"
          onOpenTranscriptSearch={onOpenTranscriptSearch}
          onOpenPromptJump={onOpenPromptJump}
          onInterruptTurn={onInterruptTurn}
        />
      </div>,
    );

    const termInput = container.querySelector('[data-testid="term-input"]') as HTMLTextAreaElement;
    termInput.focus();
    fireEvent.keyDown(termInput, { key: 'f', ctrlKey: true });
    expect(onOpenTranscriptSearch).not.toHaveBeenCalled();

    const chatBtn = container.querySelector('[data-testid="chat-btn"]') as HTMLButtonElement;
    chatBtn.focus();
    fireEvent.keyDown(chatBtn, { key: 'f', ctrlKey: true });
    fireEvent.keyDown(chatBtn, { key: 'g', metaKey: true });
    expect(onOpenTranscriptSearch).toHaveBeenCalledTimes(1);
    expect(onOpenPromptJump).toHaveBeenCalledTimes(1);

    rerender(
      <div>
        <button type="button" data-testid="chat-btn">Chat</button>
        <ShortcutHarness
          activeThreadId="th-1"
          transcriptSearchOpen
          activeTurnId="turn-1"
          onOpenTranscriptSearch={onOpenTranscriptSearch}
          onOpenPromptJump={onOpenPromptJump}
          onInterruptTurn={onInterruptTurn}
        />
      </div>,
    );
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onInterruptTurn).not.toHaveBeenCalled();
  });

  it('shows TopBar transcript tool buttons only when an active thread has messages', () => {
    const onOpenTranscriptSearch = vi.fn();
    const onOpenPromptJump = vi.fn();
    const onExportTranscript = vi.fn();

    const { rerender } = render(
      <TopBar
        t={t}
        sidebarOpen={false}
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        activeThreadId=""
        sessionTitle=""
        activeAgent="codex"
        workspacePath="/repo"
        usage={null}
        onRefreshUsage={vi.fn()}
        hasMessages={false}
        onOpenTranscriptSearch={onOpenTranscriptSearch}
        onOpenPromptJump={onOpenPromptJump}
        onExportTranscript={onExportTranscript}
        hubStatus={{ connected: true, reconnecting: false }}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    expect(screen.queryByRole('button', { name: t.transcriptSearchLabel })).toBeNull();
    expect(screen.queryByRole('button', { name: t.promptJumpTitle })).toBeNull();
    expect(screen.queryByRole('button', { name: t.exportMarkdown })).toBeNull();

    rerender(
      <TopBar
        t={t}
        sidebarOpen={false}
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        activeThreadId="th-1"
        sessionTitle="Power chat"
        activeAgent="codex"
        workspacePath="/repo"
        usage={null}
        onRefreshUsage={vi.fn()}
        hasMessages
        onOpenTranscriptSearch={onOpenTranscriptSearch}
        onOpenPromptJump={onOpenPromptJump}
        onExportTranscript={onExportTranscript}
        hubStatus={{ connected: true, reconnecting: false }}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.transcriptSearchLabel }));
    fireEvent.click(screen.getByRole('button', { name: t.promptJumpTitle }));
    fireEvent.click(screen.getByRole('button', { name: t.exportMarkdown }));
    expect(onOpenTranscriptSearch).toHaveBeenCalledTimes(1);
    expect(onOpenPromptJump).toHaveBeenCalledTimes(1);
    expect(onExportTranscript).toHaveBeenCalledTimes(1);
  });

  it('renders user prompt Edit and Copy actions outside the bubble with working callbacks', () => {
    const onEditAndResend = vi.fn();
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const userMsg = makeMsg({
      id: 'u1',
      role: 'user',
      text: 'Move actions outside bubble',
    });

    const { container } = render(
      <MessageBubble
        t={t}
        msg={userMsg}
        searchMatch
        client={null}
        onPreviewImage={vi.fn()}
        onEditAndResend={onEditAndResend}
      />,
    );

    const wrap = container.querySelector('[data-message-id="u1"]') as HTMLElement;
    expect(wrap).toBeTruthy();
    expect(wrap.classList.contains('mx-msg-user-wrap')).toBe(true);

    const bubble = wrap.querySelector('.mx-msg-user') as HTMLElement;
    expect(bubble).toBeTruthy();
    expect(bubble.classList.contains('mx-msg-search-match')).toBe(true);
    expect(bubble.textContent).toContain('Move actions outside bubble');
    expect(bubble.querySelector('.mx-msg-actions')).toBeNull();

    const actions = wrap.querySelector(':scope > .mx-msg-actions.mx-msg-user-actions') as HTMLElement;
    expect(actions).toBeTruthy();
    expect(actions.querySelector('.mx-msg-user-actions-pill')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: t.editAndResend }));
    expect(onEditAndResend).toHaveBeenCalledWith('Move actions outside bubble');

    fireEvent.click(screen.getByRole('button', { name: t.copy }));
    expect(writeText).toHaveBeenCalledWith('Move actions outside bubble');
  });

  it('matches Vietnamese NFC/NFD tone-order variants and tool titles/details', () => {
    const msgs: ChatMessage[] = [
      makeMsg({ id: 'v1', role: 'user', text: 'Tìm chữ hòa và khoẻ và thuỷ' }),
      makeMsg({
        id: 'v2',
        role: 'assistant',
        text: 'Decomposed ho\u0300a',
        tools: [
          {
            id: 'tool-1',
            kind: 'command',
            title: 'Check HÒA logs',
            detail: 'Status: hoà bình',
            status: 'completed',
          },
        ],
      }),
    ];

    expect(findTranscriptMatches(msgs, 'hoà')).toEqual([
      { messageId: 'v1', matchIndexInMessage: 0 },
      { messageId: 'v2', matchIndexInMessage: 0 },
      { messageId: 'v2', matchIndexInMessage: 1 },
      { messageId: 'v2', matchIndexInMessage: 2 },
    ]);
    expect(findTranscriptMatches(msgs, 'khỏe')).toEqual([
      { messageId: 'v1', matchIndexInMessage: 0 },
    ]);
    expect(findTranscriptMatches(msgs, 'thủy')).toEqual([
      { messageId: 'v1', matchIndexInMessage: 0 },
    ]);
  });

  it('triggers Search older via button and Enter when 0 matches and older history exists', () => {
    const onSearchOlder = vi.fn();
    render(
      <TranscriptSearchBar
        t={t}
        open
        query="hoà"
        matchCount={0}
        activeMatchIndex={0}
        hasOlderHistory
        onSearchOlder={onSearchOlder}
        onChangeQuery={vi.fn()}
        onNext={vi.fn()}
        onPrev={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const btn = screen.getByRole('button', { name: t.transcriptSearchOlder });
    fireEvent.click(btn);
    expect(onSearchOlder).toHaveBeenCalledTimes(1);

    const input = screen.getByRole('textbox', { name: t.transcriptSearchLabel });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onSearchOlder).toHaveBeenCalledTimes(2);
  });

  it('filters PromptJumpModal across tone-order variants and offers Load older', () => {
    const onLoadOlder = vi.fn();
    const { container } = render(
      <PromptJumpModal
        t={t}
        open
        messages={[makeMsg({ id: 'u1', role: 'user', text: 'Chào hòa bình' })]}
        hasOlderHistory
        onLoadOlder={onLoadOlder}
        onSelectPrompt={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const input = screen.getByRole('textbox', { name: t.promptJumpPlaceholder });
    expect(input.classList.contains('mx-prompt-jump-input')).toBe(true);
    fireEvent.change(input, { target: { value: 'hoà' } });
    const mark = container.querySelector('mark.mx-search-hl');
    expect(mark?.textContent).toBe('hòa');

    fireEvent.click(screen.getByRole('button', { name: t.loadOlder }));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
  });

  it('excludes tool matches for active-turn hidden activity messages while keeping text matches', () => {
    const msgs: ChatMessage[] = [
      makeMsg({
        id: 'active-tool-only',
        role: 'assistant',
        text: '',
        tools: [
          {
            id: 't1',
            kind: 'command',
            title: 'Check hòa logs',
            detail: 'hoà output',
            status: 'running',
          },
        ],
      }),
      makeMsg({
        id: 'active-both',
        role: 'assistant',
        text: 'Found hòa in text',
        tools: [
          {
            id: 't2',
            kind: 'command',
            title: 'Also hòa in tool',
            status: 'running',
          },
        ],
      }),
    ];

    expect(
      findTranscriptMatches(msgs, 'hoà', {
        excludedToolMessageIds: new Set(['active-tool-only', 'active-both']),
      }),
    ).toEqual([{ messageId: 'active-both', matchIndexInMessage: 0 }]);
  });

  it('auto-expands ActivitySteps and matching tool detail with active highlights on tool-only search hit', () => {
    const msg = makeMsg({
      id: 'tool-hit',
      role: 'assistant',
      text: '',
      tools: [
        {
          id: 'cmd-1',
          kind: 'command',
          title: 'Inspect hòa status',
          detail: 'Detail line with HÒA ready',
          status: 'completed',
        },
      ],
    });

    const { container } = render(
      <MessageBubble
        t={t}
        msg={msg}
        searchMatch
        searchActive
        searchQuery="hoà"
        client={null}
        onPreviewImage={vi.fn()}
      />,
    );

    const summaryBtn = container.querySelector('.mx-steps-summary') as HTMLButtonElement;
    expect(summaryBtn.getAttribute('aria-expanded')).toBe('true');

    const toggleBtn = container.querySelector('.mx-step-toggle') as HTMLButtonElement;
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('true');

    const titleMarks = Array.from(container.querySelectorAll('.mx-step-title mark.mx-search-hl.active')).map(
      (el) => el.textContent,
    );
    expect(titleMarks).toEqual(['hòa']);

    const detailMarks = Array.from(container.querySelectorAll('.mx-step-detail-content mark.mx-search-hl.active')).map(
      (el) => el.textContent,
    );
    expect(detailMarks).toEqual(['HÒA']);
  });
});
