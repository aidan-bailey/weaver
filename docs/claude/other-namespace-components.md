# A component that can show another namespace's item

**Symptom:** the dock (`web/src/components/dock/Dock.tsx`) sits beside any page, and the work item graph's cards (`web/src/components/workitems/graph/GraphSelectionCard.tsx` and `web/src/components/workitems/graph/GraphCardDetails.tsx`) sit on the All-namespaces Graph page; each can show an item from a namespace other than the active one. A request that carries no namespace goes to the active one: the pane reads the wrong item, or a 404, and a mutation lands on the wrong namespace's item. Or the pane's data is stale after an action on the item page, or blank after a namespace switch, with no error.

**Cause:** the API client scopes a request to the active namespace unless the call passes one (`nsPrefix` in `web/src/api/client.ts`). Query keys follow the same split. The active namespace's data lives under `['projects', …]` keys, which the page's own invalidations (`['projects', key, 'items']`) hit and which `syncFromUrl` (`web/src/contexts/NamespaceContext.tsx`) resets on a namespace change. Another namespace's data lives under `['namespaces', slug, …]` (`namespacedKey`, `web/src/utils/namespacedKey.ts`), which neither touches. A pane that always widened its keys would miss the page's invalidations for the active namespace; a pane that never did would share cache entries between two namespaces' items with the same key and number.

**Rule:** a component that can show another namespace's item passes that item's real namespace slug (never the URL segment `d`) to every API call and every query key and invalidation it owns, through `paneNamespace(itemNamespace, activeNamespace?.slug)` (`web/src/utils/agentDock.ts`). It returns `undefined` for the active namespace, so the pane shares the page's cache entries, and the slug otherwise. Compute it once at the top and hand the result down, as `AgentSessionPane` does (`web/src/components/agent/AgentSessionPane.tsx`). Every namespace-scoped hook it calls takes an optional `namespace` for this and routes its key through `namespacedKey`.

## Traps

- A new hook or API function the pane uses needs the `namespace` parameter in both its request and its key, or that one call quietly reads the active namespace.
- An invalidation after a mutation uses `namespacedKey(['projects', projectKey, 'items'], namespace)`, the same key the query was read under.
- The slug in a strip row (`namespace_slug`) is the real one; the URL segment for the default namespace is `d`.

## The Graph page's selection card

`GraphSelectionCard` (`web/src/components/workitems/graph/GraphSelectionCard.tsx`), its Details (`web/src/components/workitems/graph/GraphCardDetails.tsx`) and `useGraphItemMove` (`web/src/hooks/useGraphItemMove.ts`) act on a node of any namespace at the All-namespaces page `/d/graph`. Each card computes `paneNamespace(node.namespaceSlug, activeNamespace?.slug)` for its own node, not once per page, because the open cards can belong to different namespaces: the workflow and member reads, the AgentButton, the start-blocked confirm (`useStartBlockedConfirm`'s blocker list takes the namespace in its request and key), the `PATCH` and its invalidations all carry it, and so do Details' latest comment (`useComments` takes an optional `namespace`, through `nsPrefix` in the request and `namespacedKey` in the key) and its milestone (`useMilestones`). The spec, `test/e2e/tests/workitems/graph-select-namespace.spec.ts`, collects every request about the project and fails on one outside `/api/v1/<slug>/projects/<KEY>/`.

**Trap:** `POST /assistant/conversations/items/open` reopens a closed chat. A way into the dock that must not change chats (a selection, a hover) calls `showItem` (`web/src/contexts/DockContext.tsx`), which selects the item on the view the dock shows and never calls `lookUp` (the only caller of the endpoint). `pickRow` does call it when the assistant view is shown, so the closed chat comes back.

## What the gates won't tell you

Lint, typecheck and Vitest pass whichever key a hook uses: Vitest has no DOM, and `paneNamespace` itself is a pure function with a test. Only an E2E test that opens the dock on an item in a second namespace and acts on it (`test/e2e/tests/workitems/agents-dock-namespace.spec.ts`), or selects a node of one at `/d/graph` (`test/e2e/tests/workitems/graph-select-namespace.spec.ts`), catches a request that went to the wrong one.
