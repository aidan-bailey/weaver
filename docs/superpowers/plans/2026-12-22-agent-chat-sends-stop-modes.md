# Agent chat: sent at once, Stop and three send modes: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In the loom agent's chat, a sent message shows at once, a turn can be stopped, and a message can be sent in three modes while the agent works (ADEVT-610 and ADEVT-617, batch 1 of ADEVT-608).

**Architecture:** The API's `send` route takes a `mode` and answers loom's message id; three new routes relay loom's interrupt and cancel and compose "send now". The web draws waiting messages from loom's `undelivered` list, and from a small browser record for the gaps loom doesn't cover. The Send menu, Stop and the waiting rows are built in the shared message box (`web/src/components/chat/`) so the assistant panel reuses them later.

**Tech Stack:** Go (chi, `httptest`), React + TanStack Query + i18next, Vitest (no DOM), Playwright against `test/e2e/stubs/loom/server.mjs`.

**Spec:** `docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md`. Read it before a task; where this plan is silent, the spec decides.

## Global Constraints

- **Edit only under** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-608-dock-chats-immedia_18f38a390dec4d5b`. Never touch `/tb/Source/Personal/weaver` outside that path, and never the loom repository.
- **Commits:** stage and commit by path (`git add <paths>`, `git commit -m … -- <paths>`), never `git add -A` or `git commit -a`. Each task names its message prefix: `[ADEVT-610]`, `[ADEVT-617]`, or `[ADEVT-608]` for a commit that serves both. **Never add a `Co-Authored-By` trailer.** Never amend, rebase or reset a commit.
- **Toolchain:** mise is not installed here. Run Go, Node and npm through `nix develop -c`. Anything that compiles or runs tests goes through loom's queue, in the foreground, with `--mem`: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<command>'`. Don't `cd` out of the worktree before a `loom job` call.
- **Web dependencies:** `web/node_modules` is absent at the start. Install once with `loom job run -d "npm ci web" --mem 3 -- nix develop -c sh -c 'cd web && npm ci'`. Never run `npm ci` while a Docker build is copying `web/`.
- **Strings:** every UI string is a key in `web/src/i18n/en.json`, added to every other locale file (`ar de es fr ja ko pt zh`) with a real translation and the same `{{placeholders}}`. The `i18n completeness` suite (`web/src/i18n/i18n.test.ts`) must pass.
- **API errors in the web** are shown with `getLocalizedError(err, t, 'fallback.key')`, never `error.message`.
- **Vitest has no DOM** and a tested module must not import `@/api/client`, directly or through its imports.
- **Another namespace's item:** every new request and every query invalidation in the agent chat takes the `namespace` its component already receives (it comes from `paneNamespace`).
- **Loom's 404:** the new routes never call `relayError` and never end a session row on loom's 404 (an older loom lacks the route).
- **Server logs never hold message text.**
- **`CLAUDE.md` files are within 400 bytes of their budgets:** add no rule to any of them; Task 10 writes the guide.
- **Box features are built once** in `web/src/components/chat/`, with each chat's difference as a prop; reach the text field only through `MessageFieldHandle`.
- The modes' names are `next_step`, `now`, `when_finished`. The preference key is `chat_send_mode`. The capability check is "the loom session object has the `undelivered` key".

## Review Focus

1. **A message drawn twice**: a waiting row and its transcript turn at once, for example when the turns read lands before the session view. Pinned in Task 4 (`rows` never returns a send a turn carries) and Task 6 (E2E counts the text once).
2. **Enter on a slash command with the default mode `next_step`**: loom refuses a mode for a command. Pinned in Task 2 (the command goes without a mode).
3. **Ctrl+Enter on an idle agent**: a `now` must not cut the turn that reads the message. Pinned in Task 2 (no interrupt unless loom held it).
4. **A reload while a `next_step` message waits**, then Claude reads it mid-turn: the row must not vanish. Pinned in Task 8 (the record is stored when loom accepts it) and Task 9 (E2E reloads before delivery).
5. **A session whose loom is older, or whose mod is older**: no menu and no Stop on the first; loom's refusal shown with "Send when finished" on the second. Pinned in Task 4 (`retry` of a refused send) and Task 9 (E2E against a legacy stub session).

---

### Task 1: loom client: send with a mode, interrupt, cancel (ADEVT-617)

**Files:**
- Modify: `api/internal/loom/client.go` (beside `Send`, near line 688)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces:
  - `func (c *Client) SendMessage(ctx context.Context, id int64, text, mode string) (string, error)`: POSTs `{"text":…}` when `mode` is `""`, else `{"text":…,"mode":…}`, to `/sessions/{id}/send`; returns loom's `id`, `""` when the answer has none or is not JSON.
  - `func (c *Client) Interrupt(ctx context.Context, id int64) (bool, error)`: POST `/sessions/{id}/interrupt` with no body; returns loom's `interrupted`.
  - `func (c *Client) CancelMessage(ctx context.Context, id int64, msg string) error`: POST `/sessions/{id}/messages/{msg}/cancel`, `msg` path-escaped.
  - `type Undelivered struct { ID, Mode string; Held bool; Failed string }` with JSON tags `id`, `mode`, `held`, `failed`.
  - `func SessionUndelivered(raw json.RawMessage) (list []Undelivered, has bool)`: reads the `undelivered` key of loom's Session object; `has` is false when the key is absent or `raw` is not an object, true for `null` or an array.
- `Send` stays as it is: its other callers (`agent_session_wrapup.go`, `agent_session_transition.go`) keep using it.
- Errors come from the existing `statusError`: 404 `ErrNotFound`, 400/409 `*RejectedError`, anything else `ErrUnreachable`.

- [ ] **Step 1: Write the failing tests** in `client_test.go`, following the file's `httptest.NewServer` pattern:
  - `TestClient_SendMessage`: with mode `""` the request body is exactly `{"text":"hi"}`; with `next_step` it is `{"text":"hi","mode":"next_step"}`; the answer `{"id":"00000000000000ab","notices":null}` returns `"00000000000000ab"`; the answer `{"notices":null}` and an empty 200 body both return `""` with a nil error.
  - `TestClient_Interrupt`: method POST, path `/api/v1/sessions/7/interrupt`; `{"interrupted":true,"notices":null}` returns true; a 409 `{"error":"an ask is open"}` is a `*RejectedError` with `Status == 409` and `Message == "an ask is open"`; a 404 is `ErrNotFound`.
  - `TestClient_CancelMessage`: path `/api/v1/sessions/7/messages/00000000000000ab/cancel`; a 409 is a `*RejectedError`.
  - `TestSessionUndelivered`: `{"id":1}` gives `(nil, false)`; `{"undelivered":null}` gives `(nil, true)`; `{"undelivered":[{"id":"a","text":"t","mode":"next_step","queued":"x","held":false},{"id":"b","mode":"when_finished","held":true,"failed":"lost"}]}` gives both entries with their fields, `true`; `not json` gives `(nil, false)`.
- [ ] **Step 2: Run them and see them fail**: `loom job run -d "loom client tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run "TestClient_SendMessage|TestClient_Interrupt|TestClient_CancelMessage|TestSessionUndelivered" -race'`. Expected: build failure, undefined names.
- [ ] **Step 3: Implement** the four in `client.go`.
- [ ] **Step 4: Run the package**: same command without `-run`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-617] loom client: send with a mode, interrupt, cancel a held message`.

---

### Task 2: API: `send` takes a mode and answers the message's id (ADEVT-610, ADEVT-617)

**Files:**
- Create: `api/internal/service/agent_session_sends.go` (move `Send` here from `agent_session.go`; everything this task and Task 3 add to the service lives here)
- Modify: `api/internal/service/agent_session.go` (`LoomClient` gains `SendMessage`, `Interrupt`, `CancelMessage`; new error constructors beside `errAgentAskClosed`)
- Modify: `api/internal/handler/agent_session.go` (`Send`)
- Modify: the fakes `asFakeLoom` (`api/internal/service/agent_session_test.go`) and `ashLoom` (`api/internal/handler/agent_session_test.go`), and any other type that implements `LoomClient` (find them with `grep -rn "FindSessions(" api --include='*_test.go'`)
- Test: `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: Task 1's `SendMessage`, `Interrupt`, `SessionUndelivered`.
- Produces:
  ```go
  // AgentRefusal is why the interrupt half of a "now" send did not happen.
  type AgentRefusal struct {
      Key     string `json:"key"`     // an error key the web translates under errors.<key>
      Message string `json:"message"` // loom's words, "" when it gave none
  }
  type AgentSendResult struct {
      ID          string        `json:"id"`
      Command     bool          `json:"command"`
      Interrupted *bool         `json:"interrupted,omitempty"` // set only for a "now" send
      Refused     *AgentRefusal `json:"refused,omitempty"`
  }
  func (s *AgentSessionService) Send(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, text, mode string) (AgentSendResult, error)
  // interruptTurn calls loom's interrupt for row and maps its errors; Task 3's routes use it too.
  func (s *AgentSessionService) interruptTurn(ctx context.Context, row *model.LoomSession) (bool, error)
  // deliverNow is the one place that knows "now" is an interrupt (ADEVT-1806 replaces its body).
  func (s *AgentSessionService) deliverNow(ctx context.Context, row *model.LoomSession) (bool, error)
  func isLoomCommand(text string) bool
  ```
- Error constructors, each `model.NewKeyedError`: `errAgentSendModeInvalid()` (`model.ErrValidation`, key `agent_send_mode_invalid`), `errAgentInterruptRefused(msg string)` (`model.ErrConflict`, `agent_interrupt_refused`, params `{"message": msg}`), `errAgentSendModesUnavailable()` (`model.ErrNotFound`, `agent_send_modes_unavailable`).
- `interruptTurn`'s mapping: `loom.ErrNotFound` is `errAgentSendModesUnavailable()` and the row is left alone; a `*loom.RejectedError` with status 409 is `errAgentInterruptRefused(rej.Message)`; anything else is `loomError(err)`.

**Behaviour of `Send`** (roles, the closing refusal and the `session.prompt` log entry stay as they are; the entry gains `Metadata{"mode": mode}` when `mode != ""`):
1. `mode` must be `""`, `when_finished`, `next_step` or `now`; else `errAgentSendModeInvalid()`, checked after access so a caller who can't write learns nothing.
2. `isLoomCommand(text)`: the trimmed text starts with `/` and its first word without the slash matches `^[A-Za-z0-9_:-]{1,128}$`. A command goes as `SendMessage(text, "")` whatever the mode, the result has `Command: true`, and nothing else happens.
3. Mode `""`: `SendMessage(text, "")`. Modes `when_finished` and `next_step`: `SendMessage(text, mode)`. A failure of `SendMessage` goes through `relayError` as today.
4. Mode `now`: `SendMessage(text, "when_finished")`, then `loom.Session`, then `SessionUndelivered`. Only when the list holds the answered id with `Held: true` does it call `deliverNow`. The result's `Interrupted` is always set for `now`: true only when loom answered `interrupted: true`.
5. After a `now` send was accepted, no failure of the read or the interrupt fails the request. It sets `Refused`: `{Key: "agent_interrupt_refused", Message: loom's words}` for a refusal, else `{Key: <the keyed error's key>, Message: ""}` (for example `agent_send_modes_unavailable`, `loom_unreachable`).

**Handler `Send`:** decode `{"text": string, "mode": string}` from a body limited to `agentRelayMaxBody`; a body that is not a JSON object is 400 as today. Answer `writeData(w, http.StatusOK, result)`.

- [ ] **Step 1: Extend `ashLoom`** with fields `sentText, sentMode []string` (one entry per `SendMessage` call), `sendID string`, `sendErr error`, `interrupts int`, `interrupted bool`, `interruptErr error`, `cancelled []string`, `cancelErr error`, and a `calls []string` log that every one of `SendMessage`, `Session`, `Interrupt` and `CancelMessage` appends its name to. Give `asFakeLoom` the three methods too.
- [ ] **Step 2: Write the failing tests** (each through `e.serve`, as the file's other tests do; `ashBase+"/send"`):
  - `TestAgentSessionHandler_Send_AnswersLoomsID`: body `{"text":"hi"}`, `sendID` `00000000000000ab`: 200, data `{"id":"00000000000000ab","command":false}` with no `interrupted` key; loom got text `hi`, mode `""`.
  - `TestAgentSessionHandler_Send_EachModeReachesLoom`: `when_finished` and `next_step` reach loom unchanged.
  - `TestAgentSessionHandler_Send_UnknownMode400`: `{"text":"hi","mode":"soon"}` is 400 `agent_send_mode_invalid` and loom got nothing.
  - `TestAgentSessionHandler_Send_NowSendsHeldThenInterrupts`: `sessionRaw` lists the answered id with `held:true`, `interrupted` true: loom got mode `when_finished`; `calls` is `SendMessage, Session, Interrupt` in that order; data has `interrupted: true`.
  - `TestAgentSessionHandler_Send_NowLeavesAnUnheldMessageAlone`: the list lacks the id, and again with the id `held:false`: no `Interrupt` call, `interrupted: false`, no `refused`.
  - `TestAgentSessionHandler_Send_NowRefusedStillAccepted`: `interruptErr` is `&loom.RejectedError{Status: 409, Message: "an ask is open"}`: 200, `interrupted: false`, `refused` is `{"key":"agent_interrupt_refused","message":"an ask is open"}`. With `interruptErr = loom.ErrNotFound`: `refused.key` is `agent_send_modes_unavailable` and `e.onlyRow(t).EndedAt == nil`.
  - `TestAgentSessionHandler_Send_CommandTakesNoMode`: `/compact now` with `mode` `next_step`, and with `now`: loom got mode `""`, `command: true`, no `Session` and no `Interrupt` call. `/tmp/x is broken` with `next_step` keeps its mode and `command: false`.
  - Keep `TestAgentSessionHandler_SendWhileClosing409` passing, and add the viewer case if the file has none: a viewer's send is 403.
- [ ] **Step 3: Run and see them fail**: `loom job run -d "handler send tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestAgentSessionHandler_Send" -race'`.
- [ ] **Step 4: Implement** the service and handler changes.
- [ ] **Step 5: Run both packages**: `loom job run -d "service and handler tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ ./internal/loom/ -race'`. Expected: PASS. Then `nix develop -c sh -c 'cd api && go build ./...'` through a loom job.
- [ ] **Step 6: Commit** `[ADEVT-608] API: an agent send takes a mode and answers the message's id`.

---

### Task 3: API: interrupt, cancel a held message, send one now (ADEVT-617)

**Files:**
- Modify: `api/internal/service/agent_session_sends.go`, `api/internal/service/agent_session.go` (two error constructors)
- Modify: `api/internal/handler/agent_session.go` (three handlers), `api/cmd/server/main.go` (three routes beside `r.Post("/send", agentSessions.Send)`), the router in `ashEnv.router`
- Modify: `web/src/i18n/*.json` (the error keys of Tasks 2 and 3)
- Test: `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: Task 2's `interruptTurn`, `deliverNow`, `errAgentSendModesUnavailable`; Task 1's `CancelMessage`, `SessionUndelivered`.
- Produces:
  ```go
  func (s *AgentSessionService) Interrupt(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (bool, error)
  func (s *AgentSessionService) CancelMessage(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, msg string) error
  func (s *AgentSessionService) MessageNow(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, msg string) (bool, error)
  ```
  Routes: `POST /interrupt` answers 200 `{"interrupted": bool}`; `POST /messages/{msg}/cancel` answers 204; `POST /messages/{msg}/now` answers 200 `{"interrupted": bool}`. Handlers `Interrupt`, `CancelMessage`, `MessageNow`.
- New constructors: `errAgentMessageNotHeld(msg string)` (`model.ErrConflict`, `agent_message_not_held`, params `{"message": msg}`), `errAgentMessageNotWaiting()` (`model.ErrConflict`, `agent_message_not_waiting`).

**Behaviour:** each asks for `agentWriteRoles` through `s.active`, refuses with `errAgentSessionClosing()` while `row.Closing()`, and records a server-log entry (`session.interrupt`, `session.message_cancel`, `session.message_now`; the two message entries carry `Metadata{"message": msg}`), with `withOutcome` as `Send` does.
- `CancelMessage`: loom's 409 is `errAgentMessageNotHeld(rej.Message)`; `loom.ErrNotFound` is `errAgentSendModesUnavailable()`; else `loomError`.
- `MessageNow`: reads `loom.Session` (a failure maps as `interruptTurn` maps it), finds `msg` in `SessionUndelivered`; it may go on only when the entry exists, `Failed == ""`, and it is `Held` or its `Mode` is `next_step`. Otherwise `errAgentMessageNotWaiting()` and no interrupt. Then `deliverNow`.
- Handlers check `msg` against `^[0-9a-fA-F]{16}$` before calling the service; otherwise 400 with `CodeValidationError`.

**Error keys** (English; translate for every locale):
| Key | English |
|---|---|
| `errors.agent_send_mode_invalid` | `That send mode isn't known.` |
| `errors.agent_interrupt_refused` | `Loom didn't stop the turn: {{message}}` |
| `errors.agent_message_not_held` | `That message can no longer be cancelled: {{message}}` |
| `errors.agent_message_not_waiting` | `That message is no longer waiting.` |
| `errors.agent_send_modes_unavailable` | `This loom can't do that yet. Update loom to use Stop and send modes.` |

- [ ] **Step 1: Write the failing tests:**
  - `TestAgentSessionHandler_Interrupt`: member, 200 `{"interrupted":true}`; `interrupted` false relays false; a viewer is 403; while closing 409 `agent_session_closing`; loom's 409 is 409 `agent_interrupt_refused` with params message.
  - `TestAgentSessionHandler_Interrupt_Loom404LeavesTheSessionLive`: `interruptErr = loom.ErrNotFound`: 404 `agent_send_modes_unavailable`, `e.onlyRow(t).EndedAt == nil` (model: `TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive`).
  - `TestAgentSessionHandler_CancelMessage`: 204 and `cancelled == ["00000000000000ab"]`; loom's 409 is 409 `agent_message_not_held`; a viewer 403; closing 409; `msg` of `zz` and of `../../kill` (URL-escaped) is 400 and loom got nothing.
  - `TestAgentSessionHandler_CancelMessage_Loom404LeavesTheSessionLive`.
  - `TestAgentSessionHandler_MessageNow`: a held `when_finished` entry interrupts; a `next_step` entry with `held:false` interrupts; a `when_finished` entry with `held:false`, a failed entry, and an id not listed are each 409 `agent_message_not_waiting` with `interrupts == 0`; a viewer is 403; while closing 409 `agent_session_closing`; a malformed `msg` is 400.
  - `TestAgentSessionHandler_MessageNow_Loom404LeavesTheSessionLive`: a held entry is listed and `interruptErr = loom.ErrNotFound`: 404 `agent_send_modes_unavailable`, and the row is live.
- [ ] **Step 2: Run and see them fail**: `loom job run -d "handler interrupt tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestAgentSessionHandler_(Interrupt|CancelMessage|MessageNow)" -race'`.
- [ ] **Step 3: Implement** service methods, handlers, routes (both routers), error constructors.
- [ ] **Step 4: Add the five error keys** to every locale file.
- [ ] **Step 5: Run**: `loom job run -d "api tests" --mem 3 -- nix develop -c sh -c 'cd api && go build ./... && go test ./internal/service/ ./internal/handler/ -race'`, then `loom job run -d "i18n suite" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`. Expected: PASS.
- [ ] **Step 6: Commit** `[ADEVT-617] API: stop an agent's turn, cancel a held message, send one now`.

---

### Task 4: Web: types, API calls and the rules of a sent message (ADEVT-610)

**Files:**
- Modify: `web/src/api/loomTypes.ts`, `web/src/api/agentSessions.ts`
- Create: `web/src/utils/sendMode.ts`, `web/src/utils/agentSends.ts`, `web/src/utils/agentSendStore.ts`
- Test: `web/src/utils/agentSends.test.ts`, `web/src/utils/agentSendStore.test.ts`

**Interfaces (all three new modules stay free of `@/api/client`):**
- `loomTypes.ts`: `export type LoomSendMode = 'when_finished' | 'next_step' | 'now' | ''`; `export interface Undelivered { id: string; text: string; mode: LoomSendMode; queued: string; held: boolean; failed?: string }`; `Session` gains `undelivered?: Undelivered[] | null` and `interrupted_at?: string`, each with a comment that an older loom sends neither.
- `sendMode.ts`: `export type ChatSendMode = 'next_step' | 'now' | 'when_finished'`; `export const CHAT_SEND_MODES: ChatSendMode[] = ['next_step', 'now', 'when_finished']`.
- `agentSessions.ts`:
  ```ts
  export interface AgentSendAnswer { id: string; command: boolean; interrupted?: boolean; refused?: { key: string; message: string } }
  export async function sendAgentReply(projectKey: string, itemNumber: number, text: string, mode: ChatSendMode | null, namespace?: string): Promise<AgentSendAnswer>   // body {text} when mode is null
  export async function interruptAgent(projectKey: string, itemNumber: number, namespace?: string): Promise<{ interrupted: boolean }>
  export async function cancelAgentMessage(projectKey: string, itemNumber: number, msg: string, namespace?: string): Promise<void>
  export async function sendAgentMessageNow(projectKey: string, itemNumber: number, msg: string, namespace?: string): Promise<{ interrupted: boolean }>
  ```
  Update `useSendAgentReply` (`web/src/hooks/useAgentSession.ts`) to pass `null`, so the Inbox's Approve and every other caller keep sending without a mode.
- `agentSends.ts`:
  ```ts
  export const HANDED_WAIT_MS = 5000
  export interface LocalSend {
    key: string                      // made by the browser; a rehydrated send uses loom's id
    text: string
    mode: ChatSendMode | null        // null: sent without a mode
    state: 'sending' | 'failed' | 'accepted'
    id: string                       // loom's id, '' until accepted or when loom answered none
    error: unknown
    failure: 'refused' | 'unanswered' | 'other' | null
    knownIds: string[]               // the ids loom listed when it was sent
    sinceTurn: number                // the newest loaded turn's id when it was sent, -1 for none
    queued: string                   // loom's `queued` once the list showed it, else ''
    leftAt: number | null            // ms when a view first lacked its id after it was accepted
  }
  export interface SendsState { sends: LocalSend[]; hidden: string[] }   // hidden: ids of loom's failed entries dismissed here
  export const NO_SENDS: SendsState
  export interface WaitingRow {
    key: string
    kind: 'sending' | 'failed' | 'waiting' | 'handed'
    text: string
    mode: ChatSendMode | null        // for 'waiting': loom's mode, or 'now' when this browser sent it as now
    id: string                       // loom's id, '' for none
    held: boolean
    error: unknown                   // 'failed' from the browser
    why: string                      // loom's `failed` reason, '' for none
    retry: 'same' | 'when_finished' | null
    mine: boolean                    // this browser sent it
  }
  export function hasSendModes(session: { undelivered?: unknown }): boolean          // the key is present
  export function sendFailure(err: unknown): 'refused' | 'unanswered' | 'other'       // 409 → refused; no response or status ≥ 500 → unanswered
  export function begin(state: SendsState, send: Pick<LocalSend, 'key' | 'text' | 'mode' | 'knownIds' | 'sinceTurn'>): SendsState
  export function accept(state: SendsState, key: string, answer: { id: string; command: boolean }, opts: { follow: boolean; modes: boolean }): SendsState
  export function fail(state: SendsState, key: string, error: unknown): SendsState
  export function drop(state: SendsState, key: string): SendsState
  export function hide(state: SendsState, id: string): SendsState
  export function observe(state: SendsState, undelivered: Undelivered[] | null | undefined, now: number): SendsState
  export function carries(turn: Turn, send: Pick<LocalSend, 'text' | 'sinceTurn' | 'queued'>): boolean
  export interface Settled { state: SendsState; steered: LocalSend[] }
  export function settle(state: SendsState, turns: Turn[], readAt: number, modes: boolean): Settled
  export function rows(state: SendsState, undelivered: Undelivered[] | null | undefined, turns: Turn[]): WaitingRow[]
  ```
- `agentSendStore.ts`: `getSends(sessionKey: string): SendsState`, `updateSends(sessionKey: string, fn: (s: SendsState) => SendsState): void`, `subscribeSends(sessionKey: string, listener: () => void): () => void`. A module-level `Map`; `getSends` returns the same object until an update (it backs `useSyncExternalStore`); an update whose `fn` returns the same object notifies nobody.

**Rules** (the spec's "The message's life"):
- `accept`: a command (`answer.command`) is removed. Otherwise the send becomes `accepted` with the id. With `opts.follow` false (a host with no transcript), or an empty id while `opts.modes` is true, there is nothing to follow it by: it is removed. On a loom without modes (`opts.modes` false) the id is always empty and the send stays until a turn carries it.
- `observe`: for each `accepted` send, an id in the list copies the entry's `queued` and clears `leftAt`; an id not in the list sets `leftAt = now` once. A `failed` send whose `failure` is `unanswered` is adopted: when the list holds an entry whose id is in no send's `id` or `knownIds`, with the same text and the same mode (a `now` send matches `when_finished`), the send becomes `accepted` with that id.
- `carries`: `turn.from === 'you'`, the turn began after the message (`queued !== ''`: `turn.at >= queued`; else `turn.id > sinceTurn`), and `turn.text` contains the trimmed text, or, when `turn.cut`, the text starts with `turn.text`.
- `settle`: removes each `accepted` send that left the list (`leftAt !== null`, or `modes` false) and that a turn carries. With `modes`, when `readAt >= leftAt + HANDED_WAIT_MS` and no turn carries it: a `next_step` send is removed and returned in `steered`; any other is removed. Without `modes`, an uncarried send stays.
- `rows`, in order: loom's entries not in `hidden`, oldest first, as `waiting` (`mine` when a send has the id; `why` from `failed`; `retry: 'same'` for a failed entry that is `mine`); then the local sends in the order sent: `sending`; `failed` (`retry` is `'when_finished'` when `failure === 'refused'` and the mode is not `when_finished` or null, else `'same'`); `accepted` sends not in the list as `handed`, **except one a turn in `turns` carries**, which is not drawn.

- [ ] **Step 1: Write the failing tests** in `agentSends.test.ts` (build sends with a small `send()` helper and turns with a `turn(id, at, text, from = 'you')` helper):
  - `hasSendModes`: `{}` false, `{undelivered: null}` true, `{undelivered: []}` true.
  - `begin` then `rows`: one row `sending` with the text and mode, `mine`.
  - `fail`: `rows` gives `failed` with `retry: 'same'`; a 409 error with mode `next_step` gives `retry: 'when_finished'`.
  - `accept` with id `a`, list `[{id:'a', mode:'when_finished', held:true}]`: exactly one row, `waiting`, `held`, `mine`. The same list without the send: `mine` false.
  - A `now` send whose entry loom lists as `when_finished`: the row's mode is `now`.
  - `accept` with `command: true`: no rows. `accept` with `follow: false`: no rows once the list lacks it.
  - `observe` with the id absent sets `leftAt`; `rows` gives one `handed` row; with a turn that carries it, `rows` gives none (never twice).
  - `carries`: a `you` turn after the message containing the text: true; a `plugin` turn: false; a turn before `queued`: false; `sinceTurn` 300 and a turn id 300: false, id 400: true; a `cut` turn whose text is a prefix: true; one turn whose text holds two messages carries both.
  - `settle` with modes: `readAt` 4999 ms after `leftAt` keeps the send; 5000 ms after, a `next_step` send moves to `steered` and a `when_finished` one is dropped; a carried send is dropped at any `readAt` and is not in `steered`.
  - `settle` without modes: an uncarried send stays at any `readAt`.
  - Adoption: an `unanswered` failed send, then a list with a new id and the same text and mode: one `waiting` row and no `failed` row; an entry whose id was in `knownIds`: not adopted; a `refused` failed send: not adopted.
  - `hide`: a loom entry with `failed` set is not drawn once hidden.
  - Another sender's entry leaving the list leaves no row.
- [ ] **Step 2: Write `agentSendStore.test.ts`**: `getSends` of an unknown key is `NO_SENDS`; `updateSends` notifies a subscriber once and `getSends` returns the new state; an update returning the same object notifies nobody; two keys don't see each other; an unsubscribed listener is not called.
- [ ] **Step 3: Run and see them fail**: `loom job run -d "vitest agent sends" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentSends.test.ts src/utils/agentSendStore.test.ts'`.
- [ ] **Step 4: Implement** the types, the API functions and the three modules.
- [ ] **Step 5: Run** the same Vitest command, then `loom job run -d "web lint and types" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck'`. Expected: PASS, no new lint findings.
- [ ] **Step 6: Commit** `[ADEVT-610] Web: the rules that draw a sent agent message until its turn takes its place`.

---

### Task 5: Web: the agent chat shows a sent message at once (ADEVT-610)

**Files:**
- Create: `web/src/hooks/useAgentSends.ts`, `web/src/components/chat/WaitingRows.tsx`
- Modify: `web/src/hooks/useAgentSession.ts` (`useAgentTurns` returns `readAt`), `web/src/components/agent/ReplyBox.tsx`, `AgentConversation.tsx`, `NeedsYouAnswer.tsx`, `AgentSessionPane.tsx`, `web/src/components/dock/DockPin.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 4's modules and API functions; `MessageBox`'s existing `clearOnSend`.
- Produces:
  ```ts
  // useAgentSession.ts: AgentTurns gains
  readAt: number   // ms (Date.now()) when the read that produced `held` began; 0 before the first
  // useAgentSends.ts
  export interface AgentSends {
    rows: WaitingRow[]
    modes: boolean                                   // hasSendModes(session)
    sent: number                                     // bumps on each send, so the pane scrolls to the end
    send: (text: string, mode: ChatSendMode | null) => void
    retry: (row: WaitingRow) => void                 // sends the row's text again: row.retry says in which mode
    dismiss: (row: WaitingRow) => void
  }
  export function useAgentSends(args: {
    sessionKey: string                               // Weaver's agent session id
    projectKey: string; itemNumber: number; namespace?: string
    session: Session
    turns?: { held: HeldTurns | undefined; readAt: number; refresh: () => void }   // absent where there is no transcript
  }): AgentSends
  // WaitingRows.tsx
  export interface WaitingRowActions { onRetry: (row: WaitingRow) => void; onDismiss: (row: WaitingRow) => void; onCancel?: (row: WaitingRow) => void; onSendNow?: (row: WaitingRow) => void }
  export function WaitingRows(props: { rows: WaitingRow[]; actions?: WaitingRowActions; working: boolean; disabled?: boolean; errorFallback: string }): ReactElement | null
  ```
- `ReplyBox` and `AgentConversation` gain a required `sessionKey: string` prop; `AgentSessionPane` passes `session.id`, and `NeedsYouAnswer` passes the same id it keys the box by (`view.session?.id ?? row.id`).

**Behaviour:**
- `send` draws the row first (`begin`, with `knownIds` from `session.undelivered` and `sinceTurn` from the newest loaded turn), bumps `sent`, then POSTs with `sendAgentReply`. It sends `mode` only when `modes`; on a loom without them it sends `null`. On success: `accept` (with `follow: turns !== undefined` and `modes`), invalidate `agentSessionQueryKey(projectKey, itemNumber, namespace)`, and `turns.refresh()`. On failure: `fail`. The promise is not tied to the component: it only calls `updateSends`.
- An effect runs `observe` whenever `session.undelivered` changes, and `settle` whenever `turns.held` or `turns.readAt` changes. While an accepted send has `leftAt` set, one timer calls `turns.refresh()` `HANDED_WAIT_MS` after the earliest `leftAt`. `settle`'s `steered` is ignored in this task (Task 8 stores it).
- `ReplyBox` passes `clearOnSend` and an `onSend` that calls `sends.send(text, null)` and resolves `true` at once. Its own `error` state and `useSendAgentReply` go; the paused line and the byte limit stay.
- `AgentConversation` owns the hook (it has the turns), draws `<WaitingRows>` inside the `agent-turns` pane after `<TurnList>`, and hands the hook's result to `ReplyBox`. When `sends.sent` changes it scrolls the pane to the end, wherever it was. Without `canAnswer` the rows show without buttons; with `readOnly` the buttons are disabled.
- `NeedsYouAnswer` uses the hook without `turns` and draws the rows above the box. Its Approve button stays as it is.
- `WaitingRows` draws each row like `Prompt` in `TurnList.tsx` (a bordered block, the text with `whitespace-pre-wrap`, folded past 12 lines), with the status at the right: `sending` shows `chat.waiting.sending`; `failed` shows `chat.waiting.notSent` with `getLocalizedError(row.error, t, errorFallback)`, then Retry and Dismiss; a `waiting` row shows its mode's name (`chat.send.mode.*`, Task 7 adds those keys; until then the row shows `chat.waiting.waiting`), or `chat.waiting.failed` with `why`; `handed` shows only the text. The Retry button's label is `chat.waiting.sendWhenFinished` when `row.retry === 'when_finished'`. It has `data-testid="waiting-rows"` and each row `data-testid="waiting-row"`.

**Strings** (English):
| Key | English |
|---|---|
| `chat.waiting.sending` | `Sending…` |
| `chat.waiting.waiting` | `Waiting` |
| `chat.waiting.notSent` | `Not sent: {{error}}` |
| `chat.waiting.failed` | `Not delivered: {{why}}` |
| `chat.waiting.retry` | `Retry` |
| `chat.waiting.dismiss` | `Dismiss` |
| `chat.waiting.sendWhenFinished` | `Send when finished` |

- [ ] **Step 1: Add `readAt`** to `useAgentTurns` (taken before the request, set with the page that lands).
- [ ] **Step 2: Write `useAgentSends` and `WaitingRows`**, then wire `ReplyBox`, `AgentConversation`, `NeedsYouAnswer`, `AgentSessionPane` and `DockPin`.
- [ ] **Step 3: Add the strings** to every locale.
- [ ] **Step 4: Run** `loom job run -d "web checks" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-610] Web: the agent chat draws a sent message at once and keeps it until its turn`.

Task 6's E2E is this task's functional test; a reviewer checks this task against the spec's "The message's life", rows 1 to 4.

---

### Task 6: E2E: a sent agent message shows at once (ADEVT-610)

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`, `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/agents-dock-sends.spec.ts`

**The stub gains** (document each in the file's header comment, as the others are):
- A session has `undelivered: []`, `sends: []`, `hold: false`, `legacy: false`.
- `view(s)`: unless `s.legacy`, `undelivered` is the list, or `null` when empty. A legacy session's view has no `undelivered` key.
- `POST /sessions/{id}/send`: `mode` other than absent, `''`, `when_finished` or `next_step` is 400 (`now` is 409 `now is not available yet`, as loom answers). It records `{text, mode}` in `s.sends`. A legacy session answers as before, with no `id`. Otherwise the answer gains `id` (16 hex digits). While `s.hold` is true and the text does not start with `[e2e]`, the message is not turned into a turn: it joins `s.undelivered` as `{id, text, mode: mode || 'when_finished', queued: now(), held: mode !== 'next_step'}`. With `hold` false the stub behaves as today.
- `PUT /__stub/sessions/{id}/state` also takes `hold` and `legacy`.
- `POST /__stub/sessions/{id}/deliver` (no auth) with `{id, as}`: removes that message from the list; `as: 'turn'` adds it as a turn (`addTurn(s, text, 'Noted: ' + text)`), `as: 'step'` adds nothing. 404 for an unknown message.
- `GET /__stub/sessions` also returns each session's `sends` and `undelivered`.
- The stub changes a session only when loom would: no time field is restamped on a read.

**`lib/loom.ts` gains:** `hold?: boolean; legacy?: boolean` on `setStubState`'s argument; `deliverStubMessage(request, id: number, msg: string, as: 'turn' | 'step'): Promise<void>`; `sends` and `undelivered` on `StubSession`.

**The spec** (`agents-dock-sends.spec.ts`; model its setup on `agents-dock-live.spec.ts`: `setUpAgentItem`, `startAgentAndWait`, `loomSessionId`, the dock opened from the item's page; the reply field is found by its label `Reply` and the button by its name `Send`):
1. **`a sent message is on screen and the box is empty before the server answers`**: hold the app's `POST **/agent-session/send` with `page.route` and a promise; send `first note`; expect a `waiting-row` with the text and "Sending…", and the field's value `''`; release the route; expect the text exactly once in the dock (`toHaveCount(1)`) after the turn `Noted: first note` shows.
2. **`a message sent while the agent works waits, then its turn takes its place, once`**: `setStubState(…, {status: 'Running', group: 'working', hold: true})`; send `mid turn`; expect one `waiting-row` with the text; read the message's id from `stubSessions`, `deliverStubMessage(…, 'turn')`; expect `Noted: mid turn` visible, no `waiting-row`, and the text `mid turn` exactly once in the turns pane.
3. **`a failed send stays with its error and a Retry`**: fulfil the send route with a 502 once; send `will fail`; expect a row with "Not sent" and the field empty; click Retry (the route now passes); expect `Noted: will fail` and no row.
4. **`sending while scrolled up brings the message into view`**: push enough stub turns to overflow the pane (`pushStubTurn` × 30), scroll `agent-turns` to the top, hold the send route, send, and expect the row `toBeInViewport()`.
5. **`against a loom without the list a sent message still shows at once`**: `setStubState(…, {legacy: true})`; hold the route; send; the row shows; release; `Noted: …` shows and the row is gone; the stub's recorded send has no mode.

- [ ] **Step 1: Write the spec** and the `lib/loom.ts` helpers.
- [ ] **Step 2: Run it against the unchanged stub and see it fail** (tests 2 and 5 need the stub): `loom job run -d "e2e agents-dock-sends" --mem 4 -- /tmp/epic-runner-adevt-608/e2e.sh up` once, then `loom job run -d "e2e agents-dock-sends" --mem 4 -- /tmp/epic-runner-adevt-608/e2e.sh spec chromium tests/workitems/agents-dock-sends.spec.ts`. The script is the controller's; `e2e.sh help` lists its commands (`up`, `spec <project> <path> [playwright args]`, `rebuild <service>`, `restart <service>`, `down`). It runs Playwright with `--workers=2`.
- [ ] **Step 3: Change the stub**, then `e2e.sh rebuild playwright` and `e2e.sh down && e2e.sh up` (a restarted stub reuses session ids the database still holds, so the stack starts clean).
- [ ] **Step 4: Run the spec until it passes**, fixing the product code where the spec is right. Then run the specs that share the stub's sessions and the stream: `e2e.sh spec chromium tests/workitems/agents-dock.spec.ts tests/workitems/agents-dock-live.spec.ts tests/workitems/agent-session.spec.ts tests/workitems/agents-workspace.spec.ts`, and `e2e.sh spec namespace tests/workitems/agents-dock-namespace.spec.ts`. Expected: all pass. A spec that relied on the old reply box's behaviour is updated here.
- [ ] **Step 5: Typecheck the E2E files you changed**: see `docs/claude/e2e-one-spec-docker.md` ("Playwright strips a spec's types"); remove `test/e2e/node_modules` afterwards.
- [ ] **Step 6: Commit** `[ADEVT-610] E2E: a sent agent message shows at once, waits, fails with a Retry and scrolls into view`. Leave the stack up for Task 9, or run `e2e.sh down` if the next task is not E2E.

---

### Task 7: Web: the shared box's Send menu, Stop and default mode (ADEVT-617)

**Files:**
- Modify: `web/src/utils/sendMode.ts`, `web/src/components/chat/MessageBox.tsx`, `web/src/i18n/*.json`
- Create: `web/src/hooks/useSendMode.ts`, `web/src/components/chat/SendMenu.tsx`
- Test: `web/src/utils/sendMode.test.ts`

**Interfaces:**
- `sendMode.ts` gains:
  ```ts
  export const SEND_MODE_PREFERENCE = 'chat_send_mode'
  export function parseSendMode(value: unknown): ChatSendMode                       // anything else → 'next_step'
  export function defaultSendMode(stored: unknown, offered: ChatSendMode[]): ChatSendMode   // the stored mode when offered, else 'next_step' when offered, else offered[0]
  export function sendModeForKey(e: { key: string; shiftKey: boolean; ctrlKey: boolean; metaKey: boolean }, fallback: ChatSendMode, offered: ChatSendMode[]): ChatSendMode | null
  // null: not a send key. Enter alone → fallback. Ctrl+Enter or Cmd+Enter → 'now' when offered, else fallback. Shift+Enter → null.
  ```
- `useSendMode.ts`: `export function useSendMode(): { mode: ChatSendMode; setMode: (m: ChatSendMode) => void }`: reads `usePreference(SEND_MODE_PREFERENCE)`, saves with `useSetPreference`, and keeps the new value in local state until a reload (the web rule on a preference read straight back).
- `MessageBox` props:
  ```ts
  onSend: (text: string, tags: AssistantStoredTag[], mode: ChatSendMode | null) => Promise<boolean>   // null without sendMenu
  sendMenu?: { modes: ChatSendMode[]; defaultMode: ChatSendMode; onDefaultChange: (m: ChatSendMode) => void; idle: boolean }
  stop?: { onStop: () => void; busy: boolean }   // present while a turn runs
  ```
  Existing callers ignore the third argument and need no change beyond types.
- `SendMenu.tsx`: `export function SendMenu(props: { modes: ChatSendMode[]; defaultMode: ChatSendMode; onDefaultChange: (m: ChatSendMode) => void; idle: boolean; disabled: boolean; canSend: boolean; onPick: (m: ChatSendMode) => void }): ReactElement`.

**Behaviour:**
- With `sendMenu`, a caret button named `chat.send.options` sits beside Send (`aria-haspopup="menu"`, `aria-expanded`). The menu (`role="menu"`) lists the modes as `menuitem`s, each with its name, its hint, and its key (`Enter` on the default, `Ctrl+Enter` or `⌘+Enter` on `now`); picking one closes the menu and sends in that mode, and is disabled when there is nothing to send. Under a divider, "Enter sends" is a `radiogroup` of the modes that calls `onDefaultChange`. With `idle`, a muted line `chat.send.idle` shows. Escape and a press outside close it; follow `web/src/components/dock/DockTabs.tsx` for the menu's keys and focus. It opens upward, since the box sits at the bottom of the dock.
- Send and Enter send in `defaultMode`; `sendModeForKey` decides the key. An Enter that confirms an IME candidate still does nothing, and the pickers still take Enter, Tab and Escape first.
- With `stop`, a button named `chat.send.stop` sits before Send, disabled while `stop.busy`. Escape in the field, with no picker open, calls `stop.onStop()` and stops the event (`preventDefault`, `stopPropagation`).
- No native `title` tooltips. The caret and Stop keep each `look`'s sizing.

**Strings** (English):
| Key | English |
|---|---|
| `chat.send.options` | `Send options` |
| `chat.send.mode.next_step` | `Next step` |
| `chat.send.mode.now` | `Now` |
| `chat.send.mode.when_finished` | `When finished` |
| `chat.send.hint.next_step` | `Read at the agent's next step` |
| `chat.send.hint.now` | `Stops the turn and goes in` |
| `chat.send.hint.when_finished` | `Held until the turn ends` |
| `chat.send.enterSends` | `Enter sends` |
| `chat.send.idle` | `The agent is idle: every mode sends at once.` |
| `chat.send.stop` | `Stop` |

- [ ] **Step 1: Write the failing tests** in `sendMode.test.ts`: `parseSendMode` of each mode returns it, of `'soon'`, `null`, `42` returns `'next_step'`; `defaultSendMode('now', ['next_step','when_finished'])` is `'next_step'`, `defaultSendMode('now', ['when_finished'])` is `'when_finished'`, `defaultSendMode('when_finished', CHAT_SEND_MODES)` is `'when_finished'`; `sendModeForKey`: Enter → fallback, Shift+Enter → null, Ctrl+Enter → `'now'`, Meta+Enter → `'now'`, Ctrl+Enter with `now` not offered → fallback, `'a'` → null.
- [ ] **Step 2: Run and see them fail**: `loom job run -d "vitest sendMode" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/sendMode.test.ts'`.
- [ ] **Step 3: Implement** the util, the hook, `SendMenu` and the `MessageBox` changes; add the strings to every locale; switch `WaitingRows` (Task 5) to the mode names and delete `chat.waiting.waiting` from every locale.
- [ ] **Step 4: Run** `loom job run -d "web checks" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-617] Web: the shared message box gains a Send menu, Stop and a default send mode`.

---

### Task 8: Web: the agent chat's modes, Stop, cancel, send now, and what loom's turns don't show (ADEVT-617)

**Files:**
- Create: `web/src/utils/agentSteered.ts`
- Modify: `web/src/hooks/useAgentSends.ts`, `web/src/components/chat/WaitingRows.tsx`, `web/src/components/agent/ReplyBox.tsx`, `AgentConversation.tsx`, `NeedsYouAnswer.tsx`, `TurnList.tsx`, `web/src/contexts/AuthContext.tsx` (`logout`), `web/src/i18n/*.json`
- Test: `web/src/utils/agentSteered.test.ts`

**Interfaces:**
- Consumes: Tasks 4, 5 and 7.
- `agentSteered.ts` (free of `@/api/client`; storage is passed in):
  ```ts
  export const STEERED_PREFIX = 'weaver_agent_steered:'      // localStorage key prefix; the key is prefix + sessionKey
  export const STEERED_MAX = 100
  export const STEERED_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000
  export interface SteeredMessage { id: string; text: string; queued: string; conversation: string; read: boolean; savedAt: number }
  export function loadSteered(storage: Pick<Storage, 'getItem'>, sessionKey: string): SteeredMessage[]          // [] for nothing or unreadable JSON
  export function saveSteered(storage: Pick<Storage, 'setItem' | 'removeItem' | 'getItem' | 'key' | 'length'>, sessionKey: string, list: SteeredMessage[], now: number): void
  export function clearSteered(storage: Pick<Storage, 'removeItem' | 'key' | 'length'>): void
  export function steeredAfter(list: SteeredMessage[], turns: Turn[], conversation: string, earlier: number | null): Map<number, SteeredMessage[]>
  export function stopAfter(interruptedAt: string | undefined, turns: Turn[]): number | null
  export function pendingSends(list: SteeredMessage[]): LocalSend[]      // the unread ones, as accepted sends
  ```
- `useAgentSends` gains on its result: `steered: Map<number, SteeredMessage[]>`, `stopAfter: number | null`, `stop: () => void`, `stopping: boolean`, `notice: string | null`, `cancel: (row: WaitingRow) => void`, `sendNow: (row: WaitingRow) => void`, `acting: string | null` (the row key a cancel or send-now is out for).
- `TurnList` gains props `steered?: Map<number, SteeredMessage[]>` and `stopAfter?: number | null`.

**Rules:**
- `saveSteered` keeps the newest `STEERED_MAX` of the list by `savedAt`, removes the key when the list is empty, and on each save removes every other `STEERED_PREFIX` key whose newest `savedAt` is older than `STEERED_MAX_AGE_MS`. Storage that throws (private mode, quota) is ignored.
- `steeredAfter`: only messages with `read` and the same `conversation`. A message goes after the last turn whose `at <= queued`. With no such turn it goes after the first loaded turn when `earlier === null`, and is left out otherwise (its turn is on a page not loaded).
- `stopAfter`: `null` without `interruptedAt`; else the id of the last turn with `at <= interruptedAt`, unless that turn's last item is loom's note `interrupted` (an item of kind `note` whose text is `interrupted`), in which case `null`.
- **Storing.** When loom accepts a `next_step` send that is not a command and has an id, the hook writes it with `read: false`. `observe` copying a `queued` updates the record. When `settle` returns it in `steered`, the record becomes `read: true` (with the conversation of the loaded turns). When a turn carries it, or it is cancelled, the record is removed. On mount the hook adds `pendingSends(loadSteered(…))` to the store for sends it does not already hold, so a reload keeps following a message that still waits.
- **Stop.** `stop()` calls `interruptAgent`; `interrupted: false` sets `notice` to `agent.reply.notWorking`; a failure sets it to the localized error; a success clears it and invalidates the session query.
- **A `now` send's answer with `refused`** sets `notice` to `t('agent.reply.waits', { why })`, where `why` is `t('errors.' + refused.key, { message: refused.message })`.
- **Cancel** calls `cancelAgentMessage(row.id)`; **send now** calls `sendAgentMessageNow(row.id)`. Both invalidate the session query when they settle and put a failure in `notice`. Any new send clears `notice`.
- `ReplyBox`: with `sends.modes`, passes `sendMenu` (`modes: CHAT_SEND_MODES`, the default from `useSendMode` through `defaultSendMode`, `idle: session.status !== 'Running'`) and, while `session.status === 'Running'`, `stop`. `onSend` passes the mode on. `notice` shows under the box as a muted line. Without `sends.modes`: no menu, no Stop, mode `null`.
- `WaitingRows`: a `waiting` row that is not failed gets **Send now** when `working` and `actions.onSendNow` is set, and **Cancel** when `row.held` and `actions.onCancel` is set. A failed `waiting` row keeps Retry (when `mine`) and Dismiss (`hide`).
- `TurnList` draws, after the turn a map entry names, each steered message as a block like `Prompt` whose legend is `agent.turns.readMidTurn` (`data-testid="steered-message"`), and after the turn `stopAfter` names a muted line `agent.turns.stopped` (`data-testid="turn-stopped"`).
- `logout` calls `clearSteered(localStorage)`.

**Strings** (English):
| Key | English |
|---|---|
| `chat.waiting.cancel` | `Cancel` |
| `chat.waiting.sendNow` | `Send now` |
| `agent.reply.notWorking` | `The agent wasn't working.` |
| `agent.reply.waits` | `The message waits: {{why}}` |
| `agent.reply.actionFailed` | `That didn't work.` |
| `agent.turns.readMidTurn` | `You · read while the agent was working` |
| `agent.turns.stopped` | `Turn stopped` |

- [ ] **Step 1: Write the failing tests** in `agentSteered.test.ts` with a `Map`-backed fake storage:
  - `loadSteered` of nothing, and of `not json`, is `[]`.
  - `saveSteered` of 101 messages keeps the 100 newest; of `[]` removes the key; a save for session `a` removes session `b`'s key when `b`'s newest `savedAt` is 31 days old and keeps it at 29 days; a storage whose `setItem` throws does not throw.
  - `clearSteered` removes every `STEERED_PREFIX` key and leaves `weaver_other`.
  - `steeredAfter`: a read message queued between turn 100 (`at` before) and turn 200 (`at` after) maps to 100; an unread one is absent; another conversation's is absent; queued before every loaded turn with `earlier: 5` is absent, with `earlier: null` maps to the first turn.
  - `stopAfter`: undefined → null; `interruptedAt` after turn 200's `at` → 200; the same when turn 200 ends in `{kind:'note', text:'interrupted'}` → null; before every turn → null.
  - `pendingSends`: only unread messages, each `state: 'accepted'`, `mode: 'next_step'`, `key === id`, `sinceTurn: -1`, its `queued` kept.
- [ ] **Step 2: Run and see them fail**: `loom job run -d "vitest steered" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentSteered.test.ts'`.
- [ ] **Step 3: Implement** the module, then the hook, `ReplyBox`, `WaitingRows`, `AgentConversation`, `NeedsYouAnswer`, `TurnList` and `logout`; add the strings to every locale.
- [ ] **Step 4: Run** `loom job run -d "web checks" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-617] Web: the agent chat sends in three modes, stops a turn, and keeps a message read mid-turn`.

---

### Task 9: E2E: modes, Stop, cancel, send now, a reload, and an older loom (ADEVT-617)

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`, `test/e2e/lib/loom.ts`, `test/e2e/tests/workitems/agents-dock-sends.spec.ts`, `test/e2e/tests/workitems/agents-dock-namespace.spec.ts`

**The stub gains:**
- `POST /sessions/{id}/interrupt`: 404 for a legacy session; 409 `{error: s.interruptRefuse}` when the state hook set `interrupt_refuse`; `{interrupted: false, notices: null}` unless `s.status === 'Running'`; else it counts `s.interrupts`, sets `s.interruptedAt = now()`, turns every listed message into a turn in order, empties the list, sets the session `Ready` / `your_turn` with a new `since`, and answers `{interrupted: true, notices: null}`.
- `POST /sessions/{id}/messages/{msg}/cancel`: 404 for a legacy session; removes a `held` message and answers `{notices: null}`; else 409 `{error: 'that message was already handed to Claude'}`.
- `view(s)` carries `interrupted_at` once set. `PUT …/state` also takes `interrupt_refuse`. `GET /__stub/sessions` also returns `interrupts`.

**New tests in `agents-dock-sends.spec.ts`** (each sets `{status: 'Running', group: 'working', hold: true}` first unless it says otherwise):
1. **`each mode reaches loom with that mode`**: Enter sends `one` (stub's send: `next_step`); the menu's "When finished" sends `two` (`when_finished`); Ctrl+Enter sends `three` (the stub records `when_finished`, and `interrupts` is 1, since `now` is a held send and an interrupt).
2. **`Stop ends the turn, the chat says so, and the next message works`**: click Stop; expect `turn-stopped` visible and no Stop button; send `after stop`; expect `Noted: after stop`.
3. **`Escape in the box stops the turn`**: focus the field, press Escape; the stub's `interrupts` is 1.
4. **`a held message can be cancelled, and another sent now`**: send two with "When finished"; Cancel the first: its row goes and the stub's list has one; Send now on the second: its turn shows (`Noted: …`) and `interrupts` is 1.
5. **`a held message still shows after a reload`**: send with "When finished", `page.reload()`, reopen the dock, expect the row.
6. **`a message read mid-turn stays in the transcript across a reload`**: Enter sends `steer me`; reload and reopen the dock (the row is back, from loom); `deliverStubMessage(…, 'step')`; expect `steered-message` with the text within 15 s and no `waiting-row`; reload again; the `steered-message` is still there.
7. **`the default mode changes what Enter does`**: choose "When finished" under "Enter sends"; Enter sends `held by default`; the stub recorded `when_finished`; reload; the menu still marks "When finished".
8. **`a refused stop says why`**: `interrupt_refuse: 'an ask is open'`; click Stop; the text `an ask is open` shows under the box.
9. **`an older loom has no menu and no Stop`**: `legacy: true` with `status: 'Running'`; neither the "Send options" button nor Stop exists; a plain send works.
10. **`a viewer sees waiting messages without their buttons`** only if the existing agent specs have a viewer fixture to copy; otherwise leave it to the handler tests.

**In `agents-dock-namespace.spec.ts`:** from a pane of another namespace's item, send once in each mode and stop once; assert on the request URLs (match `new URL(req.url()).pathname`) that each `send`, the `interrupt` and nothing else went to that item's namespace, and that the stub recorded the modes.

- [ ] **Step 1: Write the tests and the helpers** (`interrupt_refuse` on `setStubState`, `interrupts` on `StubSession`).
- [ ] **Step 2: Run them against the unchanged stub and see them fail**: `/tmp/epic-runner-adevt-608/e2e.sh` as in Task 6 (`up` first if the stack is down; `rebuild web` and `rebuild playwright` after Tasks 7 and 8).
- [ ] **Step 3: Change the stub**, bring the stack down and up, and run until the spec passes, fixing product code where the spec is right.
- [ ] **Step 4: Run the neighbours**, with `--retries=0 --repeat-each=2`: `e2e.sh spec chromium tests/workitems/agents-dock-sends.spec.ts tests/workitems/agents-dock.spec.ts tests/workitems/agents-dock-live.spec.ts tests/workitems/agent-session.spec.ts tests/workitems/feed-need-yous.spec.ts --retries=0 --repeat-each=2` (drop a path that does not exist), and `e2e.sh spec namespace tests/workitems/agents-dock-namespace.spec.ts`. Expected: all pass.
- [ ] **Step 5: Typecheck the changed E2E files**, remove `test/e2e/node_modules`, run `e2e.sh down`.
- [ ] **Step 6: Commit** `[ADEVT-617] E2E: the agent chat's three modes, Stop, cancel, send now, a reload and an older loom`.

---

### Task 10: Docs (ADEVT-608)

**Files:**
- Create: `docs/claude/agent-chat-sends.md`
- Modify: `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md`, `docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md` (front matter `status: implemented`)

**Content:**
- `docs/claude/agent-chat-sends.md`: the message's five states and where each is known; that waiting rows come from loom's `undelivered` and the browser's record covers only the gaps; the two loom gaps and their items (ADEVT-1806 `now` and promote: `deliverNow` in `api/internal/service/agent_session_sends.go` is the one place to change; ADEVT-1807 steered messages in loom's turns: `web/src/utils/agentSteered.ts` is the one module to drop); the rule that `interrupt` and the `messages` routes never use `relayError`, with the three `…_Loom404LeavesTheSessionLive` tests named; that a slash command takes no mode; the stub's `hold`, `legacy`, `deliver` and `interrupt_refuse` controls; and the traps met while building (add what Tasks 6 and 9 taught).
- `docs/ARCHITECTURE.md`: in the agent chat's section, the send path with its mode, the three new routes, and the browser's record; the shared box's Send menu, Stop and waiting rows.
- `INDEX.md`: one line for the guide.

- [ ] **Step 1: Write the guide and the edits.**
- [ ] **Step 2: Run** `loom job run -d "lint docs" --mem 3 -- nix develop -c make lint-docs`. Expected: PASS. Fix any path or test name the lint cannot resolve.
- [ ] **Step 3: Commit** `[ADEVT-608] Docs: how the agent chat sends, waits and stops, and the two loom gaps it works around`.
