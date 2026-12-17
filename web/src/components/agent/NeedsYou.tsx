// Ported from loom internal/web/ui/src/conversation/NeedsYou.tsx @ e68262ec.
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { Asks } from './Asks'
import { ATTENTION } from '@/components/ui/styles'
import { MONO_BLOCK } from './styles'

interface NeedsYouProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  session: Session
  /** False for a user whose role can't answer the agent: the box keeps why it waits, without the asks or the link to answer in Claude. */
  answerable?: boolean
}

/** NeedsYou is the box over a waiting session's conversation: why it waits and its asks. */
export function NeedsYou({ projectKey, itemNumber, namespace, session, answerable = true }: NeedsYouProps): ReactElement {
  const { t } = useTranslation()
  const asks = session.asks ?? []
  const reason =
    session.wait.reason !== ''
      ? session.wait.reason
      : session.gist
        ? t('agent.needsYou.asks', { gist: session.gist })
        : t('agent.needsYou.title')
  return (
    <section aria-label={t('agent.needsYou.title')} className={`flex flex-col gap-3 rounded-xl border p-3 ${ATTENTION}`}>
      <div className="text-xs font-semibold">{t('agent.needsYou.title')}</div>
      <div className="text-sm">{reason}</div>
      {session.wait.detail !== '' && asks.length === 0 && <pre className={MONO_BLOCK}>{session.wait.detail}</pre>}
      {answerable && <Asks projectKey={projectKey} itemNumber={itemNumber} namespace={namespace} asks={asks} />}
      {answerable && session.remote_url !== '' && (
        <a href={session.remote_url} target="_blank" rel="noopener noreferrer" className="text-sm underline">
          {t('agent.needsYou.openInClaude')}
        </a>
      )}
    </section>
  )
}
