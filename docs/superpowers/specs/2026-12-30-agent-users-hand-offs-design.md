---
status: draft
item: personal/ADEVT-1611
epic: personal/ADEVT-1608
repository: aidan-bailey/weaver
commit: 34fe02e
path: docs/superpowers/specs/2026-12-30-agent-users-hand-offs-design.md
---

# Agent users: hand-offs from a person

Batch 2 of ADEVT-1608. It designs one build item, **ADEVT-1611**: a person assigns an item to an
agent user, and an instance starts on it.

The umbrella spec is `docs/superpowers/specs/2026-12-17-agent-users-design.md` (sections 2, 3, 8
and 9). Batch 1's design is
`docs/superpowers/specs/2026-12-22-agent-users-identity-and-walls-design.md`, and what it built
is described in `docs/claude/agent-users.md`. This design must agree with both. Where it
departs, "Where this departs from the umbrella" says so.

## Why

Aidan wants to assign an item to an agent and have it done. Batch 1 made an agent somebody (a
user of its own) and made Weaver's API decide what an agent's key may do. Nothing can run as an
agent yet: assigning an item to one is refused, and no key can be minted for one.

After this batch a person picks an agent in the assignee picker, writes a brief if they want,
and a loom session starts that runs as the agent, holds a key of the agent's user and writes
under the agent's name. The person who assigned stays answerable for it: the instance's waits
come to them, and they can stop it, resume it and close it.

## Words

The umbrella's words stand: agent user, session agent, instance, hand-off, brief, the person
behind, wall, hands-on session. Four more:

- **The record:** the row Weaver stores for a hand-off.
- **Live hand-off:** a hand-off whose state is not `ended`. An item has at most one.
- **The cap:** how many instances one agent may have at once. A field of the agent.
- **Start again:** a person's new hand-off to the agent that already holds the item, after its
  work ended or died.

## Goals

- Assigning an item to an agent user, in the web or through a person's own key, makes a
  hand-off and starts an instance, or queues one.
- A hand-off can carry a brief. It is saved as an internal comment by the assigner, in the same
  transaction as the assignee and the record.
- A hand-off that can't start for a reason the assigner can fix is refused, and leaves no
  comment, no assignee and no record.
- A hand-off that only has to wait is queued, and starts by priority, then age.
- An instance's key belongs to the agent's user, and Weaver knows which instance a key is.
- An instance ends when its item leaves the agent, reaches a done or cancelled status, or a
  person closes it. Its branch is pushed to the origin before loom removes the session.
- A person can stop, resume and close an instance, and start an agent's work again.
- The person behind sees their instances in the dock and under "Needs you".
- No transition action runs for an item an agent holds.

## Non-goals

- **An agent handing off to an agent, and stopping every instance of an agent or a tree.**
  ADEVT-1613. In this batch an agent's key can't set or change an assignee at all.
- **Comments reaching an instance, questions to a person, and notices.** ADEVT-1612. In this
  batch a person talks to an instance in its chat, as with a hands-on session.
- **The Agents page and the graph.** ADEVT-1614.
- **Tools that merge or push, and the first agents' tool sets.** ADEVT-1615. The routes exist
  and are held to the key's own instance (section 6), so a tool is a wrapper added later.
- **Walls at the git server.** ADEVT-1616. An instance's shell can still run git.
- **Assigning several items to an agent at once in the web.** The bulk "Assign to" selects
  keep leaving agents out.
- **A hands-on session that continues an instance's branch.** A hand start still cuts a new
  branch.
- **A phone notification for a hand-off's events.** The instance's own waits already send one;
  the rest show under "Needs you".
- **Fixing ADEVT-1617 for people.** A refused update still leaves the other fields' activity
  events, as today. Only the hand-off's own parts are held to "leaves nothing".

## Anti-goals

- **A refused hand-off that leaves a trace**: a comment with no assignment, an assignee with no
  record, a mail, an activity entry.
- **An instance with nobody behind it.** Every instance has a person who is told when it is at
  rest, dies or can't close: the person behind, or the project's owners once that person can no
  longer act.
- **Work lost without anyone being told.** No automatic ending removes a session whose commits
  exist nowhere but on its own branch, and an ending that could not have the agent commit says
  so on the item.
- **Two instances on one item, or more instances of an agent than its cap**, however requests
  and the worker interleave.
- **A key that acts on another instance's session or pull request**, that keeps its rights
  after its hand-off ended, or that Weaver takes for a person's when it can't tell.
- **A change for a hands-on session.** A hand start, its close (no push), its transition
  actions and its key work exactly as before.

## Constraints (from the code)

Read at `34fe02e`. Function names, not line numbers: `main` has moved since the recon.

### Assignment

- Three paths write an assignee: the create (`WorkItemService.Create`, which the sub-item
  create and the split also call) and the update (`UpdateWithWarnings`). Both refuse an agent
  today with `agent_not_assignable`.
- No transaction spans repositories. Every repository holds the database handle and opens its
  own transaction; `WorkItemRepository.Update` and `CommentRepository.Create` are single
  statements. `CreateWithParentDescriptionUpdate` is the precedent for one repository method
  that writes several tables.
- The update records activity events and SLA rows field by field before it saves, and
  publishes the assignment event before the save. So a refusal that must leave nothing has to
  be decided before the first of them, not where the assignee is checked today.
- The update writes the whole row, assignee and status included, from an earlier, unlocked
  read. A request that changes only a title can write an old assignee back.
- Only the handler knows a request came from a caller. Several internal identities (the
  portal's, queued starts', chat runs') have no key type, as a browser's has none. Some carry a
  kind, so an empty kind proves nothing either.
- The "via agent" mark is looked up when a key is validated, and a failed lookup lets the
  request through unmarked.
- A comment's side effects (activity event, watcher notice, search index) run in
  `WorkItemService.CreateComment` after its insert.

### Sessions

- `AgentSessionService.Start` needs the caller to be the item's assignee, refuses an agent
  caller, and mints the key for Loom Agent through `AuthService.CreateAPIKey`, which refuses an
  agent user. The session's row is written first; a unique index allows one row per item that
  hasn't ended.
- The queue that exists (`agent_session_queued_starts`) is one row per item, built around a
  transition action and its mover, and its worker starts by calling `Start` as the mover.
- A session ends by: an item delete (`EndForItem`: ends the row and revokes the key, leaves
  loom's session running), the close machine (`Close`: wrap-up turn, pause, wait for jobs, copy
  chats, archive, kill), loom losing it (`endGone`), or never getting a loom id (`Sync`).
  Nothing ends one because the item changed assignee or status.
- A failed close step puts the row back to active (`closeFail`), with the session paused.
- No route lets a person pause or resume. A queued `prompt_session` action resumes a paused
  session by itself.
- "Needs you", the dock's list and the push for a waiting session all read the item's
  assignee, and need that user to be a member. "Needs you" and the push list a session only
  when loom groups it as needing someone, or as "your turn" with the verdict `done`. A session
  that ended its turn any other way is listed nowhere.
- `Sync` abandons a row that has no loom id and no queued start after five minutes.
- A session's branch is stored on its row only when the repository's mirror is on
  (`storeBranch`), and `continueBranch` starts a new branch when the mirror doesn't have the
  old one yet. The mirror's fetch after a push is asynchronous.
- Deleting a project touches no session.
- Landing and pushing a session's branch are open to an agent's key under the walls
  (`activeForAct`); the other session routes are closed to it. `PullRequestService.LinkItem`
  lets any member link any item, and a merge moves every linked item.
- Two routes open a pull request for a session. `POST /user/agent-pull-request` resolves the
  session from the key. `POST …/pull-requests` takes a `session_id` in its body and checks only
  the project role, and it is open to an agent's key. So are a pull request's edit, close and
  reopen.
- The route list gates only a key whose user is an agent. Loom Agent's key (every hands-on
  session's), a key with a chat agent's mark and a system key pass every session route their
  role allows, close and send included.

### Loom

- Create answers before the session starts. A title must be unique in a workspace, and a
  workspace holds 16 sessions, paused ones included. There is no idempotency key; a start
  nobody confirmed is found again by workspace and title.
- **Kill removes the worktree and deletes a branch loom made**, merged or not, pushed or not.
  A branch the session was started on (create's `branch`) is kept. The origin is untouched.
- **Push sends the committed tip** to the origin. It never commits, and it works on a paused
  session.
- Create's `branch` continues a branch that exists locally or on the origin.
  `AgentSessionService.continueBranch` already picks an item's last branch and checks it.
- Pause keeps the worktree, the branch and uncommitted files. Resume relaunches the agent
  idle, with the environment written at create. A send to a paused session is refused.
- An agent process that exits shows as `Paused`, the same as a pause somebody asked for.

## Approaches

### Where a hand-off lives and what starts it

1. **A table of hand-offs that is also the queue, with its own worker task and its own start
   path beside today's.** Picked. The record the umbrella asks for and the queue are the same
   rows, so "queued" is a state and not a second table to keep in step. The start path shares
   the session machinery (row first, key, create, confirm) and has its own rules.
2. **Stretch `agent_session_queued_starts` and `planStartFor`.** Both are built on "the mover
   is the assignee" and on a transition action's columns. Every hand-off rule would be an
   exception in code hands-on sessions depend on.
3. **Start from the assignment event.** The update publishes it before the save, so a refused
   update would still start an agent. The umbrella rules it out.

### How the comment, the assignee and the record are saved together

1. **One new repository method writes all of them in one transaction.** Picked. It follows
   `CreateWithParentDescriptionUpdate`, and nothing else changes shape.
2. **Pass a transaction through the repositories.** The first such API in the codebase; wide,
   and nothing else in this batch needs it.
3. **Write in steps and undo on failure**, as the split does. A crash between steps leaves
   exactly the trace the anti-goal forbids.

### Whether the request starts the instance

1. **The worker starts every hand-off; the request never calls loom.** Picked. An assign
   answers at once whatever loom is doing, and refuse-or-queue never depends on loom's
   answer. The cost is a wait of up to one tick (5 seconds) before a start.
2. **The request tries once, then queues.** Faster on a good day, but two start paths, and a
   PATCH that can take a minute.

### How Weaver knows the caller is a person

1. **The handler marks a caller's own request, and one function classifies it.** Picked. Only
   the handler knows; the function refuses everything it can't place.
2. **Infer it from the identity.** The portal and several internal identities look like a
   browser's.

### What an ending does with the work

Decided by Aidan: Weaver pushes the branch before the kill, and a failed push stops the close.
The alternatives put to him were an automatic ending that only pauses, and closing as today.

## Design

### 1. The record

A new table, `agent_handoffs`, in migration `000131_agent_handoffs`. One row for each hand-off:

| Field | Holds |
|---|---|
| item | the work item |
| agent, agent's user | the session agent and its user |
| assigned by | the person who made it |
| person behind | in this batch, the same person |
| made under | the hand-off an agent made it under; always empty in this batch |
| brief comment | the brief's comment, if any; cleared if that comment is deleted |
| session | the instance's session row, once it has one |
| permission mode | the mode the instance was started with |
| continue branch | the branch the instance starts on, when it continues one |
| state | `queued`, `starting`, `running`, `stopped`, `ended` |
| waiting for | while queued: `cap`, `closing`, `loom`, `loom_full` |
| end reason | `reassigned`, `unassigned`, `done`, `cancelled`, `closed`, `died`, `start_failed`, `agent_removed`, `agent_deleted`, `item_deleted`, `project_deleted` |
| error | the reason text of a failed start |
| stopped by, stopped at | who stopped it; empty when nobody did |
| times | made, started, ended; attempts and the next attempt's time |

- A unique index allows one live hand-off for an item.
- `loom_sessions` gets a `handoff_id`. A session row with one is an instance; a row without is
  a hands-on session. Every rule below that says "an instance's session" reads that column.
- An ended hand-off and an ended session are different things. When an item is reassigned, its
  hand-off ends at once, while its session takes minutes to close.

### 2. Who may make a hand-off

One function decides, from the identity and a mark the item handlers set on a caller's own
request (create, sub-item create, update, start again). It allows a hand-off only when all of
these hold, and refuses otherwise with `handoff_needs_person` (403):

- the handler's mark is set (so the portal and every internal identity are out);
- the identity is not a system key;
- its kind is not `agent` (until ADEVT-1613);
- it is not Loom Agent (by the configured address, which `WorkItemService` is now given);
- it carries no chat agent's mark, **and the mark's lookup did not fail**. A failed lookup is
  recorded on the identity, and a hand-off is refused with a retryable error instead of being
  let through unmarked.

A person's hand-off needs nothing beyond their own right to assign the item.

**The same function guards every act on an instance's session** (section 9): stop, resume,
close, copy now, skip the wrap-up, send and answer. A hands-on session's key, a chat agent's
key and a system key can do none of them to an instance. For a hands-on session these routes
answer as before.

In this batch an agent's key can't set or change an assignee: not to an agent, not to a person,
not to nobody. The update, the create and the sub-item create refuse it with
`agent_assign_not_yet`. A split by an agent's key copies a person assignee as today, since the
agent chose nothing. ADEVT-1613 opens the rest.

### 3. Refuse, or queue

**Checked before anything is written or published.** In the update this is before the first
activity event; in the create, before the insert. Each refusal has its own error key:

| Refused when | Key |
|---|---|
| the caller may not make a hand-off | `handoff_needs_person` |
| loom is off, or the agent is deleted, disabled or not a session agent | `handoff_agent_unavailable` |
| the agent is not a member of the project | today's non-member answer |
| no repository can be picked: none linked and no home repository, several linked, or the one picked has no loom workspace | today's `agent_session_repo*` keys |
| the agent's user has no write access to that repository (`resolveRepoWriteAccess`, evaluated for the agent) | `handoff_no_repo_access` |
| the item has a hands-on session that is not closing | `handoff_item_has_session` |
| the item is, or the same request leaves it, in a done or cancelled status | `handoff_item_closed` |
| a `brief` comes without an assignee that is an agent and differs from the current one | `brief_without_handoff` |

The repository is picked as a hand start picks it, with the home repository allowed, against
the links the item will have after the request.

**Queued, never refused:** the agent is at its cap; a session on the item is closing (a
hands-on one, or the previous agent's instance); loom doesn't answer; loom's workspace is full
(its 16-session refusal).

**A failed start.** A queued hand-off is checked again when its turn comes, as its assigner. If
it would now be refused (the agent was removed, the assigner left or was disabled, the
repository was unlinked), or loom rejects the create for a reason waiting won't cure, the
hand-off ends as `start_failed` with the reason. The item keeps its assignee, the person behind
sees it under "Needs you", and a person can start again.

### 4. The save

- A new repository method saves, in one transaction: the end of the item's previous live
  hand-off (if any), the brief's comment (if any), the item's row, and the new record in state
  `queued`. The create has the same for a new item.
- **Every update that changes the assignee goes through that method**, also one that takes the
  item from an agent, so the old hand-off ends in the same transaction. It locks the item's
  row and checks that the assignee is still the one the service read. If it isn't, or the
  unique index refuses the record, the request is refused with a conflict (`item_changed`) and
  the transaction saves nothing. Such a refusal can leave the other fields' activity events,
  as any failed save does today (ADEVT-1617's shape); the hand-off's own parts leave nothing.
- **An update that doesn't change the assignee no longer writes that column.** Without this, a
  title edit read before a hand-off committed would write the old assignee back.
- **The worker reconciles.** A live hand-off whose item is no longer assigned to its agent's
  user is ended as `reassigned` or `unassigned` and its session closed. This should never
  happen; it is the net under the two rules above.
- Everything else happens after the commit: the "handed to" activity entry, the comment's own
  side effects, the close of a previous instance. The assignment event is not published for an
  agent assignee (its mail would be dropped anyway), and the comment's notice to the assignee
  is skipped.
- **The brief:** a `brief` field on the item create, the sub-item create and the update. Up to
  8 KiB; blank is none. The comment's body is the brief as written, internal, authored by the
  assigner. The record ties it to the agent, and the web labels that comment "Brief for
  <agent>".
- **Every assignee writer:** the create, the sub-item create and the update make a hand-off
  when the new assignee is an agent user. An update that leaves the assignee as it is makes
  none. A split drops an agent assignee, so its new items come out unassigned, whoever splits.
- A hand-off cancels the item's queued transition start, if it has one.

### 5. Starting

A worker task, `loom.handoffs`, runs every 5 seconds.

- **Order:** for each agent, queued hand-offs by the item's priority, then the hand-off's age.
  One that waits on a closing session is passed over; it doesn't hold up the rest.
- **The cap:** `max_instances` on the session agent, default 3, set in the agent's editor. What
  counts: every instance of the agent that holds or is about to hold a loom session, which is
  hand-offs being started plus session rows that haven't ended: working, waiting, stopped and
  closing. Counting and claiming are one atomic step (for example, under a lock on the agent's
  row), so two workers can't both take the last place. Lowering the cap stops nothing.
- **The start path** is `AgentSessionService`'s, next to `start`, sharing its steps: the row
  first (with `handoff_id`, and `started_by` the assigner), then the key, then loom's create,
  then the confirm. Its own rules:
  - The agent, account, model, effort, permission mode and tool set are the agent's profile's.
    The request chose none of them.
  - The key is minted for the agent's user by a mint path no route reaches;
    `AuthService.CreateAPIKey` keeps refusing an agent user. It has today's 30-day lifetime.
  - The environment is the repository's default variables. No person's own variables.
  - **The branch.** An instance's row stores its branch whatever the mirror's setting. When
    the item's last instance closed with its branch pushed, or its pull request is open, the
    record names that branch and the new instance starts on it; the mirror is not asked,
    because it may not have fetched the push yet. If loom then refuses the branch, the start
    fails (`start_failed`) and never falls back to a new branch in silence. When the last
    instance pushed nothing, or its pull request is merged or closed, the new one starts a new
    branch.
  - Loom Agent need not be a member of the project.
- **No answer from loom:** the hand-off stays queued as `loom` and is tried again with the
  queue's backoff (15 seconds up to 5 minutes), without giving up. A create that may have
  reached loom is looked for by workspace and title before another is sent, as queued starts do
  today, so one hand-off never has two loom sessions.
- **A hand-off that ends while it has a session row** is never just dropped, whatever its
  state. With a loom session, the session closes as section 8 says. With a create nobody
  confirmed, the row stays and the confirm keeps looking: a session it finds is closed, and
  the row is discarded only when loom answers that there is none. Until then the row holds the
  item's place and counts against the cap. `Sync`'s five-minute abandon skips an instance's
  row.

### 6. The key and its instance

- When Weaver validates a key whose user is an agent, it resolves the key's session row and
  hand-off and carries them on the request's identity. The key lives as long as its session
  row: until the close's last step, as today. **This fails closed:** no open row for the key,
  or a failed lookup, and the request is refused.
- **Once its hand-off has ended, a key only reads, and comments on its own item.** Every other
  write is refused with `instance_ending`, at the gate that holds the route list. That is
  enough for a wrap-up turn to leave a closing comment, and leaves a replaced agent no way to
  move, land, push or create. When the agent was removed from the project or deleted, the
  membership and the active-user checks refuse even that; its wrap-up turn can still commit.
- An agent user's key gets no "via agent" mark. The user is the agent.
- Held to the key's own instance:
  - landing and pushing a session's branch: the route's item must be the instance's item;
  - opening a pull request, by either route: the session must be the key's own;
  - editing, closing and reopening a pull request: only the pull request of the instance's
    own branch;
  - **linking an item to a pull request: only the instance's own item** (decided by Aidan),
    and only to the instance's own pull request. Weaver makes that link itself when the pull
    request opens, so an agent rarely needs to. Unlinking is refused to an agent's key.
- The other session routes stay closed to an agent's key, the reads included, and so do the
  three new ones. Nothing an instance does needs to read its own session through the API.
- Two small walls, for text strangers write: an agent's key gets no `github_issue` results
  from search, and its item create may not set `github_issues`.
- An agent's git push with its key stays refused (`GitService.Open`). Loom pushes with its own
  credential, as for a hands-on session.

### 7. What the instance is told

The first prompt is today's frame (`agent_prompt.tmpl`) with sections only an instance gets:

- the brief, and who gave it; with no brief, that it works the item from its fields;
- who the person behind is;
- how to talk: it writes comments on the item. To ask a person something, it writes the
  question as a comment and ends its turn. Every instance at rest is shown to the person
  behind (section 11), who answers in its chat. It never uses AskUserQuestion. (ADEVT-1612
  replaces this with comments that reach it.)
- the item's status, its workflow's statuses, its priority, complexity, parent, sub-items and
  relations, as context;
- the workflow's allowed moves and that the status is its to move, when the workflow lets
  agents move items; otherwise that it comments only. It never changes the assignee;
- which of the project's four walls are on;
- that Weaver pushes its branch when its work ends, and that only committed work is kept;
- that once the item leaves it or is finished, it can only read and comment on its item.

The agent's standing instructions sit where a session agent's do today. A hands-on session's
frame doesn't change, and its golden files stay byte for byte.

### 8. Ending

An instance ends when:

| Cause | End reason | The close is requested by |
|---|---|---|
| the item is reassigned to a person or another agent | `reassigned` | whoever made the write |
| the item is unassigned | `unassigned` | whoever made the write |
| the item reaches a done or cancelled status | `done`, `cancelled` | whoever made the write; for Weaver's own move after a merge, the person behind |
| a person closes it | `closed` | that person |
| the agent is removed from the project | `agent_removed` | the remover |
| the session agent is deleted | `agent_deleted` | the deleter |

- The hand-off ends with the write. The session then closes through the close machine. A
  hand-off with no session row just ends.
- The item keeps its assignee in every case but the first two. After `closed`, `done` reopened,
  `agent_removed` (once the agent is a member again) or `died`, a person can start again.
- **Agent to agent:** the first hand-off ends and its session starts closing; the second is
  queued as `closing` and starts on the item's branch when the first session's row has ended.
  It waits for as long as that row is open, also when the close failed.

**The push step.** For an instance's session the close machine gains a step, `pushing`, after
the wait for jobs and before the chats are copied:

1. The wrap-up turn runs as today. An instance has its own wrap-up prompt: commit everything
   worth keeping, because Weaver pushes the branch next and uncommitted changes are lost, and
   leave one closing comment on the item. It creates no items.
2. After the pause and the jobs, Weaver asks loom to push the branch. The step passes when
   loom's read shows the session's head pushed.
3. **The push is skipped only when Weaver knows the branch has no commit of its own:** loom
   reports the count as known, as zero, and for the session's current head. Unknown or stale
   means push. (A branch that was landed has nothing ahead either; its commits are on the
   base, which the kill doesn't touch, as for a hands-on session.)
4. A refused or failed push, or a loom too old to push, fails the close with
   `close_push_failed`: the row goes back to active with the session paused and its worktree
   kept. A person can try the close again, close with `skip_push` (offered only after a failed
   push), or resume the session to put right what stopped the push and then close it.
5. The push is Weaver's act. The project's Push switch doesn't apply to it.
6. **Whenever an instance is closed without a finished wrap-up turn** (it was stopped, a
   person skipped the turn, the turn ran out of time), the item's activity says that
   uncommitted changes were not kept.

**A left-over session.** A close can fail after the hand-off has ended, for instance after a
reassignment. The session's row is then open with no live hand-off. It is still shown and
still someone's to deal with:

- the item's agent view shows it beside the item's newest hand-off, with "Try again", "Close
  without pushing" and "Resume", for anyone who may act on an instance (section 9);
- it shows under "Needs you" for the person behind its own hand-off, until its row ends;
- it holds the item's one session place, so a queued successor, and a person's hand start,
  wait for it; the successor's queue line says the previous session's close failed;
- it counts against its agent's cap;
- its key stays read-and-comment only, also after a resume.

A hands-on session's close has no such step.

**A stopped instance.** It has no agent to run a wrap-up turn, so its close goes straight to
the push: its commits are pushed, and what it had not committed is lost at the kill. The item's
activity says the instance was closed while stopped. Nothing resumes it to commit, because
only a person resumes. The close dialog for a stopped instance says so, and a person who wants
the rest kept resumes it first.

**Died.** When loom has lost an instance's session (`endGone`), its hand-off ends as `died`.
It is not restarted. The item's activity records it and the person behind sees it under "Needs
you".

**An item delete** ends the hand-off (`item_deleted`), ends the row and revokes the key as
today, and asks loom to pause the session, best effort. Nothing is killed: the worktree stays
in loom for a person to recover or remove. **A project delete** does the same for every live
hand-off in the project (`project_deleted`), so a deleted project's instances stop counting
against their agents' caps.

**Deactivating an agent's user** (an admin's disable) is as the umbrella says: its keys are
refused at once, its sessions run until someone stops or closes them, and new hand-offs to it
are refused.

### 9. Stop, resume, start again

All three, and every other act on an instance's session (close, copy now, skip the wrap-up,
send, answer), are for a person as section 2 defines one, with a write role in the project.
The three new routes are closed to every agent's key.

- **Stop** (`POST …/items/{n}/agent-session/stop`): loom's pause. The hand-off becomes
  `stopped`, with who and when. A turn in progress is cut off.
- **Resume** (`POST …/items/{n}/agent-session/resume`): loom's resume, then one message from
  Weaver saying who stopped and who resumed it, and to carry on. Refused, with its reason, when
  the instance's key has expired; such an instance is closed and started again. A left-over
  session (section 8) can be resumed too; its hand-off stays ended.
- Both are refused for a hands-on session.
- **Weaver never resumes an instance by itself.** The queued-prompt path that resumes a paused
  session skips an instance's.
- **Weaver follows loom.** An instance found paused that nobody stopped through Weaver (its
  process exited, or someone paused it in loom) becomes `stopped` with no stopper, and shows
  under the person behind's "Needs you". One found running again becomes `running`.
- **Start again** (`POST …/items/{n}/agent-handoff`, with an optional `brief`): allowed when
  the item's assignee is an agent user and the item has no live hand-off. It runs the same
  checks and the same save as an assignment, and the caller becomes the assigner and the
  person behind. It is the one hand-off made without changing the assignee.
- **Cancelling a queued hand-off** is unassigning the item. There is no separate route.

### 10. Transition actions

- `TransitionTriggerService.Run` returns quietly when the item's assignee is an agent user,
  after its "no actions" return and before the "not the assignee" warning. The update refreshes
  the assignee's kind on the row it passes, so a request that reassigns and moves at once is
  read right.
- So no action starts, prompts or ends a session on an item an agent holds, whoever moves it.

### 11. Who sees an instance

- The dock's list, "Needs you" and the push for a waiting session read the person behind for
  an instance's session, and the assignee for a hands-on one, as today.
- **When the person behind is no longer an active member of the project, the project's owners
  stand in for them** in all three. The record keeps the person behind's name.
- **An instance at rest is waiting on someone.** For an instance's session, any state in which
  the agent has ended its turn or is asking counts for "Needs you" and for the push, whatever
  verdict loom gave the turn. A hands-on session is listed as today.
- "Needs you" gains entries that are not a waiting session:
  - an instance stopped by nobody, until it is resumed or closed;
  - a session whose close failed, until its row ends;
  - a hand-off that died or failed to start, while it is the item's newest and its agent still
    holds the item. It clears when a person starts again or reassigns the item.
- The item's activity records: handed to an agent (with or without a brief, by whom), queued
  and why, started, stopped, resumed, ended and why, died, start failed.
- The item's agent session read gains a `handoff` block (state, agent, assigner, person behind,
  what it waits for and its place in line, end reason, stopper), also when there is no session
  row, and names a left-over session when the item has one. Anyone who can read the item can
  read it.

### 12. Other hooks

- **Removing an agent from a project** (`ProjectService.RemoveMember`,
  `AdminService.RemoveUserFromProject`): its live hand-offs in that project end, and their
  sessions close. The items keep their assignee.
- **Deleting a session agent** (`AssistantAgentService.Delete`): all its live hand-offs end,
  their sessions close, and then its user is deactivated, as batch 1 built.
- **The project's member list** says who is inactive, so a deleted agent that is still a
  member is not offered as an assignee.
- **Migration `000129_agent_users`'s down** stays as it is. Once an agent has written
  anything it stops on a foreign key, which loses nothing. Batch 1's guide says this batch
  fixes that down; no down can keep an agent's comments and remove their author, so the guide
  is changed instead: a rollback past `000129` needs the agents' writes dealt with first.
  `000131`'s down drops what it added.

### 13. MCP

- `create_items` and `update_items` take a `brief` beside `assignee`. With several items in one
  update, each gets its own hand-off with the same brief.
- The tool definitions are 25 bytes under their size target, so the new argument is paid for
  by shortening descriptions in the same tools.
- No tool starts again, stops or resumes. A person does those in the web.

### 14. Screens

**The assignee picker** offers agents, in a group of their own below the people, each with the
agent mark. `UserPicker` takes a prop for this, so on-call's use of it stays people only.
Inactive members are left out. The bulk "Assign to" selects stay people only.

**Handing off.** In the item's sidebar, picking an agent doesn't save at once. It opens a
dialog:

```
┌ Hand ADEVT-42 to Implementer ────────────────────┐
│ Brief (optional)                                 │
│ ┌──────────────────────────────────────────────┐ │
│ │ Fix the flaky retry test; don't touch the    │ │
│ │ public API.                                  │ │
│ └──────────────────────────────────────────────┘ │
│ Runs in weaver.                                  │
│ Implementer has 3 of 3 running: this will queue. │
│                              [Cancel] [Hand off] │
└──────────────────────────────────────────────────┘
```

A refusal shows in the dialog, in the reader's language, and nothing is saved. The create form
shows the same brief box under the assignee when the pick is an agent. "Start again" opens the
same dialog.

**The item's agent view** (the dock's pane for the item, and the item page's agent button):

```
Queued    Implementer · waiting for a free place (2nd in line)     [Cancel hand-off]
Starting  Implementer · starting…
Running   Implementer · working · handed off by Aidan      [Stop] [Close]   + the chat
Stopped   Implementer · stopped by Aidan                   [Resume] [Close]
Closing   Implementer · pushing the branch…
          failed: [Try again] [Close without pushing] [Resume]
Ended     Implementer's work ended: the item moved to Done
Died      Implementer's work died: loom lost the session   [Start again]
Failed    Implementer couldn't start: <reason>             [Start again]
```

- The queue line names what it waits for: a free place, the previous session's close (and
  that it failed, when it did), or loom.
- A left-over session (section 8) is a second line under the newest hand-off's, with its own
  buttons.
- For an item an agent holds, the item page offers no "Start agent" and no "assign this item to
  yourself" hint.
- The chat, the reply box, the asks and the close dialog are today's.

**Elsewhere:**

- The session agent's editor gets "Instances at once" (the cap).
- The narrow places that show an assignee (the sub-item list, the mobile card, the inbox) draw
  an agent with its mark.
- The graph's "assign to me" question, when an agent holds the item, says the agent's work
  will end.
- Disabling an agent's user asks with words that fit an agent (it can't "log in").
- Every new string is in all nine languages.

### 15. Tests

At the entry point each client hits:

- **Handler tests** for the create, the sub-item create and the update: a hand-off is made;
  each refusal of section 3 answers its key; each caller of section 2 is refused; an unchanged
  assignee makes none; a split drops an agent.
- **Database tests** (`TestDB_…`): a refused hand-off leaves no comment, no assignee and no
  record; a failed save rolls all of them back; two racing hand-offs leave one; an update
  that doesn't change the assignee can't write an old one back; the cap holds under concurrent
  claims; the queue's order; who sees an instance (the person behind, then the owners).
- **Service tests** with the fake loom: the start path (profile, key for the agent's user,
  default variables, continued branch, the frame's golden file); unconfirmed creates; every
  ending of section 8; the push step's pass, failure, retry and skip, and a push when the
  count ahead is unknown; a left-over session and its waiting successor; a hand-off that ends
  with an unconfirmed create; stop, resume and the expired key; the trigger's quiet skip.
- **Auth tests:** an agent's key resolves to its instance, and is refused when it has none or
  the lookup fails; a key whose hand-off ended can read and comment on its item and nothing
  else; the failed "via" lookup refuses a hand-off.
- **Route tests:** the three new routes are in the router's count and closed to an agent's
  key; land, push, and a pull request's open (both routes), edit, close, reopen and link
  refuse another instance's; Loom Agent's key, a chat agent's key and a system key are refused
  every act on an instance's session.
- **MCP tests:** `brief` on both tools, and the size target.
- **An E2E spec** against the loom stub, which is the item's "Done when": assigning with a
  brief starts a session whose create names the agent's profile; the brief shows as a comment;
  a comment written with the instance's key carries the agent's name; a fourth assignment
  past a cap of three queues and starts when one ends; reassigning to a person ends the
  instance and pushes its branch; a refused hand-off leaves nothing. It replaces batch 1's "an
  agent can't be assigned or picked" case.

### 16. Docs and rules

- A new guide, `docs/claude/agent-hand-offs.md`, listed in the index: the record and its
  states, the one save, the start path, the endings and the push step, and how to add an
  assignee writer or a session route without opening a hole.
- `docs/claude/agent-users.md`, `docs/ARCHITECTURE.md` and `RELEASE_NOTES.md` are brought up
  to date.
- Rules go where there is room: `api/internal/service/CLAUDE.md`,
  `api/internal/workers/CLAUDE.md` and `api/cmd/server/CLAUDE.md`. The root file, `api/CLAUDE.md`
  and `web/CLAUDE.md` are within a few hundred bytes of their budgets and get a link at most.

## Decided by Aidan

1. **An instance's ending pushes its branch before loom's kill.** Weaver has the wrap-up turn
   commit, asks loom to push, and a failed push stops the close and tells the person behind it
   (2026-12-23).
2. **An agent's key links only its own instance's item to a pull request, and unlinks
   nothing.** ADEVT-1613 can widen it to the items of its tree (2026-12-30).
3. Everything the umbrella records as his.

## My calls (correct any)

**Making a hand-off**

1. **The worker starts every hand-off;** the request never calls loom. A start waits up to 5
   seconds.
2. **A failed "via" lookup refuses a hand-off** instead of letting the request through.
3. **An agent's key can't set or change an assignee** until ADEVT-1613, on a create as well as
   an update.
4. **A hand-off is refused when the item has a live hands-on session,** and when the item is in
   a done or cancelled status.
5. **A hand-off is refused when loom is off** or the picked repository has no loom workspace.
6. **The assignment event is not published for an agent assignee.**
7. **The brief is at most 8 KiB,** and its comment is the text as written, labelled in the web
   from the record.
8. **A `brief` with no hand-off to carry it is refused,** not dropped.
9. **An update that doesn't change the assignee stops writing that column,** an update that
   does locks the item's row, and the worker ends a hand-off whose item its agent no longer
   holds.

**Queueing and starting**

10. **The record has a fifth state, `starting`,** and a failed start ends the hand-off as
    `start_failed` for a person to start again.
11. **The cap counts** instances being started, working, waiting, stopped and closing, and a
    left-over session. Hands-on sessions that run as the agent don't count.
12. **Loom's full workspace queues;** any other refusal by loom fails the start.
13. **A hand-off whose assigner has left or been disabled before it starts fails.**
14. **No give-up while loom doesn't answer.** The hand-off stays queued and can be cancelled.
15. **The key keeps the 30-day lifetime.** A stopped instance whose key expired can't be
    resumed; it is closed and started again.
16. **A new instance continues the last one's branch only when that branch was pushed or has
    an open pull request,** and a start on a branch loom can't find fails instead of starting
    from the base.

**The key**

17. **A key whose hand-off has ended only reads, and comments on its own item,** until its
    session's close finishes.
18. **An agent's key opens, edits, closes, reopens and links only its own instance's pull
    request.** The link rule is Aidan's for the item; holding it to the instance's own pull
    request as well is mine.
19. **The session reads stay closed to an agent's key.**
20. **An agent's key gets no GitHub issue results from search and can't set `github_issues`
    on a create.**

**Ending**

21. **A stopped instance is closed without a wrap-up turn,** so its uncommitted changes are
    lost. The activity says so whenever a close had no finished wrap-up turn.
22. **The push is skipped only when the branch is known to have no commit of its own.** An
    instance that only comments leaves no empty branch on the origin.
23. **`skip_push` is offered only after a failed push.**
24. **A session whose close failed after its hand-off ended stays visible and holds the item's
    place** until a person closes it. Nothing times it out.
25. **Removing an agent from a project, or deleting it, closes its instances** (push, then
    kill). The umbrella says "stops".
26. **For Weaver's own move after a merge, the close is requested in the person behind's
    name.**
27. **An item delete or a project delete pauses the instance's loom session** and kills
    nothing.

**Stop, resume, seeing**

28. **Anyone with a write role may stop, resume, close and start again,** not only the person
    behind. Whoever starts again becomes the person behind.
29. **Only a person may act on an instance's session.** A hands-on session's key, a chat
    agent's key and a system key can't stop, resume, close or message one.
30. **Resume sends one message** telling the instance it was stopped and resumed.
31. **Stop and resume are refused for a hands-on session.**
32. **An instance found paused that nobody stopped counts as stopped** and goes to "Needs you".
33. **Every instance at rest goes to the person behind's "Needs you" and phone,** whatever
    verdict loom gave its turn. That is how a finished or stuck instance is noticed.
34. **The project's owners stand in when the person behind is no longer an active member.**
35. **"Told" means "Needs you" and the item's activity** in this batch: no comment by Weaver
    and no mail.

**Tools and migrations**

36. **No MCP tool merges or pushes in this batch,** and none starts again, stops or resumes.
37. **Migration `000129`'s down stays as it is,** and batch 1's guide is corrected.

## Where this departs from the umbrella

1. **The ending is not just "the existing close".** It gains a push step (decided by Aidan),
   because loom's kill deletes the branch.
2. **An agent can't link other items to its pull request** (decided by Aidan). This drops
   section 5's last point, that an agent links several bugs with one root cause.
3. **Removing or deleting an agent closes its instances instead of pausing them** (call 25). A
   paused session whose hand-off has ended would hold the item's one session place for good.
4. **A hand-off has three outcomes, not two:** refused, queued, or failed at its start (call
   10). The umbrella has only the first two.
5. **An agent's key can't read its own session** (call 19). The umbrella's route list has
   those reads, and batch 1 left them for this batch.
6. **Only a person acts on an instance's session** (call 29). The umbrella's call 27 lets a
   hands-on session's key message another session's chat; that still holds between hands-on
   sessions, and no longer reaches an instance.
7. **The owners stand in for a person behind who has gone** (call 34). The umbrella gives
   them the person's questions (its call 26); this gives them the instance's waits too.
8. **Merge and push tools move again,** from the walls' item to this one in batch 1, and now
   to ADEVT-1615 (call 36).
9. **"Its manager and the person behind are told"** is "Needs you" and the activity in this
   batch (call 35). Notices are ADEVT-1612's.
10. **For Weaver's own move after a merge the close is in the person behind's name** (call
    26), since that write has no person of its own.
11. **Batch 1's guide said this batch fixes migration `000129`'s down.** It doesn't (call 37).
12. **Additions the umbrella is silent on:** the refusals of calls 4 and 5, the fifth state,
    the ended key's rights (call 17), the pull request rules of call 18, the walls of call 20,
    the left-over session, and the pause on an item or project delete.

## Left to the builder

- Column names and types, index shapes, and how the cap's count and claim are made atomic.
- The internal shape of the start path's sharing with `start`, and of the confirm for an
  unconfirmed create.
- The exact wording of the frame's new sections, the wrap-up prompt, the resume message and
  every string, in plain language and in all nine languages.
- Where each "Needs you" entry links, and how the feed's row is shaped for one that is not a
  session.
- Which descriptions are shortened to fit the MCP size target.
- The look of the dialog and the agent view beyond the sketches, following the start dialog
  and the session pane that exist.

## Left to later batches

- **ADEVT-1612:** a comment stores the instance that wrote it; comments reach the instance;
  questions and notices; a person's direct message recorded in the activity.
- **ADEVT-1613:** agents as assigners, `made under`, the tree's limits, the permission modes'
  ranking, pull request links widened to the tree, and stopping every instance of an agent or
  a tree.
- **ADEVT-1614:** the Agents page and graph drawn from the record; queued hand-offs seen
  outside the item.
- **ADEVT-1615:** the instance's tool set, with merge and push tools.
- **ADEVT-1616:** walls at the git server.
