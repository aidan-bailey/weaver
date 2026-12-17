import { useId, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import type { AssistantToolSetOption } from '@/api/assistantAgents'
import { agentIcon } from '@/utils/agentIcons'
import { placeKeys, ruleLabelKeys, toolSetSplit, type AgentPlace } from '@/utils/assistantAgents'
import { radioKeyTarget, tabbableRadioIndex } from '@/utils/radioGroupKeys'

const legendClass = 'block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1'
const hintClass = 'text-xs text-gray-500 dark:text-gray-400'

/**
 * The agent's icon, one of the names code offers (`icons`). An icon a newer
 * server stored and this build can't draw stays selected and shows the
 * fallback icon, so a save never changes it unasked. The icons are one Tab stop (the
 * selected one, else the first): the arrow keys move the selection and the focus, Home and
 * End go to the ends.
 */
export function AgentIconPicker({
  icons,
  value,
  onChange,
}: {
  icons: string[]
  value: string
  onChange: (icon: string) => void
}) {
  const { t } = useTranslation()
  const labelId = useId()
  const names = value && !icons.includes(value) ? [...icons, value] : icons
  const tabbable = tabbableRadioIndex(names.length, names.indexOf(value))
  const onKeyDown = (e: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    const target = radioKeyTarget(e.key, index, names.length)
    if (target === null) return
    e.preventDefault()
    onChange(names[target])
    const radios = e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')
    radios?.[target]?.focus()
  }
  return (
    <div>
      <span id={labelId} className={legendClass}>
        {t('assistantAgents.form.icon')}
      </span>
      <div role="radiogroup" aria-labelledby={labelId} className="flex flex-wrap gap-2">
        {names.map((name, index) => {
          const Icon = agentIcon(name)
          const selected = name === value
          return (
            <button
              key={name}
              type="button"
              role="radio"
              aria-checked={selected}
              aria-label={name}
              tabIndex={index === tabbable ? 0 : -1}
              onClick={() => onChange(name)}
              onKeyDown={(e) => onKeyDown(e, index)}
              className={`flex h-9 w-9 items-center justify-center rounded-md border focus:outline-none focus:ring-2 focus:ring-indigo-500 ${
                selected
                  ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300'
                  : 'border-gray-300 text-gray-600 hover:bg-gray-50 dark:border-gray-600 dark:text-gray-300 dark:hover:bg-gray-800'
              }`}
            >
              <Icon className="h-4 w-4" aria-hidden="true" />
            </button>
          )
        })}
      </div>
    </div>
  )
}

/** A tool set's tools that run without asking and those that ask first. */
function ToolLines({ set, id }: { set: AssistantToolSetOption; id?: string }) {
  const { t } = useTranslation()
  const { noAsk, asks } = toolSetSplit(set)
  return (
    <div id={id} className={`space-y-0.5 ${hintClass}`}>
      {noAsk.length > 0 && <p>{t('assistantAgents.form.toolsNoAsk', { tools: noAsk.join(', ') })}</p>}
      <p>{asks.length > 0 ? t('assistantAgents.form.toolsAsk', { tools: asks.join(', ') }) : t('assistantAgents.form.toolsAskNone')}</p>
    </div>
  )
}

const optionClass = 'rounded-md border border-gray-200 p-3 dark:border-gray-700'

/**
 * The tool set: a custom agent picks one of code's sets, each listing its
 * tools and which of them ask; a built-in's comes from code and shows as text.
 */
export function ToolSetPicker({
  sets,
  value,
  onChange,
  builtin,
  changedNote,
}: {
  sets: AssistantToolSetOption[]
  value: string
  onChange: (name: string) => void
  builtin: boolean
  /** Shown under the options: a saved agent's set is about to change. */
  changedNote?: string
}) {
  const { t } = useTranslation()
  const labelId = useId()
  const optionId = useId()
  if (builtin) {
    const set = sets.find((s) => s.name === value)
    return (
      <div>
        <span className={legendClass}>{t('assistantAgents.form.toolSet')}</span>
        <div className={optionClass}>
          <p className="font-mono text-sm text-gray-900 dark:text-gray-100">{value}</p>
          {set && <ToolLines set={set} />}
          <p className={`mt-1 ${hintClass}`}>{t('assistantAgents.form.builtinFixed')}</p>
        </div>
      </div>
    )
  }
  return (
    <div>
      <span id={labelId} className={legendClass}>
        {t('assistantAgents.form.toolSet')}
      </span>
      <div role="radiogroup" aria-labelledby={labelId} className="space-y-2">
        {sets.map((set) => {
          const id = `${optionId}-${set.name}`
          return (
            <div key={set.name} className={optionClass}>
              <div className="flex items-center gap-2">
                <input
                  type="radio"
                  id={id}
                  name={`${optionId}-tool-set`}
                  value={set.name}
                  checked={set.name === value}
                  onChange={() => onChange(set.name)}
                  aria-describedby={`${id}-tools`}
                  className="h-4 w-4 text-indigo-600 focus:ring-indigo-500"
                />
                <label htmlFor={id} className="font-mono text-sm text-gray-900 dark:text-gray-100">
                  {set.name}
                </label>
              </div>
              <div className="ml-6">
                <ToolLines set={set} id={`${id}-tools`} />
              </div>
            </div>
          )
        })}
      </div>
      {changedNote && <p className="mt-2 text-xs text-amber-600 dark:text-amber-400">{changedNote}</p>}
    </div>
  )
}

/**
 * Where the agent runs. A new agent picks (`places` lists what the API offers;
 * with one the choice is made), each place saying what it means; a saved
 * agent's place never changes, so it shows as text.
 */
export function PlacePicker({
  places,
  value,
  onChange,
}: {
  places: AgentPlace[]
  value: AgentPlace
  /** Absent for a saved agent: the place shows read-only. */
  onChange?: (place: AgentPlace) => void
}) {
  const { t } = useTranslation()
  const labelId = useId()
  const optionId = useId()
  if (!onChange) {
    return (
      <div>
        <span className={legendClass}>{t('assistantAgents.form.place')}</span>
        <div className={optionClass}>
          <p className="text-sm text-gray-900 dark:text-gray-100">{t(placeKeys(value).label)}</p>
          <p className={hintClass}>{t(placeKeys(value).description)}</p>
        </div>
      </div>
    )
  }
  return (
    <div>
      <span id={labelId} className={legendClass}>
        {t('assistantAgents.form.place')}
      </span>
      <div role="radiogroup" aria-labelledby={labelId} className="space-y-2">
        {places.map((place) => {
          const id = `${optionId}-${place}`
          const keys = placeKeys(place)
          return (
            <div key={place} className={optionClass}>
              <div className="flex items-center gap-2">
                <input
                  type="radio"
                  id={id}
                  name={`${optionId}-place`}
                  value={place}
                  checked={place === value}
                  onChange={() => onChange(place)}
                  aria-describedby={`${id}-description`}
                  className="h-4 w-4 text-indigo-600 focus:ring-indigo-500"
                />
                <label htmlFor={id} className="text-sm text-gray-900 dark:text-gray-100">
                  {t(keys.label)}
                </label>
              </div>
              <p id={`${id}-description`} className={`ml-6 ${hintClass}`}>
                {t(keys.description)}
              </p>
            </div>
          )
        })}
      </div>
    </div>
  )
}

/**
 * A session agent's tool set: one of the names the API lists. While it lists
 * one, that one shows as text; the sets' tools are the chat sets' alone, so
 * none are listed.
 */
export function SessionToolSetPicker({
  sets,
  value,
  onChange,
}: {
  sets: readonly string[]
  value: string
  onChange: (name: string) => void
}) {
  const { t } = useTranslation()
  const labelId = useId()
  const optionId = useId()
  const names = value && !sets.includes(value) ? [...sets, value] : sets
  if (names.length <= 1) {
    return (
      <div>
        <span className={legendClass}>{t('assistantAgents.form.toolSet')}</span>
        <div className={optionClass}>
          <p className="font-mono text-sm text-gray-900 dark:text-gray-100">{value}</p>
          <p className={hintClass}>{t('assistantAgents.form.sessionToolSetFixed')}</p>
        </div>
      </div>
    )
  }
  return (
    <div>
      <span id={labelId} className={legendClass}>
        {t('assistantAgents.form.toolSet')}
      </span>
      <div role="radiogroup" aria-labelledby={labelId} className="space-y-2">
        {names.map((name) => {
          const id = `${optionId}-${name}`
          return (
            <div key={name} className={`${optionClass} flex items-center gap-2`}>
              <input
                type="radio"
                id={id}
                name={`${optionId}-tool-set`}
                value={name}
                checked={name === value}
                onChange={() => onChange(name)}
                className="h-4 w-4 text-indigo-600 focus:ring-indigo-500"
              />
              <label htmlFor={id} className="font-mono text-sm text-gray-900 dark:text-gray-100">
                {name}
              </label>
            </div>
          )
        })}
      </div>
    </div>
  )
}

/** A rule's label, or its raw name when this build has no words for it. */
function RuleLabel({ rule }: { rule: string }) {
  const { t } = useTranslation()
  const keys = ruleLabelKeys(rule)
  return <>{keys ? t(keys.label) : rule}</>
}

/**
 * The unattended rule: what a move may let the agent do. A custom agent
 * picks one, each option saying what it allows; a built-in's comes from code.
 */
export function UnattendedRulePicker({
  rules,
  value,
  onChange,
  builtin,
}: {
  rules: string[]
  value: string
  onChange: (rule: string) => void
  builtin: boolean
}) {
  const { t } = useTranslation()
  const labelId = useId()
  const optionId = useId()
  const describe = (rule: string) => {
    const keys = ruleLabelKeys(rule)
    return keys ? t(keys.description) : null
  }
  if (builtin) {
    const description = describe(value)
    return (
      <div>
        <span className={legendClass}>{t('assistantAgents.form.rule')}</span>
        <div className={optionClass}>
          <p className="text-sm text-gray-900 dark:text-gray-100">
            <RuleLabel rule={value} />
          </p>
          {description && <p className={hintClass}>{description}</p>}
          <p className={`mt-1 ${hintClass}`}>{t('assistantAgents.form.builtinFixed')}</p>
        </div>
      </div>
    )
  }
  const names = value && !rules.includes(value) ? [...rules, value] : rules
  return (
    <div>
      <span id={labelId} className={legendClass}>
        {t('assistantAgents.form.rule')}
      </span>
      <p className={`mb-2 ${hintClass}`}>{t('assistantAgents.form.ruleHint')}</p>
      <div role="radiogroup" aria-labelledby={labelId} className="space-y-2">
        {names.map((rule) => {
          const id = `${optionId}-${rule}`
          const description = describe(rule)
          return (
            <div key={rule} className={optionClass}>
              <div className="flex items-center gap-2">
                <input
                  type="radio"
                  id={id}
                  name={`${optionId}-rule`}
                  value={rule}
                  checked={rule === value}
                  onChange={() => onChange(rule)}
                  aria-describedby={description ? `${id}-description` : undefined}
                  className="h-4 w-4 text-indigo-600 focus:ring-indigo-500"
                />
                <label htmlFor={id} className="text-sm text-gray-900 dark:text-gray-100">
                  <RuleLabel rule={rule} />
                </label>
              </div>
              {description && (
                <p id={`${id}-description`} className={`ml-6 ${hintClass}`}>
                  {description}
                </p>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
