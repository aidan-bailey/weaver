# Post agent output as comments: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When a transition action has `post_output_as_comment` on, post the agent's reply to its
prompt on the work item, exactly once, as the agent bot. When no reply arrives, leave an internal
note instead.

**Architecture:**
- A `transition_action_runs` table records each reply-producing dispatch, through a recorder that
  ADEVT-119 calls.
- A new `TransitionOutputService` runs as its own worker task, `loom.transition_outputs`. It reads
  loom's transcript, finds the reply turn and decides the run's outcome. It then delivers the
  comment in a second step, under a comment ID fixed beforehand.
- The close's `pausing` step waits briefly while a finished reply is still unposted.
- When the action posts its output, the prompt tells the agent to reply in the session instead of
  commenting.

**Tech Stack:** Go 1.x (`api/`), `database/sql` + `lib/pq`, Postgres migrations, zerolog, the
Node loom stub for E2E.

**Spec:** `docs/superpowers/specs/2026-12-06-transition-action-output-comments-design.md`. Read it
first: section numbers below refer to it.

## Global Constraints

- **Commit messages** start with `[ADEVT-122]` and never carry a `Co-Authored-By` trailer (root
  `CLAUDE.md`; `.githooks/commit-msg` rejects it).
- **Stage by path** (`git add <paths>`, `git commit -- <paths>`), never `git add -A` / `.` /
  `commit -a`.
- **Go runs through `nix develop -c`** (mise isn't installed on this machine).
- **Builds and tests run through loom's queue:**
  `loom job run -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/ -run "<regex>" -race'`
- **Repo rules for errors, logging and tests:**
  - Wrap every returned error (`fmt.Errorf("…: %w", err)`).
  - Log through `log.Ctx(ctx)`.
  - Store times in UTC.
  - Declare interfaces in the consuming package (`service`).
  - Test with in-package fakes, and keep coverage at 80%+.
- **The exact copy and values the spec fixes:**
  - Header: `**Agent output: <from> → <to>**`
  - Cut note: `_(Cut to fit. The full reply is on the item's Agent tab.)_`
  - Failure line: `No reply was collected for action <position + 1> (<action_type>): <reason>.`
  - Comment cap `agentOutputMaxBytes = 32 << 10`.
  - Timeout env `LOOM_TRANSITION_OUTPUT_TIMEOUT` (Go duration, default `30m`).
  - Task `loom.transition_outputs`: every 15 s, budget `transitionOutputBudget = time.Minute`.
  - Page bound `transitionOutputMaxPages = 5`.
  - Hold grace `agentOutputHoldGrace = 2 * time.Minute`.
- **Visibility:** an agent output comment is `public` (`model.VisibilityPublic`), and a failure note
  is `internal` (`model.VisibilityInternal`).
- **Migration number:** `make migrate-new` picks the next number on this branch (`000076`).
  ADEVT-232's branch also holds `000076`, so whichever branch merges second renumbers its pair.

## Review Focus

1. **Loom timestamps with fractions or offsets.** The stub writes `toISOString()`, such as
   `2026-12-06T20:00:00.123Z`, and loom writes `…Z`. Find the reply turn by comparing at whole
   seconds, whatever the format. Test in Task 2.
2. **A cut through multibyte text** (CJK, emoji). The body stays valid UTF-8 and within
   `agentOutputMaxBytes`, note included. Test in Task 2.
3. **Loom unreachable for a while.** A run stays `pending`, with no note and no decision, until loom
   answers or the timeout passes. Test in Task 4.
4. **An item soft-deleted, or the bot removed from the project, before delivery.** Delivery stops
   retrying (`ClearUndeliverable`) instead of failing every 15 s forever. Tests in Task 5.
5. **The status display-name lookup failing.** The header falls back to the stored status names,
   and the run still settles. Test in Task 4.

---

### Task 1: Run table, model and repository

**Files:**
- Create: `api/internal/database/migrations/000076_create_transition_action_runs.up.sql`, `.down.sql` (via `nix develop -c make migrate-new name=create_transition_action_runs`)
- Create: `api/internal/model/transition_action_run.go`
- Create: `api/internal/repository/transition_action_run.go`
- Test: `api/internal/repository/transition_action_run_test.go`

**Interfaces:**
- Produces (model):
  ```go
  const (
      TransitionRunPending  = "pending"
      TransitionRunPosted   = "posted"
      TransitionRunEmpty    = "empty"
      TransitionRunFailed   = "failed"
      TransitionRunTimedOut = "timed_out"
  )
  type TransitionActionRun struct {
      ID, WorkItemID, LoomSessionRowID uuid.UUID
      ActionID, WorkflowID, TriggeredBy, CommentID *uuid.UUID
      ActionType, Outcome, FromStatus, ToStatus, State string
      ActionPosition int
      SentAt, CommentPostedAt *time.Time
      SinceBefore, StatusBefore, CommentBody, Error *string
      ReplyTurnID *int64
      CreatedAt, UpdatedAt time.Time
  }
  // TransitionRunDecision is what a pending run settles into.
  type TransitionRunDecision struct {
      State       string
      ReplyTurnID *int64
      CommentID   *uuid.UUID
      CommentBody *string
      Error       *string
  }
  ```
- Produces (repository), on `*TransitionActionRunRepository`, built by
  `NewTransitionActionRunRepository(db *sql.DB)`:
  - `Create(ctx, run *model.TransitionActionRun) error`
  - `ListPending(ctx, limit int) ([]model.TransitionActionRun, error)`, oldest `created_at` first
  - `ListUndelivered(ctx, limit int) ([]model.TransitionActionRun, error)`
  - `HasPendingForSession(ctx, rowID uuid.UUID) (bool, error)`
  - `Decide(ctx, id uuid.UUID, d model.TransitionRunDecision, at time.Time) (bool, error)`: true
    when it changed a row
  - `MarkDelivered(ctx, id uuid.UUID, at time.Time) error`
  - `ClearUndeliverable(ctx, id uuid.UUID, reason string, at time.Time) error`
  - `ReplyTurnTaken(ctx, rowID uuid.UUID, turnID int64, exceptID uuid.UUID) (bool, error)`

- [ ] **Step 1: Write the migration pair.**
  - The up file is the spec's section 5 SQL, verbatim, including `workflow_id` and the three
    partial indexes.
  - The down file is `DROP TABLE IF EXISTS transition_action_runs;`.

- [ ] **Step 2: Write the failing query-shape tests.** Go tests here never reach Postgres; they pin
  query text, as `loom_session_test.go` does.

  ```go
  func TestTransitionRunQueries_Shape(t *testing.T) {
      for q, wants := range map[string][]string{
          listPendingRunsQuery:     {"WHERE state = 'pending'", "ORDER BY created_at, id", "LIMIT $1"},
          listUndeliveredRunsQuery: {"comment_id IS NOT NULL AND comment_posted_at IS NULL", "ORDER BY created_at, id", "LIMIT $1"},
          decideRunQuery:           {"WHERE id = $1 AND state = 'pending'", "state = $2", "reply_turn_id = $3", "comment_id = $4", "comment_body = $5", "error = $6"},
          replyTurnTakenQuery:      {"loom_session_row_id = $1", "reply_turn_id = $2", "id <> $3"},
          hasPendingForSessionQuery: {"loom_session_row_id = $1", "state = 'pending'"},
          clearUndeliverableQuery:  {"comment_id = NULL", "comment_posted_at IS NULL"},
      } {
          for _, w := range wants {
              if !strings.Contains(q, w) {
                  t.Errorf("query lacks %q:\n%s", w, q)
              }
          }
      }
  }
  ```

- [ ] **Step 3: Run it to see it fail.**
  - Run: `loom job run -d "122 repo shape" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run TestTransitionRunQueries_Shape'`
  - Expected: a build failure, `undefined: listPendingRunsQuery`.

- [ ] **Step 4: Implement the model and the repository.** Follow `loom_session.go`'s style: one
  column list, one scan helper, and `NullUUID`/`NullString`/`NullTime`/`NullInt64` mapping.
  - `ClearUndeliverable` sets `comment_id = NULL`, and appends the reason to `error`:
    `CASE WHEN error IS NULL THEN $2 ELSE error || '; ' || $2 END`.
  - It is guarded by `comment_posted_at IS NULL`.
  - Every `at` is written `.UTC()`.

- [ ] **Step 5: Run the shape test and the package.**
  - Run: `loom job run -d "122 repo" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'`
  - Expected: PASS.

- [ ] **Step 6: Commit.**
  ```bash
  git add api/internal/database/migrations/000076_create_transition_action_runs.up.sql api/internal/database/migrations/000076_create_transition_action_runs.down.sql api/internal/model/transition_action_run.go api/internal/repository/transition_action_run.go api/internal/repository/transition_action_run_test.go
  git commit -m "[ADEVT-122] transition_action_runs: migration, model, repository"
  ```

### Task 2: Reply logic (pure): turns, the reply turn, the output and comment bodies

**Files:**
- Create: `api/internal/service/transition_output_reply.go`
- Test: `api/internal/service/transition_output_reply_test.go`
- Modify: `api/internal/service/agent_session_wrapup.go` (rename `wrapUpFinished` → `turnEnded`, update its 3 callers in the same file, and generalize its doc comment) and `agent_session_wrapup_test.go` (its table test becomes `TestTurnEnded`)

**Interfaces:**
- Produces:
  ```go
  type loomTurnsPage struct {
      Conversation string     `json:"conversation"`
      Turns        []loomTurn `json:"turns"`
      Earlier      *int64     `json:"earlier"`
  }
  type loomTurn struct {
      ID      int64      `json:"id"`
      At      string     `json:"at"`
      From    string     `json:"from"`
      Partial bool       `json:"partial"`
      Items   []loomItem `json:"items"`
  }
  type loomItem struct {
      Kind      string  `json:"kind"`
      Text      *string `json:"text"`
      Truncated bool    `json:"truncated"`
      Error     bool    `json:"error"`
  }
  type replyText struct {
      Text        string
      Truncated   bool
      ErrorNote   string // the text of a final error note; "" when none
      MissingText bool   // a text item without `text`: an older loom
  }
  func turnEnded(st loom.SessionState, after time.Time, prevSince *string) bool // was wrapUpFinished; same body
  func parseTurnsPage(raw json.RawMessage) (loomTurnsPage, error)
  func mergeOlderPage(older, newer []loomTurn) []loomTurn
  func reachesBefore(turns []loomTurn, sentAt time.Time) bool
  func replyTurnIndex(turns []loomTurn, sentAt time.Time) int
  func turnAt(t loomTurn) (time.Time, bool)
  func replyOutput(t loomTurn) replyText
  func transitionHeader(from, to string) string
  func outputCommentBody(from, to, output string, truncated bool) string
  func failureNoteBody(from, to string, position int, actionType, reason string) string
  func durationWords(d time.Duration) string
  ```

- [ ] **Step 1: Write the failing tests.** Table tests, one function per helper:
  - **`TestMergeOlderPage`:**
    - With `newer[0].Partial`, its items are appended to `older`'s last turn and the partial is
      dropped (`[{1,[a]}] + [{partial,[b]},{2}]` → `[{1,[a,b]},{2}]`).
    - Without a partial, the two are concatenated.
    - An empty `older` returns `newer`.
  - **`TestReplyTurnIndex`** (sentAt `2026-12-06T12:00:00.700Z`):
    - Picks the first `from:"you"` non-partial turn with `at` at or after `12:00:00Z`, even at
      `12:00:00Z` itself.
    - Skips `task`/`peer`/`plugin` turns and partial turns.
    - Returns −1 when every `you` turn is earlier.
    - Accepts `at` as `2026-12-06T12:00:00.123Z` and as `2026-12-06T14:00:01+02:00` (Review
      Focus 1).
    - An unparseable `at` never matches.
  - **`TestReachesBefore`:** true when the first turn isn't partial and its `at` is before the
    send's second. False for an empty list, a partial first turn, or a first turn at or after the
    send.
  - **`TestReplyOutput`:**
    - `[text "plan", steps, text "## Done\n- a", text "- b"]` → `Text == "## Done\n- a\n\n- b"`.
    - Thinking items are ignored.
    - No steps item: every text item is used.
    - A truncated text item after the last steps item sets `Truncated`.
    - Ending in `note{error:true,text:"overloaded"}` → `ErrorNote == "overloaded"`.
    - A text item with `text` null → `MissingText`.
    - Only steps → `Text == ""`.
  - **`TestOutputCommentBody`:**
    - `outputCommentBody("In Progress","In Review","Hi",false) == "**Agent output: In Progress → In Review**\n\nHi"`.
    - With `truncated` → the same plus `"\n\n_(Cut to fit. The full reply is on the item's Agent tab.)_"`.
    - An output of 40 KiB of `"é"` → `len(body) <= 32<<10`, `utf8.ValidString(body)`, ends with
      the cut note (Review Focus 2).
    - An output whose kept part opens a fenced code block (one ```` ``` ```` line) → the body has
      an even number of fence lines before the note.
  - **`TestFailureNoteBody`:**
    - `failureNoteBody("In Progress","In Review",1,"prompt_session","no reply within 30 minutes") == "**Agent output: In Progress → In Review**\n\nNo reply was collected for action 2 (prompt_session): no reply within 30 minutes."`
  - **`TestDurationWords`:**
    - `30m` → `"30 minutes"`
    - `1m` → `"1 minute"`
    - `90s` → `"1m30s"`

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 reply logic" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestMergeOlderPage|TestReplyTurnIndex|TestReachesBefore|TestReplyOutput|TestOutputCommentBody|TestFailureNoteBody|TestDurationWords"'`
  - Expected: a build failure (undefined).

- [ ] **Step 3: Implement the helpers in `transition_output_reply.go`, and rename `wrapUpFinished`
  to `turnEnded`.**
  - **Comparing times:** `replyTurnIndex` and `reachesBefore` compare
    `at >= sentAt.UTC().Truncate(time.Second)`. They parse `at` with `time.RFC3339Nano`, then
    truncate it to the second.
  - **The cut (`outputCommentBody`):**
    - Reserve `len("\n```") + len("\n\n") + len(cutNote)`.
    - Cut the output at a rune boundary (step back while `!utf8.RuneStart`).
    - Count the kept lines whose `strings.TrimLeft(line, " ")` starts with ```` ``` ````. When the
      count is odd, append `"\n```"`.
    - Then append `"\n\n" + cutNote`.
    - Apply the note once, whether the output was cut, `truncated`, or both.

- [ ] **Step 4: Run the helpers' tests and the wrap-up tests.**
  - Run: `loom job run -d "122 reply logic" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestMergeOlderPage|TestReplyTurnIndex|TestReachesBefore|TestReplyOutput|TestOutputCommentBody|TestFailureNoteBody|TestDurationWords|TestAgentWrapUp|TestTurnEnded" -race'`
  - Expected: PASS.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/service/transition_output_reply.go api/internal/service/transition_output_reply_test.go api/internal/service/agent_session_wrapup.go api/internal/service/agent_session_wrapup_test.go
  git commit -m "[ADEVT-122] Reply-turn and output helpers; share turnEnded with the wrap-up"
  ```

### Task 3: TransitionOutputService and the recorder

**Files:**
- Create: `api/internal/service/transition_output.go`
- Test: `api/internal/service/transition_output_test.go`

**Interfaces:**
- Consumes: Task 1's model and the repository method set, as the `TransitionRunRepository` interface.
- Produces:
  ```go
  type TransitionRunRepository interface { /* the eight Task 1 methods, same signatures */ }
  type OutputSessionRows interface {
      GetForItem(ctx context.Context, id, workItemID uuid.UUID) (*model.LoomSession, error)
  }
  type OutputLoom interface {
      Session(ctx context.Context, id int64) (json.RawMessage, loom.SessionState, error)
      Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error)
  }
  type OutputComments interface {
      GetByID(ctx context.Context, id uuid.UUID) (*model.Comment, error)
  }
  type OutputCommentPoster interface {
      CreateComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateCommentInput) (*model.Comment, error)
  }
  type OutputWorkflowStatuses interface {
      ListStatuses(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error)
  }
  type TransitionOutputDeps struct {
      Runs           TransitionRunRepository
      Sessions       OutputSessionRows
      Loom           OutputLoom          // leave nil when loom is off
      Comments       OutputComments
      Poster         OutputCommentPoster
      Items          AgentWrapUpItems
      Projects       AgentWrapUpProjects
      Statuses       OutputWorkflowStatuses
      Users          AgentUsers
      Members        AgentProjectMembers
      AgentUserEmail string
      Timeout        time.Duration       // 0 means defaultTransitionOutputTimeout (30m)
      Now            func() time.Time
  }
  type TransitionRunInput struct {
      Action      model.TransitionAction
      WorkItemID  uuid.UUID
      WorkflowID  uuid.UUID
      Dispatch    *SessionDispatch
      FromStatus  string
      ToStatus    string
      TriggeredBy uuid.UUID
  }
  func NewTransitionOutputService(d TransitionOutputDeps) *TransitionOutputService
  func (s *TransitionOutputService) RecordRun(ctx context.Context, in TransitionRunInput) error
  ```
- Constants in this file:
  - `defaultTransitionOutputTimeout = 30 * time.Minute`
  - `transitionOutputBudget = time.Minute`
  - `transitionOutputMaxPages = 5`
  - `transitionOutputBatch = 100`
  - `agentOutputMaxBytes = 32 << 10`

- [ ] **Step 1: Write the failing tests.** Add an in-file `toFakeRuns` that implements
  `TransitionRunRepository` over a map and records calls. Tests:
  - **`TestRecordRun_TracksReplyProducingDispatches`:**
    - Flag on, and each of `started` (SentAt set), `prompted` (SentAt, SinceBefore `"s0"`,
      StatusBefore `"Ready"`) and `close_requested`+`FinalPrompt` → one run each, with:
      - `State == "pending"`, `Outcome` equal to the dispatch's;
      - `ActionType`/`ActionPosition` copied from the action;
      - `WorkflowID`, `LoomSessionRowID == Dispatch.RowID`, `TriggeredBy`;
      - a UUIDv7 `ID` (`id.Version() == 7`);
      - for `close_requested`, `SentAt == nil`.
  - **`TestRecordRun_IgnoresTheRest`:**
    - Flag off (any outcome), `noop`, `close_requested` without `FinalPrompt`, and a nil
      `Dispatch` → no `Create` call, and a nil error.
  - **`TestRecordRun_StoreError`:** a `Create` error comes back wrapped (`errors.Is` holds).

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 recorder" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestRecordRun'`
  - Expected: a build failure.

- [ ] **Step 3: Implement `NewTransitionOutputService` and `RecordRun`.**
  - The `Now` default is `time.Now`, and the `Timeout` default is the 30-minute constant.
  - `ID` is `uuid.Must(uuid.NewV7())`.
  - `SentAt` is copied as UTC.
  - Empty `SinceBefore`/`StatusBefore` are stored as nil.

- [ ] **Step 4: Run the tests.**
  - Run: `loom job run -d "122 recorder" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestRecordRun -race'`
  - Expected: PASS.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/service/transition_output.go api/internal/service/transition_output_test.go
  git commit -m "[ADEVT-122] TransitionOutputService with the run recorder"
  ```

### Task 4: Collecting replies (spec section 6)

**Files:**
- Modify: `api/internal/service/transition_output.go`
- Test: `api/internal/service/transition_output_test.go`

**Interfaces:**
- Consumes:
  - Task 2's helpers, and `turnEnded` and `atRest` (agent_session_close.go).
  - The `loomStatus*` constants.
- Produces:
  - `func (s *TransitionOutputService) Advance(ctx context.Context) error`, the worker's `Fn`. It
    returns nil when `Loom` is nil.
  - Private: `collect(ctx, run *model.TransitionActionRun)` and
    `decide(ctx, run, state, reason string, turnID *int64, out *replyText)`. `decide` builds the
    body itself, because it needs the display names: `posted` gets
    `outputCommentBody(from, to, out.Text, out.Truncated)`, and `failed`/`timed_out` get
    `failureNoteBody`.
- `Advance` delivers before it collects. Delivery is Task 5: until then, `Advance` calls a
  `deliverAll` stub that does nothing.

**Settling one pending run.** Each settling row calls `decide`; "wait" means no write, except past
`created_at + Timeout`, where the run becomes `timed_out` with reason `"no reply within " +
durationWords(Timeout)`.

| Condition (checked in order) | Result |
|---|---|
| Session row `ErrNotFound`, or `EndedAt != nil` | `failed` "the agent session ended before it replied" |
| `close_requested`, `ClosePromptSentAt == nil`, row `Closing()` with step `wrapping_up` | wait |
| `close_requested`, `ClosePromptSentAt == nil`, otherwise | `failed` "the close dropped the final prompt" |
| `LoomSessionID == nil` | wait |
| `Loom.Session` → `loom.ErrNotFound` | `failed` "loom no longer has the agent session" |
| `Loom.Session` / `Turns` other error | wait (log at warn) |
| Paging (newest page, then `before=earlier` with `conversation` set, merged with `mergeOlderPage`) stops when `reachesBefore` or `earlier == nil`. It hasn't stopped after `transitionOutputMaxPages` pages | `failed` "the reply could not be found in the transcript" |
| `replyTurnIndex == -1`, loom at rest | `failed` "the agent session was paused before it replied" |
| `replyTurnIndex == -1`, otherwise | wait |
| Turn not ended (no later turn, and not `turnEnded(st, turnAt, prevSince)`), loom at rest | `failed` "the agent session was paused before it replied" |
| Turn not ended, otherwise | wait |
| `ReplyTurnTaken` | `empty` "answered together with an earlier run" |
| `replyOutput`: `MissingText` | `failed` "this loom sends no reply text; upgrade loom" (also log at warn) |
| `replyOutput`: `ErrorNote != ""` | `failed` "the agent stopped with an error: " + note |
| `replyOutput`: `Text == ""` | `empty` "the agent's reply was empty" |
| otherwise | `posted` (the body comes from `decide`) |

- **The send time and `prevSince`:**
  - `started`: `run.SentAt`, nil.
  - `prompted`: `run.SentAt`, `run.SinceBefore`.
  - `close_requested`: `row.ClosePromptSentAt`, `row.ClosePromptSince`.
- **`decide`:**
  - It resolves `from`/`to` display names through `Statuses.ListStatuses(*run.WorkflowID)`,
    matching `Name`. It falls back to the stored names when the workflow is nil, the lookup fails,
    or the name is absent, and logs a lookup error.
  - `posted`, `failed` and `timed_out` get a fresh UUIDv7 `CommentID` and their body. Failures use
    `failureNoteBody(from, to, run.ActionPosition, run.ActionType, reason)`.
  - `empty` gets neither.
  - It stores the reason in `Error` for every state but `posted`, and `ReplyTurnID` when a turn
    was found.
  - It logs the run ID, state and reason at info.
- **The order in `Advance`:**
  - `ListPending(transitionOutputBatch)`, oldest first.
  - Stop once `now >= start + transitionOutputBudget`.

- [ ] **Step 1: Write the failing tests.**
  - **The fakes:**
    - `toFakeLoom`: `Session` returns a configurable `loom.SessionState`/error. `Turns` returns
      pages keyed by the query's `before` (`""` for the newest) and records each query.
    - `toFakeSessionRows`, and status lookups that return `[{Name:"in_progress",DisplayName:"In Progress"},{Name:"in_review",DisplayName:"In Review"}]`.
    - A clock.
  - **Tests**, each asserting the run's resulting `State`, `Error` and (for posted) `CommentBody`:
    - `TestAdvance_StartedPostsTheFirstTurnsReply`: one `you` turn at the send, then
      `Ready`/`since` later; body `"**Agent output: In Progress → In Review**\n\nDone."`;
      `CommentID` is v7.
    - `TestAdvance_PromptedFromReadyWaitsThenPosts`:
      - The first run sees `Running` → still pending, with no `Decide` call.
      - The second sees `Ready` with a newer `since` → posted.
    - `TestAdvance_PromptedSinceEqualToSinceBeforeWaits`.
    - `TestAdvance_QueuedPromptSkipsTheRunningTurn`: a turn at send−1s (the busy one) and ours at
      send+3s; the reply is ours.
    - `TestAdvance_LaterTurnEndsTheReply`: ours, then a wrap-up `you` turn, with loom `Running` →
      posted from our turn.
    - `TestAdvance_CloseRunWaitsForTheSend` (step `wrapping_up`, `ClosePromptSentAt` nil → pending)
      and `TestAdvance_CloseRunDroppedPrompt` (step `pausing`, nil → failed "the close dropped the
      final prompt").
    - `TestAdvance_CloseRunUsesTheRowsSendTime`.
    - `TestAdvance_PagesBackToFindTheTurn`:
      - The newest page holds only later turns, with `earlier=900`.
      - The `before=900` page reaches before the send.
      - Assert the second query has `conversation` and `before=900`.
    - `TestAdvance_PageBound`: 5 pages that never reach before the send → failed "the reply could
      not be found in the transcript", with exactly 5 `Turns` calls.
    - `TestAdvance_PausedBeforeReplying`, `TestAdvance_RowEnded`, `TestAdvance_LoomLostTheSession`.
    - `TestAdvance_PromptingKeepsWaiting`.
    - `TestAdvance_LoomUnreachableStaysPending`: a `Session` error of `loom.ErrUnreachable` → no
      `Decide` call; past the timeout → `timed_out` (Review Focus 3).
    - `TestAdvance_TimeoutNote`: past 30 min with no turn → `timed_out`, body
      `"**Agent output: In Progress → In Review**\n\nNo reply was collected for action 1 (prompt_session): no reply within 30 minutes."`
    - `TestAdvance_FinishedReplyPostedAfterTheTimeout`.
    - `TestAdvance_EmptyReply`: `empty`, with no `CommentID`.
    - `TestAdvance_ErrorNote`, `TestAdvance_OlderLoomWithoutText`.
    - `TestAdvance_MergedTurn`: `ReplyTurnTaken` true → `empty` "answered together with an earlier
      run".
    - `TestAdvance_StatusLookupFails`: the header uses `in_progress → in_review` and the run is
      posted (Review Focus 5).
    - `TestAdvance_DecideOnSettledRunIsANoop`: `Decide` returns false → no error, no log at error.
    - `TestAdvance_StopsAtTheBudget`: the clock steps 40 s per `Session` call, with 3 runs → only
      2 are read.
    - `TestAdvance_LoomOff`: nil `Loom` → nil, and no repository calls.

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 collect" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestAdvance_'`
  - Expected: FAIL / a build failure.

- [ ] **Step 3: Implement `Advance`, `collect`, `decide` and the paging helper
  `readUntilSend(ctx, loomID int64, sentAt time.Time) ([]loomTurn, bool, error)`.** The bool is
  false when the page bound was hit.

- [ ] **Step 4: Run the tests.**
  - Run: `loom job run -d "122 collect" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAdvance_|TestRecordRun" -race'`
  - Expected: PASS.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/service/transition_output.go api/internal/service/transition_output_test.go
  git commit -m "[ADEVT-122] loom.transition_outputs: find the reply turn and settle each run"
  ```

### Task 5: Delivering comments exactly once (spec section 8)

**Files:**
- Modify: `api/internal/service/transition_output.go` (`deliverAll`, `deliver`)
- Modify: `api/internal/service/workitem.go` (`CreateCommentInput.ID`, used in `CreateComment`)
- Modify: `api/internal/service/agent_session.go` (extract `resolveAgentUser`; `agentUser` calls it)
- Test: `api/internal/service/transition_output_test.go`, `api/internal/service/workitem_test.go` (or the existing comment test file)

**Interfaces:**
- Produces:
  - `CreateCommentInput{ID uuid.UUID; Body string; Visibility string}`. A zero `ID` means
    `uuid.Must(uuid.NewV7())`, as today. The handler never sets it.
  - `func resolveAgentUser(ctx context.Context, users AgentUsers, members AgentProjectMembers, email string, projectID uuid.UUID) (*model.User, error)`,
    with today's `agentUser` body and errors (`agent_user_missing`, `agent_user_not_member`).

**`deliver(ctx, run)`, in order:**
1. **The comment already exists:** `Comments.GetByID(*run.CommentID)` succeeds → `MarkDelivered`.
   Any error but `model.ErrNotFound` → log and leave it for the next run.
2. **The item:** `Items.GetByID(run.WorkItemID)`. `ErrNotFound` →
   `ClearUndeliverable("work item gone")`.
3. **The project:** `Projects.GetByID(item.ProjectID)`.
4. **The bot:** `resolveAgentUser(...)`. A keyed `agent_user_missing`/`agent_user_not_member` →
   `ClearUndeliverable(<the error's message>)`. Other errors → log and retry.
5. **The post:**
   - Call `Poster.CreateComment` with
     `&model.AuthInfo{UserID: bot.ID, Email: bot.Email, GlobalRole: bot.GlobalRole}`, `project.Key`,
     `item.ItemNumber` and
     `CreateCommentInput{ID: *run.CommentID, Body: *run.CommentBody, Visibility: <public if State == posted, else internal>}`.
   - `model.ErrNotFound` or `model.ErrForbidden` → `ClearUndeliverable` with the error text.
   - Other errors → log and retry. The next run's step 1 catches an insert that did land.
6. **Done:** `MarkDelivered`.

`deliverAll` runs `ListUndelivered(transitionOutputBatch)` under the same budget as collecting.

- [ ] **Step 1: Write the failing tests.**
  - **`TestCreateComment_UsesGivenID`** (WorkItemService):
    - With `CreateCommentInput{ID: id}`, the stored comment's ID is `id`.
    - With a zero ID, it is a fresh v7.
  - **`TestAdvance_DeliversPostedPublicAndNotesInternal`:**
    - A `posted` run → `CreateComment` with `Visibility == "public"`, the bot's AuthInfo,
      `ID == *run.CommentID`, and `CommentPostedAt` set.
    - A `timed_out` run → `"internal"`.
  - **`TestAdvance_DeliveryRetrySkipsExistingComment`:** `GetByID` finds the comment → no
    `CreateComment`, and the run is marked delivered.
  - **`TestAdvance_DeliveryFailureRetriesWithSameID`:**
    - The first run's `CreateComment` fails with a plain error → not delivered.
    - The second run posts with the same ID.
  - **`TestAdvance_DeliveryFollowsOnTheNextRun`:** a run settled by collecting is delivered on the
    next `Advance`. Delivery runs first, so it isn't delivered in the same call.
  - **`TestAdvance_UndeliverableItemGone`** (`Items.GetByID` → `ErrNotFound`, and also
    `CreateComment` → `ErrNotFound` for a soft-deleted item) and **`TestAdvance_UndeliverableBotNotMember`**:
    - `ClearUndeliverable` is called once.
    - A second `Advance` doesn't try again (Review Focus 4).
  - The existing `agentUser` tests stay green, unchanged.

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 deliver" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestCreateComment_UsesGivenID|TestAdvance_Deliver|TestAdvance_Undeliverable|TestAdvance_DeliveryFollows"'`
  - Expected: FAIL.

- [ ] **Step 3: Implement it.**

- [ ] **Step 4: Run the service package.**
  - Run: `loom job run -d "122 service" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -cover'`
  - Expected: PASS, with package coverage still ≥ 80%.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/service/transition_output.go api/internal/service/transition_output_test.go api/internal/service/workitem.go api/internal/service/agent_session.go <the comment test file>
  git commit -m "[ADEVT-122] Deliver agent output comments exactly once, as the agent bot"
  ```

### Task 6: The close waits for a finished reply (spec section 7)

**Files:**
- Modify: `api/internal/service/agent_session.go` (the `outputHold` field, `AgentOutputHold`, `SetOutputHold`)
- Modify: `api/internal/service/agent_session_close.go` (`closePausing`, `agentOutputHoldGrace`)
- Test: `api/internal/service/agent_session_close_test.go`

**Interfaces:**
- Produces:
  ```go
  // AgentOutputHold reports whether a session still has an agent output run
  // to collect (*repository.TransitionActionRunRepository).
  type AgentOutputHold interface {
      HasPendingForSession(ctx context.Context, rowID uuid.UUID) (bool, error)
  }
  func (s *AgentSessionService) SetOutputHold(h AgentOutputHold)
  const agentOutputHoldGrace = 2 * time.Minute
  ```
- **The rule:** at the top of `closePausing`, it returns `s.closeWait(ctx, r.row)` when all of these
  hold:
  - the hold is set;
  - `r.st.Status == loomStatusReady`;
  - `s.now()` is before `*r.row.CloseRequestedAt + wrapUpBudget(r.row) + agentOutputHoldGrace`;
  - `HasPendingForSession(r.row.ID)` is true.

  A lookup error is logged at warn and doesn't hold.

- [ ] **Step 1: Write the failing tests.** Use `newASEnv`, `e.closingRow(t, model.LoomCloseStepPausing)`,
  `e.loom.states[closeLoomID]` and `e.advance(t)`, with a fake hold whose answer and error are
  set per test.
  - `TestAgentClose_PausingHoldsForPendingOutputWhileReady`: `Ready` + pending → `e.loom.called("pause") == 0`, and the step stays `pausing`.
  - `TestAgentClose_PausingNoHoldWhenRunning`: `Running` + pending → paused.
  - `TestAgentClose_PausingNoHoldWithoutPending`, and `..._NoHoldUnset` (`SetOutputHold` never
    called).
  - `TestAgentClose_PausingNoHoldPastCap`: now = requested + 10 min + 2 min → paused.
  - `TestAgentClose_PausingNoHoldOnLookupError`.

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 hold" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestAgentClose_Pausing'`
  - Expected: FAIL.

- [ ] **Step 3: Implement it.**

- [ ] **Step 4: Run the close and wrap-up suites.**
  - Run: `loom job run -d "122 hold" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAgentClose|TestAgentWrapUp" -race'`
  - Expected: PASS.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/service/agent_session.go api/internal/service/agent_session_close.go api/internal/service/agent_session_close_test.go
  git commit -m "[ADEVT-122] Hold a close's pause while a finished agent reply is unposted"
  ```

### Task 7: Tell the agent not to post its reply (spec section 9)

**Files:**
- Modify: `api/internal/service/agent_prompt.go` (`agentPromptData.PostOutput`), `api/internal/service/agent_prompt.tmpl`
- Modify: `api/internal/service/agent_session.go` (`StartAgentInput.PostOutput`, passed to the data only when `TransitionPrompt != ""`)
- Modify: `api/internal/service/agent_session_transition.go` (`startForTransition` passes it; prompt and end append the note)
- Test: `api/internal/service/agent_prompt_test.go`, `api/internal/service/agent_session_transition_test.go`

**Interfaces:**
- Produces:
  - `StartAgentInput.PostOutput bool` and `agentPromptData.PostOutput bool`.
  - `func postOutputNote(displayID string) string`, which returns exactly:
    `"\n\n(Reply here in the session. Weaver posts your reply on " + displayID + " as a comment, so don't post it yourself with add_comment.)"`
  - **The template:** with `.PostOutput`, the line
    `- When you finish, comment on {{.DisplayID}} with a summary, your branch and any pull request.`
    becomes
    `- When you finish, reply here with a summary, your branch and any pull request. Weaver posts your reply on {{.DisplayID}} as a comment, so don't post it yourself.`
    Every other line is unchanged.
- **Where `ApplyTransitionAction` applies it:**
  - After the length check, with `displayID := fmt.Sprintf("%s-%d", projectKey, itemNumber)`.
  - When `action.PostOutputAsComment`:
    - starts pass `PostOutput: true`;
    - prompt actions send `prompt + postOutputNote(displayID)`;
    - end actions store `prompt + postOutputNote(displayID)` as the final prompt, only when
      `prompt != ""`.

- [ ] **Step 1: Write the failing tests.**
  - **`TestRenderAgentPrompt_PostOutput`:**
    - With `TransitionPrompt` set and `PostOutput` true, the output contains the new line and lacks
      `"When you finish, comment on"`.
    - With `PostOutput` false, `TestRenderAgentPrompt_Golden`'s expected text is unchanged.
  - **`TestApplyTransitionAction_PostOutputNote`**, calling `ApplyTransitionAction` directly with
    `model.TransitionAction{..., PostOutputAsComment: true}`:
    - **prompt:** the last `e.loom.sent` body's `text` ends with
      `"(Reply here in the session. Weaver posts your reply on PROJ-23 as a comment, so don't post it yourself with add_comment.)"`.
    - **end with a prompt:** the last `requestClosePrompts` entry ends with the same.
    - **end with a blank prompt:** nil.
    - **start:** the created request's `Prompt` contains `"Weaver posts your reply on PROJ-23 as a comment, so don't post it yourself."`.
    - **Flag off:** none of these strings appear.

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 prompt note" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestRenderAgentPrompt|TestApplyTransitionAction"'`
  - Expected: FAIL.

- [ ] **Step 3: Implement it.**

- [ ] **Step 4: Run the tests.**
  - Run: `loom job run -d "122 prompt note" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestRenderAgentPrompt|TestApplyTransitionAction|TestAgentSession" -race'`
  - Expected: PASS.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/service/agent_prompt.go api/internal/service/agent_prompt.tmpl api/internal/service/agent_session.go api/internal/service/agent_session_transition.go api/internal/service/agent_prompt_test.go api/internal/service/agent_session_transition_test.go
  git commit -m "[ADEVT-122] Tell the agent Weaver posts its reply when the action posts output"
  ```

### Task 8: Config, worker wiring, stub and docs

**Files:**
- Modify: `api/internal/config/loom.go` (`Loom.TransitionOutputTimeout time.Duration`), test `api/internal/config/loom_test.go`
- Modify: `api/cmd/worker/main.go`
- Modify: `test/e2e/stubs/loom/server.mjs` (`textItem` adds `text: v`)
- Modify: `web/src/api/loomTypes.ts` (the `Item.text` doc comment: a text item's raw Markdown, sent by a newer loom)
- Modify: `.env.template` (`# LOOM_TRANSITION_OUTPUT_TIMEOUT=30m`, with a one-line comment)
- Modify: `docs/ARCHITECTURE.md` (a `loom.transition_outputs` bullet beside `loom.close`), `api/internal/workers/CLAUDE.md` (the budget rule's example names both loom tasks)

**Interfaces:**
- Consumes: everything above.
- Config:
  - `LOOM_TRANSITION_OUTPUT_TIMEOUT` is parsed with `time.ParseDuration`. Unset means
    `30 * time.Minute`.
  - Unparseable or `<= 0` → the error
    `"LOOM_TRANSITION_OUTPUT_TIMEOUT must be a positive duration"`.
  - Setting it without `LOOM_URL` joins the existing "LOOM_* variables are set but LOOM_URL is not"
    check.

- [ ] **Step 1: Write the failing config tests.**
  - `TestLoadLoom_TransitionOutputTimeout`:
    - unset → 30m;
    - `"45m"` → 45m;
    - `"soon"`, `"0s"` and `"-1m"` → an error containing
      `LOOM_TRANSITION_OUTPUT_TIMEOUT must be a positive duration`;
    - set without `LOOM_URL` → the partial-set error.

- [ ] **Step 2: Run them to see them fail.**
  - Run: `loom job run -d "122 config" -- nix develop -c sh -c 'cd api && go test ./internal/config/ -run TestLoadLoom'`
  - Expected: FAIL.

- [ ] **Step 3: Implement the config, and wire the worker.** Inside `if loomCfg != nil`:
  - Build `transitionRuns := repository.NewTransitionActionRunRepository(db)`.
  - Build a `WorkItemService`:
    - `WithWorkItemRepos(workItemRepo, repository.NewWorkItemEventRepository(db), commentRepo, repository.NewRelationRepository(db), attachmentRepo, repository.NewTimeEntryRepository(db), watcherRepo)`
    - `WithProjectContext(projectRepo, memberRepo, workflowRepo, repository.NewProjectTypeWorkflowRepository(db), queueRepo, milestoneRepo)`
    - Use the constructors the server uses. Check `api/cmd/server/main.go`'s names.
    - `SetPublisher(eventPublisher)`, and `SetEmbedCache` with the same semantic-search flag cache
      the milestone service gets.
  - Build `service.NewTransitionOutputService(...)` with:
    - `Loom: loom.New(...)`, reusing the one client value;
    - `Sessions` (the loom session repository), `Comments: commentRepo`, `Poster` (the
      `WorkItemService`), `Items: workItemRepo`, `Projects: projectRepo`,
      `Statuses: workflowRepo`, `Users: userRepo`, `Members: memberRepo`;
    - `AgentUserEmail: loomCfg.AgentUser`, `Timeout: loomCfg.TransitionOutputTimeout`.
  - Call `agentSessions.SetOutputHold(transitionRuns)`.
  - Register `scheduler.Add(workers.PeriodicTask{Name: "loom.transition_outputs", Interval: 15 * time.Second, Fn: transitionOutputs.Advance})`
    with a comment: its own task, so a slow transcript read never delays `loom.sync` or
    `loom.close`.

- [ ] **Step 4: Update the stub, the type comment, `.env.template` and the docs as listed.**

- [ ] **Step 5: Run the whole API test suite and the docs lint.**
  - Run: `loom job run -d "122 api + docs" -- nix develop -c sh -c 'make test-api && make lint-docs'`
  - Expected: PASS. Also confirm `go build ./cmd/worker` compiles (it is part of `make test-api`'s
    `go test ./...`).

- [ ] **Step 6: Commit.**
  ```bash
  git add api/internal/config/loom.go api/internal/config/loom_test.go api/cmd/worker/main.go test/e2e/stubs/loom/server.mjs web/src/api/loomTypes.ts .env.template docs/ARCHITECTURE.md api/internal/workers/CLAUDE.md
  git commit -m "[ADEVT-122] Run loom.transition_outputs in the worker; config, stub and docs"
  ```

### Task 9: Hand-off

- [ ] **Step 1: Post the recorder contract on ADEVT-119** (comment only, via the weaver MCP
  `add_comment`). Include:
  - the `TransitionRunInput` fields;
  - "call `RecordRun` after every successful dispatch; it filters";
  - that the server must build a `TransitionOutputService` with `Runs` set (the worker already runs
    the task);
  - that the E2E loom stub's text items now carry `text`.
- [ ] **Step 2: Tell the ADEVT-121 session about the template change** (`loom session send "[ADEVT-121] Prompt context buil…"`, its exact title from `loom session list`).
  - The `PostOutput` line in `agent_prompt.tmpl`'s "How to work".
  - The note appended in `ApplyTransitionAction`.

---

## Addendum: owner decisions after the final review (spec section 14)

Tasks 10–12 implement spec section 14. Global Constraints still apply.

### Task 10: The timeout counts idle time only (spec 14.1)

**Files:**
- Modify: `api/internal/service/transition_output.go` (`wait`, `waitOrPaused`, the reason constant)
- Modify: `api/internal/config/loom.go` (the doc comment), `.env.template`, `MANUAL_INSTALL.md`, `docs/ARCHITECTURE.md` (the timeout wording: idle time)
- Test: `api/internal/service/transition_output_test.go`

**Interfaces:**
- `wait(ctx, run)` never times out; it leaves the run pending.
- `waitOrPaused(ctx, run, st)`:
  - at rest → `failed` with `reasonPaused`, as before;
  - `st.Status` is Running, Loading or Prompting → pending;
  - otherwise, if `now.After(max(run.CreatedAt, since) + Timeout)` → `timed_out`. `since` is `st.Since` parsed as RFC 3339; if it doesn't parse, use `run.CreatedAt` alone;
  - otherwise → pending.
- The reason is `"no reply after the session sat idle for " + durationWords(s.d.Timeout)`. Rename the constant to `reasonIdlePrefix`.
- Add the loom status constants that the package lacks (`loomStatusLoading`, `loomStatusPrompting`) beside `loomStatusReady`, if they aren't defined already.

- [ ] **Step 1: Update and write the failing tests.**
  - `TestAdvance_TimeoutNote`: Ready since `toT0`, now = `toT0 + 31m` → `timed_out`. The body ends `...: no reply after the session sat idle for 30 minutes.`
  - `TestAdvance_RunningNeverTimesOut`: Running, now = `toT0 + 3h` → pending. Do the same for Loading and Prompting, as subtests.
  - `TestAdvance_IdleCountsFromSince`:
    - Ready since `toT0 + 20m`, now = `toT0 + 45m` → pending.
    - The same, with now = `toT0 + 51m` → `timed_out`.
  - `TestAdvance_IdleUnparseableSinceCountsFromCreated`: Ready with since `"garbage"`, now = `toT0 + 31m` → `timed_out`.
  - `TestAdvance_LoomUnreachableStaysPending`: at `toT0 + 31m` it stays pending, where it timed out before. Do the same for `TestAdvance_RowLookupErrorWaits` at `+31m`.
- [ ] **Step 2: Run them to see them fail:** `loom job run -d "122 idle timeout" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestAdvance'`
- [ ] **Step 3: Implement it.** Update the docs wording: the setting is how long a run waits *while the session is idle* before the internal "no reply" note.
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ ./internal/config/ -race` and `make lint-docs`. Both should pass.
- [ ] **Step 5: Commit** with `[ADEVT-122] The output timeout counts only the time the session sits idle`.

### Task 11: Questions go through the question tool (spec 14.2)

**Files:**
- Modify: `api/internal/service/agent_prompt.tmpl` (the question line under `.PostOutput`), `api/internal/service/agent_session_transition.go` (`postOutputNote`)
- Test: `api/internal/service/agent_prompt_test.go`, `api/internal/service/agent_session_transition_test.go`

**Interfaces:** the exact strings are in spec 14.2. Without `.PostOutput`, the template renders byte-for-byte as before, and `TestRenderAgentPrompt_Golden` stays unchanged.

- [ ] **Step 1: Update the tests.**
  - `TestRenderAgentPrompt_PostOutput`: contains the new question line and lacks `Ask your questions here, in this session`.
  - `TestApplyTransitionAction_PostOutputNote`: the expected note matches spec 14.2.
- [ ] **Step 2: Run them to see them fail. Step 3: Implement it. Step 4: Run** `cd api && go test ./internal/service/ -run "TestRenderAgentPrompt|TestApplyTransitionAction" -race`.
- [ ] **Step 5: Commit** with `[ADEVT-122] Tell the agent to ask through the question tool when its reply is posted`.

### Task 12: One posting action per transition (spec 14.3)

**Files:**
- Modify: `api/internal/service/transition_action.go` (Create and Update), plus tests in `transition_action_test.go`
- Test: the transition action handler test (the entry point the admin form hits). Find it under `api/internal/handler/`.
- Modify: `web/src/utils/transitionActions.ts` (`postOutputTaken`) and its `.test.ts`
- Modify: `web/src/components/transitionActions/TransitionActionFormModal.tsx`. It needs the transition's actions; pass them from the parent that renders the modal.
- Modify: `web/src/i18n/*.json` (all nine locale files): `errors.transition_action_post_output_taken` and `admin.workflowActions.postOutputTaken`, translated
- Modify: `test/e2e/tests/admin/transition-actions.spec.ts`, only if an existing assertion breaks

**Interfaces:**
- The keyed error is in spec 14.3.
- `postOutputTaken(actions: readonly { id: string; post_output_as_comment: boolean }[], editingId: string | null): boolean` returns true when an action other than `editingId` has the flag.

- [ ] **Step 1: Write the failing tests.**
  - **Service:**
    - Create with the flag omitted when another action posts → false.
    - Create with the flag omitted when none posts → true.
    - Create with explicit true when another posts → `ErrValidation`, key `transition_action_post_output_taken`.
    - Update to true when another posts → the same error.
    - Updating the posting action itself (any field) → ok.
    - A disabled posting action still counts.
  - **Handler:** POST with `post_output_as_comment: true` on a transition whose other action posts → 400, with `error_key` `transition_action_post_output_taken`.
  - **Web unit:** `postOutputTaken` with none, with another, and with only the edited action posting.
- [ ] **Step 2: Run them to see them fail.**
- [ ] **Step 3: Implement it.** The modal behaviour:
  - A new action's toggle starts on only when `!postOutputTaken(actions, null)`.
  - While another action posts, the toggle is off and disabled, and the hint shows beneath it.
- [ ] **Step 4: Run**
  - `cd api && go test ./internal/service/ ./internal/handler/ -race`
  - `make test-web` (lint, Vitest including the i18n completeness suite, typecheck and build)
- [ ] **Step 5: Commit** with `[ADEVT-122] Allow one action per transition to post its output`.
