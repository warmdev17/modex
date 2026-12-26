import { useEffect, useMemo, useRef, useState } from 'react';
import { Loader2, Star } from 'lucide-react';
import { ModelIcon, isOrchestratorModel } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { Skeleton } from './Skeleton';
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
  hasActiveThread?: boolean;
  agentLabel?: string;
  userDefaultModel?: string;
  userDefaultEffort?: string;
  placement?: 'up' | 'down';
  align?: 'left' | 'right';
  compact?: boolean;
  loading?: boolean;
  onSelectModel: (modelId: string) => unknown;
  onSelectEffort: (effort: string) => unknown;
  onSelectModelAndEffort?: (modelId: string, effort: string) => unknown;
  onSelectOption?: (optionId: string, value: string) => void;
  onSetAsDefault?: (modelId: string, effort: string) => void;
  onClearDefault?: () => void;
}

export function ModelEffortPopover({
  t,
  models,
  selectedModel,
  selectedEffort,
  thoughtOptions,
  plannerOption,
  executorOption,
  hasActiveThread,
  agentLabel,
  userDefaultModel,
  userDefaultEffort,
  placement = 'up',
  align = 'left',
  compact = false,
  loading = false,
  onSelectModel,
  onSelectEffort,
  onSelectModelAndEffort,
  onSelectOption,
  onSetAsDefault,
  onClearDefault,
}: ModelEffortPopoverProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [hoveredModelId, setHoveredModelId] = useState('');
  const [roleTab, setRoleTab] = useState<'planner' | 'executor'>('planner');
  const [hoveredFamily, setHoveredFamily] = useState('');
  const [switchingOrch, setSwitchingOrch] = useState(false);
  const [flyoutSide, setFlyoutSide] = useState<'right' | 'left'>('right');
  const [inlineSubmenu, setInlineSubmenu] = useState(false);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const mountedRef = useRef(true);
  const switchSeqRef = useRef(0);
  const latestModelsRef = useRef(models);
  const latestSelectedModelRef = useRef(selectedModel);
  latestModelsRef.current = models;
  latestSelectedModelRef.current = selectedModel;

  const threadMode = hasActiveThread ?? Boolean(plannerOption || executorOption);
  const hasOrchRoles = Boolean((plannerOption && plannerOption.options.length > 0) || (executorOption && executorOption.options.length > 0));
  const mayShowOrchCol3 = useMemo(
    () =>
      threadMode &&
      Boolean(onSelectOption) &&
      (models.some((m) => isOrchestratorModel(m.id, m.displayName)) || hasOrchRoles),
    [hasOrchRoles, models, onSelectOption, threadMode],
  );

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (hasOrchRoles) {
      setSwitchingOrch(false);
    }
  }, [hasOrchRoles]);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setHoveredModelId(latestSelectedModelRef.current || latestModelsRef.current[0]?.id || '');
    setRoleTab('planner');
    setSwitchingOrch(false);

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
      switchSeqRef.current += 1;
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const updatePlacement = () => {
      if (typeof window === 'undefined') return;
      const vw = window.innerWidth || 1280;
      const pad = 12;
      const col1W = 276;
      const neededSub = mayShowOrchCol3 ? 274 + 162 : 234;
      const rect = rootRef.current?.getBoundingClientRect();
      if (!rect || rect.width === 0) {
        setInlineSubmenu(vw > 0 && vw < 680);
        setFlyoutSide('right');
        return;
      }
      const col1Left = align === 'right' ? rect.right - col1W : rect.left;
      const col1Right = col1Left + col1W;
      const rightSpace = vw - pad - col1Right;
      const leftSpace = col1Left - pad;

      if (vw < 680) {
        setInlineSubmenu(true);
        setFlyoutSide('right');
      } else if (rightSpace >= neededSub) {
        setInlineSubmenu(false);
        setFlyoutSide('right');
      } else if (leftSpace >= neededSub) {
        setInlineSubmenu(false);
        setFlyoutSide('left');
      } else {
        setInlineSubmenu(true);
        setFlyoutSide('right');
      }
    };

    updatePlacement();
    window.addEventListener('resize', updatePlacement);
    return () => window.removeEventListener('resize', updatePlacement);
  }, [align, mayShowOrchCol3, open]);

  const activeModelObj = models.find((m) => m.id === selectedModel);
  const activeIsOrch = isOrchestratorModel(selectedModel, activeModelObj?.displayName);
  const activeEfforts = activeIsOrch
    ? []
    : thoughtOptions.length > 0
      ? thoughtOptions
      : (activeModelObj?.supportedEfforts ?? []);
  const effectiveEffort = selectedEffort || (thoughtOptions.length > 0 ? '' : (activeModelObj?.defaultEffort ?? ''));

  const filteredModels = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return models;
    return models.filter((m) => m.displayName.toLowerCase().includes(q) || m.id.toLowerCase().includes(q));
  }, [models, query]);

  const hoveredModel = models.find((m) => m.id === hoveredModelId) ?? activeModelObj ?? models[0];
  const hoveredIsOrch = hoveredModel ? isOrchestratorModel(hoveredModel.id, hoveredModel.displayName) : false;

  const effortsForModel = (m: ModelInfo | undefined): EffortOption[] => {
    if (!m || isOrchestratorModel(m.id, m.displayName)) return [];
    if (m.supportedEfforts && m.supportedEfforts.length > 0) return m.supportedEfforts;
    return thoughtOptions;
  };

  const hoveredEfforts = effortsForModel(hoveredModel);
  const hoveredHasEffortDesc = hoveredEfforts.some((e) => Boolean(e.description));

  const activeRoleOption = roleTab === 'planner' ? plannerOption : executorOption;
  const activeRoleOptionId = roleTab === 'planner' ? 'orchestrator_planner' : 'orchestrator_executor';
  const activeRoleGroups = useMemo(() => groupOrchestratorRoleChoices(activeRoleOption), [activeRoleOption]);

  const activeFamilyForRole = useMemo(() => {
    if (!activeRoleOption?.currentValue) return activeRoleGroups[0]?.family ?? '';
    for (const grp of activeRoleGroups) {
      if (grp.choices.some((c) => c.value === activeRoleOption.currentValue)) return grp.family;
    }
    return activeRoleGroups[0]?.family ?? '';
  }, [activeRoleGroups, activeRoleOption]);

  useEffect(() => {
    if (!hoveredIsOrch) return;
    setHoveredFamily((cur) => {
      if (cur && activeRoleGroups.some((g) => g.family === cur)) return cur;
      return activeFamilyForRole;
    });
  }, [activeFamilyForRole, activeRoleGroups, hoveredIsOrch, roleTab]);

  const hoveredGroup = activeRoleGroups.find((g) => g.family === hoveredFamily) ?? activeRoleGroups[0];
  const showOrchSubmenu = Boolean(hoveredModel && hoveredIsOrch && threadMode && onSelectOption);
  const showEffortSubmenu = Boolean(hoveredModel && !hoveredIsOrch && hoveredEfforts.length > 0);

  const triggerModelName = activeModelObj?.displayName || selectedModel || t.modelLabel;
  const triggerSuffix =
    !activeIsOrch && activeEfforts.length > 0 && effectiveEffort
      ? ` · ${formatEffortLabel(effectiveEffort)}`
      : '';

  if (models.length === 0 && activeEfforts.length === 0 && !hasOrchRoles) {
    if (loading && !selectedModel) {
      return <Skeleton width={148} height={28} radius={999} />;
    }
    return selectedModel ? (
      <span className="mx-pill mono" style={{ height: compact ? 28 : 34, fontSize: 11.5 }}>
        <ModelIcon modelId={selectedModel} label={triggerModelName} size={14} />
        <span>{triggerModelName}</span>
      </span>
    ) : null;
  }

  const pickModelAndEffort = (modelId: string, effortVal: string) => {
    if (modelId === selectedModel) {
      onSelectEffort(effortVal);
    } else if (onSelectModelAndEffort) {
      onSelectModelAndEffort(modelId, effortVal);
    } else {
      onSelectModel(modelId);
      onSelectEffort(effortVal);
    }
    setOpen(false);
  };

  const renderEffortsColumn = () => {
    if (!hoveredModel || hoveredEfforts.length === 0) return null;
    const activeValForModel = hoveredModel.id === selectedModel ? effectiveEffort : (hoveredModel.defaultEffort ?? '');
    return (
      <div
        className="mx-cascade-col"
        style={inlineSubmenu ? undefined : { width: hoveredHasEffortDesc ? 228 : 196 }}
        role="menu"
        aria-label={t.effortLabel}
      >
        <div className="mx-popover-section">
          {thoughtOptions.length > 0 && hoveredModel.id === selectedModel ? t.thinkingLabel : t.effortLabel}
        </div>
        <div className="mx-cascade-list">
          {hoveredEfforts.map((eff) => {
            const active = hoveredModel.id === selectedModel && eff.value === effectiveEffort;
            const isDefaultOnly = hoveredModel.id !== selectedModel && eff.value === activeValForModel;
            return (
              <button
                key={eff.value}
                type="button"
                role="menuitemradio"
                aria-checked={active}
                className={`mx-cascade-row ${active ? 'active' : ''}`}
                onClick={() => pickModelAndEffort(hoveredModel.id, eff.value)}
              >
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <span style={{ fontSize: 12.5, fontWeight: active ? 600 : 500 }}>{eff.label}</span>
                    {isDefaultOnly && (
                      <span
                        className="mono"
                        style={{
                          fontSize: 10,
                          padding: '1px 6px',
                          borderRadius: 'var(--mx-r-pill)',
                          background: 'var(--mx-mantle)',
                          border: '1px solid var(--mx-hairline)',
                          color: 'var(--mx-subtext)',
                        }}
                      >
                        default
                      </span>
                    )}
                  </div>
                  {eff.description && <div className="mx-popover-desc">{eff.description}</div>}
                </div>
                {active && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
              </button>
            );
          })}
        </div>
      </div>
    );
  };

  const renderOrchRolesColumn = () => {
    if (!showOrchSubmenu) return null;
    const isOrchCurrentlySelected = activeIsOrch;
    return (
      <div className="mx-cascade-sub3">
        <div
          className="mx-cascade-col"
          style={inlineSubmenu ? undefined : { width: 268 }}
          role="menu"
          aria-label="Orchestrator roles"
        >
          <div className="mx-role-tabs" role="tablist" aria-label="Orchestrator roles">
            <button
              type="button"
              role="tab"
              aria-selected={roleTab === 'planner'}
              className={`mx-role-tab ${roleTab === 'planner' ? 'active' : ''}`}
              onClick={() => {
                setRoleTab('planner');
                setHoveredFamily('');
              }}
            >
              <span>{t.plannerLabel}</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={roleTab === 'executor'}
              className={`mx-role-tab ${roleTab === 'executor' ? 'active' : ''}`}
              onClick={() => {
                setRoleTab('executor');
                setHoveredFamily('');
              }}
            >
              <span>{t.executorLabel}</span>
            </button>
          </div>

          {!hasOrchRoles || activeRoleGroups.length === 0 ? (
            switchingOrch || isOrchCurrentlySelected ? (
              <div className="mx-skeleton-card" aria-busy="true" style={{ padding: '8px 6px', display: 'flex', flexDirection: 'column', gap: 8 }}>
                <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', display: 'flex', alignItems: 'center', gap: 6 }}>
                  <Loader2 size={12} className="mx-spin" />
                  <span>{t.loadingRoles}</span>
                </div>
                {[78, 66, 72].map((w, i) => (
                  <div key={i} style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <Skeleton circle width={15} height={15} />
                    <Skeleton width={`${w}%`} height={12} />
                  </div>
                ))}
              </div>
            ) : (
              <div style={{ padding: '10px 8px', fontSize: 12, color: 'var(--mx-subtext)' }}>
                Select Orchestrator to edit {t.plannerLabel} &amp; {t.executorLabel}
              </div>
            )
          ) : (
            <div className="mx-cascade-list">
              {activeRoleGroups.map((grp) => {
                const isSelectedFamily = grp.family === activeFamilyForRole;
                const activeChoice = grp.choices.find((c) => c.value === activeRoleOption?.currentValue);
                const hasMultiple = grp.choices.length > 1;
                const isHovered = grp.family === hoveredGroup?.family;
                return (
                  <button
                    key={grp.family}
                    type="button"
                    role="menuitem"
                    className={`mx-cascade-row ${isSelectedFamily ? 'active' : isHovered ? 'hovered' : ''}`}
                    onMouseEnter={() => setHoveredFamily(grp.family)}
                    onFocus={() => setHoveredFamily(grp.family)}
                    onClick={() => {
                      setHoveredFamily(grp.family);
                      if (!hasMultiple && grp.choices[0]) {
                        onSelectOption?.(activeRoleOptionId, grp.choices[0].value);
                      }
                    }}
                  >
                    <span className="mx-cascade-row-main">
                      <ModelIcon modelId={grp.family} label={grp.family} size={15} />
                      <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 12.5, fontWeight: isSelectedFamily ? 600 : 500 }}>
                        {grp.family}
                      </span>
                    </span>
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, flexShrink: 0 }}>
                      {isSelectedFamily && activeChoice?.effortLabel && (
                        <span style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{activeChoice.effortLabel}</span>
                      )}
                      {isSelectedFamily && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
                      {hasMultiple && <ChatGlyph name="chevronRight" size={13} style={{ opacity: 0.65 }} />}
                    </span>
                  </button>
                );
              })}
            </div>
          )}

          {inlineSubmenu && hasOrchRoles && hoveredGroup && hoveredGroup.choices.length > 1 && (
            <div className="mx-cascade-inline-sub">
              <div className="mx-popover-section">{hoveredGroup.family}</div>
              {hoveredGroup.choices.map((ch) => {
                const active = activeRoleOption?.currentValue === ch.value;
                return (
                  <button
                    key={ch.value}
                    type="button"
                    className={`mx-cascade-row ${active ? 'active' : ''}`}
                    onClick={() => onSelectOption?.(activeRoleOptionId, ch.value)}
                  >
                    <span style={{ fontSize: 12.5, fontWeight: active ? 600 : 500 }}>{ch.effortLabel || 'Default'}</span>
                    {active && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {!inlineSubmenu && hasOrchRoles && hoveredGroup && hoveredGroup.choices.length > 1 && (
          <div className={`mx-cascade-sub ${flyoutSide}`}>
            <div className="mx-cascade-col" style={{ width: 156 }} role="menu" aria-label={hoveredGroup.family}>
              <div className="mx-popover-section">{t.effortLabel}</div>
              <div className="mx-cascade-list">
                {hoveredGroup.choices.map((ch) => {
                  const active = activeRoleOption?.currentValue === ch.value;
                  return (
                    <button
                      key={ch.value}
                      type="button"
                      role="menuitemradio"
                      aria-checked={active}
                      className={`mx-cascade-row ${active ? 'active' : ''}`}
                      onClick={() => onSelectOption?.(activeRoleOptionId, ch.value)}
                    >
                      <span style={{ fontSize: 12.5, fontWeight: active ? 600 : 500 }}>{ch.effortLabel || 'Default'}</span>
                      {active && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
                    </button>
                  );
                })}
              </div>
            </div>
          </div>
        )}
      </div>
    );
  };

  return (
    <div ref={rootRef} className="mx-control-wrap" style={{ maxWidth: compact ? 300 : 380 }}>
      <button
        type="button"
        className={`mx-select-trigger ${compact ? 'compact' : ''} ${open ? 'open' : ''}`}
        aria-label={`${t.modelLabel} & ${t.effortLabel}`}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <span className="mx-select-label">
          <ModelIcon modelId={selectedModel} label={triggerModelName} size={15} />
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {triggerModelName}
            {triggerSuffix && <span style={{ color: 'var(--mx-subtext)', fontWeight: 400 }}>{triggerSuffix}</span>}
          </span>
        </span>
        <ChatGlyph name="chevronDown" size={13} style={{ opacity: 0.75 }} />
      </button>

      {open && (
        <div className={`mx-cascade-anchor ${placement} ${align} ${inlineSubmenu ? 'inline' : ''}`}>
          <div className="mx-cascade-col" style={{ width: 276 }} role="menu" aria-label={t.modelLabel}>
            {models.length > 0 && (
              <>
                <div className="mx-popover-section">{t.modelLabel}</div>
                {models.length > 8 && (
                  <input
                    type="text"
                    className="mx-input"
                    style={{ height: 30, fontSize: 12, marginBottom: 2 }}
                    placeholder={t.filterModelsPlaceholder}
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                  />
                )}
                <div className="mx-cascade-list">
                  {filteredModels.map((m) => {
                    const active = m.id === selectedModel;
                    const rowIsOrch = isOrchestratorModel(m.id, m.displayName);
                    const rowEffs = effortsForModel(m);
                    const hasSub = rowIsOrch ? threadMode && Boolean(onSelectOption) : rowEffs.length > 0;
                    const isHovered = m.id === hoveredModel?.id;
                    const activeRowEff = active && !rowIsOrch && rowEffs.length > 0 && effectiveEffort ? formatEffortLabel(effectiveEffort) : '';

                    return (
                      <button
                        key={m.id}
                        type="button"
                        role="menuitemradio"
                        aria-checked={active}
                        data-model-id={m.id}
                        className={`mx-cascade-row ${active ? 'active' : isHovered ? 'hovered' : ''}`}
                        onMouseEnter={() => setHoveredModelId(m.id)}
                        onFocus={() => setHoveredModelId(m.id)}
                        onClick={() => {
                          if (rowIsOrch && threadMode && onSelectOption) {
                            setHoveredModelId(m.id);
                            if (m.id !== selectedModel) {
                              const seq = ++switchSeqRef.current;
                              setSwitchingOrch(true);
                              void Promise.resolve()
                                .then(() => onSelectModel(m.id))
                                .catch(() => undefined)
                                .finally(() => {
                                  if (mountedRef.current && switchSeqRef.current === seq) {
                                    setSwitchingOrch(false);
                                  }
                                });
                            }
                            return;
                          }
                          onSelectModel(m.id);
                          setOpen(false);
                        }}
                      >
                        <span className="mx-cascade-row-main">
                          <ModelIcon modelId={m.id} label={m.displayName || m.id} size={16} />
                          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 12.5, fontWeight: active ? 600 : 500 }}>
                            {m.displayName || m.id}
                          </span>
                          {userDefaultModel && m.id === userDefaultModel ? (
                            <span
                              className="mono"
                              style={{
                                display: 'inline-flex',
                                alignItems: 'center',
                                gap: 3,
                                fontSize: 10,
                                padding: '1px 6px',
                                borderRadius: 'var(--mx-r-pill)',
                                background: 'color-mix(in srgb, var(--mx-accent) 16%, transparent)',
                                border: '1px solid color-mix(in srgb, var(--mx-accent) 45%, transparent)',
                                color: 'var(--mx-accent)',
                                flexShrink: 0,
                              }}
                            >
                              <Star size={9} fill="currentColor" />
                              {t.savedDefaultTag}
                            </span>
                          ) : m.isDefault && !userDefaultModel ? (
                            <span
                              className="mono"
                              style={{
                                fontSize: 10,
                                padding: '1px 6px',
                                borderRadius: 'var(--mx-r-pill)',
                                background: 'var(--mx-mantle)',
                                border: '1px solid var(--mx-hairline)',
                                color: 'var(--mx-subtext)',
                                flexShrink: 0,
                              }}
                            >
                              default
                            </span>
                          ) : null}
                        </span>
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, flexShrink: 0 }}>
                          {activeRowEff && (
                            <span style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{activeRowEff}</span>
                          )}
                          {active && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
                          {hasSub && <ChatGlyph name="chevronRight" size={13} style={{ opacity: 0.65 }} />}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </>
            )}

            {models.length === 0 && activeEfforts.length > 0 && renderEffortsColumn()}

            {selectedModel && onSetAsDefault && (() => {
              const matchesUserDefault =
                selectedModel === userDefaultModel &&
                (activeEfforts.length === 0 || effectiveEffort === (userDefaultEffort ?? ''));
              return (
                <div
                  style={{
                    borderTop: '1px solid var(--mx-hairline)',
                    paddingTop: 6,
                    marginTop: 4,
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 6,
                  }}
                >
                  {matchesUserDefault ? (
                    <>
                      <span
                        style={{
                          display: 'inline-flex',
                          alignItems: 'center',
                          gap: 5,
                          fontSize: 11.5,
                          color: 'var(--mx-accent)',
                          padding: '2px 6px',
                          minWidth: 0,
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                      >
                        <Star size={11} fill="currentColor" style={{ flexShrink: 0 }} />
                        <span>{t.isDefaultForAgent.replace('{agent}', agentLabel || 'agent')}</span>
                      </span>
                      {onClearDefault && (
                        <button
                          type="button"
                          className="mx-btn mx-btn-sm mx-btn-outlined"
                          style={{ height: 24, padding: '0 8px', fontSize: 11, flexShrink: 0 }}
                          onClick={() => onClearDefault()}
                        >
                          {t.clearDefault}
                        </button>
                      )}
                    </>
                  ) : (
                    <button
                      type="button"
                      className="mx-cascade-row"
                      style={{ width: '100%', justifyContent: 'center', gap: 6, color: 'var(--mx-accent)', fontSize: 12 }}
                      onClick={() => onSetAsDefault(selectedModel, effectiveEffort)}
                    >
                      <Star size={12} />
                      <span>{t.setAsDefault}</span>
                    </button>
                  )}
                </div>
              );
            })()}

            {inlineSubmenu && models.length > 0 && (
              <div className="mx-cascade-inline-sub">
                {showOrchSubmenu ? renderOrchRolesColumn() : showEffortSubmenu ? renderEffortsColumn() : null}
              </div>
            )}
          </div>

          {!inlineSubmenu && models.length > 0 && (showOrchSubmenu || showEffortSubmenu) && (
            <div className={`mx-cascade-sub ${flyoutSide}`}>
              {showOrchSubmenu ? renderOrchRolesColumn() : renderEffortsColumn()}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
