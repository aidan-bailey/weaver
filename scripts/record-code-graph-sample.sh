#!/usr/bin/env bash
#
# Record what graphify prints for the code graph's sample project into
# api/internal/codegraph/testdata/sample.graph.json, which the Go tests read.
# Run it after changing the sample, api/internal/codegraph/graphifyignore or the
# pinned graphify (api/graphify/). Needs Docker: graphify comes from the worker
# image's own build stage, so the record is of what the worker runs.
#
# Usage: scripts/record-code-graph-sample.sh

set -euo pipefail

cd "$(dirname "$0")/.."

tmp="$(mktemp -d)"
image="weaver-code-graph-record:$$"
cleanup() {
  docker rmi "$image" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT

docker build --target graphify -f docker/Dockerfile.worker -t "$image" api

# The directory is called repo, as the worker's export is: its name goes into the
# IDs of definitions in files at the root.
cp -R api/internal/codegraph/testdata/sample "$tmp/repo"
cp api/internal/codegraph/graphifyignore "$tmp/repo/.graphifyignore"

# As the caller, so that what the container writes can be removed.
docker run --rm --init --network none --user "$(id -u):$(id -g)" \
  -e HOME=/tmp -e LANG=C.UTF-8 -v "$tmp:/work" "$image" sh -ec '
    graphify extract /work/repo --code-only --out /work/out --max-workers 2
    python -I -m json.tool --indent 2 --no-ensure-ascii \
      /work/out/graphify-out/graph.json /work/sample.graph.json
  '

cp "$tmp/sample.graph.json" api/internal/codegraph/testdata/sample.graph.json
