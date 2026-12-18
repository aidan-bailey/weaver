# Checking a new SQL query against Postgres

**Symptom:** a new or changed repository query passes `go test` and fails on the first real call with `operator does not exist`, `could not determine data type of parameter $N` or `column ... does not exist`; or you need to know that a query parses before the E2E stack's build (minutes) is worth starting.

**Cause:** repository tests mock the database or pin the query's text with substring checks, so no Go test sends the SQL to Postgres. Only the E2E stack does, and that takes a build. Postgres also types a bare parameter from its context: two bare parameters in one `CASE` branch pair (`CASE WHEN $1 THEN $2 ELSE $3 END`) are typed `text`, so comparing the result with a `timestamptz` column fails, and the same text passes every substring check.

**Rule:** run a new query through a throwaway Postgres that has every migration applied, with `PREPARE`, before committing it; finish with the E2E spec ([`e2e-one-spec-docker.md`](e2e-one-spec-docker.md)).

## Procedure

`scripts/pg-scratch.sh` starts `pgvector/pgvector:pg16` on tmpfs, applies every `*.up.sql` in `api/internal/database/migrations/` in order, runs each SQL file you give it with `ON_ERROR_STOP`, and removes the container. Exit 0 means all of it applied.

```bash
cat > /tmp/check.sql <<'SQL'
PREPARE q AS
  SELECT count(*) FROM github_issue_syncs
  WHERE last_synced_at = CASE WHEN $1::bool THEN $2::timestamptz ELSE $3::timestamptz END;
SQL
loom job run -d "check SQL" -- scripts/pg-scratch.sh /tmp/check.sql
```

Copy the query out of its Go constant, write each parameter as `$N` with an explicit cast wherever Postgres cannot infer its type (a bare `CASE` result, an `IS NULL` test, a function argument), and `PREPARE` it. `PREPARE` plans the statement without running it, so it catches syntax errors, unknown columns and type mismatches with no data. To check what a query returns, insert rows and `EXECUTE` it instead.

## Traps

- **Put the cast in the Go query too.** A cast that makes `PREPARE` pass but is missing from the constant fixes nothing; keep the two identical.
- **Each SQL file runs in its own `psql` session.** A statement `PREPARE`d in one file is gone in the next (`prepared statement "q" does not exist`), so keep the `PREPARE`s and the `EXECUTE`s that use them in one file.
- **The script uses the worktree's migrations.** A migration you are still writing is applied as it stands, so a mistake in it fails here as `MIGRATION FAILED: <file>`.
- **Docker must be able to pull `pgvector/pgvector:pg16`.** The E2E stack and the dev services use the same image, so it is normally cached.
- **To check what a query returns, a `TestDB_*` test beats an E2E build, but its database holds the schema only.** `dbtest.Migrated(t)` gives each test its own migrated database (`make test-db` runs them), and the rows the services seed at startup are missing: the built-in Task and Ticket workflows come from `WorkflowService.SeedDefaultWorkflows`, not a migration. A test that needs them calls the seed itself; model: `TestDB_ListAllStatuses_EverySystemWorkflowBuiltInWins` (`api/internal/repository/workflow_db_test.go`).
- **A both-ways item finding is stored in UUID order.** `item_findings` keeps a `duplicate`, `overlap` or `conflict` with its two items as `item_a_id < item_b_id`, so a test or query that finds one by `item_a_id` (or `row.A`) equal to the reporting item misses it whenever the other item's UUID is lower: a `TestDB_*` test that dismissed a duplicate that way passed or failed by UUID order. Select it by kind and both sides.

## Rules to read a new query against

`PREPARE` checks neither of these two rules of `api/CLAUDE.md`; read the query against each before you run it.

- **Soft-deleted rows.** Every query on a soft-deletable table filters `WHERE deleted_at IS NULL`, and on the right side of a `LEFT JOIN` the filter goes in the `ON` clause. `source_repositories` and `work_items` are such tables: deleting one only sets `deleted_at`, so a foreign key's `ON DELETE` action toward it never fires. On the right side of a `LEFT JOIN`, the filter in `WHERE` turns the outer join into an inner one.
- **`FOR UPDATE` that may wait.** The statement selects only the locked row's own columns, and a joined value (a current version, a counter) is read in a second statement after the lock. Under read committed, a statement that waited re-checks only the locked row, so a check on the joined value (an unchanged-write skip, a limit) fails only under concurrent writes. Model: `lockFileQuery` (`api/internal/repository/memory.go`), pinned by `TestMemoryPut_HashReadAfterLock`.

## What the gates won't tell you

`PREPARE` proves a statement is valid, not that it returns the right rows: a join that drops a row, or a `deleted_at` filter in the wrong clause, still prepares. Only a `TestDB_*` test or an E2E spec with data does that.
