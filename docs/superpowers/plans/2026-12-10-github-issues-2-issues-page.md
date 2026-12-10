# GitHub Issues 2: Issues Page and Issue Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A project member opens **Issues** in the sidebar, filters and searches the project's copied GitHub issues, and reads any issue with its thread without leaving Weaver.

**Architecture:** Two pages under `ProjectDetailPage` (`issues` and `issues/:repoId/:number`) read the endpoints plan 1 built, through one API module, one hooks module and one pure helper module. Issue text is third-party content, so it renders through its own markdown component, never the shared one. One small API addition (`GET /issues/filters`) feeds the label and assignee dropdowns.

**Tech Stack:** React, TanStack Query, react-markdown 10 with remark-gfm, i18next, Tailwind; Vitest for pure helpers; Playwright for the pages; Go (chi, lib/pq) for the one endpoint.

**Spec:** `docs/superpowers/specs/2026-12-09-github-issues-design.md` (section 7's Navigation, Issues page (list) and Issue page; section 13's Integrations text). Plan 1 is `docs/superpowers/plans/2026-12-09-github-issues-1-sync-and-read-api.md`. This plan leaves out the board and the list/board toggle, the `work` filter, the work items column, the Work items section and "Link to an item" (plan 3), search and `@` (plan 4), and "Create item" (plan 5).

## Global Constraints

- **Read-only:** no control on these pages writes to GitHub. "Sync now" is the only write, and it goes to Weaver (`POST …/issues/sync`).
- **Issue text is third-party content.** Titles render as plain text. Bodies and comments render only through `IssueMarkdown` (Task 5), never through `markdownComponents` or `getMarkdownComponents` (`web/src/components/ui/markdownComponents.tsx`), which fetch any `/api/v1/…` image or link with the reader's login token.
- **An issue is written `<repository name>#<number>`** using the catalog name; where two of the project's GitHub repositories share a name, GitHub's full name is used instead (`acme/api#214`).
- **Strings:** every UI string is a key in `web/src/i18n/en.json`, read with `t(...)` in the component that renders it, and added to all eight other locale files, translated. A value that is rightly the same as English (a loanword) goes in `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts` with its reason. The English values in this plan are exact: the E2E specs match them.
- **Errors:** show an API error with `getLocalizedError(err, t, '<fallback key>')`.
- **No native `title` tooltips, no `window.confirm`, no toasts.**
- **Pure modules stay free of `@/api/client`**, directly or through imports (`import type` is fine). Only pure modules get Vitest tests; the pages are tested by E2E.
- **Query keys** start with `['projects', projectKey, 'issues', …]`, so a namespace switch resets them with the other project keys.
- **A component that observes a query stays mounted while that query is in error** (`docs/claude/query-error-remount-loop.md`): change what it renders, never swap it for a spinner.
- **Times:** the API sends UTC; convert only in the web.
- **Toolchain:** run Go, npm and make through `nix develop -c` (mise is not installed on this machine), as a loom job in the foreground: `loom job run -d "<what>" -- nix develop -c sh -c '<command>'`. Web checks: `cd web && npm run lint && npm run typecheck && npx vitest run <files>`.
- **E2E:** run one spec in the Docker stack by `docs/claude/e2e-one-spec-docker.md`, with compose project `weaver-e2e-adevt12` and auth directory `/tmp/e2e-auth-adevt12`. Never run `npm ci` or `make test` while a Docker build is copying the tree. Stub edits need only a restart of `github-stub`; a `web/` edit needs `build web` and `up -d --wait web`; a spec edit needs `build playwright`.
- **Commits:** prefix every message with `[ADEVT-12]`. Never add a `Co-Authored-By` trailer. Stage by path.
- **Go rules for Task 1:** `handler → service → repository`; wrap every returned error; UTC; run each new query through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`); 80% package coverage.

## Review Focus

1. **Hostile issue text:** a body or comment holding an image or link to `/api/v1/…`, a `javascript:` link, a protocol-relative URL (`//evil.example/x`) or raw HTML. Expected: no request to that path, no script, the HTML dropped, the link text shown as text. Pinned in Task 2 (`safeLinkHref`, `safeImageSrc`) and Task 5 (E2E).
2. **A label colour that is not six hex digits.** The value is third-party and reaches a `style`. Expected: a neutral chip, the value never in the style. Pinned in Task 2.
3. **A malformed issue address** (`/issues/%23/1`, `/issues/<uuid>/0`, a number past 2147483647). Expected: the not-found state and no request. Pinned in Task 2 (`parseIssueRoute`) and Task 5 (E2E).
4. **Two of the project's repositories with one catalog name.** Expected: both are written with GitHub's full name. Pinned in Task 2.
5. **A 1280px desktop with the sidebar open.** `DataTable` is `table-fixed`, so fixed columns come out of the title. Expected: the title is not cut. Pinned in Task 3 (E2E).

---

### Task 1: API: the labels and assignees to filter by

**Files:**
- Modify: `api/internal/model/github_issue.go`
- Modify: `api/internal/repository/github_issue.go`, `api/internal/repository/github_issue_test.go`
- Modify: `api/internal/service/github_issue.go`, `api/internal/service/github_issue_test.go`
- Modify: `api/internal/handler/github_issue.go`, `api/internal/handler/github_issue_test.go`
- Modify: `api/cmd/server/main.go` (the `handler.PathIssues` route group, near line 967)
- Modify: `test/e2e/stubs/github/server.mjs`, `test/e2e/tests/projects/github-issues.spec.ts`

**Interfaces:**
- Produces: `GET /api/v1/{namespace}/projects/{projectKey}/issues/filters?repository=<uuid>` answering `{"data": {"labels": [{"name","color"}], "assignees": [{"login","avatar_url"}]}}`. Both arrays are never `null`. Access and the `repository` rule are those of `GET /issues/summary`.

- [ ] **Step 1: Write the failing repository test** in `github_issue_test.go`

```go
func TestIssueFilterOptionQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{"labels": issueLabelOptionsQuery, "assignees": issueAssigneeOptionsQuery} {
		for _, want := range []string{
			"gi.source_repository_id = ANY($1)", // only the caller's repositories
			"GROUP BY",                          // one row per name
			"ORDER BY count(*) DESC",            // the most used first, so the cap drops the rarest
			"LIMIT $2",
		} {
			if !strings.Contains(q, want) {
				t.Errorf("%s query lacks %q:\n%s", name, want, q)
			}
		}
	}
	if !strings.Contains(issueLabelOptionsQuery, "jsonb_array_elements(gi.labels)") ||
		!strings.Contains(issueAssigneeOptionsQuery, "jsonb_array_elements(gi.assignees)") {
		t.Error("each query must expand its own column")
	}
}
```

- [ ] **Step 2: Run it** (`cd api && go test ./internal/repository/... -run TestIssueFilterOptionQueries -race`). Expected: FAIL, undefined `issueLabelOptionsQuery`.

- [ ] **Step 3: Add the model and the repository method**

In `model/github_issue.go`:

```go
// MaxGitHubIssueFilterOptions caps each list of filter options.
const MaxGitHubIssueFilterOptions = 200

// GitHubIssueFilterOptions is the labels and assignees a project's issues carry.
type GitHubIssueFilterOptions struct {
	Labels    []GitHubLabel
	Assignees []GitHubIssueUser
}
```

In `repository/github_issue.go`, two constants and `func (r *GitHubIssueRepository) FilterOptions(ctx context.Context, repoIDs []uuid.UUID) (model.GitHubIssueFilterOptions, error)`. It returns empty options without a query when `repoIDs` is empty, and passes `model.MaxGitHubIssueFilterOptions` as `$2`.

```sql
SELECT l->>'name', max(l->>'color')
FROM github_issues gi CROSS JOIN LATERAL jsonb_array_elements(gi.labels) AS l
WHERE gi.source_repository_id = ANY($1) AND coalesce(l->>'name', '') <> ''
GROUP BY l->>'name'
ORDER BY count(*) DESC, l->>'name'
LIMIT $2
```

The assignee query is the same over `gi.assignees`, with `login` and `max(a->>'avatar_url')`. Scan a NULL colour or avatar as `''`.

- [ ] **Step 4: `PREPARE` both queries** against the throwaway Postgres (`scripts/pg-scratch.sh`), as the guide describes, with `$1` as `uuid[]` and `$2` as `int`. Expected: both prepare without error.

- [ ] **Step 5: Write the failing service and handler tests**

Service (`github_issue_test.go`), using the file's existing fakes (add `FilterOptions` to the store fake, recording the repository IDs it was given):

- `TestGitHubIssueService_FilterOptions_ScopeAndRepository`: with two GitHub repositories and one generic one on the project, no `repositoryID` passes both GitHub IDs; a `repositoryID` of one passes only that ID; a `repositoryID` outside the project returns `model.ErrNotFound` and never reaches the store.
- `TestGitHubIssueService_FilterOptions_Access`: a customer and a non-member get `model.ErrNotFound`; a viewer gets the options.

Handler (`github_issue_test.go`, through the file's wired router helper; register `/filters` there):

- `TestGitHubIssueHandler_Filters`: the store returns one label `{bug, d73a4a}` and one assignee `{octo, https://a/o.png}`; expect 200 and exactly `{"labels":[{"name":"bug","color":"d73a4a"}],"assignees":[{"login":"octo","avatar_url":"https://a/o.png"}]}` under `data`.
- `TestGitHubIssueHandler_Filters_EmptyIsArrays`: the store returns nil slices; the body holds `"labels":[]` and `"assignees":[]`, never `null`.
- `TestGitHubIssueHandler_Filters_BadAndForeignRepository`: `?repository=nope` is 400; a UUID outside the project is 404.
- Add `/filters` to the cases of `TestGitHubIssueHandler_CustomerAndOutsiderGet404` and `TestGitHubIssueHandler_Unauthenticated`.

- [ ] **Step 6: Run them.** Expected: FAIL (undefined `FilterOptions`, `Filters`).

- [ ] **Step 7: Implement**

- `GitHubIssueStore` gains `FilterOptions(ctx context.Context, repoIDs []uuid.UUID) (model.GitHubIssueFilterOptions, error)`.
- `func (s *GitHubIssueService) FilterOptions(ctx context.Context, info *model.AuthInfo, projectKey string, repositoryID *uuid.UUID) (*model.GitHubIssueFilterOptions, error)`: `s.project`, `s.scope`, the `containsRepo` check, then the store with that one ID or all of them.
- `func (h *GitHubIssueHandler) Filters(w http.ResponseWriter, r *http.Request)`: parses `repository` as `parseGitHubIssueFilter` does, answers through `writeData` and `handleGitHubIssueError`.
- `main.go`: `r.Get("/filters", githubIssues.Filters)` beside `/summary`.

- [ ] **Step 8: Run the three packages' tests** (`cd api && go test ./internal/repository/... ./internal/service/... ./internal/handler/... -run GitHubIssue -race`). Expected: PASS.

- [ ] **Step 9: Give the stub's issue #1 an assignee, and assert the endpoint end to end**

In `server.mjs`, `issueJSON` takes `assignees` from the fixture row (`i.assignees ?? []`), and `ISSUES[0]` gains `assignees: [ghUser]`. In `github-issues.spec.ts`, after the `?label=bug` assertion:

```ts
const filters = await (await get('/filters')).json();
expect(filters.data.labels).toEqual([{ name: 'bug', color: 'd73a4a' }]);
expect(filters.data.assignees.map((a: { login: string }) => a.login)).toEqual(['octo']);
expect((await numbers('?assignee=octo')).numbers).toEqual([1]);
```

- [ ] **Step 10: Run that spec in the Docker stack.** Expected: PASS. This is the only place the two queries meet Postgres through the API.

- [ ] **Step 11: Commit**

```bash
git add api/internal/model/github_issue.go api/internal/repository/github_issue.go api/internal/repository/github_issue_test.go api/internal/service/github_issue.go api/internal/service/github_issue_test.go api/internal/handler/github_issue.go api/internal/handler/github_issue_test.go api/cmd/server/main.go test/e2e/stubs/github/server.mjs test/e2e/tests/projects/github-issues.spec.ts
git commit -m "[ADEVT-12] API: the labels and assignees a project's issues can be filtered by"
```

---

### Task 2: Web data layer and pure helpers

**Files:**
- Create: `web/src/api/githubIssues.ts`
- Create: `web/src/hooks/useGitHubIssues.ts`
- Create: `web/src/utils/githubIssues.ts`
- Test: `web/src/utils/githubIssues.test.ts`

**Interfaces:**
- Consumes: the four endpoints of plan 1 and Task 1's `/filters`.
- Produces: the types, calls, hooks and helpers below. Tasks 3 and 5 use these names verbatim.

`web/src/api/githubIssues.ts` (model: `web/src/api/repositories.ts`; every path is `` `${nsPrefix()}/projects/${projectKey}/issues…` ``):

```ts
export type IssueState = 'open' | 'closed'
export type IssueStateFilter = IssueState | 'all'
export type IssueSyncStatus = 'pending' | 'syncing' | 'ok' | 'error'
export interface IssueRepo { id: string; name: string; full_name: string | null }
export interface IssueUser { login: string; avatar_url: string }
export interface IssueLabel { name: string; color: string }
export interface GitHubIssue {
  id: string; repository: IssueRepo; number: number; title: string
  state: IssueState; state_reason: string | null
  author: IssueUser; labels: IssueLabel[]; assignees: IssueUser[]; milestone: string | null
  comment_count: number; html_url: string
  created_at: string; updated_at: string; closed_at: string | null
}
export interface GitHubIssueComment { id: string; author: IssueUser; body: string; html_url: string; created_at: string; updated_at: string }
export interface GitHubIssueDetail extends GitHubIssue { body: string; comments: GitHubIssueComment[] }
export interface IssueSync { status: IssueSyncStatus; error: string | null; last_synced_at: string | null; caught_up: boolean }
export interface IssueSummaryRepo extends IssueRepo { sync: IssueSync }
export interface IssueSummary { counts: { open: number; closed: number }; repositories: IssueSummaryRepo[] }
export interface IssueFilterOptions { labels: IssueLabel[]; assignees: IssueUser[] }
/** `state` absent means open. */
export interface IssueFilter { state?: IssueStateFilter; repository?: string; label?: string; assignee?: string; q?: string }
export interface IssuePage { data: GitHubIssue[]; meta: { cursor: string; has_more: boolean } }

export async function listIssues(projectKey: string, filter: IssueFilter, cursor?: string): Promise<IssuePage>
export async function getIssueSummary(projectKey: string, filter: IssueFilter): Promise<IssueSummary>
export async function getIssueFilterOptions(projectKey: string, repository?: string): Promise<IssueFilterOptions>
export async function getIssue(projectKey: string, repoId: string, number: number): Promise<GitHubIssueDetail>
export async function requestIssueSync(projectKey: string): Promise<{ requested: number }>
```

`web/src/utils/githubIssues.ts` (pure; types by `import type` only):

```ts
/** `weaver#214`, or `acme/weaver#214` when another repository in `repos` has the same name (compared without case). */
export function issueRef(issue: { repository: IssueRepo; number: number }, repos: IssueRepo[]): string
/** `<projectBase>/issues/<repoId>/<number>`; `projectBase` is the project's path with no trailing slash. */
export function issuePagePath(projectBase: string, repoId: string, number: number): string
/** The route's params as an issue address, or null unless repoId is a UUID and number is 1 to 2147483647 in plain digits. */
export function parseIssueRoute(repoId: string | undefined, number: string | undefined): { repoId: string; number: number } | null
/** Reads state (closed, all), repository (a UUID), label, assignee and q; anything else is dropped. */
export function issueFilterFromParams(params: URLSearchParams): IssueFilter
/** The inverse; omits empty values and `state=open`. */
export function issueFilterToParams(filter: IssueFilter): URLSearchParams
export interface IssueSyncLine {
  /** A repository is pending or syncing. */
  syncing: boolean
  /** A repository has not caught up and its last sync did not fail. */
  firstSync: boolean
  /** The oldest last_synced_at among repositories whose status is not error, or null. */
  lastSyncedAt: string | null
  /** Failing repositories, in order, with the i18n key of the error (`errors.<key>`, or `issues.sync.failed` when the API sent none). */
  errors: { repo: IssueSummaryRepo; key: string }[]
}
export function issueSyncLine(repos: IssueSummaryRepo[]): IssueSyncLine
/** How often to refetch the summary: 5000 while syncing, 15000 during a first sync, else 60000. */
export function issueSummaryPollMs(repos: IssueSummaryRepo[]): number
/** The newest last_synced_at, or '' when there is none; a change means a sync finished. */
export function latestIssueSync(repos: IssueSummaryRepo[]): string
/** Colours for a label chip, or null unless `color` is exactly six hex digits. Text is #000000 on a light background (luminance 0.6 or more by 0.299r + 0.587g + 0.114b over 255), else #ffffff. */
export function labelChipStyle(color: string): { backgroundColor: string; color: string } | null
/** `href` if it is an absolute http or https URL, else null. */
export function safeLinkHref(href: string | undefined): string | null
/** `src` if it is an absolute https URL, else null. */
export function safeImageSrc(src: string | undefined): string | null
/** The i18n key of an issue's state: issues.state.open, issues.state.notPlanned (closed, state_reason not_planned) or issues.state.closed. */
export function issueStateKey(issue: Pick<GitHubIssue, 'state' | 'state_reason'>): string
```

`web/src/hooks/useGitHubIssues.ts` (models: `web/src/hooks/useGlobal.ts` for paging, `web/src/hooks/useRepositories.ts` for mutations):

```ts
export const issueKeys = {
  all: (projectKey: string) => ['projects', projectKey, 'issues'] as const,
  lists: (projectKey: string) => [...issueKeys.all(projectKey), 'list'] as const,
  list: (projectKey: string, filter: IssueFilter) => [...issueKeys.lists(projectKey), filter] as const,
  summary: (projectKey: string, filter: IssueFilter) => [...issueKeys.all(projectKey), 'summary', filter] as const,
  filters: (projectKey: string, repository?: string) => [...issueKeys.all(projectKey), 'filters', repository ?? ''] as const,
  detail: (projectKey: string, repoId: string, number: number) => [...issueKeys.all(projectKey), 'detail', repoId, number] as const,
}
/** Pages by cursor: read `data.pages`, call `fetchNextPage` while `hasNextPage`. */
export function useIssueList(projectKey: string, filter: IssueFilter)
/** `poll` (default true) refetches at issueSummaryPollMs of the latest data. */
export function useIssueSummary(projectKey: string, filter: IssueFilter, opts?: { poll?: boolean })
export function useIssueFilterOptions(projectKey: string, repository?: string)
/** Disabled while `route` is null. A 404 is not retried. */
export function useIssue(projectKey: string, route: { repoId: string; number: number } | null)
/** Invalidates every summary of the project on success. */
export function useRequestIssueSync(projectKey: string)
/** Invalidates the project's issue lists and filter options when latestIssueSync(repos) changes after its first value. */
export function useRefreshIssuesOnSync(projectKey: string, repos: IssueSummaryRepo[] | undefined): void
```

- [ ] **Step 1: Write the failing tests** in `web/src/utils/githubIssues.test.ts`

```ts
const A: IssueRepo = { id: 'a', name: 'api', full_name: 'acme/api' }
const B: IssueRepo = { id: 'b', name: 'API', full_name: 'other/API' }
const W: IssueRepo = { id: 'w', name: 'web', full_name: null }
const repo = (over: Partial<IssueSummaryRepo['sync']>, base = A): IssueSummaryRepo =>
  ({ ...base, sync: { status: 'ok', error: null, last_synced_at: '2026-12-10T10:00:00Z', caught_up: true, ...over } })
const UUID = '0193b3a0-0000-7000-8000-000000000001'

describe('issueRef', () => {
  it('uses the catalog name', () => expect(issueRef({ repository: A, number: 214 }, [A, W])).toBe('api#214'))
  it('uses the full name when another repository shares the name, whatever the case', () => {
    expect(issueRef({ repository: A, number: 214 }, [A, B])).toBe('acme/api#214')
    expect(issueRef({ repository: B, number: 3 }, [A, B])).toBe('other/API#3')
  })
  it('falls back to the name when there is no full name', () =>
    expect(issueRef({ repository: W, number: 1 }, [W, { ...W, id: 'x' }])).toBe('web#1'))
  it('does not count the repository itself as a clash', () =>
    expect(issueRef({ repository: A, number: 1 }, [A, { ...A }])).toBe('api#1'))
})

describe('parseIssueRoute', () => {
  it('accepts a UUID and a positive number', () => expect(parseIssueRoute(UUID, '214')).toEqual({ repoId: UUID, number: 214 }))
  it.each([[undefined, '1'], ['#', '1'], ['not-a-uuid', '1'], [UUID, undefined], [UUID, '0'], [UUID, '-1'], [UUID, '1.5'],
    [UUID, '1e3'], [UUID, ' 1'], [UUID, '2147483648'], [UUID, '99999999999999999999']])('rejects %s / %s', (r, n) =>
    expect(parseIssueRoute(r, n)).toBeNull())
  it('accepts the largest number', () => expect(parseIssueRoute(UUID, '2147483647')?.number).toBe(2147483647))
})

describe('issue filter params', () => {
  it('reads the known params and drops the rest', () => {
    const f = issueFilterFromParams(new URLSearchParams(`state=closed&repository=${UUID}&label=bug&assignee=octo&q=%20login%20&x=1`))
    expect(f).toEqual({ state: 'closed', repository: UUID, label: 'bug', assignee: 'octo', q: 'login' })
  })
  it('treats open, an unknown state and a repository that is not a UUID as unset', () => {
    expect(issueFilterFromParams(new URLSearchParams('state=open&repository=1'))).toEqual({})
    expect(issueFilterFromParams(new URLSearchParams('state=bogus'))).toEqual({})
  })
  it('round-trips, omitting defaults', () => {
    expect(issueFilterToParams({ state: 'open', q: '' }).toString()).toBe('')
    const f: IssueFilter = { state: 'all', label: 'good first issue', q: '#12' }
    expect(issueFilterFromParams(issueFilterToParams(f))).toEqual(f)
  })
})

describe('issueSyncLine', () => {
  it('is quiet when every repository is synced', () =>
    expect(issueSyncLine([repo({})])).toEqual({ syncing: false, firstSync: false, lastSyncedAt: '2026-12-10T10:00:00Z', errors: [] }))
  it('reports the oldest sync among healthy repositories', () => {
    const line = issueSyncLine([repo({ last_synced_at: '2026-12-10T10:00:00Z' }), repo({ last_synced_at: '2026-12-10T09:00:00Z' }, W)])
    expect(line.lastSyncedAt).toBe('2026-12-10T09:00:00Z')
  })
  it('marks syncing and a first sync', () => {
    expect(issueSyncLine([repo({ status: 'syncing' })]).syncing).toBe(true)
    expect(issueSyncLine([repo({ status: 'pending', caught_up: false, last_synced_at: null })])).toMatchObject({ syncing: true, firstSync: true, lastSyncedAt: null })
    expect(issueSyncLine([repo({ status: 'ok', caught_up: false })]).firstSync).toBe(true)
  })
  it('lists failing repositories with their error key, and does not call a failed backfill a first sync', () => {
    const line = issueSyncLine([repo({ status: 'error', error: 'repo_issues_forbidden', caught_up: false, last_synced_at: null })])
    expect(line.errors.map((e) => e.key)).toEqual(['errors.repo_issues_forbidden'])
    expect(line.firstSync).toBe(false)
    expect(line.lastSyncedAt).toBeNull()
    expect(issueSyncLine([repo({ status: 'error', error: null })]).errors[0].key).toBe('issues.sync.failed')
  })
  it('is empty for no repositories', () =>
    expect(issueSyncLine([])).toEqual({ syncing: false, firstSync: false, lastSyncedAt: null, errors: [] }))
})

describe('issueSummaryPollMs and latestIssueSync', () => {
  it('polls fast while syncing, slower during a first sync, slowly otherwise', () => {
    expect(issueSummaryPollMs([repo({ status: 'pending' })])).toBe(5000)
    expect(issueSummaryPollMs([repo({ caught_up: false })])).toBe(15000)
    expect(issueSummaryPollMs([repo({})])).toBe(60000)
    expect(issueSummaryPollMs([repo({ status: 'error', caught_up: false })])).toBe(60000)
  })
  it('returns the newest sync, or an empty string', () => {
    expect(latestIssueSync([repo({ last_synced_at: '2026-12-10T09:00:00Z' }), repo({ last_synced_at: '2026-12-10T10:00:00Z' })])).toBe('2026-12-10T10:00:00Z')
    expect(latestIssueSync([repo({ last_synced_at: null })])).toBe('')
  })
})

describe('labelChipStyle', () => {
  it('picks white text on a dark colour and black on a light one', () => {
    expect(labelChipStyle('d73a4a')).toEqual({ backgroundColor: '#d73a4a', color: '#ffffff' })
    expect(labelChipStyle('FFFFFF')).toEqual({ backgroundColor: '#FFFFFF', color: '#000000' })
  })
  it.each(['', 'red', 'd73a4', 'd73a4a0', '#d73a4a', 'd73a4a;background:url(x)', 'zzzzzz'])('refuses %s', (c) =>
    expect(labelChipStyle(c)).toBeNull())
})

describe('safeLinkHref and safeImageSrc', () => {
  it('pass absolute web URLs', () => {
    expect(safeLinkHref('https://example.com/a')).toBe('https://example.com/a')
    expect(safeLinkHref('HTTP://example.com')).toBe('HTTP://example.com')
    expect(safeImageSrc('https://example.com/a.png')).toBe('https://example.com/a.png')
  })
  it.each([undefined, '', '/api/v1/auth/me', 'api/v1/x', '//evil.example/x', 'javascript:alert(1)', 'data:text/html,x',
    ' https://example.com', 'mailto:a@b.c', '#anchor'])('refuse %s', (u) => {
    expect(safeLinkHref(u)).toBeNull()
    expect(safeImageSrc(u)).toBeNull()
  })
  it('refuses a plain-http image', () => expect(safeImageSrc('http://example.com/a.png')).toBeNull())
})

describe('issuePagePath and issueStateKey', () => {
  it('builds the page path', () => expect(issuePagePath('/d/projects/TF', UUID, 7)).toBe(`/d/projects/TF/issues/${UUID}/7`))
  it('names the state', () => {
    expect(issueStateKey({ state: 'open', state_reason: null })).toBe('issues.state.open')
    expect(issueStateKey({ state: 'closed', state_reason: 'completed' })).toBe('issues.state.closed')
    expect(issueStateKey({ state: 'closed', state_reason: 'not_planned' })).toBe('issues.state.notPlanned')
  })
})
```

- [ ] **Step 2: Run them** (`cd web && npx vitest run src/utils/githubIssues.test.ts`). Expected: FAIL, the module does not exist.

- [ ] **Step 3: Write `web/src/api/githubIssues.ts` and `web/src/utils/githubIssues.ts`** to the signatures above. `listIssues` sends `state`, `repository`, `label`, `assignee`, `q` and `cursor` only when set, and returns the whole body (`data` and `meta`); the others return `res.data.data`.

- [ ] **Step 4: Run the tests.** Expected: PASS.

- [ ] **Step 5: Write `web/src/hooks/useGitHubIssues.ts`** to the signatures above. `useIssueList` is `useInfiniteQuery` with `initialPageParam: ''` and `getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined)`. `useIssue` sets `retry` to refuse a 404 (`isAxiosError(err) && err.response?.status === 404`) and otherwise retry once. `useRefreshIssuesOnSync` does nothing while `repos` is undefined, remembers `latestIssueSync(repos)` in a ref the first time `repos` is defined, and on any later different value invalidates `issueKeys.lists(projectKey)` and every `filters` key of the project, then remembers the new value.

- [ ] **Step 6: Lint and typecheck** (`cd web && npm run lint && npm run typecheck`). Expected: clean. Unused exports are fine: Tasks 3 and 5 consume them.

- [ ] **Step 7: Commit**

```bash
git add web/src/api/githubIssues.ts web/src/hooks/useGitHubIssues.ts web/src/utils/githubIssues.ts web/src/utils/githubIssues.test.ts
git commit -m "[ADEVT-12] Web: the issue API module, hooks and pure helpers"
```

---

### Task 3: The Issues page (list)

**Files:**
- Create: `web/src/pages/GitHubIssuesPage.tsx`
- Create: `web/src/components/issues/IssueBits.tsx` (`IssueStateBadge`, `IssueLabelChips`, `IssueUsers`, `IssueTime`)
- Create: `web/src/components/issues/IssueFilters.tsx`, `web/src/components/issues/IssueSyncLine.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx` (one route)
- Modify: all nine `web/src/i18n/*.json`
- Create: `test/e2e/tests/projects/github-issues-page.spec.ts`

**Interfaces:**
- Consumes: everything Task 2 produces.
- Produces: the route `issues` under `ProjectDetailPage`, rendering `GitHubIssuesPage`; the components in `IssueBits.tsx`, which Task 5 reuses:

```tsx
export function IssueStateBadge({ issue }: { issue: Pick<GitHubIssue, 'state' | 'state_reason'> })
export function IssueLabelChips({ labels }: { labels: IssueLabel[] })   // labelChipStyle, or a gray chip when it returns null
export function IssueUsers({ users }: { users: IssueUser[] })           // <Avatar size="xs"> per user, avatarUrl only when safeImageSrc passes it
export function IssueTime({ iso }: { iso: string })                     // relative time with the absolute time in a styled tooltip; model: MemoryTime
```

**Strings** (English values; add to all nine files):

| Key | English |
|---|---|
| `issues.title` | Issues |
| `issues.search` | Search issues |
| `issues.state.open` | Open |
| `issues.state.closed` | Closed |
| `issues.state.notPlanned` | Closed as not planned |
| `issues.filter.all` | All |
| `issues.filter.repository` | Repository |
| `issues.filter.anyRepository` | All repositories |
| `issues.filter.label` | Label |
| `issues.filter.anyLabel` | Any label |
| `issues.filter.assignee` | Assignee |
| `issues.filter.anyAssignee` | Any assignee |
| `issues.sync.synced` | Synced {{time}} |
| `issues.sync.now` | Sync now |
| `issues.sync.inProgress` | Syncing… |
| `issues.sync.firstSync` | First sync in progress. Issues appear as they are copied. |
| `issues.sync.repoError` | {{repo}}: {{error}} |
| `issues.sync.failed` | The last sync failed. |
| `issues.sync.requestFailed` | Could not request a sync. |
| `issues.column.issue` | Issue |
| `issues.column.state` | State |
| `issues.column.assignees` | Assignees |
| `issues.column.comments` | Comments |
| `issues.column.updated` | Updated |
| `issues.empty.noRepository` | This project has no GitHub repository, so there are no issues to show. |
| `issues.empty.manage` | Manage repositories |
| `issues.empty.noMatch` | No issues match these filters. |
| `issues.loadFailed` | Could not load the issues. |

**Layout** (root `<div className="space-y-4">`):

1. **Title row**, the root's first child: `sticky-page-header flex items-center gap-4`, an `<h2>` with `issues.title`, then a search `Input` with `aria-label={t('issues.search')}`, debounced 300 ms (`useDebounce`) into the `q` param.
2. **Filter row:** three buttons with `aria-pressed` for the state, each `<label> <span>{count}</span>`: `issues.state.open` with `counts.open`, `issues.state.closed` with `counts.closed`, and `issues.filter.all` with no count. Then `Select`s with `aria-label`s `issues.filter.repository` (only when the summary lists more than one repository), `issues.filter.label` and `issues.filter.assignee`, each with its "any" option first. The label and assignee options come from `useIssueFilterOptions(projectKey, filter.repository)`, sorted by name; a value in the URL that the options lack stays selectable (add it as an option).
3. **Sync line** (`IssueSyncLine`, hidden when the summary lists no repository): `issues.sync.synced` with `formatRelativeTime(line.lastSyncedAt)` when there is one; `issues.sync.inProgress` while `line.syncing`; `issues.sync.firstSync` while `line.firstSync`; one `role="alert"` line per `line.errors` entry as `issues.sync.repoError` (the repository's name, the translated `key`); and a secondary `Button` `issues.sync.now`, disabled while its mutation is pending or `line.syncing`. The click is `await sync.mutateAsync()` in a try/catch that shows `getLocalizedError(err, t, 'issues.sync.requestFailed')` beside the button.
4. **Body**, by state, with the page component always mounted:
   - the summary lists no repository: a dashed empty box with `issues.empty.noRepository` and, for a project owner or admin or a system admin (the `canManage` test of `web/src/pages/ProjectRepositoriesPage.tsx`), a link `issues.empty.manage` to `p(`/projects/${projectKey}/settings?tab=repositories`)`;
   - the list is loading: a `Spinner`;
   - the list failed: `<p role="alert">` with `getLocalizedError(error, t, 'issues.loadFailed')`;
   - the list is empty: the dashed box with `issues.empty.noMatch`;
   - else a `DataTable` and, while `hasNextPage`, a secondary `Button` `common.loadMore` that calls `fetchNextPage` and is disabled while `isFetchingNextPage`.

**Filters live in the URL** (`useSearchParams`, `issueFilterFromParams`, `issueFilterToParams`, `replace: true` on change). The summary query takes the filter without `state`, so its counts stay put when the state toggles. Call `useRefreshIssuesOnSync(projectKey, summary?.repositories)`.

**Columns** (`DataTable`; the row's `onRowClick` navigates to `issuePagePath`):

| Key | Header | Width | Content |
|---|---|---|---|
| `issue` | `issues.column.issue` | flexible | one `truncate` line: `issueRef(...)` in gray, the title as a `<Link>` to `issuePagePath(p(`/projects/${projectKey}`), repository.id, number)` (its accessible name is the title alone; stop the click from bubbling to the row), then `IssueLabelChips` |
| `state` | `issues.column.state` | `w-28` | `IssueStateBadge` |
| `assignees` | `issues.column.assignees` | `w-28`, `hiddenOnMobile` | `IssueUsers` |
| `comments` | `issues.column.comments` | `w-28`, `hiddenOnMobile` | `comment_count` |
| `updated` | `issues.column.updated` | `w-28`, `hiddenOnMobile` | `IssueTime` of `updated_at` |

The fixed columns sum to 448px, which leaves the title about 500px at 1280px with the sidebar open (`docs/claude/datatable-column-widths.md`).

- [ ] **Step 1: Write the failing spec** `test/e2e/tests/projects/github-issues-page.spec.ts`

Copy `waitForPageReady` from `test/e2e/tests/navigation/sidebar.spec.ts`. One helper sets up a synced repository and removes it afterwards:

```ts
// Creates weaver-e2e/issues-<id> (the GitHub stub serves #1 open with label bug, assignee octo and
// comments First and Second; #2 closed with comment Late; #3 a pull request), assigns it to the
// project, and waits until the copy has caught up and #2's thread has been reconciled.
async function withSyncedIssues(
  request: APIRequestContext, token: string, projectKey: string,
  run: (repo: { id: string; name: string }) => Promise<void>,
): Promise<void>
```

It polls `GET …/issues/summary` until the repository's `sync.caught_up` is true and its status is `ok`, then `GET …/issues/<id>/2` until its comments are `['Late']` (30 s each), and deletes the repository in `finally` with `api.deleteNamespaceRepository(request, getAdminToken(), 'default', id)`.

Tests, in `test.describe('GitHub issues page')`:

```ts
test('lists open issues; Closed and All show the rest, never the pull request', async ({ page, request, testUser, testProject }) => {
  await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
    // The API's list response, not the page's own document, whose address ends the same way.
    const listed = page.waitForResponse((r) => /\/api\/v1\/[^/]+\/projects\/[^/]+\/issues(\?|$)/.test(r.url()));
    await page.goto(`/d/projects/${testProject.key}/issues`);
    await waitForPageReady(page);
    await listed;
    await expect(page.getByRole('heading', { name: 'Issues', exact: true })).toBeVisible();
    const row = page.getByRole('row').filter({ hasText: 'Login returns 500 on expired token' });
    await expect(row).toContainText(`${repo.name}#1`);
    await expect(row).toContainText('bug');
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);

    await page.getByRole('button', { name: /^Closed/ }).click();
    await expect(page).toHaveURL(/state=closed/);
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toHaveCount(0);

    await page.getByRole('button', { name: 'All', exact: true }).click();
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
    await expect(page.getByText('Fix login')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Open/ })).toContainText('1');
    await expect(page.getByRole('button', { name: /^Closed/ })).toContainText('1');
  });
});

test('search and the label and assignee filters narrow the list and survive a reload', async ({ page, request, testUser, testProject }) => {
  await withSyncedIssues(request, testUser.token, testProject.key, async () => {
    await page.goto(`/d/projects/${testProject.key}/issues?state=all`);
    await waitForPageReady(page);
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();

    await page.getByRole('textbox', { name: 'Search issues', exact: true }).fill('expired');
    await expect(page).toHaveURL(/q=expired/);
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();

    await page.getByRole('textbox', { name: 'Search issues', exact: true }).fill('');
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
    await page.getByRole('combobox', { name: 'Label', exact: true }).selectOption('bug');
    await expect(page).toHaveURL(/label=bug/);
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);

    await page.reload();
    await waitForPageReady(page);
    await expect(page.getByRole('combobox', { name: 'Label', exact: true })).toHaveValue('bug');
    await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();

    await page.getByRole('combobox', { name: 'Label', exact: true }).selectOption('');
    await page.getByRole('combobox', { name: 'Assignee', exact: true }).selectOption('octo');
    await expect(page).toHaveURL(/assignee=octo/);
    await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
  });
});

test('the sync line shows the last sync, and Sync now asks the API', async ({ page, request, testUser, testProject }) => {
  await withSyncedIssues(request, testUser.token, testProject.key, async () => {
    await page.goto(`/d/projects/${testProject.key}/issues`);
    await waitForPageReady(page);
    await expect(page.getByText(/^Synced /)).toBeVisible();
    const asked = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/issues/sync`) && r.request().method() === 'POST');
    await page.getByRole('button', { name: 'Sync now', exact: true }).click();
    expect((await asked).status()).toBe(202);
  });
});

test('a project with no GitHub repository gets the empty state and a way to add one', async ({ page, testProject }) => {
  const summary = page.waitForResponse((r) => r.url().includes(`/projects/${testProject.key}/issues/summary`));
  await page.goto(`/d/projects/${testProject.key}/issues`);
  await waitForPageReady(page);
  await summary;
  await expect(page.getByText('This project has no GitHub repository, so there are no issues to show.')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Manage repositories', exact: true })).toHaveAttribute(
    'href', `/d/projects/${testProject.key}/settings?tab=repositories`);
  await expect(page.getByRole('button', { name: 'Sync now', exact: true })).toHaveCount(0);
});

test('at 1280px the title is not cut', async ({ page, request, testUser, testProject }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await withSyncedIssues(request, testUser.token, testProject.key, async () => {
    await page.goto(`/d/projects/${testProject.key}/issues`);
    await waitForPageReady(page);
    const title = page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true });
    await expect(title).toBeInViewport({ ratio: 1 });
    // Not cut either way: the link ends inside its cell, and has no hidden overflow of its own.
    const cell = page.getByRole('cell').filter({ has: title });
    const t = (await title.boundingBox())!;
    const c = (await cell.boundingBox())!;
    expect(t.x + t.width).toBeLessThanOrEqual(c.x + c.width);
    expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  });
});
```

- [ ] **Step 2: Run the spec in the Docker stack.** Expected: every test FAILS (the route renders nothing: the heading is never visible).

- [ ] **Step 3: Add the strings** to all nine locale files, and run `cd web && npx vitest run src/i18n/i18n.test.ts`. Expected: PASS.

- [ ] **Step 4: Build `IssueBits.tsx`, `IssueFilters.tsx`, `IssueSyncLine.tsx` and `GitHubIssuesPage.tsx`** to the layout, columns and props above, and add `<Route path="issues" element={<GitHubIssuesPage />} />` after the `milestones/:milestoneId` route in `ProjectDetailPage.tsx`. `IssueStateBadge` uses `Badge` (`green` for open, `indigo` for closed, `gray` for not planned) with `t(issueStateKey(issue))`.

- [ ] **Step 5: Lint and typecheck** (`cd web && npm run lint && npm run typecheck`). Expected: clean.

- [ ] **Step 6: Rebuild `web` and `playwright` and run the spec.** Expected: all five tests PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src/pages/GitHubIssuesPage.tsx web/src/components/issues web/src/pages/ProjectDetailPage.tsx web/src/i18n test/e2e/tests/projects/github-issues-page.spec.ts
git commit -m "[ADEVT-12] Web: the project Issues page lists, filters and searches the copied issues"
```

---

### Task 4: Navigation

**Files:**
- Modify: `web/src/utils/scope.ts`, `web/src/utils/scope.test.ts`
- Modify: `web/src/utils/sidebarNav.ts`, `web/src/utils/sidebarNav.test.ts`
- Modify: `web/src/utils/navigationCatalog.test.ts`
- Modify: all nine `web/src/i18n/*.json` (`sidebar.issues`: "Issues")
- Modify: `test/e2e/tests/navigation/sidebar.spec.ts`, `test/e2e/tests/navigation/sticky-chrome.spec.ts`, `test/e2e/tests/projects/github-issues-page.spec.ts`

**Interfaces:**
- Consumes: Task 3's route.
- Produces: `ScopePage` gains `'issues'`; the sidebar and the Cmd/Ctrl+K palette list **Issues** between Milestones and Repositories for a project, greyed out under Project = All.

- [ ] **Step 1: Update the unit tests first**

- `sidebarNav.test.ts`: `ALL_PAGES` gains `'[sidebar.issues]'` after `'[sidebar.milestones]'`; the project paths gain `/personal/projects/ADEVT/issues` in the same place and the `end` list one more `false`; Agents moves to index 5 in the loom test; the disabled pages under All become `['overview', 'issues', 'queues', 'workflows', 'settings']`, and the enabled paths under All stay `['/d/items', '/d/milestones', '/d/repositories']`.
- `navigationCatalog.test.ts`: both project label lists gain `'sidebar.issues'` after `'sidebar.milestones'`; the Repositories target moves to `scope[4]` and Agents to `scope[5]`; the All-projects test also expects `labels(scope)` not to contain `'sidebar.issues'`.
- `scope.test.ts`: `scopePath` gives `/personal/projects/ADEVT/issues` for the project and `null` for `GLOBAL_SCOPE` and the namespace; `pageFromPath('/d/projects/TF/issues/0193b3a0-0000-7000-8000-000000000001/7')` is `'issues'`; `scopeTarget` of a namespace-level scope with page `'issues'` is that scope's Items path.

- [ ] **Step 2: Run them** (`cd web && npx vitest run src/utils/sidebarNav.test.ts src/utils/navigationCatalog.test.ts src/utils/scope.test.ts`). Expected: FAIL (typecheck or assertion: no `issues` page).

- [ ] **Step 3: Implement**

- `scope.ts`: add `'issues'` to `ScopePage` and to `PROJECT_PAGES` after `'milestones'`. Not to `GLOBAL_PAGES`.
- `sidebarNav.ts`: `{ page: 'issues', labelKey: 'sidebar.issues', icon: CircleDot, end: false }` in `SCOPED_PAGES` after Milestones (`CircleDot` from `lucide-react`), and `'issues'` in `PROJECT_ONLY_PAGES`.
- `sidebar.issues` in all nine locale files.

- [ ] **Step 4: Run the unit tests and the i18n suite.** Expected: PASS.

- [ ] **Step 5: Update the E2E specs**

- `sidebar.spec.ts`: the list of linked project pages gains `'Issues'` after `'Milestones'`.
- `sticky-chrome.spec.ts`: `projectPages` gains `{ path: 'issues', title: 'Issues' }` after Milestones.
- `github-issues-page.spec.ts` gains:

```ts
test('the sidebar opens Issues', async ({ page, testProject }) => {
  await page.goto(`/d/projects/${testProject.key}/items`);
  await waitForPageReady(page);
  await page.locator('nav.hidden.sm\\:block').getByRole('link', { name: 'Issues', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/issues$`));
  await expect(page.getByRole('heading', { name: 'Issues', exact: true })).toBeVisible();
});
```

  and `a customer and a stranger cannot read the project's issues`, built like `a customer and a stranger cannot see the repository` in `test/e2e/tests/projects/repo-code.spec.ts` (create both users, add the customer with `api.addMember(..., 'customer')`, sign each in the same way): inside `withSyncedIssues`, each of `GET …/issues`, `…/issues/summary`, `…/issues/filters` and `…/issues/<repo id>/1` answers 404 for both. The customer's sidebar and routes need no new test: `scopedNavItems` gives a customer only Support (pinned in `sidebarNav.test.ts`), and `ProjectDetailPage` sends every other customer route to Support.

- [ ] **Step 6: Lint, typecheck, rebuild `web` and `playwright`, and run** `github-issues-page.spec.ts`, `sidebar.spec.ts` and `sticky-chrome.spec.ts`. Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src/utils/scope.ts web/src/utils/scope.test.ts web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/utils/navigationCatalog.test.ts web/src/i18n test/e2e/tests/navigation/sidebar.spec.ts test/e2e/tests/navigation/sticky-chrome.spec.ts test/e2e/tests/projects/github-issues-page.spec.ts
git commit -m "[ADEVT-12] Web: Issues in the project sidebar and the command palette"
```

---

### Task 5: The issue page

**Files:**
- Create: `web/src/components/issues/IssueMarkdown.tsx`
- Create: `web/src/pages/GitHubIssuePage.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx` (one route)
- Modify: all nine `web/src/i18n/*.json`
- Modify: `test/e2e/stubs/github/server.mjs`, `test/e2e/tests/projects/github-issues-page.spec.ts`

**Interfaces:**
- Consumes: Task 2's `useIssue`, `useIssueSummary`, `parseIssueRoute`, `issueRef`, `safeLinkHref`, `safeImageSrc`; Task 3's `IssueBits`.
- Produces: the route `issues/:repoId/:number`; `export function IssueMarkdown({ content }: { content: string })`, the only renderer of issue bodies and comments. Plans 3 and 5 add to this page.

**Strings:**

| Key | English |
|---|---|
| `issues.back` | Back to issues |
| `issues.notFound` | Issue not found. |
| `issues.openOnGitHub` | Open on GitHub |
| `issues.readOnly` | A read-only copy. Reply or edit on GitHub. |
| `issues.opened` | Opened {{time}} by {{author}} |
| `issues.updated` | Updated {{time}} |
| `issues.deletedUser` | Deleted user |
| `issues.labels` | Labels |
| `issues.assignees` | Assignees |
| `issues.noAssignees` | No one assigned |
| `issues.milestone` | Milestone |
| `issues.noBody` | No description. |
| `issues.commentCount_one` | {{count}} comment |
| `issues.commentCount_other` | {{count}} comments |
| `issues.noComments` | No comments. |

**`IssueMarkdown`** (model: `web/src/components/repositories/code/RepoMarkdown.tsx`): `<ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml components={components}>` inside `<div className="prose prose-sm dark:prose-invert max-w-none text-gray-900 dark:text-gray-100 break-words">`, with two overrides and no others (so a `mermaid` block stays a code block):

- `a`: when `safeLinkHref(href)` passes, `<a href target="_blank" rel="noopener noreferrer nofollow">`; otherwise the children in a `<span>`.
- `img`: when `safeImageSrc(src)` passes, `<img src alt loading="lazy" referrerPolicy="no-referrer" className="max-w-full" />`; otherwise the alt text in an italic gray `<span>`.

**`GitHubIssuePage`** (root `<div className="max-w-4xl mx-auto space-y-6">`; one component, mounted in every state):

- `const route = parseIssueRoute(repoId, number)`; `useIssue(projectKey, route)`; `useIssueSummary(projectKey, {}, { poll: false })` for `issueRef` only (fall back to `[issue.repository]` until it loads).
- A back link (`issues.back`) to `p(`/projects/${projectKey}/issues`)`, always shown.
- `route` is null, or the query's error is a 404: `<p>` with `issues.notFound`. Any other error: `<p role="alert">` with `getLocalizedError(error, t, 'issues.loadFailed')`. Loading: a `Spinner`.
- Loaded:
  - the reference (`issueRef`) in gray, `IssueStateBadge`, and, when `safeLinkHref(issue.html_url)` passes, the link `issues.openOnGitHub` (`target="_blank"`, `rel="noopener noreferrer"`, an `ExternalLink` icon);
  - `<h1>` with the title as plain text;
  - `issues.opened` (`formatRelativeTime(created_at)`; the author's login, or `issues.deletedUser` when it is empty) and `issues.updated`;
  - `issues.readOnly` in small gray text;
  - a definition list: `issues.labels` (`IssueLabelChips`, omitted when there are none), `issues.assignees` (`IssueUsers` with logins, or `issues.noAssignees`), `issues.milestone` (omitted when null);
  - the body in a bordered card: `IssueMarkdown`, or `issues.noBody` when it is blank;
  - `<h2>` with `t('issues.commentCount', { count: comments.length })`, then each comment as an `<article>` (avatar, login or `issues.deletedUser`, `IssueTime` of `created_at`, `IssueMarkdown` of the body), or `issues.noComments`.

- [ ] **Step 1: Give the stub's issue #1 a body that probes the renderer**

In `server.mjs`, `issueJSON` uses `i.body ?? \`Body of #${i.number}\``, and `ISSUES[0]` gains:

```js
body: [
  'Steps to reproduce:',
  '',
  '1. Sign in',
  '2. Wait for the token to expire',
  '',
  '**Expected:** a redirect to the login page.',
  '',
  'See [the docs](https://example.com/docs) and [a local path](/api/v1/issue-body-probe?kind=link).',
  '',
  '![probe image](/api/v1/issue-body-probe?kind=image)',
  '',
  '<img src="/api/v1/issue-body-probe?kind=html" alt="html probe">',
  '',
  '[click me](javascript:alert(1))',
].join('\n'),
```

- [ ] **Step 2: Add the failing tests** to `github-issues-page.spec.ts`

```ts
test('an issue page shows the issue, its thread and a link to GitHub', async ({ page, request, testUser, testProject }) => {
  await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
    await page.goto(`/d/projects/${testProject.key}/issues`);
    await waitForPageReady(page);
    await page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/issues/${repo.id}/1$`));
    await expect(page.getByRole('heading', { level: 1, name: 'Login returns 500 on expired token' })).toBeVisible();
    await expect(page.getByText(`${repo.name}#1`, { exact: true })).toBeVisible();
    await expect(page.getByText('Open', { exact: true })).toBeVisible();
    const gh = page.getByRole('link', { name: 'Open on GitHub', exact: true });
    await expect(gh).toHaveAttribute('href', `https://github.com/weaver-e2e/${repo.name}/issues/1`);
    await expect(gh).toHaveAttribute('target', '_blank');
    await expect(page.getByRole('listitem').filter({ hasText: 'Wait for the token to expire' })).toBeVisible();
    await expect(page.locator('strong', { hasText: 'Expected:' })).toBeVisible();
    await expect(page.getByText('A read-only copy. Reply or edit on GitHub.')).toBeVisible();
    await expect(page.getByRole('heading', { level: 2, name: '2 comments' })).toBeVisible();
    await expect(page.getByRole('article')).toHaveText([/First/, /Second/]);

    await page.getByRole('link', { name: 'Back to issues', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/issues$`));

    await page.goto(`/d/projects/${testProject.key}/issues/${repo.id}/2`);
    await expect(page.getByRole('heading', { level: 1, name: 'Dark mode toggle' })).toBeVisible();
    await expect(page.getByText('Closed', { exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { level: 2, name: '1 comment', exact: true })).toBeVisible();
    await expect(page.getByRole('article')).toHaveText([/Late/]);
  });
});

test("issue text can't use the reader's login or run script", async ({ page, request, testUser, testProject }) => {
  await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
    const probes: string[] = [];
    page.on('request', (r) => { if (r.url().includes('issue-body-probe')) probes.push(r.url()); });
    page.on('dialog', (d) => { probes.push(`dialog: ${d.message()}`); void d.dismiss(); });
    await page.goto(`/d/projects/${testProject.key}/issues/${repo.id}/1`);
    await expect(page.getByRole('listitem').filter({ hasText: 'Wait for the token to expire' })).toBeVisible();

    const docs = page.getByRole('link', { name: 'the docs', exact: true });
    await expect(docs).toHaveAttribute('href', 'https://example.com/docs');
    await expect(docs).toHaveAttribute('rel', /noopener/);
    await expect(docs).toHaveAttribute('target', '_blank');
    await expect(page.getByText('a local path')).toBeVisible();
    await expect(page.getByRole('link', { name: 'a local path' })).toHaveCount(0);
    await expect(page.getByText('probe image')).toBeVisible();
    await expect(page.getByText('click me')).toBeVisible();
    await page.getByText('click me').click();

    await page.waitForTimeout(2000); // a stray fetch starts just after the body shows
    await expect(page.locator('img[alt="probe image"], img[alt="html probe"]')).toHaveCount(0);
    await expect(page.locator('a[href^="javascript:"], a[href^="/api/"]')).toHaveCount(0);
    expect(probes).toEqual([]);
  });
});

test('an unknown issue and a malformed address show not found', async ({ page, request, testUser, testProject }) => {
  await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
    const missing = page.waitForResponse((r) => r.url().includes('/api/v1/') && r.url().endsWith(`/issues/${repo.id}/999`));
    await page.goto(`/d/projects/${testProject.key}/issues/${repo.id}/999`);
    expect((await missing).status()).toBe(404);
    await expect(page.getByText('Issue not found.')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Back to issues', exact: true })).toBeVisible();

    const asked: string[] = [];
    page.on('request', (r) => { if (r.url().includes('/issues/not-a-uuid')) asked.push(r.url()); });
    await page.goto(`/d/projects/${testProject.key}/issues/not-a-uuid/1`);
    await expect(page.getByText('Issue not found.')).toBeVisible();
    await page.waitForTimeout(2000);
    expect(asked.filter((u) => u.includes('/api/'))).toEqual([]);
  });
});
```

- [ ] **Step 3: Restart `github-stub`, rebuild `playwright`, and run the spec.** Expected: the three new tests FAIL (no route); Task 3's and Task 4's tests still PASS with the new body.

- [ ] **Step 4: Add the strings** to all nine locale files; run the i18n suite. Expected: PASS.

- [ ] **Step 5: See the hostile-text test fail against the bug.** Build `GitHubIssuePage` and the route, but render the body and comments for now with the shared components, as an item description does: `<Markdown remarkPlugins={[remarkGfm]} components={markdownComponents}>`. Rebuild `web`, run `issue text can't use the reader's login or run script`. Expected: FAIL, with `probes` holding the `kind=image` request (the shared `AuthImage` fetched it). Record the failure text in your report. A test that passes here pins nothing: fix the test before going on.

- [ ] **Step 6: Write `IssueMarkdown`** and use it for the body and every comment. Remove the `markdownComponents` import from the page.

- [ ] **Step 7: Lint, typecheck, rebuild `web`, run the whole spec.** Expected: every test PASSES.

- [ ] **Step 8: Run plan 1's API spec** (`tests/projects/github-issues.spec.ts`) against the changed stub. Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add web/src/components/issues/IssueMarkdown.tsx web/src/pages/GitHubIssuePage.tsx web/src/pages/ProjectDetailPage.tsx web/src/i18n test/e2e/stubs/github/server.mjs test/e2e/tests/projects/github-issues-page.spec.ts
git commit -m "[ADEVT-12] Web: the issue page shows an issue and its thread, with third-party text rendered safely"
```

---

### Task 6: The Integrations note, the rule and the docs

**Files:**
- Modify: `web/src/components/githubApp/GitHubAppCard.tsx`, all nine `web/src/i18n/*.json`
- Modify: `test/e2e/tests/admin/github-app.spec.ts`
- Modify: `web/CLAUDE.md`, `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`

**Interfaces:**
- Consumes: the test name `issue text can't use the reader's login or run script` from Task 5.

- [ ] **Step 1: Add a failing assertion** to the test in `github-app.spec.ts` that opens System Settings → Integrations and sees the GitHub App card: `await expect(page.getByText('To copy the issues of private repositories, the App also needs the repository permission "Issues: Read-only". After you add it on GitHub, each installation must accept the new permission.')).toBeVisible();`

- [ ] **Step 2: Run that spec** (project `admin`: `--project=setup`, then `--project=admin --no-deps tests/admin/github-app.spec.ts`). Expected: FAIL on the new assertion.

- [ ] **Step 3: Add `githubApp.issuesPermission`** with exactly that English text to all nine locale files, and render it in `GitHubAppCard.tsx` as a second paragraph under `githubApp.description`, with the same classes. It shows whether or not the App is configured.

- [ ] **Step 4: Rebuild `web`, run the spec and the i18n suite.** Expected: PASS.

- [ ] **Step 5: Add the rule to `web/CLAUDE.md`**, under "Components and feedback", as one line in the file's rule shape:

> **Render a GitHub issue's body and comments only through `IssueMarkdown` (`web/src/components/issues/IssueMarkdown.tsx`), and its title, labels and logins as plain text; never through `markdownComponents` or `getMarkdownComponents` (`web/src/components/ui/markdownComponents.tsx`).** Issue text is written by third parties, on a public repository by anyone, and the shared components fetch any `/api/v1/…` image or link with the reader's login token and render `mermaid` blocks. **Enforced** for the issue page by `issue text can't use the reader's login or run script` in `test/e2e/tests/projects/github-issues-page.spec.ts`; **Convention** for a new place that shows issue text — a request made with the reader's login because a stranger wrote an image link.

Check the budget first with `cd tools && go run ./claudemd -root .. -v`.

- [ ] **Step 6: Update `docs/ARCHITECTURE.md`**, in the "GitHub issues" section: `GET /issues/filters` (the labels and assignees of the project's copied issues, most used first, at most 200 each); the two pages (`GitHubIssuesPage` and `GitHubIssuePage` under `ProjectDetailPage`, project-only, hidden from customers); that filters live in the URL; that the summary is polled (5 s while a repository syncs, 15 s during a first sync, else 60 s) and a finished sync refetches the list; the `<name>#<number>` rule with the full-name fallback; and `IssueMarkdown`.

- [ ] **Step 7: Update `RELEASE_NOTES.md`**: extend the "GitHub issue copy" entry with the Issues page (list, filters, search, "Sync now"), the issue page, and the note on System Settings → Integrations.

- [ ] **Step 8: Run `make lint-docs`.** Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add web/src/components/githubApp/GitHubAppCard.tsx web/src/i18n test/e2e/tests/admin/github-app.spec.ts web/CLAUDE.md docs/ARCHITECTURE.md RELEASE_NOTES.md
git commit -m "[ADEVT-12] Docs: the Issues pages, the Integrations note and the rule for issue text"
```
