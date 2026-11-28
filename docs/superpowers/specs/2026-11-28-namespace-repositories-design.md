---
status: approved
date: 2026-11-28
---

# Namespace source repositories

Namespaces keep a catalog of source repositories (GitHub first). Projects choose which
catalog repos they use, and work items link to 0..* of their project's repos. Weaver
fetches repo metadata from GitHub in the worker.

## Decisions

| Topic | Decision |
|---|---|
| Scope | Catalog + project assignment + issue links + fetched metadata. No webhooks, no auto-linking from commits/PRs. |
| Providers | GitHub (github.com) only, behind a `vcs.Provider` interface. Any other URL can be registered and linked as `generic`, with no metadata. |
| Auth to GitHub | Optional token per repo, encrypted with `crypto.Encryptor`, write-only through the API. |
| Fetch timing | Async: `repository.sync` worker task, a manual refresh endpoint, and a periodic re-sync of stale repos. |
| Catalog management | Namespace owners/admins. |
| Project availability | Project owners/admins assign catalog repos to their project. |
| Linking | Project owners/admins/members link an item to repos assigned to its project. Viewers and customers can only read. |
| Lifecycle | Unassigning a repo from a project keeps existing links (shown as `assigned: false`). Soft-deleting a repo hides its links everywhere. |
| Internal name | `SourceRepo` (`model.SourceRepo`, table `source_repositories`, `SourceRepoService`), to avoid `repository.RepositoryRepository`. The API paths and UI say "repository". |
| Metadata storage | Typed columns, normalized at the provider boundary (`vcs.Metadata`). |

Out of scope for v1: webhooks, auto-linking, GitLab/Gitea/GitHub Enterprise, restoring a
deleted repo, catalog management over MCP, embedding repos in `GET .../items/{n}`.

## 1. Data model

One migration pair: `make migrate-new name=create_source_repositories`.

```sql
CREATE TABLE source_repositories (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    namespace_id   UUID NOT NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    url            TEXT NOT NULL,
    provider       TEXT NOT NULL CHECK (provider IN ('github', 'generic')),
    token_enc      TEXT,
    full_name      TEXT,
    description    TEXT,
    default_branch TEXT,
    visibility     TEXT CHECK (visibility IN ('public', 'private', 'internal')),
    archived       BOOLEAN,
    stars          INTEGER,
    sync_status    TEXT NOT NULL DEFAULT 'pending'
                   CHECK (sync_status IN ('pending', 'ok', 'error', 'unsupported')),
    sync_error     TEXT,
    last_synced_at TIMESTAMPTZ,
    created_by     UUID NOT NULL REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at     TIMESTAMPTZ
);
CREATE UNIQUE INDEX idx_source_repositories_ns_url
    ON source_repositories (namespace_id, lower(url)) WHERE deleted_at IS NULL;
CREATE INDEX idx_source_repositories_namespace
    ON source_repositories (namespace_id) WHERE deleted_at IS NULL;

CREATE TABLE project_source_repositories (
    project_id           UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, source_repository_id)
);

CREATE TABLE work_item_source_repositories (
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    created_by           UUID NOT NULL REFERENCES users(id),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, source_repository_id)
);
CREATE INDEX idx_work_item_source_repositories_repo
    ON work_item_source_repositories (source_repository_id);
```

The down migration drops the three tables in reverse order.

Rules:

- IDs are UUIDv4 (not time-ordered).
- The service normalizes `url` before insert (see `vcs.Normalize`, §3). The URL can't be changed after creation.
- `name` defaults to the `owner/repo` path when the client sends none.
- `provider = 'generic'` rows start at `sync_status = 'unsupported'`; `github` rows start at `pending`.
- `sync_error` holds an error key (`repo_not_found`, `repo_auth_failed`, `repo_rate_limited`, `repo_fetch_failed`), never a provider message.
- Every query that reads `source_repositories`, including the joins from the two link tables, filters `deleted_at IS NULL`.
- `token_enc` is never returned; responses carry `has_token: bool`.

## 2. API

All new errors use `model.NewKeyedError` and go through `writeErrorFromService`. Each key
gets an `errors.<key>` entry in `web/src/i18n/en.json` and every other locale.

### Namespace catalog: `/namespaces/{slug}/repositories`

Namespace members can read; owners/admins can write.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/` | `?include_archived=true` | list; archived repos hidden by default |
| POST | `/` | `{url, name?, token?}` | 201; publishes `repository.sync` when provider is `github` |
| GET | `/{repoId}` | | repo |
| PATCH | `/{repoId}` | `{name?, token?}`; `token: ""` clears it | repo; a changed token publishes `repository.sync` |
| DELETE | `/{repoId}` | | 204, soft delete |
| POST | `/{repoId}/sync` | | 202; publishes `repository.sync`; `generic` → 400 `repo_sync_unsupported` |

### Project availability: `/{namespace}/projects/{projectKey}/repositories`

Project members can read; project owners/admins can write.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/` | | repos assigned to the project |
| POST | `/` | `{repository_id}` | 201; 200 if already assigned |
| DELETE | `/{repoId}` | | 204; links are kept |

### Item links: `/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories`

Project owners/admins/members can write; every project member (viewers and customers
included) can read.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/` | | `[{...repo, assigned, linked_by, linked_at}]` |
| POST | `/` | `{repository_id}` | 201; 200 if already linked |
| DELETE | `/{repoId}` | | 204; allowed when `assigned = false` |

### Changes to existing endpoints (additive)

- `POST .../items` accepts optional `repository_ids: [uuid]`. Every ID must be assigned to the project, and the links are inserted in the item's create transaction.
- `GET .../items` accepts `repositories=<id>,<id>` (matches items linked to any of them) and `repositories=none`. The parsing follows the existing plural `milestones` param.
- `GET .../items/{n}` is unchanged.

### Validation error keys

`repo_url_invalid`, `repo_url_in_use`, `repo_not_in_namespace`,
`repo_not_assigned_to_project`, `repo_token_unsupported` (a token on a `generic` repo),
`repo_sync_unsupported`. Sync-result keys (stored in `sync_error`, shown in the UI):
`repo_not_found`, `repo_auth_failed`, `repo_rate_limited`, `repo_fetch_failed`.

### Service layer

- `SourceRepoService` covers the catalog CRUD, sync requests and project assignment. Its dependencies are a source-repo repository, a project-source-repo repository, the namespace and project member repositories, the projects repository, `*crypto.Encryptor` and `EventPublisher` (set through `SetPublisher`).
- Item linking goes in `WorkItemService` (like `CreateRelation`), with one new dependency: a work-item-source-repo repository interface. It records `repository_linked` / `repository_unlinked` through `recordEvent`, with `field_name = "repository"` and the repo name as the old or new value.
- `WorkItemFilter` gains `SourceRepoIDs []uuid.UUID` and `SourceRepoNone bool`.
- Cross-namespace guard: assigning compares `repo.namespace_id` with `project.namespace_id` and rejects a mismatch with `repo_not_in_namespace`. Linking requires a `project_source_repositories` row.
- Interfaces are declared in `service` and implemented in `repository`.

### Security

- The service encrypts tokens before calling the repository layer, and only the worker decrypts them.
- Tokens never appear in responses, logs or event payloads. The `repository.sync` payload is `{"repository_id": "<uuid>"}`.

## 3. Provider interface and sync

### `api/internal/vcs`

```go
type Metadata struct {
    FullName, Description, DefaultBranch, Visibility string
    Archived bool
    Stars    int
}

type Provider interface {
    Name() string
    Matches(u *url.URL) bool
    Fetch(ctx context.Context, repoURL, token string) (Metadata, error)
}

var (
    ErrNotFound    = errors.New("repository not found")
    ErrAuth        = errors.New("repository auth failed")
    ErrRateLimited = errors.New("provider rate limited")
)

// Normalize returns the canonical https URL and provider name ("github" or "generic").
func Normalize(raw string) (string, string, error)
```

`Normalize` accepts `https://` and `http://` URLs and `git@host:owner/repo(.git)` SSH forms.
It lower-cases the host, strips `www.`, a trailing `/` and a `.git` suffix, and rejects
anything without a host and at least one path segment. For a `github.com` host it
keeps the first two path segments (`owner/repo`) and drops the rest (`/tree/main`,
`/issues/4`, query, fragment), and it rejects fewer than two. Any other host becomes `generic`
with its path kept as is, minus the trailing `/` and `.git`.

### `api/internal/vcs/github`

`New(baseURL string, client *http.Client)`; production uses `https://api.github.com`.
Each `Fetch` sends `GET {baseURL}/repos/{owner}/{repo}` with:

- `Accept: application/vnd.github+json`
- `X-GitHub-Api-Version: 2022-11-28`
- `User-Agent: Weaver`
- `Authorization: Bearer <token>` only when a token is set
- a 10 s context timeout

| Response | Result |
|---|---|
| 200 | `Metadata` from `full_name`, `description`, `default_branch`, `visibility`, `archived`, `stargazers_count` |
| 404 | `ErrNotFound` (the UI explains it may be a private repo with no token) |
| 403 or 429 with `x-ratelimit-remaining: 0` | `ErrRateLimited` |
| 401, or another 403 | `ErrAuth` |
| 5xx, network error, bad JSON | wrapped transient error |

The implementer checks these headers and fields against the current GitHub REST docs
(Context7) before coding.

### Worker

- `workers/repo_sync.go` holds a `RepoSyncer` (load repo → skip when it's deleted or `generic` → decrypt token → fetch → write metadata, `sync_status`, `sync_error` and `last_synced_at` in UTC).
- `RepoSyncTask` returns `"repository.sync"` from `Name()` and is registered with `dispatcher.Register(...)` in `api/cmd/worker/main.go`. It follows `docs/claude/adding-an-event.md`.
- `last_synced_at` is the time of the last sync **attempt**, whether it succeeded or failed, so the periodic task retries a failed repo once it goes stale.
- `ErrNotFound`, `ErrAuth` and `ErrRateLimited` are recorded as `sync_status = 'error'` plus their key, and the task returns `nil` (no redelivery).
- A transient error is recorded as `sync_status = 'error'`, `sync_error = 'repo_fetch_failed'` and is also returned, so the dispatcher redelivers it. A redelivery that succeeds overwrites the status with `ok`. The status always reflects the latest attempt. The task doesn't need the delivery count, which `Task.Execute` doesn't expose.
- `RepoRefreshTask` is a `PeriodicTask` named `repository.refresh`, whose interval is `cfg.RepoSyncInterval` (env `REPO_SYNC_INTERVAL`, default 1h). Each run takes up to 50 non-deleted `github` repos that either have `last_synced_at` older than 24h or have been `pending` for over 10 minutes, oldest first, and syncs them through `RepoSyncer`. It stops the batch at the first `ErrRateLimited`.
- Without NATS (`NoopPublisher`), new repos stay `pending` and the UI shows "Waiting for sync".

## 4. Frontend, MCP, docs

### Frontend (`web/src`)

- `api/repositories.ts` has the client functions, and the hooks are `useNamespaceRepositories`, `useProjectRepositories` and `useWorkItemRepositories` (TanStack Query, invalidated on mutation).
- **Namespace Settings → `repositories` tab** (owners/admins):
  - The table shows name, URL (opens in a new tab), visibility, default branch, stars, a sync status chip with its translated error, and last synced in the user's timezone.
  - The Add modal takes a URL, an optional name and an optional token (password input).
  - The edit modal takes a name and a token field ("leave blank to keep", plus a "Clear token" action).
  - Each row has Refresh and Delete. Delete confirms through the in-app `Modal`.
- **Project Settings → `repositories` tab** (owners/admins): the assigned repos with Unassign, and a picker of the namespace's unassigned repos.
- **Work item detail → `RepositoryList`** next to `RelationList`: repo chips that link to the URL, a picker of the project's assigned repos, and ✕ to unlink. A link with `assigned = false` shows "not assigned to this project". Viewers and customers see no picker or ✕.
- **Create form** (`WorkItemForm` / `CreateWorkItemModal`): an optional multi-select of assigned repos that sends `repository_ids`, hidden when the project has none.
- **Filters** (`WorkItemFilters`): a Repository filter that serializes to `?repositories=` (including `none`), so saved searches carry it.
- **`ActivityTimeline`** gets render cases for `repository_linked` and `repository_unlinked`.
- All strings go in `en.json` and every other locale.

### MCP (`mcp/tools.go`)

- New tools: `list_project_repositories(project_key)`, `link_repository(project_key, item_number, repository_id)`, `unlink_repository(project_key, item_number, repository_id)`.
- `create_work_item` gains an optional `repository_ids`, and `list_work_items` gains an optional `repositories`.
- No catalog or token tools.

### Docs

- `docs/ARCHITECTURE.md`: a "Source repositories" section (the three tables, the sync flow, `REPO_SYNC_INTERVAL`), and `repository.sync` / `repository.refresh` added to the async events and the list of periodic tasks.
- The new `api/internal/vcs` packages are covered by `api/CLAUDE.md`, so they need no new CLAUDE.md. `make lint-docs` must pass.

## 5. Tests

- **`vcs`**: table tests for `Normalize`: https, http, ssh, `.git`, trailing slash, `www.`, mixed-case host, extra GitHub path segments (`/tree/main`, `/issues/4`) trimmed, a GitHub URL with only an owner rejected, non-GitHub host → `generic`, junk → error.
- **`vcs/github`** against `httptest`: 200 mapping, 404, 401, 403 with and without rate-limit headers, 429, 5xx, bad JSON, and an `Authorization` header only when a token is set.
- **`service`** with in-package mocks:
  - namespace owner/admin gating on catalog writes
  - project owner/admin gating on assignment
  - the cross-namespace guard
  - an assigned-only link
  - idempotent link and assign
  - linking an unassigned repo rejected while unlinking it is allowed
  - the token encrypted on write and absent from responses
  - `repository.sync` published on create, refresh and token change, with a payload holding only the ID
  - events recorded on link and unlink
  - `repository_ids` on create validated
- **`handler`** with a wired chi router: every new route, 403 for viewer/customer on writes, 404 for an unknown repo, the keyed error bodies, and `repository_ids` / `repositories=` on the existing item endpoints.
- **`workers`**: permanent errors recorded and returning `nil`, transient errors recorded as `repo_fetch_failed` and returned, `last_synced_at` set on failure too, a skip for deleted or generic repos, and the periodic task honoring the batch limit, the staleness rule and a stop on rate limit.
- **`repository`** (SQL) has no unit tests in this codebase. Its queries are covered by E2E.
- **`mcp`**: the new tool handlers against an `httptest` API.
- **E2E** (`test/e2e`, one spec): register a public repo through the API helper, assign it in Project Settings, link it on an item, check the chip and the activity entry, and filter the list by it. The stack has no GitHub access, so the spec checks the `pending` / `unsupported` chip, not fetched metadata.
- Coverage of 80%+ per touched package.

## Amendments (2026-11-28, during planning)

1. `repository_ids` on create: every ID is validated before the item is inserted, then all links go in one statement. They are not in the item's transaction, because the repository layer has no cross-repository transactions. A link failure after the insert is logged, not returned.
2. Activity events use `recordEventWithMetadata` with `{repository_id, repository_name, repository_url}`, like `relation_added`.
3. `vcs.Provider` has no `Matches`; `vcs.Normalize` picks the provider. `Fetch` returns `model.SourceRepoMetadata`.
4. New endpoint `GET /{ns}/projects/{key}/repositories/available` (project owner/admin): the namespace catalog minus the project's assigned repos. Project admins pick repos without namespace membership.
5. Moving a project to another namespace clears its assignments. Linking also checks that the repo is in the project's namespace.
6. `SavedSearchFilters` (typed) gains `repositories`.
7. The default namespace has no reachable Namespace Settings page, so its catalog is managed from a System Settings → Repositories page (system admins). Other namespaces use the Namespace Settings tab.
8. On the work item page, repositories are a "Repositories" tab beside "Relations", not a block inside it.
9. A manual refresh (`POST …/sync`) marks the repository `pending` before publishing, so the catalog UI, which polls while any repository is pending, shows the refresh land.
