import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Send } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { SendToGitHubDialog } from '@/components/repositories/SendToGitHubDialog'
import { useRepoSendState } from '@/hooks/useRepoSend'
import { pullRequestNoticeKey, showPullRequestSendNotice } from '@/utils/repoSend'

interface PullRequestSendNoticeProps {
  repoId: string
  /** The pull request's base branch, the one a merge landed in. */
  base: string
  prState: string
  landedInBase: boolean | null | undefined
}

/** On a merged pull request whose merge Weaver's base holds: that the base has commits GitHub lacks, with a button to send them. */
export function PullRequestSendNotice({ repoId, base, prState, landedInBase }: PullRequestSendNoticeProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const { data } = useRepoSendState(repoId, base, prState === 'merged' && landedInBase === true)
  const show = showPullRequestSendNotice(prState, landedInBase, data)
  // A send in progress hides the notice (something blocks the branch), and the dialog that asked for it stays.
  if (!show && !open) return null
  return (
    <>
      {show && data && (
        <div
          role="status"
          data-testid="pull-request-send-notice"
          className="flex flex-wrap items-center gap-3 rounded-md border border-gray-200 bg-gray-50 px-3 py-2 text-sm text-gray-700 dark:border-gray-700 dark:bg-gray-800/40 dark:text-gray-300"
        >
          <Send className="h-4 w-4 shrink-0" aria-hidden="true" />
          <span className="min-w-0 flex-1">{t(pullRequestNoticeKey(data), { branch: base, count: data.ahead })}</span>
          <Button type="button" size="sm" variant="secondary" data-testid="pull-request-send-notice-button" onClick={() => setOpen(true)}>
            {t('repositories.send.button')}
          </Button>
        </div>
      )}
      <SendToGitHubDialog repoId={repoId} branch={base} open={open} onClose={() => setOpen(false)} />
    </>
  )
}
