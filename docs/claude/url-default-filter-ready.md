# A page that writes a default filter to the URL before it queries

**Symptom.** A page whose first visit should start on a default filter loads everything once, unfiltered, then loads again with the filter. Or it starts filtered on the first visit and unfiltered after a namespace switch or a click on its own sidebar link.

**Cause.** Two facts about React Router, neither visible in the page's code:

- `BrowserRouter` applies a location change inside `React.startTransition`. A `setState` called beside `setSearchParams` is an urgent update and can commit first, so for one render the flag says "ready" while the URL still has no filter.
- A page stays mounted when only its route params change. `/d/graph` to `/acme/graph` is the same `:namespace/graph` route, so `useState` and `useRef` values from the first visit are still there on what the user sees as a new page.

**Rule.** Read "the default is in place" from the location, never from state set beside the URL write, and tie "this visit" to the navigation, never to the mount.

## How the Graph page does it

`useGlobalItemsFilters` (`web/src/hooks/useGlobalItemsFilters.ts`), with `defaultStatus`:

- `ready` is computed in render from the search params and the location's state. The page passes it as its query's `enabled`.
- Every URL write the hook makes carries router state naming the visit it belongs to (`filterWriteState` and `filterVisit` in `web/src/utils/globalItemsParams.ts`). A navigation the hook did not make (a link, a scope switch) has no such state, so it begins a new visit and gets the default again.
- A visit is marked settled only once its URL has params, so a filter the user empties by hand stays empty for the rest of that visit.

`useProjectItemsView` (`web/src/hooks/useProjectItemsView.ts`) is the project-level counterpart: it applies the URL, the remembered state or the default in an effect and reports `initialized`, which `ProjectGraphPage` passes as `enabled`.

## Traps

- **A stray param that the page ignores still counts as "the URL has params".** `/d/graph?view=list` skipped the default until `urlHasGlobalItemsParams` and `urlHasFilterParams` learned to leave `view` out for a page with one view.
- **Scope switches carry no params** to any page but `items` (`carryParams`, `web/src/utils/scope.ts`), so the page lands on its bare URL while mounted.
- **StrictMode runs the effect twice.** Make the default write idempotent instead of guarding it with a ref.

## What the gates won't tell you

Vitest has no DOM, so no unit test runs these hooks. The E2E tests that pin them count graph layouts on a first visit and check that the default is back after a sidebar click (`test/e2e/tests/workitems/graph-page.spec.ts`) and after a namespace switch (`test/e2e/tests/workitems/graph-page-namespace.spec.ts`); a page built the same way needs its own.
