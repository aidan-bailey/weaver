import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { MdNode } from '@/api/loomTypes'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentDocument } from '@/hooks/useAgentSession'
import { documentLabel, fileName, type SessionDocument } from '@/utils/agentDocuments'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { getLocalizedError } from '@/utils/apiError'
import { formatRelativeTime } from '@/utils/duration'
import { localTimeFormatter } from '@/utils/localTime'
import { LoomMarkdown } from './LoomMarkdown'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface AgentDocumentViewProps {
  path: string
  /** When the document was last updated; `null` leaves the stamp out, as while a newer copy loads. */
  updated: string | null
  /** How the stamp reads: its age (the default), or the date and time in the user's locale and timezone. */
  format?: 'relative' | 'absolute'
  /** A newer copy is loading: the old one shows dimmed and `aria-busy`. */
  busy?: boolean
  /** The text was cut to fit; a muted line says so. */
  cut: boolean
  /** `null` or `undefined` (a document with no text) draws an empty document. */
  blocks: (MdNode | null)[] | null | undefined
}

/**
 * A document's facts line (its file name, the full path in a tooltip, and when it was updated) over its text,
 * drawn through `LoomMarkdown` as elements and text nodes. Used by the side panel and the item page.
 */
export function AgentDocumentView({ path, updated, format = 'relative', busy = false, cut, blocks }: AgentDocumentViewProps): ReactElement {
  const { t, i18n } = useTranslation()
  const when = updated ? (format === 'absolute' ? localTimeFormatter(i18n.language)(updated) : formatRelativeTime(updated)) : null
  return (
    <div aria-busy={busy || undefined} className={`flex h-full min-h-0 flex-col transition-opacity ${busy ? 'opacity-60' : ''}`}>
      <div className={`mb-2 flex items-center gap-2 border-b pb-2 text-sm ${BORDER}`}>
        <Tooltip content={path} className="min-w-0">
          <span className={`block truncate ${MUTED}`}>{fileName(path)}</span>
        </Tooltip>
        {when && <span className={`shrink-0 text-xs ${MUTED}`}>{t('agentDocuments.updated', { when })}</span>}
      </div>
      {cut && <p className={`mb-2 text-xs ${MUTED}`}>{t('agentDocuments.cut')}</p>}
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain text-sm text-gray-800 dark:text-gray-200">
        <LoomMarkdown variant="document" blocks={blocks ?? []} />
      </div>
    </div>
  )
}

interface AgentDocumentBodyProps {
  item: DockItem
  /** The tab's documents, newest first; at least one. */
  documents: SessionDocument[]
}

/**
 * The Design or Plan tab's body: a picker while the tab has several documents, then the picked document read
 * from loom. Mount it only while its tab shows, under a `key` of the tab: its query has no `enabled` flag, so a
 * mounted one reads the document. It stays mounted through an error and changes what it draws instead.
 */
export function AgentDocumentBody({ item, documents }: AgentDocumentBodyProps): ReactElement {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const [picked, setPicked] = useState<string | null>(null)
  // A pick no longer among the documents falls back to the first.
  const doc = documents.find((d) => d.path === picked) ?? documents[0]
  const { data, error, isFetching, isPlaceholderData } = useAgentDocument(item.projectKey, item.itemNumber, doc, ns)

  return (
    <div className="flex h-full min-h-0 flex-col">
      {documents.length > 1 && (
        <div className="mb-2">
          <Select aria-label={t('agentDocuments.pick')} value={doc.path} onChange={(e) => setPicked(e.target.value)}>
            {documents.map((d) => (
              <option key={d.path} value={d.path}>
                {documentLabel(d.path, documents.map((o) => o.path))}
              </option>
            ))}
          </Select>
        </div>
      )}
      <div className="min-h-0 flex-1">
        {data ? (
          <AgentDocumentView
            path={data.path}
            updated={isPlaceholderData ? null : doc.updated}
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
        ) : null}
      </div>
    </div>
  )
}
