import { FolderPlus } from 'lucide-react';
import { AgentIcon, ModexMark } from './icons/BrandIcons';
import type { Dict } from '../i18n/strings';
import type { AgentInfo, ModelInfo, ProjectItem } from '../lib/types';

interface HomeLaunchViewProps {
  t: Dict;
  agents: AgentInfo[];
  projects: ProjectItem[];
  models: ModelInfo[];
  homeAgent: string;
  homeWorkspace: string;
  homeProjectId: string;
  homeModel: string;
  homeMode: string;
  defaultWorkspace: string;
  onSelectAgent: (id: string) => void;
  onSelectProject: (id: string) => void;
  onChangeWorkspace: (ws: string) => void;
  onSelectModel: (model: string) => void;
  onSelectMode: (mode: string) => void;
  onNewProject: () => void;
}

export function HomeLaunchView({
  t,
  agents,
  projects,
  models,
  homeAgent,
  homeWorkspace,
  homeProjectId,
  homeModel,
  homeMode,
  defaultWorkspace,
  onSelectAgent,
  onSelectProject,
  onChangeWorkspace,
  onSelectModel,
  onSelectMode,
  onNewProject,
}: HomeLaunchViewProps) {
  const selectedAgentInfo = agents.find((a) => a.id === homeAgent);
  const supportsPlan = selectedAgentInfo?.capabilities.includes('plan_mode') ?? false;

  return (
    <div className="mx-home-wrap">
      <div className="mx-home-inner">
        <div className="mx-home-header">
          <ModexMark size={38} />
          <div>
            <h1 className="mx-home-title">{t.homeHeadline}</h1>
            <p className="mx-home-sub">{t.homeSubtitle}</p>
          </div>
        </div>

        <div className="mx-card">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.workspaceLabel}</span>
            <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onNewProject}>
              <FolderPlus size={13} />
              <span>{t.newProject}</span>
            </button>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: 'minmax(180px, 1fr) minmax(220px, 1.4fr)', gap: 8 }}>
            <select
              className="mx-select"
              value={homeProjectId}
              onChange={(e) => onSelectProject(e.target.value)}
              aria-label={t.workspaceLabel}
            >
              <option value="">{t.standaloneWorkspace}</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <input
              type="text"
              className="mx-input mono"
              style={{ fontSize: 12.5 }}
              value={homeWorkspace || defaultWorkspace}
              onChange={(e) => onChangeWorkspace(e.target.value)}
              placeholder={defaultWorkspace || '/path/to/workspace'}
              aria-label={t.projectPath}
            />
          </div>
        </div>

        <div>
          <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)', marginBottom: 8 }}>
            {t.agentLabel}
          </div>
          <div className="mx-agent-grid">
            {agents.map((ag) => {
              const selected = ag.id === homeAgent;
              return (
                <button
                  key={ag.id}
                  type="button"
                  disabled={!ag.ready}
                  className={`mx-agent-card ${selected ? 'selected' : ''}`}
                  onClick={() => onSelectAgent(ag.id)}
                  title={ag.ready ? ag.authSummary || t.ready : ag.reason || t.unavailable}
                >
                  <AgentIcon agent={ag.id} size={22} />
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                      <span style={{ fontWeight: 600, fontSize: 13.5 }}>{ag.label}</span>
                      <span className={`mx-dot ${ag.ready ? 'ok' : 'err'}`} />
                    </div>
                    <div
                      style={{
                        fontSize: 11.5,
                        color: 'var(--mx-subtext)',
                        whiteSpace: 'nowrap',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                      }}
                    >
                      {ag.ready ? ag.authSummary || t.ready : ag.reason || t.unavailable}
                    </div>
                  </div>
                </button>
              );
            })}
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
          {models.length > 0 && (
            <div style={{ flex: '1 1 240px', maxWidth: 340 }}>
              <select
                className="mx-select"
                value={homeModel}
                onChange={(e) => onSelectModel(e.target.value)}
                aria-label={t.modelLabel}
              >
                {models.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.displayName || m.id}
                  </option>
                ))}
              </select>
            </div>
          )}

          {supportsPlan && (
            <div className="mx-seg" role="group" aria-label={t.modeLabel}>
              <button
                type="button"
                className={`mx-seg-item ${homeMode !== 'plan' ? 'active' : ''}`}
                onClick={() => onSelectMode('default')}
              >
                {t.defaultMode}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${homeMode === 'plan' ? 'active-plan' : ''}`}
                onClick={() => onSelectMode('plan')}
              >
                {t.plan}
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
