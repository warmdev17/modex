import type { CSSProperties } from 'react';

export const CHAT_ICON_NAMES = [
  'new',
  'send',
  'more',
  'close',
  'modelChoice',
  'folder',
  'folderPlus',
  'attach',
  'file',
  'image',
  'phone',
  'computer',
  'cloud',
  'skill',
  'plugin',
  'chevronRight',
  'chevronDown',
  'down',
  'stop',
  'error',
  'terminal',
  'settings',
  'activity',
  'archive',
  'restore',
  'fork',
  'delete',
  'edit',
  'copy',
  'selectText',
  'disconnect',
  'account',
  'mic',
  'search',
  'filter',
  'back',
  'forward',
  'at',
  'check',
  'refresh',
  'preview',
  'annotate',
  'inspect',
  'undo',
  'qrCode',
] as const;

export type ChatIconName = (typeof CHAT_ICON_NAMES)[number];

interface ChatGlyphProps {
  name: ChatIconName;
  size?: number;
  strokeWidth?: number;
  className?: string;
  style?: CSSProperties;
  'aria-hidden'?: boolean;
}

function renderGlyphShape(name: ChatIconName, strokeWidth: number) {
  switch (name) {
    case 'back':
      return <path d="M15 5L8 12L15 19" />;
    case 'forward':
      return <path d="M9 5L16 12L9 19" />;
    case 'new':
      return (
        <>
          <path d="M10 4H5L4 5V19L5 20H19L20 19V14" />
          <path d="M10 14L14 13L21 6L18 3L11 10L10 14Z" />
          <path d="M16 5L19 8" />
        </>
      );
    case 'send':
      return (
        <>
          <path d="M12 19V5" />
          <path d="M6 11L12 5L18 11" />
        </>
      );
    case 'chevronRight':
      return <path d="M9 6L15 12L9 18" />;
    case 'chevronDown':
      return <path d="M6 9L12 15L18 9" />;
    case 'down':
      return (
        <>
          <path d="M12 5V19" />
          <path d="M6 13L12 19L18 13" />
        </>
      );
    case 'stop':
      return <rect x={6.5} y={6.5} width={11} height={11} rx={2} fill="currentColor" stroke="none" />;
    case 'error':
      return (
        <>
          <circle cx={12} cy={12} r={9.5} />
          <path d="M12 7V12" />
          <circle cx={12} cy={16} r={1.1} fill="currentColor" stroke="none" />
        </>
      );
    case 'close':
      return (
        <>
          <path d="M6 6L18 18" />
          <path d="M18 6L6 18" />
        </>
      );
    case 'more':
      return (
        <>
          <circle cx={6} cy={12} r={1.4} fill="currentColor" stroke="none" />
          <circle cx={12} cy={12} r={1.4} fill="currentColor" stroke="none" />
          <circle cx={18} cy={12} r={1.4} fill="currentColor" stroke="none" />
        </>
      );
    case 'folder':
      return <path d="M3 7V19H21V8H11L9 5H3V7Z" />;
    case 'folderPlus':
      return (
        <>
          <path d="M3 7V19H21V8H11L9 5H3V7Z" />
          <path d="M9.3 13.5H14.7" />
          <path d="M12 10.8V16.2" />
        </>
      );
    case 'plugin':
      return (
        <>
          <path d="M8 3V8" />
          <path d="M16 3V8" />
          <path d="M5 8H19V13L15 17H9L5 13V8Z" />
          <path d="M12 17V22" />
        </>
      );
    case 'skill':
      return (
        <>
          <path d="M4 4H10L12 6L14 4H20V19H14L12 21L10 19H4V4Z" />
          <path d="M12 6V21" />
        </>
      );
    case 'activity':
      return <path d="M3 12H7L10 5L14 19L17 12H21" />;
    case 'terminal':
      return (
        <>
          <rect x={3} y={4} width={18} height={16} />
          <path d="M7 8L11 12L7 16" />
          <path d="M13 16H17" />
        </>
      );
    case 'settings':
      return (
        <>
          <path d="M4 6H8" />
          <path d="M12 6H20" />
          <circle cx={10} cy={6} r={2} />
          <path d="M4 12H14" />
          <path d="M18 12H20" />
          <circle cx={16} cy={12} r={2} />
          <path d="M4 18H6" />
          <path d="M10 18H20" />
          <circle cx={8} cy={18} r={2} />
        </>
      );
    case 'modelChoice':
      return (
        <>
          <rect x={6} y={6} width={12} height={12} />
          <path d="M9 3V6M12 3V6M15 3V6" />
          <path d="M9 18V21M12 18V21M15 18V21" />
          <path d="M3 9H6M3 12H6M3 15H6" />
          <path d="M18 9H21M18 12H21M18 15H21" />
        </>
      );
    case 'attach':
      return (
        <>
          <path d="M5 12H19" />
          <path d="M12 5V19" />
        </>
      );
    case 'file':
      return (
        <>
          <path d="M5 3H14L19 8V21H5V3Z" />
          <path d="M14 3V8H19" />
        </>
      );
    case 'image':
      return (
        <>
          <rect x={3} y={4} width={18} height={16} />
          <path d="M3 17L9 11L15 17" />
          <path d="M13 15L17 11L21 15" />
          <circle cx={16} cy={8} r={1.5} fill="currentColor" stroke="none" />
        </>
      );
    case 'phone':
      return (
        <>
          <rect x={7} y={3} width={10} height={18} />
          <path d="M11 18H13" />
        </>
      );
    case 'computer':
      return (
        <>
          <rect x={3} y={4} width={18} height={12} />
          <path d="M12 16V21" />
          <path d="M8 21H16" />
        </>
      );
    case 'cloud':
      return (
        <path d="M6.5 18.5C3.5 18.5 2 16.3 2 14C2 11.7 3.8 9.9 6.2 9.7C7.1 6.6 9.9 4.8 13 5.2C16 5.6 18.2 8 18.5 10.8C20.6 11.2 22 12.8 22 14.7C22 16.9 20.2 18.5 17.8 18.5Z" />
      );
    case 'archive':
      return (
        <>
          <path d="M3 4H21" />
          <path d="M4 7H20" />
          <path d="M5 7L6 20H18L19 7" />
          <path d="M10 11H14" />
        </>
      );
    case 'restore':
      return (
        <>
          <path d="M3 4H21" />
          <path d="M4 7H20" />
          <path d="M5 7L6 20H18L19 7" />
          <path d="M12 16V10" />
          <path d="M9 13L12 10L15 13" />
        </>
      );
    case 'fork':
      return (
        <>
          <path d="M7 4V9L12 14" />
          <path d="M17 4V8L12 13V20" />
          <circle cx={7} cy={4} r={1.7} fill="currentColor" stroke="none" />
          <circle cx={17} cy={4} r={1.7} fill="currentColor" stroke="none" />
          <circle cx={12} cy={20} r={1.7} fill="currentColor" stroke="none" />
        </>
      );
    case 'delete':
      return (
        <>
          <path d="M5 7H19" />
          <path d="M8 7V20H16V7" />
          <path d="M9 4H15" />
          <path d="M11 10V17" />
          <path d="M13 10V17" />
        </>
      );
    case 'edit':
      return (
        <>
          <path d="M5 19L9 18L20 7L17 4L6 15L5 19Z" />
          <path d="M15 6L18 9" />
        </>
      );
    case 'copy':
      return (
        <>
          <rect x={8} y={7} width={12} height={13} />
          <path d="M4 16V4H16" />
        </>
      );
    case 'selectText':
      return (
        <>
          <path d="M5 4V20M5 4H8M5 20H8" />
          <path d="M19 4V20M16 4H19M16 20H19" />
          <path d="M9 8H15M9 12H15M9 16H15" />
        </>
      );
    case 'disconnect':
      return (
        <>
          <path d="M11 4H4V20H11" />
          <path d="M12 12H21" />
          <path d="M17 8L21 12L17 16" />
        </>
      );
    case 'account':
      return (
        <>
          <circle cx={12} cy={8} r={3.6} />
          <path d="M4.76 18.08A7.5 5.5 0 0 1 19.24 18.08" />
        </>
      );
    case 'mic':
      return (
        <>
          <rect x={9} y={3.5} width={6} height={10.5} rx={3} />
          <path d="M18.5 12.75A6.5 4.75 0 0 1 5.5 12.75" />
          <path d="M12 17.5V21" />
          <path d="M8.5 21H15.5" />
        </>
      );
    case 'search':
      return (
        <>
          <circle cx={10.5} cy={10.5} r={6.5} />
          <path d="M15.5 15.5L20.5 20.5" />
        </>
      );
    case 'filter':
      return (
        <>
          <path d="M4 6H20" />
          <path d="M7 12H17" />
          <path d="M10 18H14" />
        </>
      );
    case 'at':
      return (
        <g strokeWidth={Math.max(1.2, strokeWidth - 0.1)}>
          <circle cx={12} cy={12} r={3.4} />
          <path d="M18.55 16.59A8 8 0 1 1 18.93 8" />
          <path d="M15.4 9V14" />
          <path d="M20 13.6A2.3 2.1 0 0 1 15.71 14.65" />
        </g>
      );
    case 'check':
      return <path d="M5 12.5L10 17.5L19.5 7" />;
    case 'refresh':
      return (
        <>
          <path d="M18.58 14.39A7 7 0 1 1 17.73 7.98L18.6 8.6" />
          <path d="M18.6 4.6V8.6H14.6" />
        </>
      );
    case 'preview':
      return (
        <>
          <rect x={3} y={4} width={18} height={16} rx={2.5} />
          <path d="M3 9H21" />
          <circle cx={6.2} cy={6.5} r={1} fill="currentColor" stroke="none" />
          <circle cx={9.2} cy={6.5} r={1} fill="currentColor" stroke="none" />
          <path d="M10.2 12L15.2 14.5L10.2 17Z" fill="currentColor" stroke="none" />
        </>
      );
    case 'annotate':
      return (
        <>
          <circle cx={11.5} cy={12.5} r={7.5} />
          <path d="M13.5 10.5L19.5 4.5" />
          <path d="M16.5 4.5H19.5V7.5" />
        </>
      );
    case 'inspect':
      return (
        <>
          <path d="M4 8V4H8" />
          <path d="M16 4H20V8" />
          <path d="M4 16V20H8" />
          <path d="M11 10L19 13.5L15.2 15.2L13.5 19Z" fill="currentColor" stroke="none" />
        </>
      );
    case 'undo':
      return (
        <>
          <path d="M9 9H14.5C18.5 9 20 11.5 20 14.5C20 17.5 17.5 19 14.5 19H8" />
          <path d="M9 9L12.5 5.5" />
          <path d="M9 9L12.5 12.5" />
        </>
      );
    case 'qrCode':
      return (
        <>
          <g strokeWidth={Math.max(1.2, strokeWidth - 0.2)}>
            <rect x={4} y={4} width={6.5} height={6.5} rx={1} />
            <rect x={6.5} y={6.5} width={1.6} height={1.6} fill="currentColor" stroke="none" />
            <rect x={13.5} y={4} width={6.5} height={6.5} rx={1} />
            <rect x={16} y={6.5} width={1.6} height={1.6} fill="currentColor" stroke="none" />
            <rect x={4} y={13.5} width={6.5} height={6.5} rx={1} />
            <rect x={6.5} y={16} width={1.6} height={1.6} fill="currentColor" stroke="none" />
          </g>
          <path d="M13.8 14H16.5" />
          <path d="M19.2 14V16.5" />
          <path d="M14 17.2V20" />
          <path d="M16.8 17.2H19.8" />
          <path d="M17 20H19.8" />
        </>
      );
  }
}

export function ChatGlyph({
  name,
  size = 16,
  strokeWidth = 1.8,
  className,
  style,
  'aria-hidden': ariaHidden = true,
}: ChatGlyphProps) {
  return (
    <svg
      viewBox="0 0 24 24"
      width={size}
      height={size}
      fill="none"
      stroke="currentColor"
      strokeWidth={strokeWidth}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden={ariaHidden}
      data-chat-glyph={name}
      className={className}
      style={{ flexShrink: 0, ...style }}
    >
      {renderGlyphShape(name, strokeWidth)}
    </svg>
  );
}
