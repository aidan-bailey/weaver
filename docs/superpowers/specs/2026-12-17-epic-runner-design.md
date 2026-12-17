---
status: approved
item: personal/ADEVT-1607
repository: aidan-bailey/weaver
commit: 7512528
path: docs/superpowers/specs/2026-12-17-epic-runner-design.md
---

# The Epic Runner, hands-on

## Why

Aidan wants Weaver to run more of its own work (ADEVT-1608). The Epic Runner is the first
manager: given an epic, it triages the sub-items, groups them into batches, designs and plans
each batch, has it built and reviewed, and merges it.

ADEVT-1607 describes the runner as an agent user that hands sub-items to an Implementer and a
Reviewer. Nothing that needs exists yet: ADEVT-1609 to ADEVT-1613 are unbuilt, in a chain, and
ADEVT-1615 already seeds "a manager for epics" on top of them.

Aidan chose to build a runner that works on today's code, and to learn from it. What can be
tested now is the method: triage, batching, one design and one plan for several items, and the
close-out. What can't be tested now is the plumbing between agents. So this runner is one
hands-on session that a person starts on an epic they hold, and subagents inside that session
stand in for the Implementer and the Reviewer.

The agent-user manager stays ADEVT-1615's. It takes this runner's method as its starting text
and replaces this runner's row.

## Words

- **The runner**: a loom session started by hand on an epic, running as the Epic Runner session
  agent. It is a hands-on session in the agent users spec's sense: it holds Loom Agent's key,
  and what it writes shows as "Loom Agent via Epic Runner".
- **The person**: whoever holds the epic and started the session. They talk to the runner in
  its chat.
- **Sub-item**: a direct sub-item of the epic.
- **Batch**: a group of sub-items designed in one spec, planned in one plan, built together and
  merged together.
- **Batch plan**: the runner's triage of every sub-item and its ordered list of batches.
- **Run log**: one comment on the epic that the runner edits as the run goes.
- **The frame**: the first prompt's fixed text (`api/internal/service/agent_prompt.tmpl`). The
  agent's instructions are its `## Your role` section.
- **The base**: the repository's default branch as the local repository has it.

## Goals

- Every install has an Epic Runner in the Start dialog's "Run as", as an ordinary session agent
  an admin can edit or delete.
- Started on an epic, the runner reads the epic and every sub-item, triages them, and posts a
  batch plan that the person approves.
- For each batch it writes one design the person approves, writes one plan, builds it with
  subagents, reviews it, runs the repository's checks, and merges the batch into the local
  base, unpushed.
- Each sub-item moves through Design, Plan, Execution, Review and Done with its batch, and ends
  with the batch's spec and plan attached and a comment naming the commits merged for it.
- A long run can find its instructions and its place again after a compaction. This is best
  effort until ADEVT-1554: the anchors of "Long runs" make it likely, and nothing enforces it.

## Non-goals

- **Agent users.** No hand-off, no instance, no key of the agent's own, no comment pushed to a
  session. Those are ADEVT-1609 to ADEVT-1613.
- **An Implementer and a Reviewer as agents.** The runner's subagents do that work. The seeded
  Implementer and Reviewer are ADEVT-1615's.
- **A branch or a pull request for each sub-item.** One session has one branch. The runner
  opens no pull request.
- **Work in parallel.** One worktree builds one task at a time.
- **Any change to the API, the web app, the MCP server or the frame.** The whole change is a
  seeded row and its text.
- **Sub-items of sub-items.** The runner works the epic's direct sub-items. One that has
  sub-items of its own is named in the batch plan and left out.
- **A built-in held in code.** The row is ordinary: nothing about the method is fixed by a
  release, as the agent users spec decided for the first agents.

## Anti-goals

These would make it a failure even if it technically worked:

- **A batch built on a design nobody approved.** Silence is not approval, and neither is a
  subagent's report.
- **A second session started on a sub-item** by one of the runner's status moves.
- **The base pushed, or the main checkout left changed** by anything but the batch's merge
  commit.
- **A sub-item cancelled, reassigned or rewritten** by the runner. It proposes; the person does.
- **A run that forgets its method after a compaction** and carries on as a plain session.
- **Someone else's work in progress taken into a batch.**

## Constraints (from the code)

Weaver at `7512528`. Paths are under `api/internal/` unless they say otherwise.

- **A hand start works on an epic.** `planStartFor` (`service/agent_session.go`) asks that the
  caller is the item's assignee and a project member, and that a repository can be picked; an
  item linked to none runs in the project's home repository. Nothing reads the item's type or
  its sub-items.
- **A start names a session agent by key** (the request's `agent` field, the dialog's "Run
  as"). Loom Agent may not name one.
- **The frame lists no sub-items and no relations.** The runner reads them with `get_items`.
- **The agent's instructions travel only in the first prompt**, between `[Instructions]` and
  `[End instructions]` in `## Your role`. A compaction can drop them. Sending them session-long
  is ADEVT-1554, blocked by a loom item.
- **A session agent's instructions are at most `assistant.MaxSessionAgentInstructionsBytes`**
  (16,384), and instructions plus task must fit `agentMaxTransitionPrompt`.
- **The frame limits what instructions may change.** They may differ from the steps under "How
  to work" (the plan comment, the pull request, the closing summary). They "never lift a line
  above that begins Never, nor the Status or Environment sections". The Never lines are about
  the session's own item: never change its assignee or other fields; never change its status
  (when the frame has no Status section); never move it to the merged or a cancelled status.
- **The frame's Status section describes the epic's workflow**, and only when that workflow has
  `agent_moves_items`. A project's epics are on Task Workflow unless its type mapping says
  otherwise, so the frame says nothing about the sub-items' statuses.
- **The session's key is a member key of Loom Agent, not tied to its item.** It can comment on,
  move, relate and attach to any item of the project.
- **A status move made with a key runs no transition actions**
  (`TransitionTriggerService.Run` returns at once). So the runner's move of a sub-item into
  Design does not start a session, and its move to Done does not run `end_session`.
- **The session tool set `agent`** (`mcp/toolset.json`) has `get_items`, `find_items`,
  `get_projects`, `update_items`, `add_comments` (which also edits a comment by id),
  `relate_items`, `create_items`, `upload_attachment` and `download_attachment` (both take an
  item), and `open_pull_request`. It has no `get_workflows` and no tool that lands or merges.
  `get_projects` lists a project's statuses, and `get_items` gives each item's current status.
- **`upload_attachment` names the attachment after the file**, and attachments list oldest
  first with no dates, so the newest of a name is the last listed.
- **Superpowers Workflow's merged status is Done**, reached today only when a Weaver pull
  request merges. Its move Review → Done is named "Merge".
- **No session agent is seeded today.** The seeded agents are the three chat built-ins. The
  model for a seeded, admin-editable row is the `superpowers-workflow` skill (migration
  `000115_seed_superpowers_workflow_skill`).
- **`assistant_agents` has no author column**, and `loom_sessions.agent_id` and
  `agent_session_queued_starts.agent_id` reference it with no delete action. An agent is
  soft-deleted, and `uq_assistant_agents_key` covers live rows only.
- **A session agent row** needs `place = 'session'`, instructions, a tool set from
  `assistant.SessionToolSets`, an icon from `assistant.AgentIcons`, a key matching
  `assistantAgentKeyPattern` and a name of at most 40 characters
  (`service/assistant_agent.go`). Model, effort, account and permission mode are optional.

## Approaches

### What runs today

- **A. Design only.** Write the method and wait for ADEVT-1613. Nothing is thrown away, and
  nothing is learned from a real run before the plumbing is built around the method.
- **B. A hands-on runner now (picked by Aidan).** One session, one branch, subagents for the
  build and the review. It tests triage, batching and the close-out on real epics. Its shape
  differs from the agent users spec (one instance for each item), so the hand-off part is
  written again in ADEVT-1615.

### How the runner reaches an install

- **A. A file in the repository, and an admin creates the agent from it.** The fastest to
  change between runs, and nothing ships to other installs. A fresh install has no runner.
- **B. A row seeded by a migration (picked by Aidan).** Every install gets a runner an admin
  can edit or delete, as the agent users spec wants for the first agents. A migration runs
  once, so a change to the shipped text is a new migration; Aidan edits his own install's row
  between runs.
- **C. A built-in session agent.** Text changes ship with a release. It is the most code, and
  it fixes the method in a release, which the agent users spec decided against.

### Where the person steps in

- **A. The batch plan and every batch's design (picked by Aidan).** A wrong design costs a
  whole batch, and approving one is a single message.
- **B. The batch plan only.** Longer unattended runs, and a misread batch found at review or
  after its merge.

### How a batch reaches the base

- **A. The runner merges it in the main checkout (picked).** `--no-ff`, unpushed, after the
  checks pass on the merged tree. It is ADEVT-1607's stated behaviour and what Aidan does by
  hand today.
- **B. A Weaver pull request for each batch, merged by the person.** The merge would move
  linked items to Done by itself. But a session's pull request links the epic, not the batch's
  sub-items, and it puts a third wait for the person in every batch.

## Design

### 1. The agent

One row of `assistant_agents`:

| Column | Value |
|---|---|
| `key` | `epic-runner` |
| `name` | Epic Runner |
| `description` | Runs an epic you hold: triages its sub-items into batches, then designs, plans, builds and merges each batch |
| `icon` | `compass` |
| `place` | `session` |
| `tool_set` | `agent` |
| `unattended_rule` | `off` |
| `builtin` | false |
| `instructions` | the method of section 2 |
| `model`, `effort`, `account`, `permission_mode` | unset |

With the launch settings unset, a run starts as a plain session does today, on the workspace's
defaults. An admin who wants the runner on a given model or permission mode sets it on the row.

### 2. The method

This section is what the instructions must say. Their wording is the builder's, within the byte
cap. They are written for any repository: they name no Weaver path, make target or item key.

**Where the instructions differ from the frame.** The frame is written for a session that
works one item to a pull request. It lets a role differ from the steps under "How to work", and
the instructions say plainly that for this role:

- it opens no pull request;
- a commit that serves one sub-item carries that sub-item's ID in brackets, and only a commit
  that serves several carries the epic's;
- the frame's plan comment is the batch plan, and its summary comment is the run's last one.

**The frame's Never lines stay in force, and the instructions say whom they are about.** A role
can't lift them, and this one doesn't need to. They name the session's item, which is the epic:

- The runner changes nothing on the epic but its comments and attachments: not its assignee,
  its fields or its status. When the frame has a Status section, the epic's batches are at
  different stages at once, so no status matches the work, and the section itself says to leave
  the status alone when unsure.
- The sub-items are other items. The frame says nothing about them, and the instructions do:
  the runner moves their status, attaches to them, comments on them and relates them, and
  changes no other field of theirs.

Without this said outright, a session may read "the item" as every item and refuse to move a
sub-item. Questions stay in the session, as the frame says.

**Start**

1. Save the role text. Before anything else the runner copies its instructions, word for word,
   to a file outside the worktree and uploads it to the epic as `epic-runner-role.md`. This is
   the copy it reads again later (Long runs).
2. Read the epic with `get_items`, naming every section it needs, attachments included. If the
   epic has a run log, this is a resumed run: go to Long runs.
3. Read every sub-item in one `get_items` call, with comments, relations, sub-items and
   attachments, and download the attachments that bear on the work.
4. If the item has no sub-items, say so in the session, comment once on the item, and stop.
   The item's type is not checked: an item with sub-items is run as an epic.
5. Follow the start's extra instructions when the person gave some (which items to leave out,
   how many batches to run).

**Triage**

For each sub-item the runner decides, from the item and the code:

- **Is it open to work?** An item in a done or cancelled status is finished. An item already in
  Design, Plan, Execution or Review is someone's work in progress: it is left out, and the
  batch plan says so.
- **Is it still needed?** If the code or a later item has overtaken it, the runner proposes
  dropping it. It never cancels one.
- **Is it clear enough to build?** If not, what is missing becomes a question for the batch's
  design, or, when nothing can be designed without the answer, a question in the batch plan.
- **What does it depend on?** Its `blocks` and `blocked_by` relations, and dependencies the
  runner finds in the code. It records one it finds between two sub-items with `relate_items`.
  An item blocked by something the run won't finish (an item left out, one proposed for
  dropping, or an open item outside the epic) is left out too, and the batch plan asks the
  person about it.
- **How big is it?** Its complexity field when set, and the runner's own reading otherwise.
- **Can the runner move it?** The method assumes Superpowers Workflow's statuses: design, plan,
  execution, review and done, by name. The runner checks each sub-item's project with
  `get_projects`. An item whose workflow lacks those names is worked and commented on, and
  never moved: the runner can't tell which of another workflow's statuses means what. For such
  an item it also can't tell work in progress from waiting, so the batch plan gives its status
  and the person's approval settles whether it is in.
- **Has it sub-items of its own?** Then it is left out and named.

**The batch plan**

- A batch holds items that one design can cover and that can be built together. Batches are in
  dependency order: no item is in an earlier batch than one it is blocked by. Two to five items
  is the usual size, and an item too large to share a design is a batch alone.
- The runner posts the batch plan as a comment on the epic: each sub-item's triage in a line,
  the batches in order with the reason for each grouping, the items left out and why, the
  items it proposes dropping, and its questions.
- It then waits for the person's approval in the session. What the person changes, it changes
  in the comment.
- On approval it posts the run log (Long runs) and a one-line triage comment on each sub-item
  that says which batch it is in, or why it is in none.

**Each batch**

Before a batch starts, the runner reads `epic-runner-role.md` and the run log again, and merges
the base into its branch so the batch builds on what has landed since.

1. **Design.** Move the batch's items to Design. Run superpowers:brainstorming once, for the
   whole batch. The runner settles what it can from the items and the code, and asks the person
   only what it can't. It writes one design document, commits it, and waits for the person's
   approval in the session. On approval it uploads the document (Attachments) and moves the
   items to Plan.
2. **Plan.** Run superpowers:writing-plans and commit the plan. Each task names the sub-item it
   serves. Nobody approves the plan, and it is not submitted to a supervised flow. Upload it
   and move the items to Execution.
3. **Execution.** Build the plan with superpowers:subagent-driven-development: an implementer
   and a reviewer subagent for each task, one task at a time. When the plan is built and
   committed, move the items to Review.
4. **Review and checks.** Run the closing review of the whole batch that the execution skill
   describes, and fix what it finds. Merge the base into the branch. Run the checks the
   repository's `CLAUDE.md` and guides name, on that merged tree, and fix failures until they
   pass.
5. **Merge.** First the runner makes sure the base has not moved since its checks ran
   (`git merge-base --is-ancestor <base> HEAD`); if it has, another session merged meanwhile
   and the runner goes back to step 4, so no tree lands that no check ran on. Then, in the
   repository's main checkout (the first entry of `git worktree list`), it merges the branch
   into the base with `--no-ff` and a message that carries the epic's ID and names the batch.
   Never push the base. The runner makes no other change there: no checkout, stash, reset or
   commit. If the main checkout is not on the base, or git refuses the merge, the runner
   changes nothing and asks the person. If the merge stops on a conflict, it undoes it with
   `git merge --abort` there and asks. If its own permission mode or sandbox
   refuses the write outside its worktree, it gives the person the one command to run, waits,
   and checks the merge commit before the close-out.
6. **Close-out.** Comment on each item of the batch: the merge commit and the commits merged
   for it, found by its ID. Move each item to Done. Update the run log.

It does not use superpowers:finishing-a-development-branch. When the superpowers skills are not
available it follows the same stages by hand.

**After the last batch**

One comment on the epic: the batches and their merge commits, the items done, the items left
out or proposed for dropping, the decisions made along the way, and anything done differently
from the batch plan. The epic's status is the person's to move.

**Going back**

When the person asks for rework that changes a batch's plan or design, the runner moves the
batch's items back to that stage, does it again, and comes forward in order. A design that
changed needs approval again. Rework asked for after a batch merged is new commits and a new
merge, and the items' comments name both.

**Statuses**

- All of a batch's items move together: Design, Plan, Execution, Review, Done.
- The runner moves a sub-item only along its workflow's transitions. When `update_items`
  refuses a move, or an item is not where the runner left it, someone else moved it: the runner
  reads it and tells the person before going on.
- It moves an item to Done only after the merge of step 5. It never moves one to Cancelled.

**Comments**

| Where | When | What |
|---|---|---|
| The epic | after triage | the batch plan |
| The epic | on its approval, then edited | the run log |
| Each sub-item | on the batch plan's approval | its batch, or why it has none |
| Each item of a batch | when its design is approved | that it is in batch N, with the spec attached |
| Each item of a batch | after the merge | the merge commit and its own commits |
| The item a question was about | when the person answers | the question and the answer |
| The epic | at the end | the summary |

**Attachments**

- A batch's documents are named for the batch: `batch-1-spec.md`, `batch-1-plan.md`. An item's
  own `spec.md` and `plan.md`, when it has them, are never overwritten or confused with these.
- Each is uploaded to the epic and to every item of the batch. The runner copies the document
  to a file of that name outside the worktree and uploads that.
- A document that changes after its upload is uploaded again; the newest of a name is current.

**Questions**

The runner asks in the session. Before a design is approved it asks what it can't settle from
the items and the code. After that it asks only when something left open changes what gets
built; otherwise it decides and records the decision in the run log. An answer that settles
something about a sub-item is also written on that item, so the decision is where the work is.

**Long runs**

The instructions live only in the first prompt, so a compaction can drop them, and a runner
can't notice what it no longer remembers. Three anchors sit outside the instructions:

- **The saved role text**, `epic-runner-role.md` on the epic. The session copies it from its
  prompt itself, so the copy is as exact as the model makes it; nothing checks it.
- **The run log**, one comment on the epic, headed "Epic run", that the runner edits with
  `add_comments`. Its first line tells whoever runs the epic to read `epic-runner-role.md`
  before any step. Then it holds: the approved batches; for each, its stage, its spec and plan
  paths and its merge commit; the decisions made; the open questions; and the next step. The
  runner updates it at every stage change. A session that remembers only that it is working
  the epic reads the epic, as the frame tells every session to, and finds the pointer there.
- **The summary.** The instructions ask that any summary of the session keep three facts first:
  that it runs as the Epic Runner on this epic, that its instructions are in
  `epic-runner-role.md`, and that its place is in the "Epic run" comment.

What the runner does with them:

- **Re-reading.** At the start of each batch, and whenever it finds its context was summarised,
  the runner downloads `epic-runner-role.md`, reads it, and reads the run log.
- **A resumed run.** A session started on an epic that has a run log (after a session died, or
  on a continued branch) reads the log and the sub-items' statuses, tells the person where the
  run stands, and carries on from there once they agree.

### 3. The migration

A new pair from `make migrate-new name=seed_epic_runner_agent`.

- **Up:** insert the row of section 1 with a fixed id, unless a live agent already holds the
  key `epic-runner`. An admin's agent of that key is never renamed or touched: the row is not a
  built-in, so nothing in code looks the key up. A second up, after a down that soft-deleted
  the row, revives it while it still has the key and no live agent holds that key.
- **Down:** act only on the row with the fixed id, so an admin's agent of that key survives a
  rollback. Delete it when nothing references it; otherwise soft-delete it, since the
  references (comments, sessions, queued starts, actions) have no delete action.
- The instructions are a dollar-quoted string in the migration, as the skill's body is in
  `000115`.

### 4. Tests

- **`TestDB_EpicRunnerAgentMigration`** (`make test-db`), modelled on
  `TestDB_SuperpowersWorkflowSkillMigration`: the up migration leaves one live `epic-runner`
  row with section 1's values; with an admin's live agent of that key in place the migration
  succeeds and leaves it alone, up and down; the down removes the seeded row, and soft-deletes
  it when a session references it.
- **A test that CI runs** (`make test`), since CI does not run `make test-db`. It reads the
  instructions from the embedded migration and holds them to
  `assistant.MaxSessionAgentInstructionsBytes`, to the `agent` set's tool names (no tool the
  set lacks, as `TestPromptTools_BuiltinInstructionsNameTheirSetsTools` does for built-ins),
  and to the names the method turns on: each stage, both batch document names,
  `epic-runner-role.md` and the run log's heading.
- **The row passes the service's own rules** for a session agent (key pattern, name and
  description limits, icon, tool set), checked by one of the two tests above, so the admin form
  can open and save the seeded row.
- **Existing suites.** A seeded session agent appears in every install's Start dialog and
  Agents admin page. The builder runs the E2E specs that list or count agents and fixes any
  that assumed none.

### 5. Docs

- `docs/claude/assistant-agents.md`: a short part on a seeded, ordinary session agent, beside
  "Adding a built-in session agent": what the migration must hold, that the text changes only
  by a new migration, and the trap that a seeded agent shows in every Start dialog.
- `docs/ARCHITECTURE.md`: the Epic Runner beside the `superpowers-workflow` skill.
- `RELEASE_NOTES.md`: the feature, and the upgrade note (seeded by the migration, skipped when
  a live agent holds the key).

## ADEVT-1607's open questions

| Question | For this runner |
|---|---|
| 1. Epics only | Any item with sub-items is run. One with none: the runner says so and stops |
| 2. Branches | One branch, the session's. Each batch is merged into the local base, and the next batch starts by merging the base back in |
| 3. Parallel work | None: one task at a time. The agent users spec's limits answer it for ADEVT-1615 |
| 4. Done | The runner moves a batch's items to Done after its local merge |
| 5. Approvals | The batch plan and every batch's design |
| 6. Long runs | The saved role text and the run log, until ADEVT-1554 |
| 7. Attachments | `batch-N-spec.md` and `batch-N-plan.md`, on the epic and on each item of the batch |
| 8. Built-in or admin-made | A seeded ordinary row |

## What ADEVT-1615 takes over

- The manager for epics as an agent user: assigned, not started by hand; sub-items handed to
  the Implementer and the Reviewer, each on its own branch with its own pull request; questions
  through comments; the Merge and Done walls.
- This runner's row. ADEVT-1615 decides whether its manager replaces the row, or the hands-on
  runner stays beside it for work that wants a conversation.
- Triage, the batch plan, batch documents and the run log carry over as text.

ADEVT-1607's description still describes the agent-user runner. The frame forbids the session
to change it, so the person rewrites it, or asks the session to.

## Done when

- On a fresh database and on an upgraded one, the Start dialog offers Epic Runner, and the
  Agents admin page can edit and delete it.
- The tests of section 4 pass, with `make test` and `make test-db`.
- By hand, on a real loom, which no test covers: a person starts a session as Epic Runner on a
  test epic with at least three sub-items, all on Superpowers Workflow. It posts a batch plan
  and waits. It takes at least two batches through design, plan, execution, review and a local merge, waiting for approval
  of each design. Every item ends in Done with its batch's spec and plan attached and a comment
  naming its commits, and the base is not pushed.

The run by hand is the person's to start: a session can't start a session as an agent.

## Decided by Aidan

1. Build a runner that works today, beside the design, knowing part of it is written again in
   ADEVT-1615.
2. The runner waits for approval of the batch plan and of every batch's design.
3. It reaches installs as a row seeded by a migration.

## My calls (correct any)

Put to Aidan as proposals and not corrected:

1. One session and one branch, with subagents in place of the Implementer and the Reviewer.
2. The runner merges each batch into the local base itself, `--no-ff` and unpushed.
3. It moves a batch's items to Done after that merge, and leaves the epic's status alone.
4. An item with no sub-items: it says so and stops.
5. Batch documents are `batch-N-spec.md` and `batch-N-plan.md`, on the epic and on each item.
6. A run log comment on the epic, and the role text read again at each batch.

Made while writing this:

7. The role text is saved as the attachment `epic-runner-role.md`, so it outlives the session's
   machine and shows which text ran the epic.
8. Commits carry the sub-item's ID, so the close-out can name each item's commits.
9. The runner opens no pull request.
10. An item already in Design to Review when the run starts is left out as someone's work.
11. The runner never cancels: it proposes dropping an item, and the person decides.
12. It records a dependency it finds between two sub-items as a relation, and changes no other
    field of a sub-item but its status.
13. A sub-item whose workflow lacks the statuses is worked and commented on, never moved.
14. A sub-item with sub-items of its own is left out.
15. A batch is usually two to five items.
16. The checks run on the branch with the base merged in, before the merge into the base.
17. In the main checkout the runner does nothing but the merge, and asks when it can't.
18. The launch settings are unset: the workspace's defaults apply until an admin sets them.
19. The key is `epic-runner`, the icon `compass`, and the row is not a built-in.
20. The up migration skips when a live agent holds the key; the down acts on a fixed id.
21. A test that CI runs holds the text to the byte cap and the tool set's names.

Made after the builder check:

22. Surviving a compaction is best effort until ADEVT-1554. The run log's first line points at
    the role text, and the instructions ask any summary to keep the pointers.
23. The frame's Never lines are kept and read as about the epic. The instructions say outright
    that sub-items are other items.
24. The runner finds a sub-item's statuses with `get_projects` and moves it only when its
    workflow has Superpowers Workflow's five status names. It never maps another workflow's
    statuses, not even to a done one.
25. An item blocked by work the run won't finish is left out, with a question in the batch plan.
26. The main checkout is the first entry of `git worktree list`. When the session can't write
    there, the person runs the merge command and the runner checks the result.
27. The permission mode stays unset even so: a refused merge costs one message for each batch,
    and a seeded row that loosens every install's sessions costs more.

Made after the whole-branch review:

28. Before the merge the runner checks that the base is an ancestor of its branch, and goes
    back to the checks when it is not. A merge that stops on a conflict is aborted. The review
    found that another session's merge, between the checks and the merge, could land an
    unchecked tree or leave the main checkout mid-merge.

## Left to the builder

- The instructions' wording, within the byte cap and section 2.
- The migration's number and the row's fixed id.
- Where the CI test lives and how it reads the text out of the migration.
- The wording of the batch plan, the run log and the progress comments, beyond what section 2
  says each must hold.
- Which E2E specs need a change for a seeded session agent.
- The exact text added to each doc of section 5.
