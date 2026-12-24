import { ChatGlyph } from './icons/ChatGlyph';
import { FilesPanel } from './FilesPanel';
import { SessionInspector } from './SessionInspector';
import { GitPanel } from './GitPanel';
import { CheckpointsPanel } from './CheckpointsPanel';
import { OrchestratorPanel } from './OrchestratorPanel';
import type { Dict } from '../i18n/strings';
import type { AgentInfo, InspectorTab, SessionGoal, SessionPermissionState, SessionUsage, SubagentItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface InspectorPaneProps {
  t: Dict;
  tab: InspectorTab;
  onChangeTab: (tab: InspectorTab) => void;
  onClose: () => void;
  client: ModexWSClient | null;
  connected?: boolean;
  activeThreadId: string;
  activeAgent: string;
  activeWorkspace: string;
  repoWorkspace?: string;
  homeWorkspace: string;
  activeModel: string;
  activeEffort: string;
  activeMode: string;
  permissionState: SessionPermissionState | null;
  agents: AgentInfo[];
  subagents?: SubagentItem[];
  usage: SessionUsage | null;
  loadingUsage?: boolean;
  goal: SessionGoal | null;
  activeOrchRunId?: string;
  orchInitialSubTab?: 'runs' | 'roles';
  orchSubTabNonce?: number;
  onOpenOrchRun?: (runId: string) => void;
  onOpenFile?: (relPath: string, name: string) => void;
  onInsertMention?: (relPath: string) => void;
  onOpenInEditor?: (relPath: string) => void;
  onGoalChanged: (next: SessionGoal | null) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function InspectorPane({
  t,
  tab,
  onChangeTab,
  onClose,
  client,
  connected = true,
  activeThreadId,
  activeAgent,
  activeWorkspace,
  repoWorkspace,
  homeWorkspace,
  activeModel,
  activeEffort,
  activeMode,
  permissionState,
  agents,
  subagents = [],
  usage,
  loadingUsage = false,
  goal,
  activeOrchRunId,
  orchInitialSubTab,
  orchSubTabNonce,
  onOpenOrchRun,
  onOpenFile,
  onInsertMention,
  onOpenInEditor,
  onGoalChanged,
  onToast,
}: InspectorPaneProps) {
  const effectiveWorkspace = activeWorkspace || homeWorkspace;
  const effectiveRepoWorkspace = repoWorkspace || effectiveWorkspace;
  const isOrchTarget = activeThreadId.startsWith('orch:');
  const sessionThreadId = isOrchTarget ? '' : activeThreadId;

  return (
    <aside className="mx-inspector" aria-label={t.inspector}>
      <div className="mx-inspector-head">
        <div className="mx-seg" style={{ flex: 1 }}>
          {(
            [
              ['session', t.tabSession],
              ['files', t.tabFiles],
              ['git', t.tabGit],
              ['checkpoints', t.tabCheckpoints],
              ['orch', t.tabOrchestrator],
            ] as Array<[InspectorTab, string]>
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              className={`mx-seg-item ${tab === id ? 'active' : ''}`}
              style={{ flex: 1, justifyContent: 'center', padding: '0 4px', fontSize: 11.5, whiteSpace: 'nowrap' }}
              onClick={() => onChangeTab(id)}
            >
              {label}
            </button>
          ))}
        </div>

        <button type="button" className="mx-btn mx-btn-icon" style={{ width: 28, height: 28 }} onClick={onClose} aria-label={t.close}>
          <ChatGlyph name="close" size={15} />
        </button>
      </div>

      <div className="mx-inspector-body">
        {tab === 'session' && (
          <SessionInspector
            t={t}
            client={client}
            connected={connected}
            activeThreadId={sessionThreadId}
            activeAgent={activeAgent}
            activeWorkspace={effectiveRepoWorkspace}
            activeModel={activeModel}
            activeEffort={activeEffort}
            activeMode={activeMode}
            permissionState={permissionState}
            agents={agents}
            subagents={subagents}
            usage={usage}
            loadingUsage={loadingUsage}
            goal={goal}
            onGoalChanged={onGoalChanged}
            onToast={onToast}
          />
        )}
        {tab === 'files' && (
          <FilesPanel
            t={t}
            client={client}
            workspace={effectiveWorkspace}
            onOpenFile={(relPath, name) => onOpenFile?.(relPath, name)}
            onInsertMention={onInsertMention}
            onOpenInEditor={onOpenInEditor}
          />
        )}
        {tab === 'git' && (
          <GitPanel
            t={t}
            client={client}
            activeThreadId={activeThreadId}
            workspace={effectiveWorkspace}
            onOpenFile={onOpenFile}
            onOpenInEditor={onOpenInEditor}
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
            activeThreadId={sessionThreadId}
            workspace={effectiveRepoWorkspace}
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
