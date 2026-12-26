import { sanitizeSingleLine } from './parsers';
import type { ChatMessage, ToolEvent } from './types';

export interface TranscriptExportInput {
  title?: string;
  agent?: string;
  workspace?: string;
  exportedAt?: Date | string | number;
  messages: ChatMessage[];
}

function formatExportTimestamp(value?: Date | string | number): string {
  if (value instanceof Date) {
    return Number.isNaN(value.getTime()) ? new Date().toISOString() : value.toISOString();
  }
  if (typeof value === 'number' && Number.isFinite(value)) {
    const dt = new Date(value);
    return Number.isNaN(dt.getTime()) ? new Date().toISOString() : dt.toISOString();
  }
  if (typeof value === 'string' && value.trim()) {
    return sanitizeSingleLine(value);
  }
  return new Date().toISOString();
}

function formatRoleHeading(role: ChatMessage['role']): string {
  switch (role) {
    case 'user':
      return '## User';
    case 'assistant':
      return '## Assistant';
    case 'error':
      return '## Error';
    case 'system':
      return '## System';
  }
}

function formatToolBullet(tool: ToolEvent): string {
  const title = sanitizeSingleLine(tool.title) || tool.kind;
  const exitSuffix =
    typeof tool.exitCode === 'number' && tool.exitCode !== 0 ? ` (exit ${tool.exitCode})` : '';
  return `- [${tool.status}] **${tool.kind}** — \`${title.replace(/`/g, "'")}\`${exitSuffix}`;
}

export function formatTranscriptMarkdown({
  title,
  agent,
  workspace,
  exportedAt,
  messages,
}: TranscriptExportInput): string {
  const safeTitle = sanitizeSingleLine(title ?? '') || 'Modex Conversation';
  const safeAgent = sanitizeSingleLine(agent ?? '');
  const safeWorkspace = sanitizeSingleLine(workspace ?? '');
  const isoExported = formatExportTimestamp(exportedAt);

  const lines: string[] = [`# ${safeTitle}`, ''];
  if (safeAgent) {
    lines.push(`- **Agent:** ${safeAgent}`);
  }
  if (safeWorkspace) {
    lines.push(`- **Workspace:** \`${safeWorkspace.replace(/`/g, "'")}\``);
  }
  lines.push(`- **Exported:** ${isoExported}`);
  lines.push('', '---');

  for (const msg of messages) {
    const body = msg.text.trimEnd();
    const hasAttachments = msg.attachments.length > 0;
    const hasTools = msg.tools.length > 0;
    if (!body.trim() && !hasAttachments && !hasTools) {
      continue;
    }

    lines.push('', formatRoleHeading(msg.role), '');

    if (hasAttachments) {
      const attNames = msg.attachments
        .map((att) => sanitizeSingleLine(att.name || att.path) || 'attachment')
        .map((name) => `\`${name.replace(/`/g, "'")}\``)
        .join(', ');
      lines.push(`**Attachments:** ${attNames}`, '');
    }

    if (hasTools) {
      lines.push('<details>');
      lines.push(`<summary>Tools (${msg.tools.length})</summary>`);
      lines.push('');
      for (const tool of msg.tools) {
        lines.push(formatToolBullet(tool));
      }
      lines.push('');
      lines.push('</details>');
      if (body.trim()) {
        lines.push('');
      }
    }

    if (body.trim()) {
      lines.push(body);
    }
  }

  return `${lines.join('\n')}\n`;
}

const WINDOWS_RESERVED_NAME_RE = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i;

export function sanitizeMarkdownFilename(rawName: string): string {
  const base = rawName
    .replace(/[\u0000-\u001F\u007F]/g, '')
    .replace(/[\\/]+/g, '-')
    .replace(/\.\.+/g, '.')
    .replace(/[:*?"<>|]+/g, '')
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^[.\-_]+|[.\-_]+$/g, '');
  const withoutExt = base.replace(/\.md$/i, '').replace(/^[.\-_]+|[.\-_]+$/g, '');
  const stem = withoutExt && withoutExt.replace(/\./g, '') !== '' ? withoutExt : 'conversation';
  const guarded = WINDOWS_RESERVED_NAME_RE.test(stem) ? `chat-${stem}` : stem;
  const clamped = guarded.slice(0, 80).replace(/[.\-_]+$/g, '') || 'conversation';
  return `${clamped}.md`;
}

export function buildTranscriptFilename(title?: string, exportedAt?: Date | string | number): string {
  const safeTitle = sanitizeSingleLine(title ?? '') || 'conversation';
  const datePart = formatExportTimestamp(exportedAt).slice(0, 10);
  const stamp = /^\d{4}-\d{2}-\d{2}$/.test(datePart) ? `-${datePart}` : '';
  return sanitizeMarkdownFilename(`${safeTitle}${stamp}.md`);
}

export function downloadTranscriptMarkdown(filename: string, content: string): string {
  const safeName = sanitizeMarkdownFilename(filename);
  const blob = new Blob([content], { type: 'text/markdown;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = safeName;
  anchor.style.display = 'none';
  try {
    document.body.appendChild(anchor);
    anchor.click();
  } finally {
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  return safeName;
}
