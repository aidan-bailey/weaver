# Auditing what the docs claim

**Symptoms:** a rule names a test that still exists but no longer asserts what the rule says; a guide's checklist sends you to a function that moved; a count is off by one; a doc says CI runs something it doesn't. Nothing failed, because `tools/claudemd` checks structure and the names it can resolve, not truth.

**Cause.** The `CLAUDE.md` files, `docs/ARCHITECTURE.md` and these guides describe code that keeps moving. The lint fails on a missing path, Go test name or file-and-symbol reference, and only reports other symbols it can't find; a rule whose names all still resolve can be wrong in substance.

**Rule:** after a big refactor, a deletion, a retired concept or a long merge, and monthly, run this audit and fix what it finds in the same branch.

## Procedure

1. **Run the lint with the symbol report:** `cd tools && go run ./claudemd -root .. -idents > <scratchpad>/idents.txt`. Structural problems come first; `advisory:` lines are symbols found in no source file.
2. **Triage each advisory:**
   - **ELSEWHERE**: the symbol exists, but outside the package the doc names. It moved: fix the doc's package or path.
   - **Missing**: renamed or deleted. Find what happened with `git log -S'<symbol>' --oneline`, then rename it in the doc, or delete or rewrite the rule if the concept is gone.
   - **Negative claim**: the doc says the thing must not exist, or no longer does. Add it to `tools/claudemd/idents.allow` with a `# reason`; anything else there hides a stale rule.
3. **Re-check every Enforced claim you touched, and a sample of the rest.** The named test or script must still assert what the rule says: open it. Check it runs where the rule implies: `make test` runs `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci`; `.github/workflows/ci.yml` skips docs-only and Markdown-only pushes; E2E runs only in `make test-e2e` and CI's E2E job.
4. **Re-count every countable and check the ends of every range.** A list ("the periodic tasks are …", "the four places a locale is registered") is a claim about both its members and its completeness: grep for the set's source and compare both ways. Prefer rewriting a count as names.
5. **Check what the docs say about CI and versions** against `.github/workflows/` and `mise.toml`: docs name the file that pins a version rather than restate it.
6. **For a retired concept,** grep every `CLAUDE.md`, guide, `docs/ARCHITECTURE.md` and `README_DEV.md` for its names, including the plain-prose ones the lint can't see.
7. **When you moved text between docs,** compare backticked tokens before and after, so no fact is dropped: collect each file set's code spans with `grep -o`, `sort -u` each list, and run `comm -23` on the old list against the new; every leftover is restored or deliberately dropped.

## Traps

- **Write sweeps as bash scripts in the scratchpad**, run with `bash`. zsh doesn't word-split an unquoted `$var`, so `for f in $files` loops once.
- **Keep the scratchpad outside the worktree**: a broad `git add` commits it.
- **A local `.claude/` dir fails the lint on the root `CLAUDE.md`** (`.claude/CLAUDE.md: path not found`). The lint checks a backticked path only when its first segment exists (`repoAnchored` in `tools/claudemd/idents.go`), and Claude Code creates the ignored `.claude/` for its own state (`scheduled_tasks.lock` after a scheduled wakeup). Check the committed tree instead: `git archive HEAD | tar -x -C <scratchpad>/head`, then run the lint from that copy's `tools/`.
- **The symbol report skips short and spaced tokens** (under four characters, or holding whitespace or most punctuation), and a test family written with ASCII dots (`TestX_...`) is never checked; `tools/CLAUDE.md` lists the lint's blind spots.

## When

- After a refactor that renames or moves packages, files or tests.
- After deleting a package or retiring a concept.
- After merging a long-lived branch, or one whose docs changed alongside `main`'s.
- Monthly.

## What the gates won't tell you

Whether a rule is still true. The lint proves names resolve; only reading the code, and the test the rule cites, proves the rule.
