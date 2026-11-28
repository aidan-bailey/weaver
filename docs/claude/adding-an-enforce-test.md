# Adding an enforce test: when a written rule is broken again

**Symptom:** a rule a CLAUDE.md states was broken again: a handler reached a repository directly, a task's `Name()` drifted from the string its service publishes, a page reached the sidebar but not the palette.

**Cause:** a written rule reaches only the session that loads its file and reads it. A test runs for everyone, in `make test` and in CI.

**Rule:** when a rule is broken a second time, turn it into a test, and mark the rule **Enforced** by that test in its CLAUDE.md.

## Pick the kind of check

| The rule says | Check | Model in this repo |
|---|---|---|
| "list L covers every X" | Completeness against the source or a production table | `web/src/utils/navigationCatalog.test.ts` (every `*NavItems` builder is wired into the catalog); the `i18n completeness` suite in `web/src/i18n/i18n.test.ts` (every locale has `en.json`'s keys) |
| "these versions agree" | A script comparing every file that declares one | `scripts/check-toolchain.sh`, run by `make check-toolchain` before every build and test target |
| "never write X in a commit" | A git hook | `.githooks/commit-msg`; it runs only where `make setup` set `core.hooksPath`, so it is weaker than a test |
| "never call X outside Y", "package A never imports B" | A go/parser scan of production files, or an import walk | `tools/claudemd` reads Go with `go/scanner` and `go/parser` (`tools/claudemd/idents.go`); no API rule has a scan yet |
| "the Go name matches the published string" | A test asserting both sides equal one shared constant | none yet: the candidate is the event rule in `api/internal/workers/CLAUDE.md` |

A rule with no static shape (a task is idempotent; a gate matches the route guard) can't be scanned for: its guards are review and an E2E test of the behaviour.

## Procedure for a Go source scan

1. **Place it** in the package that owns the rule, as `<topic>_enforce_test.go`.
2. **Find the module root by depth** (`filepath.Abs(filepath.Join("..", ".."))` from `api/internal/<pkg>`), then check `api/go.mod` exists there, so a wrong depth fails loudly instead of scanning nothing.
3. **Walk** with `filepath.WalkDir`, skipping `vendor/`, `node_modules/` and every dot-dir: `.git`, and `.loom`, whose worktrees are other checkouts of this repo, so scanning them flags other branches' code.
4. **Decide about tests deliberately**, and say why in the doc comment: the hazard is usually the shipped binary, and test code builds fixtures.
5. **Parse** each file with `parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)`, and resolve each file's import names (an aliased import calls the same package under another name).
6. **Keep the matcher a function of one `*ast.File`** that returns positions, so a detection test can call it on source held in memory.
7. **Report positions and the fix:** the assertion message names the helper or layer to use.
8. **Allow-list sparingly:** key each exemption `"<file>:<func>"` with a reason, and fail on an entry that matches nothing, so an exemption can't outlive its code.
9. **Pin the matcher with a detection table**: sources it must flag and sources it must not, parsed from strings. Without one, a refactor that stops matching turns the enforcer into a test that can never fail.
10. **Say what it can't see** in its doc comment.
11. **Mark the rule** in its CLAUDE.md: **Enforced** by the new test's name, with its file.

## Traps

- **Fixtures exist only at runtime**: source strings in the test, or files under `t.TempDir()`. A committed fixture holding a violation fails the scan, and `tools/claudemd`'s identifier index reads it too.
- **Proving it bites against the real tree.** Never plant a violation in a worktree, where a broad `git add` commits it: copy the tree to a scratch dir outside the worktree (`rsync -a --exclude .git --exclude .loom --exclude node_modules ./ "$S/copy/"`), plant it there, and run the test in the copy.
- **No type information.** A scan matches names: a same-named function elsewhere is a false positive, and a value routed through a variable is a false negative.
- **Vitest and Playwright tests aren't known to the lint as tests.** Cite them by file path (`web/src/utils/navigationCatalog.test.ts`), which the lint resolves; only Go `Test*` functions are checked by name.

## What the gates won't tell you

An enforcer covers the tree as committed, not the reasoning behind the rule: a new helper that does the forbidden thing under another name passes until someone adds it to the matcher.
