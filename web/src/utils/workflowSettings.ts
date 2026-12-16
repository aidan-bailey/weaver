// The two agent settings of a workflow (whether agent sessions move its items,
// and the status a merged pull request moves them to), and the notices a pull
// request's merge shows for the items it moved. Pure: it imports types and
// pure helpers only, so Vitest can load it without the API client.
import type { Notice } from '@/api/loomTypes'
import type { ItemMove } from '@/api/pullRequests'
import type { FormatTime } from './localTime'
import { formatTransitionWarning, transitionActionWarnings, type TranslateFn } from './transitionWarnings'
import { statusText } from './workflowStatus'

/** The merged status to keep after the form's statuses changed: '' when it is no longer one of them. */
export function keptMergedStatus(merged: string, statusNames: string[]): string {
  return statusNames.includes(merged) ? merged : ''
}

/**
 * The two settings as a save sends them: always both, so that false and '' reach the server. The editors
 * send an absent field as "keep what is stored", so leaving one out would make a saved setting impossible to remove.
 */
export function agentSettingsInput(
  agentMovesItems: boolean,
  merged: string,
): { agent_moves_items: boolean; merged_status: string } {
  return { agent_moves_items: agentMovesItems, merged_status: merged }
}

/** One line per item the merge did not move, and per action warning, for the pull request page. */
export function itemMoveNotices(moves: ItemMove[], t: TranslateFn, formatTime: FormatTime): Notice[] {
  const notices: Notice[] = []
  for (const move of moves) {
    if (!move.moved) {
      // An item that could not be read has no status to name.
      let text: string
      if (move.status === '') {
        text = t('pullRequests.merge.itemNotMovedAnywhere', { item: move.item })
      } else {
        const params = { item: move.item, status: statusText(t, move.status, move.status_name) }
        text = t(move.reason === 'no_transition' ? 'pullRequests.merge.itemNotMovedNoTransition' : 'pullRequests.merge.itemNotMoved', params)
      }
      notices.push({ text, error: true, at: '' })
    }
    for (const warning of transitionActionWarnings(move.warnings)) {
      notices.push({ text: formatTransitionWarning(warning, t, formatTime, move.item), error: true, at: '' })
    }
  }
  return notices
}

/**
 * The workflow a project falls back to when it has no default of its own: the built-in Task Workflow; else the
 * first built-in whose agent sessions do not move items; else the first built-in. It mirrors the server's rule, which
 * keeps a project that never chose a workflow from silently getting the Superpowers one (built-ins list by name).
 */
export function pickDefaultWorkflow<T extends { name: string; is_default: boolean; agent_moves_items: boolean }>(
  workflows: T[],
): T | undefined {
  const builtIn = workflows.filter((w) => w.is_default)
  return builtIn.find((w) => w.name === 'Task Workflow') ?? builtIn.find((w) => !w.agent_moves_items) ?? builtIn[0]
}
