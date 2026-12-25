import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FilesPanel } from '../components/FilesPanel';
import { FileViewerModal } from '../components/FileViewerModal';
import { GitPanel } from '../components/GitPanel';
import { MessageBubble } from '../components/MessageBubble';
import { stringsFor } from '../i18n/strings';
import { parseFileLinkHref, resolveWorkspaceForFileLink } from '../lib/fileLinks';
import { detectLanguageFromPath, isImageExtension, isVideoExtension, tokenizeCode } from '../lib/syntax';
import type { ModexWSClient } from '../lib/wsClient';

const EN = stringsFor('en');

afterEach(cleanup);

describe('syntax tokenizer', () => {
  it('highlights bash commands, strings, flags, numbers, operators, vars, and comments', () => {
    const [line] = tokenizeCode('nmcli con up "SAIGON HOUSE" --wait 10 | grep $IFACE # reconnect', 'bash');
    const roleOf = (text: string) => line.find((t) => t.text === text)?.role;
    expect(roleOf('nmcli')).toBe('function');
    expect(roleOf('"SAIGON HOUSE"')).toBe('string');
    expect(roleOf('--wait')).toBe('annotation');
    expect(roleOf('10')).toBe('number');
    expect(roleOf('|')).toBe('operator');
    expect(roleOf('grep')).toBe('function');
    expect(roleOf('$IFACE')).toBe('type');
    expect(roleOf('# reconnect')).toBe('comment');
  });

  it('tracks multi-line comments and raw strings across lines', () => {
    const goLines = tokenizeCode('/* start\nstill comment */ func main() {\ns := `a\nb`\n}', 'go');
    expect(goLines[1][0].role).toBe('comment');
    expect(goLines[3][0].role).toBe('string');

    const pyLines = tokenizeCode('doc = """one\ntwo"""\n@route', 'python');
    expect(pyLines[1][0].role).toBe('string');
    expect(pyLines[2][0].role).toBe('annotation');
  });

  it('detects languages and media extensions from file paths', () => {
    expect(detectLanguageFromPath('cmd/modex/main.go')).toBe('go');
    expect(detectLanguageFromPath('deploy/Dockerfile.prod')).toBe('dockerfile');
    expect(detectLanguageFromPath('Makefile')).toBe('makefile');
    expect(detectLanguageFromPath('src/app.tsx')).toBe('typescript');
    expect(detectLanguageFromPath('config/settings.yaml')).toBe('yaml');
    expect(isImageExtension('assets/logo.png')).toBe(true);
    expect(isImageExtension('assets/icon.svg')).toBe(true);
    expect(isVideoExtension('clips/demo.mp4')).toBe(true);
    expect(isVideoExtension('clips/walkthrough.webm')).toBe(true);
    expect(isVideoExtension('src/main.go')).toBe(false);
  });
});

describe('FileViewerModal', () => {
  it('renders syntax-highlighted code, wrap toggle, truncation notice, and markdown preview toggle', async () => {
    const client = {
      fetchWorkspaceFile: vi.fn().mockResolvedValue({
        source: 'workspace',
        kind: 'code',
        name: 'README.md',
        path: '/repo/README.md',
        relative_path: 'README.md',
        size: 2048000,
        mime: 'text/plain; charset=utf-8',
        language: 'markdown',
        content: '# Hello Modex\n\nSome **bold** text',
        truncated: true,
        max_bytes: 1048576,
      }),
      createMediaTicket: vi.fn(),
    } as unknown as ModexWSClient;

    const onClose = vi.fn();
    const onOpenInEditor = vi.fn();
    render(
      <FileViewerModal
        t={EN}
        target={{ source: 'workspace', workspace: '/repo', path: 'README.md', name: 'README.md' }}
        client={client}
        onClose={onClose}
        onOpenInEditor={onOpenInEditor}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText('# Hello Modex')).toBeTruthy();
    });
    expect(screen.getByText(/Showing first 1\.0 MB/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: EN.openInEditor }));
    expect(onOpenInEditor).toHaveBeenCalledWith('README.md', '/repo');

    fireEvent.click(screen.getByRole('button', { name: EN.fileViewerPreview }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Hello Modex' })).toBeTruthy();
    });

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('renders HTML5 video stream from media ticket URL', async () => {
    const client = {
      fetchWorkspaceFile: vi.fn().mockResolvedValue({
        source: 'workspace',
        kind: 'video',
        name: 'demo.mp4',
        path: '/repo/demo.mp4',
        relative_path: 'demo.mp4',
        size: 12345,
        mime: 'video/mp4',
      }),
      createMediaTicket: vi.fn().mockResolvedValue({
        ticket: 'abc123',
        url: 'http://127.0.0.1:9999/api/media/abc123',
        mime: 'video/mp4',
        kind: 'video',
        size: 12345,
      }),
    } as unknown as ModexWSClient;

    const { container } = render(
      <FileViewerModal
        t={EN}
        target={{ source: 'workspace', workspace: '/repo', path: 'demo.mp4', name: 'demo.mp4' }}
        client={client}
        onClose={vi.fn()}
      />,
    );

    await waitFor(() => {
      const video = container.querySelector('video');
      expect(video).toBeTruthy();
      expect(video?.getAttribute('src')).toBe('http://127.0.0.1:9999/api/media/abc123');
    });
  });

  it('renders image zoom controls and hides Open in Editor on image-url, attachment, and error views', async () => {
    const onClose = vi.fn();
    const onOpenInEditor = vi.fn();
    const { rerender } = render(
      <FileViewerModal
        t={EN}
        target={{ source: 'image-url', src: 'blob:demo', name: 'shot.png' }}
        client={null}
        onClose={onClose}
        onOpenInEditor={onOpenInEditor}
      />,
    );
    expect(screen.getByRole('img', { name: 'shot.png' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: EN.openInEditor })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByRole('button', { name: '125%' })).toBeTruthy();

    rerender(
      <FileViewerModal
        t={EN}
        target={{ source: 'attachment', path: '/att/a.txt', name: 'a.txt' }}
        client={{
          fetchAttachmentFileMeta: vi.fn().mockResolvedValue({
            source: 'attachment',
            kind: 'code',
            name: 'a.txt',
            path: '/att/a.txt',
            size: 3,
            mime: 'text/plain',
            language: 'text',
            content: 'abc',
          }),
          createMediaTicket: vi.fn(),
        } as unknown as ModexWSClient}
        onClose={onClose}
        onOpenInEditor={onOpenInEditor}
      />,
    );
    await waitFor(() => expect(screen.getByText('abc')).toBeTruthy());
    expect(screen.queryByRole('button', { name: EN.openInEditor })).toBeNull();

    rerender(
      <FileViewerModal
        t={EN}
        target={{ source: 'workspace', workspace: '/repo', path: 'missing.go', name: 'missing.go' }}
        client={{
          fetchWorkspaceFile: vi.fn().mockRejectedValue(new Error('not found')),
          createMediaTicket: vi.fn(),
        } as unknown as ModexWSClient}
        onClose={onClose}
        onOpenInEditor={onOpenInEditor}
      />,
    );
    await waitFor(() => expect(screen.getByText('not found')).toBeTruthy());
    expect(screen.queryByRole('button', { name: EN.openInEditor })).toBeNull();
  });
});

describe('GitPanel Open in Editor', () => {
  it('omits Open in Editor for deleted files and adds aria-label on selected diff header button', async () => {
    const client = {
      call: vi.fn().mockImplementation(async (method: string) => {
        if (method === 'git/status') {
          return {
            is_repo: true,
            repo_root: '/repo',
            branch: 'main',
            staged_files: [],
            unstaged_files: [
              { path: 'src/kept.go', status: 'M', staged: false },
              { path: 'src/gone.go', status: 'D', staged: false },
            ],
            total_files: 2,
            stash_count: 0,
          };
        }
        if (method === 'git/branches') {
          return { branches: [{ name: 'main', current: true }] };
        }
        if (method === 'git/stashes') {
          return { stashes: [] };
        }
        if (method === 'git/diff') {
          return { diff: '@@ -1 +1 @@\n-old\n+new\n' };
        }
        return {};
      }),
    } as unknown as ModexWSClient;
    const onOpenInEditor = vi.fn();
    render(
      <GitPanel
        t={EN}
        client={client}
        workspace="/repo"
        activeThreadId="t1"
        onToast={vi.fn()}
        onOpenInEditor={onOpenInEditor}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText('src/kept.go')).toBeTruthy();
      expect(screen.getByText('src/gone.go')).toBeTruthy();
    });
    expect(screen.queryByRole('button', { name: `${EN.openInEditor} src/gone.go` })).toBeNull();

    fireEvent.click(screen.getByText('src/kept.go'));
    await waitFor(() => {
      expect(screen.getAllByRole('button', { name: `${EN.openInEditor} src/kept.go` }).length).toBeGreaterThanOrEqual(2);
    });
  });
});

describe('FilesPanel and clickable MessageBubble attachments', () => {
  it('lists workspace files and triggers open and mention callbacks', async () => {
    const client = {
      call: vi.fn().mockResolvedValue({
        files: [
          { name: 'main.go', relative_path: 'cmd/main.go', size: 120 },
          { name: 'clip.mp4', relative_path: 'media/clip.mp4', size: 4096 },
        ],
        truncated: false,
      }),
    } as unknown as ModexWSClient;
    const onOpenFile = vi.fn();
    const onInsertMention = vi.fn();
    const onOpenInEditor = vi.fn();

    render(
      <FilesPanel
        t={EN}
        client={client}
        workspace="/repo"
        onOpenFile={onOpenFile}
        onInsertMention={onInsertMention}
        onOpenInEditor={onOpenInEditor}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText('cmd/main.go')).toBeTruthy();
      expect(screen.getByText('media/clip.mp4')).toBeTruthy();
    });

    fireEvent.click(screen.getByText('media/clip.mp4'));
    expect(onOpenFile).toHaveBeenCalledWith('media/clip.mp4', 'clip.mp4');

    fireEvent.click(screen.getByRole('button', { name: 'Open in Editor cmd/main.go' }));
    expect(onOpenInEditor).toHaveBeenCalledWith('cmd/main.go');

    fireEvent.click(screen.getByRole('button', { name: 'Mention cmd/main.go' }));
    expect(onInsertMention).toHaveBeenCalledWith('cmd/main.go');
  });

  it('opens video and code attachment chips in MessageBubble', () => {
    const onOpenAttachment = vi.fn();
    render(
      <MessageBubble
        t={EN}
        msg={{
          id: 'm1',
          role: 'user',
          text: 'Check these',
          attachments: [
            { path: '/att/demo.mp4', name: 'demo.mp4', kind: 'file' },
            { path: '/att/run.sh', name: 'run.sh', kind: 'file' },
          ],
          tools: [],
          createdAt: Date.now(),
        }}
        detail="vibe"
        client={null}
        onPreviewImage={vi.fn()}
        onOpenAttachment={onOpenAttachment}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /demo\.mp4/i }));
    expect(onOpenAttachment).toHaveBeenCalledWith({ path: '/att/demo.mp4', name: 'demo.mp4', kind: 'file' });
  });
});

describe('Clickable response file links and docked pane viewer', () => {
  it('parses file:// URIs, Windows paths, relative paths, line ranges, and resolves longest workspace prefix', () => {
    expect(parseFileLinkHref('file:///home/dev/modex/desktop/src/GitPanel.tsx#L10-L15')).toEqual({
      path: '/home/dev/modex/desktop/src/GitPanel.tsx',
      isAbsolute: true,
      lineStart: 10,
      lineEnd: 15,
      displayName: 'GitPanel.tsx',
    });
    expect(parseFileLinkHref('file:///C:/repo/src/main.ts#L42')).toEqual({
      path: 'C:/repo/src/main.ts',
      isAbsolute: true,
      lineStart: 42,
      lineEnd: undefined,
      displayName: 'main.ts',
    });
    expect(parseFileLinkHref('src/app.ts#L5')).toEqual({
      path: 'src/app.ts',
      isAbsolute: false,
      lineStart: 5,
      lineEnd: undefined,
      displayName: 'app.ts',
    });
    expect(parseFileLinkHref('internal/hub.go#L175C1-L195C20')).toEqual({
      path: 'internal/hub.go',
      isAbsolute: false,
      lineStart: 175,
      lineEnd: 195,
      displayName: 'hub.go',
    });
    expect(parseFileLinkHref('internal/hub.go:175-195')).toEqual({
      path: 'internal/hub.go',
      isAbsolute: false,
      lineStart: 175,
      lineEnd: 195,
      displayName: 'hub.go',
    });
    expect(parseFileLinkHref('internal/hub.go:175:12')).toEqual({
      path: 'internal/hub.go',
      isAbsolute: false,
      lineStart: 175,
      lineEnd: undefined,
      displayName: 'hub.go',
    });
    expect(parseFileLinkHref('https://example.com/a.ts')).toBeNull();
    expect(parseFileLinkHref('javascript:alert(1)')).toBeNull();
    expect(parseFileLinkHref('#section-2')).toBeNull();

    const parsed = parseFileLinkHref('file:///repo/sub/src/a.go#L3')!;
    expect(resolveWorkspaceForFileLink(parsed, ['/repo', '/repo/sub'])).toEqual({
      workspace: '/repo/sub',
      path: '/repo/sub/src/a.go',
    });
  });

  it('calls onOpenFileLink when clicking a file link or inline code file ref inside MessageBubble', () => {
    const onOpenFileLink = vi.fn();
    render(
      <MessageBubble
        t={EN}
        msg={{
          id: 'm-link',
          role: 'assistant',
          text: 'Check [GitPanel.tsx](file:///repo/src/GitPanel.tsx#L10-L15), `internal/hub.go:175-195`, [`src/inside.ts`](file:///repo/src/inside.ts#L2), and [docs](https://example.com).',
          attachments: [],
          tools: [],
          createdAt: Date.now(),
        }}
        detail="vibe"
        client={null}
        onPreviewImage={vi.fn()}
        onOpenFileLink={onOpenFileLink}
      />,
    );

    const fileAnchor = screen.getByRole('link', { name: 'GitPanel.tsx' });
    fireEvent.click(fileAnchor);
    expect(onOpenFileLink).toHaveBeenCalledWith({
      path: '/repo/src/GitPanel.tsx',
      isAbsolute: true,
      lineStart: 10,
      lineEnd: 15,
      displayName: 'GitPanel.tsx',
    });

    const inlineRef = screen.getByRole('button', { name: 'internal/hub.go:175-195' });
    fireEvent.click(inlineRef);
    expect(onOpenFileLink).toHaveBeenCalledWith({
      path: 'internal/hub.go',
      isAbsolute: false,
      lineStart: 175,
      lineEnd: 195,
      displayName: 'hub.go',
    });

    // Inline code nested inside an explicit markdown link must not spawn a nested button.
    expect(screen.queryByRole('button', { name: 'src/inside.ts' })).toBeNull();
    fireEvent.click(screen.getByRole('link', { name: 'src/inside.ts' }));
    expect(onOpenFileLink).toHaveBeenCalledWith({
      path: '/repo/src/inside.ts',
      isAbsolute: true,
      lineStart: 2,
      lineEnd: undefined,
      displayName: 'inside.ts',
    });
  });

  it('renders FileViewerModal variant=pane with tabs, breadcrumb, highlighted line range, and ignores Escape', async () => {
    const codeLines = Array.from({ length: 20 }, (_, i) => `const line${i + 1} = ${i + 1};`).join('\n');
    const client = {
      fetchWorkspaceFile: vi.fn().mockResolvedValue({
        source: 'workspace',
        kind: 'code',
        name: 'GitPanel.tsx',
        path: '/repo/src/GitPanel.tsx',
        relative_path: 'src/GitPanel.tsx',
        size: codeLines.length,
        mime: 'text/plain; charset=utf-8',
        language: 'typescript',
        content: codeLines,
      }),
      createMediaTicket: vi.fn(),
    } as unknown as ModexWSClient;
    const onClose = vi.fn();
    const target = {
      source: 'workspace' as const,
      workspace: '/repo',
      path: 'src/GitPanel.tsx',
      name: 'GitPanel.tsx',
      lineStart: 10,
      lineEnd: 15,
    };

    const { container } = render(
      <FileViewerModal
        t={EN}
        target={target}
        client={client}
        variant="pane"
        tabs={[target]}
        activeTabIndex={0}
        onSelectTab={vi.fn()}
        onCloseTab={vi.fn()}
        onClose={onClose}
        onOpenInEditor={vi.fn()}
      />,
    );

    await waitFor(() => {
      expect(container.querySelectorAll('tr.mx-code-line-highlight').length).toBe(6);
    });
    expect(container.querySelector('.mx-lightbox-backdrop')).toBeNull();
    expect(screen.getByRole('tablist', { name: 'Open files' })).toBeTruthy();
    expect(screen.getByRole('button', { name: EN.openInEditor })).toBeTruthy();
    expect(screen.getByText('L10-15')).toBeTruthy();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
  });
});
