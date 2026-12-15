import { useTranslation } from 'react-i18next'
import { AlertTriangle } from 'lucide-react'
import type { PullRequestDetail } from '@/api/pullRequests'
import { ATTENTION } from '@/components/agent/styles'
import { shortHash, type PullRequestNotice } from '@/utils/pullRequests'

/** What the page says about the mirror: the branch has not reached it, it lags loom, a commit or the base is gone. */
export function PullRequestNotices({ pr, notices }: { pr: PullRequestDetail; notices: PullRequestNotice[] }) {
  const { t } = useTranslation()
  if (notices.length === 0) return null
  const params = {
    loom: shortHash(pr.session?.head ?? null),
    mirror: shortHash(pr.head_commit),
    branch: pr.head_branch,
    base: pr.base_branch,
  }
  return (
    <div className="space-y-2" data-testid="pull-request-notices">
      {notices.map((notice) => (
        <p
          key={notice}
          role="status"
          data-testid={`pull-request-notice-${notice}`}
          className={`flex items-start gap-2 rounded-md border px-3 py-2 text-sm ${ATTENTION}`}
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
          <span>{t(`pullRequests.notice.${notice}`, params)}</span>
        </p>
      ))}
    </div>
  )
}
