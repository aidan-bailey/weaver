# AI assistant: subscription / API key switch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the admin flip the AI assistant between their Claude subscription and an Anthropic API key from the AI assistant card, with both configured at once.

**Architecture:** The key lives only on the `assistant` container (`ASSISTANT_ANTHROPIC_API_KEY`). A new system setting, `assistant_auth`, travels with every turn request (as `model`/`effort` do), and the runner builds each `claude` process's environment from it: `ANTHROPIC_API_KEY` added in key mode, stripped otherwise. Changing the setting stops running chats through the existing settings hook.

**Tech Stack:** Go (runner, API), React + TanStack Query (card), Playwright with the Node assistant stub (E2E).

**Spec:** `docs/superpowers/specs/2026-12-10-assistant-api-key-toggle-design.md`

## Global Constraints

- Setting key `assistant_auth`, a JSON string: `"subscription"` or `"api_key"`. Unset means `"subscription"`.
- The runner reads the key from `ASSISTANT_ANTHROPIC_API_KEY`; a `claude` process sees it only as `ANTHROPIC_API_KEY`, and only in key mode. No child process ever sees `ASSISTANT_ANTHROPIC_API_KEY`.
- No silent fallback: key mode with no key refuses the turn; an unreadable `assistant_auth` refuses the turn.
- The key never appears in Weaver's database, an API response, a log line, an error message or the runner's status.
- Error keys `assistant_auth_invalid` (validation) and `assistant_api_key_missing` (conflict); runner wire codes `bad_auth` (400) and `api_key_missing` (409).
- Every new UI string and error key goes in all ten `web/src/i18n/*.json` files.
- Commit messages start `[ADEVT-561]` and carry no `Co-Authored-By` trailer. Stage by path; never `git add -A`/`.`/`commit -a`.
- mise is not installed on this machine: run Go, Node and make through `nix develop -c`, and run any build or test through `loom job run -d "<what>" -- <cmd>` in the foreground.

## Review Focus

1. **The operator also set `ANTHROPIC_API_KEY` on the container** (from an old guide): subscription mode must still strip it, or the switch silently does nothing. Pinned by `TestProcessEnv` and `TestManager_ProcessEnvFollowsAuth` (Task 1).
2. **The sign-in check with a key present:** `claude auth status` reports `loggedIn: true` for any key, so the probe must run without it, or the card shows the subscription signed in when it isn't. Pinned by `TestProbeStatus_IgnoresAPIKey` (Task 1).
3. **Key mode with no key:** the turn is refused with `assistant_api_key_missing`, and the Weaver key minted for it is revoked. Pinned by `TestAssistant_SendAPIKeyMissing` (Task 2).
4. **`assistant_auth` can't be read (database error):** the turn is refused, never sent as subscription. Pinned by `TestAssistant_SendRefusesUnreadableAuth` (Task 2).
5. **Flipping while a chat runs:** the process stops and the next message starts a new one under the new credential. Pinned by `TestAssistantSettingStopsChats` (Task 2) and the E2E test (Task 4).

---

### Task 1: The runner honours the switch

**Files:**
- Create: `api/internal/assistant/auth.go`, `api/internal/assistant/auth_test.go`
- Create: `api/internal/assistant/runner/auth.go`, `api/internal/assistant/runner/auth_test.go`
- Modify: `api/internal/assistant/types.go` (`TurnRequest`, `Status`)
- Modify: `api/internal/assistant/client.go` (sentinel and `api_key_missing` mapping)
- Modify: `api/internal/assistant/runner/manager.go` (`Config.APIKey`, `Send`, `start`)
- Modify: `api/internal/assistant/runner/server.go` (`turn`, `getStatus`)
- Modify: `api/internal/assistant/runner/status.go` (`ProbeStatus` takes an env)
- Modify: `api/cmd/assistant/main.go`
- Modify: `docker-compose.yml` (assistant service environment), `.env.template` (assistant block)
- Test: `api/internal/assistant/runner/manager_test.go`, `server_test.go`, `status_test.go`, `api/internal/assistant/client_test.go`

**Interfaces:**
- Produces (package `assistant`):
  - `const AuthSubscription = "subscription"`, `const AuthAPIKey = "api_key"`
  - `func ValidAuth(s string) bool`: true only for those two values
  - `TurnRequest.Auth string` with JSON tag `auth,omitempty`; `""` means subscription
  - `Status.APIKeySet bool` with JSON tag `api_key_set`
  - `var ErrAPIKeyMissing` in `client.go`, which `Client` returns for a 409 `api_key_missing`
- Produces (package `runner`):
  - `const APIKeyVar = "ASSISTANT_ANTHROPIC_API_KEY"`
  - `var ErrAPIKeyMissing = errors.New("the assistant is set to use an API key but ASSISTANT_ANTHROPIC_API_KEY is not set")`
  - `func SubscriptionEnv(base []string) []string`: `base` without any `ANTHROPIC_API_KEY=` or `ASSISTANT_ANTHROPIC_API_KEY=` entry, order kept
  - `func ProcessEnv(base []string, auth, key string) ([]string, error)`: `SubscriptionEnv(base)`, plus `ANTHROPIC_API_KEY=<key>` when `auth == assistant.AuthAPIKey`; key mode with `key == ""` returns `ErrAPIKeyMissing`
  - `Config.APIKey string`: the key, empty when none
  - `func ProbeStatus(ctx context.Context, claudePath string, env []string) assistant.Status`

- [ ] **Step 1: Write the failing tests**

`api/internal/assistant/auth_test.go`, `TestValidAuth`: `ValidAuth` is true for `"subscription"` and `"api_key"`, and false for `""`, `"API_KEY"`, `"key"` and `" api_key"`.

`api/internal/assistant/runner/auth_test.go`, `TestProcessEnv` (table):
- base `["PATH=/bin", "ANTHROPIC_API_KEY=sk-inherited", "ASSISTANT_ANTHROPIC_API_KEY=sk-config", "HOME=/h"]`
- auth `""` and auth `"subscription"`, key `"sk-config"` → `["PATH=/bin", "HOME=/h"]`, nil
- auth `"api_key"`, key `"sk-config"` → `["PATH=/bin", "HOME=/h", "ANTHROPIC_API_KEY=sk-config"]`, nil
- auth `"api_key"`, key `""` → `errors.Is(err, ErrAPIKeyMissing)`, and `err.Error()` contains no `sk-`

`TestSubscriptionEnv`: an entry merely starting with the name (`ANTHROPIC_API_KEY_X=1`) is kept, and the two exact names are dropped.

`manager_test.go`: extend `fakeClaude`'s `FAKE_CLAUDE_LOG` record with `"anthropic_api_key": os.Getenv("ANTHROPIC_API_KEY")` and `"has_config_var": os.Getenv("ASSISTANT_ANTHROPIC_API_KEY") != ""`, and have its `auth status` branch print `{"loggedIn": true, "authMethod": "api_key"}` (exit 0) when `ANTHROPIC_API_KEY` is set, before it reads `FAKE_AUTH_FILE`. Then `TestManager_ProcessEnvFollowsAuth` (table; `t.Setenv("ANTHROPIC_API_KEY", "sk-inherited")` and `t.Setenv("ASSISTANT_ANTHROPIC_API_KEY", "sk-config")`, so not parallel), with the harness config's `APIKey: "sk-config"`:
- `Auth: ""` → the logged start has `anthropic_api_key == ""` and `has_config_var == false`
- `Auth: "subscription"` → the same
- `Auth: "api_key"` → `anthropic_api_key == "sk-config"` and `has_config_var == false`

`TestManager_APIKeyMissing`: harness with `APIKey: ""`. `Send` with `Auth: "api_key"` and a Weaver key returns `errors.Is(err, ErrAPIKeyMissing)`, and `h.starts(t)` is empty.

`server_test.go`: `TestServer_TurnRejectsBadAuth`: POST a turn with `"auth":"key"` → 400 `{"error":"bad_auth"}`. `TestServer_TurnAPIKeyMissing`: a manager with no key, turn with `"auth":"api_key"` → 409 `{"error":"api_key_missing"}`. `TestServer_StatusReportsAPIKeySet`: `/v1/status` has `"api_key_set": true` with `Config.APIKey` set, `false` without it, and the body never contains the key's value.

`status_test.go`: `TestProbeStatus_IgnoresAPIKey`: with `FAKE_AUTH_FILE` pointing at `testdata/auth_status_signed_out.json`, `ProbeStatus(ctx, os.Args[0], SubscriptionEnv(append(os.Environ(), "GO_WANT_FAKE_CLAUDE=1", "ANTHROPIC_API_KEY=sk-x")))` returns `SignedIn == false`. Update the existing `ProbeStatus` calls to pass `os.Environ()` plus whatever they set today.

`client_test.go`: a 409 `{"error":"api_key_missing"}` from `SendTurn` gives `errors.Is(err, assistant.ErrAPIKeyMissing)`.

- [ ] **Step 2: Run the tests and see them fail**

Run: `loom job run -d "ADEVT-561 runner tests" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`
Expected: build failure (`undefined: ValidAuth`, `ProcessEnv`, `ErrAPIKeyMissing`, `Config.APIKey`, the wrong number of arguments to `ProbeStatus`).

- [ ] **Step 3: Implement**

- `api/internal/assistant/auth.go`: the two constants and `ValidAuth`, with a doc comment saying what each value means.
- `types.go`: `TurnRequest.Auth` (doc: which credential a process this turn starts uses; ignored by a running process) and `Status.APIKeySet` (doc: the runner has a key; says nothing about whether the key works).
- `client.go`: `ErrAPIKeyMissing = errors.New("the assistant is set to use an API key but the runner has none")` beside the other sentinels, and a `case "api_key_missing"` in the code switch.
- `runner/auth.go`: `APIKeyVar`, `ErrAPIKeyMissing`, `SubscriptionEnv`, `ProcessEnv`. Match a variable by `name + "="` prefix.
- `manager.go`: add `APIKey string` to `Config` (doc: from `ASSISTANT_ANTHROPIC_API_KEY`; a process started in key mode gets it as `ANTHROPIC_API_KEY`). In `start`, call `ProcessEnv(os.Environ(), req.Auth, m.cfg.APIKey)` first, before any directory is made, and return its error wrapped with `%w`. Assign the result to `cmd.Env` in place of `os.Environ()`.
- `server.go` `turn`: beside the model and effort checks, `req.Auth != "" && !assistant.ValidAuth(req.Auth)` → 400 `bad_auth`; in the `Send` error switch, `errors.Is(err, ErrAPIKeyMissing)` → 409 `api_key_missing`. `getStatus`: `st.APIKeySet = s.m.cfg.APIKey != ""`.
- `status.go`: `ProbeStatus` gains `env []string`, set as `cmd.Env` on both commands; update its doc comment to say the caller strips the key so `signed_in` describes the subscription.
- `cmd/assistant/main.go`: `APIKey: strings.TrimSpace(os.Getenv(runner.APIKeyVar))` in the `runner.Config`; the status closure passes `runner.SubscriptionEnv(os.Environ())`; the "assistant runner listening" log line gains `.Bool("api_key_set", apiKey != "")`, never the key.
- `docker-compose.yml`: under the `assistant` service's `environment`, `- ASSISTANT_ANTHROPIC_API_KEY=${ASSISTANT_ANTHROPIC_API_KEY:-}`. Update the comment above the service: sign Claude Code in, or set `ASSISTANT_ANTHROPIC_API_KEY`, or both, then pick one on the AI assistant card. Keep the rule that no claude.ai credential goes in `.env`.
- `.env.template`: in the AI assistant block, a commented `# ASSISTANT_ANTHROPIC_API_KEY=`, explained in two or three lines. It is an Anthropic API key from the Claude Console, read only by the assistant container (the API and worker load this file but never use it), and the card's "Use the API key" switch decides when chats use it.

- [ ] **Step 4: Run the tests and see them pass**

Run: `loom job run -d "ADEVT-561 runner tests" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... ./cmd/assistant/... -race -cover'`
Expected: `ok` for `internal/assistant` and `internal/assistant/runner`, each with coverage of 80% or more.

- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant/auth.go api/internal/assistant/auth_test.go api/internal/assistant/types.go \
  api/internal/assistant/client.go api/internal/assistant/client_test.go \
  api/internal/assistant/runner/auth.go api/internal/assistant/runner/auth_test.go \
  api/internal/assistant/runner/manager.go api/internal/assistant/runner/manager_test.go \
  api/internal/assistant/runner/server.go api/internal/assistant/runner/server_test.go \
  api/internal/assistant/runner/status.go api/internal/assistant/runner/status_test.go \
  api/cmd/assistant/main.go docker-compose.yml .env.template
git commit -m "[ADEVT-561] Runner: start claude on the subscription or ASSISTANT_ANTHROPIC_API_KEY, per turn request"
```

---

### Task 2: The API stores the switch and sends it

**Files:**
- Modify: `api/internal/model/system_setting.go` (constant)
- Modify: `api/internal/service/assistant.go` (errors, `assistantAuthSetting`, `authSetting`, `Send`, `runnerError`, `AssistantStatusView`, `Status`, `AssistantSettingStopsChats`)
- Modify: `api/internal/service/system_setting.go` (`Set` validation, beside the model-setting check)
- Modify: `api/cmd/server/main.go` (the `SetOnChange` hook)
- Modify: `web/src/i18n/*.json` (the two error keys, all ten files)
- Test: `api/internal/service/assistant_test.go`, `api/internal/handler/system_setting_test.go`

**Interfaces:**
- Consumes: `assistant.AuthSubscription`, `assistant.AuthAPIKey`, `assistant.ValidAuth`, `TurnRequest.Auth`, `Status.APIKeySet`, `assistant.ErrAPIKeyMissing` (Task 1).
- Produces:
  - `model.SettingAssistantAuth = "assistant_auth"`
  - `errAssistantAuthInvalid = model.NewKeyedError(model.ErrValidation, "assistant_auth_invalid", "assistant_auth must be subscription or api_key", nil)`
  - `errAssistantAPIKeyMissing = model.NewKeyedError(model.ErrConflict, "assistant_api_key_missing", "the assistant is set to use an API key, but the assistant container has none", nil)`
  - `func assistantAuthSetting(raw json.RawMessage) (string, error)`: decodes a JSON string accepted by `assistant.ValidAuth`, else `errAssistantAuthInvalid`
  - `func (s *AssistantService) authSetting(ctx context.Context) (string, error)`: `AuthSubscription` when `s.settings` is nil or the setting is unset (`model.ErrNotFound`); a wrapped error for a read failure or a stored value `assistantAuthSetting` refuses
  - `AssistantStatusView.AuthSetting string` (`json:"auth_setting,omitempty"`) and `AssistantStatusView.APIKeySet bool` (`json:"api_key_set"`)
  - `func AssistantSettingStopsChats(key string, value json.RawMessage) bool`

- [ ] **Step 1: Write the failing tests**

`system_setting_test.go`, `TestSystemSettingSetHandler_AssistantAuth`, shaped like `TestSystemSettingSetHandler_AssistantModelSettings` (stored on 200, nothing stored on refusal): `{"value":"subscription"}` → 200; `{"value":"api_key"}` → 200; `{"value":"API_KEY"}`, `{"value":""}`, `{"value":1}`, `{"value":null}` → 400 with `error_key` `assistant_auth_invalid`.

`assistant_test.go`:
- `TestAssistant_SendCarriesAuthSetting` (table): unset → the runner's turn has `Auth == "subscription"`; `"api_key"` → `"api_key"`; `"subscription"` → `"subscription"`. Check both a General chat and a temp chat.
- `TestAssistant_SendRefusesUnreadableAuth`: `e.settings.errs[model.SettingAssistantAuth] = errors.New("db down")` → `Send` returns an error, the fake runner received no turn, and no Weaver key was minted. A stored `"key"` behaves the same way.
- `TestAssistant_SendAPIKeyMissing`: the fake runner's `SendTurn` returns `assistant.ErrAPIKeyMissing` (add an error hook to the fake if it has none) → `errors.Is(err, errAssistantAPIKeyMissing)`, and the key minted for the turn is revoked.
- `TestAssistant_StatusReportsAuth`: unset → `AuthSetting == "subscription"`; `"api_key"` stored → `"api_key"`; the fake runner's status with `APIKeySet: true` → `APIKeySet == true`. With the runner unreachable, `AuthSetting` still shows.
- `TestAssistantSettingStopsChats` (table): `assistant_auth` with `"api_key"` and with `"subscription"` → true; `assistant_enabled` with `false` → true; with `true` → false; `assistant_model` with `"opus"` → false.

- [ ] **Step 2: Run the tests and see them fail**

Run: `loom job run -d "ADEVT-561 API tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/... ./internal/handler/... -race -run "Assistant"'`
Expected: build failure (`undefined: model.SettingAssistantAuth`, `AssistantSettingStopsChats`, `errAssistantAPIKeyMissing`).

- [ ] **Step 3: Implement**

- `model/system_setting.go`: `SettingAssistantAuth` beside the other assistant keys, doc: a JSON string, `"subscription"` (the default) or `"api_key"`, choosing the credential new `claude` processes use.
- `service/assistant.go`: the two errors in the matching `var` blocks (`errAssistantAuthInvalid` with the setting errors, `errAssistantAPIKeyMissing` with the runner errors); `assistantAuthSetting`; `authSetting`; in `Send`, set `req.Auth` from `authSetting` beside the model-settings lines, before any key is minted, returning its error; in `runnerError`, `errors.Is(err, assistant.ErrAPIKeyMissing)` → `errAssistantAPIKeyMissing`; in `Status`, set `AuthSetting` beside the model settings (before the runner call; on error, log a warning and leave it empty) and `APIKeySet` from the runner's status.
- `AssistantSettingStopsChats`: true for `model.SettingAssistantAuth` (any value) and for `model.SettingAssistantEnabled` whose value isn't JSON `true`. The doc comment says the change hook runs on `Set` only, so deleting `assistant_auth` (back to the subscription) stops nothing.
- `service/system_setting.go` `Set`: after the model-setting check, `if key == model.SettingAssistantAuth`, run `assistantAuthSetting(value)` and return its error.
- `cmd/server/main.go`: the `SetOnChange` hook returns early unless `service.AssistantSettingStopsChats(key, value)`. Keep the goroutine and timeout, and change the comment to cover both settings.
- `web/src/i18n/en.json` (and the nine other locale files, translated):
  - `"errors.assistant_auth_invalid": "Choose the subscription or the API key."`
  - `"errors.assistant_api_key_missing": "The assistant is set to use an API key, but the assistant container has none. Set ASSISTANT_ANTHROPIC_API_KEY, or switch back to the subscription."`

- [ ] **Step 4: Run the tests and see them pass**

Run: `loom job run -d "ADEVT-561 API tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/... ./internal/handler/... ./internal/model/... -race -cover'`
Expected: `ok` for each package, with coverage at or above what it was.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/system_setting.go api/internal/service/assistant.go api/internal/service/assistant_test.go \
  api/internal/service/system_setting.go api/internal/handler/system_setting_test.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-561] API: the assistant_auth setting picks the subscription or the API key; changing it stops running chats"
```

---

### Task 3: The card's switch

**Files:**
- Create: `web/src/utils/assistantAuth.ts`, `web/src/utils/assistantAuth.test.ts`
- Modify: `web/src/api/assistantTypes.ts` (`AssistantStatusView`)
- Modify: `web/src/components/assistant/AssistantCard.tsx`
- Modify: `web/src/i18n/*.json` (all ten files)

**Interfaces:**
- Consumes: `auth_setting` and `api_key_set` on `GET /api/v1/assistant/status`; the `assistant_auth` setting through `useSetSystemSetting` (Task 2).
- Produces:
  - `AssistantStatusView.auth_setting?: AssistantAuth` and `AssistantStatusView.api_key_set?: boolean`
  - `export type AssistantAuth = 'subscription' | 'api_key'`
  - `export const ASSISTANT_API_KEY_VAR = 'ASSISTANT_ANTHROPIC_API_KEY'`
  - `export function selectedAuth(st: Pick<AssistantStatusView, 'auth_setting'>): AssistantAuth`: the setting, `'subscription'` when absent
  - `export function apiKeyToggleEnabled(st: Pick<AssistantStatusView, 'auth_setting' | 'api_key_set'>): boolean`: a key is set, or key mode is on (so it can be switched off)
  - `export function authNotice(st: Pick<AssistantStatusView, 'reachable' | 'signed_in' | 'auth_setting' | 'api_key_set'>): 'sign_in' | 'key_missing' | null`: `'sign_in'` when reachable, on the subscription and signed out; `'key_missing'` when reachable, in key mode and with no key; else `null`

- [ ] **Step 1: Write the failing tests**

`assistantAuth.test.ts`:
- `selectedAuth({})` → `'subscription'`; `selectedAuth({ auth_setting: 'api_key' })` → `'api_key'`
- `apiKeyToggleEnabled`: no key and off → `false`; no key and `auth_setting: 'api_key'` → `true`; `api_key_set: true` and off → `true`
- `authNotice`: unreachable → `null` in every mode; subscription signed out → `'sign_in'`; subscription signed in → `null`; key mode with no key → `'key_missing'`, even when signed out; key mode with a key while signed out → `null`

- [ ] **Step 2: Run the tests and see them fail**

Run: `loom job run -d "ADEVT-561 web unit tests" -- nix develop -c sh -c 'cd web && (test -d node_modules || npm ci) && npx vitest run src/utils/assistantAuth.test.ts'`
Expected: FAIL, because `assistantAuth.ts` does not exist.

- [ ] **Step 3: Implement**

- `assistantTypes.ts`: the two fields, with doc comments (the `assistant_auth` setting, absent when unset; whether the runner has a key, which says nothing about whether it works).
- `assistantAuth.ts`: the type, the constant and the three functions.
- `AssistantCard.tsx`:
  - When reachable, a second badge after the sign-in badge: `assistant.apiKeySet` (green) when `api_key_set`, else `assistant.apiKeyNotSet` in a neutral colour `Badge` supports.
  - The sign-in command shows when `authNotice(st) === 'sign_in'` (it used to show whenever the runner was reachable and signed out). When `authNotice(st) === 'key_missing'`, show `assistant.apiKeySelectedMissing` in the amber text style the card uses for `notConfigured`, test id `assistant-key-missing`.
  - A new `AssistantAuthSetting({ st })` component in the same file, rendered before the two `AssistantModelSettings`. It has a `Toggle` labelled `t('assistant.useApiKey')`: on when `selectedAuth(st) === 'api_key'`, disabled when `!apiKeyToggleEnabled(st)` or while saving. A change saves `assistant_auth` as `'api_key'` or `'subscription'` through `useSetSystemSetting`, updating `STATUS_KEY` up front and invalidating it on settle, as `AssistantModelSettings.save` does. Under it, the hint `assistant.authHint`, then `assistant.apiKeyMissingHint` with `{ name: ASSISTANT_API_KEY_VAR }` when `!st.api_key_set`, or `assistant.apiKeyUnchecked` when in key mode with a key. A save error shows through `getLocalizedError(err, t, 'assistant.settingSaveFailed')` with test id `assistant-auth-error`.
  - Update the `AssistantCard` doc comment to mention the switch.
- `web/src/i18n/en.json`, and the nine other locale files translated:
  - `"assistant.useApiKey": "Use the API key"`
  - `"assistant.apiKeySet": "API key set"`
  - `"assistant.apiKeyNotSet": "No API key"`
  - `"assistant.authHint": "Off, chats run on the Claude subscription Claude Code is signed in to; on, on the Anthropic API key set on the assistant container. Switching stops running chats; each picks up on its next message."`
  - `"assistant.apiKeyMissingHint": "To use an API key, set {{name}} for the assistant container and restart it."`
  - `"assistant.apiKeyUnchecked": "Claude Code doesn't check the key until a chat uses it: a wrong key shows up on the first message."`
  - `"assistant.apiKeySelectedMissing": "The API key is selected but the assistant container has none: chats will be refused."`

- [ ] **Step 4: Run the tests and see them pass**

Run: `loom job run -d "ADEVT-561 web checks" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantAuth.test.ts src/i18n/i18n.test.ts && npm run lint && npm run typecheck'`
Expected: both suites pass; lint and typecheck report no errors.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/assistantAuth.ts web/src/utils/assistantAuth.test.ts web/src/api/assistantTypes.ts \
  web/src/components/assistant/AssistantCard.tsx web/src/i18n/*.json
git commit -m "[ADEVT-561] Web: a Use the API key switch on the AI assistant card, with the subscription and key states"
```

---

### Task 4: End to end, and the operator docs

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs` (status, turn record, `/__stub/live`)
- Modify: `test/e2e/lib/assistant.ts` (`StubTurn`, `stubLive`)
- Modify: `test/e2e/tests/admin/assistant.spec.ts`
- Modify: `MANUAL_INSTALL.md` (§10 AI assistant, step 3), `docs/ARCHITECTURE.md` (AI assistant section)

**Interfaces:**
- Consumes: the card's switch named "Use the API key" and the "API key set" badge (Task 3); `auth` on turn requests (Task 2).
- Produces: `StubTurn.auth: string` and `StubTurn.started: boolean`; `export async function stubLive(request: APIRequestContext): Promise<string[]>`, the IDs of conversations with a running process.

- [ ] **Step 1: Extend the stub and its helpers**

- `server.mjs`: `/v1/status` adds `api_key_set: true`. The turn `record` adds `auth: body.auth ?? ''` and `started` (true when this turn created `c.proc`). There is a new unauthenticated `GET /__stub/live`, beside `/__stub/turns`, returning the IDs of `convs` entries with a `proc`. Update the header comment listing the `/__stub` routes.
- `lib/assistant.ts`: `auth` (doc: the `assistant_auth` setting sent with the turn; `''` from an older API) and `started` on `StubTurn`, plus `stubLive`.

- [ ] **Step 2: Write the E2E test**

In `assistant.spec.ts`, add a `clearAuthSetting` helper (delete `assistant_auth`, as `clearModelSettings` does), call it in `afterAll`, and add:

```ts
test('the admin switches chats to the API key and back; each switch starts a fresh process on the new credential', async ({ page, request }) => {
  await clearAuthSetting(request);
  const seen = await freshChat(request);
  await page.goto('/admin/features');
  const card = page.getByTestId('assistant-card');
  await expect(card.getByText('API key set', { exact: true })).toBeVisible({ timeout: 10000 });
  const useKey = card.getByRole('switch', { name: 'Use the API key', exact: true });
  await expect(useKey).toHaveAttribute('aria-checked', 'false');
  await useKey.click();
  await expect(useKey).toHaveAttribute('aria-checked', 'true');

  let panel = await openPanel(page);
  await say(panel, 'on the key', 1);
  let turns = await adminTurns(request, seen);
  expect(turns[0]).toMatchObject({ auth: 'api_key', started: true });
  await page.getByTestId('assistant-toggle').click();
  await expect(panel).toBeHidden();

  await useKey.click();
  await expect(useKey).toHaveAttribute('aria-checked', 'false');
  await expect.poll(() => stubLive(request), { timeout: 10000 }).not.toContain(turns[0].conversation_id);

  panel = await openPanel(page);
  await say(panel, 'on the subscription', 2);
  turns = await adminTurns(request, seen);
  expect(turns[1]).toMatchObject({ auth: 'subscription', started: true });
});
```

Check `say`'s third argument against its other callers and adjust the counts if it means something else.

- [ ] **Step 3: Update the operator docs**

- `MANUAL_INSTALL.md` §10, step 3: sign Claude Code in (as now), **or** set `ASSISTANT_ANTHROPIC_API_KEY` in `.env` (an Anthropic API key from the Claude Console, passed to the assistant container only, then `docker compose up -d assistant`), **or** both. Step 4 adds that the card's **Use the API key** switch picks which one chats use, that switching stops running chats, and that Claude Code doesn't check a key until a chat uses it. Keep the rule against a claude.ai credential (such as `CLAUDE_CODE_OAUTH_TOKEN`) in `.env`, and say why the API key is different: it is not a claude.ai credential, the api and worker load it but never use it, and Anthropic's terms allow an API key where they forbid a third party handling a claude.ai login.
- `docs/ARCHITECTURE.md`, AI assistant section: where it says the assistant is signed in to the operator's Claude account and Weaver never holds the credential, add that `assistant_auth` can switch new processes to `ASSISTANT_ANTHROPIC_API_KEY`, which the runner passes to `claude` as `ANTHROPIC_API_KEY` in key mode only, and that Weaver's database never holds either credential.
- `grep -rn "claude auth login" README.md MANUAL_INSTALL.md docs/ARCHITECTURE.md` and fix any other line that now reads as if the login were the only way.

- [ ] **Step 4: Run the gates**

Run: `loom job run -d "ADEVT-561 make test" -- nix develop -c make test`
Expected: `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci` all pass.

Run: `loom job run -d "ADEVT-561 E2E" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
Expected: the suite passes, including `the admin switches chats to the API key and back…`. If uploads or Postgres fail with 500s, check whether `/tb` is full (Silo refuses writes) before suspecting the change.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/stubs/assistant/server.mjs test/e2e/lib/assistant.ts test/e2e/tests/admin/assistant.spec.ts \
  MANUAL_INSTALL.md docs/ARCHITECTURE.md
git commit -m "[ADEVT-561] E2E and docs: switching the assistant between the subscription and the API key"
```

## To check by hand (needs a real key; not a gate)

Start a chat on the subscription, flip to the key and send another message in the same chat, then flip back. Each message should be answered, the resume working across credentials. If the API rejects the earlier turns, record it on ADEVT-561: New chat is the way out.
