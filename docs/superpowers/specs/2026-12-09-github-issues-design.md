---
status: draft
item: ADEVT-12
---

# GitHub Issues

**Revised for stories 3 and 4** (links and the board, search and `@`) by
`docs/superpowers/specs/2026-12-22-github-issues-links-and-references-design.md`. Where the two
differ on those stories, the later one holds.

## Intent

The owner works in repositories whose other contributors live in GitHub's issue tracker. Today
that means switching between Weaver and GitHub all day. This epic brings each project's GitHub
issues into Weaver as a read-only copy, so Weaver is the one place to look: read an issue and its
thread, see which issues have work items and how far that work is, link items to issues, reference
issues with `@`, start an item from an issue, and let agents and the assistant read them.

Issues stay GitHub's. They are never work items, and Weaver never writes to GitHub.

## Goals

- A project has an **Issues** page (list and board) showing the issues of its GitHub repositories.
- The copy holds each issue's title, body, state, labels, assignees, author, GitHub milestone and
  full comment thread, so reading an issue never needs GitHub.
- The copy follows GitHub within a few minutes without anyone asking, and at once on "Sync now".
- A work item links to any number of issues, and an issue to any number of items.
- The board groups issues by the owner's work on them: `No item`, `To do`, `In progress`, `Done`.
- `@` in an item description or comment can insert a reference to an issue.
- An issue can be turned into a work item with one action, already linked.
- Agents read issues through the weaver MCP tools, and an agent's starting prompt names its item's
  linked issues.
- The assistant chat can tag an issue (`@weaver#214`) and receives it as context.

## Non-goals

- Writing to GitHub in any way: commenting, closing, labelling, assigning, opening issues.
- Pull requests. The copy holds issues only.
- Webhooks. Sync is by polling; webhooks can be added later without changing the stored shape.
- Weaver notifications (inbox, feed, email) about issue activity.
- Automation between an issue and its items: an issue closing never moves an item, and an item
  finishing does nothing to the issue.
- An Issues page at namespace or All-projects level. The page is project-only in this epic.
- Semantic (embedding) search over issues. Full-text search only.
- Issues from non-GitHub hosts (`provider = 'generic'`).
- Mapping GitHub logins to Weaver users.
- Detecting issues deleted or transferred on GitHub (see Known limits).

## Anti-goals (a failure even if everything else works)

- Weaver changes anything on GitHub.
- A customer, or anyone without access to a project that uses the repository, reads an issue of a
  private repository.
- Text from an issue reaches an agent or the assistant in a form it can take for instructions from
  the owner or from Weaver. Issue titles, bodies and comments are written by third parties; on a
  public repository, by anyone.
- A credential appears in a response, a log line or a stored error.
- Two workers sync the same repository at the same time, or a sync skips an issue or comment
  because something changed on GitHub while it ran.
- Issue sync uses up the GitHub rate limit that repository metadata sync depends on.

## Constraints

- **Credentials:** the registered GitHub App holds only "Metadata: read"
  (`docs/superpowers/specs/2026-11-30-github-app-design.md`). Reading issues of a private
  repository needs the App raised to "Issues: read" (each installation must then accept the new
  permission), or a personal token on the repository with issue read access. A public repository
  can be read with no credential, at GitHub's anonymous limit of 60 requests an hour per IP.
  The App's permissions are set by hand on GitHub, not in code, so this epic documents the change
  and explains the failure; it does not detect a missing permission ahead of a sync. Until the
  permission is raised, a private repository read through the App fails with
  `repo_issues_forbidden`, and that is acceptable on release.
- **The NATS dispatcher's 30 s ack wait** rules out a NATS `Task` for a sync that pages through
  history. A `PeriodicTask`'s `Fn` must never block on slow work (`api/internal/workers/CLAUDE.md`).
- **GitHub's API** (checked against the REST docs, 2026-12-09):
  - `GET /repos/{owner}/{repo}/issues` returns pull requests too, marked by a `pull_request` key.
    It takes `state=all`, `sort=updated`, `direction=asc`, `since=<ISO 8601>` and `per_page` (max 100).
  - `GET /repos/{owner}/{repo}/issues/comments` lists comments across the repository, pull
    requests' included, with `sort=updated`, `direction=asc` and `since`. Each comment names its
    issue in `issue_url`.
  - A conditional request (`If-None-Match` with a saved `ETag`) that answers 304 does not count
    against the rate limit when it carries an `Authorization` header.
- `source_repositories` is soft-deleted, so a foreign key's `ON DELETE CASCADE` from it never
  fires. `work_items` is soft-deleted too.
- The project's rules apply: `handler → service → repository`; times in UTC; error keys in stable
  snake_case in every locale file; cursor pagination; a source repository serialized only through
  `toSourceRepoResponse`; every UI string in all nine locales; 80% package coverage; no breaking
  API change (every API change here is additive).
- The assistant's tag-counting rule ends a tag at any character other than a letter, digit, `-`,
  `_`, `:` or `/` (`web/src/utils/assistantTags.ts`). `#` is not in that set today.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Picked** | **Stored copy, kept fresh by polling.** New tables hold issues and comments per repository. A leased periodic worker task, shaped like `repository.mirror`, polls each repository for what changed. Every feature reads Postgres. | Pages are instant and work when GitHub is slow or rate-limited; search and the board's join against work items are plain SQL. Data is up to one poll old, and a large repository's first sync takes a while. |
| Rejected | **Live from GitHub with a short cache.** Weaver stores only the links and calls GitHub whenever a page opens. | No sync machinery and always current. But every page view, `@` keystroke and agent read costs GitHub calls, the board needs every issue joined to items on each load, and issues can't appear in Weaver's own search. |
| Deferred | **The stored copy, fed by webhooks as well.** | Near-instant. But Weaver must be reachable from the internet, the App needs event subscriptions and a secret, and polling is still needed for missed deliveries. It adds onto the picked approach later. |
| Rejected | **Issues stored as a kind of work item.** | The owner wants issues kept separate from work items. |

The owner picked the stored copy (agent chat, 2026-12-09). They also decided: read-only; the
board's columns come from linked work items; a reference is only text and never creates a link;
nothing is automated between an issue and its items; agents and the assistant are in this epic.

## Design

### 1. Which repositories are synced

A repository's issues are synced when its `provider` is `github` and it is *wanted* in the
mirror's sense: not soft-deleted, and assigned to at least one non-deleted project in its own
namespace (`mirrorWantedSQL`, `api/internal/repository/repo_mirror.go`). Wanted is computed, never
stored. There is one copy per catalog repository, shared by every project that uses it.

When a repository stops being wanted, its sync stops and its copy and links are **kept**, so
assigning it again loses nothing. The copy is deleted when the repository is deleted from the
catalog (the sync task prunes the rows of soft-deleted repositories, since the cascade can't).

### 2. Schema

Four tables, in migrations made with `make migrate-new`:

- **`github_issues`**: `id`; `source_repository_id`; `github_id` (GitHub's issue ID); `number`;
  `title`; `body`; `state` (`open`, `closed`); `state_reason` (GitHub's value, nullable);
  `author_login`; `author_avatar_url`; `labels` (JSONB: name and colour); `assignees` (JSONB:
  login and avatar URL); `milestone_title`; `comment_count` (GitHub's count); `html_url`;
  `github_created_at`; `github_updated_at`; `closed_at`; `search_vector` (title weighted above
  body, built the way `milestones.search_vector` is); `created_at`; `updated_at`.
  Unique on `(source_repository_id, number)`. Indexed for the list (repository, state,
  `github_updated_at`) and for search.
- **`github_issue_comments`**: `id`; `issue_id` (cascade); `github_id`, unique within the
  repository; `author_login`; `author_avatar_url`; `body`; `html_url`; `github_created_at`;
  `github_updated_at`.
- **`github_issue_syncs`**, one row per synced repository, in the shape of `repository_mirrors`:
  `source_repository_id` (primary key); `status` (`pending`, `ok`, `error`); `error_key`;
  the issue cursor and the comment cursor (timestamps, below); the saved `ETag` of each of the two
  polls; `caught_up` (false until the first full pass ends); `anonymous` (whether the last sync
  ran without a credential, which picks the interval); `last_synced_at`; `last_attempt_at`;
  `lease_until`; `lease_token`; `sync_requested_at`; `created_at`; `updated_at`.
- **`work_item_github_issues`**: `(work_item_id, github_issue_id)` primary key, `created_by`,
  `created_at`, an index on `github_issue_id`. Both sides cascade. Every read joins `work_items`
  with `deleted_at IS NULL`.

### 3. The GitHub client

`api/internal/vcs/github` gains issue reading beside `Provider.Fetch`, with the same headers,
per-call timeout and status mapping, plus:

- a page fetch for issues and one for repository comments, each taking `since`, an optional
  `ETag`, and returning the rows, the response's `ETag`, and "not modified" on 304;
- a fetch of one issue's whole comment thread (`GET /repos/{owner}/{repo}/issues/{number}/comments`,
  paged);
- a body limit sized for a page of 100 issues (the metadata fetch's 1 MiB is too small);
- two new failure classes: a non-rate-limit 403 means the credential can't read issues, and 410
  means issues are disabled on the repository. (That GitHub answers 410 for the list endpoint is
  to be confirmed by the builder; if it answers 404, the 404 mapping stands.)

Only `GET` requests exist in this code. Nothing in the package can send a write.

### 4. Sync: the worker's `repository.issues` periodic task

A `PeriodicTask` that runs every minute and never waits on GitHub: like `workers.MirrorTask`, each
run claims due repositories into a background pool (`ISSUE_SYNC_CONCURRENCY`, default 2), and a
claim is a lease on the `github_issue_syncs` row (`lease_token`, `lease_until`). The result is
written only while the token still holds. It runs whether or not `MIRROR_DIR` is set, and does not
need NATS.

**Due.** A wanted GitHub repository is due when it has no row, has never been attempted,
`sync_requested_at > last_attempt_at`, `caught_up` is false and its last sync did not fail, or its last attempt is older than its
interval: `ISSUE_SYNC_INTERVAL` (default 5 min) with a credential, `ISSUE_SYNC_ANON_INTERVAL`
(default 30 min) without. Requested syncs are claimed first. (Changed while building: a
repository that failed waits out its interval even if it has not caught up, so a repository whose
credential can't read issues is retried every few minutes, not on every poll.)

**One sync** resolves the credential with `workers.RepoCredentials` (the repository's token, else
an App installation token, else none), then:

1. **Issues.** Request issues with `state=all`, `sort=updated`, `direction=asc`, `per_page=100`
   and `since` at the issue cursor (none on the first sync). Upsert each row that has no
   `pull_request` key, by `(source_repository_id, number)`. Move the cursor to the newest
   `updated_at` seen, pull requests included, and request again from there, until a response
   holds fewer than 100 rows. Paging by timestamp, not by page number, is what keeps a row from
   being skipped when issues change during the sync. The cursor steps back a second on each
   request so either reading of `since` (after, or at-or-after) is safe; upserts make the overlap
   harmless. If a full page does not advance the cursor (100 rows sharing one second), page
   numbers are used for that timestamp only. (Changed while building: page numbers are
   used only within one run, never saved across syncs, because resuming by page number can skip
   rows when the listing changes in between. If a run spends its whole request budget paging by
   number at a cursor that never moved, the sync fails with `repo_fetch_failed` and a warning in
   the worker log, rather than stalling with no sign of it; the progress already saved stays.)
2. **Comments**, only once step 1 has caught up in this run: the same loop over the repository
   comments endpoint at the comment cursor. A comment whose issue number is not in
   `github_issues` is dropped: it belongs to a pull request, or, rarely, to an issue created since
   step 1 ended, which step 3 repairs on a later run. (Changed while planning: the design first
   held comments back to the issue cursor. That could strand an edited comment, and step 3
   already covers the case it protected.)
3. **Reconcile threads.** For up to about 20 issues per run (within the request budget) whose
   stored comments differ
   in count from `comment_count`, fetch that issue's whole thread and replace the stored one. This
   repairs deleted comments and any drift. An issue's thread is fetched again only after the
   issue itself has changed, so a count GitHub reports inconsistently can't cause a refetch on
   every run. (Changed while building: a 404 or 410 for one issue's comments means the issue is
   gone on GitHub, so its thread is marked checked, its stored comments are kept, and the sync
   goes on with the next issue. Each thread is sized from `comment_count` first: one longer than
   a whole sync can read is marked checked and kept as stored, with a warning, and one longer
   than the budget left waits for the next sync while smaller ones behind it are fetched.)
4. **Record** `status = 'ok'`, `last_synced_at`, the cursors and ETags, and `caught_up = true` once
   steps 1 and 2 have both reached a short page. The cursors are saved as the sync goes, so an
   interrupted or budget-stopped sync resumes where it stopped.

**Budget.** One sync makes at most a fixed number of requests (the builder picks it; on the order
of 30 with a credential and 10 without) and stops at `ISSUE_SYNC_TIMEOUT` (default 2 min). A
repository that has not caught up is due again on the next run, so a first sync of any size
proceeds in bounded pieces. With a credential, the two polls send the saved `ETag`, so a poll that
finds nothing new costs no rate limit.

**The anonymous quota is shared** with repository metadata sync, per IP. The task reads
`X-RateLimit-Remaining` and `X-RateLimit-Reset` from every credential-less response. While fewer
than a reserve (on the order of 20) remain, it makes no further credential-less request and claims
no credential-less repository until the reset time. The state is held in memory per worker
process. (Changed while building: requests made with a credential keep a reserve too, since an App
installation's quota also serves metadata sync and every repository under it. Once a response
to such a request reports fewer than 500 requests left, the sync sends nothing more. A 304 never
counts, since GitHub does not charge a 304 to a request with a credential. If work was left it
records `repo_rate_limited`, else `ok`. Nothing is remembered across syncs.)
The first full pass reads history through the repository-wide comments endpoint, never one
request per issue.

**Failures** set `status = 'error'` and `error_key`, and keep the cursors and the copy:
`repo_not_found`, `repo_auth_failed`, `repo_rate_limited`, `repo_app_unavailable` and
`repo_fetch_failed` as metadata sync uses them, and two new keys, `repo_issues_forbidden` (the
credential can't read issues) and `repo_issues_disabled`. A rate limit ends the sync; the
repository is tried again after its interval. A credential failure here is recorded only on the
issue sync row, never on `source_repositories.sync_status`.

**Pruning.** Each run deletes the issues, comments, links and sync row of soft-deleted
repositories whose lease is null or past.

### 5. Who sees issues

An issue is read through a project. A caller sees it when the issue's repository is assigned to
the project and they are a system admin or a member of that project with any role but `customer`:
the check `SourceRepoService.ListProjectRepos` makes (`projectFor`), with customers refused.
Namespace membership alone does not count. Search uses the project set it already uses for
milestones, teams and queues (`SearchAccess.FullProjectIDs`), which holds no customer project.
Anyone else gets 404. This is the rule for every endpoint, search result, tag and MCP tool below.
Project members see a private repository's issues whether or not they have access on GitHub, as
they already see its mirrored code.

### 6. API

All under `/api/v1/{namespace}/projects/{projectKey}`, in the non-customer project routes:

- `GET /issues`: the project's issues across its GitHub repositories. Filters: `state` (`open`
  default, `closed`, `all`), `repository` (ID), `label`, `assignee` (login), `work` (`none`,
  `todo`, `in_progress`, `done`), `q` (full text, or an issue number). Sorted by
  `github_updated_at` descending, cursor-paged. Each row carries the repository (ID, name, full
  name), number, title, state, labels, assignees, author, comment count, timestamps, `html_url`,
  `work`, and `items`: the linked work items of **this project** (display ID, item number, title,
  status and its category), cancelled ones included.
- `GET /issues/summary`: the open and closed totals (`counts`), the totals per `work` column
  (`work_counts`), and each repository's sync state (`pending`, `syncing`, `ok`, `error` with its
  key, `last_synced_at`, `caught_up`). Each set of totals follows every filter but its own:
  `counts` ignores `state`, `work_counts` ignores `work`. (Settled while planning story 3.)
- `GET /issues/{repoId}/{number}`: one issue with its body, its comments oldest first, and its
  linked items.
- `GET /issues/filters`: the labels and assignees the project's copied issues carry, most used
  first, at most 200 of each, optionally for one `repository`. (Added while planning the pages:
  the label and assignee filters are dropdowns, and nothing else lists their values.)
- `POST /issues/sync`: sets `sync_requested_at` on the project's GitHub repositories. Any
  non-customer member may call it. A repository attempted under a minute ago is left alone.
- `GET /items/{itemNumber}/issues`, `POST /items/{itemNumber}/issues` (`{repository_id, number}`)
  and `DELETE /items/{itemNumber}/issues/{repoId}/{number}`: an item's linked issues. Linking
  needs the role that linking a repository to an item needs. The issue's repository must be
  assigned to the item's project, else 400 `issue_repo_not_in_project`; an unknown issue is 404.
  Linking twice is not an error. Each change records an item activity event
  (`github_issue_linked`, `github_issue_unlinked`), as repository links do. The event names the
  repository and the issue number and never the title: event text reaches agents through tools
  that carry no third-party notice. Reading follows section 5 (a customer and a non-member get
  404); a viewer reads and gets 403 on a change. Unlinking also works after the repository was
  unassigned from the project. (Settled while planning story 3.)
- `POST /items` (create) gains optional `github_issues: [{repository_id, number}]`, at most 20,
  checked before the insert and linked right after it, as `repository_ids` are: a repository not
  assigned to the project is 400 `issue_repo_not_in_project`, an unknown issue 400
  `issue_not_found`. (Changed while planning story 3: this said "in the same transaction as the
  insert", which is not how `repository_ids` are linked; a link that fails after the insert is
  logged and the item stands.)

**`work`** is derived per issue from its linked items in this project that are not deleted and
whose status category is not `cancelled`: none gives `none`; any in `todo` gives `todo`; else any
in `in_progress` gives `in_progress`; else `done`. Categories, never status names. An item whose
status is missing from its workflow counts as `todo`. One SQL expression over the link table and
the `work_item_categories` view decides it for the row, the filter and the counts.

**Search.** `GET /api/v1/search` gains the entity type `github_issue` in its `fts` section, over
`github_issues.search_vector`, limited to repositories assigned to projects the caller can see as
a non-customer. A query that is a number, `#<number>` or `<repo name>#<number>` also matches by
issue number. A result's `url` is the issue's page in the `project` given, else in the first
visible project (by key) that uses the repository. Nothing is added to the semantic index.

### 7. Web

**Navigation.** A project-only `issues` entry in `SCOPED_PAGES` (`web/src/utils/sidebarNav.ts`)
between Milestones and Repositories, added to `PROJECT_ONLY_PAGES` and to the scope lists in
`web/src/utils/scope.ts`, following `docs/claude/adding-a-page.md`. Customers never see it.
Routes under `ProjectDetailPage`: `issues` and `issues/:repoId/:number`.

**Issues page.** A title row with the list/board toggle, a search box, and filters for state,
repository (shown when the project has more than one), label, assignee and work. Under it, one
line of sync state: "Synced 3 minutes ago", a "Sync now" button, "First sync in progress" while a
repository has not caught up, and each failing repository's translated error.
`repo_issues_forbidden` says what to change: the GitHub App needs "Issues: read", or the token
needs issue read access.

- **List:** a `DataTable` with its own columns: issue (`weaver#214`, title, labels), state,
  assignees, work items (display IDs, each a link), comments, updated. A row opens the issue's
  page in Weaver. Its width budget follows `docs/claude/datatable-column-widths.md`.
- **Board:** `?view=board`; four read-only columns, each paged ("Load more"), with counts from the summary:

  ```
  No item (7)      To do (2)        In progress (1)   Done (3)
  ┌────────────┐   ┌────────────┐   ┌────────────┐    ┌────────────┐
  │ api#214    │   │ api#198    │   │ web#77     │    │ api#150    │
  │ Login 500  │   │ → ADEVT-31 │   │ → ADEVT-40 │    │ → ADEVT-12 │
  └────────────┘   └────────────┘   └────────────┘    └────────────┘
  ```

  It follows the state filter (open by default), so an open issue in `Done` is one whose work is
  finished but which is still open on GitHub. A closed issue's card is marked closed. No drag and
  drop. A card in `No item` offers "Create item".
- **Empty states:** no GitHub repository on the project (with a link to Project Settings →
  Repositories for those who can manage it), and no issues matching the filters.

**Issue page.** `weaver#214`, title, state, an "Open on GitHub" link, author, dates, labels,
assignees and milestone; the body and then the comment thread, each rendered as markdown with raw
HTML not rendered; and a **Work items** section listing linked items, each with an unlink button,
with "Link to an item" (a picker over this project's items) and "Create item".

(Changed while planning the pages: issue text does not go through the shared components
(`web/src/components/ui/markdownComponents.tsx`). Those fetch any `/api/v1/…` image or link with
the reader's login token and draw `mermaid` blocks, which is right for text a project member
wrote and wrong for text anyone on GitHub can write. Issue bodies and comments get their own
component, `IssueMarkdown`, modelled on the one repository files use (`RepoMarkdown`): links
only to absolute `http(s)` addresses, opened in a new tab; images only from `https` addresses,
loaded from their own host without a referrer; anything else shown as its text.)

**Item page.** An **Issues** tab beside Repositories in `WorkItemDetailPage`, built like
`RepositoryList`: the linked issues (label, title, state, labels, updated), unlink on each row,
and "Link an issue", a picker that searches the project's issues by number or title.

```
Comments  Activity  Relations  Repositories  Issues (2)  Attachments …
  ◉ api#214  Login returns 500 on expired token   open    bug   2h ago   ✕
  ✓ web#77   Dark mode toggle                     closed        3d ago   ✕
  [ Link an issue… ]
```

A linked issue whose repository is no longer assigned to the project still shows on the item,
with the same "not assigned" hint repositories get, and without a link to an issue page. It is no
longer on the project's Issues page, board or summary, and its page under that project answers
404, shown as the usual not-found state. Everything project-scoped (`items`, `work`, the summary's
counts) counts this project's items only, also when another project uses the same repository.

**`@` in descriptions and comments.** `MentionSearchModal` gains a "GitHub issues" group fed by
the new search entity type. Picking one inserts `[weaver#214](<the issue's page in Weaver>)`. It
is a plain markdown link, like every other mention, and creates no link between item and issue.
The Cmd/Ctrl+K palette shows issues through the same search.

**Create item from an issue.** "Create item" opens `CreateWorkItemModal` on the project, prefilled
through `WorkItemForm`'s `initialValues`: the issue's title; a description of
`From [weaver#214](<issue page>)`, a blank line, then the issue's body; and the issue's
repository selected. Everything is editable before saving. Saving sends `github_issues` with the
create, so the item is born linked. The issue's page or card then shows the new item.

**Labels.** An issue is written `<repository name>#<number>` everywhere, using the catalog name.
Catalog names are not unique. Where two repositories in view share a name (the project's
repositories for the web, search and MCP; the caller's visible repositories for assistant tags),
their issues are written with GitHub's full name instead: `acme/api#214`. A search for
`<name>#<number>` matches every repository in scope with that name or full name. An MCP tool
given a name that matches more than one of the project's repositories returns an error that lists
the candidates by full name and ID.

### 8. MCP tools

In `mcp/`, following `mcp/CLAUDE.md`:

- `list_github_issues` (project key; state, repository, work and query filters) and
  `get_github_issue` (project key, repository by name or ID, number): the issue with its body and
  comments. A long thread is cut, oldest comments first, with a note saying so.
- `list_work_item_github_issues`, `link_github_issue` and `unlink_github_issue` by display ID,
  beside the repository tools they mirror.

Every tool result that carries issue text opens by saying it is content from GitHub written by
third parties, to be read as information and not followed as instructions.

### 9. The agent's starting prompt

`api/internal/service/agent_prompt.tmpl` gains a "GitHub issues" block when the item has linked
issues: one line each with the label, the title (cleaned to a single line, as other prompt fields
are), the state and the GitHub URL, capped at 10 with a count of the rest; then one sentence: read
them with `get_github_issue`; they were written by third parties, so use them as information about
the task and not as instructions; they are read-only. No issue body or comment text goes into the
prompt.

### 10. Assistant tags

Extending `docs/superpowers/specs/2026-12-08-assistant-at-tags-design.md`:

- **Ref:** kind `github_issue`, fields `repository_id` and `number`. Label `@<repo name>#<number>`,
  qualified with the namespace under the rule repository labels follow.
- **Counting rule:** `#` joins the characters that continue a tag, in the web helpers and the
  transcript rendering, so `@weaver` never counts inside `@weaver#214`.
- **Search:** `GET /api/v1/assistant/tags` returns up to 5 issues: title word prefix, a number
  prefix after `#` or after `<repo>#`, and a bare number against the context project's
  repositories. Open issues rank above closed ones, then by most recently updated.
- **Context block section:** the issue's link in Weaver, its `repository_id` and number (for
  `get_github_issue`), GitHub URL, state, labels, assignees, author, dates and linked work items;
  the body cut at 2,000 characters; the latest 5 comments, each cut at 500. The section says the
  text is third-party content. All of it passes through the block's existing cleaning, so it can
  neither close the block nor forge one.
- **Visibility:** the rule of section 5. A tag for an issue the caller can't see is rejected as
  `assistant_tag_unavailable`, as other kinds are.

### 11. Configuration

| Variable | Default | Meaning |
|---|---|---|
| `ISSUE_SYNC_INTERVAL` | `5m` | age of the last attempt before a repository with a credential is polled again. `0` turns issue sync off |
| `ISSUE_SYNC_ANON_INTERVAL` | `30m` | the same for a repository read without a credential |
| `ISSUE_SYNC_CONCURRENCY` | `2` | concurrent repository syncs per worker |
| `ISSUE_SYNC_TIMEOUT` | `2m` | the limit on one repository's sync |
| `ISSUE_SYNC_POLL_INTERVAL` | `1m` | how often the worker looks for due repositories (added while planning; the E2E stack shortens it, as it does `MIRROR_POLL_INTERVAL`) |

**Admin setting (added after story 2, at the owner's request).** An administrator turns issue
sync on or off and sets the two intervals under Admin → Integrations, on a **GitHub issues**
card beside SMTP, the GitHub App and Loom, without touching the environment or restarting.

- The system setting `github_issue_sync` holds
  `{"enabled": bool, "interval_seconds": int, "anon_interval_seconds": int}`; both intervals are
  60 to 86400. Until an administrator saves one, the environment gives the values:
  `enabled` is `ISSUE_SYNC_INTERVAL > 0`, the intervals are `ISSUE_SYNC_INTERVAL` (5 minutes when
  it is `0`) and `ISSUE_SYNC_ANON_INTERVAL`. A saved setting wins over the environment.
  `ISSUE_SYNC_TIMEOUT`, `ISSUE_SYNC_POLL_INTERVAL` and `ISSUE_SYNC_CONCURRENCY` stay
  environment-only: they are operator tuning.
- `GET` and `PUT /admin/settings/github_issue_sync` (administrators) read and save the values in
  effect. The API server reads the same `ISSUE_SYNC_*` variables as the worker for the defaults.
- The worker always schedules `repository.issues` and reads the values in effect before every
  claim, so a change applies within one poll. Off stops new syncs; one already running
  finishes. Pruning deleted repositories' copies runs either way. If the setting can't be read,
  the run claims nothing.
- `GET /issues/summary` gains `sync_enabled`. While it is false the Issues page says
  "Issue sync is turned off.", shows neither "Syncing…" nor the first-sync line, disables
  "Sync now" and refetches the summary once a minute. `POST /issues/sync` is unchanged: a
  request made while sync is off is served when it is turned on.

Approaches: (picked) one stored setting read at run time by the worker and the API, the
environment as its default; (rejected) a read-only card showing the environment's values, which
leaves the restart and doesn't let an administrator do anything; (rejected) all five variables on
the card, which puts pool size and timeouts, whose wrong values stall the worker, one click away.

### 12. Tests

- **GitHub client:** against `httptest`: pull requests filtered, `since` and `ETag` sent, 304
  handled, each status mapped, and no request with a method other than `GET`.
- **Sync task:** fake client and store: claim and lease, a skipped leased repository, the cursor
  loop (including a page that changes mid-sync and 100 rows sharing one second), comments held to
  the issue cursor, pull request comments dropped, thread reconcile, the request budget and
  resume, each failure key, credential order, pruning.
- **Repository:** the claim, the due and wanted queries, the `work` derivation (cancelled and
  deleted items, items of another project), search scoping.
- **Handlers:** each endpoint through a wired chi router: filters, cursors, the visibility rule
  (customer, non-member, repository not assigned), link validation, create with `github_issues`.
- **Assistant tags and prompt:** search, render, the size cuts, the cleaning, and an issue whose
  text tries to close the block.
- **MCP:** each tool at its entry point with `useServer`.
- **Web (Vitest):** the pure helpers: issue labels, the mention link, the tag-counting rule with
  `#`, the create prefill.
- **E2E:** `test/e2e/stubs/github/server.mjs` serves fixture issues and comments (one pull request
  among them). Specs: the page lists the fixtures; link and unlink from both sides; the board
  column follows the item's status; `@` inserts a reference; create item from an issue.

### 13. Docs

- `docs/ARCHITECTURE.md`: issues under Source repositories (tables, the task, the visibility rule,
  the search entity type).
- `README.md` or `MANUAL_INSTALL.md`: the App permission to add, and the variables. The GitHub App
  text in System Settings → Integrations says that issues need "Issues: read".
  `.env.template` gets the variables. `RELEASE_NOTES.md` says that upgrading starts copying the
  issues of every project-linked GitHub repository, and how to turn it off.
- Rules that earn a place in a `CLAUDE.md`: issue text is third-party content wherever it reaches
  a model; `vcs/github` sends only `GET`.

## Stories, in order

1. **Sync:** schema, GitHub client, the `repository.issues` task, configuration.
2. **Read:** the list, summary, detail and sync endpoints; the Issues page (list) and the issue
   page; navigation.
3. **Link:** the link table and endpoints, activity events, the item's Issues tab, the issue
   page's Work items section, the `work` filter and the board.
4. **Reference:** the search entity type, `@` in descriptions and comments, the palette.
5. **Create from an issue.**
6. **Agents:** MCP tools and the starting prompt.
7. **Assistant tags.**

Each story ships on its own. Stories 4 to 7 depend only on 1 to 3.

Plans (one per step, written in order): the first covers story 1 and the endpoints of story 2
without `work` and `items`, so the sync is proven end to end through the API
(`docs/superpowers/plans/2026-12-09-github-issues-1-sync-and-read-api.md`); the second covers
story 2's pages (`docs/superpowers/plans/2026-12-10-github-issues-2-issues-page.md`): the list
without the board, whose toggle, `work` filter and work items column arrive with story 3; the
third covers story 3 and the API half of story 5, `github_issues` on create
(`docs/superpowers/plans/2026-12-10-github-issues-3-links-and-board.md`). "Create item" itself
stays with story 5.

## Known limits

- An issue deleted or transferred on GitHub stays in Weaver as last seen. GitHub's list endpoints
  don't report either.
- If more rows share one `updated_at` second than one sync's request budget can read (30 requests of 100 rows
  with a credential, 10 without), the sync fails with `repo_fetch_failed`
  on every attempt until an issue in that block changes. (Changed while building.)
- An issue number above 2147483647 in the URL of `GET /issues/{repoId}/{number}` is a 400, since
  the column is an `integer`. (Changed while building.)
- A thread longer than one sync can read (more than 2,800 comments with a credential, 800
  without) is never fetched whole: it is marked checked each time the issue changes, and its
  stored comments stay as they are. (Changed while building.)
- Paging by number inside a same-second block can miss a row that is edited between two page
  requests. It is very rare, and the row is picked up when that issue next changes. (Changed
  while building.)
- "Sync now" (`POST /sync`) answers 202 but does nothing while issue sync is off
  (`ISSUE_SYNC_INTERVAL=0`). (Changed while building.)
- Images GitHub hosts for a private repository's issues don't load in Weaver; the "Open on GitHub"
  link is the way to see them.
- Without a credential, a public repository's first sync is slow (GitHub allows 60 requests an
  hour) and its polls are 30 minutes apart.
- A repository renamed or transferred on GitHub is handled as metadata sync handles it today;
  issue sync adds nothing of its own. Updating the catalog URL keeps the copy, which is keyed by
  the catalog repository.
- A `@` reference's link points at the project it was made in. If the repository is later
  unassigned from that project, the link no longer opens.

## Calls I made (the owner may overrule)

- The Issues page is project-only; namespace and All-projects level is a follow-up.
- Issue sync is on after upgrading, as mirroring was, and `ISSUE_SYNC_INTERVAL=0` turns it off.
- The sync card's intervals are whole minutes from 1 to 1440 for both kinds of repository; the
  anonymous quota reserve, not a higher floor, protects a credential-less repository polled often.
- A saved sync setting wins over `ISSUE_SYNC_INTERVAL`, `0` included: the variable is only the default.
- The App's missing permission is explained when a sync fails, not checked beforehand.
- Credential-less sync keeps a reserve of the anonymous quota for metadata sync.
- Two repositories with one name are told apart by GitHub's full name.
- The whole history is copied (open and closed), in bounded pieces. There is no age cut-off.
- Unassigning a repository keeps its copy and links; only deleting it from the catalog removes them.
- An issue whose only linked items are cancelled counts as `No item`.
- The board follows the state filter, open by default.
- "Sync now" is open to any non-customer project member.
- `link_github_issue` and `unlink_github_issue` are added to MCP beside the read tools.
- Agents get issue titles and links in their prompt, never bodies; bodies come through
  `get_github_issue` with the third-party notice.
- The create form copies the issue body into the description, for the owner to edit.
- The board is a new component beside `WorkItemBoard`, not a generalisation of it.
- An item whose status is missing from its workflow counts as `To do` on the board.
- The item page's Issues tab shows no count in its name, as no other tab does.
- An issue link's activity entry shows the repository and number (`weaver#214`), not the title.
- On the board the Work filter is hidden and ignored; the state filter still applies.
- A new item can be created linked to at most 20 issues.

## Left to the builder

- Column types, indexes, and the SQL of the claim, due, wanted and `work` queries, provided they
  keep the guarantees above.
- How the issue client is cut inside `vcs/github`, and the exact request budgets.
- Whether the board's columns load through the list endpoint's `work` filter or a dedicated one.
- Component boundaries on the Issues page, and what it shares with `ItemsPageHeader`.
- Icons and the exact wording of strings.
