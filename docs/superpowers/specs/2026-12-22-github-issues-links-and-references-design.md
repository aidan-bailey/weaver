---
status: approved
items: ADEVT-581, ADEVT-582
epic: ADEVT-12
---

# GitHub issues: links, the board, search and `@` references

Batch 1 of the epic ADEVT-12. It builds stories 3 and 4 of
`docs/superpowers/specs/2026-12-09-github-issues-design.md` (the December design), which the owner
approved on 2026-12-09. This document is complete for these two items: where the two differ, this
one holds. What changed, and why, is in "Changes to the December design".

`docs/superpowers/plans/2026-12-10-github-issues-3-links-and-board.md` was written for ADEVT-581
before most of today's code. A new plan replaces it.

## Intent

The owner's colleagues work in GitHub's issue tracker, and Weaver already keeps a read-only copy of
those issues. Two things are missing. The owner can't see which issues they have picked up and how
far that work is, because nothing ties an item to an issue. And they can't mention an issue while
writing about work, the way they mention an item, without copying a GitHub link.

## Goals

**ADEVT-581, links and the board**

- An item links to any number of issues, and an issue to any number of items, from either side.
- The Issues list shows each issue's linked items and filters by how far that work is.
- A board groups issues by that work: `No item`, `To do`, `In progress`, `Done`.
- An item can be created already linked to issues (API only).

**ADEVT-582, search and references**

- Cmd/Ctrl+K finds an issue by a word of its text or by its number.
- `@` in an item's description or comment inserts a link to an issue's page in Weaver.

## Non-goals

- A "Create item" button on an issue or a board card (ADEVT-583).
- Any MCP tool, prompt or assistant tag that carries issue text (ADEVT-584, ADEVT-585).
- Dragging cards on the board. Its columns follow the linked items' statuses.
- An Issues page above project level (ADEVT-1405), and semantic search over issues.
- Matching part of a word. Issue search matches whole words, as Weaver's search does today.
- Writing anything to GitHub.

## Anti-goals (a failure even if everything else works)

- **Issue text reaches an agent or the assistant.** ADEVT-521, ADEVT-584 and ADEVT-585 exist to do
  that safely, and this batch must not do it by accident.
- Someone who can't read a repository's issues sees the title of one.
- Another project's items show on, or count toward, this project's issues.
- Weaver sends GitHub anything but the reads it sends today.

## Constraints

- Issue titles, labels and logins are written by strangers. They are drawn as plain text; bodies and
  comments only through `IssueMarkdown` (`docs/claude/text-from-github.md`).
- An installed `weaver-mcp` binary is older than the server it calls. The tool `find_items` sends its
  `query` to `GET /api/v1/search` and names no entity type, so it receives every type the API returns
  by default.
- The rules of `api/CLAUDE.md`, `api/internal/database/CLAUDE.md`, `web/CLAUDE.md` and
  `test/e2e/CLAUDE.md`. Every API change here is additive. Every string is in all nine locales.
- A foreign key to a user needs `ON DELETE SET NULL`, and one to a row a namespace delete reaches
  needs `ON DELETE CASCADE`.

## Approaches

**How issues enter search.** This is the one new choice.

| | Approach | Trade-off |
|---|---|---|
| **Picked** | **Issues come back only when the request names the type `github_issue`.** The web app names it; nothing else does. | Agents never receive an issue title, whatever `weaver-mcp` they run. The web app has to list the types it wants. |
| Rejected | **Issues are part of the default, as other types are, and the MCP tool filters them out.** | A binary installed before the change keeps asking for everything, and prints strangers' titles with no notice. |
| Rejected | **A separate endpoint for issue search.** | The same safety, but the palette and the `@` dialog would send two requests and merge them. |

**Settled in December and unchanged:** a link table read by both sides; `work` computed in SQL on
read, never stored; a board built beside the item board, not as a version of it; a reference that is
only text and makes no link.

## Design

### 1. The link

A table `work_item_github_issues`: `work_item_id` and `github_issue_id` (together the primary key,
both `ON DELETE CASCADE`), `created_by` (nullable, `ON DELETE SET NULL`), `created_at`, and an index on
`github_issue_id`.

- **Linking needs the repository assigned to the item's project.** Otherwise 400
  `issue_repo_not_in_project`. An unknown issue is 404. Linking twice is not an error.
- **A link outlives the assignment.** When the repository leaves the project (unassigned, or the
  project moved to another namespace), the link stays on the item and can be removed.
- **Such a link shows no issue text.** The project no longer has access to that repository's issues,
  so the item shows `weaver#214` and "not assigned to this project", and nothing else about the issue.
- **Activity.** `github_issue_linked` and `github_issue_unlinked` on the item, internal visibility,
  naming the repository and the number. Never the title: an agent reads history with no notice.

### 2. Who may do what

| Caller | Read links, `work` and the board | Link and unlink |
|---|---|---|
| System admin; project owner, admin, member | yes | yes |
| Project viewer | yes | 403 |
| Customer, non-member, system API key | 404 | 404 |

This is the rule the issue endpoints already apply, with the write roles of repository links.
`requireMembership` is not enough for it: it lets customers and system keys through.

### 3. API

Under `/api/v1/{namespace}/projects/{projectKey}`:

- **`GET /items/{itemNumber}/issues`** lists the item's links, by repository name then number. Each
  has the issue's `id`, `repository` (`id`, `name`, `full_name`), `number`, `title`, `state`,
  `state_reason`, `labels`, `html_url`, `updated_at` (GitHub's), `assigned`, `linked_by` and
  `linked_at`. When `assigned` is false, `title`, `state`, `state_reason`, `html_url` and `updated_at`
  are null and `labels` is empty.
- **`POST /items/{itemNumber}/issues`** with `{repository_id, number}` answers the link: 201 when it is
  new, 200 when it existed.
- **`DELETE /items/{itemNumber}/issues/{repoId}/{number}`** answers 204, or 404 when there is no such
  link. It works for a repository that is no longer assigned.
- **`POST /items`** takes an optional `github_issues: [{repository_id, number}]`, at most 20 after
  duplicates collapse (`issue_links_too_many`). They are checked before the insert, so a bad one
  creates no item: 400 `issue_repo_not_in_project`, or 400 `issue_not_found` for an unknown issue. A
  system API key that sends them gets 403. They are linked right after the insert, as `repository_ids`
  are; a failure there is logged and the item stands.
- **`GET /issues`** and **`GET /issues/{repoId}/{number}`** gain `work` and `items` on every issue.
  `items` holds this project's linked items by item number, cancelled ones included, deleted ones
  not: `display_id`, `item_number`, `title`, `status`, `status_category`. It is `[]` when empty.
- **`GET /issues`** and **`GET /issues/summary`** take `work` (`none`, `todo`, `in_progress`, `done`;
  anything else is 400 `issue_work_invalid`).
- **`GET /issues/summary`** gains `work_counts`, one total per value. Each set of totals ignores its
  own filter only: `counts` ignores `state`, `work_counts` ignores `work`.

**`work`** is how far this project's linked items are. Deleted and cancelled items don't count.

| The items that count | `work` |
|---|---|
| none | `none` |
| any in category `todo` | `todo` |
| else any in `in_progress` | `in_progress` |
| else | `done` |

It reads status categories, never names. An item whose status is missing from its workflow counts as
`todo`. One SQL expression decides it for the row, the filter and the totals, so the three can't
disagree.

### 4. Search

`GET /api/v1/search` gains the entity type **`github_issue`**, in the `fts` section only.

- **It is returned only when `entity_type` names it.** A request with no `entity_type` gets what it
  gets today. A test pins that, with a comment saying why.
- **Which issues:** those of GitHub repositories assigned to a project the caller belongs to with any
  role but customer, narrowed by `project` and `namespace` as other types are.
- **What matches:** the text of the title and body, or the number. `214` and `#214` match that number
  in every repository in reach; `weaver#214` and `acme/weaver#214` only in repositories of that name or
  full name, without case. Number matches come first, then the best text matches, then the newest.
- **One row per issue,** also when several projects use the repository. It is given one project: the
  one in `project`, else the first the caller can see, by key and then namespace.
- **The result** has the title as its `snippet`, the issue's state as `status`, `project_key`,
  `namespace_slug`, `url` and `resource_path` like other types, and four new fields: `repository_id`,
  `repository_name`, `repository_full_name` and `issue_number`. The new fields are absent on other
  types.

The MCP server is not changed. Its `kinds` list doesn't have the new type, so it refuses it.

### 5. The item page

**An Issues tab** after Repositories, built like the Repositories tab:

```
Comments  Activity  Time  Relations  Repositories  Issues  Pull requests  …
  [ Link an issue: search by number or title          ]
  Open    weaver#214  Login returns 500 on expired token   bug    2h ago   🗑
  Closed  weaver#77   Dark mode toggle                            3d ago   🗑
          loom#9      not assigned to this project                         🗑
```

- The picker searches the project's issues, open and closed, and links the one picked at once. Issues
  already linked are left out.
- The reference and title open the issue's page in Weaver. A link that is not assigned is plain text.
- A viewer sees the list without the picker or the buttons. A project with no GitHub repository says
  so in place of the picker, and still lists links the item has.
- The tab row is already wider than its space at 1280px, and scrolls with no visible scrollbar. The
  new tab must not push more of today's tabs out of view at that width; tighter gaps are enough.

**Activity** shows "linked GitHub issue weaver#214", with the reference as a link to the issue's page.

### 6. The Issues page

**List.** A Work items column shows up to three display IDs, each a link, then `+2`. Below 1536px it
takes the place of the Comments column, so the title keeps its width. A Work filter sits beside the
Assignee filter: Any work, No item, To do, In progress, Done.

**Board.** A List/Board switch in the title row, kept in the address as `view=board`:

```
No item 7          To do 2            In progress 1      Done 3
┌───────────────┐  ┌───────────────┐  ┌───────────────┐  ┌───────────────┐
│ api#214       │  │ api#198       │  │ web#77        │  │ api#150       │
│ Login 500     │  │ Slow export   │  │ Dark mode     │  │ Wrong totals  │
│ bug           │  │ → ADEVT-31    │  │ → ADEVT-40    │  │ → ADEVT-12    │
└───────────────┘  └───────────────┘  └───────────────┘  └───────────────┘
```

- Each column pages on its own with "Load more", and its heading shows the full count.
- The other filters and the search apply. The Work filter is hidden there, since the columns are it.
- It follows the state filter, open by default, so an open issue in `Done` is one whose work is
  finished but which is still open on GitHub. A card marks a closed issue.
- One column failing to load shows its error and leaves the others alone.
- Its cards refetch every minute, as the counts already do, so the two agree.
- It fills the window as the item board does, and the page doesn't scroll.
- "Back to issues" on an issue's page returns to the board, with its filters.

### 7. The issue page

A **Work items** section between the body and the comments: each linked item's display ID, title and
status, with a button to unlink it, and a picker over this project's items. A viewer sees the list
only.

### 8. `@` and Cmd/Ctrl+K

Both send one shared list of types: every type the search returns today, plus `github_issue`. Each gains
a "GitHub issues" group and otherwise shows the groups it shows today, so teams stay in the palette
only. A row shows the reference, the title and the state.

- **Cmd/Ctrl+K** opens the issue's page, in the result's own namespace.
- **`@`** inserts `[weaver#214](<the issue's page in Weaver>)` and nothing else. The title is not
  inserted, so no stranger's text enters a description. No link between item and issue is made.
- **The inserted link stays in the project being written in** when that project uses the repository,
  so everyone who can read the item can follow it. Otherwise it goes to the project the result names.
- **A project's description has the same dialog** and gets issues the same way.

**Names.** An issue is `<repository>#<number>`, and `acme/weaver#214` when two repositories in view
share a name. In view means the project's repositories on project pages, and the repositories among
the results in the palette. The `@` dialog uses both.

## Tests

Each at the entry point a client uses, and each absence test after the request it depends on.

- **Database (`make test-db`):** every row of the `work` table, on the row, the filter and the totals;
  two projects sharing a repository; links after unassigning; deleting a user, an issue, an item and a
  namespace that hold links; search scope and number matching, with two repositories of one name.
- **Handlers:** the table in section 2, on every new route; link, relink, unlink; the nulls of an
  unassigned link; create with good and bad `github_issues`; an event that carries no issue text;
  search with no `entity_type` returning no issue.
- **MCP:** `find_items` refuses `kinds: ["github_issue"]` before any request.
- **Vitest:** the address parameters, the mention link and its choice of project, the shared type list.
- **E2E:** link and unlink from both sides, with the activity entries; an unassigned repository; a
  viewer; the Work filter; a card moving through the columns as its item moves; a long column; the
  board fitting the window; `@` in a description and in a comment, following the link; the palette by
  word and by number. A hostile issue title is drawn as text in the tab, on a card and in both
  searches.

Queries for the list, the totals and search are checked with `EXPLAIN ANALYZE` on about 10,000 issues
and 500 links. The totals are read every few seconds during a sync, so they must stay well under
100 ms there.

## Docs

`docs/ARCHITECTURE.md` (GitHub issues, and Search), `docs/claude/text-from-github.md` (the new places
that draw issue text), `RELEASE_NOTES.md`, and a note at the top of the December design pointing here.

## Changes to the December design

1. **Search returns issues only when asked for them by type.** It said the type joins the search,
   which would have put titles in front of agents through `find_items`.
2. **A link whose repository left the project shows no title or state.** It showed the full row, which
   would keep showing a private repository's titles to a project that had lost access.
3. **An `@` link prefers the project being written in.** It took the first visible project by key, so a
   reference could open a project the item's readers can't see.
4. **`created_by` can be null and has an `ON DELETE` action,** as the database rules now require.
5. **System API keys can't read or change links,** as they can't read issues.
6. **The Work items column replaces Comments on narrower screens,** and the tab row tightens for the
   new tab.

## Calls I made (the owner may overrule)

Besides the six changes above:

- Issues stay on their own tab on the item page. Joining them to Repositories would save a tab but hide
  what the page is for.
- Every member may unlink a link someone else made, as with repositories.
- Linking an issue doesn't also link its repository to the item.
- `github_issues` on create ships now, though only the API uses it until ADEVT-583.
- The board's cards poll every minute, which the list doesn't do today.

## Left to the builder

- The SQL, the indexes beyond the one named, and where the shared `work` expression lives.
- Component boundaries, and what the pickers share with `WorkItemPicker` and the pull request page's
  item picker.
- How the inserted link's text escapes a repository name that holds a bracket.
- Icons, exact strings and column widths.

## Known limits

- Someone reading the board sees a change made elsewhere within about a minute. The list, as today,
  refetches when the window gets focus or a sync finishes.
- A `@` reference stops opening if the repository later leaves that project.
- ADEVT-1610, built in parallel, adds a test that fails on any API route nobody classified. This batch
  adds three routes. Whichever merges second classifies them.
