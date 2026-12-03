#!/bin/sh
# Builds the bare repository the GitHub stub serves over git's dumb HTTP
# protocol (test/e2e/stubs/github/server.mjs, GET /git/...): branches main and
# feature, tag v1, HEAD on main. Runs once per E2E stack in the git-fixture
# service (image alpine/git).
set -eu
out=/fixtures/weaver-e2e/fixture.git
rm -rf "$out" /tmp/work
mkdir -p /tmp/work "$(dirname "$out")"
cd /tmp/work
git init --quiet --initial-branch=main
git -c user.name=E2E -c user.email=e2e@example.test commit --quiet --allow-empty -m first
git tag v1
git branch feature
mkdir src docs
printf 'package main\n\nfunc main() {}\n' > src/hello.go
printf '# Guide\n' > docs/guide.md
printf 'mirrored by Weaver\n\nSee [the source](src).\n' > README.md
git add README.md src docs
git -c user.name=E2E -c user.email=e2e@example.test commit --quiet -m second
git clone --quiet --bare /tmp/work "$out"
cd "$out"
git symbolic-ref HEAD refs/heads/main
git update-server-info
chmod -R a+rX /fixtures
echo "git fixture ready at $out"
