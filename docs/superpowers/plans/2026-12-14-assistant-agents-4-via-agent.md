# Assistant agents, item 4: "via <agent>". Implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mark what an assistant agent writes. A comment or an item change made with a key that an assistant conversation holds shows "via <agent>" on the item page and in `get_items`. The same calls made with a person's own key show nothing.

**Architecture:** `AuthService.ValidateAPIKey` is the only place a user key is validated. It asks `AssistantRepository.AgentByAPIKey` (one indexed query) which agent's chat holds the key, and sets `AuthInfo.ViaAgent`. Writers read the mark from `AuthInfo` alone. Comments store `via_agent_id` and read the agent's current key and name back through a join. Events get the key and name of the moment, put into their metadata by `eventActorFromAuthInfo`, which every event writer already calls. The portal's responses drop the mark.

**Tech Stack:** Go (chi, `database/sql` with lib/pq, zerolog) in `api/`; the `mcp/` Go module; React, i18next and Vitest in `web/`; Playwright against the stub runner in `test/e2e/`.

**Spec:** `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`, section 7. **Epic plan:** `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md`, "Item 4" and "The names the items share". This plan keeps the epic plan's names: `AuthInfo.ViaAgent *AssistantAgentRef`, `AgentByAPIKey(ctx, keyID uuid.UUID) (*model.AssistantAgentRef, error)`, `Comment.ViaAgentID` / `Comment.ViaAgent`, and the comment's `via_agent: {key, name}`.

## Global Constraints

- **The mark comes only from the key.** A request is an agent's when its `wvk_` key is the `api_key_id` of an `assistant_conversations` row; the agent is that row's `agent_id`. Nothing in a request body, and nothing the model says, can set or clear it. JWTs and system keys (`wvks_`) never carry it.
- **References use the agent's row id.** `comments.via_agent_id` points at `assistant_agents(id)`. Responses show the agent's *current* key and name, so a rename shows on old comments, and a soft-deleted agent's name still shows. Events store the key and name *at the time* in their metadata, as `via_agent_key` and `via_agent_name`.
- **Not marked:** the portal's comment and event responses (a customer sees the author only), anything written with `portalElevatedInfo` (`api/internal/handler/portal.go`), a run's failure note (written with an `AuthInfo` the run service builds), and anything written before this change. Editing a comment never changes its mark.
- **The Assistant is marked like any agent** ("via Assistant").
- **The lookup runs on every request a user key authenticates.** It is one indexed query, and its failure never fails the request: log a warning through `log.Ctx(ctx)` and carry no mark.
- **Migration** `000101_via_agent` (the next free number on this branch). If another branch takes `000101` first, renumber when merging.
- **Additive API.** `via_agent` is a new optional response field. No request shape changes.
- **Toolchain on this machine:** `mise` is not installed. Run Go, make and npm through `nix develop -c …` from the worktree root.
- **Heavy commands go through loom's queue, in the foreground, with an explicit `--mem`.** Go package tests: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -race'`. DB tests: `loom job run -d "test-db" --mem 3 -- nix develop -c make test-db`. MCP: `loom job run -d "test-mcp" --mem 3 -- nix develop -c make test-mcp`. Web: `loom job run -d "web checks" --mem 4 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. E2E: `--lock weaver-e2e --mem 4`, with `--workers=2` (guide: `docs/claude/e2e-one-spec-docker.md`). Formatters (`gofmt`), `git` and searches run directly.
- **New and changed SQL** goes through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).
- **Commits:** prefix `[ADEVT-918]`, stage by path (`git add <paths>`, never `-a`, `-A` or `.`). **No `Co-Authored-By` trailer**: it is a repo rule, and the commit-msg hook that rejects one is not installed in loom worktrees.
- **Edit only under this worktree:** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-918-agents-mark-what-a_18f120344fde0d09`. Never the main checkout.
- **Budgets:** `api/CLAUDE.md` and `web/CLAUDE.md` have no room: don't add to them. New rules go in `docs/claude/assistant-agents.md` (Task 7).
- **Every UI string is in all nine locale files** (`en ar de es fr ja ko pt zh`); the `i18n completeness` suite checks it.
- **Tests at the entry point:** a behaviour a request can trigger gets a handler test that sends the request through `middleware.Auth`. Each Go package stays at 80% coverage or better.
- If an existing test breaks because of a task's change, update its assertions, keeping what it checks, and say which in the task's report.

## Review Focus

1. **A key no agent's chat holds.** A person's own key, a loom session's key (to the lookup, just another user key) and a JWT write comments and events with no mark. A system key never reaches the lookup. A chat key whose row was deleted (the chat closed or reset, so revoked) answers 401. Task 3, `TestCreateComment_PersonalKeyCarriesNoMark` and `TestCreateComment_RevokedChatKeyIsRefused`; Task 2, `TestValidateSystemAPIKey_NeverLooksUpAnAgent`.
2. **A body that claims a mark.** `via_agent`, `via_agent_id`, `via_agent_key` and `via_agent_name` in a comment POST or an item PATCH sent with a person's key change nothing. Task 3, `TestCreateComment_BodyCannotSetTheMark`; Task 4, `TestUpdateItem_BodyCannotSetTheMark`.
3. **The lookup failing** (the database errors) authenticates the request anyway, unmarked, and logs. Task 2, `TestValidateAPIKey_AgentLookupFailureCarriesNoMark`.
4. **A renamed or deleted agent.** An old comment shows the agent's new name, and a soft-deleted agent's name still shows. An event keeps the name it was written with. Task 1, `TestDB_ViaAgent_KeysAndComments`.
5. **A portal customer** reading a ticket that an agent commented on or changed sees no mark in the portal's comment or event responses. Task 3, `TestPortalHandler_AddComment_CarriesNoMark`; Task 4, `TestToPortalEventResponse_DropsTheAgentMark`.

---

## File map

| File | Responsibility | Task |
|---|---|---|
| `api/internal/database/migrations/000101_via_agent.{up,down}.sql`, `api/internal/database/via_agent_migration_test.go` | `comments.via_agent_id`; index on `assistant_conversations (api_key_id)` | 1 |
| `api/internal/model/auth.go`, `api/internal/model/comment.go` | `AuthInfo.ViaAgent`; `Comment.ViaAgentID`, `Comment.ViaAgent` | 1 |
| `api/internal/repository/assistant.go` (+ `assistant_test.go`) | `AgentByAPIKey` | 1 |
| `api/internal/repository/comment.go` (+ `comment_test.go`), `api/internal/repository/via_agent_db_test.go` | store and read the mark | 1 |
| `api/internal/service/auth.go` (+ `auth_test.go`), `api/cmd/server/main.go` | set `ViaAgent` where a key is validated | 2 |
| `api/internal/service/workitem.go`, `inline_comment.go` (+ tests), `api/internal/handler/workitem.go`, `api/internal/handler/via_agent_test.go`, `api/internal/handler/portal_test.go` | comments carry the mark | 3 |
| `api/internal/service/workitem.go` (`eventActorFromAuthInfo`), `api/internal/handler/portal.go` (+ tests) | events carry the mark; the portal drops it | 4 |
| `mcp/client.go`, `mcp/tool_get_items.go`, `mcp/tool_items_test.go` | `get_items` prints it | 5 |
| `web/src/api/workitems.ts`, `web/src/utils/viaAgent.ts` (+ test), `web/src/components/workitems/ViaAgentMark.tsx`, `CommentList.tsx`, `InlineCommentThread.tsx`, `ActivityTimeline.tsx`, `web/src/i18n/*.json` | the item page shows it | 6 |
| `test/e2e/lib/api.ts`, `test/e2e/tests/admin/assistant-runs.spec.ts`, `docs/ARCHITECTURE.md`, `docs/claude/assistant-agents.md` | end to end; docs | 7 |

---

### Task 1: The schema, the key lookup and the comment queries

**Files:**
- Create: `api/internal/database/migrations/000101_via_agent.up.sql`, `000101_via_agent.down.sql`, `api/internal/database/via_agent_migration_test.go`, `api/internal/repository/via_agent_db_test.go`
- Modify: `api/internal/model/auth.go`, `api/internal/model/comment.go`, `api/internal/repository/assistant.go`, `api/internal/repository/assistant_test.go`, `api/internal/repository/comment.go`

**Interfaces:**
- Consumes: `assistant_agents`, `assistant_conversations.agent_id` (migration `000097`), `model.AssistantAgentRef`.
- Produces:
  - `model.AuthInfo.ViaAgent *AssistantAgentRef`: nil for a person; set only by Task 2.
  - `model.Comment.ViaAgentID *uuid.UUID` and `model.Comment.ViaAgent *AssistantAgentRef`, both tagged `json:"-"`, so only the handler's response struct exposes the mark and a direct encode of `model.Comment` can't leak it. `ViaAgent` carries `ID`, `Key` and `Name`; `Icon` stays empty.
  - `func (r *AssistantRepository) AgentByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AssistantAgentRef, error)`: `(nil, nil)` when no conversation holds the key.
  - `CommentRepository.Create` writes `comment.ViaAgentID`. `GetByID`, `ListByWorkItem` and `ListInlineByWorkItem` fill `ViaAgentID` and `ViaAgent`.

- [ ] **Step 1: Write the migration**

Up:
```sql
-- "via <agent>" (ADEVT-918). A comment names the assistant agent that wrote it;
-- the agent's rows are soft-deleted only, so the mark outlives a delete.
ALTER TABLE comments ADD COLUMN via_agent_id UUID REFERENCES assistant_agents(id);

-- AuthService.ValidateAPIKey looks up, on every request a user key makes,
-- whether an assistant chat holds the key.
CREATE INDEX idx_assistant_conversations_api_key ON assistant_conversations (api_key_id) WHERE api_key_id IS NOT NULL;
```
Down: `DROP INDEX IF EXISTS idx_assistant_conversations_api_key;` then `ALTER TABLE comments DROP COLUMN IF EXISTS via_agent_id;`.

- [ ] **Step 2: Write the migration test `TestDB_ViaAgentMigration`** in `api/internal/database/via_agent_migration_test.go`, modelled on `TestDB_AssistantAgentsMigration`. Migrate to 100 and insert a user, a project, an item and a comment. Migrate to 101: the comment's `via_agent_id` is NULL; `pg_indexes` has `idx_assistant_conversations_api_key`. Insert a comment with `via_agent_id` set to the built-in Assistant's id. Migrate down to 100: the column and the index are gone, and both comments remain.

- [ ] **Step 3: Write the query shape test `TestAgentByAPIKeyQuery_Shape`** in `api/internal/repository/assistant_test.go`, as its neighbours pin theirs. The query selects `a.id, a.key, a.name, a.icon`, joins `assistant_agents a ON a.id = c.agent_id`, filters `c.api_key_id = $1`, and has no `deleted_at` filter on `a`. A deleted agent's chats are closed and their keys revoked, so its keys never validate, and a request in the moment between is still that agent's.

- [ ] **Step 4: Write the DB test `TestDB_ViaAgent_KeysAndComments`** in `api/internal/repository/via_agent_db_test.go` (`dbtest.Migrated`, `seedLabelWorld`). Insert two `api_keys` rows for `w.User`: one held by an item conversation of a custom agent `designer` (name "Designer"), one held by nothing.
  - `AgentByAPIKey(held)` returns the agent's id, `"designer"`, `"Designer"`. `AgentByAPIKey(unheld)` and `AgentByAPIKey(uuid.New())` return `nil, nil`.
  - `Create` a comment with `ViaAgentID` = the agent's id and one without. `GetByID`, `ListByWorkItem` (with and without a visibility) and `ListInlineByWorkItem` (on an inline comment carrying the mark) return `ViaAgent{Key: "designer", Name: "Designer"}` on the first and `nil` on the second.
  - Rename the agent to "Planner": the comment reads "Planner". Soft-delete it (`deleted_at = now()`): the comment still reads `designer` / "Planner".
  - `Update` the marked comment's body: `ViaAgentID` is unchanged.

- [ ] **Step 5: Run the tests to make sure they fail.** Use the DB-tests command from Global Constraints. Expected: they fail to compile (`AgentByAPIKey`, `ViaAgentID` undefined).

- [ ] **Step 6: Implement.** Add the model fields. Add `agentByAPIKeyQuery` (a package const, `LIMIT 1`) and `AgentByAPIKey`, mapping `sql.ErrNoRows` to `nil, nil` and wrapping other errors. In `comment.go`:
  - Add `c.via_agent_id, va.key, va.name` to `commentSelect`.
  - Add a `commentFrom` const that every reader uses: `FROM comments c LEFT JOIN work_item_description_revisions rev ON rev.id = c.anchor_revision_id LEFT JOIN assistant_agents va ON va.id = c.via_agent_id`, with a comment saying why `va` has no `deleted_at` filter (a deleted agent's name still shows).
  - Make `via_agent_id` the 16th insert column, and have `scanComment` fill the two fields.

- [ ] **Step 7: Check the new and changed queries** (`AgentByAPIKey`, the three comment reads, the insert) with `scripts/pg-scratch.sh` and `PREPARE`.

- [ ] **Step 8: Run the tests to make sure they pass:** the DB tests, plus `cd api && go test ./internal/repository/... ./internal/database/... -race`. Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add api/internal/database/migrations/000101_via_agent.up.sql api/internal/database/migrations/000101_via_agent.down.sql api/internal/database/via_agent_migration_test.go api/internal/model/auth.go api/internal/model/comment.go api/internal/repository/assistant.go api/internal/repository/assistant_test.go api/internal/repository/comment.go api/internal/repository/via_agent_db_test.go
git commit -m "[ADEVT-918] API: comments.via_agent_id, and the lookup from a key to its chat's agent"
```

### Task 2: Resolve the mark where a key is validated

**Files:**
- Modify: `api/internal/service/auth.go`, `api/internal/service/auth_test.go`, `api/cmd/server/main.go`

**Interfaces:**
- Consumes: `AssistantRepository.AgentByAPIKey`, `AuthInfo.ViaAgent` (Task 1).
- Produces:
  - `type AgentKeyLookup interface { AgentByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AssistantAgentRef, error) }` in `service/auth.go`.
  - `func (s *AuthService) SetAgentLookup(l AgentKeyLookup)`. Without a lookup, no request is marked: the worker and seed `AuthService`s mint keys and never validate them.
  - `ValidateAPIKey` sets `ViaAgent` from the lookup. `ValidateSystemAPIKey` and `ValidateJWT` never call it.

- [ ] **Step 1: Write the failing tests** in `api/internal/service/auth_test.go`, with a counting mock lookup:
  - `TestValidateAPIKey_ChatKeyCarriesItsAgent`: the lookup knows the key → `info.ViaAgent` is `{Key: "designer", Name: "Designer"}`, and the lookup was called once with `apiKey.ID`.
  - `TestValidateAPIKey_PersonalKeyCarriesNoAgent`: the lookup returns `nil, nil` → `info.ViaAgent == nil`.
  - `TestValidateAPIKey_AgentLookupFailureCarriesNoMark`: the lookup returns an error → no error from `ValidateAPIKey`, `info.ViaAgent == nil`, and `info.UserID` is set.
  - `TestValidateAPIKey_WithoutLookupCarriesNoMark`: no `SetAgentLookup` → `ViaAgent == nil`, no panic.
  - `TestValidateAPIKey_RefusedKeyNeverLooksUp`: an expired key, and an inactive user's key → `ErrUnauthorized`, and the lookup was never called.
  - `TestValidateSystemAPIKey_NeverLooksUpAnAgent`: a valid system key → the lookup was never called, and `ViaAgent == nil`.

- [ ] **Step 2: Run them to make sure they fail.** `cd api && go test ./internal/service/ -run 'TestValidate(System)?APIKey_' -race`. Expected: compile failure (`SetAgentLookup` undefined).

- [ ] **Step 3: Implement.** Do the lookup after the active-user check and before building the returned `AuthInfo`. On an error, log `Warn` through `log.Ctx(ctx)` with `api_key_id` and carry no mark. Wire `authService.SetAgentLookup(assistantRepo)` in `api/cmd/server/main.go`, after `assistantRepo` is created (around line 549), with a one-line comment that it sets the "via <agent>" mark.

- [ ] **Step 4: Run them to make sure they pass**, then the whole service package. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/auth.go api/internal/service/auth_test.go api/cmd/server/main.go
git commit -m "[ADEVT-918] API: a key an assistant chat holds carries its agent in AuthInfo"
```

### Task 3: Comments carry the mark

**Files:**
- Create: `api/internal/handler/via_agent_test.go`
- Modify: `api/internal/service/workitem.go` (`CreateComment`), `api/internal/service/inline_comment.go` (+ its test), `api/internal/handler/workitem.go` (`commentResponse`, `toCommentResponse`), `api/internal/handler/portal_test.go`, `api/internal/service/assistant_run_test.go`

**Interfaces:**
- Consumes: `AuthInfo.ViaAgent`, `Comment.ViaAgentID` / `ViaAgent` (Task 1); `AuthService.SetAgentLookup` (Task 2).
- Produces:
  - `func viaAgentID(info *model.AuthInfo) *uuid.UUID` in `service/workitem.go`: the agent's id, or nil when `info` or `info.ViaAgent` is nil.
  - The comment response's `via_agent`, as `type viaAgentResponse struct { Key string \`json:"key"\`; Name string \`json:"name"\` }`, tagged `json:"via_agent,omitempty"`. Task 5 and Task 6 read this shape.
  - A test harness in `via_agent_test.go`: `newViaAgentEnv(t)` returns a chi router with `middleware.Auth` over a real `AuthService` (the handler package's `mockUserRepo` and `mockAPIKeyRepo`, and a mock `AgentKeyLookup`), in front of `WorkItemHandler`'s comment, item-update and event routes, on `newWorkItemTestEnv`. Its keys: `chatKey` (held by agent `designer`/"Designer"), `personalKey` and `loomKey` (both held by nothing), and a JWT for the same user. Task 4 reuses it.

- [ ] **Step 1: Write the failing handler tests** in `api/internal/handler/via_agent_test.go`. Each sends real requests through the router:
  - `TestCreateComment_ChatKeyCarriesItsAgent`: `POST …/comments` with `chatKey` → 201 and `data.via_agent == {"key":"designer","name":"Designer"}`. `GET …/comments` shows the same, and the stored comment's `ViaAgentID` is the agent's id.
  - `TestCreateComment_PersonalKeyCarriesNoMark`: subtests `personal key`, `loom session key` and `jwt` → 201, the response JSON has no `via_agent` key, and the stored `ViaAgentID` is nil.
  - `TestCreateComment_BodyCannotSetTheMark`: with `personalKey`, body `{"body":"x","via_agent":{"key":"designer","name":"Designer"},"via_agent_id":"<the agent's id>"}` → no mark.
  - `TestCreateComment_RevokedChatKeyIsRefused`: delete `chatKey`'s row from the mock API key repo (a closed or reset chat revokes it) → 401, and no comment is stored.
  - `TestUpdateComment_KeepsItsMark`: a comment made with `chatKey` and edited with the JWT keeps `via_agent`. A comment made with the JWT and edited with `chatKey` gains none.

- [ ] **Step 2: Write the other failing tests**
  - `TestCreateInlineComment_StoresTheAgent` in the service package's inline comment test: an `AuthInfo` with `ViaAgent` → the stored comment's `ViaAgentID` is set. Without one → nil.
  - `TestPortalHandler_AddComment_CarriesNoMark` in `portal_test.go`: the customer's context `AuthInfo` carries a `ViaAgent` → the stored comment's `ViaAgentID` is nil, and the response has no `via_agent` key.
  - `TestAssistantRun_FailureNoteCarriesNoMark` in `assistant_run_test.go`: the failure note's recorded `CreateComment` call has `info.ViaAgent == nil`.

- [ ] **Step 3: Run them to make sure they fail.** `cd api && go test ./internal/handler/ ./internal/service/ -run 'ViaAgent|Mark|StoresTheAgent|RevokedChatKey' -race`. Expected: FAIL (no `via_agent` in responses, `ViaAgentID` nil).

- [ ] **Step 4: Implement.**
  - Set `ViaAgentID: viaAgentID(info)` in `CreateComment` and in the inline comment's create path. `CreatePortalComment` stays as it is, and gets a comment saying it never takes a mark.
  - Add `ViaAgent` to `commentResponse`, filled from `c.ViaAgent` when non-nil.
  - `portalCommentResponse` doesn't change. It names its fields, so it carries no mark.

- [ ] **Step 5: Run them to make sure they pass**, then the handler and service packages. Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/workitem.go api/internal/service/inline_comment.go api/internal/service/inline_comment_test.go api/internal/service/assistant_run_test.go api/internal/handler/workitem.go api/internal/handler/via_agent_test.go api/internal/handler/portal_test.go
git commit -m "[ADEVT-918] API: a comment an agent writes stores its agent and answers with via_agent"
```

### Task 4: Events carry the mark

**Files:**
- Modify: `api/internal/service/workitem.go` (`eventActorFromAuthInfo`), its test file, `api/internal/handler/portal.go` (`toPortalEventResponse`), `api/internal/handler/portal_test.go`, `api/internal/handler/via_agent_test.go`

**Interfaces:**
- Consumes: `AuthInfo.ViaAgent`; the `newViaAgentEnv` harness (Task 3).
- Produces: event metadata keys `via_agent_key` and `via_agent_name` (strings) on every event written for a request that carries a mark. Task 5 and Task 6 read `via_agent_name`.

- [ ] **Step 1: Write the failing tests**
  - `TestEventActorFromAuthInfo_ViaAgent` (service package): a user `AuthInfo` with `ViaAgent{Key: "designer", Name: "Designer"}` → actor type `user`, the user's id, and metadata `{"via_agent_key": "designer", "via_agent_name": "Designer"}`. Without `ViaAgent` → nil metadata, as today. A system key → today's `key_id`/`key_name` and no agent keys.
  - `TestUpdateItem_ChatKeyMarksTheEvent` (`via_agent_test.go`): `PATCH …/items/1` `{"priority":"high"}` with `chatKey` → the `priority_changed` event's metadata has both keys, and `GET …/events` returns them. The same PATCH with `personalKey` writes an event with neither. The comment test of Task 3 also gets an assertion that its `comment_added` event carries the keys.
  - `TestUpdateItem_BodyCannotSetTheMark`: a PATCH with `personalKey` and `"via_agent_key":"designer","via_agent_name":"Designer"` in the body → the event has neither key.
  - `TestToPortalEventResponse_DropsTheAgentMark` (`portal_test.go`): an event whose metadata holds `via_agent_key`, `via_agent_name` and `preview` → the response's metadata holds `preview` only, and the event's own map is unchanged.

- [ ] **Step 2: Run them to make sure they fail.** Expected: FAIL (no agent keys in the metadata; the portal passes them through).

- [ ] **Step 3: Implement.** In `eventActorFromAuthInfo`, for a user actor with `ViaAgent`, return the two keys as metadata. Every event writer (`recordEvent`, `recordEventWithMetadata`, `createTransitionActionEvent`, `recordFailureEvent`) already merges that map. In `toPortalEventResponse`, copy the metadata without the two keys.

- [ ] **Step 4: Run them to make sure they pass**, then the handler and service packages. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/workitem.go api/internal/service/workitem_test.go api/internal/handler/portal.go api/internal/handler/portal_test.go api/internal/handler/via_agent_test.go
git commit -m "[ADEVT-918] API: events an agent's request writes carry its key and name; the portal drops them"
```

(Use the test file that already holds `eventActorFromAuthInfo`'s neighbours, if it isn't `workitem_test.go`.)

### Task 5: `get_items` prints the mark

**Files:**
- Modify: `mcp/client.go` (`Comment`), `mcp/tool_get_items.go` (`formatComment`, the history section), `mcp/tool_items_test.go`

**Interfaces:**
- Consumes: the comment's `via_agent: {key, name}` (Task 3); events' `metadata.via_agent_name` (Task 4).
- Produces: `type ViaAgent struct { Key string \`json:"key"\`; Name string \`json:"name"\` }`, and `Comment.ViaAgent *ViaAgent \`json:"via_agent,omitempty"\``.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_items_test.go`, against the `httptest` API the file already uses:
  - `TestGetItems_CommentLineShowsTheAgent`: a comment with `via_agent` `{"key":"designer","name":"Designer"}` prints its header as `**Ada** · via Designer · <created_at> · comment id <id>`. A comment without one prints exactly today's line.
  - `TestGetItems_HistoryLineShowsTheAgent`: an event with `metadata.via_agent_name` "Designer" prints `- <time> priority_changed by Ada via Designer (priority: medium → high)`. An event without it prints today's line. A non-string or empty `via_agent_name` prints no mark.

- [ ] **Step 2: Run them to make sure they fail.** `cd mcp && go test ./... -run 'TestGetItems_(Comment|History)LineShowsTheAgent' -race`. Expected: FAIL.

- [ ] **Step 3: Implement.** In `formatComment`, add ` · via <name>` after the bold author when `ViaAgent` is set and its name isn't empty. In the history loop, add ` via <name>` after the actor when `e.Metadata["via_agent_name"]` is a non-empty string. Nothing in the tool's definition changes, so `TestToolDefinitions_FitTheSizeTarget` is unaffected.

- [ ] **Step 4: Run them to make sure they pass**, then `make test-mcp`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add mcp/client.go mcp/tool_get_items.go mcp/tool_items_test.go
git commit -m "[ADEVT-918] MCP: get_items prints via <agent> on comment and history lines"
```

### Task 6: The item page shows the mark

**Files:**
- Create: `web/src/utils/viaAgent.ts`, `web/src/utils/viaAgent.test.ts`, `web/src/components/workitems/ViaAgentMark.tsx`
- Modify: `web/src/api/workitems.ts`, `web/src/components/workitems/CommentList.tsx`, `InlineCommentThread.tsx`, `ActivityTimeline.tsx`, `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: the comment's `via_agent` (Task 3); `metadata.via_agent_name` (Task 4).
- Produces:
  - `export interface ViaAgent { key: string; name: string }`, and `Comment.via_agent?: ViaAgent | null`, in `web/src/api/workitems.ts`.
  - `export function eventViaAgentName(metadata: Record<string, unknown> | null | undefined): string | null` in `web/src/utils/viaAgent.ts`.
  - `export function ViaAgentMark({ name }: { name: string })`: a `·` in an `aria-hidden` span, then a span whose whole text is `t('common.viaAgent', { name })`, in the muted `text-xs text-gray-500 dark:text-gray-400 shrink-0` style.
  - The i18n key `common.viaAgent`: en `via {{name}}`, ar `عبر {{name}}`, de `über {{name}}`, es `vía {{name}}`, fr `via {{name}}`, ja `{{name}} 経由`, ko `{{name}} 경유`, pt `via {{name}}`, zh `通过 {{name}}`.

- [ ] **Step 1: Write the failing Vitest `web/src/utils/viaAgent.test.ts`.** `eventViaAgentName({ via_agent_name: 'Designer' })` is `'Designer'`. `{}`, `undefined`, `null`, `{ via_agent_name: '' }`, `{ via_agent_name: '  ' }` and `{ via_agent_name: 7 }` are each `null`.

- [ ] **Step 2: Run it to make sure it fails.** `cd web && npx vitest run src/utils/viaAgent.test.ts`. Expected: FAIL (module not found).

- [ ] **Step 3: Implement** the type, the helper and `ViaAgentMark`, and add the i18n key to all nine files.
  - Render `<ViaAgentMark name=… />` right after the author's name span in `CommentList.tsx`'s header and `InlineCommentThread.tsx`'s, when `c.via_agent` is set.
  - Render it after the actor's name in `ActivityTimeline.tsx`, when `eventViaAgentName(event.metadata)` isn't null.
  - `GraphCardDetails.tsx` stays as it is: the mark shows on the item page.

- [ ] **Step 4: Run the web checks** (lint, typecheck, the whole Vitest run, which includes `i18n completeness`). Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/workitems.ts web/src/utils/viaAgent.ts web/src/utils/viaAgent.test.ts web/src/components/workitems/ViaAgentMark.tsx web/src/components/workitems/CommentList.tsx web/src/components/workitems/InlineCommentThread.tsx web/src/components/workitems/ActivityTimeline.tsx web/src/i18n/*.json
git commit -m "[ADEVT-918] Web: via <agent> on comment headers, inline threads and the activity timeline"
```

### Task 7: End to end, and the docs

**Files:**
- Modify: `test/e2e/lib/api.ts` (`CommentResponse` gains `via_agent?: { key: string; name: string }`), `test/e2e/tests/admin/assistant-runs.spec.ts`, `docs/ARCHITECTURE.md` (the AI assistant section), `docs/claude/assistant-agents.md`

**Interfaces:**
- Consumes: everything above. The stub runner's `stub-run` script already sets the priority to `high` and posts "Stub run hand-off." with the chat's key (`test/e2e/stubs/assistant/server.mjs`, `runTurn`), so the stub doesn't change.

- [ ] **Step 1: Extend `moving an item runs the skill and only allowed changes land`.**
  - Before the move, add a comment "Mine." with `specAdmin().token` (its JWT) through the API helper.
  - After the hand-off lands, check that `api.listComments` gives the hand-off `via_agent` `{ key: 'assistant', name: 'Assistant' }` and gives "Mine." none.
  - Then `page.reload()`. The comment whose body is "Stub run hand-off." shows `via Assistant` in its header, and "Mine." shows no `via`.
  - In the Activity tab, the `changed Priority` entry shows `via Assistant`, and the move's `changed Status` entry (made in the browser) shows none.
  - Before asserting any absence, wait for the comments or events response the assertion depends on (`test/e2e/CLAUDE.md`).

- [ ] **Step 2: Extend `a failing run leaves a note`.** The note's comment has no `via_agent` in `api.listComments`, and no `via` on the page.

- [ ] **Step 3: Run the spec** in the Docker stack: `docs/claude/e2e-one-spec-docker.md`, with `--lock weaver-e2e --mem 4` and `--workers=2`. Expected: PASS.

- [ ] **Step 4: Docs.**
  - `docs/ARCHITECTURE.md`, AI assistant section: add a bullet on the mark: where it is resolved (`ValidateAPIKey` → `AgentByAPIKey` → `AuthInfo.ViaAgent`), `comments.via_agent_id` with the current name read back, `via_agent_key`/`via_agent_name` in event metadata, `get_items`, and what is never marked.
  - `docs/claude/assistant-agents.md`: add a `## The "via <agent>" mark` section of traps:
    - Resolve it only in `ValidateAPIKey`, never from a body.
    - A new comment insert path sets `ViaAgentID: viaAgentID(info)`, and the portal's never does.
    - A new event writer goes through `eventActorFromAuthInfo`.
    - A new response a customer reads drops the mark (`toPortalEventResponse`).
    - `portalElevatedInfo` builds a fresh `AuthInfo`, so it never carries one.
    - Name the tests that enforce each.

- [ ] **Step 5: Run `make lint-docs`.** Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add test/e2e/lib/api.ts test/e2e/tests/admin/assistant-runs.spec.ts docs/ARCHITECTURE.md docs/claude/assistant-agents.md
git commit -m "[ADEVT-918] E2E and docs: a run's hand-off and priority change show via Assistant"
```

## Final gate

`make test` with `GOFLAGS=-p=2` (`--mem 4`), `make test-db` (`--mem 3`), and the Task 7 spec. Then comment the summary, the branch and any pull request on ADEVT-918.
