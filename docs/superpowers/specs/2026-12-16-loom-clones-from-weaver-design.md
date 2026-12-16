---
status: approved
item: ADEVT-1406
---

# Loom clones from Weaver, and moves a workspace onto it (ADEVT-1406, project 2)

The second of four projects (see Order in
[the hosting design](2026-12-15-hosted-repository-copy-design.md)). Full design: a project. It
spans two repositories: loom (sections 1 to 6) and Weaver (sections 7 to 10). Section 3 is the
contract between them, and both halves build against it.

## Intent

Project 1 made Weaver's copy of each repository a place loom can clone from and push to, so that
GitHub sees none of the agents' activity. Nothing uses it yet: every loom workspace is a checkout
the owner cloned from GitHub and registered by hand, and its sessions push to GitHub.

This project makes loom use the copy. A repository connected in Weaver gets a loom workspace by
itself, cloned from Weaver. A workspace that already exists is moved onto Weaver by a button, and
can be moved back.

## Decisions (Aidan, 2026-12-16, agent chat)

1. **Existing workspaces are re-pointed in place.** `origin` becomes Weaver and GitHub stays as a
   second remote. Running sessions and worktrees carry on.
2. **The move is a per-repository action in Weaver's repository settings**, with a way back. A
   newly connected repository needs no action: loom clones it from Weaver from the start.
3. **Weaver drives, and loom gains the routes** (approach A below).

## Goals

- A repository connected after this ships, with loom on, gets a loom workspace with no hand step:
  once its copy has synced, loom clones it from Weaver, and Weaver stores the workspace's name.
- "Move onto Weaver" re-points one existing workspace; "Move back to GitHub" undoes it.
- In a workspace on Weaver, loom's push on commit, its fetch before a session and its land all
  talk to Weaver, and nothing loom does reaches GitHub.
- Git authenticates to Weaver in those checkouts with no setup, for loom, for a session's agent
  and for the owner at a shell.
- Memory sync finds the Weaver repository of a checkout whose `origin` is Weaver.
- The issue watcher and loom's other `gh` calls keep working in a workspace on Weaver.
- Weaver shows, per repository, whether it has a workspace and where that workspace pushes.
- With an older loom, or loom off, nothing breaks, and the UI says what is missing.

## Non-goals

- Sending a branch to GitHub (project 3), and ahead or diverged in the UI (project 4).
- Removing a clone or a workspace when its repository is unlinked or deleted in Weaver.
- Cloning on a remote loom runner (ADEVT-791).
- Automatic set-up for repositories connected before this ships. They get a "Set up in loom"
  button (section 8).
- A loom command or TUI action for the move. Weaver's button is the way.
- Skipping the mirror sync Weaver requests when loom reports a pushed head. With `origin` on
  Weaver that sync is one wasted fetch from GitHub, and harmless.
- `gh browse` and the Lua script push (`PushChanges`) in a workspace on Weaver.
- Deleting from GitHub the session branches pushed there before a move.

## Anti-goals

- The Loom Agent's key written to git's config, a remote URL, a log, an error text, a response
  or `state.json`, or stored by another credential helper (a keyring, `~/.git-credentials`).
- Loom told to clone from, or point a workspace at, any URL other than the connected Weaver's
  own copy of the repository named.
- A move that points a workspace at another repository's copy.
- A move that loses the GitHub URL, or stops halfway with no working `origin`.
- Loom deleting or overwriting a directory it did not just create.
- Two workspaces made for one repository because a request was repeated.
- A clone that leaves someone else's repository with a modified `.gitignore`.
- A loom 404 on a new route (an older loom) read as a failure of the repository or a session.
- Git waiting for a password inside the daemon.

## Constraints

- **Loom reaches Weaver at the address in `weaver.json`** (`LOOM_AGENT_WEAVER_URL`, sent by
  `LoomWeaverConnector`), which is the API's own port. `clone_url` in repository responses is
  built from `BASE_URL`, the public address, which may be a tunnel or unreachable from loom's
  host. The git routes are mounted on the API's root router (`api/cmd/server/main.go`), so they
  answer on that port without nginx.
- **Loom assumes a remote named `origin`**: push (`session/git/push.go`), the fetch before a
  session (`prepare_branch.go`), base resolution (`base.go`), worktree creation
  (`worktree_ops.go`) and the watcher. The remote that moves must keep that name.
- **`gh` picks its repository from the checkout's remotes**, preferring the names `upstream`,
  then `github`, then `origin`, and ignoring remotes on hosts that are not GitHub (checked in
  `cli/cli`, `context/remote.go`). Loom passes no `--repo`.
- **The key rotates.** Each API start mints a new `loom memory sync` key and revokes the others
  once loom has answered. Weaver keeps only a hash, so loom is the only holder of the secret.
- **The key never leaves loom's daemon today** except into `weaver.json` (mode 0600, global dir).
  No `Core` method returns it and `IntegrationView` publishes only the URL.
- **The Loom Agent reaches a repository only where it is a member** of a project the repository is
  assigned to (owner, admin or member to push), or a namespace member. Nothing adds it by itself.
  Elsewhere Weaver answers it a bare 404. Memory writes follow the same rule.
- **An integration token has no stream for outcomes.** A request that outlives loom's 30 s
  `replyWait` answers 503 while the work carries on, and notices reach no token. Whatever a token
  must learn about long work has to be a field it can read.
- **Loom's registry has no lock**: `Register` runs on the model's goroutine, never in a job.
- **Loom runs git only through `internalexec.GitCommand`** (`TestNoRawGitGhExec`). Only the push
  sets `GIT_TERMINAL_PROMPT=0` today. Loom has no clone, and no code that edits a remote.
- **Loom's web contract only grows** (`TestContract_FieldsOnlyGrow`), and an integration route is
  one entry of `Layer.routes()` with `integration: true`, listed in
  `TestRoutes_TheIntegrationFlagIsOnWeaversRoutesAndNothingElse`.
- **Weaver's `loomError` turns a loom 404 into a 500.** A caller of a new route maps it itself,
  as `LaunchDefaults` does.
- **`loom_workspace` is a free string** Weaver never checks against loom's list.
- **`api/CLAUDE.md` and `web/CLAUDE.md` are full** (5 and 4 bytes of headroom). A new rule there
  needs a guide in `docs/claude/` and text moved out first. `api/internal/workers/CLAUDE.md` has room.
- **A worker `PeriodicTask` that calls loom gets its own task and time budget**
  (`api/internal/workers/CLAUDE.md`).
- **The local stack at `localhost:3000` and fresco still mount the mirrors read-only** until they
  are recreated or re-synced, so a push there answers 503 (project 1's rollout notes).

## Approaches

Picked by the owner: **A**.

| | Approach | Trade-off |
|---|---|---|
| **A, picked** | **Weaver drives, loom gains routes.** Loom's integration listener gets a call that clones a repository and registers it, and a call that moves a named workspace's `origin`; its workspace list reports where each `origin` points. | The button gets a truthful answer at once and names one workspace exactly. Weaver must retry the automatic clone while loom is down, and read an older loom's 404 as "too old". |
| B | Weaver records the wanted state; loom reads it from the repository list it already polls and converges. | Survives loom being down with no retry logic, and loom gains no write routes. The button only records a wish, results arrive later through a status, and loom would rewrite remotes on the strength of a polled list. |
| Dropped | A loom command only | The owner picked Weaver's button. |
| Dropped | Weaver runs git on the checkouts | Its containers can't see loom's files. |
| Dropped | The key inside the remote URL | It would sit in git's config and show in `git remote -v`. |

## Design

### 1. Where a workspace's `origin` points

Loom derives it from the checkout's own git config, on each read, and stores it nowhere else:

- **`weaver`**: `remote.origin.url` is `<the connected Weaver URL>/git/<uuid>/<anything>`. The
  UUID is the repository's ID.
- **`other`**: `origin` has any other URL.
- **`none`**: no remote named `origin`.
- **`unknown`**: loom could not read the checkout's config (the directory is gone, git failed or
  timed out). Never a guess.

The Weaver URL of a repository is the path of that repository's `clone_url` (as Weaver's
repository list gives it) joined onto the URL in `weaver.json`. Loom never builds the path
itself, so the name's escaping stays Weaver's rule. The name in that path is for people: Weaver
stops checking it (section 7), so renaming a repository in Weaver breaks no checkout.

In a workspace on Weaver the GitHub URL lives in a second remote named **`github`**. That name is
one `gh` knows, and it leaves an existing `upstream` remote (a fork's parent) winning as before.

When `PUT /api/v1/weaver` changes the connected URL, loom re-points every workspace whose
`origin` is under the old URL to the same path under the new one, and rewrites its credential
entry (section 2).

### 2. How git authenticates

A hidden command, `loom git-credential`, is a git credential helper.

- For `get`, when the request's protocol and host (with port) equal the URL in `weaver.json`, it
  prints `username=loom` and the stored key as `password`. For anything else it prints nothing.
  `store` and `erase` do nothing.
- It reads `weaver.json` itself and **never dials the daemon**: the daemon's own git calls it, and
  it must work when no daemon runs. It logs nothing.
- A checkout on Weaver carries, in its local git config (shared by all its worktrees), two
  `helper` entries scoped to the connected Weaver URL: an empty one, which drops every helper
  inherited from the user's or system's config for that URL, then loom's. The empty entry is what
  keeps a keyring or `~/.git-credentials` from being offered the key to store.
- The entry must keep working after loom is upgraded, including where the old binary's path
  disappears (Nix).
- Every loom git call that talks to a remote sets `GIT_TERMINAL_PROMPT=0`, not only the push, so
  a missing or refused key fails at once. After `DELETE /api/v1/weaver` the helper finds no key,
  and a workspace on Weaver fails its pushes and fetches visibly until Weaver connects again.

The key is the `loom memory sync` key. Nothing new is exposed: any process of the same user can
already read `weaver.json`. A rotated key needs no action, since the helper reads the file each time.

### 3. The contract: loom's routes

All three are integration routes (`integration: true`), also served to the owner's devices as
every flagged route is. `{repo}` is a Weaver repository ID (a UUID; anything else is 400). Loom
reads the repository (its `name`, `url`, `clone_url` and `mirror`) from Weaver with its own key, so
a caller can tell it nothing about the repository but its ID. It reads it fresh for these calls,
not from memory sync's 60 s list, so a repository that has just synced is seen as synced.

**`PUT /api/v1/weaver/repositories/{repo}/workspace`**, body `{retry}` (a boolean, `false` when
left out): make sure the repository has a workspace. It answers at once.

| Loom finds | It answers |
|---|---|
| one registered workspace whose `origin` is this repository's Weaver URL | 200 `{state: "ready", workspace, origin}` |
| none of those, and exactly one whose `origin` is not on Weaver and one of whose remotes is the repository's `url` (compared as memory sync compares remotes) | 200 `ready`, the same: it adopts the workspace and changes nothing in it |
| a clone of this repository running | 200 `{state: "cloning"}` |
| none of those, and the last clone of this repository failed, and `retry` is false | 200 `{state: "failed", error}`: it starts nothing |
| none of the above | it starts a clone (section 4) and answers 200 `{state: "cloning"}` |

- Every answer has all four fields: `state`, `workspace` (`""` unless `ready`), `origin` (`null`
  unless `ready`) and `error` (`""` unless `failed`).
- Loom remembers a failed clone only while its daemon runs. After a restart the next call starts
  a clone, whatever `retry` says.
- 409 with a plain reason, changing nothing: loom has no Weaver connection; the Loom Agent can't
  see the repository; Weaver doesn't host it or it has never synced; several workspaces match;
  the directory the clone would use exists.
- A workspace whose `origin` is another repository's Weaver URL never matches, even when its
  `github` remote has this repository's `url` (one GitHub repository connected in two
  namespaces). Loom then clones a second checkout.

**`PUT /api/v1/weaver/repositories/{repo}/origin`**, body `{workspace, target}` with `target`
`"weaver"` or `"github"`: move the named workspace (section 5). 200 `{origin, warning}`, where
`warning` is `""` unless the move was made and something after it failed (section 5); 409 with a
plain reason when a check fails, changing nothing; an unknown workspace is 409 too. It can
outlast 30 s (it fetches), in which case the caller gets loom's usual 503 while the move carries
on, and reads the outcome from the workspace list.

**`GET /api/v1/workspaces`**: each entry gains `origin`: `{kind, repository_id}`, with `kind`
`"weaver"`, `"other"`, `"none"` or `"unknown"` and `repository_id` `""` unless `kind` is
`"weaver"`. The same object is the `origin` of the two answers above.

Fixed-value strings (`state`, `kind`, `target`) are unions. No response or log line carries a
URL with userinfo, the key, or git's output; a reason says what failed and points at `serve.log`.

### 4. The clone

- **Where:** `<clone dir>/<workspace name>`. The clone dir is a new global-only setting,
  default `<global dir>/repos`.
- **The workspace's name** is the repository's name, cut to its last path segment, with every
  character outside `A-Z a-z 0-9 . _ -` replaced by `-`. A result that is empty, `.` or `..` is
  refused (409). When the name is registered already it is `<namespace slug>-<name>`; when that
  is taken too, the request is refused (409). Weaver stores whatever name loom answers.
- **Steps**, as a background job with its own timeout: clone from the Weaver URL into a
  temporary directory beside the target, authenticating through the helper given on the command
  line; write the credential entries; add the `github` remote with the repository's `url` and
  an unusable push URL, so a stray `git push github` from this checkout fails; write `.loom/` to
  `.git/info/exclude`; rename the directory into place; then register the workspace on the
  model's goroutine.
- A loom-made clone's working tree is clean: registration must not add `.loom/` to its
  `.gitignore`. A workspace registered by hand keeps today's behaviour.
- A failure removes only the temporary directory, and its text is the `error` of the `failed`
  answers that follow.
  A clone interrupted by a daemon restart leaves a temporary directory that the next attempt for
  that repository removes.

### 5. The move

**Onto Weaver** (`target: "weaver"`). Checks first, each a 409 with its reason:

1. loom has a Weaver connection, and the Loom Agent sees the repository, hosted, synced at least
   once, and with its last sync not failed (`mirror.status` is not `error`): a copy that has
   stopped following GitHub would hand new sessions an old base;
2. the workspace is this repository's: one of its remotes is the repository's `url`. A workspace
   already on this repository's Weaver URL answers 200 and changes nothing;
3. a remote named `github` is absent, or already has `origin`'s URL;
4. a dry-run push to the Weaver URL, through the helper, succeeds. This one request proves the
   key is good, the Loom Agent may push, and the copy accepts pushes (it is in the new layout and
   its mount is writable).

Then, holding off the workspace's own pushes and fetches meanwhile:

1. write the credential entries;
2. add the remote `github` with `origin`'s fetch URL and push URL;
3. set `origin`'s URL to the Weaver URL and drop its push URL;
4. fetch `origin`, without pruning, and set `origin/HEAD` from it.

- If the fetch fails, step 3 is undone and the move is refused. A stop between any two steps
  leaves a checkout whose `origin` works: each step is one config write.
- Branches keep tracking `origin`, so the owner's `git pull` and `git push` in that checkout now
  talk to Weaver, through the same helper.
- Loom forgets what it last pushed for the workspace's sessions. Where the workspace pushes on
  commit, its next tick then pushes the branch of every live session that has commits of its
  own, so Weaver has them without waiting for a sync. Pushing a branch Weaver already has is a
  no-op.

**Back to GitHub** (`target: "github"`): refused without a `github` remote. It sets `origin`'s
fetch URL to that remote's, gives `origin` a push URL only if the checkout had one before the
move, removes the `github` remote and the credential entries, and fetches `origin`. A failed
fetch does not undo the move: it is the answer's `warning`. Loom keeps what it last pushed, so
nothing is pushed to GitHub by the move itself, and a branch GitHub deleted after a merge is not
recreated there. A session's branch reaches GitHub at its next commit, where the workspace pushes
on commit; Weaver's dialog says so.

### 6. Loom's readers of `origin`

- **Memory sync** (`memsync/mapping.go`): a fetch remote under the connected Weaver URL names its
  repository by the UUID in its path, before any URL matching, when Weaver's list has that ID.
  The existing matching stays for every other checkout.
- **The watcher's hook** (`core/watch_poll.go`, `loadSlug`): in a workspace on Weaver it reads
  `owner/name` from the `github` remote. The watcher's config and prompts are still read at
  `origin/<base>`, which is now Weaver's branch.
- **`gh`** needs nothing: it resolves the `github` remote by itself.
- Push on commit, the fetch before a session, land and base resolution are unchanged.

### 7. Weaver: asking loom

- `api/internal/loom` gains `EnsureWorkspace(repoID)` and `SetWorkspaceOrigin(repoID, workspace,
  target)`, and `Workspace` gains `Origin`. The move has its own timeout, as `Land` has.
- **An older loom.** A 404 on either new route, and a workspace entry without `origin`, mean a
  loom that predates this. Weaver maps the 404 to a keyed error (`loom_workspace_setup_unsupported`,
  503) and shows the missing `origin` as unknown. Neither ends or changes any row.
- **An unconfirmed move.** A 503, a timeout or a dropped connection after the request left is
  `loom_origin_unconfirmed`: the UI reads the state again, as it does for an unconfirmed push.
- Before either call Weaver checks what it can see itself and answers a keyed error: loom is
  off; the repository has no workspace (for the move); its copy has never synced; the Loom Agent
  may not push to it (`resolveRepoWriteAccess` for the bot user, `loom_agent_no_repo_access`).
  Loom's dry-run push stays the final word.
- **The git routes stop checking the name.** `GitService.Open` answers 404 today when the
  `{name}` in `/git/{repoId}/{name}.git` is not the repository's current name, so renaming a
  repository would break every clone of it, loom's and anyone's. The ID alone identifies the
  repository; any `{name}` is accepted. This changes project 1's rule, and its design and guide
  are corrected with it.

### 8. Weaver: automatic set-up

- **Which repositories.** `source_repositories` gains a set-up state. A repository created while
  loom is configured starts as `pending`, on every creation path, set in the one place they
  share. Rows that exist at the migration, and repositories created while loom is off, get none,
  so nothing is cloned at deploy or when loom is first turned on. Setting or clearing
  `loom_workspace` by hand clears the state, so a workspace removed on purpose is not made again.
- **A worker task, `loom.workspaces`**, with its own budget, registered only when loom is
  configured. For each repository whose state is set, that some project uses, whose copy has
  synced and that has no `loom_workspace`:
  - the Loom Agent may not push to it: the state is `failed` with `loom_agent_no_repo_access`,
    checked again each pass without calling loom;
  - loom answers `ready`: store the workspace's name, only if the repository still has none, and
    clear the state;
  - loom answers `cloning`: the state is `cloning`;
  - loom answers `failed`: `failed` with `loom_clone_failed` and loom's text;
  - loom refuses (409): `failed` with `loom_setup_refused` and loom's reason;
  - loom is older (404): `failed` with `loom_workspace_setup_unsupported`;
  - loom is unreachable or unauthorized: nothing changes, and the next pass tries again.
- **Retries.** A `failed` repository is tried again by itself, slowly: no more than once in ten
  minutes, backing off from there, and the call then carries `retry: true`. A `pending` or
  `cloning` one is asked about every pass.
- **"Set up in loom"** and **"Try again"** set the state to `pending` with the next call carrying
  `retry: true`. That is how a repository connected before this ships, one created while loom was
  off, or one whose workspace was cleared gets a clone.

### 9. Weaver: the routes and the UI

Under `/api/v1/namespaces/{slug}/repositories/{repoId}`, for a namespace owner or admin (the rule
for setting `loom_workspace`):

| Route | Does |
|---|---|
| `GET …/loom` | `{workspace, origin, setup: {state, error, detail, at}}`. `origin` is `"weaver"`, `"github"` (loom's `other`), `"other_copy"` (on Weaver, but another repository's copy), `"none"`, `"unknown"` (loom's `unknown`, an older loom, loom unreachable, or loom doesn't list the workspace), or `null` with no workspace. `setup.state` is `"pending"`, `"cloning"`, `"failed"` or `null`; `setup.error` is one of the error keys of section 8 and `setup.detail` loom's own text for it, shown as loom wrote it, as `loom_rejected` messages are today. |
| `POST …/loom/setup` | sets the state to `pending`; answers the same object |
| `PUT …/loom/origin` | body `{target}`, `"weaver"` or `"github"`; asks loom to move the repository's workspace; answers the same object with loom's `warning` beside it |

The edit dialog's Loom area (`RepositoryFormModal`, shown to catalog managers when loom is on)
gains a state line under the workspace picker:

```
Loom workspace   [ weaver                  v ]
Pushes to        GitHub                          [ Move onto Weaver ]

Loom workspace   [ weaver                  v ]
Pushes to        Weaver                          [ Move back to GitHub ]
                 GitHub is kept in the checkout as the remote "github".

Loom workspace   Cloning from Weaver…

Loom workspace   None. Loom could not clone it: the Loom Agent can't see this repository.
                                                 [ Try again ]

Loom workspace   [ None                    v ]   [ Set up in loom ]
```

- Each move asks first. Onto Weaver: sessions will push to Weaver's copy, and so will a
  `git push` you run in that checkout; GitHub stays reachable as the remote `github`. Back:
  sessions will push to GitHub again, each from its next commit.
- `other_copy`, `none` and `unknown` show a line and no button. A refusal shows loom's reason,
  and a `warning` is shown once after the move it came with.
- Strings go in every locale file; error keys get their `errors.<key>` entries.

### 10. Rules and docs

- **Loom:** `USAGE.md` (the clone dir setting, the integration routes' prose, the helper),
  `docs/specs/web-api.md` (generated), `docs/claude/memory-sync.md` (the mapping rule), a guide
  for workspaces on Weaver if the rules need more than three lines, and a rule in the package
  that owns the helper: it never dials the daemon and never logs.
- **Weaver:** `docs/ARCHITECTURE.md` (the "Not built yet" paragraph, the loom section, the task
  list), `docs/claude/changing-the-hosted-copy.md` (the by-hand section becomes this), the hosting
  design's section 7 note, `MANUAL_INSTALL.md` (the Loom Agent must be a project member for a
  repository to be cloned or moved; step 5 becomes automatic), the stub's header comment,
  `api/internal/workers/CLAUDE.md` (the new task in the own-budget list).

## Tests

- **Loom, with real git:**
  - the helper: `get` for the connected URL, for another host and for another port, with no
    `weaver.json`, and `store`/`erase`; and that it runs with no daemon;
  - a clone and a move against a local HTTP git server that demands Basic auth, proving the key
    is in no config file, no remote URL and no log, and that a user-level credential helper is
    never called for the Weaver URL;
  - the clone: the checkout is clean, `.loom/` is excluded, `github` exists and can't be pushed
    to, the workspace is registered once when the request is repeated, a directory in the way is
    refused, a failed clone leaves nothing and answers `failed` until a call with `retry`; a
    name with a space, a slash and `..`;
  - adoption: one match, several matches, and a workspace on another repository's copy;
  - the move: each refusal changes nothing, a copy whose last sync failed among them; a failed
    fetch restores `origin`; branches still track `origin`; a second move onto Weaver is a no-op;
    back restores the URLs and removes what the move added, and its failed fetch is a `warning`;
    the pushed heads are forgotten onto Weaver and kept on the way back;
  - `origin`'s kind for each of the four cases, and the re-point when the connected URL changes;
  - memory sync mapping a checkout whose only remote is Weaver, and the watcher's slug;
  - the route tests: both new routes on the integration listener, their 400s and 409s, and the
    flag list.
- **Weaver:**
  - `loom` client tests for both calls and each status;
  - handler tests for the three routes: access (a member is refused), each keyed error, the older
    loom's 404, an unconfirmed move, and that no session row changes;
  - the worker task, one case per bullet of section 8, the retry rate, and that a hand-set
    workspace is never overwritten;
  - an existing row gets no state, a repository created with loom on gets `pending` on each
    creation path, and one created with loom off gets none;
  - the git routes with real git: a clone, fetch and push through a URL whose name is not the
    repository's, and after a rename;
  - E2E in the Docker stack against the loom stub, which gains the two routes and `origin` with
    loom's refusals: a new repository gets its workspace after its first sync; the edit dialog
    shows the state, moves the workspace and moves it back; a refusal shows its reason.
- **Across both, by hand at rollout** (no test runs loom and Weaver together): on this machine,
  move `warper` onto Weaver, commit in a session, see the branch in Weaver and not on GitHub, run
  `git fetch` at a shell in the checkout, then move it back.

## Rollout

1. Loom first. Its routes do nothing until something calls them.
2. Recreate the local Weaver stack (and re-sync fresco's compose) so the mirrors mount read-write.
   Until then a move is refused by its dry-run push, with the reason.
3. Weaver. Against an older loom it shows "update loom" and changes nothing.
4. The Loom Agent must be a member of each project whose repositories it should clone or push.
5. Going back: move each workspace back to GitHub first. An older Weaver or loom leaves a moved
   workspace pushing to Weaver, which keeps working as long as the key and the copy do.

## Left to the builder

- The names of loom's `Core` methods, files and the clone timeout; how the clone dir setting is
  changed (`config.json` alone, or a command).
- How the helper's config line survives an upgrade (by `PATH`, or rewritten at daemon start).
- The wording of the unusable push URL, of each refusal and of the UI strings.
- Whether the move also fills `refs/remotes/github/*`.
- The set-up state's columns, the task's interval, budget and retry rates.
- Whether Weaver's three routes sit in `AgentSessionService` or a service of their own.
- Whether Weaver's docs fit the existing guide or need a new one.

## My calls, for the owner to check

1. Git authenticates through a loom credential helper with the Loom Agent's key, for loom, the
   agents and you alike. Pushes you make from a moved checkout are the Loom Agent's as far as
   Weaver's access rule goes.
2. The second remote is named `github`.
3. Loom keeps its clones in `~/.loom/repos` unless the setting says otherwise. That is on `/`,
   which has 23 GB free; `/tb` has 81 GB.
4. A loom-made clone can't push to GitHub at all: its `github` remote has no usable push URL.
   A moved checkout keeps yours.
5. Repositories connected before this ships are not cloned at deploy. They get a button.
6. If loom already has a workspace for a newly connected repository, loom adopts it and clones
   nothing. It stays on GitHub until you move it.
7. A workspace cleared by hand is not set up again by itself.
8. Moving onto Weaver pushes every live session's branch there at loom's next tick. Moving back
   pushes nothing by itself: a session's branch reaches GitHub at its next commit, and a branch
   GitHub deleted after a merge is not recreated.
9. A Weaver namespace owner or admin can move a workspace, and Weaver's worker can make loom
   clone. Loom has no switch of its own for either: connecting Weaver to loom is the consent.
10. No test runs loom and Weaver together; the proof of the whole path is the hand check at rollout.
11. Weaver's git routes stop checking the name in the URL, so a rename breaks no clone. This
    changes a rule project 1 shipped.
12. A move onto Weaver is refused while the copy's last sync failed.
13. A repository starts set-up by itself only if loom was configured when it was created. Turning
    loom on later clones nothing; those repositories get the button.
14. A failed clone is retried by itself no more than once in ten minutes, and "Try again" retries now.
