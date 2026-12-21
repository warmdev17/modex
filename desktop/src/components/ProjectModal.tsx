import { useEffect, useState } from 'react';
import { FolderPlus, X } from 'lucide-react';
import type { Dict } from '../i18n/strings';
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
          <button type="button" className="mx-btn mx-btn-icon" onClick={onClose} disabled={busy}>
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
            <input
              type="text"
              className="mx-input mono"
              value={workspace}
              onChange={(e) => setWorkspace(e.target.value)}
              placeholder="/home/user/Workspace/project"
            />
          </label>

          <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}>
            <input type="checkbox" checked={initGit} onChange={(e) => setInitGit(e.target.checked)} />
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
