# Agent session cost, Weaver half (ADEVT-563) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store the `usage` block loom adds to its `Session` object, and show each agent session's cost and plan share, plus each loom account's plan usage, wherever Weaver shows sessions.

**Architecture:** `loom.Client.Session` decodes `usage` into one model type (`model.LoomSessionUsage`), which serves as loom's wire shape, the `loom_sessions.usage` JSONB value and the API field. The worker's `loom.sync` and `loom.close` store it whenever they read a session. A new `GET /api/v1/agent-sessions/accounts` relays loom's per-account usage from `/launch-defaults` to callers who may start agents. The web formats both with pure helpers in `web/src/utils/agentCost.ts`.

**Tech Stack:** Go (chi, database/sql + lib/pq, zerolog), Postgres JSONB, React + TanStack Query + i18next, Vitest, Playwright with the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-10-agent-session-cost-design.md` (sections *The contract: `Session.usage`* and *Weaver half*). Read it before starting.

## Global Constraints

- The contract's field names are fixed: `account`, `usd`, `usd_thinking`, `unpriced`, `tokens{input,output,cache_read,cache_write,thinking}`, `by_model[{model,usd,usd_thinking,input,output,cache_read,cache_write,thinking}]`, `plan{five_hour,seven_day}`, `at`.
- The headline cost is `usd + usd_thinking`, always at API list prices, and the hover says so: "at API list prices, not a bill".
- No figures shows `—`, never `$0.00`. If every model is unpriced (headline 0 and `unpriced` not empty), show `unpriced`.
- Plan share: whole percent, `<1%` when above 0 and below 1, `0%` at 0. It may exceed 100.
- A read with no usage block never clears stored figures. An ended row's figures never change.
- The account shown is the block's `account`, never loom's `Session.account`.
- Only additive API changes.
- Commits are prefixed `[ADEVT-43]`, with no `Co-Authored-By` trailer (the commit-msg hook rejects it). Stage by path, never `git add -A`.
- Run Go and Node through `nix develop -c …` (mise is not installed on this machine), and anything that compiles or tests through `loom job run -d "<what>" -- …` in the **foreground**.
- Every new UI string goes in `web/src/i18n/en.json` and all eight other locale files, translated. A value that has to stay identical to English goes in `SAME_VALUE_ALLOWED` (`web/src/i18n/i18n.test.ts`).
- Times are UTC in the API and converted only in the web app.

## Review Focus

1. **A loom older than the contract** sends no `usage` key. Sync, close and every page must work as today, with `—` for cost. Pinned by `TestSession_NoUsage` (Task 1) and `TestAgentSync_NoUsageKeepsStored` (Task 3).
2. **A malformed usage block** (for example `"usd":"x"`) must not stop the session's status from syncing. Pinned by `TestSession_MalformedUsageKeepsState` (Task 1).
3. **A loom restart that answers `usage: null` mid-session** must keep the stored figures. Pinned by `TestAgentSync_NoUsageKeepsStored` (Task 3).
4. **A viewer- or customer-only user on the Agents pages** gets no account bar and no broken page. The endpoint answers 403, and the bar hides on any error without retrying. Pinned by `TestGlobalAgentAccounts_NoWriteRole403` (Task 5) and the bar's `retry: false` (Task 7).
5. **Odd numbers:** a plan share of 0.4 or 140, millions of tokens, a non-English locale. These must render as `<1%`, `140%`, `9.7M`, and locale-formatted dollars. Pinned by the `agentCost` Vitest cases (Task 6).

---

### Task 1: The usage type, and decoding it from loom's session

**Files:**
- Modify: `api/internal/model/loom_session.go` (new types, and a `Usage` field on `LoomSession`)
- Modify: `api/internal/loom/client.go` (the `SessionState.Usage` field and decoding it in `Session`)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces, in `model`:

```go
// LoomSessionUsage is what a loom session has used, as loom last reported it
// (its Session object's usage block). Dollars are at API list prices. It is
// also the loom_sessions.usage JSONB value and the API's usage field.
type LoomSessionUsage struct {
	Account     string           `json:"account"`
	USD         float64          `json:"usd"`
	USDThinking float64          `json:"usd_thinking"`
	Unpriced    []string         `json:"unpriced"`
	Tokens      LoomTokens       `json:"tokens"`
	ByModel     []LoomModelUsage `json:"by_model"`
	Plan        *LoomPlanShare   `json:"plan"`
	At          string           `json:"at"` // RFC 3339, as loom wrote it
}

type LoomTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Thinking   int64 `json:"thinking"` // estimated
}

type LoomModelUsage struct {
	Model       string   `json:"model"`
	USD         *float64 `json:"usd"`          // nil: unpriced
	USDThinking *float64 `json:"usd_thinking"` // nil: unpriced
	LoomTokens
}

// LoomPlanShare is loom's estimate of the plan-window points a session used.
type LoomPlanShare struct {
	FiveHour *float64 `json:"five_hour"`
	SevenDay *float64 `json:"seven_day"`
}
```

- `model.LoomSession` gains `Usage *LoomSessionUsage`: the figures as last stored, nil for none.
- `loom.SessionState` gains `Usage *model.LoomSessionUsage`: nil when the block is missing, null or unreadable. `loom` now imports `model`, as `api/internal/vcs/github` already does.

- [ ] **Step 1: Write the failing tests** in `client_test.go`:

```go
func TestSession_DecodesUsage(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","usage":{"account":"default","usd":10.4,"usd_thinking":1.4,
		"unpriced":["x-model"],"tokens":{"input":150000,"output":60000,"cache_read":9700000,"cache_write":450000,"thinking":40000},
		"by_model":[{"model":"claude-opus-5-5","usd":9.6,"usd_thinking":1.35,"input":120000,"output":48000,"cache_read":9100000,"cache_write":410000,"thinking":38000},
		{"model":"x-model","usd":null,"usd_thinking":null,"input":1,"output":2,"cache_read":3,"cache_write":4,"thinking":0}],
		"plan":{"five_hour":31.2,"seven_day":null},"at":"2026-12-10T14:02:00Z"}}`)
	_, st, err := c.Session(context.Background(), 7)
	// want: err nil; st.Status "Running"; st.Usage non-nil, deep-equal (reflect.DeepEqual) to the
	// model.LoomSessionUsage built from those exact values: two ByModel rows, the second with nil USD and
	// USDThinking; Plan.FiveHour 31.2; Plan.SevenDay nil; At "2026-12-10T14:02:00Z".
}

func TestSession_NoUsage(t *testing.T) {
	// For both `{"id":7,"status":"Running"}` and `{"id":7,"status":"Running","usage":null}`:
	// err nil, st.Status "Running", st.Usage nil.
}

func TestSession_MalformedUsageKeepsState(t *testing.T) {
	// For `"usage":{"usd":"x"}` and `"usage":"x"`: err nil, st.Status "Running", st.Usage nil.
}

func TestSession_UsageNullSlicesAreEmpty(t *testing.T) {
	// `"usage":{"account":"default","usd":1,"usd_thinking":0,"unpriced":null,"tokens":{},"by_model":null,"plan":null,"at":"t"}`:
	// st.Usage.Unpriced and st.Usage.ByModel are non-nil and empty; st.Usage.Plan is nil.
}
```

`TestSession` keeps comparing `st != want`. That still compiles, because `SessionState` stays comparable (a pointer field), and it still passes with `Usage` nil.

- [ ] **Step 2: Run them and watch them fail**

Run: `loom job run -d "loom client usage tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run "TestSession" -v'`
Expected: FAIL (`st.Usage undefined` or compile errors).

- [ ] **Step 3: Implement it.** Add the model types and field. In `Client.Session`, add `Usage json.RawMessage `json:"usage"`` to the anonymous struct, so a malformed block cannot fail the whole decode. Then call the new `func decodeUsage(raw json.RawMessage) (*model.LoomSessionUsage, error)`:
  - an empty block or `null` returns nil, nil;
  - otherwise it unmarshals into the model type and turns nil `Unpriced` and `ByModel` into empty slices;
  - on error, `Session` logs `log.Ctx(ctx).Warn().Err(err).Int64("loom_session", id).Msg("loom sent an unreadable usage block; ignoring it")` and leaves `Usage` nil.

- [ ] **Step 4: Run the package's tests and watch them pass**

Run: `loom job run -d "loom client tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -race -v'`
Expected: PASS, including the existing `TestSession` and `TestSession_CountsLiveJobs`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/loom_session.go api/internal/loom/client.go api/internal/loom/client_test.go
git commit -m "[ADEVT-43] API: decode loom's session usage block (cost, tokens, plan share)"
```

---

### Task 2: Store the usage on `loom_sessions`

**Files:**
- Create: `api/internal/database/migrations/000088_loom_session_usage.up.sql`, `000088_loom_session_usage.down.sql`
- Modify: `api/internal/repository/loom_session.go` (`loomSessionColumns`, `scanLoomSession`, new `SetUsage`)
- Test: `api/internal/repository/loom_session_test.go`

**Interfaces:**
- Consumes: `model.LoomSessionUsage` and `model.LoomSession.Usage` (Task 1).
- Produces: `func (r *LoomSessionRepository) SetUsage(ctx context.Context, id uuid.UUID, u *model.LoomSessionUsage) error`. It writes `u` as JSON to an active row only. Every query that selects `loomSessionColumns` now fills `LoomSession.Usage`.

- [ ] **Step 1: Write the migration.** Up:

```sql
-- What the session has used, as loom last reported it (its Session object's
-- usage block, in model.LoomSessionUsage's shape): cost at API list prices,
-- tokens and the estimated plan share. Null until loom first reports one; kept
-- when a later read has none, and frozen once the row ends (the final cost).
ALTER TABLE loom_sessions ADD COLUMN usage JSONB;
```

Down: `ALTER TABLE loom_sessions DROP COLUMN usage;`

- [ ] **Step 2: Write the failing tests** in `loom_session_test.go`:

```go
func TestLoomSessionColumns_IncludeUsage(t *testing.T) {
	// loomSessionColumns contains ", usage, created_at" (usage sits after archived_at).
}

// SetUsage runs only against Postgres; this pins that it writes JSONB to an
// active row and never touches an ended one.
func TestSetUsageQuery_Shape(t *testing.T) {
	// setUsageQuery contains "SET usage = $2::jsonb", "WHERE id = $1 AND ended_at IS NULL", "updated_at = now()".
}
```

- [ ] **Step 3: Run them and watch them fail**

Run: `loom job run -d "repo usage tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "Usage" -v'`
Expected: FAIL (`setUsageQuery` undefined).

- [ ] **Step 4: Implement it.**
  - Append `usage` to `loomSessionColumns` between `archived_at` and `created_at`.
  - In `scanLoomSession`, scan it into a `[]byte` (nil for NULL) in the same position. When it is non-nil, unmarshal it into `r.Usage`, wrapping any error as `fmt.Errorf("decoding loom session usage: %w", err)`.
  - Add `const setUsageQuery` with the text the test pins.
  - `SetUsage` marshals `u` and passes `string(b)` as `$2`. Run it through the repository's existing statement helper (the one `SetAPIKey` uses), with the error context "storing loom session usage".
  - `qualifiedLoomSessionColumns` splits the constant, so the active-session queries pick up the column with no further change.

- [ ] **Step 5: Check the SQL against Postgres** (`docs/claude/checking-sql-against-postgres.md`). Write `/tmp/usage.sql`:

```sql
PREPARE set_usage AS UPDATE loom_sessions SET usage = $2::jsonb, updated_at = now() WHERE id = $1 AND ended_at IS NULL;
PREPARE sel AS SELECT usage FROM loom_sessions WHERE id = $1;
```

Run: `loom job run -d "check usage SQL" -- scripts/pg-scratch.sh /tmp/usage.sql`
Expected: exit 0. That also proves migration 000088 applies.

- [ ] **Step 6: Run the package's tests and watch them pass**

Run: `loom job run -d "repository tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/database/migrations/000088_loom_session_usage.up.sql api/internal/database/migrations/000088_loom_session_usage.down.sql api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go
git commit -m "[ADEVT-43] DB: loom_sessions.usage holds the session's last reported cost"
```

---

### Task 3: Sync and close store the usage

**Files:**
- Modify: `api/internal/service/agent_session.go` (the `AgentSessionRepository` interface; `applyState`; new `storeUsage`)
- Modify: `api/internal/service/agent_session_close.go` (`AdvanceCloses` stores the usage it read)
- Modify: `api/internal/service/agent_session_test.go` (`asFakeSessions.SetUsage`), `api/internal/handler/agent_session_test.go` (`ashSessions.SetUsage`)
- Test: `api/internal/service/agent_session_test.go`, `api/internal/service/agent_session_close_test.go`
- Modify: `docs/ARCHITECTURE.md` (the `loom.sync` bullet)

**Interfaces:**
- Consumes: `loom.SessionState.Usage` (Task 1) and `SetUsage` (Task 2).
- Produces:
  - `AgentSessionRepository` gains `SetUsage(ctx context.Context, id uuid.UUID, u *model.LoomSessionUsage) error`.
  - `func (s *AgentSessionService) storeUsage(ctx context.Context, row *model.LoomSession, u *model.LoomSessionUsage)`: a nil `u` is a no-op. Otherwise it calls `SetUsage`; on error it logs (`log.Ctx(ctx).Error()…Msg("storing loom session usage")`) and leaves `row.Usage` alone, and on success it sets `row.Usage = u`.

- [ ] **Step 1: Add the fakes.**
  - `asFakeSessions` gains `setUsageErr error` and `usageCalls int`. Its `SetUsage` counts the call, returns `setUsageErr` when set, ignores a row whose `EndedAt` is set (as the query does), and otherwise sets `rows[id].Usage = u`.
  - `ashSessions` gets the same `SetUsage`, without the error field.

- [ ] **Step 2: Write the failing tests.** They share a `testUsage(usd float64) *model.LoomSessionUsage` helper, which returns `{Account: "default", USD: usd, USDThinking: 0.25, Unpriced: []string{}, ByModel: []model.LoomModelUsage{}, At: "2026-11-30T12:00:00Z"}`.
  - `TestAgentSync_StoresUsage` (in `agent_session_test.go`): start a session (`e.start(t)`), and set `e.loom.states[closeLoomID] = loom.SessionState{Status: "Running", Usage: testUsage(1)}`. After `e.sync(t)`, the row's `Usage` deep-equals `testUsage(1)`.
  - `TestAgentSync_NoUsageKeepsStored`: the row already has `Usage = testUsage(1)`, and loom's state has `Usage: nil`. After sync, `Usage` is still `testUsage(1)` and `e.sessions.usageCalls == 0`.
  - `TestAgentSync_UsageStoreErrorKeepsState`: `setUsageErr` is set, and the state has `Status: "Prompting"` and a usage block. After sync, the row's `Status` is `"Prompting"` and its `Usage` is nil. Sync returns no error.
  - `TestAgentClose_StoresUsageOnKillingRun` (in `agent_session_close_test.go`): `row := e.closingRow(t, model.LoomCloseStepKilling)`, then `e.loom.states[closeLoomID] = loom.SessionState{Status: "Paused", Usage: testUsage(2)}`. After `e.advance(t)`, `strVal(row.CloseStep) == "closed"`, `row.EndedAt != nil`, and `row.Usage` deep-equals `testUsage(2)`. The fake ignores ended rows, so this fails if the store comes after the kill ends the row.
  - `TestAgentSync_GoneKeepsLastUsage`: the row has `Usage = testUsage(1)`, and `e.loom.sessionErr[closeLoomID] = loom.ErrNotFound`. After sync, the row is ended and `Usage` is still `testUsage(1)`.

- [ ] **Step 3: Run them and watch them fail**

Run: `loom job run -d "service usage tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "Usage" -v'`
Expected: FAIL.

- [ ] **Step 4: Implement it.**
  - Add `SetUsage` to the interface, and `storeUsage` beside `applyState`.
  - `applyState` calls `s.storeUsage(ctx, row, st.Usage)` after `UpdateState` succeeds. It still returns early when `UpdateState` fails.
  - In `AdvanceCloses`, the `case err == nil:` branch calls `s.storeUsage(ctx, row, st.Usage)` before `s.advanceClose(...)`.
  - `endGone`, `End` and `EndClose` stay unchanged: none of them touches `usage`.

- [ ] **Step 5: Update `docs/ARCHITECTURE.md`.** The `loom.sync` bullet ("stores each active session's status, group and verdict, …") also names the usage block (`loom_sessions.usage`): cost at API list prices, tokens and the plan share. Add that `loom.close` stores it on each read, so a session closed through Weaver keeps the figure from the read that preceded its kill.

- [ ] **Step 6: Run the service and handler packages and watch them pass**

Run: `loom job run -d "service + handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -race'`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_close.go api/internal/service/agent_session_test.go api/internal/service/agent_session_close_test.go api/internal/handler/agent_session_test.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-43] API: loom.sync and loom.close store each session's usage; an ended row keeps its final cost"
```

---

### Task 4: Sessions carry `usage` in every response

**Files:**
- Modify: `api/internal/handler/agent_session.go` (`agentSessionResponse`, `toAgentSessionResponse`)
- Test: `api/internal/handler/agent_session_test.go`, `api/internal/handler/global_test.go`

**Interfaces:**
- Consumes: `model.LoomSession.Usage` (Task 1).
- Produces: `agentSessionResponse` gains `Usage *model.LoomSessionUsage `json:"usage"``, always present and `null` when there are no figures. Every listing that embeds it carries it: the item view, project list and active list, the global list, the Feed and dock rows, and the archives.

- [ ] **Step 1: Write the failing tests.**
  - `TestAgentSessionHandler_ListActive_Usage`: start as a member, as `TestAgentSessionHandler_ListActive` does, then set the started row's `Usage` in `e.sessions.rows` to a block with `Account "default"`, `USD 10.4`, `USDThinking 1.4` and `Plan.FiveHour 31.2`. The active list's row has `usage.account == "default"`, `usage.usd == 10.4`, `usage.usd_thinking == 1.4` and `usage.plan.five_hour == 31.2`. Clear `Usage` and the row has the key `usage` present with value `nil`.
  - `TestAgentSessionHandler_ListArchives_Usage`: a `seedArchive` row with a `Usage` block returns it under `session.usage`.
  - `TestGlobalAgentSessions_Usage` (in `global_test.go`): an `addActiveSession` row with a `Usage` block has `usage.usd` in `/api/v1/agent-sessions`'s row.

- [ ] **Step 2: Run them and watch them fail**

Run: `loom job run -d "handler usage tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "Usage" -v'`
Expected: FAIL (`usage` missing from the response).

- [ ] **Step 3: Implement it.** Add the field, and set `Usage: s.Usage` in `toAgentSessionResponse`.

- [ ] **Step 4: Run the handler package and watch it pass**

Run: `loom job run -d "handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/internal/handler/global_test.go
git commit -m "[ADEVT-43] API: agent session responses carry usage (null when loom reported none)"
```

---

### Task 5: `GET /api/v1/agent-sessions/accounts`, each loom account's plan usage

**Files:**
- Modify: `api/internal/repository/project_source_repo.go` (new `LoomWorkspaceForProjects`), test `api/internal/repository/project_source_repo_test.go`
- Modify: `api/internal/service/agent_session.go` (the `AgentLoomWorkspaces` interface, the `Workspaces` dep, `AgentAccounts`, `AccountUsage`), test `api/internal/service/agent_session_test.go`
- Modify: `api/internal/handler/global.go` (`AgentAccounts`), test `api/internal/handler/global_test.go`
- Modify: `api/cmd/server/main.go` (the route next to `globalHandler.AgentSessions`; `Workspaces: projectSourceRepoRepo` in `agentDeps`)
- Modify: `docs/ARCHITECTURE.md` (a bullet beside the agent-session list routes)

**Interfaces:**
- Produces:

```go
// repository
// LoomWorkspaceForProjects returns a loom workspace of a non-deleted repository
// assigned to one of the non-deleted projects (in the project's namespace), the
// first by name; "" when none has one.
func (r *ProjectSourceRepoRepository) LoomWorkspaceForProjects(ctx context.Context, projectIDs []uuid.UUID) (string, error)

// service
type AgentLoomWorkspaces interface {
	LoomWorkspaceForProjects(ctx context.Context, projectIDs []uuid.UUID) (string, error)
}
// AgentSessionDeps gains `Workspaces AgentLoomWorkspaces` (the server sets it; the worker leaves it nil).

// AgentAccounts is every loom account's plan usage, for the Agents pages' account bar.
type AgentAccounts struct {
	Accounts         []loom.AccountUsage
	UsageStaleAfterS int
}

// AccountUsage returns loom's plan usage for every account, read from
// /launch-defaults with the workspace of a repository in a project of scope
// where the caller may start agents (a write role, agentWriteRoles, or a
// system admin). Refuses (ErrForbidden) a missing or system-key caller, and a
// caller with no such project that has a repository with a loom workspace.
// With loom off it returns no accounts and asks nothing.
func (s *AgentSessionService) AccountUsage(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope) (AgentAccounts, error)

// handler: GET /api/v1/agent-sessions/accounts?namespace=…&project=… → 200
// {"data":{"accounts":[loom.AccountUsage…],"usage_stale_after_s":N}}
func (h *GlobalHandler) AgentAccounts(w http.ResponseWriter, r *http.Request)
```

- [ ] **Step 1: Write the failing repository test** `TestLoomWorkspaceForProjectsQuery_Shape`. `loomWorkspaceForProjectsQuery` must contain:
  - `psr.project_id = ANY($1::uuid[])`
  - `sr.deleted_at IS NULL`
  - `p.deleted_at IS NULL`
  - `p.namespace_id = sr.namespace_id`
  - `sr.loom_workspace <> ''`
  - `LIMIT 1`

- [ ] **Step 2: Write the failing service tests.** `newASEnv` gains `e.workspaces = &asFakeWorkspaces{ws: "weaver"}`, which records the `ids` it was asked, and `deps` passes `Workspaces: e.workspaces`. A `scopeOf(role string) *model.ProjectScope` helper returns one `ScopedProject{ProjectID: e.project.ID, ProjectKey: "PROJ", Role: role}`. Set `e.loom.launch = loom.LaunchDefaults{Usage: []loom.AccountUsage{{Account: "default", Plan: "max", FiveHour: &loom.UsageWindow{Pct: 42}}}, UsageStaleAfterS: 240}`.
  - `TestAgentAccountUsage_ReturnsLoomUsage`: a `member` gets `Accounts` equal to `e.loom.launch.Usage` and `UsageStaleAfterS == 240`; `e.loom.launchFor == []string{"weaver"}`; and `e.workspaces.ids == []uuid.UUID{e.project.ID}`.
  - `TestAgentAccountUsage_ReadRolesForbidden`: for `viewer` and `customer`, `errors.Is(err, model.ErrForbidden)`, and neither `LaunchDefaults` nor the workspace lookup is called.
  - `TestAgentAccountUsage_AdminNonMemberPasses`: `GlobalRole: model.RoleAdmin` with `Role ""` returns the accounts.
  - `TestAgentAccountUsage_NoLoomRepoForbidden`: `e.workspaces.ws = ""` gives `ErrForbidden`, and `LaunchDefaults` is not called.
  - `TestAgentAccountUsage_SystemKeyForbidden` and a nil-info variant both give `ErrForbidden`.
  - `TestAgentAccountUsage_LoomOffEmpty`: a service built with `e.deps(nil)` returns non-nil empty `Accounts` and a nil error, and the lookup is not called.
  - `TestAgentAccountUsage_OldLoom`: with `e.loom.launchErr = loom.ErrNotFound`, `errors.Is(err, model.ErrUnavailable)` holds and the error key is `loom_launch_defaults_unsupported`.

- [ ] **Step 3: Write the failing handler tests** in `global_test.go`. Register `r.Get("/api/v1/agent-sessions/accounts", h.AgentAccounts)` in the env's router. Rebuild `e.handler.agents` with `Loom: &ashLoom{launch: …}` and `Workspaces` set to a fake returning `"weaver"` that records its ids.
  - `TestGlobalAgentAccounts_ReturnsUsage`: 200, with `data.accounts[0].account == "default"` and `data.usage_stale_after_s == 240`.
  - `TestGlobalAgentAccounts_ProjectNarrows`: `?project=TF` reaches the lookup with only `e.tf.ProjectID`.
  - `TestGlobalAgentAccounts_NoWriteRole403`: with every scope row's `Role` set to `viewer`, the status is 403.
  - `TestGlobalAgentAccounts_Unauthenticated401`.

- [ ] **Step 4: Run them and watch them fail**

Run: `loom job run -d "account usage tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -run "LoomWorkspaceForProjects|AgentAccountUsage|GlobalAgentAccounts" -v'`
Expected: FAIL (undefined).

- [ ] **Step 5: Implement it.**
  - **Repository:** pass `pq.Array(projectIDs)`; `sql.ErrNoRows` returns `""` and nil; wrap any other error as `"finding a loom workspace for projects: %w"`.
  - **Service:** follow the doc comment above. A project qualifies when `info.GlobalRole == model.RoleAdmin || hasRole(p.Role, agentWriteRoles)`. Map `loom.ErrNotFound` to `errLoomLaunchDefaultsUnsupported()` and any other loom error to `loomError(err)`, as `LaunchOptions` does. Normalise nil `Accounts` to empty.
  - **Handler:** mirror `AgentSessions`: 401 without info, then `ResolveScope(…, parseScopeQuery(q))`, then `h.agents.AccountUsage`. Errors go through `handleAgentSessionError(w, r, err, "failed to read loom account usage")`. Respond with `writeData(w, http.StatusOK, agentAccountsResponse{…})`, where `agentAccountsResponse` has `Accounts []loom.AccountUsage `json:"accounts"`` and `UsageStaleAfterS int `json:"usage_stale_after_s"``.
  - **Route:** `r.Get("/"+handler.PathAgentSessions+"/accounts", globalHandler.AgentAccounts)` beside the existing global agent-sessions route. It is an `r.Get`, like its neighbour, so `reservedSlugs` needs no entry.

- [ ] **Step 6: Check the query against Postgres.** In `/tmp/ws.sql`, `PREPARE q AS <loomWorkspaceForProjectsQuery as written>;`.

Run: `loom job run -d "check workspace SQL" -- scripts/pg-scratch.sh /tmp/ws.sql`
Expected: exit 0.

- [ ] **Step 7: Update `docs/ARCHITECTURE.md`.** Add a bullet after the `…/agent-sessions/active` one: `GET /agent-sessions/accounts` (`AgentSessionService.AccountUsage`) relays loom's per-account plan usage from `/launch-defaults`, for the Agents pages' account bar. It is shown only to callers with a write role in a scoped project that has a repository with a loom workspace.

- [ ] **Step 8: Run the API suite and watch it pass**

Run: `loom job run -d "api tests" -- nix develop -c make test-api`
Expected: PASS, with each changed package at or above its current coverage.

- [ ] **Step 9: Commit**

```bash
git add api/internal/repository/project_source_repo.go api/internal/repository/project_source_repo_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/global.go api/internal/handler/global_test.go api/cmd/server/main.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-43] API: GET /agent-sessions/accounts relays each loom account's plan usage to agent starters"
```

---

### Task 6: Web types, cost formatting and strings

**Files:**
- Modify: `web/src/api/agentSessions.ts` (types; `AgentSession.usage`)
- Modify: `web/src/api/global.ts` (`getAgentAccounts`)
- Create: `web/src/utils/agentCost.ts`, test `web/src/utils/agentCost.test.ts`
- Modify: `web/src/i18n/en.json` and `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh` `.json`; `web/src/i18n/i18n.test.ts` only if a value must stay identical to English

**Interfaces:**
- Consumes: the API shape from Tasks 4 and 5.
- Produces:

```ts
// agentSessions.ts
/** Tokens by kind, as loom counts them; `thinking` is estimated. */
export interface AgentTokenCounts { input: number; output: number; cache_read: number; cache_write: number; thinking: number }
export interface AgentModelUsage extends AgentTokenCounts { model: string; usd: number | null; usd_thinking: number | null }
/** What a session has used, as loom last reported it. Dollars are at API list prices. */
export interface AgentSessionUsage {
  account: string
  usd: number
  usd_thinking: number
  unpriced: string[]
  tokens: AgentTokenCounts
  by_model: AgentModelUsage[]
  plan: { five_hour: number | null; seven_day: number | null } | null
  at: string
}
// AgentSession gains:  usage: AgentSessionUsage | null
export interface AgentAccounts { accounts: AgentAccountUsage[]; usage_stale_after_s: number }

// global.ts
export async function getAgentAccounts(scope: GlobalScope): Promise<AgentAccounts> // GET /agent-sessions/accounts with scopeParams(scope)

// agentCost.ts (imports types only, so Vitest can load it)
type Translate = (key: string, opts?: Record<string, unknown>) => string
export function planShare(points: number): string            // '0%' at 0, '<1%' for 0 < p < 1, else `${Math.round(p)}%`
export function agentCostText(usage: AgentSessionUsage | null, t: Translate, locale: string): string
export function agentCostDetails(usage: AgentSessionUsage, t: Translate, locale: string, formatTime: (iso: string) => string): string
```

The rules:
- **Dollars:** `new Intl.NumberFormat(locale, { style: 'currency', currency: 'USD' })`.
- **Tokens:** `new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 })`.
- **`agentCostText`:**
  - `null` gives `'—'`.
  - A headline (`usd + usd_thinking`) of 0 with `unpriced` not empty gives `t('agent.cost.unpriced')`.
  - Otherwise it is the headline dollars, then ` · ` and `t('agent.cost.plan5h', { share: planShare(plan.five_hour) })` when `plan?.five_hour != null`.
- **`agentCostDetails`:** `\n`-joined lines, in this order:
  - `headline` `{usd}`
  - `split` `{logged, thinking}`
  - `plan5h` `{share}`, when present
  - `plan7d` `{share}`, when present
  - `account` `{account}`
  - `tokens` `{input, output, cacheRead, cacheWrite, thinking}`
  - one per `by_model` row: `model` `{model, usd}` with that row's `usd + usd_thinking`, or `modelUnpriced` `{model}` when its `usd` is null
  - `at` `{when: formatTime(at)}`

  Each line's key is `agent.cost.detail.<name>`.

New `en.json` keys (flat, like their neighbours):

```
"agents.column.cost": "Cost",
"agents.accounts.label": "Plan usage",
"agent.cost.unpriced": "unpriced",
"agent.cost.plan5h": "~{{share}} 5h",
"agent.cost.detail.headline": "{{usd}} at API list prices, not a bill",
"agent.cost.detail.split": "Logged {{logged}} · estimated thinking {{thinking}}",
"agent.cost.detail.plan5h": "≈ {{share}} of a 5-hour window (estimated)",
"agent.cost.detail.plan7d": "≈ {{share}} of the week (estimated)",
"agent.cost.detail.account": "Account: {{account}}",
"agent.cost.detail.tokens": "Tokens: in {{input}} · out {{output}} · cache read {{cacheRead}} · cache written {{cacheWrite}} · thinking ~{{thinking}} (estimated)",
"agent.cost.detail.model": "{{model}}: {{usd}}",
"agent.cost.detail.modelUnpriced": "{{model}}: unpriced",
"agent.cost.detail.at": "As of {{when}}",
"agent.archives.finalCost": "Final cost: {{cost}}"
```

`agent.cost.detail.model` (`{{model}}: {{usd}}`) is the same in every language, so add it to `SAME_VALUE_ALLOWED`. Translate the rest, following how each locale already words `agent.accountWindow5h` ("5h" is "5 Std." in `de` and "5時間" in `ja`).

- [ ] **Step 1: Write the failing Vitest suite** `agentCost.test.ts`, with `t = (key, opts) => opts ? `${key}${JSON.stringify(opts)}` : key` (as `agentIndicatorTooltip`'s test does) and `fmt = (iso) => `<${iso}>``:
  - `planShare`: `0 → '0%'`, `0.4 → '<1%'`, `31.2 → '31%'`, `140 → '140%'`.
  - `agentCostText(null, t, 'en') → '—'`.
  - A usage of `usd 10.4`, `usd_thinking 1.4` and `plan {five_hour: 31.2, seven_day: 0.4}` gives `'$11.80 · agent.cost.plan5h{"share":"31%"}'`.
  - `plan: null` gives `'$11.80'`.
  - `usd 0`, `usd_thinking 0` and `unpriced ['x']` give `'agent.cost.unpriced'`.
  - `usd 0` and `unpriced []` give `'$0.00'`, because a priced session that has spent nothing yet is a real zero.
  - `agentCostText` with locale `'de'` gives a headline that `toContain('11,80')`.
  - `agentCostDetails(...).split('\n')` equals exactly these lines:
    - `agent.cost.detail.headline{"usd":"$11.80"}`
    - `agent.cost.detail.split{"logged":"$10.40","thinking":"$1.40"}`
    - `agent.cost.detail.plan5h{"share":"31%"}`
    - `agent.cost.detail.plan7d{"share":"<1%"}`
    - `agent.cost.detail.account{"account":"default"}`
    - `agent.cost.detail.tokens{"input":"150K","output":"60K","cacheRead":"9.7M","cacheWrite":"450K","thinking":"40K"}`
    - `agent.cost.detail.model{"model":"claude-opus-5-5","usd":"$10.95"}`
    - `agent.cost.detail.modelUnpriced{"model":"x-model"}`
    - `agent.cost.detail.at{"when":"<2026-12-10T14:02:00Z>"}`

    The fixture's opus row has `usd 9.6` and `usd_thinking 1.35`, and its tokens total input 150000, output 60000, cache_read 9700000, cache_write 450000 and thinking 40000.
  - With `seven_day: null`, the `plan7d` line is absent.

- [ ] **Step 2: Run it and watch it fail**

Run: `loom job run -d "agentCost vitest" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentCost.test.ts'`
Expected: FAIL (the module does not exist yet).

- [ ] **Step 3: Implement** the types, `getAgentAccounts`, `agentCost.ts` and the locale keys.

- [ ] **Step 4: Run the web checks and watch them pass**

Run: `loom job run -d "web lint, vitest, typecheck" -- nix develop -c sh -c 'cd web && npm run lint && npx vitest run && npm run typecheck'`
Expected: PASS, including `i18n completeness`.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/api/global.ts web/src/utils/agentCost.ts web/src/utils/agentCost.test.ts web/src/i18n/*.json web/src/i18n/i18n.test.ts
git commit -m "[ADEVT-43] Web: session usage types and the cost text and hover formatting"
```

---

### Task 7: Show the cost and the account bar

**Files:**
- Create: `web/src/components/agent/AgentCost.tsx`, `web/src/components/agent/AgentAccountBar.tsx`
- Modify: `web/src/hooks/useGlobal.ts` (`useAgentAccounts`)
- Modify: `web/src/pages/GlobalAgentsPage.tsx`, `web/src/pages/ProjectAgentsPage.tsx` (the Cost column and the bar)
- Modify: `web/src/components/agent/AgentSessionPane.tsx` (the cost beside the badge)
- Modify: `web/src/components/agent/AgentArchives.tsx` (the selected archive's final cost)

**Interfaces:**
- Consumes: `agentCostText`, `agentCostDetails`, `getAgentAccounts` and the types (Task 6); `agentAccountLabel` and `usageStale` (`web/src/utils/agentSession.ts`); and `Tooltip` (`web/src/components/ui/Tooltip.tsx`), the shared portal tooltip, which is not the native `title`.
- Produces:
  - `export function AgentCost({ usage, label }: { usage: AgentSessionUsage | null; label?: (text: string) => string }): ReactElement` renders `<span data-testid="agent-cost">` holding `label ? label(text) : text`, where `text = agentCostText(usage, t, i18n.language)`. When `usage` is set, it is wrapped in `<Tooltip content={agentCostDetails(usage, t, i18n.language, (iso) => new Date(iso).toLocaleString(i18n.language))} maxWidth={420}>`, and `maxWidth` turns on the tooltip's `whitespace-pre-line`. With no usage there is no tooltip.
  - `export function useAgentAccounts(scope: GlobalScope, enabled: boolean)` calls `useQuery`:
    - `queryKey: ['global', 'agent-accounts', scope]`
    - `queryFn: () => getAgentAccounts(scope)`
    - `enabled`
    - `refetchInterval: AGENT_POLL_IDLE_MS`
    - `retry: false`, so a 403 is not retried
  - `export function AgentAccountBar({ scope }: { scope: GlobalScope }): ReactElement | null`:
    - It reads `useLoomSettings().enabled` and `useAgentAccounts(scope, enabled)`.
    - It renders nothing while loading, on error, or with no accounts. It never swaps itself out on error (web rule: keep the observer mounted).
    - Otherwise it renders `<section aria-label={t('agents.accounts.label')}>` with one `<span>` per account, whose text is `agentAccountLabel({ name: u.account, isDefault: false, usage: u, stale: usageStale(u.at, data.usage_stale_after_s, now) }, t, now)`. Stale ones are dimmed (`opacity-60`).

- [ ] **Step 1: Build the components and the hook** as specified above.
- [ ] **Step 2: Agents pages.**
  - Both tables get a last column, `<th className={`${TH_CLASS} w-40`}>{t('agents.column.cost')}</th>`, with `<td className={TD_CLASS}><AgentCost usage={s.usage} /></td>`. Raise `GlobalAgentsPage`'s table from `min-w-[720px]` to `min-w-[880px]`, and check that the project page's table still fits its `max-w-5xl` column at 1280 px.
  - `<AgentAccountBar>` goes between the header and the table. `GlobalAgentsPage` passes its `scope`. `ProjectAgentsPage` passes `{ project: [`${activeNamespace?.slug ?? 'default'}/${projectKey}`] }`, with `activeNamespace` from `useNamespaceContext()`.
- [ ] **Step 3: The pane.** In `AgentSessionPane`, render `<AgentCost usage={session.usage} />` right after the effort span, in the badge row, only when `session.usage` is set.
- [ ] **Step 4: Archives.** In `AgentArchives`, beside the Download zip button, render `<span data-testid="agent-final-cost"><AgentCost usage={archive.session.usage} label={(cost) => t('agent.archives.finalCost', { cost })} /></span>` when `archive.session.usage` is set.
- [ ] **Step 5: Check the web build and look at it.**

Run: `loom job run -d "web checks" -- nix develop -c make test-web`
Expected: PASS.

Then load the global and project Agents pages and an item's agent pane against the dev stack with a running session. Hover a cost and confirm the tooltip's lines wrap and stay inside the viewport. Do this at 1280 px with the namespace sidebar open.
- [ ] **Step 6: Commit**

```bash
git add web/src/components/agent/AgentCost.tsx web/src/components/agent/AgentAccountBar.tsx web/src/hooks/useGlobal.ts web/src/pages/GlobalAgentsPage.tsx web/src/pages/ProjectAgentsPage.tsx web/src/components/agent/AgentSessionPane.tsx web/src/components/agent/AgentArchives.tsx
git commit -m "[ADEVT-43] Web: cost on the Agents pages, the agent pane and archives; each account's plan usage above the list"
```

---

### Task 8: E2E against the loom stub

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (a `usage` block in `view(s)`)
- Create: `test/e2e/tests/workitems/agent-cost.spec.ts`
- Modify: `test/e2e/tests/workitems/agent-close.spec.ts` (the archive's final cost)

**Interfaces:**
- Consumes: the UI from Task 7 (`data-testid="agent-cost"`, `data-testid="agent-final-cost"`, and the `Plan usage` region).
- Produces: the stub's usage, which grows with each reply:

```js
// usage is the session's usage block (loom's Session.usage). It grows with each reply, so a test can watch it change.
function usage(s) {
  const n = s.replies.length
  const tokens = { input: 1200 + 300 * n, output: 800 + 200 * n, cache_read: 50000, cache_write: 4000, thinking: 600 }
  return {
    account: 'default', usd: 1 + 0.5 * n, usd_thinking: 0.25, unpriced: [], tokens,
    by_model: [{ model: 'claude-opus-5-5', usd: 1 + 0.5 * n, usd_thinking: 0.25, ...tokens }],
    plan: { five_hour: 3 + n, seven_day: 0.4 }, at: now(),
  }
}
```

`view(s)` adds `usage: usage(s)`. So a session with no replies shows `$1.25 · ~3% 5h`, and one after a reply shows `$1.75 · ~4% 5h`.

- [ ] **Step 1: Add the stub's usage.**
- [ ] **Step 2: Write `agent-cost.spec.ts`,** set up like `agents-page.spec.ts`: a repository on `LOOM_WORKSPACE`, assigned to the project, with the bot a member and an item assigned to `testUser`. It runs one test, `shows a running session's cost and plan usage, its details on hover, and the update after a reply`:
  1. Start a session over the API. Poll the item's agent session until `session.usage` is not null (15 s).
  2. Open `/d/projects/<KEY>/agents`. The row's `getByTestId('agent-cost')` has text `$1.25 · ~3% 5h` (45 s, which covers the page's poll).
  3. The `getByRole('region', { name: 'Plan usage', exact: true })` region contains `default · 5h 42% · 7d 18%` and `work · 5h 91% · 7d 64% · stale` (the stub's `launchDefaults`).
  4. Hover the cost. `getByRole('tooltip')` contains `$1.25 at API list prices, not a bill`, `≈ <1% of the week (estimated)`, `Account: default` and `claude-opus-5-5: $1.25`.
  5. Reply over the API (`POST …/agent-session/send` `{text:'go on'}`). The row's cost becomes `$1.75 · ~4% 5h` (75 s: one sync plus one poll).
  6. `/agents` (global) shows the same row cost.
  7. Open the item with `?tab=agent`. The pane's `getByTestId('agent-cost')` has text `$1.75 · ~4% 5h`.
- [ ] **Step 3: Extend `agent-close.spec.ts`.** In `close a session, then read its archived chats and download the zip`, once the `Archived chats` region shows, read `replies.length` for the closed session from the stub's `GET /__stub/sessions` (as `inspect` lists it; killed sessions stay listed). Assert that `archives.getByTestId('agent-final-cost')` has text `Final cost: $${(1.25 + 0.5 * replies).toFixed(2)} · ~${3 + replies}% 5h`.
- [ ] **Step 4: Run the two specs in their own stack** (`docs/claude/e2e-one-spec-docker.md`), then the full suite:

Run: the guide's per-spec procedure for `tests/workitems/agent-cost.spec.ts` and `tests/workitems/agent-close.spec.ts`. Then `loom job run -d "full e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`.
Expected: both specs pass, then the whole suite passes.
- [ ] **Step 5: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/tests/workitems/agent-cost.spec.ts test/e2e/tests/workitems/agent-close.spec.ts
git commit -m "[ADEVT-43] E2E: a session's live cost, hover, update and final cost against the loom stub"
```

---

## Before merging (by hand, once ADEVT-564 ships the block in loom)

Point a dev stack at a real loom and start one session. Copy its `GET /api/v1/sessions/{id}` response's `usage` into a new `TestSession_DecodesRealLoomUsage` fixture (Task 1's file), and confirm the Agents page shows its cost. Until loom ships the block, sessions show `—`, which is the expected state.
