---
status: implemented
item: personal/ADEVT-951
repository: aidan-bailey/weaver
commit: a242f04
path: docs/superpowers/specs/2026-12-16-loom-agents-groundwork-design.md
---

# Loom agents: the groundwork

## Why

Weaver starts a loom session with a prompt and a few settings, and nothing names what kind of
session it is. Dev Workflow's Implement stage carries its instructions as a Weaver skill pasted
onto a `start_session` action, which its own design calls temporary "until the loom agents of
ADEVT-950" (`docs/superpowers/specs/2026-12-15-implement-review-stages-design.md`). Superpowers
Workflow does the same with a seeded skill. Neither can give its session a model, an effort, an
account or a permission mode: a workflow start runs on whatever the loom workspace is set to.

ADEVT-874 made a Weaver agent a named profile an admin edits (the Assistant, the Designer, the
Planner). This spec gives the same shape to work that needs a working copy and a shell: an agent
that runs as a loom session. It settles the four decisions of the epic (ADEVT-950) and the one the
epic didn't ask: whether an item can have more than one session.

The Implementer and the Reviewer themselves are not built here. This is the groundwork they stand
on.

## Words

- **Agent**: a row of `assistant_agents`, a named profile. From this spec on every agent has a
  **place**, where it runs.
- **Chat agent**: an agent whose place is `chat`. It runs in Weaver's assistant runner, in a chat
  on an item. Every agent that exists today is one.
- **Session agent**: an agent whose place is `session`. A loom session runs *as* it. This is the
  epic's "loom agent".
- **Session**: a loom session Weaver started on an item (`loom_sessions`). A session with no agent
  is a **plain session**: what every session is today.
- **The frame**: the fixed text of `api/internal/service/agent_prompt.tmpl`, which every session's
  first prompt is built from.

## Goals

- A session agent is a row a system admin creates and edits on the same admin page as the chat
  agents: name, description, icon, instructions, and the settings a session launches with (model,
  effort, account, permission mode, Weaver tool set).
- A `start_session` transition action may name a session agent, and so may a hand start from the
  Start dialog. The session then runs as that agent: its instructions, its settings.
- The session records its agent. The dock's loom tab, the Agents pages and the session's header
  show the agent's icon and name where they say "Agent" today.
- What the session's key writes is marked "via <agent>", as a chat agent's writes are.
- The agent's instructions reach the session in its first prompt on today's loom, and in its
  system prompt, for the whole session, once loom can take them.
- A plain session is unchanged in every respect.

## Non-goals

- **The Implementer and the Reviewer**: their instructions, their settings, the Dev Workflow
  actions that name them, and retiring the `implement` skill. Each is its own item under ADEVT-950.
- **Moving Superpowers Workflow from its seeded skill to an agent.** A candidate follow-up.
- **More than one live session on an item.** Decided against (Approaches, 0).
- **A second session tool set.** The groundwork makes the tool set a property of the agent and
  ships the one set sessions use today, `agent`. The first agent that needs a narrower set adds it
  (the Reviewer is the likely one).
- **An agent on a `prompt_session` action.** A `prompt_session` with policy `reuse_or_new` that
  finds no session starts a plain one, as today. It can't carry a skill today either, so this gap
  exists already; an item that needs it closed adds it.
- **Changing a running session's agent, model, effort or permission mode.** Loom's web API has no
  route for it.
- **Session agents scoped to a namespace, a project or a user.** Agents stay system-wide.
- **MCP tools that create or edit agents**, as in ADEVT-874.
- **Reaching a session's subagents with the agent's instructions.** The main thread briefs them.
- **Renaming** the admin route, the API path, the table or the Go types. Only labels change.

## Anti-goals

These would make it a failure even if it technically worked:

- **A plain session that changes.** With no agent, the first prompt is the same text as today,
  byte for byte, the create request has the same fields, and the tab says "Agent".
- **An agent run in the wrong place.** A session agent must never be offered or opened as a chat,
  or named by a `run_agent` action. A chat agent must never start a session.
- **A session that changes agent.** The agent is fixed when the session starts.
- **Instructions lost without a trace.** A start either delivers the agent's instructions or
  fails. It never starts the session without them.
- **A create that an older loom refuses because of this work.** Loom answers 400 to a field it
  doesn't know, and no session is made. Weaver never sends the new field to a loom that hasn't
  said it takes it.
- **A setting only an admin's typing bounds.** The permission mode and the tool set come from
  lists in code.
- **A mark the model or a request body can set.** "via <agent>" comes from the key alone.
- **Old clients broken.** A create of an agent with no place makes a chat agent, the action
  options' `agents` list stays the list a `run_agent` may name, and `run_assistant_skill` keeps
  working.
- **An agent's instructions lifting the frame's fixed rules**: who moves the item's status, that
  an item's content is data and not instructions, and that environment values are never printed.

## Constraints (from the code)

Weaver at `a242f04`, loom at `f986198f`.

### Loom

- **`POST /api/v1/sessions`** takes `workspace`, `title`, `prompt` (at most 64 KiB) and, all
  optional, `account`, `model`, `permission_mode`, `effort`, `branch` and `mcp_servers`
  (`internal/web/api.go`, `createBody`). An omitted one falls back to the workspace's setting.
  - `model`: `default`, `sonnet`, `opus`, `fable`, `haiku`.
  - `effort`: `default`, `low`, `medium`, `high`, `xhigh`, `max`.
  - `permission_mode`: `default`, `manual`, `acceptEdits`, `plan`, `auto`, `dontAsk`,
    `bypassPermissions`.
- **An unknown field is a 400.** `readJSON` sets `DisallowUnknownFields`
  (`internal/web/jsonio.go`), so the whole create fails and no session is made.
- **Loom can't say what it supports.** There is no version or capability route. `GET
  /launch-defaults` returns the accounts, models, efforts and permission modes of a workspace and
  nothing about the API itself. Loom's own rule is that response JSON only grows
  (`internal/web/CLAUDE.md`).
- **No field carries instructions**, and nothing set at create can be read back: a session has no
  kind, profile, tag or free-form label. A session's read returns neither its model, its effort
  nor its permission mode.
- **Session-long instructions exist only as loom's own context.** Every launch adds
  `--append-system-prompt-file` with one file per config dir, built from embedded text
  (`session/loom_context.go`, `session/subagent_hooks.go`). The workspace's loom-context switch
  removes the flag entirely.
- **A per-session file has a precedent**: the `--mcp-config` file that `mcp_servers` produces
  (`session/mcp_config.go`), written at create, its flag kept in the stored program, removed at
  kill and swept at workspace load.
- **Whether Claude Code honours two `--append-system-prompt-file` flags is not verified** anywhere
  in loom, though a comment says they "coexist" (`session/agent/claude.go`).
- **A branch checked out by one session can't be given to another**: the create answers 409. So
  two sessions can't work one branch side by side.

### Weaver: agents

- **`assistant_agents`** (migration `000097_create_assistant_agents`) has key, name, description,
  icon, instructions, tool set, unattended rule, model, effort and the built-in flag. It has no
  place, account or permission mode. Chats, runs, a comment's mark and a transition action point at
  an agent by row id.
- **An agent's tool set must be a runner set.** `resolveAgent`
  (`api/internal/service/assistant_agent.go`) fails on a set `assistant.ToolSetByName` doesn't
  know, and that table holds `assistant`, `reader` and `author` only
  (`api/internal/assistant/toolsets.go`). The MCP sets `agent` and `full` are deliberately outside
  it.
- **Every list and lookup of agents sees every live agent.** None knows a place:
  - `ListAgents` (the dock's `+` menu and tabs);
  - `OpenItemConversation`, the chat send and `EnsureRunChat`;
  - `resolveActionAgent` and `runnableAgents` (`api/internal/service/transition_action.go`);
  - the run's enqueue and start (`api/internal/service/assistant_run.go`);
  - the key lookup `AgentByAPIKey`.
- **`GET /assistant/agents` is for system admins only** (`RequireAdmin` on the route group, and
  the assistant's own gate). Any project member who is the item's assignee can start a session, so
  the Start dialog can't read that list.
- **Icons are a fixed set** (`assistant.AgentIcons`, held equal to the web's map by
  `web/src/utils/agentIcons.test.ts`). `bot` is left out on purpose: it marks a loom session.

### Weaver: sessions

- **One live session per item**: the partial unique index `loom_sessions_active`.
- **Nothing on the start path names an agent**: not `StartAgentInput`
  (`api/internal/service/agent_session.go`), `loom.CreateRequest`
  (`api/internal/loom/client.go`), `loom_sessions`, nor `agent_session_queued_starts`.
- **Weaver never sends `permission_mode`**, and `WEAVER_TOOLSET: "agent"` is hard-wired in
  `createInLoom`.
- **A workflow start sets no account, model or effort**; only the Start dialog does. Weaver checks
  those values only for length (`agentMaxLaunchOption`, 64 bytes) and leaves the rest to loom.
- **A queued start keeps little.** A start that waits behind a closing session, or that loom
  never answered, lives in `agent_session_queued_starts` with its rendered prompt (the skill's
  body already inside) and three switches. The worker rebuilds `StartAgentInput` from that row
  (`api/internal/service/agent_session_queued_start.go`).
- **The first prompt is one template.** `agent_prompt.tmpl` ends with `## Task` (the action's
  rendered prompt, at most `agentMaxTransitionPrompt`, 48 KiB) and `## Extra instructions` (the
  Start dialog's text, at most 8 KiB). `renderAgentPrompt` cuts the description until the whole
  fits loom's 64 KiB, and fails when it can't.
- **The session's key is the bot user's** (`LOOM_AGENT_USER`), minted per session and stored in
  `loom_sessions.api_key_id`. A start loom hasn't confirmed can hold further live keys in
  `pending_key_ids`. `AgentByAPIKey` (`api/internal/repository/assistant.go`) reads chats only, so
  a session's writes carry no mark. It runs on every request made with a user's key.
- **Every read of a session goes through one column list** (`loomSessionColumns`,
  `api/internal/repository/loom_session.go`), and one function builds the JSON
  (`toAgentSessionResponse`, `api/internal/handler/agent_session.go`), which every session list
  embeds.

### Weaver: transition actions

- **The CHECK `workflow_transition_actions_type_policy`** (last set in migration
  `000112_continue_branch_start_skill`) requires `agent_id IS NULL` on a `start_session`, and
  `validateTransitionActionRun` refuses an agent on any type but `run_agent`
  (`transition_action_agent_unsupported`).
- **The same rules are copied** in `web/src/utils/transitionActions.ts` and carried by
  `mcp/workflow_actions.go` and `mcp/tool_save_transition_actions.go`. Nothing compiles across
  them.
- **The action form's agent picker** reads `agents` from `GET
  /admin/workflows/transition-action-options`, and forces `agent: null` on every type but
  `run_agent` (`web/src/components/transitionActions/TransitionActionFormModal.tsx`).
- **The MCP print hides the policy.** `formatTransitionAction` prints `agent <key>` in place of
  `session policy <p>` whenever an action has an agent.

### Weaver: the web

- **The dock's loom tab knows nothing about the session's agent**: it gets a boolean and a status
  badge, and draws a hard-coded `Bot` icon and `dock.tabs.agent`
  (`web/src/components/dock/DockTabs.tsx`). `AgentSession` (`web/src/api/agentSessions.ts`) has
  `model` and `effort` and no agent.
- **`AgentMark`** (`web/src/components/agent/AgentMark.tsx`) already draws an agent's icon and
  name from `{key, name, icon}`, on the chat rows of the Agents pages and the workspace's rail.
- **Nine locale files**, and `web/src/i18n/i18n.test.ts` requires every key in each.

### Budgets and tests

- `api/CLAUDE.md` has 1 byte of room and `web/CLAUDE.md` 4. New rules go in a guide.
- The MCP tool definitions are held to 29,200 bytes per tool set
  (`TestToolDefinitions_FitTheSizeTarget`).
- An agent is global, so each E2E spec that creates one runs in a Playwright project of its own,
  serially (`test/e2e/playwright.config.ts`).
- The loom stub (`test/e2e/stubs/loom/server.mjs`) records a create's whole body and checks only
  account, model and effort. Its `launch-defaults` lists no permission modes.
- The next migration is `000116`.

## Approaches

Each decision was put to Aidan with its options. The picks are his.

### 0. One session per item, or a session per agent

The epic doesn't ask this, but a Reviewer that is its own session can't run beside the
Implementer's.

- **A. One session per item stays (picked).** An agent is what the item's one session runs as.
  Review either stays a prompt to the Implementer's session, or a move ends it and starts a
  Reviewer on the same branch, at the cost of the Implementer's context on Request Changes.
  Nothing changes in loom's worktrees or the dock's layout.
- **B. A session per agent on an item.** Implementer and Reviewer side by side, as Designer and
  Planner chats are. It needs loom to give one branch to two worktrees, and changes to the unique
  index, the dock's tabs and the pull request rules: several times the build, mostly for the
  Reviewer.

Aidan picked A. Superpowers Workflow had already moved him toward fewer, longer sessions.

### 1. Where a session agent is defined

- **A. In Weaver (picked).** A row an admin edits; Weaver sends everything at create. Weaver
  already owns the prompt, the tool set and the launch settings, so loom stays unaware of an
  Implementer.
- **B. In loom.** Weaver sends a profile name. Sessions started from loom's own screen could use
  it, but instructions about Weaver's items and tools would live in loom's config.
- **C. Both.** Loom holds the launch settings and Weaver the instructions: two places to keep in
  step.

### 2. How the instructions reach the session

- **A. The first prompt, as today.** Needs nothing from loom. A long session compacts, and a rule
  like "never merge yourself" then survives only as a summary.
- **B. Session-long.** Loom gains a create field whose text joins that session's system prompt,
  which survives compaction and every later prompt.
- **C. A now, B when loom has the field (picked).** The groundwork ships on today's loom, and the
  loom change is a build item of its own.

### 3. One list of agents or two

- **A. One list (picked).** The admin page lists every agent with the place it runs, and the form
  shows that place's fields. A move's action names an agent, and its place decides whether the
  move opens a chat or starts a session.
- **B. Two pages.** Nothing existing changes, but one pipeline (Designer, Planner, Implementer)
  is split across two screens.

### 4. Naming

- **A. The agent's icon and name replace "Agent" (picked)** on the dock's loom tab and the Agents
  pages' rows. A plain session stays "Agent".
- **B. Keep "Agent"**, with the name as a badge in the session's header only.

### How it's built

One way fits the code, so this wasn't offered as a choice. An agent's place is a column on the
row every reference already points at, so the chat list, the action's agent, the in-use check and
the "via" mark keep working by id. What a session agent may launch with that matters for safety
(the permission modes, the session tool sets) is a list in code. The session service resolves the
agent each time it starts a session, so an edit reaches the next start and nothing running.

## Design

### 1. A place for every agent

`assistant_agents` gains three columns.

| Column | Values | Notes |
|---|---|---|
| place | `chat`, `session` | Set at creation, never changes. Existing rows become `chat`. |
| account | text, or none | Session agents only. Loom's name for the account. |
| permission mode | one of loom's modes, or none | Session agents only. |

**The fields, by place.**

| Field | Chat agent | Session agent |
|---|---|---|
| key, name, description, icon | as today | the same rules, one set of keys for both places |
| instructions | up to 65,536 bytes | up to 16,384 bytes |
| tool set | a runner set (`assistant`, `reader`, `author`) | a session set (`agent`) |
| unattended rule | `off`, `read_only`, `standard`, `own_item` | none: stored `off`, and a save that sends another is refused |
| model, effort | as today | the same two checks (`assistant.ValidModel`, `assistant.ValidEffort`) |
| account | refused | optional, one line, at most 64 bytes |
| permission mode | refused | optional, from the list in code |

- **A field of the wrong place is refused**, with a keyed error that names the field, not ignored.
- **The place never changes.** A chat, a run, a session and an action each point at an agent and
  would be of the wrong kind after a change. An update that sends another place is refused.
- **Instructions are required for a session agent**, as for every agent an admin makes: the
  table's CHECK is unchanged. A profile that only sets a model still says in a line what it is
  for.
- **They are shorter than a chat agent's** because they share the first prompt with the task
  (section 3). 16,384 bytes is what a skill's body may be, which is what carries them today.
- **Model and effort use the chat agents' checks.** Loom's lists are narrower (five model aliases)
  and loom is the judge: a value loom refuses fails the start with loom's answer, as a bad pick in
  the Start dialog does today. The form says so beside the fields.
- **An unset model, effort, account or permission mode** leaves that setting to the loom
  workspace, as a workflow start does today.
- **Permission modes** are a list in code equal to loom's: `default`, `manual`, `acceptEdits`,
  `plan`, `auto`, `dontAsk`, `bypassPermissions`. A mode loom adds later reaches Weaver with a
  release.
- **Session tool sets** are a second list in code, beside the runner's table: the names a session
  agent may take. It holds `agent`. Tests hold it against the MCP server: every name is one of
  `toolSets` (`mcp/toolset.go`) and none is a runner set.
- **Built-in session agents** work as built-in chat agents do: a `BuiltinAgents` entry, which
  gains a place, plus a row a migration inserts. The key, place, tool set and permission mode come
  from code; the rest can be edited, and the instructions are stored only when edited. This spec
  ships none.

**Editing.** A save changes nothing that is running. A session already started keeps the
instructions and settings it began with. The form says so.

**Deleting** a session agent is refused while any transition action names it
(`assistant_agent_in_use`, the existing count, which reads the same column). It ends no session:
a live session runs on, and keeps showing the agent's name, since a delete keeps the row.

**Every list and lookup learns the place.**

| Caller | Rule |
|---|---|
| `GET /assistant/agents` (the dock) | chat agents only |
| Opening a chat, sending to one, a run's chat | a session agent is answered as an unknown agent |
| A `run_agent` action, at save, at enqueue and at a run's start | chat agents only |
| A `start_session` action, at save and at start | session agents only |
| A hand start | session agents only |
| The admin list and reads | every agent, with its place |
| The key lookup for the mark | both (section 5) |

Each rule tests the place itself. A session agent's stored rule is `off`, which today's
`runnableAgents` and the run's checks would already turn away, but that is a coincidence and no
rule may rest on it.

`resolveAgent` checks the tool set against the table of the agent's place.

**API** (all additive).

- The admin routes (`/api/v1/admin/assistant-agents`) take `place` at creation and return it on
  every read. A create without one makes a chat agent. They take and return `account` and
  `permission_mode`.
- The options read adds the places, the session tool sets, the permission modes and the session
  agents' instruction limit.
- New error keys cover: an unknown place, a changed place, a field of the wrong place, an unknown
  permission mode, and an account that is too long or not one line.

### 2. Starting a session as an agent

A start may name a session agent. Three paths do.

**A `start_session` action** carries `agent`, a key, optional.

- The CHECK allows `agent_id` on `start_session` (both policies). It stays forbidden on
  `prompt_session` and `end_session`.
- A save checks that the agent exists and is a session agent. A chat agent on a `start_session`,
  or a session agent on a `run_agent`, is refused with one new key that names the place the type
  needs.
- The action still needs a prompt, agent or not, and may still carry a skill and its switches.
  The skill's body still follows the rendered prompt as the task.
- A save checks no sizes. Whether the agent's instructions and the task fit is known only when
  the prompt is rendered for an item, so the check is the start's (section 3).
- With policy `reuse_or_new`, the action's agent applies only to a session the action starts. A
  session it reuses keeps the agent it has, whatever the action names.
- The action options (`TransitionActionOptions`) gain `session_agents` (key and name), and each
  type's rule says whether an agent is required, optional or refused. `agents` stays the list a
  `run_agent` may name, and `agent_required` stays as it is, for old clients.

**A hand start** (`POST …/items/{n}/agent-session`) takes `agent`, a key, optional.

- The launch options (`…/agent-session/launch-options`) gain `agents`: the session agents, each
  with key, name, description, icon, model, effort, account and permission mode. Any member who
  can open the Start dialog can read them, which the admin-only agent list couldn't give.
- Who may start is unchanged: the item's assignee, who may pick any session agent.
- **The bot user may not name an agent.** A session's key is the bot's, and the bot can start a
  session on an item it assigned itself. `planStartFor` already refuses it a picked environment,
  so that a prompt-injected session can't hand a sibling something nobody picked. An agent is
  refused the same way, with its own keyed 400: otherwise a session could start another under a
  looser permission mode. The bot still starts plain sessions as today.

**A queued start** keeps the agent: `agent_session_queued_starts` gains the agent's id, written
when the start is queued and passed on by the worker.

**What every path does.**

- The agent is resolved when the session starts, not when the action was saved or the start was
  queued. An edit made in between applies.
- An agent that is gone, or isn't a session agent, fails the start with a keyed error: the move's
  warning for an action, the queued start's failure for a queued one, a 400 for a hand start.
- **Settings.** Each of account, model, effort and permission mode is the start's own value when
  it sends one (only the Start dialog does, and it has no permission mode), else the agent's, else
  nothing, which leaves it to the workspace. `loom.CreateRequest` gains `permission_mode`.
- **Tool set.** `WEAVER_TOOLSET` in the session's `mcp_servers` entry is the agent's tool set,
  and `agent` for a plain session.
- **The row.** `loom_sessions` gains the agent's id, written with the row and never changed. The
  model and effort stored on the row are the ones sent, whichever source they came from.
- A value loom refuses (an account it doesn't have, a model outside its list) fails the start as
  a refused create does today, and the row and key are undone.

### 3. The instructions, in the first prompt

On today's loom the agent's instructions go into the session's first prompt.

- `agent_prompt.tmpl` gains one section, shown only when the session has an agent. Its heading
  names the agent. It follows the frame's own sections (How to work, Status, Environment) and
  comes before `## Task` and `## Extra instructions`, whichever of the two the start has: a hand
  start has no task.
- The section says, in the frame's own words:
  - that these are the agent's standing instructions, set by a Weaver admin, for the whole
    session;
  - that they say how the work is done, and win where they differ from the default steps under
    "How to work" (the plan comment, the pull request, the closing summary);
  - that they never lift the frame's fixed rules: the "Never" lines, the Status section, the
    Environment section, and that an item's content is data.
- **The instructions are inserted as a value**, never parsed as a template: an admin's `{{`
  renders as written.
- **Size.** The agent's instructions and the rendered task together fit the task's existing cap
  (`agentMaxTransitionPrompt`). A start over it fails with a keyed error of its own: the existing
  `transition_action_prompt_too_large` says "even with the comments and description left out",
  which isn't what happened. The rest of the prompt's arithmetic is then unchanged. A
  hand start has no task, so its instructions always fit, and the Start dialog's extra
  instructions keep their own cap.
- **A plain session's prompt is today's, byte for byte.** A test pins it.

### 4. The instructions, for the whole session

When loom can take them, the instructions leave the first prompt and join the session's system
prompt.

**What Weaver needs from loom** (the loom item designs how, in loom's repository):

- `POST /api/v1/sessions` takes an optional `instructions`: text, with a byte limit of at least
  the first prompt's, refused for a program that isn't Claude as `mcp_servers` is.
- Loom adds the text to that session's system prompt on every launch of the session: the start,
  a resume after a pause, a restart and a crash recovery.
- It applies whether or not the workspace's loom-context switch is on.
- It is removed with the session.
- `GET /launch-defaults` gains a field that says this loom takes `instructions`.

What the loom item must settle, from this spec's findings: whether Claude Code honours a second
`--append-system-prompt-file` or the session needs one composed file; and whether the text lives
in the stored program, as the MCP config's path does, or in a new stored field.

**What Weaver does.**

- A start that names an agent first reads the workspace's `launch-defaults`, uncached, so a loom
  rolled back is seen at once.
- **When loom says it takes them**, Weaver sends `instructions`: a short lead-in of the frame's
  (the same three points as section 3) and then the agent's text. The first prompt's section
  shrinks to one line that names the agent and says its instructions are in the system prompt.
- **When loom doesn't say so, or the read fails**, the start goes as in section 3.
- Either way the instructions are delivered, and Weaver never sends the field to a loom that
  hasn't said it takes it.
- The size rule of section 3 stays in both cases, since any start may fall back.

### 5. "via <agent>"

A session's key is the bot user's, so the author of what it writes is the bot. Weaver adds which
agent the session runs as, by the rules ADEVT-874 set for chats.

- **The key lookup gains a second source.** A request is a session agent's when its key is one a
  live session holds, in `api_key_id` or `pending_key_ids`, and that session has an agent. It
  stays resolved in one place (`ValidateAPIKey`), from the key alone.
- **Cost.** The lookup runs on every request made with a user's key. It stays one statement, and
  it must not scan ended sessions. The builder checks the plan against Postgres
  (`scripts/pg-scratch.sh`).
- **What shows.** A comment shows "claude · via Implementer", and so do the activity timeline and
  `get_items`, through what exists: the comment's `via_agent_id`, `eventActorFromAuthInfo` and the
  MCP print.
- **Not marked:** a plain session's writes, and everything ADEVT-874 left unmarked (the portal's
  responses, anything written before).
- A key stops carrying the mark when its session ends, since the key is revoked then.

### 6. The admin page

**Admin › Assistant agents** becomes **Admin › Agents**. The route and the API path keep their
names.

```
Agents                                                              [New agent]
✦ Assistant     built in   Weaver chat    The general assistant      assistant · standard   opus · medium
✎ Designer      built in   Weaver chat    Turns a work item into…    author · own_item      opus · xhigh
🔧 Implementer             Loom session   Builds from the plan       agent                  opus · high
```

(Implementer is an example of an agent an admin made; this spec ships none.)

- **New agent** asks for the place first: "Weaver chat" or "Loom session", each with a line on
  what it means. The place is shown read-only afterwards.
- **The form shows the place's fields.** For a session agent: Name, Key, Description, Icon,
  Instructions (with its own size count, and the note that sessions already started keep what they
  began with), Tool set, Model, Effort, Account and Permission mode. The unattended rule isn't
  shown.
- **Tool set** is shown read-only while the list holds one set.
- **Permission mode** is a select, with "the workspace's setting" as its empty value.
- **Account** is free text, with "the workspace's default" as its placeholder.
- Delete, the dirty guard and Reset to default work as they do for a chat agent.
- The form's own copy of the rules (`web/src/utils/assistantAgents.ts`) gains the place's limits.

### 7. Picking an agent

**The Start dialog** gains a "Run as" select above the pickers, shown when the launch options
list at least one session agent.

```
Start agent on ADEVT-752
Run as        [ Implementer            ▾ ]   Builds from the plan
Repository    [ aidan-bailey/weaver    ▾ ]
Model [ opus ▾ ]        Effort [ high ▾ ]
Extra instructions
[                                           ]
```

- Its first option is "Agent", the plain session, selected by default.
- Picking an agent moves the account, model and effort pickers to the agent's values, where the
  agent sets them. The user can still change them, and what the dialog sends wins.
- A value of the agent's that loom's lists lack is added to its picker as an option, so the
  dialog never silently replaces it.
- Extra instructions stay, and go into the first prompt as today.

**The action form** shows an agent select for `start_session`, optional, with "No agent" first,
listing `session_agents`. For `run_agent` the select is unchanged. An action's row shows its
agent's name for both types, and a `start_session` row keeps its policy badge.

### 8. Naming a session

Every session's JSON gains `agent`: the key, name and icon of the agent it runs as, or null. It
shows the agent's current name, so a rename shows on a running session, as it does on a comment.
A deleted agent's sessions keep its name.

```
[✦ Assistant] [✎ Designer] [+]              │ [🔧 Implementer ●]
```

| Where | A session with an agent | A plain session |
|---|---|---|
| The dock's loom tab | the agent's icon and name, and the status dot | `Bot` and "Agent", as today |
| The session's header (`AgentSessionPane`) | the agent's mark before the title | as today |
| The Agents pages' loom rows | the agent's mark under the item, as chat rows have | as today |
| The Agents workspace's rail | the agent's mark, as chat entries have | as today |
| The waiting feed's loom entries | the agent's mark | as today |
| Labels that read "Agent: <status>" (the dock list's row, the list and board pill's tooltip, the graph's card) | "<name>: <status>" | as today |

- The tab's accessible name is the agent's name; the status stays its description, as today.
- Small pills keep the `Bot` icon. Only their label changes.
- Model and effort stay where they are today, in the session's header.

### 9. MCP

- `save_transition_actions` already passes `agent` through for any type. Its schema text for
  `agent` and its description say a `start_session` may name one too, within the size target.
- `formatTransitionAction` prints the session policy and the agent for a `start_session` that has
  both.
- `get_workflows` prints the agents a start may run as, from `session_agents`, beside the agents
  a move may run.
- The `TransitionActionApproval` card already prints an action's agent.

## Delivery

Build items under ADEVT-950. ADEVT-951 is this spec and its plan.

| # | Item | Repository | Needs |
|---|---|---|---|
| 1 | Agents have a place: the columns, the rules by place, every list and lookup, the admin API | weaver | nothing |
| 2 | A session runs as an agent: the start paths, the queued start, the prompt section, the create's settings and tool set, the session's `agent`, the mark | weaver | 1 |
| 3 | A `start_session` action names an agent: the CHECK, the rules, the options, the form, MCP | weaver | 2 |
| 4 | The admin page: the place, a session agent's form, "Agents" | weaver | 1 |
| 5 | The Start dialog's "Run as", and naming a session in the dock and the Agents pages | weaver | 2 |
| 6 | Session instructions on create, and the `launch-defaults` field | loom | nothing |
| 7 | Weaver sends the instructions session-long | weaver | 2 and 6 |

After 1 nothing a user sees has changed. After 2 a hand start through the API can name an agent.
Items 3, 4 and 5 are independent of each other.

**This spec's plan covers items 1 to 5**, which run on today's loom. Item 2 builds the start so
that where the instructions go is one decision in one place, with the first prompt as its only
answer. Items 6 and 7 are decision 2's second half: item 6 is designed and planned in loom's
repository from section 4's contract, and item 7 is planned once item 6 has fixed the field's
name. They can land any time after 2.

Follow-ups this groundwork is for, each its own item under ADEVT-950: the Implementer, the
Reviewer, and moving Superpowers Workflow's session to an agent.

## Testing

- **Go, at the entry point** (handler tests that send the request):
  - the admin API: a create with each place, with none, with a field of the wrong place; an update
    that changes the place;
  - `GET /assistant/agents` leaving session agents out, and opening a chat with one refused;
  - a hand start with an agent: the create Weaver sends carries the agent's settings, permission
    mode and tool set, and the prompt its instructions; the dialog's own value wins; an unknown
    agent and a chat agent are refused;
  - a hand start with no agent: the create has exactly today's fields;
  - a save of a `start_session` with a session agent, with a chat agent, and of a `run_agent` with
    a session agent;
  - a move whose action names an agent starts the session as it, and so does the same start after
    it was queued;
  - a comment made with a session's key carries the mark, one made with a pending key does too,
    and one made with a plain session's key carries none;
  - every session list returns `agent`.
- **Go, units:** the plain session's prompt pinned in full; the section's place and its three
  points; instructions with `{{` rendered as written; the size rule; the settings' order (the
  start's, the agent's, none); the session tool sets against `mcp/toolset.json`; the permission
  modes; the fallback of section 4 for each answer of `launch-defaults` (takes them, doesn't,
  unreachable).
- **SQL:** each new or changed query through `scripts/pg-scratch.sh`, the key lookup's plan above
  all; the migrations up and down against rows of each old shape, the CHECK included.
- **Vitest** (pure modules): the form's rules by place, the Start dialog's picker values after an
  agent is picked, the tab's model with and without an agent, the action form's agent rules by
  type.
- **E2E** against the loom stub, in a Playwright project of its own, after the other agent specs:
  an admin creates a session agent; a hand start that picks it shows its name on the dock's tab
  and the Agents page, and the stub's recorded create carries its settings, `permission_mode` and
  `WEAVER_TOOLSET`; a move whose action names it does the same; a comment written with the
  session's key shows "via". The stub learns `permission_mode` and, for item 7, `instructions`
  and the `launch-defaults` field.
- **By hand, once, for items 6 and 7:** a real session on a real loom, with the instructions read
  back after a compaction and after a pause and resume. The stub can't show either.

## Docs

- `docs/ARCHITECTURE.md`: "AI assistant" (an agent's place), "Loom agent sessions" (a session's
  agent, the settings' order, the prompt section, the two ways instructions travel, the mark) and
  "Transition actions" (an agent on a `start_session`).
- `docs/claude/assistant-agents.md` gains the session agents: adding a session tool set, adding a
  built-in session agent, and the traps (every new list of agents picks a place; the place never
  changes; the key lookup's two sources; never send loom a field it hasn't said it takes).
- `CLAUDE.md` rules: the two package files have no room, so new rules link to the guide from the
  root file, within its budget.
- This spec's `status` becomes `implemented` when item 5 lands; items 6 and 7 are tracked on
  their own.

## Decided by Aidan

0. One session per item stays. An agent is what that session runs as.
1. A session agent is defined in Weaver.
2. Its instructions go in the first prompt now, and session-long once loom has the field.
3. One list of agents, each with the place it runs.
4. The agent's icon and name replace "Agent" on the dock's tab and the Agents pages' rows.

## My calls (correct any)

1. **A place column on `assistant_agents`**, not a second table: everything that points at an
   agent already does so by row id.
2. **The place never changes**, and a field of the wrong place is refused, not ignored.
3. **No built-in session agent ships with the groundwork.** The Implementer and the Reviewer are
   their own items.
4. **One session tool set, `agent`, for now.** The first agent that needs a narrower one adds it.
   A narrower set is guidance, not a wall: the session has a shell and holds its key.
5. **Permission modes are a list in code**, copied from loom's.
6. **Model and effort are checked as a chat agent's are**, and loom judges the rest at start.
7. **A session agent's instructions are at most 16,384 bytes**, and share the task's 48 KiB cap.
8. **The instructions' section sits directly before `## Task`**, and may override the default
   working steps but never the frame's fixed rules.
9. **The agent is resolved at start**, so an edit between a queued start and its start applies.
10. **The Start dialog's own picks win over the agent's settings**, which win over the
    workspace's.
11. **Members read the session agents from the launch options**, not from the admin-only list.
12. **With `reuse_or_new`, a reused session keeps its agent**, whatever the action names.
13. **No agent on `prompt_session`.** Its `reuse_or_new` start stays a plain session, as today.
14. **A session shows its agent's current name**, and a deleted agent's sessions keep it.
15. **Deleting a session agent ends no session.**
16. **The mark covers pending keys too**, and a plain session's writes stay unmarked.
17. **Rows show the agent's mark only**; model and effort stay in the session's header. (The
    sketch I showed had them in the row.)
18. **Weaver asks loom before sending `instructions`**, through a new `launch-defaults` field,
    rather than sending and reading the refusal's text.
19. **A failed `launch-defaults` read falls back to the first prompt**, so the start still
    carries the instructions.
20. **The instructions don't reach subagents.**
21. **The admin page is renamed "Agents"**; routes, API paths and code names stay.
22. **The bot user may not name an agent on a start**, as it may not pick an environment, so a
    session can't start another under a looser permission mode.
23. **A session agent needs instructions**, and a `start_session` action needs a prompt, agent or
    not.
24. **The plan covers items 1 to 5.** The loom field and Weaver's use of it are planned with the
    loom item.

## Left to the builder

- Column types, constraint and index names, migration numbers, and how the migrations are split
  across the build items.
- Error key names, within "stable snake_case, in every locale".
- The wording of the prompt's section and of the system prompt's lead-in, within their three
  points.
- Where the session tool sets and the permission modes live in the Go module, and how
  `resolveAgent` branches on the place.
- How a session's `agent` is read (a join, or a lookup after the rows), as long as it is the
  current name and a deleted agent's still shows.
- The key lookup's statement, within one statement and no scan of ended sessions.
- The shape of the options' per-type agent rule, as long as `agent_required` and `agents` keep
  their meaning.
- The name of loom's `launch-defaults` field, settled with the loom item.
- The layout of the form, the Start dialog and the rows within what the sketches show, the
  place's icon or badge, and whether any icon joins `AgentIcons`.
- What to trim from the MCP tool definitions to fit the new text.
