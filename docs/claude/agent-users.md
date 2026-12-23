# Agent users: the fence, the route list and the walls

**Symptom:** an agent that signs in, gets mail, is put on call or made a project admin; a route an agent user's key reaches though nobody meant it to; a new route that answers an agent 403 `agent_route_closed`; `TestRouter_EveryRouteClassifiedForAgents` failing on a new route; an act a project keeps for people that an agent does anyway, or one refused to an agent whose switch is off.

**Cause:** every session agent has a user of kind `agent`, which is a row in `users` like any person's and can be a project member. Only the kind tells the two apart. What an agent user may not do is code in many places: the fence (never treated as a person), the route list (where its API key goes), the four switches and the workflow's `agent_moves_items` (what it may not do where it can go). Nothing compiles between a new path and these.

**Rule:** read the kind, refuse by name at each entry, keep a new route closed, and refuse an agent when you can't tell whether a wall applies.

The design is `docs/superpowers/specs/2026-12-22-agent-users-identity-and-walls-design.md`.

## Telling an agent from a person

| Where | Ask |
|---|---|
| A user row in hand | `model.User.IsAgent()` |
| The caller | `model.AuthInfo.IsAgent()` (a nil `AuthInfo` is not an agent) |
| SQL | the `users.kind` column, `'person'` or `'agent'` |
| An API response | `"kind"`, always present, and `"agent_icon"`, omitted for a person |
| The web app | `isAgent` (`web/src/utils/userKind.ts`) |

- **Never by email.** An agent's address is `agent-<agent id>@agents.weaver.local` (`model.AgentUserEmail`), but a person may hold an address on a reserved domain. The mail sender's domain check is the one place that reads it.
- **Loom Agent is a `person`.** Hands-on sessions run on its key, and no fence or wall applies to it. The rules that find it by email are about Loom Agent itself; three of them are about "the writer is an agent" and also read the kind (`AgentEnvService.manage`, `planStartFor`, `MemoryService.author`).
- **An `AuthInfo` has a kind only when its builder copies one.** `ValidateAPIKey` copies the user's. A JWT's is empty, since none is signed for an agent, and a system key's is empty. Code that builds an `AuthInfo` from a user row sets `Kind: user.Kind`, and code that rebuilds the caller's copies `info.Kind`; without it `IsAgent()` is false and every fence and wall lets the agent through.

## Where the user comes from

`AssistantAgentRepository` (`api/internal/repository/assistant_agent.go`) writes the agent and its user in one transaction: create makes both, a rename renames both, delete deactivates the user and keeps it, with its project memberships, so its name still resolves where it wrote. A chat agent gets no user. The icon stays on the agent's row and is joined in when a response marks the user.

Migrations seed session agents with plain SQL, so `EnsureAgentUsers` runs at every API start (`api/cmd/server/main.go`) and gives a user to a live session agent that lacks one, renames one that differs and deactivates a deleted agent's. It never reactivates: an admin may have disabled a live agent's user on purpose. A seeding migration therefore writes no user. The worker also runs migrations and does not run this step.

## The fence

A refusal a signed-in caller or a key receives is a keyed error (git's push refusal is plain text). A path anyone can call without signing in (login, both password reset steps, the OAuth callback) answers an agent's address as it answers an account that can't use that path, so it never says which addresses are agents.

| What an agent user can't do | Where it is refused |
|---|---|
| Be signed a token, by any path | `AuthService.generateJWT` |
| Sign in with a password | `AuthService.login` |
| Sign in with OAuth, by a linked account or a matched email (which links nothing) | `AuthService.findOrCreateOAuthUser` |
| Ask for or use a password reset; change its password | `RequestPasswordReset`, `ResetPasswordWithToken`, `ChangePassword` (`api/internal/service/auth.go`) |
| Have its password reset by an admin | `AdminService.ResetUserPassword` |
| Have its role or limits changed, or be enabled once its agent is deleted | `AdminService.UpdateUser` (disabling is allowed) |
| Mint an API key | `AuthService.CreateAPIKey` |
| Be mailed | `email.Sender.Send` drops both reserved domains, sends nothing and reports no error |
| Hold a project role but member | `agentProjectRole`, in `ProjectService.AddMember` and `UpdateMemberRole`, `AdminService.AddUserToProject` and `UpdateUserProjectRole` |
| Accept a project or namespace invite; create a project or a namespace | `agentCallerNotAllowed`, in `AcceptInvite`, `AcceptNamespaceInvite`, `ProjectService.Create`, `CreateNamespace` |
| Be a namespace member | `agentNotAllowed`, in `AddNamespaceMember` and `UpdateNamespaceMemberRole` |
| Be on a team, in an on-call rotation or override, on an escalation level, or a queue's default assignee | `agentNotAllowed` or `refuseByID`, in the team, on-call, escalation and queue services |
| Watch an item: put there by someone (at create or after), or by itself | `WorkItemService.AddWatcher`, the create's watcher list, `ToggleWatch` |
| Be assigned an item (not yet) | `agentNotAssignable`, on create and in `UpdateWithWarnings` |
| Start a session, manage agent environment variables | `planStartFor`, `AgentEnvService.manage` |
| Push to Weaver's git server (it may fetch) | `GitService.Open` |

The counts of users (the admin's statistics, the fallback owner of the default namespace) count people only.

The admin's user responses carry `agent_deleted` for an agent's user whose agent was deleted (`adminUserResponse`; `userColumns` reads `a.deleted_at IS NOT NULL`). Admin → Users draws the "Disabled" badge in place of Enable when `canEnable` (`web/src/utils/userKind.ts`) is false.

The helpers are in `api/internal/service/agent_user_rules.go`.

### Adding a path the fence must cover

1. **A sign-in path:** sign its token with `generateJWT`, which covers it, and also refuse before the path does anything, so a refused request links no account and sets no password. Answer as for an account that can't use the path if a stranger can call it.
2. **A mail:** send it through `email.Sender.Send`. A second SMTP client mails agents.
3. **A membership write:** call `agentProjectRole` before the write; where the caller is the one joining or creating, `agentCallerNotAllowed`.
4. **A path that puts a user somewhere by id** (a new picker's route, a mention, a subscription): `refuseByID` with `agentNotAllowed`. The service needs a `UserReader`. Run it after the caller's access and the target's membership are checked, so the refusal tells a stranger nothing; a read that fails refuses.
5. **A path that acts for the caller as a person** (their keys, profile, devices, settings): its route stays closed (below), and `CreateAPIKey`-like acts also refuse in the service.
6. **A response that names a user:** send `kind` and `agent_icon` (join `users.kind` and the agent's icon), and draw it with `UserName` (`web/src/components/ui/UserName.tsx`). The portal's responses and memory history are not marked, by design.
7. **A picker of a person** in the web app (assignee, watcher, team, rotation, escalation level, queue default, the bulk "Assign to" selects on list pages): offer only `pickablePeople` (`web/src/utils/userKind.ts`). The API refuses an agent there, so a picker that forgets it offers a choice that only errors. Filters keep agents.

Add a handler test that sends the request with an agent user as the caller or the target.

## The route list

`middleware.Auth(authService, gate)` asks the gate about a request only when it carries a valid user API key whose user is an agent. The gate (`agentGate`, `api/cmd/server/agent_routes.go`) finds the request's pattern with chi's `Find`, on the path chi routes on (the escaped one when the URL has one), and passes it only when `agentOpenRoutes` holds `METHOD /pattern`. A closed or missing pattern is 403 `agent_route_closed`, logged with the caller. The key's read or write permission is checked after it.

Open means only that the request reaches its handler: the service still applies the agent's role in the project, so a member's rights are what an agent gets on an open route.

### Classifying a new route

1. Register it in `newRouter` (`api/cmd/server/router.go`), or in the `ScopeRoutes` it calls.
2. Add it to `agentClosedRoutes`, unless an agent needs it to work items. Write the pattern as `routeKey` does: no trailing slash.
3. Raise the route count in `TestRouter_BuildsAndWalks`.

### Opening a route

Opening widens the wall, so it is a decision, not a fix for a failing call. Closed by design: admin, namespace and project-setting writes, membership, keys, profile, push devices, the inbox, watchers, every `agent-session` route but land and push, pull request merge, memory writes, the assistant, the portal, `/metrics`.

1. Read the service behind it for what a member can do there. An act a switch covers calls `requirePerson`; a user id it takes is refused for an agent; a user it names is marked.
2. Move the entry to `agentOpenRoutes`, and raise the count in `TestAgentRoutes_OpenListIsTheDesigns` together with the design's table.

## The walls

A project has four switches, `merge`, `push`, `done` and `delete`, each on by default: the columns `agent_wall_merge`, `agent_wall_push`, `agent_wall_done` and `agent_wall_delete` on `projects` (migration `000130_project_agent_walls`), `model.AgentWalls` on `model.Project`, `agent_walls` in JSON. The project's `PATCH` sets the ones it names (owner or admin) and leaves the rest, and its read returns all four. The screen is `web/src/components/projects/AgentWallsSection.tsx`. While a switch is on, the act is refused to an agent user with a 403 that says it needs a person.

| Switch | Refused while on |
|---|---|
| Merge | landing a session's branch (`AgentSessionService.Land`) |
| Push | pushing a session's branch (`AgentSessionService.Push`) |
| Done or cancelled | a status change that ends in either category |
| Delete | deleting an item, a comment, an attachment or a pull request's comment |

- Merging a pull request refuses every API key whatever the Merge switch says.
- Opening a pull request is not a push: it stays open with the Push switch on. The switch covers only asking loom to push a session's branch. For a repository on GitHub with mirroring on, an agent that opens a pull request, or retries its send to GitHub, still gets the head branch sent to GitHub (never the base), and the worker sends the branch's later commits while the pull request is open.
- Done or cancelled compares the item before and after the whole request: a new done or cancelled status, or a new category, so a change of type is covered too.
- A split's undo of what it just made is not walled, and neither is Weaver's own move to a merged status, made as a system actor.
- The Delete switch covers those four alone: an agent still removes a relation, a time entry, a sub-item link or a linked repository.

`requirePerson` also refuses an agent when the project's switches were never read. Only the repository's scan sets `model.Project.AgentWallsLoaded`, so a new query that fills a `model.Project` selects `projectColumns` and reads them with `scanProjectRow` (`api/internal/repository/project.go`); a project filled any other way refuses every agent each walled act, whatever its switches say.

`agent_moves_items` is the other wall: an agent's change of status, or of type where the type changes the workflow, is refused when the workflow before or after has it off. `UpdateWithWarnings` makes one call, `checkAgentStatusChange`, before it writes or records anything; behind it are `resolveStatusChange` and `agentStatusWalls` (`api/internal/service/agent_status_walls.go`), pinned by `TestAgentStatusWalls` and `TestResolveStatusChange_Strict`. For a hands-on session the setting stays prompt text.

**A wall fails closed.** When Weaver can't tell whether it applies, an agent user is refused: the item's workflow and the status's category are resolved strictly for an agent (a type with no workflow of its own takes the project's default; any other failure refuses), where a person's request goes on as before.

### Adding an act to a wall

1. In the service function that does the act, call `requirePerson(info, project, act)` (`api/internal/service/agent_walls.go`, pinned by `TestRequirePerson`) once the project is loaded and the caller's access to it is checked (so an outsider still gets the usual 404), before anything is written or sent. A check in the handler or a middleware misses the next route to the same act.
2. Send the error through `writeErrorFromService`, or check that the handler's own mapper keeps the error key on a 403; several write a bare "insufficient permissions".
3. The route must be in `agentOpenRoutes`, or the gate refuses it before the wall is asked.
4. Test through the handler with an agent user's key: refused with the switch on, done with it off, and a person's and Loom Agent's requests unchanged.

A new switch also needs a column (a migration, default on), a field of `model.AgentWalls` and of its patch, its place in the project's columns, scan and update, its case in `requirePerson`, an error key and a label and help text in every locale, and its key in `AGENT_WALL_KEYS` (`web/src/utils/agentWalls.ts`), from which the settings section draws the toggles.

## What later items change

- **ADEVT-1611 (keys, assignment, instances).** A session start mints its key through `AuthService.CreateAPIKey`, which refuses an agent user, so an instance needs its own mint path. The assignee refusal becomes the hand-off and agents enter the assignee picker. Land, push and the session reads are held to the key's own instance, and the session reads open. Migration `000129`'s down deletes agent users and their memberships and will stop on a foreign key once an agent user has written anything; nothing lets one write before this item, so fix the down with it.

  A hand-off will also meet these:

  - `UserPicker` (`web/src/components/ui/UserPicker.tsx`) serves the assignee and the on-call override (`web/src/components/OncallTab.tsx`). Dropping its `pickablePeople` to offer agents as assignees would offer them for on-call too, so it needs a prop.
  - The project member list returns disabled users and doesn't say so (`listProjectMembersQuery`), so a deleted agent that is still a member would be offered as an assignee.
  - No agent has ever been an assignee, so the places that show one are untried with an agent: the narrow name boxes in `SubItemList`, `WorkItemMobileCard` and `InboxPage`, the assignee filter's options and the graph's take-over question.
  - An agent's key can link any item of its project to a pull request, and Weaver's move of the linked items after a merge has no wall (`api/internal/service/pull_request_item_moves.go`). The design exempts that move; which items an instance may link is open for this item's design.
  - Migration `000129`'s down followed by its up loses agents' memberships, and `EnsureAgentUsers` then makes each live agent a new, active user, so one an admin had disabled is on again.
  - The disable confirmation (`admin.users.disableConfirmBody`) tells an admin the user "will not be able to log in", which an agent never could.
  - The MCP tool definitions are 25 bytes under their size target (`maxDefinitionBytes`, `mcp/server_test.go`), so tools added to an instance's tool set need room made for them.
- **ADEVT-1616 (the git server).** "An agent may not push" becomes "may push its own instance's branch".

## Traps

- **A path or method that matches no route is answered by the router, not the gate.** chi runs a group's middleware on its endpoints alone, so an unknown path is 404 and a wrong method 405 before any key is read, the same for every caller. Don't expect `agent_route_closed` there; `TestAgentKey_ThroughTheRealRouter` pins what a client gets. The gate's own refusal of an unmatched request (`TestAgentGate`) is its fail-closed answer when asked directly.
- **A nil gate refuses every agent.** A new `middleware.Auth` call that passes nil, or a second router without `agentGate`, answers agents 403 even on an open route.
- **A route outside `middleware.Auth` is listed in `agentClosedRoutes` but never gated.** The git routes authenticate in `GitService`, which has its own kind check. A new route that reads a key itself needs one too, and the walking test passes without it.
- **The status walls sit on an item's `PATCH` alone,** the only route where an agent's key can change an existing item's status. A new path that changes one goes through `UpdateWithWarnings`, or has no wall.
- **An agent that names a status the workflow lacks gets 403 `agent_status_unresolved`,** where a person gets 409: the strict check can't find its category.
- **`agent_moves_items` does not limit creation.** An agent can create an item on such a workflow, in a todo or in-progress status, never done or cancelled.
- **An agent's update writes what its check resolved.** `checkAgentStatusChange` returns the change it let through, and the type-change and status blocks of `UpdateWithWarnings` take the workflow (through `updateWorkflowID`), the status and the categories from it. Keep it so: looking them up again can fall back to the project's default workflow and write what nothing checked. `TestUpdate_AgentWritesTheCheckedChange` and `TestUpdate_AgentStatusChange_ChecksRunOnTheCheckedWorkflow` pin it. An agent's create resolves strictly too (`agentStartingStatus`, pinned by `TestCreate_AgentResolvesTheWorkflowStrictly`): a workflow or initial status that can't be read refuses it with `agent_status_unresolved`. Only a person's create and update are lenient.
- **A column added to `userColumns` from the agent join also goes in the `GROUP BY` of `searchUsersQuery`** (`api/internal/repository/user.go`). Without it Postgres refuses the user search, which only a `TestDB_*` run shows.
- **A rebuilt `AuthInfo` keeps the caller's kind.** The portal's elevated calls (`portalElevatedInfo`, `UpdatePortalTicket`) build a fresh one with an admin's role; one that dropped the kind would lift every fence and wall behind it.
- **The mail sender parses the recipient,** so `Name <x@agents.weaver.local>` is dropped too, and a test email to a reserved address reports success without sending. This also drops mail to an OAuth user whose provider gave no verified address.

## What the gates won't tell you

- Whether a route belongs in the open list. The walking test only asks that it is in one list.
- Whether an open route's service has an act that should be walled, or takes a user id that should refuse an agent.
- An `AuthInfo` built without the kind, or a new sign-in, membership or picker path with no refusal: each passes every test.
- No key for an agent user can be made outside a test yet, so no E2E spec drives a wall as an agent; the handler tests are what hold them.
