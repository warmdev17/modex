import { useEffect, useRef, useState } from 'react';
import { Loader2, Paperclip, Send, Square, X } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import type { Dict } from '../i18n/strings';
import { parseWorkspaceFiles } from '../lib/parsers';
import type {
  AgentInfo,
  AttachmentItem,
  DetailLevel,
  ModelInfo,
  SlashCommand,
  WorkspaceFile,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface ComposerProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  activeAgent: string;
  agents: AgentInfo[];
  workspace: string;
  models: ModelInfo[];
  activeModel: string;
  activeMode: string;
  availableModes: string[];
  activeTurnId: string;
  turnStartedAt: number;
  pendingTurn: boolean;
  stoppingTurn: boolean;
  draftText: string;
  attachments: AttachmentItem[];
  slashCommands: SlashCommand[];
  onChangeDraft: (next: string) => void;
  onChangeAttachments: (next: AttachmentItem[] | ((prev: AttachmentItem[]) => AttachmentItem[])) => void;
  onSend: () => void;
  onInterrupt: () => void;
  onChangeModel: (model: string) => void;
  onChangeMode: (mode: string) => void;
  onChangeDetail: (d: DetailLevel) => void;
  onToggleTerminal: () => void;
  onToggleInspector: () => void;
  onOpenSettings: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

interface AutocompleteOption {
  id: string;
  label: string;
  desc: string;
  insertText: string;
  runImmediately?: boolean;
}

export function Composer({
  t,
  client,
  activeThreadId,
  activeAgent,
  agents,
  workspace,
  models,
  activeModel,
  activeMode,
  availableModes,
  activeTurnId,
  turnStartedAt,
  pendingTurn,
  stoppingTurn,
  draftText,
  attachments,
  slashCommands,
  onChangeDraft,
  onChangeAttachments,
  onSend,
  onInterrupt,
  onChangeModel,
  onChangeMode,
  onChangeDetail,
  onToggleTerminal,
  onToggleInspector,
  onOpenSettings,
  onToast,
}: ComposerProps) {
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const [uploading, setUploading] = useState(false);
  const [elapsedSec, setElapsedSec] = useState(0);
  const [atFiles, setAtFiles] = useState<WorkspaceFile[]>([]);
  const [selIndex, setSelIndex] = useState(0);

  const isBusy = Boolean(activeTurnId) || pendingTurn;
  const isPlan = activeMode === 'plan';
  const defaultBuildMode = availableModes.find((m) => m !== 'plan') || 'default';
  const agInfo = agents.find((a) => a.id === activeAgent);
  const canSteer = Boolean(activeTurnId) && (agInfo?.capabilities.includes('steer') ?? false);
  const canChangeModelInSession = !activeThreadId || (agInfo?.capabilities.includes('session_options') ?? false);

  useEffect(() => {
    if (!isBusy) {
      setElapsedSec(0);
      return;
    }
    const base = turnStartedAt || Date.now();
    const tick = () => setElapsedSec(Math.max(0, Math.floor((Date.now() - base) / 1000)));
    tick();
    const id = window.setInterval(tick, 1000);
    return () => window.clearInterval(id);
  }, [isBusy, turnStartedAt]);

  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(200, Math.max(44, el.scrollHeight))}px`;
  }, [draftText]);

  // Detect active /command or @file query at end of prompt
  const slashMatch = !isBusy ? /(?:^|\s)\/([a-zA-Z0-9_-]*)$/.exec(draftText) : null;
  const atMatch = !slashMatch ? /(?:^|\s)@([^\s@]*)$/.exec(draftText) : null;

  useEffect(() => {
    if (!atMatch || !client || !workspace) {
      setAtFiles([]);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      client
        .call('workspace/files', { workspace, query: atMatch[1], limit: 15 })
        .then((res) => {
          if (!cancelled) setAtFiles(parseWorkspaceFiles(res));
        })
        .catch(() => {
          if (!cancelled) setAtFiles([]);
        });
    }, 90);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [atMatch?.[1], client, workspace]);

  const builtinCommands: AutocompleteOption[] = [
    { id: 'builtin-plan', label: '/plan', desc: 'Switch to Plan mode', insertText: '/plan', runImmediately: true },
    { id: 'builtin-default', label: '/default', desc: 'Switch to Default build mode', insertText: '/default', runImmediately: true },
    { id: 'builtin-vibe', label: '/vibe', desc: 'Vibe detail mode (compact steps)', insertText: '/vibe', runImmediately: true },
    { id: 'builtin-tech', label: '/tech', desc: 'Tech detail mode (expanded steps)', insertText: '/tech', runImmediately: true },
    { id: 'builtin-term', label: '/terminal', desc: 'Toggle PTY Terminal drawer', insertText: '/terminal', runImmediately: true },
    { id: 'builtin-insp', label: '/inspector', desc: 'Toggle Git & Session Inspector', insertText: '/inspector', runImmediately: true },
    { id: 'builtin-set', label: '/settings', desc: 'Open Desktop & Host Settings', insertText: '/settings', runImmediately: true },
  ];

  const popupOptions: AutocompleteOption[] = slashMatch
    ? [
        ...builtinCommands,
        ...slashCommands.map((c) => ({
          id: `cmd-${c.name}`,
          label: `/${c.name}`,
          desc: c.description,
          insertText: `/${c.name} `,
        })),
      ].filter((o) => o.label.slice(1).toLowerCase().includes(slashMatch[1].toLowerCase()))
    : atMatch
      ? atFiles.map((f) => ({
          id: `file-${f.relativePath}`,
          label: `@${f.relativePath}`,
          desc: f.name,
          insertText: `@${f.relativePath} `,
        }))
      : [];

  useEffect(() => {
    setSelIndex(0);
  }, [slashMatch?.[1], atMatch?.[1], popupOptions.length]);

  const applyLocalSlashCommand = (cmd: string): boolean => {
    const clean = cmd.trim().toLowerCase();
    if (clean === '/plan') {
      onChangeMode('plan');
      return true;
    }
    if (clean === '/default' || clean === '/build') {
      onChangeMode(defaultBuildMode);
      return true;
    }
    if (clean === '/vibe') {
      onChangeDetail('vibe');
      return true;
    }
    if (clean === '/tech') {
      onChangeDetail('tech');
      return true;
    }
    if (clean === '/terminal') {
      onToggleTerminal();
      return true;
    }
    if (clean === '/inspector') {
      onToggleInspector();
      return true;
    }
    if (clean === '/settings') {
      onOpenSettings();
      return true;
    }
    return false;
  };

  const applyOption = (opt: AutocompleteOption) => {
    if (opt.runImmediately && draftText.trim().startsWith('/')) {
      applyLocalSlashCommand(opt.insertText);
      onChangeDraft('');
      return;
    }
    if (slashMatch) {
      const start = draftText.length - slashMatch[1].length - 1;
      onChangeDraft(`${draftText.slice(0, start)}${opt.insertText}`);
    } else if (atMatch) {
      const start = draftText.length - atMatch[1].length - 1;
      onChangeDraft(`${draftText.slice(0, start)}${opt.insertText}`);
    }
    textareaRef.current?.focus();
  };

  const uploadFiles = async (files: FileList | File[]) => {
    if (!client) return;
    const list = Array.from(files);
    if (list.length === 0) return;
    setUploading(true);
    try {
      const uploaded: AttachmentItem[] = [];
      for (const f of list) {
        uploaded.push(await client.uploadAttachment(f));
      }
      onChangeAttachments((prev) => [...prev, ...uploaded]);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Upload failed', true);
    } finally {
      setUploading(false);
    }
  };

  const submitOrLocal = () => {
    if (stoppingTurn || pendingTurn || (isBusy && !canSteer)) return;
    if (draftText.trim().startsWith('/') && applyLocalSlashCommand(draftText)) {
      onChangeDraft('');
      return;
    }
    onSend();
  };

  const rect = textareaRef.current?.getBoundingClientRect();

  return (
    <div
      className="mx-composer-outer"
      onDragOver={(e) => {
        e.preventDefault();
      }}
      onDrop={(e) => {
        e.preventDefault();
        if (e.dataTransfer?.files?.length) {
          void uploadFiles(e.dataTransfer.files);
        }
      }}
    >
      {popupOptions.length > 0 && rect && (
        <div
          className="mx-popup-menu"
          style={{
            left: Math.max(16, rect.left),
            bottom: window.innerHeight - rect.top + 14,
          }}
        >
          {popupOptions.slice(0, 12).map((opt, idx) => (
            <button
              key={opt.id}
              type="button"
              className={`mx-popup-row ${idx === selIndex ? 'selected' : ''}`}
              onMouseDown={(e) => {
                e.preventDefault();
                applyOption(opt);
              }}
            >
              <span className="mono" style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--mx-accent)' }}>
                {opt.label}
              </span>
              <span style={{ fontSize: 12, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {opt.desc}
              </span>
            </button>
          ))}
        </div>
      )}

      <div className="mx-composer-inner">
        <div className={`mx-composer-card ${isPlan ? 'plan-mode' : ''}`}>
          {attachments.length > 0 && (
            <div className="mx-att-row">
              {attachments.map((att, idx) => (
                <span key={`${att.path}-${idx}`} className="mx-att-chip">
                  <span>{att.name}</span>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 18, height: 18 }}
                    aria-label="Remove attachment"
                    onClick={() => onChangeAttachments((prev) => prev.filter((_, i) => i !== idx))}
                  >
                    <X size={12} />
                  </button>
                </span>
              ))}
            </div>
          )}

          <textarea
            ref={textareaRef}
            rows={2}
            className="mx-composer-textarea"
            value={draftText}
            placeholder={isBusy && canSteer ? t.steerPlaceholder : t.startPromptPlaceholder}
            onChange={(e) => onChangeDraft(e.target.value)}
            onPaste={(e) => {
              const items = Array.from(e.clipboardData?.files ?? []);
              if (items.length > 0) {
                e.preventDefault();
                void uploadFiles(items);
              }
            }}
            onKeyDown={(e) => {
              if (popupOptions.length > 0) {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  setSelIndex((i) => Math.min(popupOptions.slice(0, 12).length - 1, i + 1));
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  setSelIndex((i) => Math.max(0, i - 1));
                  return;
                }
                if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) {
                  e.preventDefault();
                  applyOption(popupOptions[selIndex] ?? popupOptions[0]);
                  return;
                }
              }

              if (e.key === 'Tab' && e.shiftKey) {
                e.preventDefault();
                if (agInfo?.capabilities.includes('plan_mode')) {
                  onChangeMode(isPlan ? defaultBuildMode : 'plan');
                }
                return;
              }

              if (e.key === 'Backspace' && draftText === '' && attachments.length > 0) {
                e.preventDefault();
                onChangeAttachments((prev) => prev.slice(0, -1));
                return;
              }

              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                submitOrLocal();
              }
            }}
          />

          <div className="mx-composer-bottom">
            <div className="mx-composer-left">
              <input
                ref={fileInputRef}
                type="file"
                multiple
                style={{ display: 'none' }}
                onChange={(e) => {
                  if (e.target.files?.length) {
                    void uploadFiles(e.target.files);
                    e.target.value = '';
                  }
                }}
              />
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={uploading}
                onClick={() => fileInputRef.current?.click()}
                title={t.attachFiles}
              >
                {uploading ? <Loader2 size={13} className="mx-spin" /> : <Paperclip size={13} />}
              </button>

              {activeAgent && (
                <span className="mx-pill" style={{ height: 28 }}>
                  <AgentIcon agent={activeAgent} size={14} />
                  <span>{agInfo?.label || activeAgent}</span>
                </span>
              )}

              {activeThreadId && models.length > 0 && canChangeModelInSession ? (
                <select
                  className="mx-select"
                  style={{ width: 'auto', maxWidth: 220, height: 28, fontSize: 12 }}
                  value={activeModel}
                  onChange={(e) => onChangeModel(e.target.value)}
                  aria-label={t.modelLabel}
                >
                  {models.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.displayName || m.id}
                    </option>
                  ))}
                </select>
              ) : activeModel ? (
                <span className="mx-pill mono" style={{ height: 28, fontSize: 11.5 }}>
                  {activeModel}
                </span>
              ) : null}

              {isPlan && (
                <span
                  className="mx-pill"
                  style={{
                    height: 28,
                    background: 'var(--mx-plan-container)',
                    borderColor: 'var(--mx-plan)',
                    color: 'var(--mx-plan)',
                    fontWeight: 600,
                  }}
                >
                  {t.plan}
                </span>
              )}
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              {isBusy && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-danger"
                  disabled={stoppingTurn}
                  onClick={onInterrupt}
                  title={t.interruptHint}
                >
                  {stoppingTurn ? <Loader2 size={13} className="mx-spin" /> : <Square size={12} />}
                  <span>{t.stop}</span>
                </button>
              )}

              <button
                type="button"
                className={`mx-btn mx-btn-sm ${isPlan ? 'mx-btn-plan' : 'mx-btn-primary'}`}
                disabled={(!draftText.trim() && attachments.length === 0) || stoppingTurn || (isBusy && !canSteer)}
                onClick={submitOrLocal}
              >
                <Send size={13} />
                <span>{t.send}</span>
              </button>
            </div>
          </div>
        </div>
      </div>

      <div className="mx-composer-pulse">
        {isBusy ? (
          <>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, color: 'var(--mx-accent)' }}>
              <Loader2 size={12} className="mx-spin" />
              <span className="tabular">
                {stoppingTurn ? 'Stopping turn…' : `${t.working} · ${elapsedSec}s`}
              </span>
            </span>
            <span>{t.interruptHint}</span>
          </>
        ) : (
          <>
            <span>Shift+Tab {t.modeLabel.toLowerCase()} · Ctrl+V image</span>
            <span>@ file · / cmd</span>
          </>
        )}
      </div>
    </div>
  );
}
