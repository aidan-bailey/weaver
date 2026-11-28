# api/internal/database

The Postgres connection and the migration runner (golang-migrate, applied with `Up` on API startup and by `-migrate-only`). Migrations are the numbered `*.up.sql` / `*.down.sql` pairs in `api/internal/database/migrations/`, embedded in the binary.

## Rules when modifying this package

- **Never edit, rename or delete a migration that has reached `main`; change the schema with a new pair from `make migrate-new name=<snake_case>`.** An install that already applied a migration never runs it again, so an edit reaches only fresh databases. **Convention** — installs on the same version with different schemas, found only when a later migration fails on one of them.
- **Take the next number only from `make migrate-new`, and rebase onto `main` before merging a branch that adds one.** Two branches that each add the same number collide, and golang-migrate refuses a duplicate version at startup. **Convention** — an API that won't boot after a merge.
- **Store times as `timestamptz` in UTC.** The frontend converts to the user's timezone, so a local time is shifted twice. **Convention** — timestamps off by the server's offset.
