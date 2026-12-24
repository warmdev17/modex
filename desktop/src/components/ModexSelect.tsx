import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { ChatGlyph } from './icons/ChatGlyph';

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
  const [resolvedPlacement, setResolvedPlacement] = useState<'up' | 'down'>(placement);
  const [menuStyle, setMenuStyle] = useState<CSSProperties>({
    position: 'fixed',
    top: 0,
    left: 0,
  });
  const rootRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);

  const selectedOpt = options.find((o) => o.value === value);
  const optionsRef = useRef(options);
  optionsRef.current = options;

  useEffect(() => {
    if (!open) return;
    const curOpts = optionsRef.current;
    const idx = Math.max(0, curOpts.findIndex((o) => o.value === value));
    setHlIndex(idx);
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (
        target &&
        !rootRef.current?.contains(target) &&
        !menuRef.current?.contains(target)
      ) {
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
    const onExternalClose = () => setOpen(false);
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('modex:close-popovers', onExternalClose);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('modex:close-popovers', onExternalClose);
    };
  }, [open, value]);

  useLayoutEffect(() => {
    if (!open) return;
    const updatePosition = () => {
      const vw = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1280;
      const vh = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 800;
      const rect = triggerRef.current?.getBoundingClientRect();
      const capW = Math.min(390, Math.max(220, vw - 16));
      if (!rect || (rect.width === 0 && rect.height === 0)) {
        setResolvedPlacement(placement);
        setMenuStyle({
          position: 'fixed',
          left: 0,
          ...(placement === 'up' ? { bottom: 0 } : { top: 0 }),
          minWidth: minMenuWidth ?? 220,
          maxWidth: capW,
          maxHeight: Math.min(420, Math.max(120, vh - 32)),
        });
        return;
      }

      if (rect.bottom < 0 || rect.top > vh) {
        setOpen(false);
        return;
      }

      const estH = Math.min(360, Math.max(120, options.length * 46 + 16));
      const spaceBelow = Math.max(0, vh - rect.bottom - 12);
      const spaceAbove = Math.max(0, rect.top - 12);
      let chosen: 'up' | 'down' = placement;
      if (placement === 'down' && spaceBelow < estH && spaceAbove > spaceBelow) {
        chosen = 'up';
      } else if (placement === 'up' && spaceAbove < estH && spaceBelow > spaceAbove) {
        chosen = 'down';
      }
      const maxHeight = Math.max(120, Math.min(420, chosen === 'up' ? spaceAbove : spaceBelow));
      const menuW = Math.min(Math.max(rect.width, minMenuWidth ?? 220), capW);
      const clampW = Math.min(capW, Math.max(menuW, menuRef.current?.offsetWidth ?? 0));
      const rawLeft = align === 'right' ? rect.right - clampW : rect.left;
      const left = Math.max(8, Math.min(rawLeft, Math.max(8, vw - clampW - 8)));

      setResolvedPlacement(chosen);
      setMenuStyle({
        position: 'fixed',
        left,
        ...(chosen === 'up'
          ? { bottom: Math.max(8, vh - rect.top + 6) }
          : { top: Math.max(8, rect.bottom + 6) }),
        minWidth: menuW,
        maxWidth: capW,
        maxHeight,
      });
    };

    updatePosition();
    const onScroll = (e: Event) => {
      const target = e.target;
      if (menuRef.current && target instanceof Node && menuRef.current.contains(target)) {
        return;
      }
      updatePosition();
    };
    window.addEventListener('resize', updatePosition);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.removeEventListener('resize', updatePosition);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [align, minMenuWidth, open, options.length, placement]);

  const pickOption = (opt: ModexSelectOption | undefined) => {
    if (!opt || opt.disabled) return;
    onChange(opt.value);
    setOpen(false);
  };

  const inModal = open && Boolean(rootRef.current?.closest('.mx-modal-backdrop'));

  const popoverNode = open ? (
    <div
      ref={menuRef}
      className={`mx-popover mx-popover-portal ${inModal ? 'in-modal' : ''} ${resolvedPlacement} ${align}`}
      role="listbox"
      aria-label={ariaLabel}
      style={menuStyle}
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
                      padding: '1px 6px',
                      borderRadius: 'var(--mx-r-pill)',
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
            {active && <ChatGlyph name="check" size={14} style={{ color: isPlanChoice ? 'var(--mx-plan)' : 'var(--mx-accent)', marginTop: 2 }} />}
          </button>
        );
      })}
    </div>
  ) : null;

  return (
    <div ref={rootRef} className={`mx-control-wrap ${className}`}>
      <button
        ref={triggerRef}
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
        <ChatGlyph name="chevronDown" size={quiet ? 11 : 13} style={{ opacity: 0.75 }} />
      </button>

      {popoverNode && (typeof document !== 'undefined' ? createPortal(popoverNode, document.body) : popoverNode)}
    </div>
  );
}
