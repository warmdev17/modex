import { FolderOpen, RefreshCw, Shield, Star } from 'lucide-react';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { pickNativeDirectory } from '../lib/tauriNative';
import { AgentIcon, ModexMark } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { ModexSelect } from './ModexSelect';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { PERMISSION_MODE_CHOICES } from '../lib/parsers';
import type { AgentInfo, ProjectItem } from '../lib/types';

interface HomeLaunchViewProps {
  t: Dict;
  agents: AgentInfo[];
  projects: ProjectItem[];
  loading?: boolean;
  connected?: boolean;
  homeAgent: string;
  homeWorkspace: string;
  homeProjectId: string;
  homePermissionMode: string;
  defaultWorkspace: string;
  onSelectAgent: (id: string) => void;
  onSelectProject: (id: string) => void;
  onChangeWorkspace: (ws: string) => void;
  onSelectPermissionMode: (permMode: string) => void;
  onNewProject: () => void;
  onManageHosts?: () => void;
  onRefreshAgents?: () => void;
  refreshingAgents?: boolean;
  defaultAgent?: string;
  onSetDefaultAgent?: (id: string) => void;
}

export function HomeLaunchView({
  t,
  agents,
  projects,
  loading = false,
  connected = false,
  homeAgent,
  homeWorkspace,
  homeProjectId,
  homePermissionMode,
  defaultWorkspace,
  onSelectAgent,
  onSelectProject,
  onChangeWorkspace,
  onSelectPermissionMode,
  onNewProject,
  onManageHosts,
  onRefreshAgents,
  refreshingAgents = false,
  defaultAgent = '',
  onSetDefaultAgent,
}: HomeLaunchViewProps) {
  const selectedAgentInfo = agents.find((a) => a.id === homeAgent);
  const supportsPermissions = selectedAgentInfo?.capabilities.includes('permission_profiles') ?? false;

  const projectOptions = [
    { value: '', label: t.standaloneWorkspace },
    ...projects.map((p) => ({ value: p.id, label: p.name, description: p.root || undefined })),
  ];

  const permOptions = PERMISSION_MODE_CHOICES.map((p) => ({
    value: p.id,
    label: p.label,
    description: p.description,
  }));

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
              <ChatGlyph name="folderPlus" size={13} />
              <span>{t.newProject}</span>
            </button>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: 'minmax(180px, 1fr) minmax(220px, 1.4fr)', gap: 8 }}>
            <ModexSelect
              value={homeProjectId}
              options={projectOptions}
              ariaLabel={t.workspaceLabel}
              placement="down"
              onChange={onSelectProject}
            />
            <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
              <input
                type="text"
                className="mx-input mono"
                style={{ fontSize: 12.5, flex: 1, minWidth: 0 }}
                value={homeWorkspace || defaultWorkspace}
                onChange={(e) => onChangeWorkspace(e.target.value)}
                placeholder={defaultWorkspace || '/path/to/workspace'}
                aria-label={t.projectPath}
              />
              {isTauriRuntime() && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon mx-btn-outlined"
                  title={t.browseFolder}
                  aria-label={t.browseFolder}
                  style={{ width: 34, height: 34, flexShrink: 0 }}
                  onClick={() => {
                    void pickNativeDirectory({
                      title: t.browseFolder,
                      defaultPath: homeWorkspace || defaultWorkspace,
                    }).then((picked) => {
                      if (picked) onChangeWorkspace(picked);
                    });
                  }}
                >
                  <FolderOpen size={14} />
                </button>
              )}
            </div>
          </div>
        </div>

        <div>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, marginBottom: 8, minHeight: 28 }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.agentLabel}</span>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              {onSetDefaultAgent && selectedAgentInfo?.ready && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  style={
                    homeAgent === defaultAgent
                      ? { color: 'var(--mx-accent)', borderColor: 'color-mix(in srgb, var(--mx-accent) 50%, transparent)' }
                      : undefined
                  }
                  onClick={() => onSetDefaultAgent(homeAgent === defaultAgent ? '' : homeAgent)}
                >
                  <Star size={12} fill={homeAgent === defaultAgent ? 'currentColor' : 'none'} />
                  <span>{homeAgent === defaultAgent ? t.savedDefaultTag : t.setAsDefault}</span>
                </button>
              )}
              {onRefreshAgents && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  disabled={refreshingAgents || !connected}
                  onClick={onRefreshAgents}
                >
                  <RefreshCw size={12} className={refreshingAgents ? 'mx-spin' : undefined} />
                  <span>{t.refreshAgents}</span>
                </button>
              )}
            </div>
          </div>
          <div className="mx-agent-grid">
            {loading && agents.length === 0
              ? [0, 1, 2, 3].map((i) => (
                  <div
                    key={i}
                    className="mx-agent-card mx-skeleton-card"
                    aria-busy="true"
                    style={{ height: 58 }}
                  >
                    <Skeleton circle width={22} height={22} />
                    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 6 }}>
                      <Skeleton width="62%" height={12} />
                      <Skeleton width="44%" height={10} />
                    </div>
                  </div>
                ))
              : agents.map((ag) => {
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
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                      <span
                        style={{
                          fontWeight: 600,
                          fontSize: 13.5,
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                      >
                        {ag.label}
                      </span>
                      <span className={`mx-dot ${ag.ready ? 'ok' : 'err'}`} style={{ flexShrink: 0 }} />
                      {defaultAgent && ag.id === defaultAgent && (
                        <span
                          title={t.savedDefaultTag}
                          aria-label={t.savedDefaultTag}
                          style={{
                            display: 'inline-flex',
                            alignItems: 'center',
                            color: 'var(--mx-accent)',
                            marginLeft: 'auto',
                            flexShrink: 0,
                          }}
                        >
                          <Star size={12} fill="currentColor" />
                        </span>
                      )}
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
          {connected && !loading && agents.length > 0 && agents.every((a) => !a.ready) && (
            <div
              className="mx-card"
              style={{
                marginTop: 10,
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 12,
                padding: '10px 14px',
              }}
              role="status"
            >
              <div style={{ minWidth: 0 }}>
                <div style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--mx-text)' }}>{t.noReadyAgentsTitle}</div>
                <div style={{ fontSize: 12, color: 'var(--mx-subtext)', marginTop: 2 }}>{t.noReadyAgentsDesc}</div>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
                {onRefreshAgents && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-outlined"
                    disabled={refreshingAgents || !connected}
                    onClick={onRefreshAgents}
                  >
                    <RefreshCw size={12} className={refreshingAgents ? 'mx-spin' : undefined} />
                    <span>{t.refreshAgents}</span>
                  </button>
                )}
                {onManageHosts && (
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" style={{ flexShrink: 0 }} onClick={onManageHosts}>
                    <span>{t.manageHosts}</span>
                  </button>
                )}
              </div>
            </div>
          )}
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10, minHeight: 34 }}>
          {supportsPermissions ? (
            <>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.permissionModeLabel}</span>
              <div style={{ flex: '0 1 240px', minWidth: 185 }}>
                <ModexSelect
                  value={homePermissionMode}
                  options={permOptions}
                  ariaLabel={t.permissionModeLabel}
                  placement="up"
                  icon={<Shield size={13} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />}
                  minMenuWidth={290}
                  onChange={onSelectPermissionMode}
                />
              </div>
            </>
          ) : null}
        </div>
      </div>
    </div>
  );
}
