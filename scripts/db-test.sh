#!/usr/bin/env bash
# Runs the Go tests named TestDB_* against a throwaway Postgres container.
set -euo pipefail
name="weaver-dbtest-$$"
docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 pgvector/pgvector:pg16 >/dev/null
trap 'docker stop "$name" >/dev/null 2>&1 || true' EXIT
port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
# Probe over TCP: the image's init phase runs a temporary server that listens
# on the unix socket only, so a socket probe can report ready too early.
ready=0
for _ in $(seq 1 120); do
  if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then ready=1; break; fi
  sleep 0.5
done
if [ "$ready" -ne 1 ]; then
  echo "Postgres container $name was not ready after 60s; last log lines:" >&2
  docker logs --tail 20 "$name" >&2 || true
  exit 1
fi
export WEAVER_TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
# An explicit timeout: under host load the repository package passes Go's
# 10-minute default and panics with no clear cause. GOFLAGS=-timeout=... overrides it.
timeout="-timeout=30m"
case " ${GOFLAGS:-} " in *" -timeout="*) timeout="" ;; esac
cd api && go test ./internal/database/... ./internal/repository/... -run '^TestDB_' -count=1 -v ${timeout:+"$timeout"}
