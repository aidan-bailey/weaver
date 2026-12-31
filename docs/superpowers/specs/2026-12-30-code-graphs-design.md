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
- Two runs over the same files gave byte-identical output for all three repositories, as long as the
  directory holding them had the same name. That name goes into the IDs of definitions in files at
  the repository's root, and through them it shifted loom's groups (in one trial, 419 with one name and
  415 with another). The parent's name, the disk and the order the files were written in changed nothing.
- It sends nothing anywhere. It skips directories it takes for build output (`dist`, `build`,
  `target`) without saying so.
- It resolves imports with the project files it finds on disk: `go.mod`, `tsconfig*.json`,
  `jsconfig.json`, `package.json`, `pnpm-workspace.yaml` and `Cargo.toml`. Without them, a Go
  reference to another package and a TypeScript import of `@/…` end at an outside name. In weaver,
  22 references between Go packages reached a definition without `go.mod`, and 5,457 with it. A file
  named in a `.graphifyignore` still resolves imports, but gives no nodes.
- Its wheels install on Debian for x86-64 and ARM. On Alpine they install for x86-64 only.
- Six things in its output would mislead people, so the build corrects them:

  | In the output | Size of it | What the build does |
  |---|---|---|
  | Every Go file links to every file of each package it imports | 30,518 of weaver's 89,718 links | drops `imports_from` links that come from Go files |
  | Outside names are nodes: `context.Context` has 3,319 links | 445 nodes in weaver | drops nodes with no file, or every route would run through them |
  | A method is named `.ClaimDue()`, without its type | 96 nodes named `.GetByID()` | names it `RepoMirrorRepository.ClaimDue()`, from the `method` link |
  | An interface method links to every type that has its methods; for a one-method interface that is nearly any type | 187 of weaver's 1,510 such links, 6 of loom's 672 | drops them when the interface has one method and more than three types fit |
  | Configuration and data keys (`uses`, `strict`, `prettier`) are nodes | 797 of weaver's 16,602 | gives graphify no YAML, JSON or TOML files, and hides the project files above from its scan |
  | A group can hold together only through an outside name | weaver's largest was 619 nodes in 459 pieces that don't link to each other, loom's was 716 in 520 | mends such groups (section 3) |

### Measurements

With the file rule below, two extractor processes, three repositories at once on the shared
development machine:

| | weaver | loom | warper |
|---|---|---|---|
| Files | 1,496 | 888 | 41 |
| Time | 22 s | 15 s | 3.5 s |
| Peak memory | 267 MB | 223 MB | 142 MB |
| Nodes kept | 15,363 | 12,189 | 1,259 |
| Links kept | 49,699 | 35,582 | 4,180 |
| Groups | 657 | 409 | 63 |
| Groups of ten or more, and the nodes in them | 393 (14,783) | 227 (11,579) | 48 (1,179) |
| Pairs of drawn groups that link, and the lines drawn | 3,060 (898) | 1,185 (502) | 396 (119) |
| Largest group | 272 | 485 | 66 |
| Stored size, compressed | 0.86 MB | 0.89 MB | 0.05 MB |

The memory graph's layout took 2.6 s in a browser for 1,321 entities and 3.4 s for 3,303
(`web/src/utils/memoryGraphLayout.ts`), so both the groups and any one group draw comfortably, and
all nodes at once would not. The lines between groups are the harder part. Laid out with the app's own
code, weaver with all 3,060 of them is two solid masses. With the three strongest of each group it
falls into areas a person recognises: agent sessions, pull requests, the memory graph, the dock, the
MCP server.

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
- Every user in a container that mounts the mirrors can read them (`mirrorDirMode` in
  `api/internal/vcs/gitmirror/gitmirror.go`), because Serena reads them as another user. So running
  the extractor as another user is not enough on its own: it could read every other repository.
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
| **Picked** (my call) | Names, paths and the comment written above each definition | The right code came first or second for nine of the fifteen, within the first six for four more, eleventh for one, and was missed for one. |
| Rejected | Names and paths only | First or second for four of the fifteen, and within the first six for one more. "How does loom decide which queued job runs next?" never reached `Admit()`, whose name has none of those words. |

**How the code reaches the extractor**

| | Approach | Trade-off |
|---|---|---|
| **Picked** (my call) | Write the wanted files of one commit to an empty directory, with `ls-tree` and `cat-file` | Exact bytes of one commit, only the files wanted, and no new git subcommand. |
| Rejected | `git archive` | One command, but a repository's `export-ignore` attributes would drop code without a word. |
| Rejected | A checkout beside the mirror | A second copy of each repository to keep, clean and protect. |

**How the extractor is kept apart** (the picked way was tried from Go, in an Alpine container with
Docker's default rights)

| | Approach | Trade-off |
|---|---|---|
| **Picked** (my call) | A root directory of its own inside the worker's image, entered with `chroot` as a user of its own (65521) | It sees Python, graphify and the exported files, and nothing else: no mirror, key file, `/proc` or shell. The rest of the image, git included, stays as it is. All three graphs came out as before, byte for byte. It adds 269 MB on disk. |
| Rejected | `nobody` in the worker's own file system | Simpler, but every mirror is readable from there. |
| Rejected | The worker's image moves from Alpine to Debian | One directory fewer, but the worker's git goes from 2.45 back to 2.39, and the mirrors stay readable. |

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
tried at once. An attempt counts as failed from its claim until its result is recorded, so that a
build that ends the worker itself (for its memory, or with a fatal error) waits like any other
failure, shows as one once its lease is over, and doesn't end the worker again and again.

The task claims one repository and builds it in the background, one build at a time per worker, so
it never holds up the scheduler. The lease outlives the build's time limit. Shutdown cancels the
build, and the next start finds the repository due.

The same task deletes the row of a repository whose switch is off or whose mirror is no longer
wanted.

### 3. How a graph is built

1. **Export.** `gitmirror` writes the wanted files of `head_sha` into a new empty directory. It takes
   regular files only: no symbolic links and no submodules. The directory is always called `repo`,
   and the random part of its path is in its parent, so that the same commit gives the same graph.
   - **Kept:** source files by extension, in the languages graphify reads.
   - **Written beside them, only to resolve imports:** the project files graphify reads, and a
     `.graphifyignore` that names them, so that they give no nodes. They don't count as files of the
     graph.
   - **Left out:** configuration and data formats (JSON, YAML, TOML), tests, vendored code, build
     output, and any file over 1 MB. The lists at the end say what counts as each.
   - More than 20,000 files or 200 MB of them fails the build with `code_graph_too_large`.
2. **Extract.** The worker runs `graphify` on that directory, in its own process group.
   - Its environment is built from scratch: a path, a temporary home and a locale. No secret of the
     worker's is in it.
   - With `GRAPHIFY_ROOT` set, as in the worker's image, it runs as a user of its own (65521) inside that
     directory (`SysProcAttr` with `Chroot`, `Credential` and `Setpgid`), and the export is written there.
     Its work directory has mode 0755 there, since that user has to enter it, and 0700 without a root,
     where other users share the temporary directory. It is not `nobody`: others run as that one, and a
     build ends whatever runs as its user in the worker's container.
   - It has no network, with a root or without. The worker reaches NATS and FalkorDB, which take no
     password in `docker-compose.yml`: code that broke into graphify could publish events there, read
     the agents' memories and send a private repository out. A seccomp filter refuses it every socket but
     pairs of stream sockets, which Python uses and which reach nothing but each other. The worker sets it on the thread that starts graphify, so it holds for graphify and all it starts, and
     for no other thread of the worker. It needs no rights. graphify's graph is the same byte for byte.
   - The same filter refuses it System V shared memory, semaphores and message queues, POSIX message
     queues and the kernel's keys. Those belong to no process and no directory, so the next extractor could read them after
     everything else of this one is gone. It also refuses the calls of another architecture, which
     have other numbers. When the filter can't be set, the build fails with
     `code_graph_extractor_blocked`. It is for Linux on amd64 and arm64: on another Unix graphify runs
     without it, and a root is refused.
   - If the root is refused, the build fails with `code_graph_extractor_blocked`. It never falls back to
     running outside the directory. A build needs exactly seven of Docker's default rights: `CHOWN`,
     `DAC_OVERRIDE`, `FOWNER`, `KILL`, `SETGID`, `SETUID` and `SYS_CHROOT` (measured in the worker's
     image). Without `KILL` a build that runs too long can't be ended; without one of the others it
     fails with `code_graph_extractor_blocked`. The worker must also be root and PID 1 in its container,
     which it looks at before anything else: only then is every process of the extractor's user it sees
     an extractor's.
   - Without `GRAPHIFY_ROOT` (an install without Docker) it runs as the worker's own user, with the
     clean environment.
   - It is the first process the kernel kills when memory runs out, as git is today. It has no
     `/proc`, so the worker writes its `oom_score_adj` from outside, right after the start.
   - It has `CODE_GRAPH_TIMEOUT` (5 minutes), after which the whole group is killed.
   - Nothing of it outlives the build, or it could read the next repository's code. The group is killed
     after a normal end too. With a root so is what left the group: a thread of the worker takes that
     user's rights and sends one signal to all that it runs, which no fork escapes, and the worker,
     PID 1, reaps them. The user may have 2,048 processes, so that they can't fill the container
     before that. The root's `/dev/shm` is emptied with the work directory. Before it writes any code,
     each build with a root does all of this again, for what a crash left.
   - What it leaves is removed a level at a time, with a few megabytes of memory: a deep enough tree
     would end the worker if it were removed by recursion. That has a minute, or two seconds when the
     worker shuts down.
   - The version in its output must be the pinned one, or the build fails with
     `code_graph_extractor_version`.
3. **Trim.** Weaver reads `graph.json` as a stream and keeps what the tools and the page use, with
   the corrections in the table above. For each node it also keeps the first 400 characters of the
   comment directly above the definition (for Python, the docstring, which graphify gives as a
   `rationale` node). With 200, one of the fifteen questions lost its answer; 400 adds 0.05 MB to
   weaver's graph. From the interface links it keeps, it adds one "implemented by" link between
   the interface and the type.
   - Reading stops with `code_graph_too_large` past 400,000 nodes; 2,300,000 links, those it adds
     included; 40 MB of IDs, paths, names and docstrings, the type's name in each method's included; or
     1 MB for one value in the file. Each is at least 25 times what weaver needs. The worst file found
     that keeps within them takes under 500 MB of the worker's 1 GB. A graph whose nodes, links and
     comments already pass what may be stored (section 4) is refused before its groups are made.
   - A node whose ID is over 500 bytes and a link whose relation is over 50 are left out, since every
     answer repeats them. The longest in the three repositories have 120 and 14 bytes.
   - Reading stops at the build's time limit too. Without a root the extractor could put anything in place
     of its answer or of the code, so Weaver reads both only as regular files of a bounded size, and
     never waits for one to be filled.
4. **Mend and name the groups.** graphify groups the nodes before the trim, so a group that held
   together through `uuid.UUID` is left in pieces. The largest piece keeps the group, any other piece
   of ten or more nodes becomes a group, and a smaller one joins the group it has the most links with.
   A small piece that by its turn has gathered more than 1,000 links with the pieces that joined it stays a
   group, which bounds the work on a graph made to be slow; the most one has gathered in the three
   repositories is 19.
   A group is named after its member with the most links inside the group, preferring functions and
   definitions to files unless a file has three times as many, and shown with the folder most of its
   members are in: `AssistantService · api/internal/service`. If two groups in one folder share a
   name, the file replaces the folder.
5. **Store.** One `UPDATE` replaces the row's graph, under the lease. Until then the previous graph
   keeps answering. If the branch moved during the build, this graph is stored for the commit it was
   built from, and the next check builds the newer one.

The temporary directory is removed whatever happens, and the task removes any a crash left behind.

### 4. What is stored

`repository_code_graphs`, one row per repository, deleted with it: the compressed graph, its commit,
when it was built, the extractor and format versions, how many files were given and how many the
graph has, the last failure (a key, its commit, the number of attempts, the next attempt), and the
lease. The graph is a gzip of Weaver's own compact form, never graphify's file. It may unpack to at most
32 MB (weaver's is 3.6 MB), since the API that reads it has 512 MB, and weaver's text takes about
12 MB there once decoded and indexed; a larger one fails the build with `code_graph_too_large`.

The API decodes a graph the first time it is asked for and keeps the last four in memory, and no more
than 48 MB of their stored text in all. It loads one graph at a time and works out two answers at a
time. Each request reads the row's commit first, so a new graph is used at once.

### 5. How questions, routes and outlines are answered

This is one Go package with no database and no HTTP, `api/internal/codegraph`. The numbers below are
the ones tried on the real graphs, and the word lists tried are at the end. The builder may tune both
as long as the pass mark for the fifteen questions holds.

**A question.** Names, comments, paths and the question are split into words the same way: at case
changes, digits and punctuation, in lower case, with common English endings removed and a short list of
irregular verbs (`sent` is `send`). Of a question, common words and the repository's own name are left
out, since they say nothing about where to look.

- A word weighs `ln(1 + nodes / nodes that have it)`.
- It counts in full when it is in a node's name, 0.8 in the first sentence of its comment, 0.4 in the
  rest of the comment and 0.3 in its path.
- A node's score is the matched share of the question, times the share of the question's words it
  has at all, times `0.7 + 0.3 ×` the share of its name the question covers, times
  `1 + 0.06 × log2(1 + links)`. The shares are of weight, over the words the graph has. SQL counts
  0.6, since migrations repeat every table's name.
- A name typed exactly comes first.
- The six best nodes, at most two from one file and one of each name, start the answer. It then grows
  along links, best node first, to the number of nodes asked for. Containment and imports pull less than calls and
  uses, guesses pull less, and heavily linked nodes pull less.
- The answer is those nodes and the links among them. Words that match nothing are named, so an
  agent knows to rephrase.
- At most 250,000 distinct words of a graph are indexed, and a question's word past that reads as
  unknown.

**A route.** The cheapest way between two nodes, whichever way the links point. A step costs 1,
containment 1.6, an import 1.4, a guess 0.4 more, and passing through a node costs
`log2(1 + its links) / 4`, which keeps routes out of helpers everything calls. Each change of direction
costs 1 more, because "one function uses both" says less than a chain does. Up to three routes
are given, each avoiding the middle nodes of the ones before. A route has at most eight steps:
longer ones, when tried, connected things only by accident. With this,
`RepoCodeHandler → RepoCodeServicer → RepoCodeService → RepoCodeReader → Reader` is what Weaver's
layers really are.

**A name.** Every node is printed as its name and `path:line`, and either can be given back. A name is
any of these:

- a name as printed, with or without `()`: `PushService.Notify`, `resolveRepoAccess()`;
- a method's name without its type: `ClaimDue`;
- a file's path (graphify gives 43 of loom's files and one of weaver's no node of their own; such a path
  stands for the most linked node in the file);
- `path:line` or `path:name`: `api/internal/service/push.go:275`;
- a node's ID, which the page uses.

Matches in the same case win over the others. A name can still fit several nodes: `path:line` fits
two or more in 7 places in loom and 3 in weaver, and the bare method name `Create` fits 107 in weaver.
Up to ten are all tried, and the answer says which it used. Above ten, the call fails and lists ten of
them, as name and `path:line`.

**An outline.** Counts by kind of node and of link, the groups by size, the most linked functions and
definitions, and how many links each pair of groups has, in one total whichever way they point. Files
are not among the most linked: they were 15 of warper's first twenty, which only says how much each
holds.

### 6. API

Read-only routes under `/api/v1/repositories/{repoId}`, with the access rule of `/file` and
`/search`:

| Route | Answers | Agent keys |
|---|---|---|
| `GET /graph` | the outline: counts, the groups with their three most linked members, the number of links between each pair of groups, the 20 most linked functions and definitions | open |
| `GET /graph/group?name=` | one group, by its ID or name: members, the links among them, the groups it links to | open |
| `GET /graph/search?q=&limit=&expand=` | a question's nodes and links; `limit` is 30 by default and at most 100; `expand=false` gives matches only | open |
| `GET /graph/paths?from=&to=` | up to three routes | open |
| `GET /graph/node?id=` | one node and its links both ways, at most 200 | closed: only the page asks |

An answer is bounded, since a graph can be made to be large: `GET /graph` sends at most the 2,000
largest groups, 20,000 pairs of them (those with the most links) and 50 relations, and
`GET /graph/group` the 1,000 most linked members, 5,000 links among them and 500 linked groups.
Both say `truncated` when they cut any list, and `GET /graph` says in `counts.groups` how many
groups the graph has.

Every answer carries `commit`, `built_at`, `head_commit`, `behind`, `last_error` when a newer build
failed, and `files` with `files_read`: the source files the rule keeps, any over 1 MB included, and those
the graph has. The two differ only when something was skipped, and then the page and tools say so.

The checks run in this order: may the caller read the repository (a bare 404 if not), is it
mirrored (the existing keys), then:

| Status and key | When |
|---|---|
| 409 `code_graph_off` | the switch is off |
| 409 `code_graph_not_ready`, with `state` `waiting` or `building` | on, and no graph yet |
| 409 with the failure's own key | on, no graph, and the last build failed: `code_graph_extractor_missing`, `code_graph_extractor_blocked`, `code_graph_extractor_version`, `code_graph_timeout`, `code_graph_too_large` or `code_graph_extract_failed` |
| 404 `code_graph_name_not_found`, with `name` | no node or group fits a name |
| 409 `code_graph_name_ambiguous`, with ten `candidates` | more than ten nodes, or more than one group, fit a name |
| 400 `code_graph_query_invalid` | an empty question or name, or one over 500 characters |

Every key gets its text in all nine locale files.

### 7. MCP tools

All three are `read` tools, in every set. They take lists, resolve repositories by name with
`resolveRepository`, and build their results with `output`.

| Tool | Takes | Gives |
|---|---|---|
| `search_graph` | `questions`, `repository`, `max_nodes` (30, at most 100) | each question's nodes with file, line, group and comment, then the links among them |
| `find_graph_paths` | `paths` (pairs of `from` and `to`), `repository` | up to three routes per pair, one step per line |
| `get_graph` | `repositories`, `groups`, `offset` | per repository the counts, the largest groups and the most linked functions and definitions; with `groups`, the members of those groups |

`get_graph` lists a group's members, most linked first, one per line, without their comments or the
links among them. The largest group takes 20,052 characters that way, of the 40,000 a result may have.
`offset` skips members when one group is named, and groups when none is and there is one repository;
with anything else it is refused. A list that was cut ends with the exact call for the rest.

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

The three definitions take about 2,230 bytes as drafted, so `maxDefinitionBytes` rises from 29,200 to
31,400, with the reason beside it.

### 8. The page

`/projects/:projectKey/repositories/:repoId/graph`. The tab is named **Code graph**. It shows on a
repository whose switch is on, and so does a **Code graph** link beside **Memories** on the
project's Repositories page. The catalog marks such a repository with a badge, as it does for code
intelligence.

The panel's figures here are examples:

```
weaver ↗  Synced 2 min ago  34fe02e            Code  Memories  Pull requests [Code graph]

[ Find a function, type or file… ]
15,363 functions, types and files in 657 groups, from 1,496 files, at 34fe02e (10:12).
264 groups of fewer than ten are not drawn, and each group shows its three strongest links.
Tests, vendored code, build output and configuration files are left out.
+-------------------------------------------------+ +-------------------------------+
|              o AuthService                      | | PushService                   |
|    O AssistantService      o PushService        | | api/internal/service          |
|         \        ________/                      | | 48 functions, types and files |
|      o   O AgentSessionService      o Client    | | [Show as graph]               |
|    LabelManager()     |                         | |                               |
|                  o useLoadMore()                | | PushService.Notify()  push.go |
|                                                 | | PushService.SendTest() push.go|
|                                                 | | Linked groups: AuthService 12 |
+-------------------------------------------------+ +-------------------------------+
```

- **All groups.** A dot is a group, sized by its members and named; colour marks groups that link
  closely. A line, without an arrowhead, is all the links between two groups. It is drawn when it is
  among the three strongest of either group; the side panel lists every group one links to, and the
  summary says that weaker lines are left out. The number of links shows when
  either group is pointed at or selected, or when zoomed in, as relation names do in the memory graph,
  and in the side panel. When there are more than 150 groups, the 150 largest are drawn and any other
  with ten members or more; the rest are counted in the summary but not drawn.
- **A click on a group** shows it in the side panel: its members, most linked first, and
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
are widened to exactly that, with an optional weight for a dot's size and an optional setting that
draws lines without arrowheads. Memory graphs draw as before.
The view around it is new, because its filters, panel and states differ. It is loaded lazily inside
`ChunkErrorBoundary`.

### 9. Prompts

The agent prompt's "Finding code" section (`api/internal/service/agent_prompt.tmpl`) names the graph
tools for the session's repositories whose switch is on, as it names the symbol tools: use the graph
to find your way around, the symbol tools for exact definitions and callers where they answer (else
`grep` in the worktree, and `search_code` for a linked repository), and your worktree for anything
your branch changed. The assistant needs no new text: its tools describe themselves.

### 10. Image and settings

- `docker/Dockerfile.worker` keeps its Alpine base. A new build stage on
  `python:3.12.16-slim-bookworm`, the base `docker/Dockerfile.graphiti` uses, installs graphify with
  `uv` from a lock file under `api/`, which is the image's build context. On that base ARM installs
  can build it too.
- From that stage only Python with graphify (`/usr/local`), the C libraries (`/usr/lib*`, `/lib*`) and
  `/etc/ld.so.cache` go into the image, as `/opt/graphify`, with a writable `/dev/shm` and `/work` and
  no set-uid bits. So the extractor's root has no shell and no `su`. It takes 269 MB on disk; the
  image goes from 120 MB to roughly 470 MB as `docker images` counts it.
- The pinned version is also a constant in `api/internal/codegraph`, and a test holds it to the lock
  file.
- The worker's memory limit in `docker-compose.yml` rises from 512 MB to 1 GB. The extractor needs
  about 270 MB for weaver, so an install that keeps 512 MB still works for these three repositories.
- New settings: `CODE_GRAPH_POLL_INTERVAL` (1m), `CODE_GRAPH_TIMEOUT` (5m), `GRAPHIFY_BIN`
  (`graphify`) and `GRAPHIFY_ROOT` (empty). The image sets the last two itself, so no compose file
  has to. An install without Docker installs graphify itself. Without it, builds fail with
  `code_graph_extractor_missing` and everything else works.

### 11. Tests

- **`api/internal/codegraph`:** the file rule, the trim (one case per row of the corrections table),
  group names, questions, routes and outlines, over a small source tree with graphify's recorded
  output beside it.
- **The build:** with a stand-in extractor that hangs, crashes, floods its output, reports another
  version, or prints its environment (which must hold no secret). A test process can't enter a root
  directory without root rights, so one test pins the settings the extractor is started with, and E2E
  runs it for real.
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
- **By hand before the pull request:** build all three real graphs in the worker's image, ask the
  fifteen questions against the pass mark, and look at the drawn page in both themes, since no test
  sees what Sigma paints.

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

1. **Comments are searched too.** Names and paths alone found five of the fifteen answers in the first
   six; with comments it is thirteen.
2. **Configuration files and build output are left out**, beside tests and vendored code. Their keys
   are not functions or types.
3. **The tab and link show only when the switch is on.** Seven of the ten repositories here would
   otherwise have a tab that leads to "off".
4. **Only a system administrator can switch it**, as with code intelligence, because it runs a
   parser over the repository's code on the server.
5. **The extractor runs in a root directory of its own, as a user of its own (65521), with a clean
   environment.** As another user alone it could read the copies of every other repository.
6. **The worker's image grows to roughly 470 MB**: 269 MB more on disk, most of it Python and the
   parsers for some thirty languages.
7. **Small groups are not drawn in a big graph**, only counted and still found by search.
8. **Guesses are shown as guesses**, and the least reliable kind is dropped.
9. **Turning the switch off deletes the graph.** Turning it on again builds a new one within about
   two minutes.
10. **The outline is one answer, not pages**: 166 KB for weaver, 73 KB for loom, 12 KB for warper.
    The tool prints only the largest groups from it.
11. **The page draws each group's three strongest links**, says so, and lists the rest in the side
    panel. With every line drawn, weaver is two solid masses.

## Left to the builder

- Names inside the packages, the compact form's layout, and how many groups `get_graph` prints.
- Tuning the numbers in section 5 and the lists at the end, as long as the pass mark holds. If it
  can't be reached, stop and say so.
- How the fixture for E2E is laid out, and the wording of the texts beyond those given here.
- Whether a build is recorded on the Logs page: do what mirror syncs do.

## After the merge, for the owner

- Turn the switch on for weaver, loom and warper.
- Raise the worker's memory limit in fresco's `modules/weaver.nix`, and check that the file neither
  drops capabilities from the worker, runs it as another user, nor gives it an init process. Any of
  them would end the builds.
- Replace the `weaver-mcp` binary on the loom host, or agent sessions won't have the new tools.

## The fifteen questions

What each found with the rule in section 5, over the three real graphs at the commits of 2026-12-30.
The builder asks them again after tuning, and after every graphify upgrade.

**Pass mark:** at least nine wanted answers in the first two, and thirteen in the first six. A single
question may move.

So that the numbers would not fit these fifteen alone, they were also tried on 52 questions about
functions and types picked at random from the three repositories. Of those, 21 had the wanted answer in
the first two and 31 in the first six. When tuning, keep an eye on both sets.

| Repository | Question | Wanted | Found |
|---|---|---|---|
| weaver | how does the repository mirror decide a repository is due for a sync? | `RepoMirrorRepository.ClaimDue()` | second, after `MirrorTask.Run()` |
| weaver | how are agent sessions started from a work item? | `AgentSessionService.Start()` | second |
| weaver | where are phone push notifications sent? | `PushService.Notify()` | first |
| weaver | how is the memory graph laid out and drawn? | `MemoryGraphCanvas()` | first |
| weaver | how are API keys hashed and checked? | `HashAPIKey()` | first |
| weaver | which code sends email? | `Sender.Send()` in `api/internal/email` | sixth, after two interfaces for it and its own type |
| weaver | how does the assistant ask for approval before a tool runs? | `Manager.RequestApproval()` | fifth |
| weaver | what checks that a user may read a source repository? | `resolveRepoAccess()` | eleventh; `RepoWriteProjectAccess`, in the same file, came first |
| loom | how is a git worktree created for a new session? | `NewGitWorktree()` | first |
| loom | what kills a session and keeps its uncommitted work? | `GitWorktree.KeepWork()` | first |
| loom | how does the web page get live updates? | `connectStream()` | sixth |
| loom | how does loom decide which queued job runs next? | `Admit()` | third |
| warper | how is a markdown document rendered to HTML? | `render.py` | second |
| warper | how does the store open and upgrade its database? | `open_store()` | second |
| warper | how is the cost of a project worked out? | the plan's estimates | missed; no name or comment has "cost" |

## The lists tried

What gave the results above. They are a start, not a contract.

- **Extensions kept:** `.go .ts .tsx .mts .cts .js .jsx .mjs .cjs .py .sql .sh .bash .rs .java .kt .kts
  .c .h .cc .cpp .cxx .hpp .cs .rb .rake .php .swift .scala .lua .luau .vue .svelte .astro .ex .exs .erl
  .hrl .escript .zig .dart .r .jl .m .mm .ps1 .psm1 .psd1 .groovy .gradle .ml .mli .f .f90 .f95 .f03 .f08
  .pas .pp .lpr .dpr .dpk .sol .vb .v .sv .svh .vh .cls .trigger .lisp .cl .lsp .asd .cob .cbl .cobol
  .cpy .ino .cu .cuh .metal .ets`, in any case
- **Project files, written only to resolve imports:** `go.mod package.json pnpm-workspace.yaml
  tsconfig*.json jsconfig.json Cargo.toml`
- **Directories left out, at any depth and in any case:** `vendor node_modules third_party
  bower_components test tests __tests__ testdata __mocks__ e2e fixtures dist build target`, and those
  that graphify itself never reads: `venv .venv site-packages lib64 __pycache__ .pytest_cache
  .mypy_cache .ruff_cache .tox .nox .eggs graphify-out .graphify lcov-report visual-tests visual-test
  __snapshots__ storybook-static dist-protected .next .nuxt .turbo .angular .idea .cache .parcel-cache
  .svelte-kit .terraform .serverless .obsidian .smart-env .worktrees`
- **Files left out:** `*_test.go`, `*_test.py`, `test_*.py`, `conftest.py`, `*.min.js`, `*.d.ts`, and
  `.test.`, `.spec.` or `.stories.` before a JavaScript or TypeScript extension.
- **Splitting into words:** `[A-Z]{2,}(?=s(?![A-Za-z]))|[A-Z]+(?=[A-Z][a-z])|[A-Z]?[a-z]+|[A-Z]+|\d+`,
  then lower case, dropping a lone `s`. So `userIDs` is `user`, `id`.
- **Common words dropped from a question:** `a an the is are was be been do does did how what where
  which who when why that this these those of to in on at for from by with and or not it its as if then
  than can may must into over under out about there here use uses used using make makes made get gets
  happen happens i we you code function functions one all any each s`
- **Endings:** the first of these that leaves at least three letters is cut: `ifications ification
  ifying ifies ified ify` (leaving `if`), `ications ication ations ation ings ing`, `ies ied` (leaving
  `y`), `ers er ed es s`. A last `s` after an `s` or a `u` stays (`class`, `status`). Then a doubled last
  letter, except `l` and `s`, is halved, and a final `e` is dropped, both only from words of more than
  three letters.
- **Irregular verbs:** `sent` send, `built` build, `drawn` and `drew` draw, `ran` run, `kept` keep,
  `held` hold, `wrote` and `written` write, `found` find, `chose` and `chosen` choose, `laid` lay,
  `tries` and `tried` try.
- **The first sentence of a comment** ends at the first full stop that follows a small letter, a digit,
  `)` or a backtick and has a space after it.
- **The comment above a definition:** up to 14 lines directly above it that start with `//`, `#`, `*`,
  `/*` or `--`, or end with `*/`. Decorators, Rust attributes (`#[`, `#![`) and an `export default`
  line that is alone or ends with `(` are skipped between them; any other `export default` line is a
  definition of its own, which ends the comment.
- **Growth from the first six:** a node's priority is `1.5 ×` its own score `+ 0.5 × p × w / (1 +
  log2(1 + links) / 4)`. `p` is the score of the node it was reached from, or 0.6 times that node's
  priority if it was itself reached. `w` is 0.35 for containment, 0.4 for an import of a file, 0.3 for
  an import of a name and 1 for the rest, times 0.7 for a guess.
