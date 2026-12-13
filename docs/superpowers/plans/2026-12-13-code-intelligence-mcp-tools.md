# Code Intelligence MCP Tools Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Three read tools in Weaver's MCP server (`get_symbols`, `find_symbols`, `find_references`) over ADEVT-643's symbol routes, with the prompts, permission lists, docs and a measuring script that go with them.

**Architecture:** Each tool is a `mcp/tool_<name>.go` handler that calls the API through new `Client` methods in `mcp/repo_code.go` and prints text with `output`. Shared rules (the 20-target limit, serial calls per repository, stopping a repository on a refusal that is not about the target) live in `mcp/symbols.go`. The API side changes only its lists of tool names and its two prompts.

**Tech Stack:** Go (`mcp/` is its own module on `mark3labs/mcp-go`; `api/` is the API module), Go `text/template` prompts, a `jq` shell script.

**Spec:** `docs/superpowers/specs/2026-12-13-code-intelligence-mcp-tools-design.md`. Read it with this plan: it holds the routes' shapes, the error-key groups and the printed layouts.

## Global Constraints

- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-644-code-intelligence_18f0d28bfac3d487`, never the main checkout.
- Prefix every commit message with `[ADEVT-644]`. Never add a `Co-Authored-By` trailer (no hook rejects it here; the rule still holds). Commit by path, never `git add -A` or `git commit -a`.
- `mise` is not installed: run Go, Node and `make` through `nix develop -c`.
- Anything that compiles or runs tests goes through loom's queue, in the foreground, with `--mem`: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<command>'`.
- No change to the API routes, `api/internal/serenaclient` or the supervisor. If a tool cannot be built on the routes as they are, stop and report.
- Tool names, parameters and sets are fixed: `get_symbols`, `find_symbols`, `find_references`, kind `read`, sets `full`, `assistant`, `agent`, listed in `mcp/toolset.json` after `search_code`.
- `maxSymbolTargets` = 20. `maxDefinitionBytes` = 26,500 (26,000 if the final definitions fit).
- A read result is built with `output` (`mcp/budget.go`), stays under `maxResultChars`, and ends a cut result with what was left out and the call that returns it.
- Tests use `newFakeAPI` and `runTool` (`mcp/testkit_test.go`) and never call `t.Parallel()`. Copy each fake reply's fields from the response struct in `api/internal/handler/repo_code.go` and name the struct in a comment.
- Print failures as the client's error text, unchanged, through `oneLine` (`mcp/batch.go`). Print a repository passed as a UUID as that UUID.
- The model never reads raw API JSON.
- A task's file list names what it sets out to change. When a change makes a test elsewhere fail for a good reason, update that test's assertions too and say so in the report.
- The `summary_test.go` cases follow their neighbours' pattern. If `Summarize`'s existing rules print a new tool's call differently, pin what they print (it must name the repository or project and the target); do not change `Summarize`.

## Review Focus

1. **A path or name that needs URL encoding** (`Circle/Area`, `Area[1]`, `a b.go`, `x&y`): it reaches the API intact. Tests in Tasks 1 to 3 assert the decoded query value.
2. **A path written `/mcp/budget.go` or ` mcp/budget.go `, or the same target twice:** spaces and leading or trailing slashes are trimmed as `read_code` trims them, and a repeated target is asked once. Tests in Tasks 1 and 3.
3. **The very first target meets a repository refusal** (warming on the only repository): the MCP error still says to use `search_code` or retry, and one request was sent. Test in Task 1.
4. **A body larger than the result's room** (`find_symbols` with `body`): the symbol's line stays with its `path:range`, the body is dropped, and the trailer says to read the range with `read_code`. Test in Task 2.
5. **The mirror syncs between two answers of one `find_symbols` call:** a name answered at another commit than the repository heading prints its own ref and commit on its `###` line, so no range is attributed to the wrong commit. Test in Task 2.

---

### Task 1: Shared symbol code and `get_symbols`

**Files:**
- Create: `mcp/symbols.go`, `mcp/tool_get_symbols.go`, `mcp/tool_symbols_test.go`
- Modify: `mcp/repo_code.go`, `mcp/toolset.json`, `mcp/main.go` (`toolImpls`), `mcp/server_test.go` (`maxDefinitionBytes` and its comment), `mcp/tool_code_test.go` (`TestCodeAndMemoryTools_DefinitionsAreValidAndShort` gains `get_symbols`), `api/internal/assistant/types.go` (`ReadOnlyTools`), `api/internal/assistant/runner/summary.go` (`toolTargets`), `api/internal/assistant/runner/summary_test.go`, `web/src/utils/assistantRefresh.test.ts`

**Interfaces:**
- Consumes: `repoGet`, `syncedLine`, `shortCommit` (`mcp/repo_code.go`); `resolveRepository` (`mcp/refs.go`); `output`, `cutToLines` (`mcp/budget.go`); `oneLine` (`mcp/batch.go`); `rawTool` (`mcp/toolset.go`).
- Produces, in `mcp/repo_code.go` (JSON tags as in `repoCodeSymbolJSON` and `repoCodeSymbolsResponse`):

```go
type RepoSymbol struct {
	Name, NamePath, Kind string
	Path                 string  // find results only
	StartLine, EndLine   int
	Body                 *string
	Children             []RepoSymbol
}
type RepoSymbols struct {
	Ref, Commit string
	SyncedAt    *string
	Path        string
	Symbols     []RepoSymbol
	Truncated   bool
}
func (c *Client) RepoSymbols(repoID, path string) (*RepoSymbols, error) // GET …/symbols?path=
```

- Produces, in `mcp/symbols.go`:

```go
const maxSymbolTargets = 20

// checkSymbolTargets refuses 0 targets and more than maxSymbolTargets, before any request.
func checkSymbolTargets(n int, what string) error

// apiErrorKey returns the key of an error formatAPIError wrote ("error_key <key>"), "" when it has none.
func apiErrorKey(err error) string

// symbolTargetFailure reports whether err is about the target, so the next target may run.
func symbolTargetFailure(err error) bool

// symbolAnswer is one target's outcome. asked is false for a target left unsent after a stop.
type symbolAnswer[T any] struct {
	res   T
	err   error
	asked bool
}

// runSymbolTargets calls fn for targets 0..n-1 of one repository, in order, one at a time.
// It stops at the first error that is not a target failure and returns it as stop; that
// target's answer holds the error, and the targets after it have asked == false.
func runSymbolTargets[T any](n int, fn func(i int) (T, error)) (answers []symbolAnswer[T], stop error)

// symbolStopNote is the text printed once under a repository that stopped; unanswered names
// the target that met the refusal and those left unsent.
func symbolStopNote(stop error, unanswered []string) string

// symbolRange is "24-41", or "173" when start == end.
func symbolRange(start, end int) string

// cleanSymbolPath trims spaces and leading and trailing slashes, as readCodeName does.
func cleanSymbolPath(p string) string
```

- Fixed values:
  - Target-failure keys: `path_not_found`, `path_not_a_file`, `invalid_path`, `invalid_symbol_name`, `symbol_not_found`, `symbol_ambiguous`, `symbol_file_unsupported`, `symbol_answer_too_large`, `symbol_query_failed`. Every other error, keyed or not, stops the repository.
  - `checkSymbolTargets` over the limit: `"%d %s in one call; the symbol tools take at most 20, asked one after another. Split it into several calls"`.
  - `symbolStopNote`: `"Code intelligence stopped answering for this repository: " + oneLine(stop.Error()) + "\nNot answered: " + strings.Join(unanswered, ", ") + "."`, followed by `" Use search_code now, or retry in a minute."` when the key is `code_intelligence_warming`, `code_intelligence_busy` or `code_intelligence_not_ready`, then `"\n\n"`.
  - Tool definition: the description and parameter descriptions under "`get_symbols`" in the spec.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_symbols_test.go`. Add a helper `serveSymbols(api, repoID, byPath map[string]any)` that answers `codeRoute(id, "symbols")` from the request's `path` (a missing path answers 404 `path_not_found` with `writeKeyedError`) and a helper `symbolsAnswer(path string, symbols ...map[string]any) map[string]any` shaped as `repoCodeSymbolsResponse` with `codeCommit` and `codeSynced`.

```go
func TestGetSymbols_OutlinesEachFileInOrder(t *testing.T)
// files mcp/budget.go {Function cutToLines 24-41; Struct output 44-47 with child Method output/room 50-52;
// Function shortCommit 173-173} and "a b.go" (no symbols); args paths ["/mcp/budget.go", " a b.go ", "mcp/budget.go"].
// want text == exactly:
//   "# acme/weaver\n\n" +
//   "## mcp/budget.go · main (0123456) · Mirror last synced: 2026-12-03T07:30:00Z\n" +
//   "Function cutToLines 24-41\nStruct output 44-47\n  Method output/room 50-52\nFunction shortCommit 173\n\n" +
//   "## a b.go · main (0123456) · Mirror last synced: 2026-12-03T07:30:00Z\nNo symbols.\n\n"
// want requests: the repository list, then exactly two symbols requests, in that order, whose decoded
// path values are "mcp/budget.go" and "a b.go" (the repeated path is asked once).

func TestGetSymbols_OneFailureDoesNotStopTheRest(t *testing.T)
// paths ["nope.go", "mcp/budget.go"]: not an error result; contains "## nope.go\n\nFAILED: " and
// "error_key path_not_found"; the second file's outline is printed; two symbols requests.

func TestGetSymbols_ARepositoryRefusalStopsIt(t *testing.T)
// the symbols route answers 503 code_intelligence_warming for every path; paths ["a.go", "b.go", "c.go"]:
// an error result; exactly ONE symbols request; text contains
// "Code intelligence stopped answering for this repository: " and "error_key code_intelligence_warming"
// and "Not answered: a.go, b.go, c.go. Use search_code now, or retry in a minute."
// Second case: 409 code_intelligence_off after one good file: not an error result, the good file is
// printed, the note has no "retry in a minute".

func TestGetSymbols_RefusesBadBatchesBeforeAnyRequest(t *testing.T)
// no repository; no paths; a blank path; 21 paths; paths as a string. Each an error result; api.requests() is empty.
// The 21-path text contains "at most 20".

func TestGetSymbols_ManyFilesStayUnderTheLimit(t *testing.T)
// 20 files of 400 symbols each with long names: len(text) <= maxResultChars; a cut file says
// "symbols shown" and "find_symbols"; the trailer names the paths not reached and contains
// `the call that reads the rest: get_symbols {"repository":"weaver","paths":[`.

func TestGetSymbols_ATruncatedAnswerSaysSo(t *testing.T)
// "truncated": true → the file's block contains "the first 1,000".
```

In `summary_test.go`, add to `TestSummarize`'s cases: `{"get_symbols", `{"repository":"weaver","paths":["a.go"]}`, "get_symbols weaver: path → a.go"}`.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-644 mcp get_symbols" --mem 3 -- nix develop -c sh -c 'cd mcp && go test . -race -run "TestGetSymbols" 2>&1 | tail -30'`
Expected: a build failure naming `handleGetSymbols`.

- [ ] **Step 3: Implement.** In this order:
  1. `mcp/toolset.json`: `{"name": "get_symbols", "kind": "read", "sets": ["full", "assistant", "agent"]}` after `search_code`.
  2. `mcp/repo_code.go`: the types and `RepoSymbols`.
  3. `mcp/symbols.go`: the functions above.
  4. `mcp/tool_get_symbols.go`: `getSymbolsTool(string) mcp.Tool` and `handleGetSymbols`. Args `{repository string, paths []string}`. Order: bind, refuse, `apiClient`, `resolveRepository` (a failure is an error result), `runSymbolTargets` over the cleaned, de-duplicated paths, print. A failed file prints `## <path>\n\nFAILED: <oneLine(err)>\n\n`. A stop prints `symbolStopNote` after the files answered. A file that does not fit whole is cut on a line with `[Cut at the size limit: N of M symbols shown. find_symbols with path finds one by name.]`; files not reached go to `out.left` by name, with `the call that reads the rest: get_symbols <json>` as `read_code` builds its own. A truncated answer adds `The API cut this list: it holds the first 1,000 symbols.` The result is an MCP error when no file was answered.
  5. `mcp/main.go`: `"get_symbols": {getSymbolsTool, handleGetSymbols}`.
  6. `mcp/server_test.go`: `maxDefinitionBytes = 26500`, with its whole comment rewritten: the 76 tools the set replaced took 48,446 bytes, the target was half of that (24,000), and the three symbol tools of ADEVT-644 raised it.
  7. `api/internal/assistant/types.go`: add `"get_symbols"` to `ReadOnlyTools`. `summary.go`: `"get_symbols": {{key: "paths", one: "path", many: "paths"}}`. `web/src/utils/assistantRefresh.test.ts`: add `'get_symbols'` to the list of read tools at line 15.

- [ ] **Step 4: Run the tests and see them pass**

Run: `loom job run -d "ADEVT-644 mcp tests" --mem 3 -- nix develop -c sh -c 'cd mcp && go test . -race 2>&1 | tail -30'`
Run: `loom job run -d "ADEVT-644 assistant lists" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... ./internal/service/ -run "ReadOnlyTools|Summar|ToolTargets|PromptTools|AssistantSet|AlwaysAsk" 2>&1 | tail -30'`
Expected: both `ok`. `TestToolDefinitions_FitTheSizeTarget -v` logs each set's size; note the `full` figure in the report.

- [ ] **Step 5: Commit** the files above: `[ADEVT-644] MCP: get_symbols, a file's symbol outline`

---

### Task 2: `find_symbols`

**Files:**
- Create: `mcp/tool_find_symbols.go`
- Modify: `mcp/repo_code.go`, `mcp/client.go` (`SourceRepo`), `mcp/toolset.json`, `mcp/main.go`, `mcp/tool_symbols_test.go`, `mcp/tool_code_test.go` (the definitions test), `api/internal/assistant/types.go`, `api/internal/assistant/runner/summary.go`, `summary_test.go`, `web/src/utils/assistantRefresh.test.ts`

**Interfaces:**
- Consumes: Task 1's `mcp/symbols.go` and `RepoSymbol`; `resolveRepository`, `resolveProject`, `repoNamed`, `ListProjectRepos`, `parallelMap`.
- Produces:

```go
// mcp/client.go: SourceRepo gains
CodeIntelligence bool `json:"code_intelligence"`

// mcp/repo_code.go (fields as repoCodeFindResponse)
type RepoSymbolMatches struct {
	Ref, Commit string
	SyncedAt    *string
	Symbols     []RepoSymbol
	Truncated   bool
}
// GET …/symbols/find?name=&path=&body=true&substring=true (path, body and substring sent only when set)
func (c *Client) RepoFindSymbols(repoID, name, path string, body, substring bool) (*RepoSymbolMatches, error)
```

- Args: `{names []string, repositories []string, project string, path string, body bool, substring bool}`.
- Fixed behaviour:
  - Refuse before any request: no names, a blank name, both `repositories` and `project`, neither, and `len(names) * len(repositories) > 20`. With `project`, check `len(names) * (switched-on repositories)` after listing them and before the first symbol request.
  - With `project`: ask only repositories with `CodeIntelligence`; print `Code intelligence is off for: a, b.\n\n` before the first repository when some are off; when none is on, an error result: `project <ref> has no repository with code intelligence on; use search_code`.
  - A repeated name is asked once.
  - With `repositories`: ask every one resolved (each once); an unresolved name prints `FAILED <name>: <err>` at the top, as `search_code` does.
  - Repositories run through `parallelMap`; each repository's names through `runSymbolTargets`.
  - Layout per repository, as the spec's `find_symbols` block. The heading is `## <label> · <ref> (<short commit>) · <syncedLine>` from the first answered name, or `## <label>` when none was. One summary line per name: `- "Total": 1 symbol`, `- "Nope": no symbols`, `- "Area": FAILED: <oneLine(err)>`. A truncated name appends `; the API cut the list at 100: narrow with path or give a fuller name path`. Then `symbolStopNote` if the repository stopped, then one section per name that has symbols.
  - A section is `### "<name>"`, then per symbol `<Kind> <name_path> · <path>:<symbolRange>`, and with a body its lines as `%6d\t%s` numbered from `start_line`. When the name's answer has another commit than the heading's, the section line is `### "<name>" · <ref> (<short commit>)`.
  - When `body` was asked, the answer is truncated and a symbol has no body, its line ends ` (body left out by the API: read_code this range)`.
  - Room: add a section with bodies; if it does not fit, without bodies (count them); if that does not fit, leave the name out with `out.left("<label>: \"<name>\" (N symbols) not shown")`. Dropped bodies add `out.left("the bodies of N symbols, to fit: read the ranges shown with read_code")`, and any cut adds `out.left("to see more: narrow with path, ask for fewer names, or read a range shown with read_code")`.
  - An MCP error when no name was answered in any repository.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_symbols_test.go`, with a helper `serveFindSymbols(api, repoID, byName map[string]any)` keyed on the request's `name` (an unknown name answers an empty `symbols` list), shaped as `repoCodeFindResponse`.

```go
func TestFindSymbols_TwoNamesOverTwoRepositories(t *testing.T)
// names ["Total", "Circle/Area"], repositories ["weaver", "loom"]: four find requests, the two of each
// repository in the order given; decoded name values intact ("Circle/Area"); no body or substring
// parameter sent. Text contains "## acme/weaver · main (0123456) · Mirror last synced: 2026-12-03T07:30:00Z\n",
// `- "Total": 1 symbol`, `- "Circle/Area": no symbols`, "### \"Total\"\nFunction Total · pkg/shapes/shapes.go:32-38\n".

func TestFindSymbols_BodyPathAndSubstringAreSent(t *testing.T)
// body: true, substring: true, path "pkg/": the request carries body=true, substring=true, path=pkg/;
// a symbol with body "func Total() {\n\treturn 1\n}" at 32-34 prints "    32\tfunc Total() {\n    33\t\treturn 1\n    34\t}\n".

func TestFindSymbols_ProjectAsksOnlySwitchedOnRepositories(t *testing.T)
// api.projects("acme/TF"); the project's repositories: weaver (code_intelligence true), loom (false).
// One find request, to weaver. Text contains "Code intelligence is off for: acme/loom.".
// Second case: both off → an error result containing "has no repository with code intelligence on; use search_code", no find request.

func TestFindSymbols_OneFailureDoesNotStopTheRest(t *testing.T)
// "Area" answers 409 symbol_ambiguous with message "More than one symbol matches that name: Area[0], Area[1]."
// then "Total" answers: `- "Area": FAILED: More than one symbol matches that name: Area[0], Area[1]. (HTTP 409, error_key symbol_ambiguous`
// is in the text and Total's section is printed.

func TestFindSymbols_ARepositoryRefusalStopsOnlyThatRepository(t *testing.T)
// weaver answers 503 code_intelligence_warming, loom answers; names ["A", "B"]: one request to weaver,
// two to loom; not an error result; weaver's block has the stop note with "Not answered: A, B."; loom's results are whole.

func TestFindSymbols_RefusesBadBatchesBeforeAnyRequest(t *testing.T)
// no names; a blank name; repositories and project together; neither; 7 names × 3 repositories; names as a string.

func TestFindSymbols_BodiesAreDroppedBeforeSymbols(t *testing.T)
// 3 names, each 10 symbols with a 3,000-character body: len(text) <= maxResultChars; every symbol line
// with its path:range is present for the names shown; the trailer contains "the bodies of" and "read_code".

func TestFindSymbols_ABodyLargerThanTheRoom(t *testing.T) // Review Focus 4
// one symbol with a 60,000-character body: its "Function Big · big.go:1-900" line is present, the body is not,
// the trailer says to read the range with read_code.

func TestFindSymbols_ACommitThatMovesMidCall(t *testing.T) // Review Focus 5
// "A" answers at codeCommit, "B" at "fedcba9876543210…": B's section line is `### "B" · main (fedcba9)`; A's has no commit.

func TestFindSymbols_ATruncatedAnswerSaysSo(t *testing.T)
// truncated: true → the name's summary line contains "the API cut the list at 100".
```

`summary_test.go` case: `{"find_symbols", `{"project":"TF","names":["Total"]}`, "find_symbols TF: name → Total"}`.

- [ ] **Step 2: Run and see them fail** (build failure naming `handleFindSymbols`): `loom job run -d "ADEVT-644 mcp find_symbols" --mem 3 -- nix develop -c sh -c 'cd mcp && go test . -race -run "TestFindSymbols" 2>&1 | tail -30'`

- [ ] **Step 3: Implement**: the `toolset.json` entry after `get_symbols`, `SourceRepo.CodeIntelligence`, `RepoSymbolMatches` and `RepoFindSymbols`, `mcp/tool_find_symbols.go` (`findSymbolsTool`, `handleFindSymbols`; definition text from the spec), the `toolImpls` row, `"find_symbols"` in `ReadOnlyTools`, `"find_symbols": {{key: "names", one: "name", many: "names"}}` in `toolTargets`, and the web test's list.

- [ ] **Step 4: Run the tests and see them pass** with the two commands of Task 1 Step 4.

- [ ] **Step 5: Commit**: `[ADEVT-644] MCP: find_symbols, where a symbol is defined`

---

### Task 3: `find_references`

**Files:**
- Create: `mcp/tool_find_references.go`
- Modify: `mcp/repo_code.go`, `mcp/toolset.json`, `mcp/main.go`, `mcp/tool_symbols_test.go`, `mcp/tool_code_test.go` (the definitions test), `api/internal/assistant/types.go`, `api/internal/assistant/runner/summary.go`, `summary_test.go`, `web/src/utils/assistantRefresh.test.ts`

**Interfaces:**
- Consumes: Task 1's `mcp/symbols.go`.
- Produces, in `mcp/repo_code.go` (fields as `repoCodeReferenceJSON`, `repoCodeEnclosingJSON`, `repoCodeReferencesResponse`):

```go
type RepoEnclosingSymbol struct {
	NamePath, Kind     string
	StartLine, EndLine int
}
type RepoReference struct {
	Path                        string
	Line                        int
	Text                        string
	ContextBefore, ContextAfter []string
	Symbol                      *RepoEnclosingSymbol // nil outside any symbol
}
type RepoReferences struct {
	Ref, Commit string
	SyncedAt    *string
	References  []RepoReference
	Truncated   bool
}
func (c *Client) RepoSymbolReferences(repoID, name, path string) (*RepoReferences, error) // GET …/symbols/references?name=&path=
```

- Args: `{repository string, symbols []{name string, path string}}`. A target is one symbol; a repeated `{name, path}` is asked once; `path` goes through `cleanSymbolPath`.
- Fixed layout (this refines the spec's sample: the enclosing symbols are an index above the lines, so a line two references share prints once per file):

```
# acme/weaver

## Total (pkg/shapes/shapes.go) · main (0123456) · Mirror last synced: 2026-12-03T07:30:00Z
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

  - Per file: one index line per enclosing symbol in order of its first reference (`<lines joined ", "> in <Kind> <name_path> (<symbolRange>)`, or `<lines> at the top level`), then the file's lines merged by number, the reference mark winning over context, with `--` between lines that are not adjacent, as `searchCodeFormat` prints them.
  - Count line: `1 reference in 1 file.` / `N references in M files.`; `No references.` for none. A truncated answer adds `The API cut this list: it holds the first 200 references.`
  - A failed symbol prints `## <name> (<path>)\n\nFAILED: <oneLine(err)>\n\n`.
  - Room: add a file with context; if it does not fit, without its context lines (count the files); then leave files out, named, as `search_code` names them. Notes: `out.left("the context of N files, to fit (their reference lines are shown)")`, `out.left("<name>: N files with references not shown: a, b …")`. Symbols not reached: `out.left("the call that returns the rest: find_references <json>")`.
  - An MCP error when no symbol was answered.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_symbols_test.go`, with a helper `serveReferences(api, repoID, byName map[string]any)` shaped as `repoCodeReferencesResponse`.

```go
func TestFindReferences_GroupsByFileAndPrintsASharedLineOnce(t *testing.T)
// the answer above (three references; line 12 is context of the first and a reference itself):
// text == exactly the block above (with codeSynced); "12" appears once as "12:" and never as "12-".
// One references request whose decoded values are name "Total", path "pkg/shapes/shapes.go".

func TestFindReferences_SeveralSymbolsInOrderOneAtATime(t *testing.T)
// symbols [{Total, /pkg/shapes/shapes.go}, {Circle/Area, pkg/shapes/shapes.go}, {Total, pkg/shapes/shapes.go}]:
// two requests, in order (the repeat is asked once, the leading slash trimmed); name "Circle/Area" intact.

func TestFindReferences_OneFailureDoesNotStopTheRest(t *testing.T)
// first symbol answers 404 symbol_not_found: "## Nope (a.go)\n\nFAILED: " + "error_key symbol_not_found"; the second prints.

func TestFindReferences_ARepositoryRefusalStopsIt(t *testing.T)
// 503 code_intelligence_busy on the first of three: one request, an error result,
// "Not answered: A (a.go), B (b.go), C (c.go). Use search_code now, or retry in a minute."

func TestFindReferences_RefusesBadBatchesBeforeAnyRequest(t *testing.T)
// no repository; no symbols; a symbol without name; one without path; 21 symbols; symbols as a string.

func TestFindReferences_ContextIsDroppedBeforeFiles(t *testing.T)
// 200 references over 60 files with long context lines: len(text) <= maxResultChars; the trailer contains
// "the context of" or names the files not shown; no reference line of a shown file is missing.

func TestFindReferences_NoneAndTruncated(t *testing.T)
// an empty list prints "No references." and is not an error; truncated: true prints "the first 200 references".
```

`summary_test.go` case: `{"find_references", `{"repository":"weaver","symbols":[{"name":"Total","path":"a.go"}]}`, "find_references weaver: name → Total, path → a.go"}`.

- [ ] **Step 2: Run and see them fail**: `loom job run -d "ADEVT-644 mcp find_references" --mem 3 -- nix develop -c sh -c 'cd mcp && go test . -race -run "TestFindReferences" 2>&1 | tail -30'`

- [ ] **Step 3: Implement**: the `toolset.json` entry after `find_symbols`, the types and `RepoSymbolReferences`, `mcp/tool_find_references.go` (`findReferencesTool`, `handleFindReferences`; definition text from the spec), the `toolImpls` row, `"find_references"` in `ReadOnlyTools`, `"find_references": {{key: "symbols", one: "symbol", many: "symbols"}}` in `toolTargets`, and the web test's list. If `full` passes 26,500 bytes, shorten the three new descriptions; if it fits 26,000, set `maxDefinitionBytes` to 26000.

- [ ] **Step 4: Run the tests and see them pass** with the two commands of Task 1 Step 4, the first with `-v -run "TestToolDefinitions|TestFindReferences|TestToolSpecs|TestNewServer|TestToolImpls"` once more to read the three sets' sizes. Put the sizes in the report.

- [ ] **Step 5: Commit**: `[ADEVT-644] MCP: find_references, every use of a symbol`

---

### Task 4: The prompts

**Files:**
- Modify: `api/internal/service/assistant_prompt.tmpl`, `api/internal/service/agent_prompt.tmpl`, `api/internal/service/agent_prompt.go` (`agentPromptData`), `api/internal/service/agent_session.go` (where `LinkedRepos` is filled, near line 696), `api/internal/service/agent_prompt_test.go`, `api/internal/service/agent_session_test.go`

**Interfaces:**
- Consumes: the three tool names in `mcp/toolset.json` (`TestPromptTools_*` hold the prompts to them).
- Produces, on `agentPromptData`:

```go
// SymbolRepos names the session's repository and the linked repositories, in that order and
// each once, whose code intelligence switch is on; SymbolWorktree says the session's own
// repository is one of them.
SymbolRepos    []string
SymbolWorktree bool
```

- Fixed copy. `assistant_prompt.tmpl`, a bullet after the one that names `read_code` and `search_code`:

```
- For a symbol in a repository's code: get_symbols outlines a file, find_symbols finds where a function, type or method is defined (body: true adds its source), and find_references lists every use, exact, from a language server. Prefer them to search_code when you know a name or a file. They answer from the default branch, for repositories with code intelligence on; when one says it is off, not ready or still working, or for text that is not a symbol name (strings, comments, config, docs), use search_code.
```

  `agent_prompt.tmpl`, a section between "Repositories" and "Labels", only when `.SymbolRepos` is not empty, with the names joined by `, `:

```
## Finding code

Weaver's symbol tools answer for <names>; pass a name as repository, or in repositories for find_symbols. get_symbols outlines a file, find_symbols finds where a function, type or method is defined (body: true adds its source), and find_references lists every use of a symbol, exact, from a language server. Use them before grep when you look for a definition, a file's shape or a symbol's callers; one call takes several files or names. They answer from the default branch as Weaver last mirrored it, at the commit each answer prints.<if SymbolWorktree> For <RepoName> that is not your worktree: read and edit the lines in your worktree, and grep for anything your branch changed.</if> When a tool says code intelligence is off, not ready or still working, <grep | use search_code> instead.
```

  The last sentence ends `grep instead.` when `SymbolWorktree`, else `use search_code instead.` The section has one blank line either side in every combination with the Repositories and Labels sections, as `TestRenderAgentPrompt_HomeRepo` checks for its own.

- [ ] **Step 1: Write the failing tests.**

```go
// agent_prompt_test.go
func TestRenderAgentPrompt_FindingCode(t *testing.T)
// 1. goldenPromptData() unchanged: no "## Finding code".
// 2. SymbolRepos ["acme/weaver"], SymbolWorktree true: contains
//    "\n\n## Finding code\n\nWeaver's symbol tools answer for acme/weaver; pass a name as repository, or in repositories for find_symbols. " and
//    " For acme/weaver that is not your worktree: read and edit the lines in your worktree, and grep for anything your branch changed. When a tool says code intelligence is off, not ready or still working, grep instead.\n\n## Labels\n".
// 3. HomeRepo true, RepoName "acme/home", LinkedRepos a and b, SymbolRepos ["acme/a", "acme/b"], SymbolWorktree false:
//    contains "answer for acme/a, acme/b; pass a name as repository, or in repositories for find_symbols.", lacks "your worktree", contains "use search_code instead.\n\n## Labels\n",
//    and the section follows the Repositories list ("- acme/b\n\n## Finding code\n").
// 4. As 3 with SymbolRepos ["acme/home", "acme/a"], SymbolWorktree true: contains " For acme/home that is not your worktree" and "grep instead.".
// 5. Labels nil with the section: the prompt has no "\n\n\n".

// agent_session_test.go, modelled on TestStart_HomeRepoFallback and TestAgentStart_PromptNamesLabels
func TestAgentStart_PromptNamesSymbolRepos(t *testing.T)
// a linked repository with CodeIntelligence true: the prompt sent to loom contains "## Finding code" and that repository's name;
// with the switch false: it does not. In home-repository mode with the home repository off and one linked repository on:
// the prompt names the linked one and says "use search_code instead."
```

- [ ] **Step 2: Run and see them fail**: `loom job run -d "ADEVT-644 prompts" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "RenderAgentPrompt|AgentStart_Prompt|Start_HomeRepo|PromptTools" 2>&1 | tail -30'`

- [ ] **Step 3: Implement** the two fields, the fill in `agent_session.go` (the session's repository first, then `picked.Linked`, skipping one already named), and the two template changes. `TestRenderAgentPrompt_Golden` must pass unchanged.

- [ ] **Step 4: Run the tests and see them pass** with the command of Step 2, then the whole package: `loom job run -d "ADEVT-644 service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ 2>&1 | tail -30'`

- [ ] **Step 5: Commit**: `[ADEVT-644] Prompts: when to use the symbol tools`

---

### Task 5: Docs for the tools

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `README.md`, `RELEASE_NOTES.md`, `docs/claude/checking-the-serena-service.md`

**Interfaces:**
- Consumes: the tools and prompts as Tasks 1 to 4 built them. Read the merged code before writing; describe what it does, not what this plan says.

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** In the "MCP server" section, after the bullet on `read_code` and `search_code` (near line 1157), a bullet for `get_symbols`, `find_symbols` and `find_references`: their files, the routes they call, that a repository's targets are asked one at a time because the API serves one call per repository, the 20-target limit, and that a refusal that is not about the target stops that repository. In "Code intelligence" (near line 161), one sentence that the routes have MCP tools and where. Both prompts' new text gets a clause where the document describes each prompt.
- [ ] **Step 2: `README.md`.** The tool count at lines 84 and 137 becomes 25, and the list of what the tools reach gains code symbols.
- [ ] **Step 3: `RELEASE_NOTES.md`.** One entry under "New Features": the three tools and what each takes; that they answer from the default branch for repositories with code intelligence on; that the assistant runs them without approval; the agent prompt's new section; and that the loom host's `weaver-mcp` binary must be rebuilt for agent sessions to have them.
- [ ] **Step 4: `docs/claude/checking-the-serena-service.md`.** A step after step 10 ("Check the API routes"): drive the built `weaver-mcp` over stdio against that API (`WEAVER_URL`, `WEAVER_API_KEY`; the MCP `initialize` request, the `notifications/initialized` notification, then one `tools/call` per symbol tool on a file of the repository), done when each prints the instance's short commit and no blank where a name or range belongs. Renumber the teardown step.
- [ ] **Step 5: Run the docs lint**: `loom job run -d "ADEVT-644 docs lint" --mem 3 -- nix develop -c make lint-docs`. Expected: it passes.
- [ ] **Step 6: Commit**: `[ADEVT-644] Docs: the symbol tools`

---

### Task 6: The measure

**Files:**
- Create: `scripts/session-search-calls.sh`
- Modify: `docs/claude/adding-an-mcp-tool.md` ("What the gates won't tell you")

**Interfaces:**
- Produces: `scripts/session-search-calls.sh [-v] <session.jsonl>…`
  - A Claude Code transcript is JSON lines. A tool call is an element of `.message.content` with `.type == "tool_use"`, in a line with `.type == "assistant"` and a `.timestamp`; its `.name` is the tool and `.input.command` a `Bash` call's command. A session's subagents are the files `<dir>/<session id>/subagents/*.jsonl` beside `<dir>/<session id>.jsonl`; count them with the session.
  - *First edit:* the earliest call, by timestamp, named `Edit`, `Write` or `NotebookEdit`.
  - Each call before it counts once, as the first class that matches:
    - *symbol:* a name ending `get_symbols`, `find_symbols` or `find_references`.
    - *search:* `Grep`, `Glob`, a name ending `search_code`, or a `Bash` command in which `rg`, `grep`, `find` or `fd` stands as a word.
    - *read:* `Read`, a name ending `read_code`, or a `Bash` command in which `cat`, `sed`, `head`, `tail` or `less` stands as a word.
  - Output, tab-separated, one header line, one line per session (`session`, `search`, `read`, `symbol`), then `median` over the sessions that have an edit, then `counted N, no edit M`. A session with no edit prints `-` in the three columns.
  - `-v` also prints each counted call to stderr: its class and the first 80 characters of its command or its tool name.
  - Without `jq` on `PATH`, or without arguments, it prints what it needs and exits 2. It reads transcripts and writes nothing.

- [ ] **Step 1: Write the script.** `set -euo pipefail`, `jq` for the parsing, POSIX `sort` for the medians.
- [ ] **Step 2: Check it by hand** on the ADEVT-643 session, whose main conversation made 62 tool calls before its first edit, 55 of them `Bash`: `scripts/session-search-calls.sh -v ~/.claude/projects/-tb-Source-Personal-weaver--loom-worktrees-aidanb-adevt-643-code-intelligence-18f0c6d557c58177/736fc3ae-f006-4c6f-9fc0-d57f53ba9378.jsonl`. Read the `-v` lines: every line classed search or read is one, and ten `Bash` commands picked from the transcript that are neither are not counted. Fix the patterns until that holds. Run `bash -n` on the script.
- [ ] **Step 3: Take the baseline.** The sessions: `find ~/.claude/projects -maxdepth 2 -name '*.jsonl' -path '*weaver--loom-worktrees-*-adevt-[0-9]*' -newermt 2026-11-29 ! -newermt 2026-12-14`. Run the script over them and keep the last two lines.
- [ ] **Step 4: Record it** in `docs/claude/adding-an-mcp-tool.md`, under "What the gates won't tell you", after the paragraph on measuring calls per user message: what the script counts, the `find` command, the baseline (medians, sessions counted and without an edit, the date 2026-12-13), that a designed session's first edit is often its design document, and that the "after" figure needs the host's `weaver-mcp` rebuilt and the repository's switch on. Run `nix develop -c make lint-docs` through the queue as in Task 5.
- [ ] **Step 5: Commit**: `[ADEVT-644] Measure: search and read calls before a session's first edit`. Put the baseline's two lines in the report, for the item's closing comment.

---

## After the tasks (the session that runs the plan)

- `make test` on the finished branch: `loom job run -d "ADEVT-644 make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test`.
- Drive the built `weaver-mcp` over stdio against a running API with a real Serena instance, one call per tool, and read the results for blanks. If no real instance can be run on this machine, drive it against the E2E stack's stub Serena and say in the closing comment that the real check is owed.
- A whole-branch review, then the closing comment on ADEVT-644 with the summary, the branch, the definition sizes, the baseline and the note that the loom host's `weaver-mcp` binary must be rebuilt.
