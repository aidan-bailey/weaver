# Transition Session Lifecycle Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `AgentSessionService.ApplyTransitionAction`, which applies one transition action's session policy (start, prompt or close the item's agent session) and returns a `SessionDispatch` for ADEVT-122. Also add a final prompt to the close machine's `wrapping_up` step.

**Architecture:**
- **The entry point** is a method on `AgentSessionService` in a new file. It reuses the service's private helpers (`itemFor`, `applyState`, `relayError`, `endGone`, `Start`).
- **A triggered start** goes through `Start`, which gains a transition prompt rendered as a `## Task` section and a flag that skips the move to in progress.
- **An `end_session` final prompt** is stored in a new `close_prompt` column. The `loom.close` worker sends it as its own turn before the wrap-up.

**Tech Stack:** Go 1.25 (`api/`), Postgres via `database/sql` + `lib/pq`, golang-migrate, zerolog. React i18n JSON (`web/src/i18n/`), with Vitest for the completeness suite.

**Spec:** `docs/superpowers/specs/2026-12-04-transition-session-lifecycle-design.md` (approved). Read it before any task. Its section 5 table and section 8 step rules are the requirements.

## Global Constraints

**Commits**
- Start every commit message with `[ADEVT-120]`.
- Never add a `Co-Authored-By` trailer. `.githooks/commit-msg` rejects it.
- Stage and commit by path only (`git add <paths>`, `git commit -- <paths>`). Never use `git add -A`, `git add .` or `git commit -a`.

**Running commands**
- Run every build, test and vet through loom's queue: `loom job run -d "<what>" -- <cmd>`.
- Go and Node come from `nix develop -c`, because mise is not installed on this machine. For example: `loom job run -d "service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "TestX"'`.

**Code rules**
- Build user-facing errors with `model.NewKeyedError(sentinel, key, englishMessage, params)`.
- Wrap every other returned error with `fmt.Errorf("...: %w", err)`.
- Log through `log.Ctx(ctx)`.
- Store times in UTC.

**Prompt rules**
- Every prompt is trimmed with `strings.TrimSpace`, then capped at `agentMaxTransitionPrompt = 48 << 10` **bytes** (49152). Over the cap gives `agent_transition_prompt_too_long` with params `{"max": "49152"}`.

**Dispatch outcomes and constants**
- The outcome strings are exactly `started`, `prompted`, `close_requested` and `noop`.
- Keep the existing timing constants: `agentWrapUpTimeout` = 10 min and `agentWrapUpMinWindow` = 2 min.
- A close with a final prompt has a budget of `2 × agentWrapUpTimeout`.

**Translations**
- Add every new `errors.<key>` to all nine locale files: ar, de, en, es, fr, ja, ko, pt, zh.
- Each value must be a real translation. The completeness suite fails a value equal to the English.
- Keep `{{max}}` exactly as it is.

**What must not change**
- No HTTP handler, route or UI change, apart from the `admin.workflowActions.policyHelp.new` copy.
- A close without a final prompt behaves exactly as today. Every existing test in `agent_session_wrapup_test.go` and `agent_session_close_test.go` passes unchanged, apart from the mechanical signature updates Task 1 names.
- Keep `api/internal/service` and `api/internal/repository` at 80%+ coverage.

**Work item rules**
- Never change ADEVT-120's status, assignee or other fields. Only comment on it.

## Review Focus

1. **A prompt that is only whitespace, or has whitespace around it.**
   - It is trimmed before the blank check and the cap.
   - Whitespace only, on a start or prompt action, gives `transition_action_prompt_required`.
   - Whitespace only, on `end_session`, gives a close with no final prompt (`ClosePrompt` nil, `FinalPrompt` false).
   - Tested in Task 5, `TestApplyTransitionAction_Validation` and `TestApplyTransitionAction_EndBlankPromptNoFinalPrompt`.
2. **An item whose latest session has ended** (the usual state once a session has been closed).
   - It counts as "no active session": `reuse_or_new` and `new` start a session, `reuse` gives `transition_action_no_session`, and `end` gives `noop` with `RowID == uuid.Nil`.
   - Tested in Task 5, as the `ended` state of `TestApplyTransitionAction_PolicyTable`.
3. **A prompt of multi-byte runes at the cap.**
   - The cap counts bytes, not runes. 16384 × `€` (3 bytes each, 49152 bytes) is accepted. 16385 is refused.
   - Tested in Task 3, `TestAgentStart_TransitionPromptCap`.
4. **A blank `since` after a loom restart, during the final prompt's turn.**
   - `wrapUpFinished` treats blank as "not finished", so the close waits.
   - Once a fresh `since` appears, the wrap-up goes out.
   - Tested in Task 4, `TestFinalPrompt_BlankSinceWaits`.
5. **A mover who is a viewer, or not a member of the project.**
   - `itemFor` refuses before any loom call or write, for all three action types.
   - A viewer gives `model.ErrForbidden`. A non-member gives `model.ErrNotFound`.
   - Tested in Task 5, `TestApplyTransitionAction_Validation`.

---

### Task 1: Close-prompt columns and repository writers

**Files:**
- Create (via `make migrate-new name=loom_session_close_prompt`): `api/internal/database/migrations/000075_loom_session_close_prompt.up.sql`, `.down.sql`
- Modify:
  - `api/internal/model/loom_session.go`: fields after `CloseSkipWrapUp`, around line 61.
  - `api/internal/repository/loom_session.go`: `loomSessionColumns` (lines 27-30), `scanLoomSession`, `RequestClose` (lines 164-187), and a new `SetClosePromptSent` after `SetWrapUpSent`.
  - `api/internal/service/agent_session.go`: the `AgentSessionRepository` interface (lines 42-68).
  - `api/internal/service/agent_session_close.go`: `Close`, line 69.
- Test:
  - `api/internal/repository/loom_session_test.go`
  - `api/internal/service/agent_session_test.go` (the fake)
  - `api/internal/service/agent_session_close_test.go`
  - `api/internal/handler/agent_session_test.go`: the handler package's own fake, `ashSessions` (line 104), implements the same interface and must follow the signature change.

**Interfaces:**
- Produces:
  - `model.LoomSession` fields:
    - `ClosePrompt *string`: the final prompt the close sends, NULL when none.
    - `ClosePromptSentAt *time.Time`
    - `ClosePromptSince *string`
  - `AgentSessionRepository` methods:
    - `RequestClose(ctx context.Context, id, by uuid.UUID, at time.Time, prompt *string) error`, which replaces the four-argument form.
    - `SetClosePromptSent(ctx context.Context, id uuid.UUID, sentAt time.Time, since string, at time.Time) error`
  - Fake `asFakeSessions` fields:
    - `requestClosePrompts []*string`: the prompt argument of each `RequestClose` call, in order.
    - `closePromptSentCalls int`
    - `setClosePromptSentErr error`

- [ ] **Step 1: Write the failing repository tests** in `loom_session_test.go`:
  - In `TestLoomSessionColumns_IncludeClose`, add `"close_prompt"`, `"close_prompt_sent_at"` and `"close_prompt_since"` to the `want` list.
  - In `TestCloseWriters_GuardEndedAndRequested`, add `"SetClosePromptSent"` to the function list.
  - Add this new test, using the same body-extraction idiom as `TestRequestClose_ResetsSkipWrapUpKeepsSent`:

```go
// RequestClose stores the close's final prompt. A new prompt clears what an earlier
// close sent, so it is always sent; no prompt (a person's Close) keeps it for 122.
func TestRequestClose_WritesClosePrompt(t *testing.T) {
	body := funcBody(t, "RequestClose") // extract as the neighbouring tests do; a local helper is fine
	for _, want := range []string{
		"close_prompt = $5",
		"close_prompt_sent_at = CASE WHEN $6 THEN NULL ELSE close_prompt_sent_at END",
		"close_prompt_since = CASE WHEN $6 THEN NULL ELSE close_prompt_since END",
		"prompt != nil",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("RequestClose lacks %q", want)
		}
	}
}

func TestSetClosePromptSent_Query(t *testing.T) {
	body := funcBody(t, "SetClosePromptSent")
	if want := "close_prompt_sent_at = $2, close_prompt_since = NULLIF($3, '')"; !strings.Contains(body, want) {
		t.Errorf("SetClosePromptSent lacks %q", want)
	}
}
```

  - `TestRequestClose_ResetsSkipWrapUpKeepsSent` stays unchanged. It must still pass, because `close_wrap_up_*` is never written.

- [ ] **Step 2: Write the failing service test** in `agent_session_close_test.go`:

```go
// A person's Close never carries a final prompt.
func TestAgentClose_PassesNoClosePrompt(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	if _, err := e.svc.Close(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23); err != nil {
		t.Fatal(err)
	}
	if len(e.sessions.requestClosePrompts) != 1 || e.sessions.requestClosePrompts[0] != nil {
		t.Errorf("RequestClose prompts %v, want [nil]", e.sessions.requestClosePrompts)
	}
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `loom job run -d "ADEVT-120 task 1 red" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ -run "TestLoomSessionColumns|TestCloseWriters|TestRequestClose|TestSetClosePromptSent|TestAgentClose_PassesNoClosePrompt"'`
Expected: FAIL. The repository tests lack the new strings, and the service package does not compile (`requestClosePrompts` is undefined).

- [ ] **Step 4: Write the migration.** Run `make migrate-new name=loom_session_close_prompt`. If it doesn't give 000075, keep the number it gives.
  - **Up:**

```sql
ALTER TABLE loom_sessions
    ADD COLUMN close_prompt          TEXT,
    ADD COLUMN close_prompt_sent_at  TIMESTAMPTZ,
    ADD COLUMN close_prompt_since    TEXT;
```

  - **Down:** `ALTER TABLE loom_sessions DROP COLUMN IF EXISTS close_prompt, DROP COLUMN IF EXISTS close_prompt_sent_at, DROP COLUMN IF EXISTS close_prompt_since;`

- [ ] **Step 5: Add the model fields and read them in the repository.**
  - Add the three fields to `model.LoomSession`, with a comment like the `CloseWrapUp*` one: the final prompt of a transition's `end_session`, when it was sent, and loom's `since` just before.
  - In `loomSessionColumns`, append `close_prompt, close_prompt_sent_at, close_prompt_since` right after `close_skip_wrap_up`.
  - In `scanLoomSession`, scan into `sql.NullString` / `sql.NullTime` in the same position.

- [ ] **Step 6: Rewrite `RequestClose`.** Update its doc comment for the prompt and use this exact SQL. `$6` is a separate boolean so Postgres never infers two types for one parameter:

```go
`UPDATE loom_sessions
 SET close_requested_at = $2, close_requested_by = $3, close_step = $4, close_error = NULL,
     close_skip_jobs = false, close_skip_wrap_up = false,
     close_prompt = $5,
     close_prompt_sent_at = CASE WHEN $6 THEN NULL ELSE close_prompt_sent_at END,
     close_prompt_since = CASE WHEN $6 THEN NULL ELSE close_prompt_since END,
     updated_at = now()
 WHERE id = $1 AND ended_at IS NULL`,
id, at.UTC(), by, model.LoomCloseStepWrappingUp, prompt, prompt != nil
```

- [ ] **Step 7: Add `SetClosePromptSent`.** Mirror `SetWrapUpSent`: the same repository helper call, with the message `"recording loom session final prompt sent"` and this SQL:

```sql
UPDATE loom_sessions SET close_prompt_sent_at = $2, close_prompt_since = NULLIF($3, ''), updated_at = $4
WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL
```

- [ ] **Step 8: Update the service side.**
  - Add both methods to `AgentSessionRepository`.
  - In `Close`, pass `nil` as the prompt and clear `row.ClosePrompt` on the in-memory row.
  - In the fake `asFakeSessions`:
    - `RequestClose` appends `prompt` to `requestClosePrompts` first, then behaves as today.
    - It also sets `r.ClosePrompt = prompt`, and when `prompt != nil` it sets `r.ClosePromptSentAt, r.ClosePromptSince = nil, nil`.
    - `SetClosePromptSent` increments `closePromptSentCalls`, returns `setClosePromptSentErr` when set, and otherwise sets the two fields, using `asNilIfEmpty(since)`.
  - In the handler fake `ashSessions`:
    - Add the `prompt *string` parameter to `RequestClose`. Its body otherwise stays as it is.
    - Add a `SetClosePromptSent` that returns nil.

- [ ] **Step 9: Run the tests to verify they pass**

Run: `loom job run -d "ADEVT-120 task 1 green" -- nix develop -c sh -c 'cd api && go vet ./... && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -race'`
Expected: PASS. All existing close and wrap-up tests still pass.

- [ ] **Step 10: Commit**

```bash
git add api/internal/database/migrations/000075_loom_session_close_prompt.up.sql api/internal/database/migrations/000075_loom_session_close_prompt.down.sql \
  api/internal/model/loom_session.go api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go \
  api/internal/service/agent_session.go api/internal/service/agent_session_close.go \
  api/internal/service/agent_session_test.go api/internal/service/agent_session_close_test.go \
  api/internal/handler/agent_session_test.go
git commit -m "[ADEVT-120] Store a final prompt on the close request" -- <same paths>
```

---

### Task 2: Error copy and the `new` policy's help text

**Files:**
- Modify: `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`
- Modify: `api/internal/model/transition_action.go`, line 19 (the `SessionPolicyNew` comment)
- Test: `web/src/i18n/i18n.test.ts`, which is unchanged and enforces completeness

**Interfaces:**
- Produces: the translation keys that Tasks 3 and 5 return:
  - `errors.agent_session_starting`
  - `errors.agent_session_paused`
  - `errors.agent_transition_prompt_too_long`
  - `errors.transition_action_no_session`
  - `errors.transition_action_session_active`

- [ ] **Step 1: Add the keys to `en.json`**, next to `errors.agent_session_closing` (around line 88), with this exact English:

```json
"errors.agent_session_starting": "This agent session is still starting. Try again in a moment.",
"errors.agent_session_paused": "This agent session is paused in loom. Resume it first.",
"errors.agent_transition_prompt_too_long": "The transition prompt is too long (at most {{max}} bytes).",
"errors.transition_action_no_session": "This item has no active agent session to prompt.",
"errors.transition_action_session_active": "This item already has an active agent session. Close it before starting a new one.",
```

  Change `admin.workflowActions.policyHelp.new` (line 1417) to: `"Starts a fresh session. The action fails if the item already has one; close it first."`

- [ ] **Step 2: Add the same five keys** to the eight other locale files, at the same position, translated. Re-translate `admin.workflowActions.policyHelp.new` in each one.
  - Keep `{{max}}` untouched.
  - Keep "loom" as the product name.
  - Follow each file's existing wording for "agent session".

- [ ] **Step 3: Update the model comment.** Change the `SessionPolicyNew` comment to `// SessionPolicyNew starts a new session, and fails if the item already has an active one.`

  Then run `grep -rn "Ends the item's active session\|ends any active session" web/src api/internal`. Expected: no output.

- [ ] **Step 4: Run the completeness suite**

Run: `loom job run -d "ADEVT-120 i18n" -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS, with no missing, extra or untranslated keys and no placeholder mismatches.

- [ ] **Step 5: Commit**

```bash
git add web/src/i18n/*.json api/internal/model/transition_action.go
git commit -m "[ADEVT-120] Error copy for transition sessions; 'new' refuses an active session" -- web/src/i18n/ api/internal/model/transition_action.go
```

---

### Task 3: Triggered start: the task section, no progress move, and detached cleanup

**Files:**
- Modify:
  - `api/internal/service/agent_session.go`: constants (lines 22-33), errors section, `StartAgentInput` (line 391), `Start` (lines 403-516), `discard`
  - `api/internal/service/agent_prompt.go`: `agentPromptData`, line 30
  - `api/internal/service/agent_prompt.tmpl`: after the "How to work" list, before `{{- if .Instructions}}`
- Test:
  - `api/internal/service/agent_prompt_test.go`
  - `api/internal/service/agent_session_test.go` (fakes and new tests)

**Interfaces:**
- Produces:
  - `const agentMaxTransitionPrompt = 48 << 10` (bytes)
  - `const agentCleanupTimeout = 5 * time.Second`
  - `func errAgentTransitionPromptTooLong() error`: `ErrValidation`, key `agent_transition_prompt_too_long`, message `"the transition prompt is too long"`, params `{"max": fmt.Sprint(agentMaxTransitionPrompt)}`
  - `StartAgentInput{SourceRepositoryID *uuid.UUID; Instructions string; TransitionPrompt string; SkipStartProgress bool}`
  - `agentPromptData.TransitionPrompt string`
  - Fake fields:
    - `asFakeLoom.onCreate func()`: called inside `Create` before it returns
    - `asFakeLoom.killCtxErrs []error`: `ctx.Err()` at each `Kill`
    - `asFakeSessions.deleteCtxErrs []error`: `ctx.Err()` at each `Delete`
    - `asFakeKeys.revokeCtxErrs []error`: `ctx.Err()` at each `DeleteByID`

- [ ] **Step 1: Write the failing prompt-rendering tests** in `agent_prompt_test.go`. Build the data the way `TestRenderAgentPrompt_Golden` does.
  - **`TestRenderAgentPrompt_TaskSection`**
    - With `TransitionPrompt: "Review the open PR."` and `Instructions: "Be brief."`:
      - The output contains `"\n## Task\n\nReview the open PR.\n"`.
      - `strings.Index(out, "## How to work") < strings.Index(out, "## Task")`.
      - `strings.Index(out, "## Task") < strings.Index(out, "## Extra instructions")`.
    - With `TransitionPrompt: ""`: the output does not contain `"## Task"`. The golden test still passes unchanged.
  - **`TestRenderAgentPrompt_CutsDescriptionKeepsTask`**
    - Inputs: `Description: strings.Repeat("d", 40<<10)` and `TransitionPrompt: strings.Repeat("t", agentMaxTransitionPrompt)`.
    - Expect `len(out) <= loomMaxPromptBytes`.
    - The output contains the whole task string.
    - The output contains `"was cut"`.

- [ ] **Step 2: Write the failing Start tests** in `agent_session_test.go`:
  - **`TestAgentStart_TransitionPrompt`**
    - Call `e.svc.Start(ctx, e.starter(member), "PROJ", 23, StartAgentInput{TransitionPrompt: "  Review the open PR.  ", SkipStartProgress: true})`.
    - It succeeds.
    - `e.loom.created[0].Prompt` contains `"## Task\n\nReview the open PR."`, `"## How to work"` and `"PROJ-23"`.
    - `len(e.progress.calls) == 0`.
    - The returned row has `LoomSessionID` set.
  - **`TestAgentStart_TransitionPromptCap`**
    - `strings.Repeat("€", 16384)` is accepted.
    - `"  " + strings.Repeat("€", 16384) + "\n"` is accepted, because the prompt is trimmed first.
    - `strings.Repeat("€", 16385)` is refused:
      - `asKey(err) == "agent_transition_prompt_too_long"`, `errors.Is(err, model.ErrValidation)` and params `max == "49152"`.
      - The refused case leaves `len(e.sessions.rows) == 0`, `len(e.keys.minted) == 0` and `len(e.loom.created) == 0`.
    - Use a fresh env per case.
  - **`TestAgentStart_CutShortCleansUpDetached`**
    - Set up:
      - `ctx, cancel := context.WithCancel(context.Background())`
      - `e.loom.onCreate = cancel`
      - `e.sessions.setLoomErr = context.Canceled`
    - `Start` returns an error.
    - `e.loom.killed == []int64{7001}` and `e.loom.killCtxErrs == []error{nil}`.
    - `len(e.sessions.rows) == 0` and `e.sessions.deleteCtxErrs == []error{nil}`.
    - `len(e.keys.revoked) == 1` and `e.keys.revokeCtxErrs == []error{nil}`.
  - **`TestAgentStart_LoomCreateFailsAfterCancelDiscardsDetached`**
    - Set `e.loom.onCreate = cancel` and `e.loom.createErr = loom.ErrUnreachable`.
    - The row is deleted, and the key revoked, with nil ctx errors.

- [ ] **Step 3: Run the tests to verify they fail**

Run: `loom job run -d "ADEVT-120 task 3 red" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestRenderAgentPrompt|TestAgentStart_TransitionPrompt|TestAgentStart_CutShort|TestAgentStart_LoomCreateFailsAfterCancel"'`
Expected: FAIL. It does not compile: the unknown fields `TransitionPrompt`, `onCreate` and so on.

- [ ] **Step 4: Implement the fields, the cap and the progress flag.**
  - Add the fields and constants listed under Interfaces.
  - In `Start`, right after the `Instructions` cap:
    - Trim `in.TransitionPrompt`.
    - Refuse when `len(...) > agentMaxTransitionPrompt`.
    - Set `data.TransitionPrompt`.
  - Guard the `StartProgress` call with `!in.SkipStartProgress`.
  - Extend `Start`'s doc comment to cover both fields.

- [ ] **Step 5: Add the `## Task` section to the template.** Mirror the `Instructions` block exactly:

```
{{- if .TransitionPrompt}}

## Task

{{.TransitionPrompt}}
{{- end}}
```

- [ ] **Step 6: Run `Start`'s cleanup on a detached context.** Add `func (s *AgentSessionService) undoStart(ctx context.Context, row *model.LoomSession, keyID *uuid.UUID, loomID *int64)`.
  - Its context is `context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)`. That keeps the logger and drops the cancellation.
  - It kills `*loomID` when it is set, logging a failure as `Start` does today.
  - Then it calls `discard`.
  - Every `s.discard(ctx, ...)` call in `Start`, and the orphan `s.loom.Kill`, go through it.
  - Update the fakes to record `ctx.Err()` and to call `onCreate`.

- [ ] **Step 7: Run the tests to verify they pass**

Run: `loom job run -d "ADEVT-120 task 3 green" -- nix develop -c sh -c 'cd api && go vet ./internal/service/ && go test ./internal/service/ -race'`
Expected: PASS, including every existing `TestAgentStart_*` and the golden test.

- [ ] **Step 8: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_prompt.go api/internal/service/agent_prompt.tmpl \
  api/internal/service/agent_prompt_test.go api/internal/service/agent_session_test.go
git commit -m "[ADEVT-120] Start with a transition prompt; undo a cut-short start" -- <same paths>
```

---

### Task 4: The final prompt in `wrapping_up`

**Files:**
- Modify: `api/internal/service/agent_session_wrapup.go`, `closeWrappingUp` (lines 47-85)
- Create: `api/internal/service/agent_session_final_prompt_test.go`
- Modify: `docs/ARCHITECTURE.md`, the "Loom agent sessions" section (the `wrapping_up` paragraph around lines 222-230)

**Interfaces:**
- Consumes (from Task 1):
  - `row.ClosePrompt`, `row.ClosePromptSentAt`, `row.ClosePromptSince`
  - `s.sessions.SetClosePromptSent(ctx, id, sentAt, since, at)`
  - The fake's `closePromptSentCalls`, `setClosePromptSentErr` and `requestClosePrompts`
  - The fake `RequestClose` prompt semantics
- Produces: no exported names. Private helper names are free. The plan's suggestions:
  - `wrapUpBudget(row) time.Duration`
  - `wrapUpSentThisClose(row) bool`
  - `sendFinalPrompt`

- [ ] **Step 1: Write the failing tests** in the new file. Add the helper `func (e *asEnv) finalPromptRow(t *testing.T, status, since, prompt string) *model.LoomSession`. It returns `e.wrapUpRow(t, status, since)` with `row.ClosePrompt = &prompt`. Stop each close after `pausing` with `e.store.putErr = func(string) error { return errors.New("down") }` where a test only needs to see the move, as `TestAgentWrapUp_PromptingBeforeSendMovesOn` does. The prompt is `"Summarise the review."` and `T0 := e.now` is the request time.
  - **`TestFinalPrompt_SentAtReadyThenWrapUpAfterItsTurn`**
    - First run, at `Ready` with `since` = `wrapUpSince`:
      - `sentTexts == ["Summarise the review."]`.
      - `row.ClosePromptSentAt.Equal(T0)`, and `ClosePromptSince` is `wrapUpSince`.
      - `e.sessions.wrapUpSentCalls == 0`, the step is `wrapping_up`, and `!e.movedOn()`.
    - Second run at `T0+10s`, with loom `Ready` and `since` `"2026-11-30T12:00:05Z"`:
      - Two texts are sent. The second contains `"Minors"`.
      - `CloseWrapUpSince == "2026-11-30T12:00:05Z"`, and there is no move.
    - Third run at `T0+20s`, with `Ready` and `since` `"2026-11-30T12:00:15Z"`, then `Paused`, with an archive set as in `TestAgentWrapUp_HappyPath`:
      - The row ends `closed`, and still only 2 texts were sent.
  - **`TestFinalPrompt_BusyWaits`**: for `Running` and `Loading`, nothing is sent and there is no move. Then at `Ready`, one text is sent.
  - **`TestFinalPrompt_DroppedBeforeSend`**: for `Prompting`, `Paused`, `Recoverable` and `"Weird"`:
    - `e.movedOn()`, `len(e.loom.sent) == 0`, `ClosePromptSentAt == nil`.
  - **`TestFinalPrompt_FirstWindow`**:
    - At `T0 + agentWrapUpTimeout - agentWrapUpMinWindow`, at `Ready`: moved on with nothing sent.
    - At one second before that: sent.
  - **`TestFinalPrompt_WaitsForItsTurn`**: after the send, each of these runs waits, with no wrap-up and no move:
    - `Running`
    - `Ready` with `since` equal to the stored `ClosePromptSince`
    - `Ready` with `since` `"2026-11-30T11:59:00Z"` (before the send)

    After those, `Paused` moves on, still with 1 text sent.
  - **`TestFinalPrompt_DoubledBudget`**:
    - **Slow final turn:** sent at `T0+7m`; the turn ends at `T0+15m` (`Ready` with `since` `"2026-11-30T12:15:00Z"`). The wrap-up is sent, giving 2 texts.
    - **Finished too late:** sent at `T0+7m`; the turn ends at `T0+18m` (`2×10m − 2m`; `Ready` with `since` `"2026-11-30T12:18:00Z"`). Moved on with 1 text sent.
    - **Turn still running:** sent at `T0+7m`; still `Running` at `T0+20m`. Moved on ("timed out").
  - **`TestFinalPrompt_RejectedWaits`**:
    - First run, with `e.loom.sendErr = rejected(409)`: no move, `ClosePromptSentAt == nil`, `closePromptSentCalls == 0`.
    - With `sendErr = nil`: the next run sends it.
  - **`TestFinalPrompt_RecordFailureStays`**:
    - First run, with `setClosePromptSentErr` set: 1 send, the step stays, no wrap-up.
    - The next run at `Ready` sends it again, giving 2 sends (the accepted duplicate).
  - **`TestFinalPrompt_SkipWrapUpSkipsIt`**: with `row.CloseSkipWrapUp = true`, moved on with nothing sent.
  - **`TestFinalPrompt_SentWithoutWrapUpConfig`**:
    - Build the row, then `d := e.deps(e.loom); d.Milestones = nil; e.svc = NewAgentSessionService(d)`.
    - The final prompt is sent.
    - After its turn ends, the close moves on with 1 text sent.
  - **`TestFinalPrompt_PersonRetryNeverSendsStoredPrompt`**: two subtests, with the stored prompt unsent and with it sent (`ClosePromptSentAt` set).
    - Set the row to the failed state (`CloseRequestedAt = nil`, step `failed`), then call `e.svc.Close` as a member.
    - `row.ClosePrompt == nil`.
    - At `Ready`, the only text sent contains `"Minors"`, not the stored prompt.
    - In the sent subtest, `ClosePromptSentAt` is still set.
  - **`TestFinalPrompt_NewPromptOnOldSendIsSent`**:
    - A failed row has `ClosePromptSentAt` and `ClosePromptSince` from an earlier close.
    - Call `e.sessions.RequestClose(ctx, row.ID, by, e.now, &p)` directly.
    - Its sent fields are cleared. At `Ready`, `p` is sent.
  - **`TestFinalPrompt_AfterEarlierWrapUpNoSecond`**:
    - Set `row.CloseWrapUpSentAt` to `T0 − 1h`, and set `ClosePrompt`.
    - The final prompt is sent.
    - When its turn ends, the close moves on with exactly 1 text sent and `wrapUpSentCalls == 0`.
  - **`TestFinalPrompt_BlankSinceWaits`**:
    - It is sent at `Ready` with `since` `""`, and `ClosePromptSince` is nil.
    - The next run, `Ready` with `since` `""`, waits.
    - Then `Ready` with `since` `"2026-11-30T12:00:05Z"` sends the wrap-up.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `loom job run -d "ADEVT-120 task 4 red" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestFinalPrompt"'`
Expected: FAIL. No final prompt is sent; the wrap-up goes out first.

- [ ] **Step 3: Implement the phase in `closeWrappingUp`.**
  - **Budget:**
    - `wrapUpBudget(row)` is `2*agentWrapUpTimeout` when `row.ClosePrompt != nil`, else `agentWrapUpTimeout`.
    - Both the timeout case and the "too late to wrap up" test use it. The latter becomes `budget - agentWrapUpMinWindow`.
  - **Where the phase goes:** right after the skip and timeout cases, and before the "sent by an earlier close" case:

```go
if row.ClosePrompt != nil && !wrapUpSentThisClose(row) { // wrap-up sent at or after close_requested_at
	switch sent := row.ClosePromptSentAt; {
	case sent == nil:
		switch r.st.Status {
		case loomStatusReady:
			if !now.Before(row.CloseRequestedAt.Add(agentWrapUpTimeout - agentWrapUpMinWindow)) {
				return s.wrapUpDone(ctx, row, "too late for the final prompt")
			}
			return s.sendFinalPrompt(ctx, r, now)
		case loomStatusRunning, loomStatusLoading:
			return s.closeWait(ctx, row)
		case loomStatusPrompting:
			return s.wrapUpDone(ctx, row, "waiting on a person")
		default:
			return s.wrapUpDone(ctx, row, "no agent for the final prompt")
		}
	case wrapUpFinished(r.st, *sent, row.ClosePromptSince):
		// fall through to the wrap-up phase in this run
	case atRest(r.st.Status):
		return s.wrapUpDone(ctx, row, "paused in loom")
	default:
		return s.closeWait(ctx, row)
	}
}
```

  - **`sendFinalPrompt`** mirrors the send half of `sendWrapUp`, with no milestone, work item or project lookups:
    - The body is `{"text": *row.ClosePrompt}` and `sentAt := now`.
    - A `*loom.RejectedError` means `closeWait`. Any other error goes to `closeLoomFailure`.
    - Then it calls `SetClosePromptSent(ctx, row.ID, sentAt, r.st.Since, s.now().UTC())`. On failure it logs and returns `false`.
    - Then it mirrors the two fields on `row` and returns `closeWait`.
  - **Doc comment:** update `closeWrappingUp`'s comment for the final-prompt phase and the doubled budget.

- [ ] **Step 4: Update the docs.** In `docs/ARCHITECTURE.md`'s `wrapping_up` paragraph, add two or three sentences:
  - A close requested with a final prompt (`close_prompt`) first sends it once loom is `Ready`, waits for that turn, then sends the wrap-up.
  - `close_prompt_sent_at` and `close_prompt_since` record the send, for ADEVT-122.
  - Such a close's step budget is doubled.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `loom job run -d "ADEVT-120 task 4 green" -- nix develop -c sh -c 'cd api && go vet ./internal/service/ && go test ./internal/service/ -race'`
Expected: PASS. Every `TestAgentWrapUp_*` and `TestAgentClose_*` passes unchanged.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/agent_session_wrapup.go api/internal/service/agent_session_final_prompt_test.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-120] Send a close's final prompt as its own turn before the wrap-up" -- <same paths>
```

---

### Task 5: `ApplyTransitionAction` and `SessionDispatch`

**Files:**
- Create: `api/internal/service/agent_session_transition.go`
- Create: `api/internal/service/agent_session_transition_test.go`
- Modify:
  - `api/internal/service/agent_session_test.go`: the `asFakeSessions.beforeCreate func()` hook, called first in `Create` (before the `createErr` check and the active-row scan) and cleared after it runs
  - `api/internal/service/transition_action.go`, lines 294-302: build its two keyed errors through the new helpers below
  - `docs/ARCHITECTURE.md`: a bullet in "Loom agent sessions"

**Interfaces:**
- Consumes:
  - From Task 1: `RequestClose(ctx, id, by, at, prompt *string)`.
  - From Task 3:
    - `StartAgentInput{TransitionPrompt, SkipStartProgress}`
    - `agentMaxTransitionPrompt`
    - `errAgentTransitionPromptTooLong()`
  - Existing:
    - `allowedSessionPolicies`
    - `itemFor`, `applyState`, `relayError`, `endGone`
    - `loomError`, `atRest`
    - `errAgentSessionClosing`, `errAgentSessionGone`
    - `model.ErrorKey`
- Produces (the contract for ADEVT-119 and ADEVT-122):

```go
const (
	DispatchStarted        = "started"
	DispatchPrompted       = "prompted"
	DispatchCloseRequested = "close_requested"
	DispatchNoop           = "noop"
)

type SessionDispatch struct {
	RowID        uuid.UUID  // the loom_sessions row; uuid.Nil for a noop on an item with no active session
	Outcome      string     // one of the Dispatch* constants
	SentAt       *time.Time // started: just before Start; prompted: just before the send; else nil
	SinceBefore  string     // prompted: loom's `since` read just before the send; else ""
	StatusBefore string     // prompted: loom's status read just before the send; else ""
	FinalPrompt  bool       // close_requested: the close carries a final prompt the worker will send
}

func (s *AgentSessionService) ApplyTransitionAction(ctx context.Context, info *model.AuthInfo,
	projectKey string, itemNumber int, action model.TransitionAction, prompt string) (*SessionDispatch, error)
```

  New error constructors, in the new file:

| Function | Sentinel | Key | Params |
|---|---|---|---|
| `errAgentSessionStarting()` | `ErrConflict` | `agent_session_starting` | none |
| `errAgentSessionPaused()` | `ErrConflict` | `agent_session_paused` | none |
| `errTransitionNoSession()` | `ErrConflict` | `transition_action_no_session` | none |
| `errTransitionSessionActive()` | `ErrConflict` | `transition_action_session_active` | none |
| `errTransitionPolicyMismatch(actionType, policy string)` | `ErrValidation` | `transition_action_policy_mismatch` | `{type, policy}`, the same message as today's |
| `errTransitionPromptRequired(actionType string)` | `ErrValidation` | `transition_action_prompt_required` | `{type}`, the same message as today's |

- [ ] **Step 1: Write the failing policy-table test** in the new test file.
  - **Helpers:**
    - `e.apply(t, actionType, policy, prompt)` calls `ApplyTransitionAction` with `mover := e.starter(model.ProjectRoleMember)`, `"PROJ"`, `23` and `model.TransitionAction{ActionType: actionType, SessionPolicy: policy}`. It returns the dispatch, the error and the mover.
    - `e.seed(t, state) *model.LoomSession` puts the item in `state`. After seeding, reset `e.progress.calls`, and snapshot `len(e.loom.created)`, `e.loom.sessionCalls` and `len(e.loom.sent)` for the delta checks. The states:

| State | Setup |
|---|---|
| `none` | nothing |
| `ended` | `e.start(t)`, then set `EndedAt` |
| `Ready` / `Running` / `Prompting` / `Loading` / `Paused` / `Recoverable` | `e.start(t)` + `e.setLoom(state, wrapUpSince)` |
| `closing` | `e.closingRow(t, model.LoomCloseStepWrappingUp)` |
| `no-loom-id` | insert an active row with `LoomSessionID: nil` directly into `e.sessions.rows` |

  - **Prompts:** a start or prompt action uses `"Review the open PR."`. An `end_session` uses `"Summarise what you did."`.
  - **The cells,** as `{state, wantOutcome, wantKey, creates, reads, sends}` per action and policy:

```go
// start_session + reuse_or_new, and prompt_session + reuse_or_new: the same row of the table
{"none", started, "", 1, 0, 0}, {"ended", started, "", 1, 0, 0},
{"Ready", prompted, "", 0, 1, 1}, {"Running", prompted, "", 0, 1, 1}, {"Prompting", prompted, "", 0, 1, 1},
{"closing", "", "agent_session_closing", 0, 0, 0}, {"no-loom-id", "", "agent_session_starting", 0, 0, 0},
{"Loading", "", "agent_session_starting", 0, 1, 0},
{"Paused", "", "agent_session_paused", 0, 1, 0}, {"Recoverable", "", "agent_session_paused", 0, 1, 0},
// start_session + new
{"none", started, "", 1, 0, 0}, {"ended", started, "", 1, 0, 0}, {"closing", "", "agent_session_closing", 0, 0, 0},
// and Ready, Running, Prompting, no-loom-id, Loading, Paused, Recoverable → "", "transition_action_session_active", 0, 0, 0
// prompt_session + reuse
{"none", "", "transition_action_no_session", 0, 0, 0}, {"ended", "", "transition_action_no_session", 0, 0, 0},
// then Ready..Recoverable, closing and no-loom-id exactly as reuse_or_new
// end_session + end
{"none", noop, "", 0, 0, 0}, {"ended", noop, "", 0, 0, 0}, {"closing", noop, "", 0, 0, 0},
{"no-loom-id", "", "agent_session_starting", 0, 0, 0},
// and Ready, Running, Prompting, Loading, Paused, Recoverable → close_requested, "", 0, 0, 0
```

  - **Per-outcome assertions:**
    - **`started`:**
      - `RowID` is the new row's ID, which is not the seeded one.
      - `SentAt` equals `e.now`.
      - The last created prompt contains `"## Task\n\nReview the open PR."`.
      - `len(e.progress.calls) == 0`.
    - **`prompted`:**
      - `RowID` is the seeded row's.
      - `SentAt` equals `e.now`.
      - `SinceBefore == wrapUpSince` and `StatusBefore == state`.
      - The last sent body is `{"text":"Review the open PR."}`.
      - The row's `Status == state`, stored by `applyState`.
    - **`close_requested`:**
      - `RowID` is the seeded row's.
      - The row's `CloseRequestedAt` equals `e.now`, `CloseRequestedBy` is the mover, and `ClosePrompt` is `"Summarise what you did."`.
      - `FinalPrompt` is true.
    - **`noop`:**
      - `RowID == uuid.Nil` for `none` and `ended`, and is the seeded row's for `closing`.
      - `requestCloseCalls` is unchanged.
    - **Errors:**
      - The `asKey` matches, and the sentinel is checked with `errors.Is` (`ErrConflict` for every key in this table).
      - The row count is unchanged, and the seeded row is not ended.

- [ ] **Step 2: Write the failing recovery and validation tests**, in the same file:
  - **`TestApplyTransitionAction_StartRaceThenPrompt`**:
    - Setup: state `none`, `reuse_or_new`, with `e.sessions.beforeCreate` inserting, once, a winner row with `LoomSessionID` 7001, plus `e.setLoom("Ready", wrapUpSince)`.
    - Expect `prompted` with `RowID` equal to the winner's ID, 1 create attempt and 1 send.
    - **Subtest:** a winner with no loom ID gives `agent_session_starting`.
    - **Subtest:** the winner deleted before the re-read (the hook sets `createErr = model.ErrConflict` for that one call and inserts nothing) gives `agent_session_starting`.
  - **`TestApplyTransitionAction_NewLostRace`**: `start_session`+`new` with the same winner hook gives `transition_action_session_active`.
  - **`TestApplyTransitionAction_RaceThenGoneNoSecondStart`**:
    - The winner has loom ID 7001, and `e.loom.sessionErr[7001] = loom.ErrNotFound`.
    - Expect `agent_session_gone`, with exactly 1 create attempt.
  - **`TestApplyTransitionAction_GoneStartsOnce`**: two subtests for `reuse_or_new` on a `Ready` row. One has `sessionErr[7001] = loom.ErrNotFound`, the other `e.loom.sendErr = loom.ErrNotFound`.
    - Expect `started`.
    - The old row is ended.
    - 1 create, and the new `RowID` differs from the old row's.
  - **`TestApplyTransitionAction_GoneThenRaceNoSecondFallback`**:
    - Setup: `Session` returns 404, and `beforeCreate` seeds a winner.
    - Expect `agent_session_active` (`Start`'s error, unchanged), 1 create attempt and no send.
  - **`TestApplyTransitionAction_ReuseGone`**:
    - `prompt_session`+`reuse` on a `Ready` row, with `Session` 404, gives `agent_session_gone`.
    - The same with `Send` 404 gives `agent_session_gone`.
    - There are no creates.
  - **`TestApplyTransitionAction_LoomErrors`**: on a `Ready` row with `reuse`:
    - `sendErr = rejected(409)` gives `loom_rejected` with `errors.Is(err, model.ErrConflict)`, and the row is not ended.
    - `sessionErr[7001] = loom.ErrUnreachable` gives `loom_unreachable`.
  - **`TestApplyTransitionAction_TwoQuickStartsOneSession`**:
    - The first `start_session`+`reuse_or_new` gives `started`.
    - Then `e.setLoom("Loading", "")`, and the second gives `agent_session_starting`.
    - Exactly one row has `EndedAt == nil`.
  - **`TestApplyTransitionAction_EndRowEndedMeanwhile`**: with `e.sessions.requestCloseErr = model.ErrNotFound` on a `Ready` row, the result is `noop` with the row's ID.
  - **`TestApplyTransitionAction_EndBlankPromptNoFinalPrompt`**: `end_session` with `"   "` gives `close_requested`, `FinalPrompt == false`, and `requestClosePrompts` ending in `nil`.
  - **`TestApplyTransitionAction_Validation`** (subtests). Each one also asserts zero loom calls, zero new rows and an unchanged `requestCloseCalls`:
    - Not configured (`NewAgentSessionService(e.deps(nil))`) gives `loom_not_configured`.
    - These pairs give `transition_action_policy_mismatch`, with params `type` and `policy` echoed:
      - `{end_session, reuse}`
      - `{start_session, reuse}`
      - `{prompt_session, new}`
      - `{prompt_session, end}`
      - `{"bogus", new}`
    - `""` and `" \n\t"` on `start_session`+`new` and on `prompt_session`+`reuse` give `transition_action_prompt_required`, with params `type`.
    - `strings.Repeat("€", 16385)` on each of the three action types gives `agent_transition_prompt_too_long`, with `max == "49152"`.
    - A viewer mover gives `errors.Is(err, model.ErrForbidden)`. A non-member (`e.user("")`) gives `errors.Is(err, model.ErrNotFound)`. Run both on all three action types, with a `Ready` session seeded.

- [ ] **Step 3: Run the tests to verify they fail**

Run: `loom job run -d "ADEVT-120 task 5 red" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestApplyTransitionAction"'`
Expected: FAIL. It does not compile: `ApplyTransitionAction` is undefined.

- [ ] **Step 4: Implement `ApplyTransitionAction`** in `agent_session_transition.go`. The order of checks is fixed; private helper names are free:

```
1. !s.Enabled()                                   → errLoomNotConfigured()
2. policy not in allowedSessionPolicies[type]     → errTransitionPolicyMismatch(type, policy)
3. prompt = strings.TrimSpace(prompt)
   prompt == "" && type != end_session            → errTransitionPromptRequired(type)
   len(prompt) > agentMaxTransitionPrompt         → errAgentTransitionPromptTooLong()
4. _, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
5. row := LatestForItem(item.ID); ErrNotFound or row.EndedAt != nil → no active row (nil); other error → wrap
6. end_session:  nil → noop(uuid.Nil); Closing → noop(row.ID); LoomSessionID nil → errAgentSessionStarting();
                 else RequestClose(row.ID, info.UserID, now, promptOrNil): ErrNotFound → noop(row.ID);
                 ok → close_requested{RowID, FinalPrompt: promptOrNil != nil}
   start_session + new: nil → start; on agent_session_active → errTransitionSessionActive();
                 Closing → errAgentSessionClosing(); else → errTransitionSessionActive()   (no loom call)
   reuse_or_new (either type): nil → start; on agent_session_active → re-read LatestForItem:
                 no active row → errAgentSessionStarting(); else prompt that row once, returning its result as is.
                 Active row → prompt it; on agent_session_gone → start once, returning its result as is.
   prompt_session + reuse: nil → errTransitionNoSession(); else prompt it, returning its result as is.
```

  - **Start path:**
    1. `sentAt := s.now().UTC()`
    2. `s.Start(ctx, info, projectKey, itemNumber, StartAgentInput{TransitionPrompt: prompt, SkipStartProgress: true})`
    3. Return `started`, with `RowID: row.ID` and `SentAt: &sentAt`.
  - **Prompt path, on one row:**
    1. `Closing()` gives `errAgentSessionClosing()`. A nil `LoomSessionID` gives `errAgentSessionStarting()`.
    2. `_, st, err := s.loom.Session(...)`:
       - `loom.ErrNotFound` → `s.endGone(ctx,row)` (return its error if any), then `errAgentSessionGone()`.
       - Any other error → `loomError(err)`.
    3. `s.applyState(ctx, row, st)`.
    4. The status decides: `Loading` gives `errAgentSessionStarting()`, and `atRest(st.Status)` gives `errAgentSessionPaused()`.
    5. `sentAt := s.now().UTC()`, then send the JSON `{"text": prompt}`. On error, return `s.relayError(ctx, row, err)`.
    6. Return `prompted`, with `RowID`, `SentAt`, `SinceBefore: st.Since` and `StatusBefore: st.Status`.
  - **Telling "gone" and "active" apart:** use `k, _ := model.ErrorKey(err)`. A local `hasErrorKey(err, key) bool` is fine.
  - **117's validation:** switch `transition_action.go` to `errTransitionPolicyMismatch` and `errTransitionPromptRequired`, with identical keys, messages and params. Its tests must pass unchanged.

- [ ] **Step 5: Update the docs.** Add a bullet to `docs/ARCHITECTURE.md` "Loom agent sessions":
  - `AgentSessionService.ApplyTransitionAction` applies one transition action's session policy, for the trigger engine.
  - It returns a `SessionDispatch` (`started`, `prompted`, `close_requested`, `noop`) with the row ID and, for a prompt, the send time and loom's prior `since` and status, for output collection.
  - A triggered start renders the prompt as the agent's `## Task` and leaves the item's status alone.

- [ ] **Step 6: Run the full verification**

Run: `loom job run -d "ADEVT-120 full api tests" -- nix develop -c sh -c 'cd api && go vet ./... && go test ./... -race -cover'`
Expected:
- Every package passes.
- `internal/service` and `internal/repository` each report coverage ≥ 80%.

Then run: `loom job run -d "ADEVT-120 docs lint" -- nix develop -c make lint-docs`
Expected: `Docs lint passed`.

- [ ] **Step 7: Commit**

```bash
git add api/internal/service/agent_session_transition.go api/internal/service/agent_session_transition_test.go \
  api/internal/service/agent_session_test.go api/internal/service/transition_action.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-120] ApplyTransitionAction: apply a transition action's session policy" -- <same paths>
```

---

## After the tasks (main session)

- Comment on ADEVT-122 with the hand-off: spec section 9, the `SessionDispatch` fields, and the `close_prompt_sent_at` / `close_prompt_since` columns. Comment only.
- Comment on ADEVT-120 with a summary, the branch `aidanb/adevt-120-agent-session-lifec` and any pull request. Comment only, with no field changes.
- Consider a `docs/claude/` note if the work exposed a trap a future session would hit (for example, typed SQL parameters reused in a `CASE`, under `lib/pq`).
