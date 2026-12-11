# Checking the Serena service against real mirrors

**Symptom:** you changed the Serena image (`docker/Dockerfile.serena`), a pin, the files the supervisor writes for Serena, or an installer command, and every test passes; or you need to know what the service costs in memory for real repositories; or an instance sits in `starting` or `error` on a real repository, or answers `ready` and fails every call, or a Python import is `Unknown`.

**Cause:** `api/internal/codeintel`'s tests run the supervisor against a stand-in `serena` (`testdata/fakeserena`) that answers just enough MCP, and against real git repositories in temporary directories. Nothing in them builds the image, starts the real Serena or a real language server, downloads a dependency, or measures memory. A Serena release that rejects the generated Serena project file, a language server that does not start, a Pyright that cannot see its virtual environment, a read-only language-server tree Serena cannot write into and a container limit that is too small pass every test.

**Rule:** run the real service over real mirrors, read-only, in a project or scratch directory of its own, and run the checks below before calling a change to the service done. The image needs the image route; a Serena version, a generated file or an installer command can be checked natively, without Docker (the second procedure below).

## Procedure (the image)

Work in a scratch directory outside the worktree. Nothing here writes to the running install's volumes. Every `docker compose` command below is written `$COMPOSE`, set once to `docker compose -f <worktree>/docker-compose.yml -p weaver-serena-check --env-file <scratch>/.env`: the `-f` is needed because you run from the scratch directory, and it makes the build context `./api` resolve against the worktree.

1. **Check the disk first.** The image, a working tree per repository and their dependencies (Go modules, `node_modules`, virtual environments, the language servers) take several GB: `df -h` on the Docker root and `docker system df`.
2. **Give the scratch project its own `.env`**, before anything else uses compose. Compose interpolates the whole file, so variables written `${VAR:?required}` (the Postgres ones) must have a value even though only `serena` starts; throwaway values are enough. Set `SERENA_TOKEN` to a throwaway too (`openssl rand -hex 32`), never the running install's.
3. **Build the image** through loom's queue, in the foreground: `loom job run --mem 4 --io -d "serena image" -- docker compose -f <worktree>/docker-compose.yml -p weaver-serena-check --env-file <scratch>/.env build serena` (loom runs the words without a shell, so `$COMPOSE` is written out).
4. **Fill a fresh `repomirrors` volume from the live one, read-only.** Create the volume: `docker volume create weaver-serena-check_repomirrors`. Find the live volume with `docker volume ls | grep repomirrors`, and each repository's id (the mirror's directory is `<id>.git`) from the repositories page or the API. Then for each of the three, weaver, loom and warper:

   ```sh
   docker run --rm -v <live volume>:/src:ro -v weaver-serena-check_repomirrors:/dst alpine \
     cp -a /src/<id>.git /dst/
   ```

   `cp -a` keeps the source's mode, and a live mirror made before the 0755 fix is 0700: the service (uid 10001) cannot read it and the repository goes `error` with "permission denied". Run `chmod 755 /dst/<id>.git` on each copied mirror (inside the same container, after the `cp`), or wait for the live worker's next fetch to open it and copy again.

   Write the list by hand, exactly as the worker would (`code-intelligence.json`, mode 0644 so the service's user reads it), with those ids:

   ```json
   {"version": 1, "repositories": [{"id": "<weaver id>", "name": "weaver"}, {"id": "<loom id>", "name": "loom"}, {"id": "<warper id>", "name": "warper"}]}
   ```

5. **Start only the service:** `$COMPOSE up -d --no-deps serena`. Watch `$COMPOSE logs -f serena` for `serena supervisor listening`, each repository's dependency steps, and `serena is ready`. The first Python repository also fetches Pyright, so it takes longer.
6. **Check the service answers (done when).** From a container on the scratch project's `serena` network (`weaver-serena-check_serena`), with `Authorization: Bearer <token>`:
   - `GET http://serena:9140/status` shows all three `ready` at their mirror's head (`git --git-dir=<mirror> rev-parse HEAD`) with the languages you expect: weaver `typescript`, `go` and `python` (its 14 tracked `.py` files clear the five-file floor); loom `go` and, if it has five Python files, `python`; warper `python`. `languages_dropped` is empty, and `dependencies` shows no `failed` you cannot explain.
   - Through `POST http://serena:9140/repos/<id>/mcp`, speak MCP: `initialize` (send `Accept: application/json, text/event-stream` and keep the `Mcp-Session-Id` response header), the `notifications/initialized` notification, then tools/list and tools/call. The tool list returns exactly `get_symbols_overview`, `find_symbol` and `find_referencing_symbols`. Call `find_symbol` for a symbol that exists in each repository (weaver: `MirrorTask`; pick one in each of loom and warper from their mirrors) and `find_referencing_symbols` for one that is used across a dependency import. The tool's `inputSchema` in the tools/list answer names its parameters. Every response carries `X-Weaver-Commit`.
   - A request without the token is 401.
7. **Check a head move.** Move a mirror's default branch back one commit with the volume mounted read-write, in a container that has git (`alpine/git`, with `--entrypoint git`):

   ```sh
   docker run --rm -v weaver-serena-check_repomirrors:/m --entrypoint git alpine/git \
     -c safe.directory='*' --git-dir=/m/<weaver id>.git update-ref refs/heads/<default branch> <default branch>~1
   ```

   Read the default branch from the mirror's `HEAD` (`symbolic-ref HEAD`) and write down the commit you moved it from. Within `SERENA_POLL_INTERVAL` the repository goes `preparing`, then `starting`, then `ready` at the older commit, and `/repos/<id>/mcp` answers 503 with `Retry-After` in between. Put the ref back with `update-ref` and the saved commit and watch it return.
8. **Check isolation.** Inside the container (`$COMPOSE exec serena sh`):
   - `getent hosts postgres nats minio` prints nothing: none resolves, because the container is on the `serena` network alone.
   - The gateway answers nothing the install publishes: find it (`ip route | awk '/default/ {print $3}'`) and try the published ports (`5432`, `4222`, `9000`, `8000`, `11434`, `8025`, `1025`; the override's defaults, `.env` may change them) (`node -e` with `net.connect`, as the image has no curl). On the production compose file, which publishes only `web`, every one is refused or times out. On a stack with `docker-compose.override.yml` (or any install that publishes those services) they connect: that stack is reachable from the service, and the check records it rather than passes.
   - `ps -eo stat | grep -c Z` stays 0 after a head move (`init: true` reaps the language servers a stopped instance leaves; without it they pile up as zombies of pid 1).
   - No child holds the token. The supervisor (pid 1) holds `SERENA_TOKEN` by design, so look at everything else: `for p in /proc/[0-9]*; do [ "${p#/proc/}" = 1 ] && continue; tr '\0' '\n' < $p/environ 2>/dev/null | grep -l '^SERENA_TOKEN=' >/dev/null && echo "token in $p"; done` prints nothing, while the same loop for `WEAVER_SERENA_INSTANCE` finds each Serena process and its language servers.
9. **Record memory.** For each repository, note `rss_bytes` from `/status` once it is `ready` and again after the queries of step 6 (memory grows with use, so the first figure alone understates), and the container's total from `docker stats --no-stream`. The supervisor also logs `serena memory` with `rss_bytes` when an instance becomes ready and every ten minutes. Add the figures to the measured-figures table in `MANUAL_INSTALL.md` (the section for the `serena` profile), set the `SERENA_MEMORY_LIMIT` default in `docker-compose.yml` to the three-repository after-use total plus headroom rounded up to a whole GB, and change the line in `.env.template` to match.
10. **Tear the check down:** `$COMPOSE down -v`. The project name keeps `-v` to the scratch volumes; never run it under the running install's project name.

## Procedure (natively, without Docker)

This runs the same supervisor against the real Serena and real language servers, as the current user, and finds defects in Serena, the generated files and the installers; it cannot show the things listed after it. Use it when only those changed, and for a Serena version bump.

1. **Install what the image installs**, into a scratch directory `$S`: the supervisor (`cd api && go build -o $S/bin/serena-supervisor ./cmd/serena`, through loom's queue); Serena at the Dockerfile's pin (`UV_TOOL_DIR=$S/uv/tool UV_TOOL_BIN_DIR=$S/uv/bin UV_CACHE_DIR=$S/uv/cache UV_PYTHON_INSTALL_DIR=$S/uv/python uv tool install --no-cache --python 3.11 "serena-agent==<SERENA_VERSION>"`); its language servers (with `go`, `gopls`, `node` and `npm` already on `PATH`, which the download needs: `SERENA_HOME=$S/ls-home $S/uv/bin/serena download-ls-dependencies go typescript`, then `chmod -R a-w $S/ls-home/language_servers`, so the tree is read-only as in the image). `go`, `gopls`, `node`, `npm`, `git` and `uv` must also be on the `PATH` you give the supervisor, together with `$S/uv/bin` (where `serena` and `uvx` are).
2. **Make mirrors:** `git clone --bare --no-hardlinks <a local repository> $S/mirrors/<uuid>.git` for one repository, and the same from a public one for another (one with a Python virtual environment at its root exercises Pyright). Write `$S/mirrors/code-intelligence.json` by hand in the worker's shape (step 4 above).
3. **Start the supervisor with a scrubbed environment**, so nothing of your shell reaches it: `env -i PATH=<...> HOME=$S/home SERENA_TOKEN=<random> CANARY_SECRET=<random> MIRROR_DIR=$S/mirrors SERENA_DATA_DIR=$S/data SERENA_ADDR=127.0.0.1:<free port> SERENA_BIN=<serena> SERENA_LS_DIR=$S/ls-home/language_servers SERENA_POLL_INTERVAL=5s $S/bin/serena-supervisor serve`.
4. **Repeat these checks** with `curl` against `127.0.0.1:<port>` (step 6 above says how to speak MCP):
   - `/status` shows each repository `ready` at the mirror's head with the languages you expect and an empty `languages_dropped`; the tool list is exactly the three tools; each language has a `find_symbol`, a `get_symbols_overview` and a `find_referencing_symbols` that answers.
   - A third-party Python symbol resolves in a repository with a root `.venv` (`find_symbol` with `include_info` on a name assigned from an installed package says its type, not `Unknown`).
   - A symlink committed to a repository, pointing at a directory outside the checkout, is refused (`points outside the project root`), through `get_symbols_overview` of a file behind it.
   - A repository that tracks `node_modules` and `.venv` as symlinks to a canary directory outside its checkout (`git add` of a link) arrives with plain files there (`git status` clean, `test -f node_modules`), installs, and leaves the canary byte-identical; with a link planted by hand after the checkout, the step fails (`symbolic link`) and the canary is untouched.
   - A shallowest source file that is tracked but ignored (force-added under a `.gitignore` rule) leaves the repository `ready` with no language dropped.
   - A head move (`git update-ref` on a mirror) takes the repository `preparing`, `starting`, `ready` at the older commit and back.
   - No child holds a token: read `/proc/<pid>/environ` of every process below the supervisor for `SERENA_TOKEN`, its value and `CANARY_SECRET`; the supervisor's own environment holds the token as the control, and a child of the same user is refused reading it (`permission denied`: the supervisor is non-dumpable), which only root can read.
   - The mirrors directory and the read-only language-server tree are byte-identical before and after (`find ... -ls` or a checksum of both).
   - Memory: `rss_bytes` from `/status` at `ready` and after the queries, and the summed RSS of the supervisor's process tree.
5. **Stop the supervisor, then look for survivors** (language servers outliving it): `ps` for processes under `$S`. None is expected.

What a native run cannot show: that the image builds with its pins (gopls at its pinned version, Debian's Python as Serena's interpreter), the run as uid 10001 over a root-owned read-only language-server tree and read-only mirror mount, the `serena` network's isolation, and the container's memory against `SERENA_MEMORY_LIMIT` (`docker stats`).

## Traps

- **The first start of a repository is slow, and a slow start can drop a language.** Dependencies download, and the first Python repository fetches Pyright and its interpreter into the service's home and uv cache on the `serena_data` volume. A start attempt that is not ready within five minutes (`readyTimeout`) counts as a failed start, so the supervisor retries it without the least common language and records it in `languages_dropped`. If `python` is dropped on the first run, look at the log before blaming the image, then let the commit move or restart the service and check again once Pyright is cached.
- **Python's language server is not in the image.** Go's (`gopls`) and TypeScript's are under `/opt/serena/language_servers`, read-only, and each instance's `SERENA_HOME/language_servers` is a directory of its own whose entries link to them one by one (Serena makes a directory there for a server it fetches itself, which a link to the whole tree would make fail). Pyright is fetched at run time, so a check with no internet access fails for Python, besides every dependency download.
- **`ready` includes a successful call.** An instance is `ready` only after a `get_symbols_overview` call on a tracked source file has succeeded (when it has a candidate file; with none, the tool list alone decides), so a repository that stays `starting` for five minutes and then drops a language has language servers that did not start (read `error` and the log), not a slow probe.
- **A third-party Python import is `Unknown` in some repositories.** Pyright finds the installer's virtual environment only through the generated `pyrightconfig.json`, which exists only for a root `.venv` and no Pyright settings of the repository's own. Check a repository that qualifies (flask-like, with a root `requirements.txt` or pyproject.toml); weaver itself does not, because its only Python manifest is under `graphiti/`.
- **The first unscoped `find_symbol` takes over a minute on a repository of weaver's size** (Serena opens every file of every language), then about a second. Give a call a `relative_path` while checking, or allow for it in a client timeout.
- **`rss_bytes` is 0 unless the repository is `ready`**, and it grows with use: read it again after queries.
- **The image has no C compiler.** cgo packages do not type-check fully, so a `find_referencing_symbols` through a cgo import proves nothing either way; pick an import that is pure Go, TypeScript or Python.
- **A mirror's default branch is its `HEAD`, not `main`.** Moving the wrong ref changes nothing the supervisor reads.
- **Mirrors belong to root and the service runs as uid 10001.** The service reads them with git's `safe.directory=*`, set through `GIT_CONFIG_COUNT`; a copy that loses read permission (`cp` without `-a`) shows up as an `error` with a git message, not as a missing repository.
- **A failed dependency step is not a failed instance.** `dependencies.node: failed` with `state: ready` is correct for a repository with npm git dependencies (the installer points npm at a git that does not exist) and for any install that needs the network; check the log's `dependency step failed` line for the reason.
- **Use the scratch token and project name every time.** The live install's token in a scratch `.env`, or `down -v` under its project name, reaches the live service or its volumes.

## What the gates won't tell you

`make test-api` and the `codeintel` package's coverage say the supervisor behaves against a stand-in Serena. They do not say the image builds with its pins, that Serena accepts the generated config and the context file, that the language servers start, that Pyright resolves a third-party import, or how much memory the repositories take. `make lint-docs` checks that this guide's links and test names resolve, not that a command in it works.
