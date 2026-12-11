# Home Repository Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Agent sessions on items linked to no repository, or to several, run in the project's
home repository when the start allows it (always for hand starts; per action for transition
starts).

**Architecture:** A nullable `projects.home_source_repository_id` with a composite foreign key
to the project's assignment row (so unassigning or moving clears it in the database), and a
`workflow_transition_actions.allow_home_repo` switch. `pickRepo` resolves the repository once
for `Start` and `LaunchOptions`; the Start dialog shows what `LaunchOptions` resolved.

**Tech Stack:** Go (chi, lib/pq, golang-migrate), Postgres 16, React + TanStack Query,
Vitest, Playwright, the Go stdio MCP server.

**Spec:** `docs/superpowers/specs/2026-12-11-home-repository-design.md` (read it with this plan).

## Global Constraints

- Prefix every commit message with `[ADEVT-747]`. Never add a `Co-Authored-By` trailer
  (`.githooks/commit-msg` rejects it). Stage by path (`git add <paths>`), never `-a`/`-A`/`.`.
- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-747-run-agent-sessions_18f02dcf3e724223`.
  Never edit the main checkout.
- mise is not installed on this machine: run Go, Node and make through `nix develop -c …`.
- Every build or test goes through loom's queue in a **foreground** Bash call:
  `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<cmd>'` (Go package tests
  `--mem 3`; `make test-db` `--mem 3`; web `--mem 4`; E2E
  `--lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`). If the Bash call times out,
  `loom job wait <N>` follows the job again.
- Error keys are stable snake_case, returned as `model.NewKeyedError(sentinel, key, english,
  params)`, and added as `errors.<key>` to `web/src/i18n/en.json` **and every other locale**
  (`ar de es fr ja ko pt zh`); `web/src/i18n/i18n.test.ts` fails on a missing key.
  Translate each string; never paste English into another locale.
- Never encode `model.SourceRepo` in a response; build a struct that names its fields.
- A test may update another test's assertions when this plan changes the behaviour it pins
  (for example `TestAgentSessionHandler_StartMultipleRepos`, the prompt golden file).
- Exactly one linked repository: behaviour and prompt unchanged, byte for byte.

## Review Focus

1. Hard-deleting a project whose home repository is set (the assignment cascade fires the
   key's `SET NULL` on the row being deleted): the delete must succeed. Test in Task 1.
2. A home repository soft-deleted or in another namespace: `HomeRepo` answers not found, so
   starts get today's refusals, not a 500 or a session in a deleted repository. Tests in
   Tasks 1 and 3.
3. `PATCH` of a project (`ProjectService.Update`) after the home repository is set: the
   update query must not touch the column. Test in Task 1.
4. An action switched from `start_session` to another type while the switch is on: refused
   unless the same patch turns it off; the web form never sends it on for another type.
   Tests in Tasks 4 and 6.
5. The home repository changed while the Start dialog is open: the start is refused with
   `agent_repo_not_home`, never run in a repository the dialog didn't show. Test in Task 3.

---

### Task 1: Schema and storage

**Files:**
- Create: `api/internal/database/migrations/000090_home_repository.{up,down}.sql` (run
  `nix develop -c make migrate-new name=home_repository`; if it does not take 000090, use the
  number it gives)
- Modify: `api/internal/model/project.go:30-43`, `api/internal/model/transition_action.go:57-70`
- Modify: `api/internal/repository/project.go` (the SELECTs at `:55`, `:63`, `:71`, `:98`,
  `:114`; `scanProject` `:328`; `scanProjects` `:361`; not the INSERT or the UPDATE at `:181`)
- Modify: `api/internal/repository/project_source_repo.go`, `api/internal/repository/label_reach.go` (`DeleteRepo`)
- Modify: `api/internal/repository/transition_action.go` (`:16` columns, `:44` insert, `:50` update, `:143`, `:158`, `:264` scan)
- Test: `api/internal/repository/home_repo_db_test.go` (new), the existing query-text tests beside the files above

**Interfaces:**
- Produces: `model.Project.HomeSourceRepositoryID *uuid.UUID` (`json:"home_source_repository_id,omitempty"`);
  `model.TransitionAction.AllowHomeRepo bool` (`json:"allow_home_repo"`);
  `(*ProjectSourceRepoRepository).SetHome(ctx context.Context, projectID uuid.UUID, repoID *uuid.UUID) error`
  (nil clears; `model.ErrNotFound` when no live project has the ID; a foreign-key violation,
  `*pq.Error` code `23503`, returns an error wrapping `model.ErrUnprocessable`);
  `(*ProjectSourceRepoRepository).HomeRepo(ctx context.Context, projectID uuid.UUID) (*model.SourceRepo, error)`
  (`model.ErrNotFound` when unset, soft-deleted, or not in the project's namespace).

- [ ] **Step 1: Write the migration.** Up, exactly:

```sql
ALTER TABLE projects ADD COLUMN home_source_repository_id UUID;
ALTER TABLE projects ADD CONSTRAINT projects_home_source_repository_fkey
    FOREIGN KEY (id, home_source_repository_id)
    REFERENCES project_source_repositories (project_id, source_repository_id)
    ON DELETE SET NULL (home_source_repository_id);

ALTER TABLE workflow_transition_actions ADD COLUMN allow_home_repo BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_home_repo_start
    CHECK (NOT allow_home_repo OR action_type = 'start_session');
```

Down drops `workflow_transition_actions.allow_home_repo` then `projects.home_source_repository_id`.

- [ ] **Step 2: Write the failing DB test** `TestDB_HomeRepo_ClearedWithItsAssignment` in
  `home_repo_db_test.go`, on `dbtest.Migrated(t)` and `seedLabelWorld` (`label_db_test.go`):
  - `SetHome(P1, &R1)` then `HomeRepo(P1)` returns R1.
  - `SetHome(P1, &R2)` where R2 is not assigned to P1 → `errors.Is(err, model.ErrUnprocessable)`.
  - `NewLabelRepository(db).UnassignRepo(ctx, P1, R1)` → `HomeRepo(P1)` is `model.ErrNotFound`
    and the column reads NULL.
  - Set again, `MoveProject(P1, otherNamespace)` → NULL.
  - Set again, `DeleteRepo(R1)` → NULL.
  - Set again, `UPDATE source_repositories SET deleted_at = now()` directly → `HomeRepo` is
    `model.ErrNotFound` (Review Focus 2).
  - Set again, `DELETE FROM projects WHERE id = P1` succeeds (Review Focus 1).
  - Set again, `NewProjectRepository(db).Update(ctx, p)` with `p` read by `GetByID` → column
    unchanged and `p.HomeSourceRepositoryID` was populated (Review Focus 3).
  - `INSERT` of a `prompt_session` action with `allow_home_repo = true` fails the check.

- [ ] **Step 3: Run it to see it fail.**
  `loom job run -d "home repo db test" --mem 3 -- nix develop -c make test-db` → FAIL (no column / no methods).

- [ ] **Step 4: Implement.** Add the model fields; select `home_source_repository_id` in the
  five project SELECTs and scan it (`uuid.NullUUID`) in both scan functions; leave INSERT and
  UPDATE alone. `SetHome`: `UPDATE projects SET home_source_repository_id = $2, updated_at = now()
  WHERE id = $1 AND deleted_at IS NULL`. `HomeRepo`: `SELECT ` + `sourceRepoColumns` + ` FROM
  projects p JOIN source_repositories sr ON sr.id = p.home_source_repository_id AND
  sr.deleted_at IS NULL AND sr.namespace_id = p.namespace_id WHERE p.id = $1 AND p.deleted_at IS
  NULL`, scanned with the file's existing source-repo scanner. In `DeleteRepo`, before the soft
  delete, run a new `clearHomeRepoQuery` = `UPDATE projects SET home_source_repository_id =
  NULL, updated_at = now() WHERE home_source_repository_id = $1`. Carry `allow_home_repo`
  through the transition action column list, insert, update and scan. Check each new or
  changed query with `scripts/pg-scratch.sh` and `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).

- [ ] **Step 5: Run the DB tests and the repository package.**
  `make test-db` (as above) and
  `loom job run -d "repository tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'` → PASS.

- [ ] **Step 6: Commit** the migration, models, repository files and tests:
  `[ADEVT-747] Schema: the project's home repository and the action's home-repository switch`.

### Task 2: Setting the home repository

**Files:**
- Modify: `api/internal/service/source_repo.go` (`ProjectSourceRepoRepository` interface `:64`; new method beside `UnassignProjectRepo` `:641`)
- Modify: the handler behind `sourceRepos.AssignProject` (`api/internal/handler/source_repo.go`), `api/internal/handler/project.go:60-111`
- Modify: `api/cmd/server/main.go` (route beside the `PathRepositories` block `:1023`)
- Modify: `web/src/i18n/*.json` (`errors.project_home_repo_not_assigned`)
- Test: `api/internal/service/source_repo_test.go`, `api/internal/handler/source_repo_test.go`, the service's mock of `ProjectSourceRepoRepository`

**Interfaces:**
- Consumes: `SetHome` (Task 1).
- Produces: `(*SourceRepoService).SetProjectHomeRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID *uuid.UUID) (*model.Project, error)`;
  handler method `SetProjectHome` (same handler type as `AssignProject`);
  route `PUT /api/v1/{namespace}/projects/{projectKey}/home-repository`, body
  `{"source_repository_id": "<uuid>" | null}` (absent = null = clear), 200 with the project
  response; `projectResponse.HomeSourceRepositoryID *uuid.UUID` (`json:"home_source_repository_id,omitempty"`);
  error key `project_home_repo_not_assigned` (`model.ErrUnprocessable`, 422).

- [ ] **Step 1: Write the failing handler test** `TestSourceRepoHandler_SetProjectHome`:
  owner sets an assigned repo → 200 and `data.home_source_repository_id` equals it; `null`
  → 200 and the field absent; an unassigned repo → 422 `project_home_repo_not_assigned`; a
  `SetHome` returning `model.ErrUnprocessable` (concurrent unassign) → 422 same key; a member
  → 403; malformed UUID → 400. And `TestToProjectResponse_HomeRepository`: the field is set
  from the model and omitted when nil.
- [ ] **Step 2: Run** `go test ./internal/handler/ -run 'SetProjectHome|HomeRepository' -race` (via loom, `--mem 3`) → FAIL.
- [ ] **Step 3: Implement.** The service checks owner/admin through `projectFor(ctx, info,
  projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)`; a non-nil ID must pass
  `s.assignments.IsAssigned` else `project_home_repo_not_assigned`; `SetHome`'s
  `ErrUnprocessable` maps to the same key; it returns the project re-read by key. Add
  `SetHome` to the service interface and its test mock. Add the `errors.` key in all locales.
- [ ] **Step 4: Run** the handler and service packages (`-run 'SourceRepo|Project'`) → PASS.
- [ ] **Step 5: Commit** `[ADEVT-747] API: set and clear a project's home repository`.

### Task 3: Resolve the repository, and the prompt

**Files:**
- Modify: `api/internal/service/agent_session.go` (deps `:124` area, struct `:227`, constructor `:256`, `StartAgentInput` `:451`, `Start` `:489`, `LaunchOptions` `:648`, `pickRepo` `:695`, `AgentLaunchOptions` `:187`, errors `:338-350`)
- Modify: `api/internal/service/agent_prompt.go:32-52`, `api/internal/service/agent_prompt.tmpl`, `api/internal/service/testdata/agent_prompt.golden` only if the one-repo render changes (it must not)
- Modify: `api/internal/handler/agent_session.go` (`Start` `:303`, launch response `:210`, `LaunchOptions` `:333`)
- Modify: `api/cmd/server/main.go:350` and `api/cmd/worker/main.go:407` (wire `HomeRepos`)
- Modify: `web/src/i18n/*.json` (`errors.agent_repo_not_home`)
- Test: `api/internal/service/agent_session_test.go`, `api/internal/service/agent_prompt_test.go`, `api/internal/handler/agent_session_test.go` (`newASHEnv` gains a home-repo fake)

**Interfaces:**
- Consumes: `HomeRepo` (Task 1).
- Produces: `type AgentHomeRepos interface { HomeRepo(ctx context.Context, projectID uuid.UUID) (*model.SourceRepo, error) }`,
  `AgentSessionDeps.HomeRepos AgentHomeRepos`; `StartAgentInput.AllowHomeRepo bool`;
  `type resolvedRepo struct { Repo model.SourceRepo; Home bool; Linked []model.SourceRepo }`;
  `pickRepo(ctx, project *model.Project, item *model.WorkItem, id *uuid.UUID, allowHome bool) (*resolvedRepo, error)`;
  `AgentLaunchOptions` gains `Repo model.SourceRepo` and `HomeRepo bool`; the launch-options
  response gains `"repository": {"id", "name", "full_name", "home"}`; error key
  `agent_repo_not_home` (`model.ErrUnprocessable`).

- [ ] **Step 1: Write the failing tests.**
  - `TestPickRepo_Table` (service): one link (with and without `allowHome`, id matching,
    id mismatching → `agent_repo_not_linked`, no workspace → `agent_repo_no_workspace`;
    `HomeRepo` never called); none or two links × {`allowHome` false → `agent_repo_not_linked`
    / `agent_multiple_repos` with `count`; `allowHome` true and `HomeRepo` not found → same
    refusals; home without workspace → `agent_repo_no_workspace`; id ≠ home →
    `agent_repo_not_home`; success → `Home` true, `Linked` the links in `ListByWorkItem` order};
    two links of which one is the home repository → runs there, `Linked` lists both.
  - `TestStart_HomeRepoFallback`: `AllowHomeRepo` true on an item with no links → the row's
    `SourceRepositoryID` and `LoomWorkspace` are the home repository's and loom's
    `CreateRequest.Workspace` matches.
  - `TestRenderAgentPrompt_HomeRepo` (golden strings inline): with no linked repository the
    output contains
    `- Repository: acme/home (default branch: main), the project's home repository` and
    `You work in acme/home, the project's home repository, because this item is linked to no repository.`;
    with two it contains
    `because this item is linked to 2 repositories. Read them with the weaver MCP tools read_code and search_code:`
    followed by `- acme/a (default branch: main)` and `- acme/b` (no default branch);
    `TestRenderAgentPrompt_Golden` still passes unchanged.
  - Handler: `TestAgentSessionHandler_StartHomeRepo` (`{}` on items with none and two links
    with a home set → 201; with no home → 422 `agent_repo_not_linked` / `agent_multiple_repos`;
    `source_repository_id` of another repository → 422 `agent_repo_not_home`, Review Focus 5)
    and `TestAgentSessionHandler_LaunchOptionsRepository` (no `source_repository_id` on a
    two-link item → `repository.home` true with the home ID, name and full name; one-link item
    → `repository.home` false with that repository).
- [ ] **Step 2: Run** `go test ./internal/service/ ./internal/handler/ -run 'PickRepo|HomeRepo|LaunchOptions|RenderAgentPrompt' -race` → FAIL.
- [ ] **Step 3: Implement.** `pickRepo` follows the spec's table. `Start` passes
  `in.AllowHomeRepo`; the hand-start handler sets `AllowHomeRepo: true`; `LaunchOptions`
  calls `pickRepo(…, true)` and fills `Repo`/`HomeRepo`. `agentPromptData` gains
  `HomeRepo bool` and `LinkedRepos []agentPromptRepo` (`Name`, `DefaultBranch string`; name
  is the full name when set, as for `RepoName`). The template ends the Repository line with
  `, the project's home repository` when `HomeRepo`, and after the description (and its cut
  note), before `## Labels`, adds:

```
## Repositories

You work in {{.RepoName}}, the project's home repository, because this item is linked to {{if .LinkedRepos}}{{len .LinkedRepos}} repositories. Read them with the weaver MCP tools read_code and search_code:

{{range .LinkedRepos}}- {{.Name}}{{if .DefaultBranch}} (default branch: {{.DefaultBranch}}){{end}}
{{end}}{{else}}no repository.{{end}}
```

  (trim markers as needed so the one-repo golden output is byte-identical and the section has
  one blank line before and after). Wire `HomeRepos` in both `main.go` files with the
  `ProjectSourceRepoRepository` instance; a nil `HomeRepos` means no home repository (today's
  refusals), never a panic. Add `errors.agent_repo_not_home` in every locale:
  en "The project's home repository has changed. Close this dialog and start again.".
- [ ] **Step 4: Run** the same command → PASS; then the whole `./internal/service/ ./internal/handler/` packages.
- [ ] **Step 5: Commit** `[ADEVT-747] Agent sessions: run in the home repository on items with no repository or several`.

### Task 4: The per-action switch through the API, the trigger and MCP

**Files:**
- Modify: `api/internal/service/transition_action.go` (inputs `:57-75`, `Create` `:90`, `Update` `:141`, `normalizeAndValidate` `:353`)
- Modify: `api/internal/service/agent_session_transition.go` (`ApplyTransitionAction` `:112`, `startForTransition` `:187`)
- Modify: `api/internal/handler/transition_action.go` (`:46`, `:57`, `:72`, `:92`, `:142`, `:173`)
- Modify: `mcp/tool_save_transition_actions.go:31`, `mcp/workflow_actions.go` (`:44`, `:180`, `:221`)
- Modify: `web/src/i18n/*.json` (`errors.transition_action_home_repo_type`)
- Test: `api/internal/service/transition_action_test.go`, `api/internal/service/agent_session_transition_test.go`, `api/internal/handler/transition_action_test.go`, `mcp/tool_save_transition_actions_test.go`, `mcp/tool_get_workflows_test.go`

**Interfaces:**
- Consumes: `model.TransitionAction.AllowHomeRepo` (Task 1), `StartAgentInput.AllowHomeRepo` (Task 3).
- Produces: `CreateTransitionActionInput.AllowHomeRepo *bool` (nil = false),
  `UpdateTransitionActionInput.AllowHomeRepo *bool` (nil = kept); JSON `allow_home_repo` on
  the admin request and response; `startForTransition(ctx, info, projectKey string, itemNumber int, prompt string, postOutput, allowHome bool)`;
  error key `transition_action_home_repo_type` (`model.ErrValidation`); MCP property
  `allow_home_repo` (boolean) and summary line `may run in the home repository: <bool>` for
  `start_session` actions.

- [ ] **Step 1: Write the failing tests.**
  - `TestTransitionAction_HomeRepoSwitch` (service): create `start_session` with it on →
    stored true; create `prompt_session` with it on → `transition_action_home_repo_type`;
    update a `start_session` (switch on) to `prompt_session` without touching it → same
    error; with `allow_home_repo: false` in the same patch → OK (Review Focus 4).
  - `TestApplyTransitionAction_HomeRepoSwitch`: a `start_session` with the switch on, on
    items with none and two links and a home set → started in the home repository; switch off
    → `agent_repo_not_linked` and `agent_multiple_repos`; switch on with no home repository set
    → the same two refusals.
  - Handler: create with `"allow_home_repo": true` → 201 and the field echoed; a list shows it.
  - MCP: `save_transition_actions` sends `allow_home_repo` when given and omits it otherwise;
    `get_workflows` prints `may run in the home repository: true` for such an action.
- [ ] **Step 2: Run** the service, handler (`-run 'TransitionAction|ApplyTransitionAction'`) and `cd mcp && go test ./... -race` → FAIL.
- [ ] **Step 3: Implement** the input fields, the check in `normalizeAndValidate`
  (`a.AllowHomeRepo && a.ActionType != model.TransitionActionStartSession`), the pass-through
  from `ApplyTransitionAction` (`action.AllowHomeRepo`) to `StartAgentInput`, the admin DTOs
  and the MCP schema (description: "start_session only: on an item linked to no repository
  or several, run in the project's home repository. Off by default; leave off when the work
  needs the item's own repository."). Add the error key in every locale.
- [ ] **Step 4: Run** the same → PASS.
- [ ] **Step 5: Commit** `[ADEVT-747] Transition actions: the may-run-in-the-home-repository switch`.

### Task 5: Web — the home repository on the Repositories tab

**Files:**
- Modify: `web/src/api/projects.ts:10-30` (`home_source_repository_id?: string`), `web/src/api/repositories.ts`, `web/src/hooks/useRepositories.ts` (`:102` `useUnassignProjectRepo`), `web/src/components/repositories/ProjectRepositoriesTab.tsx`, `web/src/i18n/*.json`
- Modify: `test/e2e/lib/api.ts` (beside `assignProjectRepository` `:2367`), `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/agent-home-repo.spec.ts`

**Interfaces:**
- Consumes: the `PUT …/home-repository` route (Task 2).
- Produces: `setProjectHomeRepo(projectKey: string, repoId: string | null, namespace?: string): Promise<Project>`;
  `useSetProjectHomeRepo(projectKey: string, namespace?: string)` (on success
  `setQueryData(['projects', projectKey], updated)` and invalidates `['projects']`;
  `useUnassignProjectRepo` also invalidates `['projects', projectKey]`); E2E
  `api.setProjectHomeRepository(request, token, projectKey, repoId: string | null, namespace = 'default'): Promise<{ status: number; errorKey?: string }>`,
  `createWorkspaceRepo(request, testUser, project, namespace = 'default')` (a repository with
  `LOOM_WORKSPACE`, assigned to the project; returns it) and `addAgentBot(request, testUser, project, namespace = 'default')`
  in `loom.ts`.

- [ ] **Step 1: Write the failing E2E test** `the home repository is set, cleared, and cleared by an unassign`:
  on the settings Repositories tab an owner picks the repository in the `Home repository`
  select → after reload it is selected; picks `None` → cleared; sets it again, clicks the
  repository's Unassign → the select shows `None` without a reload; and
  `api.setProjectHomeRepository` with an unassigned repository → 422 `project_home_repo_not_assigned`.
- [ ] **Step 2: Implement.** The select lists the assigned repositories plus `None`, saves on
  change, shows to whoever the tab shows the Assign control to; others see the name or `None`
  as text. en strings: `repositories.homeLabel` "Home repository", `repositories.homeNone`
  "None", `repositories.homeHint` "Agent sessions on items linked to no repository, or to
  several, run here when the start allows it. It needs a loom workspace." Translate for every locale.
- [ ] **Step 3: Run** web lint, typecheck and Vitest:
  `loom job run -d "web checks" --mem 4 -- nix develop -c make test-web` → PASS (the E2E runs in Task 8).
- [ ] **Step 4: Commit** `[ADEVT-747] Web: pick the project's home repository`.

### Task 6: Web — the switch in the action form, the row and the assistant's approval card

**Files:**
- Modify: `web/src/api/transitionActionTypes.ts:14,27`, `web/src/components/transitionActions/TransitionActionFormModal.tsx` (`:45`, `:56`, `:66`, `:76`, `:131`, `:226`), `web/src/components/transitionActions/TransitionActionRow.tsx:59`, `web/src/utils/transitionActions.ts`, `web/src/utils/transitionActionApproval.ts` (`:59`, `:118-125`), `web/src/components/assistant/TransitionActionApproval.tsx:26,119`, `web/src/i18n/*.json`
- Test: `web/src/utils/transitionActions.test.ts`, `web/src/utils/transitionActionApproval.test.ts`, `test/e2e/tests/admin/transition-actions-ui.spec.ts`

**Interfaces:**
- Produces: `TransitionAction.allow_home_repo: boolean`, `TransitionActionInput.allow_home_repo?: boolean`;
  `actionAllowsHomeRepo(actionType: string, checked: boolean): boolean` in `transitionActions.ts`
  (true only for `start_session` and checked), used for the request body.

- [ ] **Step 1: Write the failing tests.** Vitest: `actionAllowsHomeRepo('start_session', true)`
  is true, `('prompt_session', true)` and `('start_session', false)` false;
  `parseFields` keeps a boolean `allow_home_repo` and drops a non-boolean one. E2E (in
  `transition-actions-ui.spec.ts`): the `May run in the home repository` checkbox shows for a
  start-session action and not for prompt or end; saved on, the row shows the
  `home repository` badge, and reopening shows it checked.
- [ ] **Step 2: Implement.** en strings: `admin.workflowActions.allowHomeRepo` "May run in the
  home repository", `admin.workflowActions.allowHomeRepoHint` "On an item linked to no
  repository, or to several, the session runs in the project's home repository. Leave this off
  for work that needs the item's own repository, such as implementing it.",
  `admin.workflowActions.homeRepoBadge` "home repository"; the approval card's label for
  `allow_home_repo` reuses `allowHomeRepo`. Translate for every locale.
- [ ] **Step 3: Run** `make test-web` (as in Task 5) → PASS.
- [ ] **Step 4: Commit** `[ADEVT-747] Web: the home-repository switch in the action form`.

### Task 7: Web — the Start dialog

**Files:**
- Modify: `web/src/api/agentSessions.ts:147-160`, `web/src/hooks/useAgentSession.ts:140-147`, `web/src/utils/agentSession.ts`, `web/src/components/agent/StartAgentModal.tsx`, `web/src/i18n/*.json`
- Test: `web/src/utils/agentSession.test.ts`, `test/e2e/tests/workitems/agent-home-repo.spec.ts`

**Interfaces:**
- Consumes: the launch-options `repository` field (Task 3); `createWorkspaceRepo`, `addAgentBot`, `api.setProjectHomeRepository` (Task 5).
- Produces: `interface AgentLaunchRepo { id: string; name: string; full_name: string | null; home: boolean }`,
  `AgentLaunchOptions.repository: AgentLaunchRepo`;
  `useAgentLaunchOptions(projectKey, itemNumber, repoId, namespace?, resolve = false)` with
  `enabled: repoId !== '' || resolve`;
  `type AgentStartView = 'loading' | 'single' | 'home' | 'split' | 'none' | 'error'`,
  `agentStartView(repoCount: number | undefined, launchRepo: AgentLaunchRepo | undefined, launchError: unknown): AgentStartView`.

- [ ] **Step 1: Write the failing tests.** Vitest `agentStartView`: `undefined` count →
  `loading`; 1 → `single` whatever the launch; 0 or 2 with `home: true` → `home`; an error
  with key `agent_multiple_repos` → `split`, `agent_repo_not_linked` → `none`, any other →
  `error`; no repo and no error → `loading`. E2E in `agent-home-repo.spec.ts`:
  - `a hand start runs in the home repository on items with no repository and with two`:
    the dialog on each shows `Runs in <home full name>, the project's home repository.`; for
    two it lists both and shows `Split into 2 items`; Start → the stub session
    (`stubSessions`) has the home repository's workspace and its `created.prompt` contains
    `the project's home repository` and `linked to no repository` / both repository names.
  - `with no home repository both items are refused as today`: no-repo item shows
    `Link a repository that has a loom workspace to this item first.` with Start disabled;
    two-repo item shows the split screen.
- [ ] **Step 2: Implement.** In resolve mode (count ≠ 1) the hook is called with repo `''` and
  `resolve` true; the repository sent on Start and the env picks' key is
  `launch.data.repository.id` in `home` view and today's `selected` otherwise (never feed the
  resolved ID back into the hook's `repoId`, which would refetch). `home` view: today's form
  headed by `agent.homeRepoRuns` "Runs in {{name}}, the project's home repository.", for 2+
  the list (`agent.homeRepoLinked` "This item is linked to {{count}} repositories:") and the
  Split button; `split` and `none`: today's views; `error`: the localized error, Start
  disabled, Split kept for 2+. Translate for every locale.
- [ ] **Step 3: Run** `make test-web` → PASS.
- [ ] **Step 4: Commit** `[ADEVT-747] Web: the Start dialog runs in the home repository`.

### Task 8: Transition-start E2E, docs and the full gates

**Files:**
- Modify: `test/e2e/tests/workitems/transition-actions-trigger.spec.ts`, `test/e2e/lib/api.ts` (`TransitionAction` `:848` gains `allow_home_repo?`)
- Modify: `docs/ARCHITECTURE.md` (`:628-632` repository selection; `:610-615` launch options; `:689-703` transition actions), `api/internal/service/agent_session.go` doc comments on `StartAgentInput`/`pickRepo`

- [ ] **Step 1: Write the E2E tests** in `transition-actions-trigger.spec.ts`, using its
  `createExampleWorkflow` and `moveCard`:
  `a start with the home-repository switch runs on items with none and two repositories`
  (the stub session for each item uses the home repository's workspace; its prompt names the
  home repository and lists none / both) and
  `a start without the switch is refused on both items` (each move shows the failure banner,
  no stub session for either item).
- [ ] **Step 2: Update the docs**: a start needs exactly one linked repository, or, for an
  item with none or several, the project's home repository when the start allows it (hand
  starts always; a `start_session` action with `allow_home_repo`); launch options return the
  resolved `repository`; the setting is cleared with its assignment.
- [ ] **Step 3: Run the gates.**
  `loom job run -d "make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`,
  `make test-db` (Task 1's command), and
  `loom job run -d "e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` → all PASS.
- [ ] **Step 4: Commit** `[ADEVT-747] E2E and docs: transition starts in the home repository`.
