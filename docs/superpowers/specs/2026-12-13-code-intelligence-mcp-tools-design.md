---
status: approved
item: ADEVT-644
---

# Code intelligence: MCP tools for symbols

## Intent

Agents find code in fewer calls and tokens when they can ask a language server (what a file
declares, where a symbol is defined, who uses it) than when they grep and read. ADEVT-642 runs
Serena once inside Weaver and ADEVT-643 put it behind three API routes with Weaver's access
rules. This item gives those routes to agents as tools of Weaver's MCP server, which the
assistant and loom agent sessions already carry, so nothing is installed per session and no
session runs a language server of its own.

## Goals

- Three read tools in `mcp/`: a file's symbol overview, find symbol (definition, optionally with
  its body) and find references.
- Each takes several targets per call, as `read_code` takes several paths and `search_code`
  several queries and repositories.
- Results name the repository, the ref, the commit and `path:line` ranges, so an agent can
  follow up with `read_code` (or, in a loom session, read the same lines in its worktree).
- The assistant runs them without approval.
- The assistant's prompt and the agent prompt say when to use them rather than text search.
- A way to count the item's measure (search and read calls before a session's first edit), and
  a baseline taken before the tools ship.

## Non-goals

- Any change to the API routes, the Serena client or the supervisor. If a tool cannot be built
  on the routes as they are, stop and ask.
- A `ref` parameter: the routes answer for the default branch only.
- Serena's other parameters (kind filters, `depth` on find).
- Any web UI. Read tools need no approval card, and the web app tells a read tool by its name's
  prefix.
- E2E tests: the E2E suite runs neither the MCP server nor a model
  (`test/e2e/stubs/assistant/server.mjs` plays both).
- Semantic search (ADEVT-645).
- Taking the "after" measurement. It needs the tools on the loom host and sessions run with
  them, which happens after this item merges.

## Anti-goals (a failure even if everything else works)

- A result over the size limit, which the assistant silently cannot read.
- A call that keeps sending requests to a repository whose Serena instance has just said it is
  warming, off or unavailable.
- A prompt that names a tool its server does not have, or that sends a loom session to the
  symbol tools for a repository whose switch is off.
- A loom session that edits at a line number the mirror gave it without having been told the
  answer is the default branch, not its worktree.
- Raw API JSON in what the model reads, or a UUID the caller did not pass.

## Constraints

### The routes (ADEVT-643, `api/internal/handler/repo_code.go`)

All three are `GET /api/v1/repositories/{repoId}/…`, wrapped in `{"data": …}`, and carry `ref`,
`commit`, `synced_at` and `truncated`. Lines are 1-based and inclusive.

- `symbols?path=<file>` → `repoCodeSymbolsResponse`: `path` and `symbols`, each
  `{name, name_path, kind, start_line, end_line, children?}`. Members are under `children`, one
  level deep. Capped at 1,000 entries.
- `symbols/find?name=&path=&body=&substring=` → `repoCodeFindResponse`: `symbols`, each with
  `path` too, and `body` when asked for. No match is an empty list with 200. Capped at 100
  symbols and 256 KiB of bodies; a symbol past the body budget comes without `body`.
- `symbols/references?name=&path=<file>` → `repoCodeReferencesResponse`: `references`, each
  `{path, line, text, context_before, context_after, symbol?}`, where `symbol` is the enclosing
  symbol `{name_path, kind, start_line, end_line}`, absent for a reference outside any symbol.
  Capped at 200, ordered by path, then line.
- **One call in flight per repository**, each with a 10 s deadline that includes the wait for
  the repository's slot. A call that outlives its deadline keeps the slot until Serena is done
  (up to 245 s), and meanwhile every call on that repository answers
  `code_intelligence_warming` at once.
- **Errors** reach the MCP client as text ending `(HTTP <status>, error_key <key>, …)`
  (`formatAPIError`, `mcp/client.go`). Two groups matter to the tools:
  - *About the target:* `path_not_found`, `path_not_a_file`, `invalid_path`,
    `invalid_symbol_name`, `symbol_not_found`, `symbol_ambiguous` (its message lists the
    candidates' name paths), `symbol_file_unsupported`, `symbol_answer_too_large`,
    `symbol_query_failed`.
  - *About the repository:* everything else, among them `code_intelligence_unavailable`,
    `code_intelligence_busy`, `code_intelligence_warming`, `code_intelligence_off`,
    `code_intelligence_not_ready`, `code_intelligence_unsupported`, the mirror keys
    (`mirror_unavailable`, `repo_not_mirrored`, `mirror_not_ready`, `mirror_busy`) and a bare
    404 `repository not found`.
- The repository list and a project's repository list (`toSourceRepoResponse`) carry
  `code_intelligence`, the admin's switch. `SourceRepo` in `mcp/client.go` does not decode it
  yet.

### The MCP package (`mcp/CLAUDE.md`, `docs/claude/adding-an-mcp-tool.md`)

- A tool is listed in `mcp/toolset.json` first, written as `mcp/tool_<name>.go` with `rawTool`,
  and registered in `toolImpls` (`mcp/main.go`). A read tool's name starts `get_`, `find_`,
  `read_` or `search_`.
- References are names resolved through `mcp/refs.go` (`resolveRepository`, `resolveProject`).
- A read result is built with `output` (`mcp/budget.go`) and stays under `maxResultChars`. A cut
  result ends with what was left out and the call that returns it.
- A handler is tested at its own entry point with `newFakeAPI` and `runTool`, never in
  parallel. Each fake reply is copied from the handler's response struct, which a comment names.
- The tool definitions are held to `maxDefinitionBytes` (`mcp/server_test.go`), 24,000 today.
  Measured on 2026-12-13: `full` 23,994 bytes, `assistant` 22,715, `agent` 17,567.

### Around it

- `assistant.ReadOnlyTools` (`api/internal/assistant/types.go`) must equal the assistant set's
  read tools (`TestReadOnlyTools_AreTheAssistantSetsReadTools`), and `toolTargets`
  (`api/internal/assistant/runner/summary.go`) names each tool's list argument.
- `api/internal/service/prompt_tools_test.go` holds `assistant_prompt.tmpl` to the assistant set
  and `agent_prompt.tmpl` to the agent set.
- `agent_prompt.tmpl` renders `agentPromptData` (`api/internal/service/agent_prompt.go`), filled
  in `api/internal/service/agent_session.go` from the session's repository and, in home-repository
  mode, the item's linked repositories. Both are `model.SourceRepo`, which has
  `CodeIntelligence`. Golden tests in `api/internal/service/agent_prompt_test.go` pin the text.
- A loom session works in a worktree of its own branch and greps it. The symbol tools answer
  from Weaver's mirror of the upstream default branch, which also trails any local, unpushed
  `main`.
- The loom host runs its own `weaver-mcp` binary, which no image build replaces.

## Approaches

How to make room for three definitions (about 2.4 KB) under a cap with 6 bytes left:

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner, 2026-12-13) | **Raise `maxDefinitionBytes`.** | Every session pays roughly 600 more tokens. The existing descriptions stay as tuned, and no test runs a model against them. |
| Rejected | Trim about 2 KB from the existing descriptions | Keeps the 24,000 target and follows `mcp/CLAUDE.md` as written, but rewords tools that work today with nothing to catch a regression. |
| Rejected | One tool with three modes, plus some trimming | Smallest, but one schema covering three shapes is harder for a model to call, and the item asks for three tools. |

Whether loom sessions are told about the tools:

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner, 2026-12-13) | **A paragraph in the agent prompt**, shown only when a repository of the session has code intelligence on. | Gives the item's measure a chance to move. Costs passing the switch into the prompt, and line numbers from the mirror can trail the worktree, which the paragraph says. |
| Rejected | Leave the agent prompt alone | The item's literal scope, but sessions grep their worktree today (the ADEVT-643 session made no Weaver code call before its first edit), so the measure would stay flat. |

## Design

### The tools

All three are kind `read` in the sets `full`, `assistant` and `agent`, in `mcp/toolset.json`
after `search_code`. Names and definitions are the designer's call. The definitions below
measure 2,411 bytes as the server encodes them; the builder may reword a description but keeps
the names, the parameters and what each description promises.

**`get_symbols`** (`mcp/tool_get_symbols.go`): a file's outline, several files of one
repository.

> Outline files of one repository: each file's symbols (functions, types, methods, members)
> with line ranges, from a language server on the default branch. Read a range with read_code.

| Parameter | | |
|---|---|---|
| `repository` | string, required | Repository name, full name (owner/name) or UUID |
| `paths` | list of strings, required | Files, from the repository root |

**`find_symbols`** (`mcp/tool_find_symbols.go`): where symbols are defined, several names over
several repositories.

> Find where symbols are defined, by name, over several repositories or every repository of a
> project: kind, path and line range, from a language server on the default branch. Use
> search_code for text that is not a symbol name.

| Parameter | | |
|---|---|---|
| `names` | list of strings, required | Names or name paths: Total, Circle/Area |
| `repositories` | list of strings | Repository names, full names (owner/name) or UUIDs. Give this or project |
| `project` | string | Every repository of this project: KEY or namespace/KEY |
| `path` | string | Only in this file or directory. A search without it can be slow |
| `body` | boolean | Include each symbol's source |
| `substring` | boolean | Match names that contain the text |

**`find_references`** (`mcp/tool_find_references.go`): every use of a symbol, several symbols
of one repository.

> List every use of symbols of one repository, exact, from a language server on the default
> branch: each reference's path, line and the symbol it is in.

| Parameter | | |
|---|---|---|
| `repository` | string, required | Repository name, full name (owner/name) or UUID |
| `symbols` | list of `{name, path}`, required | `name`: name path, as get_symbols and find_symbols print it. `path`: the file that defines it |

The client calls go in `mcp/repo_code.go`, beside `RepoSearch`: `RepoSymbols(repoID, path)`,
`RepoFindSymbols(repoID, name, path, body, substring)` and `RepoSymbolReferences(repoID, name,
path)`, through `repoGet`, with result structs that mirror the three response structs.
`SourceRepo` gains `CodeIntelligence bool` (`json:"code_intelligence"`).

### The definition cap

`maxDefinitionBytes` becomes 26,500 (designer's call on the number: the owner approved "about
26,000", and the drafted definitions bring `full` to 26,405). If the builder's final
definitions fit 26,000, use 26,000. Rewrite the constant's whole comment (`mcp/server_test.go`),
keeping the history (the 76 tools the set replaced took 48,446 bytes, and the target was half
of that) and adding that the three symbol tools raised it.

### How a call runs

Shared by the three tools; put the shared code in one file (`mcp/symbols.go`).

1. **Refuse before any request:** a missing or empty list, an empty element (a blank path or
   name), both `repositories` and `project` or neither (`find_symbols`), and more targets than
   `maxSymbolTargets` = 20. Targets are paths (`get_symbols`), names times repositories
   (`find_symbols`) and symbols (`find_references`). The limit is lower than `maxTargets`
   because a repository's targets run one after another, each with up to 10 s: 20 bounds a call
   at a few minutes in the worst case, and at a few seconds on a warm instance. For
   `find_symbols` with `project`, the count is checked once the project's repositories are
   known, before the first symbol request.
2. **Resolve** the repository or repositories with `resolveRepository`, or the project's with
   `resolveProject` and `ListProjectRepos`, as `search_code` does. A repository named twice is
   used once. An unresolved name is a `FAILED` line, and the rest go on. A repository passed
   as a UUID is printed as that UUID, as `search_code` and `read_code` print it: no lookup is
   added to name it.
3. **`find_symbols` with `project` asks only the repositories whose switch is on**, and names
   the others in one line (`Code intelligence is off for: a, b.`). A project with none on is an
   error that says so and suggests `search_code`. With `repositories`, every named repository
   is asked, and the API's own `code_intelligence_off` answers under each one that is off.
   That difference is intended: `resolveRepository` returns a name and an ID, not the switch,
   and a caller who names a repository should be told about it, not have it skipped.
4. **Run each repository's targets in order, one at a time; run repositories in parallel**
   (`parallelMap` over repositories). The API serves one call per repository, so parallel
   requests to one repository would only wait on each other inside their deadlines.
5. **A failure about the target** (the keys listed under Constraints) is that target's `FAILED`
   line, and the next target runs. The line prints the client's error text as it is, with its
   `(HTTP …, error_key …)` suffix, as `search_code` and `read_code` print failures: the key
   lets a model tell one failure from another. It goes through `oneLine` (`mcp/batch.go`), so
   a long message (`symbol_query_failed` carries Serena's own text, which the API has already
   cleaned of its prefix and of the checkout's path) stays one line of at most 400 characters.
6. **Any other failure stops that repository**: its remaining targets are not sent, and the
   result says once, under the repository, why and what to do. For
   `code_intelligence_warming`, `code_intelligence_busy` and `code_intelligence_not_ready`:
   the error text, then that `search_code` works now and the call can be retried in a minute.
   For the rest: the error text alone, through `oneLine`. An error whose key the tool does not
   know counts as about the repository.
7. **The call is an MCP error only when no target succeeded.** An empty answer (a file with no
   symbols, a name with no match, a symbol with no references) is a success.

The key is read from the error text with one helper (`apiErrorKey(err)`, matching
`error_key <key>` as `formatAPIError` writes it), not with `strings.Contains` per call site.

### What the model reads

Built with `output`. The layouts below are the designer's call; the builder may adjust spacing
but keeps what each line carries. Every heading that introduces an API answer carries the ref,
the short commit and `syncedLine`, as `read_code` and `search_code` print them.

`get_symbols`, per file in the order given:

```
# acme/weaver

## mcp/budget.go · main (0123456) · Mirror last synced: 2026-12-13T13:20:00Z
Function cutToLines 24-41
Struct output 44-47
  Method output/room 50-52
Function shortCommit 173
```

- One line per symbol: kind, **name path** (what `find_references` takes), then the range, or
  one number when it starts and ends on the same line. Members are indented under their parent.
- A file with no symbols prints `No symbols.` An answer the API cut prints that it holds the
  first 1,000 entries.
- When room runs out: a file that does not fit whole is cut on a line and says how many of its
  symbols are shown and that `find_symbols` with `path` finds one by name; files not reached
  are named, with the exact `get_symbols` call that reads them, as `read_code` does.

`find_symbols`, per repository, then per name:

```
## acme/weaver · main (0123456) · Mirror last synced: 2026-12-13T13:20:00Z
- "Total": 1 symbol
- "Nope": no symbols
- "Area": FAILED: …

### "Total"
Function Total · pkg/shapes/shapes.go:32-38
    32	func Total(shapes ...Shape) float64 {
    …
```

- One line per symbol: kind, name path, `path:start-end`. With `body`, the body follows with
  line numbers in `read_code`'s format, numbered from the symbol's start line.
- A name the API cut at 100 symbols says so and suggests `path` or a fuller name path. A symbol
  whose body the API left out says to read the range with `read_code`.
- When room runs out: bodies are dropped first, symbol lines kept, and the trailer says how
  many bodies were dropped and that the ranges shown can be read with `read_code`; then whole
  names are left out, each named with its symbol count.

`find_references`, per symbol in the order given, grouped by file, in grep style like
`search_code`:

```
# acme/weaver

## Total (pkg/shapes/shapes.go) · main (0123456) · Mirror last synced: 2026-12-13T13:20:00Z
3 references in 2 files. Reference lines read N:text and context lines N-text.

### main.go
11, 12 in Function main (10-14)
10-	c := shapes.Circle{Radius: 2}
11:	fmt.Println(shapes.Total(c))
12:	fmt.Println(shapes.Total(c, c))
13-	fmt.Println(c.Area())

### pkg/shapes/shapes_test.go
3 at the top level
3:	_ = Total
```

- Per file, an index comes first: one line per enclosing symbol, with the lines of its
  references and its kind, name path and range. References outside any symbol are listed
  `at the top level`. The index sits above the lines so that the lines can be merged per file.
- Then the file's lines, merged by number: a line that two references share (a context line of
  one, the reference of another) prints once, and the reference mark wins, as
  `searchCodeGroup` does.
- No references prints `No references.` An answer the API cut prints that it holds the first
  200.
- When room runs out: context lines are dropped first, then files are left out and named.
  Symbols not reached are named with the exact `find_references` call that returns them.

### The assistant's lists

- `assistant.ReadOnlyTools` gains `get_symbols`, `find_symbols` and `find_references`.
- `toolTargets` gains `get_symbols` (`paths`: path, paths), `find_symbols` (`names`: name,
  names) and `find_references` (`symbols`: symbol, symbols).
- `web/src/utils/assistantRefresh.test.ts` lists the read tools by hand; add the three.

### The prompts

`assistant_prompt.tmpl`, one bullet under "Finding things", after the bullet that names
`read_code` and `search_code` (the builder may tighten the wording, keeping each point):

> - For a symbol in a repository's code: get_symbols outlines a file, find_symbols finds where
>   a function, type or method is defined (body: true adds its source), and find_references
>   lists every use, exact, from a language server. Prefer them to search_code when you know a
>   name or a file. They answer from the default branch, for repositories with code
>   intelligence on; when one says it is off, not ready or still working, or for text that is
>   not a symbol name (strings, comments, config, docs), use search_code.

`agent_prompt.tmpl`, a section after "Repositories" and before "Labels", rendered only when
`.SymbolRepos` is not empty:

> ## Finding code
>
> Weaver's symbol tools answer for {{names}}; pass a name as repository, or in repositories for
> find_symbols. get_symbols outlines a file, find_symbols finds where a function, type or method
> is defined (body: true adds its source), and find_references lists every use of a symbol,
> exact, from a language server. Use them before grep when you look for a definition, a file's shape or a symbol's
> callers; one call takes several files or names. They answer from the default branch as
> Weaver last mirrored it, at the commit each answer prints.{{if .SymbolWorktree}} For
> {{.RepoName}} that is not your worktree: read and edit the lines in your worktree, and grep
> for anything your branch changed.{{end}} When a tool says code intelligence is off, not ready
> or still working, {{if .SymbolWorktree}}grep{{else}}use search_code{{end}} instead.

- `agentPromptData` gains two fields, filled in `agent_session.go` where it fills
  `LinkedRepos`:
  - `SymbolRepos []string`: the names (`agentRepoName`) of the session's repository and of the
    linked repositories, in that order, that have `CodeIntelligence` set, each once.
  - `SymbolWorktree bool`: the session's own repository is one of them.
- Linked repositories exist only in home-repository mode (`pickRepo`), where the worktree is
  the home repository and the linked ones are read through Weaver. The worktree sentence is
  therefore about the session's own repository alone, and a session whose only switched-on
  repositories are linked ones falls back to `search_code`, not grep.
- The switch says the repository is listed for indexing, not that its instance is ready, which
  is why the paragraph covers the refusals.
- The golden prompt tests gain three cases (the session's repository alone, linked
  repositories alone in home-repository mode, and both) and keep the one without the section.

### The measure

"Search and read calls before the first edit", counted from a Claude Code session's transcript
(designer's call on the definitions; the item names only the measure).

- **`scripts/session-search-calls.sh <session.jsonl>…`**, a `jq` script. For each transcript it
  prints one row: the session, and the search, read and symbol calls made before the first
  edit. Subagent transcripts beside the session (`<session>/subagents/*.jsonl`) are counted
  with it, by timestamp, because a flow session delegates its reading and its edits.
  - *First edit:* the earliest `Edit`, `Write` or `NotebookEdit` tool call in the session or
    its subagents. A session with none is reported as such and left out of the summary.
  - *Search:* `Grep`, `Glob`, `search_code`, and a `Bash` call whose command runs `rg`, `grep`,
    `find` or `fd`.
  - *Read:* `Read`, `read_code`, and a `Bash` call (not already a search) whose command runs
    `cat`, `sed`, `head`, `tail` or `less`.
  - *Symbol:* `get_symbols`, `find_symbols`, `find_references`.
  - A last line gives the median of each column over the sessions given.
- **Baseline:** run it over the sessions of loom worktrees of this repository whose branch
  carries an item key: the transcripts in the directories under `~/.claude/projects/` whose
  name contains `weaver--loom-worktrees-` and `-adevt-<number>-`, last written in the 14 days
  up to 2026-12-13. That leaves out the deploy and bump sessions, which work on no item.
  Record the medians, the number of sessions counted and left out, the rule and the date in
  `docs/claude/adding-an-mcp-tool.md`, under "What the gates won't tell you", with the command.
  The session that runs the plan (not a developer subagent) repeats them in the item's closing
  comment.
  The first edit of a designed session is often its design document, so the baseline reads as
  "calls before the session first writes anything"; say so beside the numbers.
- **After:** the same command over sessions started once the host's `weaver-mcp` is rebuilt and
  the repository's switch is on. Not part of this item.
- The script needs `jq`, which no other script here uses and `mise.toml` does not pin: it
  runs on the host that holds the transcripts, and exits with a message when `jq` is missing.
- The script has no test: it is a measuring aid. Check it by hand against one transcript whose
  count is known (the ADEVT-643 session's main conversation: 62 tool calls before its first
  edit, 55 of them `Bash`).

### Docs

- `docs/ARCHITECTURE.md`: the "MCP server" section's code-tools bullet names the three tools,
  their files, the serial-per-repository rule and the stop on a repository refusal; the code
  intelligence section says the routes now have MCP tools.
- `README.md`: the tool count (22 → 25) in both places.
- `RELEASE_NOTES.md`: the tools, the prompt changes, and that the host's `weaver-mcp` binary
  must be rebuilt for loom sessions to have them.
- `docs/claude/checking-the-serena-service.md`: a step that drives the built MCP binary over
  stdio against the real service, one call per tool.
- `docs/claude/adding-an-mcp-tool.md`: the measure's command and baseline (above).
- `mcp/CLAUDE.md` needs no new rule: it names `maxDefinitionBytes`, not its value.

## Tests

In `mcp/` (a new `mcp/tool_symbols_test.go`, with `newFakeAPI` and `runTool`), for each tool:

- The requests it sends: one per target, with the query parameters the route takes, and a
  repository's requests in the order given, never two at once.
- A refusal before any request: an empty list, a blank element, 21 targets, and for
  `find_symbols` both or neither of `repositories` and `project`.
- A target failure (`path_not_found`, `symbol_ambiguous` with its candidates) does not stop
  the rest, and its line carries the API's message.
- A repository failure (`code_intelligence_warming`) sends no further request to that
  repository, says once what to do, and leaves other repositories' results whole
  (`find_symbols`).
- Every target failing is an MCP error. An empty answer is not.
- A result that stays under `maxResultChars` and names what it left out and the call that
  returns it (bodies dropped before symbols for `find_symbols`; context before files for
  `find_references`).
- `find_symbols` with `project`: only switched-on repositories are asked, the others are
  named, and a project with none on is an error.
- What is printed: name paths, ranges, the commit heading, and `find_references` output that
  prints a shared line once.

The existing tests then hold the rest: `TestToolSpecs_Consistent`,
`TestNewServer_RegistersEachToolSet`, `TestToolImpls_MatchToolsetJSON`,
`TestToolDefinitions_FitTheSizeTarget`, `TestReadOnlyTools_AreTheAssistantSetsReadTools`,
`TestPromptTools_AssistantTextsNameAssistantTools`, `TestPromptTools_AgentTextsNameAgentTools`
and `web/src/utils/assistantToolset.test.ts`.

In `api/`: the agent prompt's golden tests (the four cases under "The prompts"), a test that
`Start` fills `SymbolRepos` and `SymbolWorktree` from the repositories' switches, and the
summary test for the three new `toolTargets` rows.

## Verification

- `make test` (API, MCP, web, docs lint).
- Drive the built `weaver-mcp` over stdio (initialize, then one call per tool) against a
  running API with a real Serena instance, as `docs/claude/adding-an-mcp-tool.md` asks, and
  read the results for blanks. If no real instance can be run on this machine, drive it against
  the E2E stack's stub Serena and say in the closing comment that the real check is owed.
- No `make test-e2e`: nothing the E2E suite runs changes.

## Left to the builder

- The wording of descriptions and prompt text, within what each must say.
- The exact spacing of the printed results.
- How the shared code is split between `mcp/symbols.go` and the three tool files.
- Whether `maxSymbolTargets` is checked by a variant of `checkTargets` or a call beside it; the
  refusal text names the limit and says to split the call.
