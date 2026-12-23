# CLAUDE.md

Weaver is a self-hosted task and ticket management system, forked from Taskwondo ([`NOTICE.md`](NOTICE.md)): a Go REST API and worker (`api/`), a React frontend (`web/`), a stdio MCP server (`mcp/`), a Claude Desktop MCP bundle (`mcpb/`), Playwright E2E tests (`test/e2e/`) and the repo's developer tools (`tools/`).

## Where to look

| What | Where | How far to trust it |
|---|---|---|
| Rules for changing a package | its `CLAUDE.md` (`api/CLAUDE.md`, `api/internal/database/CLAUDE.md`, `api/internal/workers/CLAUDE.md`, `mcp/CLAUDE.md`, `web/CLAUDE.md`, `test/e2e/CLAUDE.md`, `tools/CLAUDE.md`), which loads when you work in its subtree | kept with the code; the lint checks its shape |
| How the pieces fit: layout, async events, semantic search, ports, object storage | [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | the lint checks its links, paths and test names, never the prose; re-check that with [`docs/claude/auditing-claude-md-currency.md`](docs/claude/auditing-claude-md-currency.md) |
| Procedures and traps (adding an event, a locale, a page; E2E on the dev server) | [`docs/claude/INDEX.md`](docs/claude/INDEX.md) | each guide names its gates |
| Dev setup, toolchain pins, mise | [`README_DEV.md`](README_DEV.md) | maintained by hand |
| Installing and running Weaver | `README.md`, `MANUAL_INSTALL.md` | for users |
| Every Make target | `make help` | generated from the Makefile's `##` comments |
| Silo migration runbook | `docs/minio-to-silo-migration.md` | for operators |
| Unbuilt designs | `docs/specs/oauth.md` (an OAuth authorization server), `docs/specs/remote_mcp.md` (a remote MCP server) | `status: draft`; the OAuth *login* that exists today (Discord, Google, GitHub, Microsoft) is a different feature |
| Release notes | `RELEASE_NOTES.md` | |

## Always / Never

- **Ask before making a breaking API change, and deprecate instead: keep the old param working, log a warning, and reject a request that uses both old and new params with 400.** The web app, `mcp/`, the MCPB bundle and users' scripts all call the API and break at runtime, not compile time. **Convention** — clients that fail for users after a release.
- **Change a toolchain version only in `mise.toml`, change every file `scripts/check-toolchain.sh` checks in the same commit, and run `mise lock` after.** `*/go.mod`, `docker/Dockerfile.*`, `.github/workflows/ci.yml` and `mise.lock` also declare versions. **Enforced** by `scripts/check-toolchain.sh` (`make check-toolchain`, a prerequisite of every build and test target); **Convention** for an npm or air bump, which also needs its hash in `npmHashes`/`airHashes` in `flake.nix` — `nix develop` fails until it has one, and no `make` target or CI job evaluates the flake.
- **Run Go, Node and npm through a `make` target or `mise exec -- <cmd>` unless the shell has mise activated (`make setup-shell`).** Only `make` targets put the pinned tools on `PATH`; a bare `cd api && go test ./...` uses whatever is installed. **Convention** — a build that passes on your toolchain and fails on the pinned one.
- **Never add a `Co-Authored-By` trailer to a commit message.** **Enforced** by `.githooks/commit-msg`, which rejects it case-insensitively wherever `make setup` has set `git config core.hooksPath .githooks`.
- **Add a work item field (like priority or complexity) in every place [`docs/claude/adding-a-work-item-field.md`](docs/claude/adding-a-work-item-field.md) lists, across `api/`, `web/` and `mcp/`.** The places share no compiler, and a missed one fails silently: a saved search that drops the field, a prompt placeholder that renders empty, an assistant or agent that can't see it, an unset sort value that repeats items across pages. **Convention** — a field that works on the item page and nowhere else.
- **Keep the object-storage names `minio`, `minio-init`, `MINIO_*` and `storage.NewMinIOStorage`, though the image is Silo (`pgsty/silo`).** Existing installs' volumes and `.env` files depend on them. **Convention** — an upgrade that loses users' stored files.
- **Bump `pgsty/silo` and `pgsty/mc` by tag and digest, all four pins together across `docker-compose.yml` and `docker-compose.e2e.yml`, then run `make test-storage-migration` (needs `docker login ghcr.io` for the private MinIO mirrors).** A digest wins over its tag, so a half-bumped pin runs a version the tag doesn't name. **Convention** — dev, E2E and production on different storage versions.
- **Store and send times in UTC; convert to the user's timezone only in the frontend.** **Convention** — times shifted twice.
- **Draw HTML an agent session wrote only through `mockupFrameProps` (`web/src/utils/agentMockup.ts`), and never end a session's row on a 404 from a loom route older looms lack.** A blob URL (it opens in a tab on the app's origin), `allow-same-origin` or a frame without the policy tag (the page may then fetch the API or any host) breaks the sandbox with every test but the sandbox spec green, and `relayError` reads such a 404 as the session gone. **Enforced** by `web/src/utils/agentMockup.test.ts` and `TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive`; guides: [`docs/claude/session-written-html.md`](docs/claude/session-written-html.md), [`docs/claude/agent-chat-sends.md`](docs/claude/agent-chat-sends.md).
- **Read loom's integration stream only through the API's feed (`AgentSessionService.RunFeed`), one connection per API process, never per request or per browser; and end no session row on anything it says or answers.** Loom allows 4 streams per token and ends the oldest when a fifth opens, and a 404 there is an older loom. **Enforced** for the feed by `TestAgentFeed_ManySubscribersShareOneStream` and `TestAgentFeed_UnsupportedAndGoneEndNothing`; **Convention** for a new `LoomStreamer` caller, which neither test sees.
- **Resolve an agent for a chat, a run or a session only through `AssistantAgentService.In(place)`, never the whole service,** unless the code names both places on purpose, as `TransitionActionService` does. The whole service sees every agent and satisfies the same interfaces, so a caller handed it compiles: a session agent reaching chat code has no runner tool set, so a turn that starts a process is refused with `assistant_runner_outdated`, which names the wrong cause; a chat agent reaching a session start sends its chat tool set as the session's `WEAVER_TOOLSET` and its instructions as the session's role. **Enforced** for the pieces: `TestPlacedAgents_OtherPlaceIsUnknown` pins `PlacedAgents` itself, `TestAssistantHandler_Agents_LeavesSessionAgentsOut` the dock's list and `TestTransitionActionHandler_Options_AgentsAreChatAgents` the action options' filter. **Convention** for the wiring in `api/cmd/server/main.go` and `api/cmd/worker/main.go`, where a dropped `.In(...)` fails no test, and for a new caller; guide: [`docs/claude/assistant-agents.md`](docs/claude/assistant-agents.md).
- **Send a phone notification only through `PushService` (`Notify`, or `SendTest` for the test route), for a wait already claimed (the check's claim in the database, or a chat approval's once-per-stretch mark), keep `web/public/sw.js` free of a `fetch` handler, and keep `Notification.requestPermission()` the first call in `turnOnPush` (`web/src/utils/pushDevice.ts`).** A send before its claim buzzes twice after a crash; another sender skips the push-service host list and posts to a URL a user chose; a `fetch` handler lets an old worker serve an old app; an `await` before the permission call stops the iPhone's prompt, with no error. **Enforced** for the once-only claim by `TestDB_ClaimDueWaits_OnceEach` and `TestDB_ClaimDueAttention_OnceEach`, for the host list by `TestSender_RefusesUnlistedHost` and for the worker by `web/src/pwa/sw.test.ts`; **Convention** for claiming before sending (no test sees a send before its claim) and for the permission call (E2E's stubbed browser grants it wherever it is called) — guides: [`docs/claude/feed-push-notifications.md`](docs/claude/feed-push-notifications.md), [`docs/claude/web-push-on-iphone.md`](docs/claude/web-push-on-iphone.md).

## Verification

- `.env` is required: copy `.env.template`, or let `make setup` generate it (through `install.sh`).
- **In a git worktree, give `.env` its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT` before starting services.** Compose names the project from `.env`, so a copied file shares the main checkout's containers and database, and a branch's migrations land there. **Convention** — guide: [`docs/claude/worktree-dev-stack.md`](docs/claude/worktree-dev-stack.md).
- **Before a pull request, merge `main` into the branch and run the gates on the merged tree, even when git reports no conflict.** Two branches can each take the next migration number, the same bytes of a size budget (`api/CLAUDE.md`, the MCP definitions' size target) or a template that a golden file pins, and none of those is a textual conflict. **Convention** — an API that stops at startup on a duplicate migration version once the branch lands; guide: [`docs/claude/merging-main-before-a-pull-request.md`](docs/claude/merging-main-before-a-pull-request.md).
- `make test` runs `test-api` (`go test ./... -v -race -cover`), `test-mcp`, `test-web` (`npm ci`, eslint, Vitest, `tsc -b && vite build`), `lint-docs` and `lint-ci`.
- One Go package or test: `cd api && mise exec -- go test ./internal/handler/... -v -race`, or `-run TestName` for one test.
- Frontend lint and typecheck alone: `cd web && npm run lint`, `cd web && npm run typecheck` (`make test-web` runs both).
- E2E: `make test-e2e` runs the full suite in Docker; the dev server is for targeted specs only ([`docs/claude/e2e-dev-server.md`](docs/claude/e2e-dev-server.md)).
- Migrations: `make migrate-new name=<snake_case>` creates the next numbered up/down pair; migrations also run on API startup, and `make migrate` runs them with `.env` sourced.
- Docs: `make lint-docs` runs `tools/claudemd`'s tests and the lint; `cd tools && go run ./claudemd -root .. -v` shows each CLAUDE.md's budget headroom, and `-idents` the backticked symbols no source file holds (failing only under `WEAVER_CLAUDEMD_STRICT=1`).
- CI: `.github/workflows/ci.yml` (Go, frontend, E2E, images, releases) skips pushes that change only `docs/**` or Markdown; `.github/workflows/docs.yml` runs the docs lint on every push and pull request to `main`.

## Tests

- **Test at the entry point the real client hits.** A service test skips the handler's validation, auth checks and response shaping, and a hook test skips the page: a bug a request can trigger needs a handler test that sends that request, and a bug visible in the UI needs an E2E test of the UI flow. **Convention** — a regression test that passes while the bug ships.
- **Hold each package to 80%+ coverage**, skipping only paths that need disproportionate machinery (transactional boundaries, platform-specific code), with the reason in the test file. **Convention** — untested paths with no recorded reason.
- **Run a `Makefile` recipe line that pipes a test command into `tee` under `bash -o pipefail -c '…'`, as `test-api` does.** Make runs recipe lines with `/bin/sh`, where a pipeline exits with its last command's status, so the target, and the CI job that calls it, pass over failing tests. **Convention** — a green CI over a red suite.
- Per-tree test patterns are in `api/CLAUDE.md` (in-package mocks, `httptest`, chi wiring), `mcp/CLAUDE.md` (tool handlers against an `httptest` API), `web/CLAUDE.md` (Vitest without a DOM) and `test/e2e/CLAUDE.md` (fixtures and project order).

## Commits

- **Prefix the message with the work item's display ID in brackets (`[TF-141]`, `[PROJ-23]`) when one is provided.** The display ID format is `<PROJECT_KEY>-<NUMBER>`. **Convention** — commits that can't be traced to their item.
- **Commit a rule with the work that taught it.** `CLAUDE.md` is per worktree, so a rule reaches `main` only when its branch merges. **Convention** — the same lesson learned twice.

## Claude Code automation

- **Skills:** none
- Nothing is checked in under `.claude/`; the lint refuses a `.claude/CLAUDE.md` or a `.claude/rules/` dir, which would load without its checks. A CLAUDE.local.md is personal: the lint leaves it alone, so keep it out of commits.
- Explore and Plan subagents load no CLAUDE.md. When delegating to them, restate in the prompt the rules of the files they touch. General-purpose subagents load the files.

## Conventions for CLAUDE.md files

- **Self-sufficiency.** Every rule states inline the minimum context needed to apply it correctly. Don't write phrases that send the reader to another file for the rule itself: they rot, and `CLAUDE.md` is auto-loaded where `README_DEV.md` and `docs/` are not.
- **Rules vs facts.** `CLAUDE.md` holds *rules* (what must or must not happen when modifying code). Facts (what a package is, its structure, its API) go in [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md), setup facts in `README_DEV.md`, user-facing ones in `README.md`. Duplicating a critical fact that drives a rule is the right cost.
- **Procedures live in `docs/claude/`.** If a rule needs more than ~3 lines of supporting context, write a procedure at `docs/claude/<task>.md`, list it in `docs/claude/INDEX.md`, and link it from the rule.
- **Rule shape.** What to do, in bold; why, in one clause; what breaks and how silently; then **Enforced** by a named test or script, or **Convention** with the silent wrong result. Present tense. Name, don't count. Name the file that pins a config value or tool version instead of restating it. Write paths from the repo root or beside the doc. History stays in git.
- **Package files.** The first line is `# <dir path>`, then a fact line, then `## Rules when modifying this package` (`###` subsections allowed).
- **Coverage.** A package `CLAUDE.md` covers its subtree. Every Go package dir (under `api/`, `mcp/` and `tools/`) and every npm package dir (`web/`, `test/e2e/`) needs one there or in a parent below the root, or an exemption with a reason in `repoConfig` (`tools/claudemd/lint.go`).
- **Size budgets.** Root `CLAUDE.md` ≤150 lines and 16,000 bytes; package `CLAUDE.md` ≤100 lines and 20,000 bytes; no line over 1,200 bytes. **Enforced** by `TestRepo_ClaudeMDStructure` (`tools/claudemd/repo_test.go`). Check the headroom before planning rule additions, and move context into a guide rather than raise a budget.
- **The lint checks structure, not truth.** It catches a path, a Go test name or a file-and-symbol reference that no longer resolves, but a moved symbol named plainly, a count, or a rule that is no longer true passes it forever. Re-run it after merges, and re-verify with [`docs/claude/auditing-claude-md-currency.md`](docs/claude/auditing-claude-md-currency.md).
- **A rule broken twice becomes a test**: [`docs/claude/adding-an-enforce-test.md`](docs/claude/adding-an-enforce-test.md). Then flip the rule to **Enforced**.
- Repo lessons go in `CLAUDE.md` files and `docs/claude/`, never in Claude's personal memory, which holds user preferences, status and machine notes only.

## Updating docs/claude/

Before ending the turn on non-trivial work, evaluate: did I (or the user) discover a fact worth recording for future sessions? Did I make a mistake whose rule isn't captured anywhere yet? Did a workflow take longer than it should have because the path wasn't documented?

If yes, write or extend a file in `docs/claude/`, add it to [`docs/claude/INDEX.md`](docs/claude/INDEX.md), and commit it as part of the work. Bar: "a future session would have done better with this knowledge." If unsure, skip: undocumented beats noise.
