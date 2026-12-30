# Keeping the loom stub's refusals true to loom

**Symptom:** a feature tells the user what a loom action will do (a dialog saying what lands, a button offered for a push), every E2E spec passes, and the real loom refuses the action with a 409 the feature never expected.

**Cause:** the E2E suite never meets loom: it meets the stub (`test/e2e/stubs/loom/server.mjs`), which models only the refusals someone wrote into it. Loom refuses a land, for example, over a paused, unstarted or busy session, uncommitted files in either tree, a branch with no commits or not cut from the base, a base that moved, and a tip other than the `head` sent. The stub refused only a stored `refuse` and a moved head, so a design that assumed "uncommitted files just don't land" passed its own spec, and the Land dialog told users so (ADEVT-1169, caught in the final review).

**Rule:** before a feature or a spec relies on what a loom route does, read that route's refusals in loom's own API spec (docs/specs/web-api.md in the loom repository: each route lists what it refuses), and make the stub refuse each one a spec can set up, with loom's kind of words.

## Procedure

1. Find the route in loom's API spec and list its refusals and its answer's fields.
2. For each refusal your feature could meet, decide what the UI does before the request (hide, disable with a reason, warn) or after it (show loom's words), and write that into the design.
3. Give the stub the refusal, keyed on state a spec already sets (`setStubDiff`, `setStubWhereabouts`, the session's status), and describe it in the stub's header comment.
4. Write the spec against the refusal: the UI's gate, and, where the UI can still send the request, loom's words shown as they came.

## Traps

- **A stub refusal keyed on new state changes older specs' answers.** Key it on state only the new specs set (as the land's dirty-worktree refusal keys on the diff's `uncommitted` list, which only uncommitted-view specs give), or run every spec that drives the route.
- **A refusal is more than its sentence.** Loom begins a send's refusal with `send to <title>: ` and the command list's with `list the commands of <title>: `, runs `compact`, `clear` and `model` even when its list lacks them, and keeps a command waiting while a turn runs or asks something. Look in loom's handler for such words and moments too. A new stub session starts with an ask open, so a command sent to it waits.
- **The stub's own hooks (`/__stub/...`) are not loom.** A spec that sets `refuse` tests how the UI shows a refusal, never which states loom refuses.

## What the gates won't tell you

No test compares the stub with loom. A refusal loom adds in a later version, or one the stub never had, reaches users while the suite stays green: re-read the route's refusals when a feature starts depending on a new state.
