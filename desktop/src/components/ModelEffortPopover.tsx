import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Cpu } from 'lucide-react';
import type { Dict } from '../i18n/strings';
import { formatEffortLabel, groupOrchestratorRoleChoices } from '../lib/parsers';
import type { EffortOption, ModelInfo, SessionOption } from '../lib/types';

interface ModelEffortPopoverProps {
  t: Dict;
  models: ModelInfo[];
  selectedModel: string;
  selectedEffort: string;
  thoughtOptions: EffortOption[];
  plannerOption?: SessionOption | null;
  executorOption?: SessionOption | null;
  placement?: 'up' | 'down';
  align?: 'left' | 'right';
  compact?: boolean;
  onSelectModel: (modelId: string) => void;
  onSelectEffort: (effort: string) => void;
  onSelectOption?: (optionId: string, value: string) => void;
}

function RoleSection({
  title,
  option,
  onPick,
}: {
  title: string;
  option: SessionOption;
  onPick: (val: string) => void;
}) {
  const groups = useMemo(() => groupOrchestratorRoleChoices(option), [option]);
  if (groups.length === 0) return null;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '0 4px' }}>
        <span className="mx-popover-section" style={{ padding: 0 }}>
          {title}
        </span>
        {option.currentValue && (
          <span style={{ fontSize: 11, color: 'var(--mx-accent)', fontWeight: 500 }}>{option.currentValue}</span>
        )}
      </div>
      {groups.map((grp) => (
        <div key={grp.family} className="mx-role-group">
          <div className="mx-role-family-row">
            <span style={{ fontSize: 12, fontWeight: 500 }}>{grp.family}</span>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
              {grp.choices.map((ch) => {
                const active = option.currentValue === ch.value;
                const chipLabel = ch.effortLabel || 'Default';
                return (
                  <button
                    key={ch.value}
                    type="button"
                    className={`mx-effort-pill ${active ? 'active' : ''}`}
                    style={{ height: 22, padding: '0 7px', fontSize: 11 }}
                    onClick={() => onPick(ch.value)}
                  >
                    {chipLabel}
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      ))}
    </div>
  );
}

export function ModelEffortPopover({
  t,
  models,
  selectedModel,
  selectedEffort,
  thoughtOptions,
  plannerOption,
  executorOption,
  placement = 'up',
  align = 'left',
  compact = false,
  onSelectModel,
  onSelectEffort,
  onSelectOption,
}: ModelEffortPopoverProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const rootRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    const onMouseDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  const activeModelObj = models.find((m) => m.id === selectedModel);
  const efforts = thoughtOptions.length > 0 ? thoughtOptions : (activeModelObj?.supportedEfforts ?? []);
  const effectiveEffort = selectedEffort || (thoughtOptions.length > 0 ? '' : (activeModelObj?.defaultEffort ?? ''));
  const effortObj = efforts.find((e) => e.value === effectiveEffort);
  const hasOrchRoles = Boolean((plannerOption && plannerOption.options.length > 0) || (executorOption && executorOption.options.length > 0));

  const filteredModels = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return models;
    return models.filter((m) => m.displayName.toLowerCase().includes(q) || m.id.toLowerCase().includes(q));
  }, [models, query]);

  const triggerModelName = activeModelObj?.displayName || selectedModel || t.modelLabel;
  const triggerSuffix =
    efforts.length > 0 && effectiveEffort
      ? ` · ${formatEffortLabel(effectiveEffort)}`
      : hasOrchRoles
        ? ' · Roles'
        : '';

  if (models.length === 0 && efforts.length === 0 && !hasOrchRoles) {
    return selectedModel ? (
      <span className="mx-pill mono" style={{ height: compact ? 28 : 34, fontSize: 11.5 }}>
        {selectedModel}
      </span>
    ) : null;
  }

  return (
    <div ref={rootRef} className="mx-control-wrap" style={{ maxWidth: compact ? 290 : 380 }}>
      <button
        type="button"
        className={`mx-select-trigger ${compact ? 'compact' : ''} ${open ? 'open' : ''}`}
        aria-label={`${t.modelLabel} & ${t.effortLabel}`}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <span className="mx-select-label">
          <Cpu size={13} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {triggerModelName}
            {triggerSuffix && <span style={{ color: 'var(--mx-subtext)', fontWeight: 400 }}>{triggerSuffix}</span>}
          </span>
        </span>
        <ChevronDown size={13} style={{ flexShrink: 0, opacity: 0.75 }} />
      </button>

      {open && (
        <div
          className={`mx-popover ${placement} ${align}`}
          style={{ width: hasOrchRoles ? 372 : 332, padding: 8, gap: 6 }}
        >
          {models.length > 0 && (
            <>
              <div className="mx-popover-section">{t.modelLabel}</div>
              {models.length > 8 && (
                <input
                  type="text"
                  className="mx-input"
                  style={{ height: 30, fontSize: 12, marginBottom: 2 }}
                  placeholder="Filter models…"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
              )}
              <div
                style={{
                  maxHeight: hasOrchRoles ? 184 : 248,
                  overflowY: 'auto',
                  flexShrink: 0,
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 2,
                }}
              >
                {filteredModels.map((m) => {
                  const active = m.id === selectedModel;
                  return (
                    <button
                      key={m.id}
                      type="button"
                      title={m.id}
                      className={`mx-popover-item ${active ? 'active' : ''}`}
                      style={{ flexShrink: 0 }}
                      onClick={() => {
                        onSelectModel(m.id);
                        const nextHasEfforts = thoughtOptions.length > 0 || (m.supportedEfforts?.length ?? 0) > 0;
                        if (!hasOrchRoles && !nextHasEfforts) {
                          setOpen(false);
                        }
                      }}
                    >
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                          <span style={{ fontSize: 12.5, fontWeight: active ? 600 : 500 }}>{m.displayName || m.id}</span>
                          {m.isDefault && (
                            <span
                              className="mono"
                              style={{
                                fontSize: 10,
                                padding: '1px 5px',
                                borderRadius: 6,
                                background: 'var(--mx-mantle)',
                                border: '1px solid var(--mx-hairline)',
                                color: 'var(--mx-subtext)',
                              }}
                            >
                              default
                            </span>
                          )}
                        </div>
                      </div>
                      {active && <Check size={14} style={{ color: 'var(--mx-accent)', flexShrink: 0, marginTop: 2 }} />}
                    </button>
                  );
                })}
              </div>
            </>
          )}

          {efforts.length > 0 && (
            <>
              {models.length > 0 && <div className="mx-popover-divider" />}
              <div className="mx-popover-section">
                {thoughtOptions.length > 0 ? t.thinkingLabel : t.effortLabel}
              </div>
              <div className="mx-effort-pills">
                {efforts.map((eff) => {
                  const active = eff.value === effectiveEffort;
                  return (
                    <button
                      key={eff.value}
                      type="button"
                      className={`mx-effort-pill ${active ? 'active' : ''}`}
                      onClick={() => onSelectEffort(eff.value)}
                      title={eff.description || eff.label}
                    >
                      {eff.label}
                    </button>
                  );
                })}
              </div>
              {effortObj?.description && (
                <div className="mx-popover-desc" style={{ padding: '0 6px 2px' }}>
                  {effortObj.description}
                </div>
              )}
            </>
          )}

          {hasOrchRoles && onSelectOption && (
            <>
              {(models.length > 0 || efforts.length > 0) && <div className="mx-popover-divider" />}
              {plannerOption && (
                <RoleSection
                  title={t.plannerLabel}
                  option={plannerOption}
                  onPick={(val) => onSelectOption('orchestrator_planner', val)}
                />
              )}
              {executorOption && (
                <RoleSection
                  title={t.executorLabel}
                  option={executorOption}
                  onPick={(val) => onSelectOption('orchestrator_executor', val)}
                />
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
