---
status: approved
item: ADEVT-1785
---

# Pull requests on GitHub, mirrored in Weaver (ADEVT-1785)

Full design: a project. It is Weaver's alone: loom changes nothing.

## Intent

Merge on a Weaver pull request lands the work only in the owner's local checkout, through loom's
`land`, and needs the session alive. The owner then pushes `main` by hand. The owner is tired of
running that landing machinery in Weaver, and wants a merge in Weaver to be a merge on GitHub,
with GitHub holding a pull request for it.

So a Weaver pull request gets a GitHub pull request behind it. Weaver pushes the branch, opens
the GitHub pull request, keeps its head up to date and mirrors its state. Merge in Weaver merges
it on GitHub at the reviewed commit. Agents keep using only Weaver's routes and tools, and never
need a GitHub credential or `gh`.

## Decisions (Aidan, 2026-12-18, agent chat)

1. **Why.** "I'm tired of managing the PR system in weaver and just want merged PR's to go
   straight to origin." A merge in Weaver must be on GitHub at once, and GitHub must be informed
   (it holds the pull request).
2. **Loom's merge agent stays as the conflict resolver.** It no longer lands anything.
3. **The GitHub pull request exists from open** (approach A below), not only from Merge.
4. **Project members may merge**: a signed-in project owner, admin or member. No API key may,
   so an agent cannot merge its own pull request. The owner chose this over "only a namespace
   owner or admin", knowing that a user's key can call Merge today and that this breaks a script
   which does.

Everything else in this document is my call unless it says otherwise. The calls are listed at
the end for the owner to check.

## Goals

- Opening a pull request in Weaver, from the page or by an agent, puts its branch on GitHub and
  creates a GitHub pull request. Weaver shows GitHub's number and link.
- Commits that reach Weaver's copy of the branch afterwards reach the GitHub pull request without
  anyone pressing Send.
- Merge in Weaver merges the GitHub pull request at the reviewed head, as a merge commit titled
  `[KEY-N] Merge branch '<branch>'`. A moved head is refused. When GitHub cannot merge, Weaver
  shows GitHub's reason.
- Merge needs no live session and never calls loom.
- A pull request merged or closed on GitHub shows that way in Weaver within one sync interval,
  and its linked items move to their merged status either way.
- After a merge, Weaver's base branch follows GitHub's on the next sync, and `loom.merges`
  records the session as merged.

## Non-goals

- Comments, reviews and approvals on GitHub. Weaver's comments stay in Weaver; the page links to
  the GitHub pull request.
- Copying GitHub pull requests that Weaver did not open. The one exception is adoption (section
  5): an open GitHub pull request already there for the same head and base.
- Reading back a title or description edited on GitHub.
- Squash, rebase, GitHub's merge queue and the asynchronous merge route.
- Deleting a branch on GitHub. A repository that deletes merged branches itself is honoured by
  the next sync's follow step.
- Repositories that are not GitHub's. Their pull requests still open and are reviewed in Weaver,
  and Merge is refused.
- Resolving conflicts. A session, or later loom's merge agent (ADEVT-1166), merges the base into
  the branch; that is a new commit on the pull request.
- The Agents workspace's Land action. It still calls loom's `land` and is left alone.
- A GitHub identity per Weaver user. GitHub shows the repository token's owner or the GitHub App
  as the one who opened and merged; commits keep their authors.

## Anti-goals

Each of these makes the project a failure even if the flow works.

- A branch that is not an open pull request's head reaches GitHub without an owner or admin
  pressing Send. The base branch is never pushed by this path.
- A push forces, deletes or sends a tag.
- GitHub merges a commit other than the one the person reviewed.
- Weaver records a merge whose commits are not on GitHub's base, or a merge that did happen
  stays open in Weaver past a sync interval.
- Linked items are moved twice for one merge, or the worker runs a transition's agentic actions.
- The GitHub client gains a write beyond the ones this design lists.
- A credential reaches a log, a stored error or a response. Text from GitHub is drawn as Markdown
  or HTML.
- An agent needs `gh` or a GitHub credential for any pull request action.
- An API key merges a pull request, or a route lets a key become its user's session.

## Constraints (what exists at `4d8d44c`)

- **Three rules encode the opposite promise**, and all three change here, as narrowly as the new
  promise allows:
  - `api/internal/vcs/github` sends only `GET` (`api/CLAUDE.md`; `TestIssueClient_OnlySendsGET`,
    `TestActionsClient_OnlySendsGET`).
  - Weaver writes to an upstream only when a namespace owner or admin presses Send to GitHub
    (`api/internal/workers/CLAUDE.md`, the Send design's first anti-goal).
  - An API key cannot send (`send_requires_sign_in`).
- **A loom workspace's origin is Weaver's copy or GitHub.** With GitHub as origin, loom's push on
  commit already puts the session's branch there, and the mirror's fetch brings it into Weaver.
  With the copy as origin, the branch is only in Weaver until something sends it. Both must work.
- **The push path exists and is narrow.** `Mirror.Send` (`api/internal/vcs/gitmirror/send.go`)
  pushes one commit to one branch as a fast-forward or a new branch, from the worker's
  `repository.sends` task, which claims `repository_sends` rows under a lease.
  `RepoSendService.compute` decides a branch's relation (`new`, `ahead`, `same`, `behind`,
  `diverged`) and every block.
- **Only the worker holds repository credentials today.** `workers.RepoCredentials` (the
  repository's token, else the namespace's GitHub App installation) is built in
  `api/cmd/worker/main.go`. The server calls GitHub only as the App, for the installation list.
- **Merge moves items in the request**, as the merging user, with `RunTransitionActions` set
  (`PullRequestService.moveMergedItems`). `api/CLAUDE.md` allows that flag only on a path a person
  drives in the browser. No worker path moves an item today, and the worker builds a
  `WorkItemService` only inside its loom block, for comments.
- **`loom.merges` finds a merge by its subject**: the oldest merge commit on the mirror's default
  branch whose subject contains `Merge branch '<branch>'`. GitHub's default subject is
  `Merge pull request #N from …`.
- **The follow step moves Weaver's branch to GitHub's when it is an ancestor**, so Weaver's base
  follows a GitHub merge with no new code, but only if Weaver's base holds nothing GitHub lacks.
- **GitHub's REST API** (checked 2026-12-18 through Context7, `docs.github.com/en/rest/pulls/pulls`):
  - `POST /repos/{owner}/{repo}/pulls` takes `title`, `head`, `base`, `body`.
  - `PUT …/pulls/{n}/merge` takes `sha`, `merge_method`, `commit_title`, `commit_message`, and
    answers 200 `{sha, merged, message}`, 405 when the merge cannot be performed, 409 when `sha`
    is not the head, and 403, 404 and 422.
  - `GET …/pulls` has no `since`; it sorts by `updated` and takes `head` and `base` filters.
  - A response to a token that lacks a permission carries `X-Accepted-GitHub-Permissions`.
  - Permissions (GitHub's "Permissions required for fine-grained personal access tokens" page,
    read 2026-12-18): create and `PATCH` need Pull requests: write; the list needs Pull requests:
    read; reading one needs Pull requests: read and Contents: read; merge needs Contents: write,
    which Send already requires.
- **The E2E GitHub stub** (`test/e2e/stubs/github/server.mjs`) accepts pushes to `send-*`
  repositories and serves no `/pulls` route.
- **Text from GitHub is a stranger's** (`docs/claude/text-from-github.md`): plain text only.
- The next migration is `000127`.

## Approaches

**A. The GitHub pull request exists from open (chosen).** Open pushes the branch and creates the
GitHub pull request; new commits follow; a worker task mirrors GitHub's state; Merge calls
GitHub's merge. GitHub runs CI on the pull request before the merge, and Weaver's CI page already
copies those runs. A conflict shows before the press, which the merge agent needs. A merge or
close done on GitHub shows in Weaver. The cost: agents and members now cause pushes to GitHub,
and the build is larger (the automatic push and the mirror task).

**B. The GitHub pull request only at Merge.** Nothing reaches GitHub until the press; Weaver then
pushes, creates and merges at once. About half the work and Send's rule stays whole. But no CI
runs on the pull request before the merge, conflicts appear only at the press, and a repository
whose base requires checks refuses every merge, since none has run.

**C. Loom's land queue pushes the base** (ADEVT-1146 as designed). Dropped: its routes
(ADEVT-1165) are not built, and GitHub would hold no pull request.

The owner picked A. It is B's machinery (push, create, merge) with two more triggers, at open and
at each new head, plus the mirror task, so the plan can build the merge path first.

## Design

### 1. What is stored

Migration `000127_pull_request_github`:

- `pull_requests` gains, all nullable unless said:
  - `github_number INTEGER`, `github_url TEXT`: set once, when the GitHub pull request is created
    or adopted. A partial unique index on `(source_repository_id, github_number)` where the number
    is set.
  - `github_head TEXT`: the GitHub pull request's head commit as last read.
  - `github_mergeable BOOLEAN`, `github_mergeable_state TEXT`: GitHub's `mergeable` and
    `mergeable_state` as last read; null while GitHub has not computed them.
  - `github_checked_base TEXT`: GitHub's base tip (`refs/upstream/heads/<base>`) when the two
    above were read, so a moved base makes them stale.
  - `github_updated_at TIMESTAMPTZ`: GitHub's `updated_at` of the state last applied.
  - `github_synced_at TIMESTAMPTZ`: the last successful read.
  - `github_error_key TEXT`, `github_error_detail TEXT NOT NULL DEFAULT ''`: why the last step
    toward GitHub failed; cleared by the next success. `github_error_head TEXT`: the stored head
    when it failed, so "the head moved since" is a comparison of two columns.
  - `github_attempts INTEGER NOT NULL DEFAULT 0`, `github_next_attempt_at TIMESTAMPTZ`: the
    back-off of a failed step.
- `github_pull_syncs`: one row per repository, shaped as `github_ci_syncs` is (status, error
  key, the list's ETag, attempt, sync and request times, a lease token and its end).
- `repository_sends` gains `pull_request_id UUID NULL` (`ON DELETE SET NULL`): set on a send the
  pull request path requested, null on a press.

`landed_commit` now holds GitHub's merge commit for a merge made through GitHub. Rows merged
before this change keep the reviewed head there, and have no `github_number`: that is the test
for "merged the old way" wherever the two differ (section 10).

`SetMerged` today writes only `WHERE state = 'open'` and stamps `merged_at = now()`. It widens to
take a closed row too (clearing `closed_at` and `closed_by`), since GitHub can merge a pull
request Weaver holds closed, and it takes the merge time, so a merge read from GitHub keeps
GitHub's `merged_at`.

New timeline events: `github_opened` (metadata `number`, `adopted`). `merged`, `closed` and
`reopened` gain metadata `via`: `weaver` or `github`. An event the worker records has no actor.

### 2. The GitHub client

A new `github.PullsClient` in `api/internal/vcs/github`, beside the issue and actions clients. It
is the only client that writes, and it can send exactly:

| Call | Request |
|---|---|
| list by head, and the change feed | `GET /repos/{o}/{r}/pulls` |
| read one | `GET /repos/{o}/{r}/pulls/{n}` |
| create | `POST /repos/{o}/{r}/pulls` |
| close, reopen, retitle | `PATCH /repos/{o}/{r}/pulls/{n}` |
| merge | `PUT /repos/{o}/{r}/pulls/{n}/merge` |

`getter` stays `GET`-only; the writes get their own request path in the new client. A test
records method and path of every request the client can make and compares them with this table
(`TestPullsClient_SendsOnlyListedRequests`). Every call needs a token: the client refuses an
empty one before sending, so this path never spends the anonymous quota and needs no `AnonGate`.

Errors map as the existing clients' do (`vcs.ErrNotFound`, `ErrAuth`, `ErrRateLimited`), plus:
a 403 that is not a rate limit is `ErrPullsForbidden` carrying the
`X-Accepted-GitHub-Permissions` value; a 405 and a 422 carry GitHub's `message`; a 409 on merge
is `ErrPullHeadMoved`. Messages are bounded (500 characters) and scrubbed of the token.

### 3. Credentials in both binaries

The worker pushes, creates and reads. The API merges, closes, reopens and retitles, because those
answer a person's press in the same request and Merge must move items in the request (section 6).
So the server also builds a `RepoCredentials`: it already has the encryptor and the installation
repository, and its GitHub App client moves out of the `if ghAppCfg != nil` block. The service
package declares the interface it consumes (`PullRequestGitHub`: read, merge, patch, each taking
the repository); an adapter resolves the credential and calls `PullsClient`.

### 4. Getting the branch to GitHub

The pull request path may request a send of **its own head branch only**, through a new
`RepoSendService` entry point used by no handler. It skips the caller checks (sign-in, owner or
admin) and keeps every other refusal of `compute`: provider, a synced copy in the fork layout, a
credential, one active send per branch, a relation of `ahead` or `new`. The row carries
`pull_request_id` and the pull request's author as `requested_by`. The existing
`repository.sends` task pushes it unchanged, through the same push-only runner.

The Send press keeps its rule: any other branch, the base included, moves only when a signed-in
owner or admin presses Send.

### 5. The worker task `repository.pulls`

Built as `repository.ci` is: a claim per repository in `github_pull_syncs` under a lease, a small
pool, a token reserve so it stops before the credential's quota runs low, and results written only
while the lease holds. A repository is due when it has an open pull request, or one with a
GitHub number that closed within the last 30 days (so a reopen on GitHub is seen, and a
repository whose pull requests are all long closed stops being polled), and its interval has
passed or a sync was requested. Open, a new stored head
(`pull_requests.heads`), a finished send that carries a `pull_request_id`, and Merge request one,
so the common steps do not wait a whole interval. Config: `PULL_SYNC_INTERVAL` (default 1 m; 0
turns the task off), `PULL_SYNC_POLL_INTERVAL`, `PULL_SYNC_TIMEOUT`, `PULL_SYNC_CONCURRENCY`. No
admin setting.

Per claimed repository, for a GitHub repository with a credential:

**Open step**, for each open pull request with a stored head and no GitHub number, at most a few
creates per sync (GitHub answers a burst of creates with a secondary rate limit, and the deploy
meets every open pull request at once):

0. If the head is already on GitHub's base (an ancestor of `refs/upstream/heads/<base>`), the
   work landed some other way: record the pull request merged, as section 8 does, with the head
   as `landed_commit`. GitHub does the same to its own pull requests, and would refuse to create
   one here ("No commits between"). A create that still meets that refusal stores
   `pull_request_nothing_to_merge`.
1. Read the head branch's relation. `new` or `ahead`: request a send (section 4) unless one is
   active, and wait for the next run. `behind`: wait; the next sync moves Weaver's branch.
   `diverged`: store `send_diverged`. `same`: go on.
2. The base branch must exist on GitHub (`refs/upstream/heads/<base>`), else store
   `pull_request_base_not_on_github`.
3. Find or create. `GET /pulls?head=<owner>:<branch>&base=<base>&state=open`: a row there is
   adopted. Otherwise `POST /pulls` with the pull request's title and description as `title` and
   `body`, nothing added. A 422 saying one exists is answered by listing again. Store the number
   and URL, record `github_opened` and a server log entry.

   The list before the create makes the step safe to run again after a crash between GitHub's
   answer and the store.

**Update step**, for each open pull request with a GitHub number whose head branch is `ahead` of
GitHub's: request a send.

**A failed step** stores its key and detail on the pull request. A failure that time may cure
(a timeout, a rate limit, an unknown failure) is tried again with a back-off that ends at one
hour. A failure a person must cure (no write access, a protected branch, a refused push, a
missing permission, no credential, a diverged branch) waits until the head moves
(`github_error_head`) or someone
presses **Try again** on the page (`POST …/{repoId}/{number}/github/retry`, for writers), which
clears the error and requests a sync. A failed send of the branch at the same commit is read as
that failure, so a refused push is not pushed again every run.

**Mirror step.** One `GET /pulls?state=all&sort=updated&direction=desc&per_page=100`, page 1
only, with the stored ETag. Each row whose number a Weaver pull request holds and whose
`updated_at` is newer than `github_updated_at` is applied:

- merged on GitHub and not merged in Weaver: record the merge (section 8);
- closed on GitHub and open in Weaver: close it, `via: github`, no actor;
- open on GitHub and closed in Weaver: reopen it, unless the session or the branch has another
  open pull request, when it stays closed with `pull_request_reopen_blocked` stored;
- always: `github_head`, `github_updated_at`, `github_synced_at`.

Then one `GET /pulls/{n}` for each open pull request whose mergeability is stale: its
`github_head` changed, GitHub's base tip is not `github_checked_base`, or `github_mergeable` is
null. These reads are capped per sync and taken least recently read first. A null answer (GitHub
is still computing) is read again on a later run and is not backlog.

A repository without a credential, or that is not GitHub's, is not claimed. Its pull requests
carry `send_no_credential` or `send_provider_unsupported` as the reason they are not on GitHub,
set when the pull request opens and re-checked by Try again.

### 6. Merge

`POST …/{repoId}/{number}/merge` keeps its body `{"head"}`.

**Who may merge** (decision 4): a signed-in project owner, admin or member, or a system admin,
as the route's write rule is today. An API key of any kind (`AuthInfo.KeyType` not empty) is
refused first, with 403 `pull_request_merge_requires_sign_in`, as Send refuses one. This is a
breaking change for a caller that merges with a user's `wvk_` key, which works today; the
release notes say so. It holds for the reason Send's rule does: no route turns a key into its
user's session token (`docs/claude/changing-the-hosted-copy.md`).

Checks, in order, after the caller's:

1. already merged: 200, unchanged;
2. closed: 409 `pull_request_closed`;
3. no stored head: 409 `pull_request_not_in_mirror`;
4. `head` is not the stored head: 409 `pull_request_head_moved`;
5. no GitHub number: 409 `pull_request_not_on_github`, with the stored reason;
6. Weaver's base branch is `ahead` of or `diverged` from GitHub's: 409 `pull_request_base_ahead`.
   Weaver's base then could not follow the merge. The page offers Send for the base.

Then GitHub, in the request:

1. `GET /pulls/{n}`. Already merged there: record it (below) and answer merged, which makes a
   repeat press after a lost answer safe; this is still the presser's request, so the items move
   as that user with their actions. Closed there: 409 `pull_request_closed`. Its head is
   not `head`: 409 `pull_request_head_moved` (GitHub has a newer commit, or the send has not
   arrived).
2. `PUT /pulls/{n}/merge` with `sha: head`, `merge_method: "merge"` and
   `commit_title: "[KEY-N] Merge branch '<head_branch>'"`, where `KEY-N` is the session item's
   display ID, else the first linked item's, else the title has no prefix. `commit_message` is
   left out, so GitHub adds the pull request's title as the body.

GitHub's answers:

| GitHub | Weaver |
|---|---|
| 200 | record the merge with GitHub's `sha` |
| 405, 422 | 409 `pull_request_not_mergeable`, GitHub's `message` as `detail` |
| 409 | 409 `pull_request_head_moved` |
| 403 (not a rate limit) | 409 `pull_request_github_forbidden`, the accepted permissions as `detail` |
| 401 | 409 `repo_auth_failed` |
| 404 | 409 `repo_not_found` |
| rate limit | 503 `repo_rate_limited` |
| a timeout, a network error, a 5xx | 503 `pull_request_merge_unconfirmed` |

Every refusal and the unconfirmed case request a `repository.pulls` sync, so the page's picture
of GitHub is fresh, and an unconfirmed merge that went through is recorded by the worker.

**Recording the merge** is today's, with the context detached from the request: `SetMerged`
stores GitHub's merge commit as `landed_commit` and records `merged` (`commit`, `head`, `base`,
`via: weaver`). Only the call whose `SetMerged` recorded it moves the items, as the merging user
with `RunTransitionActions`, as today. Then it requests a mirror sync, so Weaver's base follows.

`PullRequestService` loses its session and lander dependencies for Merge.
`AgentSessionService.LandSession` goes if nothing else calls it; `Land` (the Agents workspace)
stays. The answer keeps `land`, now always `null`, so no client breaks on a missing key, and
`item_moves`.

### 7. Close, reopen and edit in Weaver

For a pull request with a GitHub number, Close, Reopen and an edit of the title or description
first `PATCH` GitHub (`state`, `title`, `body`), then record in Weaver. A refusal from GitHub
fails the request with 409 `pull_request_github_refused` and its `message`, and changes nothing
in Weaver, so the two never disagree because of a Weaver action. An unknown outcome (a timeout, a
network error, a 5xx) is 503 `pull_request_github_unconfirmed`, also changing nothing; it
requests a sync, and the mirror step applies a close or reopen that did go through. One
exception: when GitHub answers 404 or 410 for the pull request, it is gone there, and Close
closes Weaver's alone. A revoked credential therefore blocks Close until it is fixed.

Without a GitHub number they act on Weaver alone; the later create carries the current title and
description, and a closed pull request is never created on GitHub.

Linking and unlinking items, and comments, stay in Weaver.

### 8. A merge or close made on GitHub

The worker records a merge it reads from GitHub with GitHub's `merge_commit_sha` and
`merged_at`, `via: github` and no actor, through the same `SetMerged`, and requests a mirror
sync. The run whose `SetMerged`
recorded it moves the linked items to their workflow's merged status **without**
`RunTransitionActions`, as a system actor, each with a `pull_request.item_move` server log entry
(trigger: worker). The item's Activity shows the move as the system's. A transition's agentic
actions therefore run only for a merge pressed in Weaver.

A squash or rebase done on GitHub is recorded the same way. `loom.merges` will not see it (its
accepted limit); the pull request still shows merged.

### 9. API shape

- Every pull request response gains `github`: `null` when the repository is not GitHub's or the
  mirror is off, else `{number, url, head, mergeable, mergeable_state, error, detail,
  synced_at}`. `number` and `url` are null until the GitHub pull request exists. `detail`
  (GitHub's words) is returned only to a caller who may write.
- `POST …/{repoId}/{number}/github/retry` (writers; 202).
- The agent's open answer (`POST /api/v1/user/agent-pull-request`) gains `github_url`, null
  until known.
- Merge no longer answers `pull_request_session_ended`, `agent_session_closing` or loom's
  errors. Its locale texts stay.
- New error keys: `pull_request_not_on_github`, `pull_request_base_ahead`,
  `pull_request_not_mergeable`, `pull_request_github_forbidden`, `pull_request_github_refused`,
  `pull_request_github_unconfirmed`, `pull_request_merge_unconfirmed`,
  `pull_request_base_not_on_github`, `pull_request_nothing_to_merge`,
  `pull_request_reopen_blocked` and `pull_request_merge_requires_sign_in`.

### 10. The page

The header gains a link, and one notice at most sits under it:

```
#12  Fix the retry loop                        [ open ]   GitHub #348 ↗      [ Merge ]

  ⟳ Sending this branch to GitHub…
  ✕ GitHub refused the branch: <reason>. <GitHub's words>            [ Try again ]
  ⚠ GitHub reports conflicts with main. A session must merge main into this branch.
  ⚠ GitHub will not merge this yet: required checks or reviews are missing.
  ⟳ GitHub has not received the latest commit yet.
```

- The link goes through `safeLinkHref`; every string from GitHub is a plain text child.
- Merge is disabled, with a tooltip, when the pull request is not in the mirror, not on GitHub,
  or GitHub's head is not the stored head. A conflict or a block shows its notice and leaves the
  button on: the copy may be stale, and GitHub's answer to the press is the truth.
- The merge dialog says the merge happens on GitHub, at which commit. Its "Close the agent
  session after merging" tick and the page's two-request sequence stay.
- The "needs a live session" block and its tooltip go. The Send notice for a merged pull request's
  base, and the compare's `landed_in_base`, stay only for rows merged the old way (no
  `github_number`), so a GitHub merge does not flash "send the base" before the next sync.
- The pull request lists show the GitHub number beside Weaver's.
- New texts in all nine locale files.

No mockup was shown: the page gains one link and one notice in its existing style.

### 11. MCP and the agent prompt

- `open_pull_request` answers `github_url` when it is known, and its description says Weaver
  sends the branch to GitHub and opens the GitHub pull request, so no `gh` and no credential are
  needed.
- The agent prompt (`api/internal/service/agent_prompt.tmpl`) gains one line saying the same,
  and that the agent must not run `gh pr create`.
- No tool merges, closes or retries.

### 12. Rules and docs

- `api/CLAUDE.md`: the `GET`-only rule becomes "only `PullsClient` writes, and only the requests
  its test lists", enforced by `TestPullsClient_SendsOnlyListedRequests` and the two existing
  tests.
- `api/internal/workers/CLAUDE.md`: an upstream write starts from a Send press or from an open
  pull request's own head branch; the push-only runner's rule is unchanged. `repository.pulls`
  joins the tasks that follow the CI sync's backlog and ETag rules.
- `docs/ARCHITECTURE.md`: Pull requests (tables, Merge, the task, the moves), Send to GitHub
  (who may cause a send), Hosted copies (the promise sentence), the worker task list.
- `docs/claude/changing-the-hosted-copy.md` and `docs/claude/text-from-github.md`: the new
  writer and the new place GitHub text is shown.
- `MANUAL_INSTALL.md` (Send to GitHub; section 8, GitHub App) and the Admin → Integrations note
  (`githubApp.syncPermissions`, nine locales): **Pull requests: Read and write**, and Contents:
  Read and write for merging. Each installation must accept the new permission.
- `RELEASE_NOTES.md`.
- Check each `CLAUDE.md`'s budget before adding; move context into a guide rather than raise one.

## Tests

At the entry point a client hits.

- **Client** (`api/internal/vcs/github`): the request table; each status mapping; the token never
  in an error; an empty token refused before any request.
- **Handlers** (`httptest`, a chi router): Merge's refusals in order, each GitHub answer of the
  table, a repeat press after an unconfirmed merge, a user's key and a system key refused before
  anything else and a member's session allowed; Close, Reopen
  and Update with GitHub refusing; `github/retry`; the response's `github` block and who sees
  `detail`.
- **Service**: the item moves of a Weaver merge unchanged; the worker's merge moves items once,
  without actions, and a lost `SetMerged` race moves nothing.
- **Worker**: the open step for each relation; adoption; a create repeated after a crash creates
  one pull request; the update step; the back-off and Try again; the mirror step's three state
  changes; stale mergeability re-read and capped; the ETag kept only for the single-page read.
- **Database** (`make test-db`, and `scripts/pg-scratch.sh` for each new query): the claim, the
  partial unique index, `SetMerged` from `closed`.
- **Send**: a pull request's send skips the caller checks and no other; a press still refuses a
  key and a non-admin.
- **E2E**: the GitHub stub gains the five requests on its `send-pulls-*` repositories, a real
  merge commit in its git copy, and hooks to merge, close and set mergeability "on GitHub".
  Specs: open creates the GitHub pull request and shows its link; a new commit reaches it; Merge
  merges there, moves the item and Weaver's base follows; a head GitHub lacks is refused; a
  conflict shows GitHub's reason; a merge and a close made on GitHub show in Weaver and move the
  item; GitHub text cannot run script. The specs that merge through the loom stub's `land` are
  rewritten.
- **Web** (Vitest): the notice and merge-block choices in `web/src/utils/pullRequests.ts`.

## Rollout

- One migration, additive.
- **On deploy, every open pull request of a GitHub repository with a credential gets its branch
  sent and a GitHub pull request**, from the same open step. The owner should expect those.
- A credential without Pull requests: write fails the open step with
  `pull_request_github_forbidden` and GitHub's accepted permissions; nothing else breaks. The
  release notes and `MANUAL_INSTALL.md` say to add the permission and accept it.
- The new env vars have defaults, so the vendored production compose needs no change.
- Loom needs no change. Its own `pr` block for a session (read from `gh pr list`) will now show
  the GitHub pull request Weaver created.

## What this does to other items

For the owner to act on; this session changes no other item.

- ADEVT-1141 ends with this item. ADEVT-1374 (Merge joins the land queue), ADEVT-1170 (the land
  queue in Weaver) and ADEVT-1165 (the queue's routes) lose their purpose.
- ADEVT-1166 (the merge agent resolves conflicts) stays, reshaped: its fix is a commit on the
  pull request's branch, pushed like any other. ADEVT-1142 then needs no separate fix review.
- ADEVT-1164 (loom's routine land queue, done) is no longer used by Weaver.
- ADEVT-1491 (the Admin note names only Issues) is done by section 12's edit of the same text.
- ADEVT-1126's "out of scope: Weaver merging or pushing code; GitHub pull requests" is reversed.

## Known gaps (accepted)

- Between a press and the worker's next run, an unconfirmed merge shows open. The worker's
  record of it runs no transition actions.
- A conflict caused by the base moving shows only after the next mirror sync and pull sync.
- More than 100 pull requests updated on GitHub within one interval: the older ones are read on
  a later run only if they change again.
- The owner's local checkout no longer advances on a merge; they pull.
- A pull request closed in Weaver before its GitHub pull request was created leaves its pushed
  branch on GitHub.
- A pull request closed in Weaver while the worker creates its GitHub pull request can leave that
  GitHub pull request open with no Weaver number: when the worker dies between GitHub's answer and
  the store, or when its close on GitHub fails. Nothing closes it later.
- A Close, Reopen or Merge made in Weaver can be credited to the system when a worker run reads
  GitHub's answer before Weaver's own write lands; for a merge, the items then move without the
  transition's actions. The state is right either way.
- GitHub answers 404 both for a pull request that is gone and for a token that lost access to a
  private repository, so a Close in that state closes the Weaver pull request only.
- With `PULL_SYNC_INTERVAL=0` the page still shows the GitHub notices, and a pull request with no
  GitHub number waits for ever.

## Left to the builder

- The split between `workers.PullSyncTask` and a service that applies GitHub's state, and
  whether `RepoCredentials` moves to a package both binaries import.
- The system actor's `AuthInfo` for the worker's item moves, and building a `WorkItemService`
  in the worker outside the loom block.
- The request budget and token reserve per sync, the cap on mergeability reads, the back-off
  steps, and which error keys count as "a person must cure".
- The exact texts, and where on the lists the GitHub number sits.
- How the stub builds its merge commit in a bare copy.
- Server log entry names for the worker's create, merge and close.

## My calls, for the owner to check

1. The synchronous `PUT …/merge`, not `merge-async`: the press gets GitHub's answer in the same
   request, and items move in the request as today.
2. Whoever may open a pull request, the session's agent key included, causes the push of that one
   branch. The Send press keeps its owner-or-admin rule for everything else.
3. Comments and reviews stay in Weaver only.
4. Weaver keeps its own numbers and stores GitHub's beside them.
5. Existing open pull requests get a GitHub one on deploy (Rollout).
6. Non-GitHub repositories: pull requests still open; Merge is refused. `land` leaves Merge.
7. Weaver deletes no branch on GitHub.
8. Close, reopen and title or description edits in Weaver are written to GitHub in the request;
   a close, reopen or merge on GitHub is read back; a title or description edited there is not.
9. The GitHub pull request's title and body are Weaver's title and description, nothing added.
   On a public repository they are public.
10. Merge is refused while Weaver's base holds commits GitHub lacks (`pull_request_base_ahead`).
11. A merge the worker reads from GitHub moves the linked items as the system and runs no
    transition actions.
12. A failed push or create that a person must cure waits for Try again or a new commit; others
    retry with a back-off.
13. The Agents workspace's Land action is left alone.
14. No admin switch for the pull request sync; `PULL_SYNC_INTERVAL=0` turns it off.
15. An open pull request with no GitHub pull request whose head is already on GitHub's base is
    recorded as merged, as GitHub does with its own.
16. Close, Reopen and edit change nothing in Weaver when GitHub refuses or does not answer. A
    revoked credential blocks Close until fixed; only a pull request gone from GitHub (404) is
    closed in Weaver alone.
17. A repository stops being polled 30 days after its last pull request with a GitHub number
    closed, so a reopen on GitHub later than that is not seen.

## Changes made while building

Where the build departs from the text above; the code is the truth, and `docs/ARCHITECTURE.md`
(Pull requests) describes it.

1. **Try again** clears the stored error, also requests a send of the pull request's own head
   branch (`RequestForPullRequest`; a keyed refusal is ignored), then requests a pull sync. A failed
   send at the same commit is read as that failure, so without the send a push refused for want of
   write access could never be pushed again until the head moved.
2. **Step 0 of the open step** (head already on GitHub's base: record merged) applies only when the
   pull request has a stored merge base, that is, the branch once held commits of its own. A branch
   that never left its base falls through to `pull_request_nothing_to_merge`.
3. **The update step** sends only when the branch is `ahead`. A branch GitHub lacks (`new`) is not
   pushed back, so a head branch GitHub deleted after a merge or close stays deleted.
4. **A GitHub pull request found for adoption whose number another Weaver pull request holds** is
   not adopted; `pull_request_github_refused` is stored.
5. **The worker files a `pull_request.github_mirror` server log entry** for each merge, close, reopen
   or blocked reopen it applies from GitHub, besides the `pull_request.item_move` entries.
6. **Merge:** a refusal of GitHub's merge (405 or 422, or 409) is followed by one more read, and a
   pull request found merged is recorded, so two presses at once both answer merged. The merge
   request and its record run detached from the browser's request. An answer without a merge commit
   is never recorded (503 `pull_request_merge_unconfirmed`). With mirroring or the GitHub client
   off, Merge answers 503 `mirror_unavailable`. A base branch that is `new` (GitHub has none) is
   refused with `pull_request_base_ahead`, as `ahead` and `diverged` are.
7. **Close:** GitHub's 404 or 410 closes Weaver's alone. After GitHub accepted a change and Weaver's
   own write failed, a pull sync is requested.
8. **The pulls client never follows a redirect on a write**: a 301 for a renamed repository would
   turn a `PATCH` into a `GET` that reads as success (`TestPullsClient_WritesNeverFollowARedirect`).
9. **A new GitHub head in the change feed clears the stored mergeability**, so a skipped single read
   cannot leave the old head's answer on the page.
10. **The worker's `WorkItemService` is built with `WithSLA` and `SetSLANotifications`**, because the
    sync moves item statuses and a status move calls the SLA repository without a nil check
    (`api/internal/workers/CLAUDE.md`).
11. **The worker's send service gets the GitHub App installations** when the App is configured, as the
    server's does, so App-only repositories can push.
12. **A merge GitHub reports without a merge commit** is not recorded by the mirror step either: the
    row is read again next run and the feed's old ETag is kept.
13. **Not built as written:** a repository that is not GitHub's is never claimed, so its pull
    requests store no `send_provider_unsupported` when they open (Merge's `pull_request_not_on_github`
    carries it as the `reason`); the page offers no Send button for a base that is `ahead`, the error
    text says to send it; `AgentSessionService.LandSession` stays, since the Agents workspace's Land
    calls it.
14. **A Close in Weaver during the worker's create holds:** the worker reads the pull request again
    just before the create and skips one no longer open; `SetGitHubOpened` stores a number only on
    an open pull request (`model.ErrPullRequestNotOpen` otherwise), and a GitHub pull request the
    run created for one closed meanwhile is closed on GitHub again, best effort.
15. **A credential a person must cure** (`repo_app_unavailable`, `repo_auth_failed`) is stored on
    the repository's open pull requests with no GitHub number, as `send_no_credential` is
    (`CredentialFailed`), so they no longer show "Sending" for ever.
16. **A Reopen in Weaver clears a stored `pull_request_reopen_blocked`**, which GitHub's state need
    not move to clear.
17. **An App credential failure on Merge, Close, Reopen or edit** (installation gone or suspended,
    App authentication refused) answers 409 `repo_app_unavailable`: nothing was sent, so it is not
    unconfirmed.
18. **`RequestForPullRequest` refuses a head branch that is the pull request's base or the
    repository's default branch** (`pull_request_already_on_base`), so this path never pushes a
    base.
