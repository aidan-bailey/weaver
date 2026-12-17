import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSessionDocuments } from '@/api/agentSessions'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useStoredAgentDocument } from '@/hooks/useAgentSession'
import { documentLabel, type DocumentKind } from '@/utils/agentDocuments'
import { getLocalizedError } from '@/utils/apiError'
import { AgentDocumentView } from './AgentDocument'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'

const KINDS: DocumentKind[] = ['design', 'plan']

interface ItemDocumentsProps {
  projectKey: string
  itemNumber: number
  /** The item's sessions that have stored documents, as the documents list sent them. */
  sessions: AgentSessionDocuments[]
}

/**
 * The item page's Documents tab: the stored copies of a session's design and plan, which are what remains once the
 * session closes. Every pick (session, kind, file) that no longer exists after a refetch falls back to the first of
 * its list, so nothing here resets state in an effect. The component stays mounted through a load error and changes
 * what it draws instead. A body already loaded wins over an error: a failed refetch keeps the document on screen,
 * and the alert shows only while there is none.
 */
export function ItemDocuments({ projectKey, itemNumber, sessions }: ItemDocumentsProps): ReactElement | null {
  const { t, i18n } = useTranslation()
  const [pickedSession, setPickedSession] = useState<string | null>(null)
  const [pickedKind, setPickedKind] = useState<DocumentKind | null>(null)
  const [pickedDoc, setPickedDoc] = useState<string | null>(null)

  const entry = sessions.find((s) => s.session.id === pickedSession) ?? sessions[0]
  const kinds = entry ? KINDS.filter((k) => entry.documents.some((d) => d.kind === k)) : []
  const kind = pickedKind !== null && kinds.includes(pickedKind) ? pickedKind : kinds[0]
  const ofKind = entry ? entry.documents.filter((d) => d.kind === kind) : []
  const chosen = ofKind.find((d) => d.id === pickedDoc) ?? ofKind[0] ?? null
  const { data, error, isFetching, isPlaceholderData } = useStoredAgentDocument(projectKey, itemNumber, chosen)

  if (!entry) return null

  const date = (iso: string) => new Date(iso).toLocaleDateString(i18n.language, { dateStyle: 'medium' })
  const live = entry.session.ended_at === null

  return (
    <section aria-label={t('tabs.documents')} className="space-y-3">
      {sessions.length > 1 ? (
        <Select
          id="item-documents-session"
          label={t('agentDocuments.session')}
          value={entry.session.id}
          onChange={(e) => setPickedSession(e.target.value)}
        >
          {sessions.map((s) => (
            <option key={s.session.id} value={s.session.id}>
              {t('agentDocuments.sessionOption', { title: s.session.title, date: date(s.session.created_at) })}
            </option>
          ))}
        </Select>
      ) : (
        <p className={`text-sm ${MUTED}`}>{entry.session.title}</p>
      )}
      {live && <p className={`text-xs ${MUTED}`}>{t('agentDocuments.live')}</p>}

      {kinds.length > 0 && (
        <div role="group" aria-label={t('agentDocuments.kind')} className="flex gap-1">
          {kinds.map((k) => (
            <button
              key={k}
              type="button"
              aria-pressed={k === kind}
              onClick={() => setPickedKind(k)}
              className={`rounded-md px-3 py-1 text-sm font-medium focus:outline-none focus:ring-2 focus:ring-indigo-500 ${
                k === kind
                  ? 'bg-indigo-600 text-white'
                  : 'bg-gray-100 text-gray-700 hover:bg-gray-200 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700'
              }`}
            >
              {t(`agentDocuments.${k}`)}
            </button>
          ))}
        </div>
      )}

      {ofKind.length > 1 && chosen && (
        <Select aria-label={t('agentDocuments.pick')} value={chosen.id} onChange={(e) => setPickedDoc(e.target.value)}>
          {ofKind.map((d) => (
            <option key={d.id} value={d.id}>
              {documentLabel(d.path, ofKind.map((o) => o.path))}
            </option>
          ))}
        </Select>
      )}

      {chosen &&
        (data ? (
          <AgentDocumentView
            path={data.path}
            updated={isPlaceholderData ? null : chosen.loom_updated_at}
            format="absolute"
            busy={isPlaceholderData}
            cut={data.cut}
            blocks={data.blocks}
          />
        ) : isFetching ? (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        ) : error ? (
          <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
            {getLocalizedError(error, t, 'agentDocuments.loadFailed')}
          </p>
        ) : null)}
    </section>
  )
}
