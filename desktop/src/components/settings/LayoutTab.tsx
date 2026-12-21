import { ModexSelect } from '../ModexSelect';
import type { Dict } from '../../i18n/strings';
import { isTauriRuntime } from '../../lib/bridgeConfig';
import type { EditorChoice } from '../../lib/types';
import type { PersistedPrefs } from '../../state/prefs';
import type {
  ChatWidthChoice,
  DensityChoice,
  MonoFontChoice,
  SidebarPositionChoice,
  UIFontChoice,
} from '../../theme/applyTheme';
import { SheetSwitchControl, StepperControl } from './SettingsControls';

interface LayoutTabProps {
  t: Dict;
  effectivePrefs: PersistedPrefs;
  onUpdatePrefs?: (updater: (prev: PersistedPrefs) => PersistedPrefs) => void;
}

export function LayoutTab({ t, effectivePrefs, onUpdatePrefs }: LayoutTabProps) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="mx-sheet-section">
        <div className="mx-sheet-group-header">{t.typographySection}</div>
        <div className="mx-sheet-group">
          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.uiZoom}</span>
              <span className="mx-sheet-row-desc">{t.uiZoomDesc}</span>
            </div>
            <StepperControl
              label={t.uiZoom}
              value={effectivePrefs.zoom}
              min={80}
              max={150}
              step={10}
              suffix="%"
              defaultValue={100}
              onChange={(zoom) => onUpdatePrefs?.((prev) => ({ ...prev, zoom }))}
            />
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.uiFont}</span>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <div style={{ width: 150 }}>
                <ModexSelect
                  compact
                  value={effectivePrefs.uiFont}
                  options={[
                    { value: 'roboto', label: 'Roboto' },
                    { value: 'inter', label: 'Inter' },
                    { value: 'system', label: 'System UI' },
                  ]}
                  ariaLabel={t.uiFont}
                  onChange={(val) =>
                    onUpdatePrefs?.((prev) => ({ ...prev, uiFont: val as UIFontChoice }))
                  }
                />
              </div>
              <StepperControl
                label={t.uiFontSize}
                value={effectivePrefs.uiFontSize}
                min={12}
                max={18}
                step={1}
                suffix="px"
                defaultValue={14}
                onChange={(uiFontSize) => onUpdatePrefs?.((prev) => ({ ...prev, uiFontSize }))}
              />
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.monoFont}</span>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <div style={{ width: 150 }}>
                <ModexSelect
                  compact
                  value={effectivePrefs.monoFont}
                  options={[
                    { value: 'jetbrains-mono', label: 'JetBrains Mono' },
                    { value: 'fira-code', label: 'Fira Code' },
                    { value: 'system-mono', label: 'System Mono' },
                  ]}
                  ariaLabel={t.monoFont}
                  onChange={(val) =>
                    onUpdatePrefs?.((prev) => ({ ...prev, monoFont: val as MonoFontChoice }))
                  }
                />
              </div>
              <StepperControl
                label={t.monoFontSize}
                value={effectivePrefs.monoFontSize}
                min={11}
                max={17}
                step={1}
                suffix="px"
                defaultValue={13}
                onChange={(monoFontSize) => onUpdatePrefs?.((prev) => ({ ...prev, monoFontSize }))}
              />
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.termFontSize}</span>
            </div>
            <StepperControl
              label={t.termFontSize}
              value={effectivePrefs.terminalFontSize}
              min={10}
              max={20}
              step={1}
              suffix="px"
              defaultValue={13}
              onChange={(terminalFontSize) =>
                onUpdatePrefs?.((prev) => ({ ...prev, terminalFontSize }))
              }
            />
          </div>
        </div>
      </div>

      <div className="mx-sheet-section">
        <div className="mx-sheet-group-header">{t.workspaceSection}</div>
        <div className="mx-sheet-group">
          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.chatWidth}</span>
            </div>
            <div className="mx-seg" role="group" aria-label={t.chatWidth}>
              {(
                [
                  ['standard', `${t.chatWidthStandard} (840px)`],
                  ['wide', `${t.chatWidthWide} (1120px)`],
                  ['full', t.chatWidthFull],
                ] as Array<[ChatWidthChoice, string]>
              ).map(([val, lbl]) => (
                <button
                  key={val}
                  type="button"
                  className={`mx-seg-item ${effectivePrefs.chatWidth === val ? 'active' : ''}`}
                  onClick={() => onUpdatePrefs?.((prev) => ({ ...prev, chatWidth: val }))}
                >
                  {lbl}
                </button>
              ))}
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.density}</span>
            </div>
            <div className="mx-seg" role="group" aria-label={t.density}>
              {(
                [
                  ['comfortable', t.densityComfortable],
                  ['compact', t.densityCompact],
                ] as Array<[DensityChoice, string]>
              ).map(([val, lbl]) => (
                <button
                  key={val}
                  type="button"
                  className={`mx-seg-item ${effectivePrefs.density === val ? 'active' : ''}`}
                  onClick={() => onUpdatePrefs?.((prev) => ({ ...prev, density: val }))}
                >
                  {lbl}
                </button>
              ))}
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.sidebarSide}</span>
            </div>
            <div className="mx-seg" role="group" aria-label={t.sidebarSide}>
              {(
                [
                  ['left', t.sidebarLeft],
                  ['right', t.sidebarRight],
                ] as Array<[SidebarPositionChoice, string]>
              ).map(([val, lbl]) => (
                <button
                  key={val}
                  type="button"
                  className={`mx-seg-item ${effectivePrefs.sidebarPosition === val ? 'active' : ''}`}
                  onClick={() => onUpdatePrefs?.((prev) => ({ ...prev, sidebarPosition: val }))}
                >
                  {lbl}
                </button>
              ))}
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.transparentComposer}</span>
              <span className="mx-sheet-row-desc">{t.transparentComposerDesc}</span>
            </div>
            <SheetSwitchControl
              label={t.transparentComposer}
              checked={effectivePrefs.transparentComposer}
              onToggle={() =>
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  transparentComposer: !prev.transparentComposer,
                }))
              }
            />
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.externalEditor}</span>
              <span className="mx-sheet-row-desc">{t.externalEditorDesc}</span>
            </div>
            <div style={{ width: 170 }}>
              <ModexSelect
                compact
                value={effectivePrefs.editor}
                options={[
                  { value: 'auto', label: t.editorAuto },
                  { value: 'code', label: 'VS Code (code)' },
                  { value: 'cursor', label: 'Cursor (cursor)' },
                  { value: 'zed', label: 'Zed (zed)' },
                  { value: 'windsurf', label: 'Windsurf' },
                  { value: 'antigravity', label: 'Antigravity' },
                  { value: 'subl', label: 'Sublime Text (subl)' },
                  { value: 'terminal', label: t.editorTerminal },
                  { value: 'system', label: t.editorSystem },
                ]}
                ariaLabel={t.externalEditor}
                onChange={(val) =>
                  onUpdatePrefs?.((prev) => ({ ...prev, editor: val as EditorChoice }))
                }
              />
            </div>
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.sendOnEnter}</span>
              <span className="mx-sheet-row-desc">{t.sendOnEnterDesc}</span>
            </div>
            <SheetSwitchControl
              label={t.sendOnEnter}
              checked={effectivePrefs.sendOnEnter}
              onToggle={() =>
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  sendOnEnter: !prev.sendOnEnter,
                }))
              }
            />
          </div>
        </div>
      </div>

      <div className="mx-sheet-section">
        <div className="mx-sheet-group-header">{t.chromeSection}</div>
        <div className="mx-sheet-group">
          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.showTopbarUsage}</span>
            </div>
            <SheetSwitchControl
              label={t.showTopbarUsage}
              checked={effectivePrefs.showTopbarUsage}
              onToggle={() =>
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  showTopbarUsage: !prev.showTopbarUsage,
                }))
              }
            />
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.showTopbarPath}</span>
            </div>
            <SheetSwitchControl
              label={t.showTopbarPath}
              checked={effectivePrefs.showTopbarPath}
              onToggle={() =>
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  showTopbarPath: !prev.showTopbarPath,
                }))
              }
            />
          </div>

          <div className="mx-sheet-row">
            <div className="mx-sheet-row-text">
              <span className="mx-sheet-row-title">{t.showComposerHints}</span>
            </div>
            <SheetSwitchControl
              label={t.showComposerHints}
              checked={effectivePrefs.showComposerHints}
              onToggle={() =>
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  showComposerHints: !prev.showComposerHints,
                }))
              }
            />
          </div>
        </div>
      </div>

      {isTauriRuntime() && (
        <div className="mx-sheet-section">
          <div className="mx-sheet-group-header">{t.desktopWindowSection}</div>
          <div className="mx-sheet-group">
            <div className="mx-sheet-row">
              <div className="mx-sheet-row-text">
                <span className="mx-sheet-row-title">{t.closeToTrayLabel}</span>
                <span className="mx-sheet-row-desc">{t.closeToTrayDesc}</span>
              </div>
              <SheetSwitchControl
                label={t.closeToTrayLabel}
                checked={effectivePrefs.closeToTray}
                onToggle={() =>
                  onUpdatePrefs?.((prev) => ({
                    ...prev,
                    closeToTray: !prev.closeToTray,
                  }))
                }
              />
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
