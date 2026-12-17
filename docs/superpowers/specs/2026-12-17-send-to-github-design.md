---
status: approved
item: ADEVT-1406
---

# Send to GitHub (ADEVT-1406, project 3)

The third of four projects (see Order in
[the hosting design](2026-12-15-hosted-repository-copy-design.md)). Full design: a project. It is
Weaver's alone: loom changes nothing.

## Intent

Weaver hosts a copy of each repository so that GitHub sees none of the agents' activity: no
session branches, no push after every commit. Since project 2, loom's workspaces push to that
copy. Work now piles up in Weaver with no way out: Weaver has never written to an upstream, and
the only path to GitHub is the owner's own `git push` from a checkout that still has GitHub's
URL.

This project adds the way out. A namespace owner or admin looks at a branch in Weaver, sees what
GitHub lacks, and presses **Send to GitHub**. That one branch goes, at the commit they confirmed.
Nothing else ever does.

## Decisions (Aidan, 2026-12-17, agent chat)

1. **Send lands on the connected repository itself.** No fork target, and Weaver opens no pull
   request on GitHub.
2. **The press is on the repository's code page, beside the branch switcher, and on a merged
   pull request's page**, where it sends the base branch.
3. **The worker pushes from Weaver's copy** (approach A below).

## Goals

- An owner or admin can send any branch of a GitHub repository's copy to GitHub: a fast-forward
  of GitHub's branch, or a new branch when GitHub has none of that name.
- Before confirming they see what will go: the commits, and where GitHub's branch stands.
- They see the outcome: sent, or why not, in words they can act on.
- Weaver keeps a record of every send: who, which branch, which commit, when, and how it ended.
- After a send, Weaver's picture of GitHub is right at once, without waiting for a sync.

## Non-goals

- Sending to a fork or any second repository. Opening a pull request on GitHub.
- Forcing, or resolving a diverged branch in Weaver. A session merges GitHub's branch in first
  (it can fetch it from the copy as `refs/upstream/heads/<branch>`).
- Tags, and deleting a branch on GitHub.
- Upstreams that are not GitHub. They can hold no token today.
- Sending by itself: after a merge, on a schedule, or from an agent. No MCP tool.
- Ahead and diverged shown on lists, and refusing to unlink or delete a repository with unsent
  work (project 4). This project computes the state of one branch on demand; project 4 shows it
  everywhere.
- A page listing past sends. The rows are kept; only a branch's latest is shown.
- A GitHub identity per Weaver user. A push shows on GitHub as the repository token's owner or
  the GitHub App; commits keep their authors.
- Loom pushing the base branch to Weaver after a merge. Today a merged pull request moves `main`
  only in the owner's local checkout, and Send has nothing to send until they `git push` it to
  Weaver. That is loom's to close; it is noted here, not built.

## Anti-goals

Each of these makes the project a failure even if Send works.

- Anything reaches GitHub without an owner or admin pressing Send in a signed-in browser
  session: an agent's API key, a script, a retry of something nobody confirmed. (As built, a key
  cannot send and cannot turn itself into its own user's session, but a system admin's
  read-write key can still create or reset an account through the admin API and sign in as it;
  see "My calls", 1.)
- A send overwrites or removes anything on GitHub: a force, a non-fast-forward, a deletion, a
  tag.
- A send carries a commit other than the one confirmed.
- A credential reaches the server log, a stored error, git's argv or a config file on disk.
- The fetch runner learns to push, or the copy's unusable push URL is removed, so that some
  other code path can now write to GitHub.
- A push connects to a host that was not checked, so a repository URL that resolves to an
  internal address becomes a way to write there.

## Constraints

- **The promise changes, and must stay as narrow as the new one.** Until now: "Weaver never
  writes to an upstream", pinned by `TestRunner_AllowsListedSubcommands` (the fetcher's eleven
  subcommands) and by each copy's `no-push://` push URL. From now on: *Weaver writes to an
  upstream only when a namespace owner or admin presses Send to GitHub: one branch, the commit
  they confirmed, as a fast-forward or a new branch, never a force, a deletion or a tag.*
- **No stored credential is known to be able to write.** A repository's token has no scope
  check. The GitHub App's documented permissions are read-only, installations store no accepted
  permissions, and the installation token is asked for without narrowing. Weaver learns that a
  credential can't write only from GitHub's refusal.
- **Only the worker has the sync's safety code:** the credential resolver
  (`workers.RepoCredentials`), the host check with its address pin (`gitmirror.checkHost`), and a
  pool for long git work. The API has a 120-second request limit and 512 MB.
- **`Scheduler` runs a `PeriodicTask` synchronously** and drops ticks while it runs
  (`api/internal/workers/CLAUDE.md`), so a push never runs inside the task's `Fn`.
- **The copy has two writers already** (the sync and `receive-pack`), with git's ref
  transactions and no lock between them (`docs/claude/changing-the-hosted-copy.md`). Send must
  hold under both.
- **`api/CLAUDE.md` and `web/CLAUDE.md` have no bytes to spare** (19,999 and 19,996 of 20,000).
  `api/internal/workers/CLAUDE.md` has room. A new rule goes there or in the guide.
- **The test stack's stand-in for GitHub can't receive a push.** It is a Node process with no
  git, serving read-only fixture repositories over git's dumb HTTP protocol.

## Approaches

**A. The worker pushes from Weaver's copy. Chosen.** The press records a request; a worker task
claims it within seconds and runs `git push` from the copy through a new push-only runner. It
reuses the sync's credential lookup, host check and pool, and works for every GitHub repository.
It costs a stored credential with write access, and the push shows on GitHub as that credential.

**B. The API pushes inside the request.** The result would come back at once. But the API has
none of the sync's safety code, a large push would meet its 120-second and 512 MB limits, and it
puts outbound git in the process that serves every request. Ruled out.

**C. Loom pushes from the owner's machine.** The push would show as the owner and Weaver would
store nothing that can write. But it works only while loom is online and has a workspace for the
repository, needs a new loom route before loom's half of project 2 is even built, and leaves
repositories without loom unable to send. Not chosen; "shows as you" is the one thing A gives
up.

## Design

### 1. What a branch's state is

For a branch `b` of a repository's copy, three commits matter:

- **L**, Weaver's branch: `refs/heads/b`.
- **U**, GitHub's branch as last synced: `refs/upstream/heads/b`, or none.
- the relation between them:

| Relation | Meaning | Send |
|---|---|---|
| `new` | GitHub has no branch `b` | creates it |
| `ahead` | U is an ancestor of L, and they differ | fast-forwards it |
| `same` | L equals U | nothing to send |
| `behind` | L is an ancestor of U | nothing to send; the next sync moves L |
| `diverged` | each holds commits the other lacks | refused |

The commits a send would add are `U..L` for `ahead`. For `new` they are the commits reachable
from L and from none of GitHub's branches as last synced (`refs/upstream/heads/*`).

The reader gains the reads this needs: resolving `refs/upstream/heads/<b>`, the ahead and behind
counts, and the commit list for `new`. They follow `docs/claude/adding-a-mirror-read.md`.

### 2. The routes

Both sit beside the code routes, keyed by repository ID.

**`GET /api/v1/repositories/{repoId}/send?branch=<name>`** returns the state of one branch. Any
caller who may read the repository's code may call it.

```json
{
  "branch": "main",
  "commit": "<L, 40 hex>",
  "upstream_commit": "<U, 40 hex>",
  "relation": "ahead",
  "ahead": 3,
  "behind": 0,
  "commits": [],
  "commits_truncated": false,
  "synced_at": "2026-12-17T09:00:00Z",
  "may_send": true,
  "blocked": null,
  "send": null
}
```

- `upstream_commit` is null for `new`.
- `synced_at` is the copy's last successful sync (the mirror status's `LastSyncedAt`, which
  `RepoCodeService` already returns), not the last attempt.
- `commits` holds the commits a send would add, newest first, in the shape the compare route
  already returns, at most 50; `commits_truncated` says there are more. `ahead` is the full
  count.
- `may_send` says whether this caller may press Send: a namespace owner or admin of the
  repository's namespace (a system admin passes), signed in with a browser session. It is false
  for an API key.
- `blocked` is null when a send can be requested now, else the error key of the first reason it
  can't, in this order: `send_provider_unsupported`, `send_not_synced`, `send_no_credential`,
  `send_in_progress`, `send_diverged`, `send_nothing_to_send`.
- `send` is the branch's latest send, or null:
  `{id, state, commit, error_key, detail, requested_by: {id, display_name}, requested_at, finished_at}`.
  `detail` is present only when `may_send` is true.
- A branch Weaver doesn't have is 404 `send_branch_not_found`.

**`POST /api/v1/repositories/{repoId}/send`** with `{"branch", "commit", "upstream_commit"}`
requests a send and answers **202** with the send. `commit` and `upstream_commit` are what the
caller saw in the GET; `upstream_commit` is null when GitHub had no such branch. The API checks,
in order:

| Check | Refusal |
|---|---|
| the caller is signed in with a browser session, not an API key | 403 `send_requires_sign_in` |
| the caller is an owner or admin of the repository's namespace | the existing 403 or 404 |
| the repository is a GitHub one | 409 `send_provider_unsupported` |
| the copy exists, is in the fork layout (`gitmirror.HasLayout`) and has synced at least once | 409 `send_not_synced` |
| the repository has a token, or its namespace has an active granted App installation for its owner | 409 `send_no_credential` |
| no send of this branch is pending or sending | 409 `send_in_progress` |
| L still equals `commit` | 409 `send_branch_moved` |
| U still equals `upstream_commit` | 409 `send_upstream_moved` |
| the relation is `ahead` or `new` | 409 `send_diverged`, or `send_nothing_to_send` for `same` and `behind` |

A malformed `branch` or `commit` is a 400 with the existing validation key. With hosting off
(`MIRROR_DIR` unset) both routes answer as the code routes do (503 `mirror_unavailable`).

When the repository is not a GitHub one, or its copy is not synced, the GET still answers 200,
with `blocked` set and nothing about the branch: `commit`, `upstream_commit` and `relation` are
null, `ahead` and `behind` 0, `commits` empty. (Added while planning.)

The 202 answer's `requested_by` is read back from the row after it is created, because the insert
leaves the requester's display name unset; the answer holds the row as created if that read fails.

The API-key refusal is what keeps an agent from sending: sessions and scripts hold `wvk_` keys,
often their owner's. `AuthInfo.KeyType` is empty for a browser session. It holds for a key acting
as its own user; a system admin's read-write key can still reach a session through the admin API
(Anti-goals).

### 3. The record

A new table, `repository_sends`, in migration 000121 (the next free number once `main` was
merged).

| Column | |
|---|---|
| `id` | uuid, primary key |
| `repository_id` | references `source_repositories`, `ON DELETE CASCADE` |
| `branch` | text |
| `commit` | the commit confirmed, 40 hex |
| `expected_upstream` | U as confirmed, 40 hex, or null for a new branch |
| `state` | `pending`, `sending`, `sent` or `failed` |
| `error_key` | set when `failed` |
| `detail` | GitHub's own words for a refusal, bounded; see section 5 |
| `requested_by` | references `users`, `ON DELETE SET NULL` |
| `requested_at`, `started_at`, `finished_at` | UTC |
| `attempts` | how many times a worker claimed it |
| `lease_until` | while a worker holds it |

A partial unique index on `(repository_id, branch)` where the state is `pending` or `sending`
makes "one send of a branch at a time" a database fact, and turns two presses that race into
one 202 and one 409 `send_in_progress`.

Rows are never deleted except with their repository. They are the record of what Weaver sent.

### 4. The push-only runner

`api/internal/vcs/gitmirror` gains a fourth runner beside the fetcher, the reader and the
server.

- Its allow-list holds exactly `push`. `allowedSubcommands` stays as it is, eleven entries, and
  `TestRunner_AllowsListedSubcommands` stays untouched and green. The new list gets its own
  refusal test.
- It builds the argv itself, from a branch name and a commit, in one shape only:

  ```
  git push --porcelain <url> <commit>:refs/heads/<branch>
  ```

  No `--force`, `--force-with-lease`, `--delete`, `--mirror`, `--all`, `--tags`, `--follow-tags`
  or `--prune`, and no `+` in the refspec. `commit` must be 40 hex characters and `branch` must
  pass the reader's ref-name validation. A test pins the argv for a valid input and the refusal
  for a branch such as `+main`, `main:refs/tags/x`, `-f` or one with a space.
- Without a force option git itself refuses anything but a fast-forward or a new ref. That is
  the second guard behind Weaver's own check.
- The URL is explicit, so the copy's `no-push://` push URL is never read and never changed. The
  URL carries no credential. It is the copy's effective fetch URL (`git ls-remote --get-url
  origin`, as `fetchRefs` reads it), not `source_repositories.url`: a fetch may have settled on
  the URL with `.git` appended, and redirects are off.
- The environment is built from nothing, as the fetcher's is: the token only as an
  `http.extraHeader` through `GIT_CONFIG_*`, `credential.helper` empty, redirects off, only
  `http` and `https` allowed (and `file` under the tests' `AllowFileProtocol`), the low-speed
  abort, `core.hooksPath=/dev/null`, and the pack memory bounds the serving runner uses
  (`pack.threads=1`, `pack.windowMemory=32m`). `GIT_CONFIG_*` outranks every config file, so it
  also pins each setting that could widen the one pushed ref: `push.followTags=false`,
  `push.recurseSubmodules=no`, `push.gpgSign=false` and an empty `push.pushOption`. Stderr and
  stdout pass through `scrub`, which removes the token in four forms: raw, as the Basic
  credential, as bare base64 and percent-encoded.
- Before it connects, the host git will reach for the push (after any `insteadOf` rewrite) passes
  `checkHost`, and its address is pinned with `http.curloptResolve`, exactly as a fetch does. A
  send that could connect elsewhere is refused with the host-blocked error (`mirror_host_blocked`)
  before anything connects: when any `url.*.pushInsteadOf` rule is in effect, when the push URL
  changes under a second `insteadOf` rewrite pass, or when any `remote.<that URL>.*` setting exists
  (git reads a URL given as the remote as a remote named by it). An operator who relies on
  `pushInsteadOf` cannot send; a single `insteadOf` rule, as the E2E stack's, still can.

### 5. The worker

A new `PeriodicTask`, `repository.sends`, runs every 15 seconds and is registered only when
hosting is on. (It was 5 seconds as approved; the scheduler logs and records every run of every
task, so the interval was raised to that of the fastest existing tasks while planning.) Its `Fn` claims and returns; pushes run in the task's own pool of two, apart
from the sync's pool so a backlog of syncs can't hold up a press. Shutdown cancels the running
pushes and waits for them, as `MirrorTask.Shutdown` does.

**Claiming.** One statement with `FOR UPDATE SKIP LOCKED` takes the oldest row that is `pending`,
or `sending` with an expired lease. It sets `sending`, `started_at`, `attempts + 1` and
`lease_until` (the push timeout plus a minute). A row found `sending` with an expired lease and
three attempts behind it is marked `failed` with `send_failed` instead. The row's `attempts`
value identifies a claim: a result is recorded only where the row is still `sending` with the
`attempts` the claim returned. The push timeout is the
sync's `MIRROR_FETCH_TIMEOUT`; there is no new setting.

**Sending one row.** In order, stopping at the first failure:

1. Load the repository and resolve its credential (`RepoCredentials.Resolve`). A
   `CredentialError` fails the send with its key; no credential at all fails it with
   `send_no_credential`. The resolver's order stands: a repository's own token wins over an App
   installation, so a read-only token hides an installation that could write. The text of
   `send_no_write_access` names both, and `MANUAL_INSTALL.md` says so.
2. Check that `commit` is still Weaver's branch tip or an ancestor of it. If the branch was
   rewound or rewritten since the press: `send_branch_moved`.
3. Check the host and pin its address.
4. Ask GitHub where the branch is now (`git ls-remote <url> refs/heads/<branch>`, through the
   fetch runner, which already allows it). If the answer differs from `expected_upstream`
   (including a branch that now exists, or no longer does): `send_upstream_moved`, and request
   a sync so the next look is fresh.
5. Push, through the push-only runner.
6. On success, write `refs/upstream/heads/<branch>` to `commit` with `git update-ref` naming
   the old value (`expected_upstream`, or the all-zero ID), then request a sync
   (`RequestSync`). The copy now says what GitHub has, so the branch reads `same` at once and
   `HasOwnWork` no longer counts it. A lost race here is logged and is not a failure: the sync's
   forced fetch writes the truth.
7. Record `sent` or `failed` with `finished_at`, only while the lease is still this worker's.

Sending the commit, not the branch name, is what makes a push into Weaver between the press and
the worker harmless: GitHub gets what was confirmed, and the branch simply reads `ahead` again.

**Failures are not retried.** A failed send stays failed, and the owner presses again. The one
exception is a worker that died mid-push: its lease expires and the row is claimed again, which
is safe because pushing the same commit to the same branch twice is a no-op. In that case step 4
finds GitHub already at `commit`; that counts as sent, and the worker goes to step 6.

**What a failure is called.** Stored as `error_key`:

| Key | When |
|---|---|
| `send_no_credential` | the repository has no token and no App installation |
| `repo_auth_failed` | GitHub refused the credential at step 4, a read |
| `send_no_write_access` | GitHub refused the credential at step 5 (`vcs.ErrAuth` from the push) |
| `send_upstream_moved` | step 4, or git's own non-fast-forward refusal at step 5 |
| `send_branch_moved` | step 2 |
| `send_branch_protected` | GitHub rejected the ref and its message names a protected branch |
| `send_refused` | GitHub rejected the ref for any other reason (a ruleset, push protection, a file too large) |
| `send_timeout` | the push ran past its deadline |
| `send_provider_unsupported` | the repository is no longer a GitHub one when the worker loads it |
| `mirror_host_blocked`, `repo_not_found` (also a repository that is gone), `repo_rate_limited`, `repo_app_unavailable` | as the sync names them |
| `send_failed` | anything else, and a row abandoned after three claims |

Telling `send_branch_protected` from `send_refused` reads GitHub's text, as `classify` does for
fetch errors. A miss lands in `send_refused`, which carries GitHub's words, so nothing depends on
the exact strings.

**`detail`.** For `send_branch_protected` and `send_refused` the row keeps GitHub's `remote:`
lines: scrubbed of the token, control characters removed, cut to 500 characters. Without them a
refusal by a ruleset can't be diagnosed from the UI. The API returns `detail` only to a caller
who may send. For every other key `detail` is empty and the worker log has git's stderr.

### 6. The code page

Beside the branch switcher, when the repository is a GitHub one, a branch (not a tag or a
commit) is shown, and the state says `may_send`:

```
[ main ▾ ]  [ Send to GitHub ]
```

The page loads the state for the branch it shows. The button always opens the dialog; the dialog
says what can happen.

```
Send main to GitHub
  3 commits GitHub's main doesn't have
    a1b2c3d  Fix the retry floor            Aidan   2 h ago
    9e8d7c6  Postpone a set-up loom refused  Aidan   3 h ago
    4f5a6b7  Bound loom's error text         Aidan   3 h ago
  GitHub's main is at 9f8e7d6, synced 2 minutes ago.
  GitHub shows the push as the repository's token or the Weaver GitHub App.
  Commits keep their authors.
                                             [ Cancel ]  [ Send ]
```

| State | The dialog says | Send button |
|---|---|---|
| `ahead` | the commits, GitHub's tip, when it synced | yes |
| `new` | "GitHub has no branch `b`. Sending creates it." and the commits, or "GitHub already has all of its commits." when there are none | yes |
| `same` | "GitHub already has everything on `b`." | no |
| `behind` | "GitHub's `b` is ahead of Weaver's. The next sync brings Weaver's up to date." | no |
| `diverged` | "GitHub's `b` has N commits Weaver's doesn't. Merge GitHub's branch into it first, then send." | no |
| blocked otherwise | the text of the `blocked` key | no |
| a send pending or sending | "Sending a1b2c3d to GitHub…" | no |
| the latest send `sent`, and still `same` | "Sent a1b2c3d to GitHub 2 minutes ago, by Aidan." | no |
| the latest send `failed` | the text of its key, GitHub's `detail` beneath it when there is one, then the current state's row | as that row |

A branch whose relation is `same`, `behind` or `diverged` shows that relation's row even when
another reason (no credential) also blocks it: the relation says more than the block does.

While a send is pending or sending the dialog re-reads the state every 2 seconds. It may be
closed and reopened; the result is still there. A POST the API refuses shows the refusal's text
and re-reads the state, so a `send_branch_moved` or `send_upstream_moved` is followed by the
fresh picture.

### 7. The pull request page

On a merged pull request, when the repository is a GitHub one, `landed_in_base` is true and the
base branch's state says `may_send`, has no `blocked` reason, and has relation `ahead` or `new`, a
notice shows:

```
main has 3 commits GitHub doesn't have.   [ Send to GitHub ]
```

A new branch with no commits of its own has no count to give, and the notice says so in other words.

The button opens the same dialog for the base branch. When `landed_in_base` is false, the
existing "isn't pushed yet" notice shows alone: Weaver's base doesn't hold the merge yet, so
offering to send it would send something else.

### 8. Texts

English, in `web/src/i18n/en.json`, with the other eight locales translated. Error keys are
`errors.<key>`.

| Key | Text |
|---|---|
| `send_requires_sign_in` | Sending to GitHub needs you signed in to Weaver. An API key can't do it. |
| `send_provider_unsupported` | Weaver can send only to GitHub repositories. |
| `send_not_synced` | Weaver has no synced copy of this repository yet. |
| `send_no_credential` | This repository has no token and no GitHub App installation, so Weaver has nothing to send with. Add a token with write access in the repository's settings. |
| `send_in_progress` | A send of this branch is already under way. |
| `send_branch_moved` | The branch changed in Weaver since you opened this. Check it again. |
| `send_upstream_moved` | GitHub's branch changed since Weaver last synced. Weaver is syncing now; check again in a moment. |
| `send_diverged` | GitHub's branch has commits Weaver's doesn't. Merge GitHub's branch in first. |
| `send_nothing_to_send` | GitHub already has everything on this branch. |
| `send_branch_not_found` | Weaver has no such branch. |
| `send_no_write_access` | GitHub refused the push: the credential can't write to this repository. The token, or the GitHub App installation, needs read and write access to Contents. |
| `send_branch_protected` | GitHub refused the push: the branch is protected. |
| `send_refused` | GitHub refused the push. |
| `send_timeout` | The push took too long and was stopped. |
| `send_failed` | The push failed. The worker's log has the reason. |

### 9. Rules and docs

- **`api/internal/workers/CLAUDE.md`:** the git rule changes from "never writes to an upstream"
  to the new promise. It names the push-only runner as the one place a write to a remote may
  start, says `allowedSubcommands` still holds nothing that writes to a remote, and names the
  tests that pin both. Check the 1,200-byte line limit.
- **`docs/claude/changing-the-hosted-copy.md`:** "three runners" becomes four; a new section on
  Send covers the steps, why the commit and not the branch is sent, the `refs/upstream/heads/*`
  write after a push (the one writer of that ref beside the fetch), and what the gates don't
  prove.
- **`docs/ARCHITECTURE.md`:** a "Send to GitHub" part in the hosted-copy section; "Not built yet"
  loses the send; "so Weaver never writes to an upstream" is reworded.
- **Every other general statement that Weaver never writes or pushes to an upstream or to
  GitHub**, outside history, is reworded to the new promise or narrowed to what it is about:
  `gitmirror.go`'s package comment, `runner.go`'s comment, `MANUAL_INSTALL.md`, `README.md`,
  `.env.template`. Statements about the issue and CI syncs become "the sync only reads".
  `api/CLAUDE.md`'s rule is about the REST clients and is still true; it changes only if the
  change costs no bytes. Old specs, plans and release notes stay as history.
- **`MANUAL_INSTALL.md`:** what Send needs. A fine-grained token: read and write access to
  Contents. A classic token: `repo`. The GitHub App: the Contents permission set to read and
  write, which each installation must then accept.
- **`RELEASE_NOTES.md`:** a new entry.
- **The hosting design** gets a line under its Order saying project 3 is built and where its
  design is.

## Tests

- **`gitmirror`, with real git and `file://` upstreams:** the push runner refuses every
  subcommand but `push`; the argv shape and the refused inputs of section 4; a fast-forward
  arrives; a new branch is created; a diverged branch is refused by git with no force; the
  token is in no argv and no error text when the upstream answers with it in stderr; a blocked
  host is refused before git connects; the copy's `no-push://` URL is unchanged afterwards;
  `TestRunner_AllowsListedSubcommands` untouched.
- **The reader:** `refs/upstream/heads/<b>` resolves; ahead and behind counts; the commit list
  for `ahead` and for `new`; a branch name with a slash.
- **The repository layer (`make test-db`):** one pending-or-sending row per branch; the claim
  skips a held row, takes an expired one, and fails a row at its third expired claim; a result
  is recorded only under the claimant's lease; rows go with their repository.
- **The service and handler:** every refusal of section 2's table at the route, in order,
  including an API key refused and a project member who is not a namespace owner or admin; the
  GET for each relation; `detail` absent for a caller who may not send; `may_send` false for an
  API key.
- **The worker task, with a fake git:** each row of the failure table; a lease that expired
  after the push succeeded ends `sent`; the upstream ref is written and a sync requested on
  success; `send_upstream_moved` requests a sync; `Fn` returns while a push is still running;
  shutdown records nothing.
- **Web (Vitest):** the function that turns a state into what the dialog shows, for every row of
  section 6's table, and the pull request notice's condition.
- **E2E, in Docker:** the stand-in for GitHub learns to receive a push (smart HTTP
  `receive-pack`, with git in its image, built from `test/e2e/stubs/github/Dockerfile`) into a
  repository of its owner whose name starts with `send-`, and to refuse one into a repository
  whose name starts with `send-denied-` (it does not look at the token). One spec: an owner opens the dialog on a branch that is ahead, sends, sees
  "Sent", and the stand-in holds the commit; a second press is offered nothing to send; a
  refused push shows `send_no_write_access`; a project member who is not a namespace admin sees
  no button; an owner's API key is refused. One more for the pull request notice. Each test's repository must be its own, so
  one test's push is not another's starting point.
- **By hand, on `warper`:** send a branch of a real GitHub repository with a token that can
  write and with one that can't, and to a protected branch.

## Rollout

- One migration. No new setting. No compose change outside the E2E file: the worker already
  mounts the copies read-write and already reaches GitHub.
- Send is there for every GitHub repository once deployed. Nothing is sent until someone
  presses.
- The owner's GitHub App, where one is used, needs the Contents permission raised to read and
  write and each installation's acceptance before Send works through it. Until then a send ends
  in `send_no_write_access`. A repository with its own token needs that token to have write
  access.
- Fresco runs a vendored compose; nothing in it changes for this.

## Left to the builder

- Go names, file layout and the pool's shape, following `MirrorTask`.
- The SQL of the claim and the index.
- The components and hooks, following `RepositoryLoomState` and the hooks in
  `web/src/hooks/useRepositories.ts`; where the dialog's pure logic lives.
- How the stand-in for GitHub receives a push (git in its image, a second container, or
  another way), and how a test gets a repository of its own.
- The exact GitHub strings that mean "protected branch".
- How the push URL is derived so that the host checked is the host git reaches.

## My calls, for the owner to check

1. **An API key can't send, even an owner's.** Only a signed-in browser session can. This is
   what "agents get no tool for it" needs to be true, since agents often hold their owner's key.
   A script holding an API key can't send either; one that signs in with a password gets a
   session and can. What holds: a key cannot send and cannot turn itself into its owner's
   session (`POST /auth/refresh` and `POST /auth/change-password` refuse a key, which the first
   build did not). What does not: a system admin's read-write key can still reach a session
   through the admin API (`POST /admin/users`, `PATCH /admin/users/{userId}`,
   `POST /admin/users/{userId}/reset-password` and `PUT /admin/settings/smtp_config`), so such a
   key is as powerful as its admin. Closing that would make user management and mail settings
   session-only, an auth-wide change, so it is stated as a limit and not built. A key of a user
   who is not a system admin, a namespace owner included, reaches none of those routes.
2. **A failed send is never retried by itself.** You press again. Only a worker that died
   mid-push is picked up, because that repeat is harmless.
3. **Send is refused if GitHub's branch changed at all since the last sync**, even to something
   the push would still fast-forward. You look again and confirm what is true now.
4. **GitHub's own refusal text is stored and shown** (to owners and admins only, token removed,
   500 characters) for a protected branch or a ruleset refusal. Everything else stores only a
   key.
5. **After a successful push the worker itself records GitHub's new tip in the copy**, so the
   branch stops reading as ahead at once instead of at the next sync.
6. **The button is always there for an owner or admin and opens the dialog**, even with nothing
   to send; the dialog says so. Project 4's ahead marks will make that visible without a click.
7. **The pull request notice shows only once Weaver's base holds the merge.**
8. **Every send is kept as a row for good**, and only the latest per branch is shown.
9. **The worker checks for sends every 15 seconds**, with its own pool of two pushes.
