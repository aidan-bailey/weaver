---
status: implemented
item: personal/ADEVT-1465
repository: aidan-bailey/weaver
commit: a73c6cb
path: docs/superpowers/specs/2026-12-16-superpowers-workflow-design.md
---

# Superpowers Workflow: design

## Why

Dev Workflow (ADEVT-744) puts a person between every stage and runs a different agent for each: a person moves the item, and each move starts a Designer, a Planner, an Implement session or a reviewer. Aidan finds that too much person in the loop and too much separation between agents.

Superpowers Workflow is the automated alternative. One loom session takes an item from design to pull request, and moves the item's status itself as it goes. The person steps in at three points: starting the item, the design conversation, and the merge.

## Goals

- A built-in workflow, **Superpowers Workflow**, on every install, with the statuses New, Backlog, Open, Design, Plan, Execution, Review, Done and Cancelled.
- Moving an item into Design starts one loom session that works the item to its pull request.
- The session moves the item: Design → Plan → Execution → Review, and back when the person asks for rework in the chat.
- In Design the session asks its questions in the session and waits for the person's approval of the design. After that it runs unattended to the pull request.
- The session attaches the approved design to the item as `spec.md` and the plan as `plan.md`, and attaches them again when they change.
- The session moves the item to Review when it starts its final review, and opens the Weaver pull request there.
- Merging the pull request in Weaver moves the item to Done and ends the session.
- The two behaviours the code needs are ordinary workflow settings, so any workflow can use them:
  - **Agent sessions move items.**
  - **When a pull request merges, move the item to** a chosen status.
- The stage instructions are a Weaver skill an admin can edit without a release.

## Non-goals

- Choosing a workflow per item. A project still maps each item type to one workflow (`project_type_workflows`), so one type runs on Dev Workflow or on Superpowers Workflow, not both.
- Mapping any project or type to the new workflow. The owner does that in the project's settings.
- Enforcing who may change status. Today only the prompt stops a session from changing an item's status; nothing in the API does. That stays as it is for workflows with the setting off.
- Telling the session about a move a person makes by hand between Design, Plan, Execution and Review. Such a move changes the label only. The person redirects the session in the chat.
- Parking an item (a move from a working stage back to Backlog).
- Detecting a merge made outside Weaver's Merge (a `git merge`, a forge, the Agents workspace's Land). Only Merge moves the item.
- Any change to Dev Workflow, its agents or its actions.
- Any change to loom.

## Anti-goals

These would make it a failure even if it technically worked:

- **A new project getting Superpowers Workflow as its default.** `List` orders built-in workflows by name, and three fallbacks take "the first default" (`api/internal/service/project.go`). "Superpowers Workflow" sorts before "Task Workflow".
- **A session on any other workflow being told it may change status.** With the setting off, the prompt is the same text as today, byte for byte.
- **A merge that fails, or is recorded twice, because the item could not be moved.** The land is done by then. The move is best effort and is reported.
- **The session moving on from Design without the person's approval.**
- **The session merging its own work, moving the item to Done, or cancelling it.**
- **An admin's edits undone by a restart.** The seed creates the workflow, its actions and the skill once. It never rewrites them.

## Constraints (from the code, at `a73c6cb`)

### Workflows

- `SeedDefaultWorkflows` (`api/internal/service/workflow.go`) seeds Task Workflow and Ticket Workflow in Go at startup, each found by `GetDefaultByName` and skipped when it exists. Dev Workflow is data in the owner's instance, not in the repository.
- `workflows.name` is not unique. `is_default` protects a workflow from deletion and reserves its name (`validateNameNotDefault`), but an admin may edit a default workflow's statuses and transitions.
- A workflow is system-wide (`project_id IS NULL`) or project-scoped. Transition actions attach only to system-wide workflows.
- An item's workflow is its type's mapping, then the project's default (`resolveWorkflowID`, `api/internal/service/workitem.go`).
- A workflow's top-level fields are written in many places with no shared compiler: five `SELECT` column lists and two `UPDATE`s in `api/internal/repository/workflow.go`, the handler's request and response structs, `mcp/workflow_actions.go`, `mcp/tool_save_workflow.go` (schema, key allowlist, diff lines), `mcp/tool_get_workflows.go`, the approval card (`web/src/utils/workflowApproval.ts`, whose `SAVE_KEYS` must match the Go tool's `saveWorkflowKeys`), `web/src/api/workflows.ts`, two near-copy editors (`SystemWorkflowsPage.tsx`, `ProjectWorkflowsPage.tsx`), nine locale files and `test/e2e/lib/api.ts`.
- An update's optional fields are pointers with `omitempty`, so an absent field keeps the stored value and nothing can clear `description` today.

### Sessions and their prompt

- Every session's prompt comes from one template, `api/internal/service/agent_prompt.tmpl`, rendered by `renderAgentPrompt` from `planStartFor` (`agent_session.go`). Its last "How to work" line is "Never change the item's status, assignee or other fields: comment only." Nothing varies by workflow, and `planStartFor` does not load the item's workflow.
- A `start_session` action's rendered prompt, followed by its skill's body, becomes the prompt's `## Task` section. The skill is found as the mover would invoke it in the item's project, never a personal one, and a missing skill fails the action with `transition_action_skill_not_found`. A skill's body is at most 16,384 bytes.
- A session's key is the loom agent bot's. The `agent` tool set already holds `update_items` (with `status`, a status *name*), `upload_attachment` (a local path; the attachment takes the file's name) and `open_pull_request`.
- The trigger engine (`transition_trigger.go`) runs a move's actions only for a signed-in person who is the item's assignee. A move made with any API key, or by the bot, runs none. So a session's own moves start nothing.
- `end_session` with no session on the item is a no-op (`requestTransitionClose`).
- `api/CLAUDE.md` says to set `UpdateWorkItemInput.RunTransitionActions` only on a path a person drives by hand in the browser, and names `WorkItemHandler.Update` as the only one.

### Documents

- Weaver already copies a session's design document and plan to the item's Documents tab (ADEVT-690), as a rendering. MCP cannot read those copies.
- `spec.md` and `plan.md` attachments are Dev Workflow's convention: attachments list oldest first, so the newest of a name is the current one.

### Pull requests

- `PullRequestService.Merge` (`api/internal/service/pull_request_merge.go`) lands the pull request's own live session through loom, then `SetMerged` records it. `SetMerged` returns false when a concurrent Merge or a close got there first. Merging an already merged pull request lands nothing.
- Merge changes no item's status today; its design (ADEVT-1373) listed that as a non-goal.
- A pull request's items are in `pull_request_work_items`. The session's own item has `session_item` set; others are linked by hand.
- The merge answer is `{"data": <pull request + "land">}`.

## Approaches considered

1. **Built in and fixed.** The seeded workflow, with two marks on its row that only the seed sets, and the stage instructions in the repository. Smallest; the wording changes only with a release, and no other workflow can use the behaviours.
2. **Built in, on general settings (picked).** The same seeded workflow, with the two marks as ordinary workflow settings in the editor, the API and MCP, and the instructions as a seeded skill. About half as much work again.
3. **Data only, as Dev Workflow is.** The two settings and nothing seeded. A fresh install has no such workflow and no test covers the real one.

Aidan picked 2 on 2026-12-16. The instructions will need tuning after the first real runs, and a visible setting explains why an item moved by itself.

## Decisions made with Aidan

1. The session asks its design questions and waits for approval of the design. Nothing after that waits for approval until the merge.
2. The design and the plan are uploaded to the item's Attachments as `spec.md` and `plan.md`, as well as appearing in the Documents tab.
3. Approach 2.
4. Cancelled is added to the eight statuses in the item. Moving there ends the session.
5. The move into Design starts the session. Rework is asked for in the chat, and the session moves the item back itself.
6. Merge moves the item to Done and ends the session.
7. A workflow per item is out of scope.

Everything marked *(my call)* below is the designer's, for Aidan to check.

## Design

### Part A. Two workflow settings

**The fields.** Add to `workflows`, in the next free migration:

- `agent_moves_items BOOLEAN NOT NULL DEFAULT false`
- `merged_status TEXT` (NULL means "leave the item where it is")

In JSON they are `agent_moves_items` and `merged_status`, on every workflow read and write: system-wide and project-scoped *(my call: both, since the prompt and the merge resolve whichever workflow the item has)*.

**Writes.**

- Create takes both as optional.
- Update: an absent field keeps the stored value. `merged_status: ""` clears it *(my call: the same convention `update_items` uses for `description`)*.
- `merged_status` must name a status of the workflow as the write leaves it. Otherwise the write is refused with 400 and a new key, `workflow_merged_status_unknown`. That includes an update that replaces the statuses, drops the named one and leaves the setting alone *(my call: refuse, never clear silently)*.
- Any status may be named, whatever its category *(my call)*.

**Everywhere a workflow field travels.** The Constraints list names the places. Each must carry both fields:

- the migration, `model.Workflow`, and every column list and scan in the repository;
- the service's create and update inputs, and the handler's request and response structs;
- `get_workflows` prints both settings for each workflow;
- `save_workflow` accepts both, shows each change as a diff line, and the approval card shows them;
- `web/src/api/workflows.ts` and `test/e2e/lib/api.ts`;
- both editors, and strings in all nine locale files.

**The editors.** Both workflow editors gain the two controls under the description:

```
[x] Agent sessions move items
    A session started on an item moves it through this workflow's statuses.

When a pull request merges, move the item to:  [ Done ▾ ]
```

The select lists "None" and the form's current statuses. Removing the chosen status in the form resets the select to None.

### Part B. The prompt of a session that moves its item

When the item's workflow has `agent_moves_items` set, the session's prompt changes in two places. This applies to every start on such an item: a transition's, a hand start and a queued start.

1. The last "How to work" line becomes a line that still forbids changing the assignee and other fields, and no longer forbids status.
2. A `## Status` section is added. The builder words it. It must say:
   - the workflow's name and the item's current status;
   - every status, as its display name and the name `update_items` takes;
   - the allowed moves, each as from → to with the transition's name;
   - that the session moves the item itself with `update_items`, when the work has reached that stage and as its task says;
   - that a refused move, or a status that isn't where the session left it, means someone else moved the item: read it with `get_items` and carry on from where it is;
   - when `merged_status` is set: never move the item there, since Weaver does at the merge;
   - never move the item to a status in the cancelled category.

The section is general: it names no stage rules, which come from the task. A start with no task (a hand start) is told to keep the status on the stage its work is in, moving only along the listed moves, and to leave the status alone when unsure *(my call)*.

The list of moves is bounded so a very large workflow can't crowd out the task *(my call; the builder picks the bound and what the prompt says past it)*.

With the setting off, the rendered prompt doesn't change. `TestRenderAgentPrompt_Golden` pins that, and a second golden covers the setting on.

`planStartFor` needs the item's workflow, its statuses and its transitions. How the session service gets them is the builder's.

### Part C. The merge moves the item

In `PullRequestService.Merge`, after `SetMerged` reports that *this* call recorded the merge:

- For each item linked to the pull request *(my call: every linked item, not only the session's; a hand-linked item is one the pull request also resolves)*:
  - resolve its workflow; skip it when `merged_status` is NULL, or the item is already in that status;
  - otherwise move it there through the work item service, as the person who pressed Merge, with the transition's actions run (`RunTransitionActions`).
- The move obeys the workflow. With no transition from the item's status to `merged_status`, the item stays put.
- Running the actions is what ends the session: Review → Done carries an `end_session` action (Part D). The trigger engine's rules are unchanged, so the actions run only when the merger is a signed-in person and the item's assignee. A merge called with an API key moves the item and runs nothing.
- When someone other than the assignee merges, the item moves, the session stays live, and the merge answer carries the engine's usual not-assignee warning. Merge has no second way to end a session *(my call: one mechanism, the same rule as a move by hand; the person closes the session themselves)*.
- A failed or skipped move never fails the merge and never unrecords it. The merge answer gains a list saying, per item, whether it moved and why not, with any action warnings. The pull request page shows a failure the way the item page shows a move's warnings. The builder names the field and the keys.
- Weaver records the move on the Logs page, as the guide for capture points describes (`docs/claude/adding-a-server-log-capture-point.md`).
- Merging an already merged pull request, and a call whose `SetMerged` returned false, move nothing.

`api/CLAUDE.md`'s rule on `RunTransitionActions` is amended in the same commit to name Merge as the second path a person drives by hand.

### Part D. The seeded workflow

`SeedDefaultWorkflows` gains a third seed.

**The workflow.** Name `Superpowers Workflow`, `is_default` true, `agent_moves_items` true, `merged_status` `done`. Description: "One agent session takes an item from design to pull request."

| Name | Display name | Category |
|---|---|---|
| `new` | New | todo |
| `backlog` | Backlog | todo |
| `open` | Open | todo |
| `design` | Design | in_progress |
| `plan` | Plan | in_progress |
| `execution` | Execution | in_progress |
| `review` | Review | in_progress |
| `done` | Done | done |
| `cancelled` | Cancelled | cancelled |

**The moves** *(my call: the names and the exact set; the shape is decisions 4 to 6)*:

| Who | Moves | Name |
|---|---|---|
| Person | New → Backlog, New → Open, Backlog → Open, Open → Backlog | Defer, Accept, Prioritize, Deprioritize |
| Person | New, Backlog, Open → Design | Start Design |
| Session | Design → Plan | Approve Design |
| Session | Plan → Execution | Start Execution |
| Session | Execution → Review | Submit for Review |
| Session | Plan → Design; Execution → Plan, Design; Review → Execution, Plan, Design | Back to *stage* |
| Weaver, at the merge | Review → Done | Merge |
| Person | every status but Done and Cancelled → Cancelled | Cancel |
| Person | Done → Backlog, Cancelled → Backlog | Reopen |

Transitions aren't per actor, so "who" is what the instructions and the actions expect, not a permission.

**The actions**, created with the workflow:

| Move | Action |
|---|---|
| New, Backlog, Open → Design | `start_session`, policy `new`, skill `superpowers-workflow`, `continue_branch` on, prompt `Moved from {{from_status}} to {{to_status}}.` |
| Design, Plan, Execution, Review → Cancelled | `end_session`, with a final prompt: the item was cancelled; commit any uncommitted work with a `[{{display_id}}]` message and push; post no comment |
| Review → Done | `end_session`, no final prompt |

- `post_output_as_comment` and `allow_home_repo` are off on all of them *(my call: as Dev Workflow's; an admin can turn them on)*.
- `continue_branch` is on so that an item cancelled and started again keeps its branch and its pull request *(my call)*. A reopened item whose pull request was merged gets a new branch: a continuing start already cuts one when the branch's pull request is merged, or closed with none open.

**When the start can't run.** The move into Design is saved before its action runs, so these leave the item in Design with the engine's existing warning and no new mechanism *(my call)*:

- the mover isn't the item's assignee, or the item has none (`transition_action_not_assignee`): assign the item, move it back and start again;
- a session is already live on the item, for example one started by hand (`transition_action_session_active`): carry on in that session, or close it and move the item again;
- the earlier session is still closing: the start is queued behind it, as any `start_session` is today.

**Seeding rules.**

- The seed runs when no system-wide workflow is named `Superpowers Workflow`. If one exists that is not built in (an admin made it), the seed leaves it alone and logs a warning *(my call)*.
- The workflow and its actions are created together or not at all, so a crash between them can't leave a workflow whose moves start nothing.
- They are created once. A restart never re-adds an action or a transition an admin removed.
- Existing installs get the workflow at their next start. No project is mapped to it.

**New projects keep Task Workflow.** The three "first default workflow" fallbacks in `api/internal/service/project.go` must pick Task Workflow, whatever else is built in. A test pins a new project's default and type map with all three workflows seeded.

### Part E. The `superpowers-workflow` skill

A global skill seeded by a migration, with the same guard as `000079_seed_agentic_workflow_skill`: skipped when a live global skill of that name exists. Its description says it holds Superpowers Workflow's stage rules, for loom sessions and not for the assistant chat. A later change to the shipped text needs a new migration, as `000086` did for `/agentic-workflow`.

The builder writes the body, within 16,384 bytes. It must say the following.

**What this is.** You take this item from design to a pull request in this one session, and you move its status yourself. The person approves the design and merges.

**Design** (the item is in Design).
- Use `superpowers:brainstorming`: ask your questions in the session, lay out the approaches, write the design document and commit it.
- Wait for the person's approval of the document, in the session. Silence, a reviewer's report and your own judgement are not approval.
- On approval: upload the document to the item as `spec.md`, then move the item to Plan.
- On a continued branch, first read what earlier sessions left (the committed design and plan, the item's attachments, the last hand-off) and start the conversation from there.

**Plan** (the item is in Plan).
- Use `superpowers:writing-plans`, and commit the plan. Nobody approves it.
- Upload it as `plan.md`, then move the item to Execution.
- Don't ask how to execute, and never hand the plan to a supervised flow, which waits for the owner's gates *(my call)*.

**Execution** (the item is in Execution).
- Build the plan with `superpowers:subagent-driven-development`.
- Never use `superpowers:finishing-a-development-branch`. Never merge locally, land, or open a forge pull request.
- When the build is done, move the item to Review.

**Review** (the item is in Review).
- Run the closing review of the whole branch and fix what it finds.
- Open the Weaver pull request with `open_pull_request`, then run the repository's final checks and fix failures *(my call: the pull request before the checks, as Dev Workflow's Implement does)*.
- Post one hand-off comment: the branch, the pull request, the head commit, what was built, the tests and checks with their results, the review's findings and what became of them, and the decisions you made along the way.
- Then wait. What the person says in the session is your next task. Fix, push, and stay in Review.

**Going back.** When the person asks for rework that reopens the plan or the design, move the item back to that stage, do the stage again, and come forward through the stages in order.

**Uploads.** `upload_attachment` names the attachment after the file, so copy the document to a file named `spec.md` or `plan.md` outside the worktree and upload that. Whenever a document changes after its upload, upload it again.

**Questions.** Ask in the session. After Design, ask only when the design leaves open something that changes what gets built.

**Always.** Never move the item to Done or Cancelled. Never change its assignee or other fields. Never merge your own pull request.

**Without the superpowers skills** (a session outside loom), follow the same stages by hand.

## Tests

Each at the entry point the real client hits.

- **Workflow API** (handler tests): create and update carry both fields; an absent field keeps its value; `""` clears `merged_status`; an unknown status, and a status dropped by the same update, are refused with `workflow_merged_status_unknown`; the project route behaves the same.
- **Repository:** the new column lists run against Postgres through `scripts/pg-scratch.sh`.
- **Prompt:** the existing golden is unchanged; a new golden covers a workflow with the setting on, with and without `merged_status`; a start on such an item renders the section (through the start's handler).
- **Merge** (handler tests that send the merge request):
  - the session's item moves to the merged status, and a hand-linked item on such a workflow moves too;
  - an item whose workflow has no merged status stays;
  - no transition from the item's status: the merge answers 200, the item stays, and the answer says why;
  - the merger is the assignee: the move's `end_session` action runs;
  - the merger is not the assignee: the item moves, the session stays live, and the answer carries the warning;
  - an API-key merge: the item moves and no action runs;
  - an already merged pull request, and a lost `SetMerged` race, move nothing.
- **Start** (handler tests that send the move into Design): the session starts with the skill's body as its task; a non-assignee and a live session each leave the item in Design with their warning; a restart after a merged pull request cuts a new branch.
- **Seed:** a fresh database gets the workflow with its statuses, moves, settings and actions; a second run changes nothing; an admin-made workflow of the same name is left alone; a new project still defaults to Task Workflow.
- **MCP:** `get_workflows` prints both settings; `save_workflow` accepts them and shows their diff lines; the key lists in Go and `workflowApproval.ts` agree.
- **Web** (Vitest): the approval card parses and shows both fields; the editors' pure helpers reset the select when its status is removed.
- **E2E:** one spec sets both settings in the system editor and reads them back after a reload; one spec merges a pull request against the loom stub and sees the item in Done.
- The full E2E suite runs before the pull request: a third built-in workflow is new to every spec that lists or counts workflows.

## Done when

On a project whose task type is mapped to Superpowers Workflow, Aidan moves an item to Design, answers the session's questions, approves the design, and then, without touching the item again:

- sees it move through Plan and Execution to Review;
- finds `spec.md` and `plan.md` in its Attachments;
- finds a Weaver pull request open;
- presses Merge and finds the item in Done and the session ended.

## Left to the builder

- The wording of the `## Status` section and of the skill's body, within what Parts B and E say they must hold.
- How the session service reads the item's workflow, and how `PullRequestService` reaches the work item service without a dependency cycle.
- The merge answer's new field, its keys and how the pull request page shows a failure.
- The seed's transaction, and whether the actions are written through the repository or the service.
- The migration numbers, and whether the settings and the skill share one migration.
- The bound on the prompt's list of moves.
- The docs: `docs/ARCHITECTURE.md` (the settings, the prompt section, the merge's move, the built-in workflow), the amended `api/CLAUDE.md` rule within its budget, and a guide under `docs/claude/` if adding a workflow field turns out to deserve one.

## Calls the designer made

For Aidan to check; each is marked *(my call)* where it appears.

1. Both settings work on project-scoped workflows as well as system-wide ones.
2. `merged_status: ""` clears the setting; a write that would leave it naming a missing status is refused.
3. Any status may be the merged status, whatever its category.
4. The merge moves every item linked to the pull request, not only the session's.
5. The transition names, and the full set of back moves (any working stage back to any earlier one).
6. The start action continues the item's earlier branch, so a cancelled and restarted item keeps its branch and pull request.
7. Cancel sends the session a final prompt to commit and push before it ends.
8. An admin-made workflow already named "Superpowers Workflow" is left alone, and nothing is seeded.
9. The session never asks how to execute: it uses subagent-driven development, and never a supervised flow.
10. The pull request is opened before the final checks, as in Dev Workflow.
11. A hand start (the item's Start button) on such a workflow gets the `## Status` section but not the skill, which only the move into Design carries. It is told to keep the status on the stage its work is in.
12. Only the item's assignee starts or ends a session through a move, as today. A merge by anyone else moves the item and leaves the session live, with a warning.
13. A move into Design that can't start a session (no assignee, a live session) leaves the item in Design with the existing warning.
