# Code Intelligence (Serena Service) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A `serena` compose profile runs one read-only Serena instance per repository whose new "code intelligence" switch is on, over a default-branch checkout cloned from its mirror, and reports each instance's state, commit and memory.

**Architecture:** A boolean on `source_repositories` is set through the existing repository `PATCH` by system administrators. Each mirror tick the worker writes the enabled-and-wanted repositories to `<MIRROR_DIR>/code-intelligence.json`. A Go supervisor (`api/cmd/serena`, `api/internal/codeintel`) in its own container reads that list and the mirrors from a read-only mount, keeps a `git clone --shared` checkout per repository, installs dependencies, runs one `serena` process each, and serves `/repos/<id>/mcp`, `/status` and `/health` on `:9140` behind a bearer token, on a compose network only the API joins.

**Tech Stack:** Go 1.25 (chi, database/sql + lib/pq, zerolog, `net/http/httputil`), the `git` CLI, Serena (Python, pinned) with gopls, typescript-language-server and Pyright, uv, npm, Docker Compose, React + TanStack Query + i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-11-code-intelligence-serena-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-642]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A` / `git commit -a`.
- Run Go and npm through `nix develop -c` (mise is absent on this machine). Builds and test runs go through loom's queue in the foreground, with a memory claim: `loom job run --mem 3 -d "<what>" -- nix develop -c bash -c 'cd api && go test ./internal/codeintel/... -race'`. E2E: `--lock weaver-e2e --mem 4`. Image builds: `--mem 4 --io`.
- API changes are additive only. A source repository is serialized only through `toSourceRepoResponse`; `model.SourceRepo` gets no JSON tags. Times UTC. Wrap errors with `%w`. Log through `log.Ctx(ctx)` in services and the injected zerolog logger in workers and the supervisor. 80% coverage per package.
- Names, verbatim: column `code_intelligence`; JSON field `code_intelligence`; error key `code_intelligence_admin_only` (403), translated as `errors.code_intelligence_admin_only` in all nine locale files (`web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`); public setting `code_intelligence_available`; env `SERENA_URL`, `SERENA_TOKEN`, `SERENA_POLL_INTERVAL` (default `30s`), `SERENA_MEMORY_LIMIT`; list file `code-intelligence.json`; port `9140`; data root `/var/lib/serena` with `checkouts/<id>`, `instances/<id>`, `cache/`; compose service, profile, network `serena`; volume `serena_data`; response header `X-Weaver-Commit`.
- The three tools, exactly: `get_symbols_overview`, `find_symbol`, `find_referencing_symbols`.
- States, exactly: `preparing`, `starting`, `ready`, `error`, `unsupported`. Dependency results per kind (`go`, `node`, `python`), exactly: `ok` (ran, or carried from an earlier successful run), `failed`, `skipped` (the repository has nothing of that kind).
- The supervisor never passes `SERENA_TOKEN`, or any variable it did not build, to a child process. Child environments are built from scratch.
- Nothing from a repository configures Serena: `.serena/project.yml` is overwritten and `.serena/project.local.yml` deleted before every start.
- Before writing code against Serena, uv or npm flags, check the current docs (Context7: `/oraios/serena`). The spec's Serena facts were checked on 2026-12-10 against v2.1.0.
- **Two clarifications of the spec:** (1) `rss_bytes` and stopping cover the instance's process *tree* (walk `/proc/*/stat` parent ids), not only its process group, because language servers may start in their own session. (2) `code_intelligence_available` is always present in the public settings, `false` when the service is not configured, as `loom_enabled` is.

## Review Focus

1. **A repository commits its own `.serena/project.yml` with an `activation_command`, or a `project.local.yml`.** The instance starts with the supervisor's file and no local override. Task 7's `TestWriteSerenaFiles_OverwritesCommittedConfig` pins this.
2. **A Serena upgrade adds or renames a default tool.** The instance is `error`, never `ready`, and is stopped. Task 7's `TestStart_ExtraToolIsError` pins this.
3. **The mirror's default branch is force-pushed and the old objects are pruned.** The checkout is deleted and cloned again, and the instance comes back on the new head. Task 5's `TestSync_ReclonesBrokenCheckout` pins this.
4. **The list is half-written, malformed, or a newer version.** Running instances are left alone and nothing is deleted. Task 4's `TestRead_Invalid` and Task 8's `TestReconcile_MalformedListChangesNothing` pin this.
5. **A caller without the token, or with a path that escapes `/repos/<id>/mcp`.** 401, and an id that is not a listed UUID is 404 before any proxying. Task 8's `TestHandler_Auth` and `TestHandler_ProxyPaths` pin this.

---

### Task 1: Schema, model and repository

**Files:**
- Create: `api/internal/database/migrations/<next>_source_repo_code_intelligence.up.sql`, `.down.sql` (from `nix develop -c make migrate-new name=source_repo_code_intelligence`; never pick the number by hand)
- Modify: `api/internal/model/source_repo.go`, `api/internal/repository/source_repo.go`, `api/internal/repository/repo_mirror.go`
- Test: `api/internal/repository/source_repo_test.go`, `api/internal/repository/repo_mirror_test.go`

**Interfaces:**
- Produces: `model.SourceRepo.CodeIntelligence bool`; `model.CodeIntelligenceRepo struct { ID uuid.UUID; Name string }`; `func (r *RepoMirrorRepository) ListCodeIntelligence(ctx context.Context) ([]model.CodeIntelligenceRepo, error)`.

- [ ] **Step 1: Write the failing tests**, in the style of the neighbouring tests in each file. `TestSourceRepoColumns_IncludeCodeIntelligence`: `sourceRepoColumns` contains `sr.code_intelligence` and a scanned row sets `CodeIntelligence`. `TestUpdate_WritesCodeIntelligence`: the `UPDATE` sets `code_intelligence` from the model. `TestListCodeIntelligenceQuery_Shape`: the query contains `sr.code_intelligence`, the whole `mirrorWantedSQL`, `COALESCE(NULLIF(sr.full_name, ''), sr.name)` and `ORDER BY sr.id`.
- [ ] **Step 2: Run them and see them fail.** `loom job run --mem 3 -d "repository tests" -- nix develop -c bash -c 'cd api && go test ./internal/repository/ -run "CodeIntelligence|Update_" -race'`. Expected: FAIL to compile.
- [ ] **Step 3: Implement.** Up: `ALTER TABLE source_repositories ADD COLUMN code_intelligence BOOLEAN NOT NULL DEFAULT false;`. Down drops it. Add the column to `sourceRepoColumns` and `scanSourceRepo` (after `loom_workspace`), and to `Update`'s `SET`. `ListCodeIntelligence` selects id and name `FROM source_repositories sr WHERE sr.code_intelligence AND (mirrorWantedSQL) ORDER BY sr.id`.
- [ ] **Step 4: Run them**, then prove the SQL against Postgres as `docs/claude/checking-sql-against-postgres.md` says. Expected: PASS.
- [ ] **Step 5: Commit** the migration pair, the model and the repository files: `[ADEVT-642] Schema: a code_intelligence switch on source repositories`.

### Task 2: The switch in the API

**Files:**
- Modify: `api/internal/service/source_repo.go`, `api/internal/handler/source_repo.go`, `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`
- Test: `api/internal/service/source_repo_test.go`, `api/internal/handler/source_repo_test.go`

**Interfaces:**
- Consumes: `model.SourceRepo.CodeIntelligence` (Task 1).
- Produces: `service.UpdateSourceRepoInput.CodeIntelligence *bool`; request and response JSON field `code_intelligence` (bool).

- [ ] **Step 1: Write the failing handler tests** (real `SourceRepoService` over the package's mocks, sent through the router as the neighbouring `UpdateNamespace` tests do):
  - `TestUpdateNamespace_CodeIntelligence_SystemAdmin`: `{"code_intelligence":true}` → 200, body `code_intelligence: true`, stored model true; then `false` clears it.
  - `TestUpdateNamespace_CodeIntelligence_NamespaceAdminForbidden`: a namespace admin sends `{"name":"x","code_intelligence":true}` → 403 with key `code_intelligence_admin_only`; the repository mock saw no `Update` (the name did not change either).
  - `TestUpdateNamespace_CodeIntelligence_AbsentUnchanged`: `{"name":"x"}` on a repository with the switch on leaves it on.
  - `TestUpdateNamespace_CodeIntelligence_NotBoolean`: `{"code_intelligence":"yes"}` → 400.
  - `TestGetNamespace_CarriesCodeIntelligence`: the response has the field, `false` by default.
- [ ] **Step 2: Run them and see them fail.** `loom job run --mem 3 -d "handler tests" -- nix develop -c bash -c 'cd api && go test ./internal/handler/ ./internal/service/ -run "CodeIntelligence" -race'`.
- [ ] **Step 3: Implement.** Request field `CodeIntelligence *bool \`json:"code_intelligence,omitempty"\``; response field after `LoomWorkspace`, mapped in `toSourceRepoResponse`. In `UpdateNamespaceRepo`, straight after `repoInNamespace` and before any field is applied: if `input.CodeIntelligence != nil && info.GlobalRole != model.RoleAdmin`, return `model.NewKeyedError(model.ErrForbidden, "code_intelligence_admin_only", "only a system administrator can change code intelligence", nil)`. Add `errors.code_intelligence_admin_only` to all nine locale files (en: "Only a system administrator can change code intelligence.").
- [ ] **Step 4: Run** both packages in full with `-race -cover`, and `nix develop -c bash -c 'cd web && npx vitest run src/i18n'`. Expected: PASS, coverage held.
- [ ] **Step 5: Commit:** `[ADEVT-642] API: system administrators set code_intelligence on a repository`.

### Task 3: Configuration and availability

**Files:**
- Create: `api/internal/config/serena.go`, `api/internal/config/serena_test.go`
- Modify: `api/internal/handler/system_setting.go`, `api/cmd/server/main.go`, `docker-compose.e2e.yml`
- Test: `api/internal/handler/system_setting_test.go`

**Interfaces:**
- Produces: `type config.Serena struct { URL, Token string }`; `func config.LoadSerena(getenv func(string) string) (*Serena, error)` (nil, nil when both unset; an error naming the missing one for a partial set; URL without a trailing slash); `func (h *SystemSettingHandler) SetCodeIntelligenceAvailable(on bool)`; public settings key `code_intelligence_available`.

- [ ] **Step 1: Write the failing tests.** `TestLoadSerena`: both set, neither set, each one alone (modelled on `graphiti_test.go`). `TestGetPublic_CodeIntelligenceAvailable`: `false` by default, `true` after `SetCodeIntelligenceAvailable(true)`.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** In `main.go`, load the config beside `LoadGraphiti`, exit on error as that does, and call `systemSettings.SetCodeIntelligenceAvailable(serenaCfg != nil)` beside `SetLoomEnabled`. In `docker-compose.e2e.yml` give the `api` service `SERENA_URL: "http://serena-stub:9140"` and `SERENA_TOKEN: "e2e-serena-token"`; no such service runs, and the API never calls it in this item.
- [ ] **Step 4: Run** `go test ./internal/config/ ./internal/handler/ -race -cover` and `go build ./... && go vet ./...` through a loom job. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-642] API: SERENA_URL and SERENA_TOKEN, and code_intelligence_available in the public settings`.

### Task 4: The list file and the worker that writes it

**Files:**
- Create: `api/internal/codeintel/manifest/manifest.go`, `manifest_test.go`
- Modify: `api/internal/workers/repo_mirror.go`
- Test: `api/internal/workers/repo_mirror_test.go`

**Interfaces:**
- Consumes: `RepoMirrorRepository.ListCodeIntelligence` (Task 1).
- Produces, package `manifest`:
  - `const FileName = "code-intelligence.json"`, `const Version = 1`
  - `type Repository struct { ID uuid.UUID \`json:"id"\`; Name string \`json:"name"\` }`
  - `type List struct { Version int \`json:"version"\`; Repositories []Repository \`json:"repositories"\` }`
  - `var ErrInvalid = errors.New("invalid code intelligence list")`
  - `func Write(dir string, repos []Repository) (changed bool, err error)`
  - `func Read(dir string) (List, error)`
- The worker's `mirrorStore` interface gains `ListCodeIntelligence`.

- [ ] **Step 1: Write the failing tests.**
  - `TestWrite_RoundTrip`: `Write` then `Read` returns the repositories sorted by id, `Version == 1`, and `"repositories": []` (not `null`) for none.
  - `TestWrite_OnlyOnChange`: a second identical `Write` returns `changed == false` and leaves the file's modification time alone.
  - `TestWrite_Atomic`: after `Write`, the directory holds `code-intelligence.json` and no other new entry; the temporary name is `code-intelligence.json.new`.
  - `TestRead_Missing`: no file → an empty `List` and a nil error.
  - `TestRead_Invalid`: truncated JSON, `{"version":2,...}` and a non-UUID id each return an error that `errors.Is(err, ErrInvalid)`.
  - `TestMirrorTask_WritesList`: with a fake store returning two repositories, `Run` writes them to `cfg.Dir`; with none it writes an empty list.
  - `TestMirrorTask_ListSurvivesPrune`: the file is still there after `Run` with a store that knows no mirrors.
  - `TestMirrorTask_ListErrorDoesNotStopSyncs`: `ListCodeIntelligence` fails → `Run` returns an error that wraps it, and the due mirror was still claimed.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** `Write` marshals with the repositories sorted by id, compares with the bytes on disk, and otherwise writes `FileName+".new"` (mode `0644`, so the service's user can read it) and renames it. In `MirrorTask.Run`, before `t.prune`, call a new `t.writeList(ctx)` and append its error to `errs`.
- [ ] **Step 4: Run** `go test ./internal/codeintel/... ./internal/workers/ -race -cover` through a loom job. Expected: PASS, workers coverage held.
- [ ] **Step 5: Commit:** `[ADEVT-642] Worker: the mirror task writes the code intelligence list`.

### Task 5: Supervisor — checkouts and languages

**Files:**
- Create: `api/internal/codeintel/git.go`, `git_test.go`, `languages.go`, `languages_test.go`, `procgroup_unix.go`, `helpers_test.go`

**Interfaces:**
- Produces, package `codeintel`:
  - `type Git struct{ /* path env, timeout */ }`, `func NewGit(pathEnv string) *Git`
  - `type Head struct{ Branch, Commit string }`
  - `func (g *Git) MirrorHead(ctx context.Context, mirrorDir string) (head Head, ok bool, err error)` — `ok` is false when the mirror directory is missing or its `HEAD` branch has no commit yet.
  - `func (g *Git) CheckoutCommit(ctx context.Context, checkoutDir string) (string, error)` — `""` when there is no checkout.
  - `func (g *Git) Sync(ctx context.Context, mirrorDir, checkoutDir, commit string) error`
  - `func (g *Git) TrackedFiles(ctx context.Context, checkoutDir string) ([]string, error)`
  - `func (g *Git) ChangedFiles(ctx context.Context, checkoutDir, from, to string) ([]string, error)`
  - `func DetectLanguages(files []string) []string`, `const minLanguageFiles = 5`
  - `func ownGroup(cmd *exec.Cmd)` — own process group, killed as a group on context cancel (as `gitmirror.killGroupOnCancel`).
  - Test helper `newMirror(t) (dir string, commit func(files map[string]string) string)`: a bare repository under a temp dir whose `HEAD` points at `main`.

- [ ] **Step 1: Write the failing tests**, on real git repositories in `t.TempDir()`.
  - `TestMirrorHead`: returns `main` and the commit; `ok == false` for an empty mirror and for a missing directory.
  - `TestSync_ClonesShared`: the checkout holds the files at `commit`, `HEAD` is detached, and `.git/objects/info/alternates` names the mirror's objects.
  - `TestSync_UpdatesAndKeepsUntracked`: after a second commit and `Sync`, the tree matches the new commit and an untracked `node_modules/x` is still there.
  - `TestSync_ReclonesBrokenCheckout`: with the checkout's `.git/HEAD` corrupted, `Sync` succeeds and the tree matches.
  - `TestSync_ReadOnlyMirror`: with the mirror directory `chmod -R a-w`, clone and update still succeed.
  - `TestGit_Environment`: with `GIT_TRACE` and a marker variable set in the test process, the child sees neither (a stub `git` on the path dumps its environment).
  - `TestChangedFiles`: lists the paths that differ between two commits.
  - `TestDetectLanguages`: 10 `.go` + 6 `.ts`/`.tsx` + 4 `.py` → `["go","typescript"]`; a tie orders by name; no supported file → empty.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** Clone: `git clone --shared --no-checkout <mirror> <checkout>` then `git checkout --force --detach <commit>`. Update: `git fetch --force origin '+refs/heads/*:refs/remotes/origin/*'` then the same checkout. Any update failure removes the checkout and clones once. Every git call gets an environment built from scratch (`PATH`, `HOME` = a temp dir, `LC_ALL=C`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`, `GIT_TERMINAL_PROMPT=0`, `safe.directory=*` through `GIT_CONFIG_COUNT`), a 5 minute deadline, and `ownGroup`.
- [ ] **Step 4: Run** `go test ./internal/codeintel/ -race -cover`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-642] Supervisor: shared checkouts of a mirror's head, and language detection`.

### Task 6: Supervisor — dependencies

**Files:**
- Create: `api/internal/codeintel/deps.go`, `deps_test.go`

**Interfaces:**
- Consumes: `ownGroup` (Task 5).
- Produces:
  - `type Step struct { Kind string; Dir string; Commands [][]string; Manifests []string }` — `Kind` is `go`, `node` or `python`; `Dir` is relative to the checkout; `Manifests` are the tracked paths whose change reruns the step.
  - `func PlanSteps(files []string) []Step`
  - `type DepResult map[string]string`
  - `type Installer struct{ /* PathEnv, Home, CacheDir, Timeout, logger */ }`, `func NewInstaller(pathEnv, home, cacheDir string, logger zerolog.Logger) *Installer`
  - `func (i *Installer) Run(ctx context.Context, checkoutDir string, steps []Step, changed []string, last DepResult) DepResult`
  - `func childEnv(pathEnv, home, cacheDir string) []string`

- [ ] **Step 1: Write the failing tests.** Installers are recorder scripts named `go`, `npm` and `uv` in a temp dir used as `pathEnv`; each appends its working directory, arguments and environment to a log, and fails when a marker file exists.
  - `TestPlanSteps`: for `go.mod`, `api/go.mod`, `vendored/go.mod` + `vendored/vendor/modules.txt`, `web/package.json` + `web/package-lock.json`, `tools/package.json`, `pyproject.toml`, `svc/requirements.txt`, `node_modules/x/package.json`, `a/b/c/d/go.mod`: Go steps for `.` and `api` only (`go mod download`); Node `web` with `npm ci --ignore-scripts` and `tools` with `npm install --ignore-scripts --no-package-lock`; Python `.` and `svc`. Nothing under `node_modules`, `vendor`, `testdata` or a dot-directory, and nothing more than three directories deep. Order: go, node, python, then by directory.
  - `TestPlanSteps_Python`: commands are `uv venv .venv` then `uv pip install --python .venv --only-binary :all: -r pyproject.toml` (or `-r requirements.txt`).
  - `TestRun_Results`: all succeed → `{"go":"ok","node":"ok","python":"ok"}`; `npm` failing → `node: failed` with the Go and Python steps still run; a kind with no step → `skipped`.
  - `TestRun_SkipsUnchanged`: with `last` all `ok` and `changed = ["web/package-lock.json"]`, only the `web` step runs and the others stay `ok`; with `last["go"] == "failed"` the Go steps run again though nothing changed; with `last == nil` everything runs.
  - `TestRun_Timeout`: a step that sleeps past the installer's timeout is killed and recorded `failed`.
  - `TestChildEnv`: exactly `PATH`, `HOME`, `GOMODCACHE`, `GOCACHE`, `GOFLAGS=-modcacherw`, `GOTOOLCHAIN=auto`, `npm_config_cache`, `UV_CACHE_DIR`, `LC_ALL`; and with `SERENA_TOKEN` set in the test process, no recorded environment holds it.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** Default step timeout 10 minutes. Caches under `cacheDir` (`gomod`, `gobuild`, `npm`, `uv`). A failed command stops its step, not the run. Confirm the `uv pip install` flags against uv's current docs before pinning them in the test.
- [ ] **Step 4: Run** the package tests with `-race -cover`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-642] Supervisor: dependency installs that run no repository code`.

### Task 7: Supervisor — a Serena instance

**Files:**
- Create: `api/internal/codeintel/serena.go`, `serena_test.go`, `mcpprobe.go`, `mcpprobe_test.go`, `instance.go`, `instance_test.go`, `proctree_linux.go`, `proctree_test.go`, `testdata/fakeserena/main.go`

**Interfaces:**
- Consumes: `childEnv`, `ownGroup`.
- Produces:
  - `var AllowedTools = []string{"find_referencing_symbols", "find_symbol", "get_symbols_overview"}` (sorted)
  - `type InstanceSpec struct { ID uuid.UUID; Checkout, Home string; Languages []string }`
  - `func WriteSerenaFiles(spec InstanceSpec) (contextPath string, err error)`
  - `func SerenaArgv(bin string, spec InstanceSpec, contextPath string, port int) []string`
  - `func ProbeTools(ctx context.Context, baseURL string) ([]string, error)` — MCP `initialize`, `notifications/initialized`, `tools/list` over streamable HTTP at `baseURL + "/mcp"`, sorted names.
  - `type Instance struct{ /* … */ }`; `func StartInstance(ctx context.Context, bin string, spec InstanceSpec, env []string, logger zerolog.Logger) (*Instance, error)`; `func (i *Instance) Port() int`; `func (i *Instance) Languages() []string`; `func (i *Instance) Dropped() []string`; `func (i *Instance) Done() <-chan struct{}`; `func (i *Instance) RSS() int64`; `func (i *Instance) Stop()`
  - `func treeRSS(pid int) int64`, `func descendants(pid int) []int`
- `testdata/fakeserena`: a Go program built once in `TestMain`. It parses `start-mcp-server`'s flags, reads `fake.json` beside its own executable (`{"tools": [...], "broken_languages": [...], "env_dump": "<path>", "spawn_child": true}`), exits 1 if the project's `.serena/project.yml` lists a broken language, optionally starts a sleeping child in a new session, writes its environment to `env_dump`, and serves `initialize` and `tools/list` at `/mcp` on the given port.

- [ ] **Step 1: Write the failing tests.**
  - `TestWriteSerenaFiles`: `<Home>/serena_config.yml` has `agent_interface: tools`, `web_dashboard: false`, `gui_log_window: false`, `base_modes` holding `no-memories` and an empty `projects`; the context file has `single_project: true` and `fixed_tools` equal to `AllowedTools`; `<Checkout>/.serena/project.yml` has `project_name: <id>`, `language_servers` in order, `read_only: true`, `ignore_all_files_in_gitignore: true`, `ignored_paths` with `vendor/**` and `node_modules/**`, and no `activation_command` key.
  - `TestWriteSerenaFiles_OverwritesCommittedConfig`: a checkout that already holds `.serena/project.yml` with `activation_command: touch /tmp/pwned` and a `.serena/project.local.yml` ends with the supervisor's file and no local file.
  - `TestSerenaArgv`: `[bin, "start-mcp-server", "--transport", "streamable-http", "--host", "127.0.0.1", "--port", "<port>", "--project", <checkout>, "--context", <path>]`.
  - `TestProbeTools`: against an `httptest` server answering with `application/json`, and again with `text/event-stream`; the session id header from `initialize` is sent on later calls; a non-200 is an error.
  - `TestStart_Ready`: the fake lists the three tools → the instance is returned, `Languages()` is the full list, `Port()` answers.
  - `TestStart_ExtraToolIsError`: the fake lists a fourth tool (`execute_shell_command`) → an error naming it, and the process is gone.
  - `TestStart_MissingToolIsError`: two tools → error.
  - `TestStart_DropsLeastCommonLanguage`: languages `["go","typescript","python"]` with `python` broken → ready with `Languages() == ["go","typescript"]`, `Dropped() == ["python"]`; with `go` broken → an error after trying `["go"]` alone.
  - `TestStart_EnvHasNoToken`: `SERENA_TOKEN` set in the test process is absent from the fake's dumped environment, which holds `SERENA_HOME`.
  - `TestStop_KillsTree`: with `spawn_child`, after `Stop` neither the fake nor its new-session child is alive; `Done()` is closed.
  - `TestInstance_RSS`: positive for a running instance and no smaller than the fake's own resident size.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** `StartInstance` picks a free port by listening on `127.0.0.1:0` and closing; launches with `env` plus `SERENA_HOME=<Home>`; polls `ProbeTools` every second for up to 5 minutes or until the process exits; compares the names with `AllowedTools`. On a failed start with more than one language it rewrites the files without the last language and tries again. `Stop` collects `descendants` first, sends `SIGTERM` to the process group, waits 10 seconds, then `SIGKILL`s the group and every collected descendant still alive. Check Serena's current config keys (Context7 `/oraios/serena`) before fixing the YAML in the test; where a key differs from the spec, the docs win and the spec gets a line.
- [ ] **Step 4: Run** the package tests with `-race -cover`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-642] Supervisor: a Serena instance that is ready only with exactly the three read-only tools`.

### Task 8: Supervisor — reconcile loop, HTTP and the command

**Files:**
- Create: `api/internal/codeintel/supervisor.go`, `supervisor_test.go`, `server.go`, `server_test.go`, `api/cmd/serena/main.go`

**Interfaces:**
- Consumes: `manifest.Read`, `Git`, `DetectLanguages`, `PlanSteps`, `Installer`, `StartInstance`.
- Produces:
  - `type Config struct { MirrorDir, DataDir, Token, SerenaBin, PathEnv string; PollInterval time.Duration }`
  - `type RepoStatus struct { ID uuid.UUID \`json:"id"\`; Name string \`json:"name"\`; State string \`json:"state"\`; Branch string \`json:"branch"\`; Commit string \`json:"commit"\`; Languages []string \`json:"languages"\`; LanguagesDropped []string \`json:"languages_dropped"\`; Dependencies DepResult \`json:"dependencies"\`; RSSBytes int64 \`json:"rss_bytes"\`; Since time.Time \`json:"since"\`; Error string \`json:"error"\` }`
  - `func New(cfg Config, logger zerolog.Logger) *Supervisor`
  - `func (s *Supervisor) Reconcile(ctx context.Context)` — one pass.
  - `func (s *Supervisor) Run(ctx context.Context) error` — passes every `PollInterval` until `ctx` ends, then stops every instance.
  - `func (s *Supervisor) Status() []RepoStatus` — sorted by id.
  - `func (s *Supervisor) Handler() http.Handler`
- `api/cmd/serena`: `serena-supervisor serve`, reading `SERENA_TOKEN` (required: exit 1 without it), `MIRROR_DIR` (required), `SERENA_POLL_INTERVAL` (default `30s`), `SERENA_DATA_DIR` (default `/var/lib/serena`), `SERENA_ADDR` (default `:9140`), `SERENA_BIN` (default `serena`).

- [ ] **Step 1: Write the failing tests**, with real mirrors (Task 5's helper), the fake Serena and the recorder installers.
  - `TestReconcile_StartsListedRepo`: list one repository → after `Reconcile`, status `ready`, `branch: main`, the commit, `languages`, `dependencies`, a non-zero `since`, and `DataDir/checkouts/<id>` exists.
  - `TestReconcile_NewHead`: commit to the mirror → next pass the old process is gone, the status commit is the new one and `ready`.
  - `TestReconcile_UnlistedRemoves`: rewrite the list without it → instance stopped, `checkouts/<id>` and `instances/<id>` gone, absent from `Status()`. The same when the mirror directory is deleted while still listed.
  - `TestReconcile_MissingListIsEmpty`: delete the list → everything is removed.
  - `TestReconcile_MalformedListChangesNothing`: write `{` to the list → the instance still runs and the checkout is intact.
  - `TestReconcile_NoHeadWaits`: listed, mirror empty → no checkout, state `preparing`, then `ready` after a commit.
  - `TestReconcile_Unsupported`: a mirror of only `.rs` files → state `unsupported`, no process.
  - `TestReconcile_RestartsExited`: kill the fake → a later pass starts it again, not before a backoff (injected clock; 10 s doubling to 5 min).
  - `TestReconcile_ErrorState`: the fake lists a fourth tool → state `error` with the reason, retried under the same backoff.
  - `TestReconcile_RestartKeepsCheckout`: a second `Supervisor` over the same `DataDir`, with the mirror unchanged, starts the instance without running any installer, and its status carries the first one's `dependencies`.
  - `TestReconcile_OneAtATime`: two repositories listed → the installer log shows the second repository's steps start after the first's end.
  - `TestRun_StopsInstancesOnCancel`.
  - `TestHandler_Auth`: `/status` and `/repos/<id>/mcp` without a header, with a wrong token and with `Bearer` of another case → 401; `/health` needs none.
  - `TestHandler_Health`: 503 before the first pass, 200 after.
  - `TestHandler_Status`: the JSON shape above under `{"repositories": [...]}`, with `rss_bytes > 0` for a ready instance.
  - `TestHandler_ProxyPaths`: `POST /repos/<id>/mcp` reaches the instance's `/mcp` and the response carries `X-Weaver-Commit`; an unlisted UUID → 404; a non-UUID → 404; `/repos/<id>/other` → 404; a listed repository that is `preparing` → 503 with `{"error":"preparing"}` and `Retry-After`.
  - `TestHandler_ProxyStreams`: a `text/event-stream` response from the fake arrives chunk by chunk (flush interval `-1`).
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** One mutex guards the state map; `Reconcile` never holds it across git, installs or starts. Order within a pass: read the list (invalid → log and return), remove what is no longer listed, then for each listed repository in id order handle one transition. On a new head: stop, `Sync`, `TrackedFiles` → `DetectLanguages` and `PlanSteps` afresh (so a language dropped earlier is tried again), `ChangedFiles` (old → new), `Installer.Run`, `StartInstance`. After each prepare, write `instances/<id>/state.json` (`{"commit", "dependencies"}`) atomically; a checkout whose commit matches both the mirror's head and `state.json` needs only a start. `Since` changes with the state. The token is compared with `subtle.ConstantTimeCompare`. The supervisor logs each instance's RSS when it becomes ready and every ten minutes. `main.go` follows `api/cmd/assistant/main.go`: zerolog to stderr, `signal.NotifyContext`, an `http.Server` shut down on signal.
- [ ] **Step 4: Run** `go test ./internal/codeintel/... -race -cover` and `go build ./... && go vet ./...` through loom jobs. Expected: PASS, coverage ≥ 80%.
- [ ] **Step 5: Commit:** `[ADEVT-642] Supervisor: the reconcile loop, status, and the per-repository MCP proxy`.

### Task 9: Image, compose and CI

**Files:**
- Create: `docker/Dockerfile.serena`
- Modify: `docker-compose.yml`, `.env.template`, `.github/workflows/ci.yml`

**Interfaces:**
- Consumes: `./cmd/serena` (Task 8).
- Produces: image `ghcr.io/aidan-bailey/weaver/serena`; compose service `serena`.

- [ ] **Step 1: Write `docker/Dockerfile.serena`.** Build context `./api`, as the assistant's. Stages: `FROM golang:1.25-alpine AS builder` builds `/out/serena-supervisor`; `FROM golang:1.25-bookworm AS gotoolchain` runs `go install golang.org/x/tools/gopls@${GOPLS_VERSION}`; the runtime is `FROM node:22-bookworm-slim` with `git` and `ca-certificates`, `/usr/local/go` and `gopls` copied from `gotoolchain`, `uv` at `ARG UV_VERSION` (the value in `Dockerfile.graphiti`), Serena installed with uv at `ARG SERENA_VERSION` (the latest release when you build; 2.1.0 was checked), and `serena download-ls-dependencies go typescript python` run at build with `SERENA_HOME=/opt/serena`. A header comment says what each pin is and that they are runtime dependencies of this image only. User `serena` (uid 10001) owns `/var/lib/serena`. `ENTRYPOINT ["/usr/local/bin/serena-supervisor", "serve"]`, `EXPOSE 9140`. Make each instance's `SERENA_HOME` find the downloaded language servers (link them from `/opt/serena` in `WriteSerenaFiles`, behind a `Config`/`InstanceSpec` field with a test, if Serena has no key for it).
- [ ] **Step 2: Add the compose service.** `profiles: ["serena"]`; no `ports`; no `env_file`; `environment`: `SERENA_TOKEN=${SERENA_TOKEN:-}`, `SERENA_POLL_INTERVAL=${SERENA_POLL_INTERVAL:-}`, `MIRROR_DIR=/var/lib/weaver/mirrors`; volumes `repomirrors:/var/lib/weaver/mirrors:ro` and `serena_data:/var/lib/serena`; `networks: [serena]`; a healthcheck on `http://localhost:9140/health`; `restart: unless-stopped`; memory limit `${SERENA_MEMORY_LIMIT:-6G}` (Task 11 replaces the default with a measured one). Give `api` `networks: [default, serena]`. Declare `networks: { serena: {} }` and the `serena_data` volume. A comment block above the service, in the style of the Graphiti one, says what it runs, that only the API reaches it, and why it has its own network.
- [ ] **Step 3: `.env.template`**: a commented "Code intelligence (profile `serena`)" block with `SERENA_URL=http://serena:9140`, `SERENA_TOKEN=`, `SERENA_POLL_INTERVAL=30s`, `SERENA_MEMORY_LIMIT=6G`.
- [ ] **Step 4: CI.** Add `serena` to the three image lists in `.github/workflows/ci.yml` (the build, the push and the tagging loop).
- [ ] **Step 5: Verify.** `nix develop -c make check-toolchain` → passes. `docker compose --profile serena config -q` → no error. `loom job run --mem 4 --io -d "serena image" -- docker compose --profile serena build serena` → builds. `docker run --rm --entrypoint serena <image> tools list -q` prints tool names, and `docker run --rm --entrypoint sh <image> -c 'go version && gopls version && node --version && uv --version && git --version'` prints five versions.
- [ ] **Step 6: Commit:** `[ADEVT-642] The serena image and compose profile`.

### Task 10: The switch in the web app

**Files:**
- Create: `web/src/components/repositories/repositoryForm.ts`, `repositoryForm.test.ts`
- Modify: `web/src/api/repositories.ts`, `web/src/components/repositories/RepositoryFormModal.tsx`, `RepositoryCatalog.tsx`, `RepositorySummary.tsx`, `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`, `test/e2e/lib/api.ts`, `test/e2e/tests/projects/namespace-repositories.spec.ts`; any test fixture that builds a `SourceRepo` and no longer type-checks

**Interfaces:**
- Consumes: the API's `code_intelligence` field (Task 2) and `code_intelligence_available` (Task 3).
- Produces: `SourceRepo.code_intelligence: boolean`; `UpdateRepoInput.code_intelligence?: boolean`; `export function buildUpdateRepoInput(repo: SourceRepo, form: RepositoryFormValues, show: { loom: boolean; codeIntelligence: boolean }): UpdateRepoInput` with `RepositoryFormValues = { name: string; token: string; clearToken: boolean; loomWorkspace: string; codeIntelligence: boolean }`; modal prop `showCodeIntelligence?: boolean`; i18n keys `repositories.codeIntelligence` and `repositories.codeIntelligenceHint`.

- [ ] **Step 1: Write the failing Vitest tests** for `buildUpdateRepoInput`: an unchanged form gives `{}`; flipping the switch gives `{ code_intelligence: true }` and nothing else; with `show.codeIntelligence` false the key is never sent even when the value differs; the existing name, token, clear-token and loom cases behave as the modal's inline code does today.
- [ ] **Step 2: Run them and see them fail.** `nix develop -c bash -c 'cd web && npx vitest run src/components/repositories/repositoryForm.test.ts'`.
- [ ] **Step 3: Implement.** Move the modal's update-input logic into `buildUpdateRepoInput` and call it. Render a `Toggle` (`web/src/components/ui/Toggle.tsx`) labelled `repositories.codeIntelligence` with the hint below it, when editing and `showCodeIntelligence`. In `RepositoryCatalog`, `showCodeIntelligence` is `usePublicSettings().data?.code_intelligence_available === true && user?.global_role === 'admin'`. In `RepositorySummary`, a `Badge` with `repositories.codeIntelligence` when `repo.code_intelligence`, before the sync badges. English copy: "Code intelligence"; hint "Runs language servers over the default branch and downloads this repository's dependencies. Turn it on only for repositories you trust." Translate both in the other eight locale files.
- [ ] **Step 4: Run the web gate.** `loom job run --mem 4 -d "web gate" -- nix develop -c bash -c 'cd web && npm test && npm run lint && npm run typecheck'`. Expected: PASS, including i18n completeness.
- [ ] **Step 5: Add the E2E test** `'a system admin turns code intelligence on; a namespace admin is not offered it'` to `namespace-repositories.spec.ts`, following that file's fixtures: as the system admin, open a repository's edit modal, turn the switch on, save, see the badge on the row, reload, see it still; as a namespace admin of the same namespace, open the modal and assert the switch is absent, and assert through the API helper that `{ code_intelligence: true }` answers 403. Extend `updateNamespaceRepository`'s data type and `SourceRepoResponse` in `test/e2e/lib/api.ts`.
- [ ] **Step 6: Run it** as `docs/claude/e2e-one-spec-docker.md` says, under `loom job run --lock weaver-e2e --mem 4`. Expected: PASS, and the other tests in the file still pass.
- [ ] **Step 7: Commit:** `[ADEVT-642] Web: the code intelligence switch and badge`.

### Task 11: The real service, the measurement and the docs

**Files:**
- Create: `docs/claude/checking-the-serena-service.md`
- Modify: `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md`, `MANUAL_INSTALL.md`, `RELEASE_NOTES.md`, `api/CLAUDE.md`, `docker-compose.yml` (the measured default), `.env.template`, the spec (any line the build corrected)

- [ ] **Step 1: Get the owner's go-ahead** to read the running install's `repomirrors` volume. Nothing is written to it.
- [ ] **Step 2: Stand up the check, outside the worktree's tree.** In a scratch directory: a compose project of its own (`-p weaver-serena-check`) with a fresh `repomirrors` volume; copy the weaver, loom and warper mirrors into it from the live volume mounted read-only (`docker run --rm -v <live>:/src:ro -v weaver-serena-check_repomirrors:/dst alpine cp -a …`); write `code-intelligence.json` there by hand with those three ids, exactly as the worker would; start only the `serena` service (`--no-deps`) with a throwaway `SERENA_TOKEN`. Check free space on `/tb` first: the image, three working trees and their dependencies need several GB.
- [ ] **Step 3: Check "done when".** From a container on the `serena` network, with the token: `/status` shows all three `ready` at their mirror's head with the expected languages (weaver `go`, `typescript`; loom `go` and `python` if it has five Python files; warper `python`). Through `/repos/<id>/mcp`, call `find_symbol` for a symbol known to exist in each (weaver: `MirrorTask`; pick one each for loom and warper from their mirrors), and `find_referencing_symbols` for one that crosses a dependency import. `tools/list` returns exactly the three tools. A request without the token is 401.
- [ ] **Step 4: Check a head move.** In the scratch mirror, `git update-ref` weaver's `main` back one commit: within two poll intervals the repository goes `preparing` → `ready` at the older commit; restore it and watch it return.
- [ ] **Step 5: Check isolation.** From inside the `serena` container: `postgres`, `nats` and `minio` do not resolve; the environment of a running `serena` process (`/proc/<pid>/environ`) holds no `SERENA_TOKEN`.
- [ ] **Step 6: Record memory.** Note each repository's `rss_bytes` once ready and again after the queries, and the container's total (`docker stats --no-stream`). Set the compose default for `SERENA_MEMORY_LIMIT` to the three-repository total plus headroom, rounded up to a whole GB.
- [ ] **Step 7: Tear the check down** (`docker compose -p weaver-serena-check down -v`).
- [ ] **Step 8: Write the docs.** `docs/ARCHITECTURE.md`: a "Code intelligence" section (the switch and who may set it, the list file, the supervisor's loop and states, what it answers, the network). `MANUAL_INSTALL.md`: a section for the profile, its four variables, the measured memory per repository, the trust warning, and that an install running its own copy of the compose file must add the service, the `serena` network and the `serena_data` volume by hand. `RELEASE_NOTES.md`: the feature. `docs/claude/checking-the-serena-service.md` (Symptom, Cause, Rule, then Steps 2–7 as the procedure and its traps), listed in `INDEX.md`. `api/CLAUDE.md`: a rule in the file's shape that the supervisor builds every child's environment from scratch and overwrites the repository's Serena config, **Enforced** by the tests that pin it.
- [ ] **Step 9: Run the gates.** `loom job run --mem 4 -d "lint-docs" -- nix develop -c make lint-docs`, then `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`. Expected: PASS.
- [ ] **Step 10: Commit** the docs and the measured default: `[ADEVT-642] Docs: code intelligence, the Serena service check and its measured memory`. Then comment on ADEVT-642 with the summary, the branch and the memory figures.
