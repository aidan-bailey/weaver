#!/bin/sh
# Builds the bare repository the GitHub stub serves over git's dumb HTTP
# protocol (test/e2e/stubs/github/server.mjs, GET /git/...): branches main and
# feature, tag v1, HEAD on main. A second bare repository, merged.git, is the
# same plus a --no-ff merge of branch e2e/merged-work into main, served for
# every weaver-e2e/merged-* repository: the merge a session's branch lands by,
# which the worker's loom.merges task reads off the mirror's default branch. A
# third, pulls.git, is fixture.git plus branch e2e/pull-work, one commit ("pull
# work") on top of main adding src/pull.go, served for every weaver-e2e/pulls-*
# repository: the branch a pull request is opened over. A fourth, graph.git, is
# the code graph's sample repository (api/internal/codegraph/testdata/sample,
# mounted at /sample) with four files more, served for every weaver-e2e/graph-*
# repository: a test, a vendored package and a configuration file, which a graph
# leaves out, and a page whose name has spaces, "#", brackets and a letter
# outside ASCII.
# Runs once per E2E stack in the git-fixture service (image alpine/git).
set -eu
out=/fixtures/weaver-e2e/fixture.git
merged=/fixtures/weaver-e2e/merged.git
pulls=/fixtures/weaver-e2e/pulls.git
graph=/fixtures/weaver-e2e/graph.git
rm -rf "$out" "$merged" "$pulls" "$graph" /tmp/work /tmp/graph
mkdir -p /tmp/work /tmp/graph "$(dirname "$out")"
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

# pulls.git: the fixture plus branch e2e/pull-work. It is cloned before the
# merge below, so main stays at "second" and the branch is one commit ahead.
cd /tmp/work
git checkout --quiet -b e2e/pull-work
printf 'package main\n\nfunc pull() {}\n' > src/pull.go
git add src/pull.go
git -c user.name=E2E -c user.email=e2e@example.test commit --quiet -m "pull work"
git checkout --quiet main
git clone --quiet --bare /tmp/work "$pulls"
git branch --quiet -D e2e/pull-work
cd "$pulls"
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

# graph.git: see the top of this file.
cd /tmp/graph
cp -R /sample/. .
mkdir -p vendor/example.test/x
printf 'package service\n\nimport "testing"\n\nfunc TestPlace(t *testing.T) {}\n' > internal/service/orders_test.go
printf 'package x\n\nfunc Vendored() {}\n' > vendor/example.test/x/x.go
printf 'discount: 10\n' > config.yaml
cat > 'web/src/pages/price list #1 (é).ts' <<'EOF'
import { fetchOrders } from '@/api/orders'

/** Adds up what the shown orders cost. */
export async function priceList(): Promise<number> {
  const orders = await fetchOrders()
  return orders.reduce((sum, o) => sum + o.cents, 0)
}
EOF
git init --quiet --initial-branch=main
git add .
git -c user.name=E2E -c user.email=e2e@example.test commit --quiet -m sample
git clone --quiet --bare /tmp/graph "$graph"
cd "$graph"
git symbolic-ref HEAD refs/heads/main
git update-server-info

chmod -R a+rX /fixtures
echo "git fixtures ready at $out, $merged, $pulls and $graph"
