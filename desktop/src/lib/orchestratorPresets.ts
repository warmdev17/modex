import { stringsFor } from '../i18n/strings';

export type OrchestratorPresetId = 'bugfix' | 'audit' | 'refactor' | 'release';

export type OrchestratorPresetLabelKey =
  | 'orchPresetBugfix'
  | 'orchPresetAudit'
  | 'orchPresetRefactor'
  | 'orchPresetRelease';

export type OrchestratorPresetGoalKey =
  | 'orchPresetBugfixGoal'
  | 'orchPresetAuditGoal'
  | 'orchPresetRefactorGoal'
  | 'orchPresetReleaseGoal';

export interface OrchestratorPreset {
  id: OrchestratorPresetId;
  labelKey: OrchestratorPresetLabelKey;
  goalKey: OrchestratorPresetGoalKey;
  label: { en: string; vi: string };
  goalTemplate: { en: string; vi: string };
  skipPlanner: boolean;
  skipDeployer: boolean;
}

const en = stringsFor('en');
const vi = stringsFor('vi');

export const ORCHESTRATOR_PRESETS: readonly OrchestratorPreset[] = [
  {
    id: 'bugfix',
    labelKey: 'orchPresetBugfix',
    goalKey: 'orchPresetBugfixGoal',
    label: { en: en.orchPresetBugfix, vi: vi.orchPresetBugfix },
    goalTemplate: { en: en.orchPresetBugfixGoal, vi: vi.orchPresetBugfixGoal },
    skipPlanner: false,
    skipDeployer: true,
  },
  {
    id: 'audit',
    labelKey: 'orchPresetAudit',
    goalKey: 'orchPresetAuditGoal',
    label: { en: en.orchPresetAudit, vi: vi.orchPresetAudit },
    goalTemplate: { en: en.orchPresetAuditGoal, vi: vi.orchPresetAuditGoal },
    skipPlanner: false,
    skipDeployer: true,
  },
  {
    id: 'refactor',
    labelKey: 'orchPresetRefactor',
    goalKey: 'orchPresetRefactorGoal',
    label: { en: en.orchPresetRefactor, vi: vi.orchPresetRefactor },
    goalTemplate: { en: en.orchPresetRefactorGoal, vi: vi.orchPresetRefactorGoal },
    skipPlanner: false,
    skipDeployer: true,
  },
  {
    id: 'release',
    labelKey: 'orchPresetRelease',
    goalKey: 'orchPresetReleaseGoal',
    label: { en: en.orchPresetRelease, vi: vi.orchPresetRelease },
    goalTemplate: { en: en.orchPresetReleaseGoal, vi: vi.orchPresetReleaseGoal },
    skipPlanner: false,
    skipDeployer: false,
  },
] as const;
