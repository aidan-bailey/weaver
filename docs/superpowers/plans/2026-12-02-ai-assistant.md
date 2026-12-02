# AI Assistant Panel Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A docked, admin-only chat panel on every Weaver page, backed by Claude Code running headless in a new `assistant` container with only Weaver's MCP tools, acting as the signed-in user, with in-panel approval of every change.

**Architecture:** A Go runner (`api/cmd/assistant`) in its own container owns the `claude` processes (one per user), normalises Claude Code's `stream-json` into Weaver's own event set, and serves the approval MCP tool that `--permission-prompt-tool` calls. The API is the only door: it checks admin, mints the user's short-lived key, builds the page-context preamble, persists the transcript through a background consumer per live conversation, and fans events out to the browser over SSE. The React panel docks beside `<Outlet/>` in `AppShell`.

**Tech Stack:** Go 1.25 (chi, database/sql + lib/pq, `github.com/mark3labs/mcp-go` v0.44.0), Claude Code CLI on `node:22-bookworm-slim`, React + TanStack Query + react-markdown/remark-gfm, Vitest, Playwright, Docker Compose.

**Spec:** `docs/superpowers/specs/2026-12-02-ai-assistant-design.md`

## Global Constraints

- Admin-only: every assistant endpoint sits behind `middleware.RequireAdmin`; the ✦ button renders only when `user?.global_role === 'admin'` and `assistant_available` is true.
- Weaver never stores, receives or relays a Claude credential: no field, endpoint, table or env var on the API side for one. Claude's credentials exist only in the `assistant` container (`CLAUDE_CONFIG_DIR` volume or `CLAUDE_CODE_OAUTH_TOKEN`).
- `claude` flags, exactly: `-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --tools "" --strict-mcp-config --mcp-config <file> --allowedTools <read list> --disallowedTools mcp__weaver__login,mcp__weaver__logout,mcp__weaver__download_attachment,mcp__weaver__upload_attachment --permission-prompt-tool mcp__assistant__approve --append-system-prompt <prompt>` plus `--resume <id>` when resuming. (Task 1 may change only what the spike disproves.)
- Read-only allowlist (`mcp__weaver__` + each): `whoami get_work_item list_work_items list_comments list_projects get_project list_statuses list_events list_relations list_attachments list_time_entries list_project_repositories list_members search_users list_milestones get_milestone list_queues get_queue list_inbox inbox_count list_namespaces list_sub_items set_namespace`.
- Timeouts: process idle stop 15 min (not counted while an approval is pending); unanswered approval → deny after 10 min with message `no answer from the user`; per-chat Weaver key backstop expiry 24 h; SSE heartbeat every 15 s.
- "Approve all for this chat" lives in runner memory for the life of one `claude` process.
- Times in UTC everywhere server-side.
- Never add a `Co-Authored-By` trailer (`.githooks/commit-msg`). Stage and commit by path only.
- Go and Node through `nix develop -c …` (mise is absent on this machine); builds, tests, `tsc` and lints go through `loom job run -d "<what>" -- <cmd>`.
- Every new UI string in all nine locale files (`web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`); a value identical to English needs a `SAME_VALUE_ALLOWED` entry in `web/src/i18n/i18n.test.ts`.
- A Vitest-tested TS module must not import `@/api/client`.
- In `docker-compose.yml`, assistant variables use `${VAR:-}`, never `${VAR:?…}` (Compose interpolates profile-inactive services too).
- 80%+ coverage for each new Go package; test at the entry point the client hits (handler tests through chi, runner tests through its HTTP API with a fake `claude`).

## Review Focus

1. **Sweep vs. fresh key:** the worker sweep runs between the API minting a key and the runner reporting the process live → it must not revoke it. Expect: the sweep skips conversations whose `updated_at` is under 2 minutes old. (Test in Task 8.)
2. **Long streams through API and nginx timeouts:** a reply open longer than the server's 120 s `WriteTimeout` or nginx's `proxy_read_timeout 120s` → the stream must survive. Expect: each SSE handler (runner and API) clears its write deadline with `http.NewResponseController(w).SetWriteDeadline(time.Time{})` and writes a `: ping` comment every 15 s. (Tests in Tasks 4 and 9.)
3. **Two tabs / double send:** a second message while a turn is in flight → 409 `assistant_turn_in_flight`, and the panel shows the input disabled, not an error toast. (Tests in Tasks 4 and 9.)
4. **Stale approval card:** Approve clicked after the timeout, after a Deny in another tab, or after the process restarted → 409 `assistant_approval_gone`, and the card collapses to the outcome already recorded. (Tests in Tasks 3 and 9.)
5. **Runner restart mid-conversation:** the runner's epoch changes or the user drops out of its live list while the API consumes → the consumer ends, the key is revoked, an in-flight turn is closed with an `error` message `claude_crashed`, and the next message resumes from the stored Claude session ID. (Test in Task 8.)

---

## File Structure

**Runner and wire types (Go, `api/` module):**
- `api/internal/assistant/types.go`: wire types shared by runner and API client (events, requests, status).
- `api/internal/assistant/runner/args.go`: `claude` argv and MCP config file contents.
- `api/internal/assistant/runner/parse.go`: Claude `stream-json` line → `[]assistant.Event`; error classification.
- `api/internal/assistant/runner/summary.go`: one-line human summaries of tool calls.
- `api/internal/assistant/runner/manager.go`: per-user processes, event buffer, subscribers, idle stop, approvals.
- `api/internal/assistant/runner/approve.go`: the stdio approval MCP server and its socket client.
- `api/internal/assistant/runner/server.go`: the runner's HTTP API and the internal approval socket.
- `api/internal/assistant/runner/status.go`: `claude --version` and `claude auth status`.
- `api/internal/assistant/runner/testdata/`: spike-recorded fixtures and the fake `claude` script.
- `api/cmd/assistant/main.go`: `assistant serve` / `assistant mcp-approve`.
- `api/internal/assistant/client.go`: the API's client for the runner.

**API:**
- `api/internal/config/assistant.go`, `api/internal/database/migrations/000067_create_assistant.{up,down}.sql`, `api/internal/model/assistant.go`, `api/internal/repository/assistant.go`, `api/internal/service/assistant.go` (+ `assistant_hub.go`, `assistant_preamble.go`, `assistant_prompt.go`, `assistant_prompt.tmpl`), `api/internal/handler/assistant.go`; edits to `api/cmd/server/main.go`, `api/cmd/worker/main.go`, `api/internal/handler/system_setting.go`, `api/internal/service/system_setting.go`, `api/internal/model/system_setting.go`.

**Frontend (`web/src/`):** `api/assistantTypes.ts`, `api/assistant.ts`, `utils/sseParser.ts`, `utils/assistantContext.ts`, `utils/assistantTranscript.ts`, `contexts/AssistantContext.tsx`, `hooks/useAssistant.ts`, `components/assistant/{AssistantPanel,AssistantMessageList,ToolCard,ApprovalCard,ContextChip,AssistantInput,AssistantCard}.tsx`; edits to `components/AppShell.tsx`, `components/KeyboardShortcutsModal.tsx`, `pages/WorkItemListPage.tsx`, `pages/SystemIntegrationsPage.tsx`, the nine locale files.

**Infra / E2E / docs:** `docker/Dockerfile.assistant`, `docker-compose.yml`, `docker-compose.override.yml`, `docker-compose.e2e.yml`, `.env.template`, `.github/workflows/ci.yml`, `Makefile`, `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts`, `test/e2e/tests/admin/assistant.spec.ts`, `docs/ARCHITECTURE.md`, `README.md`, `MANUAL_INSTALL.md`.

---

### Task 1: Spike — confirm Claude Code's headless gating and record fixtures

Throwaway harness in a scratch directory outside the worktree (`$TMPDIR/assistant-spike/`); only the recorded fixtures are committed.

**Files:**
- Create: `api/internal/assistant/runner/testdata/turn_text.jsonl`, `turn_tool_read.jsonl`, `turn_tool_approved.jsonl`, `turn_tool_denied.jsonl`, `auth_status.json`, `auth_status_signed_out.json`, `SPIKE.md`

- [ ] **Step 1: Build the harness.** In the scratch dir, a tiny MCP server (Go with mcp-go, or Node) named `probe` with tools `read_thing` and `write_thing`, and a second server `assistant` with tool `approve` that logs its input to a file and replies one text block `{"behavior":"allow","updatedInput":<input>}` or `{"behavior":"deny","message":"denied by spike"}` depending on an env var. An `mcp.json` loading both.

- [ ] **Step 2: Run multi-turn headless with the Global Constraints flags** (with `probe` in place of `weaver`, `--allowedTools mcp__probe__read_thing`, `--permission-prompt-tool mcp__assistant__approve`), from a fixed empty cwd, writing two user turns over stdin as `{"type":"user","message":{"role":"user","content":"…"}}` lines. Prompts: "say hi", "call read_thing", "call write_thing" (allow), then deny.

Confirm and write the answer to each in `SPIKE.md` (one line each, with the `claude --version` used):
- `--tools ""` leaves no built-in tools (ask it to list its tools; ask it to run `ls`).
- `--strict-mcp-config` loads only the two servers.
- `read_thing` runs without calling `approve`; `write_thing` calls `approve` and blocks until it replies.
- deny reaches the model as a denial; allow runs the tool.
- `--resume <session_id>` from a fresh process in the same cwd continues the conversation; from a different cwd it does not.
- the exact line shapes for: `system/init` (where `session_id` is), `stream_event` text deltas, `assistant` messages with `text` and `tool_use` blocks, `user` messages with `tool_result` (`is_error`), `result` (success and error).
- `claude auth status` output when signed in and when signed out (`CLAUDE_CONFIG_DIR` pointed at an empty dir).

- [ ] **Step 3: Save the raw stdout of each run** as the fixtures listed above (the `probe` server name is fine; Task 2's tests rewrite nothing). Save `auth_status*.json` verbatim.

- [ ] **Step 4: Decide.** If any gating line in `SPIKE.md` fails, switch to the fallback the spec names before Task 3: the runner's `assistant` MCP server proxies `weaver-mcp`'s tools and requests approval itself for non-read tools; `--allowedTools` then lists every `mcp__assistant__*` tool and Weaver's server is not loaded directly. Record the decision in `SPIKE.md`. If both fail, stop and ask the owner.

- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant/runner/testdata
git commit -m "Record Claude Code headless fixtures for the assistant runner" -- api/internal/assistant/runner/testdata
```

---

### Task 2: Wire types, argv, stream-json parser and summaries

**Files:**
- Create: `api/internal/assistant/types.go`, `api/internal/assistant/runner/args.go`, `api/internal/assistant/runner/parse.go`, `api/internal/assistant/runner/summary.go`
- Test: `api/internal/assistant/runner/args_test.go`, `parse_test.go`, `summary_test.go`

**Interfaces:**
- Produces (`package assistant`):

```go
type EventType string
const (
	EventSession EventType = "session"; EventTextDelta = "text_delta"; EventTextDone = "text_done"
	EventToolStarted = "tool_started"; EventToolFinished = "tool_finished"
	EventApprovalRequested = "approval_requested"; EventApprovalResolved = "approval_resolved"
	EventTurnDone = "turn_done"; EventError = "error"; EventProcessExited = "process_exited"
)
const (OutcomeAllowed = "allowed"; OutcomeDenied = "denied"; OutcomeTimedOut = "timed_out"; OutcomeCancelled = "cancelled")
const (ErrCodeNotSignedIn = "not_signed_in"; ErrCodeUsageLimit = "usage_limit"; ErrCodeClaudeCrashed = "claude_crashed"; ErrCodeMCPUnavailable = "mcp_unavailable"; ErrCodeTurnFailed = "turn_failed")

type Event struct {
	Seq        int64     `json:"seq"`
	Type       EventType `json:"type"`
	At         time.Time `json:"at"`
	SessionID  string    `json:"session_id,omitempty"`
	Text       string    `json:"text,omitempty"`
	ToolUseID  string    `json:"tool_use_id,omitempty"`
	Tool       string    `json:"tool,omitempty"`     // short name, mcp__weaver__ prefix stripped
	Summary    string    `json:"summary,omitempty"`
	IsError    bool      `json:"is_error,omitempty"`
	ApprovalID string    `json:"approval_id,omitempty"`
	Outcome    string    `json:"outcome,omitempty"`
	Code       string    `json:"code,omitempty"`
}
type TurnRequest struct {
	Text            string `json:"text"`
	SystemPrompt    string `json:"system_prompt"`
	WeaverAPIKey    string `json:"weaver_api_key"`
	Namespace       string `json:"namespace"`
	ResumeSessionID string `json:"resume_session_id,omitempty"`
}
type TurnAccepted struct{ Epoch string `json:"epoch"` }
type ApprovalAnswer struct{ Allow bool `json:"allow"`; ForChat bool `json:"for_chat"` }
type Status struct {
	SignedIn bool   `json:"signed_in"`
	Version  string `json:"version"`
	Error    string `json:"error,omitempty"`
}
type LiveConversation struct {
	UserID       uuid.UUID `json:"user_id"`
	LastSeq      int64     `json:"last_seq"`
	TurnInFlight bool      `json:"turn_in_flight"`
}
type LiveList struct{ Epoch string `json:"epoch"`; Conversations []LiveConversation `json:"conversations"` }
var ReadOnlyTools = []string{ /* the Global Constraints list, short names */ }
var DisallowedTools = []string{"login", "logout", "download_attachment", "upload_attachment"}
```

- Produces (`package runner`):
  - `type ProcessSpec struct { ClaudePath, MCPConfigPath, SystemPrompt, ResumeSessionID string }`
  - `func ClaudeArgs(s ProcessSpec) []string`
  - `type MCPConfigSpec struct { WeaverMCPPath, WeaverURL, WeaverAPIKey, Namespace, WeaverConfigDir, SelfPath, ApprovalSocket string; UserID uuid.UUID }`
  - `func MCPConfigJSON(s MCPConfigSpec) ([]byte, error)` → `{"mcpServers":{"weaver":{"command":…,"env":{"WEAVER_URL","WEAVER_API_KEY","WEAVER_NAMESPACE","WEAVER_CONFIG_DIR"}},"assistant":{"command":SelfPath,"args":["mcp-approve"],"env":{"ASSISTANT_APPROVAL_SOCKET","ASSISTANT_CONVERSATION"}}}}`
  - `type Parser struct{…}`; `func (p *Parser) Line(line []byte) []assistant.Event` (stateful: remembers tool names by `tool_use_id`; `Seq`/`At` left zero, the manager stamps them)
  - `func ClassifyError(resultText string) string` → one of the `ErrCode*`
  - `func Summarize(tool string, input json.RawMessage) string`
  - `func UserLine(text string) []byte` → the stdin JSON line plus `\n`

- [ ] **Step 1: Write the failing tests**
  - `TestClaudeArgs_Fresh`: argv contains each Global Constraints flag in order, `--allowedTools` is `mcp__weaver__` + each of `assistant.ReadOnlyTools` comma-joined, `--disallowedTools` likewise for `DisallowedTools`, and no `--resume`.
  - `TestClaudeArgs_Resume`: ends with `--resume`, `sess-1`.
  - `TestMCPConfigJSON`: unmarshals to the shape above; `WEAVER_API_KEY` equals the input; `ASSISTANT_CONVERSATION` equals the UUID string.
  - `TestParser_Text` over `testdata/turn_text.jsonl`: yields one `session` (non-empty `SessionID`), ≥1 `text_delta`, one `text_done` whose `Text` equals the concatenated deltas, then `turn_done`.
  - `TestParser_ToolRead` over `turn_tool_read.jsonl`: `tool_started{Tool:"read_thing"}` then `tool_finished{Tool:"read_thing", IsError:false}` with the same `ToolUseID`.
  - `TestParser_ToolDenied` over `turn_tool_denied.jsonl`: the `tool_finished` has `IsError: true`.
  - `TestParser_ResultError`: a synthetic `{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}` yields `error{Code:"not_signed_in"}` then `turn_done`.
  - `TestParser_IgnoresUnknown`: unknown `type` and malformed JSON lines yield no events and no panic.
  - `TestClassifyError`: `"Not logged in"`, `"Invalid API key"`, `"OAuth token has expired"` → `not_signed_in`; `"usage limit reached"`, `"rate_limit_error"` → `usage_limit`; anything else → `turn_failed`.
  - `TestSummarize`: `("update_work_item", {"display_id":"TF-141","status":"Done"})` → `update_work_item TF-141: status → Done`; `("delete_project", {"project_key":"TF"})` → `delete_project TF`; values longer than 60 runes are cut with `…`; total summary ≤ 200 runes; keys sorted; an identifier key (`display_id`, `project_key`, `milestone_id`, `queue_id`, `id`) goes first without a label.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "assistant runner tests" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`
Expected: FAIL (undefined: ClaudeArgs, Parser, …)

- [ ] **Step 3: Implement** the types, `ClaudeArgs`, `MCPConfigJSON`, `UserLine`, `Parser.Line`, `ClassifyError`, `Summarize` per the Interfaces. The parser keys off the line shapes `SPIKE.md` records; tool names have `mcp__weaver__` (and `mcp__probe__` for fixtures) stripped by trimming everything up to the second `__`.

- [ ] **Step 4: Run the tests to see them pass** (same command). Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant
git commit -m "Add the assistant wire types and Claude stream-json parser" -- api/internal/assistant
```

---

### Task 3: Runner manager and approval MCP server

**Files:**
- Create: `api/internal/assistant/runner/manager.go`, `api/internal/assistant/runner/approve.go`, `api/internal/assistant/runner/testdata/fake-claude.sh`
- Test: `api/internal/assistant/runner/manager_test.go`, `approve_test.go`

**Interfaces:**
- Consumes: Task 2's `ClaudeArgs`, `MCPConfigJSON`, `Parser`, `UserLine`, `Summarize`, `assistant.*`.
- Produces:

```go
type Config struct {
	ClaudePath, WeaverMCPPath, WeaverURL, SelfPath string
	WorkRoot        string        // per-user cwd = WorkRoot/<user-uuid>, stable so --resume works
	ApprovalSocket  string
	IdleTimeout     time.Duration // 15m
	ApprovalTimeout time.Duration // 10m
	BufferTurns     int           // 2: current + last finished
	Now             func() time.Time
}
var (ErrTurnInFlight, ErrKeyRequired, ErrNoConversation, ErrApprovalGone error)
func NewManager(cfg Config) *Manager
func (m *Manager) Epoch() string
func (m *Manager) Send(ctx context.Context, user uuid.UUID, req assistant.TurnRequest) error
func (m *Manager) Subscribe(user uuid.UUID, after int64) (backlog []assistant.Event, live <-chan assistant.Event, cancel func(), err error)
func (m *Manager) Answer(user uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error
func (m *Manager) RequestApproval(ctx context.Context, user uuid.UUID, tool string, input json.RawMessage) (allow bool, message string)
func (m *Manager) Stop(user uuid.UUID) error
func (m *Manager) Live() assistant.LiveList
func (m *Manager) Shutdown(ctx context.Context)

// approve.go
func ServeApprovalMCP(ctx context.Context, socketPath string, user uuid.UUID, in io.Reader, out io.Writer) error
```

Behaviour the tests pin:
- One process per user. `Send` with no process writes the MCP config 0600 into `WorkRoot/<user>/.assistant/mcp.json` (removed on exit), sets `WEAVER_CONFIG_DIR` to `WorkRoot/<user>/.assistant/weaver`, starts `claude` with cwd `WorkRoot/<user>`, then writes `UserLine(req.Text)`. With a live process it only writes the line (the process keeps its original key, namespace and prompt).
- `Send` while a turn is in flight (since the last `turn_done`) → `ErrTurnInFlight`.
- `Send` that would start a process with an empty `WeaverAPIKey` → `ErrKeyRequired` (the process exited after the API checked `Live`); the API re-mints and retries once.
- Every event gets `Seq` (monotonic per user for the manager's lifetime) and `At`. The buffer keeps the events of the last `BufferTurns` turns; `Subscribe(after)` returns buffered events with `Seq > after`, then live ones; with no process and no buffer → `ErrNoConversation`.
- `RequestApproval`: when the conversation's approve-all flag is set → allow without an event. Otherwise emit `approval_requested{ApprovalID: <uuid>, Tool, Summary: Summarize(...)}` and block until `Answer`, `ApprovalTimeout` (→ deny `no answer from the user`, `approval_resolved{Outcome:"timed_out"}`), `Stop` (→ deny, `cancelled`) or ctx done. `Answer(ForChat:true, Allow:true)` sets approve-all. A second `Answer` for the same ID → `ErrApprovalGone`.
- Idle stop: no input and no pending approval for `IdleTimeout` → stop the process. Process exit for any reason emits `process_exited`; exit without `turn_done` mid-turn first emits `error{Code:"claude_crashed"}` and `turn_done`. Approve-all is cleared with the process.
- `ServeApprovalMCP` serves one tool, `approve` (input: Claude Code's prompt-tool arguments `tool_name`, `input`), forwards `{conversation, tool_name, input}` as JSON to `POST http://unix/approve` on `socketPath`, and replies with one text block: `{"behavior":"allow","updatedInput":<input>}` or `{"behavior":"deny","message":<message>}`; no structured content. Socket unreachable → deny `assistant runner unavailable`.

- [ ] **Step 1: Write the fake claude.** `testdata/fake-claude.sh` reads stdin lines; for each user line it replays a fixture chosen by the message text (`"read"` → `turn_tool_read.jsonl`, `"write"` → a scripted sequence that calls the approval socket through the `assistant` MCP server named in `--mcp-config` by running `$SELF mcp-approve`-equivalent: simplest is to have the test binary act as the approve client via `ASSISTANT_APPROVAL_SOCKET`, `"crash"` → exit 1 immediately, otherwise `turn_text.jsonl`). It records its argv and cwd to `$FAKE_CLAUDE_LOG`. Write it so the tests drive it, not the other way round; a Go test helper binary (`TestMain` re-exec with `GO_WANT_FAKE_CLAUDE=1`) is an acceptable alternative to a shell script.

- [ ] **Step 2: Write the failing tests**
  - `TestManager_TextTurn`: Send → subscriber sees `session`, `text_delta`s, `text_done`, `turn_done` with strictly increasing `Seq`; fake log shows cwd `WorkRoot/<user>` and argv equal to `ClaudeArgs(...)`.
  - `TestManager_TurnInFlight`: second Send before `turn_done` → `ErrTurnInFlight`.
  - `TestManager_KeyRequired`: Send with no process and an empty `WeaverAPIKey` → `ErrKeyRequired`, no process started.
  - `TestManager_SecondTurnReusesProcess`: two turns, one process start in the fake log.
  - `TestManager_ResumeAfterIdle`: `IdleTimeout` 50ms; after `process_exited`, a Send with `ResumeSessionID:"s1"` starts a process whose argv ends `--resume s1`.
  - `TestManager_ApprovalAllow`, `_ApprovalDeny`, `_ApprovalTimeout` (`ApprovalTimeout` 50ms → `timed_out`, model sees deny), `_ApproveAllForChat` (second request allowed with no `approval_requested`), `_ApproveAllClearedOnRestart`, `_ApprovalGone` (double answer → `ErrApprovalGone`), `_StopCancelsApproval`.
  - `TestManager_IdleNotDuringApproval`: idle 50ms, approval pending 200ms → process still alive.
  - `TestManager_Crash`: `"crash"` → `error{claude_crashed}`, `turn_done`, `process_exited`.
  - `TestManager_SubscribeBacklog`: after two turns, `Subscribe(after=k)` returns exactly the buffered events with `Seq > k`.
  - `TestManager_MCPConfigPerms`: the written config file is mode 0600 while the process runs and gone after exit.
  - `TestServeApprovalMCP_AllowDeny`: drive `ServeApprovalMCP` over in-memory pipes with MCP `initialize`, `tools/call approve`; a fake socket server answers allow, then deny; assert the text block JSON and the absence of `structuredContent`.
  - `TestServeApprovalMCP_SocketDown` → deny `assistant runner unavailable`.

- [ ] **Step 3: Run them to see them fail** (Task 2's command). Expected: FAIL.

- [ ] **Step 4: Implement** `Manager` and `ServeApprovalMCP` per the Interfaces and behaviour list. Add `github.com/mark3labs/mcp-go v0.44.0` to `api/go.mod` (same version as `mcp/go.mod`). One goroutine per process reads stdout through `bufio.Scanner` with a 4 MiB buffer into `Parser.Line`.

- [ ] **Step 5: Run the tests to see them pass**, with `-race`. Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/assistant/runner api/go.mod api/go.sum
git commit -m "Add the assistant runner's process manager and approval MCP server" -- api/internal/assistant/runner api/go.mod api/go.sum
```

---

### Task 4: Runner HTTP API, status and binary

**Files:**
- Create: `api/internal/assistant/runner/server.go`, `api/internal/assistant/runner/status.go`, `api/cmd/assistant/main.go`
- Test: `api/internal/assistant/runner/server_test.go`, `status_test.go`

**Interfaces:**
- Consumes: Task 3's `Manager`, `ServeApprovalMCP`.
- Produces: the runner HTTP API (all JSON, all under bearer `ASSISTANT_TOKEN`, 401 otherwise):

| Route | Result |
|---|---|
| `GET /v1/status` | `assistant.Status` |
| `GET /v1/conversations` | `assistant.LiveList` |
| `POST /v1/conversations/{user}/turns` | body `TurnRequest` → 202 `TurnAccepted`; 409 `{"error":"turn_in_flight"}` or `{"error":"key_required"}`; 400 bad body |
| `GET /v1/conversations/{user}/events?after=N` | SSE: `id: <seq>`, `event: <type>`, `data: <Event JSON>`; `: ping` every 15 s; 404 `{"error":"no_conversation"}` |
| `POST /v1/conversations/{user}/approvals/{id}` | body `ApprovalAnswer` → 204; 409 `{"error":"approval_gone"}` |
| `DELETE /v1/conversations/{user}` | 204 (idempotent) |

  Internal (unix socket `ASSISTANT_APPROVAL_SOCKET`, no token): `POST /approve` `{conversation, tool_name, input}` → `{allow, message}`.
  - `func NewServer(m *Manager, token string, heartbeat time.Duration, status func(context.Context) assistant.Status) http.Handler`
  - `func NewApprovalSocketHandler(m *Manager) http.Handler`
  - `func ProbeStatus(ctx context.Context, claudePath string) assistant.Status` (runs `claude --version` and `claude auth status`, parsing the shapes recorded in `testdata/auth_status*.json`; a 10 s timeout; any failure → `SignedIn:false` with `Error`)
  - `api/cmd/assistant/main.go`: `assistant serve` reads `ASSISTANT_TOKEN` (required, non-empty, else exit 1), `ASSISTANT_LISTEN` (default `:7431`), `WEAVER_URL` (required), `CLAUDE_PATH` (default `claude`), `WEAVER_MCP_PATH` (default `weaver-mcp`), `ASSISTANT_WORK_ROOT` (default `/home/assistant/work`), `ASSISTANT_APPROVAL_SOCKET` (default `/tmp/assistant-approve.sock`); `SelfPath` from `os.Executable()`; graceful `Shutdown` on SIGTERM. `assistant mcp-approve` calls `ServeApprovalMCP` on stdin/stdout with `ASSISTANT_APPROVAL_SOCKET` and `ASSISTANT_CONVERSATION`.

- [ ] **Step 1: Write the failing tests** (through `httptest.NewServer(NewServer(...))` with the fake claude):
  - `TestServer_Auth`: missing/wrong bearer → 401 on every route.
  - `TestServer_TurnAndEvents`: POST turn → 202 with the manager's epoch; GET events `after=0` streams `session` … `turn_done` frames with `id:` equal to `seq`.
  - `TestServer_TurnInFlight` → 409 `turn_in_flight`.
  - `TestServer_EventsHeartbeat`: heartbeat 20ms → a `: ping` line arrives before any event.
  - `TestServer_EventsClearsWriteDeadline`: run the handler under an `http.Server` with `WriteTimeout: 100ms`, hold the stream 300ms, assert it is still receiving pings.
  - `TestServer_ApprovalGone` → 409 `approval_gone`; `TestServer_DeleteIdempotent` → 204 twice.
  - `TestServer_NoConversation` → 404.
  - `TestProbeStatus`: a fake `claude` printing the recorded `auth_status.json` → `SignedIn:true`, `Version` non-empty; `auth_status_signed_out.json` → `SignedIn:false`; missing binary → `SignedIn:false` with `Error`.
- [ ] **Step 2: Run them to see them fail** (Task 2's command). Expected: FAIL.
- [ ] **Step 3: Implement** the server (chi), the socket handler, `ProbeStatus` and `main.go`.
- [ ] **Step 4: Run them to see them pass**; also `loom job run -d "assistant coverage" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -cover'` shows ≥80% for `runner` and `assistant`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant/runner api/cmd/assistant
git commit -m "Add the assistant runner's HTTP API and binary" -- api/internal/assistant/runner api/cmd/assistant
```

---

### Task 5: The `assistant` image and Compose service

**Files:**
- Create: `docker/Dockerfile.assistant`
- Modify: `docker-compose.yml` (new service + volume), `docker-compose.override.yml` (dev port), `.env.template` (new block after the LOOM block), `.github/workflows/ci.yml:103-104,116`, `Makefile:214-215` (`PUSH_IMAGES`) and the `push` target's hard-coded list

- [ ] **Step 1: Write `docker/Dockerfile.assistant`.** Build context is the repo root. Stage 1 `FROM golang:1.25-alpine AS builder`: build `./cmd/assistant` from `api/` to `/out/assistant` and `mcp/` to `/out/weaver-mcp` (`CGO_ENABLED=0`). Stage 2 `FROM node:22-bookworm-slim`: `ARG CLAUDE_CODE_VERSION=<the version Task 1 used>`, `npm install -g @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}`, `ca-certificates`, a non-root user `assistant` (home `/home/assistant`), `ENV CLAUDE_CONFIG_DIR=/home/assistant/.claude DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, copy both binaries to `/usr/local/bin/`, `mkdir -p /home/assistant/.claude /home/assistant/work` owned by `assistant`, `USER assistant`, `EXPOSE 7431`, `ENTRYPOINT ["/usr/local/bin/assistant","serve"]`.
  The Claude Code version pins here only, not in `mise.toml`: it is an image runtime dependency, not a tool this repo builds with, and `scripts/check-toolchain.sh` already checks this file's `golang:` and `node:` tags. *(Deviation from the spec's §1 wording; flagged to the owner at plan review.)*

- [ ] **Step 2: Add the Compose service** in `docker-compose.yml`:

```yaml
  assistant:
    image: ghcr.io/aidan-bailey/weaver/assistant:${IMAGE_TAG:-latest}
    profiles: ["assistant"]
    build:
      context: .
      dockerfile: docker/Dockerfile.assistant
      args:
        - GOPROXY
    environment:
      - ASSISTANT_TOKEN=${ASSISTANT_TOKEN:-}
      - WEAVER_URL=http://api:8080
      - CLAUDE_CODE_OAUTH_TOKEN=${CLAUDE_CODE_OAUTH_TOKEN:-}
    volumes:
      - assistant_claude:/home/assistant/.claude
      - assistant_work:/home/assistant/work
    restart: unless-stopped
    deploy:
      resources:
        limits:
          memory: 1G
```

  plus `assistant_claude:` and `assistant_work:` under top-level `volumes:`. No `ports:`. In `docker-compose.override.yml` add `assistant: ports: ["127.0.0.1:${ASSISTANT_PORT:-7431}:7431"]` and, since `make dev` runs the API on the host, `environment: - WEAVER_URL=http://host.docker.internal:8080` with `extra_hosts: ["host.docker.internal:host-gateway"]`.

- [ ] **Step 3: `.env.template` block**

```
# --- AI assistant (optional) ---
# A Claude Code assistant panel for system admins. Start the service with
# COMPOSE_PROFILES=assistant, give the API and the service the same token, then
# sign Claude Code in once: docker compose exec assistant claude auth login
# (or set CLAUDE_CODE_OAUTH_TOKEN from `claude setup-token`). Subscription
# sign-in is for the admin's own use only. Turn it on in System Settings →
# Integrations.
# ASSISTANT_URL=http://assistant:7431
# ASSISTANT_TOKEN=
# ASSISTANT_TOKEN_FILE=
# CLAUDE_CODE_OAUTH_TOKEN=
```

- [ ] **Step 4: Add `assistant` to the image lists** in `.github/workflows/ci.yml` (lines 103, 104 and the loop at 116) and `Makefile` (`PUSH_IMAGES`, and the `push` target's `docker compose build/push` lists).

- [ ] **Step 5: Verify**

Run: `loom job run -d "toolchain check" -- nix develop -c make check-toolchain` → exit 0.
Run: `loom job run -d "build assistant image" -- docker compose --profile assistant build assistant` → image builds.
Run: `docker compose --profile assistant run --rm --entrypoint claude assistant --version` → prints the pinned version.
Run: `docker compose config -q` with no `ASSISTANT_*` set → exit 0 (no interpolation error).

- [ ] **Step 6: Commit**

```bash
git add docker/Dockerfile.assistant docker-compose.yml docker-compose.override.yml .env.template .github/workflows/ci.yml Makefile
git commit -m "Add the assistant container image and Compose service" -- docker/Dockerfile.assistant docker-compose.yml docker-compose.override.yml .env.template .github/workflows/ci.yml Makefile
```

---

### Task 6: API config and runner client

**Files:**
- Create: `api/internal/config/assistant.go`, `api/internal/assistant/client.go`
- Test: `api/internal/config/assistant_test.go`, `api/internal/assistant/client_test.go`

**Interfaces:**
- Produces:
  - `type Assistant struct { URL, Token string }`; `func LoadAssistant(getenv func(string) string, readFile func(string) ([]byte, error)) (*Assistant, error)`: nil,nil when `ASSISTANT_URL` unset and neither token var set; errors for a token without URL, URL without token, both token vars, unreadable or empty token file (mirrors `LoadLoom`).
  - `func NewClient(baseURL, token string) *Client` and methods:

```go
func (c *Client) Status(ctx context.Context) (assistant.Status, error)
func (c *Client) Live(ctx context.Context) (assistant.LiveList, error)
func (c *Client) SendTurn(ctx context.Context, user uuid.UUID, req assistant.TurnRequest) (epoch string, err error)
func (c *Client) Events(ctx context.Context, user uuid.UUID, after int64, fn func(assistant.Event) error) error // returns when the stream ends, fn errors, or ctx is done
func (c *Client) Answer(ctx context.Context, user uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error
func (c *Client) Stop(ctx context.Context, user uuid.UUID) error
var (ErrRunnerUnreachable, ErrRunnerUnauthorized, ErrTurnInFlight, ErrKeyRequired, ErrNoConversation, ErrApprovalGone error)
```

  Timeouts: 10 s for every call but `Events` (no timeout; ctx-bound).

- [ ] **Step 1: Write the failing tests:** `TestLoadAssistant` (table: unset, full, token file, each error case); `TestClient_*` against an `httptest` runner for each method, each mapped error (401 → `ErrRunnerUnauthorized`, dial failure/5xx → `ErrRunnerUnreachable`, 409 bodies → the matching sentinel, 404 → `ErrNoConversation`), and `Events` parsing `id/event/data` frames, skipping `: ping` comments, and stopping when `fn` returns an error.
- [ ] **Step 2: Run them to see them fail:** `loom job run -d "assistant api client tests" -- nix develop -c sh -c 'cd api && go test ./internal/config/... ./internal/assistant/ -race'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run them to see them pass.** Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add api/internal/config/assistant.go api/internal/config/assistant_test.go api/internal/assistant/client.go api/internal/assistant/client_test.go
git commit -m "Add the assistant config and the API's runner client" -- api/internal/config/assistant.go api/internal/config/assistant_test.go api/internal/assistant/client.go api/internal/assistant/client_test.go
```

---

### Task 7: Migration, model and repository

**Files:**
- Create: `api/internal/database/migrations/000067_create_assistant.up.sql`, `.down.sql`, `api/internal/model/assistant.go`, `api/internal/repository/assistant.go`
- Modify: `api/internal/model/system_setting.go` (add `SettingAssistantEnabled = "assistant_enabled"`)
- Test: none at the repository level. `api/internal/repository` has no database tests in this repo (its only test, `sub_item_test.go`, covers a pure helper); the SQL is exercised end to end by Task 12, and the service tests in Task 8 pin the contract through fakes.

**Interfaces:**
- Produces (SQL):

```sql
CREATE TABLE assistant_conversations (
    user_id           UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    claude_session_id TEXT,
    api_key_id        UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    runner_epoch      TEXT,
    last_seq          BIGINT NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE assistant_messages (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('user','assistant','tool','approval','error')),
    content    JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_assistant_messages_user ON assistant_messages (user_id, id);
```

  Down drops both tables.
- Produces (Go, `model`):

```go
const (AssistantRoleUser = "user"; AssistantRoleAssistant = "assistant"; AssistantRoleTool = "tool"; AssistantRoleApproval = "approval"; AssistantRoleError = "error")
type AssistantConversation struct {
	UserID uuid.UUID; ClaudeSessionID *string; APIKeyID *uuid.UUID; RunnerEpoch *string; LastSeq int64; CreatedAt, UpdatedAt time.Time
}
type AssistantMessage struct {
	ID uuid.UUID `json:"id"`; Role string `json:"role"`; Content json.RawMessage `json:"content"`; CreatedAt time.Time `json:"created_at"`; UserID uuid.UUID `json:"-"`
}
type AssistantPageContext struct {
	Namespace     string              `json:"namespace,omitempty"`
	ProjectKey    string              `json:"project_key,omitempty"`
	Page          string              `json:"page,omitempty"` // overview|items|item|board|milestones|milestone|queues|queue|settings|other
	ItemNumber    int                 `json:"item_number,omitempty"`
	MilestoneID   string              `json:"milestone_id,omitempty"`
	QueueID       string              `json:"queue_id,omitempty"`
	SavedSearchID string              `json:"saved_search_id,omitempty"`
	Filters       map[string][]string `json:"filters,omitempty"`
	Path          string              `json:"path,omitempty"`
}
```

  Message `content` shapes: user/assistant `{"text"}`; tool `{"tool","summary","is_error"}`; approval `{"approval_id","tool","summary","outcome"}` (outcome `""` while pending); error `{"code"}`.
- Produces (`repository.AssistantRepository`, `NewAssistantRepository(db *sql.DB)`):

```go
GetConversation(ctx, userID uuid.UUID) (*model.AssistantConversation, error) // model.ErrNotFound
EnsureConversation(ctx, userID uuid.UUID) (*model.AssistantConversation, error) // insert-if-missing, returns row
SetAPIKey(ctx, userID uuid.UUID, keyID *uuid.UUID) error            // touches updated_at
SetSession(ctx, userID uuid.UUID, sessionID string) error
SetProgress(ctx, userID uuid.UUID, epoch string, lastSeq int64) error
ListWithKeys(ctx) ([]model.AssistantConversation, error)
ResetConversation(ctx, userID uuid.UUID) error // clears session, epoch, last_seq; deletes the user's messages; one transaction
AppendMessage(ctx, m *model.AssistantMessage) error // ID: uuid.NewV7
SetApprovalOutcome(ctx, userID uuid.UUID, approvalID, outcome string) error // jsonb_set on the approval row
ListMessages(ctx, userID uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error) // newest `limit` before cursor, returned oldest-first
```

- [ ] **Step 1: Write the migration, model and repository** in the style of `repository/loom_session.go` (UTC normalisation of timestamps; `ResetConversation` in one transaction).
- [ ] **Step 2: Verify the migration** against the worktree stack (own `COMPOSE_PROJECT_NAME`/`POSTGRES_PORT` per `docs/claude/worktree-dev-stack.md`): `make migrate` applies 000067; rolling back one step drops both tables; applying again succeeds. Then `loom job run -d "api build" -- nix develop -c sh -c 'cd api && go build ./... && go vet ./internal/repository/ ./internal/model/'` → exit 0.
- [ ] **Step 3: Commit**

```bash
git add api/internal/database/migrations/000067_create_assistant.up.sql api/internal/database/migrations/000067_create_assistant.down.sql api/internal/model/assistant.go api/internal/model/system_setting.go api/internal/repository/assistant.go
git commit -m "Add the assistant conversation and message tables" -- api/internal/database/migrations/000067_create_assistant.up.sql api/internal/database/migrations/000067_create_assistant.down.sql api/internal/model/assistant.go api/internal/model/system_setting.go api/internal/repository/assistant.go
```

---

### Task 8: AssistantService — send, preamble, consumer, hub, sweep

**Files:**
- Create: `api/internal/service/assistant.go`, `assistant_hub.go`, `assistant_preamble.go`, `assistant_prompt.go`, `assistant_prompt.tmpl`
- Test: `api/internal/service/assistant_test.go`, `assistant_preamble_test.go`, `assistant_prompt_test.go`, `testdata/assistant_prompt.golden`

**Interfaces:**
- Consumes: Task 6 `Client` (through the interface below), Task 7 repository and model, `AgentKeyMinter`, `AgentKeyRevoker`, `AgentProjectMembers` (from `agent_session.go`).
- Produces:

```go
type AssistantRunner interface { /* exactly Task 6's Client method set */ }
type AssistantRepo interface { /* exactly Task 7's method set */ }
type AssistantSettings interface { Get(ctx context.Context, key string) (*model.SystemSetting, error) }
type AssistantSavedSearches interface { GetByID(ctx context.Context, id uuid.UUID) (*model.SavedSearch, error) }
type AssistantProjects interface { GetByKey(ctx context.Context, key string) (*model.Project, error) } // use the existing project lookup used by agent sessions
type AssistantUsers interface { GetByID(ctx context.Context, id uuid.UUID) (*model.User, error) }
type AssistantDeps struct {
	Repo AssistantRepo; Runner AssistantRunner /* leave unset when unconfigured */; Settings AssistantSettings
	KeyMinter AgentKeyMinter; KeyRevoker AgentKeyRevoker; SavedSearches AssistantSavedSearches
	Projects AssistantProjects; Users AssistantUsers; BaseURL string; Now func() time.Time
}
func NewAssistantService(d AssistantDeps) *AssistantService
func (s *AssistantService) Configured() bool
func (s *AssistantService) Available(ctx context.Context) bool // Configured && setting assistant_enabled == true
type AssistantStatusView struct { Configured, Enabled, Reachable, SignedIn bool; Version, Error string }
func (s *AssistantService) Status(ctx context.Context, info *model.AuthInfo) (AssistantStatusView, error)
type AssistantConversationView struct {
	Messages []model.AssistantMessage `json:"messages"`; NextCursor *uuid.UUID `json:"next_cursor,omitempty"`
	TurnInFlight bool `json:"turn_in_flight"`; PartialText string `json:"partial_text"`
	PendingApprovals []assistant.Event `json:"pending_approvals"`; LastSeq int64 `json:"last_seq"`
}
func (s *AssistantService) Conversation(ctx context.Context, info *model.AuthInfo, before *uuid.UUID, limit int) (*AssistantConversationView, error)
func (s *AssistantService) Send(ctx context.Context, info *model.AuthInfo, text string, pc *model.AssistantPageContext) (*model.AssistantMessage, error)
func (s *AssistantService) Answer(ctx context.Context, info *model.AuthInfo, approvalID string, a assistant.ApprovalAnswer) error
func (s *AssistantService) NewChat(ctx context.Context, info *model.AuthInfo) error
func (s *AssistantService) Subscribe(info *model.AuthInfo, after int64) (backlog []assistant.Event, live <-chan assistant.Event, cancel func(), err error)
func (s *AssistantService) ResumeConsumers(ctx context.Context) error
func (s *AssistantService) StopAll(ctx context.Context) error
func (s *AssistantService) Sweep(ctx context.Context) error
func BuildPreamble(pc *model.AssistantPageContext, r PreambleRefs) string // pure
type PreambleRefs struct { BaseURL string; SavedSearch *model.SavedSearch }
func renderAssistantPrompt(d assistantPromptData) (string, error) // assistantPromptData{UserName, UserEmail, BaseURL}
```

  New error sentinels in `model/errors.go` only if no existing one fits; map them in Task 9 to: unavailable → 409 `assistant_unavailable`; turn in flight → 409 `assistant_turn_in_flight`; approval gone → 409 `assistant_approval_gone`; runner unreachable → 503 `assistant_runner_unreachable`; text empty or > 16 KiB → 400.

Rules the tests pin:
- Every method but `Configured`/`Available` returns `ErrForbidden` for a non-admin `info` and the unavailable error when `!Available`.
- **Send:** trims `text`; `EnsureConversation`; if `api_key_id` is nil, revoke nothing, mint `CreateAPIKey(user, "AI assistant (automatic)", [read, write], now+24h)` and `SetAPIKey` at once; if `api_key_id` is set but the runner's `Live` list does not include the user, revoke the old key and mint a new one. Builds the preamble (validated context, below), the system prompt, and `TurnRequest{Text: preamble+"\n\n"+text, SystemPrompt, WeaverAPIKey: secret (only when a key was minted; an empty key with a live process is fine), Namespace: pc.Namespace, ResumeSessionID: stored session}`; `SendTurn`; `SetProgress(epoch, …)` when the epoch changed (reset `last_seq` to 0); appends the `user` message with the raw `text` (no preamble); starts the consumer if none runs. A runner error after minting revokes the key and clears `api_key_id`.
- **Context validation (inside Send, before `BuildPreamble`):** drop the whole context unless `namespace` and `project_key` (when set) match `^[A-Za-z0-9_-]{1,64}$`; keep only filter keys `type status priority assignee milestone repositories hierarchy q sort order view`, at most 20 values each, each value ≤ 100 runes with control characters and newlines removed; drop `item_number` ≤ 0; `milestone_id`/`queue_id`/`saved_search_id` must parse as UUIDs. A saved search is loaded with `GetByID` and kept only if its `ProjectID` is the context project's and its `UserID` is nil or the caller's.
- **BuildPreamble** (exact format; omit absent lines; return `""` for a nil or empty context):

```
[Weaver page context: what the user is looking at]
Namespace: acme
Project: TF
Page: work item TF-141 (https://weaver.example/acme/projects/TF/items/141)
Saved search: "My open bugs" (status=open,in_progress; type=bug)
Filters: assignee=me; view=board
[End page context]
```

  `Page:` reads `work item KEY-N (url)`, `board`, `work item list`, `milestone <id> (url)`, `queue <id> (url)`, `project overview`, `project settings`, or `<path>` for `other`.
- **System prompt template** says: it is Weaver's assistant for {{.UserName}} ({{.UserEmail}}); it works only through the Weaver tools; link work items as markdown links to `{{.BaseURL}}/<namespace>/projects/<KEY>/items/<n>`; the page-context block describes what the user is looking at, and "this" means that; call `set_namespace` before acting when the page's namespace differs from the last one set; summarise what it changed; ask before changing more than a few items at once. Golden-file test.
- **Consumer** (one goroutine per user with a live conversation): `Runner.Events(user, last_seq)`; for each event: update `last_seq`; publish to the hub; persist `text_done` (assistant), `tool_finished` (tool), `approval_requested` (approval, outcome ""), `approval_resolved` (`SetApprovalOutcome`), `error`; `session` → `SetSession`; track `PartialText` (deltas since the last `text_done`), `TurnInFlight` (true from Send until `turn_done`) and pending approvals; `SetProgress` after each persisted event; `process_exited` → revoke the key, `SetAPIKey(nil)`, end. Stream error → re-check `Live`: user still live with the same epoch → retry after 1 s, 2 s, 4 s (max 30 s); otherwise close an in-flight turn with an `error{claude_crashed}` message, revoke the key, end.
- **Hub:** per user, a ring of the last 500 events and a set of subscriber channels (buffer 64; a full subscriber is dropped and its channel closed). `Subscribe(after)` returns ring events with `Seq > after`, then live.
- **ResumeConsumers** (API startup): `Live()`; for each live user with a conversation row whose `runner_epoch` equals the live epoch, start a consumer from its `last_seq`; for any other row with a key, revoke it.
- **NewChat:** `Runner.Stop`, revoke the key, `SetAPIKey(nil)`, `ResetConversation`, clear hub and in-memory state.
- **StopAll** (setting turned off): for every `ListWithKeys` row: `Runner.Stop` (ignore unreachable), revoke, `SetAPIKey(nil)`.
- **Sweep** (worker, 60 s): if not `Available` → `StopAll`. Else `Live()` (on error, return it and revoke nothing); for each `ListWithKeys` row whose user is not live **and** `updated_at` is older than 2 minutes → revoke and `SetAPIKey(nil)`.

- [ ] **Step 1: Write the failing tests** with in-package fakes (`asvRepo`, `asvRunner` scripted with an event channel, `asvKeys`, `asvSettings`, `asvSaved`, `asvProjects`, `asvUsers`):
  - `TestAssistant_NonAdminForbidden`, `TestAssistant_Unavailable` (unconfigured; configured but setting false).
  - `TestAssistant_SendMintsKeyOnce`: two sends → one `CreateAPIKey` with name `AI assistant (automatic)`, perms `[read write]`, expiry now+24h; second `TurnRequest.WeaverAPIKey` empty.
  - `TestAssistant_SendRemintsWhenNotLive`: stored key + user absent from `Live` → old key revoked, new minted.
  - `TestAssistant_SendRunnerErrorRevokes`.
  - `TestAssistant_SendKeyRequiredRetries`: runner answers `ErrKeyRequired` once → the service mints a key and resends; the second request carries it.
  - `TestAssistant_SendStoresRawText`: stored user message text has no preamble; `TurnRequest.Text` starts with `[Weaver page context`.
  - `TestAssistant_SendTooLong` (16 KiB + 1 → validation error), `_SendEmpty`.
  - `TestAssistant_ConsumerPersists`: scripted events → messages for assistant text, tool, approval (then outcome set), error; `SetSession` called; `SetProgress` last seq equals the last event's.
  - `TestAssistant_ProcessExitRevokes`.
  - `TestAssistant_RunnerRestartMidTurn` (Review Focus 5): stream errors, `Live` returns a new epoch without the user → `error{claude_crashed}` message, key revoked, next Send carries `ResumeSessionID` = stored session.
  - `TestAssistant_ConversationPartial`: during a turn, `Conversation` returns `TurnInFlight`, `PartialText` = deltas so far, pending approval, `LastSeq`.
  - `TestAssistant_SubscribeBacklog`.
  - `TestAssistant_ResumeConsumers` (same epoch resumes from `last_seq`; different epoch revokes).
  - `TestAssistant_NewChat`, `TestAssistant_StopAll`.
  - `TestAssistant_SweepSkipsFresh` (Review Focus 1): row with key, user not live, `updated_at` 30 s ago → not revoked; 3 min ago → revoked; `Live` error → nothing revoked.
  - `TestBuildPreamble` table: item page (exact text above), board with filters, saved search line, settings page, other path, nil context → `""`.
  - `TestAssistant_ContextValidation`: bad namespace drops context; a newline in a filter value is removed; 21 values → 20; unknown filter key dropped; another user's personal saved search dropped; another project's saved search dropped.
  - `TestRenderAssistantPrompt` golden.
- [ ] **Step 2: Run them to see them fail:** `loom job run -d "assistant service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "Assistant|Preamble" -race'`. Expected: FAIL.
- [ ] **Step 3: Implement** per the Interfaces and rules. Embed the template like `agent_prompt.go` (`//go:embed`, `text/template`).
- [ ] **Step 4: Run them to see them pass**; coverage for the new files ≥80%. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant.go api/internal/service/assistant_hub.go api/internal/service/assistant_preamble.go api/internal/service/assistant_prompt.go api/internal/service/assistant_prompt.tmpl api/internal/service/assistant_test.go api/internal/service/assistant_preamble_test.go api/internal/service/assistant_prompt_test.go api/internal/service/testdata/assistant_prompt.golden api/internal/model/errors.go
git commit -m "Add the assistant service: send, page context, consumer and sweep" -- api/internal/service/assistant.go api/internal/service/assistant_hub.go api/internal/service/assistant_preamble.go api/internal/service/assistant_prompt.go api/internal/service/assistant_prompt.tmpl api/internal/service/assistant_test.go api/internal/service/assistant_preamble_test.go api/internal/service/assistant_prompt_test.go api/internal/service/testdata/assistant_prompt.golden api/internal/model/errors.go
```

---

### Task 9: Handler, routes, SSE, public settings, worker and startup wiring

**Files:**
- Create: `api/internal/handler/assistant.go`
- Modify: `api/cmd/server/main.go` (~285-314 config/service, ~393-399 settings handler, admin and authenticated route groups, after the server starts: `ResumeConsumers`), `api/cmd/worker/main.go:323-341` (beside `loom.sync`), `api/internal/handler/system_setting.go` (`GetPublic`), `api/internal/service/system_setting.go` (`Set` hook), `api/internal/handler/paths.go`
- Test: `api/internal/handler/assistant_test.go`, `api/internal/handler/system_setting_test.go` (public flag), `api/internal/service/system_setting_test.go` (hook)

**Interfaces:**
- Consumes: Task 8's `AssistantService`.
- Produces routes, all inside the authenticated group with `middleware.RequireAdmin`:

| Method & path | Handler | Body / result |
|---|---|---|
| `GET /api/v1/assistant/status` | `Status` | `AssistantStatusView` |
| `GET /api/v1/assistant/conversation?before=<uuid>&limit=<n≤100, default 50>` | `Conversation` | `AssistantConversationView` |
| `POST /api/v1/assistant/conversation/messages` | `Send` | `{text, context?}` → 201 `AssistantMessage` |
| `GET /api/v1/assistant/conversation/stream?after=<seq>` | `Stream` | SSE `id/event/data` per `assistant.Event`, `: ping` every 15 s |
| `POST /api/v1/assistant/conversation/approvals/{approvalId}` | `Answer` | `{allow, for_chat}` → 204 |
| `DELETE /api/v1/assistant/conversation` | `NewChat` | 204 |

  - `func NewAssistantHandler(svc *service.AssistantService, heartbeat time.Duration) *AssistantHandler`
  - `SystemSettingHandler.SetAssistantAvailable(fn func(ctx context.Context) bool)`; `GetPublic` adds `"assistant_available": fn(ctx)` (false when fn is nil).
  - `SystemSettingService.SetOnChange(fn func(ctx context.Context, key string, value json.RawMessage))`, called after a successful `Set`; main wires it so `assistant_enabled` = `false` calls `assistantService.StopAll` in a background goroutine with a 30 s timeout.
  - Worker: `scheduler.Add(workers.PeriodicTask{Name: "assistant.sweep", Interval: 60 * time.Second, Fn: assistantService.Sweep})` when `LoadAssistant` returns non-nil (worker deps: `Repo`, `Runner`, `Settings`, `KeyRevoker`).
  - Server: `assistantCfg, err := config.LoadAssistant(os.Getenv, os.ReadFile)` (fatal on error); set `Runner: assistant.NewClient(...)` only when non-nil; after the listener is up, `go assistantService.ResumeConsumers(ctx)` (log errors).

- [ ] **Step 1: Write the failing tests** (`assistant_test.go` builds the real service over Task 8's fakes, routes through chi with an auth-info middleware like `agent_session_test.go`'s `serve`):
  - `TestAssistantHandler_AdminOnly`: a `RoleUser` → 403 on every route (route group wired with `middleware.RequireAdmin` in the test router).
  - `TestAssistantHandler_Unavailable` → 409 `assistant_unavailable`.
  - `TestAssistantHandler_SendAndConversation`: 201, then `GET conversation` lists the user message.
  - `TestAssistantHandler_TurnInFlight` (Review Focus 3) → 409 `assistant_turn_in_flight`.
  - `TestAssistantHandler_ApprovalGone` (Review Focus 4) → 409 `assistant_approval_gone`.
  - `TestAssistantHandler_SendValidation`: empty text, >16 KiB, bad JSON → 400.
  - `TestAssistantHandler_StreamBacklogAndLive`: `after=k` receives the hub's backlog then a live event, frames `id: <seq>` / `event: <type>`.
  - `TestAssistantHandler_StreamHeartbeatAndDeadline` (Review Focus 2): heartbeat 20 ms, served by an `http.Server{WriteTimeout: 100ms}`, still receiving `: ping` after 300 ms.
  - `TestAssistantHandler_RunnerUnreachable` → 503 `assistant_runner_unreachable`.
  - `TestSystemSettingHandler_PublicAssistantAvailable`: fn true → `assistant_available: true`; nil fn → false.
  - `TestSystemSettingService_OnChange`: `Set("assistant_enabled", false)` calls the hook with that key and value.
- [ ] **Step 2: Run them to see them fail:** `loom job run -d "assistant handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ -run "Assistant|SystemSetting" -race'`. Expected: FAIL.
- [ ] **Step 3: Implement** the handler (error mapping like `handleAgentSessionError`, `writeErrorKeyed` for the error keys above; the stream handler clears its write deadline, sets the four SSE headers `search.go` sets, selects on `r.Context().Done()`), routes, settings hook, public flag, worker task and startup.
- [ ] **Step 4: Run them to see them pass**, then the whole API suite: `loom job run -d "api tests" -- nix develop -c make test-api`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add api/internal/handler/assistant.go api/internal/handler/assistant_test.go api/internal/handler/paths.go api/internal/handler/system_setting.go api/internal/handler/system_setting_test.go api/internal/service/system_setting.go api/internal/service/system_setting_test.go api/cmd/server/main.go api/cmd/worker/main.go
git commit -m "Expose the assistant API, stream and sweep" -- api/internal/handler/assistant.go api/internal/handler/assistant_test.go api/internal/handler/paths.go api/internal/handler/system_setting.go api/internal/handler/system_setting_test.go api/internal/service/system_setting.go api/internal/service/system_setting_test.go api/cmd/server/main.go api/cmd/worker/main.go
```

---

### Task 10: Frontend data layer — types, SSE parser, page context, transcript reducer, hooks

**Files:**
- Create: `web/src/api/assistantTypes.ts`, `web/src/api/assistant.ts`, `web/src/utils/sseParser.ts`, `web/src/utils/assistantContext.ts`, `web/src/utils/assistantTranscript.ts`, `web/src/contexts/AssistantContext.tsx`, `web/src/hooks/useAssistant.ts`
- Test: `web/src/utils/sseParser.test.ts`, `assistantContext.test.ts`, `assistantTranscript.test.ts`

**Interfaces:**
- Produces:
  - `assistantTypes.ts`: TS mirrors of `assistant.Event`, `AssistantMessage`, `AssistantConversationView`, `AssistantStatusView`, `AssistantPageContext` (field names exactly the JSON tags above). No imports from `@/api/client`.
  - `sseParser.ts`: `export function createSSEParser(onEvent: (e: { id?: string; event: string; data: string }) => void): (chunk: string) => void` (handles frames split across chunks, multi-line `data:`, `:` comments, CRLF).
  - `assistantContext.ts`:
    - `export function pageContextFromLocation(pathname: string, search: string, extras: { savedSearchId?: string | null }): AssistantPageContext | null`: matches `/:namespace/projects/:projectKey(/…)`; sub-routes from `ProjectDetailPage.tsx:84-98`: `''` → `overview`, `items` → `items` or `board` when `view=board`, `items/:n` → `item`, `milestones` / `milestones/:id`, `queues` / `queues/:id` / `queues/:id/items` → `queue`, `settings` → `settings`, anything else → `other`; filters from `type status priority assignee milestone repositories hierarchy` (comma-split), `q`, `sort`, `order`, `view`; `path` = pathname. Non-project pages → `{ namespace?, page: 'other', path }`; `/user/*`, `/preferences/*`, `/admin/*` → `{ page: 'other', path }`.
    - `export function contextLabel(pc: AssistantPageContext | null): string | null`: `TF-141 · <namespace>`, `TF board`, `TF items`, `TF · milestone`, `TF · queue`, `TF settings`, `TF`; null for `other` without a project.
  - `assistantTranscript.ts`:

```ts
export interface TranscriptItem { key: string; role: 'user'|'assistant'|'tool'|'approval'|'error'; text?: string; tool?: string; summary?: string; isError?: boolean; approvalId?: string; outcome?: string; code?: string; pending?: boolean }
export interface TranscriptState { items: TranscriptItem[]; partial: string; turnInFlight: boolean; lastSeq: number }
export function transcriptFromView(v: AssistantConversationView): TranscriptState
export function applyAssistantEvent(s: TranscriptState, e: AssistantEvent): TranscriptState // ignores e.seq <= s.lastSeq
export function addOptimisticUser(s: TranscriptState, text: string): TranscriptState
```

  - `assistant.ts`: `getAssistantStatus()`, `getAssistantConversation(before?)`, `sendAssistantMessage(text, context)`, `answerAssistantApproval(id, allow, forChat)`, `newAssistantChat()`, `streamAssistantEvents(after: number, onEvent: (e: AssistantEvent) => void, signal: AbortSignal): Promise<void>` (fetch with `Authorization: Bearer ${getToken()}` and `Accept: text/event-stream`, reader → `createSSEParser`).
  - `AssistantContext.tsx`: `AssistantProvider`; `useAssistantPanel(): { open: boolean; setOpen(v: boolean): void; toggle(): void; available: boolean; extras: { savedSearchId?: string | null } }`; `useAssistantPageExtras(extras: { savedSearchId?: string | null }): void` (sets on mount and change, clears on unmount). `open` persists as user preference `assistant_open` via `usePreference`/`useSetPreference`; `available` = `user?.global_role === 'admin' && publicSettings.assistant_available === true`.
  - `useAssistant.ts`: `useAssistantStatus(enabled)` (key `['assistant','status']`, `retry: false`), `useAssistantConversation(open)` (holds `TranscriptState`: loads the view, then while `open` runs `streamAssistantEvents(lastSeq)` and reconnects after 2 s on drop), `useSendAssistantMessage()`, `useAnswerAssistantApproval()`, `useNewAssistantChat()`.

- [ ] **Step 1: Write the failing tests:**
  - `sseParser.test.ts`: a frame split mid-line across three chunks yields one event; `: ping` yields nothing; two frames in one chunk yield two; `id:` is captured; CRLF works.
  - `assistantContext.test.ts`: `/acme/projects/TF/items/141` → `{namespace:'acme', project_key:'TF', page:'item', item_number:141, path}` and label `TF-141 · acme`; `/acme/projects/TF/items?view=board&status=open,done` → `page:'board'`, `filters.status = ['open','done']`, `filters.view=['board']`; `items` with `extras.savedSearchId` → `saved_search_id` set; `/acme/projects/TF/milestones/<uuid>` → `milestone`; `/acme/projects/TF/queues/<uuid>/items` → `queue`; `/admin/integrations` → `{page:'other', path}` and label null.
  - `assistantTranscript.test.ts`: deltas accumulate in `partial`, `text_done` moves it into an assistant item and clears `partial`; `tool_finished` adds a tool item; `approval_requested` adds a pending approval item and `approval_resolved` sets its outcome; `turn_done` clears `turnInFlight`; an event with `seq <= lastSeq` is ignored; `addOptimisticUser` sets `turnInFlight`.
- [ ] **Step 2: Run them to see them fail:** `loom job run -d "web unit tests" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/sseParser.test.ts src/utils/assistantContext.test.ts src/utils/assistantTranscript.test.ts'`. Expected: FAIL.
- [ ] **Step 3: Implement** all files per the Interfaces.
- [ ] **Step 4: Run them to see them pass**, and `loom job run -d "web typecheck" -- nix develop -c sh -c 'cd web && npm run typecheck'`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add web/src/api/assistantTypes.ts web/src/api/assistant.ts web/src/utils/sseParser.ts web/src/utils/sseParser.test.ts web/src/utils/assistantContext.ts web/src/utils/assistantContext.test.ts web/src/utils/assistantTranscript.ts web/src/utils/assistantTranscript.test.ts web/src/contexts/AssistantContext.tsx web/src/hooks/useAssistant.ts
git commit -m "Add the assistant panel's data layer" -- web/src/api/assistantTypes.ts web/src/api/assistant.ts web/src/utils/sseParser.ts web/src/utils/sseParser.test.ts web/src/utils/assistantContext.ts web/src/utils/assistantContext.test.ts web/src/utils/assistantTranscript.ts web/src/utils/assistantTranscript.test.ts web/src/contexts/AssistantContext.tsx web/src/hooks/useAssistant.ts
```

---

### Task 11: The panel, the ✦ button, the shortcut and the Integrations card

**Files:**
- Create: `web/src/components/assistant/AssistantPanel.tsx`, `AssistantMessageList.tsx`, `ToolCard.tsx`, `ApprovalCard.tsx`, `ContextChip.tsx`, `AssistantInput.tsx`, `AssistantCard.tsx`
- Modify: `web/src/components/AppShell.tsx` (provider, button after the Inbox button ~line 234, shortcut beside line 148-151, wrap lines 366-369), `web/src/components/KeyboardShortcutsModal.tsx` (General category ~94-95), `web/src/pages/WorkItemListPage.tsx` (`useAssistantPageExtras({ savedSearchId: activeSearchId })` near line 219), `web/src/pages/SystemIntegrationsPage.tsx:269` (`<AssistantCard />` after `<LoomCard />`), `web/src/i18n/*.json` (all nine), `web/src/i18n/i18n.test.ts` (`SAME_VALUE_ALLOWED` only if needed)

**Interfaces:**
- Consumes: Task 10's hooks, context and helpers; `Toggle` (`components/ui/Toggle.tsx`), `Badge`, `Spinner`, `react-markdown` + `remark-gfm`, `useSetSystemSetting`, lucide `Sparkles`.

Behaviour:
- **AppShell:** wrap the content in `<AssistantProvider>`; replace `<main className="flex-1"><Outlet/></main>` with `<div className="flex flex-1 min-w-0"><main className="flex-1 min-w-0"><Outlet/></main>{available && open && <AssistantPanel/>}</div>`. The ✦ button (`Sparkles`, `aria-label={t('assistant.open')}`, `aria-pressed={open}`) renders only when `available`. Shortcut `useKeyboardShortcut({ key: '.', ctrlKey: true }, toggle, available)`; listed in the modal as `['Ctrl', '.']` with `shortcuts.general.toggleAssistant`.
- **AssistantPanel:** `aside` with `aria-label={t('assistant.title')}`; at `lg` and up it is a 420 px column, `sticky top-0` with height `calc(100vh - 3.5rem)` so it stays in view while the page scrolls; below `lg` it is `fixed right-0 top-14 bottom-0 z-40 w-full sm:w-[420px] shadow-xl`. Header: `✦ {t('assistant.title')}`, New chat button (`t('assistant.newChat')`, confirm only when the transcript is non-empty and a turn is in flight), close ×. Body: `AssistantMessageList`, auto-scrolled to the bottom on new content unless the user scrolled up. Footer: `ContextChip` + `AssistantInput`.
- **States** (from `useAssistantStatus`): not signed in → an inline notice `t('assistant.notSignedIn')` with the command `docker compose exec assistant claude auth login` in a `<code>`; runner unreachable → `t('assistant.unreachable')` with Retry; `error` transcript items render `t('assistant.errors.<code>')` (`not_signed_in`, `usage_limit`, `claude_crashed`, `mcp_unavailable`, `turn_failed`) with Retry re-sending the last user message.
- **AssistantMessageList:** user bubbles right (`bg-indigo-600 text-white`), assistant bubbles left rendered with `ReactMarkdown` + `remarkGfm`, where `a` elements whose `href` is same-origin call `navigate(pathname+search)` instead of following the link (others open in a new tab with `rel="noopener noreferrer"`); `partial` renders as a streaming assistant bubble; `ToolCard` one line `✓ {summary || tool}` (✗ and red text when `isError`); `ApprovalCard` shows `summary`, buttons Approve / Deny / `t('assistant.approveAll')` while pending, collapses to `t('assistant.outcome.<outcome>')` once resolved; a 409 `assistant_approval_gone` refetches the conversation instead of showing an error.
- **ContextChip:** `📍 {contextLabel(pc)}` with × that drops the context for the next message only; hidden when the label is null.
- **AssistantInput:** textarea; Enter sends, Shift+Enter newline; disabled while `turnInFlight` (placeholder `t('assistant.thinking')`); a 409 `assistant_turn_in_flight` keeps it disabled and refetches.
- **AssistantCard:** heading `t('assistant.cardTitle')`, description; not configured (`status.configured` false) → `t('assistant.notConfigured')`; otherwise a `Toggle` bound to `assistant_enabled` via `useSetSystemSetting`, badges for runner reachable/unreachable and Claude Code signed in/not (with the command when not), version.
- **i18n keys** (flat, in all nine files): `assistant.title`, `assistant.open`, `assistant.newChat`, `assistant.close`, `assistant.placeholder`, `assistant.thinking`, `assistant.send`, `assistant.approve`, `assistant.deny`, `assistant.approveAll`, `assistant.outcome.allowed`, `assistant.outcome.denied`, `assistant.outcome.timed_out`, `assistant.outcome.cancelled`, `assistant.context.remove`, `assistant.notSignedIn`, `assistant.unreachable`, `assistant.retry`, `assistant.errors.not_signed_in`, `assistant.errors.usage_limit`, `assistant.errors.claude_crashed`, `assistant.errors.mcp_unavailable`, `assistant.errors.turn_failed`, `assistant.cardTitle`, `assistant.cardDescription`, `assistant.notConfigured`, `assistant.enabled`, `assistant.runnerReachable`, `assistant.runnerUnreachable`, `assistant.signedIn`, `assistant.signedOut`, `assistant.version`, `assistant.newChatConfirm`, `shortcuts.general.toggleAssistant`, `errors.assistant_unavailable`, `errors.assistant_turn_in_flight`, `errors.assistant_approval_gone`, `errors.assistant_runner_unreachable`.

- [ ] **Step 1: Run the i18n test to see it pass before adding keys** (baseline): `loom job run -d "i18n test" -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`. Expected: PASS.
- [ ] **Step 2: Add the keys to `en.json`, then run the i18n test** to see it fail for the eight other locales. Expected: FAIL (missing keys).
- [ ] **Step 3: Translate into the eight locales** (and `SAME_VALUE_ALLOWED` for any value that must equal English, e.g. a product name); run the i18n test. Expected: PASS.
- [ ] **Step 4: Implement the components and the AppShell, shortcut, list-page and Integrations edits.**
- [ ] **Step 5: Verify:** `loom job run -d "web test+lint+build" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run && npx vite build'`. Expected: PASS. Then run the app on the worktree stack (`make dev` with the `assistant` profile up and signed in), open the panel as admin on an item page, ask "what is this item about?", ask "close this", approve, and confirm the item is closed; check the layout at 1440×900 and at 900 px wide (overlay).
- [ ] **Step 6: Commit**

```bash
git add web/src/components/assistant web/src/components/AppShell.tsx web/src/components/KeyboardShortcutsModal.tsx web/src/pages/WorkItemListPage.tsx web/src/pages/SystemIntegrationsPage.tsx web/src/i18n
git commit -m "Add the assistant panel, its button and shortcut, and the Integrations card" -- web/src/components/assistant web/src/components/AppShell.tsx web/src/components/KeyboardShortcutsModal.tsx web/src/pages/WorkItemListPage.tsx web/src/pages/SystemIntegrationsPage.tsx web/src/i18n
```

---

### Task 12: E2E — runner stub and the assistant spec

**Files:**
- Create: `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts`, `test/e2e/tests/admin/assistant.spec.ts`
- Modify: `docker-compose.e2e.yml` (new `assistant-stub` service; `api` and `worker` env and `depends_on`; `playwright` env)

**Interfaces:**
- Produces the stub (plain `node:http`, no deps, `PORT` default 7431, `ASSISTANT_TOKEN` default `e2e-assistant-token`, `WEAVER_URL`): implements Task 4's runner API with a fixed epoch `stub-epoch`.
  - Turn script: emit `session{session_id:"stub-session-1"}`, `text_delta "Looking"`, `tool_started`/`tool_finished{tool:"get_work_item"}`; then call `GET ${WEAVER_URL}/api/v1/auth/me` with the turn's `weaver_api_key` (the first turn's key, remembered per user) and record the email. If the text (after the preamble) contains `close`: emit `approval_requested{approval_id:"ap-<n>", tool:"update_work_item", summary:"update_work_item: status → Done"}` and wait; allow → `approval_resolved{outcome:"allowed"}`, `text_done "Done, closed it."`; deny → `approval_resolved{outcome:"denied"}`, `text_done "OK, left it."`. Otherwise `text_done "Stub reply."`. Then `turn_done`.
  - `GET /health`; `GET /__stub/turns` → `[{user_id, text, system_prompt, namespace, resume_session_id, key_email}]`; `POST /__stub/reset`.
- Produces `test/e2e/lib/assistant.ts`: `ASSISTANT_STUB_URL`, `stubTurns(request): Promise<StubTurn[]>`, `resetStub(request)`, `setAssistantEnabled(request, adminToken, on: boolean)`.
- E2E compose: `assistant-stub` (image `node:22-alpine`, volume `./test/e2e/stubs/assistant:/stub:ro`, env `PORT: "7431"`, `ASSISTANT_TOKEN: "e2e-assistant-token"`, `WEAVER_URL: "http://api:8080"`, healthcheck on `/health`); `api` and `worker` get `ASSISTANT_URL: "http://assistant-stub:7431"`, `ASSISTANT_TOKEN: "e2e-assistant-token"`; `api` `depends_on` it healthy; `playwright` gets `ASSISTANT_STUB_URL`.

- [ ] **Step 1: Write the spec** `tests/admin/assistant.spec.ts` (admin storageState as in `tests/admin/loom.spec.ts:7-17`; `afterAll` sets the setting back to false):
  - `the admin turns the assistant on and sees Claude Code signed in`: Integrations page → toggle on → "signed in" badge and version `stub`.
  - `chat on a work item: the agent gets the page and acts as the admin after approval`: create a project and item via `test/e2e/lib/api.ts`; open `/d/projects/<KEY>/items/<n>`; click ✦; the chip reads `<KEY>-<n> · d`; send `close this`; the approval card shows `update_work_item: status → Done`; Approve; `Done, closed it.` appears; `stubTurns` shows `text` starting with `[Weaver page context` and containing `<KEY>-<n>`, the user's text not in the transcript's preamble, and `key_email` equal to the admin's email; reload → the transcript is still there and the panel is still open.
  - `New chat clears the conversation`: after a message, New chat → empty transcript; the next stub turn has an empty `resume_session_id`.
  - `a non-admin never sees the assistant`: `createLoggedInUser` + new context → no ✦ button; `GET /api/v1/assistant/status` with their token → 403.
- [ ] **Step 2: Run it to see it fail:** `loom job run -d "e2e assistant spec" --lock port:e2e -- nix develop -c make test-e2e` (or the targeted dev-server flow in `docs/claude/e2e-dev-server.md` for iteration). Expected: FAIL (no stub service yet).
- [ ] **Step 3: Implement the stub, the helper and the compose wiring.**
- [ ] **Step 4: Run the full E2E suite** (same command). Expected: PASS, including the existing loom specs.
- [ ] **Step 5: Commit**

```bash
git add test/e2e/stubs/assistant test/e2e/lib/assistant.ts test/e2e/tests/admin/assistant.spec.ts docker-compose.e2e.yml
git commit -m "Cover the assistant panel end to end against a runner stub" -- test/e2e/stubs/assistant test/e2e/lib/assistant.ts test/e2e/tests/admin/assistant.spec.ts docker-compose.e2e.yml
```

---

### Task 13: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md` (new `### AI assistant` section after `### Loom agent sessions`), `README.md` (feature line and setup pointer, as the loom entry does), `MANUAL_INSTALL.md` (setup section beside loom's), `api/CLAUDE.md` (one rule, below)

- [ ] **Step 1: Write the ARCHITECTURE section** (facts only, ≤ 25 lines): the `assistant` container and runner (`api/cmd/assistant`, `api/internal/assistant/runner`), the event set and that only the runner parses Claude's `stream-json`, the approval path (`--permission-prompt-tool` → `assistant mcp-approve` → runner socket → panel), the API's consumer/hub/sweep, `assistant_conversations`/`assistant_messages`, the admin-only gate and `ASSISTANT_*`/`assistant_enabled`, and the preamble.
- [ ] **Step 2: README and MANUAL_INSTALL setup:** `COMPOSE_PROFILES=assistant`, `ASSISTANT_URL`/`ASSISTANT_TOKEN` in `.env`, sign in with `docker compose exec assistant claude auth login` or `CLAUDE_CODE_OAUTH_TOKEN`, turn it on in Integrations; the note that subscription sign-in is for the admin's own use and the panel is admin-only.
- [ ] **Step 3: `api/CLAUDE.md` rule** (rule shape per root `CLAUDE.md`): **Parse Claude Code's `stream-json` only in `api/internal/assistant/runner`, and change `assistant.Event` together with `web/src/api/assistantTypes.ts` and `test/e2e/stubs/assistant/server.mjs`.** The API and the panel depend on Weaver's event set, not Claude's. **Convention**: a Claude Code upgrade that breaks the panel at runtime.
- [ ] **Step 4: Verify:** `loom job run -d "docs lint" -- nix develop -c make lint-docs`. Expected: PASS (paths and names resolve; budgets hold).
- [ ] **Step 5: Commit**

```bash
git add docs/ARCHITECTURE.md README.md MANUAL_INSTALL.md api/CLAUDE.md
git commit -m "Document the AI assistant" -- docs/ARCHITECTURE.md README.md MANUAL_INSTALL.md api/CLAUDE.md
```

---

### Final verification

- [ ] `loom job run -d "full test" -- nix develop -c make test` → PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).
- [ ] `loom job run -d "e2e" -- nix develop -c make test-e2e` → PASS.
- [ ] Manual run against the real `assistant` container (signed in to the owner's subscription): read-only question on a board page answers from the board's filters; a change asks first; Deny leaves the item unchanged; Approve all skips later cards until idle stop; the API restarted mid-reply → the reply continues after reload.
