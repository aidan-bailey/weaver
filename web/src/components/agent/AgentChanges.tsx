import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { PatchFileList } from '@/components/diff/PatchFileList'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentCanManage } from '@/hooks/useAgentCanManage'
import { useAgentDiff } from '@/hooks/useAgentSession'
import {
  diffReadDue,
  patchTotals,
  shortBase,
  type DiffSignal,
} from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { landOffered, reviewedHead, type LandState } from '@/utils/agentLand'
import type { PushState } from '@/utils/agentPush'
import { getLocalizedError } from '@/utils/apiError'
import { initialOpenKeys } from '@/utils/patchKeys'
import { AgentLandOutcome } from './AgentLandOutcome'
import { AgentPushOutcome } from './AgentPushOutcome'
import { ChangeCounts } from './ChangeCounts'
import { LandAgentModal } from './LandAgentModal'
import { PushAgentModal } from './PushAgentModal'
import { ERROR_TEXT, MUTED } from './styles'

/**
 * The Changes tab's body: the session's diff against its base commit as a file list, each file a fold that opens to
 * its hunks. It reads while mounted (see `useAgentDiff`) and reads again when `signal` says the diff changed. The open
 * files are the parent's (`open`, null until seeded), so they survive this body's remounts and reset when it resets
 * them on an item switch; mount this under a `key` of the item. Every path and line is a React text child.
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
  branch,
  push,
  onPush,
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
  /** The session's branch, for the push's outcome line; empty when loom names none. */
  branch: string
  push: PushState
  /** Pushes the session's branch to origin; settles when the push does. */
  onPush: () => Promise<void>
}) {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const { data, error, isFetching, refetch } = useAgentDiff(item.projectKey, item.itemNumber, ns)
  const { canManage, roleKnown } = useAgentCanManage(item.projectKey, ns)
  // The land being confirmed, with the head of the diff on screen when the button was clicked.
  const [confirm, setConfirm] = useState<{ head: string | null } | null>(null)
  const [pushConfirm, setPushConfirm] = useState(false)
  // A land and a push both move the session's repository, so one runs at a time.
  const busy = land.running || push.running

  const { status, added, removed } = signal
  const last = useRef<DiffSignal | null>(null)
  useEffect(() => {
    const next: DiffSignal = { status, added, removed }
    if (diffReadDue(last.current, next)) void refetch()
    last.current = next
  }, [status, added, removed, refetch])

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
      {push.outcome && <AgentPushOutcome outcome={push.outcome} branch={branch} />}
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
  const base = shortBase(data.base)

  return (
    <div className="space-y-2">
      {outcome}
      {error && (
        <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
          {t('agentChanges.refreshFailed', { reason: getLocalizedError(error, t, 'agentChanges.loadFailed') })}
        </p>
      )}
      {files.length === 0 ? (
        <p className={`text-sm ${MUTED}`}>{base ? t('agentChanges.noneSince', { base }) : t('agentChanges.none')}</p>
      ) : (
        <>
          <p className={`flex flex-wrap items-baseline gap-x-2 text-xs ${MUTED}`}>
            <span>{t('agentChanges.files', { count: totals.files })}</span>
            <ChangeCounts added={totals.added} removed={totals.removed} className="font-medium" />
            {base && <span>{t('agentChanges.since', { base })}</span>}
            {landOffered({ files: files.length, closing, canManage, roleKnown }) && (
              <span className="ml-auto flex items-center gap-2">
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
                <Button type="button" size="sm" disabled={busy} onClick={() => setConfirm({ head: reviewedHead(data) })}>
                  {t('agentLand.button')}
                </Button>
              </span>
            )}
          </p>
          <PatchFileList files={files} open={effective ?? new Set()} onToggle={toggle} />
        </>
      )}
      {confirm && (
        <LandAgentModal
          head={confirm.head}
          running={land.running}
          onConfirm={() => void onLand(confirm.head).then(() => setConfirm(null))}
          onClose={() => setConfirm(null)}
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
