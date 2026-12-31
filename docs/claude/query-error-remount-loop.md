# A component that remounts on its own query's error

**Symptom:** a page spins forever, or flickers between a spinner and an error, when a request fails with a 4xx. An E2E test that expects the error text times out. It happens even though `retry` returns false for 4xx.

**Cause:** TanStack Query refetches an errored query when a new observer mounts (`refetchOnMount` defaults to true, and a query in error state is always stale). Suppose a parent renders a spinner *instead of* the component that owns a query while that query is in error. The parent unmounts the component, which drops the observer. Later it remounts the component, which adds a new observer, so the query refetches and goes back to `pending`. That brings back the parent's "pending" branch, and the cycle repeats.

**Rule:** while a query is in error, keep the component that observes it mounted. Pass a prop that changes what it renders (`settling`, `loading`), and don't swap it out for another element.

## Example

`web/src/pages/RepositoryPage.tsx` shows a spinner while the wrong-mode redirect decides whether a `blob/` URL that failed with `path_not_found` is really a folder. Unmounting `FileView` during that wait looped forever. The fix keeps `FileView` mounted with `settling={redirect.pending}`, and `FileView` shows the spinner in place of its error panel (`web/src/components/repositories/code/FileView.tsx`).

## What the gates won't tell you

Lint, typecheck and Vitest all pass, since Vitest has no DOM and doesn't mount components. Only an E2E test that drives the failing request (`missing path on a ref` in `test/e2e/tests/projects/repo-viewer.spec.ts`) catches the loop.

## A failed refetch keeps the last data

**Symptom:** a bar or panel that hides itself on a failed request keeps showing its last figures after one transient 5xx, undimmed and no longer updating, for as long as the page stays open.

**Cause:** in TanStack Query v5 a failed refetch sets `status: 'error'` but keeps `data` and `dataUpdatedAt` from the last success. A component that hides on error by checking `!data` therefore never hides, and a `now` taken from `dataUpdatedAt` freezes with the figures. A function-form `refetchInterval` or `refetchOnWindowFocus` that returns false on `query.state.status === 'error'` stops for every error, transient ones included, so nothing ever asks again.

**Rule:** hide on `isError` as well as on `!data` (keeping the component mounted, per the rule above), and stop polling only on a status that will not change, such as a 403 (`isForbidden`, `web/src/utils/apiError.ts`): `refetchInterval: (query) => (isForbidden(query.state.error) ? false : POLL_MS)`. The function forms receive only the `query`, so read `query.state.error`.

Model: `useAgentAccounts` (`web/src/hooks/useGlobal.ts`) and `AgentAccountBar` (`web/src/components/agent/AgentAccountBar.tsx`).

## Placeholder data looks like an answer

**Symptom:** for the moment a new key's answer is on its way, a page says that something is missing or gone, or shows an error about it, though the answer then has it.

**Cause:** while TanStack Query shows `placeholderData`, the query's `status` is `success` and `isPending` is false. The data is another key's.

**Rule:** "its answer isn't there yet" is `isPending || isPlaceholderData`. Ask both before concluding anything from what a query has not answered, or from what another query says beside it.

Model: `nodeOnItsWay` in `web/src/hooks/useCodeGraph.ts`: a newer graph may have the node in another group, so the group's "not found" is held back until the node's own answer is here. `a new graph that has the node in another group shows it there` (`test/e2e/tests/projects/code-graph.spec.ts`) holds it; Vitest, without a DOM, does not.

