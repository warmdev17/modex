import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Check, ChevronDown } from 'lucide-react';

export interface ModexSelectOption {
  value: string;
  label: string;
  description?: string;
  badge?: string;
  disabled?: boolean;
}

interface ModexSelectProps {
  value: string;
  options: ModexSelectOption[];
  placeholder?: string;
  ariaLabel?: string;
  placement?: 'up' | 'down';
  align?: 'left' | 'right';
  mono?: boolean;
  compact?: boolean;
  quiet?: boolean;
  disabled?: boolean;
  planAccent?: boolean;
  icon?: ReactNode;
  minMenuWidth?: number;
  className?: string;
  onChange: (value: string) => void;
}

export function ModexSelect({
  value,
  options,
  placeholder = 'Select…',
  ariaLabel,
  placement = 'down',
  align = 'left',
  mono = false,
  compact = false,
  quiet = false,
  disabled = false,
  planAccent = false,
  icon,
  minMenuWidth,
  className = '',
  onChange,
}: ModexSelectProps) {
  const [open, setOpen] = useState(false);
  const [hlIndex, setHlIndex] = useState(0);
  const rootRef = useRef<HTMLDivElement | null>(null);

  const selectedOpt = options.find((o) => o.value === value);
  const optionsRef = useRef(options);
  optionsRef.current = options;

  useEffect(() => {
    if (!open) return;
    const curOpts = optionsRef.current;
    const idx = Math.max(0, curOpts.findIndex((o) => o.value === value));
    setHlIndex(idx);
    const onMouseDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open, value]);

  const pickOption = (opt: ModexSelectOption | undefined) => {
    if (!opt || opt.disabled) return;
    onChange(opt.value);
    setOpen(false);
  };

  return (
    <div ref={rootRef} className={`mx-control-wrap ${className}`}>
      <button
        type="button"
        className={`mx-select-trigger ${quiet ? 'quiet' : ''} ${compact ? 'compact' : ''} ${open ? 'open' : ''} ${planAccent ? 'plan-accent' : ''} ${mono ? 'mono' : ''}`}
        aria-label={ariaLabel}
        aria-expanded={open}
        aria-haspopup="listbox"
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
        onKeyDown={(e) => {
          if (!open) {
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              setOpen(true);
            }
            return;
          }
          if (e.key === 'ArrowDown') {
            e.preventDefault();
            setHlIndex((i) => Math.min(Math.max(0, options.length - 1), i + 1));
          } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            setHlIndex((i) => Math.max(0, i - 1));
          } else if (e.key === 'Enter') {
            e.preventDefault();
            pickOption(options[hlIndex]);
          }
        }}
      >
        <span className="mx-select-label">
          {quiet && !icon && <span className={`mx-mode-dot ${planAccent ? 'plan' : ''}`} />}
          {icon}
          <span style={{ minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {selectedOpt?.label || value || placeholder}
          </span>
        </span>
        <ChevronDown size={quiet ? 11 : 13} style={{ flexShrink: 0, opacity: 0.75 }} />
      </button>

      {open && (
        <div
          className={`mx-popover ${placement} ${align}`}
          role="listbox"
          aria-label={ariaLabel}
          style={minMenuWidth ? { minWidth: minMenuWidth } : undefined}
        >
          {options.map((opt, idx) => {
            const active = opt.value === value;
            const isPlanChoice = active && opt.value === 'plan';
            return (
              <button
                key={opt.value}
                type="button"
                role="option"
                aria-selected={active}
                disabled={opt.disabled}
                className={`mx-popover-item ${active ? (isPlanChoice ? 'active-plan' : 'active') : ''} ${idx === hlIndex ? 'highlighted' : ''}`}
                onClick={() => pickOption(opt)}
              >
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <span className={mono ? 'mono' : ''} style={{ fontSize: 12.5, fontWeight: active ? 600 : 500 }}>
                      {opt.label}
                    </span>
                    {opt.badge && (
                      <span
                        className="mono"
                        style={{
                          fontSize: 10,
                          padding: '1px 5px',
                          borderRadius: 6,
                          background: 'var(--mx-mantle)',
                          border: '1px solid var(--mx-hairline)',
                          color: 'var(--mx-subtext)',
                        }}
                      >
                        {opt.badge}
                      </span>
                    )}
                  </div>
                  {opt.description && <div className="mx-popover-desc">{opt.description}</div>}
                </div>
                {active && <Check size={14} style={{ color: isPlanChoice ? 'var(--mx-plan)' : 'var(--mx-accent)', flexShrink: 0, marginTop: 2 }} />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
