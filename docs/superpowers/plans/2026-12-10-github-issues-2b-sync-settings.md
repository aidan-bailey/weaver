# GitHub Issues 2b: Issue Sync Settings in Admin → Integrations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An administrator turns GitHub issue sync on or off and sets its two intervals on a card under Admin → Integrations, and the change takes effect without a restart; the Issues page says when sync is off.

**Architecture:** One system setting, `github_issue_sync`, read at run time through one reader that falls back to the `ISSUE_SYNC_*` environment values. The worker asks the reader before every claim; the API uses it for the admin endpoints and for a new `sync_enabled` field on the issues summary. The web adds a card built on `ExpandableConfigCard` and one line on the Issues page.

**Tech Stack:** Go (chi, zerolog), React, TanStack Query, i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-09-github-issues-design.md`, section 11's "Admin setting" paragraph and the two matching lines under "Calls I made".

## Global Constraints

- **The setting:** key `github_issue_sync`, value `{"enabled": bool, "interval_seconds": int, "anon_interval_seconds": int}`. Both intervals are whole seconds from 60 to 86400. All three fields are required when saving.
- **Defaults come from the environment** and are not validated: `enabled` is `ISSUE_SYNC_INTERVAL > 0`; the interval is `ISSUE_SYNC_INTERVAL`, or 5 minutes when that is `0`; the anonymous interval is `ISSUE_SYNC_ANON_INTERVAL`. A saved setting wins. `ISSUE_SYNC_TIMEOUT`, `ISSUE_SYNC_POLL_INTERVAL` and `ISSUE_SYNC_CONCURRENCY` stay environment-only.
- **Never sync on a value that could not be read or is not valid:** a stored value that does not parse or validate reads as the defaults, with a warning logged; a read that fails for any other reason is an error, and the worker claims nothing on it.
- **Weaver only sends `GET` to GitHub.** Nothing here adds a request to GitHub.
- **API changes are additive.** `GET /issues/summary` gains `sync_enabled`; `POST /issues/sync` is unchanged.
- **Go:** `handler → service → repository`; wrap every returned error; UTC; 80% package coverage; handler tests send the real request through chi (`api/CLAUDE.md`).
- **Strings:** every UI string is a key in `web/src/i18n/en.json`, read with `t(...)`, added to all eight other locale files, translated. A value rightly equal to English goes in `SAME_VALUE_ALLOWED` (`web/src/i18n/i18n.test.ts`) with its reason. The English values in this plan are exact: the E2E spec matches them.
- **Errors** are shown with `getLocalizedError(err, t, '<fallback key>')`. No native `title`, no `window.confirm`, no toasts.
- **Pure modules stay free of `@/api/client`.** Only pure modules get Vitest tests; pages and cards are tested by E2E.
- **A component that observes a query stays mounted while that query is in error** (`docs/claude/query-error-remount-loop.md`).
- **Toolchain:** run Go, npm and make through `nix develop -c` (mise is not installed), as a loom job in the foreground: `loom job run -d "<what>" -- nix develop -c sh -c '<command>'`. Never run `npm ci` or `make test` while a Docker build is copying the tree.
- **E2E:** run one spec in the Docker stack by `docs/claude/e2e-one-spec-docker.md`, with compose project `weaver-e2e-adevt12` and auth directory `/tmp/e2e-auth-adevt12`, through `loom job run --lock weaver-e2e-adevt12`. The stack is not up: Task 2 brings it up and leaves it up.
- **Commits:** prefix every message with `[ADEVT-12]`. Never add a `Co-Authored-By` trailer. Stage by path.

## Review Focus

1. **A stored value that is not valid** (written by hand, `interval_seconds: 0`, a string, a missing field). Expected: the defaults apply and a warning is logged; the worker never polls at a zero interval. Pinned in Task 1 (reader test).
2. **The setting can't be read** (database error). Expected: the worker claims nothing and reports the error; it does not fall back to "on". Pinned in Task 1 (worker test).
3. **Sync is turned off while syncs run.** Expected: a running sync finishes and records; its pool goroutine claims nothing more. Pinned in Task 1 (worker test).
4. **A non-administrator calls the admin endpoints.** Expected: 403 on `GET`, `PUT` and `DELETE`, and nothing saved. Pinned in Task 1 (handler test).
5. **Card input that is not a whole number of minutes from 1 to 1440** (empty, `0`, `1441`, `2.5`, `-3`, `5e2`). Expected: the range message shows, Save is disabled, nothing is sent. Pinned in Task 2 (Vitest and E2E).

---

### Task 1: API and worker: the setting, its reader, the admin endpoints and `sync_enabled`

**Files:**
- Create: `api/internal/model/issue_sync_settings.go`, `api/internal/model/issue_sync_settings_test.go`
- Create: `api/internal/service/issue_sync_settings.go`, `api/internal/service/issue_sync_settings_test.go`
- Modify: `api/internal/config/issue_sync.go` (+ its test), `api/internal/service/system_setting.go` (+ test), `api/internal/service/github_issue.go` (+ test), `api/internal/handler/system_setting.go` (+ test), `api/internal/handler/github_issue.go` (+ test), `api/internal/workers/issue_sync.go` (+ test), `api/cmd/server/main.go`, `api/cmd/worker/main.go`
- Docs: `.env.template`, `MANUAL_INSTALL.md`, `docs/ARCHITECTURE.md` (the `repository.issues` sentences near "unless `ISSUE_SYNC_INTERVAL=0`" and the "GitHub issues" section)

**Interfaces:**
- Produces (Task 2 relies on these):
  - `GET /api/v1/admin/settings/github_issue_sync` → `{"data": {"enabled": bool, "interval_seconds": int, "anon_interval_seconds": int}}`, the values in effect.
  - `PUT` the same path with that object → 200 with the saved values; 400 (`CodeValidationError`) for a missing field or an interval outside 60 to 86400.
  - `DELETE` the same path → 204, saved or not; the environment's values apply again.
  - All three: 403 for a non-administrator.
  - `GET /api/v1/{namespace}/projects/{key}/issues/summary` → `data` gains `"sync_enabled": bool`.

- [ ] **Step 1: Write the failing model tests** (`issue_sync_settings_test.go`)

```go
func TestIssueSyncSettings_JSONRoundTrip(t *testing.T)   // {true, 5m, 30m} <-> {"enabled":true,"interval_seconds":300,"anon_interval_seconds":1800}
func TestParseIssueSyncSettings_Rejects(t *testing.T)    // table: `{}`, missing each field in turn, "interval_seconds":"300", 300.5, null, `[]`, trailing garbage → errors.Is(err, ErrValidation)
func TestIssueSyncSettings_Validate(t *testing.T)        // 59s and 86401s rejected for each interval (ErrValidation); 60s and 86400s accepted; 90500ms rejected (not whole seconds); Enabled false still validates the intervals
```

- [ ] **Step 2: Run them and see them fail** (`cd api && go test ./internal/model/ -run IssueSyncSettings`): undefined symbols.

- [ ] **Step 3: Implement the model**

```go
const SettingGitHubIssueSync = "github_issue_sync"

const (
	MinIssueSyncInterval = time.Minute
	MaxIssueSyncInterval = 24 * time.Hour
)

// IssueSyncSettings is what an administrator can change about issue sync at run time.
type IssueSyncSettings struct {
	Enabled      bool
	Interval     time.Duration // repositories read with a credential
	AnonInterval time.Duration // repositories read without one
}

func (s IssueSyncSettings) MarshalJSON() ([]byte, error)
func (s IssueSyncSettings) Validate() error                                  // wraps ErrValidation
func ParseIssueSyncSettings(raw json.RawMessage) (IssueSyncSettings, error) // all three fields required; wraps ErrValidation; does not call Validate
```

- [ ] **Step 4: Run the model tests: PASS.**

- [ ] **Step 5: Config defaults.** Add to `api/internal/config/issue_sync.go`:

```go
// Defaults is what issue sync does until an administrator saves a setting.
func (c IssueSync) Defaults() (enabled bool, interval, anonInterval time.Duration)
```

`enabled` is `c.Interval > 0`; `interval` is `c.Interval`, or `5 * time.Minute` when it is zero. Test: `ISSUE_SYNC_INTERVAL=0` gives `(false, 5m, 30m)`; unset gives `(true, 5m, 30m)`; `ISSUE_SYNC_INTERVAL=45s`, `ISSUE_SYNC_ANON_INTERVAL=10m` gives `(true, 45s, 10m)`.

- [ ] **Step 6: Write the failing reader tests** (`service/issue_sync_settings_test.go`, with an in-package fake of `SystemSettingRepositoryInterface`)

```go
func TestIssueSyncSettingsReader_DefaultsWhenNothingSaved(t *testing.T) // the repository's not-found error → the defaults, nil error
func TestIssueSyncSettingsReader_SavedWins(t *testing.T)                // saved {false, 600, 3600} over defaults {true, 5m, 30m}
func TestIssueSyncSettingsReader_InvalidStoredValueReadsAsDefaults(t *testing.T) // table: `{"enabled":true,"interval_seconds":0,"anon_interval_seconds":1800}`, `"on"`, `{}` → the defaults, nil error, and one warn-level log line naming the key
func TestIssueSyncSettingsReader_ReadErrorIsReturned(t *testing.T)      // any other repository error → a wrapped error (errors.Is finds it), zero value
```

- [ ] **Step 7: Implement the reader** in `api/internal/service/issue_sync_settings.go`:

```go
type IssueSyncSettingsReader struct{ /* settings, defaults, logger */ }

func NewIssueSyncSettingsReader(settings SystemSettingRepositoryInterface, defaults model.IssueSyncSettings, logger zerolog.Logger) *IssueSyncSettingsReader
func (r *IssueSyncSettingsReader) Effective(ctx context.Context) (model.IssueSyncSettings, error)
```

No cache: it is one primary-key read. Run the tests: PASS.

- [ ] **Step 8: The settings service.** In `api/internal/service/system_setting.go`:

```go
func (s *SystemSettingService) SetIssueSyncReader(r *IssueSyncSettingsReader)
func (s *SystemSettingService) GetIssueSync(ctx context.Context, info *model.AuthInfo) (model.IssueSyncSettings, error)                       // requireAdmin, then Effective
func (s *SystemSettingService) SetIssueSync(ctx context.Context, info *model.AuthInfo, v model.IssueSyncSettings) (model.IssueSyncSettings, error) // requireAdmin, Validate, save through Set
func (s *SystemSettingService) ResetIssueSync(ctx context.Context, info *model.AuthInfo) error                                                 // requireAdmin; deleting a setting that is not saved is not an error
```

`Set` itself also rejects a value for `model.SettingGitHubIssueSync` that fails `ParseIssueSyncSettings` or `Validate` (beside the `assistantModelSetting` check), so no caller can store one. Tests: a non-admin gets the service's forbidden error from all three and nothing is written; `Set` with the key and `interval_seconds: 30` returns `ErrValidation`; `ResetIssueSync` with nothing saved returns nil.

- [ ] **Step 9: Write the failing handler tests** (`handler/system_setting_test.go`, through a chi router with the routes of Step 10)

```go
func TestIssueSyncSettings_GetReturnsDefaultsWhenNothingSaved(t *testing.T) // 200, {"enabled":true,"interval_seconds":300,"anon_interval_seconds":1800}
func TestIssueSyncSettings_PutSavesAndGetReturnsIt(t *testing.T)            // PUT {false,600,3600} → 200 same body; GET → same
func TestIssueSyncSettings_PutRejectsInvalid(t *testing.T)                  // table: interval_seconds 59, anon_interval_seconds 86401, a missing field, a string → 400 CodeValidationError, nothing saved
func TestIssueSyncSettings_DeleteReturnsToDefaults(t *testing.T)            // PUT, DELETE → 204, GET → the defaults; DELETE again → 204
func TestIssueSyncSettings_NonAdminForbidden(t *testing.T)                  // GET, PUT, DELETE as a non-admin → 403, nothing saved
```

- [ ] **Step 10: Implement the handlers and routes.** `GetIssueSync`, `SetIssueSync`, `ResetIssueSync` on `SystemSettingHandler`, thin over the service methods. In `api/cmd/server/main.go`, inside `r.Route("/settings", …)` and before `/{key}`:

```go
r.Route("/github_issue_sync", func(r chi.Router) {
	r.Get("/", systemSettings.GetIssueSync)
	r.Put("/", systemSettings.SetIssueSync)
	r.Delete("/", systemSettings.ResetIssueSync)
})
```

Build the reader once in `main.go` from `config.LoadIssueSync(os.Getenv).Defaults()` and give the same reader to the settings service and to `GitHubIssueDeps` (Step 11). Run the handler tests: PASS.

- [ ] **Step 11: `sync_enabled` on the summary.** `GitHubIssueDeps` gains `Settings` (an interface with `Effective(ctx) (model.IssueSyncSettings, error)`); `GitHubIssueSummary` gains `SyncEnabled bool`; the handler writes `"sync_enabled"`. A nil `Settings` reads as enabled, so tests that don't care need no fake. An `Effective` error fails the request like any other service error. Tests, written first and seen failing:

```go
func TestGitHubIssueHandler_Summary_SyncEnabled(t *testing.T) // settings on → "sync_enabled":true; off → "sync_enabled":false, with repositories still listed
func TestGitHubIssueHandler_Summary_SettingsErrorIs500(t *testing.T)
```

- [ ] **Step 12: Write the failing worker tests** (`workers/issue_sync_test.go`). `testIssueCfg()` and every existing `NewIssueSyncTask` call move to the new signature with a fake that returns fixed settings.

```go
func TestIssueSyncTask_OffClaimsNothing(t *testing.T)                 // settings off: Run returns nil, PruneDeleted called once, ClaimDue never called
func TestIssueSyncTask_SettingsErrorClaimsNothing(t *testing.T)       // Effective fails: Run's error wraps it (errors.Is), ClaimDue never called
func TestIssueSyncTask_IntervalChangeAppliesToTheNextClaim(t *testing.T) // settings {10m, 60m} then {1m, 2m} with a fixed clock: ClaimDue's two cutoffs are now-10m/now-60m, then now-1m/now-2m
func TestIssueSyncTask_TurnedOffWhileSyncing(t *testing.T)            // one due repository; the fake client flips the settings to off during the sync: the sync records its result, and ClaimDue was called exactly once
```

- [ ] **Step 13: Implement.** In `api/internal/workers/issue_sync.go`:

```go
// IssueSyncConfig is what the environment fixes for the worker's lifetime.
type IssueSyncConfig struct {
	Timeout     time.Duration
	Concurrency int
}

func NewIssueSyncTask(store issueSyncStore, client issueClient, creds credentialResolver, settings issueSyncSettings, cfg IssueSyncConfig, logger zerolog.Logger) *IssueSyncTask
```

`issueSyncSettings` is the one-method interface (`Effective`). `claim` asks it every time: an error is returned wrapped; off returns `nil, nil`. Nothing else reads an interval. `Run` keeps pruning before it claims, on or off. In `api/cmd/worker/main.go` the task is always scheduled at `issueCfg.PollInterval`; the startup log says whether sync is currently on (from one `Effective` call; a failure there is logged, not fatal). Run `cd api && go test ./internal/workers/ -run IssueSync -race`: PASS.

- [ ] **Step 14: Docs.** `.env.template` and `MANUAL_INSTALL.md`: `ISSUE_SYNC_INTERVAL` and `ISSUE_SYNC_ANON_INTERVAL` are the defaults until an administrator saves the card under Admin → Integrations, after which the saved values win, `0` included. `docs/ARCHITECTURE.md`: the task is always scheduled and asks the reader before every claim; name the setting key, the reader and the three admin routes; `sync_enabled` on the summary.

- [ ] **Step 15: Verify and commit.**

Run: `cd api && go vet ./... && go test ./internal/model/... ./internal/config/... ./internal/service/... ./internal/handler/... ./internal/workers/... -race -cover` and `make lint-docs`.
Expected: all pass; each touched package at 80% or its previous figure, whichever is lower today.

```bash
git add api/internal/model/issue_sync_settings.go api/internal/model/issue_sync_settings_test.go api/internal/service/issue_sync_settings.go api/internal/service/issue_sync_settings_test.go <the modified files> .env.template MANUAL_INSTALL.md docs/ARCHITECTURE.md
git commit -m "[ADEVT-12] API and worker: issue sync is a setting read at run time, with the environment as its default"
```

---

### Task 2: Web: the GitHub issues card, the "sync is off" line, E2E and release notes

**Files:**
- Create: `web/src/utils/issueSyncSettings.ts`, `web/src/utils/issueSyncSettings.test.ts`
- Create: `web/src/components/issues/IssueSyncSettingsCard.tsx`
- Create: `test/e2e/tests/admin/github-issue-sync.spec.ts`
- Modify: `web/src/api/systemSettings.ts`, `web/src/hooks/useSystemSettings.ts`, `web/src/api/githubIssues.ts`, `web/src/hooks/useGitHubIssues.ts`, `web/src/utils/githubIssues.ts` (+ test), `web/src/components/issues/IssueSyncLine.tsx`, `web/src/pages/GitHubIssuesPage.tsx`, `web/src/pages/SystemIntegrationsPage.tsx`, the nine `web/src/i18n/*.json`, `web/src/i18n/i18n.test.ts` if needed, `test/e2e/lib/api.ts`
- Docs: `RELEASE_NOTES.md`, `docs/ARCHITECTURE.md` (one sentence on the card and the page's line)

**Interfaces:**
- Consumes: Task 1's three admin routes and `sync_enabled`.

**Strings (English, exact):**

| Key | Value |
|---|---|
| `admin.integrations.issueSync.title` | `GitHub issues` |
| `admin.integrations.issueSync.description` | `Copy the issues of projects' GitHub repositories into Weaver, read-only.` |
| `admin.integrations.issueSync.interval` | `Sync every (minutes)` |
| `admin.integrations.issueSync.intervalHelp` | `For repositories read with a token or the GitHub App.` |
| `admin.integrations.issueSync.anonInterval` | `Sync every (minutes), without a credential` |
| `admin.integrations.issueSync.anonIntervalHelp` | `For public repositories read anonymously. GitHub allows few anonymous requests per hour.` |
| `admin.integrations.issueSync.range` | `Enter a whole number of minutes from 1 to 1440.` |
| `admin.integrations.issueSync.saved` | `Issue sync settings saved.` |
| `admin.integrations.issueSync.saveError` | `Could not save the issue sync settings.` |
| `admin.integrations.issueSync.loadError` | `Could not load the issue sync settings.` |
| `issues.sync.off` | `Issue sync is turned off.` |

- [ ] **Step 1: Write the failing Vitest tests** (`web/src/utils/issueSyncSettings.test.ts`, and two cases in `githubIssues.test.ts`)

```ts
// issueSyncSettings.test.ts
expect(minutesFromSeconds(300)).toBe(5)
expect(minutesFromSeconds(45)).toBe(1)     // an environment default under a minute shows as 1
expect(minutesFromSeconds(90)).toBe(2)     // rounds up
expect(minutesFromSeconds(86400)).toBe(1440)
for (const ok of ['1', '5', '1440', ' 30 ']) expect(parseSyncMinutes(ok)).not.toBeNull()
expect(parseSyncMinutes('30')).toBe(30)
for (const bad of ['', ' ', '0', '1441', '2.5', '-3', '5e2', 'abc', '1,5', '0x10', '٥']) expect(parseSyncMinutes(bad)).toBeNull()

// githubIssues.test.ts
expect(issueSummaryPollMs(pendingRepos, false)).toBe(60000) // off: no 5 s polling though a repository is pending
expect(issueSummaryPollMs(pendingRepos)).toBe(5000)         // the default stays on
```

- [ ] **Step 2: Run them and see them fail**, then implement:

```ts
// web/src/utils/issueSyncSettings.ts (pure)
export const ISSUE_SYNC_MIN_MINUTES = 1
export const ISSUE_SYNC_MAX_MINUTES = 1440
export function minutesFromSeconds(seconds: number): number   // ceil, at least 1, at most 1440
export function parseSyncMinutes(text: string): number | null // trimmed ASCII digits only, within the range

// web/src/utils/githubIssues.ts
export function issueSummaryPollMs(repos: IssueSummaryRepo[], syncEnabled = true): number
```

- [ ] **Step 3: API module and hooks.**

```ts
// web/src/api/systemSettings.ts
export interface IssueSyncSettings { enabled: boolean; interval_seconds: number; anon_interval_seconds: number }
export async function getIssueSyncSettings(): Promise<IssueSyncSettings>
export async function setIssueSyncSettings(v: IssueSyncSettings): Promise<IssueSyncSettings>

// web/src/hooks/useSystemSettings.ts
export function useIssueSyncSettings()
export function useSetIssueSyncSettings() // on success: write the answer into the query's cache and invalidate every query whose key starts ['projects', <key>, 'issues', …]
```

`IssueSummary` (`web/src/api/githubIssues.ts`) gains `sync_enabled: boolean`. While in `web/src/hooks/useGitHubIssues.ts`, delete its own `isNotFound` and import the one `web/src/utils/apiError.ts` exports (same body); update its importers.

- [ ] **Step 4: The Issues page.** `IssueSyncLine` gains a `syncEnabled: boolean` prop. When false it shows `issues.sync.off` in place of the "Syncing…" and first-sync texts, and "Sync now" is disabled; the "Synced …" text and repository errors show as before. `GitHubIssuesPage` passes `summary.sync_enabled` to it and to `issueSummaryPollMs`.

- [ ] **Step 5: The card.** `IssueSyncSettingsCard` uses `ExpandableConfigCard` the way the SMTP card in `SystemIntegrationsPage.tsx` does (local draft over the server's values, Save and Cancel, the saved message, `saveError` through `getLocalizedError`). The header toggle is `enabled`; switching it also expands the card, so Save is in view. The body holds two `Input`s of minutes, labelled by the `interval` and `anonInterval` strings with their help texts, filled from `minutesFromSeconds`. Save is enabled only when the draft differs from the server's values and both fields pass `parseSyncMinutes`; a field that fails shows the `range` string. Save sends seconds (`minutes * 60`). While the settings query is loading the card shows a spinner in its body; if it failed, a `role="alert"` with `loadError`, with the card still mounted. Render it in `SystemIntegrationsPage` between `<GitHubAppCard />` and `<LoomCard />`.

- [ ] **Step 6: Strings** in all nine locale files; `npx vitest run src/i18n/i18n.test.ts` passes.

- [ ] **Step 7: Web checks.** Run: `cd web && npm run lint && npm run typecheck && npx vitest run src/utils/issueSyncSettings.test.ts src/utils/githubIssues.test.ts src/i18n/i18n.test.ts`. Expected: pass.

- [ ] **Step 8: Write the E2E spec** `test/e2e/tests/admin/github-issue-sync.spec.ts`. It changes an instance-wide setting, so it lives under `admin/`, runs `serial`, uses the admin storage state the way `test/e2e/tests/admin/github-app.spec.ts` does, and in `afterEach` deletes the setting through the API so the suites after it see sync on. Add `getIssueSyncSettings`, `setIssueSyncSettings` and `deleteIssueSyncSettings` to `test/e2e/lib/api.ts`. Find the card's fields with `getByRole('textbox' | 'spinbutton', { name, exact: true })` as the input's role requires.

  1. `the card shows the values in effect and saves new ones`: open `/admin/integrations`; expand the card by its title `GitHub issues`; the two fields read `5` and `30`; fill the first with `10`; Save; `Issue sync settings saved.` shows; the API's `GET` answers `{ enabled: true, interval_seconds: 600, anon_interval_seconds: 1800 }`; reload, expand, the field reads `10`.
  2. `an interval outside 1 to 1440 can't be saved`: for each of `0`, `1441`, `2.5` and empty: the range message shows and Save is disabled. A request collector registered before the first fill, for `PUT …/admin/settings/github_issue_sync`, is empty after the last case and a bounded 2 s wait.
  3. `turning sync off stops the worker and the Issues page says so; turning it on resumes`: save `{ enabled: false, interval_seconds: 300, anon_interval_seconds: 1800 }` through the API. As the admin, create a project through the API, add a repository `weaver-e2e/issues-<8 hex>` to the `default` namespace and assign it to the project. Open the project's Issues page, waiting for the summary response (a predicate that requires `/api/v1/`): `Issue sync is turned off.` is visible, `Sync now` is disabled, `Syncing…` has count 0. Wait 6 s (three worker polls in this stack); the API summary still gives that repository `status: 'pending'` and `sync_enabled: false`. Save the same values with `enabled: true`; poll the summary (30 s) until the repository is `ok` and caught up. Reload, waiting for the summary response: `/^Synced /` is visible and `Issue sync is turned off.` has count 0. In `finally`: delete the repository and the project.

- [ ] **Step 9: Run the spec in the Docker stack and see test 3 pass only because of Task 1.** Bring the stack up as `docs/claude/e2e-one-spec-docker.md` says (the `admin` project needs the `setup` project first). Run: `--project=admin --no-deps tests/admin/github-issue-sync.spec.ts`, then `--repeat-each=3`. Then run `--project=chromium --no-deps tests/projects/github-issues-page.spec.ts tests/projects/github-issues.spec.ts` to show sync is on again afterwards. Expected: all pass. Leave the stack up.

- [ ] **Step 10: Docs.** `RELEASE_NOTES.md`: administrators can turn GitHub issue sync on and off and set its intervals under Admin → Integrations, without a restart; the `ISSUE_SYNC_INTERVAL` and `ISSUE_SYNC_ANON_INTERVAL` variables are now the defaults. `docs/ARCHITECTURE.md`: one sentence naming the card and the page's "sync is off" line with its one-minute refetch.

- [ ] **Step 11: Commit.**

```bash
git add web/src/utils/issueSyncSettings.ts web/src/utils/issueSyncSettings.test.ts web/src/components/issues/IssueSyncSettingsCard.tsx test/e2e/tests/admin/github-issue-sync.spec.ts <the modified files>
git commit -m "[ADEVT-12] Web: a GitHub issues card under Admin → Integrations, and the Issues page says when sync is off"
```
