import { useTranslation } from 'react-i18next'
import { Spinner } from '@/components/ui/Spinner'
import { ERROR_TEXT, MUTED } from '@/components/agent/styles'
import { PatchFileList } from '@/components/diff/PatchFileList'
import { getLocalizedError } from '@/utils/apiError'
import type { CompareView } from '@/utils/pullRequests'

interface PullRequestFilesProps {
  view: CompareView
  /** The open files, as keys from `patchFileKeys`; the page keeps them across a tab switch. */
  open: Set<string>
  onToggle: (key: string) => void
}

/** The compare's files in the shared diff renderer. */
export function PullRequestFiles({ view, open, onToggle }: PullRequestFilesProps) {
  const { t } = useTranslation()
  switch (view.kind) {
    case 'loading':
      return <Spinner />
    case 'unavailable':
      return <p className={`text-sm ${MUTED}`}>{t('pullRequests.files.unavailable')}</p>
    case 'failed':
      return (
        <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
          {getLocalizedError(view.error, t, 'pullRequests.compareFailed')}
        </p>
      )
    case 'ready': {
      const { files, files_truncated } = view.compare
      if (files.length === 0) return <p className={`text-sm ${MUTED}`}>{t('pullRequests.files.empty')}</p>
      return (
        <div className="space-y-3">
          <PatchFileList files={files} open={open} onToggle={onToggle} />
          {files_truncated && <p className={`text-xs ${MUTED}`}>{t('pullRequests.files.truncated', { count: files.length })}</p>}
        </div>
      )
    }
  }
}
