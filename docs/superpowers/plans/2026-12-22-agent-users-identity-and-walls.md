# Agent users: the identity and the walls — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every session agent has a user of kind `agent` that can be added to a project and is fenced off from everything a person is, and an agent user's key is held to a route list, four per-project switches and its workflow's `agent_moves_items`.

**Architecture:** A `kind` column on `users` is the only thing that tells an agent from a person; `ValidateAPIKey` copies it into `model.AuthInfo`, and every fence and wall reads it there or on the user row. The agent repository keeps the agent and its user in step inside its own transactions, and a startup step covers agents that migrations seeded. The router moves out of `main()` so one table can classify every route, checked in `middleware.Auth`; the four switches and the status walls are checked in the services.

**Tech Stack:** Go (chi v5.2.5, `database/sql` with lib/pq, golang-migrate), Postgres, React with TanStack Query and i18next, the Go MCP server, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-22-agent-users-identity-and-walls-design.md` (approved). Its umbrella is `docs/superpowers/specs/2026-12-17-agent-users-design.md`. Recon inventories with file and line for every site named below: `/tmp/epic-runner-q8MN17/recon-identity.md` (sections A to M) and `/tmp/epic-runner-q8MN17/recon-walls.md` (the 423-route table is its section 3).

**Items:** tasks 1 to 9 serve ADEVT-1609, tasks 10 to 15 serve ADEVT-1610, tasks 16 and 17 serve both.

## Global Constraints

- **Work only under** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1608-agent-users-agent_18f389a4a3a448fd`. Never edit the main checkout at `/tb/Source/Personal/weaver`.
- **Commits:** prefix `[ADEVT-1609]` for tasks 1 to 9, `[ADEVT-1610]` for tasks 10 to 15, `[ADEVT-1608]` for tasks 16 and 17. Never add a `Co-Authored-By` trailer (the hook that rejects it is not installed here). Stage and commit by path, never `git add -A` or `git commit -a`.
- **Toolchain:** mise is not installed. Run Go, npm and make through `nix develop -c`, as a loom job, from the worktree root, **in the foreground**:
  - one Go package: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -run "<regex>" -race -count=1'`
  - DB tests (`TestDB_*`, need Docker): `loom job run -d "<what>" --mem 3 -- nix develop -c bash scripts/db-test.sh` runs them all; for one, start the script's Postgres the same way and pass `-run`. Never run it beside another heavy job.
  - web: `loom job run -d "<what>" --mem 4 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npm test'` (run `npm ci` in `web/` first if `web/node_modules` is missing).
  - MCP: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -race -count=1'`
- **Tell an agent from a person only by the kind**: `model.User.Kind`, `model.AuthInfo.Kind`, or the `kind` column. Never by an email pattern. The mail sender's domain check is the one exception the spec names.
- **Fail closed.** Where a wall can't tell whether it applies, an agent user is refused. No change for a person or for Loom Agent, except that the user search also lists agents.
- **Errors:** a refusal a signed-in caller or a key receives is `model.NewKeyedError(sentinel, key, message, params)`, sent through `writeErrorFromService`. Check that the handler's error mapper passes the key through for a 403 (several write a bare "insufficient permissions"). Every key goes into `web/src/i18n/en.json` as `errors.<key>` and into the other eight locale files, translated.
- **Error keys** (fixed here so tasks agree; never rename one):

| Key | Sentinel | English message |
|---|---|---|
| `agent_user_no_sign_in` | `ErrForbidden` | An agent can't sign in or have a password. |
| `agent_user_fixed` | `ErrValidation` | An agent's role and limits can't be changed. |
| `agent_user_agent_deleted` | `ErrConflict` | This agent was deleted, so its user can't be enabled. |
| `agent_user_no_api_keys` | `ErrForbidden` | An agent can't create API keys. |
| `agent_role_member_only` | `ErrValidation` | An agent can only be a member. |
| `agent_user_not_allowed` | `ErrValidation` | An agent can't be used here. |
| `agent_not_assignable` | `ErrValidation` | Items can't be assigned to agents yet. |
| `agent_route_closed` | `ErrForbidden` | Agents can't use this part of Weaver. |
| `agent_merge_needs_person` | `ErrForbidden` | Landing a branch needs a person in this project. |
| `agent_push_needs_person` | `ErrForbidden` | Pushing a branch needs a person in this project. |
| `agent_done_needs_person` | `ErrForbidden` | Finishing or cancelling an item needs a person in this project. |
| `agent_delete_needs_person` | `ErrForbidden` | Deleting needs a person in this project. |
| `agent_moves_items_off` | `ErrForbidden` | Agents don't move items on this workflow. |
| `agent_status_unresolved` | `ErrForbidden` | Weaver couldn't check this status change, so an agent can't make it. |

- **Names every task uses** (defined in task 1 unless noted):
  - `model.UserKindPerson = "person"`, `model.UserKindAgent = "agent"`; `model.User.Kind string`, `model.User.AgentID *uuid.UUID`; `func (u *User) IsAgent() bool`.
  - `model.AuthInfo.Kind string`; `func (a *AuthInfo) IsAgent() bool` (nil-safe: a nil receiver is not an agent).
  - `model.AgentEmailDomain = "agents.weaver.local"`, `model.OAuthEmailDomain = "oauth.weaver.local"`; `func ReservedEmail(addr string) bool` (case-insensitive on the domain); `func AgentUserEmail(agentID uuid.UUID) string` returns `"agent-" + agentID.String() + "@" + AgentEmailDomain`.
  - API responses mark a user with two JSON fields: `"kind"` (`"person"` or `"agent"`, always present) and `"agent_icon"` (the agent's icon name, omitted for a person).
- **SQL:** run every new or changed query through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`). A test helper that runs SQL is named `runSQL`, never a name ending in `exec` followed by a parenthesis (a local hook blocks such writes).
- **Migrations:** create each with `nix develop -c make migrate-new name=<name>`; never edit one that is on `main`.
- **Tests go at the entry the client hits:** a refusal a request can trigger gets a handler test that sends that request, wired through chi when the handler reads URL params.
- **Other tests' expectations** may be updated where this plan's change makes them false (a response that gains `kind`, a count that leaves agents out). Say which in the task's report.

## Review Focus

1. **An encoded or odd path at the route gate.** `GET /api/v1/users%2Fsearch`, a path with a trailing slash, and a path that matches no route, each with an agent user's key: none reaches a handler. A closed route that the router matches (a trailing slash included) is refused with 403. A path or a method that matches no route gets the router's own 404 or 405, which it gives every caller before any key is read (corrected while building: chi runs a group's middleware only for registered routes, and running the key check for unmatched paths would change what people get). Test in task 11, through the real router (`TestAgentKey_ThroughTheRealRouter`).
2. **Two API processes starting together.** `EnsureAgentUsers` run concurrently for one agent with no user makes exactly one user and neither run fails. Test in task 2.
3. **A change of type that keeps the status name.** An agent's `PATCH` with only `type`, where the status name exists in the new workflow in the done category: refused with `agent_done_needs_person` while the switch is on. Test in task 14.
4. **A reserved address in another case or with a display name.** `Send` to `X@Agents.Weaver.Local` and to `oauth_1@OAUTH.weaver.local` sends nothing and returns nil, with SMTP on and off. Test in task 4.
5. **A partial update of the switches.** `PATCH` on the project with `{"agent_walls": {"push": false}}` turns off push and leaves the other three on. Test in task 13.

---

### Task 1: The kind, on the row and on the request (ADEVT-1609)

**Files:**
- Create: `api/internal/database/migrations/000128_agent_users.up.sql`, `.down.sql` (take the number `make migrate-new name=agent_users` gives)
- Modify: `api/internal/model/user.go`, `api/internal/model/auth.go`, `api/internal/repository/user.go`, `api/internal/service/auth.go` (`ValidateAPIKey`)
- Test: `api/internal/model/user_test.go`, `api/internal/service/auth_test.go`, `api/internal/repository/agent_user_db_test.go`

**Interfaces:**
- Produces: every name under "Names every task uses". The columns `users.kind` (`TEXT NOT NULL DEFAULT 'person'`, check `IN ('person','agent')`) and `users.agent_id` (`UUID NULL REFERENCES assistant_agents(id)`), a check that `(kind = 'agent') = (agent_id IS NOT NULL)`, and a unique index on `agent_id` where it is not null. Every `SELECT` of a user in `repository/user.go` (`GetByEmail`, `GetByID`, `Search`, `ListAll`) and `scanUser` read both columns; `Create` writes them (an empty `Kind` is stored as `person`).

- [ ] **Step 1: Write the failing tests**
  - `TestReservedEmail`: true for `a@agents.weaver.local`, `A@Agents.Weaver.Local`, `google_1@oauth.weaver.local`; false for `a@example.com`, `a@weaver.local`, `agents.weaver.local@example.com`, `""`.
  - `TestAgentUserEmail`: for id `4b052c12-8b56-4851-9b65-8617a9883aea` returns `agent-4b052c12-8b56-4851-9b65-8617a9883aea@agents.weaver.local`.
  - `TestAuthInfo_IsAgent`: false for nil, for `Kind: ""` and `"person"`; true for `"agent"`.
  - `TestValidateAPIKey_CarriesTheUsersKind` (service, with the package's existing fakes): a key whose user has `Kind: "agent"` returns `AuthInfo.Kind == "agent"`; a person's returns `"person"`.
  - `TestDB_AgentUsersMigration` (model it on `labels_migration_test.go`): migrate to the version before; insert a person and a session agent; migrate up; the person's kind is `person` and `agent_id` null; inserting a user with `kind='agent'` and no `agent_id` fails, and so does a person with an `agent_id`, and a second user for the same agent; insert an agent user and a project membership for it; migrate down; the agent user and its membership are gone, the person stays, and the columns are gone.
- [ ] **Step 2: Run them and see them fail** (undefined names; the DB test fails on the missing migration).
- [ ] **Step 3: Write the migration.** The down file deletes `project_members` rows of agent users, then the agent users, then drops the index, the checks and both columns.
- [ ] **Step 4: Add the model names and helpers, extend the user queries and `scanUser`, and set `Kind` in `ValidateAPIKey`'s `AuthInfo`.** `ValidateJWT` and `ValidateSystemAPIKey` leave `Kind` empty.
- [ ] **Step 5: Run the queries through `scripts/pg-scratch.sh`, then the tests; all pass.** Run the whole `service`, `repository` (non-DB) and `model` packages too: nothing else broke.
- [ ] **Step 6: Commit** — `[ADEVT-1609] Users have a kind, person or agent, carried on every key request`

### Task 2: A user for each session agent (ADEVT-1609)

**Files:**
- Modify: `api/internal/repository/assistant_agent.go`, `api/cmd/server/main.go` (startup)
- Test: `api/internal/repository/assistant_agent_test.go` (query shape), `api/internal/repository/agent_user_db_test.go`

**Interfaces:**
- Consumes: task 1's columns and `model.AgentUserEmail`.
- Produces:
  - `AssistantAgentRepository.Create`, `Update` and `SoftDelete` keep their signatures and each runs in one transaction. `Create`, for `Place == "session"`, also inserts the user: email `model.AgentUserEmail(a.ID)`, `display_name` the agent's name, no password hash, `global_role` `user`, active, kind `agent`, `agent_id` the agent's id. `Update` also sets that user's `display_name` to the agent's name. `SoftDelete` also sets that user's `is_active` to false. A chat agent touches no user.
  - `func (r *AssistantAgentRepository) EnsureAgentUsers(ctx context.Context) (created int, err error)`: one transaction that (1) inserts a user for every live session agent with none, `ON CONFLICT DO NOTHING` on the agent's unique index (repeat the index predicate), (2) renames users whose name differs from their live agent's, (3) deactivates active users whose agent is deleted. It never sets `is_active` to true.
  - `main.go` calls it once after `database.Migrate` and after the repository exists, and logs the count; a failure stops startup, as a failed migration does.

- [ ] **Step 1: Write the failing DB tests**
  - `TestDB_AgentUser_FollowsItsAgent`: create a session agent named "Implementer" through the repository: one user exists with kind `agent`, that agent's id, the name "Implementer", the email from `AgentUserEmail`, no password hash, active. Update the name to "Builder": the user's name is "Builder". Soft-delete: the user is inactive and still there. Create a chat agent: no user.
  - `TestDB_AgentUser_CreateIsOneTransaction`: in the throwaway test database, install a trigger that raises on any insert into `users` with `kind = 'agent'`; `Create` of a session agent returns an error and no `assistant_agents` row with that key exists. Drop the trigger at the end of the test.
  - `TestDB_EnsureAgentUsers`: insert a live session agent with raw SQL (as migration `000122` does): `EnsureAgentUsers` returns 1 and the user exists; a second call returns 0. Rename the agent with raw SQL: the next call renames the user. Soft-delete with raw SQL: the next call deactivates. Deactivate a live agent's user by hand: the next call leaves it inactive.
  - `TestDB_EnsureAgentUsers_ConcurrentRunsMakeOneUser` (Review Focus 2): two goroutines call it for one agent with no user: both return nil, the counts sum to 1, and one user exists.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement the three transactions and `EnsureAgentUsers`; wire the startup call.**
- [ ] **Step 4: Check each statement with `scripts/pg-scratch.sh`; run the DB tests and the `repository` and `service` packages; all pass.** `TestDB_AssistantAgents_ChatsPerAgent` and the other agent DB tests still pass.
- [ ] **Step 5: Commit** — `[ADEVT-1609] A session agent's user is made, renamed and deactivated with it, and startup fills the gaps`

### Task 3: The fence at sign-in, passwords, the admin's edit and keys (ADEVT-1609)

**Files:**
- Modify: `api/internal/service/auth.go`, `api/internal/service/admin.go`, `api/internal/repository/user.go` (one read), the handlers' error mappers in `api/internal/handler/auth.go` and `api/internal/handler/admin.go` if they drop a key
- Test: `api/internal/service/auth_test.go`, `api/internal/handler/auth_agent_user_test.go` (new), `api/internal/handler/admin_test.go`

**Interfaces:**
- Consumes: `User.IsAgent`, the error keys.
- Produces:
  - `generateJWT` returns an error wrapping `model.ErrForbidden` for an agent user and signs nothing.
  - Public paths answer an agent's account exactly as they answer an account that can't use the path today, with no new key: login (invalid credentials), the reset request (success, nothing sent), the reset by token (as an invalid token), the OAuth callback when the linked account's user or the user matched by email is an agent (the answer an unverified-email match gets today, `ErrOAuthEmailUnverified`; nothing is linked).
  - `ChangePassword`, `AdminService.ResetUserPassword`: `agent_user_no_sign_in`. `AuthService.CreateAPIKey` for an agent user: `agent_user_no_api_keys`.
  - `AdminService.UpdateUser` for an agent user: a role, `max_projects` or `max_namespaces` change is `agent_user_fixed`; `isActive=false` is allowed; `isActive=true` is allowed only while its agent is live, else `agent_user_agent_deleted`.
  - `UserRepository.AgentIsLive(ctx context.Context, userID uuid.UUID) (bool, error)`: true when the user's agent row has no `deleted_at`. Add it to `AdminUserRepository`.

- [ ] **Step 1: Write the failing tests**
  - `TestGenerateJWT_RefusesAnAgentUser` (service): error, empty token.
  - Handler tests, each sending the real request with an agent user in the fake store and asserting status, body and that nothing was written: `TestLogin_AgentUser_InvalidCredentials` (same status and body as a wrong password), `TestForgotPassword_AgentUser_SilentSuccess` (same body as an unknown address; the fake sender got nothing), `TestResetPassword_AgentUser_Refused` (a reset token row for the agent's user: same answer as a bad token; no hash set), `TestRefresh_AgentUser_Refused` (a hand-signed token for the agent's id: no new token), `TestOAuthCallback_LinkedAccountIsAnAgent_Refused`, `TestOAuthCallback_VerifiedEmailIsAnAgents_NotLinked` (no `oauth_accounts` row written), `TestChangePassword_AgentUser_Refused` (`agent_user_no_sign_in`, no hash set), `TestCreateAPIKey_AgentUser_Refused` (`agent_user_no_api_keys`).
  - Admin handler tests: `TestAdminResetPassword_AgentUser_Refused` (`agent_user_no_sign_in`), `TestAdminUpdateUser_AgentRole_Refused` and `_AgentLimits_Refused` (`agent_user_fixed`), `TestAdminUpdateUser_AgentDisable_Allowed`, `TestAdminUpdateUser_AgentEnable_LiveAgentAllowed`, `TestAdminUpdateUser_AgentEnable_DeletedAgentRefused` (`agent_user_agent_deleted`).
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.** Each entry refuses before any write; `generateJWT` is the backstop for the five paths that reach it.
- [ ] **Step 4: Run the `service` and `handler` packages; all pass, `auth_toggles_test.go` included.**
- [ ] **Step 5: Commit** — `[ADEVT-1609] An agent user can't sign in, hold a password, mint a key or be made an admin`

### Task 4: Mail to a reserved address is dropped (ADEVT-1609)

**Files:**
- Modify: `api/internal/email/email.go`; `api/internal/service/auth.go` (use `model.OAuthEmailDomain` in place of the literal in `findOrCreateOAuthUser`)
- Test: `api/internal/email/email_test.go`

**Interfaces:**
- Consumes: `model.ReservedEmail`.
- Produces: `Sender.Send` returns nil and sends nothing when `model.ReservedEmail(to)`, before it loads the SMTP config. It logs one debug line without the address.

- [ ] **Step 1: Write the failing tests** — `TestSend_DropsReservedAddress_SMTPOff` (a settings reader with SMTP disabled: nil, where an ordinary address still gets the "smtp is not enabled" error), `TestSend_DropsReservedAddress_SMTPOn` (a settings reader that would fail the test if read: nil and never read), both over the addresses of Review Focus 4.
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Run the `email` and `service` packages (the OAuth tests that pin the literal still pass).**
- [ ] **Step 5: Commit** — `[ADEVT-1609] The mail sender drops the reserved domains`

### Task 5: An agent's project role is member, and it joins no namespace (ADEVT-1609)

**Files:**
- Create: `api/internal/service/agent_user_rules.go`
- Modify: `api/internal/service/project.go` (`AddMember`, `UpdateMemberRole`, `AcceptInvite`, `Create`), `api/internal/service/admin.go` (`AddUserToProject`, `UpdateUserProjectRole`), `api/internal/service/namespace.go` (`AddNamespaceMember`, `UpdateNamespaceMemberRole`, `AcceptNamespaceInvite`, the namespace create)
- Test: `api/internal/service/agent_user_rules_test.go`, `api/internal/handler/project_agent_member_test.go` (new), `api/internal/handler/admin_test.go`, `api/internal/handler/namespace_test.go`, `api/internal/handler/invite_test.go`

**Interfaces:**
- Produces, in `agent_user_rules.go`:
  - `func agentProjectRole(u *model.User, role string) error`: nil for a person, or for an agent with `model.ProjectRoleMember`; otherwise `agent_role_member_only`.
  - `func agentNotAllowed(u *model.User) error`: `agent_user_not_allowed` for an agent, nil for a person.
  - `func agentCallerNotAllowed(info *model.AuthInfo) error`: the same, from the caller.
- The four paths that take a target user (`AddMember`, `UpdateMemberRole`, `AddUserToProject`, `UpdateUserProjectRole`) load the target and call `agentProjectRole`. `AcceptInvite`, `ProjectService.Create`, `AcceptNamespaceInvite` and the namespace create call `agentCallerNotAllowed(info)` first. `AddNamespaceMember` and `UpdateNamespaceMemberRole` call `agentNotAllowed` on the target. A service that lacks a user read gains the narrowest interface for one.

- [ ] **Step 1: Write the failing tests** — unit tests of the three helpers; then one handler test for each of the ten paths with an agent as the target or the caller: the four project paths with role `admin` (400, `agent_role_member_only`) and `AddMember` with `member` (201, the membership exists); the two accepts and two creates with an agent caller (`agent_user_not_allowed`, nothing written); the two namespace member paths (`agent_user_not_allowed`).
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Run the `service` and `handler` packages; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1609] An agent user is a project member and nothing more`

### Task 6: Where an agent can't be put, and not assignable yet (ADEVT-1609)

**Files:**
- Modify: `api/internal/service/team.go` (`AddMember`), `api/internal/service/oncall.go` (`validateMembers`, `CreateOverride`, `UpdateOverride`), `api/internal/service/escalation.go` (`validateInput`), `api/internal/service/queue.go` (both writes of `DefaultAssigneeID`), `api/internal/service/workitem.go` (the two assignee checks; `AddWatcher`; the create's `WatcherIDs`)
- Test: handler tests beside each handler (`team`, `oncall`, `escalation`, `queue`, `workitem`)

**Interfaces:**
- Consumes: `agentNotAllowed` (task 5).
- Produces: each site loads the user it is given and refuses an agent with `agent_user_not_allowed`. The two assignee checks refuse an agent with `agent_not_assignable`, after the existing member and role checks. A sub-item create and a split reach the same checks through `Create`.

- [ ] **Step 1: Write the failing handler tests**, one request each, asserting the key and that nothing was written: a team member add; an on-call rotation create and update naming the agent; an override create and update; an escalation list create and update with the agent on a level; a queue create and update with it as default assignee; an item create and an item update with it as assignee (`agent_not_assignable`); a sub-item create with it as assignee; an item create with it in `watcher_ids`; a watcher add. Add `TestUpdateItem_PersonAssignee_Unchanged`: a person still assigns.
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Run the `service` and `handler` packages; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1609] An agent can't be on a team, on call, on an escalation level, a watcher or, yet, an assignee`

### Task 7: Loom Agent's rules by kind, and counts of people (ADEVT-1609)

**Files:**
- Modify: `api/internal/service/agent_env.go` (`manage`), `api/internal/service/agent_session.go` (`planStartFor`), `api/internal/service/memory.go` (`author` and the other uses of the agent's email there), `api/internal/repository/admin.go` (the stats count), `api/internal/metrics/resourcecollector.go`, `api/internal/service/namespace.go` (`findAdminUser`)
- Test: the tests beside each

**Interfaces:**
- Produces:
  - `AgentEnvService.manage` refuses an agent user as it refuses Loom Agent (`agent_user_not_allowed`).
  - `planStartFor` refuses any start by an agent user (`agent_user_not_allowed`), before its other checks.
  - The memory store records an agent user's write as Claude's, as it does Loom Agent's. Read `service/memory.go` around `AgentUserEmail`: wherever it asks "is the writer the agent", the answer is also yes for `info.IsAgent()`.
  - The admin's user count and the users metric count `kind = 'person'`. `findAdminUser`'s fallback to "the first user by name" skips agents.

- [ ] **Step 1: Write the failing tests** — `TestAgentEnv_Manage_AgentUserRefused`; `TestPlanStartFor_AgentUserRefused` (through `Start`'s handler test with an agent key); `TestMemoryAuthor_AgentUserIsClaude`; the stats query's text pins `kind = 'person'`; `TestFindAdminUser_SkipsAgents` (no admin, an agent named "Aardvark" and a person named "Zed": Zed).
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Run the packages touched; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1609] Loom Agent's rules about the writer apply to agent users, and user counts count people`

### Task 8: Finding an agent, and the mark in the API (ADEVT-1609)

**Files:**
- Modify: `api/internal/repository/user.go` (`Search`, `ListAll`), `api/internal/repository/project_member.go` (the member list query), and the queries behind an event's actor, a sub-item's assignee, an inbox entry's assignee, an item's reporter and a pull request's author; `api/internal/model/user.go`, `api/internal/model/project.go` (`ProjectMemberWithUser`), `api/internal/model/workitem.go` (`SubItemDetail`); `api/internal/handler/auth.go`, `admin.go`, `project.go`, `workitem.go`, `inbox.go`, `pull_request.go`
- Test: handler tests beside each; `api/internal/repository/user_test.go` (query shape); a DB test for `Search`

**Interfaces:**
- Produces:
  - `model.User.AgentIcon string` (`json:"-"`), filled by every user read through a `LEFT JOIN assistant_agents a ON a.id = u.agent_id` **with no `deleted_at` filter** (a deleted agent keeps its icon; say so in a comment, since the rule elsewhere is to filter).
  - `UserRepository.Search(ctx, callerID, query)` keeps its signature and returns the people it returns today (20 at most), then up to 20 active agent users whose name matches the same query, ordered by name. An agent the caller shares a project with appears once.
  - These response structs gain `Kind string \`json:"kind"\`` and `AgentIcon string \`json:"agent_icon,omitempty"\``: `userResponse`, `otherUserResponse` (so `userSearchResponse`), `adminUserResponse`, `memberResponse`, `eventActorResponse`, `pullRequestAuthorResponse`. These gain the same pair with a prefix: `workItemResponse` (`reporter_kind`, `reporter_agent_icon`), `inboxItemResponse` and `model.SubItemDetail` (`assignee_kind`, `assignee_agent_icon`). A missing user (a null join) is `"person"` with no icon.
  - Not changed: the portal's responses and memory history.

- [ ] **Step 1: Write the failing tests**
  - `TestDB_UserSearch_ListsAgentsBesidePeople`: 25 people sharing a project with the caller and 3 active agents sharing none: the result holds 20 people and the 3 agents; a query matching one agent's name returns it; an inactive agent is never returned; an agent that is a member of the caller's project appears once.
  - Handler tests asserting the JSON: `GET /users` (an agent entry has `"kind":"agent"`, `"agent_icon":"wrench"`; a person has `"kind":"person"` and no `agent_icon`), `GET /auth/me`, `GET /admin/users`, the project's member list, an item's events with an agent actor, an item with an agent reporter, the sub-item list and the inbox with an agent assignee, a pull request with an agent author.
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Check the changed queries with `scripts/pg-scratch.sh`; run the `repository` and `handler` packages and the DB test; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1609] The user search lists agents, and responses that name a user say its kind and icon`

### Task 9: The mark and the members tab in the web app, and in MCP (ADEVT-1609)

**Files:**
- Create: `web/src/utils/userKind.ts`, `web/src/utils/userKind.test.ts`, `web/src/components/ui/UserName.tsx`
- Modify: `web/src/components/ui/Avatar.tsx`, `web/src/components/ui/UserPicker.tsx`, `web/src/components/UserSearchInput.tsx`, `web/src/pages/ProjectSettingsPage.tsx` (members tab), `web/src/pages/DirectoryUsersTab.tsx`, the API types under `web/src/api/` for the shapes of task 8, the name sites of recon-identity section L listed below, all nine files in `web/src/i18n/`; `mcp/tool_find_users.go`, `mcp/tool_get_projects.go`, `mcp/client.go`
- Test: `web/src/utils/userKind.test.ts`; `mcp/tool_find_users_test.go`, `mcp/tool_get_projects_test.go`

**Interfaces:**
- Consumes: task 8's `kind` and `agent_icon` fields; the icon map the Agents admin page already uses for `assistant.AgentIcons` (find it by grepping `web/src` for `pen-tool`; reuse it, never a second map).
- Produces:
  - `userKind.ts` (no `@/api/client` import): `type UserKind = 'person' | 'agent'`; `interface MarkedUser { kind?: UserKind; agent_icon?: string }`; `isAgent(u?: MarkedUser | null): boolean`; `pickablePeople<T extends MarkedUser>(users: T[]): T[]` (drops agents); `memberRoleFor(u: MarkedUser, chosen: string): string` (`'member'` for an agent, else `chosen`).
  - `Avatar` gains `agentIcon?: string`: when set it draws that icon in the circle in place of initials or the image.
  - `UserName({ name, user })`: the name, and for an agent the tag from `t('users.agentTag')` ("Agent") beside it, drawn with the existing `Badge`.
  - Members tab: the search shows agents with their icon and tag; an agent is staged and added like a person, never routed to the email invite whatever its namespaces, and always sent with `memberRoleFor`; in the list its role reads "Member" as text with no select.
  - Every picker of a person passes its list through `pickablePeople`: `UserPicker` (assignee, on-call override), the watcher pickers (`WorkItemForm`'s `MultiUserPicker`, `WatcherList`), the team member add (`TeamDetailPage`), `EscalationListModal`, and the queue default assignee. The list pages' bulk "Assign to" selects are pickers too (corrected while building). Filters (`WorkItemFilters`) keep agents.
  - `Avatar` with `agentIcon` and `UserName` at: the member lists (`ProjectSettingsPage`, `ProjectOverviewPage`), `UserSearchInput`, `DirectoryUsersTab`, `CommentList`, `InlineCommentThread`, `ActivityTimeline`, `DetailSidebar` (assignee and reporter), the assignee cell of `WorkItemDetailPage`, `WorkItemListPage`, `QueueWorkItemsPage` and `WatchlistPage`, `SubItemList`, `InboxPage`, `GraphSelectionCard` and `GraphCardDetails`, `AttachmentList`, `TimeEntryList`, `PullRequestList`, `PullRequestHeader`, `PullRequestConversation`.
  - Admin users tab: for an agent the role, password and limit controls are not rendered; Disable stays; Enable shows and a refusal is shown with `getLocalizedError`.
  - New strings in all nine locales: `users.agentTag`, `projects.settings.members.searchPlaceholder` ("Search people and agents…", replacing the current placeholder's key only if it is used nowhere else), and `errors.<key>` for all 14 keys of Global Constraints.
  - MCP: `find_users` prints an agent as `- Name <email> (agent)`; `get_projects`' member line ends `· agent` for one. `client.go`'s `User` and member structs read `kind`. `resolveUser` is unchanged. Check the definitions' size target in `mcp/CLAUDE.md` is still met.

- [ ] **Step 1: Write the failing unit tests** — `userKind.test.ts`: `isAgent` for undefined, a person, an agent, and an object with no kind (false); `pickablePeople` keeps order and drops agents; `memberRoleFor({kind:'agent'}, 'admin') === 'member'` and `({kind:'person'}, 'admin') === 'admin'`. MCP: `TestFindUsers_MarksAgents`, `TestGetProjects_MembersMarkAgents`, against the test kit's fake API.
- [ ] **Step 2: Run and see them fail. Step 3: Implement.**
- [ ] **Step 4: Run web lint, typecheck and Vitest (the `i18n completeness` suite passes), and the MCP tests.**
- [ ] **Step 5: Commit** — `[ADEVT-1609] The web app and MCP mark agents, the members tab adds them, and pickers of people leave them out`

### Task 10: The router leaves `main()` (ADEVT-1610)

**Files:**
- Create: `api/cmd/server/router.go`, `api/cmd/server/router_test.go`
- Modify: `api/cmd/server/main.go`

**Interfaces:**
- Produces: `type routerDeps struct{…}` holding everything the routing block closes over (the config values it reads, the logger, the activity log, `authService`, and each handler variable under its present name), and `func newRouter(d routerDeps) chi.Router` holding the block from `chi.NewRouter()` to the last route, unchanged in order and content. `main()` builds a `routerDeps` and serves `newRouter(d)`. `func walkRoutes(t *testing.T) []string` in the test file builds the router with zero-value deps (supplying a real value only where registration itself dereferences one, such as the git handler) and returns every route as `"METHOD /pattern"` from `chi.Walk`, trailing slashes trimmed, sorted.

- [ ] **Step 1: Write the failing test** — `TestRouter_BuildsAndWalks`: `walkRoutes` returns 423 entries, with `GET /healthz`, `POST /api/v1/auth/login`, `PATCH /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}` and `POST /git/{repoId}/{name}/git-receive-pack` among them. (If the walk gives another total, read why before changing the number: the recon counted 423 by parsing `main.go`.)
- [ ] **Step 2: Run it and see it fail (no `newRouter`).**
- [ ] **Step 3: Move the block.** No route, middleware or order changes. `git diff --stat` shows only the three files.
- [ ] **Step 4: Run the test and `go build ./...` and `go vet ./cmd/server/...` in `api/`; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1610] The API's router is built by newRouter, so a test can walk it`

### Task 11: The route list and its gate (ADEVT-1610)

**Files:**
- Create: `api/cmd/server/agent_routes.go`, `api/cmd/server/agent_routes_test.go`
- Modify: `api/internal/middleware/auth.go`, `api/internal/middleware/auth_test.go`, `api/cmd/server/router.go`

**Interfaces:**
- Consumes: `newRouter`, `walkRoutes`, `AuthInfo.IsAgent`.
- Produces:
  - `middleware.Auth(authenticator Authenticator, gate AgentGate) func(http.Handler) http.Handler` with `type AgentGate func(r *http.Request) bool` (true lets the request through). After a user key validates, if `authInfo.IsAgent()` and (`gate == nil` or `!gate(r)`), it answers 403 with `{"error":{"code":"FORBIDDEN","error_key":"agent_route_closed","message":"Agents can't use this part of Weaver."}}` and calls nothing further. Every existing caller of `Auth` passes the gate.
  - `agent_routes.go`: `var agentOpenRoutes = map[string]bool{…}` keyed `"METHOD /pattern"`, holding exactly the open entries below; `var agentClosedRoutes = map[string]bool{…}` holding every other route; and `func agentGate(routes chi.Routes) middleware.AgentGate`, which looks the request up with `routes.Find(chi.NewRouteContext(), r.Method, path)` where `path` is `r.URL.RawPath` when it is set and `r.URL.Path` otherwise (the path chi routes on), trims a trailing slash from the pattern, and returns `agentOpenRoutes[method+" "+pattern]`. An empty pattern is closed.
  - `newRouter` creates the router, builds `gate := agentGate(r)` and uses `middleware.Auth(d.authService, gate)` everywhere it used `middleware.Auth(d.authService)`.
- **The open entries.** `{P}` is `/api/v1/{namespace}/projects/{projectKey}`, `{I}` is `{P}/items/{itemNumber}`, `{R}` is `/api/v1/repositories/{repoId}`, `{PR}` is `{P}/pull-requests/{repoId}/{number}`. Everything not listed here is closed.
  - `GET /api/v1/auth/me`, `GET /api/v1/users`, `GET /api/v1/projects`, `GET /api/v1/namespaces`, `GET /api/v1/items`, `GET /api/v1/search`, `GET /api/v1/memories/search`, `GET /api/v1/repositories`
  - `GET /api/v1/ci-runs`, `GET /api/v1/ci-runs/summary`, `GET /api/v1/ci-runs/{repoId}/{runId}`
  - `GET {R}/branches`, `/tree`, `/file`, `/search`, `/symbols`, `/symbols/find`, `/symbols/references`, `/memories/file`, `/memories/versions/{versionId}`
  - `GET /api/v1/user/agent-env`, `POST /api/v1/user/agent-pull-request`
  - `GET {P}`, `GET {P}/members`, `GET {P}/workflows/statuses`, `GET {P}/milestones`, `GET {P}/queues`, `GET {P}/labels`, `GET {P}/repositories`
  - `GET {P}/items`, `POST {P}/items`, `GET {I}`, `PATCH {I}`, `DELETE {I}`
  - `GET {I}/labels`, `POST {I}/labels`
  - `GET {I}/pull-requests`
  - `GET`, `POST {I}/comments`; `PATCH`, `DELETE {I}/comments/{commentId}`
  - `GET {I}/description-revisions`, `GET {I}/description-revisions/{revId}`
  - `POST {I}/split`
  - `GET`, `POST {I}/relations`; `DELETE {I}/relations/{relationId}`
  - `GET {I}/findings`, `GET {I}/blockers`, `GET {I}/events`
  - `GET`, `POST {I}/sub-items`; `POST {I}/sub-items/from-checkbox`; `PATCH {I}/sub-items/reorder`; `DELETE {I}/sub-items/{childId}`
  - `GET`, `POST {I}/repositories`; `DELETE {I}/repositories/{repoId}`
  - `GET`, `POST {I}/attachments`; `GET`, `PATCH`, `DELETE {I}/attachments/{attachmentId}`
  - `GET`, `POST {I}/time-entries`; `PATCH`, `DELETE {I}/time-entries/{timeEntryId}`
  - `POST {I}/agent-session/land`, `POST {I}/agent-session/push`
  - `GET`, `POST {P}/pull-requests`; `GET`, `PATCH {PR}`; `POST {PR}/close`, `/reopen`, `/github/retry`; `GET {PR}/events`, `/compare`; `GET`, `POST {PR}/comments`; `PATCH`, `DELETE {PR}/comments/{commentId}`; `POST {PR}/items`; `DELETE {PR}/items/{itemNumber}`

- [ ] **Step 1: Write the failing tests**
  - `TestRouter_EveryRouteClassifiedForAgents`: every entry of `walkRoutes` is in exactly one of the two maps, and every key of both maps is a route. The failure message names the route and says to add it to `agentClosedRoutes` unless an agent needs it.
  - `TestAgentRoutes_OpenListIsTheDesigns`: `len(agentOpenRoutes)` is 84, the count of the list above, and it holds `POST …/agent-session/land` and not `POST …/agent-session/send`, `POST …/pull-requests/{repoId}/{number}/merge`, `GET /metrics`, `POST /api/v1/user/api-keys`, `POST {P}/members`, `PATCH {P}`.
  - `TestAgentGate` (real router from `newRouter`, requests built by hand; Review Focus 1): open for `GET /api/v1/users`; closed for `GET /api/v1/users/search`, `GET /api/v1/users%2Fsearch` (with `RawPath` set), `GET /api/v1/nope`, `POST /api/v1/users`; open for `GET /api/v1/users/` if and only if chi routes that path to the same handler (assert what `Find` says and that the gate agrees with it).
  - `middleware`: `TestAuth_AgentKey_OpenRoutePasses`, `_ClosedRouteIs403WithKey`, `_NilGateRefuses`; `TestAuth_PersonKey_GateNeverAsked` and `TestAuth_JWT_GateNeverAsked` (a gate that fails the test if called).
- [ ] **Step 2: Run and see them fail. Step 3: Implement.** Fill `agentClosedRoutes` from the walk's output minus the open list.
- [ ] **Step 4: Run the `cmd/server` and `middleware` packages and `go build ./...`; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1610] An agent user's key reaches only listed routes, and a test fails on a route nobody classified`

### Task 12: An agent's key fetches and doesn't push (ADEVT-1610)

**Files:**
- Modify: `api/internal/service/git.go` (`Open`)
- Test: `api/internal/service/git_test.go`, `api/internal/handler/git_test.go`

**Interfaces:**
- Produces: in `GitService.Open`, when `push` and `info.IsAgent()`, `gitErr(http.StatusForbidden, "an agent's key can't push to Weaver yet")`, before the write-access answer. A fetch is unchanged.

- [ ] **Step 1: Write the failing tests** — `TestGitOpen_AgentKey_PushRefused` (403 with that message even with write access), `TestGitOpen_AgentKey_FetchAllowed`, and a handler test that a `git-receive-pack` request with an agent's key gets 403.
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Run both packages; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1610] The git server takes a fetch from an agent user's key and refuses its push`

### Task 13: The four switches (ADEVT-1610)

**Files:**
- Create: `api/internal/database/migrations/000129_project_agent_walls.up.sql`, `.down.sql`; `api/internal/service/agent_walls.go`, `api/internal/service/agent_walls_test.go`
- Modify: `api/internal/model/project.go`, `api/internal/repository/project.go`, `api/internal/service/project.go` (`Update`), `api/internal/handler/project.go`; `api/internal/service/agent_session.go` (`Land`, `Push`), `api/internal/service/workitem.go` (`Delete`, `DeleteComment`, `DeleteAttachment`), `api/internal/service/workitem_split.go` (the undo), `api/internal/service/pull_request_comment.go` (`DeleteComment`); the handlers' error mappers where they drop a keyed 403
- Test: handler tests beside each; `api/internal/repository/project_test.go` (query shape)

**Interfaces:**
- Produces:
  - Columns on `projects`, each `BOOLEAN NOT NULL DEFAULT true`: `agent_wall_merge`, `agent_wall_push`, `agent_wall_done`, `agent_wall_delete`.
  - `model.AgentWalls struct { Merge, Push, Done, Delete bool }` with JSON keys `merge`, `push`, `done`, `delete`; `model.Project.AgentWalls AgentWalls \`json:"agent_walls"\``; `model.AgentWallsPatch struct { Merge, Push, Done, Delete *bool }`. Every project read and `ProjectRepository.Update` carry the four columns.
  - `ProjectService.Update` gains a last parameter `walls *model.AgentWallsPatch` (nil changes nothing; a nil field leaves that switch). The project's response has `agent_walls`; its `PATCH` body accepts `agent_walls` with any subset of the four keys. The owner-or-admin check is the existing one.
  - `agent_walls.go`: `type AgentAct string` with `AgentActMerge`, `AgentActPush`, `AgentActDone`, `AgentActDelete`; `func requirePerson(info *model.AuthInfo, project *model.Project, act AgentAct) error`: nil unless `info.IsAgent()` and the act's switch is on, then the act's `agent_<act>_needs_person` error. A nil project with an agent caller is refused (fail closed).
  - Called first, after the project is loaded, in: `AgentSessionService.Land` (merge), `AgentSessionService.Push` (push), `WorkItemService.Delete`, `DeleteComment` and `DeleteAttachment`, and `PullRequestService.DeleteComment` (delete).
  - The split's undo closures call unexported delete paths that skip `requirePerson`, so an agent's failed split still cleans up.

- [ ] **Step 1: Write the failing tests**
  - `TestRequirePerson`: a table over the four acts with the switch on and off, for an agent (refused with the act's key when on, nil when off), a person and Loom Agent's key (`Kind` person; always nil), and an agent with a nil project (refused).
  - Handler tests with an agent user's key, each run with its switch on (403, the act's key, nothing done) and off (the act happens): land, push, delete an item, delete a comment, delete an inline comment, delete an attachment, delete a pull request's comment. For each, the same request by a person with the switch on succeeds.
  - `TestSplit_AgentKey_UndoRunsWithDeleteWallOn`: a split by an agent that fails after its first create leaves no new item and no relation.
  - `TestUpdateProject_AgentWalls`: a member's `PATCH` with `agent_walls` is 403; an owner's `{"agent_walls":{"push":false}}` answers `{"merge":true,"push":false,"done":true,"delete":true}` (Review Focus 5); a `PATCH` without the key changes none; `GET` on the project returns the four.
- [ ] **Step 2: Run and see them fail. Step 3: Write the migration and implement.** The down file drops the four columns.
- [ ] **Step 4: Check the project queries with `scripts/pg-scratch.sh`; run the `service`, `handler` and `repository` packages; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1610] A project's four "needs a person" switches, on by default, refuse the act to an agent user's key`

### Task 14: The status walls (ADEVT-1610)

**Files:**
- Create: `api/internal/service/agent_status_walls.go`, `api/internal/service/agent_status_walls_test.go`
- Modify: `api/internal/service/workitem.go` (`UpdateWithWarnings`, before the type-change block)
- Test: `api/internal/handler/workitem_agent_status_test.go` (new)

**Interfaces:**
- Consumes: `requirePerson`, `AgentActDone`.
- Produces, in `agent_status_walls.go`:
  - `type statusChange struct { OldWorkflow, NewWorkflow *model.Workflow; OldStatus, NewStatus, OldCategory, NewCategory string }`.
  - `func (s *WorkItemService) resolveStatusChange(ctx context.Context, project *model.Project, item *model.WorkItem, input UpdateWorkItemInput) (*statusChange, error)` (use the input type's real name). It resolves strictly: the workflow of the item's type and of the type after the request (the type's mapping; a missing mapping takes the project's default; any other lookup error, a project with no default, or a workflow that won't load is an error). The new status is `input.Status` when given; otherwise the item's status when the new workflow has a status of that name; otherwise the new workflow's initial status. Each category comes from its own workflow, and a failed category lookup is an error.
  - `func agentStatusWalls(info *model.AuthInfo, project *model.Project, c *statusChange) error` (pure): nil when the status name and the workflow are both unchanged. Otherwise `agent_moves_items_off` when either workflow has `AgentMovesItems` false. Otherwise, when the new category is done or cancelled and the status name or the category differs from before, `requirePerson(info, project, AgentActDone)`.
  - In `UpdateWithWarnings`: when `info.IsAgent()` and the request names a status different from the item's or a type different from the item's, call `resolveStatusChange`; an error there is `agent_status_unresolved`; then `agentStatusWalls`. A person's request never calls either.

- [ ] **Step 1: Write the failing tests**
  - `TestAgentStatusWalls` (pure, a table): same status and workflow, nil; `open`→`in_progress` on a workflow with moves on, nil; the same with moves off, `agent_moves_items_off`; `review`→`done` with the switch on, `agent_done_needs_person`, and off, nil; `open`→`cancelled` on, refused; `done`→`in_progress`, nil; `done`→`closed` (both done-category) on, refused; a type change keeping the status name `done-ish` that is in-progress in the old workflow and done in the new, switch on, refused (Review Focus 3); a type change from a workflow with moves off to one with moves on, `agent_moves_items_off`; a type change between two workflows with moves on that keeps an open status, nil.
  - `TestResolveStatusChange_Strict` (fakes): a mapping lookup that errors with something other than not-found is an error; a missing mapping takes the default; no default is an error; a failed category lookup is an error; a status missing from the new workflow resolves to its initial status.
  - Handler tests with an agent user's key, through `PATCH` on the item: to done with the switch on (403 `agent_done_needs_person`, status unchanged) and off (200); a move on a workflow with `agent_moves_items` off (403 `agent_moves_items_off`); a type-only change that lands in a done category (403); a workflow lookup that fails (403 `agent_status_unresolved`); a title-only update on a workflow with moves off (200). The same move to done by a person with the switch on (200), and by a person when the lookup fails (behaves as today).
- [ ] **Step 2: Run and see them fail. Step 3: Implement. Step 4: Run the `service` and `handler` packages; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1610] An agent user's status change is held to the done switch and its workflow's agent_moves_items, failing closed`

### Task 15: The switches' screen (ADEVT-1610)

**Files:**
- Create: `web/src/components/projects/AgentWallsSection.tsx`, `web/src/utils/agentWalls.ts`, `web/src/utils/agentWalls.test.ts`
- Modify: `web/src/api/projects.ts` (`Project`, `UpdateProjectInput`), `web/src/pages/ProjectSettingsPage.tsx` (General tab, above the Danger Zone), all nine files in `web/src/i18n/`

**Interfaces:**
- Consumes: task 13's `agent_walls` on the project and its `PATCH`.
- Produces:
  - `agentWalls.ts` (no client import): `type AgentWallKey = 'merge' | 'push' | 'done' | 'delete'`; `const AGENT_WALL_KEYS: AgentWallKey[]` in that order; `wallPatch(key: AgentWallKey, on: boolean): { agent_walls: Partial<Record<AgentWallKey, boolean>> }`.
  - `AgentWallsSection({ project, canEdit })`: the heading and four `Toggle` rows of the spec's section 10, each saving its one key on change through the project update mutation, with the inline green check on success and `getLocalizedError` on failure. A member sees the toggles disabled.
  - Strings, in all nine locales, under `projects.settings.agentWalls`: `title` "Agents need a person to"; `merge.label` "Merge", `merge.help` "Land a session's branch on its base. A pull request is always merged by a person."; `push.label` "Push", `push.help` "Push a session's branch to its origin. Opening a pull request is not a push."; `done.label` "Finish or cancel", `done.help` "Move an item to a done or cancelled status."; `delete.label` "Delete", `delete.help` "Delete an item, a comment or an attachment."

- [ ] **Step 1: Write the failing unit test** — `agentWalls.test.ts`: `AGENT_WALL_KEYS` is `['merge','push','done','delete']`; `wallPatch('push', false)` is `{ agent_walls: { push: false } }`.
- [ ] **Step 2: Run and see it fail. Step 3: Implement. Step 4: Run web lint, typecheck and Vitest; all pass.**
- [ ] **Step 5: Commit** — `[ADEVT-1610] Project settings show the four "agents need a person to" switches`

### Task 16: End to end (ADEVT-1609, ADEVT-1610)

**Files:**
- Create: `test/e2e/tests/admin/agent-users.spec.ts`
- Read first: `test/e2e/CLAUDE.md`, `docs/claude/e2e-one-spec-docker.md`, and `test/e2e/tests/admin/session-agents.spec.ts` for how a spec creates a session agent.

**Interfaces:**
- Consumes: everything above, through the browser.

- [ ] **Step 1: Write the spec**, one flow per test:
  - *An admin's session agent can be added to a project and shows marked*: create a session agent with a unique name; open a project's settings, Members; search its name; the result shows the "Agent" tag and offers Add, not an invite; add it; the list shows it with the tag and the role "Member" with no role select; the admin's Users list shows it with the tag and no role control.
  - *An agent can't be assigned or picked*: on an item of that project, the assignee picker doesn't list the agent; an API request assigning it answers 400 with `agent_not_assignable`.
  - *The four switches save*: in the project's General settings, the four toggles are on; turn Push off; reload; Push is off and the other three are on; turn it back on.
- [ ] **Step 2: Run that one spec in the Docker stack**, as the guide says, with `--workers=2`: `loom job run -d "E2E: agent users spec" --lock weaver-e2e --mem 4 -- nix develop -c <the guide's command for one spec>`. Expected: all tests pass.
- [ ] **Step 3: Run the specs this plan's changes can disturb**, the same way: `test/e2e/tests/admin/session-agents.spec.ts`, the project settings and members specs under `test/e2e/tests/projects/`, and the admin users spec. Fix what the new placeholder, tag or fields broke (a reworded `en.json` value means searching the specs for the old text).
- [ ] **Step 4: Commit** — `[ADEVT-1608] E2E: an agent is added to a project and shows marked, and the four switches save`

### Task 17: Docs and rules (ADEVT-1609, ADEVT-1610)

**Files:**
- Create: `docs/claude/agent-users.md`
- Modify: `docs/claude/INDEX.md`, the `CLAUDE.md` files with room (check with `cd tools && nix develop -c go run ./claudemd -root .. -v`; `api/CLAUDE.md` has under 300 bytes left, so a rule about the router goes in a new `api/cmd/server/CLAUDE.md` in the package-file shape, and one about the kind in `api/internal/service/CLAUDE.md`), `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`

**Interfaces:**
- Produces:
  - The guide, in the guides' shape (Symptom, Cause, Rule, procedure, traps, "What the gates won't tell you"): how to tell an agent from a person; the fence's list of sites, so a new sign-in path, mail path, membership path or "put a user here" path knows what to add; how to classify a new route and when to open one; how to add an act to a wall; that a wall fails closed; what later items change (ADEVT-1611, ADEVT-1616).
  - Rules, each in the rule shape with **Enforced** naming its test: classify every route in `agentOpenRoutes` or `agentClosedRoutes` (`TestRouter_EveryRouteClassifiedForAgents`); tell an agent from a person by the kind, never by email (**Convention**); check a wall in the service with `requirePerson`, first, and fail closed (`TestRequirePerson` for the helper, **Convention** for a new act); refuse an agent user at `generateJWT` and never sign around it (`TestGenerateJWT_RefusesAnAgentUser`).
  - `docs/ARCHITECTURE.md`: a short section on agent users (the kind, the user's tie to its agent, the route gate's place in `middleware.Auth`, the switches). `RELEASE_NOTES.md`: what an admin and a project owner see, the two migrations, and that the user search now lists agents.

- [ ] **Step 1: Write the guide, the rules and the two doc sections.**
- [ ] **Step 2: Run the docs lint** — `loom job run -d "docs lint" --mem 3 -- nix develop -c make lint-docs` (run `npm ci` in `web/` first if the lint reports `web/node_modules` missing). Expected: pass, with every budget met.
- [ ] **Step 3: Commit** — `[ADEVT-1608] Docs: agent users, the fence, the route list and the walls`
