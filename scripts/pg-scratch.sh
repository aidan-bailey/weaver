#!/usr/bin/env bash
# Usage: scripts/pg-scratch.sh [sql-file ...]   (guide: docs/claude/checking-sql-against-postgres.md)
# Boots a throwaway Postgres (pgvector/pgvector:pg16, data on tmpfs), applies every
# up migration of this worktree in order, runs each given SQL file with
# ON_ERROR_STOP, then removes the container. Exit 0 means everything applied.
set -euo pipefail
ROOT="$(git rev-parse --show-toplevel)"
NAME="weaver-pg-scratch-$$"
docker run -d --rm --name "$NAME" --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD=x -v "$ROOT/api/internal/database/migrations:/m:ro" \
  pgvector/pgvector:pg16 >/dev/null
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true' EXIT
PSQL=(docker exec -i -e PGPASSWORD=x "$NAME" psql -q -h 127.0.0.1 -U postgres -v ON_ERROR_STOP=1)
for _ in $(seq 1 120); do
  if "${PSQL[@]}" -c 'select 1' >/dev/null 2>&1; then break; fi
  sleep 0.5
done
"${PSQL[@]}" -c 'select 1' >/dev/null
for f in $(ls "$ROOT/api/internal/database/migrations" | grep '\.up\.sql$' | sort); do
  "${PSQL[@]}" -f "/m/$f" >/dev/null || { echo "MIGRATION FAILED: $f"; exit 1; }
done
echo "migrations applied: $(ls "$ROOT/api/internal/database/migrations" | grep -c '\.up\.sql$')"
for sql in "$@"; do
  echo "--- $sql"
  "${PSQL[@]}" < "$sql"
done
