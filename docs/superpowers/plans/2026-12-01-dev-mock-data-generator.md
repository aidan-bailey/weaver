# Dev Mock Data Generator Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build an extensible Go mock data generator (`api/internal/devseed` + `api/cmd/seed` + `make dev-seed`) that idempotently seeds namespaces, repositories, projects, and tasks into the dev database.

**Architecture:** `api/internal/devseed` defines a `Stage` pipeline (`Name()`, `Run(ctx, *State)`) over a shared `State` holding options, a deterministic `*rand.Rand`, admin `model.AuthInfo`, and created entities keyed for downstream stages. Four initial stages (`namespaces` → `repositories` → `projects` → `tasks`) call Weaver's existing service layer with `model.ContextWithNamespaceID` and valid `Task Workflow` transitions, while `api/cmd/seed` wires DB, optional NATS, and services from `.env`.

**Tech Stack:** Go (`math/rand/v2` or `math/rand`, `github.com/google/uuid`, `github.com/rs/zerolog/log`), PostgreSQL (`database.Connect` / `database.Migrate`), NATS (optional fallback to `workers.NoopPublisher`), Make (`Makefile`), Markdown (`README_DEV.md`).

**Spec:** [2026-12-01-dev-mock-data-generator-design.md](file:///home/aidanb/Source/Personal/weaver/docs/superpowers/specs/2026-12-01-dev-mock-data-generator-design.md)

## Global Constraints

- Follow `api/CLAUDE.md`: inject all dependencies via constructors (no global state and no `init()` outside `main`), take `context.Context` as first parameter everywhere, log with zerolog through `log.Ctx(ctx)`, wrap every returned error with `fmt.Errorf("...: %w", err)`, write times in UTC, and hold every Go package to 80%+ test coverage with in-package mocks.
- Follow `CLAUDE.md`: run Go commands through `make` or `mise exec -- <cmd>` unless mise is activated in the shell; never add a `Co-Authored-By` trailer to commits.
- `NamespaceService.CreateNamespace` requires `model.SettingNamespacesEnabled` (`namespaces_enabled`) to be `true` in `system_settings`.
- `ProjectService.Create`, `SourceRepoService.AssignProjectRepo`, and `WorkItemService.Create`/`List`/`Update` resolve projects in namespace scope via `model.ContextWithNamespaceID(ctx, ns.ID)`; project keys must match `^[A-Z][A-Z0-9]{1,4}$`.
- `SourceRepoService.CreateNamespaceRepo` registers `generic` URLs without queuing external GitHub API syncs (`SyncStatus = "unsupported"`).
- `WorkItemService.Create` initializes items in the workflow's initial status (`backlog` for `Task Workflow`); transitioning items to `open`, `in_progress`, or `done` must step along valid `Task Workflow` transitions (`backlog -> open`, `backlog -> in_progress -> in_review -> done`) via `WorkItemService.Update` so `resolved_at` and events stay consistent.

## Review Focus

- Re-running `make dev-seed` on an already-seeded DB must be idempotent across all four stages (reusing existing namespaces, repositories, and projects, and only creating tasks up to the target per-project count) — tested in Tasks 2 and 3.
- Unknown stage names in `--only` must fail fast with a descriptive error listing valid stage names before any stage runs — tested in Task 1.
- Zero counts (`--namespaces=0`, `--repos=0`, `--projects=0`, `--tasks=0`) must succeed as clean no-ops without panics or modulo-by-zero; negative counts must fail validation — tested in Tasks 1, 2, and 3.
- Running `--only=projects` or `--only=tasks` standalone on an already-seeded DB (when `State.Namespaces` or `State.Projects` wasn't populated by an earlier stage in the same invocation) must discover existing non-default namespaces / projects via the services rather than silently seeding nothing — tested in Tasks 2 and 3.
- Generated project keys must never collide or violate the 2–5 char uppercase rule, and status transitions must never emit `ErrInvalidTransition` — tested in Tasks 1 and 3.

---

### Task 1: Core `devseed` Runner, Options, and Deterministic Catalog

**Files:**
- Create: `api/internal/devseed/runner.go`
- Create: `api/internal/devseed/catalog.go`
- Test: `api/internal/devseed/runner_test.go`
- Test: `api/internal/devseed/catalog_test.go`

**Interfaces:**
- Consumes: `github.com/aidan-bailey/weaver/internal/model` (`AuthInfo`, `Namespace`, `SourceRepo`, `Project`, `WorkItem`, `ValidNamespaceIcons`, `ValidNamespaceColors`, `WorkItemTypeTask`, `WorkItemTypeBug`, `WorkItemTypeEpic`, `PriorityCritical`, `PriorityHigh`, `PriorityMedium`, `PriorityLow`).
- Produces:
  - `devseed.Options` (`Seed int64`, `Namespaces int`, `ReposPerNamespace int`, `ProjectsPerNamespace int`, `TasksPerProject int`, `Only []string`) with `DefaultOptions() Options` and `(o Options) Validate() error`.
  - `devseed.State` (`Options Options`, `Rand *rand.Rand`, `Actor *model.AuthInfo`, `Namespaces []model.Namespace`, `ReposByNamespace map[uuid.UUID][]model.SourceRepo`, `Projects []SeededProject`, `WorkItems []model.WorkItem`).
  - `devseed.SeededProject` (`Namespace model.Namespace`, `Project model.Project`, `RepoIDs []uuid.UUID`).
  - `devseed.Stage` interface (`Name() string`, `Run(ctx context.Context, state *State) error`).
  - `devseed.Runner` with `NewRunner(stages ...Stage) *Runner` and `(r *Runner) Run(ctx context.Context, actor *model.AuthInfo, opts Options) (*State, error)`.
  - `devseed.ParseStageFilter(raw string) []string`.
  - `devseed.Catalog` helpers: `PickNamespaceSpecs(rng *rand.Rand, count int) []NamespaceSpec`, `PickRepoSpecs(rng *rand.Rand, nsSlug string, count int) []RepoSpec`, `PickProjectSpecs(rng *rand.Rand, nsSlug string, count int, usedKeys map[string]bool) []ProjectSpec`, `PickWorkItemSpec(rng *rand.Rand, projectKey string, index int) WorkItemSpec`.

- [ ] **Step 1: Write failing tests for `Options`, `ParseStageFilter`, and `Runner` in `api/internal/devseed/runner_test.go`**

Write unit tests covering:
- `TestDefaultOptions_Valid`: `DefaultOptions().Validate()` returns `nil` and has positive defaults (`Namespaces: 2`, `ReposPerNamespace: 2`, `ProjectsPerNamespace: 2`, `TasksPerProject: 8`, `Seed: 42`).
- `TestOptions_Validate_NegativeCounts`: negative `Namespaces`, `ReposPerNamespace`, `ProjectsPerNamespace`, or `TasksPerProject` returns an error.
- `TestParseStageFilter`: trims whitespace, drops empty segments (`" namespaces, ,tasks " -> []string{"namespaces", "tasks"}`), empty string returns `nil`.
- `TestRunner_Run_OrderedAndFiltered`: executes registered mock stages in order; when `opts.Only = []string{"projects"}`, runs only `projects` and skips `namespaces`.
- `TestRunner_Run_UnknownOnlyStage`: `opts.Only = []string{"bogus"}` fails before any stage's `Run` is called, with an error mentioning `"bogus"` and valid stage names.
- `TestRunner_Run_ZeroCountsAndDeterministicSeed`: running twice with the same `Seed` yields identical RNG sequences; zero counts still pass `Validate()` and initialize non-nil `State` maps (`ReposByNamespace`).
- `TestRunner_Run_PropagatesStageError`: wraps and stops on stage error; respects cancelled `context.Context`.

- [ ] **Step 2: Run tests to verify failure**

Run: `cd api && mise exec -- go test ./internal/devseed/... -v`
Expected: FAIL because package `devseed` has no Go files yet.

- [ ] **Step 3: Implement `api/internal/devseed/runner.go`**

Implement `Options`, `DefaultOptions`, `Validate`, `ParseStageFilter`, `SeededProject`, `State`, `Stage`, `Runner`, `NewRunner`, and `(r *Runner) Run(ctx context.Context, actor *model.AuthInfo, opts Options) (*State, error)`.
- Validate `actor != nil`, `opts.Validate()`, and check every name in `opts.Only` against the registered stage names before executing any stage.
- Construct `rand.New(rand.NewPCG(uint64(opts.Seed), uint64(opts.Seed)^0x9e3779b97f4a7c15))` (using `math/rand/v2`) on `State` so every run with the same seed is deterministic with no global RNG state.
- Log each stage start/completion through `log.Ctx(ctx)`.

- [ ] **Step 4: Write failing tests for deterministic catalog in `api/internal/devseed/catalog_test.go`**

Write unit tests covering:
- `TestPickNamespaceSpecs_ValidAndDeterministic`: for `count = 5` (more than any small static list, testing wrap/suffixing), all slugs match `^[a-z][a-z0-9-]{1,29}$`, icons are in `model.ValidNamespaceIcons`, colors are in `model.ValidNamespaceColors`, slugs are unique, and two calls with equal seed match exactly; `count = 0` returns empty slice without panic.
- `TestPickRepoSpecs_GenericURLs`: produces `count` unique generic git URLs (`https://git.weaver.local/<ns>/<name>.git`) and readable names; `count = 0` returns empty slice.
- `TestPickProjectSpecs_KeysAndCollisionAvoidance`: all keys match `^[A-Z][A-Z0-9]{1,4}$`, skip pre-populated keys in `usedKeys` (including reserved keys), and remain unique even when `count = 30`.
- `TestPickWorkItemSpec_VariedFields`: cycles/picks across valid types (`task`, `bug`, `epic`), priorities (`critical`, `high`, `medium`, `low`), non-empty titles/descriptions, labels, and target status buckets (`backlog`, `open`, `in_progress`, `done`).

- [ ] **Step 5: Implement `api/internal/devseed/catalog.go`**

Define `NamespaceSpec`, `RepoSpec`, `ProjectSpec`, `WorkItemSpec` and pure deterministic generators using word/template pools and `rng *rand.Rand` (returning empty slices cleanly on `count <= 0`). Ensure `PickProjectSpecs` always emits 2–5 character keys matching `^[A-Z][A-Z0-9]{1,4}$` and avoids `usedKeys` plus common reserved project keys (`API`, `SYS`, `ADMIN`, `NEW`, `ALL`).

- [ ] **Step 6: Run Task 1 tests and check coverage**

Run: `cd api && mise exec -- go test ./internal/devseed/... -v -race -cover`
Expected: PASS with >=80% coverage.

- [ ] **Step 7: Commit Task 1**

```bash
git add api/internal/devseed/runner.go api/internal/devseed/catalog.go api/internal/devseed/runner_test.go api/internal/devseed/catalog_test.go
git commit -m "feat(devseed): add extensible seed runner and deterministic catalog"
```

---

### Task 2: `namespaces` and `repositories` Stages

**Files:**
- Create: `api/internal/devseed/stage_namespaces.go`
- Create: `api/internal/devseed/stage_repositories.go`
- Test: `api/internal/devseed/stage_namespaces_test.go`
- Test: `api/internal/devseed/stage_repositories_test.go`

**Interfaces:**
- Consumes: `devseed.Stage`, `devseed.State`, `devseed.Options`, `devseed.PickNamespaceSpecs`, `devseed.PickRepoSpecs`, `service.CreateSourceRepoInput`, `model.*`.
- Produces:
  - Consumer interfaces in `devseed`:
    - `SettingStore`: `Set(ctx context.Context, info *model.AuthInfo, key string, value json.RawMessage) (*model.SystemSetting, error)`
    - `NamespaceStore`: `CreateNamespace(ctx context.Context, info *model.AuthInfo, slug, displayName string) (*model.Namespace, error)`, `UpdateNamespace(ctx context.Context, info *model.AuthInfo, slug string, newSlug, displayName, icon, color *string) (*model.Namespace, error)`, `GetNamespace(ctx context.Context, info *model.AuthInfo, slug string) (*model.Namespace, error)`, `ListUserNamespaces(ctx context.Context, info *model.AuthInfo) ([]model.Namespace, error)`
    - `SourceRepoStore`: `ListNamespaceRepos(ctx context.Context, info *model.AuthInfo, slug string, includeArchived bool) ([]model.SourceRepo, error)`, `CreateNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, input service.CreateSourceRepoInput) (*model.SourceRepo, error)`, `AssignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) (*model.SourceRepo, bool, error)`, `ListProjectRepos(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.SourceRepo, error)`
  - Constructors:
    - `NewNamespacesStage(settings SettingStore, namespaces NamespaceStore) *NamespacesStage` (`Name() == "namespaces"`)
    - `NewRepositoriesStage(namespaces NamespaceStore, repos SourceRepoStore) *RepositoriesStage` (`Name() == "repositories"`)
  - Populates `State.Namespaces` and `State.ReposByNamespace`.

- [ ] **Step 1: Write failing tests for `NamespacesStage` in `api/internal/devseed/stage_namespaces_test.go`**

Using in-package mocks for `SettingStore` and `NamespaceStore`:
- `TestNamespacesStage_CreatesAndEnablesSetting`: verifies `SettingNamespacesEnabled` is set to `true` (`json.RawMessage("true")`), creates `Options.Namespaces` namespaces, sets icon and color via `UpdateNamespace`, and stores them in `state.Namespaces`.
- `TestNamespacesStage_IdempotentReuse`: when `GetNamespace` finds an existing slug, skips `CreateNamespace` (no duplicate error) and appends the existing namespace to `state.Namespaces`.
- `TestNamespacesStage_ZeroCount`: when `Options.Namespaces == 0`, returns `nil` without creating namespaces.
- `TestNamespacesStage_ErrorWrapping`: wraps errors from `SettingStore.Set` and `NamespaceStore.CreateNamespace`.

- [ ] **Step 2: Run test to verify failure**

Run: `cd api && mise exec -- go test ./internal/devseed/... -run TestNamespacesStage -v`
Expected: FAIL with undefined `NewNamespacesStage`.

- [ ] **Step 3: Implement `api/internal/devseed/stage_namespaces.go`**

Implement `SettingStore`, `NamespaceStore`, `NamespacesStage`, `NewNamespacesStage`, `(s *NamespacesStage) Name() string`, and `(s *NamespacesStage) Run(ctx context.Context, state *State) error`:
- Return early if `state.Options.Namespaces == 0`.
- Ensure `model.SettingNamespacesEnabled` is set to `true` via `s.settings.Set`.
- For each spec from `PickNamespaceSpecs`: look up via `GetNamespace`; if `errors.Is(err, model.ErrNotFound)` create via `CreateNamespace` then apply `icon`/`color` via `UpdateNamespace`; otherwise reuse existing (or return wrapped error on unexpected failure). Append to `state.Namespaces`.

- [ ] **Step 4: Write failing tests for `RepositoriesStage` in `api/internal/devseed/stage_repositories_test.go`**

Using in-package mocks for `NamespaceStore` and `SourceRepoStore`:
- `TestRepositoriesStage_CreatesReposAndIdempotent`: creates up to `Options.ReposPerNamespace` generic repos per namespace in `state.Namespaces`; if a namespace already has matching URLs in `ListNamespaceRepos`, reuses them instead of failing on `ErrAlreadyExists`.
- `TestRepositoriesStage_StandaloneFallback`: when `state.Namespaces` is empty (e.g. `--only=repositories`), calls `ListUserNamespaces`, prefers non-default namespaces (`!ns.IsDefault`), and seeds repositories into them.
- `TestRepositoriesStage_ZeroCount`: when `Options.ReposPerNamespace == 0`, does nothing and returns `nil`.
- `TestRepositoriesStage_ErrorWrapping`: wraps errors from `ListNamespaceRepos` and `CreateNamespaceRepo`.

- [ ] **Step 5: Implement `api/internal/devseed/stage_repositories.go`**

Implement `SourceRepoStore`, `RepositoriesStage`, `NewRepositoriesStage`, `(s *RepositoriesStage) Name() string`, and `(s *RepositoriesStage) Run(ctx context.Context, state *State) error`:
- Return early if `state.Options.ReposPerNamespace == 0`.
- Resolve target namespaces: use `state.Namespaces` if non-empty, otherwise load via `resolveTargetNamespaces(ctx, s.namespaces, state.Actor)` (preferring non-default namespaces, falling back to all if only default exists).
- For each namespace, call `ListNamespaceRepos(ctx, state.Actor, ns.Slug, false)`, index existing by URL, and create missing repos via `CreateNamespaceRepo` from `PickRepoSpecs` until the namespace has at least `Options.ReposPerNamespace` repos (recording all in `state.ReposByNamespace[ns.ID]`).

- [ ] **Step 6: Run Task 2 tests and check coverage**

Run: `cd api && mise exec -- go test ./internal/devseed/... -v -race -cover`
Expected: PASS with >=80% coverage.

- [ ] **Step 7: Commit Task 2**

```bash
git add api/internal/devseed/stage_namespaces.go api/internal/devseed/stage_repositories.go api/internal/devseed/stage_namespaces_test.go api/internal/devseed/stage_repositories_test.go
git commit -m "feat(devseed): add namespaces and repositories seed stages"
```

---

### Task 3: `projects` and `tasks` Stages

**Files:**
- Create: `api/internal/devseed/stage_projects.go`
- Create: `api/internal/devseed/stage_tasks.go`
- Test: `api/internal/devseed/stage_projects_test.go`
- Test: `api/internal/devseed/stage_tasks_test.go`

**Interfaces:**
- Consumes: `devseed.Stage`, `devseed.State`, `devseed.SeededProject`, `devseed.NamespaceStore`, `devseed.SourceRepoStore`, `devseed.PickProjectSpecs`, `devseed.PickWorkItemSpec`, `service.CreateWorkItemInput`, `service.UpdateWorkItemInput`, `model.ContextWithNamespaceID`, `model.NamespaceIDFromContext`, `model.WorkItemFilter`, `model.WorkItemList`.
- Produces:
  - Consumer interfaces in `devseed`:
    - `ProjectStore`: `Create(ctx context.Context, info *model.AuthInfo, name, key string, description *string, defaultWorkflowID *uuid.UUID) (*model.Project, error)`, `List(ctx context.Context, info *model.AuthInfo) ([]model.Project, error)`
    - `WorkItemStore`: `Create(ctx context.Context, info *model.AuthInfo, projectKey string, input service.CreateWorkItemInput) (*model.WorkItem, error)`, `List(ctx context.Context, info *model.AuthInfo, projectKey string, filter *model.WorkItemFilter) (*model.WorkItemList, error)`, `Update(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input service.UpdateWorkItemInput) (*model.WorkItem, error)`
  - Constructors:
    - `NewProjectsStage(namespaces NamespaceStore, projects ProjectStore, repos SourceRepoStore) *ProjectsStage` (`Name() == "projects"`)
    - `NewTasksStage(namespaces NamespaceStore, projects ProjectStore, repos SourceRepoStore, items WorkItemStore) *TasksStage` (`Name() == "tasks"`)
  - Populates `State.Projects` and `State.WorkItems`.

- [ ] **Step 1: Write failing tests for `ProjectsStage` in `api/internal/devseed/stage_projects_test.go`**

Using in-package mocks for `NamespaceStore`, `ProjectStore`, and `SourceRepoStore`:
- `TestProjectsStage_CreatesProjectsInNamespaceContextAndAssignsRepos`: asserts `ProjectStore.Create` receives a `ctx` where `model.NamespaceIDFromContext(ctx) == ns.ID`, creates up to `Options.ProjectsPerNamespace` projects, assigns repos from `state.ReposByNamespace[ns.ID]` via `AssignProjectRepo` (passing `nsCtx`), and appends `SeededProject` to `state.Projects`.
- `TestProjectsStage_IdempotentReuse`: when `ProjectStore.List(nsCtx, actor)` already contains projects in the namespace (e.g. 2 existing when `ProjectsPerNamespace == 2`), does not create duplicates, still ensures repo assignments and populates `state.Projects`.
- `TestProjectsStage_StandaloneFallback`: when `state.Namespaces` and `state.ReposByNamespace` are empty (`--only=projects`), loads namespaces via `ListUserNamespaces` and repos via `ListNamespaceRepos`, then creates/assigns projects.
- `TestProjectsStage_ZeroCount`: when `Options.ProjectsPerNamespace == 0`, returns `nil` without calling `Create`.

- [ ] **Step 2: Run test to verify failure**

Run: `cd api && mise exec -- go test ./internal/devseed/... -run TestProjectsStage -v`
Expected: FAIL with undefined `NewProjectsStage`.

- [ ] **Step 3: Implement `api/internal/devseed/stage_projects.go`**

Implement `ProjectStore`, `ProjectsStage`, `NewProjectsStage`, `(s *ProjectsStage) Name() string`, and `(s *ProjectsStage) Run(ctx context.Context, state *State) error`:
- Return early if `state.Options.ProjectsPerNamespace == 0`.
- Resolve namespaces (from `state.Namespaces` or `resolveTargetNamespaces`).
- For each namespace, create `nsCtx := model.ContextWithNamespaceID(ctx, ns.ID)`, call `s.projects.List(nsCtx, state.Actor)` to find existing projects and `usedKeys`, generate specs for remaining count via `PickProjectSpecs`, call `s.projects.Create(nsCtx, ...)`, look up available namespace repos (`state.ReposByNamespace[ns.ID]` or `s.repos.ListNamespaceRepos`), assign up to 2 repos per project via `s.repos.AssignProjectRepo(nsCtx, state.Actor, proj.Key, repoID)`, and append `SeededProject` to `state.Projects`.

- [ ] **Step 4: Write failing tests for `TasksStage` in `api/internal/devseed/stage_tasks_test.go`**

Using in-package mocks for `NamespaceStore`, `ProjectStore`, `SourceRepoStore`, and `WorkItemStore`:
- `TestTasksStage_CreatesAndTransitionsItemsWithRepos`: creates `Options.TasksPerProject` work items per project inside `model.ContextWithNamespaceID(ctx, sp.Namespace.ID)`, links a repo from `sp.RepoIDs` on a subset, sets `AssigneeID` to `&actor.UserID` on a subset, and records valid `Task Workflow` transition sequences (`open`, `in_progress`, `in_progress -> in_review -> done`) via `WorkItemStore.Update`.
- `TestTasksStage_IdempotentTopUp`: when `WorkItemStore.List` reports `Total == Options.TasksPerProject`, creates 0 new items; when `Total == 3` and `TasksPerProject == 8`, creates only 5 items.
- `TestTasksStage_StandaloneFallback`: when `state.Projects` is empty (`--only=tasks`), discovers namespaces via `ListUserNamespaces`, projects via `List(nsCtx, actor)`, and assigned repos via `ListProjectRepos(nsCtx, actor, proj.Key)`, then seeds tasks; returns a clear error if no projects exist.
- `TestTasksStage_ZeroCount`: when `Options.TasksPerProject == 0`, returns `nil` without listing or creating items.

- [ ] **Step 5: Implement `api/internal/devseed/stage_tasks.go`**

Implement `WorkItemStore`, `TasksStage`, `NewTasksStage`, `(s *TasksStage) Name() string`, and `(s *TasksStage) Run(ctx context.Context, state *State) error`:
- Return early if `state.Options.TasksPerProject == 0`.
- Resolve `[]SeededProject`: use `state.Projects` if non-empty, otherwise load non-default namespaces + projects + `ListProjectRepos` (returning a wrapped error if zero projects are found).
- For each `SeededProject`, build `nsCtx := model.ContextWithNamespaceID(ctx, sp.Namespace.ID)`, call `s.items.List(nsCtx, state.Actor, sp.Project.Key, &model.WorkItemFilter{Limit: 1})` to inspect `existing.Total`. For `i := existing.Total; i < state.Options.TasksPerProject; i++`, build `CreateWorkItemInput` from `PickWorkItemSpec` (setting `RepositoryIDs` from `sp.RepoIDs` when non-empty and assigning some items to `&state.Actor.UserID`), call `s.items.Create`, then step through valid `Task Workflow` transitions via `s.items.Update` (`[]string{"open"}`, `[]string{"in_progress"}`, or `[]string{"in_progress", "in_review", "done"}`) and append to `state.WorkItems`.

- [ ] **Step 6: Run Task 3 tests and check coverage**

Run: `cd api && mise exec -- go test ./internal/devseed/... -v -race -cover`
Expected: PASS with >=80% coverage across `api/internal/devseed`.

- [ ] **Step 7: Commit Task 3**

```bash
git add api/internal/devseed/stage_projects.go api/internal/devseed/stage_tasks.go api/internal/devseed/stage_projects_test.go api/internal/devseed/stage_tasks_test.go
git commit -m "feat(devseed): add projects and tasks seed stages"
```

---

### Task 4: `api/cmd/seed` Entrypoint, `Makefile` Target, and `README_DEV.md`

**Files:**
- Create: `api/cmd/seed/main.go`
- Test: `api/cmd/seed/main_test.go`
- Modify: `Makefile:180-190`
- Modify: `README_DEV.md:56-70`

**Interfaces:**
- Consumes: `devseed.NewRunner`, `devseed.DefaultOptions`, `devseed.ParseStageFilter`, `devseed.NewNamespacesStage`, `devseed.NewRepositoriesStage`, `devseed.NewProjectsStage`, `devseed.NewTasksStage`, `config.Load`, `database.Connect`, `database.Migrate`, `workers.NoopPublisher` / `workers.NewNATSPublisher`.
- Produces:
  - `api/cmd/seed` CLI supporting flags: `-seed` (`int64`, default `42`), `-namespaces` (`int`, default `2`), `-repos` (`int`, default `2`), `-projects` (`int`, default `2`), `-tasks` (`int`, default `8`), `-only` (`string`, comma-separated stage names).
  - `make dev-seed` target in `Makefile` (`SEED_ARGS ?=`).

- [ ] **Step 1: Write failing tests for CLI flag parsing and actor resolution in `api/cmd/seed/main_test.go`**

Test pure helpers extracted in `api/cmd/seed/main.go`:
- `TestParseFlags`: parses `-seed=99 -namespaces=3 -repos=4 -projects=2 -tasks=10 -only=namespaces,tasks` into `devseed.Options`.
- `TestResolveAdminActor`: resolves admin user by `AdminEmail` when present, falls back to first `model.RoleAdmin` in `ListAll` when `AdminEmail` is empty, and returns an error when no admin user exists.

- [ ] **Step 2: Run test to verify failure**

Run: `cd api && mise exec -- go test ./cmd/seed/... -v`
Expected: FAIL because `api/cmd/seed` has no Go files yet.

- [ ] **Step 3: Implement `api/cmd/seed/main.go`**

Implement `parseFlags(args []string) (devseed.Options, error)` and `resolveAdminActor(ctx context.Context, users seedUserLookup, adminEmail string) (*model.AuthInfo, error)` plus `main()`:
- Load config (`config.Load()`), configure zerolog (`applog.Setup(cfg.LogLevel, cfg.LogFormat, "seed")`), connect DB, run `database.Migrate(ctx, db)`.
- Wire repositories & services matching `api/cmd/server/main.go` (including running the same idempotent baseline seeds: `SeedAdminUser` if configured, `SeedDefaultWorkflows`, `SeedDefaultTypeWorkflows`, `SeedExistingProjectTypeWorkflows`, `SeedDefaultNamespace`, `SeedDefaultLimits`, `SeedDefaultDenyLists`, and optional NATS publisher falling back to `workers.NoopPublisher`, plus `FeatureFlagCache` for embeddings).
- Resolve admin actor via `resolveAdminActor`, build `devseed.NewRunner(NewNamespacesStage(...), NewRepositoriesStage(...), NewProjectsStage(...), NewTasksStage(...))`, call `runner.Run(ctx, actor, opts)`, and log created counts.

- [ ] **Step 4: Add `dev-seed` target to `Makefile` and document in `README_DEV.md`**

In `Makefile` under `# --- Development ---` (around line 188):
```makefile
SEED_ARGS ?=

dev-seed: check-env check-tools-api dev-services ## Seed dev database with sample namespaces, repositories, projects, and tasks
	set -a && . ./.env && set +a && cd api && go run ./cmd/seed $(SEED_ARGS)
```
In `README_DEV.md` under `## Getting Started`: add `make dev-seed` and an example passing `SEED_ARGS="-tasks 20"`.

- [ ] **Step 5: Run all Go tests and docs lint**

Run:
- `make test-api`
- `make lint-docs`
Expected: `api/internal/devseed` and `api/cmd/seed` pass with `-race -cover`, `api/internal/devseed` >= 80% coverage, and `make lint-docs` passes cleanly.

- [ ] **Step 6: Commit Task 4**

```bash
git add api/cmd/seed/main.go api/cmd/seed/main_test.go Makefile README_DEV.md
git commit -m "feat(devseed): add cmd/seed CLI and make dev-seed target"
```

---

## Self-Review Checklist (verify before execution)
- Every requirement in `2026-12-01-dev-mock-data-generator-design.md` maps to a task: composable `Stage`/`State` pipeline (Task 1), `namespaces` + `repositories` with `SettingNamespacesEnabled` and offline-safe `generic` URLs (Task 2), `projects` + `tasks` with namespace context, repo assignment/linking, and valid workflow transitions (Task 3), `api/cmd/seed` + `make dev-seed` + `README_DEV.md` (Task 4).
- All 5 `Review Focus` scenarios have explicit tests in Tasks 1–3.
- `api/CLAUDE.md` rules respected: constructor DI, no `init()`, `context.Context` first arg, `log.Ctx(ctx)`, wrapped errors, in-package mocks, 80%+ coverage.
