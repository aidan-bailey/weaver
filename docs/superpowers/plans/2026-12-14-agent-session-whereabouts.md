# Where an agent session's work went: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Record a loom session's branch, head, pull request, `ahead` count and Weaver's land and push results on its `loom_sessions` row, and show after a close where its work went.

**Architecture:** One repository write (`SetBranch`) stores what each loom read says about the branch. `applyState`, `AdvanceCloses` and a new read just before the close's kill all call it. Its SQL keeps any value a read lacks and records the head a push sent. `Land` and `Push` each store their result through their own write. The API adds six always-present keys to every session row. A pure web function turns them into one "where the work went" line for the item's agent pane and its archives.

**Tech Stack:** Go (chi, `database/sql`, lib/pq), Postgres migrations, React + TypeScript + i18next, Vitest, Playwright against the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-14-agent-session-whereabouts-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-688]` and has **no `Co-Authored-By` trailer** (root `CLAUDE.md`). The commit hook that rejects one isn't installed in loom worktrees, so nothing will stop you: leave it out yourself.
- Edit only under this worktree: `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-688-weaver-record-wher_18f11ee58c085fac`. Never touch the main checkout.
- Run Go, npm and make through `nix develop -c …`; mise is not installed on this machine.
- Run every build or test through loom's queue in the **foreground**: `loom job run -d "<what>" --mem <GB> -- <cmd>`. Use `--mem 3` for Go package tests, `--mem 4` for `make test-web`, and `--mem 4` with `GOFLAGS=-p=2` for `make test`. E2E runs with `--lock weaver-e2e --mem 4` and Playwright `--workers=2`.
- Every new `UPDATE` on `loom_sessions` keeps `WHERE id = $1 AND ended_at IS NULL`. An ended row never changes.
- A read that lacks a value never blanks a stored one: an empty `branch` or `head`, parity unknown, or `pr: null`.
- Times are stored and sent in UTC, from the service's injected clock (`s.now()`).
- The API change is additive. The six keys `branch`, `head`, `ahead`, `pr`, `landed` and `pushed` are always present, null when unset.
- `pushHeadSettle` is **4 s** (loom's 3 s tick plus a margin).
- Every UI string goes in `web/src/i18n/en.json` and all nine other locale files (`ar de es fr ja ko pt zh`, plus `en`), translated, with `_one`/`_other` plurals. Never use a native `title` tooltip; use the styled `group/<name>` pattern from `web/CLAUDE.md`.
- You may update other tests' assertions and fixtures when this change legitimately moves them (a new call in a sequence, new required fields in a fixture). Say so in your report.

## Review Focus

1. **Rows from before this change:** every new column is NULL. Each of the six response keys is null, and the web shows no line, no head and no PR. Task 4's `TestAgentSessionHandler_Get_BranchFields` pins this.
2. **A loom without ADEVT-912, or a session with no branch facts** (no `head` key, `parity_known` false, `pr` null). The decode gives a zero `LoomBranchRead` and stores nothing. Task 2's `TestSession_BranchUnknowns` pins this.
3. **A count without its head.** A read can know parity while its `head` is `""` (a failed head read). The stored `ahead` must then be unusable, so the item never says "on the base branch" for a head nobody counted. Task 1's `TestUsableAhead` and DB test pin this.
4. **A pull request with no URL** (loom omits `url` when empty). The API sends `url: null`, and the web shows "PR #12" as plain text, not a link. Tasks 2 and 4 pin this.
5. **A repeat land (`already: true`)** is still recorded as a land, and a loom refusal records nothing. Task 4's land tests pin both.

---

### Task 1: Storage: migration, model and repository writes

**Files:**
- Create: `api/internal/database/migrations/000101_loom_session_whereabouts.up.sql`, `…/000101_loom_session_whereabouts.down.sql` (renumber both if `main` has taken 101 by merge time)
- Modify: `api/internal/model/loom_session.go`
- Modify: `api/internal/repository/loom_session.go` (`loomSessionColumns`, `scanLoomSession`, three new writes)
- Test: `api/internal/repository/loom_session_test.go` (shape), `api/internal/repository/loom_session_db_test.go` (new, `TestDB_*`)
- Test: `api/internal/model/loom_session_test.go` (create if absent)

**Interfaces:**
- Produces, in `api/internal/model/loom_session.go`:
  ```go
  // LoomBranchRead is what one read of loom's session said about its branch. "", a nil
  // Ahead (parity unknown) or a nil PR means "not reported" and never replaces a stored value.
  type LoomBranchRead struct {
      Branch string
      Head   string
      Ahead  *int
      PR     *LoomPullRequest
  }
  // LoomPullRequest is the branch's pull request as loom names it; URL is "" when loom sent none.
  type LoomPullRequest struct {
      Number int
      URL    string
  }
  // LoomSessionBranch is what a row records from loom's reads; nil is never reported.
  type LoomSessionBranch struct {
      Branch     *string
      HeadCommit *string
      Ahead      *int
      AheadHead  *string // the head Ahead was counted at
      PRNumber   *int
      PRURL      *string
      PushedHead *string // the head a read showed pushHeadSettle after the last push
  }
  // UsableAhead is Ahead when it was counted at the recorded head (AheadHead and
  // HeadCommit both set and equal), else nil.
  func (b LoomSessionBranch) UsableAhead() *int
  ```
  `LoomSession` embeds `LoomSessionBranch` and gains `LandedBase, LandedHead *string` and `LandedAt, PushedAt *time.Time`.
- Produces, on `*repository.LoomSessionRepository`:
  ```go
  func (r *LoomSessionRepository) SetBranch(ctx context.Context, id uuid.UUID, b model.LoomBranchRead, at time.Time) (*model.LoomSessionBranch, error) // nil, nil: row absent or ended
  func (r *LoomSessionRepository) SetLanded(ctx context.Context, id uuid.UUID, base, head string, at time.Time) error
  func (r *LoomSessionRepository) SetPushed(ctx context.Context, id uuid.UUID, at time.Time) error // pushed_at = at, pushed_head = NULL
  ```

- [ ] **Step 1: Write the migration.** The up migration adds the nullable columns `branch TEXT`, `head_commit TEXT`, `ahead INTEGER`, `ahead_head TEXT`, `pr_number INTEGER`, `pr_url TEXT`, `landed_base TEXT`, `landed_head TEXT`, `landed_at TIMESTAMPTZ`, `pushed_at TIMESTAMPTZ` and `pushed_head TEXT` to `loom_sessions`. Put a header comment in the style of `000095_loom_session_usage.up.sql` saying what fills them. The down migration drops them with `DROP COLUMN IF EXISTS`.

- [ ] **Step 2: Write the failing tests.**

  In `loom_session_test.go`, `TestLoomSessionColumns_IncludeBranch` checks that `loomSessionColumns` contains each of the 11 column names. Also add three tests named `TestSetBranchQuery_GuardsEnded`, `TestSetLandedQuery_GuardsEnded` and `TestSetPushedQuery_GuardsEnded`, as `TestSetUsageQuery_Shape` does. Each checks that its query contains `ended_at IS NULL`.

  In `api/internal/model/loom_session_test.go`:
  ```go
  func TestUsableAhead(t *testing.T) {
      two, h1, h2 := 2, "h1", "h2"
      cases := []struct{ b model.LoomSessionBranch; want *int }{
          {model.LoomSessionBranch{Ahead: &two, AheadHead: &h1, HeadCommit: &h1}, &two},
          {model.LoomSessionBranch{Ahead: &two, AheadHead: &h1, HeadCommit: &h2}, nil}, // the head moved after the count
          {model.LoomSessionBranch{Ahead: &two, HeadCommit: &h1}, nil},                 // counted at an unknown head
          {model.LoomSessionBranch{AheadHead: &h1, HeadCommit: &h1}, nil},              // never counted
      }
      // for each: compare *got and *want, or both nil
  }
  ```

  Create `loom_session_db_test.go`, with the header comment and seeding pattern of `loom_session_document_db_test.go`: `dbtest.Migrated(t)`, `seedLabelWorld(t, db)`, and an `INSERT INTO loom_sessions … RETURNING id`. Add these tests:
  - `TestDB_LoomSessionSetBranch_KeepsWhatAReadLacks`, with `at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)`:
    1. `SetBranch({Branch:"agent/1", Head:"h1", Ahead:&2, PR:&{12,"https://gh/pr/12"}})` returns `Branch "agent/1"`, `HeadCommit "h1"`, `Ahead 2`, `AheadHead "h1"`, `PRNumber 12`, `PRURL "https://gh/pr/12"`.
    2. `SetBranch(LoomBranchRead{})` returns every one of those unchanged.
    3. `SetBranch({Head:"h2"})` returns `HeadCommit "h2"`, `Ahead 2`, `AheadHead "h1"`, and `UsableAhead()` is nil.
    4. `SetBranch({Head:"h2", Ahead:&0})` returns `Ahead 0`, `AheadHead "h2"`, and `UsableAhead()` is 0.
    5. `SetBranch({Ahead:&5})` returns `Ahead 5`, `AheadHead` nil, and `UsableAhead()` is nil.
    6. `SetBranch({PR:&{13,""}})` returns `PRNumber 13` and `PRURL` nil.
  - `TestDB_LoomSessionSetBranch_PushedHead`, with `T := at`:
    1. `SetPushed(T)`.
    2. `SetBranch({Head:"hA"}, T+3s)` leaves `PushedHead` nil.
    3. `SetBranch({Head:""}, T+4s)` leaves it nil.
    4. `SetBranch({Head:"hB"}, T+4s)` sets it to `"hB"`.
    5. `SetBranch({Head:"hC"}, T+10s)` keeps `"hB"`.
    6. `SetPushed(T+20s)`. Reading the row back (`GetForItem`) shows `PushedAt` equal to T+20s and `PushedHead` nil.
    7. `SetBranch({Head:"hC"}, T+25s)` sets it to `"hC"`.
  - `TestDB_LoomSessionWhereabouts_EndedRowUnchanged`: seed the full read from the first test, then `UPDATE loom_sessions SET ended_at = now()`. Now `SetBranch` returns `nil, nil`, `SetLanded` and `SetPushed` return nil, and `GetForItem` still shows the seeded values with `LandedAt` and `PushedAt` nil.
  - `TestDB_LoomSessionSetLanded_ReplacesAndScans`: `SetLanded("main","h1",T)` then `SetLanded("main","h2",T+1m)`. `GetForItem` shows `LandedBase "main"`, `LandedHead "h2"` and `LandedAt` equal to T+1m in UTC.

- [ ] **Step 3: Run the tests and see them fail.** Run `loom job run -d "repo tests (fail)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/model/ -run "IncludeBranch|GuardsEnded|UsableAhead" -race'`. Expect a compile failure on the undefined fields and methods.

- [ ] **Step 4: Implement the model types and `UsableAhead`.** Then append the 11 columns to `loomSessionColumns` after `usage`, in the table's order, and scan them in `scanLoomSession`. Use `sql.NullString`, `sql.NullInt64` and `sql.NullTime`, with times `.UTC()`. `qualifiedLoomSessionColumns` derives from the list on its own.

- [ ] **Step 5: Implement the three writes.**

  Add `const pushHeadSettle = 4 * time.Second` beside them, with a comment saying why 4 s. `SetBranch` passes `at.Add(-pushHeadSettle)` as `$7`. It passes `nil` for a nil `Ahead` or `PR` so the `::integer` parameters are SQL NULL. It scans the `RETURNING` row into a `LoomSessionBranch`, and `sql.ErrNoRows` returns `nil, nil`. Wrap every error (`fmt.Errorf("storing loom session branch: %w", err)`). `SetLanded` and `SetPushed` use `r.exec`.

  The statement, with each `CASE` parameter cast (api/CLAUDE.md):
  ```sql
  UPDATE loom_sessions SET
      branch      = COALESCE(NULLIF($2::text, ''), branch),
      head_commit = COALESCE(NULLIF($3::text, ''), head_commit),
      ahead       = CASE WHEN $4::integer IS NULL THEN ahead ELSE $4::integer END,
      ahead_head  = CASE WHEN $4::integer IS NULL THEN ahead_head ELSE NULLIF($3::text, '') END,
      pr_number   = CASE WHEN $5::integer IS NULL THEN pr_number ELSE $5::integer END,
      pr_url      = CASE WHEN $5::integer IS NULL THEN pr_url ELSE NULLIF($6::text, '') END,
      pushed_head = CASE WHEN pushed_at IS NOT NULL AND pushed_head IS NULL AND $3::text <> ''
                              AND pushed_at <= $7::timestamptz
                         THEN $3::text ELSE pushed_head END,
      updated_at  = now()
  WHERE id = $1 AND ended_at IS NULL
  RETURNING branch, head_commit, ahead, ahead_head, pr_number, pr_url, pushed_head
  ```

- [ ] **Step 6: Run the unit tests, then the DB tests.** Run the Step 3 command; expect PASS. Then run `loom job run -d "repo DB tests" --mem 3 -- nix develop -c make test-db`; expect PASS, including the four new `TestDB_LoomSession*` tests. If Docker can't start the container, report it rather than skip: `scripts/pg-scratch.sh` with `PREPARE` is the fallback for the three statements.

- [ ] **Step 7: Commit.**
  ```bash
  git add api/internal/database/migrations/000101_loom_session_whereabouts.up.sql api/internal/database/migrations/000101_loom_session_whereabouts.down.sql api/internal/model/loom_session.go api/internal/model/loom_session_test.go api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go api/internal/repository/loom_session_db_test.go
  git commit -m "[ADEVT-688] Store a session's branch, head, PR, ahead, land and push on its row"
  ```

---

### Task 2: Loom client: decode the branch facts

**Files:**
- Modify: `api/internal/loom/client.go` (`SessionState`, `Session`)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Consumes: `model.LoomBranchRead` and `model.LoomPullRequest` (Task 1).
- Produces: `loom.SessionState` gains `Branch model.LoomBranchRead`, filled by `(*Client).Session`.

- [ ] **Step 1: Write the failing tests.**
  ```go
  func TestSession_DecodesBranch(t *testing.T) {
      s, c := newStub(t)
      s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","branch":"agent/7","head":"`+sha40+`",
          "ahead":3,"behind":0,"parity_known":true,"pr":{"number":12,"state":"open","checks":"passing","url":"https://gh/pr/12"}}`)
      _, st, err := c.Session(context.Background(), 7)
      // want st.Branch == model.LoomBranchRead{Branch:"agent/7", Head:sha40, Ahead:&3, PR:&model.LoomPullRequest{12,"https://gh/pr/12"}} (reflect.DeepEqual)
  }
  func TestSession_BranchUnknowns(t *testing.T) {
      for _, body := range []string{
          `{"id":7,"status":"Paused","branch":"agent/7","head":"","ahead":0,"parity_known":false,"pr":null}`,
          `{"id":7,"status":"Running"}`,                                   // a loom without these keys
          `{"id":7,"status":"Running","pr":{"number":0,"state":"open"}}`, // no number is no PR
      } { /* want Ahead == nil, PR == nil, Head == ""; Branch "agent/7" for the first body, "" otherwise */ }
  }
  func TestSession_PRWithoutURL(t *testing.T) { /* pr {"number":12,"state":"draft","checks":"none"} → PR == &{12, ""} */ }
  ```
  Define `sha40` locally if the file has none.

- [ ] **Step 2: Run the tests and see them fail.** Run `loom job run -d "loom client tests (fail)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run "TestSession_" -race'`. Expect a compile failure: `st.Branch` is undefined.

- [ ] **Step 3: Implement.** The anonymous decode struct in `Session` gains `Branch string`, `Head string`, `Ahead int`, `ParityKnown bool` (`parity_known`) and `PR *struct{ Number int; URL string }` (`pr`). Map them into `SessionState.Branch`: set `Ahead` only when `ParityKnown`, and set `PR` only when it is non-nil with `Number > 0`. Update `SessionState`'s doc comment.

- [ ] **Step 4: Run the tests and see them pass.** Run the Step 2 command; expect PASS, the existing `TestSession*` tests included.

- [ ] **Step 5: Commit.**
  ```bash
  git add api/internal/loom/client.go api/internal/loom/client_test.go
  git commit -m "[ADEVT-688] Loom client: read a session's branch, head, ahead and pull request"
  ```

---

### Task 3: Service: every loom read stores the branch, and the close reads once more before the kill

**Files:**
- Modify: `api/internal/service/agent_session.go` (the `AgentSessionRepository` interface, `applyState`, new `storeBranch`)
- Modify: `api/internal/service/agent_session_close.go` (`AdvanceCloses`, `closeKilling`)
- Test: `api/internal/service/agent_session_test.go` (`asFakeSessions`, `asFakeLoom`, sync tests), `api/internal/service/agent_session_close_test.go`
- Modify (compile only): `api/internal/handler/agent_session_test.go` (`ashSessions.SetBranch`)

**Interfaces:**
- Consumes: `SetBranch` (Task 1), `SessionState.Branch` (Task 2).
- Produces:
  ```go
  // in AgentSessionRepository:
  SetBranch(ctx context.Context, id uuid.UUID, b model.LoomBranchRead, at time.Time) (*model.LoomSessionBranch, error)

  // storeBranch stores what a read said about the session's branch, at s.now().UTC(), and
  // mirrors what the row then records onto row (row.LoomSessionBranch = *got). A nil result
  // (an ended row) changes nothing; a failed store is logged and never fails the read.
  func (s *AgentSessionService) storeBranch(ctx context.Context, row *model.LoomSession, b model.LoomBranchRead)
  ```

- [ ] **Step 1: Extend the fakes.**
  - `asFakeSessions.SetBranch` applies the same keep rules as the SQL to the row's `LoomSessionBranch`: branch, head, the `ahead` and `ahead_head` pair, and the PR. It ignores `pushed_head`, which the DB test owns. An ended row returns `nil, nil`. It records `branchReads []model.LoomBranchRead` and `branchAts []time.Time`, and returns `setBranchErr` when that is set.
  - `asFakeLoom` gains `sessionErrs []error`: each `Session` call pops the first entry and returns it when non-nil, before its other answers.
  - `ashSessions.SetBranch` in the handler test file returns a copy of the row's stored `LoomSessionBranch` unchanged (nil, nil for an ended row). Handler tests seed rows directly.

- [ ] **Step 2: Write the failing tests.** Use `newASEnv`, `e.sync` and `e.advance`, `closingRow` and `closeLoomID`, as the usage tests do.
  - `TestAgentSync_StoresBranch`: set `e.loom.states[closeLoomID]` to `Status "Running"` and `Branch {Branch:"agent/1", Head:"h1", Ahead:&2, PR:&{12,"u"}}`, then sync. The row's `Branch` is `"agent/1"`, `HeadCommit` `"h1"`, `UsableAhead()` 2 and `PRNumber` 12. `e.sessions.branchAts[0]` equals the env clock in UTC.
  - `TestAgentSync_EmptyBranchReadKeepsStored`: a row with `HeadCommit "h1"` stays at `"h1"` after a sync whose read has `Branch{}`.
  - `TestAgentSync_BranchStoreErrorKeepsState`: with `setBranchErr` set, sync returns no error, the row's status is `"Prompting"` and `HeadCommit` stays nil.
  - `TestAgentClose_StoresBranchBeforeAdvancing`: `closingRow(t, LoomCloseStepPausing)` and a read with `Head:"h1", Ahead:&0`. After `e.advance(t)`, `HeadCommit` is `"h1"` and `UsableAhead()` is 0.
  - `TestAgentClose_ReadsBeforeKill`: `closingRow(t, LoomCloseStepKilling)` and `e.loom.sessions = []loom.SessionState{{Status:"Paused", Branch:{Head:"h1"}}, {Status:"Paused", Branch:{Head:"h2"}}}`. After `e.advance(t)`, the row is closed with `HeadCommit "h2"`, and in `e.loom.calls` the entry just before the last `"kill"` is `"session"`.
  - `TestAgentClose_KillsWhenThePreKillReadFails`: `closingRow(t, LoomCloseStepKilling)` and `e.loom.sessionErrs = []error{nil, loom.ErrUnreachable}`. After `e.advance(t)`, `e.loom.killed` has one entry and the close step is `"closed"`.

- [ ] **Step 3: Run the tests and see them fail.** Run `loom job run -d "service tests (fail)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "Branch|ReadsBeforeKill|PreKillRead" -race'`. Expect FAIL.

- [ ] **Step 4: Implement.**
  - Add `SetBranch` to the interface.
  - Write `storeBranch` and call it at the end of `applyState`, after `storeUsage`.
  - In `AdvanceCloses`, call `s.storeBranch(ctx, row, st.Branch)` right after `s.storeUsage`.
  - In `closeKilling`, after the `ArchivedAt == nil` guard and before `Kill`, read `s.loom.Session(ctx, *r.row.LoomSessionID)`. On success, call `storeUsage` and `storeBranch` with that read. On any error, including a 404, log `Warn` with the row ID ("closing an agent session: reading loom before the kill failed; killing with what is stored") and carry on to `Kill`.

- [ ] **Step 5: Run the whole service and handler packages.** Run `loom job run -d "service+handler tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -race'`. Expect PASS. If a test that pins loom's call sequence or counts session reads breaks only because of the new read before the kill, update its expectation and say so in your report.

- [ ] **Step 6: Commit.**
  ```bash
  git add api/internal/service/agent_session.go api/internal/service/agent_session_close.go api/internal/service/agent_session_test.go api/internal/service/agent_session_close_test.go api/internal/handler/agent_session_test.go
  git commit -m "[ADEVT-688] Store the branch on every loom read, and read once more before the close kills"
  ```

---

### Task 4: Land and Push record their results; the API answers the six keys; docs

**Files:**
- Modify: `api/internal/service/agent_session.go` (interface, `Land`, `Push`, new `recordLand` and `recordPush`)
- Modify: `api/internal/handler/agent_session.go` (`agentSessionResponse`, `toAgentSessionResponse`)
- Test: `api/internal/handler/agent_session_test.go`, and `api/internal/service/agent_session_test.go` (compile only)
- Modify: `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes: `SetLanded`, `SetPushed` and `UsableAhead` (Task 1).
- Produces:
  ```go
  // in AgentSessionRepository:
  SetLanded(ctx context.Context, id uuid.UUID, base, head string, at time.Time) error
  SetPushed(ctx context.Context, id uuid.UUID, at time.Time) error

  // recordLand stores where a land loom confirmed put the branch, from loom's {base, head}; an answer
  // without both stores nothing (logged). recordPush stores that a push ran now. A failed store is
  // logged and never fails the land or push.
  func (s *AgentSessionService) recordLand(ctx context.Context, row *model.LoomSession, raw json.RawMessage)
  func (s *AgentSessionService) recordPush(ctx context.Context, row *model.LoomSession)
  ```
  The JSON keys on every session row:
  ```go
  Branch *string             `json:"branch"`
  Head   *string             `json:"head"`
  Ahead  *int                `json:"ahead"`  // s.UsableAhead()
  PR     *agentSessionPR     `json:"pr"`     // {number int, url *string}; nil when PRNumber is nil
  Landed *agentSessionLanded `json:"landed"` // {base, head string, at time.Time}; nil unless all three are set
  Pushed *agentSessionPushed `json:"pushed"` // {at time.Time, head *string}; nil when PushedAt is nil
  ```

- [ ] **Step 1: Extend the fakes.** `ashSessions.SetLanded` and `SetPushed` write the row (`SetPushed` clears `PushedHead`) unless it has ended. Each returns `setLandedErr` or `setPushedErr` when set, in which case it writes nothing. `asFakeSessions` gets the same two methods.

- [ ] **Step 2: Write the failing handler tests.**
  - `TestAgentSessionHandler_Land_RecordsTheLand`:
    - Land with `e.loom.landRaw = ashLanded`. The row's `LandedBase` is `"main"`, `LandedHead` is `ashHead` and `LandedAt` is set.
    - `GET ashBase` answers `landed: {base:"main", head: ashHead, at: <RFC 3339 UTC>}`.
    - Clear the fields and land again with `{"base":"main","head":"`+ashHead+`","already":true,"notices":null}`: it is recorded again.
    - Clear them and land with `landErr = &loom.RejectedError{Status: 409, Message: "moved"}`: nothing is recorded.
    - With `landRaw = "{}"` the land answers 200 and records nothing.
  - `TestAgentSessionHandler_Land_StoreErrorStillLands`: with `setLandedErr` set, the land answers 200 with loom's body.
  - `TestAgentSessionHandler_Push_RecordsThePush`:
    - Set `PushedHead "old"`, then push. `PushedAt` is set, `PushedHead` is nil, and `GET ashBase` answers `pushed: {at: …, head: null}`.
    - Clear and push with `pushErr = &loom.RejectedError{Status: 409, Message: "no"}`, then with `pushErr = loom.ErrUnreachable`: nothing is recorded either time.
  - `TestAgentSessionHandler_Push_StoreErrorStillPushes`: with `setPushedErr` set, the push answers 200.
  - `TestAgentSessionHandler_Get_BranchFields`:
    1. A started row with nothing set: `GET ashBase` answers `"branch":null`, `"head":null`, `"ahead":null`, `"pr":null`, `"landed":null` and `"pushed":null`. Check the raw body, so each key is present.
    2. Seed `Branch "agent/1"`, `HeadCommit h`, `Ahead 2`, `AheadHead h`, `PRNumber 12`, `PRURL nil`, `PushedAt t`, `PushedHead h`. The answer is `branch "agent/1"`, `head h`, `ahead 2`, `pr {number:12, url:null}` and `pushed {at, head:h}`.
    3. Set `AheadHead "other"`: `ahead` becomes null.
  - `TestAgentSessionHandler_ListArchives_BranchFields`: on `seedArchive`'s row, seed `Branch` and `LandedBase`/`LandedHead`/`LandedAt`. `GET ashBase+"/archives"` answers `session.branch` and `session.landed`.

- [ ] **Step 3: Run the tests and see them fail.** Run `loom job run -d "handler tests (fail)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "RecordsThe|StoreErrorStill|BranchFields" -race'`. Expect FAIL.

- [ ] **Step 4: Implement.**
  - Add `SetLanded` and `SetPushed` to the interface.
  - `Land` calls `recordLand(ctx, row, raw)` on the success path, before returning `raw` unchanged. It decodes `{base, head string}`.
  - `Push` calls `recordPush(ctx, row)` on the success path. Both take times from `s.now().UTC()`.
  - Fix the doc comments on `Land` and `Push`.
  - Add the response types and fields. `toAgentSessionResponse` fills them, with times `.UTC()`.

- [ ] **Step 5: Update `docs/ARCHITECTURE.md`.**
  - The `loom.sync` paragraph (around "Every read of loom's session stores its usage block"): every read also stores the branch, head, `ahead` (with the head it was counted at) and the PR. A read that lacks one keeps the stored value. After a push, the first read at least 4 s later records the head it sent.
  - The land and push paragraphs: replace "Nothing is stored." with what each now stores, and that a failed store never fails the action.
  - The close paragraph: the `killing` step reads loom once more before the kill.

  Name only test names that exist, because `make lint-docs` checks them.

- [ ] **Step 6: Run the API suite and the docs lint.** Run `loom job run -d "api tests + lint-docs" --mem 4 -- nix develop -c sh -c 'cd api && GOFLAGS=-p=2 go test ./... -race && cd .. && make lint-docs'`. Expect PASS.

- [ ] **Step 7: Commit.**
  ```bash
  git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go docs/ARCHITECTURE.md
  git commit -m "[ADEVT-688] Land and Push record their results; session rows answer branch, head, ahead, pr, landed and pushed"
  ```

---

### Task 5: Web: the "where the work went" line, the header's branch, head and PR, and the archives

**Files:**
- Modify: `web/src/api/agentSessions.ts` (`AgentSession` and three new types)
- Create: `web/src/utils/agentWhereabouts.ts`, `web/src/utils/agentWhereabouts.test.ts`
- Create: `web/src/components/agent/AgentWhereabouts.tsx`
- Modify: `web/src/components/agent/AgentSessionPane.tsx`, `web/src/components/agent/AgentArchives.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Modify (fixtures only): `web/src/utils/{agentPanel,agentSession,workItemGraphAgents,agentMockup,needsYou}.test.ts`

**Interfaces:**
- Consumes: the API keys from Task 4.
- Produces:
  ```ts
  export interface AgentSessionPR { number: number; url: string | null }
  export interface AgentSessionLanded { base: string; head: string; at: string }
  export interface AgentSessionPushed { at: string; head: string | null }
  // AgentSession gains: branch: string | null; head: string | null; ahead: number | null;
  //   pr: AgentSessionPR | null; landed: AgentSessionLanded | null; pushed: AgentSessionPushed | null

  export type WhereaboutsKey = 'agent.where.onBase' | 'agent.where.landed' | 'agent.where.landedBehind' | 'agent.where.pushed'
    | 'agent.where.pushedThenEnded' | 'agent.where.pushedThenLive' | 'agent.where.pushedOn' | 'agent.where.lost'
  export interface WhereaboutsPart { key: WhereaboutsKey; params: Record<string, string | number> }
  /** The line's parts in order; [] for nothing to say. Heads are 7 characters (shortBase). */
  export function whereaboutsParts(
    s: Pick<AgentSession, 'ended_at' | 'head' | 'ahead' | 'landed' | 'pushed'>,
    formatDate: (iso: string) => string,
  ): WhereaboutsPart[]
  ```
  Components in `AgentWhereabouts.tsx`:
  - `AgentWhereabouts({ session, testId = 'agent-whereabouts' })`: a `<p data-testid={testId}>` with the parts translated and joined by a space, or null when there are none.
  - `AgentBranchHead({ branch, head })`: "Branch {{branch}}", existing key `agent.branch`, then "at {{head}}" as the short SHA, with the full SHA in a styled `group/head` tooltip. Either may be null; render nothing when both are.
  - `AgentPR({ pr })`: "PR #{{number}}" as an `<a target="_blank" rel="noopener noreferrer">` when `url` is set, else plain text.

- [ ] **Step 1: Add the types, and the six nulls to the five fixture factories.** Add `branch: null, head: null, ahead: null, pr: null, landed: null, pushed: null` to each.

- [ ] **Step 2: Write the failing Vitest suite** `agentWhereabouts.test.ts`. Use `const fmt = (iso: string) => `D(${iso})``, a row helper with every field null, `H = 'abcdef0123…'` (40 hex) and `P = '1111111…'`. The cases:
  - `ahead 0`, no land, ended → `[{key:'agent.where.onBase', params:{head:'abcdef0'}}]`; the same row live → `[]`.
  - `ahead 0` with `landed {base:'main', head:H}`, live or ended → `[{key:'agent.where.landed', params:{base:'main', head:'abcdef0'}}]`.
  - `ahead 2` with `landed {base:'main', head:P}` → `[{key:'agent.where.landedBehind', params:{base:'main', head:'1111111', count:2}}]`.
  - `ahead null` with a land → `agent.where.landed`, with the landed head.
  - `pushed {at, head:H}` with `head H` → `[{key:'agent.where.pushed', params:{head:'abcdef0'}}]`.
  - `pushed {at, head:P}` with `head H`: ended → `agent.where.pushedThenEnded` with `head:'1111111'`; live → `agent.where.pushedThenLive`.
  - `pushed {at:'2026-12-14T10:00:00Z', head:null}` → `[{key:'agent.where.pushedOn', params:{date:'D(2026-12-14T10:00:00Z)'}}]`.
  - `ahead 2` with a land and a push → the land part, then the push part.
  - `ahead 3`, no land or push: ended → `[{key:'agent.where.lost', params:{count:3}}]`; live → `[]`.
  - `ahead null`, nothing else, ended → `[]`.

- [ ] **Step 3: Run Vitest and see it fail.** Run `loom job run -d "vitest whereabouts (fail)" --mem 4 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentWhereabouts.test.ts'`. Expect FAIL: the module is missing.

- [ ] **Step 4: Implement `whereaboutsParts`** by the spec's "Showing it" rules. Import `shortBase` from `@/utils/agentChanges`, which is client-free. Keep the module free of `@/api/client`.

- [ ] **Step 5: Add the i18n keys** to `en.json` and translate them into the other nine locales, keeping `{{…}}` placeholders and `_one`/`_other`.
  ```json
  "agent.branchHead": "at {{head}}",
  "agent.pr": "PR #{{number}}",
  "agent.where.onBase": "Every commit is on the base branch (head {{head}}).",
  "agent.where.landed": "Landed on {{base}} at {{head}}.",
  "agent.where.landedBehind_one": "Landed on {{base}} at {{head}}; {{count}} later commit not on it.",
  "agent.where.landedBehind_other": "Landed on {{base}} at {{head}}; {{count}} later commits not on it.",
  "agent.where.pushed": "Pushed to origin at {{head}}.",
  "agent.where.pushedThenEnded": "Pushed to origin at {{head}}; later commits weren't pushed and went with the branch.",
  "agent.where.pushedThenLive": "Pushed to origin at {{head}}; later commits aren't pushed yet.",
  "agent.where.pushedOn": "Last pushed to origin on {{date}}.",
  "agent.where.lost_one": "Not landed or pushed when it closed: {{count}} commit went with the branch.",
  "agent.where.lost_other": "Not landed or pushed when it closed: {{count}} commits went with the branch."
  ```

- [ ] **Step 6: Build the components and wire them in.**
  - In `AgentSessionPane`'s header, replace the `loom?.branch` span with `<AgentBranchHead branch={session.branch ?? loom?.branch ?? null} head={session.head} />`, and add `{session.pr && <AgentPR pr={session.pr} />}` after it.
  - A live session shows `<AgentWhereabouts session={session} />` directly under the header row.
  - An ended session shows it under the `agent.ended` paragraph.
  - In `AgentArchives`, the row that holds the zip button and the final cost also shows when the archive's session has a branch, head or PR. It gains `AgentBranchHead` and `AgentPR` for `archive.session`, and `<AgentWhereabouts session={archive.session} testId="agent-archive-whereabouts" />` below it.
  - Format dates with `toLocaleDateString(i18n.language, { dateStyle: 'medium' })`.

- [ ] **Step 7: Run the web gate.** Run `loom job run -d "make test-web" --mem 4 -- nix develop -c make test-web`. Expect PASS: eslint, Vitest (the `i18n completeness` suite included) and `tsc -b && vite build`.

- [ ] **Step 8: Commit.**
  ```bash
  git add web/src/api/agentSessions.ts web/src/utils/agentWhereabouts.ts web/src/utils/agentWhereabouts.test.ts web/src/components/agent/AgentWhereabouts.tsx web/src/components/agent/AgentSessionPane.tsx web/src/components/agent/AgentArchives.tsx web/src/i18n/*.json web/src/utils/agentPanel.test.ts web/src/utils/agentSession.test.ts web/src/utils/workItemGraphAgents.test.ts web/src/utils/agentMockup.test.ts web/src/utils/needsYou.test.ts
  git commit -m "[ADEVT-688] Web: show where a session's work went, and its branch, head and PR after it closes"
  ```

---

### Task 6: Loom stub and E2E: the item still says where the work went after a close

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (a branch hook, `view()`, land and push)
- Modify: `test/e2e/lib/loom.ts` (`setStubBranch`)
- Create: `test/e2e/tests/workitems/agent-whereabouts.spec.ts`

**Interfaces:**
- Consumes: the web test IDs `agent-whereabouts` and `agent-archive-whereabouts` (Task 5), and `STUB_HEAD` and `STUB_PUSHED_HEAD` (`test/e2e/lib/loom.ts`).
- Produces:
  ```ts
  export interface StubBranch { head?: string; ahead?: number; parity_known?: boolean; pr?: { number: number; state: string; checks: string; url?: string } | null }
  export async function setStubBranch(request: APIRequestContext, id: number, branch: StubBranch): Promise<void> // PUT /__stub/sessions/{id}/branch
  ```

- [ ] **Step 1: Add the stub hook.**
  - `PUT /__stub/sessions/{id}/branch` (no auth) stores the body as `s.branchFacts`; `DELETE` clears it. Document both in the header comment beside the other hooks.
  - `view()` reports `head: s.branchFacts?.head ?? ''`, `ahead: s.branchFacts?.ahead ?? 0` and `pr: s.branchFacts?.pr ?? null`.
  - `parity_known` is `false` while `s.status === 'Paused'`, else `s.branchFacts?.parity_known ?? true`.
  - A 200 land sets `s.branchFacts.ahead = 0` when `s.branchFacts` exists.
  - A 200 push sets `s.branchFacts.head = STUB_PUSHED_HEAD` when `s.branchFacts?.head` is set.
  - Without the hook, a session answers as today, except `parity_known` while paused. Existing specs then show no new line.

- [ ] **Step 2: Add `setStubBranch`** to `test/e2e/lib/loom.ts`, following `setStubLand`.

- [ ] **Step 3: Write the spec.** Use the `agent-close.spec.ts` pattern: `setUpAgentItem`, start with `POST …/agent-session`, then `loomSessionId`. Close with `POST …/agent-session/close` (no body, 202). Leave the stub's question unanswered, which skips the wrap-up. Open the item page, click the "Agents panel" button, and wait up to 120 s for the "Archived chats" heading. Give each test `test.setTimeout(210000)`, and delete the repo in `finally`.
  - `a landed session says where it landed after the close`:
    - `setStubBranch(id, {head: STUB_HEAD, ahead: 2})`, then `POST …/agent-session/land` with `{}`, expecting 200.
    - Close, then wait for the archives.
    - `page.getByTestId('agent-whereabouts').filter({ visible: true })` and the archives region's `getByTestId('agent-archive-whereabouts')` both have the text `Landed on main at ${STUB_HEAD.slice(0, 7)}.`
    - `page.getByText(`Branch agent/${id}`, { exact: true }).filter({ visible: true }).first()` is visible. The stub names the branch `agent/<id>`, and loom no longer has the session, so the branch came from the row. Don't assert the short head by exact text: its tooltip child holds the full SHA.
  - `a pushed session says which commit went to origin`:
    - `setStubBranch(id, {head: STUB_HEAD, ahead: 2})`, then `POST …/agent-session/push`, expecting 200.
    - `expect.poll` (timeout 30 s) on `GET …/agent-session` until `data.session.pushed.head === STUB_PUSHED_HEAD`. Each GET is a live read, which sets the head once 4 s have passed.
    - Close, wait, and expect both lines to read `Pushed to origin at ${STUB_PUSHED_HEAD.slice(0, 7)}.`
  - `a session closed with commits nowhere says they went with the branch`:
    - `setStubBranch(id, {head: STUB_HEAD, ahead: 3})`, then close.
    - Expect both lines to read `Not landed or pushed when it closed: 3 commits went with the branch.`

- [ ] **Step 4: Run the spec in the Docker stack** as `docs/claude/e2e-one-spec-docker.md` describes. Use `loom job run -d "e2e whereabouts" --lock weaver-e2e --mem 4 -- …`, passing `--workers=2` to Playwright. Expect 3 passed. Also run `agents-workspace-land.spec.ts`, `agents-workspace-push.spec.ts` and `agent-close.spec.ts` in the same run, to show that the stub change left them green.

- [ ] **Step 5: Commit.**
  ```bash
  git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-whereabouts.spec.ts
  git commit -m "[ADEVT-688] E2E: an item still says where a session's work went after the close"
  ```

---

### Final gates

- [ ] `loom job run -d "make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'` passes.
- [ ] `loom job run -d "make test-db" --mem 3 -- nix develop -c make test-db` passes.
- [ ] `loom job run -d "make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` passes. Any flaky spec this branch doesn't touch is named in the report.
