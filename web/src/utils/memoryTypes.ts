// Types for the repository memories API (GET /api/v1/repositories/{repoId}/memories and its
// history). Types only, no imports: the Vitest suites that import this file must not load
// the API client.

/** Who wrote a memory version. */
export type MemoryAuthor = 'claude' | 'human' | 'curation'

/** A live memory file as the list endpoint returns it. */
export interface MemoryFile {
  path: string
  version: number
  version_id: string
  content: string
  content_hash: string | null
  author: MemoryAuthor
  updated_at: string
  /** How many of the file's facts are no longer valid; 0 when facts are off. */
  invalid_facts: number
}

/** A memory file whose latest version is a deletion, returned under `include_deleted`. */
export interface MemoryDeletedFile {
  path: string
  version: number
  version_id: string
  author: MemoryAuthor
  deleted_at: string
}

/**
 * The memory list. `ever_written` is true once the repository held any file, deleted ones included.
 * `deleted_files` is present only when the request asked for deleted files.
 */
export interface MemoryList {
  files: MemoryFile[]
  index: string
  index_truncated: boolean
  can_write: boolean
  ever_written: boolean
  deleted_files?: MemoryDeletedFile[]
  /** The facts service's progress; null when Graphiti is off or the facts read failed. */
  facts: MemoryFactsStatus | null
  open_proposals: number
  /** What ordered MEMORY.md: the facts ranking, or the files' paths. */
  index_source: 'ranked' | 'frontmatter'
}

/** The facts service's state for a repository. */
export interface MemoryFactsStatus {
  available: boolean
  caught_up: boolean
  versions_total: number
  versions_done: number
  failed: number
}

/** Where a file's facts stand: extracted from its head, being extracted, failed, over the size cap, or never queued. */
export type MemoryFactsState = 'current' | 'extracting' | 'failed' | 'too_large' | 'not_extracted'

/** The memory version a fact came from or was invalidated by. */
export interface MemoryFactSource {
  path: string
  version: number
  version_id: string
}

/** One fact about a file; `replaced_by` names the facts that took over when it is invalid. */
export interface MemoryFact {
  id: string
  fact: string
  valid: boolean
  /** Removed by a curation proposal rather than overtaken by newer content. */
  resolved: boolean
  sources: MemoryFactSource[]
  invalidated_by: MemoryFactSource | null
  replaced_by: { id: string; fact: string }[]
}

/** The facts read for one file. */
export interface MemoryFileFacts {
  state: MemoryFactsState
  error: string | null
  /** The version the facts were extracted from; null when nothing is ingested. */
  from_version_id: string | null
  from_version: number | null
  facts: MemoryFact[]
}

/** The user who made a memory version. */
export interface MemoryUser {
  id: string
  display_name: string
}

/** One version of a memory file in its history. */
export interface MemoryVersion {
  id: string
  path: string
  version: number
  deleted: boolean
  content_hash: string | null
  author: MemoryAuthor
  user: MemoryUser | null
  loom_workspace: string | null
  loom_session: string | null
  agent: string | null
  created_at: string
}

/** A history version fetched with its content; `content` is null when the version has none (a deletion). */
export type MemoryVersionWithContent = MemoryVersion & { content: string | null }

/** One page of a file's history. `next_cursor` is null on the last page. */
export interface MemoryHistoryPage {
  versions: MemoryVersion[]
  next_cursor: string | null
}

/** One file a proposal rewrites: its content at drafting time (`base_version_id`) and the new text. */
export interface MemoryProposalFile {
  path: string
  base_version_id: string
  base_version: number
  proposed_content: string
}

/** A fact a proposal removes: `invalid` (overtaken by newer content) or `duplicate` (said twice). */
/** `replaced_by` holds the text of the facts that took over (not their ids). */
export interface MemoryProposalFact {
  id: string
  fact: string
  kind: 'invalid' | 'duplicate'
  replaced_by: string[]
}

/** An open curation proposal. `stale` is true when a file changed since it was drafted. */
export interface MemoryProposal {
  id: string
  reason: string
  created_at: string
  stale: boolean
  files: MemoryProposalFile[]
  facts: MemoryProposalFact[]
}

/** The files an accepted proposal wrote, one entry each. */
export interface MemoryProposalAccepted {
  versions: { path: string; version: number; version_id: string }[]
}

/** An entity Graphiti extracted: a node of the memory graph. */
export interface MemoryGraphEntity {
  id: string
  name: string
}

/**
 * A fact as the graph endpoint returns it: a directed link between two entities. `valid` is the
 * facts panel's verdict; `current_in` lists the live files whose latest ingested version states it
 * (empty for an older fact); `valid_at`/`invalid_at` are RFC 3339 UTC or null.
 */
export interface MemoryGraphFact {
  id: string
  fact: string
  relation: string
  source_entity_id: string
  target_entity_id: string
  valid: boolean
  current_in: string[]
  valid_at: string | null
  invalid_at: string | null
  sources: MemoryFactSource[]
  invalidated_by: MemoryFactSource | null
  replaced_by: { id: string; fact: string }[]
}

/** One repository's memory graph: the entities and the facts between them. */
export interface MemoryGraph {
  entities: MemoryGraphEntity[]
  facts: MemoryGraphFact[]
  /** True while a live file's newest version waits for extraction, so the graph may still change. */
  extracting: boolean
}
