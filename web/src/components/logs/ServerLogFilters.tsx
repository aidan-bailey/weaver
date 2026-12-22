import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import type {
  ServerLogActorType,
  ServerLogEntry,
  ServerLogFilter,
  ServerLogKind,
  ServerLogOutcome,
  ServerLogRange,
  ServerLogStatusClass,
} from '@/api/serverLogs'
import { Input } from '@/components/ui/Input'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { Select } from '@/components/ui/Select'
import { useAdminNamespaces } from '@/hooks/useAdmin'
import { chipValueLabel, isoToLocalInput, localInputToIso } from '@/utils/serverLogs'

const RANGES: readonly ServerLogRange[] = ['15m', '1h', '24h', '7d']
const KINDS: readonly ServerLogKind[] = ['api', 'action', 'task']
const ACTORS: readonly ServerLogActorType[] = ['user', 'api_key', 'system_key', 'agent_session', 'assistant', 'system', 'anonymous']
const STATUS_CLASSES: readonly ServerLogStatusClass[] = ['2xx', '3xx', '4xx', '5xx']
const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'] as const
const OUTCOMES: readonly ServerLogOutcome[] = ['ok', 'error']

const RANGE_LABEL_KEYS: Record<ServerLogRange, string> = {
  '15m': 'logs.filter.last15m',
  '1h': 'logs.filter.last1h',
  '24h': 'logs.filter.last24h',
  '7d': 'logs.filter.last7d',
}

/** The filters that name one thing, shown as chips that remove themselves. */
const CHIPS = [
  { key: 'request', labelKey: 'logs.filter.request' },
  { key: 'item', labelKey: 'logs.filter.item' },
  { key: 'session', labelKey: 'logs.filter.session' },
  { key: 'user', labelKey: 'logs.filter.user' },
  { key: 'key', labelKey: 'logs.filter.key' },
] as const

const CUSTOM = 'custom'

interface ServerLogFiltersProps {
  filter: ServerLogFilter
  onChange: (patch: Partial<ServerLogFilter>) => void
  /** The loaded rows, which name the user and key chips (an ID alone says nothing). */
  entries: readonly ServerLogEntry[]
  showNamespaceFilter: boolean
  search: string
  onSearchChange: (text: string) => void
}

/** The namespace choice of the system page: every namespace, none, or one. Loads every page of namespaces. */
function NamespaceFilter({ value, onChange }: { value: string | undefined; onChange: (namespace: string | undefined) => void }) {
  const { t } = useTranslation()
  const { data, hasNextPage, isFetchingNextPage, fetchNextPage } = useAdminNamespaces('')
  useEffect(() => {
    if (hasNextPage && !isFetchingNextPage) fetchNextPage()
  }, [hasNextPage, isFetchingNextPage, fetchNextPage])

  const namespaces = data?.pages.flatMap((page) => page.data) ?? []
  // A slug in the address that the list does not hold (yet) still shows as chosen.
  const known = value === undefined || value === 'none' || namespaces.some((ns) => ns.slug === value)
  return (
    <Select
      aria-label={t('logs.filter.namespace')}
      className="w-48"
      value={value ?? ''}
      onChange={(e) => onChange(e.target.value || undefined)}
    >
      <option value="">{t('logs.filter.allNamespaces')}</option>
      <option value="none">{t('logs.filter.noNamespace')}</option>
      {!known && <option value={value}>{value}</option>}
      {namespaces.map((ns) => (
        <option key={ns.id} value={ns.slug}>
          {ns.display_name || ns.slug}
        </option>
      ))}
    </Select>
  )
}

export function ServerLogFilters({ filter, onChange, entries, showNamespaceFilter, search, onSearchChange }: ServerLogFiltersProps) {
  const { t } = useTranslation()
  // "Custom range" has no value of its own in the URL until a time is typed, so choosing it is local state.
  const [customChosen, setCustomChosen] = useState(false)
  const timeValue = filter.range ?? (customChosen || filter.from || filter.to ? CUSTOM : '')

  function onTimeChange(value: string) {
    if (value === CUSTOM) {
      setCustomChosen(true)
      onChange({ range: undefined })
      return
    }
    setCustomChosen(false)
    onChange({ range: (value || undefined) as ServerLogRange | undefined, from: undefined, to: undefined })
  }

  const chips = CHIPS.filter((chip) => filter[chip.key])

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-start gap-2">
        <Select aria-label={t('logs.filter.time')} className="w-48" value={timeValue} onChange={(e) => onTimeChange(e.target.value)}>
          <option value="">{t('logs.filter.anyTime')}</option>
          {RANGES.map((range) => (
            <option key={range} value={range}>
              {t(RANGE_LABEL_KEYS[range])}
            </option>
          ))}
          <option value={CUSTOM}>{t('logs.filter.custom')}</option>
        </Select>
        {timeValue === CUSTOM && (
          <>
            <div className="flex max-w-full items-center gap-2">
              <label htmlFor="logs-from" className="min-w-12 text-sm text-gray-700 dark:text-gray-300 sm:min-w-0">
                {t('logs.filter.from')}
              </label>
              <Input
                id="logs-from"
                type="datetime-local"
                value={isoToLocalInput(filter.from)}
                onChange={(e) => onChange({ from: localInputToIso(e.target.value) })}
                className="w-52 max-w-full"
              />
            </div>
            <div className="flex max-w-full items-center gap-2">
              <label htmlFor="logs-to" className="min-w-12 text-sm text-gray-700 dark:text-gray-300 sm:min-w-0">
                {t('logs.filter.to')}
              </label>
              <Input
                id="logs-to"
                type="datetime-local"
                value={isoToLocalInput(filter.to)}
                onChange={(e) => onChange({ to: localInputToIso(e.target.value, true) })}
                className="w-52 max-w-full"
              />
            </div>
          </>
        )}
        <MultiSelect
          className="w-32"
          placeholder={t('logs.filter.kind')}
          options={KINDS.map((kind) => ({ value: kind, label: t(`logs.kind.${kind}`) }))}
          selected={filter.kind ?? []}
          onChange={(selected) => onChange({ kind: selected.length ? (selected as ServerLogKind[]) : undefined })}
        />
        <MultiSelect
          className="w-32"
          placeholder={t('logs.filter.actor')}
          options={ACTORS.map((actor) => ({ value: actor, label: t(`logs.actor.${actor}`) }))}
          selected={filter.actor ?? []}
          onChange={(selected) => onChange({ actor: selected.length ? (selected as ServerLogActorType[]) : undefined })}
        />
        <MultiSelect
          className="w-32"
          placeholder={t('logs.filter.status')}
          options={STATUS_CLASSES.map((status) => ({ value: status, label: status }))}
          selected={filter.status ?? []}
          onChange={(selected) => onChange({ status: selected.length ? (selected as ServerLogStatusClass[]) : undefined })}
        />
        <Select
          aria-label={t('logs.filter.method')}
          className="w-36"
          value={filter.method ?? ''}
          onChange={(e) => onChange({ method: e.target.value || undefined })}
        >
          <option value="">{t('logs.filter.anyMethod')}</option>
          {METHODS.map((method) => (
            <option key={method} value={method}>
              {method}
            </option>
          ))}
          {/* A method in the address that the menu lacks (a hand-edited URL) still shows as chosen. */}
          {filter.method && !(METHODS as readonly string[]).includes(filter.method) && (
            <option value={filter.method}>{filter.method}</option>
          )}
        </Select>
        <Select
          aria-label={t('logs.filter.outcome')}
          className="w-40"
          value={filter.outcome ?? ''}
          onChange={(e) => onChange({ outcome: (e.target.value || undefined) as ServerLogOutcome | undefined })}
        >
          <option value="">{t('logs.filter.anyOutcome')}</option>
          {OUTCOMES.map((outcome) => (
            <option key={outcome} value={outcome}>
              {t(`logs.outcome.${outcome}`)}
            </option>
          ))}
        </Select>
        {showNamespaceFilter && <NamespaceFilter value={filter.namespace} onChange={(namespace) => onChange({ namespace })} />}
        <div className="min-w-56 flex-1">
          <Input
            type="text"
            aria-label={t('logs.filter.search')}
            placeholder={t('logs.filter.search')}
            value={search}
            onChange={(e) => onSearchChange(e.target.value)}
          />
        </div>
      </div>
      {chips.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {chips.map((chip) => {
            const value = filter[chip.key] as string
            const text = `${t(chip.labelKey)}: ${chipValueLabel(chip.key, value, entries)}`
            return (
              <button
                key={chip.key}
                type="button"
                aria-label={t('logs.filter.remove', { filter: text })}
                onClick={() => onChange({ [chip.key]: undefined })}
                className="inline-flex max-w-full items-center gap-1 rounded-full bg-indigo-50 px-2.5 py-1 text-xs font-medium text-indigo-700 hover:bg-indigo-100 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:bg-indigo-900/30 dark:text-indigo-300 dark:hover:bg-indigo-900/50"
              >
                <span className="truncate">{text}</span>
                <X className="h-3 w-3 shrink-0" aria-hidden="true" />
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
