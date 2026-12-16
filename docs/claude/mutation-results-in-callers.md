# A mutation's result read through `mutate`'s callback

**Symptom:** after a call that can take a while or that refetches a lot, the success step never runs (the dock doesn't open, the dialog stays), or an earlier call's warnings or failures vanish without a trace. Lint, typecheck and Vitest stay green.

**Cause:** TanStack Query fires a callback passed to `mutation.mutate(vars, { onSuccess })` only for the latest call, and only while the component that called it is still mounted. A status move that runs transition actions can take a minute, so a second move can start before the first settles and the first one's callback is dropped. A started agent's refetch swaps the header's Start button, with its `StartAgentModal`, for the session badge, so the modal unmounts before its callback fires.

**Rule:** read a mutation's result with `await mutation.mutateAsync(...)` in the caller when the mutation can run again before it settles or when what it refetches can unmount the caller. Disabling the control while `isPending` also works for the first case.

## Models

- `moveItem` in `web/src/components/workitems/BoardView.tsx`: `mutateAsync`.
- The bulk toolbar in `web/src/pages/WorkItemListPage.tsx`: `mutate` with an `onSuccess`, safe because the control is disabled while pending.
- `submit` in `web/src/components/agent/StartAgentModal.tsx` and `useGraphItemMove`: both `mutateAsync`.

## What the gates won't tell you

`test/e2e/tests/workitems/agent-session.spec.ts` covers the start modal. A new caller of a mutation with a long or refetch-heavy effect has no test of its own.
