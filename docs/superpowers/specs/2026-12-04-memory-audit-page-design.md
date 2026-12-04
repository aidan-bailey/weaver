---
status: draft
item: ADEVT-87
builds_on: docs/superpowers/specs/2026-12-03-memory-store-design.md
---

# Memory audit page (ADEVT-87)

## Intent

Claude writes memory topic files for each repository into Weaver's memory store
(ADEVT-85), and Loom pulls them into every session it launches (ADEVT-86). Nobody can
see those files today without calling the API. This page lets a person read what Claude
has learned about a repository, see who changed each file and when, and correct it. A
correction is saved as a `human` version, and Loom picks it up when it launches the next
session.

It is step 3 of ADEVT-18's build order. ADEVT-88/89 will add extracted facts, flags and
curation proposals next to the raw file, and ADEVT-90 adds search.

## Goals

- A **Memories** view for each repository that lists the live files, the generated
  `MEMORY.md` and (on request) deleted files.
- Per-file history with attribution, the ability to open any version, and diffs done in
  the browser.
- Edit, create, delete and restore from the page.
- Viewers can read but not write, and the page knows this exactly instead of guessing.
- Every memory error key has a message in every locale (already true; see Strings), and
  every new page string is translated.

## Non-goals

- Facts, contradiction and staleness flags, curation proposals (ADEVT-88/89). The
  layout leaves room for them; nothing else is built for them.
- Search (ADEVT-90).
- Live updates. The page refetches when the tab regains focus (TanStack Query's
  default) and after its own writes; there is no polling or SSE.
- Fixing ADEVT-94/95/97/98/99. The page must cope with them (below), not fix them.

## Anti-goals (it fails even if it works)

- **Deleted files reaching Loom.** Loom's launch fetch writes every entry of
  `GET /memories`'s `files` to disk. A tombstone must never appear in `files`.
- **An edit that silently drops what Claude wrote.** The editor never rewrites
  content the user didn't touch; frontmatter is edited as text, not round-tripped
  through a form.
- **Silent overwrite of a concurrent Claude write.** The store is last-write-wins; the
  page must notice before it overwrites.
- **Breaking existing API clients.** Both API changes are additive.

## Constraints

- API base: `/api/v1/repositories/{repoId}/memories` (`api/cmd/server/main.go`), keyed
  by source repository, not by project. Read access is `resolveRepoAccess`
  (`api/internal/service/repo_access.go`): system admin, a member of the repo's
  namespace, or anyone with access to a project that links the repo. Anyone else gets a
  bare 404.
- Write access (`MemoryService.canWrite`, `api/internal/service/memory.go`): system
  admin, namespace member, or a user with write access to *some* project linking the
  repo. A project viewer gets 403 `memory_write_forbidden`. The page only knows the
  user's role in the *current* project, so it cannot work this out by itself.
- Server path rules (`validateMemoryPath`, `api/internal/service/memory_rules.go`): 1 to
  255 bytes, ending `.md`, at most 4 `/`-separated segments, each matching
  `^[A-Za-z0-9_][A-Za-z0-9._-]*$`; root `MEMORY.md` in any case is refused with
  `memory_index_not_storable`. Content is at most 256 KiB (`memory_content_too_large`).
  There are at most 500 live files (`memory_file_limit_reached`, 409).
- `PUT` returns 201 for a new version and 200 when the content is unchanged (no new
  version). `DELETE` returns 204.
- History (`GET /memories/versions?path=&cursor=&limit=`) is newest first, ≤100 per
  page, `next_cursor` null on the last page, and works for deleted files. Entries carry
  no content; `GET /memories/versions/{id}` returns one version with `content` (null on
  a tombstone).
- Repo rules from `web/CLAUDE.md`: strings in `en.json` and every locale (enforced by
  `web/src/i18n/i18n.test.ts`); errors through `getLocalizedError`; `<Modal>` for
  destructive confirmation; inline green `<Check>` for success, no toasts; no native
  `title` tooltips; Vitest has **no DOM** and unit-tests pure modules only, and modules a
  test imports stay free of `@/api/client`; keep a query's observer mounted while it is
  in error; new navigable pages go in the command palette builders.
- Repo rules from root `CLAUDE.md`: additive API changes only; UTC on the wire; test at
  the entry point (handler tests for the API change, E2E for the UI).

## Approaches

### API: what the client learns from the server

- **A — additive fields on `GET /memories` (picked by the owner).** Add `can_write` and
  an opt-in `?include_deleted=true` that returns deleted files' latest tombstones in a
  separate `deleted_files` array. The edit controls match the server exactly, and
  deleted files' history can be reached. Costs a small Go change plus tests.
- **B — frontend only.** Guess write permission from the current project's role and
  rely on 403 to correct it; deleted files stay unreachable. Rejected: it is wrong for a
  user who is a viewer here but a member of another project that links the repo, and the
  audit trail has a hole.

### Layout

- **Sidebar + tabbed file view (picked by the owner).** A file list on the left, like the
  code viewer's tree; the open file on the right with **Content | History** tabs.
  `MEMORY.md` is pinned at the top of the list. The facts panel (ADEVT-88) later becomes
  a column to the right of Content.
- **Three columns** (list | file | history). Rejected: cramped at 1280px with the
  namespace sidebar open, and no room for the facts panel.

### Editor

- **Raw markdown textarea with a Preview toggle (picked by the owner).** The whole file,
  frontmatter included, edited as text. Nothing Claude wrote can be lost.
- **Form fields for `name`/`description` plus a body.** Rejected: unknown frontmatter
  keys (`metadata.type` and later ones) must round-trip perfectly or edits drop them.

### Open questions in the item, as decided

| Question | Decision |
|---|---|
| Overwriting while editing | The page re-reads the file just before saving and compares `version_id` with the one the edit started from (detail below). |
| Deleted files | `?include_deleted=true` → separate `deleted_files` array (approach A). |
| Write permission | `can_write` on `GET /memories` (approach A). |
| Live updates | Refetch on window focus and after the page's own writes; no polling. |

## Design

### 1. API change (additive)

`GET /api/v1/repositories/{repoId}/memories[?include_deleted=true]` gains:

```json
{
  "files": [ ...unchanged, live files only... ],
  "index": "...", "index_truncated": false,
  "can_write": true,
  "deleted_files": [
    { "path": "old/topic.md", "version": 4, "version_id": "…", "author": "human",
      "deleted_at": "2026-12-04T10:00:00Z" }
  ]
}
```

- `can_write` is always present: the result of the same check `canWrite` makes, without
  the error. Refactor `canWrite` so List can ask it as a boolean: a
  `memory_write_forbidden` outcome is `false`; any other error (a DB failure) fails the
  request as it would today.
- `deleted_files` is present only when `include_deleted=true` (any other value, or
  absent, means false). It lists every file whose `deleted_at` is set, by path, with its
  tombstone (current) version's number, ID, author and `created_at` as `deleted_at`. It
  never carries content. `files`, `index` and `index_truncated` are unchanged by the flag.
- Repository: a `ListDeleted(ctx, repoID)` query mirroring `ListCurrent` with
  `deleted_at IS NOT NULL` and no content column. No migration is needed; there is no
  partial index for deleted rows, and the 500-file cap on live files keeps this small
  enough without one (the deleted set is unbounded in principle; note it in the code and
  add an index only if it shows up).
- `mcp/` and the MCPB bundle don't call memories today; nothing else changes.
- Tests: handler tests through the chi route for `can_write` true (member), false
  (project viewer), `include_deleted` on/off, and `files` never containing a tombstone;
  a repository test for `ListDeleted`; service tests for the boolean write check.
- Update `docs/superpowers/specs/2026-12-03-memory-store-design.md`'s API section with
  the two fields.

### 2. Routes and entry points

- Route: `/projects/:projectKey/repositories/:repoId/memories/*` in
  `web/src/pages/ProjectDetailPage.tsx`, declared **before** the existing
  `repositories/:repoId/*` route so the code viewer doesn't capture it. The splat is the
  memory path: `…/memories` (nothing open; shows `MEMORY.md`), `…/memories/feedback/tests.md`
  (a file). Query parameters: `tab=history`, `v=<versionId>` (a version open in
  History), `compare=prev|current` (diff mode), `deleted=1` (show deleted files),
  `edit=1` (editor open), `new=1` (new-file form).
- Entry points: a **Code | Memories** pair of links in the repo header row
  (`RepoHeader` gains an optional `active: 'code' | 'memories'` and renders both links
  for the project-scoped base); a "Memories" link on each row of
  `ProjectRepositoriesPage`.
- The Memories page renders `RepoHeader` but **does not gate on the mirror**: it needs
  only `useProjectRepos` to find the repo's name for the header (and if the repo is not
  linked to this project, the same not-found state as the code viewer). The memory API
  itself decides access; a 404 from it shows the not-found state.
- Command palette *(builder-check call)*: `docs/claude/adding-a-page.md` has no
  exemption for per-entity sub-pages, but the code viewer (`RepositoryPage`) has no
  palette entry either; a per-repository page can't be a static catalog row. Memories
  follows the code viewer: no entry. The plan records this as a known exception, shared
  with the code viewer.

### 3. Page structure

```
┌──────────────────────────────────────────────────────────────────┐
│ repo-name ↗  [mirror badge]                    [Code] [Memories] │
│ "Saved edits reach Claude from the next session Loom launches."  │
├───────────────┬──────────────────────────────────────────────────┤
│ MEMORY.md  ⚙  │ feedback/tests.md        v7 · claude · 2h ago     │
│ ───────────── │ [Content] [History]           [Edit] [Delete]   │
│ user.md       │ name         Test style                          │
│ feedback/     │ description  Prefer table-driven tests           │
│   tests.md ◀  │ ───────────────────────────────────────────────  │
│ project.md    │ Rendered markdown…            [Rendered | Raw]   │
│ [+ New file]  │                                                  │
│ ☐ Show deleted│                                                  │
└───────────────┴──────────────────────────────────────────────────┘
```

- **Sidebar** (`w-64`, collapsible on mobile behind a Show/Hide files button, as the code
  viewer's tree is): `MEMORY.md` pinned first with a "generated" marker; then live files
  grouped by directory (directories as non-link headers, files indented, sorted by path);
  each row shows the file name and, under it in small text, the frontmatter `name` if it
  differs from the file name. Hovering or focusing a row shows a styled tooltip with the
  `description`, version, author and relative time (absolute time, local timezone, on the
  tooltip). "New file" button (only when `can_write`). "Show deleted" checkbox: turning it
  on sets `deleted=1` and refetches with `include_deleted=true`; deleted files then appear
  in their directories, struck through, with a "deleted" badge.
- **Empty state** (no live files): the main pane explains that Claude has written no
  memories for this repository yet, that Loom saves them here as Claude works, and (when
  `can_write`) offers "New file". `MEMORY.md` is still listed and shows an empty index.
- **`MEMORY.md` panel**: read-only `<pre>` of `index`, with a note that Weaver generates
  it from each file's frontmatter and never stores it; an amber warning when
  `index_truncated` ("Claude only sees the first 200 lines / 25 KB; later files are left
  out of the index but still load"). No Edit/History/Delete.
- **File view, Content tab**: header with the path, version, author badge and relative
  time; frontmatter as a two-column definition list (every top-level key, values as
  text; nested values shown as their raw YAML text); body rendered with the existing
  `RepoMarkdown` (react-markdown + remark-gfm) or shown raw in a monospace `<pre>`, by a
  Rendered | Raw toggle (default Rendered; remembered for the session in component state
  only). Malformed or absent frontmatter: no definition list; Raw shows everything; a
  small note "No frontmatter" or "Frontmatter couldn't be read" respectively.
- **A deleted file selected** *(builder-check call)*: the Content tab shows a "Deleted by
  {user or Claude} {time}" banner over the last live version's content, read-only and
  in the same frontmatter-plus-body view. That version is the newest non-tombstone entry
  on the first History page. Two consecutive tombstones can't exist (deleting a deleted
  file is a 404), so it is normally v(n−1), and no extra API field is needed. When
  `can_write`, the banner has **Restore this file**, which writes that content back (the
  same path as Restore in History, file-limit 409 included). Edit and Delete are hidden.
  History works as for a live file, with "vs current" disabled. `deleted_files` stays
  `{path, version, version_id, author, deleted_at}`.
- **Room for facts (ADEVT-88)**: the Content tab's body is a flex row whose only child
  today is the file; nothing else is built.

### 4. History tab

- Fetch `GET /memories/versions?path=` with `limit=50`; "Load more" uses `next_cursor`
  (TanStack `useInfiniteQuery`).
- Each row: `v{n}`, author badge (`claude` indigo, `human` gray, `curation` amber;
  labels translated), the user's display name or "deleted user" when `user` is null (for
  `claude` and `curation` entries with a null user, show nothing rather than "deleted
  user" — curation has no user by design), agent, Loom workspace and Loom session (each
  only when present, in small monospace), and relative time with absolute time in a
  tooltip. A tombstone row reads "Deleted" and has no diff or restore.
- Selecting a row sets `v=<id>` and shows that version below the list (or beside it on
  wide screens): its content via `GET /memories/versions/{id}` with the same
  frontmatter-plus-body view as Content, and a **Changes** toggle: "vs previous"
  (default) or "vs current". The previous version is the next older non-tombstone row in
  the loaded list (loading the next page if the selected row is the last loaded one);
  v1 diffs against empty; a version after a tombstone diffs against empty and says the
  file was re-created. "vs current" is disabled when the file is deleted or the selected
  version is current.
- **Diff**: line-based, done in the browser with the `diff` package (jsdiff, new
  dependency, pinned exact like the rest of `web/package.json`), shown unified: added
  lines green, removed red, unchanged runs longer than 6 lines collapsed to 3 lines of
  context each side with an "N unchanged lines" expander. A pure module
  `web/src/utils/memoryDiff.ts` turns two strings into display hunks; the component only
  renders them.
- **Restore** (when `can_write`, on a non-tombstone, non-current version): writes that
  version's content back with `PUT` after a `<Modal>` confirmation that names the
  version. 201 → success check, History refetches and the new version is at the top.
  200 → an inline note "This version's content is already current; no new version was
  made" (not an error). Restoring a deleted file's last live version re-creates the file
  (the file-limit 409 then shows its message).

### 5. Editing

- **Edit** (`edit=1`): replaces the Content tab's body with a monospace textarea holding
  the file's full raw content, and an Edit | Preview toggle (Preview renders the same
  frontmatter-plus-body view from the textarea's text). Buttons: Save, Cancel. A live
  byte counter warns past 256 KiB (counting UTF-8 bytes, `new TextEncoder()`), and Save is
  disabled past it. A frontmatter warning appears when the text starts with `---` but the
  block can't be parsed; Save stays enabled.
- **Overwrite check on every write** *(builder-check call)*: Save, Restore, Delete and
  New file all go through one helper that re-reads the file just before writing. Save,
  Restore and Delete compare `version_id` with the one the action started from (for
  Restore and Delete, the one shown when the confirmation opened). New file expects a
  404, and if the path now exists live it says so and offers to open the file instead.
  The Save flow is detailed here; the others show the same "changed since" modal with
  Overwrite / Cancel.
- **Save's check in detail**: the edit remembers the `version_id` it started from. On
  Save, the page fetches `GET /memories/file?path=` fresh (bypassing cache). If its
  `version_id` differs, a `<Modal>` says the file changed since editing started, by whom
  and when (from the fetched version), and offers **Review changes** (opens a diff of the
  remote version against the user's draft, then lets them Save anyway or keep editing),
  **Overwrite** and **Keep editing**. A 404 on that fetch (deleted meanwhile) offers
  **Save anyway (re-creates the file)** or **Cancel**. It is a check, not a lock: a write
  landing between the check and the PUT is still lost, which is accepted.
- **Save result**: 201 → leave edit mode, success check beside the header, the list and
  the file refetch. 200 → leave edit mode with the note "No changes to save". Errors stay
  in edit mode with the draft intact and the message from `getLocalizedError`.
- **Unsaved changes** *(builder-check call)*: the app mounts a plain `<BrowserRouter>`
  (`web/src/main.tsx`), and React Router's `useBlocker` needs a data router, so it is
  not used and the app is not migrated. Instead, with a dirty draft, the page's own
  navigation (sidebar file rows, New file, Content/History tabs, Show deleted, the
  Code | Memories switch) goes through a `confirmDiscard` step that opens a `<Modal>`, and
  a `beforeunload` listener covers closing or reloading the tab. Navigation outside the
  page (app sidebar, command palette, browser back) is not guarded; that is accepted.
- **New file** (`new=1`): a form with a path input and the same textarea, prefilled with
  a frontmatter template (`---\nname: \ndescription: \n---\n\n`). The path is validated
  as you type by `validateMemoryPath` in a pure module `web/src/utils/memoryPath.ts`
  that mirrors the server rules exactly and returns the same error key the server would
  (`memory_path_invalid` or `memory_index_not_storable`), so one translation serves both.
  The `.md` suffix is not added automatically. Creating a path that already exists live
  is refused client-side ("A file with this path already exists — edit it instead"); a
  path that exists only as a deleted file is allowed and re-creates it (with its history).
- **Delete**: `<Modal>` confirmation naming the path and saying Claude stops seeing it
  from the next session and that history is kept. 204 → navigate to the memories root;
  the file disappears from the list (and appears under Show deleted).
- **Viewers** (`can_write` false): no New file, Edit, Delete or Restore controls, and a
  small "Read only — you can view memories but not change them" note in the header. A
  `403 memory_write_forbidden` (role changed while the page was open) shows its message
  and refetches the list so `can_write` updates.
- Every write sends no Loom metadata; the server records it as `human` with the user.

### 6. Known store bugs the page must cope with

- ADEVT-94 (`memory_content_invalid` on a missing body): the page always sends
  `content`, so it can't trigger it.
- ADEVT-95 (invalid UTF-8 replaced): a browser textarea only produces valid UTF-16,
  serialized as valid UTF-8; no action.
- ADEVT-97 (body over 1 MiB → untranslated 400): the 256 KiB client check stops normal
  cases; for the escaped-control-character edge, the 400 falls back to the generic
  "Couldn't save" message, which is acceptable.
- ADEVT-98 (409 message prefix): the page uses `error_key`, so no action.
- ADEVT-99 (`a.md` and `a.md/b.md`): the client validator rejects creating a path whose
  parent segment ends in `.md` when that parent exists as a live file, or a file whose
  path is a live file's parent directory, with a dedicated message
  (`memories.pathConflictsWithFile`). This is a client-side guard only; the store
  decision stays with ADEVT-86/99.

### 7. Strings

- Every page string goes under a new `memories.*` block in `web/src/i18n/en.json` and is
  translated in all nine locale files (`ar de en es fr ja ko pt zh`).
- The nine `errors.memory_*` keys (`memory_path_invalid`, `memory_index_not_storable`,
  `memory_content_too_large`, `memory_content_invalid`, `memory_metadata_too_long`,
  `memory_file_not_found`, `memory_version_not_found`, `memory_write_forbidden`,
  `memory_file_limit_reached`) **already exist in every locale** (added with ADEVT-85),
  so that goal is already met. Reword one only where it reads badly to a page user, e.g.
  `memory_file_limit_reached` could name the 500 cap. Don't re-translate the rest.
- The "next session" message appears in the page subtitle, on every success note after a
  write, and in the delete confirmation.

### 8. Code layout

- `web/src/api/memories.ts`: types and calls for the six endpoints (with
  `include_deleted`), returning `{ status, data }` for `PUT` so 200 and 201 can be told apart.
- `web/src/hooks/useMemories.ts`: TanStack Query hooks: list (key includes
  `include_deleted`), file, versions (infinite), version, put/delete mutations that
  invalidate list, file and versions for the path.
- Pure, client-free modules with Vitest tests beside them:
  `web/src/utils/memoryPath.ts` (validation and ADEVT-99 conflict check),
  `web/src/utils/memoryFrontmatter.ts` (split frontmatter from body; read top-level
  keys leniently, matching the server's `memoryFrontmatter` for `name`/`description`;
  report absent vs malformed), `web/src/utils/memoryDiff.ts` (hunks with collapsed
  context), `web/src/utils/memoryTree.ts` (group live and deleted files by directory,
  sort), and a helper choosing the "previous" version for a diff, including after a
  tombstone.
- Components under `web/src/components/repositories/memories/`; page
  `web/src/pages/RepositoryMemoriesPage.tsx`.

### 9. Tests

- **Go**: handler tests for `GET /memories` through chi (`can_write` true/false,
  `include_deleted` on/off, tombstones never in `files`), a repository test for
  `ListDeleted`, service tests for the boolean write check; package coverage stays ≥80%.
- **Vitest** (pure modules only, per `web/CLAUDE.md`; this is how "component tests" in
  the item's acceptance is met in this repo): path validation against the same table of
  cases as the Go `validateMemoryPath` tests, frontmatter parsing (the server's lenient
  cases), diff hunks and context collapsing, tree grouping, previous-version choice,
  byte counting.
- **E2E** (`test/e2e/tests/projects/repo-memories.spec.ts`), with a repository fixture
  like `repo-viewer.spec.ts`'s but **without waiting for the mirror** (proving the page
  works unsynced), seeding memories through the API:
  - browse: list, a file's frontmatter fields and rendered body, `MEMORY.md` panel,
    empty state on a fresh repository;
  - edit → Save → History shows a new `human` version at the top with the user's name,
    and the diff vs previous shows the change;
  - restore an older version → a new version whose content matches it; restoring the
    current content shows the "already current" note;
  - create (including a client-side path error) and delete (with the confirm modal,
    then visible under Show deleted with its history);
  - a project viewer sees content and history but no edit controls, and a user with no
    access to the project gets the not-found state;
  - the overwrite warning: seed a write through the API while the editor is open, then
    Save.

## Left to the builder

- Exact component split, styling details and copy wording within the rules above.
- Whether `RepoHeader`'s Code | Memories switch is links styled as tabs or a segmented
  control, provided it is keyboard-reachable and `aria-current` marks the active one.
- Whether the version detail sits under or beside the history list at each breakpoint.
- The jsdiff version (latest stable at build time, exact pin).
