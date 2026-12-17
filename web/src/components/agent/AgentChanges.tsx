import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSessionPullRequest } from '@/api/agentSessions'
import { PatchFileList } from '@/components/diff/PatchFileList'
import { OpenPullRequestModal } from '@/components/pullRequests/OpenPullRequestModal'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentCanManage } from '@/hooks/useAgentCanManage'
import { useAgentDiff } from '@/hooks/useAgentSession'
import {
  diffReadDue,
  patchScope,
  patchTotals,
  type DiffSignal,
} from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { landable, landOffered, landWaitsFor, reviewedHead, type LandBlock, type LandState } from '@/utils/agentLand'
import { openPullOffered } from '@/utils/agentPullRequest'
import { toUrlSegment } from '@/utils/namespaceUrl'
import { pushStatus, type BranchFacts, type PushState } from '@/utils/agentPush'
import { getLocalizedError } from '@/utils/apiError'
import { initialOpenKeys } from '@/utils/patchKeys'
import { AgentLandOutcome } from './AgentLandOutcome'
import { AgentPushOutcome } from './AgentPushOutcome'
import { AgentPushStatus } from './AgentPushStatus'
import { AgentPullRequestLink } from './AgentWhereabouts'
import { ChangeCounts } from '@/components/ui/ChangeCounts'
import { LandAgentModal } from './LandAgentModal'
import { PushAgentModal } from './PushAgentModal'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'

/** The open files of a patch that hasn't seeded them: one Set, so the list's prop keeps its identity across renders. */
const NO_OPEN_FILES: Set<string> = new Set()

/**
 * The Changes tab's body: what the session hasn't committed, on the head it sits on (an older loom's answer is its whole
 * change against the base commit), as a file list, each file a fold that opens to its hunks; then the push status from
 * loom's push state, with Land beside it. A loom without push state keeps the Push button and its dialog beside Land.
 * It reads while mounted (see `useAgentDiff`) and reads again when `signal` says the diff changed. The open files are
 * the parent's (`open`, null until seeded), so they survive this body's remounts and reset when it resets them on an
 * item switch; mount this under a `key` of the item. Every path and line is a React text child.
 */
export function AgentChanges({
  item,
  signal,
  open,
  onOpenChange,
  closing,
  land,
  onLand,
  working,
  landBlock,
  branch,
  push,
  onPush,
  facts,
  sessionId,
  pullRequest,
  itemTitle,
}: {
  item: DockItem
  signal: DiffSignal
  open: Set<string> | null
  onOpenChange: (open: Set<string>) => void
  /** The session is being closed: nothing lands then. */
  closing: boolean
  land: LandState
  /** Lands at the reviewed head (null: none sent); settles when the land does. */
  onLand: (head: string | null) => Promise<void>
  /** The agent's turn is on (working, or paused on a question): loom accepts a push mid-turn and would commit work in progress, so Weaver offers Push only between turns. */
  working: boolean
  /** Why loom would refuse a land now (`landBlock`): Land shows disabled with the reason. Null when nothing blocks it. */
  landBlock: LandBlock | null
  /** The session's branch, for the push's outcome line; empty when loom names none. */
  branch: string
  push: PushState
  /** Pushes the session's branch to origin; settles when the push does. */
  onPush: () => Promise<void>
  /** The session's branch head, commits ahead and push state, as loom reports them. */
  facts: BranchFacts
  /** The session's row ID; null when there is none, so there is nothing to open a pull request from. */
  sessionId: string | null
  /** The session's pull request (its open one, else its newest of any state), or null. */
  pullRequest: AgentSessionPullRequest | null
  /** The item's title, which the Open pull request dialog starts its title from. */
  itemTitle: string
}) {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const { data, error, isFetching, refetch } = useAgentDiff(item.projectKey, item.itemNumber, ns)
  const { canManage, roleKnown } = useAgentCanManage(item.projectKey, ns)
  // The land being confirmed, with the head of the diff on screen when the button was clicked and whether that diff
  // was the uncommitted view.
  const [confirm, setConfirm] = useState<{ head: string | null; uncommittedView: boolean } | null>(null)
  const [pushConfirm, setPushConfirm] = useState(false)
  const [openingPull, setOpeningPull] = useState(false)
  // A land and a push both move the session's repository, so one runs at a time.
  const busy = land.running || push.running

  const { status, added, removed, head } = signal
  const last = useRef<DiffSignal | null>(null)
  useEffect(() => {
    const next: DiffSignal = { status, added, removed, head }
    if (diffReadDue(last.current, next)) void refetch()
    last.current = next
  }, [status, added, removed, head, refetch])

  // The open files: null until the first patch arrives, seeded from it once (even an empty one), then kept by key (`patchFileKeys`).
  // Until the seed is stored above, this render draws from it, so there is no flash of closed folds.
  const effective = open ?? (data ? initialOpenKeys(data.files ?? []) : null)
  const seed = open === null && data ? effective : null
  useEffect(() => {
    if (seed) onOpenChange(seed)
  }, [seed, onOpenChange])

  // Whatever the diff query is doing, the last land's and push's outcomes show: they are the page's, not the diff's.
  const outcome = (
    <>
      {land.outcome && <AgentLandOutcome outcome={land.outcome} />}
      {push.outcome && <AgentPushOutcome outcome={push.outcome} branch={branch} quiet={facts.push !== null} />}
    </>
  )

  if (!data) {
    return (
      <div className="space-y-2">
        {outcome}
        {error && !isFetching ? (
          <p role="alert" className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agentChanges.loadFailed')}</p>
        ) : (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        )}
      </div>
    )
  }

  const files = data.files ?? []
  const totals = patchTotals(data.files)
  const toggle = (key: string) => {
    const next = new Set(effective)
    if (!next.delete(key)) next.add(key)
    onOpenChange(next)
  }
  const scope = patchScope(data)
  const offered = landOffered({ landable: landable(data, facts.ahead), closing, canManage, roleKnown })
  // Loom refuses a land while the worktree has uncommitted files, so in the uncommitted view Land waits for the agent
  // to commit the ones listed, and says so.
  const waits = landWaitsFor(data)
  // Loom also refuses a land of a paused session and mid-turn; that reason is the first one shown.
  const landWhy =
    landBlock === 'paused'
      ? t('agentLand.paused')
      : landBlock === 'turn'
        ? t('agentLand.waitsForTurn')
        : waits > 0
          ? t('agentLand.uncommitted', { count: waits })
          : undefined
  const landButton = (
    <Tooltip content={landWhy}>
      <Button
        type="button"
        size="sm"
        className={landWhy ? 'pointer-events-none' : undefined}
        disabled={busy || landWhy !== undefined}
        onClick={() => setConfirm({ head: reviewedHead(data), uncommittedView: scope.kind === 'uncommitted' })}
      >
        {t('agentLand.button')}
      </Button>
    </Tooltip>
  )
  // The session's pull request: a link to its open one, else Open pull request while one may be opened (a closed or
  // merged one doesn't stop it). The session's own row opens it, so a view without one offers nothing.
  const projectBase = `/${toUrlSegment(item.namespace)}/projects/${item.projectKey}`
  const pullControl =
    pullRequest?.state === 'open' ? (
      <AgentPullRequestLink pr={pullRequest} projectBase={projectBase} />
    ) : sessionId !== null && openPullOffered({ canManage, roleKnown, closing, branch, ahead: facts.ahead, pullRequest }) ? (
      <Button type="button" size="sm" variant="secondary" disabled={busy} onClick={() => setOpeningPull(true)}>
        {t('agentChanges.openPullRequest')}
      </Button>
    ) : null
  // A loom without push state: its Push commits what is uncommitted first, so it waits for the turn and asks first.
  const legacyControls = facts.push === null && (offered || pullControl !== null) && (
    <span className="ml-auto flex items-center gap-2">
      {offered && (
        <Tooltip content={working ? t('agentPush.waits') : undefined}>
          <Button
            type="button"
            size="sm"
            variant="secondary"
            className={working ? 'pointer-events-none' : undefined}
            disabled={busy || working}
            onClick={() => setPushConfirm(true)}
          >
            {t('agentPush.button')}
          </Button>
        </Tooltip>
      )}
      {pullControl}
      {offered && landButton}
    </span>
  )
  const pushLine = facts.push !== null ? pushStatus(facts.push, facts.head, facts.ahead) : null
  let none: string
  let on: string
  if (scope.kind === 'uncommitted') {
    none = scope.head ? t('agentChanges.noneOn', { head: scope.head }) : t('agentChanges.noneUncommitted')
    on = scope.head ? t('agentChanges.uncommittedOn', { head: scope.head }) : t('agentChanges.uncommitted')
  } else {
    none = scope.base ? t('agentChanges.noneSince', { base: scope.base }) : t('agentChanges.none')
    on = scope.base ? t('agentChanges.since', { base: scope.base }) : ''
  }

  return (
    <div className="space-y-2">
      {outcome}
      {error && (
        <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
          {t('agentChanges.refreshFailed', { reason: getLocalizedError(error, t, 'agentChanges.loadFailed') })}
        </p>
      )}
      {files.length === 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <p className={`text-sm ${MUTED}`}>{none}</p>
          {legacyControls}
        </div>
      ) : (
        <p className={`flex flex-wrap items-baseline gap-x-2 text-xs ${MUTED}`}>
          <span>{t('agentChanges.files', { count: totals.files })}</span>
          <ChangeCounts added={totals.added} removed={totals.removed} className="font-medium" />
          {on && <span>{on}</span>}
          {legacyControls}
        </p>
      )}
      {pushLine !== null && (pushLine.kind !== 'none' || offered || pullControl !== null) && (
        <div className="flex flex-wrap items-center gap-2">
          <AgentPushStatus status={pushLine} offerPushNow={canManage && roleKnown && !closing} busy={busy} onPushNow={() => void onPush()} />
          {(offered || pullControl !== null) && (
            <span className="ml-auto flex items-center gap-2">
              {pullControl}
              {offered && landButton}
            </span>
          )}
        </div>
      )}
      {files.length > 0 && (
        <PatchFileList files={files} open={effective ?? NO_OPEN_FILES} onToggle={toggle} />
      )}
      {confirm && (
        <LandAgentModal
          head={confirm.head}
          uncommittedView={confirm.uncommittedView}
          running={land.running}
          onConfirm={() => void onLand(confirm.head).then(() => setConfirm(null))}
          onClose={() => setConfirm(null)}
        />
      )}
      {openingPull && sessionId !== null && (
        <OpenPullRequestModal
          projectKey={item.projectKey}
          itemNumber={item.itemNumber}
          defaultTitle={itemTitle}
          namespace={ns}
          session={{ id: sessionId, label: branch }}
          // Stay on this page; opening a pull request refreshes the item's session view (`useOpenPullRequest`).
          onOpened={() => undefined}
          onClose={() => setOpeningPull(false)}
        />
      )}
      {pushConfirm && (
        <PushAgentModal
          running={push.running}
          working={working}
          onConfirm={() => void onPush().then(() => setPushConfirm(false))}
          onClose={() => setPushConfirm(false)}
        />
      )}
    </div>
  )
}
