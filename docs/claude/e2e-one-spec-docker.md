# Running one E2E spec in the Docker stack

**Symptom:** you need a spec's result against the real API and Postgres (a new SQL query, a view, a filter), and `make test-e2e` runs every spec, or a targeted run reports `N did not run` after unrelated `admin` failures.

**Cause:** Go tests stop at the repository interfaces, so no Go test executes SQL; only E2E does. `scripts/e2e-docker.sh` runs the whole suite, and Playwright runs a spec's project dependencies first: `chromium` depends on `chromium-setup`, which depends on all of `admin`, on `admin-assistant` (the one spec `assistant-agentic-workflow`, which runs after `admin`), on `admin-assistant-runs` (the one spec `assistant-runs`, which runs after `admin-assistant`), on `admin-assistant-waiting` (the one spec `assistant-waiting`, which runs after `admin-assistant-runs`), on `admin-item-checks` (the one spec `tests/admin/item-checks.spec.ts`, after `admin-assistant-waiting`), on `admin-item-findings` (the one spec `tests/admin/item-findings.spec.ts`, after `admin-item-checks`), on `admin-assistant-agents-dock` (the one spec `tests/admin/assistant-agents-dock.spec.ts`, after `admin-item-findings`, which makes a second agent that every admin's dock shows), on `admin-assistant-agent-runs` (the one spec `tests/admin/assistant-agent-runs.spec.ts`, after `admin-assistant-agents-dock`, which makes an agent that a transition action names) and on `admin-assistant-agents` (the one spec `tests/admin/assistant-agents.spec.ts`, after `admin-assistant-agent-runs`).

**Rule:** prove a new query with a spec under `test/e2e/tests/`, and iterate on it with the procedure below; finish with the full `make test-e2e`.

## Procedure

The E2E compose file publishes no host ports, so a stack under its own project name runs beside another session's.

```bash
C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-<you>"
$C build
$C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub model-stub serena-stub
mkdir -p /tmp/e2e-auth-<you> && chmod 777 /tmp/e2e-auth-<you>
R="$C run --rm --no-deps -v /tmp/e2e-auth-<you>:/e2e/.auth playwright"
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
- **The stubs (`test/e2e/stubs/*`) are bind-mounted, not built in.** A stub edit needs only `$C restart <name>-stub` (node reads `server.mjs` at start), with no build. That also makes a spec cheap to see fail first: run it against the old stub, edit the stub, restart, and run it again.
- **Restarting the loom stub while the database stays makes the stub reuse session IDs the database's rows still hold.** The stub numbers sessions from 1001 at every start, and the confirm lookup skips a session another row holds (`LoomSessionIDHeld`), so a spec whose start must find its session fails with `The next session couldn't start: Loom refused the request` for no reason of its own. After a stub restart that follows runs that started sessions, bring the stack down with `-v` and up again, or restart the stub only before the first run. **Convention** — a green spec that fails on a re-run.
- **After `up -d` recreates `api` (a changed `environment`, a rebuilt image), run `$C restart web`.** nginx resolved the old container's address at start, so every request answers `502 Bad Gateway` (`Create user failed (502)` from a fixture) until `web` restarts.
- **Start `worker`.** Without it, events never run: notifications, emails and repository syncs never happen.
- **Mount `.auth`.** `setup` writes the admin token to `/e2e/.auth/admin.json`; each `compose run --rm` is a new container, so without the mount the next project finds no token.
- **Name the `.auth` directory for your session (`/tmp/e2e-auth-<you>`, matching `weaver-e2e-<you>`), never a bare `/tmp/e2e-auth`.** A host path is shared by every session's stack, but each stack has its own database, so another session's `setup` run overwrites this stack's admin token and the next run logs in with a token its API doesn't know.
- **On a re-run, the `chmod 777` fails if Docker made the `.auth` directory.** A `compose run -v` whose host path is missing creates it owned by root, so `chmod` answers `Operation not permitted` and a `set -e` script stops right after `up`. The `playwright` container runs as root and writes there anyway: skip the `chmod` when the directory exists.
- **`--no-deps` skips `admin`, and with it the global settings `admin` specs leave behind.** A spec that relies on one passes in the full suite and fails here, or the reverse.
- **A spec under `tests/admin/` belongs to the `admin` project, which needs only `setup`.** Run `$R --project=setup`, then `$R --project=admin --no-deps tests/admin/<spec>.spec.ts`; `chromium-setup` is not needed.
- **The `playwright` container writes its report and test-results directories into `test/e2e/` as root.** Both are git-ignored, but `rm -rf` from the host fails with `Permission denied`; remove them with `docker run --rm -v "$PWD/test/e2e:/x" alpine rm -rf /x/playwright-report /x/test-results`.
- **A spec whose path contains `namespace` belongs to the `namespace` project, not `chromium`.** `test/e2e/playwright.config.ts` gives `chromium` a `testIgnore` of `/namespace/`, so `--project=chromium tests/.../x-namespace.spec.ts` reports `No tests found` or silently skips that file; run it with `--project=namespace --no-deps`. A spec that needs namespaces on should carry the word in its file name, so it finishes before `namespace-toggle` turns them off.
- **`--repeat-each=N` runs the repeats in parallel workers, and `serial` mode only orders a spec's tests within one repeat.** A spec that changes an instance-wide setting (as `tests/admin/github-issue-sync.spec.ts` does) fails in a repeat when another repeat's `afterEach` resets it, so add `--workers=1` to repeat such a spec.
- **In the container `BASE_URL` is `http://web:80`, and the browser's request URLs drop the default port (`http://web/…`).** A request collector that tests `req.url().startsWith(BASE_URL + '/api/...')` stays empty whatever the page sends (the host is the same, the `:80` is not), so a no-request assertion on it passes vacuously; match `new URL(req.url()).pathname`, and watch the collector catch a request in a throwaway variant of the test first.
- **A serial spec (`test.describe.configure({ mode: 'serial' })`, as `test/e2e/tests/admin/assistant.spec.ts` is) skips every test after its first failure, reported as `N did not run`.** To watch several of its tests fail against a patched build, run each with its own `-g`.
- **Playwright strips a spec's types without checking them,** so a property its helper's return type lacks runs as `undefined` and fails as a locator that matches nothing. The E2E package has no TypeScript of its own: typecheck with `web/node_modules/.bin/tsc --noEmit -p test/e2e` and read only the files you changed, since the tree has type errors elsewhere. That run needs the E2E package's own dependencies (`cd test/e2e && npm ci --ignore-scripts`): without them it stops at `TS2688: Cannot find type definition file for 'node'` and checks nothing. Delete the `node_modules` that install made before `$C build playwright`, because `test/e2e/Dockerfile` runs `COPY . .` with no `.dockerignore`. Typecheck it after merging `main` into a branch, too. Two branches that each add a helper of the same name to `test/e2e/lib/*.ts` merge without a conflict and leave both declarations. `make test` never compiles the E2E package, so it passes, but every spec then fails at load with `Identifier '<name>' has already been declared`. `tsc` reports this as `TS2451` or `TS2393` in the lib file.
- **A spec that fails before it reaches your change may fail on `main` too.** Read its `test-results/<test>/error-context.md` page snapshot for the state the page was really in, then run the same `--repeat-each=3 --retries=0` against the base commit: export it with `git archive <base> | tar -x -C <dir>` and run this procedure there under another project name.
- **The pages label a status by its workflow's display name, and translate it only while that name is the default.** `statusText` (`web/src/utils/workflowStatus.ts`) translates `workitems.statuses.<name>` when the display name is empty, the key itself, or the English label in `web/src/i18n/en.json` (what the seeded workflows store), and shows any other display name as written. A workflow whose `open` is named "Triaged" shows "Triaged" in the item page's status select, on the board and in the Activity tab, so select and assert by the workflow's name. Surfaces whose API sends no display name (Inbox, Global Items, portal tickets, the graph tooltip) show the translation of the key, else the key.

## What the gates won't tell you

A green targeted run says nothing about specs that run beside it in parallel; `make test-e2e` is still the gate.
