import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  buildTranscriptFilename,
  downloadTranscriptMarkdown,
  formatTranscriptMarkdown,
  sanitizeMarkdownFilename,
} from '../lib/transcriptExport';
import type { ChatMessage } from '../lib/types';

describe('transcriptExport', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('formats metadata, user/assistant turns, attachment names, and collapsed tool summaries', () => {
    const messages: ChatMessage[] = [
      {
        id: 'u1',
        role: 'user',
        text: 'Inspect the build failure.',
        attachments: [{ path: '/tmp/error.log', name: 'error.log', kind: 'file' }],
        tools: [],
        createdAt: 1,
      },
      {
        id: 'a1',
        role: 'assistant',
        text: 'Here is the fix:\n\n```ts\nexport const ok = true;\n```',
        attachments: [],
        tools: [
          { id: 't1', kind: 'command', title: 'pnpm test', status: 'failed', exitCode: 1 },
          { id: 't2', kind: 'file', title: 'src/app.ts', status: 'completed' },
        ],
        createdAt: 2,
      },
      {
        id: 'empty',
        role: 'system',
        text: '   ',
        attachments: [],
        tools: [],
        createdAt: 3,
      },
    ];

    const md = formatTranscriptMarkdown({
      title: 'Fix Build',
      agent: 'codex',
      workspace: '/home/dev/modex',
      exportedAt: '2026-12-25T08:00:00Z',
      messages,
    });

    expect(md).toContain('# Fix Build');
    expect(md).toContain('- **Agent:** codex');
    expect(md).toContain('- **Workspace:** `/home/dev/modex`');
    expect(md).toContain('- **Exported:** 2026-12-25T08:00:00Z');
    expect(md).toContain('## User');
    expect(md).toContain('**Attachments:** `error.log`');
    expect(md).toContain('## Assistant');
    expect(md).toContain('<details>\n<summary>Tools (2)</summary>');
    expect(md).toContain('- [failed] **command** — `pnpm test` (exit 1)');
    expect(md).toContain('- [completed] **file** — `src/app.ts`');
    expect(md).toContain('```ts\nexport const ok = true;\n```');
    expect(md).not.toContain('## System');
  });

  it('sanitizes filenames safely, guards Windows reserved names, and always enforces .md suffix', () => {
    expect(sanitizeMarkdownFilename('../../evil:name*?.txt')).toBe('evilname.txt.md');
    expect(sanitizeMarkdownFilename('   ///   ')).toBe('conversation.md');
    expect(sanitizeMarkdownFilename('CON')).toBe('chat-CON.md');
    expect(sanitizeMarkdownFilename('prn.md')).toBe('chat-prn.md');
    expect(sanitizeMarkdownFilename('AUX.txt')).toBe('chat-AUX.txt.md');
    expect(sanitizeMarkdownFilename('nul')).toBe('chat-nul.md');
    expect(sanitizeMarkdownFilename('com1.log')).toBe('chat-com1.log.md');
    expect(sanitizeMarkdownFilename('LPT9.tar.gz')).toBe('chat-LPT9.tar.gz.md');
    expect(sanitizeMarkdownFilename('console.md')).toBe('console.md');
    expect(sanitizeMarkdownFilename('CON-notes.md')).toBe('CON-notes.md');
    expect(sanitizeMarkdownFilename('...')).toBe('conversation.md');
    const longReserved = sanitizeMarkdownFilename(`CON${'x'.repeat(100)}`);
    expect(longReserved.endsWith('.md')).toBe(true);
    expect(longReserved.length).toBeLessThanOrEqual(83);
    const exactReservedPlusLong = sanitizeMarkdownFilename(`CON.${'a'.repeat(100)}`);
    expect(exactReservedPlusLong.startsWith('chat-CON.')).toBe(true);
    expect(exactReservedPlusLong.length).toBeLessThanOrEqual(83);
    expect(buildTranscriptFilename('My Chat: v2', '2026-12-25T10:20:30Z')).toBe('My-Chat-v2-2026-12-25.md');
  });

  it('creates a Markdown Blob, triggers download with sanitized name, and defers object URL revocation', () => {
    vi.useFakeTimers();
    const createObjectURL = vi.fn().mockReturnValue('blob:mock-123');
    const revokeObjectURL = vi.fn();
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: revokeObjectURL });

    let clickedDownload = '';
    let clickedHref = '';
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function mockClick(this: HTMLAnchorElement) {
      clickedDownload = this.download;
      clickedHref = this.href;
    };

    try {
      const savedName = downloadTranscriptMarkdown('../bad/name:1.md', '# Hello\n');
      expect(savedName).toBe('bad-name1.md');
      expect(createObjectURL).toHaveBeenCalledTimes(1);
      const blobArg = createObjectURL.mock.calls[0][0] as Blob;
      expect(blobArg).toBeInstanceOf(Blob);
      expect(blobArg.type).toContain('text/markdown');
      expect(clickedDownload).toBe('bad-name1.md');
      expect(clickedHref).toBe('blob:mock-123');
      expect(revokeObjectURL).not.toHaveBeenCalled();
      vi.advanceTimersByTime(1000);
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:mock-123');
    } finally {
      HTMLAnchorElement.prototype.click = origClick;
      vi.useRealTimers();
    }
  });
});
