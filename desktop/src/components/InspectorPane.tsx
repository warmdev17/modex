import { FolderOpen, GitBranch, History, SlidersHorizontal, Workflow } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { FilesPanel } from './FilesPanel';
import { SessionInspector } from './SessionInspector';
import { GitPanel } from './GitPanel';
import { CheckpointsPanel } from './CheckpointsPanel';
import { OrchestratorPanel } from './OrchestratorPanel';
import type { Dict } from '../i18n/strings';
import type { AgentInfo, ChatMessage, InspectorTab, SessionGoal, SessionPermissionState, SessionUsage, SubagentItem } from '../lib/types';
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
  messages?: ChatMessage[];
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
  onQuoteToComposer?: (quote: string) => void;
  onAskAgentCommit?: (prompt: string) => void;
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
  messages,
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
  onQuoteToComposer,
  onAskAgentCommit,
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
        <div className="mx-seg" role="tablist" aria-label={t.inspector} style={{ flex: 1 }}>
          {(
            [
              ['session', t.tabSession, <SlidersHorizontal size={14} />],
              ['files', t.tabFiles, <FolderOpen size={14} />],
              ['git', t.tabGit, <GitBranch size={14} />],
              ['checkpoints', t.tabCheckpoints, <History size={14} />],
              ['orch', t.tabOrchestrator, <Workflow size={14} />],
            ] as Array<[InspectorTab, string, React.ReactNode]>
          ).map(([id, label, icon]) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id}
              aria-label={label}
              title={label}
              className={`mx-seg-item ${tab === id ? 'active' : ''}`}
              style={{ flex: 1, justifyContent: 'center', padding: '0 4px' }}
              onClick={() => onChangeTab(id)}
            >
              {icon}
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
            messages={messages}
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
            onQuoteToComposer={onQuoteToComposer}
            onAskAgentCommit={onAskAgentCommit}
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
