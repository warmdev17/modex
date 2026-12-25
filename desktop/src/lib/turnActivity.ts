import type { Dict } from '../i18n/strings';
import type { ChatMessage, ToolEvent } from './types';

export interface ActiveTurnState {
  activeMessageIds: Set<string>;
  activeTools: ToolEvent[];
  liveTitle: string;
}

export interface TurnActivityHeadline {
  leadKind: ToolEvent['kind'];
  headline: string;
  failedCount: number;
}

export function extractActiveTurnState(messages: ChatMessage[], isBusy: boolean): ActiveTurnState {
  if (!isBusy || messages.length === 0) {
    return { activeMessageIds: new Set<string>(), activeTools: [], liveTitle: '' };
  }

  let lastUserIdx = -1;
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === 'user') {
      lastUserIdx = i;
      break;
    }
  }

  const activeMessageIds = new Set<string>();
  const activeTools: ToolEvent[] = [];

  for (let i = 0; i < messages.length; i++) {
    const msg = messages[i];
    if (msg.role !== 'assistant') continue;
    const isTrailingAfterUser = i > lastUserIdx;
    if (isTrailingAfterUser || msg.streaming) {
      activeMessageIds.add(msg.id);
      if (msg.tools.length > 0) {
        activeTools.push(...msg.tools);
      }
    }
  }

  const runningTool = [...activeTools].reverse().find((tl) => tl.status === 'running');
  const latestTool = activeTools[activeTools.length - 1];
  const liveTitle = (runningTool?.title || latestTool?.title || '').trim();

  return { activeMessageIds, activeTools, liveTitle };
}

export function formatTurnActivityHeadline(tools: ToolEvent[], t: Dict): TurnActivityHeadline {
  const failedCount = tools.filter((x) => x.status === 'failed').length;
  const work = tools.filter((x) => x.kind !== 'thought');
  if (work.length === 0) {
    const fallback = t.thoughtLabel;
    if (tools.length <= 1) {
      return {
        leadKind: 'thought',
        headline: tools[0]?.title?.trim() || fallback,
        failedCount,
      };
    }
    const lastTitle = tools[tools.length - 1]?.title?.trim();
    return {
      leadKind: 'thought',
      headline: lastTitle || `${tools.length} ${fallback.toLowerCase()}`,
      failedCount,
    };
  }
  if (work.length === 1) {
    const only = work[0];
    return {
      leadKind: only.kind,
      headline: only.title?.trim() || only.kind,
      failedCount,
    };
  }
  const lead =
    work.find((x) => x.status === 'failed') ||
    work.find((x) => x.status === 'running') ||
    work[0];
  return {
    leadKind: lead.kind,
    headline: `${lead.title?.trim() || lead.kind} · +${work.length - 1}`,
    failedCount,
  };
}
