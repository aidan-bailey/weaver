# The board offers the default workflow; the API checks the item type's

**Symptom:** a card on the board has no "Move to" targets, or can't be dropped on a column, although the item page offers the move. Or the board offers a move and the API refuses it with a transition error. An E2E spec that maps a type to a custom workflow can't move its item on the board.

**Cause:** `useProjectWorkflow` (`web/src/hooks/useWorkflows.ts`) resolves a workflow as type mapping, then project default, then the first default workflow. The board and the list page (`web/src/pages/WorkItemListPage.tsx`, `web/src/pages/QueueWorkItemsPage.tsx`) call it without an item type, so they always get the project default workflow's statuses and transitions. The API validates a status change against the item type's workflow: `resolveWorkflowID` in `api/internal/service/workitem.go` takes the type mapping first and the project default only when the type has none. The item page passes `item.type`, so it agrees with the API.

**Rule:** treat the board's columns and targets as the default workflow's, and the API's verdict as the item type's. Don't assume they match when a project maps a type to another workflow.

## What follows

- An E2E spec that maps a type to a custom workflow (`setProjectTypeWorkflow` in `test/e2e/lib/api.ts`) must also set that workflow as the project default (`setProjectDefaultWorkflow`, same file), or the board never offers its transitions. `test/e2e/tests/workitems/transition-actions-trigger.spec.ts` does both.
- A real project that maps a type to a workflow other than its default sees board columns and "Move to" targets that don't match what the API allows for that type's items. Fixing it means resolving the workflow per item on the board, which the board doesn't do today.

## An item outside the default workflow still has a column

`BoardView` (`web/src/components/workitems/BoardView.tsx`) adds a column for each status its items hold that the default workflow lacks, through `withHeldStatusColumns` (`web/src/utils/workItemBoard.ts`), named from the project's available statuses and placed after the last column of its category. Without it `groupIntoColumns` drops the item and the board shows nothing for it, with no error: a task in `plan` on a project whose default workflow has no `plan`. The added column exists only while an item holds its status, and its cards have no "Move to" targets, because the transitions are still the default workflow's. `an item whose status is outside the default workflow has a column` in `test/e2e/tests/workitems/board-drag.spec.ts` covers it.

## What the gates won't tell you

Vitest has no DOM and no API, and the Go tests never render a board, so only an E2E spec that drags a card of a mapped type shows the mismatch.
