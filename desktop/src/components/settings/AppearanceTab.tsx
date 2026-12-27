import { useEffect, useState } from 'react';
import { ChatGlyph } from '../icons/ChatGlyph';
import type { Dict, Lang } from '../../i18n/strings';
import { settingsStringsFor, type SettingsStrings } from '../../i18n/settingsStrings';
import { normalizeBackdropIntensity, type BackdropIntensity } from '../../theme/applyTheme';
import { ACCENT_PRESETS, MODEX_THEMES, normalizeCustomAccentHex, type ThemeMode } from '../../theme/catalog';
import { SheetSwitchControl } from './SettingsControls';

interface AppearanceTabProps {
  t: Dict;
  st?: SettingsStrings;
  themeMode: ThemeMode;
  darkThemeId: string;
  lightThemeId: string;
  accentId: string;
  lang: Lang;
  uiStyle?: 'glassy' | 'basic';
  backdropIntensity?: BackdropIntensity;
  enhancedEffects?: boolean;
  configDir?: string;
  hasResetDesktopConfig: boolean;
  onChangeThemeMode: (mode: ThemeMode) => void;
  onSelectTheme: (id: string, isDark: boolean) => void;
  onSelectAccent: (id: string) => void;
  onChangeLang: (lang: Lang) => void;
  onChangeUiStyle?: (style: 'glassy' | 'basic') => void;
  onChangeBackdropIntensity?: (intensity: BackdropIntensity) => void;
  onChangeEnhancedEffects?: (enabled: boolean) => void;
  onReplayOnboarding?: () => void;
  onRequestResetDesktop: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function AppearanceTab({
  t,
  st,
  themeMode,
  darkThemeId,
  lightThemeId,
  accentId,
  lang,
  uiStyle = 'glassy',
  backdropIntensity = 'vivid',
  enhancedEffects = true,
  configDir,
  hasResetDesktopConfig,
  onChangeThemeMode,
  onSelectTheme,
  onSelectAccent,
  onChangeLang,
  onChangeUiStyle,
  onChangeBackdropIntensity,
  onChangeEnhancedEffects,
  onReplayOnboarding,
  onRequestResetDesktop,
  onToast,
}: AppearanceTabProps) {
  const effectiveSt = st ?? settingsStringsFor(lang);
  const effectiveUiStyle: 'glassy' | 'basic' = uiStyle === 'basic' ? 'basic' : 'glassy';
  const effectiveBackdropIntensity = normalizeBackdropIntensity(backdropIntensity);
  const effectiveEnhancedEffects = enhancedEffects !== false;
  const activeCustomHex = normalizeCustomAccentHex(accentId);
  const [customHexInput, setCustomHexInput] = useState<string>(activeCustomHex ?? '');
  const [customHexDirtyInvalid, setCustomHexDirtyInvalid] = useState<boolean>(false);

  useEffect(() => {
    setCustomHexInput(activeCustomHex ?? '');
    setCustomHexDirtyInvalid(false);
  }, [activeCustomHex]);

  const activePreset = ACCENT_PRESETS.find((p) => p.id === accentId.trim().toLowerCase());
  const activeThemeSpec = MODEX_THEMES.find((x) => x.id === (themeMode === 'light' ? lightThemeId : darkThemeId));
  const fallbackPickerHex =
    activeCustomHex ??
    (activePreset && activePreset.id !== 'theme'
      ? themeMode === 'light'
        ? activePreset.lightColor
        : activePreset.darkColor
      : activeThemeSpec?.palette.accent ?? '#89B4FA');
  const colorPickerValue = (normalizeCustomAccentHex(fallbackPickerHex) ?? '#89B4FA').toLowerCase();

  const handleCustomHexChange = (raw: string) => {
    setCustomHexInput(raw);
    const trimmed = raw.trim();
    if (!trimmed) {
      setCustomHexDirtyInvalid(false);
      return;
    }
    const normalized = normalizeCustomAccentHex(raw);
    if (normalized) {
      setCustomHexDirtyInvalid(false);
      onSelectAccent(normalized);
    } else {
      setCustomHexDirtyInvalid(true);
    }
  };
  const darkThemes = MODEX_THEMES.filter((x) => x.palette.isDark);
  const lightThemes = MODEX_THEMES.filter((x) => !x.palette.isDark);

  const renderThemeGrid = (list: typeof MODEX_THEMES, activeId: string, isDark: boolean) => (
    <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(195px, 1fr))', gap: 8 }}>
      {list.map((spec) => {
        const selected = spec.id === activeId;
        return (
          <button
            key={spec.id}
            type="button"
            className={`mx-agent-card ${selected ? 'selected' : ''}`}
            style={{ padding: '9px 10px', flexDirection: 'column', alignItems: 'stretch', gap: 6 }}
            onClick={() => onSelectTheme(spec.id, isDark)}
          >
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
              <span style={{ fontSize: 13, fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {lang === 'vi' ? spec.nameVi : spec.nameEn}
              </span>
              {selected && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
            </div>
            <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
              {lang === 'vi' ? spec.subtitleVi : spec.subtitleEn}
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 5, marginTop: 2 }}>
              {[spec.palette.base, spec.palette.mantle, spec.palette.accent, spec.palette.planAccent].map((hex, i) => (
                <span
                  key={i}
                  style={{
                    width: 14,
                    height: 14,
                    borderRadius: 4,
                    background: hex,
                    border: '1px solid var(--mx-hairline)',
                  }}
                />
              ))}
            </div>
          </button>
        );
      })}
    </div>
  );

  return (
    <>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14, justifyContent: 'space-between', alignItems: 'center' }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
          <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.themeMode}</span>
          <div className="mx-seg">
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
                className={`mx-seg-item ${themeMode === m ? 'active' : ''}`}
                onClick={() => onChangeThemeMode(m)}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
          <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.language}</span>
          <div className="mx-seg">
            <button
              type="button"
              className={`mx-seg-item ${lang === 'en' ? 'active' : ''}`}
              onClick={() => onChangeLang('en')}
            >
              English
            </button>
            <button
              type="button"
              className={`mx-seg-item ${lang === 'vi' ? 'active' : ''}`}
              onClick={() => onChangeLang('vi')}
            >
              Tiếng Việt
            </button>
          </div>
        </div>
      </div>

      <div className="mx-sheet-section">
        <div className="mx-sheet-group">
          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.uiStyleLabel}</span>
              <span className="mx-sheet-row-desc">{t.uiStyleDesc}</span>
            </div>
            <div className="mx-seg" role="group" aria-label={t.uiStyleLabel}>
              {(['glassy', 'basic'] as const).map((styleVal) => (
                <button
                  key={styleVal}
                  type="button"
                  aria-pressed={effectiveUiStyle === styleVal}
                  className={`mx-seg-item ${effectiveUiStyle === styleVal ? 'active' : ''}`}
                  onClick={() => onChangeUiStyle?.(styleVal)}
                >
                  {styleVal === 'glassy' ? t.uiStyleGlassy : t.uiStyleBasic}
                </button>
              ))}
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{effectiveSt.backdropIntensityLabel}</span>
              <span className="mx-sheet-row-desc">{effectiveSt.backdropIntensityDesc}</span>
              {effectiveUiStyle === 'basic' && (
                <span className="mx-sheet-row-desc">
                  {lang === 'vi'
                    ? `Chỉ áp dụng cho giao diện ${t.uiStyleGlassy}.`
                    : `${t.uiStyleGlassy} UI style only.`}
                </span>
              )}
            </div>
            <div
              className="mx-seg"
              role="group"
              aria-label={effectiveSt.backdropIntensityLabel}
              aria-disabled={effectiveUiStyle === 'basic' || undefined}
              style={effectiveUiStyle === 'basic' ? { opacity: 0.55 } : undefined}
            >
              {(
                [
                  ['off', effectiveSt.backdropIntensityOff],
                  ['subtle', effectiveSt.backdropIntensitySubtle],
                  ['vivid', effectiveSt.backdropIntensityVivid],
                ] as Array<[BackdropIntensity, string]>
              ).map(([val, label]) => (
                <button
                  key={val}
                  type="button"
                  disabled={effectiveUiStyle === 'basic'}
                  aria-pressed={effectiveBackdropIntensity === val}
                  className={`mx-seg-item ${effectiveBackdropIntensity === val ? 'active' : ''}`}
                  onClick={() => onChangeBackdropIntensity?.(val)}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.enhancedEffectsLabel}</span>
              <span className="mx-sheet-row-desc">{t.enhancedEffectsDesc}</span>
            </div>
            <SheetSwitchControl
              label={t.enhancedEffectsLabel}
              checked={effectiveEnhancedEffects}
              onToggle={() => onChangeEnhancedEffects?.(!effectiveEnhancedEffects)}
            />
          </div>

          {onReplayOnboarding && (
            <div className="mx-sheet-row">
              <div className="mx-sheet-row-text">
                <span className="mx-sheet-row-title">{t.replayOnboardingLabel}</span>
                <span className="mx-sheet-row-desc">{t.replayOnboardingDesc}</span>
              </div>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                onClick={onReplayOnboarding}
              >
                {t.replayOnboardingBtn}
              </button>
            </div>
          )}
        </div>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.accentColor}</span>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
          {ACCENT_PRESETS.map((preset) => {
            const active = preset.id === accentId;
            const swatch =
              preset.id === 'theme'
                ? active
                  ? 'var(--mx-on-accent)'
                  : 'var(--mx-accent)'
                : themeMode === 'light'
                  ? preset.lightColor
                  : preset.darkColor;
            return (
              <button
                key={preset.id}
                type="button"
                className={`mx-btn mx-btn-sm ${active ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                onClick={() => onSelectAccent(preset.id)}
              >
                <span
                  style={{
                    width: 10,
                    height: 10,
                    borderRadius: '50%',
                    background: swatch,
                    border: active ? '1.5px solid var(--mx-on-accent)' : '1px solid var(--mx-hairline)',
                  }}
                />
                <span>{lang === 'vi' ? preset.nameVi : preset.nameEn}</span>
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
              aria-label={effectiveSt.customAccentAria}
              title={effectiveSt.customAccentLabel}
              value={colorPickerValue}
              onChange={(e) => {
                const normalized = normalizeCustomAccentHex(e.target.value);
                if (!normalized) return;
                setCustomHexInput(normalized);
                setCustomHexDirtyInvalid(false);
                onSelectAccent(normalized);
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
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
              {effectiveSt.customAccentLabel}
            </span>
            <input
              type="text"
              className="mx-input mono"
              value={customHexInput}
              onChange={(e) => handleCustomHexChange(e.target.value)}
              placeholder={effectiveSt.customAccentPlaceholder}
              aria-label={effectiveSt.customAccentPlaceholder}
              aria-invalid={customHexDirtyInvalid || undefined}
              spellCheck={false}
              maxLength={12}
              style={{
                width: 86,
                height: 24,
                minHeight: 24,
                padding: '0 7px',
                fontSize: 11.5,
                borderRadius: 'var(--mx-r-pill)',
                borderColor: customHexDirtyInvalid ? 'var(--mx-danger)' : undefined,
              }}
            />
          </div>
        </div>
        {customHexDirtyInvalid && (
          <span role="alert" style={{ fontSize: 11.5, color: 'var(--mx-danger)' }}>
            {effectiveSt.customAccentInvalid}
          </span>
        )}
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
          {t.modeDark} ({darkThemes.length})
        </span>
        {renderThemeGrid(darkThemes, darkThemeId, true)}
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
          {t.modeLight} ({lightThemes.length})
        </span>
        {renderThemeGrid(lightThemes, lightThemeId, false)}
      </div>

      {(configDir || hasResetDesktopConfig) ? (
        <div className="mx-sheet-section" style={{ marginTop: 4 }}>
          <div className="mx-sheet-group-header">{t.configFolderLabel}</div>
          <div className="mx-sheet-group">
            {configDir && (
              <div className="mx-sheet-row">
                <div className="mx-sheet-row-text">
                  <span className="mono" style={{ fontSize: 12, color: 'var(--mx-text)', wordBreak: 'break-all' }}>
                    {configDir}
                  </span>
                  <span className="mx-sheet-row-desc">{t.configFolderHint}</span>
                </div>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon mx-btn-outlined"
                  style={{ width: 28, height: 28 }}
                  title={t.copyPath}
                  aria-label={t.copyPath}
                  onClick={() => {
                    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
                      void navigator.clipboard.writeText(configDir).then(
                        () => onToast(t.copied),
                        () => onToast(configDir),
                      );
                    } else {
                      onToast(configDir);
                    }
                  }}
                >
                  <ChatGlyph name="copy" size={13} />
                </button>
              </div>
            )}
            {hasResetDesktopConfig && (
              <div className="mx-sheet-row">
                <div className="mx-sheet-row-text">
                  <span className="mx-sheet-row-title">{t.resetDesktopDefaults}</span>
                  <span className="mx-sheet-row-desc">{t.resetDesktopConfirmMsg}</span>
                </div>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-danger"
                  onClick={onRequestResetDesktop}
                >
                  <ChatGlyph name="undo" size={12} />
                  <span>{t.resetShortcut}</span>
                </button>
              </div>
            )}
          </div>
        </div>
      ) : null}
    </>
  );
}
