# Merging main before a pull request

**Symptom:** a branch whose gates are green, and whose merge with `main` git calls clean, breaks once it lands: the API stops at startup on a duplicate migration version, `TestToolDefinitions_FitTheSizeTarget` or `TestRepo_ClaudeMDStructure` fails on `main`, or a golden test fails for a file nobody touched.

**Cause:** several things two branches share are not lines of one file, so git sees no conflict. ADEVT-1465 met four of them in one merge with ADEVT-1464: both branches took migration `000113`; both spent the MCP definitions' byte budget; both added bytes to `api/CLAUDE.md`, each under its limit and together over it; and `main` added a line to `api/internal/service/agent_prompt.tmpl` while the branch added a golden file rendered from the old template.

**Rule:** before the pull request, merge `main` into the branch, reconcile the list below, and run the gates on the merged tree.

## Procedure

1. Look first, without touching the worktree: `git merge-tree --write-tree --name-only HEAD main` prints one tree ID when the merge is textually clean, and `git ls-tree --name-only main api/internal/database/migrations/` shows the numbers `main` holds now.
2. `git merge --no-ff --no-commit main`, so the reconciliation lands in the merge commit and no commit on the branch has a broken tree.
3. **Migrations.** If `main` took a number the branch uses, `git mv` the branch's pairs to the next free numbers, never `main`'s (installs may have run those). Change every `MigrateTo(…)` number in the branch's `TestDB_*` tests, and the numbers in comments, guides and `RELEASE_NOTES.md`.
4. **Goldens.** If `main` changed a template or a renderer a golden of the branch pins, regenerate it (`go test ./internal/service/ -run <Test> -update` for the agent prompt's) and read the diff: it should hold `main`'s change and nothing else.
5. **Byte budgets.** `wc -c` the CLAUDE.md files both sides touched (limits: "Size budgets" in the root `CLAUDE.md`), and run `make test-mcp` for the definitions' size target. Over a limit, shorten the branch's own wording first; raise no limit to make a merge fit.
6. **The other side's new code.** Grep what `main` added for the assumptions the branch changes (ADEVT-1465 added a third built-in workflow, so: specs that take `workflows.find(w => w.is_default)`, tests that count seeded workflows).
7. Run `make test`, `make test-db`, `scripts/pg-scratch.sh` (it prints the number of migrations applied), then the branch's own E2E specs and `make test-e2e`.
8. Stage the reconciled files by path and commit. A merge commit takes no path arguments, so `git commit -m "…"` alone, never `-a`.

## Traps

- **In zsh, `$T:api/CLAUDE.md` is not `<tree>:<path>`.** `:a` is a modifier that turns the value into an absolute path, so `git show $T:api/…` fails with "unknown revision". Write `"${T}:api/CLAUDE.md"`.
- **A command piped into `tail` exits with `tail`'s status.** `loom job run … | tail -150` reports exit 0 over a failed suite; read the job's own `exit` line, or the suite's summary.
- **`make test-e2e` builds its images from the worktree when it starts.** A commit made while it runs is not in what it tested: say which commit the run covered.

## What the gates won't tell you

- No gate compares the branch's migration numbers with `main`'s. Each side passes alone, and the merged tree fails only where migrations run: `make test-db`, `scripts/pg-scratch.sh`, or the API's start.
