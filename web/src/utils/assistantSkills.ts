/**
 * Pure helpers of the assistant skills feature: the invocation token rule the
 * picker and the Send box share with the server, the picker's list, and the
 * form checks. The server stays the authority: keep the token rule in step
 * with parseSkillInvocation (api/internal/service/assistant_skill_invoke.go)
 * and the limits with validateAssistantSkill (assistant_skill.go).
 *
 * This module must stay free of `@/api/client` (directly or through imports)
 * so unit tests can import it.
 */
import type { AssistantItemRef, AssistantPageContext, AssistantTab } from '@/api/assistantTypes'
import type {
  AssistantSkillInput,
  AssistantSkillScope,
  AssistantSkillsInEffect,
  AssistantSkillSummary,
  AssistantSkillVersion,
} from '@/api/assistantSkillTypes'

export const SKILL_NAME_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/
export const SKILL_MAX_BODY_BYTES = 16384
export const SKILL_MAX_DESCRIPTION = 200

const PERSONAL_PREFIX = 'me:'
const RESERVED_NAME = 'me'

// Go's \s is ASCII-only (tab, newline, form feed, carriage return, space),
// unlike JavaScript's, so spell it out: a no-break space does not end a token.
const TOKEN_PATTERN = /^\/([A-Za-z0-9:-]+)(?:[\t\n\f\r ]|$)/
/** A character an invocation's name may hold. */
export const SKILL_CHARS = /[A-Za-z0-9:-]/

export function utf8Bytes(s: string): number {
  return new TextEncoder().encode(s).length
}

/** The leading `/name` or `/me:name` of a message, or null for plain text. Same rule as the server. */
export function parseSkillToken(text: string): { token: string; personal: boolean; name: string } | null {
  const m = TOKEN_PATTERN.exec(text.trim())
  if (!m) return null
  const token = m[1]
  if (token.startsWith(PERSONAL_PREFIX)) {
    return { token, personal: true, name: token.slice(PERSONAL_PREFIX.length) }
  }
  return { token, personal: false, name: token }
}

/**
 * What the person has typed of a command, for the picker: the text between the
 * leading slash and the caret, or null when the picker should be closed (the
 * slash is not the first character, the caret is before it, or the text up to
 * the caret is not a token the server would read). `chars` matches a character
 * a name may hold, here and in `applySkillPick`.
 */
export function pickerQuery(text: string, caret: number, chars: RegExp = SKILL_CHARS): string | null {
  if (!text.startsWith('/') || caret < 1) return null
  const typed = text.slice(1, caret)
  return Array.from(typed).every((c) => chars.test(c)) ? typed : null
}

/**
 * The text after a pick: the command (with its slash) replaces the token being
 * typed, one space or tab right after the token is dropped, the rest of the
 * message stays, and the caret lands after the inserted `command `.
 */
export function applySkillPick(text: string, command: string, chars: RegExp = SKILL_CHARS): { text: string; caret: number } {
  let end = text.startsWith('/') ? 1 : 0
  while (end > 0 && end < text.length && chars.test(text[end])) end++
  const rest = text.slice(end).replace(/^[\t ]/, '')
  const inserted = `${command} `
  return { text: inserted + rest, caret: inserted.length }
}

export type PickerEntry = {
  command: string
  scope: AssistantSkillScope
  description: string
  group: 'shared' | 'personal'
}

function byName(a: AssistantSkillSummary, b: AssistantSkillSummary): number {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0
}

/**
 * The picker's list for a typed query: name-prefix matches first, then skills
 * that match elsewhere in the name or in the description; within each, shared
 * before personal, each sorted by name. The `me:` prefix narrows to personal.
 */
export function pickerEntries(skills: AssistantSkillsInEffect, query: string): PickerEntry[] {
  const lower = query.toLowerCase()
  const personalOnly = lower.startsWith(PERSONAL_PREFIX)
  const needle = personalOnly ? lower.slice(PERSONAL_PREFIX.length) : lower

  const tiers: PickerEntry[][] = [[], []]
  const add = (list: AssistantSkillSummary[], group: PickerEntry['group']) => {
    for (const s of [...list].sort(byName)) {
      const name = s.name.toLowerCase()
      // `/me` already leads to the personal skills: they all start with `me:`.
      const prefixed = name.startsWith(needle) || (group === 'personal' && `${PERSONAL_PREFIX}${name}`.startsWith(lower))
      const tier = prefixed
        ? 0
        : name.includes(needle) || s.description.toLowerCase().includes(needle)
          ? 1
          : -1
      if (tier < 0) continue
      tiers[tier].push({
        command: group === 'personal' ? `/${PERSONAL_PREFIX}${s.name}` : `/${s.name}`,
        scope: s.scope,
        description: s.description,
        group,
      })
    }
  }
  if (!personalOnly) add(skills.shared, 'shared')
  add(skills.personal, 'personal')
  return tiers.flat()
}

/**
 * The namespace and project whose skills a message in the panel can invoke:
 * the item of the active item tab, else the item draft the first message will
 * create a chat for, else (General) the page the panel was opened on, unless
 * the person dropped that context.
 */
export function skillContextFor(
  tab: AssistantTab | undefined,
  draft: AssistantItemRef | null,
  pc: AssistantPageContext | null,
  dropped: boolean,
): { namespace?: string; projectKey?: string } {
  const item = tab?.kind === 'item' && tab.item ? tab.item : draft
  if (item) return { namespace: item.namespace, projectKey: item.project_key }
  if (dropped || !pc?.namespace) return {}
  return pc.project_key
    ? { namespace: pc.namespace, projectKey: pc.project_key }
    : { namespace: pc.namespace }
}

type SkillField = 'name' | 'description' | 'body'

/** Client-side copy of the server's checks; the values are `errors.*` i18n keys. */
export function skillFormErrors(input: AssistantSkillInput): Partial<Record<SkillField, string>> {
  const errors: Partial<Record<SkillField, string>> = {}

  if (input.name === RESERVED_NAME) {
    errors.name = 'errors.assistant_skill_name_reserved'
  } else if (!SKILL_NAME_PATTERN.test(input.name)) {
    errors.name = 'errors.assistant_skill_name_invalid'
  }

  const runes = [...input.description].length
  if (
    runes < 1 ||
    runes > SKILL_MAX_DESCRIPTION ||
    input.description.trim() === '' ||
    /\p{Cc}/u.test(input.description)
  ) {
    errors.description = 'errors.assistant_skill_description_invalid'
  }

  if (input.body.trim() === '') {
    errors.body = 'errors.assistant_skill_body_required'
  } else if (utf8Bytes(input.body) > SKILL_MAX_BODY_BYTES) {
    errors.body = 'errors.assistant_skill_body_too_long'
  }

  return errors
}

/** The version before `selected` in a newest-first history, or null for the first or an unknown one. */
export function previousVersion(versions: AssistantSkillVersion[], selected: number): number | null {
  const i = versions.findIndex((v) => v.version === selected)
  return i >= 0 && i + 1 < versions.length ? versions[i + 1].version : null
}
