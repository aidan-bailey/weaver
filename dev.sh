#!/usr/bin/env bash
# Build, seed, and run the full Weaver dev environment (services + API + worker + web),
# tearing everything down cleanly on Ctrl+C / exit.
set -euo pipefail

cd "$(dirname "$0")"

WITH_OLLAMA=0
WITH_ASSISTANT=0
SEED_CLI_ARGS=()

for arg in "$@"; do
	case "$arg" in
	--ollama)
		WITH_OLLAMA=1
		;;
	--assistant)
		WITH_ASSISTANT=1
		;;
	-h | --help)
		echo "Usage: ./dev.sh [--ollama] [--assistant] [seed flags...]"
		echo ""
		echo "Options:"
		echo "  --ollama      Also start local Ollama + nomic-embed-text for semantic search"
		echo "  --assistant   Also start the AI assistant container (Claude Code runner)"
		exit 0
		;;
	*)
		SEED_CLI_ARGS+=("$arg")
		;;
	esac
done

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
		docker compose --profile semantic-search --profile graphiti --profile assistant down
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

if [ "$WITH_ASSISTANT" -eq 1 ]; then
	# The API runs on the host and the assistant container shares the host's
	# network (docker-compose.override.yml), so each reaches the other on
	# localhost. The API and the container share ASSISTANT_TOKEN: compose
	# passes the exported value to the container.
	export ASSISTANT_URL="http://localhost:${ASSISTANT_PORT:-7431}"
	if [ -z "${ASSISTANT_TOKEN:-}" ] && [ -n "${ASSISTANT_TOKEN_FILE:-}" ]; then
		ASSISTANT_TOKEN=$(tr -d '[:space:]' <"$ASSISTANT_TOKEN_FILE")
	fi
	if [ -z "${ASSISTANT_TOKEN:-}" ]; then
		ASSISTANT_TOKEN=$(openssl rand -hex 32)
	fi
	export ASSISTANT_TOKEN
	unset ASSISTANT_TOKEN_FILE
fi

SERVICES_STARTED=1
if [ "$WITH_OLLAMA" -eq 1 ]; then
	export OLLAMA_URL="${OLLAMA_URL:-http://localhost:11434}"
	echo "==> Starting dev services (Postgres, MinIO, NATS, Mailpit, Ollama)..."
	docker compose --profile semantic-search up postgres minio minio-init nats mailpit ollama ollama-init -d
else
	echo "==> Starting dev services (Postgres, MinIO, NATS, Mailpit)..."
	docker compose up postgres minio minio-init nats mailpit -d
fi
if [ "$WITH_ASSISTANT" -eq 1 ]; then
	echo "==> Starting the AI assistant container..."
	docker compose --profile assistant up assistant -d --build
fi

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
if [ "${#SEED_CLI_ARGS[@]}" -gt 0 ]; then
	(cd api && go run ./cmd/seed "${SEED_CLI_ARGS[@]}")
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
if [ "$WITH_ASSISTANT" -eq 1 ]; then
	echo "    Assistant: ${ASSISTANT_URL}. Sign Claude Code in once (kept in a volume):"
	echo "               docker compose exec assistant claude auth login"
	echo "               then switch it on in System Settings -> Features -> AI assistant"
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
