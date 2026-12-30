// Ported from loom internal/web/ui/src/api/gen.ts @ e68262ec: the subset the agent
// session components read. Loom's /api/v1 only ever gains fields (internal/web/api.fields),
// so these stay valid against a newer loom.

export type AskKind = 'question' | 'permission'
export type ItemKind = 'text' | 'thinking' | 'steps' | 'compacted' | 'note'
export type SessionGroup = 'needs_you' | 'your_turn' | 'working' | 'paused'
export type SessionStatus = 'Running' | 'Ready' | 'Loading' | 'Paused' | 'Prompting' | 'Deleting' | 'Recoverable'
export type StepState = 'pending' | 'done' | 'failed' | 'interrupted'
export type StopVerdict = 'needs_you' | 'done' | 'waiting' | 'stopped'
export type TurnFrom = 'you' | 'plugin' | 'peer' | 'task' | 'brief'
export type LoomSendMode = 'when_finished' | 'next_step' | 'now' | ''

export interface AskOption {
  label: string
  description: string
  preview?: string
}

export interface AskQuestion {
  question: string
  header: string
  multi: boolean
  options: AskOption[] | null
}

export interface Block {
  label: string
  text: string
  mono?: boolean
  cut?: boolean
}

export interface Suggestion {
  label: string
  persists?: boolean
}

export interface Ask {
  id: string
  kind: AskKind
  agent: string
  opened: string
  answering: boolean
  questions?: AskQuestion[]
  tool?: string
  summary?: string
  input?: Block[]
  suggestions?: Suggestion[]
}

export interface Wait {
  reason: string
  detail: string
}

/** The page a session wrote for the person: the screen's file, its change stamp, and whether it shows the latest state. */
export interface Mockup {
  screen: string
  changed: string
  fresh: boolean
}

/** A job's state; loom may send one this build doesn't know. */
export type JobState = 'held' | 'queued' | 'running' | 'done' | 'failed' | 'cancelled' | 'lost' | (string & {})

/** How a job's process ended: its exit code, and the signal that killed it. */
export interface Exit {
  code: number
  signal?: string
}

/** Loom's Job object, as it lists in a Session (loom docs/specs/web-api.md). Its text fields are free text. */
export interface Job {
  id: number
  state: JobState
  description: string
  command: string
  agent: string
  submitted: string
  started: string
  ended: string
  exit: Exit | null
  failure: string
  cancel_reason: string
  waiting: string
  parked: boolean
  paused: boolean
  pause_reclaimed: boolean
  forced: boolean
  control: string
  control_error: string
}

/** One page of a job's log, by byte offset: `start` and `end` are loom's, never a string length. */
export interface JobLog {
  text: string
  start: number
  end: number
  cut: boolean
  reset: boolean
}

/** Loom's Session object, as GET /sessions/{id} sends it (the fields Weaver reads). */
export interface Session {
  id: number
  title: string
  branch: string
  group: SessionGroup
  status: SessionStatus
  since: string
  wait: Wait
  last_message: string
  remote_url: string
  asks: Ask[] | null
  /** The session's loom jobs, null when loom sent none. */
  jobs: Job[] | null
  /** The Jobs button's label as loom words it; absent from an older loom. */
  jobs_label?: string
  /** The lowest running job's ID, 0 when none; absent from an older loom. */
  jobs_focus?: number
  verdict?: StopVerdict
  gist?: string
  mockup?: Mockup | null
  /** The size of the session's change against its base; absent from an older loom. */
  diff?: { added: number; removed: number }
  /** The session's flows (its design and plan documents); absent from an older loom. */
  flows?: FlowSummary[] | null
  /** The branch's tip, a full SHA; '' while loom doesn't know it; absent from a loom older than ADEVT-912. */
  head?: string
  /** Commits on the branch not on its base; meaningful only when `parity_known`. */
  ahead?: number
  /** Whether `ahead` is known (false while the session is paused). */
  parity_known?: boolean
  /** Push-on-commit's state; absent from a loom that predates it. */
  push?: SessionPush | null
  /** The messages Claude has not read yet, oldest first, null for none; absent from an older loom. */
  undelivered?: Undelivered[] | null
  /** When loom last cut the session's turn, RFC 3339; absent when it hasn't, and from an older loom. */
  interrupted_at?: string
}

/** A sent message Claude has not read yet (loom docs/specs/web-api.md, `undelivered`). */
export interface Undelivered {
  id: string
  text: string
  mode: LoomSendMode
  /** When loom took it, RFC 3339. */
  queued: string
  /** Loom still holds it, so it can be cancelled. */
  held: boolean
  /** Why it could not be delivered; loom drops such an entry after 10 minutes. */
  failed?: string
}

/** One slash command of a session, from loom's commandJSON (internal/web/reads.go). Its texts are loom's and its plugins'. */
export interface LoomCommand {
  /** Without the slash. */
  name: string
  description: string
  source: 'builtin' | 'plugin' | 'user' | 'project' | 'mcp'
  /** The plugin it comes from, '' for none. */
  plugin: string
  args: 'none' | 'optional' | 'required'
  /** A chat may run it. */
  runnable: boolean
  /** Why a chat may not, '' where it may. */
  refusal: string
}

export interface LoomCommands {
  commands: LoomCommand[] | null
  /** When the list last changed, RFC 3339. */
  at: string
}

/**
 * A session's push state (loom docs/specs/web-api.md, `Push`): whether its workspace pushes on commit, the last head
 * pushed since loom's daemon started and when (`''` for none), and the latest failure (`''` once a push succeeds)
 * and when. Times are RFC 3339.
 */
export interface SessionPush {
  auto: boolean
  head: string
  at: string
  error: string
  error_at: string
}

/** One of a session's flows, from loom's flowSummaryJSON (internal/web/flow.go). */
export interface FlowSummary {
  plan: string
  spec: string
  title: string
  part: string
  stage: string
  status: string
  kind: string
  run: string
  done: number
  total: number
  drafted: number
  asks: string
  phase: string
  updated: string
  unreadable: string
  spent: number | null
  replying: boolean
  pipeline: { id: string; state: string } | null
}

/** One hunk of a file's diff. `lines` and `cut` are null when loom sent none. */
export interface Hunk {
  header: string
  lines: string[] | null
  cut: number[] | null
}

export interface PatchFile {
  path: string
  old_path: string
  status: string
  binary: boolean
  added: number
  removed: number
  hunks: Hunk[] | null
  omitted: string
}

/** A session's change (loom docs/specs/web-api.md): against its base commit, or only what isn't committed. */
export interface Patch {
  base: string
  /** The session's HEAD the diff was read at; absent from a loom older than the reviewed-head guard. */
  head?: string
  /** What the files are against: `base` (all the session's work) or `head` (only what isn't committed); absent from a loom older than the mode, whose diff is against the base. */
  against?: 'base' | 'head'
  files: PatchFile[] | null
}

/** One line of a session's notices: what loom's land (or another action) reported. */
export interface Notice {
  text: string
  error: boolean
  at: string
}

/** What a land reports: the base it landed onto, the head it landed, whether it had already landed, and loom's notices. */
export interface Landed {
  base: string
  head: string
  already: boolean
  notices: Notice[] | null
}

/** What a push reports: loom's notices, and from a loom with push-on-commit the branch and the head it pushed. */
export interface Pushed {
  branch?: string
  head?: string
  notices: Notice[] | null
}

export interface MdNode {
  t: string
  v?: string
  level?: number
  start?: number
  lang?: string
  href?: string
  align?: string[]
  line?: number
  c?: (MdNode | null)[]
}

export interface Step {
  tool: string
  summary: string
  at: string
  state: StepState
  agent?: string
  finished: boolean
}

export interface Item {
  kind: ItemKind
  at: string
  blocks?: (MdNode | null)[]
  truncated?: boolean
  // A text item's raw Markdown, sent by a newer loom.
  text?: string
  error?: boolean
  total?: number
  failed?: number
  steps?: Step[]
}

export interface Turn {
  id: number
  at: string
  from: TurnFrom
  name: string
  text: string
  cut: boolean
  command: boolean
  partial: boolean
  items: Item[] | null
}

export interface Turns {
  conversation: string
  turns: Turn[] | null
  earlier: number | null
  reset: boolean
  skipped: number
}

/** GET /sessions/{id}/turns query: `before` or `after` (byte offsets), at most one. */
export interface TurnsParams {
  before?: string
  after?: string
  conversation?: string
}

export interface QuestionAnswerBody {
  labels?: string[]
  other?: string
  note?: string
}

export interface AnswerBody {
  answers?: Record<string, QuestionAnswerBody>
  chat?: boolean
  chat_text?: string
  allow?: boolean
  suggestion?: number
  message?: string
}
