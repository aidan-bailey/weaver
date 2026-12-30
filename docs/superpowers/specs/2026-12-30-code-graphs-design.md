---
status: approved
item: ADEVT-2079
---

# Code graphs for Weaver's repositories, built with graphify

## Why

Agents and people often ask how a codebase fits together before they ask where a line is: what
does a sync touch, which parts belong together, how does this handler reach that table. Weaver
answers the second kind of question today. `search_code` finds text, `read_code` reads files, and
`get_symbols`, `find_symbols` and `find_references` give exact definitions and callers. Nothing
answers the first kind, so an agent opens file after file to build the picture again in every
session.

A code graph holds that picture: the functions, types and files of a repository, how they link,
and which of them belong together. [graphify](https://github.com/Graphify-Labs/graphify) extracts
one from source code without a language model. This item builds such a graph for loom, warper and
weaver, keeps it current, gives it to agents as three MCP tools and shows it to people on a page.

## Words

- **Node**: a file, a function or method, or another definition (a type, a constant, a table).
- **Link**: one node calls, uses, contains, implements or imports another. A **guess** is a link
  graphify marks `INFERRED`: it matched names, not a resolved reference.
- **Group**: nodes that link to each other more than to the rest. graphify finds the groups;
  Weaver names them.
- **Behind**: a graph whose commit is not the head commit of Weaver's copy of the default branch.

## Goals

- The worker builds a repository's code graph with graphify's open-source extractor, and builds it
  again whenever a sync moves the default branch.
- Three MCP tools: questions in plain English, routes between two nodes, and an outline (counts,
  groups, most linked nodes). They follow the rules in `mcp/CLAUDE.md`.
- A **Code graph** tab on a repository, beside Code, Memories and Pull requests, that shows the
  groups first and the functions and types of a group on demand.
- Every answer, in the tools and on the page, names the commit its graph was built from, and says
  when the graph is behind and what it leaves out.
- Graphs for `aidan-bailey/weaver`, `aidan-bailey/loom` and `aidan-bailey/warper`.

## Non-goals

- graphify's hosted platform, its own MCP server, its assistant hooks and its language model passes
  (documents, images, semantic links).
- Pull request tools, which the item rules out.
- Exact callers and definitions. The symbol tools have those, and the new tools point to them.
- Branches other than the default branch, past graphs, and comparing two graphs.
- Links across HTTP or between languages: graphify finds none between the web app and the API.
- Search by meaning. A question matches words in names, comments and paths.
- A rebuild button, build settings per repository, and a repository's own `.graphifyignore`.

## Anti-goals (a failure even if everything else works)

- A graph file lands in a repository, or Weaver commits anything.
- An answer looks current when its graph is behind, or looks complete when something was left out.
- Someone who can't read a repository's code learns anything from its graph, or that it exists.
- A build starves the worker: other tasks wait, or the kernel kills the worker for memory.
- The extractor, which parses code nobody has reviewed, can read the worker's secrets.
- The page draws thousands of dots at once and tells nobody anything.
- The three tools repeat what the symbol tools answer, so agents can't tell which to use.

## Constraints

### graphify 0.9.138, checked on 2026-12-30

Checked by reading the wheel and by running it without network access over the three repositories.

- The official package is `graphifyy` on PyPI (Apache-2.0). It has a release every few days, so the
  version is pinned and its output is treated as a format that can change.
- `graphify extract <dir> --code-only --out <out> --max-workers 2` writes
  `<out>/graphify-out/graph.json` in NetworkX's node-link form, with `graph.graphify_version`,
  `nodes` and `links`. SQL needs the package's `sql` extra.
- A node has `id`, `label`, `source_file`, `source_location` (`L166`), `community` (its group) and
  `file_type`. A link has `source`, `target`, `relation`, `confidence` (`EXTRACTED` or `INFERRED`)
  and `source_location`.
- Two runs over the same files gave byte-identical output for all three repositories.
- It sends nothing anywhere. It skips directories it takes for build output (`dist`, `build`,
  `target`) without saying so.
- Its wheels install on Debian for x86-64 and ARM. On Alpine they install for x86-64 only.
- Five things in its output would mislead people, so the build corrects them:

  | In the output | Size of it | What the build does |
  |---|---|---|
  | Every Go file links to every file of each package it imports | 30,518 of weaver's 90,732 links | drops `imports_from` links that come from Go files |
  | Outside names are nodes: `context.Context` has 3,319 links | 412 nodes in weaver | drops nodes with no file, or every route would run through them |
  | A method is named `.ClaimDue()`, without its type | 96 nodes named `.GetByID()` | names it `RepoMirrorRepository.ClaimDue()`, from the `method` link |
  | An interface method links to every type that has its methods; for a one-method interface that is nearly any type | 187 of weaver's 1,511 such links, 6 of loom's 654 | drops them when the interface has one method and more than three types fit |
  | Configuration and data keys (`uses`, `strict`, `prettier`) are nodes | 797 of weaver's 16,602 | gives graphify no YAML, JSON or TOML files |

### Measurements

With the file rule below, two extractor processes, three repositories at once on the shared
development machine:

| | weaver | loom | warper |
|---|---|---|---|
| Files | 1,496 | 888 | 41 |
| Time | 24 s | 15 s | 4.5 s |
| Peak memory | 238 MB | 220 MB | 135 MB |
| Nodes kept | 15,363 | 12,190 | 1,259 |
| Links kept | 29,046 | 27,712 | 4,180 |
| Groups | 814 | 419 | 63 |
| Groups of ten or more, and the nodes in them | 402 (13,972) | 309 (11,718) | 48 (1,175) |
| Links between those groups | 1,344 | 1,013 | 284 |
| Largest group | 409 | 280 | 66 |
| Stored size, compressed | 0.83 MB | 0.84 MB | 0.07 MB |

The memory graph's layout took 2.6 s in a browser for 1,321 entities and 3.4 s for 3,303
(`web/src/utils/memoryGraphLayout.ts`), so both the groups and any one group draw comfortably, and
all nodes at once would not.

### Weaver

- `repository_mirrors.head_sha` is the default branch's commit as the last good sync recorded it. A
  push to Weaver's copy and a merge in Weaver both ask for a sync, so the head follows those too.
- `MirrorTask` (`api/internal/workers/repo_mirror.go`) and `claimDueQuery`
  (`api/internal/repository/repo_mirror.go`) are the pattern for slow periodic work: claim a due
  row under a lease, work in a pool outside the scheduler, record the result under the lease.
- Git runs only through `api/internal/vcs/gitmirror`. Its reader already allows `ls-tree` and
  `cat-file`.
- `code_intelligence` on `source_repositories` is the pattern for a switch only a system
  administrator may change, from the migration (`000089`) to the form
  (`web/src/components/repositories/RepositoryFormModal.tsx`).
- `resolveRepoAccess` (`api/internal/service/repo_access.go`) is the rule for who may read a
  repository's code.
- The worker runs as root in its image and gets every secret in its environment. Its image is
  Alpine, about 120 MB, with a memory limit of 512 MB.
- The code viewer opens a branch or a tag, not a commit.
- `api/CLAUDE.md` and `web/CLAUDE.md` are within 260 bytes of their size limits.
- The full MCP tool set takes 29,140 of the 29,200 bytes `maxDefinitionBytes` allows.

## Approaches

**Where the graph is built**

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner) | In the existing worker, which runs the pinned `graphify` command | No new service to install, monitor or secure. The worker's image grows and it needs more memory. |
| Rejected | A separate container, as Serena and Graphiti have | The worker stays small, but every install runs one more service for a job that takes seconds after a sync. |

**What the page shows first**

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner) | Groups first, then the functions and types of one group | Readable at any size, and it shows what belongs together, which the file tree can't. |
| Rejected | Files first, then what each holds | Familiar, but it repeats the Code tab, and 1,496 dots for weaver say little. |

**What a question is matched against** (tried on the three real graphs, with the fifteen questions
listed at the end)

| | Approach | Result |
|---|---|---|
| **Picked** (my call) | Names, paths and the comment written above each definition | "Where are phone push notifications sent?" gives `PushService.Notify()` first. The right code came first or second for nine of the fifteen, within the first six for four more, and was missed for two. |
| Rejected | Names and paths only | The same question gave SQL indexes named `sla_notifications_sent`. `PushService` did not appear at all. |

**How the code reaches the extractor**

| | Approach | Trade-off |
|---|---|---|
| **Picked** (my call) | Write the wanted files of one commit to an empty directory, with `ls-tree` and `cat-file` | Exact bytes of one commit, only the files wanted, and no new git subcommand. |
| Rejected | `git archive` | One command, but a repository's `export-ignore` attributes would drop code without a word. |
| Rejected | A checkout beside the mirror | A second copy of each repository to keep, clean and protect. |

## Design

### 1. The switch

`source_repositories.code_graph`, false by default. It works as `code_intelligence` does: it is in
the repository's response and its PATCH, only a system administrator may change it
(`code_graph_admin_only`), and the edit form shows it only to one. The form shows it when the public
setting `code_graph_available` is true, which means the API has `MIRROR_DIR` set.

The hint under it: "Builds a map of this repository's code after each sync of the default branch.
Turn it on only for repositories you trust."

### 2. When a graph is built

A periodic task, `repository.code_graph`, looks for work every `CODE_GRAPH_POLL_INTERVAL` (1 minute).
A repository is due when all of these hold:

- its switch is on, its mirror is wanted (`mirrorWantedSQL`) and has a `head_sha`;
- it has no graph, or its graph's commit, extractor version or format version differs from the
  current one;
- no other worker holds its lease;
- its last attempt did not fail for this same commit, or the wait after that failure is over.

So nothing has to announce a sync, and a failed or interrupted build is found again by the same
check. After a failure the wait starts at 5 minutes and doubles up to 6 hours. A new head commit is
tried at once.

The task claims one repository and builds it in the background, one build at a time per worker, so
it never holds up the scheduler. The lease outlives the build's time limit. Shutdown cancels the
build, and the next start finds the repository due.

The same task deletes the row of a repository whose switch is off or whose mirror is no longer
wanted.

### 3. How a graph is built

1. **Export.** `gitmirror` writes the wanted files of `head_sha` into a new empty temporary
   directory. It takes regular files only: no symbolic links and no submodules.
   - **Kept:** source files by extension, in the languages graphify reads.
   - **Left out:** configuration and data formats (JSON, YAML, TOML), tests (`_test.go`,
     `.test.` and `.spec.` files, `test_*.py`, `*_test.py`, `conftest.py`, and directories named
     `test`, `tests`, `__tests__`, `testdata`, `e2e` or `fixtures`), vendored code (`vendor`,
     `node_modules`, `third_party`), build output (`dist`, `build`, `target`, `*.min.js`), and any
     file over 1 MB.
   - More than 20,000 files or 200 MB of them fails the build with `code_graph_too_large`.
2. **Extract.** The worker runs `graphify` on that directory, in its own process group.
   - Its environment is built from scratch: a path, a temporary home and a locale. No secret of the
     worker's is in it.
   - When the worker runs as root, the extractor runs as `nobody`, so it can't read the worker's
     environment through `/proc` either.
   - It is the first process the kernel kills when memory runs out, as git is today (`oomWrapper`).
   - It has `CODE_GRAPH_TIMEOUT` (5 minutes), after which the whole group is killed.
   - The version in its output must be the pinned one, or the build fails with
     `code_graph_extractor_version`.
3. **Trim.** Weaver reads `graph.json` as a stream and keeps what the tools and the page use, with
   the corrections in the table above. For each node it also keeps the first 200 characters of the
   comment directly above the definition (for Python, the docstring, which graphify gives as a
   `rationale` node). From the interface links it keeps, it adds one "implemented by" link between
   the interface and the type.
4. **Name the groups.** A group is named after its member with the most links inside the group,
   preferring functions and definitions to files, and shown with the folder most of its members are
   in: `AssistantService · api/internal/service`. If two groups in one folder share a name, the
   file replaces the folder.
5. **Store.** One `UPDATE` replaces the row's graph, under the lease. Until then the previous graph
   keeps answering. If the branch moved during the build, this graph is stored for the commit it was
   built from, and the next check builds the newer one.

The temporary directory is removed whatever happens, and the task removes any a crash left behind.

### 4. What is stored

`repository_code_graphs`, one row per repository, deleted with it: the compressed graph, its commit,
when it was built, the extractor and format versions, how many files were given and how many the
graph has, the last failure (a key, its commit, the number of attempts, the next attempt), and the
lease. The graph is a gzip of Weaver's own compact form, never graphify's file.

The API decodes a graph the first time it is asked for and keeps the last four in memory. Each
request reads the row's commit first, so a new graph is used at once.

### 5. How questions, routes and outlines are answered

This is one Go package with no database and no HTTP, `api/internal/codegraph`. The numbers below are
the ones tried on the real graphs. The builder may tune them against the questions at the end.

**A question.** Names, comments, paths and the question are split into words the same way: at case
changes, digits and punctuation, in lower case, without common words, with common English endings
removed and a short list of irregular verbs (`sent` is `send`).

- A word weighs `ln(1 + nodes / nodes that have it)`.
- It counts in full when it is in a node's name, 0.6 in its comment and 0.3 in its path.
- A node's score is the matched share of the question, times the share of the question's words it
  has at all, times `0.7 + 0.3 ×` the share of its name the question covers, times
  `1 + 0.06 × log2(1 + links)`. SQL counts 0.6, since migrations repeat every table's name.
- A name typed exactly comes first.
- The six best nodes, at most two from one file, start the answer. It then grows along links, best
  node first, to the number of nodes asked for. Containment and imports pull less than calls and
  uses, guesses pull less, and heavily linked nodes pull less.
- The answer is those nodes and the links among them. Words that match nothing are named, so an
  agent knows to rephrase.

**A route.** The cheapest way between two nodes, whichever way the links point. A step costs 1,
containment 1.6, an import 1.4, a guess 0.4 more, and passing through a node costs
`log2(1 + its links) / 4`, which keeps routes out of helpers everything calls. Up to three routes
are given, each avoiding the middle nodes of the ones before. A route has at most eight steps:
longer ones, when tried, connected things only by accident. With this,
`RepoCodeHandler → RepoCodeServicer → RepoCodeService → RepoCodeReader → Reader` is what Weaver's
layers really are.

A name can fit several nodes. Up to ten are all tried and the answer says which it used. Above ten,
the call fails and lists some, with their files.

**An outline.** Counts by kind of node and of link, the groups by size, and the most linked nodes.

### 6. API

Read-only routes under `/api/v1/repositories/{repoId}`, with the access rule of `/file` and
`/search`:

| Route | Answers | Agent keys |
|---|---|---|
| `GET /graph` | the outline: counts, all groups with their three most linked members, the links between groups with their counts, the 20 most linked nodes | open |
| `GET /graph/group?name=` | one group, by its ID or name: members, the links among them, the groups it links to | open |
| `GET /graph/search?q=&limit=&expand=` | a question's nodes and links; `limit` is 30 by default and at most 100; `expand=false` gives matches only | open |
| `GET /graph/paths?from=&to=` | up to three routes | open |
| `GET /graph/node?id=` | one node and its links both ways, at most 200 | closed: only the page asks |

Every answer carries `commit`, `built_at`, `head_commit`, `behind`, and `files` with `files_read`
(they differ only when the extractor skipped something, and then the page and tools say so).
`GET /graph` also carries `last_error` when a newer build failed.

The checks run in this order: may the caller read the repository (a bare 404 if not), is it
mirrored (the existing keys), then:

| Status and key | When |
|---|---|
| 409 `code_graph_off` | the switch is off |
| 409 `code_graph_not_ready`, with `state` `waiting` or `building` | on, and no graph yet |
| 409 with the failure's own key | on, no graph, and the last build failed: `code_graph_extractor_missing`, `code_graph_extractor_version`, `code_graph_timeout`, `code_graph_too_large` or `code_graph_extract_failed` |
| 404 `code_graph_name_not_found`, with `name` | no node or group fits a name |
| 409 `code_graph_name_ambiguous`, with `candidates` | more than ten nodes, or more than one group, fit a name |
| 400 `code_graph_query_invalid` | an empty question or name, or one over 500 characters |

Every key gets its text in all nine locale files.

### 7. MCP tools

All three are `read` tools, in every set. They take lists, resolve repositories by name with
`resolveRepository`, and build their results with `output`.

| Tool | Takes | Gives |
|---|---|---|
| `search_graph` | `questions`, `repository`, `max_nodes` (30, at most 100) | each question's nodes with file, line, group and comment, then the links among them |
| `find_graph_paths` | `paths` (pairs of `from` and `to`), `repository` | up to three routes per pair, one step per line |
| `get_graph` | `repositories`, `groups` | per repository the counts, the largest groups and the most linked nodes; with `groups`, those groups in full |

`search_graph` sends its reader to `find_symbols` for an exact definition and to `find_references`
for every caller. `find_graph_paths` says that no route does not prove two things unrelated, since
the graph has no links across HTTP or between languages.

A result opens with where it comes from. When the newer build failed, the second line gives the
reason instead:

```
aidan-bailey/weaver, code graph at 34fe02e, built 2026-12-30 10:12 UTC.
Behind: the default branch is at 283378e and a new graph is on its way.
Tests, vendored code, build output and configuration files are left out. "~" marks a guess.

## where are phone push notifications sent
PushService.Notify()  api/internal/service/push.go:275  (group PushService)
  Notify sends n to each of the user's devices, one after another, and …
FeedPusher  api/internal/service/push_feed.go:30  (group PushService)
…
Links
PushService -method-> PushService.Notify()
FeedPusher.Notify() ~dispatches to~> PushService.Notify()
```

The three definitions take about 2,080 bytes as drafted, so `maxDefinitionBytes` rises from 29,200 to
31,300, with the reason beside it.

### 8. The page

`/projects/:projectKey/repositories/:repoId/graph`. The tab is named **Code graph**. It shows on a
repository whose switch is on, and so does a **Code graph** link beside **Memories** on the
project's Repositories page. The catalog marks such a repository with a badge, as it does for code
intelligence.

The panel's figures here are examples:

```
weaver ↗  Synced 2 min ago  34fe02e            Code  Memories  Pull requests [Code graph]

[ Find a function, type or file… ]
15,363 functions, types and files in 814 groups, from 1,496 files, at 34fe02e (10:12).
412 groups of fewer than ten are not drawn. Tests, vendored code, build output and
configuration files are left out.
+-------------------------------------------------+ +-------------------------------+
|              o AuthService                      | | PushService                   |
|    O AssistantService      o PushService        | | api/internal/service          |
|         \        ________/                      | | 48 functions and types        |
|      o   O AgentSessionService      o Client    | | [Show as graph]               |
|    LabelManager()     |                         | |                               |
|                  o useLoadMore()                | | PushService.Notify()  push.go |
|                                                 | | PushService.SendTest() push.go|
|                                                 | | Linked groups: AuthService 12 |
+-------------------------------------------------+ +-------------------------------+
```

- **All groups.** A dot is a group, sized by its members and named; colour marks groups that link
  closely. A line is the links between two groups, labelled with their number. When there are more
  than 150 groups, those with fewer than ten members are counted in the summary but not drawn.
- **A click on a group** shows it in the side panel: its functions and types, most linked first, and
  the groups it links to. **Show as graph** draws its members as dots, with "All groups" to go back.
- **A click on a function or type**, in the list or the drawing, shows its comment, its file and
  line as a link to the code, and what it links to and from, in any group. Each of those is a link
  to that node. Guesses are marked.
- **Find** asks the API for matches. Choosing one opens its group with the node selected.
- The group and the node are in the address (`?group=`, `?node=`), so a view can be shared. A
  group's ID is the ID of the member it is named after. If a newer graph has no such group, the page
  shows all groups and says so.
- Links to code open the default branch. While the graph is behind, lines can be off by what the
  newer commits moved, and the page already says it is behind.

| State | The page shows |
|---|---|
| Switch off | "The code graph is off for this repository. A system administrator can turn it on." |
| Waiting or building | "The code graph is being built", asking again every 15 seconds |
| First build failed | the failure's text, and that Weaver tries again |
| Behind | the graph, the head commit, and that a new graph is on its way or why it failed |

**Reuse.** The page draws with `MemoryGraphCanvas` and its layout worker. The canvas reads only an
ID and a name per entity, and an ID, two ends, a relation and a status per fact, so its input types
are widened to exactly that, with an optional weight for a dot's size. Memory graphs draw as before.
The view around it is new, because its filters, panel and states differ. It is loaded lazily inside
`ChunkErrorBoundary`.

### 9. Prompts

The agent prompt's "Finding code" section (`api/internal/service/agent_prompt.tmpl`) names the graph
tools for the session's repositories whose switch is on, as it names the symbol tools: use the graph
to find your way around, the symbol tools for exact definitions and callers, and your worktree for
anything your branch changed. The assistant needs no new text: its tools describe themselves.

### 10. Image and settings

- `docker/Dockerfile.worker` moves from Alpine to `python:3.12.16-slim-bookworm`, the base
  `docker/Dockerfile.graphiti` uses, so that ARM installs can still build it. graphify is installed
  with `uv` from a lock file under `api/`, which is the image's build context. The image grows from
  about 120 MB to roughly 500 MB.
- The pinned version is also a constant in `api/internal/codegraph`, and a test holds it to the lock
  file.
- The worker's memory limit in `docker-compose.yml` rises from 512 MB to 1 GB. The extractor needs
  about 240 MB for weaver, so an install that keeps 512 MB still works for these three repositories.
- New settings: `CODE_GRAPH_POLL_INTERVAL` (1m), `CODE_GRAPH_TIMEOUT` (5m) and `GRAPHIFY_BIN`
  (`graphify`). An install without Docker installs graphify itself. Without it, builds fail with
  `code_graph_extractor_missing` and everything else works.

### 11. Tests

- **`api/internal/codegraph`:** the file rule, the trim (one case per row of the corrections table),
  group names, questions, routes and outlines, over a small source tree with graphify's recorded
  output beside it.
- **The build:** with a stand-in extractor that hangs, crashes, floods its output, reports another
  version, or prints its environment (which must hold no secret).
- **Export:** a mirror with a symbolic link, a submodule, an oversized file and a path that tries to
  leave the directory.
- **The queries:** against a real Postgres (`make test-db`), including two workers claiming at once
  and a result recorded after its lease was lost.
- **Handlers:** one request per route and per row of the error table, including someone who can't
  read the repository.
- **MCP tools:** the tests `mcp/CLAUDE.md` asks of a read tool.
- **E2E, with the real extractor** in the worker image and a new git fixture with linked Go and
  TypeScript files: switch it on, wait for the graph, open a group, draw it, find a function, follow
  its link to the code, and see the off state.
- **By hand before the pull request:** build all three real graphs, ask the fifteen questions, and
  look at the drawn page in both themes, since no test sees what Sigma paints.

### 12. Docs

`docs/ARCHITECTURE.md` (a "Code graphs" section, and the MCP table), `RELEASE_NOTES.md`,
`MANUAL_INSTALL.md`, `.env.template`, a new `api/internal/codegraph/CLAUDE.md` for the rules this
adds, and a guide in `docs/claude/` for upgrading graphify: bump the lock and the constant, record
the fixture again, and ask the questions again.

## Decided by the owner

- Built into Weaver, in the worker, with graphify as the extractor only.
- Rebuilt when the default branch syncs, and never committed.
- Weaver's own tools, and no pull request tools.
- Groups first on the page.
- A switch per repository, off by default.
- Tests and vendored code left out.
- One compressed copy per repository in Postgres.
- Three tools, with a higher definition size target.
- The worker's memory limit at 1 GB.
- The tab is named "Code graph".

## My calls (correct any)

1. **Comments are searched too.** Names alone missed the obvious answer to simple questions.
2. **Configuration files and build output are left out**, beside tests and vendored code. Their keys
   are not functions or types.
3. **The tab and link show only when the switch is on.** Seven of the ten repositories here would
   otherwise have a tab that leads to "off".
4. **Only a system administrator can switch it**, as with code intelligence, because it runs a
   parser over the repository's code on the server.
5. **The worker's image moves to Debian and grows to roughly 500 MB**, so that ARM installs keep
   working.
6. **The extractor runs as `nobody` with a clean environment.**
7. **Small groups are not drawn in a big graph**, only counted and still found by search.
8. **Guesses are shown as guesses**, and the least reliable kind is dropped.
9. **Turning the switch off deletes the graph.** Turning it on again builds a new one within about
   two minutes.
10. **The outline is one answer, not pages**: 170 KB for weaver, 72 KB for loom, 12 KB for warper.
    The tool prints only the largest groups from it.

## Left to the builder

- Names inside the packages, the compact form's layout, and the exact lists of extensions and common
  words.
- Tuning the numbers in section 5 against the fifteen questions.
- How the fixture for E2E is laid out, and the wording of the texts beyond those given here.
- Whether a build is recorded on the Logs page: do what mirror syncs do.

## After the merge, for the owner

- Turn the switch on for weaver, loom and warper.
- Raise the worker's memory limit in fresco's `modules/weaver.nix`, and check that file for anything
  else the new worker image needs.
- Replace the `weaver-mcp` binary on the loom host, or agent sessions won't have the new tools.

## The fifteen questions

What each found with the rule in section 5, over the three real graphs. The builder asks them again
after tuning, and after every graphify upgrade.

| Repository | Question | Wanted | Found |
|---|---|---|---|
| weaver | how does the repository mirror decide a repository is due for a sync? | `RepoMirrorRepository.ClaimDue()` | first |
| weaver | how are agent sessions started from a work item? | `AgentSessionService.Start()` | second |
| weaver | where are phone push notifications sent? | `PushService.Notify()` | first |
| weaver | how is the memory graph laid out and drawn? | `MemoryGraphCanvas()` | first |
| weaver | how are API keys hashed and checked? | `HashAPIKey()` | first |
| weaver | which code sends email? | `Sender.Send()` in `api/internal/email` | fifth |
| weaver | how does the assistant ask for approval before a tool runs? | `Manager.RequestApproval()` | fifth |
| weaver | what checks that a user may read a source repository? | `resolveRepoAccess()` | missed; `UserHasProjectAccess()`, one part of the check, came first |
| loom | how is a git worktree created for a new session? | `NewGitWorktree()` | first |
| loom | what kills a session and keeps its uncommitted work? | `GitWorktree.KeepWork()` | second |
| loom | how does the web page get live updates? | `connectStream()` | fifth |
| loom | how does loom decide which queued job runs next? | `Admit()` | sixth |
| warper | how is a markdown document rendered to HTML? | `render.py` | second |
| warper | how does the store open and upgrade its database? | `open_store()` | second |
| warper | how is the cost of a project worked out? | the plan's estimates | missed; no name or comment has "cost" |
