import {
  Activity,
  AppWindow,
  Archive,
  ArchiveRestore,
  ArrowDown,
  ArrowUp,
  AtSign,
  BookOpen,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Cloud,
  Copy,
  Cpu,
  Ellipsis,
  FileText,
  Folder,
  FolderPlus,
  GitFork,
  Image,
  ListFilter,
  LogOut,
  Mic,
  Monitor,
  Pencil,
  PenTool,
  Plug,
  Plus,
  QrCode,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Smartphone,
  Square,
  SquareMousePointer,
  SquarePen,
  SquareTerminal,
  TextSelect,
  Trash2,
  Undo2,
  User,
  X,
  type LucideIcon,
} from 'lucide-react';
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

const LUCIDE_ICON_MAP: Record<Exclude<ChatIconName, 'stop'>, LucideIcon> = {
  new: SquarePen,
  send: ArrowUp,
  more: Ellipsis,
  close: X,
  modelChoice: Cpu,
  folder: Folder,
  folderPlus: FolderPlus,
  attach: Plus,
  file: FileText,
  image: Image,
  phone: Smartphone,
  computer: Monitor,
  cloud: Cloud,
  skill: BookOpen,
  plugin: Plug,
  chevronRight: ChevronRight,
  chevronDown: ChevronDown,
  down: ArrowDown,
  error: CircleAlert,
  terminal: SquareTerminal,
  settings: SlidersHorizontal,
  activity: Activity,
  archive: Archive,
  restore: ArchiveRestore,
  fork: GitFork,
  delete: Trash2,
  edit: Pencil,
  copy: Copy,
  selectText: TextSelect,
  disconnect: LogOut,
  account: User,
  mic: Mic,
  search: Search,
  filter: ListFilter,
  back: ChevronLeft,
  forward: ChevronRight,
  at: AtSign,
  check: Check,
  refresh: RefreshCw,
  preview: AppWindow,
  annotate: PenTool,
  inspect: SquareMousePointer,
  undo: Undo2,
  qrCode: QrCode,
};

interface ChatGlyphProps {
  name: ChatIconName;
  size?: number;
  strokeWidth?: number;
  className?: string;
  style?: CSSProperties;
  'aria-hidden'?: boolean;
}

export function ChatGlyph({
  name,
  size = 16,
  strokeWidth = 1.8,
  className,
  style,
  'aria-hidden': ariaHidden = true,
}: ChatGlyphProps) {
  if (name === 'stop') {
    return (
      <Square
        size={size}
        strokeWidth={0}
        fill="currentColor"
        aria-hidden={ariaHidden}
        data-chat-glyph={name}
        className={className}
        style={{ flexShrink: 0, ...style }}
      />
    );
  }
  const Icon = LUCIDE_ICON_MAP[name];
  return (
    <Icon
      size={size}
      strokeWidth={strokeWidth}
      aria-hidden={ariaHidden}
      data-chat-glyph={name}
      className={className}
      style={{ flexShrink: 0, ...style }}
    />
  );
}
