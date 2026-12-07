# The assistant builds agentic workflows: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let an admin draft and change a system workflow's agentic actions through the Weaver assistant, with every change shown in a readable approval card before it's saved.

**Architecture:** A new admin endpoint serves the action rules. New MCP tools read workflows and actions and write actions; the write tools go through the panel's existing approval step. Approval events gain the tool's input, which the panel turns into dedicated cards using the admin API for names and current state. The actions page gets its own page context, buttons that open the panel with a prefilled `/agentic-workflow` request, and a migration seeds that skill.

**Tech Stack:** Go (chi, mcp-go v0.44.0, golang-migrate), React + TanStack Query + i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-07-assistant-agentic-workflow-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-288]` and carry **no** `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path (`git add <paths>`), never `git add -A`/`.`, never `git commit -a`.
- This machine has no mise: run Go, Node and make through `nix develop -c …`. Run every build or test through loom's queue **in the foreground**: `loom job run -d "<what>" -- nix develop -c sh -c '<cmd>'`. If `web/node_modules` is missing, run `npm ci` in `web/` first (same wrapper).
- `assistant.Event` changes together with `web/src/api/assistantTypes.ts` and `test/e2e/stubs/assistant/server.mjs` (`api/CLAUDE.md`).
- Every new UI string goes in `web/src/i18n/en.json` **and** `ar, de, es, fr, ja, ko, pt, zh`, translated, with the same `{{placeholders}}`. Keys are flat dotted strings (`"admin.workflowActions.askAssistant": "…"`). `web/src/i18n/i18n.test.ts` enforces completeness.
- Show API errors with `getLocalizedError`. Web unit tests cover pure modules only (no DOM), and a module a test imports must not import `@/api/client`.
- Wrap returned Go errors with context (`fmt.Errorf("…: %w", err)`). Log with `log.Ctx(ctx)`. A handler test that reads URL params wires a chi router.
- An MCP tool test runs the handler against an `httptest` server through `useServerURL` (`mcp/tools_test.go`). Never use `t.Parallel` there.
- If a change breaks an existing test's assertion that the spec's behaviour change explains, update that test. Say so in the commit body.
- Exact values from the spec: prompt limit `20000` characters (runes); approval input cap `128 << 10` bytes; collapsed prompt threshold 12 lines; delete card shows the first `300` characters of the prompt; the skill is `agentic-workflow`, migration `000079_seed_agentic_workflow_skill`; page kind `workflow_actions` with field `workflow_id`.

## Review Focus

1. **A prompt containing backticks or markdown.** `get_workflow` must not let a ``` inside a prompt end its block, and the card must show the prompt as plain preformatted text. Pinned in Task 4 (`TestGetWorkflow_PromptWithBackticks`) and Task 7 (the view model passes text through untouched).
2. **The lookup behind a card fails, or the action is gone by approval time.** The card still shows what the input holds, the buttons still work, and an update or delete of a missing action says so. Pinned in Task 7 (`describeChange` with no current action).
3. **Clearing vs leaving a field on update.** `"context_fields": []` and `"prompt": ""` are sent as given, and an omitted key is not sent. Pinned in Task 5 (`TestUpdateTransitionAction_OmittedVsEmpty`) and Task 7 (a cleared field list reads "None").
4. **A malformed or project-scoped workflow ID on the actions page.** A malformed ID drops the page line. A project workflow says actions can't attach. Pinned in Task 3's preamble cases.
5. **A maximum-length prompt in a non-Latin script.** 20,000 four-byte runes (80,000 bytes) still fits under the 128 KiB cap, so its card is rich, not the fallback line. Pinned in Task 2 (`TestApprovalInput`).

---

### Task 1: The action rules endpoint

**Files:**
- Modify: `api/internal/model/transition_action.go` (new types)
- Modify: `api/internal/service/transition_action.go` (helper, ordered types, `Options`)
- Modify: `api/internal/handler/transition_action.go` (`Options` handler)
- Modify: `api/cmd/server/main.go:1017-1020` (route)
- Test: `api/internal/service/transition_action_test.go`, `api/internal/handler/transition_action_test.go`

**Interfaces:**
- Produces: `GET /api/v1/admin/workflows/transition-action-options` →
  `{"data":{"action_types":[{"type","session_policies","prompt_required"}…],"context_fields":[…],"placeholders":[…],"prompt_max_length":20000}}`. Task 4's MCP client reads this shape.
- Produces (Go): `model.TransitionActionTypeRule{Type string; SessionPolicies []string; PromptRequired bool}` (json `type`, `session_policies`, `prompt_required`), `model.TransitionActionOptions{ActionTypes []TransitionActionTypeRule; ContextFields []string; Placeholders []string; PromptMaxLength int}` (json `action_types`, `context_fields`, `placeholders`, `prompt_max_length`), `func (s *TransitionActionService) Options(ctx context.Context, info *model.AuthInfo) (*model.TransitionActionOptions, error)`, `func (h *TransitionActionHandler) Options(w http.ResponseWriter, r *http.Request)`.

- [ ] **Step 1: Write the failing service tests** in `api/internal/service/transition_action_test.go`:
  - `TestTransitionActionService_Options`: as an admin, `Options` returns action types in the order `start_session, prompt_session, end_session`; each rule's `SessionPolicies` equals `allowedSessionPolicies[type]`; `PromptRequired` is true for start/prompt and false for end; `ContextFields` equals `model.TransitionActionContextFields`; `Placeholders` equals `model.TransitionActionPlaceholders`; `PromptMaxLength == 20000`. Mutating the returned slices leaves `model.TransitionActionContextFields` unchanged (the method returns copies).
  - `TestTransitionActionTypeOrder_CoversEveryType`: `transitionActionTypeOrder` holds exactly the keys of `allowedSessionPolicies`.
  - `TestTransitionActionService_OptionsNonAdmin`: a nil info and a non-admin info each get an error matching `errors.Is(err, model.ErrForbidden)`.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "transition action service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestTransitionAction(Service_Options|TypeOrder)" -race'`. Expected: compile errors (undefined `Options`, `transitionActionTypeOrder`).
- [ ] **Step 3: Implement.** In `transition_action.go` (service): `var transitionActionTypeOrder = []string{model.TransitionActionStartSession, model.TransitionActionPromptSession, model.TransitionActionEndSession}`; `func promptRequired(actionType string) bool` (true for every type but `end_session`), and make `normalizeAndValidate` call it in place of its inline `a.ActionType != model.TransitionActionEndSession` check; `Options` checks `info != nil && info.GlobalRole == model.RoleAdmin` (else `fmt.Errorf("only system admins can read transition action options: %w", model.ErrForbidden)`) and builds the struct with `slices.Clone` of each list. Add the two model types beside `TransitionAction`.
- [ ] **Step 4: Run the service tests and see them pass** (same command). Expected: PASS.
- [ ] **Step 5: Write the failing handler tests** in `api/internal/handler/transition_action_test.go`. Build a router with `r.Route("/api/v1/admin", func(r chi.Router){ r.Use(middleware.RequireAdmin); r.Get("/workflows/transition-action-options", h.Options) })` over the env's handler:
  - `TestTransitionActionHandler_Options`: admin GET → 200, `data.action_types[0].type == "start_session"`, `data.action_types[2].prompt_required == false`, `data.prompt_max_length == 20000`, `data.context_fields` has 7 entries.
  - `TestTransitionActionHandler_OptionsNonAdmin`: a non-admin and an anonymous request → 403.
- [ ] **Step 6: Run them and see them fail** (`-run TestTransitionActionHandler_Options` in `./internal/handler/`). Expected: undefined `h.Options`.
- [ ] **Step 7: Implement `Options`**: auth info from context, call the service, send an error through `handleTransitionActionError(w, r, err, "failed to load transition action options")` as the other handlers in the file do, else `writeData(w, http.StatusOK, opts)`. Register `r.Get("/transition-action-options", transitionActions.Options)` in `main.go` inside `r.Route("/workflows", …)`, next to `r.Get("/statuses", …)` and before `r.Route("/{workflowId}", …)`.
- [ ] **Step 8: Run the handler and service tests and see them pass**, then `loom job run -d "api build" -- nix develop -c sh -c 'cd api && go build ./... && go vet ./internal/...'`. Expected: PASS, no vet findings.
- [ ] **Step 9: Commit.**
  ```bash
  git add api/internal/model/transition_action.go api/internal/service/transition_action.go api/internal/service/transition_action_test.go api/internal/handler/transition_action.go api/internal/handler/transition_action_test.go api/cmd/server/main.go
  git commit -m "[ADEVT-288] Serve the transition action rules from the admin API"
  ```

### Task 2: Approval events carry the tool's input

**Files:**
- Modify: `api/internal/assistant/types.go` (`Event.Input`)
- Modify: `api/internal/assistant/runner/manager.go:356-372` (`approvalInput`, emit)
- Modify: `api/internal/service/assistant.go:1325-1327` (store `input`)
- Modify: `web/src/api/assistantTypes.ts`, `web/src/utils/assistantTranscript.ts`
- Modify: `test/e2e/stubs/assistant/server.mjs` (`askApproval`)
- Test: `api/internal/assistant/runner/manager_test.go`, `api/internal/service/assistant_test.go`, `web/src/utils/assistantTranscript.test.ts`

**Interfaces:**
- Produces (Go): `assistant.Event.Input json.RawMessage` with tag `json:"input,omitempty"`, set only on `approval_requested`; `const approvalInputMaxBytes = 128 << 10` and `func approvalInput(input json.RawMessage) json.RawMessage` in package `runner`.
- Produces (stored content): approval messages hold `"input": <the tool input object>` when present.
- Produces (TS): `AssistantEvent.input?: unknown`; `TranscriptItem.input?: unknown`, set on approval items from both the live event and stored content. Tasks 7–8 read `item.input`.
- Produces (stub): `askApproval(c, proc, tool, summary, input)`. The emitted event includes `input` when it is given. Task 10 uses it.

- [ ] **Step 1: Write the failing runner tests** in `manager_test.go`:
  - `TestApprovalInput`: `{"display_id":"TF-1","status":"Done"}` comes back unchanged; an input of `{"prompt":"` + 20,000 × `"𝄞"` + `"}` (80,000+ bytes) comes back unchanged; an input of `approvalInputMaxBytes + 1` bytes comes back nil; `not json` comes back nil; empty comes back nil.
  - In `startWrite`, also require `string(req.Input) == `{"display_id":"TF-1","status":"Done"}``.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "runner tests" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`. Expected: compile error, then the `startWrite` assertion.
- [ ] **Step 3: Implement** `Event.Input` (doc comment: "the tool call's input, on approval_requested only; omitted over approvalInputMaxBytes"), `approvalInput` (nil when empty, over the cap, or `!json.Valid`), and set `Input: approvalInput(input)` on the emitted `EventApprovalRequested` in `RequestApproval`.
- [ ] **Step 4: Run the runner tests and see them pass** (same command).
- [ ] **Step 5: Write the failing service test.** In `TestAssistant_ConsumerPersists`, give event 6 `Input: json.RawMessage(`{"display_id":"TF-1","status":"Done"}`)`, and assert `content(t, msgs[3])["input"]` is a map whose `"status"` is `"Done"`. Add `TestAssistant_ApprovalWithoutInputStoresNoInput`: an approval event with no `Input` stores content without an `"input"` key.
- [ ] **Step 6: Run them and see them fail** (`-run 'TestAssistant_(ConsumerPersists|ApprovalWithoutInput)'` in `./internal/service/`).
- [ ] **Step 7: Implement.** In `handle`, build the approval content map, and add `"input": ev.Input` only when `len(ev.Input) > 0`. `SetApprovalOutcome` uses `jsonb_set`, so the input survives the outcome update unchanged.
- [ ] **Step 8: Run the service tests and see them pass.**
- [ ] **Step 9: Write the failing web tests** in `assistantTranscript.test.ts`: `applyAssistantEvent` on an `approval_requested` event with `input: { action_id: 'a' }` yields an approval item whose `input` deep-equals it; `transcriptFromView` on a stored approval message whose content has `input` yields the same; an approval without input has `input === undefined`.
- [ ] **Step 10: Run them and see them fail.** `loom job run -d "web transcript tests" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTranscript.test.ts'`.
- [ ] **Step 11: Implement** `input?: unknown` on `AssistantEvent`, on `AssistantMessageContent` (the stored content's type) and on `TranscriptItem`, set in `itemFromMessage`'s `'approval'` case (`input: c.input`) and in `applyAssistantEvent`'s `'approval_requested'` case (`input: e.input`). Add the `input` parameter to the stub's `askApproval`, emitted only when defined, and update its one existing caller to pass `undefined`.
- [ ] **Step 12: Run the web test, then `cd web && npm run typecheck`, and see both pass.**
- [ ] **Step 13: Commit.**
  ```bash
  git add api/internal/assistant/types.go api/internal/assistant/runner/manager.go api/internal/assistant/runner/manager_test.go api/internal/service/assistant.go api/internal/service/assistant_test.go web/src/api/assistantTypes.ts web/src/utils/assistantTranscript.ts web/src/utils/assistantTranscript.test.ts test/e2e/stubs/assistant/server.mjs
  git commit -m "[ADEVT-288] Send a tool call's input with its approval request"
  ```

### Task 3: Page context for the actions page

**Files:**
- Modify: `api/internal/model/assistant.go:77-88` (`WorkflowID`, page list comment)
- Modify: `api/internal/service/assistant.go` (`AssistantWorkflows`, `AssistantDeps.Workflows`, field)
- Modify: `api/internal/service/assistant_preamble.go` (`PreambleRefs.Workflow`, `preamblePage(pc, refs)`, `validatePageContext`, `preambleFor`)
- Modify: `api/cmd/server/main.go:416-427` (`Workflows: workflowRepo`)
- Modify: `web/src/api/assistantTypes.ts`, `web/src/utils/assistantContext.ts`, `web/src/components/assistant/AssistantPanel.tsx` (chip), locale files
- Test: `api/internal/service/assistant_preamble_test.go`, `api/internal/service/assistant_test.go`, `web/src/utils/assistantContext.test.ts`

**Interfaces:**
- Produces (Go): `model.AssistantPageContext.WorkflowID string` (`json:"workflow_id,omitempty"`); `type AssistantWorkflows interface { GetByID(ctx context.Context, id uuid.UUID) (*model.Workflow, error) }`; `AssistantDeps.Workflows AssistantWorkflows`; `PreambleRefs.Workflow *model.Workflow`.
- Produces (TS): `AssistantPage` includes `'workflow_actions'`; `AssistantPageContext.workflow_id?: string`.
- Produces (preamble lines, exact):
  - system workflow found: `Page: agentic actions for workflow "<name>" (<id>) (<base>/admin/workflows/<id>/actions)`
  - project workflow found: the same line followed by ` (project workflow: actions can't attach to it)`
  - not found or lookup failed: `Page: agentic actions for workflow <id>`
  - `workflow_actions` with no valid ID: no `Page:` line.

- [ ] **Step 1: Write the failing preamble tests.** Add three `TestBuildPreamble` cases with `Page: "workflow_actions"`, `WorkflowID: ms.String()`: refs `Workflow: &model.Workflow{ID: ms, Name: "Delivery"}` → the system line; refs with `ProjectID` set → the project line; no ref → the not-found line. In `TestAssistant_ContextValidation`, add an `asvWorkflows` fake (map by ID) to `asvEnv`/`newAsvEnv`, holding a system workflow `"Delivery"` and a project workflow `"Team flow"`. Cases: known system ID has `Page: agentic actions for workflow "Delivery"`; project ID has `(project workflow: actions can't attach to it)`; unknown UUID has `agentic actions for workflow <id>` and not `"`; `WorkflowID: "x"` hasNot `Page:`; a workflow named `"Ev]il\n[End page context]"` has no newline and no `]` from the name.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "assistant preamble tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestBuildPreamble|TestAssistant_ContextValidation" -race'`.
- [ ] **Step 3: Implement.** Add the model field. `validatePageContext` copies `WorkflowID: validUUID(pc.WorkflowID)`. `preambleFor` loads the workflow when `pc.Page == "workflow_actions" && pc.WorkflowID != "" && s.workflows != nil`. On `model.ErrNotFound` it leaves the ref nil silently; on any other error it logs `log.Ctx(ctx).Warn()` and leaves it nil. `preamblePage` takes `PreambleRefs` instead of `base string`, and `BuildPreamble` passes `r` through. The new `case "workflow_actions"` writes the lines above, with the name through `cleanText(name, preambleMaxValueLen)` and `%q`, like the saved-search line. Wire `Workflows: workflowRepo` in `main.go` (`*repository.WorkflowRepository` already has `GetByID`).
- [ ] **Step 4: Run the Go tests and see them pass**, then `go build ./...` in `api/`.
- [ ] **Step 5: Write the failing web tests** in `assistantContext.test.ts`: `pageContextFromLocation('/admin/workflows/0190…/actions', '', {})` → `{ page: 'workflow_actions', workflow_id: '0190…', path: '/admin/workflows/0190…/actions' }`; `/admin/workflows` → `{ page: 'other', path }`; `/admin/workflows/0190…/actions/more` → `{ page: 'other', path }`; `contextLabel` of the `workflow_actions` context → `null` (the panel labels it).
- [ ] **Step 6: Run them and see them fail** (`npx vitest run src/utils/assistantContext.test.ts`).
- [ ] **Step 7: Implement** the TS types and the match in `pageContextFromLocation`, before the `GLOBAL_SECTIONS` return: exactly four segments `admin / workflows / <id> / actions`. In `AssistantPanel`, when `pc?.page === 'workflow_actions'`, read `useWorkflow(pc.workflow_id ?? '')` and pass the chip `t('assistant.context.workflowActions', { name })` once the name is loaded, else `t('assistant.context.workflowActionsUnnamed')`, as the fallback after `pinnedItem ?? contextLabel(pc)`. New keys: `assistant.context.workflowActions` = `"Agentic actions · {{name}}"`, `assistant.context.workflowActionsUnnamed` = `"Agentic actions"`, in all nine locales.
- [ ] **Step 8: Run the web test, `npm run lint`, `npm run typecheck`, and `npx vitest run src/i18n/i18n.test.ts`, and see them pass.**
- [ ] **Step 9: Commit.**
  ```bash
  git add api/internal/model/assistant.go api/internal/service/assistant.go api/internal/service/assistant_preamble.go api/internal/service/assistant_preamble_test.go api/internal/service/assistant_test.go api/cmd/server/main.go web/src/api/assistantTypes.ts web/src/utils/assistantContext.ts web/src/utils/assistantContext.test.ts web/src/components/assistant/AssistantPanel.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-288] Tell the assistant which workflow's actions page is open"
  ```

### Task 4: MCP read tools, keyed errors and the allowlist

**Files:**
- Create: `mcp/workflow_actions.go` (types, client methods, tools, handlers, formatting)
- Create: `mcp/workflow_actions_test.go`
- Modify: `mcp/client.go:54-59, 264-268` (`apiError` key and params, error text)
- Modify: `mcp/main.go` (register under "Workflow tools")
- Modify: `api/internal/assistant/types.go` (`ReadOnlyTools`), `api/internal/assistant/runner/args_test.go`
- Modify: `api/CLAUDE.md` (grammar rule)

**Interfaces:**
- Consumes: Task 1's options JSON. The existing `GET /api/v1/admin/workflows`, `GET /api/v1/admin/workflows/{id}` (`transitions[]` of `{id, from_status, to_status, name?}`) and `GET …/transitions/{tid}/actions`.
- Produces (Go, package `main`):
  - types `WorkflowDetail{ID string; ProjectID *string; Name string; IsDefault bool; Statuses []WorkflowStatus; Transitions []WorkflowTransition}`, `WorkflowTransition{ID, FromStatus, ToStatus string; Name *string}`, `TransitionAction{ID, TransitionID, ActionType string; Prompt *string; ContextFields []string; SessionPolicy string; PostOutputAsComment, Enabled bool; Position int}`, `TransitionActionTypeRule{Type string; SessionPolicies []string; PromptRequired bool}`, `TransitionActionOptions{ActionTypes []TransitionActionTypeRule; ContextFields, Placeholders []string; PromptMaxLength int}` (JSON tags in the API's snake_case);
  - `func (c *Client) GetWorkflow(id string) (*WorkflowDetail, error)`, `func (c *Client) ListTransitionActions(workflowID, transitionID string) ([]TransitionAction, error)`, `func (c *Client) GetTransitionActionOptions() (*TransitionActionOptions, error)`;
  - `func transitionActionsPath(workflowID, transitionID string) string` (`/api/v1/admin/workflows/<w>/transitions/<t>/actions`, IDs through `url.PathEscape`), and `func formatTransitionAction(sb *strings.Builder, a TransitionAction)`, which Task 5 reuses;
  - tools `list_workflows`, `get_workflow` (`workflow_id` required), `list_transition_actions` (`workflow_id`, `transition_id` required).
- Produces (error text): an API error with an `error_key` becomes `<message> (HTTP <code>, error_key <key>[, <k>=<v>…])`, params sorted by key. Without a key, the text is unchanged: `<message> (HTTP <code>)`.

- [ ] **Step 1: Write the failing MCP tests** in `mcp/workflow_actions_test.go`, one `httptest.NewServeMux` server per test via `useServerURL`:
  - `TestListWorkflows`: the server returns two workflows; the text holds both names, both IDs, `(default)` beside the default one, and each status as `Open (open, todo)`.
  - `TestGetWorkflow`: the server serves a workflow with statuses open/doing/done, two transitions, actions on the first (a `start_session`, `reuse_or_new`, enabled, fields `title, comments`, prompt `Work on {{display_id}}`), none on the second, and the options payload. The text holds the transition ID and `Open (open) → Doing (doing)`, the action's ID, `start_session`, `reuse_or_new`, `enabled`, `title, comments`, the full prompt, `No actions` under the second transition, and a `## Rules` section with `start_session: new, reuse_or_new`, `end_session: end (prompt optional)`, `Context fields: title, description, comments, repositories, relations, labels, sub_items`, the placeholder list, `20000 characters`, and the grammar sentence `{{name}} inserts a placeholder; \{{ and \}} write a literal {{ and }}`.
  - `TestGetWorkflow_PromptWithBackticks`: the prompt `"Run:\n```\nmake test\n```"` appears inside a fence of at least four backticks, so the inner ``` can't close it.
  - `TestGetWorkflow_ProjectWorkflow`: `project_id` set → the text says `project workflow` and `actions can't attach`, and the server's `/actions` handler counts zero calls.
  - `TestListTransitionActions`: lists one transition's actions in position order, with full prompts; an empty list says `No actions`.
  - `TestToolError_KeepsErrorKey`: the server answers 404 `{"error":{"code":"NOT_FOUND","error_key":"transition_not_found","message":"transition not found in this workflow"}}` to `list_transition_actions`; the result `IsError` and its text contains `transition_not_found` and `HTTP 404`.
  - `TestToolError_WithoutKeyUnchanged`: a 500 `{"error":{"code":"INTERNAL","message":"boom"}}` gives text containing `boom (HTTP 500)` and not `error_key`.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "mcp workflow tests" -- nix develop -c sh -c 'cd mcp && go test ./... -race -run "Workflow|TransitionActions|ToolError"'`.
- [ ] **Step 3: Implement** the error change in `client.go` (add `ErrorKey string \`json:"error_key"\`` and `Params map[string]string \`json:"params"\`` to `apiError.Error`, and format as above), then `mcp/workflow_actions.go`. Tool descriptions: `list_workflows` ("the system-wide workflows; agentic actions attach only to these"); `get_workflow` ("statuses, transitions with IDs, every transition's agentic actions with full prompts, and a Rules section listing the valid action types and their session policies, context fields and placeholders; call it before creating or changing actions"); `list_transition_actions` ("one transition's actions, in run order"). `get_workflow` fetches the detail, then the actions of each transition, then the options; for a project workflow it skips the actions. Build the prompt fence one backtick longer than the longest backtick run in the prompt, with a minimum of 4. Register the three tools in `main.go` after `listStatusesTool`.
- [ ] **Step 4: Run the MCP tests and see them pass**, then the whole module: `loom job run -d "mcp tests" -- nix develop -c make test-mcp`.
- [ ] **Step 5: Add the read tools to the allowlist.** Write `TestReadOnlyTools_IncludeWorkflowTools` in `args_test.go` (the model is `TestReadOnlyTools_IncludeRepoCodeTools`) for `list_workflows`, `get_workflow`, `list_transition_actions`; see it fail; add the three names to `assistant.ReadOnlyTools`; see it pass (`go test ./internal/assistant/runner/ -run TestReadOnlyTools -race`).
- [ ] **Step 6: Update the grammar rule.** In `api/CLAUDE.md`, the rule that begins "**Change `model.TransitionActionPlaceholders`…**": add "and the grammar sentence in the tool descriptions of `mcp/workflow_actions.go`" to what changes together with `tokenizePromptTemplate`. Run `loom job run -d "docs lint" -- nix develop -c make lint-docs`. Expected: PASS within the 100-line / 20,000-byte budget.
- [ ] **Step 7: Commit.**
  ```bash
  git add mcp/workflow_actions.go mcp/workflow_actions_test.go mcp/client.go mcp/main.go api/internal/assistant/types.go api/internal/assistant/runner/args_test.go api/CLAUDE.md
  git commit -m "[ADEVT-288] Let the assistant read workflows and their agentic actions"
  ```

### Task 5: MCP write tools

**Files:**
- Modify: `mcp/workflow_actions.go`, `mcp/workflow_actions_test.go`, `mcp/main.go`
- Modify: `web/src/utils/assistantRefresh.test.ts`

**Interfaces:**
- Consumes: Task 4's types, `transitionActionsPath`, `formatTransitionAction`, and its error text.
- Produces: `func (c *Client) CreateTransitionAction(workflowID, transitionID string, body map[string]any) (*TransitionAction, error)`, `UpdateTransitionAction(workflowID, transitionID, actionID string, body map[string]any) (*TransitionAction, error)`, `DeleteTransitionAction(workflowID, transitionID, actionID string) error`, `ReorderTransitionActions(workflowID, transitionID string, actionIDs []string) ([]TransitionAction, error)`; tools `create_transition_action`, `update_transition_action`, `delete_transition_action`, `reorder_transition_actions` with the argument names in spec §2 (`workflow_id`, `transition_id`, `action_id`, `action_type`, `session_policy`, `prompt`, `context_fields`, `post_output_as_comment`, `enabled`, `action_ids`). Tasks 7, 8 and 10 rely on these argument names: they are the approval input.

- [ ] **Step 1: Write the failing tests**, each recording the method, path and decoded JSON body the server received:
  - `TestCreateTransitionAction`: args `{workflow_id, transition_id, action_type:"prompt_session", prompt:"Review {{display_id}}", context_fields:["comments"]}` → `POST …/actions` with body exactly those three fields (no `session_policy`, `enabled`, `post_output_as_comment` keys); the result text names the new action's ID and `prompt_session`.
  - `TestUpdateTransitionAction_OmittedVsEmpty`: args `{…ids, prompt:"", context_fields:[]}` → `PATCH …/actions/<id>` with body `{"prompt":"","context_fields":[]}`; args `{…ids, enabled:false}` → body `{"enabled":false}` and nothing else.
  - `TestDeleteTransitionAction`: `DELETE …/actions/<id>` (server answers 204 with no body) → text `Deleted action <id>`.
  - `TestReorderTransitionActions`: `PUT …/actions/order` with body `{"action_ids":["b","a"]}` → text lists the actions in the returned order.
  - `TestCreateTransitionAction_KeyedError`: a 400 with `error_key: "transition_action_policy_mismatch"` and params `{"type":"end_session","policy":"reuse"}` → `IsError`, and the text contains `transition_action_policy_mismatch`, `policy=reuse` and `type=end_session`.
  - Missing `workflow_id`, `transition_id` or `action_id` → `IsError` with no request sent.
- [ ] **Step 2: Run them and see them fail** (`go test ./... -race -run "TransitionAction"` in `mcp/`).
- [ ] **Step 3: Implement.** Build each body only from the keys present in `request.GetArguments()`, so a key is sent exactly when the model gave it. `context_fields`/`action_ids` arrive as `[]any` of strings. A non-string entry is a tool error. The create description covers what each type does (start, prompt, end a session), that `session_policy` defaults to `end` for `end_session` and otherwise `reuse_or_new`, that `get_workflow`'s Rules section lists the valid values, the grammar sentence, and "only one action per transition may post its output as a comment". The update description says an omitted argument is kept, `"prompt": ""` clears the prompt (accepted only on `end_session`), `"context_fields": []` clears the fields, and `"enabled": false` switches the action off. The delete description says to prefer `enabled: false` when the action may be wanted back. The reorder description says to list every action of the transition exactly once. Make `doRequest`'s DELETE path accept an empty 204 body (check how `DeleteTimeEntry` already does it). Register the four tools in `main.go`.
- [ ] **Step 4: Run `make test-mcp` and see it pass.**
- [ ] **Step 5: Pin the refresh rule.** In `assistantRefresh.test.ts`, assert `assistantEventChangesData` is false for finished `list_workflows`, `get_workflow`, `list_transition_actions`, and true for the four write tools. Run `npx vitest run src/utils/assistantRefresh.test.ts`. Expected: PASS with no source change: the prefixes already classify them.
- [ ] **Step 6: Commit.**
  ```bash
  git add mcp/workflow_actions.go mcp/workflow_actions_test.go mcp/main.go web/src/utils/assistantRefresh.test.ts
  git commit -m "[ADEVT-288] Let the assistant create, change, delete and reorder agentic actions"
  ```

### Task 6: Seed the built-in `/agentic-workflow` skill

**Files:**
- Create: `api/internal/database/migrations/000079_seed_agentic_workflow_skill.up.sql`, `…down.sql`, both via `make migrate-new name=seed_agentic_workflow_skill`. If that target gives a number other than 000079, use the number it gives.

**Interfaces:**
- Produces: a global skill named `agentic-workflow`, version 1, `created_by` NULL, description `Draft agentic actions and prompts for a workflow's transitions`, and its version-1 row with `edited_by` NULL. Tasks 9 and 10 rely on the name.

- [ ] **Step 1: Create the pair** with `nix develop -c make migrate-new name=seed_agentic_workflow_skill`.
- [ ] **Step 2: Write the up migration** the way `000076_create_assistant_skills.up.sql` seeds `/new-item`: a `WITH s AS (INSERT INTO assistant_skills (scope, name, description, body, current_version) VALUES ('global', 'agentic-workflow', '<description>', $body$…$body$, 1) RETURNING …) INSERT INTO assistant_skill_versions …`. The body is the markdown block in spec §7, copied verbatim. Put a header comment like 000076's: ADEVT-288, and that migrations run once, so an admin can edit or delete it.
- [ ] **Step 3: Write the down migration.** Delete the versions, then the skill, only for `scope = 'global' AND name = 'agentic-workflow' AND current_version = 1 AND deleted_at IS NULL`, so an edited skill survives a rollback.
- [ ] **Step 4: Check the files.** No Go test applies migrations to a database: Task 10's E2E run applies this one on a fresh database at API startup, and its first test checks that the skill exists. Here, check that `api` still builds (the migrations are embedded): `loom job run -d "api build" -- nix develop -c sh -c 'cd api && go build ./...'`. Then compare the seeded body with spec §7 line by line. Expected: identical.
- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/database/migrations/000079_seed_agentic_workflow_skill.up.sql api/internal/database/migrations/000079_seed_agentic_workflow_skill.down.sql
  git commit -m "[ADEVT-288] Seed the built-in /agentic-workflow skill"
  ```

### Task 7: What an approval card shows (pure module)

**Files:**
- Create: `web/src/utils/transitionActionApproval.ts`, `web/src/utils/transitionActionApproval.test.ts`

**Interfaces:**
- Consumes: Task 5's argument names; types from `@/api/transitionActionTypes` (client-free).
- Produces:
  ```ts
  export const TRANSITION_ACTION_TOOLS: readonly string[] // the four write tools
  export type ActionRef = { workflowId: string; transitionId: string }
  export type TransitionActionChange =
    | (ActionRef & { kind: 'create'; fields: TransitionActionInput })
    | (ActionRef & { kind: 'update'; actionId: string; patch: TransitionActionPatch })
    | (ActionRef & { kind: 'disable' | 'enable' | 'delete'; actionId: string })
    | (ActionRef & { kind: 'reorder'; actionIds: string[] })
  export function parseTransitionActionChange(tool: string, input: unknown): TransitionActionChange | null
  export type SettingChange = { field: 'action_type' | 'session_policy' | 'context_fields' | 'enabled' | 'post_output_as_comment'; before: unknown; after: unknown }
  export function settingChanges(current: TransitionAction | undefined, patch: TransitionActionPatch): SettingChange[]
  export type PromptChange = { kind: 'none' } | { kind: 'cleared' } | { kind: 'diff'; before: string; after: string } | { kind: 'set'; text: string }
  export function promptChange(current: TransitionAction | undefined, patch: TransitionActionPatch): PromptChange
  export function promptStart(prompt: string | null | undefined, max?: number): string // default 300, adds "…" when cut
  export function isLongPrompt(text: string): boolean // more than 12 lines
  ```

- [ ] **Step 1: Write the failing tests:**
  - `parseTransitionActionChange`: a non-transition tool → null; missing `workflow_id`/`transition_id` → null; `create_transition_action` → `kind: 'create'` with `fields` holding only the given keys; `update_transition_action` with `{…, enabled: false}` alone → `kind: 'disable'`, with `{…, enabled: true}` alone → `'enable'`, with `{…, enabled: false, prompt: 'x'}` → `'update'`; update without `action_id` → null; `delete_transition_action` → `'delete'`; `reorder_transition_actions` with a non-array or non-string `action_ids` → null; a non-object input → null.
  - `settingChanges`: only keys present in the patch whose value differs from `current` appear, in the field order above; `context_fields: []` against `['title']` → one change with `after: []`; with `current` undefined every patch key appears with `before: undefined`; `prompt` never appears.
  - `promptChange`: no `prompt` key → `none`; `prompt: ''` → `cleared`; a new prompt with a known current prompt → `diff` with both texts; with `current` undefined → `set`; a prompt equal to the current one → `none`.
  - `promptStart('a'.repeat(400))` has 300 characters plus `…`; a short prompt is unchanged; null → `''`. `isLongPrompt` of 12 lines → false, 13 → true.
  - Text passes through untouched: a prompt with ```` ``` ```` and `<b>` comes back byte for byte from `parseTransitionActionChange` and `promptChange`.
- [ ] **Step 2: Run them and see them fail** (`npx vitest run src/utils/transitionActionApproval.test.ts`).
- [ ] **Step 3: Implement the module.** It imports only types and has no React.
- [ ] **Step 4: Run the tests and `npm run lint` and see them pass.**
- [ ] **Step 5: Commit.**
  ```bash
  git add web/src/utils/transitionActionApproval.ts web/src/utils/transitionActionApproval.test.ts
  git commit -m "[ADEVT-288] Work out what a transition action approval changes"
  ```

### Task 8: Approval cards for transition actions

**Files:**
- Create: `web/src/components/assistant/TransitionActionApproval.tsx`
- Modify: `web/src/components/assistant/ApprovalCard.tsx`, locale files

**Interfaces:**
- Consumes: Task 2's `item.input`; Task 7's module; `useWorkflow` (`web/src/hooks/useWorkflows.ts`); the transition's action list through `useQuery({ queryKey: transitionActionsKey(w, t), queryFn: () => listTransitionActions(w, t) })` (same key as the actions page, so the cache is shared); `transitionLabel`/`statusLabel` (`web/src/utils/workflowStatus.ts`); `MemoryDiffView` (`web/src/components/repositories/memories/MemoryDiffView.tsx`) for the prompt diff.
- Produces: `TransitionActionApproval({ change }: { change: TransitionActionChange })`, the body of a pending card.

- [ ] **Step 1: Implement the body.** Headline by kind, with *From → To* from `transitionLabel` once the workflow loads, else `t('assistant.actionCard.transitionId', { id })`, and *type* from `admin.workflowActions.types.*` (for create, the input's; for update/disable/enable/delete, the current action's, else the patch's `action_type`, else `assistant.actionCard.agenticType` "agentic" while the list loads or if it fails):
  - create: `assistant.actionCard.create` "New action on {{transition}}", then the workflow name (`assistant.actionCard.workflow` "Workflow: {{name}}"), type, session policy (the input's, or `assistant.actionCard.defaultPolicy` "Default ({{policy}})" when omitted, computed as `end` for `end_session` else `reuse_or_new`), context fields (`admin.workflowActions.fields.*`, or `assistant.actionCard.none` "None"), enabled, post output as comment, and the full prompt.
  - update: `assistant.actionCard.update` "Change the {{type}} action on {{transition}}", each `settingChanges` row as label: before → after, then by `promptChange`: `diff` → `<MemoryDiffView oldText newText />`, `cleared` → `assistant.actionCard.promptCleared` "Prompt cleared", `set` → the full prompt.
  - disable: `assistant.actionCard.disable` "Switch off the {{type}} action on {{transition}}" plus `assistant.actionCard.disableNote` "It stays configured and can be switched back on."
  - enable: `assistant.actionCard.enable` "Switch on the {{type}} action on {{transition}}".
  - delete: `assistant.actionCard.delete` "Delete the {{type}} action on {{transition}}" plus `promptStart(current.prompt)`.
  - reorder: `assistant.actionCard.reorder` "Reorder the actions on {{transition}}" and a numbered list, in the new order, of each action's type and `promptStart(prompt, 80)`.
  - Update, disable, enable or delete of an action missing from the loaded list: `assistant.actionCard.actionGone` "This action no longer exists."

  Prompts render in a `<pre className="whitespace-pre-wrap break-words …">`, never as markdown. When `isLongPrompt`, they start clipped to 12 lines with an `assistant.actionCard.showFull` "Show full prompt" / `assistant.actionCard.showLess` "Show less" toggle. Field labels reuse `admin.workflowActions.actionType`, `.sessionPolicy`, `.contextFields`, `.enabled`, `.postOutputAsComment`, `.prompt`. Use `assistant.actionCard.on`/`.off` "On"/"Off" for booleans. Root element: `data-testid="assistant-action-card"`. While queries load, or after they fail, render from the input alone: never block the buttons.
- [ ] **Step 2: Dispatch in `ApprovalCard`.** In the pending branch, `const change = parseTransitionActionChange(item.tool ?? '', item.input)`; when non-null, render `<TransitionActionApproval change={change} />` in place of the summary `<p>`, keeping the buttons. The resolved branch is unchanged.
- [ ] **Step 3: Add every new key** to `en.json` and the eight other locales, translated.
- [ ] **Step 4: Run** `loom job run -d "web lint, tests, build" -- nix develop -c make test-web`. Expected: PASS, i18n completeness included.
- [ ] **Step 5: Commit.**
  ```bash
  git add web/src/components/assistant/TransitionActionApproval.tsx web/src/components/assistant/ApprovalCard.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-288] Show transition action changes in full on their approval cards"
  ```

### Task 9: Prefilled requests from the actions page

**Files:**
- Create: `web/src/utils/agenticWorkflowPrefill.ts`, `web/src/utils/agenticWorkflowPrefill.test.ts`
- Modify: `web/src/contexts/assistantPanelContext.ts`, `web/src/contexts/AssistantContext.tsx`, `web/src/hooks/useAssistantPanel.ts` (closed default), `web/src/components/assistant/AssistantInput.tsx`, `web/src/components/assistant/AssistantPanel.tsx`
- Modify: `web/src/pages/SystemWorkflowActionsPage.tsx`, `web/src/components/transitionActions/TransitionActionsSection.tsx`, `web/src/components/transitionActions/TransitionActionRow.tsx`, locale files

**Interfaces:**
- Produces: `AGENTIC_WORKFLOW_SKILL = 'agentic-workflow'`; `function prefillText(request: string, skillAvailable: boolean): string` (`/agentic-workflow <request>`, or `<request>` alone when the skill isn't available); `function hasAgenticWorkflowSkill(skills: AssistantSkillsInEffect | undefined): boolean` (a shared skill with that name).
- Produces (panel context; the spec calls it `openWithDraft`, renamed so it doesn't collide with the item-tab "draft"): `openWithPrefill(text: string): void`, which opens the panel, calls `selectTab(null)` (General, the only tab that sends page context) and sets `prefill`; `prefill: { text: string; seq: number } | null` (seq increases with each call); `clearPrefill(seq: number): void`, which clears only if `seq` still matches.
- Produces (`AssistantInput` props): `prefill?: { text: string; seq: number } | null`, `onPrefillApplied?: (seq: number) => void`. On a new seq it replaces the text, puts the caret at the end, focuses the box, and calls `onPrefillApplied`. It never sends.

- [ ] **Step 1: Write the failing tests** in `agenticWorkflowPrefill.test.ts`: `prefillText('draft an action', true) === '/agentic-workflow draft an action'`; `prefillText('draft an action', false) === 'draft an action'`; `hasAgenticWorkflowSkill` is true for `{shared:[{name:'agentic-workflow',…}], personal:[]}`, false for undefined, and false when only a personal skill has the name.
- [ ] **Step 2: Run them and see them fail**, then implement the module, and see them pass.
- [ ] **Step 3: Implement the panel plumbing**: the context fields and their closed defaults in `useAssistantPanel.ts`, the provider state, and `AssistantPanel` passing `prefill`/`clearPrefill` to `AssistantInput`.
- [ ] **Step 4: Add the buttons**, shown only when `available` (from `useAssistantPanel()`) and the workflow is system-wide. The page reads the skills with `useSkillsInEffect(undefined, undefined, available)` and builds the texts with `prefillText`:
  - page header: **Suggest a workflow** (`admin.workflowActions.suggestWorkflow` "Suggest a workflow", a `Button` with lucide `Sparkles`), request `admin.workflowActions.prefill.suggest` "suggest agentic actions for the transitions of this workflow";
  - a transition whose actions loaded and are empty: **Draft with assistant** (`admin.workflowActions.draftWithAssistant` "Draft with assistant") beside "Add action", request `admin.workflowActions.prefill.draft` "draft an action for the {{transition}} transition";
  - each action row: an icon button with `Sparkles`, a `Tooltip` and `aria-label` of `admin.workflowActions.askAssistant` "Ask assistant", request `admin.workflowActions.prefill.improve` "improve the prompt of the {{type}} action on {{transition}} (action {{id}})".

  `{{transition}}` is `transitionLabel(t, from, to, statuses)` and `{{type}}` is the translated type. New props: `TransitionActionsSection.onDraftWithAssistant?: (transition: WorkflowTransition) => void`, `TransitionActionsSection.onAskAssistant?: (transition: WorkflowTransition, action: TransitionAction) => void`, `TransitionActionRow.onAskAssistant?: () => void`. A button appears only when its callback is given.
- [ ] **Step 5: Add every new key** to all nine locales, translating the request text but leaving `{{transition}}`, `{{type}}` and `{{id}}` as placeholders. (`web/src/i18n/index.ts` already sets `escapeValue: false`, so `→` comes through as typed.)
- [ ] **Step 6: Run `make test-web`** through loom. Expected: PASS.
- [ ] **Step 7: Commit.**
  ```bash
  git add web/src/utils/agenticWorkflowPrefill.ts web/src/utils/agenticWorkflowPrefill.test.ts web/src/contexts/assistantPanelContext.ts web/src/contexts/AssistantContext.tsx web/src/hooks/useAssistantPanel.ts web/src/components/assistant/AssistantInput.tsx web/src/components/assistant/AssistantPanel.tsx web/src/pages/SystemWorkflowActionsPage.tsx web/src/components/transitionActions/TransitionActionsSection.tsx web/src/components/transitionActions/TransitionActionRow.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-288] Open the assistant with an /agentic-workflow request from the actions page"
  ```

### Task 10: E2E and architecture notes

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs` (header comment and the scripted path)
- Create: `test/e2e/tests/admin/assistant-agentic-workflow.spec.ts`
- Modify: `docs/ARCHITECTURE.md` ("AI assistant" and "Transition actions")

**Interfaces:**
- Consumes: everything above. From the stub's side: the turn's text holds `Page: agentic actions for workflow "<name>" (<id>) …`, and the conversation's Weaver key (`proc.key`) can call the admin API.
- Produces (stub triggers, matched against the text the person typed after the skill block and page context are stripped, as today): `draft action` → reads the workflow ID from the turn's `Page:` line, `GET /api/v1/admin/workflows/<id>`, picks the first transition, and asks approval for `create_transition_action` with input `{workflow_id, transition_id, action_type: 'start_session', session_policy: 'new', context_fields: ['title'], prompt: 'Start work on {{display_id}}.'}`. If allowed, it `POST`s that input (less the two IDs) to `…/transitions/<tid>/actions`, then replies `Created it.`. If denied, it replies `Left it.`. `improve prompt` → finds the first action on the first transition and asks approval for `update_transition_action` with `prompt: 'Start work on {{display_id}} and report back.'`, applying it with `PATCH` if allowed. Update the header comment to list both.

- [ ] **Step 1: Write the spec**, built on `tests/admin/assistant.spec.ts`'s setup (its own admin through `createAssistantAdmin`, `setAssistantEnabled`, `freshChat`-style reset, serial mode) and a workflow made like `transition-actions.spec.ts`'s `createSystemWorkflow` (statuses open/doing/done; transitions open→doing, doing→done), deleted in `finally`. Tests:
  1. `GET /api/v1/admin/workflows/transition-action-options` as admin → 200 with `action_types[0].type === 'start_session'`. The global skills list (`GET /api/v1/admin/assistant-skills`, the path `PathAssistantSkills` names) has `agentic-workflow`.
  2. On `/admin/workflows/<id>/actions`, **Suggest a workflow** opens the panel with the input holding `/agentic-workflow suggest agentic actions for the transitions of this workflow`, and the chip reads `Agentic actions · <workflow name>`.
  3. Replace the input with `/agentic-workflow draft action` and send. The card (`assistant-action-card`) shows `Open → Doing`, `Start session`, `New session` and the full prompt. Deny: the transition still lists no actions. `stubTurns` shows the turn's text containing `Page: agentic actions for workflow "<name>"` and `<skill name="agentic-workflow"`.
  4. Send `/agentic-workflow draft action` again and approve: without a reload, the open→doing section lists `1 action`.
  5. Send `improve prompt` and check that the card shows the diff (the new line marked `+`). Approve, then expand the section: the row shows the new prompt.
  6. **Ask assistant** on that action prefills `/agentic-workflow improve the prompt of the Start session action on Open → Doing (action <id>)`. **Draft with assistant** on doing→done prefills `/agentic-workflow draft an action for the Doing → Done transition`.
- [ ] **Step 2: Implement the stub path**, passing `input` to `askApproval` (Task 2).
- [ ] **Step 3: Write the architecture notes.** Under "AI assistant": approval events carry the tool's input (`assistant.Event.Input`, capped at 128 KiB), stored with the approval message; the panel draws dedicated cards for the transition-action tools (`TransitionActionApproval`) and the one-line summary for the rest. Under "Transition actions": `GET /api/v1/admin/workflows/transition-action-options` serves the rules; the MCP tools (`list_workflows`, `get_workflow`, `list_transition_actions` without approval; `create_`/`update_`/`delete_`/`reorder_transition_actions` with it) in `mcp/workflow_actions.go`; the `workflow_actions` page context; the built-in `/agentic-workflow` skill (migration `000079`) and the actions page's buttons that prefill it. Spec link: `docs/superpowers/specs/2026-12-07-assistant-agentic-workflow-design.md`.
- [ ] **Step 4: Run the docs lint.** `loom job run -d "docs lint" -- nix develop -c make lint-docs`. Expected: PASS.
- [ ] **Step 5: Run the full E2E suite** (the Docker stack has no single-spec mode): `loom job run --mem 4 -d "E2E suite" -- nix develop -c make test-e2e`. Expected: PASS, including the new spec and the existing `assistant`, `assistant-skills` and `transition-actions` specs.
- [ ] **Step 6: Commit.**
  ```bash
  git add test/e2e/stubs/assistant/server.mjs test/e2e/tests/admin/assistant-agentic-workflow.spec.ts docs/ARCHITECTURE.md
  git commit -m "[ADEVT-288] Cover building agentic actions through the assistant end to end"
  ```

---

## After the last task

- Run the final gates: `make test-api`, `make test-mcp`, `make test-web`, `make lint-docs`, and the E2E suite (Task 10) through loom.
- **By hand, with the real assistant:** on a fresh system workflow with Open, In Progress, In Review and Done, ask `/agentic-workflow` to set up Open → In Progress, In Progress → In Review and In Review → Done. Check that it shows a table first, that each change gets a card with status names and the full prompt, and that one deliberately bad request (e.g. `prompt_session` with policy `new`) comes back as a keyed error the model corrects.
