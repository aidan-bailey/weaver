// Reads a message's text as loom holds it back into the person's words and the blocks the API put behind them. The
// writer is api/internal/service/agent_message.go; the fixtures in its testdata/agent_message, which both test, keep
// the two in step. Spec: docs/superpowers/specs/2026-12-23-agent-chat-tags-commands-attachments-design.md, "The text
// Weaver sends".
import type { AssistantStoredTag, AssistantTagKind } from '@/api/assistantTypes'

/** A file the message names, as its line in the text has it. */
export interface MessageFile {
  id: string
  name: string
  contentType: string
  size: number
}

export interface MessagePart {
  /** The person's words, trimmed. */
  said: string
  files: MessageFile[]
  tags: AssistantStoredTag[]
  /** What the agent was told about the tags, '' for none. */
  details: string
  /** Loom cut the text inside this part. */
  cut: boolean
}

/** What a message carries besides its words. */
export interface SendExtras {
  tags: AssistantStoredTag[]
  files: MessageFile[]
}

export const NO_EXTRAS: SendExtras = { tags: [], files: [] }

const FILES_HEAD = '[Weaver attachments: files on '
const FILES_TAIL =
  ' sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]'
const FILES_END = '[End attachments]'
// The first group is greedy, so a name may hold parentheses, and `s` lets it hold U+2028, which `.` alone does not match.
const FILE_LINE = /^- (.+) \(([^()]*), (\d+) bytes\) attachment_id ([0-9a-f]{8}-[0-9a-f-]{27})$/s

const TAGS_OPENING = '[Weaver tagged context: entities the user tagged in this message]'
const TAGS_END = '[End tagged context]'
const TAGS_PREFIX = 'Tags: '
const NAMESPACE_PATH = '/(?:d|[a-z][a-z0-9-]{1,29})/projects'
const PROJECT_PATH = `${NAMESPACE_PATH}/[A-Z][A-Z0-9]{1,4}`
const UUID = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
// The page the API gives each kind of tag (itemPath and its siblings in api/internal/service/assistant_tags.go). A
// record, so that the compiler asks for a new kind here: a tag list with a kind that is missing is read as words.
const TAG_PATHS: Record<AssistantTagKind, RegExp> = {
  work_item: new RegExp(`^${PROJECT_PATH}/items/[1-9][0-9]*$`),
  project: new RegExp(`^${PROJECT_PATH}$`),
  namespace: new RegExp(`^${NAMESPACE_PATH}$`),
  milestone: new RegExp(`^${PROJECT_PATH}/milestones/${UUID}$`),
  repository: new RegExp(`^${PROJECT_PATH}/repositories/${UUID}$`),
  memories: new RegExp(`^${PROJECT_PATH}/repositories/${UUID}/memories$`),
}

/** A block found in the lines; `next` is the index of the line after it. */
interface FileBlock {
  files: MessageFile[]
  next: number
}
interface TagBlock {
  tags: AssistantStoredTag[]
  details: string
  next: number
}

/** Whether a line is the opening line of a file block, whatever item it names; with `cut`, or the start of one. */
function opensFiles(line: string, cut = false): boolean {
  if (!line.startsWith(FILES_HEAD)) return cut && line !== '' && FILES_HEAD.startsWith(line)
  const rest = line.slice(FILES_HEAD.length)
  const space = rest.indexOf(' ')
  if (space < 0) return cut
  const tail = rest.slice(space)
  return space > 0 && (cut ? FILES_TAIL.startsWith(tail) : tail === FILES_TAIL)
}

function opensTags(line: string, cut = false): boolean {
  return cut ? line !== '' && TAGS_OPENING.startsWith(line) : line === TAGS_OPENING
}

/** Whether one is the start of the other: what a line that loom cut must be to have been `whole`, or to begin with it. */
function sharesStart(line: string, whole: string): boolean {
  return whole.startsWith(line) || line.startsWith(whole)
}

/** The file block that opens at `at`, or null: then the line is the person's own. */
function fileBlockAt(lines: string[], at: number, cut: boolean): FileBlock | null {
  if (!opensFiles(lines[at])) return null
  const files: MessageFile[] = []
  for (let i = at + 1; i < lines.length; i++) {
    const m = FILE_LINE.exec(lines[i])
    if (m) {
      files.push({ id: m[4], name: m[1], contentType: m[2], size: Number(m[3]) })
      continue
    }
    if (lines[i] === FILES_END) return files.length > 0 ? { files, next: i + 1 } : null
    // Only a line loom may have cut is dropped; prose under a typed opening line stays the person's.
    const cutHere = cut && i === lines.length - 1 && (sharesStart(lines[i], '- ') || FILES_END.startsWith(lines[i]))
    return cutHere ? { files, next: i + 1 } : null
  }
  return cut && files.length > 0 ? { files, next: lines.length } : null
}

/** The tag block that opens at `at`, or null: then the line is the person's own. */
function tagBlockAt(lines: string[], at: number, cut: boolean): TagBlock | null {
  const first = at + 2
  if (!opensTags(lines[at]) || first > lines.length) return null
  const tags = readTags(lines[at + 1])
  if (!tags) {
    const cutHere = cut && first === lines.length && sharesStart(lines[at + 1], TAGS_PREFIX + '[{')
    return cutHere ? { tags: [], details: '', next: first } : null
  }
  for (let i = first; i < lines.length; i++) {
    if (lines[i] === TAGS_END) return { tags, details: lines.slice(first, i).join('\n'), next: i + 1 }
    // The API lets no opening line into a block, so this one was typed and never ends: the real block is further on.
    if (opensFiles(lines[i]) || opensTags(lines[i])) return null
  }
  return cut ? { tags, details: lines.slice(first, -1).join('\n'), next: lines.length } : null
}

/** The tags of a `Tags:` line, or null when it is none. An empty list is none: the API writes no block without a tag. */
function readTags(line: string): AssistantStoredTag[] | null {
  if (!line.startsWith(TAGS_PREFIX)) return null
  let list: unknown
  try {
    list = JSON.parse(line.slice(TAGS_PREFIX.length))
  } catch {
    return null
  }
  if (!Array.isArray(list) || list.length === 0) return null
  const tags = list.map(readTag)
  return tags.every((tag) => tag !== null) ? tags : null
}

/**
 * One tag. A person can type the line, so a kind Weaver doesn't have is no tag, and `ref` is always an object. Only a
 * path of the shape Weaver writes for the kind is kept: another page of the app may act as soon as it opens.
 */
function readTag(value: unknown): AssistantStoredTag | null {
  if (typeof value !== 'object' || value === null) return null
  const { kind, label, path, ref } = value as Partial<Record<keyof AssistantStoredTag, unknown>>
  if (typeof kind !== 'string' || !Object.hasOwn(TAG_PATHS, kind) || typeof label !== 'string') return null
  const tag = {
    kind,
    label,
    ref: typeof ref === 'object' && ref !== null ? ref : { kind },
  } as AssistantStoredTag
  if (typeof path === 'string' && TAG_PATHS[tag.kind].test(path)) tag.path = path
  return tag
}

/**
 * The parts of a text as loom holds it: some words and the blocks that follow them. A plain text is one part. Claude
 * merges the messages queued during one turn, so a turn can have several, with blocks in the middle of its text.
 * `cut` says that loom cut the text's end.
 */
export function readAgentMessage(text: string, cut = false): MessagePart[] {
  const lines = text.split('\n')
  const parts: MessagePart[] = []
  let words: string[] = []
  let files: FileBlock | null = null
  let tags: TagBlock | null = null

  const endPart = () => {
    const part = {
      said: words.join('\n').trim(),
      files: files?.files ?? [],
      tags: tags?.tags ?? [],
      details: tags?.details ?? '',
      cut: false,
    }
    if (part.said || part.files.length > 0 || part.tags.length > 0) parts.push(part)
    words = []
    files = null
    tags = null
  }

  for (let i = 0; i < lines.length; ) {
    const line = lines[i]
    if (cut && i === lines.length - 1 && (opensFiles(line, true) || opensTags(line, true))) break
    const fileBlock = fileBlockAt(lines, i, cut)
    const tagBlock = fileBlock ? null : tagBlockAt(lines, i, cut)
    // One message has its words, then its files, then its tags, so anything out of that order is the next message.
    if (fileBlock) {
      if (files || tags) endPart()
      files = fileBlock
    } else if (tagBlock) {
      if (tags) endPart()
      tags = tagBlock
    } else {
      if ((files || tags) && line.trim() !== '') endPart()
      words.push(line)
    }
    i = (fileBlock ?? tagBlock)?.next ?? i + 1
  }
  endPart()

  if (parts.length === 0) parts.push({ said: '', files: [], tags: [], details: '', cut: false })
  parts[parts.length - 1].cut = cut
  return parts
}

/** Whether a line that loom may have cut can be the file's: it goes by the name, as the API writes it, and the id. */
function mayNameFile(line: string, file: MessageFile): boolean {
  const name = file.name.replace(/[\p{Cc}\p{Zl}\p{Zp}]+/gu, ' ')
  const id = /\) attachment_id ([0-9a-f-]*)$/.exec(line)?.[1] ?? ''
  return sharesStart(line, `- ${name.trim() === '' ? 'file' : name} (`) && file.id.startsWith(id)
}

/**
 * Whether `rest`, all that a cut text holds behind a message's words, may be the start of a block of these files, cut
 * before it names one whole. A tag block's start is told apart as soon as it differs from a file block's.
 */
export function mayStartFiles(rest: string, files: MessageFile[]): boolean {
  if ('\n\n'.startsWith(rest)) return true
  if (!rest.startsWith('\n\n')) return false
  const [opening, line, ...more] = rest.slice(2).split('\n')
  if (line === undefined) return opensFiles(opening, true)
  return opensFiles(opening) && more.length === 0 && files.some((file) => mayNameFile(line, file))
}
