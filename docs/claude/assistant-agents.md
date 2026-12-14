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
4. **The admin form's reserved keys**: add the key to `RESERVED_AGENT_KEYS` (`web/src/utils/assistantAgents.ts`), or the form offers it to a new custom agent and only the server's refusal says no.

## Traps

- **Instructions are data.** They go into the prompt as a value, between `[Instructions]` and `[End instructions]`, and are never template source: an admin's text with `{{` in it must render as written. **Enforced** by `TestRenderAssistantPrompt_InstructionsAreData`.
- **The prompt is fixed at a chat's first request.** Claude Code records it then and resends the record on every resume, so an edit to an agent's instructions, name or tool lines reaches new chats only, the same as an edited template.
- **General and temp chats are always the Assistant's**, and a General chat's id is its user's id. A route that takes an agent applies it to item chats; don't give General or a temp chat an agent, and don't treat its id as a fresh one.
- **Every `ON CONFLICT` on the conversations' unique index names `(user_id, work_item_id, agent_id) WHERE NOT temporary`.** The index is partial, so an arbiter without the predicate fails at the first upsert, after the migration applied cleanly. **Enforced** for the item-chat upsert by `TestEnsureItemConversationQuery_Shape`; any other statement is **Convention**.
- **An older runner is never sent another set** (`runnerKnows`, `api/internal/service/assistant.go`). It ignores the turn's `toolset` and runs the assistant's tools, so a read-only agent would be given writes. The API reads the status's `tool_sets` before a turn that would start a process on a set other than the assistant's, and answers `assistant_runner_outdated`. **Enforced** by `TestAssistantSend_OldRunnerIsNotSentAnotherToolSet`.
- **References use the agent's row id, never its key**: a deleted agent's key is free again (`uq_assistant_agents_key` covers live rows only), so a chat that kept the key would join a new agent's.

- **The admin form checks fields with its own copy of the server's rules.** `web/src/utils/assistantAgents.ts` repeats the key pattern, the reserved keys, the name and description limits and the instructions' byte limit of `api/internal/service/assistant_agent.go`, and nothing compiles across the two: change them together. A drift shows as a form that blocks what the server takes, or sends what it refuses (the refusal still shows, through `getLocalizedError`). **Convention**.
- **A new unattended rule needs words in the web app.** The form and the list read `assistantAgents.rule.<name>.label` and `.description` for each name in `UNATTENDED_RULES` (`web/src/utils/assistantAgents.ts`); a rule missing there shows as its raw name. Add the name and both keys in every locale with the rule. **Convention**.

## What the gates won't tell you

The E2E stub plays the runner, so no spec starts a real `claude` process on the `reader` set. After a change to a set's tools or to how the runner passes them (`api/internal/assistant/runner/args.go`), start a runner and send a turn to an agent on the set, then read the process's `--allowedTools` and its MCP server's tool list: a tool that is registered but missing from the allow-list asks every time, and one in the list but not registered is never offered.
