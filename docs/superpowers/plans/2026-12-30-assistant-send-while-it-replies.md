# Assistant: send while it replies, Stop, and what it is doing: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In the assistant's chats, a message can be sent in three modes while a reply runs, the reply can be stopped, and the panel shows what the assistant is doing (ADEVT-613, ADEVT-614 and ADEVT-622, batch 3 of ADEVT-608).

**Architecture:** The runner follows every line it writes to Claude Code by a `uuid`, accepts a line mid-turn when asked to, and can interrupt a turn. The API keeps the waiting messages in a table, hands Claude Code one line at a time, and announces user messages and the waiting list as snapshot events. The panel and the temp chat draw that list with the shared box, menu and rows that batch 1 built.

**Tech Stack:** Go (chi, `httptest`, a fake `claude` in the runner's test binary), Postgres, React + TanStack Query + i18next, Vitest (no DOM), Playwright against `test/e2e/stubs/assistant/server.mjs`.

**Spec:** `docs/superpowers/specs/2026-12-22-assistant-send-while-it-replies-design.md`. Read it before a task; where this plan is silent, the spec decides. Protocol facts: `api/internal/assistant/runner/testdata/SPIKE.md`, "Mid-turn messages and interrupt".

## Global Constraints

- **Edit only under** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-608-dock-chats-immedia_18f38a390dec4d5b`. Never touch `/tb/Source/Personal/weaver` outside that path.
- **Commits:** stage and commit by path (`git add <paths>`, `git commit -m … -- <paths>`), never `git add -A`, `git add .` or `git commit -a`. Each task names its message prefix. **Never add a `Co-Authored-By` trailer.** Never amend, rebase or reset: each commit is pushed at once.
- **Toolchain:** mise is not installed here; run Go, Node and npm through `nix develop -c`. Whatever compiles or runs tests goes through loom's queue, in the foreground, from the worktree's root: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<command>'`. Web checks: `loom job run -d "web checks" --mem 4 -- nix develop -c /tmp/epic-runner-adevt-608/webcheck.sh`.
- **No breaking API change:** a send without `mode` behaves as today, 409 `assistant_turn_in_flight` while a turn runs included.
- **The modes** are `next_step`, `now`, `when_finished`; the preference key is `chat_send_mode`. A waiting message's states are `held`, `handed`, `failed`. At most **20** waiting messages a chat.
- **On doubt, never write a message a second time.** A waiting message loses its line id only when the runner says `cancelled` of that line, and one that has a line id is never written under another (Task 8, "The line id").
- **`assistant.Event`** (`api/internal/assistant/types.go`), `web/src/api/assistantTypes.ts` and `test/e2e/stubs/assistant/server.mjs` change together; nothing compiles across them. The field names in Task 2 are the contract.
- **New API error keys** (added to all nine locale files under `errors.`): `assistant_send_mode_invalid` (400), `assistant_steer_unavailable` (409), `assistant_message_not_held` (409), `assistant_message_not_waiting` (409), `assistant_waiting_full` (409).
- **Strings:** a key in `web/src/i18n/en.json` goes into `ar de es fr ja ko pt zh` too, really translated, with the same `{{placeholders}}`. Show API errors with `getLocalizedError(err, t, 'fallback.key')`.
- **Logs and the server activity log never hold message text.** Log with `log.Ctx(ctx)`.
- **`CLAUDE.md` files are near their budgets:** add no rule. Task 14 corrects the lines this work makes false and writes the guide.
- Vitest has no DOM, and a tested module must not import `@/api/client`, directly or through its imports. Never use the `title` attribute for a tooltip. Never open a `<Modal>` over the temp chat's.

## Review Focus

1. **A message that arrives as the turn ends**: accepted as waiting a moment after the process became free, it must still be delivered, not wait for a change that never comes. Pinned in Task 7 (`TestAssistant_WaitingAcceptedAsTheTurnEnds`).
2. **A double click** on Send now or Retry, or two tabs doing it: one turn, one message. Pinned in Task 8 (`TestAssistantHandler_RetryTwice`, `TestAssistantHandler_SecondNow`).
3. **A deploy that restarts both containers**, the API before the runner: waiting messages end `failed` once the runner answers, none stays `held`. Pinned in Task 9 (`TestAssistant_ResumeWaitsForTheRunner`).
4. **New chat or close while messages wait**: they go with the chat, and nothing is delivered to the new one. Pinned in Task 9 (`TestAssistantHandler_NewChatDropsWaiting`).
5. **The sender's own tab** gets the event for its message before the answer to its request: one bubble or one row at every moment, never two. Pinned in Task 10 (`adoptUserMessage`) and Task 11 (`assistantWaitingRows`).

---

### Task 1: the probe's hand-over (ADEVT-613)

Done by the controller; no implementer. The probe ran outside the worktree (`/tmp/epic-runner-adevt-608/probe3/out/`).

- [ ] Check the five fixtures for local paths, names, addresses and credentials; read `findings.md` against them.
- [ ] Copy the fixtures to `api/internal/assistant/runner/testdata/`; paste the subsection, the table rows and the eight changed lines into `SPIKE.md`.
- [ ] `make lint-docs`, then commit `[ADEVT-613] Spike: four arrangements for the assistant's send modes`.

---

### Task 2: wire types and the parser (ADEVT-613)

**Files:**
- Modify: `api/internal/assistant/types.go`, `api/internal/assistant/runner/parse.go`, `api/internal/assistant/runner/args.go` (`UserLine`, new `InterruptLine`)
- Modify: `api/internal/assistant/runner/manager.go` (`read` only: use the new return value, behaviour unchanged)
- Test: `api/internal/assistant/runner/parse_test.go`, `args_test.go`

**Interfaces (Produces):**

```go
// types.go
const (
	EventLine        EventType = "line"         // a line's life: LineID, State
	EventIdle        EventType = "idle"         // the process became free with no turn_done to say so
	EventUserMessage EventType = "user_message" // set by the API only: Message
	EventWaiting     EventType = "waiting"      // set by the API only: Waiting, Busy
)
const (
	LineQueued    = "queued"
	LineStarted   = "started"
	LineCancelled = "cancelled"
	LineEnded     = "ended" // LiveLine only
)
// Event gains
	LineID  string          `json:"line_id,omitempty"`
	State   string          `json:"state,omitempty"`
	Stopped bool            `json:"stopped,omitempty"` // on turn_done and text_done
	Busy    bool            `json:"busy,omitempty"`    // on turn_done and waiting: the process is not free
	Message json.RawMessage `json:"message,omitempty"`
	Waiting json.RawMessage `json:"waiting,omitempty"`
	WaitingID string        `json:"waiting_id,omitempty"` // on user_message: the waiting message the stored one was; absent for a plain send (added in Task 7)
// TurnRequest gains
	LineID string `json:"line_id,omitempty"` // the line's uuid; empty: the runner makes one
	Steer  bool   `json:"steer,omitempty"`   // write to the running process as it is, mid-turn too; never start one
// Status and LiveList each gain
	Steer bool `json:"steer,omitempty"`
// LiveConversation gains
	Lines []LiveLine `json:"lines,omitempty"`
type LiveLine struct {
	ID    string `json:"id"`
	State string `json:"state"`
}
type InterruptRequest struct {
	CancelQueued bool `json:"cancel_queued"`
}
type InterruptResult struct {
	Interrupted bool     `json:"interrupted"`
	Cancelled   []string `json:"cancelled,omitempty"` // the line ids dropped
	Killed      bool     `json:"killed,omitempty"`    // no answer came: the process was killed
}

// runner
func UserLine(id, text string) []byte                          // adds top-level "uuid" when id != ""
func InterruptLine(requestID string, cancelQueued bool) []byte // "cancel_queued":true only when set

// Output is what one stdout line means.
type Output struct {
	Events  []assistant.Event
	Line    *LineState     // a command_lifecycle line
	Control *ControlAnswer // a control_response line
	TurnEnd *TurnEnd       // a result line
}
type LineState struct{ ID, State string } // State as Claude Code says it: queued, started, completed, cancelled
type ControlAnswer struct {
	RequestID string
	OK        bool // subtype "success"
	Cancelled []string
}
type TurnEnd struct {
	Lines   []string // user_message_uuids
	Stopped bool
}
func (p *Parser) Line(line []byte) Output
```

**Rules:** `Stopped` is `terminal_reason` `aborted_streaming` or `aborted_tools`, read before `is_error`: a stopped turn gives no `error` event. Its `turn_done` has `Stopped`. An `assistant` line with `"aborted":true` gives its text as `text_done` with `Stopped`; if none came by the stopped `result`, an empty `text_done` with `Stopped` goes before the `turn_done`. The two flags reset with each `result`.

- [ ] **Step 1: Failing tests** in `parse_test.go` (change `parseFixture` to collect `Output.Events`, and add `parseOutputs(t, name) []Output`):
  - `TestParser_InterruptText` (`turn_interrupt_text.jsonl`): the first turn's events end with `text_done{Stopped:true, Text: <the joined deltas>}`, `turn_done{Stopped:true}`; no `error` event in the file; the next turn's `turn_done` has `Stopped` false.
  - `TestParser_InterruptTool` (`turn_interrupt_tool.jsonl`) and `TestParser_InterruptBeforeText` (`turn_interrupt_before_text.jsonl`): the stopped turn ends with `text_done{Stopped:true, Text:""}`, `turn_done{Stopped:true}`.
  - `TestParser_LineStates` (`turn_midturn_uuid.jsonl`): the `LineState`s in order, and the one `TurnEnd` lists both ids. `turn_interrupt_cancel_queued.jsonl`: F goes `queued`, `cancelled`, and a `ControlAnswer` has `OK` and `Cancelled == [F]`.
  - `TestParser_FailedTurnIsNotStopped` (`turn_uuid_not_signed_in.jsonl`): `error{not_signed_in}`, `turn_done{Stopped:false}`, `TurnEnd.Lines` has the line.
  - `args_test.go` `TestUserLine_UUID`: `UserLine("", "hi")` is byte for byte today's line; with an id the object has `"uuid":"<id>"`. `TestInterruptLine`: `{"type":"control_request","request_id":"r1","request":{"subtype":"interrupt"}}` plus a newline, and with `true` the request also has `"cancel_queued":true`.
- [ ] **Step 2: See them fail:** `cd api && go test ./internal/assistant/... -run "TestParser|TestUserLine|TestInterruptLine" -race` (through the queue). Expected: build errors on the new names.
- [ ] **Step 3: Implement.** `manager.go` passes `""` as the line's id for now.
- [ ] **Step 4:** `cd api && go test ./internal/assistant/... -race`. Expected: PASS, every older parser test unchanged but for the helper.
- [ ] **Step 5: Commit** `[ADEVT-613] Runner: read a stopped turn, a line's life and an interrupt's answer`.

---

### Task 3: the runner follows its lines and takes one mid-turn (ADEVT-613)

**Files:**
- Create: `api/internal/assistant/runner/lines.go`, `lines_test.go`
- Modify: `api/internal/assistant/runner/manager.go`, `server.go` (`turn`, `getStatus`)
- Test: `manager_test.go` (the fake `claude`, new tests), `server_test.go`

**Interfaces:**
- Consumes: Task 2's types and `Output`.
- Produces: `conversation.inFlight` is gone; `func (p *process) busy() bool` replaces it everywhere. `Send` returns `ErrNoConversation` for a steer with no process. `Live()` fills `Steer: true`, `TurnInFlight` (busy) and `Lines`. `Status.Steer` is true.

```go
// lines.go: the lines one process was given, oldest first (the last 50 ended ones are kept).
type lineList struct{ lines []assistant.LiveLine }
func (l *lineList) add(id string)
func (l *lineList) known(id string) bool
func (l *lineList) busy() bool // any line not ended
// apply records a lifecycle state and returns the state to announce: LineStarted, LineCancelled
// (a line that ended with no started), or "" for nothing.
func (l *lineList) apply(id, state string) string
// endTurn releases what a result ends: each started line, and each listed one. It returns the listed
// lines that had not reported started (they were taken in).
func (l *lineList) endTurn(listed []string) []string
```

**Rules:**
- A line is recorded before it is written. A `Send` whose `LineID` is known writes nothing and answers as accepted.
- A steer skips `retireStale`, writes to a busy or a free process, and starts none. Without `Steer`, a busy process answers `ErrTurnInFlight`, as today.
- `startTurn` (the buffer's boundary) runs only when the process was free.
- On a `TurnEnd`: for each line `endTurn` returns, emit `line{started}`; if stopped, `cancelPending` (the cards close here, after the stopped `result`, never earlier); then the parser's events, the `turn_done` with `Busy` = still busy. If free, arm the idle timer.
- A `result` that lists nothing while no line has started releases the oldest line, and `endTurn` returns it as taken in, so a Claude Code without lifecycle lines never leaves the process busy.
- When a lifecycle line frees the process outside a `result`, emit `idle` and arm the idle timer. The idle stop checks `!busy()`.
- `approveAll` is not touched by a stopped turn.

- [ ] **Step 1: Teach the fake `claude`** (`fakeClaude` in `manager_test.go`) to read stdin in a goroutine while a turn runs, and to speak the protocol: for a line with a `uuid` it prints `command_lifecycle` `queued`, `started`, and `completed` after the `result`; `result` carries `user_message_uuids`. New script words in the message: `hold` (starts tool `get_items`, then waits for a line `go` or an interrupt), `mute` (never answers a control request), `stoptext` (three deltas, then waits). A line read during `hold` joins the turn; one read during `stoptext` waits and runs next.
- [ ] **Step 2: Failing tests.** `lines_test.go`: `TestLineList` as a table (joined line; waiting line; dropped line; listed but never started; ended line's late `cancelled` announces nothing; the 51st ended line pushes out the first). `manager_test.go`:
  - `TestManager_SteerMidTurn`: `hold`, then a steer `also` → events `line{started, also}`, one `turn_done{Busy:false}`; stdin got two lines.
  - `TestManager_SteerWaitsForItsOwnTurn`: `stoptext` released by a steer that waits → first `turn_done{Busy:true}`, then `line{started}`, then `turn_done{Busy:false}`; the idle timer is armed once, after the second.
  - `TestManager_SteerWithoutAProcess` → `ErrNoConversation`, no process started.
  - `TestManager_SameLineTwice` → the second `Send` returns nil and the fake received the text once.
  - `TestManager_TurnInFlight` still passes unchanged (a send without `Steer`).
  - `TestManager_LiveLines`: `Live()` shows `Steer`, `TurnInFlight` and the line's state while held.
  - `server_test.go` `TestServer_SteerNoConversation`: 404 `no_conversation`; `TestServer_StatusSteer`: `"steer":true` in the status and the live list.
- [ ] **Step 3: See them fail**, **Step 4: implement**, **Step 5:** `cd api && go test ./internal/assistant/... -race -count=3`. Expected: PASS three times.
- [ ] **Step 6: Commit** `[ADEVT-613] Runner: follow each line, take one mid-turn, stay busy until every line has ended`.

---

### Task 4: the runner interrupts a turn; the client (ADEVT-613)

**Files:**
- Create: `api/internal/assistant/runner/interrupt.go`, `interrupt_test.go`
- Modify: `manager.go` (`Config`, `read`), `server.go` (route), `api/internal/assistant/client.go`
- Test: `server_test.go` (`TestServer_Auth`'s list), `api/internal/assistant/client_test.go`

**Interfaces (Produces):**
- `func (m *Manager) Interrupt(ctx context.Context, conv uuid.UUID, cancelQueued bool) (assistant.InterruptResult, error)`
- `Config` gains `StartWait` (default 10 s), `InterruptWait` (5 s), `SettleWait` (2 s), defaulted in `NewManager`.
- Route `POST /v1/conversations/{conv}/interrupt`, body `InterruptRequest`, 200 `InterruptResult`; 400 `bad_body`.
- `func (c *Client) Interrupt(ctx context.Context, conv uuid.UUID, cancelQueued bool) (InterruptResult, error)`, on an `http.Client` of its own with a 30 s timeout. `ErrSteerUnsupported` for a 404 or 405 whose body is not the runner's JSON (an older runner). `SendTurn` maps 404 `no_conversation` to `ErrNoConversation`.

**Rules, in order:** no process, or a free one: `{Interrupted:false}`. Wait until a line has `started` (an interrupt before that drops the opening line too); the process becoming free meanwhile is `{Interrupted:false}`; past `StartWait`, kill. Write `InterruptLine` with a fresh request id. No answer in `InterruptWait`, or an answer not `OK`: kill. Then wait for the turn's `result`, at most `SettleWait` (it may have ended just before). A kill marks the process stopped, so its exit emits an empty `text_done{Stopped}` and `turn_done{Stopped}` instead of `claude_crashed`, waits for the exit (5 s) and answers `{Interrupted:true, Killed:true}`. Waiting uses a `changed chan struct{}` on the conversation, closed and replaced on each line change, turn end, control answer and exit; `m.mu` is never held while waiting.

- [ ] **Step 1: Failing tests** in `interrupt_test.go` (short waits in the harness's `Config`):
  - `TestInterrupt_DuringText`: events end `text_done{Stopped, Text:"<the three deltas>"}`, `turn_done{Stopped, Busy:false}`; the next `Send` runs in the same process (the fake's pid is unchanged).
  - `TestInterrupt_WaitingLineRuns`: a steer waits; a plain interrupt → its `line{started}` follows, in a turn of its own.
  - `TestInterrupt_CancelQueued`: the same with `true` → `Cancelled == [id]`, `line{cancelled}`, never `started`.
  - `TestInterrupt_ApprovalClosedAfterTheStop`: with a pending approval, the fake sees the control request before the approval's answer, and `approval_resolved{cancelled}` comes before `turn_done{Stopped}`.
  - `TestInterrupt_Idle`: `{Interrupted:false}`, nothing written.
  - `TestInterrupt_BeforeTheLineStarted`: the fake delays `started`; the control request is written after it.
  - `TestInterrupt_Mute`: `Killed`, `turn_done{Stopped}`, `process_exited`, no `error` event.
  - `TestInterrupt_KeepsApproveForChat`: approve with `ForChat`, stop, then a write in the next turn asks nothing.
  - `client_test.go` `TestClient_Interrupt`: body, result, and chi's plain `404 page not found` → `ErrSteerUnsupported`.
- [ ] **Step 2: See them fail**, **Step 3: implement**, **Step 4:** `cd api && go test ./internal/assistant/... -race -count=3`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-613] Runner: interrupt a turn, with a kill when no answer comes`.

---

### Task 5: the waiting messages' table (ADEVT-613)

**Files:**
- Create: `api/internal/database/migrations/000131_assistant_waiting_messages.{up,down}.sql` (`make migrate-new name=assistant_waiting_messages`), `api/internal/repository/assistant_waiting.go`, `assistant_waiting_test.go`
- Modify: `api/internal/model/assistant.go`, `api/internal/repository/assistant.go` (`ResetConversation` deletes them in its transaction)
- Create: `api/internal/repository/assistant_waiting_db_test.go` (its `TestDB_` tests run under `make test-db`)

**Interfaces (Produces):**

```go
type AssistantWaitingMessage struct {
	ID, ConversationID, UserID uuid.UUID // ID is a UUIDv7
	Position                   int64
	Mode                       string          // next_step, now, when_finished
	State                      string          // held, handed, failed
	LineID                     *uuid.UUID      // the line it was last written as; nil: not written, or taken back
	Content                    json.RawMessage // as its transcript row's: text, skill?, tags?, picks?
	Line                       string          // the text for Claude Code, rendered when accepted
	Request                    json.RawMessage // text, context, tags and picks as sent, for Retry
	CreatedAt                  time.Time
}

ListWaiting(ctx, conv uuid.UUID) ([]model.AssistantWaitingMessage, error) // by position
AddWaiting(ctx, m *model.AssistantWaitingMessage, first bool) error        // sets ID, Position (max+1, or min-1 when first), CreatedAt
SetWaitingState(ctx, id uuid.UUID, state string, line *uuid.UUID) error
PromoteWaiting(ctx, conv, id uuid.UUID) (bool, error)  // held or handed: mode now, position min-1
CancelWaiting(ctx, conv, id uuid.UUID) (bool, error)   // deletes it if failed, or held with no line id
DeleteWaiting(ctx, conv, id uuid.UUID) error
TakeWaiting(ctx, conv, line uuid.UUID) (*model.AssistantMessage, error) // one transaction: delete the row, insert its user message (a new UUIDv7); nil, nil when no row has the line
FailWaiting(ctx, conv, except uuid.UUID) (bool, error)  // every held or handed row but except
FailWaitingElsewhere(ctx, keep []uuid.UUID) error       // of every conversation not in keep
ClearWaiting(ctx, conv uuid.UUID) error
DeleteMessage(ctx, conv, id uuid.UUID) error            // a user message whose turn never started
```

The table: `conversation_id` and `user_id` cascade; `mode` and `state` have `CHECK`s with the values above; an index on `(conversation_id, position)`; a unique index on `line_id`. A comment names ADEVT-613.

- [ ] **Step 1: Failing tests:** query-text tests as the package does them, and in the database file `TestDB_AssistantWaiting`: order after two adds and one `first`; `PromoteWaiting` moves the last to the front and refuses a `failed` row; `CancelWaiting` refuses a `handed` row and a `held` one with a line id; `TakeWaiting` returns the message once, then nil, and the transcript holds it once; `FailWaiting` spares `except`; `ResetConversation` leaves none; deleting the conversation cascades.
- [ ] **Step 2: See them fail**, **Step 3: implement**, checking each new query with `scripts/pg-scratch.sh` and `PREPARE` (guide: `docs/claude/checking-sql-against-postgres.md`).
- [ ] **Step 4:** `cd api && go test ./internal/repository/... ./internal/database/... -race`, then only the new database test: `loom job run -d "waiting table db test" --mem 3 -- nix develop -c /tmp/epic-runner-adevt-608/dbtest.sh '^TestDB_AssistantWaiting'` (the repository's `scripts/db-test.sh` with a filter). Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-613] A table for the assistant's waiting messages`.

---

### Task 6: the API's turn state: announced messages, running tools, a stopped reply (ADEVT-613, ADEVT-622)

No modes yet: this task changes what one turn stores, publishes and shows.

**Files:**
- Modify: `api/internal/service/assistant.go` (`AssistantRepo`, `assistantState`, `Conversation`, `send`, `handle`, `processGone`), `assistant_hub.go`
- Create: `api/internal/service/assistant_turn_state.go` (the new state helpers)
- Test: `api/internal/service/assistant_test.go`, `api/internal/handler/assistant_test.go` (both files' repository fakes gain `DeleteMessage`; the hub's test goes beside `TestAssistantHub`)

**Interfaces (Produces):**

```go
type AssistantRunningTool struct {
	ToolUseID string `json:"tool_use_id"`
	Tool      string `json:"tool"`
	Summary   string `json:"summary"`
}
// AssistantConversationView gains
	RunningTools []AssistantRunningTool `json:"running_tools"` // [] when none
// assistantState: toolSummary becomes tools []AssistantRunningTool, in start order; new fields
	opening   *openingLine // a plain send's line until it has started
	procFree  bool         // the runner's process has nothing to do
	lastStop  bool         // the last turn of this busy stretch was stopped
type openingLine struct {
	line      uuid.UUID
	message   *model.AssistantMessage
	announced bool
}
func (s *AssistantService) publishUserMessage(conv uuid.UUID, m *model.AssistantMessage)
```

**Rules:**
- **The hub** keeps events with `Seq == 0` in its ring in publish order. `subscribe(after)` returns everything that follows the last ring entry whose `Seq` is over 0 and at most `after` (the whole ring when there is none), so a snapshot published between a tab's view and its stream is not lost.
- **`send` stores the user message before `SendTurn`**, with its row id as the turn's `LineID`, and deletes it (`DeleteMessage`) when the send fails. The resets of the partial text and pending approvals move to the claim, before `SendTurn`.
- **`user_message` is published once:** after `SendTurn` succeeded (after any `hub.reset`, before `startConsumer`), or by `handle` when the turn's first event wins that race; `process_exited` does not count as one.
- **`text_done` with `Stopped`:** its text is the event's, else the partial text so far; it is stored as `{"text":…,"interrupted":true}` and published with that text. It does not set `lastReply`.
- **`turn_done`:** clears the partial text, the running tools and the pending approvals. With `Busy` the turn stays in flight, nothing is judged and no run ends. Either way it clears `opening`: an older runner sends no `line` events. Without it, the process is free: today's end, but a stretch whose last turn was stopped is not judged. `idle` is the same end without a turn's.
- `processGone` clears the running tools and `opening`.

- [ ] **Step 1: Failing tests.**
  - `TestHub_ReplaysUnsequenced`: publish seq 1, a snapshot, seq 2; `subscribe(1)` gives the snapshot and 2; `subscribe(2)` gives nothing; `subscribe(0)` gives all three.
  - Handler: `TestAssistantHandler_UserMessageAnnounced`: a second stream on the same chat gets `user_message` with the stored id before the turn's first event, and once. `TestAssistantHandler_SendFailureStoresNothing`: the runner refuses → 503 and an empty transcript. `TestAssistantHandler_MessageStoredBeforeTheReply`: the runner's reply is handled before `SendTurn` returns → the question still sorts first.
  - `TestAssistantHandler_RunningTools`: two `tool_started` → the view lists both in order with their summaries; one finishes → one left; `turn_done` → `[]`.
  - `TestAssistantHandler_StoppedReplyStored`: deltas `Look`, `ing`, then `text_done{Stopped}` with no text and `turn_done{Stopped}` → the view's last message is `{"text":"Looking","interrupted":true}`; the same with no deltas gives `"text":""`.
  - Service: `TestAssistant_BusyTurnDoneKeepsTheTurn`, `TestAssistant_IdleFrees`, `TestAssistant_StoppedStretchNotJudged`, `TestAssistant_StretchJudgedOnceOnItsLastReply`.
- [ ] **Step 2: See them fail**, **Step 3: implement**, **Step 4:** `cd api && go test ./internal/service/ ./internal/handler/ -run Assistant -race`, then both packages whole. Expected: PASS, no existing assistant test changed in what it asserts about the browser's contract.
- [ ] **Step 5: Commit** `[ADEVT-613] Assistant: announce a user message, show running tools, keep a stopped reply`.

---

### Task 7: three modes and the waiting list (ADEVT-613)

**Files:**
- Create: `api/internal/service/assistant_waiting.go`, `assistant_waiting_test.go`
- Modify: `api/internal/service/assistant.go` (`AssistantRunner`, `SendMessage`, `Conversation`, `handle`), `api/internal/handler/assistant.go` (`assistantSendRequest`, `send`), the nine locale files (the five error keys)
- Test: `api/internal/handler/assistant_test.go`

**Interfaces (Produces):**

```go
// AssistantSendInput gains
	Mode string // "", next_step, now, when_finished
type AssistantSendResult struct { // one of the two
	Message *model.AssistantMessage
	Waiting *AssistantWaitingView
}
func (s *AssistantService) SendMessage(ctx, info, conv, in AssistantSendInput) (*AssistantSendResult, error) // Send keeps its signature
type AssistantWaitingView struct {
	ID    uuid.UUID                   `json:"id"`
	Text  string                      `json:"text"`
	Mode  string                      `json:"mode"`
	State string                      `json:"state"`
	Skill *model.AssistantSkillRef    `json:"skill,omitempty"`
	Tags  []model.AssistantStoredTag  `json:"tags,omitempty"`
	Picks []model.AssistantStoredPick `json:"picks,omitempty"`
}
// AssistantConversationView gains
	Waiting  []AssistantWaitingView `json:"waiting"`   // [] when none
	CanSteer bool                   `json:"can_steer"`
// AssistantRepo gains Task 5's waiting methods

// nextWaiting picks the row that may go now, or -1: none while one is handed or an opening line has not
// started; else the first held row that is now or next_step with no approval waiting, or when_finished
// with the process free.
func nextWaiting(rows []model.AssistantWaitingMessage, free, approvalWaits, unstarted bool) int
func (s *AssistantService) canSteer(ctx context.Context, conv uuid.UUID) bool // Live().Steer within 2 s, and no run on the chat; false on an error
func (s *AssistantService) publishWaiting(ctx context.Context, conv uuid.UUID) // the whole list and Busy, under the view lock
func (s *AssistantService) deliver(ctx context.Context, conv uuid.UUID)         // takes the conv lock; hands at most one row
```

Split `send` into `send` (takes the conv lock) and `sendLocked`, and the rendering of a message (skill, tags, picks, preamble, `joinTurn`) into one function both a plain send and a waiting message use, so the two never differ.

**Rules:**
- **A send with a mode:** an unknown mode is `assistant_send_mode_invalid`. No turn in flight: a normal send (201); if another send claims the chat first, decide again. A turn in flight: `canSteer` false gives `assistant_steer_unavailable`; 20 rows give `assistant_waiting_full`; else add the row under the view lock, publish `waiting`, start `deliver`, answer 202. Mode `now` is added first in the list; its interrupt is Task 8's, and until then it is handed as a next step.
- **All changes to the list happen under the view lock** and end in `publishWaiting`: `AddWaiting` takes no lock on the chat's row, so without it an add during New chat would land in the new chat. **A change that follows an unlocked wait** (what `deliver` does after `SendTurn` or `Live` answered) lists the rows again first and touches the row only if it is still `handed` under the same line id: meanwhile it may have been read, failed, cancelled or dropped, and `SetWaitingState` checks nothing.
- **`deliver`**, holding the conv lock: under the view lock pick with `nextWaiting`, give the row a new line id (or keep the one it has: an unknown write), set `handed`, set the turn in flight; when the process was free also start a turn generation and `startJudgedTurn`, as a send does. Then `SendTurn{Text: Line, LineID, Steer: true}`. Nothing to hand while the turn was kept in flight for it: clear the flag and publish.
- **`deliver` is started** after an accept, a line `started`, an approval resolved, a `turn_done` or `idle` that frees the process, and by the retry timer.
- **A failed `SendTurn`** asks `Live`, whatever the error: the process is gone → as the rule for one says below; the line is listed → it stays `handed`; else → `held`, or `failed` for a refusal it would repeat. The line id is kept every time (Task 8, "The line id"): a write can still arrive, and the runner writes a line id it knows only once. `deliver` runs again after 5 s (`s.afterFunc`).
- **`line{started}`:** the opening line → clear `opening`; else `TakeWaiting`, publish `user_message` and `waiting`, and note the message as the turn's prompt for the judge. **`line{cancelled}`** of a row: `failed` (Task 8 adds the case of our own `cancel_queued`). An id no row has is ignored. A `user_message` for a taken row carries its id as `waiting_id`, so the browser never matches a stored message to the list by text.
- **A failed query** never strands a row: it arms the 5 s retry, and `deliver` first settles a row left `handed` from the state `Live` gives its line (gone process, by the next rule, or `cancelled`: `failed`; not listed: `held`, line id kept; `started` or `ended` with all events handled: taken into the transcript; else left for its events). One function, which Task 9 uses too.
- **A process that is gone** fails the messages it left unread in one place, `processGone`, crashed or not: before it frees the turn, then it publishes the list. While the chat's events are followed (it has a consumer, of whatever epoch), no delivery fails a row because the process is not listed: a message that was read would show `failed`, and Retry would send it twice. With no consumer it fails them at once. If the query fails, the retry settles the rows, and so does a plain send that comes first, before it starts a new process. A stream that breaks as the process ends is read once more in the same epoch before it counts as a crash: the runner still has the last events. Five reads in a row that bring no event, with the runner saying the process is gone, count as one.
- **`turn_done`/`idle` that frees the process:** if a row is `handed` or `nextWaiting` finds one, the turn stays in flight and the event is published with `Busy`, so the panel and the tab list never flash idle.

- [ ] **Step 1: Failing tests.** `TestNextWaiting` as a table: a next step overtakes an earlier when-finished; two when-finished go only when free, in order; `now` first; none while one is handed, an approval waits (next step and now) or the opening line has not started; `failed` rows are skipped. Handler tests, each checking what the runner got (`ahtRunner` records `TurnRequest`s), the answer, the view and the events:
  - `TestAssistantHandler_NextStepMidTurn`: 202 `{id,text,mode:"next_step",state:"handed"}`; the runner got `Steer`, a line id, and the text rendered with its tag block; on `line{started}` the view's `waiting` is `[]` and the message is the transcript's last.
  - `TestAssistantHandler_WhenFinished`: 202 `held`; nothing sent until `turn_done`; then sent once, and `turn_in_flight` never reads false in between.
  - `TestAssistantHandler_TwoHeldGoInOrder`, `TestAssistantHandler_NextStepWaitsForTheApproval`, `TestAssistantHandler_ModeWithNoTurn` (201), `TestAssistantHandler_NoModeMidTurn` (409, unchanged), `TestAssistantHandler_ModeInvalid`, `TestAssistantHandler_OldRunner` (`Live` without `steer`: 409 `assistant_steer_unavailable`, `can_steer` false), `TestAssistantHandler_ModeDuringARun` (the same key), `TestAssistantHandler_WaitingFull` (the 21st).
  - `TestAssistant_WaitingAcceptedAsTheTurnEnds`: `turn_done` is handled between the mode check and the insert → the row is handed.
  - `TestAssistant_FailedWrite` as a table over the cases above; one with no answer is written again with the same line id.
  - `TestAssistant_FailedWriteAfterTheExit`: `process_exited` is handled while `SendTurn` is out, then `SendTurn` fails → the row stays `failed`, and nothing is written again.
  - `TestAssistantHandler_ProcessExitFailsWaiting`: one held and one handed row → both `failed` in the view and in the `waiting` event.
  - `TestAssistant_CancelledLineOfAnother`: `line{cancelled}` with no interrupt of ours → `failed`.
- [ ] **Step 2: See them fail**, **Step 3: implement**, **Step 4:** both packages with `-race -count=2`; `loom job run … webcheck.sh` for the locale keys. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-613] Assistant: a message mid-turn in three modes, held in a waiting list`.

---

### Task 8: Stop, now, cancel, retry (ADEVT-613)

**Files:**
- Create: `api/internal/service/assistant_interrupt.go`
- Modify: `api/internal/handler/assistant.go` (`Routes`, the handlers), `api/cmd/server/agent_routes.go` (`agentClosedRoutes`), `api/cmd/server/router_test.go` (`TestRouter_BuildsAndWalks`: 429 → **437**)
- Test: `api/internal/handler/assistant_test.go`

**Interfaces (Produces):** each route for both families, `/conversation/…` and `/conversations/{conversationId}/…`:

| Route | Service method | Answer |
|---|---|---|
| `POST …/interrupt` | `Interrupt(ctx, info, conv) (bool, error)` | 200 `{"interrupted":bool}` |
| `POST …/waiting/{waitingId}/cancel` | `CancelWaiting(ctx, info, conv, id) error` | 204; 409 `assistant_message_not_held` |
| `POST …/waiting/{waitingId}/now` | `SendWaitingNow(ctx, info, conv, id) error` | 200 `{}`; 409 `assistant_message_not_waiting` |
| `POST …/waiting/{waitingId}/retry` | `RetryWaiting(ctx, info, conv, id) (*AssistantSendResult, error)` | as a send; 409 `assistant_message_not_waiting` |

`waitingId` that is not a UUID is a 400. `AssistantRunner` gains `Interrupt(ctx context.Context, conv uuid.UUID, cancelQueued bool) (assistant.InterruptResult, error)`; so do `ahtRunner` and `asvRunner`. It also gains `Line(ctx context.Context, conv, line uuid.UUID) (assistant.LineAnswer, error)`, for the runner's new `GET /v1/conversations/{conversation}/lines/{line}` → 200 `{"epoch","last_seq","state","after"}`, and `TurnAccepted` carries the same four fields. `assistantState` gains `stopping bool` (an interrupt is out), `takingBack bool` (it carries `cancel_queued`), `nowID uuid.UUID` (the now message it is for), `retrying map[uuid.UUID]bool`.

**Rules:**
- **The line id** (found while building; it wins over every other rule here): a waiting message loses its line id only when the runner says `cancelled` of that line, and a message that has one is never written under another. Claude Code ignores a line id it has finished, so writing twice under one id is safe and under two is not.
- **The runner remembers a chat's lines** across its processes, for as long as it runs itself: every line that is not over and the last 50 that are, each with its state and `after`, the sequence number its events follow. A line still queued when its process ends is forgotten (an earlier runner's process may have read it), so `cancelled` always means that Claude Code dropped it unread; one reported `completed` with no `started` was read before, and is announced `started`, then ended. `Send` writes no line it knows, steer or not, and answers as `Line` does. `state` "" is a line it was never given, or has forgotten.
- **After a send with no answer, and before a Retry of a row with a line id, the runner is asked** (`followLine`): `queued`, `started` or `ended` → the line was given, so it is followed as if its send had been answered, and nothing is sent (a Retry answers 409 `assistant_message_not_waiting`); `cancelled` → a new line id; "" → the same line id; no answer → nothing changes. The turn stays in flight until the events up to the answer's `last_seq` are handled. An exit at or before the line's `after` is an earlier process's and is read past (`olderExits`).
- **The key a send minted** is revoked at once only when the runner answered.
- **During a run** (a run's mark on the chat) interrupt, now and retry are `assistant_steer_unavailable`; cancel works on a `failed` row at any time. With an older runner they are too.
- **Stop:** no turn in flight → false. `stopping` already → true, with nothing done. Else set it, take the conv lock, `Interrupt(false)`, clear it, start `deliver`.
- **Now** (a send with mode `now` in a turn, or Send now on a row, promoted first): if another now's interrupt is out, only the list order matters: that one's delivery picks the front row. Else take the conv lock and, if a turn still runs, `Interrupt(true)`; each id in `Cancelled` still `handed` goes back to `held` with no line id; then `deliver`. A failed interrupt is logged and the message goes as a next step.
- **`line{cancelled}` while `takingBack`:** the row goes back to `held` with no line id, whichever of the event and the route's answer comes first; the other then finds no row with that line.
- **Killed during a now:** `FailWaiting` spares `nowID`. Wait until the exit's events are handled (5 s at most), ask the runner about the message's line if it has one (`cancelled`: a new id; "" on the same epoch for a `handed` row: the same id; anything else: it may have been read, so it is `failed`), then send the now message through `sendLocked`, rendered again from `Request` with this caller, and delete its row; if that fails the row is `failed`. The send's answer is then the 201 with the stored message.
- **Retry:** `retrying` admits one at a time (a second gets `assistant_message_not_waiting`). Render from `Request` with the caller's credentials and send with mode `next_step`; in a busy chat one statement puts the failed row back as `held` at the end of the list, with its own id and its line id, so no failed query can lose or copy it; after a plain send succeeded the row is deleted. A refusal leaves the failed row.
- **While a Retry's or a now-after-a-kill's message is stored and its row not yet deleted,** the row is left out of the view and of the published list (it is back when the send fails), and the message's `user_message` carries its `waiting_id`: a tab that loads in those seconds shows it once.

- [ ] **Step 1: Failing handler tests:**
  - `TestAssistantHandler_Interrupt`: true, the runner got `cancel_queued` false; after `turn_done{Stopped}` the next send is a 201. With nothing running: false and no call to the runner.
  - `TestAssistantHandler_InterruptCancelsTheApproval`: the runner's `approval_resolved{cancelled}` closes the card in the view.
  - `TestAssistantHandler_NowMidTurn`: a next step is handed, a when-finished held, then `now` → the runner sees, in order, `Interrupt(true)`, then the now line, then (as each starts) the next step under a **new** line id, then the when-finished.
  - `TestAssistantHandler_SecondNow`: sent while the first's interrupt is out → one interrupt; the second is written first.
  - `TestAssistantHandler_StopWhileNowIsOut` → true, one interrupt, the message still goes.
  - `TestAssistantHandler_SendWaitingNow` on a held row; on a read one → 409.
  - `TestAssistantHandler_CancelWaiting`: held → 204 and never delivered at `turn_done`; handed → 409; failed → 204.
  - `TestAssistantHandler_RetryWaiting`: failed, idle chat → 201, the row gone; failed, busy chat → 202. `TestAssistantHandler_RetryTwice`: two at once → one accepted, the runner got the text once.
  - `TestAssistantHandler_NowAfterAKill`: `Killed` → the message starts a new process with `resume_session_id`; the other rows are `failed`.
  - `TestAssistantHandler_SteerDuringARun`: each of the three → `assistant_steer_unavailable`.
  - `TestAssistantHandler_RetryAfterALostAnswer`: the answer is lost and the line was read → a second Retry sends nothing, the message is in the transcript once.
  - `TestAssistant_NoMessageIsReadTwice` (service): seeded random runs of sends, Retry, Send now, Stop, lost answers, late requests, crashes, runner restarts and one failed query, against a fake runner with Claude Code's rules on line ids; then no message was read twice (unless a crash cut the turn and a person pressed Retry), no chat is busy with nothing running, none is lost or in both places, and a Retry of every failed one ends with each in the transcript once.
- [ ] **Step 2: See them fail**, **Step 3: implement** (the eight keys in `agentClosedRoutes` are `"POST /api/v1/assistant/conversation/interrupt": true` and so on), **Step 4:** `cd api && go test ./internal/service/ ./internal/handler/ ./cmd/server/ -race`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-613] Assistant: stop a turn, send now, cancel and retry a waiting message`.

---

### Task 9: restarts, crashes and closed chats (ADEVT-613)

**Files:**
- Modify: `api/internal/service/assistant.go` (`handle`, `processGone`, `NewChat`, `closeConv`, `stopKeyed`, `ResumeConsumers`), `api/cmd/server/main.go` (the startup goroutine)
- Test: `api/internal/service/assistant_waiting_test.go`, `api/internal/handler/assistant_test.go`

**Interfaces (Produces):** `func (s *AssistantService) ResumeUntilReachable(ctx context.Context)`: calls `ResumeConsumers`, and on an error waits 2 s, doubling to 30 s, and tries again until it works or `ctx` ends.

**Rules:**
- **The line id** (Task 8's first rule) holds here too: nothing in this task clears one. A row failed by mistake is then harmless, since its Retry asks the runner before it sends.
- **A crash in `processGone`** (the runner lost the process, so no `process_exited` comes) already fails the unread rows and publishes the list (Task 7); it spares `nowID` (Task 8). `stopKeyed` fails them in the step that drops the state, since its chat stays open and its consumer is gone, and spares none: with the state gone no now is left to decide. The crash's two events count in the view's `last_seq`: today they do not, so every later load gets the stored error a second time.
- **New chat and close** delete the rows (`ResetConversation`, `ClearWaiting`) under the view lock, together with dropping the state, so a `deliver`, an add, a cancel or a Retry that was waiting finds nothing; then the empty list is published. `retrying` and `unlisted` keep no id of a row that went with its chat.
- **A message stored as a turn whose row was not yet deleted** when the API stopped would be in the transcript and on the list. `storeTurn` therefore writes the row's id into the stored content as `waiting_id`, and startup first deletes every waiting row that a user message of its chat names. Before any chat is resumed: a replayed `started` would store the message a second time.
- **`ResumeConsumers`:** a conversation that already has a consumer counts as resumed and is not touched. For each one the runner lists live on the recorded epoch: `olderExits` is the listed `last_seq` (an exit up to there is an earlier process's; without it the replay of one ends the consumer), a listed `queued` line no row has becomes `opening`, `recheck` is set, the consumer starts, then `deliver`. `deliver`'s own settling (`settleWaiting`) does the rest by what the list says of each row's line: read → the replay's `started` takes it into the transcript in its place; `cancelled` → `failed`; not known → `held`, and written again under the same line id. `FailWaitingElsewhere` covers every other conversation: `failed`, line ids kept.
- **Startup order** stays: `Recover` once, then `ResumeUntilReachable` in place of `ResumeConsumers`, but the run dispatcher must not wait for an unreachable runner: start it after the first try, as today.

- [ ] **Step 1: Failing tests:**
  - `TestAssistant_ResumeWaiting` as a table: still queued → stays `handed`, taken at its `started`; read and finished while the API was away → one transcript row, before the reply, never `failed`; a `failed` row whose line was read → the same; listed `cancelled` → `failed`, no line id; not known to a live chat → written again under the same line id, once; held with a free process → delivered; the process ended meanwhile → `failed` with its line id, and Retry of a read one sends nothing and brings the message and its reply; the runner started over → `failed` with its line id, and Retry sends under it.
  - `TestAssistant_ResumePastAnOlderExit`: the replay holds the exit of the process before the live one → the consumer reads on.
  - `TestAssistant_RestartDuringARetry`: the message is stored and its row still there → after the start it is in the transcript once and not on the list, also when the runner lists its line `started`.
  - `TestAssistant_ResumeWaitsForTheRunner` (`Live` fails twice, then answers a new epoch → every row `failed`, and a chat that got a new consumer meanwhile keeps its state and key); `TestAssistant_CrashFailsWaiting`; `TestAssistant_SettingChangeFailsWaiting`; `TestAssistantHandler_NewChatDropsWaiting` and `TestAssistantHandler_CloseDropsWaiting` (nothing reaches the runner afterwards; an add that waited for the lock finds the new chat empty).
  - `TestAssistant_NoMessageIsReadTwice` gains the step "the API restarts" (a new service on the same repository and runner, then `ResumeConsumers`), with the same checks at the end.
- [ ] **Step 2: See them fail**, **Step 3: implement**, **Step 4:** `cd api && go test ./... -race` with `--mem 4` and `GOFLAGS=-p=2`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-613] Assistant: waiting messages across a restart, a crash and a closed chat`.

---

### Task 10: the panel's transcript and what the assistant is doing (ADEVT-614, ADEVT-622)

**Files:**
- Modify: `web/src/api/assistantTypes.ts`, `web/src/utils/assistantTranscript.ts` (+ test), `web/src/hooks/useAssistant.ts`, `web/src/components/assistant/AssistantMessageList.tsx`, `AssistantChatPane.tsx`, `TempChatModal.tsx`, the nine locale files
- Create: `web/src/components/assistant/WorkingLines.tsx`

**Interfaces (Produces):**

```ts
// assistantTypes.ts: event types 'line' | 'idle' | 'user_message' | 'waiting'; AssistantEvent gains
//   line_id?, state?, stopped?, busy?: boolean, message?: AssistantMessage, waiting?: AssistantWaitingMessage[]
export interface AssistantRunningTool { tool_use_id: string; tool: string; summary: string }
export interface AssistantWaitingMessage {
  id: string; text: string; mode: ChatSendMode; state: 'held' | 'handed' | 'failed'
  skill?: AssistantInvokedSkill; tags?: AssistantStoredTag[]; picks?: AssistantStoredPick[]
}
// AssistantConversationView gains optional running_tools?, waiting?, can_steer? (an older API omits them)
// AssistantMessageContent gains interrupted?: boolean

// assistantTranscript.ts: TranscriptItem gains stopped?: boolean; TranscriptState gains
//   tools: AssistantRunningTool[] (replaces toolSummaries), waiting: AssistantWaitingMessage[], canSteer: boolean
export function adoptUserMessage(s: TranscriptState, sends: PendingSend[], chat: string, m: AssistantMessage):
  { state: TranscriptState; sends: PendingSend[] }
export function waitsForApproval(s: TranscriptState): boolean
```

**Rules:**
- `user_message` and `waiting` have `seq` 0: `applyAssistantEvent` handles them before its `seq <= lastSeq` check and leaves `lastSeq` alone. `waiting` replaces the list and sets `turnInFlight` to `busy`. `user_message` marks the turn running and goes through `adoptUserMessage` in the hook (the sends live there): a message already shown changes nothing; else the chat's first send with that id, or with no id and the same trimmed text, is replaced in place by the stored message and leaves the list; else it is appended.
- A `turn_done` or an `idle` ends `turnInFlight` unless it has `busy`. Both a `turn_done` and an `idle` empty `tools`.
- `text_done` with `stopped`, and a stored message with `interrupted`, give an item with `stopped`.
- A `turn_done` without `busy` while `canSteer` is false reloads the view once: a chat opened during a run learns it can steer again.
- **Drawing:** the list's root has `aria-busy={turnInFlight}` (E2E's signal that the assistant is idle). `WorkingLines` replaces the "Thinking" block: an approval that waits gives only `assistant.waitsApproval` (`data-testid="assistant-waits-approval"`); else one line per running tool, `summary || tool`, with a spinner (`assistant-running-tool`); else, with no partial text, today's line (`assistant-working`). A stopped item draws `assistant.stopped` under its text, or alone when the text is empty (`assistant-stopped`).
- New strings: `assistant.stopped` "Stopped", `assistant.waitsApproval` "Waiting for your approval".

- [ ] **Step 1: Failing tests** in `assistantTranscript.test.ts`: a second tab (no sends) gets the question and `turnInFlight`; the sender's tab shows one item before and after the POST answers, in either order; two sends with the same text from two tabs end as two items; a message applied twice is one; `waiting` applied after an older sequence number still applies; `turn_done{busy}` keeps the turn; two tools in order, one finishing leaves the other, a reload restores them from `running_tools`; a stopped reply with and without text; a view from an older API (none of the new fields) gives empty lists and `canSteer` false.
- [ ] **Step 2: See them fail**, **Step 3: implement**, **Step 4:** `webcheck.sh`. Expected: typecheck, lint and Vitest pass.
- [ ] **Step 5: Commit** `[ADEVT-622] Assistant panel: running tools, the approval it waits for, a stopped reply, the same question in every tab`.

---

### Task 11: waiting rows for the assistant (ADEVT-614)

**Files:**
- Create: `web/src/utils/waitingRow.ts` (the `WaitingRow` type, moved from `agentSends.ts`), `web/src/utils/assistantWaiting.ts` (+ test), `web/src/hooks/useAssistantWaiting.ts`
- Modify: `web/src/utils/agentSends.ts` and every importer of `WaitingRow`, `web/src/components/chat/WaitingRows.tsx`, `web/src/api/assistant.ts`, `web/src/hooks/useAssistant.ts`, `AssistantChatPane.tsx` and `TempChatModal.tsx` (their `confirmSend` calls become `acceptSend`, nothing else yet), the nine locale files

**Interfaces (Produces):**

```ts
// waitingRow.ts: WaitingRow as it is, plus
  /** A next-step message that waits for an approval to be answered. */
  forApproval?: boolean
// assistantWaiting.ts
export function assistantWaitingRows(waiting: AssistantWaitingMessage[], sends: PendingSend[], approvalWaits: boolean, endedText: string): WaitingRow[]
// api/assistant.ts: sendAssistantMessage(id, text, context, tags, picks, mode?: ChatSendMode | null) returns
export type AssistantSendAnswer = { message: AssistantMessage } | { waiting: AssistantWaitingMessage } // by the status, 201 or 202
interruptAssistant(id): Promise<boolean>; cancelWaitingMessage(id, waitingId); sendWaitingNow(id, waitingId); retryWaitingMessage(id, waitingId)
// useAssistant.ts: PendingSend gains mode?: ChatSendMode; row?: boolean
beginSend(chat, text, tags, picks, mode?: ChatSendMode | null): string // a row when that chat's turn runs and it can steer, else a bubble
acceptSend(key: string, answer: AssistantSendAnswer): void             // replaces confirmSend
// useAssistantWaiting(conversationId, reload): { stop, stopping, notice, acting, actions: WaitingRowActions }
```

**Rules:** a list entry gives kind `waiting` with `held`, or `why = endedText` when `failed` (then `retry: 'same'`); a `row` send with no answer yet gives `sending`, unless the list holds an entry with its text and mode that no other send claims, so the event and the answer never show it twice. `acceptSend` with a waiting answer puts it in the list if the list lacks it, and drops the send, bubble or row; with a message it does what `confirmSend` did, and drops a row. `drawSend` and `withUnconfirmed` skip `row` sends. A 409 `assistant_message_not_held` or `…_not_waiting` reloads the transcript and says nothing: the message was read. Any other failure shows in `notice` with `getLocalizedError(err, t, 'agent.reply.actionFailed')`.

`WaitingRows` shows `chat.waiting.forApproval` in place of the mode for `forApproval`. Strings: `chat.waiting.forApproval` "Waits for the approval", `assistant.waiting.ended` "the assistant stopped before reading it"; reworded in every locale: `chat.send.hint.next_step` "Read at the next step", `chat.send.idle` "Idle: every mode sends at once.". Search `test/e2e/tests/` for the old texts.

- [ ] **Step 1: Failing tests** in `assistantWaiting.test.ts`: the mapping of each state and mode; order kept; a `sending` send hidden once its entry is listed, and only one of two equal ones; `forApproval` only on a held `next_step`. In `assistantTranscript.test.ts`: `row` sends are not drawn as bubbles.
- [ ] **Step 2: See them fail**, **Step 3: implement**, **Step 4:** `webcheck.sh`. Expected: PASS, `agentSends.test.ts` unchanged but for its import.
- [ ] **Step 5: Commit** `[ADEVT-614] Waiting rows for the assistant, from the server's list`.

---

### Task 12: the box stays open (ADEVT-614)

**Files:**
- Modify: `web/src/components/assistant/AssistantInput.tsx`, `AssistantChatPane.tsx`, `TempChatModal.tsx`, `AssistantMessageList.tsx`

**Interfaces:**
- Consumes: Task 11's hook and functions; `useSendMode`, `defaultSendMode`, `CHAT_SEND_MODES`; `MessageBox`'s `sendMenu` and `stop` as `web/src/components/agent/ReplyBox.tsx` passes them.
- `AssistantInput`: `onSend: (text: string, tags: AssistantStoredTag[], opts: { mode: ChatSendMode | null }) => Promise<boolean>`; new props `sendMenu?` and `stop?`, passed on. `doSend(text, tagged, opts: { mode?: ChatSendMode | null; withPicks?: boolean } = {})` in both hosts. `AssistantMessageList` gains `waiting?: ReactNode`, drawn after the working lines.

**The trap:** the box calls `onSend(text, tags, mode)`. When `doSend`'s third parameter was a boolean `withPicks`, the mode landed there and screen picks were dropped, with the type check and Vitest green (fixed in `6957677`). An object as the third argument makes that a type error; keep it one, and replace the comment in `AssistantInput` that explains the two-argument call.

**Rules:** with `canSteer`: `busy` is false while a turn runs, `sendMenu` is always there with `idle: !turnInFlight`, `stop` while a turn runs, and the mode goes with every send. Without it: `busy` as today, no menu, no Stop, no mode. The temp chat's `busy` keeps `createTemp.isPending`. Retry under an error sends no mode and no picks. A mid-turn send scrolls to its row as a send does. The action notice shows in a `role="status"` line under the box, as in `ReplyBox`.

- [ ] **Step 1: Implement** (no DOM tests here; Task 13's E2E covers it).
- [ ] **Step 2:** `webcheck.sh`, and `grep -rn "confirmSend" web/src` finds nothing. Expected: PASS.
- [ ] **Step 3: Commit** `[ADEVT-614] Assistant panel and temp chat: send while it replies, Stop, waiting messages`. The assistant specs that wait for the box to be enabled no longer mean "turn over" until Task 13.

---

### Task 13: the stub and the E2E (ADEVT-614, ADEVT-622)

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts`, `test/e2e/playwright.config.ts`, `test/e2e/CLAUDE.md` (its list of the assistant's projects), and the specs that wait for `assistant-input` to be enabled: `assistant.spec.ts`, `assistant-agentic-workflow.spec.ts`, `assistant-agents-dock.spec.ts`, `assistant-screens.spec.ts`, `assistant-waiting.spec.ts` in `test/e2e/tests/admin/`
- Create: `test/e2e/tests/admin/assistant-steer.spec.ts`

**The stub** behaves as Tasks 3 and 4 made the runner: lines with states and `line` events; `steer` in the status, the live list and on a turn; a line mid-turn joins at the turn's next step, or runs next when the turn has none left; `POST …/interrupt` with `cancel_queued`; a stopped turn's `text_done{stopped}` and `turn_done{stopped}`; `busy`; `tool_started` before an approval, as the real runner sends it. The same line id twice is taken once, also by the chat's next process; `GET /v1/conversations/{conversation}/lines/{line}` says what became of one (Task 8, "The runner remembers a chat's lines"), and a send's answer carries the same `state` and `last_seq`. A new `/__stub/lines?conversation=` lists what each chat was given. New controls: `hold tool` in a message holds `get_items` open until `/__stub/release`; `POST /__stub/steer {on}` for an older runner.

**The turn's end:** add `untilIdle(panel)` to `lib/assistant.ts` (`assistant-messages` has `aria-busy="false"`) and use it wherever a spec waited for the input to be enabled as a sign that the turn ended. Leave the waits that mean "the box can be typed in".

**The new spec** runs as its own project `admin-assistant-steer`, after the one that ends the chain today (`admin-agent-users`; read the chain again first), named in `chromium-setup`'s `dependencies` and in `admin`'s `testIgnore`, its `testMatch` anchored to the file with its directory. It has an admin of its own (`createAssistantAdmin`), since it saves `chat_send_mode`.

- [ ] **Step 1: Write the tests:**
  - a next step while a tool runs: the row shows "Next step", goes when read, and the message is in the transcript once, before the reply;
  - when finished: held, survives a reload, Cancel removes it and it never reaches the stub; a second one is delivered at the turn's end;
  - now, by Ctrl+Enter and by Send now on a row: the turn stops, "Stopped" shows, the message is answered;
  - Stop and Escape: the text so far stays with "Stopped" under it, also after a reload; Escape with the `/` picker open closes only the picker;
  - the default mode from the Send menu is saved and used by Enter;
  - two pages on one chat: the question, the waiting row and its end show on both without a reload;
  - a reload while `hold tool` runs: its line is back; with an approval waiting, only the approval line shows, and a next step waits for it, then goes;
  - the temp chat: a next step, Stop, and Escape stops the turn without closing the dialog;
  - an older runner (`/__stub/steer {on:false}`): the box is locked while it replies, with no menu and no Stop;
  - a screen pick goes with a mid-turn message (the stub's line holds the picks block).
- [ ] **Step 2: Run** with the private stack, `--mem 4 --lock weaver-e2e`: `e2e.sh up`, then `e2e.sh spec admin-assistant-steer tests/admin/assistant-steer.spec.ts`, then each changed spec in its project; `--workers=2`. Expected: PASS, none flaky. Take the stack down.
- [ ] **Step 3: See three fail** against the bug they are for, by editing the built code in turn: picks dropped, the row not removed on `line{started}`, `busy` ignored on `turn_done`. Undo each.
- [ ] **Step 4: Commit** `[ADEVT-614] E2E: send while the assistant replies, Stop, running tools`.

---

### Task 14: docs (ADEVT-608)

**Files:**
- Create: `docs/claude/assistant-chat-sends.md`; Modify: `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md` ("AI assistant"), `web/CLAUDE.md`, `RELEASE_NOTES.md`

- [ ] **Step 1: The guide:** the states and who moves a message between them; why a line has an id of its own; the two snapshot events and the hub's replay; what frees a chat; how to try it against the stub; the symptoms (a message that stays held, a message shown twice, a chat that never goes idle) and where to look; the known behaviour after a Stop before the first word.
- [ ] **Step 2: Correct what is now false:** `web/CLAUDE.md`'s rule on `beginSend` (it names `confirmSend`, and says the server stores the message only after the turn starts), within the file's 20,000 bytes; the runner and `AssistantService` paragraphs of `docs/ARCHITECTURE.md`, with the new table and routes; the comment on `useAssistantConversation`.
- [ ] **Step 3: Release notes**, for users: send while the assistant replies, in three modes; Stop; what it is doing. Say that the assistant container must be updated too, and what an older one does.
- [ ] **Step 4:** `make lint-docs`. Expected: PASS. **Commit** `[ADEVT-608] Docs: sending while the assistant replies`.

---

## After the last task

The Epic Runner role takes over (not `finishing-a-development-branch`): the closing whole-batch review and its one fix wave, `main` merged in, the project's checks on the merged tree, the merge, and the close-out on ADEVT-613, 614 and 622.
