import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { MemoryDiffView } from '@/components/repositories/memories/MemoryDiffView'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import { useMemoryProposals, useMemoryVersion, useProposalAction } from '@/hooks/useMemories'
import { getLocalizedError } from '@/utils/apiError'
import type { MemoryProposal, MemoryProposalAccepted, MemoryProposalFile } from '@/utils/memoryTypes'

/** One file of a proposal: its path and the diff from the version it was drafted against. */
function ProposalFile({ repoId, file }: { repoId: string; file: MemoryProposalFile }) {
  const { t } = useTranslation()
  const base = useMemoryVersion(repoId, file.base_version_id || null)
  return (
    <section className="space-y-2 min-w-0">
      <h5 className="flex flex-wrap items-baseline gap-x-2 text-sm">
        <span className="font-mono font-semibold text-gray-900 dark:text-gray-100 break-all">{file.path}</span>
        <span className="text-xs text-gray-500 dark:text-gray-400">{t('memories.proposals.against', { n: file.base_version })}</span>
      </h5>
      {base.isPending && file.base_version_id !== '' && (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      )}
      {base.isError && (
        <p role="alert" className="text-sm text-red-700 dark:text-red-400">
          {getLocalizedError(base.error, t, 'memories.proposals.baseFailed')}
        </p>
      )}
      {(base.data || file.base_version_id === '') && (
        <MemoryDiffView key={file.base_version_id} oldText={base.data?.content ?? ''} newText={file.proposed_content} />
      )}
    </section>
  )
}

/**
 * One open proposal: its reason, the facts behind it, a diff per file, and the actions. The
 * buttons show only when `canWrite`; a stale proposal offers Regenerate in place of Accept.
 * `onAccepted` gets the versions the accept wrote.
 */
function ProposalCard({
  repoId,
  proposal,
  canWrite,
  onAccepted,
}: {
  repoId: string
  proposal: MemoryProposal
  canWrite: boolean
  onAccepted: (result: MemoryProposalAccepted) => void
}) {
  const { t } = useTranslation()
  const action = useProposalAction(repoId)
  const [confirming, setConfirming] = useState(false)

  const run = (kind: 'accept' | 'reject' | 'regenerate') => {
    setConfirming(false)
    // mutateAsync, not mutate's callbacks: the refetch that follows drops this card, and a
    // callback passed to mutate is skipped once its component has unmounted. A failure is shown
    // through `action.error`, so the rejection needs no handling here.
    action.mutateAsync({ id: proposal.id, action: kind }).then(
      (result) => {
        if (kind === 'accept' && result) onAccepted(result)
      },
      () => undefined,
    )
  }

  return (
    <article className="space-y-4 rounded-lg border border-gray-200 dark:border-gray-700 p-4 min-w-0">
      <header className="space-y-2">
        <div className="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
          {proposal.stale && <Badge color="yellow">{t('memories.proposals.stale')}</Badge>}
          <MemoryTime iso={proposal.created_at} />
        </div>
        <p className="text-sm text-gray-900 dark:text-gray-100 whitespace-pre-wrap break-words">{proposal.reason}</p>
        {proposal.stale && (
          <p role="status" className="text-sm text-amber-700 dark:text-amber-400">
            {t('memories.proposals.staleHint')}
          </p>
        )}
      </header>
      {proposal.facts.length > 0 && (
        <div className="space-y-1">
          <h5 className="text-xs font-semibold text-gray-600 dark:text-gray-300">{t('memories.proposals.facts')}</h5>
          <ul className="space-y-1">
            {proposal.facts.map((f) => (
              <li key={f.id} className="flex flex-wrap items-start gap-2 text-sm text-gray-700 dark:text-gray-300">
                <Badge color={f.kind === 'invalid' ? 'red' : 'gray'}>{t(`memories.proposals.kind.${f.kind}`)}</Badge>
                <div className="min-w-0 flex-1 space-y-1">
                  <p className="break-words">{f.fact}</p>
                  {f.replaced_by.length > 0 && (
                    <div className="text-xs text-gray-600 dark:text-gray-300">
                      <p className="font-medium">{t('memories.proposals.replacedBy')}</p>
                      <ul className="list-disc pl-4">
                        {f.replaced_by.map((r, i) => (
                          <li key={i} className="break-words">{r}</li>
                        ))}
                      </ul>
                    </div>
                  )}
                </div>
              </li>
            ))}
          </ul>
        </div>
      )}
      {proposal.files.map((f) => (
        <ProposalFile key={f.path} repoId={repoId} file={f} />
      ))}
      {action.isError && (
        <p role="alert" className="text-sm text-red-700 dark:text-red-400">
          {getLocalizedError(action.error, t, 'memories.proposals.actionFailed')}
        </p>
      )}
      {canWrite && (
        <div className="flex justify-end gap-2">
          <Button variant="secondary" disabled={action.isPending} onClick={() => run('reject')}>
            {t('memories.proposals.reject')}
          </Button>
          {proposal.stale ? (
            <Button disabled={action.isPending} onClick={() => run('regenerate')}>
              {t('memories.proposals.regenerate')}
            </Button>
          ) : (
            <Button
              disabled={action.isPending}
              onClick={() => {
                action.reset()
                setConfirming(true)
              }}
            >
              {t('memories.proposals.accept')}
            </Button>
          )}
        </div>
      )}
      <Modal open={confirming} onClose={() => setConfirming(false)} title={t('memories.proposals.acceptTitle')}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('memories.proposals.acceptBody')}</p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirming(false)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={() => run('accept')}>{t('memories.proposals.acceptConfirm')}</Button>
          </div>
        </div>
      </Modal>
    </article>
  )
}

/**
 * The main pane of the audit page's Proposals view: the repository's open curation proposals,
 * each to review and accept, reject or regenerate. Stays mounted while the list query errors.
 */
export function MemoryProposals({
  repoId,
  canWrite,
  onAccepted,
}: {
  repoId: string
  canWrite: boolean
  onAccepted: (result: MemoryProposalAccepted) => void
}) {
  const { t } = useTranslation()
  const query = useMemoryProposals(repoId, true)
  const proposals = query.data

  return (
    <div className="space-y-4 min-w-0">
      <h3 className="text-sm font-semibold text-gray-900 dark:text-gray-100">{t('memories.proposals.title')}</h3>
      {query.isPending && (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      )}
      {query.isError && !proposals && (
        <p role="alert" className="text-sm text-red-700 dark:text-red-400">
          {getLocalizedError(query.error, t, 'memories.proposals.loadFailed')}
        </p>
      )}
      {proposals?.length === 0 && (
        <p role="status" className="text-sm text-gray-500 dark:text-gray-400">
          {t('memories.proposals.empty')}
        </p>
      )}
      {proposals?.map((p) => (
        <ProposalCard key={p.id} repoId={repoId} proposal={p} canWrite={canWrite} onAccepted={onAccepted} />
      ))}
    </div>
  )
}
