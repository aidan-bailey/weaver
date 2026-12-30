---
status: approved
item: ADEVT-85
epic: ADEVT-18
---

# Repository memory store and API (ADEVT-85)

## Intent

Weaver becomes the source of truth for each repository's Claude Code memory: the
Markdown topic files Claude writes in its auto-memory directory. Every version of every
topic file is kept, with who made it. Loom (ADEVT-86) pushes each write as it happens and
fetches the current set when it launches a session. The audit page (ADEVT-87), Graphiti
curation (ADEVT-88) and MCP search (ADEVT-90) build on this store later.

This is step 1 of the epic's build order: the store and its HTTP API, nothing else.

## Goals

- Versioned topic files per source repository: append-only history, each version
  recording its author kind (`claude`, `human`, `curation`), the user, the Loom workspace,
  the Loom session, the agent and the time.
- An API Loom can call to write a file, delete a file and fetch the current set (with a
  generated `MEMORY.md`) at launch.
- History readable through the API (list a file's versions, read one version), so the
  audit page has something to read and any version can be restored by writing its content.
- `MEMORY.md` is never stored: a write to that path is refused, and the index is
  generated on fetch.

## Non-goals

- The audit page, or any web UI (ADEVT-87).
- Loom's hook, watcher, launch-time loading, and mapping a Loom workspace to a Weaver
  repository (ADEVT-86). The API is keyed by repository ID; resolving that ID is Loom's side.
- Graphiti, curation, proposals, and any event published on a write (ADEVT-88). No
  `curation` write path exists yet; the enum value is reserved for it.
- MCP tools (ADEVT-90).
- A one-time import of existing `~/.claude/projects/<key>/memory/` (open in the epic).
- Optimistic concurrency (`If-Match`): the epic settled last write wins per file.

## Anti-goals

- Any route that stores `MEMORY.md` as a memory, or lets a client claim to be curation.
- Memories readable by someone who cannot see the repository's code.
- Losing a version: no update or delete ever rewrites a version row.

## Constraints

- Layering `handler → service → repository`; interfaces declared in `service`.
- Errors a user can trigger are keyed (`model.NewKeyedError`), with each key in
  `web/src/i18n/en.json` and every other locale file.
- Times written in UTC. Version IDs are UUIDv7 (time-ordered; used as the history cursor).
- Request bodies stay under `handler.DefaultMaxBodySize` (1 MiB); no route-specific cap.
- Handler tests send the real requests through a chi router, and each package stays at 80%+ coverage.

## Decisions made with the owner

| Decision | Choice |
|---|---|
| Whose memories | One shared set per source repository (`source_repositories.id`), not per user. Every Claude write arrives as the same Loom Agent user, so a per-user set has no real owner. |
| How Loom authenticates | As the existing Loom Agent user (`LOOM_AGENT_USER`, an ordinary Weaver user added to projects as a member), with a user API key (`wvk_…`). No new system-key resource. Provisioning that key into Loom is ADEVT-86. |
| Write access | Stricter than read: project viewers can read but not write (owner picked this over "same as read" and over "admins and the Loom Agent only"). |
| Storage | Two tables: `memory_files` (one row per repository and path, pointing at its current version) and an append-only `memory_file_versions` (owner picked this over a single versions table and over object storage). |

## Approaches considered (storage)

1. **File and versions tables (picked).** `memory_files` gives one row to lock for
   last-write-wins version numbering, and a cheap join for the current set. One table more.
2. **Versions table only.** The current file is the latest row per path (`DISTINCT ON`).
   Simplest schema, but nothing to lock for numbering, and every launch fetch scans history.
3. **Content in object storage.** Scales to big files, but topic files are a few KB, later
   curation wants the text in SQL, and it adds a second store to keep consistent.

## Design

### Schema (migration `000071_create_memory_store`; 000070 went to ADEVT-40 first)

```sql
CREATE TABLE memory_files (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    path                 TEXT NOT NULL,
    current_version_id   UUID,              -- set in the same transaction as the first version
    deleted_at           TIMESTAMPTZ,       -- set when the latest version is a tombstone
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, path)
);

CREATE TABLE memory_file_versions (
    id             UUID PRIMARY KEY,        -- UUIDv7, from the service
    memory_file_id UUID NOT NULL REFERENCES memory_files(id) ON DELETE CASCADE,
    version        INTEGER NOT NULL,        -- 1, 2, 3 … per file, never reused
    content        TEXT,                    -- NULL on a tombstone
    content_hash   TEXT,                    -- hex sha256 of content; NULL on a tombstone
    deleted        BOOLEAN NOT NULL DEFAULT false,
    author         TEXT NOT NULL CHECK (author IN ('claude', 'human', 'curation')),
    user_id        UUID REFERENCES users(id) ON DELETE SET NULL,
    loom_workspace TEXT,
    loom_session   TEXT,
    agent          TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (memory_file_id, version),
    CHECK (deleted = (content IS NULL))
);

ALTER TABLE memory_files ADD CONSTRAINT memory_files_current_version_fk
    FOREIGN KEY (current_version_id) REFERENCES memory_file_versions(id);

CREATE INDEX idx_memory_files_repo_live ON memory_files (source_repository_id)
    WHERE deleted_at IS NULL;
```

- A file row is never deleted by the API. Deleting a file appends a tombstone version
  and sets `deleted_at`; writing that path again appends the next version number to the
  same row and clears `deleted_at`. History survives deletes and re-creates.
- `deleted_at` here marks "currently deleted", so the soft-delete rule applies: every
  "current set" query filters `deleted_at IS NULL`. History queries read the file regardless.
- `ON DELETE CASCADE` toward `source_repositories` only fires on a hard delete; a
  soft-deleted repository hides its memories through the access check (below).
- `path` is stored exactly as validated (case preserved). Uniqueness is case-sensitive,
  matching Linux where Loom writes them.

### Paths

A path is a relative file path inside the memory directory:

- 1 to 255 bytes; segments split on `/`, at most 4 segments (subdirectories allowed).
- Each segment matches `^[A-Za-z0-9_][A-Za-z0-9._-]*$` (no leading dot, so no `.`/`..`,
  no hidden files), and the last ends in `.md`.
- No leading `/`, no `\`, no empty segment.
- `MEMORY.md` at the root, compared case-insensitively, is refused with
  `memory_index_not_storable` (400). A `MEMORY.md` inside a subdirectory is an ordinary file.
- Anything else invalid: `memory_path_invalid` (400).

### Content

- UTF-8 text (`utf8.ValidString`), at most 256 KiB, else `memory_content_too_large` /
  `memory_content_invalid` (400). Empty content is allowed (it is not a delete).
- `content_hash` is the hex SHA-256 of the content bytes, computed by the server.

### Limits on a repository's set (my call)

At most 2,000 live files per repository: a write that would create one more is refused with
`memory_file_limit_reached` (409). The cap was 500 until 2026-12-24, on the assumption that
real memory dirs hold a few dozen small files; the largest one had 562, so its import was cut
short and every new file after it was refused. Files average about 5 KB, so a full set is about
10 MB. No total-size cap: 2,000 files of 256 KiB would pass the 150 MiB Loom accepts in the
launch fetch, but only files averaging over 75 KB get there.

### Author

The server sets it; no client field exists.

- The caller's user is the configured Loom Agent user → `claude`.
- Any other user → `human`.
- `curation` is written only by future server-side code; no route produces it.

The service learns the agent user's ID by looking up `LOOM_AGENT_USER`'s email (from
`config.LoadLoom`) once, then caching the ID. With Loom unconfigured, or the user missing,
every write is `human`.

### Access

**Reads** (the three `GET` routes) follow the same rule as repository code (ADEVT-26): a
system admin; else a member of the repository's namespace (any role); else a member in any
role but customer of a non-deleted project, in the repository's namespace, that the
repository is assigned to. Everyone else, system keys and a soft-deleted repository get a
bare `ErrNotFound` (404), so IDs reveal nothing. The check is extracted from
`RepoCodeService.visibleRepo` into a shared helper both services call, so the two can't drift.

**Writes** (`PUT` and `DELETE`) are stricter, because these files load into every agent
session Loom launches for the repository (decided with the owner): a system admin, a
namespace member (any role), or a project `owner`, `admin` or `member` on such a project.
A project `viewer` can read but gets 403 `memory_write_forbidden` on a write. Since a
viewer can already see the repository, the 403 reveals nothing. The Loom Agent user writes
as a project member. This needs a write-access query beside `userProjectAccessQuery`
(`api/internal/repository/project_source_repo.go`) that excludes `viewer` as well as
`customer`.

Portal customers have no route here (the routes sit under `/repositories/{repoId}`, not a
project), and the namespace/project checks already exclude them.

### Order of checks (my call)

Access first (404 for a repository the caller can't see), then the `path` parameter, then
the body. `MEMORY.md` is refused with `memory_index_not_storable` on every route that takes
`path`, reads included.

### Writes and last write wins

`PutFile(repo, path, content, meta)` in one transaction:

1. `INSERT … ON CONFLICT (source_repository_id, path) DO NOTHING`, then
   `SELECT … FOR UPDATE` the file row. Concurrent writers to one path serialize here.
2. If the file is live and its current version's `content_hash` equals the new hash,
   commit nothing new and return the current version with `created: false`. This avoids
   noise versions from Loom re-pushing what it was sent.
3. Otherwise insert version `max(version)+1` (1 for a new row) with a new UUIDv7, set
   `current_version_id`, clear `deleted_at`, bump `updated_at`.

`DeleteFile(repo, path, meta)` in one transaction: lock the row; a missing or already
deleted file is a 404 `memory_file_not_found`; else insert a tombstone version, set
`current_version_id` to it and set `deleted_at`.

Writes arrive in the order the server commits them. A delayed older push from another
machine still lands last and wins; the epic accepts that.

### Generated `MEMORY.md`

Built on every fetch from the live files, never stored:

```
- [<name>](<path>) — <description>
```

- One line per live file, sorted by path. `name` and `description` come from the
  file's YAML frontmatter (a leading `---` block); a missing `name` falls back to the
  path without `.md`, and a missing `description` drops the ` — …` part.
- Frontmatter is read leniently: only top-level `name:` and `description:` scalar lines
  are used, matching surrounding quotes are stripped, a block scalar (`>` or `|`) counts
  as absent, and a file without a valid block still gets a line (my call).
- Capped at 200 lines and 25,000 bytes: lines past either limit are dropped, and the
  response says `index_truncated: true`.

Curation (ADEVT-88) replaces this builder later; the field and its shape stay.

### API

All routes are under `/api/v1/repositories/{repoId}/memories`, beside the code routes, in
the authenticated group. A file is addressed by a `path` query parameter (like
`/repositories/{repoId}/file?path=`), since paths contain `/`.

| Method and route | Does |
|---|---|
| `GET /memories` | The current set and the generated index (Loom's launch fetch) |
| `PUT /memories/file?path=` | Write a file (create or new version) |
| `DELETE /memories/file?path=` | Delete a file (tombstone version) |
| `GET /memories/file?path=` | One file's current version, with content |
| `GET /memories/versions?path=&cursor=&limit=` | A file's history, newest first, metadata only |
| `GET /memories/versions/{versionId}` | One version, with content |

`GET /memories` →

```json
{
  "files": [
    {
      "path": "feedback-tests.md",
      "version": 3,
      "version_id": "0193…",
      "content": "---\nname: …",
      "content_hash": "9f86d0…",
      "author": "claude",
      "updated_at": "2026-12-03T17:00:00Z"
    }
  ],
  "index": "- [Feedback on tests](feedback-tests.md) — …\n",
  "index_truncated": false,
  "can_write": true
}
```

`can_write` is false for a project viewer, who reads but cannot write. With
`?include_deleted=true` (that exact string) the response also has `deleted_files`, one entry
per deleted file by path, with `path`, `version`, `version_id`, `author` and `deleted_at`
(the tombstone version's `created_at`) and no `content`; it is `[]` when none are deleted, and
the key is absent otherwise. The live `files` are unchanged and never hold a tombstone.

`PUT /memories/file?path=…` body:

```json
{
  "content": "---\nname: …",
  "loom_workspace": "weaver",
  "loom_session": "aidanb/adevt-85-memory-store-and-api",
  "agent": "claude-code"
}
```

The three metadata fields are optional strings, trimmed, at most 200 bytes each
(`memory_metadata_too_long`, 400). The response is the version (the shape below), with `201`
when a version was created and `200` when the content matched the current version.

`DELETE /memories/file?path=…` takes the same optional metadata as a JSON body (an empty
body is allowed) and returns `204`.

A version object (history entries and single reads):

```json
{
  "id": "0193…", "path": "feedback-tests.md", "version": 3,
  "deleted": false, "content_hash": "9f86d0…",
  "author": "claude", "user": { "id": "…", "display_name": "Loom Agent" },
  "loom_workspace": "weaver", "loom_session": "…", "agent": "claude-code",
  "created_at": "2026-12-03T17:00:00Z",
  "content": "…"
}
```

`content` is present only on single reads (`GET /memories/file`, `GET
/memories/versions/{id}`, and the PUT response), and omitted in history lists. `user` is
null when the user is gone, and `content` is `null` on a tombstone. History is ordered by
`version` descending. The cursor is the last returned `id`; the server resolves it to its
version number and returns versions below it, so ordering never depends on ID order (my
call: version numbers are assigned under the row lock, IDs are not). `limit` 1–100,
default 50, with `next_cursor` in the response (null on the last page). The service
generates the UUIDv7 after the row lock is taken, so IDs also follow version order.

`GET /memories/file` on a missing or deleted file, and `GET /memories/versions` on a path
that never existed, return 404 `memory_file_not_found`. `GET /memories/versions/{id}` for a
version of another repository returns 404 `memory_version_not_found`.

### Error keys (new)

`memory_index_not_storable`, `memory_path_invalid`, `memory_content_too_large`,
`memory_content_invalid`, `memory_metadata_too_long`, `memory_file_not_found`,
`memory_version_not_found`, `memory_file_limit_reached`, `memory_write_forbidden`: each added to `web/src/i18n/en.json` and every other locale.

### Wiring

- `model`: `MemoryFile`, `MemoryVersion`, author constants.
- `repository.MemoryRepository`: the transactions above, the current-set query and history.
- `service.MemoryService`: path, content and metadata validation, author resolution,
  the shared access check, index generation.
- `handler.MemoryHandler`, routes in `api/cmd/server/main.go`, `handler.PathMemories`.
- Docs: a "Repository memories" subsection in `docs/ARCHITECTURE.md` (tables, author
  rule, `MEMORY.md` never stored).

### Tests

- Handler tests (chi-wired, mocked service) for each route's status codes, the
  `path` parameter, body validation and response shape.
- Service tests with in-package mocks: path rules (including `MEMORY.md` case variants and
  a nested `MEMORY.md`), content limits, author resolution (agent user, other user, Loom
  unconfigured), read access (admin, namespace member, project access, outsider, system key,
  deleted repository), write access (project viewer refused, project member allowed), the no-op write, delete of a missing file, index generation
  (frontmatter, fallbacks, sorting, truncation).
- Repository tests in the package's existing style: no Go test reaches Postgres
  (`api/internal/repository/repo_mirror_test.go`), so they pin the clauses the
  guarantees rest on (`FOR UPDATE`, `deleted_at IS NULL` on the current set, the
  `ON CONFLICT` target).
- An E2E API spec (`test/e2e/tests/projects/memories.spec.ts`, driving `request` like
  `agents-page.spec.ts`) for what only Postgres proves: version numbering across delete and
  re-create, the no-op write, history order and cursor, `MEMORY.md` refusal, a project viewer's write refused, a user outside
  the repository getting 404, and the Loom Agent user's writes recorded as `claude`.

## Left to the builder

- File layout inside each package and helper names, following neighbouring code.
- Whether the shared access helper lives in a new file in `service` or beside `RepoCodeService`.
- How the agent-user ID cache is invalidated (a lookup per write is acceptable if simpler).
