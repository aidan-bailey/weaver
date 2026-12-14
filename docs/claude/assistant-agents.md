# Adding a tool set or a built-in assistant agent

**Symptom:** an agent whose process starts on the wrong tools; a runner that answers a turn on the assistant's tools when the agent named another set; an agent's edited instructions that a running chat ignores; an upsert on `assistant_conversations` that fails with "there is no unique or exclusion constraint matching the ON CONFLICT specification"; a General or temp chat that shows another agent.

**Cause:** an agent is stored (`assistant_agents`), but what it may do is code: its tool set names a Weaver MCP server's tools in `mcp/toolset.json`, the runner's table (`api/internal/assistant/toolsets.go`), the E2E stub and the prompts, and none of them share a compiler. A built-in agent is a row and a `BuiltinAgents` entry that must agree.

**Rule:** change the code side first, then follow the failing tests; they name each place below except the stub's list and the migration.

## Adding a tool set

1. **The MCP server** (`mcp/`): list the set's tools in `mcp/toolset.json` (a tool's `sets` field), add its name to `toolSets` in `mcp/toolset.go`, and, when it is a runner set that needs `find_items`' `query` parameter, to `runnerSets` too. Keep `runnerSets` one line in its present form: `TestToolSets_AreTheMCPRunnerSets` reads it.
2. **The runner's table**: add a `ToolSet` to `ToolSets` (`api/internal/assistant/toolsets.go`), each tool with its kind. What runs without asking (`ToolSet.NoAsk()`) is the set's read tools plus `ExtraNoAsk`; what asks every time (`ToolSet.AlwaysAsk()`) is its delete tools. An `ExtraNoAsk` entry needs its reason in a comment beside it, is a write tool of the set, and is never a delete tool.
3. **The stub** (`test/e2e/stubs/assistant/server.mjs`): `tool_sets` in its `/v1/status` lists the same names as `ToolSets`, or specs pass against a runner that has the set while the real one doesn't, and the other way round.
4. **The prompts**: the frame may name only its set's tools. A new set needs nothing in `assistant_prompt.tmpl` unless it asks (the approval card lines) or has a delete tool.
5. **The tests that hold all of it**: `TestToolSets_MatchTheMCPSets`, `TestToolSets_AreTheMCPRunnerSets`, `TestToolSets_NoAskIsReadPlusExtras`, `TestToolSet_AssistantNoAskIsTodaysAllowList` (the assistant's allow-list never changes by accident), and `TestPromptTools_FrameNamesOnlyItsSetsTools`.

## Adding a built-in agent

1. **A `BuiltinAgents` entry** (`api/internal/assistant/agents.go`): key, name, description, icon, tool set, unattended rule, and its default instructions from an embedded file beside it. The key becomes reserved.
2. **A migration** that inserts its row with the same name, description and icon as the entry (model: `000097_create_assistant_agents`, which inserts the Assistant). The key, tool set and rule come from code at run time; the row's instructions stay empty until an admin edits them, and the entry's apply until then.
3. **The prompt-tools test** checks the instructions against the set: `TestPromptTools_BuiltinInstructionsNameTheirSetsTools` fails on a tool the set lacks.
4. **The web needs no change**: the new agent's tab, its `+` entry and its list mark come from `GET /assistant/agents` and the chat list. Its default name reaches the UI as typed, since only the Assistant's default name is translated (`agentLabel`, `web/src/utils/agentIcons.ts`).

## Traps

- **Instructions are data.** They go into the prompt as a value, between `[Instructions]` and `[End instructions]`, and are never template source: an admin's text with `{{` in it must render as written. **Enforced** by `TestRenderAssistantPrompt_InstructionsAreData`.
- **The prompt is fixed at a chat's first request.** Claude Code records it then and resends the record on every resume, so an edit to an agent's instructions, name or tool lines reaches new chats only, the same as an edited template.
- **General and temp chats are always the Assistant's**, and a General chat's id is its user's id. A route that takes an agent applies it to item chats; don't give General or a temp chat an agent, and don't treat its id as a fresh one.
- **Every `ON CONFLICT` on the conversations' unique index names `(user_id, work_item_id, agent_id) WHERE NOT temporary`.** The index is partial, so an arbiter without the predicate fails at the first upsert, after the migration applied cleanly. **Enforced** for the item-chat upsert by `TestEnsureItemConversationQuery_Shape`; any other statement is **Convention**.
- **An older runner is never sent another set** (`runnerKnows`, `api/internal/service/assistant.go`). It ignores the turn's `toolset` and runs the assistant's tools, so a read-only agent would be given writes. The API reads the status's `tool_sets` before a turn that would start a process on a set other than the assistant's, and answers `assistant_runner_outdated`. **Enforced** by `TestAssistantSend_OldRunnerIsNotSentAnotherToolSet`.
- **An agent is global, so an E2E spec that creates one runs in the `admin-assistant-agents-dock` project** (`test/e2e/playwright.config.ts`), serially, after every other admin spec. Every admin's dock shows the agent in its `+` menu, so a spec running beside it sees a tab row it didn't expect. **Convention** — dock specs that fail only in the full suite.
- **`web/src/utils/agentIcons.ts`'s map is held to `AgentIcons` by `web/src/utils/agentIcons.test.ts`**, so a new icon name lands in `AgentIcons` (`api/internal/assistant/agents.go`) and the web map together. **Enforced** by `web/src/utils/agentIcons.test.ts`.
- **A dock decision taken before the chat list has answered sees no open chats.** The lookup then asks the server for the item's chat with no agent, which opens or reopens the Assistant's chat: on a reload that drops the chat last chosen on the item, and it reopens a closed Assistant chat when the item's only open chat is another agent's. `lookUp` (`web/src/contexts/DockContext.tsx`) therefore waits for the list (`qc.ensureQueryData` on `ASSISTANT_TABS_KEY`) before deciding and resolves the chat with `chatToShow`; a new entry point that picks a chat goes through `lookUp`, or waits for the list itself. **Enforced** by the two reload tests in `test/e2e/tests/admin/assistant-agents-dock.spec.ts`, `the item keeps the chat last chosen on it across a reload` and `a reload of an item whose only open chat is the Reader's shows it, and leaves the Assistant's closed`.
- **References use the agent's row id, never its key**: a deleted agent's key is free again (`uq_assistant_agents_key` covers live rows only), so a chat that kept the key would join a new agent's.

## What the gates won't tell you

The E2E stub plays the runner, so no spec starts a real `claude` process on the `reader` set. After a change to a set's tools or to how the runner passes them (`api/internal/assistant/runner/args.go`), start a runner and send a turn to an agent on the set, then read the process's `--allowedTools` and its MCP server's tool list: a tool that is registered but missing from the allow-list asks every time, and one in the list but not registered is never offered.
