---
status: approved
item: ADEVT-1167
parent: ADEVT-1146
---

# A branch's diff and commits from the mirror's reader

## Intent

Pull requests ([ADEVT-1139]) show a session branch's commits and diff against main. They read them
from Weaver's mirror, not from loom, so they last after the session closes. They also read by commit,
so a merged pull request still reads once its branch is deleted from origin and pruned from the
mirror (the fetcher runs `fetch --prune --prune-tags`), as long as the branch it merged into still
reaches its commits (a merge commit or a fast-forward); after a squash or rebase merge nothing does,
and gc may prune them some weeks later. This item adds the reader functions and one
API endpoint. It adds no UI. ADEVT-1146's Workflow (step 3), decision 5 and Constraints apply.

## Goals

- The reader answers, for two commits, their merge base, the commits between them and their diff,
  all within limits.
- `GET /api/v1/repositories/{repoId}/compare?base=&head=` serves them, under the same access rule as
  `/tree` and `/file`.
- The diff's files have loom's shape (`{path, old_path, status, binary, added, removed, hunks,
  omitted}`, hunks `{header, lines, cut}`), so the Agents workspace's Changes renderer
  (`web/src/utils/agentChanges.ts`) can draw them.

## Non-goals

- No `merge-tree` and no conflict check (ADEVT-1146, decision 5). The API mounts the mirrors read-only.
- No MCP tool and no web page; ADEVT-1139 builds the pages.
- The fetcher's `allowedSubcommands` doesn't change.

## Constraints

- `readAllowed` gains `diff` and `merge-base`. `rev-list` is already there: ADEVT-590 added it for the
  graph page's `MergeCommits`, and the commit list shares it.
- `git diff --output=<file>` writes a file, and `--no-index` reads files outside the mirror, so
  `readRunner.run` refuses both among `diff`'s options, as it refuses `rev-list --output`.
- Reader functions take full object IDs only, as `readTarget` does, so git never reads an argument
  as an option or a revision expression. Branch and tag names go through `Resolve` first.
- Each git call keeps the reader's per-call deadline, its concurrency slots and an output cap.

## Approaches

1. **One capped `git diff`, split like loom's `SplitPatch`.** Simple, but once one large file uses up
   the output cap, every file after it is missing, counts included.
2. **The patch, plus a NUL-separated index (`diff --raw --numstat -z`) for the files the patch
   didn't reach.** Every file keeps its status, paths and exact counts, and hunks go in while they
   fit. **Chosen.**
3. **Pass only the files that fit to the patch call, as pathspecs.** It avoids reading large files,
   but the argument list can exceed `ARG_MAX`, and rename detection over a filtered set can pair
   files differently from the full diff.

## Design (approved 2026-12-14)

**Endpoint.** `GET /api/v1/repositories/{repoId}/compare?base=&head=`.
- `base` and `head` each take a branch or tag name, or a full commit hash. A full hash is read as
  the commit it names and never as a branch name, as git reads it.
- `base` defaults to the default branch. `head` is required (400 `invalid_ref`).
- Access and readiness are the same as `/tree`'s.

**Answer.**
- `base` and `head`, each as `{ref, commit}`, where `ref` is "" when the caller gave a commit;
- `merge_base`;
- `commits`: the commits in `head ^base` (what the branch adds, as a pull request lists them);
- `files`: the diff from the merge base to `head` (what a pull request shows);
- `commits_truncated`, `files_truncated` and `synced_at`.

**Commits.** `{hash, author, authored_at, subject}`: the author's name and time, in UTC. Newest
first, at most 250.

**No shared history.** 409 `no_merge_base`, translated in every locale.

**Diff limits.** These are loom's (`session/git/patch.go`), with the same `omitted` reasons:
- at most 1 MiB of kept lines in all; past it, every later file keeps only its counts (`budget`);
- a file of more than 5,000 hunk lines keeps only its counts (`lines`);
- a line is cut at 2,000 bytes, back to a rune boundary, and its index goes in its hunk's `cut`.

## The builder's calls

- **How the diff runs.** The reader reads the patch first and runs the index only when the patch's
  output hit its cap. The files the patch covered come from the patch, and the rest come from the
  index with `omitted: budget`. A typechange is one index entry but two patch sections (a delete,
  then an add), so the two are lined up by path. Any mismatch ends the patch's part there.
- **Pinned diff options.** `--no-color --no-ext-diff --no-textconv -M --unified=3` and the `a/` and
  `b/` prefixes, on both calls, so neither config nor attributes can change what is parsed.
- **Caps:**
  - the patch output is capped at 8 MiB, the index output at 4 MiB;
  - at most 3,000 files (`files_truncated`); an index cut before a file's counts also ends the list
    there, with `files_truncated`;
  - subjects and author names are cut to 500 and 200 characters, as valid UTF-8.
- **Status letters.** Statuses are loom's `A`, `M`, `D`, `R` and `C`. A typechange the index lists is
  reported as `M`.

[ADEVT-1139]: http://localhost:3000/personal/projects/ADEVT/items/1139
