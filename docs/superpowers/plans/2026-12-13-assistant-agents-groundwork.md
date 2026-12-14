# Assistant agents: the groundwork. Implementation plan

> **For agentic workers:** this is the plan of an epic (ADEVT-874), not of one branch. Each of its
> six build items is its own work item, session and branch. The session that picks an item up
> reads the spec and that item's section here, then writes the item's step-by-step plan with
> superpowers:writing-plans before it builds. What this plan fixes, and an item's own plan must
> not change, is the order, each item's files and tests, and the names the items share.

**Goal:** Make an agent something Weaver's assistant runner has many of, with the general
assistant as the first, so the Designer (ADEVT-877) is a row plus a tool set and a rule in code.

**Architecture:** What affects security (tool sets, which tools run without asking, unattended
rules, the frame of the prompt) is a set of tables in code under `api/internal/assistant`, which
the API and the runner both import. What an admin may change is a row in `assistant_agents`. The
service joins the two each time it starts a process, and the runner looks the tool set up by name
in its own copy of the table.

**Tech Stack:** Go (chi, pgx, zerolog) in `api/`; a second Go module in `mcp/`; React, TanStack
Query and i18next in `web/`; Playwright in `test/e2e/` against the stub runner.

**Spec:** `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`. Section
numbers below are its Design sections.

## Global Constraints

- **Values the spec fixes:** an agent's key matches `^[a-z0-9][a-z0-9-]{0,63}$`; its name is 1 to
  40 characters; its description 1 to 200 characters on one line; its instructions at most 65,536
  bytes of UTF-8. Tool sets are `assistant` and `reader`. Unattended rules are `off`, `read_only`
  and `standard`. Settings are `assistant_max_chats` (default 4) and `assistant_run_concurrency`
  (default `ASSISTANT_RUN_CONCURRENCY`, else 2), each 1 to 16.
- **Reserved keys:** `assistant` (the built-in), and `new` and `options` (they are path segments
  of the admin page and the admin API).
- **References use the agent's row id, never its key**, in every table.
- **The Assistant must not change**, except its "via" mark and the two prompt differences section
  2 allows.
- **Additive API.** Every request an older client sends keeps working. `run_assistant_skill` stays
  accepted on writes.
- **Commits** are prefixed with the build item's own ID (`[ADEVT-915]` …), and never carry a
  `Co-Authored-By` trailer.
- **Toolchain:** Go, Node and npm run through a `make` target or the pinned toolchain
  (`CLAUDE.md`).
- **Migrations:** the next free number on `main` today is `000095`. Items 1, 4 and 5 each add
  migrations and may be built side by side, so each takes the next free number when it merges and
  renumbers if another item got there first. Every new or changed query goes through
  `scripts/pg-scratch.sh`.
- **Error keys** are snake_case, never renamed once released, and added as `errors.<key>` to
  `web/src/i18n/en.json` and every other locale in the item that introduces them, UI or not.
- **Every UI string** is in every locale file (`i18n completeness` suite).
- **Budgets:** `api/CLAUDE.md` (19,996 of 20,000 bytes) and `web/CLAUDE.md` (19,985) have no
  room: reword existing rules in place and put new rules in `docs/claude/assistant-agents.md`. The
  MCP tool definitions were at 23,994 of 24,000 bytes: trim before adding a schema property.
- **Three files change together** when the runner's wire types change: `api/internal/assistant/types.go`,
  `web/src/api/assistantTypes.ts` (for `assistant.Event`) and `test/e2e/stubs/assistant/server.mjs`.
- **Tests at the entry point:** a behaviour a request can trigger gets a handler test that sends
  that request; a behaviour visible in the UI gets an E2E test. Each Go package stays at 80%
  coverage or better.

## Review Focus

Inputs the spec implies and a first set of tests would likely miss. Each is pinned to the item
that owns the code.

1. **A runner that doesn't list its tool sets** (an older runner, or the E2E stub before it is
   updated): a `reader` agent's first turn must answer `assistant_runner_outdated`, never start a
   process on the `assistant` set. Item 1, `TestAssistantSend_OldRunnerIsNotSentAnotherToolSet`.
2. **A request made with a key that is no agent's**: a person's own API key, a loom session's key
   and a system key must write comments and events with no mark, and a key whose chat was closed
   or reset (so revoked) must not authenticate at all. Item 4,
   `TestCreateComment_PersonalKeyCarriesNoMark`.
3. **Two chats on one item when one agent is deleted while the dock is open:** the deleted agent's
   tab goes on the next list poll, the dock falls back by the "which chat shows" rule, and nothing
   throws. Item 2, a `dockTabs` Vitest case and the E2E delete case.
4. **The old action name aimed at an action that names another agent:** a PATCH that says
   `run_assistant_skill` must be refused with 400, not re-point the action to the Assistant.
   Item 5, `TestTransitionActionUpdate_AliasNeverRepointsAnAgent`.
5. **A limit lowered below what is running:** with three live chats and the limit set to 1, the
   next send stops idle chats down to the limit or answers `assistant_too_many_chats` with the new
   `max`, and never stops a chat mid-turn. Item 6, `TestMakeRoom_LoweredLimitStopsOnlyIdleChats`.

Also worth a test where it is cheap: instructions that contain `{{` or `</skill>` (inserted as
data, item 1); instructions of exactly 65,536 bytes of multi-byte text (accepted) and one byte
more (refused, item 1); a prompt-only run whose text starts with `/` (sent as text, item 5).

---

## The names the items share

Item 1 produces these. Items 2 to 5 consume them and must not rename them.

**Tool sets** (`api/internal/assistant/toolsets.go`):

```go
type ToolKind string // "read", "write", "delete": the kinds of mcp/toolset.json

type Tool struct {
	Name string
	Kind ToolKind
}

type ToolSet struct {
	Name       string
	Tools      []Tool
	ExtraNoAsk []string // non-read tools that run without asking, each with its reason beside it
}

func (s ToolSet) NoAsk() []string     // the read tools, then ExtraNoAsk
func (s ToolSet) AlwaysAsk() []string // the delete tools
func (s ToolSet) Asks() bool          // has a write or delete tool
func (s ToolSet) Has(tool string) bool

const (
	ToolSetAssistant = "assistant"
	ToolSetReader    = "reader"
)

var ToolSets []ToolSet // in the order the admin page lists them
func ToolSetByName(name string) (ToolSet, bool)
```

`assistant.ReadOnlyTools` and `assistant.AlwaysAskTools` go; their readers call the methods.

**Rules and built-ins** (`api/internal/assistant/agents.go`):

```go
const (
	UnattendedOff      = "off"
	UnattendedReadOnly = "read_only"
	UnattendedStandard = "standard"
)

var UnattendedRules = []string{UnattendedOff, UnattendedReadOnly, UnattendedStandard}
func ValidUnattendedRule(name string) bool

const (
	AgentKeyAssistant         = "assistant"
	MaxAgentInstructionsBytes = 65536
)

var AgentIcons []string // icon names; "bot" is not one

type BuiltinAgent struct {
	Key, Name, Description, Icon string
	ToolSet, UnattendedRule      string
	Instructions                 string // the default text, embedded from a file beside this one
}

var BuiltinAgents []BuiltinAgent // the Assistant
func BuiltinAgentByKey(key string) (BuiltinAgent, bool)
```

**Wire types** (`api/internal/assistant/types.go`): `TurnRequest.ToolSet string` as JSON
`toolset,omitempty` (empty means `assistant`), and `Status.ToolSets []string` as
`tool_sets,omitempty`. The runner refuses a set it doesn't know with `assistant.ErrUnknownToolSet`.

**Model** (`api/internal/model/assistant_agent.go`):

```go
type AssistantAgent struct {
	ID                           uuid.UUID
	Key, Name, Description, Icon string
	Instructions                 *string // nil on a built-in that runs the default
	ToolSet, UnattendedRule      string  // a built-in's come from code: read them through the service
	Model, Effort                *string
	Builtin                      bool
	CreatedAt, UpdatedAt         time.Time
	DeletedAt                    *time.Time
}

// AssistantAgentRef is an agent as other things show it.
type AssistantAgentRef struct {
	ID   uuid.UUID `json:"-"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
	Icon string    `json:"icon,omitempty"`
}
```

`model.AssistantConversation` gains `AgentID uuid.UUID`, and `model.AssistantItemConversation`
gains `Agent AssistantAgentRef`.

**Service** (`api/internal/service/assistant_agent.go`):

```go
// ResolvedAgent is a row joined with what code says about it.
type ResolvedAgent struct {
	model.AssistantAgent
	Set                 assistant.ToolSet
	Rule                string // a built-in's from code
	Text                string // the instructions that run
	InstructionsDefault bool
}

func (s *AssistantAgentService) ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error)
func (s *AssistantAgentService) ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error)
```

Both answer `assistant_agent_unknown` for an unknown or deleted agent. What only shows an agent
(a tab, a comment's mark) reads the row with a join instead, and a comment's join keeps a deleted
agent's row.

**HTTP** (JSON, snake_case):

| Route | Shape |
|---|---|
| `GET /api/v1/assistant/agents` | a list of `{key, name, description, icon, builtin}`, the Assistant first and the rest by name |
| a tab in `GET /assistant/conversations` and the item routes' answers | gains `agent: {key, name, icon}` |
| `POST /assistant/conversations/items/open`, `POST /assistant/conversations/items` | body gains optional `agent` (a key) |
| `GET`, `POST /api/v1/admin/assistant-agents` | list, create |
| `GET`, `PATCH`, `DELETE /api/v1/admin/assistant-agents/{key}` | one agent, with `instructions`, `instructions_default` and, for a built-in, `default_instructions` |
| `POST /api/v1/admin/assistant-agents/{key}/reset-instructions` | a built-in only |
| `GET /api/v1/admin/assistant-agents/options` | `{tool_sets: [{name, tools: [{name, kind, asks}]}], unattended_rules, icons, instructions_max_bytes}` |
| a comment (item 4) | gains `via_agent: {key, name}` |
| a transition action (item 5) | `action_type: "run_agent"`, gains `agent` (a key) |

**Error keys:** `assistant_agent_unknown`, `assistant_agent_key_taken`, `assistant_agent_key_invalid`,
`assistant_agent_name_invalid`, `assistant_agent_description_invalid`, `assistant_agent_icon_invalid`,
`assistant_agent_toolset_invalid`, `assistant_agent_rule_invalid`,
`assistant_agent_instructions_too_large`, `assistant_agent_builtin`, `assistant_toolset_unknown`,
`assistant_runner_outdated` (item 1); `assistant_agent_in_use`, `transition_action_agent_unknown`,
`transition_action_agent_not_unattended`, `transition_action_agent_required`,
`transition_action_run_needs_skill_or_prompt`, `transition_action_type_deprecated_conflict`,
`transition_action_prompt_empty` (item 5); `assistant_limit_invalid` (item 6). In item 5,
`transition_action_prompt_empty` is a move's failure reason only, and
`transition_action_agent_unknown` and `transition_action_agent_not_unattended` are both a save's
error and a move's failure reason, beside `transition_action_not_assignee` in
`api/internal/service/transition_trigger.go`.

---

## Item 1: Agents in the API, the runner and the MCP tool sets

**Work item:** ADEVT-915. **Needs:** nothing. **Spec:** sections 1 to 4.

**Files:**
- Create: `api/internal/assistant/toolsets.go`, `api/internal/assistant/agents.go`, the Assistant's
  default instructions as a text file beside them, and their tests
- Create: `api/internal/model/assistant_agent.go`, `api/internal/repository/assistant_agent.go`,
  `api/internal/service/assistant_agent.go`, `api/internal/handler/assistant_agent.go`, each with
  its test
- Create: migration `create_assistant_agents` (the table, the built-in row, the agent on
  `assistant_conversations`, the index swap), up and down
- Create: `docs/claude/assistant-agents.md`, listed in `docs/claude/INDEX.md`
- Modify: `api/internal/assistant/types.go`, `api/internal/assistant/client.go`
- Modify: `api/internal/assistant/runner/args.go`, `manager.go`, `server.go`, `status.go`,
  `toolset_test.go`
- Modify: `api/internal/service/assistant_prompt.tmpl`, `assistant_prompt.go`, `assistant.go`
  (`resolve`, `send`, `systemPrompt`, `tabView`, `ListConversations`, `OpenItemConversation`,
  `CreateTempConversation`), `api/internal/repository/assistant.go`,
  `api/internal/handler/assistant.go`, `api/cmd/server/main.go`
- Modify: `mcp/toolset.json`, `mcp/toolset.go`, `mcp/tool_find_items.go` and their tests,
  `mcp/CLAUDE.md` and `docs/claude/adding-an-mcp-tool.md` (they name the tests and the two lists
  task 1 replaces)
- Modify: `test/e2e/stubs/assistant/server.mjs` (status lists `tool_sets`; each recorded turn
  keeps `toolset`), `web/src/i18n/*.json` (error keys), `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes: nothing.
- Produces: everything under "The names the items share" except the two rows marked item 4 and
  item 5. Repository methods the other items call:
  `EnsureItemConversation(ctx, userID, workItemID, agentID uuid.UUID)`,
  `GetItemConversation(ctx, userID, workItemID, agentID uuid.UUID)`, and
  `ListOpenByAgent(ctx, agentID uuid.UUID) ([]model.AssistantConversation, error)`.

**Tasks** (each ends green and committed):

1. **The tool-set table.** `ToolSets` with `assistant` and `reader`, and tests that read
   `mcp/toolset.json`: `TestToolSets_MatchTheMCPSets` (tools and kinds), `TestToolSets_NoAskIsReadPlusExtras`,
   `TestToolSets_AlwaysAskIsTheDeleteTools`, `TestToolSets_HaveNoLocalTools`. They replace the
   three tests in `runner/toolset_test.go`.
2. **The MCP side.** `reader` in `mcp/toolset.json` and `toolSets`; a list of the sets the
   assistant runner uses in `mcp/toolset.go`, which `find_items`' `query` keys on. Tests:
   `reader` registers exactly the eight read tools, `find_items` has `query` in it, and an API-side
   test holds the list equal to `ToolSets`' names.
3. **The runner.** `ProcessSpec` and `MCPConfigSpec` carry the tool set; `allowedTools` and
   `RequestApproval` read it from the process; `retireStale` restarts an idle process on another
   set; the status lists `ToolSets`' names. Tests: `ClaudeArgs` and `MCPConfigJSON` per set, an
   unknown set fails the turn, a changed set retires the process and resumes, "Approve for this
   chat" still asks for `delete`.
4. **The table and the repository.** The migration and `AssistantAgentRepository` (list, by key,
   by id, create, update, soft delete), with the conversation queries keyed by agent. The built-in
   row's id comes from the database; code finds the Assistant by its key.
5. **The frame.** The template split as section 2's table says, `assistantPromptData` gaining
   `AgentName`, `Instructions`, `Asks` and `HasDelete`. Tests: the Assistant's composed prompt
   pinned as golden files for a General chat, an item chat and doc lookup on; a `reader` agent's
   prompt has no approval or delete lines; `{{` in instructions comes out as typed; the size test
   of section 2.
6. **The service.** `AssistantAgentService`: the overlay of built-ins, validation, the reserved
   keys, create, update (a custom agent's tool-set change stops its processes), reset, delete (it
   closes the agent's chats for every user), options.
7. **Chats by agent.** `AssistantService` builds a turn from its chat's agent; the item routes
   take `agent`; tabs carry it; `GET /assistant/agents`; the old-runner check before a process
   starts on any set but `assistant`. General and temp chats use the Assistant.
8. **The admin API** in `main.go` under `RequireAdmin`, with handler tests for every route and
   refusal.
9. **Docs.** `docs/ARCHITECTURE.md`'s AI assistant section, and the new guide (adding a tool set,
   adding a built-in agent, and that a set's no-ask extras need a reason).

**Tests that prove it:** the handler tests of task 8; `TestAssistantSend_AgentShapesTheTurn` (the
runner receives the agent's prompt, tool set, model and effort);
`TestAssistantSend_OldRunnerIsNotSentAnotherToolSet`; `TestAssistantSend_DeletedAgentIsRefused` (a
send to a deleted agent's chat, and a reopen of one, answer `assistant_agent_unknown`); the item
routes with and without `agent`; the golden prompt files; the tool-set tests;
`make test` and `make test-e2e` unchanged and green (the Assistant behaves as before).

**Done when:** as ADEVT-915 says.

**Traps:**
- The unique index is partial. Every `ON CONFLICT` on it repeats `WHERE NOT temporary` and now
  names the agent column.
- A General chat's id is its user's id. Don't give any other agent a General chat.
- `web/src/utils/assistantToolset.test.ts` reads `mcp/toolset.json`: check what it asserts about
  set names before adding `reader`.
- Instructions are data. Never run them through `text/template`.
- `mcp/CLAUDE.md` names the three tests task 1 replaces, and the docs lint fails on a Go test name
  that no longer resolves: reword those rules in the commit that renames the tests, and run
  `make lint-docs`.

---

## Item 2: The dock

**Work item:** ADEVT-916. **Needs:** item 1. **Spec:** section 5.

**Files:**
- Create: `web/src/utils/dockTabs.ts` and `dockTabs.test.ts` (the tab row's model and "which chat
  shows", pure), `web/src/utils/agentIcons.ts` (icon name to lucide component),
  `web/src/components/dock/DockTabs.tsx`
- Delete: `web/src/components/dock/DockSwitch.tsx`
- Modify: `web/src/api/assistantTypes.ts`, `web/src/api/assistant.ts`,
  `web/src/hooks/useAssistant.ts`, `web/src/utils/assistantTabs.ts`,
  `web/src/utils/assistantList.ts`, `web/src/utils/dock.ts` (with their tests),
  `web/src/contexts/DockContext.tsx`, `web/src/components/dock/Dock.tsx`, `DockList.tsx`,
  `web/src/components/assistant/AssistantChatPane.tsx`, `AssistantInput.tsx` (the placeholder),
  `AssistantMessageList.tsx` (the empty chat's line), `web/src/i18n/*.json`
- Modify: `test/e2e/lib/api.ts` (create and delete an agent through the admin API),
  `test/e2e/tests/admin/assistant.spec.ts`; create `test/e2e/tests/admin/assistant-agents-dock.spec.ts`
- Modify: `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes: `GET /assistant/agents`, the tab's `agent`, the item routes' optional `agent`.
- Produces, for the web only: `AssistantAgent` and `AssistantTab.agent` in `assistantTypes.ts`;
  `listAssistantAgents()`, `openItemConversation(item, agent?)` and
  `createItemConversation(item, agent?)` in `assistant.ts`; `useAssistantAgents()` with the query
  key `['assistant', 'agents']`; `chatKey(item, agentKey)` in `assistantTabs.ts`;
  `agentIcon(name)` in `agentIcons.ts`, which item 3 reuses.

**Tasks:**

1. **Types, client and hook** for agents and for `agent` on tabs and the item routes.
2. **The chat key.** Every lookup that finds a chat by `itemKey` finds it by item and agent:
   `shownRef`, `onRouteChange`, `onTabsListed`, the draft (now an item and an agent), and
   `chatIdFor` in `DockContext.tsx`.
   Vitest: two chats on one item are found apart; a chat that appears for the draft's item and
   another agent doesn't replace the draft.
3. **`dockTabs`**: the row's model from the agents, the item's open chats, the draft and the loom
   half, and "which chat shows" (the chat last chosen on the item this session, else the most
   recently active open chat, else the Assistant's), and what shows after a tab is closed (the
   item's most recently active open chat, else today's fallback). Vitest covers each rule, the
   hidden row when the Assistant is alone with no loom half, and Review Focus 3.
4. **The tab row** in the dock, replacing the switch: markers, `+` with descriptions, the close
   control, sideways scroll with the loom agent's tab kept in view. `dock_view` keeps its two
   values.
5. **The list:** `ListRow` holds a list of chats (agent, chat id, marker); one mark per chat; the
   row's close control closes them all, asking once if any is busy.
6. **The chat pane** names its agent.
7. **E2E:** with a second agent made through the API, `+` starts a chat and the turn carries its
   tool set and its instructions (the stub's recorded turns); the two chats are two tabs with
   separate transcripts;
   closing one leaves the other; deleting the agent removes its tab; the existing dock tests pass
   with the Assistant alone.

**Done when:** as ADEVT-916 says.

**Traps:**
- Read the dock through the narrowest hook of `web/src/hooks/useDock.ts`. The agents list changes
  rarely: it belongs with the frame's values, not the polled lists.
- A pane that shows another namespace's item gives every request that item's slug
  (`paneNamespace`).
- The dock's pure modules must stay free of `@/api/client`, or their Vitest suites throw on import.
- An unknown icon name (an agent made by a newer server) falls back to one icon, never throws.

---

## Item 3: The admin page

**Work item:** ADEVT-917. **Needs:** item 1. **Spec:** section 6.

**Files:**
- Create: `web/src/api/assistantAgents.ts` and its types, `web/src/hooks/useAssistantAgentAdmin.ts`,
  `web/src/utils/assistantAgents.ts` with its test (the key rule, a key suggested from a name, the
  byte count), `web/src/pages/SystemAssistantAgentsPage.tsx` (the list),
  `web/src/pages/SystemAssistantAgentPage.tsx` (the form, at `/admin/assistant-agents/new` and
  `/admin/assistant-agents/:key`), `test/e2e/tests/admin/assistant-agents.spec.ts`
- Modify: `web/src/App.tsx`, `web/src/utils/sidebarNav.ts` (and so the command palette),
  `web/src/components/assistant/AssistantCard.tsx` (the model and effort fields' labels),
  `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes: the admin API and its options read. If item 2 hasn't landed, this item creates
  `web/src/utils/agentIcons.ts` as item 2 describes it, and item 2 reuses it.
- Produces: nothing another item consumes.

**Tasks:**

1. **Client, hooks and the pure helpers**, with Vitest for the key rule (the reserved keys
   included), the suggestion and the byte count of multi-byte text.
2. **The list page**, its route, sidebar entry and palette entry, gated for system admins in all
   three places.
3. **The form page:** every field of section 6, the tool-set and rule options with what each
   holds and allows, a built-in's read-only fields and Reset to default, the notes about new
   chats, `useDirtyGuard`, and the Danger Zone last with a `<Modal>` confirm. The Features card's
   model and effort fields are relabelled as the default for agents.
4. **E2E:** create, edit, reset the Assistant's instructions, delete; the page is reachable from
   the palette; a non-admin can't open it.

**Done when:** as ADEVT-917 says.

**Traps:**
- Show API errors with `getLocalizedError`. Show success as the inline green check, not a toast.
- A refused delete (`assistant_agent_in_use`, once item 5 has landed) carries a count in its
  params; the message must read sensibly with it.

---

## Item 4: "via <agent>"

**Work item:** ADEVT-918. **Needs:** item 1. **Spec:** section 7.

**Files:**
- Create: a migration adding the agent to `comments` and an index on
  `assistant_conversations (api_key_id)`
- Modify: `api/internal/model/auth.go` (`AuthInfo.ViaAgent *AssistantAgentRef`),
  `api/internal/service/auth.go` (set where a key is validated), `api/internal/repository/assistant.go`
  (`AgentByAPIKey(ctx, keyID uuid.UUID) (*model.AssistantAgentRef, error)`),
  `api/internal/model/comment.go` (`ViaAgentID *uuid.UUID`, `ViaAgent *AssistantAgentRef`),
  `api/internal/repository/comment.go` (the insert and the reads),
  `api/internal/service/workitem.go` (`CreateComment`, `eventActorFromAuthInfo`),
  `api/internal/handler/workitem.go` (`commentResponse`)
- Modify: `mcp/tool_get_items.go`, `mcp/client.go` (`Comment`, `Event`)
- Modify: `web/src/api/workitems.ts` (`Comment`, `WorkItemEvent`),
  `web/src/components/workitems/CommentList.tsx`, `InlineCommentThread.tsx`, `ActivityTimeline.tsx`,
  `web/src/i18n/*.json`
- Modify: `test/e2e/tests/admin/assistant-runs.spec.ts` or `assistant.spec.ts`, `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes: the `assistant_agents` table, `AssistantConversation.AgentID`, `AssistantAgentRef`.
- Produces: `AuthInfo.ViaAgent`, which item 5 doesn't need and nothing else reads.

**Tasks:**

1. **The lookup:** `AgentByAPIKey` and `AuthInfo.ViaAgent`, set in `AuthService.ValidateAPIKey`,
   the one place a key is validated. (The spec lets the builder resolve it later, when a write
   needs it, as long as it stays one place.) Tests: an assistant conversation's key resolves to
   its agent; a person's key, a loom session's key and a system key resolve to none.
2. **Comments:** stored on create from `AuthInfo`, never from the request; read back with the
   agent's key and current name, a deleted agent's included; unchanged by an edit; absent from the
   portal's responses. Handler tests send the requests, Review Focus 2 among them.
3. **Activity:** `eventActorFromAuthInfo` adds the agent's key and name to an event's metadata.
   A handler test updates an item with an agent's key and reads the event.
4. **MCP:** `get_items` prints the mark on a comment's line and on a history line.
5. **Web:** "· via <name>" on the comment's header and beside the actor in the timeline.
6. **E2E:** the stub's turn comments on the item with the conversation's key, and the item page
   shows "via Assistant".

**Done when:** as ADEVT-918 says.

**Traps:**
- The lookup runs on every request a user key authenticates. It must be one indexed query, and a
  failure must not fail the request: log it and carry no mark.
- `portalElevatedInfo` builds its own `AuthInfo`. It must never carry a mark.
- A run's failure note is written by the API, not with the chat's key: it carries no mark.
- The graph card's comments (`GraphCardDetails.tsx`) stay as they are: the mark shows on the item
  page.

---

## Item 5: `run_agent` and the unattended rules

**Work item:** ADEVT-919. **Needs:** items 1 and 2. **Spec:** section 8.

**Files:**
- Create: migrations for `workflow_transition_actions` (the agent, the type and policy checks, the
  move of stored rows) and `assistant_runs` (the agent, the rule's name, the skill made optional)
- Modify: `api/internal/model/transition_action.go`, `api/internal/model/assistant_run.go`,
  `api/internal/service/transition_action.go`, `transition_trigger.go`, `assistant_run.go`,
  `assistant_run_turn.go`, `assistant.go` (`handle`, `send`), `assistant_agent.go` (the in-use
  checks), `api/internal/handler/transition_action.go`, `api/internal/repository/transition_action.go`,
  `assistant_run.go`, `api/internal/assistant/unattended.go`, each with its test, and
  `mcp/CLAUDE.md` where it names the classification tests
- Modify: `mcp/workflow_actions.go`, `mcp/tool_save_transition_actions.go`, their tests
- Modify: `web/src/api/transitionActionTypes.ts`, `web/src/utils/transitionActions.ts`,
  `web/src/utils/transitionActionApproval.ts` (with their tests),
  `web/src/components/transitionActions/TransitionActionFormModal.tsx`, `TransitionActionRow.tsx`,
  `PromptEditor.tsx`, `web/src/components/assistant/TransitionActionApproval.tsx`,
  `ApprovalCard.tsx` (the new refusal reason), `web/src/i18n/*.json`
- Modify: `test/e2e/lib/api.ts`, `test/e2e/tests/admin/assistant-runs.spec.ts`,
  `test/e2e/stubs/assistant/server.mjs` (a run script a prompt can start, with no skill block)
- Modify: `docs/claude/assistant-unattended-runs.md`, `docs/claude/assistant-agents.md`,
  `docs/ARCHITECTURE.md`, and the rules in `api/CLAUDE.md` that name `DecideUnattended` and the
  action types, reworded within the budget

**Interfaces:**
- Consumes: `ResolveByKey`, `ResolveByID`, `ResolvedAgent.Rule`, `ToolSets`, the rule constants,
  `EnsureItemConversation` with an agent.
- Produces:
  - `model.TransitionActionRunAgent = "run_agent"`; `TransitionActionRunAssistantSkill` stays as
    the deprecated alias's name; `TransitionAction.Agent *string` (JSON `agent`, the key) and
    `AgentID *uuid.UUID` (not serialised); `TransitionActionTypeRule.AgentRequired`;
    `TransitionActionOptions.Agents`, the agents a move may run, each `{key, name, unattended_rule}`.
  - `assistant.DecideUnattended(rule, tool string, input json.RawMessage) UnattendedDecision` and
    `assistant.RunRefusedReadOnly = "read_only"`.
  - `EnsureRunChat(ctx, user, workItemID, agentID uuid.UUID)`; `AssistantRunTurn` gains `Rule
    string` and `SkillName *string`; `model.AssistantRun` gains `AgentID`, `UnattendedRule` and a
    `SkillName` that may be nil.

**Tasks:**

1. **The rules.** `DecideUnattended` by rule name: `off` and an unknown name refuse everything,
   `read_only` refuses every call with the new reason, `standard` is today's function unchanged.
   The three classification tests run over every tool set in `ToolSets`.
2. **The migrations**, checked up and down against rows of each old shape: a `run_assistant_skill`
   row becomes `run_agent` naming the Assistant; the down migration restores it and removes rows
   the old shape can't hold.
3. **Saving an action.** The type, `agent`, the skill-or-prompt rule, the agent checks, and the
   alias (Review Focus 4). Handler tests: `run_agent` with a skill, with a prompt, with neither;
   an unknown agent; an agent whose rule is `off`; the alias on create; the alias with `agent`;
   the alias on an action naming another agent; a PATCH with no type.
4. **Agents in use.** Deleting an agent, or turning a custom agent's rule `off`, is refused while
   an action names it, with the count.
5. **Queueing and starting a run.** The move's checks, the run's agent and rule, the chat by
   agent, the wait per chat, a prompt-only message sent as text, an empty rendered prompt, the
   failure notes. `ReattachRun` reads the rule from the run's row. Tests:
   `TestAssistantRun_AgentTurnedOffFailsAtStart`, `TestAssistantRun_TwoAgentsOnOneItemDontWait`,
   `TestAssistantRun_PromptOnlyTextIsNotASkill`.
6. **MCP:** `agent` in `save_transition_actions` and `get_workflows`, after trimming the
   definitions to fit.
7. **Web:** the form's agent picker, optional skill and optional prompt, with its copy of the
   validation; the row, the approval card and the `read_only` refusal line.
8. **E2E:** a move runs a second agent in its own chat; under `read_only` its write is refused and
   the chat says why; under `standard` it lands; a save under the old type name reads back as
   `run_agent`.
9. **Docs** and the reworded rules.

**Done when:** as ADEVT-919 says.

**Traps:**
- Item 3 (ADEVT-917) already ships `errors.assistant_agent_in_use` in every locale, reading `{{count}}`: raise the key with params `{"count": "<n>"}`, and the admin page's refused delete and refused change to `off` read it as written.
- The type is checked in three places nothing compiles across: the database, the Go validation
  and `web/src/utils/transitionActions.ts`. `mcp/workflow_actions.go` prints it.
- A run's terminal write stays conditional (`EndRunning`, `EndQueued`): the first writer wins.
- `send` parses a leading `/word` as a skill. A prompt-only run must bypass that parse, not escape
  the text.
- A run must never be answered by the panel: `AssistantService.Answer` keeps refusing while the
  chat carries a run's mark.

---

## Item 6: Limits as settings

**Work item:** ADEVT-920. **Needs:** nothing. **Spec:** section 9.

**Files:**
- Modify: `api/internal/model/system_setting.go` (`SettingAssistantMaxChats = "assistant_max_chats"`,
  `SettingAssistantRunConcurrency = "assistant_run_concurrency"`), `api/internal/service/assistant.go`
  (the setting's check on save, `makeRoom`, the error's `max`, `AssistantStatusView`),
  `api/internal/service/assistant_run.go` (the limit read on each pass), `api/cmd/server/main.go`,
  each with its test
- Modify: `web/src/api/assistantTypes.ts`, `web/src/components/assistant/AssistantCard.tsx`,
  `web/src/i18n/*.json`; create `web/src/utils/assistantLimits.ts` with its test
- Modify: `test/e2e/tests/admin/assistant.spec.ts`, `.env.template` (the variable is now a
  default), `docs/ARCHITECTURE.md` (it names `assistantMaxChatsPerUser`, which goes)

**Interfaces:**
- Consumes: nothing.
- Produces: `AssistantStatusView` gains `max_chats`, `max_chats_setting`, `run_concurrency` and
  `run_concurrency_setting` (the `_setting` fields are absent when unset). The run service takes
  its limit as `func(context.Context) int` in place of the fixed number.

**Tasks:**

1. **The settings:** whole numbers from 1 to 16, refused otherwise (`assistant_limit_invalid`);
   clearing returns to the default. Handler tests send each bound.
2. **The chat limit** read in `makeRoom`, with Review Focus 5.
3. **The run limit** read on each pass: lowering it lets running runs finish and starts no new
   one; raising it starts queued runs on the next pass.
4. **The Features card:** two number fields beside the model and effort, each with Default.
5. **E2E:** setting the chat limit to 1 makes a second chat stop the first idle one.

**Done when:** as ADEVT-920 says.

**Traps:**
- A stored setting that is not a number, or out of range, falls back to the default and logs; it
  never panics or disables the limit.
- `assistant_too_many_chats` already takes `max`: pass the effective limit, not the constant.

---

## When the last item lands

The item that lands last sets the spec's `status` to `implemented` and checks
`docs/ARCHITECTURE.md`'s AI assistant section against the whole of sections 1 to 9.

## Self-review

- **Spec coverage.** Sections 1 to 4 are item 1; 5 is item 2; 6 is item 3; 7 is item 4; 8 is item
  5; 9 is item 6. Two parts of section 1 land in item 5, because they need the action's agent
  column: the refusal to delete an agent an action names, and the refusal to turn its rule `off`.
- **Names.** Every name an item consumes is produced by item 1 or listed in "The names the items
  share". Every path and symbol named as existing was checked against the tree at `e32b92a`.
- **The Features card** is touched twice: item 3 relabels its model and effort fields, item 6 adds
  the two limits. Whichever lands second merges the other's change.
- **Order.** Item 5 needs item 2 because a run can make a second chat on an item, and the dock
  before item 2 can't show one.
