# Weaver Manual Installation

This guide covers installing Weaver without Docker Compose. You'll need to provide your own PostgreSQL, NATS, and S3-compatible storage (MinIO, AWS S3, etc.) and a reverse proxy for the web frontend.

## Prerequisites

- PostgreSQL 15+
- NATS with JetStream enabled
- S3-compatible object storage (MinIO, AWS S3, DigitalOcean Spaces, etc.)
- Nginx (or any web server that can serve static files and reverse-proxy)

## Download

Download the server bundle (`weaver-server-*.tar.gz`) from the [Releases](https://github.com/aidan-bailey/weaver/releases) page. The [Dev Build](https://github.com/aidan-bailey/weaver/releases/tag/dev) release always has the latest build from `main`.

## Archive Contents

```
weaver-server-<version>/
  bin/weaver-api          # API server (static Linux binary)
  bin/weaver-worker             # Background worker (static Linux binary)
  html/                  # Web frontend (static files)
  nginx.conf             # Nginx site configuration (reference)
  .env.template          # Configuration template
  install.sh             # Setup script
```

## 1. Configuration

Generate a `.env` file from the template:

```sh
./install.sh --manual-setup
```

This walks you through the required settings interactively, generating secrets automatically. Use `-y` for non-interactive mode with auto-generated defaults:

```sh
./install.sh --manual-setup -y
```

Then edit `.env` to set your database URL, storage credentials, and NATS URL.

To see all available configuration variables with descriptions:

```sh
./install.sh --manual-setup-info
```

### Generating secrets

```sh
# JWT_SECRET (64-char hex)
openssl rand -hex 32

# ADMIN_PASSWORD (32-char base64)
openssl rand -base64 24
```

## 2. Database Setup

Create the database and user in PostgreSQL:

```sql
CREATE USER weaver WITH PASSWORD 'your-password';
CREATE DATABASE weaver OWNER weaver;
```

Migrations run automatically on startup. To run them without starting the server:

```sh
bin/weaver-api -migrate-only
```

## 3. Object Storage

Create a bucket in your S3-compatible storage matching the `STORAGE_BUCKET` value. For MinIO:

```sh
mc mb myminio/weaver-attachments
```

## 4. Running the API

Source the environment and start the binary:

```sh
set -a && source .env && set +a
bin/weaver-api
```

The API listens on `API_HOST:API_PORT` (default `0.0.0.0:8080`). On first start it runs migrations and seeds the admin user.

To run as a systemd service, create `/etc/systemd/system/weaver-api.service`:

```ini
[Unit]
Description=Weaver API
After=network.target postgresql.service
Requires=weaver-worker.service

[Service]
Type=simple
EnvironmentFile=/opt/weaver/.env
ExecStart=/opt/weaver/bin/weaver-api
Restart=on-failure
User=weaver
WorkingDirectory=/opt/weaver

[Install]
WantedBy=multi-user.target
```

## 5. Running the Worker

The worker processes background jobs (email notifications, stats aggregation). It requires a running NATS server with JetStream enabled.

```sh
set -a && source .env && set +a
bin/weaver-worker
```

To run as a systemd service, create `/etc/systemd/system/weaver-worker.service`:

```ini
[Unit]
Description=Weaver Worker
After=network.target postgresql.service

[Service]
Type=simple
EnvironmentFile=/opt/weaver/.env
ExecStart=/opt/weaver/bin/weaver-worker
Restart=on-failure
User=weaver
WorkingDirectory=/opt/weaver

[Install]
WantedBy=multi-user.target
```

### Repository mirrors

The worker keeps a git copy of every repository linked to a project, as a fork of its upstream:
upstream's branches as last fetched, beside Weaver's own branches. It needs `git` on `PATH` and a
writable directory in `MIRROR_DIR`. Leave `MIRROR_DIR` empty or unset to turn mirroring off.
Weaver writes to an upstream's git only in a send: one branch, the commit that was confirmed, as a
fast-forward or a new branch, never a force, a deletion or a tag. A namespace owner or admin presses
**Send to GitHub** for any branch, and Weaver sends an open pull request's own head branch by itself
(see below). Its other writes to GitHub are the pull requests it opens, closes, retitles and merges
there (see GitHub pull requests). Copies refuse hosts that resolve to loopback or link-local addresses, and allow
private networks, so internal git servers work.

The API serves the copies' code to project members and to the AI assistant, and serves git itself
at `<BASE_URL>/git/<repository uuid>/<name>.git` (only the UUID identifies the repository; the name is not checked, so renaming a repository breaks no clone): `git clone`, `fetch` and `push` work with any
username and a Weaver API key as the password (a push needs a key with write permission and a
role that may write: system admin, namespace member, or project owner, admin or member; a push may
change branches only). It needs `git` 2.38 or newer on
`PATH` and read-write access to the worker's `MIRROR_DIR` (the same path on a shared volume or
filesystem): a read-only mount makes a push answer 503. With `MIRROR_DIR` unset or empty the API
answers code requests with `mirror_unavailable` and serves no git.

| Variable | Default | Meaning |
|---|---|---|
| `MIRROR_DIR` | unset (Compose: `/var/lib/weaver/mirrors` on the `repomirrors` volume) | where mirrors live; unset or empty turns mirroring off |
| `MIRROR_SYNC_INTERVAL` | `15m` | how old a mirror's last attempt must be before it is fetched again |
| `MIRROR_FETCH_TIMEOUT` | `10m` | the limit on one repository's sync, and on one push of a send to GitHub |
| `MIRROR_CONCURRENCY` | `2` | concurrent fetches per worker |
| `MIRROR_POLL_INTERVAL` | `1m` | how often the worker looks for due mirrors |
| `MIRROR_SERVE_TIMEOUT` | `30m` | the limit on one clone, fetch or push over HTTP (API) |
| `MIRROR_SERVE_CONCURRENCY` | `2` | git processes serving clones, fetches and pushes at once per API |
| `MIRROR_PUSH_MAX_BYTES` | `1073741824` | the largest push the API accepts; the included `nginx.conf` sets no body cap on `/git/`, so this is the only one (a proxy of your own must not set a lower one) |

**Send to GitHub.** On a GitHub repository's code page, and on a pull request merged before merges went through GitHub, a namespace
owner or admin (or a system admin) who is signed in to Weaver can send one branch of Weaver's copy to
GitHub, as a fast-forward of GitHub's branch or as a new branch. An API key cannot send, whoever owns
it; but a system admin's API key is as powerful as the admin (it can create or reset an account through the admin API and sign in as it), so do not give one to an agent that must not send. The worker does the push, within about 15 seconds of the press, with the credential it already
syncs the repository with, so that credential needs write access:

- a repository's own **fine-grained token** needs read and write access to **Contents**, and a
  **classic token** needs the `repo` scope;
- a **GitHub App** (section 8) needs the **Contents** repository permission set to **Read and
  write**, and each installation must accept the new permission on GitHub after it is added;
- a repository's own token is used before an App installation, so a read-only token hides an
  installation that could write.

An open pull request's head branch is also sent, without anyone pressing Send, by the pull request
sync (see GitHub pull requests); it needs the same credential, and the base branch is never sent
that way.

Until a credential can write, a send ends in `send_no_write_access`. GitHub shows the push as the
token's owner or the App; commits keep their authors. A send that GitHub refuses (a protected branch,
a ruleset) shows GitHub's own words to the person who pressed it. A send is refused (`mirror_host_blocked`)
when git is configured to rewrite push URLs (a `url.<base>.pushInsteadOf` rule in the worker's
git configuration, such as `/etc/gitconfig`), so an install that relies on `pushInsteadOf` cannot send.

### GitHub issues

The worker keeps a read-only copy of the issues and comments of every GitHub repository linked
to a project, and the API serves it to the project's members. It needs neither `git` nor
`MIRROR_DIR`. The sync only reads. `ISSUE_SYNC_INTERVAL=0` turns the copy off, and
`ISSUE_SYNC_INTERVAL` and `ISSUE_SYNC_ANON_INTERVAL` are only the defaults: once an administrator
saves the issue sync card under Admin → Integrations, the saved switch and intervals win, even
when `ISSUE_SYNC_INTERVAL=0`, take effect within a minute, and need no restart; resetting the card
returns to these variables.
The card shows each interval in minutes, with up to two decimals (90 seconds is 1.5), from 1 to
1440, and saving it keeps the stored seconds of a field nobody edited. An interval variable that is
not a whole number of seconds from 1 minute to 24 hours is not used: the API server and the worker
each log a warning at start-up and take the built-in default for that variable.
The API server reads `ISSUE_SYNC_INTERVAL` and `ISSUE_SYNC_ANON_INTERVAL` too, for the card's
defaults and the Issues page's "sync is off" line, so give the API server and the worker the same
values: otherwise the card shows the built-in defaults while the worker follows its own, and saving
the card applies what the card showed.
Without a credential GitHub allows 60 requests an hour per IP address, so a public repository's
first sync is slow; a repository token or a GitHub App (below) lifts that.

| Variable | Default | Meaning |
|---|---|---|
| `ISSUE_SYNC_INTERVAL` | `5m` | the default for how old a repository's last attempt must be before its issues are synced again, from `1m` to `24h`; `0` turns issue sync off until the Integrations card is saved |
| `ISSUE_SYNC_ANON_INTERVAL` | `30m` | the same default, with the same range, for a repository synced without a credential |
| `ISSUE_SYNC_TIMEOUT` | `2m` | the limit on one repository's sync |
| `ISSUE_SYNC_POLL_INTERVAL` | `1m` | how often the worker looks for due repositories |
| `ISSUE_SYNC_CONCURRENCY` | `2` | concurrent syncs per worker |

### GitHub CI

The worker keeps a read-only copy of the GitHub Actions runs of every GitHub repository linked to
a project, with the jobs of the runs it sees running or failed and the end of each failed job's log, and the API serves it to the
projects' non-customer members (project, namespace and Global CI pages, and the MCP tool
`find_ci_runs`). It needs neither `git` nor `MIRROR_DIR`. The sync only reads.
`CI_SYNC_INTERVAL=0` turns the copy off, and `CI_SYNC_INTERVAL`, `CI_SYNC_ACTIVE_INTERVAL` and
`CI_SYNC_ANON_INTERVAL` are only the defaults: once an administrator saves the GitHub CI card under
Admin → Integrations, the saved switch and intervals win, even when `CI_SYNC_INTERVAL=0`, take
effect without a restart, and resetting the card returns to these variables. The card shows the
first two intervals in whole seconds and the anonymous one in minutes, with up to two decimals (90
seconds is 1.5), and saving it keeps the stored seconds of a field nobody edited. An interval
variable that is not a whole number of seconds inside its range (the table) is not used: the API
server and the worker each log a warning at start-up and take the built-in default for that
variable. The API server reads the three interval variables too, for the card's defaults and the CI
page's "sync is off" line, so give the API server and the worker the same values.
A public repository without a credential shares GitHub's 60 requests an hour per IP address with
the repository metadata and issue syncs, so its first sync is slow; a repository token or a GitHub
App (section 8) lifts that. Logs of failed jobs are downloaded only with a credential.

| Variable | Default | Meaning |
|---|---|---|
| `CI_SYNC_INTERVAL` | `60s` | the default for how old a repository's last attempt must be before its runs are synced again, from `15s` to `24h`; `0` turns CI sync off until the Integrations card is saved |
| `CI_SYNC_ACTIVE_INTERVAL` | `15s` | the same while the repository has an unfinished run GitHub created or updated in the last hour, and a credential, from `5s` to `1h`; not more than the interval |
| `CI_SYNC_ANON_INTERVAL` | `30m` | the same for a repository synced without a credential, from `1m` to `24h` |
| `CI_SYNC_TIMEOUT` | `2m` | the limit on one repository's sync |
| `CI_SYNC_POLL_INTERVAL` | `5s` | how often the worker looks for due repositories |
| `CI_SYNC_CONCURRENCY` | `2` | concurrent syncs per worker |

### GitHub pull requests

With `MIRROR_DIR` set, the worker gets each open pull request of a GitHub repository with a
credential onto GitHub: it sends the pull request's branch, opens its GitHub pull request, keeps it up
to date with new commits, and reads GitHub's state back (a merge or close made there, mergeability).
**Merge** on a Weaver pull request merges the GitHub pull request, with a merge commit titled
`[KEY-N] Merge branch '<branch>'`, at the commit the person reviewed. It needs no live agent session
and never calls loom, and only a signed-in project owner, admin or member may press it: an API key
cannot merge (403 `pull_request_merge_requires_sign_in`). Close, reopen and a title or description
edit are written to GitHub first. A pull request's open, a push to its branch and a finished send
ask for a sync at once, so the interval only bounds how stale the copy of GitHub's state gets.

**Permissions.** The credential that syncs the repository needs **Pull requests: Read and write**
(to open, close, retitle and read pull requests) and **Contents: Read and write** (to push the
branch and merge). A fine-grained token needs both; a classic token needs the `repo` scope; a GitHub
App needs both repository permissions (section 8), and each installation must accept the new
permission on GitHub after it is added. Without Pull requests: Read and write, a pull request shows
`pull_request_github_forbidden` with GitHub's accepted permissions and nothing else breaks.
**On upgrade, every open pull request of a GitHub repository with a credential gets its branch sent
and a GitHub pull request.** A `PULL_SYNC_INTERVAL` that is not a whole number of seconds inside its range
is not used: the worker logs a warning at start-up and takes the default.

| Variable | Default | Meaning |
|---|---|---|
| `PULL_SYNC_INTERVAL` | `1m` | how old a repository's last attempt must be before its pull requests are synced again, from `15s` to `24h`; `0` turns the sync off: the task is not scheduled, so a pull request with no GitHub number never gets one, and Merge on it answers 409 `pull_request_not_on_github` |
| `PULL_SYNC_TIMEOUT` | `2m` | the limit on one repository's sync |
| `PULL_SYNC_POLL_INTERVAL` | `5s` | how often the worker looks for due repositories |
| `PULL_SYNC_CONCURRENCY` | `2` | concurrent syncs per worker |

### Server activity log

Weaver stores one entry per API call, transition action, agent session step, assistant run and
worker task run, and shows them to system administrators under Admin → Logs and to a namespace's
owners and administrators under Namespace Settings → Logs. It is a diagnostic log, not an audit
trail: it can lose entries under pressure. An entry never holds a request or response body, a
header other than `User-Agent`, a query string or a credential.
With `NATS_URL` set, the API server and the worker publish entries to the NATS stream `WEAVER_LOGS`
(created on first use) and the worker writes them to Postgres, so the worker must be running for
the Logs page to fill. Without `NATS_URL` the API server writes entries to Postgres itself and runs
the trim.
`SERVER_LOG_MAX_AGE_DAYS` and `SERVER_LOG_MAX_SIZE_MB` are only the defaults: once an administrator
saves the retention card under Admin → Logs, the saved setting wins, takes effect within five
minutes and needs no restart; resetting the card returns to these variables. Give the API server
and the worker the same values, as for the issue sync.

| Variable | Default | Meaning |
|---|---|---|
| `SERVER_LOG_MAX_AGE_DAYS` | `30` | the default for how many days an entry is kept (1 to 3650) |
| `SERVER_LOG_MAX_SIZE_MB` | `1024` | the default for how large the log may grow before its oldest entries are deleted (16 to 1048576) |
| `SERVER_LOG_QUEUE_MAX_MB` | `256` | the size cap of the `WEAVER_LOGS` stream, where entries wait for the worker; past it the oldest queued entries are discarded |

### Item checks

With item checks on (section 13), the worker checks each open work item against its nearest items by calling the model provider. `ITEM_CHECK_INTERVAL` (default `30s`, how often it looks for due items) and `ITEM_CHECK_DELAY` (default `2m`, how long after an item's latest change it is due) tune it; section 13 has the table.

## 6. Web Frontend

The `html/` directory contains the built frontend. Serve it with Nginx (or any static file server) and proxy `/api/` requests to the API.

The included `nginx.conf` is a working reference configuration. Key points:

- Serves static files from the `html/` directory
- Proxies `/api/` and health endpoints (`/healthz`, `/readyz`) to the API backend
- Proxies `/git/<repository uuid>/…` to the API for `git clone`, `fetch` and `push`, unbuffered (`proxy_buffering off`, `proxy_request_buffering off`), with no body limit of its own (`client_max_body_size 0`; the API's `MIRROR_PUSH_MAX_BYTES` caps a push) and 30-minute timeouts. A proxy of your own must forward that path too, or a clone is answered with the web app's `index.html`
- SPA fallback: all non-file routes serve `index.html`
- Static asset caching with `Cache-Control: public, immutable`
- Upload limit set to 55 MB (`client_max_body_size`)

Adjust `proxy_pass http://api:8080` to match your API address (e.g. `http://127.0.0.1:8080`).

The auth rate limiter keys requests by the `X-Real-IP` header the proxy sets, but only when the request's TCP peer is in `TRUSTED_PROXIES`. That defaults to loopback and the private ranges, so leave it alone for a proxy on the same host or a private network. Set it to your proxy's address if the proxy reaches the API over a public address, or to `none` if no proxy is in front of the API. `X-Forwarded-For` is never read. If another proxy (a TLS terminator or a load balancer) sits in front of nginx, configure nginx's `set_real_ip_from` and `real_ip_header`, as the comment in `nginx.conf` shows, so that `$remote_addr`, and with it `X-Real-IP`, is the real client and not that proxy. Otherwise every client shares one rate-limit bucket.

Avoid exposing the API port (`API_HOST:API_PORT`, default `0.0.0.0:8080`) beyond the proxy. Bind it to `127.0.0.1` or firewall it.

Example Nginx setup:

```sh
cp nginx.conf /etc/nginx/sites-available/weaver
ln -s /etc/nginx/sites-available/weaver /etc/nginx/sites-enabled/
# Edit the file: update root path, proxy_pass address, server_name
nginx -t && systemctl reload nginx
```

## 7. Health Checks

- **Liveness:** `GET /healthz` — returns `200` if the process is running
- **Readiness:** `GET /readyz` — returns `200` when the database is reachable

## 8. GitHub App (optional)

Without a GitHub App, a private GitHub repository needs its own access token in the catalog. With one, an organization or user installs your instance's App once, a system admin grants that installation to namespaces, and Weaver syncs their repositories with short-lived installation tokens. A per-repository token keeps working and takes precedence.

1. **Register the App** on GitHub: your account's or organization's **Settings → Developer settings → GitHub Apps → New GitHub App**.
   - **Homepage URL:** your `BASE_URL`.
   - **Setup URL:** `<BASE_URL>/admin/integrations?github_app=installed`, with **Redirect on update** ticked.
   - **Webhook:** untick **Active**.
   - **Repository permissions:** **Metadata: Read-only** (the default). To copy the issues of private repositories, also set **Issues: Read-only**; each installation must then accept the new permission on GitHub after it is added, or its private repositories' issue syncs fail with `repo_issues_forbidden`. To copy the CI runs of private repositories, also set **Actions: Read-only**; each installation must accept it the same way, or its private repositories' CI syncs fail with `repo_actions_forbidden` (the CI page shows that error). A fine-grained access token needs read access to Actions as well. To let owners and admins send branches to GitHub, and Weaver send pull requests' branches (Repository mirrors, section 5), set **Contents: Read and write**; each installation must accept it the same way, or a send through it ends in `send_no_write_access`. To let Weaver open, close, retitle and merge pull requests on GitHub (GitHub pull requests, section 5), also set **Pull requests: Read and write**; each installation must accept it too, or the pull request shows `pull_request_github_forbidden`. Public repositories need nothing more to be read.
   - **Where can this GitHub App be installed?** "Only on this account", or "Any account" to let other organizations install it.
2. On the App's settings page, note the **Client ID** and the slug (the last part of its public page, `https://github.com/apps/<slug>`), and **Generate a private key** (a `.pem` file).
3. Configure the API **and** the worker, then restart both:

   ```sh
   GITHUB_APP_CLIENT_ID=Iv23liExampleClientID
   GITHUB_APP_SLUG=my-weaver
   GITHUB_APP_PRIVATE_KEY_FILE=/opt/weaver/github-app.pem
   ```

   With Docker Compose, put the key in `.env` instead, single-quoted, with each newline written as `\n`:

   ```sh
   GITHUB_APP_PRIVATE_KEY='-----BEGIN RSA PRIVATE KEY-----\nMIIE...\n-----END RSA PRIVATE KEY-----'
   ```

   Set either `GITHUB_APP_PRIVATE_KEY` or `GITHUB_APP_PRIVATE_KEY_FILE`, not both. A partial configuration stops the API and worker at startup.
4. In Weaver, open **System Settings → Integrations → GitHub App** and choose **Install on GitHub**. Pick the account and repositories; GitHub sends you back and the installation appears. Grant it to the namespaces that may use it.
5. Namespace owners and admins can now use **Add from GitHub** on their **Repositories** tab. Installations GitHub removes or suspends are picked up on **Refresh** and on the worker's next `REPO_SYNC_INTERVAL` run.

## 9. Loom agent sessions (optional)

With [loom](https://github.com/aidan-bailey/loom) running on the same machine, members can start a loom agent session from a work item and follow it, answer its questions and reply from the item's **Agent** tab.

1. **Turn on loom's integration listener** where Weaver's API can reach it, and add a token for Weaver:
   - Docker Compose: listen on the Docker bridge, for example `loom integration enable --listen 172.17.0.1:7421`; Weaver reaches it as `http://host.docker.internal:7421` (`docker-compose.yml` maps `host.docker.internal` for the API and worker).
   - API on the host: `loom integration enable --listen 127.0.0.1:7421`.
   - `loom integration token add weaver` prints the token once. A token reaches only the sessions it created, so to rotate it, revoke and re-add **the same name**; a new name would leave Weaver's running sessions behind.
2. **Create the agent user** in Weaver (System Settings → Directory), for example "Weaver Agent", and add it as a **member** of every project agents should work in. Its comments show under this name. It must also be able to push to each repository loom should clone from Weaver or push to, as a member of the repository's namespace or of a project that uses it: loom's pushes to Weaver's copy are made as this user. Weaver refuses a move onto Weaver's copy when it cannot push, and records an automatic set-up as failed, with the same message (the repository's edit dialog says `The Loom Agent can't push to this repository`).
3. **Install `weaver-mcp`** on the loom host, on the loom daemon's `PATH` (see the MCP server section of the README).
4. **Set the environment** for both the API and the worker:

   | Variable | Value |
   |---|---|
   | `LOOM_URL` | The listener, e.g. `http://host.docker.internal:7421` |
   | `LOOM_TOKEN` or `LOOM_TOKEN_FILE` | The token from step 1 |
   | `LOOM_AGENT_USER` | The agent user's email |
   | `LOOM_AGENT_WEAVER_URL` | Weaver's origin as the agent on the host reaches it, e.g. `http://localhost:8080`: scheme, host and port, no path |
   | `LOOM_AGENT_MCP_COMMAND` | Optional; default `weaver-mcp` |
| `LOOM_MERGE_INTERVAL` | Optional; default `5m`. How often the worker looks for merged agent session branches; needs `MIRROR_DIR` |
   | `LOOM_TRANSITION_OUTPUT_TIMEOUT` | Optional; default `30m`. How long a transition action's agent output run waits for the reply, counting only the time the session sits idle, before posting an internal "no reply" note |
   | `LOOM_TRANSITION_ACTION_TIMEOUT` | Optional; default `70s`. How long one transition action may take to dispatch after a person's status change; keep it above `60s` so loom's own session-start timeout fires first |
   | `LOOM_WEB_URL` | Optional; loom's web app, for the **Open in loom** link |

5. **Map repositories to loom workspaces.**
   - A repository you connect while loom is configured gets its workspace by itself once Weaver's copy of it has synced and a project uses it, the worker asks loom to clone it from Weaver and fills in the **Loom workspace**. The repository's edit dialog shows the progress ("Cloning from Weaver…") and updates when the workspace arrives.
   - The automatic set-up and the move onto Weaver need `MIRROR_DIR` (section 5): loom clones from Weaver's copy, so with it unset nothing is set up by itself, and **Set up in loom** and **Move onto Weaver** answer that Weaver hosts no copies of repositories.
   - A repository connected before loom was configured, or before this feature existed, is not set up by itself, so loom is never asked to clone anything at an upgrade. In **Repositories**, edit it and either pick an existing **Loom workspace**, or press **Set up in loom** to have loom clone one from Weaver. A workspace you pick or clear by hand is never replaced afterwards.
   - **Move an existing workspace onto Weaver.** With a workspace mapped, the edit dialog's **Pushes to** line says whether loom's push on commit, its fetch before a session and its land use GitHub or Weaver's copy. **Move onto Weaver** points the workspace's `origin` at Weaver's copy (needs the copy to have synced) and keeps GitHub as a second remote named `github`; **Move back to GitHub** undoes it. Running sessions carry on, and loom does the git work in the checkout.
   - A set-up that loom refuses or fails is retried by itself only after a wait, ten minutes at first and longer after repeated failures. **Try again** in the repository's edit dialog retries at once.
   - **This needs a loom that has the workspace routes** (loom's ADEVT-1552). With an older loom, the edit dialog says loom needs an update, and nothing else changes: sessions, memory sync and a workspace picked by hand work as before.
6. Check **System Settings → Integrations → Loom**: loom reachable, the agent user active.

Each session gets its own key for the agent user, revoked when the session ends (and expiring after 30 days at the latest). Deleting a work item ends its session in Weaver; the loom session keeps running without Weaver access.

**Memory sync.** Each time the API starts, it gives loom `LOOM_AGENT_WEAVER_URL` and a new key for the agent user, named `loom memory sync`, which loom's memory sync uses to keep each repository's Claude memories in Weaver. It retries until loom accepts, so loom may start after Weaver, and an agent user created later is picked up within 30 seconds. Once loom holds the new key, the previous `loom memory sync` key is revoked. `loom integration status` shows the connection. If loom refuses the URL (it must have no path), the API logs `loom refused the memory sync connection` and stops trying until it restarts. The API pushes only at startup: if the key is deleted or the agent user deactivated, loom pauses its sync until the API restarts and issues a new key. Changing `LOOM_AGENT_USER` leaves the old user's `loom memory sync` key in place; delete it, or deactivate that user.

## 10. AI assistant (optional)

A chat panel for **system admins** that reads and changes Weaver through its MCP tools. It runs Claude Code in its own `assistant` container, on the operator's Claude subscription, an Anthropic API key, or both with a switch between them; Weaver's database never holds either credential. Subscription sign-in is for the admin's own use, so the panel is admin-only. Reads run freely; every change shows an **Approve / Deny** card first.

1. **Start the container** with the Compose profile: add `COMPOSE_PROFILES=assistant` to `.env` (or run `docker compose --profile assistant up -d`).
2. **Give the API and the container the same token** in `.env`:

   | Variable | Value |
   |---|---|
   | `ASSISTANT_URL` | `http://assistant:7431` |
   | `ASSISTANT_TOKEN` | A long random secret, e.g. `openssl rand -hex 32` |
   | `ASSISTANT_MODEL` | Optional; a model alias (`opus`, `sonnet`, `haiku`, `opus[1m]`) or full model ID. Default `opus`; the AI assistant card under System Settings → Features overrides it |
   | `ASSISTANT_EFFORT` | Optional; `low`, `medium`, `high`, `xhigh` or `max`. Default `medium`; the AI assistant card under System Settings → Features overrides it |
   | `ASSISTANT_RUN_CONCURRENCY` | Optional; how many unattended runs of a transition's "run an assistant skill" action go at once, an integer of at least 1. Default `2`. The API reads it. It is only the default: the AI assistant card in System Settings → Features sets the limit (1 to 16) without a restart |
   | `ASSISTANT_RUN_TIMEOUT` | Optional; how long one such run may take before it is ended as timed out, a Go duration above 0. Default `30m`. The API reads it |
   | `ASSISTANT_CONTEXT7_API_KEY` | Optional; a Context7 key (`ctx7sk-…`) that raises the rate limit of the assistant's library docs lookups. Only the assistant container reads it |

   Use `ASSISTANT_TOKEN`, not `ASSISTANT_TOKEN_FILE`: Compose passes the same value to the API and the container, and the container reads only `ASSISTANT_TOKEN`.

   With the API outside Compose, run the container with host networking (as `docker-compose.override.yml` does for development), set `ASSISTANT_URL=http://localhost:7431`, and set the container's `WEAVER_URL` to `http://localhost:<API port>`. Over a Docker bridge instead, a host firewall that drops bridge traffic to the host's ports makes every Weaver call from the assistant time out.
3. **Give Claude Code a credential**, one or both of:
   - **Your subscription:** sign Claude Code in once with `docker compose exec assistant claude auth login`. The login lives in the `assistant_claude` volume. Don't put a claude.ai credential (such as `CLAUDE_CODE_OAUTH_TOKEN`) in `.env`: the API and worker load all of `.env`, and Weaver must never hold one.
   - **An Anthropic API key** from the Claude Console: set `ASSISTANT_ANTHROPIC_API_KEY` in `.env`, then `docker compose up -d assistant`. Compose passes it to the assistant container alone; the API and worker load it with the rest of `.env` but never use it. An API key isn't a claude.ai login, so Anthropic's terms let a third-party app use it where they forbid one handling a login.
4. **Turn it on** in **System Settings → Features → AI assistant**: the card shows the runner reachable, whether Claude Code is signed in and whether a key is set, and the model and effort in use. With a key set, **Use the API key** switches chats from the subscription to the key and back. Switching stops running chats, and each picks up on its next message. Claude Code doesn't check a key until a chat uses it, so a wrong key shows up on the first message. **Look up library docs (Context7)** lets new chats look up third-party library and tool docs on Context7 without asking for approval. The assistant's search text leaves your install for Context7, so the switch is off by default. Switching it stops running chats too. The ✦ button (or **Ctrl+.**) then opens the panel.

Each conversation's Claude Code process gets its own Weaver API key for the admin, revoked when the process stops (and expiring after 24 hours at the latest). Turning the setting off stops every running conversation.

## 11. Memory facts (Graphiti, optional)

Weaver can extract the facts each repository memory file states into a knowledge graph, so the repository's audit page can show them beside the file, flag a file a newer one contradicts, rank `MEMORY.md` so rules come first, and propose edits that fix contradictions and duplicates for a person to accept or reject. Weaver stays the source of truth: the graph is derived data, and a system admin can rebuild it at any time.

**Data leaves your machine.** With the default provider (`LLM_PROVIDER=anthropic`), the content of every ingested memory file, and of every file a proposal draft covers, is sent to the Anthropic API. `GRAPHITI_URL` with `GRAPHITI_TOKEN` turns the feature on in the API and worker; `LLM_API_KEY` is what the service needs to call the Anthropic API, and the route by which memory content leaves your install. To keep memory on your machine, use [a local model](#running-extraction-locally).

1. **Set the variables** in `.env` first (the table below), because `graphiti` exits at startup until `GRAPHITI_TOKEN` is set, and, with `LLM_PROVIDER=anthropic`, `LLM_API_KEY`. The API and worker read the `GRAPHITI_*` rows; the `graphiti` service reads its own rows from `.env` through Compose and never sees the rest of the file. An empty value means the default.

   | Variable | Read by | Default | Meaning |
   |---|---|---|---|
   | `GRAPHITI_URL` | API, worker | unset | The service's address, `http://graphiti:8000` in Compose. Setting it turns the feature on |
   | `GRAPHITI_TOKEN` | API, worker, `graphiti` | unset | Shared bearer token, e.g. `openssl rand -hex 32`. Required with `GRAPHITI_URL`: setting only one of the two stops the API and worker at startup |
   | `LLM_PROVIDER` | `graphiti` | `anthropic` | `anthropic`, or `openai` for any OpenAI-compatible endpoint |
   | `LLM_MODEL` | `graphiti` | `claude-haiku-5-5`; `qwen3:8b` with `openai` | The extraction model |
   | `LLM_API_KEY` | `graphiti` | empty | Required for `anthropic`; empty is fine for Ollama. The API and worker load all of `.env` too, so treat the file as holding the key |
   | `LLM_BASE_URL` | `graphiti` | `http://ollama:11434/v1` | The OpenAI-compatible endpoint; unused for `anthropic` |
   | `GRAPHITI_MAX_EPISODE_BYTES` | `graphiti` | `32768` for `anthropic`, `12288` for `openai` | The largest file version sent for extraction; a bigger one is skipped and shown as too large |
   | `OLLAMA_MODEL` | `graphiti` (and the API and worker, as for semantic search) | `nomic-embed-text` | The embedding model. In Compose `graphiti` always reaches Ollama at `http://ollama:11434`, whatever `OLLAMA_URL` says in `.env` for a host-side API |
   | `GRAPHITI_INGEST_INTERVAL` | worker | `10s` | How often the worker looks for versions to extract (Go duration) |
   | `GRAPHITI_CURATE_INTERVAL` | worker | `60s` | How often it looks for repositories due a curation draft |
   | `GRAPHITI_CURATION_DEBOUNCE` | worker | `2m` | How long after a change it waits before drafting proposals |

2. **Start the services** with the Compose profile: add `COMPOSE_PROFILES=graphiti` to `.env` (or pass `--profile graphiti` to `docker compose`). The profile starts `graphiti` (a Python service built from `docker/Dockerfile.graphiti`), `falkordb` (its graph database, in the `falkordb_data` volume) and `ollama` with `ollama-init` (the embedding model). None of them publishes a port: only the API and worker reach `graphiti`. Without Compose, run the `ghcr.io/aidan-bailey/weaver/graphiti` image beside a FalkorDB 6.2.0 or later and an Ollama with `nomic-embed-text`, and set `FALKORDB_HOST`, `FALKORDB_PORT` and `OLLAMA_URL` on it.

3. **Apply it** with `docker compose up -d`, which recreates the API, worker and `graphiti` with the new values; `docker compose restart` re-reads neither `env_file` nor the Compose environment, so it would leave them on the old ones. Turning the feature on for the first time replays every stored version of every live memory file since that file's last tombstone, one version per repository per turn, so a large backfill never holds up another repository's new writes; that replay is what drives the time and cost on an install with history. The spec's §5 measurement was about $0.09 for 12 versions with the default model, roughly $0.0075 each. The audit page shows its progress ("Extracting facts: 12 of 95 versions"). A repository's `MEMORY.md` stays path-sorted until its first pass finishes, then is ranked. If `graphiti` is down, the page keeps showing the facts it has, with a "Fact extraction paused" note, and no attempt is spent.

Searching the facts by meaning (the MCP tool `find_memories`, and `GET /api/v1/memories/search`) uses the same Ollama, which the `graphiti` profile already runs. With `OLLAMA_URL` set on the API and the worker, the worker's `memory.embed` task embeds each fact with `OLLAMA_MODEL`, and the API asks Ollama to embed each search query. Without Ollama, or while it is down, facts are ranked by keyword alone.

A version that fails five times (a provider outage can exhaust the retries) stays failed until someone with write access to the repository's memories chooses **Retry** in the facts panel.

### Running extraction locally

`LLM_PROVIDER=openai` with the Compose `ollama` service keeps memory on your machine. It is slow on an 8 GB GPU, and its judgement of which facts a newer file contradicts is less reliable than Claude's. `ollama-init` then pulls `LLM_MODEL` as well as the embedding model. Set, in `.env`:

| Variable | Value | Why |
|---|---|---|
| `LLM_PROVIDER` | `openai` | extract through the Ollama endpoint |
| `LLM_MODEL` | optional; default `qwen3:8b` | the model `ollama-init` pulls and the service asks for; set it to use another Ollama model |
| `OLLAMA_FLASH_ATTENTION` | `1` | smaller attention memory |
| `OLLAMA_KV_CACHE_TYPE` | `q8_0` | a smaller key/value cache, so a 16K context fits |
| `OLLAMA_CONTEXT_LENGTH` | `16384` | at 8K, Ollama silently cuts these prompts to about 4K tokens |
| `OLLAMA_NUM_PARALLEL` | `1` | one request at a time, so the context is not divided |

The `ollama` service passes these four through from `.env`; an empty or unset one leaves Ollama's own default, so semantic search alone is unchanged.

The GPU reservation and the `ollama` service's 2 GB memory cap depend on the host, so the base file sets neither. Put them in a `docker-compose.override.yml` (Compose merges it on `docker compose up`; with `-f docker-compose.yml` add `-f docker-compose.override.yml`). This one reserves an NVIDIA GPU, which needs the NVIDIA Container Toolkit, and raises the cap to fit the model:

```yaml
services:
  ollama:
    deploy:
      resources:
        limits:
          memory: 12G
        reservations:
          devices:
            - driver: nvidia
              count: all
              capabilities: [gpu]
```

### Rebuilding facts

A system admin can drop a repository's graph and extract it again from the stored memory files: open the repository's memories page and choose **Rebuild facts**, which confirms first, since it re-extracts every version and costs API usage. Use it after changing `LLM_PROVIDER` or `LLM_MODEL`, or when the graph and the facts look out of step. The request is `POST /api/v1/admin/repositories/{repoId}/memories/rebuild`, answered `202`. Open proposals are marked superseded, because the facts they came from are gone. **A rebuild forgets rejected proposals and curation fixes.** Issue keys embed Graphiti's edge UUIDs, and a re-extraction creates new ones, so the issues a person rejected are drafted again, and the facts that an accepted curation edit removed come back as current but invalid; curation versions are never ingested, so they stay that way until Claude or a person next writes that file. Memory files themselves are never changed by a rebuild. Deleting a repository leaves its graph behind for up to an hour, until the worker's sweep drops it.

## 12. Code intelligence (Serena, optional)

A separate `serena` service runs [Serena](https://github.com/oraios/serena) language servers over a checkout of the default branch of each repository whose **Code intelligence** switch is on, so symbol lookups cost memory once per repository however many sessions ask. It serves Go, TypeScript and Python (a language needs five files in the repository). The API's symbol routes (`GET /api/v1/repositories/{repoId}/symbols`, `…/symbols/find` and `…/symbols/references`) query the service, and so do the MCP tools `get_symbols`, `find_symbols` and `find_references` through them; a repository with the switch off answers them `code_intelligence_off`.

**Turn the switch on only for repositories you trust.** Switching a repository on makes the service download that repository's dependencies from the internet (Go modules, npm packages, Python wheels) and run language servers over its code. Installs are restricted so that they run no install scripts, build backends or editable installs, but the service still fetches whatever the repository's manifests name and parses its code. It runs as an unprivileged user on its own network, with no route to Postgres, NATS or object storage and no credential for any of them. That isolation is the one the release's `docker-compose.yml` gives: it publishes only `web` on the host. A dev stack (`docker-compose.override.yml` publishes Postgres, NATS without authentication, MinIO, graphiti, Ollama and Mailpit on every interface), or any install that publishes those services on the host, is reachable from the service through the network's gateway; do not switch repositories on in such an install. Only a system administrator can turn the switch on or off.

**Switched-on repositories are not isolated from each other.** Every switched-on repository's checkout lives in the one container, under the one user. The service keeps Serena's own file access inside each checkout: it trusts no project, so a symlink committed to a repository that points outside it is refused, and git checks a committed symlink out as a plain file, so an installer cannot be pointed through one. The service's token is not in any child's environment, and the supervisor makes its own `/proc/<pid>/environ` unreadable to them; neither holds against root in the container. Docker's init (pid 1) and any process started with `docker exec` (the health check, a `compose exec` shell) do carry the token in a readable environment, which grants a process in the container nothing it cannot already do: every instance listens on `127.0.0.1` in the container without authentication, and every checkout is a file the same user reads. The token opens only the supervisor, on the `serena` network. It cannot keep the language servers inside. A repository's build configuration (a Python package whose wheel ships a `.pth` file, a Go `replace` with an absolute path, a TypeScript `paths` entry) can make its language server read files outside its checkout, including another switched-on repository's checkout, so a caller who may query repository A could learn symbols of repository B. A `.pth` file in a wheel was shown to do this (a requirement naming a local or `file://` wheel is installed too, and its `.pth` works the same way); the Go and TypeScript routes are the same kind of thing and were not tried. Switch on only repositories whose committers you would trust to read every other switched-on repository.

1. **Set the variables** in `.env`. The API reads `SERENA_URL` and `SERENA_TOKEN` (both or neither; setting one alone stops the API at startup); the `serena` service reads `SERENA_TOKEN`, `SERENA_POLL_INTERVAL` and, through Compose, `SERENA_MEMORY_LIMIT`, and never sees the rest of `.env`.

   | Variable | Default | Meaning |
   |---|---|---|
   | `SERENA_URL` | unset | The service's address, `http://serena:9140` in Compose. With `SERENA_TOKEN` it makes the switch appear in the repository form |
   | `SERENA_TOKEN` | unset | Shared bearer token, e.g. `openssl rand -hex 32`. The service refuses to start without it |
   | `SERENA_POLL_INTERVAL` | `30s` | How often the service looks for repositories to start, stop or move to a new commit (Go duration). A flipped switch takes effect within the worker's `MIRROR_POLL_INTERVAL` plus this. A new commit first has to reach the mirror, which fetches when its last attempt is older than `MIRROR_SYNC_INTERVAL` (default `15m`) and is looked at every `MIRROR_POLL_INTERVAL`, so it can take up to both plus this; **Sync** on the repository's row requests a mirror sync, which the worker claims at its next `MIRROR_POLL_INTERVAL` tick |
   | `SERENA_MEMORY_LIMIT` | `6G` | The memory limit of the whole container, shared by every repository's language servers |

2. **Start the service** with the Compose profile: add `COMPOSE_PROFILES=serena` to `.env` (or pass `--profile serena`), then `docker compose up -d`. The image is built from `docker/Dockerfile.serena` and published as `ghcr.io/aidan-bailey/weaver/serena`. It publishes no port: only the API reaches it, over the `serena` network that the `api` service also joins. It needs mirrors (`MIRROR_DIR`, section 5), which it mounts read-only from the `repomirrors` volume, and keeps its checkouts, instance data and download caches in the `serena_data` volume.

   **An install that runs its own copy of the Compose file** (not the one in the release) must add the `serena` service, the `serena` network and the `serena_data` volume to it by hand, put `api` on the `serena` network as well as `default`, and give the API `SERENA_URL` and `SERENA_TOKEN`. Compare it with `docker-compose.yml` in the release, and keep the service's `init: true` (without it the supervisor would be PID 1 and would not reap the language servers reparented to it, so dead ones pile up as zombies), `cap_drop: [ALL]`, `no-new-privileges` and the ten-minute health check `start_period`. Mirrors made before this release are mode 0700 and the service cannot read them: the worker's next fetch opens each one, and until then the repository shows `error`.
3. **Switch a repository on** as a system administrator: open the repository (Namespace Settings → Repositories, or System Settings → Repositories for the default namespace), edit it and turn on **Code intelligence**. The repository must be linked to a project, as for a mirror. The worker writes the list of switched-on repositories to `code-intelligence.json` beside the mirrors every `MIRROR_POLL_INTERVAL`, and the service picks it up on its next pass.

The first start of a repository clones it, downloads its dependencies and starts its language servers, which takes minutes; later starts of the same commit reuse the checkout and the installed dependencies (`instances/<id>/state.json`). The first Python repository also downloads the Python language server (Pyright, through `uvx`, with the Python it needs) into the service's home and uv cache on the `serena_data` volume, which needs the network; Go's and TypeScript's language servers are in the image. An instance becomes `ready` only once the language servers have answered a real request about a source file (when the repository has one Serena can be asked about), so a language server that fails to start shows as `languages_dropped`, or as `error`, rather than as a `ready` repository whose calls fail. A new commit on the default branch stops the repository's instance, moves its checkout and starts it again, and the repository is unavailable (503) meanwhile. A dependency download that fails is recorded and does not stop the instance: symbols still resolve, imports may not. A repository with npm dependencies that come from git fails its node step by design.

**Third-party Python imports resolve only in some repositories.** Pyright is started through `uvx` and so does not find the virtual environment the service installs. When the installer made a `.venv` at the checkout's root, the service writes a `pyrightconfig.json` there that names it, and imports of installed packages resolve. It writes nothing when the repository tracks its own `pyrightconfig.json`, has Pyright settings in its root `pyproject.toml`, or tracks anything under `.venv`, and a repository whose virtual environments are all in subdirectories (a monorepo whose Python manifests are all under subdirectories, as Weaver's own is) gets nothing either. There, third-party imports are unresolved in Python files; symbols inside the repository still resolve. Go and TypeScript resolve their dependencies (the Go module cache, `node_modules`).

**Reading the service's state and memory.** `GET /status` on the service (with `Authorization: Bearer <SERENA_TOKEN>`; it has no published port, so run it from a container on the `serena` network, for example `docker compose exec api sh -c 'wget -qO- --header="Authorization: Bearer $SERENA_TOKEN" http://serena:9140/status'`, which uses the API container's own `SERENA_TOKEN`) lists each switched-on repository's `state` (`preparing`, `starting`, `ready`, `error` or `unsupported`), `commit`, `languages` (and `languages_dropped`, the ones left out because the instance would not start with them), `dependencies` (`go`, `node` and `python` as `ok`, `failed` or `skipped`), `error` and `rss_bytes`, the resident memory of that repository's Serena and language servers together (0 unless the repository is `ready`). A repository with no file to check its language servers on (every file of its main language is under `vendor`, `node_modules` or a dot-directory, or matched by its `.gitignore`) shows `ready` even when they failed to start, and its symbol calls then fail. The service's log (`docker compose logs serena`) prints `serena memory` with each figure when an instance becomes ready and every ten minutes. Size `SERENA_MEMORY_LIMIT` for the sum of the after-use figures below over the repositories you switch on, with some headroom; dependency installs and language server indexing run in the same container.

**Measured figures.** From runs on 2026-12-11 over two repositories: Weaver's own (Go, TypeScript and 14 Python files) and `pallets/flask` (Python, with its virtual environment). One run started the supervisor and Serena 2.1.0 natively, outside Docker; the other ran the image in its container, on a new data volume. Each repository's figure is `rss_bytes`, the resident memory summed over an instance's process tree; shared pages count once per process, so it overstates a little. The container's own figure is the memory `docker stats` shows for the whole container.

| Repository | native, at `ready` | native, after queries | container, at `ready` | container, after queries |
|---|---|---|---|---|
| Weaver's own repository | 1.13 GB | 2.47 GB | 1.06 GB | 2.46 GB |
| `pallets/flask` | 0.29 GB | 0.50 GB | 0.28 GB | 0.45 GB |
| Both (`rss_bytes` summed) | 1.44 GB | 2.99 GB | 1.34 GB | 2.91 GB |
| The container (`docker stats`) | | | 1.02 GiB | 2.56 GiB |

An earlier container run, taken a few minutes after `ready` with more queries, showed 3.47 GB summed and 3.02 GiB for the container: expect 3 to 3.5 GB after use for these two repositories. A host that is short of memory swaps the idle language servers out, and `rss_bytes` then reads far lower than the memory the instance needs (on a host that was swapping heavily, the same state read from 0.05 to 2.1 GB for Weaver's own repository); read it soon after a query.

Memory grows with use: an instance is small when it becomes `ready` and grows when callers query it, because the TypeScript and Go language servers load on demand. The peak over the native run was about 3 GB, during the queries; the container's peak was 2.9 GiB. The data directory held 1.3 GB after both repositories in the container (checkouts 530 MB, caches 597 MB, the home directory 238 MB, instance files 1 MB), plus 26 MB of language servers in the image. The first `find_symbol` without a path on a repository of Weaver's size took about 83 s natively and over two minutes in the container (Serena opens every file of every language to answer it) and later calls about a second, so a client of the service needs a timeout that allows for the first. A cold start of both repositories, with the image's pins and a new data volume, took 38 s to `ready`.

`SERENA_MEMORY_LIMIT`'s default of `6G` holds those two repositories after use (about 3.5 GB) with headroom for installs and indexing. It is not a measure of larger sets: a third repository of Weaver's size adds about as much as Weaver's own, 2.5 GB, and nothing has yet measured loom or warper, the other repositories this was meant for. Size the limit from the after-use figures of the repositories you switch on.

Switching a repository off, or deleting or unlinking it, stops its instance and deletes its checkout on the service's next pass. The image's tool set is fixed to three read-only tools (`get_symbols_overview`, `find_symbol`, `find_referencing_symbols`): the service cannot change a file or run a command for a caller.

## 13. Item checks (optional)

Weaver can check each open work item against the items nearest to it and flag the ones that repeat, overlap, contradict or have been overtaken by another item of their project, or whose own comments contradict their description. A check compares the item with its five nearest items by the semantic search embeddings, in one call to a language model. It reports five kinds of problem: `duplicate`, `overlap`, `conflict`, `stale` (another item has made this one stale) and `self_stale` (the item's own comments contradict its description), each with a confidence of high or medium. The findings show on the item's page under **Possible problems**, where a project owner, admin or member can dismiss and restore them, as a **Possible problems** filter on the item lists and graphs and a mark on rows in the item lists, in the MCP tools `get_items` and `find_items`, and in the starting prompt of an agent session. Findings are suggestions: Weaver never changes an item because of one.

**Data leaves your machine.** A check sends the title, description and comments, internal comments included, of an open item and of its nearest items to the model provider, and it does so for every open item in every project. Attachments are never sent. With the default provider that is the Anthropic API.

1. **Turn semantic search on.** Item checks need the embeddings: start the `semantic-search` Compose profile (it runs Ollama), then switch on **System Settings → Features → Semantic Search**. Turning semantic search off, or deleting its setting, turns item checks off.
2. **Save a model provider key** under **System Settings → Integrations → Model provider**: the provider is `anthropic`, the model is `claude-haiku-5-5` unless you change it, and an optional base URL sends calls through a gateway. The key is stored encrypted, as the SMTP password is, with `ENCRYPTION_KEY` (32 bytes) or, when that is unset, a key derived from `JWT_SECRET`, and is never shown again: to change the model alone, leave the key field as it is. If that secret changes, the saved key can no longer be read and the card asks for it again. The key can't be removed while item checks are on.
3. **Turn it on** under **System Settings → Features → Item checks**. The switch asks you to confirm, because turning it on starts checking every open item in every project. The card then shows how many items are waiting to be checked, and **Check all again** queues every open item once more. A paused check (a rejected key, a billing problem, an unknown model or base URL, a rate limit, an unreachable provider, or no readable key) shows its reason on the card, and the worker tries again every couple of minutes; saving the model provider, or turning the switch on, makes it try at once.

The worker does the checking, so it must be running. A change to an item or one of its comments queues it for a check `ITEM_CHECK_DELAY` after the latest change, and the worker looks for due items every `ITEM_CHECK_INTERVAL`. Both are read by the worker alone.

| Variable | Default | Meaning |
|---|---|---|
| `ITEM_CHECK_INTERVAL` | `30s` | how often the worker looks for items that are due a check |
| `ITEM_CHECK_DELAY` | `2m` | how long after an item's latest change it is due a check |

**Cost.** In the design's trial a check averaged about 9,700 input and 2,900 output tokens, about $0.0025 on `claude-haiku-5-5`, and took about 14 seconds. Turning the switch on checks every open item once: 500 open items cost about $1.25 and take about half an hour. After that only items that change, and their neighbours, are checked again, and an item whose input is unchanged makes no call.

## 14. Phone notifications (optional)

Weaver can be added to a phone's Home Screen, where it opens like an app, and it can buzz the phone when something on a person's Feed (an agent session or an item chat waiting on them) has waited for a minute. Nothing is configured in Weaver for this: each person turns it on for their own phone. What your installation must provide:

- **HTTPS.** A phone installs the app and receives notifications only from a site served over HTTPS. A notification takes 60 to 75 seconds to arrive after the wait starts, and never later than about 105 seconds.
- **Outbound HTTPS from the API and the worker** to the phones' push services: `*.push.apple.com` (iPhone and iPad), `fcm.googleapis.com` (Chrome and Android), `updates.push.services.mozilla.com` (Firefox) and `*.notify.windows.com` (Edge). Weaver sends only to those hosts, so a browser whose push service is not on the list cannot turn notifications on and says so. Weaver makes its own key pair the first time it is needed and keeps it in the database, its private half encrypted with `ENCRYPTION_KEY` (or, without one, a key derived from `JWT_SECRET`), as with other stored secrets: a database restored under another key, or a changed `JWT_SECRET`, makes the pair unreadable and every notification route fails until the `push_vapid_keys` row is deleted and the API and worker restarted, after which each phone must turn notifications off and on again (the exact steps are in `docs/claude/feed-push-notifications.md`).
- **`BASE_URL` is the address phones open.** A tap on a notification opens a link built from it.
- **A longer sign-in.** The installed app keeps its own sign-in, and a sign-in lasts `JWT_EXPIRY` (24 hours by default), so the app asks for a password every day. People who answer from a phone are better served by `JWT_EXPIRY=720h` in `.env` (restart the API after changing it). After a sign-in expires, a tap on a notification asks for the password and then opens the item.
- **A proxy of your own must not cache `/sw.js` or `/manifest.webmanifest`.** The included `nginx.conf` sends them with `Cache-Control: no-cache` so an upgrade reaches phones at once; a one-year cache on them keeps phones on the old version.
- **Clocks that agree.** The minute is counted from the time loom reports for the wait. If the loom host's clock runs ahead of the Weaver server's by some seconds, notifications arrive that much later; if it runs behind, two waits of one session that follow each other closely can count as one and the second never buzzes. Keep both hosts on network time.

To install on an iPhone (iOS 16.4 or later): open Weaver in Safari, tap Share, then **Add to Home Screen**, open Weaver from its new icon (it starts signed out, with its own storage; sign in with your password), then go to **Preferences → Notifications → Turn on notifications** and allow them. **Send a test** checks the whole path. Other browsers with push support get the same section without installing anything. Notifications are limited to the Feed: nothing else Weaver emails about buzzes the phone.

## 15. Code graphs (optional)

The worker builds a code graph of each repository whose **Code graph** switch is on: the files, functions and types of its default branch and how they link, extracted with [graphify](https://github.com/Graphify-Labs/graphify) without a language model. People see it on the repository's **Code graph** tab, and agents ask it with the MCP tools `search_graph`, `find_graph_paths` and `get_graph`. It is built again after a sync moves the default branch, one repository at a time, and needs repository mirrors (`MIRROR_DIR`, section 5). An install with no switch on needs nothing from this section.

**Turn the switch on only for repositories you trust.** graphify parses code that nobody has reviewed.

**With Docker** there is nothing to install. The worker's image (about 470 MB) has graphify in a root directory of its own, where it runs as a user of its own (65521) with no network and sees none of the worker's files but the code. For that the worker must be root (no `user:`) and PID 1 (no `init: true`, no shell) in its container, as in the release's `docker-compose.yml`. Of Docker's default capabilities a build needs `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `KILL`, `SETGID`, `SETUID` and `SYS_CHROOT`: a Compose file that drops all must add these back. Without root, PID 1 or one of them, `KILL` apart, every build fails with `code_graph_extractor_blocked`. Without `KILL`, only a build that runs past `CODE_GRAPH_TIMEOUT` goes wrong: it can't be ended and holds up every other graph until it ends or the worker restarts. Do not set `GRAPHIFY_ROOT` or `GRAPHIFY_BIN` there, not even to nothing: `.env` overrides the image, and an empty `GRAPHIFY_ROOT` takes the walls away and finds no graphify.

**Memory.** `docker-compose.yml` limits the worker to 1 GB, which leaves room for reading the largest graph Weaver accepts. A repository of about 1,500 code files builds in 16 to 24 seconds and takes the worker's container to about 400 MB at its peak, so an install that runs its own copy of the Compose file and keeps 512 MB still builds a repository of that size; raise it to `1G` for larger ones. Bundled or generated scripts cost far more than their number suggests: ten just under 1 MB took 103 seconds and 745 MB. When the kernel ends graphify for want of memory, the build fails with `code_graph_extract_failed`.

**Without Docker**, install graphify with [uv](https://docs.astral.sh/uv/) as the worker's own user:

```sh
uv tool install 'graphifyy[sql]==0.9.138'
```

The worker looks for `graphify` on its `PATH`. A systemd service's `PATH` does not hold uv's directory for commands, so set `GRAPHIFY_BIN` to the full path (`uv tool dir --bin`, run as that user, prints the directory). It has to be exactly this version: another fails with `code_graph_extractor_version`, so look here again after upgrading Weaver. Without graphify only code graphs fail (`code_graph_extractor_missing`); the rest of the worker is not affected.

Without Docker there is no `GRAPHIFY_ROOT`: graphify runs as the worker's user, with its rights to files. It is handed only a `PATH`, a temporary home and a locale, but it can read what that user can, the `.env` with its secrets among them and, on Linux, the running worker's environment. On Linux it gets no network (on amd64 or arm64; on another processor every build fails with `code_graph_extractor_blocked`), but the other walls of the image are missing, and a process that leaves its process group outlives the build. On another system it has the network too. Give the worker a user of its own, and switch on only repositories you trust.

**Before you turn a switch on, replace the `weaver-mcp` binary on the loom host** (section 9), if you run loom agent sessions. Loom agent sessions get the graph tools only from a new binary there, and from the moment the switch is on, the starting prompt of every agent session that works on the repository, or has it as a linked one, names the three tools, which an older binary doesn't have.

**Switch a repository on** as a system administrator: open the repository (Namespace Settings → Repositories, or System Settings → Repositories for the default namespace), edit it and turn on **Code graph**. The repository must be linked to a project, as for a mirror. Turning the switch off deletes the graph.

A build that fails keeps the graph that was there. The same commit is tried again after 5 minutes, then after twice as long each time, up to 6 hours; a new commit is tried at once. The worker's log says why (`code graph build failed`). A build that ends the worker itself counts as a failed one too, but logs no such line: look for why the worker stopped. After a fix, turn the switch off and on again to build at once: turning it off deletes the graph and the wait. A build that is under way goes on to its end, at most `CODE_GRAPH_TIMEOUT`, and the new one waits for it.

Configuration, tests, vendored code, build output and files over 1 MB are left out of a graph. A repository with more than 20,000 files or 200 MB of code, or more functions and links than a graph can hold, fails with `code_graph_too_large`, and a build that takes longer than `CODE_GRAPH_TIMEOUT` with `code_graph_timeout`.

The worker alone reads these:

| Variable | Default | Meaning |
|---|---|---|
| `CODE_GRAPH_POLL_INTERVAL` | `1m` | how often the worker looks for a graph that is due |
| `CODE_GRAPH_TIMEOUT` | `5m` | the limit on one build |
| `GRAPHIFY_BIN` | `graphify` (the image sets `/usr/local/bin/graphify`) | the extractor: a name on `PATH` or a path; with `GRAPHIFY_ROOT`, inside that directory |
| `GRAPHIFY_ROOT` | unset (the image sets `/opt/graphify`) | the root directory graphify is shut into; unset runs it in the worker's own file system |
