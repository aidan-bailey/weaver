#!/bin/sh
# Builds the bare repository the GitHub stub serves over git's dumb HTTP
# protocol (test/e2e/stubs/github/server.mjs, GET /git/...): branches main and
# feature, tag v1, HEAD on main. A second bare repository, merged.git, is the
# same plus a --no-ff merge of branch e2e/merged-work into main, served for
# every weaver-e2e/merged-* repository: the merge a session's branch lands by,
# which the worker's loom.merges task reads off the mirror's default branch.
# Runs once per E2E stack in the git-fixture service (image alpine/git).
set -eu
out=/fixtures/weaver-e2e/fixture.git
merged=/fixtures/weaver-e2e/merged.git
rm -rf "$out" "$merged" /tmp/work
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

# merged.git: main plus the merge. The merge is committed in 2099 because the
# worker only counts a merge committed after the session's created_at, and a
# session a spec starts is created long after this script ran.
cd /tmp/work
git checkout --quiet -b e2e/merged-work
git -c user.name=E2E -c user.email=e2e@example.test commit --quiet --allow-empty -m "merged work"
git checkout --quiet main
GIT_COMMITTER_DATE=2099-01-01T00:00:00Z git -c user.name=E2E -c user.email=e2e@example.test \
  merge --quiet --no-ff -m "[E2E-1] Merge branch 'e2e/merged-work'" e2e/merged-work
git branch --quiet -D e2e/merged-work
git clone --quiet --bare /tmp/work "$merged"
cd "$merged"
git symbolic-ref HEAD refs/heads/main
git update-server-info

chmod -R a+rX /fixtures
echo "git fixtures ready at $out and $merged"
