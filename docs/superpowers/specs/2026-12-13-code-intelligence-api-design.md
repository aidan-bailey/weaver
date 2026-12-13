---
status: approved
item: ADEVT-643
---

# Code intelligence: API endpoints over Serena

## Intent

Agents find code in fewer turns and tokens with a language server (a file's symbols, a symbol's
definition, its references) than with text search. ADEVT-642 runs Serena once inside Weaver, one
read-only instance per switched-on repository, behind a supervisor that nothing outside the
`serena` network can reach. This item puts that behind Weaver's API and its access rules, so that
ADEVT-644's MCP tools (and any later client) can ask Weaver, never Serena. Serena has no
authentication, so the API is the only way in.

## Goals

- Three read-only routes under `/api/v1/repositories/{repoId}/`, beside `/branches`, `/tree`,
  `/file` and `/search`: a file's symbol overview, find symbol (definition, optionally with its
  body) and find references.
- The same visibility rule as those routes, from the same code.
- Answers in Weaver's own JSON shape: `ref`, `commit` (the checkout Serena answered from),
  `synced_at`, repository-relative paths and 1-based line ranges, like `/file` and `/search`.
- Every refusal is a keyed error in every locale: 503 when Serena is not configured, unreachable
  or busy; 409 when the repository is not indexed.
- Every call is bounded: a 10 s deadline, one call in flight per repository, capped results.

## Non-goals

- MCP tools over these routes (ADEVT-644). Semantic search (ADEVT-645).
- Live instance status on the repository row, and a status route
  ([ADEVT-914](/personal/projects/ADEVT/items/914), split from this item on 2026-12-13).
- Any web UI. The web app gains only the new error keys.
- Branches other than the default branch: Serena serves only its checkout, so the routes take no
  `ref` parameter. A `ref` parameter can be added later without breaking anyone.
- Changes to the supervisor (`api/internal/codeintel`, `api/cmd/serena`).
- Serena's other parameters (`include_info`, symbol kind filters, `depth` on find). Each can be
  added later as an optional parameter.

## Anti-goals (a failure even if everything else works)

- A caller reaches Serena's answers for a repository they cannot read through `/file`, or a
  system key does.
- A caller learns from an answer whether a repository they cannot see exists.
- Serena's text format leaks into the API's shape (0-based lines, answers grouped by kind,
  "Shortened result" text), so that a Serena upgrade changes what clients receive without a
  change in Weaver.
- A Serena upgrade that changes its answers makes the routes return wrong data instead of
  failing loudly.
- One slow call holds an API request open past its deadline, or a burst of calls piles up
  requests in the API.

## Constraints

### Serena 2.1.0, checked on 2026-12-13

Checked by reading the `serena-agent==2.1.0` wheel and by running it natively over three scratch
repositories, one each in Go (gopls), TypeScript (Serena's typescript-language-server 5.1.3 with
TypeScript 5.9.3) and Python (Pyright), configured exactly as the supervisor configures them. The
raw answers were recorded as 23 fixtures (`{"tool", "arguments", "isError", "text"}` per file),
with the three repositories they came from, in `/tb/tmp/adevt-643-serena-fixtures/`. The client's
tests use them (below). The three languages give the same structure. Their differences are
listed after the formats.

- **Tools and parameters** (from `tools/list`):
  - `get_symbols_overview(relative_path, depth=-1, max_answer_chars=-1)`
  - `find_symbol(name_path_pattern, depth=0, relative_path="", include_body=false,
    include_info=false, include_kinds=[], exclude_kinds=[], substring_matching=false,
    max_matches=-1, max_answer_chars=-1)`
  - `find_referencing_symbols(name_path, relative_path, include_kinds=[], exclude_kinds=[],
    max_answer_chars=-1)`
- **Results** are a single text content item, which is JSON, and the same string as
  `structuredContent.result`:
  - `get_symbols_overview` gives names grouped by kind, **with no lines**:
    `{"Interface": ["Shape"], "Struct": ["Circle", "Square"], "Method": ["Area", "Area"], ...}`.
  - `find_symbol` gives a flat list:
    `[{"name_path": "Total", "kind": "Function", "relative_path": "pkg/shapes/shapes.go",
    "body_location": {"start_line": 31, "end_line": 37}, "body": "func Total(..."}]`. With
    `depth: 1`, members come under `"children"`, grouped by kind, with name and range only:
    `"children": {"Field": [{"name": "Radius", "body_location": {"start_line": 12, "end_line": 12}}]}`.
    No match gives `[]`.
  - `find_referencing_symbols` gives references grouped by path, then by the kind of the
    enclosing symbol: `{"main.go": {"Function": [{"name_path": "main", "body_location": {...},
    "content_around_reference": "...   9:\tc := ...\n  >  10:\tfmt.Println(...)\n...  11:\t..."}]}}`.
    The reference's own line exists only in that snippet, as the line marked `  >`. Each line is
    `{prefix}{line number right-justified to 4}:{text}`, the prefix is `  >` for the reference and
    `...` for a context line, and there is one context line before and after where the file has
    one.
  - **Every line number is 0-based** (`body_location` and the snippet's).
- **What differs by language** (none of it changes the structure above):
  - **Order.** tsserver lists top-level symbols by name, not by position, and members of one kind
    come in any order (an enum's `Foot` before `Metre`). gopls and Pyright list them by position.
  - **Odd member names.** TypeScript members include `constructor` (kind `Constructor`) and
    anonymous functions such as `shapes.reduce() callback`. Pyright lists a function's
    parameters as `Variable` members. A namespace is kind `Module`.
  - **Overloads.** TypeScript overload signatures are separate symbols: `Circle/scale[0]`,
    `[1]`, `[2]`, each with its own range and body.
  - **Decorators.** A decorated Python class's range starts at its decorator.
  - **References outside any symbol** (an `import`, top-level code) report the file itself as
    the enclosing symbol: kind `File`, `name_path` the file's stem (`main`), and the whole file as
    its range. They appear in all three languages.
  - **Empty files.** A file with no symbols (an empty `__init__.py`) gives `[]`.
- **The overview with lines.** `find_symbol` with `name_path_pattern: "/"`,
  `substring_matching: true`, `relative_path: <file>` and `depth: 1` returns every top-level
  symbol of the file with its range, and members with theirs. A lone `/` is an absolute pattern
  with one empty component, and with substring matching the empty string matches every name. It
  is not documented, so it is pinned by a test (below) and checked again at every Serena bump.
  On a directory it returns the symbols of every file below it, so the overview checks that the
  path is a file first.
- **Same-name siblings** get an overload index in order of appearance under their parent, only
  when the name repeats: two Go methods `Area` became `Area[0]` and `Area[1]`. Top-level
  `name_path`s carry it, but members carry only `name`.
- **Tool errors** come back as `isError: true` results whose text is
  `Error executing tool <tool>: <ExceptionType>: <message>`. Seen:
  - `FileNotFoundError: File or directory nope.go does not exist in the project.` (overview),
    and `FileNotFoundError: File or directory not found: <absolute checkout path>/nope.go`
    (find)
  - `ValueError: Expected a file path, but got a directory path: pkg.`
  - `ValueError: Cannot extract symbols from file go.mod. Active language servers: ['go']`
    (`get_symbols_overview`), and `ValueError: Explicitly requested symbols in 'go.mod' while
    the path is ignored` (`find_symbol`, which the overview uses, on a file no language server
    reads or one the project ignores)
  - `ValueError: relative_path='../x' points outside the project root (<absolute path>)`
  - `ValueError: No symbol matching 'Nope' found` (references)
  - `ValueError: Found multiple 3 symbols matching 'Area'. They are: \n[{"name_path": ...,
    "kind": ..., "relative_path": ...}, ...]` (references)
- **Long answers.** An answer longer than `max_answer_chars` (default 150,000) is replaced by
  text starting `The answer is too long (N characters).`, sometimes followed by a shortened
  form. It is not JSON. `max_matches` does not cap a find: when exceeded it raises an error.
- **One call at a time.** Each instance runs tool calls on one task thread, in order. A client
  that gives up only stops waiting: the call runs on, and calls behind it wait. Serena's own
  `tool_timeout` is 240 s.
- **Cold start.** The first unscoped `find_symbol` on a repository of Weaver's size took about
  83 s natively and 130 s in the container (ADEVT-642). After that it takes about a second.
  Calls scoped to a file take well under a second.
- **The cold start probably recurs at every new commit.** Serena caches each file's symbols on
  disk (`.serena/cache/<language>/document_symbols.pkl` in the checkout, keyed by content hash),
  but writes the cache only when a project shuts down, and only for a language server still
  running then. The supervisor stops an instance by sending SIGTERM to Serena and every
  descendant at once (`api/internal/codeintel/instance.go`), so the language servers are most
  likely gone before Serena saves. That conclusion comes from reading the code. It was not run.

### The supervisor (ADEVT-642)

- `POST|GET|DELETE <SERENA_URL>/repos/<id>/mcp` proxies to the repository's instance, streaming
  included, with `Authorization: Bearer <SERENA_TOKEN>`. The supervisor drops that header before
  passing the request on.
- Every proxied response carries `X-Weaver-Commit: <sha>`, the commit the instance was started on.
- A listed repository that is not `ready` answers 503 `{"error": "<state>"}` with
  `Retry-After: 10`. The states are `preparing`, `starting`, `error` and `unsupported`. An id
  that is not listed answers 404 `{"error": "not found"}`. A bad token answers 401. An instance
  that does not answer gives 502.
- The worker lists a repository (`code-intelligence.json`) once its switch is on and its mirror
  is *wanted* (not deleted, and linked to a live project of its namespace: `mirrorWantedSQL`).
  It rewrites the list each mirror tick, and the supervisor reads it every
  `SERENA_POLL_INTERVAL` (30 s). A repository just switched on is therefore unlisted (404) for up
  to about a minute and a half. A new head stops the instance (503 `preparing`, then `starting`)
  before the checkout moves.
- A repository whose mirror is not wanted is never listed. The API already knows: the mirror
  status `RepoCodeService.ready` reads is derived from `Wanted` (`model.DeriveMirrorStatus`), so
  such a repository is `none` and `ready` answers 409 `repo_not_mirrored` before Serena is asked.
  The supervisor's 404 therefore means "not listed yet", and it passes.

### Weaver

- `config.LoadSerena` already reads `SERENA_URL` and `SERENA_TOKEN` (both or neither), and
  `api/cmd/server/main.go` loads it.
- `RepoCodeService` (`api/internal/service/repo_code.go`) holds the visibility rule
  (`resolveRepoAccess`, `api/internal/service/repo_access.go`) and the mirror readiness checks
  (`ready`: `mirror_unavailable`, `repo_not_mirrored`, `mirror_not_ready`). `at` resolves a ref
  to the commit and branch name every read uses. `RepoCodeHandler`
  (`api/internal/handler/repo_code.go`) maps its errors: a bare not-found is "repository not
  found", and a keyed one passes its key.
- `gitmirror.Reader` bounds each git call to 10 s, slot wait included, has a fixed pool of
  slots (`mirror_busy`), and caps search at 200 matches. `gitmirror.CleanPath` validates a
  repository path. `Reader.Tree` on a file path returns that file's own entry.
- `github.com/mark3labs/mcp-go` v0.44.0 is already in `api/go.mod`.
  `client.NewStreamableHttpClient` takes `transport.WithHTTPHeaders` and
  `transport.WithHTTPBasicClient`. It does not expose response headers, and it reads any 404 as
  `ErrSessionTerminated`.
- The E2E API already has `SERENA_URL=http://serena-stub:9140` and
  `SERENA_TOKEN=e2e-serena-token`, but no service answers there. E2E stubs are dependency-free
  Node servers under `test/e2e/stubs/<name>/server.mjs`, controlled through `/__stub/...` routes.
- The repository's rules apply: additive API changes only, error keys in all nine locale files
  (`web/src/i18n/*.json`), 80% package coverage, handler tests for anything a request can
  trigger, `context.Context` first, errors wrapped with context.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner, 2026-12-13) | **The overview carries line ranges**, built from a file-scoped `find_symbol` with the `/` pattern. | One call gives agents names and locations. It relies on undocumented matcher behaviour, so a test pins the request and the guide's check covers it at every Serena bump. |
| Rejected | Pass `get_symbols_overview` through as names by kind | Simple and documented, but an agent needs a second call to locate anything, and it contradicts "line ranges". |

What a call that outlives the 10 s deadline does to its repository:

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner, 2026-12-13) | **The API holds the repository's slot until Serena is free.** It keeps reading the abandoned call in the background (bounded by Serena's own 240 s tool timeout), and every call on that repository answers 503 `code_intelligence_warming` at once until then. | The API's "busy" matches Serena's single task thread exactly, and nothing queues invisibly in Serena. Costs one background request per repository and a new key. API-only. |
| Rejected | Accept it: a plain timeout frees the slot | Every later call joins Serena's queue and times out too, for about 2 minutes after each new commit, with a message ("give a path") that does not help. |
| Rejected | The supervisor warms each instance with one unscoped find before `ready` | The best for callers, but it changes ADEVT-642's supervisor, outside this item. A possible follow-up, with saving Serena's cache on stop. |
| Rejected | A longer deadline (~150 s) for an unscoped find | The first caller gets an answer, but every other caller on that repository waits too, and API requests stay open for minutes. |

How the answers are shaped (designer's call; the item leaves shapes to the builder):

| | Approach | Trade-off |
|---|---|---|
| **Picked** | **Parse Serena's text into Weaver's own typed JSON**, 1-based, flat, capped by Weaver | A stable API whatever Serena's rendering does. The parser is tied to Serena 2.1.0's format, so it fails loudly on anything else, and fixtures recorded from the real Serena pin it. |
| Rejected | Pass Serena's JSON through under a `result` field | No parser, but 0-based lines, grouping by kind and the shortened-text fallback reach every client, and a Serena bump changes the API. |

How the API talks to the supervisor (designer's call):

| | Approach | Trade-off |
|---|---|---|
| **Picked** | **A fresh MCP session per call** (initialize, the initialized notification, the tool call, then a best-effort DELETE) | Three extra round trips on the compose network, a few milliseconds. Nothing breaks when an instance restarts on a new commit. |
| Rejected | One pooled session per repository | Fewer round trips, but every instance restart ends the session, and the pool needs reconnect and eviction logic. |
| Rejected | Hand-written JSON-RPC, as `codeintel/mcpprobe.go` does | No library coupling, but the item asks for mcp-go and the probe's client covers only what a readiness check needs. |

## Design

### Routes

All three are `GET`, registered in the existing `r.Route("/"+handler.PathRepositories+"/{repoId}", …)`
block in `api/cmd/server/main.go`, and handled by `RepoCodeHandler`. Every answer is wrapped in
`{"data": …}` (`writeData`) and has `ref` (the mirror's default branch), `commit` (from
`X-Weaver-Commit`), `synced_at` (the mirror's last successful sync, RFC 3339 UTC, as on the other
code routes) and `truncated`. Paths are relative to the repository root. Lines are 1-based and
inclusive: Serena's 0-based number + 1.

**`GET /symbols?path=<file>`: a file's overview.** `path` is required and must be a file.

```json
{"ref": "main", "commit": "<sha>", "synced_at": "2026-12-13T10:00:00Z", "path": "pkg/shapes/shapes.go",
 "symbols": [
   {"name": "Shape", "name_path": "Shape", "kind": "Interface", "start_line": 7, "end_line": 9,
    "children": [{"name": "Area", "name_path": "Shape/Area", "kind": "Method", "start_line": 8, "end_line": 8}]},
   {"name": "Area", "name_path": "Area[0]", "kind": "Method", "start_line": 17, "end_line": 19}
 ],
 "truncated": false}
```

- Serena call: `find_symbol` with `name_path_pattern: "/"`, `substring_matching: true`,
  `relative_path: path`, `depth: 1`, `include_body: false`.
- `name` is the last segment of `name_path` without its `[i]`. A member's `name_path` is its
  parent's `name_path`, `/`, its name, plus `[i]` when its name repeats among its parent's
  members, numbered by start line. That rebuilds Serena's numbering, so any `name_path` the
  overview gives can be passed to references.
- `kind` is Serena's LSP kind name, unchanged (`Function`, `Method`, `Struct`, `Class`,
  `Interface`, `Variable`, `Constant`, `Field`, `Package`, …). `children` is omitted when a
  symbol has none. Top-level symbols and members are ordered by start line.

**`GET /symbols/find?name=<name path>&path=<file or dir>&body=<bool>&substring=<bool>`: find
symbol.** `name` is required and is a Serena name path pattern (`Total`, `Circle/Area`,
`/Circle`, `Area[1]`). `path` is optional and limits the search to a file or directory. `body`
and `substring` read like the code routes' flags (`true` or `1`).

```json
{"ref": "main", "commit": "<sha>", "synced_at": "…",
 "symbols": [
   {"name": "Total", "name_path": "Total", "kind": "Function", "path": "pkg/shapes/shapes.go",
    "start_line": 32, "end_line": 38, "body": "func Total(shapes ...Shape) float64 {\n…}"}
 ],
 "truncated": false}
```

- Serena call: `find_symbol` with `name_path_pattern: name`, `relative_path: path` (`""` when
  absent), `include_body: body`, `substring_matching: substring`, `depth: 0`.
- `body` is present only when asked for, and on a symbol that has one. No match is `symbols: []`
  with 200, not an error.
- An unscoped find is what is slow on a cold instance (about 2 minutes on a repository of
  Weaver's size). Past the deadline it answers `code_intelligence_warming`, and the repository's
  slot stays held until Serena finishes (Limits, below).

**`GET /symbols/references?name=<name path>&path=<file>`: find references.** `name` and `path`
are required, and `path` must be the file that defines the symbol, as Serena requires.

```json
{"ref": "main", "commit": "<sha>", "synced_at": "…",
 "references": [
   {"path": "main.go", "line": 11, "text": "\tfmt.Println(shapes.Total(c, &shapes.Square{Side: 3}))",
    "context_before": ["\tc := shapes.Circle{Radius: 2}"], "context_after": ["\tfmt.Println(c.Area())"],
    "symbol": {"name_path": "main", "kind": "Function", "start_line": 10, "end_line": 14}}
 ],
 "truncated": false}
```

- Serena call: `find_referencing_symbols` with `name_path: name`, `relative_path: path`.
- `line`, `text`, `context_before` and `context_after` come from the snippet, and the names match
  `/search`'s matches. `symbol` is the symbol that contains the reference. It is omitted for a
  reference outside any symbol (an `import`, top-level code), which Serena reports as kind `File`
  named after the file's stem. References are ordered by path, then line.

### Order of checks and errors

Each route checks, in this order:

1. The caller and a repository id that parses. Otherwise 401, or 404 `repository not found`, as
   `begin` does today.
2. The query parameters (`name` required, at most 512 bytes and no control characters; `path`
   required where stated). Otherwise 400. These come before access, as `/file` and `/search`
   check `path` and `q`: they reveal nothing about the repository.
3. **Visibility**: `resolveRepoAccess`, unchanged. A missing, deleted, unreadable or system-key
   request is a bare 404 `repository not found`.
4. **Serena configured.** Otherwise 503 `code_intelligence_unavailable`.
5. **The switch** (`SourceRepo.CodeIntelligence`). Off is 409 `code_intelligence_off`.
6. **The mirror**: `ready` and `Resolve("")` as `at` does, which give `ref`, the mirror's head
   and `synced_at`, with the existing `mirror_unavailable`, `repo_not_mirrored`,
   `mirror_not_ready` and `mirror_busy`.
7. **The path, against the mirror's head.** `gitmirror.CleanPath` gives 400 `invalid_path`. One
   `Reader.Tree(…, path, false)` gives 404 `path_not_found` for a path that does not exist, and
   400 `path_not_a_file` for a directory where the route needs a file (overview, references).
   Find checks only that its path exists. This costs one `git ls-tree` and spares Serena's
   single task thread a call that would fail.
8. **The Serena call**, within the deadline and the per-repository slot.

The keys:

| Condition | Status | `error_key` |
|---|---|---|
| `SERENA_URL` unset; the supervisor unreachable, 401, 502 or another unexpected status; a 200 without `X-Weaver-Commit`; an MCP or protocol failure | 503 | `code_intelligence_unavailable` (new) |
| The deadline passed while waiting for the slot, or before the tool call was sent | 503 + `Retry-After: 10` | `code_intelligence_busy` (new) |
| The deadline passed with the tool call sent (Serena is still on it), or the repository's slot is held by such a call | 503 + `Retry-After: 30` | `code_intelligence_warming` (new): Serena is still working on an earlier query (the first one after a start reads the whole repository), so use `search_code` or retry |
| The switch is off | 409 | `code_intelligence_off` (new) |
| The supervisor answers 404 (not listed yet), or 503 with `preparing`, `starting` or `error` | 409 + `Retry-After: 30` | `code_intelligence_not_ready` (new); `params.state` holds the state, and `not_listed` for the 404 |
| The supervisor answers 503 with `unsupported` | 409 | `code_intelligence_unsupported` (new): no Go, TypeScript or Python |
| A directory where a file is needed | 400 | `path_not_a_file` (new) |
| Serena: `FileNotFoundError` (the checkout lags the mirror) | 404 | `path_not_found` (existing) |
| Serena: `No symbol matching` | 404 | `symbol_not_found` (new) |
| Serena: `Found multiple N symbols` | 409 | `symbol_ambiguous` (new); the message lists the candidates' name paths, so the caller can retry with one |
| Serena: `Cannot extract symbols from file`, or `Explicitly requested symbols in '…' while the path is ignored` | 400 | `symbol_file_unsupported` (new): no language server reads this file, or the service ignores it (`vendor/`, `node_modules/`, a gitignored file) |
| Serena: `The answer is too long`, or an answer past the read cap | 400 | `symbol_answer_too_large` (new); the message suggests a `path` or dropping `body` |
| Any other tool error | 400 | `symbol_query_failed` (new); the message is Serena's, without the `Error executing tool …:` prefix, and with the checkout's absolute path replaced by the repository path |
| A non-error answer the parser does not understand | 500, logged at error with the tool and the first 500 bytes | none: a Serena change Weaver must follow |
| `name` empty, too long or with control characters | 400 | `invalid_symbol_name` (new) |

A keyed not-found (`path_not_found`, `symbol_not_found`) passes its key and text, as
`handleRepoCodeError` already does for `ref_not_found`. The new keys go in all nine locale files,
the English text first.

A 409 with `params.state = "error"` reads oddly, but the instance is retried with backoff, which
is what "not ready" tells an agent, and ADEVT-914 shows the error itself.

### Limits

- **Deadline:** 10 s for the whole call (slot wait, session open, tool call), like
  `gitmirror.Reader`. A context deadline or cancellation from the call is `busy`. The session is
  closed after the answer is in hand, in a goroutine, so it never holds the request:
  mcp-go v0.44.0's `StreamableHTTP.Close()` sends its DELETE synchronously on its own
  `context.Background()` with a 5 s timeout, and cannot be given a shorter one.
- **One call in flight per repository**, per API process. Serena serves calls one at a time
  anyway, so a second caller waits for the slot inside its own deadline instead of queueing
  invisibly in Serena.
- **A call that outlives the deadline keeps the slot until Serena is done with it** (owner's
  pick). The tool call runs in a goroutine on a context of its own, bounded at 245 s (Serena's
  `tool_timeout` of 240 s, plus a margin). The caller waits on it with its 10 s deadline. When
  the deadline passes after the tool call was sent:
  - The caller gets `code_intelligence_warming`.
  - The goroutine reads the answer to the end and discards it, then frees the slot. On reaching
    its bound, it cancels the request and frees the slot.
  - While the slot is held this way, every call on that repository answers
    `code_intelligence_warming` at once, without reaching the supervisor. That includes callers
    already waiting for the slot.
  - A deadline that passes before the tool call is sent (waiting for the slot behind a live
    call, or opening the session) is `code_intelligence_busy`, and frees nothing it does not hold.
  - The session's close runs after the goroutine ends.
  - The held calls are bounded too: at most one per repository, each at most 245 s.
- **Caps:**
  - Overview: 1,000 entries (symbols and members together).
  - Find: 100 symbols, and bodies up to 256 KiB in total. A symbol past the body budget comes
    without `body`, and `truncated` is true.
  - References: 200.
  - `truncated` is true whenever anything was left out.
- **Serena's answer size:** every call sends `max_answer_chars: 1000000`, and the client reads at
  most 4 MiB of any response. Past either, the answer is `symbol_answer_too_large`.

### The client: `api/internal/serenaclient`

A new package (designer's call: `codeintel` is the supervisor's, with rules for code that runs
unreviewed repositories, and the API should not link it). It holds:

- `Client`, built from `config.Serena` with an `*http.Client` of its own.
- One method per route, which returns parsed results with the commit: `Overview(ctx, repoID,
  path)`, `Find(ctx, repoID, FindQuery)` and `References(ctx, repoID, name, path)`.
- The per-repository slots.
- Sentinel errors for every row of the table above (`ErrUnavailable`, `ErrBusy`, `ErrNotReady`
  carrying the state, `ErrUnsupported`, `ErrWarming`, `ErrPathNotFound`, `ErrSymbolNotFound`, `ErrAmbiguous`
  carrying the candidates, `ErrFileUnsupported`, `ErrTooLarge`, `ErrQuery` carrying the text,
  and `ErrBadAnswer`).

How it talks to the supervisor:

- mcp-go's `client.NewStreamableHttpClient(<SERENA_URL>/repos/<id>/mcp, …)` with
  `transport.WithHTTPHeaders` for the bearer token and `transport.WithHTTPBasicClient` for an
  `http.Client` whose `RoundTripper` wraps the real one.
- The wrapper records, per session, the `X-Weaver-Commit` of the tool call's response, and the
  status and first 4 KiB of the first response that is not 200 or 202. It also enforces the
  4 MiB read cap.
- Classification uses what the wrapper recorded, never mcp-go's error text. mcp-go turns any 404
  into `ErrSessionTerminated`, and the supervisor's 503 body names the state.
- The `Client` takes an `http.RoundTripper` (or base URL) in its options so its tests can use
  `httptest`.

Parsing lives in one file of that package, with a comment naming the Serena version it was
written against. It is strict: an unexpected type, a missing `body_location`, or a snippet with
no `  >` line is `ErrBadAnswer`, never a guess.

### The service and handler

- `RepoCodeService` gains an optional dependency, declared in `service` and satisfied by
  `*serenaclient.Client`:

  ```go
  type RepoCodeSymbols interface {
      Overview(ctx context.Context, repoID uuid.UUID, path string) (model.CodeSymbolOverview, error)
      Find(ctx context.Context, repoID uuid.UUID, q model.CodeSymbolQuery) (model.CodeSymbolMatches, error)
      References(ctx context.Context, repoID uuid.UUID, name, path string) (model.CodeSymbolReferences, error)
  }
  ```

  A nil `RepoCodeSymbols` means Serena is not configured, as a nil `Reader` means mirroring is
  off. `main.go` sets it only when `config.LoadSerena` returns a configuration, the same nil-
  interface care its comment describes for the reader.
- The result types go in `api/internal/model/repo_code.go`, beside `CodeTree` and
  `CodeSearchResult`.
- Three service methods (`Symbols`, `FindSymbols`, `SymbolReferences`) run checks 3 to 8 and
  return `*RepoCodeAt` (with `Commit` set from Serena's answer, `Ref` and `SyncedAt` from the
  mirror) and the result.
- A `mapSymbolsError` beside `mapRepoCodeError` turns client sentinels into keyed errors.
- Three handlers parse and validate the query, call the service, and shape the JSON above.
  `handleRepoCodeError` keeps its mapping. The new handlers set `Retry-After` for
  `code_intelligence_busy`, `code_intelligence_warming` and `code_intelligence_not_ready` before
  writing.

### E2E stub: `test/e2e/stubs/serena/server.mjs`

- A dependency-free Node server, run as `serena-stub` on port 9140 in `docker-compose.e2e.yml`,
  like `loom-stub`.
- It checks `Authorization: Bearer e2e-serena-token` (401 otherwise) and serves
  `/repos/<id>/mcp`: initialize (with a session id), the initialized notification, `tools/call`
  for the three tools, and DELETE.
- Answers are canned, in Serena 2.1.0's exact text format, copied from the recorded fixtures,
  with `relative_path` set to the path the call asked for (so it exists in the GitHub stub's
  fixture repository, which the API's path check reads). A `name` the stub does not know gives
  Serena's `No symbol matching` error.
- Everything is per repository id, so parallel specs cannot see each other's settings. A
  repository the stub has not been told about is unlisted (404). Control routes, without auth:
  - `PUT /__stub/repos/<id>` with `{"state": "ready" | "preparing" | "starting" | "error" |
    "unsupported", "commit": "<sha>", "delay_ms": N}`. `ready` serves MCP with
    `X-Weaver-Commit: <commit>`, any other state answers 503 with that state as the supervisor
    does, and `delay_ms` holds each tool call that long.
  - `DELETE /__stub/repos/<id>` makes it unlisted again.
- The spec reads the mirror's head from `GET /repositories/{id}/branches` and hands it to the
  stub, so the stub needs no access to the fixture repository and the fixture need not be
  deterministic.

### Tests

- **`serenaclient`** runs against an `httptest` server that is a real MCP streamable HTTP server
  (mcp-go's `server` package), wrapped in a handler that checks the bearer token and adds
  `X-Weaver-Commit`. Its three tools return the recorded fixtures. Copy them into
  `api/internal/serenaclient/testdata/serena-2.1.0/`, with a README naming the Serena version,
  the three scratch repositories (copy them too) and how they were recorded. A test fails if a
  tool call's arguments differ from the fixture's `arguments`. The parser is tested on every
  fixture, in all three languages. It covers:
  - the exact tool arguments each method sends, which pins the `/` overview call and
    `max_answer_chars`
  - the commit read from the header, and a 200 without it
  - 0-based to 1-based lines, member `name_path`s with and without repeats (the TypeScript
    overloads), ordering by line whatever order Serena gave (the TypeScript overview), a
    `File`-kind reference without `symbol`, and an empty file
  - each cap and `truncated`, and the body budget
  - 401, 404, 502 and 503 with each state, and connection refused
  - each Serena error text, the too-long text and an over-cap response
  - the deadline and slot contention (a tool that blocks), and DELETE after the call
  - the hold:
    - a tool that blocks past the deadline gives `ErrWarming`
    - a second call during the hold gives `ErrWarming` at once, without reaching the server,
      and so does a caller that was waiting for the slot
    - the slot frees when the blocked tool answers, and the next call succeeds
    - the bound frees it when the tool never answers (with the bound shortened through an option)
    - a deadline that passes while waiting for a live call's slot gives `ErrBusy`
  - an answer it does not understand
- **Service** (`api/internal/service`, with a fake `RepoCodeSymbols` and the existing fakes):
  - each leg of the visibility rule (system admin; namespace owner, admin and member; a
    non-customer member of a project the repository is assigned to) answers
  - a customer member of that project, a member of a deleted project, a stranger, a system key
    and a deleted repository each get a bare not-found
  - each refusal: not configured, switch off, `repo_not_mirrored`, `mirror_not_ready`, an invalid
    path, a missing path, a directory for the overview and for references, and each client
    sentinel mapped to its key
  - `ref`, `commit` and `synced_at` on the answer, and that a refused caller never reaches the
    client
- **Handler** (`api/internal/handler`, chi-wired), per route: the response shape, parameter
  validation, each status the table names, and `Retry-After`.
- **E2E** (`test/e2e/tests/projects/code-intelligence.spec.ts`, API-level through Playwright's
  `request`, against the stub): a mirrored fixture repository with the switch on answers all
  three routes with the stub's commit. It also covers:
  - the switch off gives 409 `code_intelligence_off`
  - stub state `starting` gives 409 `code_intelligence_not_ready`
  - unlisted gives 409 with `params.state = "not_listed"`
  - `unsupported` gives 409 `code_intelligence_unsupported`
  - a stub repository with `delay_ms` past the deadline (about 15 s) gives 503
    `code_intelligence_warming`, an immediate second call gives the same, and a call after the
    delay has passed answers
  - a user outside the namespace and its projects gets 404
  - an unknown symbol gives 404 `symbol_not_found`
- **i18n:** the completeness suite covers the locales.

### Docs

- `docs/ARCHITECTURE.md`, "Code intelligence": the three routes, the client, the order of
  checks, the limits.
- `docs/claude/checking-the-serena-service.md`: a step that calls the three API routes against
  the real service, and checks the `/` overview and the recorded fixtures at every Serena bump.
- `api/CLAUDE.md`: a rule that Serena's text is parsed only in `serenaclient`, against fixtures
  recorded from the pinned version, re-recorded with every bump (**Enforced** by the client
  tests for today's format), and a rule naming `RepoCodeSymbols` as the only way the API
  reaches the supervisor.
- `RELEASE_NOTES.md`.

## Calls made by the designer (the owner may overrule)

1. **Route names and shapes**: `/symbols`, `/symbols/find`, `/symbols/references`. The fields
   follow `/file` and `/search`: `path`, `start_line`, `end_line`, `text`, `context_before`,
   `context_after`, `truncated`.
2. **Extend `RepoCodeService` and `RepoCodeHandler`** rather than add a parallel service, so the
   visibility rule and mirror checks run through the code the other four routes use.
3. **`ref` and `synced_at` come from the mirror, `commit` from Serena.** Within about 30 s of a
   sync, the commit can trail the mirror's head. The supervisor stops an instance before its
   checkout moves, so an answer never comes from a tree in flux.
4. **The switch is checked in the API** (409 `code_intelligence_off`) before Serena is asked,
   because the supervisor's 404 cannot tell "off" from "not listed yet".
5. **Unlisted, `preparing`, `starting` and `error` all answer 409 `code_intelligence_not_ready`**
   with the state in `params.state`. `unsupported` has its own key because retrying never helps.
6. **The path is checked against the mirror before Serena is called**, which gives consistent
   404s and 400s and spares Serena's single task thread.
7. **No match is 200 with an empty list.** `symbol_not_found` is only for references, where
   Serena itself refuses.
8. **The caps**: overview 1,000 entries, find 100 symbols and 256 KiB of bodies, references 200,
   Serena's answer limit 1,000,000 characters, reads up to 4 MiB.
9. **One call in flight per repository per API process**, waited for inside the deadline. A
   call past its deadline keeps the slot until Serena answers (the owner's pick of how). The
   split between `busy` (nothing reached Serena) and `warming` (Serena is still on a call) is
   the designer's.
10. **A fresh MCP session per call**, through mcp-go, with a `RoundTripper` that captures the
    commit header and the supervisor's own errors.
11. **The client is a new package, `api/internal/serenaclient`**, not part of `codeintel`.
12. **No `ref` parameter**: the routes serve the default branch only, and each answer says which
    commit.

13. **The parser stays strict across languages.** The recorded answers show one structure in
    Go, TypeScript and Python, so anything else is `ErrBadAnswer` and a logged 500. A degraded
    answer would hide a Serena change.
14. **A reference outside any symbol has no `symbol`.** Serena's stand-in (kind `File`, the
    file's stem as its name) would read as a symbol that does not exist.
15. **The session closes in a goroutine** after the answer, because mcp-go's `Close()` takes up
    to 5 s on a context of its own.
16. **The E2E stub is told each repository's state and commit by the spec**, per repository id.

## Left to the builder

- Exact Go type and function names beyond those named here, and how the client's options are
  passed.
- The `Retry-After` values (10 s for busy, 30 s for warming and not ready proposed).
- How the stub's canned answers are kept in step with the Go fixtures (shared files or copies).
- Whether `serenaclient` needs a package `CLAUDE.md` of its own, or `api/CLAUDE.md`'s rules cover
  it within budget.
