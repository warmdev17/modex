import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import { AgentIcon } from '../icons/BrandIcons';
import { Skeleton, SkeletonLines } from '../Skeleton';
import type { Dict } from '../../i18n/strings';
import type { SettingsStrings } from '../../i18n/settingsStrings';
import type {
  HostExtensionsSnapshot,
  HostMcpServer,
  HostMcpToggleResult,
  HostSkillItem,
  HostSkillToggleResult,
} from '../../lib/types';
import type { ModexWSClient } from '../../lib/wsClient';

type Segment = 'mcp' | 'skills';

interface ExtensionsTabProps {
  t: Dict;
  st: SettingsStrings;
  client: ModexWSClient | null;
  workspace: string;
  active: boolean;
  onToast: (msg: string, isError?: boolean) => void;
}

function isUnsupportedHostError(msg: string): boolean {
  const clean = msg.trim().toLowerCase();
  return (
    clean.includes('unsupported modex command') ||
    clean.includes('unsupported extensions command') ||
    clean.includes('unknown method')
  );
}

function skillScopes(item: HostSkillItem): string[] {
  return item.scopes && item.scopes.length > 0 ? item.scopes : item.scope ? [item.scope] : [];
}

function scopePriority(scope: string): number {
  switch (scope) {
    case 'workspace': return 0;
    case 'workspace-codex': return 1;
    case 'workspace-claude': return 2;
    case 'shared': return 3;
    case 'codex': return 4;
    case 'claude': return 5;
    case 'opencode': return 6;
    case 'antigravity': return 7;
    default: return 99;
  }
}

export function formatRuntimeLabel(runtime: string): string {
  switch (runtime) {
    case 'antigravity':
      return 'Antigravity';
    case 'claude':
    case 'claude-code':
      return 'Claude Code';
    case 'codex':
      return 'Codex';
    case 'opencode':
      return 'OpenCode';
    default:
      return runtime;
  }
}

function formatScopeLabel(scope: string, st: SettingsStrings): string {
  switch (scope) {
    case 'workspace':
      return st.extensionsWorkspaceScope;
    case 'workspace-codex':
      return `${st.extensionsWorkspaceScope} · Codex`;
    case 'workspace-claude':
      return `${st.extensionsWorkspaceScope} · Claude`;
    case 'shared':
      return st.extensionsSharedScope;
    case 'codex':
      return 'Codex';
    case 'claude':
      return 'Claude';
    case 'opencode':
      return 'OpenCode';
    case 'antigravity':
      return 'Antigravity';
    default:
      return scope;
  }
}

export function ExtensionsTab({ t, st, client, workspace, active, onToast }: ExtensionsTabProps) {
  const [segment, setSegment] = useState<Segment>('mcp');
  const [snapshot, setSnapshot] = useState<HostExtensionsSnapshot | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [unsupported, setUnsupported] = useState(false);
  const [search, setSearch] = useState('');
  const [filterKey, setFilterKey] = useState('all');
  const [togglingIds, setTogglingIds] = useState<Record<string, boolean>>({});

  const mountedRef = useRef(true);
  const loadGenRef = useRef(0);
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;
  const tRef = useRef(t);
  tRef.current = t;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadGenRef.current += 1;
    };
  }, []);

  const loadExtensions = useCallback(async () => {
    if (!client) {
      setSnapshot(null);
      setLoading(false);
      setError('');
      setUnsupported(false);
      return;
    }
    const gen = ++loadGenRef.current;
    setLoading(true);
    setError('');
    setUnsupported(false);
    try {
      const params: Record<string, unknown> = {};
      if (workspace) params.workspace = workspace;
      const res = await client.call<HostExtensionsSnapshot>('extensions/list', params);
      if (!mountedRef.current || gen !== loadGenRef.current) return;
      setSnapshot({
        workspace: res?.workspace ?? workspace,
        mcp_servers: Array.isArray(res?.mcp_servers) ? res.mcp_servers : [],
        skills: Array.isArray(res?.skills) ? res.skills : [],
        warnings: Array.isArray(res?.warnings) ? res.warnings : undefined,
      });
    } catch (err) {
      if (!mountedRef.current || gen !== loadGenRef.current) return;
      const msg = err instanceof Error ? err.message : tRef.current.extensionsLoadFailed;
      if (isUnsupportedHostError(msg)) {
        setUnsupported(true);
      } else {
        setError(msg);
      }
    } finally {
      if (mountedRef.current && gen === loadGenRef.current) {
        setLoading(false);
      }
    }
  }, [client, workspace]);

  useEffect(() => {
    setSnapshot(null);
    setTogglingIds({});
    setError('');
    setUnsupported(false);
    setFilterKey('all');
    if (!active) {
      loadGenRef.current += 1;
      setLoading(false);
      return;
    }
    void loadExtensions();
  }, [active, loadExtensions]);

  useEffect(() => {
    setFilterKey('all');
  }, [segment]);

  const mcpServers = snapshot?.mcp_servers ?? [];
  const skills = snapshot?.skills ?? [];

  const mcpFilterKeys = useMemo(() => {
    const keys = new Set<string>();
    mcpServers.forEach((m) => keys.add(m.runtime));
    return Array.from(keys).sort();
  }, [mcpServers]);

  const skillFilterKeys = useMemo(() => {
    const keys = new Set<string>();
    skills.forEach((s) => skillScopes(s).forEach((sc) => keys.add(sc)));
    return Array.from(keys).sort((a, b) => {
      const pa = scopePriority(a);
      const pb = scopePriority(b);
      if (pa !== pb) return pa - pb;
      return a.localeCompare(b);
    });
  }, [skills]);

  const filterKeys = segment === 'mcp' ? mcpFilterKeys : skillFilterKeys;
  const hasAnyFilterBar = mcpFilterKeys.length > 1 || skillFilterKeys.length > 1;

  const filteredMcp = useMemo(() => {
    const q = search.trim().toLowerCase();
    return mcpServers.filter((m) => {
      if (filterKey !== 'all' && m.runtime !== filterKey) return false;
      if (!q) return true;
      return (
        m.name.toLowerCase().includes(q) ||
        m.runtime.toLowerCase().includes(q) ||
        m.summary.toLowerCase().includes(q) ||
        m.scope.toLowerCase().includes(q)
      );
    });
  }, [filterKey, mcpServers, search]);

  const filteredSkills = useMemo(() => {
    const q = search.trim().toLowerCase();
    return skills.filter((s) => {
      const scopes = skillScopes(s);
      if (filterKey !== 'all' && !scopes.includes(filterKey)) return false;
      if (!q) return true;
      return (
        s.name.toLowerCase().includes(q) ||
        s.dir_name.toLowerCase().includes(q) ||
        s.description.toLowerCase().includes(q) ||
        scopes.some((sc) => sc.toLowerCase().includes(q))
      );
    });
  }, [filterKey, search, skills]);

  const toggleMcp = async (item: HostMcpServer) => {
    if (!client || !item.mutable || togglingIds[item.id]) return;
    const reqGen = loadGenRef.current;
    const nextEnabled = !item.enabled;
    setTogglingIds((prev) => ({ ...prev, [item.id]: true }));
    try {
      const params: Record<string, unknown> = { id: item.id, enabled: nextEnabled };
      if (workspace) params.workspace = workspace;
      const res = await client.call<HostMcpToggleResult>('extensions/mcp/toggle', params);
      if (!mountedRef.current || reqGen !== loadGenRef.current) return;
      if (Array.isArray(res?.mcp_servers)) {
        setSnapshot((prev) => ({
          workspace: prev?.workspace ?? workspace,
          mcp_servers: res.mcp_servers,
          skills: prev?.skills ?? [],
          warnings: prev?.warnings,
        }));
      }
      const tmpl = nextEnabled ? tRef.current.extensionsToggledOn : tRef.current.extensionsToggledOff;
      onToastRef.current(tmpl.replace('{name}', item.name));
    } catch (err) {
      if (!mountedRef.current || reqGen !== loadGenRef.current) return;
      onToastRef.current(err instanceof Error ? err.message : tRef.current.extensionsToggleFailed, true);
    } finally {
      if (mountedRef.current && reqGen === loadGenRef.current) {
        setTogglingIds((prev) => {
          const next = { ...prev };
          delete next[item.id];
          return next;
        });
      }
    }
  };

  const toggleSkill = async (item: HostSkillItem) => {
    if (!client || !item.mutable || togglingIds[item.id]) return;
    const reqGen = loadGenRef.current;
    const nextEnabled = !item.enabled;
    setTogglingIds((prev) => ({ ...prev, [item.id]: true }));
    try {
      const params: Record<string, unknown> = { id: item.id, enabled: nextEnabled };
      if (workspace) params.workspace = workspace;
      const res = await client.call<HostSkillToggleResult>('extensions/skill/toggle', params);
      if (!mountedRef.current || reqGen !== loadGenRef.current) return;
      if (Array.isArray(res?.skills)) {
        setSnapshot((prev) => ({
          workspace: prev?.workspace ?? workspace,
          mcp_servers: prev?.mcp_servers ?? [],
          skills: res.skills,
          warnings: prev?.warnings,
        }));
      }
      const tmpl = nextEnabled ? tRef.current.extensionsToggledOn : tRef.current.extensionsToggledOff;
      onToastRef.current(tmpl.replace('{name}', item.name));
    } catch (err) {
      if (!mountedRef.current || reqGen !== loadGenRef.current) return;
      onToastRef.current(err instanceof Error ? err.message : tRef.current.extensionsToggleFailed, true);
    } finally {
      if (mountedRef.current && reqGen === loadGenRef.current) {
        setTogglingIds((prev) => {
          const next = { ...prev };
          delete next[item.id];
          return next;
        });
      }
    }
  };

  const mcpEnabledCount = mcpServers.filter((m) => m.enabled).length;
  const skillEnabledCount = skills.filter((s) => s.enabled).length;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)', lineHeight: 1.45 }}>{st.extensionsSubtitle}</div>

      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <div className="mx-seg" role="tablist" aria-label={t.extensionsTab}>
          <button
            type="button"
            role="tab"
            aria-selected={segment === 'mcp'}
            className={`mx-seg-item tabular ${segment === 'mcp' ? 'active' : ''}`}
            onClick={() => setSegment('mcp')}
          >
            {`${st.extensionsMcpSegment} (${mcpEnabledCount}/${mcpServers.length})`}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={segment === 'skills'}
            className={`mx-seg-item tabular ${segment === 'skills' ? 'active' : ''}`}
            onClick={() => setSegment('skills')}
          >
            {`${st.extensionsSkillsSegment} (${skillEnabledCount}/${skills.length})`}
          </button>
        </div>
        <button
          type="button"
          className="mx-btn mx-btn-icon mx-btn-outlined"
          style={{ width: 28, height: 28, marginLeft: 'auto' }}
          disabled={!client || loading}
          title={t.refresh}
          aria-label={t.refresh}
          onClick={() => void loadExtensions()}
        >
          <RefreshCw size={13} className={loading ? 'mx-spin' : undefined} />
        </button>
      </div>

      {!client ? (
        <div className="mx-empty-hint">{t.hostOfflineBanner}</div>
      ) : unsupported ? (
        <div
          className="mx-callout-danger"
          style={{
            padding: 12,
            fontSize: 12.5,
          }}
        >
          {st.extensionsUnsupported}
        </div>
      ) : error ? (
        <div
          className="mx-callout-danger"
          style={{
            padding: 12,
            fontSize: 12.5,
          }}
        >
          {error}
        </div>
      ) : loading && !snapshot ? (
        <div aria-busy="true" aria-label="Loading extensions" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {[0, 1, 2].map((idx) => (
            <div
              key={idx}
              className="mx-skeleton-card mx-subcard"
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 12,
                padding: '10px 12px',
              }}
            >
              <Skeleton circle width={18} height={18} />
              <div style={{ flex: 1 }}>
                <SkeletonLines widths={['48%', '76%']} height={11} gap={7} />
              </div>
              <Skeleton width={38} height={22} radius={999} />
            </div>
          ))}
        </div>
      ) : (
        <>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <input
              type="text"
              className="mx-input"
              aria-label={st.extensionsSearchPlaceholder}
              placeholder={st.extensionsSearchPlaceholder}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              style={{ flex: 1, minWidth: 180 }}
            />
          </div>

          {hasAnyFilterBar && (
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', alignItems: 'center', minHeight: 28 }}>
              {filterKeys.length > 1 && (
                <>
                  <button
                    type="button"
                    className={`mx-btn mx-btn-sm ${filterKey === 'all' ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                    onClick={() => setFilterKey('all')}
                  >
                    {st.extensionsAllFilter}
                  </button>
                  {filterKeys.map((k) => (
                    <button
                      key={k}
                      type="button"
                      className={`mx-btn mx-btn-sm ${filterKey === k ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                      onClick={() => setFilterKey(k)}
                    >
                      {segment === 'mcp' ? formatRuntimeLabel(k) : formatScopeLabel(k, st)}
                    </button>
                  ))}
                </>
              )}
            </div>
          )}

          {snapshot?.warnings && snapshot.warnings.length > 0 && (
            <div style={{ fontSize: 11.5, color: 'var(--mx-warning)' }}>
              {snapshot.warnings.join(' · ')}
            </div>
          )}

          {segment === 'mcp' ? (
            filteredMcp.length === 0 ? (
              <div className="mx-empty-hint">{st.extensionsEmptyMcp}</div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                {filteredMcp.map((item) => {
                  const busy = Boolean(togglingIds[item.id]);
                  return (
                    <div
                      key={item.id}
                      className="mx-subcard"
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        gap: 12,
                        padding: '10px 12px',
                      }}
                    >
                      <AgentIcon agent={item.runtime === 'claude' ? 'claude-code' : item.runtime} size={16} />
                      <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 3 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                          <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--mx-text)' }}>{item.name}</span>
                          <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>
                            {`${formatRuntimeLabel(item.runtime)} · ${item.scope}`}
                          </span>
                          {item.has_env && (
                            <span className="mx-pill" style={{ height: 20, fontSize: 10.5, color: 'var(--mx-accent)' }}>
                              {st.extensionsEnvConfiguredBadge}
                            </span>
                          )}
                        </div>
                        <div className="mono" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {`${item.transport} · ${item.summary}`}
                        </div>
                        {!item.mutable && item.immutable_reason && (
                          <div style={{ fontSize: 11, color: 'var(--mx-warning)' }}>{item.immutable_reason}</div>
                        )}
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={item.enabled}
                        aria-label={`${item.name} (${item.runtime} ${item.scope})`}
                        disabled={!item.mutable || busy}
                        className={`mx-switch ${item.enabled ? 'on' : ''}`}
                        onClick={() => void toggleMcp(item)}
                      >
                        <span className="mx-switch-thumb" />
                      </button>
                    </div>
                  );
                })}
              </div>
            )
          ) : filteredSkills.length === 0 ? (
            <div className="mx-empty-hint">{st.extensionsEmptySkills}</div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {filteredSkills.map((item) => {
                const busy = Boolean(togglingIds[item.id]);
                return (
                  <div
                    key={item.id}
                    className="mx-subcard"
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 12,
                      padding: '10px 12px',
                    }}
                  >
                    <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 3 }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--mx-text)' }}>{item.name}</span>
                        <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>
                          {skillScopes(item).map((sc) => formatScopeLabel(sc, st)).join(' · ')}
                        </span>
                        {item.symlink && !item.immutable_reason?.toLowerCase().includes('symlink') && (
                          <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>
                            {st.extensionsSymlinkBadge}
                          </span>
                        )}
                      </div>
                      {item.description && (
                        <div
                          title={item.description}
                          style={{
                            fontSize: 11.5,
                            color: 'var(--mx-subtext)',
                            lineHeight: 1.35,
                            display: '-webkit-box',
                            WebkitLineClamp: 2,
                            WebkitBoxOrient: 'vertical',
                            overflow: 'hidden',
                          }}
                        >
                          {item.description}
                        </div>
                      )}
                      {!item.mutable && item.immutable_reason && (
                        <div style={{ fontSize: 11, color: 'var(--mx-warning)' }}>{item.immutable_reason}</div>
                      )}
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={item.enabled}
                      aria-label={`${item.name} (${skillScopes(item).join(', ')})`}
                      disabled={!item.mutable || busy}
                      className={`mx-switch ${item.enabled ? 'on' : ''}`}
                      onClick={() => void toggleSkill(item)}
                    >
                      <span className="mx-switch-thumb" />
                    </button>
                  </div>
                );
              })}
            </div>
          )}

          <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', marginTop: 2 }}>{st.extensionsApplyNote}</div>
        </>
      )}
    </div>
  );
}
