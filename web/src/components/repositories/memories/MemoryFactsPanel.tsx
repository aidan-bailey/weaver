import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, Ban, Check } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useFlash } from '@/hooks/useFlash'
import { useMemoryFacts, useMemoryProposals, useRebuildFacts, useRetryFacts } from '@/hooks/useMemories'
import { getLocalizedError } from '@/utils/apiError'
import { factsHeader, proposalsTouching, sourceLabel } from '@/utils/memoryFacts'
import type { MemoryFact, MemoryFactSource, MemoryFactsStatus } from '@/utils/memoryTypes'

const SOURCE_LINK = 'font-mono text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300'

/** The status icon of one fact, with its meaning as text for a screen reader. */
function FactIcon({ fact }: { fact: MemoryFact }) {
  const { t } = useTranslation()
  let icon
  let key: string
  if (fact.resolved) {
    icon = <Ban className="h-4 w-4 text-gray-400 dark:text-gray-500" aria-hidden="true" />
    key = 'memories.facts.status.resolved'
  } else if (fact.valid) {
    icon = <Check className="h-4 w-4 text-green-500" aria-hidden="true" />
    key = 'memories.facts.status.valid'
  } else {
    icon = <AlertTriangle className="h-4 w-4 text-amber-500" aria-hidden="true" />
    key = 'memories.facts.status.invalid'
  }
  return (
    <span className="mt-0.5 shrink-0">
      {icon}
      <span className="sr-only">{t(key)}</span>
    </span>
  )
}

/** One fact: icon, text, the versions it came from, and why it no longer holds. */
function FactRow({ fact, path, sourceHref }: { fact: MemoryFact; path: string; sourceHref: (src: MemoryFactSource) => string }) {
  const { t } = useTranslation()
  const link = (src: MemoryFactSource) => (
    <Link key={`${src.path}:${src.version_id}`} to={sourceHref(src)} className={SOURCE_LINK}>
      {sourceLabel(src, path)}
    </Link>
  )
  return (
    <li className="flex gap-2 py-2 min-w-0">
      <FactIcon fact={fact} />
      <div className="min-w-0 flex-1 space-y-1">
        <p className={`text-sm break-words ${fact.valid ? 'text-gray-900 dark:text-gray-100' : 'text-gray-500 dark:text-gray-400 line-through'}`}>{fact.fact}</p>
        {fact.sources.length > 0 && (
          <p className="flex flex-wrap items-center gap-x-2 text-xs text-gray-500 dark:text-gray-400">
            {fact.sources.map(link)}
          </p>
        )}
        {fact.resolved ? (
          <p className="text-xs text-gray-500 dark:text-gray-400">{t('memories.facts.resolved')}</p>
        ) : (
          !fact.valid &&
          (fact.replaced_by.length > 0 ? (
            <div className="text-xs text-gray-600 dark:text-gray-300">
              <p className="font-medium">{t('memories.facts.replacedBy')}</p>
              <ul className="list-disc pl-4">
                {fact.replaced_by.map((r) => (
                  <li key={r.id} className="break-words">{r.fact}</li>
                ))}
              </ul>
            </div>
          ) : (
            fact.invalidated_by && (
              <p className="text-xs">
                <Link to={sourceHref(fact.invalidated_by)} className={SOURCE_LINK}>
                  {t('memories.facts.invalidatedBy', { label: sourceLabel(fact.invalidated_by, path) })}
                </Link>
              </p>
            )
          ))
        )}
      </div>
    </li>
  )
}

/**
 * The facts Graphiti extracted from the file shown beside it. It renders only when the page has a
 * facts status, and stays mounted while its query errors, so a failed read is a message in the
 * panel and not a remount. `sourceHref` is the page's link to a version in a file's history,
 * `proposalsHref` its link to the Proposals view, offered when a proposal rewrites this file, and
 * `graphHref` its link to the Graph view filtered to this file.
 */
export function MemoryFactsPanel({
  repoId,
  path,
  status,
  canWrite,
  sourceHref,
  proposalsHref,
  graphHref,
}: {
  repoId: string
  path: string
  status: MemoryFactsStatus
  canWrite: boolean
  sourceHref: (src: MemoryFactSource) => string
  proposalsHref: string
  graphHref: string
}) {
  const { t } = useTranslation()
  const query = useMemoryFacts(repoId, path, true)
  const proposals = useMemoryProposals(repoId, true)
  const touching = proposalsTouching(proposals.data ?? [], path).length
  const retry = useRetryFacts(repoId)
  const facts = query.data
  const header = facts ? factsHeader(status, facts) : null

  return (
    <aside
      aria-label={t('memories.facts.title')}
      className="w-full @3xl:w-80 @3xl:shrink-0 rounded-lg border border-gray-200 dark:border-gray-700 p-3 space-y-2"
    >
      <h4 className="text-sm font-semibold text-gray-900 dark:text-gray-100">{t('memories.facts.title')}</h4>
      <p className="text-xs">
        <Link to={graphHref} className={SOURCE_LINK}>
          {t('memories.graph.showInGraph')}
        </Link>
      </p>
      {touching > 0 && (
        <p className="text-xs">
          <Link to={proposalsHref} className={SOURCE_LINK}>
            {t('memories.proposals.forFile', { count: touching })}
          </Link>
        </p>
      )}
      {query.isPending && (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      )}
      {query.isError && !facts && (
        <p role="alert" className="text-sm text-red-700 dark:text-red-400">
          {getLocalizedError(query.error, t, 'memories.facts.loadFailed')}
        </p>
      )}
      {facts && header && (
        <>
          <div className="space-y-1 text-xs text-gray-600 dark:text-gray-300">
            <p role="status">{t(`memories.facts.state.${header}`)}</p>
            {facts.from_version !== null && <p>{t('memories.facts.extractedFrom', { n: facts.from_version })}</p>}
            {header === 'failed' && (
              <div className="space-y-1">
                {facts.error && <p className="text-red-700 dark:text-red-400 break-words">{facts.error}</p>}
                {canWrite && (
                  <Button size="sm" variant="secondary" disabled={retry.isPending} onClick={() => retry.mutate()}>
                    {t('memories.facts.retry')}
                  </Button>
                )}
                {retry.isError && (
                  <p role="alert" className="text-red-700 dark:text-red-400">
                    {getLocalizedError(retry.error, t, 'memories.facts.retryFailed')}
                  </p>
                )}
              </div>
            )}
          </div>
          {facts.facts.length === 0 ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.facts.empty')}</p>
          ) : (
            <ul className="max-h-[70dvh] overflow-y-auto divide-y divide-gray-100 dark:divide-gray-800">
              {facts.facts.map((f) => (
                <FactRow key={f.id} fact={f} path={path} sourceHref={sourceHref} />
              ))}
            </ul>
          )}
        </>
      )}
    </aside>
  )
}

/** The system admin's "Rebuild facts" button on the MEMORY.md view, behind a confirmation. */
export function RebuildFactsButton({ repoId }: { repoId: string }) {
  const { t } = useTranslation()
  const rebuild = useRebuildFacts(repoId)
  const [open, setOpen] = useState(false)
  const [requested, flashRequested] = useFlash<true>()

  const close = () => {
    if (rebuild.isPending) return
    rebuild.reset()
    setOpen(false)
  }
  const confirm = () =>
    rebuild.mutate(undefined, {
      onSuccess: () => {
        setOpen(false)
        flashRequested(true)
      },
    })

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button size="sm" variant="secondary" onClick={() => setOpen(true)}>
        {t('memories.facts.rebuild')}
      </Button>
      {requested && (
        <span role="status" className="flex items-center gap-1.5 text-xs text-gray-600 dark:text-gray-300">
          <Check className="h-4 w-4 text-green-500" aria-hidden="true" />
          {t('memories.facts.rebuildRequested')}
        </span>
      )}
      <Modal open={open} onClose={close} title={t('memories.facts.rebuildTitle')}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('memories.facts.rebuildBody')}</p>
          {rebuild.isError && (
            <p role="alert" className="text-sm text-red-700 dark:text-red-400">
              {getLocalizedError(rebuild.error, t, 'memories.facts.rebuildFailed')}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" disabled={rebuild.isPending} onClick={close}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" disabled={rebuild.isPending} onClick={confirm}>
              {t('memories.facts.rebuildConfirm')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
