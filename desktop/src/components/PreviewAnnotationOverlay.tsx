import { useEffect, useMemo, useRef, useState } from 'react';
import { Camera } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import {
  buildPreviewAnnotationParts,
  composeAnnotatedCanvasBlob,
  computeAnnotationBounds,
  formatElementStylesSummary,
  formatLocalPreviewDisplayText,
  formatNetworkErrorSummary,
  inspectedElementDisplayTitle,
  shortenInspectSource,
} from '../lib/previewModel';
import type { Dict, Lang } from '../i18n/strings';
import {
  appendVoiceTranscript,
  cancelSpeechRecognition,
  getSpeechRecognitionCtor,
  loadVoiceLangPref,
  resolveSpeechLocale,
  type SpeechRecognitionInstance,
} from '../lib/speech';
import type {
  AttachmentItem,
  InputPart,
  PreviewAnnotationStroke,
  PreviewConsoleError,
  PreviewInspectedElement,
  PreviewNetworkError,
  PreviewStudioMode,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface PreviewAnnotationOverlayProps {
  t: Dict;
  lang?: Lang;
  client: ModexWSClient | null;
  connected: boolean;
  workspace: string;
  initialImageSrc: string;
  pageUrl: string;
  viewport: string;
  inspectedElement: PreviewInspectedElement | null;
  consoleErrors: PreviewConsoleError[];
  networkErrors: PreviewNetworkError[];
  mode?: PreviewStudioMode;
  captureFallback?: boolean;
  onClose: () => void;
  onSendAnnotation: (parts: InputPart[], displayText: string, attachment: AttachmentItem) => Promise<boolean>;
}

const STROKE_COLORS = [
  { hex: '#F38BA8', label: 'Red' },
  { hex: '#89B4FA', label: 'Blue' },
  { hex: '#F9E2AF', label: 'Yellow' },
  { hex: '#A6E3A1', label: 'Green' },
];

export function PreviewAnnotationOverlay({
  t,
  lang = 'en',
  client,
  connected,
  workspace,
  initialImageSrc,
  pageUrl,
  viewport,
  inspectedElement,
  consoleErrors,
  networkErrors,
  mode = 'live',
  captureFallback = false,
  onClose,
  onSendAnnotation,
}: PreviewAnnotationOverlayProps) {
  const isRef = mode === 'reference';
  const [imageSrc, setImageSrc] = useState(initialImageSrc);
  const [strokes, setStrokes] = useState<PreviewAnnotationStroke[]>([]);
  const [activeStroke, setActiveStroke] = useState<PreviewAnnotationStroke | null>(null);
  const [selectedColor, setSelectedColor] = useState(STROKE_COLORS[0].hex);
  const [comment, setComment] = useState('');
  const [voiceTranscript, setVoiceTranscript] = useState('');
  const [dictating, setDictating] = useState(false);
  const [attachedElement, setAttachedElement] = useState<PreviewInspectedElement | null>(inspectedElement);
  const totalIssues = isRef ? 0 : consoleErrors.length + networkErrors.length;
  const [includeIssues, setIncludeIssues] = useState(totalIssues > 0);
  const [userToggledIssues, setUserToggledIssues] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');

  const imgRef = useRef<HTMLImageElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const drawingRef = useRef(false);
  const activeStrokeRef = useRef<PreviewAnnotationStroke | null>(null);
  const speechRecRef = useRef<SpeechRecognitionInstance | null>(null);
  const tRef = useRef(t);
  tRef.current = t;

  const cancelAnnotationVoice = () => {
    const rec = speechRecRef.current;
    speechRecRef.current = null;
    cancelSpeechRecognition(rec);
    setDictating(false);
  };

  useEffect(() => {
    return () => {
      cancelAnnotationVoice();
    };
  }, []);

  const hasSpeechRec = useMemo(() => (typeof window !== 'undefined' ? Boolean(getSpeechRecognitionCtor()) : false), []);
  const hasDisplayMedia = useMemo(
    () => typeof navigator !== 'undefined' && Boolean(navigator.mediaDevices?.getDisplayMedia),
    [],
  );

  useEffect(() => {
    if (!userToggledIssues && totalIssues > 0) setIncludeIssues(true);
  }, [totalIssues, userToggledIssues]);

  // Escape closes overlay cleanly unless currently uploading/sending.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !sending) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose, sending]);

  // Paste image frame from clipboard to annotate an external/OS screenshot.
  useEffect(() => {
    const onPaste = (e: ClipboardEvent) => {
      const items = e.clipboardData?.items;
      if (!items) return;
      for (const item of items) {
        if (item.type.startsWith('image/')) {
          const blob = item.getAsFile();
          if (!blob) continue;
          const reader = new FileReader();
          reader.onload = () => {
            if (typeof reader.result === 'string') setImageSrc(reader.result);
          };
          reader.readAsDataURL(blob);
          e.preventDefault();
          return;
        }
      }
    };
    window.addEventListener('paste', onPaste);
    return () => window.removeEventListener('paste', onPaste);
  }, []);

  // Re-draw vector strokes onto canvas whenever strokes or activeStroke update.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const w = canvas.clientWidth || canvas.width || 800;
    const h = canvas.clientHeight || canvas.height || 500;
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.clearRect(0, 0, canvas.width, canvas.height);

    const refDim = Math.max(canvas.width, canvas.height);
    const all = activeStroke ? [...strokes, activeStroke] : strokes;
    for (const s of all) {
      if (s.points.length === 0) continue;
      const widthPx = Math.max(3, Math.min(14, (s.strokeWidthFraction ?? 0.008) * refDim));
      ctx.lineCap = 'round';
      ctx.lineJoin = 'round';
      if (s.points.length === 1) {
        const cx = s.points[0].x * canvas.width;
        const cy = s.points[0].y * canvas.height;
        ctx.fillStyle = 'rgba(17, 17, 27, 0.8)';
        ctx.beginPath();
        ctx.arc(cx, cy, widthPx * 0.85 + 2, 0, Math.PI * 2);
        ctx.fill();
        ctx.fillStyle = s.colorHex;
        ctx.beginPath();
        ctx.arc(cx, cy, widthPx * 0.85, 0, Math.PI * 2);
        ctx.fill();
        continue;
      }
      const trace = () => {
        ctx.beginPath();
        s.points.forEach((pt, idx) => {
          const px = pt.x * canvas.width;
          const py = pt.y * canvas.height;
          if (idx === 0) ctx.moveTo(px, py);
          else ctx.lineTo(px, py);
        });
      };
      ctx.strokeStyle = 'rgba(17, 17, 27, 0.8)';
      ctx.lineWidth = widthPx + 4;
      trace();
      ctx.stroke();

      ctx.strokeStyle = s.colorHex;
      ctx.lineWidth = widthPx;
      trace();
      ctx.stroke();
    }
  }, [activeStroke, imageSrc, strokes]);

  const pointFromEvent = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const nx = rect.width > 0 ? Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)) : 0.5;
    const ny = rect.height > 0 ? Math.max(0, Math.min(1, (e.clientY - rect.top) / rect.height)) : 0.5;
    return { x: nx, y: ny };
  };

  const finishStroke = () => {
    if (!drawingRef.current) return;
    drawingRef.current = false;
    const finished = activeStrokeRef.current;
    activeStrokeRef.current = null;
    setActiveStroke(null);
    if (finished && finished.points.length > 0) {
      setStrokes((prev) => [...prev, finished]);
    }
  };

  const handleCaptureScreen = async () => {
    if (!hasDisplayMedia || sending) return;
    setError('');
    try {
      const stream = await navigator.mediaDevices.getDisplayMedia({ video: true, audio: false });
      try {
        const video = document.createElement('video');
        video.srcObject = stream;
        await video.play();
        const canvas = document.createElement('canvas');
        canvas.width = Math.max(1, video.videoWidth || 1280);
        canvas.height = Math.max(1, video.videoHeight || 720);
        const ctx = canvas.getContext('2d');
        ctx?.drawImage(video, 0, 0, canvas.width, canvas.height);
        setImageSrc(canvas.toDataURL('image/png'));
      } finally {
        stream.getTracks().forEach((tr) => tr.stop());
      }
    } catch {
      // User dismissed display capture picker cleanly
    }
  };

  const handleVoiceDictate = () => {
    if (dictating || speechRecRef.current) {
      cancelAnnotationVoice();
      return;
    }
    const Ctor = getSpeechRecognitionCtor();
    if (!Ctor) return;
    setError('');
    try {
      const rec = new Ctor();
      let lastFinalIdx = -1;
      rec.lang = resolveSpeechLocale(lang, loadVoiceLangPref());
      rec.continuous = false;
      rec.interimResults = false;
      rec.maxAlternatives = 1;
      speechRecRef.current = rec;
      setDictating(true);
      rec.onresult = (ev) => {
        if (speechRecRef.current !== rec) return;
        const startIdx = typeof ev.resultIndex === 'number' && ev.resultIndex >= 0 ? ev.resultIndex : 0;
        const parts: string[] = [];
        for (let i = startIdx; i < ev.results.length; i += 1) {
          const res = ev.results[i];
          if (res?.isFinal === false || i <= lastFinalIdx) continue;
          const text = String(res?.[0]?.transcript ?? '').trim();
          if (!text) continue;
          lastFinalIdx = i;
          parts.push(text);
        }
        if (parts.length > 0) {
          const spoken = parts.join(' ');
          setVoiceTranscript((cur) => appendVoiceTranscript(cur, spoken));
        }
      };
      rec.onerror = (ev) => {
        if (speechRecRef.current !== rec) return;
        speechRecRef.current = null;
        setDictating(false);
        const code = String(ev?.error ?? '').trim();
        if (code === 'aborted') return;
        const dict = tRef.current;
        if (code === 'not-allowed' || code === 'service-not-allowed') {
          setError(dict.voicePermissionDenied);
        } else if (code === 'audio-capture') {
          setError(dict.voiceNoMicrophone);
        } else if (code === 'no-speech') {
          setError(dict.voiceNoSpeech);
        } else if (code === 'network') {
          setError(dict.voiceNetworkError);
        } else {
          setError(dict.voiceError);
        }
      };
      rec.onend = () => {
        if (speechRecRef.current !== rec) return;
        speechRecRef.current = null;
        setDictating(false);
      };
      rec.start();
    } catch {
      cancelAnnotationVoice();
      setError(tRef.current.voiceError);
    }
  };

  const canSend =
    connected &&
    !sending &&
    Boolean(attachedElement || strokes.length > 0 || comment.trim() || voiceTranscript.trim());

  const handleSend = async () => {
    if (!canSend || !client) return;
    cancelAnnotationVoice();
    setSending(true);
    setError('');
    try {
      const { blob, filename } = await composeAnnotatedCanvasBlob(imageSrc, strokes);
      const file = new File([blob], filename, { type: blob.type || 'image/png' });
      const uploaded = await client.uploadAttachment(file);
      const bounds = computeAnnotationBounds(strokes);
      const cMsgs = !isRef && includeIssues ? consoleErrors.map((e) => e.message) : [];
      const nMsgs = !isRef && includeIssues ? networkErrors.map(formatNetworkErrorSummary) : [];
      const payload = {
        uploadedPath: uploaded.path,
        pageUrl,
        viewport,
        bounds,
        comment: comment.trim(),
        voiceTranscript: voiceTranscript.trim(),
        consoleErrors: cMsgs,
        networkErrors: nMsgs,
        inspectedElement: attachedElement,
        workspace,
        mode,
      };
      const parts = buildPreviewAnnotationParts(payload);
      const displayText = formatLocalPreviewDisplayText(payload);
      const ok = await onSendAnnotation(parts, displayText, uploaded);
      if (ok) {
        onClose();
      } else {
        setError('Could not dispatch annotation turn to agent.');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed uploading annotated screenshot');
    } finally {
      setSending(false);
    }
  };

  const overlayTitle = isRef ? t.previewRefAnnotateTitle : t.previewAnnotate;

  return (
    <div className="mx-preview-annotate-overlay" role="dialog" aria-modal="true" aria-label={overlayTitle}>
      <div className="mx-preview-annotate-bar">
        <button type="button" className="mx-btn mx-btn-sm" disabled={sending} onClick={onClose}>
          <ChatGlyph name="close" size={13} />
          <span>{t.cancel}</span>
        </button>
        {isRef && <span className="mx-ref-badge">{t.previewRefBadge}</span>}
        <strong style={{ fontSize: 13 }}>{overlayTitle}</strong>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginLeft: 'auto' }}>
          {hasDisplayMedia && (
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={sending}
              onClick={() => void handleCaptureScreen()}
            >
              <Camera size={13} />
              <span>Screen</span>
            </button>
          )}
          <button
            type="button"
            className="mx-btn mx-btn-icon mx-btn-outlined"
            style={{ width: 28, height: 28 }}
            disabled={strokes.length === 0 || sending}
            onClick={() => setStrokes((prev) => prev.slice(0, -1))}
            title="Undo stroke"
            aria-label="Undo stroke"
          >
            <ChatGlyph name="undo" size={13} />
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-danger"
            disabled={strokes.length === 0 || sending}
            onClick={() => setStrokes([])}
          >
            <ChatGlyph name="delete" size={13} />
            <span>Clear</span>
          </button>
        </div>
      </div>

      <div className="mx-preview-annotate-stage">
        <div className="mx-preview-annotate-frame">
          <img
            ref={imgRef}
            src={imageSrc}
            alt="Preview frame"
            draggable={false}
            className="mx-preview-annotate-img"
            onLoad={() => setStrokes((prev) => [...prev])}
          />
          {attachedElement && (
            <div
              className="mx-preview-inspected-rect"
              style={{
                left: `${attachedElement.bounds.x * 100}%`,
                top: `${attachedElement.bounds.y * 100}%`,
                width: `${attachedElement.bounds.w * 100}%`,
                height: `${attachedElement.bounds.h * 100}%`,
              }}
            />
          )}
          <canvas
            ref={canvasRef}
            className="mx-preview-annotate-canvas"
            aria-label="Annotation canvas"
            onPointerDown={(e) => {
              if (sending) return;
              drawingRef.current = true;
              e.currentTarget.setPointerCapture?.(e.pointerId);
              const pt = pointFromEvent(e);
              const initial: PreviewAnnotationStroke = { points: [pt], colorHex: selectedColor };
              activeStrokeRef.current = initial;
              setActiveStroke(initial);
            }}
            onPointerMove={(e) => {
              if (!drawingRef.current || !activeStrokeRef.current) return;
              const pt = pointFromEvent(e);
              const updated: PreviewAnnotationStroke = {
                ...activeStrokeRef.current,
                points: [...activeStrokeRef.current.points, pt],
              };
              activeStrokeRef.current = updated;
              setActiveStroke(updated);
            }}
            onPointerUp={finishStroke}
            onPointerCancel={finishStroke}
          />
        </div>
      </div>

      <div className="mx-preview-annotate-dock">
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
          <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }} role="group" aria-label="Annotation color">
            {STROKE_COLORS.map((c) => (
              <button
                key={c.hex}
                type="button"
                aria-label={c.label}
                aria-pressed={selectedColor === c.hex}
                className={`mx-preview-swatch ${selectedColor === c.hex ? 'active' : ''}`}
                style={{ backgroundColor: c.hex }}
                onClick={() => setSelectedColor(c.hex)}
              />
            ))}
          </div>

          {attachedElement && (
            <span className="mx-pill" style={{ gap: 6, maxWidth: '100%' }}>
              {isRef && attachedElement.styles?.backgroundColor && (
                <span className="mx-ref-swatch" style={{ backgroundColor: attachedElement.styles.backgroundColor }} />
              )}
              {isRef && attachedElement.styles?.color && (
                <span className="mx-ref-swatch" style={{ backgroundColor: attachedElement.styles.color }} />
              )}
              <span className="mono" style={{ fontSize: 11.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {inspectedElementDisplayTitle(attachedElement)}
                {isRef
                  ? (() => {
                      const summary = formatElementStylesSummary(attachedElement.styles);
                      return summary ? ` · ${summary}` : '';
                    })()
                  : attachedElement.source
                    ? ` (${shortenInspectSource(attachedElement.source, workspace)})`
                    : ''}
              </span>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 18, height: 18 }}
                title="Remove inspected element"
                aria-label="Remove inspected element"
                onClick={() => setAttachedElement(null)}
              >
                <ChatGlyph name="close" size={11} />
              </button>
            </span>
          )}

          {!isRef && totalIssues > 0 && (
            <button
              type="button"
              className={`mx-pill ${includeIssues ? 'active' : ''}`}
              aria-pressed={includeIssues}
              style={{
                cursor: 'pointer',
                borderColor: includeIssues ? 'var(--mx-danger)' : 'var(--mx-hairline)',
                color: includeIssues ? 'var(--mx-danger)' : 'var(--mx-subtext)',
              }}
              onClick={() => {
                setUserToggledIssues(true);
                setIncludeIssues((v) => !v);
              }}
            >
              <span>Include {totalIssues} issue{totalIssues === 1 ? '' : 's'}</span>
            </button>
          )}

          {voiceTranscript && (
            <span className="mx-pill" style={{ gap: 6 }}>
              <span style={{ fontSize: 11.5 }}>{voiceTranscript}</span>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 18, height: 18 }}
                title={t.voiceClearNote}
                aria-label={t.voiceClearNote}
                onClick={() => setVoiceTranscript('')}
              >
                <ChatGlyph name="close" size={11} />
              </button>
            </span>
          )}
        </div>

        {isRef && captureFallback && (
          <div className="mx-preview-capture-hint">{t.previewRefCaptureFallbackHint}</div>
        )}

        {error && (
          <div style={{ fontSize: 12, color: 'var(--mx-danger)', padding: '4px 8px', borderRadius: 'var(--mx-r-md)', background: 'var(--mx-error-container)' }}>
            {error}
          </div>
        )}

        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <input
            type="text"
            className="mx-input"
            placeholder={isRef ? t.previewRefAnnotatePlaceholder : t.previewAnnotateNotePlaceholder}
            value={comment}
            disabled={sending}
            onChange={(e) => setComment(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && canSend) {
                e.preventDefault();
                void handleSend();
              }
            }}
          />
          {hasSpeechRec && (
            <button
              type="button"
              className={`mx-btn mx-btn-icon mx-btn-outlined`}
              title={dictating ? t.voiceStop : t.voiceDictate}
              aria-label={dictating ? t.voiceStop : t.voiceDictate}
              aria-pressed={dictating}
              disabled={sending}
              onClick={handleVoiceDictate}
            >
              <ChatGlyph name="mic" size={15} style={dictating ? { color: 'var(--mx-danger)' } : undefined} />
            </button>
          )}
          <button
            type="button"
            className="mx-btn mx-btn-primary"
            disabled={!canSend}
            onClick={() => void handleSend()}
          >
            {sending ? <ChatGlyph name="refresh" size={13} className="mx-spin" /> : <ChatGlyph name="check" size={14} />}
            <span>{t.previewSendToAgent}</span>
          </button>
        </div>
      </div>
    </div>
  );
}
