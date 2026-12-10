# Agent environment variables

Work item: ADEVT-562 (Secret store for agents). Status: design, awaiting approval.

## Intent

Agents started from a work item mostly need API keys to do real work: Anthropic, Binance, FRED and the like. Today a key reaches a session only if it is already on the loom host or someone pastes it into the chat, where it lands in the transcript Weaver archives.

Weaver will hold a list of named variables, some secret and some plain, and write them to a `.env` file in the agent's worktree when the session starts. The code the agent runs and tests then finds its keys the way it does on a developer's machine.

## Goals

- A namespace and a project each own a list of `NAME=value` variables. Each variable is marked secret or plain.
- A session gets its project's namespace's variables plus its project's. On a name clash the project's value wins.
- Every session in scope gets them with no step at start, including sessions a workflow starts.
- A secret's value is encrypted at rest and is never returned to a person after it is saved; it can only be replaced.
- Values reach the worktree as a file, not through the conversation, so they enter the archived transcript only if the agent prints them.
- The file is never committed by loom's push (`git add .`).

## Non-goals

- Variables owned by a user or by a repository.
- Real process environment variables for Claude. That needs a loom change; the file is the delivery.
- A file name other than `.env`, or more than one file.
- Multi-line values.
- Importing a pasted `.env`, a description field, a change history of values, or an audit log of reads beyond one server log line.
- Redacting values from transcripts or archives.
- Showing or managing the variables in the MCP tool sets of the assistant or of people.

## Anti-goals

- A secret value in a log line, an error text, an event, a tool result or a prompt.
- A route through which a signed-in person, or any key other than a live session's own, reads a secret's value.
- A `.env` that a push commits.
- A write that destroys what the agent or the repository put in `.env`.

## Constraints

- Loom's create call takes no session environment and no files, only `mcp_servers` (`api/internal/loom/client.go`). No loom change is part of this work.
- `weaver-mcp` runs inside every agent session as a child of Claude, with the session worktree as its working directory (checked on the loom host: `/proc/<pid>/cwd` of each running `weaver-mcp` is its session's worktree). It is a binary on the loom host's `PATH` that no image build replaces, so it ships separately from the API.
- A session's API key is an ordinary key of the bot user (`LOOM_AGENT_USER`). The only link from key to session is `loom_sessions.api_key_id`, which is set at start and set to NULL when the session ends, when the key is also revoked.
- `model.AuthInfo.KeyID` holds the calling key's id for `wvk_` keys and the zero UUID for a JWT.
- `projects.namespace_id` is nullable.
- The API is additive only: no existing route, parameter or response changes.
- The repo's rules apply as written in the `CLAUDE.md` files: migrations through `make migrate-new`, RBAC in the service, keyed errors, every UI string in all nine locale files, tests at the entry point the client hits.

## Approaches

### Where a variable lives

1. **Namespace or project (picked by the owner).** A variable belongs to a namespace or to one project; a session gets both lists, project first. A shared key such as `ANTHROPIC_API_KEY` is defined once on the namespace, and `BINANCE_API_KEY` sits on the trading project. It mirrors how labels are scoped.
2. **Per repository.** Simple, but a shared key is copied into every repository and rotated in each.
3. **Per user.** Worth its cost only when several people use different keys on the same repositories.

### How the file reaches the worktree

1. **`weaver-mcp` writes it (picked by the owner).** The session's MCP process asks the API for its session's variables with the session key and writes `.env` before it serves its first tool call. No loom change; the `weaver-mcp` binary on the loom host must be redeployed. The file appears a moment after Claude starts.
2. **Loom writes it.** Loom's create gains a `files` or `env` field. The file exists before Claude starts, but two repositories change and must ship together, and the values pass through loom's daemon.
3. **A tool hands values to the agent.** Dropped: the values would be in the transcript, which the close copies to object storage.

## Design

### Storage

One new table, `agent_env_vars` (my call for the name), shaped like `labels`' owner columns:

- `scope` is `namespace` or `project`; `namespace_id` and `project_id` are nullable owners with `ON DELETE CASCADE`, and CHECKs tie each to its scope.
- `name` matches `^[A-Za-z_][A-Za-z0-9_]*$`, at most 128 bytes. Names are case-sensitive, as environment names are, and unique per owner by exact name.
- `secret` is a boolean.
- `value_enc` holds every value, secret or plain, encrypted with the existing `crypto.Encryptor` (my call: one code path, and `secret` then decides only whether the API shows the value).
- `created_by`, `updated_by`, `created_at`, `updated_at`. Rows are hard-deleted: a deleted secret is gone.
- `loom_sessions` gains an index on `api_key_id` for the session route's lookup.

Limits, each a keyed 400: at most 100 variables per owner; a value is at most 8,192 bytes and holds no newline, NUL or other control character. An empty value is allowed.

### Managing variables (people)

Routes, mounted beside the label and assistant-skill scope routes:

| Route | Does |
|---|---|
| `GET /api/v1/namespaces/{slug}/agent-env` | lists the namespace's variables |
| `POST /api/v1/namespaces/{slug}/agent-env` | creates one: `{name, value, secret}` |
| `PATCH /api/v1/namespaces/{slug}/agent-env/{name}` | changes one: any of `name`, `value`, `secret` |
| `DELETE /api/v1/namespaces/{slug}/agent-env/{name}` | deletes one |
| the same four under `/api/v1/{namespace}/projects/{projectKey}/agent-env` | the project's variables |

A variable is addressed by its name within its owner, so no new top-level path segment is needed.

- **Who.** Listing and writing both need the manager role: namespace owner or admin for a namespace's variables, project owner or admin for a project's; a global admin passes. Another member gets 403 and a non-member 404, as for labels. As for labels too, the project's role alone decides for a project's variables: a namespace owner or admin who is not a member of the project gets 404.
- **Never the agent.** All eight routes refuse the agent bot user (`LOOM_AGENT_USER`, matched by email as the transition engine does) with 403 and a keyed error, whatever role the bot holds and whichever of its keys calls. An agent must not change what the next session receives. A person's own API key works as their sign-in does.
- **The response** is a named struct, never the model: `name`, `secret`, `value` (present only when `secret` is false), `created_at`, `updated_at`. A secret's value is in no response of these routes, including the reply to the write that set it.
- **A project's list** also carries `inherited`: the names of its namespace's variables, each with `secret` and `overridden` (the project defines the same name), and no values. A project admin sees what the `.env` will hold without being a namespace admin: the project's manager role is the only check on `inherited`, and no namespace role is asked for. A project without a namespace has an empty `inherited`.
- **PATCH.** An absent `value` keeps the stored one; a present one, the empty string included, replaces it. Changing `secret` from false to true is always allowed and keeps the value, which no response shows from then on. Changing it from true to false needs a `value` in the same request, since it would otherwise reveal a hidden value (400, keyed). A `name` renames and keeps the value; a taken name is 409, keyed, as on create.

### What a session gets (the session route)

`GET /api/v1/user/agent-env`, callable only by a live session's own key:

- The caller must be a `wvk_` user key whose id is the `api_key_id` of a `loom_sessions` row with `ended_at IS NULL`. Anyone else (a JWT, a system key, the bot's `loom memory sync` key, an assistant key, an ended session's key) gets 404 with a keyed error.
- It resolves the row's work item to its project, and the project to its namespace when it has one, and answers `{"variables": [{"name", "value"}]}`: the two lists merged, the project's value winning on an exact name, sorted by name, values decrypted. The reply carries `Cache-Control: no-store`.
- The session's key never names a project or item in the request, so it can read no other session's variables.
- A value that fails to decrypt (the encryption key changed) fails the whole request with 500 and a keyed error; the server logs the variable's name and owner, never a value. A partial file that silently lacks one key is worse than no file and a clear message.
- Each read logs one line: the session row's id and the count of variables.
- The route must be mounted where the bot's read+write key passes the middleware. The builder checks the groups in `api/cmd/server/main.go`.

### Start

`AgentSessionService.Start` changes in two ways:

- The `weaver` MCP server's `env` gains `WEAVER_ENV_FILE=.env`, on every start, whether or not variables exist yet. It is the switch that tells `weaver-mcp` it is in an agent session: without it `weaver-mcp` never asks for variables and never writes a file, so a person's own Claude Desktop or CLI is untouched.
- When the session has at least one variable at start, the prompt (`agent_prompt.tmpl`) gains a short section naming the variables, names only, capped at 50 with "and N more". It says: Weaver's MCP server writes them to `.env` at the root of the worktree when it starts; never print their values, paste them into a comment or commit the file; if `.env` is missing or lacks them, call the weaver MCP tool `write_env_file` and report what it says. Names need no neutralizing: their pattern admits only letters, digits and `_`.

The names are read inside the service with no role check on whoever starts the session: a member who may start an agent, or a workflow's start, gets the same section as an admin would. A failure of that read (a database error) fails the start before anything is created, like the start's other early checks.

### `weaver-mcp`: writing the file

One function does the write. It runs in two places: once at startup when `WEAVER_ENV_FILE` is set, and in a new tool.

**At startup.** Before serving stdio, `weaver-mcp` fetches the session route and writes the file, bounded at 10 seconds in total. Whatever happens, it then serves: a failure is printed to stderr and never stops the server. The invariant is that the file is written, or the attempt is over, before the first tool result. A resume relaunches Claude and so `weaver-mcp`, which refreshes the file: a rotated key reaches a paused session on resume.

**The tool `write_env_file`** (kind `local`, in the `agent` set only, no arguments): fetches and writes again and answers with the outcome and the variables' names, never a value. It is how an agent recovers a `.env` it overwrote (copying `.env.template` over it, say) and how a key rotated mid-session is picked up. Without `WEAVER_ENV_FILE` it refuses.

**The file.** The path is `WEAVER_ENV_FILE` relative to the working directory; the API always sends `.env`. The writer owns one delimited block and nothing else in the file:

```
# >>> weaver agent env: managed by Weaver, edits inside are overwritten >>>
ANTHROPIC_API_KEY=sk-ant-...
FRED_BASE_URL='https://api.stlouisfed.org/fred?x=1&y=2'
# <<< weaver agent env <<<
```

- No file: create it with the block, mode 0600.
- A regular file with a block: replace the block in place.
- A regular file without one: append the block at the end, so its values win in the parsers that take the last definition.
- An empty variable list: remove the block if there is one; delete the file if only whitespace is left; create nothing otherwise.
- The write is a temporary file in the same directory renamed over the target, and the result is always mode 0600.
- Anything that is not absent or a regular file (a symlink, a directory): refuse.

**Keeping it out of git.** Before writing, in the working directory:

- Not inside a git work tree: write.
- The path is tracked (`git ls-files --error-unmatch`): refuse. A tracked `.env` would carry the values into the next commit.
- Ignored (`git check-ignore -q`): write.
- Neither: add the path to the repository's exclude file (the one `git rev-parse --git-path info/exclude` names, which every worktree of the repository shares), then write. The line is the path anchored at the root (`/.env`), so no nested `.env` is affected; it is added only when absent and is never removed. That it outlives the session and reaches the main checkout is intended: the file it hides is one Weaver would write there again.
- `git` missing or failing in a way that leaves the answer unknown: refuse.

Loom's remote-job snapshot lists files with `git ls-files --others --exclude-standard`, so an ignored `.env` does not keep a build job off a remote worker.

**Quoting a value**, fixed here so every parser reads the same thing (values hold no newline):

1. Only `[A-Za-z0-9_./:@%+,=-]`, or empty: written bare.
2. Otherwise, no single quote in it: wrapped in single quotes, unchanged.
3. Otherwise: wrapped in double quotes, with `\`, `"`, `$` and `` ` `` each preceded by a backslash.

**A refusal or failure** (the route's 404 or 500, an unreachable API, a refused path) leaves the file as it was and is reported in the tool's result, or on stderr at startup, in words that name the reason and no value. There is no fallback path: in a repository that tracks `.env`, the agent gets no variables, `write_env_file` says why, and the agent reports that to the person. Untracking the file is the fix, and it is the person's to make.

### Web

A new tab, **Agent environment**, in `NamespaceSettingsPage` and `ProjectSettingsPage`, shown to those who may manage (the same condition as the Labels tab) and only when the instance has the loom integration, by the signal the dock already uses. Both render one shared manager component given a scope, as `LabelManager` and `AssistantSkillsManager` are.

```
Agent environment
Every agent started in this namespace gets these in its .env file.
A project's variable of the same name wins.

                                                    [ Add variable ]
NAME                VALUE                         UPDATED
ANTHROPIC_API_KEY   ••••••••  Secret              2 days ago   Edit  Delete
FRED_BASE_URL       https://api.stlouisfed.org    5 Dec        Edit  Delete
```

The project tab adds a read-only list under its own:

```
From the namespace "personal"
ANTHROPIC_API_KEY   Secret
BINANCE_API_KEY     Secret     Overridden by this project
```

- **Add and Edit** open a Modal: Name, Value, a Secret switch (on by default). While Secret is on the value field is masked, with a show toggle for what is being typed now. Editing a secret shows an empty value field that says leaving it empty keeps the current value. Turning Secret off on an existing secret requires a new value, and the form says so before the save.
- **Delete** confirms in a Modal. Saves show the inline check, not a toast; unsaved edits use `useDirtyGuard`.
- A note on the tab says what the feature cannot promise: anyone who can talk to an agent in scope can have it read the file.

### Rollout

- No new server configuration and no Compose change.
- The API and `weaver-mcp` ship together, as the MCP rules already require. An old binary ignores `WEAVER_ENV_FILE`: no file, and the agent's call to `write_env_file` fails, which it reports. A new binary against an old API gets 404 from the route and carries on.
- `RELEASE_NOTES.md` says to redeploy `weaver-mcp` on the loom host. `docs/ARCHITECTURE.md` gains the feature under Loom agent sessions, and `mcp/CLAUDE.md` a rule for the startup write if the work teaches one.

### Tests

- **API, at the handler:** each management route for both scopes with each role; a secret's value absent from every response; the PATCH rules (keep, replace, reveal needs a value, rename clash); the limits; the agent bot refused on every management route, as an owner too; the session route with a live session's key, an ended session's key, a JWT, another bot key, a project without a namespace, the override order, and an undecryptable value.
- **Database:** the table's constraints and the lookup by `api_key_id`, as `TestDB_*`.
- **Start:** `WEAVER_ENV_FILE` in the MCP env; the prompt section present with variables and absent without, and its cap.
- **MCP:** the writer against the fake API in temporary directories: each file case, each git case in a real temporary repository and worktree, each quoting rule, a failure leaving the file untouched, no value in any tool result; startup with and without `WEAVER_ENV_FILE`.
- **E2E:** on both settings pages: add a secret and a plain variable, reload, see the secret masked and its value in no response; edit; the inherited list and its Overridden mark; delete.

## Decided by the owner

- Secrets and plain variables both, delivered as a `.env` file.
- Ownership: namespace or project.
- Delivery: `weaver-mcp` writes the file.

## My calls (for the owner to check)

1. Every session in scope gets the variables; there is no picker at start.
2. Only owners and admins (of the namespace or the project) can list or change variables; other members see nothing in Weaver, though an agent they drive can read the file.
3. A project's variable overrides the namespace's of the same exact name; names are case-sensitive.
4. Every value is encrypted at rest; `secret` decides only whether Weaver shows it again.
5. A secret can be made plain only by entering a new value.
6. Values are single-line, at most 8 KiB; at most 100 variables per namespace or project.
7. The writer owns one marked block in `.env` and leaves the rest of the file alone; it refuses a tracked `.env`, and adds an unignored one to the repository's shared exclude file.
8. A `write_env_file` tool lets the agent rewrite the file; it returns names only.
9. The prompt lists the variables' names and tells the agent not to print or commit the values.
10. A project's tab shows the namespace's variable names, without values.
11. No `.env` paste import, description field or value history in this version.
12. The agent bot can never list or change variables through the management routes, whatever its role; a person's own API key can.
13. A repository that tracks `.env` gets no variables, and the agent is told why; there is no fallback file.
14. An unignored `.env` is hidden by one `/.env` line in the repository's shared exclude file, which stays after the session.

## Left to the builder

File, type and component names; the SQL; the error keys' exact names; where the prompt section sits in the template; how the startup fetch is bounded so long as the invariant holds; the layout details of the tab within the existing settings pages' conventions.
