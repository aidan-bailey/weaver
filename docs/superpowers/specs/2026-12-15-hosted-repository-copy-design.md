---
status: approved
item: ADEVT-1406
---

# Weaver hosts each repository's copy: clone, fetch and push (ADEVT-1406)

The first of four projects (see Order). Full design: a project.

## Intent

Weaver should co-inhabit with GitHub. When the owner does a lot of agent work on a GitHub
repository, often someone else's, GitHub should see none of the agents' activity: no session
branches, no push after every commit, no review traffic. That all happens in Weaver's copy, and
GitHub receives only what the owner chooses to send.

Today the copy is a read-only mirror that every sync overwrites to match GitHub, and loom's
sessions push to GitHub. This project turns the copy into a repository Weaver hosts, like a fork:
it keeps GitHub's branches as last fetched beside its own branches, and serves clone, fetch and
push over HTTP. Loom's `origin` can then be Weaver.

## Decisions (Aidan, 2026-12-15, agent chat)

1. **Why:** shield GitHub from the agents.
2. **Work leaves Weaver through a "Send to GitHub" action**, one branch at a press. It is project 3.
   Until then Weaver still never writes to an upstream.
3. **The fork model** (approved as proposed): two sets of branches in one copy; Weaver's `main`
   is its own and follows GitHub's only while it holds nothing GitHub lacks; merging stays as
   ADEVT-1146 designs it, with `origin` now Weaver; every mirrored repository becomes a fork,
   with no per-repository switch; access by Weaver API key.
4. **The API serves git** (approach A below).
5. **Order:** this project first, and this session builds only it.

## Order

1. **Weaver hosts the copy** (this document).
2. **Loom sets up a workspace by cloning from Weaver.** Loom's repository; its own item.
3. **Send to GitHub.** Built: [its design](2026-12-17-send-to-github-design.md).
4. **Ahead and diverged shown in the UI**, and refusing to unlink or delete a repository with unsent work.

## Goals

- `git clone`, `git fetch` and `git push` work against `<BASE_URL>/git/<repository id>/<name>.git`
  with a Weaver API key as the password.
- A push creates, moves, force-moves and deletes Weaver's branches (`refs/heads/*`), and nothing else.
- A sync from GitHub never overwrites or deletes pushed work.
- A repository nobody pushes to behaves exactly as today: its branches follow GitHub's,
  force-pushes and deletions included.
- Existing mirrors convert in place at their next sync, with no re-clone.
- A workspace that still pushes to GitHub keeps working: its branches reach Weaver's copy by the
  sync, as today.
- Repository responses carry the clone URL, and the Repositories UI shows it to copy.

## Non-goals

- Weaver pushing to GitHub (project 3). `allowedSubcommands` gains nothing that writes to a remote.
- Loom cloning or registering a workspace by itself (project 2). Hand setup is under Loom, by hand.
- Showing ahead or diverged, or resolving a diverged branch in Weaver (project 4). A session merges
  GitHub's branch in.
- Pushing tags. Tags come from GitHub only, as today.
- Repositories with no upstream.
- SSH, git LFS, the dumb HTTP protocol, and pushing with a login token (JWT).
- Branch protection beyond the rules under What a push may change.
- Advancing a pull request's head at the moment of the push. `pull_requests.heads` still polls
  every `MIRROR_POLL_INTERVAL`.

## Anti-goals

- A sync deletes or rewinds a branch that holds work GitHub lacks.
- A push changes GitHub's branches as Weaver keeps them (`refs/upstream/*`), or a tag.
- Weaver writes to an upstream in any way.
- A credential reaches the server log, a stored error, git's argv or a config file on disk.
- Unlinking or deleting a repository silently deletes work that exists nowhere else.
- Someone who can't read a repository learns from the git routes that it exists.

## Constraints

- **The API is the second writer of the mirrors.** The worker's sync and a push can touch the same
  branch at once, so every ref the sync moves under `refs/heads/` is moved by compare-and-swap.
- **Readers see only `refs/heads/*` and `refs/tags/*`** (`gitmirror.Reader`, `codeintel.Git`,
  `pull_requests.heads`, `loom.merges`). Anything kept elsewhere is invisible to them, and what
  they read becomes Weaver's branches, which is what pull requests need.
- **The API and nginx cut a request at 120 s** (`api/cmd/server/main.go`, `docker/nginx.conf`), and
  nginx caps a body at 55 MB. The global `middleware.BodyLimit` may be raised only per route with
  `middleware.MaxBodySize` (`api/CLAUDE.md`).
- **`middleware.Auth` reads only `Bearer`, and checks an API key's permission by HTTP method.** Git
  sends Basic auth, and a fetch is a `POST`, so the git routes need their own authentication.
- **The API container has 512 MB** (`docker-compose.yml`), and git's `pack-objects` runs in it for a clone.
- **Run git only through `api/internal/vcs/gitmirror`**, with a fixed subcommand allowlist per
  runner (`api/CLAUDE.md`, `api/internal/workers/CLAUDE.md`).
- **The server log never stores a header other than `User-Agent`** (`api/internal/middleware/CLAUDE.md`).
- **The API and worker containers both run as root**, so files either writes are readable and
  writable by the other, and readable by Serena (uid 10001) under the usual umask.
- **Fresco's compose is vendored** (`modules/weaver.nix`), so the API's mount change needs a
  re-sync there by hand.
- An old worker on a new-layout mirror is harmless: the fetch refspec lives in the mirror's
  config, so it fetches into `refs/upstream/*` and moves nothing else. A new API over a mirror
  not yet converted must refuse a push: an old-layout fetch would prune the pushed branch.

## Approaches

Picked by the owner: **A**.

| | Approach | Trade-off |
|---|---|---|
| **A, picked** | **The API serves git.** Routes under `/git/` run `git upload-pack` and `git receive-pack` on the copy; the API's mount becomes read-write. | Reuses the API's keys, access rule, log and nginx route, and adds no container. The API becomes a second writer, and long transfers need their own timeouts and caps. |
| B | A separate git service in its own container, as Serena is. | A fault in the push path can't touch the API. Needs its own key check, a second nginx upstream and a new container in every install, E2E and fresco. |
| C | The worker serves git. | Keeps one writer. The worker has no HTTP listener, auth or middleware, and a push would share its 512 MB with fetches. |
| Dropped | Forgejo or Gitea as the host | Rejected in ADEVT-24; a second source of truth for access. |
| Dropped | SSH | Needs key management Weaver lacks. |

Within A, my call: start the two git commands directly with `--stateless-rpc`, through a third
`gitmirror` runner, as Gitea and GitLab do, not `git http-backend` through `net/http/cgi`. The
direct form keeps what the other runners have (a two-entry allowlist, a built-from-scratch
environment, process-group kill at the deadline, a concurrency cap) and can't serve the dumb
protocol. Its cost is handling a few protocol details ourselves (under The git routes).

## Design

### 1. The copy's layout

`<MIRROR_DIR>/<source_repository_id>.git`, bare, as today, holding:

| Refs | What | Who writes |
|---|---|---|
| `refs/upstream/heads/*` | GitHub's branches as last fetched | the sync's fetch only |
| `refs/weaver/followed/*` | per branch, the upstream tip Weaver's branch was last judged against | the sync's follow step only |
| `refs/heads/*` | Weaver's branches | pushes, and the sync's follow step |
| `refs/tags/*` | GitHub's tags, pruned as today | the sync's fetch only |
| `HEAD` | a symref to Weaver's branch named as upstream's default | the sync |

- The fetch refspecs become `+refs/heads/*:refs/upstream/heads/*` and `+refs/tags/*:refs/tags/*`,
  still fetched with `--prune --prune-tags`.
- A file `weaver-layout` in the mirror's directory, holding `2`, marks a copy in this layout. The
  worker writes it last when it creates or converts a mirror. The API refuses a push (not a clone
  or fetch) to a mirror without it: 409, `mirror_not_ready`.
- The code names (`gitmirror`, `MIRROR_*`, `repository_mirrors`, `mirror` in responses) stay.

**Converting an existing mirror** (`Mirror.Ensure`, whenever a mirror's directory has no
`weaver-layout`; today it returns early for an existing directory):

1. if the stored fetch refspec is still the old `+refs/heads/*:refs/heads/*`, copy every
   `refs/heads/X` to `refs/upstream/heads/X` and to `refs/weaver/followed/X`;
2. set the new refspecs;
3. write `weaver-layout`.

A run cut short at any step is finished by the next one: the missing file is the trigger, and
step 1 is skipped once the refspec is new, so it never overwrites what a new-layout fetch stored.
No push can land in between, since a push needs the file. Seeding `refs/weaver/followed` from the
branches makes the first follow step see every branch as untouched. A new mirror (`initBare`) gets
the new refspecs and the file before it is renamed into place.

### 2. The sync's follow step

`Mirror.Fetch` fetches, then reads `refs/weaver/followed/*` (**O**, the upstream tip each branch
was last judged against), `refs/upstream/heads/*` (**U**) and `refs/heads/*` (**L**). It points
`HEAD` at upstream's default branch as today, after the creates below, and only when Weaver has
that branch. For each branch name in O or U:

| Upstream (U) | Weaver's branch (L) | Action |
|---|---|---|
| exists, and O is missing (new upstream) | missing | create L at U |
| exists | missing, O exists | nothing: it was deleted in Weaver |
| exists | equals U | nothing |
| exists | equals O (untouched since the last sync) | move L to U, a forced move included |
| exists | an ancestor of U (`merge-base --is-ancestor`) | move L to U |
| exists | anything else (ahead or diverged) | nothing |
| missing, O exists (deleted upstream) | equals O | delete L |
| missing, O exists | anything else | nothing |

- Every create, move and delete is `git update-ref <ref> <new> <old>` (`-d <ref> <old>` for a
  delete, and the all-zero ID as `<old>` for a create, which asserts the branch is absent), so it
  fails, changing nothing, if a push moved the branch after the read. A lost race is logged at
  debug and skipped; the next sync decides again.
- **O is durable** (found in Task 2's review, 2026-12-15: the first design read O from
  `refs/upstream/heads/*` before the fetch, so a sync that failed between its fetch and its
  follow step lost O, and a new, deleted or force-pushed upstream branch was then never followed).
  After a branch is judged and its write, if any, succeeded or lost a race, the step sets
  `refs/weaver/followed/<branch>` to U, or deletes it when U is missing. A branch whose write
  failed for another reason keeps its old value, so the next sync judges it again. A sync cut
  short anywhere therefore loses nothing: the branches it didn't reach still have their O.
- A name GitHub newly creates that Weaver already has (O missing, L exists) is judged by the
  "equals U", "ancestor" and "anything else" rows.
- **The default branch always exists.** If Weaver has no branch named as upstream's default (it
  was deleted in Weaver before upstream made it the default), the follow step creates it at U
  whatever O says, so `HEAD` never points at nothing. `fallbackHead` keeps its role for an
  upstream that reports no default.
- A branch that only Weaver has (a session's) is in neither O nor U, so the sync never touches it.
- Reading the refs failing fails the sync with the fetch's error handling (the last good state is
  kept). One branch's write failing for another reason than a lost race (Weaver has `feat` and
  upstream creates `feat/x`, which git can't hold together) is logged as a warning and skipped, so
  one branch never fails every sync of its repository.
- The fetcher's `allowedSubcommands` gains `update-ref`, `merge-base` and `rev-list` (for 4). None
  writes to a remote. The runner's comment and `api/internal/workers/CLAUDE.md`'s rule say so.

### 3. The git routes

Outside `/api/v1`, mounted on the API's router:

| Route | Runs |
|---|---|
| `GET /git/{repoId}/{name}.git/info/refs?service=git-upload-pack` or `git-receive-pack` | the service's ref advertisement |
| `POST /git/{repoId}/{name}.git/git-upload-pack` | `git upload-pack --stateless-rpc` |
| `POST /git/{repoId}/{name}.git/git-receive-pack` | `git receive-pack --stateless-rpc` |

- `{repoId}` is the repository's UUID and names the directory. `{name}` must equal the
  repository's `name`, so a clone lands in a directory of that name; a mismatch is a 404
  (**changed 2026-12-16 by project 2, ADEVT-1406: any name ending in `.git` is accepted and only
  `{repoId}` identifies the repository, so a rename breaks no clone; `clone_url` still carries the
  current name**). Any
  other path or `service` under `/git/` is a 404, and an `info/refs` without `service` (the dumb
  protocol) is a 403.
- **Layering:** `handler.GitHandler` → `service.GitService` (authentication, access, readiness) →
  `gitmirror.Server` (the processes). The handler streams the request body to git's stdin and
  git's stdout to the response.
- **Protocol details the handler owns:**
  - `info/refs` runs the service with `--stateless-rpc --advertise-refs` (the same two
    subcommands; the allowlist stays at two). For protocol v0 and v1 the handler writes the
    `# service=git-<service>` pkt-line and a flush before git's output; for v2 it writes neither.
  - The `Git-Protocol` request header goes to git as `GIT_PROTOCOL` only when it matches
    `^[a-z0-9=:]{1,64}$`.
  - A request body with `Content-Encoding: gzip` is decompressed, and the body cap applies to the
    decompressed bytes.
  - Responses carry the `application/x-git-<service>-advertisement` or `-result` content type and
    `Cache-Control: no-cache`.
- **The serving runner** (`gitmirror.Server`, a third runner): its allowlist is `upload-pack` and
  `receive-pack`. Its environment is built from scratch as the fetcher's is, with no token and no
  network use, and with this configuration through `GIT_CONFIG_*`:
  - `core.hooksPath=/dev/null`: no hook in a mirror ever runs;
  - `receive.hideRefs=refs/` then `receive.hideRefs=!refs/heads/`, in that order (a later entry
    overrides an earlier one): a push can change `refs/heads/*` and no other ref, whether
    `refs/upstream/*`, a tag, `refs/notes/*` or a made-up namespace. A test with real git pins this;
  - `receive.denyDeleteCurrent=refuse`: the default branch can't be deleted (git applies it to
    `HEAD`'s branch in a bare repository too, though its docs say "non-bare"; the test pins it);
  - `receive.autogc=false` and `receive.maxInputSize=<the push cap>`. `receive.fsckObjects` stays
    off, git's default and the fetch's: a strict check could refuse history GitHub accepted;
  - `pack.threads=1` and a `pack.windowMemory` that fits the container;
  - `uploadpack.allowFilter=true`.

  `upload-pack` gets `uploadpack.hideRefs=refs/weaver` (the follow step's bookkeeping) and shows
  the rest, on purpose: a client can fetch GitHub's branches as `refs/upstream/heads/*` (a plain
  clone doesn't take them), which is how a session merges GitHub's `main` into a diverged branch.

  Git is started under the fetcher's `oomWrapper`, so the kernel kills git before the API, and its
  process group is killed at the deadline or when the client goes away. stderr goes to the log,
  never to the client.
- **Limits** (`config.MirrorConfig`, with `.env.template` entries):
  `MIRROR_SERVE_TIMEOUT` (30m; the handler lifts the server's read and write deadlines to it with
  `http.ResponseController`, as the SSE routes lift the write deadline through the same middleware
  chain), `MIRROR_SERVE_CONCURRENCY` (2 git processes per API, to fit 512 MB; beyond that 503
  with `Retry-After`), `MIRROR_PUSH_MAX_BYTES` (1 GiB; the receive route's `middleware.MaxBodySize`
  and `receive.maxInputSize`). The upload route's body cap is 32 MiB.
- **A push that can't be stored.** A full disk fails inside git, which reports it to the client
  and leaves the refs alone. A mirror directory the API can't write (a mount still `:ro`) is
  checked before git starts and answers 503 in plain text naming the read-only mount; the API
  also logs it once at startup.
- **nginx** (`docker/nginx.conf`): a `location` for `^/git/<uuid>/` proxying to the API with
  `proxy_http_version 1.1`, `proxy_request_buffering off`, `proxy_buffering off`, the `/api/`
  location's forwarding headers, the push cap as `client_max_body_size`, and the serve timeout
  as `proxy_read_timeout` and `proxy_send_timeout`. The pattern needs the UUID, so a namespace whose slug is `git` keeps its pages.
  `web/vite.config.ts` proxies `/git` in dev.
- **Compose** (`docker-compose.yml`, `docker-compose.e2e.yml`): the API's `repomirrors` mount loses `:ro`.

### 4. Authentication and access

- **Who authenticates:** `GitService`, not `middleware.Auth`. The handler passes it the
  `Authorization` header, and it calls the `ValidateAPIKey` that `middleware.Auth` uses.
- **Credentials:** `Authorization: Basic`, any username, a user API key (`wvk_…`) as the password;
  `Bearer wvk_…` is taken too. No header, a malformed one, an unknown or expired key, a JWT and a
  system key (`wvks_`) all answer 401 with `WWW-Authenticate: Basic realm="Weaver"`, so git asks
  its credential helper.
- **Rate limit:** only a request that presents a credential which then fails counts, per
  `clientIP`, at the auth limiter's rate (`cfg.AuthRateLimit`, `cfg.AuthRateBurst`); over it, 429.
  Git's first request always comes without credentials, so that 401 never counts.
  `middleware.RateLimit` counts every request, so this needs a failure-only use of the same
  per-address bucket.
- **A key's permissions:** clone and fetch need any valid key, read-only included, though they
  `POST`. A push needs `info.HasPermission(http.MethodPost)`: a write key, or the empty set, which
  is full access.
- **Read access** is `resolveRepoAccess` unchanged: a system admin, a namespace member, or a
  non-customer member of a project the repository is assigned to. Anyone else gets a bare 404.
- **Push access** is the rule memory writes use (`MemoryService.writeAllowed`), moved into
  `api/internal/service/repo_access.go` and shared: a system admin, a namespace member, or a
  project owner, admin or member. A project viewer, and a read-only key, get 403 on
  `git-receive-pack` (both its `info/refs` and its `POST`), with a plain-text reason.
- **Readiness**, after access, as the code routes answer it but in plain text: 503 when
  `MIRROR_DIR` is unset; 409 when the repository isn't mirrored (no project uses it) or has never
  synced; 409 for a push to a mirror without `weaver-layout`.
- **The server log** gets each git request through `middleware.Logging` like any route (`repoId`
  and `name` are already safe path parameters). Nothing new is stored.

### 5. Never deleting unsent work

`MirrorTask.prune` removes the mirror of a repository no project uses, or that was deleted. It now
skips a mirror that holds commits GitHub lacks, leaving its directory and row, and logs it at info
once per run. The test is one command, `git rev-list -n 1 --branches --not --glob=refs/upstream/heads/*`:
any output means some branch of Weaver's reaches a commit no upstream branch does.

- An unlinked repository's kept copy is not served (the routes answer "not mirrored"); linking it
  to a project again brings it back with its work.
- A deleted repository's kept copy stays on the volume until someone removes it by hand. Refusing
  the unlink or delete with a warning is project 4's.
- A mirror with no such commits is pruned as today.

### 6. The clone URL

- `toSourceRepoResponse` gains `clone_url`: `<BASE_URL>/git/<id>/<name>.git` with the name
  path-escaped, on the responses that carry `mirror` (catalog and project, not work item), or
  `null` when mirroring is off. Adding a field is not a breaking change. Project 2's loom can match a
  workspace's remote against it.
- The Repositories UI (`web/src/components/repositories/`) shows the clone URL with a copy button
  where it shows a repository's mirror status, with one line saying the password is an API key.
  Strings go in every locale file.

### 7. Loom, by hand, until project 2

*Replaced by project 2's design (`2026-12-16-loom-clones-from-weaver-design.md`, built under
ADEVT-1406 and, for loom's half, ADEVT-1552): loom clones from Weaver by itself, a button moves a
workspace's origin both ways, loom's memory sync names the repository by the ID in the URL, and the
git routes no longer check the name. What follows is the plan as it stood before.*

Nothing in loom changes here. To move a workspace onto Weaver by hand: clone from the clone URL
(or `git remote set-url origin <clone URL>` in an existing checkout), and give git the API key
through a credential helper. Loom's push on commit, its fetch before a session and its land then
use Weaver as `origin` unchanged.

Known gap: loom's memory sync finds a workspace's Weaver repository by comparing the checkout's
remotes with the repositories' upstream URLs (`memsync/mapping.go` in loom). A checkout whose only
remote is Weaver matches nothing, so its memory sync stops until project 2, unless the checkout
keeps a second remote with the GitHub URL. The docs say so.

### 8. Rules and docs

- `api/CLAUDE.md`: the git rule gains the serving runner (its allowlist is exactly the two
  commands; the API writes a mirror only through `receive-pack`), with the tests below as its
  **Enforced**.
- `api/internal/workers/CLAUDE.md`: the allowlist rule names the three additions and why none
  writes to a remote; the sync moves `refs/heads/*` only by compare-and-swap.
- `docs/ARCHITECTURE.md`: "Read-only mirrors" becomes the hosted copy (layout, follow step, git
  routes, access, the prune rule), and the sentences that say the API never writes are corrected.
- `docs/claude/`: a guide for changing the git routes or the follow step, listed in `INDEX.md`, if
  the rules need more than three lines.
- `.env.template`, `README_DEV.md` where they describe the mirror, and `docker/Dockerfile.api`'s comment.

## Tests

- **`gitmirror`, with real git over `file://` upstreams as today:**
  - the follow step, one case per row of its table, plus a compare-and-swap that loses to a
    concurrent move;
  - converting an old-layout mirror, and finishing a conversion cut short after each step;
  - the default branch created when Weaver lacks it;
  - a session-only branch surviving a sync that prunes upstream branches;
  - the own-work test, true and false;
  - the serving runner refusing any subcommand but its two.
- **Handler tests through an `httptest.Server` driven by the real `git` client** (the entry point
  a client hits): clone, fetch and push of a new branch, a fast-forward, a forced move and a
  delete; protocol v2; a gzip request body; then the refusals: no credentials (401 and the
  header), a bad key, a system key, a non-member (404), a read-only key and a viewer pushing
  (403), a push to `refs/upstream/…`, to a tag and to `refs/notes/x`, deleting the default branch,
  a mirror without `weaver-layout`, an unmirrored repository, `MIRROR_DIR` unset, a mirror
  directory that can't be written, a `{name}` that doesn't match (replaced 2026-12-16: any name is accepted), a body over the cap, the
  concurrency cap's 503, and the rate limit (a run of bad keys reaches 429; credential-less
  requests never do). A fetch of `refs/upstream/heads/*` succeeds.
- **Service tests** for the access matrix with mocks, and the shared write rule still passing
  memory's tests.
- **Worker:** `prune` skips a mirror with own work and removes one without.
- **`TestLogging_NeverStoresSecrets`** extended with a Basic header on a git route.
- **E2E, one spec in the Docker stack:** clone the fixture repository with an API key, push a
  branch, see it in `GET /repositories/{id}/branches`, request a sync, and see the branch still
  there with the upstream's branches unchanged. Existing pull request and mirror specs pass
  unchanged, which proves a workspace still pushing to the upstream keeps working.

## Rollout

- Deploy the API and worker together. Each mirror converts at its next sync (within
  `MIRROR_SYNC_INTERVAL`); until then it serves clones and refuses pushes.
- Fresco: re-sync the vendored compose so the API's mirror mount is read-write.
- Going back to an older build is safe for reads, but an old API can't serve git, and nothing
  prunes `refs/upstream/*`.

## Left to the builder

- Whether the follow step batches its writes (`update-ref --stdin`) or runs one per changed branch.
- The exact `pack.windowMemory`, and whether upload-pack needs further limits to fit 512 MB.
- Where on the Repositories UI the clone URL sits, and its wording.
- Log wording and levels beyond the rules above.
- Whether the docs need a new guide or fit in the rules.

## My calls, for the owner to check

1. The clone URL is `/git/<repository id>/<name>.git`, by ID because a name isn't unique in a namespace.
2. Pushes may change branches only. Tags stay GitHub's.
3. Force-moves and deletes of Weaver's branches are allowed; only the default branch can't be deleted.
4. A branch deleted in Weaver stays deleted while GitHub still has it.
5. Cleanup keeps any copy holding commits GitHub lacks, even for a deleted repository (section 5).
6. Clone and fetch work with a read-only key; a push needs a write key and the memory-write roles.
7. The limits: 30 minutes a request, 2 git processes at once, 1 GiB a push.
8. A minimal clone-URL display ships here, since nothing else shows the URL.
9. A client can fetch GitHub's branches from Weaver as `refs/upstream/heads/*`.
10. Pushed objects get no strict check (`receive.fsckObjects` off), as fetched ones get none.
