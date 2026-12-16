---
status: approved
item: ADEVT-1464
---

# GitHub CI: a copy of GitHub Actions runs, a CI page and an MCP tool

## Intent

The owner reads GitHub Actions for one reason: recent runs gate deployment. When a run is broken
they start a loom session to fix it, and the agent reads the failure. Today both the owner and the
agent leave Weaver for GitHub to do that.

Weaver gets a **CI page** below Pull requests in the sidebar. It shows the GitHub Actions runs of
the GitHub repositories in the current scope: a project's repositories inside a project, and every
visible project's repositories under Project = All (a namespace, or Global). It leads with the
gate: the state of each repository's default branch. A run's own page shows its jobs, its steps and
the end of a failed job's log. An MCP tool gives the assistant and loom agent sessions the same
read. Everything is read-only: Weaver sends GitHub only `GET`.

## Goals

- The CI page answers "is the default branch green?" for every repository in scope at a glance,
  and names the failed job when it is not.
- Recent runs of every branch are listed, newest first, across the repositories in scope, and
  update without a reload while a run is queued or running.
- A run's page shows its jobs and steps, marks the failed ones, and shows the end of each failed
  job's log.
- An agent can read the same through one MCP tool, enough to start fixing a broken run without
  opening GitHub.
- The page and the tool still answer, from the copy, when GitHub is slow, down or rate-limiting.

## Non-goals

- Re-running or cancelling a run, or any other write to GitHub.
- Starting a session or creating an item from a failed run; alerts, notifications or emails when
  CI breaks; a CI badge on pull requests, items, sessions or the repository page.
- Whole logs, artifacts, annotations, deployments and environments; a run's earlier attempts.
- Webhooks.
- CI systems other than GitHub Actions; checks that other apps report on a commit.
- Runs of repositories that no project uses: the copy follows the same "wanted" test as mirrors
  and issues.
- Search over runs; a filter by GitHub workflow or by event.

## Anti-goals

These would make the work a failure even if every route answers:

- **A gate that lies.** A run shown as running long after it ended, or a default branch shown
  green from a stale copy with nothing saying the copy is stale. The page always shows when each
  repository was last synced and why a sync failed.
- **A drained quota.** CI sync shares each credential's GitHub quota with metadata sync, issue sync
  and everything else that credential does. It must hold the same reserves issue sync holds.
- **The GitHub token sent to another host.** A log download is a redirect to a storage host; the
  credential must never follow it.
- **Log text that runs.** Run titles, branch names, job and step names and log lines are text a
  stranger's commit can choose. They are drawn as plain text, never as Markdown or HTML.
- **Runs visible to customers**, or to anyone without a non-customer role in a project that uses
  the repository.
- **A broken issue sync.** Sharing its client and its anonymous reserve must leave its behaviour
  and its tests as they are.

## Decisions

Settled with the owner on 2026-12-16 unless marked *(builder's call)*, which marks a call the
designing session made.

1. **Own page, below Pull requests**, labelled "CI", read-only.
2. **Scope.** The page exists at all three levels: `/<ns>/projects/<KEY>/ci`, `/<ns>/ci` and
   `/d/ci`. Issues and Pull requests are project-only; CI is not.
3. **The page leads with the gate**: per repository, the latest run of each GitHub workflow on the
   default branch, a broken one naming its failed jobs. Below it, recent runs of every branch.
4. **A run's page** shows jobs, steps, the failed step and the end of the failed job's log, with a
   link to the run on GitHub.
5. **One read MCP tool**, for the assistant and for loom agent sessions.
6. **A copy kept by the worker** (approach 1 below).
7. *(Builder's call.)* **Who may read.** A caller sees a repository's runs when a project in their
   scope uses it: `ProjectService.ResolveScope`, the rule of the other cross-namespace lists (an
   administrator sees every project unless they hide non-member projects; anyone else their
   non-customer memberships). Membership of a namespace alone shows nothing, unlike the catalog
   list. It differs from the issues rule in one case: an administrator who hides non-member
   projects sees no CI for a project they are not a member of, at any level, though the project's
   Issues page still answers them.
8. *(Builder's call.)* **One set of routes for all three levels**, top-level under
   `/api/v1/ci-runs`, narrowed by `namespace=` and `project=` as `/api/v1/items` is. The project
   page sends `project=<ns>/<KEY>`. No project routes are added.
9. *(Builder's call.)* **Naming.** Weaver's "workflow" is an item's status workflow. The feature is
   "CI" and its unit a "CI run" in code, routes, tables, strings and docs (`ci-runs`,
   `github_ci_runs`, `GitHubCIRun`). GitHub's workflow name is shown as the run's name ("CI #812").
   Where a label is unavoidable it reads "GitHub workflow".
10. *(Builder's call.)* **The worker fetches failed logs**, when a sync first sees a job failed, and
    stores an excerpt. The API never calls GitHub for this feature. (The approach as first
    described to the owner had the API fetch the log when a run is opened; this keeps every GitHub
    call and reserve in one place and lets the page and tool answer when GitHub does not.)
11. *(Builder's call.)* **The excerpt** is the failed steps' lines, at most 400 lines and 64 KiB,
    stored once per job (How it works).
12. *(Builder's call.)* **Freshness.** A repository with a credential and an unfinished run is
    synced every 15 s, otherwise every 60 s; one without a credential every 30 min. A "Sync now"
    button asks for a sync at once, as the issues page does.
13. *(Builder's call.)* **Retention.** Runs GitHub last updated more than 90 days ago are deleted
    from the copy.
14. **The sync's switch and its three intervals are set in Admin → Integrations**, in a "GitHub
    CI" card beside the "GitHub issues" card, and apply without a restart. *(Builder's call:)* the
    environment variables (`CI_SYNC_*`) are the defaults until an administrator saves a value, as
    `ISSUE_SYNC_*` are for issue sync, so an existing install needs no change; how often the worker
    looks, the timeout and the concurrency stay environment variables, since they belong to a
    worker process.
15. *(Builder's call.)* **A run is addressed by its GitHub run ID**, which is unique on GitHub:
    `/ci/<repoId>/<runId>`. A run number repeats across a repository's workflows, so it is shown
    and never used as an address.
16. *(Builder's call.)* **Whose jobs are copied.** Every run the copy saw unfinished, and every
    failed run. A run that was already finished and not failed when first copied (the backlog of a
    first sync) has no jobs in the copy; its page says so and links to GitHub. This bounds a first
    sync to a few requests per repository.
17. *(Builder's call.)* **The gate lists only GitHub workflows that still exist and are active**, so
    a removed or disabled workflow's last failure does not hold the gate red.
18. *(Found by the final review.)* **The gate leaves out runs that came from a fork.** A pull
    request from a fork whose branch is named like the default branch reports that name as its
    `head_branch`, so without this a stranger's pull request could turn the gate red, or green
    over a red default branch. A run is from a fork when GitHub's `head_repository` is another
    repository than `repository` (stored as `from_fork`); such runs stay in the runs list.

## Approaches

Considered on 2026-12-16; the owner picked 1.

1. **A copy kept by the worker (picked).** A worker task, modelled on issue sync, polls each wanted
   repository's runs, jobs and failed logs into tables; the page and the tool read the copy. Fast,
   sorted and filtered across repositories in SQL, and readable when GitHub is not. The biggest
   build (a migration, a worker task, sync state on the page), and progress is up to 15 s behind.
2. **Read through, nothing stored.** The API asks GitHub when the page or tool asks, behind a
   shared cache of about 10 s. Roughly half the backend work and the freshest view, but every page
   load waits on GitHub, the gate shows nothing when GitHub fails or the quota runs out, and a
   repository without a credential would spend the 60 requests an hour it shares with metadata and
   issue sync within minutes.
3. **Webhooks.** Instant, but Weaver has no webhook receiver, the instance would need a public
   endpoint and a secret, each App would need events subscribed, and missed deliveries still need
   a poll to repair. It could be added on top of 1 later.

## How it works

### What is synced

A repository is synced when it is **wanted** (`mirrorWantedSQL`: not deleted, used by a live
project of its namespace) and its provider is `github`, the same test issue sync uses. The copy
belongs to the catalog repository: unassigning it from one project keeps the copy while another
project uses it.

The credential is the one `workers.RepoCredentials.Resolve` returns: the repository's own token,
else an installation token of an active GitHub App installation granted to its namespace, else
none.

### One sync of one repository

In order, each step spending from one request budget (30 with a credential, 5 without):

1. **List.** `GET /repos/{o}/{r}/actions/runs?per_page=100` with the saved ETag. A 304 means the
   newest 100 runs are unchanged, and steps 2 and 3 are skipped unless the seed is owed. Otherwise
   every listed run is upserted by run ID, and `list_floor_at` is set to the creation time of the
   oldest run listed (null when fewer than 100 came back: the page covers every run).
2. **GitHub workflows.** When step 1 was not a 304 and the workflows were never read or were
   last read more than 10 minutes ago (`workflows_read_at`): `GET …/actions/workflows?per_page=100`,
   and the IDs of those whose `state` is `active` are stored (`active_workflow_ids`). Until it has
   been read once the gate lists every workflow. (The run list changes every active interval
   while a run is in flight; reading the workflows each time would cost a charged request per
   poll for a list that changes when someone edits a workflow file.)
3. **Seed.** When the repository's default branch is known and differs from `seeded_branch`: read
   `…/actions/runs?branch=<default branch>&per_page=100`, upsert, and store the branch in
   `seeded_branch`. So the gate knows a workflow that last ran on the default branch before the
   newest 100 runs, and a renamed default branch is seeded again.
4. **Unfinished runs below the floor.** A stored run that is not `completed` and was created
   before `list_floor_at` is no longer covered by step 1. Up to 5 of them per sync, the least
   recently read first (`checked_at`) and none read in the last 10 minutes, are read alone
   (`GET …/actions/runs/{id}`), so none stays "running" for good and a run stuck for days does
   not cost a request on every sync. A 404 deletes the stored run and its jobs.
5. **Jobs.** `GET …/actions/runs/{id}/jobs?per_page=100&filter=latest`, with the run's saved jobs
   ETag, for runs that are `jobs_wanted` and not `jobs_final`: first up to 15 unfinished runs, the
   least recently read first, so a long queue is read in turns; then finished ones, failed first,
   newest first. Reading unfinished runs is polling, not backlog: it never ends while they run, so
   it is capped and never counts against `caught_up`.
   - `jobs_wanted` is set when a run is stored unfinished, and when a run is stored or becomes
     failed (decision 16). It is never cleared.
   - A read replaces the run's jobs: jobs GitHub no longer lists are deleted, the rest upserted by
     job ID, and a job that stays keeps its stored log. A whole read of a finished run sets
     `jobs_final`, also when it lists no job.
   - More than 100 jobs are read page by page. A read the budget cuts short deletes nothing and
     leaves `jobs_final` unset. A run with more pages than a whole budget less two can read is
     marked `jobs_final` with the pages it got, and a warning is logged, so it cannot take every
     sync.
   - A 404 deletes the stored run and its jobs.
6. **Failed logs.** For up to 3 jobs per sync whose `log_state` is `pending`: download the log and
   store the excerpt (below). Only with a credential. Without one, pending jobs are set to
   `needs_credential`; a sync that has a credential first sets `needs_credential` jobs back to
   `pending`.
7. **Record.**
   - `active` is true when the repository has an unfinished run that GitHub created or updated in
     the last 60 minutes. A run that waits for days (an approval, a stuck runner) is still read,
     at the idle interval.
   - `caught_up` is false only when a `jobs_wanted` finished run is not `jobs_final`, or a job's
     log is `pending`: work that ends. Every other log state is final and never counts, and
     neither does an unfinished run, however many there are. A sync the credential reserve stopped
     with such work left records `repo_rate_limited`, so it waits out its interval.
   - `changed_at` moves when the sync wrote any run, job or log change.

A re-run on GitHub keeps the run's ID and raises `run_attempt`: the row is updated in place, its
jobs are replaced by the new attempt's (they have new job IDs), and their logs are fetched anew.

**When a repository is due** (one claim query, the shape of `issueClaimDueQuery`), given its sync
row:

- it has never been tried, or a sync was requested since its last attempt; or
- its last sync had a credential (`anonymous` is false) and did not fail, and it has not caught
  up; or
- its last sync had a credential, it is `active`, and its last attempt is older than the active
  interval; or
- its last attempt is older than the interval (the anonymous interval when `anonymous` is true).

So a failed sync waits out its interval, and a repository without a credential is due at the
anonymous interval only, whatever it still owes: its five requests go to the list, then unfinished
and failed runs' jobs. "Has a credential" is what the last sync found, since the claim is SQL and
the credential is resolved after it. A repository that gains a token or an installation is
therefore picked up at its next anonymous-interval sync, or at once with "Sync now".

**Pruning**, at the start of a run of the task, at most once every 10 minutes per worker process
(the prune scans the runs table, and the task runs every poll interval): runs GitHub last updated more than 90 days ago
(`github_updated_at`, which a re-run moves), with their jobs; and the runs, jobs and sync row of
soft-deleted repositories whose lease is free. A workflow whose only default-branch run is pruned
leaves the gate.

### The task

`repository.ci` (`workers.CISyncTask`, `api/internal/workers/ci_sync.go`) is a `PeriodicTask`,
always scheduled, needing neither NATS nor `MIRROR_DIR`. It follows `IssueSyncTask`: `Run` prunes,
claims due repositories into a pool of `CI_SYNC_CONCURRENCY` and returns without waiting; a claim
is a lease on the sync row (the timeout plus a minute, no renewal); every write carries the lease
token and a lost lease records nothing.

**The setting.** Whether CI sync is on, and its three intervals, are the system setting
`github_ci_sync` (`model.SettingGitHubCISync`):
`{"enabled", "interval_seconds", "active_interval_seconds", "anon_interval_seconds"}`, all four
required, whole seconds.

| Field | Range | Default, from | Meaning |
|---|---|---|---|
| `enabled` | | true unless `CI_SYNC_INTERVAL=0` | Whether anything is synced |
| `interval_seconds` | 15 to 86400 | `CI_SYNC_INTERVAL`, `60s` | Age of the last attempt before an idle repository is synced again |
| `active_interval_seconds` | 5 to 3600, at most `interval_seconds` | `CI_SYNC_ACTIVE_INTERVAL`, `15s` | The same while the repository has an active run and a credential |
| `anon_interval_seconds` | 60 to 86400 | `CI_SYNC_ANON_INTERVAL`, `30m` | The same for a repository synced without a credential |

- `service.CISyncSettingsReader`, the shape of `IssueSyncSettingsReader`, returns the saved value,
  or the environment's defaults until one is saved and also when the saved row is invalid (a
  warning is logged). It keeps no cache. The task calls it before every claim, in `Run` and in the
  pool goroutines, so a change applies to the next claim; the API calls it for the summary's
  `sync_enabled`.
- Switched off, `Run` still prunes and claims nothing, and a sync under way finishes and records
  its result. A failure to read the setting claims nothing and is returned from `Run`.
- A zero `CI_SYNC_INTERVAL` means off by default, with the 60 s interval, as a zero
  `ISSUE_SYNC_INTERVAL` does for issue sync.

These stay environment variables only:

| Variable | Default | Meaning |
|---|---|---|
| `CI_SYNC_POLL_INTERVAL` | `5s` | How often the worker looks for due repositories; an interval set below it behaves as it |
| `CI_SYNC_TIMEOUT` | `2m` | Limit on one repository's sync |
| `CI_SYNC_CONCURRENCY` | `2` | Concurrent syncs per worker |

**Reserves**, as issue sync holds them:

- *Credential reserve.* Once a response to a request with a credential reports fewer than 500
  requests left, that sync sends nothing more. A 304 never counts. If work was left, progress is
  saved and `repo_rate_limited` recorded.
- *Anonymous reserve.* Requests without a credential share GitHub's per-IP quota with metadata
  sync and issue sync. The gate issue sync keeps in memory (`anonBlockedUntil`: no credential-less
  request while fewer than 20 remain, or for an hour after a rate-limit answer) moves out of
  `IssueSyncTask` into one object both tasks are given, so either task's reading closes it for
  both. Issue sync's behaviour and tests stay as they are.

A repository without a credential gets the anonymous interval only: an unchanged list costs it a
request, since GitHub charges an anonymous 304.

### The GitHub client

`api/internal/vcs/github/actions.go` adds an `ActionsClient` beside `IssueClient`.

- `IssueClient.get` (ETag, 304, rate headers, status mapping) becomes a getter both clients use.
  The one difference is the meaning of a 403 that is not a rate limit: `vcs.ErrIssuesForbidden`
  for issues, a new `vcs.ErrActionsForbidden` for Actions. `IssueClient`'s behaviour is unchanged.
- Methods: list runs (optionally of a branch), one run, a run's jobs (one page), the repository's
  GitHub workflows, and a job's log.
- A test like `TestIssueClient_OnlySendsGET` pins that `ActionsClient` sends only `GET`.

**The log download (landmine).** `GET …/actions/jobs/{job_id}/logs` answers 302 with a `Location`
on a storage host, valid for one minute. The client:

- sends the first request with the credential and **does not follow redirects automatically**;
- reads `Location`, accepts only an absolute `http` or `https` URL, and requests it **without the
  `Authorization` header**; a second redirect is an error;
- uses its own HTTP client with a 60 s timeout, apart from the 15 s JSON client;
- reads the body as a stream, never whole into memory, and stops at 32 MiB.

Outcomes, stored as the job's `log_state`: `stored`; `gone` for a 404 or 410 (GitHub expired the
log); `too_large` when the 32 MiB limit is reached before the end (an excerpt cut there would not
be the end); `needs_credential`; and `pending` while not yet tried. A transient failure leaves it
`pending` for the next sync; a job is tried at most 3 times (`log_attempts`), then `gone`.

**The excerpt.** Every log line starts with an ISO timestamp. The excerpt keeps the lines whose
timestamp falls between the start and the end (plus one second) of the job's steps whose
conclusion is `failure` or `timed_out`, with the timestamp prefix and ANSI escape sequences
removed, and of those the last 400 lines and at most 64 KiB (cut at a line; `log_truncated` says
lines were dropped). When no step failed, or no line matches, it is the last 400 lines of the whole
log under the same limits. NUL bytes are removed, as issue text's are.

### Errors a sync records

`github_ci_syncs.error_key`, an `errors.*` key: `repo_not_found`, `repo_auth_failed`,
`repo_rate_limited`, `repo_fetch_failed` and the credential keys issue sync already uses, plus one
new key, `repo_actions_forbidden`: the credential may not read Actions (a GitHub App without
**Actions: Read-only**, or a fine-grained token without it). Its text says which permission to
add. The mapping is CI's own function; `issueSyncErrorKey` keeps its issue-specific keys.

## Data model

One migration pair from `make migrate-new`. New IDs are UUIDv7. Times are UTC.

```sql
CREATE TABLE github_ci_syncs (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status               TEXT NOT NULL DEFAULT 'pending',   -- pending | ok | error
    error_key            TEXT,
    runs_etag            TEXT,
    list_floor_at        TIMESTAMPTZ,                       -- creation time of the oldest run the list page covers
    active_workflow_ids  BIGINT[],                          -- NULL until the workflows were read
    workflows_read_at    TIMESTAMPTZ,                       -- when they were last read
    seeded_branch        TEXT,                              -- the default branch the seed last read
    caught_up            BOOLEAN NOT NULL DEFAULT false,
    active               BOOLEAN NOT NULL DEFAULT false,    -- has an unfinished run
    anonymous            BOOLEAN NOT NULL DEFAULT false,    -- the last sync had no credential
    last_synced_at       TIMESTAMPTZ,
    last_attempt_at      TIMESTAMPTZ,
    changed_at           TIMESTAMPTZ,                       -- last sync that changed a row
    sync_requested_at    TIMESTAMPTZ,
    lease_until          TIMESTAMPTZ,
    lease_token          UUID,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE github_ci_runs (
    id                   UUID PRIMARY KEY,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    run_id               BIGINT NOT NULL,        -- GitHub's run ID
    workflow_id          BIGINT NOT NULL,
    name                 TEXT NOT NULL,          -- the GitHub workflow's name
    title                TEXT NOT NULL,          -- display_title
    path                 TEXT NOT NULL,
    run_number           INTEGER NOT NULL,
    run_attempt          INTEGER NOT NULL DEFAULT 1,
    event                TEXT NOT NULL,
    status               TEXT NOT NULL,          -- GitHub's, as sent
    conclusion           TEXT,
    head_branch          TEXT,
    head_sha             TEXT NOT NULL,
    from_fork            BOOLEAN NOT NULL DEFAULT false, -- head_repository is another repository (decision 18)
    actor_login          TEXT,
    actor_avatar_url     TEXT,
    html_url             TEXT NOT NULL,
    github_created_at    TIMESTAMPTZ NOT NULL,
    github_updated_at    TIMESTAMPTZ NOT NULL,
    run_started_at       TIMESTAMPTZ,
    checked_at           TIMESTAMPTZ,            -- last read alone (step 4)
    jobs_wanted          BOOLEAN NOT NULL DEFAULT false, -- seen unfinished, or failed
    jobs_etag            TEXT,
    jobs_read_at         TIMESTAMPTZ,            -- last read of its jobs; NULL = none copied
    jobs_final           BOOLEAN NOT NULL DEFAULT false, -- read whole since the run finished
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, run_id)
);
CREATE INDEX idx_github_ci_runs_recent ON github_ci_runs (github_created_at DESC, id DESC);
CREATE INDEX idx_github_ci_runs_gate ON github_ci_runs (source_repository_id, head_branch, workflow_id, github_created_at DESC);
CREATE INDEX idx_github_ci_runs_unfinished ON github_ci_runs (source_repository_id) WHERE status <> 'completed';

CREATE TABLE github_ci_jobs (
    id                   UUID PRIMARY KEY,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    ci_run_id            UUID NOT NULL REFERENCES github_ci_runs(id) ON DELETE CASCADE,
    job_id               BIGINT NOT NULL,        -- GitHub's job ID
    run_attempt          INTEGER NOT NULL DEFAULT 1,
    name                 TEXT NOT NULL,
    status               TEXT NOT NULL,
    conclusion           TEXT,
    started_at           TIMESTAMPTZ,
    completed_at         TIMESTAMPTZ,
    html_url             TEXT,
    steps                JSONB NOT NULL DEFAULT '[]', -- [{number,name,status,conclusion,started_at,completed_at}]
    log_state            TEXT NOT NULL DEFAULT 'none', -- none | pending | stored | gone | too_large | needs_credential
    log_attempts         INTEGER NOT NULL DEFAULT 0,
    log_excerpt          TEXT,
    log_truncated        BOOLEAN NOT NULL DEFAULT false,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, job_id)
);
CREATE INDEX idx_github_ci_jobs_run ON github_ci_jobs (ci_run_id, started_at, id);
```

- `log_state` is `none` for a job that has not failed (a running job included), and `pending`
  from the moment a jobs read stores a job whose conclusion is `failure` or `timed_out`.
- The list orders by `(github_created_at DESC, id DESC)` and its cursor is that pair; the builder
  confirms the index with `EXPLAIN` against a scope's repository set.
- A re-run's upsert that changes `run_attempt` or returns the run to an unfinished status clears
  `jobs_final`.
- The **state** the API and the UI use is derived, never stored. The same table gives a job's and
  a step's state from its own `status` and `conclusion` (a skipped step is `other`):

| State | When |
|---|---|
| `running` | `status` is not `completed` (queued, in progress, waiting, requested, pending) |
| `succeeded` | completed with `success` |
| `failed` | completed with `failure`, `timed_out` or `startup_failure` |
| `cancelled` | completed with `cancelled` |
| `other` | any other conclusion (skipped, neutral, action required, stale); the UI shows the conclusion's own name |

## API

Top-level routes, beside `/api/v1/items` and `/api/v1/repositories`, with a path constant
`PathCIRuns = "ci-runs"`; `ci-runs` joins `reservedSlugs`. Each resolves the caller's scope with
`ProjectService.ResolveScope` from `namespace=` and `project=` (`parseScopeQuery`) and reads the
repositories that scope's projects use (`project_id = ANY(...)`, provider `github`, not deleted, in
the project's own namespace). No route calls GitHub.

| Method and path | Does |
|---|---|
| `GET /ci-runs?namespace=&project=&repository=&branch=&state=&run_id=&cursor=&limit=` | Runs of the repositories in scope, newest created first, cursor-paged as the other global lists are. `repository` is a repository ID, `branch` an exact branch name, `state` one of `running`, `failed`, `succeeded`, `cancelled`, `run_id` a comma-separated list of GitHub run IDs (at most 20) |
| `GET /ci-runs/summary?namespace=&project=&repository=` | Per repository in scope: its sync state and its gate; and `sync_enabled` |
| `GET /ci-runs/{repoId}/{runId}` | One run with its jobs, steps and log excerpts |
| `POST /ci-runs/sync?namespace=&project=` | Asks for a sync of every repository in scope: 202 with the number queued; one attempted under 10 s ago is left alone; nothing syncs while CI sync is off |
| `GET`, `PUT`, `DELETE /admin/settings/github_ci_sync` | The setting, for administrators only, as the `github_issue_sync` routes are: `GET` answers the values in force, `PUT` takes all four fields (400 for a missing one, one out of range, or an active interval above the interval), `DELETE` removes the saved value (204 even when none is saved) so the environment's apply again |

- The generic `PUT /api/v1/admin/settings/{key}` validates `github_ci_sync` the same way
  (`SystemSettingService.Set`), so the setting cannot be saved invalid through it.
- **Who** (the `ci-runs` routes). Any authenticated caller: the scope decides what they see, with no handling of its
  own for any kind of caller, as `GlobalHandler.Items` has none. A customer's memberships are
  never in a scope, so a customer-only user gets empty lists and 404 for a run.
- `GET /ci-runs/{repoId}/{runId}` answers 404 unless a project in the caller's whole scope uses the
  repository. `{runId}` outside 1 to 2^53 - 1 is a 400.
- An unknown `state`, a malformed `repository` or `run_id` is a 400. A `repository` that is not in
  scope makes the list empty and the summary 404, as the issues summary does.
- **A run's JSON:** `repository {id, name, full_name, default_branch, namespace_slug,
  namespace_name}`, `run_id`, `name`, `title`, `run_number`, `run_attempt`, `event`, `status`,
  `conclusion`, `state`, `head_branch`, `head_sha`, `actor {login, avatar_url}`, `html_url`,
  `created_at`, `started_at`, `updated_at`, `failed_jobs` (names of its jobs whose conclusion is
  `failure` or `timed_out`; empty until its jobs are read) and `jobs_read` (`jobs_read_at` is set).
  The repository
  goes out through a named response struct, never `model.SourceRepo`.
- **The summary's JSON:** `repositories [{repository, sync {status, error, caught_up, anonymous,
  active, last_synced_at, changed_at}, gate [run]}]`, `sync_enabled`. **The gate** of a repository
  is the newest run of each `workflow_id` among its runs whose `head_branch` is the repository's
  default branch and that did not come from a fork (`from_fork`, decision 18), leaving out a
  workflow that is not in `active_workflow_ids` once that is set;
  empty when the default branch is unknown. Repositories are in name order, a
  gate's runs in workflow name order.
- **One run's JSON:** the run, plus `jobs [{job_id, name, status, conclusion, state, started_at,
  completed_at, html_url, steps [{number, name, status, conclusion, state, started_at,
  completed_at}], log {state, excerpt, truncated}}]` in start order.

## Pages

`ci` joins `ScopePage`, `PROJECT_PAGES` and `GLOBAL_PAGES` (`web/src/utils/scope.ts`) and
`SCOPED_PAGES` after `pull-requests` (`web/src/utils/sidebarNav.ts`, label `sidebar.ci`, "CI"). It
stays out of `PROJECT_ONLY_PAGES`. The command palette follows. A customer sees Support alone, as
today.

| Route | Page |
|---|---|
| `ci` and `ci/:repoId/:runId` in `ProjectDetailPage` | the project's CI page and run page |
| `/:namespace/ci` and `/:namespace/ci/:repoId/:runId` in `App.tsx`, under `SidebarLayout` | the namespace's and Global's (`useGlobalScope`, `GlobalPageHeader`; Global keeps its namespace filter) |

One view draws the list at all three levels and one the run; the route pages only supply the
scope. `/:namespace/ci/:repoId/:runId` is the first detail route at namespace level.

### The CI page

```
CI                                              Synced 8 s ago   [Sync now]
weaver   main   ✗ CI  failed 14m ago · test-api      ✓ Docs      ✓ Cleanup images
loom     main   ✓ CI  6m ago

[Repository ▾] [Branch        ] [State ▾]
✗ CI #812     weaver  main            a73c6cb  Merge branch 'aidanb/…'   push          14m ago   6m 02s
● CI #813     weaver  aidanb/adevt…   1f0e2aa  [ADEVT-1464] …            pull_request  running   2m 10s
✓ Docs #311   weaver  main            a73c6cb  Merge branch 'aidanb/…'   push          14m ago   41s
                                                                              [Load more]
```

- **Sync line**: when the newest sync finished (and, on the gate strip, a repository's own sync
  time on its row when it is more than a minute behind the newest, so an old gate never reads
  as fresh); each repository whose sync failed with its error
  (`repo_actions_forbidden` says which permission to add); "CI sync is turned off." when
  `sync_enabled` is false; "Sync now". It is CI's own component: `IssueSyncLine` is bound to a
  project.
- **Gate strip**: one row per repository, each run a state mark, the run's name, its age and, when
  failed, its failed jobs; each links to the run. A repository with no default-branch run says so.
- **Runs**: state, name and number, title, repository, branch, short commit, event, age, duration
  (start to last update for a finished run, start to now for a running one; an attempt above 1 is
  shown). Under Project = All a repository carries its namespace as the other global lists do. A
  row opens the run's page.
- **Filters** live in the URL (`repository`, `branch`, `state`), so a filtered list survives a
  reload and can be shared. No filter is written by default. Returning from a run keeps them, as
  "Back to issues" does.
- **Updating**: the summary polls every 5 s while a repository in scope is `active`, pending or
  not caught up (a repository read without a credential counts only while `active` or pending:
  its next sync is an anonymous interval away), else every 30 s (60 s when sync is off). The
  list refetches when the newest `changed_at` moves. (An open run's page does not watch the
  summary: it refreshes by its own polling rule, below, so a settled run that is re-run on
  GitHub shows the new attempt on the next reload or window refocus.)
- **Empty states**: no GitHub repository in scope; repositories but no runs yet.

### The run page

Header: state, name and number, title, repository, branch, commit, event, who triggered it, when,
duration, attempt, and "Open on GitHub". Then each job with its state and duration, and its steps;
a failed job is open, its failed steps marked, and its log excerpt below in a plain `<pre>` (a
note when lines were dropped, when GitHub no longer has the log, when it was too large, or when it
needs a credential). A run whose jobs were not copied (`jobs_read` false) says so. The page polls
every 5 s while the run is unfinished, and after it failed for as long as its jobs are not yet
copied, a job is still shown running or a log is still pending: a sync writes the run, then its
jobs, then the logs, up to a minute apart, and the page must not stop between them. A run that is unknown
or out of scope shows the not-found state, and a malformed address does too.

### The settings card

"GitHub CI" (`CISyncSettingsCard`) on Admin → Integrations, below "GitHub issues" and built like
it: a switch for the sync, the interval and the active interval in seconds, the anonymous interval
in minutes, Save with the inline green check, and a way back to the environment's defaults.
Saving refetches the open CI pages' queries, so "CI sync is turned off." shows at once. The API's
400 is shown through `getLocalizedError`.

**Text from GitHub.** A run's name and title, a branch, a commit, an actor's login, job and step
names and the excerpt are React text children: no Markdown, no HTML, no link made from their
content. An avatar loads only from an absolute `https` URL with no referrer, as issue avatars do.
`web/CLAUDE.md`'s rule on GitHub issue text gains CI text, and an E2E test pins it.

## MCP

One read tool, `find_ci_runs`, in `mcp/toolset.json` with sets `full`, `assistant`, `agent`,
`reader` and `author`, and in `readTools` (`api/internal/assistant/toolsets.go`).

- **Arguments**: `project` (KEY or namespace/KEY), `namespace`, `repository` (a name, full name
  or ID, resolved to an ID by `resolveRepository` in `mcp/refs.go`, which refuses an ambiguous
  name and lists the choices), `branch`, `state`, `runs` (run IDs, at most 5), `cursor`.
- **Without `runs`**: the gate of each repository in scope, then recent runs, one line each with
  the run ID to pass back; a failed run names its failed jobs.
- **With `runs`**: each run in full: its jobs, each job's steps with the failed ones marked, and
  each failed job's log excerpt. The tool finds the runs through `run_id=` and reads each from
  `GET /ci-runs/{repoId}/{runId}`.
- Results go through `output`: every run's bare form (jobs and steps) fits before any excerpt
  takes room, excerpts are cut from their start (the end of a log is the useful part), and a cut
  result says what was left out and the call that returns it.
- `api/internal/service/agent_prompt.tmpl` names the tool in one line, for an item about a failing
  run. No approval card: it is a read.

## Tests

- **GitHub client** (`httptest`): list, 304, the status mapping, only `GET`; the log download's
  redirect (no `Authorization` on the second request, a second redirect refused, a non-http
  `Location` refused, the size limit).
- **Excerpt**: a pure function with table tests (failed-step window, fallback, limits, ANSI, NUL).
- **Task** (in-package fakes, as `issue_sync_test.go`): first sync and seed, and a re-seed after
  the default branch changes; a 304; a run finishing; a re-run; an unfinished run below the floor;
  which runs get jobs, and their order under a short budget; a partial jobs read and an oversized
  one; logs with and without a credential, and after one is added; both reserves, with the shared
  anonymous gate closed by issue sync; `caught_up` and `active` in each case of step 7; a lost
  lease; pruning.
- **The setting**: parsing and validation (each range, the active interval above the interval, a
  missing field); the reader's defaults, a saved value and an invalid row; the three admin routes
  and the generic `PUT`, for an administrator and for anyone else; the task claiming nothing while
  switched off and picking up a changed interval at its next claim.
- **The due rule**: a repository without a credential that still owes jobs is not due before its
  anonymous interval, and one with a credential that has caught up is not due before its interval.
- **SQL**: the claim, the upserts, the list, the gate and the prune each run against Postgres in
  `TestDB_*` tests, and each new query through `scripts/pg-scratch.sh`.
- **Handler** (`httptest` and the chi router): scope narrowing, a customer and a stranger, each
  400 and 404 above, the summary's gate, the run with its jobs and logs, the sync request.
- **MCP** (`newFakeAPI`, `runTool`; fake replies copied from the handler's response structs): the
  list, a run in full, a refusal before any request, a result that stays under the limit with one
  large log before a small run.
- **Web** (Vitest, pure modules): the scope and sidebar tables, URL filters both ways, the poll
  rule, the state and duration helpers.
- **E2E**: the GitHub stub serves Actions fixtures for repositories named `ci-*` (a failed run on
  the default branch with a failed step and a log behind a redirect, a running run on a branch, a
  successful one), with the rate-limit headers the issue routes send, and the worker gets a short
  `CI_SYNC_POLL_INTERVAL` in `docker-compose.e2e.yml`. The log fetch needs a credential: the
  spec's repository gets one the way the E2E helpers already allow (a repository token or the
  stub's granted installation), and the stub's log target refuses a request that carries an
  `Authorization` header, so the spec fails if the credential follows the redirect. One spec reads the copy
  back through the API; one drives the pages: the gate, the list, a filter across a reload, the
  run page with its failed step and log, CI text that cannot run script, the sidebar entry below
  Pull requests in a project and under All, `/d/ci`, and a customer who cannot read runs. The
  settings card gets a spec under `tests/admin/`, since it changes global state: it switches the
  sync off, sees the CI page say so, and restores the saved value.

## Docs and release

- `docs/ARCHITECTURE.md`: a "GitHub CI" section beside "GitHub issues", and the MCP tool.
- `MANUAL_INSTALL.md`: the GitHub App permission **Actions: Read-only** for private repositories,
  which each installation must accept on GitHub; a fine-grained token needs the same.
- `README.md` (features, MCP tool count), `RELEASE_NOTES.md`, `.env.template` (`CI_SYNC_*`, as
  the defaults until the setting is saved).
- `api/CLAUDE.md`: its `GET`-only rule names `ActionsClient` and its test.
- After release, by hand: add the permission to the GitHub App and accept it on each installation;
  rebuild the loom host's `weaver-mcp`. The defaults need no change to a vendored compose file.

## Left to the builder

- The sidebar icon; the exact strings and their translations in every locale.
- Component and hook names, and how the list and run views are split.
- The cursor's encoding, following the other global lists.
- How the shared getter and the shared anonymous gate are factored, so long as issue sync's tests
  pass unchanged.
- The phone layout of the list and the gate strip, following `docs/claude/phone-and-touch.md`.
- Whether Branch is a text field or a list of the branches in the copy.
