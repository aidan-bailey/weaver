---
status: draft
item: ADEVT-26
---

# Assistant access to mirrored repo code (ADEVT-26)

## Intent

The repo-mirroring epic (ADEVT-21) keeps a read-only bare git mirror of every catalog repository
linked to a project (ADEVT-24, design `2026-12-03-read-only-repo-mirror-design.md`). This item lets
the AI assistant use that code as context: list files, search, and read them, on a branch it
chooses, straight from the mirror and never from GitHub. The read layer it adds is general, so the
code viewer (ADEVT-25) builds on the same endpoints.

## Goals

- The assistant can list a mirrored repository's branches, list its files, search its code, and
  read a file (whole, or a line range).
- Every read can target a branch (or tag); it defaults to the upstream default branch.
- Access is read-only, and limited to repositories the caller can already see.

## Non-goals

- Any UI. The code viewer is ADEVT-25.
- Commit history, blame, diffs, or reading a commit that no ref points at.
- Semantic (embedding) search over code. Search is literal or regex text search.
- Mirroring anything new: what is mirrored stays ADEVT-24's rule.

## Anti-goals (a failure even if everything else works)

- Any write to a mirror or an upstream, from the API or the assistant.
- A caller reads code from a repository they cannot see today, or learns that it exists.
- A request runs git with credentials or network access.
- One request can pin the API's CPU or memory (an unbounded tree, file, search or regex).

## Who can see a repository's code

**The owner's rule (Agent tab, 2026-12-03): code follows the same rule as repository details.**
A caller can read a repository's code when any of these holds:

- they are a system admin;
- they are a member of the repository's namespace (any role), as for the catalog today;
- they are a member of a non-deleted project the repository is assigned to, in any role **except
  `customer`**, as for `ListProjectRepos` today. That route sits behind
  `middleware.ExcludeCustomer`, so portal customers cannot see repository details, and under "the
  same rule" they cannot read code either. The new routes carry no `{projectKey}`, so the service
  applies this filter itself (in the membership query), not the middleware. Namespace roles
  (`owner`, `admin`, `member`) have no customer role, so the namespace leg needs no filter.

Anyone else gets 404 (`model.ErrNotFound`), exactly as for a repository in another namespace, so a
repository ID reveals nothing. A deleted repository is 404 for everyone.

**API keys.** A user key (`wvk_`) acts as its owner, with the owner's memberships; its only scopes
are `read`/`write` by HTTP method (`AuthInfo.HasPermission`), so a read-only key reaches these GET
routes and nothing narrows visibility further. A system key (`wvks_`) never reaches them: the auth
middleware's `resourceFromPath` maps these paths to no resource and answers 403. The service still
treats `info.IsSystemKey()` as no access (404), as defence in depth.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Picked** | **git CLI in the API.** Add `git` to the `api` image, mount the mirror volume read-only, and read through an allowlisted read-only runner (`ls-tree`, `cat-file`, `grep`, `for-each-ref`, `rev-parse`). | `git grep` searches a branch with no checkout, quickly. Costs a git binary in the API image and one short process per request. |
| Rejected | **go-git**, a pure-Go library. | No binary or processes, but a heavy new dependency; search must walk the tree and scan blobs in Go, slower and hungrier on big repos; two git stacks beside the worker's CLI. |
| Rejected | **The worker serves reads over NATS.** | The API never mounts the volume, but every read is a round trip, NATS's 1 MB default message cap limits files, and the 512 MB worker was not sized to serve reads. |

The owner picked the git CLI (Agent tab, 2026-12-03).

## Design

### Deployment

- `docker/Dockerfile.api` runtime stage adds `git` (`apk add --no-cache ... git`).
- `docker-compose.yml` mounts `repomirrors:/var/lib/weaver/mirrors:ro` in `api` and sets
  `MIRROR_DIR=${MIRROR_DIR-/var/lib/weaver/mirrors}` there, as in `worker`. `MIRROR_DIR=` (empty)
  still turns mirroring off, now for both.
- `docker-compose.e2e.yml` replaces the worker's `tmpfs` mirror dir with a named volume shared
  with `api` (read-only there), since a tmpfs cannot be shared between containers. Both images
  run as root (neither Dockerfile sets `USER`), so the worker can write a fresh volume and the API
  can read it; `scripts/e2e-docker.sh` runs `down -v` before and after, so each run starts clean.
- The API image's git must be 2.38 or later (`git grep --max-count`); `alpine:3.20` ships 2.45.
  (Builder's call: documented, not enforced at startup.)
- The API loads `config.LoadMirror` and uses only `Dir`. `MANUAL_INSTALL.md` notes that the API
  needs `git` and read access to the worker's `MIRROR_DIR` (same host or shared storage).

### The read layer: `api/internal/vcs/gitmirror`

It stays the only package that runs `git`. A new `Reader` (constructed with the mirror root) has
its **own** runner allowlist, separate from the fetcher's: `for-each-ref`, `rev-parse`,
`ls-tree`, `cat-file`, `grep`. Its environment carries no token and no `insteadOf` or network
config, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_LITERAL_PATHSPECS=1` (so a user path is never read as
pathspec magic), `GIT_NO_LAZY_FETCH=1`, and `safe.directory=*` through `GIT_CONFIG_*` (on a manual
install the API's user may not own the worker's files; the mount is read-only either way).
Every call has a deadline (10 s) and caps the bytes it reads from stdout; past the cap it stops
reading and kills git's process group, as the fetcher does.

The repository directory is always `<root>/<source_repository_id>.git`, built from the UUID,
never from input. Operations:

- `Branches(ctx, repoID) ([]Branch, defaultBranch, error)`: `for-each-ref refs/heads` with name
  and commit SHA, plus `symbolic-ref`-free default detection via `rev-parse --abbrev-ref HEAD`
  (`symbolic-ref` is the fetcher's; either is fine, the builder picks one and allowlists it).
- `Resolve(ctx, repoID, ref) (commitSHA, refName, error)`: empty `ref` means `HEAD`. Otherwise
  `ref` must pass validation (below) and is tried as `refs/heads/<ref>`, then `refs/tags/<ref>`,
  each with `rev-parse --verify --quiet --end-of-options <full>^{commit}`. No match is
  `ref_not_found`. Every later call uses the resolved SHA, never the user's string.
- `Tree(ctx, repoID, sha, path, recursive)`: `ls-tree --long [-r] -z <sha> -- <path>`; entries
  carry path, type (`file`, `dir`, `symlink`, `submodule`), size for files. Capped at 10,000
  entries with `truncated: true`. A path that names a file returns that file's own entry (what
  `ls-tree` does); a path that does not exist is `path_not_found`.
- `File(ctx, repoID, sha, path, startLine, endLine)`: `cat-file -s` then `cat-file blob
  <sha>:<path>`. Binary (a NUL byte in the first 8,000 bytes, git's own rule) returns no content
  and `binary: true`. Text is sliced to the line range server-side (1-based, inclusive, `end`
  clamped to the file), then capped at 512 KiB, cut at a line boundary, with `truncated: true`
  and the last line returned. The response carries `size`, `total_lines`, `start_line`,
  `end_line`. Blobs over 10 MiB are refused as `file_too_large` before reading.
- `Search(ctx, repoID, sha, query, opts)`: `git grep -n -I --no-color --null --max-count=<per-file>
  [-F|-E] [-i] -e <query> <sha> -- [<path>]`. Fixed-string by default; `regex` switches to ERE.
  Query 1–500 bytes. Results capped at 200 matches (each line cut to 500 characters) with
  `truncated: true`; exit status 1 (no match) is an empty result, not an error.

**Ref and path validation** (in the reader, so every caller gets it): a ref is 1–255 bytes, no
leading `-`, no control characters, spaces, `..`, `~^:?*[\`, and must satisfy git's own
check-ref-format rules (reimplemented, since `check-ref-format` is not allowlisted, or that
subcommand added to the reader's list: builder's call). A path is relative, has no leading `/`,
no `..` segment, no NUL, and is at most 4,096 bytes; empty means the root.

A semaphore bounds concurrent git processes in the API (8). A request that cannot get a slot
within its deadline fails with 503 `mirror_busy`.

### Service: `RepoCodeService` (`api/internal/service/repo_code.go`)

One method per operation, each taking `*model.AuthInfo` and the repository ID:

1. Load the repository (`GetByID`); deleted or missing is 404.
2. Apply the visibility rule above. The project-membership leg needs a new repository query,
   "is this user a member of a non-deleted project this repository is assigned to"
   (declared as an interface in `service`, implemented in `repository`, `deleted_at IS NULL` on
   projects and assignments).
3. Load the mirror row. Mirroring off in the API (empty `Dir`) is 503 `mirror_unavailable`. No
   row (no project links the repo) is 409 `repo_not_mirrored`. No successful sync yet
   (`last_synced_at` null, or the directory missing) is 409 `mirror_not_ready`. A mirror whose
   last attempt failed but which synced before is served as it stands.
4. Call the reader, mapping its sentinels to keyed errors (`ref_not_found`, `path_not_found`
   → 404; `invalid_ref`, `invalid_path`, `invalid_query`, `file_too_large` → 400; `mirror_busy`
   → 503). Any other reader failure (a corrupt or half-written mirror) is a logged 500.

The new keys, each added as `errors.<key>` to `web/src/i18n/en.json` and every other locale:
`mirror_unavailable`, `repo_not_mirrored`, `mirror_not_ready`, `mirror_busy`, `ref_not_found`,
`path_not_found`, `invalid_ref`, `invalid_path`, `invalid_query`, `file_too_large`, `invalid_line_range` (a bad `start_line`/`end_line`). (A key that
already exists with the same meaning is reused, not duplicated.)

Every response includes `commit` (the resolved SHA), `ref` (the branch or tag name read), and
`synced_at` (the mirror's last successful sync), so a reader can cite exactly what it saw and
know how fresh it is.

All new error keys go through `model.NewKeyedError` and into `web/src/i18n/en.json` and every
other locale under `errors.<key>`.

### API

Repository-scoped, under the authenticated `/api/v1` group, because visibility spans two paths
(namespace and project) and the repository ID alone is enough to check both:

| Route | Query | Returns |
|---|---|---|
| `GET /repositories/{repoId}/branches` | | `{default_branch, branches: [{name, commit}], synced_at}` |
| `GET /repositories/{repoId}/tree` | `ref`, `path`, `recursive` | `{ref, commit, path, entries: [{path, type, size?}], truncated, synced_at}` |
| `GET /repositories/{repoId}/file` | `ref`, `path` (required), `start_line`, `end_line` | `{ref, commit, path, size, binary, content?, total_lines, start_line, end_line, truncated, synced_at}` |
| `GET /repositories/{repoId}/search` | `q` (required), `ref`, `path`, `regex`, `ignore_case` | `{ref, commit, matches: [{path, line, text}], truncated, synced_at}` |

A malformed UUID is 404. A read-only user key suffices.

**Routing (my call):** a top-level `r.Route("/repositories/{repoId}", …)` inside the
authenticated `/api/v1` group, outside `middleware.Namespace` and `ExcludeCustomer` (the service
does both jobs), with a new path constant beside `PathRepositories` in
`api/internal/handler/paths.go`. A repository outside the caller's currently selected namespace
works: visibility, not the selected namespace, decides.

### MCP tools (`mcp/`)

Four tools, each calling one endpoint and formatting text like the existing tools:

- `list_repository_branches(repository_id)`
- `list_repository_files(repository_id, path?, ref?, recursive?)`
- `read_repository_file(repository_id, path, ref?, start_line?, end_line?)`, output with line
  numbers so the assistant can cite and page through ranges
- `search_repository_code(repository_id, query, ref?, path?, regex?, ignore_case?)`

Descriptions say the repository ID comes from `list_project_repositories`, that `ref` is a branch
or tag (default: the default branch), and that results come from Weaver's mirror. They take no
namespace: the route is repository-scoped, so their client methods build `/api/v1/repositories/…`
without `c.nsPrefix()`, and they do not use `getClientForDisplayID` (no display ID is involved).

The four names go into `assistant.ReadOnlyTools` (`api/internal/assistant/types.go`), so they run
without an approval prompt; `api/internal/assistant/runner/args_test.go` keeps passing.

### Tests

- `gitmirror`: reader tests against a real bare fixture repo built in the test (as the fetcher's
  tests do): branches, ref resolution (branch, tag, missing, hostile refs like `-x`, `a..b`,
  `HEAD@{1}`), tree caps, binary and truncated files, line ranges, search caps, regex, no-match,
  pathspec magic in a path treated literally, and the allowlist refusing anything else.
- `service`: each leg of the visibility rule and each refusal (outsider 404, deleted repo 404,
  mirroring off, not mirrored, not ready).
- `handler`: one `httptest` request per route through a wired chi router, including 400s for
  bad params and the 404 for an outsider.
- `mcp`: each tool against an `httptest` API via `useServer`.
- E2E (API-level, Playwright `request`): with the existing git fixture mirrored, read a file and
  search it through the API container. This is what proves the image has git and the volume is
  shared, which no unit test can.

### Docs

`docs/ARCHITECTURE.md` "Read-only mirrors" gains the API read path; "AI assistant" notes the code
tools. `api/CLAUDE.md` gets a rule if the work teaches one (likely: read code only through
`gitmirror.Reader`, never by exec'ing git elsewhere).

## Constraints

- Go and toolchain pins as `mise.toml`; run through `make` or `nix develop -c` here.
- No breaking API change: everything is additive.
- Keep the storage names (`repomirrors`, `MIRROR_DIR`) as they are.

## Left to the builder

The exact Go types and file split; default-branch detection (`rev-parse --abbrev-ref HEAD` or
allowlisting `symbolic-ref` in the reader); ref-format checking in Go or via an allowlisted
`check-ref-format`; the semaphore's placement; per-file match cap in search.
