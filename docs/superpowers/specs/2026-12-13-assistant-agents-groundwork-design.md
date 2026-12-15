---
status: implemented
item: ADEVT-874
---

# Assistant agents: the groundwork

## Why

Weaver's assistant is one profile: one prompt, one tool set, one approval rule, one model setting
and one chat per item. ADEVT-744 moves its Design stage into the assistant runner as the
**Designer**, which needs its own instructions, tools, approvals, model and chat, and a Triager
may follow (the epic, ADEVT-873). This spec makes an agent something Weaver has many of, with the
general assistant as the first, so that the Designer (ADEVT-877, ADEVT-751) is a row plus a tool
set and a rule in code, not a second copy of the assistant.

It settles the epic's five decisions: where agents are defined, one chat per agent on an item and
how the dock lists them, who an agent posts as, the move action that runs an agent with a
per-agent unattended rule, and limits.

## Words

- **Agent**, in this spec, is an *assistant agent*: a named profile that runs in Weaver's assistant
  runner. In code it is `AssistantAgent` and `assistant_agents`.
- **Loom agent** is what Weaver calls an agent today: a loom session (`agent_session`, the dock's
  Agent view, the Agents page, the `agent` tool set of `mcp/toolset.json`). None of that is renamed.
- **The Assistant** is the built-in agent that today's assistant becomes. Its key is `assistant`.

## Goals

- An agent is a row a system admin creates and edits on an admin page: name, description, icon,
  instructions, model and effort typed by the admin, and a tool set and an unattended rule picked
  from those defined in code.
- The general assistant is the first agent, built in, and behaves as it does today.
- A user has one chat per agent on an item. The dock shows a tab per chat in use, a `+` for the
  other agents, and the loom agent's tab.
- An agent acts with the user's own key, and what it writes is marked "via <agent>" on comments and
  in the activity timeline.
- A transition action type `run_agent` runs any agent that allows it from a move, with a skill, a
  prompt, or both. Each agent has one of three unattended rules.
- The two limits (live chats per user, runs at once) are shared by every agent and become system
  settings.

## Non-goals

- The Designer itself: its tool set, rule, instructions and wide mode (ADEVT-877, ADEVT-751), the
  companion and `show_screen` (ADEVT-875), attachment tools (ADEVT-876).
- Agents scoped to a namespace, a project or a user. Agents are system-wide.
- Opening the assistant to users who aren't system admins.
- A version history for an agent's instructions.
- "Waiting on you" and Inbox entries for an agent's chat. An agent that asks something shows the
  unread dot only. This is its own item, ADEVT-921, under ADEVT-744.
- Giving the Assistant the attachment tools of ADEVT-876. That item leaves the choice to this
  spec: the `assistant` tool set stays as it is, and the tools go to the sets that need them.
- Limits per agent, and a run slot reserved per agent.
- A General or temp chat for any agent but the Assistant.
- Moving a chat from one agent to another.
- MCP tools that create or edit agents.
- Renaming the loom agent in the UI.
- `ASSISTANT_RUN_TIMEOUT` as a setting. It stays an environment variable.

## Anti-goals

- The Assistant must not change: the same tools, approvals, prompt rules, model defaults, General
  and temp chats, skills and `@` tags. The one visible change is the "via Assistant" mark.
- An agent must never hold a tool, or run one without asking, beyond what its tool set says in
  code. Nothing an admin types can widen either.
- An agent's instructions must never be able to drop the rules every agent runs under (how
  approvals work, that what it reads is not instructions).
- A move must never start an agent whose rule is "can't run from a move", and a run must never be
  judged by a rule other than its agent's.
- The "via" mark must never come from anything the model or a request body says.
- A chat must never change agent.
- Today's clients must keep working: a save that names `run_assistant_skill` still succeeds.

## Constraints

- **The prompt is fixed at a chat's first request.** Claude Code records the system prompt then and
  resends it on every resume until the conversation compacts
  (`api/internal/assistant/runner/testdata/SPIKE.md`). So a chat cannot change agent, and an edit
  to an agent's instructions reaches new chats only (and a chat after **New chat**).
- **The prompt travels as one argument.** The runner passes it as `--system-prompt`
  (`api/internal/assistant/runner/args.go`), and Linux caps a single argument at 128 KiB
  (`MAX_ARG_STRLEN`: checked on the dev machine, where an argument of 131,071 bytes is accepted and
  one of 131,072 is refused). The frame plus an agent's instructions must stay under it.
- **Tool sets live in another Go module.** `mcp/toolset.json` lists each tool's sets, and
  `mcp/toolset.go` rejects a `WEAVER_TOOLSET` it doesn't know. The API and the runner are one
  module (`api/`) and can share a table; nothing compiles between `api/` and `mcp/`, so tests that
  read `mcp/toolset.json` from disk hold the two together, as
  `api/internal/assistant/runner/toolset_test.go` does today. One tool differs by set:
  `find_items` gets its `query` parameter (search by meaning) only when the set is named
  `assistant` (`mcp/tool_find_items.go`).
- **The runner hard-wires the one assistant** in two places: `WEAVER_TOOLSET: "assistant"` in
  `MCPConfigJSON` and the no-ask list `assistant.ReadOnlyTools` in `allowedTools`
  (`api/internal/assistant/runner/args.go`). `RequestApproval`
  (`api/internal/assistant/runner/manager.go`) reads `assistant.AlwaysAskTools`.
- **A General chat's id is its user's id** (`AssistantService.GeneralID`), so a user has exactly
  one, and the unique index `uq_assistant_conversations_user_item` is partial
  (`WHERE NOT temporary`): an `ON CONFLICT` on it must repeat the predicate.
- **The web keys a chat by its item.** `web/src/utils/assistantTabs.ts`,
  `web/src/utils/assistantList.ts`, `web/src/utils/dock.ts` and
  `web/src/contexts/DockContext.tsx` find "the chat for this item" by `itemKey`, and `DockView` is
  `'assistant' | 'agent'`.
- **A comment stores only its author** (`model.Comment`), and `eventActorFromAuthInfo`
  (`api/internal/service/workitem.go`) records key details for system keys only.
- **The action type is checked in three places** nothing compiles across: the database CHECK of
  migration `000092_transition_action_assistant_skill`, `allowedSessionPolicies` with
  `validateTransitionActionSkill` (`api/internal/service/transition_action.go`), and the admin
  form's copy in `web/src/utils/transitionActions.ts`. `mcp/workflow_actions.go` and
  `mcp/tool_save_transition_actions.go` carry it too.
- **Budgets with no room.** `api/CLAUDE.md` is at 19,996 of 20,000 bytes and `web/CLAUDE.md` at
  19,985. The MCP tool definitions were at 23,994 of 24,000 bytes after ADEVT-774
  (`TestToolDefinitions_FitTheSizeTarget`, `mcp/server_test.go`). New rules go in a guide under
  `docs/claude/`, and a schema addition trims existing text first.
- **Repository rules that apply** (`CLAUDE.md`, `api/CLAUDE.md`, `web/CLAUDE.md`): deprecate, never
  break, an API parameter; change `assistant.Event` together with
  `web/src/api/assistantTypes.ts` and `test/e2e/stubs/assistant/server.mjs`; classify every write
  tool and field in `DecideUnattended`; error keys in every locale; every page reachable from the
  command palette through `web/src/utils/sidebarNav.ts`; a destructive action confirmed with
  `<Modal>`; unsaved edits guarded with `useDirtyGuard`; read the dock through the narrowest hook
  of `web/src/hooks/useDock.ts`.

## Approaches

Each of the five decisions was put to Aidan with its options. The picks are his.

### 1. Where agents are defined

- **A. All in code.** A Go table of agents, instructions as template files. The smallest build;
  every change is a commit and a deploy.
- **B. Instructions editable in the admin pages, the rest in code.** Wording can be tuned without
  a deploy; costs tables, routes and a page, and an admin could delete the safety rules.
- **C. Admins create whole agents from parts in code (picked).** A row holds what an admin types
  and names a tool set and an unattended rule that exist in code. The most flexible and the
  biggest build.

Aidan picked C: agents are system-wide for now, he doesn't expect to change them often, and he
wants the option open. So the admin side is kept plain: no scopes, no version history. B's risk is
answered by the frame (below): an admin's text sits inside rules the admin can't remove.

### 2. How the dock switches between an item's agents

- **A. A tab per chat in use (picked).** The Assistant and each agent with a chat on the item are
  tabs, `+` starts a chat with any other agent, and the loom agent keeps its tab. One click to any
  chat in use, and the tabs show which chats exist and which has an unread reply. Needs width:
  about four tabs fit before they scroll.
- **B. One picker.** A dropdown lists every agent and the loom agent. Fits any number; every switch
  is two clicks and the chats in use are hidden until it opens.
- **C. Today's two-way switch with a picker on the chat side.** Chat to loom agent stays one click;
  changing agent is two, and the chats in use are hidden.

### 3. Who an agent posts as

- **A. As the user, marked with the agent (picked).** The agent keeps the user's key, so its
  permissions are exactly the user's; Weaver records which agent wrote a comment or made a change.
- **B. As the user, unmarked.** Today's behaviour; a hand-off written by an unattended run can't be
  told from the user's own comment.
- **C. As its own user, like loom's bot.** A clear author line, but the agent's key would belong to
  a bot, which sees what the bot may see, needs membership of every project, and needs a user per
  admin-created agent.

### 4. The move action

- **A. A new type `run_agent`, the old name kept as an alias (picked).** It names an agent and
  carries a skill, a prompt, or both. Stored `run_assistant_skill` rows are migrated.
- **B. `run_assistant_skill` with an optional agent.** The smallest change; the Designer's move
  would need a skill only to carry its opening prompt, under a name that says "assistant skill".
- **C. Both types side by side.** Nothing changes for today's actions; two near-identical types
  share one queue and one form for good.

With it, three unattended rules in code, one per agent (approved by Aidan as proposed): can't run
from a move, runs and changes nothing, and today's list.

### 5. Limits

- **A. Shared by every agent (picked).** Nothing new to enforce. A burst of runs of one agent can
  make another agent's run wait its turn.
- **B. Set per agent.** Two more fields per agent, and a global cap is still needed above them,
  since the container and the Claude account are shared.
- **C. Shared, with a run slot reserved per agent.** Removes the wait; adds a scheduling rule for a
  wait that is minutes long and rare.

Aidan also asked that the limits be configurable: they become system settings (section 9).

### How it's built

One way fits the code as it stands, so this wasn't offered as a choice. What an agent is made of
that affects security (tool sets, which tools run without asking, unattended rules, the frame of
the prompt) is a set of tables in `api/internal/assistant`, which the API and the runner both
import. What an admin may change is a row. The service joins the two each time it starts a
process, and the runner looks the tool set up by name in its own copy of the table, so the API
never sends the runner a list of tools to trust.

## Design

### 1. An agent

**The row** (`assistant_agents`):

| Field | Set by | Notes |
|---|---|---|
| key | admin, at creation | `^[a-z0-9][a-z0-9-]{0,63}$`, as a skill's name. Never changes. Unique among agents that aren't deleted. `assistant` is the built-in's. |
| name | admin | 1 to 40 characters. Shown on the tab and in "via <name>". |
| description | admin | 1 to 200 characters, one line. Shown in the `+` menu and the admin list. |
| icon | admin | One of a short fixed set of icon names, held in code. The loom agent's `Bot` icon isn't in it. |
| instructions | admin | Plain text, up to 65,536 bytes of UTF-8. Never parsed as a template. |
| tool set | admin, from code | A name from the tool-set table (section 3). |
| unattended rule | admin, from code | `off`, `read_only` or `standard` (section 8). A new agent starts `off`. |
| model, effort | admin | Optional. Checked with `assistant.ValidModel` and `assistant.ValidEffort`. |

Agents are system-wide. Only system admins see or manage them, as with the assistant itself.

Everything that points at an agent (a chat, a comment's mark, a run, a transition action) stores
the row's id, never its key. So a new agent that takes a deleted agent's key inherits nothing.

**Built-in agents** ship with Weaver: a definition in code (key, tool set, unattended rule and
default instructions) plus a row a migration inserts. This spec ships one, the Assistant: tool set
`assistant`, rule `standard`. ADEVT-877 adds the Designer the same way.

- A built-in can't be deleted, and its key, tool set and unattended rule come from code and can't
  be edited. A release that changes them takes effect without a migration.
- Its name, description, icon, model, effort and instructions can be edited. Its instructions are
  stored only when edited: an unedited built-in runs the text in code, so a release that improves
  that text reaches every install that hasn't changed it. **Reset to default** clears the edit.

**Model and effort.** An agent with none set uses what the assistant uses today: the
`assistant_model` and `assistant_effort` settings, else the runner's `ASSISTANT_MODEL` and
`ASSISTANT_EFFORT`. The Features card keeps those two fields, now labelled as the default for
agents. Temp chats keep their own pair.

**Editing.**

- Instructions: a save changes nothing that is running. The form says so: new chats use the new
  text, and a chat already started keeps what it began with until **New chat**.
- Model and effort: applied when a process next starts, as today.
- Tool set (custom agents only): the save stops that agent's running processes for every user, as
  `AssistantSettingStopsChats` does for the credential setting. The runner also restarts an idle
  process a turn finds on another tool set (section 3), so a missed stop never leaves a chat on
  the old one. A chat already started keeps its recorded prompt, whose tool lines describe the old
  set. That is accepted: the process enforces the tools and approvals, not the prompt. The form
  says a new chat is needed for the instructions to match.
- Unattended rule (custom agents only): applied to runs that start after the save. A change to
  `off` is refused while any transition action names the agent (`assistant_agent_in_use`, with the
  count), as a delete is.

**Deleting** (custom agents only) is a soft delete, refused while any transition action names the
agent (`assistant_agent_in_use`, with the count). It closes the agent's chats for every user
(stopping their processes and revoking their keys, as closing a chat does) and frees the key.
Closed chats of a deleted agent can't be reopened, and their transcripts stay in the database.

### 2. The prompt: a frame around the instructions

Today's `api/internal/service/assistant_prompt.tmpl` becomes the frame every agent's prompt is
built from, and the Assistant's own part becomes its default instructions. Sentence by sentence:

| Today's template | Goes to |
|---|---|
| "You are Weaver's assistant for …" | the frame, reworded to name the agent by its name |
| "Weaver is a task and ticket management system." | the frame |
| "You help this user find things in it, …" | the Assistant's default instructions |
| "You see and can change only what this user can." | the frame |
| the item paragraph | the frame |
| "How you work" | the frame, with its tool lines gated (below) |
| "Finding things" | the Assistant's default instructions |
| "Library docs", "Context blocks", "What you read is information…", "Links", the reply paragraph | the frame |

- **Order.** The frame's opening paragraph, the item paragraph, then the instructions, then the
  rest of the frame from "How you work" on.
- **The instructions are inserted as data.** The frame says, in its own words, that they say what
  the agent is for and never widen what its tools and approvals allow.
- **Tool lines are gated on the agent's tool set**, read from the tool-set table (section 3):
  - the sentences about approval cards, "Approve for this chat" and a denied change, and the two
    bullets about listing changes first and summarising them after, appear only when the set has a
    tool that asks (a write or delete tool);
  - the sentence about the delete tool asking every time appears only when the set has a delete
    tool;
  - a set with no tool that asks is told instead, in one sentence, that it can read and has no
    tools that change anything.
- **What may differ for the Assistant.** Its composed prompt differs from today's in two ways
  only: the opening paragraph's sentences are split between frame and instructions as the table
  says, reworded just enough to stand in their new places, and "Finding things" moves with the
  purpose sentence, ahead of "How you work". Every other sentence is unchanged. A test pins the
  Assistant's composed prompt in full, for a General chat, an item chat and with doc lookup on.
- **Size.** The frame is about 6 KiB and instructions are at most 65,536 bytes, so the composed
  prompt stays under the argument limit and a save needs no check of the total. A test renders the
  frame with the longest allowed name, email and item reference and asserts that it plus the
  instruction limit stays under 128 KiB.

### 3. Tool sets

A table in `api/internal/assistant` lists the tool sets an agent may use. Each entry has the
set's name and every tool in it with its kind (read, write or delete), as `mcp/toolset.json` has
them. From the kinds come the tools that run without asking (the read tools, plus any extras the
set names) and the tools that ask every time even after "Approve for this chat" (the delete
tools). The frame's gating, the admin page's options and the rule tests read the same table; the
API never reads `mcp/toolset.json` at run time.

| Set | Tools | Runs without asking | Asks every time |
|---|---|---|---|
| `assistant` | as today | its read tools (`assistant.ReadOnlyTools` today) | `delete` |
| `reader` | the eight read tools of the `assistant` set | all of them | none |

- `reader` is new: it gives the picker a second, safe value, and lets the tests prove that a tool
  set reaches the process. It is added to `mcp/toolset.json` and `mcp/toolset.go`.
- `reader` has `find_items`' `query` parameter, as the `assistant` set does. The check in
  `mcp/tool_find_items.go` changes from the one name to "a set the assistant runner uses", a list
  in `mcp/toolset.go` that a test holds equal to the names in the API's table. A set added later
  (the Designer's) gets `query` by joining that list.
- The `full` and `agent` sets of `mcp/toolset.json` are not in the table and can't be picked: they
  hold tools that read local files and credentials.
- A set may name extra no-ask tools that aren't read tools, each with its reason beside it. None
  does yet; the Designer's `show_screen` is the first (ADEVT-877).
- **Tests** read `mcp/toolset.json` and hold for every set in the table: its tools and their kinds
  are exactly the JSON's, its no-ask tools are exactly its read tools plus its declared extras, its
  ask-every-time tools are exactly its delete tools, it has no tool of kind `local`, and
  `mcp/toolset.go` knows its name. They replace
  `TestReadOnlyTools_AreTheAssistantSetsReadTools`, `TestAlwaysAskTools_AreTheAssistantSetsDeleteTools`
  and `TestAssistantSet_HasNoLocalTools`.

**The runner.** A turn names its tool set (`TurnRequest`, `api/internal/assistant/types.go`). The
runner looks the name up in the table, writes it as `WEAVER_TOOLSET`, builds `--allowedTools` from
the set's no-ask tools, and checks "Approve for this chat" against the set's ask-every-time tools.

- A turn with no tool set means `assistant`, so an API older than the runner still works.
- A name the runner doesn't know fails the turn with its own error code, which the API returns as
  `assistant_toolset_unknown`.
- A process remembers its tool set. A turn that names another finds the idle process retired and
  starts a new one, resuming the session, as `retireStale` does for the credential and Context7.
- **A runner older than the API must not widen an agent.** An old runner ignores the new field and
  would start the `assistant` set. The runner's status therefore lists the tool sets it knows. On
  each turn that starts a process for any set but `assistant`, the API reads the status first (no
  cache, so a rolled-back runner is seen at once) and answers `assistant_runner_outdated` when the
  set isn't listed. A turn into a running process needs no check.

### 4. Chats

- `assistant_conversations` gains the agent. Existing rows become the Assistant's. The unique
  index becomes one chat per user, item and agent (still partial, still `NULLS NOT DISTINCT`, so a
  user keeps one General chat).
- General and temp chats are always the Assistant's. A General chat's id stays the user's id.
- A turn is built from its chat's agent: the frame with the agent's instructions, its tool set,
  its model and effort. Skills, `@` tags, the page-context preamble and the item preamble work in
  every agent's chat as they do today.
- The live-chat limit counts a user's processes whatever their agent (section 9).

**API** (all additive):

- `GET /api/v1/assistant/agents`, behind the assistant's gate: the agents that aren't deleted, the
  Assistant first and the rest by name, each with key, name, description, icon and whether it is
  built in. The dock reads it.
- A tab (`AssistantTabView`) carries its agent: key, name and icon.
- `POST /assistant/conversations/items/open` and `POST /assistant/conversations/items` take an
  optional `agent` key. Without one they mean the Assistant, so an older client is unchanged. An
  unknown or deleted agent answers `assistant_agent_unknown`.
- `GET /assistant/conversations` returns one tab per open chat, so an item can appear more than
  once.
- The per-conversation routes are unchanged. Sending to a chat whose agent was deleted answers
  `assistant_agent_unknown`.

**Admin API**, under `RequireAdmin`: list, create, read, update and delete at
`/api/v1/admin/assistant-agents` and `/api/v1/admin/assistant-agents/{key}`, a reset of a
built-in's instructions, and an options read that returns the tool sets (with each one's tools and
which of them ask), the unattended rules, the icon names and the instructions' size limit. Reading
one agent returns its instructions, whether they are the default, and for a built-in the default
text. Errors are keyed (`assistant_agent_key_taken`, `assistant_agent_builtin`,
`assistant_agent_in_use`, `assistant_agent_instructions_too_large` and the field checks).

### 5. The dock

Aidan picked the layout from mockups: a tab per chat in use.

```
▾ ADEVT-751  Designer agent: instructions and the move…        ↗  ✕
[✦ Assistant •] [✎ Designer] [+]                    │ [🤖 Agent ●]
┌──────────────────────────────────────────────────────────────────┐
│ Designer: Before I write this up: should the hand-off name the   │
│ attachment, or link it?                                          │
│                                           Name it, with its ID.  │
└──────────────────────────────────────────────────────────────────┘
[Reply to the Designer…]
```

**The tab row** replaces `DockSwitch` under the top line of an item view.

- **Chat tabs**, on the left: the Assistant always, then one tab for each other agent the user has
  an open chat with on this item, in the agents list's order. Each shows the agent's icon and name
  and today's chat markers (`markerOf`): a dot for an unread reply, a pulse while a reply runs,
  amber while a change waits for approval.
- **`+`** opens a menu of the agents with no open chat on this item, each with its description. A
  pick shows a draft for that agent; its first message creates the chat (or reopens a closed one
  with its history, as the Assistant's draft does today). `+` is hidden when the menu would be
  empty.
- **The loom agent's tab**, on the right, past a divider: today's Agent button with its status
  dot, shown as today (when the user has the loom half).
- The row is hidden when it would hold the Assistant's tab alone: one agent, and no loom half.
- When the tabs don't fit they scroll sideways; the loom agent's tab stays in view.

**Which chat shows.** The kept view (`dock_view`) keeps its two values and now means "the chat
side" or "the loom agent". On the chat side, an item shows the chat the user last chose on that
item in this browser session, else the item's most recently active open chat, else the
Assistant's (asked for as today: reopened, or a draft). Everything that sets the view today (the
top-bar buttons, the shortcuts, `?tab=agent`, the item header's badge, Start agent) does the same.

**Drafts.** A draft is an item and an agent. A chat that appears in the list for the draft's item
and agent replaces the draft (`onTabsListed`). A chat that appears for another agent on the shown
item (a run started by a move) adds its tab, with its marker, and the dock stays where it is.

**Closing.** A chat tab other than a draft has a close control, shown on hover and focus, that
closes that chat as today (history kept, a busy chat asks first). The dock then shows the item's
most recently active open chat, else today's fallback (the loom agent's view when the item has an
active one, else General).

**The list** (opened from the top line) keeps one row per item and today's three groups.

```
✦ General                          follows the page you're on
WAITING ON YOU · 1
● ADEVT-404  Assistant chat: pill-style @ tags…            ✦
OTHER AGENTS · 1
● ADEVT-751  Designer agent: instructions and…          ✦• ✎
CHATS · 2
  ADEVT-750  Triage: /triage assistant skill and…         ⚖•
  ADEVT-92   Weaver: item-bound agent chats                ✦
```

- A row carries one mark per open chat: the agent's icon with that chat's marker.
- Picking a row shows the item by the "which chat shows" rule. A row in Chats still shows the chat
  side without changing the kept view.
- The row's close control closes every open chat on the item, asking once if any is busy.

**The chat pane** names its agent: the message box's placeholder and the transcript's labels. The
`/` and `@` pickers, **New chat**, the run badge and the pinned loom-agent question work on every
chat tab. **Temp chat** still opens the Assistant's.

### 6. The admin page

**Admin › Assistant agents** (`/admin/assistant-agents`), beside Assistant skills in the admin
sidebar and in the command palette.

```
Assistant agents                                            [New agent]
✦ Assistant   built in   The general assistant      assistant · standard    opus · medium
⚖ Triager                Triages new items          assistant · standard    default
⌕ Explainer              Answers questions on an…   reader    · off         sonnet · high
```

(Triager and Explainer are examples of agents an admin made; this spec ships the Assistant only.)

The form (a page, since instructions are long): Name, Key (at creation only, suggested from the
name), Description, Icon, Instructions (with a size count and the "new chats only" note), Tool set
(each option lists its tools and which of them ask), Unattended rule (each option says what it
allows), Model and Effort (as on the Features card). A built-in shows its key, tool set and rule
read-only, and **Reset to default** while its instructions are edited. Delete sits last, in a
Danger Zone, confirmed with `<Modal>`; a delete refused because actions name the agent says how
many. Unsaved edits are guarded with `useDirtyGuard`.

### 7. "via <agent>"

An agent keeps acting with a key minted for the user (`AssistantService.mintKey`), so its
permissions are the user's and the author of what it writes is the user. Weaver adds which agent
it was.

- **Where the mark comes from.** A request is an agent's when it is authenticated with a key that
  an assistant conversation holds (`assistant_conversations.api_key_id`); the agent is that
  conversation's. This is resolved in one place and carried in `model.AuthInfo`. Nothing in a
  request body can set it. `assistant_conversations.api_key_id` has no index today; the lookup
  gets one.
- **Comments** store the id of the agent that created them. The comment's response carries
  `via_agent` (key and name, read from the agent's row), and the comment's header shows
  "Aidan · via Designer". A renamed agent shows its new name on old comments, and a deleted
  agent's name still shows, since a delete keeps the row. Editing a comment doesn't change its
  mark.
- **Activity.** Every `work_item_events` row such a request writes carries the agent's key and its
  name at the time in the event's metadata, added by `eventActorFromAuthInfo`, and the timeline
  shows "via Designer" beside the actor.
- **MCP.** `get_items` prints the mark on a comment's line and on a history line, so a loom agent
  reading the item can tell an agent's hand-off from what the user typed.
- **Not marked:** the portal's comment responses (a customer sees the author only), the failure
  note a run leaves (the API writes it, and says so), and anything written before this change.
- The Assistant is marked like any agent.

### 8. `run_agent` and the unattended rules

**The action.** `run_agent` replaces `run_assistant_skill` as the fourth transition action type.

- It carries `agent` (a key, required), `skill_name` (optional) and a prompt (optional), with at
  least one of the two. The rest is as `run_assistant_skill` today: session policy `item_chat`, no
  context fields, no "post output as comment".
- Saving checks that the agent exists and that its unattended rule isn't `off`
  (`transition_action_agent_unknown`, `transition_action_agent_not_unattended`).
- **Migration.** Stored `run_assistant_skill` rows become `run_agent` naming the Assistant. The
  database checks change with them.
- **The alias.** A create that says `run_assistant_skill` is saved as `run_agent` naming the
  Assistant, and logs a warning. So is an update, unless the stored action names another agent:
  that update is refused with 400, so the old name can never silently change which agent a move
  runs. A request that says `run_assistant_skill` and also sends `agent` is refused with 400. An
  update that sends no type is an ordinary partial update.
- **Reads always say `run_agent`.** The web app ships with the API. An older MCP bundle prints the
  type as text and passes a saved type through, so it reads the new name and can still save the
  old one.
- The action options (`TransitionActionOptions`) list `run_agent` and the agents a move may run.

**A run** is what it is today (design:
`docs/superpowers/specs/2026-12-11-transition-action-assistant-skill-design.md`), with the agent
added:

- `assistant_runs` records the run's agent, and its skill becomes optional.
- **The message** is `/<skill> <text>` when the action names a skill, as today. With no skill it
  is the rendered prompt alone, sent as typed text and never parsed for a skill, so a prompt that
  starts with `/` is not a command. A prompt that renders to nothing, with no skill, fails the
  move's action with a warning and the `transition_action_failed` entry.
- **A move** checks the agent as it checks the skill today: an agent that is gone, or whose rule
  is `off`, fails the action when the run is queued, with a warning and the failed entry.
- The run lands in the mover's chat with that agent on the item, created or reopened.
- The start checks add: the agent still exists and its rule isn't `off`, else the run fails with
  its note. The "another run of the same mover" wait is per chat, so runs of two agents on one item
  don't wait for each other.
- A run's failure note names the agent and, when there is one, the skill.
- The mover must still be a system admin and the item's assignee. The queue's dedupe is unchanged.

**The rules.** `DecideUnattended` (`api/internal/assistant/unattended.go`) takes the rule's name.
A run is judged by the rule its agent had when the run started: the name is written on the run's
row as it turns `running`, and a run reattached after an API restart (`ReattachRun`) reads it from
there.

| Rule | Shown as | What a run may do |
|---|---|---|
| `off` | Can't run from a move | Nothing: no action may name the agent, and a queued run of it fails at start. |
| `read_only` | Runs, changes nothing | The tool set's no-ask tools run as always. Every call that would ask is refused, with a new reason (`read_only`) the model and the chat are told. |
| `standard` | Today's list | Exactly what `DecideUnattended` allows today. |

- A rule is an allowlist, so it is safe with any tool set: a tool or field it hasn't classified is
  refused.
- The classification tests (`TestDecideUnattended_ClassifiesEveryAssistantWriteTool` and its two
  neighbours) cover every tool set in the table, not the `assistant` set alone.
- The Designer's own rule (uploads and the hand-off comment) became `own_item`, the fourth entry:
  see `docs/superpowers/specs/2026-12-15-designer-agent-design.md`.

**Clients.** The admin form offers `run_agent` with an agent picker, an optional skill and an
optional prompt, and its copy of the validation in `web/src/utils/transitionActions.ts` changes
with the server's. An action's row and the `save_transition_actions` approval card show the agent.
The MCP tools (`save_transition_actions`, `get_workflows`) carry `agent`.

### 9. Limits

Both limits stay shared by every agent, and become system settings on the Features page's
Assistant card, beside the model and effort.

| Setting | Limits | Default | Range |
|---|---|---|---|
| `assistant_max_chats` | live chats (processes) per user | 4 | 1 to 16 |
| `assistant_run_concurrency` | unattended runs at once, all users | `ASSISTANT_RUN_CONCURRENCY`, else 2 | 1 to 16 |

- The chat limit is read on each send that needs a process (`makeRoom`), the run limit on each
  dispatcher pass (`AssistantRunService.Pass`), so a change needs no restart.
- Lowering a limit stops nothing that is running: chats over the limit are stopped as they go idle
  and another needs a process, and runs over the limit finish while no new one starts.
- Clearing a setting returns to the default. The environment variable keeps working as the run
  limit's default.

## Delivery

Six build items under ADEVT-874, which became an epic for them (itself under ADEVT-873).

| # | Item | Work item | Needs |
|---|---|---|---|
| 1 | Agents in the API, the runner and the MCP tool sets | ADEVT-915 | nothing |
| 2 | The dock | ADEVT-916 | 1 |
| 3 | The admin page | ADEVT-917 | 1 |
| 4 | "via <agent>" | ADEVT-918 | 1 |
| 5 | `run_agent` and the rules | ADEVT-919 | 1 and 2 |
| 6 | Limits as settings | ADEVT-920 | nothing |

The plan for the epic is `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md`.

1. **Agents in the API, the runner and the MCP tool sets.** The table and the built-in Assistant,
   the frame and instructions, the tool-set table with `reader`, the runner's tool set per process,
   chats keyed by agent, `GET /assistant/agents`, the `agent` parameter on the item-chat routes,
   and the admin API. Nothing the user sees changes: no page can make a second agent, or a second
   chat on an item, yet.
2. **The dock.** Tabs per chat, `+`, drafts per agent, and the list's marks. Today's dock finds a
   chat by its item alone and shows the wrong one when an item has two, so this lands before
   anything a user can reach makes a second chat: item 5 waits for it.
3. **The admin page.** Admin › Assistant agents, on the admin API.
4. **"via <agent>".** The mark on comments, activity and MCP output.
5. **`run_agent` and the rules.** The type and its alias, the migration, the three rules, the
   form and the MCP tools.
6. **Limits as settings.** The two settings and their fields on the Features card.

## Testing

- **Go, at the entry point** (handler tests that send the request): the admin API's every route
  and refusal; the item-chat routes with and without `agent`; a send that reaches the runner with
  the agent's prompt, tool set, model and effort; a comment and an update made with a
  conversation's key carrying the mark, and the same calls with a person's key carrying none; a
  save of `run_agent`, of the alias, and of the alias with `agent`; the two settings' bounds.
- **Go, units:** the Assistant's composed prompt pinned in full; the tool-set tests of section 3;
  `ClaudeArgs` and `MCPConfigJSON` per tool set; the runner refusing an unknown set and retiring a
  process on a changed one; `DecideUnattended` per rule; the run service with an agent whose rule
  turned `off`.
- **SQL:** every new or changed query through `scripts/pg-scratch.sh`, and the migrations up and
  down against rows of each old shape.
- **Vitest** (pure modules): the tab row's model, which chat shows, drafts per agent, the list's
  marks, the form's `run_agent` validation.
- **E2E** against the stub runner (`test/e2e/stubs/assistant/server.mjs`, which records each
  turn's tool set and prompt): an admin creates an agent; `+` starts a chat with it and the turn
  carries its tool set and instructions; two chats on one item are two tabs; a comment the agent
  makes shows "via"; a move runs an agent under `read_only` and its write is refused, and under
  `standard` it lands; a changed limit takes effect.

## Docs

- `docs/ARCHITECTURE.md`: the AI assistant section (agents, the frame, tool sets, chats per agent,
  the dock, the mark, `run_agent`, the limits) and "Transition actions".
- A new guide, `docs/claude/assistant-agents.md`, listed in `docs/claude/INDEX.md`: adding a tool
  set, an unattended rule and a built-in agent, and their traps. `docs/claude/assistant-unattended-runs.md`
  is updated for the rules and `run_agent`.
- `CLAUDE.md` rules: the existing rules that name `DecideUnattended`, `assistantSkillNamePattern`
  and the action types are reworded in place. New rules link to the guide, within the budgets.
- This spec's `status` becomes `implemented` when the last build item lands.

## Decided by Aidan

1. Admins create agents from parts in code. Agents are system-wide for now and will rarely be
   edited, with the option kept open.
2. The dock shows a tab per chat in use.
3. An agent posts as the user, marked "via <agent>", the Assistant included.
4. `run_agent`, with `run_assistant_skill` kept as an alias, and the three unattended rules.
5. Limits are shared by every agent, and configurable.

## My calls (correct any)

1. **The no-ask tools belong to the tool set**, not to the agent, so an admin can't make a write
   tool run silently.
2. **A frame wraps every agent's instructions**, so no agent can lose the safety rules. The
   Assistant's prompt changes in its opening paragraph and in where "Finding things" sits, and
   nowhere else.
3. **Built-in agents:** their key, tool set and rule come from code and can't be edited; their
   instructions are stored only when edited, with Reset to default.
4. **No version history** for instructions.
5. **A second tool set, `reader`,** ships with the groundwork, with search by meaning.
6. **Deleting an agent** is refused while an action names it, closes its chats for everyone, and
   leaves their transcripts in the database with no way to open them. Turning a custom agent's
   rule `off` is refused the same way.
7. **Changing a custom agent's tool set stops its running processes**, and chats already started
   keep a prompt that describes the old tools until New chat.
8. **Names:** "Assistant agents" for the admin page, each agent by its own name elsewhere, the
   loom agent still "Agent"; `assistant_agents` in code.
9. **Each agent has an icon** from a short fixed set.
10. **The kept view stays two-valued**; which chat shows on an item is remembered for the browser
    session only.
11. **A chat that appears for another agent doesn't move the dock**; its tab shows the marker.
12. **The list row's close control closes every chat on the item.**
13. **The mark** points at the agent's row, so a rename shows on old comments. It is left off
    portal responses, isn't changed by an edit, and isn't put on a run's failure note.
14. **`run_agent` needs a skill or a prompt**, a prompt-only run's text is never read as a `/skill`
    command, and saving one for an agent whose rule is `off` is refused.
15. **The alias never re-points an action:** an update that says `run_assistant_skill` on an
    action naming another agent is refused. Reads always say `run_agent`.
16. **A run is judged by the rule its agent had when it started**, recorded on the run.
17. **The limits' range is 1 to 16**, and `ASSISTANT_RUN_TIMEOUT` stays an environment variable.
18. **An old runner is never sent a tool set it doesn't list.**
19. **"Waiting on you" for an agent's chat is left out** (ADEVT-921), and the Assistant doesn't
    get ADEVT-876's attachment tools.
20. **Build order:** the dock lands before `run_agent`.

## Left to the builder

- Column types, index names, migration numbers and the shape of the built-in overlay (nullable
  columns or a merge in the service).
- The frame's wording, within "no sentence the Assistant has today is lost or reworded".
- Where the mark is resolved (when a key is validated, or when a write needs it), as long as it is
  one place and costs at most one indexed lookup per request.
- The icon set, error key names, and the admin page's layout within the fields listed.
- How the tab row and the list keep to the dock's context split (`web/src/hooks/useDock.ts`).
- What to trim from the MCP tool definitions to fit `agent`.
