import { useEffect, useRef, useState } from 'react';
import { Play, Workflow, X } from 'lucide-react';
import { ModexSelect, type ModexSelectOption } from './ModexSelect';
import type { Dict } from '../i18n/strings';
import {
  ORCHESTRATOR_PRESETS,
  type OrchestratorPreset,
  type OrchestratorPresetId,
} from '../lib/orchestratorPresets';
import type { ProjectItem } from '../lib/types';

interface NewOrchestratorModalProps {
  t: Dict;
  open: boolean;
  projects: ProjectItem[];
  defaultWorkspace: string;
  busy?: boolean;
  onClose: () => void;
  onStart: (opts: {
    goal: string;
    workspace: string;
    projectId?: string;
    skipPlanner?: boolean;
    skipDeployer?: boolean;
  }) => Promise<unknown>;
}

export function NewOrchestratorModal({
  t,
  open,
  projects,
  defaultWorkspace,
  busy = false,
  onClose,
  onStart,
}: NewOrchestratorModalProps) {
  const [goal, setGoal] = useState('');
  const [workspace, setWorkspace] = useState(defaultWorkspace);
  const [projectId, setProjectId] = useState('');
  const [skipPlanner, setSkipPlanner] = useState(false);
  const [skipDeployer, setSkipDeployer] = useState(false);
  const [activePresetId, setActivePresetId] = useState<OrchestratorPresetId | null>(null);
  const wasOpenRef = useRef(false);

  useEffect(() => {
    const opening = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!opening) return;
    setGoal('');
    setWorkspace(defaultWorkspace);
    const matched = projects.find((p) => p.root === defaultWorkspace || p.roots.includes(defaultWorkspace));
    setProjectId(matched?.id ?? '');
    setSkipPlanner(false);
    setSkipDeployer(false);
    setActivePresetId(null);
  }, [defaultWorkspace, open, projects]);

  const applyPreset = (preset: OrchestratorPreset) => {
    setActivePresetId(preset.id);
    setGoal(t[preset.goalKey]);
    setSkipPlanner(preset.skipPlanner);
    setSkipDeployer(preset.skipDeployer);
  };

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [busy, onClose, open]);

  if (!open) return null;

  const workspaceOpts: ModexSelectOption[] = [];
  if (defaultWorkspace) {
    workspaceOpts.push({
      value: `ws:${defaultWorkspace}`,
      label: t.workspaceLabel,
      description: defaultWorkspace,
    });
  }
  for (const p of projects) {
    if (!p.root) continue;
    workspaceOpts.push({
      value: `proj:${p.id}`,
      label: p.name || p.root,
      description: p.root,
    });
  }
  const currentSelectVal = projectId ? `proj:${projectId}` : `ws:${workspace}`;

  const submit = async () => {
    if (!goal.trim() || !workspace.trim() || busy) return;
    const res = await onStart({
      goal: goal.trim(),
      workspace: workspace.trim(),
      projectId: projectId || undefined,
      skipPlanner,
      skipDeployer,
    });
    if (res) onClose();
  };

  return (
    <div className="mx-modal-backdrop" onMouseDown={() => !busy && onClose()} role="dialog" aria-modal="true" aria-label={t.startOrchRun}>
      <div className="mx-modal-card compact" onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head">
          <h3 className="mx-modal-title" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <Workflow size={16} style={{ color: 'var(--mx-accent)' }} />
            <span>{t.startOrchRun}</span>
          </h3>
          <button type="button" className="mx-btn mx-btn-icon" onClick={onClose} disabled={busy} aria-label={t.close}>
            <X size={16} />
          </button>
        </div>

        <div className="mx-modal-body">
          {workspaceOpts.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 5, fontSize: 12.5 }}>
              <span style={{ color: 'var(--mx-subtext)', fontWeight: 500 }}>{t.workspaceLabel}</span>
              <ModexSelect
                className="mx-select-full"
                placement="down"
                disabled={busy}
                value={currentSelectVal}
                options={workspaceOpts}
                ariaLabel={t.workspaceLabel}
                onChange={(val) => {
                  if (val.startsWith('proj:')) {
                    const pid = val.slice(5);
                    const proj = projects.find((p) => p.id === pid);
                    setProjectId(pid);
                    if (proj?.root) setWorkspace(proj.root);
                  } else if (val.startsWith('ws:')) {
                    setProjectId('');
                    setWorkspace(val.slice(3));
                  }
                }}
              />
            </div>
          )}

          <div className="mx-orch-presets" role="group" aria-label={t.orchPresetsLabel}>
            {ORCHESTRATOR_PRESETS.map((preset) => {
              const active = activePresetId === preset.id;
              return (
                <button
                  key={preset.id}
                  type="button"
                  className={`mx-orch-preset-chip ${active ? 'active' : ''}`}
                  aria-pressed={active}
                  disabled={busy}
                  onClick={() => applyPreset(preset)}
                >
                  {t[preset.labelKey]}
                </button>
              );
            })}
          </div>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 5, fontSize: 12.5 }}>
            <span style={{ color: 'var(--mx-subtext)', fontWeight: 500 }}>{t.orchGoalLabel}</span>
            <textarea
              rows={4}
              className="mx-input"
              style={{ height: 'auto', padding: '8px 10px', resize: 'vertical', lineHeight: 1.45 }}
              placeholder={t.orchGoalPlaceholder}
              value={goal}
              autoFocus
              onChange={(e) => {
                setGoal(e.target.value);
                setActivePresetId(null);
              }}
            />
          </label>

          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14 }}>
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 12.5, cursor: 'pointer' }}>
              <input
                type="checkbox"
                className="mx-checkbox"
                checked={skipPlanner}
                disabled={busy}
                onChange={(e) => {
                  setSkipPlanner(e.target.checked);
                  setActivePresetId(null);
                }}
              />
              <span>{t.orchSkipPlanner}</span>
            </label>
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 12.5, cursor: 'pointer' }}>
              <input
                type="checkbox"
                className="mx-checkbox"
                checked={skipDeployer}
                disabled={busy}
                onChange={(e) => {
                  setSkipDeployer(e.target.checked);
                  setActivePresetId(null);
                }}
              />
              <span>{t.orchSkipDeployer}</span>
            </label>
          </div>
        </div>

        <div className="mx-modal-foot">
          <button type="button" className="mx-btn mx-btn-outlined" onClick={onClose} disabled={busy}>
            {t.cancel}
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-primary"
            disabled={busy || !goal.trim() || !workspace.trim()}
            onClick={() => void submit()}
          >
            <Play size={13} />
            <span>{t.startOrchRun}</span>
          </button>
        </div>
      </div>
    </div>
  );
}
