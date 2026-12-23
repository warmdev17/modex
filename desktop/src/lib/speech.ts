import type { Lang } from '../i18n/strings';

export type VoiceLangPref = 'auto' | 'vi-VN' | 'en-US';

export interface SpeechRecognitionAlternativeLike {
  transcript?: string;
}

export interface SpeechRecognitionResultLike {
  isFinal?: boolean;
  length: number;
  [index: number]: SpeechRecognitionAlternativeLike | undefined;
}

export interface SpeechRecognitionEventLike {
  resultIndex?: number;
  results: ArrayLike<SpeechRecognitionResultLike | undefined>;
}

export interface SpeechRecognitionErrorEventLike {
  error?: string;
}

export interface SpeechRecognitionInstance {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  maxAlternatives: number;
  onresult: ((ev: SpeechRecognitionEventLike) => void) | null;
  onerror: ((ev: SpeechRecognitionErrorEventLike) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort?: () => void;
}

export type SpeechRecognitionCtor = new () => SpeechRecognitionInstance;

export const VOICE_LANG_STORAGE_KEY = 'modex.voiceLang';

export function normalizeVoiceLang(val: unknown): VoiceLangPref {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  if (s === 'vi-vn') return 'vi-VN';
  if (s === 'en-us') return 'en-US';
  return 'auto';
}

export function loadVoiceLangPref(): VoiceLangPref {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return 'auto';
    return normalizeVoiceLang(window.localStorage.getItem(VOICE_LANG_STORAGE_KEY));
  } catch {
    return 'auto';
  }
}

export function saveVoiceLangPref(pref: VoiceLangPref): void {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return;
    window.localStorage.setItem(VOICE_LANG_STORAGE_KEY, normalizeVoiceLang(pref));
  } catch {
    // Ignore storage access errors in restricted webviews.
  }
}

export function nextVoiceLangPref(cur: VoiceLangPref): VoiceLangPref {
  if (cur === 'auto') return 'vi-VN';
  if (cur === 'vi-VN') return 'en-US';
  return 'auto';
}

export function voiceLangShortLabel(pref: VoiceLangPref, appLang: Lang): string {
  if (pref === 'vi-VN') return 'VI';
  if (pref === 'en-US') return 'EN';
  return appLang === 'vi' ? 'Tự động' : 'Auto';
}

export function getSpeechRecognitionCtor(): SpeechRecognitionCtor | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    SpeechRecognition?: SpeechRecognitionCtor;
    webkitSpeechRecognition?: SpeechRecognitionCtor;
  };
  return w.SpeechRecognition ?? w.webkitSpeechRecognition ?? null;
}

export function isSpeechRecognitionSupported(): boolean {
  return Boolean(getSpeechRecognitionCtor());
}

export function cancelSpeechRecognition(rec: SpeechRecognitionInstance | null): void {
  if (!rec) return;
  rec.onresult = null;
  rec.onerror = null;
  rec.onend = null;
  try {
    if (rec.abort) rec.abort();
    else rec.stop();
  } catch {
    // Ignore abort/stop errors from already-ended recognizers.
  }
}

export function resolveSpeechLocale(appLang: Lang, pref: VoiceLangPref = 'auto', navLang?: string): string {
  if (pref === 'vi-VN' || pref === 'en-US') return pref;
  if (appLang === 'vi') return 'vi-VN';
  const fallback =
    navLang ?? (typeof navigator !== 'undefined' && typeof navigator.language === 'string' ? navigator.language : '');
  const trimmed = fallback.trim();
  return trimmed || 'en-US';
}

export function appendVoiceTranscript(current: string, spoken: string): string {
  const cleanSpoken = spoken.trim();
  if (!cleanSpoken) return current;
  if (!current.trim()) return cleanSpoken;
  if (/\s$/.test(current)) return `${current}${cleanSpoken}`;
  return `${current} ${cleanSpoken}`;
}
