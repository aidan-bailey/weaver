// Answer drafts and bodies, ported from loom internal/web/ui/src/commands/asks.ts
// (allowArgs, answerBody), store/drafts.ts (the draft shapes) and lib/utf8.ts @ e68262ec.
import type { AnswerBody, Ask, QuestionAnswerBody } from '@/api/loomTypes'

/** The limit, in UTF-8 bytes, loom holds a reply or an answer's text to (64 KiB). */
export const MAX_MESSAGE_BYTES = 65536

const encoder = new TextEncoder()

/** utf8Length is the number of bytes text takes as UTF-8, which is what loom counts. */
export function utf8Length(text: string): number {
  return encoder.encode(text).length
}

/** One question's unsent answer: the labels picked (in pick order), the Other text and the note. */
export interface QuestionDraft {
  labels: string[]
  other: string
  note: string
}

/** A question ask's unsent answers, keyed by the question's text. */
export interface AskDraft {
  answers: Record<string, QuestionDraft>
}

export const emptyAnswer = (): QuestionDraft => ({ labels: [], other: '', note: '' })

export function emptyDraft(ask: Ask): AskDraft {
  const answers: Record<string, QuestionDraft> = {}
  for (const q of ask.questions ?? []) answers[q.question] = emptyAnswer()
  return { answers }
}

/** pickOption picks a label: single-select keeps only it and clears Other; multi-select toggles it. */
export function pickOption(a: QuestionDraft, label: string, multi: boolean): QuestionDraft {
  if (!multi) return { ...a, labels: [label], other: '' }
  const labels = a.labels.includes(label) ? a.labels.filter((l) => l !== label) : [...a.labels, label]
  return { ...a, labels }
}

/** setOther sets the Other text; on a single-select question a non-empty Other drops the label. */
export function setOther(a: QuestionDraft, other: string, multi: boolean): QuestionDraft {
  return { ...a, other, labels: !multi && other !== '' ? [] : a.labels }
}

/** tooLong: an Other text or a note, trimmed, is over loom's limit. */
export function tooLong(draft: AskDraft): boolean {
  return Object.values(draft.answers).some(
    (a) => utf8Length(a.other.trim()) > MAX_MESSAGE_BYTES || utf8Length(a.note.trim()) > MAX_MESSAGE_BYTES,
  )
}

/**
 * answerBody is the body Answer sends, or null while Answer is off: until every question has a
 * label or an Other text, and while a text that would be sent is over the limit. Texts are trimmed
 * and left out when empty; a single-select question carries its last label, else its Other text.
 */
export function answerBody(ask: Ask, draft: AskDraft | undefined): AnswerBody | null {
  const questions = ask.questions ?? []
  if (questions.length === 0 || draft === undefined) return null
  const answers: Record<string, QuestionAnswerBody> = {}
  for (const question of questions) {
    const typed = draft.answers[question.question]
    if (typed === undefined) return null
    let other = typed.other.trim()
    if (typed.labels.length === 0 && other === '') return null
    let labels = typed.labels
    if (!question.multi && labels.length > 0) {
      labels = labels.slice(-1)
      other = ''
    }
    const note = typed.note.trim()
    if (utf8Length(other) > MAX_MESSAGE_BYTES || utf8Length(note) > MAX_MESSAGE_BYTES) return null
    const answer: QuestionAnswerBody = { labels }
    if (other !== '') answer.other = other
    if (note !== '') answer.note = note
    answers[question.question] = answer
  }
  return { answers }
}

/** allowBody is a permission Allow: 0 is the plain Allow, n >= 1 the ask's n-th suggestion. */
export function allowBody(ask: Ask, suggestion: number): AnswerBody {
  if (suggestion === 0) return { allow: true }
  if (ask.suggestions?.[suggestion - 1] === undefined) {
    throw new Error(`ask ${ask.id} has no suggestion ${suggestion}`)
  }
  return { allow: true, suggestion }
}

/** suggestionPersists: Claude would save the n-th suggestion as a rule (0 never does). */
export function suggestionPersists(ask: Ask, suggestion: number): boolean {
  return suggestion > 0 && ask.suggestions?.[suggestion - 1]?.persists === true
}

/** isPlanApproval: a permission ask that Claude's plan mode raises to approve a plan (the ExitPlanMode tool). */
export function isPlanApproval(ask: Ask): boolean {
  return ask.kind === 'permission' && ask.tool === 'ExitPlanMode'
}
