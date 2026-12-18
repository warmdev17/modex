export interface DoctorReport {
  modex_version: string;
  host_version?: string;
  os: string;
  arch: string;
  summary: {
    passed: number;
    warnings: number;
    failed: number;
    ready_agents: number;
    total_agents: number;
  };
  agents: Array<{
    id: string;
    label: string;
    installed: boolean;
    ready: boolean;
    auth_status: string;
    auth_summary?: string;
    version?: string;
    reason?: string;
    fix?: string;
  }>;
  checks: Array<{
    id: string;
    name: string;
    status: string;
    summary: string;
    fix?: string;
  }>;
}

export interface StorageStatusReport {
  state_dir: string;
  total_bytes: number;
  opencode_bytes: number;
  attachments: { bytes: number; count: number };
  checkpoints: {
    available: boolean;
    bytes: number;
    checkpoint_count: number;
    workspace_count: number;
    orphan_repo_count: number;
  };
}

export interface CleanupReport {
  dry_run: boolean;
  attachments_removed: number;
  checkpoints_removed: number;
  orphan_repos_removed: number;
  total_bytes_freed: number;
}

export function fmtBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val < 10 && idx > 0 ? val.toFixed(1) : Math.round(val)} ${units[idx]}`;
}

export function SheetSwitchControl({
  label,
  checked,
  onToggle,
}: {
  label: string;
  checked: boolean;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      className={`mx-switch ${checked ? 'on' : ''}`}
      onClick={onToggle}
    >
      <span className="mx-switch-thumb" />
    </button>
  );
}

export function StepperControl({
  label,
  value,
  min,
  max,
  step,
  suffix = '',
  defaultValue,
  onChange,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  step: number;
  suffix?: string;
  defaultValue?: number;
  onChange: (next: number) => void;
}) {
  return (
    <div className="mx-stepper" role="group" aria-label={label}>
      <button
        type="button"
        className="mx-stepper-btn"
        aria-label={`Decrease ${label}`}
        disabled={value <= min}
        onClick={() => onChange(Math.max(min, value - step))}
      >
        -
      </button>
      <button
        type="button"
        className="mx-stepper-val"
        disabled={defaultValue === undefined || value === defaultValue}
        title={defaultValue !== undefined ? `Reset ${label} (${defaultValue}${suffix})` : undefined}
        onClick={() => {
          if (defaultValue !== undefined) onChange(defaultValue);
        }}
      >
        {value}
        {suffix}
      </button>
      <button
        type="button"
        className="mx-stepper-btn"
        aria-label={`Increase ${label}`}
        disabled={value >= max}
        onClick={() => onChange(Math.min(max, value + step))}
      >
        +
      </button>
    </div>
  );
}
