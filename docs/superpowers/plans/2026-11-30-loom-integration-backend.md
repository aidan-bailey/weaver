# Loom agent sessions — backend (plan 1 of 3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver's API and worker can start a loom session from a work item, relay its state, turns, replies and answers, keep its status in sync, and revoke the agent's key when the session ends.

**Architecture:** An optional `config.Loom` (env only) enables a `loom.Client` for loom's bearer-token integration API. `service.AgentSessionService` owns the rules: start (row first, then key, then loom), relay, end, sync. A `loom_sessions` table holds one row per session; `source_repositories.loom_workspace` maps a repository to a loom workspace name. Handlers pass loom's JSON through unchanged.

**Tech Stack:** Go 1.25, chi, database/sql + lib/pq, zerolog, `text/template`, `github.com/mattn/go-runewidth`.

**Spec:** [`docs/superpowers/specs/2026-11-30-loom-integration-design.md`](../specs/2026-11-30-loom-integration-design.md) sections 2–7 and the backend parts of 9–10. Plan 2 is the frontend, plan 3 the E2E loom stub and docs.

---

## Ground rules for every task

- **Run Go through `nix develop -c`** (mise is not installed on this host; `nix develop` gives the pinned Go), and **run builds and tests through loom's job queue**, for example:
  `loom job run -d "config tests" -- nix develop -c sh -c 'cd api && go test ./internal/config/ -run TestLoadLoom -v -race'`
  (run it with Bash `run_in_background`, or use `loom job submit` and wait for the `[loom] job N` message).
- **Stage and commit by path** (`git add <paths>`, `git commit -m "…" -- <paths>`); never `git add -A`, `git add .` or `git commit -a`. **No `Co-Authored-By` trailer** (the repo's commit-msg hook rejects it).
- Rules from `api/CLAUDE.md` that apply here: dependencies point `handler → service → repository`; interfaces live in the consuming package; wrap every error with context (`fmt.Errorf("doing x: %w", err)`); user-facing errors are `model.NewKeyedError(sentinel, "snake_case_key", "message", params)`; log with `log.Ctx(ctx)`; write times in UTC; never add JSON tags to `model.SourceRepo`.
- The `repository` package has no unit tests (it needs a database); its SQL is exercised by the E2E run in plan 3.

## File map

| File | Responsibility |
|---|---|
| `api/internal/config/loom.go` (+ `_test.go`) | `LoadLoom`: the `LOOM_*` env vars |
| `api/internal/model/errors.go` | New sentinels `ErrUnavailable`, `ErrUnprocessable` |
| `api/internal/model/loom_session.go` | `LoomSession`, `LoomSessionState` |
| `api/internal/model/source_repo.go` | `SourceRepo.LoomWorkspace` |
| `api/internal/database/migrations/000065_create_loom_sessions.{up,down}.sql` | The column and the table |
| `api/internal/repository/source_repo.go` | Read/write `loom_workspace` |
| `api/internal/repository/loom_session.go` | `LoomSessionRepository` |
| `api/internal/loom/client.go` (+ `_test.go`) | HTTP client for loom's integration API |
| `api/internal/service/source_repo.go` (+ test) | `UpdateSourceRepoInput.LoomWorkspace` |
| `api/internal/service/agent_session.go` (+ `_test.go`) | Deps, errors, access checks, start, relay, end, sync, workspaces, admin status |
| `api/internal/service/agent_prompt.go`, `agent_prompt.tmpl` (+ `_test.go`, `testdata/agent_prompt.golden`) | Title and prompt rendering |
| `api/internal/service/workitem.go` (+ test) | `SetAgentSessions`; `Delete` ends the item's session |
| `api/internal/handler/agent_session.go` (+ `_test.go`) | The five item routes, the namespace workspaces route, the admin status route |
| `api/internal/handler/source_repo.go` (+ test) | `loom_workspace` in the PATCH body and the response |
| `api/internal/handler/system_setting.go` | `loom_enabled` in public settings |
| `api/internal/handler/paths.go`, `response.go` | `PathAgentSession`, `CodeUnavailable` |
| `api/cmd/server/main.go`, `api/cmd/worker/main.go` | Wiring, routes, the `loom.sync` periodic task |
| `docker-compose.yml`, `.env.template` | `extra_hosts`, the `LOOM_*` vars |

---

### Task 1: `config.LoadLoom`

**Files:**
- Create: `api/internal/config/loom.go`
- Test: `api/internal/config/loom_test.go`

- [ ] **Step 1: Write the failing test**

`api/internal/config/loom_test.go` (`envOf` and `noFile` already exist in `github_app_test.go`, same package):

```go
package config

import (
	"errors"
	"strings"
	"testing"
)

func fullLoomEnv() map[string]string {
	return map[string]string{
		"LOOM_URL":              "http://host.docker.internal:7421/",
		"LOOM_TOKEN":            "tok",
		"LOOM_AGENT_USER":       "agent@example.com",
		"LOOM_AGENT_WEAVER_URL": "http://localhost:8080/",
	}
}

func TestLoadLoom_NotConfigured(t *testing.T) {
	cfg, err := LoadLoom(envOf(nil), noFile)
	if cfg != nil || err != nil {
		t.Fatalf("got %+v, %v; want nil, nil", cfg, err)
	}
}

func TestLoadLoom_Complete(t *testing.T) {
	cfg, err := LoadLoom(envOf(fullLoomEnv()), noFile)
	if err != nil {
		t.Fatal(err)
	}
	want := Loom{
		URL:             "http://host.docker.internal:7421",
		Token:           "tok",
		AgentUser:       "agent@example.com",
		AgentWeaverURL:  "http://localhost:8080",
		AgentMCPCommand: DefaultLoomAgentMCPCommand,
	}
	if *cfg != want {
		t.Fatalf("got %+v, want %+v", *cfg, want)
	}
}

func TestLoadLoom_OptionalVars(t *testing.T) {
	env := fullLoomEnv()
	env["LOOM_AGENT_MCP_COMMAND"] = "/usr/local/bin/weaver-mcp"
	env["LOOM_WEB_URL"] = "http://loom.localhost:7420/"
	cfg, err := LoadLoom(envOf(env), noFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentMCPCommand != "/usr/local/bin/weaver-mcp" || cfg.WebURL != "http://loom.localhost:7420" {
		t.Fatalf("got %+v", *cfg)
	}
}

func TestLoadLoom_TokenFile(t *testing.T) {
	env := fullLoomEnv()
	delete(env, "LOOM_TOKEN")
	env["LOOM_TOKEN_FILE"] = "/run/secrets/loom"
	read := func(path string) ([]byte, error) {
		if path != "/run/secrets/loom" {
			return nil, errors.New("unexpected path")
		}
		return []byte("  filetok\n"), nil
	}
	cfg, err := LoadLoom(envOf(env), read)
	if err != nil || cfg.Token != "filetok" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

func TestLoadLoom_Invalid(t *testing.T) {
	cases := map[string]struct {
		mutate func(map[string]string)
		want   string
	}{
		"vars without URL":   {func(m map[string]string) { delete(m, "LOOM_URL") }, "LOOM_URL"},
		"no token":           {func(m map[string]string) { delete(m, "LOOM_TOKEN") }, "LOOM_TOKEN"},
		"both tokens":        {func(m map[string]string) { m["LOOM_TOKEN_FILE"] = "/x" }, "only one"},
		"no agent user":      {func(m map[string]string) { delete(m, "LOOM_AGENT_USER") }, "LOOM_AGENT_USER"},
		"no agent URL":       {func(m map[string]string) { delete(m, "LOOM_AGENT_WEAVER_URL") }, "LOOM_AGENT_WEAVER_URL"},
		"unreadable file":    {func(m map[string]string) { delete(m, "LOOM_TOKEN"); m["LOOM_TOKEN_FILE"] = "/x" }, "LOOM_TOKEN_FILE"},
		"web URL alone":      {func(m map[string]string) { clear(m); m["LOOM_WEB_URL"] = "http://x" }, "LOOM_URL"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			env := fullLoomEnv()
			c.mutate(env)
			cfg, err := LoadLoom(envOf(env), noFile)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %+v, %v; want an error naming %q", cfg, err, c.want)
			}
		})
	}
}

func TestLoadLoom_EmptyTokenFile(t *testing.T) {
	env := fullLoomEnv()
	delete(env, "LOOM_TOKEN")
	env["LOOM_TOKEN_FILE"] = "/x"
	_, err := LoadLoom(envOf(env), func(string) ([]byte, error) { return []byte(" \n"), nil })
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("got %v; want an empty-file error", err)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "config tests" -- nix develop -c sh -c 'cd api && go test ./internal/config/ -run TestLoadLoom -v -race'`
Expected: FAIL — `undefined: LoadLoom`, `undefined: Loom`, `undefined: DefaultLoomAgentMCPCommand`.

- [ ] **Step 3: Implement**

`api/internal/config/loom.go`:

```go
package config

import (
	"errors"
	"fmt"
	"strings"
)

// DefaultLoomAgentMCPCommand is the Weaver MCP server command a loom session
// runs when LOOM_AGENT_MCP_COMMAND is unset.
const DefaultLoomAgentMCPCommand = "weaver-mcp"

// Loom is the optional loom integration: where loom's integration listener
// is, its token, and what an agent session gets to reach Weaver.
type Loom struct {
	URL             string // loom's integration listener, no trailing slash
	Token           string // loom's integration token
	AgentUser       string // email of the bot user agent sessions act as
	AgentWeaverURL  string // Weaver's URL as the agent on the loom host reaches it
	AgentMCPCommand string // the MCP server command on the loom host
	WebURL          string // loom's web app origin, for "Open in loom"; may be empty
}

// LoadLoom reads the LOOM_* variables through getenv and LOOM_TOKEN_FILE
// through readFile. It returns nil, nil when none is set, and an error for a
// partial set, for both token variables, or for an unreadable or empty token
// file.
func LoadLoom(getenv func(string) string, readFile func(string) ([]byte, error)) (*Loom, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	url := strings.TrimRight(get("LOOM_URL"), "/")
	token := get("LOOM_TOKEN")
	tokenFile := get("LOOM_TOKEN_FILE")
	agentUser := get("LOOM_AGENT_USER")
	agentURL := strings.TrimRight(get("LOOM_AGENT_WEAVER_URL"), "/")
	mcpCommand := get("LOOM_AGENT_MCP_COMMAND")
	webURL := strings.TrimRight(get("LOOM_WEB_URL"), "/")

	if url == "" {
		if token != "" || tokenFile != "" || agentUser != "" || agentURL != "" || mcpCommand != "" || webURL != "" {
			return nil, errors.New("LOOM_* variables are set but LOOM_URL is not")
		}
		return nil, nil
	}
	if token != "" && tokenFile != "" {
		return nil, errors.New("set only one of LOOM_TOKEN and LOOM_TOKEN_FILE")
	}
	if token == "" && tokenFile == "" {
		return nil, errors.New("LOOM_URL is set: LOOM_TOKEN or LOOM_TOKEN_FILE must be set too")
	}
	if agentUser == "" {
		return nil, errors.New("LOOM_URL is set: LOOM_AGENT_USER must be set too")
	}
	if agentURL == "" {
		return nil, errors.New("LOOM_URL is set: LOOM_AGENT_WEAVER_URL must be set too")
	}
	if tokenFile != "" {
		b, err := readFile(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("reading LOOM_TOKEN_FILE: %w", err)
		}
		token = strings.TrimSpace(string(b))
		if token == "" {
			return nil, errors.New("LOOM_TOKEN_FILE is empty")
		}
	}
	if mcpCommand == "" {
		mcpCommand = DefaultLoomAgentMCPCommand
	}
	return &Loom{
		URL:             url,
		Token:           token,
		AgentUser:       agentUser,
		AgentWeaverURL:  agentURL,
		AgentMCPCommand: mcpCommand,
		WebURL:          webURL,
	}, nil
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "config tests" -- nix develop -c sh -c 'cd api && go test ./internal/config/ -v -race'`
Expected: PASS, including the existing `TestLoadGitHubApp_*`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/config/loom.go api/internal/config/loom_test.go
git commit -m "Load the optional loom integration config" -- api/internal/config/loom.go api/internal/config/loom_test.go
```

---

### Task 2: Model — sentinels, `LoomSession`, `SourceRepo.LoomWorkspace`

**Files:**
- Modify: `api/internal/model/errors.go` (the `var (...)` block, lines 8–24)
- Create: `api/internal/model/loom_session.go`
- Modify: `api/internal/model/source_repo.go` (struct `SourceRepo`, lines 46–67)

No test of its own: these are declarations, exercised by Tasks 4–11.

- [ ] **Step 1: Add the sentinels**

In `api/internal/model/errors.go`, inside the `var (...)` block, after `ErrNamespaceNotEmpty`, add:

```go
	ErrUnavailable             = errors.New("dependency unavailable")
	ErrUnprocessable           = errors.New("unprocessable request")
```

- [ ] **Step 2: Add the session model**

`api/internal/model/loom_session.go`:

```go
package model

import (
	"time"

	"github.com/google/uuid"
)

// LoomSessionStarting is a session row's status until Weaver first reads the
// session from loom.
const LoomSessionStarting = "starting"

// LoomSession is a loom agent session Weaver started for a work item. Status,
// SessionGroup, Verdict and WaitReason are loom's values as last seen.
// Handlers map it to a response DTO.
type LoomSession struct {
	ID                 uuid.UUID
	WorkItemID         uuid.UUID
	SourceRepositoryID *uuid.UUID
	LoomWorkspace      string
	LoomSessionID      *int64 // nil until loom created the session
	Title              string
	StartedBy          *uuid.UUID
	APIKeyID           *uuid.UUID // the minted agent key; nil once revoked
	Status             string
	SessionGroup       *string
	Verdict            *string
	WaitReason         *string
	SyncedAt           *time.Time
	SyncError          *string // an error key: loom_unreachable or loom_unauthorized
	EndedAt            *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// LoomSessionState is the part of loom's session record Weaver stores.
// Empty strings mean loom sent no value.
type LoomSessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
}
```

- [ ] **Step 3: Add the repository field**

In `api/internal/model/source_repo.go`, in `type SourceRepo struct`, after `LastSyncedAt *time.Time …`, add:

```go
	LoomWorkspace *string // the loom workspace name agent sessions use; nil when unmapped
```

- [ ] **Step 4: Build**

Run: `loom job run -d "api build" -- nix develop -c sh -c 'cd api && go build ./... && go vet ./internal/model/'`
Expected: no output, exit 0.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/errors.go api/internal/model/loom_session.go api/internal/model/source_repo.go
git commit -m "Add the loom session model and two error sentinels" -- api/internal/model/errors.go api/internal/model/loom_session.go api/internal/model/source_repo.go
```

---

### Task 3: Migration

**Files:**
- Create: `api/internal/database/migrations/000065_create_loom_sessions.up.sql`
- Create: `api/internal/database/migrations/000065_create_loom_sessions.down.sql`

- [ ] **Step 1: Create the pair**

Run: `nix develop -c make migrate-new name=create_loom_sessions`
Expected: it creates `000065_create_loom_sessions.up.sql` and `.down.sql` (empty). If the number is not 000065, another branch added a migration: use the number it printed everywhere below.

- [ ] **Step 2: Write the up migration**

`000065_create_loom_sessions.up.sql`:

```sql
-- The loom workspace (by name) that agent sessions for this repository run in.
ALTER TABLE source_repositories ADD COLUMN loom_workspace TEXT;

-- Loom agent sessions Weaver started for work items (AgentSessionService).
CREATE TABLE loom_sessions (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    source_repository_id UUID REFERENCES source_repositories(id) ON DELETE SET NULL,
    loom_workspace       TEXT NOT NULL,
    loom_session_id      BIGINT,
    title                TEXT NOT NULL,
    started_by           UUID REFERENCES users(id) ON DELETE SET NULL,
    api_key_id           UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    status               TEXT NOT NULL,
    session_group        TEXT,
    verdict              TEXT,
    wait_reason          TEXT,
    synced_at            TIMESTAMPTZ,
    sync_error           TEXT,
    ended_at             TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- At most one active session per work item.
CREATE UNIQUE INDEX loom_sessions_active ON loom_sessions (work_item_id) WHERE ended_at IS NULL;
CREATE INDEX idx_loom_sessions_work_item ON loom_sessions (work_item_id, created_at DESC);
```

- [ ] **Step 3: Write the down migration**

`000065_create_loom_sessions.down.sql`:

```sql
DROP TABLE IF EXISTS loom_sessions;
ALTER TABLE source_repositories DROP COLUMN IF EXISTS loom_workspace;
```

- [ ] **Step 4: Apply up, down, up**

Only if this worktree's dev stack is running with its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT` (`docs/claude/worktree-dev-stack.md`); otherwise plan 3's E2E run applies it on API startup.

Run: `nix develop -c make migrate`
Expected: the migration applies with no error. Then roll back one step with the tool `make migrate` wraps (see the `migrate` target in the `Makefile`) and re-run `make migrate`; both succeed.

- [ ] **Step 5: Commit**

```bash
git add api/internal/database/migrations/000065_create_loom_sessions.up.sql api/internal/database/migrations/000065_create_loom_sessions.down.sql
git commit -m "Add loom_sessions and source_repositories.loom_workspace" -- api/internal/database/migrations/000065_create_loom_sessions.up.sql api/internal/database/migrations/000065_create_loom_sessions.down.sql
```

---

### Task 4: `loom_workspace` on source repositories

**Files:**
- Modify: `api/internal/repository/source_repo.go` (`sourceRepoColumns` line 18, `scanSourceRepo` lines 30–60, `Update` lines 159–174)
- Modify: `api/internal/service/source_repo.go` (`UpdateSourceRepoInput` line 125, `UpdateNamespaceRepo`)
- Modify: `api/internal/handler/source_repo.go` (`updateSourceRepoRequest`, `sourceRepoResponse`, `toSourceRepoResponse`, `UpdateNamespace`)
- Test: `api/internal/service/source_repo_test.go`, `api/internal/handler/source_repo_test.go`

- [ ] **Step 1: Write the failing service test**

Append to `api/internal/service/source_repo_test.go`:

```go
func TestUpdateNamespaceRepo_LoomWorkspace(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleAdmin)
	published := len(e.publisher.subjects)

	got, err := e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID,
		UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("  weaver ")})
	if err != nil || got.LoomWorkspace == nil || *got.LoomWorkspace != "weaver" {
		t.Fatalf("set: %+v, %v", got, err)
	}
	if len(e.publisher.subjects) != published {
		t.Fatal("mapping a workspace must not publish a sync")
	}

	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID, UpdateSourceRepoInput{Name: strPtrSR("Renamed")})
	if err != nil || got.LoomWorkspace == nil || *got.LoomWorkspace != "weaver" {
		t.Fatalf("an update without the field must keep it: %+v, %v", got, err)
	}

	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID,
		UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: nil})
	if err != nil || got.LoomWorkspace != nil {
		t.Fatalf("clear with null: %+v, %v", got, err)
	}

	e.catalog.repos[repo.ID].LoomWorkspace = strPtrSR("weaver")
	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID,
		UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("  ")})
	if err != nil || got.LoomWorkspace != nil {
		t.Fatalf("clear with blank: %+v, %v", got, err)
	}
}
```

- [ ] **Step 2: Write the failing handler test**

Append to `api/internal/handler/source_repo_test.go`:

```go
func TestSourceRepoHandler_UpdateLoomWorkspace(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleAdmin)
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"loom_workspace":"weaver"}`, info, params))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["loom_workspace"] != "weaver" {
		t.Fatalf("set: status %d body %v", w.Code, got)
	}

	w = httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"Renamed"}`, info, params))
	got = nil
	srData(t, w, &got)
	if got["loom_workspace"] != "weaver" {
		t.Fatalf("absent field must keep the mapping: %v", got)
	}

	w = httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"loom_workspace":null}`, info, params))
	got = nil
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["loom_workspace"] != nil {
		t.Fatalf("null must clear: status %d body %v", w.Code, got)
	}

	w = httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"loom_workspace":42}`, info, params))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("a non-string must be 400, got %d", w.Code)
	}
}
```

- [ ] **Step 3: Run them to verify they fail**

Run: `loom job run -d "source repo tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "LoomWorkspace" -v -race'`
Expected: FAIL to compile — `unknown field LoomWorkspaceSet in struct literal of type UpdateSourceRepoInput`.

- [ ] **Step 4: Implement the repository change**

In `api/internal/repository/source_repo.go`, replace `sourceRepoColumns`:

```go
const sourceRepoColumns = `sr.id, sr.namespace_id, sr.name, sr.url, sr.provider, sr.token_enc,
	sr.full_name, sr.description, sr.default_branch, sr.visibility, sr.archived, sr.stars,
	sr.sync_status, sr.sync_error, sr.last_synced_at, sr.loom_workspace, sr.created_by, sr.created_at, sr.updated_at`
```

In `scanSourceRepo`, change the declarations and `dest` and add the mapping:

```go
	var tokenEnc, fullName, description, defaultBranch, visibility, syncError, loomWorkspace sql.NullString
	var archived sql.NullBool
	var stars sql.NullInt64
	var lastSynced sql.NullTime

	dest := []any{&r.ID, &r.NamespaceID, &r.Name, &r.URL, &r.Provider, &tokenEnc,
		&fullName, &description, &defaultBranch, &visibility, &archived, &stars,
		&r.SyncStatus, &syncError, &lastSynced, &loomWorkspace, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt}
```

and after `r.SyncError = sourceRepoNullString(syncError)`:

```go
	r.LoomWorkspace = sourceRepoNullString(loomWorkspace)
```

Replace the body of `Update`'s query:

```go
	err := r.db.QueryRowContext(ctx,
		`UPDATE source_repositories
		 SET name = $2, token_enc = $3, sync_status = $4, sync_error = $5, loom_workspace = $6, updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL
		 RETURNING updated_at`,
		repo.ID, repo.Name, repo.TokenEnc, repo.SyncStatus, repo.SyncError, repo.LoomWorkspace,
	).Scan(&repo.UpdatedAt)
```

Then check every other query in the file that selects `sourceRepoColumns` without the `sr` alias or lists columns by hand: `grep -n "sync_error, sr.last_synced_at\|last_synced_at, created_by" api/internal/repository/*.go`. Every hand-written column list that `scanSourceRepo` reads must gain `loom_workspace` in the same position (after `last_synced_at`).

- [ ] **Step 5: Implement the service change**

In `api/internal/service/source_repo.go`, replace `UpdateSourceRepoInput`:

```go
type UpdateSourceRepoInput struct {
	Name  *string
	Token *string
	// LoomWorkspaceSet says the request carried loom_workspace; LoomWorkspace
	// nil or blank then clears the mapping.
	LoomWorkspaceSet bool
	LoomWorkspace    *string
}
```

In `UpdateNamespaceRepo`, after the `if input.Name != nil { … }` block, add:

```go
	if input.LoomWorkspaceSet {
		repo.LoomWorkspace = nil
		if input.LoomWorkspace != nil {
			if ws := strings.TrimSpace(*input.LoomWorkspace); ws != "" {
				repo.LoomWorkspace = &ws
			}
		}
	}
```

- [ ] **Step 6: Implement the handler change**

In `api/internal/handler/source_repo.go`:

```go
type updateSourceRepoRequest struct {
	Name          *string         `json:"name,omitempty"`
	Token         *string         `json:"token,omitempty"`
	LoomWorkspace json.RawMessage `json:"loom_workspace,omitempty"`
}
```

In `sourceRepoResponse`, after `LastSyncedAt`, add `LoomWorkspace *string `json:"loom_workspace"``, and in `toSourceRepoResponse` add `LoomWorkspace: r.LoomWorkspace,` to the literal.

In `UpdateNamespace`, replace the service call with:

```go
	input := service.UpdateSourceRepoInput{Name: req.Name, Token: req.Token}
	if req.LoomWorkspace != nil {
		input.LoomWorkspaceSet = true
		if string(req.LoomWorkspace) != "null" {
			ws, ok := unmarshalField[string](w, req.LoomWorkspace, "loom_workspace")
			if !ok {
				return
			}
			input.LoomWorkspace = &ws
		}
	}
	repo, err := h.repos.UpdateNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID, input)
```

(`omitempty` on a `json.RawMessage` leaves it nil when the key is absent; a JSON `null` arrives as the four bytes `null`.)

- [ ] **Step 7: Run the tests to verify they pass**

Run: `loom job run -d "source repo tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ ./internal/repository/ -run "SourceRepo|LoomWorkspace|UpdateNamespaceRepo" -v -race'`
Expected: PASS, including the existing source repository tests.

- [ ] **Step 8: Commit**

```bash
git add api/internal/repository/source_repo.go api/internal/service/source_repo.go api/internal/service/source_repo_test.go api/internal/handler/source_repo.go api/internal/handler/source_repo_test.go
git commit -m "Map a source repository to a loom workspace" -- api/internal/repository/source_repo.go api/internal/service/source_repo.go api/internal/service/source_repo_test.go api/internal/handler/source_repo.go api/internal/handler/source_repo_test.go
```

---

### Task 5: `loom.Client`

**Files:**
- Create: `api/internal/loom/client.go`
- Test: `api/internal/loom/client_test.go`

- [ ] **Step 1: Write the failing test**

`api/internal/loom/client_test.go`:

```go
package loom

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// stub answers each "METHOD /path" with a status and body, and records the
// last request it saw.
type stub struct {
	routes map[string]struct {
		status int
		body   string
	}
	lastAuth  string
	lastBody  string
	lastQuery url.Values
}

func newStub(t *testing.T) (*stub, *Client) {
	t.Helper()
	s := &stub{routes: map[string]struct {
		status int
		body   string
	}{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.lastAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		s.lastBody = string(b)
		s.lastQuery = r.URL.Query()
		route, ok := s.routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such route"}`))
			return
		}
		w.WriteHeader(route.status)
		_, _ = w.Write([]byte(route.body))
	}))
	t.Cleanup(srv.Close)
	return s, New(srv.URL+"/", "secret")
}

func (s *stub) on(method, path string, status int, body string) {
	s.routes[method+" "+path] = struct {
		status int
		body   string
	}{status, body}
}

func TestWorkspaces(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/workspaces", 200, `[{"name":"weaver","label":"Weaver"}]`)
	ws, err := c.Workspaces(context.Background())
	if err != nil || len(ws) != 1 || ws[0] != (Workspace{Name: "weaver", Label: "Weaver"}) {
		t.Fatalf("got %+v, %v", ws, err)
	}
	if s.lastAuth != "Bearer secret" {
		t.Fatalf("auth header %q", s.lastAuth)
	}
}

func TestCreate(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":9007199254740991,"notices":null}`)
	id, err := c.Create(context.Background(), CreateRequest{
		Workspace: "weaver", Title: "[P-1] t", Prompt: "p",
		MCPServers: map[string]MCPServer{"weaver": {Command: "weaver-mcp", Env: map[string]string{"WEAVER_API_KEY": "k"}}},
	})
	if err != nil || id != 9007199254740991 {
		t.Fatalf("got %d, %v", id, err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	mcp := body["mcp_servers"].(map[string]any)["weaver"].(map[string]any)
	if body["workspace"] != "weaver" || mcp["command"] != "weaver-mcp" || mcp["env"].(map[string]any)["WEAVER_API_KEY"] != "k" {
		t.Fatalf("request body %s", s.lastBody)
	}
	if _, ok := mcp["args"]; ok {
		t.Fatal("empty args must be omitted")
	}
}

func TestCreate_NoID(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"notices":null}`)
	if _, err := c.Create(context.Background(), CreateRequest{}); err == nil {
		t.Fatal("a 201 without an id must be an error")
	}
}

func TestSession(t *testing.T) {
	s, c := newStub(t)
	raw := `{"id":7,"status":"Prompting","group":"needs_you","verdict":"needs_you","wait":{"reason":"question","detail":"d"},"asks":[]}`
	s.on("GET", "/api/v1/sessions/7", 200, raw)
	got, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != raw {
		t.Fatalf("raw JSON must pass through unchanged: %s", got)
	}
	want := SessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", WaitReason: "question"}
	if st != want {
		t.Fatalf("state %+v, want %+v", st, want)
	}
}

func TestTurnsSendAnswerKill(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7/turns", 200, `{"turns":[]}`)
	s.on("POST", "/api/v1/sessions/7/send", 200, `{"notices":null}`)
	s.on("POST", "/api/v1/sessions/7/asks/a b/answer", 200, `{"notices":null}`)
	s.on("POST", "/api/v1/sessions/7/kill", 200, `{"notices":null}`)
	ctx := context.Background()

	raw, err := c.Turns(ctx, 7, url.Values{"before": {"12"}})
	if err != nil || string(raw) != `{"turns":[]}` || s.lastQuery.Get("before") != "12" {
		t.Fatalf("turns: %s, %v, query %v", raw, err, s.lastQuery)
	}
	if err := c.Send(ctx, 7, json.RawMessage(`{"text":"hi"}`)); err != nil || s.lastBody != `{"text":"hi"}` {
		t.Fatalf("send: %v, body %s", err, s.lastBody)
	}
	if err := c.Answer(ctx, 7, "a b", json.RawMessage(`{"allow":true}`)); err != nil || s.lastBody != `{"allow":true}` {
		t.Fatalf("answer: %v, body %s", err, s.lastBody)
	}
	if err := c.Kill(ctx, 7); err != nil {
		t.Fatalf("kill: %v", err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		check  func(error) bool
	}{
		{401, `{"error":"bad token"}`, func(err error) bool { return errors.Is(err, ErrUnauthorized) }},
		{404, `{"error":"no such session"}`, func(err error) bool { return errors.Is(err, ErrNotFound) }},
		{500, `oops`, func(err error) bool { return errors.Is(err, ErrUnreachable) }},
		{409, `{"error":"title taken"}`, func(err error) bool {
			var rej *RejectedError
			return errors.As(err, &rej) && rej.Status == 409 && rej.Message == "title taken"
		}},
		{400, `not json`, func(err error) bool {
			var rej *RejectedError
			return errors.As(err, &rej) && rej.Status == 400 && rej.Message == "not json"
		}},
	}
	for _, c := range cases {
		s, cl := newStub(t)
		s.on("POST", "/api/v1/sessions/1/send", c.status, c.body)
		err := cl.Send(context.Background(), 1, json.RawMessage(`{}`))
		if !c.check(err) {
			t.Errorf("status %d: got %v", c.status, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("status %d: the error leaks the token: %v", c.status, err)
		}
	}
}

func TestUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1", "secret")
	_, err := c.Workspaces(context.Background())
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "loom client tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -v -race'`
Expected: FAIL — `undefined: New` (no non-test files in the package).

- [ ] **Step 3: Implement**

`api/internal/loom/client.go`:

```go
// Package loom is Weaver's client for loom's integration API: the
// bearer-token listener a loom daemon on the same machine serves (spec
// docs/superpowers/specs/2026-11-30-loom-integration-design.md, section 1).
// Relayed bodies stay raw JSON, so Weaver never reshapes loom's types.
package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultTimeout bounds every call but Create.
	DefaultTimeout = 15 * time.Second
	// CreateTimeout bounds Create, which loom answers once the session runs.
	CreateTimeout = 60 * time.Second
	// maxBody caps a response read from loom.
	maxBody = 8 << 20
)

var (
	// ErrUnreachable is a dial failure, a timeout or a 5xx from loom.
	ErrUnreachable = errors.New("loom is unreachable")
	// ErrUnauthorized is loom refusing the integration token (401).
	ErrUnauthorized = errors.New("loom refused the integration token")
	// ErrNotFound is loom answering 404: it has no such session.
	ErrNotFound = errors.New("loom has no such session")
)

// RejectedError is loom answering 400 or 409; Message is loom's error text.
type RejectedError struct {
	Status  int
	Message string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("loom rejected the request (%d): %s", e.Status, e.Message)
}

// Workspace is a loom workspace, as GET /workspaces lists it.
type Workspace struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// MCPServer is one entry of a create request's mcp_servers.
type MCPServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// CreateRequest is POST /sessions' body.
type CreateRequest struct {
	Workspace  string               `json:"workspace"`
	Title      string               `json:"title"`
	Prompt     string               `json:"prompt"`
	MCPServers map[string]MCPServer `json:"mcp_servers,omitempty"`
}

// SessionState is what Weaver stores of loom's Session object.
type SessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
}

// Client calls one loom integration listener.
type Client struct {
	baseURL    string
	token      string
	http       *http.Client
	createHTTP *http.Client
}

// New returns a Client for the listener at baseURL, authenticating with token.
func New(baseURL, token string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		http:       &http.Client{Timeout: DefaultTimeout},
		createHTTP: &http.Client{Timeout: CreateTimeout},
	}
}

// Workspaces lists loom's registered workspaces.
func (c *Client) Workspaces(ctx context.Context) ([]Workspace, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, "/workspaces", nil, nil)
	if err != nil {
		return nil, err
	}
	var ws []Workspace
	if err := json.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("decoding loom workspaces: %w", err)
	}
	return ws, nil
}

// Create starts a session and returns its loom ID.
func (c *Client) Create(ctx context.Context, req CreateRequest) (int64, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return 0, fmt.Errorf("encoding loom create request: %w", err)
	}
	data, err := c.do(ctx, c.createHTTP, http.MethodPost, "/sessions", nil, body)
	if err != nil {
		return 0, err
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return 0, fmt.Errorf("decoding loom create response: %w", err)
	}
	if out.ID == 0 {
		return 0, errors.New("loom created a session but answered no id")
	}
	return out.ID, nil
}

// Session returns loom's Session object unchanged, and the fields Weaver stores.
func (c *Client) Session(ctx context.Context, id int64) (json.RawMessage, SessionState, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, ""), nil, nil)
	if err != nil {
		return nil, SessionState{}, err
	}
	var s struct {
		Status  string `json:"status"`
		Group   string `json:"group"`
		Verdict string `json:"verdict"`
		Wait    struct {
			Reason string `json:"reason"`
		} `json:"wait"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, SessionState{}, fmt.Errorf("decoding loom session: %w", err)
	}
	return json.RawMessage(data), SessionState{Status: s.Status, Group: s.Group, Verdict: s.Verdict, WaitReason: s.Wait.Reason}, nil
}

// Turns returns a page of the session's turns unchanged.
func (c *Client) Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, "/turns"), query, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// Send queues body ({text}) as the person's message.
func (c *Client) Send(ctx context.Context, id int64, body json.RawMessage) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/send"), nil, body)
	return err
}

// Answer answers one of the session's asks with body (loom's AnswerBody).
func (c *Client) Answer(ctx context.Context, id int64, ask string, body json.RawMessage) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/asks/"+url.PathEscape(ask)+"/answer"), nil, body)
	return err
}

// Kill kills the session: its agent, tmux session and worktree.
func (c *Client) Kill(ctx context.Context, id int64) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/kill"), nil, nil)
	return err
}

func sessionPath(id int64, rest string) string {
	return "/sessions/" + strconv.FormatInt(id, 10) + rest
}

// do sends one request and maps loom's status to the package's errors. It
// never puts the token or a body in an error.
func (c *Client) do(ctx context.Context, hc *http.Client, method, path string, query url.Values, body []byte) ([]byte, error) {
	target := c.baseURL + "/api/v1" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rdr)
	if err != nil {
		return nil, fmt.Errorf("building loom request %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s %s: %v", ErrUnreachable, method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("%w: reading %s %s: %v", ErrUnreachable, method, path, err)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return data, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusConflict:
		return nil, &RejectedError{Status: resp.StatusCode, Message: errorText(data)}
	default:
		return nil, fmt.Errorf("%w: %s %s answered %d", ErrUnreachable, method, path, resp.StatusCode)
	}
}

// errorText is loom's {"error": "..."} message, or the trimmed body.
func errorText(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return e.Error
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "loom client tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -v -race -cover'`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go
git commit -m "Add a client for loom's integration API" -- api/internal/loom/client.go api/internal/loom/client_test.go
```

---
### Task 6: `LoomSessionRepository`

**Files:**
- Create: `api/internal/repository/loom_session.go`

No unit test (the package has none; see the ground rules). The service tests in Tasks 8–10 run against an in-memory fake with the same contract, documented on each method below.

- [ ] **Step 1: Implement**

`api/internal/repository/loom_session.go`:

```go
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomSessionRepository persists loom agent sessions (loom_sessions).
type LoomSessionRepository struct {
	db *sql.DB
}

// NewLoomSessionRepository creates a LoomSessionRepository.
func NewLoomSessionRepository(db *sql.DB) *LoomSessionRepository {
	return &LoomSessionRepository{db: db}
}

const loomSessionColumns = `id, work_item_id, source_repository_id, loom_workspace, loom_session_id, title,
	started_by, api_key_id, status, session_group, verdict, wait_reason, synced_at, sync_error, ended_at,
	created_at, updated_at`

type loomSessionScanner interface {
	Scan(dest ...any) error
}

func scanLoomSession(s loomSessionScanner, r *model.LoomSession) error {
	var srcRepo, startedBy, keyID uuid.NullUUID
	var loomID sql.NullInt64
	var group, verdict, wait, syncErr sql.NullString
	var synced, ended sql.NullTime
	if err := s.Scan(&r.ID, &r.WorkItemID, &srcRepo, &r.LoomWorkspace, &loomID, &r.Title,
		&startedBy, &keyID, &r.Status, &group, &verdict, &wait, &synced, &syncErr, &ended,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return err
	}
	if srcRepo.Valid {
		r.SourceRepositoryID = &srcRepo.UUID
	}
	if startedBy.Valid {
		r.StartedBy = &startedBy.UUID
	}
	if keyID.Valid {
		r.APIKeyID = &keyID.UUID
	}
	if loomID.Valid {
		r.LoomSessionID = &loomID.Int64
	}
	r.SessionGroup = sourceRepoNullString(group)
	r.Verdict = sourceRepoNullString(verdict)
	r.WaitReason = sourceRepoNullString(wait)
	r.SyncError = sourceRepoNullString(syncErr)
	if synced.Valid {
		t := synced.Time.UTC()
		r.SyncedAt = &t
	}
	if ended.Valid {
		t := ended.Time.UTC()
		r.EndedAt = &t
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return nil
}

// Create inserts s. It returns model.ErrConflict when the work item already
// has an active session (the loom_sessions_active index).
func (r *LoomSessionRepository) Create(ctx context.Context, s *model.LoomSession) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO loom_sessions (id, work_item_id, source_repository_id, loom_workspace, title, started_by, status)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 RETURNING created_at, updated_at`,
		s.ID, s.WorkItemID, s.SourceRepositoryID, s.LoomWorkspace, s.Title, s.StartedBy, s.Status,
	).Scan(&s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == "loom_sessions_active" {
			return model.ErrConflict
		}
		return fmt.Errorf("inserting loom session: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	s.UpdatedAt = s.UpdatedAt.UTC()
	return nil
}

func (r *LoomSessionRepository) exec(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// SetAPIKey records the minted agent key.
func (r *LoomSessionRepository) SetAPIKey(ctx context.Context, id, keyID uuid.UUID) error {
	return r.exec(ctx, "recording loom session key",
		`UPDATE loom_sessions SET api_key_id = $2, updated_at = now() WHERE id = $1`, id, keyID)
}

// SetLoomSessionID records loom's ID for the session.
func (r *LoomSessionRepository) SetLoomSessionID(ctx context.Context, id uuid.UUID, loomID int64) error {
	return r.exec(ctx, "recording loom session id",
		`UPDATE loom_sessions SET loom_session_id = $2, updated_at = now() WHERE id = $1`, id, loomID)
}

// UpdateState stores loom's state as read at `at` and clears sync_error.
// An ended row is left alone.
func (r *LoomSessionRepository) UpdateState(ctx context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	return r.exec(ctx, "updating loom session state",
		`UPDATE loom_sessions
		 SET status = $2, session_group = NULLIF($3, ''), verdict = NULLIF($4, ''), wait_reason = NULLIF($5, ''),
		     synced_at = $6, sync_error = NULL, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`,
		id, st.Status, st.Group, st.Verdict, st.WaitReason, at.UTC())
}

// SetSyncError records why loom could not be read at `at`.
func (r *LoomSessionRepository) SetSyncError(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	return r.exec(ctx, "recording loom session sync error",
		`UPDATE loom_sessions SET sync_error = $2, synced_at = $3, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, key, at.UTC())
}

// End marks the session ended at `at` and forgets its key. Ending an ended
// row changes nothing.
func (r *LoomSessionRepository) End(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "ending loom session",
		`UPDATE loom_sessions SET ended_at = $2, api_key_id = NULL, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, at.UTC())
}

// Delete removes a row (an abandoned start).
func (r *LoomSessionRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.exec(ctx, "deleting loom session", `DELETE FROM loom_sessions WHERE id = $1`, id)
}

// LatestForItem returns the work item's active session, else its most
// recently created one; model.ErrNotFound when it never had one.
func (r *LoomSessionRepository) LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	err := scanLoomSession(r.db.QueryRowContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE work_item_id = $1
		 ORDER BY (ended_at IS NULL) DESC, created_at DESC LIMIT 1`, workItemID), &s)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session: %w", err)
	}
	return &s, nil
}

// ListActive returns every session not yet ended, oldest first.
func (r *LoomSessionRepository) ListActive(ctx context.Context) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE ended_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing active loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing active loom sessions: %w", err)
	}
	return out, nil
}
```

- [ ] **Step 2: Build and vet**

Run: `loom job run -d "api build" -- nix develop -c sh -c 'cd api && go build ./... && go vet ./internal/repository/'`
Expected: exit 0, no output.

- [ ] **Step 3: Commit**

```bash
git add api/internal/repository/loom_session.go
git commit -m "Add the loom session repository" -- api/internal/repository/loom_session.go
```

---

### Task 7: Session title and prompt

**Files:**
- Create: `api/internal/service/agent_prompt.go`
- Create: `api/internal/service/agent_prompt.tmpl`
- Test: `api/internal/service/agent_prompt_test.go`, `api/internal/service/testdata/agent_prompt.golden`

- [ ] **Step 1: Add the dependency**

Run: `loom job run -d "go get runewidth" -- nix develop -c sh -c 'cd api && go get github.com/mattn/go-runewidth@latest && go mod tidy'`
Expected: `api/go.mod` lists `github.com/mattn/go-runewidth` as a direct requirement; `api/go.sum` updated. (Loom measures titles with the same library.)

- [ ] **Step 2: Write the failing test**

`api/internal/service/agent_prompt_test.go`:

```go
package service

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata golden files")

func testWidth(s string) int {
	c := runewidth.NewCondition()
	c.EastAsianWidth = false
	return c.StringWidth(s)
}

func TestAgentSessionTitle(t *testing.T) {
	if got := agentSessionTitle("PROJ-23", "Fix   login\nredirect"); got != "[PROJ-23] Fix login redirect" {
		t.Fatalf("short title: %q", got)
	}
	long := agentSessionTitle("PROJ-23", "Make the sidebar remember its collapsed state across reloads")
	if testWidth(long) > 32 || !strings.HasPrefix(long, "[PROJ-23] Make") || !strings.HasSuffix(long, "…") {
		t.Fatalf("long title: %q (width %d)", long, testWidth(long))
	}
	wide := agentSessionTitle("P-1", "日本語のタイトルがとても長いのでカットされる")
	if testWidth(wide) > 32 || !strings.HasPrefix(wide, "[P-1] 日本") || !strings.HasSuffix(wide, "…") {
		t.Fatalf("wide title: %q (width %d)", wide, testWidth(wide))
	}
}

func goldenPromptData() agentPromptData {
	return agentPromptData{
		DisplayID:     "PROJ-23",
		Title:         "Fix login redirect",
		Type:          "bug",
		ItemURL:       "http://weaver.test/acme/projects/PROJ/items/23",
		RepoName:      "acme/weaver",
		DefaultBranch: "main",
		Description:   "After login the app sends people to /home instead of where they were.",
		Instructions:  "Start with the API side only.",
	}
}

func TestRenderAgentPrompt_Golden(t *testing.T) {
	got, err := renderAgentPrompt(goldenPromptData())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "agent_prompt.golden")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("prompt differs from %s:\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestRenderAgentPrompt_Optional(t *testing.T) {
	d := goldenPromptData()
	d.Instructions = ""
	d.Description = ""
	d.DefaultBranch = ""
	got, err := renderAgentPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"## Extra instructions", "default branch", "was cut"} {
		if strings.Contains(got, absent) {
			t.Errorf("prompt should not contain %q:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "(No description.)") {
		t.Errorf("an empty description should say so:\n%s", got)
	}
}

func TestRenderAgentPrompt_CutsDescription(t *testing.T) {
	d := goldenPromptData()
	d.Description = strings.Repeat("é", 40000) // 80,000 bytes
	got, err := renderAgentPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > loomMaxPromptBytes {
		t.Fatalf("prompt is %d bytes, over %d", len(got), loomMaxPromptBytes)
	}
	if !strings.Contains(got, "get_work_item") || !strings.Contains(got, "was cut") {
		t.Fatal("a cut description must say so and point at get_work_item")
	}
	if !strings.Contains(got, "Start with the API side only.") || !strings.Contains(got, "Prefix every commit message with [PROJ-23].") {
		t.Fatal("only the description may be cut")
	}
	if !strings.Contains(got, "éé") || strings.ContainsRune(got, '\uFFFD') {
		t.Fatal("the cut must keep whole runes")
	}
}
```

- [ ] **Step 3: Run it to verify it fails**

Run: `loom job run -d "prompt tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "AgentSessionTitle|RenderAgentPrompt" -v'`
Expected: FAIL — `undefined: agentSessionTitle`, `undefined: agentPromptData`, `undefined: renderAgentPrompt`, `undefined: loomMaxPromptBytes`.

- [ ] **Step 4: Write the template**

`api/internal/service/agent_prompt.tmpl` (exactly this text, ending with a newline):

```text
You are working on Weaver work item {{.DisplayID}}: {{.Title}}

- Type: {{.Type}}
- In Weaver: {{.ItemURL}}
- Repository: {{.RepoName}}{{if .DefaultBranch}} (default branch: {{.DefaultBranch}}){{end}}

## Description

{{if .Description}}{{.Description}}{{else}}(No description.){{end}}
{{- if .DescriptionCut}}

(The description was cut to fit. Read the full text with the weaver MCP tool get_work_item.)
{{- end}}

## How to work

- Before you start, read {{.DisplayID}} and its latest comments with the weaver MCP tools get_work_item and list_comments.
- When you start, comment on {{.DisplayID}} with a short plan (add_comment).
- Ask your questions here, in this session: they appear on the item's Agent tab in Weaver.
- When you finish, comment on {{.DisplayID}} with a summary, your branch and any pull request.
- Prefix every commit message with [{{.DisplayID}}].
- Never change the item's status, assignee or other fields: comment only.
{{- if .Instructions}}

## Extra instructions

{{.Instructions}}
{{- end}}
```

- [ ] **Step 5: Implement**

`api/internal/service/agent_prompt.go`:

```go
package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

const (
	// loomMaxTitleWidth is loom's core.MaxTitleWidth, in display columns.
	loomMaxTitleWidth = 32
	// loomMaxPromptBytes is the largest prompt loom's create accepts.
	loomMaxPromptBytes = 64 << 10
	// agentPromptCutSlack covers the cut note added when the description is cut.
	agentPromptCutSlack = 256
)

//go:embed agent_prompt.tmpl
var agentPromptSource string

// agentPromptTemplate is parsed once and only read afterwards.
var agentPromptTemplate = template.Must(template.New("agent_prompt").Parse(agentPromptSource))

// agentPromptData is what agent_prompt.tmpl renders.
type agentPromptData struct {
	DisplayID      string
	Title          string
	Type           string
	ItemURL        string
	RepoName       string
	DefaultBranch  string
	Description    string
	DescriptionCut bool
	Instructions   string
}

// agentSessionTitle is "[<displayID>] <title>" with whitespace collapsed, cut
// to loom's 32 display columns with a trailing "…". The ID leads, so a cut
// never reaches it.
func agentSessionTitle(displayID, title string) string {
	cond := runewidth.NewCondition()
	cond.EastAsianWidth = false
	full := "[" + displayID + "] " + strings.Join(strings.Fields(title), " ")
	if cond.StringWidth(full) <= loomMaxTitleWidth {
		return full
	}
	return cond.Truncate(full, loomMaxTitleWidth, "…")
}

// renderAgentPrompt renders the prompt, cutting only the description (at a
// rune boundary, with a note) until it fits loom's limit.
func renderAgentPrompt(d agentPromptData) (string, error) {
	out, err := execAgentPrompt(d)
	if err != nil {
		return "", err
	}
	for len(out) > loomMaxPromptBytes {
		if d.Description == "" {
			return "", fmt.Errorf("agent prompt is %d bytes without a description", len(out))
		}
		d.DescriptionCut = true
		keep := len(d.Description) - (len(out) - loomMaxPromptBytes) - agentPromptCutSlack
		d.Description = cutUTF8(d.Description, max(keep, 0))
		if out, err = execAgentPrompt(d); err != nil {
			return "", err
		}
	}
	return out, nil
}

func execAgentPrompt(d agentPromptData) (string, error) {
	var buf bytes.Buffer
	if err := agentPromptTemplate.Execute(&buf, d); err != nil {
		return "", fmt.Errorf("rendering agent prompt: %w", err)
	}
	return buf.String(), nil
}

// cutUTF8 returns at most n bytes of s, never splitting a rune.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
```

- [ ] **Step 6: Create the golden file and review it**

Run: `loom job run -d "prompt golden" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestRenderAgentPrompt_Golden -update'`
Then read `api/internal/service/testdata/agent_prompt.golden` and check it against the template by eye: the first line is `You are working on Weaver work item PROJ-23: Fix login redirect`, there is one blank line between sections, the description follows `## Description`, there is no cut note, and the file ends with `Start with the API side only.` and one newline.

- [ ] **Step 7: Run the tests to verify they pass**

Run: `loom job run -d "prompt tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "AgentSessionTitle|RenderAgentPrompt" -v -race'`
Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add api/go.mod api/go.sum api/internal/service/agent_prompt.go api/internal/service/agent_prompt.tmpl api/internal/service/agent_prompt_test.go api/internal/service/testdata/agent_prompt.golden
git commit -m "Render the loom session title and agent prompt" -- api/go.mod api/go.sum api/internal/service/agent_prompt.go api/internal/service/agent_prompt.tmpl api/internal/service/agent_prompt_test.go api/internal/service/testdata/agent_prompt.golden
```

---

### Task 8: `AgentSessionService` — deps, access, start

**Files:**
- Create: `api/internal/service/agent_session.go`
- Test: `api/internal/service/agent_session_test.go`

- [ ] **Step 1: Write the test fakes and failing start tests**

`api/internal/service/agent_session_test.go`:

```go
package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// --- fakes ---

type asFakeSessions struct {
	rows                             map[uuid.UUID]*model.LoomSession
	createErr, setKeyErr, setLoomErr error
	deleted                          []uuid.UUID
	clock                            func() time.Time
}

func (f *asFakeSessions) Create(_ context.Context, s *model.LoomSession) error {
	if f.createErr != nil {
		return f.createErr
	}
	for _, r := range f.rows {
		if r.WorkItemID == s.WorkItemID && r.EndedAt == nil {
			return model.ErrConflict
		}
	}
	s.CreatedAt, s.UpdatedAt = f.clock(), f.clock()
	cp := *s
	f.rows[s.ID] = &cp
	return nil
}
func (f *asFakeSessions) SetAPIKey(_ context.Context, id, keyID uuid.UUID) error {
	if f.setKeyErr != nil {
		return f.setKeyErr
	}
	f.rows[id].APIKeyID = &keyID
	return nil
}
func (f *asFakeSessions) SetLoomSessionID(_ context.Context, id uuid.UUID, loomID int64) error {
	if f.setLoomErr != nil {
		return f.setLoomErr
	}
	f.rows[id].LoomSessionID = &loomID
	return nil
}
func (f *asFakeSessions) UpdateState(_ context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	r := f.rows[id]
	if r.EndedAt != nil {
		return nil
	}
	r.Status, r.SessionGroup, r.Verdict, r.WaitReason = st.Status, asNilIfEmpty(st.Group), asNilIfEmpty(st.Verdict), asNilIfEmpty(st.WaitReason)
	r.SyncedAt, r.SyncError = &at, nil
	return nil
}
func (f *asFakeSessions) SetSyncError(_ context.Context, id uuid.UUID, key string, at time.Time) error {
	f.rows[id].SyncError, f.rows[id].SyncedAt = &key, &at
	return nil
}
func (f *asFakeSessions) End(_ context.Context, id uuid.UUID, at time.Time) error {
	r := f.rows[id]
	if r.EndedAt == nil {
		r.EndedAt, r.APIKeyID = &at, nil
	}
	return nil
}
func (f *asFakeSessions) Delete(_ context.Context, id uuid.UUID) error {
	delete(f.rows, id)
	f.deleted = append(f.deleted, id)
	return nil
}
func (f *asFakeSessions) LatestForItem(_ context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	var best *model.LoomSession
	for _, r := range f.rows {
		if r.WorkItemID != itemID {
			continue
		}
		if best == nil || (r.EndedAt == nil && best.EndedAt != nil) ||
			((r.EndedAt == nil) == (best.EndedAt == nil) && r.CreatedAt.After(best.CreatedAt)) {
			best = r
		}
	}
	if best == nil {
		return nil, model.ErrNotFound
	}
	cp := *best
	return &cp, nil
}
func (f *asFakeSessions) ListActive(_ context.Context) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

func asNilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type asFakeProjects struct{ byKey map[string]*model.Project }

func (f *asFakeProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if p, ok := f.byKey[key]; ok {
		return p, nil
	}
	return nil, model.ErrNotFound
}

type asFakeMembers struct{ roles map[[2]uuid.UUID]string }

func (f *asFakeMembers) GetByProjectAndUser(_ context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error) {
	if role, ok := f.roles[[2]uuid.UUID{projectID, userID}]; ok {
		return &model.ProjectMember{ID: uuid.New(), ProjectID: projectID, UserID: userID, Role: role}, nil
	}
	return nil, model.ErrNotFound
}

type asFakeItems struct{ byNumber map[int]*model.WorkItem }

func (f *asFakeItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if it, ok := f.byNumber[n]; ok {
		return it, nil
	}
	return nil, model.ErrNotFound
}

type asFakeLinks struct{ links []model.WorkItemSourceRepo }

func (f *asFakeLinks) ListByWorkItem(context.Context, uuid.UUID, uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	return f.links, nil
}

type asFakeNSResolver struct{ slug string }

func (f *asFakeNSResolver) ResolveNamespacesByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) {
	out := map[uuid.UUID]model.ProjectNamespaceInfo{}
	for _, id := range ids {
		out[id] = model.ProjectNamespaceInfo{NamespaceSlug: f.slug}
	}
	return out, nil
}

type asFakeNamespaces struct{ ns *model.Namespace }

func (f *asFakeNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if f.ns != nil && f.ns.Slug == slug {
		return f.ns, nil
	}
	return nil, model.ErrNotFound
}

type asFakeNSMembers struct{ roles map[[2]uuid.UUID]string }

func (f *asFakeNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	if role, ok := f.roles[[2]uuid.UUID{nsID, userID}]; ok {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: userID, Role: role}, nil
	}
	return nil, model.ErrNotFound
}

type asFakeUsers struct{ byEmail map[string]*model.User }

func (f *asFakeUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if u, ok := f.byEmail[email]; ok {
		return u, nil
	}
	return nil, model.ErrNotFound
}

type asFakeKeys struct {
	minted  []*model.APIKey
	revoked []uuid.UUID
	mintErr error
}

func (f *asFakeKeys) CreateAPIKey(_ context.Context, userID uuid.UUID, name string, perms []string, exp *time.Time) (*model.APIKey, string, error) {
	if f.mintErr != nil {
		return nil, "", f.mintErr
	}
	k := &model.APIKey{ID: uuid.New(), UserID: &userID, Name: name, Permissions: perms, ExpiresAt: exp}
	f.minted = append(f.minted, k)
	return k, "wvk_secret", nil
}
func (f *asFakeKeys) DeleteByID(_ context.Context, id uuid.UUID) error {
	f.revoked = append(f.revoked, id)
	return nil
}

type asFakeLoom struct {
	workspaces    []loom.Workspace
	workspacesErr error
	createID      int64
	createErr     error
	created       []loom.CreateRequest
	raw           map[int64]string
	states        map[int64]loom.SessionState
	sessionErr    map[int64]error
	sessionCalls  int
	turnsQuery    url.Values
	sendErr       error
	answerErr     error
	sent          []string
	answered      []string
	killed        []int64
}

func newASFakeLoom() *asFakeLoom {
	return &asFakeLoom{createID: 7001, raw: map[int64]string{}, states: map[int64]loom.SessionState{}, sessionErr: map[int64]error{}}
}
func (f *asFakeLoom) Workspaces(context.Context) ([]loom.Workspace, error) {
	return f.workspaces, f.workspacesErr
}
func (f *asFakeLoom) Create(_ context.Context, req loom.CreateRequest) (int64, error) {
	f.created = append(f.created, req)
	return f.createID, f.createErr
}
func (f *asFakeLoom) Session(_ context.Context, id int64) (json.RawMessage, loom.SessionState, error) {
	f.sessionCalls++
	if err := f.sessionErr[id]; err != nil {
		return nil, loom.SessionState{}, err
	}
	return json.RawMessage(f.raw[id]), f.states[id], nil
}
func (f *asFakeLoom) Turns(_ context.Context, id int64, q url.Values) (json.RawMessage, error) {
	f.turnsQuery = q
	if err := f.sessionErr[id]; err != nil {
		return nil, err
	}
	return json.RawMessage(`{"turns":[]}`), nil
}
func (f *asFakeLoom) Send(_ context.Context, _ int64, body json.RawMessage) error {
	f.sent = append(f.sent, string(body))
	return f.sendErr
}
func (f *asFakeLoom) Answer(_ context.Context, _ int64, ask string, _ json.RawMessage) error {
	f.answered = append(f.answered, ask)
	return f.answerErr
}
func (f *asFakeLoom) Kill(_ context.Context, id int64) error {
	f.killed = append(f.killed, id)
	return nil
}

// --- env ---

type asEnv struct {
	svc       *AgentSessionService
	sessions  *asFakeSessions
	members   *asFakeMembers
	nsMembers *asFakeNSMembers
	links     *asFakeLinks
	users     *asFakeUsers
	keys      *asFakeKeys
	loom      *asFakeLoom
	ns        *model.Namespace
	project   *model.Project
	item      *model.WorkItem
	repo      model.SourceRepo
	bot       *model.User
	now       time.Time
}

func newASEnv(t *testing.T) *asEnv {
	t.Helper()
	e := &asEnv{now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme"}
	e.project = &model.Project{ID: uuid.New(), Key: "PROJ", NamespaceID: &e.ns.ID}
	desc := "Fix the redirect after login."
	e.item = &model.WorkItem{ID: uuid.New(), ProjectID: e.project.ID, ItemNumber: 23, Type: "bug", Title: "Fix login redirect", Description: &desc}
	ws, branch, full := "weaver", "main", "acme/weaver"
	e.repo = model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, Name: "weaver", URL: "https://github.com/acme/weaver",
		FullName: &full, DefaultBranch: &branch, LoomWorkspace: &ws}
	e.bot = &model.User{ID: uuid.New(), Email: "agent@example.com", IsActive: true}
	e.sessions = &asFakeSessions{rows: map[uuid.UUID]*model.LoomSession{}, clock: func() time.Time { return e.now }}
	e.members = &asFakeMembers{roles: map[[2]uuid.UUID]string{{e.project.ID, e.bot.ID}: model.ProjectRoleMember}}
	e.nsMembers = &asFakeNSMembers{roles: map[[2]uuid.UUID]string{}}
	e.links = &asFakeLinks{links: []model.WorkItemSourceRepo{{SourceRepo: e.repo, Assigned: true}}}
	e.users = &asFakeUsers{byEmail: map[string]*model.User{e.bot.Email: e.bot}}
	e.keys = &asFakeKeys{}
	e.loom = newASFakeLoom()
	e.svc = NewAgentSessionService(e.deps(e.loom))
	return e
}

func (e *asEnv) deps(client LoomClient) AgentSessionDeps {
	d := AgentSessionDeps{
		Sessions:          e.sessions,
		Projects:          &asFakeProjects{byKey: map[string]*model.Project{"PROJ": e.project}},
		Members:           e.members,
		Items:             &asFakeItems{byNumber: map[int]*model.WorkItem{23: e.item}},
		RepoLinks:         e.links,
		ProjectNamespaces: &asFakeNSResolver{slug: "acme"},
		Namespaces:        &asFakeNamespaces{ns: e.ns},
		NSMembers:         e.nsMembers,
		Users:             e.users,
		KeyMinter:         e.keys,
		KeyRevoker:        e.keys,
		AgentUserEmail:    e.bot.Email,
		AgentWeaverURL:    "http://localhost:8080",
		AgentMCPCommand:   "weaver-mcp",
		BaseURL:           "http://weaver.test",
		Now:               func() time.Time { return e.now },
	}
	if client != nil {
		d.Loom = client
	}
	return d
}

func (e *asEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		e.members.roles[[2]uuid.UUID{e.project.ID, info.UserID}] = role
	}
	return info
}

func asKey(err error) string {
	k, _ := model.ErrorKey(err)
	return k
}

func (e *asEnv) start(t *testing.T) *model.LoomSession {
	t.Helper()
	row, err := e.svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return row
}

// --- start ---

func TestAgentStart_Success(t *testing.T) {
	e := newASEnv(t)
	info := e.user(model.ProjectRoleMember)
	row, err := e.svc.Start(context.Background(), info, "PROJ", 23, StartAgentInput{Instructions: "  Start with the API.  "})
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.LoomSessionStarting || row.LoomSessionID == nil || *row.LoomSessionID != 7001 ||
		row.APIKeyID == nil || row.LoomWorkspace != "weaver" || row.Title != "[PROJ-23] Fix login redirect" ||
		*row.StartedBy != info.UserID || *row.SourceRepositoryID != e.repo.ID {
		t.Fatalf("row %+v", row)
	}
	stored := e.sessions.rows[row.ID]
	if stored.LoomSessionID == nil || stored.APIKeyID == nil || *stored.APIKeyID != *row.APIKeyID {
		t.Fatalf("stored row %+v", stored)
	}

	if len(e.keys.minted) != 1 {
		t.Fatalf("minted %d keys", len(e.keys.minted))
	}
	k := e.keys.minted[0]
	if *k.UserID != e.bot.ID || k.Name != "loom PROJ-23" || strings.Join(k.Permissions, ",") != "read,write" ||
		!k.ExpiresAt.Equal(e.now.Add(30*24*time.Hour)) {
		t.Fatalf("key %+v", k)
	}

	if len(e.loom.created) != 1 {
		t.Fatalf("loom creates: %d", len(e.loom.created))
	}
	req := e.loom.created[0]
	mcp := req.MCPServers["weaver"]
	if req.Workspace != "weaver" || req.Title != row.Title || mcp.Command != "weaver-mcp" ||
		mcp.Env["WEAVER_URL"] != "http://localhost:8080" || mcp.Env["WEAVER_API_KEY"] != "wvk_secret" ||
		mcp.Env["WEAVER_NAMESPACE"] != "acme" {
		t.Fatalf("create request %+v", req)
	}
	for _, want := range []string{"PROJ-23: Fix login redirect", "http://weaver.test/acme/projects/PROJ/items/23",
		"acme/weaver (default branch: main)", "Fix the redirect after login.", "## Extra instructions\n\nStart with the API."} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, req.Prompt)
		}
	}
}

func TestAgentStart_Access(t *testing.T) {
	e := newASEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, StartAgentInput{}); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("viewer: %v", err)
	}
	if _, err := e.svc.Start(ctx, e.user(""), "PROJ", 23, StartAgentInput{}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member: %v", err)
	}
	sys := &model.AuthInfo{KeyType: model.KeyTypeSystem}
	if _, err := e.svc.Start(ctx, sys, "PROJ", 23, StartAgentInput{}); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("system key: %v", err)
	}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	if _, err := e.svc.Start(ctx, admin, "PROJ", 23, StartAgentInput{}); err != nil {
		t.Errorf("system admin: %v", err)
	}
	if len(e.keys.minted) != 1 {
		t.Errorf("only the admin's start should mint a key, minted %d", len(e.keys.minted))
	}
}

func TestAgentStart_NotConfigured(t *testing.T) {
	e := newASEnv(t)
	svc := NewAgentSessionService(e.deps(nil))
	if svc.Enabled() {
		t.Fatal("no loom client: Enabled must be false")
	}
	_, err := svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if !errors.Is(err, model.ErrUnavailable) || asKey(err) != "loom_not_configured" {
		t.Fatalf("got %v", err)
	}
}

func TestAgentStart_ActiveSession(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	_, err := e.svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if !errors.Is(err, model.ErrConflict) || asKey(err) != "agent_session_active" {
		t.Fatalf("got %v", err)
	}
	if len(e.keys.minted) != 1 {
		t.Fatalf("a refused start must not mint a key; minted %d", len(e.keys.minted))
	}
}

func TestAgentStart_RepositoryChoice(t *testing.T) {
	ctx := context.Background()
	other := uuid.New()

	e := newASEnv(t)
	_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{SourceRepositoryID: &other})
	if asKey(err) != "agent_repo_not_linked" || !errors.Is(err, model.ErrUnprocessable) {
		t.Errorf("unlinked id: %v", err)
	}

	e = newASEnv(t)
	e.links.links[0].LoomWorkspace = nil
	_, err = e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{SourceRepositoryID: &e.repo.ID})
	if asKey(err) != "agent_repo_no_workspace" {
		t.Errorf("linked without workspace: %v", err)
	}
	_, err = e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if asKey(err) != "agent_repo_no_workspace" {
		t.Errorf("single link without workspace, no id: %v", err)
	}

	e = newASEnv(t)
	second := e.repo
	second.ID = uuid.New()
	e.links.links = append(e.links.links, model.WorkItemSourceRepo{SourceRepo: second})
	_, err = e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if asKey(err) != "agent_repo_not_linked" {
		t.Errorf("two candidates, no id: %v", err)
	}
	row, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{SourceRepositoryID: &second.ID})
	if err != nil || *row.SourceRepositoryID != second.ID {
		t.Errorf("two candidates, explicit id: %+v, %v", row, err)
	}
}

func TestAgentStart_InstructionsTooLong(t *testing.T) {
	e := newASEnv(t)
	_, err := e.svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23,
		StartAgentInput{Instructions: strings.Repeat("x", 8<<10+1)})
	if !errors.Is(err, model.ErrValidation) || asKey(err) != "agent_instructions_too_long" {
		t.Fatalf("got %v", err)
	}
}

func TestAgentStart_BotChecks(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		mutate func(e *asEnv)
		key    string
	}{
		"missing":    {func(e *asEnv) { delete(e.users.byEmail, e.bot.Email) }, "agent_user_missing"},
		"inactive":   {func(e *asEnv) { e.bot.IsActive = false }, "agent_user_missing"},
		"not member": {func(e *asEnv) { delete(e.members.roles, [2]uuid.UUID{e.project.ID, e.bot.ID}) }, "agent_user_not_member"},
		"viewer":     {func(e *asEnv) { e.members.roles[[2]uuid.UUID{e.project.ID, e.bot.ID}] = model.ProjectRoleViewer }, "agent_user_not_member"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			c.mutate(e)
			_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
			if !errors.Is(err, model.ErrConflict) || asKey(err) != c.key {
				t.Fatalf("got %v, want %s", err, c.key)
			}
			if len(e.sessions.rows) != 0 || len(e.keys.minted) != 0 {
				t.Fatal("a refused start must leave no row and mint no key")
			}
		})
	}
}

func TestAgentStart_Rollback(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")

	t.Run("mint fails", func(t *testing.T) {
		e := newASEnv(t)
		e.keys.mintErr = boom
		if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if len(e.sessions.rows) != 0 || len(e.sessions.deleted) != 1 || len(e.keys.revoked) != 0 {
			t.Fatalf("rows %d deleted %d revoked %d", len(e.sessions.rows), len(e.sessions.deleted), len(e.keys.revoked))
		}
	})
	t.Run("storing the key fails", func(t *testing.T) {
		e := newASEnv(t)
		e.sessions.setKeyErr = boom
		if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 || len(e.loom.created) != 0 {
			t.Fatalf("rows %d revoked %d creates %d", len(e.sessions.rows), len(e.keys.revoked), len(e.loom.created))
		}
	})
	t.Run("loom rejects", func(t *testing.T) {
		e := newASEnv(t)
		e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
		_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
		_, params := model.ErrorKey(err)
		if !errors.Is(err, model.ErrConflict) || asKey(err) != "loom_rejected" || params["message"] != "title taken" {
			t.Fatalf("got %v %v", err, params)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 {
			t.Fatalf("rows %d revoked %d", len(e.sessions.rows), len(e.keys.revoked))
		}
	})
	t.Run("loom unreachable", func(t *testing.T) {
		e := newASEnv(t)
		e.loom.createErr = loom.ErrUnreachable
		_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
		if !errors.Is(err, model.ErrUnavailable) || asKey(err) != "loom_unreachable" {
			t.Fatalf("got %v", err)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 {
			t.Fatalf("rows %d revoked %d", len(e.sessions.rows), len(e.keys.revoked))
		}
	})
	t.Run("storing loom's id fails", func(t *testing.T) {
		e := newASEnv(t)
		e.sessions.setLoomErr = boom
		if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if len(e.loom.killed) != 1 || e.loom.killed[0] != 7001 || len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 {
			t.Fatalf("killed %v rows %d revoked %d", e.loom.killed, len(e.sessions.rows), len(e.keys.revoked))
		}
	})
}
```

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "agent session tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestAgentStart -v'`
Expected: FAIL to compile — `undefined: AgentSessionService`, `undefined: AgentSessionDeps`, `undefined: LoomClient`, `undefined: StartAgentInput`.

- [ ] **Step 3: Implement deps, errors, access and start**

`api/internal/service/agent_session.go`:

```go
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

const (
	// agentKeyLifetime is the backstop expiry of a session's minted key.
	agentKeyLifetime = 30 * 24 * time.Hour
	// agentStaleStart is how long a row may wait for loom's ID before the
	// sync task gives it up.
	agentStaleStart = 5 * time.Minute
	// agentMaxInstructions caps the Start dialog's extra instructions, in bytes.
	agentMaxInstructions = 8 << 10
)

var (
	agentReadRoles  = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer}
	agentWriteRoles = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember}
)

// AgentSessionRepository persists loom agent sessions
// (*repository.LoomSessionRepository).
type AgentSessionRepository interface {
	Create(ctx context.Context, s *model.LoomSession) error
	SetAPIKey(ctx context.Context, id, keyID uuid.UUID) error
	SetLoomSessionID(ctx context.Context, id uuid.UUID, loomID int64) error
	UpdateState(ctx context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error
	SetSyncError(ctx context.Context, id uuid.UUID, key string, at time.Time) error
	End(ctx context.Context, id uuid.UUID, at time.Time) error
	Delete(ctx context.Context, id uuid.UUID) error
	LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error)
	ListActive(ctx context.Context) ([]model.LoomSession, error)
}

// LoomClient calls loom's integration API (*loom.Client).
type LoomClient interface {
	Workspaces(ctx context.Context) ([]loom.Workspace, error)
	Create(ctx context.Context, req loom.CreateRequest) (int64, error)
	Session(ctx context.Context, id int64) (json.RawMessage, loom.SessionState, error)
	Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error)
	Send(ctx context.Context, id int64, body json.RawMessage) error
	Answer(ctx context.Context, id int64, ask string, body json.RawMessage) error
	Kill(ctx context.Context, id int64) error
}

// AgentProjectMembers looks up a user's project role.
type AgentProjectMembers interface {
	GetByProjectAndUser(ctx context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error)
}

// AgentWorkItems resolves a work item by project and number.
type AgentWorkItems interface {
	GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, itemNumber int) (*model.WorkItem, error)
}

// AgentRepoLinks lists a work item's linked repositories.
type AgentRepoLinks interface {
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error)
}

// AgentNamespaceResolver resolves a project's namespace slug.
type AgentNamespaceResolver interface {
	ResolveNamespacesByIDs(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error)
}

// AgentUsers looks up the bot user.
type AgentUsers interface {
	GetByEmail(ctx context.Context, email string) (*model.User, error)
}

// AgentKeyMinter mints the agent's per-session key (*AuthService).
type AgentKeyMinter interface {
	CreateAPIKey(ctx context.Context, userID uuid.UUID, name string, permissions []string, expiresAt *time.Time) (*model.APIKey, string, error)
}

// AgentKeyRevoker deletes a key by ID (*repository.APIKeyRepository).
type AgentKeyRevoker interface {
	DeleteByID(ctx context.Context, id uuid.UUID) error
}

// AgentSessionDeps groups AgentSessionService's dependencies. Leave Loom
// unset when the integration is off: a nil *loom.Client stored in the
// interface would not compare equal to nil. The worker sets only Sessions,
// Loom, KeyRevoker and Now.
type AgentSessionDeps struct {
	Sessions          AgentSessionRepository
	Loom              LoomClient
	Projects          SourceRepoProjectLookup
	Members           AgentProjectMembers
	Items             AgentWorkItems
	RepoLinks         AgentRepoLinks
	ProjectNamespaces AgentNamespaceResolver
	Namespaces        SourceRepoNamespaceLookup
	NSMembers         SourceRepoNamespaceMembers
	Users             AgentUsers
	KeyMinter         AgentKeyMinter
	KeyRevoker        AgentKeyRevoker
	AgentUserEmail    string
	AgentWeaverURL    string
	AgentMCPCommand   string
	BaseURL           string           // Weaver's web URL, for the item link in the prompt
	Now               func() time.Time // defaults to time.Now
}

// AgentSessionService starts loom agent sessions for work items, relays
// their state and conversation, and ends them, revoking the agent's key.
type AgentSessionService struct {
	sessions          AgentSessionRepository
	loom              LoomClient
	projects          SourceRepoProjectLookup
	members           AgentProjectMembers
	items             AgentWorkItems
	repoLinks         AgentRepoLinks
	projectNamespaces AgentNamespaceResolver
	namespaces        SourceRepoNamespaceLookup
	nsMembers         SourceRepoNamespaceMembers
	users             AgentUsers
	keyMinter         AgentKeyMinter
	keyRevoker        AgentKeyRevoker
	agentUserEmail    string
	agentWeaverURL    string
	agentMCPCommand   string
	baseURL           string
	now               func() time.Time
}

// NewAgentSessionService creates an AgentSessionService.
func NewAgentSessionService(d AgentSessionDeps) *AgentSessionService {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	return &AgentSessionService{
		sessions: d.Sessions, loom: d.Loom, projects: d.Projects, members: d.Members, items: d.Items,
		repoLinks: d.RepoLinks, projectNamespaces: d.ProjectNamespaces, namespaces: d.Namespaces,
		nsMembers: d.NSMembers, users: d.Users, keyMinter: d.KeyMinter, keyRevoker: d.KeyRevoker,
		agentUserEmail: d.AgentUserEmail, agentWeaverURL: d.AgentWeaverURL, agentMCPCommand: d.AgentMCPCommand,
		baseURL: d.BaseURL, now: now,
	}
}

// Enabled reports whether the loom integration is configured.
func (s *AgentSessionService) Enabled() bool {
	return s.loom != nil
}

// --- errors ---

func errLoomNotConfigured() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_not_configured", "the loom integration is not configured", nil)
}

func errLoomUnreachable() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_unreachable", "loom is unreachable", nil)
}

func errLoomUnauthorized() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_unauthorized", "loom refused Weaver's integration token", nil)
}

func errLoomRejected(status int, msg string) error {
	sentinel := model.ErrValidation
	if status == 409 {
		sentinel = model.ErrConflict
	}
	return model.NewKeyedError(sentinel, "loom_rejected", "loom rejected the request: "+msg, map[string]string{"message": msg})
}

func errAgentSessionNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_session_not_found", "this work item has no agent session", nil)
}

func errAgentSessionGone() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_session_gone", "loom no longer has this agent session", nil)
}

func errAgentSessionActive() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_active", "this work item already has an active agent session", nil)
}

func errAgentAskClosed(msg string) error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_ask_closed", "the question is no longer open: "+msg, map[string]string{"message": msg})
}

func errAgentRepoNotLinked() error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_repo_not_linked", "pick a repository linked to this work item", nil)
}

func errAgentRepoNoWorkspace() error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_repo_no_workspace", "the repository has no loom workspace", nil)
}

func errAgentInstructionsTooLong() error {
	return model.NewKeyedError(model.ErrValidation, "agent_instructions_too_long", "the extra instructions are too long",
		map[string]string{"max": fmt.Sprint(agentMaxInstructions)})
}

func errAgentUserMissing() error {
	return model.NewKeyedError(model.ErrConflict, "agent_user_missing", "the agent user does not exist or is inactive", nil)
}

func errAgentUserNotMember() error {
	return model.NewKeyedError(model.ErrConflict, "agent_user_not_member", "the agent user is not a member of this project", nil)
}

// loomError maps a loom client error (other than loom.ErrNotFound, which
// callers handle) to a keyed service error.
func loomError(err error) error {
	var rej *loom.RejectedError
	switch {
	case errors.Is(err, loom.ErrUnauthorized):
		return errLoomUnauthorized()
	case errors.Is(err, loom.ErrUnreachable):
		return errLoomUnreachable()
	case errors.As(err, &rej):
		return errLoomRejected(rej.Status, rej.Message)
	default:
		return fmt.Errorf("calling loom: %w", err)
	}
}

// syncErrorKey is the sync_error key for a failed read of loom.
func syncErrorKey(err error) string {
	if errors.Is(err, loom.ErrUnauthorized) {
		return "loom_unauthorized"
	}
	return "loom_unreachable"
}

// --- access ---

// itemFor resolves the project and work item and checks the caller holds
// one of roles in the project. System admins pass; system keys never do.
func (s *AgentSessionService) itemFor(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, roles []string) (*model.Project, *model.WorkItem, error) {
	if info == nil || info.IsSystemKey() {
		return nil, nil, model.ErrForbidden
	}
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving project: %w", err)
	}
	if info.GlobalRole != model.RoleAdmin {
		member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return nil, nil, model.ErrNotFound
			}
			return nil, nil, fmt.Errorf("checking project membership: %w", err)
		}
		if !hasRole(member.Role, roles) {
			return nil, nil, model.ErrForbidden
		}
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving work item: %w", err)
	}
	return project, item, nil
}

// --- start ---

// StartAgentInput is a start request: the repository (optional when the item
// has exactly one linked repository with a loom workspace) and the Start
// dialog's extra instructions.
type StartAgentInput struct {
	SourceRepositoryID *uuid.UUID
	Instructions       string
}

// Start starts a loom session for the work item. It records the row first,
// so the active-session index refuses a concurrent start, then mints the
// agent's key and stores its ID, then asks loom to create the session. Any
// failure undoes what came before it. Requires project owner/admin/member.
func (s *AgentSessionService) Start(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	project, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	instructions := strings.TrimSpace(in.Instructions)
	if len(instructions) > agentMaxInstructions {
		return nil, errAgentInstructionsTooLong()
	}
	repo, err := s.pickRepo(ctx, project, item, in.SourceRepositoryID)
	if err != nil {
		return nil, err
	}
	bot, err := s.agentUser(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	slug, err := s.namespaceSlug(ctx, project.ID)
	if err != nil {
		return nil, err
	}

	displayID := fmt.Sprintf("%s-%d", project.Key, item.ItemNumber)
	repoName := repo.Name
	if repo.FullName != nil && *repo.FullName != "" {
		repoName = *repo.FullName
	}
	data := agentPromptData{
		DisplayID:    displayID,
		Title:        item.Title,
		Type:         item.Type,
		ItemURL:      weburl.WorkItem(s.baseURL, slug, project.Key, item.ItemNumber),
		RepoName:     repoName,
		Instructions: instructions,
	}
	if repo.DefaultBranch != nil {
		data.DefaultBranch = *repo.DefaultBranch
	}
	if item.Description != nil {
		data.Description = strings.TrimSpace(*item.Description)
	}
	prompt, err := renderAgentPrompt(data)
	if err != nil {
		return nil, err
	}

	row := &model.LoomSession{
		ID:                 uuid.New(),
		WorkItemID:         item.ID,
		SourceRepositoryID: &repo.ID,
		LoomWorkspace:      *repo.LoomWorkspace,
		Title:              agentSessionTitle(displayID, item.Title),
		StartedBy:          &info.UserID,
		Status:             model.LoomSessionStarting,
	}
	if err := s.sessions.Create(ctx, row); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return nil, errAgentSessionActive()
		}
		return nil, fmt.Errorf("recording agent session: %w", err)
	}

	expires := s.now().UTC().Add(agentKeyLifetime)
	key, secret, err := s.keyMinter.CreateAPIKey(ctx, bot.ID, "loom "+displayID,
		[]string{model.PermissionRead, model.PermissionWrite}, &expires)
	if err != nil {
		s.discard(ctx, row, nil)
		return nil, fmt.Errorf("minting the agent key: %w", err)
	}
	if err := s.sessions.SetAPIKey(ctx, row.ID, key.ID); err != nil {
		s.discard(ctx, row, &key.ID)
		return nil, fmt.Errorf("recording the agent key: %w", err)
	}
	row.APIKeyID = &key.ID

	loomID, err := s.loom.Create(ctx, loom.CreateRequest{
		Workspace: row.LoomWorkspace,
		Title:     row.Title,
		Prompt:    prompt,
		MCPServers: map[string]loom.MCPServer{"weaver": {
			Command: s.agentMCPCommand,
			Env: map[string]string{
				"WEAVER_URL":       s.agentWeaverURL,
				"WEAVER_API_KEY":   secret,
				"WEAVER_NAMESPACE": slug,
			},
		}},
	})
	if err != nil {
		s.discard(ctx, row, &key.ID)
		return nil, loomError(err)
	}
	if err := s.sessions.SetLoomSessionID(ctx, row.ID, loomID); err != nil {
		if kerr := s.loom.Kill(ctx, loomID); kerr != nil {
			log.Ctx(ctx).Error().Err(kerr).Int64("loom_session_id", loomID).Msg("killing an orphaned loom session")
		}
		s.discard(ctx, row, &key.ID)
		return nil, fmt.Errorf("recording the loom session id: %w", err)
	}
	row.LoomSessionID = &loomID
	return row, nil
}

// pickRepo returns the repository to run in: the given linked repository, or
// the item's only linked repository with a loom workspace.
func (s *AgentSessionService) pickRepo(ctx context.Context, project *model.Project, item *model.WorkItem, id *uuid.UUID) (*model.SourceRepo, error) {
	links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	hasWorkspace := func(r *model.SourceRepo) bool { return r.LoomWorkspace != nil && *r.LoomWorkspace != "" }
	if id != nil {
		for i := range links {
			if links[i].ID == *id {
				repo := links[i].SourceRepo
				if !hasWorkspace(&repo) {
					return nil, errAgentRepoNoWorkspace()
				}
				return &repo, nil
			}
		}
		return nil, errAgentRepoNotLinked()
	}
	var found []model.SourceRepo
	for i := range links {
		if hasWorkspace(&links[i].SourceRepo) {
			found = append(found, links[i].SourceRepo)
		}
	}
	switch {
	case len(found) == 1:
		return &found[0], nil
	case len(found) == 0 && len(links) == 1:
		return nil, errAgentRepoNoWorkspace()
	default:
		return nil, errAgentRepoNotLinked()
	}
}

// agentUser returns the bot user, which must exist, be active and be an
// owner, admin or member of the project.
func (s *AgentSessionService) agentUser(ctx context.Context, projectID uuid.UUID) (*model.User, error) {
	u, err := s.users.GetByEmail(ctx, s.agentUserEmail)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentUserMissing()
		}
		return nil, fmt.Errorf("looking up the agent user: %w", err)
	}
	if !u.IsActive {
		return nil, errAgentUserMissing()
	}
	m, err := s.members.GetByProjectAndUser(ctx, projectID, u.ID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentUserNotMember()
		}
		return nil, fmt.Errorf("checking the agent user's membership: %w", err)
	}
	if !hasRole(m.Role, agentWriteRoles) {
		return nil, errAgentUserNotMember()
	}
	return u, nil
}

func (s *AgentSessionService) namespaceSlug(ctx context.Context, projectID uuid.UUID) (string, error) {
	infos, err := s.projectNamespaces.ResolveNamespacesByIDs(ctx, []uuid.UUID{projectID})
	if err != nil {
		return "", fmt.Errorf("resolving the project's namespace: %w", err)
	}
	if e, ok := infos[projectID]; ok && e.NamespaceSlug != "" {
		return e.NamespaceSlug, nil
	}
	return model.DefaultNamespaceSlug, nil
}

// discard undoes a start: it revokes keyID, when set, and deletes the row.
func (s *AgentSessionService) discard(ctx context.Context, row *model.LoomSession, keyID *uuid.UUID) {
	if keyID != nil {
		s.revoke(ctx, *keyID)
	}
	if err := s.sessions.Delete(ctx, row.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("deleting an abandoned agent session")
	}
}

func (s *AgentSessionService) revoke(ctx context.Context, keyID uuid.UUID) {
	if err := s.keyRevoker.DeleteByID(ctx, keyID); err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("api_key_id", keyID.String()).Msg("revoking an agent key")
	}
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "agent session tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestAgentStart -v -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go
git commit -m "Start loom agent sessions from work items" -- api/internal/service/agent_session.go api/internal/service/agent_session_test.go
```

---

### Task 9: `AgentSessionService` — relay, end, workspaces, admin status

**Files:**
- Modify: `api/internal/service/agent_session.go` (append)
- Test: `api/internal/service/agent_session_test.go` (append)

- [ ] **Step 1: Write the failing tests**

Append to `api/internal/service/agent_session_test.go`:

```go
// --- relay ---

func TestAgentGet(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	viewer := e.user(model.ProjectRoleViewer)

	if _, err := e.svc.Get(ctx, viewer, "PROJ", 23); asKey(err) != "agent_session_not_found" {
		t.Fatalf("no session: %v", err)
	}
	if _, err := e.svc.Get(ctx, e.user(model.ProjectRoleCustomer), "PROJ", 23); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("customer: %v", err)
	}

	row := e.start(t)
	e.loom.raw[7001] = `{"id":7001,"status":"Prompting"}`
	e.loom.states[7001] = loom.SessionState{Status: "Prompting", Group: "needs_you", WaitReason: "question"}
	view, err := e.svc.Get(ctx, viewer, "PROJ", 23)
	if err != nil {
		t.Fatal(err)
	}
	if string(view.Loom) != `{"id":7001,"status":"Prompting"}` || view.LoomError != "" {
		t.Fatalf("view %+v", view)
	}
	stored := e.sessions.rows[row.ID]
	if stored.Status != "Prompting" || *stored.SessionGroup != "needs_you" || *stored.WaitReason != "question" || stored.SyncedAt == nil {
		t.Fatalf("Get must store loom's state: %+v", stored)
	}
	if view.Session.Status != "Prompting" {
		t.Fatalf("the returned row must carry the new state: %+v", view.Session)
	}

	e.loom.sessionErr[7001] = loom.ErrUnreachable
	view, err = e.svc.Get(ctx, viewer, "PROJ", 23)
	if err != nil || view.Loom != nil || view.LoomError != "loom_unreachable" || view.Session.Status != "Prompting" {
		t.Fatalf("unreachable: %+v, %v", view, err)
	}

	e.loom.sessionErr[7001] = loom.ErrNotFound
	view, err = e.svc.Get(ctx, viewer, "PROJ", 23)
	if err != nil || view.Session.EndedAt == nil || view.Loom != nil {
		t.Fatalf("gone: %+v, %v", view, err)
	}
	if e.sessions.rows[row.ID].EndedAt == nil || len(e.keys.revoked) != 1 || e.keys.revoked[0] != *row.APIKeyID {
		t.Fatalf("a gone session must be ended and its key revoked: %+v %v", e.sessions.rows[row.ID], e.keys.revoked)
	}

	calls := e.loom.sessionCalls
	if _, err := e.svc.Get(ctx, viewer, "PROJ", 23); err != nil || e.loom.sessionCalls != calls {
		t.Fatalf("an ended session must not be read from loom: %v, calls %d→%d", err, calls, e.loom.sessionCalls)
	}
}

func TestAgentGet_NotConfigured(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	svc := NewAgentSessionService(e.deps(nil))
	view, err := svc.Get(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23)
	if err != nil || view.LoomError != "loom_not_configured" {
		t.Fatalf("got %+v, %v", view, err)
	}
}

func TestAgentTurns(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.start(t)
	q := url.Values{"before": {"9"}, "after": {"2"}, "conversation": {"c"}, "agent": {"sub"}, "x": {"y"}}
	raw, err := e.svc.Turns(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, q)
	if err != nil || string(raw) != `{"turns":[]}` {
		t.Fatalf("got %s, %v", raw, err)
	}
	if e.loom.turnsQuery.Encode() != "after=2&before=9&conversation=c" {
		t.Fatalf("passed query %q", e.loom.turnsQuery.Encode())
	}
}

func TestAgentSendAndAnswer(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row := e.start(t)
	member := e.user(model.ProjectRoleMember)

	if err := e.svc.Send(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, json.RawMessage(`{"text":"hi"}`)); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("viewer send: %v", err)
	}
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"hi"}`)); err != nil || e.loom.sent[0] != `{"text":"hi"}` {
		t.Fatalf("send: %v %v", err, e.loom.sent)
	}
	if err := e.svc.Answer(ctx, member, "PROJ", 23, "ask-1", json.RawMessage(`{"allow":true}`)); err != nil || e.loom.answered[0] != "ask-1" {
		t.Fatalf("answer: %v %v", err, e.loom.answered)
	}

	e.loom.answerErr = &loom.RejectedError{Status: 409, Message: "already answered"}
	err := e.svc.Answer(ctx, member, "PROJ", 23, "ask-1", json.RawMessage(`{"allow":true}`))
	_, params := model.ErrorKey(err)
	if asKey(err) != "agent_session_ask_closed" || params["message"] != "already answered" {
		t.Fatalf("answer 409: %v %v", err, params)
	}

	e.loom.sendErr = &loom.RejectedError{Status: 400, Message: "too long"}
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"x"}`)); asKey(err) != "loom_rejected" || !errors.Is(err, model.ErrValidation) {
		t.Fatalf("send 400: %v", err)
	}

	e.loom.sendErr = loom.ErrNotFound
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"x"}`)); asKey(err) != "agent_session_gone" {
		t.Fatalf("send to a gone session: %v", err)
	}
	if e.sessions.rows[row.ID].EndedAt == nil || len(e.keys.revoked) != 1 {
		t.Fatal("a gone session must be ended and its key revoked")
	}
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"x"}`)); asKey(err) != "agent_session_gone" {
		t.Fatalf("send to an ended session: %v", err)
	}
}

func TestAgentRelay_NoSession(t *testing.T) {
	e := newASEnv(t)
	err := e.svc.Send(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, json.RawMessage(`{}`))
	if asKey(err) != "agent_session_not_found" {
		t.Fatalf("got %v", err)
	}
}

func TestAgentEndForItem(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	if err := e.svc.EndForItem(ctx, e.item.ID); err != nil {
		t.Fatalf("no session: %v", err)
	}
	row := e.start(t)
	if err := e.svc.EndForItem(ctx, e.item.ID); err != nil {
		t.Fatal(err)
	}
	if e.sessions.rows[row.ID].EndedAt == nil || len(e.keys.revoked) != 1 || len(e.loom.killed) != 0 {
		t.Fatalf("ended %v revoked %v killed %v", e.sessions.rows[row.ID].EndedAt, e.keys.revoked, e.loom.killed)
	}
	if err := e.svc.EndForItem(ctx, e.item.ID); err != nil || len(e.keys.revoked) != 1 {
		t.Fatalf("ending twice: %v, revoked %v", err, e.keys.revoked)
	}
}

func TestAgentLoomWorkspaces(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.loom.workspaces = []loom.Workspace{{Name: "weaver", Label: "Weaver"}}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, admin.UserID}] = model.NamespaceRoleAdmin
	member := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, member.UserID}] = model.NamespaceRoleMember

	ws, err := e.svc.LoomWorkspaces(ctx, admin, "acme")
	if err != nil || len(ws) != 1 || ws[0].Name != "weaver" {
		t.Fatalf("admin: %+v, %v", ws, err)
	}
	if _, err := e.svc.LoomWorkspaces(ctx, member, "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	e.loom.workspacesErr = loom.ErrUnreachable
	if _, err := e.svc.LoomWorkspaces(ctx, admin, "acme"); asKey(err) != "loom_unreachable" {
		t.Fatalf("unreachable: %v", err)
	}
	if _, err := NewAgentSessionService(e.deps(nil)).LoomWorkspaces(ctx, admin, "acme"); asKey(err) != "loom_not_configured" {
		t.Fatalf("not configured: %v", err)
	}
}

func TestAgentAdminStatus(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	sysAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}

	if _, err := e.svc.AdminStatus(ctx, e.user(model.ProjectRoleOwner)); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin: %v", err)
	}
	st, err := e.svc.AdminStatus(ctx, sysAdmin)
	if err != nil || !st.Configured || !st.Reachable || !st.AgentUser.Found || !st.AgentUser.Active || st.AgentUser.Email != e.bot.Email || st.Error != "" {
		t.Fatalf("healthy: %+v, %v", st, err)
	}
	e.loom.workspacesErr = loom.ErrUnauthorized
	delete(e.users.byEmail, e.bot.Email)
	st, err = e.svc.AdminStatus(ctx, sysAdmin)
	if err != nil || st.Reachable || st.Error != "loom_unauthorized" || st.AgentUser.Found {
		t.Fatalf("unhealthy: %+v, %v", st, err)
	}
	st, err = NewAgentSessionService(e.deps(nil)).AdminStatus(ctx, sysAdmin)
	if err != nil || st.Configured || st.Reachable {
		t.Fatalf("not configured: %+v, %v", st, err)
	}
}
```

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "agent session tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAgent" -v'`
Expected: FAIL to compile — `e.svc.Get undefined`, `Turns`, `Send`, `Answer`, `EndForItem`, `LoomWorkspaces`, `AdminStatus` undefined.

- [ ] **Step 3: Implement**

Append to `api/internal/service/agent_session.go`:

```go
// --- relay ---

// AgentSessionView is a work item's agent session: Weaver's row and, for an
// active session, loom's Session object unchanged. LoomError is an error key
// when loom could not be read; the row then holds the last known state.
type AgentSessionView struct {
	Session   *model.LoomSession
	Loom      json.RawMessage
	LoomError string
}

// Get returns the item's active session, else its latest ended one, reading
// an active session's state from loom and storing it. A session loom no
// longer has is ended. Requires project owner/admin/member/viewer.
func (s *AgentSessionService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	row, err := s.latest(ctx, item.ID)
	if err != nil {
		return nil, err
	}
	view := &AgentSessionView{Session: row}
	if row.EndedAt != nil || row.LoomSessionID == nil {
		return view, nil
	}
	if !s.Enabled() {
		view.LoomError = "loom_not_configured"
		return view, nil
	}
	raw, st, err := s.loom.Session(ctx, *row.LoomSessionID)
	switch {
	case err == nil:
		s.applyState(ctx, row, st)
		view.Loom = raw
	case errors.Is(err, loom.ErrNotFound):
		if err := s.end(ctx, row); err != nil {
			return nil, err
		}
	default:
		view.LoomError = syncErrorKey(err)
		log.Ctx(ctx).Warn().Err(err).Int64("loom_session_id", *row.LoomSessionID).Msg("reading a loom session")
	}
	return view, nil
}

// Turns relays a page of the active session's turns, passing only the
// before, after and conversation parameters. Requires owner/admin/member/viewer.
func (s *AgentSessionService) Turns(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, query url.Values) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	pass := url.Values{}
	for _, k := range []string{"before", "after", "conversation"} {
		if v := query.Get(k); v != "" {
			pass.Set(k, v)
		}
	}
	raw, err := s.loom.Turns(ctx, *row.LoomSessionID, pass)
	if err != nil {
		return nil, s.relayError(ctx, row, err)
	}
	return raw, nil
}

// Send relays body ({text}) to the active session. Requires owner/admin/member.
func (s *AgentSessionService) Send(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, body json.RawMessage) error {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return err
	}
	if err := s.loom.Send(ctx, *row.LoomSessionID, body); err != nil {
		return s.relayError(ctx, row, err)
	}
	return nil
}

// Answer relays an answer to one of the active session's asks. Loom refusing
// it (409) is agent_session_ask_closed. Requires owner/admin/member.
func (s *AgentSessionService) Answer(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, ask string, body json.RawMessage) error {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return err
	}
	if err := s.loom.Answer(ctx, *row.LoomSessionID, ask, body); err != nil {
		var rej *loom.RejectedError
		if errors.As(err, &rej) && rej.Status == 409 {
			return errAgentAskClosed(rej.Message)
		}
		return s.relayError(ctx, row, err)
	}
	return nil
}

// EndForItem ends the work item's active session, if any, revoking its key.
// The loom session keeps running without Weaver access.
func (s *AgentSessionService) EndForItem(ctx context.Context, workItemID uuid.UUID) error {
	row, err := s.sessions.LatestForItem(ctx, workItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("loading the item's agent session: %w", err)
	}
	return s.end(ctx, row)
}

func (s *AgentSessionService) latest(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error) {
	row, err := s.sessions.LatestForItem(ctx, workItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentSessionNotFound()
		}
		return nil, fmt.Errorf("loading the item's agent session: %w", err)
	}
	return row, nil
}

// active resolves the item's session for a relay: it must be active and
// created in loom.
func (s *AgentSessionService) active(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, roles []string) (*model.LoomSession, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, roles)
	if err != nil {
		return nil, err
	}
	row, err := s.latest(ctx, item.ID)
	if err != nil {
		return nil, err
	}
	if row.EndedAt != nil {
		return nil, errAgentSessionGone()
	}
	if row.LoomSessionID == nil {
		return nil, errAgentSessionNotFound()
	}
	return row, nil
}

// relayError ends a session loom no longer has, else maps loom's error.
func (s *AgentSessionService) relayError(ctx context.Context, row *model.LoomSession, err error) error {
	if errors.Is(err, loom.ErrNotFound) {
		if eerr := s.end(ctx, row); eerr != nil {
			return eerr
		}
		return errAgentSessionGone()
	}
	return loomError(err)
}

// applyState stores loom's state on the row and mirrors it on row.
func (s *AgentSessionService) applyState(ctx context.Context, row *model.LoomSession, st loom.SessionState) {
	at := s.now().UTC()
	state := model.LoomSessionState{Status: st.Status, Group: st.Group, Verdict: st.Verdict, WaitReason: st.WaitReason}
	if err := s.sessions.UpdateState(ctx, row.ID, state, at); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("storing loom session state")
		return
	}
	row.Status = st.Status
	row.SessionGroup = nilIfBlank(st.Group)
	row.Verdict = nilIfBlank(st.Verdict)
	row.WaitReason = nilIfBlank(st.WaitReason)
	row.SyncedAt = &at
	row.SyncError = nil
}

func nilIfBlank(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// end marks the row ended and revokes its key; ending an ended row is a no-op.
func (s *AgentSessionService) end(ctx context.Context, row *model.LoomSession) error {
	if row.EndedAt != nil {
		return nil
	}
	if row.APIKeyID != nil {
		s.revoke(ctx, *row.APIKeyID)
	}
	at := s.now().UTC()
	if err := s.sessions.End(ctx, row.ID, at); err != nil {
		return fmt.Errorf("ending agent session: %w", err)
	}
	row.EndedAt = &at
	row.APIKeyID = nil
	return nil
}

// --- workspaces and admin ---

// LoomWorkspaces lists loom's workspaces for the repository settings
// dropdown. Requires namespace owner/admin.
func (s *AgentSessionService) LoomWorkspaces(ctx context.Context, info *model.AuthInfo, slug string) ([]loom.Workspace, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	if _, err := resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin); err != nil {
		return nil, err
	}
	ws, err := s.loom.Workspaces(ctx)
	if err != nil {
		return nil, loomError(err)
	}
	return ws, nil
}

// LoomStatus is the admin card's view of the integration.
type LoomStatus struct {
	Configured bool
	Reachable  bool
	AgentUser  AgentUserStatus
	Error      string // an error key when loom could not be reached
}

// AgentUserStatus says whether the configured bot user exists and is active.
type AgentUserStatus struct {
	Email  string
	Found  bool
	Active bool
}

// AdminStatus reports whether the integration is configured, loom answers,
// and the bot user exists. Requires a system admin.
func (s *AgentSessionService) AdminStatus(ctx context.Context, info *model.AuthInfo) (*LoomStatus, error) {
	if err := requireSystemAdmin(info); err != nil {
		return nil, err
	}
	st := &LoomStatus{Configured: s.Enabled(), AgentUser: AgentUserStatus{Email: s.agentUserEmail}}
	if !st.Configured {
		return st, nil
	}
	if _, err := s.loom.Workspaces(ctx); err != nil {
		st.Error = syncErrorKey(err)
	} else {
		st.Reachable = true
	}
	u, err := s.users.GetByEmail(ctx, s.agentUserEmail)
	switch {
	case err == nil:
		st.AgentUser.Found, st.AgentUser.Active = true, u.IsActive
	case !errors.Is(err, model.ErrNotFound):
		return nil, fmt.Errorf("looking up the agent user: %w", err)
	}
	return st, nil
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "agent session tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAgent" -v -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go
git commit -m "Relay agent session state, turns, replies and answers" -- api/internal/service/agent_session.go api/internal/service/agent_session_test.go
```

---

### Task 10: Sync task

**Files:**
- Modify: `api/internal/service/agent_session.go` (append)
- Test: `api/internal/service/agent_session_test.go` (append)
- Modify: `api/cmd/worker/main.go` (after the `repository.refresh` `scheduler.Add`, around line 318)

- [ ] **Step 1: Write the failing tests**

Append to `api/internal/service/agent_session_test.go`:

```go
// --- sync ---

func (e *asEnv) seedRow(loomID *int64, created time.Time) *model.LoomSession {
	keyID := uuid.New()
	itemID := uuid.New()
	r := &model.LoomSession{ID: uuid.New(), WorkItemID: itemID, LoomWorkspace: "weaver", LoomSessionID: loomID,
		APIKeyID: &keyID, Status: model.LoomSessionStarting, CreatedAt: created}
	e.sessions.rows[r.ID] = r
	return r
}

func i64(v int64) *int64 { return &v }

func TestAgentSync(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	live := e.seedRow(i64(1), e.now.Add(-time.Hour))
	gone := e.seedRow(i64(2), e.now.Add(-time.Hour))
	stale := e.seedRow(nil, e.now.Add(-6*time.Minute))
	fresh := e.seedRow(nil, e.now.Add(-time.Minute))
	e.loom.states[1] = loom.SessionState{Status: "Running", Group: "working"}
	e.loom.sessionErr[2] = loom.ErrNotFound

	if err := e.svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if live.Status != "Running" || *live.SessionGroup != "working" || live.EndedAt != nil {
		t.Errorf("live: %+v", live)
	}
	if gone.EndedAt == nil || stale.EndedAt == nil || fresh.EndedAt != nil {
		t.Errorf("ended: gone %v stale %v fresh %v", gone.EndedAt, stale.EndedAt, fresh.EndedAt)
	}
	if len(e.keys.revoked) != 2 {
		t.Errorf("revoked %d keys, want 2 (gone and stale)", len(e.keys.revoked))
	}
}

func TestAgentSync_Unreachable(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	a := e.seedRow(i64(1), e.now.Add(-2*time.Hour))
	b := e.seedRow(i64(2), e.now.Add(-time.Hour))
	e.loom.sessionErr[1] = loom.ErrUnreachable
	e.loom.sessionErr[2] = loom.ErrUnreachable

	if err := e.svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if e.loom.sessionCalls != 1 {
		t.Errorf("an unreachable loom must stop the run after one call, made %d", e.loom.sessionCalls)
	}
	for _, r := range []*model.LoomSession{a, b} {
		if r.SyncError == nil || *r.SyncError != "loom_unreachable" || r.EndedAt != nil {
			t.Errorf("row %+v", r)
		}
	}
}

func TestAgentSync_Disabled(t *testing.T) {
	e := newASEnv(t)
	e.seedRow(i64(1), e.now.Add(-time.Hour))
	if err := NewAgentSessionService(e.deps(nil)).Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.loom.sessionCalls != 0 {
		t.Fatal("a disabled integration must not call loom")
	}
}
```

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "agent sync tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestAgentSync -v'`
Expected: FAIL to compile — `e.svc.Sync undefined`.

- [ ] **Step 3: Implement**

Append to `api/internal/service/agent_session.go`:

```go
// --- sync ---

// Sync refreshes every active session from loom (the worker's loom.sync
// task). A session loom no longer has is ended; a row still waiting for
// loom's ID after agentStaleStart is given up. When loom is unreachable or
// refuses the token, every remaining row records the error and the run stops.
func (s *AgentSessionService) Sync(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	rows, err := s.sessions.ListActive(ctx)
	if err != nil {
		return fmt.Errorf("listing active agent sessions: %w", err)
	}
	now := s.now().UTC()
	for i := range rows {
		row := &rows[i]
		if row.LoomSessionID == nil {
			if now.Sub(row.CreatedAt) > agentStaleStart {
				if err := s.end(ctx, row); err != nil {
					log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("giving up a stale agent session start")
				}
			}
			continue
		}
		_, st, err := s.loom.Session(ctx, *row.LoomSessionID)
		switch {
		case err == nil:
			s.applyState(ctx, row, st)
		case errors.Is(err, loom.ErrNotFound):
			if err := s.end(ctx, row); err != nil {
				log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("ending a gone agent session")
			}
		default:
			key := syncErrorKey(err)
			log.Ctx(ctx).Warn().Err(err).Msg("loom sync stopped: loom could not be read")
			for j := i; j < len(rows); j++ {
				if rows[j].LoomSessionID == nil {
					continue
				}
				if err := s.sessions.SetSyncError(ctx, rows[j].ID, key, now); err != nil {
					log.Ctx(ctx).Error().Err(err).Str("loom_session_row", rows[j].ID.String()).Msg("recording a sync error")
				}
			}
			return nil
		}
	}
	return nil
}
```

The fake's `SetSyncError` writes to `f.rows[id]`, which `TestAgentSync_Unreachable` reads through `a` and `b` (the same pointers `seedRow` stored), so the assertion sees the update.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "agent sync tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAgent" -v -race'`
Expected: PASS.

- [ ] **Step 5: Wire the worker**

In `api/cmd/worker/main.go`, add the imports `"github.com/aidan-bailey/weaver/internal/loom"` (the others are already imported), and after the `repository.refresh` `scheduler.Add(...)` block add:

```go
	// Loom agent sessions (optional): refresh their state, end gone ones and
	// revoke their keys.
	loomCfg, err := config.LoadLoom(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid loom configuration")
	}
	if loomCfg != nil {
		agentSessions := service.NewAgentSessionService(service.AgentSessionDeps{
			Sessions:   repository.NewLoomSessionRepository(db),
			Loom:       loom.New(loomCfg.URL, loomCfg.Token),
			KeyRevoker: repository.NewAPIKeyRepository(db),
		})
		scheduler.Add(workers.PeriodicTask{
			Name:     "loom.sync",
			Interval: 30 * time.Second,
			Fn:       agentSessions.Sync,
		})
		log.Info().Str("url", loomCfg.URL).Msg("loom integration configured")
	}
```

(If the worker already holds an `apiKeyRepo` variable, use it instead of a new repository.)

- [ ] **Step 6: Build**

Run: `loom job run -d "api build" -- nix develop -c sh -c 'cd api && go build ./... && go vet ./cmd/worker/'`
Expected: exit 0.

- [ ] **Step 7: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/cmd/worker/main.go
git commit -m "Sync loom agent sessions from the worker" -- api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/cmd/worker/main.go
```

---
### Task 11: Deleting a work item ends its agent session

**Files:**
- Modify: `api/internal/service/workitem.go` (struct `WorkItemService`, the setters near line 343, `Delete` lines 1018–1048)
- Test: `api/internal/service/workitem_test.go` (append)

- [ ] **Step 1: Write the failing test**

Append to `api/internal/service/workitem_test.go`:

```go
type fakeAgentSessionEnder struct {
	ended []uuid.UUID
	err   error
}

func (f *fakeAgentSessionEnder) EndForItem(_ context.Context, id uuid.UUID) error {
	f.ended = append(f.ended, id)
	return f.err
}

func TestDelete_EndsAgentSession(t *testing.T) {
	for name, endErr := range map[string]error{"ends": nil, "ending fails": errors.New("boom")} {
		t.Run(name, func(t *testing.T) {
			s := newTestWorkItemSetup()
			owner := userAuthInfo()
			setupProjectWithMember(t, s.projectRepo, s.memberRepo, owner, model.ProjectRoleOwner)
			ender := &fakeAgentSessionEnder{err: endErr}
			s.svc.SetAgentSessions(ender)

			item, err := s.svc.Create(context.Background(), owner, "TEST", validCreateInput())
			if err != nil {
				t.Fatal(err)
			}
			if err := s.svc.Delete(context.Background(), owner, "TEST", item.ItemNumber); err != nil {
				t.Fatalf("delete must succeed even when ending the session fails: %v", err)
			}
			if len(ender.ended) != 1 || ender.ended[0] != item.ID {
				t.Fatalf("ended %v, want [%s]", ender.ended, item.ID)
			}
		})
	}
}
```

(If `errors` is not yet imported in `workitem_test.go`, add it.)

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "work item delete test" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestDelete_EndsAgentSession -v'`
Expected: FAIL to compile — `s.svc.SetAgentSessions undefined`.

- [ ] **Step 3: Implement**

In `api/internal/service/workitem.go`, above `type WorkItemService struct`, add:

```go
// AgentSessionEnder ends a work item's loom agent session
// (*AgentSessionService).
type AgentSessionEnder interface {
	EndForItem(ctx context.Context, workItemID uuid.UUID) error
}
```

Add a field to `WorkItemService`:

```go
	agentSessions AgentSessionEnder
```

Next to `SetPublisher` (line 343), add:

```go
// SetAgentSessions makes Delete end a deleted item's agent session.
func (s *WorkItemService) SetAgentSessions(e AgentSessionEnder) { s.agentSessions = e }
```

In `Delete`, right after the `if err := s.items.Delete(ctx, item.ID); err != nil { … }` block, add:

```go
	if s.agentSessions != nil {
		if err := s.agentSessions.EndForItem(ctx, item.ID); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("work_item_id", item.ID.String()).Msg("ending a deleted item's agent session")
		}
	}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "work item tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestDelete" -v -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/workitem.go api/internal/service/workitem_test.go
git commit -m "End a deleted work item's agent session" -- api/internal/service/workitem.go api/internal/service/workitem_test.go
```

---

### Task 12: Handlers, routes and server wiring

**Files:**
- Modify: `api/internal/handler/paths.go` (add `PathAgentSession`)
- Modify: `api/internal/handler/response.go` (add `CodeUnavailable`)
- Create: `api/internal/handler/agent_session.go`
- Test: `api/internal/handler/agent_session_test.go`
- Modify: `api/internal/handler/system_setting.go` (`loom_enabled`)
- Modify: `api/cmd/server/main.go` (wiring after the GitHub App block ~line 280; routes: items subrouter ~line 665, namespaces `/{slug}` ~line 497, `/admin` ~line 747)

- [ ] **Step 1: Add the constants**

In `api/internal/handler/paths.go`, in the path constants block, add:

```go
	PathAgentSession     = "agent-session"
```

In `api/internal/handler/response.go`, in the error code block, add:

```go
	CodeUnavailable        = "UNAVAILABLE"
```

- [ ] **Step 2: Write the failing handler tests**

`api/internal/handler/agent_session_test.go`:

```go
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- fakes (the handler tests run the real service over these) ---

type ashSessions struct{ rows map[uuid.UUID]*model.LoomSession }

func (f *ashSessions) Create(_ context.Context, s *model.LoomSession) error {
	for _, r := range f.rows {
		if r.WorkItemID == s.WorkItemID && r.EndedAt == nil {
			return model.ErrConflict
		}
	}
	s.CreatedAt, s.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	cp := *s
	f.rows[s.ID] = &cp
	return nil
}
func (f *ashSessions) SetAPIKey(_ context.Context, id, k uuid.UUID) error { f.rows[id].APIKeyID = &k; return nil }
func (f *ashSessions) SetLoomSessionID(_ context.Context, id uuid.UUID, l int64) error {
	f.rows[id].LoomSessionID = &l
	return nil
}
func (f *ashSessions) UpdateState(_ context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	f.rows[id].Status, f.rows[id].SyncedAt = st.Status, &at
	return nil
}
func (f *ashSessions) SetSyncError(context.Context, uuid.UUID, string, time.Time) error { return nil }
func (f *ashSessions) End(_ context.Context, id uuid.UUID, at time.Time) error {
	f.rows[id].EndedAt = &at
	return nil
}
func (f *ashSessions) Delete(_ context.Context, id uuid.UUID) error { delete(f.rows, id); return nil }
func (f *ashSessions) LatestForItem(_ context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	for _, r := range f.rows {
		if r.WorkItemID == itemID {
			cp := *r
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}
func (f *ashSessions) ListActive(context.Context) ([]model.LoomSession, error) { return nil, nil }

type ashProjects struct{ p *model.Project }

func (f ashProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if key == f.p.Key {
		return f.p, nil
	}
	return nil, model.ErrNotFound
}

type ashMembers struct{ roles map[uuid.UUID]string }

func (f ashMembers) GetByProjectAndUser(_ context.Context, pid, uid uuid.UUID) (*model.ProjectMember, error) {
	if r, ok := f.roles[uid]; ok {
		return &model.ProjectMember{ProjectID: pid, UserID: uid, Role: r}, nil
	}
	return nil, model.ErrNotFound
}

type ashItems struct{ it *model.WorkItem }

func (f ashItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if n == f.it.ItemNumber {
		return f.it, nil
	}
	return nil, model.ErrNotFound
}

type ashLinks struct{ links []model.WorkItemSourceRepo }

func (f ashLinks) ListByWorkItem(context.Context, uuid.UUID, uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	return f.links, nil
}

type ashNS struct{}

func (ashNS) ResolveNamespacesByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) {
	return map[uuid.UUID]model.ProjectNamespaceInfo{ids[0]: {NamespaceSlug: "acme"}}, nil
}

type ashNamespaces struct{ ns *model.Namespace }

func (f ashNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug == f.ns.Slug {
		return f.ns, nil
	}
	return nil, model.ErrNotFound
}

type ashNSMembers struct{ roles map[uuid.UUID]string }

func (f ashNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, uid uuid.UUID) (*model.NamespaceMember, error) {
	if r, ok := f.roles[uid]; ok {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: uid, Role: r}, nil
	}
	return nil, model.ErrNotFound
}

type ashUsers struct{ u *model.User }

func (f ashUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if email == f.u.Email {
		return f.u, nil
	}
	return nil, model.ErrNotFound
}

type ashKeys struct{}

func (ashKeys) CreateAPIKey(_ context.Context, uid uuid.UUID, name string, perms []string, exp *time.Time) (*model.APIKey, string, error) {
	return &model.APIKey{ID: uuid.New(), UserID: &uid, Name: name}, "wvk_secret", nil
}
func (ashKeys) DeleteByID(context.Context, uuid.UUID) error { return nil }

type ashLoom struct {
	sessionRaw string
	sessionErr error
	answerErr  error
	sent       string
	turnsQuery url.Values
}

func (f *ashLoom) Workspaces(context.Context) ([]loom.Workspace, error) {
	return []loom.Workspace{{Name: "weaver", Label: "Weaver"}}, nil
}
func (f *ashLoom) Create(context.Context, loom.CreateRequest) (int64, error) { return 42, nil }
func (f *ashLoom) Session(context.Context, int64) (json.RawMessage, loom.SessionState, error) {
	if f.sessionErr != nil {
		return nil, loom.SessionState{}, f.sessionErr
	}
	return json.RawMessage(f.sessionRaw), loom.SessionState{Status: "Running", Group: "working"}, nil
}
func (f *ashLoom) Turns(_ context.Context, _ int64, q url.Values) (json.RawMessage, error) {
	f.turnsQuery = q
	return json.RawMessage(`{"turns":[{"id":1}],"earlier":null}`), nil
}
func (f *ashLoom) Send(_ context.Context, _ int64, b json.RawMessage) error { f.sent = string(b); return nil }
func (f *ashLoom) Answer(context.Context, int64, string, json.RawMessage) error { return f.answerErr }
func (f *ashLoom) Kill(context.Context, int64) error                          { return nil }

// --- env ---

type ashEnv struct {
	h       *AgentSessionHandler
	loom    *ashLoom
	members ashMembers
	nsRoles ashNSMembers
	repo    model.SourceRepo
}

func newASHEnv(t *testing.T, withLoom bool) *ashEnv {
	t.Helper()
	ns := &model.Namespace{ID: uuid.New(), Slug: "acme"}
	project := &model.Project{ID: uuid.New(), Key: "PROJ", NamespaceID: &ns.ID}
	item := &model.WorkItem{ID: uuid.New(), ProjectID: project.ID, ItemNumber: 23, Type: "bug", Title: "Fix login redirect"}
	ws := "weaver"
	bot := &model.User{ID: uuid.New(), Email: "agent@example.com", IsActive: true}
	e := &ashEnv{
		loom:    &ashLoom{sessionRaw: `{"id":42,"status":"Running","asks":[]}`},
		members: ashMembers{roles: map[uuid.UUID]string{bot.ID: model.ProjectRoleMember}},
		nsRoles: ashNSMembers{roles: map[uuid.UUID]string{}},
		repo:    model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "weaver", LoomWorkspace: &ws},
	}
	deps := service.AgentSessionDeps{
		Sessions: &ashSessions{rows: map[uuid.UUID]*model.LoomSession{}}, Projects: ashProjects{project},
		Members: e.members, Items: ashItems{item}, RepoLinks: ashLinks{[]model.WorkItemSourceRepo{{SourceRepo: e.repo}}},
		ProjectNamespaces: ashNS{}, Namespaces: ashNamespaces{ns}, NSMembers: e.nsRoles, Users: ashUsers{bot},
		KeyMinter: ashKeys{}, KeyRevoker: ashKeys{}, AgentUserEmail: bot.Email,
		AgentWeaverURL: "http://localhost:8080", AgentMCPCommand: "weaver-mcp", BaseURL: "http://weaver.test",
	}
	if withLoom {
		deps.Loom = e.loom
	}
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(deps))
	return e
}

func (e *ashEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		e.members.roles[info.UserID] = role
	}
	return info
}

// serve routes one request through a chi router wired like main.go.
func (e *ashEnv) serve(method, target, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/{namespace}/projects/{projectKey}/items/{itemNumber}/"+PathAgentSession, func(r chi.Router) {
		r.Get("/", e.h.Get)
		r.Post("/", e.h.Start)
		r.Get("/turns", e.h.Turns)
		r.Post("/send", e.h.Send)
		r.Post("/asks/{ask}/answer", e.h.Answer)
	})
	r.Get("/namespaces/{slug}/loom/workspaces", e.h.LoomWorkspaces)
	r.Get("/admin/loom", e.h.AdminStatus)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, target, bytes.NewBufferString(body)))
	return w
}

const ashBase = "/acme/projects/PROJ/items/23/agent-session"

func ashErrorKey(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error: %v (%s)", err, w.Body.String())
	}
	return resp.Error.ErrorKey
}

func TestAgentSessionHandler_StartGetRelay(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("get before start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"instructions":"go"}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer start: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+e.repo.ID.String()+`","instructions":"go"}`, member)
	var started struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &started)
	if w.Code != http.StatusCreated || started.Session["loom_session_id"] != float64(42) ||
		started.Session["status"] != model.LoomSessionStarting || started.Session["loom_workspace"] != "weaver" {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_active" {
		t.Fatalf("second start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session   map[string]any  `json:"session"`
		Loom      json.RawMessage `json:"loom"`
		LoomError string          `json:"loom_error"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || string(view.Loom) != `{"id":42,"status":"Running","asks":[]}` || view.Session["status"] != "Running" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodGet, ashBase+"/turns?before=5&agent=x", "", viewer)
	var turns map[string]any
	srData(t, w, &turns)
	if w.Code != http.StatusOK || turns["turns"] == nil || e.loom.turnsQuery.Encode() != "before=5" {
		t.Fatalf("turns: %d %s query %v", w.Code, w.Body.String(), e.loom.turnsQuery)
	}

	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer send: %d", w.Code)
	}
	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, member)
	if w.Code != http.StatusNoContent || e.loom.sent != `{"text":"hi"}` {
		t.Fatalf("send: %d sent %q", w.Code, e.loom.sent)
	}
	w = e.serve(http.MethodPost, ashBase+"/send", `not json`, member)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid body: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, member)
	if w.Code != http.StatusNoContent {
		t.Fatalf("answer: %d %s", w.Code, w.Body.String())
	}
	e.loom.answerErr = &loom.RejectedError{Status: 409, Message: "closed"}
	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_ask_closed" {
		t.Fatalf("closed ask: %d %s", w.Code, w.Body.String())
	}

	e.loom.sessionErr = loom.ErrUnreachable
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	view.Loom, view.LoomError = nil, ""
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.LoomError != "loom_unreachable" || string(view.Loom) != "null" {
		t.Fatalf("get with loom down: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Errors(t *testing.T) {
	e := newASHEnv(t, false)
	member := e.user(model.ProjectRoleMember)

	if w := e.serve(http.MethodGet, ashBase+"/", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no auth: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleCustomer)); w.Code != http.StatusForbidden {
		t.Errorf("customer: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, "/acme/projects/PROJ/items/abc/agent-session/", "", member); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: %d", w.Code)
	}
	w := e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "loom_not_configured" {
		t.Errorf("not configured: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"nope"}`, member); w.Code != http.StatusBadRequest {
		t.Errorf("bad repository id: %d", w.Code)
	}

	e = newASHEnv(t, true)
	member = e.user(model.ProjectRoleMember)
	w = e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+uuid.NewString()+`"}`, member)
	if w.Code != http.StatusUnprocessableEntity || ashErrorKey(t, w) != "agent_repo_not_linked" {
		t.Errorf("unlinked repository: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_WorkspacesAndAdmin(t *testing.T) {
	e := newASHEnv(t, true)
	nsAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsRoles.roles[nsAdmin.UserID] = model.NamespaceRoleAdmin

	w := e.serve(http.MethodGet, "/namespaces/acme/loom/workspaces", "", nsAdmin)
	var ws []map[string]any
	srData(t, w, &ws)
	if w.Code != http.StatusOK || len(ws) != 1 || ws[0]["name"] != "weaver" || ws[0]["label"] != "Weaver" {
		t.Fatalf("workspaces: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, "/namespaces/acme/loom/workspaces", "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}

	sysAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	w = e.serve(http.MethodGet, "/admin/loom", "", sysAdmin)
	var st map[string]any
	srData(t, w, &st)
	agent, _ := st["agent_user"].(map[string]any)
	if w.Code != http.StatusOK || st["configured"] != true || st["reachable"] != true || agent["found"] != true || agent["email"] != "agent@example.com" {
		t.Fatalf("admin status: %d %s", w.Code, w.Body.String())
	}
}
```

- [ ] **Step 3: Run them to verify they fail**

Run: `loom job run -d "agent session handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestAgentSessionHandler -v'`
Expected: FAIL to compile — `undefined: AgentSessionHandler`, `undefined: NewAgentSessionHandler`.

- [ ] **Step 4: Implement the handler**

`api/internal/handler/agent_session.go`:

```go
package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// agentRelayMaxBody caps a send or answer body relayed to loom.
const agentRelayMaxBody = 256 << 10

// AgentSessionHandler serves a work item's loom agent session, the namespace
// loom workspace list, and the admin loom status.
type AgentSessionHandler struct {
	svc *service.AgentSessionService
}

// NewAgentSessionHandler creates an AgentSessionHandler.
func NewAgentSessionHandler(svc *service.AgentSessionService) *AgentSessionHandler {
	return &AgentSessionHandler{svc: svc}
}

type agentSessionResponse struct {
	ID                 uuid.UUID  `json:"id"`
	WorkItemID         uuid.UUID  `json:"work_item_id"`
	SourceRepositoryID *uuid.UUID `json:"source_repository_id"`
	LoomWorkspace      string     `json:"loom_workspace"`
	LoomSessionID      *int64     `json:"loom_session_id"`
	Title              string     `json:"title"`
	StartedBy          *uuid.UUID `json:"started_by"`
	Status             string     `json:"status"`
	SessionGroup       *string    `json:"session_group"`
	Verdict            *string    `json:"verdict"`
	WaitReason         *string    `json:"wait_reason"`
	SyncedAt           *time.Time `json:"synced_at"`
	SyncError          *string    `json:"sync_error"`
	EndedAt            *time.Time `json:"ended_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func toAgentSessionResponse(s *model.LoomSession) agentSessionResponse {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	return agentSessionResponse{
		ID: s.ID, WorkItemID: s.WorkItemID, SourceRepositoryID: s.SourceRepositoryID, LoomWorkspace: s.LoomWorkspace,
		LoomSessionID: s.LoomSessionID, Title: s.Title, StartedBy: s.StartedBy, Status: s.Status,
		SessionGroup: s.SessionGroup, Verdict: s.Verdict, WaitReason: s.WaitReason, SyncedAt: utc(s.SyncedAt),
		SyncError: s.SyncError, EndedAt: utc(s.EndedAt), CreatedAt: s.CreatedAt.UTC(), UpdatedAt: s.UpdatedAt.UTC(),
	}
}

type agentSessionViewResponse struct {
	Session   agentSessionResponse `json:"session"`
	Loom      json.RawMessage      `json:"loom"`
	LoomError string               `json:"loom_error,omitempty"`
}

type startAgentSessionRequest struct {
	SourceRepositoryID *string `json:"source_repository_id"`
	Instructions       string  `json:"instructions"`
}

// Get handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session
func (h *AgentSessionHandler) Get(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	view, err := h.svc.Get(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to get agent session")
		return
	}
	writeData(w, http.StatusOK, agentSessionViewResponse{
		Session: toAgentSessionResponse(view.Session), Loom: view.Loom, LoomError: view.LoomError,
	})
}

// Start handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session
func (h *AgentSessionHandler) Start(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	var req startAgentSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	in := service.StartAgentInput{Instructions: req.Instructions}
	if req.SourceRepositoryID != nil {
		id, ok := parseOptionalUUID(w, req.SourceRepositoryID, "invalid source_repository_id")
		if !ok {
			return
		}
		in.SourceRepositoryID = &id
	}
	row, err := h.svc.Start(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, in)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to start agent session")
		return
	}
	writeData(w, http.StatusCreated, map[string]any{"session": toAgentSessionResponse(row)})
}

// Turns handles GET …/agent-session/turns
func (h *AgentSessionHandler) Turns(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Turns(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, r.URL.Query())
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session turns")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// Send handles POST …/agent-session/send
func (h *AgentSessionHandler) Send(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	body, ok := agentRelayBody(w, r)
	if !ok {
		return
	}
	if err := h.svc.Send(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, body); err != nil {
		handleAgentSessionError(w, r, err, "failed to send to agent session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Answer handles POST …/agent-session/asks/{ask}/answer
func (h *AgentSessionHandler) Answer(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	body, ok := agentRelayBody(w, r)
	if !ok {
		return
	}
	err := h.svc.Answer(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, chi.URLParam(r, "ask"), body)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to answer agent session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// LoomWorkspaces handles GET /api/v1/namespaces/{slug}/loom/workspaces
func (h *AgentSessionHandler) LoomWorkspaces(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	ws, err := h.svc.LoomWorkspaces(r.Context(), info, chi.URLParam(r, "slug"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list loom workspaces")
		return
	}
	if ws == nil {
		ws = []loom.Workspace{}
	}
	writeData(w, http.StatusOK, ws)
}

type loomStatusResponse struct {
	Configured bool `json:"configured"`
	Reachable  bool `json:"reachable"`
	AgentUser  struct {
		Email  string `json:"email"`
		Found  bool   `json:"found"`
		Active bool   `json:"active"`
	} `json:"agent_user"`
	Error string `json:"error,omitempty"`
}

// AdminStatus handles GET /api/v1/admin/loom
func (h *AgentSessionHandler) AdminStatus(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	st, err := h.svc.AdminStatus(r.Context(), info)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to get loom status")
		return
	}
	var resp loomStatusResponse
	resp.Configured, resp.Reachable, resp.Error = st.Configured, st.Reachable, st.Error
	resp.AgentUser.Email, resp.AgentUser.Found, resp.AgentUser.Active = st.AgentUser.Email, st.AgentUser.Found, st.AgentUser.Active
	writeData(w, http.StatusOK, resp)
}

// agentRequest reads the caller and the item number, writing the error
// response when either is missing.
func agentRequest(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, int, bool) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, 0, false
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return nil, 0, false
	}
	return info, itemNumber, true
}

// agentRelayBody reads a body to relay to loom, which must be one JSON value.
func agentRelayBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentRelayMaxBody))
	if err != nil || !json.Valid(body) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return nil, false
	}
	return json.RawMessage(body), true
}

func handleAgentSessionError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrUnprocessable):
		writeErrorFromService(w, http.StatusUnprocessableEntity, CodeValidationError, err)
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, model.ErrUnavailable):
		log.Ctx(r.Context()).Warn().Err(err).Msg(logMsg)
		writeErrorFromService(w, http.StatusServiceUnavailable, CodeUnavailable, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
```

- [ ] **Step 5: Run the handler tests to verify they pass**

Run: `loom job run -d "agent session handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestAgentSessionHandler -v -race'`
Expected: PASS.

- [ ] **Step 6: `loom_enabled` in public settings**

In `api/internal/handler/system_setting.go`, add a field to `SystemSettingHandler`:

```go
	loomEnabled   bool
```

and a setter below `NewSystemSettingHandler`:

```go
// SetLoomEnabled makes GetPublic report whether the loom integration is configured.
func (h *SystemSettingHandler) SetLoomEnabled(on bool) { h.loomEnabled = on }
```

In `GetPublic`, after the `settings[model.SettingMaxUploadSize] = …` line, add:

```go
	// loom_enabled comes from env config (LOOM_URL) rather than the settings table.
	settings["loom_enabled"] = json.RawMessage(strconv.FormatBool(h.loomEnabled))
```

Add to `api/internal/handler/agent_session_test.go`:

```go
func TestSystemSettingHandler_PublicLoomEnabled(t *testing.T) {
	h := &SystemSettingHandler{}
	h.SetLoomEnabled(true)
	if !h.loomEnabled {
		t.Fatal("SetLoomEnabled(true) must enable it")
	}
}
```

Then find the existing `GetPublic` handler test (`grep -n "GetPublic" api/internal/handler/*_test.go`) and add one assertion to it: after building its handler, call `h.SetLoomEnabled(true)` before the request and check the decoded data's `loom_enabled` is `true`.

- [ ] **Step 7: Wire the server**

In `api/cmd/server/main.go`, add the imports `"github.com/aidan-bailey/weaver/internal/loom"`. After the GitHub App block (after `sourceRepoService.SetAuthSources(githubAppService)`, ~line 280), add:

```go
	// Loom agent sessions (optional): start loom sessions from work items.
	loomCfg, err := config.LoadLoom(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid loom configuration")
	}
	agentDeps := service.AgentSessionDeps{
		Sessions:          repository.NewLoomSessionRepository(db),
		Projects:          projectRepo,
		Members:           projectMemberRepo,
		Items:             workItemRepo,
		RepoLinks:         workItemSourceRepoRepo,
		ProjectNamespaces: projectRepo,
		Namespaces:        namespaceRepo,
		NSMembers:         namespaceMemberRepo,
		Users:             userRepo,
		KeyMinter:         authService,
		KeyRevoker:        apiKeyRepo,
		BaseURL:           cfg.BaseURL,
	}
	if loomCfg != nil {
		// Set Loom only when configured: a nil *loom.Client in the interface
		// would not be nil.
		agentDeps.Loom = loom.New(loomCfg.URL, loomCfg.Token)
		agentDeps.AgentUserEmail = loomCfg.AgentUser
		agentDeps.AgentWeaverURL = loomCfg.AgentWeaverURL
		agentDeps.AgentMCPCommand = loomCfg.AgentMCPCommand
		log.Info().Str("url", loomCfg.URL).Msg("loom integration configured")
	}
	agentSessionService := service.NewAgentSessionService(agentDeps)
	workItemService.SetAgentSessions(agentSessionService)
```

If `workItemService` is created after this point in `main.go`, move only the `workItemService.SetAgentSessions(agentSessionService)` line to just after `workItemService.SetPublisher(publisher)` (~line 301). If `namespaceRepo` or `namespaceMemberRepo` are named differently, use the variables passed as `Namespaces` and `NSMembers` to `service.NewSourceRepoService` (~line 249).

After `systemSettings := handler.NewSystemSettingHandler(...)` (~line 359), add:

```go
	systemSettings.SetLoomEnabled(agentSessionService.Enabled())
	agentSessions := handler.NewAgentSessionHandler(agentSessionService)
```

Routes:
- In the item subrouter (`r.Route("/{itemNumber}", …)` that holds `items.Get`, ~line 665), after the `PathWatchers` route, add:

```go
								r.Route("/"+handler.PathAgentSession, func(r chi.Router) {
									r.Get("/", agentSessions.Get)
									r.Post("/", agentSessions.Start)
									r.Get("/turns", agentSessions.Turns)
									r.Post("/send", agentSessions.Send)
									r.Post("/asks/{ask}/answer", agentSessions.Answer)
								})
```

- In the namespaces `/{slug}` subrouter, after the `/github-installations` route (~line 508), add:

```go
					r.Get("/loom/workspaces", agentSessions.LoomWorkspaces)
```

- In the `/admin` group (after `r.Use(middleware.RequireAdmin)`, ~line 740), add:

```go
				r.Get("/loom", agentSessions.AdminStatus)
```

Do not add the agent-session routes to the `/portal/...` subrouter (line 716): customers see no agent session.

- [ ] **Step 8: Build and run the API tests**

Run: `loom job run -d "api tests" -- nix develop -c sh -c 'cd api && go build ./... && go test ./... -race -cover'`
Expected: PASS; `internal/loom`, `internal/config` and `internal/service` report coverage at or above their previous level, `internal/loom` ≥ 80%.

- [ ] **Step 9: Commit**

```bash
git status --short api/   # expect only the files this task touched
git add api/internal/handler/ api/cmd/server/main.go
git commit -m "Serve loom agent sessions over the API" -- api/internal/handler/ api/cmd/server/main.go
```

---

### Task 13: Compose, env template and the error keys

**Files:**
- Modify: `docker-compose.yml` (the `api` and `worker` services)
- Modify: `.env.template`
- Modify: `web/src/i18n/en.json` and every other locale file in `web/src/i18n/`

The error keys must reach `en.json` and every locale (rule in `api/CLAUDE.md`); plan 2 adds the UI strings, this task adds the `errors.*` keys so the API's keys never surface untranslated.

- [ ] **Step 1: Compose**

In `docker-compose.yml`, add to both the `api` and the `worker` service:

```yaml
    extra_hosts:
      - "host.docker.internal:host-gateway"
```

and pass the `LOOM_*` variables through in each service's `environment:` block, in the same style the file uses for `GITHUB_APP_*` (`grep -n GITHUB_APP docker-compose.yml`), for: `LOOM_URL`, `LOOM_TOKEN`, `LOOM_TOKEN_FILE`, `LOOM_AGENT_USER`, `LOOM_AGENT_WEAVER_URL`, `LOOM_AGENT_MCP_COMMAND` (worker and api), and `LOOM_WEB_URL` (api only).

- [ ] **Step 2: Env template**

Append to `.env.template`:

```bash
# --- Loom agent sessions (optional) ---
# Start loom sessions from work items. Setting LOOM_URL enables the integration;
# it then needs a token, the agent user and the URL the agent reaches Weaver at.
# LOOM_URL=http://host.docker.internal:7421
# LOOM_TOKEN=
# LOOM_TOKEN_FILE=
# LOOM_AGENT_USER=agent@example.com
# LOOM_AGENT_WEAVER_URL=http://localhost:8080
# LOOM_AGENT_MCP_COMMAND=weaver-mcp
# LOOM_WEB_URL=http://loom.localhost:7420
```

- [ ] **Step 3: Error keys**

Add to the `errors` object of `web/src/i18n/en.json`:

```json
    "loom_not_configured": "The loom integration is not configured on this instance.",
    "loom_unreachable": "Loom can't be reached right now.",
    "loom_unauthorized": "Loom refused Weaver's integration token.",
    "loom_rejected": "Loom refused the request: {{message}}",
    "agent_session_not_found": "This item has no agent session.",
    "agent_session_gone": "Loom no longer has this agent session.",
    "agent_session_active": "This item already has an active agent session.",
    "agent_session_ask_closed": "That question is no longer open: {{message}}",
    "agent_repo_not_linked": "Pick a repository linked to this item.",
    "agent_repo_no_workspace": "That repository has no loom workspace.",
    "agent_instructions_too_long": "The extra instructions are too long (at most {{max}} bytes).",
    "agent_user_missing": "The agent user doesn't exist or is inactive.",
    "agent_user_not_member": "The agent user isn't a member of this project."
```

Add the same keys, translated, with the `{{message}}` and `{{max}}` placeholders kept, to every other locale file in `web/src/i18n/` (`ls web/src/i18n/*.json`).

- [ ] **Step 4: Run the i18n suite and the full test target**

Run: `loom job run -d "make test" -- nix develop -c make test`
Expected: PASS, including `i18n completeness` (`web/src/i18n/i18n.test.ts`) and `lint-docs`.

- [ ] **Step 5: Commit**

```bash
git add docker-compose.yml .env.template web/src/i18n/*.json
git commit -m "Pass the loom settings to the API and worker and translate its error keys" -- docker-compose.yml .env.template web/src/i18n/
```

---

## After this plan

Plan 2 (frontend) and plan 3 (E2E loom stub, `docs/ARCHITECTURE.md`, README setup) build on it. Plan 3's README setup must say that a loom integration token reaches only the sessions it created: rotate it by revoking and re-adding the **same name**, or Weaver's active sessions answer 404 and end.
