# Assistant agents, item 1: agents in the API, the runner and the MCP tool sets. Implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make an agent a row Weaver has many of: the `assistant_agents` table with the built-in Assistant, a prompt frame around each agent's instructions, a tool-set table with a new read-only `reader` set, a runner that starts each process on its turn's tool set, one chat per user, item and agent, and the admin API, with nothing the user sees changed.

**Architecture:** What affects security (tool sets, which tools run without asking, unattended rules, the prompt frame) is code in `api/internal/assistant`, which the API and the runner both import. What an admin may change is a row in `assistant_agents`. `AssistantAgentService` joins the two (`ResolvedAgent`); `AssistantService` builds each turn from its chat's resolved agent; the runner looks the turn's tool set up by name in its own copy of the table.

**Tech Stack:** Go 1.25 (chi, `database/sql` with lib/pq, zerolog) in `api/`; the second Go module `mcp/`; Postgres migrations (golang-migrate); the Node E2E stub runner; Playwright.

**Spec:** `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`, sections 1 to 4. **Epic plan:** `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md`, "The names the items share" and "Item 1". This plan produces those names unchanged; where it adds a name, the epic plan had left it open.

## Global Constraints

- **Values the spec fixes:** agent key `^[a-z0-9][a-z0-9-]{0,63}$`; name 1 to 40 characters; description 1 to 200 characters, one line; instructions at most 65,536 bytes; tool sets `assistant` and `reader`; unattended rules `off`, `read_only`, `standard`, a new agent `off`; the built-in Assistant is key `assistant`, tool set `assistant`, rule `standard`.
- **Reserved keys:** `assistant` (and every key in `assistant.BuiltinAgents`), `new`, `options`.
- **References use the agent's row id, never its key** (`assistant_conversations.agent_id`).
- **The Assistant must not change**: same tools, approvals, model defaults, General and temp chats, skills and `@` tags. Its composed prompt differs from today's only as Task 4's expected diff says.
- **Additive API.** A request without `agent` means the Assistant; every request today's clients send keeps working.
- **Instructions are data.** Never pass them to `text/template` as template source.
- **Toolchain on this machine:** `mise` is not installed; run Go, make and npm through `nix develop -c …` from the worktree root.
- **Heavy commands go through loom's queue, in the foreground**, with an explicit `--mem`: Go package tests `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test <pkgs> -race'`; `make test` as `loom job run -d "make test" --mem 4 -- sh -c 'GOFLAGS=-p=2 nix develop -c make test'`; `make test-db` with `--mem 3`; E2E with `--lock weaver-e2e --mem 4`. Formatters (`gofmt`), `git` and searches run directly.
- **Commits:** prefix `[ADEVT-915]`, stage by path (`git add <paths>`, never `-a`, `-A` or `.`), and **no `Co-Authored-By` trailer** (repo rule; the commit-msg hook that rejects it is not installed in loom worktrees).
- **Edit only under this worktree:** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-915-agents-the-agents_18f0cc1386a866b6`. Never the main checkout.
- **Error keys** are snake_case, never renamed, and Task 8 adds every key this item introduces to `web/src/i18n/en.json` and the eight other locale files (`ar de es fr ja ko pt zh`), translated, with the `{{param}}` interpolation `errors.assistant_too_many_chats` uses.
- **Budgets:** `api/CLAUDE.md` has 21 bytes of room: don't add to it. New rules go in `docs/claude/assistant-agents.md` (Task 9).
- **Tests at the entry point:** a behaviour a request can trigger gets a handler test that sends it; each Go package stays at 80% coverage or better.
- If an existing test elsewhere breaks because of a task's change, update its assertions, keeping what it checks, and say which in the task's report.

## Review Focus

1. **An older runner that lists no tool sets.** A `reader` agent's first turn answers `assistant_runner_outdated` and never calls `SendTurn`; an Assistant turn never reads the status; a turn into a running process never reads it. Task 7, `TestAssistantSend_OldRunnerIsNotSentAnotherToolSet`.
2. **A deleted agent's chat.** A send to it answers `assistant_agent_unknown` with nothing stored, no key minted and the chat left closed; an item-route call with its key answers the same; a new agent that takes the freed key gets a new chat, never the old transcript. Task 7, `TestAssistantSend_DeletedAgentIsRefused`; Task 5, `TestDB_AssistantAgents_ChatsPerAgent`.
3. **Instructions that look like markup, and the size limit.** `{{.UserName}}`, `</skill>`, `[End instructions]` and `%v` come out of the composed prompt as typed; 65,536 bytes of two-byte characters are accepted and one byte more is refused; the frame at its longest plus the limit stays under 131,072 bytes. Task 4, `TestRenderAssistantPrompt_InstructionsAreData` and `TestRenderAssistantPrompt_FitsOneArgument`; Task 6, `TestAssistantAgentCreate_InstructionsLimit`.
4. **An idle process on the old tool set** after a custom agent's set changed and the API's stop never reached the runner: the next turn restarts the process on the new set, resuming the session, and its "Approve for this chat" does not carry over. Task 3, `TestManager_TurnOnOtherToolSetRestartsProcess`.
5. **Two agents on one item, and the down migration.** Both chats list as two tabs with their agents, the item routes without `agent` still return the Assistant's chat, and the down migration deletes the non-Assistant chats so the old one-per-item index can be rebuilt. Task 5, `TestDB_AssistantAgentsMigration`; Task 7, `TestAssistantHandler_ItemRoutesTakeAnAgent`.

---

## File map

| File | Responsibility | Task |
|---|---|---|
| `mcp/toolset.json`, `mcp/toolset.go`, `mcp/tool_find_items.go` (+ tests) | `reader` set; `runnerSets` (the sets whose `find_items` has `query`) | 1 |
| `api/internal/assistant/toolsets.go` (+ `toolsets_test.go`) | the tool-set table | 2 |
| `api/internal/assistant/agents.go`, `assistant_instructions.txt` (+ `agents_test.go`) | rules, icons, built-in agents, the Assistant's default instructions | 2 |
| `api/internal/assistant/types.go`, `client.go`, `runner/args.go`, `runner/manager.go`, `runner/server.go` (+ tests), `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts` | tool set per turn and per process; `tool_sets` in status | 3 |
| `api/internal/service/assistant_prompt.tmpl`, `assistant_prompt.go` (+ tests, `testdata/*.golden`) | the frame | 4 |
| `api/internal/database/migrations/000096_create_assistant_agents.{up,down}.sql`, `api/internal/database/assistant_agents_migration_test.go` | the table, the built-in row, `agent_id`, the index swap | 5 |
| `api/internal/model/assistant_agent.go`, `api/internal/model/assistant.go` | `AssistantAgent`, `AssistantAgentRef`, `AgentID`, `Agent` on item chats, `Agent` on the item lookup | 5, 7 |
| `api/internal/repository/assistant_agent.go` (+ tests), `api/internal/repository/assistant.go` (+ tests, DB test) | agents CRUD; conversations keyed by agent | 5 |
| `api/internal/service/assistant_agent.go` (+ test) | `ResolvedAgent`, overlay, resolve (5); admin operations (6) | 5, 6 |
| `api/internal/service/assistant.go`, `assistant_run_turn.go` (+ tests) | Assistant id for chats (5); stop/close an agent's chats (6); turns, tabs and routes by agent (7) | 5, 6, 7 |
| `api/internal/handler/assistant.go` (+ test) | `GET /agents`, `agent` on item routes | 7 |
| `api/internal/handler/assistant_agent.go` (+ test), `api/internal/handler/paths.go`, `api/cmd/server/main.go` | the admin API | 5 (wiring), 8 |
| `web/src/i18n/*.json` | error keys | 8 |
| `test/e2e/lib/api.ts`, `test/e2e/tests/admin/assistant.spec.ts` | the "Done when" check end to end | 9 |
| `docs/ARCHITECTURE.md`, `docs/claude/assistant-agents.md`, `docs/claude/INDEX.md`, `mcp/CLAUDE.md`, `docs/claude/adding-an-mcp-tool.md` | docs | 2, 9 |

---

### Task 1: The MCP side: the `reader` set and `query` for the runner's sets

**Files:**
- Modify: `mcp/toolset.json`, `mcp/toolset.go`, `mcp/tool_find_items.go`
- Test: `mcp/tool_find_items_test.go`, `mcp/server_test.go`, `mcp/foundation_test.go`

**Interfaces:**
- Produces: the set name `reader` in `mcp/toolset.json`; in `mcp/toolset.go` the constant `setReader = "reader"`, `toolSets` with it, and `var runnerSets = []string{setAssistant, setReader}` written on one line in exactly that form (Task 2's API test parses it).

- [ ] **Step 1: Write the failing tests**

In `mcp/tool_find_items_test.go`, rename `TestFindItemsTool_QueryOnlyInTheAssistantSet` to `TestFindItemsTool_QueryOnlyInRunnerSets` and change its expectation to `want := slices.Contains(runnerSets, set)`. In `mcp/server_test.go` add:

```go
// reader is the read-only set of Weaver's assistant runner: the eight read
// tools of the assistant set and nothing else.
func TestNewServer_ReaderRegistersTheEightReadTools(t *testing.T) {
	s, err := newServer(env(map[string]string{"WEAVER_TOOLSET": setReader}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range s.ListTools() {
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"find_items", "find_memories", "find_users", "get_items", "get_projects", "get_workflows", "read_code", "search_code"}
	if !slices.Equal(got, want) {
		t.Fatalf("reader tools %v, want %v", got, want)
	}
}

func TestRunnerSets_AreToolSets(t *testing.T) {
	for _, set := range runnerSets {
		if !slices.Contains(toolSets, set) {
			t.Errorf("runnerSets names %q, which toolSets does not know", set)
		}
	}
}
```

In `TestResolveToolSet` (`mcp/foundation_test.go`) add a `reader` case resolving to `setReader`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "mcp tests (reader)" --mem 3 -- nix develop -c make test-mcp`
Expected: FAIL: `setReader` and `runnerSets` undefined.

- [ ] **Step 3: Implement**

- `mcp/toolset.json`: add `"reader"` to the `sets` of the eight read tools (`get_items`, `find_items`, `get_projects`, `read_code`, `search_code`, `find_memories`, `get_workflows`, `find_users`).
- `mcp/toolset.go`: `setReader = "reader" // read-only agents of Weaver's assistant runner`; `toolSets = []string{setFull, setAssistant, setAgent, setReader}`; `runnerSets`, with a comment saying these are the sets Weaver's assistant runner starts (`api/internal/assistant/toolsets.go`), that `find_items` gets `query` in them, and that `TestToolSets_AreTheMCPRunnerSets` in the API module reads this line, so it stays one line in this form. Update `toolImpl`'s comment ("exists in the runner sets only").
- `mcp/tool_find_items.go`: `if slices.Contains(runnerSets, set) {` in place of `set == setAssistant`.
- `mcp/foundation_test.go` (`TestToolSpecs_Consistent`): replace the three-name check with `if !slices.Contains(toolSets, set)`.
- `grep -rn QueryOnlyInTheAssistantSet` over the repo and rename any doc mention.

- [ ] **Step 4: Run them to see them pass**

Run: `loom job run -d "mcp tests (reader)" --mem 3 -- nix develop -c make test-mcp`
Expected: PASS, including `TestToolDefinitions_FitTheSizeTarget` for every set (the assistant set's definitions are unchanged; `reader` is far under the target).

- [ ] **Step 5: Commit**

```bash
git add mcp/toolset.json mcp/toolset.go mcp/tool_find_items.go mcp/tool_find_items_test.go mcp/server_test.go mcp/foundation_test.go
git commit -m "[ADEVT-915] MCP: a read-only reader tool set, and find_items query in every runner set"
```

---

### Task 2: The tool-set table, the rules and the built-in Assistant

**Files:**
- Create: `api/internal/assistant/toolsets.go`, `api/internal/assistant/toolsets_test.go`, `api/internal/assistant/agents.go`, `api/internal/assistant/agents_test.go`, `api/internal/assistant/assistant_instructions.txt`
- Delete: `api/internal/assistant/runner/toolset_test.go` (its three tests are replaced here)
- Modify: `api/internal/assistant/types.go` (remove `ReadOnlyTools`, `AlwaysAskTools`), `api/internal/assistant/runner/args.go`, `api/internal/assistant/runner/manager.go`, `api/internal/service/prompt_tools_test.go`, `mcp/CLAUDE.md`, `docs/claude/adding-an-mcp-tool.md`

**Interfaces:**
- Consumes: `mcp/toolset.json` with `reader` (Task 1).
- Produces (the epic plan's shared names, exactly):

```go
// toolsets.go
type ToolKind string
const (ToolRead ToolKind = "read"; ToolWrite ToolKind = "write"; ToolDelete ToolKind = "delete")
type Tool struct { Name string; Kind ToolKind }
type ToolSet struct { Name string; Tools []Tool; ExtraNoAsk []string }
func (s ToolSet) NoAsk() []string     // the read tools in table order, then ExtraNoAsk
func (s ToolSet) AlwaysAsk() []string // the delete tools
func (s ToolSet) Asks() bool          // a tool outside NoAsk(): for every set today, a write or delete tool
func (s ToolSet) Has(tool string) bool
const (ToolSetAssistant = "assistant"; ToolSetReader = "reader")
var ToolSets []ToolSet // assistant, then reader
func ToolSetByName(name string) (ToolSet, bool)
func ToolSetNames() []string // added by this plan: the names, in ToolSets' order

// agents.go
const (UnattendedOff = "off"; UnattendedReadOnly = "read_only"; UnattendedStandard = "standard")
var UnattendedRules = []string{UnattendedOff, UnattendedReadOnly, UnattendedStandard}
func ValidUnattendedRule(name string) bool
const (AgentKeyAssistant = "assistant"; MaxAgentInstructionsBytes = 65536)
var AgentIcons []string
type BuiltinAgent struct { Key, Name, Description, Icon string; ToolSet, UnattendedRule string; Instructions string }
var BuiltinAgents []BuiltinAgent
func BuiltinAgentByKey(key string) (BuiltinAgent, bool)
```

- [ ] **Step 1: Write the failing tests**

`api/internal/assistant/toolsets_test.go` reads `../../../mcp/toolset.json` (move `loadToolSet` and `ofKind` here from `runner/toolset_test.go`, with their comment on why) and holds every entry of `ToolSets`:

- `TestToolSets_MatchTheMCPSets`: the set's tools, name to kind, equal the JSON's set exactly (no tool missing, none extra, same kinds).
- `TestToolSets_NoAskIsReadPlusExtras`: `NoAsk()` equals the set's read tools in table order followed by `ExtraNoAsk`; every extra is a tool of the set of kind `write` (never `read`, which is already in, nor `delete`).
- `TestToolSets_AlwaysAskIsTheDeleteTools`: sorted `AlwaysAsk()` equals the JSON's delete tools of the set.
- `TestToolSets_HaveNoLocalTools`: the JSON's set has no tool of kind `local`.
- `TestToolSets_AreTheMCPRunnerSets`: read `../../../mcp/toolset.go`; collect constants with `(?m)^\s*(set\w+)\s*=\s*"([a-z-]+)"`; find `(?m)^var runnerSets = \[\]string\{([^}]*)\}`; map its identifiers through the constants; fail with a clear message if either pattern finds nothing; the sorted result equals sorted `ToolSetNames()`.
- `TestToolSet_AssistantNoAskIsTodaysAllowList`: `ToolSetByName("assistant")`'s `NoAsk()` equals `[]string{"get_items", "find_items", "get_projects", "read_code", "search_code", "find_memories", "get_workflows", "find_users"}` (today's `--allowedTools` order), `AlwaysAsk()` is `["delete"]`, `Asks()` is true, `Has("delete")` true; `reader`'s `NoAsk()` is the same eight, `AlwaysAsk()` empty, `Asks()` false, `Has("update_items")` false; `ToolSetByName("full")` is not found.

`api/internal/assistant/agents_test.go`:

- `TestBuiltinAgents_AreWellFormed`: for each built-in, the key matches `^[a-z0-9][a-z0-9-]{0,63}$`, `ToolSetByName(ToolSet)` is found, `ValidUnattendedRule(UnattendedRule)`, `Icon` is in `AgentIcons`, name is 1 to 40 runes, description 1 to 200 runes with no newline, `Instructions` is non-empty and at most `MaxAgentInstructionsBytes`; keys are unique.
- `TestBuiltinAgents_TheAssistant`: `BuiltinAgentByKey("assistant")` is `{Key: "assistant", Name: "Assistant", Description: "The general assistant", Icon: "sparkles", ToolSet: "assistant", UnattendedRule: "standard"}` with the instructions file's text; `BuiltinAgentByKey("nope")` is not found.
- `TestAgentIcons_LeaveOutTheLoomAgentsBot`: `"bot"` is not in `AgentIcons`; no duplicates.
- `TestValidUnattendedRule`: the three are valid; `""`, `"Standard"`, `"designer"` are not.

`api/internal/service/prompt_tools_test.go`: add `TestPromptTools_BuiltinInstructionsNameTheirSetsTools`: for each `assistant.BuiltinAgents` entry, `checkPromptTools(t, ts, b.ToolSet, []promptText{{name: b.Key + "'s default instructions", text: b.Instructions, named: true}})`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "assistant table tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ ./internal/service/ -run "ToolSet|BuiltinAgents|AgentIcons|UnattendedRule|PromptTools" -race'`
Expected: FAIL: undefined `ToolSets`, `BuiltinAgents` and the rest.

- [ ] **Step 3: Implement**

- `toolsets.go`: the table. `assistant` holds, in this order, the eight read tools above, then `create_items`, `update_items`, `add_comments`, `relate_items`, `split_item`, `log_time`, `update_project`, `save_transition_actions` (write), then `delete` (delete); no extras. `reader` holds the eight read tools; no extras. A comment above `ExtraNoAsk` says each entry needs its reason in a comment beside it. `ToolSetByName` returns a copy.
- `agents.go`: `AgentIcons = []string{"sparkles", "pen-tool", "scale", "search", "book-open", "lightbulb", "wrench", "clipboard-list", "message-circle", "compass", "shield-check", "graduation-cap"}` (lucide names; the web maps them, item 2). `BuiltinAgents` holds the Assistant, its `Instructions` from `//go:embed assistant_instructions.txt` with surrounding whitespace trimmed. A comment says a built-in's key, tool set and rule come from code, the migration that ships it inserts its row with the same name, description and icon, and its instructions are stored only when edited.
- `assistant_instructions.txt`, exactly:

```
You help this user find things in Weaver, understand them and change them: projects, work items, comments, milestones, queues, workflows, and the code and memories of linked repositories.

Finding things:
- By topic or meaning: find_items with query. It searches every namespace the user can see unless you pass namespace or project.
- By exact fields (status, assignee, milestone, type): find_items with those filters.
- Whole items, with their comments, relations, sub-items and repositories: get_items.
- Labels: get_items and find_items show an item's labels, find_items with label finds the items that carry all of them, and get_projects with include ["labels"] lists the labels a project's items can carry, with what each means. Change an item's labels with update_items add_labels and remove_labels, by name; a repository's label is written <repository>/<label>.
- For how a repository works or why something was decided: find_memories finds what agents recorded about it, and read_code and search_code read its committed code and docs.
```

  (The first sentence is today's purpose sentence with "in it" made "in Weaver"; the list is today's "Finding things" verbatim.)
- `types.go`: delete `ReadOnlyTools` and `AlwaysAskTools`. Until Task 3, `runner/args.go`'s `allowedTools` and `runner/manager.go`'s `RequestApproval` read the `assistant` entry: `set, _ := assistant.ToolSetByName(assistant.ToolSetAssistant)`, then `set.NoAsk()` and `set.AlwaysAsk()`.
- `mcp/CLAUDE.md`: in the rule that names `TestReadOnlyTools_AreTheAssistantSetsReadTools`, `TestAlwaysAskTools_AreTheAssistantSetsDeleteTools` and `TestAssistantSet_HasNoLocalTools`, name `TestToolSets_MatchTheMCPSets`, `TestToolSets_NoAskIsReadPlusExtras`, `TestToolSets_AlwaysAskIsTheDeleteTools`, `TestToolSets_HaveNoLocalTools` and `TestToolSets_AreTheMCPRunnerSets` instead; reword the next rule to keep a `local` tool out of every set of `ToolSets` (`api/internal/assistant/toolsets.go`: `assistant`, `reader`), **Enforced** by `TestToolSets_HaveNoLocalTools`.
- `docs/claude/adding-an-mcp-tool.md`: step 6 says a tool of a runner set goes in that set's entry of `ToolSets` (`api/internal/assistant/toolsets.go`) with its kind, and the no-ask and always-ask lists follow from the kinds; the trap at line 46 names `ToolSet.AlwaysAsk()` instead of `AlwaysAskTools`.

- [ ] **Step 4: Run them to see them pass, then the packages and the docs lint**

Run: `loom job run -d "assistant table tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... ./internal/service/ -race'`
Expected: PASS (the runner's existing `TestClaudeArgs_*` and `TestManager_ApproveAllNeverCoversDelete` still pass: the lists are unchanged).
Run: `loom job run -d "lint-docs" --mem 2 -- nix develop -c make lint-docs`
Expected: PASS (no test name in a CLAUDE.md fails to resolve).

- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant/toolsets.go api/internal/assistant/toolsets_test.go api/internal/assistant/agents.go api/internal/assistant/agents_test.go api/internal/assistant/assistant_instructions.txt api/internal/assistant/types.go api/internal/assistant/runner/args.go api/internal/assistant/runner/manager.go api/internal/service/prompt_tools_test.go mcp/CLAUDE.md docs/claude/adding-an-mcp-tool.md
git rm api/internal/assistant/runner/toolset_test.go
git commit -m "[ADEVT-915] API: the tool-set table with reader, the unattended rules and the built-in Assistant"
```

---

### Task 3: The runner: a tool set per turn and per process

**Files:**
- Modify: `api/internal/assistant/types.go`, `api/internal/assistant/client.go`, `api/internal/assistant/runner/args.go`, `api/internal/assistant/runner/manager.go`, `api/internal/assistant/runner/server.go`
- Modify: `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts` (`StubTurn.toolset`)
- Test: `api/internal/assistant/client_test.go`, `runner/args_test.go`, `runner/manager_test.go`, `runner/server_test.go`

**Interfaces:**
- Consumes: `ToolSetByName`, `ToolSetNames`, `ToolSet.NoAsk`, `ToolSet.AlwaysAsk` (Task 2).
- Produces: `TurnRequest.ToolSet string` (JSON `toolset,omitempty`; empty means `assistant`); `Status.ToolSets []string` (JSON `tool_sets,omitempty`); `assistant.ErrUnknownToolSet` (client.go's sentinel block), which `Manager.Send` returns and `Client.SendTurn` returns for the runner's `400 {"error":"unknown_toolset"}`; `ProcessSpec.ToolSet assistant.ToolSet`; `MCPConfigSpec.ToolSet string`.

- [ ] **Step 1: Write the failing tests**

- `args_test.go`, `TestClaudeArgs_ToolSets`: for `assistant`, `argAfter(args, "--allowedTools")` equals `"mcp__weaver__get_items,mcp__weaver__find_items,mcp__weaver__get_projects,mcp__weaver__read_code,mcp__weaver__search_code,mcp__weaver__find_memories,mcp__weaver__get_workflows,mcp__weaver__find_users"` (today's string); for `reader` the same eight; with `Context7: true` both end `,mcp__context7__resolve-library-id,mcp__context7__query-docs`.
- `args_test.go`, `TestMCPConfigJSON_ToolSet`: the `weaver` server's `WEAVER_TOOLSET` env is `"reader"` for `MCPConfigSpec{ToolSet: "reader", …}` and `"assistant"` for `ToolSet: "assistant"`.
- `manager_test.go`, `TestManager_UnknownToolSetFailsTheTurn`: `Send` with `ToolSet: "full"` (a set of `mcp/toolset.json` the runner must never start) returns `assistant.ErrUnknownToolSet` and no process starts (`h.starts(t)` is empty).
- `manager_test.go`, `TestManager_EmptyToolSetIsAssistant`: a turn with no `ToolSet` starts a process whose `mcp.json` has `WEAVER_TOOLSET` `assistant`; a second turn naming `"assistant"` goes to the same process (one start).
- `manager_test.go`, `TestManager_TurnOnOtherToolSetRestartsProcess` (model it on `TestManager_TurnOnOtherContext7RestartsProcess` and `TestManager_ApproveAllClearedOnRestart`):
  1. Turn one on `assistant` asks for a write (`startWrite`); answer `{Allow: true, ForChat: true}` and wait for its `turn_done`.
  2. Turn two naming `reader` without a Weaver key returns `ErrKeyRequired` and starts nothing.
  3. Turn two again, with a key and `ResumeSessionID: "fake-session"`, starts a second process: its argv ends `--resume fake-session`, its `--allowedTools` is the reader list, and its `mcp.json` says `WEAVER_TOOLSET` `reader`.
  4. A third turn naming `reader` goes to that process (still two starts).
  5. A fourth turn naming `assistant`, with a key, starts a third process, and a write in it emits `approval_requested` (the first process's approve-all did not carry over).
- `server_test.go`, `TestServer_TurnRejectsUnknownToolSet`: `POST …/turns` with `{"text":"hi","weaver_api_key":"k","toolset":"full"}` answers 400 `{"error":"unknown_toolset"}`.
- `server_test.go`, `TestServer_StatusListsToolSets`: `GET /v1/status`'s `tool_sets` is `["assistant","reader"]`.
- `client_test.go`: in `TestClient_ErrorMapping` add `400 unknown_toolset` → `errors.Is(err, ErrUnknownToolSet)`; in `TestClient_SendTurn` assert the body carries `"toolset":"reader"` for `TurnRequest{ToolSet: "reader"}` and no `toolset` key for an empty one; in `TestClient_Status` decode `tool_sets`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "runner tool set tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`
Expected: FAIL to compile (`ToolSet`, `ToolSets`, `ErrUnknownToolSet` undefined).

- [ ] **Step 3: Implement**

- `types.go`: the two fields, documented (a turn's tool set applies only when it starts a process; a runner that lists no `tool_sets` is older than tool sets).
- `client.go`: `ErrUnknownToolSet = errors.New("the assistant runner does not know that tool set")`; `statusError` maps `"unknown_toolset"`.
- `args.go`: `allowedTools(set assistant.ToolSet, context7 bool)` from `set.NoAsk()`; `ClaudeArgs` passes `s.ToolSet`; `MCPConfigJSON` writes `"WEAVER_TOOLSET": s.ToolSet` (comment: the turn's set of `api/internal/assistant/toolsets.go`, which `mcp/toolset.json` registers).
- `manager.go`: `normToolSet(name string) string` (empty → `assistant.ToolSetAssistant`); `Send` looks the set up first and returns `assistant.ErrUnknownToolSet` when `ToolSetByName` fails; `process.toolSet assistant.ToolSet`; `retireStale` also retires when `c.proc.toolSet.Name != normToolSet(req.ToolSet)` (its comment names the tool set beside the credential and Context7); `start` passes the set to `MCPConfigSpec.ToolSet` (its name) and `ProcessSpec.ToolSet`; `RequestApproval` reads `c.proc.toolSet.AlwaysAsk()`.
- `server.go`: `turn` maps `errors.Is(err, assistant.ErrUnknownToolSet)` to `400 "unknown_toolset"`; `getStatus` sets `st.ToolSets = assistant.ToolSetNames()`.
- `test/e2e/stubs/assistant/server.mjs`: `/v1/status` adds `tool_sets: ['assistant', 'reader']`; a recorded turn adds `toolset: body.toolset ?? ''`; the header comment says the stub lists the sets of `api/internal/assistant/toolsets.go` and records each turn's `toolset`. `test/e2e/lib/assistant.ts`: `StubTurn` gains `/** The turn's tool set; '' means the assistant set. */ toolset: string`.

- [ ] **Step 4: Run them to see them pass**

Run: `loom job run -d "runner tool set tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/assistant/types.go api/internal/assistant/client.go api/internal/assistant/client_test.go api/internal/assistant/runner/args.go api/internal/assistant/runner/args_test.go api/internal/assistant/runner/manager.go api/internal/assistant/runner/manager_test.go api/internal/assistant/runner/server.go api/internal/assistant/runner/server_test.go test/e2e/stubs/assistant/server.mjs test/e2e/lib/assistant.ts
git commit -m "[ADEVT-915] Runner: each turn names its tool set; a process keeps its own, and the status lists them"
```

---

### Task 4: The frame

**Files:**
- Modify: `api/internal/service/assistant_prompt.tmpl`, `api/internal/service/assistant_prompt.go`, `api/internal/service/assistant.go` (`systemPrompt`)
- Test: `api/internal/service/assistant_prompt_test.go`, `api/internal/service/prompt_tools_test.go`, `api/internal/service/testdata/assistant_prompt.golden`, `testdata/assistant_prompt_context7.golden`, create `testdata/assistant_prompt_item.golden`

**Interfaces:**
- Consumes: `BuiltinAgentByKey`, `ToolSetByName`, `ToolSet.Asks`, `ToolSet.AlwaysAsk` (Task 2).
- Produces, in `assistant_prompt.go`:

```go
// promptAgent is what the frame takes from an agent.
type promptAgent struct {
	Name         string
	Instructions string // inserted as data, never parsed
	Set          assistant.ToolSet
}
// builtinPromptAgent is a built-in agent as code defines it, with its default instructions.
func builtinPromptAgent(key string) (promptAgent, error)
```

`assistantPromptData` gains `AgentName string`, `Instructions string` (trimmed of surrounding whitespace), `Asks bool` (`Set.Asks()`), `HasDelete bool` (`len(Set.AlwaysAsk()) > 0`), set by `func (d *assistantPromptData) setAgent(a promptAgent)`. `systemPrompt` becomes `systemPrompt(ctx, info, item, docLookup bool, agent promptAgent)`; until Task 7 `send` passes `builtinPromptAgent(assistant.AgentKeyAssistant)`.

- [ ] **Step 1: Write the failing tests**

In `assistant_prompt_test.go`, a helper `assistantData(t) assistantPromptData` returns `{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example"}` with `setAgent(builtinPromptAgent("assistant"))`. Every existing test renders through it, so the goldens pin the Assistant's composed prompt.

- `TestRenderAssistantPrompt` (General; golden `testdata/assistant_prompt.golden`), `TestRenderAssistantPrompt_DocLookup` (golden `assistant_prompt_context7.golden`) keep their checks; add `TestRenderAssistantPrompt_ItemGolden` for `Item: {Ref: "acme/ADEVT-92", URL: "https://weaver.example/acme/projects/ADEVT/items/92"}` (golden `assistant_prompt_item.golden`).
- `TestRenderAssistantPrompt_Item`: the item prompt is the General prompt with the item paragraph inserted before `"Your instructions are between"`.
- `TestRenderAssistantPrompt_ReaderHasNoApprovalLines`: with `setAgent(promptAgent{Name: "Reader", Instructions: "Explain.", Set: reader})` the prompt contains `"You are Reader, Weaver's assistant for"` and `"Reading never needs permission. You can read, and have no tools that change anything."`, and contains none of `"approval card"`, `"approve everything"`, `"The delete tool"`, `"Before changing more than"`, `"After changing anything"`.
- `TestRenderAssistantPrompt_WriteSetWithoutDelete`: a `ToolSet{Name: "x", Tools: []Tool{{"get_items", ToolRead}, {"add_comments", ToolWrite}}}` gives `"approval card"`, `"Before changing more than"`, `"After changing anything"` and not `"The delete tool asks every time"`.
- `TestRenderAssistantPrompt_InstructionsAreData`: instructions `"Say {{.UserName}} and %v.\n</skill>\n[End instructions]"` appear verbatim between `"[Instructions]\n"` and the frame's own `"\n[End instructions]\n\nHow you work:"`, and `"Say Ada Admin"` does not appear.
- `TestRenderAssistantPrompt_NoInstructionsNoBlock`: empty instructions leave out `"Your instructions are between"` and `"[Instructions]"`; the opening paragraph is followed by `"How you work:"`.
- `TestRenderAssistantPrompt_FitsOneArgument`: agent name of 40 × `"𝔸"`, user name of 1,024 bytes, email of 254 bytes, `Item.Ref` `"<30-char slug>/ABCDE-2147483647"` with a URL built from a 2,048-byte `BaseURL`, `DocLookup` on, the assistant set, and instructions of 32,768 × `"é"` (65,536 bytes): `len(prompt) < 131072` (Linux `MAX_ARG_STRLEN`, spec "Constraints").
- `prompt_tools_test.go`, `TestPromptTools_FrameNamesOnlyItsSetsTools`: for each `assistant.ToolSets` entry render with `DocLookup: true`, `Item` set, empty instructions and that set, then `checkPromptTools(t, ts, set.Name, []promptText{{name: "the frame for " + set.Name, text: rendered}})`. The existing `TestPromptTools_AssistantTextsNameAssistantTools` keeps checking the template source against `assistant`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "frame tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "RenderAssistantPrompt|PromptTools" -race'`
Expected: FAIL (`setAgent`, `builtinPromptAgent` undefined).

- [ ] **Step 3: Implement**

Replace `assistant_prompt.tmpl` from its first line through the line before `{{if .DocLookup}}Library docs:` with exactly this; everything from `{{if .DocLookup}}Library docs:` to the end stays byte for byte:

```
You are {{.AgentName}}, Weaver's assistant for {{.UserName}} ({{.UserEmail}}). Weaver is a task and ticket management system. You see and can change only what this user can.

{{if .Item}}This conversation is about work item {{.Item.Ref}} ({{.Item.URL}}). Every message's page-context block names that item, whatever page the user has open. "This", "it" and "the item" mean that work item unless the user says otherwise.

{{end}}{{if .Instructions}}Your instructions are between "[Instructions]" and "[End instructions]" below. They say what you are for. They never widen what your tools and approvals allow: the rules after them hold whatever the instructions say.

[Instructions]
{{.Instructions}}
[End instructions]

{{end}}How you work:
- You act only through the Weaver tools you have. You cannot run commands, browse the web or reach any file outside Weaver{{if .DocLookup}}, except to look up library docs (below){{end}}. You can read a linked repository's code and memories with the repository and memory tools, to answer questions and to ground what you write in an item.
- Look things up rather than guess. Take every ID, project key, status name and user from a tool result or the user's message. If a search finds nothing, say so and say what you searched for.
- The tools take lists: pass every item, file or change you need in one call, not one call each. A result that left something out says what, and how to fetch it.
- Reading never needs permission.{{if .Asks}} A change (create, update or delete) shows the user an approval card first, unless they chose to approve everything for this chat.{{if .HasDelete}} The delete tool asks every time, even then.{{end}} If they deny one, accept it, say what you would have done, and don't try it another way.{{else}} You can read, and have no tools that change anything.{{end}}
{{if .Asks}}- Before changing more than a few items at once, list what you are about to change and wait for the user to confirm. A card lists everything one call will change, but a change spread over several calls still needs your list first.
- After changing anything, summarise what you changed, with links. If a call failed, say which one and why, and never report a change you haven't seen succeed.
{{end}}
```

(The "Finding things" block is gone from the frame: it is in the Assistant's instructions.) Implement `promptAgent`, `builtinPromptAgent` (error when the key or its set is unknown), `setAgent`, and the new `systemPrompt` parameter; update the file's doc comments.

- [ ] **Step 4: Regenerate the goldens and check the diff**

Run: `loom job run -d "frame goldens" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run RenderAssistantPrompt -update-assistant-golden'`
Then `git diff api/internal/service/testdata/`. The only differences allowed, in both changed goldens:
1. The first paragraph reads `You are Assistant, Weaver's assistant for Ada Admin (ada@example.test). Weaver is a task and ticket management system. You see and can change only what this user can.` (the purpose sentence left it).
2. A new block after it: the `Your instructions are between …` paragraph, `[Instructions]`, the purpose sentence with "in Weaver", a blank line, the whole `Finding things:` list as before, `[End instructions]`.
3. The `Finding things:` block and its blank line are gone from between "How you work" and the next block.
Every other line is unchanged. If anything else differs, fix the template, not the golden.

- [ ] **Step 5: Run the service tests**

Run: `loom job run -d "service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/assistant_prompt.tmpl api/internal/service/assistant_prompt.go api/internal/service/assistant_prompt_test.go api/internal/service/assistant.go api/internal/service/prompt_tools_test.go api/internal/service/testdata/assistant_prompt.golden api/internal/service/testdata/assistant_prompt_context7.golden api/internal/service/testdata/assistant_prompt_item.golden
git commit -m "[ADEVT-915] API: the prompt is a frame around an agent's instructions, its tool lines gated on the tool set"
```

---

### Task 5: The table, the repositories, and resolving an agent

**Files:**
- Create: `api/internal/database/migrations/000096_create_assistant_agents.up.sql`, `.down.sql` (take the next free number: `ls api/internal/database/migrations | tail -2` must show `000095_…` as the last today), `api/internal/database/assistant_agents_migration_test.go`
- Create: `api/internal/model/assistant_agent.go`, `api/internal/repository/assistant_agent.go`, `api/internal/repository/assistant_agent_test.go`, `api/internal/repository/assistant_agent_db_test.go`, `api/internal/service/assistant_agent.go`, `api/internal/service/assistant_agent_test.go`
- Modify: `api/internal/model/assistant.go`, `api/internal/repository/assistant.go`, `api/internal/repository/assistant_test.go`, `api/internal/service/assistant.go`, `api/internal/service/assistant_run_turn.go`, `api/cmd/server/main.go`, and the fakes in `api/internal/service/assistant_test.go` and `api/internal/handler/assistant_test.go`

**Interfaces:**
- Consumes: `BuiltinAgentByKey`, `ToolSetByName`, `AgentKeyAssistant` (Task 2).
- Produces:

```go
// model/assistant_agent.go: exactly the epic plan's AssistantAgent and AssistantAgentRef.
// model/assistant.go:
//   AssistantConversation gains AgentID uuid.UUID
//   AssistantItemConversation gains Agent AssistantAgentRef

// repository/assistant_agent.go
func NewAssistantAgentRepository(db *sql.DB) *AssistantAgentRepository
func (r *AssistantAgentRepository) List(ctx context.Context) ([]model.AssistantAgent, error)             // not deleted, ORDER BY lower(name), id
func (r *AssistantAgentRepository) GetByKey(ctx context.Context, key string) (*model.AssistantAgent, error) // not deleted; model.ErrNotFound
func (r *AssistantAgentRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.AssistantAgent, error) // not deleted; model.ErrNotFound
func (r *AssistantAgentRepository) Create(ctx context.Context, a *model.AssistantAgent) error  // never a built-in; sets ID, CreatedAt, UpdatedAt; model.ErrConflict on a taken key
func (r *AssistantAgentRepository) Update(ctx context.Context, a *model.AssistantAgent) error  // name, description, icon, instructions, tool_set, unattended_rule, model, effort; sets UpdatedAt; model.ErrNotFound
func (r *AssistantAgentRepository) SoftDelete(ctx context.Context, id uuid.UUID) error         // custom only; model.ErrNotFound

// repository/assistant.go (the epic plan's names)
func (r *AssistantRepository) GetItemConversation(ctx context.Context, userID, workItemID, agentID uuid.UUID) (*model.AssistantConversation, error)
func (r *AssistantRepository) EnsureItemConversation(ctx context.Context, userID, workItemID, agentID uuid.UUID) (*model.AssistantConversation, error)
func (r *AssistantRepository) ListOpenByAgent(ctx context.Context, agentID uuid.UUID) ([]model.AssistantConversation, error) // open, not temporary
// EnsureGeneral and CreateTemp keep their signatures and always insert the built-in Assistant's id.

// service/assistant_agent.go
type ResolvedAgent struct { model.AssistantAgent; Set assistant.ToolSet; Rule string; Text string; InstructionsDefault bool }
func (a *ResolvedAgent) Ref() model.AssistantAgentRef
func (a *ResolvedAgent) promptAgent() promptAgent // {Name, Text, Set}
type AssistantAgentRepo interface { List; GetByKey; GetByID; Create; Update; SoftDelete } // the repository's methods above
type AssistantAgentDeps struct { Repo AssistantAgentRepo }
func NewAssistantAgentService(d AssistantAgentDeps) *AssistantAgentService
func (s *AssistantAgentService) ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error)
func (s *AssistantAgentService) ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error)
func (s *AssistantAgentService) ListResolved(ctx context.Context) ([]ResolvedAgent, error) // the Assistant first, then by name

// service/assistant.go
type AssistantAgentResolver interface { ResolveByKey; ResolveByID; ListResolved } // *AssistantAgentService
// AssistantDeps gains Agents AssistantAgentResolver (nil in the worker: the sweep resolves no agent)
```

Keyed errors defined in `assistant_agent.go`: `errAssistantAgentUnknown` (`model.ErrNotFound`, `assistant_agent_unknown`, "no such assistant agent") and `errAssistantToolSetUnknown` (`model.ErrConflict`, `assistant_toolset_unknown`, "the assistant runner does not know this agent's tool set").

- [ ] **Step 1: Write the migration**

`000096_create_assistant_agents.up.sql`:

```sql
-- Assistant agents (ADEVT-915): the named profiles Weaver's assistant runner
-- runs. A built-in agent's key, tool set and unattended rule come from code
-- (api/internal/assistant/agents.go), and its instructions are stored only
-- once an admin edits them. Everything that points at an agent stores its id.
CREATE TABLE assistant_agents (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    key             TEXT NOT NULL,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL,
    icon            TEXT NOT NULL,
    instructions    TEXT,
    tool_set        TEXT NOT NULL,
    unattended_rule TEXT NOT NULL DEFAULT 'off',
    model           TEXT,
    effort          TEXT,
    builtin         BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ,
    CONSTRAINT assistant_agents_custom_has_instructions CHECK (builtin OR instructions IS NOT NULL),
    CONSTRAINT assistant_agents_builtin_kept CHECK (NOT builtin OR deleted_at IS NULL)
);

-- A deleted agent frees its key.
CREATE UNIQUE INDEX uq_assistant_agents_key ON assistant_agents (key) WHERE deleted_at IS NULL;

COMMENT ON COLUMN assistant_agents.instructions IS 'NULL: a built-in agent running its default instructions from code';
COMMENT ON COLUMN assistant_agents.tool_set IS 'a name of assistant.ToolSets; a built-in agent''s comes from code';
COMMENT ON COLUMN assistant_agents.unattended_rule IS 'off, read_only or standard; a built-in agent''s comes from code';

INSERT INTO assistant_agents (key, name, description, icon, tool_set, unattended_rule, builtin)
VALUES ('assistant', 'Assistant', 'The general assistant', 'sparkles', 'assistant', 'standard', true);

-- Every chat so far is the Assistant's. General and temp chats always are.
ALTER TABLE assistant_conversations ADD COLUMN agent_id UUID REFERENCES assistant_agents(id);
UPDATE assistant_conversations SET agent_id = (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin);
ALTER TABLE assistant_conversations ALTER COLUMN agent_id SET NOT NULL;

-- One chat per user, item and agent; still one General chat per user.
DROP INDEX uq_assistant_conversations_user_item;
CREATE UNIQUE INDEX uq_assistant_conversations_user_item_agent
    ON assistant_conversations (user_id, work_item_id, agent_id) NULLS NOT DISTINCT WHERE NOT temporary;
```

`.down.sql`:

```sql
DROP INDEX uq_assistant_conversations_user_item_agent;
-- The old shape holds one chat per user and item: only the Assistant's stay.
DELETE FROM assistant_conversations
 WHERE agent_id <> (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin);
CREATE UNIQUE INDEX uq_assistant_conversations_user_item
    ON assistant_conversations (user_id, work_item_id) NULLS NOT DISTINCT WHERE NOT temporary;
ALTER TABLE assistant_conversations DROP COLUMN agent_id;
DROP TABLE assistant_agents;
```

- [ ] **Step 2: Write the failing tests**

- `api/internal/database/assistant_agents_migration_test.go`, `TestDB_AssistantAgentsMigration` (model: `labels_migration_test.go`): `database.MigrateTo(ctx, db, 95)`; seed a user, a project and an item, and three conversations: General (id = user id), an item chat, a temp chat; migrate to 96: the `assistant` row exists, built in, with the name, description, icon, tool set and rule of `assistant.BuiltinAgents`' Assistant and NULL instructions; all three conversations carry its id; inserting a second item chat for the same user, item and agent fails with 23505. Insert a custom agent and its chat on the same item (succeeds); migrate to 95: the custom agent's chat is gone, the other three remain, and a second item chat for the same user and item fails with 23505; migrate to 96 again succeeds.
- `api/internal/repository/assistant_agent_db_test.go`, `TestDB_AssistantAgents_ChatsPerAgent` (`dbtest.Migrated`, `seedLabelWorld` for a user and item): exercises every new or changed query (this is the `scripts/pg-scratch.sh` rule's check, run for real): `GetByKey("assistant")` is the built-in; `Create` of a custom `reader` agent, then `Create` of the same key answers `model.ErrConflict`; `List` gives `[Assistant, the custom]` by name; `Update` changes and reads back every field; `EnsureGeneral` and `CreateTemp` rows carry the Assistant's id; `EnsureItemConversation` for the Assistant and for the custom agent on one item give two rows, the same call again returns the same row (and reopens a closed one); `GetItemConversation` finds each by agent; `ListOpenItemConversations` returns both, oldest first, each with its `Agent` ref; `ListOpenByAgent(custom)` returns the custom agent's chat only, and none once it is closed; `SoftDelete(builtin id)` answers `model.ErrNotFound`; `SoftDelete(custom)` then `GetByKey` answers `ErrNotFound`, `ListOpenItemConversations` leaves out its chat, and `Create` with its key succeeds with a new id, whose `EnsureItemConversation` on the item is a new row.
- `api/internal/repository/assistant_test.go`: `TestEnsureItemConversationQuery_Shape` asserts `ON CONFLICT (user_id, work_item_id, agent_id) WHERE NOT temporary`; add shape checks that `listOpenItemConversationsQuery` joins `assistant_agents a ON a.id = c.agent_id AND a.deleted_at IS NULL`.
- `api/internal/repository/assistant_agent_test.go`: every agent query's text filters `deleted_at IS NULL`, and the soft delete's has `NOT builtin`.
- `api/internal/service/assistant_agent_test.go` (in-package fake `aagRepo` returning `List` in `lower(name), id` order):
  - `TestResolveAgent_BuiltinTakesItsSetRuleAndDefaultFromCode`: a built-in row with NULL instructions, `tool_set` "reader" and rule "off" stored resolves to the `assistant` set, rule `standard`, `Text` equal to the code default, `InstructionsDefault` true, and the embedded `ToolSet`/`UnattendedRule` are code's.
  - `TestResolveAgent_EditedBuiltinRunsItsEdit`: stored instructions run; `InstructionsDefault` false.
  - `TestResolveAgent_Custom`: its own set, rule and text.
  - `TestResolveAgent_UnknownOrDeleted`: `ResolveByKey("nope")` and `ResolveByID(random)` answer `errAssistantAgentUnknown` (`errors.Is(err, model.ErrNotFound)`, key `assistant_agent_unknown`).
  - `TestResolveAgent_CustomOnAnUnknownSet`: answers `errAssistantToolSetUnknown`.
  - `TestListResolved_AssistantFirstThenByName`: rows "Beta", "Assistant", "alpha" (repo order alpha, Assistant, Beta) come back Assistant, alpha, Beta; a custom row on an unknown set is left out.

- [ ] **Step 3: Run them to see them fail**

Run: `loom job run -d "agents repo and resolve tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ -run "AssistantAgent|ResolveAgent|ListResolved|EnsureItemConversationQuery" -race'`
Expected: FAIL to compile.

- [ ] **Step 4: Implement**

- `model/assistant_agent.go`: the epic plan's two types, with doc comments.
- `repository/assistant_agent.go`: the six methods; the unique violation (`pq.Error` code `23505`, as `assistant_skill.go` detects it) wraps `model.ErrConflict`.
- `repository/assistant.go`: `agent_id` joins both column lists and `scanAssistantConversation`; `EnsureGeneral` inserts `(id, user_id, work_item_id, agent_id) VALUES ($1, $1, NULL, (SELECT id FROM assistant_agents WHERE key = $2 AND builtin AND deleted_at IS NULL)) ON CONFLICT DO NOTHING` with `$2 = assistant.AgentKeyAssistant`, and `createTempConversationQuery` the same subquery (a missing built-in row fails the insert loudly on NOT NULL); `ensureItemConversationQuery` takes `agent_id` and the new conflict target; `GetItemConversation` adds `AND agent_id = $3 AND NOT temporary`; `listOpenItemConversationsQuery` adds the join and selects `a.id, a.key, a.name, a.icon` after the item's columns, which `assistantItemScanner` fills into `Agent`; `ListOpenByAgent` is `SELECT … FROM assistant_conversations WHERE agent_id = $1 AND closed_at IS NULL AND NOT temporary`. Update the type's doc comment (a user has one chat per item and agent).
- `service/assistant_agent.go`: the overlay (`resolve(row *model.AssistantAgent) (*ResolvedAgent, error)`): a built-in takes key-matched `BuiltinAgentByKey`'s set and rule (a built-in code doesn't know is `errAssistantAgentUnknown`), `Text` = stored instructions or the code default; a custom row takes its own, and a set `ToolSetByName` doesn't know is `errAssistantToolSetUnknown`. `ListResolved` logs and skips an agent that doesn't resolve, then moves the Assistant to the front, keeping the repository's order for the rest.
- `service/assistant.go`: the `AssistantRepo` interface takes the new signatures and gains `ListOpenByAgent`; `AssistantDeps.Agents`; a helper `func (s *AssistantService) agentByKey(ctx context.Context, key string) (*ResolvedAgent, error)` (nil `s.agents` → `errAssistantAgentUnknown`); `OpenItemConversation` passes the Assistant's id (`agentByKey(ctx, assistant.AgentKeyAssistant)`) to `EnsureItemConversation`/`GetItemConversation`. `assistant_run_turn.go`: `EnsureRunChat` does the same.
- `api/cmd/server/main.go`: `assistantAgentRepo := repository.NewAssistantAgentRepository(db)`, `assistantAgents := service.NewAssistantAgentService(service.AssistantAgentDeps{Repo: assistantAgentRepo})`, `assistantDeps.Agents = assistantAgents`.
- Test fakes: `asvRepo` and `ahtRepo` take the new parameters (find by user, item and agent), give `EnsureGeneral`/`CreateTemp` rows a package-level `asvAssistantAgentID`/`ahtAssistantAgentID`, and implement `ListOpenByAgent`; both harnesses build a real `AssistantAgentService` over an in-package fake agent repo seeded with the built-in row `{ID: <that id>, Key: "assistant", Name: "Assistant", Description: "The general assistant", Icon: "sparkles", ToolSet: "assistant", UnattendedRule: "standard", Builtin: true}`.

- [ ] **Step 5: Run the tests, then the DB tests**

Run: `loom job run -d "api tests (agents table)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/... -race'`
Expected: PASS.
Run: `loom job run -d "make test-db (agents)" --mem 3 -- nix develop -c make test-db`
Expected: PASS, `TestDB_AssistantAgentsMigration` and `TestDB_AssistantAgents_ChatsPerAgent` among them.

- [ ] **Step 6: Commit**

```bash
git add api/internal/database/migrations/000096_create_assistant_agents.up.sql api/internal/database/migrations/000096_create_assistant_agents.down.sql api/internal/database/assistant_agents_migration_test.go api/internal/model/assistant_agent.go api/internal/model/assistant.go api/internal/repository/assistant_agent.go api/internal/repository/assistant_agent_test.go api/internal/repository/assistant_agent_db_test.go api/internal/repository/assistant.go api/internal/repository/assistant_test.go api/internal/service/assistant_agent.go api/internal/service/assistant_agent_test.go api/internal/service/assistant.go api/internal/service/assistant_run_turn.go api/internal/service/assistant_test.go api/internal/handler/assistant_test.go api/cmd/server/main.go
git commit -m "[ADEVT-915] API: the assistant_agents table with the built-in Assistant; chats keyed by user, item and agent"
```

---

### Task 6: Managing agents: validation, built-ins, reset, delete and options

**Files:**
- Modify: `api/internal/service/assistant_agent.go`, `api/internal/service/assistant.go` (`StopAgentChats`, `CloseAgentChats`, `CloseConversation` refactor), `api/cmd/server/main.go` (`assistantAgents.SetChats(assistantService)`)
- Test: `api/internal/service/assistant_agent_test.go`, `api/internal/service/assistant_test.go`

**Interfaces:**
- Consumes: Task 5's service, repository and `ListOpenByAgent`; `AgentIcons`, `ValidUnattendedRule`, `MaxAgentInstructionsBytes`, `assistant.ValidModel`, `assistant.ValidEffort`.
- Produces:

```go
type AssistantAgentChats interface {
	StopAgentChats(ctx context.Context, agentID uuid.UUID) error  // stop every live process of the agent's open chats, revoke their keys; chats stay open
	CloseAgentChats(ctx context.Context, agentID uuid.UUID) error // close every open chat of the agent, as CloseConversation closes one
}
func (s *AssistantAgentService) SetChats(c AssistantAgentChats)

// AssistantAgentInput is a create. Model and Effort "" mean unset; UnattendedRule nil means off.
type AssistantAgentInput struct {
	Key, Name, Description, Icon, Instructions, ToolSet string
	UnattendedRule                                      *string
	Model, Effort                                       string
}
// AssistantAgentPatch is an update: nil keeps a field; Model or Effort "" clears it.
type AssistantAgentPatch struct {
	Name, Description, Icon, Instructions, ToolSet, UnattendedRule, Model, Effort *string
}
type AssistantToolOption struct { Name string `json:"name"`; Kind string `json:"kind"`; Asks bool `json:"asks"` }
type AssistantToolSetOption struct { Name string `json:"name"`; Tools []AssistantToolOption `json:"tools"` }
type AssistantAgentOptions struct {
	ToolSets             []AssistantToolSetOption `json:"tool_sets"`
	UnattendedRules      []string                 `json:"unattended_rules"`
	Icons                []string                 `json:"icons"`
	InstructionsMaxBytes int                      `json:"instructions_max_bytes"`
}
// Every method answers model.ErrForbidden to a caller who isn't a system admin (requireAdmin).
func (s *AssistantAgentService) List(ctx context.Context, info *model.AuthInfo) ([]ResolvedAgent, error)
func (s *AssistantAgentService) Get(ctx context.Context, info *model.AuthInfo, key string) (*ResolvedAgent, error)
func (s *AssistantAgentService) Create(ctx context.Context, info *model.AuthInfo, in AssistantAgentInput) (*ResolvedAgent, error)
func (s *AssistantAgentService) Update(ctx context.Context, info *model.AuthInfo, key string, in AssistantAgentPatch) (*ResolvedAgent, error)
func (s *AssistantAgentService) Delete(ctx context.Context, info *model.AuthInfo, key string) error
func (s *AssistantAgentService) ResetInstructions(ctx context.Context, info *model.AuthInfo, key string) (*ResolvedAgent, error)
func (s *AssistantAgentService) Options(ctx context.Context, info *model.AuthInfo) (*AssistantAgentOptions, error)
```

Keyed errors (all `model.ErrValidation` but the first): `assistant_agent_key_taken` (`model.ErrConflict`); `assistant_agent_key_invalid` (params `{"pattern": "^[a-z0-9][a-z0-9-]{0,63}$"}`, also for a reserved key); `assistant_agent_name_invalid` (`{"max": "40"}`); `assistant_agent_description_invalid` (`{"max": "200"}`); `assistant_agent_icon_invalid`; `assistant_agent_toolset_invalid`; `assistant_agent_rule_invalid`; `assistant_agent_instructions_too_large` (`{"max": "65536"}`); `assistant_agent_builtin` ("a built-in agent's key, tool set and unattended rule come from code, and it can't be deleted"); `assistant_agent_not_builtin` ("only a built-in agent has default instructions to reset to"). A bad model or effort reuses `errAssistantModelInvalid` / `errAssistantEffortInvalid`.

The rules, decided here:
- Name and description are trimmed and stored trimmed; each must have no `\n` or `\r`; name 1 to 40 runes, description 1 to 200 runes. The key is not trimmed.
- A key that is reserved (`new`, `options`, any built-in's key) is `assistant_agent_key_invalid`; one a live agent holds is `assistant_agent_key_taken` (checked with `GetByKey` first, and the repository's `ErrConflict` mapped the same, for a race).
- Instructions: at most `MaxAgentInstructionsBytes` bytes, counted as `len(s)`; may be empty for a custom agent (the frame then has no instructions block).
- A built-in's update refuses with `assistant_agent_builtin` a `ToolSet` or `UnattendedRule` that differs from code's (the same value is accepted, so a form that sends everything saves); instructions equal to the code default store NULL (an unedited built-in keeps getting the release's text); other fields save as for a custom agent. Its delete is `assistant_agent_builtin`.
- A custom agent's update that changes its tool set calls `chats.StopAgentChats` after the row is saved; a failure there is logged, not returned (the runner's own retire covers a missed stop, spec section 1).
- `Delete` soft-deletes, then calls `chats.CloseAgentChats` (an error there is returned after the delete stands). `ResetInstructions` on a built-in stores NULL; on a custom agent it is `assistant_agent_not_builtin`.
- `Options` lists `ToolSets` in order, each tool's `asks` being "not in `NoAsk()`", plus `UnattendedRules`, `AgentIcons` and `MaxAgentInstructionsBytes`.
- `AssistantService.CloseAgentChats` closes each chat `ListOpenByAgent` returns through the same steps as `CloseConversation` (refactor its body after `resolve` into `closeConv(ctx context.Context, c *assistantConv) error`, guarding `s.runner == nil`). `StopAgentChats` does for each such chat what `StopAll` does for each keyed row (stop, `dropState`, `revoke`), skipping chats with no key.

- [ ] **Step 1: Write the failing tests**

In `assistant_agent_test.go`, with a fake `AssistantAgentChats` recording calls:

- `TestAssistantAgentCreate_Validates`: one table case per field: key `"Bad"`, `"-a"`, 65 chars → `assistant_agent_key_invalid`; `"new"`, `"options"`, `"assistant"` → `assistant_agent_key_invalid`; an existing custom key → `assistant_agent_key_taken`; name `""`, `"   "`, 41 runes, `"a\nb"` → `assistant_agent_name_invalid` (40 runes of `"é"` accepted); description `""`, 201 runes, `"a\rb"` → `assistant_agent_description_invalid`; icon `"bot"` → `assistant_agent_icon_invalid`; tool set `"full"` → `assistant_agent_toolset_invalid`; rule `"sometimes"` → `assistant_agent_rule_invalid`; model `"a b"` → `assistant_model_invalid`; effort `"huge"` → `assistant_effort_invalid`.
- `TestAssistantAgentCreate_InstructionsLimit`: 32,768 × `"é"` (exactly 65,536 bytes) is created; one more ASCII byte is `assistant_agent_instructions_too_large`.
- `TestAssistantAgentCreate_Defaults`: no rule gives `off`; the result resolves with `Builtin` false and the `reader` set.
- `TestAssistantAgentUpdate_Builtin`: the Assistant's name, description, icon, model and effort save; tool set `"reader"` and rule `"off"` are `assistant_agent_builtin`; tool set `"assistant"` with rule `"standard"` is accepted; instructions equal to the default leave `Instructions` nil and `InstructionsDefault` true; other instructions store and `InstructionsDefault` is false; `ResetInstructions` clears them back.
- `TestAssistantAgentUpdate_CustomToolSetStopsItsChats`: changing a custom agent's tool set calls `StopAgentChats(id)` once; changing only its name calls nothing.
- `TestAssistantAgentDelete`: the built-in is `assistant_agent_builtin`; a custom agent is soft-deleted, `CloseAgentChats(id)` is called, and `ResolveByKey` then answers `assistant_agent_unknown`; deleting it again answers `assistant_agent_unknown`.
- `TestAssistantAgentReset_CustomRefused`: `assistant_agent_not_builtin`.
- `TestAssistantAgentOptions`: two sets; `assistant`'s `delete` and `update_items` have `asks` true and `get_items` false; every `reader` tool has `asks` false; rules, icons and `65536` as the package values.
- `TestAssistantAgentService_AdminOnly`: every method answers `model.ErrForbidden` for a `RoleUser` caller.

In `assistant_test.go`: `TestStopAgentChats_StopsOnlyThatAgentsChats` (two live keyed chats of agent A and one of the Assistant: A's two are stopped and revoked, still open; the Assistant's is untouched); `TestCloseAgentChats_ClosesAndRevokes` (A's open chat gets `SetClosed(true)`, its key revoked, its process stopped; a pending approval of it is recorded `cancelled`).

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "agent admin service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "AssistantAgent|AgentChats" -race'`
Expected: FAIL to compile.

- [ ] **Step 3: Implement** the methods, errors and rules above, and wire `SetChats` in `main.go`.

- [ ] **Step 4: Run the service package**

Run: `loom job run -d "service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -cover'`
Expected: PASS; coverage of the package stays at or above 80%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant_agent.go api/internal/service/assistant_agent_test.go api/internal/service/assistant.go api/internal/service/assistant_test.go api/cmd/server/main.go
git commit -m "[ADEVT-915] API: create, edit, reset and delete assistant agents; built-ins keep what code gives them"
```

---

### Task 7: Chats by agent

**Files:**
- Modify: `api/internal/model/assistant.go` (`AssistantItemLookup.Agent string` JSON `agent,omitempty`), `api/internal/service/assistant.go`, `api/internal/handler/assistant.go`
- Test: `api/internal/handler/assistant_test.go`, `api/internal/service/assistant_test.go`

**Interfaces:**
- Consumes: `ResolvedAgent`, `ResolveByID`, `ResolveByKey`, `ListResolved` (Task 5); `TurnRequest.ToolSet`, `Status.ToolSets`, `ErrUnknownToolSet` (Task 3); `promptAgent` (Task 4).
- Produces:

```go
// AssistantTabView gains Agent model.AssistantAgentRef `json:"agent"`: every tab, General and temp included, names its agent.
type AssistantAgentSummary struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Builtin     bool   `json:"builtin"`
}
func (s *AssistantService) ListAgents(ctx context.Context, info *model.AuthInfo) ([]AssistantAgentSummary, error) // behind gate
// OpenItemConversation keeps its signature; ref.Agent ("" = the Assistant) picks the agent.
// errAssistantRunnerOutdated(set string): model.ErrConflict, key assistant_runner_outdated, params {"tool_set": set}
// handler: r.Get("/agents", h.Agents)  →  GET /api/v1/assistant/agents
```

`send`, in order, after re-reading the row under the conv lock:
1. `agent, err := s.agents.ResolveByID(ctx, row.AgentID)` (via a nil-safe helper); an error returns before anything else, so a deleted agent's closed chat is never reopened, keyed or stored to.
2. The reopen, the key and `makeRoom` as today.
3. When `needKey` and `agent.Set.Name != assistant.ToolSetAssistant`: `runnerKnows(ctx, agent.Set.Name)` reads `s.runner.Status` (no cache) and answers `errAssistantRunnerOutdated(set)` unless `st.ToolSets` lists it (a status error goes through `runnerError`). The same check runs before the `ErrKeyRequired` retry, which also starts a process.
4. `req.ToolSet = agent.Set.Name`; `systemPrompt(…, agent.promptAgent())`; for a non-temp chat `req.Model = cmp.Or(deref(agent.Model), settingsModel)` and likewise effort; a temp chat keeps `tempModelSettings`.
`runnerError` maps `assistant.ErrUnknownToolSet` to `errAssistantToolSetUnknown`. `ListConversations` gives General the Assistant's ref and each item tab its row's `Agent`; `OpenItemConversation` resolves `cmp.Or(ref.Agent, assistant.AgentKeyAssistant)` by key before touching the conversation; `CreateTempConversation` gives the Assistant's ref. `tabView` takes the ref as a new last parameter.

- [ ] **Step 1: Write the failing tests**

In `api/internal/handler/assistant_test.go`, make `ahtRunner` record every `SendTurn` request, return a configurable `assistant.Status` from `Status` and count `Status` calls (default status lists `["assistant", "reader"]`); seed the fake agent repo with a custom agent `{Key: "explainer", Name: "Explainer", Description: "Answers questions", Icon: "search", ToolSet: "reader", UnattendedRule: "off", Instructions: "Explain items. Marker 4b1f.", Model: "sonnet", Effort: "high"}` where a test needs it.

- `TestAssistantSend_AgentShapesTheTurn`: `POST /conversations/items {"namespace":"default","project_key":"ADEVT","item_number":7,"agent":"explainer"}`, then `POST /conversations/{id}/messages {"text":"hi"}`; the runner's turn has `ToolSet` `"reader"`, `Model` `"sonnet"`, `Effort` `"high"`, and a `SystemPrompt` that starts `"You are Explainer, Weaver's assistant for"` and contains `"[Instructions]\nExplain items. Marker 4b1f.\n[End instructions]"` and `"You can read, and have no tools that change anything."`.
- `TestAssistantSend_AssistantTurnUnchanged`: a General send carries `ToolSet` `"assistant"`, the prompt starts `"You are Assistant,"` and contains `"Finding things:"`, and `Status` was never called.
- `TestAssistantSend_OldRunnerIsNotSentAnotherToolSet`:
  1. With the status listing no tool sets (an older runner), the explainer chat's first send answers 409 `assistant_runner_outdated`; `SendTurn` was never called, no key was minted and no message stored.
  2. An Assistant item chat's send on the same runner succeeds without a `Status` call.
  3. With the status listing `["assistant", "reader"]`, the explainer chat's send succeeds with one `Status` call.
  4. With that chat's process live (`Live` lists it), its next send makes no further `Status` call.
- `TestAssistantSend_DeletedAgentIsRefused`: soft-delete the explainer in the fake repo and close its chat; a send to the chat answers 404 `assistant_agent_unknown`, the chat stays closed, no key was minted and no message stored; `POST /conversations/items/open` and `POST /conversations/items` with `"agent":"explainer"` answer 404 `assistant_agent_unknown`.
- `TestAssistantSend_UnknownToolSetFromTheRunner`: a runner answering `assistant.ErrUnknownToolSet` gives 409 `assistant_toolset_unknown`.
- `TestAssistantHandler_ItemRoutesTakeAnAgent`: without `agent` the route returns the Assistant's chat with `"agent":{"key":"assistant","name":"Assistant","icon":"sparkles"}`; with `"agent":"explainer"` a different chat id with the explainer's ref; `open` without `agent` after both exist returns the Assistant's again; `"agent":"nope"` is 404 `assistant_agent_unknown`.
- `TestAssistantHandler_ListsOneTabPerChat`: with both chats on item 7, `GET /conversations` returns General (agent `assistant`) then two item tabs for `ADEVT-7` with different agents.
- `TestAssistantHandler_Agents`: `GET /agents` lists the Assistant first then the rest by name, each with `key`, `name`, `description`, `icon`, `builtin`; a deleted agent is absent; a non-admin gets 403; with the assistant switched off it answers 409 `assistant_unavailable`.
- `TestAssistantHandler_TempChatIsTheAssistants`: `POST /conversations/temp` returns `"agent":{"key":"assistant",…}`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "chats by agent tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "AssistantSend|AssistantHandler" -race'`
Expected: FAIL.

- [ ] **Step 3: Implement** the changes above; the `ListAgents` summary comes from `ListResolved`.

- [ ] **Step 4: Run the API packages**

Run: `loom job run -d "api tests (chats by agent)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/... -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/assistant.go api/internal/service/assistant.go api/internal/service/assistant_test.go api/internal/handler/assistant.go api/internal/handler/assistant_test.go
git commit -m "[ADEVT-915] API: a turn is built from its chat's agent; agent on the item routes and tabs; GET /assistant/agents"
```

---

### Task 8: The admin API and the error keys

**Files:**
- Create: `api/internal/handler/assistant_agent.go`, `api/internal/handler/assistant_agent_test.go`
- Modify: `api/internal/handler/paths.go` (`PathAssistantAgents = "assistant-agents"`), `api/cmd/server/main.go`, `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: Task 6's service methods and types.
- Produces: under `RequireAdmin` at `/api/v1/admin/assistant-agents`:

| Route | Body | Answer |
|---|---|---|
| `GET /` | | 200, a list of agents without `instructions` and `default_instructions` |
| `POST /` | `{key, name, description, icon, instructions, tool_set, unattended_rule?, model?, effort?}` | 201, the agent |
| `GET /options` | | 200, `AssistantAgentOptions` |
| `GET /{key}` | | 200, the agent |
| `PATCH /{key}` | any of the create fields but `key` (a `key` sent is ignored) | 200, the agent |
| `DELETE /{key}` | | 204 |
| `POST /{key}/reset-instructions` | | 200, the agent |

The agent's JSON: `key, name, description, icon, builtin, tool_set, unattended_rule, model, effort` (null when unset), `instructions` (the text that runs), `instructions_default`, `default_instructions` (built-ins only, else omitted), `created_at, updated_at`. Bodies are read through `http.MaxBytesReader` at `512 << 10` (65,536 bytes escaped as `\uXXXX` is 393,216). Errors go through `handleAssistantError`.

- [ ] **Step 1: Write the failing tests**

`assistant_agent_test.go` builds a chi router with `/api/v1/admin` + `middleware.RequireAdmin` + `r.Route("/"+PathAssistantAgents, h.Routes)` over the real `AssistantAgentService` and an in-package fake repo and chats, and sends:

- `TestAssistantAgentHandler_AdminOnly`: every route answers 403 to a `RoleUser`.
- `TestAssistantAgentHandler_CreateReadUpdateDelete`: create `explainer` (201, `instructions_default` false, no `default_instructions`); list shows the Assistant then `explainer`; get, patch the name (200, new name); delete (204); get answers 404 `assistant_agent_unknown`.
- `TestAssistantAgentHandler_Refusals`: create with a bad key (400 `assistant_agent_key_invalid`), `"options"` (400 same), a taken key (409 `assistant_agent_key_taken`), 65,537 bytes of instructions (400 `assistant_agent_instructions_too_large`), tool set `"full"` (400 `assistant_agent_toolset_invalid`); patch the Assistant's `tool_set` to `reader` (400 `assistant_agent_builtin`); delete the Assistant (400 `assistant_agent_builtin`); reset a custom agent (400 `assistant_agent_not_builtin`); malformed JSON (400 `VALIDATION_ERROR`).
- `TestAssistantAgentHandler_BuiltinReadAndReset`: `GET /assistant` has `builtin` true, `instructions_default` true and `default_instructions` equal to `instructions`; patching `instructions` makes `instructions_default` false; `POST /assistant/reset-instructions` makes it true again.
- `TestAssistantAgentHandler_Options`: the shape of the table above, with `instructions_max_bytes` 65536.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "admin API tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run AssistantAgentHandler -race'`
Expected: FAIL to compile.

- [ ] **Step 3: Implement**

The handler and its `Routes(r chi.Router)` (register `/options` before `/{key}`); in `main.go`, `assistantAgentHandler := handler.NewAssistantAgentHandler(assistantAgents)` and, inside the `/admin` route, `r.Route("/"+handler.PathAssistantAgents, assistantAgentHandler.Routes)`. Add `errors.<key>` for every key this item introduces (`assistant_agent_unknown`, `assistant_agent_key_taken`, `assistant_agent_key_invalid`, `assistant_agent_name_invalid`, `assistant_agent_description_invalid`, `assistant_agent_icon_invalid`, `assistant_agent_toolset_invalid`, `assistant_agent_rule_invalid`, `assistant_agent_instructions_too_large`, `assistant_agent_builtin`, `assistant_agent_not_builtin`, `assistant_toolset_unknown`, `assistant_runner_outdated`) to `en.json` beside the other `errors.assistant_*` keys, using `{{max}}` and `{{tool_set}}` where the error has those params, and translated to each other locale.

- [ ] **Step 4: Run the handler tests and the web's i18n suite**

Run: `loom job run -d "handler tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -race -cover'`
Expected: PASS.
Run: `loom job run -d "web i18n" --mem 3 -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/handler/assistant_agent.go api/internal/handler/assistant_agent_test.go api/internal/handler/paths.go api/cmd/server/main.go web/src/i18n/en.json web/src/i18n/ar.json web/src/i18n/de.json web/src/i18n/es.json web/src/i18n/fr.json web/src/i18n/ja.json web/src/i18n/ko.json web/src/i18n/pt.json web/src/i18n/zh.json
git commit -m "[ADEVT-915] API: the assistant agents admin API, and the item's error keys in every locale"
```

---

### Task 9: End to end, the docs, and the gates

**Files:**
- Modify: `test/e2e/lib/api.ts`, `test/e2e/tests/admin/assistant.spec.ts`
- Create: `docs/claude/assistant-agents.md`
- Modify: `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes: the admin API, the item routes' `agent`, the stub's `toolset` (Tasks 3, 7, 8).
- Produces: `createAssistantAgent(request, token, body): Promise<{key: string; name: string; icon: string}>` and `deleteAssistantAgent(request, token, key): Promise<void>` in `test/e2e/lib/api.ts`, which item 2 reuses.

- [ ] **Step 1: Write the E2E test**

In `test/e2e/tests/admin/assistant.spec.ts`, inside `AI assistant (admin)` (its `beforeAll` has the spec's admin and turns the assistant on), add `test('an agent made through the admin API gets its own chat on an item, and its process starts with its tool set and instructions', …)`, through the API only:
1. Create an agent with a key unique to the run (`reader-<Date.now()>`), name `Reader`, icon `search`, tool set `reader`, instructions `Answer from what you read. Marker 4b1f.`
2. On a work item of the spec's project, `POST /api/v1/assistant/conversations/items` without `agent` and with `agent: <key>`: two different ids; the second's `agent` is `{key, name: 'Reader', icon: 'search'}`.
3. `resetStub`, then send `hello` to the reader chat; `stubTurns` has one turn for that conversation with `toolset` `'reader'`, `started` true, a `system_prompt` containing `You are Reader,` and `Marker 4b1f.` and not `approval card`.
4. `GET /api/v1/assistant/conversations` lists two tabs for the item.
5. Delete the agent; the list no longer has its tab.

- [ ] **Step 2: Write the docs**

- `docs/claude/assistant-agents.md` (and its line in `docs/claude/INDEX.md`): adding a tool set (its `ToolSets` entry; the set in `mcp/toolset.json` and `toolSets`; `runnerSets` when it needs `find_items`' `query`; the stub's `tool_sets`; an `ExtraNoAsk` entry needs its reason beside it, and is never a delete tool; the tests that hold all of it); adding a built-in agent (a `BuiltinAgents` entry, its instructions file, a migration inserting its row with the same name, description and icon, and that the prompt-tools test checks its instructions against its set); traps: instructions are data, never template source; the prompt is fixed at a chat's first request, so an edit reaches new chats only; General and temp chats are always the Assistant's, and a General chat's id is its user's id; every `ON CONFLICT` on the conversations' unique index names `(user_id, work_item_id, agent_id) WHERE NOT temporary`; an older runner is never sent another set (`runnerKnows`).
- `docs/ARCHITECTURE.md`, section "AI assistant": a bullet on agents (`assistant_agents`, the built-in overlay, `ResolvedAgent`, the admin API, `GET /assistant/agents`); the prompt bullet describes the frame around the instructions with its gated tool lines; the MCP bullet names the turn's tool set (`ToolSets`, `api/internal/assistant/toolsets.go`) and `ToolSet.NoAsk()` / `AlwaysAsk()` in place of `assistant.ReadOnlyTools` / `assistant.AlwaysAskTools`, the runner restarting an idle process on another set, and the status's `tool_sets` with the API's `assistant_runner_outdated`; the conversations bullet says one chat per item and agent; the temp chat bullet names the new index (`uq_assistant_conversations_user_item_agent`, migration `000096_create_assistant_agents`).

- [ ] **Step 3: Run the gates**

Run: `loom job run -d "make test" --mem 4 -- sh -c 'GOFLAGS=-p=2 nix develop -c make test'`
Expected: PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).
Run: `loom job run -d "make test-db" --mem 3 -- nix develop -c make test-db`
Expected: PASS.
Run: `loom job run -d "make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
Expected: PASS, the new test among them, and every existing assistant spec unchanged (the Assistant behaves as before). A failure with 500s from uploads or Postgres first rules out a full `/tb` disk (`df -h /tb`).

- [ ] **Step 4: Commit**

```bash
git add test/e2e/lib/api.ts test/e2e/tests/admin/assistant.spec.ts docs/claude/assistant-agents.md docs/claude/INDEX.md docs/ARCHITECTURE.md
git commit -m "[ADEVT-915] E2E and docs: an agent's own item chat end to end, the agents guide and the architecture"
```

---

## Self-review

- **Spec coverage (sections 1 to 4).** Section 1, the row, built-ins and editing: Tasks 2, 5 and 6 (the in-use refusals and `assistant_agent_in_use` are item 5's, per the epic plan). Section 2, the frame: Task 4, with the size test and the pinned goldens. Section 3, tool sets: Tasks 1 and 2; the runner and the old-runner check: Tasks 3 and 7. Section 4, chats and the API: Tasks 5, 7 and 8. The two "Done when" lines: Task 4's golden diff and Task 9's gates for the first; Task 7's `TestAssistantSend_AgentShapesTheTurn` and Task 9's E2E test for the second.
- **Names.** Every shared name of the epic plan is produced as written. Added here: `ToolSetNames`, `promptAgent`, `builtinPromptAgent`, `ResolvedAgent.Ref`, `ListResolved`, `AssistantAgentResolver`, `AssistantAgentChats`, `SetChats`, `StopAgentChats`, `CloseAgentChats`, `ListAgents`, `AssistantAgentSummary`, `AssistantItemLookup.Agent`, and the key `assistant_agent_not_builtin`.
- **Order.** The MCP side comes before the API's table, so `TestToolSets_MatchTheMCPSets` finds `reader`; the frame lands before the database so the Assistant's prompt is pinned first; every task ends green.
- **Left for later items:** the dock and web types (item 2), the admin page (item 3), the "via" mark and the `api_key_id` index (item 4), `run_agent`, the in-use checks and the rules' use (item 5), the limits (item 6).
