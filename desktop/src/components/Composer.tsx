import { useEffect, useRef, useState } from 'react';
import { ListPlus, Loader2, Pencil, Shield, ShieldAlert, X } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { ModexSelect, type ModexSelectOption } from './ModexSelect';
import { ModelEffortPopover } from './ModelEffortPopover';
import { Skeleton } from './Skeleton';
import type { Dict, Lang } from '../i18n/strings';
import { ComposerHistory, type ComposerSnapshot } from '../lib/composerHistory';
import { formatKeySpecLabel, isMacPlatform } from '../lib/keybindings';
import { ANTIGRAVITY_START_MODES, formatEffortLabel, parseWorkspaceFiles, permissionProfileLabel } from '../lib/parsers';
import type { QueuedFollowUp } from '../lib/followUpQueue';
import { expandSnippet, normalizeSnippetName } from '../lib/snippets';
import { IDLE_UPLOAD_PROGRESS, UploadQueue, type UploadQueueProgress } from '../lib/uploadQueue';
import {
  appendVoiceTranscript,
  cancelSpeechRecognition,
  getSpeechRecognitionCtor,
  isSpeechRecognitionSupported,
  loadVoiceLangPref,
  nextVoiceLangPref,
  resolveSpeechLocale,
  saveVoiceLangPref,
  voiceLangShortLabel,
  type SpeechRecognitionInstance,
  type VoiceLangPref,
} from '../lib/speech';
import type {
  AgentInfo,
  AttachmentItem,
  DetailLevel,
  EffortOption,
  ModeOption,
  ModelInfo,
  PromptSnippet,
  SessionOption,
  SessionPermissionState,
  SlashCommand,
  WorkspaceFile,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface ComposerProps {
  t: Dict;
  lang?: Lang;
  client: ModexWSClient | null;
  activeThreadId: string;
  activeAgent: string;
  agents: AgentInfo[];
  workspace: string;
  models: ModelInfo[];
  loadingModels?: boolean;
  loadingPermissions?: boolean;
  activeModel: string;
  activeEffort: string;
  activeMode: string;
  availableModes: string[];
  modeOptions: ModeOption[];
  thoughtOptions: EffortOption[];
  plannerOption: SessionOption | null;
  executorOption: SessionOption | null;
  permissionState: SessionPermissionState | null;
  activeTurnId: string;
  turnStartedAt?: number;
  pendingTurn: boolean;
  stoppingTurn: boolean;
  draftText: string;
  attachments: AttachmentItem[];
  slashCommands: SlashCommand[];
  snippets?: PromptSnippet[];
  transparentComposer?: boolean;
  sendOnEnter?: boolean;
  showComposerHints?: boolean;
  modeShortcut?: string;
  onChangeDraft: (next: string) => void;
  onChangeAttachments: (next: AttachmentItem[] | ((prev: AttachmentItem[]) => AttachmentItem[])) => void;
  onSend: (textOverride?: string) => void;
  queuedFollowUps?: QueuedFollowUp[];
  followUpQueuePaused?: boolean;
  onEnqueueFollowUp?: (text: string) => boolean | void;
  onRemoveQueuedFollowUp?: (id: string) => void;
  onEditQueuedFollowUp?: (id: string) => void;
  onClearQueuedFollowUps?: () => void;
  onDispatchNextFollowUp?: () => void;
  onInterrupt: () => void;
  onChangeModel: (model: string) => unknown;
  onChangeEffort: (effort: string) => unknown;
  onChangeModelAndEffort?: (model: string, effort: string) => unknown;
  userDefaultModel?: string;
  userDefaultEffort?: string;
  onSetDefaultModel?: (modelId: string, effort: string) => void;
  onClearDefaultModel?: () => void;
  onChangeMode: (mode: string) => void;
  onChangeOption: (optionId: string, value: string) => void;
  onLoadPermissions: () => void;
  onChangePermissionProfile: (profileId: string) => void;
  onChangeDetail?: (d: DetailLevel) => void;
  onToggleTerminal: () => void;
  onToggleInspector: () => void;
  onOpenSettings: () => void;
  onOpenSnippets?: () => void;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

interface AutocompleteOption {
  id: string;
  label: string;
  desc: string;
  insertText: string;
  runImmediately?: boolean;
  replaceSpanLength?: number;
  isSnippet?: boolean;
  snippetName?: string;
}

function ComposerImageTile({
  att,
  index,
  client,
  onRemove,
  onPreviewImage,
}: {
  att: AttachmentItem;
  index: number;
  client: ModexWSClient | null;
  onRemove: () => void;
  onPreviewImage: (src: string, alt: string) => void;
}) {
  const [blobUrl, setBlobUrl] = useState<string>('');

  useEffect(() => {
    if (!client || !att.path) return;
    let cancelled = false;
    let createdUrl = '';
    const ctrl = new AbortController();
    client
      .fetchAttachmentObjectUrl(att.path, ctrl.signal)
      .then((u) => {
        if (cancelled) {
          URL.revokeObjectURL(u);
          return;
        }
        createdUrl = u;
        setBlobUrl(u);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
      ctrl.abort();
      if (createdUrl) URL.revokeObjectURL(createdUrl);
    };
  }, [att.path, client]);

  const caption = att.name && !att.name.startsWith('clip-') ? att.name : `Image #${index + 1}`;

  return (
    <div className="mx-att-tile" title={caption}>
      <button
        type="button"
        className="mx-att-tile-btn"
        disabled={!blobUrl}
        onClick={() => {
          if (blobUrl) onPreviewImage(blobUrl, caption);
        }}
        aria-label={`Preview ${caption}`}
      >
        {blobUrl ? (
          <img className="mx-att-tile-img" src={blobUrl} alt={caption} />
        ) : (
          <ChatGlyph name="image" size={20} style={{ color: 'var(--mx-accent)' }} />
        )}
      </button>
      <button
        type="button"
        className="mx-att-tile-remove"
        aria-label="Remove attachment"
        onClick={(e) => {
          e.stopPropagation();
          onRemove();
        }}
      >
        <ChatGlyph name="close" size={11} />
      </button>
    </div>
  );
}

export function Composer({
  t,
  lang = 'en',
  client,
  activeThreadId,
  activeAgent,
  agents,
  workspace,
  models,
  loadingModels = false,
  loadingPermissions = false,
  activeModel,
  activeEffort,
  activeMode,
  availableModes,
  modeOptions,
  thoughtOptions,
  plannerOption,
  executorOption,
  permissionState,
  activeTurnId,
  pendingTurn,
  stoppingTurn,
  draftText,
  attachments,
  slashCommands,
  snippets = [],
  transparentComposer = false,
  sendOnEnter = true,
  showComposerHints = true,
  modeShortcut = 'ctrl+m',
  onChangeDraft,
  onChangeAttachments,
  onSend,
  queuedFollowUps = [],
  followUpQueuePaused = false,
  onEnqueueFollowUp,
  onRemoveQueuedFollowUp,
  onEditQueuedFollowUp,
  onClearQueuedFollowUps,
  onDispatchNextFollowUp,
  onInterrupt,
  onChangeModel,
  onChangeEffort,
  onChangeModelAndEffort,
  userDefaultModel,
  userDefaultEffort,
  onSetDefaultModel,
  onClearDefaultModel,
  onChangeMode,
  onChangeOption,
  onLoadPermissions,
  onChangePermissionProfile,
  onToggleTerminal,
  onToggleInspector,
  onOpenSettings,
  onOpenSnippets,
  onPreviewImage,
  onOpenAttachment,
  onToast,
}: ComposerProps) {
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const permRef = useRef<HTMLDivElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const [uploadProgress, setUploadProgress] = useState<UploadQueueProgress>(IDLE_UPLOAD_PROGRESS);
  const clientRef = useRef(client);
  clientRef.current = client;
  const onChangeAttachmentsRef = useRef(onChangeAttachments);
  onChangeAttachmentsRef.current = onChangeAttachments;
  const mountedRef = useRef(true);
  const uploadQueueRef = useRef<UploadQueue<AttachmentItem> | null>(null);
  const prevClientRef = useRef(client);
  const prevUploadThreadIdRef = useRef(activeThreadId);
  const [permOpen, setPermOpen] = useState(false);
  const [atFiles, setAtFiles] = useState<WorkspaceFile[]>([]);
  const [selIndex, setSelIndex] = useState(0);
  const [dismissedPopupKey, setDismissedPopupKey] = useState<string | null>(null);
  const [localDraft, setLocalDraft] = useState(draftText);
  const latestDraftRef = useRef(draftText);
  const lastSyncedRef = useRef(draftText);
  const historyRef = useRef<ComposerHistory>(new ComposerHistory(draftText));
  const isComposingRef = useRef(false);
  const syncTimerRef = useRef<number | null>(null);
  const resizeRafRef = useRef<number | null>(null);
  const lastHeightRef = useRef<number>(0);

  const [dictating, setDictating] = useState(false);
  const [stoppingVoice, setStoppingVoice] = useState(false);
  const [interimTranscript, setInterimTranscript] = useState('');
  const [voiceLang, setVoiceLang] = useState<VoiceLangPref>(() => loadVoiceLangPref());
  const voiceLangRef = useRef<VoiceLangPref>(voiceLang);
  voiceLangRef.current = voiceLang;
  const speechRecRef = useRef<SpeechRecognitionInstance | null>(null);
  const activeThreadIdRef = useRef(activeThreadId);
  activeThreadIdRef.current = activeThreadId;
  const dictateThreadIdRef = useRef('');
  const stoppingVoiceRef = useRef(false);
  const stopTimeoutRef = useRef<number | null>(null);
  const voiceRestartTimerRef = useRef<number | null>(null);
  const voiceStartGenRef = useRef(0);
  const pendingVoicePartsRef = useRef<string[]>([]);
  const onChangeDraftRef = useRef(onChangeDraft);
  onChangeDraftRef.current = onChangeDraft;
  const langRef = useRef(lang);
  langRef.current = lang;
  const tRef = useRef(t);
  tRef.current = t;
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;
  const speechSupported = isSpeechRecognitionSupported();

  const clearVoiceTimers = () => {
    if (stopTimeoutRef.current !== null) {
      window.clearTimeout(stopTimeoutRef.current);
      stopTimeoutRef.current = null;
    }
    if (voiceRestartTimerRef.current !== null) {
      window.clearTimeout(voiceRestartTimerRef.current);
      voiceRestartTimerRef.current = null;
    }
  };

  const cancelDictation = () => {
    voiceStartGenRef.current += 1;
    clearVoiceTimers();
    const rec = speechRecRef.current;
    speechRecRef.current = null;
    dictateThreadIdRef.current = '';
    stoppingVoiceRef.current = false;
    pendingVoicePartsRef.current = [];
    cancelSpeechRecognition(rec);
    setDictating(false);
    setStoppingVoice(false);
    setInterimTranscript('');
  };

  const stopDictation = () => {
    if (stoppingVoiceRef.current) {
      cancelDictation();
      return;
    }
    const rec = speechRecRef.current;
    if (!rec) {
      cancelDictation();
      return;
    }
    stoppingVoiceRef.current = true;
    setStoppingVoice(true);
    setInterimTranscript('');
    if (stopTimeoutRef.current !== null) {
      window.clearTimeout(stopTimeoutRef.current);
    }
    stopTimeoutRef.current = window.setTimeout(() => {
      if (speechRecRef.current === rec && stoppingVoiceRef.current) {
        cancelDictation();
      }
    }, 1500);
    try {
      rec.stop();
    } catch {
      cancelDictation();
    }
  };

  const startDictation = (langOverride?: VoiceLangPref, expectedGen?: number) => {
    if (expectedGen !== undefined && expectedGen !== voiceStartGenRef.current) return;
    const Ctor = getSpeechRecognitionCtor();
    if (!Ctor) {
      onToastRef.current(tRef.current.voiceUnsupportedToast, true);
      return;
    }
    cancelDictation();
    try {
      const rec = new Ctor();
      let lastFinalIdx = -1;
      rec.lang = resolveSpeechLocale(langRef.current, langOverride ?? voiceLangRef.current);
      rec.continuous = true;
      rec.interimResults = true;
      rec.maxAlternatives = 1;
      speechRecRef.current = rec;
      dictateThreadIdRef.current = activeThreadIdRef.current;
      stoppingVoiceRef.current = false;
      setDictating(true);
      setStoppingVoice(false);
      setInterimTranscript('');

      rec.onresult = (ev) => {
        if (speechRecRef.current !== rec || dictateThreadIdRef.current !== activeThreadIdRef.current) return;
        const startIdx = typeof ev.resultIndex === 'number' && ev.resultIndex >= 0 ? ev.resultIndex : 0;
        const finalParts: string[] = [];
        const interimParts: string[] = [];
        for (let i = startIdx; i < ev.results.length; i += 1) {
          const res = ev.results[i];
          const text = String(res?.[0]?.transcript ?? '').trim();
          if (!text) continue;
          if (res?.isFinal) {
            if (i <= lastFinalIdx) continue;
            lastFinalIdx = i;
            finalParts.push(text);
          } else if (!stoppingVoiceRef.current) {
            interimParts.push(text);
          }
        }
        if (finalParts.length > 0) {
          const chunk = finalParts.join(' ');
          if (isComposingRef.current) {
            pendingVoicePartsRef.current.push(chunk);
          } else {
            const next = appendVoiceTranscript(latestDraftRef.current, chunk);
            if (syncTimerRef.current !== null) {
              window.clearTimeout(syncTimerRef.current);
              syncTimerRef.current = null;
            }
            latestDraftRef.current = next;
            lastSyncedRef.current = next;
            setLocalDraft(next);
            onChangeDraftRef.current(next);
          }
        }
        if (!stoppingVoiceRef.current) {
          setInterimTranscript(interimParts.join(' ').trim());
        }
      };

      rec.onerror = (ev) => {
        if (speechRecRef.current !== rec) return;
        const wasStopping = stoppingVoiceRef.current;
        clearVoiceTimers();
        speechRecRef.current = null;
        dictateThreadIdRef.current = '';
        stoppingVoiceRef.current = false;
        setDictating(false);
        setStoppingVoice(false);
        setInterimTranscript('');
        if (wasStopping) return;
        const code = String(ev?.error ?? '').trim();
        if (code === 'aborted') return;
        const dict = tRef.current;
        if (code === 'not-allowed' || code === 'service-not-allowed') {
          onToastRef.current(dict.voicePermissionDenied, true);
        } else if (code === 'audio-capture') {
          onToastRef.current(dict.voiceNoMicrophone, true);
        } else if (code === 'no-speech') {
          onToastRef.current(dict.voiceNoSpeech);
        } else if (code === 'network') {
          onToastRef.current(dict.voiceNetworkError, true);
        } else {
          onToastRef.current(dict.voiceError, true);
        }
      };

      rec.onend = () => {
        if (speechRecRef.current !== rec) return;
        clearVoiceTimers();
        speechRecRef.current = null;
        dictateThreadIdRef.current = '';
        stoppingVoiceRef.current = false;
        setDictating(false);
        setStoppingVoice(false);
        setInterimTranscript('');
      };

      rec.start();
    } catch {
      cancelDictation();
      onToastRef.current(tRef.current.voiceError, true);
    }
  };

  const handleCycleVoiceLang = () => {
    const next = nextVoiceLangPref(voiceLangRef.current);
    voiceLangRef.current = next;
    setVoiceLang(next);
    saveVoiceLangPref(next);
    if (dictating || speechRecRef.current) {
      cancelDictation();
      const gen = voiceStartGenRef.current;
      voiceRestartTimerRef.current = window.setTimeout(() => {
        voiceRestartTimerRef.current = null;
        startDictation(next, gen);
      }, 60);
    }
  };

  useEffect(() => {
    if ((pendingTurn || stoppingTurn) && (speechRecRef.current || dictating)) {
      cancelDictation();
    }
  }, [pendingTurn, stoppingTurn, dictating]);

  useEffect(() => {
    return () => {
      cancelDictation();
    };
  }, []);

  const applyHistorySnapshot = (snap: ComposerSnapshot) => {
    if (syncTimerRef.current !== null) {
      window.clearTimeout(syncTimerRef.current);
      syncTimerRef.current = null;
    }
    latestDraftRef.current = snap.text;
    lastSyncedRef.current = snap.text;
    setDismissedPopupKey(null);
    setLocalDraft(snap.text);
    onChangeDraft(snap.text);
    window.requestAnimationFrame(() => {
      const el = textareaRef.current;
      if (el) {
        el.focus();
        el.setSelectionRange(snap.selectionStart, snap.selectionEnd);
      }
    });
  };

  const commitDraftNow = (next: string) => {
    if (syncTimerRef.current !== null) {
      window.clearTimeout(syncTimerRef.current);
      syncTimerRef.current = null;
    }
    historyRef.current.record(next, next.length, next.length, { forceBoundary: true });
    latestDraftRef.current = next;
    lastSyncedRef.current = next;
    setLocalDraft(next);
    onChangeDraft(next);
  };

  const scheduleDraftSync = (next: string) => {
    if (syncTimerRef.current !== null) {
      window.clearTimeout(syncTimerRef.current);
    }
    syncTimerRef.current = window.setTimeout(() => {
      syncTimerRef.current = null;
      lastSyncedRef.current = next;
      onChangeDraft(next);
    }, 120);
  };

  const flushPendingDraft = () => {
    if (syncTimerRef.current !== null) {
      window.clearTimeout(syncTimerRef.current);
      syncTimerRef.current = null;
      lastSyncedRef.current = latestDraftRef.current;
      onChangeDraft(latestDraftRef.current);
    }
  };

  // Sync external draft updates (thread switch, @mention insert, send clear, rollback)
  // without clobbering active IME composition. Include activeThreadId so switching
  // between two threads whose saved drafts are both '' still clears localDraft.
  const prevThreadIdRef = useRef(activeThreadId);
  useEffect(() => {
    const threadChanged = activeThreadId !== prevThreadIdRef.current;
    prevThreadIdRef.current = activeThreadId;
    if (threadChanged) {
      isComposingRef.current = false;
      if (speechRecRef.current || dictateThreadIdRef.current) {
        cancelDictation();
      }
    }
    if (!threadChanged && draftText === lastSyncedRef.current) return;
    if (!threadChanged && isComposingRef.current) {
      lastSyncedRef.current = draftText;
      return;
    }
    if (syncTimerRef.current !== null) {
      window.clearTimeout(syncTimerRef.current);
      syncTimerRef.current = null;
    }
    lastSyncedRef.current = draftText;
    latestDraftRef.current = draftText;
    if (!threadChanged && draftText.length > 0) {
      historyRef.current.record(draftText, draftText.length, draftText.length, { forceBoundary: true });
    } else {
      historyRef.current.reset(draftText);
    }
    setLocalDraft(draftText);
  }, [activeThreadId, draftText]);

  // Flush any debounced draft into the outgoing thread's handler on switch/unmount.
  useEffect(() => {
    return () => {
      if (syncTimerRef.current !== null) {
        window.clearTimeout(syncTimerRef.current);
        syncTimerRef.current = null;
        lastSyncedRef.current = latestDraftRef.current;
        onChangeDraft(latestDraftRef.current);
      }
    };
  }, [onChangeDraft]);

  const isBusy = Boolean(activeTurnId) || pendingTurn;
  const isPlan = activeMode === 'plan';
  const agInfo = agents.find((a) => a.id === activeAgent);
  const canSteer = Boolean(activeTurnId) && (agInfo?.capabilities.includes('steer') ?? false);
  const supportsStartOptions =
    Boolean(agInfo?.capabilities.includes('start_options')) &&
    Boolean(agInfo?.capabilities.includes('session_options'));
  const supportsPlanOrMode =
    (agInfo?.capabilities.includes('plan_mode') ?? false) ||
    (agInfo?.capabilities.includes('session_options') ?? false) ||
    (agInfo?.capabilities.includes('session_modes') ?? false) ||
    modeOptions.length > 0;
  const supportsPermissions = Boolean(activeThreadId) && (agInfo?.capabilities.includes('permission_profiles') ?? false);

  const selectModeOptions: ModexSelectOption[] = (() => {
    if (activeThreadId && modeOptions.length > 0) {
      return modeOptions.map((m) => ({
        value: m.id,
        label: m.label || formatEffortLabel(m.id) || m.id,
        description: m.description,
      }));
    }
    if (!activeThreadId && supportsStartOptions) {
      return ANTIGRAVITY_START_MODES.map((m) => ({
        value: m.id,
        label: m.label,
        description: m.description,
      }));
    }
    const ids = availableModes.length > 0 ? availableModes : ['default', 'plan'];
    return ids.map((id) => ({
      value: id,
      label: id === 'plan' ? t.plan : id === 'default' ? t.defaultMode : formatEffortLabel(id) || id,
    }));
  })();
  const defaultBuildMode = selectModeOptions.find((m) => m.value !== 'plan')?.value || 'default';

  useEffect(() => {
    if (!permOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      if (permRef.current && !permRef.current.contains(e.target as Node)) {
        setPermOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setPermOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [permOpen]);

  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    if (resizeRafRef.current !== null) {
      window.cancelAnimationFrame(resizeRafRef.current);
    }
    resizeRafRef.current = window.requestAnimationFrame(() => {
      resizeRafRef.current = null;
      if (!localDraft && lastHeightRef.current === 44) return;
      el.style.height = 'auto';
      const nextH = Math.min(200, Math.max(44, el.scrollHeight));
      if (nextH !== lastHeightRef.current) {
        lastHeightRef.current = nextH;
      }
      el.style.height = `${nextH}px`;
    });
    return () => {
      if (resizeRafRef.current !== null) {
        window.cancelAnimationFrame(resizeRafRef.current);
        resizeRafRef.current = null;
      }
    };
  }, [localDraft]);

  // Detect active /snip <slug-query>, /command, or @file query at end of prompt.
  // Stop matching /snip autocomplete once whitespace separates <slug> from <args>,
  // so Enter delegates `/snip <slug> <args>` to applyLocalSlashCommand locally.
  const snipMatch = !isBusy ? /(?:^|\s)(\/snip(?:s|pets?)?\s+([^\s\n]*))$/.exec(localDraft) : null;
  const inSnipCommandWithArgs = /^\s*\/snip(?:s|pets?)?\s+\S/i.test(localDraft);
  const slashMatch = !isBusy && !snipMatch && !inSnipCommandWithArgs ? /(?:^|\s)\/([a-zA-Z0-9_-]*)$/.exec(localDraft) : null;
  const atMatch = !slashMatch && !snipMatch ? /(?:^|\s)@([^\s@]*)$/.exec(localDraft) : null;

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
    { id: 'builtin-term', label: '/terminal', desc: 'Toggle PTY Terminal drawer', insertText: '/terminal', runImmediately: true },
    { id: 'builtin-insp', label: '/inspector', desc: 'Toggle Git & Session Inspector', insertText: '/inspector', runImmediately: true },
    { id: 'builtin-snip', label: '/snip', desc: 'Manage or insert prompt snippets', insertText: '/snip', runImmediately: true },
    { id: 'builtin-set', label: '/settings', desc: 'Open Desktop & Host Settings', insertText: '/settings', runImmediately: true },
  ];

  const activePopupKey = snipMatch
    ? `snip:${snipMatch[2]}`
    : slashMatch
      ? `slash:${slashMatch[1]}`
      : atMatch
        ? `at:${atMatch[1]}`
        : '';

  const rawPopupOptions: AutocompleteOption[] = (() => {
    if (snipMatch) {
      const q = snipMatch[2].trim().toLowerCase();
      const score = (s: PromptSnippet): number => {
        if (!q) return 0;
        const name = s.name.toLowerCase();
        if (name === q) return 0;
        if (name.startsWith(q)) return 1;
        if (name.includes(q)) return 2;
        return 3;
      };
      return snippets
        .filter((s) => {
          if (!q) return true;
          return (
            s.name.toLowerCase().includes(q) ||
            (s.title ?? '').toLowerCase().includes(q) ||
            (s.description ?? '').toLowerCase().includes(q) ||
            (s.tags ?? []).some((tg) => tg.toLowerCase().includes(q))
          );
        })
        .sort((a, b) => score(a) - score(b))
        .map((s) => ({
          id: `snip-${s.name}`,
          label: `/snip ${s.name}`,
          desc: s.title || s.description || s.body.replace(/\s+/g, ' ').slice(0, 72),
          insertText: expandSnippet(s.body, ''),
          replaceSpanLength: snipMatch[1].length,
          isSnippet: true,
          snippetName: s.name,
        }));
    }
    if (slashMatch) {
      return [
        ...builtinCommands,
        ...slashCommands.map((c) => ({
          id: `cmd-${c.name}`,
          label: `/${c.name}`,
          desc: c.description,
          insertText: `/${c.name} `,
        })),
      ].filter((o) => o.label.slice(1).toLowerCase().includes(slashMatch[1].toLowerCase()));
    }
    if (atMatch) {
      return atFiles.map((f) => ({
        id: `file-${f.relativePath}`,
        label: `@${f.relativePath}`,
        desc: f.name,
        insertText: `@${f.relativePath} `,
      }));
    }
    return [];
  })();

  const popupOptions: AutocompleteOption[] =
    activePopupKey && dismissedPopupKey === activePopupKey ? [] : rawPopupOptions;

  useEffect(() => {
    setSelIndex(0);
  }, [slashMatch?.[1], snipMatch?.[2], atMatch?.[1], popupOptions.length]);

  useEffect(() => {
    if (!activePopupKey) {
      setDismissedPopupKey(null);
    }
  }, [activePopupKey]);

  const applyLocalSlashCommand = (cmd: string): 'consumed_clear' | 'consumed_keep' | 'not_handled' => {
    const trimmed = cmd.trim();
    const clean = trimmed.toLowerCase();
    if (clean === '/plan') {
      onChangeMode('plan');
      return 'consumed_clear';
    }
    if (clean === '/default' || clean === '/build') {
      onChangeMode(defaultBuildMode);
      return 'consumed_clear';
    }
    if (clean === '/terminal') {
      onToggleTerminal();
      return 'consumed_clear';
    }
    if (clean === '/inspector') {
      onToggleInspector();
      return 'consumed_clear';
    }
    if (clean === '/snip' || clean === '/snippets' || clean === '/snippet') {
      if (onOpenSnippets) {
        onOpenSnippets();
      } else {
        onOpenSettings();
      }
      return 'consumed_clear';
    }
    const snipCmd = /^\/snip(?:s|pets?)?\s+([\s\S]+)$/i.exec(trimmed);
    if (snipCmd) {
      const rest = snipCmd[1].trim();
      const firstMatch = /^(\S+)(?:\s+([\s\S]*))?$/.exec(rest);
      if (firstMatch) {
        let rawSlug = firstMatch[1];
        let expandArg = (firstMatch[2] ?? '').trim();
        if (rawSlug.toLowerCase() === 'use' && expandArg) {
          const inner = /^(\S+)(?:\s+([\s\S]*))?$/.exec(expandArg);
          if (inner) {
            rawSlug = inner[1];
            expandArg = (inner[2] ?? '').trim();
          }
        }
        const slug = normalizeSnippetName(rawSlug);
        const found = slug ? snippets.find((s) => s.name === slug) : undefined;
        if (found) {
          commitDraftNow(expandSnippet(found.body, expandArg));
          onToast(`${t.snippetInsertedToast}: /${found.name}`);
          window.requestAnimationFrame(() => textareaRef.current?.focus());
          return 'consumed_keep';
        }
        onToast(`${t.snippetNotFoundToast}: ${rawSlug}`, true);
        return 'consumed_keep';
      }
    }
    if (clean === '/settings') {
      onOpenSettings();
      return 'consumed_clear';
    }
    return 'not_handled';
  };

  const applyOption = (opt: AutocompleteOption) => {
    if (opt.isSnippet && opt.replaceSpanLength !== undefined) {
      const start = Math.max(0, localDraft.length - opt.replaceSpanLength);
      commitDraftNow(`${localDraft.slice(0, start)}${opt.insertText}`);
      onToast(`${t.snippetInsertedToast}: /${opt.snippetName ?? ''}`);
      textareaRef.current?.focus();
      return;
    }
    if (opt.runImmediately && localDraft.trim().startsWith('/')) {
      const status = applyLocalSlashCommand(opt.insertText);
      if (status === 'consumed_clear') {
        commitDraftNow('');
      }
      return;
    }
    if (slashMatch) {
      const start = localDraft.length - slashMatch[1].length - 1;
      commitDraftNow(`${localDraft.slice(0, start)}${opt.insertText}`);
    } else if (atMatch) {
      const start = localDraft.length - atMatch[1].length - 1;
      commitDraftNow(`${localDraft.slice(0, start)}${opt.insertText}`);
    }
    textareaRef.current?.focus();
  };

  useEffect(() => {
    if (!uploadQueueRef.current) {
      uploadQueueRef.current = new UploadQueue<AttachmentItem>({
        uploadFn: (file, signal) => {
          const activeClient = clientRef.current;
          if (!activeClient) {
            return Promise.reject(new Error('Not connected'));
          }
          return activeClient.uploadAttachment(file, signal);
        },
        onUploaded: (item) => {
          if (mountedRef.current) {
            onChangeAttachmentsRef.current((prev) => [...prev, item]);
          }
        },
        onError: (err) => {
          if (mountedRef.current) {
            onToastRef.current(err instanceof Error ? err.message : 'Upload failed', true);
          }
        },
        onProgress: (progress) => {
          if (mountedRef.current) {
            setUploadProgress(progress);
          }
        },
      });
    }
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      uploadQueueRef.current?.cancelAll();
    };
  }, []);

  useEffect(() => {
    if (prevClientRef.current !== client || prevUploadThreadIdRef.current !== activeThreadId) {
      prevClientRef.current = client;
      prevUploadThreadIdRef.current = activeThreadId;
      uploadQueueRef.current?.cancelAll();
    }
  }, [activeThreadId, client]);

  const uploadFiles = (files: FileList | File[]) => {
    if (!clientRef.current || !uploadQueueRef.current) return;
    uploadQueueRef.current.enqueue(files);
  };

  const enqueueCurrentDraft = () => {
    if (!onEnqueueFollowUp || !activeThreadId) return false;
    if (attachments.length > 0) {
      onToast(t.followUpAttachmentsHint, true);
      return false;
    }
    const text = latestDraftRef.current.trim();
    if (!text) return false;
    const ok = onEnqueueFollowUp(text);
    if (ok !== false) {
      commitDraftNow('');
      window.requestAnimationFrame(() => textareaRef.current?.focus());
    }
    return ok !== false;
  };

  const submitOrLocal = () => {
    if (stoppingTurn || pendingTurn) return;
    cancelDictation();
    const current = latestDraftRef.current;
    if (current.trim().startsWith('/')) {
      const res = applyLocalSlashCommand(current);
      if (res === 'consumed_clear') {
        commitDraftNow('');
        return;
      }
      if (res === 'consumed_keep') {
        return;
      }
    }
    if (isBusy && !canSteer) {
      enqueueCurrentDraft();
      return;
    }
    flushPendingDraft();
    onSend(current);
  };

  const rect = popupOptions.length > 0 ? textareaRef.current?.getBoundingClientRect() : null;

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
        {queuedFollowUps.length > 0 && (
          <div className="mx-followup-strip" role="region" aria-label={t.followUpQueueTitle}>
            <div className="mx-followup-head">
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600 }}>
                <ListPlus size={13} style={{ color: 'var(--mx-accent)' }} aria-hidden="true" />
                <span>{`${t.followUpQueueTitle} (${queuedFollowUps.length})`}</span>
                {followUpQueuePaused && (
                  <span className="mx-pill" style={{ height: 18, fontSize: 10, color: 'var(--mx-warning)', borderColor: 'var(--mx-warning)' }}>
                    {t.followUpPaused}
                  </span>
                )}
              </span>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                {!isBusy && onDispatchNextFollowUp && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    style={{ height: 22, padding: '0 9px', fontSize: 11 }}
                    onClick={onDispatchNextFollowUp}
                  >
                    {t.followUpSendNext}
                  </button>
                )}
                {onClearQueuedFollowUps && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-outlined"
                    style={{ height: 22, padding: '0 9px', fontSize: 11 }}
                    onClick={onClearQueuedFollowUps}
                  >
                    {t.followUpClear}
                  </button>
                )}
              </span>
            </div>
            <div className="mx-followup-list">
              {queuedFollowUps.map((item, idx) => (
                <div key={item.id} className="mx-followup-row">
                  <span className="mono tabular" style={{ fontSize: 10.5, color: 'var(--mx-subtext)', flexShrink: 0 }}>
                    {idx + 1}.
                  </span>
                  <span className="mx-followup-text" title={item.text}>
                    {item.text}
                  </span>
                  {onEditQueuedFollowUp && (
                    <button
                      type="button"
                      className="mx-btn mx-btn-icon"
                      style={{ width: 22, height: 22, flexShrink: 0 }}
                      aria-label={t.followUpEdit}
                      title={t.followUpEdit}
                      onClick={() => onEditQueuedFollowUp(item.id)}
                    >
                      <Pencil size={11} />
                    </button>
                  )}
                  {onRemoveQueuedFollowUp && (
                    <button
                      type="button"
                      className="mx-btn mx-btn-icon"
                      style={{ width: 22, height: 22, flexShrink: 0 }}
                      aria-label={t.followUpRemove}
                      title={t.followUpRemove}
                      onClick={() => onRemoveQueuedFollowUp(item.id)}
                    >
                      <X size={11} />
                    </button>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
        <div className={`mx-composer-card ${isPlan ? 'plan-mode' : ''} ${transparentComposer ? 'transparent' : ''}`}>
          {uploadProgress.uploading && (
            <div className="mx-upload-queue-row">
              <div className="mx-upload-queue-chip" role="status" aria-live="polite">
                <Loader2 size={13} className="mx-spin mx-upload-queue-spinner" aria-hidden="true" />
                <span className="mx-upload-queue-label">
                  {`Uploading ${uploadProgress.activeFileName} (${Math.min(uploadProgress.completedCount + 1, uploadProgress.totalCount)}/${uploadProgress.totalCount})`}
                </span>
                <button
                  type="button"
                  className="mx-upload-queue-cancel"
                  onClick={() => uploadQueueRef.current?.cancelAll()}
                >
                  {t.cancel}
                </button>
              </div>
            </div>
          )}

          {attachments.length > 0 && (
            <div className="mx-att-row">
              {attachments.map((att, idx) =>
                att.kind === 'image' ? (
                  <ComposerImageTile
                    key={`${att.path}-${idx}`}
                    att={att}
                    index={idx}
                    client={client}
                    onPreviewImage={onPreviewImage}
                    onRemove={() => onChangeAttachments((prev) => prev.filter((_, i) => i !== idx))}
                  />
                ) : (
                  <span key={`${att.path}-${idx}`} className={`mx-att-chip ${onOpenAttachment && att.path ? 'clickable' : ''}`}>
                    {onOpenAttachment && att.path ? (
                      <button
                        type="button"
                        style={{ background: 'transparent', border: 'none', color: 'inherit', padding: 0, cursor: 'pointer', font: 'inherit' }}
                        onClick={() => onOpenAttachment(att)}
                        title={att.path || att.name}
                      >
                        {att.name}
                      </button>
                    ) : (
                      <span>{att.name}</span>
                    )}
                    <button
                      type="button"
                      className="mx-btn mx-btn-icon"
                      style={{ width: 18, height: 18 }}
                      aria-label="Remove attachment"
                      onClick={() => onChangeAttachments((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      <ChatGlyph name="close" size={12} />
                    </button>
                  </span>
                ),
              )}
            </div>
          )}

          <textarea
            ref={textareaRef}
            rows={2}
            className="mx-composer-textarea"
            value={localDraft}
            placeholder={
              isBusy && canSteer
                ? t.steerPlaceholder
                : sendOnEnter
                  ? t.startPromptPlaceholder
                  : t.startPromptCtrlEnterPlaceholder || t.startPromptPlaceholder
            }
            onCompositionStart={() => {
              isComposingRef.current = true;
              if (syncTimerRef.current !== null) {
                window.clearTimeout(syncTimerRef.current);
                syncTimerRef.current = null;
              }
            }}
            onCompositionEnd={(e) => {
              isComposingRef.current = false;
              let next = e.currentTarget.value;
              if (pendingVoicePartsRef.current.length > 0) {
                const queued = pendingVoicePartsRef.current.splice(0).join(' ');
                next = appendVoiceTranscript(next, queued);
                setDismissedPopupKey(null);
                commitDraftNow(next);
                return;
              }
              historyRef.current.record(
                next,
                e.currentTarget.selectionStart ?? next.length,
                e.currentTarget.selectionEnd ?? next.length,
                { forceBoundary: true },
              );
              latestDraftRef.current = next;
              setDismissedPopupKey(null);
              setLocalDraft(next);
              scheduleDraftSync(next);
            }}
            onChange={(e) => {
              const next = e.target.value;
              if (!isComposingRef.current) {
                historyRef.current.record(
                  next,
                  e.currentTarget.selectionStart ?? next.length,
                  e.currentTarget.selectionEnd ?? next.length,
                  { forceBoundary: Math.abs(next.length - latestDraftRef.current.length) > 1 },
                );
              }
              latestDraftRef.current = next;
              setDismissedPopupKey(null);
              setLocalDraft(next);
              if (!isComposingRef.current) {
                scheduleDraftSync(next);
              }
            }}
            onBlur={() => {
              if (!isComposingRef.current) {
                flushPendingDraft();
              }
            }}
            onPaste={(e) => {
              const items = Array.from(e.clipboardData?.files ?? []);
              if (items.length > 0) {
                e.preventDefault();
                void uploadFiles(items);
              }
            }}
            onKeyDown={(e) => {
              const composing = isComposingRef.current || e.nativeEvent.isComposing || e.keyCode === 229;
              if (!composing) {
                const mod = (e.ctrlKey || e.metaKey) && !e.altKey;
                const key = e.key.toLowerCase();
                if (mod && !e.shiftKey && (key === 'z' || e.code === 'KeyZ')) {
                  e.preventDefault();
                  const snap = historyRef.current.undo();
                  if (snap) applyHistorySnapshot(snap);
                  return;
                }
                if (
                  (mod && !e.shiftKey && (key === 'y' || e.code === 'KeyY')) ||
                  (mod && e.shiftKey && (key === 'z' || e.code === 'KeyZ'))
                ) {
                  e.preventDefault();
                  const snap = historyRef.current.redo();
                  if (snap) applyHistorySnapshot(snap);
                  return;
                }
              }
              if (popupOptions.length > 0) {
                if (e.key === 'Escape') {
                  e.preventDefault();
                  e.stopPropagation();
                  setDismissedPopupKey(activePopupKey);
                  return;
                }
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
                if (
                  !composing &&
                  (e.key === 'Tab' ||
                    (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey))
                ) {
                  e.preventDefault();
                  applyOption(popupOptions[selIndex] ?? popupOptions[0]);
                  return;
                }
              }

              if (!composing && e.key === 'Backspace' && localDraft === '' && attachments.length > 0) {
                e.preventDefault();
                onChangeAttachments((prev) => prev.slice(0, -1));
                return;
              }

              if (e.key === 'Enter' && !composing) {
                if (e.altKey && !e.shiftKey && !e.ctrlKey && !e.metaKey && isBusy && activeThreadId && onEnqueueFollowUp) {
                  e.preventDefault();
                  enqueueCurrentDraft();
                  return;
                }
                if (sendOnEnter) {
                  if (!e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
                    e.preventDefault();
                    submitOrLocal();
                  }
                } else if ((e.ctrlKey || e.metaKey) && !e.altKey) {
                  e.preventDefault();
                  submitOrLocal();
                }
              }
            }}
          />

          {dictating && (
            <div className="mx-voice-bar">
              <span className="mx-voice-dot" aria-hidden="true" />
              <span className="mx-voice-text" aria-live="off">
                {stoppingVoice ? t.voiceStopping : interimTranscript || t.voiceListening}
              </span>
              <button
                type="button"
                className="mx-voice-lang-btn"
                onClick={handleCycleVoiceLang}
                title={t.voiceLangCycleHint}
                aria-label={`${t.voiceLangCycleHint}: ${voiceLangShortLabel(voiceLang, lang)}`}
              >
                {voiceLangShortLabel(voiceLang, lang)}
              </button>
              <button
                type="button"
                className="mx-voice-stop-btn"
                onClick={stopDictation}
                title={t.voiceStop}
                aria-label={t.voiceStop}
              >
                <ChatGlyph name="stop" size={11} />
              </button>
            </div>
          )}
          <span
            role="status"
            aria-live="polite"
            style={{
              position: 'absolute',
              width: 1,
              height: 1,
              overflow: 'hidden',
              clip: 'rect(0 0 0 0)',
              whiteSpace: 'nowrap',
            }}
          >
            {stoppingVoice ? t.voiceStopping : dictating ? t.voiceListening : ''}
          </span>

          <div className="mx-composer-bottom" style={{ minHeight: 34 }}>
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
                className="mx-composer-circle-btn"
                onClick={() => fileInputRef.current?.click()}
                title={t.attachFiles}
                aria-label={t.attachFiles}
              >
                <ChatGlyph name="attach" size={16} />
              </button>

              <ModelEffortPopover
                t={t}
                compact
                placement="up"
                loading={loadingModels}
                hasActiveThread={Boolean(activeThreadId)}
                agentLabel={agInfo?.label || activeAgent}
                models={models}
                selectedModel={activeModel}
                selectedEffort={activeEffort}
                userDefaultModel={userDefaultModel}
                userDefaultEffort={userDefaultEffort}
                thoughtOptions={thoughtOptions}
                plannerOption={plannerOption}
                executorOption={executorOption}
                onSelectModel={onChangeModel}
                onSelectEffort={onChangeEffort}
                onSelectModelAndEffort={onChangeModelAndEffort}
                onSelectOption={onChangeOption}
                onSetAsDefault={onSetDefaultModel}
                onClearDefault={onClearDefaultModel}
              />

              {supportsPermissions && (
                loadingPermissions && !permissionState?.profile ? (
                  <Skeleton circle width={28} height={28} />
                ) : (
                <div ref={permRef} className="mx-control-wrap">
                  <button
                    type="button"
                    className={`mx-btn mx-btn-icon mx-btn-outlined ${permOpen ? 'open' : ''}`}
                    style={{
                      width: 28,
                      height: 28,
                      borderColor:
                        permissionState?.profile === ':danger-full-access'
                          ? 'var(--mx-danger)'
                          : permOpen
                            ? 'var(--mx-accent)'
                            : undefined,
                      color: permissionState?.profile === ':danger-full-access' ? 'var(--mx-danger)' : undefined,
                    }}
                    aria-label={
                      permissionState?.profile
                        ? `${t.permissionsLabel}: ${permissionProfileLabel(permissionState.profile)}`
                        : t.permissionsLabel
                    }
                    aria-expanded={permOpen}
                    title={permissionState?.profile ? `${t.permissionsLabel}: ${permissionProfileLabel(permissionState.profile)}` : t.permissionsLabel}
                    onClick={() => {
                      const next = !permOpen;
                      setPermOpen(next);
                      if (next) onLoadPermissions();
                    }}
                  >
                    {permissionState?.profile === ':danger-full-access' ? <ShieldAlert size={14} /> : <Shield size={14} />}
                  </button>

                  {permOpen && (
                    <div className="mx-popover up left" style={{ width: 320, padding: 8, gap: 6 }}>
                      <div className="mx-popover-section">{t.permissionsLabel}</div>
                      {(permissionState?.sandbox || permissionState?.approvalPolicy || permissionState?.approvalsReviewer) && (
                        <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', padding: '0 6px', lineHeight: 1.4 }}>
                          {permissionState.sandbox && <span className="mono">sandbox: {permissionState.sandbox} · </span>}
                          {permissionState.approvalPolicy && <span className="mono">approval: {permissionState.approvalPolicy}</span>}
                          {permissionState.approvalsReviewer && (
                            <span className="mono"> · reviewer: {permissionState.approvalsReviewer}</span>
                          )}
                        </div>
                      )}
                      {permissionState?.profiles.map((p) => {
                        const active = p.id === permissionState.profile;
                        const danger = p.id === ':danger-full-access';
                        return (
                          <button
                            key={p.id}
                            type="button"
                            disabled={!p.allowed}
                            className={`mx-popover-item ${active ? 'active' : ''}`}
                            onClick={() => {
                              onChangePermissionProfile(p.id);
                              setPermOpen(false);
                            }}
                          >
                            <div style={{ minWidth: 0, flex: 1 }}>
                              <div style={{ fontSize: 12.5, fontWeight: active ? 600 : 500, color: danger ? 'var(--mx-danger)' : undefined }}>
                                {p.label}
                              </div>
                              {p.description && <div className="mx-popover-desc">{p.description}</div>}
                            </div>
                            {active && <ChatGlyph name="check" size={14} style={{ color: 'var(--mx-accent)', marginTop: 2 }} />}
                          </button>
                        );
                      })}
                      <div style={{ fontSize: 11, color: 'var(--mx-warning)', padding: '2px 6px' }}>
                        {t.dangerPermWarn}
                      </div>
                    </div>
                  )}
                </div>
                )
              )}
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <button
                type="button"
                className={`mx-composer-circle-btn mx-voice-btn ${dictating ? 'listening' : ''} ${!speechSupported ? 'unsupported' : ''}`}
                disabled={stoppingTurn || pendingTurn}
                onClick={() => (dictating ? stopDictation() : startDictation())}
                title={dictating ? t.voiceStop : speechSupported ? t.voiceDictate : t.voiceUnsupportedToast}
                aria-label={
                  dictating
                    ? t.voiceStop
                    : speechSupported
                      ? t.voiceDictate
                      : `${t.voiceDictate} — ${t.unavailable}`
                }
                aria-pressed={speechSupported ? dictating : undefined}
              >
                <ChatGlyph name="mic" size={16} />
              </button>

              {isBusy && canSteer && activeThreadId && onEnqueueFollowUp && localDraft.trim().length > 0 && (
                <button
                  type="button"
                  className="mx-composer-circle-btn"
                  disabled={stoppingTurn || pendingTurn}
                  onClick={enqueueCurrentDraft}
                  title={t.followUpQueueAction}
                  aria-label={t.followUpQueueAction}
                >
                  <ListPlus size={15} />
                </button>
              )}

              {isBusy && (
                <button
                  type="button"
                  className="mx-send-icon-btn stop-btn"
                  disabled={stoppingTurn}
                  onClick={onInterrupt}
                  title={t.interruptHint}
                  aria-label={t.stop}
                >
                  {stoppingTurn ? <Loader2 size={14} className="mx-spin" /> : <ChatGlyph name="stop" size={15} />}
                </button>
              )}

              {isBusy && !canSteer && activeThreadId && onEnqueueFollowUp ? (
                <button
                  type="button"
                  className={`mx-send-icon-btn ${isPlan ? 'send-plan' : 'send-default'}`}
                  disabled={!localDraft.trim() || stoppingTurn || pendingTurn}
                  onClick={enqueueCurrentDraft}
                  title={t.followUpQueueAction}
                  aria-label={t.followUpQueueAction}
                >
                  <ListPlus size={17} />
                </button>
              ) : (
                <button
                  type="button"
                  className={`mx-send-icon-btn ${isPlan ? 'send-plan' : 'send-default'}`}
                  disabled={(!localDraft.trim() && attachments.length === 0) || stoppingTurn || (isBusy && !canSteer)}
                  onClick={submitOrLocal}
                  title={t.send}
                  aria-label={t.send}
                >
                  <ChatGlyph name="send" size={18} />
                </button>
              )}
            </div>
          </div>
        </div>
      </div>

      {(isBusy || supportsPlanOrMode || showComposerHints) && (
        <div className="mx-composer-pulse">
          {isBusy ? (
            <>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                {supportsPlanOrMode && selectModeOptions.length > 0 && (
                  <ModexSelect
                    quiet
                    disabled
                    placement="up"
                    className="mx-mode-select"
                    value={activeMode || defaultBuildMode}
                    options={selectModeOptions}
                    planAccent={isPlan}
                    ariaLabel={t.modeLabel}
                    minMenuWidth={260}
                    onChange={onChangeMode}
                  />
                )}
              </span>
              <span>{stoppingTurn ? t.stoppingTurn : t.interruptHint}</span>
            </>
          ) : (
            <>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                {supportsPlanOrMode && selectModeOptions.length > 0 && (
                  <ModexSelect
                    quiet
                    placement="up"
                    className="mx-mode-select"
                    value={activeMode || defaultBuildMode}
                    options={selectModeOptions}
                    planAccent={isPlan}
                    ariaLabel={t.modeLabel}
                    minMenuWidth={260}
                    onChange={onChangeMode}
                  />
                )}
                {showComposerHints && (
                  <span style={{ opacity: 0.78 }}>
                    {`${formatKeySpecLabel(modeShortcut) || (isMacPlatform() ? 'Cmd+M' : 'Ctrl+M')} ${t.modeLabel.toLowerCase()} · ${isMacPlatform() ? 'Cmd' : 'Ctrl'}+V ${t.composerImageHint}`}
                  </span>
                )}
              </span>
              {showComposerHints && (
                <span>
                  {sendOnEnter ? '@ file · / cmd' : `${isMacPlatform() ? 'Cmd' : 'Ctrl'}+Enter ${t.composerSendHint} · @ file · / cmd`}
                </span>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
