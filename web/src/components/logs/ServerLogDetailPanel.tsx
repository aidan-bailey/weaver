import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Filter, X } from 'lucide-react'
import type { ServerLogEntry, ServerLogFilter, ServerLogScope } from '@/api/serverLogs'
import { Spinner } from '@/components/ui/Spinner'
import { useServerLog } from '@/hooks/useServerLogs'
import { getLocalizedError, isNotFound } from '@/utils/apiError'
import { localTimeFormatter } from '@/utils/localTime'
import { formatLogBytes, formatLogDuration, logItemPath } from '@/utils/serverLogs'

interface ServerLogDetailPanelProps {
  scope: ServerLogScope
  entryId: string
  onClose: () => void
  onFilter: (patch: Partial<ServerLogFilter>) => void
}

interface Field {
  key: string
  label: string
  value: ReactNode
}

const LINK_CLASS = 'text-indigo-600 hover:text-indigo-800 dark:text-indigo-400 dark:hover:text-indigo-300'

/** One entry in full: its fields, and its metadata as formatted JSON. Every value is drawn as text. */
export function ServerLogDetailPanel({ scope, entryId, onClose, onFilter }: ServerLogDetailPanelProps) {
  const { t, i18n } = useTranslation()
  const { data: entry, error, isPending } = useServerLog(scope, entryId)

  function filterButton(text: string, patch: Partial<ServerLogFilter>) {
    return (
      <button
        type="button"
        onClick={() => onFilter(patch)}
        className={`${LINK_CLASS} break-all text-start focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500`}
      >
        {text}
      </button>
    )
  }

  function fieldsOf(e: ServerLogEntry): Field[] {
    const formatTime = localTimeFormatter(i18n.language)
    const itemLink = logItemPath(e)
    const fields: (Field | null)[] = [
      { key: 'time', label: t('logs.detail.field.time'), value: formatTime(e.time) },
      { key: 'kind', label: t('logs.detail.field.kind'), value: t(`logs.kind.${e.kind}`) },
      { key: 'source', label: t('logs.detail.field.source'), value: e.source },
      { key: 'name', label: t('logs.detail.field.name'), value: e.name },
      e.trigger ? { key: 'trigger', label: t('logs.detail.field.trigger'), value: e.trigger } : null,
      {
        key: 'outcome',
        label: t('logs.detail.field.outcome'),
        value: <span className={e.outcome === 'error' ? 'text-red-600 dark:text-red-400' : ''}>{t(`logs.outcome.${e.outcome}`)}</span>,
      },
      e.error_key ? { key: 'error', label: t('logs.detail.field.error'), value: t(`errors.${e.error_key}`, { defaultValue: e.error_key }) } : null,
      { key: 'duration', label: t('logs.detail.field.duration'), value: formatLogDuration(e.duration_ms) },
      e.request_id ? { key: 'request', label: t('logs.detail.field.request'), value: filterButton(e.request_id, { request: e.request_id }) } : null,
      e.method ? { key: 'method', label: t('logs.detail.field.method'), value: e.method } : null,
      e.path ? { key: 'path', label: t('logs.detail.field.path'), value: e.path } : null,
      e.status ? { key: 'status', label: t('logs.detail.field.status'), value: String(e.status) } : null,
      e.remote_addr ? { key: 'remoteAddr', label: t('logs.detail.field.remoteAddr'), value: e.remote_addr } : null,
      e.user_agent ? { key: 'userAgent', label: t('logs.detail.field.userAgent'), value: e.user_agent } : null,
      e.attempt ? { key: 'attempt', label: t('logs.detail.field.attempt'), value: String(e.attempt) } : null,
      { key: 'actor', label: t('logs.detail.field.actor'), value: t(`logs.actor.${e.actor_type}`) },
      e.user_id ? { key: 'user', label: t('logs.detail.field.user'), value: filterButton(e.user_email || e.user_id, { user: e.user_id }) } : null,
      e.key_id ? { key: 'key', label: t('logs.detail.field.key'), value: filterButton(e.key_name || e.key_id, { key: e.key_id }) } : null,
      e.key_type ? { key: 'keyType', label: t('logs.detail.field.keyType'), value: e.key_type } : null,
      e.namespace_slug ? { key: 'namespace', label: t('logs.detail.field.namespace'), value: e.namespace_slug } : null,
      e.namespace_id ? { key: 'namespaceId', label: t('logs.detail.field.namespaceId'), value: e.namespace_id } : null,
      e.project_id ? { key: 'project', label: t('logs.detail.field.project'), value: e.project_id } : null,
      e.work_item_id ? { key: 'workItem', label: t('logs.detail.field.workItem'), value: e.work_item_id } : null,
      e.item_display_id
        ? {
            key: 'item',
            label: t('logs.detail.field.item'),
            value: (
              <span className="inline-flex items-center gap-2">
                {itemLink ? (
                  <Link to={itemLink} className={LINK_CLASS}>
                    {e.item_display_id}
                  </Link>
                ) : (
                  e.item_display_id
                )}
                <button
                  type="button"
                  aria-label={`${t('logs.filter.item')}: ${e.item_display_id}`}
                  onClick={() => onFilter({ item: e.item_display_id })}
                  className={`${LINK_CLASS} rounded focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500`}
                >
                  <Filter className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              </span>
            ),
          }
        : null,
      e.session_id ? { key: 'session', label: t('logs.detail.field.session'), value: filterButton(e.session_id, { session: e.session_id }) } : null,
      // The session filter matches an entry's session ID or its conversation ID.
      e.conversation_id
        ? { key: 'conversation', label: t('logs.detail.field.conversation'), value: filterButton(e.conversation_id, { session: e.conversation_id }) }
        : null,
      e.size_bytes ? { key: 'size', label: t('logs.detail.field.size'), value: formatLogBytes(e.size_bytes) } : null,
    ]
    return fields.filter((f): f is Field => f !== null)
  }

  function renderBody() {
    if (isPending) {
      return (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      )
    }
    if (error) {
      return isNotFound(error) ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('logs.detail.gone')}</p>
      ) : (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(error, t, 'logs.loadError')}
        </p>
      )
    }
    const metadata = entry.metadata && Object.keys(entry.metadata).length > 0 ? entry.metadata : undefined
    return (
      <>
        <dl className="space-y-2 text-sm">
          {fieldsOf(entry).map((field) => (
            <div key={field.key}>
              <dt className="text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-gray-400">{field.label}</dt>
              <dd className="break-words text-gray-900 dark:text-gray-100">{field.value}</dd>
            </div>
          ))}
        </dl>
        {metadata && (
          <div className="mt-4">
            <h4 className="mb-1 text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-gray-400">{t('logs.detail.metadata')}</h4>
            <pre className="overflow-x-auto rounded-md bg-gray-50 p-3 text-xs text-gray-800 dark:bg-gray-800 dark:text-gray-200">
              {JSON.stringify(metadata, null, 2)}
            </pre>
          </div>
        )}
      </>
    )
  }

  return (
    <aside
      aria-label={t('logs.detail.title')}
      className="w-full max-h-(--app-fill-h) overflow-y-auto overscroll-contain rounded-lg border border-gray-200 bg-white p-4 dark:border-gray-700 dark:bg-gray-900 xl:sticky-below-header xl:w-96 xl:shrink-0"
    >
      <div className="mb-3 flex items-center justify-between gap-2">
        <h3 className="text-sm font-semibold text-gray-900 dark:text-gray-100">{t('logs.detail.title')}</h3>
        <button
          type="button"
          aria-label={t('logs.detail.close')}
          onClick={onClose}
          className="rounded p-1 text-gray-500 hover:bg-gray-100 hover:text-gray-700 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-200"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      </div>
      {renderBody()}
    </aside>
  )
}
