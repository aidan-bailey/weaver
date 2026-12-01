#!/usr/bin/env bash
# Build, seed, and run the full Weaver dev environment (services + API + worker + web),
# tearing everything down cleanly on Ctrl+C / exit.
set -euo pipefail

cd "$(dirname "$0")"

# Re-exec inside `nix develop` when mise is unavailable (e.g. NixOS).
if ! command -v mise >/dev/null 2>&1 && [ -z "${IN_NIX_SHELL:-}" ] && command -v nix >/dev/null 2>&1; then
	exec nix develop --command "$0" "$@"
fi

# Put mise-managed toolchains on PATH when mise is installed.
if command -v mise >/dev/null 2>&1; then
	mise_paths=$(mise bin-paths 2>/dev/null | tr '\n' ':' || true)
	if [ -n "$mise_paths" ]; then
		export PATH="${mise_paths}${PATH}"
	fi
fi

PIDS=()
CLEANED_UP=0
SERVICES_STARTED=0

cleanup() {
	if [ "$CLEANED_UP" -eq 1 ]; then
		return
	fi
	CLEANED_UP=1
	echo ""
	echo "==> Tearing down dev environment..."

	if [ "${#PIDS[@]}" -gt 0 ]; then
		for pid in "${PIDS[@]}"; do
			if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
				kill -INT "$pid" 2>/dev/null || true
			fi
		done
		wait "${PIDS[@]}" 2>/dev/null || true
	fi

	if [ "$SERVICES_STARTED" -eq 1 ]; then
		docker compose --profile semantic-search down
	fi
	echo "==> Dev environment stopped."
}

trap 'exit 130' INT
trap 'exit 143' TERM
trap cleanup EXIT

if [ ! -f .env ]; then
	echo "==> Generating .env via ./install.sh --manual-setup -y..."
	./install.sh --manual-setup -y
fi

echo "==> Checking toolchain and .env..."
make check-env check-air

set -a
# shellcheck disable=SC1091
. ./.env
set +a

echo "==> Starting dev services (Postgres, MinIO, NATS, Mailpit, Ollama)..."
SERVICES_STARTED=1
docker compose --profile semantic-search up postgres minio minio-init nats mailpit ollama ollama-init -d

echo "==> Waiting for PostgreSQL..."
pg_ready=0
for _ in $(seq 1 30); do
	if docker compose exec -T postgres pg_isready -U "$POSTGRES_USER" -d "${POSTGRES_DB:-weaver}" >/dev/null 2>&1; then
		pg_ready=1
		break
	fi
	sleep 1
done
if [ "$pg_ready" -ne 1 ]; then
	echo "Error: PostgreSQL did not become ready within 30s." >&2
	exit 1
fi

echo "==> Building API, worker, and seed CLI..."
(cd api && go build ./...)

echo "==> Building frontend..."
if [ ! -d web/node_modules ]; then
	(cd web && npm ci)
fi
(cd web && npm run build)

echo "==> Seeding dev database..."
if [ "$#" -gt 0 ]; then
	(cd api && go run ./cmd/seed "$@")
elif [ -n "${SEED_ARGS:-}" ]; then
	# shellcheck disable=SC2086
	(cd api && go run ./cmd/seed ${SEED_ARGS})
else
	(cd api && go run ./cmd/seed)
fi

echo "==> Starting API, worker, and web dev servers (Ctrl+C to stop)..."
echo "    Web:     http://localhost:5173"
echo "    API:     http://localhost:${API_PORT:-8080}"
echo "    Mailpit: http://localhost:${MAILPIT_UI_PORT:-8025}"
if [ -n "${ADMIN_EMAIL:-}" ]; then
	echo "    Admin:   ${ADMIN_EMAIL}"
fi

(
	export DISCORD_REDIRECT_URI=http://localhost:5173/auth/discord/callback
	cd api
	exec air
) &
PIDS+=("$!")

(
	cd web
	exec npm run dev -- --host
) &
PIDS+=("$!")

(
	cd api
	exec air -c .air-worker.toml
) &
PIDS+=("$!")

wait "${PIDS[@]}"
