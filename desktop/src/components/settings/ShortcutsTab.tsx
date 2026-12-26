import { RotateCcw } from 'lucide-react';
import { ChatGlyph } from '../icons/ChatGlyph';
import type { Dict } from '../../i18n/strings';
import {
  DEFAULT_DESKTOP_KEYBINDINGS,
  VISIBLE_DESKTOP_KEYBINDING_KEYS,
  type DesktopKeybindingAction,
  formatKeySpecLabel,
} from '../../lib/keybindings';
import type { DesktopKeybindings } from '../../lib/types';

interface ShortcutsTabProps {
  t: Dict;
  keybindings: DesktopKeybindings;
  capturingAction: DesktopKeybindingAction | null;
  shortcutLabel: (action: DesktopKeybindingAction) => string;
  onToggleCapture: (action: DesktopKeybindingAction) => void;
  onResetAction: (action: DesktopKeybindingAction) => void;
  onResetAll: () => void;
}

export function ShortcutsTab({
  t,
  keybindings,
  capturingAction,
  shortcutLabel,
  onToggleCapture,
  onResetAction,
  onResetAll,
}: ShortcutsTabProps) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
        <span style={{ fontSize: 12.5, color: 'var(--mx-subtext)', flex: '1 1 260px', minWidth: 0 }}>{t.shortcutsSubtitle}</span>
        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-outlined"
          style={{ flexShrink: 0 }}
          onClick={onResetAll}
        >
          <ChatGlyph name="undo" size={12} />
          <span>{t.resetAllShortcuts}</span>
        </button>
      </div>

      <div className="mx-sheet-group">
        {VISIBLE_DESKTOP_KEYBINDING_KEYS.map((action) => {
          const curSpec = keybindings[action] || DEFAULT_DESKTOP_KEYBINDINGS[action];
          const defSpec = DEFAULT_DESKTOP_KEYBINDINGS[action];
          const isCapturing = capturingAction === action;
          const modified = curSpec !== defSpec;
          const label = shortcutLabel(action);
          return (
            <div key={action} className="mx-sheet-row">
              <div className="mx-sheet-row-text">
                <span className="mx-sheet-row-title">{label}</span>
                <span className="mx-sheet-row-desc mono">{curSpec}</span>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                {modified && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 28, height: 28 }}
                    title={`${t.resetShortcut} ${label}`}
                    aria-label={`${t.resetShortcut} ${label}`}
                    onClick={() => onResetAction(action)}
                  >
                    <RotateCcw size={13} />
                  </button>
                )}
                <button
                  type="button"
                  className={`mx-kbd-btn ${isCapturing ? 'capturing' : ''}`}
                  aria-label={`${label}: ${isCapturing ? t.pressShortcutPrompt : formatKeySpecLabel(curSpec)}`}
                  onClick={() => onToggleCapture(action)}
                >
                  {isCapturing ? t.pressShortcutPrompt : formatKeySpecLabel(curSpec)}
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
