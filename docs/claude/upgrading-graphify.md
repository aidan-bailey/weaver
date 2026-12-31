# Upgrading graphify

**Symptom:** every code graph fails with `code_graph_extractor_version`; or, after an upgrade that passes every test, agents and the Code graph page get worse answers: names without their type, routes through `context.Context`, a repository in fewer or stranger groups.

**Cause:** graphify is pinned because it has a release every few days and promises nothing about its output. `FromGraphify` (`api/internal/codegraph/graphify.go`) undoes six things in that output, listed in the design's table ([`docs/superpowers/specs/2026-12-30-code-graphs-design.md`](../superpowers/specs/2026-12-30-code-graphs-design.md), "graphify 0.9.138"). A release that renames a relation or mends one of the six leaves the correction doing nothing, or doing harm, and nothing errors.

**Rule:** change the version, the recorded sample and, when what is kept changes, `FormatVersion` in one commit, and ask the real questions before it is merged.

## Steps

1. **Bump all three places that name the version:** `api/graphify/pyproject.toml` (`graphifyy[sql]==…`), the lock beside it, and `ExtractorVersion` in `api/internal/codegraph/version.go`. Write the lock with the `uv` that `docker/Dockerfile.worker` pins: `uv lock --upgrade-package graphifyy` in `api/graphify`. Read the lock's diff: every new package runs on code nobody reviewed.
2. **Check the command still means the same:** `graphify extract <dir> --code-only --out <out> --max-workers 2` must not call a model or the network, and must still read `.graphifyignore` (`api/internal/codegraph/graphifyignore`) without losing the imports those files resolve. Compare the second part of `leftOutDirs` (`api/internal/codegraph/files.go`) with `_SKIP_DIRS` in graphify's `detect.py`: a repository whose only code is in a directory that graphify alone skips fails instead of having none to map.
3. **Record the sample again** with `scripts/record-code-graph-sample.sh` (needs Docker), and read the diff of `api/internal/codegraph/testdata/sample.graph.json` against the table of corrections, row by row. A test that now fails there is a finding about graphify: change the correction, then the test.
4. **Raise `FormatVersion`** when what `FromGraphify` keeps, or how it is stored, changed. A new `ExtractorVersion` alone already has every graph built again.
5. **Build the image and ask the questions**, on bare clones of the three repositories that hold the commits in `api/internal/codegraph/graphbuild/testdata/questions.json`:

   ```bash
   docker build -f docker/Dockerfile.worker -t weaver-worker:code-graph api
   mise exec -- scripts/ask-code-graphs.sh <directory with weaver.git, loom.git and warper.git>
   ```

   It fails below the pass marks. Compare its numbers of nodes, links and groups, its times and the container's peak memory with the design's "Measurements" too, and update those when they moved for a reason you understand.
6. **When a set scores below its mark, stop.** Find which correction or relation changed. Fitting a weight or a word list to the questions that dropped makes the score meaningless.

## Traps

- **The container must run the test as PID 1**, as the script does. With `--init`, or a shell around it, what the extractor leaves behind is not the test's child and can't be reaped, so with a root `Build` refuses with `ErrExtractorBlocked`.
- **graphify may open no socket but a pair of stream sockets, no System V or POSIX message object and no kernel key.** A release that needs one fails in the image with "Permission denied": see `refused` in `api/internal/codegraph/graphbuild/walls_linux.go`, and find out what it wants a network for before you allow it anything.
- **`nix develop` sets a `TMPDIR` of its own.** A path under `$TMPDIR` written inside it is not the one outside.
- **The directory given to graphify is always called `repo`.** Its name goes into IDs and through them into the groups, so graphs built by hand under another name have other counts.

## What the gates won't tell you

`TestExtractorVersion_IsTheLockedOne` and `TestSample_WasRecordedByThatVersion` hold the three versions together and nothing more. The sample is nine small files: it shows a renamed relation, never a slower run, more memory or a worse group. CI checks the walls in the image (`make test-code-graph-walls`, on a few files that graphify reads there) and never the questions, so run the script by hand whenever the image's `graphify` stage, the way the extractor is started or a weight changes.
