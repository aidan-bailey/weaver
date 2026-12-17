import type { AgentSession } from '@/api/agentSessions'
import { agentBadge } from '@/utils/agentSession'

/**
 * What a session's status means to the person looking at it, apart from the word loom or Weaver
 * prints for it: one colour per meaning on every surface (badge, pill, dot, rail).
 */
export type AgentMeaning = 'answer' | 'finished' | 'working' | 'waiting' | 'idle' | 'stalled' | 'unreachable' | 'closing' | 'ended'

/** A Badge colour (components/ui/Badge.tsx); each surface renders a name its own way (AGENT_DOT, the pill classes). */
export type MeaningColor = 'yellow' | 'green' | 'blue' | 'indigo' | 'gray' | 'red'

export const MEANING_COLOR: Record<AgentMeaning, MeaningColor> = {
  answer: 'yellow',
  finished: 'green',
  working: 'blue',
  waiting: 'indigo',
  idle: 'gray',
  stalled: 'gray',
  unreachable: 'red',
  closing: 'gray',
  ended: 'gray',
}

/** A translator; i18next's TFunction fits it. */
type Translate = (key: string) => string

/**
 * sessionMeaning maps a session to its meaning, in agentBadge's order of checks (ended, closing, sync
 * error, starting, then loom's group). Every closing session is `closing` here.
 */
export function sessionMeaning(s: AgentSession): AgentMeaning {
  switch (agentBadge(s)) {
    case 'ended':
      return 'ended'
    case 'closing':
      return 'closing'
    case 'sync_error':
      return 'unreachable'
    case 'starting':
      return 'working'
    case 'needs_you':
      return 'answer'
    case 'done':
      return 'finished'
    case 'working':
      return s.verdict === 'waiting' ? 'waiting' : 'working'
    case 'your_turn':
      return 'idle'
    case 'paused':
      return 'stalled'
  }
}

/** The translation key of each of loom's own status labels (its twelve words for a session). */
export const LOOM_LABEL_KEY: Readonly<Record<string, string>> = {
  'Needs you': 'agent.status.needs_you',
  'Asks you': 'agent.label.asks_you',
  'Flow asks': 'agent.label.flow_asks',
  Done: 'agent.status.done',
  Waiting: 'agent.label.waiting',
  'Your turn': 'agent.status.your_turn',
  'Not started': 'agent.label.not_started',
  Working: 'agent.status.working',
  Loading: 'agent.label.loading',
  Deleting: 'agent.label.deleting',
  Paused: 'agent.status.paused',
  Recoverable: 'agent.label.recoverable',
}

/**
 * sessionWord is the status as a person reads it. An ended, closing, starting or unreachable session
 * says Weaver's own word: loom's label says nothing about those states, and an ended row keeps the last
 * label loom sent. Otherwise loom's label (a known one in its translation, an unknown one as sent), else
 * the badge's word, "Waiting on a job" for a verdict of waiting (an older loom sends no label).
 */
export function sessionWord(s: AgentSession, t: Translate): string {
  const badge = agentBadge(s)
  if (badge === 'ended' || badge === 'closing' || badge === 'sync_error' || badge === 'starting') return t(`agent.status.${badge}`)
  const label = s.status_label
  if (label) {
    const key = Object.hasOwn(LOOM_LABEL_KEY, label) ? LOOM_LABEL_KEY[label] : undefined
    return key ? t(key) : label
  }
  return sessionMeaning(s) === 'waiting' ? t('agent.label.waiting') : t(`agent.status.${badge}`)
}
