// What an approval card shows for a write tool or `delete`: the call's input as
// a list, one row per target, so the user sees every change before approving.
// Pure: it imports only pure helpers, so a unit test can load it without the
// API client. The input is untrusted model output, so each tool's required
// keys are checked and any other shape gives null (the card then shows the
// summary line); nothing here reaches a query or an API path. Field names and
// values show as the model sent them, the way the summary line shows them.
import { bareToolName } from './assistantRefresh'
import { formatDuration } from './duration'

/** The tools whose approval the batch list draws. */
export const BATCH_TOOLS = [
  'create_items',
  'update_items',
  'add_comments',
  'add_attachments',
  'relate_items',
  'log_time',
  'update_project',
  'delete',
  'split_item',
  'save_labels',
] as const

export type BatchTool = (typeof BATCH_TOOLS)[number]

/** A value as the card shows it: in full, as long text to expand, or as a clear. */
export type BatchValue = { kind: 'text'; text: string } | { kind: 'long'; text: string } | { kind: 'cleared' }

export type BatchField = { name: string; value: BatchValue }

/** A row's badges; each is a key under `assistant.batch.mark`. */
export type BatchMark =
  | 'new'
  | 'change'
  | 'edit'
  | 'remove'
  | 'delete'
  | 'internal'
  | 'member'
  | 'milestone'
  | 'queue'
  | 'project'
  | 'split'

export type BatchTone = 'add' | 'change' | 'remove'

export type BatchRow = { marks: BatchMark[]; tone: BatchTone; target: string; fields: BatchField[] }

/** A fixed line under the rows, a key under `assistant.batch`: `workflow_delete` is `workflowDeleteNote`. */
export type BatchNote = 'workflow_delete'

export type ApprovalBatch = { tool: BatchTool; head: BatchField[]; rows: BatchRow[]; note?: BatchNote }

type Rec = Record<string, unknown>

// A string longer than this, or one with a line break, shows as long text.
const SHORT_MAX = 80

function isRecord(v: unknown): v is Rec {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function isName(v: unknown): v is string {
  return typeof v === 'string' && v.trim() !== ''
}

function isNameList(v: unknown): v is string[] {
  return Array.isArray(v) && v.length > 0 && v.every(isName)
}

function textValue(s: string): BatchValue {
  if (s === '') return { kind: 'cleared' }
  if (Array.from(s).length > SHORT_MAX || s.includes('\n')) return { kind: 'long', text: s }
  return { kind: 'text', text: s }
}

function isRelation(v: unknown): v is { type: string; target: string } {
  return isRecord(v) && isName(v.type) && isName(v.target)
}

/** Any value of a field the card does not single out, shown compactly. */
function fieldValue(name: string, v: unknown): BatchValue {
  if (typeof v === 'string') return textValue(v)
  if (v === null) return { kind: 'cleared' }
  if (name === 'minutes' && typeof v === 'number' && Number.isInteger(v) && v > 0) {
    return { kind: 'text', text: formatDuration(v * 60) }
  }
  if (typeof v === 'number' || typeof v === 'boolean') return { kind: 'text', text: String(v) }
  if (Array.isArray(v)) {
    if (v.length === 0) return { kind: 'cleared' }
    if (v.every((x) => typeof x === 'string' || typeof x === 'number')) return textValue(v.join(', '))
    if (name === 'relations' && v.every(isRelation)) return textValue(v.map((r) => `${r.type} ${r.target}`).join(', '))
  }
  return textValue(JSON.stringify(v) ?? String(v))
}

/** The fields of an element, leaving out the keys the row already shows, in the order given then input order. */
function fieldsOf(el: Rec, skip: string[], first: string[] = []): BatchField[] {
  const keys = [...first.filter((k) => k in el), ...Object.keys(el).filter((k) => !first.includes(k))]
  return keys.filter((k) => !skip.includes(k) && el[k] !== undefined).map((name) => ({ name, value: fieldValue(name, el[name]) }))
}

/**
 * A list of records under `key`, each passing `ok`; absent counts as empty
 * when `optional`. Null when the list is malformed.
 */
function records(input: Rec, key: string, ok: (el: Rec) => boolean, optional = false): Rec[] | null {
  if (!(key in input) || input[key] === undefined) return optional ? [] : null
  const list = input[key]
  if (!Array.isArray(list) || !list.every((el) => isRecord(el) && ok(el))) return null
  if (!optional && list.length === 0) return null
  return list as Rec[]
}

function createItems(input: Rec): BatchRow[] | null {
  const items = records(input, 'items', (el) => isName(el.project) && isName(el.title))
  return items?.map((el) => ({
    marks: ['new'],
    tone: 'add',
    target: el.project as string,
    fields: fieldsOf(el, ['project'], ['title', 'type', 'parent']),
  })) ?? null
}

function updateItems(input: Rec): BatchRow[] | null {
  const updates = records(input, 'updates', (el) => isNameList(el.items))
  return updates?.map((el) => ({
    marks: [],
    tone: 'change',
    target: (el.items as string[]).join(', '),
    fields: fieldsOf(el, ['items']),
  })) ?? null
}

function addComments(input: Rec): BatchRow[] | null {
  const comments = records(input, 'comments', (el) => isName(el.item) && typeof el.body === 'string', true)
  const edits = records(
    input,
    'edits',
    (el) => isName(el.item) && isName(el.comment_id) && typeof el.body === 'string',
    true,
  )
  if (!comments || !edits) return null
  return [
    ...comments.map((el): BatchRow => ({
      marks: el.internal === true ? ['internal'] : [],
      tone: 'add',
      target: el.item as string,
      fields: fieldsOf(el, ['item', 'internal']),
    })),
    ...edits.map((el): BatchRow => ({
      marks: ['edit'],
      tone: 'change',
      target: el.item as string,
      fields: fieldsOf(el, ['item'], ['comment_id']),
    })),
  ]
}

// A file's content shows as sent: text as long text, base64 as its encoding.
function addAttachments(input: Rec): BatchRow[] | null {
  const files = records(
    input,
    'attachments',
    (el) => isName(el.item) && isName(el.filename) && (typeof el.content === 'string' || typeof el.content_base64 === 'string'),
  )
  return files?.map((el) => ({
    marks: [],
    tone: 'add',
    target: el.item as string,
    fields: fieldsOf(el, ['item'], ['filename', 'content_type', 'comment']),
  })) ?? null
}

function relateItems(input: Rec): BatchRow[] | null {
  const ok = (el: Rec) => isName(el.from) && isName(el.type) && isName(el.to)
  const add = records(input, 'add', ok, true)
  const remove = records(input, 'remove', ok, true)
  if (!add || !remove) return null
  const row = (el: Rec, remove: boolean): BatchRow => ({
    marks: remove ? ['remove'] : [],
    tone: remove ? 'remove' : 'add',
    target: `${el.from} ${el.type} ${el.to}`,
    fields: [],
  })
  return [...add.map((el) => row(el, false)), ...remove.map((el) => row(el, true))]
}

function logTime(input: Rec): BatchRow[] | null {
  const entries = records(input, 'entries', (el) => isName(el.item) && typeof el.minutes === 'number', true)
  const edits = records(input, 'edits', (el) => isName(el.item) && isName(el.entry_id), true)
  if (!entries || !edits) return null
  return [
    ...entries.map((el): BatchRow => ({ marks: [], tone: 'add', target: el.item as string, fields: fieldsOf(el, ['item']) })),
    ...edits.map((el): BatchRow => ({
      marks: ['edit'],
      tone: 'change',
      target: el.item as string,
      fields: fieldsOf(el, ['item'], ['entry_id']),
    })),
  ]
}

function splitItem(input: Rec): BatchRow[] | null {
  if (!isName(input.item)) return null
  const titles = input.titles ?? {}
  if (!isRecord(titles) || !Object.values(titles).every((v) => typeof v === 'string')) return null
  return [
    {
      marks: ['split'],
      tone: 'change',
      target: input.item,
      fields: Object.entries(titles).map(([name, v]) => ({ name, value: textValue(v as string) })),
    },
  ]
}

// The rows of `milestones` or `queues`: an element naming an existing one
// (under `key`) changes it, any other creates one and needs a name.
function subRows(input: Rec, list: 'milestones' | 'queues', key: 'milestone' | 'queue'): BatchRow[] | null {
  const els = records(input, list, (el) => (key in el ? isName(el[key]) : isName(el.name)), true)
  return els?.map((el) =>
    key in el
      ? { marks: [key, 'change'], tone: 'change', target: el[key] as string, fields: fieldsOf(el, [key]) }
      : { marks: [key, 'new'], tone: 'add', target: el.name as string, fields: fieldsOf(el, ['name']) },
  ) ?? null
}

function updateProject(input: Rec): BatchRow[] | null {
  const hasProject = 'project' in input
  if (hasProject === ('create' in input)) return null
  let head: BatchRow
  if (hasProject) {
    if (!isName(input.project)) return null
    head = { marks: ['project'], tone: 'change', target: input.project, fields: [] }
  } else {
    const c = input.create
    if (!isRecord(c) || !isName(c.key) || !isName(c.name)) return null
    if ('namespace' in c && c.namespace !== undefined && !isName(c.namespace)) return null
    const target = isName(c.namespace) ? `${c.namespace}/${c.key}` : c.key
    head = { marks: ['project', 'new'], tone: 'add', target, fields: [{ name: 'name', value: textValue(c.name) }] }
  }
  head.fields.push(...fieldsOf(input, Object.keys(input).filter((k) => k !== 'name' && k !== 'description'), ['name', 'description']))

  const members = records(input, 'members', (el) => isName(el.user), true)
  const milestones = subRows(input, 'milestones', 'milestone')
  const queues = subRows(input, 'queues', 'queue')
  if (!members || !milestones || !queues) return null
  return [
    head,
    ...members.map((el): BatchRow =>
      el.remove === true
        ? { marks: ['member', 'remove'], tone: 'remove', target: el.user as string, fields: [] }
        : { marks: ['member'], tone: 'change', target: el.user as string, fields: fieldsOf(el, ['user', 'remove']) },
    ),
    ...milestones,
    ...queues,
  ]
}

// The keys that name a label's scope; an entry gives at most one, none for a global label.
const LABEL_SCOPE_KEYS = ['namespace', 'project', 'repository'] as const

/**
 * How a row names a label: `global · <label>`, or `<scope key> <value> · <label>`.
 * Null when the entry gives two scopes or a scope that is not a name.
 */
function labelTarget(el: Rec, label: string): string | null {
  const given = LABEL_SCOPE_KEYS.filter((k) => k in el && el[k] !== undefined)
  if (given.length > 1) return null
  if (given.length === 0) return `global · ${label}`
  const value = el[given[0]]
  return isName(value) ? `${given[0]} ${value} · ${label}` : null
}

// An entry with `label` edits that label; any other creates one and needs a name.
function saveLabels(input: Rec): BatchRow[] | null {
  const els = records(input, 'labels', (el) => ('label' in el ? isName(el.label) : isName(el.name)))
  if (!els) return null
  const out: BatchRow[] = []
  for (const el of els) {
    const edit = 'label' in el
    const target = labelTarget(el, (edit ? el.label : el.name) as string)
    if (target === null) return null
    out.push(
      edit
        ? { marks: ['edit'], tone: 'change', target, fields: fieldsOf(el, ['label', ...LABEL_SCOPE_KEYS], ['name', 'color', 'description']) }
        : { marks: ['new'], tone: 'add', target, fields: fieldsOf(el, ['name', ...LABEL_SCOPE_KEYS], ['color', 'description']) },
    )
  }
  return out
}

// The keys that name a target of each kind `delete` takes, in display order.
const DELETE_TARGET_KEYS: Record<string, string[]> = {
  item: ['item'],
  comment: ['item', 'id'],
  attachment: ['item', 'id'],
  time_entry: ['item', 'id'],
  milestone: ['project', 'milestone'],
  queue: ['project', 'queue'],
  project: ['project'],
  transition_action: ['workflow', 'transition', 'id'],
  workflow: ['workflow'],
}

function deleteRows(input: Rec): BatchRow[] | null {
  const kind = input.kind
  if (kind === 'label') return deleteLabelRows(input)
  if (typeof kind !== 'string' || !Object.keys(DELETE_TARGET_KEYS).includes(kind)) return null
  const keys = DELETE_TARGET_KEYS[kind]
  const targets = records(input, 'targets', (el) => keys.every((k) => isName(el[k])))
  return targets?.map((el) => ({
    marks: ['delete'],
    tone: 'remove',
    target: keys.map((k) => el[k]).join(' · '),
    fields: [],
  })) ?? null
}

// A label target names the label and at most one scope.
function deleteLabelRows(input: Rec): BatchRow[] | null {
  const targets = records(input, 'targets', (el) => isName(el.label))
  if (!targets) return null
  const out: BatchRow[] = []
  for (const el of targets) {
    const target = labelTarget(el, el.label as string)
    if (target === null) return null
    out.push({ marks: ['delete'], tone: 'remove', target, fields: [] })
  }
  return out
}

const PARSERS: Record<BatchTool, (input: Rec) => BatchRow[] | null> = {
  create_items: createItems,
  update_items: updateItems,
  add_comments: addComments,
  add_attachments: addAttachments,
  relate_items: relateItems,
  log_time: logTime,
  update_project: updateProject,
  delete: deleteRows,
  split_item: splitItem,
  save_labels: saveLabels,
}

/**
 * The rows of a write or delete call an approval asks for, or null when the
 * tool is not one the list draws, the input is absent (dropped as too large)
 * or the input is not of the tool's shape.
 */
export function parseApprovalBatch(tool: string, input: unknown): ApprovalBatch | null {
  const name = bareToolName(tool)
  if (!(BATCH_TOOLS as readonly string[]).includes(name) || !isRecord(input)) return null
  const batchTool = name as BatchTool
  const rows = PARSERS[batchTool](input)
  if (!rows || rows.length === 0) return null
  const head: BatchField[] = batchTool === 'delete' ? [{ name: 'kind', value: textValue(input.kind as string) }] : []
  const batch: ApprovalBatch = { tool: batchTool, head, rows }
  if (batchTool === 'delete' && input.kind === 'workflow') batch.note = 'workflow_delete'
  return batch
}

/** The first max characters (code points) of the first line of a long text, with an ellipsis when cut. */
export function textStart(text: string, max = 60): string {
  const firstLine = text.split('\n')[0]
  const chars = Array.from(firstLine)
  if (chars.length <= max && firstLine.length === text.length) return text
  return chars.slice(0, max).join('').trimEnd() + '…'
}

/** A long text's length in characters (code points). */
export function textLength(text: string): number {
  return Array.from(text).length
}
