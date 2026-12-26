import { useCallback, useEffect, useRef, useState } from 'react';
import { AtSign, ExternalLink, File as FileIcon, FileCode2, Film, Image as ImageIcon, RefreshCw, Search } from 'lucide-react';
import { SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { detectLanguageFromPath, isImageExtension, isVideoExtension } from '../lib/syntax';
import type { WorkspaceFile } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface FilesPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  workspace: string;
  onOpenFile: (relPath: string, name: string) => void;
  onInsertMention?: (relPath: string) => void;
  onOpenInEditor?: (relPath: string) => void;
}

const FILE_BADGE_MAP: Record<string, string> = {
  markdown: 'MD',
  md: 'MD',
  kotlin: 'KT',
  kt: 'KT',
  typescript: 'TS',
  ts: 'TS',
  tsx: 'TS',
  javascript: 'JS',
  js: 'JS',
  jsx: 'JS',
  python: 'PY',
  py: 'PY',
  rust: 'RS',
  rs: 'RS',
  go: 'GO',
  golang: 'GO',
  bash: 'SH',
  sh: 'SH',
  shell: 'SH',
  zsh: 'SH',
  yaml: 'YML',
  yml: 'YML',
  gitignore: 'GIT',
  gitattributes: 'GIT',
  gitmodules: 'GIT',
  dockerfile: 'DOCK',
  makefile: 'MAKE',
  powershell: 'PS1',
  ruby: 'RB',
  csharp: 'C#',
  cpp: 'C++',
  c: 'C',
  java: 'JAVA',
  swift: 'SWFT',
  dart: 'DART',
  json: 'JSON',
  toml: 'TOML',
  html: 'HTML',
  css: 'CSS',
  scss: 'CSS',
  xml: 'XML',
  sql: 'SQL',
  cmake: 'CMAK',
};

export function classifyFile(filePath: string): { icon: 'image' | 'video' | 'code' | 'file'; badge: string } {
  const norm = filePath.replace(/\\/g, '/');
  const base = norm.slice(norm.lastIndexOf('/') + 1).toLowerCase();
  if (base === '.gitignore' || base === '.gitattributes' || base === '.gitmodules') {
    return { icon: 'code', badge: 'GIT' };
  }
  if (isImageExtension(filePath)) return { icon: 'image', badge: 'IMG' };
  if (isVideoExtension(filePath)) return { icon: 'video', badge: 'VID' };
  const lang = detectLanguageFromPath(filePath);
  if (lang && lang !== 'text') {
    return { icon: 'code', badge: FILE_BADGE_MAP[lang] ?? lang.toUpperCase().slice(0, 4) };
  }
  return { icon: 'file', badge: '' };
}

export function FilesPanel({
  t,
  client,
  workspace,
  onOpenFile,
  onInsertMention,
  onOpenInEditor,
}: FilesPanelProps) {
  const [query, setQuery] = useState('');
  const [files, setFiles] = useState<WorkspaceFile[]>([]);
  const [truncated, setTruncated] = useState(false);
  const [loading, setLoading] = useState(Boolean(client && workspace));
  const [error, setError] = useState('');
  const reqGenRef = useRef(0);

  const loadFiles = useCallback(async (q: string) => {
    if (!client || !workspace) {
      reqGenRef.current++;
      setFiles([]);
      setTruncated(false);
      setError('');
      setLoading(false);
      return;
    }
    const gen = ++reqGenRef.current;
    setLoading(true);
    setError('');
    try {
      const res = await client.call<{
        files?: Array<{ name?: string; relative_path?: string; path?: string; size?: number }>;
        truncated?: boolean;
      }>('workspace/files', {
        workspace,
        query: q.trim(),
        limit: 200,
      });
      if (gen !== reqGenRef.current) return;
      const mapped: WorkspaceFile[] = Array.isArray(res?.files)
        ? res.files
            .map((f) => ({
              name: String(f.name ?? ''),
              relativePath: String(f.relative_path ?? f.path ?? f.name ?? ''),
              path: typeof f.path === 'string' ? f.path : undefined,
              size: typeof f.size === 'number' ? f.size : undefined,
            }))
            .filter((f) => Boolean(f.relativePath))
        : [];
      setFiles(mapped);
      setTruncated(Boolean(res?.truncated));
    } catch (err) {
      if (gen !== reqGenRef.current) return;
      setError(err instanceof Error ? err.message : 'Unable to list workspace files');
    } finally {
      if (gen === reqGenRef.current) setLoading(false);
    }
  }, [client, workspace]);

  useEffect(() => {
    setFiles([]);
    setTruncated(false);
    setError('');
    setLoading(Boolean(client && workspace));
  }, [workspace, client]);

  useEffect(() => {
    if (!workspace || !client) {
      reqGenRef.current++;
      setFiles([]);
      setTruncated(false);
      setError('');
      setLoading(false);
      return;
    }
    const id = window.setTimeout(() => {
      void loadFiles(query);
    }, query ? 180 : 0);
    return () => {
      window.clearTimeout(id);
      reqGenRef.current++;
    };
  }, [workspace, client, query, loadFiles]);

  if (!workspace) {
    return (
      <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
        {t.filesNoWorkspace}
      </div>
    );
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
        <div className="mx-files-search">
          <Search size={13} style={{ color: 'var(--mx-subtext)', flexShrink: 0 }} />
          <input
            type="text"
            className="mx-input"
            style={{ border: 'none', background: 'transparent', padding: 0, height: 28, fontSize: 12.5 }}
            placeholder={t.filesSearchPlaceholder}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            aria-label={t.filesSearchPlaceholder}
          />
        </div>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 30, height: 30, flexShrink: 0 }}
          onClick={() => void loadFiles(query)}
          disabled={loading}
          title={t.refresh}
          aria-label={t.refresh}
        >
          <RefreshCw size={13} className={loading ? 'mx-spin' : ''} />
        </button>
      </div>

      {error && (
        <div className="mx-card" style={{ borderColor: 'var(--mx-danger)', color: 'var(--mx-danger)', fontSize: 12 }}>
          {error}
        </div>
      )}

      {loading && files.length === 0 ? (
        <div className="mx-card mx-skeleton-card" aria-busy="true">
          <SkeletonLines widths={['88%', '76%', '92%', '68%', '82%', '74%']} height={12} gap={10} />
        </div>
      ) : files.length === 0 ? (
        <div className="mx-card" style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
          {t.filesEmpty}
        </div>
      ) : (
        <div className="mx-card" style={{ padding: 6, gap: 2 }}>
          {files.map((file) => {
            const cls = classifyFile(file.relativePath);
            return (
              <div key={file.relativePath} className="mx-files-row">
                <button
                  type="button"
                  className="mx-files-open"
                  onClick={() => onOpenFile(file.relativePath, file.name)}
                  title={file.relativePath}
                >
                  {cls.icon === 'image' ? (
                    <ImageIcon size={13} style={{ color: 'var(--mx-success)', flexShrink: 0 }} />
                  ) : cls.icon === 'video' ? (
                    <Film size={13} style={{ color: 'var(--mx-warning)', flexShrink: 0 }} />
                  ) : cls.icon === 'code' ? (
                    <FileCode2 size={13} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
                  ) : (
                    <FileIcon size={13} style={{ color: 'var(--mx-subtext)', flexShrink: 0 }} />
                  )}
                  <span className="mono mx-files-path">{file.relativePath}</span>
                  {cls.badge && (
                    <span className="mx-files-badge mono">{cls.badge}</span>
                  )}
                </button>
                {onOpenInEditor && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-files-mention"
                    style={{ width: 22, height: 22 }}
                    onClick={() => onOpenInEditor(file.relativePath)}
                    title={`${t.openInEditor}: ${file.relativePath}`}
                    aria-label={`${t.openInEditor} ${file.relativePath}`}
                  >
                    <ExternalLink size={12} />
                  </button>
                )}
                {onInsertMention && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-files-mention"
                    style={{ width: 22, height: 22 }}
                    onClick={() => onInsertMention(file.relativePath)}
                    title={`@${file.relativePath}`}
                    aria-label={`Mention ${file.relativePath}`}
                  >
                    <AtSign size={12} />
                  </button>
                )}
              </div>
            );
          })}
        </div>
      )}

      {truncated && (
        <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
          {t.filesTruncatedHint}
        </div>
      )}
    </div>
  );
}
