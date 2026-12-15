---
status: approved
item: ADEVT-1139
---

# Pull requests: schema, API and pages

ADEVT-1139, a sub-item of ADEVT-1126 (Weaver: pull requests). ADEVT-1126's Decided and How it
works sections apply.

## Intent

Finished agent work reaches its item today as a free-text comment naming a branch. The Agents
workspace can review, push and land a session's diff, but only while the session lives, and no
record is kept of what was proposed, discussed or landed.

A **pull request** is a new entity beside work items: an agent session branch's request to land
on its base, reviewed in Weaver. It is the record. Its diff and commits come from Weaver's
read-only mirror (ADEVT-1167's compare), never from loom, so they stay readable after the
session closes and after the branch is deleted from origin.

This item builds the pull request itself: its tables, its API under the project routes, a worker
task that follows each branch's tip, and the pages. Review, merge, the land queue and opening from
the Agents workspace or MCP build on it (Non-goals).

## Goals

- A pull request can be opened for a session's branch, read, edited, commented on, closed and
  reopened.
- The project, the repository and the item each list their pull requests.
- The pull request page shows the description, a timeline of comments and events, the commits
  and the diff, all from the mirror, also after the session closes and after the branch is gone.
- The record says when new commits reached the mirror.

## Non-goals

- Opening from the Agents workspace or through MCP (ADEVT-1140).
- Approvals, requested changes and line comments (ADEVT-1145).
- Merge and the land queue's progress (ADEVT-1141, ADEVT-1170). This item sets no `merged` state
  and adds no landing status column.
- The merge agent's fixes (ADEVT-1142); continuing a pull request whose session closed (ADEVT-1144).
- Pinning commits in the mirror so gc never prunes them: ADEVT-1307. This item shows a notice.
- Fixing a cut patch's later files (ADEVT-1215).
- Branches without a session; GitHub pull requests.
- Notifications, emails, search indexing, mentions, attachments in pull request comments, a draft
  state, a global (cross-project) pull requests page, MCP tools.

## Anti-goals

These would make the work a failure even if every route answers:

- **A wrong diff.** A merged or closed pull request read by branch name against the moving base
  shows nothing, or someone else's changes. A pull request that is not open is read only between
  stored commits.
- **A 500 for a missing mirror.** Every mirror state (not mirrored, not ready, busy, pruned,
  repository gone) answers a keyed error the page turns into a notice.
- **Pull requests visible to customers** or to anyone without a role in the project.
- **A broken Agents workspace.** Splitting the diff renderer out of its Changes panel keeps that
  panel working and its tests green.
- **A breaking API change.** The session API's `pr` field (loom's GitHub pull request) keeps its
  name and shape.

## Decisions

Settled with the owner on 2026-12-15 unless marked *(builder's call)*.

1. **Numbered per repository.** Each source repository keeps a counter
   (`source_repositories.pull_request_counter`), and a pull request's number is allocated from it
   inside the insert, atomically, as items are from `projects.item_counter`. Shown as
   `<repository name>!<number>` (`weaver!12`); `!` because `weaver#214` already means a GitHub
   issue. Catalog names are not unique (only URLs are), so URLs carry the repository's ID, as the
   GitHub issue pages do: `/{namespace}/projects/{key}/pull-requests/{repoId}/{number}`.
2. **A pull request belongs to one project**, its session's item's project. A project lists its
   own pull requests; a repository shared by two projects numbers them in one sequence, so a
   project's list may skip numbers.
3. **States are fixed: `open`, `closed`, `merged`.** No draft. Only ADEVT-1141 sets `merged`.
   The land queue's states (queued, merging, running checks, stepped aside, landed, failed) become
   a separate landing status that ADEVT-1141/1170 add; a land ends in `merged`.
4. **Who may.** Read: owner, admin, member and viewer of the project, and a system administrator.
   Open, edit the title and description, comment, close, reopen, link and unlink: owner, admin and
   member (the roles that comment on items and act on agent sessions). Customers never see pull
   requests: every route sits in the project routes' `ExcludeCustomer` group. *(Builder's call,
   following the code:)* a system administrator reads and writes in any project, as
   `WorkItemService.requireRole` lets them for items; a system API key is refused (403), as
   `AgentSessionService` refuses it, since a pull request and its comments need an author.
5. **One open pull request per session.** A partial unique index allows one `open` row per
   session. Reopening is refused while the session has another open one, and a merged pull request
   never reopens. A session may open a new one once its last is closed or merged.
6. **Links.** Opening links the session's item, and that link cannot be removed. Other items of
   the same project can be linked and unlinked by hand from the pull request page.
7. **The base is the repository's default branch**, stored on the pull request when it opens.
   Loom names no session's base branch: its session object has no base field, its diff answers only
   a base *commit*, and only a land's answer names the branch. Loom itself uses the workspace's
   `base_branch` setting, else origin's default branch, so the default branch matches unless a
   workspace overrides `base_branch`.
8. **Opening before the push is allowed** once the session has a branch. Opening requests a mirror
   sync. Until the branch reaches the mirror, the page says so.
9. **Opening a branch that is already on its base is refused** (409
   `pull_request_already_on_base`): when the mirror has the branch and its tip is already on the
   base branch, there is nothing to review, and Weaver cannot recover the diff (today's Land is a
   fast-forward, so nothing records where the branch started). Decided by the owner, 2026-12-15,
   over allowing it as a record without a diff.
10. **Pruned commits show a notice.** When the compare answers that a stored commit no longer
   exists, the page keeps its title, description, timeline and stored hashes, and says the commits
   are no longer in the mirror. Pinning them is ADEVT-1307.
11. **Large diffs are not fixed here.** Files past the patch cap show their counts and the
    renderer's existing "too large to show" note (ADEVT-1215 stays separate).
12. **Typechanges.** The compare returns a typechange as two files with one path, so diff rows are
    keyed by position, never by path alone.
13. **Naming.** Weaver's entity is a "pull request" (`pull_request`, path `pull-requests`). Loom's
    GitHub pull request keeps the session API's `pr` field; the UI relabels it "GitHub PR #12"
    (the `agent.pr` string), so the two never read alike.
14. **The tip is followed by a worker task** (approach 1, below), and the page reads the diff
    between stored commits.
15. **The repository page gets a Pull requests tab** beside Code and Memories.

## Approaches

Considered on 2026-12-15; the owner picked 1.

1. **Own tables, the tip followed by a worker task (picked).** `pull_requests` with its own
   comments, events and item links. A periodic worker task reads each open pull request's branch
   tip from the mirror, stores it when it moves and records a timeline event. The page reads the
   compare by stored commits. One more worker task, but the record says *when* commits arrived,
   which review (ADEVT-1145: "commits pushed after an approval are flagged") and the queue
   (ADEVT-1170: "a new commit takes it out of the queue") both need.
2. **Own tables, the tip refreshed on read.** The page's GET reads the branch from the mirror and
   stores the tip if it moved. No worker change, but a GET writes, a move is seen only when someone
   looks, and the timeline can't say when commits came; ADEVT-1145 would build 1 anyway.
3. **Share item comments and events.** Make `comments` and `work_item_events` take either a work
   item or a pull request and reuse the item page's comment list whole. Most UI reuse, but
   `comments` feeds the embed index, watcher and assignee notifications, portal visibility and
   inline anchors, and each path would have to learn pull requests or skip them. Too much risk on
   the busiest table for the saving.

## How it works

### Lifecycle

1. **Open.** A member opens a pull request for one of the item's sessions that has a branch and a
   repository (the item's Pull requests tab). Weaver allocates the number, stores the head branch
   (the session's `branch`), the base branch (decision 7), the title, description and author, links
   the session's item, records an `opened` event, and requests a mirror sync of the repository. If
   the branch is already in the mirror, the open stores its tip as both the opened commit and the
   head, and the merge base against the base branch.
2. **Follow.** The worker task reads each open pull request's branch from the mirror. When the tip
   moved it stores the new head and merge base and records a `pushed` event. When the branch is
   gone it records `branch_deleted` once and keeps the stored commits.
3. **Read.** The page asks the API for the pull request's compare. The API chooses the revisions
   (below) and calls the mirror's compare as the caller, so repository access applies as for
   `/compare`.
4. **Close / reopen.** Closing freezes what the page reads to the stored commits; the worker
   follows only open pull requests. Reopening returns to following the branch, and reads nothing
   itself *(builder's call)*: the worker's next run records a `pushed` event from the stale head to
   the current tip, or `branch_deleted`, so commits pushed while closed show as one push.
5. **Merge** is ADEVT-1141's: it records the landed commit and sets `merged`.

### Which revisions the page reads

The API's `…/compare` route picks them, so the rules live in one place:

| State | `base` sent to the compare | `head` sent |
|---|---|---|
| open | the base branch, by name | the stored head commit |
| open, and the answer's merge base equals the head (its commits are already on the base) | the stored merge base | the stored head commit; the answer carries `already_in_base: true` |
| closed, merged | the stored merge base | the stored head commit |

- No stored head commit (the branch never reached the mirror): 409 `pull_request_not_in_mirror`.
- *(Builder's call.)* The compare's `ref_not_found` is one key for both revisions, so the pull
  request service resolves the revisions itself before it compares (`gitmirror.Reader.ResolveRev`)
  and tells the cases apart:
  - the base branch is missing from the mirror (renamed or deleted upstream): 409
    `pull_request_base_missing`;
  - a stored commit the mirror no longer has: 404 `pull_request_commits_gone`; the page shows the
    notice (decision 10).
- The compare's other errors (`repo_not_mirrored`, `mirror_not_ready`, `mirror_busy`,
  `mirror_unavailable`, `no_merge_base`, and a bare 404 when the caller cannot see the repository)
  pass through unchanged.

**Merge-base guard (landmine).** Once a branch is merged into its base, `merge-base(base, head)`
is the head itself. The worker and the open must never store a merge base equal to the head
commit: they keep the previous one. Otherwise a pull request merged before ADEVT-1141 marks it
`merged` would store an empty diff for good.

**No stored merge base.** The open refuses a branch already on its base (decision 9), but the
worker can still meet one: a pull request opened before the push whose branch first reaches the
mirror already merged. Its merge base stays null. Wherever the table says "the stored merge
base" and there is none, the route reads with the base branch by name instead, which answers the
honest empty compare, and sets `already_in_base: true`. The page then says the commits were
already on the base when the mirror first showed the branch, so there is no diff to show.

### Mirror lag

While the session lives, the pull request response carries the session's head as loom last
reported it (`loom_sessions.head_commit`). When it differs from the stored head, the page says the
mirror is behind loom, with both short hashes, and that the branch shows once it is pushed (the
Push action, ADEVT-686, or loom's push-on-commit, which is a per-workspace opt-in and off by
default).

## Data model

Migrations `000105` onward (`make migrate-new`). New IDs are UUIDv7. Times are UTC.

```sql
ALTER TABLE source_repositories ADD COLUMN pull_request_counter INTEGER NOT NULL DEFAULT 0;

CREATE TABLE pull_requests (
    id                   UUID PRIMARY KEY,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id),
    number               INTEGER NOT NULL,
    project_id           UUID NOT NULL REFERENCES projects(id),
    session_id           UUID REFERENCES loom_sessions(id) ON DELETE SET NULL,
    head_branch          TEXT NOT NULL,
    base_branch          TEXT NOT NULL,
    title                TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    author_id            UUID REFERENCES users(id) ON DELETE SET NULL,
    state                TEXT NOT NULL CHECK (state IN ('open', 'closed', 'merged')),
    opened_commit        TEXT,        -- the head when opened; see below
    head_commit          TEXT,        -- the branch's tip as the mirror last showed it
    merge_base           TEXT,        -- the merge base with the base branch at head_commit
    landed_commit        TEXT,        -- ADEVT-1141 fills it
    branch_deleted_at    TIMESTAMPTZ, -- when the worker first found the branch gone from the mirror
    closed_at            TIMESTAMPTZ,
    closed_by            UUID REFERENCES users(id) ON DELETE SET NULL,
    merged_at            TIMESTAMPTZ, -- ADEVT-1141 fills it
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, number)
);
CREATE UNIQUE INDEX pull_requests_one_open_per_session ON pull_requests (session_id)
    WHERE state = 'open';
CREATE INDEX idx_pull_requests_project ON pull_requests (project_id, id DESC);
CREATE INDEX idx_pull_requests_open ON pull_requests (source_repository_id) WHERE state = 'open';

CREATE TABLE pull_request_work_items (
    pull_request_id UUID NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    work_item_id    UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (pull_request_id, work_item_id)
);
CREATE INDEX idx_pull_request_work_items_item ON pull_request_work_items (work_item_id);

CREATE TABLE pull_request_comments (
    id              UUID PRIMARY KEY,
    pull_request_id UUID NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    author_id       UUID REFERENCES users(id) ON DELETE SET NULL,
    body            TEXT NOT NULL,
    edit_count      INTEGER NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ
);
CREATE INDEX idx_pull_request_comments_pr ON pull_request_comments (pull_request_id, id);

CREATE TABLE pull_request_events (
    id              UUID PRIMARY KEY,
    pull_request_id UUID NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    actor_id        UUID REFERENCES users(id) ON DELETE SET NULL, -- NULL for the worker
    event_type      TEXT NOT NULL,
    metadata        JSONB NOT NULL DEFAULT '{}',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_pull_request_events_pr ON pull_request_events (pull_request_id, id);
```

- **`opened_commit`** is the mirror's tip at open when the branch is there, else the session's
  `head_commit` as loom last reported it, else null. The worker fills it from the first tip it sees
  when it is still null. It is shown, never read through the compare.
- **`session_id` is the opening session.** ADEVT-1144 decides how a continuing session joins.
- **Pull requests are never deleted** in this item, so the table has no `deleted_at`. Reads join
  `work_items` with `deleted_at IS NULL` for links, and the project routes already 404 a deleted
  project.
- **Event types:** `opened`, `edited` (metadata: which fields; the old and new title when the title
  changed), `closed`, `reopened`, `item_linked` and `item_unlinked` (metadata: the item's ID and
  number), `pushed` (metadata: `from` and `to` commits), `branch_deleted`. ADEVT-1141 adds `merged`.
- **The linked item's Activity** gets work item events `pull_request_linked` (on open and on a
  manual link) and `pull_request_unlinked`, internal visibility, metadata
  `{pull_request_id, repository_id, repository_name, number}`, rendered as "linked pull request
  weaver!12". `work_item_events.event_type` has no check constraint; the web's
  `ActivityTimeline.tsx` gains the two types.

## API

Every route sits under `/api/v1/{namespace}/projects/{projectKey}` in the `ExcludeCustomer` group,
with a new path constant `PathPullRequests = "pull-requests"`. `{repoId}` is the repository's UUID
and `{number}` the pull request's number; a pull request whose project is not the route's is 404.

| Method and path | Does | Roles |
|---|---|---|
| `GET /pull-requests?state=&repository=&cursor=&limit=` | The project's pull requests, newest first, cursor-paged. `state` is `open` (default), `closed`, `merged` or `all`; `repository` a repository ID | read |
| `POST /pull-requests` | Open: `{session_id, title, description}` → 201 | write |
| `GET /pull-requests/{repoId}/{number}` | One pull request, with its repository, links and session | read |
| `PATCH /pull-requests/{repoId}/{number}` | `{title?, description?}` | write |
| `POST /pull-requests/{repoId}/{number}/close` | open → closed; closing a closed one answers 200 unchanged | write |
| `POST /pull-requests/{repoId}/{number}/reopen` | closed → open; reopening an open one answers 200 unchanged | write |
| `GET /pull-requests/{repoId}/{number}/compare` | The diff and commits (How it works) | read |
| `GET /pull-requests/{repoId}/{number}/events` | The timeline's events, oldest first | read |
| `GET`, `POST /pull-requests/{repoId}/{number}/comments` | List (oldest first), add `{body}` | read, write |
| `PATCH`, `DELETE /pull-requests/{repoId}/{number}/comments/{commentId}` | Edit (author only), delete (author, or owner or admin) | write |
| `POST /pull-requests/{repoId}/{number}/items` | Link `{item_number}`: 201 new, 200 already linked | write |
| `DELETE /pull-requests/{repoId}/{number}/items/{itemNumber}` | Unlink: 204, 404 when not linked | write |
| `GET /items/{itemNumber}/pull-requests` | The pull requests linked to the item, newest first | read |

**The pull request JSON:** `id`, `repository {id, name, full_name}`, `number`, `state`, `title`,
`description`, `author {id, name, avatar}`, `head_branch`, `base_branch`, `opened_commit`,
`head_commit`, `merge_base`, `landed_commit`, `branch_deleted_at`, `closed_at`, `closed_by`,
`merged_at`, `created_at`, `updated_at`, `items [{item_number, display_id, title, status,
session_item}]`, and `session {id, title, status, ended_at, head}` (null once the session row is
gone; `head` is `loom_sessions.head_commit`). List rows carry the same fields without `description`
and `session`, plus `comment_count`.

**Validation and error keys** (each in `web/src/i18n/en.json` and every other locale):

| Case | Status and key |
|---|---|
| The session is not one of this project's items' sessions | 404 |
| The session has no branch | 409 `pull_request_no_branch` |
| The session has no repository, or it is deleted or no longer assigned to the project | 409 `pull_request_no_repository` |
| The session already has an open pull request (open, reopen) | 409 `pull_request_already_open` |
| The mirror has the branch and its tip is already on the base (open) | 409 `pull_request_already_on_base` |
| The base branch is unknown (neither the mirror nor the catalog names a default branch) | 409 `pull_request_base_unknown` |
| Reopening a merged pull request | 409 `pull_request_merged` |
| Unlinking the session's item | 409 `pull_request_session_item` |
| Linking an item of another project | 404 |
| Empty title; title or body over the limits items use | 400 with the items' keys or new `pull_request_*` keys |
| No stored head (compare) | 409 `pull_request_not_in_mirror` |
| The base branch is gone from the mirror (compare) | 409 `pull_request_base_missing` |
| A stored commit is gone (compare) | 404 `pull_request_commits_gone` |

`POST /pull-requests` resolves the base branch from the mirror's default branch, falling back to
`source_repositories.default_branch`. It requests a mirror sync through the same
`RequestSync` that `POST …/repositories/{id}/sync` uses, without that route's namespace-role check.

## Worker task

`pull_requests.heads`, a `PeriodicTask` registered in `api/cmd/worker/main.go` when `MIRROR_DIR`
is set (as `loom.merges` is), every `MIRROR_POLL_INTERVAL` (one minute by default) *(builder's
call)*. Each run, per repository with open pull requests, for each open pull request:

- Resolve `refs/heads/<head_branch>` in the mirror (`gitmirror.Reader`).
- **Found, and different from `head_commit`:** compute the merge base with the base branch's tip;
  store `head_commit` and, unless it equals the head (merge-base guard), `merge_base`; fill
  `opened_commit` if null; clear `branch_deleted_at`; record `pushed {from, to}`. Every write is
  conditional on the row still being open and still holding the `head_commit` it read, so a close
  or a second worker in between wins.
- **Not found:** set `branch_deleted_at` and record `branch_deleted`, once.
- A missing or unreadable mirror skips the repository; the run has a time budget, as
  `loom.merges` has. A repository that is deleted, or no longer assigned to the pull request's
  project, is skipped too *(builder's call)*; its pull requests keep their stored commits, and the
  page shows whatever the compare then answers.

## Pages

All strings in every locale (`web/src/i18n/*.json`). A new page follows
`docs/claude/adding-a-page.md` (route, `scope.ts`, `sidebarNav.ts`, `sticky-page-header`).

- **Project → Pull requests** (`/projects/{key}/pull-requests`), a sidebar entry after Issues. A
  state filter (Open, Closed, Merged, All) and a repository filter. Each row: `weaver!12`, the
  title, a state badge, the author, `head_branch → base_branch`, when opened, the comment count.
- **Repository → Pull requests**, a third tab in `RepoHeader` beside Code and Memories, at
  `/projects/{key}/repositories/{repoId}/pull-requests` (declared before `repositories/:repoId/*`),
  the same list filtered to the repository.
- **Item → Pull requests**, a tab (`?tab=pull-requests`) beside Repositories: the item's linked pull
  requests, and an **Open pull request** button. Its dialog lists the item's sessions that have a
  branch and a repository and no open pull request (newest first, the newest preselected), with a
  title (default: the item's title) and a description.
- **The pull request page** (`/projects/{key}/pull-requests/{repoId}/{number}`), a sub-page with no
  palette entry:

```
weaver!12  Pull requests: schema, API and pages                [Edit] [Close]
(Open)  Aidan wants to land aidanb/adevt-1139-… into main
┌ notice when needed: not in the mirror yet / mirror behind loom / commits no longer in the
│ mirror / branch deleted / already on main
[ Conversation ] [ Commits 7 ] [ Files changed 23 ]
┌──────────────────────────────────────────────┐ ┌ Linked items ───────────┐
│ description (markdown)                       │ │ ADEVT-1139 (session)    │
│ ── timeline: opened · pushed 3 commits ·     │ │ ADEVT-1140      [x]     │
│    comments · closed · reopened · linked ... │ │ [+ Link item]           │
│ [ comment box ]               [Comment]      │ ├ Session ────────────────┤
└──────────────────────────────────────────────┘ │ title · status · link   │
                                                 ├ Commits ────────────────┤
                                                 │ opened at  abc1234      │
                                                 │ head       def5678      │
                                                 │ merge base 0123abc      │
                                                 └─────────────────────────┘
```

  Conversation interleaves comments and events by time. Commits lists the compare's commits
  (hash, subject, author, when). Files changed renders the compare's files with the shared diff
  renderer.

- **The shared diff renderer.** `HunkView`, `FileBody` and the file list leave
  `web/src/components/agent/AgentChanges.tsx` for a shared component that both the Changes panel
  and the pull request page use. Its rows are keyed so two files with one path stay distinct
  (decision 12), and the Changes panel's open/closed state keeps working across refetches.
- **Loom's GitHub pull request** label (`agent.pr`) becomes "GitHub PR #{{number}}" in every
  locale.
- **Comments** on the pull request page are a new component built from the item comment list's
  parts (avatar, date, textarea). No paste-upload (attachments belong to items), no portal
  visibility, no inline anchors.

## Constraints

- `handler → service → repository`; RBAC in the service; interfaces declared by the consumer.
- Number allocation inside the insert's transaction (`UPDATE source_repositories SET
  pull_request_counter = pull_request_counter + 1 … RETURNING`), never a separate read.
- Cursor paging by ID; UUIDv7 for pull requests, comments and events.
- git runs only through `api/internal/vcs/gitmirror`; this item adds no subcommand to either
  allowlist.
- New repository queries are checked with `scripts/pg-scratch.sh` and `PREPARE`.
- Errors wrapped with context; user-facing errors through `model.NewKeyedError`.
- `docs/ARCHITECTURE.md` gains a Pull requests section (tables, routes, the worker task, which
  revisions a page reads).

## Testing

- **Handler tests** for every route: roles (viewer reads, gets 403 on writes; a customer or
  non-member 404), each error key above, state transitions, the one-open-per-session refusal, the
  session-item link refusal, and the compare's revision choice per state, including
  `already_in_base` and the pass-through of mirror errors.
- **Service tests** for number allocation and open (base resolution, opened commit fallback, the
  refusal of a branch already on its base, the item link, the item event, the sync request).
- **Worker tests** for `pull_requests.heads`: a moved tip, an unchanged tip, a deleted branch
  (recorded once), the merge-base guard, a first sight already on the base (merge base stays
  null), a close racing the write.
- **Repository queries** through `scripts/pg-scratch.sh`, including the counter under concurrent
  opens and the partial unique index.
- **Vitest** for the pure helpers (the `weaver!12` ref, interleaving the timeline, diff row keys).
- **E2E**: open a pull request from the item's tab for a session whose branch is in the E2E git
  fixture; comment; close; reopen; see the diff and commits; and see them still after the session
  ends. The Agents workspace's Changes panel spec still passes.

## Left to the builder

- Title and body length limits (follow items'), and which existing keys they reuse.
- How the Open dialog gets the item's sessions (the item page already loads them).
- The row key scheme for the shared diff renderer, within decision 12.
- Split of the work into stories (the API, the worker task and the pages are natural seams).
