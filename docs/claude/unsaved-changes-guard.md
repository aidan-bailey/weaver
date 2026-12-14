# Guarding unsaved changes on a page

**Symptom:** a page with an editor crashes on render with "useBlocker must be used within a data router", or it loses a draft when the user clicks a link, reloads or closes the tab.

**Cause:** the app mounts a plain `<BrowserRouter>` (`web/src/main.tsx`), and React Router's `useBlocker` needs a data router (`createBrowserRouter`). Moving the app to one touches every route, so a page guards itself instead.

**Rule:** use `useDirtyGuard(dirty)` (`web/src/hooks/useDirtyGuard.tsx`) and keep the draft in the page, above the components that edit it.

## Procedure

1. **Keep the draft and `dirty` in the page.** A link in the sidebar or header only knows about the draft if the page does. `RepositoryMemoriesPage` holds one `Draft` and derives `dirty` from it before any early return, since hooks can't follow one.
2. **Call `useDirtyGuard(dirty)`** and render its `modal` once. It returns `guard(action)`, which runs `action` at once when clean and otherwise asks first, and registers a `beforeunload` listener while dirty.
3. **Route the page's own navigation through `guard`.** Wrap the page root in `onClickCapture` that, when dirty, calls `preventDefault` on a click on a same-origin `<a>` and runs `navigate(href)` inside `guard`; capture runs before `Link`'s handler, which skips a prevented click. Wrap Cancel buttons and non-link controls (a checkbox that changes the URL) by hand.
4. **Navigate directly, without `guard`, after a successful save.** The draft is still dirty at that moment.

## Traps

- **Navigation outside the page is not guarded:** the app sidebar, the command palette and the browser's back button leave without asking. That is accepted; `beforeunload` covers only closing and reloading.
- **Clear the draft when the address leaves it,** or a stale draft keeps the guard asking on a page with nothing to lose.
- **Show a load error in place of the editor only while the query has no data** (`query.data ? null : query.error`). The app refetches on every window focus (`refetchOnWindowFocus` in `web/src/main.tsx`), and a refetch that fails keeps `data` but sets `error`, so a page that swaps the editor for its error view on `error` alone unmounts the draft, guard and all, when the admin comes back to the tab while the API is away. Model: `SystemAssistantAgentPage` (`web/src/pages/SystemAssistantAgentPage.tsx`) and its test `a refetch that fails keeps the editor and its draft` in `test/e2e/tests/admin/assistant-agents.spec.ts`.

## What the gates won't tell you

Vitest has no DOM and lint can't see a missing `guard`, so a new way out of the page that skips `guard` is caught only by an E2E test that edits, uses it and expects the prompt. The real gaps are a control that calls `navigate()` itself instead of rendering an `<a>` (as `onStart`, `onDeleted` and `afterWrite` in `RepositoryMemoriesPage` do, correctly, because they run after a save or start an edit), and a link outside the page's React subtree. A link in a portal is not a gap: React synthetic events bubble through portals to the page root's `onClickCapture`.
