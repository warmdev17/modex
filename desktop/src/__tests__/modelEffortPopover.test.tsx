import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { isOrchestratorModel, resolveModelBrand } from '../components/icons/BrandIcons';
import { Composer } from '../components/Composer';
import { ModelEffortPopover } from '../components/ModelEffortPopover';
import { stringsFor } from '../i18n/strings';
import type { ModelInfo, SessionOption } from '../lib/types';

describe('Model Brand Logos, Cascading Model/Effort Menu, and Quiet Mode', () => {
  const t = stringsFor('en');

  it('resolves official model brand logos cleanly across all providers and Orchestrator', () => {
    expect(isOrchestratorModel('gemini-pro-orchestrator', 'Orchestrator')).toBe(true);
    expect(resolveModelBrand('gemini-pro-orchestrator', 'Orchestrator')).toBe('orchestrator');
    expect(resolveModelBrand('gemini-4-neon', 'Gemini 4 Neon')).toBe('gemini');
    expect(resolveModelBrand('claude-opus-5.5', 'Claude Opus 5.5')).toBe('claude');
    expect(resolveModelBrand('gpt-5.4', 'GPT-5.4')).toBe('openai');
    expect(resolveModelBrand('o3-mini', 'o3 Mini')).toBe('openai');
    expect(resolveModelBrand('opencode-go/deepseek-v4-pro', 'DeepSeek V4 Pro')).toBe('deepseek');
    expect(resolveModelBrand('qwen3-coder', 'Qwen3 Coder')).toBe('qwen');
    expect(resolveModelBrand('kimi-k2.5', 'Kimi K2.5')).toBe('kimi');
    expect(resolveModelBrand('glm-4.7', 'GLM 4.7')).toBe('glm');
    expect(resolveModelBrand('llama-3.3-70b', 'Llama 3.3')).toBe('llama');
    expect(resolveModelBrand('devstral-small', 'Mistral Devstral')).toBe('mistral');
    expect(resolveModelBrand('custom-local-llm', 'Custom Local')).toBe('unknown');
  });

  const sampleModels: ModelInfo[] = [
    { id: 'gemini-4-neon', displayName: 'Gemini 4 Neon', isDefault: true },
    { id: 'claude-sonnet-5.5', displayName: 'Claude Sonnet 5.5' },
    { id: 'gemini-pro-orchestrator', displayName: 'Orchestrator' },
  ];

  const thoughtOpts = [
    { value: 'low', label: 'Low', description: 'Faster responses' },
    { value: 'medium', label: 'Medium', description: 'Balanced reasoning' },
    { value: 'high', label: 'High', description: 'Deeper reasoning' },
    { value: 'xhigh', label: 'Extra High', description: 'Deepest analysis' },
  ];

  const plannerOpt: SessionOption = {
    id: 'orchestrator_planner',
    name: 'Planner',
    currentValue: 'Gemini 4 Neon (High)',
    options: [
      { value: 'Gemini 4 Neon (Medium)', label: 'Gemini 4 Neon (Medium)', group: 'Gemini 4 Neon', description: 'medium' },
      { value: 'Gemini 4 Neon (High)', label: 'Gemini 4 Neon (High)', group: 'Gemini 4 Neon', description: 'high' },
      { value: 'Gemini 4 Neon (Extra High)', label: 'Gemini 4 Neon (Extra High)', group: 'Gemini 4 Neon', description: 'xhigh' },
      { value: 'Claude Opus 5.5 (High)', label: 'Claude Opus 5.5 (High)', group: 'Claude Opus 5.5', description: 'high' },
    ],
  };

  const executorOpt: SessionOption = {
    id: 'orchestrator_executor',
    name: 'Executor',
    currentValue: 'Gemini 4 Hydrogen (Low)',
    options: [
      { value: 'Gemini 4 Hydrogen (Low)', label: 'Gemini 4 Hydrogen (Low)', group: 'Gemini 4 Hydrogen', description: 'low' },
      { value: 'Claude Sonnet 5.5 (Medium)', label: 'Claude Sonnet 5.5 (Medium)', group: 'Claude Sonnet 5.5', description: 'medium' },
    ],
  };

  it('shows brand SVG icons without native black tooltips, omits Orchestrator effort suffix, and cascades Effort on hover', () => {
    const onSelectModel = vi.fn();
    const onSelectEffort = vi.fn();
    const onSelectModelAndEffort = vi.fn();
    const onSelectOption = vi.fn();

    const { rerender } = render(
      <ModelEffortPopover
        t={t}
        hasActiveThread
        models={sampleModels}
        selectedModel="gemini-pro-orchestrator"
        selectedEffort="high"
        thoughtOptions={thoughtOpts}
        plannerOption={plannerOpt}
        executorOption={executorOpt}
        onSelectModel={onSelectModel}
        onSelectEffort={onSelectEffort}
        onSelectModelAndEffort={onSelectModelAndEffort}
        onSelectOption={onSelectOption}
      />,
    );

    const trigger = screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` });
    expect(trigger.textContent).toBe('Orchestrator');
    expect(trigger.querySelector('svg')).not.toBeNull();

    // Open menu -> Column 2B shows Planner | Executor ONLY while Orchestrator is active/hovered
    fireEvent.click(trigger);
    expect(screen.getByRole('tab', { name: t.plannerLabel })).toBeTruthy();
    expect(screen.getByRole('tab', { name: t.executorLabel })).toBeTruthy();

    // Rows must not carry native `title` tooltips
    const orchRow = screen.getByRole('menuitemradio', { name: /Orchestrator/i });
    expect(orchRow.getAttribute('title')).toBeNull();

    // Hovering Gemini 4 Neon opens Column 3 / Column 2A Effort flyout instead of P/E
    const neonRow = screen.getByRole('menuitemradio', { name: /Gemini 4 Neon/i });
    fireEvent.mouseEnter(neonRow);
    expect(screen.queryByRole('tab', { name: t.plannerLabel })).toBeNull();
    const xhighItem = screen.getByRole('menuitemradio', { name: /Extra High/i });
    fireEvent.click(xhighItem);

    expect(onSelectModelAndEffort).toHaveBeenCalledWith('gemini-4-neon', 'xhigh');

    // Selecting Effort on active non-Orchestrator calls onSelectEffort cleanly
    rerender(
      <ModelEffortPopover
        t={t}
        hasActiveThread
        models={sampleModels}
        selectedModel="gemini-4-neon"
        selectedEffort="high"
        thoughtOptions={thoughtOpts}
        onSelectModel={onSelectModel}
        onSelectEffort={onSelectEffort}
        onSelectModelAndEffort={onSelectModelAndEffort}
      />,
    );
    const activeTrigger = screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` });
    expect(activeTrigger.textContent).toContain('Gemini 4 Neon · High');
    fireEvent.click(activeTrigger);
    fireEvent.click(screen.getByRole('menuitemradio', { name: /Medium/i }));
    expect(onSelectEffort).toHaveBeenCalledWith('medium');
  });

  it('cascades Orchestrator Planner/Executor families and nested Effort column only when active thread uses Orchestrator', () => {
    const onSelectModel = vi.fn();
    const onSelectOption = vi.fn();

    render(
      <ModelEffortPopover
        t={t}
        hasActiveThread
        models={sampleModels}
        selectedModel="gemini-pro-orchestrator"
        selectedEffort=""
        thoughtOptions={thoughtOpts}
        plannerOption={plannerOpt}
        executorOption={executorOpt}
        onSelectModel={onSelectModel}
        onSelectEffort={vi.fn()}
        onSelectOption={onSelectOption}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` }));
    // Column 3 shows efforts for active Planner family 'Gemini 4 Neon'
    fireEvent.click(screen.getByRole('menuitemradio', { name: 'Extra High' }));
    expect(onSelectOption).toHaveBeenCalledWith('orchestrator_planner', 'Gemini 4 Neon (Extra High)');

    // Switch tab to Executor while staying open
    fireEvent.click(screen.getByRole('tab', { name: t.executorLabel }));
    fireEvent.click(screen.getByRole('menuitem', { name: /Claude Sonnet 5.5/i }));
    expect(onSelectOption).toHaveBeenCalledWith('orchestrator_executor', 'Claude Sonnet 5.5 (Medium)');
  });

  it('hides Planner/Executor submenu when Orchestrator is selected on Home (no active thread)', () => {
    const onSelectModel = vi.fn();
    render(
      <ModelEffortPopover
        t={t}
        hasActiveThread={false}
        models={sampleModels}
        selectedModel="gemini-4-neon"
        selectedEffort="high"
        thoughtOptions={thoughtOpts}
        onSelectModel={onSelectModel}
        onSelectEffort={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` }));
    const orchRow = screen.getByRole('menuitemradio', { name: /Orchestrator/i });
    fireEvent.mouseEnter(orchRow);
    expect(screen.queryByRole('tab', { name: t.plannerLabel })).toBeNull();
    fireEvent.click(orchRow);
    expect(onSelectModel).toHaveBeenCalledWith('gemini-pro-orchestrator');
  });

  it('renders quiet Mode control below the prompt card instead of inside composer left bar and fires zero toasts', () => {
    const onToast = vi.fn();
    const onChangeMode = vi.fn();

    const { container } = render(
      <Composer
        t={t}
        client={null}
        activeThreadId="agy-1"
        activeAgent="antigravity"
        agents={[{ id: 'antigravity', label: 'Antigravity', ready: true, capabilities: ['session_options', 'plan_mode'] }]}
        workspace="/repo"
        models={sampleModels}
        activeModel="gemini-pro-orchestrator"
        activeEffort="high"
        activeMode="plan"
        availableModes={['default', 'plan']}
        modeOptions={[
          { id: 'default', label: 'Default' },
          { id: 'plan', label: 'Plan' },
        ]}
        thoughtOptions={thoughtOpts}
        plannerOption={plannerOpt}
        executorOption={executorOpt}
        permissionState={null}
        activeTurnId=""
        turnStartedAt={0}
        pendingTurn={false}
        stoppingTurn={false}
        draftText=""
        attachments={[]}
        slashCommands={[]}
        onChangeDraft={vi.fn()}
        onChangeAttachments={vi.fn()}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeModelAndEffort={vi.fn()}
        onChangeMode={onChangeMode}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onChangeDetail={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={onToast}
      />,
    );

    const card = container.querySelector('.mx-composer-card');
    expect(card?.classList.contains('plan-mode')).toBe(true);

    // Mode trigger must NOT be inside .mx-composer-left
    const leftToolbar = container.querySelector('.mx-composer-left');
    expect(leftToolbar?.querySelector(`[aria-label="${t.modeLabel}"]`)).toBeNull();

    // Quiet mode trigger lives inside .mx-composer-pulse directly below prompt card
    const pulseRow = container.querySelector('.mx-composer-pulse');
    const modeTrigger = pulseRow?.querySelector(`[aria-label="${t.modeLabel}"]`) as HTMLButtonElement | null;
    expect(modeTrigger).not.toBeNull();
    expect(modeTrigger?.classList.contains('quiet')).toBe(true);
    expect(modeTrigger?.classList.contains('plan-accent')).toBe(true);

    fireEvent.click(modeTrigger!);
    fireEvent.click(screen.getByRole('option', { name: 'Default' }));
    expect(onChangeMode).toHaveBeenCalledWith('default');
    expect(onToast).not.toHaveBeenCalled();
  });

  it('keeps the .mx-composer-pulse slot mounted even before modes/hints arrive (Zero-Layout-Shift)', () => {
    const { container } = render(
      <Composer
        t={t}
        client={null}
        activeThreadId=""
        activeAgent="antigravity"
        agents={[{ id: 'antigravity', label: 'Antigravity', ready: true, capabilities: [] }]}
        workspace="/repo"
        models={[]}
        activeModel=""
        activeEffort=""
        activeMode=""
        availableModes={[]}
        modeOptions={[]}
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        permissionState={null}
        activeTurnId=""
        turnStartedAt={0}
        pendingTurn={false}
        stoppingTurn={false}
        draftText=""
        attachments={[]}
        slashCommands={[]}
        showComposerHints={false}
        onChangeDraft={vi.fn()}
        onChangeAttachments={vi.fn()}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeModelAndEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onChangeDetail={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    const pulseRow = container.querySelector('.mx-composer-pulse');
    expect(pulseRow).not.toBeNull();
    expect(pulseRow?.children.length).toBe(0);
  });

  it('falls back to inline cascade when narrow/medium viewport cannot fit Col 2/Col 3 flyouts', () => {
    const origInnerWidth = window.innerWidth;
    const origGetRect = HTMLElement.prototype.getBoundingClientRect;
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 820 });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains('mx-control-wrap')) {
        return {
          left: 260,
          right: 420,
          top: 500,
          bottom: 534,
          width: 160,
          height: 34,
          x: 260,
          y: 500,
          toJSON: () => ({}),
        } as DOMRect;
      }
      return origGetRect.call(this);
    });

    try {
      const { container } = render(
        <ModelEffortPopover
          t={t}
          hasActiveThread
          models={sampleModels}
          selectedModel="gemini-pro-orchestrator"
          selectedEffort="high"
          thoughtOptions={thoughtOpts}
          plannerOption={plannerOpt}
          executorOption={executorOpt}
          onSelectModel={vi.fn()}
          onSelectEffort={vi.fn()}
          onSelectOption={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` }));
      const anchor = container.querySelector('.mx-cascade-anchor');
      expect(anchor).not.toBeNull();
      expect(anchor?.classList.contains('inline')).toBe(true);
    } finally {
      vi.restoreAllMocks();
      Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: origInnerWidth });
    }
  });

  it('stops the Orchestrator loading spinner when switching to Orchestrator rejects', async () => {
    const onSelectModel = vi.fn().mockRejectedValue(new Error('rpc failed'));
    render(
      <ModelEffortPopover
        t={t}
        hasActiveThread
        models={sampleModels}
        selectedModel="gemini-4-neon"
        selectedEffort="high"
        thoughtOptions={thoughtOpts}
        plannerOption={null}
        executorOption={null}
        onSelectModel={onSelectModel}
        onSelectEffort={vi.fn()}
        onSelectOption={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` }));
    fireEvent.click(screen.getByRole('menuitemradio', { name: /Orchestrator/i }));
    expect(screen.getByText('Loading roles…')).toBeTruthy();

    await waitFor(() => {
      expect(screen.queryByText('Loading roles…')).toBeNull();
    });
    expect(screen.getByText(new RegExp(`Select Orchestrator to edit ${t.plannerLabel}`, 'i'))).toBeTruthy();
  });
});
