---
status: approved
---

# A balanced MEMORY.md index

A small change to the index Weaver generates for a repository's memories. It replaces the order in
section 9 of `docs/superpowers/specs/2026-12-07-graphiti-memory-curation-design.md`; the rest of
that section holds.

## Intent

Claude reads only the first 200 lines or 25,000 bytes of MEMORY.md when a session starts, and
Weaver stops the index there. The index is sorted by type, feedback first, so in a large
repository feedback takes all of it. On 2026-12-30 prader-rs had 564 files and an index of 78
lines, every one feedback: no session was told that its 294 project and 169 reference files
exist. The loom and Kermit repositories lost all their reference files the same way.

The owner wants sessions to see what a repository remembers, of every type, and to know when the
index isn't complete.

## Goals

- Every type a repository has appears in its index, with feedback given the most room.
- The files listed are the ones written most recently, not the ones uploaded most recently.
- A cut index says how many files it leaves out and what to do about it.

## Non-goals

- Listing every file: prader-rs's full index is 186 KB.
- Changing the 200-line and 25,000-byte limits, which are Claude's, or what Loom does.
- Merging or deleting memories. That is curation's job, and the owner's.

## Approaches

- **A. Weighted turns, long lines shortened. Chosen by the owner on 2026-12-30.** Feedback gets two
  places for each one another type gets, and lines over 250 bytes are shortened when the index
  would not fit otherwise. About 50 feedback, 25 project and 25 reference files for prader-rs, all
  of Kermit's 104, nearly all of loom's 115. Costs the end of some descriptions.
- **B. Equal turns, full lines.** Descriptions stay whole, but prader-rs would list about 26
  feedback files in place of 76, and feedback holds the owner's working rules.
- **C. A complete list per type, in files of their own.** Nothing is left out, but it needs a Loom
  change, and helps only a session that opens the extra file.

## The design

### Order

Files are split by type as today: feedback, user, project, reference, then any other or no type.
The index is dealt in rounds. Each round takes the next two feedback files, then the next one of
every other type; a type with none left is passed over. The lines stay in the order they were
dealt, so any first part of the index is balanced too. That matters to the assistant, which shows
a chat only the first 8 KB of a tagged repository's index (`cutMemoryIndex`).

Within a type: files with no invalid facts first, as today, then the most recently written, then
undated files, then by path. A file whose current facts are all invalid is still left out.

### When a file was written

A file's version time is when Weaver received it, which for an imported file is the day of the
import. So:

1. Version 2 or later: the version's time. The content changed then.
2. Version 1 whose frontmatter has a valid `modified` time (under `metadata`, or at the top
   level): that time, but never later than the version's own.
3. Version 1 without one: the version's time, unless Loom's import wrote it (agent
   `loom-import`). Then the file is undated.

In prader-rs that dates 439 of the 564 files and leaves 125 undated.

### Fitting

1. If every line fits as it is within both limits, nothing is shortened and nothing is added.
2. Otherwise each line over 250 bytes is shortened to at most 250, at a word boundary, ending in
   "…". Only the description is shortened. A link that is over 250 bytes by itself drops the
   description, and uses the file's path as its name when that is shorter. A link is never
   broken, so a path near its 255-byte limit can still make a longer line.
3. If the shortened lines still don't all fit, the index stops where it must and ends with one
   more line, for which room is kept within both limits:

   ```
   (462 more memory files are not listed here: 51 feedback, 268 project, 143 reference. Search the memory folder for a topic before concluding that nothing is recorded about it.)
   ```

   It counts only types that have unlisted files, and doesn't count files left out for invalid
   facts. `index_truncated` is true in this case only, as today.

### With memory facts off

The same order and limits apply with no invalid facts, in place of today's order by path, which has
the same fault. `index_source` keeps its two values. The label the memories page shows for
`frontmatter`, "Ordered by path", becomes "Ordered by type and date", in all nine locales.

## What it touches

- `api/internal/service/memory_rank.go` and `api/internal/service/memory_rules.go`: one builder for
  both cases.
- `web/src/i18n/*.json`: one label. `memories.index.truncated` ("Later files are left out") also
  becomes "Files that don't fit are left out".
- The ranked index paragraph in `docs/ARCHITECTURE.md`.

There is no migration, API change or Loom change. A session gets the new index the next time Loom
loads the repository's memories, at a launch.

## Checks

- Unit tests for the dealing order, a type that runs out, a balanced first part, each dating rule,
  shortening (word boundary, multi-byte text, an over-long link), the closing line within both
  limits, and an index that fits staying whole.
- A handler or service test through `List` with facts on and off.
- Before it ships, a read-only run of the new builder over all seven repositories' live memories,
  with the counts per type reported to the owner.

## Left to the builder

Names, and how the code is split between the two files.
