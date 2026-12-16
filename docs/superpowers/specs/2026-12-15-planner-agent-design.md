---
status: implemented
item: ADEVT-952
---

# The Planner agent: tools, instructions and the move into Plan

## Why

Plan is its own stage in Dev Workflow (ADEVT-744 decision 11), but nothing runs when an item moves
into it, and none of the five moves into Plan has an action. The Planner is a third built-in agent,
beside the Assistant and the Designer (ADEVT-877, `docs/superpowers/specs/2026-12-15-designer-agent-design.md`):
it turns an item's approved spec into an implementation plan, `plan.md`, with an adapted copy of
loom's writing-plans, and hands the item over to Implement (ADEVT-752).

**Done when** a test item moved Design → Plan ends with `plan.md` attached, naming its commit, and a
hand-off, all in the item's Planner chat.

## Goals

- A built-in agent `planner` on the `author` tool set and the `own_item` rule, with its own model
  and effort.
- Default instructions adapted from loom's `flow/superpowers/skills/writing-plans/SKILL.md`, so an
  unattended first turn writes, uploads and hands over the plan with nobody present.
- A fixed head on `plan.md` that ADEVT-752's plan check reads.
- The five `run_agent` actions on Dev Workflow's moves into Plan, given exactly, for Aidan to add.

## Non-goals

- Loom's Supervised option (`loom flow submit`), and `loom flow conf status`.
- Keeping the instructions in step with loom's copy (ADEVT-976).
- The end action that runs first on the two moves back into Plan (ADEVT-753).
- Committing `spec.md` and `plan.md` into the repository, naming the committed files, and checking
  the plan against the code (Implement, ADEVT-752, decision 5).
- A tool set of its own. The Planner shares `author` with the Designer, and so has `show_screen`,
  which its instructions don't use.
- A new unattended rule: `own_item` (ADEVT-877) already allows exactly the upload and the hand-off.

## Anti-goals

- A Planner that changes an item's status, assignee or due date, or writes to an item other than
  its own.
- A planning turn that runs anything: the plan's commands run in Implement, which checks the plan
  first.
- Any change to the Assistant's or the Designer's tools, rule, model or instructions.
- A migration that fails on an install where a custom agent already has the key `planner`.

## Constraints

- **No date.** The runner starts Claude Code with `--system-prompt`, which replaces its default
  prompt, and Weaver's frame (`api/internal/service/assistant_prompt.tmpl`) carries no date. The
  Planner can't name `docs/superpowers/plans/YYYY-MM-DD-<feature>.md` itself.
- **No subagents and no `AskUserQuestion`** (`--tools ""`): every question is plain text, and
  writing-plans' self-review is already a checklist the writer runs, not a dispatch.
- **Code only from the mirrors.** The symbol tools (`get_symbols`, `find_symbols`,
  `find_references`) answer from the default branch; `read_code` with `ref` reads any pushed
  branch (the mirror fetches `+refs/heads/*`). Every answer prints the branch and commit it read,
  for example `main (292111e)`.
- **A `run_agent` action needs a skill or a prompt** (`workflow_transition_actions_type_policy`,
  `000104_run_agent`). The Planner has no skill, so each action carries a prompt.
- **A chat keeps the prompt it started with**, and there is one chat per user, item and agent: a
  move back into Plan lands in the item's existing Planner chat.

## Approaches

### The execution choice

writing-plans ends by asking how to execute the plan (Subagent-driven or Native here). On the
unattended first turn nobody is there to answer, and Implement has to read the answer.

- **A. Recommend and carry on.** The Planner picks one by writing-plans' own recommendation rule,
  writes it in the plan's head, and posts the hand-off at once with its reason. A change of mind is
  a message in the chat, and the Planner uploads a new `plan.md`. One place holds the choice: the
  newest `plan.md`, which Implement commits and its session reads. Cost: a change re-uploads the
  whole plan.
- **B. Ask and wait.** Upload `plan.md`, ask in plain text, end the turn, and post the hand-off once
  Aidan answers. Cost: the item has no hand-off until he replies.
- **C. Leave it to Implement.** The plan carries no choice; ADEVT-752's session asks. Cost: one more
  job for ADEVT-752.

**Picked: A** (Aidan).

### A description that is the spec

From Triage or Open, the item's description can be the spec (triage routes to Plan only then), and
no `spec.md` is attached.

- **(i) The Planner uploads the description as `spec.md` first**, then plans as usual. Every plan
  names a `spec.md`, and Implement commits specs one way only. Cost: one more upload.
- **(ii) The plan names the description**, and ADEVT-752 learns to commit the description as the
  spec file.

**Picked: (i)** (Aidan).

### How it is built

- **A built-in agent**, as the Designer was (`docs/claude/assistant-agents.md`, "Adding a built-in
  agent"): a `BuiltinAgents` entry with embedded instructions, a migration that inserts its row, and
  its key reserved in the web. The instructions live in the repository, where
  `TestPromptTools_BuiltinInstructionsNameTheirSetsTools` checks them and ADEVT-976 can keep them in
  step with loom.
- **A custom agent made on the agents page.** No code, but its instructions live only in one
  database: no test checks them, other installs don't get it, and ADEVT-976 has nothing to compare.

**Picked: built-in.** It is the only way that keeps the instructions checked and shipped.

## The design

### The agent

| Field | Value | Where |
|---|---|---|
| key | `planner` | `BuiltinAgents` (`api/internal/assistant/agents.go`), as `AgentKeyPlanner` |
| name | `Planner` | entry and row |
| description | `Turns an approved spec into an implementation plan` | entry and row |
| icon | `clipboard-list` (already in `AgentIcons`) | entry and row |
| tool set | `author` | entry |
| unattended rule | `own_item` | entry |
| model, effort | `opus`, `xhigh` | the row only |
| instructions | `planner_instructions.txt`, embedded beside `designer_instructions.txt` | entry |

- **The migration** `000111_create_planner_agent` (ADEVT-10's unmerged branch holds `000109` and
  `000110`; whichever reaches `main` second renumbers above the other), modelled on
  `000108_create_designer_agent`:
  - up: renames a live custom agent that holds `planner` (`'planner-' || substr(id::text, 1, 8)`),
    then inserts the built-in row with tool set `author`, rule `own_item`, model `opus`, effort
    `xhigh`, `builtin` true and instructions NULL;
  - down: as `000108`'s, for `planner`: clear comments' `via_agent_id`, delete its transition
    actions, move its runs to the Assistant, delete its chats' API keys, then its chats, then its
    row. It leaves `own_item` and the column comment alone, since the Designer still uses them.
- **The web's reserved keys**: `planner` joins `RESERVED_AGENT_KEYS`
  (`web/src/utils/assistantAgents.ts`).
- **The chat needs nothing new.** The tab, the `+` entry and the screens panel come from
  `GET /assistant/agents` and the set, as for the Designer.

### The instructions

A copy of loom's writing-plans (`SKILL.md`, 11,974 bytes; the cap is `MaxAgentInstructionsBytes`,
65,536), adapted. Kept as written: the Overview's first paragraph, Scope Check, File Structure,
Task Right-Sizing, Step Granularity, the plan header's Goal, Architecture, Tech Stack, Global
Constraints and Review Focus, Task Structure, What a Step Contains and Self-Review. Changed:

- **Dropped:** "Announce at start", the worktree context line, "Save plans to", and the whole "In a
  Repo with a Flow Profile" section (no `loom flow conf status`, no Supervised).
- **Its repository.** Plan needs exactly one linked repository (`get_items` with `include`
  comments, attachments and repositories: `include` replaces the default sections). With none or
  several, it says so in a comment, suggests Back to Triage, and stops.
- **What it plans from.** The newest attachment named `spec.md`: `get_items` lists attachments
  oldest first with no dates, so the last one it lists; `read_attachments` reads it. With none:
  - from Triage or Open, when the latest triage hand-off's Route line says Plan, the description
    is the spec: upload it unchanged as `spec.md` with `add_attachments`, then plan from it;
  - otherwise say in a comment that the item has no spec, suggest moving it to Design, and stop.
- **A first plan or a revision.** The run's message says `Moved from <status> to Plan.`, with the
  statuses' display names.
  - **A first plan** (no `plan.md` attached): read the code on the default branch with
    `get_symbols`, `find_symbols`, `find_references`, `read_code` and `search_code`.
  - **A revision** (a `plan.md` is attached: a move back from Implement or Review, or Approve Spec
    again after a Back to Design): read the newest `spec.md` and `plan.md`, the comments after the
    latest plan hand-off (why the item came back: a review finding, a blocker, a changed spec), and
    the branch named in the latest Implement hand-off with `read_code` and `ref`, since the symbol
    tools read only the default branch. With no branch named, read the default branch. Answer each
    reason, keep what still holds, and say in the hand-off how each was answered.
  - **The commit** the head names is the one the last read of the branch planned from printed: on
    a revision, `read_code`'s for the pushed branch, never the symbol tools' for the default
    branch. `read_code`'s `ref` takes a branch or a tag, so no read can pin an older commit.
- **Scope Check.** A spec that covers several independent subsystems would get one plan each; the
  Planner can't create items, so it says so in a comment, suggests Back to Triage to split the item,
  and stops.
- **The head** replaces the **Spec:** line of writing-plans' header with four lines, in this order,
  after the "For agentic workers" line:

  ```markdown
  **Item:** ADEVT-952
  **Planned against:** `aidan-bailey/weaver` `main` at `292111e`
  **Spec:** `spec.md`, attachment `<attachment id>`
  **Execution:** Native: <one-sentence reason>
  ```

  - **Planned against** names the repository, the branch and the commit the answers it planned
    from printed: the default branch for a first plan, the pushed branch for a revision that read
    one.
  - **Execution** is `Subagent-driven` or `Native`, picked by writing-plans' recommendation rule,
    with its reason. The "For agentic workers" line names only the matching sub-skill
    (`superpowers:subagent-driven-development` or `superpowers:executing-plans`).
  - The plan names no repository path for itself or the spec: Implement names the committed files
    and rewrites **Spec:** to the committed path (ADEVT-752).
- **Saving.** Upload the plan to the item as `plan.md` (`add_attachments`, content type
  `text/markdown`). Nothing runs while planning: the plan's commands are for Implement.
- **The hand-off** (Execution Handoff, rewritten): one comment with `add_comments` that names the
  `plan.md` attachment ID (and the `spec.md` one, when it uploaded the description), the commit it
  planned against, the execution choice and its reason, and, for a revision, what changed; it
  suggests Plan → Implement (Approve Plan). To change the execution choice, the user says so in the
  chat, and the Planner uploads a new `plan.md` with the new **Execution:** line and a new
  hand-off.
- **Always:** never change the item's status, assignee or due date; write only to this item. They
  name only `author` tools, which `TestPromptTools_BuiltinInstructionsNameTheirSetsTools` checks.

### The start: five `run_agent` actions (configuration)

Dev Workflow (`3914f1c9-8f4d-43db-9a5c-4962e963eccb`) lives in Weaver's database, so the actions are
added there, through the Assistant's `save_transition_actions` or the workflow editor, once the
build with the `planner` row is deployed. Each runs the agent `planner`, with no skill and this
prompt:

```
Moved from {{from_status}} to {{to_status}}.
```

| Move | Its name |
|---|---|
| Design → Plan | Approve Spec |
| Triage → Plan | Plan |
| Open → Plan | Plan |
| Implement → Plan | Back to Plan |
| Review → Plan | Back to Plan |

On the two moves back, ADEVT-753 puts its end action before this one.

Each action's `session_policy` is `item_chat` and its `post_output_as_comment` is false. Neither is
a choice: the check constraint `workflow_transition_actions_type_policy` (migration
`000104_run_agent`, kept by the later migrations that rewrite it) requires both of every
`run_agent` action, so the Planner's end-of-turn summary is never posted a second time as a
hand-off.

### Tests

- `api/internal/assistant/agents_test.go`: `TestBuiltinAgents_ThePlanner`, as
  `TestBuiltinAgents_TheDesigner`, and the reserved-key test refuses `planner`.
- `TestPromptTools_BuiltinInstructionsNameTheirSetsTools` covers the new instructions unchanged.
- A test that the instructions keep this design's head lines and drop loom's flow section (they
  name `**Planned against:**`, `**Execution:**`, `plan.md` and `spec.md`, and not `loom flow` or
  `AskUserQuestion`).
- The migration: `TestDB_PlannerAgentMigration`, as `TestDB_DesignerAgentMigration`: the row is
  inserted, and a custom `planner` is renamed and keeps its chats; down then up again succeeds.
- E2E: the agents page lists the Planner as a built-in. The dock's keyboard test in
  `test/e2e/tests/admin/assistant-agents-dock.spec.ts` assumes the `+` menu goes Designer then
  Reader; the menu is ordered by name (`ORDER BY lower(name), id`), so the Planner now sits between
  them, and the test follows it.
- Manual, with a real runner (the E2E stub never starts `claude`): the done-when, once the build is
  deployed and the actions are added.

### Docs

`docs/claude/assistant-agents.md` names the Planner beside the Designer as a model for a built-in
agent (`000111_create_planner_agent`). `docs/ARCHITECTURE.md`'s agents bullet ("The built-in
Assistant (`assistant.BuiltinAgents`) is a row too") names all three built-ins: the Assistant, the
Designer and the Planner.

## Calls I made (correct any)

- Identity: key `planner`, name `Planner`, the description above, icon `clipboard-list`.
- Model `opus`, effort `xhigh`, as the Designer's.
- One prompt for all five actions; the Planner tells a revision by an attached `plan.md`, and reads
  the branch only on a move back from Implement or Review.
- A spec covering several independent subsystems stops with a comment suggesting Back to Triage.
- With no spec, it comments and stops, rather than only answering in the chat, so the item shows why.
- The migration number `000111`.

## Left to the builder

- The instructions' exact wording, within the adaptations above.
- How the instructions test reads the text (the embedded string or `BuiltinAgentByKey`).
