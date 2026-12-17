---
status: approved
item: ADEVT-642
---

# Code intelligence: a Serena service over mirror checkouts

## Intent

Agents find code faster with a language server (symbol overview, find symbol, find references)
than with text search, but Claude Code's language-server plugins run one set per session, and
that filled RAM as sessions multiplied. This item runs [Serena](https://github.com/oraios/serena)
once inside Weaver, over checkouts of the mirrored repositories, so language servers cost RAM
once per repository however many sessions ask. It is the first item of ADEVT-640:
ADEVT-643 puts API endpoints over this service, ADEVT-644 adds MCP tools, and ADEVT-645 builds
semantic search on its symbol ranges.

This item builds the service, the per-repository switch that decides which repositories it
serves, and the checkouts. It builds no API endpoint that queries Serena.

## Goals

- A compose profile `serena` starts one service that serves every repository whose
  **code intelligence** switch is on.
- Each served repository has its own read-only Serena instance over a checkout of the
  default branch's head, with dependencies installed so imports resolve.
- A checkout follows its mirror: a new head is picked up within a minute or two of the mirror
  sync, and the instance answers from the new commit after it.
- A system administrator turns the switch on and off per repository in the repositories UI.
  It is off for every repository until they do.
- The service reports each instance's state, commit and memory use.

## Non-goals

- API endpoints or MCP tools over Serena (ADEVT-643, ADEVT-644). Semantic search (ADEVT-645).
- Live instance status on the repository row. ADEVT-643 builds the API-to-Serena connection;
  until then the row shows only that the switch is on.
- Branches other than the default branch. Agents do not see their own branch's edits.
- Languages other than Go, TypeScript and Python.
- Starting instances on demand and stopping idle ones. Instances are always on; the switch
  bounds how many there are.
- Running the service in the E2E stack.

## Anti-goals (a failure even if everything else works)

- A caller of the service can change a file, run a command, or run code: Serena's editing
  tools, `execute_shell_command`, its REPL interface, memories, onboarding or project switching
  are reachable.
- The service can reach Postgres, NATS or object storage, or holds a credential that opens
  any of them, or one of the API's secrets.
- A repository's own files decide what the service runs beyond a dependency download: a
  committed `.serena/project.yml`, a package's install scripts, or a Python build backend.
- A repository nobody switched on gets a checkout, a dependency install or an instance.
- Two agents' requests interfere because they share one Serena instance across repositories.

## Constraints

Checked against Serena's documentation and config templates on 2026-12-10 (release v2.1.0):

- **Transport.** `serena start-mcp-server --transport streamable-http --port <p>` serves MCP at
  `/mcp`. It accepts only localhost connections unless `--host` says otherwise. SSE also exists.
- **One project per server.** A context with `single_project: true`, given `--project <path>`
  at startup, drops the project activation tool.
- **Serena v2 defaults to `agent_interface: REPL`**, one tool that executes Python, and its docs
  say restricting it is "not a security mechanism". The tool interface must be forced.
- **Tool set.** `fixed_tools` (global config, context or project) replaces the default tool set
  and cannot be combined with `excluded_tools` or `included_optional_tools`. `read_only: true`
  in `project.yml` disables editing tools. The `no-memories` mode removes the memory and
  onboarding tools. The tool interface is fixed for the life of a session.
- **Languages are listed per project** in `project.yml` as `language_servers`. The first listed
  is the default and the fallback. Unattended auto-detection enables only the top language.
  Every listed server starts eagerly at activation, and activation fails if any one cannot start.
- **`project.yml` has an `activation_command`** (a shell command run before the language
  backend starts, "only if the project is trusted"), and a `project.local.yml` beside it
  overrides any key.
- **Language servers.** TypeScript's is installed by Serena through npm. Python's (Pyright)
  needs `uv`/`uvx` on `PATH`. Go needs the Go toolchain and `gopls`.
  `serena download-ls-dependencies <languages>` fetches them ahead of time and is tied to the
  Serena version.
- **Data directory.** `SERENA_HOME` (default `~/.serena`) holds `serena_config.yml`, language
  server files and logs. The dashboard (`web_dashboard`) is on by default.

From Weaver:

- The worker keeps bare mirrors at `<MIRROR_DIR>/<source_repository_id>.git`, owned by root,
  and its mirror task runs every `MIRROR_POLL_INTERVAL` (default 1 minute). A mirror's `HEAD`
  names the default branch. The prune pass removes only `<uuid>.git` directories without a row
  and `.tmp-*` entries older than the fetch timeout, so any other file in `MIRROR_DIR` survives.
- A mirror is *wanted* when its repository is not deleted and is linked to a live project in
  its own namespace (`mirrorWantedSQL`, `api/internal/repository/repo_mirror.go`).
- `loom_workspace` is the precedent for a per-repository setting: a column on
  `source_repositories`, carried by `PATCH /api/v1/namespaces/{slug}/repositories/{repoId}`,
  edited in `RepositoryFormModal`.
- The web app learns that an optional service is configured from
  `GET /api/v1/settings/public` (`loom_enabled`, `assistant_available`).
- NATS in `docker-compose.yml` has no authentication, so any container on the default network
  can publish events.
- Toolchain versions live in `mise.toml`; `scripts/check-toolchain.sh` checks the `FROM golang:`
  and `FROM node:` tags of every `docker/Dockerfile.*`.
- This instance mirrors ten repositories in two namespaces, some of them Rust.
- The project's rules apply: additive API changes only, times in UTC, error keys in every
  locale file, 80% package coverage, tests at the entry point the client hits.

## Approaches

How the service learns which repositories are switched on:

| | Approach | Trade-off |
|---|---|---|
| **Picked** (owner, 2026-12-11) | **The worker writes a list into the mirrors volume.** The mirror task writes `code-intelligence.json` beside the mirrors each tick. The service already polls that read-only mount for new commits and reads the list on the same pass. | The service holds no credential and needs no route to the API, the database or NATS. A flipped switch takes up to a minute to act. |
| Rejected | **The service polls an API endpoint with its own token.** | Acts within seconds. But the container that runs dependency installs for mirrored repositories then holds an API credential, and the API gains a machine-auth route to defend. |
| Rejected | **The API pushes each change to the service.** | Instant. But the service must persist the list, and both sides need a reconcile pass after either restarts. |

Which repositories are served (owner, 2026-12-10): a per-repository switch in Weaver's UI,
over an allowlist in `.env` (bounded and safe, but edited on the host) and over "every mirror
with a supported language" (no configuration, but it installs dependencies for every
namespace's repositories and its RAM grows with every linked repository).

## Design

### Shape

```
web ──PATCH code_intelligence──▶ api ──▶ source_repositories.code_intelligence
                                                    │
worker (mirror task, each tick) ◀───────────────────┘
   └─ writes <MIRROR_DIR>/code-intelligence.json          (repomirrors volume, rw)
                         │
serena service ──────────┘ reads the list and the mirrors  (repomirrors volume, ro)
   supervisor (Go) ── one `serena` process per listed repository, on 127.0.0.1
        └─ :9140  /repos/<id>/mcp   /status   /health      (network `serena`: api only)
```

### The switch

- **Schema.** A migration from `make migrate-new name=source_repo_code_intelligence` adds
  `code_intelligence BOOLEAN NOT NULL DEFAULT false` to `source_repositories`.
- **API.** `PATCH /api/v1/namespaces/{slug}/repositories/{repoId}` accepts an optional boolean
  `code_intelligence`; absent leaves it unchanged. The source repository response gains
  `code_intelligence` everywhere `toSourceRepoResponse` is used. Both are additive.
- **Who may change it.** System administrators only. A request that sets the field from a
  caller who is not one answers 403 with the error key `code_intelligence_admin_only`, and
  changes nothing else in that request. The other fields of the `PATCH` keep their rule
  (namespace owner or admin).
- The API stores the value whether or not the service is configured: without the service the
  switch is inert.
- **Availability.** `config.LoadSerena` reads `SERENA_URL` and `SERENA_TOKEN`: both or neither,
  as `LoadGraphiti` does. When set, `GET /api/v1/settings/public` carries
  `code_intelligence_available: true`. In this item the API makes no request to the service;
  ADEVT-643 uses the URL and token.
- **UI.** `RepositoryFormModal` gains a "Code intelligence" switch with one line of help text
  saying it runs language servers over the default branch and installs the repository's
  dependencies. It renders only when `code_intelligence_available` is true and the user is a
  system administrator. `RepositorySummary` shows a small "Code intelligence" badge on a
  repository whose switch is on, to everyone who sees the row.

### The list: `<MIRROR_DIR>/code-intelligence.json`

- Written by the worker's mirror task at the start of every `Run`, before the prune, whenever
  mirroring is on. It does not depend on the `serena` profile.
- Contents: the repositories that are wanted (`mirrorWantedSQL`) and have the switch on.

  ```json
  {"version": 1, "repositories": [{"id": "<uuid>", "name": "owner/name"}]}
  ```

  `name` is the repository's `full_name`, or its catalog `name` when it has none. It is for
  logs and status only; the id is the key.
- Written to a temporary file in `MIRROR_DIR` and renamed into place, so a reader never sees
  half a file. The temporary name must not match what the prune removes (`.tmp-*`,
  `<uuid>.git`). The file is rewritten only when its contents would change.
- The format lives in one Go package that both the worker and the supervisor import.
- A failure to write it is returned from `Run` with the task's other errors and never stops
  the mirror syncs.

### The supervisor

A Go program in the `api` module (`api/cmd/serena`, logic in `api/internal/codeintel`), built
into the service's image the way `api/cmd/assistant` is built into the assistant's.

**Reconcile loop.** Every `SERENA_POLL_INTERVAL` (default 30 s) it reads the list and, for
each listed repository, the mirror's default branch and head commit, then moves each
repository toward this target:

| Situation | Action |
|---|---|
| Listed, mirror has a head, no checkout | clone, prepare, start |
| Listed, head differs from the checkout's commit | stop the instance, update the checkout, prepare, start |
| Listed, instance exited on its own | start again, with backoff |
| Not listed, or its mirror directory is gone | stop the instance, delete its checkout and instance directory |
| List missing | treat as empty |
| List unreadable or malformed | change nothing, log an error |
| Listed, mirror has no head yet | wait |

One repository is prepared at a time, so installs never run side by side. Running instances
keep serving while another repository prepares.

**States.** `preparing` (checkout or dependencies under way), `starting` (Serena launched, not
yet ready), `ready`, `error` (with a short reason; retried with backoff) and `unsupported`
(no Go, TypeScript or Python file: no instance runs).

**Checkout.** `/var/lib/serena/checkouts/<id>`:

- Created with `git clone --shared --no-checkout` from the mirror, then a detached checkout of
  the head commit. `--shared` borrows the mirror's objects through an alternates file, so the
  read-only mount is enough and the checkout costs only its working tree.
- Updated with a fetch from the mirror and a forced detached checkout of the new head.
  Untracked and ignored files (`node_modules`, `.venv`) stay, so installs are incremental.
- A checkout that git cannot update (for example, the mirror dropped objects after a
  force-push) is deleted and cloned again.
- git runs with `safe.directory=*` (the mirrors belong to root), no credential helper, no
  prompt, and no network: the only remote is the mirror's path.

**Languages.** From the checkout's tracked files: `.go` gives `go`, `.ts`/`.tsx` gives
`typescript`, `.py` gives `python`. A language counts only with at least five such files, so
one stray script does not add a language server. They are listed in descending file count, so
the most common is Serena's default.

Serena fails a whole activation when any listed server cannot start. So when an instance with
more than one language fails to become ready, the supervisor starts it again without the
least common language, and so on down to the most common one alone. The languages it dropped
are recorded in the status and logged, and the full list is tried again at the next commit.
Only a repository whose most common language cannot start is in `error`.

**Dependencies.** Run after every checkout change, each step with a timeout, in this order.
A failed step is logged and recorded in the status, and the instance still starts: symbols
work without resolved imports.

- **Go:** `go mod download` in the directory of every tracked `go.mod` that has no `vendor/`
  directory beside it.
- **Node:** in the directory of every tracked `package.json`: `npm ci --ignore-scripts` when a
  `package-lock.json` is beside it, else `npm install --ignore-scripts --no-package-lock`.
- **Python:** one virtual environment per directory that holds a tracked `pyproject.toml` or
  `requirements.txt`, made with `uv`, holding that file's dependencies only. The project
  itself is never installed or built, and source distributions are refused (wheels only), so
  no build backend runs.
- A step is skipped when none of its manifest or lock files changed between the old and new
  commit and its last run succeeded.
- Download caches (Go module cache, npm cache, uv cache) live under `/var/lib/serena/cache`
  and are shared by all repositories.

**Serena configuration.** Written by the supervisor before every start, never taken from the
repository:

- A `SERENA_HOME` per instance under `/var/lib/serena/instances/<id>`, with a
  `serena_config.yml` that sets `agent_interface: tools`, turns the dashboard and the GUI log
  window off, and registers no other project.
- A context file with `single_project: true` and
  `fixed_tools: [get_symbols_overview, find_symbol, find_referencing_symbols]`, and the
  `no-memories` mode.
- `.serena/project.yml` in the checkout, overwriting any committed one: the project name (the
  repository id), `language_servers`, `read_only: true`, `ignore_all_files_in_gitignore: true`
  and `ignored_paths` for `vendor/` and `node_modules/`. It has no `activation_command`. A
  `.serena/project.local.yml` is deleted.
- The process: `serena start-mcp-server --transport streamable-http --host 127.0.0.1
  --port <free port> --project <checkout> --context <file>`.

**Ready means verified.** After launch the supervisor speaks MCP to the instance: `initialize`,
then `tools/list`. The instance becomes `ready` only when the tool list is exactly the three
names above. Any other list is `error`, and the instance is stopped. This is the guard
against a Serena upgrade that changes a default.

**Child processes.** git, the installers and Serena run as the service's unprivileged user,
each in its own process group so a stop takes the language servers with it. Their environment
is built from scratch: `PATH`, `HOME`, the cache locations and nothing else. `SERENA_TOKEN`
never reaches a child.

### What the service answers

It listens on `:9140`. Every route but `/health` needs `Authorization: Bearer <SERENA_TOKEN>`,
compared in constant time; the supervisor refuses to start without a token.

- `GET /health`: 200 once the reconcile loop has run once.
- `GET /status`:

  ```json
  {"repositories": [{
    "id": "<uuid>", "name": "owner/name", "state": "ready",
    "branch": "main", "commit": "<sha>",
    "languages": ["go", "typescript"], "languages_dropped": ["python"],
    "dependencies": {"go": "ok", "node": "failed", "python": "skipped"},
    "rss_bytes": 1234567890, "since": "<RFC 3339 UTC>", "error": ""
  }]}
  ```

  `rss_bytes` is the resident memory of the instance's whole process group (Serena and its
  language servers), read from `/proc`. The supervisor also logs each instance's figure when
  it becomes ready and every ten minutes after.
- `/repos/<id>/mcp`: reverse-proxied to that repository's instance, streaming included. Each
  proxied response carries `X-Weaver-Commit: <sha>`, the commit the instance was started on,
  so ADEVT-643 can stamp its answers. A repository that is not `ready` answers 503 with
  `{"error": "<state>"}` and `Retry-After`; an id that is not listed answers 404.

### Image and compose

- **`docker/Dockerfile.serena`.** A Go builder stage compiles the supervisor. The runtime
  stage holds Python with `uv`, Serena at a pinned version (`ARG SERENA_VERSION`, as
  `CLAUDE_CODE_VERSION` is pinned in `Dockerfile.assistant`), the Go toolchain with `gopls`,
  Node with npm, and git, and runs `serena download-ls-dependencies` for the three languages
  at build time. Its `golang:` and `node:` tags match `mise.toml`, as
  `scripts/check-toolchain.sh` requires. It runs as an unprivileged user.
- **`docker-compose.yml`.** A `serena` service with `profiles: ["serena"]`, no published port,
  no `env_file`, and an explicit environment: `SERENA_TOKEN`, `SERENA_POLL_INTERVAL`,
  `MIRROR_DIR`. Volumes: `repomirrors:/var/lib/weaver/mirrors:ro` and a new
  `serena_data:/var/lib/serena`. A healthcheck on `/health`. A memory limit read from
  `SERENA_MEMORY_LIMIT`, with a default the builder sets from the measurement below.
- **Network.** `serena` joins only a new network, `serena`, and `api` joins both `default` and
  `serena`. The service can reach the internet (for dependency downloads) and `api:8080`
  over that network, where it holds no credential, and nothing else in the stack: not Postgres, not the unauthenticated NATS, not
  object storage, not Ollama.
- **`.env.template`.** `SERENA_URL=http://serena:9140`, `SERENA_TOKEN`, `SERENA_POLL_INTERVAL`
  and `SERENA_MEMORY_LIMIT`, commented out, with the profile name.
- **CI.** The `serena` image joins the build and push lists in `.github/workflows/ci.yml`.

### Tests

- **Handler** (`api/internal/handler`): the `PATCH` sets and clears the field as a system
  administrator; a namespace admin setting it gets 403 and nothing changes; the response
  carries the field; a request without the field leaves it alone.
  `GET /settings/public` carries `code_intelligence_available` only when configured.
- **Config:** `LoadSerena` for both set, neither set, and one without the other.
- **Repository and worker:** the enabled-and-wanted query (switch on but not linked to a
  project is left out); the list is written atomically, rewritten only on change, survives the
  prune pass, and a write failure does not stop syncs.
- **Supervisor** (`api/internal/codeintel`), against real git repositories in temporary
  directories and a stand-in `serena` executable that speaks just enough MCP:
  clone, update on a new head, re-clone after a broken checkout, removal when unlisted or the
  mirror is gone, a missing list and a malformed list, language detection and its five-file floor, dropping the least common language after
  a failed start, which install steps run and when they are skipped, the generated configuration overwriting a committed
  `.serena/project.yml` and deleting `project.local.yml`, the tool-list check failing an
  instance with an extra tool, restart with backoff, the child environment holding no token,
  the bearer check, 503 and 404 from the proxy, the `X-Weaver-Commit` header, and `/status`.
- **Web (Vitest):** the form sends `code_intelligence` only when it changed.
- **E2E** (`test/e2e/tests/projects/namespace-repositories.spec.ts`): a system administrator
  turns the switch on in the repository modal, the badge shows, and it holds after a reload;
  a namespace admin does not see the switch. The E2E API gets `SERENA_URL` and `SERENA_TOKEN`
  set so the switch is offered; no Serena service runs there.
- **The real service** is checked by hand, as the item's "done when": with the profile on and
  weaver, loom and warper switched on, each instance answers `find_symbol` through
  `/repos/<id>/mcp` for a known symbol at the default branch's head, and `/status` shows its
  memory. The steps go in a guide under `docs/claude/`.

### Docs

- `docs/ARCHITECTURE.md`: a "Code intelligence" section (the switch, the list file, the
  supervisor, the network).
- `MANUAL_INSTALL.md`: the profile, its variables, the measured memory per repository, and
  the risk: turning the switch on makes the service download that repository's dependencies
  from the internet and run language servers over its code, so turn it on only for
  repositories you trust.
- `RELEASE_NOTES.md`, and `api/CLAUDE.md` for any rule the work teaches.
- A comment on ADEVT-642 with the memory figures measured for weaver, loom and warper.

## Calls made by the designer (the owner may overrule)

1. **System administrators only may flip the switch.** The item names the risk of running
   another namespace's tooling; a namespace admin can already add any repository.
2. **A dedicated compose network** rather than the default one, because NATS has no
   authentication and the service runs repository tooling with internet access.
3. **A bearer token on the service** although only the API can reach it, as Graphiti has.
4. **A new commit stops the instance before the checkout moves**, so no answer ever comes
   from a tree in flux. The repository answers 503 while it prepares and warms up.
5. **Dependency installs go further than the item's examples:** every tracked `go.mod` and
   `package.json`, not only `web/`; `npm ci` when a lock file exists; Python environments
   without installing the project and from wheels only.
6. **A failed install does not block the instance.**
7. **`vendor/` and `node_modules/` are left out of Serena's symbol index**, so searches return
   the repository's own code.
8. **The supervisor lives in the `api` Go module**, sharing the list's format with the worker.
9. **The API accepts the switch when the service is not configured**; only the UI hides it.
10. **The badge on the row is static** ("on"), with live status left to ADEVT-643.
11. **A language needs five tracked files to count, and a start that fails drops the least
    common language and tries again** (after the builder check): one broken or stray language
    must not take a repository's working language server down with it.
12. **Rolling this out to a production install is not part of the item** (after the builder
    check). An install that runs its own copy of the compose file must add the `serena`
    service, the `serena` network and the `serena_data` volume by hand; `MANUAL_INSTALL.md`
    and the guide under `docs/claude/` say so. The "done when" check runs the built image
    against real mirrors of weaver, loom and warper, mounted read-only.

## Left to the builder

- The exact Serena release to pin (v2.1.0 was the latest checked), and confirming each flag,
  config key and tool name above against it. The tool-list check is the test of record.
- How Pyright is pointed at each Python environment, verified by a find-references that
  crosses a third-party import.
- The MCP client used for the readiness check: a few hand-written JSON-RPC calls, or an MCP
  Go library that ADEVT-643 can reuse.
- Install timeouts, backoff intervals, the free-port scheme, and how deep the manifest scan goes.
- Base image choices, and whether `GOTOOLCHAIN` may download a newer Go when a repository's
  `go.mod` asks for one.
- The default `SERENA_MEMORY_LIMIT`, from the measurement.
- The temporary file name for the list.
- Where the language-server files downloaded at image build live, so that each instance's own
  `SERENA_HOME` finds them without downloading them again (a link, a copy or a config key).
  Instances do not share one `SERENA_HOME`, because Serena rewrites `serena_config.yml`.

## Corrections made while building

The sections above are the design as approved. Building it changed or settled these points; where
they differ, this list is what the code does.

1. **Installer flags were tightened after testing against a hostile repository.** `uv venv
   --clear --no-config .venv`, then `uv pip install --python .venv --only-binary :all:
   --no-config [--no-sources] -r <manifest>` (`--no-sources` for a `pyproject.toml`). A
   requirements file with an editable (`-e`) line, in the file or in anything it includes, is
   refused, because an editable install builds the project with the backend it names whatever
   `--only-binary` says. Both npm commands carry `--git=/nonexistent/git`, so a repository with
   npm git dependencies fails its node step (`dependencies.node: failed`) and its instance still
   starts. `GOTOOLCHAIN=auto` stays: a `go.mod` asking for a newer Go downloads that toolchain.
2. **Pyright is not fetched at image build.** uv keeps the Python language server (and a Python
   it needs) under the runtime `HOME` on the `serena_data` volume, so the first Python repository
   fetches it once, at its start. gopls and TypeScript's server are in the image under
   `/opt/serena/language_servers` (read-only; `SERENA_LS_DIR`). The real run corrected how each
   instance reaches them (item 11). This settles the last "left to the builder" item.
3. **Pins** (`docker/Dockerfile.serena`): Serena 2.1.0 (`serena-agent` on PyPI), uv 0.13.0, gopls
   v0.21.1 (the newest that builds on Go 1.25). The image has no C compiler, so cgo packages do
   not type-check fully, and Python source distributions are refused anyway.
4. **`rss_bytes` and stopping cover the instance's process tree**, found by walking parent ids in
   `/proc`, not only its process group, because a language server may start a session of its
   own. Every instance's children carry a random `WEAVER_SERENA_INSTANCE` marker in their
   environment, so a language server that outlives a crashed Serena is found and killed. A process
   is signalled only when its pid and start time both match one the supervisor saw.
5. **`project.yml` also pins `agent_interface: tools`**, because a project file can override
   Serena's global interface setting. A tool list that is not exactly the three tools is an error
   at once, and is not retried with fewer languages.
6. **The supervisor keeps `instances/<id>/state.json`** (`commit`, `dependencies`), so a container
   restart starts instances from the existing checkouts without reinstalling.
7. **`code_intelligence_available` is always present** in `GET /api/v1/settings/public`, `false`
   when the service is not configured, as `loom_enabled` is.
8. **A missing list file reads as an empty list**, so every instance stops; **a malformed one
   changes nothing**.
9. **Two rules the design implied are now written down.** The API and worker run git only through
   `gitmirror`, and the supervisor only through `codeintel.Git` (its own checkouts, no network
   remote); and the supervisor builds every child's environment from scratch and overwrites the
   repository's Serena configuration. Both are in `api/internal/codeintel/CLAUDE.md`, with the
   tests that enforce them.
10. **The list's temporary file is `code-intelligence.json.new`**, which the prune leaves alone.

The first run against the real Serena 2.1.0 (natively, outside Docker, on 2026-12-11) changed
five more points and left one risk open:

11. **Language servers are linked one by one.** A link to the whole shared tree failed the first
    Python instance: Serena makes `static/<Name>` for a server it fetches itself (Pyright's is
    never fetched at build) and the tree is read-only. Each instance's
    `SERENA_HOME/language_servers` (and its `static`) is now a real directory whose entries link
    to the shared tree's.
12. **Ready means usable.** Serena serves `tools/list` while its language servers start, and keeps
    serving it when they failed. After the tool list matches, an instance with a candidate file
    must answer a `get_symbols_overview` call (with none, the tool list alone decides): the
    supervisor tries up to three tracked source files of the main language, shallowest first,
    never a tracked-but-ignored one (Serena refuses those), and counts the language servers as
    failed only when every candidate got a tool error. A failure drops the last language, as
    before.
13. **Serena trusts no project.** `serena_config.yml` sets `trusted_project_path_patterns: []`.
    By default Serena trusts every project and follows a symlink that leaves its root, so a
    symlink committed to a repository returned symbols of files outside it.
14. **Pyright gets the root `.venv` through a generated `pyrightconfig.json`.** Pyright runs under
    `uvx`, so it asks uv's interpreter, not the repository's, for its search paths, and every
    third-party import was `Unknown`. The supervisor writes `{"venvPath": ".", "venv": ".venv"}`
    at the checkout root when the installer made a root `.venv`, afresh on every preparation, and
    nothing when the repository has its own Pyright settings or tracks anything under `.venv`.
    A repository whose virtual environments are all in subdirectories gets no resolution of
    third-party Python imports; symbols inside the repository still resolve.
15. **The first unscoped `find_symbol` is slow.** About 83 s on this repository (Serena opens
    every file of every language to answer a name with no path), about a second after that. A
    client of the service needs a timeout that allows for it.
16. **Residual risk: switched-on repositories can read each other.** Serena's own file access
    stays in each checkout (item 13), but the language servers read what a repository's build
    configuration names (shown for a wheel's `.pth` file; a Go `replace` with an absolute path and
    a tsconfig path are the same kind, not tried), including another switched-on repository's
    checkout. Nothing isolates two switched-on repositories from each other.
    `MANUAL_INSTALL.md` says to switch on
    only repositories whose committers may read all the others.

The final review of the whole branch changed these points:

17. **The mirror directory is 0755.** `gitmirror` made a new mirror with `os.MkdirTemp` (0700,
    kept by the rename), so the service, which runs as uid 10001, could read no mirror and every
    repository ended in `error`. `Ensure` now opens a new mirror and `Fetch` an older one
    (`mirrorDirMode`, also the mode of the mirror directory's parent when `Ensure` creates it).
18. **Tracked symlinks arrive as plain files.** `Git.env` sets `core.symlinks=false`, so a
    tracked `node_modules -> ../<other checkout>` or `.venv -> ../../cache` cannot send `npm ci`
    or `uv venv --clear` to another checkout, the cache or the home. The installer also refuses
    a step whose directory (or one above it), `node_modules` or `.venv` is a symlink. Git also
    runs with `core.hooksPath=/dev/null`, `core.fsmonitor=false` and `GIT_ALLOW_PROTOCOL=file`.
19. **The compose service has `init: true`** (without it the supervisor would be PID 1 and
    would not reap the language servers reparented to it), `cap_drop: [ALL]`, `no-new-privileges`, and a
    `start_period` of ten minutes so a cold first pass shows "starting", not "unhealthy" (`/health`
    still answers 503 until the first pass ends). The supervisor also makes itself non-dumpable
    (`PR_SET_DUMPABLE`), so a child of the same user cannot read `SERENA_TOKEN` from its
    `/proc/<pid>/environ`; that does not hold against root or `CAP_SYS_PTRACE`. Docker's init
    (pid 1 with `init: true`) and any `docker exec` process (the health check, a `compose exec`
    shell) carry the token in a dumpable environment, so a process in the container can read it
    there. That grants nothing it cannot already reach: every instance listens on `127.0.0.1`
    without authentication and every checkout is a file the same user reads; the token opens
    only the supervisor, on the `serena` network.
20. **A repository with no supported language runs no installer**, and **a checkout that Sync
    had to clone again reinstalls everything** instead of carrying the last result forward.
21. **The empty trust list also pins tsserver.** Serena 2.1.0's TypeScript server runs the
    repository's own `node_modules/typescript` for a trusted project; for an untrusted one it
    uses its own copy, so item 13 carries more than the symlink case.
22. **A dev stack can reach what it publishes.** The service is isolated from the production
    compose file's services, which publish only `web`; `docker-compose.override.yml` publishes
    Postgres, NATS, MinIO, graphiti, Ollama and Mailpit on every interface, and the service reaches those through
    the network's gateway. Documented, not changed.
