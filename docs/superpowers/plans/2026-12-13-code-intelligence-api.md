# Code intelligence API over Serena: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Three read-only routes under `/api/v1/repositories/{repoId}/`: `/symbols`,
`/symbols/find` and `/symbols/references`. They answer from the repository's Serena instance
behind the code routes' visibility rule, with keyed errors, a 10 s deadline and capped results.

**Architecture:** A new package `api/internal/serenaclient` talks to the ADEVT-642 supervisor
over MCP. It uses mcp-go, opens one session per call, and wraps the HTTP client to read
`X-Weaver-Commit` and the supervisor's own errors. It parses Serena 2.1.0's text into
`model.CodeSymbol*` types, holds one slot per repository, and keeps a slot whose call outlived
its deadline. `RepoCodeService` gains an optional `RepoCodeSymbols` dependency and three methods
that run the existing visibility and mirror checks first. `RepoCodeHandler` gains three
handlers. An E2E stub stands in for the supervisor.

**Tech Stack:**
- Go, chi, zerolog, `github.com/mark3labs/mcp-go` v0.44.0 (already in `api/go.mod`: `client`,
  `client/transport`, `mcp`, and `server` in tests)
- Playwright, and a dependency-free Node stub
- i18next locale files

**Spec:** `docs/superpowers/specs/2026-12-13-code-intelligence-api-design.md` (approved). Read
it first: its Constraints quote Serena's exact formats, and its error table is the contract.

## Global Constraints

- **Pins.** Serena is pinned at 2.1.0. Fixtures are recorded from it, in
  `/tb/tmp/adevt-643-serena-fixtures/`, and Task 1 copies them in. mcp-go stays at v0.44.0; add
  no new Go or npm dependency.
- **Deadline and hold.** The deadline is 10 s per call (slot wait, session open and tool call).
  The hold bound is 245 s.
- **Caps.** Overview 1,000 entries. Find 100 symbols and 256 KiB of bodies (262,144 bytes).
  References 200. `max_answer_chars: 1000000` on every tool call. Responses are read up to
  4 MiB (4,194,304 bytes), and up to 4 KiB of an error body is kept.
- **`Retry-After`.** 10 for `code_intelligence_busy`, 30 for `code_intelligence_warming` and
  `code_intelligence_not_ready`.
- **Lines.** API lines are 1-based and inclusive: Serena's 0-based number + 1.
- **Error keys.** These 13 are new: `code_intelligence_unavailable`, `code_intelligence_busy`,
  `code_intelligence_warming`, `code_intelligence_off`, `code_intelligence_not_ready`,
  `code_intelligence_unsupported`, `path_not_a_file`, `symbol_not_found`, `symbol_ambiguous`,
  `symbol_file_unsupported`, `symbol_answer_too_large`, `symbol_query_failed` and
  `invalid_symbol_name`. Each goes in all nine locale files: `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`.
- **Commits.** Prefix every commit message with `[ADEVT-643]`. Never add a `Co-Authored-By`
  trailer: `.githooks/commit-msg` rejects it. Stage by path (`git add <paths>`), never
  `git add -A`.
- **Running things.** Go and npm run through `nix develop -c …` (this machine has no mise). Every
  build or test goes through loom's queue in the foreground: `loom job run --mem 3 -d "<what>" --
  nix develop -c sh -c '<cmd>'`. Use `--mem 4` for web, and `--lock weaver-e2e --mem 4` for
  `make test-e2e`.
- **Paths.** Edit only under this worktree:
  `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-643-code-intelligence_18f0c6d557c58177`.
- **Go rules (`api/CLAUDE.md`).** `context.Context` comes first. Wrap every error with context
  (`%w`). Log only through `log.Ctx(ctx)`. Use no package-level mutable state. Declare interfaces
  in the consuming package. Hold each package to 80% coverage. Wire chi in handler tests that
  read URL params.
- **Change nothing in** `api/internal/codeintel` or `api/cmd/serena`.

## Review Focus

1. **A `name` with `/`, `[i]` or a leading `/`** (`Circle/area`, `Area[1]`, `/Circle`),
   URL-encoded by the caller, reaches Serena exactly as written. Test: Task 5,
   `TestRepoCodeHandler_SymbolNameEncoding`.
2. **A `path` given as `./pkg/a.go`, or a directory with a trailing slash for find,** reaches
   Serena in the cleaned form the mirror reader returns, and the overview echoes the cleaned
   path. Test: Task 4, `TestRepoCodeSymbols_PassesCleanedPath`.
3. **A repository whose slot is held never slows another repository.** Test: Task 3,
   `TestClient_HoldIsPerRepository`.
4. **Find results spanning files with equal start lines sort the same way every run:** by path,
   then start line, then `name_path`. Test: Task 2, `TestClient_FindOrderIsStable`.
5. **A reference snippet line whose text is empty or contains `:`** keeps its text exactly. The
   TypeScript fixture has `...   1:`, and Go has `fmt.Println(` lines. Test: Task 1,
   `TestParseReferences_SnippetText`.

---

### Task 1: Symbol types, Serena's answer parser and the recorded fixtures

**Files:**
- Modify: `api/internal/model/repo_code.go` (append the types below)
- Create: `api/internal/serenaclient/errors.go`
- Create: `api/internal/serenaclient/parse.go`
- Create: `api/internal/serenaclient/parse_test.go`
- Create: `api/internal/serenaclient/record_test.go`
- Create: `api/internal/serenaclient/testdata/serena-2.1.0/`, holding:
  - the 23 fixture `*.json` files from `/tb/tmp/adevt-643-serena-fixtures/`
  - `repos/go`, `repos/typescript` and `repos/python`, from that directory's `repo-go`,
    `repo-typescript` and `repo-python`
  - `config/`, from its `config/`
  - a new `README.md`
- Create: `api/internal/serenaclient/CLAUDE.md`
- Modify: `docs/claude/checking-the-serena-service.md` (a "Serena version bump" step)

**Interfaces:**
- Produces, in `model` (no JSON tags, like the other `Code*` types):

  ```go
  // CodeSymbol is a symbol a language server found. Lines are 1-based and inclusive.
  type CodeSymbol struct {
      Name      string       // the symbol's own name, without an overload index
      NamePath  string       // Serena's name path, e.g. "Circle/scale[1]"
      Kind      string       // the LSP kind name Serena gives ("Function", "Method", ...)
      Path      string       // repository-relative file; "" for a member (it shares its parent's)
      StartLine int
      EndLine   int
      Body      *string      // nil unless asked for
      Children  []CodeSymbol // members; nil when none
  }
  type CodeSymbolQuery struct {
      Name, Path      string // Path: "" (whole repository), a file or a directory
      Body, Substring bool
  }
  type CodeSymbolOverview struct { Commit, Path string; Symbols []CodeSymbol; Truncated bool } // Path: the file asked about
  type CodeSymbolMatches struct { Commit string; Symbols []CodeSymbol; Truncated bool }
  type CodeSymbolReference struct {
      Path          string
      Line          int
      Text          string
      Before, After []string    // the snippet's context lines, never nil
      Symbol        *CodeSymbol // the enclosing symbol (no Path, no Children); nil outside any
  }
  type CodeSymbolReferences struct { Commit string; References []CodeSymbolReference; Truncated bool }
  ```

- Produces, in `serenaclient` (`errors.go`):

  ```go
  var (
      ErrUnavailable     = errors.New("code intelligence is not available")
      ErrBusy            = errors.New("code intelligence is busy")
      ErrWarming         = errors.New("code intelligence is still working on an earlier query")
      ErrNotReady        = errors.New("code intelligence is not ready")
      ErrUnsupported     = errors.New("no supported language in this repository")
      ErrPathNotFound    = errors.New("path not found")
      ErrSymbolNotFound  = errors.New("symbol not found")
      ErrAmbiguous       = errors.New("several symbols match")
      ErrFileUnsupported = errors.New("no language server reads this file")
      ErrTooLarge        = errors.New("answer too large")
      ErrQuery           = errors.New("query failed")
      ErrBadAnswer       = errors.New("unrecognised answer from serena")
  )
  type NotReadyError struct{ State string }       // Is(ErrNotReady)
  type AmbiguousError struct{ Candidates []string } // Is(ErrAmbiguous); name paths, in Serena's order
  type QueryError struct{ Text string }           // Is(ErrQuery); Serena's text, prefix and checkout path removed
  ```

  Each type implements `Error()` and `Is(target error) bool`.
- Produces, in `serenaclient` (`parse.go`, unexported, used by Task 2):
  - `parseSymbols(text string) ([]model.CodeSymbol, error)`
  - `parseReferences(text string) ([]model.CodeSymbolReference, error)`
  - `classifyToolError(text string, repoID uuid.UUID) error`

- [ ] **Step 1: Copy the fixtures in and write the README**

  Copy as listed under Files. `README.md` says:
  - which Serena version and language servers recorded them (the spec's Constraints);
  - that `config/` holds the exact `serena_config.yml`, context file and per-language
    `project.yml` used;
  - how to re-record: start `serena start-mcp-server --transport streamable-http --host
    127.0.0.1 --port <p> --project <repos/X> --context config/weaver-context.yml` with
    `SERENA_HOME` holding `config/serena_config.yml`, and the matching
    `config/project-X.yml` copied to `<repos/X>/.serena/project.yml`; then run
    `SERENA_RECORD_URL=http://127.0.0.1:<p>/mcp SERENA_RECORD_PREFIX=<go-|typescript-|python->
    go test ./internal/serenaclient/ -run TestRecordFixtures`;
  - that the Go repository under `repos/` is test data, never built: Go skips `testdata`.

- [ ] **Step 2: Write the failing parser tests in `parse_test.go`**

  A helper `fixture(t, name) (text string, isError bool)` reads
  `testdata/serena-2.1.0/<name>.json`. The tests:

  ```go
  func TestParseSymbols_GoOverview(t *testing.T)
  // go-overview: 8 symbols. [0] = {Name "Shape", NamePath "Shape", Kind "Interface",
  //   Path "pkg/shapes/shapes.go", StartLine 7, EndLine 9,
  //   Children [{Name "Area", NamePath "Shape/Area", Kind "Method", StartLine 8, EndLine 8}]}.
  //   [2] = {Name "Area", NamePath "Area[0]", Kind "Method", StartLine 17, EndLine 19, Children nil}.
  //   [7] = {Name "DefaultCircle", Kind "Variable", StartLine 42, EndLine 42}. Every Body is nil.
  func TestParseSymbols_TypeScriptOverviewSortedByLine(t *testing.T)
  // typescript-overview (Serena lists by name): NamePaths in order Shape(1-3), Circle(5-17),
  //   total(19-20), Unit(22-25), Geometry(27-31).
  //   Circle's children in order: constructor(6-6, Kind "Constructor"), radius(6-6, "Property"),
  //   area(8-10, NamePath "Circle/area"), scale(12-12, "Circle/scale[0]"),
  //   scale(13-13, "Circle/scale[1]"), scale(14-16, "Circle/scale[2]").
  //   Unit's children: Metre(23) then Foot(24). total's child: "shapes.reduce() callback"(20).
  func TestParseSymbols_PythonOverview(t *testing.T)
  // python-overview: UNIT(5), Shape(8-15) with children area(11-12) and Meta(14-15, Kind "Class"),
  //   Circle(18-27) with radius(20), area(22-23), diameter(25-27), and total(30-31) with child shapes(30).
  func TestParseSymbols_EmptyFile(t *testing.T)        // python-overview-empty and go-find-none: len 0, nil error
  func TestParseSymbols_Bodies(t *testing.T)
  // go-find-body: one symbol, Body "func Total(shapes ...Shape) float64 {\n\tsum := 0.0\n…}" (full
  //   text from the fixture), lines 32-38. typescript-find-body-overloads: three symbols
  //   "Circle/scale[0]"…[2], Name "scale", the first with Body "scale(by: number): Circle".
  func TestParseSymbols_Directory(t *testing.T)        // go-overview-directory parses; the "pkg" Package symbol is lines 1-1
  func TestParseReferences_Go(t *testing.T)
  // go-references, sorted by (path, line): main.go:10 "\tc := shapes.Circle{Radius: 2}",
  //   Before ["func main() {"], After ["\tfmt.Println(shapes.Total(c, &shapes.Square{Side: 3}))"],
  //   Symbol {NamePath "main", Kind "Function", 9-13}; pkg/shapes/shapes.go:17, Before
  //   ["// Area returns the circle's area."], Symbol {NamePath "Area[0]", Kind "Method", 17-19};
  //   pkg/shapes/shapes.go:42 Text "var DefaultCircle = Circle{Radius: Unit}", Before [""], After [""].
  func TestParseReferences_FileLevelHasNoSymbol(t *testing.T)
  // typescript-references-file-level: src/main.ts:1 "import { Circle, total } from './shapes'"
  //   (Before [] not nil, After [""]) and src/main.ts:4 "console.log(total([c]), c.area(), c.scale(2))"
  //   (Before ["const c = new Circle(2)"], After [""]); both Symbol == nil.
  func TestParseReferences_SnippetText(t *testing.T)   // Review Focus 5: empty context text and ':' inside text survive
  func TestParse_TooLong(t *testing.T)                 // go-find-too-long → ErrTooLarge; go-references-too-long → ErrTooLarge
  func TestParse_BadAnswers(t *testing.T)
  // each → errors.Is(err, ErrBadAnswer): "hello"; "{}" to parseSymbols; a symbol without body_location;
  //   one with "start_line": null; parseReferences given "[]"; a snippet with no "  >" line;
  //   a snippet with two "  >" lines.
  func TestClassifyToolError(t *testing.T)
  // go-find-missing-path → ErrPathNotFound; go-references-not-found → ErrSymbolNotFound;
  //   go-references-ambiguous → *AmbiguousError{Candidates ["Shape/Area","Area[0]","Area[1]"]};
  //   python-references-ambiguous → ["Shape/area","Circle/area"];
  //   go-find-unsupported-file and the text "Error executing tool get_symbols_overview: ValueError:
  //   Cannot extract symbols from file go.mod. Active language servers: ['go']" → ErrFileUnsupported;
  //   go-find-outside-root → *QueryError with Text starting "ValueError: relative_path=";
  //   "Error executing tool find_symbol: OSError: bad /var/lib/serena/checkouts/<id>/a.go in
  //   (/var/lib/serena/checkouts/<id>)" (with that test's repo id) → *QueryError{Text: "OSError: bad a.go in (.)"}.
  ```

- [ ] **Step 3: Run them to see them fail**

  Run: `loom job run --mem 3 -d "serenaclient parse tests" -- nix develop -c sh -c 'cd api && go test ./internal/serenaclient/ -run "TestParse|TestClassify" -v'`
  Expected: FAIL. The package does not compile until the functions exist.

- [ ] **Step 4: Implement `errors.go` and `parse.go`**

  These rules are not determined by the signatures:
  - **Answers.** An answer starting `The answer is too long` is `ErrTooLarge`. Unmarshal with
    unknown fields ignored. A missing or null `name_path`, `kind`, `relative_path` (top level),
    `body_location`, `start_line` or `end_line` is `ErrBadAnswer`, wrapped with the field.
  - **Names.** A top-level symbol's `Name` is the last `/`-separated segment of `name_path`, with
    a trailing `[<digits>]` removed.
  - **Members.** Flatten `children` (kind → list) into one list, with `Kind` set from the map
    key, and recurse. Sort by (start line, name). A member's `NamePath` is
    `parent.NamePath + "/" + name`, plus `"[i]"` when the name occurs more than once among its
    siblings, where `i` counts those same-name siblings in sorted order from 0. That is Serena's
    numbering, rebuilt.
  - **Top level.** Sort by (path, start line, name path).
  - **References.** The JSON is path → kind → list of `{name_path, body_location,
    content_around_reference}`. Split the snippet on `\n` and match each line against
    `^(  >|\.\.\.) *(\d+):(.*)$`. The `(.*)` keeps the rest of the line verbatim, colons
    included. Exactly one `  >` line is the reference: `Line` is n + 1. Lines before it are
    `Before`, lines after are `After`, both `[]string{}` when empty. A kind `File` gives a nil
    `Symbol`. Sort by (path, line).
  - **Tool errors.** Strip the `Error executing tool <name>: ` prefix. Then rewrite the
    checkout's absolute path, which is `<SERENA_DATA_DIR>/checkouts/<repoID>`
    (`api/internal/codeintel/supervisor.go`), as a repository path. `<p>` is a run of characters
    other than whitespace, quotes and `(`. Replace `<p>/checkouts/<repoID>/` with nothing, then
    `<p>/checkouts/<repoID>` with `.`. Then check, in order:
    - text starting `FileNotFoundError:` → `ErrPathNotFound`;
    - containing `No symbol matching` → `ErrSymbolNotFound`;
    - matching `Found multiple \d+ symbols matching` → `*AmbiguousError`, its candidates the
      `name_path`s of the JSON list after `They are:`, or nil if that does not parse;
    - containing `Cannot extract symbols from file` or `Explicitly requested symbols in` →
      `ErrFileUnsupported`;
    - anything else → `*QueryError`.

- [ ] **Step 5: Run the tests to see them pass**

  Same command. Expected: PASS.

- [ ] **Step 6: Write `record_test.go` and the docs**

  - **`TestRecordFixtures`** skips unless `SERENA_RECORD_URL` is set. For every fixture whose
    name starts with `SERENA_RECORD_PREFIX`, it calls the fixture's tool with the fixture's own
    `arguments` through mcp-go (`client.NewStreamableHttpClient`, `Start`, `Initialize`,
    `CallTool`) and rewrites the file with the new `text` and `isError`. Run it once by hand
    only if a Serena is at hand. It is not a gate.
  - **`api/internal/serenaclient/CLAUDE.md`** is a package file. `api/CLAUDE.md` has no byte
    budget left, so the spec's rules land here. Its first line is `# api/internal/serenaclient`,
    followed by a fact line and `## Rules when modifying this package`. This task writes one
    rule, in the root `CLAUDE.md`'s rule shape. Tasks 2 and 4 add one each, with the tests they
    name, because the lint fails a test name that does not resolve yet:
    - *"Parse Serena's text only in `parse.go`, against the fixtures in
      `testdata/serena-<version>/`, and re-record them (`TestRecordFixtures`) with every Serena
      pin in `docker/Dockerfile.serena`."* Serena's answers are text written for a model, and
      they change between releases. **Enforced** for 2.1.0's format by
      `TestParseSymbols_GoOverview` and its neighbours. **Convention** for a bump, whose silent
      failure is wrong lines or names served as data.
  - **`docs/claude/checking-the-serena-service.md`** gains a short procedure, "A Serena version
    bump":
    1. Re-record the fixtures against the new version natively, and diff them.
    2. Check that the overview call still returns every top-level symbol with its range.
    3. Fix `parse.go` before the pin moves.

- [ ] **Step 7: Run the docs lint**

  Run: `loom job run --mem 3 -d "lint-docs" -- nix develop -c make lint-docs`
  Expected: PASS.

- [ ] **Step 8: Commit**

  ```bash
  git add api/internal/model/repo_code.go api/internal/serenaclient docs/claude/checking-the-serena-service.md
  git commit -m "[ADEVT-643] serenaclient: parse Serena 2.1.0's symbol answers, with recorded fixtures"
  ```

---

### Task 2: The client: sessions, the supervisor's errors, the three calls and the caps

**Files:**
- Create: `api/internal/serenaclient/client.go`
- Create: `api/internal/serenaclient/recorder.go`
- Create: `api/internal/serenaclient/client_test.go`
- Create: `api/internal/serenaclient/fake_supervisor_test.go`
- Modify: `api/internal/serenaclient/CLAUDE.md`. Add a second rule: *"Send each tool exactly
  the arguments a fixture records, `max_answer_chars` included, and keep the overview's
  `name_path_pattern: "/"` with `substring_matching: true`."* The `/` match-all is undocumented
  Serena behaviour. **Enforced** by `TestClient_SendsFixtureArguments`.

**Interfaces:**
- Consumes: Task 1's parsers, sentinels and model types.
- Produces:

  ```go
  type Options struct {
      URL, Token string        // config.Serena's
      HTTPClient *http.Client  // nil: &http.Client{} (no overall timeout; contexts bound each call)
      Deadline   time.Duration // 0: 10 * time.Second
      HoldBound  time.Duration // 0: 245 * time.Second (used by Task 3)
  }
  const (
      MaxOverviewEntries = 1000
      MaxFindSymbols     = 100
      MaxBodyBytes       = 256 << 10
      MaxReferences      = 200
      maxAnswerChars     = 1000000
      maxResponseBytes   = 4 << 20
      maxErrorBody       = 4 << 10
  )
  func New(opts Options) *Client
  func (c *Client) Overview(ctx context.Context, repoID uuid.UUID, path string) (model.CodeSymbolOverview, error)
  func (c *Client) Find(ctx context.Context, repoID uuid.UUID, q model.CodeSymbolQuery) (model.CodeSymbolMatches, error)
  func (c *Client) References(ctx context.Context, repoID uuid.UUID, name, path string) (model.CodeSymbolReferences, error)
  ```

- [ ] **Step 1: Write the fake supervisor in `fake_supervisor_test.go`**

  `newFakeSupervisor(t) *fakeSupervisor` is an `httptest.Server`:
  - It checks `Authorization: Bearer <token>` (401 `{"error":"unauthorized"}` otherwise).
  - It routes `/repos/<id>/mcp` to an mcp-go `server.NewStreamableHTTPServer(server.NewMCPServer(...))`.
    Check how that handler matches its endpoint path, and rewrite the path or use
    `server.WithEndpointPath`.
  - It sets `X-Weaver-Commit: <commit>` on every proxied response.
  - It registers the three tools with `mcp.NewToolWithRawSchema`. Each handler finds the
    fixture whose `tool` and `arguments` equal the request's (compare as decoded JSON) and
    returns its `text`, with `mcp.NewToolResultError` when `isError`. No fixture matches →
    `mcp.NewToolResultError("unexpected arguments: <json>")`.
  - Per-test knobs:
    - `status map[uuid.UUID]struct{code int; body string}`, answered instead of proxying;
    - `hook func(w http.ResponseWriter, r *http.Request) bool`, run before proxying, which
      answers itself when it returns true;
    - `answer func(tool string, args map[string]any) (*mcp.CallToolResult, bool)`, an override;
    - `block chan struct{}`, which tool handlers wait on when non-nil;
    - `noCommit bool`;
    - counters of initializations and DELETEs per repository.

- [ ] **Step 2: Write the failing tests in `client_test.go`**

  ```go
  func TestClient_SendsFixtureArguments(t *testing.T)
  // Overview(id, "pkg/shapes/shapes.go"), Find(id, {Name: "Total", Body: true}) and
  //   References(id, "Circle", "pkg/shapes/shapes.go") all succeed, which they do only with the
  //   fixtures' exact arguments.
  func TestClient_ResultsCarryTheCommit(t *testing.T)       // each result's Commit == the fake's commit; the overview's Path == the path asked
  func TestClient_BadAnswerNamesTheTool(t *testing.T)
  // answer override returns text "hello" for find_symbol → errors.Is(err, ErrBadAnswer), and
  //   err.Error() contains "find_symbol" and "hello". A 2,000-byte bad answer appears cut to its
  //   first 500 bytes.
  func TestClient_SupervisorStatuses(t *testing.T)
  // 404 {"error":"not found"} → NotReadyError{"not_listed"}; 503 {"error":"preparing"|"starting"|"error"}
  //   → NotReadyError with that state; 503 {"error":"unsupported"} → ErrUnsupported;
  //   503 {"error":"other"}, 502, 401 and 500 → ErrUnavailable.
  func TestClient_WrongToken(t *testing.T)                  // → ErrUnavailable
  func TestClient_ConnectionRefused(t *testing.T)           // a closed server's URL → ErrUnavailable
  func TestClient_MissingCommitHeader(t *testing.T)         // noCommit → ErrUnavailable
  func TestClient_ToolErrorsAreClassified(t *testing.T)     // References(id, "Nope", ...) → ErrSymbolNotFound; ambiguous → *AmbiguousError
  func TestClient_ResponseOverReadCap(t *testing.T)         // answer override with 4 MiB + 1 of text → ErrTooLarge
  func TestClient_OverviewCap(t *testing.T)
  // 600 symbols with one child each → 1000 entries counted in output order (symbol, then its
  //   children), Truncated true; 400 symbols with one child each → all 800, Truncated false.
  func TestClient_FindCaps(t *testing.T)
  // 150 matches → 100, Truncated. With Body and four 100 KiB bodies: [0] and [1] keep Body,
  //   [2] and [3] have Body nil, Truncated.
  func TestClient_ReferencesCap(t *testing.T)               // 250 → 200, Truncated
  func TestClient_FindOrderIsStable(t *testing.T)           // Review Focus 4: equal start lines in two files sort by path, then name path
  func TestClient_ClosesTheSession(t *testing.T)            // after a call, the fake sees one DELETE (poll up to 2 s: it runs in a goroutine)
  func TestClient_DeadlineBeforeTheCall(t *testing.T)
  // Deadline 200 ms, and a hook that waits for the request's context to end (and returns false)
  //   → ErrBusy within about 200 ms, and no tool call reached the fake.
  ```

- [ ] **Step 3: Run them to see them fail**

  Run: `loom job run --mem 3 -d "serenaclient client tests" -- nix develop -c sh -c 'cd api && go test ./internal/serenaclient/ -run TestClient -v -race'`
  Expected: FAIL (does not compile).

- [ ] **Step 4: Implement `recorder.go`**

  An `http.RoundTripper`, one per call, wrapping `Options.HTTPClient.Transport` (or
  `http.DefaultTransport`). It records:
  - `commit`: `X-Weaver-Commit` of the latest 200 or 202 response;
  - `failure`: the status and up to `maxErrorBody` bytes of the first response that is neither
    200 nor 202;
  - `tooLarge`: set when a body read passes `maxResponseBytes`, and the read then errors.

- [ ] **Step 5: Implement `client.go`**

  Each method builds its tool arguments exactly as the fixtures record them:
  - Overview: `{"name_path_pattern": "/", "substring_matching": true, "relative_path": path,
    "depth": 1, "include_body": false, "max_answer_chars": 1000000}`.
  - Find: `{"name_path_pattern": q.Name, "relative_path": q.Path, "include_body": q.Body,
    "substring_matching": q.Substring, "depth": 0, "max_answer_chars": 1000000}`.
  - References: `{"name_path": name, "relative_path": path, "max_answer_chars": 1000000}`.

  Then it calls `call(ctx, repoID, tool, args) (text, commit string, err error)`, parses with
  Task 1, and applies the caps to the sorted list. The overview's result carries `Path: path`.

  When a parser returns `ErrBadAnswer`, wrap it as
  `fmt.Errorf("serena %s answer %q: %w", tool, first500, err)`. The service passes it on
  unkeyed, and `handleRepoCodeError`'s default case then logs it at error level and answers 500.
  That is the spec's "logged with the tool and the first 500 bytes", with no logging in this
  package.

  `call`:
  - It works within `context.WithTimeout(ctx, c.deadline)`.
  - It runs `client.NewStreamableHttpClient(url+"/repos/"+id+"/mcp",
    transport.WithHTTPHeaders({"Authorization": "Bearer " + token}),
    transport.WithHTTPBasicClient(&http.Client{Transport: rec}))`, then `Start`, then
    `Initialize` (protocol `mcp.LATEST_PROTOCOL_VERSION`, client info `weaver-api`), then
    `CallTool`. The tool's text is its `mcp.TextContent` items joined. `IsError` goes to
    `classifyToolError`.
  - It always ends with `go mc.Close()`.
  - Errors are classified from `rec`, never from mcp-go's text:
    - `rec.tooLarge` → `ErrTooLarge`;
    - `rec.failure` → the status table of `TestClient_SupervisorStatuses`;
    - a context error before the tool call was sent → `ErrBusy`;
    - anything else → `ErrUnavailable`, wrapped with the cause;
    - a success with `rec.commit == ""` → `ErrUnavailable`.

  In this task the tool call runs on the deadline context. Task 3 moves it into the hold.

- [ ] **Step 6: Run the tests to see them pass**

  Same command. Expected: PASS. Then check coverage:
  `loom job run --mem 3 -d "serenaclient cover" -- nix develop -c sh -c 'cd api && go test ./internal/serenaclient/ -cover'`
  shows ≥ 80%.

- [ ] **Step 7: Commit**

  ```bash
  git add api/internal/serenaclient
  git commit -m "[ADEVT-643] serenaclient: one MCP session per call through the supervisor, with its errors and the caps"
  ```

---

### Task 3: One call per repository, and the hold

**Files:**
- Create: `api/internal/serenaclient/slot.go`
- Create: `api/internal/serenaclient/slot_test.go`
- Modify: `api/internal/serenaclient/client.go` (`call` takes the slot, and runs the tool call in the hold)

**Interfaces:**
- Consumes: Task 2's `Client`, `Options.HoldBound` and `call`.
- Produces: no new exported names. `call` may now return `ErrWarming`.

- [ ] **Step 1: Write the failing tests in `slot_test.go`**

  All use `Options{Deadline: 200 * time.Millisecond}` unless stated, and the fake's `block`
  channel.

  ```go
  func TestClient_HoldGivesWarming(t *testing.T)
  // The tool blocks. Call 1 → ErrWarming after ~200 ms. Call 2 → ErrWarming in under 50 ms, and
  //   the fake's initialization count for the repo is still 1. Close(block); then (poll ≤ 2 s)
  //   call 3 succeeds.
  func TestClient_WaiterLearnsOfTheHold(t *testing.T)
  // Call A starts and blocks. Call B starts 50 ms later and waits for the slot. When A's
  //   deadline passes, B returns ErrWarming before its own deadline.
  func TestClient_WaitingBehindALiveCallIsBusy(t *testing.T)
  // Deadline 2 s. A blocks. B's own ctx has a 100 ms timeout → ErrBusy, and A then completes
  //   normally after close(block).
  func TestClient_HoldBound(t *testing.T)
  // HoldBound 300 ms. The tool never answers. Call 1 → ErrWarming. After ~300 ms the slot frees,
  //   and with the block lifted a call succeeds.
  func TestClient_HoldIsPerRepository(t *testing.T)
  // Review Focus 3: repo A is held, and a call on repo B succeeds at once.
  ```

- [ ] **Step 2: Run them to see them fail**

  Run: `loom job run --mem 3 -d "serenaclient slot tests" -- nix develop -c sh -c 'cd api && go test ./internal/serenaclient/ -run "TestClient_(Hold|Waiter|Waiting)" -v -race'`
  Expected: FAIL.

- [ ] **Step 3: Implement `slot.go` and the hold in `call`**

  The state machine (the signatures leave it open):

  ```go
  // repoSlot: one per repository, created on first use in a map guarded by the Client's mutex.
  type repoSlot struct {
      mu      sync.Mutex
      busy    bool          // a call holds the slot (live or held)
      held    bool          // ...and its caller has given up: Serena is still on it
      changed chan struct{} // closed and replaced on every change of busy/held
  }
  // acquire(ctx): loop { lock; if held → unlock, ErrWarming; if !busy → busy=true, unlock, ok;
  //   ch := changed; unlock; select { <-ch: continue; <-ctx.Done(): ErrBusy } }
  // hold(): lock; held=true; broadcast; unlock          (waiters wake and see held → ErrWarming)
  // release(): lock; busy=false; held=false; broadcast; unlock
  ```

  `call`:
  1. Acquire on the deadline context.
  2. Open the session on the deadline context. A failure releases the slot, and the session is
     closed.
  3. Run `CallTool` in a goroutine on `context.WithTimeout(context.Background(), c.holdBound)`.
     The goroutine sends its result on a channel with buffer 1, then releases the slot, then
     closes the session.
  4. The caller selects on that result and on the deadline. When the deadline wins, the caller
     calls `hold()` and returns `ErrWarming`. The goroutine reads Serena's answer to the end,
     which the buffered send discards because nobody receives it. It then releases the slot when
     Serena answers or the bound cancels the call.

- [ ] **Step 4: Run all package tests**

  Run: `loom job run --mem 3 -d "serenaclient tests" -- nix develop -c sh -c 'cd api && go test ./internal/serenaclient/ -v -race -cover'`
  Expected: PASS, coverage ≥ 80%, no race report.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/serenaclient
  git commit -m "[ADEVT-643] serenaclient: one call per repository; a call past its deadline holds the slot until Serena answers"
  ```

---

### Task 4: `RepoCodeService`: the three symbol methods behind the visibility rule

**Files:**
- Modify: `api/internal/service/repo_code.go`
- Create: `api/internal/service/repo_code_symbols_test.go`
- Modify: `api/internal/service/repo_code_test.go`:
  - `rcFixture` gets a `symbols *rcSymbols` that `build` passes as `RepoCodeDeps.Symbols`;
  - `rcReader.Tree` takes a settable result and records the path it was given.
- Modify: `api/internal/serenaclient/CLAUDE.md`. Add a third rule: *"Reach the Serena supervisor
  from API code only through `service.RepoCodeSymbols`, satisfied by `serenaclient.Client`."*
  That keeps the visibility rule, the switch and the mirror checks in front of every call.
  **Convention**: a route that answers for a repository the caller cannot read.

**Interfaces:**
- Consumes: the `model.CodeSymbol*` types; `serenaclient`'s sentinels and error types (`service`
  imports `serenaclient` for `errors.Is` and `errors.As` only).
- Produces:

  ```go
  type RepoCodeSymbols interface {
      Overview(ctx context.Context, repoID uuid.UUID, path string) (model.CodeSymbolOverview, error)
      Find(ctx context.Context, repoID uuid.UUID, q model.CodeSymbolQuery) (model.CodeSymbolMatches, error)
      References(ctx context.Context, repoID uuid.UUID, name, path string) (model.CodeSymbolReferences, error)
  }
  // RepoCodeDeps gains: Symbols RepoCodeSymbols // nil: Serena is not configured
  func (s *RepoCodeService) Symbols(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*RepoCodeAt, *model.CodeSymbolOverview, error)
  func (s *RepoCodeService) FindSymbols(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, q model.CodeSymbolQuery) (*RepoCodeAt, *model.CodeSymbolMatches, error)
  func (s *RepoCodeService) SymbolReferences(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name, path string) (*RepoCodeAt, *model.CodeSymbolReferences, error)
  ```

  `RepoCodeAt.Ref` and `SyncedAt` come from the mirror; `Commit` comes from the result's
  `Commit`.

- [ ] **Step 1: Write the failing tests in `repo_code_symbols_test.go`**

  Model them on `TestRepoCode_Visibility` and `TestRepoCode_MirrorStates`. `wantKeyed(t, err,
  sentinel, key)` already exists.

  ```go
  func TestRepoCodeSymbols_Visibility(t *testing.T)
  // TestRepoCode_Visibility's six cases, for each of the three methods: "system admin",
  //   "namespace member" and "project access" get an answer; "neither", "system key" and
  //   "deleted repository" get model.ErrNotFound with no key, and the fake symbols client
  //   records no call. A customer member and a member of a deleted project are "neither" here:
  //   UserHasProjectAccess decides them, and the E2E covers them.
  func TestRepoCodeSymbols_Refusals(t *testing.T)
  // Symbols nil → (ErrUnavailable, "code_intelligence_unavailable");
  //   repo.CodeIntelligence false → (ErrConflict, "code_intelligence_off");
  //   mirror status none → "repo_not_mirrored"; no last sync → "mirror_not_ready";
  //   reader nil → "mirror_unavailable"; Tree → gitmirror.ErrInvalidPath → "invalid_path";
  //   Tree → gitmirror.ErrPathNotFound → "path_not_found";
  //   Tree lists a directory → (ErrValidation, "path_not_a_file") for Symbols and SymbolReferences,
  //   but FindSymbols with that directory passes it on. No refusal reaches the symbols client.
  func TestRepoCodeSymbols_ErrorMapping(t *testing.T)
  // the client returns:
  //   ErrUnavailable → (ErrUnavailable, code_intelligence_unavailable)
  //   ErrBusy → (ErrUnavailable, code_intelligence_busy)
  //   ErrWarming → (ErrUnavailable, code_intelligence_warming)
  //   &NotReadyError{"starting"} → (ErrConflict, code_intelligence_not_ready, params {"state": "starting"})
  //   ErrUnsupported → (ErrConflict, code_intelligence_unsupported)
  //   ErrPathNotFound → (ErrNotFound, path_not_found)
  //   ErrSymbolNotFound → (ErrNotFound, symbol_not_found)
  //   &AmbiguousError{["A[0]","A[1]"]} → (ErrConflict, symbol_ambiguous, params {"candidates": "A[0], A[1]"}),
  //     message containing "A[0], A[1]"
  //   ErrFileUnsupported → (ErrValidation, symbol_file_unsupported)
  //   ErrTooLarge → (ErrValidation, symbol_answer_too_large)
  //   &QueryError{"boom"} → (ErrValidation, symbol_query_failed), message containing "boom"
  //   ErrBadAnswer → no key and no model sentinel (so the handler answers 500),
  //     errors.Is(err, serenaclient.ErrBadAnswer)
  func TestRepoCodeSymbols_At(t *testing.T)
  // the mirror resolves "main" to commit M, and the client answers with Commit C:
  //   at = {Ref "main", Commit C, SyncedAt the mirror's}.
  func TestRepoCodeSymbols_PassesCleanedPath(t *testing.T)
  // Review Focus 2: path "./pkg/a.go", and the fake Tree returns Path "pkg/a.go" with a single
  //   file entry, so the client gets "pkg/a.go". FindSymbols with path "pkg/" and Tree Path "pkg"
  //   gives "pkg". FindSymbols with "" makes no Tree call and the client gets "".
  ```

- [ ] **Step 2: Run them to see them fail**

  Run: `loom job run --mem 3 -d "service symbol tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestRepoCodeSymbols|TestRepoCode_" -v -race'`
  Expected: FAIL (does not compile).

- [ ] **Step 3: Implement the three methods in `repo_code.go`**

  - **Split `ready`.** Today it calls `visibleRepo` and drops the repository, then runs the
    mirror checks. Move the mirror checks into
    `mirrorReady(ctx context.Context, repoID uuid.UUID) (*time.Time, error)`. `ready` becomes
    `visibleRepo` followed by `mirrorReady`, with no change in behaviour.
  - **One shared helper** runs the spec's checks 3 to 7 in order:
    - `visibleRepo`, keeping the repository;
    - `symbols == nil` → unavailable;
    - `!repo.CodeIntelligence` → off;
    - `mirrorReady`;
    - `reader.Resolve("")` → `Ref`, the mirror's head and `SyncedAt`;
    - for a non-empty path, `reader.Tree(head, path, false)` mapped through
      `mapRepoCodeError`. It is a file when `len(Entries) == 1 && Entries[0].Path == tree.Path
      && Entries[0].Type == model.CodeEntryFile`. The cleaned `tree.Path` is what goes on.
  - **`mapSymbolsError`** sits beside `mapRepoCodeError` and maps as the test lists. Its English
    messages:
    - busy: "code intelligence is busy, try again"
    - warming: "code intelligence is still working on an earlier query for this repository (the
      first one after an update reads the whole repository); try again in a minute, or use
      search_code"
    - not ready: "code intelligence for this repository is not ready yet (<state>)"
    - ambiguous: "<n> symbols match <name>: <a, b, ...>; ask again with one of these name paths"
    - too large: "the answer is too large; narrow it with a path, or leave out bodies"
    - query failed: Serena's text

- [ ] **Step 4: Run the tests to see them pass**

  Same command, plus the whole package:
  `loom job run --mem 3 -d "service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -cover'`.
  Expected: PASS, and existing `TestRepoCode_*` still pass.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/service/repo_code.go api/internal/service/repo_code_test.go api/internal/service/repo_code_symbols_test.go api/internal/serenaclient/CLAUDE.md
  git commit -m "[ADEVT-643] RepoCodeService: symbols, find and references behind the code routes' rule"
  ```

---

### Task 5: Routes, wiring, error keys and docs

**Files:**
- Modify: `api/internal/handler/repo_code.go`:
  - `RepoCodeServicer` gains the three service methods;
  - three handlers (`Symbols`, `FindSymbols`, `SymbolReferences`);
  - their JSON types.
- Modify: `api/internal/handler/repo_code_test.go` (`fakeRepoCode` gains the three methods)
- Create: `api/internal/handler/repo_code_symbols_test.go`
- Modify: `api/cmd/server/main.go`:
  - move `config.LoadSerena` above `repoCodeDeps`;
  - set `repoCodeDeps.Symbols = serenaclient.New(serenaclient.Options{URL: serenaCfg.URL,
    Token: serenaCfg.Token})` only when `serenaCfg != nil`;
  - register the three routes beside `/search`;
  - correct the comment that says the API makes no request to Serena.
- Modify: `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`
- Modify: `docs/ARCHITECTURE.md` ("Code intelligence": replace "Nothing in the API queries it
  yet." and add a bullet for the routes)
- Modify: `RELEASE_NOTES.md`

**Interfaces:**
- Consumes: Task 4's service methods; `writeData`, `writeErrorKeyed`, `handleRepoCodeError`,
  `begin`, `repoCodeFlag`, `repoCodeTime`.
- Produces the routes and shapes in the spec's "Routes" section:
  - `GET /api/v1/repositories/{repoId}/symbols?path=`
  - `GET /api/v1/repositories/{repoId}/symbols/find?name=&path=&body=&substring=`
  - `GET /api/v1/repositories/{repoId}/symbols/references?name=&path=`

  The JSON symbol carries:
  - `name`, `name_path`, `kind`, `start_line` and `end_line`;
  - `path` on find results only;
  - `body` when non-nil;
  - `children` when non-empty (each child without `path`).

  A reference carries `path`, `line`, `text`, `context_before` and `context_after` (always
  arrays), and `symbol` (`name_path`, `kind`, `start_line` and `end_line`), omitted when nil.

- [ ] **Step 1: Write the failing handler tests in `repo_code_symbols_test.go`**

  Use `serveRepoCode`, `repoCodeData` and `repoCodeURL` from `repo_code_test.go`.

  ```go
  func TestRepoCodeHandler_Symbols(t *testing.T)
  // 200; data = {ref, commit, synced_at, path (the overview's Path), truncated, symbols}.
  //   symbols[0] has no "path" and no "body" key; its children[0] has name, name_path, kind,
  //   start_line, end_line; a symbol without members has no "children" key.
  func TestRepoCodeHandler_FindSymbols(t *testing.T)
  // ?name=Total&path=pkg&body=1&substring=true → the service gets
  //   CodeSymbolQuery{"Total", "pkg", true, true}; each symbol has "path", and "body" only when set.
  //   No matches → 200 with "symbols": [] (not null).
  func TestRepoCodeHandler_SymbolReferences(t *testing.T)
  // one reference with symbol and one without ("symbol" key absent); context_before == [] (not null).
  func TestRepoCodeHandler_SymbolsBadParams(t *testing.T)
  // each → 400 with key, service not called: /symbols with no path → invalid_path;
  //   /symbols/find with no name → invalid_symbol_name; name of 513 bytes → invalid_symbol_name;
  //   name containing "\n" → invalid_symbol_name; /symbols/references with no path → invalid_path;
  //   /symbols/references with no name → invalid_symbol_name.
  func TestRepoCodeHandler_SymbolsStatusCodes(t *testing.T)
  // service error → status, key, Retry-After:
  //   code_intelligence_unavailable 503 no header; code_intelligence_busy 503 "10";
  //   code_intelligence_warming 503 "30"; code_intelligence_not_ready 409 "30" with
  //   params.state; code_intelligence_off 409 no header; code_intelligence_unsupported 409;
  //   symbol_not_found 404 with key; path_not_a_file 400; symbol_ambiguous 409;
  //   bare model.ErrNotFound 404 message "repository not found"; a plain error 500.
  func TestRepoCodeHandler_SymbolNameEncoding(t *testing.T)
  // Review Focus 1: name=Circle%2Farea, name=%2FCircle and name=Area%5B1%5D reach the
  //   service as "Circle/area", "/Circle" and "Area[1]".
  ```

- [ ] **Step 2: Run them to see them fail**

  Run: `loom job run --mem 3 -d "handler symbol tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestRepoCodeHandler" -v -race'`
  Expected: FAIL (does not compile).

- [ ] **Step 3: Implement the handlers, the routes and the wiring**

  A name is valid when it is 1 to 512 bytes and has no character below U+0020. Before
  `handleRepoCodeError` writes, set `Retry-After` from the key that `model.ErrorKey(err)`
  returns.

- [ ] **Step 4: Add the 13 keys to the nine locale files**

  Put them beside `errors.mirror_busy`. English text (`en.json`):

  | Key | English text |
  |---|---|
  | `code_intelligence_unavailable` | "Code intelligence is not available on this server right now." |
  | `code_intelligence_busy` | "Code intelligence is busy. Try again in a moment." |
  | `code_intelligence_warming` | "Code intelligence is still working on an earlier query for this repository. Try again in a minute, or search the code instead." |
  | `code_intelligence_off` | "Code intelligence is not turned on for this repository." |
  | `code_intelligence_not_ready` | "Code intelligence for this repository is not ready yet ({{state}}). Try again shortly." |
  | `code_intelligence_unsupported` | "Code intelligence has no language server for this repository. It supports Go, TypeScript and Python." |
  | `path_not_a_file` | "That path is a directory, not a file." |
  | `symbol_not_found` | "No symbol with that name was found in that file." |
  | `symbol_ambiguous` | "More than one symbol matches that name: {{candidates}}." |
  | `symbol_file_unsupported` | "No language server reads that file, or code intelligence skips it." |
  | `symbol_answer_too_large` | "The answer is too large. Narrow it with a path, or leave out bodies." |
  | `symbol_query_failed` | "Code intelligence could not answer that query." |
  | `invalid_symbol_name` | "The symbol name is not valid." |

  Translate each into the other eight locales, keeping `{{state}}` and `{{candidates}}`.

- [ ] **Step 5: Update `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md` and the Serena guide**

  `docs/claude/checking-the-serena-service.md` gains a step: with the service running and a
  repository `ready`, call the three routes with `curl` as a project member, on a file of that
  repository. Each must answer 200 with the instance's commit.

  The ARCHITECTURE bullet names:
  - the three routes;
  - `RepoCodeService`'s order of checks (visibility, configured, switch, mirror, path, call);
  - `serenaclient`;
  - the 10 s deadline, the per-repository slot and the hold;
  - the caps;
  - the keys.

  Release notes follow the file's existing format.

- [ ] **Step 6: Run the gates for this task**

  - `loom job run --mem 3 -d "handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./cmd/server/ -race'`
    Expected: PASS.
  - `loom job run --mem 4 -d "test-web" -- nix develop -c make test-web`
    Expected: PASS, including `web/src/i18n/i18n.test.ts`, which checks every locale against `en.json`.
  - `loom job run --mem 3 -d "lint-docs" -- nix develop -c make lint-docs`
    Expected: PASS.

- [ ] **Step 7: Commit**

  ```bash
  git add api/internal/handler/repo_code.go api/internal/handler/repo_code_test.go api/internal/handler/repo_code_symbols_test.go api/cmd/server/main.go web/src/i18n docs/ARCHITECTURE.md RELEASE_NOTES.md docs/claude/checking-the-serena-service.md
  git commit -m "[ADEVT-643] API: /symbols, /symbols/find and /symbols/references, with their error keys"
  ```

---

### Task 6: E2E against a stub Serena

**Files:**
- Create: `test/e2e/stubs/serena/server.mjs`
- Create: `test/e2e/stubs/serena/answers/`, holding `go-overview.json`, `go-find-body.json` and
  `go-references.json`, copied from `api/internal/serenaclient/testdata/serena-2.1.0/`
- Create: `test/e2e/lib/serena.ts`
- Create: `test/e2e/tests/projects/code-intelligence.spec.ts`
- Modify: `docker-compose.e2e.yml`:
  - a `serena-stub` service like `loom-stub` (port 9140, `SERENA_TOKEN: "e2e-serena-token"`,
    a `/health` healthcheck);
  - `api.depends_on.serena-stub`;
  - `SERENA_STUB_URL: "http://serena-stub:9140"` on `playwright`.
- Modify: `docs/claude/e2e-one-spec-docker.md` (add `serena-stub` to the `up` list)

**Interfaces:**
- Consumes: the three routes (Task 5), `api.createNamespaceRepository`,
  `api.assignProjectRepository`, `api.updateNamespaceRepository` and
  `api.deleteNamespaceRepository` (`test/e2e/lib/api.ts`).
- Produces, in `test/e2e/lib/serena.ts`:
  - `SERENA_STUB_URL` (default `http://localhost:9140`);
  - `setSerenaRepo(request, id, { state, commit, delay_ms? })`;
  - `clearSerenaRepo(request, id)`.

- [ ] **Step 1: Write the stub**

  Dependency-free, with the spec's "E2E stub" behaviour:
  - It checks the bearer token.
  - It serves `/repos/<id>/mcp`. POST `initialize` answers JSON with `Mcp-Session-Id`,
    `protocolVersion`, `capabilities: {tools: {}}` and `serverInfo`. A notification gets 202.
    `tools/call` answers `{content: [{type: "text", text}], isError}`. DELETE gets 200.
  - Every MCP response carries `X-Weaver-Commit`.
  - A state other than `ready` answers 503 `{"error": state}` with `Retry-After: 10`, and an
    unknown id answers 404 `{"error": "not found"}`.
  - Control routes, all per id: `PUT` and `DELETE` on `/__stub/repos/<id>`.
  - Answers:
    - overview → `go-overview`'s text with `pkg/shapes/shapes.go` replaced by the requested
      `relative_path`;
    - find `Total` → `go-find-body`, and any other name → `[]`;
    - references `Circle` → `go-references`, and any other name → isError `Error executing tool
      find_referencing_symbols: ValueError: No symbol matching '<name>' found`.

- [ ] **Step 2: Write the spec**

  Set up as `repo-code.spec.ts` does, in a helper each test calls. The `chromium` project runs
  fully parallel, so every test gets a repository of its own, and the stub's settings are per
  repository id. The setup:
  1. Create a repository from `weaver-e2e/<name>`, assign it to `testProject`, and wait for the
     mirror to reach `ok`.
  2. As admin, set `code_intelligence: true`.
  3. Read `main`'s commit from `GET /repositories/{id}/branches`, then call
     `setSerenaRepo(id, {state: 'ready', commit})`.
  4. Clean up with `clearSerenaRepo` and `deleteNamespaceRepository`.

  The tests:
  - **`'a project member reads symbols through the API'`** (as `testUser`):
    - `symbols?path=src/hello.go` → 200, `commit` equals main's, `ref` is `'main'`,
      `symbols[0]` is `{name: 'Shape', start_line: 7}`;
    - `symbols/find?name=Total&body=true` → 200, `symbols[0].body` contains `'func Total'`;
    - `symbols/references?name=Circle&path=src/hello.go` → 200, with 3 references.
  - **`'refusals carry their keys'`**:
    - the switch off → 409 `code_intelligence_off`;
    - state `starting` → 409 `code_intelligence_not_ready`, `params.state` `'starting'` and
      `Retry-After` `'30'`;
    - `clearSerenaRepo` → 409 with `params.state` `'not_listed'`;
    - `unsupported` → 409 `code_intelligence_unsupported`;
    - references `name=Nope` → 404 `symbol_not_found`;
    - `symbols?path=src` → 400 `path_not_a_file`;
    - a customer of `testProject` and a stranger each get 404 on all three routes, with their
      users created and logged in as `repo-code.spec.ts`'s `'a customer and a stranger cannot
      see the repository'` does.
  - **`'a slow query holds the repository'`**: `test.setTimeout(60_000)`, with `delay_ms:
    15000`:
    - the first find → 503 `code_intelligence_warming`;
    - an immediate second → 503 `code_intelligence_warming`;
    - `setSerenaRepo(id, {state: 'ready', commit, delay_ms: 0})`, because `delay_ms` holds
      every tool call, so a later call would be held too;
    - `expect.poll` (timeout 30 s) on a third → 200, once the first call's 15 s have passed.

- [ ] **Step 3: Run the spec in the Docker stack**

  Follow `docs/claude/e2e-one-spec-docker.md` under the project name `weaver-e2e-adevt643`,
  through `loom job run --mem 4`, with `serena-stub` in the `up` list.
  Expected: `tests/projects/code-intelligence.spec.ts` passes all three tests, and
  `tests/projects/repo-code.spec.ts` still passes. Then tear the stack down with `down -v`.

- [ ] **Step 4: Commit**

  ```bash
  git add test/e2e/stubs/serena test/e2e/lib/serena.ts test/e2e/tests/projects/code-intelligence.spec.ts docker-compose.e2e.yml docs/claude/e2e-one-spec-docker.md
  git commit -m "[ADEVT-643] E2E: the symbol routes against a stub Serena"
  ```

---

### Final gates (after Task 6)

- `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`: PASS.
- `loom job run --lock weaver-e2e --mem 4 -d "make test-e2e" -- nix develop -c make test-e2e`:
  PASS.
- With a real Serena at hand (optional, by hand), the spec's guide step: call the three routes
  against the real service (`docs/claude/checking-the-serena-service.md`).
