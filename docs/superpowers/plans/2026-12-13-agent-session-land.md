# Agent Session Land Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Relay loom's `POST /sessions/{id}/land` through Weaver's API and add a Land button to the Agents workspace's Changes tab that shows the outcome or loom's refusal.

**Architecture:** A new `Client.Land` in `api/internal/loom` with its own 45 s timeout, an `AgentSessionService.Land` that maps loom's errors without ever ending the row, and a `POST …/agent-session/land` handler. On the web, a page-level hook holds each agent's land state (running, last outcome) so it outlives the side panel's remounts; `AgentChanges` draws the button, a confirm dialog and the outcome line. The reviewed `head` is sent only when loom's diff carried one.

**Tech Stack:** Go (chi, `httptest`), React + TanStack Query + i18next, Vitest (no DOM), Playwright against the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-13-agent-session-land-design.md`

## Global Constraints

- Commit by path, message prefixed `[ADEVT-687]`, **no `Co-Authored-By` trailer** (`.githooks/commit-msg` rejects it).
- Edit only under this worktree. Run Go, Node and npm through the pinned toolchain. On this machine that is `nix develop -c <cmd>`, and anything that compiles or tests goes through `loom job run -d "<what>" --mem <GB> -- nix develop -c sh -c '<cmd>'` in the foreground (`--mem 3` for Go package tests, `--mem 4` for web and E2E). The commands below are the inner `<cmd>`.
- `web/node_modules` is absent in this worktree: run `cd web && npm ci` once before the first web command.
- A `head` is valid only as 40 or 64 lowercase hex characters: `^([0-9a-f]{40}|[0-9a-f]{64})$`, in Go and in TypeScript.
- `head` reaches loom only when the diff on screen carried a valid one. Loom's decoder rejects unknown fields.
- A loom 404 on the land never ends the session's row: `Land` does not use `relayError`.
- Loom's refusal text is shown as loom wrote it, through `errors.loom_rejected` (`getLocalizedError`).
- New error keys: `agent_land_unavailable`, `agent_land_unconfirmed`. Every new `en.json` key goes in all eight other locale files (`ar de es fr ja ko pt zh`), translated, with its `{{placeholders}}` kept.
- Every web request and query key takes the item's real namespace through `paneNamespace` (`web/src/utils/agentDock.ts`).
- No `title` attribute tooltips, no toast, no `window.confirm`, no `@/api/client` import in a module a Vitest suite imports.

## Review Focus

Each line is pinned by a test in the task named.

1. **A land settles while another agent is shown, or after the Changes body remounted.** The outcome is stored under its own agent and shows on return. Task 3 (`landSettled` keeps other agents' states) and Task 5 (the outcome survives a widen).
2. **Loom's diff carries a `head` Weaver can't send** (uppercase, abbreviated, empty). It counts as none: the dialog says unchecked and no body is sent. Task 3 (`reviewedHead`) and Task 2 (the handler's 400 table).
3. **An empty, `{}` or `{"head":""}` body, and a `null` or array body.** The first three land without the check; the last two are 400 and loom is never called. Task 2.
4. **An item of another namespace.** The land goes to that namespace's path, not the active one's. Task 5 (a case in `agents-workspace-namespace.spec.ts`).
5. **A second Land while the first runs** (a double click, or the dialog reopened). The button is disabled and the hook starts nothing. Task 3 (`landStarted` returns the same record when running) and Task 5 (the button is disabled during a delayed land).

---

### Task 1: `Client.Land` in the loom client

**Files:**
- Modify: `api/internal/loom/client.go`
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces: `const LandTimeout = 45 * time.Second`; `func (c *Client) Land(ctx context.Context, id int64, head string) (json.RawMessage, error)`.

- [ ] **Step 1: Write the failing tests** in `client_test.go`, beside `TestDiff`, using that file's existing `httptest` server pattern:

  - `TestLand_PostsTheHeadAndRelaysTheAnswer`: the server records method, path, `Content-Type` and body, and answers `{"base":"main","head":"<40 hex>","already":false,"notices":null}`. `Land(ctx, 7, "<40 hex>")` sends `POST /api/v1/sessions/7/land` with body `{"head":"<40 hex>"}` and returns the answer's bytes unchanged.
  - `TestLand_WithoutAHeadSendsNoBody`: `Land(ctx, 7, "")` sends a zero-length body and no `Content-Type`.
  - `TestLand_MapsLoomsStatuses`, a table: 409 `{"error":"land x: the worktree has 2 uncommitted files"}` is a `*RejectedError` with `Status 409` and that message; 404 is `ErrNotFound`; 503 and 500 are `ErrUnreachable` and not `ErrNotSent`; 401 is `ErrUnauthorized`; a 200 with body `{"base":` is `ErrInvalidBody`.
  - `TestLand_UsesItsOwnTimeout`: `New("http://x", "t").landHTTP.Timeout == LandTimeout`, and `LandTimeout > 30*time.Second`.

- [ ] **Step 2: Run them and see them fail**

  Run: `cd api && go test ./internal/loom/ -run 'TestLand' -race`
  Expected: build failure, `c.Land undefined`.

- [ ] **Step 3: Implement.** Add `LandTimeout` to the timeout constants with a comment that loom answers a token 503 once a land has run 30 s. Add `landHTTP *http.Client` to `Client`, set in `New`. `Land` calls `c.do(ctx, c.landHTTP, http.MethodPost, sessionPath(id, "/land"), nil, body)` with `body` nil for an empty `head` and `json.Marshal(struct{Head string `json:"head"`}{head})` otherwise, passes no `callOption` (a 503 stays `ErrUnreachable`), and returns `ErrInvalidBody` wrapped as `Diff` does when the 2xx body is not valid JSON. Doc comment: what it answers, that a repeat answers `already: true`, and that `head` is sent only to a loom whose diff answered one.

- [ ] **Step 4: Run the package's tests**

  Run: `cd api && go test ./internal/loom/ -race`
  Expected: `ok`.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/loom/client.go api/internal/loom/client_test.go
  git commit -m "[ADEVT-687] loom client: Land, with its own 45 s timeout" -- api/internal/loom/client.go api/internal/loom/client_test.go
  ```

---

### Task 2: The API route `POST …/agent-session/land`

**Files:**
- Modify: `api/internal/service/agent_session.go` (the `LoomClient` interface, the error constructors, `Land` after `Diff`)
- Modify: `api/internal/service/agent_session_test.go` (`asFakeLoom` gains `Land`)
- Modify: `api/internal/handler/agent_session.go` (`Land` after `Diff`)
- Modify: `api/cmd/server/main.go` (the route, after `/diff`)
- Modify: `web/src/i18n/*.json` (two `errors.*` keys, nine files)
- Modify: `docs/ARCHITECTURE.md` (the relay's entry)
- Test: `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: `loom.Client.Land` (Task 1).
- Produces: the route; `LoomClient.Land(ctx context.Context, id int64, head string) (json.RawMessage, error)`; `func (s *AgentSessionService) Land(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, head string) (json.RawMessage, error)`; `func (h *AgentSessionHandler) Land(w http.ResponseWriter, r *http.Request)`; the error keys `agent_land_unavailable` (404) and `agent_land_unconfirmed` (503).

- [ ] **Step 1: Extend the test fake and router.** In `agent_session_test.go`, `ashLoom` gains `landRaw string`, `landErr error` and `landHeads []string`; its `Land` appends `head` to `landHeads`, then returns `landErr` or `json.RawMessage(landRaw)`. `serve` gains `r.Post("/land", e.h.Land)` after `/diff`.

- [ ] **Step 2: Write the failing handler tests**, after the diff tests. `const ashLanded = `{"base":"main","head":"0123456789abcdef0123456789abcdef01234567","already":false,"notices":null}``, `const ashHead = "0123456789abcdef0123456789abcdef01234567"`.

  - `TestAgentSessionHandler_Land`: before a start, a member's `POST ashBase+"/land"` is 404 `agent_session_not_found`. After `e.startAgent(t)` with `e.loom.landRaw = ashLanded`: a member's land with body `{"head":"<ashHead>"}` is 200, `data` decodes to `base "main"`, `head ashHead`, `already false`, and `e.loom.landHeads` is `[ashHead]`. A land with an empty body, with `{}` and with `{"head":""}` each add `""` to `landHeads` and answer 200. A 64-hex head is accepted. A viewer is 403 and a user with no role is refused as `/send` refuses them (compare the codes), and neither adds to `landHeads`.
  - `TestAgentSessionHandler_Land_BadBody`, a table, each 400 with `landHeads` empty: `{"head":"abc123"}`, `{"head":"0123456789ABCDEF0123456789ABCDEF01234567"}`, `{"head":5}`, `null`, `[]`, `"x"`, `{"head":`.
  - `TestAgentSessionHandler_Land_LoomErrors`, a table of `landErr` to status and key: `&loom.RejectedError{Status: 409, Message: "land x: the branch is behind main: merge main into the session first"}` is 409 `loom_rejected` and the body holds the message; `loom.ErrUnreachable` is 503 `agent_land_unconfirmed`; `fmt.Errorf("%w: POST /sessions/1/land", loom.ErrInvalidBody)` is 503 `agent_land_unconfirmed`; `loom.ErrNotSent` is 503 `loom_unreachable`; `loom.ErrUnauthorized` answers what `/turns` answers for it (as `TestAgentSessionHandler_Diff_LoomErrors` does).
  - `TestAgentSessionHandler_Land_Loom404LeavesTheSessionLive`: with `landErr = loom.ErrNotFound`, the land is 404 `agent_land_unavailable`, `e.onlyRow(t).EndedAt` is nil, and a following `GET /` shows `ended_at` null (as the diff's test of the same name does).
  - `TestAgentSessionHandler_Land_ClosingSessionRefused`: after a member's `POST /close`, a land is 409 `agent_session_closing` and `landHeads` is empty.

- [ ] **Step 3: Run them and see them fail**

  Run: `cd api && go test ./internal/handler/ -run 'TestAgentSessionHandler_Land' -race`
  Expected: build failure, `e.h.Land undefined`.

- [ ] **Step 4: Implement the service.** Add `Land` to the `LoomClient` interface and to `asFakeLoom` (returning `nil, nil`). Add beside `errAgentDiffUnavailable`:

  ```go
  // errAgentLandUnavailable is loom answering 404 to the land.
  func errAgentLandUnavailable() error {
  	return model.NewKeyedError(model.ErrNotFound, "agent_land_unavailable", "loom can't land this session", nil)
  }

  // errAgentLandUnconfirmed is a land loom may have received and never
  // answered: a repeat is safe, since a landed branch answers already.
  func errAgentLandUnconfirmed() error {
  	return model.NewKeyedError(model.ErrUnavailable, "agent_land_unconfirmed", "loom didn't confirm the land; try again, a repeat is safe", nil)
  }
  ```

  `AgentSessionService.Land` resolves the row with `s.active(…, agentWriteRoles)`, refuses a `row.Closing()` session with `errAgentSessionClosing()`, calls `s.loom.Land(ctx, *row.LoomSessionID, head)` and maps the error in this order: `loom.ErrNotFound` to `errAgentLandUnavailable()`; `loom.ErrNotSent` to `loomError(err)`; `loom.ErrUnreachable` or `loom.ErrInvalidBody` to `errAgentLandUnconfirmed()`; anything else to `loomError(err)`. Its doc comment says why it never ends the row (Diff's reason) and why `ErrNotSent` is checked first (it wraps `ErrUnreachable`).

- [ ] **Step 5: Implement the handler and the route.** `AgentSessionHandler.Land` reads the body through `http.MaxBytesReader(w, r.Body, agentRelayMaxBody)`. A body that is empty after `bytes.TrimSpace` is a land with no head. Otherwise its first byte must be `{` and it must decode into `struct{ Head string `json:"head"` }`, and a non-empty `Head` must match a package-level `landHeadPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)`; any failure is `writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")`. It answers `writeData(w, http.StatusOK, raw)` and sends errors through `handleAgentSessionError(w, r, err, "failed to land agent session")`. In `main.go` add `r.Post("/land", agentSessions.Land)` after the `/diff` line.

- [ ] **Step 6: Add the error keys to every locale.** In `web/src/i18n/en.json`, after `errors.agent_diff_unavailable`:

  ```json
  "errors.agent_land_unavailable": "Loom can't land this session.",
  "errors.agent_land_unconfirmed": "Loom didn't confirm the land. Try again: a repeat is safe.",
  ```

  Add both, translated, at the same place in the eight other locale files.

- [ ] **Step 7: Update `docs/ARCHITECTURE.md`.** After the `…/agent-session/diff` bullet add one for `…/agent-session/land` (`AgentSessionHandler.Land`): it relays loom's `POST /sessions/{id}/land` and answers `{base, head, already, notices}` unchanged; the optional `{"head"}` and when the web sends it; the 45 s `loom.LandTimeout`; a 404 is `agent_land_unavailable` and never ends the row; an answer that never arrived is `agent_land_unconfirmed`; nothing is stored. Change the `loom.sync` bullet's "Every relay but the mockup and the diff ends the row at once on a 404" to name the land too.

- [ ] **Step 8: Run the tests**

  Run: `cd api && go test ./internal/handler/ ./internal/service/ ./internal/loom/ -race && go vet ./cmd/server/`
  Expected: `ok` for the three packages, no vet output.
  Run: `cd web && npx vitest run src/i18n/i18n.test.ts`
  Expected: the `i18n completeness` suite passes.
  Run: `cd tools && go run ./claudemd -root ..`
  Expected: no findings.

- [ ] **Step 9: Commit**

  ```bash
  git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go web/src/i18n docs/ARCHITECTURE.md
  git commit -m "[ADEVT-687] API: relay a session's land to loom" -- api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go web/src/i18n docs/ARCHITECTURE.md
  ```

---

### Task 3: Web: the land request, its pure rules and the page-level state

**Files:**
- Modify: `web/src/api/loomTypes.ts` (`Patch.head`, `Notice`, `Landed`)
- Modify: `web/src/api/agentSessions.ts` (`landAgentSession`)
- Create: `web/src/utils/agentLand.ts`, `web/src/utils/agentLand.test.ts`
- Create: `web/src/hooks/useAgentLand.ts`
- Create: `web/src/hooks/useAgentCanManage.ts`
- Modify: `web/src/components/agent/AgentSessionPane.tsx` (use `useAgentCanManage`)
- Modify: `web/src/utils/agentPanel.ts`, `web/src/utils/agentPanel.test.ts` (`PanelFacts.closing`)

**Interfaces:**
- Consumes: the route of Task 2.
- Produces:

  ```ts
  // loomTypes.ts
  export interface Notice { text: string; error: boolean; at: string }
  export interface Landed { base: string; head: string; already: boolean; notices: Notice[] | null }
  // Patch gains: head?: string  (absent from a loom older than the reviewed-head guard, ADEVT-913)

  // agentSessions.ts: posts {head} when head is set, no body otherwise
  export async function landAgentSession(projectKey: string, itemNumber: number, head: string | null, namespace?: string): Promise<Landed>

  // utils/agentLand.ts (imports types only; never @/api/client)
  export type LandOutcome =
    | { kind: 'landed' | 'already'; base: string; head: string; notices: Notice[] }
    | { kind: 'failed'; error: unknown }
  export interface LandState { running: boolean; outcome: LandOutcome | null }
  export const NO_LAND: LandState
  export function reviewedHead(patch: Patch | null | undefined): string | null
  export function landOutcome(landed: Landed): LandOutcome
  export function landStarted(states: Record<string, LandState>, itemKey: string): Record<string, LandState>
  export function landSettled(states: Record<string, LandState>, itemKey: string, outcome: LandOutcome): Record<string, LandState>
  export function landOffered(facts: { files: number; closing: boolean; canManage: boolean; roleKnown: boolean }): boolean

  // hooks/useAgentLand.ts
  export interface AgentLand { stateOf(itemKey: string | null): LandState; land(item: DockItem, itemKey: string, head: string | null): Promise<void> }
  export function useAgentLand(): AgentLand

  // hooks/useAgentCanManage.ts
  export function useAgentCanManage(projectKey: string, namespace?: string): { canManage: boolean; roleKnown: boolean }

  // utils/agentPanel.ts: PanelFacts gains closing: boolean
  ```

- [ ] **Step 1: Write the failing unit tests** in `agentLand.test.ts`:

  - `reviewedHead`: a 40-hex and a 64-hex lowercase head are returned; `undefined`, a patch with no `head`, `''`, an uppercase 40-hex, a 7-character and a 41-character head are `null`.
  - `landOutcome`: `already: false` is `kind: 'landed'`, `already: true` is `kind: 'already'`; `notices: null` becomes `[]`; base and head pass through.
  - `landStarted`: `{}` becomes `{a: {running: true, outcome: null}}`; a previous outcome for `a` is cleared; `b`'s state is untouched; when `a` is already running it returns **the same object** (`toBe`).
  - `landSettled`: sets `a` to `{running: false, outcome}` and leaves `b` (running, or holding an outcome) as it was.
  - `landOffered`: true only for `files > 0`, `closing: false`, `canManage: true`, `roleKnown: true`; false when any one differs.

  In `agentPanel.test.ts`: `panelFacts` answers `closing: false` for no held view, an ended session and a live session with no close requested, and `closing: true` for a live session with `close_requested_at` set. Add `closing: false` to the existing `toEqual` expectations.

- [ ] **Step 2: Run them and see them fail**

  Run: `cd web && npx vitest run src/utils/agentLand.test.ts src/utils/agentPanel.test.ts`
  Expected: FAIL, `agentLand` not found and `closing` missing.

- [ ] **Step 3: Implement `agentLand.ts`, the types, `landAgentSession` and `PanelFacts.closing`** (`isClosing(held.view.session)` from `utils/agentSession`). `NO_LAND` is `{ running: false, outcome: null }`, frozen.

- [ ] **Step 4: Implement `useAgentCanManage`.** Move the role rule out of `AgentSessionPane` (its `globalAdmin`, `myRole`, `canManage` and `roleKnown` lines, with their comment) into the hook, which reads `useAuth` and `useMembers(projectKey, namespace)`; the pane calls the hook and behaves as before.

- [ ] **Step 5: Implement `useAgentLand`.** State is `Record<string, LandState>` in `useState`, kept for the hook's life and never reset. `land` returns at once when that agent is already running; otherwise it applies `landStarted`, calls `landAgentSession` with `paneNamespace(item.namespace, activeNamespace?.slug)`, and applies `landSettled` with `landOutcome(landed)` or `{ kind: 'failed', error }`. After a success it invalidates `agentSessionQueryKey(item.projectKey, item.itemNumber, ns)`. After a failure the API answered with 409 it refetches the diff: `queryClient.refetchQueries({ queryKey: agentDiffQueryKey(item.projectKey, item.itemNumber, ns), exact: true })`. It never throws. `stateOf(null)` and an unknown key are `NO_LAND`. Its doc comment says why it is not a `useMutation`: several agents can land at once, and the state must outlive every component under the page.

- [ ] **Step 6: Run the tests, lint and typecheck**

  Run: `cd web && npx vitest run src/utils/agentLand.test.ts src/utils/agentPanel.test.ts && npm run lint && npm run typecheck`
  Expected: all pass.

- [ ] **Step 7: Commit**

  ```bash
  git add web/src/api/loomTypes.ts web/src/api/agentSessions.ts web/src/utils/agentLand.ts web/src/utils/agentLand.test.ts web/src/hooks/useAgentLand.ts web/src/hooks/useAgentCanManage.ts web/src/components/agent/AgentSessionPane.tsx web/src/utils/agentPanel.ts web/src/utils/agentPanel.test.ts
  git commit -m "[ADEVT-687] web: the land request, its rules and the page's land state" -- web/src/api/loomTypes.ts web/src/api/agentSessions.ts web/src/utils/agentLand.ts web/src/utils/agentLand.test.ts web/src/hooks/useAgentLand.ts web/src/hooks/useAgentCanManage.ts web/src/components/agent/AgentSessionPane.tsx web/src/utils/agentPanel.ts web/src/utils/agentPanel.test.ts
  ```

---

### Task 4: Web: the Land button, the confirm dialog and the outcome line

**Files:**
- Create: `web/src/components/agent/LandAgentModal.tsx`
- Create: `web/src/components/agent/AgentLandOutcome.tsx`
- Modify: `web/src/components/agent/AgentChanges.tsx`
- Modify: `web/src/components/agent/AgentSidePanel.tsx` (pass the land props through)
- Modify: `web/src/pages/AgentWorkspacePage.tsx` (`useAgentLand`, both `AgentSidePanel` mounts)
- Modify: `web/src/i18n/*.json` (the `agentLand.*` keys, nine files)

**Interfaces:**
- Consumes: everything Task 3 produces.
- Produces (E2E in Task 5 finds these): a button named `Land` in the Changes tab; a dialog titled `Land this branch?` with `Cancel` and `Land`; the outcome line as `role="status"` on success and `role="alert"` on failure.

- [ ] **Step 1: Add the strings** to `en.json` after the `agentChanges.*` keys, and translated to the eight other locales:

  ```json
  "agentLand.button": "Land",
  "agentLand.title": "Land this branch?",
  "agentLand.body": "This fast-forwards the local base branch to the session's branch, in the repository on loom's machine. Nothing is pushed.",
  "agentLand.checked": "Only the commit you reviewed, {{head}}, lands. If the branch has moved since, loom refuses.",
  "agentLand.unchecked": "This loom can't check that the branch is as you reviewed it, so a commit the agent made since lands too.",
  "agentLand.running": "Landing… This can take up to a minute.",
  "agentLand.landed": "Landed on {{base}} at {{head}}. Nothing was pushed.",
  "agentLand.already": "Already on {{base}} ({{head}}).",
  "agentLand.failed": "Couldn't land the branch.",
  ```

- [ ] **Step 2: `LandAgentModal`.** Props `{ head: string | null; running: boolean; onConfirm: () => void; onClose: () => void }`. A `Modal` titled `agentLand.title`: `agentLand.body`; then `agentLand.checked` with `head: shortBase(head)` when `head` is set, else `agentLand.unchecked` in the `ATTENTION` style; `agentLand.running` while `running`; `Cancel` (`common.cancel`, secondary) and `Land` (`agentLand.button`, the default variant, disabled while `running`). `onClose` works while running.

- [ ] **Step 3: `AgentLandOutcome`.** Props `{ outcome: LandOutcome }`. For `landed` and `already`: a `role="status"` block with a green lucide `Check` (`aria-hidden`) and `agentLand.landed` or `agentLand.already` with `base` and `head: shortBase(head)`, then each notice's `text` as a text child in its own `<p className="whitespace-pre-wrap break-words text-xs …">`, `ERROR_TEXT` when `error` is set and `MUTED` otherwise. For `failed`: `<p role="alert">` in `ERROR_TEXT` with `getLocalizedError(outcome.error, t, 'agentLand.failed')`.

- [ ] **Step 4: Wire `AgentChanges`.** New props: `closing: boolean`, `land: LandState`, `onLand: (head: string | null) => Promise<void>`. It calls `useAgentCanManage(item.projectKey, ns)` and holds `confirm: { head: string | null } | null` in state.
  - The outcome (`land.outcome`) is drawn first in the loaded body, above the refresh error and outside the `files.length === 0` branch, so an empty diff shows it too.
  - The summary line gains, at its right (`ml-auto`), a `Button` (`size="sm"`) named `agentLand.button`, drawn when `landOffered({ files: files.length, closing, canManage, roleKnown })` and disabled while `land.running`. Its click sets `confirm` to `{ head: reviewedHead(data) }`: the head of the diff on screen at that moment.
  - While `confirm` is set it renders `LandAgentModal` with `head={confirm.head}`, `running={land.running}`. Confirming awaits `onLand(confirm.head)` and then clears `confirm`; closing clears it at once.

- [ ] **Step 5: Pass the props down.** `AgentSidePanel` takes `land: LandState` and `onLand: (head: string | null) => Promise<void>` and gives `AgentChanges` those and `closing={facts.closing}`. `AgentWorkspacePage` calls `useAgentLand()` once and gives both `AgentSidePanel` mounts `land={agentLand.stateOf(itemKey)}` and `onLand={(head) => agentLand.land(shown, itemKey, head)}`.

- [ ] **Step 6: Run lint, typecheck, the unit suites and the build**

  Run: `cd web && npm run lint && npx vitest run && npm run build`
  Expected: all pass (the `i18n completeness` suite covers the new keys).

- [ ] **Step 7: Commit**

  ```bash
  git add web/src/components/agent/LandAgentModal.tsx web/src/components/agent/AgentLandOutcome.tsx web/src/components/agent/AgentChanges.tsx web/src/components/agent/AgentSidePanel.tsx web/src/pages/AgentWorkspacePage.tsx web/src/i18n
  git commit -m "[ADEVT-687] web: a Land button, its confirm dialog and outcome line on the Changes tab" -- web/src/components/agent/LandAgentModal.tsx web/src/components/agent/AgentLandOutcome.tsx web/src/components/agent/AgentChanges.tsx web/src/components/agent/AgentSidePanel.tsx web/src/pages/AgentWorkspacePage.tsx web/src/i18n
  ```

---

### Task 5: E2E: the stub's land route and the spec

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`
- Modify: `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/agents-workspace-land.spec.ts`
- Modify: `test/e2e/tests/workitems/agents-workspace-namespace.spec.ts` (one case)

**Interfaces:**
- Consumes: the UI names of Task 4.
- Produces, in `lib/loom.ts`:

  ```ts
  export const STUB_HEAD = 'fedcba9876543210fedcba9876543210fedcba98'
  // setStubDiff's patch gains head?: string
  export async function setStubLand(request: APIRequestContext, id: number, land: { refuse?: string; base?: string; delay_ms?: number; notices?: { text: string; error: boolean; at: string }[] }): Promise<void>
  export async function stubLandCalls(request: APIRequestContext, id: number): Promise<{ head: string | null }[]>
  ```

- [ ] **Step 1: The stub.** In `server.mjs`:
  - `stubDiff` stores `head` when the body's is a string, and `diffPage` answers it only then (`{base, head, files}`); without one the answer is as today.
  - `PUT /__stub/sessions/{id}/land` (no auth) stores `{refuse, base, delay_ms, notices}`; `GET` on the same path answers `{calls: [{head}]}`, every land the session received, in order.
  - `POST /api/v1/sessions/{id}/land`, in this order: a body with a `head` while the session's diff has none is 400 `{"error": "invalid body: unknown field \"head\""}` and is not recorded; the call is recorded (`head` or `null`); after `delay_ms`; a stored `refuse` is 409 `{"error": refuse}`; a `head` that differs from the diff's is 409 `{"error": "land <title>: the branch moved since it was reviewed"}`; otherwise 200 `{base: <stored base or "main">, head: <the diff's head or STUB_HEAD>, already: <true from the second success on>, notices: <stored or null>}`.
  - The header comment documents the three routes and the diff's `head`.

- [ ] **Step 2: The helpers** in `lib/loom.ts`, as in Interfaces, modelled on `setStubDiff`.

- [ ] **Step 3: Write the spec** `agents-workspace-land.spec.ts`, set up as `agents-workspace-changes.spec.ts` is (`setUpAgentItem`, `startAgentAndWait`, `loomSessionId`, `setStubDiff` with one file, the workspace page, the Changes tab). Cases:

  1. **A guarded land.** The diff carries `head: STUB_HEAD`; the stub's land has a notice `{text: 'post-merge: rebuilt\nthe index', error: false}`. Click `Land`: the dialog names `fedcba9` and has no "can't check" line. Confirm: the dialog closes, a `status` reads `Landed on main at fedcba9. Nothing was pushed.`, the notice's text shows, and `stubLandCalls` is `[{head: STUB_HEAD}]`. A second Land reads `Already on main (fedcba9).`
  2. **A refusal.** `setStubLand` with `refuse: 'land x: the worktree has 2 uncommitted files: commit or push them first'`. After confirming, an `alert` contains that text, and a `GET …/agent-session/diff` follows the land's response (`page.waitForResponse` armed before the confirm).
  3. **An unguarded land.** The diff has no `head`: the dialog shows the "can't check" line, the land succeeds, and `stubLandCalls` is `[{head: null}]`.
  4. **A viewer** opening the same agent's Changes tab sees the files and no `Land` button. Follow how `agents-workspace-changes.spec.ts` or `agents-workspace.spec.ts` signs a second user in.
  5. **The outcome outlives the body, and a running land locks the button.** `setStubLand` with `delay_ms: 1500`: confirm, dismiss the dialog with Escape while it runs; the `Land` button is disabled; widen the panel (the body remounts); the `status` appears and stays.

- [ ] **Step 4: The other-namespace case.** In `agents-workspace-namespace.spec.ts`, with that spec's existing setup for an agent of a non-active namespace: give its session a diff, land it, and assert the `POST` went to `/api/v1/<that namespace's segment>/projects/…/agent-session/land` and the `status` line shows.

- [ ] **Step 5: Run the two specs in the Docker stack**, following `docs/claude/e2e-one-spec-docker.md` with the compose project `weaver-e2e-adevt687` (as one `loom job run --mem 4`; the build takes a few minutes). Read `test/e2e/CLAUDE.md` first.

  Run (after the guide's build, up, `setup` and `chromium-setup` steps): `$R --project=chromium --no-deps tests/workitems/agents-workspace-land.spec.ts tests/workitems/agents-workspace-namespace.spec.ts tests/workitems/agents-workspace-changes.spec.ts`
  Expected: every test passes. Then the guide's `down -v --rmi local --remove-orphans`.

- [ ] **Step 6: Commit**

  ```bash
  git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agents-workspace-land.spec.ts test/e2e/tests/workitems/agents-workspace-namespace.spec.ts
  git commit -m "[ADEVT-687] E2E: land a session from the Changes tab, against the loom stub" -- test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agents-workspace-land.spec.ts test/e2e/tests/workitems/agents-workspace-namespace.spec.ts
  ```

---

## Final verification

- [ ] `make test` (`loom job run --mem 4`, with `GOFLAGS=-p=2`): `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci` pass, and the `handler`, `service` and `loom` packages stay at 80%+ coverage.
- [ ] `make test-e2e` (`loom job run --lock weaver-e2e --mem 4`): the full suite passes.
- [ ] Ask whether a fact from this work belongs in `docs/claude/` (root `CLAUDE.md`, "Updating docs/claude/"); write it and list it in `docs/claude/INDEX.md` if so.
- [ ] Comment on ADEVT-687 with the summary, the branch and the reviewed-head decision (B; loom's half is ADEVT-913).
