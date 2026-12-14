# Server activity log — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store one entry for every API call and every action Weaver takes on its own, and show them on a system Logs page and a namespace Logs tab.

**Architecture:** Capture sites call a non-blocking `Record`. A per-process pipeline (`api/internal/serverlog`) buffers entries, a background resolver fills in session, item and namespace, and a `LogSink` takes each batch: a NATS sink when `NATS_URL` is set (the worker consumes the stream and batch-inserts), the Postgres repository directly when it isn't. Retention is a setting plus a trim both processes can run. Two read endpoints (system, namespace) feed one shared React view.

**Tech Stack:** Go 1.x, chi, `database/sql` + `lib/pq`, NATS JetStream (`nats.go` v1.49.0, the legacy `nc.JetStream()` API the repo already uses), Prometheus, zerolog; React 19, TanStack Query, i18next, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-13-server-activity-log-design.md`. Read it before any task; the plan argues from it and does not repeat its reasons.

## Global Constraints

- Every commit message starts with `[ADEVT-940]`. No `Co-Authored-By` trailer.
- Stage by path (`git add <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- Edit only under this worktree's root; never the main checkout.
- A task may change files outside its **Files** list when a signature it changes breaks them: fix the callers and the other tests' assertions the compiler or the suite names, and say so in the report.
- Run heavy commands (anything that compiles or tests) through loom, in the foreground, with the toolchain from `nix develop -c` (mise isn't installed here): `loom job run --mem 3 -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -race -run <Name>'`. Whole suites: `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`. The plan's `Run:` lines give the inner command only.
- Layering stays `handler → service → repository`. An interface is declared in the package that consumes it. Dependencies arrive through constructors or `Deps` structs, or a `Set…` setter where the type already uses one. No package-level state.
- **Nothing on a request path or inside a task may wait on the log.** `Record` is a non-blocking channel send. No capture site queries the database to build an entry: it passes the IDs it already holds, and the resolver looks up the rest.
- **No body, header other than `User-Agent`, query string or unlisted path parameter value ever enters an entry.**
- **An entry has `NamespaceSlug` set if and only if `NamespaceID` is set.** When the namespace cannot be established the entry has neither.
- Every recorder field is optional at a capture site: a nil recorder records nothing. Existing tests that build a service without one keep passing unchanged.
- Times are UTC. IDs of entries are UUIDv7 (`uuid.Must(uuid.NewV7())`).
- Prometheus label values come from fixed sets only.
- Wrap returned errors with context (`fmt.Errorf("writing server log batch: %w", err)`); log through `log.Ctx(ctx)` or an injected `zerolog.Logger`.
- Run every new or changed SQL statement through `scripts/pg-scratch.sh <file.sql>` with `PREPARE` before committing it (`docs/claude/checking-sql-against-postgres.md`).
- Web: every new string in `web/src/i18n/en.json` and in `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh`, translated (the i18n suite rejects a value equal to the English one, so "Logs" needs a real word in each). Unit tests cover pure modules only; a module a test imports must not import `@/api/client` (type-only imports are fine). No native `title` tooltips, no toasts for success, no `Modal` over a `Modal`.
- Exact values from the spec: default retention 30 days and 1024 MB; bounds 1–3650 days and 16–1,048,576 MB; queue cap 256 MB and 24 h; retention task every 5 minutes; auto-refresh every 5 seconds; string caps path 512, user agent 256, other strings 255.

## Review Focus

1. **A path or user agent that is not valid UTF-8, or holds a NUL byte** (scanners send both). Postgres rejects such text, and one bad string would fail the whole batch insert. Expected: the entry is stored with the bytes replaced, and its batch succeeds. Tests: Task 1 (`Normalize`), Task 2 (`TestDB_ServerLog_WriteOddStrings`).
2. **One entry Postgres will not take, inside a batch of good ones.** Expected: the good ones are written, the bad one is dropped and counted, and the consumer does not loop on the batch forever. Test: Task 5 (`TestConsumer_PoisonEntryDoesNotBlockBatch`).
3. **Entries that arrive late or twice** (worker lag, redelivery, two processes). Expected: a redelivered entry is stored once, and the list orders by the capture-time ID, so a late write appears at its own time, not on top. Tests: Task 2 (`TestDB_ServerLog_WriteTwiceStoresOnce`), Task 11 (`TestDB_ServerLog_ListOrdersByID`).
4. **A namespace renamed or deleted after its entries were written.** Expected: the namespace endpoint filters by namespace ID, so a rename loses nothing; a deleted namespace's entries stay visible to system admins only. Test: Task 11 (`TestServerLogService_ListNamespace_FiltersByIDNotStoredSlug`).
5. **The size limit lowered far below the current size.** Expected: each run deletes bounded batches, stops at its time budget, and carries on next run, never one giant delete. Test: Task 10b (`TestServerLogTrimmer_StopsAtBudgetAndResumes`).

---

## File map

| File | Responsibility |
|---|---|
| `api/internal/model/server_log.go` | `ServerLogEntry`, its constants, `Normalize`, the filter, page and stats types, the retention setting |
| `api/internal/config/server_log.go` | `LoadServerLog`: the three env vars |
| `api/internal/database/migrations/000100_create_server_logs.{up,down}.sql` | The table and its indexes |
| `api/internal/repository/server_log.go` | Batch write, list, get, stats, trim deletes |
| `api/internal/repository/server_log_lookup.go` | The resolver's five batched lookups |
| `api/internal/serverlog/sink.go` | `LogSink` |
| `api/internal/serverlog/pipeline.go` | `Pipeline`: `Record`, the batching loop, drops |
| `api/internal/serverlog/resolver.go` | `Resolver`: fills session, item, namespace, email; caches |
| `api/internal/serverlog/nats.go` | The log stream, `NATSSink`, `Consumer`, `Pending` |
| `api/internal/serverlog/drops.go` | `DropReporter` for the worker |
| `api/internal/metrics/metrics.go` | `ServerLogDroppedTotal` |
| `api/internal/middleware/activity.go` | Request entry: holder, safe path parameters, skip list |
| `api/internal/middleware/logging.go`, `auth.go` | Record after the handler; fill the holder |
| `api/internal/workers/dispatcher.go`, `scheduler.go` | One entry per delivery and per run |
| `api/internal/service/server_log_recorder.go` | `ActivityRecorder`, `recordActivity`, entry helpers |
| `api/internal/service/server_log_retention.go` | `ServerLogRetentionReader`, `ServerLogTrimmer` |
| `api/internal/service/server_log.go` | `ServerLogService`: access rules for the read endpoints |
| `api/internal/handler/server_log.go` | The five read handlers and the filter parser |
| `api/cmd/server/main.go`, `api/cmd/worker/main.go` | Wiring |
| `web/src/api/serverLogs.ts`, `web/src/hooks/useServerLogs.ts`, `web/src/utils/serverLogs.ts` | Client, hooks, pure URL and format helpers |
| `web/src/components/logs/*`, `web/src/pages/SystemLogsPage.tsx` | The shared view, the retention card, the system page |
| `test/e2e/tests/admin/server-logs.spec.ts`, `test/e2e/tests/projects/namespace-logs.spec.ts` | E2E |

---

### Task 1: The entry model and the env config

**Files:**
- Create: `api/internal/model/server_log.go`, `api/internal/model/server_log_test.go`
- Create: `api/internal/config/server_log.go`, `api/internal/config/server_log_test.go`

**Interfaces:**
- Produces (all in package `model`):

```go
const (
	ServerLogKindAPI, ServerLogKindAction, ServerLogKindTask = "api", "action", "task"
	ServerLogSourceAPI, ServerLogSourceWorker               = "api", "worker"
	ServerLogOutcomeOK, ServerLogOutcomeError               = "ok", "error"

	ServerLogTriggerRequest     = "request"
	ServerLogTriggerTransition  = "transition"
	ServerLogTriggerQueuedStart = "queued_start"
	ServerLogTriggerSchedule    = "schedule"
	ServerLogTriggerEvent       = "event"
	ServerLogTriggerStartup     = "startup"

	ServerLogActorUser         = "user"
	ServerLogActorAPIKey       = "api_key"
	ServerLogActorSystemKey    = "system_key"
	ServerLogActorAgentSession = "agent_session"
	ServerLogActorAssistant    = "assistant"
	ServerLogActorSystem       = "system"
	ServerLogActorAnonymous    = "anonymous"

	DefaultServerLogPageLimit = 50
	MaxServerLogPageLimit     = 200
)

type ServerLogEntry struct {
	ID             uuid.UUID      `json:"id"`
	Time           time.Time      `json:"time"`
	Kind           string         `json:"kind"`
	Source         string         `json:"source"`
	Name           string         `json:"name"`
	Trigger        string         `json:"trigger,omitempty"`
	Outcome        string         `json:"outcome"`
	ErrorKey       string         `json:"error_key,omitempty"`
	DurationMS     int64          `json:"duration_ms"`
	RequestID      string         `json:"request_id,omitempty"`
	Method         string         `json:"method,omitempty"`
	Path           string         `json:"path,omitempty"`
	Status         int            `json:"status,omitempty"`
	RemoteAddr     string         `json:"remote_addr,omitempty"`
	UserAgent      string         `json:"user_agent,omitempty"`
	Attempt        int            `json:"attempt,omitempty"`
	ActorType      string         `json:"actor_type"`
	UserID         *uuid.UUID     `json:"user_id,omitempty"`
	UserEmail      string         `json:"user_email,omitempty"`
	KeyType        string         `json:"key_type,omitempty"`
	KeyID          *uuid.UUID     `json:"key_id,omitempty"`
	KeyName        string         `json:"key_name,omitempty"`
	NamespaceID    *uuid.UUID     `json:"namespace_id,omitempty"`
	NamespaceSlug  string         `json:"namespace_slug,omitempty"`
	ProjectID      *uuid.UUID     `json:"project_id,omitempty"`
	WorkItemID     *uuid.UUID     `json:"work_item_id,omitempty"`
	ItemDisplayID  string         `json:"item_display_id,omitempty"`
	SessionID      *uuid.UUID     `json:"session_id,omitempty"`
	ConversationID *uuid.UUID     `json:"conversation_id,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	SizeBytes      int            `json:"size_bytes,omitempty"`
}

// Normalize makes the entry safe to store: UTC time, valid UTF-8 with no NUL
// bytes, every string capped, oversized metadata replaced.
func (e *ServerLogEntry) Normalize()

type ServerLogFilter struct {
	From, To      *time.Time
	Kinds         []string
	ActorTypes    []string
	UserID, KeyID *uuid.UUID
	Method        string
	StatusClasses []int // 2, 3, 4, 5
	Q             string
	RequestID     string
	Item          string     // a display ID
	SessionID     *uuid.UUID // matches session_id or conversation_id
	Outcome       string
	NamespaceID   *uuid.UUID
	NoNamespace   bool
	Cursor        *uuid.UUID
	Limit         int
}

type ServerLogPage struct {
	Entries []ServerLogEntry
	HasMore bool
}

type ServerLogStats struct {
	TotalBytes int64      `json:"total_bytes"`
	Entries    int64      `json:"entries"`
	OldestAt   *time.Time `json:"oldest_at"`
	Pending    *int64     `json:"pending"` // nil without NATS
}

const SettingServerLogRetention = "server_log_retention"
const (
	MinServerLogAgeDays, MaxServerLogAgeDays = 1, 3650
	MinServerLogSizeMB, MaxServerLogSizeMB   = 16, 1048576
)

type ServerLogRetention struct {
	MaxAgeDays int `json:"max_age_days"`
	MaxSizeMB  int `json:"max_size_mb"`
}

func (s ServerLogRetention) Validate() error // wraps ErrValidation
func ParseServerLogRetention(raw json.RawMessage) (ServerLogRetention, error) // strict: both fields required, unknown fields refused
```

- Produces (package `config`):

```go
type ServerLog struct{ MaxAgeDays, MaxSizeMB, QueueMaxMB int }
func LoadServerLog(getenv func(string) string) ServerLog // SERVER_LOG_MAX_AGE_DAYS, SERVER_LOG_MAX_SIZE_MB, SERVER_LOG_QUEUE_MAX_MB
func (c ServerLog) Retention() model.ServerLogRetention
```

- [ ] **Step 1: Write the failing model tests** in `api/internal/model/server_log_test.go`:

```go
func TestServerLogEntry_Normalize_CapsAndCleans(t *testing.T) {
	e := ServerLogEntry{
		Time:      time.Date(2026, 12, 13, 14, 0, 0, 0, time.FixedZone("x", 7200)),
		Path:      "/a\x00b\xff" + strings.Repeat("p", 600),
		UserAgent: strings.Repeat("u", 300),
		Name:      strings.Repeat("n", 300),
		Metadata:  map[string]any{"big": strings.Repeat("m", 5000)},
	}
	e.Normalize()
	if e.Time.Location() != time.UTC { t.Errorf("time not UTC") }
	if !utf8.ValidString(e.Path) || strings.ContainsRune(e.Path, 0) { t.Errorf("path not cleaned: %q", e.Path[:8]) }
	if n := utf8.RuneCountInString(e.Path); n != 512 { t.Errorf("path runes = %d, want 512", n) }
	if n := len(e.UserAgent); n != 256 { t.Errorf("user agent = %d, want 256", n) }
	if n := len(e.Name); n != 255 { t.Errorf("name = %d, want 255", n) }
	if e.Metadata["truncated"] != true || len(e.Metadata) != 1 { t.Errorf("metadata = %v, want only truncated", e.Metadata) }
}

func TestServerLogEntry_JSONRoundTrip(t *testing.T)        // marshal, unmarshal, reflect.DeepEqual; nil pointers stay nil
func TestServerLogRetention_Validate(t *testing.T)         // table: {30,1024} ok; {0,1024}, {3651,1024}, {30,15}, {30,1048577} wrap ErrValidation
func TestParseServerLogRetention_Rejects(t *testing.T)     // `{}`, `{"max_age_days":30}`, an unknown field, `"x"`, a float
```

Metadata is "oversized" when its JSON encoding exceeds 4096 bytes; it is then replaced by `{"truncated": true}`.

- [ ] **Step 2: Run to see them fail.** Run: `cd api && go test ./internal/model/ -run 'ServerLog' -race`. Expected: compile failure, `undefined: ServerLogEntry`.
- [ ] **Step 3: Implement `api/internal/model/server_log.go`** as in Interfaces. Cap by runes, not bytes, after `strings.ToValidUTF8(s, "�")` and removing NULs. Model `ParseServerLogRetention` on `ParseIssueSyncSettings` (`api/internal/model/issue_sync_settings.go:68`).
- [ ] **Step 4: Write the failing config tests** in `api/internal/config/server_log_test.go`, modelled on `issue_sync_test.go`: `TestLoadServerLog_Defaults` (30, 1024, 256), `TestLoadServerLog_Overrides`, `TestLoadServerLog_InvalidKeepsDefaults` (`"abc"`, `"0"`, `"-5"`, and an age or size outside the model's bounds keep the default).
- [ ] **Step 5: Implement `api/internal/config/server_log.go`**, on the model of `LoadIssueSync` (`api/internal/config/issue_sync.go:34`).
- [ ] **Step 6: Run both packages.** Run: `cd api && go test ./internal/model/ ./internal/config/ -run 'ServerLog' -race`. Expected: PASS.
- [ ] **Step 7: Commit.** `git add api/internal/model/server_log.go api/internal/model/server_log_test.go api/internal/config/server_log.go api/internal/config/server_log_test.go && git commit -m "[ADEVT-940] Server log: the entry model and env config"`

---

### Task 2: The table and the write path

**Files:**
- Create: `api/internal/database/migrations/000100_create_server_logs.up.sql`, `…down.sql` (run `make migrate-new name=create_server_logs`; if the number it gives is not 000099, use what it gives everywhere)
- Create: `api/internal/repository/server_log.go`, `server_log_test.go`, `server_log_db_test.go`

**Interfaces:**
- Consumes: `model.ServerLogEntry`.
- Produces:

```go
type ServerLogRepository struct{ db *sql.DB }
func NewServerLogRepository(db *sql.DB) *ServerLogRepository

// Write inserts a batch. An entry whose ID is already stored is skipped.
// It sets each entry's size_bytes to the length of its JSON encoding.
func (r *ServerLogRepository) Write(ctx context.Context, entries []model.ServerLogEntry) error

func (r *ServerLogRepository) TotalBytes(ctx context.Context) (int64, error)

// DeleteOlderThan looks only at the oldest limit entries and deletes those
// logged before cutoff.
func (r *ServerLogRepository) DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (deleted int, err error)

// DeleteOldest deletes the oldest limit entries and returns their size.
func (r *ServerLogRepository) DeleteOldest(ctx context.Context, limit int) (deleted int, freedBytes int64, err error)
```

- [ ] **Step 1: Write the migration.** Table `server_logs`: `id UUID PRIMARY KEY`, `logged_at TIMESTAMPTZ NOT NULL`, `kind TEXT NOT NULL CHECK (kind IN ('api','action','task'))`, `source TEXT NOT NULL`, `name TEXT NOT NULL`, `trigger TEXT NOT NULL DEFAULT ''`, `outcome TEXT NOT NULL`, `error_key`, `request_id`, `method`, `path`, `remote_addr`, `user_agent`, `actor_type`, `user_email`, `key_type`, `key_name`, `namespace_slug`, `item_display_id` (all `TEXT NOT NULL DEFAULT ''`), `duration_ms BIGINT NOT NULL DEFAULT 0`, `status INTEGER NOT NULL DEFAULT 0`, `attempt INTEGER NOT NULL DEFAULT 0`, `user_id`, `key_id`, `namespace_id`, `project_id`, `work_item_id`, `session_id`, `conversation_id` (all nullable `UUID`, **no foreign keys**), `metadata JSONB`, `size_bytes INTEGER NOT NULL`. Lead with a `--` comment saying the table has no foreign keys so an entry outlives what it names. Indexes: `(namespace_id, id)`; `(request_id) WHERE request_id <> ''`; `(item_display_id, id) WHERE item_display_id <> ''`; `(session_id, id) WHERE session_id IS NOT NULL`; `(conversation_id, id) WHERE conversation_id IS NOT NULL`; `(key_id, id) WHERE key_id IS NOT NULL`. Down: `DROP TABLE server_logs;`. The entry's `time` is the column `logged_at`.
- [ ] **Step 2: Check the migration applies.** Run: `scripts/pg-scratch.sh`. Expected: `migrations applied: 99`.
- [ ] **Step 3: Write the failing DB tests** in `server_log_db_test.go` (header comment as in `agent_queued_start_db_test.go`; `db := dbtest.Migrated(t)`):

```go
func TestDB_ServerLog_WriteStoresEveryField(t *testing.T)   // one fully populated entry; read the row back column by column
func TestDB_ServerLog_WriteTwiceStoresOnce(t *testing.T)    // Write the same 3 entries twice: count(*) == 3, no error
func TestDB_ServerLog_WriteOddStrings(t *testing.T)         // an entry built from Normalize() of a path with \x00 and \xff, beside two plain ones: all 3 stored
func TestDB_ServerLog_WriteSetsSizeBytes(t *testing.T)      // size_bytes == len(json.Marshal(entry with SizeBytes 0)) for each row; TotalBytes == their sum
func TestDB_ServerLog_DeleteOlderThan(t *testing.T)         // 10 entries, 4 logged before cutoff: limit 100 deletes 4; limit 2 deletes 2 (only the oldest 2 are looked at)
func TestDB_ServerLog_DeleteOldest(t *testing.T)            // 10 entries: limit 3 deletes the 3 smallest IDs and returns their summed size_bytes
```

- [ ] **Step 4: Run to see them fail.** Run: `make test-db` (through loom, `--mem 3`). Expected: compile failure.
- [ ] **Step 5: Implement `server_log.go`.** `Write` sends the whole batch as **one** parameter, the JSON array of the entries (with `size_bytes` already set), and inserts with `INSERT INTO server_logs (…) SELECT … FROM jsonb_to_recordset($1::jsonb) AS x(id uuid, "time" timestamptz, kind text, …, metadata jsonb, size_bytes int) ON CONFLICT (id) DO NOTHING`, with `COALESCE(x.<text>, '')` for the text columns `omitempty` drops. This keeps nullable UUIDs out of `pq.Array`. An empty batch returns nil without a query. `DeleteOlderThan` uses this shape, so a table with nothing old costs one bounded scan:

```sql
DELETE FROM server_logs WHERE id IN (
  SELECT o.id FROM (SELECT id, logged_at FROM server_logs ORDER BY id LIMIT $2) o
  WHERE o.logged_at < $1)
```

`DeleteOldest`: `WITH gone AS (DELETE FROM server_logs WHERE id IN (SELECT id FROM server_logs ORDER BY id LIMIT $1) RETURNING size_bytes) SELECT count(*), COALESCE(sum(size_bytes), 0) FROM gone`.
- [ ] **Step 6: Pin the queries' text** in `server_log_test.go`, in the style of `TestIssueClaimDueQuery_Shape` (`github_issue_sync_test.go:28`): `TestServerLogWriteQuery_Shape` requires `jsonb_to_recordset`, `ON CONFLICT (id) DO NOTHING`; `TestServerLogDeleteOlderThanQuery_Shape` requires `ORDER BY id LIMIT $2`.
- [ ] **Step 7: Run every statement through Postgres.** Write the four statements as `PREPARE` lines in a scratch file outside the repo and run `scripts/pg-scratch.sh <file>`. Expected: exit 0.
- [ ] **Step 8: Run the tests.** Run: `make test-db`, then `cd api && go test ./internal/repository/ -run ServerLog -race`. Expected: PASS.
- [ ] **Step 9: Commit** the two migration files and three Go files: `[ADEVT-940] Server log: the table and batch write`.

---

### Task 3: The sink interface, the pipeline and the drop counter

**Files:**
- Create: `api/internal/serverlog/sink.go`, `pipeline.go`, `pipeline_test.go`
- Modify: `api/internal/metrics/metrics.go` (the `var` block and `init`), `api/internal/metrics/metrics_test.go`

**Interfaces:**
- Produces:

```go
package serverlog

// LogSink is where capture hands entries. Postgres and NATS implement it; a
// later destination is one more implementation.
type LogSink interface {
	Write(ctx context.Context, entries []model.ServerLogEntry) error
}

// EntryResolver fills in what capture left out. It must not return an error:
// what it cannot find stays empty.
type EntryResolver interface {
	Resolve(ctx context.Context, entries []model.ServerLogEntry)
}

const (
	DropBufferFull    = "buffer_full"
	DropPublishFailed = "publish_failed"
	DropWriteFailed   = "write_failed"
)

type Options struct {
	Source         string                              // model.ServerLogSourceAPI or …Worker
	Sink           LogSink
	Resolver       EntryResolver                       // nil: no lookups
	RequestID      func(context.Context) string        // nil: none
	OnDrop         func(reason string, n int)          // nil: drops are not counted
	SinkDropReason string                              // reason for a batch the sink refused; default DropWriteFailed
	BufferSize     int                                 // default 8192
	BatchSize      int                                 // default 500
	FlushInterval  time.Duration                       // default 1s
	WriteTimeout   time.Duration                       // default 5s, per attempt
	WriteAttempts  int                                 // default 3, 1s apart
	Now            func() time.Time                    // default time.Now
	Logger         zerolog.Logger
}

type Pipeline struct{ /* unexported */ }
func NewPipeline(o Options) *Pipeline
// Record never blocks. It sets ID, Time, Source and RequestID when empty,
// normalises the entry and queues it; a full buffer drops it.
func (p *Pipeline) Record(ctx context.Context, e model.ServerLogEntry)
// Run batches and writes until Shutdown; start it with go.
func (p *Pipeline) Run(ctx context.Context)
// Shutdown stops intake, writes what is queued and returns, or gives up when ctx ends.
func (p *Pipeline) Shutdown(ctx context.Context)
```

- Produces (package `metrics`): `ServerLogDroppedTotal *prometheus.CounterVec`, name `server_log_dropped_total` (so `weaver_server_log_dropped_total`), one label `reason`.

- [ ] **Step 1: Write the failing pipeline tests** with an in-file fake sink (`record` keeps batches; `block chan struct{}` makes `Write` hang; `fail error` makes it fail):

```go
func TestPipeline_RecordNeverBlocks(t *testing.T) {
	sink := &fakeSink{block: make(chan struct{})} // Write never returns
	var dropped atomic.Int64
	p := NewPipeline(Options{Source: "api", Sink: sink, BufferSize: 16,
		OnDrop: func(reason string, n int) { if reason == DropBufferFull { dropped.Add(int64(n)) } }})
	go p.Run(context.Background())
	start := time.Now()
	for i := 0; i < 10000; i++ { p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"}) }
	if d := time.Since(start); d > time.Second { t.Fatalf("10000 Records took %v with a blocked sink", d) }
	if dropped.Load() < 9000 { t.Fatalf("dropped = %d, want most of 10000", dropped.Load()) }
}

func TestPipeline_FillsIDTimeSourceAndRequestID(t *testing.T)  // RequestID option returns "req-1"; entry arrives with a v7 ID, UTC time from Now, Source "api", RequestID "req-1"; a preset ID and RequestID are kept
func TestPipeline_BatchesBySizeAndInterval(t *testing.T)       // BatchSize 3: 7 records arrive as batches of 3, 3 and (after FlushInterval) 1
func TestPipeline_ResolverRunsBeforeSink(t *testing.T)         // a resolver that sets NamespaceSlug "acme"; the sink sees it
func TestPipeline_SinkFailureRetriesThenDrops(t *testing.T)    // WriteAttempts 2, sink always fails: Write called twice, OnDrop(SinkDropReason, batch size) once
func TestPipeline_ShutdownFlushes(t *testing.T)                // 5 records, Shutdown: the sink has all 5
func TestPipeline_RecordAfterShutdownIsDropped(t *testing.T)   // no panic, nothing written
func TestPipeline_NormalizesEntries(t *testing.T)              // a 600-rune path arrives 512 long
```

- [ ] **Step 2: Run to see them fail.** Run: `cd api && go test ./internal/serverlog/ -race`. Expected: compile failure.
- [ ] **Step 3: Implement `sink.go` and `pipeline.go`.** `Record` is a `select` with a `default` branch. The loop gives the resolver a 2 s timeout per batch. During write retries the buffer keeps filling and `Record` drops; that is the designed behaviour when NATS or Postgres is down.
- [ ] **Step 4: Add the counter.** In `metrics.go` declare `ServerLogDroppedTotal` beside `HTTPRequestsTotal`, construct and `Registry.MustRegister` it in `init`. In `metrics_test.go` add `TestServerLogDroppedTotal_Registered`: after `ServerLogDroppedTotal.WithLabelValues("buffer_full").Inc()`, `Registry.Gather()` holds a family named `weaver_server_log_dropped_total`.
- [ ] **Step 5: Run.** `cd api && go test ./internal/serverlog/ ./internal/metrics/ -race`. Expected: PASS.
- [ ] **Step 6: Commit:** `[ADEVT-940] Server log: sink interface, pipeline and drop counter`.

---

### Task 4: The resolver and its lookups

**Files:**
- Create: `api/internal/serverlog/resolver.go`, `resolver_test.go`
- Create: `api/internal/repository/server_log_lookup.go`, `server_log_lookup_test.go`, `server_log_lookup_db_test.go`

**Interfaces:**
- Produces:

```go
package serverlog

type KeyOwner struct{ SessionID, ConversationID, WorkItemID *uuid.UUID }
type ItemRef struct {
	ProjectID     uuid.UUID
	DisplayID     string
	NamespaceID   *uuid.UUID
	NamespaceSlug string
}
type NamespaceRef struct {
	ID   uuid.UUID
	Slug string
}

// Lookups are the resolver's batched reads. A key or ID with no match is
// absent from the returned map.
type Lookups interface {
	KeyOwners(ctx context.Context, keyIDs []uuid.UUID) (map[uuid.UUID]KeyOwner, error)
	Items(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]ItemRef, error)
	ProjectNamespaces(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]NamespaceRef, error)
	NamespacesBySlug(ctx context.Context, slugs []string) (map[string]NamespaceRef, error)
	UserEmails(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error)
}

type Resolver struct{ /* unexported */ }
func NewResolver(l Lookups, now func() time.Time, logger zerolog.Logger) *Resolver
func (r *Resolver) Resolve(ctx context.Context, entries []model.ServerLogEntry) // implements EntryResolver
```

- Produces (package `repository`): `type ServerLogLookupRepository struct{ db *sql.DB }`, `NewServerLogLookupRepository(db *sql.DB)`, with the five `Lookups` methods.

**What `Resolve` does to each entry, in this order:**

1. `KeyID` set, `KeyType == model.KeyTypeUser`, no `SessionID` and no `ConversationID`: look up the key's owner. A session owner sets `SessionID`, `ActorType = agent_session`, and `WorkItemID` if empty. A conversation owner sets `ConversationID`, `ActorType = assistant`, and `WorkItemID` if the conversation has one and the entry has none.
2. `NamespaceSlug` set, `NamespaceID` nil: look up the slug. `model.DefaultNamespaceSlug` means the namespace with `is_default`. A hit sets `NamespaceID` and rewrites `NamespaceSlug` to the namespace's real slug. A miss clears `NamespaceSlug`.
3. `WorkItemID` set: look up the item. Set `ProjectID` and `ItemDisplayID` when empty, and the namespace when `NamespaceID` is still nil.
4. Else `ProjectID` set and `NamespaceID` nil: look up the project's namespace.
5. `UserID` set and `UserEmail` empty: look up the email.
6. Last, enforce the invariant: if `NamespaceID` is nil, clear `NamespaceSlug`.

Each lookup is called once per batch with the batch's distinct IDs that the cache does not hold. A lookup that errors is logged at warn once and skipped; the batch goes on. Caches: a key's owner, once found, for the process's life (cap 10,000 keys, drop the oldest); a key with no owner for 30 s; every other lookup for 60 s.

- [ ] **Step 1: Write the failing resolver tests** against an in-file `fakeLookups` that counts calls:

```go
func TestResolver_AgentKeyTakesSessionItemAndNamespace(t *testing.T) // api entry, KeyID k, no URL namespace: SessionID, ActorType agent_session, WorkItemID, ItemDisplayID "ADEVT-940", NamespaceID and slug of the item
func TestResolver_AssistantKeyWithoutItem(t *testing.T)             // ConversationID set, ActorType assistant, no namespace
func TestResolver_URLNamespaceWinsOverItemNamespace(t *testing.T)   // slug "acme" in the entry, key's item in "other": namespace stays acme
func TestResolver_DefaultSlugResolves(t *testing.T)                 // "default" resolves to the is_default namespace
func TestResolver_UnknownSlugLeavesNoNamespace(t *testing.T)        // slug "ghost": NamespaceSlug "" and NamespaceID nil
func TestResolver_ProjectOnlyEntryGetsNamespace(t *testing.T)       // a task entry with ProjectID only
func TestResolver_FillsEmail(t *testing.T)
func TestResolver_LookupErrorLeavesEntryWithoutNamespace(t *testing.T) // NamespacesBySlug errors: slug cleared, no panic, other entries resolved
func TestResolver_CachesKeyOwners(t *testing.T)                     // two batches with the same key: KeyOwners called once
func TestResolver_MissedKeyIsRetriedAfter30s(t *testing.T)          // advance the fake clock 31 s: KeyOwners called again
func TestResolver_PlainUserKeyStaysAPIKey(t *testing.T)             // no owner: ActorType unchanged
```

- [ ] **Step 2: Run to see them fail,** then **implement `resolver.go`.**
- [ ] **Step 3: Write the lookup repository's failing DB tests** in `server_log_lookup_db_test.go`, seeding with `seedLabelWorld(t, db)` (`label_db_test.go`) plus direct inserts for a `loom_sessions` row and an `assistant_conversations` row:

```go
func TestDB_ServerLogLookup_KeyOwners(t *testing.T)        // a key in loom_sessions.api_key_id; a key in pending_key_ids; a key on an assistant conversation with a work item; an unknown key is absent
func TestDB_ServerLogLookup_KeyOwners_EndedSession(t *testing.T) // api_key_id cleared on end: absent (the resolver's cache covers this case)
func TestDB_ServerLogLookup_Items(t *testing.T)            // DisplayID "<KEY>-<n>", project, namespace ID and slug
func TestDB_ServerLogLookup_ProjectNamespaces(t *testing.T)
func TestDB_ServerLogLookup_NamespacesBySlug(t *testing.T) // a real slug; "default"; an unknown slug absent
func TestDB_ServerLogLookup_UserEmails(t *testing.T)
```

- [ ] **Step 4: Implement `server_log_lookup.go`.** Five queries, each one `= ANY($1)` over `pq.Array(ids)`. `KeyOwners` is a `UNION ALL` of `loom_sessions` (`api_key_id = ANY($1) OR pending_key_ids && $1`, returning the matching key through `unnest`) and `assistant_conversations`. `Items` joins `work_items`, `projects` and `namespaces` and builds the display ID as `projects.key || '-' || work_items.item_number`. Do not filter on `deleted_at`: a log entry may name a deleted item.
- [ ] **Step 5: Pin and check the SQL.** `TestServerLogLookupQueries_Shape` in `server_log_lookup_test.go` requires `ANY($1)` in each and `pending_key_ids` in the key query. Run all five through `scripts/pg-scratch.sh` with `PREPARE`.
- [ ] **Step 6: Run.** `cd api && go test ./internal/serverlog/ ./internal/repository/ -run 'Resolver|ServerLogLookup' -race` and `make test-db`. Expected: PASS.
- [ ] **Step 7: Commit:** `[ADEVT-940] Server log: resolver and batched lookups`.

---

### Task 5: The NATS sink, the log stream and the worker's consumer

**Files:**
- Create: `api/internal/serverlog/nats.go`, `nats_test.go`

**Interfaces:**
- Consumes: `LogSink`, the drop reasons.
- Produces:

```go
const (
	StreamName = "WEAVER_LOGS"       // its own stream: WEAVER owns weaver.>
	Subject    = "weaverlog.entries" // outside the weaver. prefix
)

type StreamLimits struct {
	MaxBytes int64         // from SERVER_LOG_QUEUE_MAX_MB
	MaxAge   time.Duration // 24h
}

// EnsureStream creates or updates the log stream: file storage, work-queue
// retention, the limits, discarding the oldest message when full.
func EnsureStream(js nats.JetStreamContext, l StreamLimits) error

type NATSSink struct{ /* unexported */ }
func NewNATSSink(js nats.JetStreamContext, l StreamLimits, logger zerolog.Logger) *NATSSink
// Write publishes one message per entry and waits for the acks until ctx ends.
// It ensures the stream on first use and again after a failure.
func (s *NATSSink) Write(ctx context.Context, entries []model.ServerLogEntry) error

type ConsumerOptions struct {
	BatchSize   int           // default 500
	MaxWait     time.Duration // default 1s
	MaxDeliver  int           // default 5
	OnDrop      func(reason string, n int)
	Logger      zerolog.Logger
}
type Consumer struct{ /* unexported */ }
func NewConsumer(js nats.JetStreamContext, sink LogSink, l StreamLimits, o ConsumerOptions) *Consumer
// Run fetches batches and writes them until ctx ends. It is not a workers.Task.
func (c *Consumer) Run(ctx context.Context)

// Queue reports on the log stream.
type Queue struct{ /* unexported */ }
func NewQueue(js nats.JetStreamContext) *Queue
// Pending is the number of entries waiting in the stream.
func (q *Queue) Pending(ctx context.Context) (int64, error)
```

**Decisions:**
- One message per entry, body the entry's JSON, message ID the entry's ID (JetStream then drops a duplicate publish too).
- The consumer is a durable pull consumer named `server-logs`, explicit ack.
- A batch that `sink.Write` refuses is retried **entry by entry** in the same pass. An entry that fails alone is negatively acknowledged, and terminated and counted as `DropWriteFailed` once its delivery count reaches `MaxDeliver`. Entries written are acknowledged after the write returns.
- A message that does not decode is terminated at once and counted.
- When a fetch fails because NATS is away, `Run` waits 2 s and tries again; it never returns before ctx ends.
- Before writing code, confirm the calls against nats.go v1.49.0 (Context7 `/nats-io/nats.go`, or the module source under `$(go env GOMODCACHE)/github.com/nats-io/nats.go@v1.49.0/js.go`): `js.PublishAsync`, `js.PublishAsyncComplete`, `nats.MsgId`, `js.PullSubscribe`, `sub.Fetch(n, nats.MaxWait(d))`, `msg.Metadata()` (`NumDelivered`), `msg.Ack`, `msg.Nak`, `msg.Term`, `js.StreamInfo`, `nats.DiscardOld`. If one differs, keep the behaviour above and use what the library offers.

- [ ] **Step 1: Write the failing tests** in `nats_test.go`. Copy `startTestNATS` from `api/internal/workers/dispatcher_test.go:15` into this package (it is unexported there).

```go
func TestNATSSink_WriteThenConsumerWritesToSink(t *testing.T)   // 20 entries through NATSSink; a Consumer with a fake sink receives the same 20 IDs; Queue.Pending returns 0 afterwards
func TestNATSSink_EnsuresStreamOnFirstWrite(t *testing.T)       // no EnsureStream call beforehand; Write succeeds and js.StreamInfo(StreamName) exists
func TestNATSSink_WriteFailsWhenServerIsDown(t *testing.T)      // srv.Shutdown(); Write with a 1 s ctx returns an error
func TestEnsureStream_DoesNotOverlapWeaverStream(t *testing.T)  // create the WEAVER stream on weaver.> as dispatcher.go does, then EnsureStream: no error
func TestConsumer_RedeliveryWritesOnce(t *testing.T)            // the fake sink fails the first Write: the 3 entries are delivered again and the sink ends with 3 distinct IDs
func TestConsumer_PoisonEntryDoesNotBlockBatch(t *testing.T) {
	// the fake sink refuses any batch containing the entry named "poison"
	// publish 5 entries, the third is poison, MaxDeliver 2
	// want: the sink holds the 4 good IDs; OnDrop(DropWriteFailed, 1) fired once; Pending == 0
}
func TestConsumer_UndecodableMessageIsTerminated(t *testing.T)  // js.Publish(Subject, []byte("{")): OnDrop once, Pending 0, the next good entry still arrives
func TestQueue_PendingCountsUnconsumedEntries(t *testing.T)     // 7 entries, no consumer: 7
```

- [ ] **Step 2: Run to see them fail.** `cd api && go test ./internal/serverlog/ -run 'NATS|Consumer|Queue|EnsureStream' -race`.
- [ ] **Step 3: Implement `nats.go`.**
- [ ] **Step 4: Run.** Same command. Expected: PASS, with no goroutine left running after each test (stop the consumer by cancelling its ctx and wait for `Run` to return).
- [ ] **Step 5: Commit:** `[ADEVT-940] Server log: NATS sink, log stream and consumer`.

---

### Task 6: One entry per API request

**Files:**
- Create: `api/internal/middleware/activity.go`, `activity_test.go`
- Modify: `api/internal/middleware/logging.go` (the `Logging` function), `api/internal/middleware/auth.go:83` (before `next.ServeHTTP`)
- Modify: `api/cmd/server/main.go:708` (the `Logging` call)

**Interfaces:**
- Consumes: `model.ServerLogEntry` and its constants; `clientIP(r, trustedProxies)` (`ratelimit.go:89`); `GetRequestID`.
- Produces:

```go
// ActivityRecorder is what Logging records request entries through.
type ActivityRecorder interface {
	Record(ctx context.Context, e model.ServerLogEntry)
}

// Logging keeps its stderr line exactly as it is, and records one entry per
// request when rec is not nil.
func Logging(logger zerolog.Logger, rec ActivityRecorder, trustedProxies []netip.Prefix) func(http.Handler) http.Handler
```

Unexported, in `activity.go`: `activityHolder{ auth *model.AuthInfo }` behind a context key; `noteAuth(ctx, info)`, which `Auth` calls once it has an `AuthInfo`; `safePathParams map[string]bool`; `loggedPath(rctx *chi.Context, rawPath string) string`; `skipActivity(pattern string) bool`; `requestEntry(...) model.ServerLogEntry`.

**Decisions:**
- **Skip list**, compared on the route pattern with a trailing `/` trimmed: `/healthz`, `/readyz`, `/metrics`, `/api/v1/admin/logs`, `/api/v1/admin/logs/stats`, `/api/v1/admin/logs/{logId}`, `/api/v1/namespaces/{slug}/logs`, `/api/v1/namespaces/{slug}/logs/{logId}`.
- **`safePathParams`** holds every parameter name the router uses today except `code`: `namespace`, `slug`, `projectKey`, `itemNumber`, `repoId`, `userId`, `teamId`, `conversationId`, `skillId`, `key`, `attachmentId`, `queueId`, `workflowId`, `transitionId`, `type`, `proposalId`, `installationId`, `provider`, `milestoneId`, `version`, `timeEntryId`, `sessionId`, `projectId`, `listId`, `labelId`, `keyId`, `inviteId`, `commentId`, `approvalId`, `actionId`, `searchId`, `overrideId`, `inboxItemId`, `categoryId`, `versionId`, `targetId`, `revId`, `relationId`, `number`, `name`, `childId`, `chatId`, `ask`, `status`, `accountId`, `logId`. Check the list against `grep -oh '{[A-Za-z]*}' api/cmd/server/main.go api/internal/handler/*.go | sort -u` and add any name it shows that is missing, except `code`.
- **`loggedPath`** rebuilds the path from the matched route's parameters: a parameter whose name is not in `safePathParams` has its value replaced by `…`. With no matched route the raw path is kept (there are no parameters to judge; such entries have no namespace, so only system admins see them). The query string is never included.
- **Entry fields:** `Kind api`, `Trigger request`, `Name` the route pattern or `unmatched`, `Method` (the raw method, capped by `Normalize`), `Status`, `DurationMS`, `RemoteAddr` from `clientIP`, `UserAgent`, `Outcome ok` when status < 400 else `error`, `NamespaceSlug` from the `namespace` parameter, else the `slug` parameter, else empty (the resolver turns it into an ID).
- **Actor:** no `AuthInfo` in the holder → `anonymous`. `KeyType == model.KeyTypeSystem` → `system_key`. `KeyType == model.KeyTypeUser` → `api_key` (the resolver may raise it to `agent_session` or `assistant`). Else `user`. Copy `UserID` (when not `uuid.Nil`), `Email`, `KeyType`, `KeyID` (when not `uuid.Nil`), `KeyName`.
- The request ID is set by the pipeline from the context; pass `r.Context()` of the wrapped request to `Record`.

- [ ] **Step 1: Write the failing tests** in `activity_test.go`. Each builds a `chi.NewRouter()` with `RequestID`, `Logging(zerolog.Nop(), rec, nil)` and the routes it needs, and a `fakeRecorder` that keeps entries.

```go
func TestLogging_RecordsRequestEntry(t *testing.T) // GET /api/v1/acme/projects/ADEVT/items/940 behind an Auth stub that calls noteAuth:
	// Kind api, Name "/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}", Path the raw path,
	// Method GET, Status 200, Outcome ok, NamespaceSlug "acme", ActorType user, UserEmail set

func TestLogging_NeverStoresSecrets(t *testing.T) {
	// POST /api/v1/invites/SECRETCODE/accept?token=SECRETQUERY
	// headers Authorization: Bearer SECRETBEARER, Cookie: sid=SECRETCOOKIE, body {"password":"SECRETBODY"}
	// want: json.Marshal(entry) contains none of the five SECRET… strings, and Path == "/api/v1/invites/…/accept"
}

func TestLogging_UnlistedParamIsRedacted(t *testing.T)   // route /x/{brandNewParam}: Path "/x/…"
func TestLogging_SkipsHealthMetricsAndLogReads(t *testing.T) // one request to each skip-list pattern: no entry; a request to /api/v1/admin/users: one entry
func TestLogging_RefusedRequestKeepsURLNamespace(t *testing.T) // handler answers 403 without noteAuth: NamespaceSlug "acme", ActorType anonymous, Outcome error, Status 403
func TestLogging_SlugParamNamesNamespace(t *testing.T)   // /api/v1/namespaces/acme/members: NamespaceSlug "acme"
func TestLogging_UnmatchedRoute(t *testing.T)            // GET /nope: Name "unmatched", Status 404, no namespace
func TestLogging_SystemKeyAndUserKeyActors(t *testing.T) // table over KeyType
func TestLogging_StreamRecordsOnceWhenItEnds(t *testing.T) // a handler that flushes 3 SSE chunks then returns: exactly one entry, recorded after the handler returned
func TestLogging_NilRecorderOnlyLogs(t *testing.T)       // no panic
func TestLogging_RemoteAddrUsesClientIP(t *testing.T)    // X-Forwarded-For: 9.9.9.9 from an untrusted peer: RemoteAddr is the peer, not 9.9.9.9
func TestLogging_StderrLineUnchanged(t *testing.T)       // a zerolog logger over a bytes.Buffer: the line has exactly method, path, status, duration_ms, remote_addr, request_id, level, message (and time if the logger adds it)
func TestAuth_FillsActivityHolder(t *testing.T)          // the real Auth with a fake Authenticator, inside Logging: the entry carries the AuthInfo's user and key
```

- [ ] **Step 2: Run to see them fail.** `cd api && go test ./internal/middleware/ -run 'Logging|Auth_Fills' -race`.
- [ ] **Step 3: Implement `activity.go`, change `Logging`, and add `noteAuth(r.Context(), authInfo)` in `Auth`** just before it builds the new context. Read the route context with `chi.RouteContext(r.Context())` after `next.ServeHTTP`, as `Metrics` does (`metrics.go:33`). Build and record the entry after the stderr line.
- [ ] **Step 4: Keep `main` compiling.** In `api/cmd/server/main.go:708` call `middleware.Logging(log.Logger, nil, cfg.TrustedProxies)` for now (Task 8 passes the pipeline). Fix any other caller the compiler names.
- [ ] **Step 5: Run.** `cd api && go test ./internal/middleware/ -race && go build ./...`. Expected: PASS.
- [ ] **Step 6: Commit:** `[ADEVT-940] Server log: record one entry per API request`.

---

### Task 7: One entry per task delivery and periodic run

**Files:**
- Modify: `api/internal/workers/dispatcher.go` (`Dispatcher` struct, `messageHandler`), `api/internal/workers/scheduler.go` (`Scheduler` struct, `execute`)
- Create: `api/internal/workers/activity.go`
- Create: `api/internal/serverlog/drops.go`, `drops_test.go`
- Test: `api/internal/workers/dispatcher_test.go`, `scheduler_test.go`

**Interfaces:**
- Produces (package `workers`):

```go
// ActivityRecorder is what the dispatcher and the scheduler record runs through.
type ActivityRecorder interface {
	Record(ctx context.Context, e model.ServerLogEntry)
}
func (d *Dispatcher) SetRecorder(rec ActivityRecorder) // call before Start
func (s *Scheduler) SetRecorder(rec ActivityRecorder)  // call before Start
```

- Produces (package `serverlog`):

```go
// DropReporter is how a process without /metrics reports drops: a stderr
// warning, and an entry once entries flow again.
type DropReporter struct{ /* unexported */ }
func NewDropReporter(rec func(ctx context.Context, e model.ServerLogEntry), logger zerolog.Logger) *DropReporter
func (d *DropReporter) OnDrop(reason string, n int)             // safe from any goroutine
func (d *DropReporter) Run(ctx context.Context, every time.Duration) // every = time.Minute in the worker
```

**Decisions:**
- **Dispatcher entry:** `Kind task`, `Trigger event`, `Name task.Name()`, `ActorType system`, `Attempt` from the message's delivery count (0 if the metadata cannot be read), `DurationMS` around `task.Execute`, `Outcome` from the returned error, `ErrorKey` from `model.ErrorKey(err)` when there is one. `ProjectID` and `WorkItemID` come from the payload's top-level `project_id` and `work_item_id` when they parse as UUIDs; a payload that is not a JSON object gives neither. Nothing else is read from the payload.
- **Scheduler entry:** `Kind task`, `Trigger schedule`, `Name task.Name`, `ActorType system`, duration and outcome. No namespace.
- Neither changes when it acks, naks, logs or runs.
- **`DropReporter.Run`**, each tick with a non-zero count: logs one warning with the total and per-reason counts, and records a `Kind task` entry named `serverlog.dropped`, `Outcome error`, `Metadata {"count": n, "reasons": {reason: n}}`, then resets the counts. If that record is itself dropped, the count simply grows again.

- [ ] **Step 1: Write the failing tests.**

```go
// dispatcher_test.go, using the existing embedded-NATS setup
func TestDispatcher_RecordsEachDelivery(t *testing.T)      // a task that fails once then succeeds, payload {"project_id":"<uuid>","work_item_id":"<uuid>"}:
	// two entries named after the task: attempt 1 error, attempt 2 ok; both carry the two IDs, Kind task, Trigger event
func TestDispatcher_PayloadWithoutIDs(t *testing.T)        // payload `[1,2]`: one entry, nil ProjectID and WorkItemID
func TestDispatcher_NoRecorderStillRuns(t *testing.T)
// scheduler_test.go
func TestScheduler_RecordsEveryRun(t *testing.T)           // a 10 ms task that errors on its second run: entries ok, error, ok…; Kind task, Trigger schedule, no namespace
// serverlog/drops_test.go
func TestDropReporter_ReportsOnceThenResets(t *testing.T)  // OnDrop("buffer_full", 3), OnDrop("write_failed", 2); Run one tick: one entry, count 5, reasons {buffer_full:3, write_failed:2}; a second tick records nothing
```

- [ ] **Step 2: Run to see them fail.** `cd api && go test ./internal/workers/ ./internal/serverlog/ -run 'Records|PayloadWithoutIDs|NoRecorder|DropReporter' -race`.
- [ ] **Step 3: Implement.** Put the interface and the payload peek (`payloadRefs(payload []byte) (projectID, workItemID *uuid.UUID)`) in `activity.go`.
- [ ] **Step 4: Run** the two packages in full. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-940] Server log: record task deliveries and periodic runs`.

---

### Task 8: Wire both processes

**Files:**
- Modify: `api/cmd/server/main.go` (`initEventPublisher` at `:1319`, its call at `:574`, the `Logging` call at `:708`, the shutdown block at `:1309`)
- Modify: `api/cmd/worker/main.go` (after the NATS connection at `:132`, the dispatcher at `:135`, the scheduler at `:277`, the shutdown block at `:603`)

**Interfaces:**
- Consumes: everything from Tasks 2–7, `config.LoadServerLog`.
- Produces: a variable `activityLog *serverlog.Pipeline` in each `main`, which Tasks 9, 10 and 12 pass to services, and in the server `var logQueue service.ServerLogQueue` (Task 11 declares the interface; until then declare it as `interface{ Pending(context.Context) (int64, error) }`), assigned `serverlog.NewQueue(js)` only when NATS is connected. Declare it as the interface type and leave it unassigned otherwise, so "no NATS" is a nil interface and not a typed nil pointer.

**Server (`api/cmd/server/main.go`):**
- [ ] **Step 1:** Change `initEventPublisher` to `func initEventPublisher(natsURL string) (service.EventPublisher, *nats.Conn, func())`, returning the connection (nil when it returns `NoopPublisher`). Move its call above the first service construction that will take the recorder (`agentDeps`, about `:380`); leave the `SetPublisher` calls where they are.
- [ ] **Step 2:** Right after it, build the log: `serverLogCfg := config.LoadServerLog(os.Getenv)`, `serverLogRepo := repository.NewServerLogRepository(db)`, the resolver over `repository.NewServerLogLookupRepository(db)`. With a connection: `js, err := nc.JetStream()`, sink `serverlog.NewNATSSink(js, limits, log.Logger)` with `limits = serverlog.StreamLimits{MaxBytes: int64(serverLogCfg.QueueMaxMB) << 20, MaxAge: 24 * time.Hour}`, `SinkDropReason: serverlog.DropPublishFailed`. Without one (or if `nc.JetStream()` fails): sink `serverLogRepo`, `SinkDropReason: serverlog.DropWriteFailed`. Options: `Source: model.ServerLogSourceAPI`, `RequestID: middleware.GetRequestID`, `OnDrop: func(reason string, n int) { metrics.ServerLogDroppedTotal.WithLabelValues(reason).Add(float64(n)) }`. Then `go activityLog.Run(baseCtx)`.
- [ ] **Step 3:** Pass it to the middleware: `middleware.Logging(log.Logger, activityLog, cfg.TrustedProxies)`.
- [ ] **Step 4:** In the shutdown block, after `srv.Shutdown(shutdownCtx)` succeeds, call `activityLog.Shutdown(shutdownCtx)`.

**Worker (`api/cmd/worker/main.go`):**
- [ ] **Step 5:** After the NATS connection: `js, err := nc.JetStream()` (fatal on error, as the dispatcher's own failure is), the same config, repository, resolver and limits; `var activityLog *serverlog.Pipeline`; `drops := serverlog.NewDropReporter(func(ctx context.Context, e model.ServerLogEntry) { activityLog.Record(ctx, e) }, log.Logger)`; then the pipeline, assigned to `activityLog`, with `Source: model.ServerLogSourceWorker`, the NATS sink, `SinkDropReason: serverlog.DropPublishFailed`, `OnDrop: drops.OnDrop`; `go activityLog.Run(baseCtx)`; `go drops.Run(ctx, time.Minute)`, started after `activityLog` is assigned.
- [ ] **Step 6:** Start the consumer: `logConsumer := serverlog.NewConsumer(js, serverLogRepo, limits, serverlog.ConsumerOptions{OnDrop: drops.OnDrop, Logger: log.Logger})`, `consumerCtx, stopConsumer := context.WithCancel(baseCtx)`, `go logConsumer.Run(consumerCtx)`. **Do not register it with the dispatcher.**
- [ ] **Step 7:** `dispatcher.SetRecorder(activityLog)` before `dispatcher.Start`, and `scheduler.SetRecorder(activityLog)` before `scheduler.Start`.
- [ ] **Step 8:** In the shutdown block, after `issueTask.Shutdown()`: `activityLog.Shutdown(shutdownCtx)`, then `stopConsumer()`.
- [ ] **Step 9: Build and run the suites that cover what changed.** `cd api && go build ./... && go vet ./cmd/... && go test ./internal/middleware/ ./internal/workers/ ./internal/serverlog/ -race`. Expected: PASS.
- [ ] **Step 10: See it work.** Start the dev stack per `docs/claude/worktree-dev-stack.md` (its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT`), make a few API calls, wait two seconds, and run `SELECT kind, source, name, status, namespace_slug, actor_type FROM server_logs ORDER BY id DESC LIMIT 20;`. Expected: `api` rows for the calls with the caller's actor type, and `task` rows from the worker's scheduler. Stop the worker, make calls, start it: the rows appear after it starts. Record what you saw in the task report.
- [ ] **Step 11: Commit:** `[ADEVT-940] Server log: wire the pipeline into the API server and the worker`.

---

### Task 9: Record transition actions and assistant runs

**Files:**
- Create: `api/internal/service/server_log_recorder.go`, `server_log_recorder_test.go`
- Modify: `api/internal/service/transition_trigger.go` (`TransitionTriggerDeps:92`, the service struct `:106`, `triggerRun.record:381`, `transitionActionEvent:394`, `createTransitionActionEvent:406`)
- Modify: `api/internal/service/agent_session_queued_start.go` (`QueuedStartDeps:111`, the two `createTransitionActionEvent` callers at `:559` and in `recordFailed:711`, `eventFor:720`)
- Modify: `api/internal/service/assistant_run.go` (`AssistantRunDeps:80`, the struct `:98`, `startQueued:321`, `requeue:405`, `endQueued:420`, `endRunning:433`, `RunTurnEnded:450`, `RunCallRefused:477`, `recordFailureEvent:582`)
- Modify: `api/cmd/server/main.go` (`triggerDeps` near `:431`, `AssistantRunDeps` at `:527`), `api/cmd/worker/main.go` (`QueuedStartDeps` at `:500`)
- Test: `transition_trigger_test.go`, `agent_session_queued_start_test.go`, `assistant_run_test.go`

**Interfaces:**
- Produces (package `service`):

```go
// ActivityRecorder records one server log entry. Record never blocks.
type ActivityRecorder interface {
	Record(ctx context.Context, e model.ServerLogEntry)
}

// recordActivity records e when rec is not nil.
func recordActivity(ctx context.Context, rec ActivityRecorder, e model.ServerLogEntry)

// actionEntry starts an entry of kind action.
func actionEntry(name, trigger string) model.ServerLogEntry

// withOutcome sets Outcome and ErrorKey from err: ok for nil, else error with
// model.ErrorKey(err)'s key when it has one.
func withOutcome(e model.ServerLogEntry, err error) model.ServerLogEntry

// actorFromInfo sets ActorType, UserID, UserEmail, KeyType, KeyID and KeyName
// from info; a nil info is the system actor.
func actorFromInfo(e model.ServerLogEntry, info *model.AuthInfo) model.ServerLogEntry
```

- New `Deps` fields, each optional: `TransitionTriggerDeps.Log ActivityRecorder`, `QueuedStartDeps.Log ActivityRecorder`, `AssistantRunDeps.Log ActivityRecorder`.
- `transitionActionEvent` gains `Trigger string` (empty means `model.ServerLogTriggerTransition`).
- `createTransitionActionEvent` gains a recorder: `func createTransitionActionEvent(ctx context.Context, events TriggerEvents, rec ActivityRecorder, info *model.AuthInfo, eventType string, ev transitionActionEvent, extra map[string]interface{})`.

**Decisions:**
- **Every transition action outcome is one entry, recorded inside `createTransitionActionEvent`** from the data it already has, whether or not the work item event write succeeds: `Name "transition." + ev.ActionType`, `Trigger ev.Trigger`, `WorkItemID ev.ItemID`, actor from `info`, `Outcome ok` for `transitionActionRunEvent` and `error` for `transitionActionFailedEvent`, `ErrorKey` from `extra["reason"]`, `SessionID` from `extra["session_id"]` when it parses, `Metadata` with `from`, `to`, `action_number`, and `outcome`, `run_id`, `waiting_for`, `reason_params` when `extra` has them. The request ID arrives through the context (`Run` detaches with `context.WithoutCancel`, which keeps values).
- `QueuedStartService`'s two callers set `Trigger: model.ServerLogTriggerQueuedStart` in `eventFor`.
- `AssistantRunService.recordFailureEvent` builds its event by hand; record the same entry there (`Name "transition.run_assistant_skill"`, `Metadata` with `run_id`).
- **Assistant run entries** (`Kind action`, `WorkItemID r.WorkItemID`, `UserID r.UserID`, `ConversationID` when known, `Metadata {"run_id", "skill"}`):

| Name | Where | Outcome |
|---|---|---|
| `assistant_run.started` | `startQueued`, after `StartRun` succeeds | ok |
| `assistant_run.requeued` | `requeue` | ok |
| `assistant_run.finished` | `RunTurnEnded` | ok when `errCode == ""`, else error, `ErrorKey "assistant_run_turn_failed"`, `Metadata["code"]` |
| `assistant_run.finished` | `endQueued`, `endRunning` | error, `ErrorKey` the reason |
| `assistant_run.call_refused` | `RunCallRefused` | error, `ErrorKey` the refusal's reason, `Metadata["tool"]` |

  `Metadata["result"]` on a `finished` entry is one of `done`, `failed`, `cancelled`, `timeout`, `interrupted`: `timeout` when the reason is `assistantRunTimedOut`, `interrupted` when it is `assistantRunInterrupted` (and then `Trigger startup`), otherwise the run's state. `RunTurnEnded` has only `runID` and `conv` on success: record with `Metadata["run_id"]` and `ConversationID`, without loading the run.
- No site loads anything to build an entry.

- [ ] **Step 1: Write the failing tests.** Add a `fakeActivity` (keeps entries, safe for concurrent use) to `server_log_recorder_test.go` for all `service` tests to share.

```go
// server_log_recorder_test.go
func TestRecordActivity_NilRecorderIsSafe(t *testing.T)
func TestWithOutcome_KeyedError(t *testing.T)   // model.NewKeyedError(model.ErrValidation, "agent_session_active", "…", nil): error, ErrorKey "agent_session_active"
func TestActorFromInfo(t *testing.T)            // nil → system; a JWT user → user; KeyTypeUser → api_key; KeyTypeSystem → system_key

// transition_trigger_test.go, through newTriggerTest().rebuild(func(d *TransitionTriggerDeps){ d.Log = act })
func TestTransitionTrigger_RecordsEachActionOutcome(t *testing.T)  // a start_session that starts and a prompt_session that is refused:
	// entries "transition.start_session" ok (SessionID set, Metadata outcome "started") and
	// "transition.prompt_session" error with the refusal's ErrorKey; both carry the item and the mover
func TestTransitionTrigger_RecordsEvenWhenEventWriteFails(t *testing.T) // failingTriggerEvents: the entry is still recorded
func TestTransitionTrigger_SkillActionRecordsRunID(t *testing.T)   // Metadata run_id and outcome "queued"
func TestTransitionTrigger_EntryCarriesRequestContext(t *testing.T) // the ctx passed to Record holds the value the caller put in ctx

// agent_session_queued_start_test.go
func TestQueuedStart_CompleteRecordsQueuedStartTrigger(t *testing.T) // "transition.start_session", Trigger queued_start, ok
func TestQueuedStart_FailRecordsError(t *testing.T)                  // Trigger queued_start, error, ErrorKey the key

// assistant_run_test.go, through newRunSvcEnv
func TestAssistantRun_RecordsStartedAndFinished(t *testing.T)   // started then RunTurnEnded(""): finished ok, result done, ConversationID set
func TestAssistantRun_TurnFailureRecordsError(t *testing.T)     // RunTurnEnded(code "x"): error, ErrorKey assistant_run_turn_failed
func TestAssistantRun_TimeoutAndInterruptResults(t *testing.T)  // endOverdue → result timeout; Recover → result interrupted, Trigger startup
func TestAssistantRun_CallRefusedRecorded(t *testing.T)
func TestAssistantRun_FailureAlsoRecordsTransitionEntry(t *testing.T) // noteFailure: a "transition.run_assistant_skill" error entry
```

- [ ] **Step 2: Run to see them fail.** `cd api && go test ./internal/service/ -run 'RecordActivity|WithOutcome|ActorFromInfo|TransitionTrigger_|QueuedStart_.*Record|AssistantRun_' -race`.
- [ ] **Step 3: Implement** the helpers, the `Deps` fields and the calls. Update the other callers of `createTransitionActionEvent` the compiler names.
- [ ] **Step 4: Wire.** `Log: activityLog` in the server's `triggerDeps` and `AssistantRunDeps`, and in the worker's `QueuedStartDeps`.
- [ ] **Step 5: Run the whole package.** `cd api && go test ./internal/service/ -race && go build ./...`. Expected: PASS, including every existing test.
- [ ] **Step 6: Commit:** `[ADEVT-940] Server log: record transition actions and assistant runs`.

---

### Task 10: Record agent session lifecycle, queued starts, transition outputs, and retention

This task has two halves that share nothing but the worker's `main`; do them in order and commit each.

#### 10a: Session lifecycle, queued starts, transition outputs

**Files:**
- Modify: `api/internal/service/agent_session.go` (`AgentSessionDeps:225`, the struct `:256`, `Start:568`, `Send:1409`, `Answer:1425`, `EndForItem:1446`, `endGone:1496`, `Sync:1634`)
- Modify: `agent_session_transition.go` (`startForTransition:378`, `promptRow:435`, `PromptQueued:486`, `requestTransitionClose:528`), `agent_session_confirm.go` (`ConfirmStart:61`, `DiscardUnconfirmed:84`), `agent_session_close.go` (`Close:64`, `closeGone:508`, `endClose:528`, `moveTo:544`, `closeStay:563`)
- Modify: `agent_session_queued_start.go` (`giveUp:421`, `resolveStale:592`, `drop:684`), `transition_output.go` (`TransitionOutputDeps:74`, `deliver:251`, `giveUp:339`)
- Modify: both `main.go` files: `Log: activityLog` in `AgentSessionDeps` (server `agentDeps`, worker `:423`) and `TransitionOutputDeps` (server `:416`, worker `:473`)
- Test: `agent_session_test.go`, `agent_session_close_test.go`, `agent_session_queued_start_test.go`, `transition_output_test.go`

**Interfaces:**
- Consumes: `ActivityRecorder`, `recordActivity`, `actionEntry`, `withOutcome`, `actorFromInfo` (Task 9).
- Produces: `AgentSessionDeps.Log`, `TransitionOutputDeps.Log` (both optional).

**Entries** (all `Kind action`; every one carries `WorkItemID` and, when there is a row, `SessionID row.ID`):

| Name | Where | Trigger | Notes |
|---|---|---|---|
| `session.start` | `Start`, at each return | see below | ok with the new row; error with the keyed error |
| `session.prompt` | `Send`; `promptRow` and `sendPrompt`'s caller; `PromptQueued` | `request`; `transition`; `queued_start` | `PromptQueued` returning `(nil, nil)` records nothing |
| `session.answer` | `Answer` | `request` | `Metadata["ask"]` |
| `session.close_requested` | `Close`; `requestTransitionClose` | `request`; `transition` | |
| `session.close.<step>` | `moveTo`, when it returns true | `schedule` | `<step>` is the step moved to |
| `session.close.closed`, `session.close.failed` | `endClose` | `schedule` | failed: error, `ErrorKey *closeErr` |
| `session.close.stalled` | `closeStay` | `schedule` | error, `ErrorKey key`; **only when `row.CloseError` is nil or differs from `key`**, so a stuck close is one entry, not one every 30 s |
| `session.gone` | `closeGone`, `endGone` | `schedule` | error, `ErrorKey "agent_session_gone"` |
| `session.start_abandoned` | `Sync`, where it ends a row with no loom ID | `schedule` | error |
| `session.ended_with_item` | `EndForItem`, when a row was ended | `request` | |
| `session.start_confirmed` | `ConfirmStart` | `queued_start` | ok when `adopted`, error on `err`; nothing when neither |
| `session.start_discarded` | `DiscardUnconfirmed` | `queued_start` | |
| `queued_start.given_up`, `queued_start.stale`, `queued_start.dropped` | `giveUp`, `resolveStale`, `drop` | `queued_start` | **only on a path that does not already reach `recordFailed` or `complete`**: every end of a queued start is exactly one entry |
| `transition_output.posted` | `deliver`, after `CreateComment` succeeds | `schedule` | `Metadata["run_id"]` |
| `transition_output.failed` | `giveUp` in `transition_output.go` | `schedule` | error, `ErrorKey reason` |

- **`session.start`'s trigger:** `request` when a person's request called `Start`; `transition` when `startForTransition` called it with a nil `queuedStartID`; `queued_start` otherwise. `StartAgentInput` does not say which, so move `Start`'s body to an unexported `start(ctx, info, projectKey, itemNumber, in, trigger string)` that `Start` calls with `request` and `startForTransition` with the other two.
- When `closeGone` is reached from `endGone`, record once, not twice.
- The actor is `actorFromInfo(e, info)` where the function has an `info`; otherwise the system actor with `UserID` from the row's `StartedBy` or `CloseRequestedBy` when set.

- [ ] **Step 1: Write the failing tests**, one per row of the table, through `newASEnv(t)` with `deps.Log = act` (`agent_session_test.go:831`), `newQSTest`, and `newToHarness`. Name them `TestAgentSession_Records<Thing>`, for example:

```go
func TestAgentSession_RecordsStart(t *testing.T)                 // ok: name session.start, Trigger request, SessionID == row.ID, WorkItemID, actor the starter
func TestAgentSession_RecordsFailedStart(t *testing.T)           // an active session exists: error, ErrorKey "agent_session_active"
func TestAgentSession_TransitionStartTrigger(t *testing.T)       // via ApplyTransitionAction: Trigger transition
func TestAgentSession_RecordsEachCloseStep(t *testing.T)         // e.closingRow(t, …) advanced to closed: session.close.pausing … session.close.closed in order
func TestAgentSession_StalledCloseRecordedOnce(t *testing.T)     // two advances with the same transient error: one session.close.stalled
func TestAgentSession_RecordsGoneOnce(t *testing.T)              // loom 404 in Sync: exactly one session.gone
func TestAgentSession_NotReadyQueuedPromptRecordsNothing(t *testing.T)
func TestQueuedStart_EveryEndIsOneEntry(t *testing.T)            // table over complete, fail, give up, stale, dropped: len(entries for that start) == 1
func TestTransitionOutput_RecordsPostedAndFailed(t *testing.T)
```

  Cover every row. A test may assert several rows when one flow passes through them.
- [ ] **Step 2: Run to see them fail.** `cd api && go test ./internal/service/ -run 'AgentSession_|QueuedStart_EveryEnd|TransitionOutput_Records' -race`.
- [ ] **Step 3: Implement** the `Deps` fields, `start(...)` and the record calls.
- [ ] **Step 4: Wire** `Log: activityLog` into both mains' `AgentSessionDeps` and `TransitionOutputDeps`.
- [ ] **Step 5: Run the whole package.** `cd api && go test ./internal/service/ -race && go build ./...`. Expected: PASS, including every existing test.
- [ ] **Step 6: Commit:** `[ADEVT-940] Server log: record agent session lifecycle, queued starts and transition outputs`.

#### 10b: Retention

**Files:**
- Create: `api/internal/service/server_log_retention.go`, `server_log_retention_test.go`
- Modify: `api/internal/service/system_setting.go` (the struct `:30`, `Set`'s key branch `:128`, three new methods beside `GetIssueSync:214`), `system_setting_test.go`
- Modify: `api/internal/handler/system_setting.go` (three handlers beside `GetIssueSync:420`), `system_setting_test.go`
- Modify: `api/cmd/server/main.go` (the reader beside `:195`, `SetServerLogRetentionReader` beside `:250`, the routes beside `:1234`, a trim ticker for the no-NATS case), `api/cmd/worker/main.go` (a periodic task beside `:372`)

**Interfaces:**
- Consumes: `model.ServerLogRetention`, `ParseServerLogRetention`, `config.ServerLog.Retention()`, the repository's `TotalBytes`, `DeleteOlderThan`, `DeleteOldest`.
- Produces:

```go
type ServerLogRetentionReader struct{ /* settings, defaults, logger */ }
func NewServerLogRetentionReader(settings SystemSettingRepositoryInterface, defaults model.ServerLogRetention, logger zerolog.Logger) *ServerLogRetentionReader
func (r *ServerLogRetentionReader) Effective(ctx context.Context) (model.ServerLogRetention, error)

type ServerLogTrimStore interface {
	TotalBytes(ctx context.Context) (int64, error)
	DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int, error)
	DeleteOldest(ctx context.Context, limit int) (int, int64, error)
}

const (
	ServerLogTrimInterval = 5 * time.Minute
	ServerLogTrimBudget   = 20 * time.Second
	serverLogTrimBatch    = 5000
)

type ServerLogTrimmer struct{ /* unexported */ }
func NewServerLogTrimmer(store ServerLogTrimStore, settings *ServerLogRetentionReader, now func() time.Time, budget time.Duration) *ServerLogTrimmer
// Trim applies the age limit, then the size limit, in batches, and stops at
// the budget. It reads the setting on every call.
func (t *ServerLogTrimmer) Trim(ctx context.Context) error

func (s *SystemSettingService) SetServerLogRetentionReader(r *ServerLogRetentionReader)
func (s *SystemSettingService) GetServerLogRetention(ctx context.Context, info *model.AuthInfo) (model.ServerLogRetention, error)
func (s *SystemSettingService) SetServerLogRetention(ctx context.Context, info *model.AuthInfo, v model.ServerLogRetention) (model.ServerLogRetention, error)
func (s *SystemSettingService) ResetServerLogRetention(ctx context.Context, info *model.AuthInfo) error

func (h *SystemSettingHandler) GetServerLogRetention(w http.ResponseWriter, r *http.Request)
func (h *SystemSettingHandler) SetServerLogRetention(w http.ResponseWriter, r *http.Request)
func (h *SystemSettingHandler) ResetServerLogRetention(w http.ResponseWriter, r *http.Request) // 204
```

**Decisions:**
- Everything here mirrors `github_issue_sync` layer for layer; read `issue_sync_settings.go` (model and service), the three `…IssueSync` service methods and handlers, and their tests, and follow them.
- The generic `PUT /admin/settings/{key}` must also validate this key: add the branch in `Set` beside the `SettingGitHubIssueSync` one.
- **`Trim`:** (1) `cutoff = now − MaxAgeDays days`; call `DeleteOlderThan(cutoff, 5000)` until it deletes fewer than 5000 or the budget ends. (2) `total = TotalBytes()`; while `total > MaxSizeMB << 20` and the budget has not ended, `DeleteOldest(5000)` and subtract what it freed; stop if it deleted nothing. A budget that ends is not an error.
- **Worker:** `scheduler.Add(workers.PeriodicTask{Name: "serverlog.retention", Interval: service.ServerLogTrimInterval, Fn: trimmer.Trim})`. It is its own task with its own budget, per `api/internal/workers/CLAUDE.md`.
- **API server without NATS** (the pipeline writes directly, and no worker can run): a goroutine with a `time.NewTicker(service.ServerLogTrimInterval)` that calls `Trim` and records a `Kind task`, `Trigger schedule`, `Name "serverlog.retention"` entry with its duration and outcome. With NATS the API server runs no trim.

- [ ] **Step 1: Write the failing tests.**

```go
// server_log_retention_test.go, with a fake store that keeps (id order, logged_at, size) rows in memory and counts calls
func TestServerLogRetentionReader_DefaultsWhenNothingSaved(t *testing.T)
func TestServerLogRetentionReader_SavedWins(t *testing.T)
func TestServerLogRetentionReader_InvalidStoredValueReadsAsDefaults(t *testing.T)
func TestServerLogRetentionReader_ReadErrorIsReturned(t *testing.T)
func TestServerLogTrimmer_DeletesPastAge(t *testing.T)            // 30-day limit: rows 31 days old go, 29 days stay
func TestServerLogTrimmer_DeletesOldestPastSize(t *testing.T)     // limit 16 MB, 20 MB stored in 1 MB rows: the 4 oldest go
func TestServerLogTrimmer_AgeThenSize(t *testing.T)               // both apply in one call
func TestServerLogTrimmer_ReadsSettingEveryRun(t *testing.T)      // change the saved setting between two Trim calls: the second uses the new limits
func TestServerLogTrimmer_StopsAtBudgetAndResumes(t *testing.T) {
	// 100 MB stored, limit 16 MB, the fake clock advances 15 s per DeleteOldest, budget 20 s
	// want: the first Trim makes exactly 2 DeleteOldest calls and returns nil with the store still over the limit;
	// repeated Trim calls bring it under the limit; no call asks for more than 5000 rows
}
func TestServerLogTrimmer_NothingToDelete(t *testing.T)           // an empty store: one DeleteOlderThan, one TotalBytes, no DeleteOldest

// system_setting_test.go (service), mirroring TestSystemSettingIssueSync_*
func TestSystemSettingServerLogRetention_NonAdminForbiddenAndWritesNothing(t *testing.T)
func TestSystemSettingServerLogRetention_SetGetReset(t *testing.T)
func TestSystemSettingServerLogRetention_SetRejectsInvalid(t *testing.T)       // {0, 1024} and {30, 8}
func TestSystemSettingSet_GenericKeyValidatesServerLogRetention(t *testing.T)  // Set(ctx, admin, "server_log_retention", `{"max_age_days":0,"max_size_mb":1024}`) wraps ErrValidation

// system_setting_test.go (handler), mirroring TestIssueSyncSettings_*, with a router like issueSyncRouter
func TestServerLogRetention_GetReturnsDefaultsWhenNothingSaved(t *testing.T)   // {"data":{"max_age_days":30,"max_size_mb":1024}}
func TestServerLogRetention_PutSavesAndGetReturnsIt(t *testing.T)
func TestServerLogRetention_PutRejectsInvalid(t *testing.T)                    // 400
func TestServerLogRetention_DeleteReturnsToDefaults(t *testing.T)              // 204, then GET gives the defaults
func TestServerLogRetention_NonAdminForbidden(t *testing.T)                    // 403 on all three
```

- [ ] **Step 2: Run to see them fail,** then **implement** model-to-handler.
- [ ] **Step 3: Wire.** Server: the reader from `serverLogCfg.Retention()`, `systemSettingService.SetServerLogRetentionReader(...)`, and the routes:

```go
r.Route("/server_log_retention", func(r chi.Router) {
	r.Get("/", systemSettings.GetServerLogRetention)
	r.Put("/", systemSettings.SetServerLogRetention)
	r.Delete("/", systemSettings.ResetServerLogRetention)
})
```

  placed before `r.Route("/{key}", …)`. Worker: its own reader and trimmer and the periodic task. Server: the ticker goroutine in the no-NATS branch from Task 8.
- [ ] **Step 4: Run.** `cd api && go test ./internal/service/ ./internal/handler/ -race && go build ./...`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-940] Server log: retention setting and trim`.

---

### Task 11: The read API

**Files:**
- Modify: `api/internal/repository/server_log.go`, `server_log_test.go`, `server_log_db_test.go`
- Create: `api/internal/service/server_log.go`, `server_log_test.go`
- Create: `api/internal/handler/server_log.go`, `server_log_test.go`
- Modify: `api/cmd/server/main.go` (construction; routes under `/admin` near `:1183` and under `/namespaces/{slug}` near `:885`)

**Interfaces:**
- Consumes: `model.ServerLogFilter`, `ServerLogPage`, `ServerLogStats`; `resolveNamespace` (`namespace_access.go:13`); `requireAdmin` (`system_setting.go:400`); `parseCursorLimit` (`handler/global.go:188`); `logQueue` from Task 8.
- Produces:

```go
// repository
func (r *ServerLogRepository) List(ctx context.Context, f model.ServerLogFilter) (*model.ServerLogPage, error) // newest first by id; Limit+1 rows read to set HasMore
func (r *ServerLogRepository) Get(ctx context.Context, id uuid.UUID) (*model.ServerLogEntry, error)            // model.ErrNotFound
func (r *ServerLogRepository) Stats(ctx context.Context) (model.ServerLogStats, error)                         // Pending left nil

// service
type ServerLogStore interface {
	List(ctx context.Context, f model.ServerLogFilter) (*model.ServerLogPage, error)
	Get(ctx context.Context, id uuid.UUID) (*model.ServerLogEntry, error)
	Stats(ctx context.Context) (model.ServerLogStats, error)
}
type ServerLogQueue interface{ Pending(ctx context.Context) (int64, error) }
type ServerLogDeps struct {
	Store      ServerLogStore
	Namespaces SourceRepoNamespaceLookup
	NSMembers  SourceRepoNamespaceMembers
	Queue      ServerLogQueue // nil without NATS
}
type ServerLogService struct{ d ServerLogDeps }
func NewServerLogService(d ServerLogDeps) *ServerLogService
// namespace: "" for all, "none" for entries without one, else a slug.
func (s *ServerLogService) ListSystem(ctx context.Context, info *model.AuthInfo, f model.ServerLogFilter, namespace string) (*model.ServerLogPage, error)
func (s *ServerLogService) GetSystem(ctx context.Context, info *model.AuthInfo, id uuid.UUID) (*model.ServerLogEntry, error)
func (s *ServerLogService) Stats(ctx context.Context, info *model.AuthInfo) (model.ServerLogStats, error)
func (s *ServerLogService) ListNamespace(ctx context.Context, info *model.AuthInfo, slug string, f model.ServerLogFilter) (*model.ServerLogPage, error)
func (s *ServerLogService) GetNamespace(ctx context.Context, info *model.AuthInfo, slug string, id uuid.UUID) (*model.ServerLogEntry, error)

// handler
const PathLogs = "logs"
type ServerLogServicer interface{ /* the five service methods above */ }
type ServerLogHandler struct{ svc ServerLogServicer }
func NewServerLogHandler(svc ServerLogServicer) *ServerLogHandler
func (h *ServerLogHandler) ListSystem(w http.ResponseWriter, r *http.Request)
func (h *ServerLogHandler) GetSystem(w http.ResponseWriter, r *http.Request)
func (h *ServerLogHandler) Stats(w http.ResponseWriter, r *http.Request)
func (h *ServerLogHandler) ListNamespace(w http.ResponseWriter, r *http.Request)
func (h *ServerLogHandler) GetNamespace(w http.ResponseWriter, r *http.Request)
```

**Decisions:**
- **Access.** System methods call `requireAdmin(info)`. Namespace methods call `resolveNamespace(ctx, d.Namespaces, d.NSMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)`: a non-member gets `ErrNotFound`, a member without the role `ErrForbidden`, a system admin passes. `ListNamespace` then **overwrites** `f.NamespaceID` with the namespace's ID and sets `f.NoNamespace = false`, whatever the caller sent. `GetNamespace` returns `ErrNotFound` unless the entry's `NamespaceID` equals the namespace's ID. `ListSystem` with a slug resolves it through `d.Namespaces.GetBySlug` (unknown slug: `ErrNotFound`).
- **`Stats`** adds `Pending` from `d.Queue` when it is not nil; a queue error leaves it nil and is logged, not returned.
- **Query parameters** (all optional): `from`, `to` (RFC 3339; `from` after `to` is a 400); `kind`, `actor_type`, `status_class` (comma-separated; `status_class` values `2xx`, `3xx`, `4xx`, `5xx`); `user`, `key_id`, `session_id` (UUIDs); `method` (upper-cased); `q` (trimmed, at most 200 runes; matched with `ILIKE` against `name` and `path`, with `%`, `_` and `\` escaped); `request_id`; `item`; `outcome` (`ok`, `error`); `namespace` (system endpoint only; ignored on the namespace endpoint); `cursor`, `limit` through `parseCursorLimit(q, model.MaxServerLogPageLimit)`, a missing limit meaning `model.DefaultServerLogPageLimit`. An unknown value in `kind`, `actor_type`, `status_class` or `outcome`, or an unparsable time or UUID, is a 400 with `CodeValidationError`.
- **Responses.** Lists: `writeJSON(w, 200, map[string]any{"data": entries, "meta": map[string]any{"cursor": <last entry's ID or "">, "has_more": page.HasMore}})`, as `github_issue.go` builds it, with `data` an empty array, never null, and each list entry's `Metadata` set to nil. Detail and stats: `writeData`. Errors: a `handleServerLogError` on the model of `handleSourceRepoError` (`source_repo.go:393`): `ErrNotFound` 404, `ErrForbidden` 403, `ErrValidation` 400, else a logged 500.
- **Routes.** Under `/admin`: `r.Route("/"+handler.PathLogs, func(r chi.Router) { r.Get("/", logs.ListSystem); r.Get("/stats", logs.Stats); r.Get("/{logId}", logs.GetSystem) })`. Under `/namespaces/{slug}`: `r.Route("/"+handler.PathLogs, func(r chi.Router) { r.Get("/", logs.ListNamespace); r.Get("/{logId}", logs.GetNamespace) })`. Neither adds a top-level segment, so `reservedSlugs` is unchanged.
- **`List`'s SQL** is built from the filter with numbered parameters: `id < $n` for the cursor, `namespace_id = $n` or `namespace_id IS NULL`, `kind = ANY($n)`, `actor_type = ANY($n)`, `status / 100 = ANY($n)`, `(session_id = $n OR conversation_id = $n)`, `ORDER BY id DESC LIMIT $n`.

- [ ] **Step 1: Write the failing repository tests** in `server_log_db_test.go`:

```go
func TestDB_ServerLog_ListOrdersByID(t *testing.T)          // write entries whose IDs are in time order but insert the oldest last: the list is newest ID first
func TestDB_ServerLog_ListCursorPages(t *testing.T)         // 5 entries, limit 2: pages of 2, 2, 1; HasMore true, true, false; no entry twice
func TestDB_ServerLog_ListFilters(t *testing.T)             // a table: one case per filter field, each selecting a known subset of ~12 seeded entries
func TestDB_ServerLog_ListNamespaceAndNone(t *testing.T)    // NamespaceID A returns only A's; NoNamespace returns only entries with none
func TestDB_ServerLog_ListQEscapesWildcards(t *testing.T)   // q "100%" matches only the path holding "100%", not every path
func TestDB_ServerLog_GetAndNotFound(t *testing.T)          // Get returns metadata; an unknown ID is model.ErrNotFound
func TestDB_ServerLog_Stats(t *testing.T)                   // total bytes, count, oldest time; an empty table gives zeros and a nil OldestAt
```

- [ ] **Step 2: Implement `List`, `Get`, `Stats`;** run each query shape through `scripts/pg-scratch.sh` with `PREPARE` (a list query with every filter set, and one with none); `make test-db`. Expected: PASS.
- [ ] **Step 3: Write the failing service tests** in `server_log_test.go` with in-file fakes (`fakeLogStore` records the filter it was given):

```go
func TestServerLogService_ListSystem_NonAdminForbidden(t *testing.T)
func TestServerLogService_ListSystem_NamespaceFilter(t *testing.T)       // "" leaves the filter open; "none" sets NoNamespace; "acme" sets NamespaceID; "ghost" is ErrNotFound
func TestServerLogService_ListNamespace_RoleRules(t *testing.T)          // owner ok, admin ok, system admin ok, member ErrForbidden, non-member ErrNotFound
func TestServerLogService_ListNamespace_FiltersByIDNotStoredSlug(t *testing.T) {
	// the caller sends f.NamespaceID = another namespace's ID and f.NoNamespace = true
	// want: the store received NamespaceID == acme's ID and NoNamespace == false
}
func TestServerLogService_GetNamespace_OtherNamespaceIsNotFound(t *testing.T) // an entry of namespace B, and one with no namespace: both ErrNotFound through /namespaces/acme
func TestServerLogService_Stats_AddsPending(t *testing.T)                // a queue returning 7: Pending == 7; a nil queue: nil; a failing queue: nil and no error
```

- [ ] **Step 4: Implement the service.**
- [ ] **Step 5: Write the failing handler tests** in `handler/server_log_test.go`, with a chi router that mounts the five routes as `main` does, the real `ServerLogService` over a fake store and fake namespace repositories (so the access rules are exercised through HTTP), and auth contexts like `sysAdminCtx()` and `sysUserCtx()` (`system_setting_test.go:95`):

```go
func TestServerLogHandler_AdminList_NonAdminForbidden(t *testing.T)        // GET /api/v1/admin/logs as a plain user: 403, body has CodeForbidden
func TestServerLogHandler_AdminList_Unauthenticated(t *testing.T)          // 401
func TestServerLogHandler_AdminList_Envelope(t *testing.T)                 // {"data":[…],"meta":{"cursor":"<last id>","has_more":true}}; no "metadata" key in list rows; an empty result is "data":[]
func TestServerLogHandler_AdminList_ParsesEveryFilter(t *testing.T)        // one request with every parameter set: the filter the store received matches field by field
func TestServerLogHandler_AdminList_BadParams(t *testing.T)                // table → 400: kind=foo, status_class=6xx, outcome=maybe, from=yesterday, from after to, user=notauuid, cursor=x, limit=-1
func TestServerLogHandler_AdminGet_ReturnsMetadata(t *testing.T)
func TestServerLogHandler_AdminStats(t *testing.T)
func TestServerLogHandler_NamespaceList_MemberForbidden(t *testing.T)      // a member with role "member": 403
func TestServerLogHandler_NamespaceList_NonMemberNotFound(t *testing.T)    // 404
func TestServerLogHandler_NamespaceList_OnlyOwnNamespace(t *testing.T)     // the store holds entries of acme, of other, and with no namespace; ?namespace=other and ?namespace=none change nothing: only acme's come back
func TestServerLogHandler_NamespaceGet_OtherNamespaceIs404(t *testing.T)   // an entry of "other" and one with no namespace: 404 each
func TestServerLogHandler_NamespaceList_SystemAdminAllowed(t *testing.T)
```

- [ ] **Step 6: Implement the handler, construct the service and handler in `main`** (`Store: serverLogRepo, Namespaces: namespaceRepo, NSMembers: namespaceMemberRepo, Queue: logQueue`) **and mount the routes.**
- [ ] **Step 7: Run.** `cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -race && go build ./...`, and `make test-db`. Expected: PASS.
- [ ] **Step 8: See it work** on the dev stack: `curl -s -H "Authorization: Bearer <admin token>" 'http://localhost:<port>/api/v1/admin/logs?kind=api&limit=3'` returns three entries and a cursor; the same call does not itself appear in the next response.
- [ ] **Step 9: Commit:** `[ADEVT-940] Server log: system and namespace read endpoints`.

---

### Task 12: Web client, hooks and pure helpers

**Files:**
- Create: `web/src/api/serverLogs.ts`, `web/src/hooks/useServerLogs.ts`
- Create: `web/src/utils/serverLogs.ts`, `web/src/utils/serverLogs.test.ts`

**Interfaces:**
- Produces (`web/src/api/serverLogs.ts`):

```ts
export type ServerLogKind = 'api' | 'action' | 'task'
export type ServerLogActorType = 'user' | 'api_key' | 'system_key' | 'agent_session' | 'assistant' | 'system' | 'anonymous'
export type ServerLogOutcome = 'ok' | 'error'
export type ServerLogStatusClass = '2xx' | '3xx' | '4xx' | '5xx'
export type ServerLogRange = '15m' | '1h' | '24h' | '7d'

export interface ServerLogEntry {
  id: string; time: string; kind: ServerLogKind; source: 'api' | 'worker'; name: string
  trigger?: string; outcome: ServerLogOutcome; error_key?: string; duration_ms: number
  request_id?: string; method?: string; path?: string; status?: number
  remote_addr?: string; user_agent?: string; attempt?: number
  actor_type: ServerLogActorType; user_id?: string; user_email?: string
  key_type?: string; key_id?: string; key_name?: string
  namespace_id?: string; namespace_slug?: string; project_id?: string
  work_item_id?: string; item_display_id?: string; session_id?: string; conversation_id?: string
  metadata?: Record<string, unknown>; size_bytes?: number
}

export interface ServerLogFilter {
  range?: ServerLogRange; from?: string; to?: string
  kind?: ServerLogKind[]; actor?: ServerLogActorType[]; status?: ServerLogStatusClass[]
  method?: string; outcome?: ServerLogOutcome; q?: string
  request?: string; item?: string; session?: string; user?: string; key?: string
  namespace?: string // a slug, or 'none'; system scope only
}

export type ServerLogScope = { kind: 'system' } | { kind: 'namespace'; slug: string }
export interface ServerLogPage { data: ServerLogEntry[]; meta: { cursor: string; has_more: boolean } }
export interface ServerLogStats { total_bytes: number; entries: number; oldest_at: string | null; pending: number | null }
export interface ServerLogRetention { max_age_days: number; max_size_mb: number }

export async function listServerLogs(scope: ServerLogScope, params: Record<string, string>, cursor?: string): Promise<ServerLogPage>
export async function getServerLog(scope: ServerLogScope, id: string): Promise<ServerLogEntry>
export async function getServerLogStats(): Promise<ServerLogStats>
export async function getServerLogRetention(): Promise<ServerLogRetention>
export async function setServerLogRetention(v: ServerLogRetention): Promise<ServerLogRetention>
export async function resetServerLogRetention(): Promise<void>
```

  Paths: system `/admin/logs`, `/admin/logs/${id}`, `/admin/logs/stats`; namespace `/namespaces/${slug}/logs` and `…/${id}` (no `nsPrefix`: these routes are not under `/{namespace}`); retention `/admin/settings/server_log_retention`.

- Produces (`web/src/utils/serverLogs.ts`, importing **types only** from the api module):

```ts
export const RETENTION_DAYS_MIN = 1, RETENTION_DAYS_MAX = 3650
export const RETENTION_MB_MIN = 16, RETENTION_MB_MAX = 1048576
/** URL params this module owns; a caller keeps every other param (e.g. tab). */
export const SERVER_LOG_PARAM_KEYS: readonly string[]
export function serverLogFilterFromParams(params: URLSearchParams): ServerLogFilter
export function serverLogFilterToParams(filter: ServerLogFilter): URLSearchParams
/** Writes filter into a copy of current, replacing only the owned keys. */
export function mergeServerLogParams(current: URLSearchParams, filter: ServerLogFilter): URLSearchParams
/** The API's query params: a range becomes from/to relative to now; the namespace is dropped for a namespace scope. */
export function serverLogApiParams(filter: ServerLogFilter, scope: ServerLogScope, now: Date): Record<string, string>
export function parseRetentionDays(text: string): number | null
export function parseRetentionMB(text: string): number | null
export function formatLogDuration(ms: number): string  // "38 ms", "1.2 s", "2 m 05 s"
export function formatLogBytes(bytes: number): string  // "412 MB", "1.3 GB", "900 KB"
/** What the "What" column shows: method + route for api, else the name. */
export function logSummary(entry: ServerLogEntry): string
```

  URL keys: `range`, `from`, `to`, `kind`, `actor`, `status`, `method`, `outcome`, `q`, `request`, `item`, `session`, `user`, `key`, `ns`, and `entry` (the open detail's ID, read and written by the view, listed in `SERVER_LOG_PARAM_KEYS` but not part of the filter). List values are comma-separated. The API names differ: `actor` → `actor_type`, `status` → `status_class`, `request` → `request_id`, `session` → `session_id`, `key` → `key_id`, `ns` → `namespace`. `range` and `from`/`to` are exclusive: a `range` in the URL wins and drops `from` and `to`. No default is ever written to the URL (so `docs/claude/url-default-filter-ready.md` does not apply).

- Produces (`web/src/hooks/useServerLogs.ts`):

```ts
export const serverLogKeys = {
  all: ['server-logs'] as const,
  list: (scope: ServerLogScope, filter: ServerLogFilter, live: boolean) => [...] as const,
  entry: (scope: ServerLogScope, id: string) => [...] as const,
  stats: ['server-logs', 'stats'] as const,
  retention: ['system-settings', 'server_log_retention'] as const,
}
export function useServerLogList(scope: ServerLogScope, filter: ServerLogFilter, opts: { live: boolean })
export function useServerLog(scope: ServerLogScope, id: string | undefined)
export function useServerLogStats()
export function useServerLogRetention()
export function useSetServerLogRetention()
export function useResetServerLogRetention()
```

  `useServerLogList` is a `useInfiniteQuery` on the model of `useIssueList` (`useGitHubIssues.ts:25`). `live` is part of the key, so switching it on starts a one-page query, and sets `refetchInterval: 5000`. The query function computes `serverLogApiParams(filter, scope, new Date())` on each fetch, so a `range` slides forward on every refresh. Saving or resetting the retention invalidates `serverLogKeys.stats`.

- [ ] **Step 1: Write the failing unit tests** in `web/src/utils/serverLogs.test.ts`:

```ts
describe('serverLogFilterFromParams', () => {
  it('reads every key', …)                         // one URL with all keys → the full filter
  it('drops unknown values', …)                    // kind=api,bogus → ['api']; status=9xx → undefined; outcome=maybe, range=1y, session=not-a-uuid, from=yesterday → all dropped
  it('prefers range over from and to', …)
  it('ignores params it does not own', …)          // tab=logs is not in the filter
})
describe('serverLogFilterToParams', () => {
  it('round-trips', …)                             // fromParams(toParams(f)) equals f for a full filter
  it('omits empty values', …)                      // {} → ''
})
describe('mergeServerLogParams', () => {
  it('keeps tab and replaces only its own keys', …) // current 'tab=logs&kind=api&entry=x', filter {outcome:'error'} → 'tab=logs&outcome=error' (entry is cleared with the filter)
})
describe('serverLogApiParams', () => {
  it('turns a range into from and to', …)          // range '1h', now 2026-12-13T14:00:00Z → from '2026-12-13T13:00:00.000Z', to absent
  it('renames keys for the API', …)                // actor → actor_type, status → status_class, request → request_id, session → session_id, key → key_id, ns → namespace
  it('drops the namespace for a namespace scope', …)
})
describe('parseRetentionDays / parseRetentionMB', () => {
  it.each(['', ' ', '0', '3651', '2.5', '-1', 'abc'])('refuses days %j', …)
  it.each(['15', '1048577', '1e3'])('refuses MB %j', …)
  it('accepts the bounds', …)                      // '1', '3650', '16', '1048576'
})
describe('formatLogDuration', …)                    // 38 → '38 ms', 1200 → '1.2 s', 125000 → '2 m 05 s'
describe('formatLogBytes', …)                       // 921600 → '900 KB', 432013312 → '412 MB', 1395864371 → '1.3 GB'
describe('logSummary', …)                           // api → 'PATCH /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}'; task → 'loom.close'; action → 'transition.start_session'
```

- [ ] **Step 2: Run to see them fail.** `cd web && npx vitest run src/utils/serverLogs.test.ts`. Expected: FAIL, module not found.
- [ ] **Step 3: Implement** the three modules.
- [ ] **Step 4: Run.** `cd web && npx vitest run src/utils/serverLogs.test.ts && npm run typecheck && npm run lint`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-940] Web: server log client, hooks and URL helpers`.

---

### Task 13: The shared logs view, the system page and navigation

**Files:**
- Create: `web/src/components/logs/ServerLogsView.tsx`, `ServerLogFilters.tsx`, `ServerLogDetailPanel.tsx`
- Create: `web/src/pages/SystemLogsPage.tsx`
- Modify: `web/src/utils/sidebarNav.ts:200-221`, `web/src/utils/navigationCatalog.test.ts:258-275`, `web/src/pages/SystemSettingsPage.tsx:15-25`, `web/src/App.tsx` (the `/admin` block, `:116-134`)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: everything from Task 12; `DataTable` and `Column<T>` (`components/ui/DataTable.tsx`); `Select`, `MultiSelect`, `Input`, `Button`, `Spinner`, `Toggle` (`components/ui/`); `useDebounce`; `localTimeFormatter` (`utils/localTime.ts`); `itemPath` (`utils/globalView.ts:31`); `getLocalizedError`; `useAdminNamespaces` (`hooks/useAdmin.ts`).
- Produces:

```tsx
export function ServerLogsView(props: { scope: ServerLogScope; showNamespaceFilter?: boolean }): JSX.Element
export function ServerLogFilters(props: { filter: ServerLogFilter; onChange: (patch: Partial<ServerLogFilter>) => void; showNamespaceFilter: boolean; search: string; onSearchChange: (text: string) => void }): JSX.Element
export function ServerLogDetailPanel(props: { scope: ServerLogScope; entryId: string; onClose: () => void; onFilter: (patch: Partial<ServerLogFilter>) => void }): JSX.Element
export default function SystemLogsPage(): JSX.Element   // match how its sibling pages export
```

**Decisions:**
- **`ServerLogsView`** owns the URL: `useSearchParams`, `serverLogFilterFromParams`, and writes with `setParams((prev) => mergeServerLogParams(prev, next), { replace: true })`, so the namespace page's `tab` survives. The search box is debounced 300 ms with the `knownQ` ref pattern of `GitHubIssuesPage.tsx:49-62`. The open entry is the `entry` param; changing a filter clears it.
- **Header row:** the title's sibling is a `Toggle` labelled `logs.autoRefresh`; while it is on, "Load more" is hidden.
- **Filters:** a time `Select` (any time, last 15 minutes, last hour, last 24 hours, last 7 days, custom); when custom, two `Input type="datetime-local"` for from and to, converted between the user's local time and UTC ISO strings; `MultiSelect`s for kind, actor and status; `Select`s for method (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`) and outcome; on the system page a namespace `Select` (all, no namespace, then each namespace from `useAdminNamespaces`); the search `Input`. Active `request`, `item`, `session`, `user` and `key` filters show as removable chips (a `Button` with an accessible name `logs.filter.remove` + the value).
- **Columns** (`DataTable` is `table-fixed`; "What" is the one flexible column; the others' widths sum to 39rem; check at 1280 px with the sidebar open per `docs/claude/datatable-column-widths.md`): Time `w-40` (`localTimeFormatter(i18n.language)`), Kind `w-20` (`hiddenBelow: 'xl'`), Actor `w-48`, What (flexible: `logSummary`, plus ` (try N)` when `attempt > 1`, plus the item's display ID as a link to `itemPath(...)` when the entry has `namespace_slug`, `item_display_id`; stop the click's propagation on the link), Result `w-24` (the status for `api`, else the translated outcome; red text for an error), Took `w-24` (`formatLogDuration`).
- **Actor cell:** `user_email` when there is one; else `key_name`; else the translated actor type. An `agent_session` or `assistant` entry shows `key_name` (it already reads `loom ADEVT-940`).
- **Row click** opens the detail; the open row is `activeRowIndex`.
- **Detail panel:** an `<aside aria-label={t('logs.detail.title')}>` to the right of the table from `lg` up (`lg:w-96 lg:shrink-0`), below it on narrower screens; pinned and capped with `max-h-(--app-fill-h) overflow-y-auto overscroll-contain` like `WorkItemDetailPage.tsx:774`. It loads the entry with `useServerLog` (for the metadata), lists every non-empty field as a definition list, shows the metadata as formatted JSON in a `<pre>`, links `item_display_id` to the item with `itemPath(...)` when the entry has a namespace slug, has a close button, and makes `request_id`, `item_display_id`, the session or conversation ID, the user and the key clickable: each calls `onFilter` with that one filter. A 404 for the entry (trimmed since the list loaded) shows `logs.detail.gone`.
- **States:** loading shows a centred `Spinner`; an error shows a `role="alert"` paragraph through `getLocalizedError` and keeps the query mounted; no rows shows `logs.empty`.
- **`SystemLogsPage`:** a heading, a slot where Task 14 mounts the retention card, then `<ServerLogsView scope={{ kind: 'system' }} showNamespaceFilter />`.
- **Navigation:** in `systemSettingsNavItems` add `{ to: `${base}/logs`, label: t('admin.sidebar.logs'), icon: ScrollText, end: false }` **as the last entry**; add `{ to: 'logs', label: t('admin.sidebar.logs'), icon: ScrollText }` last in `SystemSettingsPage.tsx`'s `navItems`; add `<Route path="logs" element={<SystemLogsPage />} />` in the `/admin` block of `App.tsx`. The command palette picks the entry up through `navigationCatalog.ts:146-149`; update `navigationCatalog.test.ts`'s expected label list by appending `'admin.sidebar.logs'`.
- **i18n keys** (append the group to the end of each locale file): `admin.sidebar.logs`, `logs.title`, `logs.autoRefresh`, `logs.empty`, `logs.loadError`, `logs.column.{time,kind,actor,what,result,took}`, `logs.filter.{time,anyTime,last15m,last1h,last24h,last7d,custom,from,to,kind,actor,status,method,anyMethod,outcome,anyOutcome,namespace,allNamespaces,noNamespace,search,remove,request,item,session,user,key}`, `logs.kind.{api,action,task}`, `logs.actor.{user,api_key,system_key,agent_session,assistant,system,anonymous}`, `logs.outcome.{ok,error}`, `logs.detail.{title,close,gone,metadata,field.*}` with one `field.*` key per entry field shown. English values are plain labels ("Logs", "Auto-refresh", "Last 15 minutes", "No namespace", "Search route, path or action…").

- [ ] **Step 1: Update `navigationCatalog.test.ts`** (append `'admin.sidebar.logs'` to the expected admin labels) and run it to see it fail: `cd web && npx vitest run src/utils/navigationCatalog.test.ts`.
- [ ] **Step 2: Add the navigation entries, the route and a first `SystemLogsPage`.** Run the test again. Expected: PASS.
- [ ] **Step 3: Add every i18n key to all nine files.** Run: `cd web && npx vitest run src/i18n/i18n.test.ts`. Expected: PASS (it fails on a missing key, an extra key, or a value left in English).
- [ ] **Step 4: Build the three components** as decided above.
- [ ] **Step 5: Check.** `cd web && npm run lint && npm run typecheck && npm test`. Expected: PASS.
- [ ] **Step 6: Look at it.** On the dev stack, open `/admin/logs` as the admin at 1280 px wide with the sidebar open: rows load, each filter narrows them and appears in the URL, reloading the URL restores the view, a row opens the panel, clicking the request ID in the panel filters to that request, auto-refresh adds new rows, and dark mode reads well. Open it as a non-admin: redirected away. Note what you saw in the task report.
- [ ] **Step 7: Commit:** `[ADEVT-940] Web: the logs view and System Settings → Logs`.

---

### Task 14: The retention card and the namespace Logs tab

**Files:**
- Create: `web/src/components/logs/LogRetentionCard.tsx`
- Modify: `web/src/pages/SystemLogsPage.tsx`, `web/src/pages/NamespaceSettingsPage.tsx` (`tabs` at `:230-238`, the tab bodies near `:516-530`)
- Modify: the nine `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `useServerLogRetention`, `useSetServerLogRetention`, `useResetServerLogRetention`, `useServerLogStats`, `parseRetentionDays`, `parseRetentionMB`, `formatLogBytes`, `ServerLogsView`; `useDirtyGuard` (`hooks/useDirtyGuard.tsx:14`).
- Produces: `export function LogRetentionCard(): JSX.Element`.

**Decisions:**
- **Card:** a `<section aria-label={t('logs.retention.title')}>` with two `Input`s (days, MB), the stats line, and Save and Reset buttons. The draft pattern is `IssueSyncSettingsCard`'s: a field absent from the draft shows the server's value; `canSave` needs a changed draft and both fields parsing; an unparsable field shows `logs.retention.daysRange` or `logs.retention.mbRange` as the `Input`'s `error`.
- **Save and Reset** use `await mutation.mutateAsync(...)` in a `try`/`catch` (not `mutate` callbacks). Success clears the draft and shows a green lucide `<Check>` beside the button for 2 s through a `saved` state cleared by `setTimeout`. Failure shows `getLocalizedError(err, t, 'logs.retention.saveError')` in a `role="alert"` paragraph. Reset is enabled always and returns the fields to the environment's defaults.
- **Unsaved edits:** `const { guard, modal } = useDirtyGuard(dirty)`; render `modal` once. The card has no navigation of its own to route through `guard`; the guard's page-leave protection is what it is used for.
- **Stats line** (from `useServerLogStats`): `logs.retention.now` with `{{size}}` (`formatLogBytes(total_bytes)`) and `{{count}}` (the number formatted with `toLocaleString(i18n.language)`); `logs.retention.oldest` with `{{time}}` when `oldest_at` is set; `logs.retention.pending` with `{{count}}` when `pending` is a number greater than 0.
- **Namespace tab:** add `...(canManage ? [{ key: 'logs', label: t('namespaces.tab.logs') }] : [])` as the last entry of `tabs`, and `{effectiveTab === 'logs' && <ServerLogsView scope={{ kind: 'namespace', slug: slug ?? '' }} />}` after the last tab body. No retention card, no namespace filter.
- **i18n keys:** `logs.retention.{title,days,mb,now,oldest,pending,save,reset,saved,saveError,daysRange,mbRange}`, `namespaces.tab.logs`. Keep `{{size}}`, `{{count}}` and `{{time}}` in every locale.

- [ ] **Step 1: Add the keys to all nine locale files** and run the i18n suite. Expected: PASS.
- [ ] **Step 2: Build the card, mount it in `SystemLogsPage`, add the namespace tab.**
- [ ] **Step 3: Check.** `cd web && npm run lint && npm run typecheck && npm test`. Expected: PASS.
- [ ] **Step 4: Look at it.** On the dev stack: change the days, save, see the check, reload and see the value; enter `0` and see the range error with Save disabled; Reset returns 30 and 1024. In a namespace's settings as its admin, the Logs tab lists only that namespace's entries and `?tab=logs&kind=api` survives a filter change; as a plain member, there is no Logs tab and `?tab=logs` falls back to General.
- [ ] **Step 5: Commit:** `[ADEVT-940] Web: log retention card and Namespace Settings → Logs`.

---

### Task 15: E2E

**Files:**
- Create: `test/e2e/tests/admin/server-logs.spec.ts`, `test/e2e/tests/projects/namespace-logs.spec.ts`
- Modify: `test/e2e/lib/api.ts`

**Interfaces:**
- Produces (`test/e2e/lib/api.ts`, in the file's existing style: each function calls `request.<verb>` with the bearer header and throws on a bad status):

```ts
export async function listServerLogs(request: APIRequestContext, adminToken: string, params?: Record<string, string>): Promise<{ data: any[]; meta: { cursor: string; has_more: boolean } }>
export async function listNamespaceServerLogs(request: APIRequestContext, token: string, slug: string, params?: Record<string, string>): Promise<{ data: any[]; meta: { cursor: string; has_more: boolean } }>
export async function setServerLogRetention(request: APIRequestContext, adminToken: string, v: { max_age_days: number; max_size_mb: number }): Promise<void>
export async function deleteServerLogRetention(request: APIRequestContext, adminToken: string): Promise<void>
```

**Decisions:**
- Entries are written asynchronously (API → NATS → worker → Postgres). Every test that needs an entry first waits for it through the API with `expect.poll(..., { timeout: 15000 })`, and sets `test.setTimeout(60000)`.
- Each test makes its own traffic with a marker it can find: a request to a path holding a `randomUUID()` (for example `GET /api/v1/default/projects/NOPE-<uuid>`, a 404 that is still logged), then filters by `q=<uuid>`.
- **`tests/admin/server-logs.spec.ts`** (the `admin` project; admin `storageState` as in `github-issue-sync.spec.ts:9-18`; `test.describe.configure({ mode: 'serial' })`; `afterEach` calls `deleteServerLogRetention`):
  1. *lists, filters and shows detail*: make the marked request; poll until it is listed; open `/admin/logs?q=<uuid>`; the table shows one row with `GET` and `404`; click it; `getByRole('complementary', { name: 'Log entry', exact: true })` shows the path and the request ID; click the request ID; the URL gains `request=`.
  2. *filters live in the URL*: pick "Errors" in the outcome select; the URL has `outcome=error`; reload; the select still shows it.
  3. *does not record its own reads*: after loading the page, `listServerLogs(request, token, { q: 'admin/logs' })` returns no entry whose `name` starts with `/api/v1/admin/logs`.
  4. *retention saves and resets*: in the region `Retention`, set days to `7`, save, see the saved check; `GET` through the API shows `max_age_days: 7`; type `0`, see the range error and a disabled Save; Reset; the field shows `30`.
  5. *a non-admin cannot open it*: a second context signed in as the `testUser` fixture goes to `/admin/logs` and is redirected; `GET /api/v1/admin/logs` with that token answers 403.
- **`tests/projects/namespace-logs.spec.ts`** (the `namespace` project, by its file name; `beforeEach` `api.enableNamespaces`): create two namespaces `logs-a-<hex>` and `logs-b-<hex>`; add `testUser` to A with role `admin` and to B with role `member`; make one marked request against each namespace's routes (`GET /api/v1/namespaces/<slug>/members` with the admin token).
  1. *an admin sees only their namespace*: poll `listNamespaceServerLogs(A)` until A's marked entry is there; open `/<A>/settings?tab=logs`; A's row is shown; the API list for A holds no entry with `namespace_slug` other than A's, and none without one.
  2. *a plain member has no tab and no access*: open `/<B>/settings?tab=logs` as `testUser`: no `Logs` tab, the General tab is shown; `listNamespaceServerLogs(B)` with `testUser`'s token throws with status 403.
  3. *another namespace's entry is a 404*: take an entry ID from A; `GET /api/v1/namespaces/<B>/logs/<id>` with the admin token answers 404.
- Locators follow `test/e2e/CLAUDE.md`: regions by role and name, `getByLabel(..., { exact: true })`, arm `waitForResponse` before asserting an absence.

- [ ] **Step 1: Add the four API helpers.**
- [ ] **Step 2: Write both specs.**
- [ ] **Step 3: Run them in a private Docker stack** per `docs/claude/e2e-one-spec-docker.md`, each command through `loom job run --mem 4 --lock weaver-e2e`, with `--workers=2`: build, `up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub`, `--project=setup`, then `--project=admin --no-deps tests/admin/server-logs.spec.ts`, then `--project=chromium-setup --no-deps` and `--project=namespace --no-deps tests/projects/namespace-logs.spec.ts`, then `down -v --rmi local --remove-orphans`. Expected: all tests pass. If the disk is full (`/tb` often is), stop and report rather than pruning shared caches.
- [ ] **Step 4: Commit:** `[ADEVT-940] E2E: system and namespace Logs pages`.

---

### Task 16: Docs and rules

**Files:**
- Modify: `docs/ARCHITECTURE.md` (a new `### Server activity log` section after `### Transition actions`, and the services table if it lists streams)
- Create: `api/internal/serverlog/CLAUDE.md`, `api/internal/middleware/CLAUDE.md`
- Modify: `api/internal/workers/CLAUDE.md`
- Create: `docs/claude/adding-a-server-log-capture-point.md`; Modify: `docs/claude/INDEX.md`
- Modify: `.env.template`, `README.md` (wherever `ISSUE_SYNC_*` is documented)

`api/CLAUDE.md` and `web/CLAUDE.md` are within 25 bytes of their 20,000-byte budget: **add nothing to either.**

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** Describe, as facts: the `server_logs` table and why it has no foreign keys; the entry's fields; what is captured (the two capture tables of the spec, with the real function names) and what is left out (bodies, headers, query strings, unlisted path parameters, health and metrics routes, the log's own reads, the server's health probes); how an entry gets its namespace (URL, else the caller's session item, else the task event's project or item, else none) and that a refused request keeps the URL's namespace; the pipeline (`Record` → resolver → `LogSink`), the `WEAVER_LOGS` stream and the worker's consumer, the direct path without `NATS_URL`; drops and where each process reports them; retention (the setting, the env defaults, the trim, who runs it); both APIs with their parameters; the two pages.
- [ ] **Step 2: Package rules**, each in the repo's rule shape (bold what, why in a clause, what breaks, **Enforced** by a named test or **Convention**), with the first line `# <dir path>` and a fact line:
  - `api/internal/serverlog/CLAUDE.md`: never make `Record` wait (**Enforced** by `TestPipeline_RecordNeverBlocks`); keep `NamespaceSlug` and `NamespaceID` set together and clear both when the namespace is unknown (**Enforced** by `TestResolver_UnknownSlugLeavesNoNamespace` and `TestResolver_LookupErrorLeavesEntryWithoutNamespace`); add a destination as a new `LogSink`, never inside capture; keep the log stream's subject outside `weaver.>` (**Enforced** by `TestEnsureStream_DoesNotOverlapWeaverStream`).
  - `api/internal/middleware/CLAUDE.md`: never copy a body, a header other than `User-Agent`, or a query value into an entry (**Enforced** by `TestLogging_NeverStoresSecrets`); add a URL parameter to `safePathParams` only when it can never hold a secret, and leave it off otherwise (**Enforced** by `TestLogging_UnlistedParamIsRedacted`); add a route to the skip list only for the log's own reads and health or metrics routes.
  - `api/internal/workers/CLAUDE.md`: never run the log consumer as a `Task` or register it with the dispatcher, because each write would then record a task entry that is itself written (**Convention** — a log that fills with its own writes).
- [ ] **Step 3: The guide** `docs/claude/adding-a-server-log-capture-point.md`: when an action needs an entry; pass IDs you hold and let the resolver look up the rest; `recordActivity` with a nil-safe recorder in a `Deps` field; choosing `Name`, `Trigger`, `Outcome`, `ErrorKey`; the "exactly one entry per outcome" rule; the test to write; the wiring line in each `main`. List it in `docs/claude/INDEX.md`.
- [ ] **Step 4: Env docs.** Add `SERVER_LOG_MAX_AGE_DAYS=30`, `SERVER_LOG_MAX_SIZE_MB=1024`, `SERVER_LOG_QUEUE_MAX_MB=256` to `.env.template` in its comment style, and to the README's environment section.
- [ ] **Step 5: Lint the docs.** Run: `make lint-docs`. Expected: PASS (it checks links, paths, test names and the size budgets).
- [ ] **Step 6: Commit:** `[ADEVT-940] Docs: the server activity log`.

---

### Task 17: The whole suite

- [ ] **Step 1:** `make test` (through loom: `--mem 4`, `GOFLAGS=-p=2`). Expected: PASS. Read the coverage lines for `internal/serverlog`, `internal/middleware`, `internal/workers`, `internal/service`, `internal/handler`, `internal/repository`: each at 80% or more. Where a new path is uncovered for a recorded reason (a goroutine's shutdown race, a NATS error only a broken server gives), say why in the test file.
- [ ] **Step 2:** `make test-db`. Expected: PASS.
- [ ] **Step 3:** `make test-e2e` (through loom: `--lock weaver-e2e --mem 4`). Expected: PASS. A failure in a spec this plan did not touch is reported with its output, not fixed here unless this branch caused it.
- [ ] **Step 4:** Walk the spec's acceptance list (the work item's thirteen criteria) and, for each, name the test that proves it. Two differ from the item's wording by the owner's later decisions and are met as decided: the log's own read endpoints are not recorded, and entries reach Postgres through NATS when `NATS_URL` is set.
- [ ] **Step 5:** Fix what failed, re-run what you fixed, and commit: `[ADEVT-940] Server log: fixes from the full suite`.
