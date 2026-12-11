# Checking the Serena service against real mirrors

**Symptom:** you changed the Serena image (`docker/Dockerfile.serena`), a pin, the files the supervisor writes for Serena, or an installer command, and every test passes; or you need to know what the service costs in memory for real repositories; or an instance sits in `starting` or `error` on a real repository.

**Cause:** `api/internal/codeintel`'s tests run the supervisor against a stand-in `serena` (`testdata/fakeserena`) that answers just enough MCP, and against real git repositories in temporary directories. Nothing in them builds the image, starts the real Serena or a real language server, downloads a dependency, or measures memory. A Serena release that rejects the generated Serena project file, a language server that does not start, a Pyright that cannot see its virtual environment and a container limit that is too small pass every test.

**Rule:** run the built image over real mirrors, read-only, in a compose project of its own, and run the checks below before calling a change to the service done.

## Procedure

Work in a scratch directory outside the worktree. Nothing here writes to the running install's volumes.

1. **Check the disk first.** The image, a working tree per repository and their dependencies (Go modules, `node_modules`, virtual environments, the language servers) take several GB: `df -h` on the Docker root and `docker system df`. Build the image through loom's queue, in the foreground: `loom job run --mem 4 --io -d "serena image" -- docker compose -p weaver-serena-check build serena`.
2. **Give the scratch project its own `.env`.** Compose interpolates the whole file, so variables written `${VAR:?required}` (the Postgres ones) must have a value even though only `serena` starts; throwaway values are enough. Set `SERENA_TOKEN` to a throwaway too (`openssl rand -hex 32`), never the running install's. Run every `docker compose` command below with `-p weaver-serena-check --env-file <scratch .env>`.
3. **Fill a fresh `repomirrors` volume from the live one, read-only.** Create the volume by starting nothing: `docker volume create weaver-serena-check_repomirrors`. Find the live volume with `docker volume ls | grep repomirrors`, and each repository's id (the mirror's directory is `<id>.git`) from the repositories page or the API. Then for each of the three, weaver, loom and warper:

   ```sh
   docker run --rm -v <live volume>:/src:ro -v weaver-serena-check_repomirrors:/dst alpine \
     cp -a /src/<id>.git /dst/
   ```

   Write the list by hand, exactly as the worker would (`code-intelligence.json`, mode 0644 so the service's user reads it), with those ids:

   ```json
   {"version": 1, "repositories": [{"id": "<weaver id>", "name": "weaver"}, {"id": "<loom id>", "name": "loom"}, {"id": "<warper id>", "name": "warper"}]}
   ```

4. **Start only the service:** `docker compose … up -d --no-deps serena`. Watch `docker compose … logs -f serena` for `serena supervisor listening`, each repository's dependency steps, and `serena is ready`. The first Python repository also fetches Pyright, so it takes longer.
5. **Check the service answers (done when).** From a container on the scratch project's `serena` network (`weaver-serena-check_serena`), with `Authorization: Bearer <token>`:
   - `GET http://serena:9140/status` shows all three `ready` at their mirror's head (`git --git-dir=<mirror> rev-parse HEAD`) with the languages you expect: weaver `go` and `typescript`; loom `go` and, if it has five Python files, `python`; warper `python`. `languages_dropped` is empty, and `dependencies` shows no `failed` you cannot explain.
   - Through `POST http://serena:9140/repos/<id>/mcp`, speak MCP: `initialize` (send `Accept: application/json, text/event-stream` and keep the `Mcp-Session-Id` response header), the `notifications/initialized` notification, then tools/list and tools/call. The tool list returns exactly `get_symbols_overview`, `find_symbol` and `find_referencing_symbols`. Call `find_symbol` for a symbol that exists in each repository (weaver: `MirrorTask`; pick one in each of loom and warper from their mirrors) and `find_referencing_symbols` for one that is used across a dependency import. The tool's `inputSchema` in the tools/list answer names its parameters. Every response carries `X-Weaver-Commit`.
   - A request without the token is 401.
6. **Check a head move.** Move a mirror's default branch back one commit with the volume mounted read-write, in a container that has git (`alpine/git`, with `--entrypoint git`):

   ```sh
   docker run --rm -v weaver-serena-check_repomirrors:/m --entrypoint git alpine/git \
     -c safe.directory='*' --git-dir=/m/<weaver id>.git update-ref refs/heads/<default branch> <default branch>~1
   ```

   Read the default branch from the mirror's `HEAD` (`symbolic-ref HEAD`) and write down the commit you moved it from. Within `SERENA_POLL_INTERVAL` the repository goes `preparing`, then `starting`, then `ready` at the older commit, and `/repos/<id>/mcp` answers 503 with `Retry-After` in between. Put the ref back with `update-ref` and the saved commit and watch it return.
7. **Check isolation.** Inside the container (`docker compose … exec serena sh`):
   - `getent hosts postgres nats minio` prints nothing: none resolves, because the container is on the `serena` network alone.
   - No child holds the token. The supervisor (pid 1) holds `SERENA_TOKEN` by design, so look at everything else: `for p in /proc/[0-9]*; do [ "${p#/proc/}" = 1 ] && continue; tr '\0' '\n' < $p/environ 2>/dev/null | grep -l '^SERENA_TOKEN=' >/dev/null && echo "token in $p"; done` prints nothing, while the same loop for `WEAVER_SERENA_INSTANCE` finds each Serena process and its language servers.
8. **Record memory.** For each repository, note `rss_bytes` from `/status` once it is `ready` and again after the queries of step 5, and the container's total from `docker stats --no-stream`. The supervisor also logs `serena memory` with `rss_bytes` when an instance becomes ready and every ten minutes. Put the figures in the table in `MANUAL_INSTALL.md` (the section for the `serena` profile, where `<!-- measured figures: pending the first real run (ADEVT-642) -->` marks the place), set the `SERENA_MEMORY_LIMIT` default in `docker-compose.yml` to the three-repository total plus headroom rounded up to a whole GB, and change the line in `.env.template` to match.
9. **Tear the check down:** `docker compose -p weaver-serena-check --env-file <scratch .env> down -v`. The project name keeps `-v` to the scratch volumes; never run it under the running install's project name.

## Traps

- **The first start of a repository is slow, and a slow start can drop a language.** Dependencies download, and the first Python repository fetches Pyright and its interpreter into the `serena_data` volume. A start attempt that is not ready within five minutes (`readyTimeout`) counts as a failed start, so the supervisor retries it without the least common language and records it in `languages_dropped`. If `python` is dropped on the first run, look at the log before blaming the image, then let the commit move or restart the service and check again once Pyright is cached.
- **Python's language server is not in the image.** Go's (`gopls`) and TypeScript's are under `/opt/serena/language_servers`, read-only, and each instance's `SERENA_HOME/language_servers` links to it; Pyright is the one fetched at run time, so a check with no internet access fails for Python, besides every dependency download.
- **The image has no C compiler.** cgo packages do not type-check fully, so a `find_referencing_symbols` through a cgo import proves nothing either way; pick an import that is pure Go, TypeScript or Python.
- **A mirror's default branch is its `HEAD`, not `main`.** Moving the wrong ref changes nothing the supervisor reads.
- **Mirrors belong to root and the service runs as uid 10001.** The service reads them with git's `safe.directory=*`, set through `GIT_CONFIG_COUNT`; a copy that loses read permission (`cp` without `-a`) shows up as an `error` with a git message, not as a missing repository.
- **A failed dependency step is not a failed instance.** `dependencies.node: failed` with `state: ready` is correct for a repository with npm git dependencies (the installer points npm at a git that does not exist) and for any install that needs the network; check the log's `dependency step failed` line for the reason.
- **Use the scratch token and project name every time.** The live install's token in a scratch `.env`, or `down -v` under its project name, reaches the live service or its volumes.

## What the gates won't tell you

`make test-api` and the `codeintel` package's coverage say the supervisor behaves against a stand-in Serena. They do not say the image builds with its pins, that Serena 2.1.0 accepts the generated config and the context file, that the language servers start, that Pyright resolves a third-party import, or how much memory three repositories take. `make lint-docs` checks that this guide's links and test names resolve, not that a command in it works.
