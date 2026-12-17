import { describe, expect, it } from 'vitest';
import {
  ANTIGRAVITY_START_MODES,
  PERMISSION_MODE_CHOICES,
  formatEffortLabel,
  groupOrchestratorRoleChoices,
  parseModelsList,
  parseSessionOptions,
  parseSessionPermissions,
  parseThreadStatus,
} from '../lib/parsers';
import { tokenizeCodeLine } from '../lib/syntax';
import { remainingPercent } from '../components/UsagePopover';

describe('Syntax highlighting & Android parity option parsers', () => {
  it('skips syntax tokenization on text, txt, plain, plaintext, and empty fences while keeping code/diff active', () => {
    for (const lang of ['', 'text', 'txt', 'plain', 'plaintext', 'PLAIN']) {
      const toks = tokenizeCodeLine('const foo = "bar"; # modex-desktop', lang);
      expect(toks).toEqual([{ text: 'const foo = "bar"; # modex-desktop', role: 'plain' }]);
    }
    const tsToks = tokenizeCodeLine('const foo = "bar";', 'ts');
    expect(tsToks.some((t) => t.role === 'keyword' && t.text === 'const')).toBe(true);
    expect(tsToks.some((t) => t.role === 'string')).toBe(true);

    const diffToks = tokenizeCodeLine('+added line', 'diff');
    expect(diffToks).toEqual([{ text: '+added line', role: 'diffAdd' }]);
  });

  it('parses model reasoning efforts and defaultEffort from models/list', () => {
    const models = parseModelsList({
      data: [
        {
          id: 'gpt-5.4',
          model: 'gpt-5.4',
          displayName: 'GPT-5.4',
          isDefault: true,
          defaultReasoningEffort: 'high',
          supportedReasoningEfforts: [
            { reasoningEffort: 'low', description: 'Faster responses' },
            { reasoningEffort: 'medium', description: 'Balanced reasoning' },
            { reasoningEffort: 'high', description: 'Thorough deep reasoning' },
          ],
        },
      ],
    });
    expect(models).toHaveLength(1);
    expect(models[0].defaultEffort).toBe('high');
    expect(models[0].supportedEfforts?.map((e) => e.value)).toEqual(['low', 'medium', 'high']);
    expect(models[0].supportedEfforts?.[2].label).toBe('High');
    expect(models[0].supportedEfforts?.[2].description).toBe('Thorough deep reasoning');
    expect(formatEffortLabel('xhigh')).toBe('Extra High');
  });

  it('parses all five Antigravity session options and groups planner/executor role choices', () => {
    const opts = parseSessionOptions({
      options: [
        {
          id: 'model',
          name: 'Model',
          currentValue: 'gemini-pro-orchestrator',
          options: [
            { value: 'gemini-4-neon', name: 'Gemini 4 Neon' },
            { value: 'gemini-pro-orchestrator', name: 'Orchestrator' },
          ],
        },
        {
          id: 'mode',
          name: 'Mode',
          currentValue: 'accept-edits',
          options: [
            { value: 'default', name: 'Default', description: 'Ask before edits' },
            { value: 'accept-edits', name: 'Accept edits', description: 'Auto-approve workspace edits' },
            { value: 'auto', name: 'Auto', description: 'Approve edits & safe commands' },
            { value: 'plan', name: 'Plan', description: 'Plan carefully first' },
          ],
        },
        {
          id: 'thought_level',
          name: 'Thinking level',
          category: 'thought_level',
          currentValue: 'medium',
          options: [
            { value: 'low', name: 'Low' },
            { value: 'medium', name: 'Medium' },
            { value: 'high', name: 'High' },
          ],
        },
        {
          id: 'orchestrator_planner',
          name: 'Planner',
          currentValue: 'Claude Opus 5.5 (High)',
          options: [
            { value: 'Gemini 4 Neon (Medium)', name: 'Gemini 4 Neon (Medium)', group: 'Gemini 4 Neon', description: 'medium' },
            { value: 'Gemini 4 Neon (High)', name: 'Gemini 4 Neon (High)', group: 'Gemini 4 Neon', description: 'high' },
            { value: 'Claude Opus 5.5 (High)', name: 'Claude Opus 5.5 (High)', group: 'Claude Opus 5.5', description: 'high' },
          ],
        },
        {
          id: 'orchestrator_executor',
          name: 'Executor',
          currentValue: 'Gemini 4 Hydrogen (Low)',
          options: [
            { value: 'Gemini 4 Hydrogen (Low)', name: 'Gemini 4 Hydrogen (Low)', group: 'Gemini 4 Hydrogen', description: 'low' },
            { value: 'Claude Sonnet 5.5 (Medium)', name: 'Claude Sonnet 5.5 (Medium)', group: 'Claude Sonnet 5.5', description: 'medium' },
          ],
        },
      ],
    });

    expect(opts.model).toBe('gemini-pro-orchestrator');
    expect(opts.mode).toBe('accept-edits');
    expect(opts.modes).toEqual(['default', 'accept-edits', 'auto', 'plan']);
    expect(opts.modeOptions[1].description).toBe('Auto-approve workspace edits');
    expect(opts.thoughtLevel).toBe('medium');
    expect(opts.thoughtOptions.map((o) => o.value)).toEqual(['low', 'medium', 'high']);
    expect(opts.plannerOption?.currentValue).toBe('Claude Opus 5.5 (High)');
    expect(opts.executorOption?.currentValue).toBe('Gemini 4 Hydrogen (Low)');

    const plannerGroups = groupOrchestratorRoleChoices(opts.plannerOption);
    expect(plannerGroups).toHaveLength(2);
    expect(plannerGroups[0].family).toBe('Gemini 4 Neon');
    expect(plannerGroups[0].choices.map((c) => c.effortLabel)).toEqual(['Medium', 'High']);
    expect(plannerGroups[1].family).toBe('Claude Opus 5.5');
  });

  it('parses rich available_modes, effort, permissions, and remaining quota percentage', () => {
    const st = parseThreadStatus({
      session: {
        model: 'opencode-go/deepseek-v4-pro',
        collaboration_mode: 'builder',
        effort: 'max',
        permission_profile: ':workspace',
        sandbox: 'workspaceWrite',
        approval_policy: 'on-request',
        approvals_reviewer: 'user',
        available_modes: [
          { id: 'builder', label: 'Builder', description: 'Full tool access' },
          { id: 'plan', label: 'Plan', description: 'Read-only planning' },
          { id: 'docs', label: 'Docs', description: 'Documentation mode' },
        ],
      },
      rate_limits: {
        primary: { usedPercent: 88, resetsAt: 1800000000 },
      },
    });

    expect(st.effort).toBe('max');
    expect(st.mode).toBe('builder');
    expect(st.availableModes).toEqual(['builder', 'plan', 'docs']);
    expect(st.modeOptions[2]).toEqual({ id: 'docs', label: 'Docs', description: 'Documentation mode' });
    expect(st.permissionProfile).toBe(':workspace');
    expect(st.approvalsReviewer).toBe('user');
    expect(remainingPercent(st.usage!.primary!)).toBe(12);

    const perm = parseSessionPermissions({
      permission_profile: ':workspace',
      sandbox: 'workspaceWrite',
      profiles: [
        { id: ':default', description: 'Ask before edits', allowed: true },
        { id: ':workspace', description: 'Write in workspace', allowed: true },
        { id: ':danger-full-access', description: 'Unrestricted', allowed: false },
      ],
    });
    expect(perm.profile).toBe(':workspace');
    expect(perm.profiles[0].label).toBe('Default (ask)');
    expect(perm.profiles[2].allowed).toBe(false);
    expect(PERMISSION_MODE_CHOICES).toHaveLength(4);
    expect(ANTIGRAVITY_START_MODES).toHaveLength(4);
  });
});
