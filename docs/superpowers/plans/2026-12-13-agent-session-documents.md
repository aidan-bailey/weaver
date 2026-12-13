# A Session's Design Document and Plan in Weaver: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show an agent session's design document and implementation plan beside the chat on the Agents workspace, keep a copy of each in Weaver, and show the copies in a Documents tab on the item page, live and after close.

**Architecture:** Loom already names a session's documents (`flows` on the session object) and serves each as a parsed tree (`GET /sessions/{id}/flow/doc`). A new relay passes that read through for the side panel's Design and Plan tabs. A new worker task, `loom.documents`, copies each document into object storage when loom reports it changed, with one row per document in a new table; the close's `copying` step takes a last copy. Two read routes serve the stored copies to a new Documents tab on the item page.

**Tech Stack:** Go (chi, database/sql, zerolog), Postgres, object storage (`storage.Storage`), React with TanStack Query, Vitest, Playwright against the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-13-agent-session-documents-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-690]`. Never add a `Co-Authored-By` trailer (the hook that rejects it is not installed in this worktree, so nothing will stop you). Stage and commit by path, never `git add -A` or `git commit -a`.
- Edit only under this worktree's root. Never touch the main checkout.
- This machine has no mise: run Go, npm and make through `nix develop -c …`. Every build, test, lint or typecheck goes through the loom queue, in the foreground, with an explicit memory claim: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<cmd>'` (`--mem 4` and `--lock weaver-e2e` for `make test-e2e`).
- A relay of a loom route never goes through `relayError`: a loom 404 must leave the session's row live (`docs/claude/session-written-html.md`).
- A document's text is never logged. Log the row id, kind and path.
- A stored copy is never deleted or emptied because loom stopped reporting the document.
- A document is drawn as elements and text nodes through `LoomMarkdown`, never as HTML.
- Query keys for document bodies are rooted outside `projects` and outside `agentSessionQueryKey`: `agent-document` (live) and `agent-stored-document` (stored).
- Web: every string in all nine locale files (`web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`), added line by line (never load and dump the JSON: `en.json` groups its keys with blank lines); no native `title` tooltips (use `Tooltip`); every request and query key of a workspace component through `paneNamespace`; API errors through `getLocalizedError`; only pure, client-free modules under Vitest.
- Go: interfaces live in the package that uses them; wrap every returned error with context; user-facing errors are `model.NewKeyedError`; log through `log.Ctx(ctx)`; times in UTC.
- Error keys, once named here, are final: `agent_document_unavailable`, `agent_document_unreadable`, `agent_document_invalid`, `agent_document_not_found`.

## Review Focus

Inputs the spec implies and a user will meet; each has its test in the task named.

1. **A `flows` value that isn't a list of flows** (a string, an object, entries missing fields, from an older or newer loom): no documents, and the session view, the sync and the close carry on. Tasks 4 and 7.
2. **A document path with characters that need escaping** (a space, `%`, `#`, non-ASCII): the storage key round-trips, and the relay sends `plan` intact. Tasks 1, 4 and 7.
3. **A `flows[].updated` with nanoseconds**, which Postgres keeps only to the microsecond: the document must not be re-copied on every run. Task 4.
4. **The worker and the close copying the same session at once**: the failure memory is shared between two goroutines and must be guarded. Task 4 (run with `-race`).
5. **A stored body whose `blocks` is `null` or missing** (a document loom cut to nothing): the view shows an empty document, not a crash. Tasks 8 and 10.

## File Structure

**Create**

| File | Responsibility |
|---|---|
| `api/internal/database/migrations/<next>_loom_session_documents.{up,down}.sql` | the table |
| `api/internal/repository/loom_session_document.go` (+ `_test.go`, `_db_test.go`) | the table's queries |
| `api/internal/service/agent_session_documents.go` (+ `_test.go`) | the documents rule, `copyDocuments`, `SyncDocuments`, `Document`, `ListDocuments`, `StoredDocument` |
| `web/src/utils/agentDocuments.ts` (+ `.test.ts`) | the documents rule and query keys, pure |
| `web/src/components/agent/AgentDocument.tsx` | `AgentDocumentView`, `AgentDocumentBody` |
| `web/src/components/agent/ItemDocuments.tsx` | the item page's Documents tab body |
| `test/e2e/tests/workitems/agents-workspace-documents.spec.ts` | the E2E spec |

**Modify:** `api/internal/loom/client.go`, `api/internal/model/loom_session.go`, `api/internal/service/agent_session.go` (interface, deps, error keys), `api/internal/service/agent_session_close.go`, `api/internal/handler/agent_session.go`, `api/cmd/server/main.go`, `api/cmd/worker/main.go`, `api/internal/workers/CLAUDE.md`, `web/src/api/loomTypes.ts`, `web/src/api/agentSessions.ts`, `web/src/hooks/useAgentSession.ts`, `web/src/utils/agentPanel.ts`, `web/src/hooks/useWorkspacePanel.ts` (only if a type needs it), `web/src/components/agent/{AgentSidePanel,AgentItemHeader,LoomMarkdown}.tsx`, `web/src/pages/{AgentWorkspacePage,WorkItemDetailPage}.tsx`, the nine locale files, `web/src/i18n/i18n.test.ts`, `test/e2e/stubs/loom/server.mjs`, `test/e2e/lib/loom.ts`, `docs/ARCHITECTURE.md`, and the test files beside each.

---

### Task 1: The loom client reads a flow document

**Files:**
- Modify: `api/internal/loom/client.go` (beside `Diff`), `api/internal/service/agent_session.go` (`LoomClient`)
- Modify (fakes): `api/internal/service/agent_session_test.go` (`asFakeLoom`), `api/internal/handler/agent_session_test.go` (`ashLoom`)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces: `func (c *Client) FlowDoc(ctx context.Context, id int64, plan, doc string) (json.RawMessage, error)`; `LoomClient` gains the same method.
- Produces (fakes): `asFakeLoom` fields `docs map[string]string`, `docErrs map[string]error`, `docCalls []string`, all keyed and logged as `plan + "|" + doc`, the maps made in `newASFakeLoom`; an unknown key answers `&loom.RejectedError{Status: 409, Message: "no flow"}`. `ashLoom` fields `docRaw string`, `docErr error`, `docArgs []string` (each call appends `plan + "|" + doc`).

- [ ] **Step 1: Write the failing test** `TestFlowDoc` in `client_test.go`, modelled on `TestDiff`:

```go
func TestFlowDoc(t *testing.T) {
	s, c := newStub(t)
	ctx := context.Background()
	body := `{"path":"docs/superpowers/specs/a b-design.md","blocks":[{"t":"p"}],"cut":false}`
	s.on("GET", "/api/v1/sessions/7/flow/doc", 200, body)
	raw, err := c.FlowDoc(ctx, 7, "docs/superpowers/specs/a b-design.md", "spec")
	if err != nil || string(raw) != body {
		t.Fatalf("flow doc: %q, %v", raw, err)
	}
	if got := s.lastQuery.Get("plan"); got != "docs/superpowers/specs/a b-design.md" {
		t.Fatalf("plan sent as %q", got)
	}
	if got := s.lastQuery.Get("doc"); got != "spec" {
		t.Fatalf("doc sent as %q", got)
	}
	s.on("GET", "/api/v1/sessions/8/flow/doc", 409, `{"error":"no flow p.md in /w"}`)
	var rej *RejectedError
	if _, err := c.FlowDoc(ctx, 8, "p.md", "plan"); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "no flow p.md in /w" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/flow/doc", 404, `{"error":"x"}`)
	if _, err := c.FlowDoc(ctx, 9, "p.md", "plan"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/flow/doc", 504, ``)
	if _, err := c.FlowDoc(ctx, 10, "p.md", "plan"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
	s.on("GET", "/api/v1/sessions/11/flow/doc", 200, `{"path":"p.md","blocks":[{"t":"p"`)
	if raw, err := c.FlowDoc(ctx, 11, "p.md", "plan"); !errors.Is(err, ErrInvalidBody) || raw != nil {
		t.Fatalf("cut body: %q, %v", raw, err)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `loom job run -d "loom client FlowDoc" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run TestFlowDoc -race -v'`
Expected: FAIL, `c.FlowDoc undefined`.

- [ ] **Step 3: Implement `FlowDoc`** in `client.go` after `Diff`: a `const flowDocPath = "/flow/doc"` with the same "loom's to name" comment, the query as `url.Values{"plan": {plan}, "doc": {doc}}` through `do`, and `Diff`'s `json.Valid` check returning `ErrInvalidBody`.

- [ ] **Step 4: Add `FlowDoc` to `LoomClient`** and to both fakes with the fields in Interfaces. `asFakeLoom.FlowDoc` appends to `docCalls` (not to `calls`), returns `docErrs[key]` when set, else `docs[key]`, else the 409. `ashLoom.FlowDoc` appends to `docArgs` and returns `docErr` or `docRaw`.

- [ ] **Step 5: Run the three packages**

Run: `loom job run -d "api loom+service+handler" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ ./internal/service/ ./internal/handler/ -race'`
Expected: PASS (`ok` for all three).

- [ ] **Step 6: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session_test.go
git commit -m "[ADEVT-690] Loom client: read a flow document"
```

---

### Task 2: The document relay

**Files:**
- Create: `api/internal/service/agent_session_documents.go`
- Modify: `api/internal/service/agent_session.go` (error constructors beside `errAgentDiffUnreadable`), `api/internal/handler/agent_session.go`, `api/cmd/server/main.go` (route beside `/diff`), `api/internal/handler/agent_session_test.go` (`ashEnv.serve`'s router, tests), the nine locale files
- Test: `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: `LoomClient.FlowDoc`, `ashLoom.docRaw/docErr/docArgs` (Task 1).
- Produces: `func (s *AgentSessionService) Document(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, plan, doc string) (json.RawMessage, error)`; `func (h *AgentSessionHandler) Document(w http.ResponseWriter, r *http.Request)`; route `GET …/agent-session/document?plan=&doc=`, answering `{"data": <loom's JSON>}`.
- Produces (errors): `errAgentDocumentUnavailable()` = `model.ErrNotFound`, `"agent_document_unavailable"`, `"loom can't serve this session's documents"`; `errAgentDocumentUnreadable()` = `model.ErrUnavailable`, `"agent_document_unreadable"`, `"loom's document is too large to read"`; `errAgentDocumentInvalid()` = `model.ErrValidation`, `"agent_document_invalid"`, `"plan is required and doc must be spec or plan"`.

- [ ] **Step 1: Write the failing handler tests** (router: add `r.Get("/document", e.h.Document)` to `ashEnv.serve` first, or they 404 for the wrong reason):

```go
const ashDocURL = ashBase + "/document?plan=docs%2Fsuperpowers%2Fspecs%2Fa-design.md&doc=spec"

func TestAgentSessionHandler_Document_RelaysLoomsJSON(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	e.loom.docRaw = `{"path":"docs/superpowers/specs/a-design.md","blocks":[],"cut":false}`
	w := e.serve(http.MethodGet, ashDocURL, "", viewer)
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["path"] != "docs/superpowers/specs/a-design.md" {
		t.Fatalf("document: %d %s", w.Code, w.Body.String())
	}
	if len(e.loom.docArgs) != 1 || e.loom.docArgs[0] != "docs/superpowers/specs/a-design.md|spec" {
		t.Fatalf("loom was asked for %v", e.loom.docArgs)
	}
}

func TestAgentSessionHandler_Document_BadQueryIs400AndLoomIsNotCalled(t *testing.T) {
	e := newASHEnv(t, true)
	viewer := e.user(model.ProjectRoleViewer)
	e.startAgent(t)
	for _, q := range []string{"?plan=p.md&doc=record", "?plan=&doc=spec", "?doc=plan", "?plan=p.md"} {
		w := e.serve(http.MethodGet, ashBase+"/document"+q, "", viewer)
		if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "agent_document_invalid" {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
	if len(e.loom.docArgs) != 0 {
		t.Fatalf("loom was called: %v", e.loom.docArgs)
	}
}

func TestAgentSessionHandler_Document_Loom404LeavesTheSessionLive(t *testing.T) // as TestAgentSessionHandler_Diff_Loom404LeavesTheSessionLive, with e.loom.docErr = loom.ErrNotFound, the URL ashDocURL and the key "agent_document_unavailable"

func TestAgentSessionHandler_Document_LoomErrors(t *testing.T) // table, as TestAgentSessionHandler_Diff_LoomErrors: &loom.RejectedError{Status: 409, Message: "no flow"} -> 409 "loom_rejected"; loom.ErrInvalidBody -> 503 "agent_document_unreadable"; loom.ErrUnreachable and loom.ErrUnauthorized -> the status and key /turns answers for the same error"

func TestAgentSessionHandler_Document_NonMemberIs404(t *testing.T) // e.user("") -> 404, loom not called
```

- [ ] **Step 2: Run and see them fail**

Run: `loom job run -d "handler Document tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestAgentSessionHandler_Document -race -v'`
Expected: FAIL, `e.h.Document undefined`.

- [ ] **Step 3: Implement.** The three error constructors in `agent_session.go`. `Document` in `agent_session_documents.go`: `s.active(…, agentReadRoles)` first (so a caller without access gets the access error), then the query check (`plan == ""`, or `doc` not `"spec"` or `"plan"`, is `errAgentDocumentInvalid()`), then `s.loom.FlowDoc`, mapped exactly as `Diff` maps its errors with the document keys. Its doc comment says, as `Diff`'s does, that it never ends the row and why. The handler copies `Diff`'s, reading `r.URL.Query().Get("plan")` and `.Get("doc")`, with the log message `"failed to read agent session document"`. Register `r.Get("/document", agentSessions.Document)` after `/diff` in `main.go`.

- [ ] **Step 4: Add the `errors.*` strings** to all nine locale files, each beside `errors.agent_diff_unreadable`, translated:

```
"errors.agent_document_unavailable": "Loom can't serve this session's documents.",
"errors.agent_document_unreadable": "This document is too large for Weaver to read.",
"errors.agent_document_invalid": "That isn't a document of this session.",
```

- [ ] **Step 5: Run the handler package and the locale suite**

Run: `loom job run -d "handler + i18n" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ -race && cd ../web && npm ci && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS for both Go packages; Vitest reports the `i18n completeness` suite passing.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/agent_session_documents.go api/internal/service/agent_session.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-690] Relay a session's design and plan from loom"
```

---

### Task 3: The table and its repository

**Files:**
- Create: the migration pair (`nix develop -c make migrate-new name=loom_session_documents`), `api/internal/repository/loom_session_document.go`, `loom_session_document_test.go`, `loom_session_document_db_test.go`
- Modify: `api/internal/model/loom_session.go`

**Interfaces:**
- Produces (model):

```go
const (
	LoomDocumentDesign = "design"
	LoomDocumentPlan   = "plan"
)

// LoomSessionDocument is Weaver's copy of one document a session wrote.
type LoomSessionDocument struct {
	ID               uuid.UUID
	LoomSessionRowID uuid.UUID
	Kind             string     // LoomDocumentDesign or LoomDocumentPlan
	Path             string     // from the worktree's top level
	Title            string     // the flow's title, may be empty
	FlowPlan         string     // the plan value the document was read with
	LoomUpdatedAt    *time.Time // the flow's updated when the copy was taken
	Cut              bool
	Bytes            int64
	StorageKey       string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}
```

- Produces (repository): `type LoomSessionDocumentRepository struct{ db *sql.DB }`, `NewLoomSessionDocumentRepository(db *sql.DB)`, with
  - `Upsert(ctx context.Context, d *model.LoomSessionDocument) error`: sets `d.ID`, `d.CreatedAt`, `d.UpdatedAt` from `RETURNING`.
  - `ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionDocument, error)`
  - `ListForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSessionDocument, error)`: every document of the item's sessions.
  - `GetForItem(ctx context.Context, documentID, workItemID uuid.UUID) (*model.LoomSessionDocument, error)`: `model.ErrNotFound` when the document is not one of that item's sessions'.

- [ ] **Step 1: Create the migration.** Up:

```sql
-- Weaver's copy of the design document and plan a loom agent session wrote: one row per document,
-- replaced as it changes. The body is in object storage at storage_key.
CREATE TABLE loom_session_documents (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    loom_session_row_id UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE,
    kind                TEXT NOT NULL CHECK (kind IN ('design', 'plan')),
    path                TEXT NOT NULL,
    title               TEXT NOT NULL DEFAULT '',
    flow_plan           TEXT NOT NULL,
    loom_updated_at     TIMESTAMPTZ,
    cut                 BOOLEAN NOT NULL DEFAULT false,
    bytes               BIGINT NOT NULL DEFAULT 0,
    storage_key         TEXT NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (loom_session_row_id, kind, path)
);
```

Down: `DROP TABLE IF EXISTS loom_session_documents;`

- [ ] **Step 2: Write the failing query-shape tests** in `loom_session_document_test.go`, as `loom_session_chat_test.go` does (`strings.Contains` on the query constants):

```go
func TestUpsertDocumentQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ON CONFLICT (loom_session_row_id, kind, path) DO UPDATE",
		"updated_at = now()",
		"RETURNING id, created_at, updated_at",
	} { /* strings.Contains(upsertDocumentQuery, want) */ }
}

func TestListDocumentsForItemQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"JOIN loom_sessions s ON s.id = d.loom_session_row_id",
		"WHERE s.work_item_id = $1",
		"ORDER BY s.created_at DESC, d.kind, d.loom_updated_at DESC NULLS LAST, d.path",
	} { /* listDocumentsForItemQuery */ }
}

func TestGetDocumentForItemQuery_Shape(t *testing.T) {
	// getDocumentForItemQuery contains "WHERE d.id = $1 AND s.work_item_id = $2"
}
```

`ListBySession` orders `kind, loom_updated_at DESC NULLS LAST, path` (`design` sorts before `plan`).

- [ ] **Step 3: Run and see them fail**

Run: `loom job run -d "repository document tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "Document" -race -v'`
Expected: FAIL, undefined query constants.

- [ ] **Step 4: Implement the model and the repository**, following `loom_session_chat.go` (a column-list constant, one row scanner, `sql.ErrNoRows` to `model.ErrNotFound`, every time `.UTC()`, errors wrapped).

- [ ] **Step 5: Write `TestDB_LoomSessionDocument_UpsertReplacesAndScopesToItem`** in `loom_session_document_db_test.go` (`db := dbtest.Migrated(t)`, `seedLabelWorld`, then insert two `loom_sessions` rows by hand, one per item): an upsert returns an id; a second upsert of the same (row, kind, path) with a new title keeps the id and `created_at`, changes `updated_at` and the title; `ListForItem` returns only the first item's documents, design before plan; `GetForItem` with the other item's id is `model.ErrNotFound`.

- [ ] **Step 6: Check the queries against Postgres** as `docs/claude/checking-sql-against-postgres.md` says (`scripts/pg-scratch.sh`, `PREPARE` each of the four queries). Expected: each `PREPARE` succeeds.

- [ ] **Step 7: Run the package, and the DB tests**

Run: `loom job run -d "repository tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/database/... -race'`
Expected: PASS.
Run: `loom job run -d "test-db" --mem 3 -- nix develop -c make test-db`
Expected: PASS, with `TestDB_LoomSessionDocument_UpsertReplacesAndScopesToItem` among the tests run.

- [ ] **Step 8: Commit** the migration pair, the model and the three repository files: `[ADEVT-690] Store session documents: table and repository`.

---

### Task 4: Copying documents (the rule, `copyDocuments`, `SyncDocuments`)

**Files:**
- Modify: `api/internal/service/agent_session_documents.go`, `api/internal/service/agent_session.go` (`AgentDocumentRepository`, `AgentSessionDeps.Documents`, the service's `documents` and `docSkips` fields, the constructor), `api/internal/service/agent_session_close.go` (`documentKey` beside `conversationKey`)
- Modify (fakes): `api/internal/service/agent_session_test.go` (`asFakeDocuments`, `asEnv.docs`, `e.deps`)
- Test: `api/internal/service/agent_session_documents_test.go`

**Interfaces:**
- Consumes: `LoomClient.FlowDoc`, `asFakeLoom.docs/docErrs/docCalls` (Task 1); `model.LoomSessionDocument` (Task 3).
- Produces:

```go
// AgentDocumentRepository (*repository.LoomSessionDocumentRepository)
type AgentDocumentRepository interface {
	Upsert(ctx context.Context, d *model.LoomSessionDocument) error
	ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionDocument, error)
	ListForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSessionDocument, error)
	GetForItem(ctx context.Context, documentID, workItemID uuid.UUID) (*model.LoomSessionDocument, error)
}

// in AgentSessionDeps
Documents AgentDocumentRepository

// agentDocumentsBudget is how long one loom.documents run spends copying before it leaves the rest to the next run.
const agentDocumentsBudget = time.Minute

// sessionDocument is one document loom reports for a session.
type sessionDocument struct{ Kind, Path, Title, FlowPlan, Doc, Updated string }

func sessionDocuments(raw json.RawMessage) []sessionDocument
func documentKey(rowID uuid.UUID, kind, path string) string // archiveKey(rowID, "documents/"+kind+"/"+url.PathEscape(path)+".json")

// copyDocuments copies the session's changed documents. It reports false only when loom could not be reached.
func (s *AgentSessionService) copyDocuments(ctx context.Context, row *model.LoomSession, raw json.RawMessage, deadline time.Time) bool

func (s *AgentSessionService) SyncDocuments(ctx context.Context) error
```

- Produces (fake): `asFakeDocuments{rows []model.LoomSessionDocument; upsertErr error}` implementing the interface; `Upsert` replaces on (row, kind, path) keeping `ID` and `CreatedAt`, else assigns `uuid.New()`; lists return in the real queries' order.

**The rule** (`sessionDocuments`): decode only `flows` from the session JSON, each flow as `{plan, spec, title, stage, updated, unreadable string}`. Anything that doesn't decode (no `flows`, `null`, a string, an object) is no documents. Per flow with `unreadable == ""`, in loom's order: `spec != ""` gives `{design, path: spec, FlowPlan: plan, Doc: "spec"}`; `stage != "design" && plan != ""` gives `{plan, path: plan, FlowPlan: plan, Doc: "plan"}`. A (kind, path) already seen is skipped. Each carries its flow's `title` and `updated`.

**`copyDocuments`:** a no-op returning true when `s.documents == nil || s.storage == nil || row.LoomSessionID == nil`. It lists the row's stored documents once, then for each reported document, in order:
1. Stop (return true) when `!s.now().Before(deadline)`.
2. Skip when a stored row of the same (kind, path) has the same stamp: both parsed with `parseLoomTime` and compared after `Truncate(time.Microsecond)`. A reported stamp that doesn't parse counts as unchanged once a row exists.
3. Skip when `docSkips` remembers this (row, kind, path) at this `Updated`.
4. `FlowDoc`. On `loom.ErrUnreachable` or `loom.ErrUnauthorized`: log at warn and return false. On `*loom.RejectedError` or `loom.ErrInvalidBody`: remember in `docSkips`, log at debug, next document. On any other error (a 404 included): log at debug, next document, nothing remembered.
5. Decode `{cut bool}` from the body for the row's `Cut`; `Put` the body unchanged at `documentKey` with content type `application/json`; then `Upsert` the row (`Bytes` the body's length, `LoomUpdatedAt` from `parseLoomTime`). A storage or database error is logged at warn and the routine goes on; a success forgets any `docSkips` entry for the document.

`docSkips` is a small type with its own `sync.Mutex` (the worker task and the close run on different goroutines): `skip(rowID, kind, path, updated string) bool`, `remember(…)`, `forget(rowID, kind, path)`, `keep(active map[uuid.UUID]bool)` (drops rows not in the set). It is a field built in `NewAgentSessionService`, never a package variable.

**`SyncDocuments`:** returns nil when `!s.Enabled() || s.documents == nil || s.storage == nil`. Lists the active rows, calls `docSkips.keep` with their ids, sets `deadline := s.now().Add(agentDocumentsBudget)`, and for each row with a loom id: stop when the deadline has passed; `s.loom.Session`; on `loom.ErrNotFound` continue (ending the row is `Sync`'s); on any other error log at warn and return nil; else `copyDocuments`, returning nil when it reports false. It writes nothing to the session row.

- [ ] **Step 1: Write the failing tests** in `agent_session_documents_test.go`. Helpers: `flowsRaw(flows ...string) string` building `{"id":1,"flows":[…]}`, and a seeded active row with a loom id (`e.seedRow(i64(1), e.now)`).

```go
func TestSessionDocuments(t *testing.T) {
	const spec, plan = "docs/superpowers/specs/a-design.md", "docs/superpowers/plans/a.md"
	cases := []struct {
		name, raw string
		want      []sessionDocument
	}{
		{"design stage", `{"flows":[{"plan":"` + spec + `","spec":"` + spec + `","title":"A","stage":"design","updated":"t1"}]}`,
			[]sessionDocument{{Kind: "design", Path: spec, Title: "A", FlowPlan: spec, Doc: "spec", Updated: "t1"}}},
		{"plan with spec", `{"flows":[{"plan":"` + plan + `","spec":"` + spec + `","title":"A","stage":"draft","updated":"t2"}]}`,
			[]sessionDocument{
				{Kind: "design", Path: spec, Title: "A", FlowPlan: plan, Doc: "spec", Updated: "t2"},
				{Kind: "plan", Path: plan, Title: "A", FlowPlan: plan, Doc: "plan", Updated: "t2"}}},
		{"plan without spec", `{"flows":[{"plan":"` + plan + `","spec":"","stage":"run","updated":"t3"}]}`,
			[]sessionDocument{{Kind: "plan", Path: plan, FlowPlan: plan, Doc: "plan", Updated: "t3"}}},
		{"a spec shared by two flows is one design, the first flow's", /* two plan flows naming spec; want design once with the first's FlowPlan, and both plans */},
		{"an unreadable flow is skipped", `{"flows":[{"plan":"x.json","spec":"","stage":"run","unreadable":"torn"}]}`, nil},
		{"flows null", `{"flows":null}`, nil},
		{"no flows", `{"id":1}`, nil},
		{"flows a string", `{"flows":"soon"}`, nil},
		{"flows an object", `{"flows":{"plan":"p"}}`, nil},
		{"not JSON", `{"flows":[`, nil},
	}
	// reflect.DeepEqual(sessionDocuments(json.RawMessage(c.raw)), c.want), treating nil and empty alike
}

func TestDocumentKey_EscapesThePath(t *testing.T) {
	row := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	got := documentKey(row, "design", "docs/a b/é#1%-design.md")
	want := "loom-archives/11111111-1111-1111-1111-111111111111/documents/design/" + url.PathEscape("docs/a b/é#1%-design.md") + ".json"
	// got == want, and two different paths give two different keys
}
```

Then, each against `e.svc` built with `e.deps(e.loom)` and the fake documents repository:

| Test | Setup | Asserts |
|---|---|---|
| `TestCopyDocuments_StoresANewDocument` | flows: design stage; `e.loom.docs[spec+"|spec"] = body` with `"cut":true` | one row (kind design, path, title, `FlowPlan`, `Cut` true, `Bytes == len(body)`, `LoomUpdatedAt` set); `e.store.objs[documentKey(…)]` equals the body byte for byte; content type `application/json` |
| `TestCopyDocuments_ReplacesAChangedOneAndSkipsAnUnchangedOne` | copy; copy again unchanged; change `updated` and the body; copy | `docCalls` has 1, then 1, then 2 entries; the row's id is the same and the object is the new body |
| `TestCopyDocuments_NanosecondStampIsUnchangedAfterTheMicrosecondRoundTrip` | stored row with `LoomUpdatedAt` = the stamp truncated to µs; reported `updated` `2026-12-13T10:00:00.123456789Z` | no `FlowDoc` call |
| `TestCopyDocuments_KeepsADocumentLoomNoLongerReports` | copy; then flows `null`; copy | the row and the object are still there |
| `TestCopyDocuments_ARefusalIsRememberedUntilTheDocumentChanges` | `docErrs` 409 for the design; plan copies | run 1: design asked once, plan stored; run 2: design not asked again; after a new `updated`: asked again |
| `TestCopyDocuments_AnInvalidBodyIsRemembered` | `docErrs` = `loom.ErrInvalidBody` | asked once over two runs |
| `TestCopyDocuments_A404IsRetriedNextRun` | `docErrs` = `loom.ErrNotFound` | asked on both runs; returns true |
| `TestCopyDocuments_AnUnreachableLoomStopsAndReportsFalse` | two documents; `docErrs` for the first = `loom.ErrUnreachable` | returns false; the second was not asked; nothing remembered (asked again next run) |
| `TestCopyDocuments_AStorageFailureIsRetried` | `e.store.putErr` for the key | no row; asked again next run; returns true |
| `TestCopyDocuments_StopsAtTheDeadline` | deadline = `e.now` | no `FlowDoc` call; returns true |
| `TestCopyDocuments_WithoutStorageDoesNothing` | `d := e.deps(e.loom); d.Storage, d.Documents = nil, nil` | no call, no panic, returns true |
| `TestCopyDocuments_MalformedFlowsCopyNothing` | raw `{"flows":"soon"}` | no call; returns true |
| `TestCopyDocuments_ConcurrentRunsAreSafe` | two goroutines call `copyDocuments` on the same row, one document refused | passes under `-race`; one row at most per document |
| `TestSyncDocuments_CopiesEveryActiveSession` | two active rows with flows, one row without a loom id | both copied; the id-less row skipped |
| `TestSyncDocuments_SkipsASessionLoomNoLongerHas` | `e.loom.sessionErr[1] = loom.ErrNotFound` | the row is not ended; the other row is copied |
| `TestSyncDocuments_StopsOnAnUnreachableLoom` | `sessionErr[1] = loom.ErrUnreachable` | returns nil; no document asked; no row's `SyncError` set |
| `TestSyncDocuments_StopsAtItsBudget` | advance `e.now` past `agentDocumentsBudget` from a `FlowDoc` hook on the first row | the second row is not read |
| `TestSyncDocuments_OffWithoutLoomOrStorage` | service without loom; service without storage | returns nil, no calls |

- [ ] **Step 2: Run and see them fail**

Run: `loom job run -d "service documents tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "Documents|DocumentKey" -race -v'`
Expected: FAIL, undefined `sessionDocuments`.

- [ ] **Step 3: Implement** the interface, the deps field, the fake, `documentKey`, `sessionDocuments`, `docSkips`, `copyDocuments` and `SyncDocuments` as specified above. If a budget test needs a hook the fake lacks, add an `onFlowDoc func()` field to `asFakeLoom`, called at the top of `FlowDoc`.

- [ ] **Step 4: Run the package**

Run: `loom job run -d "service package" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -cover'`
Expected: PASS, coverage at or above 80%.

- [ ] **Step 5: Commit**: `[ADEVT-690] Copy a session's documents into storage as they change`.

---

### Task 5: The close's last copy, and the worker task

**Files:**
- Modify: `api/internal/service/agent_session_close.go` (`closeCopying`), `api/cmd/worker/main.go`, `api/cmd/server/main.go` (`agentDeps`), `api/internal/workers/CLAUDE.md`
- Test: `api/internal/service/agent_session_close_test.go`

**Interfaces:**
- Consumes: `copyDocuments`, `SyncDocuments`, `AgentSessionDeps.Documents`, `repository.NewLoomSessionDocumentRepository` (Tasks 3 and 4).
- Produces: periodic task `loom.documents`, 30 s, `Fn: agentSessions.SyncDocuments`.

- [ ] **Step 1: Write the failing tests** in `agent_session_close_test.go`:

```go
func TestAgentClose_CopyTakesALastCopyOfTheDocuments(t *testing.T) {
	// e.closingRow(t, model.LoomCloseStepCopying); e.loom.raw[closeLoomID] carries flows with a design;
	// e.loom.docs[spec+"|spec"] = body; e.advance(t)
	// asserts: the document row and object exist, and the close went past copying (step is not "copying")
}

func TestAgentClose_ADocumentRefusalNeverHoldsTheClose(t *testing.T) {
	// as above with e.loom.docErrs[spec+"|spec"] = &loom.RejectedError{Status: 409, Message: "the session is Recoverable"}
	// asserts: no document row, row.CloseError is nil, and the step is past copying
}

func TestAgentClose_AnUnreachableDocumentReadNeverHoldsTheClose(t *testing.T) // docErrs = loom.ErrUnreachable; same asserts
```

- [ ] **Step 2: Run and see the first fail**

Run: `loom job run -d "close document tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAgentClose_.*Document" -race -v'`
Expected: `TestAgentClose_CopyTakesALastCopyOfTheDocuments` FAILS (no document row).

- [ ] **Step 3: Call `s.copyDocuments(ctx, r.row, r.raw, r.deadline)`** in `closeCopying`, after the agents loop and before the final `return s.moveTo(ctx, r.row, model.LoomCloseStepArchiving)`. Its result is discarded; a comment says why (best effort: the worker's last copy stands).

- [ ] **Step 4: Wire the repository and the task.** In `api/cmd/server/main.go`, set `Documents: repository.NewLoomSessionDocumentRepository(db)` in `agentDeps` beside `Chats` (outside the `loomCfg != nil` branch: stored documents outlive the setting). In `api/cmd/worker/main.go`, set the same field in the worker's deps and register, after `loom.close`:

```go
// Its own task, so a slow document read never delays loom.sync or loom.close.
scheduler.Add(workers.PeriodicTask{
	Name:     "loom.documents",
	Interval: 30 * time.Second,
	Fn:       agentSessions.SyncDocuments,
})
```

- [ ] **Step 5: Name the task in `api/internal/workers/CLAUDE.md`**: add `loom.documents` (`AgentSessionService.SyncDocuments`, bounded by `agentDocumentsBudget`) to the rule's list of budgeted tasks. Keep the line under 1,200 bytes (shorten the sentence if needed; do not raise a budget).

- [ ] **Step 6: Run the service package, build both binaries, lint the docs**

Run: `loom job run -d "service + build + lint-docs" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race && go build ./cmd/... && cd .. && make lint-docs'`
Expected: PASS; the build prints nothing; `lint-docs` passes.

- [ ] **Step 7: Commit**: `[ADEVT-690] Take a last copy of the documents at close, and run loom.documents`.

---

### Task 6: Reading the stored copies

**Files:**
- Modify: `api/internal/service/agent_session_documents.go`, `api/internal/handler/agent_session.go`, `api/cmd/server/main.go`, `api/internal/handler/agent_session_test.go` (`ashDocuments` fake, `ashEnv`, `ashEnv.serve`'s router), the nine locale files
- Test: `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: `AgentDocumentRepository`, `documentKey` (Task 4); `AgentSessionRepository.GetForItem`, `openArchiveObject` (existing).
- Produces (service):

```go
// AgentSessionDocuments is one of an item's sessions with the documents Weaver keeps of it.
type AgentSessionDocuments struct {
	Session   model.LoomSession
	Documents []model.LoomSessionDocument
}

func (s *AgentSessionService) ListDocuments(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]AgentSessionDocuments, error)
func (s *AgentSessionService) StoredDocument(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, documentID uuid.UUID) (io.ReadCloser, error)
```

  `errAgentDocumentNotFound()` = `model.ErrNotFound`, `"agent_document_not_found"`, `"no such stored document"`.
- Produces (HTTP): `GET …/agent-session/documents` answering `{"data": [ {session, documents} ]}`:

```json
{"session": {"id": "…", "title": "…", "created_at": "…", "ended_at": null},
 "documents": [{"id": "…", "kind": "design", "path": "…", "title": "…",
                "loom_updated_at": "…", "updated_at": "…", "cut": false, "bytes": 123}]}
```

  and `GET …/agent-session/documents/{documentId}` streaming the stored body **without** the `data` envelope, `Content-Type: application/json`.
- Produces (fake): `ashDocuments{rows []model.LoomSessionDocument}` in the handler tests, implementing `service.AgentDocumentRepository` with the real queries' order, wired as `deps.Documents` in `newASHEnv`; a helper `e.seedDocument(row *model.LoomSession, kind, path, body string) model.LoomSessionDocument` that stores the row and the object.

- [ ] **Step 1: Write the failing handler tests** (add both routes to `ashEnv.serve`'s router first):

| Test | Asserts |
|---|---|
| `TestAgentSessionHandler_ListDocuments` | an item with none answers `[]` (not `null`); with a live session and an ended one, both listed, newest session first, each session's design before its plan; a session with no documents is absent; the JSON has exactly the fields above |
| `TestAgentSessionHandler_ListDocuments_WorksWithTheIntegrationOff` | `newASHEnv(t, false)` with a seeded ended session and document: 200 and the document |
| `TestAgentSessionHandler_ListDocuments_NonMemberIs404` | `e.user("")`: 404 |
| `TestAgentSessionHandler_StoredDocument` | a viewer gets 200, `Content-Type: application/json`, and the stored body byte for byte |
| `TestAgentSessionHandler_StoredDocument_OtherItem404` | a document of a session whose `WorkItemID` is another item's: 404 `agent_document_not_found` |
| `TestAgentSessionHandler_StoredDocument_BadUUID400` | `…/documents/nope`: 400 |

- [ ] **Step 2: Run and see them fail**

Run: `loom job run -d "handler stored documents" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestAgentSessionHandler_(ListDocuments|StoredDocument)" -race -v'`
Expected: FAIL, undefined handlers.

- [ ] **Step 3: Implement.** `ListDocuments`: `itemFor(…, agentReadRoles)`; an empty slice when `s.documents == nil`; `ListForItem`, grouped by `LoomSessionRowID` in the order returned (the query already sorts sessions newest first), each session loaded with `s.sessions.GetForItem(ctx, rowID, item.ID)`. It never checks `s.Enabled()`. `StoredDocument`: `itemFor`, then `s.documents.GetForItem` (`model.ErrNotFound`, or a nil repository, is `errAgentDocumentNotFound()`), then `openArchiveObject`. The handlers follow `ListArchives` and `ArchivedChat` (`parseUUIDParam(w, r, "documentId", "invalid document ID")`; log messages `"failed to list agent session documents"`, `"failed to read stored agent document"`, `"streaming stored agent document"`), with the small response structs for the JSON above and every time `.UTC()`. Register both routes after the archives routes.

- [ ] **Step 4: Add `"errors.agent_document_not_found": "That stored document doesn't exist."`** to all nine locale files, translated, beside `errors.agent_archive_not_found`.

- [ ] **Step 5: Run**

Run: `loom job run -d "handler + service + i18n" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ -race -cover && cd ../web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS, both packages at or above 80% coverage.

- [ ] **Step 6: Commit**: `[ADEVT-690] Serve an item's stored session documents`.

---

### Task 7: Web data: types, the rule, keys, API calls, hooks

**Files:**
- Create: `web/src/utils/agentDocuments.ts`, `web/src/utils/agentDocuments.test.ts`
- Modify: `web/src/api/loomTypes.ts`, `web/src/api/agentSessions.ts`, `web/src/hooks/useAgentSession.ts`

**Interfaces:**
- Produces (`loomTypes.ts`): `Session.flows?: FlowSummary[] | null`, and

```ts
/** One of a session's flows, from loom's flowSummaryJSON (internal/web/flow.go). */
export interface FlowSummary {
  plan: string; spec: string; title: string; part: string; stage: string; status: string
  kind: string; run: string; done: number; total: number; drafted: number; asks: string
  phase: string; updated: string; unreadable: string; spent: number | null; replying: boolean
  pipeline: { id: string; state: string } | null
}
```

- Produces (`agentDocuments.ts`, pure, type-only imports):

```ts
export type DocumentKind = 'design' | 'plan'
export interface SessionDocument { kind: DocumentKind; path: string; title: string; updated: string; flowPlan: string; doc: 'spec' | 'plan' }
export function sessionDocuments(loom: Session | null | undefined): SessionDocument[]
/** The documents of one kind, newest `updated` first, then by path. */
export function documentsOfKind(docs: SessionDocument[], kind: DocumentKind): SessionDocument[]
/** The prefix of every live-document key of one kind: ['agent-document', projectKey, itemNumber, kind], namespaced. */
export function agentDocumentKindKey(projectKey: string, itemNumber: number, kind: DocumentKind, namespace?: string): unknown[]
/** [...agentDocumentKindKey(…), doc.path, doc.updated] */
export function agentDocumentQueryKey(projectKey: string, itemNumber: number, doc: SessionDocument, namespace?: string): unknown[]
/** ['agent-stored-document', documentId, updatedAt], namespaced. */
export function storedDocumentQueryKey(documentId: string, updatedAt: string, namespace?: string): unknown[]
/** The last segment of a path. */
export function fileName(path: string): string
```

- Produces (`agentSessions.ts`):

```ts
/** A document as loom serves it and Weaver stores it. */
export interface LoomDocument { path: string; blocks: (MdNode | null)[] | null; cut: boolean }
export interface StoredDocument { id: string; kind: DocumentKind; path: string; title: string; loom_updated_at: string | null; updated_at: string; cut: boolean; bytes: number }
export interface AgentSessionDocuments { session: { id: string; title: string; created_at: string; ended_at: string | null }; documents: StoredDocument[] }
export async function getAgentDocument(projectKey: string, itemNumber: number, flowPlan: string, doc: 'spec' | 'plan', namespace?: string): Promise<LoomDocument>   // GET …/document, params { plan: flowPlan, doc }, data envelope
export async function listAgentDocuments(projectKey: string, itemNumber: number, namespace?: string): Promise<AgentSessionDocuments[]>   // data envelope, `?? []`
export async function getStoredAgentDocument(projectKey: string, itemNumber: number, documentId: string, namespace?: string): Promise<LoomDocument>   // no envelope, as getArchivedChat
```

- Produces (`useAgentSession.ts`):

```ts
export function useAgentDocument(projectKey: string, itemNumber: number, doc: SessionDocument, namespace?: string)   // useAgentMockup's options exactly
export function useAgentDocuments(projectKey: string, itemNumber: number, opts: { enabled: boolean; open: boolean; namespace?: string })   // key [...agentSessionQueryKey(…), 'documents']; refetchInterval as a function of the query: AGENT_POLL_IDLE_MS while opts.open and the list holds a session with ended_at === null, else false
export function useStoredAgentDocument(projectKey: string, itemNumber: number, doc: { id: string; updated_at: string } | null, namespace?: string)   // enabled: doc !== null; staleTime: Infinity; key storedDocumentQueryKey
```

- [ ] **Step 1: Write the failing test** `agentDocuments.test.ts`. A helper `flow(over: Partial<FlowSummary>): FlowSummary` fills the other fields with blanks, and `loom(flows)` builds a `Session` as `agentPanel.test.ts`'s `loom` does.

```ts
const SPEC = 'docs/superpowers/specs/a-design.md'
const PLAN = 'docs/superpowers/plans/a.md'

describe('sessionDocuments', () => {
  it('reads a spec in the design stage as one design', () => {
    expect(sessionDocuments(loom([flow({ plan: SPEC, spec: SPEC, title: 'A', stage: 'design', updated: 't1' })]))).toEqual([
      { kind: 'design', path: SPEC, title: 'A', updated: 't1', flowPlan: SPEC, doc: 'spec' },
    ])
  })
  it('reads a plan with its spec as a design and a plan, both read through the plan', () => {
    expect(sessionDocuments(loom([flow({ plan: PLAN, spec: SPEC, title: 'A', stage: 'draft', updated: 't2' })]))).toEqual([
      { kind: 'design', path: SPEC, title: 'A', updated: 't2', flowPlan: PLAN, doc: 'spec' },
      { kind: 'plan', path: PLAN, title: 'A', updated: 't2', flowPlan: PLAN, doc: 'plan' },
    ])
  })
  it('reads a plan without a spec as a plan alone', …)
  it('counts a spec shared by two flows once, from the first', …)
  it('skips an unreadable flow', …)
  it('is empty for null, undefined, flows null, and flows that are not a list', () => {
    expect(sessionDocuments(null)).toEqual([])
    expect(sessionDocuments(loom(null))).toEqual([])
    expect(sessionDocuments({ ...loom(null), flows: 'soon' as unknown as FlowSummary[] })).toEqual([])
    expect(sessionDocuments({ ...loom(null), flows: [null, 7, {}] as unknown as FlowSummary[] })).toEqual([])
  })
})

describe('documentsOfKind', () => {
  it('orders by updated, newest first, then by path', …)   // two plans with the same updated come back in path order, every time
})

describe('agentDocumentQueryKey', () => {
  const doc = { kind: 'design', path: 'docs/a b/é#1%-design.md', title: '', updated: 't1', flowPlan: 'p', doc: 'spec' } as const
  it('is rooted outside the projects and the session keys', () => {
    const key = agentDocumentQueryKey('ADEVT', 690, doc)
    expect(key).toEqual(['agent-document', 'ADEVT', 690, 'design', 'docs/a b/é#1%-design.md', 't1'])
    expect(key[0]).not.toBe('projects')
    const session = agentSessionQueryKey('ADEVT', 690)
    expect(key.slice(0, session.length)).not.toEqual(session)
  })
  it('starts with its kind key', …)            // key.slice(0, 4) equals agentDocumentKindKey('ADEVT', 690, 'design')
  it('is namespaced like the other keys', …)   // ['namespaces', 'acme', ...key]
  it('differs for every updated stamp and path', …)
})

describe('storedDocumentQueryKey', () => {
  it('is rooted at agent-stored-document', () => {
    expect(storedDocumentQueryKey('d1', 'u1')).toEqual(['agent-stored-document', 'd1', 'u1'])
  })
})

describe('fileName', () => {
  it('is the last segment', () => {
    expect(fileName('docs/superpowers/specs/a-design.md')).toBe('a-design.md')
    expect(fileName('a.md')).toBe('a.md')
  })
})
```

- [ ] **Step 2: Run and see it fail**

Run: `loom job run -d "vitest agentDocuments" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentDocuments.test.ts'`
Expected: FAIL, cannot resolve `./agentDocuments`.

- [ ] **Step 3: Implement** the types, the module, the three API functions and the three hooks. `sessionDocuments` applies the same rule as the Go `sessionDocuments` (Task 4's "The rule"), tolerating a `flows` that is not an array and entries that are not objects.

- [ ] **Step 4: Run the test, lint and typecheck**

Run: `loom job run -d "web data checks" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentDocuments.test.ts && npm run lint && npm run typecheck'`
Expected: PASS, no lint or type errors.

- [ ] **Step 5: Commit**: `[ADEVT-690] Web: session documents, their keys and reads`.

---

### Task 8: The Design and Plan tabs beside the chat

**Files:**
- Create: `web/src/components/agent/AgentDocument.tsx`
- Modify: `web/src/utils/agentPanel.ts`, `web/src/utils/agentPanel.test.ts`, `web/src/components/agent/LoomMarkdown.tsx`, `web/src/components/agent/AgentSidePanel.tsx`, `web/src/components/agent/AgentItemHeader.tsx`, `web/src/pages/AgentWorkspacePage.tsx`, the nine locale files, `web/src/i18n/i18n.test.ts`

**Interfaces:**
- Consumes: `sessionDocuments`, `documentsOfKind`, `agentDocumentKindKey`, `fileName`, `SessionDocument`, `useAgentDocument`, `LoomDocument` (Task 7).
- Produces (`agentPanel.ts`): `PanelTab = 'mockup' | 'design' | 'plan' | 'changes'`; `PanelFacts.documents: SessionDocument[]` (the live `loom`'s documents, `[]` otherwise); `panelTabs` in the order mockup, design, plan, changes, each document tab present while `documentsOfKind(facts.documents, kind)` is not empty. `selectedTab`, `panelOpen`, `panelForm`, `keepWidened`, `mockupAppeared`, `mockupWent` are unchanged.
- Produces (`LoomMarkdown.tsx`): `LoomMarkdown({ blocks, variant = 'chat' }: { blocks: (MdNode | null)[]; variant?: 'chat' | 'document' })`.
- Produces (`AgentDocument.tsx`):

```ts
/** A document's facts line and its text, for the side panel and the item page. */
export function AgentDocumentView(props: { path: string; updated: string | null; cut: boolean; blocks: (MdNode | null)[] | null | undefined }): ReactElement
/** The side panel's Design or Plan tab: the tab's documents (at least one), a picker when there are several. */
export function AgentDocumentBody(props: { item: DockItem; documents: SessionDocument[] }): ReactElement
```

- Produces (`AgentItemHeader`): `panelButtons` gains `design: boolean` and `plan: boolean`.

**Strings** (English; translate into the other eight, and add a key to `SAME_VALUE_ALLOWED` with a comment naming the language wherever the translation is the same word):

```
"agentDocuments.design": "Design",
"agentDocuments.plan": "Plan",
"agentDocuments.reload": "Reload the document",
"agentDocuments.cut": "This document was cut to fit.",
"agentDocuments.pick": "Document",
"agentDocuments.updated": "updated {{when}}",
"agentDocuments.loadFailed": "Couldn't load the document.",
```

- [ ] **Step 1: Write the failing panel tests** in `agentPanel.test.ts`. Give `v`'s option bag a `flows?: FlowSummary[] | null` passed to `loom({ … flows })`, add `documents: []` to the `facts` helper's defaults and to the three `toEqual` literals that compare a whole `PanelFacts`, then:

```ts
const DESIGN = flow({ plan: SPEC, spec: SPEC, stage: 'design', updated: 't1' })
const PLANNED = flow({ plan: PLAN, spec: SPEC, stage: 'draft', updated: 't2' })

it('reads the documents of a live view', () => {
  expect(panelFacts(held(v({ flows: [DESIGN] }))).documents).toEqual([
    { kind: 'design', path: SPEC, title: '', updated: 't1', flowPlan: SPEC, doc: 'spec' },
  ])
})
it('has no documents once the session has ended', () => {
  expect(panelFacts(held(v({ flows: [DESIGN], ended: true }))).documents).toEqual([])
})
it('orders the tabs mockup, design, plan, changes', () => {
  expect(panelTabs(panelFacts(held(v({ mockup: M, flows: [PLANNED] }))))).toEqual(['mockup', 'design', 'plan', 'changes'])
  expect(panelTabs(panelFacts(held(v({ flows: [DESIGN] }))))).toEqual(['design', 'changes'])
  expect(panelTabs(panelFacts(held(v())))).toEqual(['changes'])
})
it('never selects a document tab that was not picked', () => {
  expect(selectedTab(['design', 'plan', 'changes'], null)).toBe('changes')
  expect(selectedTab(['mockup', 'design', 'changes'], null)).toBe('mockup')
})
it('keeps a picked document tab while it is there and falls back when it goes', () => {
  expect(selectedTab(['design', 'changes'], 'design')).toBe('design')
  expect(selectedTab(['changes'], 'design')).toBe('changes')
  expect(selectedTab(['mockup', 'changes'], 'plan')).toBe('mockup')
})
it('does not open the panel for a document alone', () => {
  expect(panelOpen(NO_CHOICE, facts({ documents: [{ kind: 'design', path: SPEC, title: '', updated: 't1', flowPlan: SPEC, doc: 'spec' }] }))).toBe(false)
})
```

- [ ] **Step 2: Run and see them fail**

Run: `loom job run -d "vitest agentPanel" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentPanel.test.ts'`
Expected: FAIL (`documents` missing, tab order wrong).

- [ ] **Step 3: Implement `agentPanel.ts`** as in Interfaces.

- [ ] **Step 4: `LoomMarkdown`'s `variant`.** Thread the variant to the heading case only: `'chat'` draws exactly what it draws today; `'document'` draws level 1 to 6 as `h2` to `h6` (levels 5 and 6 both `h6`) with their own sizes, in the app's type scale, light and dark, largest for level 1. Every other node is drawn as today. `TurnList.tsx` is not touched.

- [ ] **Step 5: `AgentDocument.tsx`.**
  - `AgentDocumentView`: a facts line in `AgentMockupBody`'s strip style, with `fileName(path)` inside a `Tooltip` whose content is the full path, and, when `updated` is set, `t('agentDocuments.updated', { when: formatRelativeTime(updated) })`; when `cut`, a muted line `t('agentDocuments.cut')`; then `<LoomMarkdown variant="document" blocks={blocks ?? []} />` in a scroller with `overscroll-contain`. A `blocks` of `null` or `undefined` draws an empty document.
  - `AgentDocumentBody`: `ns` through `paneNamespace` as `AgentMockupBody` does. State: the picked path, defaulting to `documents[0]` (the caller passes them newest first); a pick no longer among `documents` falls back to the first. With more than one document, a `Select` with `aria-label={t('agentDocuments.pick')}` whose options are the file names. It reads with `useAgentDocument` and renders `AgentMockupBody`'s three states: the spinner while fetching with no data or after an error, `getLocalizedError(error, t, 'agentDocuments.loadFailed')` in `ERROR_TEXT` with `role="alert"`, or `AgentDocumentView` with the read's `path`, `blocks` and `cut` and the document's `updated`. The component stays mounted through an error (`docs/claude/query-error-remount-loop.md`).

- [ ] **Step 6: `AgentSidePanel.tsx`.** Every place that assumes two tabs gains the document cases:
  - the tab label: `t('agentDocuments.design')` and `t('agentDocuments.plan')`, plain text;
  - the body: for `'design'` or `'plan'`, `<AgentDocumentBody key={tab} item={item} documents={documentsOfKind(facts.documents, tab)} />` when that list is not empty;
  - `reload`: on a document tab, `queryClient.refetchQueries({ queryKey: agentDocumentKindKey(item.projectKey, item.itemNumber, tab, ns), type: 'active' })` (a prefix, so it reloads whichever document the body shows);
  - the reload label: `agentDocuments.reload` on a document tab.

- [ ] **Step 7: The header's buttons.** `AgentItemHeader`: after the Mockup button, a Design button while `panelButtons.design` and a Plan button while `panelButtons.plan`, in `PANEL_BUTTON`, calling `onOpen('design')` and `onOpen('plan')`. `AgentWorkspacePage` passes `design: documentsOfKind(panel.facts.documents, 'design').length > 0` and the same for `plan`.

- [ ] **Step 8: Add the strings** to the nine locale files and the allow-list.

- [ ] **Step 9: Run every web check**

Run: `loom job run -d "web checks" --mem 4 -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS: every Vitest suite (the `i18n completeness` suite among them), no lint or type errors.

- [ ] **Step 10: Commit**: `[ADEVT-690] Agents workspace: Design and Plan tabs beside the chat`.

---

### Task 9: The item page's Documents tab

**Files:**
- Create: `web/src/components/agent/ItemDocuments.tsx`
- Modify: `web/src/pages/WorkItemDetailPage.tsx`, the nine locale files, `web/src/i18n/i18n.test.ts`

**Interfaces:**
- Consumes: `useAgentDocuments`, `useStoredAgentDocument`, `AgentSessionDocuments`, `StoredDocument`, `DocumentKind` (Task 7); `AgentDocumentView` (Task 8).
- Produces: `export function ItemDocuments(props: { projectKey: string; itemNumber: number; sessions: AgentSessionDocuments[] }): ReactElement | null`.

**Strings:**

```
"tabs.documents": "Documents",
"agentDocuments.session": "Session",
"agentDocuments.sessionOption": "{{title}} · {{date}}",
"agentDocuments.live": "live: the copy is refreshed as the agent's turns end",
"agentDocuments.kind": "Document kind",
```

- [ ] **Step 1: `WorkItemDetailPage.tsx`.**
  - `Tab` gains `'documents'`, and so does the array literal that validates `?tab=`.
  - Above the early returns, call `useAgentDocuments(projectKey ?? '', itemNumber, { enabled: !!projectKey && itemNumber > 0, open: activeTab === 'documents' })`; `sessions` is the query's data or `[]`. No namespace argument: the page shows the active namespace's item. It runs whether or not the loom integration is on.
  - The `tabs` array gains `{ key: 'documents', label: t('tabs.documents') }` between Repositories and Attachments, only while `sessions.length > 0`.
  - The body: `{activeTab === 'documents' && <ItemDocuments projectKey={projectKey ?? ''} itemNumber={itemNumber} sessions={sessions} />}`.
  - When the list has loaded (not while it is loading) and is empty while `activeTab === 'documents'`, set the tab to `'comments'`.

- [ ] **Step 2: `ItemDocuments.tsx`.** A `<section aria-label={t('tabs.documents')}>` holding:
  - the session: with more than one, a `Select` labelled `t('agentDocuments.session')` whose options are `t('agentDocuments.sessionOption', { title, date })` (the date from `created_at`, in the user's locale), the first selected; with one, its title as muted text. A session with `ended_at === null` is followed by `t('agentDocuments.live')`;
  - a group of buttons, `role="group"` with `aria-label={t('agentDocuments.kind')}`, one per kind the session has (`agentDocuments.design`, `agentDocuments.plan`), `aria-pressed` on the chosen one, Design first and chosen by default;
  - with more than one document of the chosen kind, a `Select` with `aria-label={t('agentDocuments.pick')}` of file names;
  - the document: `useStoredAgentDocument(projectKey, itemNumber, chosen)`, then a spinner, `getLocalizedError(error, t, 'agentDocuments.loadFailed')` with `role="alert"`, or `AgentDocumentView` with the body's `path`, `blocks` and `cut` and `updated = chosen.loom_updated_at`.
  - Picks that no longer exist (the list refetched) fall back to the first of their list. Returns `null` for no sessions.

- [ ] **Step 3: Add the strings** to the nine locale files and the allow-list.

- [ ] **Step 4: Run every web check**

Run: `loom job run -d "web checks" --mem 4 -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS.

- [ ] **Step 5: Commit**: `[ADEVT-690] Item page: a Documents tab for a session's design and plan`.

---

### Task 10: The loom stub and the E2E spec

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`, `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/agents-workspace-documents.spec.ts`

**Interfaces:**
- Produces (stub): `PUT /__stub/sessions/{id}/flows` (no auth) with `{flows: [{plan, spec?, title?, stage?, unreadable?, docs?: {spec?: {blocks, cut?}, plan?: {blocks, cut?}}}]}` sets the session's flows, each stamped `updated` now; `DELETE` clears them. The session then reports `flows` as loom's summaries (`plan`, `spec` default `""`, `title` default `""`, `stage` default `"design"` when `plan === spec` else `"draft"`, `updated`, `unreadable` default `""`, the other fields blank, zero, `null` or `false`), `null` with none. `GET /api/v1/sessions/{id}/flow/doc?plan=&doc=` answers `{path, blocks, cut}` (`path` the flow's `spec` for `doc=spec`, its `plan` for `doc=plan`); 400 `{error}` for a missing `plan` or `doc`; 409 `no flow <plan> in the session's worktree` for an unknown plan; 409 `the flow <plan> has no <doc>` when `docs` lacks it. Describe the hook in the header comment beside the mockup's.
- Produces (`lib/loom.ts`):

```ts
export interface StubFlowDoc { blocks: unknown[] | null; cut?: boolean }
export interface StubFlow { plan: string; spec?: string; title?: string; stage?: string; unreadable?: string; docs?: { spec?: StubFlowDoc; plan?: StubFlowDoc } }
export async function setStubFlows(request: APIRequestContext, id: number, flows: StubFlow[]): Promise<void>
export async function clearStubFlows(request: APIRequestContext, id: number): Promise<void>
/** A document of one heading and one paragraph, as loom's tree. */
export function stubDoc(heading: string, text: string): StubFlowDoc
```

- [ ] **Step 1: Write the spec**, modelled on `agents-workspace-mockup.spec.ts` (`withAgent`, `columnOf`, `test.use({ viewport: { width: 1440, height: 900 } })`). Constants: `SPEC = 'docs/superpowers/specs/2026-12-13-e2e-design.md'`, `PLAN = 'docs/superpowers/plans/2026-12-13-e2e.md'`.

  1. **`a session's design shows in a Design tab beside the chat`** (`test.setTimeout(60_000)`): set a design-stage flow with `stubDoc('The e2e design', 'Design text one.')`; open the workspace; the panel has a tab named `Design` (exact) and none named `Plan` (the session poll's response awaited before the absence check, armed before `goto`); click Design; the panel shows the heading `The e2e design`, `Design text one.` and the file name `2026-12-13-e2e-design.md`; the reply box is still visible.
  2. **`a changed document shows without a page reload`** (`test.setTimeout(90_000)`): set up as test 1, select the Design tab and set a `window.__marker`; then set the flows again with a plan flow (`plan: PLAN, spec: SPEC`, both docs, the design now `Design text two.`); within 20 s the panel shows `Design text two.` and a `Plan` tab appears; click Plan; it shows the plan's text; the marker is still set.
  3. **`below xl a Design button opens the panel on the document`** (`test.use` a 1024 by 900 viewport in its own `describe`): with a design flow set, the header has a button named `Design` (exact); clicking it shows `Design text one.`.
  4. **`the item page keeps the documents after the session closes`** (`test.setTimeout(300_000)`; a comment says the worker's `loom.documents` and `loom.close` each tick every 30 s): set a plan flow with both docs; poll the item's `…/agent-session/documents` route (its URL built as `loomSessionId` builds the session's) with the test user's token until it lists two documents (up to 60 s, every 2 s); open `/d/projects/<KEY>/items/<n>`; click the tab named `Documents` (exact); the region named `Documents` shows the design's heading and the live note; pressing `Plan` shows the plan's text. Then close the session through the API (`POST …/agent-session/close`, then `POST …/agent-session/close/skip-wrap-up`), poll the session read until `session.ended_at` is set (up to 180 s), reload the page, open Documents again: the design's heading is there, the live note is gone, and `Plan` still shows the plan's text.

  5. **`a document with no blocks shows as empty, not as an error`** (`test.setTimeout(60_000)`): set a design-stage flow whose `docs.spec` is `{ blocks: null }`; open the workspace and click Design; the panel shows the file name, and holds no element with role `alert`.

- [ ] **Step 2: Implement the stub's hook and route and the `lib/loom.ts` helpers.**

- [ ] **Step 3: Run the full E2E suite**

Run: `loom job run -d "weaver e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
Expected: the suite passes, with the five new tests among those run. If the run fails in a spec this work didn't touch, re-run that spec's failure before reading it as a regression (`docs/claude/e2e-dev-server.md`), and report a full `/tb` disk rather than working around it.

- [ ] **Step 4: Commit**: `[ADEVT-690] E2E: session documents beside the chat and on the item page`.

---

### Task 11: Docs, the whole suite, and the by-hand check

**Files:**
- Modify: `docs/ARCHITECTURE.md` (Loom agent sessions)

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** Beside the `…/agent-session/diff` bullet, a bullet for `…/agent-session/document` (`AgentSessionHandler.Document`): it relays loom's `GET /sessions/{id}/flow/doc` (`{path, blocks, cut}`) for `doc` `spec` or `plan`, a loom 404 becomes `agent_document_unavailable` and never ends the row, a body that isn't valid JSON becomes `agent_document_unreadable`, and the side panel's Design and Plan tabs draw it (`web/src/utils/agentDocuments.ts`, `web/src/components/agent/AgentDocument.tsx`). The sentence that lists which relays don't end the row on a loom 404 names the document relay too. After the `loom.close` bullet, a bullet for the stored copies: the `loom.documents` task (`AgentSessionService.SyncDocuments`, 30 s, its own task), what makes a document (a flow's `spec` and `plan`), the `loom_session_documents` table, the objects under `loom-archives/<row id>/documents/<kind>/<escaped path>.json`, the close's best-effort last copy in `copying`, that a copy is never deleted when loom stops reporting the document, the failure memory, and the two read routes (`…/agent-session/documents`, `…/agent-session/documents/{documentId}`) behind the item page's Documents tab (`web/src/components/agent/ItemDocuments.tsx`), which work with the integration off.

- [ ] **Step 2: Run the whole test suite**

Run: `GOFLAGS=-p=2 loom job run -d "make test" --mem 4 -- nix develop -c make test`
Expected: PASS: `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci`.

- [ ] **Step 3: Commit**: `[ADEVT-690] Docs: session documents in the architecture`.

- [ ] **Step 4: By hand, against a real loom.** Nothing above was probed against a running loom. On a dev stack of this worktree (`docs/claude/worktree-dev-stack.md`: its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT`) connected to loom, start an agent on a test item and have it write `docs/superpowers/specs/<date>-x-design.md`, then a plan with a `**Spec:**` line. Check, and write each result in the item's summary comment:
  - the Design tab appears when the agent's turn ends, then the Plan tab; each draws the document with real headings;
  - the item page's Documents tab shows both within about a minute, and follows an edit after the next turn;
  - a plan without a `**Spec:**` line shows nothing (loom reports no flow), as the spec's Constraints say;
  - closing the session keeps both documents on the item; note whether loom served the last copy while the session was `Paused`;
  - a session killed in loom directly still shows its last copy on the item.

  If the stack or loom can't be reached from this session, say so in the summary and leave the check to the owner; do not claim it.
