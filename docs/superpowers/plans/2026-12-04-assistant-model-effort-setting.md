# Assistant Model and Effort Setting Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Admins set the AI assistant's effort and model on the System Settings → Features card; new `claude` processes start with them, and unset means the runner's `.env` values.

**Architecture:** Two system settings (`assistant_model`, `assistant_effort`, JSON strings) validated on save. The API copies them into every `assistant.TurnRequest`; the runner applies them only when a turn starts a process, falling back to its `Config.Model`/`Effort`, and rejects bad values because they become argv. The status view reports the settings beside the runner's defaults, and the card edits them.

**Tech Stack:** Go (chi, zerolog), React + TanStack Query, react-i18next, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-04-assistant-model-effort-setting-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-132]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage and commit by path only (`git add <paths>`, `git commit -- <paths>`); never `git add -A`/`.`/`commit -a`.
- Run Go and npm through the pinned toolchain: `nix develop -c sh -c '…'` from the repo root (mise is not installed here). Run every build, test, lint or typecheck through `loom job run -d "<what>" -- <cmd>`.
- Effort levels, exactly and in this order: `low`, `medium`, `high`, `xhigh`, `max`.
- Model pattern (unchanged from the runner): `^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,99}$`.
- Setting keys: `assistant_model`, `assistant_effort`. Unset = no row. Error keys: `assistant_effort_invalid`, `assistant_model_invalid`.
- A chat with a running process keeps what it started with; saving restarts nothing.
- Wrap returned Go errors with context (`fmt.Errorf("…: %w", err)`); log through `log.Ctx(ctx)`.
- Every new UI string goes in `web/src/i18n/en.json` and all eight other locale files (`ar de es fr ja ko pt zh`), keeping `{{var}}` placeholders. The effort values themselves are shown raw, as the existing `assistant.model` line already does.

## Review Focus

1. A stored value that later fails validation (written by hand, or from an older list): the chat must still start, at the runner's default, with a warning logged. Covered by `TestAssistant_SendDropsInvalidModelSettings` (Task 2).
2. A settings read error during Send (database hiccup): same fallback, not a failed send. Covered by the same test's read-error case (Task 2).
3. A model value starting with `-` reaching the runner directly: must be refused before it becomes argv. Covered by `TestServer_TurnRejectsBadModelSettings` (Task 1).
4. Saving the model field with surrounding spaces or emptied: trimmed; empty deletes the row rather than storing `""`. Covered by the E2E test's Default/empty steps (Task 3).
5. The runner unreachable while the card is open: the controls still work and the Default option reads "Default" with no value in parentheses. Covered by `effortDefaultLabel` unit tests (Task 3).

---

### Task 1: Shared validators and runner overrides

**Files:**
- Create: `api/internal/assistant/models.go`
- Create: `api/internal/assistant/models_test.go`
- Modify: `api/internal/assistant/types.go` (`TurnRequest` fields and doc comment)
- Modify: `api/internal/assistant/runner/args.go` (drop `efforts`/`modelName`, use the shared ones)
- Modify: `api/internal/assistant/runner/manager.go` (`start` picks request values over config)
- Modify: `api/internal/assistant/runner/server.go` (`turn` rejects bad values)
- Test: `api/internal/assistant/runner/manager_test.go`, `api/internal/assistant/runner/server_test.go`

**Interfaces:**
- Produces: `assistant.Efforts []string`; `assistant.ValidEffort(s string) bool`; `assistant.ValidModel(s string) bool`; `assistant.TurnRequest.Model string \`json:"model,omitempty"\``, `assistant.TurnRequest.Effort string \`json:"effort,omitempty"\``.
- Runner wire: `POST /v1/conversations/{conv}/turns` answers 400 `{"error":"bad_model"}` or `{"error":"bad_effort"}` for a non-empty value that fails its validator.

- [ ] **Step 1: Write the failing tests**

`api/internal/assistant/models_test.go`:
```go
func TestValidEffort(t *testing.T) {
	for _, ok := range []string{"low", "medium", "high", "xhigh", "max"} {
		if !ValidEffort(ok) { t.Errorf("%q rejected", ok) }
	}
	for _, bad := range []string{"", "HIGH", " high", "ultracode", "extreme"} {
		if ValidEffort(bad) { t.Errorf("%q accepted", bad) }
	}
	if strings.Join(Efforts, ",") != "low,medium,high,xhigh,max" { t.Fatalf("Efforts %v", Efforts) }
}

func TestValidModel(t *testing.T) {
	for _, ok := range []string{"opus", "sonnet[1m]", "claude-opus-5-5", "us.anthropic.claude:1"} {
		if !ValidModel(ok) { t.Errorf("%q rejected", ok) }
	}
	for _, bad := range []string{"", "-rm", "--dangerously-skip-permissions", "op us", strings.Repeat("a", 101)} {
		if ValidModel(bad) { t.Errorf("%q accepted", bad) }
	}
}
```

`manager_test.go`, beside `TestManager_TextTurn`:
```go
func TestManager_RequestModelSettingsOverrideConfig(t *testing.T) {
	h := newHarness(t, nil) // config opus/medium
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{
		Text: "hi", SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", Model: "sonnet", Effort: "high",
	})
	// wait for turn_done as TestManager_TextTurn does, then:
	// h.starts(t)[0].Args equals ClaudeArgs(ProcessSpec{MCPConfigPath: <same path>, SystemPrompt: "prompt", Model: "sonnet", Effort: "high"})
}
```
Add a second case in the same test (fresh harness, `Model: ""`, `Effort: "max"`) whose argv carries `--model opus --effort max`: each field falls back on its own.

`server_test.go`:
```go
func TestServer_TurnRejectsBadModelSettings(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/turns"
	body := func(m, e string) string {
		b, _ := json.Marshal(assistant.TurnRequest{Text: "x", WeaverAPIKey: "k", Model: m, Effort: e})
		return string(b)
	}
	// "-rm"/"" → 400 "bad_model"; "opus"/"turbo" → 400 "bad_effort"; no process started (h.starts is empty)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `loom job run -d "runner tests" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`
Expected: FAIL to compile (`ValidEffort`, `ValidModel`, `Efforts`, `TurnRequest.Model` undefined).

- [ ] **Step 3: Implement**

- `models.go`: move the effort list and model regexp out of `runner/args.go` (keep their doc comments: the list is Claude Code's levels less `ultracode`), exported as `Efforts`, `ValidEffort`, `ValidModel`.
- `types.go`: add `Model` and `Effort` to `TurnRequest`; its doc comment names them among the fields used only when the turn starts a process, empty meaning the runner's default.
- `args.go`: `LoadModelSettings` keeps its behaviour and error messages, using `assistant.ValidModel`/`ValidEffort`/`Efforts`.
- `manager.go` `start`: `Model: cmp.Or(req.Model, m.cfg.Model), Effort: cmp.Or(req.Effort, m.cfg.Effort)`; update the `Config.Model` comment to say it is the default a request may override.
- `server.go` `turn`: after decoding, a non-empty `req.Model` failing `ValidModel` → `writeJSONError(w, 400, "bad_model")`; same for effort with `"bad_effort"`; before `s.m.Send`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: the Step 2 command. Expected: PASS, including the existing `TestModelSettings`, `TestClaudeArgs_ModelAndEffort`, `TestManager_TextTurn`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant/models.go api/internal/assistant/models_test.go api/internal/assistant/types.go api/internal/assistant/runner/args.go api/internal/assistant/runner/manager.go api/internal/assistant/runner/server.go api/internal/assistant/runner/manager_test.go api/internal/assistant/runner/server_test.go
git commit -m "[ADEVT-132] Let a turn set the assistant's model and effort" -- <same paths>
```

### Task 2: Settings, validation on save, and the API sending them

**Files:**
- Modify: `api/internal/model/system_setting.go` (two keys)
- Modify: `api/internal/service/system_setting.go` (`Set` validates the two keys)
- Modify: `api/internal/service/assistant.go` (`Send`, `Status`, `AssistantStatusView`, a settings helper)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json` (two error keys)
- Test: `api/internal/handler/system_setting_test.go`, `api/internal/service/assistant_test.go`

**Interfaces:**
- Consumes: `assistant.ValidModel`, `assistant.ValidEffort`, `assistant.Efforts`, `TurnRequest.Model/Effort` (Task 1).
- Produces: `model.SettingAssistantModel = "assistant_model"`, `model.SettingAssistantEffort = "assistant_effort"`; `AssistantStatusView.ModelSetting string \`json:"model_setting,omitempty"\``, `AssistantStatusView.EffortSetting string \`json:"effort_setting,omitempty"\``; `func (s *AssistantService) modelSettings(ctx context.Context) (modelName, effort string)`.

- [ ] **Step 1: Write the failing tests**

`system_setting_test.go` (use `systemSettingTestSetup`, `sysAdminCtx`, `withChiParam`, as `TestSystemSettingSetHandler` does):
```go
func TestSystemSettingSetHandler_AssistantModelSettings(t *testing.T) {
	cases := []struct{ key, body string; status int; errKey string }{
		{"assistant_effort", `{"value":"high"}`, 200, ""},
		{"assistant_effort", `{"value":"turbo"}`, 400, "assistant_effort_invalid"},
		{"assistant_effort", `{"value":"HIGH"}`, 400, "assistant_effort_invalid"},
		{"assistant_effort", `{"value":3}`, 400, "assistant_effort_invalid"},
		{"assistant_model", `{"value":"claude-opus-5-5"}`, 200, ""},
		{"assistant_model", `{"value":"-rm"}`, 400, "assistant_model_invalid"},
		{"assistant_model", `{"value":""}`, 400, "assistant_model_invalid"},
	}
	// each: PUT /api/v1/admin/settings/<key>; assert status, and for 400 that
	// resp.error.error_key == errKey and the repo holds no row for the key;
	// for 200 that the repo holds the value.
}
```

`assistant_test.go`: give `asvSettings` a `values map[string]json.RawMessage` and `errs map[string]error` beside `enabled` (Get returns `errs[key]` first, then `values[key]`, then the existing `enabled` branch, else `model.ErrNotFound`); `newAsvEnv` keeps working unchanged.
```go
func TestAssistant_SendCarriesModelSettings(t *testing.T) {
	// env whose settings hold assistant_model "sonnet", assistant_effort "high";
	// Send twice (finishTurn between); both turns carry Model "sonnet", Effort "high".
}
func TestAssistant_SendWithoutModelSettingsSendsEmpty(t *testing.T) {
	// newAsvEnv as is → turns[0].Model == "" && turns[0].Effort == ""
}
func TestAssistant_SendDropsInvalidModelSettings(t *testing.T) {
	// cases: stored `"turbo"` effort / `"-x"` model / `5` (not a string) / Get error errors.New("db down")
	// each: Send succeeds and the field that is bad is sent "" while a good neighbour still goes through.
}
func TestAssistant_StatusReportsModelSettings(t *testing.T) {
	// settings hold "sonnet"/"high" → Status: Model "opus", Effort "medium" (runner), ModelSetting "sonnet", EffortSetting "high".
}
```
Extend `TestAssistant_Status` to assert `ModelSetting == "" && EffortSetting == ""`.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `loom job run -d "settings tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ -race -run "AssistantModelSettings|ModelSettings|TestAssistant_Status"'`
Expected: FAIL (compile errors for `ModelSetting`; the handler test gets 200 for bad values).

- [ ] **Step 3: Implement**

- `model/system_setting.go`: the two constants beside `SettingAssistantEnabled`, doc comment: a JSON string; unset means the runner's `ASSISTANT_MODEL`/`ASSISTANT_EFFORT`.
- `service/system_setting.go` `Set`: before `checkSignInKept`, for the two keys decode `value` into a `string` and check it with the validator; any failure (not a string, invalid) returns
  - `model.NewKeyedError(model.ErrValidation, "assistant_effort_invalid", "assistant_effort must be one of low, medium, high, xhigh, max", map[string]string{"allowed": strings.Join(assistant.Efforts, ", ")})`
  - `model.NewKeyedError(model.ErrValidation, "assistant_model_invalid", "assistant_model must be a model alias or ID, such as opus or claude-opus-5-5", nil)`
- `service/assistant.go`: `modelSettings` reads both keys through `s.settings` (nil settings → empty); `model.ErrNotFound` → empty silently; any other error, a non-string value or a value failing its validator → `log.Ctx(ctx).Warn()` naming the key, and empty. `Send` sets `req.Model, req.Effort = s.modelSettings(ctx)` beside `req.SystemPrompt`. `Status` fills `ModelSetting`/`EffortSetting` from it on the configured path, before the runner call, so they show while the runner is unreachable. Update the `Model`/`Effort` field comment to "the runner's defaults (`ASSISTANT_MODEL`, `ASSISTANT_EFFORT`)".
- Locales: `errors.assistant_effort_invalid` = `"Effort must be one of {{allowed}}."`, `errors.assistant_model_invalid` = `"Enter a model alias or ID, such as opus or claude-opus-5-5."` in `en.json` beside the other `errors.assistant_*` keys, translated in the eight others (keep `{{allowed}}`, `opus`, `claude-opus-5-5` verbatim).

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "api + i18n tests" -- nix develop -c sh -c 'cd api && go test ./internal/... -race && cd ../web && npm ci && npx vitest run src/i18n'` (the worktree has no `web/node_modules` until `npm ci` runs once)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/system_setting.go api/internal/service/system_setting.go api/internal/service/assistant.go api/internal/handler/system_setting_test.go api/internal/service/assistant_test.go web/src/i18n/*.json
git commit -m "[ADEVT-132] Store the assistant's model and effort as system settings" -- <same paths>
```

### Task 3: The card, the stub, E2E and docs

**Files:**
- Create: `web/src/utils/assistantModel.ts`, `web/src/utils/assistantModel.test.ts`
- Modify: `web/src/api/assistantTypes.ts` (`AssistantStatusView`)
- Modify: `web/src/components/assistant/AssistantCard.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Modify: `test/e2e/stubs/assistant/server.mjs` (record `model`, `effort`), `test/e2e/lib/assistant.ts` (`StubTurn`)
- Modify: `test/e2e/tests/admin/assistant.spec.ts`
- Modify: `docs/ARCHITECTURE.md` (AI assistant section), `.env.template` (assistant block), `MANUAL_INSTALL.md` (the two `ASSISTANT_*` rows)

**Interfaces:**
- Consumes: `model_setting`, `effort_setting` on `GET /api/v1/assistant/status`; setting keys and error keys (Task 2).
- Produces (`assistantModel.ts`, no `@/api/client` import):
  - `export const ASSISTANT_EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max'] as const`
  - `export function effectiveModelSettings(st: Pick<AssistantStatusView, 'model' | 'effort' | 'model_setting' | 'effort_setting'>): { model: string; effort: string }` — setting if non-empty, else the runner's value, else `''`.
  - `export function modelSave(draft: string, stored: string): { kind: 'none' } | { kind: 'delete' } | { kind: 'set'; value: string }` — trims `draft`; equal to `stored` → none; empty → delete (none if `stored` is empty too); else set.

- [ ] **Step 1: Write the failing unit tests**

`assistantModel.test.ts`:
```ts
it('prefers the settings over the runner', () => {
  expect(effectiveModelSettings({ model: 'opus', effort: 'medium', model_setting: 'sonnet', effort_setting: 'high' })).toEqual({ model: 'sonnet', effort: 'high' })
  expect(effectiveModelSettings({ model: 'opus', effort: 'medium' })).toEqual({ model: 'opus', effort: 'medium' })
  expect(effectiveModelSettings({ effort_setting: 'max' })).toEqual({ model: '', effort: 'max' })
})
it('decides what saving the model field does', () => {
  expect(modelSave(' sonnet ', '')).toEqual({ kind: 'set', value: 'sonnet' })
  expect(modelSave('sonnet', 'sonnet')).toEqual({ kind: 'none' })
  expect(modelSave('  ', 'sonnet')).toEqual({ kind: 'delete' })
  expect(modelSave('', '')).toEqual({ kind: 'none' })
})
it('lists the efforts in order', () => {
  expect(ASSISTANT_EFFORTS).toEqual(['low', 'medium', 'high', 'xhigh', 'max'])
})
```

- [ ] **Step 2: Run to verify it fails**

Run: `loom job run -d "web unit" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantModel.test.ts'`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement the util, types and card**

- `assistantTypes.ts`: add `model_setting?: string` and `effort_setting?: string` with a comment (the admin's settings; empty means the runner's `model`/`effort`); reword the `model`/`effort` comment to "the runner's defaults".
- `AssistantCard.tsx`, inside the configured branch below the badge row (layout per the spec sketch):
  - the `assistant-model` line shows `effectiveModelSettings(st)`;
  - an effort `Select` (label `assistant.effortLabel`, `data-testid="assistant-effort"`), value `st.effort_setting ?? ''`; first option `''` labelled `assistant.effortDefault` with `{effort: st.effort}` when the runner reported one, else `assistant.effortDefaultUnknown`; then `ASSISTANT_EFFORTS` as raw values. Change: `''` → `useDeleteSystemSetting` on `assistant_effort`, else `useSetSystemSetting`;
  - a model `Input` (label `assistant.modelLabel`, `data-testid="assistant-model-input"`, placeholder `st.model`), held in a `draft` state that starts `null` and reads `draft ?? st.model_setting ?? ''` (no effect syncing it); a Save button (`common.save`) enabled when `modelSave(…).kind !== 'none'`; on success `setDraft(null)`;
  - every mutation's `onSettled` invalidates `['assistant', 'status']`, as `setEnabled` does; success shows the inline green `<Check>` through a `savedId` state cleared after about 2 s; a failure shows `getLocalizedError(err, t, 'assistant.settingSaveFailed')`;
  - controls disabled while any of these mutations is pending; a hint line `assistant.modelSettingsHint` under them.
- Locales (en, then the eight others): `assistant.effortLabel` "Effort", `assistant.effortDefault` "Default ({{effort}})", `assistant.effortDefaultUnknown` "Default", `assistant.modelLabel` "Model", `assistant.modelSettingsHint` "New chats start with these. Leave the model empty for the default; a chat that is already running keeps what it started with.", `assistant.settingSaveFailed` "The setting could not be saved."

- [ ] **Step 4: Run web gates**

Run: `loom job run -d "web gates" -- nix develop -c sh -c 'cd web && npm run lint && npx vitest run && npm run typecheck'`
Expected: PASS (includes `i18n completeness`).

- [ ] **Step 5: Stub and E2E test**

- `server.mjs` turn record: add `model: body.model ?? ''`, `effort: body.effort ?? ''`; `StubTurn` gains `model: string; effort: string`.
- `assistant.spec.ts`: `afterAll` (and an `afterEach` for this test) deletes both settings with `api.deleteSystemSetting(request, getAdminToken(), …)`. New test after the Features test:
```ts
test('the admin sets the effort and model on the Features card and a new chat starts with them', async ({ page, request }) => {
  const seen = await freshChat(request);
  await page.goto('/admin/features');
  const card = page.getByTestId('assistant-card');
  await expect(card.getByTestId('assistant-model')).toHaveText('Model: opus · effort medium', { timeout: 10000 });
  await card.getByTestId('assistant-effort').selectOption('high');
  await expect(card.getByTestId('assistant-model')).toHaveText('Model: opus · effort high');
  await card.getByTestId('assistant-model-input').fill('  sonnet ');
  await card.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(card.getByTestId('assistant-model')).toHaveText('Model: sonnet · effort high');
  const panel = await openPanel(page);
  await say(panel, 'hello', 1);
  const turns = await adminTurns(request, seen);
  expect(turns[0].effort).toBe('high');
  expect(turns[0].model).toBe('sonnet');
  // back to defaults through the card
  await card.getByTestId('assistant-effort').selectOption('');
  await card.getByTestId('assistant-model-input').fill('');
  await card.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(card.getByTestId('assistant-model')).toHaveText('Model: opus · effort medium');
});
```
(If the open panel covers the card, close it before the last steps; keep the assertions.)

Run, per `docs/claude/e2e-one-spec-docker.md` with project name `weaver-e2e-adevt132`, through `loom job run`: `--project=setup`, then `--project=admin --no-deps tests/admin/assistant.spec.ts`.
Expected: every test in `assistant.spec.ts` passes.

- [ ] **Step 6: Docs**

- `docs/ARCHITECTURE.md`, the runner bullet: `--model`/`--effort` come from the `assistant_model`/`assistant_effort` system settings sent with each turn (Features card), falling back to `ASSISTANT_MODEL`/`ASSISTANT_EFFORT`, default `opus` at `medium`; applied when a turn starts a process, so a running chat keeps its own.
- `.env.template`: the model/effort comment says the Features card overrides these for new conversations; fix "System Settings -> Integrations" to "System Settings -> Features".
- `MANUAL_INSTALL.md`: both rows add "the Features card's setting overrides it".
- Run: `loom job run -d "docs lint" -- nix develop -c make lint-docs`. Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src/utils/assistantModel.ts web/src/utils/assistantModel.test.ts web/src/api/assistantTypes.ts web/src/components/assistant/AssistantCard.tsx web/src/i18n/*.json test/e2e/stubs/assistant/server.mjs test/e2e/lib/assistant.ts test/e2e/tests/admin/assistant.spec.ts docs/ARCHITECTURE.md .env.template MANUAL_INSTALL.md
git commit -m "[ADEVT-132] Set the assistant's effort and model on the Features card" -- <same paths>
```
