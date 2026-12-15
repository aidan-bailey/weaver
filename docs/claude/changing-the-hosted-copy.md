# Changing the hosted copy: the sync's follow step, the git routes and the push rules

**Symptom:** a branch someone pushed to Weaver is gone, rewound or recreated after a sync; a push changes `refs/upstream/*`, a tag or a note, or deletes the default branch; a clone or push of a converted mirror is refused with a 409; a client lists `refs/weaver/followed/*`; a large push dies at nginx before it reaches the API; or a workspace moved onto Weaver loses its memory sync.

**Cause:** the copy has two writers. The worker's sync moves `refs/heads/*` to follow upstream, and the API's `git receive-pack` moves the same refs for a push, in separate containers with no lock between them. What keeps both honest is git itself: every write the sync makes to a branch names the old value it read (`git update-ref <ref> <new> <old>`), so it fails, changing nothing, when a push got there first. And what keeps a push to branches is a pair of config entries whose order is the whole rule.

**Rule:** change the follow step only as `update-ref` with the old value, change the serving runner's `GIT_CONFIG_*` only with real git proving each refusal, and leave the layout file as the one signal that a mirror converted.

## The pieces

- **`refs/weaver/followed/<branch>` is O**, the upstream tip Weaver's branch was last judged against. Only the follow step (`api/internal/vcs/gitmirror/follow.go`) writes it, after a branch is judged and its write succeeded, was not needed or lost a race. A branch whose write failed for another reason keeps its old O, so the next sync judges it again. It is durable on purpose: the first design read O from `refs/upstream/heads/*` before the fetch, and a sync that failed between its fetch and its follow step lost it, so a new, deleted or force-pushed upstream branch was never followed.
- **`weaver-layout`** (`gitmirror.LayoutFile`) holding `2` is how `Ensure` and the API tell a converted mirror from an old one. `Ensure` writes it last, so a conversion cut short is finished by the next sync. The API refuses a push (not a clone or fetch) to a mirror without it: an old-layout fetch would prune the pushed branch. `prune` treats a mirror without it as holding no own work.
- **`HEAD`** is pointed only at a branch Weaver has, after the follow step creates upstream's default branch if Weaver lacks it; otherwise it stays where it was.
- **The serving runner** (`gitmirror.Server`, `api/internal/vcs/gitmirror/serve.go`) allows `upload-pack` and `receive-pack` and builds its environment from nothing. A push can change `refs/heads/*` through `receive.hideRefs=refs/` then `receive.hideRefs=!refs/heads/`; `upload-pack` hides only `refs/weaver` (`uploadpack.hideRefs`), so a client may fetch `refs/upstream/heads/*` to merge upstream's branch into a diverged one.

## The git rule in `api/CLAUDE.md`, in full

- **Three runners, three allowlists.** The fetcher's (`allowedSubcommands`) holds nothing that writes to a remote; the reader's (`readAllowed`) holds only subcommands that can't write or fetch, or whose options that can are all in `readRefusedOptions` (see [`adding-a-mirror-read.md`](adding-a-mirror-read.md)); the serving runner holds exactly `upload-pack` and `receive-pack`. The API writes a mirror only through `receive-pack`; any other write skips its ref rules. The Serena supervisor is the one other place that runs git, through `codeintel.Git`, and reads a mirror through a read-only mount.
- **Gates.** `TestReader_RejectsUnlistedSubcommands`, `TestReadRunner_RefusesOutputOption` and `TestServer_RejectsUnlistedSubcommands` pin the lists. `TestServer_EnvCarriesPushRules` pins the `GIT_CONFIG_*` entries and their order, and `TestGit_PushRefusals` proves with the real `git` client that a push to `refs/upstream/…`, a tag, `refs/notes/x` or the default branch's deletion is refused. An addition to a list is a **Convention**: a read that writes or calls upstream, or a serving subcommand that changes refs outside the rules, passes the other tests until someone looks.

## Procedure

1. **A new follow rule:** add the case to `decideFollow` and a row to `TestDecideFollow`, then a `TestFetch_…` over real git and a `file://` upstream beside the existing ones (`api/internal/vcs/gitmirror/follow_test.go`). Anything that writes under `refs/heads/` is `update-ref` with the old value. The compare-and-swap is pinned by `TestFetch_PushDuringFollowWins`, which moves a branch in the `afterFollowRead` hook, between the sync's read and its write; do the same for a new write.
2. **A new push rule or serving option:** add the entry to the ordered list in `api/internal/vcs/gitmirror/serve.go` (not a map; for `receive.hideRefs` a later entry overrides an earlier one), assert it in `TestServer_EnvCarriesPushRules`, and prove the refusal through the handler with the real `git` client in `TestGit_PushRefusals`. Check the option against the pinned git (the API image installs Alpine's `git`, 2.38 or newer) rather than its documentation: `receive.denyDeleteCurrent` is documented for non-bare repositories and applies to a bare one's `HEAD` branch too.
3. **A change to the layout or conversion:** keep `Ensure` safe to repeat at every step, with `weaver-layout` last, and add a case to `TestEnsure_FinishesConversionCutShort`.
4. **Run the proof end to end:** `test/e2e/tests/projects/repo-git-hosting.spec.ts` clones with an API key, pushes a branch, requests a sync and sees the branch still there beside unchanged upstream branches ([`e2e-one-spec-docker.md`](e2e-one-spec-docker.md)).

## Traps

- **Hide, then unhide, in that order.** `receive.hideRefs=refs/` hides every ref from a push, and `!refs/heads/` after it unhides the branches. Swapped, `refs/` overrides `!refs/heads/` and no push can change anything; with the first missing, a push may rewrite whatever it names, and nothing complains.
- **Never move a branch from the sync with a fetch refspec or an `update-ref` without the old value.** A fetch into `refs/heads/*` is what the old layout did, and it overwrites a push that landed after the sync's read. Fetch into `refs/upstream/heads/*` only.
- **`prune` and the own-work test.** `HasOwnWork` is `git rev-list -n 1 --branches --not --glob=refs/upstream/heads/*`. On a mirror still in the old layout there is no `refs/upstream/*`, so every branch would look like own work; the layout check comes first (`TestMirrorTask_Prune_KeepsMirrorWithOwnWork` pins the keep).
- **nginx's `client_max_body_size` for `/git/` must stay at or above `MIRROR_PUSH_MAX_BYTES`** (`docker/nginx.conf`, 1g and 1 GiB). A lower nginx cap cuts a large push before git, with nginx's HTML 413. An install behind its own proxy must forward `/git/<uuid>/` unbuffered (`MANUAL_INSTALL.md`).
- **The API's mirror mount is read-write.** A `:ro` mount (an old compose file) makes every push answer 503 naming the mount, and the API logs it once at startup. Serena's mount stays `:ro`.
- **Credentials.** Git sends Basic auth, and a fetch is a `POST`, so `middleware.Auth` cannot serve these routes; `GitService` authenticates. Only a presented credential that fails counts against the rate limit (`middleware.FailureLimiter`): git's first request has none, and counting it would lock out every honest client.
- **A pull request's head follows a push only at the next `pull_requests.heads` poll** (`MIRROR_POLL_INTERVAL`), not at the moment of the push.

## Moving a loom workspace onto Weaver by hand

Nothing in loom changes yet. Clone from the repository's clone URL (shown on the Repositories page, `<BASE_URL>/git/<repository uuid>/<name>.git`), or run `git remote set-url origin <clone URL>` in an existing checkout, and give git a Weaver API key as the password through a credential helper (any username). Loom's push on commit, its fetch before a session and its land then use Weaver as `origin` unchanged. A workspace that still pushes to GitHub keeps working: its branches reach the copy by the sync.

**Known gap:** loom's memory sync finds a workspace's Weaver repository by comparing the checkout's remotes with the repositories' upstream URLs (`memsync/mapping.go` in the loom repository). A checkout whose only remote is Weaver matches nothing, so its memory sync stops, unless the checkout keeps a second remote with the GitHub URL. Loom cloning from Weaver by itself, sending a branch to GitHub and ahead or diverged in the UI are not built; until then a session merges `refs/upstream/heads/<branch>` into a diverged branch by hand.

## Fresco's compose is vendored

The live Weaver on fresco runs a copy of `docker-compose.yml` that `modules/weaver.nix` in the owner's NixOS configuration generates, not this repository's file. A change to the API's mount (the `:ro` removal that hosting needs), to environment variables or to services does not reach it until someone makes the same change there, and the nginx in front of it must proxy `/git/<uuid>/` as `docker/nginx.conf` does. Tell the owner; do not edit their system configuration. Check the live mount with `docker inspect weaver-api-1`.

## What the gates won't tell you

Nothing checks that nginx's cap matches `MIRROR_PUSH_MAX_BYTES`, that the API's mount is read-write wherever Weaver is deployed, or that a proxy forwards `/git/`. The Go and E2E tests run against this repository's compose and nginx files, so a vendored or hand-made deployment fails first at the user's `git push`: a 503 naming the mount, an HTML 413 or the web app's `index.html` in place of a pack.
