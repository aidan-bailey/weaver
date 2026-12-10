#!/usr/bin/env bash
# Runs the Go tests named TestDB_* against a throwaway Postgres container.
set -euo pipefail
name="weaver-dbtest-$$"
docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 pgvector/pgvector:pg16 >/dev/null
trap 'docker stop "$name" >/dev/null 2>&1 || true' EXIT
port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
until docker exec "$name" pg_isready -U postgres >/dev/null 2>&1; do sleep 0.5; done
export WEAVER_TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
cd api && go test ./internal/database/... ./internal/repository/... -run '^TestDB_' -count=1 -v
