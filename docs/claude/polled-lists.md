# Polled lists: elapsed time, a row's dialog, and a page that names its item late

**Symptom:** a "Waiting 3m" on a row that never changes while nothing else does; a confirm dialog that vanishes while the user reads it, when its row moves to another group; the dock showing General, or a "Not the page you are on" mark, for the moment a page takes to load the thing that names its item, and a second `POST …/assistant/conversations/items/open`.

**Cause:** three things the agent lists (the dock's list, the workspace rail, the Feed) and the dock's provider meet, all found building ADEVT-1418:

- A poll that returns unchanged data re-renders nothing: TanStack Query keeps the old object, so a time computed in render stands still. And a render may not read the clock at all: `Date.now()` in a component body fails the `react-hooks/purity` lint.
- A list drawn as one `<ul>` per group unmounts a row and mounts it again when its group changes (working to "Needs your answer", "Needs your answer" to "Finished, to review"). State the row owns, an open dialog included, goes with it. The refetch a mutation starts does the same to a row that leaves the list.
- A page whose path names no item (`PullRequestPage`) can tell the dock its item only after its own query loads, and a child's report is a state update the provider's route effect has not seen in the render where the path changed. The route effect therefore runs once for "no item" before the report arrives.

**Rule:**

- A list that shows how long something has waited reads the time from `useNow(tickMs)` (`web/src/hooks/useNow.ts`), once in the list, and hands `now` down to `waitedFor(since, now)` (`web/src/utils/needsYou.ts`). Never one clock per row, and never a time with no `since`.
- A dialog opened from a row is owned above every list the row can move between: `Dock` owns the dock list's `CloseAgentModal` and `CloseItemModal`, `AgentRail` the rail's, and the rows draw only `CloseAgentIcon`. A group heading's button reports and does not own its dialog (`CloseFinishedButton` with `onOpen`), because the group can empty and unmount it. `CloseAgentButton` (which owns its dialog) is for a row that cannot regroup: a table's row, the Feed's entry. Read the mutation with `await mutateAsync()` either way.
- A page that reports its item to the dock reports itself pending while it loads (`useDockPageItem(item, pullRequest, pending)`, `web/src/hooks/useDock.ts`), and `pending` must turn false when the load fails or the path is malformed, or the dock holds its route for ever. The provider writes the report to a ref at once and its route effect holds (no commit, no page item change) while a page on the current pathname has reported.

## What the gates won't tell you

Vitest has no DOM, so none of the three shows there, and lint catches only the clock read in render. The E2E tests that pin them: the regroup under an open dialog in `test/e2e/tests/workitems/agent-close.spec.ts`; the pull request page's hold (one lookup, no mark) in `test/e2e/tests/admin/assistant.spec.ts`; the no-flash moves in `test/e2e/tests/workitems/agents-dock.spec.ts` and `test/e2e/tests/workitems/agents-workspace-pull-request.spec.ts`. No test watches a waiting time advance: a row's time is checked once, against a fresh session.
