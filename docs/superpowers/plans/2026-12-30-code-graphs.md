# Code graphs for Weaver's repositories: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** After every sync of the default branch, Weaver's worker builds a code graph of each switched-on repository with graphify, and agents (three MCP tools) and people (a **Code graph** tab) can ask it how the code fits together.

**Architecture:** The worker exports one commit from the bare mirror, runs the pinned `graphify` command in a root directory of its own, and stores Weaver's corrected, compressed form in Postgres under a lease. A pure Go package, `api/internal/codegraph`, holds everything about graphs (reading graphify's output, groups, questions, routes) and knows neither the database nor HTTP. The API decodes the stored form, caches it and serves five read routes; the MCP tools and the page are clients of those routes, and the page draws with the memory graph's canvas.

**Tech Stack:** Go 1.25 (chi, `database/sql`, zerolog, `os.Root`), PostgreSQL, graphify 0.9.138 (Python 3.12, installed with uv), the Go MCP server, React with TanStack Query, i18next and Sigma 4, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-30-code-graphs-design.md`. "Spec 3" is section 3 of its Design, "the lists" its last section. Read it before any task: the plan does not repeat its reasons.

## Global Constraints

- **Commits:** prefix every message with `[ADEVT-2079]`; never add a `Co-Authored-By` trailer (the hook that refuses it is not installed in loom worktrees); stage by path; never amend or rebase.
- **Toolchain:** run Go, Node and npm through a `make` target or the pinned toolchain (`mise exec -- <cmd>`; on a machine without mise, `nix develop -c <cmd>`). Builds and tests go through `loom job` where loom runs the session.
- **graphify is the extractor and nothing else:** `graphifyy[sql]==0.9.138`, and only `graphify extract <dir> --code-only --out <out> --max-workers 2`. No MCP server, hook, or model pass of its own.
- **Nothing is written to a repository or a mirror.** Git runs only through `api/internal/vcs/gitmirror`, and `readAllowed` gains no subcommand.
- **The extractor never sees a secret.** Its environment is exactly `PATH`, `HOME` and `LANG`. With `GRAPHIFY_ROOT` set it runs inside that directory as 65534:65534, and a refusal fails the build: it never falls back to running outside.
- **Access before anything else:** every route resolves the repository through `RepoCodeService.visibleRepo` first, and someone who can't read it gets the bare 404, whatever the state of its graph.
- **Every answer names its commit** and says when it is behind, why, and how many files were skipped.
- **Text from a repository is plain text** (names, comments, paths): React text children on the page, one line (`oneLine`) in a tool result. Never Markdown, HTML or `<Trans>`.
- **Errors:** wrap with context; user-facing ones are `model.NewKeyedError(sentinel, key, msg, params)`; every key gets `errors.<key>` in `web/src/i18n/en.json` and the eight other locale files, and the English message equals the English locale text.
- **SQL:** run every new or changed query through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`); cast a bare parameter in a `CASE`. Times are UTC.
- **Numbers the spec fixes:** 20,000 files, 200 MB, 1 MB a file; comments 400 characters; poll 1 minute, build limit 5 minutes; waits of 5 minutes doubling to 6 hours; a question or name of at most 500 characters; 30 nodes by default and at most 100; six starts; ten fits of a name; three routes of at most eight steps; 20 most linked functions and definitions; 200 links of a node; four decoded graphs in memory; on the page groups of ten, 150 groups, three strongest lines, 15 seconds.
- **Rule files are nearly full** (`api/CLAUDE.md`, `web/CLAUDE.md`): new rules go in `api/internal/codegraph/CLAUDE.md` (Task 8). `make lint-docs` passes at the end of every task that touches a doc, or a test name or path a doc cites.

## Review Focus

1. **A repository with no code to map** (only Markdown). A graph with nothing in it is stored, and the tools and the page say there is no code to map: no error, no empty canvas. Tests in Tasks 8, 11, 12 and 15.
2. **An upgrade that changes the stored form.** Until the worker has built the new one, the old row reads as "being built", never as a 500. Test in Task 11.
3. **The switch is turned off while a build runs.** The finished build must not bring the graph back. Tests in Tasks 9 and 10.
4. **A question of common or unknown words only** ("how does it work?"). The answer says which words the graph doesn't have, or asks for the words the code would use, rather than nothing. Tests in Tasks 6 and 12.
5. **File names with spaces, `#`, brackets or letters outside ASCII.** They reach the extractor, come back as a node's path, can be given back as a name, and their link opens the file. Tests in Tasks 2, 8 and 15.

---

### Task 1: The switch

**Files:**
- Create: `api/internal/database/migrations/000131_source_repository_code_graph.up.sql` and `.down.sql` (`make migrate-new name=source_repository_code_graph`)
- Modify: `api/internal/model/source_repo.go`, `api/internal/repository/source_repo.go`, `api/internal/service/source_repo.go`, `api/internal/handler/source_repo.go`, `api/internal/handler/system_setting.go`, `api/cmd/server/main.go`, `web/src/api/repositories.ts`, `web/src/components/repositories/repositoryForm.ts`, `web/src/components/repositories/RepositoryFormModal.tsx`, `web/src/components/repositories/RepositorySummary.tsx`, `web/src/components/repositories/RepositoryCatalog.tsx`, the nine files in `web/src/i18n/`
- Test: `api/internal/repository/source_repo_test.go`, `api/internal/service/source_repo_test.go`, `api/internal/handler/source_repo_test.go`, `api/internal/handler/system_setting_test.go`, `web/src/components/repositories/repositoryForm.test.ts`, `web/src/utils/agentSession.test.ts` (its fixture), `test/e2e/lib/api.ts`, `test/e2e/tests/projects/namespace-repositories.spec.ts`

**Interfaces:**
- Produces: `model.SourceRepo.CodeGraph bool`; column `source_repositories.code_graph BOOLEAN NOT NULL DEFAULT false`; `code_graph` in the repository's response and PATCH; `(*SystemSettingHandler).SetCodeGraphAvailable(on bool)` and the public setting `code_graph_available`; `SourceRepo.code_graph: boolean` in the web app; locale keys `repositories.codeGraph`, `repositories.codeGraphHint`, `errors.code_graph_admin_only`.

The switch copies `code_intelligence` everywhere it stands: `grep -rn "code_intelligence\|CodeIntelligence\|codeIntelligence" api web/src test/e2e` lists the places, and each of the files above has its counterpart beside it.

- [ ] **Step 1: Write the failing tests**, beside the `CodeIntelligence` ones they copy.
  - `TestSourceRepoColumns_IncludeCodeGraph`, `TestUpdate_WritesCodeGraph`, `TestUpdateNamespaceRepo_CodeGraph` (a namespace admin's request is refused whole, its other fields included).
  - `TestUpdateNamespace_CodeGraph_SystemAdmin`: PATCH `{"code_graph": true}` answers 200 with `"code_graph": true`. `_NamespaceAdminForbidden`: 403 with `error_key` `code_graph_admin_only`, and the repository unchanged. `_AbsentUnchanged`: a PATCH of the name keeps it on. `_NotBoolean`: `"yes"` answers 400. `TestGetNamespace_CarriesCodeGraph`.
  - `TestGetPublic_CodeGraphAvailable`: `true` after `SetCodeGraphAvailable(true)`, `false` without it.
  - `repositoryForm.test.ts`: a changed switch is sent as `code_graph`; an unchanged one, and a changed one the form doesn't show, are not.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/repository ./internal/service ./internal/handler -run 'CodeGraph' -race` does not compile (no field `CodeGraph`).
- [ ] **Step 3: Implement.** `main.go` calls `SetCodeGraphAvailable(mirrorCfg.Enabled())`. The form shows the toggle to a system administrator who edits a repository while `code_graph_available` is true; the badge on the catalog and the summary is `<Badge color="indigo">` with `repositories.codeGraph`. English texts:
  - `repositories.codeGraph`: `Code graph`
  - `repositories.codeGraphHint`: `Builds a map of this repository's code after each sync of the default branch. Turn it on only for repositories you trust.`
  - `errors.code_graph_admin_only`: `Only a system administrator can change the code graph.`
- [ ] **Step 4: Extend the E2E spec.** In `namespace-repositories.spec.ts`, beside the code intelligence cases: a system administrator turns **Code graph** on in the edit form and the catalog shows the badge; a namespace admin's form has no such switch, and their PATCH answers `{status: 403, errorKey: 'code_graph_admin_only'}` through `tryUpdateNamespaceRepository`.
- [ ] **Step 5: Run the tests.** `cd api && go test ./internal/repository ./internal/service ./internal/handler -race`, `cd web && npm run lint && npm run typecheck && npx vitest run`, and the one spec as `docs/claude/e2e-one-spec-docker.md` says. All pass.
- [ ] **Step 6: Commit.** `[ADEVT-2079] Add a code graph switch to repositories, for system administrators`

---

### Task 2: Export a commit's files from a mirror

**Files:**
- Create: `api/internal/vcs/gitmirror/reader_export.go`, `api/internal/vcs/gitmirror/reader_export_test.go`
- Modify: `api/internal/vcs/gitmirror/reader.go`, `docs/claude/adding-a-mirror-read.md`

**Interfaces:**
- Produces:
  ```go
  type ExportOptions struct {
      Keep     func(path string) bool // asked for each regular file, by its path in the repository
      MaxFile  int64                  // a larger file is skipped, not written
      MaxFiles int                    // more files to write than this is ErrExportTooLarge
      MaxBytes int64                  // and so are more bytes in all
  }
  type Exported struct {
      Paths   []string // written, in git's order
      Skipped []string // wanted by Keep, but over MaxFile or with a path that is not local
      Bytes   int64
  }
  var ErrExportTooLarge = errors.New("export too large")
  func (r *Reader) Export(ctx context.Context, repoID uuid.UUID, commit string, dst *os.Root, opts ExportOptions) (Exported, error)
  ```

- [ ] **Step 1: Write the failing tests**, with the helpers of `reader_test.go` (`newMirrorWith`, `readerFor`, `gitT`, `fakeGit`).
  - `TestReader_Export_WritesTheKeptFiles`: a mirror that also holds `src/price list #1 (é).ts` and `web/[id]/page.tsx`; `Keep` takes `.go`, `.ts`, `.tsx`, `.bin` and `noeol.txt`. The bytes on disk equal `git show <commit>:<path>`, `Paths` lists exactly those files, `Bytes` is their sum, and nothing else is in the directory.
  - `TestReader_Export_LeavesLinksAndSubmodulesOut`: with `Keep` always true, the symbolic link `link` and a submodule (made as `TestReader_Tree_Submodule` does) are neither written nor in `Skipped`.
  - `TestReader_Export_SkipsALargeFile`: `MaxFile` one byte below a file's size puts it in `Skipped` and leaves it off the disk.
  - `TestReader_Export_TooLarge`: one file, then one byte, over the limit gives `ErrExportTooLarge` with an empty directory: the limits are checked on the listing, before any file is read.
  - `TestReader_Export_StaysInsideTheDirectory`: a tree made with `git mktree` whose entry is a subtree named `..` holding `evil.go` puts `../evil.go` in `Skipped`, and the directory's parent gains nothing.
  - `TestReader_Export_StopsWithItsContext`: a `fakeGit` whose `cat-file` hangs is killed at the caller's deadline and the error wraps `context.DeadlineExceeded`; the reader's own 10 seconds don't apply to it.
  - `TestReader_Export_NoCommitOrMirror`: `ErrRefNotFound`, `ErrMirrorMissing`.
  - `TestReadRunner_StreamRefusesWhatRunRefuses`: an unlisted subcommand and a refused option give `ErrSubcommandNotAllowed` from the new method too.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/vcs/gitmirror -run 'Export|StreamRefuses' -race` does not compile.
- [ ] **Step 3: Implement.** `treeRecord` gains `object string`. `Export` lists with `ls-tree -r --long -z <commit>` through `run` with an output cap of 64 MB (a listing cut there is `ErrExportTooLarge`), keeps modes `100644` and `100755`, puts a path that fails `filepath.IsLocal` in `Skipped`, then reads all objects from one `cat-file --batch` with their IDs on its standard input and copies each to `dst` (files 0644, directories 0755). For that, `readRunner` gains
  ```go
  func (r *readRunner) stream(ctx context.Context, dir string, stdin io.Reader, read func(io.Reader) error, args ...string) error
  ```
  which takes a slot, the environment, the wrapper and the process group as `run` does, and shares its check of the arguments through one function both call. It has no deadline or output cap of its own.
- [ ] **Step 4: Run the package's tests.** `cd api && go test ./internal/vcs/gitmirror -race` passes.
- [ ] **Step 5: Extend the guide** with when to use `stream` (many objects, the caller's deadline) and that a reader writes files only through an `os.Root`. `make lint-docs` passes.
- [ ] **Step 6: Commit.** `[ADEVT-2079] Read a commit's files out of a mirror into a directory`

---

### Task 3: The extractor in the worker's image, and a recorded sample

**Files:**
- Create: `api/graphify/pyproject.toml`, `api/graphify/uv.lock`, `api/internal/codegraph/version.go`, `api/internal/codegraph/graphifyignore`, `api/internal/codegraph/testdata/sample/` (Appendix A), `api/internal/codegraph/testdata/sample.graph.json`, `scripts/record-code-graph-sample.sh`
- Modify: `docker/Dockerfile.worker`, `docker-compose.yml`
- Test: `api/internal/codegraph/version_test.go`

**Interfaces:**
- Produces: `const ExtractorVersion = "0.9.138"`; `//go:embed graphifyignore` as `var ignoreText string`; the image's `GRAPHIFY_ROOT=/opt/graphify` and `GRAPHIFY_BIN=/usr/local/bin/graphify`; the build stage `graphify`.

- [ ] **Step 1: Write the failing tests.** `TestExtractorVersion_IsTheLockedOne`: `api/graphify/uv.lock` holds the package `graphifyy` at `ExtractorVersion`, and `pyproject.toml` requires `graphifyy[sql]==` the same. `TestSample_WasRecordedByThatVersion`: `graph.graphify_version` in `testdata/sample.graph.json` equals it, and the file has 51 `nodes` and 97 `links`.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/codegraph` fails: no such files.
- [ ] **Step 3: Write the project and its lock.** `pyproject.toml`: `[project]` with `name = "weaver-graphify"`, `version = "0"`, `requires-python = "==3.12.*"`, `dependencies = ["graphifyy[sql]==0.9.138"]`; `[tool.uv]` with `package = false`. Lock it with `uv lock` of uv 0.13.0 inside `python:3.12.16-slim-bookworm`. Expected: 33 packages, with manylinux wheels for x86_64 and aarch64.
- [ ] **Step 4: Add the stage to `docker/Dockerfile.worker`.** This text was tried on 2026-12-30: all three graphs came out byte for byte as from a plain install.
  ```dockerfile
  # The code graph's extractor (task repository.code_graph): graphify, from api/graphify/uv.lock alone.
  FROM python:3.12.16-slim-bookworm AS graphify
  ARG UV_VERSION=0.13.0
  RUN pip install --no-cache-dir uv==${UV_VERSION}
  ENV UV_PROJECT_ENVIRONMENT=/usr/local UV_LINK_MODE=copy UV_NO_CACHE=1
  WORKDIR /srv
  COPY graphify/pyproject.toml graphify/uv.lock ./
  RUN uv sync --frozen --no-dev --no-install-project --no-build
  # What the extractor sees and nothing else: Python with graphify, the C libraries, a writable
  # /dev/shm and /work. No shell, no su, no set-uid bit.
  RUN pip uninstall -y -q uv pip \
   && mkdir -p /rootfs/usr /rootfs/etc /rootfs/dev/shm /rootfs/work \
   && cp -a /usr/local /usr/lib* /rootfs/usr/ \
   && cp -a /lib* /rootfs/ \
   && cp -a /etc/ld.so.cache /rootfs/etc/ \
   && chmod 1777 /rootfs/dev/shm \
   && find /rootfs -perm /6000 -exec chmod a-s {} +
  ```
  The final stage gains `COPY --from=graphify /rootfs /opt/graphify` and `ENV GRAPHIFY_ROOT=/opt/graphify GRAPHIFY_BIN=/usr/local/bin/graphify`. In `docker-compose.yml` the worker's memory limit becomes `1G`, with a comment: the extractor needs about 270 MB for a repository of 1,500 files.
- [ ] **Step 5: Add the sample.** Write the files of Appendix A under `testdata/sample/`, and `graphifyignore` with the six lines `go.mod`, `package.json`, `pnpm-workspace.yaml`, `tsconfig*.json`, `jsconfig.json`, `Cargo.toml`. `scripts/record-code-graph-sample.sh` (`#!/usr/bin/env bash`, no arguments) builds the stage (`docker build --target graphify -f docker/Dockerfile.worker api`), copies the sample and the ignore file (as `.graphifyignore`) into a temporary directory called `repo`, runs `graphify extract` on it there and writes the output, indented and in its own key order, to `testdata/sample.graph.json`. Run it.
- [ ] **Step 6: Run the tests and check the image.** `cd api && go test ./internal/codegraph` passes. `docker build -f docker/Dockerfile.worker -t weaver-worker:code-graph api`, then:
  - `docker run --rm --entrypoint /bin/sh weaver-worker:code-graph -c 'chroot "$GRAPHIFY_ROOT" "$GRAPHIFY_BIN" --version'` prints `graphify 0.9.138`;
  - `docker run --rm --entrypoint /bin/sh weaver-worker:code-graph -c 'ls /opt/graphify /opt/graphify/usr; git --version'` shows no `bin` or `sbin`, and git as before.

  `make check-toolchain` passes.
- [ ] **Step 7: Commit.** `[ADEVT-2079] Put graphify in the worker's image, in a root directory of its own`

---

### Task 4: Read graphify's output, and correct it

**Files:**
- Create: `api/internal/codegraph/graph.go`, `files.go`, `graphify.go`, `comment.go`
- Test: `api/internal/codegraph/files_test.go`, `graphify_test.go`, `comment_test.go`

**Interfaces:**
- Produces:
  ```go
  type Kind uint8 // KindFile, KindFunction, KindDefinition; String gives "file", "function", "definition"
  type Node struct {
      ID, Name, Path string // Name as printed: a method carries its type, "PushService.Notify()"
      Line           int    // 1-based; 0 for a file
      Kind           Kind
      Comment        string // at most 400 characters, on one line
      Group          int    // index into Graph.Groups
  }
  func (n Node) Where() string // "path:line", or the path alone when Line is 0
  type Link struct {
      From, To int // indexes into Graph.Nodes
      Relation string // graphify's word (calls, imports_from), or Weaver's implemented_by
      Guess    bool
  }
  type Group struct{ ID, Name, Place string }
  type Graph struct {
      Nodes  []Node // by ID
      Links  []Link // by From, then To; at most one for a pair of nodes, none from a node to itself
      Groups []Group
  }
  func (g *Graph) FilesRead() int // distinct paths among the nodes
  func IsCode(path string) bool    // a file the graph covers
  func IsProject(path string) bool // a project file, written beside the code only so that imports resolve
  const IgnoreFile = ".graphifyignore"
  func IgnoreText() string
  var ErrExtractorVersion = errors.New("graphify is not the pinned version")
  // FromGraphify reads graph.json. code is the exported directory, files the code files in it.
  func FromGraphify(r io.Reader, code fs.FS, files []string) (*Graph, error)
  ```
  Until Task 5, `Groups` is empty and every `Node.Group` is 0.

The rules are the corrections table of spec "Constraints", "The comment above a definition" and the file lists of "the lists". What they leave open:
  - A node is a file when the last part of its label is its path's last part, a function when its label ends in `()`, otherwise a definition. A label that starts with `.` takes the label of the node its `method` link comes from. Names are cut at 200 characters.
  - A `rationale` node is dropped, and its label becomes the comment of the node its `rationale_for` link points to.
  - Each line of a comment loses its marks (`^(/\*\*?|\*/|\*|//+|#+!?|--)\s?` at its start, `\*/` at its end) and is trimmed; the lines are joined with one space.
  - When two links join the same pair of nodes, the first stays, unless it is `contains`.
  - A `dispatches_to` link goes when its source's owner has exactly one `method` link and more than three such links leave the source. Every other one stays, and adds one `implemented_by` guess from the interface to the type, unless those two are already linked.

- [ ] **Step 1: Write the failing tests.**
  - `TestIsCode`. Kept: `api/cmd/server/main.go`, `web/src/App.TSX`, `db/schema.sql`, `latest/contest.go`, `src/builder/a.ts`. Left out: `api/x_test.go`, `test/e2e/a.ts`, `src/a.test.ts`, `src/a.spec.tsx`, `src/a.stories.jsx`, `Vendor/x.go`, `web/node_modules/a.js`, `x/testdata/a.go`, `dist/a.js`, `target/a.rs`, `lib/jquery.min.js`, `types/a.d.ts`, `conftest.py`, `test_a.py`, `a_test.py`, `README.md`, `a.json`, `go.mod`, `Dockerfile`, `.graphifyignore`.
  - `TestIsProject`. True: `go.mod`, `web/tsconfig.app.json`, `web/package.json`, `Cargo.toml`, `pnpm-workspace.yaml`, `web/jsconfig.json`. False: `go.sum`, `web/package-lock.json`, `test/e2e/package.json`, `web/node_modules/react/package.json`.
  - `TestFromGraphify_Sample`, over `testdata/sample.graph.json` and `os.DirFS("testdata/sample")`: 43 nodes (9 files, 21 functions, 13 definitions), 66 links of which 7 are guesses, `FilesRead()` 9, nodes in ID order. Links by relation: `contains` 23, `references` 14, `calls` 11, `method` 11, `dispatches_to` 2, `imports` 2, `implemented_by` 1, `imports_from` 1, `indexes` 1.
  - One subtest for each row of the corrections table, over the same graph: the file `cmd/shop/main.go` has one link, `contains main()`, while `OrdersPage.tsx -imports_from> orders.ts` stays; no node is called `context.Context`; `OrderService.Place()`, `OrderStore.LoadOrder()` and `EmailSender.Send()` carry their types; no `dispatches_to` leaves `Sender.Send()`, while `OrderStore.LoadOrder() ~dispatches_to> OrderRepository.LoadOrder()` stays and `OrderStore ~implemented_by> OrderRepository` is there once; a node added to the JSON from `web/package.json` is dropped.
  - Places and comments: `OrderService.Place()` is at `internal/service/orders.go:30` with `Place prices an order, saves it and tells the customer. A discount applies from the hundredth order on.`; `daily_report()` has `Counts the orders of one day.`; the table `orders` has `Every order a customer placed.`; `EmailSender.Send()` and `orders_by_price` have none; `schema.sql` prints without a line.
  - `TestFromGraphify_OtherVersion`: version `0.9.139`, and no version at all, give `ErrExtractorVersion`.
  - `TestFromGraphify_OddInput`: `links` before `nodes` gives the same graph; a link to an unknown ID, a line past the file's end and a file that is not in `code` are survived; a cut file is an error, never a panic.
  - `TestComment`, a table: a `//` block, `/** … */`, `#`, `--`, a decorator and an `export default` line in between (skipped), a blank line in between (no comment), a definition on line 1 (no comment), 15 lines (the nearest 14), 401 characters outside ASCII (cut to 400 characters, not bytes).
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/codegraph` does not compile.
- [ ] **Step 3: Implement.** Decode with `json.Decoder` tokens, one array element at a time. Read each source file once, for all its nodes.
- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/codegraph -race` passes.
- [ ] **Step 5: Commit.** `[ADEVT-2079] Read graphify's graph and correct what would mislead`

---

### Task 5: Mend and name the groups, and the stored form

**Files:**
- Create: `api/internal/codegraph/groups.go`, `encode.go`
- Modify: `api/internal/codegraph/graphify.go`, `version.go`
- Test: `api/internal/codegraph/groups_test.go`, `encode_test.go`

**Interfaces:**
- Consumes: Task 4's `Graph`, and graphify's `community` of each node, which `FromGraphify` passes on.
- Produces: `FromGraphify` fills `Groups` and `Node.Group`; `const FormatVersion = 1` (raised whenever the stored form, or what `FromGraphify` keeps, changes); `func (g *Graph) Encode() ([]byte, error)`; `func Decode(data []byte) (*Graph, error)`.

The rules, from spec 3 step 4, with what it leaves open:
  1. Split each community into the parts that its own kept links hold together. Number the parts by their lowest node.
  2. The largest part of a community (the lowest number on a tie) keeps the group. Any other part of ten or more nodes becomes a group.
  3. The remaining parts, smallest first (by their size as split) and then by number, each join the group or part they have the most links with (the lowest number on a tie), together with whatever has joined them. A part without links stays a group.
  4. A group's name is its member with the most links inside the group; on a tie the one with more links in all, then the lowest ID. A function or definition wins over a file, unless the best file has at least three times its links inside. `Group.ID` is that member's ID.
  5. `Place` is the most common folder among the members (the first by name on a tie, `""` for the repository's root). When two groups share a name and a place, both take the path of the member they are named after instead.
  6. `Groups` is ordered by size, largest first, then by ID.

- [ ] **Step 1: Write the failing tests.**
  - `TestGroups_Sample`, as name, place and size: `PaperSender` `internal/service` 8, `OrderService` `internal/service` 7, `fetchOrders()` `web/src/api` 6, `Order` `internal/store` 5, `main()` `cmd/shop` 4, `OrderHandler` `internal/api` 3, `orders` `internal/store` 3, `daily_report()` `tools` 3, `OrderService.Place()` `internal/service` 2, `OrderHandler.ServeHTTP()` `internal/api` 1, `EmailSender.Send()` `internal/service` 1.
  - Hand-made graphs: `TestGroups_APieceOfTenBecomesAGroup` (a community in parts of 12, 11 and 2 gives two groups, and the two nodes go where they link most); `TestGroups_NamedAfterAFile` (inside links 6 against 2 name the file, 5 against 2 the definition); `TestGroups_SameNameSameFolder` (both show their file).
  - `TestEncode_RoundTrip`: `Decode(Encode(g))` equals `g` for the sample and for a graph with nothing in it, and two encodings are the same bytes.
  - `TestFormatVersion_RisesWithTheStoredForm`: the stored form of a small hand-made graph that uses every field, unpacked, has the SHA-256 the test lists for the current `FormatVersion`. Its failure says to raise the version and add a line to the list, never to change one.
  - `TestDecode_Refuses`: random bytes, a cut body, a link, group or string index past its table, and a gzip that unpacks to more than 256 MB each give an error, not a panic.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/codegraph -run 'Groups|Encode|Decode'`.
- [ ] **Step 3: Implement.** The stored form is gzip over JSON, with paths and relations in tables and nodes and links as arrays of indexes. `Decode` checks every index.
- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/codegraph -race` passes.
- [ ] **Step 5: Commit.** `[ADEVT-2079] Mend graphify's groups, name them, and store a graph compactly`

---

### Task 6: Questions and names

**Files:**
- Create: `api/internal/codegraph/words.go`, `index.go`, `search.go`, `names.go`
- Test: `api/internal/codegraph/words_test.go`, `search_test.go`, `names_test.go`

**Interfaces:**
- Consumes: `Graph` (Tasks 4 and 5).
- Produces:
  ```go
  func NewIndex(g *Graph, repository string) *Index // repository: its short name, "weaver"; safe for concurrent use
  func (x *Index) Graph() *Graph
  func (x *Index) Degree(node int) int
  func (x *Index) Members(group int) []int      // most links inside the group first, then most in all, then ID
  func (x *Index) LinksAmong(nodes []int) []int // indexes into Graph.Links, in its order
  type Neighbour struct{ Node, Link int }
  func (x *Index) Neighbours(node int) []Neighbour // sure links before guesses, then most linked, then ID
  type Answer struct {
      Nodes   []int    // best first
      Links   []int    // among Nodes
      Matched int      // nodes with at least one of the question's words
      Unknown []string // the question's words the graph does not have, as typed
  }
  func (x *Index) Search(question string, limit int, expand bool) Answer
  const MaxFits = 10
  type NotFoundError struct{ Name string }
  type AmbiguousError struct {
      Name       string
      Fits       int
      Candidates []string // ten: a node's "name path:line", a group's "name · place"
  }
  func (x *Index) Find(name string) ([]int, error)      // 1 to MaxFits nodes, by ID
  func (x *Index) FindGroup(name string) (int, error)
  func (x *Index) ByID(id string) (int, bool) // the node with exactly this ID
  ```

The rules are spec 5 ("A question", "A name") and "the lists". What they leave open:
  - The repository's own name is left out of a question wherever its words stand next to each other in order, so `task-runner` drops "task runner" and keeps a lone "task".
  - Words split by hand, in one pass over the runes: Go's regular expressions have no lookahead. Letters outside ASCII are letters, and a run of letters without case is one word.
  - The shares in a score are shares of weight, not counts of words. With `w` the weight of a word, `W` the weight of the question's words that the graph has, each once, and `p` the best place a node has a word in (name 1, first sentence 0.8, rest of the comment 0.4, path 0.3), a node scores `Σ w·p / W`, times `Σ w / W` over the words it has, times `0.7 + 0.3 ×` the question's words in its name over all words of its name (both by `w`; 0 for a name without words, such as `_`), times `1 + 0.06 × log2(1 + links)`, times 0.6 in a `.sql` file.
  - A question's weights are summed over its words in order, never over a map, so two runs agree to the last bit. Ties go to the lower ID.
  - Names typed exactly lead the starts: the whole question when it is a name, else each word in it that has a capital after a small letter, `_`, `.`, `/` or `(`, and fits one to ten nodes in the same case (punctuation at its end and `'s` cut off).
  - `limit` caps the starts too. The growth is a max-heap; a node's priority there counts the link it was reached by.
  - With `expand` false: names equal to the question, then names or paths that start with it, then those that contain it, each most linked first and in any case; a method's bare name counts as a name, and a whole path as equal. Then the nodes its words score.
  - `Find` tries, in the same case and then in any case, stopping at the first that fits: `path:line` and `path:name`; a path (its file node, else the most linked node in it); a full name, with or without `()`; a method's bare name. Then a node's ID. `FindGroup` tries the ID, `name · place`, then the name.

- [ ] **Step 1: Write the failing tests.**
  - `TestWords`, a table of text and words: `RepoMirrorRepository.ClaimDue()` repo mirror repository claim due; `HTTPServer2` http serv 2; `getURLForID` get url for id; `parseHTML5Doc` pars html 5 doc; `userIDs` user id; `APIs` api; `sent`, `sender` send; `notifications`, `notify`, `notified` notif; `verification` verif; `queries`, `queried` query; `processes`, `processing` process; `classes` class; `statuses` status; `focused` focus; `passed` pass; `missing` miss; `addresses` address; `files` fil; `name`, `named` nam; `nodes` nod; `sizes` siz; `created`, `create` creat; `running`, `ran` run; `kept` keep; `built` build; `drawn` draw; `laid` lay; `settings` set; `mapping` map; `tries`, `trying` try; `retries` retry; `größe` größ.
  - `TestSearch_Sample` (repository `shop`):
    - `how is an order's price worked out?`, 8: `OrderService.Place()`, `OrderRow()`, `orders_by_price`, `discount()`, `Order` (in `web/src/api/orders.ts`), `OrderRepository`, `OrdersPage()`, `OrderService`; `Unknown` is `worked`, `Matched` 29; the links are `OrderService -method> OrderService.Place()`, `OrderService.Place() -calls> discount()` and `OrdersPage() -calls> OrderRow()`.
    - `where is a discount applied?`, 4: `OrderService.Place()`, `discount()`, `OrderService`, `OrderHandler.ServeHTTP()`; `Matched` 2.
    - `the shop's zebra` and `how does it work?`: no nodes; `Unknown` is `zebra` and `work`.
    - `who calls SaveOrder?`: the two `SaveOrder()` methods come first.
  - `TestSearch_MatchesOnly_Sample` (`expand` false): `order` gives both `Order`, then `OrderService`, `OrderService.Place()`, `OrderStore`, `OrderRepository`; `price list` gives `OrdersPage()` first; `discount` gives `discount()`, then `OrderService.Place()`.
  - `TestSearch_ANameWithoutWords`: a node called `_` whose comment has the question's word gets a finite score and its place in the order.
  - `TestSearch_OwnName`: with the repository `task-runner`, "how does task-runner start a task" keeps one `task`.
  - `TestFind_Sample`: `OrderService.Place`, `OrderService.Place()`, `Place`, `place`, `internal/service/orders.go:30`, `internal/service/orders.go:Place` and `service_orderservice_place` each give that one node; `internal/service/orders.go` its file node; `Order` two nodes; `Send` five.
  - `TestFind_AFileWithoutANode`: its path gives the most linked node in it. `TestFind_NotFoundAndAmbiguous`: eleven `X.Create()` make `Create` an `AmbiguousError` with `Fits` 11 and ten candidates; nothing gives `NotFoundError`.
  - `TestFindGroup`: ID, `OrderService`, `OrderService · internal/service`, any case; two groups of one name are ambiguous with their places. `TestByID`: an ID gives its node; a name, a path and an empty string give none.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/codegraph` does not compile.
- [ ] **Step 3: Implement.** Words are held as integers, with a posting list per word, and no map per node.
- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/codegraph -race` passes.
- [ ] **Step 5: Commit.** `[ADEVT-2079] Answer questions and find names in a code graph`

---

### Task 7: Routes and the outline

**Files:**
- Create: `api/internal/codegraph/routes.go`, `outline.go`
- Test: `api/internal/codegraph/routes_test.go`, `outline_test.go`

**Interfaces:**
- Consumes: `Index` (Task 6).
- Produces:
  ```go
  type Route struct{ Nodes, Links []int } // Links[i] joins Nodes[i] and Nodes[i+1]
  func (x *Index) Routes(from, to []int) []Route // at most three, cheapest first
  type RelationCount struct { Relation string; Links, Guesses int }
  type GroupLink struct{ A, B, Links int } // indexes into Graph.Groups, A < B
  type Outline struct {
      Files, Functions, Definitions int // nodes by kind
      Links, Guesses                int
      Relations                     []RelationCount // most first, then by name
      GroupLinks                    []GroupLink     // every pair, most first, then A, then B
      MostLinked                    []int           // twenty functions and definitions: a file's links mostly say how much it holds
  }
  func (x *Index) Outline() Outline // worked out once
  func (x *Index) GroupLinks(group int) []GroupLink // the group's own, strongest first
  ```

One search runs from all of `from` to all of `to`, over states of a node and the direction of the last step, so that a change of direction can cost 1; the first step costs no change, and the last node adds no cost for its links. A later route avoids every middle node of the earlier ones, and the direct link once a route was only that. Nodes in both lists are taken out of `to`. Ties go to the lower ID. The cheapest route having more than eight steps ends the search.

- [ ] **Step 1: Write the failing tests**, on the sample.
  - `TestRoutes_Sample`, `OrderHandler` to `OrderRepository`: (1) `OrderHandler -references> OrderService -references> OrderStore ~implemented_by> OrderRepository`; (2) by `NewOrderHandler()`, `main()`, `NewOrderRepository()`; (3) by `OrderHandler.ServeHTTP()`, `OrderService.Place()`, `OrderStore.LoadOrder()`, `Order`.
  - `OrderService` to `Sender`: the direct link, then by `NewOrderService()`, then by `OrderService.Place()` and `Sender.Send()`. `OrdersPage()` to `daily_report()`: none. A node to itself: none.
  - `TestRoutes_EightSteps`: along a chain, eight steps are found and nine are not.
  - `TestOutline_Sample`: the counts of Task 4; `Relations` starts `contains` 23, `references` 14, `calls` 11 (4 guesses), `method` 11; 11 pairs of groups, the strongest `OrderService` and `OrderService.Place()` with 4; `MostLinked` starts `OrderService`, `Order` (Go), `OrderService.Place()`, `OrderStore`, `OrderRepository`, and holds no file.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/codegraph -run 'Routes|Outline'`.
- [ ] **Step 3: Implement** the search above in `routes.go` and the counts in `outline.go`.
- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/codegraph -race -cover` passes, at 80% or more.
- [ ] **Step 5: Commit.** `[ADEVT-2079] Find routes through a code graph, and outline it`

---

### Task 8: Run the extractor, and build a graph from a mirror

**Files:**
- Create: `api/internal/codegraph/graphbuild/build.go`, `run_unix.go` (`//go:build unix`), `run_other.go` (`//go:build !unix`, where `Build` answers `ErrExtractorMissing`), `api/internal/codegraph/CLAUDE.md`, `docs/claude/upgrading-graphify.md`, `scripts/ask-code-graphs.sh`
- Modify: `docs/claude/INDEX.md`, `CLAUDE.md` (its table of package files)
- Test: `api/internal/codegraph/graphbuild/build_test.go`, `run_unix_test.go`, `questions_test.go`, `testdata/questions.json`

**Interfaces:**
- Consumes: `(*gitmirror.Reader).Export` and `ErrExportTooLarge` (Task 2); `codegraph.FromGraphify`, `IsCode`, `IsProject`, `IgnoreFile`, `IgnoreText`, `ErrExtractorVersion` (Tasks 3 to 5).
- Produces:
  ```go
  package graphbuild

  type Exporter interface { // *gitmirror.Reader
      Export(ctx context.Context, repoID uuid.UUID, commit string, dst *os.Root, opts gitmirror.ExportOptions) (gitmirror.Exported, error)
  }
  type Options struct {
      Bin     string // the program: a name on PATH, or its path inside Root; "" is graphify
      Root    string // the extractor's own root directory; "" runs it in the worker's file system
      TempDir string // where work goes without a Root; "" is the system's
  }
  type Result struct {
      Graph *codegraph.Graph
      Files int // code files the rule keeps, those over 1 MB included
  }
  var (
      ErrExtractorMissing = errors.New("graphify is not installed")
      ErrExtractorBlocked = errors.New("graphify may not be started in its own root directory")
      ErrExtract          = errors.New("graphify failed")
  )
  func New(mirror Exporter, opts Options) *Builder
  func (b *Builder) Build(ctx context.Context, repoID uuid.UUID, commit string) (*Result, error) // ctx carries the time limit
  func (b *Builder) Sweep(olderThan time.Duration) error // removes what a crash left behind
  ```

`Build` works in a new directory `weaver-code-graph-<random>` (0755), in `<Root>/work` or, without a root, in `TempDir`. It holds `repo` for the code, and `home` and `out`, which with a root belong to 65534. Limits: 1 MB is `1 << 20` bytes, and 200 MB `200 << 20`. When no code file was exported, it returns an empty graph without starting graphify, which exits 1 on such a directory. The extractor starts like this with a root; without one, `Path` is looked up on the worker's `PATH`, which it also gets as its own, the three paths are absolute, and `Chroot` and `Credential` are not set:

```go
cmd := exec.CommandContext(ctx, bin, "extract", "/work/"+name+"/repo", "--code-only", "--out", "/work/"+name+"/out", "--max-workers", "2")
cmd.Dir = "/work/" + name
cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/work/" + name + "/home", "LANG=C.UTF-8"}
cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: root, Setpgid: true, Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) } // the whole group
cmd.WaitDelay = 3 * time.Second
// Right after Start: write "1000" to /proc/<pid>/oom_score_adj; an error is ignored.
```

The extractor may have written anything to `out`, so `graphify-out/graph.json` is opened through an `os.Root` on `out`, with `O_NONBLOCK`, and must be a regular file of at most 256 MB. What `Build` returns:

| What happened | The error |
|---|---|
| the program, its loader or the root directory is not there (`ENOENT`), or the start answers `EACCES` | `ErrExtractorMissing` |
| with a root, `EPERM` or `EACCES` from preparing the directories (another user gets the second), or `EPERM` from the start | `ErrExtractorBlocked` |
| the context ended | wraps `ctx.Err()` |
| any other failure to start, any exit but 0; output that is missing, odd or too big | `ErrExtract`, with the last 4 KB the extractor printed |
| `Export` or `FromGraphify` failed | theirs, wrapped |

- [ ] **Step 1: Write the failing tests.** The mirror is a fake `Exporter` that writes a map of files; the extractor is a `#!/bin/sh` script the test writes (`$2` is the code, `$5` the output directory). A helper fails any test that leaves something in the work directory.
  - `TestBuild_Sample`: a script that copies `../testdata/sample.graph.json` gives Task 4's 43 nodes, Task 5's 11 groups and `Files` 9.
  - `TestBuild_NoCode`: a repository of `README.md` and `go.mod` gives a graph with no nodes and `Files` 0, and the script never ran.
  - `TestBuild_SkippedFiles`: one more code file of 1 MB and a byte gives `Files` 10 and `Graph.FilesRead()` 9.
  - `TestBuild_OddFileNames`: a node of `web/src/pages/price list #1 (é).ts` keeps that path and gets its comment.
  - `TestBuild_Failures`, a table: exit 3; exit 3 after 50 MB of output (the error's text stays under 5 KB); version `0.9.139` (`codegraph.ErrExtractorVersion`); no output; `graph.json` a symbolic link to a file outside, a named pipe, a directory (`ErrExtract`, within a second); no such program (`ErrExtractorMissing`); an export over its limits (`gitmirror.ErrExportTooLarge`).
  - `TestBuild_StopsEverythingAtTheDeadline`: a script that starts `sleep 300` behind it and waits ends within 5 seconds of a 1-second limit with `context.DeadlineExceeded`, and the `sleep` is gone (model: `serve_unix_test.go` in `gitmirror`).
  - `TestBuild_GivesTheExtractorNoSecret`: with `WEAVER_TEST_SECRET` in the test's environment, the script's `/proc/$$/environ` holds `HOME`, `LANG` and `PATH` and nothing else (skipped without `/proc`).
  - `TestCommand_RunsInItsOwnRoot`: with a root, the command has the path, arguments, directory, three variables, `Chroot`, user and group 65534 and `Setpgid` shown above.
  - `TestBuild_BlockedWithoutRights`: with a root and no root rights, `ErrExtractorBlocked`, whether its `work` can be written or not, and the script never ran (skipped as root).
  - `TestSweep`: an old work directory goes, a new one and another name stay.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/codegraph/graphbuild` does not compile.
- [ ] **Step 3: Implement**, and run `cd api && go test ./internal/codegraph/... -race`: it passes.
- [ ] **Step 4: Ask the real questions.**
  - `testdata/questions.json` holds the commits weaver `34fe02eb75ff139b9ca3eba271eeb4286e569ee7`, loom `09fc027415a7473310b3ae4504a07effb54525c6` and warper `384fdfb3fb860982e6a417ea4d76805c6acb0f06`; the spec's fifteen questions; and the 52 of Appendix B. Each has a list of wanted names (`PushService.Notify()`) and, where the spec gives one, the start of the path. The question about a project's cost wants no name and always counts as missed.
  - `TestQuestions` is skipped without `CODE_GRAPH_MIRRORS`, a directory with `weaver.git`, `loom.git` and `warper.git`. It links them under repository IDs, builds the three graphs with `Options` from `GRAPHIFY_BIN` and `GRAPHIFY_ROOT`, and logs each question's place in `Search(q, 30, true)`. It fails below 9 in the first two or 13 in the first six of the fifteen, and below 19 or 28 of the 52.
  - `scripts/ask-code-graphs.sh <directory>` builds the test without cgo (`go test -c`) and runs it inside the worker's image, with the directory mounted read-only.

  Run it on bare clones of the three repositories. Expected: 9 and 13 of the fifteen, 21 and 31 of the 52, and the spec's node counts (15,363, 12,189 and 1,259). Below the pass mark, stop and report it.
- [ ] **Step 5: Write the rules and the guide.** `docs/claude/upgrading-graphify.md`: bump `pyproject.toml`, the lock and `ExtractorVersion`; record the sample again and read its diff against the corrections table; raise `FormatVersion` when what is kept, or how, changed; build the image and ask the questions again. `api/internal/codegraph/CLAUDE.md`, in the shape the root file asks for:
  - Upgrade graphify only by that guide. Enforced by `TestExtractorVersion_IsTheLockedOne` and `TestSample_WasRecordedByThatVersion`; Convention for the questions.
  - Raise `FormatVersion` with the stored form, or old graphs are read as new ones. Enforced by `TestFormatVersion_RisesWithTheStoredForm`.
  - Start the extractor only through `graphbuild`, with its three variables and in its root when one is set. Enforced by `TestBuild_GivesTheExtractorNoSecret`, `TestCommand_RunsInItsOwnRoot` and `TestBuild_BlockedWithoutRights`.
  - Change what the graph leaves out (`files.go`) together with the sentence that says so, in the tools and on the page. Convention.
  - Tune a weight or a word list only with both sets of questions asked again. Convention.

  `make lint-docs` passes.
- [ ] **Step 6: Commit.** `[ADEVT-2079] Build a repository's code graph from its mirror, with graphify kept apart`

---

### Task 9: Store the graphs, and find the ones that are due

**Files:**
- Create: `api/internal/database/migrations/000132_repository_code_graphs.up.sql` and `.down.sql` (`make migrate-new name=repository_code_graphs`), `api/internal/model/code_graph.go`, `api/internal/repository/code_graph.go`
- Test: `api/internal/repository/code_graph_db_test.go`

**Interfaces:**
- Produces, in `model`:
  ```go
  const ( // why a build failed; the API answers with these
      CodeGraphErrExtractorMissing = "code_graph_extractor_missing"
      CodeGraphErrExtractorBlocked = "code_graph_extractor_blocked"
      CodeGraphErrExtractorVersion = "code_graph_extractor_version"
      CodeGraphErrTimeout          = "code_graph_timeout"
      CodeGraphErrTooLarge         = "code_graph_too_large"
      CodeGraphErrExtractFailed    = "code_graph_extract_failed"
  )
  type CodeGraphClaim struct { RepositoryID uuid.UUID; Commit string; Token uuid.UUID }
  type CodeGraphBuild struct {
      Commit, ExtractorVersion        string
      FormatVersion, Files, FilesRead int
      Data                            []byte // codegraph's stored form
  }
  type CodeGraphStored struct { CodeGraphBuild; BuiltAt time.Time }
  type CodeGraphState struct { // everything but the graph
      HeadCommit             string // the mirror's; "" before the first sync and for an empty repository
      Commit                 string // the graph's; "" without one
      BuiltAt                time.Time
      FormatVersion          int
      Building               bool   // a worker holds the lease
      ErrorKey, ErrorCommit  string // the last build's failure; "" when it succeeded
  }
  ```
- Produces, in `repository`, `NewCodeGraphRepository(db *sql.DB) *CodeGraphRepository` with:
  ```go
  ClaimDue(ctx context.Context, extractor string, format int, lease time.Duration) (*model.CodeGraphClaim, error) // nil, nil when nothing is due
  RecordGraph(ctx context.Context, id, token uuid.UUID, b model.CodeGraphBuild) error                             // model.ErrNotFound once the lease or the row is gone
  RecordFailure(ctx context.Context, id, token uuid.UUID, commit, key string) error                               // the same
  Release(ctx context.Context, id, token uuid.UUID) error
  DeleteUnwanted(ctx context.Context) (int64, error)
  State(ctx context.Context, id uuid.UUID) (*model.CodeGraphState, error)   // an empty state for a repository without a row
  Stored(ctx context.Context, id uuid.UUID) (*model.CodeGraphStored, error) // model.ErrNotFound without a graph
  ```

- [ ] **Step 1: Write the migration.** `repository_code_graphs`: `source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE`; `graph BYTEA`, `commit_sha TEXT`, `built_at TIMESTAMPTZ`, `extractor_version TEXT`, `format_version INTEGER`; `files` and `files_read INTEGER NOT NULL DEFAULT 0`; `error_key TEXT`, `error_commit TEXT`, `attempts INTEGER NOT NULL DEFAULT 0`, `next_attempt_at TIMESTAMPTZ`; `lease_token UUID`, `lease_until TIMESTAMPTZ`; `created_at` and `updated_at TIMESTAMPTZ NOT NULL DEFAULT now()`. Down drops it.
- [ ] **Step 2: Write the failing tests**, with `dbtest.Migrated`, `seedCIWorld` and `newRepo` (`github_ci_sync_db_test.go`).
  - `TestDB_CodeGraph_Due`, a table. Due: no row; a new head commit; another extractor version; another format; a lease that ended; a failure for this commit whose wait is over; a failure for an older commit. Not due: the switch off; the repository in no project; its project deleted; no head commit; a graph of this commit, extractor and format; a live lease; a failure for this commit that still waits.
  - `TestDB_CodeGraph_Order`: a repository without a graph first, then the oldest graph.
  - `TestDB_CodeGraph_TwoWorkersClaimOnce`: eight goroutines and one due repository give one claim.
  - `TestDB_CodeGraph_RecordGraph`: it replaces graph, commit, versions and counts, sets `built_at`, and clears the failure, the attempts and the lease. Another token changes nothing and gives `model.ErrNotFound`.
  - `TestDB_CodeGraph_RecordFailure`: for one commit the waits are 5, 10 and 20 minutes, and never more than 6 hours after twenty failures; a failure for another commit waits 5 minutes again; the graph that was there stays.
  - `TestDB_CodeGraph_Release`: the repository is due again at once.
  - `TestDB_CodeGraph_SwitchedOffDuringABuild`: with a live lease and the switch turned off, `DeleteUnwanted` removes the row; `RecordGraph` with that lease then gives `model.ErrNotFound`, and there is still no row.
  - `TestDB_CodeGraph_State`: no row; building; failed; and a graph behind its head commit.
- [ ] **Step 3: Run them to see them fail.** `make test-db` does not compile.
- [ ] **Step 4: Implement** as `repo_mirror.go` does: one claim statement (candidate, `INSERT … ON CONFLICT DO UPDATE … WHERE` the lease is free, `SELECT`) that uses `mirrorWantedSQL` and joins `repository_mirrors` for `head_sha`; the version comparisons with `IS DISTINCT FROM`. `DeleteUnwanted` ignores the lease on purpose. Check each query with `PREPARE`.
- [ ] **Step 5: Run the tests.** `make test-db`, on its own, passes; so does `cd api && go test ./internal/database/... ./internal/repository/...`.
- [ ] **Step 6: Commit.** `[ADEVT-2079] Store one code graph per repository, under a lease`

---

### Task 10: The worker's task

**Files:**
- Create: `api/internal/workers/code_graph.go`, `api/internal/config/code_graph.go`
- Modify: `api/cmd/worker/main.go`, `.env.template`, `MANUAL_INSTALL.md`
- Test: `api/internal/workers/code_graph_test.go`, `api/internal/config/code_graph_test.go`

**Interfaces:**
- Consumes: Task 8's `Builder`, `Result` and errors; Task 9's repository; `codegraph.ExtractorVersion`, `FormatVersion`, `Encode`, `FilesRead`.
- Produces:
  ```go
  // config
  type CodeGraph struct {
      PollInterval time.Duration // CODE_GRAPH_POLL_INTERVAL, 1m
      Timeout      time.Duration // CODE_GRAPH_TIMEOUT, 5m
      Bin, Root    string        // GRAPHIFY_BIN, "graphify"; GRAPHIFY_ROOT, ""
  }
  func LoadCodeGraph(getenv func(string) string) CodeGraph // an invalid duration keeps its default, as in LoadMirror
  // workers
  type CodeGraphConfig struct{ Timeout time.Duration }
  func NewCodeGraphTask(store codeGraphStore, builder codeGraphBuilder, cfg CodeGraphConfig, logger zerolog.Logger) *CodeGraphTask
  func (t *CodeGraphTask) Run(ctx context.Context) error
  func (t *CodeGraphTask) Shutdown()
  ```

- [ ] **Step 1: Write the failing tests**, with a fake store and a fake builder.
  - `TestLoadCodeGraph_Defaults`, `_Overrides`, `_InvalidKeepsDefaults`.
  - `TestCodeGraphTask_BuildsAndRecords`: the claim asks for `ExtractorVersion`, `FormatVersion` and a lease of the limit plus a minute; the recorded build has the claim's commit, both versions, both file counts, and data that `Decode` reads back as the builder's graph.
  - `TestCodeGraphTask_OneBuildAtATime`: while a build runs, a second `Run` returns at once and claims nothing. `_GoesOnToTheNext`: a finished build claims the next due repository without another `Run`.
  - `TestCodeGraphTask_Failures`, a table from the builder's error to the recorded key: the three of Task 8, `codegraph.ErrExtractorVersion`, `context.DeadlineExceeded` and `gitmirror.ErrExportTooLarge` to their own; anything else, a missing mirror included, to `code_graph_extract_failed`. A panic in the builder is that too, and the task goes on.
  - `TestCodeGraphTask_ShutdownReleases`: `Shutdown` during a build cancels it, waits, releases the lease with a context that still works, and records no failure.
  - `TestCodeGraphTask_SwitchedOffDuringABuild`: `model.ErrNotFound` from `RecordGraph` is logged as a dropped result, and nothing else is written.
  - `TestCodeGraphTask_CleansUpFirst`: each `Run` deletes unwanted rows and sweeps directories older than the lease before it claims; an error of either is returned and does not stop the claim.
- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/workers ./internal/config -run CodeGraph` does not compile.
- [ ] **Step 3: Implement**, with `MirrorTask` as the pattern and one slot. The log gets the repository's ID, the commit, the counts and the seconds a build took, and nothing goes to the Logs page, as with mirror syncs. In `main.go`, inside the block that runs while mirrors are on: a reader over `MIRROR_DIR`, the builder, the task as `repository.code_graph`, and its `Shutdown` beside `MirrorTask`'s.
- [ ] **Step 4: Document the settings.** `.env.template` gets a section after the mirrors' with the four variables, commented out, and one line that the image sets the last two itself. `MANUAL_INSTALL.md` gets a last section, "Code graphs (optional)": how an install without Docker gets graphify (`uv tool install 'graphifyy[sql]==0.9.138'`), that it then runs as the worker's own user, that without it only code graphs fail, where the switch is, and that turning it off and on builds at once after a fix.
- [ ] **Step 5: Run the tests.** `cd api && go test ./internal/workers ./internal/config -race && go vet ./cmd/worker` passes.
- [ ] **Step 6: Commit.** `[ADEVT-2079] Build due code graphs in the worker after each sync`

---

### Task 11: The API

**Files:**
- Create: `api/internal/service/code_graph.go`, `api/internal/handler/code_graph.go`, `test/e2e/tests/projects/code-graph.spec.ts`
- Modify: `api/internal/handler/repo_code.go` (`repoCodeRetryAfter`), `api/cmd/server/router.go`, `api/cmd/server/agent_routes.go`, `api/cmd/server/main.go`, `docs/superpowers/specs/2026-12-22-agent-users-identity-and-walls-design.md` (section 7's table of open routes), the nine locale files, `test/e2e/lib/api.ts`, `test/e2e/fixtures/git/make-fixture.sh`, `test/e2e/stubs/github/server.mjs`, `docker-compose.e2e.yml`
- Test: `api/internal/service/code_graph_test.go`, `api/internal/handler/code_graph_test.go`, `api/cmd/server/agent_routes_test.go`

**Interfaces:**
- Consumes: `RepoCodeService.visibleRepo` and `mirrorReady`; Task 9's `State` and `Stored`; Tasks 6 and 7's `Index`.
- Produces:
  ```go
  // service
  type CodeGraphStore interface { // *repository.CodeGraphRepository
      State(ctx context.Context, id uuid.UUID) (*model.CodeGraphState, error)
      Stored(ctx context.Context, id uuid.UUID) (*model.CodeGraphStored, error)
  }
  type CodeGraphAt struct { // what an answer was read from
      Index              *codegraph.Index
      Commit, HeadCommit string
      BuiltAt            time.Time
      Files, FilesRead   int
      LastError          string // the key of a newer build's failure; "" otherwise
  }
  func (a *CodeGraphAt) Behind() bool
  type CodeGraphPaths struct { From, To []int; Routes []codegraph.Route }
  func NewCodeGraphService(code *RepoCodeService, store CodeGraphStore) *CodeGraphService
  func (s *CodeGraphService) Outline(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*CodeGraphAt, codegraph.Outline, error)
  func (s *CodeGraphService) Group(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name string) (*CodeGraphAt, int, error)
  func (s *CodeGraphService) Search(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, question string, limit int, expand bool) (*CodeGraphAt, codegraph.Answer, error)
  func (s *CodeGraphService) Paths(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, from, to string) (*CodeGraphAt, *CodeGraphPaths, error)
  func (s *CodeGraphService) Node(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, id string) (*CodeGraphAt, int, error)
  func CodeGraphFailureText(key string) string // the English text of a failure key
  // handler: CodeGraphServicer is those five methods
  func NewCodeGraphHandler(svc CodeGraphServicer) *CodeGraphHandler // Outline, Group, Search, Paths, Node
  ```
- Produces, as `data` of each answer (Tasks 12 and 15 copy these):
  ```ts
  interface Meta { commit: string; built_at: string; head_commit: string; behind: boolean; files: number; files_read: number
    last_error: { error_key: string; message: string } | null }
  interface GroupRef { id: string; name: string; place: string }
  interface GraphNode { id: string; name: string; path: string; line: number; kind: 'file' | 'function' | 'definition'
    links: number; comment?: string; group?: GroupRef }
  interface GraphLink { from: number; to: number; relation: string; guess: boolean } // places in the answer's nodes
  // GET /graph
  Meta & { counts: { files: number; functions: number; definitions: number; links: number; guesses: number
             relations: { relation: string; links: number; guesses: number }[] }
           groups: (GroupRef & { size: number; top: string[] })[] // largest first; the names of the three most linked members
           group_links: [number, number, number][]                // two places in groups and their number of links, most first
           most_linked: GraphNode[] }                             // twenty, with their group
  // GET /graph/group?name=          members most linked first, without comment or group
  Meta & { group: GroupRef & { size: number }; nodes: GraphNode[]; links: GraphLink[]; linked_groups: (GroupRef & { links: number })[] }
  // GET /graph/search?q=&limit=&expand=          nodes best first, with comment and group
  Meta & { nodes: GraphNode[]; links: GraphLink[]; matched: number; unknown: string[] }
  // GET /graph/paths?from=&to=          nodes with their group; from and to say which nodes the names fit
  Meta & { nodes: GraphNode[]; from: number[]; to: number[]; routes: { nodes: number[]; links: GraphLink[] }[] }
  // GET /graph/node?id=          every node with its group, the first with its comment; at most 200 links of total; out: the link leaves the node
  Meta & { node: GraphNode; links: { node: GraphNode; relation: string; guess: boolean; out: boolean }[]; total: number }
  ```

The checks run in this order, and each stops the request:

1. `visibleRepo`: a bare 404 for someone who can't read the repository.
2. `mirrorReady`, with its own keys; then a mirror with no head commit (an empty repository) is 404 `ref_not_found`, as on the Code tab.
3. The switch off: 409 `code_graph_off`.
4. No graph in the current `FormatVersion`: 409. The key is `code_graph_not_ready` with `state` `building` while a lease runs; the failure's own key when the last build failed for the head commit; else `code_graph_not_ready` with `state` `waiting`. `code_graph_not_ready` carries `Retry-After: 30`.
5. An empty name or question, or one over 500 characters: 400 `code_graph_query_invalid`. A bad `limit` is not refused: below 1 or not a number is 30, above 100 is 100.
6. A name that fits nothing, or too much: `NotFoundError` is 404 `code_graph_name_not_found` with `name`; `AmbiguousError` is 409 `code_graph_name_ambiguous` with `name` and `candidates`, one string joined with `, `.

`LastError` is set only when a graph is served, it is behind, and the last build failed for the head commit. The service keeps four decoded graphs, keyed by repository and `built_at`, loads one at a time, and answers from what `Stored` returned, never from a `State` read before it. A row that went between the two reads is `code_graph_not_ready`, not the bare 404 its `model.ErrNotFound` would become. The English texts, equal to `errors.<key>` in `en.json`:

| Key | Text |
|---|---|
| `code_graph_off` | The code graph is off for this repository. A system administrator can turn it on. |
| `code_graph_not_ready` | The code graph is being built. Try again in a minute. |
| `code_graph_extractor_missing` | graphify, which builds code graphs, is not installed where Weaver's worker runs. |
| `code_graph_extractor_blocked` | Weaver's worker may not start graphify in a directory of its own. Its container must run as root with Docker's default capabilities. |
| `code_graph_extractor_version` | The graphify installed where Weaver's worker runs is not the version this Weaver needs. |
| `code_graph_timeout` | Building the code graph took too long. |
| `code_graph_too_large` | This repository has too much code to map: more than 20,000 files or 200 MB. |
| `code_graph_extract_failed` | Weaver could not build the code graph. The worker's log has the reason. |
| `code_graph_name_not_found` | Nothing in the code graph is called {{name}}. |
| `code_graph_name_ambiguous` | {{name}} fits too many things in the code graph. Some of them: {{candidates}} |
| `code_graph_query_invalid` | Give a question or a name of at most 500 characters. |

- [ ] **Step 1: Write the failing service tests**, over the sample's graph.
  - `TestCodeGraphService_Order`: one subtest per step of the list above, each with every later one failing too. The first: someone who can't read the repository gets `model.ErrNotFound` without a key, whether the switch is off, a graph is there or a build failed.
  - `TestCodeGraphService_OldFormat`: a row of `FormatVersion` 0, whose data is not even gzip, is `code_graph_not_ready`, never another error.
  - `TestCodeGraphService_LastError`: set for a failure at the head commit while the graph is behind; not set for a failure at an older commit, nor when the graph is current.
  - `TestCodeGraphService_Cache`: a second request reads no `Stored`; a new `built_at` does; a fifth repository drops the one used longest ago; eight requests at once load one graph once; `Stored` answering `model.ErrNotFound` is `code_graph_not_ready`.
- [ ] **Step 2: Write the failing handler tests**: `TestCodeGraphHandler_<Route>` checks each JSON shape above on the sample, with the counts and orders of Tasks 4 to 7. `TestCodeGraphHandler_Errors` has one row per key and status, with `Retry-After`, and one for `model.ErrNotFound`, which is the bare 404 without a key. `_Limit`: `limit=0`, `limit=x` and `limit=1000`. `_Expand`: only `expand=false` or `0` turns it off. `_NodeLinks`: a node of 250 links gives 200 and `total` 250. `_NoCode`: an empty graph answers `GET /graph` with 200, zero counts and empty lists, never `null`.
- [ ] **Step 3: Run them to see them fail.** `cd api && go test ./internal/service ./internal/handler -run CodeGraph` does not compile.
- [ ] **Step 4: Implement**, with `beginRepoRequest`, `handleRepoCodeError` and `writeData`.
- [ ] **Step 5: Classify the routes.** `/graph`, `/graph/group`, `/graph/search` and `/graph/paths` are open to agent keys, `/graph/node` is closed. `TestAgentRoutes_OpenListIsTheDesigns` goes from 84 to 88 and `TestRouter_BuildsAndWalks` from 426 to 431, and the design's row "Search and code" gains "code graph".
- [ ] **Step 6: Add the fixture.** `docker-compose.e2e.yml` mounts `./api/internal/codegraph/testdata/sample` into `git-fixture` as `/sample:ro` and gives the worker `CODE_GRAPH_POLL_INTERVAL: "2s"`. `make-fixture.sh` builds `graph.git` from it, with four files more: `internal/service/orders_test.go`, `vendor/example.test/x/x.go`, `config.yaml`, and `web/src/pages/price list #1 (é).ts`:
  ```ts
  import { fetchOrders } from '@/api/orders'

  /** Adds up what the shown orders cost. */
  export async function priceList(): Promise<number> {
    const orders = await fetchOrders()
    return orders.reduce((sum, o) => sum + o.cents, 0)
  }
  ```
  The GitHub stub serves it for every name that starts with `graph-`.
- [ ] **Step 7: Write the E2E spec**, with a helper `withCodeGraph` modelled on `withSymbolRepo` in `code-intelligence.spec.ts`.
  - `the graph is off until an administrator turns it on`: 409 `code_graph_off`, then, once on, 200 within 60 seconds (`expect.poll`): 10 `files`, 10 `files_read`, the branch's commit, not behind, 45 nodes, 70 links, 7 groups, the largest `OrderService` with 13 members.
  - `a question, a route and a group are answered`: `where is a discount applied?` starts with `OrderService.Place()` and `discount()`; `priceList` to `fetchOrders` is one step; the node `priceList()` has the path `web/src/pages/price list #1 (é).ts`; nothing in any answer has a path under `vendor`, `orders_test.go` or `config.yaml`.
  - `someone outside the project learns nothing`: the same 404 body before and after the graph is there.
  - `turning it off deletes the graph`: 409 `code_graph_off`; turned on again, a graph with a later `built_at`.
- [ ] **Step 8: Run the tests.** `cd api && go test ./internal/service ./internal/handler ./cmd/server -race`, `cd web && npx vitest run src/i18n`, and the one spec. All pass. This is the first run of the real extractor in the worker's image: if a build fails, `docker compose logs worker` has the reason.
- [ ] **Step 9: Commit.** `[ADEVT-2079] Serve code graphs: outline, group, question, routes and node`

---

### Task 12: Three MCP tools

**Files:**
- Create: `mcp/code_graph.go` (what the three share), `mcp/tool_search_graph.go`, `mcp/tool_find_graph_paths.go`, `mcp/tool_get_graph.go`
- Modify: `mcp/toolset.json`, `mcp/main.go`, `mcp/client.go`, `mcp/server_test.go`, `api/internal/assistant/toolsets.go`, `api/internal/assistant/runner/summary.go`, and the lists in `api/internal/assistant/toolsets_test.go`, `api/internal/assistant/runner/args_test.go`, `api/internal/assistant/runner/summary_test.go` and `web/src/utils/assistantRefresh.test.ts`
- Test: `mcp/tool_graph_test.go`

**Interfaces:**
- Consumes: the four open routes of Task 11 and their shapes; `resolveRepository`, `checkSymbolTargets`, `apiErrorKey`, `restCallLines`, `capList`, `oneLine`, `output`.
- Produces: `search_graph`, `find_graph_paths` and `get_graph`, kind `read`, in all five sets, listed after `find_references`; on `Client`:
  ```go
  func (c *Client) CodeGraph(repoID string) (*CodeGraphOutline, error)
  func (c *Client) CodeGraphGroup(repoID, name string) (*CodeGraphGroup, error)
  func (c *Client) SearchCodeGraph(repoID, question string, limit int) (*CodeGraphAnswer, error)
  func (c *Client) CodeGraphPaths(repoID, from, to string) (*CodeGraphRoutes, error)
  ```

The definitions. All three together with the rest measure 31,371 bytes, so `maxDefinitionBytes` becomes 31,400, with the reason in its comment:

```go
"search_graph", "Ask in plain English how a repository's code fits together: the functions, types and files that match, and what they call and use, from the code graph of the default branch (no tests). For an exact definition use find_symbols, for every caller find_references."
// required: questions, repository
"questions":  strings  "Such as: how is a mirror synced"
"repository": string   "Repository name, full name (owner/name) or UUID"
"max_nodes":  integer  "Per question: default 30, at most 100"

"find_graph_paths", "Show how two functions, types or files connect in a repository's code graph: up to three short routes, whichever way the links point. It has no links across HTTP or between languages, so finding none proves nothing."
// required: paths, repository
"paths":      {from, to} objects, both required  "Names as printed (MirrorTask.Run), file paths, or path:name"
"repository": string   "Repository name, full name (owner/name) or UUID"

"get_graph", "Outline repositories' code graphs: counts, groups of closely linked code, the most linked functions and types. Name groups to list their members."
// required: repositories
"repositories": strings  "Names, full names (owner/name) or UUIDs"
"groups":       strings  "Groups to list in full, by name. Needs one repository"
"offset":       integer  "Skip this many of a cut list"
```

What they print. A result opens with the lines of spec 7; in `get_graph` each repository is a block of its own that opens with them, the first as its heading. The count of missing files joins the third (`2 of 1,496 files are missing: over 1 MB, or nothing graphify reads.`). Relations are printed with spaces for underscores, sure links as `A -calls-> B`, guesses as `A ~dispatches to~> B`; a route's step against the link's direction is `<-calls- B`, or `<~calls~ B` for a guess. On the sample (Tasks 5 to 7), with the remarks in brackets at the right left out:

```
## how is an order's price worked out?                      [search_graph, max_nodes 8]
OrderService.Place()  internal/service/orders.go:30  (group OrderService.Place())
  Place prices an order, saves it and tells the customer. A discount applies from the hundredth order on.
OrderRow()  web/src/pages/OrdersPage.tsx:4  (group fetchOrders())
  One line per order, with its price.
…
Links
OrderService -method-> OrderService.Place()
OrderService.Place() -calls-> discount()
OrdersPage() -calls-> OrderRow()
Not in this graph: worked. Try other words.                 [only with unknown words]

## OrderHandler to OrderRepository                          [find_graph_paths]
Route 1
OrderHandler  internal/api/orders.go:10
  -references-> OrderService  internal/service/orders.go:18
  -references-> OrderStore  internal/service/orders.go:12
  ~implemented by~> OrderRepository  internal/store/orders.go:10
Route 2
OrderHandler  internal/api/orders.go:10
  <-references- NewOrderHandler()  internal/api/orders.go:15
  <-calls- main()  cmd/shop/main.go:12
…
## OrderHandler to Order
Order fits 2: Order  internal/service/orders.go:6, Order  web/src/api/orders.ts:1     [only when a name fits several]
…

# acme/shop, code graph at 34fe02e, built 2026-12-30 10:12 UTC.     [get_graph, once per repository]
Tests, vendored code, build output and configuration files are left out. "~" marks a guess.
43 nodes: 9 files, 21 functions, 13 other definitions. 66 links, 7 of them guesses. 11 groups.
Largest groups
PaperSender · internal/service  8: senders.go, PaperSender, PhoneSender
OrderService · internal/service  7: OrderService, service/orders.go, NewOrderService()
…
Most linked
OrderService  internal/service/orders.go:18  7 links
…
## OrderService · internal/service (7)                      [with groups, instead of the counts and lists]
OrderService  internal/service/orders.go:18
service/orders.go  internal/service/orders.go
NewOrderService()  internal/service/orders.go:24
…
```

`get_graph` prints the forty largest groups of a repository, and its trailer has the call for the rest (`get_graph {"repositories":["weaver"],"offset":40}`). `offset` with several repositories, or with several groups, is refused before any request; so are `groups` with several repositories. Each question, pair, group and repository is one request, at most twenty in a call.

- [ ] **Step 1: List the tools** in `mcp/toolset.json` and follow the failing lists (`docs/claude/adding-an-mcp-tool.md`). `toolTargets` in `summary.go` counts `questions`, `paths` and `repositories`.
- [ ] **Step 2: Write the failing tests** with `newFakeAPI` and `runTool`, each fake reply copied from Task 11's response structs. For every tool:
  - `Test<Tool>_Prints`: one request per target, and the text above for the sample's answers.
  - `Test<Tool>_RefusesBadBatchesBeforeAnyRequest`: none, more than twenty, a blank one; for `get_graph` also the refused uses of `groups` and `offset`.
  - `Test<Tool>_OneFailureDoesNotStopTheRest`: `code_graph_name_not_found`, `code_graph_name_ambiguous` and `code_graph_query_invalid` are printed at their target, and the next one is asked; any other error stops that repository, is printed once, and names what was not asked.
  - `Test<Tool>_StaysUnderTheLimit`: answers of 100 nodes with 400-character comments, or a group of 485 members, stay under `maxResultChars` and end with the call for the rest; comments are dropped before any node is.

  And once each: `TestGraphTools_SayWhereItComesFrom` (current; behind; behind with a failure, whose text replaces "a new graph is on its way"; missing files), `TestGraphTools_NoCode` ("There is no code to map in this repository."), `TestSearchGraph_OnlyCommonWords` (nothing found and nothing unknown: "Nothing matched. Ask with the words the code would use."), `TestGraphTools_OldServer` (a 404 that is not JSON: "This Weaver server has no code graphs."), `TestGraphTools_PrintOneLinePerName` (a name, path and comment with line breaks and Markdown stay on their line).
- [ ] **Step 3: Run them to see them fail.** `cd mcp && CGO_ENABLED=0 go test ./...`.
- [ ] **Step 4: Implement** as `tool_find_references.go` does. Only `code_graph_not_ready` advises to try again in a minute.
- [ ] **Step 5: Run the gates.** `make test-mcp`, `cd api && go test ./internal/assistant/... ./internal/service -run 'Tool|Prompt|Summary|Args'` and `cd web && npx vitest run src/utils/assistant` pass; `TestToolDefinitions_FitTheSizeTarget` logs 31,371 bytes for the full set.
- [ ] **Step 6: Drive the built server** over stdio against the E2E stack of Task 11, as the guide's last section describes: one call of each tool on a `graph-` repository. No field comes back blank.
- [ ] **Step 7: Commit.** `[ADEVT-2079] Three MCP tools for code graphs: search_graph, find_graph_paths, get_graph`

---

### Task 13: The agent prompt

**Files:**
- Modify: `api/internal/service/agent_prompt.tmpl`, `api/internal/service/agent_prompt.go`, `api/internal/service/agent_session.go`
- Test: `api/internal/service/agent_prompt_test.go`, `api/internal/service/agent_session_test.go`

**Interfaces:**
- Consumes: `model.SourceRepo.CodeGraph` (Task 1), the tools' names (Task 12).
- Produces: `agentPromptData.GraphRepos []string`, `GraphWorktree bool`. `agentSymbolRepos` becomes `agentReposWith(repo *model.SourceRepo, linked []model.SourceRepo, on func(*model.SourceRepo) bool) (names []string, worktree bool)`, called once per switch.

"Finding code" shows when either list has a repository. The graph's paragraph comes first, and the symbol tools' stays as it is:

```
Weaver's code graph tools answer for {{join .GraphRepos ", "}}; pass a name as repository, or in repositories for get_graph. Use them to find your way around: search_graph takes questions in plain English and gives the functions, types and files that match, with what they call and use; find_graph_paths shows how two of them connect; get_graph outlines a repository's groups of closely linked code. For exact definitions and callers use {{if .SymbolRepos}}the symbol tools{{else if .GraphWorktree}}grep{{else}}search_code{{end}}. The graph leaves out tests and configuration files, and each answer names its commit.{{if .GraphWorktree}} For {{.RepoName}} that is the default branch, not your worktree: grep for anything your branch changed.{{end}}
```

- [ ] **Step 1: Write the failing tests.** `TestRenderAgentPrompt_FindingCode` gains: no repository in either list gives no section; the graph alone, for the session's repository and for linked ones only (no "your worktree", `search_code`); both lists, graph first, then "the symbol tools"; one blank line on each side in every case. `TestAgentStart_PromptNamesGraphRepos`, beside `TestAgentStart_PromptNamesSymbolRepos` in `agent_session_test.go`: a session whose repository has the graph on and a linked one with only code intelligence names each in its own paragraph.
- [ ] **Step 2: Run them to see them fail**, then implement.
- [ ] **Step 3: Run the tests.** `cd api && go test ./internal/service -run 'Prompt|AgentSession' -race` passes, the golden files of prompts without a graph unchanged.
- [ ] **Step 4: Commit.** `[ADEVT-2079] Tell agent sessions about the code graph tools`

---

### Task 14: Widen the canvas, and share the search box

**Files:**
- Create: `web/src/components/repositories/GraphSearchBox.tsx`
- Modify: `web/src/utils/memoryGraphModel.ts`, `web/src/utils/memoryGraph.ts`, and in `web/src/components/repositories/memories/`: `MemoryGraphCanvas.tsx`, `MemoryGraphView.tsx`, `MemoryGraphSearch.tsx`
- Test: `web/src/utils/memoryGraphModel.test.ts`

**Interfaces:**
- Produces:
  ```ts
  // memoryGraphModel.ts: all the canvas reads of a graph
  export interface CanvasEntity { id: string; name: string; weight?: number } // weight sizes the dot and its name, instead of the number of links
  export interface CanvasFact { id: string; source_entity_id: string; target_entity_id: string; relation: string; status: FactStatus }
  export interface CanvasGraph { entities: CanvasEntity[]; facts: CanvasFact[] }
  export interface CanvasView { // what is in view; a VisibleGraph is one as it stands
    entities: Pick<CanvasEntity, 'id'>[]
    facts: Pick<CanvasFact, 'id' | 'source_entity_id' | 'target_entity_id'>[]
  }
  export function canvasGraph(g: MemoryGraph): CanvasGraph // each status from factStatus
  export function graphModel(g: CanvasGraph): GraphModel   // visibleIds, focusSet and focusAnchors take a CanvasView
  // MemoryGraphCanvas: graph: CanvasGraph, visible: CanvasView, and arrowheads?: boolean (default true, read once at mount)
  // GraphSearchBox.tsx: MemoryGraphSearch's input, list and keys, with its texts and results given
  export interface GraphSearchResult { id: string; name: string; detail?: string } // detail: a second, quieter line
  export function GraphSearchBox(props: {
    label: string; placeholder: string; emptyText: string; disabled?: boolean
    query: string; onQueryChange: (query: string) => void
    results: GraphSearchResult[]
    pending?: boolean // the answer for query is on its way: the last results stay, and emptyText waits
    onSelect: (result: GraphSearchResult) => void
  }): JSX.Element
  ```

- [ ] **Step 1: Write the failing tests.** The suite's `graphModel` cases go through `canvasGraph` with their expectations unchanged. New: an entity with `weight: 100` and two links has `size` 12, `labelSize` 15 and `facts` 2; `visibleIds` and `focusSet` take a view that holds nothing but IDs and ends.
- [ ] **Step 2: Run them to see them fail.** `cd web && npx vitest run src/utils/memoryGraphModel.test.ts`.
- [ ] **Step 3: Implement.** `MemoryGraphView` memoizes `canvasGraph(graph)`, because the canvas merges data whenever the graph's identity changes. Without `arrowheads` the edge styles have no `head`; no style becomes a function. `MemoryGraphSearch` keeps its props and becomes a `GraphSearchBox` over `searchEntities`.
- [ ] **Step 4: Run the tests.** `cd web && npm run lint && npm run typecheck && npx vitest run`, and `test/e2e/tests/projects/memory-graph.spec.ts` with no line of it changed. All pass.
- [ ] **Step 5: Commit.** `[ADEVT-2079] Let the memory graph's canvas and search box draw other graphs`

---

### Task 15: The Code graph page

**Files:**
- Create: `web/src/api/codeGraph.ts`, `web/src/utils/codeGraph.ts`, `web/src/hooks/useCodeGraph.ts`, `web/src/pages/RepositoryCodeGraphPage.tsx`, and in `web/src/components/repositories/graph/`: `CodeGraphView.tsx`, `CodeGraphSummary.tsx`, `CodeGraphState.tsx`, `CodeGraphFind.tsx`, `CodeGroupPanel.tsx`, `CodeNodePanel.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx`, `web/src/pages/ProjectRepositoriesPage.tsx`, `web/src/components/repositories/code/RepoHeader.tsx`, `web/src/hooks/useRepoCode.ts` (export `retryUnlessClientError`), the nine locale files, `docs/claude/adding-a-page.md` (the header's tabs)
- Test: `web/src/utils/codeGraph.test.ts`, `test/e2e/tests/projects/code-graph.spec.ts`, `test/e2e/tests/projects/repository-pages-phone.spec.ts`

**Interfaces:**
- Consumes: Task 11's JSON, typed in `web/src/api/codeGraph.ts` as `CodeGraphOutline` (its `groups` are `OutlineGroup[]`), `CodeGraphGroup`, `CodeGraphSearch` and `CodeGraphNode`; Task 14's `CanvasGraph`, `arrowheads` and `GraphSearchBox`.
- Produces, in `web/src/utils/codeGraph.ts` (it imports only types from the API module, so Vitest can load it):
  ```ts
  type Pair = [number, number, number] // group_links: two places in groups, and the number of links
  export function drawnGroups(groups: OutlineGroup[]): Set<number>            // all, or those of ten and more when there are over 150
  export function drawnLinks(links: Pair[], drawn: Set<number>): Pair[]       // between drawn groups, among the first three of either
  export function linkedGroups(links: Pair[], group: number): { group: number; links: number }[]
  export function groupsCanvas(o: CodeGraphOutline): CanvasGraph              // weight: the size; relation: the number of links
  export function groupCanvas(g: CodeGraphGroup): CanvasGraph                 // a guess: "~" before its relation, status "older"
  export interface GraphAddress { group: string; node: string; draw: boolean }
  export function readGraphAddress(params: URLSearchParams): GraphAddress
  export function codeGraphPath(base: string, a?: Partial<GraphAddress>): string // <base>/graph?group=…&node=…&draw=1
  export function codeGraphRefetchInterval(data: { behind: boolean } | undefined, errorKey: string | undefined): number | false
  ```
  IDs on the canvas are the groups' and nodes' own, and `<from>|<to>` for a line, so a refetch keeps every dot in place.

What each click does. Every one is a new history entry, so Back works:

| On | The address becomes |
|---|---|
| a group's dot, or a linked group in the panel | `?group=` that group |
| **Show as graph** | the same with `&draw=1` |
| **All groups** | the same without `draw` and `node` |
| a function or type, in a list or the drawing | its group and `&node=`, `draw` as it was |
| a **Find** result | its group, the node and `&draw=1`; the camera moves to it |
| the empty part of the drawing | without the node in a drawn group, else no parameters |
| a line | nothing |

A node's own group is the one shown, when the address names another or none. A group or node the graph doesn't have (404 `code_graph_name_not_found`) shows all groups and `codeGraph.gone`. The view stays mounted while its query is in error, and only what it draws changes (`docs/claude/query-error-remount-loop.md`). It asks again every 15 seconds while the key is `code_graph_not_ready`, every 60 while the first build failed or the graph is behind, and otherwise not. The canvas has the React key `groups` or `group:<id>`, and no arrowheads for groups. Find waits 250 ms (`useDebounce`), asks with `expand=false&limit=10`, and shows each result's `path:line`.

Texts (`_one` and `_other` where there is a count; `{{commit}}` and `{{head}}` have seven characters). Failures use Task 11's, and `behindFailed` is followed by the failure's own text:

| Key | English |
|---|---|
| `codeGraph.title` | Code graph |
| `codeGraph.find`, `.findPlaceholder`, `.noMatch` | Find / Find a function, type or file… / Nothing matches. |
| `codeGraph.summary` | {{nodes}} in {{groups}}, from {{files}}, at {{commit}} ({{time}}). |
| `codeGraph.nodeCount` (in the summary and a group's panel), `.groupCount`, `.fileCount` | {{count}} functions, types and files / {{count}} groups / {{count}} files |
| `codeGraph.smallGroups` | {{count}} groups of fewer than ten are not drawn. |
| `codeGraph.strongest` | Each group shows its three strongest links. |
| `codeGraph.leftOut` | Tests, vendored code, build output and configuration files are left out. |
| `codeGraph.missingFiles` | {{count}} files are missing: over 1 MB, or nothing graphify reads. |
| `codeGraph.behind` | The default branch is at {{head}}. A new graph is on its way. |
| `codeGraph.behindFailed` | The default branch is at {{head}}, and building a new graph failed. |
| `codeGraph.building`, `.retries` | The code graph is being built. / Weaver tries again by itself. |
| `codeGraph.empty` | There is no code to map in this repository. |
| `codeGraph.gone` | The newest graph no longer has what this link points at, so here are all its groups. |
| `codeGraph.loadFailed`, `.retry` | Couldn't load the code graph / Retry |
| `codeGraph.canvasGroups`, `.canvasGroup` | Graph of all groups / Graph of {{name}} |
| `codeGraph.details`, `.hintGroups`, `.hintGroup` | Details / Click a group to see what is in it. / Click a function or type to see its links. |
| `codeGraph.showAsGraph`, `.allGroups`, `.linkedGroups` | Show as graph / All groups / Linked groups |
| `codeGraph.linksTo`, `.linkedFrom`, `.moreLinks` | Links to / Linked from / {{count}} more links are not listed. |
| `codeGraph.guess`, `.guessHint` | guess / graphify matched the names here, not a resolved reference. |

- [ ] **Step 1: Write the failing unit tests** in `codeGraph.test.ts`.
  - `drawnGroups`: 150 groups are all drawn; of 151, those with nine members are not.
  - `drawnLinks`: a group's fourth line is dropped, unless it is among the other end's first three; a line to a group that is not drawn counts for nobody; equal lines keep the API's order.
  - `linkedGroups`: strongest first, from either end of a pair.
  - `groupsCanvas` and `groupCanvas`: IDs, weight, `9` as a relation, `~dispatches_to` and `older` for a guess.
  - `readGraphAddress(codeGraphPath(…))` gives back an ID with `é` and an empty address; `draw` without a group is dropped.
  - `codeGraphRefetchInterval`: 15,000 for `code_graph_not_ready`, 60,000 for each failure key and for `behind`, `false` for a current graph, `code_graph_off` and any other error.
- [ ] **Step 2: Run them to see them fail**, then write the module.
- [ ] **Step 3: Build the page**, with `RepositoryPullRequestsPage` and `MemoryGraphView` as its models. The route `repositories/:repoId/graph` stands before `repositories/:repoId/*`. The tab (after Pull requests) and the link (after Memories) show only when `repo.code_graph` is on. `CodeGraphState` shows the key's text, `codeGraph.retries` under a failure and a spinner while building, and hands every other error to `RepoCodeState`. The panel's code links are `repoViewerPath(base, 'blob', path, null, line)`; its lists scroll with `overscroll-contain`; a guess's hint is a styled tooltip, never `title`. The canvas is lazy, in `Suspense` inside `ChunkErrorBoundary`.
- [ ] **Step 4: Add the texts** to `en.json` and the eight other locale files, with every plural form the locale test asks for.
- [ ] **Step 5: Extend the E2E spec** with the page, on the fixture's graph. The canvas's test handle is `memoryGraph` on the element named "Graph of all groups".
  - `the tab and the link show only when the switch is on`.
  - `from the groups to the code`: the summary says 45 functions, types and files in 7 groups from 10 files; a click on `OrderService`'s dot lists 13 members and the linked group `Order`; **Show as graph** draws them; a click on `discount()` shows its comment "discount takes a tenth off a price in cents." and that `OrderService.Place()` calls it; its link opens `internal/service/orders.go` at line 43; Back returns to the drawing.
  - `Find opens a function in its group`: `price` offers `priceList()` with its path; choosing it selects it in `fetchOrders()`'s drawing, with the comment "Adds up what the shown orders cost."; its link ends in `/blob/web/src/pages/price%20list%20%231%20(%C3%A9).ts#L4` and opens that file.
  - `a shared address opens the same view`, and one with an unknown group shows all groups and says so.
  - `what the page says when there is no graph`: off for real; building, failed, no code, behind, and behind with a failure and its reason, with answers given by `page.route`; "building" turns into the graph without a reload.
  - `names and comments are plain text`: an answer whose comment holds `<img src=x onerror=…>` and `[a](javascript:…)` shows them as typed, and no script runs.
  - `a canvas that fails to load offers Retry`, as `memory-graph.spec.ts` does.

  `repository-pages-phone.spec.ts`: the page joins `no repository page slides sideways`.
- [ ] **Step 6: Run the tests.** `cd web && npm run lint && npm run typecheck && npx vitest run`, then the two specs. All pass.
- [ ] **Step 7: Look at it** in the E2E stack, in both themes and at 390 px: names readable, lines without arrowheads between groups, guesses paler, the panel under the drawing on a phone.
- [ ] **Step 8: Commit.** `[ADEVT-2079] A Code graph page for each repository`

---

### Task 16: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`, `README.md` (only where it counts or lists the MCP tools)

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** A "Code graphs" part after "Code intelligence" in "Source repositories": the switch, when a build is due, the export and its lists, the extractor's own root directory and what it is refused, what Weaver corrects, the groups, the stored form with its two versions, the API's cache, the five routes with their keys, and the page. "MCP server": the three tools in the table, in the sets and in the definitions' size. Name files and tests, and leave out numbers a constant holds.
- [ ] **Step 2: `RELEASE_NOTES.md`**, under New Features: **Code graphs**: what the tab and the tools answer; that a system administrator switches it on per repository, and only for one they trust; that the worker's image grows to about 470 MB and its memory limit to 1 GB; the four settings; the two migrations; that the worker's container must run as root with Docker's default capabilities to build graphs; and that agent sessions need a new `weaver-mcp` on the loom host.
- [ ] **Step 3: Run `make lint-docs`.** It passes.
- [ ] **Step 4: Commit.** `[ADEVT-2079] Document code graphs`

---

### Task 17: Merge main, run every gate, and open the pull request

- [ ] **Step 1: Merge `main`** into the branch as `docs/claude/merging-main-before-a-pull-request.md` says. Look at what git can't: the two migration numbers, the counts in `TestAgentRoutes_OpenListIsTheDesigns` and `TestRouter_BuildsAndWalks`, the definitions' size, the golden prompts.
- [ ] **Step 2: Run the gates on the merged tree.** `make test`, `make check-gofmt` and `make check-toolchain`; `make test-db` on its own; `make test-e2e` under its lock. All pass, with 80% or more for `internal/codegraph` and `graphbuild`.
- [ ] **Step 3: Ask the questions again** in the merged image: `scripts/ask-code-graphs.sh <directory>` gives Task 8's figures.
- [ ] **Step 4: Build the real graphs in a real stack.** In a private E2E stack (`docs/claude/e2e-one-spec-docker.md`), put a bare clone of weaver, after `git update-server-info`, in place of `graph.git` in the fixtures volume, and connect and switch on a `graph-` repository; then the same with loom and warper. Check for each: it is built within the limit, in a worker of 1 GB; `docker exec` finds no process and no `weaver-code-graph-*` left; the page draws the groups and the largest group, in both themes, without becoming a solid mass; and the API stays below half of its 512 MB with all three loaded (`docker stats`). Take the stack down with its volumes.
- [ ] **Step 5: Open the pull request** with the MCP tool `open_pull_request`: what changed, how it was tested with the figures of steps 2 to 4, and what is left for the owner: switch the graph on for weaver, loom and warper; raise the worker's memory in fresco's `modules/weaver.nix`, and check there that the worker keeps its capabilities and runs as root; replace `weaver-mcp` on the loom host. Then comment on ADEVT-2079 with the summary, the branch and the pull request, and move the item to Review.

---

## Appendix A: the sample project

Under `api/internal/codegraph/testdata/sample/`. The tests cite its lines, so keep every one as it stands.

`cmd/shop/main.go`:

```go
package main

import (
	"net/http"

	"example.test/shop/internal/api"
	"example.test/shop/internal/service"
	"example.test/shop/internal/store"
)

// main wires the shop's parts and serves them.
func main() {
	orders := service.NewOrderService(store.NewOrderRepository(), &service.EmailSender{})
	http.Handle("/orders", api.NewOrderHandler(orders))
}
```

`go.mod`:

```text
module example.test/shop

go 1.25
```

`internal/api/orders.go`:

```go
package api

import (
	"net/http"

	"example.test/shop/internal/service"
)

// OrderHandler serves the shop's orders over HTTP.
type OrderHandler struct {
	orders *service.OrderService
}

// NewOrderHandler returns a handler over the order service.
func NewOrderHandler(orders *service.OrderService) *OrderHandler {
	return &OrderHandler{orders: orders}
}

// ServeHTTP places the order a customer sent.
func (h *OrderHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h.orders.Place(r.Context(), r.URL.Query().Get("id")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}
```

`internal/service/orders.go`:

```go
package service

import "context"

// Order is one customer's order.
type Order struct {
	ID    string
	Cents int
}

// OrderStore keeps orders.
type OrderStore interface {
	LoadOrder(ctx context.Context, id string) (*Order, error)
	SaveOrder(ctx context.Context, o *Order) error
}

// OrderService holds the rules for orders.
type OrderService struct {
	store  OrderStore
	sender Sender
}

// NewOrderService returns a service over a store and a sender.
func NewOrderService(store OrderStore, sender Sender) *OrderService {
	return &OrderService{store: store, sender: sender}
}

// Place prices an order, saves it and tells the customer. A discount applies
// from the hundredth order on.
func (s *OrderService) Place(ctx context.Context, id string) error {
	o, err := s.store.LoadOrder(ctx, id)
	if err != nil {
		return err
	}
	o.Cents = discount(o.Cents)
	if err := s.store.SaveOrder(ctx, o); err != nil {
		return err
	}
	return s.sender.Send(ctx, o.ID)
}

// discount takes a tenth off a price in cents.
func discount(cents int) int {
	return cents - cents/10
}
```

`internal/service/senders.go`:

```go
package service

import "context"

// Sender tells a customer about an order.
type Sender interface {
	Send(ctx context.Context, orderID string) error
}

// EmailSender writes to the customer's mailbox.
type EmailSender struct{}

func (e *EmailSender) Send(ctx context.Context, orderID string) error { return nil }

// PhoneSender rings the customer's phone.
type PhoneSender struct{}

func (p *PhoneSender) Send(ctx context.Context, orderID string) error { return nil }

// PaperSender prints a letter.
type PaperSender struct{}

func (p *PaperSender) Send(ctx context.Context, orderID string) error { return nil }

// QuietSender tells nobody.
type QuietSender struct{}

func (q *QuietSender) Send(ctx context.Context, orderID string) error { return nil }
```

`internal/store/orders.go`:

```go
package store

import (
	"context"

	"example.test/shop/internal/service"
)

// OrderRepository keeps orders in the database.
type OrderRepository struct {
	rows map[string]*service.Order
}

// NewOrderRepository returns an empty repository.
func NewOrderRepository() *OrderRepository {
	return &OrderRepository{rows: map[string]*service.Order{}}
}

// LoadOrder reads one order's row.
func (r *OrderRepository) LoadOrder(ctx context.Context, id string) (*service.Order, error) {
	return r.rows[id], nil
}

// SaveOrder writes an order's row.
func (r *OrderRepository) SaveOrder(ctx context.Context, o *service.Order) error {
	r.rows[o.ID] = o
	return nil
}
```

`internal/store/schema.sql`:

```sql
-- Every order a customer placed.
CREATE TABLE orders (
    id    TEXT PRIMARY KEY,
    cents INTEGER NOT NULL
);

CREATE INDEX orders_by_price ON orders (cents);
```

`tools/report.py`:

```python
"""Prints the shop's daily report."""


def read_orders(path):
    """Reads the orders of one day from a file."""
    with open(path) as f:
        return f.read().splitlines()


def daily_report(path):
    """Counts the orders of one day."""
    return len(read_orders(path))
```

`web/package.json`:

```json
{ "name": "shop-web", "private": true, "dependencies": { "react": "19.0.0" } }
```

`web/src/api/orders.ts`:

```ts
export interface Order {
  id: string
  cents: number
}

/** Asks the API for the customer's orders. */
export async function fetchOrders(): Promise<Order[]> {
  const res = await fetch('/orders')
  return res.json()
}
```

`web/src/pages/OrdersPage.tsx`:

```tsx
import { fetchOrders, type Order } from '@/api/orders'

/** One line per order, with its price. */
function OrderRow({ order }: { order: Order }) {
  return <li>{order.id}</li>
}

/** The page that lists a customer's orders. */
export default function OrdersPage() {
  void fetchOrders()
  return <OrderRow order={{ id: 'a', cents: 1 }} />
}
```

`web/tsconfig.json`:

```json
{
  // The app imports its own files through "@/".
  "compilerOptions": { "baseUrl": ".", "paths": { "@/*": ["./src/*"] } }
}
```

## Appendix B: the 52 questions beside the spec's fifteen

For `testdata/questions.json` (Task 8): the repository, the question, and the names wanted, any one of which counts.

```text
weaver | how are pending pushes to GitHub worked off in the background? | SendTask, SendTask.start(), SendTask.Run(), SendTask.run()
weaver | which component shows the changed files of a pull request? | PatchFileList()
weaver | how are the rewritten memory files checked before they become a proposal? | validateDraft()
weaver | what settings does the CI sync worker take from the environment? | CISyncConfig
weaver | how are GitHub issues saved to the database? | GitHubIssueSyncRepository.UpsertIssues()
weaver | where are the CI sync settings read from? | NewCISyncSettingsReader(), CISyncSettingsReader, CISyncSettingsReader.Read()
weaver | when does the code page retry a failed request? | retryUnlessClientError()
weaver | how is the difference between two versions of a memory shown? | MemoryDiffView()
weaver | how often is the chat list refreshed when nothing is open? | idleTabsQuery()
weaver | how does the list show that a chat is waiting for me? | ChatMarker
weaver | how does a workflow action pick the agent it runs? | TransitionActionService.SetAgents(), TransitionActionService
weaver | how does an administrator take away a namespace's access to a GitHub App installation? | GitHubAppHandler.AdminRevoke()
weaver | what cleans up the memory graphs of deleted repositories? | MemoryGraphService.sweepOrphansIfDue(), MemoryGraphService.sweepOrphans()
weaver | how is a new repository's loom workspace set up automatically? | SourceRepoService.SetLoomSetups()
weaver | how is a due date formatted without shifting the day? | localDate()
weaver | when does a sent chat message stop being drawn as pending? | dropConfirmed(), confirmSend(), dropSend()
weaver | how does the page of a CI run keep itself up to date? | useCIRun()
weaver | what happens when two queue categories get the same name? | QueueCategoryRepository.Create()
weaver | what can be asked for when an agent session is closed? | AgentCloseOptions
weaver | what stops someone from reading another repository's memory proposal? | MemoryService.openProposal()
weaver | what sends feed notifications to a user's phone? | FeedPusher, FeedPusher.Notify()
weaver | what does Weaver keep about each commit of a branch comparison? | CodeCommit
loom | how are files downloaded from a session? | Layer.serveFile()
loom | how does loom make sure only one daemon runs? | acquire()
loom | which session opens when I tap a count? | nextInGroup()
loom | what happens when an issue is escalated? | Model.watchEscalate()
loom | how does the app notice that a phone's push subscription is dead? | checkPush()
loom | how are web push messages sent? | pusher, newPusherWith(), newPusher(), pusher.send(), pusher.run()
loom | how is a report from an old worker attempt refused? | Model.currentAttempt()
loom | how is the advisor of a flow run started? | runFX.Advisor()
loom | how is the memory use of running processes measured? | ParsePS()
loom | how is an account's plan usage shown? | AccountUsageText()
loom | which environment variables does a session's agent get? | InstanceEnv()
loom | how is the memory limit of all jobs together adjusted? | Model.maybeSetSliceHigh()
loom | when is a terminal pane kept after its session changes? | keepsTerminal()
loom | how are ids for sessions picked without collisions? | probe()
loom | how is the model for a new session chosen? | effectiveModel()
loom | how does the web app cancel a job? | control()
loom | what states can a job be in? | State
loom | how are earlier turns of a conversation loaded? | load()
loom | when does the flow board reload? | flowKey()
loom | which quick replies are there by default? | DefaultQuickReplies()
warper | how is a row of the timeline drawn? | row()
warper | how is a sent PDF stored? | send.py, send()
warper | how are milestones drawn as a chart? | _gantt_block()
warper | how do I edit a document from the command line? | _doc_edit()
warper | how is a browser driven to take a picture of a page? | Chrome
warper | how does the reader switch between the two planner pages? | _planner_views()
warper | which rows did a change set change? | set_page()
warper | how is a number in a log checked? | number()
warper | what happens to a request whose body is not valid JSON? | Handler._json_body()
warper | what runs something every few seconds in the background? | Poller
```
