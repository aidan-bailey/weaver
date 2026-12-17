import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { useRepoSendState } from '@/hooks/useRepoSend'
import { showSendButton } from '@/utils/repoSend'
import { SendToGitHubDialog } from './SendToGitHubDialog'

/** Reads the branch's send state and, for a caller who may send, shows the button that opens the dialog. A failed read shows nothing. */
export function SendToGitHubButton({ repoId, branch }: { repoId: string; branch: string }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const { data } = useRepoSendState(repoId, branch, true)
  if (!showSendButton(data)) return null
  return (
    <>
      <Button type="button" size="sm" variant="secondary" className="shrink-0" data-testid="send-to-github" onClick={() => setOpen(true)}>
        {t('repositories.send.button')}
      </Button>
      <SendToGitHubDialog repoId={repoId} branch={branch} open={open} onClose={() => setOpen(false)} />
    </>
  )
}
