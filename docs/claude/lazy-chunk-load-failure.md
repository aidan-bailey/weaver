# A lazy-loaded chunk that fails to load

**Symptom:** a page goes white when a `React.lazy` chunk can't be fetched: a network blip, or a self-hosted upgrade while the tab was open, which removes the old hashed `assets/<Name>-<hash>.js`. Or the view's Retry button shows the same error again, however often it is clicked.

**Cause:** `web/src` has no app-wide error boundary, so the rejected `import()` throws out of `Suspense` and React 19 unmounts the root. And a Retry that only creates a fresh `lazy()` re-runs `import()` on the same URL, which Chromium answers from the failed entry it keeps in the page's module map, without fetching again.

**Rule:** wrap each `Suspense` around a lazy component in a local error boundary (a class with `getDerivedStateFromError`) that renders the view's error and a Retry. Make Retry reload the page (`window.location.reload()`), with the view's state in the address so nothing is lost: only a new page fetches the chunk again, and after an upgrade only the new page knows the new chunk's name.

## Example

`CanvasBoundary` in `web/src/components/repositories/memories/MemoryGraphView.tsx` wraps the lazy `MemoryGraphCanvas`. The `test/e2e/tests/projects/memory-graph.spec.ts` test "the graph shows current facts, …" aborts the chunk with `page.route('**/assets/MemoryGraphCanvas-*.js', (r) => r.abort())`, reloads, expects the error and Retry, unroutes, and clicks Retry.

## What the gates won't tell you

Lint, typecheck, Vitest and the build all pass, since none of them loads a chunk in a browser. Only an E2E test that aborts the chunk's request shows the white page, or a Retry that never recovers: a fresh `lazy()` as Retry failed that test in Chromium.
