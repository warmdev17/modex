import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  Code2,
  Compass,
  Copy,
  GitPullRequest,
  Plus,
  Server,
  ShieldCheck,
  Sparkles,
  Workflow,
  X,
} from 'lucide-react';
import { onboardingStringsFor, type OnboardingStrings } from '../i18n/onboardingStrings';
import { settingsStringsFor } from '../i18n/settingsStrings';
import type { Dict } from '../i18n/strings';
import type { AgentInfo, PromptSnippet } from '../lib/types';
import { normalizeUserGoals, type PersistedPrefs } from '../state/prefs';
import {
  auroraBloomPigment,
  normalizeBackdropIntensity,
  resolveMonoFontStack,
  resolveUIFontStack,
  type BackdropIntensity,
  type MonoFontChoice,
  type UIFontChoice,
} from '../theme/applyTheme';
import {
  ACCENT_PRESETS,
  MODEX_THEMES,
  deriveAccentHarmony,
  normalizeCustomAccentHex,
  resolveActiveThemeId,
  resolveThemeAndSyntax,
  rgba,
  type ThemeMode,
} from '../theme/catalog';
import { AgentIcon, ModexMark } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { ModexSelect } from './ModexSelect';
import { SheetSwitchControl } from './settings/SettingsControls';

export const MAX_USER_GOALS = 12;
export const USER_GOAL_MAX_CHARS = 64;
export { normalizeUserGoals };
const TOTAL_STEPS = 3;

type GoalKey = 'coding' | 'review' | 'multiAgent' | 'ops' | 'learning';

interface GoalPreset {
  key: GoalKey;
  label: string;
  aliases: string[];
  icon: typeof Code2;
}

interface AgentHint {
  id: 'codex' | 'antigravity' | 'opencode' | 'claude';
  name: string;
  hint: string;
  goals: GoalKey[];
}

interface StarterCard {
  id: string;
  title: string;
  badge?: string;
  body: string;
}

export interface OnboardingModalProps {
  t: Dict;
  open: boolean;
  prefs: PersistedPrefs;
  agents?: AgentInfo[];
  snippets?: PromptSnippet[];
  onUpdatePrefs: (updater: (prev: PersistedPrefs) => PersistedPrefs) => void;
  onUseStarterPrompt?: (text: string) => void;
  onComplete: (finalGoals: string[]) => void;
  onSkip: () => void;
  onToast?: (msg: string, isError?: boolean) => void;
}

const EN_ONBOARD = onboardingStringsFor('en');
const VI_ONBOARD = onboardingStringsFor('vi');

function buildGoalPresets(ot: OnboardingStrings): GoalPreset[] {
  return [
    {
      key: 'coding',
      label: ot.onboardGoalCoding,
      aliases: [EN_ONBOARD.onboardGoalCoding, VI_ONBOARD.onboardGoalCoding],
      icon: Code2,
    },
    {
      key: 'review',
      label: ot.onboardGoalReview,
      aliases: [EN_ONBOARD.onboardGoalReview, VI_ONBOARD.onboardGoalReview],
      icon: GitPullRequest,
    },
    {
      key: 'multiAgent',
      label: ot.onboardGoalMultiAgent,
      aliases: [EN_ONBOARD.onboardGoalMultiAgent, VI_ONBOARD.onboardGoalMultiAgent],
      icon: Workflow,
    },
    {
      key: 'ops',
      label: ot.onboardGoalOps,
      aliases: [EN_ONBOARD.onboardGoalOps, VI_ONBOARD.onboardGoalOps],
      icon: Server,
    },
    {
      key: 'learning',
      label: ot.onboardGoalLearning,
      aliases: [EN_ONBOARD.onboardGoalLearning, VI_ONBOARD.onboardGoalLearning],
      icon: Compass,
    },
  ];
}

function getSystemDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return true;
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

function getFocusableElements(container: HTMLElement): HTMLElement[] {
  return Array.from(
    container.querySelectorAll<HTMLElement>(
      'button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), a[href], [tabindex]:not([tabindex="-1"])',
    ),
  ).filter((el) => el.getAttribute('aria-hidden') !== 'true');
}

export function OnboardingModal({
  t,
  open,
  prefs,
  agents = [],
  snippets = [],
  onUpdatePrefs,
  onUseStarterPrompt,
  onComplete,
  onSkip,
  onToast,
}: OnboardingModalProps) {
  const [step, setStep] = useState<0 | 1 | 2>(0);
  const [draftGoals, setDraftGoals] = useState<string[]>(() => normalizeUserGoals(prefs.userGoals));
  const [customGoal, setCustomGoal] = useState('');
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [systemDark, setSystemDark] = useState<boolean>(getSystemDark);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const prevFocusRef = useRef<HTMLElement | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  const ot = onboardingStringsFor(prefs.lang);
  const st = settingsStringsFor(prefs.lang);
  const uiStyle: 'glassy' | 'basic' = prefs.uiStyle === 'basic' ? 'basic' : 'glassy';
  const backdropIntensity: BackdropIntensity = normalizeBackdropIntensity(prefs.backdropIntensity);
  const enhancedEffects = prefs.enhancedEffects !== false;
  const activeCustomHex = normalizeCustomAccentHex(prefs.accentId);
  const [customHexInput, setCustomHexInput] = useState<string>(activeCustomHex ?? '');
  const [customHexInvalid, setCustomHexInvalid] = useState(false);

  useEffect(() => {
    setCustomHexInput(activeCustomHex ?? '');
    setCustomHexInvalid(false);
  }, [activeCustomHex]);
  const presets = useMemo(() => buildGoalPresets(ot), [ot]);
  const darkThemes = useMemo(() => MODEX_THEMES.filter((x) => x.palette.isDark), []);
  const lightThemes = useMemo(() => MODEX_THEMES.filter((x) => !x.palette.isDark), []);

  useEffect(() => {
    if (!open) return;
    setStep(0);
    setDraftGoals(normalizeUserGoals(prefs.userGoals));
    setCustomGoal('');
    setCopiedId(null);
    prevFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const raf = window.requestAnimationFrame(() => {
      dialogRef.current?.focus();
    });
    return () => {
      window.cancelAnimationFrame(raf);
      if (prevFocusRef.current && typeof prevFocusRef.current.focus === 'function') {
        prevFocusRef.current.focus();
      }
    };
    // Initialize only when modal transitions open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const handler = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    mq.addEventListener?.('change', handler);
    return () => mq.removeEventListener?.('change', handler);
  }, []);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onSkip();
        return;
      }
      if (e.key === 'Tab' && dialogRef.current) {
        const focusables = getFocusableElements(dialogRef.current);
        if (focusables.length === 0) return;
        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        const active = document.activeElement;
        if (e.shiftKey && (active === first || active === dialogRef.current)) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && active === last) {
          e.preventDefault();
          first.focus();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onSkip, open]);

  const previewTheme = useMemo(() => {
    const activeId = resolveActiveThemeId(
      prefs.themeMode,
      prefs.darkThemeId,
      prefs.lightThemeId,
      systemDark,
    );
    return resolveThemeAndSyntax(activeId, prefs.accentId);
  }, [prefs.accentId, prefs.darkThemeId, prefs.lightThemeId, prefs.themeMode, systemDark]);

  const selectedGoalKeys = useMemo(() => {
    const keys = new Set<GoalKey>();
    for (const g of draftGoals) {
      const lower = g.toLowerCase();
      for (const preset of presets) {
        if (preset.aliases.some((alias) => alias.toLowerCase() === lower)) {
          keys.add(preset.key);
        }
      }
    }
    return keys;
  }, [draftGoals, presets]);

  const customSelectedGoals = useMemo(() => {
    const presetAliases = new Set(presets.flatMap((p) => p.aliases.map((a) => a.toLowerCase())));
    return draftGoals.filter((g) => !presetAliases.has(g.toLowerCase()));
  }, [draftGoals, presets]);

  const agentHints = useMemo<AgentHint[]>(() => {
    const list: AgentHint[] = [
      { id: 'codex', name: 'Codex', hint: ot.onboardHintCodex, goals: ['coding', 'review', 'ops'] },
      { id: 'antigravity', name: 'Antigravity', hint: ot.onboardHintAntigravity, goals: ['multiAgent', 'coding', 'learning'] },
      { id: 'opencode', name: 'OpenCode', hint: ot.onboardHintOpencode, goals: ['coding', 'learning', 'ops'] },
      { id: 'claude', name: 'Claude Code', hint: ot.onboardHintClaude, goals: ['review', 'learning', 'multiAgent'] },
    ];
    if (selectedGoalKeys.size === 0) return list;
    return [...list].sort((a, b) => {
      const scoreA = a.goals.filter((g) => selectedGoalKeys.has(g)).length;
      const scoreB = b.goals.filter((g) => selectedGoalKeys.has(g)).length;
      return scoreB - scoreA;
    });
  }, [selectedGoalKeys, ot]);

  const starterCards = useMemo<StarterCard[]>(() => {
    if (snippets.length > 0) {
      return snippets.slice(0, 3).map((s) => ({
        id: `snip:${s.name}`,
        title: s.title?.trim() || `/${s.name}`,
        badge: `/${s.name}`,
        body: s.body,
      }));
    }
    const pool: Array<StarterCard & { goals: GoalKey[] }> = [
      { id: 'debug', title: ot.onboardStarterDebugTitle, body: ot.onboardStarterDebugBody, goals: ['coding'] },
      { id: 'review', title: ot.onboardStarterReviewTitle, body: ot.onboardStarterReviewBody, goals: ['review'] },
      { id: 'ops', title: ot.onboardStarterOpsTitle, body: ot.onboardStarterOpsBody, goals: ['ops'] },
      { id: 'orch', title: ot.onboardStarterOrchTitle, body: ot.onboardStarterOrchBody, goals: ['multiAgent'] },
      { id: 'explore', title: ot.onboardStarterExploreTitle, body: ot.onboardStarterExploreBody, goals: ['learning'] },
    ];
    const ordered =
      selectedGoalKeys.size === 0
        ? pool
        : [...pool].sort((a, b) => {
            const scoreA = a.goals.filter((g) => selectedGoalKeys.has(g)).length;
            const scoreB = b.goals.filter((g) => selectedGoalKeys.has(g)).length;
            return scoreB - scoreA;
          });
    return ordered.slice(0, 3);
  }, [selectedGoalKeys, snippets, ot]);

  if (!open) return null;

  const isPresetSelected = (preset: GoalPreset) =>
    draftGoals.some((g) => preset.aliases.some((alias) => alias.toLowerCase() === g.toLowerCase()));

  const togglePreset = (preset: GoalPreset) => {
    setDraftGoals((prev) => {
      const exists = prev.some((g) => preset.aliases.some((alias) => alias.toLowerCase() === g.toLowerCase()));
      if (exists) {
        return prev.filter((g) => !preset.aliases.some((alias) => alias.toLowerCase() === g.toLowerCase()));
      }
      if (prev.length >= MAX_USER_GOALS) return prev;
      return [...prev, preset.label.slice(0, USER_GOAL_MAX_CHARS)];
    });
  };

  const trimmedCustom = customGoal.trim().slice(0, USER_GOAL_MAX_CHARS).trim();
  const canAddCustom =
    trimmedCustom.length > 0 &&
    draftGoals.length < MAX_USER_GOALS &&
    !draftGoals.some((g) => g.toLowerCase() === trimmedCustom.toLowerCase());

  const addCustomGoal = () => {
    if (!canAddCustom) return;
    setDraftGoals((prev) => [...prev, trimmedCustom]);
    setCustomGoal('');
  };

  const removeGoal = (target: string) => {
    setDraftGoals((prev) => prev.filter((g) => g !== target));
  };

  const handleCopyPrompt = (card: StarterCard) => {
    const markCopied = () => {
      setCopiedId(card.id);
      onToast?.(ot.onboardPromptCopied);
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => {
        setCopiedId((cur) => (cur === card.id ? null : cur));
        copyTimerRef.current = null;
      }, 1500);
    };
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(card.body).then(markCopied, markCopied);
    } else {
      markCopied();
    }
  };

  const stepText = ot.onboardStepOf
    .replace('{step}', String(step + 1))
    .replace('{total}', String(TOTAL_STEPS));

  const { palette, syntax } = previewTheme;
  const previewGlassy = uiStyle === 'glassy';
  const previewBlur = previewGlassy && enhancedEffects ? 'blur(18px) saturate(155%)' : 'none';
  const previewHarmony = deriveAccentHarmony(palette.accent, palette.isDark);
  const previewScale = backdropIntensity === 'off' ? 0 : backdropIntensity === 'subtle' ? 0.4 : 1;
  const previewShellImage =
    previewGlassy && previewScale > 0
      ? [
          `radial-gradient(72% 48% at 90% 6%, ${rgba(auroraBloomPigment(palette.accent, palette.isDark), (palette.isDark ? 0.44 : 0.30) * previewScale)} 0%, transparent 72%)`,
          `radial-gradient(78% 52% at 12% 96%, ${rgba(auroraBloomPigment(previewHarmony.cool, palette.isDark), (palette.isDark ? 0.36 : 0.24) * previewScale)} 0%, transparent 74%)`,
          `radial-gradient(56% 36% at 94% 88%, ${rgba(auroraBloomPigment(previewHarmony.warm, palette.isDark), (palette.isDark ? 0.28 : 0.20) * previewScale)} 0%, transparent 72%)`,
        ].join(', ')
      : 'none';
  const previewChromeBg = previewGlassy ? rgba(palette.mantle, palette.isDark ? 0.56 : 0.68) : palette.mantle;
  const previewBorder = previewGlassy ? rgba(palette.text, palette.isDark ? 0.16 : 0.14) : palette.hairline;
  const previewUiFont = resolveUIFontStack(prefs.uiFont);
  const previewMonoFont = resolveMonoFontStack(prefs.monoFont);
  const activePreset = ACCENT_PRESETS.find((p) => p.id === prefs.accentId.trim().toLowerCase());
  const colorPickerValue = (
    activeCustomHex ??
    (activePreset && activePreset.id !== 'theme'
      ? palette.isDark
        ? activePreset.darkColor
        : activePreset.lightColor
      : palette.accent)
  ).toLowerCase();

  const isAgentReady = (id: string) =>
    agents.some((a) => a.id.trim().toLowerCase() === id && a.ready);

  const renderStepBody = () => {
    if (step === 0) {
      return (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <h2 style={{ margin: 0, fontSize: 18, fontWeight: 600, letterSpacing: '-0.02em', color: 'var(--mx-text)' }}>
              {ot.onboardGoalsTitle}
            </h2>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--mx-subtext)', maxWidth: '62ch' }}>
              {ot.onboardGoalsSub}
            </p>
          </div>

          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }} role="group" aria-label={ot.onboardGoalsTitle}>
            {presets.map((preset) => {
              const selected = isPresetSelected(preset);
              const Icon = preset.icon;
              const disabled = !selected && draftGoals.length >= MAX_USER_GOALS;
              return (
                <button
                  key={preset.key}
                  type="button"
                  aria-pressed={selected}
                  disabled={disabled}
                  className={`mx-btn ${selected ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                  style={{
                    borderRadius: 'var(--mx-r-pill)',
                    minHeight: 38,
                    padding: '0 14px',
                    gap: 8,
                    fontSize: 13,
                    fontWeight: selected ? 600 : 500,
                  }}
                  onClick={() => togglePreset(preset)}
                >
                  {selected ? <Check size={14} aria-hidden="true" /> : <Icon size={14} aria-hidden="true" />}
                  <span>{preset.label}</span>
                </button>
              );
            })}
          </div>

          <div className="mx-sheet-section" style={{ gap: 8 }}>
            <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
              <input
                type="text"
                className="mx-input"
                value={customGoal}
                maxLength={USER_GOAL_MAX_CHARS}
                placeholder={ot.onboardCustomGoalPlaceholder}
                aria-label={ot.onboardCustomGoalPlaceholder}
                style={{ flex: '1 1 220px', minWidth: 0, borderRadius: 'var(--mx-r-md)' }}
                onChange={(e) => setCustomGoal(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    addCustomGoal();
                  }
                }}
              />
              <button
                type="button"
                className="mx-btn mx-btn-outlined"
                disabled={!canAddCustom}
                onClick={addCustomGoal}
                style={{ borderRadius: 'var(--mx-r-pill)', minHeight: 36, padding: '0 14px' }}
              >
                <Plus size={14} aria-hidden="true" />
                <span>{ot.onboardAddGoal}</span>
              </button>
            </div>

            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
              <span style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
                {ot.onboardGoalsLimit.replace('{max}', String(MAX_USER_GOALS))}
              </span>
              <span className="tabular" style={{ fontSize: 12, color: draftGoals.length >= MAX_USER_GOALS ? 'var(--mx-warning)' : 'var(--mx-subtext)', fontWeight: 600 }}>
                {draftGoals.length} / {MAX_USER_GOALS}
              </span>
            </div>

            {customSelectedGoals.length > 0 && (
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginTop: 2 }}>
                {customSelectedGoals.map((goal) => (
                  <span
                    key={goal}
                    className="mx-tag-chip"
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 6,
                      padding: '4px 6px 4px 12px',
                      fontSize: 12.5,
                      color: 'var(--mx-text)',
                    }}
                  >
                    <span>{goal}</span>
                    <button
                      type="button"
                      className="mx-btn mx-btn-icon"
                      style={{ width: 22, height: 22, borderRadius: 'var(--mx-r-pill)' }}
                      aria-label={ot.onboardRemoveGoal.replace('{goal}', goal)}
                      onClick={() => removeGoal(goal)}
                    >
                      <X size={12} aria-hidden="true" />
                    </button>
                  </span>
                ))}
              </div>
            )}
          </div>
        </div>
      );
    }

    if (step === 1) {
      return (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
            <h2 style={{ margin: 0, fontSize: 18, fontWeight: 600, letterSpacing: '-0.02em', color: 'var(--mx-text)' }}>
              {ot.onboardLookTitle}
            </h2>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--mx-subtext)' }}>
              {ot.onboardLookSub}
            </p>
          </div>

          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))',
              gap: 16,
              alignItems: 'start',
            }}
          >
            {/* Controls */}
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12, minWidth: 0 }}>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, justifyContent: 'space-between', alignItems: 'center' }}>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.uiStyleLabel}</span>
                  <div className="mx-seg" role="group" aria-label={t.uiStyleLabel}>
                    {(['glassy', 'basic'] as const).map((styleVal) => (
                      <button
                        key={styleVal}
                        type="button"
                        aria-pressed={uiStyle === styleVal}
                        className={`mx-seg-item ${uiStyle === styleVal ? 'active' : ''}`}
                        onClick={() => onUpdatePrefs((p) => ({ ...p, uiStyle: styleVal }))}
                      >
                        {styleVal === 'glassy' ? t.uiStyleGlassy : t.uiStyleBasic}
                      </button>
                    ))}
                  </div>
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.themeMode}</span>
                  <div className="mx-seg" role="group" aria-label={t.themeMode}>
                    {(
                      [
                        ['system', t.modeSystem],
                        ['dark', t.modeDark],
                        ['light', t.modeLight],
                      ] as Array<[ThemeMode, string]>
                    ).map(([m, label]) => (
                      <button
                        key={m}
                        type="button"
                        aria-pressed={prefs.themeMode === m}
                        className={`mx-seg-item ${prefs.themeMode === m ? 'active' : ''}`}
                        onClick={() => onUpdatePrefs((p) => ({ ...p, themeMode: m }))}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                </div>
              </div>

              {uiStyle === 'glassy' && (
                <div
                  className="mx-sheet-row mx-subcard"
                  style={{
                    padding: '10px 12px',
                  }}
                >
                  <div className="mx-sheet-row-text">
                    <span className="mx-sheet-row-title">{st.backdropIntensityLabel}</span>
                    <span className="mx-sheet-row-desc">{st.backdropIntensityDesc}</span>
                  </div>
                  <div className="mx-seg" role="group" aria-label={st.backdropIntensityLabel}>
                    {(
                      [
                        ['off', st.backdropIntensityOff],
                        ['subtle', st.backdropIntensitySubtle],
                        ['vivid', st.backdropIntensityVivid],
                      ] as Array<[BackdropIntensity, string]>
                    ).map(([val, label]) => (
                      <button
                        key={val}
                        type="button"
                        aria-pressed={backdropIntensity === val}
                        className={`mx-seg-item ${backdropIntensity === val ? 'active' : ''}`}
                        onClick={() => onUpdatePrefs((p) => ({ ...p, backdropIntensity: val }))}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                </div>
              )}

              <div
                className="mx-sheet-row mx-subcard"
                style={{
                  padding: '10px 12px',
                }}
              >
                <div className="mx-sheet-row-text">
                  <span className="mx-sheet-row-title">{t.enhancedEffectsLabel}</span>
                  <span className="mx-sheet-row-desc">{t.enhancedEffectsDesc}</span>
                </div>
                <SheetSwitchControl
                  label={t.enhancedEffectsLabel}
                  checked={enhancedEffects}
                  onToggle={() =>
                    onUpdatePrefs((p) => ({ ...p, enhancedEffects: !(p.enhancedEffects !== false) }))
                  }
                />
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 10 }}>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.uiFont}</span>
                  <ModexSelect
                    compact
                    value={prefs.uiFont}
                    ariaLabel={t.uiFont}
                    options={[
                      { value: 'roboto', label: 'Roboto' },
                      { value: 'inter', label: 'Inter' },
                      { value: 'system', label: 'System UI' },
                    ]}
                    onChange={(val) => onUpdatePrefs((p) => ({ ...p, uiFont: val as UIFontChoice }))}
                  />
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.monoFont}</span>
                  <ModexSelect
                    compact
                    mono
                    value={prefs.monoFont}
                    ariaLabel={t.monoFont}
                    options={[
                      { value: 'jetbrains-mono', label: 'JetBrains Mono' },
                      { value: 'fira-code', label: 'Fira Code' },
                      { value: 'system-mono', label: 'System Mono' },
                    ]}
                    onChange={(val) => onUpdatePrefs((p) => ({ ...p, monoFont: val as MonoFontChoice }))}
                  />
                </div>
              </div>

              <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.accentColor}</span>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                  {ACCENT_PRESETS.map((preset) => {
                    const active = preset.id === prefs.accentId;
                    const swatch =
                      preset.id === 'theme'
                        ? active
                          ? 'var(--mx-on-accent)'
                          : 'var(--mx-accent)'
                        : palette.isDark
                          ? preset.darkColor
                          : preset.lightColor;
                    return (
                      <button
                        key={preset.id}
                        type="button"
                        aria-pressed={active}
                        className={`mx-btn mx-btn-sm ${active ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                        style={{ borderRadius: 'var(--mx-r-pill)' }}
                        onClick={() => onUpdatePrefs((p) => ({ ...p, accentId: preset.id }))}
                      >
                        <span
                          aria-hidden="true"
                          style={{
                            width: 10,
                            height: 10,
                            borderRadius: '50%',
                            background: swatch,
                            border: active ? '1.5px solid var(--mx-on-accent)' : '1px solid var(--mx-hairline)',
                          }}
                        />
                        <span>{prefs.lang === 'vi' ? preset.nameVi : preset.nameEn}</span>
                      </button>
                    );
                  })}
                  <div
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 6,
                      padding: '2px 4px 2px 8px',
                      borderRadius: 'var(--mx-r-pill)',
                      border: `1px solid ${activeCustomHex ? 'var(--mx-accent)' : 'var(--mx-glass-border, var(--mx-hairline))'}`,
                      background: activeCustomHex
                        ? 'color-mix(in srgb, var(--mx-primary-container) 62%, transparent)'
                        : 'var(--mx-glass-control-bg, var(--mx-surface))',
                    }}
                  >
                    <input
                      type="color"
                      aria-label={st.customAccentAria}
                      title={st.customAccentLabel}
                      value={colorPickerValue}
                      onChange={(e) => {
                        const normalized = normalizeCustomAccentHex(e.target.value);
                        if (!normalized) return;
                        setCustomHexInput(normalized);
                        setCustomHexInvalid(false);
                        onUpdatePrefs((p) => ({ ...p, accentId: normalized }));
                      }}
                      style={{
                        width: 18,
                        height: 18,
                        padding: 0,
                        border: '1px solid var(--mx-hairline)',
                        borderRadius: '50%',
                        background: 'transparent',
                        cursor: 'pointer',
                        flexShrink: 0,
                      }}
                    />
                    <input
                      type="text"
                      className="mx-input mono"
                      value={customHexInput}
                      placeholder="#89B4FA"
                      aria-label={st.customAccentLabel}
                      aria-invalid={customHexInvalid || undefined}
                      style={{
                        width: 82,
                        height: 24,
                        padding: '0 6px',
                        fontSize: 11.5,
                        borderColor: customHexInvalid ? 'var(--mx-danger)' : 'transparent',
                        background: 'transparent',
                      }}
                      onChange={(e) => {
                        const raw = e.target.value;
                        setCustomHexInput(raw);
                        if (!raw.trim()) {
                          setCustomHexInvalid(false);
                          return;
                        }
                        const normalized = normalizeCustomAccentHex(raw);
                        if (normalized) {
                          setCustomHexInvalid(false);
                          onUpdatePrefs((p) => ({ ...p, accentId: normalized }));
                        } else {
                          setCustomHexInvalid(true);
                        }
                      }}
                    />
                  </div>
                </div>
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: 10 }}>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{ot.onboardDarkPalette}</span>
                  <ModexSelect
                    compact
                    value={prefs.darkThemeId}
                    ariaLabel={ot.onboardDarkPalette}
                    options={darkThemes.map((spec) => ({
                      value: spec.id,
                      label: prefs.lang === 'vi' ? spec.nameVi : spec.nameEn,
                      description: prefs.lang === 'vi' ? spec.subtitleVi : spec.subtitleEn,
                    }))}
                    onChange={(darkThemeId) =>
                      onUpdatePrefs((p) => ({
                        ...p,
                        darkThemeId,
                        themeMode: p.themeMode === 'light' ? 'dark' : p.themeMode,
                      }))
                    }
                  />
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{ot.onboardLightPalette}</span>
                  <ModexSelect
                    compact
                    value={prefs.lightThemeId}
                    ariaLabel={ot.onboardLightPalette}
                    options={lightThemes.map((spec) => ({
                      value: spec.id,
                      label: prefs.lang === 'vi' ? spec.nameVi : spec.nameEn,
                      description: prefs.lang === 'vi' ? spec.subtitleVi : spec.subtitleEn,
                    }))}
                    onChange={(lightThemeId) =>
                      onUpdatePrefs((p) => ({
                        ...p,
                        lightThemeId,
                        themeMode: p.themeMode === 'dark' ? 'light' : p.themeMode,
                      }))
                    }
                  />
                </div>
              </div>
            </div>

            {/* Live Preview Card */}
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6, minWidth: 0 }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{ot.onboardPreviewLabel}</span>
              <div
                data-testid="onboarding-live-preview"
                data-preview-style={uiStyle}
                data-preview-backdrop={previewGlassy ? backdropIntensity : 'off'}
                data-preview-effects={enhancedEffects ? 'on' : 'off'}
                style={{
                  borderRadius: 'var(--mx-r-card)',
                  border: `1px solid ${previewBorder}`,
                  backgroundColor: palette.base,
                  backgroundImage: previewShellImage,
                  color: palette.text,
                  fontFamily: previewUiFont,
                  overflow: 'hidden',
                  display: 'flex',
                  flexDirection: 'column',
                  minHeight: 248,
                }}
              >
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                    padding: '9px 12px',
                    background: previewChromeBg,
                    WebkitBackdropFilter: previewBlur,
                    backdropFilter: previewBlur,
                    borderBottom: `1px solid ${previewBorder}`,
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 7, minWidth: 0 }}>
                    <ModexMark size={18} />
                    <span style={{ fontSize: 12.5, fontWeight: 600, color: palette.text }}>
                      {prefs.lang === 'vi'
                        ? MODEX_THEMES.find((x) => x.id === palette.id)?.nameVi ?? palette.name
                        : MODEX_THEMES.find((x) => x.id === palette.id)?.nameEn ?? palette.name}
                    </span>
                  </div>
                  <span
                    style={{
                      fontSize: 10.5,
                      fontWeight: 600,
                      padding: '2px 8px',
                      borderRadius: 'var(--mx-r-pill)',
                      background: previewGlassy ? rgba(palette.accent, 0.16) : palette.surface,
                      color: previewGlassy ? palette.accent : palette.subtext,
                      border: `1px solid ${previewGlassy ? rgba(palette.accent, 0.35) : previewBorder}`,
                    }}
                  >
                    {uiStyle === 'glassy' ? t.uiStyleGlassy : t.uiStyleBasic}
                  </span>
                </div>

                <div style={{ flex: 1, padding: '12px', display: 'flex', flexDirection: 'column', gap: 10 }}>
                  <div
                    style={{
                      alignSelf: 'flex-end',
                      maxWidth: '86%',
                      padding: '8px 11px',
                      borderRadius: 'var(--mx-r-md)',
                      background: previewGlassy ? rgba(palette.surface, palette.isDark ? 0.72 : 0.85) : palette.surface,
                      WebkitBackdropFilter: previewBlur,
                      backdropFilter: previewBlur,
                      border: `1px solid ${previewBorder}`,
                      fontSize: 12.5,
                      lineHeight: 1.4,
                      color: palette.text,
                    }}
                  >
                    {ot.onboardPreviewUserMsg}
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6, maxWidth: '94%' }}>
                    <div style={{ fontSize: 12.5, lineHeight: 1.45, color: palette.text }}>
                      {ot.onboardPreviewAgentMsg}
                    </div>
                    <div
                      style={{
                        fontFamily: previewMonoFont,
                        fontSize: 11.5,
                        padding: '6px 9px',
                        borderRadius: 10,
                        background: palette.crust,
                        border: `1px solid ${previewBorder}`,
                        color: syntax.function,
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      <span style={{ color: syntax.keyword }}>const</span>{' '}
                      <span style={{ color: palette.text }}>status</span> ={' '}
                      <span style={{ color: syntax.string }}>&quot;verified&quot;</span>;
                    </div>
                  </div>
                </div>

                <div style={{ padding: '0 10px 10px' }}>
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: 8,
                      padding: '7px 10px',
                      borderRadius: 'var(--mx-r-pill)',
                      background: previewChromeBg,
                      WebkitBackdropFilter: previewBlur,
                      backdropFilter: previewBlur,
                      border: `1px solid ${previewBorder}`,
                      fontSize: 12,
                      color: palette.subtext,
                    }}
                  >
                    <span>{ot.onboardPreviewComposer}</span>
                    <span
                      style={{
                        width: 22,
                        height: 22,
                        borderRadius: '50%',
                        background: palette.accent,
                        color: palette.onAccent,
                        display: 'inline-flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                        flexShrink: 0,
                      }}
                    >
                      <Sparkles size={11} aria-hidden="true" />
                    </span>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      );
    }

    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
          <h2 style={{ margin: 0, fontSize: 18, fontWeight: 600, letterSpacing: '-0.02em', color: 'var(--mx-text)' }}>
            {ot.onboardReadyTitle}
          </h2>
          <p style={{ margin: 0, fontSize: 13.5, color: 'var(--mx-subtext)' }}>
            {ot.onboardReadySub}
          </p>
        </div>

        {/* Zero-Trust Callout */}
        <div
          className="mx-subcard"
          style={{
            display: 'flex',
            alignItems: 'flex-start',
            gap: 10,
            padding: '11px 13px',
          }}
        >
          <ShieldCheck size={17} style={{ color: 'var(--mx-accent)', flexShrink: 0, marginTop: 1 }} aria-hidden="true" />
          <div style={{ display: 'flex', flexDirection: 'column', gap: 3, minWidth: 0 }}>
            <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--mx-text)' }}>{ot.onboardZeroTrustTitle}</span>
            <span style={{ fontSize: 12, lineHeight: 1.45, color: 'var(--mx-subtext)' }}>{ot.onboardZeroTrustDesc}</span>
          </div>
        </div>

        {/* Agent Setup Hints */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: 7 }}>
          <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{ot.onboardAgentsHeading}</span>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))', gap: 8 }}>
            {agentHints.map((item) => {
              const ready = isAgentReady(item.id);
              const recommended = selectedGoalKeys.size > 0 && item.goals.some((g) => selectedGoalKeys.has(g));
              return (
                <div
                  key={item.id}
                  className="mx-subcard"
                  style={{
                    display: 'flex',
                    alignItems: 'flex-start',
                    gap: 10,
                    padding: '10px 12px',
                  }}
                >
                  <AgentIcon agent={item.id} size={20} />
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 0, flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, flexWrap: 'wrap' }}>
                      <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--mx-text)' }}>{item.name}</span>
                      <span
                        className={!ready && !recommended ? 'mx-tag-chip' : undefined}
                        style={{
                          fontSize: 10.5,
                          fontWeight: 600,
                          padding: '1px 7px',
                          borderRadius: 'var(--mx-r-pill)',
                          background: ready
                            ? 'color-mix(in srgb, var(--mx-success) 16%, transparent)'
                            : recommended
                              ? 'color-mix(in srgb, var(--mx-accent) 16%, transparent)'
                              : undefined,
                          color: ready ? 'var(--mx-success)' : recommended ? 'var(--mx-accent)' : 'var(--mx-subtext)',
                          border: ready || recommended ? '1px solid var(--mx-hairline)' : undefined,
                        }}
                      >
                        {ready
                          ? ot.onboardAgentReadyBadge
                          : recommended
                            ? ot.onboardAgentRecommendedBadge
                            : ot.onboardAgentNotDetected}
                      </span>
                    </div>
                    <span style={{ fontSize: 11.5, lineHeight: 1.4, color: 'var(--mx-subtext)' }}>{item.hint}</span>
                  </div>
                </div>
              );
            })}
          </div>
        </div>

        {/* Starter Snippets */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: 7 }}>
          <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{ot.onboardStartersHeading}</span>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(210px, 1fr))', gap: 8 }}>
            {starterCards.map((card) => {
              const copied = copiedId === card.id;
              return (
                <div
                  key={card.id}
                  className="mx-subcard"
                  style={{
                    display: 'flex',
                    flexDirection: 'column',
                    justifyContent: 'space-between',
                    gap: 8,
                    padding: '10px 12px',
                  }}
                >
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
                      <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--mx-text)' }}>{card.title}</span>
                      {card.badge && (
                        <span className="mono" style={{ fontSize: 10.5, color: 'var(--mx-accent)' }}>
                          {card.badge}
                        </span>
                      )}
                    </div>
                    <span
                      style={{
                        fontSize: 11.5,
                        lineHeight: 1.4,
                        color: 'var(--mx-subtext)',
                        display: '-webkit-box',
                        WebkitLineClamp: 3,
                        WebkitBoxOrient: 'vertical',
                        overflow: 'hidden',
                      }}
                    >
                      {card.body}
                    </span>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-outlined"
                      style={{ borderRadius: 'var(--mx-r-pill)' }}
                      onClick={() => handleCopyPrompt(card)}
                    >
                      {copied ? <Check size={12} aria-hidden="true" /> : <Copy size={12} aria-hidden="true" />}
                      <span>{copied ? t.copied : ot.onboardCopyPrompt}</span>
                    </button>
                    {onUseStarterPrompt && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-sm mx-btn-outlined"
                        style={{ borderRadius: 'var(--mx-r-pill)' }}
                        onClick={() => {
                          onUseStarterPrompt(card.body);
                          onComplete(normalizeUserGoals(draftGoals));
                        }}
                      >
                        <span>{ot.onboardUsePrompt}</span>
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      </div>
    );
  };

  return (
    <div
      className="mx-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={t.onboardDialogLabel}
    >
      <div
        ref={dialogRef}
        tabIndex={-1}
        className="mx-modal-card mx-glass-surface"
        style={{ maxWidth: 760, maxHeight: '88vh' }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 9, minWidth: 0 }}>
            <ModexMark size={22} />
            <h3 className="mx-modal-title">{t.onboardDialogLabel}</h3>
          </div>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onSkip}
            aria-label={t.close}
            title={t.close}
          >
            <ChatGlyph name="close" size={16} />
          </button>
        </div>

        <div className="mx-modal-body" style={{ padding: '18px 20px' }}>
          {renderStepBody()}
        </div>

        <div
          className="mx-modal-foot"
          style={{ justifyContent: 'space-between', flexWrap: 'wrap', gap: 10 }}
        >
          <button
            type="button"
            className="mx-btn mx-btn-outlined"
            style={{ borderRadius: 'var(--mx-r-pill)' }}
            onClick={onSkip}
          >
            {ot.onboardSkip}
          </button>

          <div
            style={{ display: 'flex', alignItems: 'center', gap: 8 }}
          >
            <nav style={{ display: 'flex', alignItems: 'center', gap: 5 }} aria-label={stepText}>
              {([0, 1, 2] as const).map((idx) => {
                const active = step === idx;
                return (
                  <button
                    key={idx}
                    type="button"
                    aria-current={active ? 'step' : undefined}
                    aria-label={ot.onboardStepOf
                      .replace('{step}', String(idx + 1))
                      .replace('{total}', String(TOTAL_STEPS))}
                    onClick={() => setStep(idx)}
                    style={{
                      width: active ? 20 : 8,
                      height: 8,
                      padding: 0,
                      border: 'none',
                      borderRadius: 'var(--mx-r-pill)',
                      background: active ? 'var(--mx-accent)' : 'var(--mx-overlay)',
                      cursor: 'pointer',
                    }}
                  />
                );
              })}
            </nav>
            <span className="tabular" style={{ fontSize: 12, color: 'var(--mx-subtext)', fontWeight: 500 }}>
              {stepText}
            </span>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            {step > 0 && (
              <button
                type="button"
                className="mx-btn mx-btn-outlined"
                style={{ borderRadius: 'var(--mx-r-pill)' }}
                onClick={() => setStep((s) => (s > 0 ? ((s - 1) as 0 | 1 | 2) : s))}
              >
                {ot.onboardBack}
              </button>
            )}
            {step < 2 ? (
              <button
                type="button"
                className="mx-btn mx-btn-primary"
                style={{ borderRadius: 'var(--mx-r-pill)' }}
                onClick={() => setStep((s) => (s < 2 ? ((s + 1) as 0 | 1 | 2) : s))}
              >
                {ot.onboardNext}
              </button>
            ) : (
              <button
                type="button"
                className="mx-btn mx-btn-primary"
                style={{ borderRadius: 'var(--mx-r-pill)' }}
                onClick={() => onComplete(normalizeUserGoals(draftGoals))}
              >
                {ot.onboardGetStarted}
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
