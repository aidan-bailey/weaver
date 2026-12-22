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

- **Navigation outside the page is not guarded:** the app sidebar, the command palette and the browser's back button leave without asking. That is accepted; `beforeunload` covers only closing and reloading. The work item page is the exception: it registers its check with `NavigationGuardContext` (`web/src/contexts/NavigationGuardContext.tsx`), whose `guardedNavigate` the sidebar, the palette and a switch of namespace call, so they ask there too. Links in the page and in the dock beside it go through the same context's `guardLinkClick`, one `onClickCapture` on the root of each. A new way off the page must call one of the two; neither asks for a target on the path already open. Only the browser's back button and signing out still leave it without asking. The held target belongs to the page that asked: Back drops it with the question, since a target kept past its page would send the reader on from the next one.
- **A page that stays mounted when its route moves to another record keeps that record's drafts too.** `/items/1` and `/items/2` render one `WorkItemDetailPage`, so a title typed on the first showed on the second, and Save wrote it there. Keep typed text in a map keyed by the path (`edits` in `web/src/pages/WorkItemDetailPage.tsx`), and give the part with forms of its own `key={itemPath}`, so that what they hold goes with the record. `test/e2e/tests/workitems/item-switch-edits.spec.ts` covers it.
- **A form deep inside the work item page reports its typed text with `useUnsavedForm(unsaved)`** (`web/src/contexts/UnsavedFormsContext.tsx`). The page wraps its content in `UnsavedFormsProvider` and asks while any form reports; the report ends when the text is cleared or the form goes away. Don't end it while a save is pending (`&& !mutation.isPending`): the save can fail, and `UnsavedFormsTab` unmounts a hidden form that reports nothing, text, error and all. Clear the text on success instead, and a question that is open then goes on by itself. A new form there that skips the hook drops its text on a link click with every check green. Outside such a page the hook does nothing, so a component used in both places needs no prop. `test/e2e/tests/workitems/item-switch-edits.spec.ts` covers the time entry, the sub-item, the file note, the inline comment and its replies.
- **Clear the draft when the address leaves it,** or a stale draft keeps the guard asking on a page with nothing to lose.
- **Show a load error in place of the editor only while the query has no data** (`query.data ? null : query.error`). The app refetches on every window focus (`refetchOnWindowFocus` in `web/src/main.tsx`), and a refetch that fails keeps `data` but sets `error`, so a page that swaps the editor for its error view on `error` alone unmounts the draft, guard and all, when the admin comes back to the tab while the API is away. Model: `SystemAssistantAgentPage` (`web/src/pages/SystemAssistantAgentPage.tsx`) and its test `a refetch that fails keeps the editor and its draft` in `test/e2e/tests/admin/assistant-agents.spec.ts`.

## What the gates won't tell you

Vitest has no DOM and lint can't see a missing `guard`, so a new way out of the page that skips `guard` is caught only by an E2E test that edits, uses it and expects the prompt. The real gaps are a control that calls `navigate()` itself instead of rendering an `<a>` (as `onStart`, `onDeleted` and `afterWrite` in `RepositoryMemoriesPage` do, correctly, because they run after a save or start an edit), and a link outside the page's React subtree. A link in a portal is not a gap: React synthetic events bubble through portals to the page root's `onClickCapture`.
