#!/usr/bin/env bash
#
# Build the code graphs of weaver, loom and warper as the worker does, ask them the questions of
# api/internal/codegraph/graphbuild/testdata/questions.json and check the walls around graphify.
# The tests run in the worker's image as the worker does: as root, as PID 1 and with 1 GB. No
# network: graphify needs none.
#
# Usage: scripts/ask-code-graphs.sh <directory> [image]   (guide: docs/claude/upgrading-graphify.md)
#        scripts/ask-code-graphs.sh --walls [image]
#   directory   holds bare clones: weaver.git, loom.git and warper.git; mounted read-only
#   --walls     checks the walls alone, without the questions; make test-code-graph-walls does it
#   image       of docker/Dockerfile.worker, weaver-worker:code-graph unless given
#
# Needs Docker and the pinned Go on PATH (mise exec -- or nix develop -c before the command).

set -euo pipefail

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo "usage: $0 <directory with weaver.git, loom.git and warper.git>|--walls [image]" >&2
  exit 2
fi
image="${2:-weaver-worker:code-graph}"
tests='TestInTheImage_.*'
options=()
if [ "$1" != --walls ]; then
  mirrors="$(cd "$1" && pwd)"
  for name in weaver loom warper; do
    [ -d "$mirrors/$name.git" ] || { echo "no $name.git in $mirrors" >&2; exit 2; }
  done
  tests="TestQuestions|$tests"
  options=(-v "$mirrors:/mirrors:ro" -e CODE_GRAPH_MIRRORS=/mirrors)
fi

cd "$(dirname "$0")/../api"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 GOOS=linux go test -c -o "$tmp/graphbuild.test" ./internal/codegraph/graphbuild

docker run --rm --memory 1g --memory-swap 1g --network none \
  ${options[@]+"${options[@]}"} -v "$tmp:/ask:ro" \
  --entrypoint /ask/graphbuild.test "$image" \
  -test.v -test.timeout 30m -test.run "^($tests)\$"
