# Adding, renaming or removing an MCP tool

**Symptom:** the assistant asks for approval before a read, or changes data without asking; an approval card shows a one-line summary for a call that changes twenty things; an agent's prompt tells it to call a tool its server does not have; the web image build fails in `tsc` on a test.

**Cause:** a tool is named in five places that share no compiler: the MCP server (`mcp/`, its own Go module), the assistant runner's permission lists (`api/internal/assistant`), the prompts (`api/internal/service`), the web app's approval cards and refresh rule (`web/src/utils`), and the docs. `mcp/toolset.json` is the one list, and tests on each side read it.

**Rule:** start in `mcp/toolset.json`, then follow the failing tests; they name every place below except the docs.

## Procedure

1. **List it** in `mcp/toolset.json`: name, kind (`read`, `write`, `delete`, `local`) and sets (`full`, `assistant`, `agent`). A read tool's name starts `get_`, `find_`, `read_` or `search_`, and no other tool's does. Leave a `local` tool out of `assistant`, and a tool an agent must not have out of `agent`.
2. **Write it** as `mcp/tool_<name>.go`: a definition built with `rawTool` (no annotations: `registerToolSet` sets them from the kind) and a handler that binds its arguments into a struct. Take lists and names, not single IDs: resolve references with `mcp/refs.go`, refuse an oversized call with `checkTargets`, return a write through `report` and a read through `output`. Models: `mcp/tool_update_items.go`, `mcp/tool_get_items.go`.
3. **Register it** in `toolImpls` (`mcp/main.go`).
4. **Test it** at the handler with `newFakeAPI` and `runTool` (`mcp/testkit_test.go`): the requests it sends, a refusal before any request, a failure that does not stop the rest, a result that stays under the limit.
5. **Run `make test-mcp`.** `TestToolDefinitions_FitTheSizeTarget` fails when the definitions pass `maxDefinitionBytes`: shorten descriptions, the new one first.
6. **The runner's tool sets** (`api/internal/assistant/toolsets.go`): a tool of a runner set (`assistant`, `reader`, `author`) goes in that set's entry of `ToolSets` with its kind; the no-ask and always-ask lists follow from the kinds (`ToolSet.NoAsk()`, `ToolSet.AlwaysAsk()`). A write tool whose call can destroy content, as `save_workflow` does when it drops actions, is named in `ToolSet.AlwaysAsksFor`, which `RequestApproval` checks per call. A tool that takes a list of targets goes in `toolTargets` (`api/internal/assistant/runner/summary.go`), so its summary counts them and a batch too large to show is denied.
7. **The approval card** (`web/src/utils/approvalBatch.ts`): a write or delete tool of the `assistant` set needs an entry in `BATCH_TOOLS` and a parser in `PARSERS` that turns its input into rows, unless it has a card of its own as `save_transition_actions` does. `web/src/utils/assistantToolset.test.ts` fails until it has one.
8. **The prompts**: name the tool where a model should learn of it (`api/internal/service/assistant_prompt.tmpl` for the assistant; `api/internal/service/agent_prompt.tmpl`, `api/internal/service/agent_wrapup.tmpl` and `api/internal/service/transition_prompt.go` for agents). A prompt may name only tools of its own set.
9. **The docs**: `docs/ARCHITECTURE.md` ("MCP server" and the feature's own section), `README.md` if the count changes, `RELEASE_NOTES.md`.
10. **Run `make test`**, then `make test-e2e` when the web side changed.

Renaming or removing a tool is the same walk, plus two things a rename leaves behind in the database: a seeded skill that names the tool (rewrite it in a migration, as `000086_mcp_tool_set_switch` does, only where the body is still the seeded text), and every chat's stored Claude session, whose first system prompt Claude Code resends on each resume (the same migration clears `assistant_conversations.claude_session_id`).

## Traps

- **A test under `web/src` must not `import` a file outside `web/`.** `docker/Dockerfile.web` copies only `web/` and runs `tsc -b`, which type-checks test files: an `import toolset from '../../../mcp/toolset.json'` passes `make test-web` and fails the image build. Read it with `import.meta.glob`, as `web/src/utils/assistantToolset.test.ts` does.
- **The E2E suite does not run the MCP server or the runner.** `test/e2e/stubs/assistant/server.mjs` plays both, with tool names, inputs and summaries written by hand. Change them with the tool, or the specs pass against a tool that no longer exists.
- **The loom host runs its own `weaver-mcp` binary** (`LOOM_AGENT_MCP_COMMAND`), which no image build replaces, and a Claude Code registration or the Desktop bundle has another. Agent prompts name tools, so the binary and the images go out together.
- **Go reads tool input more loosely than an approval card does: refuse what it would quietly accept.** `request.BindArguments` decodes with `encoding/json`, which matches keys case-insensitively (`"Statuses"` binds to `statuses`), reads `null` as absent and drops a key the struct doesn't declare. A mistyped `project_key` or a `project: null` left a `save_labels` entry with no scope, which made a global label; a `Drops_actions_on` key or a `"description": null` let an approved `save_workflow` call delete transition actions its card never named. Before any request, refuse a key that isn't exactly one of the schema's, as `labelEntryOf` (`mcp/tool_save_labels.go`), `deleteTarget` (`mcp/tool_delete.go`) and `checkSaveWorkflowKeys` (`mcp/tool_save_workflow.go`) do; in a card's parser, treat `null` as absent and refuse unknown keys (`web/src/utils/workflowApproval.ts`). Keys still bound through a struct (`delete`'s `kind` and `targets`, `update_items`' fields) keep the case gap.
- **A fake reply written from memory hides a wrong field name.** `newFakeAPI` serves whatever the test gives it, and Go's decoder leaves a field nothing matched empty, without an error. `find_memories` printed a blank `version_id` for every file read by path: its fake served `version_id`, and `GET …/memories/file` sends `id`. Copy each fake reply from the handler's response struct under `api/internal/handler/`, and name the struct in a comment.
- **A result that runs out of room drops its optional text everywhere before it leaves anything required out.** A loop that adds each block in its fullest form until one no longer fits lets an early block keep its bodies or its context lines while a later block is left out whole. `find_references` lost references that no second call returned, and `find_symbols` lost whole names, and each tool's own review passed it. Work out what the bare form of everything still to come needs, and keep optional text only in the room beyond that, as `findSymbolsReserve` (`mcp/tool_find_symbols.go`) does; test it with one large target followed by a small one.
- **Add the trailer line that names the call returning the rest before the notes that can be long.** The trailer has `trailerReserve` bytes (`mcp/budget.go`) and is cut at a line when it overflows, so a list of twenty paths added first turns the exact call into "(more was left out)". Keep each `left` note to one line: `symbolStopLeft` (`mcp/symbols.go`) puts the error and the advice ahead of the list of targets for the same reason.
- **The API's user search leaves out the caller** (`UserRepository.Search`, `api/internal/repository/user.go`). A tool that looks a user up by name or email goes through `resolveUser`, which checks the caller too; one that calls `SearchUsers` itself never finds the person asking.
- **A write must drop the cached lookups it changed (`forgetLookup`, `mcp/refs.go`).** `resolveNamed`-style lookups refetch only on a miss, so within one call a rename followed by a create of the old name finds the renamed thing on a stale hit and changes it, and the result line names what the model meant. `save_labels` edited the renamed label until each write dropped its scope's list (`labelScope.forgetLabels`, `mcp/labels.go`); test a rename, a create of the old name, then an edit of it.
- **A prompt file the tests do not list is not checked.** `api/internal/service/prompt_tools_test.go` names each text it scans; add a new prompt file to it.

## An outside MCP server, or a setting the assistant's processes start with

A `claude` process reads its `mcp.json`, argv and environment once, at start, so a setting that changes them (`assistant_auth`, `assistant_context7`) never reaches `mcp/toolset.json`, and nothing compiles across the places it touches:

1. The key in `api/internal/model/system_setting.go`, refused when invalid beside `assistant_auth` in `SystemSettingService.Set`, with its keyed error in every locale.
2. A field on `assistant.TurnRequest`, read once in `AssistantService.Send`, so the prompt and the tools agree, on the `ErrKeyRequired` retry too.
3. `AssistantSettingStopsChats`, so saving it stops running chats. Deleting a setting runs no hook, so the card always saves a value.
4. The runner: a field on `process`, compared in `retireStale` (`api/internal/assistant/runner/manager.go`). `StopAll` skips a runner it can't reach, so this check is what makes a switch hold; test both directions.
5. A key the runner holds: drop it in `SubscriptionEnv` (`api/internal/assistant/runner/auth.go`) so no child process sees it, and report only a boolean in the status.
6. The E2E stub's turn record and `StubTurn` (`test/e2e/lib/assistant.ts`), so a spec can check what the API sent.

Traps:

- **"Approve for this chat" covers an outside server's later tools.** `ClaudeArgs` allows the tools by name, so a new one asks, until the user approves for the chat: `RequestApproval` still asks only for what `ToolSet.AlwaysAsksFor` names: the delete tools, and a `save_workflow` call that drops transition actions, so its card always names them.
- **The assistant can't read a large result.** It runs with `--tools ""`, so it has no Read tool, and Claude Code saves an MCP result over 50,000 characters (or over MAX_MCP_OUTPUT_TOKENS, default 25,000 tokens) to a file. That is the only cap on an outside tool that takes no size limit.
- **An HTTP entry needs `"type": "http"`.** Claude Code reads an entry without a type as stdio and skips it.

## What the gates won't tell you

No test runs the server against a real API: the handler tests use a fake, and the E2E stub stands in for the server. After a change to what a tool sends or decodes, drive the built binary over stdio (the MCP initialize request, then one call per tool) against a running API with `WEAVER_URL` and `WEAVER_API_KEY` set, and read the results: a blank where a value belongs is a field the API names differently.

Without a dev stack, and never against an instance holding real data, use a private E2E stack ([`e2e-one-spec-docker.md`](e2e-one-spec-docker.md)): it publishes no host ports, so build a static binary (`cd mcp && CGO_ENABLED=0 go build -o <dir>/weaver-mcp .`) and run it from the `playwright` image, which has node and reaches the API at `http://api:8080`: `$C run --rm --no-deps -v /tmp/e2e-auth-<you>:/e2e/.auth -v <dir>:/w --entrypoint node playwright /w/check.mjs`. The script reads the admin token `setup` wrote (`/e2e/.auth/admin.json`), makes a key (`POST /api/v1/user/api-keys` with `permissions: ["read", "write"]`, the secret is `data.key`), spawns the binary with `WEAVER_URL`, `WEAVER_API_KEY` and `WEAVER_TOOLSET`, and writes newline-delimited JSON-RPC to it: the initialize request, the initialized notification, then one tool call per tool.

No test runs a real model against the tools either: whether a description leads the model to one call instead of five shows only in `assistant_messages` afterwards. The design ([MCP tool set redesign](../superpowers/specs/2026-12-09-mcp-tool-set-redesign-design.md), "Measuring") has the SQL that counts tool calls per user message.

For a coding agent's session, `scripts/session-search-calls.sh [-v] <session.jsonl>…` counts from Claude Code's transcripts (`~/.claude/projects/`, needs `jq`; the session's subagents under `<session id>/subagents/` are counted with it) the calls before the session's first `Edit`, `Write` or `NotebookEdit`: *symbol* (`get_symbols`, `find_symbols`, `find_references`), *search* (`Grep`, `Glob`, `search_code`, a `Bash` command running `rg`, `grep`, `find` or `fd`) and *read* (`Read`, `read_code`, a `Bash` command running `cat`, `sed`, `head`, `tail` or `less`), each call once, as the first class that matches. A word after a pipe, in an `echo` or heredoc, or in `cat >` is not a call; `-v` prints each counted call to stderr; a line that is not JSON (a live session's half-written last one) is skipped. It prints one row per session, the median of each column over the sessions with an edit, and `counted N, no edit M`. The sessions of the baseline are those of the loom worktrees of items:

```
find ~/.claude/projects -maxdepth 2 -name '*.jsonl' -path '*weaver--loom-worktrees-*-adevt-[0-9]*' -newermt 2026-11-29 ! -newermt 2026-12-14
```

Baseline, taken 2026-12-13 before the symbol tools shipped, over 115 transcripts: median search 15, read 6, symbol 0 per session; counted 105, no edit 10. A designed session's first edit is often its design document, so read these as the calls before the session first writes anything. The "after" figure is the same command over sessions started once the host's `weaver-mcp` is rebuilt and the repository's switch is on; before that the sessions have no symbol tools to call.
