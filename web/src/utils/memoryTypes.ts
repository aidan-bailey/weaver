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
