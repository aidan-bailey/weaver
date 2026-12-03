# Close a Loom Session and Archive Its Chats — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Close session action on a work item's Agent tab that pauses the loom session, copies every conversation and subagent transcript plus loom's chat zip into Weaver, kills the session, and lets the item show the archived chats read-only afterwards.

**Architecture:** `POST …/agent-session/close` only marks the `loom_sessions` row. The worker's existing 30 s `loom.sync` task advances closing rows through a persisted step machine (pausing → waiting_jobs → copying → archiving → killing → closed). Turn JSON and the zip go to the existing object storage under `loom-archives/<row id>/`; a `loom_session_chats` table indexes them. The Agent tab gains close/closing UI and an archived-chats view that reuses `TurnList`.

**Tech Stack:** Go 1.25 (chi, database/sql + lib/pq, zerolog, minio-go via `storage.Storage`), Postgres migrations, React + TanStack Query + react-i18next, Vitest, Playwright, the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-03-loom-close-session-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-40]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path, never `git add -A`/`.`.
- Run Go through `nix develop -c` (mise is absent on this machine), e.g. `cd api && nix develop -c go test ./internal/loom/... -race`. Run heavy commands through `loom job run -d "<what>" -- <cmd>`.
- Dependencies point handler → service → repository; `service` declares the interfaces it consumes.
- Every returned error is wrapped with context (`fmt.Errorf("…: %w", err)`); user-facing errors are `model.NewKeyedError(sentinel, "snake_key", "english", params)`, and each new key goes into `web/src/i18n/en.json` and every other locale (ar, de, es, fr, ja, ko, pt, zh) as `errors.<key>`.
- Times are stored and sent in UTC. Log through `log.Ctx(ctx)`.
- Items are addressed by project key and number; new routes hang under the existing `agent-session` route.
- Never call loom `Kill` before `archived_at` is set on the row. Never kill as a failure response.
- 80%+ coverage per Go package touched; every HTTP-reachable path has a handler test.
- Keep the object-storage names `minio`/`MINIO_*`/`storage.NewMinIOStorage` as they are.

## Review Focus

1. **A loom 404 on a closing row seen outside the step machine** (`Get` on the web path, a relay, `Sync`'s refresh). The row must end with `close_step = closed` if `archived_at` is set, else `failed`/`agent_session_gone`, never a bare `end()`. Tests: Task 3 `TestAgentClose_GoneDuringRefresh`, `TestAgentClose_GoneOnGet`.
2. **A worker restart or loom outage mid-copy.** The next run must skip chats already stored at the same `loom_bytes`, not re-copy or lose them. Test: Task 3 `TestAgentClose_CopyResumesSkippingStoredChats`.
3. **An archive read for a session row or chat belonging to another item** must answer 404 `agent_archive_not_found`, not leak the blob. Tests: Task 4 `TestAgentArchives_OtherItemRefused`, Task 5 `TestAgentSessionHandler_ArchiveChat_OtherItem404`.
4. **Replying to or answering a session while it closes.** Must be 409 `agent_session_closing`, and the tab must disable the reply box. Tests: Task 3 `TestAgentClose_SendAndAnswerRefusedWhileClosing`, Task 6 `closingState` cases.
5. **A zip larger than the client's 8 MB `maxBody` or sent without `Content-Length`** must stream intact. Tests: Task 2 `TestChatsArchive_StreamsPastMaxBody`, Task 3 `TestAgentClose_ArchiveWithoutLength`.

---

## File Structure

| File | Responsibility |
|---|---|
| `api/internal/database/migrations/000070_loom_session_close.{up,down}.sql` | New `loom_sessions` columns and `loom_session_chats` |
| `api/internal/model/loom_session.go` | Close fields, step constants, `LoomSessionChat` |
| `api/internal/repository/loom_session.go` | Close-state writes, archived-session reads |
| `api/internal/repository/loom_session_chat.go` (new) | `loom_session_chats` upsert/list/get |
| `api/internal/loom/client.go` | `Pause`, `Chats`, `ChatTurns`, `ChatsArchive`, `LiveJobs`, new sentinels |
| `api/internal/service/agent_session.go` | Interfaces, `Close`, `CopyNow`, the 404 router, `Sync` split, guards |
| `api/internal/service/agent_session_close.go` (new) | The step machine and archive storage keys |
| `api/internal/service/agent_session_archive.go` (new) | `ListArchives`, `ArchivedChat`, `ArchiveZip` |
| `api/internal/handler/agent_session.go` | Response fields, four new handlers |
| `api/cmd/server/main.go`, `api/cmd/worker/main.go` | Routes; storage and chat repo wiring |
| `web/src/api/agentSessions.ts`, `web/src/api/loomTypes.ts` | Types and calls |
| `web/src/hooks/useAgentSession.ts` | Close/copy-now mutations, archives queries |
| `web/src/utils/agentSession.ts` (+ test) | `closingState`, badge for closing, archive grouping |
| `web/src/components/agent/AgentTab.tsx`, `CloseAgentModal.tsx` (new), `AgentClosing.tsx` (new), `AgentArchives.tsx` (new) | UI |
| `test/e2e/stubs/loom/server.mjs`, `test/e2e/tests/workitems/agent-close.spec.ts` (new) | E2E |
| `docs/ARCHITECTURE.md` | A paragraph on closing and archives |

---

### Task 1: Schema, model and repositories

**Files:**
- Create: `api/internal/database/migrations/000070_loom_session_close.up.sql`, `.down.sql` (use `make migrate-new name=loom_session_close` or create the pair by hand with the next number, 000070)
- Modify: `api/internal/model/loom_session.go`, `api/internal/repository/loom_session.go`
- Create: `api/internal/repository/loom_session_chat.go`
- Test: `api/internal/repository/loom_session_test.go`, `api/internal/repository/loom_session_chat_test.go`

**Interfaces:**
- Produces (model):
  ```go
  const (
      LoomCloseStepPausing     = "pausing"
      LoomCloseStepWaitingJobs = "waiting_jobs"
      LoomCloseStepCopying     = "copying"
      LoomCloseStepArchiving   = "archiving"
      LoomCloseStepKilling     = "killing"
      LoomCloseStepClosed      = "closed"
      LoomCloseStepFailed      = "failed"
      LoomChatConversation     = "conversation"
      LoomChatAgent            = "agent"
  )
  // LoomSession gains:
  CloseRequestedAt *time.Time; CloseRequestedBy *uuid.UUID; CloseStep *string; CloseError *string
  CloseSkipJobs bool; ArchiveZipKey *string; ArchiveZipBytes *int64; ArchivedAt *time.Time
  func (s *LoomSession) Closing() bool // CloseRequestedAt != nil && EndedAt == nil

  type LoomSessionChat struct {
      ID, LoomSessionRowID uuid.UUID
      Kind, LoomChatID, ConversationID string
      Entrypoint, AgentType, Description *string
      IsCurrent bool
      StartedAt, UpdatedAtLoom *time.Time
      LoomBytes int64
      TurnCount int
      StorageKey string
      CreatedAt time.Time
  }
  ```
- Produces (`*repository.LoomSessionRepository`, all `at` in UTC, all updates `WHERE id = $1`):
  - `RequestClose(ctx, id, by uuid.UUID, at time.Time) error`: sets `close_requested_at=at, close_requested_by=by, close_step='pausing', close_error=NULL, close_skip_jobs=false`, only `AND ended_at IS NULL` (0 rows → `model.ErrNotFound`).
  - `SetCloseStep(ctx, id uuid.UUID, step string, at time.Time) error`: sets `close_step`, clears `close_error`.
  - `SetCloseError(ctx, id uuid.UUID, key string, at time.Time) error`.
  - `SetCloseSkipJobs(ctx, id uuid.UUID, at time.Time) error`.
  - `FailClose(ctx, id uuid.UUID, key string, at time.Time) error`: `close_step='failed', close_error=key, close_requested_at=NULL`.
  - `SetArchived(ctx, id uuid.UUID, zipKey *string, zipBytes *int64, at time.Time) error`: sets both zip columns, `archived_at=at`, `close_step='killing'`, clears `close_error`.
  - `EndClose(ctx, id uuid.UUID, step string, closeErr *string, at time.Time) error`: in one UPDATE, `ended_at=at, api_key_id=NULL, close_step=step, close_error=closeErr`, only `AND ended_at IS NULL`. (`api_key_id` clears as `End` does today; check `End`'s SQL and mirror it.)
  - `GetForItem(ctx, id, workItemID uuid.UUID) (*model.LoomSession, error)`: `model.ErrNotFound` when absent.
  - `ListArchivedForItem(ctx, workItemID uuid.UUID) ([]model.LoomSession, error)`: query const `listArchivedForItemQuery`.
  - `NeedsYouForUser` gains `AND ls.close_requested_at IS NULL`.
- Produces (`*repository.LoomSessionChatRepository`, `NewLoomSessionChatRepository(db *sql.DB)`):
  - `Upsert(ctx, c *model.LoomSessionChat) error`: `ON CONFLICT (loom_session_row_id, kind, loom_chat_id) DO UPDATE` every non-key column; sets `c.ID`/`c.CreatedAt` from `RETURNING`.
  - `ListBySession(ctx, rowID uuid.UUID) ([]model.LoomSessionChat, error)`: query const `listChatsBySessionQuery`, `ORDER BY is_current DESC, started_at NULLS LAST, loom_chat_id`.
  - `Get(ctx, rowID, chatID uuid.UUID) (*model.LoomSessionChat, error)`: `WHERE id = $2 AND loom_session_row_id = $1`; `model.ErrNotFound` when absent.

- [ ] **Step 1: Write the migration pair** exactly as spec §5.1's two tables give the columns (FK `close_requested_by REFERENCES users(id) ON DELETE SET NULL`; `loom_session_chats` FK `ON DELETE CASCADE`; `UNIQUE (loom_session_row_id, kind, loom_chat_id)`; `CHECK (kind IN ('conversation','agent'))`). The down file drops the table and the eight columns.

- [ ] **Step 2: Write the failing query-shape tests** (no Go test reaches Postgres here; follow `TestLatestForProjectQuery_Shape`)

```go
func TestListArchivedForItemQuery_Shape(t *testing.T) {
    for _, want := range []string{
        "work_item_id = $1",
        "ended_at IS NOT NULL",
        "archived_at IS NOT NULL OR EXISTS (SELECT 1 FROM loom_session_chats c WHERE c.loom_session_row_id = loom_sessions.id)",
        "ORDER BY created_at DESC",
    } { if !strings.Contains(listArchivedForItemQuery, want) { t.Errorf("lacks %q", want) } }
}
func TestNeedsYouQuery_SkipsClosing(t *testing.T) // needsYouForUserQuery (extract the literal to a const if inline) contains "ls.close_requested_at IS NULL"
func TestLoomSessionColumns_IncludeClose(t *testing.T) // loomSessionColumns contains each of the eight new column names
func TestListChatsBySessionQuery_Shape(t *testing.T) // "loom_session_row_id = $1", "ORDER BY is_current DESC, started_at NULLS LAST, loom_chat_id"
func TestUpsertChatQuery_Shape(t *testing.T) // upsertChatQuery contains "ON CONFLICT (loom_session_row_id, kind, loom_chat_id) DO UPDATE"
```

- [ ] **Step 3: Run them to verify they fail**
Run: `cd api && nix develop -c go test ./internal/repository/ -run 'Query_Shape|SkipsClosing|IncludeClose' -v`
Expected: FAIL (undefined consts).

- [ ] **Step 4: Implement** the model fields and constants, extend `loomSessionColumns` and `scanLoomSession` (null-safe like the existing fields, times `.UTC()`), add the repository methods above, and the new chat repository (scan helper like `scanLoomSession`).

- [ ] **Step 5: Run the repository tests and build**
Run: `cd api && nix develop -c go test ./internal/repository/ -v -race && nix develop -c go build ./...`
Expected: PASS.

- [ ] **Step 6: Commit**
```bash
git add api/internal/database/migrations/000070_loom_session_close.up.sql api/internal/database/migrations/000070_loom_session_close.down.sql api/internal/model/loom_session.go api/internal/repository/loom_session.go api/internal/repository/loom_session_chat.go api/internal/repository/loom_session_test.go api/internal/repository/loom_session_chat_test.go
git commit -m "[ADEVT-40] Store close state and archived chat index for loom sessions"
```

---

### Task 2: Loom client

**Files:**
- Modify: `api/internal/loom/client.go`
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces:
  ```go
  var ErrNotFinished = errors.New("loom did not finish the request in time") // 503 from Pause or Kill only
  var ErrArchiveBusy = errors.New("loom is still building the chat archive")  // 504 from ChatsArchive
  const ArchiveTimeout = 10 * time.Minute
  // SessionState gains: LiveJobs int  — count of jobs[] whose state is held, queued or running
  type ChatConversation struct { ID string `json:"id"`; Entrypoint string `json:"entrypoint"`; Current bool `json:"current"`; Started string `json:"started"`; Updated string `json:"updated"`; Bytes int64 `json:"bytes"` }
  type ChatAgent struct { ID string `json:"id"`; Conversation string `json:"conversation"`; Type string `json:"type"`; Description string `json:"description"`; Teammate bool `json:"teammate"`; State string `json:"state"`; Started string `json:"started"`; Missing bool `json:"missing"`; Bytes int64 `json:"bytes"` }
  type Chats struct { Conversations []ChatConversation `json:"conversations"`; Agents []ChatAgent `json:"agents"` }
  type ChatPage struct { Turns []json.RawMessage `json:"turns"`; Earlier *int64 `json:"earlier"` }
  func (c *Client) Pause(ctx context.Context, id int64) error
  func (c *Client) Chats(ctx context.Context, id int64) (Chats, error)
  func (c *Client) ChatTurns(ctx context.Context, id int64, of, agent, before string) (ChatPage, error) // GET /sessions/{id}/turns?of=&agent=&before= (empty values omitted)
  func (c *Client) ChatsArchive(ctx context.Context, id int64) (io.ReadCloser, int64, error)         // size = resp.ContentLength (-1 when unknown)
  ```
  `Kill` keeps its signature; a 503 from it now maps to `ErrNotFinished`. Every other route keeps mapping 5xx to `ErrUnreachable`. `Chats` and `Turns` lists that loom sends as `null` decode to empty slices.

- [ ] **Step 1: Write the failing tests** (an `httptest.Server` per case, as the existing tests do)

```go
func TestPause_PostsAndMaps503(t *testing.T)            // POST /api/v1/sessions/7/pause; 200 → nil; 503 → errors.Is(err, ErrNotFinished); 409 → *RejectedError{Status:409}
func TestKill_503IsNotFinished(t *testing.T)            // 503 → ErrNotFinished; 502 → ErrUnreachable
func TestSession_CountsLiveJobs(t *testing.T)           // jobs: held, queued, running, done, failed → LiveJobs == 3; jobs: null → 0
func TestChats_DecodesIndex(t *testing.T)               // conversations/agents fields round-trip; {"conversations":null,"agents":null} → empty slices
func TestChatTurns_PassesParams(t *testing.T)           // query has of=<uuid>, agent=a1, before=40; empty agent/before absent; earlier null → nil; earlier 12 → 12
func TestChatsArchive_StreamsPastMaxBody(t *testing.T)  // server writes 9<<20 bytes, application/zip; io.ReadAll(body) len == 9<<20; size == 9<<20
func TestChatsArchive_504IsBusy409Rejected(t *testing.T) // 504 → ErrArchiveBusy; 409 → *RejectedError{Status:409}
```

- [ ] **Step 2: Run them to verify they fail**
Run: `cd api && nix develop -c go test ./internal/loom/ -v -race`
Expected: FAIL (undefined).

- [ ] **Step 3: Implement.** Factor the status mapping out of `do` into `statusError(method, path string, status int, data []byte) error`, so `ChatsArchive` can reuse it on a streamed response (it builds its own request with `Accept: application/zip` and an `http.Client{Timeout: ArchiveTimeout}`, and returns `resp.Body` unread on 2xx). Pause and Kill pass a flag, or wrap `do`, so that 503 becomes `ErrNotFinished`.

- [ ] **Step 4: Run tests and coverage**
Run: `cd api && nix develop -c go test ./internal/loom/ -race -cover`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 5: Commit**
```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go
git commit -m "[ADEVT-40] Loom client: pause, chat index, chat turns and chat archive"
```

---

### Task 3: Service — Close, Copy now and the step machine

**Files:**
- Modify: `api/internal/service/agent_session.go`
- Create: `api/internal/service/agent_session_close.go`
- Test: `api/internal/service/agent_session_close_test.go` (new), and update fakes in `api/internal/service/agent_session_test.go` and `api/internal/handler/agent_session_test.go` for the widened interfaces

**Interfaces:**
- Consumes: Task 1's repository methods and model; Task 2's client.
- Produces:
  ```go
  // AgentSessionRepository gains: RequestClose, SetCloseStep, SetCloseError, SetCloseSkipJobs, FailClose,
  //   SetArchived, EndClose, GetForItem, ListArchivedForItem (Task 1 signatures)
  // LoomClient gains: Pause, Chats, ChatTurns, ChatsArchive (Task 2 signatures)
  type AgentChatRepository interface {
      Upsert(ctx context.Context, c *model.LoomSessionChat) error
      ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionChat, error)
      Get(ctx context.Context, rowID, chatID uuid.UUID) (*model.LoomSessionChat, error)
  }
  type AgentArchiveStorage interface {
      Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (*storage.ObjectInfo, error)
      Get(ctx context.Context, key string) (io.ReadCloser, *storage.ObjectInfo, error)
  }
  // AgentSessionDeps gains: Chats AgentChatRepository; Storage AgentArchiveStorage
  const agentCloseBudget = 2 * time.Minute
  func (s *AgentSessionService) Close(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error)
  func (s *AgentSessionService) CopyNow(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error)
  // storage keys (agent_session_close.go):
  func archiveKey(rowID uuid.UUID, rest string) string // "loom-archives/<rowID>/" + rest
  // conversation: "conversations/<url.PathEscape(conv)>.json"; agent: "agents/<esc(conv)>/<esc(agent)>.json";
  // zip: "chats.zip"; session object: "session.json"
  ```
  New keyed errors: `agent_session_closing` (ErrConflict), `agent_session_not_closing` (ErrConflict), `loom_chats_unreadable` (used as a close_error key; also `model.NewKeyedError(model.ErrConflict, …)`).

Behaviour (spec §5.3 is normative; this restates only what the tests pin):
- `Close`: write roles; `errLoomNotConfigured` when disabled; the row must be active with a loom ID (`active()` semantics). Already `Closing()` → return the view unchanged. Else `RequestClose(row.ID, info.UserID, now)`. Returns `Get`'s view shape (`AgentSessionView`, `Loom` nil is fine).
- `CopyNow`: write roles; not `Closing()` → `agent_session_not_closing`; step `waiting_jobs` → `SetCloseSkipJobs`; any other closing step → unchanged.
- `Sync` becomes two phases. Phase 1 refreshes every active row as today, keeping each row's `(raw, state)` for phase 2. A 404 on a `Closing()` row goes to `closeGone` instead of `end`. Phase 2 runs `advanceClose(ctx, row, raw, st)` for each `Closing()` row refreshed without error, in `ListActive` order, and stops starting new rows (or new chats inside `copying`) once `agentCloseBudget` has elapsed since phase 2 began. Phase 1's "loom unreachable → record sync_error and return" still returns before phase 2.
- `advanceClose` loops over steps until one must wait, persisting each transition with `SetCloseStep`:
  - **pausing**: status `Paused`/`Recoverable` → next. Else call `Pause`. On success, re-read `Session` once and continue if it is now `Paused`. `ErrNotFinished` or any `*RejectedError` → stay, with no error recorded.
  - **waiting_jobs**: `st.LiveJobs > 0 && !row.CloseSkipJobs` → stay. Else `Put` `session.json` (the raw Session object, `application/json`) → next.
  - **copying**: `Chats`, then load existing rows with `ListBySession`. For each conversation, then each agent with `!Missing`: skip it if an existing row of the same kind and id has the same `LoomBytes`. Otherwise page `ChatTurns(of=conv, agent, before)` from `before=""`, prepending each earlier page until `Earlier == nil`. `Put` the file `{"conversation":conv,"agent":agentOrNull,"remote_url":<Session.remote_url>,"turns":[…]}` as `application/json`, then `Upsert` the row (`TurnCount = len(turns)`; `started`/`updated` parsed with `time.RFC3339Nano`, nil on parse failure). A `*RejectedError{409}` from `Chats` → `FailClose(loom_chats_unreadable)`. (Plan call: `remote_url` goes in each file so the viewer needs no second read; `session.json` is still written.)
  - **archiving**: `ChatsArchive`. `ErrArchiveBusy` → `SetCloseError("loom_archive_busy")`, stay. `*RejectedError{409}` → no zip. With size -1, copy the body to `os.CreateTemp("", "loom-archive-*")` first to learn the size, then remove the temp file. `Put` `chats.zip` as `application/zip`, then `SetArchived(key, bytes)`; with no zip, `SetArchived(nil, nil)`.
  - **killing**: `Kill`. nil or `loom.ErrNotFound` → revoke the key, then `EndClose(closed, nil)`. `ErrNotFinished` → stay.
  - Transient errors (`ErrUnreachable`, `ErrUnauthorized`, storage or repository errors): `SetCloseError(syncErrorKey(err) or "archive_storage_failed")`, stay.
- `closeGone(ctx, row)`: revoke the key; `ArchivedAt != nil` → `EndClose(closed, nil)`; else `EndClose(failed, "agent_session_gone")`. `Get` and `relayError` call it instead of `end` when `row.Closing()`.
- `Send` and `Answer` on a `Closing()` row → `agent_session_closing`, before calling loom.
- `EndForItem` returns nil without ending a `Closing()` row.

- [ ] **Step 1: Update the fakes** so both packages compile. `asFakeSessions` records close writes into its row map. `asFakeLoom` gains scripted `pauseErr`, `sessions []loom.SessionState` (one returned per call), `chats loom.Chats`, `pages map[string][]loom.ChatPage` keyed by `of|agent`, `archive []byte`, `archiveSize int64`, `archiveErr`, `killErr`, and a `calls []string` log. Add `asFakeChats` and `asFakeStorage` (an in-memory map of key → bytes and content type). Do the same minimal additions to the handler test's fakes.

- [ ] **Step 2: Write the failing tests** in `agent_session_close_test.go`
```go
func TestAgentClose_Roles(t *testing.T)                        // viewer → ErrForbidden; member → close_step "pausing", close_requested_by = member
func TestAgentClose_Idempotent(t *testing.T)                   // second Close on a closing row: no second RequestClose, same view
func TestAgentClose_RetryAfterFailure(t *testing.T)            // row with close_step failed, close_requested_at nil → Close sets pausing again
func TestAgentClose_NotConfiguredAndNoSession(t *testing.T)    // loom_not_configured; ended row → agent_session_gone
func TestAgentCopyNow(t *testing.T)                            // not closing → agent_session_not_closing; waiting_jobs → CloseSkipJobs true; copying → unchanged
func TestAgentClose_HappyPathOneRun(t *testing.T)              // Running → Pause ok → re-read Paused, LiveJobs 0 → 1 conv (2 pages) + 1 agent copied → zip stored → Kill → ended_at set, close_step "closed", key revoked; calls order pause<…<kill
func TestAgentClose_PauseRetriedOn503And409(t *testing.T)      // ErrNotFinished and RejectedError{409} → step stays "pausing", close_error nil, no FailClose
func TestAgentClose_WaitsForJobsUntilCopyNow(t *testing.T)     // LiveJobs 2 → stays waiting_jobs; after CopyNow → copies
func TestAgentClose_CopyStitchesPagesOldestFirst(t *testing.T) // pages [turns 30,40 earlier=2] then [10,20 earlier=nil] → stored turns 10,20,30,40; TurnCount 4; remote_url set
func TestAgentClose_CopyResumesSkippingStoredChats(t *testing.T) // existing row same LoomBytes → no ChatTurns call for it; different bytes → re-copied
func TestAgentClose_SkipsMissingAgents(t *testing.T)           // agent Missing:true → no ChatTurns, no row
func TestAgentClose_ChatsUnreadableFails(t *testing.T)         // Chats 409 → close_step failed, close_error loom_chats_unreadable, close_requested_at nil, no Kill
func TestAgentClose_ArchiveBusyStays(t *testing.T)             // ErrArchiveBusy → step archiving, close_error loom_archive_busy, no Kill
func TestAgentClose_NoChatsNoZip(t *testing.T)                 // ChatsArchive 409 → SetArchived(nil,nil), then killed
func TestAgentClose_ArchiveWithoutLength(t *testing.T)         // size -1 → stored bytes equal body, ArchiveZipBytes == len
func TestAgentClose_NeverKillsBeforeArchived(t *testing.T)     // storage Put of chats.zip fails → close_error archive_storage_failed, no Kill call
func TestAgentClose_KillNotFoundCountsAsDone(t *testing.T)     // Kill ErrNotFound → closed
func TestAgentClose_GoneDuringRefresh(t *testing.T)            // Sync refresh 404: archived_at set → closed; unset → failed + agent_session_gone; never plain End
func TestAgentClose_GoneOnGet(t *testing.T)                    // Get on a closing row with loom 404 → failed + agent_session_gone
func TestAgentClose_SendAndAnswerRefusedWhileClosing(t *testing.T) // agent_session_closing; loom Send/Answer not called
func TestAgentClose_EndForItemLeavesClosingRow(t *testing.T)   // EndForItem → row not ended
func TestAgentClose_BudgetStopsAndNextRunResumes(t *testing.T) // Now advances 3 min per ChatTurns call → first Sync copies 1 of 2 convs and stops; second Sync copies the other and finishes
func TestAgentClose_SyncUnreachableSkipsPhaseTwo(t *testing.T) // refresh ErrUnreachable → no Pause call
func TestArchiveKey(t *testing.T)                              // archiveKey(id, "agents/c/a b.json") == "loom-archives/<id>/agents/c/a b.json"; path escaping of "../x" → "..%2Fx"
```

- [ ] **Step 3: Run them to verify they fail**
Run: `cd api && nix develop -c go test ./internal/service/ -run 'AgentClose|AgentCopyNow|ArchiveKey' -v`
Expected: FAIL (undefined).

- [ ] **Step 4: Implement** as above: the interfaces, deps and errors in `agent_session.go`; `advanceClose`, `closeGone`, the copy and archive helpers and `archiveKey` in `agent_session_close.go`; the guards in `Get`, `relayError`, `Send`, `Answer`, `EndForItem` and `Sync`.

- [ ] **Step 5: Run the package's tests with coverage**
Run: `cd api && nix develop -c go test ./internal/service/ -race -cover -run 'Agent|Archive'` then the whole package: `loom job run -d "service tests" -- sh -c 'cd api && nix develop -c go test ./internal/service/ -race -cover'`
Expected: PASS; `agent_session*.go` well covered (package ≥ 80%).

- [ ] **Step 6: Commit**
```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_close.go api/internal/service/agent_session_close_test.go api/internal/service/agent_session_test.go api/internal/handler/agent_session_test.go
git commit -m "[ADEVT-40] Close loom sessions through a step machine on the sync task"
```

---

### Task 4: Service — archive reads

**Files:**
- Create: `api/internal/service/agent_session_archive.go`
- Test: `api/internal/service/agent_session_archive_test.go`

**Interfaces:**
- Consumes: Task 1 `ListArchivedForItem`, `GetForItem`, chat repo `ListBySession`/`Get`; Task 3 deps `Chats`, `Storage`.
- Produces:
  ```go
  type AgentArchive struct { Session model.LoomSession; Chats []model.LoomSessionChat }
  func (s *AgentSessionService) ListArchives(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]AgentArchive, error)
  func (s *AgentSessionService) ArchivedChat(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, sessionID, chatID uuid.UUID) (io.ReadCloser, error)
  func (s *AgentSessionService) ArchiveZip(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, sessionID uuid.UUID) (io.ReadCloser, int64, error)
  // errAgentArchiveNotFound(): model.NewKeyedError(model.ErrNotFound, "agent_archive_not_found", "no such archived chat", nil)
  ```
  Read roles. They work whether or not the integration is enabled (archives outlive the setting). `GetForItem` or chat `Get` returning `ErrNotFound`, or a session with no `ArchiveZipKey` for `ArchiveZip`, → `agent_archive_not_found`. `ListArchives` returns `[]` (never nil) when there are none.

- [ ] **Step 1: Write the failing tests**
```go
func TestAgentArchives_ListWithChats(t *testing.T)       // two archived rows newest first, each with its chats; viewer allowed; no items → empty non-nil
func TestAgentArchives_Roles(t *testing.T)               // non-member → ErrNotFound; system key → ErrForbidden
func TestAgentArchives_ChatStreamsStoredFile(t *testing.T) // returns the bytes Put under the chat's StorageKey
func TestAgentArchives_OtherItemRefused(t *testing.T)    // session row of another item, or chat of another session → agent_archive_not_found
func TestAgentArchives_ZipAndNoZip(t *testing.T)         // zip bytes and size; ArchiveZipKey nil → agent_archive_not_found
func TestAgentArchives_WorkWhileLoomDisabled(t *testing.T) // service built with Loom nil still lists and streams
```
- [ ] **Step 2: Run to verify failure** — `cd api && nix develop -c go test ./internal/service/ -run AgentArchives -v` → FAIL.
- [ ] **Step 3: Implement** in `agent_session_archive.go` using `itemFor(…, agentReadRoles)`.
- [ ] **Step 4: Run to verify pass** — same command → PASS.
- [ ] **Step 5: Commit**
```bash
git add api/internal/service/agent_session_archive.go api/internal/service/agent_session_archive_test.go
git commit -m "[ADEVT-40] Read archived loom chats and zips for a work item"
```

---

### Task 5: Handlers, routes, wiring, error keys

**Files:**
- Modify: `api/internal/handler/agent_session.go`, `api/cmd/server/main.go`, `api/cmd/worker/main.go`, `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Test: `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: Tasks 3–4 service methods.
- Produces:
  - `agentSessionResponse` gains `CloseRequestedAt *time.Time json:"close_requested_at"`, `CloseStep *string json:"close_step"`, `CloseError *string json:"close_error"`, `CloseSkipJobs bool json:"close_skip_jobs"`, `ArchivedAt *time.Time json:"archived_at"` (UTC like the others).
  - `agentChatResponse{ID uuid.UUID "id"; Kind string "kind"; LoomChatID string "loom_chat_id"; ConversationID string "conversation_id"; Entrypoint *string "entrypoint"; AgentType *string "agent_type"; Description *string "description"; IsCurrent bool "is_current"; StartedAt *time.Time "started_at"; UpdatedAt *time.Time "updated_at"; Bytes int64 "bytes"; TurnCount int "turn_count"}`
  - `agentArchiveResponse{Session agentSessionResponse "session"; Chats []agentChatResponse "chats"; Zip *struct{Bytes int64 "bytes"} "zip"}`
  - Handlers and routes inside the existing `r.Route("/"+handler.PathAgentSession, …)`:
    - `Close` → `r.Post("/close", …)` → 202, `writeData(agentSessionViewResponse)`
    - `CopyNow` → `r.Post("/close/copy-now", …)` → 202, same body
    - `ListArchives` → `r.Get("/archives", …)` → 200, `writeData([]agentArchiveResponse)`
    - `ArchivedChat` → `r.Get("/archives/{sessionId}/chats/{chatId}", …)` → 200, raw body (no `data` envelope), `Content-Type: application/json`
    - `ArchiveZip` → `r.Get("/archives/{sessionId}/zip", …)` → 200, `Content-Type: application/zip`, `Content-Disposition: attachment; filename="<sanitized title>-chats.zip"` (keep `[A-Za-z0-9._-]`, map the rest to `-`), and `Content-Length`
    - A bad UUID in `sessionId` or `chatId` → 400 `CodeValidationError`.
  - Server: `agentDeps.Chats = repository.NewLoomSessionChatRepository(db)`, `agentDeps.Storage = store`, set even when loom is off, because archives stay readable.
  - Worker: open storage with `storage.NewMinIOStorage(cfg.StorageEndpoint, …)` exactly as the server does, inside `if loomCfg != nil`, and pass `Chats` and `Storage` into its `AgentSessionDeps`.
  - Error keys, added to all nine locales (English text in `en.json`; translate the rest): `loom_chats_unreadable`: "Loom can't read this session's chat folder, so it wasn't closed."; `loom_archive_busy`: "Loom is still building the chat archive; retrying."; `archive_storage_failed`: "Weaver couldn't store the archived chats; retrying."; `agent_session_closing`: "This agent session is being closed."; `agent_session_not_closing`: "This agent session isn't being closed."; `agent_archive_not_found`: "That archived chat doesn't exist."

- [ ] **Step 1: Write the failing handler tests** (chi-wired, as the existing tests are)
```go
func TestAgentSessionHandler_Close(t *testing.T)                  // member → 202 and data.session.close_step == "pausing"; viewer → 403
func TestAgentSessionHandler_CopyNow(t *testing.T)                // not closing → 409 error_key agent_session_not_closing; waiting_jobs → 202
func TestAgentSessionHandler_SendWhileClosing409(t *testing.T)    // error_key agent_session_closing
func TestAgentSessionHandler_ListArchives(t *testing.T)           // viewer → 200; data[0].chats[0].kind, data[0].zip.bytes; no zip → "zip": null
func TestAgentSessionHandler_ArchiveChat(t *testing.T)            // body equals stored file, Content-Type application/json
func TestAgentSessionHandler_ArchiveChat_OtherItem404(t *testing.T) // error_key agent_archive_not_found
func TestAgentSessionHandler_ArchiveChat_BadUUID400(t *testing.T)
func TestAgentSessionHandler_ArchiveZip(t *testing.T)             // application/zip, Content-Disposition attachment; filename sanitized from "[PROJ-1] Fix: login/redirect"
```
- [ ] **Step 2: Run to verify failure** — `cd api && nix develop -c go test ./internal/handler/ -run AgentSessionHandler -v` → FAIL.
- [ ] **Step 3: Implement** the handlers, routes, wiring and locale keys.
- [ ] **Step 4: Verify**
Run: `loom job run -d "api tests" -- sh -c 'cd api && nix develop -c go build ./... && nix develop -c go test ./... -race -cover'` and `cd web && npx vitest run src/i18n/i18n.test.ts`
Expected: PASS; handler and service packages ≥ 80%.
- [ ] **Step 5: Commit**
```bash
git add api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go api/cmd/worker/main.go web/src/i18n/*.json
git commit -m "[ADEVT-40] Close and archive routes; wire storage into the worker"
```

---

### Task 6: Frontend — close, closing and archived chats

**Files:**
- Modify: `web/src/api/agentSessions.ts`, `web/src/api/loomTypes.ts`, `web/src/hooks/useAgentSession.ts`, `web/src/utils/agentSession.ts`, `web/src/components/agent/AgentTab.tsx`, `web/src/components/agent/AgentConversation.tsx` (disable the reply box and asks while closing), `web/src/i18n/*.json`
- Create: `web/src/components/agent/CloseAgentModal.tsx`, `web/src/components/agent/AgentClosing.tsx`, `web/src/components/agent/AgentArchives.tsx`
- Test: `web/src/utils/agentSession.test.ts`

**Interfaces:**
- Consumes: Task 5's JSON.
- Produces:
  ```ts
  // AgentSession gains:
  close_requested_at: string | null; close_step: CloseStep | null; close_error: string | null; close_skip_jobs: boolean; archived_at: string | null
  export type CloseStep = 'pausing' | 'waiting_jobs' | 'copying' | 'archiving' | 'killing' | 'closed' | 'failed'
  // loomTypes Session gains: jobs: { id: number; state: string }[] | null
  export interface AgentChat { id: string; kind: 'conversation' | 'agent'; loom_chat_id: string; conversation_id: string; entrypoint: string | null; agent_type: string | null; description: string | null; is_current: boolean; started_at: string | null; updated_at: string | null; bytes: number; turn_count: number }
  export interface AgentArchive { session: AgentSession; chats: AgentChat[]; zip: { bytes: number } | null }
  export interface ArchivedChatFile { conversation: string; agent: string | null; remote_url: string; turns: Turn[] }
  closeAgentSession(projectKey, itemNumber): Promise<AgentSessionView>
  copyAgentNow(projectKey, itemNumber): Promise<AgentSessionView>
  listAgentArchives(projectKey, itemNumber): Promise<AgentArchive[]>
  getArchivedChat(projectKey, itemNumber, sessionId, chatId): Promise<ArchivedChatFile>
  archiveZipURL(projectKey, itemNumber, sessionId): string   // for fetch-with-bearer → blob, as AttachmentList.handleDownload does
  // hooks
  useCloseAgentSession(projectKey, itemNumber), useCopyAgentNow(projectKey, itemNumber) // invalidate the session view, the project list and needs-you keys like useStartAgentSession
  useAgentArchives(projectKey, itemNumber, enabled: boolean) // key [...agentSessionQueryKey, 'archives']; refetch when the view's session ends
  useArchivedChat(projectKey, itemNumber, sessionId, chatId)  // staleTime: Infinity (archives never change)
  // utils
  export function isClosing(s: AgentSession | null | undefined): boolean // !!s && !s.ended_at && !!s.close_requested_at
  export function liveJobCount(loom: Session | null | undefined): number // jobs with state held|queued|running
  export function groupArchiveChats(chats: AgentChat[]): { conversation: AgentChat; agents: AgentChat[] }[] // conversations in given order (current first), agents under their conversation_id; agents whose conversation is absent go under a synthetic group at the end keyed by conversation_id
  // AgentBadge gains 'closing' (color 'yellow'); agentBadge returns 'closing' for isClosing rows (before sync_error)
  // agentPollMs: live sessions (closing included) keep polling as today; unchanged
  ```
- UI (spec §5.5):
  - **Live, not closing**: *Close session* button beside the badge (same `canStart` gate), opening `CloseAgentModal`. The modal's body is the copy below, with Confirm and Cancel; Confirm calls `useCloseAgentSession` and shows `getLocalizedError` on failure.
  - **Closing** (`AgentClosing`): the badge plus the step text `agent.close.step.<close_step>`. In `waiting_jobs` it shows the `liveJobCount` and a *Copy now* button behind a one-line confirm. A `close_error` shows as `t('errors.<key>')`. `AgentConversation` still renders, but with the reply box and ask controls disabled (pass `readOnly`).
  - **Live with `close_step === 'failed'`** (not closing): the error, *Retry close* (calls close again), and the existing *Open in Loom* link.
  - **Archives** (`AgentArchives`), rendered below the ended message, or below the live view when earlier archives exist. With more than one archive, a `<select>` of sessions (title and archived date). Within the chosen archive, the conversation list from `groupArchiveChats`, with agents indented and labelled by `agent_type`/`description`. Choosing one fetches `useArchivedChat` and renders `<TurnList turns={file.turns} live={false} remote={file.remote_url} />`. A *Download zip* button appears when `zip` is set.
  - Copy (`en.json`; translate the rest): `agent.close.button` "Close session"; `agent.close.title` "Close this agent session?"; `agent.close.body` "The agent is paused, its chats are copied into Weaver, and then the loom session and its worktree are deleted. Push anything you want to keep first: unpushed work is lost."; `agent.close.confirm` "Close session"; `agent.close.step.pausing` "Pausing the agent…"; `agent.close.step.waiting_jobs` "Waiting for {{count}} running jobs to finish…"; `agent.close.step.copying` "Copying chats…"; `agent.close.step.archiving` "Fetching the chat archive…"; `agent.close.step.killing` "Deleting the loom session…"; `agent.close.copyNow` "Copy now"; `agent.close.copyNowConfirm` "Copy without waiting? Chats those jobs write later stay only in loom's own archive."; `agent.close.failed` "Closing failed: {{reason}}"; `agent.close.retry` "Retry close"; `agent.close.resumeInLoom` "You can resume or delete the paused session in Loom."; `agent.archives.title` "Archived chats"; `agent.archives.session` "{{title}} — archived {{date}}"; `agent.archives.subagent` "Subagent: {{type}}"; `agent.archives.downloadZip` "Download zip"; `agent.archives.empty` "No chats were archived."; `agent.badge.closing` "Closing"

- [ ] **Step 1: Write the failing util tests** in `agent_session.test.ts`
```ts
describe('isClosing', ...)        // requested & not ended → true; ended → false; null requested → false
describe('agentBadge closing', ...) // closing row with sync_error → 'closing'
describe('liveJobCount', ...)     // [held, queued, running, done, lost] → 3; null jobs → 0; null loom → 0
describe('groupArchiveChats', ...) // current conversation first; agents nested under their conversation; orphan agent grouped at end
```
- [ ] **Step 2: Run to verify failure** — `cd web && npx vitest run src/utils/agentSession.test.ts` → FAIL.
- [ ] **Step 3: Implement** the types, API calls, hooks, utils, components and locale keys.
- [ ] **Step 4: Verify**
Run: `loom job run -d "web checks" -- make test-web`
Expected: eslint, Vitest (including i18n completeness), `tsc -b` and the vite build all PASS.
- [ ] **Step 5: Commit**
```bash
git add web/src/api/agentSessions.ts web/src/api/loomTypes.ts web/src/hooks/useAgentSession.ts web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts web/src/components/agent/AgentTab.tsx web/src/components/agent/AgentConversation.tsx web/src/components/agent/CloseAgentModal.tsx web/src/components/agent/AgentClosing.tsx web/src/components/agent/AgentArchives.tsx web/src/i18n/*.json
git commit -m "[ADEVT-40] Agent tab: close a session and read its archived chats"
```

---

### Task 7: E2E and docs

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`, `docs/ARCHITECTURE.md`
- Create: `test/e2e/tests/workitems/agent-close.spec.ts`

**Interfaces:**
- Consumes: the whole feature.
- Produces: stub routes that follow loom's contract:
  - `POST /sessions/{id}/pause`: sets `status = 'Paused'`, `group = 'paused'`; 200 `{notices:null}`.
  - `GET /sessions/{id}/chats`: `{conversations:[{id: s.convId, entrypoint:'cli', current:true, started, updated, bytes}], agents:[{id:'agent-1', conversation:s.convId, type:'Explore', description:'Look around', teammate:false, state:'done', started, missing:false, bytes:42}]}`. `s.convId` is a lowercase UUID made at create (`crypto.randomUUID()`).
  - `GET /sessions/{id}/turns?of=…`: `of` not a lowercase UUID → 400; unknown → 409. Main conversation: the session's turns, in two pages (`earlier` set on the first, then `before` returns the older half with `earlier:null`). With `agent=agent-1`: one turn whose item text is `"Subagent looked around."`.
  - `GET /sessions/{id}/chats/archive`: a small fixed zip body (any bytes; `application/zip`).
  - The existing `/kill` deletes the session. `/__stub/sessions` adds `paused` and `killed` flags (record killed ids in a set).
  - The header comment lists the new routes.

- [ ] **Step 1: Write the spec** `agent-close.spec.ts`. Reuse `setUp` and helpers the way `agent-session.spec.ts` does (copy its setup or extract it into a shared helper module beside it). In one test: start an agent, open the Agent tab, click *Close session*, confirm. Expect the *Closing* badge or the archived view within 15 s. Then `expect(page.getByText('Archived chats')).toBeVisible({ timeout: 90000 })` (the worker ticks every 30 s and runs a whole close in one tick against the stub). Expect the main conversation's first turn text (`'I read the item and have a question before I start.'`) to be visible. Choose the subagent entry and expect `'Subagent looked around.'`. Expect a *Download zip* button. Expect the stub to report the session killed.
- [ ] **Step 2: Extend the stub** as above.
- [ ] **Step 3: Run the spec**
Run: `loom job run -d "e2e agent close" -- make test-e2e` (the full suite in Docker; follow `docs/claude/e2e-dev-server.md` instead to run only this spec against the dev server)
Expected: `agent-close.spec.ts` and the existing `agent-session.spec.ts` PASS.
- [ ] **Step 4: Docs.** In `docs/ARCHITECTURE.md`'s loom section, add a short paragraph: the close step machine on `loom.sync`, the `loom-archives/<row id>/` layout, `loom_session_chats`, and that the worker now opens object storage. Run `make lint-docs` and expect PASS. Note in the item's closing comment that `modules/weaver.nix` needs the worker's `STORAGE_*` checked by hand.
- [ ] **Step 5: Commit**
```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/tests/workitems/agent-close.spec.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-40] E2E: close a session and read its archive; document the close flow"
```
