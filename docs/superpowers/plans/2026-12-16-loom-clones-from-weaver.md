# Loom Clones From Weaver (Weaver's Half) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver asks loom to give each newly connected repository a workspace cloned from Weaver, lets a namespace owner or admin move an existing workspace's `origin` onto Weaver or back, and shows where each workspace pushes.

**Architecture:** A new `LoomWorkspaceService` owns the three routes and the worker task `loom.workspaces`; it talks to loom through two new client calls and keeps each repository's set-up state in a new table. `SourceRepoService` asks for a set-up when a repository is created and drops it when the workspace is set by hand. The edit dialog gains a state panel that reads the new route.

**Tech Stack:** Go (chi, database/sql, zerolog), Postgres migrations, React with TanStack Query and i18next, Playwright E2E against the dependency-free loom stub.

**Spec:** `docs/superpowers/specs/2026-12-16-loom-clones-from-weaver-design.md`, sections 7 to 10, and section 3 (the contract with loom). Loom's half (sections 1, 2, 4, 5, 6) is ADEVT-1552 in loom's repository and is not in this plan.

## Global Constraints

- **The contract with loom is section 3 of the spec, verbatim.** Routes `PUT /api/v1/weaver/repositories/{repo}/workspace` (body `{"retry": bool}`, answer `{state, workspace, origin, error}`, `state` one of `ready`, `cloning`, `failed`) and `PUT /api/v1/weaver/repositories/{repo}/origin` (body `{"workspace", "target"}`, `target` `weaver` or `github`, answer `{origin, warning}`); `GET /api/v1/workspaces` entries carry `origin: {kind, repository_id}`, `kind` one of `weaver`, `other`, `none`, `unknown`. If a task needs the contract to differ, stop and report: ADEVT-1552 builds the other side.
- **A loom 404 or 405 on either new route is an older loom**, mapped to `loom_workspace_setup_unsupported`. It ends or changes no `loom_sessions` row and never becomes a 500 (`loomError` does not map `loom.ErrNotFound`).
- **A workspace entry without `origin` is an older loom**: its origin is `unknown`.
- **Access to the three Weaver routes is namespace owner or admin** (`resolveNamespace` with `model.NamespaceRoleOwner, model.NamespaceRoleAdmin`), the rule for setting `loom_workspace`.
- **A workspace set by hand is never overwritten**, and setting or clearing `loom_workspace` by hand drops the repository's set-up state.
- **Nothing is set up for a repository created while loom is not configured, or that exists before the migration.**
- **Error keys are new, stable snake_case, and each gets `errors.<key>` in all nine files** `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`. Edit locale files line by line; never reserialize one.
- **Serialize through response structs that name their fields.** Never encode `model.SourceRepo`.
- **`api/CLAUDE.md` and `web/CLAUDE.md` have under 10 bytes of headroom:** add no rule to either. Rules from this work go in `api/internal/workers/CLAUDE.md` or a guide under `docs/claude/`.
- **No `Co-Authored-By` trailer.** Prefix every commit `[ADEVT-1406]`. Stage by path; never `git add -A` or `git commit -a`.
- **Toolchain on this machine:** mise is not installed. Run Go, make and npm through `nix develop -c`, and every build or test through loom's queue in the foreground, for example `loom job run --mem 3 -d "loom client tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run TestClient_EnsureWorkspace -race'`. The commands below give the part after `sh -c`. E2E runs take `--lock weaver-e2e --mem 4` and `--workers=2`.

## Review Focus

1. **The edit dialog open while the clone finishes.** The dialog's select was filled when it opened, so Save would send `loom_workspace: null` and wipe the workspace loom just made. Expected: the select follows the state the panel reads, and Save leaves the workspace alone. Pinned in Task 7 (unit) and Task 8 (E2E).
2. **Loom down or older while someone opens the dialog.** Expected: `GET …/loom` still answers 200 with `origin: "unknown"`, never a 5xx that blanks the dialog. Pinned in Task 4.
3. **A move whose answer never arrives** (loom's 503 after 30 s, a timeout, a dropped connection). Expected: `loom_origin_unconfirmed`, and the next read shows what loom actually did. A request that provably never left Weaver is `loom_unreachable` instead. Pinned in Tasks 2 and 4.
4. **The Loom Agent is not a member of any project that uses the repository.** Expected: no call to loom, the state `failed` with `loom_agent_no_repo_access`, and the same key from the move route. Pinned in Tasks 4 and 6.
5. **One GitHub repository connected in two namespaces sharing one loom workspace.** Expected: the repository whose copy the workspace does not push to reads `other_copy` and gets no button. Pinned in Task 4.

---

### Task 1: The git routes accept any name

**Files:**
- Modify: `api/internal/service/git.go` (`GitService.Open`), `api/internal/handler/git.go` (its caller, and the handler's `Open` interface)
- Test: `api/internal/service/git_test.go`, `api/internal/handler/git_test.go`

**Interfaces:**
- Produces: `func (s *GitService) Open(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, push bool) error` (the `name` parameter is gone). `repoNameFromParam` stays as the shape check: a `{name}` without `.git`, or empty before it, is still 404.

- [ ] **Step 1: Change the service test.** In `TestGitService_Open`'s table (`api/internal/service/git_test.go`, the case named `wrong name`), delete the case and the `repoNm` field. Add to `api/internal/handler/git_test.go`:

```go
// A clone URL keeps working when its name is not the repository's: the ID
// alone identifies it, so a rename in Weaver breaks no checkout.
func TestGit_AnyNameIsAccepted(t *testing.T) {
	// Arrange as TestGit_CloneFetchPush does, with a repository named "repo".
	// Act: git clone <server>/git/<id>/renamed.git, commit, git push origin HEAD:refs/heads/topic.
	// Assert: both exit 0, and the mirror has refs/heads/topic.
	// Then: git ls-remote <server>/git/<id>/renamed (no .git) exits non-zero (404).
}
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/service/ ./internal/handler/ -run 'TestGitService_Open|TestGit_AnyNameIsAccepted' -race`. Expected: a compile error in the service test, then `TestGit_AnyNameIsAccepted` failing with a 404 from the clone.
- [ ] **Step 3: Remove the `repo.Name != name` check and the `name` parameter** from `GitService.Open`; update the handler's interface and both call sites (`InfoRefs` and the service POST). Update `Open`'s doc comment: it no longer mentions the name.
- [ ] **Step 4: Run the two packages' git tests.** `cd api && go test ./internal/service/ ./internal/handler/ -run 'Git' -race`. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Git routes accept any name in the URL, so renaming a repository breaks no clone`.

---

### Task 2: The loom client's two calls and the workspace's origin

**Files:**
- Modify: `api/internal/loom/client.go`
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces:

```go
const OriginTimeout = 45 * time.Second // loom answers a token 503 at 30 s and carries on

const (
	OriginWeaver, OriginOther, OriginNone, OriginUnknown = "weaver", "other", "none", "unknown"
	SetupReady, SetupCloning, SetupFailed                = "ready", "cloning", "failed"
	TargetWeaver, TargetGitHub                           = "weaver", "github"
)

// ErrWorkspaceSetupUnsupported is loom answering 404 or 405 to either
// workspace route: it predates them.
var ErrWorkspaceSetupUnsupported = errors.New("loom cannot set up workspaces for Weaver")

type WorkspaceOrigin struct {
	Kind         string `json:"kind"`
	RepositoryID string `json:"repository_id"`
}
// Workspace gains: Origin *WorkspaceOrigin `json:"origin"` (nil from an older loom)
type WorkspaceSetup struct {
	State     string           `json:"state"`
	Workspace string           `json:"workspace"`
	Origin    *WorkspaceOrigin `json:"origin"`
	Error     string           `json:"error"`
}
type OriginMove struct {
	Origin  WorkspaceOrigin `json:"origin"`
	Warning string          `json:"warning"`
}
func (c *Client) EnsureWorkspace(ctx context.Context, repoID uuid.UUID, retry bool) (WorkspaceSetup, error)
func (c *Client) SetWorkspaceOrigin(ctx context.Context, repoID uuid.UUID, workspace, target string) (OriginMove, error)
```

- [ ] **Step 1: Write the failing tests** in `client_test.go`, with `httptest` as `TestClient_Land` does:

| Test | Loom answers | Assert |
|---|---|---|
| `TestClient_Workspaces_CarriesOrigin` | `[{"name":"a","label":"a","origin":{"kind":"weaver","repository_id":"<id>"}},{"name":"b","label":"b"}]` | first `Origin.Kind == "weaver"` and its ID; second `Origin == nil` |
| `TestClient_EnsureWorkspace` | 200 `{"state":"cloning","workspace":"","origin":null,"error":""}` | method `PUT`, path `/api/v1/weaver/repositories/<id>/workspace`, body exactly `{"retry":true}` when retry and `{"retry":false}` otherwise; `State == "cloning"` |
| `TestClient_EnsureWorkspace_Statuses` | 404, 405, 409 `{"error":"several workspaces match"}`, 401, 503 | `ErrWorkspaceSetupUnsupported` twice, `*RejectedError` with that message, `ErrUnauthorized`, `ErrUnreachable` |
| `TestClient_EnsureWorkspace_UnknownState` | 200 `{"state":"sleeping"}` | an error wrapping `ErrInvalidBody` |
| `TestClient_SetWorkspaceOrigin` | 200 `{"origin":{"kind":"weaver","repository_id":"<id>"},"warning":""}` | `PUT …/origin`, body `{"workspace":"w","target":"weaver"}`; the origin decoded |
| `TestClient_SetWorkspaceOrigin_Statuses` | 404, 409 with text, 503 | `ErrWorkspaceSetupUnsupported`, `*RejectedError`, `ErrUnreachable` and not `ErrNotSent` |
| `TestClient_SetWorkspaceOrigin_NotSent` | a closed listener | `errors.Is(err, ErrNotSent)` |

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/loom/ -run 'TestClient_(Workspaces_CarriesOrigin|EnsureWorkspace|SetWorkspaceOrigin)' -race`. Expected: undefined symbols.
- [ ] **Step 3: Implement.** Add an `originHTTP *http.Client` with `OriginTimeout` to `Client` and `New`. Both calls pass a `callOption` that maps 404 and 405 to `ErrWorkspaceSetupUnsupported`, as `lookupUnsupportedOn404or405` does for the lookup. `EnsureWorkspace` rejects a `state` outside the three with `ErrInvalidBody`; `SetWorkspaceOrigin` rejects an answer that is not a JSON object the same way.
- [ ] **Step 4: Run the package.** `cd api && go test ./internal/loom/ -race`. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Loom client: ensure a repository's workspace, move a workspace's origin, and read each workspace's origin`.

---

### Task 3: The set-up state's table and store

The spec leaves the state's columns to the builder. It is its own table, as `repository_mirrors` is, so `sourceRepoColumns` and every scan of a repository stay as they are. A row exists exactly while a set-up is wanted.

**Files:**
- Create: `api/internal/database/migrations/000114_repository_loom_setups.{up,down}.sql` with `make migrate-new name=repository_loom_setups` (take the number it gives)
- Create: `api/internal/model/loom_setup.go`, `api/internal/repository/loom_setup.go`
- Test: `api/internal/repository/loom_setup_test.go`

**Interfaces:**
- Produces:

```sql
CREATE TABLE repository_loom_setups (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    state           TEXT NOT NULL CHECK (state IN ('pending', 'cloning', 'failed')),
    error_key       TEXT,
    detail          TEXT,
    retry           BOOLEAN NOT NULL DEFAULT false,
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    attempted_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

```go
// package model
const LoomSetupPending, LoomSetupCloning, LoomSetupFailed = "pending", "cloning", "failed"

type LoomSetup struct {
	RepoID        uuid.UUID
	State         string
	ErrorKey      *string
	Detail        *string
	Retry         bool // the next call to loom carries retry: true
	Attempts      int  // failures in a row, for the backoff
	NextAttemptAt time.Time
	AttemptedAt   *time.Time
}

// package repository
func NewLoomSetupRepository(db *sql.DB) *LoomSetupRepository
func (r *LoomSetupRepository) Request(ctx context.Context, repoID uuid.UUID, retry bool) error // upsert: pending, retry, attempts 0, due now, error cleared
func (r *LoomSetupRepository) Get(ctx context.Context, repoID uuid.UUID) (*model.LoomSetup, error) // model.ErrNotFound when none
func (r *LoomSetupRepository) Clear(ctx context.Context, repoID uuid.UUID) error
func (r *LoomSetupRepository) ListDue(ctx context.Context, now time.Time, limit int) ([]model.LoomSetup, error)
func (r *LoomSetupRepository) RecordCloning(ctx context.Context, repoID uuid.UUID, next time.Time) error // cloning, retry false, error cleared
func (r *LoomSetupRepository) RecordFailed(ctx context.Context, repoID uuid.UUID, key, detail string, countAttempt bool, next time.Time) error
func (r *LoomSetupRepository) Complete(ctx context.Context, repoID uuid.UUID, workspace string) (bool, error)
```

- `ListDue` returns rows with `next_attempt_at <= $1` whose repository is not deleted, has `loom_workspace IS NULL`, is wanted (`mirrorWantedSQL`, already in `api/internal/repository/repo_mirror.go`) and whose `repository_mirrors.last_synced_at IS NOT NULL`, ordered by `next_attempt_at, source_repository_id`.
- `Complete` is one statement: it sets `source_repositories.loom_workspace = $2` where it `IS NULL` and the row is not deleted, deletes the set-up row either way, and reports whether the workspace was set.
- `RecordFailed` adds one to `attempts` only when `countAttempt`.

- [ ] **Step 1: Write the failing tests** `TestLoomSetupQueries_Shape` in `loom_setup_test.go`, as `TestLoomWorkspaceForProjectsQuery_Shape` pins its query: `listDueLoomSetupsQuery` contains `sr.deleted_at IS NULL`, `sr.loom_workspace IS NULL`, `m.last_synced_at IS NOT NULL` and `mirrorWantedSQL`; `completeLoomSetupQuery` contains `loom_workspace IS NULL` and `DELETE FROM repository_loom_setups`; `requestLoomSetupQuery` contains `ON CONFLICT (source_repository_id) DO UPDATE`.
- [ ] **Step 2: Run and see it fail.** `cd api && go test ./internal/repository/ -run TestLoomSetupQueries_Shape`. Expected: undefined constants.
- [ ] **Step 3: Create the migration pair** (the down drops the table), the model and the repository.
- [ ] **Step 4: Run every statement against Postgres.** `scripts/pg-scratch.sh` with a `PREPARE` of each of the seven queries, as `docs/claude/checking-sql-against-postgres.md` describes. Expected: each prepares with no error; paste the output into the task report.
- [ ] **Step 5: Run the package and the migration tests.** `cd api && go test ./internal/repository/ ./internal/database/ -race`. Expected: PASS, `TestMigrations_NoTwoShareAVersion` included.
- [ ] **Step 6: Commit.** `[ADEVT-1406] repository_loom_setups: each repository's loom set-up state, and its store`.

---

### Task 4: `LoomWorkspaceService`: the state, the set-up request and the move

**Files:**
- Create: `api/internal/service/loom_workspace.go`
- Test: `api/internal/service/loom_workspace_test.go`

**Interfaces:**
- Consumes: Task 2's client types; Task 3's store; `resolveNamespace`, `resolveRepoWriteAccess`, `loomError`, `errLoomNotConfigured`, `errAgentRepoNoWorkspace`, `errAgentUserMissing` (all in `package service`); `model.SourceRepoMirror.LastSyncedAt` (the last successful sync) from `SourceRepoMirrors.Statuses`.
- Produces:

```go
type LoomWorkspaceClient interface { // *loom.Client
	Workspaces(ctx context.Context) ([]loom.Workspace, error)
	EnsureWorkspace(ctx context.Context, repoID uuid.UUID, retry bool) (loom.WorkspaceSetup, error)
	SetWorkspaceOrigin(ctx context.Context, repoID uuid.UUID, workspace, target string) (loom.OriginMove, error)
}
type LoomSetupStore interface { /* Task 3's seven methods */ }
type LoomWorkspaceUsers interface {
	GetByEmail(ctx context.Context, email string) (*model.User, error)
}
type LoomWorkspaceDeps struct {
	Loom           LoomWorkspaceClient // nil when loom is not configured
	Repos          RepoCodeRepos
	Namespaces     SourceRepoNamespaceLookup
	NSMembers      SourceRepoNamespaceMembers
	Access         RepoWriteProjectAccess
	Mirrors        SourceRepoMirrors
	Setups         LoomSetupStore
	Users          LoomWorkspaceUsers
	AgentUserEmail string
	Now            func() time.Time // nil = time.Now
}
func NewLoomWorkspaceService(d LoomWorkspaceDeps) *LoomWorkspaceService

const (
	RepoOriginWeaver, RepoOriginGitHub, RepoOriginOtherCopy = "weaver", "github", "other_copy"
	RepoOriginNone, RepoOriginUnknown                       = "none", "unknown"
)
type LoomSetupView struct {
	State  *string    // pending, cloning, failed; nil when none
	Error  *string    // an error key
	Detail *string    // loom's own text
	At     *time.Time // the last attempt
}
type LoomRepoState struct {
	Workspace *string
	Origin    *string // nil with no workspace
	Setup     LoomSetupView
	Warning   string
}
func (s *LoomWorkspaceService) State(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*LoomRepoState, error)
func (s *LoomWorkspaceService) RequestSetup(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*LoomRepoState, error)
func (s *LoomWorkspaceService) MoveOrigin(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, target string) (*LoomRepoState, error)
// agentMayPush reports whether the Loom Agent may push to the repository:
// "" when it may, else the error key ("agent_user_missing" or "loom_agent_no_repo_access").
func (s *LoomWorkspaceService) agentMayPush(ctx context.Context, repoID uuid.UUID) (string, error)
// repoOrigin maps loom's list to one repository's origin.
func repoOrigin(repoID uuid.UUID, workspace string, list []loom.Workspace) string
```

- New keyed errors, each a function in this file:

| Key | Sentinel | English message |
|---|---|---|
| `loom_workspace_setup_unsupported` | `ErrUnavailable` | `this loom cannot set up workspaces for Weaver; update loom` |
| `loom_origin_unconfirmed` | `ErrUnavailable` | `loom didn't confirm the move; it may still be running, check again in a minute` |
| `loom_agent_no_repo_access` | `ErrConflict` | `the Loom Agent can't push to this repository; add it as a member of a project that uses it` |
| `loom_repo_not_synced` | `ErrConflict` | `Weaver's copy of this repository has not synced yet` |
| `loom_setup_has_workspace` | `ErrConflict` | `this repository already has a loom workspace` |
| `loom_origin_target_invalid` | `ErrValidation` | `the target must be weaver or github` |

- **`repoOrigin`:** no entry named `workspace` → `unknown`; an entry with `Origin == nil` → `unknown`; kind `weaver` with this repository's ID → `weaver`; kind `weaver` with another ID → `other_copy`; kind `other` → `github`; kind `none` → `none`; anything else → `unknown`.
- **Every method** first answers `errLoomNotConfigured()` when `d.Loom == nil`, then `resolveNamespace(… NamespaceRoleOwner, NamespaceRoleAdmin)`, then loads the repository and answers a bare `model.ErrNotFound` when it is in another namespace, as `SourceRepoService.repoInNamespace` does.
- **`State`:** with a workspace it calls `Workspaces`; any error from loom makes the origin `unknown` and is logged at warn, never returned. The set-up view comes from `Setups.Get` (`ErrNotFound` is no set-up).
- **`RequestSetup`:** refuses `loom_setup_has_workspace` when the repository has a workspace; else `Setups.Request(repoID, true)` and answers the state. It does not call loom: the worker does.
- **`MoveOrigin`**, in order: target outside the two → `loom_origin_target_invalid`; no workspace → `errAgentRepoNoWorkspace()`; for target `weaver`, a mirror whose `LastSyncedAt` is nil (or none) → `loom_repo_not_synced`, then `agentMayPush` not `""` → that key (`errAgentUserMissing()` or `loom_agent_no_repo_access`). Then `SetWorkspaceOrigin`. Its errors: `ErrWorkspaceSetupUnsupported` → the unsupported key; `ErrNotSent` → `loomError` (so `loom_unreachable`); any other `ErrUnreachable` or `ErrInvalidBody` → `loom_origin_unconfirmed`; the rest through `loomError` (a 409 is `loom_rejected` with loom's reason). On success it answers the state read again from loom, with the move's `Warning`.
- **`agentMayPush`:** `Users.GetByEmail(AgentUserEmail)`; missing or inactive → `agent_user_missing`. Else `resolveRepoWriteAccess` with `&model.AuthInfo{UserID, Email, GlobalRole}` of that user; `model.ErrNotFound` or `canWrite == false` → `loom_agent_no_repo_access`.

- [ ] **Step 1: Write the failing tests** with in-package fakes (a `lwFakeLoom` recording calls, a map-backed `lwFakeSetups`):

| Test | Asserts |
|---|---|
| `TestRepoOrigin` | one row per bullet of `repoOrigin` above, seven cases |
| `TestLoomWorkspace_State` | workspace `w` on this repository's copy → `Origin` `weaver`; with a `failed` set-up row → `Setup.State`, `Error`, `Detail`, `At` copied; no workspace → `Origin == nil` and loom not called |
| `TestLoomWorkspace_State_LoomDownIsUnknown` | `Workspaces` returns `loom.ErrUnreachable`, then `loom.ErrUnauthorized` → no error, `Origin` `unknown` |
| `TestLoomWorkspace_Access` | from all three methods: a namespace member who is not owner or admin gets `model.ErrForbidden`; a user outside the namespace gets `model.ErrNotFound`; a system admin passes; `Loom == nil` gives `loom_not_configured`; a repository of another namespace gives `model.ErrNotFound` |
| `TestLoomWorkspace_RequestSetup` | no workspace → `Setups` holds `pending` with `Retry == true`, loom not called; with a workspace → `loom_setup_has_workspace` |
| `TestLoomWorkspace_MoveOrigin` | target `weaver` calls `SetWorkspaceOrigin(repoID, "w", "weaver")` once and answers `Origin` `weaver` with the warning loom gave; target `github` skips the sync and access checks |
| `TestLoomWorkspace_MoveOrigin_Refusals` | bad target; no workspace; never synced; bot missing; bot not a member; bot a project viewer. Each returns its key and loom's move is never called |
| `TestLoomWorkspace_MoveOrigin_LoomAnswers` | `ErrWorkspaceSetupUnsupported` → `loom_workspace_setup_unsupported`; `ErrNotSent` → `loom_unreachable`; `ErrUnreachable` → `loom_origin_unconfirmed`; `ErrInvalidBody` → `loom_origin_unconfirmed`; `&loom.RejectedError{Status: 409, Message: "the dry-run push was refused"}` → `loom_rejected` carrying that message |

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/service/ -run 'TestRepoOrigin|TestLoomWorkspace_' -race`. Expected: undefined symbols.
- [ ] **Step 3: Implement** `loom_workspace.go` as the Interfaces block says.
- [ ] **Step 4: Run them.** Same command. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] LoomWorkspaceService: a repository's loom state, the set-up request and the origin move`.

---

### Task 5: The three routes

**Files:**
- Create: `api/internal/handler/loom_workspace.go`
- Modify: `api/cmd/server/main.go` (construct the service, mount the routes inside `r.Route("/{repoId}", …)` of the namespace repositories block)
- Test: `api/internal/handler/loom_workspace_test.go`

**Interfaces:**
- Consumes: Task 4's service methods.
- Produces: `handler.NewLoomWorkspaceHandler(svc)` with `State`, `Setup`, `MoveOrigin`; routes `GET /loom`, `POST /loom/setup`, `PUT /loom/origin` under `/api/v1/namespaces/{slug}/repositories/{repoId}`. Every answer is:

```json
{"data": {"workspace": "weaver", "origin": "github",
          "setup": {"state": null, "error": null, "detail": null, "at": null},
          "warning": ""}}
```

`workspace` and `origin` are `null` with no workspace. `PUT …/origin` takes `{"target": "weaver"}`; a missing or non-string `target` is the service's `loom_origin_target_invalid`.

- [ ] **Step 1: Write the failing tests**, a chi router wired as `TestAgentSessionHandler_WorkspacesAndAdmin` wires its routes, over a fake of the service's three methods:
  - `TestLoomWorkspaceHandler_State`: 200 and the exact JSON above for a repository with a workspace; `setup` filled for a failed one; `"workspace": null, "origin": null` with none.
  - `TestLoomWorkspaceHandler_Setup`: `POST …/loom/setup` → 200 with `setup.state` `pending`.
  - `TestLoomWorkspaceHandler_MoveOrigin`: body `{"target":"weaver"}` reaches the service; `{"target": 42}` and `{}` → 400 `loom_origin_target_invalid`; a service `warning` is in the answer.
  - `TestLoomWorkspaceHandler_Errors`: each key of Task 4's table, `loom_not_configured`, `loom_unreachable` and `loom_rejected` (409) arrive with their status and `error.code`; a repository ID that is not a UUID is 400.
- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/handler/ -run TestLoomWorkspaceHandler -race`.
- [ ] **Step 3: Implement the handler** with a response struct naming its fields, sending service errors through `writeErrorFromService`.
- [ ] **Step 4: Wire it in `main.go`.** Build `LoomWorkspaceService` once, outside `if loomCfg != nil`, with `Loom` left nil when loom is off (assign the client only inside the `if`, through a `service.LoomWorkspaceClient` variable so a nil `*loom.Client` never becomes a non-nil interface). `Mirrors` and `Setups` are `repository.NewRepoMirrorRepository(db)` and `repository.NewLoomSetupRepository(db)`.
- [ ] **Step 5: Run the handler package and build the server.** `cd api && go test ./internal/handler/ -race && go build ./cmd/server`. Expected: PASS and a clean build.
- [ ] **Step 6: Commit.** `[ADEVT-1406] Routes: GET …/repositories/{repoId}/loom, POST …/loom/setup and PUT …/loom/origin`.

---

### Task 6: Automatic set-up: the creation hook and the worker task

**Files:**
- Modify: `api/internal/service/source_repo.go` (`SetLoomSetups`, `CreateNamespaceRepo`, `UpdateNamespaceRepo`), `api/internal/service/loom_workspace.go` (`Advance`), `api/cmd/server/main.go`, `api/cmd/worker/main.go`, `api/internal/workers/CLAUDE.md`
- Test: `api/internal/service/source_repo_test.go`, `api/internal/service/loom_workspace_test.go`

**Interfaces:**
- Consumes: Task 3's store, Task 4's `agentMayPush`.
- Produces:

```go
// SourceRepoLoomSetups asks for and drops a repository's loom set-up.
type SourceRepoLoomSetups interface {
	Request(ctx context.Context, repoID uuid.UUID, retry bool) error
	Clear(ctx context.Context, repoID uuid.UUID) error
}
// SetLoomSetups turns automatic set-up on. Called only where loom is configured.
func (s *SourceRepoService) SetLoomSetups(l SourceRepoLoomSetups)

const (
	loomWorkspaceBudget   = time.Minute      // one loom.workspaces run
	loomWorkspaceBatch    = 20
	loomSetupPoll         = 30 * time.Second // a pending or cloning repository is asked about this often
	loomSetupRetryFloor   = 10 * time.Minute // a failed one is retried no sooner
	loomSetupRetryCeiling = 6 * time.Hour
	loomSetupUnsupported  = time.Hour        // an older loom is asked again this often
)
// loomSetupBackoff is loomSetupRetryFloor doubled per earlier failure, capped at the ceiling.
func loomSetupBackoff(attempts int) time.Duration
// Advance is the worker's loom.workspaces task.
func (s *LoomWorkspaceService) Advance(ctx context.Context) error
```

- **`CreateNamespaceRepo`:** after `repos.Create` succeeds and when `SetLoomSetups` was called, `Request(repo.ID, false)`. A failure is logged at warn and does not fail the create.
- **`UpdateNamespaceRepo`:** when `input.LoomWorkspaceSet` and the store is set, `Clear(repo.ID)` after the update succeeds; a failure is logged at warn.
- **`Advance`** returns nil at once when `Loom == nil`. It lists `ListDue(now, loomWorkspaceBatch)` (an error here is the only one it returns) and, for each row until `loomWorkspaceBudget` has passed or `ctx` is done:

| Finding | Store call | Then |
|---|---|---|
| `agentMayPush` returns a key | `RecordFailed(id, key, "", false, now+loomSetupPoll)` | next row; loom is not called |
| `EnsureWorkspace(id, row.Retry \|\| row.State == failed)` → `ready` | `Complete(id, answer.Workspace)` | log at info with the workspace and whether it was set |
| → `cloning` | `RecordCloning(id, now+loomSetupPoll)` | next row |
| → `failed` | `RecordFailed(id, "loom_clone_failed", answer.Error, true, now+loomSetupBackoff(row.Attempts))` | next row |
| `*loom.RejectedError` | `RecordFailed(id, "loom_setup_refused", rej.Message, true, now+loomSetupBackoff(row.Attempts))` | next row |
| `loom.ErrWorkspaceSetupUnsupported` | `RecordFailed(id, "loom_workspace_setup_unsupported", "", false, now+loomSetupUnsupported)` | stop the run: every other row would get the same answer |
| `loom.ErrUnauthorized` or `loom.ErrUnreachable` | none | log at warn and stop the run |
| any other error | none | log at error, next row |

- [ ] **Step 1: Write the failing tests.**
  - `TestCreateNamespaceRepo_RequestsALoomSetup`: with `SetLoomSetups(fake)` the fake saw `Request(repo.ID, false)`; without it, the create succeeds and nothing is requested; a `Request` that errors still returns the repository.
  - `TestUpdateNamespaceRepo_LoomWorkspaceClearsTheSetup`: setting a workspace and unmapping it each call `Clear`; an update that leaves `loom_workspace` out does not.
  - `TestLoomSetupBackoff`: `0 → 10m`, `1 → 20m`, `2 → 40m`, `10 → 6h`.
  - `TestLoomWorkspace_Advance`: one subtest per row of the table, asserting the exact store call and its arguments with a fixed `Now`, and for `ready` that `Complete` got loom's workspace name.
  - `TestLoomWorkspace_Advance_RetryFlag`: a `pending` row with `Retry` and a `failed` row both send `retry == true`; a plain `pending` or `cloning` row sends `false`.
  - `TestLoomWorkspace_Advance_StopsOnAnOlderLoom` and `_StopsWhenLoomIsDown`: two due rows, loom asked once.
  - `TestLoomWorkspace_Advance_LoomOff`: `Loom == nil` lists nothing and returns nil.
  - `TestLoomWorkspace_Advance_StopsAtTheBudget`: a `Now` that jumps past the budget after the first row leaves the second untouched.
- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/service/ -run 'TestCreateNamespaceRepo_RequestsALoomSetup|TestUpdateNamespaceRepo_LoomWorkspaceClearsTheSetup|TestLoomSetupBackoff|TestLoomWorkspace_Advance' -race`.
- [ ] **Step 3: Implement** the hook, the clear and `Advance`.
- [ ] **Step 4: Wire both processes.** In `api/cmd/server/main.go`, inside `if loomCfg != nil`, call `sourceRepoService.SetLoomSetups(loomSetupRepo)`. In `api/cmd/worker/main.go`, inside `if loomCfg != nil`, build a `LoomWorkspaceService` with the worker's `loomClient` and add:

```go
scheduler.Add(workers.PeriodicTask{
	Name:     "loom.workspaces",
	Interval: 30 * time.Second,
	Fn:       loomWorkspaces.Advance,
})
```

- [ ] **Step 5: Add the task to the own-budget list** in `api/internal/workers/CLAUDE.md` (the "Never block a `PeriodicTask`'s `Fn`" rule): `` `loom.workspaces` (`LoomWorkspaceService.Advance`, bounded by `loomWorkspaceBudget`) ``. Keep the line under 1,200 bytes; if it would pass that, split the list's sentence in two.
- [ ] **Step 6: Run the service package, build both binaries and lint the docs.** `cd api && go test ./internal/service/ -race && go build ./cmd/server ./cmd/worker`, then `make lint-docs`. Expected: PASS. (`make lint-docs` needs `web/node_modules`; run `cd web && npm ci` once in this worktree first.)
- [ ] **Step 7: Commit.** `[ADEVT-1406] loom.workspaces: a repository created with loom on gets its workspace by itself, and a hand-set workspace drops the set-up`.

---

### Task 7: The edit dialog's Loom panel

**Files:**
- Create: `web/src/utils/repoLoom.ts`, `web/src/utils/repoLoom.test.ts`, `web/src/components/repositories/RepositoryLoomState.tsx`
- Modify: `web/src/api/repositories.ts`, `web/src/hooks/useRepositories.ts`, `web/src/components/repositories/RepositoryFormModal.tsx`, `web/src/components/repositories/RepositoryCatalog.tsx`, the nine `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 5's routes and JSON.
- Produces:

```ts
// web/src/api/repositories.ts
export type RepoLoomOrigin = 'weaver' | 'github' | 'other_copy' | 'none' | 'unknown'
export interface RepoLoomState {
  workspace: string | null
  origin: RepoLoomOrigin | null
  setup: { state: 'pending' | 'cloning' | 'failed' | null; error: string | null; detail: string | null; at: string | null }
  warning: string
}
export function getRepoLoomState(slug: string, repoId: string): Promise<RepoLoomState>
export function requestRepoLoomSetup(slug: string, repoId: string): Promise<RepoLoomState>
export function moveRepoLoomOrigin(slug: string, repoId: string, target: 'weaver' | 'github'): Promise<RepoLoomState>

// web/src/hooks/useRepositories.ts
export function useRepoLoomState(slug: string, repoId: string, enabled: boolean) // refetches every 5 s while setup.state is pending or cloning
export function useRequestRepoLoomSetup(slug: string, repoId: string)
export function useMoveRepoLoomOrigin(slug: string, repoId: string)

// web/src/utils/repoLoom.ts (imports nothing from @/api/client)
export type RepoLoomAction = 'move_to_weaver' | 'move_to_github' | 'set_up' | 'try_again' | null
export interface RepoLoomView {
  /** i18n key of the state line, and its params. */
  line: string
  params?: Record<string, string>
  /** i18n key of a second, quieter line; undefined for none. */
  hint?: string
  action: RepoLoomAction
}
export function repoLoomView(state: RepoLoomState, t: (key: string) => string): RepoLoomView
/** The select's next value: the state's workspace when it differs from what the form holds and the user has not changed the select. */
export function followWorkspace(formValue: string, openedWith: string, stateWorkspace: string | null): string
```

- **`repoLoomView`:**

| State | `line` | `hint` | `action` |
|---|---|---|---|
| workspace, origin `github` | `repositories.loom.originGitHub` | | `move_to_weaver` |
| workspace, origin `weaver` | `repositories.loom.originWeaver` | `repositories.loom.originWeaverHint` | `move_to_github` |
| workspace, `other_copy` / `none` / `unknown` | `repositories.loom.originOtherCopy` / `.originNone` / `.originUnknown` | | `null` |
| no workspace, setup `pending` | `repositories.loom.setupPending` | | `null` |
| no workspace, setup `cloning` | `repositories.loom.setupCloning` | | `null` |
| no workspace, setup `failed` | `repositories.loom.setupFailed`, `params.reason` = `detail` when set, else `t('errors.' + error)` | | `try_again` |
| no workspace, no setup | `repositories.loom.noWorkspace` | | `set_up` |

- **`followWorkspace(formValue, openedWith, stateWorkspace)`:** returns `stateWorkspace` when it is non-null, differs from `formValue`, and `formValue === openedWith` (the user has not touched the select); otherwise `formValue`.
- **English copy** (other locales translated; a value equal to English fails `i18n.test.ts` unless allowed):

| Key | English |
|---|---|
| `repositories.loom.pushesTo` | `Pushes to` |
| `repositories.loom.originGitHub` | `GitHub` |
| `repositories.loom.originWeaver` | `Weaver` |
| `repositories.loom.originWeaverHint` | `GitHub is kept in the checkout as the remote "github".` |
| `repositories.loom.originOtherCopy` | `Another repository's copy in Weaver` |
| `repositories.loom.originNone` | `Nowhere: the checkout has no origin remote` |
| `repositories.loom.originUnknown` | `Unknown. Loom didn't report it; it may need an update.` |
| `repositories.loom.noWorkspace` | `Loom has no workspace for this repository.` |
| `repositories.loom.setupPending` | `Loom clones it once Weaver's copy has synced.` |
| `repositories.loom.setupCloning` | `Cloning from Weaver…` |
| `repositories.loom.setupFailed` | `Loom could not set it up: {{reason}}` |
| `repositories.loom.moveToWeaver` | `Move onto Weaver` |
| `repositories.loom.moveToGitHub` | `Move back to GitHub` |
| `repositories.loom.moveToWeaverConfirm` | `Sessions will push to Weaver's copy, and so will a git push you run in that checkout. GitHub stays reachable as the remote "github".` |
| `repositories.loom.moveToGitHubConfirm` | `Sessions will push to GitHub again, each from its next commit.` |
| `repositories.loom.confirmMove` | `Move` |
| `repositories.loom.setUp` | `Set up in loom` |
| `repositories.loom.tryAgain` | `Try again` |
| `errors.loom_workspace_setup_unsupported` | `This loom can't set up workspaces for Weaver yet. Update loom.` |
| `errors.loom_origin_unconfirmed` | `Loom didn't confirm the move. It may still be running; check again in a minute.` |
| `errors.loom_agent_no_repo_access` | `The Loom Agent can't push to this repository. Add it as a member of a project that uses it.` |
| `errors.loom_repo_not_synced` | `Weaver's copy of this repository hasn't synced yet.` |
| `errors.loom_setup_has_workspace` | `This repository already has a loom workspace.` |
| `errors.loom_origin_target_invalid` | `The target must be weaver or github.` |
| `errors.loom_clone_failed` | `Loom's clone failed.` |
| `errors.loom_setup_refused` | `Loom refused to set the workspace up.` |

- **`RepositoryLoomState`** (`{ slug, repo, onWorkspace }`) renders under the workspace select's hint, inside the same `repo && loomWorkspaces !== undefined` block. It shows the label `repositories.loom.pushesTo` beside the line when the repository has a workspace, the line alone otherwise, and the action's button. A move asks first, inline: the first press swaps the button for the confirm text with `repositories.loom.confirmMove` and `common.cancel`. A mutation's error shows through `getLocalizedError`; a non-empty `warning` shows once under the line. It calls `onWorkspace(state.workspace)` whenever the state's workspace changes, and its mutations invalidate `namespaceReposKey(slug)`.
- **`RepositoryFormModal`** gains a `slug?: string` prop (the catalog passes it), remembers the value the select opened with, and sets the select through `followWorkspace` in `onWorkspace`. The select stays in every state (picking a workspace by hand is how a waiting set-up is overridden, and `tests/admin/loom.spec.ts` does so on a repository no project uses); the panel's line sits under it.

- [ ] **Step 1: Write the failing tests** in `web/src/utils/repoLoom.test.ts`:
  - `repoLoomView`: one case per row of the table (nine), with `t` a function returning its key; the failed case twice: `detail: 'the directory exists'` gives that as `reason`, and `detail: null, error: 'loom_agent_no_repo_access'` gives `errors.loom_agent_no_repo_access`.
  - `followWorkspace`: `('', '', 'weaver') → 'weaver'` (the clone finished while the dialog was open); `('other', '', 'weaver') → 'other'` (the user picked one); `('weaver', 'weaver', null) → 'weaver'`; `('weaver', 'weaver', 'weaver') → 'weaver'`.
- [ ] **Step 2: Run and see them fail.** `cd web && npx vitest run src/utils/repoLoom.test.ts`. Expected: the module is missing.
- [ ] **Step 3: Implement** the API functions, the hooks, the util, the component, the modal and catalog changes, and the 26 keys in all nine locale files.
- [ ] **Step 4: Run the web checks.** `cd web && npx vitest run && npm run lint && npm run typecheck`. Expected: PASS, the `i18n completeness` suite included.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Repository edit dialog: where the loom workspace pushes, the move both ways, and set-up state`.

---

### Task 8: The loom stub and the E2E spec

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (routes, header comment), `test/e2e/lib/loom.ts`, `test/e2e/lib/api.ts`
- Create: `test/e2e/tests/admin/loom-workspace.spec.ts`

**Interfaces:**
- Consumes: Tasks 5 to 7 running in the Docker stack.
- Produces, in the stub (read `docs/claude/loom-stub-fidelity.md` and section 3 of the spec first; every refusal uses loom's kind of words):
  - `GET /api/v1/workspaces`: each entry carries `origin`. The two fixed workspaces keep `{kind: "other", repository_id: ""}`; the legacy one has no `origin` at all, as an older loom.
  - `PUT /api/v1/weaver/repositories/{repo}/workspace`: 400 for a `{repo}` that is not a UUID; 409 `loom has no Weaver connection` before `PUT /api/v1/weaver` has run; otherwise the repository's scripted outcome, default: the first call answers `cloning`, the next `ready` with a new workspace `e2e-<first 8 of repo>` whose origin is `{kind: "weaver", repository_id: repo}`, added to the list. A scripted failure answers `failed` with its `error` until a call carries `retry: true`. A scripted refusal answers 409 with its text.
  - `PUT /api/v1/weaver/repositories/{repo}/origin`: 409 `no workspace named <name>` for an unknown workspace; a scripted refusal answers 409 with its text; otherwise it sets the workspace's origin (`weaver` with the repository's ID, or `other`) and answers `{origin, warning: ""}`.
  - `POST /__stub/workspaces` `{name, origin}` adds a workspace; `POST /__stub/setups` `{repository_id, fail?, refuse?, moveRefuse?}` scripts a repository; `GET /__stub/workspace-calls` lists the calls to both routes (`{route, repository_id, body}`).
- Helpers in `test/e2e/lib/loom.ts`: `addStubWorkspace(request, name, origin)`, `scriptStubSetup(request, repoId, script)`, `stubWorkspaceCalls(request)`; in `test/e2e/lib/api.ts`: `getRepositoryLoomState(request, token, slug, repoId)`.

- [ ] **Step 1: Write the spec** `loom-workspace.spec.ts`, as the system admin (the storage state `admin/loom.spec.ts` uses), each test with its own repository (`weaver-e2e/<unique name>`, so the mirror syncs from the GitHub stub as in `repo-git-hosting.spec.ts`) assigned to a project the Loom Agent is a member of (`ensureLoomAgent`, `addAgentBot`):
  1. **`a new repository gets its loom workspace by itself`**: create and assign the repository; poll `listNamespaceRepositories` up to 120 s until its `loom_workspace` is `e2e-<first 8>`; then `stubWorkspaceCalls` holds a `workspace` call for the repository with `retry: false`, and `getRepositoryLoomState` answers `origin: "weaver"` with `setup.state` null.
  2. **`the edit dialog keeps a workspace that arrived while it was open`**: create and assign a repository, open its edit dialog at once (the panel reads `Loom clones it once Weaver's copy has synced.` or `Cloning from Weaver…`), wait for `Pushes to` and `Weaver` to show, press Save, and assert through the API that `loom_workspace` is still set.
  3. **`a workspace is moved onto Weaver and back`**: `addStubWorkspace` a workspace with origin `other`, map a repository to it through the API, open the dialog: `Pushes to` `GitHub`. Press `Move onto Weaver`, read the confirm text, press `Move`: the line reads `Weaver` and the hint names the remote `github`. Press `Move back to GitHub`, `Move`: the line reads `GitHub`. `stubWorkspaceCalls` holds the two `origin` calls with targets `weaver` then `github`.
  4. **`a refused move shows loom's reason`**: script `moveRefuse: "the dry-run push to Weaver was refused"`; after `Move` the dialog shows that text and the line still reads `GitHub`.
  5. **`a failed clone shows its reason and Try again retries it`**: create the repository, script `fail: "the clone timed out"` for its ID, then assign it to the project (the worker asks loom only once the copy has synced); the dialog shows `Loom could not set it up: the clone timed out`; press `Try again`; `stubWorkspaceCalls` gains a call with `retry: true`, and the repository's `loom_workspace` is set within 120 s.
- [ ] **Step 2: Run it and see it fail** against the unchanged stub: `make test-e2e` narrowed to the spec, as `docs/claude/e2e-one-spec-docker.md` describes, with `--workers=2`. Expected: test 1 times out waiting for `loom_workspace`.
- [ ] **Step 3: Implement the stub's routes, hooks and header comment, and the helpers.**
- [ ] **Step 4: Check the other specs for the new behaviour.** A repository created in the stack now gets a workspace by itself once it is assigned, synced and the Loom Agent is a member of its project. Grep `test/e2e/tests` for specs that rely on a synced repository having no workspace (`agent_repo_no_workspace`, `loom_workspace` expected null or unset) and make each set or clear the workspace explicitly, which drops the set-up.
- [ ] **Step 5: Run the spec, then the specs that share the stub.** The new spec, `tests/admin/loom.spec.ts`, `tests/projects/repo-git-hosting.spec.ts` and the agent session specs. Expected: PASS.
- [ ] **Step 6: Commit.** `[ADEVT-1406] E2E: the loom stub serves workspace set-up and the origin move; a spec for the automatic clone, the dialog and both moves`.

---

### Task 9: Docs and release notes

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `docs/claude/changing-the-hosted-copy.md`, `docs/claude/INDEX.md` (only if a guide is added), `docs/superpowers/specs/2026-12-15-hosted-repository-copy-design.md`, `MANUAL_INSTALL.md`, `RELEASE_NOTES.md`

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** Replace the "**Not built yet**" bullet of the hosted copy section: loom cloning from Weaver and the move are built; sending a branch to GitHub and ahead or diverged in the UI are not. In the git authentication paragraph, say the name in the URL is not checked. Add `loom.workspaces` to the scheduler's task list and to the Loom agent sessions section: what the task does per answer, the `repository_loom_setups` table, the three routes with their access rule and error keys, that a repository created with loom off or before the migration is never set up by itself, and that a loom 404 or 405 on the workspace routes is an older loom.
- [ ] **Step 2: `docs/claude/changing-the-hosted-copy.md`.** Rewrite "Moving a loom workspace onto Weaver by hand" as how it works now (the button, the automatic clone, loom's credential helper, the remote `github`), drop the memory-sync "Known gap", and add a trap: an edit dialog that sends `loom_workspace` it read before the worker set it clears the workspace, which `followWorkspace` and the E2E spec guard. Correct the sentence on the `{name}` segment.
- [ ] **Step 3: The hosting design.** In section 3, mark the "`{name}` must equal the repository's `name`" sentence as changed by project 2 (any name is accepted), with the date; in section 7, note that project 2's design replaces it.
- [ ] **Step 4: `MANUAL_INSTALL.md`.** The loom section: the Loom Agent must be a member of each project whose repositories loom should clone or push; mapping a repository to a workspace is automatic for a repository connected while loom is on, with the picker and "Set up in loom" for the rest; moving an existing workspace onto Weaver.
- [ ] **Step 5: `RELEASE_NOTES.md`.** One entry: what a user sees (the automatic workspace, the "Pushes to" line and both moves), that it needs a loom with the workspace routes, and that the git URL's name is no longer checked.
- [ ] **Step 6: Lint the docs.** `make lint-docs`, and `cd tools && go run ./claudemd -root .. -v` to read the headroom of `api/internal/workers/CLAUDE.md`. Expected: PASS.
- [ ] **Step 7: Commit.** `[ADEVT-1406] Docs: loom clones from Weaver, the origin move, loom.workspaces, and the git URL's name`.

---

### Final gates

- [ ] `make test` (through `loom job run --mem 4`, with `GOFLAGS=-p=2`). Expected: PASS.
- [ ] The full E2E suite, `make test-e2e` (`--lock weaver-e2e --mem 4`). Expected: PASS.
- [ ] Not run here, and said so in the pull request: the hand check on `warper` (the spec's Tests section), which needs ADEVT-1552's loom installed and the local stack recreated with the mirrors mounted read-write.
