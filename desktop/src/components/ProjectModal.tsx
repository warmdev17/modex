import { useEffect, useState } from 'react';
import { FolderOpen, FolderPlus, X } from 'lucide-react';
import type { Dict } from '../i18n/strings';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { pickNativeDirectory } from '../lib/tauriNative';
import type { ModexWSClient } from '../lib/wsClient';

interface ProjectModalProps {
  t: Dict;
  open: boolean;
  client: ModexWSClient | null;
  defaultWorkspace: string;
  onClose: () => void;
  onCreated: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function ProjectModal({
  t,
  open,
  client,
  defaultWorkspace,
  onClose,
  onCreated,
  onToast,
}: ProjectModalProps) {
  const [createDir, setCreateDir] = useState(true);
  const [name, setName] = useState('');
  const [workspace, setWorkspace] = useState('');
  const [initGit, setInitGit] = useState(true);
  const [idemKey, setIdemKey] = useState(() => crypto.randomUUID());
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    setName('');
    const cleanBase = defaultWorkspace.replace(/[\\/]+$/, '');
    const sep = cleanBase.includes('\\') && !cleanBase.includes('/') ? '\\' : '/';
    setWorkspace(cleanBase ? `${cleanBase}${sep}new-project` : '');
    setInitGit(true);
    setCreateDir(true);
    setIdemKey(crypto.randomUUID());
  }, [defaultWorkspace, open]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose, open]);

  if (!open) return null;

  const submit = async () => {
    if (!client || !name.trim() || !workspace.trim()) return;
    setBusy(true);
    try {
      await client.call('projects/create', {
        name: name.trim(),
        workspace: workspace.trim(),
        create_dir: createDir,
        init_git: initGit,
        idempotency_key: idemKey,
      });
      onCreated();
      onClose();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed creating project', true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mx-modal-backdrop" onMouseDown={() => !busy && onClose()} role="dialog" aria-modal="true" aria-label={t.newProject}>
      <div className="mx-modal-card compact" onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head">
          <h3 className="mx-modal-title" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <FolderPlus size={16} style={{ color: 'var(--mx-accent)' }} />
            <span>{t.newProject}</span>
          </h3>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onClose}
            disabled={busy}
            title={t.close}
            aria-label={t.close}
          >
            <X size={16} />
          </button>
        </div>

        <div className="mx-modal-body">
          <div className="mx-seg" style={{ alignSelf: 'flex-start' }}>
            <button
              type="button"
              className={`mx-seg-item ${createDir ? 'active' : ''}`}
              onClick={() => setCreateDir(true)}
            >
              {t.createNewFolder}
            </button>
            <button
              type="button"
              className={`mx-seg-item ${!createDir ? 'active' : ''}`}
              onClick={() => setCreateDir(false)}
            >
              {t.existingFolder}
            </button>
          </div>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 5, fontSize: 12.5 }}>
            <span style={{ color: 'var(--mx-subtext)', fontWeight: 500 }}>{t.projectName}</span>
            <input
              type="text"
              className="mx-input"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="modex-app"
              autoFocus
            />
          </label>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 5, fontSize: 12.5 }}>
            <span style={{ color: 'var(--mx-subtext)', fontWeight: 500 }}>{t.projectPath}</span>
            <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
              <input
                type="text"
                className="mx-input mono"
                style={{ flex: 1, minWidth: 0 }}
                value={workspace}
                onChange={(e) => setWorkspace(e.target.value)}
                placeholder="/home/user/Workspace/project"
              />
              {isTauriRuntime() && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon mx-btn-outlined"
                  title={t.browseFolder}
                  aria-label={t.browseFolder}
                  style={{ width: 34, height: 34, flexShrink: 0 }}
                  onClick={() => {
                    void pickNativeDirectory({
                      title: t.browseFolder,
                      defaultPath: workspace || defaultWorkspace,
                    }).then((picked) => {
                      if (!picked) return;
                      setWorkspace(picked);
                      if (!createDir && !name.trim()) {
                        const base = picked.replace(/[\\/]+$/, '').split(/[\\/]/).pop() ?? '';
                        if (base) setName(base);
                      }
                    });
                  }}
                >
                  <FolderOpen size={14} />
                </button>
              )}
            </div>
          </label>

          <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}>
            <input type="checkbox" className="mx-checkbox" checked={initGit} onChange={(e) => setInitGit(e.target.checked)} />
            <span>{t.initGit}</span>
          </label>
        </div>

        <div className="mx-modal-foot">
          <button type="button" className="mx-btn mx-btn-outlined" onClick={onClose} disabled={busy}>
            {t.cancel}
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-primary"
            disabled={busy || !name.trim() || !workspace.trim()}
            onClick={submit}
          >
            {t.create}
          </button>
        </div>
      </div>
    </div>
  );
}
