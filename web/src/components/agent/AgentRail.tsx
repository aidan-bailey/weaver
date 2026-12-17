import { useState, type ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { AgentMark } from '@/components/agent/AgentMark'
import { CloseAgentIcon } from '@/components/agent/CloseAgentButton'
import { CloseAgentModal } from '@/components/agent/CloseAgentModal'
import { CloseFinishedButton, CloseFinishedModal } from '@/components/agent/CloseFinished'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockActions } from '@/hooks/useDock'
import { useNow } from '@/hooks/useNow'
import { AGENT_CHAT_COLOR, AGENT_CHAT_LABEL, agentChatStatus } from '@/utils/agentChats'
import { paneNamespace, spansNamespaces, type DockItem } from '@/utils/agentDock'
import { AGENT_BADGE_COLOR, agentBadge, canCloseAgent, finishedAgents } from '@/utils/agentSession'
import { currentEntryKey, railEntries, railGroups, workspacePath, type RailEntry, type RailGroup } from '@/utils/agentWorkspace'
import { getLocalizedError } from '@/utils/apiError'
import { chatWait, sessionWait, waitedFor, type Wait } from '@/utils/needsYou'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { AGENT_DOT, CLOSE_FINISHED_TEXT_CLASS } from './styles'

/** The heading of each group of rows. */
const GROUP_LABEL: Record<RailGroup, string> = {
  answer: 'assistant.list.answer',
  review: 'assistant.list.review',
  other: 'assistant.list.agents',
}

/** How often the waits' durations are read again. */
const CLOCK_TICK_MS = 30_000

/** What a waiting row adds under its title: what is asked (or that an approval waits), then for how long; no time when unknown, nothing when neither is. */
function WaitLines({ wait, now }: { wait: Wait; now: number }): ReactElement | null {
  const { t } = useTranslation()
  const reason = wait.approval ? t('feed.chat.approval') : wait.reason
  const when = waitedFor(wait.since, now)
  if (reason === '' && when === null) return null
  const key = wait.kind === 'answer' ? 'feed.needsYou.waiting' : 'agent.wait.finished'
  return (
    <span data-testid="agent-rail-wait" className={`block space-y-0.5 text-xs ${MUTED}`}>
      {reason !== '' && <span className="line-clamp-2 block break-words">{reason}</span>}
      {when !== null && <span className="block truncate">{t(key, { when })}</span>}
    </span>
  )
}

interface AgentRailProps {
  /** The user's agents in the order to list them; undefined while they load. */
  rows: MyAgentSession[] | undefined
  /** The user's agent chats in the order to list them; undefined while they load. */
  chats: AssistantTab[] | undefined
  /** Whether loom's list is on: it picks the empty text, and a rail without it says no chats are open. */
  loom: boolean
  /** The loom list's load error, shown above the entries, or alone while there are none. */
  error: unknown
  /** The item the workspace shows; its row is marked current. */
  current: DockItem | null
  /** The page sets the rail's width and its visibility on a narrow screen. */
  className?: string
}

/** The user's agents (loom sessions and agent chats) as a column of rows, each linking to the workspace with that item selected. */
export function AgentRail({ rows, chats, loom, error, current, className = '' }: AgentRailProps): ReactElement {
  const { t } = useTranslation()
  const { namespaces, activeNamespace } = useNamespaceContext()
  const { showChat } = useDockActions()
  // The rail owns its one close dialog, not the row or a group's heading: a row whose group changes (working to
  // answer, answer to review) is a new element in another list, a group can empty, and a dialog inside either would
  // go with it. One state, so the row's confirm and the bulk close are never open together.
  const [dialog, setDialog] = useState<
    { kind: 'agent'; projectKey: string; itemNumber: number; namespace: string } | { kind: 'finished'; agents: MyAgentSession[] } | null
  >(null)
  const now = useNow(CLOCK_TICK_MS)
  const entries = railEntries(rows ?? [], chats ?? [])
  const currentKey = currentEntryKey(entries, current)
  const labelled = spansNamespaces(entries.map((e) => ({ namespace_slug: e.item.namespace })))
  const yourAgents = t('agentDock.yourAgents')
  const loading = (rows === undefined && !error) || chats === undefined
  const loomError = !rows && !!error
  const errorLine = (
    <p className={`px-3 py-2 text-sm ${ERROR_TEXT}`} role="alert">
      {getLocalizedError(error, t, 'agentDock.loadFailed')}
    </p>
  )

  const renderEntry = (entry: RailEntry): ReactElement => {
    const isCurrent = entry.key === currentKey
    // pr-9 on a row with a close control leaves its corner clear of the title.
    const linkClass = (closable: boolean) => `block space-y-0.5 rounded-md py-2 pl-3 text-sm ${closable ? 'pr-9' : 'pr-3'} ${
      isCurrent
        ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:ring-indigo-700'
        : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
    }`
    if (entry.kind === 'chat') {
      const { tab } = entry
      const item = tab.item!
      const status = agentChatStatus(tab)
      const wait = chatWait(tab)
      const namespace = namespaces.find((ns) => ns.slug === item.namespace)
      return (
        <li key={entry.key}>
          <Link
            to={workspacePath(entry.item)}
            onClick={() => showChat(entry.item, tab.agent.key)}
            aria-current={isCurrent ? 'true' : undefined}
            data-testid="agent-workspace-chat-row"
            className={linkClass(false)}
          >
            <span className="flex items-center gap-1.5 text-xs">
              <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${AGENT_DOT[AGENT_CHAT_COLOR[status]]}`} />
              <span className="font-mono font-medium">{item.display_id}</span>
              <span className={MUTED}>{t(AGENT_CHAT_LABEL[status])}</span>
            </span>
            <span className="line-clamp-2 block break-words font-medium">{item.title}</span>
            <AgentMark agent={tab.agent} className={`text-xs ${MUTED}`} />
            {wait && <WaitLines wait={wait} now={now} />}
            {labelled &&
              (namespace ? (
                <NamespaceBadge slug={namespace.slug} name={namespace.display_name} icon={namespace.icon} color={namespace.color} />
              ) : (
                <span className={`block truncate text-xs ${MUTED}`}>{item.namespace}</span>
              ))}
          </Link>
        </li>
      )
    }
    const { row } = entry
    const badge = agentBadge(row)
    const wait = sessionWait(row)
    const namespace = namespaces.find((ns) => ns.slug === row.namespace_slug)
    const displayId = `${row.project_key}-${row.item_number}`
    const closable = canCloseAgent(row, row.can_answer)
    return (
      <li key={entry.key} className="group/railrow relative">
        <Link
          to={workspacePath(entry.item)}
          aria-current={isCurrent ? 'true' : undefined}
          data-testid="agent-workspace-row"
          className={linkClass(closable)}
        >
          <span className="flex items-center gap-1.5 text-xs">
            <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${AGENT_DOT[AGENT_BADGE_COLOR[badge]]}`} />
            <span className="font-mono font-medium">{displayId}</span>
            <span className={MUTED}>{t(`agent.status.${badge}`)}</span>
          </span>
          <span className="line-clamp-2 block break-words font-medium">{row.item_title}</span>
          {row.agent && <AgentMark agent={row.agent} className={`text-xs ${MUTED}`} />}
          {wait && <WaitLines wait={wait} now={now} />}
          {labelled &&
            (namespace ? (
              <NamespaceBadge slug={namespace.slug} name={row.namespace_name} icon={namespace.icon} color={namespace.color} />
            ) : (
              <span className={`block truncate text-xs ${MUTED}`}>{row.namespace_name}</span>
            ))}
        </Link>
        {closable && (
          // A sibling of the link, so a click on it never follows the row's link; shown on hover and on focus
          // anywhere in the row, and always for the current row.
          <CloseAgentIcon
            displayId={displayId}
            onClick={() => setDialog({ kind: 'agent', projectKey: row.project_key, itemNumber: row.item_number, namespace: row.namespace_slug })}
            className={`absolute right-1.5 top-1.5 group-hover/railrow:opacity-100 group-focus-within/railrow:opacity-100 ${isCurrent ? 'opacity-100' : 'can-hover:opacity-0'}`}
          />
        )}
      </li>
    )
  }

  return (
    <nav aria-label={yourAgents} className={`min-h-0 flex-col ${BORDER} ${className}`}>
      <h2 className="px-3 pb-2 text-sm font-semibold text-gray-900 dark:text-gray-100">{yourAgents}</h2>
      {entries.length === 0 ? (
        loading ? (
          <div className="flex justify-center py-4">
            <Spinner />
          </div>
        ) : loomError ? (
          errorLine
        ) : (
          <p className={`px-3 py-2 text-sm ${MUTED}`}>{t(loom ? 'agentDock.empty' : 'agentWorkspace.noChats')}</p>
        )
      ) : (
        <>
          {loomError && errorLine}
          <div data-testid="agent-rail-scroll" className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain">
            {railGroups(entries).map(({ group, entries: inGroup }) => {
              const labelId = `agent-rail-${group}`
              return (
                <div key={group} role="group" aria-labelledby={labelId} data-testid="agent-rail-group">
                  {/* Wraps rather than widens: in a narrow rail the button goes under the name. */}
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 px-3 pb-1">
                    <h3 id={labelId} className={`text-[11px] font-semibold uppercase tracking-wide ${MUTED}`}>
                      {t(GROUP_LABEL[group])}
                    </h3>
                    {/* Only the button: the rail holds the dialog, which a group that empties must not take with it. */}
                    {group === 'review' && (
                      <CloseFinishedButton
                        agents={finishedAgents(rows)}
                        className={`ml-auto ${CLOSE_FINISHED_TEXT_CLASS}`}
                        onOpen={(agents) => setDialog({ kind: 'finished', agents })}
                      />
                    )}
                  </div>
                  <ul className="space-y-1">{inGroup.map((entry) => renderEntry(entry))}</ul>
                </div>
              )
            })}
          </div>
        </>
      )}
      {dialog?.kind === 'agent' && (
        <CloseAgentModal
          projectKey={dialog.projectKey}
          itemNumber={dialog.itemNumber}
          namespace={paneNamespace(dialog.namespace, activeNamespace?.slug)}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === 'finished' && <CloseFinishedModal agents={dialog.agents} onClose={() => setDialog(null)} />}
    </nav>
  )
}
