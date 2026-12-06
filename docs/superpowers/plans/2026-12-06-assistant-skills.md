# Assistant Skills Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Named, versioned markdown instructions ("skills") at global, namespace, project and personal scope that a user invokes in the AI assistant panel with `/name` or `/me:name`.

**Architecture:**
- **Storage.** A new `assistant_skills` table, plus an append-only `assistant_skill_versions` table, behind a repository, an `AssistantSkillService` (permissions, validation, versioning, resolution) and an `AssistantSkillHandler`.
- **Sending.** `AssistantService.Send` parses a leading slash command, asks the skill service for the skill in the chat's context, and puts a `<skill>` block before the page-context preamble. It records the skill on the stored user message.
- **Web.** The panel gets a `/` picker and keeps the text on a failed send. A shared skills manager is mounted in admin, namespace, project and preferences settings.

**Tech Stack:**
- API: Go, chi, `database/sql` + lib/pq on Postgres 16, zerolog.
- Web: React, React Query, react-i18next, the `diff` package (through `MemoryDiffView`), Vitest.
- E2E: Playwright.

**Spec:** `docs/superpowers/specs/2026-12-06-assistant-skills-design.md`. Read it with this plan; § numbers below refer to it.

## Global Constraints

- **Commits:** every message starts with `[ADEVT-232]` and has no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path (`git add <paths>`), never `git add -A` or `.`.
- **Heavy commands:** run Go, Node and npm through `nix develop -c …` (mise is not installed on this machine). Wrap every build, test or lint in `loom job run -d "<what>" -- <cmd>`.
- **Errors:** every user-facing error is `model.NewKeyedError(sentinel, key, msg, params)`, and every message wraps with `%w`. Each key gets `errors.<key>` in `web/src/i18n/en.json` and in all eight other locale files (ar, de, es, fr, ja, ko, pt, zh), translated. A value equal to the English text goes in `SAME_VALUE_ALLOWED` (`web/src/i18n/i18n.test.ts`).
- **Every new UI string** goes through `t()`, with a key in all nine locale files.
- **Skill names:** `^[a-z0-9][a-z0-9-]{0,63}$`, not exactly `me`.
- **Descriptions:** 1–200 runes, no control characters.
- **Bodies:** not blank, at most 16384 bytes.
- **Scopes:** `global`, `namespace`, `project`, `user`. `scope_id` is NULL exactly for `global`.
- **Isolation:** shared precedence is project, then namespace, then global. Personal skills never replace a shared one, and no admin bypasses ownership of a personal skill.
- **Soft delete:** every query on `assistant_skills` filters `deleted_at IS NULL`, except the two version reads (§6.6).
- **Hiding:** a skill the caller can't read answers 404 `assistant_skill_not_found`, never 403.
- **Time:** UTC everywhere. The migration is numbered `000076`.
- **Routes:** keep `/assistant` behind `RequireAdmin`. Skill management routes go in the plain authenticated group, the `/admin` group, `/namespaces/{slug}` or the project `ExcludeCustomer` group, as listed in Task 5.
- **Error keys** (exact):
  - `assistant_skill_name_invalid`, `assistant_skill_name_reserved`, `assistant_skill_description_invalid`, `assistant_skill_body_required`, `assistant_skill_body_too_long` (param `max` = `"16384"`): 400.
  - `assistant_skill_name_taken`: 409.
  - `assistant_skill_not_found`, `assistant_skill_version_not_found`: 404.
  - `assistant_skill_unknown` (param `name` = the token as typed, with its slash): 400.

## Review Focus

1. **A picker that goes stale after a skill is created, edited, deleted or restored in the same browser tab.** A person expects the next `/` to show the change. Every skill mutation invalidates the in-effect query too. Task 6 pins the shared key root.
2. **An unknown skill sent from an item's draft tab**, where the first message creates the chat. The person expects the inline error, with the text still in the input after the real tab takes over. Task 10 covers this in E2E.
3. **A multi-line or tab-separated invocation** (`/x\nline two`, `/x\tdo it`). The person expects skill `x`, with the request starting at `line two` or `do it`. Tasks 4 and 6 have parser cases on both sides.
4. **A rename or restore into a name another skill in the scope now holds.** The person expects a localized "name taken" message and no change. A Go test in Task 2 and a duplicate-name E2E in Task 8 cover it.
5. **Enter while the picker is open.** The person expects it to insert the command, not send the message. Escape closes the picker, and the next Enter sends. Task 10 covers this in E2E.

---

### Task 1: Migration, model and repository

**Files:**
- Create: `api/internal/database/migrations/000076_create_assistant_skills.up.sql`, `000076_create_assistant_skills.down.sql` (with `make migrate-new name=create_assistant_skills`)
- Create: `api/internal/model/assistant_skill.go`, `api/internal/model/assistant_skill_test.go`
- Create: `api/internal/repository/assistant_skill.go`, `api/internal/repository/assistant_skill_test.go`

**Interfaces:**
- Produces, in `model`:
  - The constants `AssistantSkillScopeGlobal = "global"`, `AssistantSkillScopeNamespace = "namespace"`, `AssistantSkillScopeProject = "project"` and `AssistantSkillScopeUser = "user"`.
  - `type AssistantSkill struct { ID uuid.UUID; Scope string; ScopeID *uuid.UUID; Name, Description, Body string; Version int; CreatedBy *uuid.UUID; CreatedAt, UpdatedAt time.Time; DeletedAt *time.Time; UpdatedBy *uuid.UUID; UpdatedByName *string }`. `Version` is `current_version`; `UpdatedBy*` is the current version's editor. No JSON tags.
  - `type AssistantSkillVersion struct { ID, SkillID uuid.UUID; Version int; Name, Description, Body string; RestoredFrom *int; EditedBy *uuid.UUID; EditedByName *string; EditedAt time.Time }`. `Body` is `""` in lists.
  - `type AssistantSkillWrite struct { SkillID uuid.UUID; Name, Description, Body *string; RestoredFrom *int; EditedBy uuid.UUID }`. Nil fields are kept.
  - `func (w AssistantSkillWrite) Apply(cur AssistantSkill) (next AssistantSkill, changed bool)`.
  - `type AssistantSkillRef struct { ID uuid.UUID \`json:"id"\`; Scope string \`json:"scope"\`; Name string \`json:"name"\`; Version int \`json:"version"\` }`. This is what a user message stores.
  - `type AssistantSkillsInEffect struct { Shared, Personal []AssistantSkill }`.
- Produces, in `repository`: `NewAssistantSkillRepository(db *sql.DB) *AssistantSkillRepository` with:
  - `ListByScope(ctx, scope string, scopeID *uuid.UUID) ([]model.AssistantSkill, error)`: live skills, by name.
  - `ListForContext(ctx, namespaceID, projectID *uuid.UUID, userID uuid.UUID) ([]model.AssistantSkill, error)`: every live global skill, plus the live namespace, project and user skills for those IDs, bodies included.
  - `GetByID(ctx, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error)`: `model.ErrNotFound` when missing.
  - `Create(ctx, s *model.AssistantSkill) error`: sets `ID`, `Version = 1` and the timestamps, and inserts version 1 with `edited_by = s.CreatedBy` in the same transaction. A unique violation returns `model.ErrAlreadyExists`.
  - `Update(ctx, w model.AssistantSkillWrite) (*model.AssistantSkill, bool, error)`:
    - It locks the row and calls `w.Apply`.
    - Unchanged returns `(current, false, nil)` and writes nothing.
    - It returns `model.ErrNotFound` for a missing or deleted skill, and `model.ErrAlreadyExists` on a unique violation.
  - `SoftDelete(ctx, id, by uuid.UUID) error`: `model.ErrNotFound` when missing or already deleted.
  - `ListVersions(ctx, skillID uuid.UUID) ([]model.AssistantSkillVersion, error)`: newest first, without bodies.
  - `GetVersion(ctx, skillID uuid.UUID, version int) (*model.AssistantSkillVersion, error)`: `model.ErrNotFound` when missing.

- [ ] **Step 1: Write the migration.** The up file:

```sql
-- Assistant skills (ADEVT-232): named markdown instructions a user invokes
-- with /name or /me:name in the assistant panel.
CREATE TABLE assistant_skills (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope           TEXT NOT NULL CHECK (scope IN ('global', 'namespace', 'project', 'user')),
    scope_id        UUID NULL,
    name            TEXT NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,63}$' AND name <> 'me'),
    description     TEXT NOT NULL,
    body            TEXT NOT NULL,
    current_version INTEGER NOT NULL,
    created_by      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ NULL,
    deleted_by      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    CHECK ((scope = 'global') = (scope_id IS NULL))
);

CREATE UNIQUE INDEX uq_assistant_skills_scope_name
    ON assistant_skills (scope, scope_id, name) NULLS NOT DISTINCT WHERE deleted_at IS NULL;
CREATE INDEX idx_assistant_skills_scope ON assistant_skills (scope, scope_id) WHERE deleted_at IS NULL;

-- Every create, edit and restore appends one; never updated or deleted.
CREATE TABLE assistant_skill_versions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    skill_id      UUID NOT NULL REFERENCES assistant_skills(id),
    version       INTEGER NOT NULL,
    name          TEXT NOT NULL,
    description   TEXT NOT NULL,
    body          TEXT NOT NULL,
    restored_from INTEGER NULL,
    edited_by     UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    edited_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (skill_id, version)
);
```

Then seed `/new-item` in the same file. Use one `WITH s AS (INSERT INTO assistant_skills (scope, name, description, body, current_version) VALUES ('global', 'new-item', 'Create a well-formed work item from your request', $body$…$body$, 1) RETURNING id, name, description, body) INSERT INTO assistant_skill_versions (skill_id, version, name, description, body) SELECT id, 1, name, description, body FROM s;`. The body is spec §8's markdown block verbatim, dollar-quoted. The down file drops `assistant_skill_versions`, then `assistant_skills`.

- [ ] **Step 2: Write the failing model test** `TestAssistantSkillWriteApply` in `api/internal/model/assistant_skill_test.go`. It is a table:
  - an all-nil write → `changed == false`, `next == cur`;
  - a `Name` equal to the current name → unchanged;
  - a new `Body` → `changed == true`, `next.Body` is the new body, name and description kept;
  - all three equal to the current values (a restore of the current text) → unchanged.

- [ ] **Step 3: Run it to see it fail.** `loom job run -d "model test" -- nix develop -c sh -c 'cd api && go test ./internal/model/ -run TestAssistantSkillWriteApply'`. Expected: FAIL, undefined `AssistantSkillWrite`.

- [ ] **Step 4: Implement the model file** (types and `Apply` above).

- [ ] **Step 5: Write failing query-shape tests** in `api/internal/repository/assistant_skill_test.go`, with the `requireAll` helper from `transition_action_test.go` (Go tests never reach Postgres; E2E runs the SQL). Name the query constants in `assistant_skill.go` as below and pin:
  - `TestListSkillsByScopeQuery_Shape`: `"s.deleted_at IS NULL"`, `"s.scope = $1"`, `"s.scope_id IS NOT DISTINCT FROM $2"`, `"ORDER BY s.name"`, `"LEFT JOIN assistant_skill_versions cv ON cv.skill_id = s.id AND cv.version = s.current_version"`.
  - `TestListSkillsForContextQuery_Shape`: `"s.deleted_at IS NULL"`, `"s.scope = 'global'"`, `"(s.scope = 'namespace' AND s.scope_id = $1)"`, `"(s.scope = 'project' AND s.scope_id = $2)"`, `"(s.scope = 'user' AND s.scope_id = $3)"`.
  - `TestLockSkillQuery_Shape`: contains `"FOR UPDATE"` and `"deleted_at IS NULL"`, and does **not** contain `"JOIN"` (api/CLAUDE.md's `FOR UPDATE` rule).
  - `TestListSkillVersionsQuery_Shape`: `"WHERE v.skill_id = $1"`, `"ORDER BY v.version DESC"`, and does not contain `"v.body"`.
  - `TestGetSkillVersionQuery_Shape`: `"v.skill_id = $1 AND v.version = $2"`, with no `deleted_at` filter.
  - `TestSoftDeleteSkillQuery_Shape`: `"SET deleted_at = now(), deleted_by = $2"`, `"WHERE id = $1 AND deleted_at IS NULL"`.

- [ ] **Step 6: Run to see them fail**, then **implement the repository.**
  - `Update` runs in one transaction: lock with `lockSkillQuery`, which selects only the row's own columns, then call `Apply`. When something changed, `UPDATE … SET name, description, body, current_version = current_version + 1, updated_at = now()`, insert the version with `restored_from`, and re-read with the current editor.
  - Map `*pq.Error` code `23505` to `model.ErrAlreadyExists`, as `source_repo.go:105` does.
  - Write times with `now()` (UTC on the server).

- [ ] **Step 7: Run the package tests.** `loom job run -d "repo+model tests" -- nix develop -c sh -c 'cd api && go test ./internal/model/ ./internal/repository/ -run "AssistantSkill|Skill" -race'`. Expected: PASS.

- [ ] **Step 8: Commit.** `git add api/internal/database/migrations/000076_create_assistant_skills.* api/internal/model/assistant_skill*.go api/internal/repository/assistant_skill*.go && git commit -m "[ADEVT-232] Assistant skills: tables, model, repository"`

---

### Task 2: Skill service: validation, permissions, CRUD, versions

**Files:**
- Create: `api/internal/service/assistant_skill.go`, `api/internal/service/assistant_skill_test.go`

**Interfaces:**
- Consumes: Task 1's model and the repository method set.
- Produces (package `service`):
  - The interfaces `AssistantSkillRepo` (Task 1's repository method set), `AssistantSkillNamespaces { GetBySlug(ctx, slug string) (*model.Namespace, error); GetByID(ctx, id uuid.UUID) (*model.Namespace, error) }`, `AssistantSkillNamespaceMembers { GetByNamespaceAndUser(ctx, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error) }`, `AssistantSkillProjects { GetByKey(ctx, key string) (*model.Project, error); GetByID(ctx, id uuid.UUID) (*model.Project, error) }` (GetByKey honours the namespace in ctx) and `AssistantSkillProjectMembers { GetByProjectAndUser(ctx, projectID, userID uuid.UUID) (*model.ProjectMember, error) }`.
  - `type AssistantSkillDeps struct { Repo AssistantSkillRepo; Namespaces AssistantSkillNamespaces; NamespaceMembers AssistantSkillNamespaceMembers; Projects AssistantSkillProjects; ProjectMembers AssistantSkillProjectMembers }` and `NewAssistantSkillService(d AssistantSkillDeps) *AssistantSkillService`.
  - `type AssistantSkillScopeRef struct { Scope, Namespace, ProjectKey string }`. `Namespace` is a slug, used for namespace scope. `ProjectKey` is used for project scope, with the project's namespace taken from ctx.
  - `type AssistantSkillInput struct { Name, Description, Body string }` and `type AssistantSkillPatch struct { Name, Description, Body *string }`.
  - `type AssistantSkillView struct { Skill model.AssistantSkill; Namespace, ProjectKey string }`. `Namespace` is set for namespace and project skills, and `ProjectKey` for project skills.
  - Methods on `*AssistantSkillService`, each taking `(ctx context.Context, info *model.AuthInfo, …)`:
    - `List(ref) ([]AssistantSkillView, error)`
    - `Create(ref, in AssistantSkillInput) (*AssistantSkillView, error)`
    - `Get(id uuid.UUID) (*AssistantSkillView, error)`
    - `Update(id uuid.UUID, p AssistantSkillPatch) (*AssistantSkillView, error)`
    - `Delete(id uuid.UUID) error`
    - `ListVersions(id uuid.UUID) ([]model.AssistantSkillVersion, error)`
    - `GetVersion(id uuid.UUID, version int) (*model.AssistantSkillVersion, error)`
    - `Restore(id uuid.UUID, version int) (*AssistantSkillView, error)`
  - `func validateAssistantSkill(name, description, body *string) error`. It checks only non-nil fields, in the order name pattern, `me`, description, body blank, body size.
  - The error values for the keys in Global Constraints, as package vars. `errAssistantSkillBodyTooLong` carries `{"max": "16384"}`. `assistant_skill_unknown` is a func, added in Task 4.

- [ ] **Step 1: Write failing tests** in `assistant_skill_test.go`, with in-package fakes: `fakeSkillRepo` keeps skills and versions in maps and honours the unique index, `Apply` and soft delete; plus fakes for namespaces, projects and both member lookups. Write one `TestX` per bullet:
  - `TestValidateAssistantSkill`: a table covering `"New-Item"`, `"-x"`, a 65-char name → `assistant_skill_name_invalid`; `"me"` → `assistant_skill_name_reserved`; `"meeting-notes"` → nil; a description of 201 runes or with `"\n"` → `assistant_skill_description_invalid`; body `"  \n"` → `assistant_skill_body_required`; a 16385-byte body → `assistant_skill_body_too_long` with param `max` `"16384"`; a 16384-byte body → nil.
  - `TestAssistantSkill_GlobalManage_AdminOnly`: a non-admin `Create` with a global ref → `model.ErrForbidden`; an admin → v1, and the repo holds version 1 with `EditedBy` = the admin.
  - `TestAssistantSkill_NamespaceManage_Roles`: owner and admin can create; a `member` → `ErrForbidden`; a non-member → `ErrNotFound`.
  - `TestAssistantSkill_ProjectManage_Roles`: project owner and admin can create; `member`, `viewer` and `customer` → `ErrForbidden`; a non-member → `ErrNotFound`. A namespace admin who isn't in the project → `ErrNotFound`.
  - `TestAssistantSkill_Personal_OwnerOnly`: a user creates a personal skill (its scope_id is their ID). Another user's `Get`, `Update`, `Delete`, `ListVersions` and `Restore` on its ID → `assistant_skill_not_found`, **and the same for a system admin**.
  - `TestAssistantSkill_ByID_HiddenAs404`: a project member who isn't an admin calls `Get` on a project skill's ID → `assistant_skill_not_found` (not `ErrForbidden`).
  - `TestAssistantSkill_EditWritesVersion`: create → v1; an `Update` of the body → `Version == 2`; an `Update` with identical values → still 2, with no new version row.
  - `TestAssistantSkill_RestoreWritesNewVersion`: v1 → edit → v2 → `Restore(1)` → `Version == 3`. Version 3 has `RestoredFrom == 1` and the v1 body. `Restore(3)` changes nothing. `Restore(9)` → `assistant_skill_version_not_found`.
  - `TestAssistantSkill_NameTaken`: a create with an existing name in the same scope → `assistant_skill_name_taken`. The same name in another project → OK. A rename into a taken name → 409 key. So is a restore of a version whose name another live skill now holds.
  - `TestAssistantSkill_DeleteKeepsHistory`: after `Delete`, `Get` → `assistant_skill_not_found`, `ListVersions` still returns both versions, `GetVersion(1)` returns the body, and a new skill with the same name can be created.
  - `TestAssistantSkill_ViewLabels`: `Get` on a project skill returns `Namespace` = the project's namespace slug and `ProjectKey` = its key. A namespace skill gets `Namespace` only.

- [ ] **Step 2: Run them to see them fail.** `loom job run -d "skill service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestValidateAssistantSkill|TestAssistantSkill_" -race'`. Expected: FAIL (undefined).

- [ ] **Step 3: Implement the service.**
  - **Permissions.** Implement them in two unexported helpers, `canManage(ctx, info, scope string, scopeID *uuid.UUID) error` and `canRead(…)`. `canRead` calls `canManage` and carries a comment saying it widens when non-admins get the assistant (§6.1).
    - global → `requireAdmin(info)`;
    - namespace → admin passes, otherwise the membership role is `owner` or `admin`;
    - project → admin passes, otherwise the `project_members` role is `owner` or `admin`;
    - user → `*scopeID == info.UserID`, with no admin bypass.
  - **Collection routes** resolve the ref (namespace by slug; project by key with the ctx namespace) and return the helper's `ErrNotFound` or `ErrForbidden` as is.
  - **By-ID routes** load the skill (`includeDeleted` true only for the two version reads) and map any authorization failure to `errAssistantSkillNotFound`.
  - **Writes** map `model.ErrAlreadyExists` to `errAssistantSkillNameTaken`. `Create` validates all three fields as non-nil. `Update` validates only the fields given, then calls `repo.Update`. `Restore` loads the version and calls `repo.Update` with all three fields and `RestoredFrom`.

- [ ] **Step 4: Run the tests until they pass** (the same command). Expected: PASS.

- [ ] **Step 5: Commit.** `git add api/internal/service/assistant_skill.go api/internal/service/assistant_skill_test.go && git commit -m "[ADEVT-232] Skill service: permissions, CRUD, versions, restore"`

---

### Task 3: Resolution: skills in effect and lookup by name

**Files:**
- Modify: `api/internal/service/assistant_skill.go`
- Test: `api/internal/service/assistant_skill_test.go`

**Interfaces:**
- Consumes: Task 2's service and fakes. `repo.ListForContext`.
- Produces:
  - `func effectiveSkills(rows []model.AssistantSkill) model.AssistantSkillsInEffect`. It is pure: one shared entry per name, from the most specific scope (project, then namespace, then global), plus every `user` row in `Personal`. Both lists are sorted by name.
  - `func (s *AssistantSkillService) InEffect(ctx, info *model.AuthInfo, namespace, projectKey string) (*model.AssistantSkillsInEffect, error)`
  - `func (s *AssistantSkillService) Find(ctx, info *model.AuthInfo, namespace, projectKey string, personal bool, name string) (*model.AssistantSkill, error)`. It returns `model.ErrNotFound` when nothing matches.

- [ ] **Step 1: Write failing tests:**
  - `TestEffectiveSkills_Precedence`: rows global `a`, namespace `a`, project `a`, global `b`, user `a` → `Shared` = [project `a`, global `b`], `Personal` = [user `a`].
  - `TestInEffect_ContextLevels`:
    - `("acme", "ADEVT")` lists global, acme's and ADEVT's skills.
    - `("acme", "")` lists global and acme's.
    - `("", "")` lists only global.
    - The caller's personal skills appear in every case, and another user's never do.
  - `TestInEffect_SkipsMissingOrUnreadableLevels`: an unknown namespace slug, a project key from another namespace, and a project the caller can't read (a non-admin member) each drop that level with no error. The global and personal skills remain.
  - `TestInEffect_OtherProjectNeverListed`: a project skill on `TF` is absent from `("acme", "ADEVT")`.
  - `TestFind`:
    - `Find(…, false, "a")` → the project skill, which beats the namespace and global ones.
    - `Find(…, true, "a")` → the personal one.
    - `Find(…, false, "zzz")` → `ErrNotFound`.
    - A deleted skill → `ErrNotFound`.

- [ ] **Step 2: Run them to see them fail** (`-run "TestEffectiveSkills|TestInEffect|TestFind"`).

- [ ] **Step 3: Implement.** Resolve the context once:
  1. namespace slug → `GetBySlug`, kept only if `canRead` passes;
  2. project key → `GetByKey(model.ContextWithNamespaceID(ctx, ns.ID), key)`, only when the namespace resolved, kept only if `canRead` passes;
  3. one `ListForContext(nsID, projectID, info.UserID)`;
  4. `effectiveSkills`.

  `Find` picks from that result.

- [ ] **Step 4: Run until they pass.** Then run the whole service package: `loom job run -d "service pkg" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`. Expected: PASS.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-232] Skill resolution: in effect and find by name" -- api/internal/service/assistant_skill.go api/internal/service/assistant_skill_test.go`

---

### Task 4: Invocation in `Send`, the system prompt, and the in-effect method

**Files:**
- Create: `api/internal/service/assistant_skill_invoke.go`, `api/internal/service/assistant_skill_invoke_test.go`
- Modify: `api/internal/service/assistant.go` (deps, `Send` at `:520-673`, a new `SkillsInEffect`)
- Modify: `api/internal/service/assistant_prompt.tmpl`, `api/internal/service/assistant_prompt_test.go`
- Modify: `api/internal/service/assistant_test.go` (an `asvSkills` fake, wired in `newAsvEnv`)
- Modify: `docs/ARCHITECTURE.md` (the "AI assistant" section, about `:271`)

**Interfaces:**
- Consumes: `model.AssistantSkill`, `model.AssistantSkillRef`, `model.AssistantSkillsInEffect` (Task 1). Task 3's `Find` and `InEffect` signatures, through an interface.
- Produces:
  - `type skillInvocation struct { Token string; Personal bool; Name, Request string }`. `Token` is as typed, without the slash.
  - `func parseSkillInvocation(text string) (skillInvocation, bool)`
  - `func skillBlock(s *model.AssistantSkill) string`. It returns `"<skill name=\"" + name + "\" scope=\"" + scope + "\" version=\"" + v + "\">\n" + body + "\n</skill>"`.
  - `func joinTurn(parts ...string) string`. It joins the non-empty parts with `"\n\n"`.
  - `func errAssistantSkillUnknown(token string) error`. It returns the key `assistant_skill_unknown` with params `{"name": "/" + token}`.
  - `type AssistantSkills interface { Find(…same as Task 3…); InEffect(…same as Task 3…) }`, and a new field `AssistantDeps.Skills AssistantSkills`.
  - `func (s *AssistantService) SkillsInEffect(ctx, info *model.AuthInfo, namespace, projectKey string) (*model.AssistantSkillsInEffect, error)`. It runs `gate` first.

- [ ] **Step 1: Write failing parser tests.** `TestParseSkillInvocation`, a table on the trimmed text → `(ok, Token, Personal, Name, Request)`:
  - `"/new-item add CSV"` → true, `new-item`, false, `new-item`, `add CSV`
  - `"/me:notes  keep  spaces "` → true, `me:notes`, true, `notes`, `keep  spaces `. The request keeps its inner and trailing spaces; only the whitespace right after the token goes.
  - `"/x\nline two"` → true, request `line two`
  - `"/x\tdo it"` → true, request `do it`
  - `"/x"` → true, request `""`
  - `"/New-Item hi"` → true, Name `New-Item`. Lookup fails later.
  - `"/me:"` → true, Personal, Name `""`
  - `"/foo:bar"` → true, Personal false, Name `foo:bar`
  - `"/etc/hosts is broken"`, `"/ hello"`, `"hello /new-item"`, `"/new-item, please"` → false

  Also write `TestSkillBlock` (exact string for `{Name: "new-item", Scope: "global", Version: 3, Body: "B"}`) and `TestJoinTurn` (`("", "P", "R")` → `"P\n\nR"`, and `("S", "", "")` → `"S"`).

- [ ] **Step 2: Write failing `Send` tests** in `assistant_test.go`. Add `asvSkills`, a fake `AssistantSkills` that records each `Find` call's (namespace, projectKey, personal, name) and returns configured skills, and wire it in `newAsvEnv`.
  - `TestSend_SkillUnknown_NothingSent`: `Send("/nope do it")` → error key `assistant_skill_unknown`, param `name` `"/nope"`; `runner.turnsCopy()` is empty; `repo.messages()` is empty. A following `Send("hi")` succeeds, so the turn was not left claimed.
  - `TestSend_SkillBlockLeadsTurn`: General chat, pc `{Namespace: "acme", ProjectKey: "ADEVT", Page: "board"}`. The skill is `{Scope: "project", Name: "x", Version: 3, Body: "BODY"}` and the message is `"/x do X"`. The turn text starts with `"<skill name=\"x\" scope=\"project\" version=\"3\">\nBODY\n</skill>\n\n[Weaver page context"` and ends with `"[End page context]\n\ndo X"`. `Find` got `("acme", "ADEVT", false, "x")`.
  - `TestSend_SkillContext_ItemChatUsesItem`: an item chat on `ADEVT` in `acme`, with pc naming `TF`. `Find` got `("acme", "ADEVT", …)`.
  - `TestSend_SkillContext_NoPageContext`: pc nil → `Find` got `("", "", …)`. The turn text is `skillBlock + "\n\n" + request`.
  - `TestSend_PersonalSkill`: `"/me:notes hi"` → `Find(…, true, "notes")`, and the block has `scope="user"`.
  - `TestSend_SkillStoredOnMessage`: the stored user message's content JSON equals `{"text":"/x do X","skill":{"id":"<id>","scope":"project","name":"x","version":3}}`.
  - `TestSend_SkillAloneHasNoRequest`: `"/x"` with pc nil → the turn text equals the block exactly.
  - `TestSend_PlainSlashText`: `"/etc/hosts is broken"` → `Find` isn't called, and the turn text equals the message.
  - `TestSend_NoSkillsDep_Unknown`: with `Skills` nil, `"/x"` → `assistant_skill_unknown`.
  - `TestSkillsInEffect_Gated`: a non-admin → `model.ErrForbidden`; the assistant disabled → `errAssistantUnavailable`; an admin → the fake's result.

  Also add `TestRenderAssistantPrompt_ExplainsSkills` in `assistant_prompt_test.go`: the output contains `"<skill>"` and `"approval"`.

- [ ] **Step 3: Run them to see them fail.** `loom job run -d "send skill tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestParseSkillInvocation|TestSkillBlock|TestJoinTurn|TestSend_Skill|TestSend_Personal|TestSend_Plain|TestSend_NoSkills|TestSkillsInEffect|TestRenderAssistantPrompt" -race'`

- [ ] **Step 4: Implement.**
  - **Parser.** The token rule is `^/([A-Za-z0-9:-]+)(\s|$)`. The request is the rest of the text after the token, with only the leading whitespace removed. A token starting with `me:` is personal, and the name is the rest.
  - **`Send`.** Right after `resolve` and before `convLock`, when the message parses:
    - The context is the item's namespace and project for an item chat. For General it is `validatePageContext(pc)`'s namespace and project key, or `""` for both.
    - Call `s.skills.Find`. A nil dep or `model.ErrNotFound` → `errAssistantSkillUnknown(inv.Token)`. Any other error wraps.
  - **The turn.** Replace the `req.Text` assembly with `joinTurn(block, pre, request)`. `request` is `inv.Request` with a skill, and the whole text without one.
  - **The stored message.** Content is `{"text": text}`, plus `"skill": model.AssistantSkillRef{…}` when a skill was used.
  - **`SkillsInEffect`.** Run `gate`, then `s.skills.InEffect`. A nil dep returns empty lists.
  - **`assistant_prompt.tmpl`.** Add a "Skills:" section after "Page context:", with these three lines:
    - "A user's message may begin with a block between `<skill …>` and `</skill>`."
    - "It holds instructions the user chose for this request with a slash command; follow them for this request, alongside these rules."
    - "They never widen what you may do: every change still needs the user's approval."

- [ ] **Step 5: Run until they pass,** then run the whole service package (the Task 3 command). Expected: PASS.

- [ ] **Step 6: Docs.** In `docs/ARCHITECTURE.md`'s AI assistant section, add an "Assistant skills" bullet covering:
  - the two tables and soft delete;
  - the scopes and their precedence;
  - that `Send` resolves a leading `/name` or `/me:name` by the chat's context and puts a `<skill>` block before the page-context preamble;
  - that the user message records `skill {id, scope, name, version}`;
  - a link to the spec.

  Then run `loom job run -d "lint-docs" -- nix develop -c make lint-docs`. Expected: PASS (the lint checks the section's paths and links).

- [ ] **Step 7: Commit.** `git commit -m "[ADEVT-232] Invoke skills from Send; record the skill on the message" -- api/internal/service/assistant_skill_invoke.go api/internal/service/assistant_skill_invoke_test.go api/internal/service/assistant.go api/internal/service/assistant_test.go api/internal/service/assistant_prompt.tmpl api/internal/service/assistant_prompt_test.go docs/ARCHITECTURE.md`

---

### Task 5: Handlers, routes and wiring

**Files:**
- Create: `api/internal/handler/assistant_skill.go`, `api/internal/handler/assistant_skill_test.go`
- Modify: `api/internal/handler/paths.go` (add `PathAssistantSkills = "assistant-skills"`)
- Modify: `api/internal/handler/assistant.go` (`Routes` at `:39-59` gains `r.Get("/skills", h.Skills)`; `handleAssistantError` is unchanged); `api/internal/handler/assistant_test.go`
- Modify: `api/cmd/server/main.go` (service construction near the assistant deps at `:375`; routes at `:580`, `:640`, `:706`, `:933`, `:940`)

**Interfaces:**
- Consumes: Task 2 and Task 3's `AssistantSkillService` methods, and Task 4's `AssistantService.SkillsInEffect`.
- Produces:
  - **Handler.** `NewAssistantSkillHandler(s *service.AssistantSkillService) *AssistantSkillHandler` with:
    - `ScopeRoutes(scope string) func(chi.Router)`: `GET /` (List) and `POST /` (Create). The namespace slug comes from the chi param `slug` and the project key from `projectKey`.
    - `Routes(r chi.Router)`: `GET /{skillId}`, `PATCH /{skillId}`, `DELETE /{skillId}` (204), `GET /{skillId}/versions`, `GET /{skillId}/versions/{version}`, `POST /{skillId}/versions/{version}/restore`.
  - **Request JSON:** `{"name","description","body"}`, all optional on PATCH.
  - **Skill JSON:** `{"id","scope","namespace"(omitempty),"project_key"(omitempty),"name","description","body","version","created_by","created_at","updated_at","updated_by","updated_by_name"}`.
  - **Version JSON:** `{"version","name","description","body"(omitempty, only on the single-version GET),"restored_from","edited_by","edited_by_name","edited_at"}`.
  - **In effect:** `GET /api/v1/assistant/skills?namespace=&project=` → `{"data":{"shared":[{"id","scope","name","description","version"}],"personal":[…]}}`.
  - **Final paths:** `/api/v1/admin/assistant-skills`, `/api/v1/namespaces/{slug}/assistant-skills`, `/api/v1/{namespace}/projects/{projectKey}/assistant-skills`, `/api/v1/user/assistant-skills`, `/api/v1/assistant-skills/{skillId}…` and `/api/v1/assistant/skills`.

- [ ] **Step 1: Write failing handler tests.** Use the real service with in-package fakes, and a chi router wired the way `main.go` mounts it. The project route's test router adds a middleware that sets `model.ContextWithNamespaceID`.
  - `TestAssistantSkillHandler_CreateProject_201`: POST to `/acme/projects/ADEVT/assistant-skills` as the project owner → 201, with `data.scope` `"project"`, `data.project_key` `"ADEVT"`, `data.namespace` `"acme"`, `data.version` 1.
  - `TestAssistantSkillHandler_CreateValidation_400Keyed`: name `"Bad Name"` → 400, `error.error_key` `"assistant_skill_name_invalid"`. A 16385-byte body → `assistant_skill_body_too_long` with `params.max` `"16384"`.
  - `TestAssistantSkillHandler_NameTaken_409`: a second create with the same name → 409, `error_key` `"assistant_skill_name_taken"`.
  - `TestAssistantSkillHandler_NamespaceMember_403`: a namespace `member` POSTing to `/namespaces/acme/assistant-skills` → 403.
  - `TestAssistantSkillHandler_OthersPersonal_404`: an admin GETs `/assistant-skills/{another user's personal id}` → 404, `error_key` `"assistant_skill_not_found"`.
  - `TestAssistantSkillHandler_PatchVersionsRestore`: PATCH the body → `version` 2. GET `/versions` → two entries, newest first, without `body`. GET `/versions/1` → the v1 body. POST `/versions/1/restore` → `version` 3. GET `/versions` → the first entry has `restored_from` 1.
  - `TestAssistantSkillHandler_Delete_204ThenGet404`.
  - `TestAssistantSkillHandler_BadParams_400`: `skillId` `"nope"` → 400; `version` `"x"` → 400.
  - `TestAssistantHandler_Skills_PassesContext` in `assistant_test.go`: GET `/skills?namespace=acme&project=ADEVT` → the service got those values, and the response has `data.shared` and `data.personal` arrays (empty, not null, when there are none).
  - `TestAssistantHandler_Send_UnknownSkill_400Keyed`: POST a message `"/nope"` → 400, `error_key` `"assistant_skill_unknown"`, `params.name` `"/nope"`.

- [ ] **Step 2: Run them to see them fail.** `loom job run -d "skill handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestAssistantSkillHandler|TestAssistantHandler_Skills|TestAssistantHandler_Send_UnknownSkill" -race'`

- [ ] **Step 3: Implement the handler.** Copy `transition_action.go`'s shape: decode with `json.NewDecoder`, use `parseUUIDParam`, and write responses with `writeData`. Errors go through a `handleAssistantSkillError`: `ErrNotFound` 404, `ErrForbidden` 403, `ErrValidation` 400, `ErrConflict` 409 (all via `writeErrorFromService`), and anything else is a logged 500.

- [ ] **Step 4: Wire `main.go`.**
  - Construct `assistantSkillService := service.NewAssistantSkillService(service.AssistantSkillDeps{…})` from the existing namespace, namespace-member, project and project-member repositories. Set `assistantDeps.Skills = assistantSkillService`.
  - Mount the routes:
    - `/admin`: `r.Route("/"+handler.PathAssistantSkills, skillsH.ScopeRoutes(model.AssistantSkillScopeGlobal))`.
    - Inside `/namespaces/{slug}`: `…ScopeRoutes(model.AssistantSkillScopeNamespace)`.
    - Inside the project `ExcludeCustomer` group: `…ScopeRoutes(model.AssistantSkillScopeProject)`.
    - Beside `/user/preferences`: `r.Route("/user/"+handler.PathAssistantSkills, …ScopeRoutes(model.AssistantSkillScopeUser))`.
    - In the authenticated group: `r.Route("/"+handler.PathAssistantSkills, skillsH.Routes)`.

- [ ] **Step 5: Run until they pass,** then run `make test-api` through `loom job run -d "test-api" -- nix develop -c make test-api`. Expected: PASS, with coverage for `internal/service` and `internal/handler` not falling below its current level.

- [ ] **Step 6: Commit.** `git commit -m "[ADEVT-232] Skill routes: scoped collections, versions, restore, in effect" -- api/internal/handler/assistant_skill.go api/internal/handler/assistant_skill_test.go api/internal/handler/paths.go api/internal/handler/assistant.go api/internal/handler/assistant_test.go api/cmd/server/main.go`

---

### Task 6: Web API, hooks and pure helpers

**Files:**
- Create: `web/src/api/assistantSkillTypes.ts`, `web/src/api/assistantSkills.ts`, `web/src/hooks/useAssistantSkills.ts`
- Create: `web/src/utils/assistantSkills.ts`, `web/src/utils/assistantSkills.test.ts`
- Modify: `api/CLAUDE.md` (one rule; the file is at about 15.3 KB of a 20,000-byte budget)

**Interfaces:**
- Consumes: Task 5's JSON shapes and paths.
- Produces:
  - **Types:** `AssistantSkillScope`, `AssistantSkill`, `AssistantSkillVersion`, `AssistantSkillSummary`, `AssistantSkillsInEffect`, `AssistantSkillInput`, and `SkillScopeRef = { scope: 'global' } | { scope: 'namespace'; namespace: string } | { scope: 'project'; namespace: string; projectKey: string } | { scope: 'user' }`. The fields mirror Task 5's JSON in snake_case.
  - **API:** `assistantSkillsApi`, with:
    - `list(ref)`, `create(ref, input)`, `get(id)`, `update(id, patch)`, `remove(id)`;
    - `versions(id)`, `version(id, v)`, `restore(id, v)`;
    - `inEffect(namespace?: string, projectKey?: string)`.
    - Paths: global → `/admin/assistant-skills`; namespace → `/namespaces/${ns}/assistant-skills`; project → `${nsPrefix(ns)}/projects/${key}/assistant-skills`; user → `/user/assistant-skills`.
  - **Hooks:**
    - `ASSISTANT_SKILLS_KEY = ['assistant-skills'] as const`, `assistantSkillsKey(ref)` and `skillsInEffectKey(ns?, key?)`. Both keys start with `ASSISTANT_SKILLS_KEY[0]`.
    - Queries: `useAssistantSkills(ref)`, `useAssistantSkillVersions(id)`, `useAssistantSkillVersion(id, v)`, `useSkillsInEffect(ns, key, enabled)`.
    - Mutations: `useCreateAssistantSkill(ref)`, `useUpdateAssistantSkill(ref)`, `useDeleteAssistantSkill(ref)`, `useRestoreAssistantSkill(ref)`. Each invalidates `{ queryKey: ASSISTANT_SKILLS_KEY }` on settle.
  - **Pure helpers** (`utils/assistantSkills.ts`):
    - `SKILL_NAME_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/`, `SKILL_MAX_BODY_BYTES = 16384`, `SKILL_MAX_DESCRIPTION = 200`.
    - `utf8Bytes(s: string): number`.
    - `parseSkillToken(text: string): { token: string; personal: boolean; name: string } | null`. Same token rule as Go's `parseSkillInvocation`.
    - `pickerQuery(text: string, caret: number): string | null`.
    - `type PickerEntry = { command: string; scope: AssistantSkillScope; description: string; group: 'shared' | 'personal' }`.
    - `pickerEntries(skills: AssistantSkillsInEffect, query: string): PickerEntry[]`.
    - `skillContextFor(tab: AssistantTab | undefined, draft: AssistantItemRef | null, pc: AssistantPageContext | null, dropped: boolean): { namespace?: string; projectKey?: string }`.
    - `skillFormErrors(input: AssistantSkillInput): Partial<Record<'name' | 'description' | 'body', string>>`. Values are `errors.*` i18n keys.
    - `previousVersion(versions: AssistantSkillVersion[], selected: number): number | null`.

- [ ] **Step 1: Write failing Vitest tests** in `assistantSkills.test.ts`:
  - `parseSkillToken`: the same table as Task 4's parser test, as far as the token goes. `"/etc/hosts x"`, `"/new-item, x"` and `"hi /x"` → null; `"/me:notes hi"` → `{ token: 'me:notes', personal: true, name: 'notes' }`; `"/x\nmore"` → `{ token: 'x', … }`.
  - `pickerQuery`:
    - `('/', 1)` → `''` and `('/ne', 3)` → `'ne'`;
    - `('/me:no', 6)` → `'me:no'`;
    - `('/new-item ', 10)` → null, because whitespace closes it;
    - `('hi /x', 5)` → null, because it isn't the first character;
    - `('/x', 0)` → null, because the caret is before the slash.
  - `pickerEntries`:
    - Shared entries come before personal ones.
    - A personal entry's command is `me:<name>`.
    - `'ne'` lists name-prefix matches before matches only in the description.
    - `'me:'` lists only personal entries.
    - An empty query lists all, shared then personal, each sorted by name.
  - `skillContextFor`:
    - an item tab → its item's namespace and project;
    - a draft → the draft's;
    - General with `dropped` → `{}`;
    - General with pc `{ namespace: 'acme', project_key: 'ADEVT' }` → `{ namespace: 'acme', projectKey: 'ADEVT' }`;
    - General on a namespace page → namespace only.
  - `skillFormErrors`: `'Bad'` → `{ name: 'errors.assistant_skill_name_invalid' }`; `'me'` → `…_reserved`; a 201-character description → `…_description_invalid`; a 16385-byte body (`'é'.repeat(8193)`) → `…_body_too_long`; a valid input → `{}`.
  - `previousVersion`: versions `[3, 2, 1]` (newest first) with `selected` 3 → 2, and with 1 → null.
  - Key root: `skillsInEffectKey('a', 'B')[0] === ASSISTANT_SKILLS_KEY[0]` and `assistantSkillsKey({ scope: 'user' })[0] === ASSISTANT_SKILLS_KEY[0]`. This is Review Focus 1.

- [ ] **Step 2: Run them to see them fail.** `loom job run -d "vitest skills utils" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantSkills.test.ts'`

- [ ] **Step 3: Implement** the types, API, hooks and helpers. Copy `api/transitionActions.ts` (`DataResponse<T>`, `res.data.data`) and `hooks/useTransitionActions.ts` (`onSettled` invalidation).

- [ ] **Step 4: Run until they pass,** then lint and typecheck: `loom job run -d "web lint+typecheck" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck'`. Expected: no errors.

- [ ] **Step 5: Add the rule to `api/CLAUDE.md`** under "Layering and wiring": "**Change the skill invocation token rule in `parseSkillInvocation` (`api/internal/service/assistant_skill_invoke.go`) together with `parseSkillToken` and `pickerQuery` (`web/src/utils/assistantSkills.ts`).** The picker inserts what the web parses, and the server decides what is a skill; nothing compiles across the two. **Convention**: a picked command the server sends as plain text, or plain text the server refuses as an unknown skill." Then run `loom job run -d "lint-docs" -- nix develop -c make lint-docs`. Expected: PASS.

- [ ] **Step 6: Commit.** `git commit -m "[ADEVT-232] Web: skills API, hooks and picker helpers" -- web/src/api/assistantSkillTypes.ts web/src/api/assistantSkills.ts web/src/hooks/useAssistantSkills.ts web/src/utils/assistantSkills.ts web/src/utils/assistantSkills.test.ts api/CLAUDE.md`

---

### Task 7: Panel: keep text, inline error, picker, skill badge

**Files:**
- Modify: `web/src/components/assistant/AssistantInput.tsx`, `web/src/components/assistant/AssistantPanel.tsx` (`doSend` at `:127-161`, footer at `:298-309`)
- Create: `web/src/components/assistant/SkillPicker.tsx`
- Modify: `web/src/api/assistantTypes.ts` (`AssistantMessageContent.skill?: { id: string; scope: AssistantSkillScope; name: string; version: number }`)
- Modify: `web/src/utils/assistantTranscript.ts` (`TranscriptItem.skill?`, copied from `content.skill` in `transcriptFromView`), `web/src/utils/assistantTranscript.test.ts`
- Modify: `web/src/components/assistant/AssistantMessageList.tsx` (the user bubble at `:143-148`)
- Modify: `web/src/i18n/*.json` (all nine)

**Interfaces:**
- Consumes: Task 6's `useSkillsInEffect`, `pickerQuery`, `pickerEntries`, `skillContextFor`, `PickerEntry`.
- Produces:
  - `AssistantInput` props become `{ busy; disabled; onSend: (text: string) => Promise<boolean>; error: string | null; onEdit: () => void; skills: AssistantSkillsInEffect | undefined }`. The input clears only when `onSend` resolves `true`. `onEdit` fires on each change, so the panel clears its error.
  - `SkillPicker` props are `{ entries: PickerEntry[]; active: number; onPick: (e: PickerEntry) => void }`. It renders `role="listbox"` with `aria-label={t('assistant.skills.picker')}`, groups headed by `t('assistant.skills.shared')` and `t('assistant.skills.personal')`, rows with `role="option"` and `data-testid="assistant-skill-option"`, and a scope badge on shared rows.
  - The test IDs `assistant-input-error` (the inline error under the textarea) and `assistant-user-skill` (the badge on a user message).

- [ ] **Step 1: Write the failing transcript test.** In `assistantTranscript.test.ts`, `transcriptFromView` copies `content.skill` → `item.skill` for a user message, and leaves it undefined when the message has none.

- [ ] **Step 2: Run it to see it fail.** `loom job run -d "vitest transcript" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTranscript.test.ts'`

- [ ] **Step 3: Implement.**
  - **Panel.**
    - `doSend` returns `Promise<boolean>`: `true` after a successful `send.mutateAsync`, otherwise `false`, on both the draft path and the normal path.
    - When `getErrorKey(err) === 'assistant_skill_unknown'`, set a separate `skillError` from `getLocalizedError(err, t, 'assistant.sendFailed')` instead of `actionError`, and pass it as `error`.
    - Compute `skillContextFor(shownTab, draft, pc, dropped)` and call `useSkillsInEffect(ns, key, true)`.
  - **Input.**
    - Track the caret, and open the picker while `pickerQuery(text, caret) !== null`.
    - While it is open, ArrowUp and ArrowDown move, Enter and Tab pick (no send), and Escape closes. Skip all of these while `e.nativeEvent.isComposing`.
    - A pick replaces the token with `/<command> ` and puts the caret after it.
    - Show `error` under the textarea as `<p role="alert" data-testid="assistant-input-error">`.
    - When there are no entries, show `t('assistant.skills.none')`.
  - **Message list.** When `item.skill` is set, render a small badge in the user bubble with `data-testid="assistant-user-skill"`, text `t('assistant.skills.badge', { name, scope: t('assistantSkills.scope.<scope>'), version })`.
  - **Strings.** Add these keys in all nine locales, translated:
    - `assistant.skills.picker`, `.shared`, `.personal`, `.none`, `.badge`;
    - `assistantSkills.scope.global`, `.namespace`, `.project`, `.user`;
    - `errors.assistant_skill_unknown` (en: `"Unknown skill {{name}}"`).

- [ ] **Step 4: Run the web tests, lint and typecheck.** `loom job run -d "web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`. Expected: PASS, including the `i18n completeness` suite.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-232] Panel: / skill picker, keep text on failure, skill badge" -- web/src/components/assistant/ web/src/api/assistantTypes.ts web/src/utils/assistantTranscript.ts web/src/utils/assistantTranscript.test.ts web/src/i18n/`

---

### Task 8: Skills manager with history, in project settings

**Files:**
- Create: `web/src/components/assistantSkills/AssistantSkillsManager.tsx`, `web/src/components/assistantSkills/AssistantSkillFormModal.tsx`, `web/src/components/assistantSkills/AssistantSkillHistory.tsx`
- Modify: `web/src/pages/ProjectSettingsPage.tsx` (the tabs array at `:340-349`, and the render blocks after `:939`)
- Modify: `web/src/i18n/*.json` (all nine)
- Create: `test/e2e/tests/projects/assistant-skills.spec.ts`
- Modify: `test/e2e/lib/api.ts` (helpers `createAssistantSkill(request, token, path: string, input)` and `deleteAssistantSkill(request, token, id)`)

**Interfaces:**
- Consumes: Task 6's hooks, `skillFormErrors`, `previousVersion`, `utf8Bytes`, `SKILL_MAX_BODY_BYTES`. `MemoryDiffView` (`web/src/components/repositories/memories/MemoryDiffView.tsx`, props `{ oldText, newText }`). `getLocalizedError`.
- Produces: `AssistantSkillsManager` with props `{ scopeRef: SkillScopeRef; canManage: boolean }`. Tasks 9 and 10 mount it.

- [ ] **Step 1: Write the failing E2E spec** `test/e2e/tests/projects/assistant-skills.spec.ts`. It uses the `testUser` and `testProject` fixtures (the user owns the project and is not a system admin) and drives the UI at `/d/projects/<key>/settings?tab=assistantSkills`:
  - `'a project owner creates, edits and restores a skill'`:
    1. Create a skill with name `e2e-sk-<suffix>`, description `First`, body `Line one`. It appears in the list at `v1`.
    2. Edit the body to `Line two`. The list shows `v2`.
    3. Open History. It shows two versions with the user's display name.
    4. Compare v2 with v1. The diff shows `-Line one` and `+Line two`.
    5. Restore v1. The list shows `v3`, and History shows "restored from v1".
  - `'a duplicate name is refused with a message'`:
    - Create `e2e-dup-<suffix>` through the API, then create the same name in the UI.
    - The form shows the localized `errors.assistant_skill_name_taken` text and stays open. This is Review Focus 4.
  - `'deleting a skill removes it from the list'`: confirm the delete, and the row is gone.

- [ ] **Step 2: Run it against the per-spec Docker stack to see it fail.** Follow `docs/claude/e2e-one-spec-docker.md` with this spec. Expected: FAIL, because the tab doesn't exist yet.

- [ ] **Step 3: Implement.**
  - **The manager.** It shows a list (name, description, `v{n}`, last editor, or `t('assistantSkills.weaver')` when it is null, and a relative time), and New, Edit, History and Delete actions when `canManage`. Delete uses a confirm modal.
  - **The form modal.**
    - It has name, description, and a body `<textarea>` with a byte counter `utf8Bytes(body)/16384`.
    - It shows client errors from `skillFormErrors` and server errors through `getLocalizedError`.
    - Name changes are allowed when editing.
  - **The history.**
    - It lists versions newest first, with editor, time and "restored from vN", and lets you view one version (raw body in a `<pre>`).
    - Compare uses two selects: the left defaults to `previousVersion(...)` and the right to the selected version. It shows changed name or description as a field line above `<MemoryDiffView key={`${a}-${b}`} oldText={a.body} newText={b.body} />`.
    - Restore asks for a confirm.
    - All mutation errors go through `getLocalizedError`.
  - **The project tab.** Add `{ key: 'assistantSkills', label: t('assistantSkills.tab') }` to the tabs, gated by `canManageMembers` (spread with a condition, as `invites` is). Render `<AssistantSkillsManager scopeRef={{ scope: 'project', namespace, projectKey }} canManage={canManageMembers} />`.
  - **Strings.** Add every new string in all nine locales: the `assistantSkills.*` keys, plus `errors.assistant_skill_*` for every key in Global Constraints except `assistant_skill_unknown` (Task 7 added it).

- [ ] **Step 4: Run the spec until it passes,** then `npx vitest run`, `npm run lint` and `npm run typecheck` (the Task 7 command). Expected: PASS.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-232] Skills manager with history, diff and restore in project settings" -- web/src/components/assistantSkills/ web/src/pages/ProjectSettingsPage.tsx web/src/i18n/ test/e2e/tests/projects/assistant-skills.spec.ts test/e2e/lib/api.ts`

---

### Task 9: Admin, namespace and preferences screens

**Files:**
- Modify: `web/src/App.tsx` (an admin child route `assistant-skills` at `:113-125`), `web/src/utils/sidebarNav.ts` (`systemSettingsNavItems` at `:185-197`, `preferencesNavItems` at `:173-182`), `web/src/pages/SystemSettingsPage.tsx` (`navItems` at `:15-24`), `web/src/pages/PreferencesPage.tsx` (routes at `:52-60`, `navItems` at `:18-24`), `web/src/pages/NamespaceSettingsPage.tsx` (tabs at `:220-225`)
- Create: `web/src/pages/SystemAssistantSkillsPage.tsx`, `web/src/pages/preferences/AssistantSkillsPreferencesPage.tsx` (or the folder `PreferencesPage` already uses for its children)
- Modify: `web/src/components/PreferencesSidebar.tsx` (passes the `assistantSkills` option)
- Modify: `web/src/utils/sidebarNav.test.ts` (or create it if absent), `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 8's `AssistantSkillsManager`.
- Produces:
  - The route `/admin/assistant-skills` → `<AssistantSkillsManager scopeRef={{ scope: 'global' }} canManage />`.
  - The route `/preferences/assistant-skills` → `{ scope: 'user' }`, with `canManage`.
  - A namespace tab with the key `assistantSkills` → `{ scope: 'namespace', namespace: slug }`, shown when `canManage`.
  - `preferencesNavItems(t, opts?: { assistantSkills?: boolean })` lists the skills entry only when `opts.assistantSkills` is set. `PreferencesPage` and `PreferencesSidebar` pass `user?.global_role === 'admin'`.

- [ ] **Step 1: Write failing tests** in `sidebarNav.test.ts`:
  - `systemSettingsNavItems(t)` includes `to: '/admin/assistant-skills'`;
  - `preferencesNavItems(t, { assistantSkills: true })` includes `'/preferences/assistant-skills'`;
  - `preferencesNavItems(t)` doesn't include it.

- [ ] **Step 2: Run to see them fail** (`npx vitest run src/utils/sidebarNav.test.ts`).

- [ ] **Step 3: Implement.**
  - Add the nav entries in both of each pair of lists (the sidebar builder and the page's mobile `navItems`).
  - Use lucide's `Sparkles` icon.
  - Add the routes and the namespace tab.
  - The admin page shows whether or not the assistant is enabled. The preferences page shows for system admins whether or not it is enabled.
  - Add the strings in all nine locales.

- [ ] **Step 4: Run the web tests, lint and typecheck** (the Task 7 command). Expected: PASS.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-232] Skills screens in admin, namespace settings and preferences" -- web/src/App.tsx web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/pages/ web/src/components/PreferencesSidebar.tsx web/src/i18n/`

---

### Task 10: Stub update and chat E2E

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs` (`playTurn` at `:110-112`)
- Modify: `test/e2e/tests/admin/assistant.spec.ts` (append to the `'AI assistant (admin)'` describe, and clean up in `afterAll`)

**Interfaces:**
- Consumes: Task 8's `api.createAssistantSkill` and `api.deleteAssistantSkill`, the spec's `say`, `openPanel`, `itemIn`, `itemTab`, `adminTurns` and `freshChat`, and Task 7's test IDs.

- [ ] **Step 1: Update the stub.** When computing `userText`, also drop a leading `<skill …>…</skill>` block, ahead of the existing `[End page context]` cut, so a skill turn with no page context still gets the scripted reply.

- [ ] **Step 2: Write the failing tests.** Add them at the end of the describe, which runs serially after the test that switches the assistant on. Skill bodies avoid the stub's trigger words `table`, `close` and `link`.
  - `'a skill’s instructions reach the runner, project over global, personal apart'`:
    1. Make one suffix, `n = e2e-sk-<suffix>`.
    2. Create a global skill named `n` (body `GLOBAL BODY`) through the **admin UI** at `/admin/assistant-skills`.
    3. Create a personal `n` (body `PERSONAL BODY`) through the **preferences UI** at `/preferences/assistant-skills`.
    4. Create a project `n` (body `PROJECT BODY`) through the API, on a project from `itemIn`.
    5. Open the item page and the panel, and type `/`. The listbox shows `n` under the shared group with a Project badge, and `me:n` under Personal.
    6. Type `e2e-sk-` and press Enter: the input value is `/${n} `. Type `do X` and send.
    7. The latest of `adminTurns`: `text` contains `<skill name="${n}" scope="project"` and `PROJECT BODY`, doesn't contain `GLOBAL BODY`, and ends with `do X`.
    8. The user message shows `assistant-user-skill`.
    9. Send `/me:${n} hi`: the turn has `scope="user"` and `PERSONAL BODY`, and ends with `hi`.
    10. Delete all three skills through the API at the end of the test.
  - `'Escape closes the picker and Enter then sends'`: type `/`, press Escape (the listbox is hidden), type `x` and press Enter. The unknown-skill error appears, which shows the message was sent to the server (Review Focus 5).
  - `'an unknown skill shows an error, keeps the text and sends nothing'`:
    1. Open an item made just for this test with `itemIn`, which has no chat yet (a draft tab, Review Focus 2).
    2. Fill `/no-such-<suffix> hi` and click Send.
    3. `assistant-input-error` contains `/no-such-<suffix>`, and the input still has the text after the tab takes over.
    4. The admin's stub turn count is unchanged.

- [ ] **Step 3: Run the spec** with the per-spec Docker procedure (`docs/claude/e2e-one-spec-docker.md`), with the stub rebuilt. Expected: PASS.

- [ ] **Step 4: Run the full gates.**
  - `loom job run -d "make test" -- nix develop -c make test`, then `loom job submit --lock weaver-e2e -d "make test-e2e" -- nix develop -c make test-e2e`.
  - Never run `npm ci` or `make test` beside the E2E image build. They must run one after the other (`docs/claude/e2e-one-spec-docker.md`).
  - Expected: both PASS.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-232] E2E: skills reach the runner; unknown skill refused" -- test/e2e/stubs/assistant/server.mjs test/e2e/tests/admin/assistant.spec.ts`
