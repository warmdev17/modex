import { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowDown, ArrowUp, Edit3, Pin, PinOff } from 'lucide-react';
import { ConfirmDialog } from '../ConfirmDialog';
import { Skeleton, SkeletonLines } from '../Skeleton';
import { ChatGlyph } from '../icons/ChatGlyph';
import type { Dict } from '../../i18n/strings';
import {
  MAX_SNIPPET_BODY_BYTES,
  expandSnippet,
  loadSnippetMeta,
  moveSnippetInMeta,
  normalizeSnippetName,
  parseSnippetTagsCsv,
  pruneSnippetMeta,
  saveSnippetMeta,
  sortSnippetsByMeta,
  subscribeSnippetMeta,
  togglePinnedInMeta,
  type SnippetMeta,
  type SnippetVars,
} from '../../lib/snippets';
import type { PromptSnippet } from '../../lib/types';

export interface SnippetsTabProps {
  t: Dict;
  open: boolean;
  snippets: PromptSnippet[];
  loading: boolean;
  pinnedNames?: ReadonlySet<string> | string[];
  snippetVars?: SnippetVars;
  onTogglePinSnippet?: (name: string) => void;
  onMoveSnippet?: (name: string, dir: -1 | 1) => void;
  onRefresh?: (opts?: { silent?: boolean }) => Promise<void> | void;
  onSaveSnippet: (input: {
    name: string;
    title?: string;
    description?: string;
    body: string;
    tags?: string[];
  }) => Promise<PromptSnippet>;
  onDeleteSnippet: (name: string) => Promise<boolean>;
  onInsertSnippet?: (body: string, snippetName: string) => void;
  onSubDialogOpenChange: (open: boolean) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function SnippetsTab({
  t,
  open,
  snippets,
  loading,
  pinnedNames,
  snippetVars,
  onTogglePinSnippet,
  onMoveSnippet,
  onRefresh,
  onSaveSnippet,
  onDeleteSnippet,
  onInsertSnippet,
  onSubDialogOpenChange,
  onToast,
}: SnippetsTabProps) {
  const [query, setQuery] = useState('');
  const [formOpen, setFormOpen] = useState(false);
  const [editingName, setEditingName] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [tagsText, setTagsText] = useState('');
  const [body, setBody] = useState('');
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<PromptSnippet | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [localMeta, setLocalMeta] = useState<SnippetMeta>(() => loadSnippetMeta());
  const localMetaRef = useRef(localMeta);
  localMetaRef.current = localMeta;

  const usesControlledPin = pinnedNames !== undefined;

  useEffect(() => {
    if (usesControlledPin) return;
    setLocalMeta(loadSnippetMeta());
    return subscribeSnippetMeta(() => {
      setLocalMeta(loadSnippetMeta());
    });
  }, [usesControlledPin]);

  const pinnedSet = useMemo(() => {
    if (pinnedNames !== undefined) {
      return pinnedNames instanceof Set ? pinnedNames : new Set(pinnedNames);
    }
    return new Set(localMeta.pinned);
  }, [localMeta.pinned, pinnedNames]);

  const orderedSnippets = useMemo(() => {
    if (usesControlledPin) {
      return sortSnippetsByMeta(snippets, { pinned: Array.from(pinnedSet), order: [] });
    }
    return sortSnippetsByMeta(snippets, localMeta);
  }, [localMeta, pinnedSet, snippets, usesControlledPin]);

  const groupIndexMap = useMemo(() => {
    const pinnedList = orderedSnippets.filter((s) => pinnedSet.has(s.name));
    const unpinnedList = orderedSnippets.filter((s) => !pinnedSet.has(s.name));
    const map = new Map<string, { idx: number; len: number }>();
    pinnedList.forEach((s, i) => map.set(s.name, { idx: i, len: pinnedList.length }));
    unpinnedList.forEach((s, i) => map.set(s.name, { idx: i, len: unpinnedList.length }));
    return map;
  }, [orderedSnippets, pinnedSet]);

  const handleTogglePin = (snippetName: string) => {
    if (onTogglePinSnippet) {
      onTogglePinSnippet(snippetName);
      return;
    }
    const prev = localMetaRef.current;
    const next = togglePinnedInMeta(prev, snippetName);
    if (next !== prev) {
      localMetaRef.current = next;
      setLocalMeta(next);
      saveSnippetMeta(next);
    }
  };

  const handleMove = (snippetName: string, dir: -1 | 1) => {
    if (onMoveSnippet) {
      onMoveSnippet(snippetName, dir);
      return;
    }
    const prev = localMetaRef.current;
    const next = moveSnippetInMeta(prev, snippets, snippetName, dir);
    if (next !== prev) {
      localMetaRef.current = next;
      setLocalMeta(next);
      saveSnippetMeta(next);
    }
  };

  useEffect(() => {
    if (!open) {
      setPendingDelete(null);
      setFormOpen(false);
      setEditingName(null);
      setFormError('');
    }
  }, [open]);

  useEffect(() => {
    onSubDialogOpenChange(Boolean(pendingDelete));
    return () => onSubDialogOpenChange(false);
  }, [onSubDialogOpenChange, pendingDelete]);

  const isFiltering = query.trim().length > 0;
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return orderedSnippets;
    return orderedSnippets.filter(
      (s) =>
        s.name.toLowerCase().includes(q) ||
        (s.title ?? '').toLowerCase().includes(q) ||
        (s.description ?? '').toLowerCase().includes(q) ||
        (s.tags ?? []).some((tg) => tg.toLowerCase().includes(q)) ||
        s.body.toLowerCase().includes(q),
    );
  }, [orderedSnippets, query]);

  const openNewForm = () => {
    setEditingName(null);
    setName('');
    setTitle('');
    setDescription('');
    setTagsText('');
    setBody('');
    setFormError('');
    setFormOpen(true);
  };

  const openEditForm = (s: PromptSnippet) => {
    setEditingName(s.name);
    setName(s.name);
    setTitle(s.title ?? '');
    setDescription(s.description ?? '');
    setTagsText((s.tags ?? []).join(', '));
    setBody(s.body);
    setFormError('');
    setFormOpen(true);
  };

  const submitForm = async (e: React.FormEvent) => {
    e.preventDefault();
    const targetName = editingName ?? normalizeSnippetName(name);
    if (!targetName) {
      setFormError('Slug must start with alphanumeric and match [a-z0-9._-]');
      return;
    }
    if (!body.trim()) {
      setFormError('Snippet body must not be empty');
      return;
    }
    if (new TextEncoder().encode(body).length > MAX_SNIPPET_BODY_BYTES) {
      setFormError(`Snippet body exceeds ${MAX_SNIPPET_BODY_BYTES} bytes limit`);
      return;
    }
    setSaving(true);
    setFormError('');
    try {
      const saved = await onSaveSnippet({
        name: targetName,
        title: title.trim() || undefined,
        description: description.trim() || undefined,
        tags: parseSnippetTagsCsv(tagsText),
        body,
      });
      setFormOpen(false);
      setEditingName(null);
      onToast(`${t.snippetSavedToast}: /${saved.name}`);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : 'Failed saving snippet');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
        <span style={{ fontSize: 12.5, color: 'var(--mx-subtext)', flex: '1 1 260px', minWidth: 0 }}>{t.snippetsSubtitle}</span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
          {onRefresh && (
            <button
              type="button"
              className="mx-btn mx-btn-icon mx-btn-outlined"
              style={{ width: 28, height: 28 }}
              title={t.snippetsRefresh}
              aria-label={t.snippetsRefresh}
              disabled={loading}
              onClick={() =>
                void Promise.resolve(onRefresh({ silent: false })).catch((err) =>
                  onToast(err instanceof Error ? err.message : 'Failed refreshing snippets', true),
                )
              }
            >
              <ChatGlyph name="refresh" size={12} className={loading ? 'mx-spin' : ''} />
            </button>
          )}
          <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" onClick={openNewForm}>
            <ChatGlyph name="new" size={12} />
            <span>{t.newSnippet}</span>
          </button>
        </div>
      </div>

      {formOpen && (
        <form className="mx-card" onSubmit={(e) => void submitForm(e)} style={{ display: 'flex', flexDirection: 'column', gap: 9 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <strong style={{ fontSize: 13 }}>{editingName ? `${t.editSnippet}: /${editingName}` : t.newSnippet}</strong>
            <button type="button" className="mx-btn mx-btn-icon" style={{ width: 26, height: 26 }} aria-label={t.close} onClick={() => setFormOpen(false)}>
              <ChatGlyph name="close" size={13} />
            </button>
          </div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: 8 }}>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
              <span style={{ color: 'var(--mx-subtext)' }}>{t.snippetNameLabel}</span>
              <input
                type="text"
                className="mx-input mono"
                value={name}
                disabled={Boolean(editingName)}
                placeholder={t.snippetNamePlaceholder}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
              <span style={{ color: 'var(--mx-subtext)' }}>{t.snippetTitleLabel}</span>
              <input type="text" className="mx-input" value={title} onChange={(e) => setTitle(e.target.value)} />
            </label>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
              <span style={{ color: 'var(--mx-subtext)' }}>{t.snippetDescriptionLabel}</span>
              <input
                type="text"
                className="mx-input"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </label>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
              <span style={{ color: 'var(--mx-subtext)' }}>{t.snippetTagsLabel}</span>
              <input
                type="text"
                className="mx-input"
                value={tagsText}
                placeholder="code, git"
                onChange={(e) => setTagsText(e.target.value)}
              />
            </label>
          </div>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
            <span style={{ color: 'var(--mx-subtext)' }}>{t.snippetBodyLabel}</span>
            <textarea
              rows={4}
              className="mx-input mono"
              style={{ minHeight: 88, resize: 'vertical', paddingTop: 8, paddingBottom: 8 }}
              value={body}
              placeholder={t.snippetBodyPlaceholder}
              onChange={(e) => setBody(e.target.value)}
            />
            <span style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{t.snippetVarsHint}</span>
          </label>

          {formError && <div style={{ fontSize: 12, color: 'var(--mx-danger)' }}>{formError}</div>}

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
            <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={() => setFormOpen(false)}>
              {t.cancel}
            </button>
            <button type="submit" className="mx-btn mx-btn-sm mx-btn-primary" disabled={saving}>
              {saving ? '…' : t.snippetSave}
            </button>
          </div>
        </form>
      )}

      <input
        type="text"
        className="mx-input"
        placeholder={t.snippetsSearchPlaceholder}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />

      {loading && snippets.length === 0 ? (
        <div className="mx-sheet-group mx-skeleton-card" aria-busy="true" aria-label="Loading snippets">
          {[0, 1, 2].map((idx) => (
            <div key={idx} className="mx-sheet-row" style={{ gap: 10 }}>
              <div style={{ flex: 1 }}>
                <SkeletonLines widths={['36%', '72%']} height={11} gap={7} />
              </div>
              <div style={{ display: 'flex', gap: 6 }}>
                <Skeleton width={56} height={26} radius={999} />
                <Skeleton circle width={28} height={28} />
                <Skeleton circle width={28} height={28} />
              </div>
            </div>
          ))}
        </div>
      ) : filtered.length === 0 ? (
        <div style={{ padding: '18px 12px', textAlign: 'center', fontSize: 12.5, color: 'var(--mx-subtext)' }}>
          {t.snippetEmpty}
        </div>
      ) : (
        <div className="mx-sheet-group">
          {filtered.map((s) => {
            const isPinned = pinnedSet.has(s.name);
            const groupPos = groupIndexMap.get(s.name) ?? { idx: 0, len: 1 };
            const disableUp = isFiltering || groupPos.idx <= 0;
            const disableDown = isFiltering || groupPos.idx >= groupPos.len - 1;
            return (
              <div key={s.name} className="mx-sheet-row" style={{ alignItems: 'flex-start', gap: 10 }}>
                <div className="mx-sheet-row-text" style={{ minWidth: 0, flex: 1 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                    {isPinned && (
                      <Pin
                        size={11}
                        aria-label={t.snippetPinned}
                        style={{ color: 'var(--mx-accent)', flexShrink: 0 }}
                      />
                    )}
                    <span className="mono" style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--mx-accent)' }}>
                      /{s.name}
                    </span>
                    {s.title && <span className="mx-sheet-row-title">{s.title}</span>}
                    {s.tags?.map((tg) => (
                      <span key={tg} className="mx-pill" style={{ height: 18, fontSize: 10.5 }}>
                        {tg}
                      </span>
                    ))}
                  </div>
                  {s.description && <span className="mx-sheet-row-desc">{s.description}</span>}
                  <div
                    className="mono"
                    style={{
                      fontSize: 11.5,
                      color: 'var(--mx-subtext)',
                      whiteSpace: 'nowrap',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      marginTop: 2,
                    }}
                  >
                    {s.body}
                  </div>
                </div>
                <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0, flexWrap: 'wrap', justifyContent: 'flex-end' }}>
                  {onInsertSnippet && (
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-primary"
                      onClick={() => onInsertSnippet(expandSnippet(s.body, '', snippetVars), s.name)}
                    >
                      {t.snippetInsert}
                    </button>
                  )}
                  <button
                    type="button"
                    className={`mx-btn mx-btn-icon mx-btn-outlined mx-snippet-pin-btn${isPinned ? ' pinned' : ''}`}
                    style={{ width: 28, height: 28 }}
                    title={`${isPinned ? t.snippetUnpin : t.snippetPin} /${s.name}`}
                    aria-label={`${isPinned ? t.snippetUnpin : t.snippetPin} /${s.name}`}
                    aria-pressed={isPinned}
                    onClick={() => handleTogglePin(s.name)}
                  >
                    {isPinned ? <PinOff size={13} /> : <Pin size={13} />}
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    style={{ width: 28, height: 28 }}
                    disabled={disableUp}
                    title={`${t.snippetMoveUp} /${s.name}`}
                    aria-label={`${t.snippetMoveUp} /${s.name}`}
                    onClick={() => handleMove(s.name, -1)}
                  >
                    <ArrowUp size={13} />
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    style={{ width: 28, height: 28 }}
                    disabled={disableDown}
                    title={`${t.snippetMoveDown} /${s.name}`}
                    aria-label={`${t.snippetMoveDown} /${s.name}`}
                    onClick={() => handleMove(s.name, 1)}
                  >
                    <ArrowDown size={13} />
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    style={{ width: 28, height: 28 }}
                    title={`${t.editSnippet} /${s.name}`}
                    aria-label={`${t.editSnippet} /${s.name}`}
                    onClick={() => openEditForm(s)}
                  >
                    <Edit3 size={13} />
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 28, height: 28, color: 'var(--mx-danger)' }}
                    title={`${t.deleteAction} /${s.name}`}
                    aria-label={`${t.deleteAction} /${s.name}`}
                    onClick={() => setPendingDelete(s)}
                  >
                    <ChatGlyph name="delete" size={13} />
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      <ConfirmDialog
        open={Boolean(pendingDelete)}
        title={t.snippetDeleteConfirmTitle}
        message={`${t.snippetDeleteConfirmMsg}${pendingDelete ? ` (/${pendingDelete.name})` : ''}`}
        confirmLabel={t.deleteAction}
        cancelLabel={t.cancel}
        danger
        busy={deleting}
        onConfirm={() => {
          if (!pendingDelete) return;
          const target = pendingDelete;
          setDeleting(true);
          void onDeleteSnippet(target.name)
            .then(() => {
              if (!usesControlledPin) {
                const prev = localMetaRef.current;
                const next = pruneSnippetMeta(prev, target.name);
                if (next !== prev) {
                  localMetaRef.current = next;
                  setLocalMeta(next);
                  saveSnippetMeta(next);
                }
              }
              setPendingDelete(null);
              onToast(`${t.snippetDeletedToast}: /${target.name}`);
            })
            .catch((err) => {
              onToast(err instanceof Error ? err.message : 'Delete failed', true);
            })
            .finally(() => setDeleting(false));
        }}
        onCancel={() => !deleting && setPendingDelete(null)}
      />
    </div>
  );
}
