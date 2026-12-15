# Implement and Review Stages Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Item:** ADEVT-752
**Planned against:** `aidan-bailey/weaver` `main` at `af0b0a9`
**Spec:** `docs/superpowers/specs/2026-12-15-implement-review-stages-design.md` (attachment `01a279f6-9069-701f-aa57-8b0987950081`)
**Execution:** Subagent-driven: nine code tasks pass interfaces down a long chain (migration → storage → service → MCP/web → E2E), and the mistakes this spec rules out (a quiet new branch, a second pull request) are easy to ship silently, so each task gets its own reviewer.

**Goal:** Give start-session actions a `continue_branch` switch and a Weaver skill, so Dev Workflow's eight Implement and Review moves can keep one branch and one pull request per item; then draft the `implement` skill and the eight actions for setup after the deploy.

**Architecture:** Migration `000112` adds `continue_branch` to actions and queued starts and lets `start_session` carry `skill_name`. `AgentSessionService` picks the item's newest branch in the picked repository (`continueBranch`), checks that branch's pull requests and the mirror, sends it as loom's `branch`, and moves the branch's open pull request to the new session once loom has accepted the create (in `start`, and in `ConfirmStart` when it adopts a session). `TransitionPromptService` adds a `start_session`'s skill body after the rendered prompt. MCP, web, i18n and docs carry the switch everywhere they carry `allow_home_repo`.

**Tech Stack:** Go (`api/`, `mcp/`), PostgreSQL migrations, React + TypeScript + Vitest (`web/`), Playwright E2E with the Node loom stub (`test/e2e/`).

## Global Constraints

- Migration number `000112` (the last on `main` is `000111_create_planner_agent`): `000112_continue_branch_start_skill.{up,down}.sql`.
- `continue_branch` is off by default and valid only on `start_session` (`CHECK (NOT continue_branch OR action_type = 'start_session')`). It travels every path `allow_home_repo` travels.
- `loom.CreateRequest` gains `Branch string` with tag `json:"branch,omitempty"`: sent only when set.
- Hand starts never set `ContinueBranch`.
- When loom refuses the branch, the start fails. It never falls back to a new branch.
- No pull request event is recorded when the pull request moves to the new session.
- Skills resolve as the mover would invoke them in the item's project: `AssistantSkillService.Find` with the item's namespace slug and project key, and `personal` false. A missing skill is the keyed error `transition_action_skill_not_found`.
- The skill's body follows the rendered action prompt after one blank line. It is not wrapped as `<work_item_data>`, and the whole fits `agentMaxTransitionPrompt` (48 KiB).
- A skill body is at most 16,384 bytes; an action prompt is at most 20,000 characters.
- Every new error key and UI string goes in `web/src/i18n/en.json` and the eight other locale files (`ar de es fr ja ko pt zh`).
- Commit messages start with `[ADEVT-752]`. No `Co-Authored-By` trailer.
- Run Go and Node through `make` targets or `mise exec --`.
- No change in loom.

## Review Focus

1. **Loom answers a continuing create with 502 (a failed fetch).** `statusError` reads 502 as `ErrUnreachable`, so a workflow start is queued and retried rather than failed at once. Every retry must send the same branch, and the start fails at the give-up time. It never cuts a new branch. Pinned by `TestConfirmStart_RetriedCreateSendsTheSameBranch` (Task 6).
2. **The mirror is busy or times out during the branch check.** The branch is still sent and loom decides; a mirror hiccup never quietly cuts a new branch. Pinned by `TestStart_ContinueBranchMirrorBusySendsBranch` (Task 5).
3. **The pull request is closed between the pick and the move.** The move finds no open row: it is logged, and the start stands. Pinned by `TestStart_ContinueBranchMoveRaceKeepsStart` (Task 5).
4. **The branch carries two open pull requests** (two sessions each opened one before this feature). The newest moves, the other stays, and the start never trips `pull_requests_one_open_per_session`. Pinned by `TestStart_ContinueBranchMovesNewestOfTwoOpen` (Task 5).
5. **A skill body containing `{{display_id}}` or a stray `}}`.** It is added verbatim after the rendered prompt: never parsed, expanded or refused. Pinned by `TestRenderTransitionPrompt_StartSessionSkillBodyIsVerbatim` (Task 4).

---

## Planner's calls

These are the choices the spec left to the builder ("Left to the builder"), plus what reading the code required:

- **Names:**
  - store methods `PullRequestRepository.ListForBranch` and `MoveToSession`;
  - error keys `transition_action_continue_branch_type` and `transition_action_skill_not_found`;
  - the branch logic in a new file, `api/internal/service/agent_session_branch.go`.
- **Where the pull request moves:** in `start`, right after loom's session ID is stored. For a queued start whose create got no clear answer, it moves in `ConfirmStart` once that adopts a session, which works out the branch's open pull request again. Every Implement start runs as a queued start behind the end that comes first, so both paths matter.
- **The mirror:**
  - The start service gets it as a new `AgentSessionDeps.BranchMirror`, which is nil when mirroring is off. The server reuses the pull requests' reader; the worker builds its own.
  - The worker also gets `PullRequests`.
  - The check is `Resolve(ctx, repoID, branch)`. `gitmirror.ErrRefNotFound` cuts a new branch; any other error sends the branch.
  - A repository the mirror doesn't hold (`Exists` false) is treated like mirroring off.
- **Several open pull requests on the branch:** the newest moves.
- **A failed move** is logged and never fails the start, since loom already has the session.
- **`MoveToSession` leaves `updated_at` alone,** in keeping with "no event".
- **Type changes:** the service refuses a type change that leaves a skill on a type that takes none, as it does for `allow_home_repo`. The web form sends `skill_name: ""` for such a type, which clears it.
- **The drafts:** the `implement` skill and the eight actions' prompts are drafted as attachments on ADEVT-752, not committed. The live copy is the Weaver skill, and a repository copy would drift (spec, "Where Implement's instructions live").
- **Mirroring off** (a fact, not a change): `storeBranch` stores no branch unless `TrackMerges` is on. So with mirroring off, a continuing start never finds a session and always cuts a new branch. "Mirroring off sends the branch unchecked" only applies to branches stored while the mirror was on.

---

### Task 1: Migration 000112

**Files:**
- Create: `api/internal/database/migrations/000112_continue_branch_start_skill.up.sql`
- Create: `api/internal/database/migrations/000112_continue_branch_start_skill.down.sql`
- Test: `api/internal/database/continue_branch_migration_test.go`

**Interfaces:**
- Produces:
  - `workflow_transition_actions.continue_branch BOOLEAN NOT NULL DEFAULT false`, with CHECK `workflow_transition_actions_continue_branch_start`;
  - `agent_session_queued_starts.continue_branch BOOLEAN NOT NULL DEFAULT false`;
  - a `workflow_transition_actions_type_policy` under which `start_session` may carry `skill_name`.

- [ ] **Step 1: Write the failing test** `TestDB_ContinueBranchStartSkillMigration` (package `database_test`). Model it on `planner_agent_migration_test.go`:
  - `MigrateTo(ctx, db, 111)`;
  - seed a workflow and a transition;
  - `MigrateTo(ctx, db, 112)`.

```go
// at 112
ok(`INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, continue_branch, skill_name)
    VALUES ($1, 'start_session', 'go', 'new', true, 'implement') RETURNING id`)          // succeeds; keep its id
checkViolation(`... VALUES ($1, 'prompt_session', 'go', 'reuse', true, NULL)`)          // pq code 23514
checkViolation(`... VALUES ($1, 'prompt_session', 'go', 'reuse', false, 'implement')`)  // 23514
checkViolation(`... VALUES ($1, 'end_session', NULL, 'end', false, 'implement')`)       // 23514
// information_schema: agent_session_queued_starts.continue_branch has column_default 'false', is_nullable 'NO'

// MigrateTo(ctx, db, 111)
// the start_session row survives with skill_name NULL
// neither table has a continue_branch column (information_schema count 0)
// INSERT start_session with skill_name 'implement' → 23514

// MigrateTo(ctx, db, 112) again succeeds
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `make test-db`
Expected: FAIL in `TestDB_ContinueBranchStartSkillMigration` (no migration 112).

- [ ] **Step 3: Write the migration pair.** The CHECK text is fixed: the up keeps `000104_run_agent.up.sql`'s four clauses and drops only `skill_name IS NULL` from `start_session`'s.

```sql
-- up
ALTER TABLE workflow_transition_actions ADD COLUMN continue_branch BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_continue_branch_start
    CHECK (NOT continue_branch OR action_type = 'start_session');
-- A start queued behind a closing session keeps the action's switch.
ALTER TABLE agent_session_queued_starts ADD COLUMN continue_branch BOOLEAN NOT NULL DEFAULT false;

-- A start_session may carry a skill, whose body follows its prompt.
ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL AND agent_id IS NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'run_agent' AND session_policy = 'item_chat' AND agent_id IS NOT NULL AND (skill_name IS NOT NULL OR prompt IS NOT NULL) AND NOT post_output_as_comment AND context_fields = '{}')
);
```

The down migration:
1. `UPDATE workflow_transition_actions SET skill_name = NULL WHERE action_type = 'start_session';`
2. Drops the constraint and re-adds `000104_run_agent.up.sql`'s `workflow_transition_actions_type_policy` verbatim.
3. Drops `agent_session_queued_starts.continue_branch`, then `workflow_transition_actions.continue_branch` (which takes its CHECK with it).

- [ ] **Step 4: Run the test and make sure it passes**

Run: `make test-db`
Expected: PASS, every `TestDB_*` included.

- [ ] **Step 5: Commit**

```bash
git add api/internal/database/migrations/000112_continue_branch_start_skill.up.sql api/internal/database/migrations/000112_continue_branch_start_skill.down.sql api/internal/database/continue_branch_migration_test.go
git commit -m "[ADEVT-752] Migration: continue_branch, and a skill on start_session"
```

### Task 2: Storing the switch, and a branch's pull requests

**Files:**
- Modify: `api/internal/model/transition_action.go:68-85`
- Modify: `api/internal/model/loom_session.go:296-321`
- Modify: `api/internal/repository/transition_action.go:15-57` and its scan (`:284`)
- Modify: `api/internal/repository/agent_queued_start.go:26-118`
- Modify: `api/internal/repository/pull_request.go`: two queries and two methods, after `LatestForSession`
- Test:
  - `api/internal/repository/transition_action_test.go`
  - `api/internal/repository/agent_queued_start_test.go`
  - `api/internal/repository/pull_request_test.go`
  - Create `api/internal/repository/continue_branch_db_test.go`

**Interfaces:**
- Consumes: Task 1's columns.
- Produces:
  - `model.TransitionAction.ContinueBranch bool` (`json:"continue_branch"`, after `AllowHomeRepo`). `SkillName`'s comment now reads "run_agent or start_session".
  - `model.AgentQueuedStart.ContinueBranch bool` ("the action's continue-branch switch").
  - `func (r *PullRequestRepository) ListForBranch(ctx context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error)`: the repository's pull requests whose `head_branch` is `branch`, in every state, newest first (`ORDER BY pr.created_at DESC, pr.id DESC`). None gives an empty slice and a nil error.
  - `func (r *PullRequestRepository) MoveToSession(ctx context.Context, prID, sessionID uuid.UUID) error`:
    - `UPDATE pull_requests SET session_id = $2 WHERE id = $1 AND state = 'open'`, with no event and `updated_at` unchanged;
    - `model.ErrNotFound` when no row was updated;
    - `model.ErrAlreadyExists` on `isOnePerSessionViolation`.

- [ ] **Step 1: Write the failing tests**

```go
// transition_action_test.go
requireAll(t, "transitionActionColumns", transitionActionColumns, "a.continue_branch")
requireAll(t, "insertTransitionActionQuery", insertTransitionActionQuery, "continue_branch", "$13, $14)")
requireAll(t, "updateTransitionActionQuery", updateTransitionActionQuery, "continue_branch = $12", "WHERE id = $10 AND transition_id = $11")
// agent_queued_start_test.go, TestQueuedStartQueries_Shape's upsert list gains
"continue_branch = EXCLUDED.continue_branch"
// pull_request_test.go, new TestPullRequestQueries_Branch
requireAll(t, "listPullRequestsForBranchQuery", listPullRequestsForBranchQuery,
    "pr.source_repository_id = $1 AND pr.head_branch = $2", "ORDER BY pr.created_at DESC, pr.id DESC")
requireAll(t, "movePullRequestSessionQuery", movePullRequestSessionQuery,
    "SET session_id = $2", "WHERE id = $1 AND state = 'open'")
// and movePullRequestSessionQuery does not contain "updated_at"
```

`continue_branch_db_test.go` (seed as `pull_request_db_test.go` and `home_repo_db_test.go` do):
- `TestDB_ContinueBranch_OnlyStartSession` follows `TestDB_AllowHomeRepo_OnlyStartSession`:
  - a `start_session` with `ContinueBranch: true` and `SkillName: "implement"` comes back from `GetByID` with both, after `Create` and after `Update`;
  - `Update` with `ContinueBranch` false reads false;
  - a raw `prompt_session` insert with `continue_branch = true` is a 23514.
- `TestDB_AgentQueuedStart_KeepsContinueBranch` follows `TestDB_AgentQueuedStart_KeepsAllowHomeRepo`.
- `TestDB_PullRequest_ListForBranchAndMove`:
  - Seed, on branch `b`: PR A (closed), then PR B (open, session `s1`). On branch `c`: PR C (open).
  - `ListForBranch(repo, "b")` gives `[B, A]`.
  - `MoveToSession(B, s2)` gives nil. Then `OpenForSession(s2)` is B, `OpenForSession(s1)` is `model.ErrNotFound`, and `Events(B)` has the same count as before.
  - `MoveToSession(A, s2)` gives `model.ErrNotFound`.

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/repository/ -run 'TestTransitionActionQueries|TestQueuedStartQueries|TestPullRequestQueries' -race`
Expected: FAIL (build errors: undefined `listPullRequestsForBranchQuery`, `ContinueBranch`).

- [ ] **Step 3: Implement.**
  - `a.continue_branch` goes after `a.allow_home_repo` in `transitionActionColumns` and the scan.
  - Insert: `continue_branch` is the 14th column (`$14`).
  - Update: `continue_branch = $12`, keeping `WHERE id = $10 AND transition_id = $11`.
  - Queued start: `continue_branch` after `allow_home_repo` in the columns and the scan. In the upsert, it is `$23`, plus `continue_branch = EXCLUDED.continue_branch`.

- [ ] **Step 4: Run the tests and make sure they pass**

Run: `cd api && mise exec -- go test ./internal/repository/ -race`, then `make test-db`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/transition_action.go api/internal/model/loom_session.go api/internal/repository/transition_action.go api/internal/repository/agent_queued_start.go api/internal/repository/pull_request.go api/internal/repository/transition_action_test.go api/internal/repository/agent_queued_start_test.go api/internal/repository/pull_request_test.go api/internal/repository/continue_branch_db_test.go
git commit -m "[ADEVT-752] Store continue_branch, and find and move a branch's pull request"
```

### Task 3: Action rules for continue_branch, and a skill on start_session

**Files:**
- Modify: `api/internal/service/transition_action.go:71-101,144-156,243-248,513-615`
- Modify: `api/internal/handler/transition_action.go:41-110` and the create and update mappings (`:150-195`)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Test: `api/internal/service/transition_action_test.go`, `api/internal/handler/transition_action_test.go`

**Interfaces:**
- Consumes: `model.TransitionAction.ContinueBranch` (Task 2).
- Produces:
  - `CreateTransitionActionInput.ContinueBranch *bool` (nil is false) and `UpdateTransitionActionInput.ContinueBranch *bool` (nil keeps the value);
  - JSON `continue_branch` on the create and update requests and on `transitionActionResponse`;
  - the keyed error `transition_action_continue_branch_type` (`model.ErrValidation`, "only a start-session action can continue the item's branch"), raised in `normalizeAndValidate` beside `transition_action_home_repo_type`;
  - `validateTransitionActionRun` accepts `SkillName` on `start_session` and checks it against `assistantSkillNamePattern` (`transition_action_skill_invalid`). `transition_action_skill_unsupported` stays for `prompt_session` and `end_session`.

- [ ] **Step 1: Write the failing tests**
  - `TestTransitionAction_ContinueBranchSwitch`: `TestTransitionAction_HomeRepoSwitch`'s five checks, with `ContinueBranch` and the key `transition_action_continue_branch_type`.
  - `TestTransitionAction_StartSessionSkill`:

```go
a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
    Prompt: strPtr("Moved."), SkillName: strPtr("implement")})
// *a.SkillName == "implement", and so is the stored row's
// start_session + SkillName "Implement"  → wantKey(t, err, model.ErrValidation, "transition_action_skill_invalid")
// start_session + skill, no prompt       → "transition_action_prompt_required"
// prompt_session + SkillName "implement" → "transition_action_skill_unsupported", params["type"] == "prompt_session"
```

  - In the validation table, delete the `"skill on start_session"` row. Point `TestTransitionAction_SkillValidationParams`' second create at `prompt_session` (with policy `reuse`), and expect `params["type"] == "prompt_session"`.
  - Handler:
    - `TestTransitionActionHandler_ContinueBranchSwitch` follows `TestTransitionActionHandler_HomeRepoSwitch`: create echoes it, list shows it, a `prompt_session` with it is a 400 with `transition_action_continue_branch_type`, and a patch setting it to false is accepted.
    - `TestTransitionActionHandler_StartSessionSkillEchoed`: POST `{"action_type":"start_session","session_policy":"new","prompt":"go","skill_name":"implement"}` gives 201 with `skill_name` `"implement"`.

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/service/ ./internal/handler/ -run 'TestTransitionAction' -race`
Expected: FAIL (undefined `ContinueBranch`; a start_session skill refused with `transition_action_skill_unsupported`).

- [ ] **Step 3: Implement** the inputs, the check, the handler fields and `errors.transition_action_continue_branch_type`. In `en.json` it reads "Only a start-session action can continue the item's branch."; translate it in the eight other files. Update `UpdateTransitionActionInput`'s comment: a skill now stays valid on `start_session`.

- [ ] **Step 4: Run the tests and make sure they pass**

Run: `cd api && mise exec -- go test ./internal/service/ ./internal/handler/ -run 'TestTransitionAction' -race` and `cd web && mise exec -- npx vitest run src/i18n/i18n.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/transition_action.go api/internal/service/transition_action_test.go api/internal/handler/transition_action.go api/internal/handler/transition_action_test.go web/src/i18n/
git commit -m "[ADEVT-752] Accept continue_branch and a skill on start_session actions"
```

### Task 4: A start-session action's skill in its prompt

**Files:**
- Modify: `api/internal/service/transition_prompt.go:66-163,357-410`
- Modify: `api/cmd/server/main.go`: after `assistantSkillService` is built (`:610-616`), call `transitionPrompts.SetSkills(assistantSkillService)`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Test: `api/internal/service/transition_prompt_test.go`

**Interfaces:**
- Consumes: a `start_session` may carry `SkillName` (Task 3).
- Produces:
  - `type TransitionPromptSkills interface { Find(ctx context.Context, info *model.AuthInfo, namespace, projectKey string, personal bool, name string) (*model.AssistantSkill, error) }`, with `var _ TransitionPromptSkills = (*AssistantSkillService)(nil)`;
  - `TransitionPromptDeps.Skills TransitionPromptSkills` and `func (s *TransitionPromptService) SetSkills(sk TransitionPromptSkills)`;
  - `func errTransitionSkillNotFound(name string) error`: keyed `transition_action_skill_not_found`, `model.ErrUnprocessable`, params `{"skill": name}`;
  - `func (d *transitionPromptData) fit(tokens []promptToken, sections []string, skill string) (string, error)` and the same extra `skill` parameter on `render`. `skill` is the trimmed body, or `""` for none.

- [ ] **Step 1: Write the failing tests.** Add a fake `tpFakeSkills` that holds shared and personal skills by name. `Find` answers from the list `personal` selects, `errAssistantSkillNotFound` otherwise, and records each call (info, namespace, project, personal, name). The fixture passes it as `Skills`.

```go
func TestRenderTransitionPrompt_StartSessionSkillFollowsPrompt(t *testing.T)
// a := tpAction(model.TransitionActionStartSession, "Moved from {{from_status}} to {{to_status}}."); a.SkillName = strPtr("implement")
// shared "implement" body: "  Read the item.\nCommit the documents.  "
// out == "Moved from To Do to In Progress.\n\nRead the item.\nCommit the documents."
// one call: info == f.info, namespace "acme", project "PROJ", personal false, name "implement"
func TestRenderTransitionPrompt_StartSessionSkillMissing(t *testing.T)
// no skill → asKey(err) == "transition_action_skill_not_found", params["skill"] == "implement"
func TestRenderTransitionPrompt_StartSessionSkillNeverPersonal(t *testing.T)
// only a personal "implement" → transition_action_skill_not_found
func TestRenderTransitionPrompt_StartSessionSkillCountsTowardTheLimit(t *testing.T)
// prompt "{{comments}}", 50 comments of 1,000 bytes each, a body of 20,000 bytes:
// len(out) <= agentMaxTransitionPrompt, strings.HasSuffix(out, body), and at least one comment was dropped
func TestRenderTransitionPrompt_StartSessionSkillBodyIsVerbatim(t *testing.T) // Review Focus 5
// body "Use {{display_id}} and }} as written." → err == nil, HasSuffix(out, "\n\nUse {{display_id}} and }} as written.")
func TestRenderTransitionPrompt_RunAgentSkillNotAppended(t *testing.T)
// run_agent, SkillName "implement", prompt "Go." → out == "Go.", and no Find call
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'TestRenderTransitionPrompt' -race`
Expected: FAIL (unknown field `Skills`).

- [ ] **Step 3: Implement.**
  - Only for `start_session` with a `SkillName`: resolve the skill after the project loads and before `load`, through `s.namespaceSlug(ctx, project.ID)` and `project.Key`.
  - A nil `Skills`, or an error that `errors.Is(err, model.ErrNotFound)`, gives `errTransitionSkillNotFound`; other errors are wrapped.
  - `render` adds `"\n\n" + skill` to its trimmed output, so each pass of `fit` measures the whole.
  - Add `errors.transition_action_skill_not_found` to all nine locale files. `en.json`: "The skill /{{skill}} doesn't exist for this item, or you can't use it."

- [ ] **Step 4: Run the tests and make sure they pass**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'TestRenderTransitionPrompt' -race`, `cd api && mise exec -- go build ./...` and `cd web && mise exec -- npx vitest run src/i18n/i18n.test.ts`
Expected: PASS, and the build succeeds.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/transition_prompt.go api/internal/service/transition_prompt_test.go api/cmd/server/main.go web/src/i18n/
git commit -m "[ADEVT-752] Add a start_session action's skill body to its prompt"
```

### Task 5: The continuing start

**Files:**
- Modify: `api/internal/loom/client.go:94-104`
- Test: `api/internal/loom/client_test.go`
- Create: `api/internal/service/agent_session_branch.go`
- Modify: `api/internal/service/agent_session.go`:
  - `AgentSessionRepository` (`:62-102`) and `AgentSessionPullRequests` (`:255-257`);
  - `AgentSessionDeps` and the service struct and constructor (`:269-376`);
  - `StartAgentInput` (`:668-699`), `start` (`:776-781`), `startPlan` (`:787-797`), `planStartFor` (`:841-932`) and `createInLoom` (`:949-968`).
- Modify: `api/internal/service/agent_prompt.go:41-74`, `api/internal/service/agent_prompt.tmpl:1-6`
- Test:
  - Create `api/internal/service/agent_session_branch_test.go`;
  - `api/internal/service/agent_prompt_test.go`;
  - the fakes in `api/internal/service/agent_session_test.go`: `asFakeSessions.ListBranchedForItem`, `asFakePulls.ListForBranch` and `MoveToSession` (which records moves), a new `asFakeBranchMirror`, and `e.deps` wiring it;
  - the fakes in `api/internal/handler/agent_session_test.go`: `ashSessions.ListBranchedForItem` and `ashPulls`' two methods, as plain stubs.

**Interfaces:**
- Consumes: `ListForBranch` and `MoveToSession` (Task 2), and `LoomSessionRepository.ListBranchedForItem` (already on `main`).
- Produces:
  - `loom.CreateRequest.Branch string` (`json:"branch,omitempty"`).
  - `AgentSessionRepository.ListBranchedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error)`.
  - `AgentSessionPullRequests` gains `ListForBranch(ctx context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error)` and `MoveToSession(ctx context.Context, prID, sessionID uuid.UUID) error`.
  - `type AgentBranchMirror interface { Exists(repoID uuid.UUID) bool; Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error) }`, and `AgentSessionDeps.BranchMirror AgentBranchMirror`, nil when mirroring is off.
  - `StartAgentInput.ContinueBranch bool`.
  - In `agent_session_branch.go`:
    - `type continuedBranch struct { Branch string; PullRequest *model.PullRequest }`;
    - `func (s *AgentSessionService) continueBranch(ctx context.Context, itemID, repoID uuid.UUID) (*continuedBranch, error)`, which returns nil to cut a new branch;
    - `func (s *AgentSessionService) takePullRequest(ctx context.Context, row *model.LoomSession, cont *continuedBranch)`, which does nothing for a nil `cont`, a nil `cont.PullRequest` or a nil `s.pullRequests`, and logs a failure without returning it.
  - `startPlan.continued *continuedBranch`.
  - `agentPromptData.ContinueBranch`, `PullRequestRef` (`<repository name>!<number>`) and `PullRequestURL` (`weburl.PullRequest(s.baseURL, slug, project.Key, pr.RepositoryID, pr.Number)`), all strings.

- [ ] **Step 1: Write the failing tests.**

`client_test.go`:
- `TestCreate_Branch`: `Branch: "agent/7"` gives `body["branch"] == "agent/7"`.
- `TestCreate` also asserts that `body` has no `"branch"` key.

`agent_session_branch_test.go`. Each test seeds ended session rows (with `Branch`, `SourceRepositoryID` and `CreatedAt`), pull requests by branch, and the mirror fake, then calls `e.svc.Start(..., StartAgentInput{ContinueBranch: true})` as `e.starter(model.ProjectRoleMember)`:

```go
func TestStart_ContinueBranchSendsNewestSameRepoBranch(t *testing.T)
// s1: e.repo, "agent/1", 2h ago; s2: another repository, "agent/2", 1h ago
// → e.loom.created[0].Branch == "agent/1"; the prompt contains "agent/1"
func TestStart_ContinueBranchCutsNewBranch(t *testing.T) // subtests, each → Branch == "" and no "## Your branch" in the prompt
// "no session"; "merged pull request" (a merged PR on agent/1); "closed and none open";
// "mirror lacks the branch": Exists true, Resolve → fmt.Errorf("x: %w", gitmirror.ErrRefNotFound)
func TestStart_ContinueBranchMirrorOffSendsBranch(t *testing.T)   // BranchMirror nil → "agent/1"
func TestStart_ContinueBranchMirrorBusySendsBranch(t *testing.T)  // Review Focus 2: Resolve → gitmirror.ErrBusy → "agent/1"
func TestStart_ContinueBranchRefusedFailsWithoutFallback(t *testing.T)
// loom create → &loom.RejectedError{Status: 409, Message: "branch agent/1 is checked out elsewhere"} (then Status 400):
// asKey(err) == "loom_rejected", len(e.loom.created) == 1, no session row, no MoveToSession call
func TestStart_ContinueBranchMovesOpenPullRequest(t *testing.T)
// an open PR #3 on agent/1 (RepositoryName "weaver", SessionID s1)
// → moves == {pr.ID: row.ID}; the prompt contains "weaver!3" and the PR URL
func TestStart_ContinueBranchMovesNewestOfTwoOpen(t *testing.T)    // Review Focus 4: two open PRs → only the newest moves, err == nil
func TestStart_ContinueBranchMoveRaceKeepsStart(t *testing.T)      // Review Focus 3: MoveToSession → model.ErrNotFound → row returned, err == nil
func TestStart_WithoutContinueBranchSendsNoBranch(t *testing.T)
// the same seeds as MovesOpenPullRequest, StartAgentInput{} → Branch == "", no MoveToSession call
```

`agent_prompt_test.go`: `TestRenderAgentPrompt_ContinueBranch` sets `goldenPromptData()` plus `ContinueBranch: "agent/1"`, `PullRequestRef: "weaver!3"` and `PullRequestURL: "https://weaver.test/d/projects/PROJ/pull-requests/r/3"`:
- The output contains `"## Your branch"`, "`agent/1`", `"weaver!3"`, the URL and `"open_pull_request"`.
- With `PullRequestRef` empty, it contains no `"weaver!"`.
- `TestRenderAgentPrompt_Golden` stays unchanged.

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/loom/ ./internal/service/ ./internal/handler/ -run 'TestCreate|TestStart_ContinueBranch|TestStart_WithoutContinueBranch|TestRenderAgentPrompt' -race`
Expected: FAIL (build errors: unknown fields `Branch`, `ContinueBranch`).

- [ ] **Step 3: Implement `continueBranch`**, in this order:
  1. The first `ListBranchedForItem(itemID)` row whose `SourceRepositoryID` is `repoID`. With none, return nil.
  2. With `s.pullRequests` set, `ListForBranch(repoID, branch)`:
     - any `model.PullRequestMerged` → nil;
     - else the first `model.PullRequestOpen` is the pull request;
     - else any `model.PullRequestClosed` → nil.
  3. With `s.branchMirror` set and `Exists(repoID)`, `Resolve(ctx, repoID, branch)`:
     - `errors.Is(err, gitmirror.ErrRefNotFound)` → nil;
     - any other error → log a warning and keep the branch.
  4. Return `{Branch, PullRequest}`.

  Errors from the two lists come back wrapped. The start then fails before it records anything.

- [ ] **Step 4: Wire it into the start.**
  - `planStartFor`: with `in.ContinueBranch`, call `continueBranch(ctx, item.ID, repo.ID)` after `pickRepo`, and fill `startPlan.continued` and the three prompt fields.
  - `createInLoom`: set `Branch` from `plan.continued`.
  - `start`: call `s.takePullRequest(ctx, sess, plan.continued)` right after `SetLoomSessionID` succeeds.
  - `agent_prompt.tmpl`: add a `## Your branch` section, rendered only `{{if .ContinueBranch}}`, after the item's bullet list and before `## Description`. It says:
    - the session continues the branch, which earlier sessions of the item pushed;
    - its diff against the base includes their commits;
    - with `PullRequestRef`: that pull request (ref and URL) is now this session's, so `open_pull_request` returns it rather than opening another.

- [ ] **Step 5: Run the tests and make sure they pass**

Run: `cd api && mise exec -- go test ./internal/loom/ ./internal/service/ ./internal/handler/ -race`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go api/internal/service/agent_session_branch.go api/internal/service/agent_session_branch_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/service/agent_prompt.go api/internal/service/agent_prompt.tmpl api/internal/service/agent_prompt_test.go api/internal/handler/agent_session_test.go
git commit -m "[ADEVT-752] Continue the item's branch on a start, and move its pull request"
```

### Task 6: Workflow and queued starts continue the branch

**Files:**
- Modify: `api/internal/service/agent_session_transition.go:160-175,244-262,373-387`
- Modify: `api/internal/service/agent_session_queued_start.go:295-301`
- Modify: `api/internal/service/agent_session_confirm.go:61-71`
- Modify: `api/cmd/server/main.go:508-511`, `api/cmd/worker/main.go:521-556`
- Modify: `docs/ARCHITECTURE.md:736-747` (the start bullet), and the transition actions bullets (`:1868-1896`)
- Test: `api/internal/service/agent_session_transition_test.go`, `agent_session_queued_start_test.go`, `agent_session_confirm_test.go`

**Interfaces:**
- Consumes: `StartAgentInput.ContinueBranch`, `continueBranch` and `takePullRequest` (Task 5); `TransitionAction.ContinueBranch` and `AgentQueuedStart.ContinueBranch` (Task 2).
- Produces:
  - `func (s *AgentSessionService) startForTransition(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, prompt string, action model.TransitionAction, queuedStartID *uuid.UUID) (*SessionDispatch, error)`. It reads `PostOutputAsComment`, `AllowHomeRepo` and `ContinueBranch` from `action`.
  - `newQueuedStart` copies `ContinueBranch`.
  - `advanceOne` passes `q.ContinueBranch` in its `StartAgentInput`.
  - `ConfirmStart`, when it adopts with `create != nil && create.In.ContinueBranch`, runs `continueBranch(ctx, row.WorkItemID, *row.SourceRepositoryID)` and then `takePullRequest`.

- [ ] **Step 1: Write the failing tests**
  - `TestApplyTransitionAction_ContinueBranch` follows `TestApplyTransitionAction_HomeRepoSwitch`: a `start_session`/`new` action with `ContinueBranch`, and an ended session on `agent/1`, gives `e.loom.created[0].Branch == "agent/1"`. With the switch off, `""`.
  - `TestApplyTransitionAction_QueuedStartKeepsContinueBranch`: with a closing row, the queued row has `ContinueBranch` true, as in the queued `AllowHomeRepo` case (`agent_session_transition_test.go:941-951`).
  - `TestQueuedStart_ContinueBranchSwitch` follows `TestQueuedStart_HomeRepoSwitch`:
    - the starter's `Start` gets `in.ContinueBranch == true`;
    - after an unclear first try, the retry's `ConfirmCreate.In.ContinueBranch == true`.
  - `TestConfirmStart_AdoptedContinuingStartMovesPullRequest`: a marked row and loom's lookup finding its session, with `create.In.ContinueBranch` and an open PR on `agent/1`. Expect `adopted == true` and `moves == {pr.ID: row.ID}`. With `ContinueBranch` false, there is no move.
  - `TestConfirmStart_RetriedCreateSendsTheSameBranch` (Review Focus 1): the lookup finds nothing and `create.In.ContinueBranch` is set, so `createAgain` creates, and the last `e.loom.created` entry has `Branch == "agent/1"`.

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'TestApplyTransitionAction_ContinueBranch|TestApplyTransitionAction_QueuedStartKeepsContinueBranch|TestQueuedStart_ContinueBranchSwitch|TestConfirmStart_' -race`
Expected: FAIL (no branch sent; queued row without `ContinueBranch`).

- [ ] **Step 3: Implement** the pass-through and the move in `ConfirmStart`.

- [ ] **Step 4: Wire both processes.**
  - Server: in the `if mirrorCfg.Enabled()` block at `main.go:508`, `agentDeps.BranchMirror = pullRequestDeps.Mirror`.
  - Worker:
    - declare `var agentBranchMirror service.AgentBranchMirror` beside `agentMirrors`;
    - in the mirror block, set it to `gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir})`;
    - pass `BranchMirror: agentBranchMirror` and `PullRequests: repository.NewPullRequestRepository(db)` to `NewAgentSessionService`.
  - Update `AgentSessionDeps`' doc comment: the worker sets `PullRequests` and `BranchMirror` for queued starts.

- [ ] **Step 5: Update `docs/ARCHITECTURE.md`.**
  - The start bullet: a start with `StartAgentInput.ContinueBranch` (an action with `continue_branch`; never a hand start) continues the item's newest branch in the picked repository (`continueBranch`, `api/internal/service/agent_session_branch.go`).
    - It cuts a new branch when there is no such session, the branch has a merged pull request, it has a closed one and none open, or the mirror lacks the branch.
    - Otherwise `loom.CreateRequest.Branch` carries the branch, and a refusal fails the start.
    - Once loom accepts the create, or `ConfirmStart` adopts it, the branch's open pull request moves to the session (`MoveToSession`, no event).
  - The transition actions bullets:
    - a `continue_branch` bullet shaped like `allow_home_repo`'s (CHECK `workflow_transition_actions_continue_branch_start`, key `transition_action_continue_branch_type`, the queued row's column);
    - change "forbids an agent and a skill on every other type" to allow a skill on `start_session`: its body follows the rendered prompt (`RenderTransitionPrompt`), resolved as the mover in the item's project, never a personal skill, and a missing one fails the action with `transition_action_skill_not_found`.

- [ ] **Step 6: Run the tests and make sure they pass**

Run: `cd api && mise exec -- go test ./... -race` and `make lint-docs`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/service/agent_session_transition.go api/internal/service/agent_session_transition_test.go api/internal/service/agent_session_queued_start.go api/internal/service/agent_session_queued_start_test.go api/internal/service/agent_session_confirm.go api/internal/service/agent_session_confirm_test.go api/internal/service/agent_session.go api/cmd/server/main.go api/cmd/worker/main.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-752] Workflow and queued starts continue the item's branch"
```

### Task 7: MCP carries the switch and a start-session skill

**Files:**
- Modify: `mcp/workflow_actions.go:64-77,253,288-309`
- Modify: `mcp/tool_save_transition_actions.go:20-35`
- Test: `mcp/tool_save_transition_actions_test.go`, `mcp/tool_get_workflows_test.go`

**Interfaces:**
- Consumes: the API's `continue_branch` and `skill_name` on `start_session` (Task 3).
- Produces:
  - `TransitionAction.ContinueBranch bool` (`json:"continue_branch"`), parsed as a boolean beside `allow_home_repo`.
  - The schema property `"continue_branch":{"type":"boolean","description":"start_session only: continue the item's earlier branch and take over its open pull request, instead of a new branch."}`.
  - The tool description adds that a `start_session` may also carry `skill_name`, whose text follows the prompt.
  - The summary line for a `start_session`:
    - names its skill as `session policy <policy>, skill /<name>`;
    - ends with `, continues the item's branch: <bool>` after the home-repository flag.

- [ ] **Step 1: Write the failing tests**
  - `TestSaveTransitionActions_SendsContinueBranchOnlyWhenGiven` follows `TestSaveTransitionActions_SendsAllowHomeRepoOnlyWhenGiven`, including the refusal of `"continue_branch": "yes"`.
  - The `get_workflows` test gets a `start_session` with `"skill_name": "implement"`, `"session_policy": "new"` and `"continue_branch": true`. Its output contains `start_session, session policy new, skill /implement` and `continues the item's branch: true`.

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd mcp && mise exec -- go test ./... -run 'TestSaveTransitionActions|TestGetWorkflows' -race`
Expected: FAIL.

- [ ] **Step 3: Implement** the field, the parse, the schema, the description and the summary line.

- [ ] **Step 4: Run the tests and make sure they pass**

Run: `make test-mcp`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add mcp/workflow_actions.go mcp/tool_save_transition_actions.go mcp/tool_save_transition_actions_test.go mcp/tool_get_workflows_test.go
git commit -m "[ADEVT-752] MCP: continue_branch, and a skill on start_session"
```

### Task 8: Web: the switch and the skill field on start-session actions

**Files:**
- Modify:
  - `web/src/api/transitionActionTypes.ts`;
  - `web/src/utils/transitionActions.ts:82-106`;
  - `web/src/components/transitionActions/TransitionActionFormModal.tsx`;
  - `web/src/components/transitionActions/TransitionActionRow.tsx:56-68`;
  - `web/src/utils/transitionActionApproval.ts:40-149`;
  - `web/src/components/assistant/TransitionActionApproval.tsx:22-31,137-141`;
  - `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`;
  - `test/e2e/lib/api.ts` (`TransitionAction` gains `continue_branch: boolean`).
- Test: `web/src/utils/transitionActions.test.ts`, `web/src/utils/transitionActionApproval.test.ts`, `test/e2e/tests/admin/transition-actions-ui.spec.ts`

**Interfaces:**
- Consumes: the API fields (Task 3).
- Produces:
  - `TransitionAction.continue_branch: boolean` and `TransitionActionInput.continue_branch?: boolean`;
  - `actionContinuesBranch(actionType: string, checked: boolean): boolean`;
  - `actionTakesSkill(type: TransitionActionType): boolean` (`run_agent` and `start_session`);
  - `skillNameError` checks names for both of those types;
  - `SettingField` gains `'continue_branch'`, last in `SETTING_FIELDS`;
  - the i18n keys:

| Key | English |
|---|---|
| `admin.workflowActions.continueBranch` | Continue the item's branch |
| `admin.workflowActions.continueBranchHint` | Start on the branch the item's last session pushed, and take over its open pull request, instead of a new branch. A merged or closed pull request starts a new branch. |
| `admin.workflowActions.continueBranchBadge` | continues branch |
| `admin.workflowActions.startSkillHelp` | A shared skill whose text follows the prompt as the session's instructions, without the leading slash. Personal skills can't be used. |

- [ ] **Step 1: Write the failing tests**

```ts
expect(actionContinuesBranch('start_session', true)).toBe(true)
expect(actionContinuesBranch('start_session', false)).toBe(false)
expect(actionContinuesBranch('prompt_session', true)).toBe(false)
expect(actionTakesSkill('start_session')).toBe(true)
expect(actionTakesSkill('run_agent')).toBe(true)
expect(actionTakesSkill('end_session')).toBe(false)
expect(skillNameError('start_session', 'Implement')).toBe('admin.workflowActions.skillNameInvalid')
expect(skillNameError('prompt_session', 'Implement')).toBeNull()
// transitionActionApproval.test.ts
// parse with continue_branch: true keeps it; with continue_branch: 'yes' → null
expect(patchSettings({ continue_branch: true, enabled: true })).toEqual([
  { field: 'enabled', value: true }, { field: 'continue_branch', value: true }])
```

E2E: `transition-actions-ui.spec.ts` gets a test shaped like the home-repository one, `a start-session action takes a skill and the continue-branch switch`:
- The switch "Continue the item's branch" shows only for `start_session`. The textbox "Skill (optional)" shows for `start_session` and `run_agent`, and not for `prompt_session` or `end_session`.
- Save a `start_session`/`new` with a prompt, skill `implement` and the switch on. The API lists `{ skill_name: 'implement', continue_branch: true }`, and the row shows `/implement` and "continues branch".
- Reopen it, switch the type to `prompt_session` and save. The API lists `{ action_type: 'prompt_session', skill_name: null, continue_branch: false }`.

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd web && mise exec -- npx vitest run src/utils/transitionActions.test.ts src/utils/transitionActionApproval.test.ts`
Expected: FAIL (`actionContinuesBranch` is not exported).

- [ ] **Step 3: Implement.**
  - The form:
    - the state gains `continue_branch`;
    - the switch and its hint follow the home-repository switch, for `start_session` only;
    - the skill input shows when `actionTakesSkill(form.action_type)`, with `startSkillHelp` for `start_session` and `skillNameHelp` for `run_agent`;
    - the body sends `skill_name: actionTakesSkill(type) ? form.skill_name : ''` (the empty string clears a skill left by a type change) and `continue_branch: actionContinuesBranch(type, form.continue_branch)`.
  - The row shows the skill badge for `start_session` too, and the "continues branch" badge.
  - The approval card:
    - labels `continue_branch` with `admin.workflowActions.continueBranch`;
    - a create shows the row for `start_session`, or when the switch is set.
  - Translate the four keys into the eight other locales.

- [ ] **Step 4: Run the tests and make sure they pass**

Run: `make test-web`, then the admin spec on the dev server as `docs/claude/e2e-dev-server.md` describes (`cd test/e2e && npx playwright test tests/admin/transition-actions-ui.spec.ts`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/transitionActionTypes.ts web/src/utils/transitionActions.ts web/src/utils/transitionActions.test.ts web/src/components/transitionActions/TransitionActionFormModal.tsx web/src/components/transitionActions/TransitionActionRow.tsx web/src/utils/transitionActionApproval.ts web/src/utils/transitionActionApproval.test.ts web/src/components/assistant/TransitionActionApproval.tsx web/src/i18n/ test/e2e/lib/api.ts test/e2e/tests/admin/transition-actions-ui.spec.ts
git commit -m "[ADEVT-752] Web: continue_branch, and a skill on start-session actions"
```

### Task 9: E2E: a continuing start keeps the branch and the pull request

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`:
  - `POST /api/v1/sessions` records `body.branch` as `created.branch`;
  - a session created with a branch reports that branch, ahead of the `PUT /__stub/branches` prefix and `agent/<id>`;
  - one line for this in the header comment.
- Modify: `test/e2e/lib/loom.ts:48-56` (`created.branch?: string`)
- Modify: `test/e2e/tests/workitems/transition-actions-trigger.spec.ts`: `withWorkflow` takes an optional set-up function (default `setUpAgentItem`), and gains a new test.

**Interfaces:**
- Consumes: everything above. `setUpPullRequestItem`, `PULL_BRANCH`, `startAgentAndWait` and `driveAgent` from `test/e2e/lib/loom.ts`.

- [ ] **Step 1: Write the failing test** `a start that continues the branch sends it and takes over the pull request`. Use `test.setTimeout(240000)`.
  - The actions, both on Open → In Progress:
    - `end_session` with the prompt `Commit and push your branch.`;
    - `start_session` with policy `new`, `continue_branch: true` and the prompt `Continue {{display_id}}.`.
  - The set-up is `setUpPullRequestItem`.
  - Then:
    1. Run `startAgentAndWait`.
    2. Open a pull request for that session through the API, as `openThroughApi` in `pull-requests.spec.ts` does (list `…/items/{n}/pull-requests/sessions`, POST `…/pull-requests`).
    3. Note the session row ID from the item's `…/agent-session`.
    4. Run `driveAgent(…, 'finished')`, and set the status back to `open`.
    5. Move the card to In Progress, and await the PATCH.

```ts
await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 210000 }).toBe(2)
const second = sessions.find((s) => s.created.prompt.includes(`Continue ${displayId}.`))!
const first = sessions.find((s) => s !== second)!
expect(second.created.branch).toBe(PULL_BRANCH)
expect(first.created.branch).toBeUndefined()
expect(second.created.prompt).toContain(PULL_BRANCH)
// GET …/items/{n}/agent-session (poll): data.session.id !== firstRowId && data.pull_request.number === pr.number
```

- [ ] **Step 2: Run it to make sure it fails**

Run: the spec on the dev server (`docs/claude/e2e-dev-server.md`): `cd test/e2e && npx playwright test tests/workitems/transition-actions-trigger.spec.ts -g 'continues the branch'`
Expected: FAIL (`second.created.branch` is undefined).

- [ ] **Step 3: Implement** the stub's recording and branch, and the `created.branch` type.

- [ ] **Step 4: Run the full gates**

Run: `make test`, `make test-db`, `make test-e2e`
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/transition-actions-trigger.spec.ts
git commit -m "[ADEVT-752] E2E: a continuing start keeps the branch and the pull request"
```

### Task 10: Draft the `implement` skill and the eight actions

These are attachments on ADEVT-752, not repository files. The live copies are created in Weaver after the deploy (Task 11). Write the drafts outside the worktree, and never commit them.

**Files:** none in the repository. Upload with `upload_attachment`:
- `implement-skill.md`: the name `implement`, the scope (project ADEVT), the description and the body;
- `dev-workflow-actions.md`: for each of the eight transitions in the spec's Part D table (with its transition ID), its actions in order, each with type, policy, skill, `continue_branch`, `post_output_as_comment` (off), `allow_home_repo` (off) and its prompt in a fenced block.

**Interfaces:**
- Consumes: the skill and switch from Tasks 3–6, and the action fields as `save_transition_actions` takes them (Task 7).

- [ ] **Step 1: Write `implement-skill.md`.**
  - The description says it is Dev Workflow's Implement stage, for loom sessions only, not for the assistant chat.
  - The body says what spec Part C lists, in its order: 0 Read, 1 Commit the documents, 2 Check the plan, 3 Build, 4 Open the pull request, 5 Run the final checks, 6 Post the hand-off, then Always.
  - It keeps each *(my call)* rule as written: the stale-plan rule, the override of `finishing-a-development-branch`, the review without a plan, the pull request opened before the final checks, and one hand-off comment.
  - It names only tools the session has (`get_items`, `add_comments`, `download_attachment`, `open_pull_request`).
- [ ] **Step 2: Write `dev-workflow-actions.md`** from spec Part D:
  - The five moves into Implement each get an `end_session` with the Part D final prompt, then a `start_session` (`new`, skill `implement`, `continue_branch` on, prompt `Moved from {{from_status}} to {{to_status}}.`).
  - Submit for Review is a `prompt_session` (`reuse`).
  - Request Changes is a `prompt_session` (`reuse`) whose prompt holds `{{comments}}`.
  - Approve is an `end_session`.
  - Each prompt says every point Part D lists for it.
- [ ] **Step 3: Verify the limits**

Run: `wc -c implement-skill.md` and `grep -o '{{[^}]*}}' dev-workflow-actions.md | sort -u`
Expected: at most 16384 bytes; placeholders only among `{{from_status}}`, `{{to_status}}`, `{{comments}}` and `{{display_id}}`; each prompt under 20,000 characters.

- [ ] **Step 4: Upload both** with `upload_attachment` to ADEVT-752, and name their attachment IDs in the Implement hand-off.

### Task 11: After the deploy (Aidan, not the Implement session)

Nothing here is in the branch. Do these once the code above is merged and deployed:

- [ ] Create the shared skill `implement`, scoped to project ADEVT, from `implement-skill.md`.
- [ ] Add the actions to Dev Workflow `3914f1c9-8f4d-43db-9a5c-4962e963eccb` from `dev-workflow-actions.md`, through the assistant's `save_transition_actions` or the workflow editor. Check that `get_workflows` shows each one as drafted.
- [ ] Run the spec's "Done when":
  - a test item goes Plan → Implement → Review → Implement → Review → Done in one Implement/Review session, with one pull request;
  - after a move back and a new Implement, it keeps the same branch and pull request;
  - an Implement started on a plan whose named files no longer match the code stops with the mismatch comment.
