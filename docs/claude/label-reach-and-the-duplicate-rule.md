# Label reach and the duplicate rule

**Symptom:** an item carries a label it can no longer be offered (a repository label after the repository was unassigned or unlinked, a namespace label after the project moved), or a project holds two labels that look the same on one item, with no error. Or a change to how repositories or projects are assigned passes every fake-backed test and the DB-backed ones fail.

**Cause:** a label is attached to an item by id, and nothing in the schema says the label still *reaches* the item. Reach is derived from four relations: the item's project, that project's namespace, the repositories assigned to the project, and the repositories linked to the item. A write that changes one of those relations changes what reaches every affected item. The name rule (`LabelClashes`) reads other labels, so two concurrent writers can each see a free name.

**Rule:** a write that changes what reaches an item must strip the labels that stop reaching, or check the names that start to meet, in the same transaction, and a write that can create a name clash takes the label rule lock first.

## Reach

A label reaches an item when it is global, or belongs to the namespace of the item's project, or to the item's project, or to a repository that is both linked to the item and assigned to the item's project. A project with no namespace is reached by global labels, its own, and the labels of the repositories assigned to it (on the items that link them); only the namespace branch drops out. Labels of a soft-deleted project or repository do not count anywhere: queries join the owner with `deleted_at IS NULL` in the `ON` clause (`labelFrom` in `api/internal/repository/label_sql.go`), and `itemLabelsJSON` hides the labels of a soft-deleted repository on item reads.

A label already on an item can always be removed, and kept in a replacing write, even when it no longer reaches the item (`api/internal/service/workitem_labels.go`); only adding needs reach.

## The duplicate rule

`LabelClashes` (`api/internal/service/label_rule.go`) is a pure function over the target and the peer labels with the same lower-cased name. The peers come from a query in the same transaction as the write.

| New label's scope | Its name must not be used by |
|---|---|
| Global | any label at any scope |
| Namespace | global; this namespace; any project in the namespace; any repository in the namespace |
| Project | global; the project's namespace; this project; any repository assigned to the project |
| Repository | global; the repository's namespace; this repository; any project it is assigned to |

Two repositories are never compared with each other. A clash is a 409 with a `label_name_taken_<scope>` key (`label_name_taken_many` for several). Per-owner unique indexes on the lower-cased name are the database's backstop for one owner only.

## The lock

`labelRuleLockSQL` (`SELECT pg_advisory_xact_lock(606000001)`, `api/internal/repository/label_sql.go`) is one lock for the whole rule, held to the end of the transaction. Four writers take it, each as the first statement of its transaction, before the peer query:

- label create and rename, through `LabelRepository.WithRuleLock` (`api/internal/repository/label.go`);
- `AssignRepo` and `MoveProject` (`api/internal/repository/label_reach.go`).

A new write that assigns a repository, moves a project, or otherwise creates a label name takes it too, and the peer check must run after the lock, not before. Everything the check compares is read under the lock too: `LabelService.Create` reads a project label's namespace again inside it (`LabelTx.ProjectNamespace`), as a rename re-reads the label (`LabelTx.Get`), and `AssignRepo` checks in its insert that the repository is still live and in the project's namespace. A value read before the lock is stale by the time a waiter gets it.

## Adding labels to an item

The service resolves what an item may be given before any transaction, so `LabelRepository.ChangeItemLabels` (`api/internal/repository/label.go`) checks reach again. It takes no rule lock; it takes `FOR KEY SHARE` locks, before its first write and in this order, on the item's project row, the item's repository links, the project's repository assignments and the labels it adds (`lockItemProjectQuery` and the queries after it in `api/internal/repository/label_sql.go`), then adds only labels that still reach the item, failing the change with `label_not_applicable` otherwise. Each stripping write locks one of those rows exclusively before it strips (`MoveProject` the project `FOR UPDATE`; `UnlinkRepo`, `UnassignRepo`, `DeleteRepo` and a label delete delete the row), so it either commits before the add's lock and the add sees it, or waits and strips the new rows after. A new write that shrinks reach must do the same: lock exclusively one of these rows before its strip, or add its row to that list.

## Which tests pin the rules

`make test-db` runs the `TestDB_*` ones; the rest run in `make test-api`.

- Strips: `TestDB_UnassignRepo_StripsEveryItem` and `TestDB_UnlinkRepo_StripsOneItem`.
- The lock: `TestDB_LabelRuleLock_SerialisesWriters`. A create racing a move: `TestDB_ProjectLabelCreate_SerialisedWithMove`.
- The service reading what the check compares under the lock: `TestLabels_Update_StaleLoad` and `TestLabels_Create_ProjectMovedBeforeLock`.

## What each operation does

All in `LabelRepository` (`api/internal/repository/label_reach.go`), each in one transaction:

| Operation | Checks | Writes |
|---|---|---|
| `AssignRepo` | lock; the repository is live and in the project's namespace (else `model.ErrNotFound`, which the service reports as `repo_not_in_namespace`); the repository's label names against the project's own (`repo_label_clash`, 409, nothing assigned) | the assignment |
| `UnassignRepo` | none | removes the assignment and the repository's labels from every item of the project; item links stay |
| `UnlinkRepo` | none | removes the link and the repository's labels from that item |
| `DeleteRepo` | none | soft-deletes the repository and hard-deletes its labels (no events: the label is gone) |
| `MoveProject` | lock; the project's label names against the target namespace's (`project_label_clash`, 409) | the namespace, old-namespace labels the items carry converted to project labels (or pointed at the target's label of that name), assignments cleared, repository labels stripped |

The services write one `unlabeled` event per stripped label from what the repository returns (`RecordLabelsStripped`). Assigning or linking again does not bring labels back.

**The one unchecked namespace write is `NamespaceService.backfillProjects`.** At startup it gives each namespace-less project the default namespace, without the lock or a clash check. That is not a reachable gap: HTTP project creation always carries a namespace id (`middleware.Namespace` resolves an empty slug to the default namespace), so namespace-less rows are legacy, and they are backfilled in the same startup that runs migration `000086`, before a namespace label can exist. Do not copy that shortcut for a write that can run later.

## Procedure: a new write that changes reach

1. List which of the four relations the write changes (project, namespace, repository assignment, item link). Each one that shrinks reach strips; each one that grows it checks names.
2. Add it to `LabelRepository` beside the operations above, not to the plain repository for the table. Callers go through `LabelRepository` only, as the `api/CLAUDE.md` rule says.
3. Take the lock first if it can create a clash. Run the check or the strip in the same `sql.Tx` as the write. If it shrinks reach, lock exclusively, before the strip, a row `ChangeItemLabels` share-locks (see above), or a concurrent add lands after the strip.
4. Return what was stripped (`[]model.StrippedLabel`) and have the service record the `unlabeled` events after the commit.
5. Add a `TestDB_*` test (`api/internal/repository/label_db_test.go`) for the strip or the clash, and a handler test that sends the request.

Checklist: **a new write that changes what reaches an item must strip or check in the same transaction.** A strip or check in a second transaction leaves a window where the item holds a label it can't reach, and a crash in the window keeps it.

## Adding a label scope

The queries that decide reach branch on the scope: `listLabelsReachingProjectQuery`, `reachingItemLabelsQuery` and the peer query behind `LabelClashes` (`labelPeersQuery`), all in `api/internal/repository/label_sql.go`. A new scope needs a branch in each, a row in the table above, a branch in `LabelClashes`, and its owner's row among the locks `ChangeItemLabels` takes. The item read fragments (`itemLabelsJSON`, `itemLabelNames`) and the filter SQL read the labels attached to an item and join only the repository, for the qualified name and to hide a soft-deleted repository's labels; a new owner whose name or deletion must show there needs a join of its own. Grep for `'repository'` in `api/internal/repository/label*.go` for the places.

## Running the DB-backed tests

The reach and lock code is covered only by `TestDB_*` tests, which `go test` skips without `WEAVER_TEST_DATABASE_URL` and which CI does not run.

```bash
make test-db     # a throwaway pgvector Postgres in Docker, runs api/internal/database and api/internal/repository TestDB_*
```

`scripts/db-test.sh` starts the container and sets `WEAVER_TEST_DATABASE_URL`. To run one test against your own database, set that variable and run `cd api && go test ./internal/repository/... -run '^TestDB_LabelRuleLock_SerialisesWriters$' -count=1 -v`. A package's coverage figure from `make test-api` leaves these paths out; add `-cover` to the same command to see it with them.

## Traps when testing labels in E2E

- **`getByRole('option')` also matches native `<option>` elements** (every `<select>` on the page). Scope label options to `page.getByRole('listbox')`, or to the popover that holds it.
- **The item picker's popover (`LabelPicker`) is portalled to the body, outside the item sidebar and the create dialog.** A locator scoped to `getByRole('complementary', { name: 'Properties' })` or to the dialog never finds its filter, options or inline create form; scope to the page (the `labelForm` helper in `test/e2e/tests/workitems/labels.spec.ts` finds the form).
- **The item sidebar's repository multi-select (`RepositorySelect`, opened from "Select repositories") has checkboxes controlled by the item's saved repository links.** A box changes only after the link is saved, and `check()` verifies the new state straight after its click, so it fails with "did not change its state". Use `click()`, then poll the API (`expect.poll` on `api.listWorkItemRepositories` in `test/e2e/lib/api.ts`) for the item's repositories, as `test/e2e/tests/workitems/labels.spec.ts` does.
- **A repository label shows only for a repository that is linked to the item and assigned to the project.** A spec that expects one in the picker has to do both.

## What the gates won't tell you

`make test-api` passes with every reach and lock path unrun: the fake-backed tests cover the service's decisions, and only `make test-db` runs the SQL. Run it for any change under `api/internal/repository/label_reach.go`, `api/internal/repository/label.go` or `api/internal/repository/label_sql.go`.
