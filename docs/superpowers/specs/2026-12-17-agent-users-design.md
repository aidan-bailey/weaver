---
status: draft
item: personal/ADEVT-1608
repository: aidan-bailey/weaver
commit: 6309a3e
path: docs/superpowers/specs/2026-12-17-agent-users-design.md
---

# Agent users

## Why

Aidan wants Weaver to run more of its own work, and to be the harness for a software engineering
method that agents work inside. Items, statuses, priority, complexity and relations already
organise work for people. The same structure should organise agents.

Today an agent is a tool a person drives. A person holds the item, starts a session and talks to
it in its chat. Nothing can be handed to an agent and left, an agent can't hand work to another,
and what a session writes carries one shared name, Loom Agent.

The picture Aidan described:

- He assigns an agent to an item and it completes the item. It comes to him only for important
  design or architecture questions.
- What an agent does is visible on the item: it talks through comments.
- He can assign an agent to an epic, and it assigns agents to the sub-items and coordinates them.
- He drives this from the graph: select a node, assign an agent, and watch that node and the
  nodes around it complete.
- It is configurable from the ground up. Nothing about the method lives in code.

This spec settles the model and the rules Weaver enforces, and lists the build items in order.
It is an umbrella: each build item gets its own design when it starts, and this spec is what
those designs must agree with.

## Words

- **Agent user**: a row of `users` that is an agent, one for each session agent. It has a name,
  is a member of projects, can be an item's assignee, and writes under its own name.
- **Session agent**: an `assistant_agents` row whose place is `session` (ADEVT-950). It is the
  agent user's profile: instructions, model, effort, account, permission mode, tool set.
- **Instance**: one loom session that a hand-off started. It runs as an agent user, on one item,
  and holds a key of that user.
- **Hand-off**: assigning an item to an agent user. It records who assigned, the brief, and the
  hand-off it was made under, when an agent made it.
- **Brief**: the instruction given with a hand-off. It is a comment on the item.
- **Tree**: a hand-off a person made, and every hand-off made under it.
- **The person behind**: the person who made a tree's first hand-off. Every instance has one.
- **Manager**: for an instance, the instance that assigned its item; when that has ended, the
  next one up the tree; at the top, the person behind.
- **Wall**: a rule Weaver enforces whatever an agent's instructions say.
- **Hands-on session**: a session a person starts on an item they hold and talks to in its chat,
  as today. It holds Loom Agent's key, whether it is plain or runs as a session agent, and it is
  never an instance.

## Goals

- An agent user can be added to a project, assigned items, and shown wherever a user is shown,
  marked as an agent.
- Assigning an item to an agent user starts an instance on it. The assignment can carry a brief.
- An instance's comments, status moves and other writes carry the agent's own name, and its
  project role decides what it may do.
- A new comment reaches the running instance it is meant for, with Weaver saying who wrote it.
- An agent can hand items to agents. Each instance knows its manager and the person behind it.
- Four acts can each be set, per project, to need a person: merging into the default branch,
  pushing to the remote, moving an item to a done or cancelled status, and deleting.
- Limits bound how much runs at once and how much a tree can spend. One switch stops an agent,
  and one stops a tree.
- A person can read any instance's chat and message it directly.
- The graph shows who holds each node and what state its work is in, and an agent can be assigned
  from it.
- Hands-on sessions and chat agents keep working as they do today.

## Non-goals

- **An instance that holds several items.** One instance works one item, on one branch, with one
  pull request. Aidan chose this for now; "fix these on one branch" may come back later.
- **A standing org chart.** No agent has a fixed manager. Who manages whom comes from who handed
  what to whom.
- **A rules engine.** Weaver does not run "when X, assign Y". Which related items an agent takes
  on, in what order, and when a question is worth asking are its instructions.
- **Transition actions as part of this.** They stay for the workflows that use them. No agent
  user's work is started or steered by one.
- **A comment that starts work.** Only assignment starts an instance.
- **Agents picking up unassigned work on their own.** An agent works what it was handed, and what
  a manager hands out under its brief.
- **Chat agents as users.** The Assistant, the Designer and the Planner stay a person's tools.
- **Agents that create or edit agents**, memberships, workflows or project settings.
- **More than one live session on an item** (decided in ADEVT-950's groundwork). A review is a
  hand-over or the manager's own work, never a second session beside the first.
- **Walling a session's shell.** Weaver's walls cover Weaver's API, and its git server once
  item 8 lands. What a session can do in its shell is bounded by its loom permission mode and
  the credentials its workspace holds (Constraints, "What Weaver can't wall").
- **Agents scoped to a namespace or a project.** An agent stays system-wide, and its project
  memberships say where it works.
- **The look of the graph, the Agents page and the assign dialog.** Each is designed with its
  build item.

## Anti-goals

These would make it a failure even if it technically worked:

- **Work with nobody behind it.** Every instance traces to a person who made a hand-off. A system
  key, a worker, the portal or an unattended run never starts one.
- **A wall that holds only while a prompt is obeyed.** Each wall is a check in the API, made on
  the key.
- **Agents talking where people can't read.** Between agents, comments are the only channel.
- **A comment's text deciding who is speaking.** Weaver says who wrote a comment, from the key
  that wrote it.
- **A runaway.** Fan-out, depth, spend and agent-to-agent replies are each bounded, and hitting a
  bound stops and asks a person.
- **An agent that raises its own rights**: by handing work to a looser agent, by taking an item
  from a person or from another tree, or by changing a wall.
- **An agent treated as a person**: signing in, being mailed, or placed on call.
- **A hands-on session that changes.** Its prompt, key, rights, "via" mark and chat are what
  they are today, whether it is plain or runs as a session agent.
- **A status move that starts work nobody asked for.** Status is context for an agent, never a
  trigger.

## Constraints (from the code)

Weaver at `6309a3e`. Paths are under `api/internal/` unless they say otherwise.

### Users

- **A user has no kind.** `users` has a required, unique email, a nullable password hash, a global
  role (`admin` or `user`) and an active flag (migration `000001_create_users`).
- **Having no password doesn't keep a user out** (`service/auth.go`, `service/admin.go`):
  - a missing hash blocks password login and the reset mail;
  - `findOrCreateOAuthUser` links a provider-verified email to the user who holds it and signs
    in as them;
  - `AdminService.ResetUserPassword` sets a password on any user;
  - `AdminService.UpdateUser` changes any user's global role, active flag and limits.
- **A key of an inactive user is refused** (`ValidateAPIKey`). `ValidateJWT` never reads the user.
- **No mail worker checks whom it mails** (`workers/notification_*.go`). The assignee is mailed on
  assignment, on a status change and on a comment; watchers on any update; every project member
  on a new item (`notification_new_item.go`); a new member on being added.
- **The user search** (`GET /users`, behind `find_users` and the MCP's user references) returns
  active users who share a project with the caller. The admin's list returns every user.
- **An assignee must be a project member and not a viewer or customer** (`service/workitem.go`).
  The refusals are plain validation strings with no error key, and nothing checks the active
  flag.
- **Adding a member takes any user and any role** (`ProjectService.AddMember`,
  `AdminService.AddUserToProject`). Project membership needs no namespace membership.
- **Every user row is counted** by the admin's stats and by a metric.

### Loom Agent

- **One user, found by email** (`LOOM_AGENT_USER`), and every session's key is minted for it
  (`mintAgentKey`, `service/agent_session.go`).
- **Eight rules find it by that email**: three comparisons (`AgentEnvService.manage`,
  `planStartFor`, `TransitionTriggerService.Run`) and five lookups (the session start, the
  admin's loom status, the memory author, loom's memory sync key, and the push-access check of
  a loom workspace set-up).
- **It also posts transition output comments** (`service/transition_output.go`).
- **The "via" mark** comes from `AgentByAPIKey`'s three arms: a chat's key, a live session's key
  and a live session's pending keys. A session's key carries a mark only when the session has an
  agent.
- **Git in every loom checkout reaches Weaver as Loom Agent.** Loom's credential helper answers
  with the `loom memory sync` key, for loom itself, for the owner's own checkout and for every
  session's shell alike (`docs/superpowers/specs/2026-12-16-loom-clones-from-weaver-design.md`).

### Sessions

- **One live session for each item**: the partial unique index `loom_sessions_active`.
- **Only the item's assignee may start one** (`planStartFor`). A start through the API never
  queues; `agent_session_queued_starts` holds starts that a transition action made, one row for
  each item.
- **"Needs you" and the dock's list read the item's assignee** (`NeedsYouForUser` and
  `ActiveForUser`, `repository/loom_session.go`): `w.assignee_id = $1`, with a join on the same
  user's project membership.
- **Only deleting an item ends its session** (`EndForItem`). A move to a done status leaves it
  live.
- **Loom can pause, resume and kill a session, and nothing else.** There is no call that stops a
  turn and keeps the session. A kill removes the worktree. `Send` queues a message as the
  person's, loom may answer 409 when it can't take one, and a paused session takes none.
- **Each session's spend is stored** (`LoomSessionUsage`, on the row): dollars at API list
  prices, with tokens by model. Nothing reads it to enforce a cap.
- **The first prompt is one template** (`service/agent_prompt.tmpl`). Its Status section appears
  only when the item's workflow has `agent_moves_items`, and that flag is prompt text: the API
  takes any allowed move from a session's key whatever it says.
- **A hand start's extra instructions are stored nowhere.** They go into the first prompt only.
- **The API relays a message to a session from any member's key** (`Send`, `Answer`). Only
  system keys are refused, so one session's key can message another's chat.

### Assigning

- **Five paths write an assignee**: the item create, the item update, the sub-item create, the
  split and the dev seed. The MCP's `create_items`, `update_items` and `split_item` go through
  them. There is no bulk update and nothing assigns automatically.
- **A split copies the original's assignee onto every new item**
  (`service/workitem_split.go`).
- **The update publishes its assignment event before the row is saved**, with further validation
  between the two, so a request that is then refused has already published
  (`service/workitem.go`). The create publishes after its insert. The event's only consumer
  mails the assignee, and unassigning publishes nothing.
- **Transition actions run only for a browser move by the assignee.** The trigger returns at
  once for any mover with a key, and fails the actions with a warning when the mover is not the
  assignee (`service/transition_trigger.go`).

### Comments

- **One insert, five callers** (`CommentRepository.Create`): the item comment, the inline comment
  and its reply, the portal's comment, a transition output and a run's failure note.
- **The portal's comment publishes no notification event**, where the others publish the
  watcher's and the assignee's.
- **A reply exists only under an inline comment** (`service/inline_comment.go`, migration
  `000062_inline_anchor_columns`). A reply to a reply joins the root's thread, and no client can
  put a parent on a regular comment.
- **The MCP's `add_comments` sends a body and a visibility**, public unless `internal` is set.
- **Nothing mentions a user.** The comment box's `@` inserts a link to an item.

### The four acts today

A session's key can do each of these over HTTP today. Nothing in the API tells it from a
member's own key.

- **Merge**: `PullRequestService.Merge` and `AgentSessionService.Land`, both through
  `LandSession`. Loom lands the branch on its local base and pushes nothing. A merge then moves
  the linked items to the workflow's merged status.
- **Push**: `AgentSessionService.Push` (loom commits everything and pushes the session's branch
  to its origin), and Weaver's own git server, which takes a push to any branch, the default
  one included, from a user key with write access to the repository (`service/git.go`).
- **Done or cancelled**: one writer (`UpdateWithWarnings`). `ValidateTransition` checks only
  that the workflow has the move.
- **Delete**: the item, comment and attachment routes go by role and authorship. The MCP's
  `delete` tool is not in the session's tool set, but the set is an environment variable on the
  session's side.

### What Weaver can't wall

- **A session's shell.** It can run git against the shared repository: move a local branch,
  or push to the origin with whatever credentials the checkout has.
- **A push to Weaver's git server from a session**, because it arrives with Loom Agent's key
  (above), so Weaver can't tell which session sent it, nor a session from the owner.
- **A push to GitHub** from a workspace whose origin is GitHub: the credentials are the loom
  host's, and Weaver never sees the push.
- **Loom's own messages between sessions.** Loom's command line lets one session send a message
  to another, and Weaver never sees it. So "comments are the only channel between agents" is a
  rule Weaver enforces at its API and the frame states; a shell can break it.

Each of these is bounded today by the session's loom permission mode and by nothing in Weaver.

## Approaches

### How an agent becomes assignable

- **A. A real `users` row for each agent (picked).** Assignment, membership, authorship, the
  activity log, the pickers and the graph already work on users, so an agent appears in all of
  them through one change. The cost is the fence: every place that assumes a user is a person
  (sign-in, mail, on-call) must leave agents out, and a missed place fails silently.
- **B. A second slot on the item, as Linear does.** The person stays the assignee and the agent
  is a delegate. Accountability is built in and nothing that assumes a person changes. But every
  view, filter and tool that reads the assignee needs a second path, a per-agent role needs a
  membership table of its own, and a slot can't express an agent handing work to another agent.
- **C. A user for each running session.** Nothing could be assigned to it, since it doesn't exist
  until something starts it, and item history would fill with users that lived for an hour.

Aidan's picture has the agent as the assignee, and agents assigning agents, so A is the one that
fits. One thing is kept from B: every hand-off records the person behind it.

### Where the method lives

- **A. In the agent's instructions.** Anything can be expressed, and a new method is a new agent.
  It is only as reliable as the model's obedience.
- **B. In rules Weaver runs.** Predictable and inspectable, but an engine to build, and each new
  method needs the engine to have a part for it.
- **C. Walls in Weaver, method in instructions (picked by Aidan).** Weaver enforces what must hold
  even when a prompt is ignored: rights, who may hand to whom, what needs a person, limits.
  Everything about how to work is the agent's instructions.

### One user for each agent, or agents as individuals

- **A. One user for each agent, running many instances (picked).** You assign to the kind of
  worker you configured. A cap on the agent bounds how many instances run at once.
- **B. Individuals that do one thing at a time.** Implementer A and Implementer B, each busy or
  free. It reads naturally, but copies of one profile must be kept in step and a manager has to
  find a free one. A cap of one on an agent gives the same thing under A.

### One instance for each item, or an instance that holds several

- **A. One for each item (picked by Aidan, for now).** Today's shape holds: one session, one
  item, one branch, one pull request. Assigning always starts an instance. Related fixes land on
  separate branches and can conflict, and several bugs cost several instances.
- **B. An instance that takes related items into itself.** One branch for a group of bugs, at the
  cost of the session's tie to one item, the dock's tab per item and the pull request rules.

### Hands-on sessions

- **A. Keep them beside agent users (picked by Aidan).** Two ways to work: you hold the item and
  talk to a session turn by turn, or you assign an agent and it talks through comments.
- **B. Assigning as the only way to start an agent.** One rule, but brainstorming and other work
  that needs a fast back-and-forth would run through comments.

### A hands-on session that runs as a session agent

ADEVT-950 lets a person start a session on their own item "as" a session agent. Whose key does
it hold once that agent has a user?

- **A. Loom Agent's, as today (my pick; Aidan to confirm).** Nothing about a hands-on session
  changes. An agent user's key then exists only for an instance, so every such key has a
  hand-off, a tree and a person behind it, and the walls and limits need no second case. The
  cost: one agent writes under two names. Assigned, it is "Implementer". Run by hand, it is
  "Loom Agent via Implementer".
- **B. The agent's own key.** One name for an agent however it was started. But the agent must
  be a member of the project before anyone can run a session as it, the four switches would
  apply to a session a person is driving, and its key would need barring from hand-offs because
  it has no tree. In the conversation I proposed B and Aidan agreed; the builder check showed
  these costs, so I now recommend A.

## Design

### 1. An agent user

- Every session agent has a user. Creating the agent creates the user, and the migration that
  adds this gives today's session agents theirs.
- The user's name is the agent's name and its picture is the agent's icon. A rename of the agent
  renames the user.
- A user has a kind: `person` or `agent`. Everything that must tell them apart reads the kind,
  never an email pattern.
- An agent user never signs in, and its only credentials are the keys Weaver mints for its
  instances. Having no password is not enough (Constraints, "Users"), so each of these refuses
  the kind by name:
  - every path that issues a JWT;
  - the OAuth sign-in's link to an existing user by email;
  - an admin's password reset, and a change of password;
  - an admin's edit of the user's global role, which stays `user`.
- Its email is one no identity provider can verify and no mail server delivers, on a domain
  Weaver reserves, as OAuth's unverified users get today.
- An agent user is never mailed. The mail sender drops any address on the reserved domain. That
  is the one place every worker's mail goes through, so a new worker is covered without knowing
  about agents, and a test holds the sender to it.
- An agent user appears, marked as an agent, in the assignee picker, the project's member list,
  the user search behind `find_users`, the admin's user list, and wherever an author or assignee
  is shown.
- It can't be added to a team, an on-call rotation or an escalation level, and it holds no
  project or namespace of its own, so the per-user limits never apply to it.
- Deleting a session agent stops its instances (section 8), ends their hand-offs, and then
  deactivates its user. The user's row stays, so its comments and history keep their author. A
  key of an inactive user is refused already.
- The user points at its agent's row, which a delete keeps (agents are soft-deleted). Two agents,
  or an agent and a person, may share a name; the agent mark tells them apart.
- What an agent user writes to the memory store is recorded as Claude's, as Loom Agent's is.
- Loom Agent, the shared user of plain sessions, stays. The rules that single it out by email
  today apply to it and to every agent user (section 10).
- Chat agents get no user. They act for the person in whose chat they run and write as that
  person, marked "via <agent>", as today.

### 2. Membership and rights

- A project owner or admin adds an agent user to a project, as they add a person. Its role there
  is member. It is never an owner or an admin, since those roles manage members and settings,
  and never a viewer, since a viewer can't be assigned. Every path that adds a member or changes
  a role refuses any other role for the kind, the system admin's path included.
- An agent works only in projects it is a member of: it can be assigned only there, and its key
  reaches only what a member's does.
- An instance's key is minted for the agent's user when the instance starts, with today's
  lifetime and revocation. What the instance may do is what a member may do, less the walls.
- An agent user's key exists only for an instance. A hands-on session keeps Loom Agent's key,
  also when it runs as a session agent: its writes stay Loom Agent's, marked "via <agent>", and
  the agent needs no membership for it (Approaches, "A hands-on session that runs as a session
  agent").
- **Weaver knows which instance a key belongs to.** When it validates an agent user's key it
  resolves the key's session and hand-off, as it resolves the "via" mark today, and carries them
  with the request. Every instance of one agent is the same user, so the user alone can't say
  who is writing. A comment stores the instance that wrote it, and a hand-off stores the one
  that made it.
- A hand-off checks that the agent's memberships give its user write access to the item's
  repository, by the same rule as a person's (`resolveRepoWriteAccess`), and is refused when
  they don't.

### 3. A hand-off

Assigning an item to an agent user is a hand-off. It starts an instance on the item, or queues
one.

**Who may make one**

- A person, in the browser or through their own key. They become the person behind the tree.
- An agent's instance, through its key, under the walls of section 6. The hand-off joins the
  instance's tree.
- Nobody else originates one. These are refused when they assign an item to an agent user:
  - a system key, the portal and Loom Agent's key, which covers every hands-on session;
  - a key that carries a chat agent's mark. A chat agent acts for a person, but the API can't
    tell a turn the person approved from an unattended run, so in the first build neither makes
    a hand-off. Letting an approved turn through is a later change.
- A worker may start a hand-off that was queued. It originates nothing: it runs the stored
  hand-off for the assigner its record names.
- A person's hand-off has no rights check beyond their own right to assign the item: they may
  assign any agent user that is a member of the project.

**The brief**

- A hand-off can carry a brief. Weaver posts it as a comment on the item, written by the
  assigner and addressed to the agent, and then makes the assignment. The item's readers see
  what the agent was told.
- The assign request carries the brief as a field of its own, so the comment and the assignment
  are one act. The web's assign control and the MCP tools that set an assignee both take it.
- The brief's comment, the assignee and the hand-off's record are saved in one transaction. A
  refused hand-off leaves none of them.
- With no brief, the instance works the item from its fields and its agent's instructions.
- A hand-off chooses nothing about how the instance launches. Its account, model, effort and
  permission mode are the agent's profile's.

**What the instance is told**

The first prompt is today's frame with sections that only a hand-off's instance gets:

- the brief, with the name of who gave it;
- who its manager is and who the person behind is;
- how to talk: through comments, how to ask a person (section 4), and never through
  AskUserQuestion;
- the item's status, its workflow's statuses, its priority, its complexity, its parent, its
  sub-items and its relations, as context for what the item needs;
- the workflow's allowed moves and that the status is its to move, when the workflow lets agents
  move items; otherwise, that it comments only;
- which walls are on in this project.

The agent's standing instructions sit where a session agent's do today.

**Starting, queueing, refusing**

- A hand-off that can't start for a reason the assigner can fix is refused, and the assignment
  is not made: the agent is not a member, no repository can be picked for the item, a wall or a
  limit forbids it. The refusal names the reason.
- A hand-off that only has to wait is accepted and queued: the agent is at its cap, another
  session on the item is closing, or loom gave no answer. The item shows the agent as assignee
  with its work queued. Queued hand-offs of one agent start in order of item priority, then age.
- An item linked to no repository runs in the project's home repository, as a hand start may
  today.
- The hand-off is recorded with the write that saves the assignee, and the start follows that
  write. It never hangs off the assignment event, which the update publishes before it saves.
- Every path that writes an assignee makes a hand-off when the assignee is an agent user: the
  item create, the update and the sub-item create.
- A split makes none. When the item being split is held by an agent user, the new items come
  out unassigned, and whoever split it assigns the ones it wants worked.
- An update that leaves the assignee as it is makes none.
- Removing an agent user from a project stops its instances there (section 8) and ends their
  hand-offs. The items keep their assignee until a person changes it.

**Ending**

- An instance ends when its item leaves the agent (reassigned or unassigned), when the item
  reaches a done or cancelled status, or when a person closes it. Ending on a done or cancelled
  status is new: today only deleting an item ends its session. An ending goes through the
  session's existing close, so its work is wrapped up as a hand-closed session's is.
- The close is requested in the name of whoever made the write that caused it, and it can take
  minutes: it runs a wrap-up turn and copies the chats.
- Weaver's own move to a merged status, when a pull request merges, ends the instance too when
  that status is a done one. That is intended: merged work is finished work.
- Reassigning an item from one agent to another ends the first instance and starts the second on
  the item's branch, so a hand-over keeps the work. The second waits in the queue while the
  first closes.
- An instance that dies (loom lost it) is not restarted. Its hand-off ends, the item shows that
  the work died, and its manager and the person behind are told.
- **Starting again.** A person can start an agent's work on an item again, when its instance
  died or ended and the agent is still the assignee: after a death, or after reopening a done
  item. It is a new hand-off to the same agent, on the item's branch, with a new brief if they
  give one. Only this act makes a hand-off without changing the assignee.

**Statuses**

- An agent user moves the items it holds along their workflow, within the workflow's transitions
  and the walls. Status tells it what the item needs next; no move prompts it.
- A workflow's `agent_moves_items` switch becomes a wall for agent users: with it off, the API
  refuses a status change from an agent user's key, and the frame tells the instance to comment
  only. For a hands-on session it stays prompt text, as today.
- No transition action runs for a move an agent makes. That holds today for every move made
  with a key.
- No transition action runs for an item whose assignee is an agent user, whoever moves it.
  Today a person's move of an item they don't hold fails the transition's actions with a warning
  and an activity entry; for an item an agent user holds, the trigger skips them quietly.

### 4. Talking

**Threads and mentions**

- Any comment can be replied to. A reply names its parent, and threads are one level deep: a
  reply to a reply joins the same thread. The API and the MCP's `add_comments` both take the
  parent.
- A comment can mention a user, a person or an agent. Weaver reads mentions when the comment is
  written and stores them. The comment box's picker offers the project's members.

**What reaches an instance**

- Every new comment on the item an instance holds is pushed to it, unless the instance wrote it.
- A comment elsewhere that mentions an agent, or replies to one of its comments, is pushed to
  that agent's instance in the same tree: the one that handed the comment's item down, at any
  depth. This is how a subordinate's question on a sub-item reaches a manager working the epic.
- A mention with no such instance is not delivered. The comment stands, and the web says the
  agent isn't working there.
- Nothing else is pushed, and a comment never starts an instance.
- The push follows the comment's insert, whichever path made it. It does not hang off the
  notification events, which the portal's comment never publishes.
- Comments made while a hand-off is queued or its instance is stopped wait. They are delivered
  in order, as one message, when it starts or a person resumes it; past a cap, the message says
  how many earlier ones to read on the item. Nothing is delivered after an instance ends.
- Loom can refuse a message for a moment. A delivery is retried, and recorded once made, so a
  retry never repeats it.

**Visibility**

- What Weaver writes for a hand-off is internal: the brief, a notice, a question about a limit.
- An agent user's own comments are internal unless it says otherwise, so talk between agents on
  a ticket never reaches the customer by default.

**The envelope**

Weaver wraps each pushed comment. The wrapper says who wrote it, what they are to the reader
(your manager, the person behind this work, a person in the project, your subordinate on an
item, another agent, a customer), which item and thread it is on, and then gives the body as
quoted data. All of it comes from the key that wrote the comment and the hand-off records. None
comes from the body.

The frame tells an instance how to read it: a comment from its manager, from the person behind
or from a person with write access to the project is direction. Anything else is information: a
subordinate's report, another agent's remark, a customer's reply, text synced from GitHub.

**Asking a person**

- **To an agent, asking is an ordinary comment.** A subordinate asks its manager by mentioning
  it or replying to it, and the push carries it. Nothing marks it.
- **To a person, asking is a question**: a comment that mentions the person and is marked as a
  question to them. The comment create takes the mark as a field, through the API and the MCP's
  `add_comments`. Only an agent user's key may set it, and only for a person.
- A question is open until a person with write access to the project replies in its thread, or
  the agent that asked marks it answered, or its instance ends. A wall's refusal leads to a
  question; the person then does the act, and the agent marks the question answered when it sees
  the act done.
- An open question shows in the asked person's "needs you" list and on the node as waiting on
  them. The agent stays the assignee while it waits.
- A question sends no mail of its own in the first build. The watcher mail that any comment
  sends today still goes to the people watching the item.
- Whom to ask, and what is worth asking, are the agent's instructions. The frame's default: ask
  your manager; a manager that can't decide asks its own; at the top of the chain, put a
  question to the person behind.
- When the person behind can no longer answer (deactivated, or removed from the project), their
  trees' questions go to the project's owners.

**Notices to a manager**

Weaver tells a manager's instance, as pushed notes it writes itself, when a subordinate's
instance ends or stops, when a subordinate's item reaches a done or cancelled status, and when a
limit pauses a subordinate.

**The chat**

- Anyone who can read the item can read its instance's chat, as today.
- A person with write access to the project can message an instance directly, as today. Weaver
  tells the instance who is speaking, and the item's activity records that the person messaged
  the agent (the fact, not the text).
- An agent's key can't send to, or answer a prompt in, any session's chat.
- If an instance raises a loom prompt despite the frame (a permission prompt), it shows in the
  "needs you" list of the person behind. Only a person answers one.
- A hands-on session gets no pushed comments. Its person talks to it in the chat.

### 5. The tree

- Weaver stores each hand-off: the item, the agent, who assigned, the brief's comment, the
  hand-off it was made under (when an agent made it), the person behind, its instance once
  started, the permission mode that instance was started with, and its state (queued, running,
  stopped, ended).
- A tree **holds** an item when the item's newest hand-off belongs to the tree, whatever that
  hand-off's state.
- The tree is those records. The Agents page and the graph draw managers and subordinates from
  it; nothing else defines them.
- When a manager's instance ends, its subordinates carry on. Their manager becomes the next live
  instance up the tree, or the person behind.
- A manager coordinates through what any member can do: reading items, commenting, assigning,
  moving statuses. It gets no special tool.
- An agent can hand an item to its own agent user. That is an ordinary hand-off and starts
  another instance. The MCP's assignee `me` is the key's user, so for an instance it means
  exactly this; the tool's description says so.
- For one root cause behind several bugs, an agent need not hand off: it says so on the other
  bugs, relates them, and links them to its pull request, which the pull request model allows
  today.

### 6. Walls

**Needs a person: four switches for each project, all on by default**

| Switch | When on, Weaver refuses an agent user's key |
|---|---|
| Merge | merging a pull request, or landing a session's branch on its base |
| Push | asking loom to push a session's branch to its origin |
| Done or cancelled | moving an item to a status in either category |
| Delete | deleting an item, a comment or an attachment |

- A refusal says the act needs a person, and the agent asks (section 4).
- A project owner or admin sets the switches. Each is switched off on its own.
- The move to a merged status that Weaver makes when a pull request merges is Weaver's, and no
  wall applies to it.
- With a switch off, the agent needs a way to do the act. No MCP tool merges or pushes today,
  so each is a tool added to the session tool set, designed with the walls' build item.
- Opening a pull request needs no push from the agent: it opens on the session's head and
  follows the branch as loom pushes it.

**What the switches cover, and what they don't**

The switches hold at Weaver's API. They do not reach a session's shell (Constraints, "What
Weaver can't wall"): an instance can still run git itself. Two things narrow that:

- An agent's permission mode is part of its profile, and a mode that asks before a shell
  command, or refuses one, is how an admin bounds the shell today.
- Closing the gap at Weaver's git server needs each session to push with its own key instead
  of Loom Agent's. That is a change in loom, and it is its own build item (Delivery, item 8).
  With it, Weaver's git server holds an agent user's key to its own instance's branch, whatever
  the switches say, and applies the Merge switch to the default branch.

Until item 8 lands, the spec's claim for Merge and Push is the smaller one: an agent can't merge
or push through Weaver without a person, and what it does in its shell is its permission mode's
to bound.

**Always on**

- An agent user never signs in and never holds a global or project admin role.
- **An agent user's key reaches only the routes on a list.** The list names the route groups a
  member needs to work items: items, comments, attachments, relations, search, code, pull
  requests, memories, and reads of its own session. Everything else is refused for the kind:
  agents, memberships, workflows, project and namespace settings, the switches, API keys, and
  sending to or answering any session's chat. A test walks the router and fails on a route
  nobody classified, so a new route is closed to agents until someone decides otherwise.
- **A hand-off can't raise rights.** An agent may assign only to an agent user that is a member
  of the item's project and whose permission mode is no looser than the mode its own instance
  was started with. The modes' order is a ranking in code, settled in the design of item 5 and
  approved by Aidan there: loom's list is not in order of looseness. A mode the ranking doesn't
  know, and an agent with no mode set (its workspace decides), count as the loosest.
- **An agent doesn't take work.** It may assign an item that is unassigned or that its own tree
  holds (section 5). It can't reassign an item a person or Loom Agent holds, or one another tree
  holds.
- An agent never picks an instance's environment variables. A hand-off's instance gets the
  repository's defaults, as a session Loom Agent starts does today.
- The limits of section 7.

### 7. Limits

| Limit | Set on | Starting value | When reached |
|---|---|---|---|
| Live instances of one agent | the agent | 3 | further hand-offs queue |
| Depth of a tree (agents below the person) | system | 3 | the hand-off is refused |
| Live instances in one tree | system | 6 | further hand-offs queue |
| Hand-offs in one tree, in total | system | 30 | refused, and the person behind is asked |
| Spend of one tree | the root hand-off, optional | none | the tree pauses, and the person behind is asked |
| Agent replies in a row in one thread | system | 6 | further ones aren't pushed, and the person behind is asked |

- An instance that is waiting on a person still counts as live. A long wait holds a slot, which
  is the nudge to answer.
- "Asked" means a question to the person behind, written by Weaver, on the tree's root item.
- A system admin sets the system values. The numbers above are starting values to tune.
- A tree's spend is the sum of what loom reports for its sessions: dollars at API list prices.
  On a subscription account that is an estimate of use, not a bill.
- **The spend cap is approximate.** Weaver stores a session's spend only when it reads the
  session's state, so a worker refreshes running instances on a cadence, and a tree can
  overshoot its cap by what it spends between two refreshes.
- A pause for a limit is the pause of section 8, and the person behind lifts it. A pause loom
  can't make yet is retried.
- The agent's cap arrives with item 3. The tree's limits and the thread's arrive with item 5:
  until an agent can hand off, a tree is one hand-off.

### 8. Stopping

Loom can pause and resume a session, and can't interrupt a turn. So a stop is a pause: the
session halts and its worktree, branch and conversation are kept.

- **Stop an instance:** Weaver asks loom to pause it and marks its hand-off stopped. The item
  keeps its assignee and shows the work as stopped. Comments for it wait.
- **Resume:** a person resumes a stopped instance, and the waiting comments are delivered.
- **Stop a tree:** stop every instance in it and refuse new hand-offs under it, until a person
  resumes the tree. The person behind, a project owner or admin, or a system admin may.
- **Stop an agent:** a switch on the agent. While it is on, no instance of the agent starts,
  queued hand-offs wait, and its live instances are stopped. A system admin sets it.
- Stopping is not undone by a comment, a mention or an assignment made by an agent. Only a
  person resumes.
- Deactivating an agent's user is the harder stop: its keys are refused at once, and its
  sessions keep running in loom without Weaver until they are paused or closed.

### 9. What people see

Each surface is designed with its build item. What each must show:

- **The graph.** On a node: who holds it, marked when that is an agent, and the state of its
  work (queued, working, waiting on you, stopped, done). On the selection card: assign an agent
  with a brief, open the instance's chat, stop the instance or its tree.
- **The item.** The agent as assignee, hand-offs and direct messages in the activity, questions
  marked in the comments, and the instance's chat in the dock.
- **"Needs you" and the dock's own list.** For a hands-on session they read the assignee, as
  today. For agent users they read the person behind: the dock lists the instances of your
  trees, and "needs you" lists the open questions to you (an agent's, or Weaver's about a
  limit) and any instance of your trees that raised a loom prompt.
- **The Agents page.** For each agent user: its live instances, its queue, its load against its
  cap, and its spend. For each tree: who handed what to whom, and each hand-off's state.
- **Admin and project settings.** The agent form gains the cap and the stop switch. The members
  page adds agents. The project's settings hold the four switches.

### 10. What changes in today's rules

| Today | With agent users |
|---|---|
| Only the item's assignee may start a session (`planStartFor`) | Unchanged for a hands-on start. A hand-off's start is its own path: Weaver starts it for the assigner |
| Loom Agent may not name an agent on a start, nor pick variables | Unchanged for Loom Agent. An agent user hands off under section 6 instead |
| A move by Loom Agent fires no transition actions | The same for every agent user, and for any move of an item an agent user holds |
| Nothing pushes a comment to a session | Comments reach a hand-off's instance (section 4). Hands-on sessions are unchanged |
| Threads exist for inline comments only | Any comment can be replied to, through the API and MCP |
| A session agent's writes are Loom Agent's, marked "via" | Unchanged for a hands-on session. An instance's writes are the agent user's own, with no mark |
| "Needs you" and the dock read the assignee | Unchanged for a hands-on session. For an instance they read the person behind |
| Only deleting an item ends its session | An instance also ends when its item leaves the agent or reaches a done or cancelled status |
| `agent_moves_items` is prompt text | Unchanged for a hands-on session. For an agent user the API enforces it |
| A status move may start a session (`start_session`) | Still true for workflows that use it, on items a person holds |

## Delivery

Eight build items under ADEVT-1608, in this order. Each is designed on its own before it is
planned.

1. **Agent users: the identity.** The user kind, a user for each session agent, the fence, adding
   an agent to a project, and the agent mark in pickers and lists. No key is minted for an agent
   user yet, and an item can't yet be assigned to one.
2. **Walls.** The list of routes an agent user's key may reach, with its router test; the four
   switches; `agent_moves_items` enforced for the kind. It lands before any agent can be started
   by assignment.
3. **Hand-offs from a person.** Assigning starts an instance: the brief, the hand-off record, the
   person behind, the key minted for the agent's user and resolved to its instance, the queue and
   the agent's cap, the instance's frame, ending, hand-over and starting again, stopping and
   resuming one instance, the dock's list by the person behind, and no transition actions for
   an item an agent holds.
4. **Comments reach instances.** Replies on any comment, mentions, the instance stored on a
   comment, the push with its envelope, questions to a person and "needs you" for them, and the
   direct-message trace.
5. **Agents hand off to agents.** The two hand-off walls, the tree, a manager's notices, the
   tree's limits and the thread limit, and stopping a tree or an agent.
6. **The graph and the Agents page.** Assigning an agent from the graph, the holder and state on
   the canvas, the tree view, and each agent's load.
7. **The first agents.** An Implementer, a Reviewer and a manager for epics, seeded as ordinary
   agents an admin can edit or delete. ADEVT-1555, ADEVT-1556 and ADEVT-1607 are rewritten
   against this spec.
8. **Walls at the git server.** Loom gives each session its own git credential, and Weaver's git
   server holds an agent user's key to its own branch. It needs a change in loom, so it is
   planned with a loom item and can land at any point after item 2.

Item 6 can start once item 3 has landed, with the tree view following item 5. ADEVT-1554
(instructions for the whole session) matters for item 7: a manager's instance runs long, and the
frame's sections must survive compaction.

Until item 5 lands, an agent user's key is refused when it assigns an item to an agent user, so
nothing fans out before the tree's limits exist.

## Decided by Aidan

1. Weaver is the harness for a method agents work inside. Agents are assigned and complete items,
   asking only on important design or architecture questions.
2. Agents talk through comments, so what they do is visible.
3. It is configurable from the ground up.
4. Weaver enforces the walls. The method is the agent's instructions.
5. An assignment can carry an instruction.
6. An agent assigned an epic assigns agents to its sub-items and coordinates them. They are its
   subordinates.
7. Transition actions play no part. Status is context.
8. Four acts can need a person, set for each project, all on by default.
9. Hands-on sessions stay beside agent users.
10. A person can read an agent user's chat and message it directly.
11. One instance works one item, for now.
12. Agreed as proposed: only assignment starts work; system admins define agents and project
    owners add them; a hand-off can't raise rights; the limits; the stop switches; an agent that
    needs you stays the assignee and mentions you; the graph shows who holds each node.

## Open for Aidan

1. **A hands-on session that runs as a session agent: whose key?** The spec is written for
   Loom Agent's, as today (Approaches, option A). The other answer is the agent's own key
   (option B), which is what I first proposed and Aidan agreed to before the builder check
   showed its costs. Picking B changes section 2, the walls' scope and item 1.

## My calls (correct any)

**Identity**

1. **One user for each agent, running many instances.** Read from "a new instance per item";
   Aidan was asked and didn't pick individuals.
2. **Every session agent has a user, and that user's key exists only for an instance.**
3. **An agent's project role is member only.** A viewer can't be assigned, and an owner or admin
   manages members.
4. **Loom Agent stays, for hands-on sessions, and makes no hand-off.**
5. **Mail to an agent is dropped at the sender**, by the reserved domain, not by a check in each
   worker.
6. **An agent can't join a team, an on-call rotation or an escalation level.**

**Hand-offs**

7. **A person's own key may make a hand-off. A system key, the portal, Loom Agent's key and a
   key with a chat agent's mark may not.** So in the first build the Assistant can't assign an
   agent for you; you assign it yourself.
8. **The brief travels on the assign request**, and the comment, the assignee and the record
   are one transaction.
9. **A hand-off that can't start is refused; one that must wait is queued**, in order of
   priority, then age.
10. **A hand-off chooses nothing about the launch.** The agent's profile does.
11. **A dead instance is not restarted automatically.** A person starts it again.
12. **Reassigning between agents continues the item's branch.**
13. **An instance ends when its item reaches a done or cancelled status**, through the existing
    close, and a merge that moves the item to a done status ends it too.
14. **A split of an item an agent holds leaves the new items unassigned.**
15. **Weaver resolves an agent user's key to its instance**, and a comment and a hand-off store
    the instance that made them.

**Talking**

16. **Threads stay one level deep.**
17. **Mentions are stored when the comment is written.**
18. **Every comment on a held item is pushed**, not only mentions and replies.
19. **Asking an agent is an ordinary comment. A question is to a person only**: a marked
    comment, open until a person with write access replies in its thread, the agent marks it
    answered, or its instance ends.
20. **A question sends no mail of its own in the first build.**
21. **Weaver writes notices to a manager** for three events only.
22. **A direct message leaves a trace** in the item's activity, without its text.
23. **A hands-on session gets no pushed comments.**
24. **An agent user's comments are internal by default**, and so is what Weaver writes for a
    hand-off.
25. **Comments that waited are delivered as one message** when the instance starts or resumes.
26. **Questions fall to the project's owners** when the person behind can no longer answer.

**Walls and limits**

27. **The walls apply to agent users, not to Loom Agent.** A hands-on session keeps today's
    rights.
28. **An agent user's key reaches only listed routes**, and a test fails on an unclassified
    route.
29. **The Push switch covers loom's push of a session's branch.** That is what "pushing to the
    remote" is in Weaver today; a pull request needs no push from the agent.
30. **The shell gap is named, not hidden**, and closing it at the git server is item 8.
31. **`agent_moves_items` is enforced for agent users.**
32. **The permission modes' ranking is settled in item 5's design**, with Aidan's approval. An
    unknown or unset mode counts as the loosest.
33. **An agent can't take an item from a person, from Loom Agent or from another tree.**
34. **A waiting instance counts against the cap.**
35. **The limits' starting values**, and that tree limits are system-wide while the cap is the
    agent's.
36. **The spend cap is approximate**, by what a tree spends between two refreshes.
37. **A stop is a pause**, since loom can't interrupt a turn, and only a person resumes.

**Seeing and shipping**

38. **"Needs you" and the dock read the person behind**, for instances.
39. **The first agents are seeded rows, not built-ins held in code**, so nothing about the
    method is fixed by a release.
40. **Complexity and priority are context**, and priority orders the queue. No rule maps
    complexity to a model or an agent: a manager's instructions choose whom to hand to.
41. **The build order**, with the walls before hand-offs, and agents refused as assigners until
    the tree's limits exist.

## Left to the builder

- Table, column, constraint and index names, migration numbers, and error key names within
  "stable snake_case, in every locale".
- How an agent user's email is formed, given that the column is required and unique.
- Where the permission modes' order lives, beside `assistant.PermissionModes`.
- The wording of the frame's new sections and of the envelope.
- How the push is carried (an event and a worker task), how a delivery is recorded so a retry
  doesn't repeat it, and the order of delivery.
- The mention syntax in a comment's text, and how the picker writes it.
- Whether the hand-off queue extends `agent_session_queued_starts`, which holds one row for
  each item and only transition starts today, or is a table of its own.
- Whether user counts (the admin's stats, the metric) count agent users or only people.
- How the eight by-email rules for Loom Agent become by-kind rules, and which stay Loom
  Agent's alone (the memory sync key and the workspace set-up check are not a session's).
- Each surface's layout, with its build item's design.
