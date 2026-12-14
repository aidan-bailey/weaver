# A branch's diff and commits from the mirror's reader: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `GET /api/v1/repositories/{repoId}/compare?base=&head=` answers two commits' merge base, the
commits between them and their diff, read from the mirror within limits.

**Architecture:** the work goes into the three layers the code endpoints already use:
- `gitmirror.Reader` gains `ResolveRev`, `MergeBase`, `Commits` and `Diff`, which take full object IDs;
- `service.RepoCodeService.Compare` checks access and readiness, then runs them in order;
- `handler.RepoCodeHandler.Compare` shapes the JSON, with diff files in loom's shape.

The diff parser is a port of loom's `SplitPatch` (`session/git/patch.go` in aidan-bailey/loom). When
the patch output is cut, a `--raw --numstat -z` index supplies the files the patch missed.

**Tech Stack:** Go (chi, zerolog), git ≥ 2.38 in the API image, i18next JSON locales.

**Spec:** `docs/superpowers/specs/2026-12-14-mirror-branch-compare-design.md`

## Global Constraints

- Run Go only through `nix develop -c …` on this machine (mise is not installed), and every test run through `loom job run`/`submit` with `--mem 3`.
- `readAllowed` gains exactly `diff` and `merge-base`. The fetcher's `allowedSubcommands` stays exactly as it is.
- Reader functions take full object IDs only (`validCommit`), else `ErrInvalidRef`. Branch names go through `Resolve`.
- Pass `--end-of-options` before the commits in every `diff`, `merge-base` and `rev-list` call.
- Diff options on both diff calls: `--no-color --no-ext-diff --no-textconv -M --unified=3`. The patch call also takes `--src-prefix=a/ --dst-prefix=b/`.
- Limits (Reader fields, which tests lower):
  - `maxCommits` 250;
  - `maxDiffBytes` 1 MiB of kept lines, `maxDiffFileLines` 5,000, `maxDiffLineBytes` 2,000;
  - `maxDiffFiles` 3,000;
  - `maxDiffOut` 8 MiB, `maxDiffIndexOut` 4 MiB;
  - subjects cut to 500 characters and author names to 200 (`cutText`).
- Statuses are `A`, `M`, `D`, `R` and `C`; `omitted` is `""`, `"lines"` or `"budget"`.
- Times are UTC. Wrap every error with context. Keyed errors go through `model.NewKeyedError`.
- Commit messages start with `[ADEVT-1167]` and carry no `Co-Authored-By` trailer. Stage by path.

## Review Focus

1. **Odd paths.** A path with a space, a tab, a quote or non-ASCII, in a modified, an added and a renamed file, reads back verbatim, since git C-quotes them in the patch. Task 3 holds the test.
2. **A typechange (file → symlink).** It comes back as loom shows it, a `D` and an `A` of the same path. When the patch is cut at it, the index's one `T` entry becomes one `M` with `budget`, never half of it. Task 3.
3. **A large first file that uses up the patch cap.** Every later file is still listed, with exact counts and `omitted: budget`. Task 3.
4. **A merged pull request read by its two commits after its branch is deleted from the mirror.** It still answers: `ResolveRev` reads an unreferenced commit. Task 2.
5. **A head that is an ancestor of base** (a branch already merged, read by name). The answer is 200, with the merge base equal to head and empty commits and files, never an error. Task 4.

---

### Task 1: The allowlist and the runner's option guard

**Files:**
- Modify: `api/internal/vcs/gitmirror/reader.go`: the `readAllowed` map and its comment, and the rev-list guard in `readRunner.run`
- Test: `api/internal/vcs/gitmirror/reader_test.go` (`TestReader_RejectsUnlistedSubcommands`, `TestReadRunner_RefusesOutputOption`)
- Test: `api/internal/vcs/gitmirror/runner_test.go` (`TestRunner_AllowsListedSubcommands` stays as it is; it already pins the fetcher's eight)
- Docs: `api/CLAUDE.md` (the `readAllowed` rule, which has 4 bytes of room under its 20,000-byte budget), `docs/ARCHITECTURE.md` (the allowlist bullet under "Read-only mirrors")

**Interfaces:**
- Produces: `readAllowed` with `diff` and `merge-base`, and `readRefusedOptions map[string][]string`.

- [ ] **Step 1: Check git's handling of abbreviated options.** Run `git diff --outp=/tmp/x HEAD~1 HEAD` and `git diff --no-ind a b` in a scratch repo. If git accepts an abbreviation, the guard must refuse any argument whose name (the part before `=`) is a prefix, of at least `--o` / `--no-i`, of a refused option. If git rejects abbreviations, an exact name match, `--output=` included, is enough.
- [ ] **Step 2: Write the failing tests.**
  - In `TestReader_RejectsUnlistedSubcommands`, `listed` becomes the nine subcommands and the comment says nine. Add `"merge-tree"`, `"log"` and `"format-patch"` to the refused list.
  - Extend `TestReadRunner_RefusesOutputOption` into a table: `{"rev-list", "--output=/tmp/x"}`, `{"diff", "--output=/tmp/x"}`, `{"diff", "--output", "/tmp/x"}` and `{"diff", "--no-index"}`, plus the abbreviations if Step 1 found git accepts them. Each must give `ErrSubcommandNotAllowed` and start no process (the marker file is absent).
  - Add one case showing a refused option after `--end-of-options` passes the guard (the fake git starts).
- [ ] **Step 3: Run them and see them fail.** `loom job run -d "gitmirror allowlist tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -run "TestReader_RejectsUnlistedSubcommands|TestReadRunner_RefusesOutputOption" -race'`. Expected: FAIL.
- [ ] **Step 4: Implement.**
  - Add `"diff"` and `"merge-base"` to `readAllowed`, each with a comment saying why it is read-only. merge-base has no writing option.
  - Replace the rev-list special case in `readRunner.run` with a loop over `readRefusedOptions[args[0]]`, checking only the arguments before `--end-of-options` or `--`.
- [ ] **Step 5: Run the tests and see them pass.** Same command. Expected: PASS.
- [ ] **Step 6: Update the docs.**
  - The `api/CLAUDE.md` rule becomes "…or whose writing options `readRunner.run` refuses (`readRefusedOptions`)", with the Enforced tests unchanged. Trim wording elsewhere in the file if needed, and check with `cd tools && nix develop -c go run ./claudemd -root .. -v`.
  - In `docs/ARCHITECTURE.md`, the allowlist bullet lists all nine subcommands and names `readRefusedOptions` (`rev-list --output`, `diff --output` and `--no-index`).
- [ ] **Step 7: Commit:** `[ADEVT-1167] The reader may run diff and merge-base, refusing diff --output and --no-index`.

### Task 2: ResolveRev, MergeBase and Commits

**Files:**
- Create: `api/internal/vcs/gitmirror/reader_compare.go`
- Modify: `api/internal/vcs/gitmirror/reader.go` (Reader fields `maxCommits`, set in `NewReader`), `api/internal/model/repo_code.go`
- Test: `api/internal/vcs/gitmirror/reader_compare_test.go`

**Interfaces:**
- Consumes: Task 1's allowlist.
- Produces:
  - `model.CodeCommit{Hash, Author string; AuthoredAt time.Time; Subject string}` and `model.CodeCommitList{Commits []CodeCommit; Truncated bool}`;
  - `(*Reader).ResolveRev(ctx context.Context, repoID uuid.UUID, rev string) (model.CodeRef, error)`. A full object ID is read as the commit it peels to, with `Name` set to `""`, and an unknown one gives `ErrRefNotFound`. Anything else goes to `Resolve`.
  - `(*Reader).MergeBase(ctx context.Context, repoID uuid.UUID, a, b string) (string, error)`: `""` with a nil error when the two share no history.
  - `(*Reader).Commits(ctx context.Context, repoID uuid.UUID, base, head string) (model.CodeCommitList, error)`: `head ^base`, newest first.
  - All three: `ErrInvalidRef` for an argument that isn't a full object ID, `ErrRefNotFound` for an unknown commit (git exit 128 with "Not a valid commit name" or "bad object"), and `ErrMirrorMissing`.

- [ ] **Step 1: Write the failing tests.** Add a fixture `newCompareMirror(t)`. It holds a main line and a branch `topic`, forked at commit F, with two commits T1 and T2 by author "Ada" at pinned dates (`gitAtT`). It also holds an orphan branch `lone`. Tests:
  - `TestReader_ResolveRev`: `"main"` gives Name `main`. T2's hash gives Name `""` and Commit T2. An annotated tag's object hash peels to its commit. A full hash of no object, and a tree's hash, give `ErrRefNotFound`. `"-x"` gives `ErrInvalidRef`.
  - `TestReader_ResolveRev_ReadsADeletedBranchByCommit`: delete `topic` in the mirror (`gitT(…, "update-ref", "-d", "refs/heads/topic")`). `ResolveRev(T2)` still answers, while `Resolve("topic")` gives `ErrRefNotFound`.
  - `TestReader_MergeBase`: `MergeBase(main, T2) == F`. `MergeBase(F, T2) == F`. `MergeBase(main, lone) == ""` with a nil error. An unknown hash gives `ErrRefNotFound`. A short hash gives `ErrInvalidRef`.
  - `TestReader_Commits`: `Commits(main, T2)` is `[T2, T1]`, with Author `Ada`, UTC `AuthoredAt` equal to the pinned dates, and the subjects. `Commits(T2, main)` holds only main's commits after F. `Commits(T2, T2)` is empty and not truncated.
  - `TestReader_Commits_Truncated`: with `r.maxCommits = 1`, it is `[T2]` and Truncated.
  - `TestReader_Commits_CutsLongFields`: a 600-character subject comes back as 500 characters.
  - `TestReader_Compare_PinsItsArguments` (the fake-git recorder pattern of `TestReader_MergeCommits_PinsItsArguments`): merge-base is `["merge-base", "--end-of-options", a, b]`. rev-list is `["rev-list", "--max-count=2", "--format=%H%x00%an%x00%at%x00%s", "--end-of-options", head, "^" + base]` with `maxCommits = 1`.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "gitmirror compare tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -run "TestReader_ResolveRev|TestReader_MergeBase|TestReader_Commits|TestReader_Compare" -race'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** in `reader_compare.go`.
  - `ResolveRev` reuses `revParseCommit`.
  - `MergeBase` treats exit 1 with empty output as "none", and takes the first line otherwise.
  - `Commits` parses the way `MergeCommits` does: skip lines without NUL (rev-list's `commit <hash>` headers), and drop the half-written line after a cut. It is Truncated when more than `maxCommits` came back or the output hit `maxLogOut`.
  - Map the not-found messages with a helper beside `gitNotFound`.
- [ ] **Step 4: Run the tests and see them pass.** Same command. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-1167] Reader: resolve a commit by hash, a merge base and the commits between two`.

### Task 3: Diff

**Files:**
- Create: `api/internal/vcs/gitmirror/reader_diff.go`
- Modify: `api/internal/vcs/gitmirror/reader.go` (fields `maxDiffBytes`, `maxDiffFileLines`, `maxDiffLineBytes`, `maxDiffFiles`, `maxDiffOut` and `maxDiffIndexOut`), `api/internal/model/repo_code.go`
- Test: `api/internal/vcs/gitmirror/reader_diff_test.go`

**Interfaces:**
- Consumes: Task 1's allowlist.
- Produces:
  - `model.CodeDiffHunk{Header string; Lines []string; Cut []int}`;
  - `model.CodeDiffFile{Path, OldPath, Status string; Binary bool; Added, Removed int; Hunks []CodeDiffHunk; Omitted string}`;
  - `model.CodeDiff{Files []CodeDiffFile; Truncated bool}`;
  - constants `model.CodeDiffAdded` … `model.CodeDiffCopied` (`"A"`, `"M"`, `"D"`, `"R"` and `"C"`), and `model.CodeDiffOmittedLines` and `model.CodeDiffOmittedBudget`;
  - `(*Reader).Diff(ctx context.Context, repoID uuid.UUID, from, to string) (model.CodeDiff, error)`, whose errors are those of Task 2's functions.

- [ ] **Step 1: Write the failing tests.** Build each fixture with two commits on an upstream, then mirror it.
  - `TestReader_Diff_Statuses`: one each of a modified, an added, a deleted, a renamed (`OldPath` set) and a binary file (Binary, no hunks), a mode-only change (no hunks), an empty new file and a file without a trailing newline (its `\ No newline at end of file` line is kept). Counts are exact.
  - `TestReader_Diff_HunkShape`: the header is `@@ -1,3 +1,4 @@ …`, the lines carry their prefixes, and an added line reading `+++ x` counts as one added line.
  - `TestReader_Diff_OddPaths` (Review Focus 1): `sp ace.txt`, `tab\tname`, `quo"te`, `é.txt` and a rename of `a b.txt` to `c d.txt`. The paths come back verbatim.
  - `TestReader_Diff_Typechange` (Review Focus 2): file → symlink gives a `D` then an `A` of the same path, as loom shows it.
  - `TestReader_Diff_LineLimits`: with `maxDiffLineBytes = 10`, a 30-byte line is cut to 10 bytes on a rune boundary (a multi-byte rune straddling the cut), and its index is in `Cut`. With `maxDiffFileLines = 3`, a file of 5 changed lines has Omitted `lines`, no hunks and exact counts, and the next file keeps its hunks.
  - `TestReader_Diff_Budget`: with `maxDiffBytes` just over the first file's kept bytes, the second file and every later one have Omitted `budget` and exact counts, even when a later file is small.
  - `TestReader_Diff_OutputCapFallsBackToTheIndex` (Review Focus 3): with `maxDiffOut` cutting the patch inside the first file, every file is still listed in git's order, each with the index's exact counts, status and paths, and `budget`. A file the patch read whole before the cut keeps its hunks, which needs a second fixture with a small first file.
  - `TestReader_Diff_OutputCapAtATypechange` (Review Focus 2): with the cut between the typechange's two patch sections, its index entry comes back as one `M` with `budget`, and no stray `D` is left before it.
  - `TestReader_Diff_FileCap`: with `maxDiffFiles = 2` and three files, it returns two files and Truncated. The same holds through the index path.
  - `TestReader_Diff_IndexCut`: with both caps low, the list stops before the first file whose counts the index didn't reach, and Truncated is set.
  - `TestReader_Diff_PinsItsArguments` (the fake-git recorder): the patch call is `["diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", "--unified=3", "--src-prefix=a/", "--dst-prefix=b/", "--end-of-options", from, to]`, and the index call is `["diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", "--unified=3", "--raw", "--numstat", "-z", "--end-of-options", from, to]`, run only when the patch was cut.
  - `TestReader_Diff_Errors`: a short hash gives `ErrInvalidRef`, an unknown commit `ErrRefNotFound`, and no mirror `ErrMirrorMissing`.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "gitmirror diff tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -run TestReader_Diff -race'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement the parser.** Port loom's `SplitPatch`, `splitFile`, `splitHunk`, `capLine`, `side`, `unquote`, `headerNames` and `cutQuoted` as unexported functions, with three changes:
  - the limits come from the Reader;
  - `splitPatch` also reports whether the cut patch's last file was read whole;
  - a cut patch drops its last, partial file.
- [ ] **Step 4: Implement the index and its alignment.** When the patch output hit `maxDiffOut`, run the index call.
  - Parse its raw records first: `:` modes, SHAs and a status letter with an optional score, then one path, or two for `R` and `C`. Then parse the numstat records: `added\tremoved\tpath`, or `added\tremoved\t` followed by two paths. `-` means binary.
  - Pair the raw and numstat records by position. A record whose numstat never arrived ends the list there, with Truncated.
  - Line the entries up with the patch's whole files:

    ```text
    j := 0                                  // next patch file
    for i, e := range index {
        need := 1; if e.status == 'T' { need = 2 }
        if j+need > len(patchFiles) || patchFiles[j].Path != e.path { tail = index[i:]; break }
        j += need
    }
    files = patchFiles[:j] + each tail entry as a file with Omitted "budget"
    ```

    The tail's status maps `T` to `M`, keeps `A`, `M`, `D`, `R` and `C`, and maps anything else to `M`.
  - Cap the result at `maxDiffFiles`, with Truncated.
- [ ] **Step 5: Run the tests and see them pass.** Same command. Expected: PASS.
- [ ] **Step 6: Commit:** `[ADEVT-1167] Reader: the diff between two commits, in loom's file shape and limits`.

### Task 4: The service's Compare

**Files:**
- Modify: `api/internal/service/repo_code.go` (the `RepoCodeReader` interface, new types, `Compare`)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json` (`errors.no_merge_base`, placed after `errors.invalid_line_range`)
- Test: `api/internal/service/repo_code_test.go` (`rcReader` gains the four methods)

**Interfaces:**
- Consumes: Tasks 2 and 3's Reader methods, added to `RepoCodeReader`.
- Produces:
  - `service.RepoCodeRev{Ref, Commit string}`;
  - `service.RepoCodeCompare{Base, Head RepoCodeRev; MergeBase string; Commits model.CodeCommitList; Diff model.CodeDiff; SyncedAt *time.Time}`;
  - `(*RepoCodeService).Compare(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, base, head string) (*RepoCodeCompare, error)`, where `""` is the default branch on either side.

- [ ] **Step 1: Write the failing tests.**
  - `TestRepoCode_Compare`:
    - `ResolveRev` gets base and then head;
    - `MergeBase` gets their two commits;
    - `Commits` gets `(base.Commit, head.Commit)`;
    - `Diff` gets `(mergeBase, head.Commit)`;
    - the result carries both sides' Ref and Commit, the lists and SyncedAt.
  - `TestRepoCode_Compare_NoMergeBase`: an empty merge base gives `wantKeyed(t, err, model.ErrConflict, "no_merge_base")`, and neither Commits nor Diff is called.
  - `TestRepoCode_Compare_HeadAlreadyInBase` (Review Focus 5): a merge base equal to head with empty lists is a success.
  - `TestRepoCode_Compare_AccessAndReadiness`: a caller without access gets the bare `ErrNotFound` with no reader call, and a mirror that isn't ready gets `mirror_not_ready`, as `TestRepoCode_Visibility` and `TestRepoCode_MirrorStates` check for Tree.
  - `TestRepoCode_Compare_ErrorMapping`: `ErrRefNotFound`, `ErrInvalidRef` and `ErrBusy` from each of the four reader calls map to `ref_not_found`, `invalid_ref` and `mirror_busy`.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "repo code service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestRepoCode -race'`. Expected: FAIL.
- [ ] **Step 3: Implement `Compare`.** Call `ready` once, then the four reader calls in the order above, each error through `mapRepoCodeError` with context. The no-merge-base error is `model.NewKeyedError(model.ErrConflict, "no_merge_base", "the two commits share no history", nil)`.
- [ ] **Step 4: Add the `errors.no_merge_base` translations.**

  | Locale | Text |
  |---|---|
  | en | "These two commits share no history, so they can't be compared." |
  | ar | "لا يشترك هذان الإيداعان في أي سجل، لذا لا يمكن مقارنتهما." |
  | de | "Diese beiden Commits haben keinen gemeinsamen Verlauf und lassen sich daher nicht vergleichen." |
  | es | "Estos dos commits no comparten historial, así que no se pueden comparar." |
  | fr | "Ces deux commits n'ont aucun historique commun : impossible de les comparer." |
  | ja | "この 2 つのコミットには共通の履歴がないため、比較できません。" |
  | ko | "두 커밋에 공통 기록이 없어 비교할 수 없습니다." |
  | pt | "Estes dois commits não têm histórico em comum, por isso não podem ser comparados." |
  | zh | "这两个提交没有共同的历史，无法比较。" |
- [ ] **Step 5: Run the tests and see them pass.** Same command, plus `loom job run -d "i18n completeness" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`. Expected: PASS.
- [ ] **Step 6: Commit:** `[ADEVT-1167] Service: compare two revisions of a mirrored repository`.

### Task 5: The /compare endpoint

**Files:**
- Modify: `api/internal/handler/repo_code.go` (`RepoCodeServicer`, JSON types, `Compare`), `api/cmd/server/main.go` (the route after `/file`)
- Test: `api/internal/handler/repo_code_test.go` (`fakeRepoCode.Compare`, and `/compare` in `serveRepoCode`'s router)
- Docs: `docs/ARCHITECTURE.md` ("API read path" bullet), `RELEASE_NOTES.md` (Unreleased → New Features)

**Interfaces:**
- Consumes: Task 4's `Compare` and types.
- Produces: `GET /api/v1/repositories/{repoId}/compare?base=&head=` →

  ```json
  {"data": {
    "base": {"ref": "main", "commit": "…"}, "head": {"ref": "", "commit": "…"},
    "merge_base": "…",
    "commits": [{"hash": "…", "author": "Ada", "authored_at": "2026-01-02T00:00:00Z", "subject": "…"}],
    "commits_truncated": false,
    "files": [{"path": "…", "old_path": "", "status": "M", "binary": false, "added": 1, "removed": 0,
               "hunks": [{"header": "@@ …", "lines": ["+x"], "cut": []}], "omitted": ""}],
    "files_truncated": false,
    "synced_at": "2026-12-03T07:30:00Z"}}
  ```

  `commits`, `files`, `hunks`, `lines` and `cut` are always arrays, never null. Times are RFC 3339 UTC.

- [ ] **Step 1: Write the failing tests.**
  - `TestRepoCodeHandler_Compare`: the query reaches the fake (`base`, `head`), and the body matches the shape above field by field. `authored_at` comes out in UTC from a non-UTC input.
  - `TestRepoCodeHandler_Compare_EmptyListsAreArrays`: no commits, no files, a file with no hunks and a hunk with no cut give `[]` each.
  - `TestRepoCodeHandler_Compare_HeadRequired`: no `head` gives a 400 with key `invalid_ref`, and the service isn't called.
  - Add `/compare` to the `TestRepoCodeHandler_StatusCodes` table: `no_merge_base` (409), `ref_not_found` (404 with its message), `mirror_busy` (503) and a bare `ErrNotFound` (404 "repository not found").
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "repo code handler tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestRepoCodeHandler -race'`. Expected: FAIL.
- [ ] **Step 3: Implement `(*RepoCodeHandler).Compare`** and register `r.Get("/compare", repoCodeHandler.Compare)` in `main.go`.
- [ ] **Step 4: Run the tests and see them pass.** Same command. Expected: PASS.
- [ ] **Step 5: Update the docs.**
  - `docs/ARCHITECTURE.md`'s read-path bullet names `/compare`: its parameters, the commit-or-name rule, what it answers and its limits.
  - `RELEASE_NOTES.md` gains a New Features bullet: the endpoint, who can read it, the limits, 409 `no_merge_base`, and "existing endpoints are unchanged".
- [ ] **Step 6: Run the final gates.** `GOFLAGS=-p=2 loom job run -d "make test" --mem 4 -- nix develop -c make test`. Expected: PASS, with gitmirror, service and handler coverage still at 80% or more.
- [ ] **Step 7: Commit:** `[ADEVT-1167] API: GET /repositories/{repoId}/compare`.
