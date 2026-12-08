# Running one E2E spec in the Docker stack

**Symptom:** you need a spec's result against the real API and Postgres (a new SQL query, a view, a filter), and `make test-e2e` runs every spec, or a targeted run reports `N did not run` after unrelated `admin` failures.

**Cause:** Go tests stop at the repository interfaces, so no Go test executes SQL; only E2E does. `scripts/e2e-docker.sh` runs the whole suite, and Playwright runs a spec's project dependencies first: `chromium` depends on `chromium-setup`, which depends on all of `admin` and on `admin-assistant` (the one spec `assistant-agentic-workflow`, which runs after `admin`).

**Rule:** prove a new query with a spec under `test/e2e/tests/`, and iterate on it with the procedure below; finish with the full `make test-e2e`.

## Procedure

The E2E compose file publishes no host ports, so a stack under its own project name runs beside another session's.

```bash
C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-<you>"
$C build
$C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub
mkdir -p /tmp/e2e-auth && chmod 777 /tmp/e2e-auth
R="$C run --rm --no-deps -v /tmp/e2e-auth:/e2e/.auth playwright"
$R --project=setup
$R --project=chromium-setup --no-deps
$R --project=chromium --no-deps tests/workitems/<spec>.spec.ts
$C down -v --rmi local --remove-orphans
```

Run it through `loom job run`; the build takes a few minutes, each spec run seconds.

## Traps

- **`make test-e2e` always uses the compose project `weaver-e2e` and starts with `down -v`.** Two worktrees running it at once tear down each other's stack mid-suite. Under loom, submit it with `--lock weaver-e2e` so runs take turns; the per-spec stack above, under its own project name, needs no lock.

- **The build copies the worktree as it is.** `docker/Dockerfile.web` runs `tsc -b`, so an unfinished edit anywhere in `web/` fails the build of an API-only spec. Get `npm run typecheck` green first.
- **To iterate, keep the stack up and rebuild only what changed.** The `playwright` image copies `test/e2e/` at build time (only `test-results/` and `playwright-report/` are mounted), so a spec edit needs `$C build playwright`, and a `web/` edit needs `$C build web && $C up -d --wait web`; the database and the `.auth` login carry over, so `setup` and `chromium-setup` need not run again. Don't edit `web/` while a build is copying it: a RED run built mid-edit tests the half-made fix.
- **That includes `web/node_modules`.** There is no `.dockerignore`, so `COPY web/ .` lays the worktree's `node_modules` over the image's `npm ci`. Running `make test` (whose `test-web` runs `npm ci`) or any `npm ci` in the same worktree during the build truncates files mid-copy: the build fails in `tsc` with `SyntaxError: Invalid or unexpected token` inside `typescript/lib/_tsc.js`. Run the two one after the other, never side by side.
- **After `up -d` recreates `api` (a changed `environment`, a rebuilt image), run `$C restart web`.** nginx resolved the old container's address at start, so every request answers `502 Bad Gateway` (`Create user failed (502)` from a fixture) until `web` restarts.
- **Start `worker`.** Without it, events never run: notifications, emails and repository syncs never happen.
- **Mount `.auth`.** `setup` writes the admin token to `/e2e/.auth/admin.json`; each `compose run --rm` is a new container, so without the mount the next project finds no token.
- **`--no-deps` skips `admin`, and with it the global settings `admin` specs leave behind.** A spec that relies on one passes in the full suite and fails here, or the reverse.
- **A spec under `tests/admin/` belongs to the `admin` project, which needs only `setup`.** Run `$R --project=setup`, then `$R --project=admin --no-deps tests/admin/<spec>.spec.ts`; `chromium-setup` is not needed.
- **The `playwright` container writes its report and test-results directories into `test/e2e/` as root.** Both are git-ignored, but `rm -rf` from the host fails with `Permission denied`; remove them with `docker run --rm -v "$PWD/test/e2e:/x" alpine rm -rf /x/playwright-report /x/test-results`.
- **A spec whose path contains `namespace` belongs to the `namespace` project, not `chromium`.** `test/e2e/playwright.config.ts` gives `chromium` a `testIgnore` of `/namespace/`, so `--project=chromium tests/.../x-namespace.spec.ts` reports `No tests found` or silently skips that file; run it with `--project=namespace --no-deps`. A spec that needs namespaces on should carry the word in its file name, so it finishes before `namespace-toggle` turns them off.

- **`tests/workitems/agent-session.spec.ts` › "start an agent, answer its question…" flakes, on `main` too.** It times out after 15 s waiting for the first turn ("I read the item and have a question…") because the page is still on the Comments tab: the session started (the header shows the Needs you badge), but the Agent tab never opened. `StartAgentModal` opens it from a per-call `start.mutate(vars, { onSuccess })`, and the hook's `onSettled` (`useStartAgentSession` in `web/src/hooks/useAgentSession.ts`) first waits for the session refetch, which turns `AgentButton` into the badge and unmounts the modal; TanStack Query skips a per-call callback once its component has unmounted. `main` at `6514913` failed 1 of 3, and `9363547` 3 of 3, with `--repeat-each=3 --retries=0`. Before blaming your change, check the failure snapshot for the Comments tab, or run the same repeat against the base commit: export it with `git archive <base> | tar -x -C <dir>` and run this procedure there under another project name.

## What the gates won't tell you

A green targeted run says nothing about specs that run beside it in parallel; `make test-e2e` is still the gate.
