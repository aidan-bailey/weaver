---
status: approved
date: 2026-11-30
---

# GitHub App for source repositories

Weaver can authenticate its GitHub metadata sync as a GitHub App installation instead of a
per-repository fine-grained token. A system admin installs the instance's App on GitHub
accounts and grants each installation to namespaces. Namespace owners/admins then add
repositories by picking them from a granted installation, and the worker syncs them with a
short-lived installation token. Per-repository tokens keep working and take precedence.

Builds on [`2026-11-28-namespace-repositories-design.md`](2026-11-28-namespace-repositories-design.md).

## Decisions

| Topic | Decision |
|---|---|
| Scope | Installation tokens for metadata sync, and a repository picker fed by installations. No webhooks, no auto-linking, no change to GitHub login. |
| Registration | Each instance registers its own GitHub App. Credentials come from env vars only (no DB copy, no manifest flow), read by both server and worker. |
| App permissions | Repository permission **Metadata: read** only. Webhook off. No user authorization, so no client secret. |
| Trust | Installations are instance-level. Only system admins see installations and grant/revoke them per namespace. Namespace owners/admins only see installations granted to their namespace. |
| Installation discovery | Always from `GET /app/installations` (app JWT). The setup-URL `installation_id` query parameter is never read: GitHub documents that it can be spoofed. |
| Repo → installation | Not stored. Resolved at use time: an `active` installation granted to the repo's namespace whose `account_login` equals the repo URL's owner (case-insensitive). GitHub allows one installation per account per App, so the match is unique. |
| Auth precedence | The repo's own token, else the matching installation, else anonymous. |
| Token minting | Hand-rolled in `api/internal/vcs/github/app` with `golang-jwt/jwt/v5` (already a dependency), behind an `InstallationTokens` interface. No `ghinstallation` or `go-github`; either can replace the implementation later without touching callers. |
| Token cache | In memory, per process (server and worker each keep their own). Never persisted. |
| API base URL | New `GITHUB_API_URL` (default `https://api.github.com`) for the App client and the existing metadata provider, so E2E can point at a stub. GitHub login is unchanged. |

Out of scope: webhooks (installation, repository or push events), auto-linking from
commits/PRs, GitHub Enterprise, GitHub login through the App, storing App credentials in the
database, the App-manifest registration flow, carrying grants over to a reinstalled App
(a reinstall gets a new installation ID and is granted again).

## 1. Configuration

| Env var | Meaning |
|---|---|
| `GITHUB_APP_CLIENT_ID` | The App's client ID, used as the JWT `iss` (GitHub recommends it over the numeric App ID). |
| `GITHUB_APP_SLUG` | The App's URL slug; the install link is `https://github.com/apps/{slug}/installations/new`. |
| `GITHUB_APP_PRIVATE_KEY` | The PEM private key, inline (newlines as `\n` are accepted). |
| `GITHUB_APP_PRIVATE_KEY_FILE` | Path to the PEM private key. |
| `GITHUB_API_URL` | GitHub REST API base URL. Default `https://api.github.com`. |

- The App is **configured** when `GITHUB_APP_CLIENT_ID`, `GITHUB_APP_SLUG` and one of the two key vars are set. None set means not configured.
- In server and worker startup (`log.Fatal`): a partial set; both key vars set; an unreadable key file; a key that `jwt.ParseRSAPrivateKeyFromPEM` rejects (it accepts PKCS#1, the format GitHub downloads, and PKCS#8).
- The registration the operator creates: Homepage URL = `BASE_URL`; Setup URL = `{BASE_URL}/admin/integrations?github_app=installed`; "Redirect on update" on; webhook inactive; Metadata: read; installable by "Any account" or "Only this account" at the operator's choice.
- `.env.template` lists the vars, commented out.

## 2. Data model

One migration pair: `make migrate-new name=create_github_installations`.

```sql
CREATE TABLE github_installations (
    id                   UUID PRIMARY KEY,
    installation_id      BIGINT NOT NULL UNIQUE,
    account_login        TEXT NOT NULL,
    account_type         TEXT NOT NULL CHECK (account_type IN ('User', 'Organization')),
    repository_selection TEXT NOT NULL CHECK (repository_selection IN ('all', 'selected')),
    status               TEXT NOT NULL CHECK (status IN ('active', 'suspended', 'removed')),
    last_reconciled_at   TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_github_installations_login ON github_installations (lower(account_login));

CREATE TABLE namespace_github_installations (
    namespace_id    UUID NOT NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    installation_id UUID NOT NULL REFERENCES github_installations(id) ON DELETE CASCADE,
    granted_by      UUID NOT NULL REFERENCES users(id),
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace_id, installation_id)
);
```

- IDs are UUIDv4 (not time-ordered entities). Times are written in UTC.
- Neither table is soft-deleted: `removed` is a status, and rows are never deleted by Weaver. Grants on a `removed` or `suspended` installation stay in the table but resolve nothing.
- `model.GitHubInstallation` and `model.NamespaceGitHubInstallation` carry JSON tags; they hold no secret.
- `model.SourceRepo` gains `AuthSource string` (`"token"`, `"app"` or `"none"`), **untagged** like the rest of the struct, filled by the service (§4), and mapped by `toSourceRepoResponse` to a new `auth` field. `has_token` stays.
- A new `vcs.GitHubOwner(normalizedURL string) (string, bool)` returns the owner of a normalized `https://github.com/owner/repo` URL. The service and the worker both resolve installations through it.

## 3. `api/internal/vcs/github/app`

`Client` built by `New(baseURL, clientID string, key *rsa.PrivateKey, httpClient *http.Client, now func() time.Time)`.

### JWT

RS256 with claims `iss` = client ID, `iat` = now − 60 s, `exp` = now + 9 min (GitHub's ceiling is
10 min; the margin absorbs clock drift). A fresh JWT for each App-authenticated call.

### `Token(ctx, installationID int64) (string, error)`

- Returns a cached token while it has more than 5 minutes left before its `expires_at`.
- Otherwise `POST /app/installations/{id}/access_tokens` with the JWT and caches the result. No `repositories` or `permissions` body: the App holds only Metadata: read.
- One mutex per installation ID, so concurrent misses mint once.
- Errors:

| Response | Error |
|---|---|
| 201 | token |
| 404 | `ErrInstallationGone` |
| 403 with rate-limit headers, or 429 | `vcs.ErrRateLimited` |
| other 403 | `ErrInstallationSuspended` |
| 401 | `ErrAppAuth` (bad key, wrong client ID, or clock skew) |
| 5xx, network, bad JSON | wrapped transient error |

### `ListInstallations(ctx) ([]Installation, bool, error)`

`GET /app/installations?per_page=100`, following the `Link: rel="next"` header, at most 10 pages.
The `bool` is `complete`: false when the cap stopped it. `Installation` holds the numeric ID,
`account.login`, `account.type`, `repository_selection` and whether `suspended_at` is set.
A 401 is `ErrAppAuth`.

### `ListInstallationRepos(ctx, installationID int64) ([]Repo, bool, error)`

`GET /installation/repositories?per_page=100` with an installation token from `Token`, following
`Link`, at most 10 pages (1,000 repos). The `bool` is `truncated`. `Repo` holds `full_name`,
`html_url`, `description`, `private`, `archived`. Token errors pass through unchanged.

All requests send `Accept: application/vnd.github+json`, `X-GitHub-Api-Version: 2022-11-28`,
`User-Agent: Weaver`, a 10 s timeout, and read at most 1 MiB per response, as the existing
provider does. The implementer re-checks the endpoints and fields against the current GitHub
REST docs (Context7) before coding.

## 4. Service: `GitHubAppService`

Dependencies, declared as interfaces in `service`: a GitHub installation repository, a
namespace-grant repository, the namespace lookup, the namespace member lookup, the source-repo
repository (to find repos to re-sync), an App client interface (`Token`, `ListInstallations`,
`ListInstallationRepos`), `EventPublisher` (through `SetPublisher`), and the configured slug.
When the App is not configured, the service is built with a nil client and reports
`configured = false`.

### Reconcile

`Reconcile(ctx) error`:

1. `ListInstallations`.
2. Upsert each by `installation_id`: login, type, selection, status `suspended` if `suspended_at` is set, else `active`; `last_reconciled_at = now()`.
3. Only when the listing was `complete`: set `status = 'removed'` on every row not returned.
4. A not-configured App returns `errGitHubAppNotConfigured()` (`github_app_not_configured`).

Grants and repo syncs are not touched. A repo picks up an installation's new status at its next
sync.

### Grants

- `Grant(ctx, info, installationID uuid.UUID, slug string)`: system admin only (`info.GlobalRole == model.RoleAdmin`, else `model.ErrForbidden`). Unknown installation or namespace → `model.ErrNotFound`. A non-`active` installation → `github_app_installation_inactive`. Idempotent.
- `Revoke(ctx, info, installationID uuid.UUID, slug string)`: system admin only. Idempotent; a missing grant is not an error.
- After a grant or revoke changes a row, publish `repository.sync` (the existing event, payload `{"repository_id"}`) for every non-deleted `github` repo in that namespace with no token and an owner equal to the installation's login. A grant that already existed publishes nothing.

### Auth annotation

`AuthSources(ctx, namespaceID) (map[string]bool, error)` returns the lower-cased logins of the
`active` installations granted to the namespace. `SourceRepoService` gets it as a new
dependency and sets `AuthSource` on every `SourceRepo` it returns (catalog, project
assignment and work item lists), with one call per namespace per request:

- `"token"` if `HasToken()`;
- else `"app"` if the repo is `github` and its owner is in the map;
- else `"none"`.

`"app"` means a granted installation covers the owner. It does not prove that the installation's
repository selection includes this repo; a sync that 404s says so (§5).

### Picker

- `ListNamespaceInstallations(ctx, info, slug)`: namespace owners/admins (system admins pass, as in `SourceRepoService.namespaceFor`). The `active` installations granted to the namespace. Database only.
- `ListInstallationRepos(ctx, info, slug, installationID uuid.UUID)`: same gate. An installation that is not granted to the namespace, or not `active`, → `model.ErrNotFound`. Calls the App client and marks each repo `registered` when its normalized URL is already in the namespace catalog (non-deleted). Token errors map to keyed errors: `ErrInstallationGone` / `ErrInstallationSuspended` / `ErrAppAuth` → `github_app_installation_unavailable`; `vcs.ErrRateLimited` → `repo_rate_limited`.
- Picked repos are added through the existing `POST /namespaces/{slug}/repositories` with their `html_url`. Nothing about adding changes.

### Admin view

`GetAdminView(ctx, info)`: system admin only. Returns `configured`, `install_url` (empty when
not configured) and every installation with the namespaces granted it (slug and name).

## 5. Worker

### `RepoSyncer` token resolution

`RepoSyncer` gains two dependencies, declared in `workers`: an installation lookup
(`FindActiveGrantedInstallation(ctx, namespaceID, ownerLogin) (*model.GitHubInstallation, error)`,
plus `SetStatus(ctx, id, status)`) and an `InstallationTokens` (`Token(ctx, int64)`). The
tokens dependency is nil when the App is not configured, which skips step 2.

1. The repo has a token → decrypt and use it, as today.
2. Else an installation matches → `Token(installation_id)`.
3. Else fetch anonymously.

| Outcome | Recorded | Task returns |
|---|---|---|
| `ErrInstallationGone` | installation set `removed`; repo `error`, `repo_app_unavailable` | `nil` |
| `ErrInstallationSuspended` | installation set `suspended`; repo `error`, `repo_app_unavailable` | `nil` |
| `ErrAppAuth` | repo `error`, `repo_app_unavailable`; logged at error level naming the `GITHUB_APP_*` config | `nil` |
| `vcs.ErrRateLimited` from minting | repo `error`, `repo_rate_limited` | `nil` |
| Transient minting error | repo `error`, `repo_fetch_failed` | the error (redelivered) |
| Fetch with an App token returns 404 | repo `error`, `repo_not_found` (as today) | `nil` |

`last_synced_at` is set on every attempt, as today. A repo left in `repo_app_unavailable` heals
at its next sync (manual refresh, or the 24 h staleness rule): the installation is no longer
`active`, so resolution falls through to anonymous.

### `repository.refresh`

`RepoRefreshTask` gets an optional reconciler interface (`Reconcile(ctx) error`, implemented by
`*service.GitHubAppService`). When the App is configured, each run calls it first. A failure is
logged and the repo batch still runs.

### Wiring

`api/cmd/worker/main.go` and `api/cmd/server/main.go` both load the App config, build one
`app.Client` with `GITHUB_API_URL` and a 15 s `http.Client`, and build `GitHubAppService`. The
worker passes the same `GITHUB_API_URL` to `vcsgithub.New`. No new event type.

## 6. API

All new errors use `model.NewKeyedError` and go through `writeErrorFromService`. Every key gets
`errors.<key>` in `web/src/i18n/en.json` and every other locale.

### Admin: `/admin/github-app` (`middleware.RequireAdmin`)

| Method | Path | Result |
|---|---|---|
| GET | `/` | `{configured, install_url, installations: [{id, installation_id, account_login, account_type, repository_selection, status, last_reconciled_at, namespaces: [{slug, name}]}]}` |
| POST | `/installations/reconcile` | 200, the same body after reconciling; 400 `github_app_not_configured` |
| PUT | `/installations/{id}/namespaces/{slug}` | 204; 404 unknown installation or namespace; 400 `github_app_installation_inactive` |
| DELETE | `/installations/{id}/namespaces/{slug}` | 204 |

`{id}` is Weaver's UUID, not GitHub's numeric ID.

### Namespace: `/namespaces/{slug}/github-installations` (owners/admins)

| Method | Path | Result |
|---|---|---|
| GET | `/` | `[{id, account_login, account_type, repository_selection}]`, granted and `active` only |
| GET | `/{id}/repositories` | `{repositories: [{full_name, url, description, private, archived, registered}], truncated}`; 404 if not granted or not active; a token failure is a 400 with the §4 key |

A not-configured App returns an empty list from `GET /` (no error), so the web app can call it
unconditionally.

### Changed

- Every source repository response gains `auth: "token" | "app" | "none"`. Additive; `has_token` keeps its meaning.

### New error keys

`github_app_not_configured`, `github_app_installation_inactive`,
`github_app_installation_unavailable`, and the sync-result key `repo_app_unavailable` (stored in
`sync_error`, so it is never renamed).

## 7. Frontend

- **System Settings → Integrations: a "GitHub App" card** (below SMTP).
  - Not configured: what the App is for, the env vars, and a link to the `MANUAL_INSTALL.md` section.
  - Configured: an "Install on GitHub" link to `install_url` (same tab, since GitHub redirects back), a Refresh button (`POST …/reconcile`), and an installations table: account and type, repository selection, a status chip, and a namespace multi-select whose changes call PUT / DELETE per namespace.
  - Landing on `/admin/integrations?github_app=installed` reconciles once, then removes the parameter from the URL.
- **Repositories tabs** (System Settings → Repositories for the default namespace, Namespace Settings → Repositories for the rest):
  - An "Add from GitHub" button, shown when `GET /namespaces/{slug}/github-installations` returns at least one installation.
  - Its modal: an installation select when there are several, a search box over `full_name`, a multi-select list with `registered` repos disabled and a private badge, and a note when `truncated`. Add posts each selected repo in turn and reports `repo_url_in_use` per row without stopping.
  - Each row gets an auth badge: Token, GitHub App, or Public (`none`).
  - With `auth = "app"`, the token field in the edit modal says a token isn't needed, and a `repo_not_found` error adds "the installation may not include this repository".
- New query hooks and API client functions beside the existing ones in `web/src/api/repositories.ts`.
- All strings in `en.json` and every other locale.

## 8. Docs

- `MANUAL_INSTALL.md`: a "GitHub App (optional)" section: register the App with the settings in §1, generate and download the private key, set the env vars on server and worker, install it on accounts, then grant installations to namespaces in System Settings → Integrations. It says a per-repository token still works without an App.
- `.env.template`: the §1 vars, commented out.
- `docs/ARCHITECTURE.md`, Source repositories section: token resolution order, installations and grants, reconciliation, and `GITHUB_API_URL`.
- `api/internal/vcs/github/app` is covered by `api/CLAUDE.md`; no new CLAUDE.md. `make lint-docs` must pass.

## 9. Tests

- **`vcs`**: `GitHubOwner` on normalized GitHub URLs, non-GitHub URLs and junk.
- **`vcs/github/app`** against `httptest`:
  - the JWT verifies with the matching public key: RS256, `iss`, `iat` 60 s back, `exp` within 10 min;
  - a cached token is reused, and re-minted once inside the 5-minute window (injected clock);
  - concurrent `Token` calls for one installation mint once (`-race`);
  - every row of the §3 error table;
  - `Link` pagination, the 10-page cap with `complete = false` / `truncated = true`;
  - PKCS#1 and PKCS#8 keys parse, a bad key errors.
- **`config`**: not configured, fully configured (inline and file), partial set, both key vars, unreadable file.
- **`service`** with in-package mocks:
  - reconcile upserts, marks `suspended`, and marks `removed` only on a complete listing;
  - grant/revoke are admin-only, idempotent, reject an inactive installation, and publish `repository.sync` only for PAT-less repos with the matching owner, and only when a row changed;
  - `AuthSource` precedence (token > app > none, case-insensitive owner, inactive installation ignored) on catalog, project and work item lists;
  - the picker's role gate, 404 for an ungranted or inactive installation, `registered` marking, and token-error keys.
- **`handler`** with a wired chi router: every new route; non-admin 403 on `/admin/github-app`; viewer/member 403 on the namespace routes; the keyed error bodies; `auth` in repo responses.
- **`workers`**: each resolution path and every row of the §5 outcome table; `last_synced_at` set on minting failures; the refresh task reconciles first and continues when reconcile fails; no reconcile when the App is not configured.
- **`repository`** (SQL) has no unit tests in this codebase; its queries are covered by E2E.
- **E2E** against a stub GitHub:
  - A small HTTP stub in `test/e2e` serves `/app/installations`, `/app/installations/{id}/access_tokens`, `/installation/repositories` and `/repos/{owner}/{repo}` for one installation (`weaver-e2e`, three repos, one private). It verifies the JWT signature and the installation token on each call.
  - `docker-compose.e2e.yml` runs it, generates an RSA key at stack start into a volume shared by api, worker and the stub (no key is committed), and sets `GITHUB_API_URL` and `GITHUB_APP_*` on api and worker.
  - The spec: an admin opens Integrations, refreshes, and grants the installation to the default namespace; in System Settings → Repositories, "Add from GitHub" lists the three repos; adding the private one shows the GitHub App badge and syncs to `ok` with its stub metadata.
  - An unconfigured-App case is not run in E2E (the stack is configured); the handler tests cover it.
  - With `GITHUB_API_URL` pointing at the stub, the worker's metadata fetches for the existing repository specs also reach it. The stub answers 404 for any repo it doesn't know, and the plan checks what those specs assert about sync status (they were written for a stack with no GitHub access) and updates them if a `repo_not_found` chip now appears where they expected `pending`.
- Coverage of 80%+ per touched package.

## Amendments (2026-11-30, during planning)

1. The App sentinels (`ErrInstallationGone`, `ErrInstallationSuspended`, `ErrAppAuth`) live in `api/internal/vcs`, not `vcs/github/app`, so the worker and the service match them without importing the client.
2. `auth` is set only on catalog and project-assignment responses. Work item repository responses (built by `WorkItemService`) omit it: the DTO field is `omitempty` and `AuthSource` stays empty there.
3. `SourceRepoService.namespaceFor`'s check moved to the package function `resolveNamespace`, which `GitHubAppService` shares.
4. The worker builds a `GitHubAppService` only when the App is configured, for `RepoRefreshTask.SetReconciler`; `RepoSyncer.SetGitHubApp` is likewise called only then.
5. `GET /namespaces/{slug}/github-installations` returns full `GitHubInstallation` objects (a superset of the fields §6 lists).
6. The handler reuses `parseUUIDParam` for `{installationId}`; keyed errors reach clients as `error.error_key`, as for every other keyed error.
7. Grants are edited per installation as namespace chips (✕ revokes after a confirm modal) plus a "Grant to a namespace…" select, not a multi-select.
8. Catalog rows keep the lock icon for a stored token and add a "GitHub App" badge for `auth = "app"`; `auth = "none"` shows no badge ("Public" would mislabel a private repository without credentials).
9. The grant select lists namespaces from `GET /admin/namespaces`, all pages loaded.
10. The existing repository E2E specs register only generic `git.example.test` URLs, so pointing `GITHUB_API_URL` at the stub leaves them unchanged; §9's caveat does not apply.
11. The stub generates the App key itself at start (into the `github-app-key` Compose volume) instead of a separate init container; the API and worker wait for its healthcheck.
12. The E2E spec also covers grants over the API: admin-only (403), idempotent, revocable.
13. The GitHub App card adds a `<select>` to System Settings → Integrations, which broke `test/e2e/tests/admin/smtp-config.spec.ts`'s bare `page.locator('select')`. The SMTP encryption `<label>` is now tied to its `<select>` (`id="smtp-encryption"`) and the spec finds it by name.
