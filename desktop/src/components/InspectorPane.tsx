import { X } from 'lucide-react';
import { SessionInspector } from './SessionInspector';
import { GitPanel } from './GitPanel';
import { CheckpointsPanel } from './CheckpointsPanel';
import { OrchestratorPanel } from './OrchestratorPanel';
import type { Dict } from '../i18n/strings';
import type { AgentInfo, InspectorTab, SessionGoal, SessionPermissionState, SessionUsage } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface InspectorPaneProps {
  t: Dict;
  tab: InspectorTab;
  onChangeTab: (tab: InspectorTab) => void;
  onClose: () => void;
  client: ModexWSClient | null;
  activeThreadId: string;
  activeAgent: string;
  activeWorkspace: string;
  homeWorkspace: string;
  activeModel: string;
  activeEffort: string;
  activeMode: string;
  permissionState: SessionPermissionState | null;
  agents: AgentInfo[];
  usage: SessionUsage | null;
  loadingUsage?: boolean;
  goal: SessionGoal | null;
  activeOrchRunId?: string;
  orchInitialSubTab?: 'runs' | 'roles';
  orchSubTabNonce?: number;
  onOpenOrchRun?: (runId: string) => void;
  onGoalChanged: (next: SessionGoal | null) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function InspectorPane({
  t,
  tab,
  onChangeTab,
  onClose,
  client,
  activeThreadId,
  activeAgent,
  activeWorkspace,
  homeWorkspace,
  activeModel,
  activeEffort,
  activeMode,
  permissionState,
  agents,
  usage,
  loadingUsage = false,
  goal,
  activeOrchRunId,
  orchInitialSubTab,
  orchSubTabNonce,
  onOpenOrchRun,
  onGoalChanged,
  onToast,
}: InspectorPaneProps) {
  const effectiveWorkspace = activeWorkspace || homeWorkspace;

  return (
    <aside className="mx-inspector" aria-label={t.inspector}>
      <div className="mx-inspector-head">
        <div className="mx-seg" style={{ flex: 1 }}>
          {(
            [
              ['session', t.tabSession],
              ['git', t.tabGit],
              ['checkpoints', t.tabCheckpoints],
              ['orch', t.tabOrchestrator],
            ] as Array<[InspectorTab, string]>
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              className={`mx-seg-item ${tab === id ? 'active' : ''}`}
              style={{ flex: 1, justifyContent: 'center', padding: '0 6px' }}
              onClick={() => onChangeTab(id)}
            >
              {label}
            </button>
          ))}
        </div>

        <button type="button" className="mx-btn mx-btn-icon" style={{ width: 28, height: 28 }} onClick={onClose} aria-label={t.close}>
          <X size={15} />
        </button>
      </div>

      <div className="mx-inspector-body">
        {tab === 'session' && (
          <SessionInspector
            t={t}
            client={client}
            activeThreadId={activeThreadId}
            activeAgent={activeAgent}
            activeWorkspace={effectiveWorkspace}
            activeModel={activeModel}
            activeEffort={activeEffort}
            activeMode={activeMode}
            permissionState={permissionState}
            agents={agents}
            usage={usage}
            loadingUsage={loadingUsage}
            goal={goal}
            onGoalChanged={onGoalChanged}
            onToast={onToast}
          />
        )}
        {tab === 'git' && (
          <GitPanel
            t={t}
            client={client}
            activeThreadId={activeThreadId}
            workspace={effectiveWorkspace}
            onToast={onToast}
          />
        )}
        {tab === 'checkpoints' && (
          <CheckpointsPanel
            t={t}
            client={client}
            activeThreadId={activeThreadId}
            workspace={effectiveWorkspace}
            onToast={onToast}
          />
        )}
        {tab === 'orch' && (
          <OrchestratorPanel
            t={t}
            client={client}
            activeThreadId={activeThreadId}
            workspace={effectiveWorkspace}
            agents={agents}
            activeOrchRunId={activeOrchRunId}
            initialSubTab={orchInitialSubTab}
            subTabNonce={orchSubTabNonce}
            onOpenRun={onOpenOrchRun}
            onToast={onToast}
          />
        )}
      </div>
    </aside>
  );
}
