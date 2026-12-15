import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronDown, ChevronRight } from 'lucide-react'
import type { Hunk, PatchFile } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentCanManage } from '@/hooks/useAgentCanManage'
import { useAgentDiff } from '@/hooks/useAgentSession'
import {
  diffReadDue,
  fileNote,
  fileSubline,
  hunkHeaderParts,
  initialOpenFiles,
  lineKind,
  patchScope,
  patchTotals,
  splitPath,
  statusKey,
  type DiffSignal,
  type LineKind,
} from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { landable, landOffered, landWaitsFor, reviewedHead, type LandState } from '@/utils/agentLand'
import { pushStatus, type BranchFacts, type PushState } from '@/utils/agentPush'
import { getLocalizedError } from '@/utils/apiError'
import { AgentLandOutcome } from './AgentLandOutcome'
import { AgentPushOutcome } from './AgentPushOutcome'
import { AgentPushStatus } from './AgentPushStatus'
import { ChangeCounts } from './ChangeCounts'
import { LandAgentModal } from './LandAgentModal'
import { PushAgentModal } from './PushAgentModal'
import { BORDER, ERROR_TEXT, MUTED } from './styles'

// MemoryDiffView's add and delete tints; a context line has none, and a "\ No newline" marker is muted.
const LINE_STYLE: Record<LineKind, string> = {
  add: 'bg-green-50 text-green-900 dark:bg-green-900/20 dark:text-green-200',
  del: 'bg-red-50 text-red-900 dark:bg-red-900/20 dark:text-red-200',
  meta: MUTED,
  context: 'text-gray-700 dark:text-gray-300',
}

const STATUS_COLOR: Record<string, string> = {
  A: 'text-green-700 dark:text-green-400',
  D: 'text-red-700 dark:text-red-400',
  R: 'text-indigo-600 dark:text-indigo-400',
  C: 'text-indigo-600 dark:text-indigo-400',
}

/** One hunk: its header (the range in indigo, the section heading muted), then its lines, which never wrap. */
function HunkView({ hunk }: { hunk: Hunk }) {
  const parts = hunkHeaderParts(hunk.header)
  const cut = new Set(hunk.cut ?? [])
  return (
    <div>
      <div className="whitespace-pre bg-gray-50 px-2 dark:bg-gray-800/60">
        {parts ? (
          <>
            <span className="text-indigo-600 dark:text-indigo-400">{parts.range}</span>
            <span className={MUTED}>{parts.rest}</span>
          </>
        ) : (
          <span className={MUTED}>{hunk.header}</span>
        )}
      </div>
      {(hunk.lines ?? []).map((line, i) => (
        <div key={i} className={`min-h-5 whitespace-pre px-2 ${LINE_STYLE[lineKind(line)]}`}>
          {line}
          {cut.has(i) && <span className={MUTED}>…</span>}
        </div>
      ))}
    </div>
  )
}

/** A file's body: why it has no hunks, or its hunks in one box that scrolls sideways. */
function FileBody({ file }: { file: PatchFile }) {
  const { t } = useTranslation()
  const note = fileNote(file)
  if (note) {
    let text: string
    switch (note.kind) {
      case 'lines': text = t('agentChanges.note.lines', { lines: note.lines }); break
      case 'budget': text = t('agentChanges.note.budget'); break
      case 'other': text = t('agentChanges.note.other', { reason: note.reason }); break
      case 'binary': text = t('agentChanges.note.binary'); break
      case 'empty': text = t('agentChanges.note.empty'); break
    }
    return <p className={`px-3 py-2 text-xs ${MUTED}`}>{text}</p>
  }
  return (
    <div className={`overflow-x-auto overscroll-x-contain border-t font-mono text-xs leading-5 ${BORDER}`}>
      <div className="w-max min-w-full">
        {(file.hunks ?? []).map((hunk, i) => (
          <HunkView key={i} hunk={hunk} />
        ))}
      </div>
    </div>
  )
}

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
  branch,
  push,
  onPush,
  facts,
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
  /** The session's branch head, commits ahead and push state, as loom reports them. */
  facts: BranchFacts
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
  // A land and a push both move the session's repository, so one runs at a time.
  const busy = land.running || push.running

  const { status, added, removed, head } = signal
  const last = useRef<DiffSignal | null>(null)
  useEffect(() => {
    const next: DiffSignal = { status, added, removed, head }
    if (diffReadDue(last.current, next)) void refetch()
    last.current = next
  }, [status, added, removed, head, refetch])

  // The open files: null until the first patch arrives, seeded from it once (even an empty one), then kept by path.
  // Until the seed is stored above, this render draws from it, so there is no flash of closed folds.
  const effective = open ?? (data ? initialOpenFiles(data) : null)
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
  const toggle = (path: string) => {
    const next = new Set(effective)
    if (!next.delete(path)) next.add(path)
    onOpenChange(next)
  }
  const scope = patchScope(data)
  const offered = landOffered({ landable: landable(data, facts.ahead), closing, canManage, roleKnown })
  // Loom refuses a land while the worktree has uncommitted files, so in the uncommitted view Land waits for the agent
  // to commit the ones listed, and says so.
  const waits = landWaitsFor(data)
  const landButton = (
    <Tooltip content={waits > 0 ? t('agentLand.uncommitted', { count: waits }) : undefined}>
      <Button
        type="button"
        size="sm"
        className={waits > 0 ? 'pointer-events-none' : undefined}
        disabled={busy || waits > 0}
        onClick={() => setConfirm({ head: reviewedHead(data), uncommittedView: scope.kind === 'uncommitted' })}
      >
        {t('agentLand.button')}
      </Button>
    </Tooltip>
  )
  // A loom without push state: its Push commits what is uncommitted first, so it waits for the turn and asks first.
  const legacyControls = facts.push === null && offered && (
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
      {landButton}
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
      {pushLine !== null && (pushLine.kind !== 'none' || offered) && (
        <div className="flex flex-wrap items-center gap-2">
          <AgentPushStatus status={pushLine} offerPushNow={canManage && roleKnown && !closing} busy={busy} onPushNow={() => void onPush()} />
          {offered && <span className="ml-auto">{landButton}</span>}
        </div>
      )}
      {files.length > 0 && (
        <ul className="space-y-2">
          {files.map((file) => {
            const isOpen = effective?.has(file.path) ?? false
            const sub = fileSubline(file)
            const word = statusKey(file.status)
            return (
              <li key={file.path} className={`min-w-0 rounded-lg border ${BORDER}`}>
                <button
                  type="button"
                  aria-expanded={isOpen}
                  onClick={() => toggle(file.path)}
                  className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-inset focus:ring-indigo-500 dark:hover:bg-gray-800/60"
                >
                  {isOpen ? <ChevronDown className="h-4 w-4 shrink-0 text-gray-400" aria-hidden /> : <ChevronRight className="h-4 w-4 shrink-0 text-gray-400" aria-hidden />}
                  <span aria-hidden className={`w-4 shrink-0 text-center font-mono text-xs font-semibold ${STATUS_COLOR[file.status] ?? MUTED}`}>{file.status}</span>
                  {word && <span className="sr-only">{t(word)}</span>}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-sm text-gray-900 dark:text-gray-100">{splitPath(file.path).name}</span>
                    <span className={`block truncate text-xs ${MUTED}`}>
                      {sub.kind === 'from' ? t('agentChanges.from', { path: sub.path }) : sub.dir}
                    </span>
                  </span>
                  {file.binary ? (
                    <span className={`shrink-0 text-xs ${MUTED}`}>{t('agentChanges.binary')}</span>
                  ) : (
                    <ChangeCounts added={file.added} removed={file.removed} className="shrink-0 text-xs font-medium" />
                  )}
                </button>
                {isOpen && <FileBody file={file} />}
              </li>
            )
          })}
        </ul>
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
