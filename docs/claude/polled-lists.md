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

## A list with Load more

Hold all of its pages in one `useInfiniteQuery` (`web/src/hooks/useItemPages.ts`), never the first page in a query and the rest in the component's state. A change to an item, the Refresh button and the refresh interval all refetch the query, so rows kept in state stayed as they were first loaded: a status changed on page two showed its old value, and a deleted row stayed. An infinite query reads every loaded page again, each from the cursor the page before it ends on now.

- End the key with `'pages'`. The one-page query of the same filter holds another shape, and the two must not share an entry; the shared prefix keeps every existing invalidation working.
- "All selected" compares the rows, never the counts: a selected row can leave the list while another joins it.
- **A Load more button calls `loadMore`, never `fetchNextPage`.** The hooks in `web/src/hooks/useItemPages.ts` return it beside the query, and `useLoadMore(query, queryKey)` makes it for any other infinite query. An infinite query runs one request at a time, and each kind cancels the other without an error. `fetchNextPage()` cancels a refetch under way, so the rows a user has just changed keep their old values; a change to the list cancels the page that is loading, so the click is lost. `loadMore` waits for a refetch and asks again when it loses its page, until the page is there, there is none left, its request fails, or the list on the page is another. Disable the button by `isLoadingMore`, which covers the wait too.
- The API answers with 100 items at most, whatever `limit` asks for, so a board has a Load more button as a list does. Under a board that fills the window it goes with `PAGED_BOARD_PAGE_CLASS` and `PAGED_BOARD_CLASS` (`web/src/components/workitems/pagedBoard.ts`), or in a short window the columns lie over it and take its clicks.
- A number beside a heading counts what the whole list has, not the pages loaded: the inbox asks for its total without completed items while more pages wait, since what those pages hold is unknown until they load.

`test/e2e/tests/workitems/item-lists-paging.spec.ts` covers it, and `web/src/utils/loadNextPage.test.ts` the order of a refetch and a page.

## What the gates won't tell you

Vitest has no DOM, so none of the first three shows there, and lint catches only the clock read in render. The E2E tests that pin them: the regroup under an open dialog in `test/e2e/tests/workitems/agent-close.spec.ts`; the pull request page's hold (one lookup, no mark) in `test/e2e/tests/admin/assistant.spec.ts`; the no-flash moves in `test/e2e/tests/workitems/agents-dock.spec.ts` and `test/e2e/tests/workitems/agents-workspace-pull-request.spec.ts`. No test watches a waiting time advance: a row's time is checked once, against a fresh session.
