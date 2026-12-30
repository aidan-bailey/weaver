# Balanced MEMORY.md Index Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The generated MEMORY.md of a large repository lists files of every type, newest first, and says what it leaves out.

**Architecture:** `memory_rank.go` decides the order (type, date, turns) and `memory_rules.go` turns the ordered files into lines that fit. One builder, `buildMemoryIndex(files, view)`, serves both the facts-on and facts-off cases and replaces `buildRankedMemoryIndex`.

**Tech Stack:** Go (`api/internal/service`), i18next JSON locales (`web/src/i18n`).

**Spec:** `docs/superpowers/specs/2026-12-30-balanced-memory-index-design.md`

## Global Constraints

- At most 200 lines (`MemoryIndexMaxLines`) and 25,000 bytes (`MemoryIndexMaxBytes`), closing line included.
- Each round deals two feedback files, then one each of user, project, reference and other.
- Lines are shortened to at most 250 bytes, only when the full lines don't fit.
- `index_source` keeps its values `ranked` and `frontmatter`; no API, migration or Loom change.
- No `Co-Authored-By` trailer. Commit by path.

## Review Focus

- A description in a script without spaces, or with multi-byte characters at the cut: shortened on a whole character, never invalid UTF-8.
- A link that alone is over 250 bytes: still a whole, working link.
- Exactly 200 files, or lines that total exactly 25,000 bytes: listed whole, with no closing line.
- A `modified` that is malformed or later than the version: never puts the file above newer ones.
- One unlisted file: "1 more memory file is not listed here".

---

### Task 1: The order

**Files:**
- Modify: `api/internal/service/memory_rank.go`
- Test: `api/internal/service/memory_rank_test.go`

**Interfaces:**
- Produces: `memoryMetaField(content, key string) string` (`metadata.<key>`, else top-level `<key>`; `memoryType` becomes its lowercased `type`), `memoryWrittenAt(f model.MemoryVersion) time.Time` (zero means undated), `rankedMemory{file model.MemoryVersion; typ int; flagged bool; written time.Time}`, `rankMemoryFiles(files []model.MemoryVersion, view *memoryFactView) []rankedMemory` (a nil view means no facts).

- [ ] **Step 1: Write the failing tests**
  - `TestMemoryWrittenAt`, a table over version, agent and `modified`: version 2 with an old `modified` gives the version's time; version 1 with `modified` in the past gives `modified`; later than the version gives the version's time; malformed or absent gives the version's time, but the zero time when the agent is `loom-import`; an import with a valid `modified` gives `modified`.
  - `TestRankMemoryFiles_DealsInTurns`: 5 feedback, 2 user, 3 project, 1 reference and 1 untyped file come out as `f f u p r o f f u p f p`.
  - `TestRankMemoryFiles_WithinType`: unflagged newest, unflagged older, unflagged undated (two, by path), then flagged.
- [ ] **Step 2: Run them; they fail to compile on the missing names**
- [ ] **Step 3: Implement the four names above**
- [ ] **Step 4: Run them; they pass**

### Task 2: The fit

**Files:**
- Modify: `api/internal/service/memory_rules.go`, `api/internal/service/memory.go` (`List`), `api/internal/service/memory_facts.go` (`factsForList`)
- Test: `api/internal/service/memory_rules_test.go`, `api/internal/service/memory_rank_test.go`, `api/internal/service/memory_test.go`

**Interfaces:**
- Consumes: `rankMemoryFiles` and `rankedMemory` from Task 1.
- Produces: `MemoryIndexShortLineBytes = 250`; `buildMemoryIndex(files []model.MemoryVersion, view *memoryFactView) (index string, truncated bool)`; `memoryIndexLine(f model.MemoryVersion, limit int) string` (no newline; limit 0 means whole); `memoryIndexClosing(rest []rankedMemory) string`. `buildRankedMemoryIndex` is gone.

- [ ] **Step 1: Write the failing tests**
  - `TestMemoryIndexLine`: whole at limit 0; cut before the last whole word, trailing `,;:` dropped, ending `…`, at most 250 bytes; a multi-byte description without spaces stays valid UTF-8; a name of 300 bytes becomes the path, without the description.
  - `TestMemoryIndexClosing`: `(3 more memory files are not listed here: 1 feedback, 2 other. Search the memory folder for a topic before concluding that nothing is recorded about it.)`, and the singular form.
  - `TestBuildMemoryIndex_FitsWhole`: 200 short files give 200 lines, not truncated; lines over 250 bytes that fit together stay whole.
  - `TestBuildMemoryIndex_ShortensBeforeCutting`: 80 files with 400-byte descriptions are all listed, each line at most 250 bytes, not truncated.
  - `TestBuildMemoryIndex_CutIsBalanced`: 100 feedback, 300 project and 150 reference files with 300-byte descriptions are within both limits and truncated, every type listed, feedback twice each other type within one round, the closing line's counts equal to files minus listed; the first 8 KB holds all three types.
  - `TestMemoryService_ListRankedOnlyWhenCaughtUp` changes: facts on leaves out an all-invalid file, facts off lists it, and both deal feedback first.
- [ ] **Step 2: Run them; they fail**
- [ ] **Step 3: Implement.** Try whole lines, then lines limited to 250. If neither fits, take the longest first part within 199 lines and 25,000 bytes, then drop lines from its end until the closing line fits too.
- [ ] **Step 4: Run the service, handler and repository tests; they pass**
- [ ] **Step 5: Commit Tasks 1 and 2 together**, since Task 1 alone leaves the old builder in use

### Task 3: Labels and docs

**Files:**
- Modify: `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json` (`memories.index.ordered`, `memories.index.truncated`), `docs/ARCHITECTURE.md` (the ranked index paragraph), `docs/superpowers/specs/2026-12-07-graphiti-memory-curation-design.md` (a line in section 9 pointing at the new design)

- [ ] **Step 1: Change the text.** English: `Ordered by type and date`, and `Claude only sees the first 200 lines or 25 KB of this index. Files that don't fit are left out of the index but still load.`
- [ ] **Step 2: Run `make test-web` and the docs lint; both pass**
- [ ] **Step 3: Commit**

### Task 4: The live check

- [ ] **Step 1:** In a clean copy outside the worktree, run the built `buildMemoryIndex` over an export of every repository's live memories, and report files, listed, lines, bytes and counts per type to the owner. Nothing is written to Weaver.
- [ ] **Step 2:** Full API tests, then one fresh review of the branch.
