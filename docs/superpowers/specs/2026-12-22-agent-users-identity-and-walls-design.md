---
status: approved
item: personal/ADEVT-1609, personal/ADEVT-1610
epic: personal/ADEVT-1608
repository: aidan-bailey/weaver
commit: 1970742
path: docs/superpowers/specs/2026-12-22-agent-users-identity-and-walls-design.md
---

# Agent users: the identity and the walls

Batch 1 of ADEVT-1608. It designs two build items together:

- **ADEVT-1609, the identity:** every session agent has a user of its own.
- **ADEVT-1610, the walls:** what an agent user's key may do is decided by Weaver's API.

The umbrella spec is `docs/superpowers/specs/2026-12-17-agent-users-design.md` (sections 1, 2
and 6). This design must agree with it. Where the code has moved since the umbrella was written,
this document says so and says what it does instead.

## Why

Aidan wants to assign an item to an agent and have it done. Before an agent can be assigned
anything, two things must be true, and neither is today:

- An agent is somebody. Today a session agent is a profile; what a session writes carries one
  shared name, Loom Agent.
- What an agent may do holds whatever its prompt says. Today a session's key can do anything a
  member's own key can.

Both land before any agent can be started by assignment (the umbrella's call 41). After this
batch an agent can be added to a project and seen there, and nothing can run as it yet.

## Words

The umbrella's words stand: agent user, session agent, instance, hand-off, wall, hands-on
session. Three more:

- **Kind:** a user is a `person` or an `agent`. It is a column, and it is the only thing that
  tells them apart.
- **The fence:** the refusals that keep an agent user from being treated as a person.
- **The route list:** the routes an agent user's key may reach.

## Goals

- Every session agent has a user of kind `agent`, made with the agent and kept in step with it.
- A project owner or admin can find an agent and add it to their project as a member.
- An agent is shown marked as an agent wherever a user's name is shown.
- An agent user can't sign in, be mailed, be put on call, or hold any role but member.
- An agent user's key reaches only listed routes, and a new route is closed to it until someone
  classifies it.
- A project has four switches, all on: merge, push, done or cancelled, delete. While one is on,
  Weaver refuses that act to an agent user's key.
- A workflow whose agents don't move items refuses an agent user's status change.

## Non-goals

- **Keys for agent users, assignment and instances.** They arrive with ADEVT-1611. In this batch
  an agent user's key exists only in tests.
- **Anything about a hands-on session.** Its key is Loom Agent's, and no wall applies to it.
- **Tools that merge or push.** The session tool set is shared with hands-on sessions, which
  must not change. An instance's tool set is ADEVT-1611's to decide.
- **A key held to its own instance.** Nothing ties a key to a session until ADEVT-1611.
- **Walls at the git server beyond one rule** (section 8): ADEVT-1616.
- **Fixing ADEVT-1617 and ADEVT-1619 for people.**
- **The Agents page, the agent's cap and its stop switch.**

## Anti-goals

- **A place that tells an agent by its email.** Every check reads the kind.
- **A fence with a gap nobody finds.** Where the code has one place everything passes through
  (signing a token, sending mail), the refusal is there, so a path added later is covered.
- **A wall that fails open.** When Weaver can't tell whether a wall applies (a workflow that
  won't resolve, a route nobody classified, no route list wired), an agent user is refused.
- **A change for people or for Loom Agent.** No person's request and no hands-on session's
  request is answered differently after this batch, except that the user search also lists
  agents.

## Constraints (from the code)

Weaver at `1970742`. Paths are under `api/internal/` unless they say otherwise. Two recons
checked these; their inventories are the plan's starting lists.

### Users and sign-in

- **One function signs every browser token**: `AuthService.generateJWT` (`service/auth.go`),
  with the user row in hand. Five paths call it: login, refresh, the email verification that
  creates a user, the password reset, and the OAuth callback.
- **`ValidateAPIKey` loads the user row on every key request**, so carrying the kind costs no
  query. `ValidateJWT` reads claims only.
- **Four paths set a password**: the reset by token, `ChangePassword` (which sets one without
  the old password when the user has none), `AdminService.ResetUserPassword`, and the creates.
- **`AdminService.UpdateUser`** changes any user's global role, active flag and limits.
- **`findOrCreateOAuthUser`** signs in a linked account's user, and links a verified email to
  the user who holds it.
- **A user's own key can mint more keys**, edit its profile and avatar, register a phone for
  push, accept an invite and create a project or a namespace.

### Mail

- **One function sends every mail**: `email.Sender.Send` (`email/email.go`). It returns an error
  when SMTP is off. Nothing checks whom it mails.
- **The reserved domain is a literal**: `oauth.weaver.local`, in `findOrCreateOAuthUser`.

### Membership

- **Six service paths write a project membership**: `ProjectService.AddMember`,
  `UpdateMemberRole`, `AcceptInvite` and `Create` (the creator becomes the owner), and
  `AdminService.AddUserToProject` and `UpdateUserProjectRole`. Four more write a namespace
  membership.
- **The user search finds only people who share a project with the caller**, 20 at most, by
  name (`UserRepository.Search`). An agent in no project is found by nobody but the admin's
  list.
- **The web's add-member box offers an email invite** for a user outside the project's namespace
  (`web/src/components/UserSearchInput.tsx`).
- **Teams take a project member; an on-call override takes a project member; an escalation level
  takes any user that exists; a queue's default assignee takes any id.**

### Names

- **Most names are resolved in the browser from the project's member list.** A comment, an
  attachment and a time entry carry only an id.
- **About 25 response shapes carry a user's name.**
- **`users.avatar_url` holds a storage key or a URL**, never an icon's name. An agent's icon is
  a name from `assistant.AgentIcons`.

### Session agents

- **Creating one is a single insert with no transaction**, and the agent service holds no user
  repository. Only a system admin may create, change or delete one.
- **A delete is a soft delete.** Nothing restores an agent but migration `000122`, which revives
  its own row on a re-upgrade after a rollback.
- **Migrations seed agents without the service** (`000122`, and ADEVT-1615's to come).

### The router

- **Every route is registered inline in `main()`** (`api/cmd/server/main.go`): 423 method and
  path pairs. No function builds the router, and no test walks it.
- **Route groups can't carry the list.** Land, push, send and answer sit under
  `items/{n}/agent-session`. The reads an agent needs (members, statuses, milestones, queues,
  labels) sit inside the groups that hold their settings.
- **chi fills a request's route pattern as it descends**, so a middleware sees the whole pattern
  only after the handler ran. `Mux.Find` (chi v5.2.5, the pinned version) answers the pattern
  for a method and a path before anything runs. chi routes on a request's raw path when it has
  one, so a lookup must be given the same path chi will route on.
- **`git push` never passes `middleware.Auth`.** The git routes authenticate in
  `GitService.Authenticate` with the same `ValidateAPIKey`.
- **The portal's handlers rebuild the caller** as an admin with no key (`portalElevatedInfo`).

### The four acts

- **Merge.** Since ADEVT-1785, `PullRequestService.Merge` refuses every API key and merges on
  GitHub. The umbrella's claim that a session's key can merge a pull request no longer holds.
  `AgentSessionService.Land` is the one merge a key can still make.
- **Push.** `AgentSessionService.Push` asks loom to push a session's branch. Since ADEVT-1785,
  opening a pull request also makes Weaver send that pull request's head branch to GitHub, and
  so does retrying its GitHub send.
- **Done or cancelled.** One function writes an item's status: `UpdateWithWarnings`
  (`service/workitem.go`). When the item's workflow can't be resolved it skips the transition
  check and the category lookup, and writes the status anyway.
- **Delete.** Four deletes fall under the switch: the item, a comment (an inline comment is the
  same route), an attachment and a pull request's comment. A split undoes itself with the item
  and relation deletes, as the caller.
- **`agent_moves_items` is read to shape a prompt and to pick a default workflow.** Nothing
  enforces it.
- **A project has no settings table.** Its settings are columns, written by `PATCH` on the
  project, which needs an owner or admin.

## Approaches

### How the fence is held

- **A. At the one place everything passes, and by name at each entry (picked).** `generateJWT`
  refuses the kind, so every sign-in path is covered, today's and tomorrow's. Each entry also
  refuses first, so a refused request does nothing on the way (no account linked, no password
  set). ADEVT-1609 asks for a test of each path, and this gives each a refusal to test.
- **B. At each entry only.** No shared function changes. A sixth sign-in path added later signs
  an agent in, and no test fails.
- **C. Agents kept out of `users`.** The umbrella ruled it out (its approach A).

### How an agent gets its user

- **A. With the agent, in one transaction, and a check at startup for rows the service didn't
  make (picked).** An admin's create makes both or neither. Migrations seed agents with plain
  SQL, so the API, once it has migrated, gives a user to every live session agent that lacks
  one. A seeding migration needs to know nothing about users.
- **B. A backfill in this batch's migration, and user SQL in every seeding migration after it.**
  No startup step. But `000122` is frozen and revives its row with no user, and ADEVT-1615's
  migration would copy the user's SQL by hand.
- **C. On first use**, when someone adds the agent to a project. The admin's list and the search
  would have nothing to show until then.

### How the route list is written

- **A. One table, an entry for each method and path, checked where the key is validated
  (picked).** "What can an agent reach" is answered by one file. A test walks the real router
  and fails on a route with no entry, and on an entry with no route.
- **B. A marker where each route is registered.** The class sits beside the route, but 423
  registrations change, and the walking test has to recognise a marker among a route's
  middlewares.
- **C. A rule for each route group.** Fewer lines. The code rules it out: the groups mix what an
  agent needs with what it must not reach.

### Where a wall is checked

- **A. In the service (picked).** `api/CLAUDE.md` puts every rule about who may act in the
  service, and the service already receives the caller. A second route to the same act is
  covered.
- **B. In a middleware for each walled route.** It can't know an item's new status category, and
  a route added later to the same act is open.

### Where the switches are stored

- **A. Four columns on `projects` (picked).** A project's settings are columns today, and the
  project `PATCH` already checks for an owner or admin.
- **B. A settings table.** Nothing else would use it.

## Design

### 1. A user for each session agent

- `users` gains a kind, `person` or `agent`, `person` by default, and a reference to the
  agent's row. An agent user has the reference and a person has none; the database holds both
  halves of that, and one agent has at most one user.
- Its email is `agent-<the agent's id>@agents.weaver.local`. The id never changes, where a
  deleted agent's key can be taken by a new agent. `agents.weaver.local` joins
  `oauth.weaver.local` as a reserved domain, and both become named constants in one place.
- Its name is the agent's name. It has no password, its global role is `user`, and it is active.
- **Creating a session agent creates its user in the same transaction.** The repository owns
  the transaction; the service calls one method.
- **Renaming the agent renames the user**, in the same transaction as the agent's update.
- **Deleting the agent deactivates the user**, in the same transaction. The row stays, and so do
  its project memberships, so its name still resolves where it wrote.
- **At startup, after migrations, the API brings users into line with agents**: a live session
  agent with no user gets one, a user whose name differs is renamed, and a deleted agent's
  active user is deactivated. It never reactivates a user: an admin may have deactivated a live
  agent's user on purpose. Two API processes starting together make one user, not two.
- A chat agent gets no user.
- The icon is not copied onto the user. A response that marks an agent reads the icon from the
  agent's row, deleted or not, so a deleted agent keeps its picture in history.

### 2. The fence

Each refusal reads the kind. A refusal that a signed-in person or a key receives carries its
own error key. A path anyone can call without signing in (login, the reset request, the reset
by token, the OAuth callback) answers an agent user's address exactly as it answers an account
that can't use that path today, so it never tells a stranger which addresses are agents.

**Sign-in**

- `generateJWT` refuses an agent user. Nothing that reaches it can sign one in.
- Each of these also refuses before it does anything: the OAuth sign-in when the linked account
  or the matched email is an agent user's (it links nothing), the password reset request and
  the reset by token, `ChangePassword`, and `AdminService.ResetUserPassword`.
- `AdminService.UpdateUser` refuses to change an agent user's global role or its limits. It may
  deactivate one (the umbrella's harder stop). It may reactivate one only while its agent is
  not deleted.
- `AuthService.CreateAPIKey` refuses an agent user, so its key can't mint keys.

**Mail**

- `email.Sender.Send` drops a message to an address on a reserved domain: it sends nothing and
  reports no error. The check comes before the SMTP check. This also drops mail to an OAuth
  user whose provider gave no verified address; that mail fails today.

**Where an agent can't be put**

- A team, an on-call rotation, an on-call override, an escalation level, an item's watchers
  (the create's list and the add), a queue's default assignee, and a namespace's members.
- An agent user can't accept an invite, create a project or create a namespace.

**Not assignable yet**

- Both assignee checks (`WorkItemService.Create` and `UpdateWithWarnings`) refuse an agent user,
  with an error key. ADEVT-1611 replaces this refusal with the hand-off.

### 3. Membership

- **An agent user's project role is member.** One check, called by all six paths that write a
  project membership, refuses any other role for the kind. The two paths where the agent itself
  would act (accepting an invite, creating a project) refuse the kind outright.
- **Finding an agent.** The user search returns the people who share a project with the caller,
  as today, and the active agent users that match the same query. The agents are a set of their
  own with a cap of their own, so they never push a person out of the 20. Agents are system-wide
  by the umbrella's design, and the Start dialog already shows their names to anyone who can
  start a session.
- A project owner or admin adds an agent through the existing add-member route, with its id.
  The web's add box applies one chosen role to everyone staged; for an agent it always sends
  member.
- When a name matches a person and an agent, the MCP's lookup by exact name reports both, as it
  does for two people today. Neither wins silently.
- Removing an agent from a project removes the membership, as for a person. Stopping its
  instances there is ADEVT-1611's.

### 4. The mark

- A response that names a user says its kind and, for an agent, its icon. In this batch: the
  signed-in user (`/auth/me`), the user search, the admin's user list, the project's member
  list, an event's actor, an item's reporter, a sub-item's and an inbox entry's assignee, and a
  pull request's author.
- Not marked: the portal's responses, which are a customer's view (as the "via" mark is never
  shown there), and memory history, where an agent's write is recorded as Claude's.
- **The web shows an agent with its icon in place of initials and an "Agent" tag beside its
  name**, through one shared component. It is used where the member list, the user search and
  the admin's list show a user, and where an author or an assignee is shown: comments, the
  activity, the reporter and the assignee in an item's sidebar and in lists, sub-items, the
  inbox, the graph's card, attachments, time entries and pull requests.
- Every picker of a person leaves agents out in this batch: the assignee, the watchers, a
  team's members, an on-call rotation and override, an escalation level and a queue's default
  assignee. None can take one. ADEVT-1611 puts agents in the assignee picker.
- **MCP.** `find_users` and the member list of `get_projects` mark an agent. Resolving a user by
  email or exact name is unchanged.

### 5. Loom Agent's rules

Eight rules find Loom Agent by its email. Three of them are about "the writer is an agent" and
now also apply to the kind:

- `AgentEnvService.manage` refuses an agent user, as it refuses Loom Agent.
- `planStartFor` refuses an agent user's start of a hands-on session outright. That is wider
  than Loom Agent's rule, which only stops it naming an agent or picking variables: a hands-on
  session is a person's, and only assignment starts an agent's work.
- The memory store records an agent user's write as Claude's.

The transition trigger already skips every mover with a key. The other lookups (the session
start's own user, the admin's loom status, loom's memory sync key, the workspace set-up check,
transition output comments) are about Loom Agent itself and stay as they are. Loom Agent's kind
is `person`: no wall and no fence applies to it, as the umbrella says.

### 6. How a request is known to be an agent's

- `ValidateAPIKey` copies the user's kind into `model.AuthInfo`. A token is always a person's,
  since none is ever signed for an agent. A system key acts as the admin who made it.
- Everything below reads the kind from there.

### 7. The route list

- **The router moves out of `main()`** into a function in the same package that takes the
  handlers and returns the router. It is a refactor with no change in behaviour, and its own
  commit.
- **The list is one table**: each method and path pattern, open to an agent user or closed.
- **The gate is in `middleware.Auth`**, where the key is validated. For an agent user it finds
  the request's pattern with the router's `Find`, and refuses a pattern that is closed or
  missing. `Auth` built with no gate refuses every agent user.
- **The test** builds the real router, walks it, and fails on a route with no entry and on an
  entry with no route.
- **Open** (the reads and writes a member needs to work items):

| Area | Open to an agent user |
|---|---|
| Itself and the directory | `/auth/me`; the user search; the lists of projects and namespaces |
| A project | reading the project and its members, statuses, milestones, queues, labels and repositories |
| Items | list, create, read, update, delete (walled); labels; sub-items; relations; linked repositories; the split; events, findings and description revisions (read); blockers |
| Comments, attachments, time entries | read, write, delete (comments and attachments walled) |
| Search and code | the global item list and search; the list of repositories; a repository's branches, tree, file, search, symbols and code graph; CI runs (read) |
| Pull requests | read, open, edit, close, reopen, comment, link and unlink items, retry the GitHub send; the session's own `agent-pull-request` |
| Memories | search, and reading a file and a version |
| Its session | `GET /user/agent-env`; landing and pushing the item's session (both walled) |

- **Closed**: everything else. Among it: every admin, namespace, project-setting, member,
  workflow, queue, team, on-call, escalation, saved-search, invite and label-definition write;
  API keys, the profile and push devices; the inbox; watchers; every other `agent-session`
  route (start, send, answer, close, and all the reads); the session lists; merging a pull
  request; memory writes and proposals; Send to GitHub; GitHub issues; the portal; the
  assistant; `/metrics`.
- **The git routes** have their own rule, in `GitService`: an agent user's key may fetch what
  its memberships let it read, and may not push. ADEVT-1616 replaces "may not push" with "may
  push its own instance's branch".
- **A refusal** is a 403 with one error key, whatever the route.

### 8. The four switches

- A project has four switches, each on by default: merge, push, done or cancelled, delete. They
  are columns on `projects`. The project's `PATCH` sets them (owner or admin, as today) and the
  project's read returns them, so an instance can later be told which walls are on.
- One function decides: given the caller, the project and the act, it refuses when the caller
  is an agent user and the act's switch is on. Each act calls it from its service function.

| Switch | Refused to an agent user's key while on |
|---|---|
| Merge | `AgentSessionService.Land` |
| Push | `AgentSessionService.Push` |
| Done or cancelled | a status change in `UpdateWithWarnings` that ends in either category |
| Delete | deleting an item, a comment, an attachment, or a pull request's comment |

- **Merging a pull request needs a signed-in person whatever the Merge switch says** (ADEVT-1785,
  decision 4). The switch decides only the landing of a session's branch through loom.
- **Opening a pull request is not a push** (Aidan, 2026-12-22). With the Push switch on, an
  agent may open one, and Weaver sends that one head branch to GitHub, never the base.
- **Done or cancelled compares the item before and after the whole request.** It is walled when
  the request leaves the item on a done or cancelled status it was not on before, or in a done
  or cancelled category it was not in before. So a change of type that keeps the status name
  and lands it in a done category on the new workflow is walled too.
- **It fails closed.** For an agent user the item's workflow and the status's category are
  resolved strictly: a type with no workflow of its own takes the project's default, as today,
  and any other failure to resolve refuses the request. For everyone else that path behaves as
  today.
- **A split's own undo is not walled.** It removes what the same call just made, through a path
  that skips the check.
- Weaver's own move to a merged status is made as a system actor, and no wall applies to it.
- A refusal is a 403 that says the act needs a person, with an error key for each act.

### 9. `agent_moves_items`

- In `UpdateWithWarnings`, an agent user's request that changes an item's status, or its type
  when the type changes its workflow, is refused when the workflow before or the workflow after
  has `agent_moves_items` off. So an agent can't leave a comment-only workflow by changing the
  item's type. It fails closed like the done check.
- For a hands-on session it stays prompt text.

### 10. Screens

Plain, in the existing kit. The Agents page and the graph are ADEVT-1614's.

**Project settings, Members.** The search box finds agents. An agent is added as a member at
once; no invite is offered for one. In the list its role reads "Member" and can't be changed.

```
Members
[ Search people and agents…            ]
  (wrench) Implementer   Agent          [Add]
  (AB)     Aidan Bailey  aidan@…        [Add]

  (AB)     Aidan Bailey          Owner   ▾
  (wrench) Implementer   Agent   Member        [Remove]
```

**Project settings, General: "Agents need a person to".** Four toggles, each with one line.

```
Agents need a person to
  [on]  Merge             Land a session's branch on its base. A pull request is always merged by a person.
  [on]  Push              Push a session's branch to its origin. Opening a pull request is not a push.
  [on]  Finish or cancel  Move an item to a done or cancelled status.
  [on]  Delete            Delete an item, a comment or an attachment.
```

**Admin, Users.** An agent carries the tag. Its role, password and limit controls are absent.
Disable stays; enable is offered only while its agent exists.

### 11. Tests

- **The fence**: a test of `generateJWT` itself, and a handler test for each sign-in path an
  agent user's address or account can reach (login, refresh, the reset request, the reset by
  token, OAuth by linked account and by matched email), for the admin's password reset and role
  edit, for the password change and for minting a key. Email verification only ever creates a
  person, so the test of `generateJWT` is what covers it. One test for each place an agent
  can't be put, and one for each membership path's role check.
- **Mail**: the sender drops a reserved address with SMTP on and with SMTP off.
- **The user and the agent**: create, rename and delete keep the two in step; the startup step
  makes a missing user once under two concurrent runs, and never reactivates. Against Postgres
  (`make test-db`): the migration up and down, and the transaction.
- **The route list**: the walking test; `Auth` with an agent user's key on an open route, a
  closed one, an unlisted one and with no gate.
- **The switches**: through the handlers with an agent user's key, each act refused with its
  switch on and allowed with it off; the same act by a person and by Loom Agent's key unchanged.
- **Status**: refused on a workflow with `agent_moves_items` off, and refused when the workflow
  can't be resolved.
- **Git**: an agent user's key fetches and is refused a push.
- **E2E**: an admin creates a session agent; a project owner finds it, adds it and sees it
  marked; the four toggles save.

### 12. Docs and rules

- A guide, `docs/claude/agent-users.md`: the fence's list, how to classify a new route, and how
  to add a membership path or a wall.
- Rules in the `CLAUDE.md` files with room for them (`api/CLAUDE.md` is within 300 bytes of its
  budget): tell an agent by the kind and never by email; classify every new route; check a wall
  in the service and fail closed.
- `docs/ARCHITECTURE.md` and `RELEASE_NOTES.md`.

## Decided by Aidan

1. **The Push switch covers only asking loom to push a session's branch.** Opening a pull
   request stays open to an agent with the switch on (2026-12-22).
2. **ADEVT-1785's decision stands**: no API key merges a pull request, so the Merge switch walls
   only the landing of a session's branch. Put to him as a reading he could correct, and not
   corrected (2026-12-22).
3. Everything the umbrella records as his.

## My calls (correct any)

**Identity**

1. **The startup step, not a backfill**, gives today's session agents their users.
2. **The email is built from the agent's id**, not its key.
3. **The sender drops both reserved domains**, which also covers unverified OAuth people.
4. **A deleted agent's user keeps its memberships**, so its name resolves where it wrote.
5. **An admin may deactivate an agent's user, and reactivate it only while the agent exists.**
6. **An agent can't be a watcher, a queue's default assignee or a namespace member**, beyond the
   team, rotation and escalation level the umbrella names.
7. **The search lists every active agent to every caller it answers today.**
8. **The pickers leave agents out until they can be picked.**
9. **User counts** (the admin's statistics, the metric, the first-user fallback for the default
   namespace's owner) count people only.
10. **Loom Agent's kind is `person`.**

11. **The search's agents are a set of their own**, with their own cap, and a name shared by a
    person and an agent is reported as ambiguous.
12. **A public sign-in path answers an agent's address as it answers an account that can't use
    it**, with no key of its own.
13. **The reporter is marked; the portal and memory history are not.**
14. **A person may still hold an address on a reserved domain** (an unverified OAuth user does
    today). They get no mail. No new refusal stops one being typed.

**Walls**

15. **Landing and pushing are open on the route list and walled by their switches**, for the
    item's session whichever it is. Holding a key to its own instance is ADEVT-1611's.
16. **Every other `agent-session` route is closed, the reads included**, until ADEVT-1611 gives a
    key its instance.
17. **Time entries, labels on an item, sub-items and linked repositories are open**: they are
    part of working an item, though the umbrella's list doesn't name them.
18. **Relations are not under the Delete switch**, and a pull request's comment is.
19. **The inbox, watching, dismissing a finding and memory writes are closed.**
20. **An agent user's key may fetch from the git server and may not push**, until ADEVT-1616.
21. **No merge or push tool in this batch.**
22. **Both screens are built here**, not left to ADEVT-1614.
23. **The status walls read the item before and after the whole request**, a change of type
    included, and resolve the workflow strictly for an agent.

## Where this departs from the umbrella

- **Merge.** The umbrella's Merge switch covers merging a pull request. ADEVT-1785 took that
  from every key, so the switch covers the landing only.
- **Merge and push tools.** The umbrella's section 6 has them designed with the walls' item.
  ADEVT-1610 leaves the timing to its design, and this design leaves them to ADEVT-1611: until
  an instance exists nothing would use them, and the session tool set they would join is the
  hands-on session's too. With a switch off in this batch, the act is open over HTTP and has no
  tool.
- **Reads of its own session.** The umbrella's route list has them. No key has a session of its
  own until ADEVT-1611, and today's session reads answer for any item, so they are closed here
  and opened there.
- **A hands-on start.** Section 5: refused outright for the kind.

## Left to the builder

- Table, column, constraint and index names; migration numbers; error key names, in stable
  snake_case and in every locale.
- Whether the kind and the switches are one migration or two.
- What the down migration removes, given that it must remove agent users and their memberships.
- The shape of the route table and of each entry's class, and how a route with no
  authentication is entered.
- Which handler error mappers need changing to pass a keyed 403 through.
- The shared web component's name and props, and the wording of every label, in each locale.
- The order of the work, within: the kind before anything that reads it, and the router's move
  before the route list.

## Left to later batches

- **ADEVT-1611**: a key minted for an agent user and resolved to its instance; the assignee
  refusal replaced by the hand-off; agents in the assignee picker; landing, pushing and the
  session reads held to the key's own instance; stopping an agent's instances when it is removed
  from a project or deleted; the instance's tool set, with merge and push tools if any.
- **ADEVT-1612**: a removed member's name. A comment by an agent no longer in the project shows
  as "Unknown" today, as a removed person's does.
- **ADEVT-1616**: the git server's rule for an agent user's push.
