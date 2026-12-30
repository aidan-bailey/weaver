import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentArchive, AgentChat } from '@/api/agentSessions'
import { archiveZipURL } from '@/api/agentSessions'
import { getToken } from '@/api/client'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useArchivedChat } from '@/hooks/useAgentSession'
import { groupArchiveChats } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { AgentCost } from './AgentCost'
import { AgentBranchHead, AgentPR, AgentWhereabouts } from './AgentWhereabouts'
import { TurnList } from './TurnList'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface AgentArchivesProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  archives: AgentArchive[]
}

/** The item's archived chats, read-only: pick a session and a chat to read, or download the zip. */
export function AgentArchives({ projectKey, itemNumber, namespace, archives }: AgentArchivesProps): ReactElement | null {
  const { t, i18n } = useTranslation()
  const [sessionId, setSessionId] = useState('')
  // The chat the user picked, and the archive it belongs to: a pick in another archive no longer applies.
  const [picked, setPicked] = useState({ sessionId: '', chatId: '' })
  const [downloadFailed, setDownloadFailed] = useState(false)
  const date = (iso: string | null) => (iso ? new Date(iso).toLocaleDateString(i18n.language) : '')
  const archive = archives.find((a) => a.session.id === sessionId) ?? archives[0]
  const groups = groupArchiveChats(archive?.chats ?? [])
  // Until the user picks one, the archive's current conversation (else its first) is open.
  const conversations = groups.map((g) => g.conversation).filter((c) => c.id !== '')
  const defaultChatId = (conversations.find((c) => c.is_current) ?? conversations[0])?.id ?? ''
  const chatId = archive && picked.sessionId === archive.session.id ? picked.chatId : defaultChatId
  const chat = useArchivedChat(projectKey, itemNumber, archive?.session.id ?? '', chatId, namespace)
  if (!archive) return null

  const sessionLabel = (a: AgentArchive) =>
    t('agent.archives.session', { title: a.session.title, date: date(a.session.archived_at ?? a.session.ended_at) })

  async function download() {
    setDownloadFailed(false)
    try {
      const token = getToken()
      const res = await fetch(archiveZipURL(projectKey, itemNumber, archive.session.id, namespace), {
        headers: token ? { Authorization: `Bearer ${token}` } : {},
      })
      if (!res.ok) throw new Error(String(res.status))
      const name = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') ?? '')?.[1] ?? 'chats.zip'
      const blobUrl = URL.createObjectURL(await res.blob())
      const a = document.createElement('a')
      a.href = blobUrl
      a.download = name
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(blobUrl)
    } catch {
      setDownloadFailed(true)
    }
  }

  const chatButton = (c: AgentChat, label: string, indent: boolean) => (
    <li key={c.id} className={indent ? 'pl-5' : ''}>
      <Button variant={c.id === chatId ? 'primary' : 'ghost'} size="sm" aria-pressed={c.id === chatId} onClick={() => setPicked({ sessionId: archive.session.id, chatId: c.id })}>
        {label}
      </Button>
      <span className={`ml-2 text-xs ${MUTED}`}>{t('agent.archives.turns', { count: c.turn_count })}</span>
    </li>
  )
  const conversationLabel = (c: AgentChat) =>
    [c.is_current ? t('agent.archives.current') : '', date(c.started_at) || c.loom_chat_id.slice(0, 8)].filter(Boolean).join(' · ')
  const agentLabel = (c: AgentChat) =>
    [t('agent.archives.subagent', { type: c.agent_type ?? c.loom_chat_id.slice(0, 8) }), c.description].filter(Boolean).join(': ')

  // The row under the session's name: its archive download, usage, branch, head and pull request.
  const hasInfo = Boolean(archive.zip || archive.session.usage || archive.session.branch || archive.session.head || archive.session.pr)

  return (
    <section aria-label={t('agent.archives.title')} className={`space-y-3 border-t pt-4 ${BORDER}`}>
      <h3 className="text-sm font-semibold text-gray-900 dark:text-gray-100">{t('agent.archives.title')}</h3>
      {archives.length > 1 && (
        <Select
          label={t('agent.archives.title')}
          value={archive.session.id}
          onChange={(e) => setSessionId(e.target.value)}
        >
          {archives.map((a) => (
            <option key={a.session.id} value={a.session.id}>{sessionLabel(a)}</option>
          ))}
        </Select>
      )}
      {archives.length === 1 && <p className={`text-sm ${MUTED}`}>{sessionLabel(archive)}</p>}
      {hasInfo && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {archive.zip && (
            <>
              <Button variant="secondary" size="sm" onClick={download}>{t('agent.archives.downloadZip')}</Button>
              {downloadFailed && <span className={`text-sm ${ERROR_TEXT}`}>{t('agent.archives.downloadFailed')}</span>}
            </>
          )}
          <AgentBranchHead branch={archive.session.branch} head={archive.session.head} />
          {archive.session.pr && <AgentPR pr={archive.session.pr} />}
          {archive.session.usage && (
            <span data-testid="agent-final-cost" className={`text-sm ${MUTED}`}>
              <AgentCost usage={archive.session.usage} label={(cost) => t('agent.archives.finalCost', { cost })} />
            </span>
          )}
        </div>
      )}
      <AgentWhereabouts session={archive.session} testId="agent-archive-whereabouts" />
      {groups.length === 0 ? (
        <p className={`text-sm ${MUTED}`}>{t('agent.archives.empty')}</p>
      ) : (
        <ul className="space-y-1">
          {groups.map((g) => (
            <li key={g.conversation.conversation_id}>
              <ul className="space-y-1">
                {g.conversation.id !== '' && chatButton(g.conversation, conversationLabel(g.conversation), false)}
                {g.agents.map((a) => chatButton(a, agentLabel(a), g.conversation.id !== ''))}
              </ul>
            </li>
          ))}
        </ul>
      )}
      {chatId !== '' && (
        <div className="max-h-[60dvh] overflow-y-auto pr-1">
          {chat.isLoading && <Spinner />}
          {chat.error != null && <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(chat.error, t, 'agent.turns.loadFailed')}</p>}
          {chat.data && (
            chat.data.turns.length === 0
              ? <p className={`text-sm ${MUTED}`}>{t('agent.turns.empty')}</p>
              : <TurnList key={chatId} turns={chat.data.turns} live={false} remote={chat.data.remote_url ?? ''} home={{ projectKey, itemNumber, namespace }} />
          )}
        </div>
      )}
    </section>
  )
}
