---
status: implemented
item: ADEVT-877
---

# The Designer agent: tools, approvals, model and chat

## Why

ADEVT-744's Design stage turns an item into an approved spec: it reads code, talks with Aidan,
shows screens and uploads `spec.md`, and pushes nothing. That fits Weaver's assistant runner
(decision 13), so the Designer becomes a second built-in agent beside the Assistant, on the
groundwork's agent model (`docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`).
ADEVT-751 then writes its real instructions and the action that starts it on a move into Design.

**Done when** a Designer chat on an item reads its repository's code, shows a screen, and uploads
`spec.md`.

## Goals

- A built-in agent `designer` on the `author` tool set, with its own model and effort.
- A fourth unattended rule, `own_item`: an unattended run may comment on and attach files to the
  item it runs on, and nothing else.
- Its chat on the item in the dock, with the screens panel and Widen.

## Non-goals

- Its real instructions and the move-into-Design action (ADEVT-751). This item ships interim text.
- A `designer` tool set split from `author`. The Planner (ADEVT-952) keeps sharing `author`, and
  `show_screen` with it.
- Any change to what a chat asks. In a chat, `add_comments` and `add_attachments` still ask the
  user with an approval card; the rule only answers for a run, where nobody is there to ask.
- Any change to `standard`, `read_only` or `off`.

## Anti-goals

- An unattended Designer run that writes to an item other than its own.
- Any change to the Assistant: its tools, approvals, rule or model.
- A migration that fails on an install where a custom agent already has the key `designer`.

## Approaches (the rule)

On the `author` set, `standard` already allows exactly what this item listed: reads and
`show_screen` without asking, `add_attachments`, and `add_comments` without edits, and `author` has
no status, assignee, due date, delete or settings tool. So the question was what a fourth rule adds.

- **A. Reuse `standard`.** No new code. An unattended run may comment and upload on any item, as
  the Assistant (which can also edit items) already may.
- **B. `read_only`.** The first turn may only read and show screens; a move back into Design can't
  leave a hand-off comment or a revised `spec.md` unattended.
- **C. A new rule scoped to the run's own item.** Needs the run's item passed to
  `DecideUnattended`, a new refusal reason and its locale strings.

**Picked: C** (Aidan). The rule is named for what it does, `own_item`, because the Planner
(ADEVT-952) needs the same rule ("the upload and the hand-off comment by its rule").

## The design

### The agent

| Field | Value | Where |
|---|---|---|
| key | `designer` | `BuiltinAgents` (`api/internal/assistant/agents.go`) |
| name | `Designer` | entry and row |
| description | `Turns a work item into an approved spec` | entry and row |
| icon | `pen-tool` (the ✎ of the groundwork spec's dock mockup) | entry and row |
| tool set | `author` | entry |
| unattended rule | `own_item` | entry |
| model, effort | `opus`, `xhigh` (Aidan) | the row only |
| instructions | interim text, embedded beside `assistant_instructions.txt` | entry |

- **Model and effort live on the row**, which the migration inserts with `opus` and `xhigh`. An
  admin can change them on the agents page, and clearing them falls back to the `assistant_model`
  and `assistant_effort` settings, as for any agent. No code default is added to `BuiltinAgent`.
- **The migration** (the next number, modelled on `000097_create_assistant_agents`):
  1. Renames the key of a live custom agent that already has `designer` (`designer-` and the first
     eight characters of its id). Everything that points at an agent stores its id, so its chats,
     runs, actions and comment marks follow it; old events keep the key they recorded.
  2. Inserts the built-in row: same name, description and icon as the entry, tool set `author`,
     rule `own_item`, model `opus`, effort `xhigh`, `builtin` true, instructions NULL.
  3. Updates the `unattended_rule` column comment to list `own_item`.
- **The web's reserved keys**: `designer` joins `RESERVED_AGENT_KEYS`
  (`web/src/utils/assistantAgents.ts`).
- **The chat needs nothing new.** An agent whose set has `show_screen` gets the screens panel
  (`AssistantAgentSummary.Screens`, `api/internal/service/assistant.go`), and ADEVT-875's
  `ScreenPanel` has Widen. The `+` menu and the tab come from `GET /assistant/agents`.
- **Interim instructions** (my call; ADEVT-751 replaces them): the Designer works with the user
  toward an approved spec for the item. Read the item and its repository's code (`get_items`,
  `read_code`, `search_code` and the symbol tools) before asking; ask one question at a time; show
  a layout or options with `show_screen`; write no code and no plan; once the user approves the
  spec, upload it to the item as `spec.md` with `add_attachments`, and leave a hand-off comment
  with `add_comments` naming the attachment and suggesting Design → Plan. Never change status.
  They name only `author` tools, which `TestPromptTools_BuiltinInstructionsNameTheirSetsTools`
  checks.

### The rule `own_item`

- **Names**: `UnattendedOwnItem = "own_item"` in `UnattendedRules`, after `standard`, and in the
  web's `UNATTENDED_RULES`, with `assistantAgents.rule.own_item.label` and `.description` in every
  locale. Any agent can be given it.
- **What a run under it may do.** The set's no-ask tools never ask, so reads and `show_screen` run
  as always. Of the calls that ask:
  - `add_comments`: allowed when its top-level keys are only `comments` and `edits`, `edits` is
    empty or absent (else `comment_edit`), each comment's fields are only `item`, `body` and
    `internal`, and every `item` is the run's item.
  - `add_attachments`: allowed when its top-level key is only `attachments`, each attachment's
    fields are only `item`, `filename`, `content`, `content_base64`, `content_type` and
    `comment`, and every `item` is the run's item.
  - `show_screen` is allowed, as under `standard`, if it is ever asked about.
  - Every other tool is refused (`tool`). An unknown key at either level is refused
    (`unknown_field`), as `standard` does, because Go's JSON decoding binds a key in any case.
- **Matching an item reference** the way `mcp/refs.go` resolves it: trim it; split at the first
  `/` into a namespace (normalized: `""`, `d` and `default` are `default`) and the rest; split the
  rest at its last `-` into a key and a number (`strconv.Atoi`, above zero). It is the run's item
  when the key equals the item's project key ignoring case, the number is the item's, and a given
  namespace is the item's namespace slug exactly. A bare `KEY-N` is safe to accept: the MCP server
  resolves a bare key only when one project the user can see has it, and the run's own project is
  one they can see, so it is that item or a failed call. Anything else is refused.
- **A new refusal reason**, `RunRefusedOtherItem = "other_item"`, params `tool` and `item` (the
  run's item as `KEY-N`). The model reads: "This run may only write to its own item, KEY-N, so it
  may not use <tool> on another item." plus the usual hand-off sentence. The reason goes into
  `AUTO_REASONS` (`web/src/components/assistant/ApprovalCard.tsx`) and
  `assistant.autoApproval.reasons.other_item` into every locale.
- **The run carries its item.** `DecideUnattended` takes the run's item beside the rule, and the
  run's mark (`assistantRunMark`) holds it: `StartRun` has it from the chat it resolves, and a
  run reattached after an API restart (`Recover` → `ReattachRun`) needs it too, or `own_item`
  refuses every write after a restart.

### Tests

- `api/internal/assistant/unattended_test.go`: table rows for `own_item` (own item allowed,
  bare and qualified; another item, another namespace and a mixed batch refused with
  `other_item`; edits; unknown keys), and the classification test covers the new rule.
- The run path: a service test that a run under `own_item` is allowed a comment on its item and
  refused one on another, and the same after `ReattachRun`.
- The migration: a `TestDB_*` test that the row is inserted, and that a custom `designer` is
  renamed and keeps its chats.
- E2E: `assistant-agent-runs.spec.ts` gains an `own_item` run (the stub's calls on the item land,
  one on another item is refused with the reason shown), and the agents page shows the Designer
  as a built-in with the rule's label.
- Manual, with a real runner (the stub never starts `claude`): the done-when, a Designer chat that
  reads code, shows a screen and uploads `spec.md`.

### Docs

`docs/ARCHITECTURE.md`'s "Unattended runs" bullet, `docs/claude/assistant-unattended-runs.md`
and `docs/claude/assistant-agents.md` name `own_item`; the groundwork spec's "the Designer's own
rule … is ADEVT-877's" points here.

## Calls I made (correct any)

- The rule's name, `own_item`, rather than `designer`.
- Key, name, description and icon as in the table.
- Interim instructions here, replaced by ADEVT-751.
- `author` stays shared with the Planner.
- Model and effort on the row, not as a code default.
- The migration renames a clashing custom `designer` instead of failing or skipping the insert.

## Left to the builder

- Where `Recover` reads a reattached run's item (the run's row or its chat).
- How `DecideUnattended`'s new parameter is shaped (a struct or a second argument).
- The down migration: it must succeed when chats, runs, actions or comments point at the row.
- The locale wording beyond English.
