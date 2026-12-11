// Pure rules of the agent environment forms. Kept free of `@/api/client` so a unit test can import it.
import type { TFunction } from 'i18next'
import type { AgentEnvCandidate, AgentEnvOption, AgentEnvPatch, AgentEnvVar } from '@/api/agentEnvTypes'

/** What the Add/Edit dialog holds. */
export interface AgentEnvFormState {
  name: string
  value: string
  secret: boolean
}

// The API's limits (model.MaxAgentEnvNameBytes and MaxAgentEnvValueBytes).
const MAX_NAME_BYTES = 128
const MAX_VALUE_BYTES = 8192
const NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/

const encoder = new TextEncoder()

/** Whether `value` holds a control character, as Go's `unicode.IsControl` counts them (C0, DEL and C1). */
function hasControlCharacter(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || (code >= 0x7f && code <= 0x9f)) return true
  }
  return false
}

/**
 * The i18n key of the first thing wrong with the form, or null. `existing` is the variable being
 * edited: a secret turned plain needs a new value, since the stored one is never shown to copy.
 */
export function agentEnvFormError(form: AgentEnvFormState, existing?: AgentEnvVar): string | null {
  if (!NAME_PATTERN.test(form.name)) return 'agentEnv.form.nameInvalid'
  if (encoder.encode(form.name).length > MAX_NAME_BYTES) return 'agentEnv.form.nameTooLong'
  if (encoder.encode(form.value).length > MAX_VALUE_BYTES) return 'agentEnv.form.valueTooLong'
  if (hasControlCharacter(form.value)) return 'agentEnv.form.valueInvalid'
  if (existing?.secret && !form.secret && form.value === '') return 'agentEnv.form.revealNeedsValue'
  return null
}

/**
 * The PATCH body that turns `existing` into the form. A secret's value field starts empty and an
 * empty one keeps the stored value, so only a plain variable can be emptied.
 */
export function agentEnvPatch(existing: AgentEnvVar, form: AgentEnvFormState): AgentEnvPatch {
  const patch: AgentEnvPatch = {}
  if (form.name !== existing.name) patch.name = form.name
  if (form.secret !== existing.secret) patch.secret = form.secret
  if (existing.secret) {
    if (form.value !== '') patch.value = form.value
  } else if (form.value !== (existing.value ?? '')) {
    patch.value = form.value
  }
  return patch
}

/** `list` with `name` added, or removed when it is there, sorted. */
export function sortedToggle(list: string[], name: string): string[] {
  const next = list.includes(name) ? list.filter((n) => n !== name) : [...list, name]
  return next.sort()
}

/** Whether two name lists hold the same names, in any order. */
export function sameNames(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  const sortedA = [...a].sort()
  const sortedB = [...b].sort()
  return sortedA.every((name, i) => name === sortedB[i])
}

/** One row of a repository's defaults checklist: a name, with every owner that defines it. */
export interface DefaultsRow {
  name: string
  secret: boolean
  owners: { owner: 'namespace' | 'project' | 'repository'; projectKey?: string }[]
  /** The repository defines the name itself, which wins over the namespace's and projects'. */
  overridden: boolean
  /** A stored default name that no owner defines. */
  missing: boolean
}

/**
 * The checklist's rows: one per candidate name, then one per stored name no candidate has. A stored
 * name the repository defines itself is not missing; a name nothing defines is.
 */
export function defaultsRows(candidates: AgentEnvCandidate[], storedNames: string[], ownNames: string[]): DefaultsRow[] {
  const byName = new Map<string, DefaultsRow>()
  for (const c of candidates) {
    const row = byName.get(c.name) ?? { name: c.name, secret: false, owners: [], overridden: false, missing: false }
    row.secret ||= c.secret
    row.overridden ||= c.overridden
    row.owners.push(c.owner === 'project' ? { owner: 'project', projectKey: c.project_key } : { owner: 'namespace' })
    byName.set(c.name, row)
  }
  for (const name of storedNames) {
    if (byName.has(name)) continue
    const own = ownNames.includes(name)
    byName.set(name, {
      name,
      secret: false,
      owners: own ? [{ owner: 'repository' }] : [],
      overridden: false,
      missing: !own,
    })
  }
  return [...byName.values()].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
}

/**
 * The names a start sends: the user's picks, or the repository's defaults until there are picks (null).
 * Kept in the options' order and limited to names that are options, so a pick left over from another
 * repository never goes out.
 */
export function agentEnvSelection(options: AgentEnvOption[], picks: string[] | null): string[] {
  return options.filter((o) => (picks ? picks.includes(o.name) : o.default)).map((o) => o.name)
}

/** Who defines a variable, in words: "Namespace", "Project {key}" or "Repository". */
export function agentEnvOwnerText(t: TFunction, owner: AgentEnvOption['owner'], projectKey?: string): string {
  switch (owner) {
    case 'namespace':
      return t('agentEnv.owner.namespace')
    case 'project':
      return t('agentEnv.owner.project', { key: projectKey ?? '' })
    case 'repository':
      return t('agentEnv.owner.repository')
  }
}

/** `selection` with `name` added, or removed when it is there, in the options' order; a name that is not an option changes nothing. */
export function toggleAgentEnvPick(selection: string[], name: string, options: AgentEnvOption[]): string[] {
  const next = selection.includes(name) ? selection.filter((n) => n !== name) : [...selection, name]
  return agentEnvSelection(options, next)
}
