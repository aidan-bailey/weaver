# Architecture

How Weaver's pieces fit. These are facts; the rules for changing each piece are in its
`CLAUDE.md` (`api/CLAUDE.md`, `mcp/CLAUDE.md`, `web/CLAUDE.md`, `test/e2e/CLAUDE.md`).

## Repository layout

A monorepo with a Go REST API and worker (`api/`), a React frontend (`web/`), a stdio MCP
server (`mcp/`), a Claude Desktop MCP bundle (`mcpb/`), Playwright E2E tests (`test/e2e/`)
and the repo's own developer tools (`tools/`, the CLAUDE.md lint). `api/`, `mcp/` and
`tools/` are separate Go modules, each with its own go.mod (`api/go.mod`, `mcp/go.mod`, `tools/go.mod`).

## Go API (`api/`)

Module `github.com/aidan-bailey/weaver` builds two binaries: `api/cmd/server` (HTTP API) and
`api/cmd/worker` (async jobs). Internal packages depend in the direction
`handler → service → repository`.

```
api/internal/
  config/       — Env-based configuration
  database/     — DB connection + migration runner (golang-migrate, applied with Up on startup)
    migrations/ — Numbered SQL files (000001_*.up.sql / *.down.sql)
  handler/      — HTTP handlers (chi router), DTOs, request/response parsing
  middleware/   — Auth (JWT + API key), CORS, logging, rate limit, etc.
  model/        — Domain structs + error sentinels (ErrNotFound, ErrForbidden, ErrConflict, ErrValidation, ErrInvalidTransition)
  repository/   — SQL queries implementing service interfaces
  service/      — Business logic, RBAC authorization
  storage/      — Storage interface + S3 implementation (MinIO client; the stack runs Silo)
  workers/      — NATS JetStream dispatcher, scheduler and task handlers for cmd/worker
  serverlog/    — Server activity log: the capture pipeline, its sinks, the resolver, the NATS stream and the worker's consumer
  i18n/         — Server-side translations (email subjects and bodies)
```

Migrations run automatically on API startup. `-migrate-only` runs them and exits, for init
containers and CI: `cd api && go run ./cmd/server -migrate-only` (what `make migrate` runs,
with `.env` sourced), or `/bin/weaver -migrate-only` on the built API image.

### Async events: API → NATS JetStream → worker

- Services take a `service.EventPublisher` via `SetPublisher` (wired in `api/cmd/server/main.go`)
  and publish to the JetStream stream `WEAVER` on subject `weaver.<name>`.
- If `NATS_URL` is unset, the server falls back to `workers.NoopPublisher`. Every API call
  still succeeds, but no notifications, emails or search indexing happen.
- The worker's `Dispatcher` (`api/internal/workers/dispatcher.go`) queue-subscribes each
  registered `Task` to `weaver.<Task.Name()>`: manual ack, 30 s ack wait, at most 3
  deliveries. A task that returns an error is nak'd and redelivered.
- The `Scheduler` runs `PeriodicTask`s on intervals (`stats.summarize`, `sla.monitor`,
  `oncall.rotation`, `token.cleanup`, `repository.refresh`, `repository.mirror`,
  `repository.code_graph`, `repository.sends` and
  `pull_requests.heads` when `MIRROR_DIR` is set, `repository.pulls` when `MIRROR_DIR` is set and
  `PULL_SYNC_INTERVAL` is not 0, `loom.merges` when loom and `MIRROR_DIR` are both
  set, `loom.workspaces` when loom is configured, `repository.issues` and `repository.ci` (always scheduled; each asks its sync setting before
  every claim), `item_check.run` (always scheduled; it asks the item checks switch before every claim),
  `push.feed` (always scheduled; it claims every due wait, whether or not its user has a device, and
  reads `feature_assistant_waiting` before claiming chat verdicts), and
  `memory.ingest` and `memory.curate` when Graphiti is configured, plus `memory.embed` when
  `OLLAMA_URL` is also set).

### Semantic search

Embeddings are stored in Postgres with pgvector (`pgvector/pgvector:pg16`) and computed with
Ollama. Ollama only runs under the compose profiles `semantic-search` and `graphiti`; `make
dev-services` enables `semantic-search`. Indexing goes through the `embed.index` / `embed.delete` events
(`api/internal/service/embed_publish.go`) and is gated by the semantic-search system setting,
read through `FeatureFlagCache` (60 s TTL, so a toggled setting takes up to a minute to bite).
The server probes Ollama in the background, and search falls back to full-text search when
Ollama is unavailable.

`GET /api/v1/search` (`api/internal/handler/search.go`) takes `q`, `entity_type`
(comma-separated), `project`, `namespace` and `limit` (max 100), and answers with an `fts` and a
`semantic` section; `semantic.available` is false when the setting is off, and `semantic.status`
is `error` when the embedding call failed. Full-text search covers only work items, teams, queues,
milestones and, only when `entity_type` names `github_issue`, the copied GitHub issues of the
caller's non-customer projects (title, body, and a number written `214`, `#214`, `repo#214` or
`owner/repo#214`): a request without the type must return none, because an installed MCP server's
`find_items` sends none and would put strangers' titles in front of an agent
(`TestSearch_NoEntityTypeReturnsNoGitHubIssue`). The semantic index holds no issues, but also
holds projects, comments and attachments. `project` (a
key) scopes every type but `project`, whose rows stay global for the palette. `namespace` (a
slug) narrows every type to the caller's memberships there, through `SearchFilter.ProjectIDs`,
and `project` then resolves inside it. A scope that resolves to nothing is a 403, never an
unscoped search. Every result carries a web `url` built from `BASE_URL`; work items, comments
and attachments in a project where the caller is a customer link to `/support/N`.
The web asks for every type, `github_issue` included (`SEARCH_ENTITY_TYPES`,
`web/src/utils/searchRequest.ts`), in the command palette and the `@` dialog
(`web/src/components/ui/MentionSearchModal.tsx`). `@` inserts an issue as `[weaver#214](<path>)`,
with no title (`issueMentionLink`, `web/src/utils/issueSearch.ts`): under the project being written
in when that uses the repository, else under the result's. It is only a link in the text, and links
no issue to an item.

### Source repositories

Namespaces keep a catalog of source repositories (`source_repositories`). Projects choose
which catalog repositories they use (`project_source_repositories`), and work items link to
0..* of their project's repositories (`work_item_source_repositories`). The pieces:

- `api/internal/vcs` normalizes URLs, accepting GitHub shorthand `owner/repo`, and picks the provider: `github` for github.com,
  `generic` (never synced) otherwise. `api/internal/vcs/github` fetches metadata from the
  GitHub REST API.
- Registering a repository, changing its token or asking for a refresh marks it `pending`
  and publishes `repository.sync` with only its ID.
- The worker's `RepoSyncTask` picks a repository's credential, fetches, and records
  `sync_status`, `sync_error` (an `errors.*` key) and `last_synced_at`. The credential is the
  repository's own token (decrypted with `crypto.Encryptor`), else an installation token for an
  `active` GitHub App installation granted to its namespace on the account that owns it, else none.
- The GitHub App is optional (`GITHUB_APP_*`). `api/internal/vcs/github/app` signs the App JWT,
  caches 1-hour installation tokens in memory per process, and lists installations and their
  repositories. Installations (`github_installations`) and the namespaces a system admin grants
  them to (`namespace_github_installations`) are refreshed from `GET /app/installations` by
  `GitHubAppService.Reconcile`, from System Settings → Integrations and at the start of each
  `repository.refresh` run. `GITHUB_API_URL` points the App client and the metadata provider at
  the API (the E2E stub in tests).
  Not-found, auth and rate-limit failures are recorded and acknowledged. Other failures are
  recorded and redelivered.
- `repository.refresh` re-syncs up to 50 GitHub repositories every `REPO_SYNC_INTERVAL`
  (default 1h): those synced more than 24 h ago, or pending for over 10 minutes. It stops at
  the first rate limit.
- Without NATS, repositories stay `pending`.
- The default namespace's catalog is managed from System Settings → Repositories, and other
  namespaces' from Namespace Settings → Repositories.

#### Hosted copies (mirrors)

The worker keeps a bare git copy of every catalog repository linked to at least one project, and
the API serves it over HTTP, so a copy is a fork Weaver hosts: GitHub's branches as last fetched
beside Weaver's own, which clients push to (designs:
`docs/superpowers/specs/2026-12-03-read-only-repo-mirror-design.md`, the mirror and its readers,
and `docs/superpowers/specs/2026-12-15-hosted-repository-copy-design.md`, the hosting). The code
names (`gitmirror`, `MIRROR_*`, `repository_mirrors`, `mirror` in responses) predate the hosting
and stay.

- "Wanted" is computed, never stored: not deleted and assigned to a non-deleted project in the
  repository's own namespace (`mirrorWantedSQL`, `api/internal/repository/repo_mirror.go`).
  `repository_mirrors` holds one row per mirror: status, error key, last sync and attempt, head
  facts, and a lease.
- `api/internal/vcs/gitmirror` is the only code that runs `git`, through four runners, each with
  its own subcommand allowlist. The fetcher's allows only `init`, `config`, `fetch`, `ls-remote`,
  `symbolic-ref`, `for-each-ref`, `rev-parse`, `count-objects`, `update-ref`, `merge-base` and
  `rev-list`: the last three only move or compare the copy's own refs, and none writes to a
  remote. Weaver writes to an upstream's git only in a send: one branch, the commit that was
  confirmed, as a fast-forward or a new branch, never a force, a deletion or a tag, and only when a
  namespace owner or admin presses Send to GitHub or for an open pull request's own head branch.
  The fourth runner, whose allowlist holds only `push`, does that (see Send to GitHub below), and
  the fetcher never can. (Weaver's other write to GitHub is the pull request calls of
  `github.PullsClient`, see Pull requests.) Each mirror's push URL stays unusable (`no-push://`):
  a send names the upstream's URL itself, so that URL is never read or changed. Tokens
  travel only in `GIT_CONFIG_*` environment variables (an `http.extraHeader`), and are scrubbed
  from errors. Before git connects, the upstream host (after `insteadOf`) must not resolve to a
  loopback, link-local or unspecified address, and the checked address is pinned with
  `http.curloptResolve`. Redirects are off; a 3xx on a URL without `.git` (GitLab's answer) is
  retried once with `.git` appended, and the mirror keeps that URL. At the fetch deadline the
  runner kills git's whole process group, and a transfer under 1 KB/s for a minute aborts.
- **On-disk layout.** `<MIRROR_DIR>/<source_repository_id>.git`, bare, holding:

  | Refs | What | Who writes |
  |---|---|---|
  | `refs/upstream/heads/*` | upstream's branches as last fetched | the sync's fetch only |
  | `refs/weaver/followed/*` | per branch, the upstream tip Weaver's branch was last judged against (**O**) | the sync's follow step only |
  | `refs/heads/*` | Weaver's branches | pushes, and the sync's follow step |
  | `refs/tags/*` | upstream's tags, pruned as upstream prunes them | the sync's fetch only |
  | `HEAD` | a symref to Weaver's branch named as upstream's default | the sync |

  The readers (`gitmirror.Reader`, `codeintel.Git`, `pull_requests.heads`, `loom.merges`) see only
  `refs/heads/*` and `refs/tags/*`, so what they read is Weaver's branches. The fetch refspecs are
  `+refs/heads/*:refs/upstream/heads/*` and `+refs/tags/*:refs/tags/*`, fetched with `--prune
  --prune-tags`. A file `weaver-layout` holding `2` in the mirror's directory (`gitmirror.LayoutFile`)
  marks a copy in this layout.
- **Conversion.** `Mirror.Ensure` converts a mirror whose directory has no `weaver-layout`, in
  place and without a re-clone: if the stored fetch refspec is still the old
  `+refs/heads/*:refs/heads/*`, it copies every `refs/heads/X` to `refs/upstream/heads/X` and
  `refs/weaver/followed/X`; it sets the new refspecs; it writes `weaver-layout` last. The missing
  file is the trigger and the copy runs only while the refspec is old, so a run cut short is
  finished by the next one without overwriting what a new-layout fetch stored. A new mirror is
  built with the new refspecs and the file before it is renamed into place.
- **The follow step** (`Mirror.Fetch`, `api/internal/vcs/gitmirror/follow.go`) runs after the
  fetch. For each branch name in O (`refs/weaver/followed/*`) or in U (`refs/upstream/heads/*`),
  it judges Weaver's branch L (`refs/heads/*`):
  - U exists and L is missing: create L at U when O is missing (a new upstream branch) or the
    branch is upstream's default; else nothing, because the branch was deleted in Weaver;
  - L equals U: nothing. L equals O (untouched since the last sync), or is an ancestor of U
    (`merge-base --is-ancestor`): move L to U, a forced move included. Anything else (ahead of
    U or diverged): nothing;
  - U is missing and L equals O (deleted upstream): delete L; otherwise nothing.

  A branch only Weaver has is in neither O nor U, so the sync never touches it. Every create,
  move and delete is `git update-ref <ref> <new> <old>` (the all-zero ID as `<old>` for a create),
  so it changes nothing if a push moved the branch after the sync read it: a lost race is
  skipped at debug level and the next sync decides again, and a push is therefore the second
  writer the sync tolerates. A single branch's write that fails for another reason (Weaver has
  `feat` and upstream creates `feat/x`, which git cannot hold together) is skipped with a
  warning and retried next sync; it does not fail the sync. O is durable: after a branch is
  judged and its write succeeded, was not needed or lost a race, the step sets its O to U (or
  deletes it when U is missing), so a sync cut short anywhere loses nothing; the clients never
  see O (`uploadpack.hideRefs=refs/weaver`). `HEAD` is pointed at upstream's default branch
  after the creates, and only at a branch Weaver has, else it stays where it was.
- **Git routes** (`api/internal/handler/git.go`, outside `/api/v1`):
  `GET /git/{repoId}/{name}.git/info/refs?service=git-upload-pack|git-receive-pack`, and
  `POST …/git-upload-pack` and `POST …/git-receive-pack`. `{repoId}` is the repository's UUID and
  `{name}` is any name ending in `.git`, not compared with the repository's (any other path or
  service is 404; `info/refs` without `service`, the dumb protocol, is 403). `handler.GitHandler` → `service.GitService` (authentication,
  access, readiness) → `gitmirror.Server`, the third runner, which starts `git upload-pack` and
  `git receive-pack` with `--stateless-rpc` and nothing else, under the fetcher's `oomWrapper`, with
  the process group killed at the deadline or when the client goes away. Its environment is built
  from scratch with no token, and `GIT_CONFIG_*` carries `core.hooksPath=/dev/null`,
  `receive.hideRefs=refs/` then `!refs/heads/` (a push can change `refs/heads/*` and no other
  ref), `receive.denyDeleteCurrent=refuse` (the default branch cannot be deleted),
  `receive.autogc=false`, `receive.maxInputSize`, `pack.threads=1`, `pack.windowMemory`,
  `uploadpack.allowFilter` and `uploadpack.hideRefs=refs/weaver`. A client can still fetch
  upstream's branches as `refs/upstream/heads/*`, which is how a session merges them in; a plain
  clone does not take them. The handler adds the `# service=` pkt-line for protocol v0 and v1 (not
  v2), passes a `Git-Protocol` header to git only when it is `^[a-z0-9=:]{1,64}$`, decompresses a
  gzip body under the body cap, and sends `Cache-Control: no-cache`. Errors are plain text.
- **Git limits** (`MirrorConfig`, `api/internal/config/mirror.go`): `MIRROR_SERVE_TIMEOUT`
  (30 m; the handler lifts the server's read and write deadlines to it), `MIRROR_SERVE_CONCURRENCY`
  (2 git processes per API, to fit the container's 512 MB; beyond that 503 with `Retry-After`) and
  `MIRROR_PUSH_MAX_BYTES` (1 GiB; the receive route's body cap and `receive.maxInputSize`). The
  upload route's body cap is 32 MiB. nginx proxies `^/git/<uuid>/` unbuffered, with
  `client_max_body_size 0` (no cap) and the serve timeout as its read and send timeouts; the
  pattern needs the UUID, so a namespace whose slug is `git` keeps its pages. A push to a mirror
  directory the API cannot write (a mount still `:ro`) answers 503 before git starts, and the API
  logs that once at startup.
- **The name in the URL is not checked.** `GitService.Open` identifies the repository by `{repoId}`
  alone, so a clone URL keeps working after the repository is renamed; `{name}` only has to be a
  non-empty name ending in `.git` (`TestGit_AnyNameIsAccepted`). Git still names a clone's
  directory after it, which is why `clone_url` carries the current name.
- **Git authentication and access.** `GitService` authenticates, not `middleware.Auth` (which reads
  only `Bearer` and judges an API key's permission by HTTP method, and a fetch is a `POST`): `Basic`
  with any username and a user API key (`wvk_…`) as the password, or `Bearer wvk_…`. A missing,
  malformed, unknown or expired key, a JWT and a system key (`wvks_`) are 401 with
  `WWW-Authenticate: Basic realm="Weaver"`; a key lookup that failed (the database unreachable) is
  a plain-text 503 with no challenge. Only a request that presents a credential that is then
  refused counts against the rate limit (`middleware.FailureLimiter`, per `clientIP`, at
  `cfg.AuthRateLimit` and `cfg.AuthRateBurst`; over it, 429), because git's first request always
  comes without one; a `Basic` header that holds no credential (not base64, no colon) and a failed
  lookup do not count. Each check holds its token while it runs, so requests checked together share
  the burst; a request that finds every token held waits for a check to end (until its context does)
  rather than being refused, so good keys sent at once are all served, burst at a time, and only one
  that finds the tokens spent gets 429. Read access is `resolveRepoAccess`, as for the code routes;
  anyone else gets a bare 404. A clone or fetch needs any valid key, a read-only one included. A
  push needs a key with write permission (`info.HasPermission(http.MethodPost)`) and the memory
  write rule (`resolveRepoWriteAccess`, `api/internal/service/repo_access.go`: a system admin, a
  namespace member, or a project owner, admin or member); a project viewer or a read-only key gets
  403 on both `receive-pack` routes. An agent user's key (see Agent users below) fetches what its
  memberships let it read and is refused a push in `GitService.Open`, with a 403 whatever the key's
  permissions. After access, readiness: 503 when `MIRROR_DIR` is unset, 409
  when the repository is not mirrored or has never synced, and 409 for a push to a mirror without
  `weaver-layout` (plain text, with no error key), since an old-layout fetch would prune a pushed
  branch.
- **Never deleting pushed work.** `MirrorTask.prune` skips a mirror that holds commits no upstream
  branch has (`Mirror.HasOwnWork`: `git rev-list -n 1 --branches --not --glob=refs/upstream/heads/*`
  prints something), leaving its directory and row and logging it once per run at info. A mirror
  without `weaver-layout` holds no own work. An unlinked repository's kept copy is not served (the
  routes answer "not mirrored") and comes back with its work when it is linked again; a deleted
  repository's stays on the volume until someone removes it by hand.
- **Loom and the copy.** Loom cloning from the copy and moving a workspace's origin between the
  copy and GitHub: Weaver's half is built (design:
  `docs/superpowers/specs/2026-12-16-loom-clones-from-weaver-design.md`; it is under
  Loom agent sessions below), and loom's half is ADEVT-1552 in loom's repository, not yet built. **Not built
  yet** (the hosting design's section 7 and its order): ahead and diverged shown on lists, and
  refusing to unlink or delete a repository that holds unsent work.
- **Send to GitHub** (design: `docs/superpowers/specs/2026-12-17-send-to-github-design.md`).
  Weaver's branch can hold commits GitHub lacks, and a namespace owner or admin sends one branch
  at a time; an open pull request's own head branch is also sent, without a press (below). A
  request only records a row; the worker pushes it. The steps and traps are in
  `docs/claude/changing-the-hosted-copy.md`.
  - **A branch's state.** For a branch `b`, Weaver's tip is `refs/heads/b` and GitHub's, as last
    synced, is `refs/upstream/heads/b`. The relation is `new` (GitHub has no `b`), `ahead`
    (GitHub's tip is an ancestor of Weaver's: a send fast-forwards it), `same`, `behind` (Weaver's
    tip is an ancestor of GitHub's: the next sync moves it) or `diverged` (each holds commits the
    other lacks: refused; a session merges GitHub's branch in first).
  - **Who may send.** A system admin, or an owner or admin of the repository's namespace
    (`model.NamespaceRoleOwner`, `model.NamespaceRoleAdmin`), signed in with a browser session
    (`AuthInfo.KeyType` is empty). A user's `wvk_` key and a system key are refused with 403
    `send_requires_sign_in`, which is what keeps an agent, whose key is often its owner's, from
    sending; that holds only because `POST /api/v1/auth/refresh` and `POST /api/v1/auth/change-password`
    (both answer with a session token) answer 403 to a key, so no route turns a key into its own
    user's session token. A system admin's read-write key is the exception: it can still create or
    reset an account through the admin API and sign in as it
    ([guide](claude/changing-the-hosted-copy.md)). Anyone who may read the repository's code may
    read the state. The press is the only caller-checked way to a send: a pull request's own
    branch is requested without a caller (next bullet), and no other branch, the base included,
    moves without a press.
  - **Routes** (`api/internal/handler/repo_send.go`, `api/internal/service/repo_send.go`), beside
    the code routes, keyed by repository ID and outside the namespace middleware.
    `GET /api/v1/repositories/{repoId}/send?branch=<name>` answers the state: `branch`, `commit`,
    `upstream_commit` (null for `new`), `relation`, `ahead`, `behind`, `commits` (the commits a
    send would add, newest first, at most 50, with `commits_truncated`), `synced_at` (the copy's
    last successful sync), `may_send`, `blocked` and `send` (the branch's latest send). `blocked`
    is null when a send can be requested now, else the first applying key of
    `send_provider_unsupported`, `send_not_synced`, `send_no_credential`, `send_in_progress`,
    `send_diverged` and `send_nothing_to_send`. A repository that is not a GitHub one, or whose
    copy is not synced, answers 200 with `blocked` set and the branch echoed (`commit`,
    `upstream_commit` and `relation` null, `ahead` and `behind` 0, `commits` empty); `may_send`
    is still the caller's real answer. A branch Weaver lacks is 404
    `send_branch_not_found`, and with `MIRROR_DIR` unset both routes answer 503
    `mirror_unavailable`. `send.detail` (GitHub's own words for a refusal) is returned only to a
    caller who may send.
    `POST /api/v1/repositories/{repoId}/send` takes `{branch, commit, upstream_commit}`, the
    commits the caller saw (`upstream_commit` null when GitHub had no such branch), and answers
    202 with the send, its `requested_by` read back after the row is created. It refuses, in this
    order: an API key (403 `send_requires_sign_in`), a caller who is not an owner or admin (the
    existing 403 or 404), a repository that is not GitHub's (409 `send_provider_unsupported`), a
    copy that is missing, not in the fork layout or never synced (409 `send_not_synced`), no token
    and no active granted App installation (409 `send_no_credential`), a send of the branch
    already pending or sending (409 `send_in_progress`), a branch that moved
    (409 `send_branch_moved`), a GitHub branch that differs from `upstream_commit`
    (409 `send_upstream_moved`), and a relation other than `ahead` or `new` (409 `send_diverged`
    or `send_nothing_to_send`). The state and the request share one computation
    (`RepoSendService.compute`), so they cannot disagree about a relation or a block. The reads
    the state needs (`BranchTips`, `AheadBehind`, `NewBranchCommits`) are in
    `api/internal/vcs/gitmirror/reader_send.go`.
  - **The record** (migration `000121_repository_sends`, `api/internal/repository/repo_send.go`):
    `repository_sends` holds one row per request: repository (`ON DELETE CASCADE`), branch, the
    commit confirmed, `expected_upstream` (GitHub's tip as confirmed, null for a new branch),
    `state` (`pending`, `sending`, `sent` or `failed`), `error_key`, `detail`, `requested_by`
    (`SET NULL`), `pull_request_id` (`SET NULL`, migration `000127`: the pull request a send was
    requested for, null on a press), the request, start and finish times (UTC), `attempts` and
    `lease_until`. A partial unique index (`repository_sends_one_active`) on repository and branch where the state
    is `pending` or `sending` makes one send of a branch at a time a database fact: two presses
    that race are one 202 and one 409 `send_in_progress`. Rows are never deleted except with their
    repository; the page shows only a branch's latest.
  - **A pull request's own branch** (`RepoSendService.RequestForPullRequest`,
    `api/internal/service/repo_send.go`). The worker's pull sync and Try again (see Pull requests) ask for a send
    of an open pull request's head branch at its stored head. It checks no caller (no sign-in, no
    owner or admin) and records the pull request's author as `requested_by`, but keeps every other
    refusal of the press: `send_provider_unsupported`, `send_not_synced` and `send_no_credential`
    as they are, a branch missing or not at the stored head as `send_branch_moved`, and a relation
    other than `ahead` or `new` as `send_diverged` or `send_nothing_to_send`. A send of the branch
    already pending or sending is not an error: it answers no send. A head branch that is the pull
    request's base or the repository's default branch is refused with `pull_request_already_on_base`,
    so this path never pushes a base. `Relation` (also Merge's
    check of the base) and `LatestSend` read the same computation and the branch's latest send. The row
    carries `pull_request_id`, and a finished send that has one asks for a pull sync.
  - **The worker task** `repository.sends` (`workers.SendTask`, `api/internal/workers/repo_send.go`)
    is a `PeriodicTask` that runs every 15 s when `MIRROR_DIR` is set. Its `Fn` claims and returns;
    the pushes run in the task's own pool of two, apart from the sync's pool, so a backlog of syncs
    cannot hold up a press, and `Shutdown` cancels them and records nothing. A claim is one
    statement with `FOR UPDATE SKIP LOCKED` that takes the oldest row that is `pending`, or
    `sending` with an expired lease, and sets `attempts + 1` and a lease of the push timeout plus a
    minute. The row's `attempts` value identifies the claim: a result is written only where the row
    is still `sending` with the `attempts` the claim returned, so the table has no token column.
    One push's timeout is `MIRROR_FETCH_TIMEOUT`. A send whose worker died is claimed again
    after its lease expires, at most three claims in all, and a row found expired after the third
    is failed with `send_failed`. No other failure is retried: the owner presses again.
  - **The failure keys** a send ends in (`failed`, with `error_key`; texts in `errors.<key>` in
    every locale file): `send_no_credential`, `send_provider_unsupported` (the repository
    stopped being a GitHub one after the press), `repo_auth_failed` (GitHub refused the credential
    on the read that precedes the push, or a stored token fails to decrypt,
    `api/internal/workers/repo_credentials.go`), `send_no_write_access` (GitHub refused it on the push),
    `send_upstream_moved`, `send_branch_moved`, `send_branch_protected` and `send_refused`
    (GitHub rejected the ref; `detail` holds its `remote:` lines), `send_timeout`,
    `mirror_host_blocked`, `repo_not_found` (also a repository that is gone), `repo_rate_limited` and
    `repo_app_unavailable` (as the sync names them, from minting an App installation's token) and
    `send_failed` (anything else, a row abandoned after three claims, and a failure to mint that
    token that the sync would call `repo_fetch_failed`, whose text promises a retry a send never
    gets).
  - **The code page and pull request page** (`web/src/components/repositories/SendToGitHubButton.tsx`,
    `web/src/components/repositories/SendToGitHubDialog.tsx`,
    `web/src/components/pullRequests/PullRequestSendNotice.tsx`; the
    dialog's logic is in `web/src/utils/repoSend.ts`, the state and the request in
    `web/src/hooks/useRepoSend.ts`). The button sits beside the branch switcher when the repository
    is a GitHub one, a branch (not a tag or a commit) is shown and `may_send` is true, and it
    always opens the dialog, which says what can happen. While a send is pending or sending the
    dialog re-reads the state every 2 s. A branch that is `same`, `behind` or `diverged` shows that
    relation's text even when another reason, such as a missing credential, also blocks it. A
    pull request merged before merges went through GitHub (no `github_number`) shows a notice with
    the same button for its base branch only once its merge is in Weaver's base
    (`landed_in_base`) and the base is `ahead` or `new` (`showPullRequestSendNotice`); one merged
    on GitHub shows none.
- `repository.mirror` (`workers.MirrorTask`) is a `PeriodicTask` that runs every
  `MIRROR_POLL_INTERVAL`, not a NATS task, because a clone outlasts the dispatcher's 30 s ack wait.
  Each run prunes unwanted, unleased mirrors and orphan directories. It then claims due mirrors
  into a background pool of `MIRROR_CONCURRENCY` and returns without waiting; each pool goroutine
  then claims the next due mirror itself until none is due. A mirror is due
  when it has never been tried, a sync was requested since its last attempt (the repository's
  Sync route, or a loom session of the repository reporting a new pushed head), or its last attempt
  is older than `MIRROR_SYNC_INTERVAL`; requested syncs are claimed first. A claim is a lease (`lease_token`,
  `lease_until = now + MIRROR_FETCH_TIMEOUT + 1m`). The result is written only while the
  token still holds, and a failure keeps the last good state. Credentials come from the same
  `workers.RepoCredentials` metadata sync uses.
- The API annotates catalog and project responses with `mirror` (`none` when no project
  links the repository, else `pending`, `syncing`, `ok` or `error`). Work item responses
  leave it out. Sync (`POST …/repositories/{id}/sync`) also requests a mirror sync, and on a
  generic repository that is all it does. The same responses carry `clone_url`,
  `<BASE_URL>/git/<id>/<name>.git` with the name path-escaped, or `null` when mirroring is off
  (`toSourceRepoResponse`); the Repositories UI shows it with a copy button
  (`web/src/components/repositories/CloneUrl.tsx`).
- **API read path** (`api/internal/service/repo_code.go`, `api/internal/handler/repo_code.go`):
  `GET /api/v1/repositories/{repoId}/branches` (branches and tags, with `truncated` when a list was capped), `/tree`, `/file` and `/search` read a mirror
  through `gitmirror.Reader`, outside the namespace middleware (`repositories` is a reserved
  namespace slug). A caller sees a repository if they are a system admin, a namespace member of
  any role, or a member (any role but `customer`) of a non-deleted project in its namespace that
  it is assigned to; anyone else, a system key and a deleted repository get 404. Answers are 409
  `repo_not_mirrored`/`mirror_not_ready` until its first successful sync (a mirror that synced
  once is still served from that sync when it is now `error` or `syncing`), and 503
  `mirror_unavailable` when `MIRROR_DIR` is unset. Every response carries `ref`, `commit` and `synced_at`.
- **Comparing two revisions** (`GET /api/v1/repositories/{repoId}/compare?base=&head=`, the
  pull requests' diff): `base` (default: the default branch) and `head` (required) each take a
  branch or tag name or a full commit hash (`gitmirror.Reader.ResolveRev`), and a hash reads after
  its branch was deleted and pruned while a kept branch reaches it (one it was merged into with a
  merge commit or a fast-forward); gc may prune a commit no ref reaches. It answers:
  - `base` and `head` as `{ref, commit}` (`ref` "" for a hash), and `merge_base`;
  - the `commits` in `head ^base`, newest first, at most 250 (`commits_truncated`);
  - the `files` of the diff from the merge base to head, in loom's diff shape (`{path, old_path,
    status, binary, added, removed, hunks, omitted}`) and limits (1 MiB of kept lines, 5,000 hunk
    lines a file, 2,000 bytes a line; `omitted` is `lines` or `budget`), at most 3,000 files
    (`files_truncated`).

  `Reader.Diff` reads the patch under an 8 MiB cap. When it hits the cap, the files the patch didn't
  read whole come from `diff --raw --numstat -z`, with exact counts and `omitted: budget`; when that
  call times out or the reader is busy, the answer keeps only the files the patch read whole, with
  `files_truncated`. Two
  revisions with no common history answer 409 `no_merge_base`; access and readiness are as for
  `/tree`.
- The reader's allowlist (`readAllowed`, `api/internal/vcs/gitmirror/reader.go`) is `for-each-ref`,
  `rev-parse`, `symbolic-ref`, `ls-tree`, `cat-file`, `grep`, `rev-list`, `diff` and `merge-base`,
  separate from the fetcher's, so it can neither write nor reach the network. `readRunner.run`
  refuses, among a subcommand's arguments before `--` (`--end-of-options` included, since `git diff`
  looks for `--no-index` past it), those in `readRefusedOptions`: `rev-list --output` and
  `diff --output` (each writes a file), and `diff --no-index` and `diff -O<file>` (each reads a file
  outside the mirror). Its git runs with a minimal environment (no token,
  no `insteadOf`), a 10 s deadline per call (`Reader.Export`'s read of a commit's contents, through
  `readRunner.stream`, has its caller's deadline instead) and at most 8 concurrent git processes per API
  (`mirror_busy` beyond that). The API container therefore needs `git` and a mount of
  the worker's mirrors, which it writes only through a push over the git routes.
- Compose mounts the `repomirrors` volume in `worker` (read-write) and `api` (also read-write, for pushes) and sets
  `MIRROR_DIR` in both. `MIRROR_DIR=` (empty) in `.env` turns mirroring and the API read path
  off. E2E points `https://github.com/` and `https://git.weaver-e2e.test/` at the GitHub stub's
  git fixture through `/etc/gitconfig` (`test/e2e/fixtures/git/`).

#### Pull requests

Weaver's own pull requests over a session's branch, read from the mirror (design:
`docs/superpowers/specs/2026-12-15-pull-requests-design.md`). For a GitHub repository each has a GitHub
pull request behind it: the worker sends the branch, opens the GitHub pull request, keeps its head up
to date and mirrors its state, and Merge merges that one on GitHub (design:
`docs/superpowers/specs/2026-12-18-github-pull-requests-design.md`, whose last section lists what the
build changed; this section is current). A pull request merged before that has no `github_number`:
loom's land through its session merged it (design:
`docs/superpowers/specs/2026-12-15-merge-pull-request-through-land-design.md`).

- **Tables** (migration `000107`): `pull_requests` (state `open`, `closed` or `merged`; head and
  base branch; the stored `opened_commit`, `head_commit` and `merge_base`; `branch_deleted_at`;
  the opening `session_id`, which is `SET NULL` when the session row goes; `landed_commit` and
  `merged_at`, set by a merge), `pull_request_work_items` (the linked items; `session_item` marks
  the opening session's item, which stays unremovable once the session row is gone),
  `pull_request_comments` (soft-deleted) and `pull_request_events` (the timeline: `opened`,
  `edited`, `closed`, `reopened`, `item_linked`, `item_unlinked`, `pushed`, `branch_deleted`,
  `merged`, `github_opened` with metadata `number` and `adopted`). `merged`, `closed` and `reopened`
  carry metadata `via`, `weaver` or `github`, and an event the worker records has no actor.
  `landed_commit` is GitHub's merge commit for a merge made through GitHub (the head, for one
  recorded merged because its head was on GitHub's base already); a row merged the old way holds the
  reviewed head and has no `github_number`. A merged row with no number is one of two kinds, the
  old way's or the open step's landed check (`landedOnGitHub`, which records `landed_commit` as
  the head and never creates a GitHub pull request), and the two places that ask (the compare's
  `landed_in_base` and the Send notice) treat every merged row without a number alike. `SetMerged` takes an open or a closed row, since GitHub can merge a pull request Weaver
  holds closed (it clears `closed_at` and `closed_by`), and takes the merge time, so a merge read
  from GitHub keeps GitHub's `merged_at`. A pull request's number is per repository: `source_repositories.pull_request_counter`
  is bumped in the insert's transaction. One open pull request per session (a partial unique
  index). An item's Activity records `pull_request_linked` and `pull_request_unlinked`.
- **GitHub state** (migration `000127_pull_request_github`). `pull_requests` also holds, all
  nullable unless said: `github_number` and `github_url`, set once when the GitHub pull request is
  created or adopted (a partial unique index on the repository and the number); `github_head`,
  `github_mergeable`, `github_mergeable_state` (null while GitHub has not computed them) and
  `github_checked_base` (GitHub's base tip when the two were read, so a moved base makes them
  stale), `github_updated_at` (GitHub's `updated_at` of the state last applied) and
  `github_synced_at`; and the failure of the last step toward GitHub: `github_error_key`,
  `github_error_detail` (`NOT NULL`, `''` for none; GitHub's words), `github_error_head` (the stored
  head when it failed, so "the head moved since" compares two columns), `github_attempts` (`NOT NULL`,
  0) and `github_next_attempt_at`. `github_pull_syncs` has one row per repository, shaped as
  `github_ci_syncs` is: status (`pending`, `ok`, `error`), error key, the change feed's ETag
  (`list_etag`), the sync, attempt and request times and a lease.
- **Routes** sit under `/api/v1/{namespace}/projects/{projectKey}/pull-requests` (`PullRequestHandler`,
  `PullRequestService`, `PullRequestRepository`): the project's list (cursor-paged by ID, filtered by
  state and repository), open, get, patch, close and reopen, `merge`, comments, `items` links, and
  `…/{repoId}/{number}/compare` and `/events`, and `POST …/{repoId}/{number}/github/retry` (below). The item side is `items/{itemNumber}/pull-requests` and
  its `/sessions` (the sessions the Open dialog offers). Reads need a project role; writes need
  more than viewer; a system API key is refused. A repository is always rendered as `{id, name,
  full_name}` (`pullRequestRepoResponse`), never as `model.SourceRepo`. One route is outside the
  project path: `POST /api/v1/user/agent-pull-request` (`OpenForAgentSession`) opens a pull request
  for the session the calling agent's own API key belongs to (a login, a system key or the key of an
  ended session gets 404 `agent_env_session_not_found`; 201 when it opened one, 200 with
  `already_open` when one was open), and the item's agent-session view carries that session's
  `pull_request`.
- **Merge** (`POST …/{repoId}/{number}/merge`, `PullRequestService.Merge`) takes a required body
  `{"head"}`, the commit the person reviewed, and merges the pull request on GitHub at that commit:
  `PUT …/pulls/{n}/merge` with `sha` the head, `merge_method` `merge` and the title
  `[KEY-N] Merge branch '<head branch>'`, where `KEY-N` is the session item's display ID, else the
  first linked item's, else the title has no prefix (`mergeCommitTitle`; the subject is what
  `loom.merges` finds). It needs no live session and never calls loom. **Who:** a signed-in project
  owner, admin or member, or a system admin. An API key of any kind (`AuthInfo.KeyType` not empty)
  is refused first, 403 `pull_request_merge_requires_sign_in`, as Send refuses one, so an agent
  cannot merge its own pull request (the handler reads and checks the body `{"head"}` before the
  service, so a missing or malformed body is 400 whoever sends it, and the 403 is for a well-formed
  request); this holds only while no route turns a key into a session
  (guide: `docs/claude/changing-the-hosted-copy.md`). **Checks, in order:** already merged answers
  200 unchanged; closed is 409 `pull_request_closed`; no stored head is 409
  `pull_request_not_in_mirror`; a `head` other than the stored one is 409 `pull_request_head_moved`;
  with mirroring or the GitHub client off, 503 `mirror_unavailable`; no `github_number` is 409
  `pull_request_not_on_github`, its `reason` param the stored error key, else
  `send_provider_unsupported` for a repository that is not GitHub's, else `pending`; Weaver's base
  branch `ahead` of, `new` against or `diverged` from GitHub's is 409 `pull_request_base_ahead`
  (Weaver's base could not follow the merge; the text says to send the base). **Then GitHub:** one
  read of the pull request (one that gets no answer, a timeout, a network error or a 5xx, is 503
  `pull_request_github_unconfirmed`: nothing was merged). Merged there: this press records it (a repeat press after a lost answer
  is safe). Closed there: 409 `pull_request_closed`. Its head not `head`: 409
  `pull_request_head_moved`. Then the merge, sent and recorded detached from the browser's request
  (`context.WithoutCancel`), so a client that goes away cannot leave GitHub merged and Weaver open.
  A refusal from the merge (405 or 422, or 409) is followed by one more read, and a pull request
  found merged is recorded, so two presses at once both answer merged. **GitHub's answers:** 200
  with a merge commit is recorded; 405 or 422 is 409 `pull_request_not_mergeable` with GitHub's
  message as `detail`; 409 is `pull_request_head_moved`; a 403 that is not a rate limit is 409
  `pull_request_github_forbidden` with the accepted permissions as `detail`; 401 is 409
  `repo_auth_failed`; 404 or 410 is 409 `repo_not_found`; a rate limit is 503 `repo_rate_limited`; no
  credential is 409 `send_no_credential`; an App credential that cannot be had (the installation gone
  or suspended, the App's own credentials refused) is 409 `repo_app_unavailable`, since nothing was
  sent; a timeout, a network error or a 5xx on the merge itself, or a 200 or a merged
  pull request without a merge commit, is 503 `pull_request_merge_unconfirmed` (whether the merge went
  through is unknown, and a merge commit is never guessed); the same failures on the read before it
  are `pull_request_github_unconfirmed`. Every failed GitHub call requests a pull sync, so the page's picture is fresh and the
  worker records an unconfirmed merge that went through. **Recording** is `SetMerged` with GitHub's
  merge commit and time and one `merged` event (`commit`, `head`, `base`, `via: weaver`); only the call
  whose `SetMerged` recorded it moves the items, then a mirror sync is requested so Weaver's base
  follows GitHub's. The answer is `{"data": <pull request + "land": null + "item_moves">}`; `land`
  stays so no client breaks on a missing key.
- **The merge moves the linked items** (`mergedItemMover.move` in
  `api/internal/service/pull_request_item_moves.go`), only in the call whose `SetMerged` recorded the
  merge, so an already merged pull request, a lost race and a refused or unconfirmed GitHub merge move
  nothing. A Weaver merge moves them as the merging user with `RunTransitionActions` set, its entries
  under the `request` trigger. The worker's pull sync moves a merge it reads from GitHub (and one
  recorded because the head was on GitHub's base already) through the same mover, as the system key
  `github-pull-requests` (`systemMergeActor`), without `RunTransitionActions`, its entries under the
  `schedule` trigger; the run whose `SetMerged` recorded it logs one `pull_request.github_mirror`
  entry, as for each close, reopen or blocked reopen it applies from GitHub, and moves the items even when
  its context ends after the record. The worker builds its `WorkItemService` with the SLA tracking
  for these moves. Each linked item (the session's and any hand-linked one) runs on a workflow
  (`ItemWorkflowResolver`); when that workflow's `merged_status` is set and the item is not in it
  already, the merge moves the item there through `WorkItemService.UpdateWithWarnings`. The
  transition's actions of a Weaver merge run under the trigger engine's unchanged rules: for the
  merging person when they are the item's assignee, else a `transition_action_not_assignee` warning
  and no action. An item with no workflow, a workflow with no
  merged status and an item already there get no entry. The move never fails the merge: the answer
  carries `item_moves`, always an array, of `{"item", "status", "status_name", "moved", "reason",
  "warnings"}`, where `status_name` (left out when unknown) is the status's display name in the
  item's workflow, or the status's own name when the status has no display name, and `reason` is
  `no_transition` for a status the workflow does not allow from the item's, the work item service's
  error key (`sub_items_incomplete` for a done status over open sub-items) or `failed`, and
  `warnings` is the move's `WorkItemWarning`s. Each move or failure also files a
  `pull_request.item_move` server log entry (ids, the status and the error key, no item text).
- **The page's GitHub side** (`PullRequestHeader`, `PullRequestGitHubNotice`; the choices are
  `githubNotice`, `mergeBlock`, `pullRequestPollMs` and `githubFailureText` in
  `web/src/utils/pullRequests.ts`). The header links to the GitHub pull request through
  `safeLinkHref`, with Weaver's own link text, and the lists show its number beside Weaver's. An
  open pull request shows at most one notice under the header: the stored error (its
  `errors.<key>` text, then GitHub's `detail` as a separate plain-text child, and Try again for a
  writer), the branch on its way to GitHub (`sending`, or `head_pending` when GitHub's head is not
  the stored one), a conflict (`mergeable_state` `dirty`) or a block (`blocked`). Merge is disabled
  with a tooltip when the pull request is not in the mirror, not a GitHub repository's, has no
  GitHub number yet or GitHub's head is not the stored head; a conflict or a block leaves it on,
  because the copy may be stale and GitHub's answer to the press is the truth. While the page waits
  for the worker (the two progress notices, or a GitHub number with `mergeable` null) it refetches
  every 5 s. The merge dialog says GitHub merges the head into the base.
- **The page's merge can close the session** (`MergePullRequestModal`, `PullRequestPage.merge`). The
  dialog offers a tick, "Close the agent session after merging", while the pull request's session is
  live (`mergeCloseChoice` in `web/src/utils/pullRequests.ts`): on, unless loom reports a head for the
  session other than the commit the dialog lands, when it is off and says closing deletes those commits
  unless pushed. The dialog hands the tick to the page with the confirm. The page awaits the merge,
  and only after it succeeds, with the tick on, closes the session item's session through
  `useCloseAgents` (the one close every control uses, so a dock showing the session moves on when it
  ends), reading the item before the merge is awaited. A close that fails shows "Merged. Couldn't close
  the agent session: ...", except `agent_session_gone` and `agent_session_not_found`, which mean the
  merge's own transition already ended it; a merge that fails closes nothing. This is a web-side
  sequence of two requests: the API's merge does not close the session.
- **Open** stores the session's branch as the head branch and the mirror's default branch (else the
  catalog's) as the base, and requests a mirror sync. If the mirror already has the branch it stores
  the tip as `opened_commit` and `head_commit`, with the merge base; otherwise those stay null and the
  page says the branch has not reached the mirror. It then requests a pull sync (below), which gets
  the branch and the GitHub pull request made. Open itself never calls GitHub, so a GitHub outage or a
  missing permission never fails it.
- **`pull_requests.heads`** (`PullRequestHeadsService.Advance`, `api/cmd/worker/main.go`) is a `PeriodicTask` that runs when
  `MIRROR_DIR` is set, every `MIRROR_POLL_INTERVAL`. For each open pull request it resolves the head
  branch in the mirror: a moved tip stores the new `head_commit` and `merge_base` and records
  `pushed`; an unchanged tip with no stored `merge_base` (the base was missing when the head was
  stored) gets the one it reads, with no event; a missing branch sets `branch_deleted_at` and records
  `branch_deleted` once. Every write
  is conditional on the row still being open and holding the commit it read. A busy or unreadable
  mirror skips its repository. Closed pull requests are not followed. A recorded new head requests a
  pull sync of its repository, so the head reaches GitHub without waiting an interval.
- **The GitHub client** (`github.PullsClient`, `api/internal/vcs/github/pulls.go`) is the only
  client that writes to GitHub, and it sends exactly: `GET` and `POST` `/repos/{o}/{r}/pulls` (list,
  create), `GET` and `PATCH` `/pulls/{n}` (read; close, reopen, retitle) and `PUT` `/pulls/{n}/merge`
  (`TestPullsClient_SendsOnlyListedRequests`). It refuses an empty token before sending, so it never
  spends the anonymous quota, and never follows a redirect on a write, since Go would turn a 301 for
  a renamed repository into a `GET` that reads as success (`TestPullsClient_WritesNeverFollowARedirect`).
  GitHub's `message` is carried bounded to 500 characters and scrubbed of the token. Errors map as
  the other clients' do (`vcs.ErrNotFound` for a 404 or 410, `ErrAuth`, `ErrRateLimited`), plus
  `ErrPullsForbidden` for a 403 that is not a rate limit (carrying `X-Accepted-GitHub-Permissions`),
  `ErrPullNotMergeable` for a merge's 405 or 422, `ErrPullHeadMoved` for a merge's 409 and
  `ErrPullRefused` for a create's or patch's 422. Both binaries call it with the repository's own
  credential, else its App installation's (`workers.RepoCredentials`): the API for Merge, Close,
  Reopen and edit, which answer a press in the same request (`github.RepoPulls`, wired in
  `api/cmd/server/main.go`), and the worker for the sync. A credential needs **Pull requests: Read
  and write** to open, close and retitle, and **Contents: Read and write** to push and merge; one
  without the first fails with `pull_request_github_forbidden`.
- **`repository.pulls`** (`workers.PullSyncTask`, `api/internal/workers/pull_sync.go`; the rules are
  `PullRequestGitHubService` in `api/internal/service/pull_request_github.go` and
  `api/internal/service/pull_request_github_mirror.go`) gets each open pull request of a GitHub repository with a
  credential onto GitHub and reads GitHub's state back. It is built as `repository.ci` is: a
  `PeriodicTask` every `PULL_SYNC_POLL_INTERVAL` (5 s) that claims due repositories into a pool of
  `PULL_SYNC_CONCURRENCY` (2) and returns, each goroutine claiming the next itself. Nothing is
  scheduled without `MIRROR_DIR`, or when `PULL_SYNC_INTERVAL` is 0 (default 1 m, 15 s to 24 h;
  `PULL_SYNC_TIMEOUT` 2 m bounds one sync; `api/internal/config/pull_sync.go`). There is no admin
  setting.
  - **The claim** (`GitHubPullSyncRepository.ClaimDue`, one statement over `github_pull_syncs`): a
    wanted GitHub repository with no live lease that has an open pull request, or one with a GitHub
    number closed within `model.PullSyncClosedWindow` (30 days, so a reopen on GitHub is seen and a
    repository whose pull requests are all long closed stops being polled), and that was never
    attempted, was asked for since its last attempt, or was last attempted before the interval ago;
    asked-for ones come first. The lease outlasts the timeout by a minute, and the result (status,
    error key, the change feed's ETag) is written only while the lease token holds, so a lost lease,
    or a shutdown, records nothing. `RequestSync` marks repositories to be claimed at once; Open, a
    new stored head, a finished send that carries a `pull_request_id`, every failed GitHub call of
    Merge, Close, Reopen and edit, a Weaver record that failed after GitHub took the change, and Try
    again all ask. A repository that is not GitHub's is never claimed. A repository without a
    credential sends nothing: its open pull requests with no number store `send_no_credential`
    (`CredentialFailed`) and the sync is ok. A credential that cannot be resolved fails the sync with its
    key and keeps the ETag; when the key is one a person must cure (`repo_app_unavailable` for an App
    installation removed or suspended, `repo_auth_failed` for a token that no longer decrypts) those
    pull requests store it too, so the page shows why they are not on GitHub.
  - **Budget.** One sync sends at most 30 requests (`pullSyncRequestBudget`) and stops once a response
    shows the credential's quota below 500 (`pullSyncTokenReserve`), as the CI sync does. A step
    that finds the session spent waits for the next run and stores nothing.
  - **Open step**, for each open pull request with a stored head and no GitHub number (a copy that
    does not exist skips every step but the mirror step). 0. When the pull request has a stored
    merge base (the branch once held commits of its own) and its head is already on GitHub's base
    (`refs/upstream/heads/<base>`), the work landed some other way: record it merged, `via: github`,
    with the head as `landed_commit` (it runs whatever failure is stored; a branch that never left
    its base falls through to `pull_request_nothing_to_merge`). 1. Read the head branch's
    relation: `same` goes on; `behind` waits (the next mirror sync moves Weaver's branch); `ahead` or
    `new` requests a send of the branch (`RequestForPullRequest`) and waits, as does a send already
    under way; `diverged` stores `send_diverged`. 2. The base must be on GitHub, else
    `pull_request_base_not_on_github`. 3. Find or create: list the open GitHub pull requests of the
    head and base and adopt the first, else create one with the pull request's title and
    description as `title` and `body`, nothing added. A refusal saying one exists lists again; one
    saying there are no commits between stores `pull_request_nothing_to_merge`; an adopted number that
    another Weaver pull request already holds is not adopted and stores `pull_request_github_refused`.
    At most three creates a sync (`pullSyncCreateLimit`), since GitHub answers a burst with a
    secondary rate limit and the first run meets every open pull request at once. An adoption does
    not count towards the limit, but `findOrCreate` returns at the limit before it lists, so once a run
    has sent three creates the pull requests after them, adoptions included, wait for the next run. Storing the number, URL and head records `github_opened` and a
    `pull_request.github_open` server log entry. The list before the create makes the step safe to
    run again after a crash between GitHub's answer and the store.
  - **Update step**, for each open pull request with a GitHub number: request a send only when the
    branch is `ahead` of GitHub's, and store `send_diverged` for a `diverged` one (`sendStep`). A branch
    GitHub lacks (`new`) is not pushed back, so a head branch GitHub deleted after a merge or close
    stays deleted.
  - **A failed step** stores its key, GitHub's detail and the head it failed at on the pull request
    (`fail`). A failure a person must cure (`pullSyncPersonCure`: `send_no_write_access`,
    `send_branch_protected`, `send_refused`, `send_no_credential`, `send_provider_unsupported`,
    `send_diverged`, `repo_auth_failed`, `repo_not_found`, `repo_app_unavailable`,
    `pull_request_github_forbidden`, `pull_request_github_refused`,
    `pull_request_base_not_on_github` and `pull_request_nothing_to_merge`) waits until the head moves
    or someone presses Try again. Any other failure (a timeout, a rate limit, an unknown one) is tried
    again after a back-off of 1 m, 5 m, 30 m and then 1 h, counted from the head's first failure. A
    branch's latest send that failed at the same commit is read as that failure rather than sent
    again each run, and a send requested after the back-off ended is a new attempt; a stored
    `send_*` failure is cleared once the branch is `same`, a person-cure key included. Try again
    (`PullRequestService.RetryGitHub`) clears the stored error, also requests a send of the pull
    request's own head branch (a keyed refusal is ignored) since a failed send at the same commit
    would otherwise be read as the failure and a push refused for want of write access could never be
    pushed again until the head moved, then requests a pull sync.
  - **Mirror step.** One `GET /pulls?state=all&sort=updated&direction=desc&per_page=100`, page 1
    only, with the stored ETag. Each row whose number a Weaver pull request holds and whose
    `updated_at` is newer than `github_updated_at` is applied: merged on GitHub and not merged in
    Weaver is recorded merged (GitHub's merge commit and time, `via: github`, no actor, then a mirror
    sync is requested and the items move, see above); closed on GitHub and open here is closed,
    `via: github`; open on GitHub and closed here is reopened unless the head branch has another
    open pull request, when it stays closed with `pull_request_reopen_blocked` stored (and forgotten
    once both sides are open, or on a Reopen in Weaver). A merge GitHub reports without a merge commit is not recorded and the
    row is read again next run, with the old ETag kept: no merge commit is guessed. Every applied row
    stores `github_head`, `github_updated_at` and `github_synced_at`, and a new GitHub head clears the
    stored mergeability, which GitHub computed for the old one. Then one `GET /pulls/{n}` for each
    open pull request on GitHub whose mergeability is stale (never read or null, because GitHub is
    still computing it, or read against another tip of GitHub's base: `github_checked_base`), at
    most ten a sync (`pullSyncMergeableLimit`), least recently read first; one that turns out merged
    or closed is applied as a feed row is. The ETag is kept only from a read that was exactly that
    page and applied cleanly (`TestPullSyncTask_ETagOnlyFromTheSinglePageRead`). Each merge, close,
    reopen and blocked reopen applied files a `pull_request.github_mirror` server log entry.
- **Close, reopen and edit** a pull request with a GitHub number first `PATCH` GitHub
  (`PullRequestService.patchOnGitHub`: `state`, `title`, `body`) and record in Weaver only when
  GitHub took it, with the context detached from the request. Reopen's own refusals (another open
  pull request on the branch) come before GitHub. A refusal from GitHub is 409
  `pull_request_github_refused` with its message as `detail` (or `pull_request_github_forbidden`,
  `repo_auth_failed`, `repo_app_unavailable`, `repo_not_found`, `repo_rate_limited` as for Merge); an unknown outcome is 503
  `pull_request_github_unconfirmed`. Both change nothing in Weaver and request a pull sync, whose
  mirror step applies a close or reopen that did go through. One exception: GitHub answering 404 or
  410 for the pull request on Close means it is gone there, and Weaver's alone is closed, so a revoked
  credential blocks Close until it is fixed but a deleted GitHub pull request does not. After GitHub
  accepted a change and Weaver's own write failed, a pull sync is requested. A pull request without a
  GitHub number, or with GitHub off, acts on Weaver alone; the later create carries the current title
  and description, and a closed pull request is never created on GitHub: the worker reads the pull
  request again just before the create, `SetGitHubOpened` stores a number only on an open one, and a
  GitHub pull request the run created for one closed meanwhile is closed on GitHub again (best
  effort; a failure is logged). Linking and unlinking items
  and comments stay in Weaver. A title or description edited on GitHub is not read back.
- **The `github` block and Try again.** Every pull request response (a list row, the detail, and
  each answer of a change) has `github`: `null` when the repository is not GitHub's or mirroring or
  the GitHub client is off (`PullRequestService.GitHubEnabled`), else `{number, url, head, mergeable,
  mergeable_state, error, detail, synced_at}`, `number` and `url` null until the GitHub pull request
  exists. `error` is the stored key and `detail` GitHub's own words, sent only to a caller who may
  write the pull request, and never on a list row. `POST …/{repoId}/{number}/github/retry`
  (`PullRequestHandler.RetryGitHub`, writers) answers 202 with the pull request. The agent's open
  (`POST /api/v1/user/agent-pull-request`) also answers `github_url`, null until known.
- **Which revisions `…/compare` reads** (the route picks them, then calls the mirror's compare as the
  caller, so repository access applies as for `/compare`):

  | State | `base` | `head` |
  |---|---|---|
  | open | the base branch by name | the stored `head_commit` |
  | open, and the answer's merge base equals the head | the stored `merge_base` (`already_in_base: true`) | the stored `head_commit` |
  | closed, merged | the stored `merge_base` | the stored `head_commit` |

  Without a stored `head_commit` the route answers 409 `pull_request_not_in_mirror`; a missing
  base branch is 409 `pull_request_base_missing`, and a stored commit the mirror has pruned is 404
  `pull_request_commits_gone`. The page therefore still shows the commits and files after the
  session ends, from the stored commits. With `already_in_base: true` the page says the commits
  landed on the base (a stored `merge_base`, so the diff is against it) or were on it from the
  start (none stored, so no diff). For a merged pull request with a `landed_commit` and no
  `github_number`, and only when the mirror is on and holds the repository, the compare also carries
  `landed_in_base`: `true`
  when the landed commit is on the mirror's base branch, `false` when loom's local land has not
  been pushed there yet. It is `null` for any other state, for a pull request with a
  `github_number` (merged on GitHub, which the mirror's follow step carries to Weaver's base), and on
  any failure, which never fails the compare.
- **Merge-base guard.** Once a branch is merged, `merge-base(base, head)` is the head itself. The open
  and the worker never store a merge base equal to the head: they keep the previous one, or the
  compare reads the base branch by name, so a merged pull request does not store an empty diff.
- The page's Files tab draws the diff with the renderer the Agents workspace's Changes view shares
  (`web/src/components/diff/PatchFileList.tsx`).

#### Code intelligence

An optional service runs [Serena](https://github.com/oraios/serena) language servers over checkouts
of the mirrored repositories, so their memory is spent once per repository however many sessions
ask (design: `docs/superpowers/specs/2026-12-11-code-intelligence-serena-design.md`). The API
queries it for symbols (the routes below; design:
`docs/superpowers/specs/2026-12-13-code-intelligence-api-design.md`).

- **The switch.** `source_repositories.code_intelligence` (default false) is set by
  `PATCH /api/v1/namespaces/{slug}/repositories/{repoId}` with a boolean `code_intelligence`, and
  every repository response carries it (`toSourceRepoResponse`). Only a system administrator may
  send it: anyone else gets 403 `code_intelligence_admin_only` and nothing else in that request
  changes (`SourceRepoService.UpdateNamespaceRepo`). The API stores it whether or not the service
  is configured. `RepositoryFormModal` offers the switch to an administrator when
  `code_intelligence_available` is true, and `RepositorySummary` shows a badge on every
  repository whose switch is on.
- **Availability.** `config.LoadSerena` reads `SERENA_URL` and `SERENA_TOKEN`, both or neither.
  `GET /api/v1/settings/public` always carries `code_intelligence_available`, false when they are
  unset.
- **The symbol routes.** `GET /api/v1/repositories/{repoId}/symbols?path=` (a file's overview),
  `/symbols/find?name=&path=&body=&substring=` and `/symbols/references?name=&path=` are served by
  `RepoCodeHandler` and answer from the repository's Serena instance at the mirror's head.
  `RepoCodeService` checks, in order, visibility (a bare 404), that Serena is configured
  (`code_intelligence_unavailable`), the repository's switch (`code_intelligence_off`), the mirror,
  the path against the mirror's head (`path_not_found`, `path_not_a_file`), then makes the call.
  `api/internal/serenaclient` makes it: one MCP session per call through the supervisor, within a
  10 s deadline that covers the wait for the repository's single call slot, the session and the
  tool call. A call still running at the deadline answers `code_intelligence_warming` and keeps
  the slot until Serena answers, for at most 245 s (the hold), so a cold instance is not hit
  twice. The answers are capped: the overview at 1,000 entries, find at 100 symbols and 256 KiB
  of bodies, references at 200, and a response is read up to 4 MiB; `truncated` says that
  something was left out. The error keys are `code_intelligence_unavailable`, `_busy` (503,
  `Retry-After: 10`), `_warming` (503, 30), `_off`, `_not_ready` (409, 30, `params.state`),
  `_unsupported`, and `path_not_a_file`, `symbol_not_found`, `symbol_ambiguous`
  (`params.candidates`), `symbol_file_unsupported`, `symbol_answer_too_large`,
  `symbol_query_failed` and `invalid_symbol_name`, each in all nine locale files. A Serena version
  bump re-records the parser's fixtures (`docs/claude/checking-the-serena-service.md`). The MCP
  server's `get_symbols`, `find_symbols` and `find_references` call these routes (see "MCP
  server").
- **The list.** At the start of every run (before the prune), `MirrorTask.writeList` writes
  `<MIRROR_DIR>/code-intelligence.json` with the wanted repositories whose switch is on
  (`ListCodeIntelligence`): `{"version": 1, "repositories": [{"id", "name"}]}`, sorted by id, `name`
  being for logs only. The format lives in `api/internal/codeintel/manifest`, which the worker and
  the service both import. It goes to `code-intelligence.json.new` and is renamed into place, only
  when its content changes; the prune ignores both names. A failed write is returned with the
  run's other errors and stops no sync. It is written whether or not the service runs.
- **The supervisor** (`api/cmd/serena`, logic in `api/internal/codeintel`) is the only process in
  the `serena` compose service (profile `serena`, `docker/Dockerfile.serena`). Every
  `SERENA_POLL_INTERVAL` (default 30s) it reads the list (a missing file is an empty list; a
  malformed one changes nothing and is logged) and moves each listed repository toward a ready
  instance at its mirror's default-branch head, one repository at a time:
  - A listed repository with a head but no checkout is cloned (`git clone --shared --no-checkout`
    from the mirror, then a detached checkout of the head), prepared and started. A new head stops
    the instance, fetches into the checkout (untracked files such as `node_modules` stay), prepares
    and starts it again. A checkout git cannot update is deleted and cloned again.
  - A repository that is no longer listed, or whose mirror directory is gone, loses its instance,
    checkout and instance directory. A listed repository whose mirror has no head yet waits.
  - The supervisor follows the mirror, not the upstream: a new upstream commit reaches the
    service only after the worker fetches it (when the mirror's last attempt is older than
    `MIRROR_SYNC_INTERVAL`, or on a **Sync** request, which the worker claims at its next
    `MIRROR_POLL_INTERVAL` tick) and one more pass, so the delay is up to
    `MIRROR_SYNC_INTERVAL` + `MIRROR_POLL_INTERVAL` + `SERENA_POLL_INTERVAL`. A switch change
    takes only the last two, since the worker rewrites the list on every run.
  - A repository that fails is retried with backoff (10s, doubling to 5m; a new head resets it),
    and an instance that exits by itself counts as a failure.
- **States** (`/status`): `preparing` (checkout or dependencies under way), `starting` (Serena
  launched, not yet verified), `ready`, `error` (with a reason, retried) and `unsupported` (no
  language qualifies, so no instance). **Ready means usable.** An instance is `ready` only once
  `initialize` and the tool list over MCP return exactly `get_symbols_overview`, `find_symbol` and
  `find_referencing_symbols` (any other list is an `error` at once), and then, when a candidate file
  exists, a `get_symbols_overview` call succeeds: Serena serves the tool list while it starts its
  language servers in the background and keeps serving it when they failed. The supervisor tries up
  to three tracked source files of the main language, shallowest first and never a tracked file the
  checkout's `.gitignore` matches (Serena refuses those), and counts the language servers as failed
  only when every candidate got a tool error. With no candidate (every source file is vendored, in a
  dot-directory or ignored) the tool list alone decides. That failure drops the last language and
  retries, as under Languages. The readiness deadline is five minutes per attempt.
- **Languages.** From the checkout's tracked files: Go files give `go`, TypeScript files (.ts and
  .tsx) give `typescript`, Python files give `python`; a language counts from five files, most files
  first. When an instance with several languages does not start (Serena fails an activation when any
  listed server cannot), the supervisor starts it again without the least common one, down to the
  most common alone; `languages_dropped` records what was left out, and the full list is tried again
  at the next commit.
- **Dependencies** run after a checkout changes, each step under a timeout, and a failed one is
  recorded (`dependencies.<kind>: failed`) while the instance still starts. Go: `go mod download`
  per tracked go.mod without a `vendor/modules.txt` beside it (`GOTOOLCHAIN=auto`, so a go.mod
  asking for a newer Go downloads that toolchain). Node: `npm ci` (with a `package-lock.json`) or
  `npm install --no-package-lock`, both with `--ignore-scripts` and `--git=/nonexistent/git`, so a
  repository with npm git dependencies fails its node step. Python: a `.venv` per directory with a
  pyproject.toml or requirements.txt, from wheels only, without building or installing the project,
  and a requirements file asking for an editable install, directly or through an include, is
  refused. Each is `ok`, `failed` or `skipped` (nothing of that kind). A step is skipped when none
  of its manifests changed and its last run succeeded, unless the checkout was made again (a failed
  update re-clones it, and a fresh checkout holds no `node_modules` or `.venv`):
  `instances/<id>/state.json` keeps the commit and results, so a container restart starts instances
  from the existing checkouts without reinstalling. A repository with no supported language runs no
  installer. Manifests under `node_modules`, `vendor`, `testdata`, dot-directories, or more than
  three directories deep are not planned. Caches (Go modules, npm, uv) are shared under
  `/var/lib/serena/cache`. Pyright finds a `.venv` only as described under Pyright and the venv
  below.
- **Serena's configuration** is the supervisor's, never the repository's: before each start it
  writes a `SERENA_HOME` of its own at `/var/lib/serena/instances/<id>`
  (`agent_interface: tools`, no dashboard), a context with `single_project: true` and
  `fixed_tools` the three tools, and `.serena/project.yml` in the checkout (language servers,
  `read_only: true`, `agent_interface: tools`, `vendor/` and `node_modules/` ignored), overwriting
  a committed one and deleting `.serena/project.local.yml`. The generated serena_config.yml
  trusts no project (`trusted_project_path_patterns: []`), so Serena refuses a symlink committed
  to a repository that points outside its checkout; with Serena's default (trust everything) it
  followed such a link and returned the symbols of the file behind it. The empty list also
  keeps Serena from running the repository's own `node_modules/typescript` as the TypeScript
  server (Serena 2.1.0 pins its own copy only for an untrusted project).
  Gopls and TypeScript's language server are in the image under
  `/opt/serena/language_servers` (read-only; `SERENA_LS_DIR`). Each instance's
  `SERENA_HOME/language_servers` (and its `static`) is a real directory of the instance's own whose
  entries are one symlink per server into that tree, because Serena makes a directory there for a
  server it fetches itself. Python's (Pyright) is not in the image: the first Python repository
  fetches it, through `uvx` and from the network, into the service's `HOME` and uv cache on the
  `serena_data` volume when it starts.
- **Pyright and the venv.** Pyright runs under `uvx`, whose own interpreter it asks for its search
  paths, so it does not see the `.venv` the installer made. When the installer made a `.venv` at
  the checkout root, `WritePyrightConfig` writes `pyrightconfig.json` there, naming it
  (`{"venvPath": ".", "venv": ".venv"}`), afresh on every preparation. It writes nothing when the
  repository tracks its own `pyrightconfig.json`, has Pyright settings in its root
  pyproject.toml, or tracks anything under `.venv`, and nothing for a repository whose virtual
  environments are all in subdirectories. In those cases third-party Python imports are unresolved
  and symbols inside the repository still resolve; this repository is one (its only Python
  manifest is under `graphiti/`). Go and TypeScript resolve their dependencies without help.
- **Symbolic links in a repository.** Git checks a tracked symlink out as a plain file holding
  the link's target (`core.symlinks=false` in `Git.env`, on clone and on every head move), so a
  repository cannot plant `node_modules -> ../<another checkout>` or `.venv -> ../../cache` for an
  installer to empty or fill. The installer also refuses a step when a symlink stands at its
  directory (or one above it in the checkout), `node_modules` or `.venv`. The supervisor's own
  writes at repository-relative paths are covered separately: `.serena` and its two files are
  replaced when they are not plain, and `pyrightconfig.json` is created exclusively without
  following links. Git also runs with no hooks (`core.hooksPath=/dev/null`), no file system
  monitor and only the `file` transport.
- **Isolation between repositories is partial.** All switched-on checkouts live in one container
  under one user. Serena's own file access stays inside each checkout (see the trust setting), but
  the language servers read what a repository's build configuration names: a Python wheel that
  ships a `.pth` file (shown), a Go `replace` with an absolute path or a tsconfig path (the same
  kind, not tried) can bring another switched-on repository's checkout into a language server's
  reach, so a caller who may query one repository could learn symbols of another. The installer
  route is the same: a requirement naming a local or `file://` wheel is installed (the supervisor
  reads that file from the container), and the wheel's `.pth` then steers Pyright. Turning the
  switch on is therefore for repositories whose committers may read every switched-on one.
- **Children** (git, installers, Serena) run as the service's unprivileged user, each in its own
  process group, with an environment built from scratch (`PATH`, `HOME`, cache locations): the token
  is in none of their environments. They run as the supervisor's own user, so the supervisor makes
  itself non-dumpable at startup (`prctl(PR_SET_DUMPABLE, 0)`), which makes its
  `/proc/<pid>/environ` unreadable to them; that does not hold against root or a process with
  `CAP_SYS_PTRACE`, and the compose service drops every capability and sets `no-new-privileges`. The
  token is still readable in Docker's init (pid 1 with `init: true`) and in any process started by
  `docker exec`, both dumpable and carrying the container's environment; that grants a process in
  the container nothing it cannot already reach, since every instance listens on loopback without
  authentication and every checkout is a file the same user reads, while the token opens only the
  supervisor on the `serena` network. Without an init the supervisor would be PID 1, which does not
  reap what it did not start, so the compose service sets `init: true`. Each Serena process carries
  a random `WEAVER_SERENA_INSTANCE` marker that its children inherit, so a language server left
  behind by a crashed Serena is found and killed. Memory (`rss_bytes`) and stopping cover the
  instance's whole process tree, read from `/proc`.
- **What it answers** on `:9140`: `GET /health` (no auth; 200 after the first pass) and, with
  `Authorization: Bearer <SERENA_TOKEN>` (constant-time compare; the service refuses to start
  without a token), `GET /status` (per repository: `id`, `name`, `state`, `branch`, `commit`,
  `languages`, `languages_dropped`, `dependencies`, `rss_bytes` (0 unless the repository is
  `ready`), `since`, `error`) and `/repos/<id>/mcp`, a streaming reverse proxy to that repository's
  instance whose responses carry `X-Weaver-Commit: <sha>`. A repository that is not `ready` answers
  503 with `Retry-After`, and an unlisted id 404. A call the instance does not answer is answered
  from the repository's record at that moment, the same way, so an instance stopped meanwhile gives
  503 or 404, and 502 only while the instance that failed is still the one served. The supervisor
  logs each instance's `rss_bytes` when it becomes ready and every ten minutes.
- **Mirrors.** The service reads the mirrors as uid 10001 through a read-only mount, so the mirror
  directory (`<MIRROR_DIR>/<id>.git`) is mode 0755 (`gitmirror.mirrorDirMode`: `os.MkdirTemp`
  makes 0700 and a rename keeps it); `Ensure` sets it on a new mirror and every `Fetch` on an
  older one. What git writes inside follows the worker's umask (0022 in the image).
- **Network.** The service joins only the `serena` network, which `api` also joins; it publishes no
  port and has no `env_file`, so it reaches the internet (for dependencies) and `api`, and not
  Postgres, NATS or object storage in the production compose file, which publishes only `web`.
  Anything an install publishes on the host (the dev override publishes Postgres, NATS, MinIO,
  graphiti, Ollama and Mailpit on every interface) is reachable from the service through the
  network's gateway. It mounts `repomirrors` read-only and keeps its own `serena_data` volume
  (`/var/lib/serena`: `checkouts/<id>`, `instances/<id>`, `cache/`, `home/`). `SERENA_MEMORY_LIMIT`
  caps the whole container.
- Pins in `docker/Dockerfile.serena`: Serena 2.1.0 (`serena-agent` on PyPI), uv 0.13.0 and gopls
  v0.21.1 (the newest that builds on the image's Go 1.25). The image has no C compiler, so cgo
  packages do not type-check fully, and Python source distributions are refused anyway.
- The check against the real service is a procedure:
  [`docs/claude/checking-the-serena-service.md`](claude/checking-the-serena-service.md).

#### Code graphs

The worker builds a code graph of each switched-on repository (its files, functions and other
definitions, how they link, and which of them belong together) with
[graphify](https://github.com/Graphify-Labs/graphify), which uses no language model, and the API
serves it to the MCP tools and to a page (design:
`docs/superpowers/specs/2026-12-30-code-graphs-design.md`). The pieces are
`api/internal/codegraph` (reading graphify's output, groups, questions, routes, outlines and the
stored form; no database and no HTTP, and its `CLAUDE.md` holds the rules),
`api/internal/codegraph/graphbuild` (one build), `workers.CodeGraphTask`
(`api/internal/workers/code_graph.go`), `repository.CodeGraphRepository` and
`service.CodeGraphService`.

- **The switch.** `source_repositories.code_graph` (default false, migration `000131`) is a boolean
  `code_graph` on the same `PATCH` as code intelligence's, and every repository response carries it.
  Only a system administrator may change it: anyone else gets 403 `code_graph_admin_only` and
  nothing else in that request changes (`SourceRepoService.UpdateNamespaceRepo`). Writing it off
  deletes the repository's graph in the same statement (`updateSourceRepoQuery`,
  `api/internal/repository/source_repo.go`), so a build still under way finds no row to write to.
  `GET /api/v1/settings/public` carries `code_graph_available`, which says whether this install can
  build graphs: true when the API has `MIRROR_DIR` set, since a graph is built from Weaver's copy.
  It says nothing about graphify being installed where the worker runs. `RepositoryFormModal`
  offers the switch to an administrator when it is true, and `RepositorySummary` shows a badge on
  every repository whose switch is on.
- **When a build is due.** The periodic task `repository.code_graph` (with `MIRROR_DIR` set, every
  `CODE_GRAPH_POLL_INTERVAL`) looks for a repository whose switch is on, whose mirror is wanted and
  has a head commit, that no worker holds a lease on, and that has no graph or one of another
  commit, extractor version or format version (`claimDueCodeGraphQuery`,
  `api/internal/repository/code_graph.go`). So nothing has to announce a sync. One build runs at a
  time per worker, in the background, under a lease that outlives `CODE_GRAPH_TIMEOUT`. Of several
  that are due, the one touched longest ago goes first, so a repository whose builds always fail
  holds up no other.
  - An attempt counts as failed from its claim until its result is recorded, so a build that ends
    the worker waits like any other failure, and shows as one once its lease is over: 5 minutes,
    doubling to 6 hours, for one commit. A new head commit is tried at once. A failed build keeps
    the graph that was there.
  - A worker that stops cancels its build and releases the lease, which counts against no
    repository. Each run also deletes the graphs of repositories that are no longer wanted and
    removes what a crashed build left on disk.
  - Workers that share a database must be of one Weaver version: where their extractor or format
    versions differ, each rebuilds the other's graphs for as long as both run. A deployment, where
    both run for a moment, does no harm.
- **The export.** `gitmirror.Reader.Export` writes the commit's regular files that the build wants
  into a new directory: no symbolic links and no submodules. The directory is always called
  `repo`, because its name goes into node IDs and through them into the groups.
  - `api/internal/codegraph/files.go` holds the lists. Source files are kept by extension.
    Directories of tests, vendored code and build output are left out, and so are test, minified
    and type declaration files by name. Configuration and data formats (JSON, YAML, TOML) are not
    source extensions.
  - Project files, such as a Go module file or a `tsconfig*.json`
    (`api/internal/codegraph/graphifyignore` lists them), are written only so that imports resolve.
    A `.graphifyignore` beside them names them, so they give no nodes.
  - A file over `maxFile` is skipped, as is a path that can't be written, and every answer counts
    the code files among them as missing. Over `maxFiles` or `maxBytes` the build fails with
    `code_graph_too_large` (`api/internal/codegraph/graphbuild/build.go`).
  - A commit with no code gives a graph with nothing in it, without running graphify.
- **The extractor.** The worker runs `graphify extract <dir> --code-only --out <out>
  --max-workers 2`, at the version `api/graphify/uv.lock` pins. `docker/Dockerfile.worker` puts
  Python, graphify and the C libraries, with no shell, under `/opt/graphify`, and sets
  `GRAPHIFY_ROOT` to it. It parses code that nobody reviewed, so:
  - Its environment is built from scratch: `PATH`, `HOME` and `LANG`, and no secret of the worker's.
  - With a root it runs inside it (`chroot`) as a user of its own (65521, `extractorID`), which
    nothing else may use: every process of that user is ended with the build. There is no mirror, key
    file, `/proc` or shell in there, only its own work directory with the exported code.
  - On Linux a seccomp filter (`api/internal/codegraph/graphbuild/walls_linux.go`) refuses it every
    socket but connected pairs of stream sockets, which reach nothing but each other, so it has no
    network. It also refuses it System V and POSIX message objects, the kernel's keys and the calls
    of another architecture.
  - With a root its user may have at most 2,048 processes. After a build, however it ended, all of
    them are ended and reaped, `/dev/shm` is emptied and the work directory removed, with a few
    megabytes of memory however deep the tree is
    (`api/internal/codegraph/graphbuild/remove.go`). Each build does this again before it writes
    any code.
  - It is the first process the kernel ends when memory runs out, and after `CODE_GRAPH_TIMEOUT`
    its process group is killed. Its answer must name the pinned version, and Weaver opens it only
    as a regular file of a bounded size.
  - A build that succeeds may still have lost files. The lines in which graphify warns or says that
    it skips something, the first 4 KB of them, go into the worker's log as `graphify_warnings`, and
    nowhere else, since the code can make graphify print anything.
  - With a root, the worker must be root and PID 1 of its container (`checkRoot`), with Docker's
    default capabilities. When the root, the user or the filter is refused, the build fails with
    `code_graph_extractor_blocked`: it never falls back to running outside.
  - Without `GRAPHIFY_ROOT` (an install without Docker) graphify runs as the worker's user in the
    worker's file system. On Linux it is still behind the filter (on amd64 or arm64; on another
    processor the build is refused) and its process group is still killed, but it has no root or
    user of its own, no limit on its processes, and nothing ends what left its group. On another
    Unix it has no filter.

  `TestBuild_GivesTheExtractorNoSecret`, `TestBuild_WallsOfTheThread`,
  `TestCommand_RunsInItsOwnRoot` and `TestBuild_BlockedWithoutRights` hold this outside a
  container. The `TestInTheImage_*` tests
  (`api/internal/codegraph/graphbuild/walls_linux_test.go`) hold it in the worker's image:
  `make test-code-graph-walls` runs them, in CI too, and `make test` skips them.
- **What Weaver corrects.** `codegraph.FromGraphify` reads `graph.json` as a stream and changes what
  would mislead:
  - Only nodes of an exported code file are kept, so outside names (`context.Context`) are no
    nodes that routes run through.
  - A method is named with its type.
  - The `imports_from` links of Go files are dropped: graphify links a file to every file of each
    package it imports.
  - The dispatch links of an interface with one method that many types fit are dropped
    (`maxOneMethodTypes`). From those that stay, an `implemented_by` guess joins the interface and
    the type, where nothing else links them.
  - Two nodes have one link between them, and containment gives way to any other relation.
  - Each node keeps the start of the comment above its definition (in Python, the docstring).
- **Groups.** graphify groups before these corrections, so Weaver splits each group into the pieces
  its remaining links hold together (`api/internal/codegraph/groups.go`). The largest piece keeps
  the group, another of `minGroupNodes` or more is a group of its own, and a smaller one joins what
  it links to most, unless it has no links or has gathered more than `maxGatheredLinks`. A group is
  named after its member with the most links inside it, preferring functions and definitions to
  files (`fileNameLead`), and placed in the folder most of its members are in, or in that member's
  file when two groups share a name and a folder. Its ID is that member's.
- **The stored form.** `repository_code_graphs` (migration `000132`) holds one row per repository:
  the graph as a gzip of Weaver's own compact JSON (`api/internal/codegraph/encode.go`), never
  graphify's file, with its commit, build time and file counts, the last failure and the lease. It
  also holds two versions, `ExtractorVersion` and `FormatVersion`
  (`api/internal/codegraph/version.go`); the worker builds again when either differs. The API reads
  only its own `FormatVersion`, so after an upgrade that raises it a repository answers as being
  built until the worker has built the new form.
- **What bounds a graph**, since a repository, or code that broke into the extractor, can make one
  large:
  - The export: `maxFile`, `maxFiles` and `maxBytes`
    (`api/internal/codegraph/graphbuild/build.go`).
  - `graph.json`: `maxGraphJSON`, and in `api/internal/codegraph/graphify.go` `graphifyLimits`,
    `maxIDLen`, `maxRelationLen` and `maxNameLen`.
  - The stored text, unpacked: `maxStoredBytes`. Past a limit of the whole graph the build fails
    with `code_graph_too_large`; a node or link whose ID or relation is too long is left out.
  - What the API indexes: `maxIndexedWords` distinct words.
  - One answer: the `codeGraphMax…` constants (`api/internal/service/code_graph.go`). The outline
    and a group say `truncated` when a list was cut, a node gives its links' `total`, a question's
    nodes end at `codeGraphMaxNodes`, and routes are at most `maxRoutes` of `maxSteps` steps. A
    question or a name is at most `codeGraphMaxQuery` characters.
- **The API** decodes a graph the first time it is asked for, one at a time, keeps the last
  `codeGraphCachedGraphs` (of at most `codeGraphCachedText` of stored text) and works out
  `codeGraphAnswersAtATime` answers at once. Each request reads the row's state first, without the
  graph, so a new graph is used at once. `codegraph.Index` answers: a question is matched against
  the words of names, comments and paths, and a name is a printed name, a method's name without its
  type, a path, `path:line`, `path:name` or a node's ID.
- **The routes**, under `/api/v1/repositories/{repoId}`:

  | Route | Answers |
  |---|---|
  | `GET /graph` | counts, the groups with their most linked members, the links between pairs of groups and the most linked functions and definitions |
  | `GET /graph/group?name=` | one group, by ID or name: its members, the links among them and the groups it links to |
  | `GET /graph/search?q=&limit=&expand=` | the nodes and links that answer a question; `expand=false` gives the matches alone |
  | `GET /graph/paths?from=&to=` | routes between what two names fit |
  | `GET /graph/node?id=` | one node and its links, both ways |

  Every answer carries `commit`, `built_at`, `head_commit`, `behind`, `files`, `files_read` and
  `last_error` (why a newer build failed, else null). The checks run in this order: may the caller
  read the repository (a bare 404 if not), is it mirrored (the code routes' keys, `ref_not_found`
  for a repository without a commit), then `code_graph_off` and, without a graph,
  `code_graph_not_ready` (`params.state` `waiting` or `building`, with `Retry-After`) or the failed
  build's own key: `code_graph_extractor_missing`, `code_graph_extractor_blocked`,
  `code_graph_extractor_version`, `code_graph_timeout`, `code_graph_too_large` or
  `code_graph_extract_failed`. A request then fails on its own input with
  `code_graph_query_invalid` (400), `code_graph_name_not_found` (404, `params.name`) or
  `code_graph_name_ambiguous` (409, `params.candidates`). An agent user's key may use all of them
  but `/graph/node`, which only the page asks (`api/cmd/server/agent_routes.go`).
- **The page**, `/projects/{key}/repositories/{repoId}/graph` (`RepositoryCodeGraphPage`, with a
  namespace prefix as other pages), is reached from the **Code graph** tab of a repository's pages
  and from the project's Repositories page, as memories are, only while the switch is on.
  - What it shows follows from its address (`?group=`, `?node=`, `?draw=1`) and the API's answers,
    so a link can be shared. It draws with the memory graph's canvas (`MemoryGraphCanvas`).
  - It starts with the groups as dots, sized by their members. Each shows its strongest few links,
    and in a large graph only the larger groups are drawn (`drawnGroups`, `drawnLinks`,
    `web/src/utils/codeGraph.ts`); the summary says what is left out.
  - A group's panel lists its members and linked groups, and draws the members on request. A node's
    panel has its comment, a link to its line on the default branch and what it links to and from,
    with guesses marked. **Find** asks `/graph/search` for matches alone.
  - It says when the graph is off, being built, failed, behind or empty, and asks again by itself
    while it is being built, failed or behind (`web/src/hooks/useCodeGraph.ts`). When a newer graph
    no longer has the group or node in the address, it says so.

#### GitHub issues

The worker keeps a read-only copy of the issues and comments of every wanted GitHub repository
(the same "wanted" test as the mirrors; design:
`docs/superpowers/specs/2026-12-09-github-issues-design.md`). The sync only reads:
`api/internal/vcs/github/issues.go` sends only `GET` (`TestIssueClient_OnlySendsGET`); the one client
that writes to GitHub is `PullsClient`, see Pull requests.

- **Tables** (migration `000085_create_github_issues`): `github_issues` (one row per repository
  and issue number, with a generated `search_vector`), `github_issue_comments` and
  `github_issue_syncs` (one row per repository: status, error key, the issue and comment cursors
  and ETags, `caught_up`, whether the last sync ran without a credential, `sync_requested_at`,
  and a lease). The copy belongs to the catalog repository, so unassigning the repository from a
  project keeps it. Pull requests are never copied.
- `repository.issues` (`workers.IssueSyncTask`, `api/internal/workers/issue_sync.go`) is a
  `PeriodicTask`, always scheduled, that runs every `ISSUE_SYNC_POLL_INTERVAL` and, like the mirror task, claims due
  repositories into a pool of `ISSUE_SYNC_CONCURRENCY` and returns without waiting. It needs
  neither `MIRROR_DIR` nor NATS. A claim is a lease on the sync row; the result is written only
  while the token still holds. A repository is due when it has never been tried, a sync was
  requested since its last attempt, it has not caught up and its last sync did not fail, or its
  last attempt is older than the interval (the anonymous interval without a credential). A
  repository whose last sync failed therefore waits out its interval even when it has not caught
  up.
- **The setting**: whether sync is on and both intervals are the system setting
  `github_issue_sync` (`model.SettingGitHubIssueSync`), `{"enabled", "interval_seconds",
  "anon_interval_seconds"}`, each interval 60 to 86400 whole seconds. `service.IssueSyncSettingsReader`
  returns the saved value, or the defaults from `ISSUE_SYNC_INTERVAL` and `ISSUE_SYNC_ANON_INTERVAL`
  (`config.IssueSync.Defaults`; a zero `ISSUE_SYNC_INTERVAL` means off, with the 5 minute interval)
  until one is saved, and also when the saved row is invalid (a warning is logged). It keeps no
  cache: the task calls it before every claim, in `Run` and in the pool goroutines, so a change
  applies to the next claim with no restart. Switched off, `Run` still prunes and claims
  nothing, and a sync under way finishes and records its result. A failure to read the setting
  claims nothing and is returned from `Run`. The setting is edited through
  `GET`, `PUT` and `DELETE /api/v1/admin/settings/github_issue_sync` (administrators only; `PUT`
  takes all three fields and answers 400 for a missing one or an interval out of range, and
  `DELETE` removes the saved value, answering 204 even when none is saved, so the environment's
  values apply again); the generic `PUT /api/v1/admin/settings/{key}` holds the same line.
- **One sync** reads issues, then repository-wide comments, then reconciles threads, with the
  credential `workers.RepoCredentials` resolves. The two listings page by the `updated`
  timestamp (`sort=updated`, `direction=asc`, `since` one second before the saved cursor), never
  by page number across syncs: a resumed page number skips rows when the listing changed in
  between. Within one run a full page whose newest row does not move the cursor is followed by
  page 2, 3, and so on. If the rows sharing one `updated_at` second outnumber what the request
  budget can read, the sync ends with `repo_fetch_failed` and a warning in the worker log, so
  the stall is visible; progress already saved stays. That counts as a stall only when the
  listing spent the budget, never moved its cursor and made at least the whole budget less two
  requests (28 with a credential, 8 without); a listing that started with less is only
  unfinished, and the next sync gives it more. Each sync makes at most 30 requests with a
  credential and 10 without (`issueSyncRequestBudget`, `issueSyncAnonRequestBudget`) and stops at
  `ISSUE_SYNC_TIMEOUT`; a repository that has not caught up is due again on a later poll.
  `caught_up` is set as soon as both listings reach their end, before the reconcile. With a
  credential, the saved ETags make a poll that finds nothing new free of rate limit.
- **Thread reconcile**: after both listings catch up, up to 20 issues whose stored comment count
  differs from GitHub's `comments` get their whole thread fetched and replaced: comments GitHub
  no longer lists are deleted and the rest upserted, so a surviving comment keeps its ID. Each
  thread is sized from GitHub's count first. One longer than a whole sync can read (more pages
  of 100 than the budget less two) is marked checked with its stored comments kept, and a
  warning is logged, so it cannot take every sync's budget. One longer than the budget left is
  skipped until the next sync, and a smaller one behind it is still fetched. A thread read only
  in part is never replaced. A 404 or 410 for one issue's comments means the issue is gone on
  GitHub: its thread is marked checked, its stored comments stay, and the sync goes on.
- **Anonymous reserve**: requests without a credential share GitHub's per-IP quota with
  repository metadata sync. The task reads the rate headers; while fewer than 20 requests remain
  (or for an hour after a rate-limit response), no credential-less request is sent until the
  reset. The state is in memory, per worker process.
- **Credential reserve** (`issueSyncTokenReserve`): a credential's quota is shared too (an App
  installation's with metadata sync and every repository under it, a personal token's with its
  owner). Once a response to a request with a credential reports fewer than 500 requests left,
  that sync sends nothing more. A 304 never counts: GitHub does not charge a 304 to a request
  with a credential, so the next conditional poll is free when nothing changed. If work was
  left, the progress is saved, a warning logged and `repo_rate_limited` recorded; a sync that had
  finished anyway records `ok`. Nothing is remembered across syncs, so the next sync sends one
  request and looks again.
- **Pruning**: each run deletes the issues, comments and sync row of soft-deleted repositories
  whose lease is free.
- **API** (`api/internal/handler/github_issue.go`, under
  `/api/v1/{namespace}/projects/{projectKey}/issues`): `GET /` (filters `state`, `repository`,
  `label`, `assignee`, `q`, `work`; newest update first, cursor-paged), `GET /summary` (open and
  closed counts, `work_counts`, each repository's sync state, and `sync_enabled`: false when an
  administrator has switched issue sync off, so the copy is a snapshot), `GET /filters` (the labels and assignees of the
  project's copied issues, most used first, at most 200 of each, narrowed by `repository` when
  given), `GET /{repoId}/{number}` (one issue with its
  thread; a number above 2147483647 is a 400) and `POST /sync` (202 with the number of
  repositories queued; one attempted under a minute ago is left alone; it answers 202 but
  nothing syncs while issue sync is switched off). A system admin or a
  project member with a role other than `customer` can read; anyone else gets 404. Responses
  carry the repository as `githubIssueRepoResponse`, never `model.SourceRepo`, whose encrypted
  token must not be encoded.
- **Work**: every issue carries `work`, how far the project's linked items are (`none`, `todo`,
  `in_progress` or `done`), and `items`, those items by number with their status and its category.
  `issueWorkJoin` (`api/internal/repository/github_issue.go`) is the only copy of the rule: deleted
  and cancelled items don't count, none that counts is `none`, any in category `todo` (or in a
  status its workflow lacks) gives `todo`, else any `in_progress` gives `in_progress`, else `done`.
  `items` keeps the cancelled ones. Another project that shares the repository has its own `work`
  and items. The `work` filter narrows the list and `counts`; `work_counts` ignores it and follows
  `state` (open when unset), as `counts` ignores `state`. Another value is 400
  `issue_work_invalid`.
- **Links to work items** (table `work_item_github_issues`, migration
  `000128_work_item_github_issues`; design:
  `docs/superpowers/specs/2026-12-22-github-issues-links-and-references-design.md`): an item links
  to any number of copied issues and an issue to any number of items. A row goes with its item or
  its issue, and outlives the repository's assignment to the item's project. While the repository
  is not assigned there, in the project's namespace, `WorkItemGitHubIssueRepository.ListByWorkItem`
  returns only the issue's ID, repository and number: no title, state, labels or URL.
  - Under `/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/issues`
    (`api/internal/handler/workitem_github_issue.go`): `GET` lists the item's links by repository
    name then number, `POST {"repository_id", "number"}` answers 201 for a new link and 200 for an
    existing one, and `DELETE /{repoId}/{number}` answers 204, also when the repository is no
    longer assigned. Linking a repository that is not assigned is 400 `issue_repo_not_in_project`;
    an unknown issue is 404.
  - `POST …/items` takes `github_issues: [{repository_id, number}]`, at most 20 after duplicates
    collapse (`issue_links_too_many`). They are checked before the insert (an unknown issue is 400
    `issue_not_found`) and linked after it; a failure to link is logged and the item stands.
  - A system admin or a project owner, admin, member or viewer reads; all but a viewer (403)
    change. A customer, a non-member and a system API key get 404, and a system key that sends
    `github_issues` on create gets 403. A system key carries the user ID of the admin who made it,
    so it is refused by its kind before any membership check, which would let it through.
  - Each change records `github_issue_linked` or `github_issue_unlinked` on the item, internal
    visibility, with the repository's ID and name and the issue number, never its text: agents
    read an item's history.
- E2E: `test/e2e/stubs/github/server.mjs` serves issue fixtures for repositories named
  `issues-*` of `weaver-e2e`. `test/e2e/tests/projects/github-issues.spec.ts` reads them back
  through the API, and `test/e2e/tests/projects/github-issues-page.spec.ts` drives the two pages
  (and the issue-text rule's test) against the same sync.
  `test/e2e/tests/projects/github-issue-links.spec.ts` covers links from an item and from an
  issue, the Work filter and the board, and
  `test/e2e/tests/projects/github-issue-references.spec.ts` Cmd/Ctrl+K search and `@`
  references. Against a real Postgres (`make test-db`), Go tests run the SQL of links
  (`api/internal/repository/workitem_github_issue_db_test.go`), of work states, linked items,
  the Work filter, counts and issue search
  (`api/internal/repository/github_issue_db_test.go`), and of the sync's claim. Only E2E runs
  the sync's writes, the label, assignee and text filters, the filter options and the read of
  one issue and its thread against a database.
- **Pages**: `GitHubIssuesPage` (the list, at `/issues`) and `GitHubIssuePage` (one issue and its
  thread, at `/issues/{repoId}/{number}`) are routes of `ProjectDetailPage`. The sidebar's and
  the command palette's Issues entry (`web/src/utils/sidebarNav.ts`) is project-only, greyed
  out under Project = All, and a customer sees Support alone, so the pages are hidden from
  customers as the API is. The list's filters (state, repository, label, assignee and search
  text) live in the URL, so a filtered list can be shared and the back button restores it, and an
  issue's "Back to issues" returns to the list with the same filters (the list passes its query
  string in router state, which `issuesBackSearch` accepts only as a `?…` string without `#`);
  `web/src/utils/githubIssues.ts` converts both ways and drops anything it does not know. A
  `repository` that is not the project's makes the summary answer 404, and the page then drops it
  from the URL. The list and the filter options are requested only once the summary lists a
  repository, and the previous filter's summary stays on screen while a changed filter loads.
- **Linked work in the pages**: links are made from either side, the item's Issues tab or the
  issue's Work items section. The list names each issue's items in a Work items column and filters
  by `work` (No item, To do, In progress, Done). **Board** (`?view=board`, beside List in the
  title row) draws the same issues as one column per `work` value (`IssueBoard`): No item (no
  linked item that counts), To do (a linked item is not started), In progress (none is waiting to
  start and one is under way) and Done (all are finished). A column is a list request of its own,
  with its own "Load more", reread every minute; its count is the summary's `work_counts`, so
  there the summary is asked with `state` and without `work`, and the Work filter is not shown.
  Nothing is dragged: an issue changes column when its linked items do, and Weaver writes nothing
  to GitHub.
- **Sync state in the page**: `useGitHubIssues` polls the summary (`issueSummaryPollMs`): every
  5 s while a repository is pending or syncing, every 15 s during a first sync (a repository
  that has not caught up and did not fail), else every 60 s. When the newest finished sync
  changes, the list and the filter options are refetched (`useRefreshIssuesOnSync`), so a sync
  that ends shows its issues without a reload. `IssueSyncLine` shows the sync state and the
  repositories that failed, and "Sync now" calls `POST /sync`. While the summary's
  `sync_enabled` is false the line says "Issue sync is turned off." in place of the syncing
  texts, "Sync now" is disabled, and the summary is refetched only every 60 s. An administrator
  turns sync on and off, and sets the two intervals in minutes, in the "GitHub issues" card
  (`IssueSyncSettingsCard`) of Admin → Integrations; saving also refetches the open project
  pages' issue queries.
- **Issue references**: an issue is shown as `<name>#<number>` (`issueRef`), and as
  `<owner>/<name>#<number>` when another repository of the project has the same name, compared
  without case. The Repository filter and the sync errors name a repository the same way
  (`repoLabel`).
- **Issue text is third-party text.** `IssueMarkdown`
  (`web/src/components/issues/IssueMarkdown.tsx`) is the only renderer of an issue's body and
  comments. It drops raw HTML, links only absolute `http(s)` URLs and loads only absolute
  `https` images with no referrer, and it never uses the shared `markdownComponents`, which
  fetch `/api/v1/…` images and links with the reader's login and render `mermaid` blocks. The
  title, labels and logins are plain text.

#### GitHub CI

The worker keeps a read-only copy of the GitHub Actions runs of every wanted GitHub repository
(the same "wanted" test as the mirrors and issue sync), with the jobs of the runs it sees
unfinished or failed and the end of each failed job's log (original design:
`docs/superpowers/specs/2026-12-16-github-ci-design.md`, which the build amended; this section is
current). The sync only reads: `api/internal/vcs/github/actions.go` sends only `GET`
(`TestActionsClient_OnlySendsGET`); the one client that writes to GitHub is `PullsClient`, see Pull
requests.

- **Tables** (migration `000113_github_ci`): `github_ci_runs` (one row per repository and GitHub
  run ID, newest first by `idx_github_ci_runs_recent`; `jobs_wanted`, `jobs_etag`,
  `jobs_read_at` and `jobs_final` say what has been read of its jobs, `checked_at` when it was last
  read alone, and `from_fork` that it came from a fork, below), `github_ci_jobs` (one row
  per repository and job ID, with its steps as JSONB and its log: `log_state`, `log_attempts`,
  `log_excerpt`, `log_truncated`) and `github_ci_syncs` (one row per repository: status, error
  key, the run list's ETag, the floor and seeded branch below, the active GitHub workflow IDs
  and when they were read (`workflows_read_at`), `caught_up`, `active`, whether the last sync ran without a credential, `changed_at`,
  `sync_requested_at` and a lease). A run's state (`running`, `succeeded`, `failed`,
  `cancelled`, `other`) is never stored: `model.CIState` derives it, and the SQL in
  `api/internal/repository/github_ci.go` repeats it (`TestDB_CIList` compares the two). The copy
  belongs to the catalog repository, so unassigning it from a project keeps it.
- `repository.ci` (`workers.CISyncTask`, `api/internal/workers/ci_sync.go`) is a `PeriodicTask`,
  always scheduled, that runs every `CI_SYNC_POLL_INTERVAL` and, like issue sync, claims due
  repositories into a pool of `CI_SYNC_CONCURRENCY` and returns without waiting. It needs neither
  `MIRROR_DIR` nor NATS. A repository is due (`ciClaimDueQuery`,
  `api/internal/repository/github_ci_sync.go`) when it has never been tried, a sync was
  requested since its last attempt, its last sync had a credential, did not fail and has not
  caught up, its last sync had a credential and it is `active` and its last attempt is older
  than the active interval, or its last attempt is older than the interval (the anonymous
  interval when the last sync had no credential). A repository whose last sync failed therefore
  waits out its interval, and one without a credential is due at the anonymous interval only,
  whatever it still owes. "Has a credential" is what the last sync found, since the claim is SQL
  and the credential is resolved after it: a repository that gains a token is picked up at its
  next anonymous-interval sync, or at once with "Sync now". Requested repositories come first,
  then the longest-waiting.
- **The lease** is a claim on the sync row that lasts the task's timeout plus one minute, with
  no renewal. Only the sync row's result write (`RecordResult`) carries the lease token and is
  dropped when the lease was lost. The data writes (runs, jobs, logs) are idempotent copies of
  what GitHub said and are not guarded: a sync's context ends at the timeout, a minute before
  its lease, so they end before another worker can claim the repository.
- **The setting**: whether sync is on and its three intervals are the system setting
  `github_ci_sync` (`model.SettingGitHubCISync`), `{"enabled", "interval_seconds",
  "active_interval_seconds", "anon_interval_seconds"}`, all four required:

  | Field | Range (seconds) | Default from | Meaning |
  |---|---|---|---|
  | `enabled` | | on, unless `CI_SYNC_INTERVAL=0` | whether anything is synced |
  | `interval_seconds` | 15 to 86400 | `CI_SYNC_INTERVAL` (`60s`) | age of the last attempt before an idle repository with a credential is synced again |
  | `active_interval_seconds` | 5 to 3600, at most `interval_seconds` | `CI_SYNC_ACTIVE_INTERVAL` (`15s`) | the same while it has an active run |
  | `anon_interval_seconds` | 60 to 86400 | `CI_SYNC_ANON_INTERVAL` (`30m`) | the same for a repository synced without a credential |

  `service.CISyncSettingsReader` returns the saved value, or the defaults (`config.CISync.Defaults`;
  a zero `CI_SYNC_INTERVAL` means off, with the 60 second interval) until one is saved, and also
  when the saved row is invalid (a warning is logged). It keeps no cache: the task calls it
  before every claim, so a change applies to the next one with no restart. Switched off, `Run`
  still prunes and claims nothing, and a sync under way finishes and records its result. The API
  and the worker both read `CI_SYNC_*`, for the card's defaults and the summary's
  `sync_enabled`; `CI_SYNC_TIMEOUT` (`2m`), `CI_SYNC_POLL_INTERVAL` (`5s`) and
  `CI_SYNC_CONCURRENCY` (`2`) are environment only. The routes are `GET`, `PUT` and `DELETE
  /api/v1/admin/settings/github_ci_sync` (administrators only; `PUT` answers 400 for a missing
  field, an interval out of range or an active interval above the interval, and `DELETE`
  restores the environment's values); the generic `PUT /api/v1/admin/settings/{key}` holds the
  same line.
- **One sync** spends one request budget, 30 with a credential and 5 without
  (`ciSyncRequestBudget`, `ciSyncAnonRequestBudget`), and stops at `CI_SYNC_TIMEOUT`. In order:
  1. **List**: the newest 100 runs, with the saved ETag. A 304 skips only the workflows read
     and the run upsert: the steps after it still run. Otherwise every run is upserted, and only
     then are the new ETag and the **floor** saved: the creation time of the oldest listed run
     when the page was full, none when it was not (the page covers every run).
  2. **Workflows**: which GitHub workflows are active, stored only when they fit one page, and
     read at most every 10 minutes (`ciSyncWorkflowsEvery`, against `workflows_read_at`; never
     read means read): the run list changes every active interval while a run is in flight, the
     workflows only when someone edits a workflow file. Until they were read once the gate counts
     every workflow (`TestCISync_WorkflowsReadAtMostEvery10Minutes`).
  3. **Seed**: the default branch's newest 100 runs, once per default branch (and again when it
     is renamed), so the gate knows a workflow that last ran there before the newest 100 runs.
  4. **Below the floor**: up to 5 unfinished runs created before the floor, the least recently
     checked first and none checked in the last 10 minutes (`ciSyncBelowFloorEvery`), are read
     alone, so none stays "running" for good and one stuck for days costs a request per interval,
     not per sync. A 404 deletes the stored run.
  5. **Jobs**, for the runs whose `jobs_wanted` is set and `jobs_final` is not. Jobs are copied
     only for runs seen unfinished or failed (`jobs_wanted` is never cleared), so the API's
     `jobs_read` says whether a run's jobs are copied: a run that only ever succeeded has none.
     Up to 15 unfinished runs come first (`ciSyncUnfinishedJobsLimit`), the least recently read
     first, then finished runs, failed first and newest first. Reading an unfinished run is
     polling, which never ends while it runs, so the cap keeps a long queue read in turns. A
     whole read replaces the run's jobs (those GitHub no longer lists are deleted, a job that
     stays keeps its stored log), and is final once the run has finished. A read the budget, the
     gate or the credential reserve cuts short stores the pages it got and deletes nothing. A
     run with more pages than a whole budget less two can read is stored, as final, with the
     pages it got, and a warning is logged, so it cannot take every sync. **A jobs ETag is kept
     only for a whole read of exactly one page**: page 1's ETag says nothing of later pages, so a
     304 on it must never stand for them (a matrix run's later jobs finish while page 1 stays the
     same); a multi-page or partial read keeps none, and the next one asks for every page. A 404
     deletes the stored run.
  6. **Logs**: with a credential, up to 3 pending logs, the newest job first. The jobs step
     leaves the logs step a request for each pending log (`reserveLogs`), so a long jobs queue
     cannot take them all. Without a credential the pending logs are marked `needs_credential`
     (the page says so), and a sync that has one puts them back to `pending`. Only a job whose
     conclusion is `failure` or `timed_out` gets a log.
  7. **Record**: `active` is true while an unfinished run was created or updated by GitHub in
     the last hour. `caught_up` is false only while a finished, wanted run still owes its jobs
     or a log is pending: work that ends. **Unfinished runs never count, however many there
     are**, or a busy repository would be due again at once, sync after sync. A repository that
     has not caught up is due again at once, unless its last sync failed. A sync that fails
     records `caught_up` false, and a failed repository waits out its interval. `changed_at`
     moves when the sync wrote any run, job or log.
- **The log download and its excerpt** (`api/internal/vcs/github/ci_log.go`).
  `GET …/actions/jobs/{id}/logs` answers 302 with a `Location` on GitHub's storage host. The
  client sends that request with the credential and follows no redirect itself, accepts only an
  absolute `http` or `https` `Location`, and requests it with a new request built from the URL
  alone, so the credential (and every other header of the first) cannot follow, not even to the
  same host; a second redirect is an error. Each request has a 60 s timeout, and the body is
  read as a stream of at most 32 MiB (`CILogMaxBytes`): a longer log is `too_large`, since an
  excerpt cut there would not be the end. A 404 or 410 is `gone`. Any other failure counts an
  attempt and leaves the log `pending`; the third failed attempt marks it `gone`. A storage
  request's error keeps only its inner error, never `net/http`'s `*url.Error` that names the
  signed URL, and the worker never logs a download error either
  (`TestActionsClient_JobLog_StorageErrorHidesSignedURL`, `TestCISync_SignedURLAndTokenNeverLogged`).
  A log GitHub answers inline (200 on the first request) is read past the JSON client's 15 s
  timeout, bounded by the download's 60 s. The excerpt
  (`LogExcerpt`) is the lines whose timestamp falls inside a failed step's window (its end plus
  one second), else the last lines of the whole log, with timestamps, ANSI escapes and NUL bytes
  removed, at most 400 lines and 64 KiB, cut at a line start; `log_truncated` says lines were
  dropped. The log states are `none`, `pending`, `stored`, `gone`, `too_large` and
  `needs_credential`.
- **Anonymous reserve** (`workers.AnonGate`, `api/internal/workers/anon_gate.go`): requests
  without a credential share GitHub's per-IP quota with repository metadata sync. **One gate**,
  made in `api/cmd/worker/main.go`, is given to both issue sync and CI sync, so either task's
  reading closes it for both: while fewer than 20 requests remain (until the reset), or for an
  hour after a rate-limit answer, no credential-less request is sent, a repository last synced
  anonymously is not claimed, and an anonymous sync that starts under a closed gate records
  `repo_rate_limited`. The state is in memory, per worker process.
- **Credential reserve** (`ciSyncTokenReserve`), as issue sync holds it: once a response to a
  request with a credential reports fewer than 500 requests left, that sync sends nothing more.
  A 304 never counts. If work that ends was left, the progress is saved and `repo_rate_limited`
  recorded, so the repository waits out its interval; a sync with none left records `ok`.
- **Errors** recorded in `github_ci_syncs.error_key`: `repo_not_found`, `repo_auth_failed`,
  `repo_rate_limited`, `repo_fetch_failed`, the credential keys, and `repo_actions_forbidden`: the
  credential may not read Actions (a GitHub App without **Actions: Read-only**, accepted on the
  installation, or a token without it).
- **Pruning**: a run of the task, at most once every 10 minutes per worker process
  (`ciSyncPruneEvery`; the prune scans the runs table and the task runs every poll interval),
  deletes the runs GitHub last updated more than 90 days ago (`ciSyncRetention`), with their
  jobs, and the runs, jobs and sync row of soft-deleted repositories whose lease is free.
- **API** (`api/internal/handler/github_ci.go`, top-level, never under a project): `GET
  /api/v1/ci-runs` (filters `repository`, `branch`, `state`, `run_id` (at most 20), `cursor`,
  `limit`; newest created first, cursor-paged), `GET /ci-runs/summary` (each repository's sync
  state, its gate, and `sync_enabled`: false while an administrator has switched CI sync off, so
  the copy is a snapshot), `GET /ci-runs/{repoId}/{runId}` (one run with its jobs, steps and log
  excerpts) and `POST /ci-runs/sync` (202 with the number of repositories queued; one attempted
  under 10 seconds ago is left alone; nothing syncs while CI sync is off). The list, the
  summary and the sync take `namespace` and `project` like `GET /api/v1/items`, and read what
  `ProjectService.ResolveScope` gives the caller: a repository's CI is visible to whoever may
  see a project that uses it, and a customer-only user gets empty lists and a 404 for a run. A
  repository's **gate** is the newest run of each active GitHub workflow among its runs on its default
  branch, **leaving out runs from a fork**: a fork's pull request reports its own branch as
  `head_branch`, so one named like the default branch would otherwise set the gate. A run is
  from a fork (`from_fork`, decoded in `api/internal/vcs/github/actions.go`) when its
  `head_repository` is another repository than `repository`, or is `null` on a `pull_request*`
  event (a deleted fork); fork runs stay in the list (`TestDB_CIGate`, `TestActionsClient_FromFork`).
  A bad `cursor` answers 400 "invalid cursor parameter", as the other lists do.
  `ci-runs` is in `reservedSlugs`, since the route is a first path segment.
  Responses name the repository through `ciRepoResponse`, never `model.SourceRepo`.
- E2E: `test/e2e/stubs/github/server.mjs` serves Actions fixtures for repositories named
  `ci-*` of `weaver-e2e`: four runs (one a fork's pull request on a branch named `main`, which
  the gate must leave out), a failed job whose log sits behind a redirect that refuses an
  `Authorization` header, and one disabled workflow. A `ci-flip-*` repository serves one run that
  is in progress until 10 s after its first Actions request, then failed, with a log that answers
  8 s late; `test/e2e/tests/projects/github-ci-run-refresh.spec.ts` opens it while it runs and
  waits, without a reload, for the failed step and the log. `CI_SYNC_POLL_INTERVAL` is 2 s in
  `docker-compose.e2e.yml`. `test/e2e/tests/projects/github-ci.spec.ts` reads the sync back
  through the API, `test/e2e/tests/projects/github-ci-page.spec.ts` and
  `test/e2e/tests/projects/github-ci-namespace.spec.ts` drive the pages (and the CI text rule's
  test), and `test/e2e/tests/admin/github-ci-sync.spec.ts` the admin card; they run the sync's and the
  read API's SQL and the log download end to end, which the fakes and the `TestDB_*` tests do
  not.
- **Pages**: `ProjectCIPage` and `ProjectCIRunPage` (routes of `ProjectDetailPage`, at `/ci` and
  `/ci/{repoId}/{runId}`) and `GlobalCIPage` and `GlobalCIRunPage` (at `/{namespace}/ci`, for a
  namespace's projects, and `/d/ci`, for every visible project) all draw `CIRunsView` and
  `CIRunView` (`web/src/components/ci/`). CI is not project-only: the sidebar's entry
  (`web/src/utils/sidebarNav.ts`) is enabled under Project = All, and a customer sees Support
  alone. **The page asks for the whole scope's summary**, whatever the filters, so the gate, the
  sync line and the repository choices stay put while the list narrows; the list is requested
  only once the summary lists a repository. **Filters live in the URL** (`repository`, `branch`,
  `state`; `web/src/utils/ciRuns.ts` converts both ways), so a filtered list can be shared, and a
  run's "Back to CI" returns to the list with them. A `repository` outside the scope is dropped
  from the URL. While a repository filter is set, the list waits for the scope's own summary, not
  the previous scope's placeholder. `useCISummary` polls the summary every 5 s while a repository
  is active, pending, syncing or, read with a credential, not caught up (an anonymous one's next
  sync is an anonymous interval away), else every 30 s, and every 60 s while sync is off
  (`ciSummaryPollMs`); when the newest `changed_at` moves the lists are refetched and cached run
  pages marked stale (`useRefreshCIOnChange`, mounted by the CI page and by an open run page, which
  watches its own repository's summary at the same poll, so a settled run re-run on GitHub
  refreshes without a reload). The sync line shows the newest sync, and a gate row whose
  own sync trails it by more than a minute, or that was never synced, shows its own
  (`ciGateRowSync`), so an old gate never reads as fresh. **The run page polls every 5 s**
  (`ciRunPollMs`) while the run is running, and after it failed for as long as its jobs are not
  copied, a job is shown running or a log is pending: a sync writes the run, then its jobs, then
  the logs, up to a minute apart, and a page that stopped at the first would keep "The log is
  still being fetched." until a reload. An administrator turns sync on and off and sets the intervals in
  the "GitHub CI" card (`CISyncSettingsCard`) of Admin → Integrations.
- **CI text is third-party text**: a run's name, title, branch, actor, job and step names and the
  log excerpt are drawn as plain React text, never as Markdown or HTML (see
  [`docs/claude/text-from-github.md`](claude/text-from-github.md)).
- **The MCP tool** `find_ci_runs` (`mcp/tool_find_ci_runs.go`, kind `read`) reads the same routes: each
  repository's gate and recent runs, or, given run IDs, those runs' jobs, steps and the end of each
  failed job's log.

#### Repository memories

Weaver keeps each catalog repository's Claude Code memory topic files as the source of truth,
one shared set per repository (design: `docs/superpowers/specs/2026-12-03-memory-store-design.md`).

- `memory_files` holds one row per repository and path, pointing at its current version;
  `memory_file_versions` is append-only. Each version records its content and SHA-256, its author
  (`claude`, `human` or `curation`), the user, and the Loom workspace, session and agent the
  writer sent. On `memory_files`, `deleted_at` means "currently deleted": a delete appends a
  tombstone version (content NULL) and sets it, and a later write to the path appends the next
  version number to the same row and clears it, so history survives.
- Last write wins per file: `MemoryRepository.Put` locks the file row (`FOR UPDATE`), reads
  the current version's hash in a separate statement after the lock, then numbers the next version, and content equal to the live current version writes
  nothing (`200` instead of `201`). At most 2,000 live files per repository
  (`MemoryMaxLiveFiles`): a write that would add another is `409 memory_file_limit_reached`, while
  edits and deletes still work. Loom keeps a refused file on disk and sends it again only when its
  content changes or its daemon restarts, and its one-time import skips a refused file for good.
- The server sets the author: a write by the `LOOM_AGENT_USER` user is `claude`, anyone else's
  `human`. No route writes `curation`.
- Reads follow the repository code-access rule (`resolveRepoAccess`,
  `api/internal/service/repo_access.go`, shared with `RepoCodeService`). Writes also exclude
  project viewers (`UserHasProjectWriteAccess`), with `403 memory_write_forbidden`.
- Claude's index file, MEMORY.md at the root of the memory directory, is never stored (`400 memory_index_not_storable`). `GET
  /repositories/{repoId}/memories` returns the live files and an index generated from each
  file's `name`/`description` frontmatter, at most 200 lines and 25,000 bytes.
- `GET /` also returns `can_write` (false for a project viewer), `ever_written` (true once any
  `memory_files` row exists for the repository, deleted ones included: Loom imports its local
  memories only into a store that is empty and was never written, so an emptied one is never
  refilled), and with `?include_deleted=true` a `deleted_files` list of tombstones (`path`,
  `version`, `version_id`, `author`, `deleted_at`); the live `files` are unchanged and never hold
  a tombstone.
- Routes, under `/api/v1/repositories/{repoId}/memories`: `GET /` (the set and index),
  `GET|PUT|DELETE /file?path=`, `GET /versions?path=&cursor=&limit=` (newest first, metadata
  only) and `GET /versions/{versionId}`.
- Search (design: `docs/superpowers/specs/2026-12-06-memory-search-design.md`): `GET
  /api/v1/memories/search?q=&repository_id=&limit=` and the MCP tool `find_memories`
  find text in every stored version of the memories of the repositories the caller
  can read, with Postgres full-text search (`websearch_to_tsquery`, ranked by `ts_rank`,
  snippets by `ts_headline` with matches marked `**…**`). With the memory graph on, the response and the tool output also carry a
  facts section (see **Fact search** in the memory graph section).
  - `memory_file_versions.search_vector` is a generated column over only the first 100,000
    characters of a version's content (migration `000077_memory_search`): `to_tsvector` fails
    past 1 MB (the worst measured 256 KiB file reaches 899 KB uncapped, and 4-byte text, which
    the cap does not bind, about 750 KB), and that error would fail the memory write itself.
    Text beyond 100,000 characters is not searchable.
  - One hit per file: the current version if it matches, else the newest matching version.
    `status` is `current`, `superseded` (a live file, an older version) or `deleted` (the file
    is currently deleted; the query excludes tombstones from matching with `NOT v.deleted`,
    because an empty vector would satisfy a negation-only query such as `-foo`).
  - With `repository_id`, access is `resolveRepoAccess` (a bare 404 when denied). Without it,
    the service takes `ProjectService.ResolveScope` plus the caller's namespace memberships and
    filters in SQL, copying `userProjectAccessQuery`'s same-namespace clause
    (`p.namespace_id = sr.namespace_id`) so a repository a project linked before it moved
    namespace stays hidden, as `resolveRepoAccess` hides it.

#### Memory facts

An optional pipeline reads each repository's memory topic files into a temporal knowledge graph
and gives the audit page, the ranked index and curation proposals their facts (design:
`docs/superpowers/specs/2026-12-07-graphiti-memory-curation-design.md`). It is off unless
`GRAPHITI_URL` and `GRAPHITI_TOKEN` are both set (`api/internal/config/graphiti.go`); setting
one without the other is a startup error. Weaver stays the source of truth: the graph is
derived and can be dropped and rebuilt from `memory_file_versions` at any time, no agent ever
calls the service, and MEMORY.md and `curation` versions are never fed back in.

- **The service.** `graphiti/` is a Python FastAPI service on `graphiti-core`, built only through
  `docker/Dockerfile.graphiti` (compose service `graphiti`, profile `graphiti`, port 8000,
  internal). It talks to FalkorDB (compose service `falkordb`, port 6379, internal, volume
  `falkordb_data`), keeping **one graph per repository**, so a rebuild is one graph drop. It
  extracts with an LLM (the Anthropic API by default, or any OpenAI-compatible endpoint) and
  embeds with Ollama's `nomic-embed-text`. The Go client is `api/internal/graphiti/client.go`.
  Only the API and worker call it, over a bearer token.
- **The queue is Postgres, not NATS.** One episode can take minutes, past the dispatcher's 30 s
  ack wait. `memory_graph_versions` holds a state per version (`pending`, `ingested`, `failed`,
  `skipped`) and `memory_graph_repos` a per-repository generation, lease and `caught_up_at`
  (migration `api/internal/database/migrations/000080_memory_graph.up.sql`; the curation
  backoff counter is in `api/internal/database/migrations/000081_memory_curation_backoff.up.sql`).
  Two periodic tasks, registered in `api/cmd/worker/main.go` only when Graphiti is configured,
  drain it under a time budget: `memory.ingest` (`MemoryGraphService.Ingest`,
  `api/internal/service/memory_graph.go`) discovers versions that have no state row, so turning
  the feature on backfills every existing version, then ingests one version per repository per
  turn, oldest first; `memory.curate` (`api/internal/service/memory_curation.go`) drafts
  proposals. A repository's lease keeps two worker replicas off it, and a rebuild bumps its
  generation so a result that was in flight is dropped.
- **Weaver reads only a copy.** Each ingest's edges are copied, in one transaction, into
  `memory_facts` and `memory_fact_sources` (the versions that state each fact). The audit page,
  flags, ranking and proposals are plain SQL over that copy, so they keep working while the
  service is down and can apply rules the graph does not have. The API probes `/health` in the
  background; when it fails the facts panel shows what it has with a "paused" note, and the
  worker skips a tick without spending an attempt.
- **What counts as invalid.** A file's current facts are those sourced by its latest ingested
  non-curation version (the view is built in `api/internal/service/memory_facts.go`). When an
  ingest result applies (`api/internal/repository/memory_graph.go`), an edge Graphiti expired
  records `invalidated_by_version_id`, except when the invalidating version is one of the fact's
  sources (the **same-version filter**: Graphiti resolving near-duplicates inside one file is not a
  contradiction). Invalidation is **sticky**: the fact stays invalid even if the statement that
  replaced it later disappears, and only two things clear it, deleting the invalidating file
  (the **deleted-invalidator** rule: nothing is written when the file is deleted, but the read in
  `api/internal/service/memory_facts.go` ignores an invalidation unless its version is live, meaning past its file's
  latest tombstone, so the facts it had invalidated read as valid again, as after a rebuild) and
  accepting a curation edit. A file is flagged when one of its current facts is invalid.
- **The Graph view** (`GET .../memories/graph`, `MemoryService.Graph` in `api/internal/service/memory_graph_view.go`) returns every fact in the copy, with entities named by their newest fact, and status from the same `computeFactView` as the facts panel (`valid`, and `current_in`, where empty means older). The web filters it client-side and draws it with Sigma.js on a Graphology graph, lazy-loaded: the canvas chunk holds Sigma and Graphology, and a Web Worker (`web/src/workers/memoryGraphLayout.worker.ts`, its own chunk) lays the graph out off the main thread (`web/src/utils/memoryGraphLayout.ts`): Louvain (`graphology-communities-louvain`, seeded so one graph gives one answer) detects clusters, ForceAtlas2 runs on each main component with links inside a cluster pulling harder than links between, the small components are set aside in a block to the right, and noverlap (`graphology-layout-noverlap`) removes overlaps. The worker returns positions and clusters; the canvas gives the largest clusters stable palette slots (`web/src/utils/memoryGraphClusters.ts`) and draws each node with a ring from `@sigma/node-border`. A filter or a theme change restyles nodes in place and never lays the graph out again.
- **The MEMORY.md index** (order in `api/internal/service/memory_rank.go`, lines and limits in
  `api/internal/service/memory_rules.go`; design:
  `docs/superpowers/specs/2026-12-30-balanced-memory-index-design.md`). Files are dealt in rounds,
  two feedback and then one each of user, project, reference and other, so that every type is
  listed however large another is. Within a type: unflagged before flagged, then the most recently
  written (`memoryWrittenAt`: an unedited file's own `modified` date before the time Weaver received
  it, and an import without one last), then path. When the lines don't fit in 200 lines and 25,000
  bytes, those over 250 bytes are shortened; when they still don't, the index is cut and its last
  line counts the files of each type it leaves out. It is computed per request, never cached. Once
  the repository's `caught_up_at` is set, facts take part: they flag files, and leave out one whose
  current facts are all invalid. The response's `index_source` says whether they did (`ranked`) or
  not (`frontmatter`, also with Graphiti off).
- **Proposals and `curation` versions** (`api/internal/service/memory_proposals.go`).
  After an ingest that touches a fact current in a live file, `memory.curate` finds invalid and
  duplicate facts in SQL, groups them by the files they touch, and asks the service to draft the
  smallest edit, validated against the requested paths, size and frontmatter. Drafts are stored in
  `memory_proposals` and `memory_proposal_files`, each pinned to the base version of every file.
  Accepting one, in a single transaction, writes a new version of every file with author
  `curation` (the only code path that does; no client can claim it), or answers
  `409 memory_proposal_stale` when a base moved. Reject and regenerate are the other two actions.
  Curation versions are skipped at discovery, so an accepted edit is never re-ingested; the
  facts it removed show as resolved until a newer version is ingested.
- **Fact search.** `GET /api/v1/memories/search` and `find_memories` add a `facts` section
  (`mode`, `results`, `truncated`) read from the `memory_facts` copy only, never from Graphiti, so
  it works while the service is down. Migration
  `api/internal/database/migrations/000082_memory_fact_search.up.sql` adds
  `memory_facts.search_vector` and `embedding` / `embedding_model`. The worker task `memory.embed`
  (`api/internal/service/memory_fact_embed.go`, only when `OLLAMA_URL` is set, on
  `GRAPHITI_INGEST_INTERVAL`) fills the vectors with `OLLAMA_MODEL` and re-embeds a fact whose text
  or model changed. Search (`api/internal/service/memory_fact_search.go`) runs one query that fuses a
  keyword list (any word of the query) and a cosine list (similarity of at least 0.5) by reciprocal
  rank fusion, behind the caught-up gate: only a repository whose `caught_up_at` is set has
  searchable facts (the SQL gate), and a search scoped to one that is still extracting answers
  `catching_up` with no results. Each result's validity, replacements and sources come from
  `computeFactView`, the same view as the audit page. `mode` is one of four values: `hybrid`
  (keyword and meaning), `keyword` (the query could not be embedded), `catching_up` and `off`
  (Graphiti is not configured, or reading the facts failed: the error is logged and the file hits
  are still returned). The API tries to embed the query with a 2 s timeout and falls
  back to keywords alone; it never reads the Ollama probe, so the work-item semantic search
  switch does not affect it.
- **Rebuild.** `POST /api/v1/admin/repositories/{repoId}/memories/rebuild` (system admin only,
  since it spends API money) drops the repository's graph, facts and state rows and supersedes
  its open proposals; the next discovery pass replays every live version. A rebuild forgets
  rejected proposals and curation fixes: issue keys embed Graphiti's edge UUIDs, which a re-extraction
  changes, so rejected issues are drafted again and facts an accepted curation removed come back as
  invalid until Claude or a person next writes that file. An hourly sweep in
  `memory.ingest` drops graphs whose repository no longer exists.
- **Data leaving.** With the default provider, memory file content goes to the Anthropic API;
  `LLM_PROVIDER=openai` against the Compose `ollama` keeps it local. Operator setup is in
  `MANUAL_INSTALL.md` section 11.

### Loom agent sessions

Optional (`LOOM_*`, `api/internal/config/loom.go`): a member starts a
[loom](https://github.com/aidan-bailey/loom) session from a work item, and the dock
(`web/src/components/dock/Dock.tsx`) shows it beside any page, in its agent view; the Agents
workspace (`web/src/pages/AgentWorkspacePage.tsx`, `/user/agents`) shows your agents in a rail
beside the chosen one's chat, and a live agent's side panel (its Mockup, Design, Plan, Changes and
Jobs tabs) as a third column that can widen over the chat. Loom runs on the same machine; the API
and worker reach its integration listener at `LOOM_URL` with a bearer token (`api/internal/loom`),
through `host.docker.internal` in Compose. The two Agents pages and the workspace also list your
open Weaver agent chats (any assistant agent but the Assistant, told apart by key, from `GET
/assistant/conversations` through `web/src/utils/agentChats.ts`), the pages' tables above the loom
rows and the workspace's rail, while loom is on or you have the assistant; with loom off they show
those chats alone and ask loom nothing, and their sidebar entry, palette entries and workspace link
show for that user too. The workspace has its own sidebar entry, after Feed (`userNavItems`'s
`agentWorkspace` option, which the sidebar and the palette's catalog both pass while loom is on or
the user has the assistant), badged with the agents that need an answer: loom's sessions plus the
agent chats, not the Assistant's own (`useNeedsYouCount`, `useWaitingAgentChatCount`). The rail
(`web/src/components/agent/AgentRail.tsx`) draws three groups, as the dock's list does: Needs your answer, then Finished, to review, then Agents (the rest), each
holding its loom rows before its chats (`railEntries`, `railGroups` in
`web/src/utils/agentWorkspace.ts`). A waiting row adds its reason and how long it has waited
(`feed.needsYou.waiting`, or `agent.wait.finished` for a finished one) under its title, read
against a 30-second clock (`useNow`, `web/src/hooks/useNow.ts`).
A row of either Agents table, a loom session's or a chat's, links to the workspace on its item
(`workspacePath`), the item's own namespace in the path, and a chat row also opens that chat in the
dock (`showChat`); beside the title each row has an Open item link
(`web/src/components/agent/AgentOpenItemLink.tsx`) to the item's page with no query, so the dock
follows the page by its own rule. The workspace shows any item its URL names, another user's agent
included: for a selection with no row of your own and a chat of yours on the item, the page reads that
item's session itself (`useAgentSession`, in the item's namespace) and shows the loom pane when it is
live, else the item's header (`workspaceMiddle`'s `session` argument).
A live session can be closed from its row as well as from its pane: the dock list's rows (`ListRow.closable`),
the rail's loom rows and both Agents tables carry a Close session control that asks first
(`CloseAgentModal`, whose Skip the wrap-up tick, `SkipWrapUpOption`, sends `skip_wrap_up` with the close). Every close request goes through `useCloseAgents` (`web/src/hooks/useAgentSession.ts`), which refetches what a close changes and tells the dock (`noteAgentClose`) which session was asked to close. A table's row draws `CloseAgentButton` (through `AgentRowClose`, both in
`web/src/components/agent/`), which owns its confirm; the dock list's and the rail's rows draw only the icon
(`CloseAgentIcon`), and the dock and the rail each own one dialog for whichever row is being closed, so a row
that re-renders, or moves to another group, never takes an open confirm with it. A dock-list row draws one close
control, never two: a ✕ that closes its chats (a busy one asks first), the circled ✕ for an agent with no chats, and,
when the row has chats and an agent the user may close, one ✕ named "Close {{item}}…" (`data-testid` `close-item`)
that opens `CloseItemModal` (`web/src/components/dock/`). `Dock` holds a single `DockDialog` state for the busy-close
confirm, an agent's close and an item's close, so no two are open; the item dialog takes a snapshot of the row and
keeps its own record of which parts are done, because the close's refetch re-renders or removes the row. It ticks
the chats and, for a finished agent only, the agent, closes the ticked parts together (`closeChats` and
`useCloseAgents`), drops a part that succeeded and keeps a failed one, ticked, with its error. The list and the
rail read the permission from the row's `can_answer`, the tables from the project's members
(`useAgentCanManage`); all of them gate on `canCloseAgent` (`web/src/utils/agentSession.ts`), so a closing
session or one whose close failed (the pane's Retry close) shows none. Closing every finished agent at once is one
text button, "Close finished agents", which shows from two such agents. The set is the user's own agents
(`finishedAgents`, `web/src/utils/agentSession.ts`: badge `done` and `canCloseAgent`, so never one that asks a
question). It sits at the end of the Finished, to review heading in the dock's list (only the rows the filter box
leaves) and in the rail, and in the header of both Agents tables beside the workspace link, where it is still only
the user's own agents, read from `useMyAgentSessions` and narrowed to the project and its namespace or, on the global
page, to the selected scope (`agentsInScope`, `web/src/utils/agentChats.ts`): a table lists other people's agents too,
and a header never closes those. `CloseFinishedModal` (`web/src/components/agent/CloseFinished.tsx`) takes a snapshot of
the agents, lists them ticked with an amber "Work not pushed or merged" on one that `hasUnsavedWork`, sends one close per
ticked row together (`useCloseAgents`, each with its item's real namespace slug, one Skip the wrap-up for all), drops a
row that succeeded and keeps a failed one ticked with its error. Who owns the dialog: the dock for its list (a
`finished` kind of the one `DockDialog` state), the rail for its own (one state with the row's close confirm, held
outside the groups, so a group that empties never takes it), and `CloseFinishedButton` for the tables, which keeps its
own dialog open whatever its agents become because a table's header does not unmount with the list. A finished agent (`agentBadge` `done`, body
`reply`) is closed from its Feed entry and from the dock's pin, which both render `NeedsYouAnswer`: a text Close
session button beside Approve, labelled Retry close with the pane's failure line above it after a failed close; an
agent that asks shows none there (its pane has one), and a closing one leaves the Feed and the pin, but for a close that
waits on a question (`closeWaitsOnYou`, below), whose entry shows the step's text and a Skip wrap-up button (the pane's
mutation, asking to confirm first as the pane does) in place of the reply, and only with `can_answer`.

- `AgentSessionService` (`api/internal/service/agent_session.go`) owns the rules. A start
  inserts the `loom_sessions` row first (the partial unique index `loom_sessions_active` allows
  one active session per item), mints a read+write key for the bot user (`LOOM_AGENT_USER`,
  30-day backstop expiry) and stores its ID, then asks loom to create the session with the
  prompt (`agent_prompt.tmpl`) and an `mcp_servers` entry carrying the key. Each step's failure
  undoes the ones before it. Only the item's assignee may start one, whatever their role
  (`agent_not_assignee` otherwise). The Start dialog reads loom's accounts, default account,
  plan usage, and model and effort choices with their defaults through
  `…/agent-session/launch-options` (loom's `launch-defaults` for the repository's workspace, plus
  the resolved `repository` a start would run in, with `home` true when it is the project's home
  repository), and a start may name an `account`, `model` and `effort`. Weaver stores the model and
  effort on the row (`loom_sessions.model`, `.effort`), since loom's session reports neither;
  workflow starts set none of the three, so they run on the workspace's settings. A start, by hand
  or by a transition, leaves the item's status as it is.
- A session may run as a session agent (`loom_sessions.agent_id`, migration `000119`): a hand
  start names it by key (`StartAgentInput.Agent`), a queued start by id (`agent_id`, as
  `StartAgentInput.AgentID`), and `resolveStartAgent` refuses a gone one, or one of another place,
  with `agent_session_agent_unknown`. The agent bot may not name one (`planStartFor` refuses it
  with `agent_session_agent_refused`): a session could then start another under a looser
  permission mode than its own. Each setting is resolved in order: account, model and effort are
  the start's value, else the agent's, else the workspace's; the permission mode is the agent's
  (none leaves it to the workspace); the tool set the session's MCP server gets as `WEAVER_TOOLSET`
  is the agent's, else `agent`. What the session writes with its key is marked "via <agent>" (see
  below). The agent's instructions travel in the first prompt as a `## Your role: <Name>` section
  between the Environment block and `## Task`; a start whose agent instructions plus task text pass
  `agentMaxTransitionPrompt` fails with `agent_session_agent_too_large`, before loom is called.
  Every session object the API returns carries `agent` (`key`, `name`, `icon`, or `null`), filled
  by `attachAgents` with one lookup per response, and a deleted agent still names its sessions.
  The web app shows a session that runs as an agent by its icon and name on the dock's loom tab
  (`web/src/components/dock/DockTabs.tsx`, from `dockTabs`' `loomAgent`), the session pane's header, the Agents pages' rows,
  the workspace rail and the needs-you feed (`web/src/components/agent/AgentMark.tsx`), and in the status label
  `agentStatusLabel` words, "<name>: <status>" (`web/src/utils/agentSession.ts`); an API older than
  agents sends none, which reads as a plain session, drawn as before.
- A session's status in the web app has one table, `web/src/utils/agentStatus.ts`, free of the API client.
  `sessionMeaning` maps a session to a meaning (`answer`, `finished`, `working`, `waiting`, `idle`,
  `stalled`, `unreachable`, `closing`, `ended`) in `agentBadge`'s order of checks, `MEANING_COLOR` gives each
  meaning its one colour, and `sessionWord` gives the word: Weaver's own for an ended, closing, starting or
  unreachable session (an ended row keeps the last label loom sent), else loom's `status_label` (`LOOM_LABEL_KEY`
  translates its twelve known labels, an unknown one shows as sent), else the badge's word ("Waiting on a job"
  for a verdict of `waiting`). The badge, the board and list pill, the dock list's row, the loom tab, the rail, the
  pin, the feed and the tooltips read it, and carry `data-agent-meaning` where a spec compares one agent across
  surfaces (`AgentStatusBadge`, `AgentIndicator`, the dock list's `dock-row-status`). `agentBadge` keeps the nine
  states that the close rules and `data-agent-status` read. A closing session is `closing` (gray) with the word
  "Closing", but for the one whose close waits on a question: `closeWaitsOnYou` (`web/src/utils/agentSession.ts`) holds
  when the close is at `wrapping_up`, not skipped, its wrap-up sent at or after the close was requested, and the
  row's loom `status` is `Prompting`. That one is `answer` (yellow), with the word still "Closing" and the step's
  text `agent.close.step.wrapping_up_prompting`; `waitKind` calls it `answer`, so it joins "Needs your answer" in the
  dock's list, the rail and the Feed, and `closeStepKey` reads the same facts. "Your turn" reads "Idle" in every locale.
  The same module holds the chat half: `chatState` reads an agent chat (`approval`, `needs_you`, `working`,
  `done`, `idle`, an approval tested first because `chatWaitsOnYou` holds for it too), `chatMeaning` maps it to the
  same meanings (an approval and a question are `answer`) and `chatWord` words it. The Agents pages' chat status, the
  workspace rail's chat rows and the dock's chat markers (`web/src/components/dock/chatMarkers.ts`: yellow for an
  answer asked, blue and pulsing for a reply under way, indigo for the unread dot that is not a status) read them, so
  an approval says "Waiting for your approval" on every surface.
- The prompt gains a "Status" section when the item's workflow has `agent_moves_items` on
  (`ItemWorkflowResolver`, `api/internal/service/item_workflow.go`, finds the workflow: the type's
  mapping in the project, else the project's default; `agentPromptStatusFor`,
  `api/internal/service/agent_prompt.go`, builds the data). The section names the workflow and the
  item's status, lists the workflow's statuses by display name and name and its allowed moves (at
  most `agentPromptMaxMoves`, then a count), and tells the session to move the item itself with
  `update_items`, to keep to its task's stages (or to the moves above when it has no task), and
  never to move it to the workflow's merged status (Weaver does that when the pull request merges)
  or to a cancelled-category status. The "How to work" list then no longer forbids a status
  change, and still forbids changing the assignee. With the setting off, or no workflow, the prompt
  is unchanged. Names are users' text, so each goes on one line with data tags neutralised, and a
  workflow that can't be read leaves the section out rather than fail the start. The API and the
  worker both build the resolver (`AgentSessionDeps.Workflows`), since the worker starts queued
  sessions.
- The prompt gains a "Finding code" section when the session's repository or a linked one has the
  code graph or code intelligence on (`agentReposWith`, `api/internal/service/agent_session.go`,
  once per switch). It has a paragraph for each set of tools that has a repository, the graph's
  first, each naming only the repositories with its own switch on; the symbol tools' paragraph says
  to use them before grep. A paragraph that names the session's own repository adds that its tools
  read the default branch, not the worktree. The symbol tools' paragraph falls back to `grep` when
  it names the session's own repository, else to `search_code`. For exact definitions and callers
  the graph's names what works for the repositories it lists (`graphExact`,
  `api/internal/service/agent_prompt.go`): the symbol tools where they answer, else `grep` for the
  session's own repository and `search_code` for a linked one.
- Memory sync: at each start the API alone (`LoomWeaverConnector`,
  `api/internal/service/loom_weaver.go`, started from `api/cmd/server/main.go` beside
  the HTTP server) mints the bot a read+write key with no expiry, named `loom memory sync`, and sends it
  with `LOOM_AGENT_WEAVER_URL` to loom's `PUT /api/v1/weaver`, which loom's memory syncer then
  calls the memory routes with, so its writes are `claude`'s. It retries with backoff (1 s,
  doubling to 30 s) through loom being down, a 5xx, 401 or 404, and a missing or inactive bot
  user, re-sending the one key it minted; a 400 is final, and revokes that key. Only after loom
  answers 2xx does it revoke the bot's other `loom memory sync` keys, since loom pauses its sync
  on a 401. The worker never runs it: two processes would revoke each other's keys.
- A start needs exactly one linked repository (`agent_multiple_repos` otherwise): a session works
  in one repository's worktree. An item with none or several runs in the project's home
  repository instead when the start allows it (`StartAgentInput.AllowHomeRepo`; the hand-start
  handler always does), and `pickRepo` refuses with `agent_repo_not_home` when the caller named
  another repository. `POST …/items/{itemNumber}/split` (`WorkItemService.Split`,
  `api/internal/service/workitem_split.go`) turns a multi-repo item into one item per repository,
  each blocking the original and taking its repository link; a failed step undoes the earlier
  ones (no transaction). The home repository is `projects.home_source_repository_id`
  (`PUT …/projects/{projectKey}/home-repository`); it is cleared three ways: unassigning the
  repository from the project (the composite foreign key to the project's repository assignments,
  `ON DELETE SET NULL`), moving the project to another namespace (which clears every assignment,
  through the same key), and deleting the repository (`DeleteRepo` clears it in its transaction).
- A start with `StartAgentInput.ContinueBranch` (an action with `continue_branch`; never a hand
  start) continues the item's newest branch in the picked repository (`continueBranch`,
  `api/internal/service/agent_session_branch.go`). It cuts a new branch when the item has no such
  session, the branch has a merged pull request, it has a closed one and none open, or it has no
  open pull request and the mirror lacks the branch. Otherwise `loom.CreateRequest.Branch` carries
  the branch, and a refusal fails the start. Once loom accepts the create, or `ConfirmStart` adopts
  it (unless the adopted row already runs on another branch), the branch's open pull request moves
  to the session (`MoveToSession`, no event). `PullRequestService` keeps one open pull request per
  repository and head branch on every open path (Open, Reopen, the agent's `open_pull_request`,
  which answers the branch's open one), and `OpenableSessions` lists a session with its branch's
  open pull request. A queued start carries the switch in its row and the worker's start passes it
  on; the worker gets the mirror and the pull request store for this, as the API does.
- The relay (`…/items/{itemNumber}/agent-session`, `/turns`, `/send`, `/asks/{ask}/answer`) passes
  loom's JSON through unchanged; the frontend's `web/src/api/loomTypes.ts` copies loom's types.
- `…/agent-session/stream` (`AgentSessionHandler.Stream`) is an SSE relay of loom's integration stream.
  Its frames are `ready {live}` first, `live {live}` when the feed's live state changes, `session` and
  `turns` (each carrying only `{namespace, project_key, item_number}`, so the browser re-reads through
  the routes above) and a `: ping` comment every 15 s. Access is the session view's. The API reads loom
  through one feed (`api/internal/service/agent_feed.go`, started by `AgentSessionService.RunFeed`): a
  single loom stream per API process, opened while a browser listens and kept 30 s after the last one
  leaves, with the state stored before each signal goes out. A loom 404 (`ErrStreamUnsupported`, an
  older loom) or a 401 turns the feed off, so the chat polls and the feed retries every 5 min, counted
  only while someone listens; nothing the stream says or answers ends a session row. The web keeps one
  stream per item per tab (`web/src/hooks/agentLiveStore.ts`) and slows the chat's 5 s polls to 30 s
  while it is live, unless a queued start or a close is pending (`agentStreamCovers`). The browser
  reopens a stream that ends after a backoff (`web/src/hooks/useAgentLive.ts`), ends and reopens one
  that stays silent, pings included, for 45 s (`AGENT_STREAM_IDLE_MS`), and stops retrying on a 4xx
  refusal, which a retry would not change: the polls carry the page.
- `…/agent-session/mockup` (`AgentSessionHandler.Mockup`) relays the brainstorm companion's current page
  and differs from the other routes in two ways: a loom 404 (an older loom without the route, or a session that isn't this token's; no screen is a 409) becomes
  `agent_mockup_unavailable` and never ends the row, and the web draws the HTML only from a string, in a sandboxed
  frame under a content policy (`web/src/utils/agentMockup.ts`; `docs/claude/session-written-html.md`). The Agents
  workspace's third column is a side panel (`AgentSidePanel`, `web/src/components/agent/AgentSidePanel.tsx`) with
  Mockup, Design, Plan, Changes and Jobs tabs (Mockup, Design and Plan show only while the session has one; Design and
  Plan are its flows' documents), which widens over the turn list and sits behind header buttons below the `xl`
  breakpoint; its rules live in `web/src/utils/agentPanel.ts`.
- `…/agent-session/diff?against=` (`AgentSessionHandler.Diff`) relays loom's `GET /sessions/{id}/diff`
  (`{base, head, against, files}`) unchanged. `against` is optional: `base` (the work against the session's base
  commit, what a request without it gets) or `head` (only what isn't committed, which the Changes tab asks for);
  any other value is 400 `agent_diff_against_invalid`. A loom older than the mode ignores it and answers without
  `against`, which the Changes tab reads as the full diff. As with the mockup, a loom 404 becomes
  `agent_diff_unavailable` and never ends the row; a body that isn't valid JSON (cut at the client's 8 MiB cap)
  becomes `agent_diff_unreadable`.
- `…/agent-session/document?plan=&doc=` (`AgentSessionHandler.Document`) relays loom's
  `GET /sessions/{id}/flow/doc` (`{path, blocks, cut}`) for `doc` `spec` or `plan` of the flow whose plan file
  is `plan`, unchanged. A loom 404 (an older loom without the route) becomes
  `agent_document_unavailable` and never ends the row; a body that isn't valid JSON becomes
  `agent_document_unreadable`; a missing `plan` or any other `doc` is `agent_document_invalid`. The side
  panel's Design and Plan tabs draw it as elements and text nodes through `LoomMarkdown`, never as HTML
  (`web/src/utils/agentDocuments.ts` lists the session's documents from loom's `flows`;
  `web/src/components/agent/AgentDocument.tsx`).
- `…/agent-session/land` (`AgentSessionHandler.Land`) relays loom's `POST /sessions/{id}/land` and answers
  `{base, head, already, notices}` unchanged. The body is optional: `{"head"}` (a full lowercase hex commit
  hash) names the commit the reviewer saw, and the web sends it only when the diff on screen carried one (loom's
  diff reports a head from ADEVT-913 on; before that the land is unguarded and the dialog says so), so loom
  refuses the land if the branch has moved since. The call has its own 45 s `loom.LandTimeout`. A loom 404
  becomes `agent_land_unavailable` and never ends the row; an answer that never arrived or can't be trusted
  (the connection dropped or timed out after the request left, any loom 5xx, above all the 503 loom answers once
  a land has run 30 s while it carries on, or a body that wasn't JSON) becomes `agent_land_unconfirmed`, and a
  repeat is safe because a landed branch answers `already`. A land loom confirmed (a repeat that answers
  `already` included) stores the `base` and `head` it answered and the time on the row (`recordLand`, `landed` in
  the session JSON); a refusal or an answer lacking either stores nothing, and a failed store is logged and
  never fails the land.
- `…/agent-session/push` (`AgentSessionHandler.Push`) relays loom's `POST /sessions/{id}/push` and answers
  `{notices}` unchanged. It takes no body. Loom commits every uncommitted change in the session's worktree
  (`git add .`, commit hooks skipped) and pushes the session's branch to origin. The call has its own 45 s
  `loom.PushTimeout`. A loom 404 becomes `agent_push_unavailable` and never ends the row; an answer that never
  arrived or can't be trusted (the connection dropped or timed out after the request left, any loom 5xx, above
  all the 503 loom answers once a push has run 30 s while it carries on, or a body that wasn't JSON) becomes
  `agent_push_unconfirmed`, since the push may still be running. A push loom confirmed stores the time it ran
  and forgets the head of an earlier push (`recordPush`, `pushed` in the session JSON); a failed store is logged
  and never fails the push. The wait for the agent's turn is
  the web's gate alone; the API relays a push whenever it is asked.
- `…/agent-session/jobs/{job}/log` (`AgentSessionHandler.JobLog`) relays loom's
  `GET /sessions/{id}/jobs/{job}/log` (`{text, start, end, cut, reset}`, from `after` or the tail) unchanged.
  A loom 404 is `agent_job_log_unavailable` and never ends the row; a 409 (the job isn't the session's, or
  left the queue) is `agent_job_log_gone`. A `job` that isn't a positive int64, or an `after` that isn't a
  non-negative one, is a 400 and loom isn't called.
- The worker's `loom.sync` periodic task (30 s) stores each active session's status, group and
  verdict (and loom's `since` for the status, as loom wrote it, in `loom_sessions.status_since`;
  every session row in the API answers it as `status_since`, null until loom sent one; likewise loom's
  own word for the status, its `label` ("Asks you", "Working"), as loom wrote it, in
  `loom_sessions.status_label`, answered as `status_label` and null from a loom that sends none), ends a
  session loom no longer has, gives up a start that never got loom's ID, and revokes the ended session's key. Every read of loom's session stores its usage block
  (`loom_sessions.usage`: cost at API list prices, tokens and the plan share) through `applyState`
  and `storeUsage`: `loom.sync`, the item view's live read, the prompt read and `loom.close` (so a
  session closed through Weaver keeps the figure from the read that preceded its kill). A read
  with no block keeps the stored figures, a block older than the stored one (by its `at`) is
  dropped, so a live read that lands after the close machine's read cannot replace its figures,
  and an ended row's figures never change (the write is
  `WHERE ended_at IS NULL`), so they are its final cost. Every such read also stores where the
  session's work went (`storeWhereabouts`, `SetWhereabouts`): the branch's head, `ahead` (the
  commits ahead of the base, with the head they were counted at, so a count made at another head
  is not sent) and the pull request, on every read until the row ends. A read that lacks one of
  these keeps the stored value. After a push, the first read at least 4 s later (`pushHeadSettle`)
  records the head it sent. The same write stores loom's `push` block (`loom_push_head`,
  `loom_push_at`, `loom_push_error`, `loom_push_error_at`) under the same keep and freeze rules,
  and a reported head with no error clears a stored error. A pushed head that differs from the
  stored one requests a mirror sync of the session's repository (`requestMirrorSync` through
  `AgentSessionDeps.Mirrors`, set in the server and the worker only with the mirror on), with no
  metadata sync, so a pushed commit reaches the mirror within one read plus
  `MIRROR_POLL_INTERVAL`. Loom's `head` is not the trigger: it moves before the push finishes. The
  branch itself is stored once, and only while merge tracking is on (`storeBranch`, below). The
  session JSON always carries `branch`, `head`, `ahead`, `pr`, `landed` and `pushed`, null when
  unset; `pushed` is the later of Weaver's own Push (`pushed_at`, with the head the settle read
  recorded) and loom's (`loom_push_head` and `loom_push_at`), so the where-the-work-went line
  covers loom's push-on-commit. Every relay but the mockup, the diff, the document, the land, the
  push and the job log ends the row at once on a 404.
- The worker's `loom.merges` periodic task (`LOOM_MERGE_INTERVAL`, 5 min; only with loom and
  `MIRROR_DIR` both set, its own task so a slow history read never delays `loom.sync`) records when
  each agent session's branch was merged (`loom_sessions.merged_at`, `merge_commit`) from the
  repository mirror, never from loom. Every read of loom's session stores the branch it reports
  (`storeBranch`, `loom_sessions.branch`), once: a stored branch is never replaced. A branch is
  stored only while the mirror is on (`AgentSessionDeps.TrackMerges`, set in the server and the
  worker) and for a session that has a repository; otherwise the session's merged state is
  unknown, and the graph shows neither the branch nor a merge state. The pending set
  (`LoomSessionRepository.PendingMerges`) is the sessions with a branch, no `merged_at` and a live
  repository, either running or ended within 30 days. `AgentMergeService.Advance` runs one
  `git rev-list` per repository (`gitmirror.Reader.MergeCommits` on the default branch, since the
  repository's oldest pending session began), and gives each session the oldest merge commit after
  its `created_at` whose subject contains `Merge branch '<branch>'`. `SetMerged` writes only while
  `merged_at` is null, so the first merge found stays. A run stops after `agentMergeBudget` (1 min);
  the repositories it did not reach wait for the next. A repository without a mirror is skipped and
  its sessions stay unknown. Accepted limits: a squash or fast-forward leaves no merge commit, a
  rewritten subject or a merge into another branch does not match, and work committed after the
  merge is not seen.
- **Loom's workspace for a repository** (`LoomWorkspaceService`, `api/internal/service/loom_workspace.go`):
  loom clones a repository from Weaver's hosted copy, and a workspace's origin moves between the copy
  and GitHub. Weaver's half is described here; loom's (the clone, the credential helper, the remote
  `github` it keeps beside `origin`) is built under ADEVT-1552 in loom's repository, against section 3
  of `docs/superpowers/specs/2026-12-16-loom-clones-from-weaver-design.md`. Weaver asks through
  `loom.Client.EnsureWorkspace` (`PUT /api/v1/weaver/repositories/{repo}/workspace`) and
  `SetWorkspaceOrigin` (`PUT …/origin`), each bounded by `loom.OriginTimeout`, and reads each
  workspace's `origin` from loom's workspace list. A loom 404 or 405 on either route is
  `loom.ErrWorkspaceSetupUnsupported`, an older loom, and a workspace entry without `origin` is read as
  `unknown`; neither ends or changes any `loom_sessions` row, and `loomError` does not map `ErrNotFound`.
  - **`repository_loom_setups`** (migration `000116`) holds one row per repository whose workspace is
    being set up, and exists only while a set-up is wanted: `state` (`pending`, `cloning`, `failed`),
    `error_key`, `detail` (loom's own text), `retry`, `attempts`, `next_attempt_at`, `attempted_at`. The
    row is created by `SourceRepoService.CreateNamespaceRepo` when `SetLoomSetups` was called, which
    `api/cmd/server/main.go` does only with loom configured and hosting on (`MIRROR_DIR` set: loom
    clones from Weaver's copy, which with hosting off never exists). A repository created with loom
    or hosting off, or before the migration, therefore has none and is never set up by itself; only
    "Set up in loom" gives it one, and with hosting off that answers `loom_hosting_off`.
    `UpdateNamespaceRepo` drops the row whenever its input carries `loom_workspace`, even unchanged,
    so a workspace removed on purpose is not made again. `Complete` drops the row whether or not it
    stores anything, and is one statement that sets `loom_workspace` only where none is set (and the
    repository is live), so a workspace picked by hand is never overwritten.
  - **The worker's `loom.workspaces`** (`LoomWorkspaceService.Advance`, every 30 s, its own task so a slow
    clone request never delays `loom.sync`, registered only with loom configured and `MIRROR_DIR` set) takes up to
    `loomWorkspaceBatch` due rows of live repositories that a project uses, that have no workspace and
    whose copy has synced once, and stops after `loomWorkspaceBudget`. It first checks that the Loom
    Agent may push to the repository (`resolveRepoWriteAccess` for that user): if not, the row is
    `failed` with `loom_agent_no_repo_access` (or `agent_user_missing`), loom is not called, and the
    row is checked again in `loomSetupPoll` (15 s, under the task's 30 s interval so the next run
    finds the row due), with no failure counted. Otherwise it calls
    `EnsureWorkspace` with `retry` true when the row asks for it or has failed, and by the answer:
    `ready` stores the workspace's name; `cloning` records `cloning` and asks again in
    `loomSetupPoll`; `failed` records `loom_clone_failed` with loom's text; a 409 (`RejectedError`)
    records `loom_setup_refused` with loom's reason; a loom 404 or 405 records
    `loom_workspace_setup_unsupported`, asks again in `loomSetupUnsupported` and ends the run; an
    unreachable or unauthorized loom records nothing and ends the run, so the next run tries again;
    any other answer (a loom 5xx, a body that can't be read, `ready` with no name, an unknown state)
    is logged and the row is postponed by `loomSetupRetryFloor` (`LoomSetupRepository.Postpone`: its
    state, error and failure count stay), so it neither starves the rest of the batch nor fills the log.
    A failure that loom answered counts toward the backoff: the next call waits
    `loomSetupRetryFloor` doubled per earlier failure, up to `loomSetupRetryCeiling`. Clicking "Set
    up in loom" or "Try again" makes the row `pending`, due now, with the failure count cleared and
    `retry` true. A fresh clone takes two runs, one answering `cloning` and a later one `ready`; a
    workspace loom already has for the repository (an adopted one) is `ready` on the first.
  - **Routes**, under `/api/v1/namespaces/{slug}/repositories/{repoId}`, for a namespace owner or
    admin (`resolveNamespace`, the rule for setting `loom_workspace`; a repository of another
    namespace is 404, and loom off is 503 `loom_not_configured`). Each answers
    `{workspace, origin, setup: {state, error, detail, at}, warning}` through named response structs:
    `GET …/loom` reads it; `POST …/loom/setup` makes the repository's row `pending` with `retry` true
    (409 `loom_setup_has_workspace` when it has a workspace, 409 `loom_hosting_off` with hosting
    off); `PUT …/loom/origin` with `{target}` of
    `weaver` or `github` (400 `loom_origin_target_invalid` otherwise) asks loom to move the
    repository's workspace and answers the state read again, with loom's `warning`. A move needs a
    workspace (422 `agent_repo_no_workspace`), and a move to Weaver is refused before loom is called
    with hosting off (409 `loom_hosting_off`), when the copy has never synced (409 `loom_repo_not_synced`) or the Loom Agent may not push
    (409 `loom_agent_no_repo_access`, or `agent_user_missing`); loom's own refusal comes through as
    `loom_rejected`. A move whose answer never arrived or can't be read is 503
    `loom_origin_unconfirmed`, since it may still be running, and an older loom is 503
    `loom_workspace_setup_unsupported`.
  - **`origin`** is one of `weaver` (loom's `weaver` with this repository's ID), `other_copy` (on Weaver,
    but another repository's copy), `github` (loom's `other`), `none` and `unknown`, or `null` with no
    workspace. It is read from loom's workspace list on every call, and a loom that can't be asked or
    doesn't list the workspace makes it `unknown`, never an error.
  - The repository edit dialog's Loom area (`web/src/components/repositories/RepositoryLoomState.tsx`,
    its choices in `repoLoomView`, `web/src/utils/repoLoom.ts`) shows the state line under the workspace
    picker: "Pushes to" Weaver or GitHub with the move button and its confirmation, or the set-up's
    state with "Set up in loom" or "Try again", polling while a set-up is `pending` or `cloning`.
    `other_copy`, `none` and `unknown` show a line and no button.
- `GET /{namespace}/projects/{projectKey}/agent-sessions` (`AgentSessionService.ListForProject`)
  returns each item's latest row, as `LatestForItem` picks it, for the List and Board status pill
  (`web/src/components/agent/AgentIndicator.tsx`). It reads only the rows `loom.sync` keeps
  fresh and never calls loom, so the views poll it every 30 s.
- `GET /{namespace}/projects/{projectKey}/agent-sessions/active`
  (`AgentSessionService.ListActiveForProject`) returns the project's active sessions, newest
  first, joined with each one's item number and title and repository name, for the project's
  Agents page (`web/src/pages/ProjectAgentsPage.tsx`). It reads the same synced rows and is polled
  every 30 s too.
- `GET /agent-sessions/accounts` (`AgentSessionService.AccountUsage`) relays loom's per-account
  plan usage from `/launch-defaults`, for the Agents pages' account bar. It is shown only to callers
  with a write role in a scoped project that has a repository with a loom workspace, and a system
  admin qualifies. A system key, and anyone without a write role in such a project, get 403 whether
  or not loom is on; with loom off a qualifying caller gets an empty list and nothing is asked.
- `GET /user/agent-sessions/needs-you` (`AgentSessionService.ListNeedsYou`) returns the active
  sessions waiting on the user (`needs_you`, or `your_turn` with verdict `done`, and not closing; or a
  closing one at `wrapping_up`, not skipped, its wrap-up sent at or after the close was requested and
  `status = 'Prompting'`, ordered with the needs-you rows: `needsYouForUserQuery`) on items assigned
  to them, in projects where they hold a read role, across namespaces. It never calls loom. The
  Feed polls it every 30 s and the nav badge shares the query. The Feed lists them in two sections
  (`NeedsYouFeed`): "Needs your answer" (`feed-answer`: the `answer` rows, then the item chats that
  need an answer, `useWaitingChats`) and "Finished, to review" (`feed-review`: the `review` rows,
  then the chats judged done, `useFinishedChats`), each left out when empty; a closing row is in
  neither, but for the close that waits on a question, which is in the first, and each entry's time reads from the one 30 s clock `useNow`. The sidebar's Feed badge
  and the top bar's Agents count (`useNeedsYouCount`, `useWaitingChatCount`) count only the agents
  and chats that need an answer (`needsYouBadge`), never a finished one. Each Feed entry reads its item's
  session live (5 s) and refreshes the list once loom shows it no longer waiting (for a closing
  session: once its close no longer waits on a question, or loom says it is no longer `Prompting`), because `Send`
  and `Answer` don't store state. While namespaces are disabled, sessions in non-default
  namespaces are still listed (as the Inbox lists them) but their per-item reads 404 until
  namespaces are re-enabled.
- `GET /user/agent-sessions` (`AgentSessionService.ListMine`) returns the caller's active sessions
  on items assigned to them, closing ones included, in projects where they hold a read role,
  across namespaces, in the order the dock's list keeps. The order is waiting on you first, then
  oldest first. The dock (while open) and the workspace poll it every 30 s, and refresh it and the
  needs-you list when the shown session's live read disagrees with its row.
- Closing a session (`POST …/agent-session/close`, `AgentSessionService` in
  `api/internal/service/agent_session_close.go`) only marks the row; the worker's `loom.close` periodic task (30 s, its own task so a slow copy never delays `loom.sync`) then moves it
  through the `close_step` machine (`wrapping_up`, `pausing`, `waiting_jobs`, `copying`,
  `archiving`, `killing`, then `closed`, or `failed` with a `close_error`), as far as loom allows
  in one run. The first step, `wrapping_up`, waits out a turn the agent is running (loom `status`
  `Running` or `Loading`), finds or creates the project's `Minors` milestone, sends the agent one
  message asking it to post its "Rulings I made" as a comment and file each deferred minor in
  Minors related to the item, then waits until that turn finishes (loom reports `Ready` with a
  newer `since`); `close_wrap_up_sent_at` and `close_wrap_up_since` keep the message from being
  sent twice. A close requested with a final prompt (`close_prompt`, set when a workflow transition
  ends the session) first sends that prompt, once loom is `Ready`, as its own turn, waits for that
  turn to end, then sends the wrap-up; `close_prompt_sent_at` and `close_prompt_since` record the
  send (ADEVT-122 reads them), and such a close's step budget is doubled. The step also ends when
  the timeout from the close request passes (10 minutes, or 20 with a final prompt), when the user
  chooses Skip wrap-up (`…/agent-session/close/skip-wrap-up`), when the session is paused in loom
  or has no agent to ask (including one waiting on a person before the message is sent), when less
  than 2 minutes of the timeout remain to send the wrap-up (8 minutes after the request without a
  final prompt, 18 with one), or when the work item is gone. With a final prompt, the prompt itself
  must go out within the first 8 minutes (`agentWrapUpTimeout - agentWrapUpMinWindow`). The close then pauses
  the session, waits for its running jobs (or until the user chooses Copy now), copies every
  conversation and subagent transcript from loom's `/turns?of=` pages, stores loom's chats zip,
  and kills the loom session; the `killing` step reads loom once more first, so the row keeps the last
  head, ahead count and pull request (and the branch, if none was stored yet and merge tracking is on).
  Each step is safe to re-run. The request takes an optional body `{"skip_wrap_up": true}` (one
  JSON object with no other field; no body means `false`): `RequestClose` writes `close_skip_wrap_up`
  in the same statement as the close, so the row never shows `wrapping_up` waiting. On a session
  already closing at `wrapping_up` the flag is set as `…/close/skip-wrap-up` sets it, and at any later
  step the request changes nothing. The files live in object storage under
  `loom-archives/<loom_sessions row id>/` (`session.json`, `conversations/<id>.json`,
  `agents/<conversation>/<agent>.json`, `chats.zip`), and one `loom_session_chats` row per copied
  chat records its kind, loom id, agent type, turn count and storage key. The archived chats are
  read back through `…/agent-session/archives` and the zip through its download route. The worker
  therefore opens object storage (`STORAGE_*`, as the API does) at startup.
- The worker's `loom.documents` periodic task (`AgentSessionService.SyncDocuments`,
  `api/internal/service/agent_session_documents.go`, 30 s, its own task so a slow document read
  never delays `loom.sync` or `loom.close`) keeps Weaver's copy of what an active session's agent
  wrote. A document is a flow's design (`kind` `design`, the flow's `spec` file) or its plan
  (`plan`, once the flow is past the design stage), as loom's session read reports its `flows`; a
  flow loom marks `unreadable` has none, and one a spec two plans share is copied once. The copy is
  one `loom_session_documents` row per session row, kind and path
  (`api/internal/database/migrations/000098_loom_session_documents.up.sql`,
  `api/internal/repository/loom_session_document.go`), with loom's `updated` stamp, `cut` and size,
  over loom's `flow/doc` JSON stored as `loom-archives/<loom_sessions row
  id>/documents/<kind>/<escaped path>.json` (`documentKey`,
  `api/internal/service/agent_session_close.go`). A document is read again only when its stamp
  changed, and a run stops after a minute (`agentDocumentsBudget`) or when loom can't be reached;
  the rest waits for the next run. The close's `copying` step makes a last copy through the same
  `copyDocuments`, best effort: its result is discarded, so a document loom refuses never holds the
  close and the worker's last copy stands, and a row one call is copying is left to that call. A
  stored copy is never deleted or emptied because loom stopped reporting the document or a session
  ended; the row cascades with its session row and the stored object stays. A document loom refuses
  (a 4xx but not found, or a body it can't read) is remembered by its row, kind, path and stamp,
  with the time, in memory (`docSkips`) and not asked for again until the document changes or
  `agentDocumentRefusalTTL` (ten minutes) has passed, since loom's 409 covers states that pass; a
  restart forgets it. The close's last copy (`copyDocuments` with `force`) asks whatever is
  remembered. The copies are read back through `…/agent-session/documents`
  (`AgentSessionHandler.ListDocuments`: the item's sessions that have documents, newest first) and
  `…/agent-session/documents/{documentId}` (`AgentSessionHandler.StoredDocument`: the stored JSON,
  `agent_document_not_found` for one of another item), behind the item page's Documents tab
  (`web/src/components/agent/ItemDocuments.tsx`). Both routes work with the integration off, as the
  archives do; the tab is hidden while the list is empty.
  `test/e2e/tests/workitems/agents-workspace-documents.spec.ts` covers the tabs and the item page.
- The worker's `loom.transition_outputs` periodic task (`TransitionOutputService.Advance`, 15 s, its
  own task so a slow transcript read never delays `loom.sync` or `loom.close`) collects the reply
  of each pending transition action run whose action has `post_output_as_comment` set, and posts it
  as a comment from the agent bot exactly once. A run whose session has sat idle (not Running,
  Loading or Prompting) for `LOOM_TRANSITION_OUTPUT_TIMEOUT` (30 minutes by default) without a reply is
  given up; a working agent never loses its reply, and a wait without loom's status never times out. A close holds its pause
  while the session has a pending run and loom reports Ready, capped at the wrap-up budget plus
  2 minutes.
- The worker's `loom.queued_starts` periodic task (`QueuedStartService.Advance`,
  `api/internal/service/agent_session_queued_start.go`, 15 s, its own task so a start's 60 s loom
  create never holds up `loom.close`) carries out the `start_session` actions a status move could not
  finish. One row per item in `agent_session_queued_starts` (state `queued`, `starting` or `failed`;
  `wait_for` says what it waits on `after_session_id` for, and that column is null for a start that
  waits on nothing). A later `end_session` action cancels a `queued` row, a later queued start replaces
  it, any newer session supersedes it, and it runs only while the item is in the move's `to` status
  and the mover is active; each is checked before every try, not only the first. A row waiting
  for a session to be `closed` has no limit on that wait; one waiting for `ready` gives up an hour
  after the move. The task starts the session
  as the person who moved the item, with the rendered prompt, and records the run on the item's
  Activity tab ("ran action N"); a close that fails for good fails a start waiting for `closed` in
  the same statement, and a start waiting for `ready` goes on waiting on the session, which is active
  again. The Agent tab shows a pending or failed start
  (`web/src/components/agent/AgentQueuedStart.tsx`), also for an item with no session.
- A queued start's failures come in two kinds (ADEVT-867). The loom client tells *never connected*
  (`loom.ErrNotSent`, learned from `httptrace`'s `GotConn`, and still an `ErrUnreachable`) from *no
  clear answer* (the request went out, then a timeout, a dropped connection or a 5xx), and from
  *refused* (400, 401, 404, 409). Only a workflow start (one a `start_session` action began, at the
  move or in the worker; `StartAgentInput.QueuedStartID`) retries; a hand start and a `prompt_session`
  action undo and fail as before.
  - A create that never connected is undone (row deleted, key revoked) and tried again later. A create
    with no clear answer keeps its session row and agent key, and the row carries the queued start's
    ID (the *mark*, `loom_sessions.queued_start_id`, written in the insert; no foreign key, since the
    queued start may be replaced first). A create loom refuses, 401 included, or a check `Start` makes
    that fails (not the assignee, no repository) fails the start with no retry.
  - **Confirming.** The next try for a marked row with no loom ID is a *to-be-confirmed session*:
    `ConfirmStart` (`api/internal/service/agent_session_confirm.go`) asks loom for the workspace's sessions with the row's
    title (`FindSessions`, `GET /api/v1/sessions?workspace=&title=`) that no other Weaver row holds and
    that loom created at or after the row's `created_at`, to the whole second. One found is adopted:
    its ID goes on the row and the start is done, recorded as for any worker start. None found while
    the start is wanted creates again on the same row, with a new key, after `Start`'s checks. Weaver
    relies on ADEVT-871's atomic title check in loom's core, which ships with the lookup, so that a
    first attempt that lands late cannot become a second session; on an older loom the lookup fails
    first (404 or 405), so a create-again never runs there. A 409 drops the new key and looks up again
    in the same try: a session found is an earlier attempt's and is adopted, and none found fails the
    start with `loom_rejected`. Of the failures a refused create gives, only `loom_rejected` discards
    the kept row. The first create's key is the row's own (`api_key_id`); the key of each create-again
    that got no clear answer is kept beside it (`pending_key_ids`), and an answered create-again makes
    its new key the row's own and revokes the earlier ones. When a session is adopted and Weaver can't
    tell which key it carries (no create-again was answered), every key stays valid until the session
    ends and is revoked with it. A session that is found is always adopted, never killed, even when
    nothing wants the start any more. Confirming compares loom's `created_at` with the row's to the
    whole second, so it assumes loom, Postgres and Weaver share one host's clock (true today); a skew
    over a second can hide the first attempt's session.
  - **A lookup that fails** is wrapped in `errLookupFailed` and is a failed try, retried, whatever the
    cause (never connected, no clear answer, 400 or 401); while the start's own row exists, an unkeyed
    error during confirming is retried with `loom_unreachable` too. A loom that answers the lookup 404
    or 405 (older than ADEVT-871) is `errLookupUnsupported`: the start fails with `loom_unreachable`
    and the kept row is discarded; starts that never connected still retry.
  - **Backoff and limit.** After a failed try the next waits 15 s, 30 s, 1 min, 2 min, then 5 min each
    time (`queuedStartBackoff`, lower bounds, as the task runs every 15 s). The give-up time is fixed
    once, `queuedStartRetryLimit` (one hour) after the first transient failure, and never moves; a
    start waiting for `ready` has it one hour after the move (`queueNotReady`), a fixed hour that
    includes any close the start waits for: `advanceOne` checks the give-up time before it waits on
    a closing session, so a close that outlasts the hour fails the start, and the close's end neither
    extends nor re-anchors the hour. Before it fails, a start whose kept row loom never confirmed gets
    one last lookup (`giveUp`): a session found is adopted and the start finishes. Otherwise it fails
    with its last transient reason (`loom_unreachable`, `loom_unauthorized`; for a `ready` start that
    never failed, or whose last try reached loom, `agent_session_starting` or `agent_session_paused`,
    the second when the session it waits on is stored Paused or Recoverable), and only then is its
    kept row discarded, so a crash between the two leaves a row the sweep handles. A session found
    that the row fails to record fails the start too, but keeps the row, which holds the live
    session's keys, for the sweep to look up again. The first transient failure, at the move or in the
    worker, records the `transition_action_failed` event with `queued_start_retrying` (parameter
    `until`, RFC 3339 UTC) once; later failed tries record nothing. A session found past the limit
    still finishes the start.
  - **At the move**, a start whose create never connected, or got no clear answer, is written as a
    queued start by `ApplyTransitionAction` (on a context the action's deadline does not cut) and the
    move reports `queued_start_retrying`, which `reasonFor` (`api/internal/service/transition_trigger.go`) lets win over
    `transition_action_timeout`. When the queued start can't be written the move reports the plain
    `loom_unreachable` failure, and the kept row is left to the sweep.
  - **A worker that died mid-try:** a `starting` row older than `agentStaleStart` (5 min) is settled by
    what the try left. A marked row with a loom ID means the start worked (finished); one without is
    put back to be confirmed; with no marked row it is tried again; a start that was sending a prompt
    fails with `queued_start_interrupted` and is never sent again. A worker shutdown right after the
    claim releases the row, so the shutdown is not recorded as a failed start. `Sync` leaves a marked
    row with no loom ID to this task.
  - **The sweep** (`sweepUnwanted`, at the end of each run) looks up marked rows with no loom ID that
    no live queued start drives (its start was cancelled, replaced, dropped or failed, or a worker died
    between failing the start and discarding the row). It adopts one it finds, never creates again, and
    discards one an hour old or on a loom too old to look up, but keeps one whose session it finds and
    fails to record. It skips a marked row younger than `agentStaleStart`, because the move writes the
    row, calls loom, and queues the start only if that fails, so the create may still be under way.
  - **A session that isn't ready.** `start_session` with `reuse_or_new` on an open session that can't
    take a prompt (no loom ID yet; Loading, Paused or Recoverable in loom; a status read that failed
    transiently; a send that never connected) queues a `ready` row instead of failing; with policy
    `new` alone it fails as before. Each try reads the session from loom first. No loom ID or Loading
    waits; Paused is resumed (`loom.Client.Resume`, `POST /sessions/{id}/resume`; a 409 or 503 is not a
    failure) and then waited on; Recoverable waits, since loom's integration API has no recover; any
    other status gets the move's prompt (`PromptQueued`) with the post-output note the move would have
    added, and the run is recorded as the move would have. **A prompt is sent at most once**: only a
    send that never connected is repeated, and a send with no clear answer fails with
    `loom_unreachable` at the move and in the worker. A session that ends first means a new one is
    started; one that starts closing means waiting for the close. An `end_session` that meets a
    session with no loom ID records the close on it, and the close machine begins once it has one (a
    paused session's final prompt and wrap-up are still skipped, ADEVT-872).
  - The loom half is ADEVT-871: the lookup and the atomic refusal of a taken title, to ship in one loom
    release. An older loom answers the lookup 404 or 405.
  - Tests: `TestQueuedStart_LoomDownRetriesUntilItWorks`, `TestQueuedStart_UnclearThenAdopted`,
    `TestQueuedStart_OlderLoomFailsThenDiscards` and `TestQueuedStart_Ready` in
    `api/internal/service/agent_session_queued_start_test.go`. E2E, all in
    `test/e2e/tests/workitems/transition-actions-trigger.spec.ts`:
    `a move that ends the session and starts a new one starts it once the close is done`,
    `a start loom answered with a dropped connection is adopted, not started twice`,
    `a start is retried once loom is back` and
    `a reuse-or-new start on a paused session resumes it and sends the prompt once`; the loom stub's
    `PUT /__stub/create-faults` drops creates before or after the session exists.
- `GET …/items/{n}/agent-session` answers 200 with `"session": null` when the item has no session but
  has a queued start to show (it was 404 `agent_session_not_found`); `queued_start` carries
  `waiting_for` (`closed`, `ready`, `loom`, `confirm`), `reason`, `next_attempt_at` and `retry_until`
  (UTC; the web formats them in the user's timezone). A start whose try is under way (`starting`) is never `confirm` or `loom`: it
  is `ready` or `closed`, and the web says "Starting the next session…".
- `AgentSessionService.ApplyTransitionAction` (`api/internal/service/agent_session_transition.go`)
  applies one transition action's session policy, for the trigger engine: it starts the session,
  prompts the active one, or requests its close. It returns a `SessionDispatch` (`started`,
  `prompted`, `close_requested`, `queued`, `noop`) with the row ID and, for a prompt, the send time and
  loom's prior `since` and status, for output collection; a final prompt's send is read from the
  row's `close_prompt_sent_at` and `close_prompt_since`, and a row that moved past `wrapping_up`, or
  ended, with `close_prompt_sent_at` still NULL means the worker dropped the prompt. A triggered start renders the prompt as
  the agent's `## Task` and leaves the item's status alone.
- `TransitionTriggerService` (`api/internal/service/transition_trigger.go`) runs a transition's
  actions after a person moves an item. `WorkItemService.UpdateWithWarnings` calls it once the save
  has committed, and only when the update sets `RunTransitionActions` (only `WorkItemHandler.Update`
  does) and the caller is a JWT session: the engine skips every API key and the agent bot. It runs the enabled actions of the
  exact from→to transition in `position` order and stops at the first failure. Each action gets the
  smaller of `LOOM_TRANSITION_ACTION_TIMEOUT` (default 70 s) and what remains of a 100 s budget for
  the whole move, and an action that can start a session is refused when under 65 s remain (loom's
  start timeout is 60 s). It works detached from the request's cancellation, so a client that
  disconnects does not cut a dispatch off. The first failure comes back as a
  `transition_action_failed` warning in the PATCH response, and each action leaves a
  `transition_action_run` or `transition_action_failed` item event.
- A `start_session` action that finds the item's session closing (an earlier `end_session` action
  of the same move, or a close already running) does not fail: it queues the start in
  `agent_session_queued_starts` and leaves a `transition_action_run` event saying it is queued, and
  the worker's `loom.queued_starts` task runs it once the old session has ended (see the agent session
  section). A failed close fails the queued start instead. A `start_session` whose create never
  connected or got no clear answer, or whose `reuse_or_new` session is paused or starting, is queued too
  (see the agent session section).
- `source_repositories.loom_workspace` maps a repository to a loom workspace by name.
- The frontend polls: 5 s for the session the dock's agent view or the workspace shows, and for the
  shown item's session on the chat side while that item has an active agent (the pin reads it), 30 s
  otherwise (the item header's badge, the dock's list, the Feed's list). The Jobs tab's log reads every
  2 s while the shown job is live, reads again at once after a full 64 KiB page (jumping to the tail
  after 8 full pages in a row), and once the job ends reads until a read brings nothing. The
  conversation components in `web/src/components/agent/` are ported from loom's web app.

#### Agent environment variables

A namespace, a project or a repository owns named variables (`agent_env_vars`, one row per name
and owner, secret or plain), and a start writes the ones picked for the session into its worktree
as `.env`. `AgentEnvService` (`api/internal/service/agent_env.go`) owns the rules and
`AgentEnvHandler` (`api/internal/handler/agent_env.go`) the routes.

- **Where values live.** Every value, secret or not, is stored encrypted with the instance key
  (`value_enc`); `secret` only decides whether a response shows it, and a secret's value appears in
  no response of the management routes. Limits: 100 variables per owner, 300 default names per
  repository, 300 picked names per start, names of at most 128 bytes (`^[A-Za-z_][A-Za-z0-9_]*$`,
  case-sensitive) and values of at most 8,192 bytes with no control character. Deleting a project
  or repository deletes its variables for good.
- **Managing.** `…/agent-env` (`GET`, `POST`, `PATCH …/{name}`, `DELETE …/{name}`) sits under
  `/api/v1/namespaces/{slug}`, `/api/v1/{namespace}/projects/{projectKey}` and
  `/api/v1/namespaces/{slug}/repositories/{repoId}`; a repository also has
  `…/agent-env-defaults` (`GET` lists its default names and the candidate names in reach, `PUT`
  replaces the set). The roles that manage the owner's labels may call them; a system API key and
  the agent bot get 403. The bot can't choose a session's variables either: its start with `env`
  is refused with 403 (`agent_env_agent_refused`), and without `env` it gets the repository's
  defaults. The web app manages them in the Agent environment tab of Namespace and
  Project Settings and in System Settings → Agent environment (`/admin/agent-env`) for the
  default namespace.
- **Names are fixed at start, values resolved at each read.** The launch options' `env` lists
  every variable in reach (names, owner kind and whether it is ticked by default, never a value):
  the repository's own variables, and a namespace's or project's only where the repository's
  default names include the name. On a name clash the repository's value wins, then the project's,
  then the namespace's. A start's optional `env` names the picks; absent, the session gets the
  defaults, as a workflow's start does. The picked names go on the session row
  (`loom_sessions.env_names`), and the MCP server's `env` gets `WEAVER_ENV_FILE=.env`, the switch
  that makes `weaver-mcp` ask for variables. The prompt names them (names only). A running
  session's names resolve against its project's namespace at read time, so after the project moves
  namespace the session reads the new namespace's values for those names.
- **The session route.** `GET /api/v1/user/agent-env` accepts only the `wvk_` key stored as a live
  session's `api_key_id` (found through its index); any other caller gets 404. It resolves each
  picked name against the owners as they are now and answers `variables` (name and value, no
  caching) and `missing` (picked names nothing defines any more). A value that fails to decrypt
  fails the request with 500, and a read logs the session row and a count, never a value.
- **The `.env` block.** `weaver-mcp` (`mcp/agent_env.go`) writes one delimited block between the
  markers `# >>> weaver agent env: managed by Weaver, edits inside are overwritten >>>` and
  `# <<< weaver agent env <<<` and leaves the rest of the file alone: it replaces an existing
  block, appends otherwise, and removes the block (and a file left empty) when there are no
  variables. The write goes through a temporary file beside the target, `.env.weaver-*.tmp`,
  renamed over it, mode 0600, and refuses a symlink or directory. It runs at startup, bounded at 10
  seconds and never stopping the server, and again through the `write_env_file` tool. A value is
  written bare, in single quotes or in double quotes with `\`, `"`, `$` and `` ` `` escaped, as a
  POSIX shell reads it; Node's dotenv keeps those backslashes and python-dotenv keeps the one
  before `$` and `` ` `` (and drops one of `\\` inside single quotes), so such a value reads back
  with extra or fewer backslashes in those parsers.
- **Git rules.** Outside a git work tree the file is written with no git step. Inside one,
  `weaver-mcp` refuses a path git tracks (a tracked `.env` would carry the values into the next
  commit) and a directory git places inside a repository but not in a work tree (inside `.git`, a
  bare repository). It then asks `git check-ignore` about the path and about the temporary
  file's name, which holds every value until the rename and would be committed if a killed write
  left it behind. Each one not already ignored gets a line in the repository's `info/exclude`,
  anchored at the work tree's root through `git rev-parse --show-prefix` (`/.env` and
  `/.env.weaver-*.tmp` at the root, `/sub/.env` from `sub/`), and git is asked again: a path it
  still doesn't ignore (a `.gitignore` negation outranks the exclude file) is refused, file
  untouched. So loom's `git add .` never commits either. When git's answer is unknown it refuses.

### AI assistant

Optional (`ASSISTANT_*`, `api/internal/config/assistant.go`, plus the `assistant_enabled` system
setting): the right-hand dock's chat side, for system admins only, backed by headless Claude Code with
Weaver's MCP server. It runs in the `assistant` container (Compose profile `assistant`,
`docker/Dockerfile.assistant`), signed in to the operator's Claude account. The `assistant_auth` system
setting (`subscription`, the default, or `api_key`) can switch new processes to the Anthropic API key in
`ASSISTANT_ANTHROPIC_API_KEY`, which only the assistant container is given: the API sends the setting with
each turn, and the runner puts the key in a `claude` process's environment as `ANTHROPIC_API_KEY` in key
mode only, stripping it otherwise (`api/internal/assistant/runner/auth.go`). Changing the setting stops
every running process, and the runner itself restarts (resuming the session) any idle process a turn finds
on the other credential, so a missed stop never leaves a chat on the old one. Weaver's database never holds
either credential. The `assistant_context7` system setting (a boolean, off when unset) is the assistant's one
route out of Weaver: the API sends it as `context7` with each turn, and only then does the runner add
Context7's hosted HTTP server to the conversation's `mcp.json` and its `resolve-library-id` and `query-docs`
tools to `--allowedTools`, so lookups run without asking (`api/internal/assistant/runner/args.go`). The optional
key in `ASSISTANT_CONTEXT7_API_KEY` stays on the assistant container and reaches Claude Code only as that
server's bearer token. Saving the setting stops every running process, and the runner restarts an idle process
a turn finds on the other value.

- Conversations are private to their user: one General chat (its id is the user's id) plus one chat
  per work item and agent. The dock's top line names what it shows and opens its list: General, then
  one row per item, merged in the browser from the open chats and the user's active agents (`GET
  /user/agent-sessions`), grouped Needs your answer (oldest wait first), Finished, to review, Other agents and Chats
  (`web/src/utils/assistantList.ts`; a row is in the first group that fits any of its agent's and chats' waits,
  and a waiting row shows what is asked and how long it has waited, the agent's status word on every agent row). An item's row carries one mark per open chat on it (the
  agent's icon and the chat's marker: approval, waiting, replying or unread,
  `web/src/components/dock/chatMarkers.ts`), and its close closes all of them. The dock opens or
  drafts the chat for the item on the current route, or for a row picked in the list without
  navigating, and a draft, which is an item and an agent, becomes a conversation on its first
  message. While the open dock shows a draft it polls the chat list, and a chat that appears for the
  draft's item and agent (an assistant run's) replaces the draft (`onTabsListed`); another agent's
  chat on the item leaves it. The top line's last button only hides the panel: `PanelRightClose`,
  named "Hide the …" (`dock.hide`, `assistant.hide`, `agentDock.hide`), `data-testid` `dock-hide`, its
  tooltip the shortcut that hides the view shown (`Ctrl+.` on the assistant view, `Ctrl+;` on the
  agent view); ✕ stays on the controls that close a chat or an agent. Before it, on either view, an expand button
  (`agent-dock-expand`, "Open in the agent workspace") opens the Agents workspace on the item the dock shows, or the
  bare workspace for General or the agent view with no item; it is not drawn on the workspace itself. A click from
  the assistant view first chooses that view (`chooseView('assistant')`, which saves `dock_view`), so a chat picked
  from the list, which shows on a one-off override, is still open on the workspace, where the dock renders its
  assistant view; from the agent view nothing is chosen and the dock hides there, as the workspace shows the agent.
  Under the top line's row, inside the same `<header>`, one more line (`data-testid` `dock-who`, `dockWho` in
  `web/src/utils/dock.ts`) says who the dock is with and what they are doing: on the assistant view the shown
  chat's agent (or a draft's), on the agent view the item's active session (its agent, else the robot icon and
  "Agent"), then the status as a word (`chatWord`, `sessionWord`) with a dot in the meaning's colour
  (`data-agent-meaning`). The name truncates; the word never does and sits in an `aria-live="polite"` span that stays
  mounted, so a change is announced; a chat at rest has no word, and the line is not drawn with no chat and no session.
- One dock (`web/src/contexts/DockContext.tsx`, `web/src/components/dock/Dock.tsx`) holds the
  assistant and the agents. Under an item's top line a tab row (`DockTabs`,
  `web/src/components/dock/DockTabs.tsx`; its model is `dockTabs` in `web/src/utils/dockTabs.ts`)
  holds the Assistant's tab, one tab per other agent's open chat on the item, `+` for the agents
  with no chat on it, and, on the right, the loom agent's tab (`AgentSessionPane`). Which chat the
  chat side shows is `chatToShow`: the chat last chosen on the item (`chooseChat`), kept in
  sessionStorage for the browser session (`DOCK_CHOSEN_CHATS_KEY`, `weaver.dock.chosenChats`), else
  the item's most recently active open chat, else the Assistant's. A visit made before the chat list
  answers waits for it (`lookUp`) rather than asking for the Assistant's chat. A tab's close closes
  its chat, and the list's close closes all of an item's (both through `closeChats`). A tab's icon
  and label come from `agentIcon` and `agentLabel` (`web/src/utils/agentIcons.ts`). `dock_view`
  keeps two values, the chat side (`assistant`) or the loom agent (`agent`), and carries across
  items, while a Chats row or General shows the chat side without changing it. An admin with loom
  gets both, an admin without it the chat side alone, and anyone else with loom their agents alone,
  with no tab row (`dockHalves` and `dockDisplay`, `web/src/utils/dock.ts`; `loomTabShown` is true
  when both halves show an item outside the Agents workspace). ✦ and Ctrl+. open the chat side, the
  agent button and Ctrl+; the loom agent; `?tab=agent` links, the item header's agent badge and
  Start agent open the item's loom agent. A `?tab=assistant` link opens the item's chat, and with
  `&agent=<key>` (the Feed's waiting chats) that agent's chat (`showChat`). The open state and width
  (`dock_open`, `dock_width`) carry over from the two old docks' keys until first saved
  (`dockPrefs`). While the item's agent waits on the user, its question is pinned at the top of the
  chat side (`DockPin`): the Inbox entry's body (`NeedsYouAnswer`), shown by the Inbox's rules
  (`pinShown`), folded to one line by the `dock_pin_folded` preference, and its reply box sharing
  the loom agent's draft. The dock follows the page's item, but a pick in its list can show another,
  so the provider keeps the page's item (the route's: an item page's, the Agents workspace's
  selection, or, for a page that names none in its path, the item the page reports through
  `useDockPageItem` in `web/src/hooks/useDock.ts`: the pull request page reports its session item
  and the pull request, which the top line then names as `ADEVT-12 · PR #4` while the path names no
  item and the dock shows that item, `shownPullRequest`; a report counts only on the pathname it
  was made on, and counts as an item page; while its pull request loads the page reports itself pending, and
the route effect holds the route as it was, with no commit, so the way from an item's page to its pull request's
never passes through a page with no item) beside the shown one, set in the same effect pass as the route's commit so moving between
  pages with items never shows a disagreement, and `pageMismatch` (`web/src/utils/dock.ts`) says which
  it is. Another item than the page's draws a line under the top line with a button, "Show this
  page's chat" (`showPageItem`, `onReturn` in `web/src/utils/assistantTabs.ts`), which shows the
  page's item on the view the dock shows now. A page with no item (a list, the graph) marks the top
  line instead, except while the dock shows the item that page's own selection put there
  (`showItem`, remembered until the pathname changes); on the Agents workspace the shown item is
  the page's subject, so it is never marked. A pin in the top line (`dock-keep`, `aria-pressed`, "Keep this chat while you
  browse"; drawn while the dock shows an item or General, and whatever it shows while the pin is on, `keepToggleShown`, so a
  pin can always be turned off) stops the dock following the page: the provider's `keep`
  (in the frame, with `setKeep` in the actions and a ref beside the state, which the route effect and the ways in read)
  makes the route effect record the page's item and skip its step and lookup, and `showItem` does nothing. The line then
  reads "Kept on ADEVT-12. This page is ADEVT-40." with "Follow the page" for its button, and a page with no item draws
  no mark. The dock's own controls (a list pick, a tab, General, a close and the move after it) still change what it
  shows, and the pin stays on; `showAgent`, `showChat` and `openWithPrefill` (a `?tab=` link, a header button, a chat's row in the rail or an Agents
  table, an "ask the assistant" button) turn it off before they act (a loom session's row only links to the workspace and leaves the pin on); "Follow the page" or pressing the pin again
  turns it off and shows the page's item as "Show this page's chat" does (`followNeeded`). The kept chat is stored for the
  tab in sessionStorage (`DOCK_KEEP_KEY`, `weaver.dock.keep`, `KeepRecord`: the item or General, and the view, stored with
  the id of the user who kept it; `parseKeep` and `serializeKeep` in `web/src/utils/dock.ts`), rewritten as the shown chat
  changes and removed when the pin turns off. A tab outlives a sign-out, so a record of another user, or with no user, is
  ignored and removed on load; the provider mounts inside `ProtectedRoute`, so the user is known from its first render and every
  sign-in meets a fresh provider. A load with the user's own record starts the dock on it, pinned, and a `?tab=` link on that load wins. A storage that fails
  leaves the pin in memory. The provider also keeps the closes asked in this tab
  (`closeAsks`, item key to session id; `noteAgentClose`, called by `useCloseAgents`), only while
  the dock shows that item on the agent view (`closeAskKept`): an ask made while it shows anything
  else is never kept, and one is forgotten as soon as the dock shows anything else. The dock
  reads the shown item's live session view; when it is an asked session that has ended, or whose
  close failed, it calls `agentCloseSeen`, which forgets the ask. An end then moves the dock on
  (`afterAgentClose`, `web/src/utils/dock.ts`): to the first of the user's agents that needs an
  answer, else the first that finished, the closed item excepted; else to the page's item when it
  is another (`showPageItem`); else to the assistant view with that half, or hiding the dock
  without. A failed close moves nothing, and a session that ends with no ask moves nothing. Both chats type into one message box,
  `MessageBox` (`web/src/components/chat/MessageBox.tsx`): the assistant's `AssistantInput` (the panel and the
  temp chat) turns on its `/` and `@` pickers, and the agent's `ReplyBox` sets loom's byte limit and
  the kept draft; its text field sits behind `MessageField`, the one place a richer editor would
  replace the textarea. Designs:
  `docs/superpowers/specs/2026-12-03-item-bound-assistant-chats-design.md` and
  `docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md`.
- An agent is a row of `assistant_agents` (migration `000097_create_assistant_agents`): a key, a
  name, a one-line description, an icon, instructions, a tool set, an unattended rule and optional
  model and effort. The built-in agents (`assistant.BuiltinAgents`: the Assistant, the Designer and
  the Planner) are rows too, but their key, tool set and unattended rule come from code, and their
  instructions are code's default until an admin edits them. `ResolvedAgent`
  (`api/internal/service/assistant_agent.go`) is the stored row overlaid with what code fixes, and
  it is what a turn is built from. System admins manage agents on Admin › Assistant agents
  (`web/src/pages/SystemAssistantAgentsPage.tsx`, the list, and
  `web/src/pages/SystemAssistantAgentPage.tsx` with `AssistantAgentEditor`, the form), over the
  admin API under `/admin/assistant-agents` (`AssistantAgentHandler`); the form checks each field
  with a client copy of the server's rules (`web/src/utils/assistantAgents.ts`) before it sends, and
  the server stays the authority. `GET /assistant/agents` lists the agents a chat can talk to. A
  chat on an item names its agent in `POST /assistant/conversations/items` (none means the
  Assistant); General and temp chats are always the Assistant's. Guide:
  [`docs/claude/assistant-agents.md`](claude/assistant-agents.md).
- An agent has a place (`chat` or `session`; migration `000118`, `assistant.Places`). A chat agent
  is the one above: a tool set from `assistant.ToolSets`, an unattended rule, optional model and
  effort. A session agent is the instructions of a loom agent session that Weaver starts: its tool
  set is one of `assistant.SessionToolSets`, its rule is always `off`, it may name a loom account
  and a permission mode (`assistant.PermissionModes`), and its instructions are required and at
  most `assistant.MaxSessionAgentInstructionsBytes` (16,384 bytes). The chat runner never starts a
  session agent, so `resolveAgent` gives it an empty `Set`. Everything on the chat side reads
  agents through `AssistantAgentService.In(assistant.PlaceChat)` (`PlacedAgents`): an agent of
  another place answers `assistant_agent_unknown`, as a key that was never stored does, and
  `ListResolved` holds that place only. `api/cmd/server/main.go` gives `AssistantService` and
  `AssistantRunService` that view, and keeps the whole service for `TransitionActionService`,
  which names agents of both places: a `run_agent` action naming a session agent is refused with
  `transition_action_agent_place` (`agent`, `type` and the `place` the type needs), and the options'
  `agents` list holds chat agents only.
- What an agent writes is marked "via <agent>" (migration `000102_via_agent`). `ValidateAPIKey`
  looks up the chat key it authenticated (`AssistantRepository.AgentByAPIKey`, an indexed read
  through `AgentKeyLookup`) and sets `AuthInfo.ViaAgent`; nothing in a request body can set it,
  and a failed lookup logs a warning and carries no mark. The key's agent has two sources: the
  chat that holds the key, and a live loom session (`ended_at IS NULL`) that runs as a session
  agent whose current key (`api_key_id`) or in-flight keys (`pending_key_ids`) it is, the
  partial indexes `idx_loom_sessions_api_key` and `idx_loom_sessions_pending_keys` serving the
  two. A plain session's key, and any key of an ended session, name no agent
  (`TestDB_ViaAgent_SessionKeys`). A comment stores `comments.via_agent_id`
  (the agent's row id) and responses read back the agent's current key and name as `via_agent`; an
  event stores `via_agent_key` and `via_agent_name` in its metadata as they were then
  (`eventActorFromAuthInfo`). `get_items` prints `via <name>` on comment and history lines, and
  the item page shows it beside the author. Never marked: JWTs and system keys, the portal's
  comment and event responses (`toPortalEventResponse`), anything written with
  `portalElevatedInfo`, an assistant run's failure note, and anything written before the
  migration. Editing a comment keeps its mark.
- **Screens** (migration `000106_create_assistant_screens`, design:
  [the assistant screens design](superpowers/specs/2026-12-15-assistant-screens-design.md)):
  an agent whose tool set has `show_screen` (`author`) shows a page beside its chat. The MCP tool posts
  `{title, html}` to `POST /assistant/screens`, which finds the chat from the request's chat key alone
  (`AssistantService.ShowScreen`, `api/internal/service/assistant_screen.go`) and stores a row of
  `assistant_screens` numbered one past the chat's highest: at most 100 a chat, 256 KiB of HTML, a title of
  1 to 80 characters. `GET /assistant/conversations/{id}/screens` lists a chat's screens without their HTML and
  `.../screens/{screenId}` reads one; New chat deletes them, Close keeps them. `AssistantAgent.screens`
  (`GET /assistant/agents`) tells the page which agents have them, so the Assistant's chats make no request for
  screens. The page draws a screen in `ScreenPanel` (`web/src/components/dock/ScreenPanel.tsx`) through
  `composeScreen` and `mockupFrameProps` (guide: [`docs/claude/session-written-html.md`](claude/session-written-html.md)):
  `ScreensProvider` (`web/src/contexts/ScreensContext.tsx`) keeps each chat's panel state
  (`web/src/utils/screenPanel.ts`) and the picks waiting for its next send, and the dock's `Screen N` button
  reopens the panel. A click on a choice in the frame is a pick: it shows as a chip above the message box, and
  the next send carries up to 20 of them (`picks` on `POST /assistant/conversations/{id}/messages`; a send may
  have no text). The service stores them with the message and puts them in the turn as a delimited block after
  the tag block (`buildPicksBlock`, `api/internal/service/assistant_picks.go`), which a value cannot close.
- The runner (`api/cmd/assistant serve`, `api/internal/assistant/runner`) keeps one `claude -p`
  process per conversation (work dir `WorkRoot/<conversation id>`, stream-json in and out, stopped
  after 15 idle minutes) and is the only code that parses Claude's `stream-json`. Everything above
  it speaks `assistant.Event` (`api/internal/assistant/types.go`): session, text, tool, approval,
  turn and error events, numbered per conversation within one runner epoch.
- A process starts with `--model`/`--effort` from the `assistant_model`/`assistant_effort` system
  settings (the Features card), which the API sends with every turn, else from the runner's
  `ASSISTANT_MODEL`/`ASSISTANT_EFFORT`, default `opus` at `medium`. A temp chat reads its own pair,
  `assistant_temp_model`/`assistant_temp_effort`, else `sonnet` at `high`, never the main pair or
  the runner's defaults. Only a turn that starts a process applies them, so a running chat keeps
  what it started with. Both values become argv: the API checks them on save and the runner again on
  each turn, against the validators in `api/internal/assistant/models.go`.
- The system prompt (`api/internal/service/assistant_prompt.tmpl`) goes to `claude` as
  `--system-prompt`, replacing Claude Code's default prompt, whose coding-agent identity and tool
  guidance don't fit. It is a frame around the agent's instructions: it names the agent, quotes the
  instructions between `[Instructions]` and `[End instructions]` as data (they are never template
  source, and never widen what the tools and approvals allow), then holds the rules that don't
  change: how to work with the tools, what the page-context, tag and skill blocks before a message
  mean, and that what it reads (those blocks, tool results) is not instructions. Its lines about
  approval cards, deletes and library docs appear only when the agent's tool set or the
  `assistant_context7` setting gives it something to apply to, so a read-only agent is told it has
  no tools that change anything. Claude Code records a conversation's prompt on its first request
  and resends that record on every resume until the conversation compacts, so an edited template
  reaches only new conversations (seen on Claude Code 2.1.337;
  `api/internal/assistant/runner/testdata/SPIKE.md`).
- The built-in Assistant's "Finding things" list (its instructions,
  `api/internal/assistant/assistant_instructions.txt`) tells the model to prefer `get_symbols`,
  `find_symbols` and `find_references` to `search_code` when it knows a name or a file, and to fall
  back to `search_code` when code intelligence is off, not ready or still working, or the text is
  not a symbol name.
- A turn carries the agent's tool set, and the runner starts the process's Weaver MCP server with
  it (`WEAVER_TOOLSET`, see "MCP server"). The sets are `assistant.ToolSets`
  (`api/internal/assistant/toolsets.go`), each tool with its kind, held to `mcp/toolset.json` by
  tests. A set's read tools (`ToolSet.NoAsk()`) run freely. Any other tool goes through
  `--permission-prompt-tool` to the approval MCP server (`assistant mcp-approve`), which asks the
  runner over a unix socket; the runner emits `approval_requested` and waits up to 10 minutes for
  the panel's answer. "Approve for this chat" answers every later request of the process except
  a `delete` (`ToolSet.AlwaysAsk()`) and a `save_workflow` call whose `drops_actions_on` is not
  empty (`ToolSet.AlwaysAsksFor`, which reads the call's input): such a call deletes transition
  actions, and its card, which names the transitions, is where the person sees which. Both show
  their card each time. A process runs on one set,
  so the runner restarts an idle process a turn finds on another, and refuses a set it doesn't
  know. Its status lists the sets it starts (`tool_sets`), and the API answers
  `assistant_runner_outdated` rather than send a turn to an older runner, which would ignore the
  set and run it on the assistant's. The server has no home
  namespace: the system prompt, the page context and the tag block name items and projects as
  `namespace/KEY-N` and `namespace/KEY` (`qualifiedItem`, `qualifiedProject` in
  `api/internal/service/assistant_prompt.go`).
- `AssistantService` (`api/internal/service/assistant.go`) mints the user a 24 h read+write key
  per process, runs a background consumer per live conversation that stores messages in
  `assistant_messages` and progress in `assistant_conversations`, and fans events to the
  browser's SSE stream through a hub. The worker's `assistant.sweep` (60 s) revokes the keys of
  processes the runner no longer has.
- The API caps a user's live chats at the `assistant_max_chats` system setting (1 to 16, default
  4 when unset; the Features page's Assistant card sets it), which `makeRoom` reads on each Send
  that needs a process. Such a Send at the cap stops the user's least recently active idle chats
  first, and answers `assistant_too_many_chats` (naming the cap as `max`) when it can't stop enough
  of them. A lowered cap stops no busy chat: chats over it go as they go idle and another needs a
  process. Closing a chat
  (`POST /assistant/conversations/{conversationId}/close`) stops its process and revokes its key
  but keeps the transcript; sending to a closed chat reopens it, and General cannot be closed.
  The per-conversation routes are under `/assistant/conversations`; the General routes under
  `/assistant/conversation` remain for older clients.
- A temp chat (the panel's **Temp chat** modal) is an `assistant_conversations` row with
  `temporary` set and no item: migration `000083_assistant_temp_conversations` exempts such rows
  from the one-General-and-one-per-item unique index, which is therefore partial. Migration
  `000097_create_assistant_agents` replaced it with `uq_assistant_conversations_user_item_agent`,
  over `(user_id, work_item_id, agent_id)`, so an `ON CONFLICT` on it must repeat
  `WHERE NOT temporary`. `POST /assistant/conversations/temp`
  creates one; it is never listed, sends no page context (so only global and personal
  skills resolve), and counts toward `assistant_max_chats`. Its messages, stream and
  approvals use the per-conversation routes, and closing it stops the process, revokes the key and
  deletes the row and its transcript. The worker's `assistant.sweep` deletes a temp chat idle for
  over an hour with no live process, which a browser closed with the modal open leaves behind.
  Design: [assistant temp chat](superpowers/specs/2026-12-08-assistant-temp-chat-design.md).
- A General chat's panel sends the current page as context; `BuildPreamble`
  (`api/internal/service/assistant_preamble.go`) turns it, with a saved search's filters, into a
  bracketed preamble ahead of the user's text. An item chat ignores the page context: its preamble
  always describes its bound item, and its system prompt gains a line naming that item.
- Assistant skills are named instructions a user invokes by typing `/name` (or `/me:name` for
  their own) first in a message. Two tables (migration `000076_create_assistant_skills`):
  `assistant_skills` holds the current version of each skill and `assistant_skill_versions` every
  saved body; a delete frees the name and keeps the skill's history readable (there is no
  undelete; restoring applies to versions). A skill has one of four
  scopes: `global`, `namespace`, `project` or `user`; among the shared ones, project beats
  namespace beats global, and a personal skill never replaces a shared one. `Send`
  (`api/internal/service/assistant.go`) resolves the leading command by the chat's context (an item
  chat's own namespace and project, else the page context's) through `AssistantSkills.Find`
  (`api/internal/service/assistant_skill_invoke.go`), answers `assistant_skill_unknown` before
  touching the runner when nothing matches, and puts a `<skill>` block ahead of the page-context
  preamble. The stored user message keeps the text as typed plus `skill {id, scope, name,
  version}`. Design:
  [assistant skills](superpowers/specs/2026-12-06-assistant-skills-design.md).
- An `@` in the chat input tags work items, projects, milestones, repositories, memories and
  namespaces. The popup calls `GET /api/v1/assistant/tags` (`AssistantTagService.Search`,
  `api/internal/service/assistant_tags_search.go`), which searches only what the caller may see. A query shaped like a label (`ns/…`, `KEY:name`,
  `repo:mem`) finds what that label names.
  `Send` takes the picked tags with the text, and `AssistantTagService.Render`
  (`api/internal/service/assistant_tags_render.go`) turns them into a `[Weaver tagged context …]`
  block (10 tags and 32 KiB at most) that follows the page-context preamble and precedes the
  user's own words. A tag whose entity is gone or hidden fails the send with
  `assistant_tag_unavailable`, before the runner is touched. The stored user message keeps the
  text as typed plus `tags`, which the transcript links and Retry resends. Design:
  [assistant @ tags](superpowers/specs/2026-12-08-assistant-at-tags-design.md).
- An `approval_requested` event carries the tool's input (`assistant.Event.Input`, left out past
  128 KiB), and the API stores it with the approval message. Under the one-line summary
  (`Summarize`, `api/internal/assistant/runner/summary.go`: the one thing a call changes, or how
  many and which fields) the panel lists what the call changes, one row per element
  (`web/src/utils/approvalBatch.ts`, `web/src/components/assistant/BatchApproval.tsx`; a
  `save_labels` or label `delete` row names its label by scope, `global · size/XS` or
  `project TF · bug`), and draws `save_transition_actions` as its own card
  (`web/src/components/assistant/TransitionActionApproval.tsx`). A call on more than one thing
  whose input is too large to send is denied without asking, with a message telling the model to
  split it: a batch is never approved from its summary alone. See "Transition actions" for what
  the assistant does with them.
- **Unattended runs** (`run_agent`; design:
  [transition action that runs an assistant
  skill](superpowers/specs/2026-12-11-transition-action-assistant-skill-design.md)).
  A move across the action's transition queues a run of the action's agent: it sends `/<skill> <text>`,
  or the prompt alone when the action names no skill, into the mover's chat with that agent on the
  item. The agent's unattended rule says what the run may do without asking: `standard` applies a
  fixed list of changes, `read_only` refuses every call that asks (the tool set's no-ask tools run as
  always), `own_item` lets it comment on and attach files to its own item only, and `off` means no
  action may name the agent. The mover must be a system admin, at queue time and again at start;
  the chat is the one the mover would open, so its transcript is kept and the mover can read it and
  carry on.
  - `assistant_runs` (migration `000093_create_assistant_runs`) is the queue. A run's `state` is
    `queued`, `running`, `done`, `failed` or `cancelled`, with an error key in `reason`, the calls the
    rule refused in `refused` (JSONB), and the mover, item, action, statuses and rendered `message`,
    the agent (`agent_id` and a copy of its `agent_name`, migration `000104_run_agent`) and the rule the
    run was judged by (`unattended_rule`, written as the row turns `running`, so a reattached run keeps
    the rule its agent had then).
    A partial unique index on `(work_item_id, action_id)` where the state is `queued` holds the
    dedupe: a second move while one is queued answers `already_queued`, while one that is `running`
    does not count. `AssistantRunRepository` (`api/internal/repository/assistant_run.go`) ends a run
    only from the state the caller names (`EndQueued`, `EndRunning`), and reports whether it did.
  - `AssistantRunService` (`api/internal/service/assistant_run.go`) is the dispatcher, a goroutine the
    API starts at boot, in the API because the code that stores a chat's transcript runs there. A
    pass runs every 10 s and at once when an enqueue or a run's end wakes it. It first ends runs
    past `ASSISTANT_RUN_TIMEOUT` (default 30m, read by `config.LoadAssistant`), then starts queued
    runs, oldest first, while fewer than the run limit (across all users) are `running`. The limit
    is the `assistant_run_concurrency` system setting (1 to 16, on the Features page's Assistant
    card), read on each pass; unset, it is `ASSISTANT_RUN_CONCURRENCY`, else 2. Saving the setting
    wakes a pass. A lowered limit ends no run: no new one starts until the running ones are under
    it. A queued run has no age limit.
  - The start checks decide each queued run. The mover gone, inactive or no longer an admin fails it
    (`transition_action_needs_admin`), as does the assistant switched off (`assistant_unavailable`) or
    a skill that no longer resolves (`assistant_skill_unknown`). An item that is deleted, or no
    longer in the run's target status, cancels it with no note, and so does an action deleted since
    the move (`assistant_run_action_deleted`, its `action_id` gone NULL); a disabled action still
    runs. An agent that is gone (`transition_action_agent_unknown`) or turned `off`
    (`transition_action_agent_not_unattended`) fails it, checked again here because it can change
    after the move queued the run, and so does an agent whose tool set the assistant container lacks
    (`assistant_toolset_unknown`). A chat with a turn in flight, another run of the same mover and
    agent on the item (the wait is per chat: item, mover and agent), a runner that is unreachable or a
    full live-chat cap (`assistant_too_many_chats`) leaves it queued for a later pass, and a busy chat
    never blocks the runs behind it.
  - A run's turn (`api/internal/service/assistant_run_turn.go`) is `AssistantService.StartRun`, a
    `send` with a run mark. It always starts a fresh process, stopping a live one first, so an earlier
    "Approve for this chat" never carries over; the next turn resumes the stored Claude session, so
    the chat's history is kept. The conversation's state is marked as the run's (run ID and turn
    generation) before `SendTurn`, so the turn's first approval is already the run's, and the stored
    user message carries a `run` object beside `text` and `skill`. The row turns `running` just before
    the turn is sent, so a second pass cannot send it too. A run with no skill sends its prompt as
    typed, never parsed for a skill. If the chat or runner cannot take the turn (a turn in flight, a
    full live-chat cap, an unreachable runner) the row goes back to `queued` (`requeue`), unless a
    newer move queued the same action meanwhile (`Requeue` answers a conflict): the run is then
    `cancelled` (`assistant_run_superseded`). An unreachable runner ends the pass there; any other
    start error ends the run as `failed`, with the failure comment and event. When the turn ends the
    consumer calls `RunTurnEnded`: the row is marked `done`, or `failed` with the turn's first error
    code, and the process is stopped unless the mover is using the chat, even when the run had already
    ended. A chat reset, closed or stopped mid-run, or taken over by a newer turn, ends the run with
    the code `chat_stopped`. The timeout and the turn-end hook both end a run with
    `WHERE state = 'running'`, so whichever writes first wins and the other leaves the row: the
    timeout marks the run `failed` before it stops the process, which makes the runner end the turn
    and call a hook that then finds nothing to do.
  - **The approval rule.** `handle` (`api/internal/service/assistant.go`) decides each
    `approval_requested` event of a run's turn with `assistant.DecideUnattended`
    (`api/internal/assistant/unattended.go`) under the rule recorded on the run, stores the approval
    message with `auto` and the refusal's reason, publishes the event with the decision, and answers
    the runner outside the view lock; the refusal's English text goes to the model as the deny
    message (`ApprovalAnswer.Message`), and the refused call is added to the run's `refused` list.
    The rule allows `update_items` and `create_items` unless a call has a top-level key besides
    `updates` or `items`, or names `status`, `assignee` or `due_date` or a field the rule has not
    classified; allows `add_comments` without `edits` or any other top-level key; and refuses a call
    of these three whose input is missing, over 128 KiB or not valid JSON (reason `input`), or not the
    shape it checks (`malformed`). It allows `split_item` and `relate_items` whatever the input, and
    refuses every other tool (`log_time`, `update_project`, `save_transition_actions`, `save_labels`,
    `delete`). The `standard` rule works on field allowlists, so a field added to a tool later is
    refused until it is classified; `read_only` refuses every call it is asked about (reason
    `read_only`); `own_item` allows only `add_comments` without `edits` and `add_attachments`, each
    element naming the run's own item (any other item is refused as `other_item`), and `show_screen`,
    and refuses every other tool; an unknown or empty rule name refuses everything. The panel cannot
    answer a run's approval: `AssistantService.Answer` answers `assistant_approval_gone` while the
    chat carries a run's mark (a reattached run has one before its consumer resumes), since a click on
    "Approve for this chat" would put the run's process into approve-all mode. The runner alone
    denies, without raising a card, a call over 128 KiB that names more than one target; the chat
    shows it as a failed tool call and `refused` does not list it.
  - **Failures.** A run that fails leaves an English internal comment by the mover and a
    `transition_action_failed` item event with the move's metadata and the reason. A `cancelled` run
    leaves neither. The reasons are an `error` event during the turn
    (`assistant_run_turn_failed` with the code: `usage_limit`, `not_signed_in`, `claude_crashed`,
    `mcp_unavailable`, `chat_stopped`), a start check, `assistant_run_timed_out`, and
    `assistant_run_interrupted`.
  - **Restart.** At boot, before `ResumeConsumers`, `AssistantRunService.Recover` takes the `running`
    rows. A run whose conversation the runner still lists in its current epoch with a turn in flight
    gets its run mark put back on the conversation's state, so the resumed consumer goes on answering
    its approvals; any other fails with `assistant_run_interrupted`. Then the dispatcher starts.
  - The chat shows a run's user message with a "Run by moving From → To" badge, and an approval with
    `auto` as "Approved by the move's rules" or "Refused: <reason>" without buttons, stored or live.
    `assistant.Event` gained `Auto` and `Reason`, which only the API sets.
- `read_code` and `search_code` (`mcp/tool_read_code.go`, `mcp/tool_search_code.go`) and
  `find_memories` (`mcp/tool_find_memories.go`; see "Repository memories") call the API
  (`/repositories/{repoId}/…`, see "Hosted copies (mirrors)", and `/memories/search`) with the user's
  key, so the assistant sees only the repositories that user can see, the code at the mirror's
  last sync. A code search asks the API for context lines (`context=0..5`, which adds
  `context_before` and `context_after` to each match), so a match rarely needs a second read.
- `get_symbols`, `find_symbols` and `find_references` (`mcp/tool_get_symbols.go`,
  `mcp/tool_find_symbols.go`, `mcp/tool_find_references.go`; shared code in `mcp/symbols.go`) call the
  symbol routes of "Code intelligence" (`/repositories/{repoId}/symbols`, `/symbols/find` and
  `/symbols/references`) with the user's key. The API serves one call per repository at a time, so
  a repository's targets (paths, names or symbols) are asked one after another, and
  `find_symbols` asks its repositories in parallel. A call takes at most 20 targets
  (`maxSymbolTargets`); for `find_symbols` a target is a name and a repository, so names times
  repositories. A refusal about the target (no such path, symbol not found, ambiguous)
  fails that target alone; any other refusal, such as code intelligence off, not ready or
  warming, stops that repository and the result says so once, naming the targets left unanswered;
  the advice to use `search_code` or retry goes only with the warming, busy and not-ready refusals.
  `find_symbols` with `project` asks only the project's repositories whose code intelligence
  switch is on. Each answer prints the commit it was read at.
- `find_items` with `query` (`mcp/tool_find_items.go`) calls `/api/v1/search` (see "Semantic
  search") with the user's key. It returns the semantic hits, then the keyword hits they missed,
  or, when semantic search is off or failing, the keyword hits labelled as such. Only the
  `assistant` tool set defines that parameter, so Claude Code sessions, loom agents and the MCPB
  bundle never see it.

### Model provider

The `model_provider` system setting holds the key Weaver's own features use to call a language model:
`{provider, model, base_url, api_key}`, where `provider` is `anthropic`, `model` defaults to
`claude-haiku-5-5` and `base_url` (optional, http or https) sends calls through a gateway. The key is stored
as `crypto.Encryptor` ciphertext (the encryptor is keyed from `ENCRYPTION_KEY`, or derived from `JWT_SECRET`
when that is unset), so changing that secret leaves the key unreadable until an admin enters it again.
`GET`, `PUT` and `DELETE /api/v1/admin/settings/model_provider` are admin only. `GET` and `PUT` answer with the
mask (`••••••••`) in the key's place, or `""` with `key_unreadable` true when it cannot be decrypted, and `DELETE`
answers 204. A PUT that sends the mask or an empty key keeps the stored key, but only while that key still
decrypts; otherwise the PUT is refused with `model_provider_key_required`. The generic `GET /admin/settings`
list masks it too, and the generic `PUT` and `DELETE /admin/settings/{key}` refuse it with
`model_provider_generic_write`.
`api/internal/modelprovider` reads it: `LoadConfig` returns `ErrNotConfigured` or `ErrKeyUnreadable`, and
`Client.JSON` makes one structured-output call, returning an `*Error` whose `Kind` is `key_rejected`,
`billing`, `no_such_model`, `rate_limited`, `unavailable`, `bad_request`, `refused` or `bad_output`; the first
five are provider-level (`ProviderLevel()`: every call would fail alike), and an error carries the status and
the provider's message, never the key. The client ignores the `ANTHROPIC_*` environment
(`option.WithoutEnvironmentDefaults`) and sends the key in the `x-api-key` header, set with
`option.WithHeader`, because the SDK's `option.WithAPIKey` sends `Authorization: Bearer`. The assistant
container (`ASSISTANT_ANTHROPIC_API_KEY`) and the Graphiti service still take their keys from the environment.
The card is on System Settings, Integrations (`web/src/components/modelProvider/ModelProviderCard.tsx`).

### Item checks

A check asks the model provider whether an open work item repeats, overlaps, contradicts or has been made stale by
another item of its project, or contradicts its own comments. Only open items (status category `todo` or
`in_progress`, read from the `work_item_categories` view) are subjects; a candidate may have any status. The model
sees the title, description and comments, internal ones included, of the subject and of up to five nearby items. The
kinds are `duplicate`, `overlap`, `conflict`, `stale` and `self_stale`, with confidence `high` or `medium`: the
model's `low` answers are dropped. The switch is the `feature_item_checks` system setting, off when absent.

Migration `000099_item_checks` adds two tables. `item_check_queue` has one row per touched item: `due_at`,
`first_change_at`, `seq`, the lease (`leased_until`), the backoff (`attempts`, `next_attempt_at`, `last_error`), and
the `input_hash` and `checked_at` of the last check. `item_findings` is unique on `(kind, item_a_id, item_b_id)`. A
both-ways kind (`duplicate`, `overlap`, `conflict`) stores its two items in UUID order, so either side's report lands
on one row; a subject-only kind (`stale`, `self_stale`) stores the subject as `a` and the other item as `b`, and
`self_stale` has `b = a`. `reported_by_a` and `reported_by_b` mirror whose latest check reported the finding. Work
items are soft-deleted, so the foreign keys never cascade for them: every read joins live items, and a finding that
names a deleted item is deleted in code.

An item becomes due after `embed.index` or `embed.delete` for it or one of its comments
(`api/internal/workers/embed_index.go` calls `ItemCheckService.ItemChanged` and `CommentChanged` once the embedding is
current), and after an `item_check.mark` event, which the work item and sub-item services publish when a relation or a
parent changes (`publishItemCheckMark` in `api/internal/service/item_check_publish.go`, best effort: an item write
never waits on it). After `embed.index` or `embed.delete` an open item, its nearest open items and the open items it
shares a finding with are marked; `item_check.mark` marks exactly the items it names; the embedding backfill, which
sends no `embed.index` events, marks every open item when it finishes (`EmbeddingsRebuilt`, retried in place up to three attempts, so a
failed mark does not redo the backfill). `ItemCheckRepository.MarkDue`
makes the row due `ITEM_CHECK_DELAY` (2 minutes) after the latest change, and never later than 10 minutes after the
first change not yet handled. Every mark bumps `seq` and resets the backoff; a finished check clears `due_at` only
while `seq` is the one it claimed, so a change made during a check stays queued.

`item_check.run` ticks every `ITEM_CHECK_INTERVAL` (30 s) and does nothing while the switch is off or the worker is
paused. `ItemCheckService.Advance` builds the client from the model provider setting, then claims due rows (`Claim`
leases them for 10 minutes and skips rows being claimed elsewhere) and checks up to four at once, until nothing is due
or a 2-minute budget is spent, asking the switch again before every claim. The four is per worker process and nothing
enforces it across processes, so N worker replicas run up to 4×N checks at once, each against the provider. Each check builds its input
(`api/internal/service/item_check_input.go`) and hashes it with the system prompt and the model name: a row whose hash
is unchanged makes no call and is only marked checked. An item without an embedding waits 5 minutes. The caps, in
runes, are 9,000 for the subject's description and 14,000 for its newest comments, 6,000 and 6,000 for a candidate's,
and 500 for each statement and the explanation. `parseItemCheckFindings` validates the answer in Go: a finding whose
kind or confidence is unknown, whose explanation is empty, or whose other item is not one shown to the model is
dropped, a `duplicate` or `overlap` between items joined by a parent link or a relation is dropped, and of findings
with the same kind and other item the most confident stays. `ApplyCheck` stores the result in one transaction under
the subject's queue-row lock, replaces what the subject reports and deletes the findings no item reports and no one
dismissed.

The nearest-items queries (`itemCheckNearestOpenQuery` and `itemCheckNearestAnyQuery`) are exact within the subject's
project: they select its embeddings in a `MATERIALIZED` CTE and sort by cosine distance after, since an index scan
would return its nearest rows over every project and filter afterwards. A failure of one item (an answer that does not
parse, a bad request) spends an attempt: `retryDelay` waits 1 minute, 5 minutes, 30 minutes and 2 hours, and the fifth
failure gives up, leaving the item until it next changes. `Retry` and `GiveUp` act on the attempt count only while the
row's `seq` is the claimed one. A provider-level failure (the `modelprovider.Kind`s `key_rejected`, `billing`,
`no_such_model`, `rate_limited` and `unavailable`, a call that outlives its 2-minute deadline, a missing or unreadable
key) spends no attempt: the row is released and the worker writes the `item_checks_status` setting, `{reason, message,
since, retry_at}`, with `reason` one of those kinds, `not_configured` or `key_unreadable`. Ticks then wait for
`retry_at` (2 minutes), probe with one row at a time, and delete the setting when a call succeeds or nothing is
waiting. Saving the model provider, or turning the switch on, clears it so the worker tries at once.

A closed item stops reporting (`StopReporting` takes the queue-row lock, clears the item's marks and its `input_hash`,
deletes the findings nobody reports, and does nothing for an item that is open again by then), and its neighbours and
finding partners are checked again. A deleted item, or one in a deleted project, is forgotten (`ForgetItem` deletes
its queue row and every finding naming it), and its partners are checked again. A dismissed finding nobody reports any
more is kept so the same report does not return as new; restoring one nobody reports deletes it.

The findings routes are `GET /api/v1/{namespace}/projects/{key}/items/{n}/findings` (`?include_dismissed=true` adds
dismissed ones) and `POST …/findings/{findingId}/dismiss` and `…/restore`
(`api/internal/handler/workitem_findings.go`); work item responses carry `open_findings_count`. A both-ways finding is
shown by each of its items and a `stale` or `self_stale` one by its subject alone, while that item is open and the
other item is live; the routes answer empty (or 404 for a change) while the switch is off. `GET
/api/v1/admin/item-checks` answers `{enabled, waiting, paused}`, and `POST /api/v1/admin/item-checks/recheck` marks
every open item due and answers the same, or 400 `item_checks_off`.

`PUT /admin/settings/feature_item_checks` takes a JSON boolean (`item_checks_value_invalid`) and turns on only with
semantic search stored as true (`item_checks_needs_semantic_search`) and a model provider holding a key
(`item_checks_needs_model_key`); turning it on marks every open item due, through `MarkAllOpenDue`. Turning semantic
search off, or deleting its setting, turns item checks off. `DELETE /admin/settings/model_provider` is refused with
`model_provider_in_use` while it is on. The setting is public: `GET /settings/public` carries `feature_item_checks`
beside `feature_semantic_search`. The API reads it through its own `FeatureFlagCache` (60 s), which the settings
change hook empties with `Invalidate` so the replica that took the change serves or hides findings at once. The card
is on System Settings, Features (`web/src/components/itemChecks/ItemChecksCard.tsx`). `ITEM_CHECK_INTERVAL` and
`ITEM_CHECK_DELAY` are read by the worker (`api/internal/config/config.go`), and the E2E stack sets them to 5 s and 1
s.

Five readers show the findings an item shows, each gated by the switch. The list filter `has_problems=true` (a query
param, a saved-search field and the `has_problems` URL key) is the SQL fragment `hasOpenFindingsSQL`
(`api/internal/repository/workitem.go`), which must agree with `itemFindingShownQuery`, the query behind the open
count and the findings list (`TestDB_WorkItemList_HasProblemsAgreesWithCountOpen` pins it); `WorkItemService.List` and `ListAcross` answer an empty list for it while
the switch is off. The item page's **Possible problems** section is `ItemProblems`
(`web/src/components/itemChecks/ItemProblems.tsx`), one read of the findings route with `include_dismissed=true`, which
the section splits into open and dismissed findings. The list row's
mark is `ProblemsBadge` (`web/src/components/workitems/ProblemsBadge.tsx`), in the table and the mobile card from
`open_findings_count`. The filter control (`showProblemsFilter` on `WorkItemFilters`) shows on the project and global
Items pages and on both graph pages, which share the Items pages' filter state and load through the same list
endpoints, while item checks are on (`useItemChecksOn`) or the filter is already set; a project and global scope switch
carries `has_problems` (`ALWAYS_CARRIED` in `web/src/utils/scope.ts`). The MCP `get_items` tool has a default `problems`
section that calls the findings route only for an item whose `open_findings_count` is above zero and lists at most 20
open findings, then a line counting the rest, and `find_items`
takes `has_problems`. An agent session's starting prompt lists at most five open findings, high confidence first, each
line neutralised like other item text (`agentPromptFindingLines` in `api/internal/service/agent_prompt.go`); the
session service reads them through `ItemFindingsReader` (`api/internal/service/item_findings_reader.go`), which
answers with none and no query while the switch is off, and the server and the worker both wire it
(`api/cmd/server/main.go`, `api/cmd/worker/main.go`).

### Agent chats waiting on you

An item chat of the assistant waits on its user when an approval is pending (`awaiting_approval`, which counts
with no model call and whatever the switch says) or when its last turn's verdict is `needs_you`. The verdict
comes from a cheap model call through the model provider, behind the `feature_assistant_waiting` system setting
(a JSON bool, unset is off, listed in `GET /settings/public`). `SystemSettingService.Set` refuses turning it on
while `modelprovider.LoadConfig` fails, with `feature_assistant_waiting_needs_provider`; a key lost later leaves
the switch on and each call is skipped.

- **When a turn is judged.** `AssistantService.handle` judges an item chat's turn (never General or a temp chat)
  when its `turn_done` arrives after at least one `text_done` and no `error` event, the service has a judge
  (`AssistantDeps.Judge`, `*AttentionJudge` in `api/internal/service/assistant_attention.go`) and the switch is
  on. A turn the process lost (`processGone`) is never judged. The judgement runs on its own goroutine after the
  state's lock is released: at most 3 calls at once, 30 s each with the wait for a slot, effort `low`.
- **What is sent.** The item's display ID and title, who started the turn (`person`, `move` for a run a status
  move started, `""` for a turn resumed after an API restart) and the turn's last reply (its last 8 KiB). The
  prompt is the text the person typed (its first 2 KiB), never the expanded request (no skill body, page context
  or tag blocks); a run's is `attention.MovePrompt` of the move's names and the skill's name. The request, the
  system prompt and the answer check are `api/internal/attention`.
- **Storing it.** `assistant_conversations` holds `attention_verdict` (`needs_you`, `done` or `stopped`),
  `attention_gist` (one line, at most 100 characters), `attention_at` (when the judged turn ended, UTC) and
  `attention_turn`, a counter. `ClearAttention` drops the verdict and bumps the counter: `send` calls it after
  claiming a turn and before `SendTurn` and keeps the new value on the chat's state, and New chat and close call
  it too. `SetAttention` writes only while the row is still at the turn it judged and open, so the answer of a
  judgement still running when the user sends again matches no row and is dropped.
- **The list.** `GET /assistant/conversations` gives an item chat's verdict as `attention`
  (`{"verdict", "gist", "at"}`), or `null` with none, on General and temp chats, and while the switch is off.
  Turning the switch off clears nothing; a verdict outlives only a chat in which nothing has happened since.
  Each tab also carries `created_at`, when its conversation was created (UTC).

### Phone notifications

A phone buzzes when an entry has been on a user's Feed for one minute, once per wait, on each of the user's
devices. The web app is installable (a manifest, icons and a service worker) because an iPhone delivers Web
Push only to a site on the Home Screen. Migration `000123_feed_push` adds the schema; rules for changing it are
in [`docs/claude/feed-push-notifications.md`](claude/feed-push-notifications.md).

- **Tables and columns.** `push_subscriptions` holds one row per device (`user_id`, a unique `endpoint`, the
  browser's `p256dh` and `auth` keys, `user_agent`, `created_at`, `updated_at`, `last_success_at`).
  `push_vapid_keys` holds the instance's one VAPID key pair, the private half encrypted by `crypto.Encryptor`;
  the API and the worker may both need it first, so `PushRepository.EnsureKeys` inserts if absent and both read
  what the table holds. `loom_sessions` gains `wait_since` (when the current wait began; null while not
  waiting) and `wait_notified_at` (when the check claimed it), and `assistant_conversations` gains
  `attention_notified_at`. The migration marks every wait and verdict that exists when it runs as told.
- **The wait rule.** `LoomSessionRepository.UpdateState` (`api/internal/repository/loom_session.go`), the one
  method that stores a session's state, sets both session columns in its one `UPDATE`, from the row's old values
  and the state being stored. Its callers, all through `AgentSessionService.applyState` (the API's live feed, `Get`, the worker's `loom.sync`, the
  close machine, and `readPromptState`, which a prompt send reads first) differ in which runs when, so the rule cannot live in any one of them; the statement reads the old
  row under its row lock, so two callers storing the same change agree. A session waits by the Feed's
  predicate (`needs_you`, or `your_turn` with verdict `done`). Not waiting clears both columns. A wait that
  begins sets `wait_since` and clears the mark; so does a stored loom `since` later than `wait_since`, which
  tells a new wait from the one before when nobody saw the session working in between. The start is loom's
  `since` when given (loom's text, stored as `status_since` and parsed by `parseLoomSince`), never before the
  row's previous `synced_at`, else the time of the read; it is not capped at now, so loom's clock and Weaver's
  must agree. An ended row is left alone. A chat verdict's wait starts at the stored `attention_at`, and
  `setAttentionQuery` and `clearAttentionQuery` clear `attention_notified_at`.
- **The check.** The worker's `push.feed` task (`api/cmd/worker/main.go`, every `PushCheckInterval`, 15 s,
  bounded by `PushCheckBudget`) runs `FeedPushService.Check` (`api/internal/service/push_feed.go`). It claims
  every session wait at least `PushWaitDelay` (60 s) old that the Feed shows its assignee
  (`LoomSessionRepository.ClaimDueWaits`, one `UPDATE ... RETURNING`), then every chat verdict
  (`AssistantRepository.ClaimDueAttention`, only while `feature_assistant_waiting` is on and the owner is still
  an active admin), and only then sends: a crash in between loses that buzz rather than repeating it. A wait is
  claimed whether or not its assignee has a device, so a device added later gets no backlog.
- **Approvals.** A chat's pending approval is not stored; it lives in `AssistantService`'s memory in the API
  process. `AssistantService` starts a `PushWaitDelay` timer per approval, and the timer, if that approval is
  still pending and its stretch of pending approvals has not told yet, calls `FeedPushService.ApprovalWaiting`.
  The stretch ends when the pending list empties. An API restart loses the timers and the approvals together.
- **The sender.** `PushService` (`api/internal/service/push.go`) owns subscriptions, keys and sending, and both
  processes build one. `Notify` encrypts the payload per device (RFC 8291, `aes128gcm`) and `webpush.Sender`
  (`api/internal/webpush/sender.go`) posts it with a VAPID header, a 12-hour TTL and high urgency, 10 seconds
  per attempt, and retries a 429, a 5xx or a transport error twice. 404 and 410 delete the subscription; any
  other refusal is logged and the subscription kept. The payload is Declarative Web Push JSON
  (`{"web_push": 8030, "notification": {...}}`), which Safari 18.4 and later can show without the service
  worker; `ellipsize` (`api/internal/service/push_text.go`) cuts titles at 100 characters and bodies at 200.
  Links are absolute, built from `BASE_URL` by `api/internal/weburl`.
- **The host rule.** An endpoint is accepted, and sent to, only when it is an `https` URL on one of
  `webpush.DefaultHosts` (`push.apple.com` and subdomains, `fcm.googleapis.com`,
  `updates.push.services.mozilla.com`, `notify.windows.com` and subdomains). `EndpointAllowed` runs when a
  subscription is stored and again before each send, and the sender follows no redirects. The list is a
  constructor input, not a setting.
- **The routes** (signed in, under `/api/v1/user/push`): `GET /` returns the public key; `POST /subscriptions`
  upserts a device by endpoint, moving the row to the caller (a device belongs to whoever is signed in on it),
  and keeps the caller's 20 most recently updated; `DELETE /subscriptions?endpoint=` removes the caller's
  device; `POST /test` sends the test notification to one of the caller's devices and reports the push
  service's answer, at most once every 10 seconds per user (429 `push_test_too_soon`).
- **The service worker.** `web/public/sw.js` is plain JavaScript at a fixed address so its scope is the whole
  site. It shows the notification a push describes (a generic one when the payload cannot be read), opens the
  link on a tap (a link to another origin opens the Feed on its own origin instead), and takes over at once on install. It has no `fetch`
  handler and caches nothing. `docker/nginx.conf` serves it and `manifest.webmanifest` with
  `Cache-Control: no-cache` and `/icons/` for a day. `registerServiceWorker` and the device section
  (`web/src/utils/pushDevice.ts`, `web/src/components/preferences/PushDeviceSection.tsx`) are the client.

### Blocking dependencies

`blocks` and `blocked_by` relations are two spellings of one edge, kept apart from the
sub-item hierarchy: they never change a parent, a child or a progress rollup. Migration
`000068_blocking_views` adds two views that every blocking query reads:

- `blocking_edges` (`blocker_id`, `blocked_id`) puts both spellings in one shape. Creating a
  link refuses one whose edge already exists in either spelling (`relation_already_exists`).
- `work_item_categories` gives each item that is not soft-deleted, in a project that is not,
  its status category through the project's type workflow, falling back to the default
  workflow. Joining it is what drops deleted blockers and items.

Blocked state is computed on read, never stored. An *open* item is one whose category is not
`done` or `cancelled`; an item is *blocked* when it is open and has an open blocker, and *ready*
when it is in `todo` with none. `blocker_summary.open` and `sub_item_summary.blocked` are filled
in batches by `enrichWorkItemsWithHierarchy` (`api/internal/service/sub_item.go`); the sub-items
endpoint's rows (`model.SubItemDetail`) get their own `blocker_summary` from
`attachSubItemBlockerSummaries` in the same file, since they aren't work items. The list
filter `dependency=blocked|ready` (`is:blocked` / `is:ready` in search) runs the same tests in
SQL. Creating a blocking link walks the existing edges with a recursive CTE and rejects a link
that would close a loop (`relation_cycle`) or whose chain passes `model.MaxBlockingPathDepth`
(`relation_chain_too_deep`); links are allowed across projects in the same namespace. A PATCH
that moves a blocked item into `in_progress` succeeds with a `blocked_item_started` warning.
When a status change closes an item's last open blocker, the service publishes
`notification.blockers_resolved`, which emails the assignee and watchers who keep that
preference on.

### Global view across namespaces

Web `/d` (backend slug `default`) is a view over every project the caller can see, in every
namespace; `/<namespace>/{items,milestones,repositories,agents}` are the same pages limited to
one namespace, and `/d/projects` groups the caller's projects by namespace. Four read endpoints
sit in the authenticated group outside `/{namespace}`, beside `GET /api/v1/projects`, with no
Namespace middleware (`GlobalHandler`, `api/internal/handler/global.go`):

- `GET /api/v1/items`: work items; filters are the per-project list's, plus `status_category`
  (`todo`, `in_progress`, `done`, `cancelled`). `status` and a display-ID `parent` are rejected
  with 400 (status names are per workflow, and a key is ambiguous across namespaces). The search
  box's qualifiers `is:blocked`, `is:ready`, `has:parent` and `has:sub-items` apply as in a
  project; a `parent:<id>` qualifier is a 400 (`parent_needs_project`). Rows carry
  `sla` as a project's do, computed for the page in three queries however many projects it spans
  (`SLAService.ComputeSLAAcross`); a failed lookup omits `sla` rather than failing the list. The web
  shows a list and a board whose columns are the four categories. Both are the project Items
  page's components: the list's columns come from `useWorkItemColumns`, the board is
  `WorkItemBoard` (read-only here), and phones get `WorkItemMobileCard`s.
- `GET /api/v1/milestones`: milestones with progress.
- `GET /api/v1/repositories`: repositories linked to an in-scope project, plus the whole catalog
  of every namespace the caller is a `namespace_members` member of. Project membership alone
  never exposes a catalog. Naming `project` drops the catalog half.
- `GET /api/v1/agent-sessions`: active sessions only, as the per-project Agents page lists. With
  `include_ended=true` (any other value is ignored) it lists each item's latest session instead
  (`AgentSessionService.ListLatestAcross`, `LoomSessionRepository.LatestAcross`: the active one,
  else the newest, as `LatestForItem` picks it), ended ones included, in the same row shape and
  keyset paging, for the All-level graph. Every session response carries `branch`, `merged_at`
  and `merge_commit`, each `null` until known.

Each takes optional `namespace=a,b` and `project=<namespace>/<KEY>,...`, which only narrow: an
unknown or out-of-scope slug contributes nothing, and a bare key that matches projects in more
than one namespace is a 400. Every row carries `namespace_slug`, `namespace_name`,
`namespace_icon` and `namespace_color`. Item, milestone and agent-session rows also carry
`project_key` and `project_name`; repository rows carry `projects[]`
instead, one entry (`namespace_slug`, `project_key`, `project_name`) per in-scope project that
links the repository, since a catalog repository may link none. The client builds links from
these (`toUrlSegment(namespace_slug)`), since two namespaces can share a key. The MCP
`find_items` calls `/items` when given no `project`, adding `namespace=` only when the call names a
namespace, and prints a key that exists in two namespaces as `namespace/KEY-N`.

**Scope.** `ProjectService.ResolveScope` is the authorization boundary: the caller's projects
where their `project_members` role is not `customer`. A global admin sees every non-deleted
project unless their `hide_non_member_projects` preference is on, as `ProjectService.List` does,
and the repositories page then also lists every namespace's catalog. It is resolved on every
request and never cached, so removing a member takes effect on the next request.

Per-namespace data a page needs (GitHub App installations, namespace slugs) is looked up for the
whole page at once, in one query with `namespace_id = ANY($1)` or from one listing, never once per
namespace or project: `SourceRepoAuthSources.AuthSourcesFor` does it for the repositories page, and
`TestListAcross_AuthSourcesBatched` pins that. A first segment that `r.Route` or `r.Mount` registers
at the top of `/api/v1` must also be in `reservedSlugs` (`api/internal/service/namespace.go`), or a
namespace of that slug loses its project routes: `TestCreateNamespace_ReservedSlug` loops over that
map, though nothing checks the map against the router.

**Web scope.** The web app's scope is a namespace (`default` is Global, URL segment `d`) and a
project or All, read from the URL: `/d/<page>`, `/<ns>/<page>`, `/<ns>/projects/<KEY>/<page>`
(`web/src/utils/scope.ts` maps paths and scopes both ways, with the pages each level has).
`NamespaceGuard` stores the last scoped URL's scope in localStorage as `weaver_scope`;
`useScope()` (`web/src/hooks/useScope.ts`) returns the URL's scope, or that stored one on
`/user`, `/preferences` and `/admin`. Opening `/` lands in the stored scope (`landingPath`): a
namespace other than Global only if namespaces are enabled and the caller's namespace list holds
it (else `/d/projects`), and a project's overview only if the caller's project list still holds
that key in that namespace (else the namespace's projects list). Signing out clears it.

**Query shape.** A page runs a constant number of queries, never one per namespace or project:
the scope query (`ProjectRepository.ListScope`, returning each in-scope project with its
namespace), then one list query filtered with `project_id = ANY(...)` over the scope's IDs.
Namespace labels come from the scope, so the list SQL has no extra joins. Items add one lookup
of the page's status categories (`work_item_categories`) for the board, plus the batched
sub-item, blocker and parent summaries. Repositories add, whatever the namespace count: one
`namespace_members` lookup, one namespace listing when `namespace=` is given or the caller is
an admin, one query for the page's GitHub App installations
(`GitHubAppService.AuthSourcesFor`, `namespace_id = ANY($1)`) and one for mirror statuses;
`TestListAcross_AuthSourcesBatched` pins the installation lookup.

### Work item graph

Both item lists, `GET /api/v1/{namespace}/projects/{projectKey}/items` and the global
`GET /api/v1/items`, take an opt-in `include=relations`; any other value is a 400. The response then gains two arrays.
`relations` holds each relation with an end on the page and both ends readable (`id`, `source_id`,
`target_id`, `relation_type`). `related_items` holds the readable ends that are not on the page,
with `display_id`, `project_key`, `item_number`, `type`, `title`, `status`, `status_category` and
`namespace_slug` (for links, since two namespaces can share a key). The project list also fills
`status_category` on its rows under `include`, as the global list always does. *Readable* is the
parent-summary rule in `api/internal/service/sub_item.go` (a global admin, a system key, or a
non-`customer` membership in the end's project), and a relation with an unreadable end is left
out entirely, so no relation reveals an item the caller cannot read. The lookup
(`WorkItemService.RelationsForItems`, `api/internal/service/item_relations.go`) is one
`ListTouchingItems` query per page, `= ANY($1)` over the page's item IDs, plus one membership
lookup when a related end lies outside the page; without `include` nothing extra runs and the
response is unchanged. Saved searches accept `view_mode` `graph` beside `list` and `board`;
`include` is not a filter and is never stored in one.

On the web, both items pages (`web/src/pages/WorkItemListPage.tsx` and `web/src/pages/GlobalItemsPage.tsx`) offer a Graph view
beside List and Board (`?view=graph`). The same view has a page of its own, listed under Overview
in the sidebar: `/:namespace/projects/:projectKey/graph` (`web/src/pages/ProjectGraphPage.tsx`) and
`/:namespace/graph` (`web/src/pages/GlobalGraphPage.tsx`), both drawing `WorkItemGraphView` in fill
mode, so the canvas fills the window from `lg` up. The project page remembers its filter apart from
the Items page's, under the `graph_view_state` user setting, through `useProjectItemsView`
(`web/src/hooks/useProjectItemsView.ts`); the All-level page starts on the open categories
(`todo`, `in_progress`) whenever a navigation brings it to a URL with no filter, a scope switch
included. Neither page's URL carries `view`. `useWorkItemGraph` (`web/src/hooks/useWorkItemGraph.ts`)
loads the filtered items page by page with `include=relations`, `limit=100`, up to 1,000 items,
and says so when it stops short. The pure model, which turns the items and relations into nodes,
edges, states (can start, blocked, ready to close) and stand-ins for parents a filter hides, is
`web/src/utils/workItemGraph.ts`, with its paint rules in `web/src/utils/workItemGraphPaint.ts`.
The canvas (`web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`) draws it with Sigma.js,
lazy-loaded behind an error boundary, and shares the memory graph's layout worker. One load gets
one layout; a refetch with the same filters merges in place, keeping positions and the camera.

A node's shape shows its item type: a task is a circle, a bug a diamond, an epic a hexagon, a ticket
a rounded square and feedback a pill; a parent stand-in, which has no type, is a circle, while a
related-item stand-in carries its type and draws that shape (`nodeShape` in
`web/src/utils/workItemGraphPaint.ts`). The canvas draws them with Sigma's own shapes plus a hexagon
of its own (`web/src/utils/workItemGraphShapes.ts`), each scaled to the circle's depth
(`SHAPE_SCALE`) so its fill, bands and agent mark keep their size. The layout (noverlap and
`packBlock`) reads each scaled shape as a circle of its circumradius: shapes never overlap, and a
large graph spreads somewhat wider than its shapes need. The legend, the hover tooltip and the
zoomed-in cards name the type.

A node also shows its agent session's state as a mark inside the dot, chosen by the session's meaning
(`sessionMeaning`, `agentMark` in `web/src/utils/workItemGraphAgents.ts`): working (starting, working, waiting on a
job, closing), waiting on you (needs you: the dock's "Needs your answer" group), finished (done) or stalled (idle,
paused, can't reach loom; drawn muted, and the legend reads "Agent idle or stalled"), and none for an ended session
or a stand-in. Each page passes the sessions it
already polls: the project pages `useProjectAgentSessions` (`web/src/hooks/useAgentSession.ts`),
the All level `useGlobalAgentSessionsByItem` (`web/src/hooks/useGlobal.ts`), which pages the global
list to its end. With loom off neither asks and no mark or legend entry shows; a failed list draws
no marks and never blocks the graph. `nodeAgents` (`web/src/utils/workItemGraphAgents.ts`) joins
the sessions to the nodes by work item ID, and the canvas draws each glyph as signed-distance shapes
in a node layer of its own, `layerAgentMark` (`web/src/utils/workItemGraphAgentLayer.ts`), in an ink
that contrasts with the fill (`agentInk`). A session change restyles its node alone, with no layout.
The tooltip and the selection card say the state in words, as the List's agent indicator does
(`agentStateLines`, `web/src/utils/agentSession.ts`).

The amber "ready to close" halo also fires for a merged session: the item's latest session's branch is
merged, that session has ended or its agent reports done, and the item has no unfinished sub-items.
`readyRule`, `mergedReadyNodes` and `nodeNeedsRestyle` (`web/src/utils/workItemGraphAgents.ts`,
`web/src/utils/workItemGraphPaint.ts`) decide it, and the canvas restyles in place. The tooltip and
the cards name the rule and show the branch line. The All-level Graph page, and the All-level Items
page in Graph view, read the global list with `include_ended=true`, so an ended session still counts.

A click on a node makes it the current item (drawn by the canvas as a `selected` Sigma state with a
ring); a double-click opens the item, Escape or a click on the empty canvas clears the current item,
and Shift-click pins or unpins a node's card (a Shift double-click is ignored). The open cards are
one pure model, `web/src/utils/workItemGraphCards.ts`: the current item, the pinned cards with their
positions, and each card's `details` flag, with one function per event (`selectCard`,
`toggleShiftCard`, `pinCard`, `unpinCard`, `activateCard`, `raiseCard`, `closeCard`, `clearCurrent`,
`closePinned`, `moveCard`, `setCardDetails`, `syncCards`). `WorkItemGraphView` holds that state and
syncs it on each load, so a refresh drops a card whose item left the graph. `GraphCardLayer`
(`web/src/components/workitems/graph/GraphCardLayer.tsx`) draws every card, the ring around the
current dot and a tie line from each pinned card to its dot. The current card hangs beside its node
and follows the camera through style writes on every frame, never a render: the canvas calls
`onFrame(locate)` with a locator for any node's screen point, and the layer's `place(locate)`
positions the cards. A pinned card stays where it
was left, drags by its header, is clamped to the canvas, and is pushed back inside when the canvas
shrinks. One `ResizeObserver` caches the cards' sizes and sets `--card-max-h`. The toolbar's **Close
all** ("Close pinned (N)") closes the pinned cards, and a closing card hands focus back to the
stage (`work-item-graph-stage`) when it held it.

Zoomed in past the fitted view, the canvas draws cards instead of dots. The rule is `cardsShow`
(`web/src/utils/workItemGraphZoom.ts`). Zoom is the camera ratio the last fit aimed for over the
current one (the first layout's fit, **Fit** and the unlinked toggle's refit record it; Find zooms
to an item and is not a fit). Cards enter at 1.5x zoom with at most `CARDS_ENTER_COUNT` nodes in
view and a `spread` of at least `CARDS_ENTER_SPREAD` (the median distance from a node to its
nearest neighbour, in units of the small card's box `ZOOM_CARD`, 224 by 64 px), and stay down to
1.25x and `CARDS_LEAVE_SPREAD`, so a node at a threshold doesn't flicker. A node is in view within
half a card of the canvas's edge (`inView`). More than `CARDS_CAP` nodes in view never show cards,
showing or not. Only a camera frame judges the zoom and the spread again: every other frame (a
resize, a selection change, a merge, a visibility change) is held (`hold`) and keeps the answer unless
the cap is passed, because the dock opening beside the canvas shrinks the drawing, and the spread with
it, at the same zoom. A camera frame with nothing in view keeps the answer too while the zoom clears
its threshold. The canvas runs the rule on every frame it reports, turns Sigma's `renderLabels`
off while cards show, and reports the nodes in view through its `onCards` prop (sorted node IDs,
empty while dots show). `GraphCardLayer` takes them as `zoomed` and draws a `GraphZoomCard`
(`web/src/components/workitems/graph/GraphZoomCard.tsx`, a link with the item's ID, title and
badges) on each, centred on its node by `place(locate)`; the current item's full card stands in
place of its small card at `inPlacePosition`, not beside the node as it does at dots, and pinned
cards stay where they were left. The badges take the project's statuses, which `ProjectGraphPage`
and `WorkItemListPage` pass; the All level passes none and a badge reads the node's own status name
and category.

A small card takes a dot's clicks: the first click selects, a second within the double-click window
opens. Sigma never sees those events, so the layer hands them over through the canvas's
`GraphCanvasControls` handle: `wheel` zooms, `press` starts a pan from Sigma's mouse layer, and
`noteClick` records the click for the double-click. The test handle's `cards()` reports the set as
display IDs.

A loaded item's card (`GraphSelectionCard`, `web/src/components/workitems/graph/GraphSelectionCard.tsx`,
sized by its `w-80` class and named by its ID and title) shows its type, status, priority and complexity badges, a Blocked chip,
**Pin** or **Unpin**, **Open item** (through the view's `onOpen`, so the Items page saves its list filter first (ADEVT-694)),
**Mark done**, a **Move to** menu of its type's workflow transitions (`cardMoves` in
`web/src/utils/workItemGraphActions.ts`, with the Board's sub-item guard; a failed workflow load
shows its error with Retry), **Assign to me** (offered by `assignToMeAction` only to a real owner,
admin or member of the project, since the API refuses any other assignee, and shown in place of
`AgentButton`'s assign hint) and the agent control (`AgentButton`); a stand-in shows its identity and
the link only. A **Details** toggle opens `GraphCardDetails`
(`web/src/components/workitems/graph/GraphCardDetails.tsx`), whose data comes from three places:
the graph rows (`GraphNode.detail` copies the row's description, repositories, people, dates and
labels, null on a stand-in), the agent session (`useAgentSession`, with `AgentButton`'s options so
both share one query, shown for a live session only) and two requests made only while Details is
open and only for the item's own card: `useComments` (the latest comment, `latestComment` in
`web/src/utils/workItemGraphDetails.ts`) and, when the item has a milestone, `useMilestones`.
Whether a new card opens with Details is the `graphCardDetails` user preference (default off); the
view keeps the last toggle in local state until a reload, since the preference's save invalidates
only once it succeeds. Times show relative and local (`relativeTime`, `localDate`,
`web/src/utils/relativeTime.ts`).

Moves run in one view-level hook, `useGraphItemMove` (`web/src/hooks/useGraphItemMove.ts`), and the
Start agent dialog (`StartAgentModal`) lives in the view as well, so a pending move, its
transition-action warnings, its error and an open modal outlive their card. The hook asks the
start-blocked confirm for a blocked item entering in progress and saves with `updateWorkItem`.
Assignments run the same way in `useGraphItemAssign` (`web/src/hooks/useGraphItemAssign.tsx`): it reads
the item's current assignee first, since the graph's rows can be stale, and taking another member's
item asks "Take over from …?" in a dialog the hook owns, so it outlives the card; the button stays pending until the graph's refetch lands (held no longer than the moves'
`REFETCH_HOLD_MS`), then reads "Assigned to you" for 2 s, and a failure shows the same named banner. A
node of the All-namespaces page can belong to any namespace, so each card's reads (workflow,
members, comments, milestones), the confirm's blocker list, the move and its invalidations all carry
the node's namespace (`paneNamespace`). Selecting a node also shows the item in the Assistant and
Agents dock through `showItem` (`web/src/contexts/DockContext.tsx`): it selects the item on the view
the dock shows now, opens a closed dock from `lg` up, and never asks the chat lookup, which reopens
a closed chat.

### Workflow settings

Two settings on a `workflows` row (migration `000114_workflow_agent_settings`), read with every
workflow (list and detail, admin and project routes) and written by the same `POST` and `PATCH`
routes: `agent_moves_items` (`BOOLEAN NOT NULL DEFAULT false`: whether an agent session may move the
items it works on) and `merged_status` (`TEXT`, `NULL` for none: the status an item moves to when
its pull request merges). The response always carries both, `merged_status` as `null` when unset.

- A `PATCH` that leaves a field out keeps the stored value; `merged_status: ""` clears it. A
  `POST` that leaves them out creates the workflow with `false` and none, and its `merged_status: ""`
  also means none.
- `checkMergedStatus` (`api/internal/service/workflow.go`) refuses a `merged_status` that names no
  status of the workflow as the write leaves it with `workflow_merged_status_unknown` (400, param
  `status`): the new statuses when the write replaces them, else the stored ones. So a `PATCH` that
  drops the merged status without clearing it is refused too.
  `TestWorkflowHandler_MergedStatusUnknown` pins the cases.

### Built-in workflows

`WorkflowService.SeedDefaultWorkflows` (`api/internal/service/workflow.go`) runs at startup and creates
three system-wide workflows with `is_default` on (a "built-in"): Task Workflow, Ticket Workflow and
Superpowers Workflow. Task Workflow and Ticket Workflow are each created only when no built-in of that
name exists; Superpowers Workflow is skipped when any system-wide workflow has its name, in any letter
case (below). Either way a restart never rewrites one an admin edited.

- **Superpowers Workflow** (`superpowersWorkflow`, `api/internal/service/workflow_superpowers.go`) is the
  one whose sessions move items: `agent_moves_items` on, `merged_status` `done`, nine statuses (`new`,
  `backlog`, `open`, `design`, `plan`, `execution`, `review`, `done`, `cancelled`) and 26 transitions.
  It ships with eight transition actions: a `start_session` (policy `new`, skill `superpowers-workflow`,
  `continue_branch`) on each move from `new`, `backlog` and `open` to `design`, and an `end_session` on
  `design`, `plan`, `execution` and `review` to `cancelled` (a final prompt to commit and push) and on
  `review` to `done` (no prompt).
- **The `superpowers-workflow` skill** (migration `000115_seed_superpowers_workflow_skill`) is the global
  assistant skill, with no author, that the start action names. Its body holds the stage rules a loom
  agent session follows (design, plan, execution, review, going back, uploads, questions and the
  always/never list), and its status names are the workflow's. Its description says it is not for the
  assistant chat. An admin edits it at `/admin/assistant-skills`, and the migration never rewrites a live
  global skill of that name, so a later change to the shipped text needs a new migration (the old one has
  run once on every install). `TestDB_SuperpowersWorkflowSkillMigration` pins it (`make test-db`).
- **The Epic Runner** (migration `000122_seed_epic_runner_agent`) is an ordinary session agent, seeded once
  under a fixed id and never a built-in, so an admin edits or deletes it on the Agents page. A person starts
  it by hand on an epic they hold (the Start dialog's "Run as"): one session, on one branch, that triages
  the epic's sub-items into batches, waits for the person's approval of the batch plan and of each batch's
  design, builds each batch with subagents, merges it into the local default branch without pushing, and
  moves the batch's sub-items along Superpowers Workflow's statuses. It does that with its session key,
  whose moves run no transition actions, so no second session starts. Its instructions travel in the first
  prompt only, so the session saves them on the epic as an attachment (epic-runner-role.md) and keeps a run
  log comment there to find its place after a compaction. Nothing in the API, the web app or the MCP server
  knows the agent: the method is its text. The design is
  `docs/superpowers/specs/2026-12-17-epic-runner-design.md`; the manager that is an agent user, and hands
  sub-items to other agents, is ADEVT-1615's. `TestDB_EpicRunnerAgentMigration` pins the row
  (`make test-db`), and `TestEpicRunnerAgent_InstructionsFitASessionAgent` its text.
- **The actions are seeded once, with the workflow**, through `WorkflowRepository.CreateWithActions`: one
  transaction inserts the workflow, its statuses, its transitions and the actions, and an action naming a
  transition outside the workflow fails the call with no workflow row left. Nothing re-adds an action or
  a transition an admin removed, because the seed stops at the first system-wide workflow whose name
  matches (`strings.EqualFold`). A match that is not built in is also left alone and logged as a warning,
  and the built-in is then missing. `TestDB_Workflow_CreateWithActions` pins the storage and
  `TestSeedDefaultWorkflows_Superpowers` the seed.
- **A new project's default workflow is still Task Workflow.** `WorkflowRepository.List` orders by
  `is_default DESC, name`, which puts Superpowers Workflow first, so taking the first built-in would make
  every new project agent-driven. `pickDefaultWorkflow` (`api/internal/service/project.go`) takes "Task
  Workflow" by name, else the first built-in whose sessions don't move items, else the first built-in. It
  serves the project's default and the fallbacks of both default type-workflow seeds
  (`SeedDefaultTypeWorkflows` and a new project's own); the type map stays tasks, bugs and epics on Task
  Workflow and tickets and feedback on Ticket Workflow (`TestPickDefaultWorkflow`,
  `TestProjectService_Create_DefaultStaysTaskWorkflow`).

### Transition actions

Agentic actions attached to a workflow transition (`workflow_transition_actions`, one row per
action, `ON DELETE CASCADE` from `workflow_transitions`), run when a human moves a work item
across that transition. `TransitionActionService` (`api/internal/service/transition_action.go`)
manages them for system admins under
`/api/v1/admin/workflows/{workflowId}/transitions/{transitionId}/actions` (list, create, `PATCH`
and `DELETE /{actionId}`, `PUT /order`), only on system-wide workflows (`project_id IS NULL`).

- `allow_home_repo` (a `start_session` action only; a CHECK and `transition_action_home_repo_type`
  hold it) lets the action's start run in the project's home repository on an item linked to no
  repository or several; without it such an item's start fails, as it did before the setting
  existed. A start queued behind a closing session keeps the switch in its
  `agent_session_queued_starts` row (`allow_home_repo`), and the worker's start passes it on.
- `continue_branch` (a `start_session` action only; the CHECK
  `workflow_transition_actions_continue_branch_start` and `transition_action_continue_branch_type`
  hold it) makes the action's start continue the item's earlier branch (see the start bullet under "Loom agent
  sessions") instead of cutting a new one. A start queued behind a closing session keeps
  the switch in its `agent_session_queued_starts` row (`continue_branch`), and the worker's start
  passes it on.
- `action_type` and `session_policy` pair as `start_session` with `new` or `reuse_or_new`,
  `prompt_session` with `reuse` or `reuse_or_new`, `end_session` with `end`, and
  `run_agent` with `item_chat`; a CHECK holds the same pairs. Start and prompt actions need a prompt.
- `run_agent` (migration `000092_transition_action_assistant_skill` added it as `run_assistant_skill`;
  `000104_run_agent` renamed it) runs an assistant agent unattended, as the mover, in the mover's chat
  with that agent on the item (see "AI assistant"). It names the agent in `agent_id` (a row id, as
  every reference to an agent is) and carries a shared skill in `skill_name`, a `prompt`, or both. A
  CHECK requires an agent and at least one of skill and prompt, `context_fields` empty (the item
  chat's own preamble describes the item) and `post_output_as_comment` false (the agent posts its own
  hand-off), and forbids an agent on `prompt_session` and `end_session`, and a skill on every type but `start_session`. A write names the agent by `agent`,
  its key, and every read returns the key in `agent`. The service rejects a missing or unknown agent
  (`transition_action_agent_required`, `transition_action_agent_unknown`), one whose unattended rule
  is `off` (`transition_action_agent_not_unattended`), an agent on `prompt_session` or `end_session`
  (`transition_action_agent_unsupported`), neither skill nor prompt
  (`transition_action_run_needs_skill_or_prompt`) and the context-fields and post-output cases
  (`transition_action_context_fields_unsupported`, `transition_action_post_output_unsupported`).
  `skill_name` is a shared skill's name without the slash (`assistantSkillNamePattern`,
  `api/internal/service/assistant_skill.go`): a personal `/me:name` skill is refused, and whether the
  skill exists is checked when the run is queued and again when it starts, since a system workflow has
  no namespace or project to resolve it in. The `prompt` is sent after `/<skill_name>`, or alone, and
  is rendered with the template grammar below; one that renders to nothing, with no skill, fails the
  move's action with `transition_action_prompt_empty`. Deleting an agent, or turning its rule `off`,
  is refused while any action, disabled ones too, names it (`assistant_agent_in_use`).
  `ApplyTransitionAction` refuses the type, since a run never goes through an agent session.
- A `start_session` action may name a session agent (migration `000120_start_session_agent` dropped
  `agent_id IS NULL` from its arm of the CHECK `workflow_transition_actions_type_policy`; the down
  migration clears those agents first). The agent is optional, and a write names it by `agent`, its key, as
  `run_agent`'s is: `""` on an update clears it, and a type change clears a kept one unless the request
  names one. `resolveActionAgent` refuses a key that names no agent (`transition_action_agent_unknown`) and a
  chat agent (`transition_action_agent_place`, `place` `session`), as it refuses a session agent on a
  `run_agent`; the unattended rule is `run_agent`'s alone, and a save checks no sizes (the start checks
  the agent's instructions and the prompt against `agentMaxTransitionPrompt`). `startForTransition` and
  `newQueuedStart` pass the action's `AgentID` on, so the session, or the queued start the worker later
  runs, is started as that agent (see "Loom agent sessions"); with `reuse_or_new` a live session is
  prompted as it is, whatever agent the action names. Deleting an agent is refused while any action names it
  (`assistant_agent_in_use`), so only a start already waiting in the queue can name a deleted one,
  and the worker then fails that start with `agent_session_agent_unknown`. The options list the choices: `session_agents` (`key` and `name`,
  never null) beside `agents`, which stays the chat agents a `run_agent` may name, and each type's rule
  has `agent_optional` (true for `start_session`) beside `agent_required`, which stays true for
  `run_agent` only.
- A `start_session` action may also carry a `skill_name`: the skill's body follows the rendered
  prompt (`RenderTransitionPrompt`), resolved as the mover in the item's project and never a
  personal skill, and a missing one fails the action with `transition_action_skill_not_found`.
- **The alias.** `run_assistant_skill` is kept for old callers: a create that says it is saved as
  `run_agent` naming the Assistant, with a logged warning, and so is an update, unless the stored action
  is a `run_agent` naming another agent. That update is refused, as is any request that sends both the
  old type and `agent` (`transition_action_type_deprecated_conflict`). An update that sends no type is
  an ordinary partial update. Reads always say `run_agent`.
- The trigger engine (`api/internal/service/transition_trigger.go`) only queues a `run_agent` action: a
  run takes minutes, and the engine works inside the `PATCH` that moved the item. It renders the
  prompt's placeholders inline, calls `AssistantRunService.Enqueue` and records
  `transition_action_run` with outcome `queued` or `already_queued` and the `run_id`; it never calls
  `RecordRun`, as no output comment follows. `Enqueue`'s refusals (`assistant_unavailable`,
  `transition_action_needs_admin`, `assistant_skill_unknown`, the agent checks above,
  `transition_action_prompt_empty`, `transition_action_prompt_too_large`) become the move's warning like
  any other action's, and the first failing action still stops the rest. The rule that runs a move's
  actions only for the item's assignee is unchanged.
- A prompt is a template whose `{{placeholders}}` must name an entry of
  `model.TransitionActionPlaceholders`; `context_fields` must come from
  `model.TransitionActionContextFields`. Both lists live in `api/internal/model/transition_action.go`.
  `\{{` and `\}}` are a literal `{{` and `}}`. `parsePromptTemplate`
  (`api/internal/service/prompt_template.go`) checks a template when it is saved and again when it is
  rendered, so a template that saves renders.
- `TransitionPromptService.RenderTransitionPrompt` (`api/internal/service/transition_prompt.go`)
  renders an action's prompt for the trigger engine, loading the item's data as the mover. Placeholders
  render inline; the selected `context_fields` not used inline follow under `## Work item context`
  (a `start_session` leaves out the title and description, which its framing already shows). The
  item's content sits in `<work_item_data>` blocks labelled as data, not instructions. The result fits
  `transitionPromptLimit`: `agentMaxTransitionPrompt` (48 KiB, what `ApplyTransitionAction` accepts), or
  for a `run_agent` the run's 16 KiB message less the skill's `/name `: the oldest comments go
  first (at most the latest 50 are sent), then the description is cut, each with a note naming the
  MCP tool that reads the rest; past that it fails with `transition_action_prompt_too_large`.
- `ActionsFor(workflowID, from, to)` is the trigger engine's lookup: enabled actions, by `position`.
- A workflow edit keeps the transitions it still lists, matched by from→to pair, so their IDs and
  actions survive it; a dropped transition takes its actions with it.
- Admins configure actions at `/admin/workflows/:workflowId/actions`
  (`web/src/pages/SystemWorkflowActionsPage.tsx`). `web/src/utils/transitionActions.ts` copies the
  type/policy pairs, the placeholder and context-field lists, the template grammar and the skill
  name pattern so the form can give instant feedback; the server stays the judge. For the `run_agent`
  type the form shows an agent picker (the agents a move may run), an optional skill name and an
  optional prompt, with at least one of the two, and hides the policy, the context fields and the
  post-output toggle.
- `GET /api/v1/admin/workflows/transition-action-options` serves the rules above (action types
  with their session policies and whether each needs a prompt or an agent, placeholders, context
  fields, and the agents a move may run with their rules; `skill_required` stays for old clients and
  is always false) to admins, so a client need not copy
  them.
- The assistant builds actions through three MCP tools: `get_workflows`
  (`mcp/tool_get_workflows.go`) reads a workflow's transitions, their actions and the valid
  types, policies, fields and placeholders in one call, without approval, and prints its two agent
  settings, `agent_moves_items` and `merged_status`;
  `save_transition_actions` (`mcp/tool_save_transition_actions.go`) creates, changes and reorders
  the actions of one transition in one call, and `delete` with kind `transition_action` removes
  them; both ask, and the approval card lists every action the call changes.
  The dock sends the actions page as the `workflow_actions` page context (the preamble's
  `Page: agentic actions for workflow "<name>" (<id>)` line). The global skill
  `/agentic-workflow` (migration `000079_seed_agentic_workflow_skill`) guides the model through
  drafting, and the actions page's **Suggest a workflow**, **Draft with assistant** and **Ask
  assistant** buttons open the dock on General with a request typed in for it, unsent. Design:
  [assistant agentic workflow](superpowers/specs/2026-12-07-assistant-agentic-workflow-design.md).
  Both tools and the `TransitionActionApproval` card carry `run_agent`, `agent` and `skill_name`
  (`mcp/workflow_actions.go`); `get_workflows` lists every type's rules and the agents a move may run
  from the server. The seeded `/agentic-workflow` skill does not describe the type.

### Server activity log

A diagnostic record of what Weaver did: every API call, and every action Weaver takes on its own
(transition actions, agent session steps, assistant runs, worker task runs). It is not an audit
trail: it may lose entries under pressure, and nothing a request or task does ever waits on it.
Design: [server activity log](superpowers/specs/2026-12-13-server-activity-log-design.md).

- **The table.** `server_logs` (migration `000100_create_server_logs`) holds one `model.ServerLogEntry`
  (`api/internal/model/server_log.go`) per row, one typed column per field, `metadata jsonb` and
  `size_bytes`, the length of the entry's JSON. It has no foreign keys, so an entry outlives the user,
  key, namespace, item, session or conversation it names, and it stores their names beside their IDs.
  `id` is a UUIDv7 stamped with the entry's `time` (`model.NewServerLogID`, minted in `Pipeline.Record`): the sort order, the page cursor and the dedupe key. Because the two agree, the list turns `from` and `to` into bounds on `id` as well (a second of slack either side, `model.ServerLogIDFloor`), so a time-limited list is a range scan of the primary key, where `logged_at` has no index.
  `Normalize` caps every string (path 512, user agent 256, the rest 255) and metadata (4 KiB).
- **The entry.** `kind` is `api`, `action` or `task`; `source` is the process that captured it
  (`api` or `worker`); `name` is the chi route pattern (or `unmatched`), a dotted action name such as
  `transition.start_session` or `session.close.copying`, or a task's name; `trigger` is `request`,
  `transition`, `queued_start`, `schedule`, `event` or `startup`; `outcome` is `ok` or `error` (an API
  call is `ok` below status 400), with `error_key` the stable key of the error and never its message;
  `actor_type` is `user`, `api_key`, `system_key`, `agent_session`, `assistant`, `system` or
  `anonymous`. The rest are the caller, the namespace, the project, item and its display ID, the
  session or conversation, `request_id`, and for an API call the method, path, status, client address
  and user agent.
- **What is captured, by function.** An API call: `middleware.Logging` records it after the handler
  returns, so a stream is one entry when it ends. A NATS task delivery: `Dispatcher.record` (event
  trigger, with the attempt, and the `project_id` and `work_item_id` the payload carries at its top
  level, nothing else of it). A periodic task run: `Scheduler.execute` (schedule trigger, no namespace,
  since every task scans all namespaces; a run the shutdown cancels records nothing). An action: the
  services call `recordActivity` (`api/internal/service/server_log_recorder.go`) through an optional
  `Log ActivityRecorder` field of their `Deps`: `createTransitionActionEvent` (one entry per transition
  action outcome, carrying the request ID of the `PATCH` that ran it), the agent session steps (start,
  prompt, answer, close request, each close step, close finished or failed, gone, abandoned, ended with
  its item, and `session.document_copied` from `copyDocuments`: ok, or the error key
  `agent_document_copy_failed`), the queued start service, `TransitionOutputService.Advance`, the
  assistant run's events (started, requeued, finished, call refused), and `assistant.judge` from
  `judgeTurn` (the verdict, whether it was stored, the token counts; a failed judgement has the error
  key `judge_failed`, with metadata `kind` from `judgeErrorKind`: the provider's error kind, or
  `timeout`, `bad_answer` or `other` for a failure that isn't the provider's, and no `kind` for a
  provider error that has none). With no recorder set a
  service records nothing.
- **What is left out.** Request and response bodies, every header but `User-Agent`, query strings,
  credentials, the value of a path parameter not named in `safePathParams`
  (`api/internal/middleware/activity.go`; a value such as an invite code shows as `…`), the whole path
  of a request no route matches (a mistyped URL can hold a token, so it is stored as `/…`), prompts and
  tool input, and an error's message and its `reason_params`. A client's `X-Request-ID` header is kept for the stderr line and the response header, but an entry's
  `request_id` is stored only when it is a UUID (written in canonical form) and is empty otherwise
  (`Pipeline.Record`, for every entry). A request whose method its route does not allow (405) has no route
  pattern and is stored like an unmatched one: path `/…`, name `unmatched`. `/healthz`, `/readyz` and `/metrics` are not
  recorded, nor are the log's own read routes below status 500 (`skipActivity`), so an open Logs page
  does not fill the log with itself; a log read that answers 5xx is recorded, since it shows the log
  failing. The server's own health probes (Ollama, Graphiti) are not API calls or actions and are
  not recorded.
- **How an entry gets its namespace.** The capture site passes only the IDs it holds and
  `serverlog.Resolver` (`api/internal/serverlog/resolver.go`) looks up the rest, in the capturing
  process and off the request path, in batches with short caches. In order: the `{namespace}` or
  `{slug}` of the matched route (every route that uses `{slug}` names a namespace); else the work item's
  namespace, from the item of the agent session or assistant conversation behind the caller's key, or
  of the entry's own item; else the project's namespace; else none. A person's call to a route that
  names no namespace has none whatever IDs its path carries. A URL slug that names no namespace gives
  none, and the entry is never filed under a guess, whatever its item says. A request that was refused
  (401, 403, 404) keeps the URL's namespace, so that namespace's admins see who tried. `NamespaceSlug`
  and `NamespaceID` are set together or both empty, and a lookup that fails or times out leaves them
  empty. The resolver also fills the session or conversation behind a key (actor `agent_session` or
  `assistant`), the item's display ID and the user's email.
- **The pipeline.** `Pipeline.Record` is a send on a buffered channel, or a counted drop when it is
  full; one goroutine batches, runs the resolver and hands the batch to a `LogSink`
  (`api/internal/serverlog/sink.go`) with three attempts. The sink is chosen at start by whether a NATS
  connection exists, not by whether NATS answers at that moment. With one, `NATSSink` publishes each
  entry to the JetStream stream `WEAVER_LOGS` (subject `weaverlog.entries`, outside `weaver.>` because
  the `WEAVER` stream owns that prefix; file storage, work-queue retention, capped by
  `SERVER_LOG_QUEUE_MAX_MB` and 24 hours, oldest discarded), where the entries wait for the worker.
  At the size cap the oldest waiting entries are discarded and nothing counts them. While the NATS
  connection is down `NATSSink.Write` fails at once and publishes nothing, so the log never fills the
  connection's reconnect buffer, which the event publisher shares; the pipeline retries the batch and
  counts it as `publish_failed` when it gives up, and entries flow again when the connection returns.
  Only when `NATS_URL` is empty, or connecting or opening JetStream failed at start, does the API
  server write straight to Postgres through `ServerLogRepository.Write`. Both `main`s flush the
  pipeline at shutdown, before the NATS connection and the database close.
- **The worker's consumer.** `serverlog.Consumer` (`api/internal/serverlog/nats.go`) runs in the
  worker as its own goroutine in `api/cmd/worker/main.go`, never as a `workers.Task`. It trusts what
  is on the log subject, including each entry's `namespace_id`, so the NATS server must stay
  internal, as it already must for events. How it writes and acknowledges a batch, and how it tells
  a poison entry from an outage, is in the doc comments of `Consumer` and `Consumer.process` (the
  durable consumer `server-logs`, `ConsumerName`).
- **Drops.** Three reasons, the fixed values of `serverlog.DropBufferFull`, `DropPublishFailed` and
  `DropWriteFailed`: the buffer was full; the NATS publish failed after its attempts, or
  `NATSSink.Write` could not encode an entry and skipped it (counted once, when the write that skipped
  it succeeds); the Postgres write failed (or the consumer terminated a poison entry). The API server
  counts them in the Prometheus counter `weaver_server_log_dropped_total{reason}`
  (`api/internal/metrics/metrics.go`). The worker serves no `/metrics`: each minute that counted drops,
  `serverlog.DropReporter` logs one stderr warning and records a `task` entry named
  `serverlog.dropped` carrying the counts. At shutdown, after the final flush and the consumer's stop,
  it logs one last warning for what those dropped (`DropReporter.FinalReport`) and records no entry,
  since the pipeline has shut.
- **Retention.** The system setting `server_log_retention` (`max_age_days` 1 to 3650, `max_size_mb`
  16 to 1,048,576), read and written through `GET`, `PUT` and `DELETE`
  `/api/v1/admin/settings/server_log_retention`, overrides the environment's defaults,
  `SERVER_LOG_MAX_AGE_DAYS=30` and `SERVER_LOG_MAX_SIZE_MB=1024` (`api/internal/config/server_log.go`);
  a saved value that does not validate reads as the defaults. `ServerLogTrimmer`
  (`api/internal/service/server_log_retention.go`) reads the setting on every run, deletes entries older
  than the age in batches of 5000, then, while `SUM(size_bytes)` is over the limit, deletes the oldest;
  a size batch frees only the excess. A run stops at its 20 s budget and the next carries on. The
  worker runs it as the periodic task `serverlog.retention` every five minutes. Only an API server that
  writes to Postgres itself trims on its own, once at start and then on a five-minute ticker
  (`runServerLogTrim`), recording each run as a `task` entry.
- **The read API.** `ServerLogService` (`api/internal/service/server_log.go`) owns who may read what.
  `GET /api/v1/admin/logs`, `/admin/logs/{logId}` and `/admin/logs/stats` are for system admins.
  `GET /api/v1/namespaces/{slug}/logs` and `/logs/{logId}` are for that namespace's owners and admins
  and system admins: a member without the role gets 403, and an entry of another namespace, or with
  none, is 404. A malformed `{logId}` is 400 only for a caller who passes the access check; anyone
  else gets the 403 or 404 a well-formed ID would. List parameters (`api/internal/handler/server_log.go`): `from` and `to` (RFC 3339),
  `kind`, `actor_type` and `status_class` (comma-separated), `user`, `key_id`, `session_id`, `method`,
  `q` (in `name` or `path`), `request_id`, `item` (a display ID), `outcome`, `cursor` and `limit`
  (default 50, at most 200); an unknown value is 400. The system list also takes `namespace`, a slug or
  `none` for entries without one. Project keys are unique only within a namespace, so on the system
  list `item=KEY-N` matches that display ID in every namespace; with `namespace` it matches that
  namespace's item alone, since the two filters combine. The response is `{data, meta: {has_more, cursor}}`, newest first,
  and only the detail endpoint carries `metadata`. Stats is a full-table aggregate (`total_bytes`,
  `entries`, `oldest_at`, and `pending`, the entries waiting in the stream, absent without NATS).
- **The pages.** System Settings → Logs at `/admin/logs` (`web/src/pages/SystemLogsPage.tsx`) is the
  retention card (`web/src/components/logs/LogRetentionCard.tsx`) over the table; the Logs tab of
  `web/src/pages/NamespaceSettingsPage.tsx`, for those who can manage the namespace, is the table
  alone. Both draw `ServerLogsView` (`web/src/components/logs/ServerLogsView.tsx`): filters kept in the
  URL (`web/src/utils/serverLogs.ts`), load more, a detail panel and an auto-refresh toggle that
  refetches the newest page every five seconds. The stats are read when the retention card loads
  and after a save or reset, never on a timer or on window focus.
- **Known limits.** A key refused for its scope or method is recorded as an anonymous caller. The
  slug `none` is reserved (`reservedSlugs`), since it is the system endpoint's marker for entries
  without a namespace; a namespace created before the slug was reserved keeps it, cannot be picked on
  that `namespace` filter, and is reachable through its own namespace endpoint.

### Labels

Labels are records with a name, a colour (`#rrggbb`) and an optional description, owned at one of four
scopes: global, a namespace, a project or a source repository. Design:
[labels](superpowers/specs/2026-12-09-labels-design.md).

- **Two tables.** `labels` has one owner foreign key set per scope (a check enforces it, and the owner's delete cascades), and
  `work_item_labels` joins items to labels. Migration `000087_labels` turned each old free-text label into a
  project label and dropped `work_items.labels`.
- **Reach.** A label reaches an item when it is global, or of the item's project's namespace, or of the item's project,
  or of a repository both linked to the item and assigned to the item's project. An item can be given only labels that
  reach it, but a label already on it can always be removed or kept. Labels of a soft-deleted project or repository
  are left out of every read.
- **The duplicate rule.** A name (compared without case) may not be taken twice where the two labels would reach the
  same item; two repositories may share one. The rule is the pure Go function `LabelClashes`
  (`api/internal/service/label_rule.go`); the peers come from a query in the same transaction as the write, and
  per-owner unique indexes back it up. The lock is `pg_advisory_xact_lock(606000001)` (`labelRuleLockSQL`,
  `api/internal/repository/label_sql.go`), taken by label create and rename, `AssignRepo` and `MoveProject`; a project
  label's create reads its project's namespace again under it, and `AssignRepo` re-checks there that the repository is
  live and in the project's namespace.
- **When reach changes.** `LabelRepository` (`api/internal/repository/label_reach.go`) owns the writes that change it,
  each in one transaction: `AssignRepo` refuses a repository whose label names clash with the project's, `UnassignRepo` and
  `UnlinkRepo` strip the repository's labels from the items that lose reach, `DeleteRepo` deletes a repository's labels,
  and `MoveProject` checks the target namespace's names, converts old-namespace labels the items carry into project
  labels and strips repository labels. Adding labels to an item (`ChangeItemLabels`) takes share locks on the rows
  that make them reach it (project, repository links, assignments, the labels) and adds only those that still reach, so
  a concurrent strip either is seen or strips the new rows after it. Stripping writes one `unlabeled` event per
  stripped label per item; deleting writes none. Splitting an
  item gives each part the original's labels except repository labels of repositories that part is not linked to.
  Guide: [`docs/claude/label-reach-and-the-duplicate-rule.md`](claude/label-reach-and-the-duplicate-rule.md).
- **On item reads.** Labels ride on every item read through `itemLabelsJSON` (`api/internal/repository/label_sql.go`)
  in `workItemSelectColumns` (`api/internal/repository/workitem.go`): `labels` stays a list of names (a repository label as
  `<repository>/<name>`) and `label_details` carries id, name, colour, description, scope and repository. The fragment hides
  the labels of a soft-deleted repository. In a request, `labels` replaces the set and each entry is a label id or a name,
  resolved among the labels that reach the item (`api/internal/service/label_resolve.go`); a name that is not a label is
  rejected. `POST …/items/{n}/labels` adds and removes without a read-modify-write.
- **Events.** Each label added to or removed from an item writes a `labeled` or `unlabeled` event with the label's
  snapshot in `metadata`; `labels_updated` is no longer written, and old ones still render.
- **Filters.** `labels_all`, `labels_any` and `labels_none` take comma-separated ids or names and combine with AND.
  `?label=` is a deprecated alias of `labels_all`; sending both is a 400. Saved searches keep the three lists as ids.
- **Managing.** Routes by scope (`labels.ScopeRoutes` in `api/cmd/server/router.go`) plus `/labels/{id}`; owners and
  admins of a level manage its labels, any member who can edit an item applies them. `/labels` is a reserved
  top-level segment, so a namespace whose slug is `labels` is shadowed.
- **MCP.** No tool of its own: `update_items` changes labels, `add_labels` and `remove_labels` through
  `POST …/items/{n}/labels` (one request per item) and `labels` as a PATCH of the whole set; `create_items` sets them;
  `find_items`' `label` (items carrying all of them) is sent as `labels_all`; and `get_projects` with `include: ["labels"]`
  lists the labels that reach a project, with scope and description.
- **Web.** `web/src/components/labels/`: `LabelChip` draws every label, `LabelListbox` is the keyboard-driven list under
  the picker, the filter and the bulk control, and `LabelManager` is the settings view at the three levels.
- **Tests.** The lock, the strips and the migration run SQL, so they are `TestDB_*` tests, which `make test-api` skips
  without a database; `make test-db` runs them against a throwaway Postgres container (`scripts/db-test.sh`), and CI does not.

### Agent users

Every session agent has a user of its own, and a chat agent has none. Design:
`docs/superpowers/specs/2026-12-22-agent-users-identity-and-walls-design.md`; guide:
[`docs/claude/agent-users.md`](claude/agent-users.md).

- **The kind.** `users.kind` is `person` or `agent`, and is the only thing that tells them apart. It
  rides on `model.User` and, from a user API key, on `model.AuthInfo`; a response that names a user
  carries `kind` and, for an agent, `agent_icon`. Loom Agent's user is a `person`.
- **The user and its agent.** `users.agent_id` names the session agent, one user for each, and the
  database holds that an agent user has one and a person has none (migration `000129_agent_users`).
  `AssistantAgentRepository` creates, renames and deactivates the user in the agent's own
  transaction, and `EnsureAgentUsers` fills in at each API start for agents a migration seeded.
- **What an agent user is.** A project member and no more: it has no password, is never signed a
  token or mailed, and can't be put on a team, on call, on an escalation level, on an item's
  watchers or, yet, assigned. No key can be made for one yet.
- **The route gate.** `middleware.Auth` takes a gate and asks it about each request made with an
  agent user's API key. `newRouter` (`api/cmd/server/router.go`) builds it from the two lists in
  `api/cmd/server/agent_routes.go`; a closed or unlisted route answers 403 `agent_route_closed`.
- **The walls.** A project has four switches, merge, push, done and delete, all on by default
  (`agent_wall_*` columns, `agent_walls` in the project's JSON, set by its `PATCH`). While one is
  on, its act is refused to an agent user in the service (`requirePerson`,
  `api/internal/service/agent_walls.go`). A workflow whose `agent_moves_items` is off refuses an
  agent user's status change. Both refuse when Weaver can't tell whether they apply.

### Identity and data patterns

- URL identifiers are project keys, not UUIDs: `/projects/:projectKey/items/:itemNumber`.
- Work item numbers are per-project sequential integers, incremented atomically during insert.
- IDs are UUIDv7 for time-ordered entities (work items, events) and UUIDv4 elsewhere.
- Auth is JWT plus API keys (`wvk_<hex>`). Passwords are bcrypt-hashed, API keys SHA-256 hashed.
- Pagination is cursor-based (the last item's ID), not page numbers.
- Deletes are soft: queries filter `WHERE deleted_at IS NULL`.
- Workflow status categories (`todo`, `in_progress`, `done`, `cancelled`) drive `resolved_at`
  and board columns.

## React frontend (`web/src/`)

```
api/          — Axios client functions (one file per domain)
components/ui/— Reusable primitives (Button, Input, Modal, Badge, DataTable, etc.)
components/workitems/ — Domain components (WorkItemBoard, useWorkItemColumns, CommentList, WorkItemForm, etc.)
contexts/     — Auth, Theme, Language, Notification contexts
hooks/        — TanStack Query hooks (useWorkItems, useProjects, useWorkflows, etc.)
i18n/         — en.json (all UI strings) and one file per other locale, init config
pages/        — Page components
utils/        — Pure helpers (navigation catalog, sidebar builders, palette matching, key sequences)
```

Path alias: `@/` → `src/`. Vite proxies `/api` to `:8080` in dev.

## MCP server (`mcp/`) and bundle (`mcpb/`)

`mcp/` is the separate module `github.com/aidan-bailey/weaver/mcp`: a stdio MCP server that
calls a running Weaver instance over HTTP, configured by `WEAVER_URL` and `WEAVER_API_KEY`.
`mcpb/` packages it as a Claude Desktop extension (`make build-mcpb`). Design:
[MCP tool set redesign](superpowers/specs/2026-12-09-mcp-tool-set-redesign-design.md).

- **One list of tools.** `mcp/toolset.json` names each tool, its kind (`read`, `write`,
  `delete`, `local`) and the sets it belongs to; `newServer` (`mcp/main.go`) registers the set
  `WEAVER_TOOLSET` names and annotates each tool from its kind (`mcp/toolset.go`). An unknown set
  stops the server at start.

  | Set | Who starts it | Tools |
  |---|---|---|
  | `full` (default) | Claude Code sessions, the Desktop bundle | all |
  | `assistant` | the assistant runner (`MCPConfigJSON`, `api/internal/assistant/runner/args.go`) | no `login`, `logout`, `upload_attachment`, `download_attachment`; `find_items` gains `query` |
  | `reader` | the assistant runner, for a read-only agent | the read tools of `assistant`: `get_items`, `find_items` (with `query`), `get_projects`, `read_code`, `search_code`, `get_symbols`, `find_symbols`, `find_references`, `search_graph`, `find_graph_paths`, `get_graph`, `find_memories`, `get_workflows`, `find_users`, `find_ci_runs` |
  | `author` | the assistant runner, for agents that write documents (the Designer, the Planner) | the reader's tools, `add_comments`, and the inline attachment tools: `add_attachments` (the content in the call, at most 1 MiB a file) and `read_attachments` (paged text with line numbers) |
  | `agent` | loom agent sessions (`AgentSessionService.Start`, `api/internal/service/agent_session.go`) | no `delete`, `update_project`, `save_transition_actions`, `save_labels`, `save_workflow`, `get_workflows`, `login`, `logout` |

- **The code graph tools** (`search_graph`, `find_graph_paths`, `get_graph`; kind `read`, in every
  set) call the routes under "Code graphs", one request per question, pair, group or repository,
  one after another, since the API loads one graph and works out few answers at a time. A call that
  no graph answered, because no name was found or one fits too much, sends one more, for `/graph`,
  so that it too opens with the commit (`graphFailedOpening`, `mcp/code_graph.go`).
  `search_graph` takes plain questions about one repository and `find_graph_paths` pairs of names
  in one; `get_graph` outlines repositories, or with `groups` lists the members of one repository's
  groups, and `offset` pages either list. A result opens with the graph's commit, says when the
  default branch has moved on and why, and counts the source files the graph is missing
  (`graphHeader`, `mcp/code_graph.go`). Text from a graph is printed on the line it belongs to
  (`oneLineWhole`).
- **The definitions are capped.** `TestToolDefinitions_FitTheSizeTarget` (`mcp/server_test.go`)
  holds each set's tool definitions within `maxDefinitionBytes`.
- **Read tools** start `get_`, `find_`, `read_` or `search_`, and no other tool does. The
  assistant's permission list, the prompts that name tools and the web app's refresh rule
  (`web/src/utils/assistantRefresh.ts`) are tested against the file, since nothing compiles
  across the modules.
- **References are names.** A tool takes `KEY-N` or `namespace/KEY-N`, a user's email or name, a
  milestone's, queue's or repository's name, and resolves them (`mcp/refs.go`) against lists it
  caches for 60 seconds (`lookup`). A bare key resolves when one visible namespace has it;
  `WEAVER_NAMESPACE` breaks a tie; otherwise the tool fails with the qualified candidates. The
  server holds no other state between calls.
- **Tools take lists.** One call reads or changes up to 200 things (`maxTargets`,
  `mcp/batch.go`); reads fan out to the API eight at a time, and a write reports one line per
  target and goes on after a failure (`report`).
- **Results stay under 40,000 characters** (`maxResultChars`, `mcp/budget.go`) and end with
  what was left out and the call that returns it: Claude Code saves a longer result to a file,
  which the assistant has no tool to read.
- **Every destructive call is `delete`**, one kind of target per call. Its kinds include
  `workflow` (a system workflow, by name or ID; the API refuses a default workflow, one a project
  uses and a project workflow), whose card adds that it deletes the workflow's statuses,
  transitions and every action on them.
- **`save_workflow`** (`mcp/tool_save_workflow.go`, with the edit body and its change summary in
  `mcp/tool_save_workflow_edit.go`; kind `write`, sets `full` and `assistant`)
  creates or edits one system workflow per call (`workflow` omitted creates). An edit lists only
  what changes (statuses and transitions to add, change or remove), and the tool reads the
  workflow, applies the list and sends the full lists to `PATCH /api/v1/admin/workflows/{id}`.
  It also sets the workflow's two agent settings, `agent_moves_items` and `merged_status` (empty
  clears it), and refuses before any request an edit that leaves `merged_status` naming a status
  the final list lacks.
  Every removed transition that has actions must be named in `drops_actions_on`; after approval the
  tool checks that list against Weaver and saves nothing when it differs. The assistant's card
  (`web/src/components/assistant/WorkflowApproval.tsx`) draws from the input alone, and the runner
  asks again after "Approve for this chat" for a call that drops actions. Design:
  [the assistant edits workflows](superpowers/specs/2026-12-14-assistant-workflow-editing-design.md).
- **Labels** are created and edited by `save_labels` (`mcp/tool_save_labels.go`) and deleted by
  `delete` with kind `label`, at the global, namespace, project and repository scopes. An entry
  names its scope with at most one of `namespace`, `project` or `repository` (none is global)
  and the label by name or ID; `mcp/labels.go` resolves both, matching only the labels the
  scope owns, since a scope's list also holds the labels it inherits. The API decides who may
  (`LabelService.check`); the tools only say who may when it answers 403.
- **`show_screen`** (`mcp/tool_show_screen.go`, kind `write`, set `author` only, marked `no_ask` in
  `mcp/toolset.json`) shows one HTML page beside the agent's chat. It takes one screen per call, the one
  deliberate exception to "Tools take lists", and posts it to `POST /assistant/screens` with the chat's key.
  It stores a screen and changes no Weaver data, so the runner runs it without asking
  (`ToolSet.ExtraNoAsk`, `api/internal/assistant/toolsets.go`) and the page draws no approval card for it
  (`NO_ASK_WRITE_TOOLS`, `web/src/utils/assistantRefresh.ts`). The full set does not have it.
- **`open_pull_request`** (`mcp/tool_open_pull_request.go`, kind `write`, `agent` set only) opens a
  pull request for the calling session's own branch with `POST /user/agent-pull-request`, and returns
  the one already open unchanged. It takes a title and a description and no target (the API reads the
  session from the key), the second deliberate exception to "Tools take lists". Its result names the
  commit the pull request shows, and, from the agent's work tree (`worktreeState`), says when the
  local HEAD is ahead of it and how many tracked files are uncommitted; untracked files are not.
  It also prints `On GitHub: <url>` from the answer's `github_url`, or says Weaver sends the branch to
  GitHub and opens the pull request there, so the agent never uses `gh` (the agent prompt says the
  same: never run `gh pr create`).
- **`find_ci_runs`** (`mcp/tool_find_ci_runs.go`, kind `read`, in the `full`, `assistant`, `agent`,
  `reader` and `author` sets) reads the copy of GitHub Actions runs (see "GitHub CI"), narrowed by
  `project` (or `namespace`) and `repository`, `branch` and `state`. Without `runs` it prints each
  repository's default-branch gate, then recent runs, one line each, from `GET /ci-runs/summary`
  and `GET /ci-runs`, and says first when an administrator has switched CI sync off. With `runs`
  (at most 5 run IDs from the list, which take no `branch`, `state` or `cursor`) it prints those
  runs' jobs, steps and the end of each failed job's log, from `GET /ci-runs?run_id=` and then `GET
  /ci-runs/{repoId}/{runId}` for each.
  Everything GitHub wrote reaches the agent next to its instructions, so a line prints it through
  `ciText` (one line, no control characters, cut to a length) and a log excerpt sits in a fence no
  backtick run inside it can close.
- **`write_env_file`** (kind `local`, `agent` set only) rewrites the session's `.env` block, and
  the server also writes it before serving when `WEAVER_ENV_FILE` is set (see "Agent environment
  variables" under Loom agent sessions).

## Services and ports

| Service    | Dev Port | Prod Port |
|------------|----------|-----------|
| Web (Vite) | 5173     | 3000 (nginx) |
| API        | 8080 (local only) | internal (via nginx `/api` proxy) |
| PostgreSQL | 5432     | -         |
| Silo object storage (compose service `minio`) | 9000/9001 | - |
| NATS       | 4222 (monitor 8222) | - |
| Mailpit (dev only; all dev email lands here) | 8025 UI / 1025 SMTP | - |
| Ollama (`semantic-search` and `graphiti` profiles) | 11434 | - |
| Graphiti service (`graphiti` profile) | 8000 (published by `docker-compose.override.yml`, for an API on the host) | internal only |
| FalkorDB (`graphiti` profile) | internal only | internal only |
| Serena supervisor (`serena` profile) | internal only (`:9140` on the `serena` network) | internal only |

The API is not exposed directly in Docker: all API traffic goes through the nginx
container's `/api` reverse proxy. Port 8080 is used only when running the API locally with
`make dev-api`.

`make dev` runs the API (`air`, `api/.air.toml`), Vite and the worker (`air -c .air-worker.toml`)
in one terminal, after `dev-services` starts Postgres, Silo, NATS, Mailpit and Ollama.
`make dev-stop` also stops the `semantic-search` profile.

Health: `GET /healthz` (liveness), `GET /readyz` (readiness + DB ping).

## Object storage is Silo, under MinIO names

The image is Silo (`pgsty/silo`, a MinIO fork), but the compose services are still `minio` /
`minio-init`, the env vars `MINIO_*`, and the Go constructor `storage.NewMinIOStorage`.
Existing installs' volumes and `.env` files depend on those names. `pgsty/silo` and
`pgsty/mc` are pinned by tag and digest in both `docker-compose.yml` and
`docker-compose.e2e.yml`. Operator runbook: `docs/minio-to-silo-migration.md`.

## Toolchain

`mise.toml` pins Go, Node, npm and `air`; `mise.lock` holds a checksum per tool per platform.
The Makefile puts the pinned tools on `PATH` for every target, and `make check-toolchain`
(`scripts/check-toolchain.sh`) fails when a `*/go.mod`, a `docker/Dockerfile.*`, the CI workflow or
`mise.lock` disagrees with the pin. Details: [`README_DEV.md`](../README_DEV.md#toolchain-pins).

## E2E stack

`make test-e2e` runs the whole stack in Docker (Postgres, Silo, NATS, Mailpit, API, worker,
web, Playwright, a GitHub API stub, `test/e2e/stubs/github/server.mjs` (apps, repositories, a git fixture and issue fixtures), and a loom stub, `test/e2e/stubs/loom/server.mjs`, whose `/__stub/sessions` shows what Weaver sent it), with the frontend served by the API. Playwright's projects run in order:
`setup` (`test/e2e/tests/auth.setup.ts`) → `admin` (`test/e2e/tests/admin/`) →
`admin-assistant` (`test/e2e/tests/admin/assistant-agentic-workflow.spec.ts`, kept out of `admin` because it and `test/e2e/tests/admin/assistant.spec.ts` both switch the global `assistant_enabled` setting) →
`admin-assistant-runs` (`test/e2e/tests/admin/assistant-runs.spec.ts`, which switches it too) →
`admin-assistant-waiting` (`test/e2e/tests/admin/assistant-waiting.spec.ts`, which switches it too and points the model provider at a model stub, `test/e2e/stubs/model/server.mjs`, whose `/__stub/calls` shows what the judge asked) →
`admin-item-checks` (`test/e2e/tests/admin/item-checks.spec.ts`, which turns semantic search on) →
`admin-item-findings` (`test/e2e/tests/admin/item-findings.spec.ts`, which switches the same settings) →
`admin-assistant-agents-dock` (`test/e2e/tests/admin/assistant-agents-dock.spec.ts`, whose tests make a second assistant agent, which changes every admin's dock while it exists) →
`admin-assistant-agent-runs` (`test/e2e/tests/admin/assistant-agent-runs.spec.ts`, whose agent a transition action names and whose runs the stub's `stub-run-prompt` script plays) →
`admin-assistant-agents` (`test/e2e/tests/admin/assistant-agents.spec.ts`, which edits the global agents and the built-in Assistant's instructions, after the dock and agent-run specs, which make agents of their own) →
`chromium-setup` (`test/e2e/tests/chromium.setup.ts`) → `chromium` and `namespace` →
`namespace-toggle` → `cleanup` (`test/e2e/tests/cleanup.teardown.ts`), as
`test/e2e/playwright.config.ts` declares. Fixtures (`test/e2e/lib/fixtures.ts`) give each test
an isolated `testUser` and `testProject`; `test/e2e/lib/api.ts` holds typed helpers for setting
up data through the API.
