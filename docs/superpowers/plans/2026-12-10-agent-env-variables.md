# Agent environment variables Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver stores named variables (secret or plain) on namespaces, projects and repositories, lets the person starting an agent pick which ones the session gets (repository defaults pre-ticked), and `weaver-mcp` writes the picked ones into a `.env` block in the session's worktree.

**Architecture:** A new `agent_env_vars` table (values encrypted with the existing `crypto.Encryptor`) and an `agent_env_defaults` table, served by a new `AgentEnvService`/`AgentEnvHandler` pair beside labels' scope routes. `AgentSessionService` stores the resolved names on `loom_sessions.env_names` and passes `WEAVER_ENV_FILE=.env` to the session's MCP server. `weaver-mcp` reads `GET /api/v1/user/agent-env` with its session key at startup and in a new `write_env_file` tool. The web app adds an Agent environment tab (namespace, project, admin page for the default namespace) and an Environment checklist in the Start dialog.

**Tech Stack:** Go (chi, database/sql + lib/pq, zerolog), PostgreSQL migrations (golang-migrate), mcp-go, React + TanStack Query + i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-10-agent-env-variables-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-562]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path; never `git add -A`, `git add .` or `git commit -a`.
- Run Go, npm and `make` through `nix develop -c` (mise is not installed on this machine), and every build or test through loom's queue, in the foreground: `loom job run -d "<what>" --mem 3 -- nix develop -c bash -c '<cmd>'` for one Go package or `make test-mcp`; `--mem 4` with `GOFLAGS=-p=2` for `make test`; `--mem 4` for `make test-web`; `make test-db` with `--mem 3`. Full E2E: `loom job run -d "e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. One spec: the procedure in `docs/claude/e2e-one-spec-docker.md` under the project name `weaver-e2e-adevt562`, `--mem 4`.
- A name matches `^[A-Za-z_][A-Za-z0-9_]*$` and is at most 128 bytes; names are case-sensitive.
- A value is at most 8,192 bytes and holds no control character (`unicode.IsControl`: newline, NUL, tab and the rest); the empty value is allowed.
- At most 100 variables per owner, 300 default names per repository, 300 picked names per start.
- Precedence on a name clash: repository, then project, then namespace.
- No secret value in a log line, error text, event, tool result or prompt. Log variable names and owners only.
- Serialize through named response structs, never `model.AgentEnvVar`; the model carries no JSON tags.
- Every user-facing error is `model.NewKeyedError(sentinel, key, msg, params)` and its `errors.<key>` goes into `web/src/i18n/en.json` and the other eight locale files (`ar de es fr ja ko pt zh`) in the same task. Every UI string likewise.
- RBAC lives in the service. Handlers map errors through a `handleAgentEnvError` that mirrors `handleLabelError` (`api/internal/handler/label.go:243`).
- Every new repository query runs in a `TestDB_*` test (`make test-db`), which executes it against real Postgres.
- Times are written and returned in UTC.
- The API is additive: no existing route, field or parameter changes meaning.

## Review Focus

1. An existing `.env` whose last line has no newline, or whose lines end in CRLF: the block lands on its own line and every byte outside it is unchanged (test in Task 5).
2. A damaged Weaver block (a start line with no end line, an end line alone, two blocks): the write is refused and the file is untouched; replacing "to the end of the file" would destroy the agent's lines (test in Task 5).
3. An exclude file that lacks a trailing newline, or a repository with no `info/` directory: the `/.env` line goes on its own line and the directory is created (test in Task 5).
4. Names that differ only in case (`api_key` at the namespace, `API_KEY` at the repository): both are delivered, and neither overrides the other (test in Task 4).
5. A repository soft-deleted while its session runs: its variables come back under `missing` while the namespace's and project's still arrive (tests in Tasks 1 and 4).

## Rulings this plan makes (beyond the spec)

- **Spec correction:** the E2E stack runs a loom stub (`loom-stub` in `docker-compose.e2e.yml`), so the Start dialog's Environment section and the session route get an E2E test (Task 8).
- **Spec gap:** the default namespace has no settings page (its labels live on `SystemLabelsPage`), so a new admin page, System Settings → Agent environment, manages the default namespace's variables and its repositories', listed only while loom is on (Task 7).
- System API keys get 403 on every management and defaults route.
- `POST …/agent-env` without `secret` stores a secret.
- The Add/Edit dialog confirms a discard inside itself (the `confirmDiscard` pattern of `web/src/components/workitems/CreateWorkItemModal.tsx`), not with `useDirtyGuard`, whose dialog would open a Modal over a Modal (`web/CLAUDE.md`). `useDirtyGuard` guards the defaults checklist.
- When the launch options fail to load, the Start dialog shows no Environment section and omits `env`, so the session gets the repository's defaults.
- A picked name that fails the name pattern is refused as `agent_env_name_invalid` before the reach check; the 300-pick limit counts the request's list before duplicates are dropped.
- The effective list is computed in Go from one query per call.
- The prompt's Environment section sits after "How to work" and before "Task".
- The `PUT …/agent-env-defaults` body must carry `names` as an array (`[]` clears); an absent or null `names` is a 400.

---

### Task 1: Schema, model and storage

**Files:**
- Create (with `make migrate-new name=agent_env_vars`, which yields `000088`): `api/internal/database/migrations/000088_agent_env_vars.up.sql`, `.down.sql`
- Create: `api/internal/model/agent_env.go`, `api/internal/model/agent_env_test.go`
- Modify: `api/internal/model/loom_session.go` (field `EnvNames`)
- Create: `api/internal/repository/agent_env.go`, `api/internal/repository/agent_env_test.go`, `api/internal/repository/agent_env_db_test.go`
- Modify: `api/internal/repository/loom_session.go:110-131` (insert `env_names`), `api/internal/repository/label_reach.go:262` (`DeleteRepo`), `api/internal/repository/project.go:198` (`Delete`), and any existing test that pins `ProjectRepository.Delete`'s statement

**Interfaces:**
- Produces (model):
  - `AgentEnvScopeNamespace = "namespace"`, `AgentEnvScopeProject = "project"`, `AgentEnvScopeRepository = "repository"`
  - `MaxAgentEnvNameBytes = 128`, `MaxAgentEnvValueBytes = 8192`, `MaxAgentEnvPerOwner = 100`, `MaxAgentEnvNames = 300`
  - `type AgentEnvVar struct { ID uuid.UUID; Scope string; NamespaceID, ProjectID, RepositoryID *uuid.UUID; Name string; Secret bool; ValueEnc string; CreatedBy, UpdatedBy *uuid.UUID; CreatedAt, UpdatedAt time.Time; ProjectKey string /* filled by Candidates only */ }`
  - `type AgentEnvSession struct { RowID, ProjectID uuid.UUID; NamespaceID, RepositoryID *uuid.UUID; EnvNames []string }`
  - `func ValidAgentEnvName(name string) bool`
  - `LoomSession.EnvNames []string` (written by `Create`; not read back by `scanLoomSession`)
- Produces (repository): `NewAgentEnvRepository(db *sql.DB) *AgentEnvRepository` with
  - `ListByOwner(ctx, scope string, ownerID uuid.UUID) ([]model.AgentEnvVar, error)`, `ORDER BY name`
  - `Create(ctx, v *model.AgentEnvVar) error`: sets `ID`, `CreatedAt`, `UpdatedAt`; `model.ErrConflict` on a taken name (SQLSTATE 23505)
  - `Update(ctx, scope string, ownerID uuid.UUID, name string, v *model.AgentEnvVar) error`: writes `v.Name`, `v.Secret`, `v.ValueEnc`, `v.UpdatedBy`, `updated_at = now()` and sets `v.UpdatedAt`; `ErrNotFound` when no row; `ErrConflict` on a taken name
  - `Delete(ctx, scope string, ownerID uuid.UUID, name string) error`: `ErrNotFound` when no row
  - `ListInReach(ctx, namespaceID *uuid.UUID, projectID uuid.UUID, repositoryID *uuid.UUID) ([]model.AgentEnvVar, error)`: the three owners' variables, live owners only, `ORDER BY name, scope`
  - `Candidates(ctx, repositoryID, namespaceID uuid.UUID) ([]model.AgentEnvVar, error)`: the namespace's variables plus those of live projects the repository is assigned to, `ProjectKey` filled, `ORDER BY name, scope, project key`
  - `DefaultNames(ctx, repositoryID uuid.UUID) ([]string, error)`, `ORDER BY name`
  - `ReplaceDefaultNames(ctx, repositoryID uuid.UUID, names []string) error`: one transaction, delete then `INSERT … SELECT $1, unnest($2::text[])`
  - `SessionByAPIKey(ctx, keyID uuid.UUID) (*model.AgentEnvSession, error)`: `ErrNotFound` unless a row with `ended_at IS NULL` in a live project holds the key

- [ ] **Step 1: Write the migration**

Up: the table below, its three partial unique indexes, the defaults table, and the `loom_sessions` changes.

```sql
CREATE TABLE agent_env_vars (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope         TEXT NOT NULL CHECK (scope IN ('namespace', 'project', 'repository')),
    namespace_id  UUID NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    project_id    UUID NULL REFERENCES projects(id) ON DELETE CASCADE,
    repository_id UUID NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    name          TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$' AND octet_length(name) <= 128),
    secret        BOOLEAN NOT NULL,
    value_enc     TEXT NOT NULL,
    created_by    UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    updated_by    UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((scope = 'namespace') = (namespace_id IS NOT NULL)),
    CHECK ((scope = 'project') = (project_id IS NOT NULL)),
    CHECK ((scope = 'repository') = (repository_id IS NOT NULL))
);
CREATE UNIQUE INDEX uq_agent_env_vars_namespace_name ON agent_env_vars (namespace_id, name) WHERE scope = 'namespace';
CREATE UNIQUE INDEX uq_agent_env_vars_project_name ON agent_env_vars (project_id, name) WHERE scope = 'project';
CREATE UNIQUE INDEX uq_agent_env_vars_repository_name ON agent_env_vars (repository_id, name) WHERE scope = 'repository';

CREATE TABLE agent_env_defaults (
    repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    name          TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$' AND octet_length(name) <= 128),
    PRIMARY KEY (repository_id, name)
);

ALTER TABLE loom_sessions ADD COLUMN env_names TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX idx_loom_sessions_api_key ON loom_sessions (api_key_id) WHERE ended_at IS NULL;
```

Down drops the index, the column and both tables, in reverse order. No query uses `ON CONFLICT`, so the partial indexes need no predicate anywhere else.

- [ ] **Step 2: Write the failing tests**

`api/internal/model/agent_env_test.go`, `TestValidAgentEnvName`: true for `A`, `_x`, `ANTHROPIC_API_KEY`, `a1`, a 128-byte name of `A`s; false for `""`, `1A`, `A-B`, `A B`, `É`, a 129-byte name.

`api/internal/repository/agent_env_test.go` (no database), `TestAgentEnvOwnerColumn`: `namespace`→`namespace_id`, `project`→`project_id`, `repository`→`repository_id`, anything else an error. The repository matches an owner with this switch over the three constants, never with a column name built from input.

`api/internal/repository/agent_env_db_test.go`: start the file with the coverage note `label_db_test.go` carries, and build on `seedLabelWorld` (N1, N2; P1 and P2 in N1, P4 without a namespace, P5 soft-deleted; R1 assigned to P1, R3 soft-deleted). Tests:
- `TestDB_AgentEnv_Constraints`: scope `namespace` with `project_id` set is a check violation; name `1A` is a check violation; a second `KEY` on N1 is 23505; `KEY` on both N1 and P1 is fine; `key` and `KEY` on N1 are both fine.
- `TestDB_AgentEnv_CRUD`: `Create` two variables on P1, and `ListByOwner` returns them by name. `Update` renames `B` to `C`, keeping `ValueEnc` when it is passed unchanged. `Update` renaming to a taken name returns `ErrConflict`. `Update` and `Delete` of an unknown name return `ErrNotFound`.
- `TestDB_AgentEnv_ListInReach`: with variables on N1, P1, P2, R1, R3, and on P5 (inserted directly), `ListInReach(&N1, P1, &R1)` returns exactly N1's, P1's and R1's. `ListInReach(&N1, P1, &R3)` leaves out R3's (soft-deleted). `ListInReach(nil, P4, nil)` returns P4's alone. `ListInReach(&N1, P5, nil)` leaves out P5's.
- `TestDB_AgentEnv_Candidates`: for R1, N1's variables plus P1's with `ProjectKey == "P1"`, and none of P2's.
- `TestDB_AgentEnv_DefaultNames`: `ReplaceDefaultNames(R1, ["B","A"])`, then `DefaultNames` gives `["A","B"]`; replacing with `[]` empties it.
- `TestDB_AgentEnv_OwnerDeletesDropVariables`: `LabelRepository.DeleteRepo(R1)` removes R1's variables and default names. `ProjectRepository.Delete(P2)` removes P2's variables. N1's stay. A `DeleteRepo` of R3 (already deleted) returns `ErrNotFound` and keeps R3's rows.
- `TestDB_AgentEnv_SessionByAPIKey`: create an API key row, then a `loom_sessions` row through `LoomSessionRepository.Create` with `EnvNames: []string{"A","B"}`, then `SetAPIKey`. `SessionByAPIKey` returns `EnvNames ["A","B"]`, the item's project, N1 and R1. After `End` it returns `ErrNotFound`. An unknown key returns `ErrNotFound`. A row created with nil `EnvNames` stores `{}`.

- [ ] **Step 3: Run them to see them fail**

Run: `loom job run -d "agent env model+repo unit" --mem 3 -- nix develop -c bash -c 'cd api && go test ./internal/model/ ./internal/repository/ -run "TestValidAgentEnvName|TestAgentEnvOwnerColumn" -count=1'`
Expected: FAIL (undefined: `model.ValidAgentEnvName`, `agentEnvOwnerColumn`).

- [ ] **Step 4: Implement the model and the repository with the signatures above**

- `SessionByAPIKey` is one query: `loom_sessions` joined to `work_items` and to `projects` (`p.deleted_at IS NULL`), selecting `ls.id, w.project_id, p.namespace_id, ls.source_repository_id, ls.env_names`.
- `ListInReach` matches each owner only while it is live: `EXISTS` on `projects.deleted_at IS NULL` and `source_repositories.deleted_at IS NULL`. A NULL `$1` or `$3` matches no row.
- `Candidates` takes a project's variables only through `project_source_repositories` for `$1` and a live project, with `COALESCE(p.key, '')`.
- `LoomSessionRepository.Create` writes `pq.Array(envNames)`, where a nil slice becomes `[]string{}`.
- `DeleteRepo` deletes from `agent_env_vars` and from `agent_env_defaults` where `repository_id = $1`, inside its transaction and before the soft delete.
- `ProjectRepository.Delete` becomes one statement, `WITH gone AS (UPDATE projects … RETURNING id), env AS (DELETE FROM agent_env_vars WHERE project_id IN (SELECT id FROM gone)) SELECT count(*) FROM gone`. A count of 0 is `ErrNotFound`. Update the test that pins its old `Exec`.

- [ ] **Step 5: Run the tests to see them pass**

Run: the Step 3 command, then `loom job run -d "TestDB agent env" --mem 3 -- nix develop -c make test-db`
Expected: PASS for both, including every existing `TestDB_*`.

- [ ] **Step 6: Commit**

```bash
git add api/internal/database/migrations/000088_agent_env_vars.up.sql api/internal/database/migrations/000088_agent_env_vars.down.sql api/internal/model/agent_env.go api/internal/model/agent_env_test.go api/internal/model/loom_session.go api/internal/repository/agent_env.go api/internal/repository/agent_env_test.go api/internal/repository/agent_env_db_test.go api/internal/repository/loom_session.go api/internal/repository/label_reach.go api/internal/repository/project.go
git commit -m "[ADEVT-562] Agent env storage: variables, repository defaults, session picks"
```
(Add the pinned project test's path if Step 4 changed it.)

---

### Task 2: Managing variables (the three owners' routes)

**Files:**
- Create: `api/internal/service/agent_env.go`, `api/internal/service/agent_env_test.go`
- Create: `api/internal/handler/agent_env.go`, `api/internal/handler/agent_env_test.go`
- Modify: `api/internal/handler/paths.go` (`PathAgentEnv = "agent-env"`), `api/cmd/server/main.go`, the nine `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 1's model and repository.
- Produces (service):
  - `type AgentEnvStore interface` with every Task 1 repository method (`*repository.AgentEnvRepository` satisfies it)
  - `type AgentEnvCipher interface { Encrypt(string) (string, error); Decrypt(string) (string, error) }` (`*crypto.Encryptor`)
  - `type AgentEnvDeps struct { Store AgentEnvStore; Cipher AgentEnvCipher; Namespaces LabelNamespaces; NamespaceMembers LabelNamespaceMembers; Projects LabelProjects; ProjectMembers LabelProjectMembers; Repos LabelRepos; AgentUserEmail string }`
  - `func NewAgentEnvService(d AgentEnvDeps) *AgentEnvService`
  - `type AgentEnvScopeRef struct { Scope, Namespace, ProjectKey string; RepositoryID uuid.UUID }` (Namespace is the `{slug}` for namespace and repository scopes; project scope reads its namespace from ctx, as labels do)
  - `type AgentEnvInput struct { Name, Value string; Secret bool }`, `type AgentEnvPatch struct { Name, Value *string; Secret *bool }`
  - `type AgentEnvView struct { Name string; Secret bool; Value *string /* nil for a secret */; CreatedAt, UpdatedAt time.Time }`
  - `List(ctx, info *model.AuthInfo, ref AgentEnvScopeRef) ([]AgentEnvView, error)`, `Create(ctx, info, ref, in AgentEnvInput) (*AgentEnvView, error)`, `Update(ctx, info, ref, name string, p AgentEnvPatch) (*AgentEnvView, error)`, `Delete(ctx, info, ref, name string) error`
  - `type agentEnvOwner struct { Scope string; ID uuid.UUID; NamespaceID *uuid.UUID /* the owner's namespace: its own, its project's, or its repository's */ }`
  - `func (s *AgentEnvService) manage(ctx, info, ref AgentEnvScopeRef) (agentEnvOwner, error)`: the refusal and role checks every management and defaults method starts with
- Produces (handler): `NewAgentEnvHandler(s *service.AgentEnvService) *AgentEnvHandler`; `ScopeRoutes(scope string) func(chi.Router)` mounting `GET /`, `POST /`, `PATCH /{name}`, `DELETE /{name}`; `handleAgentEnvError`; request `agentEnvRequest{Name, Value *string; Secret *bool}`; response `agentEnvResponse{Name string "name"; Secret bool "secret"; Value *string "value,omitempty"; CreatedAt, UpdatedAt time.Time}`.

Error keys introduced here (key: English message):
- `agent_env_agent_refused` (ErrForbidden): "An agent can't read or change agent environment variables."
- `agent_env_name_invalid` (ErrValidation): "A variable name uses letters, digits and _, doesn't start with a digit, and is at most 128 bytes."
- `agent_env_value_too_long` (ErrValidation, `max`): "A value is at most {{max}} bytes."
- `agent_env_value_invalid` (ErrValidation): "A value can't contain a line break or another control character."
- `agent_env_owner_full` (ErrValidation, `max`): "There are already {{max}} variables here, the most allowed."
- `agent_env_name_taken` (ErrConflict, `name`): "{{name}} is already a variable here."
- `agent_env_not_found` (ErrNotFound, `name`): "There is no variable {{name}} here."
- `agent_env_reveal_needs_value` (ErrValidation): "To make a secret plain, enter a new value: its current value stays hidden."

- [ ] **Step 1: Write the failing tests**

`api/internal/service/agent_env_test.go`, `TestCheckAgentEnvValue`: `""` passes; 8,192 bytes pass; 8,193 bytes give `agent_env_value_too_long`; `"a\nb"`, `"a\x00b"`, `"a\tb"` and `"a\rb"` give `agent_env_value_invalid`; `"日本"` passes.

`api/internal/handler/agent_env_test.go`: an in-memory `fakeAgentEnvStore` implementing `service.AgentEnvStore`. Its lists come back in each query's `ORDER BY`, and Task 4 and Task 6 reuse it. Use a real cipher from `crypto.NewEncryptor(bytes.Repeat([]byte("k"), 32))`, the existing `labelNamespaceLookup` and `labelNamespaceMembers`, and small project, project-member and repository fakes. Wire a chi router as `main.go` will: `/api/v1/namespaces/{slug}/agent-env`, `/api/v1/namespaces/{slug}/repositories/{repoId}/agent-env`, and `/api/v1/{namespace}/projects/{projectKey}/agent-env` behind a middleware that puts the namespace id in ctx (copy `label_test.go`'s). Tests:
- `TestAgentEnv_NamespaceRoles`: owner and admin get 200 on GET and 201 on POST; a member gets 403; a non-member 404; a global admin 201.
- `TestAgentEnv_RepositoryRoles`: a namespace admin manages it. A namespace member gets 403. A non-member gets 404, the same for a real and a made-up repository id. A repository of another namespace gets 404 for that namespace's owner.
- `TestAgentEnv_ProjectRoles`: project owner and admin manage; a project member gets 403; a namespace owner who is not in the project gets 404.
- `TestAgentEnv_SecretValueNeverReturned`: POST `{"name":"API_KEY","value":"sk-123","secret":true}`. The 201 body has no `"value"` key and no `sk-123`, and neither do GET's body or a PATCH reply that renames it. A plain variable's body has `"value":"https://x"`.
- `TestAgentEnv_StoredEncrypted`: after POSTs of a plain and a secret variable, each stored `ValueEnc` differs from the plaintext and decrypts to it.
- `TestAgentEnv_SecretDefaultsTrue`: POST without `secret` stores `Secret == true`.
- `TestAgentEnv_Patch`:
  - absent `value` keeps the stored plaintext; `"value":""` stores `""`;
  - `secret` false→true keeps the plaintext and drops `value` from the reply;
  - true→false without `value` is 400 `agent_env_reveal_needs_value`; with `"value":"new"` it is 200 and shows `new`;
  - `name` renames and keeps the value; a taken name is 409 `agent_env_name_taken`; renaming to its own name is 200;
  - an unknown `{name}` is 404 `agent_env_not_found`.
- `TestAgentEnv_Limits`: names `1A` and 129 bytes give 400 `agent_env_name_invalid`; values over 8,192 bytes, with `\n` or with `\x00` get their keys; the 101st POST on one owner is 400 `agent_env_owner_full` with `max` `100`; a duplicate POST is 409 `agent_env_name_taken`.
- `TestAgentEnv_AgentRefused`: with `AgentUserEmail: "loom-agent@example.test"`, a caller with email `Loom-Agent@example.test` who is namespace owner and project owner gets 403 `agent_env_agent_refused` on GET, POST, PATCH and DELETE of all three scopes, and the store sees no call. A system key (`KeyType: model.KeyTypeSystem`) gets 403 too.
- `TestAgentEnv_Delete`: 204, then GET lacks it; a second DELETE is 404 `agent_env_not_found`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "agent env mgmt tests" --mem 3 -- nix develop -c bash -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "TestCheckAgentEnvValue|TestAgentEnv_" -race -count=1'`
Expected: FAIL to compile (undefined: `service.AgentEnvService`).

- [ ] **Step 3: Implement the service, the handler and the wiring**

- Model `manage` on `LabelService.place` and `labelAccess.check` (`api/internal/service/label.go:183-297`). Order:
  1. Refuse the bot first, with `agent_env_agent_refused`: `AgentUserEmail != ""` and `strings.EqualFold(info.Email, AgentUserEmail)`. Then refuse system keys with plain `model.ErrForbidden`.
  2. Resolve the owner. A repository's namespace role is checked before the repository is loaded; a repository outside the namespace is `ErrNotFound`.
  3. Require namespace owner or admin for the namespace and repository scopes, project owner or admin for the project scope. A global admin passes; a non-member is `ErrNotFound`, a wrong role `ErrForbidden`.
- `Create` checks the name and value, counts with `ListByOwner` (`agent_env_owner_full` at 100) and encrypts. It maps the store's `ErrConflict` to `agent_env_name_taken`.
- `Update` reads the owner's list to find `name` (`agent_env_not_found`), applies the PATCH rules above and re-encrypts only when `Value` is set.
- Build each view by decrypting only non-secret values.
- `main.go`: after `config.LoadLoom`, build `agentEnvService` from `repository.NewAgentEnvRepository(db)`, `encryptor`, `namespaceRepo`, `namespaceMemberRepo`, `projectRepo`, `projectMemberRepo` and `sourceRepoRepo`. Set `AgentUserEmail` to `loomCfg.AgentUser` when `loomCfg != nil`. Build `agentEnv := handler.NewAgentEnvHandler(agentEnvService)`, and mount `r.Route("/"+handler.PathAgentEnv, agentEnv.ScopeRoutes(model.AgentEnvScopeNamespace))` beside each owner's labels route: namespace at `main.go:808`, repository at `:828` and project at `:880`, inside the `ExcludeCustomer` group.
- Add the error keys above to all nine locale files.

- [ ] **Step 4: Run the tests to see them pass**

Run: the Step 2 command, then `loom job run -d "web i18n" --mem 4 -- nix develop -c bash -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_env.go api/internal/service/agent_env_test.go api/internal/handler/agent_env.go api/internal/handler/agent_env_test.go api/internal/handler/paths.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-562] Agent env management routes for namespaces, projects and repositories"
```

---

### Task 3: A repository's default names

**Files:**
- Modify: `api/internal/service/agent_env.go`, `api/internal/handler/agent_env.go`, `api/internal/handler/agent_env_test.go`, `api/internal/handler/paths.go` (`PathAgentEnvDefaults = "agent-env-defaults"`), `api/cmd/server/main.go`, the nine locale files

**Interfaces:**
- Consumes: `manage` and the store (Task 2).
- Produces:
  - `type AgentEnvCandidate struct { Name string; Secret bool; Scope string; ProjectKey string; Overridden bool }`
  - `type AgentEnvDefaults struct { Names []string; Candidates []AgentEnvCandidate }`
  - `Defaults(ctx, info, slug string, repoID uuid.UUID) (*AgentEnvDefaults, error)`
  - `SetDefaults(ctx, info, slug string, repoID uuid.UUID, names []string) (*AgentEnvDefaults, error)`: stores the de-duplicated names and returns the new state
  - `DefaultsRoutes(r chi.Router)` mounting `GET /` and `PUT /`
  - Request: `{"names": [..]}`. Response: `{"names": [..], "candidates": [{"name","secret","owner","project_key"?,"overridden"}]}`, where `owner` is `namespace` or `project`.

Error key: `agent_env_defaults_too_many` (ErrValidation, `max`): "A repository can have at most {{max}} default names."

- [ ] **Step 1: Write the failing tests** (`api/internal/handler/agent_env_test.go`, router mounting `/api/v1/namespaces/{slug}/repositories/{repoId}/agent-env-defaults`)

- `TestAgentEnvDefaults_Candidates`:
  - Setup: secret `ANTHROPIC_API_KEY` and plain `SHARED` on the namespace; `FRED_API_KEY` on project FIN, which the repository is assigned to; `OTHER` on a project it is not assigned to; `SHARED` also on the repository itself; stored defaults `["OLD_TOKEN"]`.
  - GET answers `names == ["OLD_TOKEN"]`. Candidates are `ANTHROPIC_API_KEY` (namespace, secret), `FRED_API_KEY` (project, `project_key "FIN"`) and `SHARED` (namespace, `overridden: true`), and not `OTHER`.
  - No stored plaintext appears anywhere in the body.
- `TestAgentEnvDefaults_Replace`: PUT `{"names":["B","A","B"]}` returns and stores `["A","B"]`; PUT `{"names":[]}` empties it.
- `TestAgentEnvDefaults_Invalid`: PUT `{"names":["1A"]}` gets 400 `agent_env_name_invalid`; 301 names get 400 `agent_env_defaults_too_many`; `{}` and `{"names":null}` get 400.
- `TestAgentEnvDefaults_Roles`: a namespace member gets 403, a non-member 404; the bot gets 403 `agent_env_agent_refused` on GET and PUT.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "agent env defaults tests" --mem 3 -- nix develop -c bash -c 'cd api && go test ./internal/handler/ -run "TestAgentEnvDefaults_" -race -count=1'`
Expected: FAIL to compile (undefined: `DefaultsRoutes`).

- [ ] **Step 3: Implement**

`Defaults` runs `manage` with the repository scope, then reads `Candidates(repoID, *owner.NamespaceID)`, `DefaultNames(repoID)` and the repository's own list; `Overridden` is a candidate name the repository defines. Mount `r.Route("/"+handler.PathAgentEnvDefaults, agentEnv.DefaultsRoutes)` in the `{repoId}` block of `main.go`. Add the key to the locale files.

- [ ] **Step 4: Run the tests to see them pass**

Run: the Step 2 command, plus `TestAgentEnv_` again.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_env.go api/internal/handler/agent_env.go api/internal/handler/agent_env_test.go api/internal/handler/paths.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-562] A repository's agent env defaults: candidates and stored names"
```

---

### Task 4: The session route

**Files:**
- Modify: `api/internal/service/agent_env.go`, `api/internal/service/agent_env_test.go`, `api/internal/handler/agent_env.go`, `api/internal/handler/agent_env_test.go`, `api/cmd/server/main.go` (`r.Get("/user/"+handler.PathAgentEnv, agentEnv.Session)` beside `/user/agent-sessions`), the nine locale files

**Interfaces:**
- Consumes: `Store.SessionByAPIKey`, `Store.ListInReach`.
- Produces:
  - `func effectiveAgentEnv(vars []model.AgentEnvVar) []model.AgentEnvVar`: one per exact name, repository over project over namespace, sorted by name. Task 6 uses it.
  - `var ErrAgentEnvUndecryptable = errors.New("agent env value undecryptable")`
  - `type AgentEnvValue struct { Name, Value string }`, `type AgentSessionEnv struct { Variables []AgentEnvValue; Missing []string }`
  - `SessionEnv(ctx, info *model.AuthInfo) (*AgentSessionEnv, error)`
  - Handler `Session(w, r)`: 200 `{"data":{"variables":[{"name","value"}],"missing":[..]}}` with header `Cache-Control: no-store`. Both arrays are always arrays.

Error keys:
- `agent_env_session_not_found` (ErrNotFound): "This key doesn't belong to a running agent session."
- `agent_env_decrypt_failed` (wraps `ErrAgentEnvUndecryptable`, `name`): "A stored value of {{name}} could not be decrypted; replace it in Weaver." The handler answers it with 500 through `writeErrorFromService`.

- [ ] **Step 1: Write the failing tests**

`api/internal/service/agent_env_test.go`, `TestEffectiveAgentEnv_Precedence`: `K` at namespace, project and repository gives the repository's. `P` at namespace and project gives the project's. `api_key` at namespace and `API_KEY` at repository both survive. The output is sorted by name.

`api/internal/handler/agent_env_test.go`, with the fake store's `SessionByAPIKey` keyed by key id and auth injected through `model.ContextWithAuthInfo`:
- `TestAgentEnvSession_ReturnsPickedOnly`:
  - Setup: `KeyType "user"`, a key id holding a live session with `EnvNames ["A","GONE","K"]`; `A` at namespace, `K` at namespace and at repository, `Z` at project and never picked.
  - The body is `variables == [{A, a-val}, {K, repo-val}]` and `missing == ["GONE"]`.
  - The `Cache-Control` header is `no-store`.
- `TestAgentEnvSession_Refusals`: each of these gets 404 `agent_env_session_not_found`: a JWT caller (`KeyType ""`, `uuid.Nil` key id; the store must see no call), a system key, an ended session's key (the store answers `ErrNotFound`), and a user key with no session.
- `TestAgentEnvSession_NoNamespaceNoRepository`: with `NamespaceID nil`, the project's and repository's variables resolve. With `RepositoryID nil`, the namespace's and project's resolve. A repository variable becomes `missing` when the store no longer returns it (the soft-deleted case).
- `TestAgentEnvSession_Undecryptable`: one picked variable's `ValueEnc` is `"garbage"`. The reply is 500 `agent_env_decrypt_failed` with `name` set, and the body holds no other variable's value.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "agent env session tests" --mem 3 -- nix develop -c bash -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "TestEffectiveAgentEnv|TestAgentEnvSession_" -race -count=1'`
Expected: FAIL to compile.

- [ ] **Step 3: Implement**

- `SessionEnv` refuses unless `info.KeyType == model.KeyTypeUser && info.KeyID != uuid.Nil`. It maps the store's `ErrNotFound` to the keyed 404, calls `ListInReach(sess.NamespaceID, sess.ProjectID, sess.RepositoryID)`, takes `effectiveAgentEnv` and resolves `EnvNames` against it.
- On a decrypt failure, log `Error()` with `variable`, `owner_scope` and the owner id, never a value, and return the keyed error.
- On success, log one `Info()` line with `loom_session_row` and `variables` (count).
- Add the keys to the locale files.

- [ ] **Step 4: Run the tests to see them pass**

Run: the Step 2 command.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_env.go api/internal/service/agent_env_test.go api/internal/handler/agent_env.go api/internal/handler/agent_env_test.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-562] GET /user/agent-env: a live session's picked variables"
```

---

### Task 5: `weaver-mcp` writes the file

**Files:**
- Modify: `mcp/toolset.json` (`{"name": "write_env_file", "kind": "local", "sets": ["agent"]}`), `mcp/main.go`, `mcp/client.go`
- Create: `mcp/agent_env.go`, `mcp/agent_env_test.go`, `mcp/tool_write_env_file.go`, `mcp/tool_write_env_file_test.go`

**Interfaces:**
- Consumes: `GET /api/v1/user/agent-env` (Task 4's response shape, `{"data":{"variables":[{"name","value"}],"missing":[]}}`).
- Produces:
  - `func (c *Client) doRequestContext(ctx context.Context, method, path string, body interface{}) ([]byte, error)`; `doRequest` calls it with `context.Background()`
  - `type AgentEnvVariable struct { Name string "name"; Value string "value" }`, `type AgentEnv struct { Variables []AgentEnvVariable "variables"; Missing []string "missing" }`, `func (c *Client) GetAgentEnv(ctx context.Context) (*AgentEnv, error)`
  - `const envBlockStart = "# >>> weaver agent env: managed by Weaver, edits inside are overwritten >>>"`, `const envBlockEnd = "# <<< weaver agent env <<<"`
  - `func quoteEnvValue(v string) string`
  - `func renderEnvBlock(vars []AgentEnvVariable) string`: `""` for none; else the start line, `NAME=<quoted>` per variable, the end line, each ending in `\n`
  - `func mergeEnvBlock(existing, block string) (string, error)`
  - `func guardEnvPath(ctx context.Context, dir, rel string) error`
  - `type envSyncResult struct { Written, Missing []string }`, `func syncEnvFile(ctx context.Context, c *Client, dir, rel string) (envSyncResult, error)`, `func (r envSyncResult) summary(rel string) string`
  - `func writeEnvAtStartup(ctx context.Context, getenv func(string) string, stderr io.Writer)`; `main` calls it with a 10-second context before `server.ServeStdio`
  - The tool `write_env_file`: description "Write this session's Weaver variables into its .env file again (after .env was overwritten, or to pick up a changed value). Answers with names only.", schema `{"type":"object","properties":{}}`

- [ ] **Step 1: Write the failing tests** (`mcp/agent_env_test.go`; no `t.Parallel` in any test using `newFakeAPI`; git tests use real `git init` repositories in `t.TempDir()`, committing with `-c user.email=t@t -c user.name=t`)

- `TestQuoteEnvValue`:
  - `""` → `""`
  - `sk-ant-abc_1.2/3:4@5%6+7,8=9` → itself
  - `https://x.test/y?a=1&b=2` → `'https://x.test/y?a=1&b=2'`
  - ` a#b ` → `' a#b '`
  - `it's $HOME` → `"it's \$HOME"`
  - `` a"b'c\d`e `` → `` "a\"b'c\\d\`e" ``
- `TestRenderEnvBlock`: `[{A,1},{B,x y}]` → the start line, then `A=1`, `B='x y'`, then the end line, all `\n`-terminated; `nil` → `""`.
- `TestMergeEnvBlock`:
  - `"X=1"` (no final newline) plus a block → `"X=1\n" + block`.
  - `"A=1\r\nSTART…END\r\nB=2\r\n"` with an old block → the lines before and after are byte-identical and the block is replaced.
  - An empty block removes an existing block and only it.
  - A start line with no end line, an end line alone, and two blocks each return an error and an unchanged string.
- `TestSyncEnvFile_FileCases` (temp dir outside git, fake API):
  - No file → created with mode `0600` and the block. An existing `0644` file with a block → replaced, and the mode becomes `0600`. A file without a block → appended.
  - An empty variable list removes the block, and deletes the file when only whitespace is left; with no file it creates nothing.
  - `.env` as a symlink to another file, or as a directory, is refused, and the target stays byte-identical.
- `TestSyncEnvFile_GitCases`:
  - Untracked and unignored → written, and `/.env` is added to `.git/info/exclude` once; a second sync adds no second line.
  - An exclude file without a trailing newline gets the line on its own line.
  - A repository whose `.git/info` was removed gets the directory and the line.
  - Ignored through `.gitignore` → written, and `info/exclude` is untouched.
  - Tracked (`git add .env && commit`) → refused, the file untouched, and the error says the file is tracked.
  - A linked worktree (`git worktree add`) → the line lands in the main repository's `.git/info/exclude`, and `git status --porcelain` in the worktree does not list `.env`.
  - Not inside a work tree → written.
  - `git` missing (`t.Setenv("PATH", "")`) → refused.
- `TestSyncEnvFile_FailureLeavesFileAlone`: with the fake answering 404 and then 500, the error names the HTTP status and the file's bytes are unchanged.
- `TestWriteEnvAtStartup`:
  - Without `WEAVER_ENV_FILE`, no request is sent (the fake fails on any).
  - With `.env`, the file exists when the function returns.
  - With a fake that blocks until the request's context ends, a 100 ms context makes it return within 2 s and print one `weaver-mcp:` line to stderr.

`mcp/tool_write_env_file_test.go` (cwd set with `t.Chdir`):
- `TestWriteEnvFile_ReportsNamesNotValues`: the result names `A` and `B` and the missing `GONE`, and contains neither value string.
- `TestWriteEnvFile_RefusesWithoutEnvFile`: with `WEAVER_ENV_FILE` empty, an error result and no request.
- `TestWriteEnvFile_ReportsRefusal`: a tracked `.env` gives an error result saying why.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "mcp env writer tests" --mem 3 -- nix develop -c bash -c 'cd mcp && go test ./... -run "TestQuoteEnvValue|TestRenderEnvBlock|TestMergeEnvBlock|TestSyncEnvFile_|TestWriteEnvAtStartup|TestWriteEnvFile_" -race -count=1'`
Expected: FAIL to compile.

- [ ] **Step 3: Implement**

- **`syncEnvFile` order:**
  1. Check that `filepath.IsLocal(rel)`, else refuse.
  2. Fetch. `Lstat` the path: absent, regular, or refuse.
  3. Merge.
  4. With no variables and no block, return without writing.
  5. `guardEnvPath`.
  6. Write a temporary file in the same directory (`os.CreateTemp`, `Chmod 0600`) and rename it over the target, or remove the file when only whitespace is left.
- **`guardEnvPath`** runs `git -C dir` with `exec.CommandContext`, in this order:
  1. `rev-parse --is-inside-work-tree`. Exit 128 whose stderr says "not a git repository" means outside a work tree: write. `exec.ErrNotFound` or any other failure: refuse.
  2. `ls-files --error-unmatch -- rel`: exit 0 means tracked, refuse; exit 1 goes on.
  3. `check-ignore -q -- rel`: exit 0 means ignored, write; exit 1 goes on.
  4. `rev-parse --git-path info/exclude`, joined to `dir` when relative: append `/`+`filepath.ToSlash(rel)` unless a trimmed line already equals it.
- Hold a package mutex around `syncEnvFile`.
- Every message names the reason and the path, never a value.
- Register the tool in `toolImpls`.

- [ ] **Step 4: Run the whole module's tests**

Run: `loom job run -d "make test-mcp" --mem 3 -- nix develop -c make test-mcp`
Expected: PASS, including `TestNewServer_RegistersEachToolSet`, `TestToolImpls_MatchToolsetJSON` and `TestToolDefinitions_FitTheSizeTarget`. If the size test fails, shorten the new description first.

- [ ] **Step 5: Commit**

```bash
git add mcp/toolset.json mcp/main.go mcp/client.go mcp/agent_env.go mcp/agent_env_test.go mcp/tool_write_env_file.go mcp/tool_write_env_file_test.go
git commit -m "[ADEVT-562] weaver-mcp writes the session's .env block at startup and in write_env_file"
```

---

### Task 6: Launch options, the start, and the prompt

**Files:**
- Modify: `api/internal/service/agent_env.go` (`Options`), `api/internal/service/agent_session.go` (deps, `StartAgentInput`, `LaunchOptions`, `Start`), `api/internal/service/agent_prompt.go`, `api/internal/service/agent_prompt.tmpl`, `api/internal/service/agent_prompt_test.go`, `api/internal/service/agent_session_test.go` (callers of `LaunchOptions`)
- Modify: `api/internal/handler/agent_session.go`, `api/internal/handler/agent_session_test.go`, `api/cmd/server/main.go` (`agentDeps.Env = agentEnvService`), the nine locale files

**Interfaces:**
- Consumes: `effectiveAgentEnv` (Task 4), the store (Task 1), and `write_env_file` in the agent set (Task 5; `TestPromptTools_AgentTextsNameAgentTools` checks the prompt against `mcp/toolset.json`).
- Produces:
  - `type AgentEnvOption struct { Name string; Secret bool; Scope string; Default bool }`
  - `func (s *AgentEnvService) Options(ctx context.Context, namespaceID *uuid.UUID, projectID, repositoryID uuid.UUID) ([]AgentEnvOption, error)`: the effective list, `Default` set when the scope is repository or the name is among the repository's default names, sorted by name, no RBAC
  - `type AgentSessionEnvOptions interface { Options(…same…) ([]AgentEnvOption, error) }` and `AgentSessionDeps.Env AgentSessionEnvOptions` (nil: nothing in reach)
  - `StartAgentInput.Env []string`, `StartAgentInput.EnvPicked bool`
  - `func resolveAgentEnvPicks(options []AgentEnvOption, picks []string, picked bool) ([]string, error)`
  - `type AgentLaunchOptions struct { loom.LaunchDefaults; Env []AgentEnvOption }`; `LaunchOptions` now returns `(*AgentLaunchOptions, error)`
  - `agentPromptData.EnvList string`, `agentPromptData.EnvMore int`, `const agentEnvPromptMax = 50`
  - Handler: `startAgentSessionRequest.Env *[]string "env"`. `agentLaunchOptionsResponse` embeds `loom.LaunchDefaults` and adds `Env []agentEnvOptionResponse "env"` (always an array), with `agentEnvOptionResponse{Name "name"; Secret "secret"; Owner "owner"; Default "default"}`.

Error keys:
- `agent_env_picks_too_many` (ErrValidation, `max`): "A session can be given at most {{max}} variables."
- `agent_env_pick_unknown` (ErrValidation, `name`): "{{name}} is not a variable this session can be given."

The prompt section, after the "How to work" list:

```
{{- if .EnvList}}

## Environment

Weaver's MCP server writes these variables to `.env` at the root of your worktree when it starts: {{.EnvList}}{{if .EnvMore}} and {{.EnvMore}} more{{end}}.
- Never print their values, paste them into a comment or commit `.env`.
- If `.env` is missing or lacks them, call the weaver MCP tool write_env_file and report what it says.
{{- end}}
```

- [ ] **Step 1: Write the failing tests**

`api/internal/service/agent_prompt_test.go`:
- `TestRenderAgentPrompt_EnvSection`: `EnvList "A, B"` renders the section with `A, B` and `write_env_file`. An empty `EnvList` renders no `## Environment`. With 60 names (built the way `Start` builds them), the first 50 are listed and `and 10 more` appears.

`api/internal/service/agent_env_test.go`, `TestResolveAgentEnvPicks`:
- Not picked: the default names, sorted.
- Picked `[]`: none.
- Picked `["B","A","B"]` with both in reach: `["A","B"]`.
- A non-default name in reach is accepted.
- `["NOPE"]` gives `agent_env_pick_unknown` with `name NOPE`; `["1A"]` gives `agent_env_name_invalid`; 301 picks give `agent_env_picks_too_many`.

`api/internal/handler/agent_session_test.go`: give the harness `Env` = a real `service.NewAgentEnvService` over Task 2's `fakeAgentEnvStore`.
- `TestAgentSessionLaunchOptions_EnvDefaultsAndClashes`:
  - Setup: a repository-owned `R_ONLY`; namespace `N_DEF`, which is among the repository's defaults; project `P_OFF`, not a default; `CLASH` on the project and the repository; `NP` on the namespace and the project.
  - `env` lists `CLASH` (owner repository, default true), `NP` (owner project, default false), `N_DEF` (namespace, true), `P_OFF` (project, false) and `R_ONLY` (repository, true).
  - The loom fields (`account`, `accounts`, …) are unchanged.
  - With nothing in reach, `"env":[]`.
- `TestAgentSessionStart_EnvAbsentGetsDefaults`: with no `env` in the body, the created row's `EnvNames` are `["CLASH","N_DEF","R_ONLY"]`.
- `TestAgentSessionStart_EnvPicks`: `"env":[]` gives `[]`. `"env":["P_OFF","R_ONLY","P_OFF"]` gives `["P_OFF","R_ONLY"]`.
- `TestAgentSessionStart_EnvRefusedBeforeAnything`: `"env":["NOPE"]` gets 400 `agent_env_pick_unknown`, and no row, minted key or loom create exists. 301 names get 400 `agent_env_picks_too_many`. A store error from `ListInReach` gets 500, with nothing created either.
- `TestAgentSessionStart_EnvFileSwitchAndPrompt`: loom create's `weaver` env has `WEAVER_ENV_FILE == ".env"` both with picks and with `"env":[]`. With picks, the prompt contains `R_ONLY` and no stored plaintext; with `[]` it has no `## Environment`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "agent env launch tests" --mem 3 -- nix develop -c bash -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "TestRenderAgentPrompt_EnvSection|TestResolveAgentEnvPicks|TestAgentSessionLaunchOptions_Env|TestAgentSessionStart_Env" -race -count=1'`
Expected: FAIL to compile.

- [ ] **Step 3: Implement**

- `Start` resolves the picks after `pickRepo` and before `s.sessions.Create`: `s.env.Options(ctx, project.NamespaceID, project.ID, repo.ID)` when `s.env != nil`, then `resolveAgentEnvPicks`. It sets `row.EnvNames`, and `data.EnvList` and `data.EnvMore` from the first `agentEnvPromptMax` names joined with `", "`. It adds `"WEAVER_ENV_FILE": ".env"` to the MCP env map.
- `LaunchOptions` computes `Env` from the same `Options` call after `pickRepo` (always non-nil).
- The handler sets `in.Env, in.EnvPicked = *req.Env, true` when `req.Env != nil`.
- Fix the existing tests that read `LaunchOptions`' old return type.
- Set `agentDeps.Env = agentEnvService` in `main.go`. Add the keys to the locale files.

- [ ] **Step 4: Run the API suite**

Run: `loom job run -d "make test-api" --mem 4 -- nix develop -c bash -c 'GOFLAGS=-p=2 make test-api'`
Expected: PASS, including `TestPromptTools_AgentTextsNameAgentTools`, and every package at or above 80% coverage. If a package falls below, add tests for the uncovered branches of the new files.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_env.go api/internal/service/agent_env_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/service/agent_prompt.go api/internal/service/agent_prompt.tmpl api/internal/service/agent_prompt_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-562] Launch options list the variables in reach; a start stores its picks and passes WEAVER_ENV_FILE"
```

---

### Task 7: The settings tabs and the admin page

**Files:**
- Create: `web/src/api/agentEnvTypes.ts` (no `./client` import), `web/src/api/agentEnv.ts`, `web/src/hooks/useAgentEnv.ts`, `web/src/utils/agentEnv.ts`, `web/src/utils/agentEnv.test.ts`
- Create: `web/src/components/agentEnv/AgentEnvManager.tsx`, `AgentEnvForm.tsx`, `AgentEnvDefaultsEditor.tsx`, `AgentEnvOwnerSwitch.tsx`; `web/src/pages/SystemAgentEnvPage.tsx`
- Modify: `web/src/pages/NamespaceSettingsPage.tsx`, `web/src/pages/ProjectSettingsPage.tsx`, `web/src/App.tsx` (admin route `agent-env`), `web/src/utils/sidebarNav.ts` + `sidebarNav.test.ts`, `web/src/components/SystemSettingsSidebar.tsx`, `web/src/utils/navigationCatalog.ts` + `navigationCatalog.test.ts`, the nine locale files
- Modify: `test/e2e/lib/api.ts`. Create: `test/e2e/tests/projects/agent-env-settings.spec.ts`, `test/e2e/tests/admin/agent-env.spec.ts`

**Interfaces:**
- Consumes: Task 2 and Task 3 routes and shapes.
- Produces (types): `AgentEnvScopeRef = {scope:'namespace';namespace:string} | {scope:'project';namespace?:string;projectKey:string} | {scope:'repository';namespace:string;repositoryId:string}`; `AgentEnvVar {name; secret; value?; created_at; updated_at}`; `AgentEnvInput {name; value; secret}`; `AgentEnvPatch {name?; value?; secret?}`; `AgentEnvCandidate {name; secret; owner:'namespace'|'project'; project_key?; overridden}`; `AgentEnvDefaults {names; candidates}`; `AgentEnvOption {name; secret; owner:'namespace'|'project'|'repository'; default: boolean}` (used by Task 8).
- Produces (API, hooks): `agentEnvApi.list(ref)`, `.create(ref, input)`, `.update(ref, name, patch)`, `.remove(ref, name)`, `.defaults(slug, repoId)`, `.setDefaults(slug, repoId, names)`; hooks `useAgentEnv(ref)`, `useCreateAgentEnv(ref)`, `useUpdateAgentEnv(ref)`, `useDeleteAgentEnv(ref)`, `useAgentEnvDefaults(slug, repoId)`, `useSetAgentEnvDefaults(slug, repoId)`, query keys under `['agent-env', …]`. A variable write also invalidates that repository's defaults query.
- Produces (pure, `web/src/utils/agentEnv.ts`):
  - `interface AgentEnvFormState { name: string; value: string; secret: boolean }`
  - `agentEnvFormError(form, existing?: AgentEnvVar): string | null`: an i18n key, one of `agentEnv.form.nameInvalid`, `.nameTooLong`, `.valueTooLong`, `.valueInvalid`, `.revealNeedsValue`; bytes counted with `TextEncoder`
  - `agentEnvPatch(existing: AgentEnvVar, form): AgentEnvPatch`
  - `sortedToggle(list: string[], name: string): string[]`
  - `sameNames(a: string[], b: string[]): boolean`
- Produces (components): `AgentEnvManager({ scopeRef, title, onDirtyChange? })`; `AgentEnvOwnerSwitch({ options: { key; label; name; scopeRef }[] })`, modelled on `LabelManagerSwitch`, which holds `useDirtyGuard(dirty)` from the manager's `onDirtyChange` and routes owner changes through `guard`; `systemSettingsNavItems(t, opts: { agentEnv?: boolean } = {})`.

English copy the tests read (each a key in `en.json`):
- Tab and admin sidebar: "Agent environment" (`agentEnv.tab`, `admin.sidebar.agentEnv`).
- Manager heading: "Variables of {{name}}". Button: "Add variable".
- Dialog titles: "Add variable", "Edit {{name}}". Fields: "Name", "Value", and a switch named "Secret".
- Buttons: "Save", "Cancel", "Delete", "Show value".
- Secret edit hint: "Leave empty to keep the current value".
- Delete dialog title: "Delete {{name}}?"
- Defaults heading: "Also given by default to agents on {{name}}"; badges "Not defined anywhere" and "Overridden by this repository".
- Owner text: "Namespace", "Project {{key}}", "Repository".
- The tab note: "Anyone who can talk to an agent that was given a variable can have it read the file."

- [ ] **Step 1: Write the failing unit tests** (`web/src/utils/agentEnv.test.ts`)

- `agentEnvFormError`:
  - `nameInvalid` for `1A` and `A-B`; `nameTooLong` for 129 `A`s.
  - `valueTooLong` for 4,097 copies of `é` (8,194 bytes); `valueInvalid` for `a\nb`.
  - `revealNeedsValue` for a secret existing var with the form `{secret:false, value:''}`; `null` for valid forms.
- `agentEnvPatch`:
  - A plain var with an unchanged form gives `{}`.
  - A secret var with a new name and an empty value gives `{name}` only.
  - A secret var turned plain with value `v` gives `{secret:false, value:'v'}`.
  - A plain var whose value changes to `''` gives `{value:''}`.
- `sortedToggle(['B'], 'A')` gives `['A','B']`; toggling `'B'` gives `[]`.
- `sameNames(['A','B'], ['B','A'])` is true.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "agentEnv vitest" --mem 4 -- nix develop -c bash -c 'cd web && npx vitest run src/utils/agentEnv.test.ts'`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement the API layer, utils and components**

- **The list:** name; value (`••••••••` plus a "Secret" badge for a secret); updated time in the user's timezone; Edit and Delete for each variable.
- **The Add/Edit dialog:**
  - Secret is on by default, the value is masked while Secret is on, and "Show value" reveals what is being typed.
  - Editing a secret shows an empty value field with the keep hint.
  - `agentEnvFormError` runs before the save, and an error is shown inline with `role="alert"`.
  - A server error goes through `getLocalizedError`.
  - With edits, the dialog is `dismissable={false}` and Escape or Cancel shows an in-dialog "Discard changes?" confirmation, following `CreateWorkItemModal`'s `confirmDiscard`.
  - A save shows the inline green `Check` for about 2 s, never a toast.
- **The Delete dialog** confirms in a `<Modal>`.
- **The repository scope** renders `AgentEnvDefaultsEditor` below the list:
  - One checkbox per candidate name and per stored name nothing defines; the latter is ticked, badged "Not defined anywhere", with a Remove button.
  - Save sends the sorted draft, and the editor reports dirty while the draft differs from what was saved.
- **Tabs:** `NamespaceSettingsPage` adds the tab key `agentEnv` and the owner switch over the namespace and its repositories (copy `NamespaceLabelsTab`). `ProjectSettingsPage` adds `agentEnv` beside `labels`. Both show it only when `canManage` (`canManageMembers` in the project page) and `useLoomSettings().enabled`.
- **`SystemAgentEnvPage`** mirrors `SystemLabelsPage` without the global owner: the default namespace (label "Default namespace") and its repositories. Route it at `/admin/agent-env`, and list it in `systemSettingsNavItems` only when `opts.agentEnv`, which `SystemSettingsSidebar` sets from `useLoomSettings()` and the catalog from `agentsEnabled`.
- Add a case to `sidebarNav.test.ts`: `/admin/agent-env` appears with `{agentEnv:true}` and not without. Add a catalog case to `navigationCatalog.test.ts` likewise.

- [ ] **Step 4: Write the E2E specs**

`test/e2e/lib/api.ts`:
- `createAgentEnvVar(request, token, path, data: { name: string; value: string; secret: boolean })`, where `path` is the owner's route below `/api/v1`, e.g. `/namespaces/x/agent-env`
- `setAgentEnvDefaults(request, token, slug, repoId, names: string[])`
- `deleteAgentEnvVar(request, token, path, name)`, where a variable already gone is not an error

`test/e2e/tests/projects/agent-env-settings.spec.ts`: serial, with the setup admin's `storageState` as in `namespace-labels.spec.ts`, and `api.enableNamespaces` in `beforeEach`. A namespace and repository created per test through the API.
- `a namespace's variables: a secret and a plain one, masked after reload, edited and deleted`:
  1. `goto /${slug}/settings?tab=agentEnv`; the heading "Variables of <display name>" shows.
  2. Add the secret `NS_SECRET` = `s3cret-<suffix>`. The POST response's text does not contain the value.
  3. Add the plain `NS_URL` = `https://example.test/a?b=1`.
  4. Reload, with the list response awaited (armed before the reload). Its text lacks `s3cret-<suffix>`; the secret's row shows `••••••••` and the plain value is visible.
  5. Edit `NS_URL`'s value; the new value shows.
  6. Delete `NS_SECRET` through the confirm dialog; the row is gone after the DELETE response.
- `turning a secret plain asks for a new value and sends nothing without one`: open Edit on a secret, switch Secret off, Save. An alert with the reveal text shows, and no PATCH was sent (collector registered before the click, checked after a bounded 2 s).
- `a repository's own variables and its defaults`:
  1. Create the namespace variable `NS_URL` through the API.
  2. On the tab, click the repository's switch button, add `REPO_ONLY`, and see it.
  3. Under "Also given by default to agents on <repo name>", `NS_URL` is unticked. Tick it, Save, and await the PUT. After a reload it is ticked.
- `a project's variables`: create a project in the namespace through the API. On `/${slug}/projects/${key}/settings?tab=agentEnv`, add `P_VAR`; after a reload it is listed.

`test/e2e/tests/admin/agent-env.spec.ts`, as the setup admin: on `/admin/agent-env`, add `ADMIN_E2E_<suffix>` (plain) to the default namespace, see it, delete it. A `finally` deletes it through the API.

- [ ] **Step 5: Run the gates**

Run: `loom job run -d "make test-web" --mem 4 -- nix develop -c make test-web`, then the two specs through `docs/claude/e2e-one-spec-docker.md`, under project `weaver-e2e-adevt562` with `--mem 4`. The admin spec uses `--project=admin --no-deps tests/admin/agent-env.spec.ts`.
Expected: PASS (eslint, Vitest including the i18n completeness suite, `tsc -b`, vite build; both specs).

- [ ] **Step 6: Commit**

```bash
git add web/src/api/agentEnvTypes.ts web/src/api/agentEnv.ts web/src/hooks/useAgentEnv.ts web/src/utils/agentEnv.ts web/src/utils/agentEnv.test.ts web/src/components/agentEnv web/src/pages/SystemAgentEnvPage.tsx web/src/pages/NamespaceSettingsPage.tsx web/src/pages/ProjectSettingsPage.tsx web/src/App.tsx web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/components/SystemSettingsSidebar.tsx web/src/utils/navigationCatalog.ts web/src/utils/navigationCatalog.test.ts web/src/i18n/*.json test/e2e/lib/api.ts test/e2e/tests/projects/agent-env-settings.spec.ts test/e2e/tests/admin/agent-env.spec.ts
git commit -m "[ADEVT-562] Agent environment tabs, the defaults checklist and the admin page"
```

---

### Task 8: The Start dialog's Environment section

**Files:**
- Modify: `web/src/api/agentSessions.ts` (`AgentLaunchOptions.env: AgentEnvOption[]`, `StartAgentInput.env?: string[]`), `web/src/utils/agentEnv.ts`, `web/src/utils/agentEnv.test.ts`, `web/src/components/agent/StartAgentModal.tsx`, the nine locale files
- Create: `test/e2e/tests/workitems/agent-env-start.spec.ts`

**Interfaces:**
- Consumes: Task 6's `env` in launch options and the start's `env`; Task 7's `AgentEnvOption` and E2E helpers; `setUpAgentItem` and `stubSessions` (`test/e2e/lib/loom.ts`).
- Produces: `agentEnvSelection(options: AgentEnvOption[], picks: string[] | null): string[]` (picks, or the defaults when null, kept in options' order and limited to names in options); `toggleAgentEnvPick(selection: string[], name: string, options: AgentEnvOption[]): string[]`.

Copy: the section legend is "Environment". Each row reads: a checkbox labelled with the name, then "Secret" when secret, then the owner text from Task 7.

- [ ] **Step 1: Write the failing unit tests** (`web/src/utils/agentEnv.test.ts`)

- `agentEnvSelection(opts, null)` returns the default names in options order.
- `agentEnvSelection(opts, ['Z','B'])` returns `['B']` when `Z` is not an option.
- `toggleAgentEnvPick(['B'], 'A', opts)` returns `['A','B']` in options order; toggling `'B'` returns `[]`.

- [ ] **Step 2: Write the failing E2E spec** (`test/e2e/tests/workitems/agent-env-start.spec.ts`)

`the Start dialog ticks the defaults, sends the picks, and the session key reads exactly them`:
1. Setup: `setUpAgentItem`. As admin, create the plain `REPO_URL_<s>` = `https://r.example/<s>` on the item's repository and `setAgentEnvDefaults(['PROJ_KEY_<s>'])`. As testUser, create the project's secret `PROJ_KEY_<s>` = `pk-<s>` and plain `PROJ_EXTRA_<s>` = `extra-<s>`.
2. Open Start agent. The "Environment" group shows `REPO_URL_<s>` checked, `PROJ_KEY_<s>` checked and `PROJ_EXTRA_<s>` unchecked.
3. Uncheck `PROJ_KEY_<s>`, check `PROJ_EXTRA_<s>`, and start. The start request's JSON `env` equals `['PROJ_EXTRA_<s>','REPO_URL_<s>']` in either order.
4. In the stub's created session: `mcp_servers.weaver.env.WEAVER_ENV_FILE === '.env'`. The prompt contains `PROJ_EXTRA_<s>` and `REPO_URL_<s>`, not `PROJ_KEY_<s>`, and none of the three values.
5. `GET /api/v1/user/agent-env` with the minted key gives 200, `variables` equal to `[{PROJ_EXTRA_<s>, extra-<s>}, {REPO_URL_<s>, https://r.example/<s>}]` and `missing` `[]`. The same route with testUser's token gives 404.
6. `finally`: delete the repository, which deletes its variables.

`a loom without launch options sends no env, and the session gets the repository's defaults`: use `setUpAgentItem` with `LOOM_LEGACY_WORKSPACE` and a repository variable `R_DEF_<s>`. After the launch-options response (awaited), the dialog shows no "Environment" group. The start request has no `env` key, and the session key reads `R_DEF_<s>`.

- [ ] **Step 3: Run them to see them fail**

Run: the Task 7 Vitest command on `src/utils/agentEnv.test.ts`, then the spec through the one-spec procedure (`--project=chromium --no-deps tests/workitems/agent-env-start.spec.ts`).
Expected: the unit tests fail (functions missing); the spec fails waiting for the "Environment" group.

- [ ] **Step 4: Implement**

- In `StartAgentModal`, hold `envPicks: { repo: string; names: string[] } | null`. The picks apply only while `envPicks.repo === selected`, so the ticks follow the repository.
- Render a `<fieldset>` with the legend "Environment" only when `launch.data?.env?.length`.
- Send `env: launch.data ? agentEnvSelection(launch.data.env ?? [], picks) : undefined`.

- [ ] **Step 5: Run the gates**

Run: `loom job run -d "make test-web" --mem 4 -- nix develop -c make test-web`, then `agent-env-start.spec.ts` and the existing `agent-session.spec.ts` through the one-spec procedure.
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/utils/agentEnv.ts web/src/utils/agentEnv.test.ts web/src/components/agent/StartAgentModal.tsx web/src/i18n/*.json test/e2e/tests/workitems/agent-env-start.spec.ts
git commit -m "[ADEVT-562] The Start dialog's Environment checklist"
```

---

### Task 9: Docs and the full gates

**Files:**
- Modify: `RELEASE_NOTES.md` (Unreleased → New Features), `docs/ARCHITECTURE.md` (a subsection under "Loom agent sessions", line 431, and a line in "MCP server", line 934), `mcp/CLAUDE.md`, and `README.md` only if it states the tool count

- [ ] **Step 1: Write the docs**

- **Release note** "Agent environment variables":
  - What owners can store and where to manage it (namespace, project and repository tabs; System Settings → Agent environment for the default namespace).
  - The Start dialog's picker and repository defaults.
  - The new routes (`…/agent-env`, `…/agent-env-defaults`, `GET /api/v1/user/agent-env`), the launch options' new `env` field and the start's optional `env`, noting that existing fields are unchanged.
  - The `write_env_file` tool.
  - **Redeploy `weaver-mcp` on the loom host**: an old binary writes no file.
- **ARCHITECTURE:**
  - Where values live (encrypted with the instance key), and how a session's names are fixed at start and resolved at each read.
  - That the session route accepts only the live session's key.
  - The `.env` block and the git rules.
- **`mcp/CLAUDE.md` rule:** "**Keep anything `main` runs before `server.ServeStdio` bounded by a context and non-fatal.** Claude waits for the server's initialize reply, so a hang or an exit there leaves the agent without its tools. **Enforced** for the env write by `TestWriteEnvAtStartup`; **Convention** for anything new."

- [ ] **Step 2: Run the full gates**

Run, one after the other:
1. `loom job run -d "make test" --mem 4 -- nix develop -c bash -c 'GOFLAGS=-p=2 make test'`
2. `loom job run -d "TestDB" --mem 3 -- nix develop -c make test-db`
3. `loom job run -d "e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`

Expected: all PASS (`make test` includes `lint-docs`).

- [ ] **Step 3: Commit**

```bash
git add RELEASE_NOTES.md docs/ARCHITECTURE.md mcp/CLAUDE.md
git commit -m "[ADEVT-562] Docs: agent environment variables, the weaver-mcp redeploy and the startup rule"
```
(Add `README.md` if Step 1 changed it.)
