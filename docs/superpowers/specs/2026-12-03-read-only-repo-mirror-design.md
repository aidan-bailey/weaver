---
status: draft
item: ADEVT-24
---

# Read-only repository mirrors

## Intent

Weaver keeps a read-only git copy of every source repository a project uses, and keeps it in
step with upstream. The copy exists so that the code viewer (ADEVT-25) and the assistant's code
access (ADEVT-26) read code from Weaver rather than from GitHub. This item builds the mirror,
its sync, and a visible status. It builds no code browsing.

## Goals

- A catalog repository linked to at least one project is mirrored automatically.
- The mirror follows upstream branches and tags, including force-pushes and deletions.
- Each mirror shows its status: when it last synced, when it last tried, and the error if the
  last try failed. The status appears in the repositories UI and the API.
- A namespace admin's existing "Sync" action also queues a mirror sync, which starts within a minute.

## Non-goals

- Browsing trees, files or commits (ADEVT-25). Reading code from the assistant (ADEVT-26).
- Webhook-driven (push-event) sync. Syncs are periodic, or on demand.
- A per-repository switch to turn mirroring on or off. Linking a repo to a project is the switch.
- Size quotas.

## Anti-goals (a failure even if everything else works)

- Weaver writes to an upstream in any way: a push, a ref update, or anything else.
- A credential lands somewhere it can be read back: argv, the remote URL, a git config file on
  disk, a log line, or a stored error.
- A large clone triggers duplicate concurrent syncs of the same repository.

## Constraints

- **The NATS dispatcher acks with a 30 s wait and up to 3 deliveries** (`api/internal/workers/dispatcher.go`).
  A clone or fetch can run for minutes, so mirror syncs must not run inside a NATS `Task`.
- **GitHub App installation tokens expire after 1 h.** A credential must be minted for each
  sync, never stored with the mirror. This is why Forgejo was rejected (see Approaches).
- `vcs.Normalize` turns every catalog URL into an `https://` URL, and stops at `owner/repo`
  on github.com.
- The worker container has a 512 MB memory limit (`docker-compose.yml`).
- The project's rules apply: times in UTC, `WHERE deleted_at IS NULL` on soft-deletable tables,
  error keys as stable snake_case added to every locale file, a source repository serialized
  only through `toSourceRepoResponse`, wrapped errors, `log.Ctx(ctx)`, and 80% package coverage.
- Adding fields to the source repository response is not a breaking change. Removing or
  renaming fields is.
- **Hosts (owner's decision, 2026-12-03):** the worker may fetch from any host, internal git
  servers included, **except loopback and link-local addresses** (`127.0.0.0/8`, `::1`,
  `169.254.0.0/16`, `fe80::/10`, and IPv4-mapped forms of these). Link-local covers cloud metadata endpoints.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Picked** | **Native bare git mirrors.** The worker keeps one bare repository per mirrored catalog repo on a volume and fetches it with the `git` CLI, using the credential logic `RepoSyncer.resolveToken` already has. | Adds no service and works for generic git hosts too. A fresh token is minted per fetch. ADEVT-25 and ADEVT-26 must build their own small read layer over the bare repos. |
| Rejected | **Forgejo container with pull mirrors.** Weaver creates mirrors through Forgejo's migrate API and reads their status and contents from Forgejo. | Comes with a ready browse API. But Forgejo stores mirror credentials once, at creation, and syncs on its own schedule (10 min at the fastest), so repos that use App tokens fail every sync after the first hour. It is also a heavy extra service with its own admin, users and database, and a second source of truth for access. |
| Rejected | **Forgejo for storage, Weaver drives each sync** and rewrites the remote credentials before every fetch. | Keeps Forgejo's browse API, but relies on fragile, largely undocumented ways of editing credentials, and still costs the extra service. |

The owner picked native mirrors (Agent tab, 2026-12-03). They also picked the scope: **every
catalog repository linked to at least one project is mirrored automatically, and its mirror is
deleted once no project links it or the repository is removed.**

## Design

### Which repositories are mirrored

A repository is *wanted* when it is not soft-deleted and has at least one row in
`project_source_repositories` whose project is not soft-deleted. "Wanted" is computed in SQL and
never stored.

### Storage

- A Compose volume `repomirrors` is mounted read-write in `worker` at `/var/lib/weaver/mirrors`.
  `MIRROR_DIR` names the directory. When `MIRROR_DIR` is unset, the worker does no mirroring, logs
  that at startup, and mirrors stay `pending` (the same as metadata sync without NATS).
- Each mirror is a bare repository at `<MIRROR_DIR>/<source_repository_id>.git`. The path uses the
  ID, never the URL or the name, so a rename never moves it and catalog input never reaches the
  filesystem path.
- **The on-disk contract for ADEVT-25 and ADEVT-26:** a bare repository holding `refs/heads/*` and
  `refs/tags/*` exactly as they are upstream, with `HEAD` a symref to upstream's default branch.
  Those items will mount the volume read-only in `api`, and this item doesn't do that for them.
- The `worker` runtime image adds `git` (`apk add --no-cache git` in `docker/Dockerfile.worker`).

### The git layer: `api/internal/vcs/gitmirror`

This is the only package that runs `git`. It exposes three operations, and nothing in it can
push:

- `Ensure(ctx, dir, url)`: if `dir` doesn't exist, it runs `git init --bare` in a temporary
  sibling directory, then sets `remote.origin.url`, the fetch refspecs `+refs/heads/*:refs/heads/*` and
  `+refs/tags/*:refs/tags/*`, and `remote.origin.pushurl` to an unusable value
  (`no-push://weaver-mirror-is-read-only`). Last, it renames the directory into place, so a crash
  never leaves a half-made mirror at the final path. If the catalog URL has changed, it updates `remote.origin.url`.
  The `git clone --mirror` command is not used, for two reasons: it sets `remote.origin.mirror=true`, which turns a stray
  `git push` into a push of every ref, and its `+refs/*` refspec pulls GitHub's `refs/pull/*`.
- `Fetch(ctx, dir, auth)`: runs `git fetch --prune --prune-tags origin`, then reads upstream's
  default branch with `git ls-remote --symref origin HEAD` and points `HEAD` at it with
  `git symbolic-ref`.
- `Inspect(ctx, dir)`: returns the default branch, its head SHA, the branch count and the size
  on disk (`git count-objects -v`).

Every invocation:

- runs through one internal runner that **allows only these subcommands: `init`, `config`, `fetch`,
  `ls-remote`, `symbolic-ref`, `for-each-ref`, `rev-parse`, `count-objects`**, and returns an
  error for anything else, `push` and `send-pack` included. `TestRunner_RejectsUnlistedSubcommands`
  enforces this;
- sets `GIT_TERMINAL_PROMPT=0` and an empty `credential.helper`, and allows only the `https` and `http`
  protocols (`protocol.allow=never`, `protocol.https.allow=always`, `protocol.http.allow=always`).
  A crafted URL therefore can't reach `file://`, `ext::` or ssh;
- passes a credential only through the environment: `GIT_CONFIG_COUNT` / `GIT_CONFIG_KEY_n` /
  `GIT_CONFIG_VALUE_n` setting `http.extraHeader: Authorization: Basic base64("x-access-token:" + token)`.
  The token never appears in argv, in the URL or in the repository's config file. With a token
  set, `http.followRedirects=false`, so the header is never replayed to another host;
- for each network subcommand (`fetch`, `ls-remote`), resolves the URL's host first and refuses
  with `mirror_host_blocked` if any resolved address is loopback or link-local. It then pins the
  connection to the checked address with `http.curloptResolve=<host>:<port>:<ip>` (git ≥ 2.37;
  Alpine 3.20 ships 2.45), so DNS rebinding can't swap the address between the check and the
  connect. It also sets `http.followRedirects=false` **always**, so a redirect can't bypass the
  check or carry the token to another host. A renamed GitHub repo that only redirects therefore
  fails with `repo_fetch_failed` until its catalog URL is updated;
- runs `git` with its `oom_score_adj` raised to 1000 (through a `/bin/sh -c 'echo 1000 > /proc/self/oom_score_adj; exec git "$@"'`
  wrapper) and `pack.threads=1`. If a huge fetch exhausts the worker's 512 MB, the kernel then kills
  the git child, not the worker and its NATS consumers. The killed fetch is recorded as `repo_fetch_failed`;
- runs under a context timeout, `MIRROR_FETCH_TIMEOUT` (default 10 min), which bounds the whole
  Ensure, Fetch and Inspect sequence for one repository;
- has the token replaced with `***` in any stderr it returns or logs.

### Sync: the worker's `repository.mirror` periodic task

This is a `PeriodicTask` on the existing `Scheduler`, not a NATS `Task`. It runs once a minute.
`Scheduler.execute` runs the function synchronously, so `Run` must return quickly and never wait
on a fetch. Syncs run in a bounded background pool owned by the task (`MIRROR_CONCURRENCY`, default
2). On shutdown the task cancels in-flight fetches and waits for them. The lease below makes it
safe to run more than one worker replica.

Each run:

1. **Prunes** (below). Then it **claims due mirrors**, one claim per free pool slot, oldest attempt
   first. A mirror is due when it is wanted and any of these holds: it has no row yet; it has never
   been attempted; `sync_requested_at > last_attempt_at`; or its last attempt is older than
   `MIRROR_SYNC_INTERVAL` (default 15 min). The claim is a single statement. It upserts the row and,
   only where `lease_until` is null or past, sets `lease_token` to a fresh UUID,
   `lease_until = now() + MIRROR_FETCH_TIMEOUT + 1 min` and `last_attempt_at = now()`. A repo
   another worker holds is skipped. Because `last_attempt_at` is set at claim time, a Sync pressed
   while a fetch is running sets `sync_requested_at` later than it, and the mirror is due again
   once the fetch finishes. The request is never lost.
2. **For each claimed repo, in the pool:** it resolves the credential and runs `Ensure`, then
   `Fetch`, then `Inspect`. It then records the outcome and clears the lease, **in one `UPDATE … WHERE
   lease_token = <ours>`**. If the row is gone or the token has changed, the write is a no-op and is logged.
   - On success: `status = 'ok'`, `last_synced_at` set to now, the error cleared, and the inspected values stored.
   - On failure: `status = 'error'` and `error_key` set. The last good `last_synced_at` and the
     inspected values are kept, because the mirror still holds that last good state.
3. **Pruning** (at the start of each run) deletes the directory and row of every mirror whose repository
   is no longer wanted **and whose lease is null or past**. A mirror being fetched is pruned on a
   later run. It also removes `Ensure` temp directories older than `MIRROR_FETCH_TIMEOUT`.

The credential comes from the logic `RepoSyncer.resolveToken` uses today: the repo's own token,
else an App installation token for an active installation granted to the namespace, else none.
That logic moves into a small shared resolver that metadata sync and mirror sync both call.
Metadata sync's behaviour, including recording App failures on the repo's `sync_status`,
stays the same. A credential failure during a mirror sync is recorded only on the mirror.

The token is sent as Basic `x-access-token:<token>`. GitHub requires that form, and GitLab and
Gitea/Forgejo accept a personal access token with any username. A host that needs a particular
username (Bitbucket's `x-token-auth`, for example) is out of scope. Public repositories on any
host need no token.

Error keys stored in `error_key` follow the same rules as `sync_error`: never renamed, and
translated as `errors.<key>`. The mapping from git's stderr is coarse, by substring:
`Repository not found` / `not found` with HTTP 404 gives `repo_not_found`;
`Authentication failed` / `could not read Username` / HTTP 401 or 403 gives `repo_auth_failed`. A
credential-minting failure gives `repo_app_unavailable` or `repo_rate_limited`, exactly as metadata
sync records it. A timeout gives the new `mirror_timeout`, the host check gives the new
`mirror_host_blocked`, and everything else gives `repo_fetch_failed`.

### Schema: migration `repository_mirrors`

```sql
CREATE TABLE repository_mirrors (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ok', 'error')),
    error_key       TEXT,
    default_branch  TEXT,
    head_sha        TEXT,
    branch_count    INTEGER,
    size_bytes      BIGINT,
    last_synced_at  TIMESTAMPTZ,   -- last success
    last_attempt_at TIMESTAMPTZ,   -- last try, successful or not
    lease_until     TIMESTAMPTZ,
    lease_token     UUID,
    sync_requested_at TIMESTAMPTZ, -- set by the Sync action
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

It is kept apart from `source_repositories.sync_status` because that status describes the GitHub
REST metadata fetch. That fetch can fail while git succeeds, or the reverse, and generic repos
have no metadata at all.

### API

- Every source repository response (namespace catalog and project repositories; work item responses leave it out)
  gains an additive `mirror` field, mapped in `toSourceRepoResponse`:
  `{status: "none"}` when the repository isn't wanted, otherwise
  `{status, error, default_branch, head_sha, branch_count, size_bytes, last_synced_at, last_attempt_at}`,
  where `error` is the stable key (as `sync_error` is), not a translated string. A repository linked
  only through work items, with no project assignment, is not wanted. In practice that can't occur,
  because items link only their project's repositories.
  A wanted repository with no row yet reports `status: "pending"`. (Changed while planning:
  the spec first said `null` for an unwanted repository. Catalog and project responses always
  carry `mirror` now, with `status: "none"` there, and work item responses leave the field out,
  as they already leave out `auth`.) `syncing` is reported while
  `lease_until` is in the future.
- The existing sync action (`POST …/repositories/{id}/sync`, `SourceRepoService.SyncNamespaceRepo`)
  also sets the mirror's `sync_requested_at = now()` when the repository is wanted (upserting the
  row). No new endpoint. Its GitHub-only guard changes:
  - GitHub repo: as today (metadata `pending` and a `repository.sync` event), plus the mirror request.
  - Generic repo that is wanted: the mirror request only. Metadata `sync_status` stays `unsupported`, and no event is published.
  - Generic repo that is not wanted: 400 `repo_sync_unsupported`, as today.

### UI

- A `MirrorStatusBadge` sits beside `SyncStatusBadge` (`web/src/components/repositories/`) in the
  namespace and system catalogs (`RepositoryCatalog`) and on `ProjectRepositoriesPage`. Its states:
  `Mirror pending`, `Syncing`, `Mirrored · <relative time>`, and `Mirror error: <translated key> · last good <time>`.
  A tooltip shows the default branch, a short head SHA, the branch count and the size.
- Strings go into `en.json` and every locale file.

### Configuration

| Variable | Default | Meaning |
|---|---|---|
| `MIRROR_DIR` | unset in the binary; Compose sets `MIRROR_DIR=${MIRROR_DIR-/var/lib/weaver/mirrors}` in `worker` | where mirrors live. Empty or unset disables mirroring, so `MIRROR_DIR=` in `.env` is the opt-out |
| `MIRROR_CONCURRENCY` | `2` | concurrent fetches per worker |
| `MIRROR_SYNC_INTERVAL` | `15m` | how old the last attempt must be before a mirror is fetched again |
| `MIRROR_FETCH_TIMEOUT` | `10m` | the limit on one repository's Ensure, Fetch and Inspect |

### Tests

- `gitmirror`: real `git` against local upstreams. The protocol allow-list is a runner option,
  which tests open to `file`. The tests cover: initial mirror, a new branch, a force-push, a deleted
  branch and tag, a changed default branch, the token absent from argv, config and returned errors,
  a timeout, and the subcommand allow-list.
- The worker task: fake runner and store. The tests cover: claim and lease, a skipped claimed repo,
  success and failure recording (keeping the last good values), credential resolution order, and pruning.
- `repository`: the claim upsert and the wanted query (including soft-deleted projects and repos).
- `handler`: the `mirror` field's null, pending, syncing, ok and error shapes, and the sync endpoint
  marking the mirror pending.
- `web`: Vitest for the badge's state mapping.
- E2E: the GitHub stub serves a fixture repository over git's dumb HTTP protocol. The E2E
  `worker` mounts a system gitconfig at `/etc/gitconfig` that rewrites `https://github.com/` to the
  stub with `url.<stub>/git/.insteadOf`. The runner must not set `GIT_CONFIG_NOSYSTEM`, and the
  stub host must not be loopback or link-local (it is a Compose service, so it isn't). The fixture
  repo is public, so no token goes over the stub's plain http. A spec links the repo to a project
  and waits for `Mirrored`.

### Docs

- `docs/ARCHITECTURE.md`, under Source repositories: mirrors, the on-disk contract, and the
  `repository.mirror` task.
- `api/internal/workers/CLAUDE.md` gets a rule: run `git` only through `gitmirror`, whose runner refuses any
  subcommand outside its allow-list. **Enforced** by `TestRunner_RejectsUnlistedSubcommands`.
- `.env.template` and `MANUAL_INSTALL.md` get the variables. `RELEASE_NOTES.md` says that
  upgrading starts mirroring every project-linked repository into the `repomirrors` volume, and
  that `MIRROR_DIR=` in `.env` opts out.
- The worker image keeps running as root, as it does today, so the volume needs no ownership setup.

## Calls made after the builder check (the owner may overrule)

- The host check uses resolve-then-pin, and redirects are always off.
- The git child is the OOM victim (`oom_score_adj`); the worker's memory limit is not raised.
- Syncs run in a background pool of `MIRROR_CONCURRENCY`, and the periodic run never blocks on a fetch.
- The lease carries a token. Result writes and pruning respect it. A Sync during a fetch is kept through `sync_requested_at`.
- Sync on a generic repo queues only a mirror sync.
- Private generic hosts must accept `x-access-token` with a token as the password.
- git errors map to keys coarsely.
- `MIRROR_DIR=` in `.env` is the opt-out, and the release notes say so.

## Left to the builder

- How the gitmirror runner's interface is cut, and how the shared credential resolver is named.
- The SQL of the wanted query and the claim, provided they keep the guarantees above.
- How the E2E stub builds its fixture repository.
