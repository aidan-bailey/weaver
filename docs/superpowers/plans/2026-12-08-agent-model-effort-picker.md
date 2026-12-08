# Model and effort pickers in the Start agent dialog Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The Start agent dialog offers Model and Effort pickers with loom's workspace defaults preselected; the choices reach loom's create request, are stored on Weaver's session row, and show in the agent pane's header.

**Architecture:** Loom already serves the lists and defaults (`GET /launch-defaults`) and takes `model`/`effort` on `POST /sessions`; Weaver's loom client starts decoding and sending them. Loom's Session object doesn't report them, so `loom_sessions` gains nullable `model` and `effort` columns written at the start's insert. The web reads the wider launch-options response, renders two side-by-side selects below Account, and shows the stored values beside the branch.

**Tech Stack:** Go (chi, database/sql, golang-migrate), React + TanStack Query + i18next, Vitest, Playwright with the node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-08-agent-model-effort-picker-design.md`

## Global Constraints

- Additive API changes only: new optional request fields (`model`, `effort` on the start body), new response fields (`model`, `effort` on every session; `model`, `models`, `effort`, `efforts` on launch-options). Nothing renamed or removed.
- Loom's `default` value passes no flag (Claude Code's own setting applies); it is displayed as **"Claude decides"**, never "default". Loom's workspace default is marked **`(default)`**, as the account picker marks its default.
- A picker hides when loom's list is empty or the launch-options call fails or is loading; the start then leaves that field out. While a picker shows, its selection is always sent, the default included.
- Workflow `start_session` starts never set model or effort (`agent_session_transition.go` is untouched); their rows store null.
- The header shows nothing for a null value.
- Commit messages start with `[ADEVT-42]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Every UI string goes in `web/src/i18n/en.json` and all nine other locales (`ar de es fr ja ko pt zh`), translated (the `i18n completeness` suite rejects a value identical to English unless allowlisted).
- On this machine mise is absent: run Go, npm and make through `nix develop -c`, and run every build, test, lint or typecheck through `loom job run` (foreground, not backgrounded). E2E jobs take `--lock weaver-e2e --mem 4` when they use the shared `weaver-e2e` project.

## Review Focus

1. **A loom older than ADEVT-402 (launch-options 503):** the dialog shows no Model or Effort picker and the start sends neither field; the session's header shows neither. Pinned in Task 5's legacy-workspace test.
2. **The workspace default not in loom's list** (a stale setting): the picker preselects the list's first entry and marks nothing `(default)`. Pinned in Task 4's helper tests.
3. **An oversized `model`/`effort` from a script** (no UI path): a 400 `agent_launch_option_too_long` before anything is written. Pinned in Task 3's service and handler tests.
4. **A start with no model/effort (`{}` body, MCP-era scripts, workflow starts):** loom's create carries neither key and the session response has `model: null, effort: null`. Pinned in Tasks 1 and 3.
5. **Loom rejecting a value** (a list that changed between the dialog's read and the start): the existing `loom_rejected` path undoes the start; no new code, so no new test — the reviewer checks Start still routes the create error through `loomError`.

---

### Task 1: Loom client decodes and sends model and effort

**Files:**
- Modify: `api/internal/loom/client.go` (`CreateRequest` ~line 71, `LaunchDefaults` type ~line 100, `(*Client).LaunchDefaults` ~line 192)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces: `loom.CreateRequest.Model string \`json:"model,omitempty"\``, `loom.CreateRequest.Effort string \`json:"effort,omitempty"\``; `loom.LaunchDefaults` gains `Model string \`json:"model"\``, `Models []string \`json:"models"\``, `Effort string \`json:"effort"\``, `Efforts []string \`json:"efforts"\`` (nil lists normalised to `[]string{}`, as `Accounts` is).

- [ ] **Step 1: Write the failing tests**

Extend `TestLaunchDefaults`: the stub body gains `"models":["default","opus"],"effort":"high","efforts":["default","high"]` (it already has `"model":"opus"`); assert `got.Model == "opus"`, `strings.Join(got.Models, ",") == "default,opus"`, `got.Effort == "high"`, `strings.Join(got.Efforts, ",") == "default,high"`.

Extend `TestLaunchDefaults_NullSlicesAreEmpty`: body gains `"models":null,"efforts":null`; assert `got.Models != nil && got.Efforts != nil` and both empty.

Add:

```go
func TestCreate_ModelEffort(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":1}`)
	if _, err := c.Create(context.Background(), CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p", Model: "opus", Effort: "max"}); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	if body["model"] != "opus" || body["effort"] != "max" {
		t.Fatalf("request body %s", s.lastBody)
	}
	if _, err := c.Create(context.Background(), CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	body = nil
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["model"]; ok {
		t.Fatalf("an empty model must be left out: %s", s.lastBody)
	}
	if _, ok := body["effort"]; ok {
		t.Fatalf("an empty effort must be left out: %s", s.lastBody)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "ADEVT-42 loom client tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run "TestLaunchDefaults|TestCreate_ModelEffort" -v'`
Expected: compile failure (`CreateRequest has no field Model`, `got.Models undefined`).

- [ ] **Step 3: Add the fields and the nil-list normalisation**

Update the doc comments: `CreateRequest`'s says an empty `Account`, `Model` or `Effort` is left out so loom uses the workspace's setting; `LaunchDefaults`' says it is what the Start dialog's pickers read (account, model and effort choices and defaults, and usage).

- [ ] **Step 4: Run them to see them pass**

Same command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go
git commit -m "[ADEVT-42] Loom client: launch defaults' models and efforts, and the create's model and effort" -- api/internal/loom/client.go api/internal/loom/client_test.go
```

---

### Task 2: Store model and effort on the session row

**Files:**
- Create: `api/internal/database/migrations/000084_loom_session_model_effort.up.sql`, `.down.sql` (via `make migrate-new name=loom_session_model_effort`; if it prints another number, use that)
- Modify: `api/internal/model/loom_session.go` (`LoomSession`)
- Modify: `api/internal/repository/loom_session.go` (`loomSessionColumns`, `scanLoomSession`, `Create`)
- Test: `api/internal/repository/loom_session_test.go`

**Interfaces:**
- Produces: `model.LoomSession.Model *string`, `model.LoomSession.Effort *string` (nil when Weaver sent none); `LoomSessionRepository.Create` writes both. A package-level `const createLoomSessionQuery` holds the insert.

- [ ] **Step 1: Write the failing tests**

```go
func TestLoomSessionColumns_IncludeModelEffort(t *testing.T) {
	for _, want := range []string{"model", "effort"} {
		if !strings.Contains(loomSessionColumns, ", "+want+",") {
			t.Errorf("loomSessionColumns lacks %q", want)
		}
	}
}

// Create runs only against Postgres; this pins that the insert writes the
// start's model and effort beside the row's other fields.
func TestCreateLoomSessionQuery_WritesModelEffort(t *testing.T) {
	for _, want := range []string{"model, effort)", "$8, $9)"} {
		if !strings.Contains(createLoomSessionQuery, want) {
			t.Errorf("createLoomSessionQuery lacks %q", want)
		}
	}
}
```

(Step 4 places the two columns right after `title`, so each sits between commas.)

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "ADEVT-42 repository tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "TestLoomSessionColumns|TestCreateLoomSessionQuery" -v'`
Expected: compile failure (`undefined: createLoomSessionQuery`).

- [ ] **Step 3: Write the migration**

Up: `ALTER TABLE loom_sessions ADD COLUMN model TEXT, ADD COLUMN effort TEXT;` with a comment that they hold what Weaver asked loom for at the start (null when it sent none), since loom's session reports neither. Down: drop both.

- [ ] **Step 4: Add the model fields and the repository columns**

`LoomSession` gains `Model *string` and `Effort *string` after `Title`, commented as above. Add `model, effort` to `loomSessionColumns` (place them after `title` so the scan order stays readable) and scan them into `sql.NullString`s mapped with `sourceRepoNullString`. Move `Create`'s SQL into `createLoomSessionQuery` with `model, effort` as the 8th and 9th columns, passing `s.Model, s.Effort`. The qualified/active/needs-you queries derive from `loomSessionColumns`, so they follow; check `scanActiveLoomSessions` and the needs-you scanner still pass the right number of destinations (they feed `scanLoomSession`, so they should need no change).

- [ ] **Step 5: Run the repository package's tests**

Run: `loom job run -d "ADEVT-42 repository package" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'`
Expected: PASS (the other shape tests too).

- [ ] **Step 6: Commit**

```bash
git add api/internal/database/migrations/000084_loom_session_model_effort.up.sql api/internal/database/migrations/000084_loom_session_model_effort.down.sql api/internal/model/loom_session.go api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go
git commit -m "[ADEVT-42] Sessions: store the start's model and effort" -- <the same paths>
```

---

### Task 3: Start takes, stores and sends model and effort; the API returns them

**Files:**
- Modify: `api/internal/service/agent_session.go` (`StartAgentInput` ~line 426, `Start` ~line 454, a new error helper beside `errAgentInstructionsTooLong` ~line 331, a new const beside `agentMaxInstructions` ~line 29)
- Modify: `api/internal/handler/agent_session.go` (`agentSessionResponse` + `toAgentSessionResponse` ~line 36, `startAgentSessionRequest` ~line 182, `Start` ~line 290, the `LaunchOptions` doc comment ~line 306)
- Modify: `web/src/i18n/*.json` (the new `errors.agent_launch_option_too_long` key in all ten files)
- Modify: `docs/ARCHITECTURE.md` (~line 316, the Start dialog sentence)
- Test: `api/internal/service/agent_session_test.go`, `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: Task 1's `loom.CreateRequest.Model/Effort`, `loom.LaunchDefaults` fields; Task 2's `model.LoomSession.Model/Effort`.
- Produces: `service.StartAgentInput.Model string`, `.Effort string` ("" leaves it to the workspace; workflow starts never set them). `const agentMaxLaunchOption = 64` (bytes, after trimming). `errAgentLaunchOptionTooLong()` → `model.NewKeyedError(model.ErrValidation, "agent_launch_option_too_long", "the model or effort is too long", map[string]string{"max": "64"})`. JSON: start body `model`, `effort`; session response `model`, `effort` (`*string`, null when none); launch-options response gains `model`, `models`, `effort`, `efforts` (it already serialises `loom.LaunchDefaults`).

- [ ] **Step 1: Write the failing service tests** (in `agent_session_test.go`, beside `TestAgentStart_Account`)

```go
func TestAgentStart_ModelEffort(t *testing.T) {
	e := newASEnv(t)
	row, err := e.svc.Start(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{Model: " opus ", Effort: " max "})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.loom.created[0]; got.Model != "opus" || got.Effort != "max" {
		t.Fatalf("sent loom model %q effort %q", got.Model, got.Effort)
	}
	stored := e.sessions.rows[row.ID]
	if stored.Model == nil || *stored.Model != "opus" || stored.Effort == nil || *stored.Effort != "max" {
		t.Fatalf("stored %+v", stored)
	}

	e = newASEnv(t)
	row, err = e.svc.Start(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.loom.created[0]; got.Model != "" || got.Effort != "" {
		t.Fatalf("no choice must leave both to loom, sent %q %q", got.Model, got.Effort)
	}
	if stored := e.sessions.rows[row.ID]; stored.Model != nil || stored.Effort != nil {
		t.Fatalf("no choice must store null, stored %+v", stored)
	}
}

func TestAgentStart_LaunchOptionTooLong(t *testing.T) {
	long := strings.Repeat("x", 65)
	for _, in := range []StartAgentInput{{Model: long}, {Effort: long}} {
		e := newASEnv(t)
		_, err := e.svc.Start(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, in)
		_, params := model.ErrorKey(err)
		if asKey(err) != "agent_launch_option_too_long" || !errors.Is(err, model.ErrValidation) || params["max"] != "64" {
			t.Fatalf("%+v: %v", in, err)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.minted) != 0 || len(e.loom.created) != 0 {
			t.Fatal("a refused start must write nothing")
		}
	}
	e := newASEnv(t)
	if _, err := e.svc.Start(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{Model: strings.Repeat("x", 64)}); err != nil {
		t.Fatalf("64 bytes must pass: %v", err)
	}
}
```

- [ ] **Step 2: Write the failing handler tests** (in `agent_session_test.go`, beside `TestAgentSessionHandler_StartSendsAccount`)

```go
func TestAgentSessionHandler_StartSendsModelEffort(t *testing.T) {
	e := newASHEnv(t, true)
	w := e.serve(http.MethodPost, ashBase+"/", `{"model":"opus","effort":"max"}`, e.starter(model.ProjectRoleMember))
	var got struct {
		Session struct {
			Model  *string `json:"model"`
			Effort *string `json:"effort"`
		} `json:"session"`
	}
	srData(t, w, &got)
	if w.Code != http.StatusCreated || e.loom.created[0].Model != "opus" || e.loom.created[0].Effort != "max" ||
		got.Session.Model == nil || *got.Session.Model != "opus" || got.Session.Effort == nil || *got.Session.Effort != "max" {
		t.Fatalf("start with model and effort: %d %s", w.Code, w.Body.String())
	}

	e = newASHEnv(t, true)
	w = e.serve(http.MethodPost, ashBase+"/", `{}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"model":null`) || !strings.Contains(w.Body.String(), `"effort":null`) {
		t.Fatalf("start without them: %d %s", w.Code, w.Body.String())
	}

	e = newASHEnv(t, true)
	w = e.serve(http.MethodPost, ashBase+"/", `{"model":"`+strings.Repeat("x", 65)+`"}`, e.starter(model.ProjectRoleMember))
	if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_launch_option_too_long" || len(e.loom.created) != 0 {
		t.Fatalf("too long: %d %s", w.Code, w.Body.String())
	}
}
```

Extend `TestAgentSessionHandler_LaunchOptions`: set `Model: "sonnet", Models: []string{"default", "sonnet", "opus"}, Effort: "high", Efforts: []string{"default", "high"}` on `e.loom.launch`, add the four fields to the decoded struct, and assert them.

- [ ] **Step 3: Run them to see them fail**

Run: `loom job run -d "ADEVT-42 service and handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "TestAgentStart_ModelEffort|TestAgentStart_LaunchOptionTooLong|TestAgentSessionHandler_StartSendsModelEffort|TestAgentSessionHandler_LaunchOptions" -v'`
Expected: compile failure (`unknown field Model in struct literal of type StartAgentInput`).

- [ ] **Step 4: Implement the service**

In `Start`, trim `in.Model` and `in.Effort` next to the instructions check and refuse either over `agentMaxLaunchOption` with `errAgentLaunchOptionTooLong()` before any write. Set `row.Model`/`row.Effort` to a pointer to the trimmed value, nil when empty (a small `optionalString(s string) *string` helper is fine if none exists in the package). Pass the trimmed values to `loom.CreateRequest`. Update `StartAgentInput`'s doc comment to name the dialog's model and effort.

- [ ] **Step 5: Implement the handler**

`startAgentSessionRequest` gains `Model string \`json:"model"\`` and `Effort string \`json:"effort"\`` ("" or absent leaves it to the workspace), passed into `StartAgentInput`. `agentSessionResponse` gains `Model *string \`json:"model"\`` and `Effort *string \`json:"effort"\`` after `Title`, filled in `toAgentSessionResponse`. Update the `LaunchOptions` doc comment: loom's accounts, models and efforts with their defaults, and plan usage, for the Start dialog's pickers.

- [ ] **Step 6: Add the error key to every locale and update the architecture note**

`web/src/i18n/en.json`: `"errors.agent_launch_option_too_long": "The model or effort is too long (at most {{max}} characters)."`, placed beside `errors.agent_instructions_too_long`; translate into the other nine files at the same spot, keeping `{{max}}`. In `docs/ARCHITECTURE.md`, the sentence starting "The Start dialog reads loom's accounts" becomes: the Start dialog reads loom's accounts, default account, plan usage, and model and effort choices with their defaults through `…/agent-session/launch-options`, and a start may name an `account`, `model` and `effort`; Weaver stores the model and effort on the row (loom's session reports neither); workflow starts set none, so they run on the workspace's settings.

- [ ] **Step 7: Run the API tests and the i18n suite**

Run: `loom job run -d "ADEVT-42 api packages" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ ./internal/loom/ ./internal/repository/ -race -cover'`
Expected: PASS; coverage stays at or above each package's current figure.
Run: `loom job run -d "ADEVT-42 i18n suite" -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go web/src/i18n/*.json docs/ARCHITECTURE.md
git commit -m "[ADEVT-42] API: the start's model and effort, stored and returned" -- <the same paths>
```

---

### Task 4: Web: Model and Effort pickers, and the header

**Files:**
- Modify: `web/src/api/agentSessions.ts` (`AgentSession`, `StartAgentInput`, `AgentLaunchOptions`)
- Modify: `web/src/utils/agentSession.ts` (new helpers after `agentAccountLabel` ~line 223)
- Modify: `web/src/components/agent/StartAgentModal.tsx`
- Modify: `web/src/components/agent/AgentSessionPane.tsx` (header row ~line 118)
- Modify: `web/src/i18n/*.json` (all ten)
- Test: `web/src/utils/agentSession.test.ts`; fixtures in `web/src/utils/agentSession.test.ts:38` and `web/src/utils/needsYou.test.ts:18` gain `model: null, effort: null`

**Interfaces:**
- Consumes: Task 3's JSON (`model`/`effort` on sessions and the start body; `model`, `models`, `effort`, `efforts` on launch-options).
- Produces (all in `web/src/utils/agentSession.ts`, client-free):
  - `interface AgentLaunchChoice { value: string; isDefault: boolean }`
  - `interface AgentLaunchChoices { options: AgentLaunchChoice[]; preselect: string }`
  - `agentLaunchChoices(values: string[] | undefined, def: string | undefined): AgentLaunchChoices | null` — null for undefined or empty `values`; options in loom's order; `isDefault` for the entry equal to `def`; `preselect` is `def` when listed, else `values[0]`.
  - `agentSelectedLaunchValue(choices: AgentLaunchChoices | null, chosen: string): string` — `''` for null choices; `chosen` when listed, else `preselect`.
  - `agentLaunchValueLabel(value: string, t: TFunction): string` — `t('agent.claudeDecides')` for `'default'`, else the value unchanged.
  - `agentLaunchOptionLabel(choice: AgentLaunchChoice, t: TFunction): string` — `t('agent.launchOptionDefault', { name: agentLaunchValueLabel(choice.value, t) })` when `isDefault`, else `agentLaunchValueLabel(choice.value, t)`.
- i18n keys (English): `agent.model`: "Model", `agent.effort`: "Effort", `agent.claudeDecides`: "Claude decides", `agent.launchOptionDefault`: "{{name}} (default)", `agent.sessionModel`: "Model: {{model}}", `agent.sessionEffort`: "Effort: {{effort}}".

- [ ] **Step 1: Write the failing helper tests** (a new `describe('the Start dialog model and effort pickers', …)` in `agentSession.test.ts`, with its own `EN` map holding `agent.claudeDecides` and `agent.launchOptionDefault` and the same `t` stub pattern as the account block)

```ts
it('hides without a list', () => {
  expect(agentLaunchChoices(undefined, 'opus')).toBeNull()
  expect(agentLaunchChoices([], 'opus')).toBeNull()
})

it('lists the values in order, marks the default, and preselects it', () => {
  const c = agentLaunchChoices(['default', 'sonnet', 'opus'], 'sonnet')!
  expect(c.options.map((o) => o.value)).toEqual(['default', 'sonnet', 'opus'])
  expect(c.options.filter((o) => o.isDefault).map((o) => o.value)).toEqual(['sonnet'])
  expect(c.preselect).toBe('sonnet')
})

it('preselects the first value when the default is not listed', () => {
  const c = agentLaunchChoices(['default', 'opus'], 'gone')!
  expect(c.preselect).toBe('default')
  expect(c.options.some((o) => o.isDefault)).toBe(false)
})

it('keeps a listed choice, else falls back to the preselect', () => {
  const c = agentLaunchChoices(['default', 'sonnet', 'opus'], 'sonnet')
  expect(agentSelectedLaunchValue(null, 'opus')).toBe('')
  expect(agentSelectedLaunchValue(c, 'opus')).toBe('opus')
  expect(agentSelectedLaunchValue(c, 'other')).toBe('sonnet')
  expect(agentSelectedLaunchValue(c, '')).toBe('sonnet')
})

it('reads default as Claude decides and marks the workspace default', () => {
  expect(agentLaunchValueLabel('default', t)).toBe('Claude decides')
  expect(agentLaunchValueLabel('opus', t)).toBe('opus')
  expect(agentLaunchOptionLabel({ value: 'opus', isDefault: true }, t)).toBe('opus (default)')
  expect(agentLaunchOptionLabel({ value: 'default', isDefault: true }, t)).toBe('Claude decides (default)')
  expect(agentLaunchOptionLabel({ value: 'high', isDefault: false }, t)).toBe('high')
})
```

The account block's `opts()` fixture gains `model: 'default', models: [], effort: 'default', efforts: []` so it still type-checks.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "ADEVT-42 web helper tests" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentSession.test.ts'`
Expected: FAIL (`agentLaunchChoices is not a function` / import errors).

- [ ] **Step 3: Add the types and helpers**

`AgentSession` gains `model: string | null` and `effort: string | null` (doc: what the start asked loom for; null when Weaver sent none). `StartAgentInput` gains optional `model` and `effort` (left out, loom uses the workspace's setting). `AgentLaunchOptions` gains `model`, `models`, `effort`, `efforts`, and its doc comment says it feeds the account, model and effort pickers. Implement the four helpers per the Interfaces block. Update the two session fixtures.

- [ ] **Step 4: Run the helper tests to see them pass**

Same command. Expected: PASS.

- [ ] **Step 5: Wire the dialog**

In `StartAgentModal`, derive `models = agentLaunchChoices(launch.data?.models, launch.data?.model)` and `efforts` likewise, with `useState('')` for each choice and `agentSelectedLaunchValue` for what to send. Below the Account select, when either list shows, render one row `<div className="grid grid-cols-2 gap-3">` holding a `<Select label={t('agent.model')}>` and a `<Select label={t('agent.effort')}>` (each only when its choices are non-null), options labelled with `agentLaunchOptionLabel`. `submit` sends `model: selectedModel || undefined, effort: selectedEffort || undefined` beside `account`. Extend the existing comment on the account picker to cover the two new pickers' hide-and-leave-out rule.

- [ ] **Step 6: Show them in the pane header**

In `AgentSessionPane`, after the branch span, render `session.model` as `t('agent.sessionModel', { model: agentLaunchValueLabel(session.model, t) })` and `session.effort` as `t('agent.sessionEffort', { effort: agentLaunchValueLabel(session.effort, t) })`, each in its own `font-mono text-xs ${MUTED}` span, and nothing when null.

- [ ] **Step 7: Add the strings to every locale**

The six keys from the Interfaces block in `en.json` beside `agent.account`, and translated in the other nine at the same spot, keeping `{{name}}`, `{{model}}` and `{{effort}}`. Use a gender-neutral or masculine "default" marker where the language inflects it (Spanish `predeterminado`, not the account's `predeterminada`). If a translation must equal English (e.g. French "Effort"), choose a phrase that differs ("Niveau d'effort") rather than allowlisting.

- [ ] **Step 8: Run lint, typecheck and the unit suite**

Run: `loom job run -d "ADEVT-42 web lint typecheck vitest" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
Expected: all three pass.

- [ ] **Step 9: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts web/src/utils/needsYou.test.ts web/src/components/agent/StartAgentModal.tsx web/src/components/agent/AgentSessionPane.tsx web/src/i18n/*.json
git commit -m "[ADEVT-42] Start agent dialog: pick the model and effort; the pane shows them" -- <the same paths>
```

---

### Task 5: E2E: the choices reach loom and show on the session

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (header comment, `launchDefaults` ~line 165, `create` ~line 136)
- Modify: `test/e2e/lib/loom.ts` (`StubSession.created` ~line 46)
- Modify: `test/e2e/tests/workitems/agent-session.spec.ts` (the first test and the legacy-workspace test)

**Interfaces:**
- Consumes: the dialog and header from Task 4 (labels "Model", "Effort"; option text per `agentLaunchOptionLabel`; header text "Model: …", "Effort: …").
- Produces: stub constants `MODELS = ['default', 'sonnet', 'opus', 'fable', 'haiku']`, `EFFORTS = ['default', 'low', 'medium', 'high', 'xhigh', 'max']` (loom's own lists); `launch-defaults` answers `model: 'sonnet', models: MODELS, effort: 'high', efforts: EFFORTS`; a create whose non-empty `model`/`effort` is outside them is 400 (`model "<v>": want one of …`), as loom answers. `StubSession.created` gains `model?: string; effort?: string`.

- [ ] **Step 1: Extend the specs (they fail against the current build)**

In `start an agent, answer its question, reply, …`, after the account assertions:

```ts
const modelPicker = dialog.getByRole('combobox', { name: 'Model', exact: true });
const effortPicker = dialog.getByRole('combobox', { name: 'Effort', exact: true });
await expect(modelPicker).toHaveValue('sonnet');
await expect(modelPicker.locator('option')).toHaveText(['Claude decides', 'sonnet (default)', 'opus', 'fable', 'haiku']);
await expect(effortPicker).toHaveValue('high');
await expect(effortPicker.locator('option')).toHaveText(['Claude decides', 'low', 'medium', 'high (default)', 'xhigh', 'max']);
await modelPicker.selectOption('opus');
await effortPicker.selectOption('max');
```

After the Start opens the dock (beside the first-turn assertion): `await expect(page.getByText('Model: opus', { exact: true })).toBeVisible();` and `await expect(page.getByText('Effort: max', { exact: true })).toBeVisible();`. With the other `sent!.created` checks: `expect(sent!.created.model).toBe('opus'); expect(sent!.created.effort).toBe('max');`.

Rename the legacy test to `a loom that cannot list its launch options hides the pickers, and the start leaves them to loom`; after the Account absence check add the same `toHaveCount(0)` for the Model and Effort comboboxes (the existing `waitForResponse` already precedes them), and after the start `expect(sent?.created).not.toHaveProperty('model'); expect(sent?.created).not.toHaveProperty('effort');`.

- [ ] **Step 2: Update the stub and the lib type**

As in the Interfaces block; extend the stub's header comment's launch-defaults bullet to name the model and effort lists and defaults and the create's 400.

- [ ] **Step 3: Run the spec in its own Docker stack**

Follow `docs/claude/e2e-one-spec-docker.md` under a private project name (no lock needed), as one job:

Run: `loom job run -d "ADEVT-42 agent-session E2E" -- sh -c 'C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt42"; $C build && $C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub && mkdir -p /tmp/e2e-auth-adevt42 && chmod 777 /tmp/e2e-auth-adevt42 && R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt42:/e2e/.auth playwright" && $R --project=setup && $R --project=chromium-setup --no-deps && $R --project=chromium --no-deps tests/workitems/agent-session.spec.ts; s=$?; $C down -v --rmi local --remove-orphans; exit $s'`
Expected: every test in `agent-session.spec.ts` passes. This run is also the only one that applies migration 000084 against Postgres and executes the changed insert and selects.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-session.spec.ts
git commit -m "[ADEVT-42] E2E: the Start dialog's model and effort reach loom and show on the session" -- <the same paths>
```

- [ ] **Step 5: Full gates**

Run: `loom job run -d "ADEVT-42 make test" -- nix develop -c make test` — expected PASS (API, MCP, web, docs lint, CI lint).
Run: `loom job run -d "ADEVT-42 full E2E" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` — expected PASS. Never run it beside an `npm ci` in this worktree (the Docker build copies `web/node_modules`).
