# Agent environment variables

Work item: ADEVT-562 (Secret store for agents). Status: approved 2026-12-10; amended while planning (the default namespace's admin page, and E2E coverage of the Start dialog). Plan: `docs/superpowers/plans/2026-12-10-agent-env-variables.md`.

## Intent

Agents started from a work item mostly need API keys to do real work: Anthropic, Binance, FRED and the like. Today a key reaches a session only if it is already on the loom host or someone pastes it into the chat, where it lands in the transcript Weaver archives.

Weaver will hold named variables, some secret and some plain, and write the ones chosen for a session to a `.env` file in the agent's worktree when the session starts. The code the agent runs and tests then finds its keys the way it does on a developer's machine.

## Goals

- A namespace, a project and a repository each own a list of `NAME=value` variables. Each variable is marked secret or plain.
- The variables that reach a session are its project's namespace's, its project's and its repository's. On a name clash the repository's value wins, then the project's, then the namespace's.
- A session gets only the variables picked for it. The Start dialog shows every variable in reach with the repository's defaults ticked, and the person starting adjusts the picks for that one session.
- Defaults are opt-in: a repository's own variables are ticked by default, and a namespace's or project's variable only on repositories whose settings tick its name. A new shared key reaches no session until a repository opts in.
- A session started without a dialog (a workflow's start) gets the repository's defaults.
- A secret's value is encrypted at rest and is never returned to a person after it is saved; it can only be replaced.
- Values reach the worktree as a file, not through the conversation, so they enter the archived transcript only if the agent prints them.
- The file is never committed by loom's push (`git add .`).

## Non-goals

- Variables owned by a user.
- Real process environment variables for Claude. That needs a loom change; the file is the delivery.
- A file name other than `.env`, or more than one file.
- Multi-line values.
- Changing a running session's picks. A new session picks again.
- Importing a pasted `.env`, a description field, a change history of values, or an audit log of reads beyond one server log line.
- Redacting values from transcripts or archives.
- Showing or managing the variables in the MCP tool sets of the assistant or of people.

## Anti-goals

- A secret value in a log line, an error text, an event, a tool result or a prompt.
- A route through which a signed-in person, or any key other than a live session's own, reads a secret's value.
- A variable in a session that nobody picked and no repository default named.
- A `.env` that a push commits.
- A write that destroys what the agent or the repository put in `.env`.

## Constraints

- Loom's create call takes no session environment and no files, only `mcp_servers` (`api/internal/loom/client.go`). No loom change is part of this work.
- `weaver-mcp` runs inside every agent session as a child of Claude, with the session worktree as its working directory (checked on the loom host: `/proc/<pid>/cwd` of each running `weaver-mcp` is its session's worktree). It is a binary on the loom host's `PATH` that no image build replaces, so it ships separately from the API.
- A session's API key is an ordinary key of the bot user (`LOOM_AGENT_USER`). The only link from key to session is `loom_sessions.api_key_id`, which is set at start and set to NULL when the session ends, when the key is also revoked.
- `model.AuthInfo.KeyID` holds the calling key's id for `wvk_` keys and the zero UUID for a JWT.
- A session works in exactly one repository, recorded in `loom_sessions.source_repository_id`. Repositories belong to a namespace and are assigned to projects. `projects.namespace_id` is nullable.
- The Start dialog already reads its options per repository (`GET …/agent-session/launch-options?source_repository_id=`).
- The API is additive only: no existing route, parameter or response changes its meaning. A start request without the new field behaves as a workflow's start does.
- The repo's rules apply as written in the `CLAUDE.md` files: migrations through `make migrate-new`, RBAC in the service, keyed errors, every UI string in all nine locale files, tests at the entry point the client hits.

## Approaches

### Where a variable lives

1. **Namespace, project or repository (picked by the owner).** A shared key such as `ANTHROPIC_API_KEY` is defined once on the namespace, a project's on the project, and one that only a single codebase uses on its repository. It mirrors the scopes labels have.
2. **Namespace or project only.** The first design; the owner added repositories.
3. **Per user.** Worth its cost only when several people use different keys on the same repositories.

### Which variables a session gets

1. **A picker at launch with opt-in repository defaults (picked by the owner).** Only what is picked is written. A shared key is ticked by default only where a repository opted in, so `BINANCE_API_KEY` never lands in an unrelated worktree by accident. Adding a shared key costs one click per repository that needs it.
2. **A picker with opt-out defaults.** Everything in reach is ticked unless a repository unticks it. A new key works everywhere at once and lands in every worktree until someone unticks it.
3. **No picker: every session gets everything in reach.** The first design's call; the owner replaced it.

### How the file reaches the worktree

1. **`weaver-mcp` writes it (picked by the owner).** The session's MCP process asks the API for its session's variables with the session key and writes `.env` before it serves its first tool call. No loom change; the `weaver-mcp` binary on the loom host must be redeployed. The file appears a moment after Claude starts.
2. **Loom writes it.** Loom's create gains a `files` or `env` field. The file exists before Claude starts, but two repositories change and must ship together, and the values pass through loom's daemon.
3. **A tool hands values to the agent.** Dropped: the values would be in the transcript, which the close copies to object storage.

## Design

### Terms

- **In reach** of a session, or of an item with a repository: the variables of the project's namespace (when it has one), of the project, and of the repository.
- **Effective list:** one entry per name in reach. Where several owners define the same exact name, the entry is the repository's, else the project's, else the namespace's. Everything a person or an agent is shown, and everything written, comes from the effective list.
- **Default names** of a repository: a stored set of names its settings ticked.
- **Ticked by default** for an item and a repository: an effective entry that the repository owns, or whose name is among the repository's default names.

Defaults and picks are by name, not by variable: a repository says "my agents need `ANTHROPIC_API_KEY`", and whichever owner supplies that name in a given session supplies the value.

### Storage

A new table, `agent_env_vars` (my call for the name), shaped like `labels`' owner columns:

- `scope` is `namespace`, `project` or `repository`; `namespace_id`, `project_id` and `repository_id` are nullable owners with `ON DELETE CASCADE`, and CHECKs tie each to its scope.
- `name` matches `^[A-Za-z_][A-Za-z0-9_]*$`, at most 128 bytes. Names are case-sensitive, as environment names are, and unique per owner by exact name.
- `secret` is a boolean.
- `value_enc` holds every value, secret or plain, encrypted with the existing `crypto.Encryptor` (my call: one code path, and `secret` then decides only whether the API shows the value).
- `created_by`, `updated_by`, `created_at`, `updated_at`. Rows are hard-deleted: a deleted secret is gone.

A second table holds each repository's default names: the repository's id and a name, one row per name, deleted with the repository.

`loom_sessions` gains `env_names`, the names picked for the session (an array, empty by default), and an index on `api_key_id` for the session route's lookup.

Projects and repositories are soft-deleted. Deleting one deletes its variables for good in the same transaction, and a repository's default names with it, as a repository's labels are deleted today (my call). Every read joins live owners only.

Limits, each a keyed 400: at most 100 variables per owner; a value is at most 8,192 bytes and holds no newline, NUL or other control character (an empty value is allowed); at most 300 default names per repository and 300 picked names per start.

### Managing variables (people)

Routes, mounted beside the label scope routes of each owner:

| Route | Does |
|---|---|
| `GET …/agent-env` | lists the owner's variables |
| `POST …/agent-env` | creates one: `{name, value, secret}` |
| `PATCH …/agent-env/{name}` | changes one: any of `name`, `value`, `secret` |
| `DELETE …/agent-env/{name}` | deletes one |

under each of `/api/v1/namespaces/{slug}`, `/api/v1/{namespace}/projects/{projectKey}` and `/api/v1/namespaces/{slug}/repositories/{repoId}`. A variable is addressed by its name within its owner, so no new top-level path segment is needed.

- **Who.** Listing and writing both need the manager role: namespace owner or admin for a namespace's variables and for a repository's (the roles that manage a repository's labels), project owner or admin for a project's; a global admin passes. Another member gets 403 and a non-member 404, as for labels. As for labels too, the project's role alone decides for a project's variables: a namespace owner or admin who is not a member of the project gets 404.
- **Never the agent.** Every route in this section and the next refuses the agent bot user (`LOOM_AGENT_USER`, matched by email as the transition engine does) with 403 and a keyed error, whatever role the bot holds and whichever of its keys calls. An agent must not change what the next session receives. A person's own API key works as their sign-in does.
- **The response** is a named struct, never the model: `name`, `secret`, `value` (present only when `secret` is false), `created_at`, `updated_at`. A secret's value is in no response of these routes, including the reply to the write that set it.
- **PATCH.** An absent `value` keeps the stored one; a present one, the empty string included, replaces it. Changing `secret` from false to true is always allowed and keeps the value, which no response shows from then on. Changing it from true to false needs a `value` in the same request, since it would otherwise reveal a hidden value (400, keyed). A `name` renames and keeps the value; a taken name is 409, keyed, as on create. Default names and sessions' picks are names, so they do not follow a rename.

### A repository's defaults (people)

Under `/api/v1/namespaces/{slug}/repositories/{repoId}`, for the same roles as the repository's variables:

- `GET …/agent-env-defaults` answers `names` (the stored default names) and `candidates`: every name defined by the namespace or by a project the repository is assigned to, each with `secret`, its owner's kind and, for a project's, the project's key. No values. A candidate the repository itself also defines is marked as overridden by it. A stored name nothing defines is still in `names`, so the screen can show it and let it be removed.
- `PUT …/agent-env-defaults` replaces the set: `{names: [...]}`. Each name must match the name pattern; it need not be defined anywhere yet.

The repository's own variables are always ticked by default and are not stored in the set.

### Launch

**The options.** `GET …/agent-session/launch-options` gains a field, `env`: the effective list for the item and the repository the request names, each entry with `name`, `secret`, the owner's kind and `default` (ticked by default). No values. It is read with the roles that may start the session, not the manager roles: a member who may start an agent sees the names. It is computed from Weaver's own tables, and the builder keeps it from depending on loom answering beyond what the route already does.

**The start.** The start request gains an optional `env`: an array of names.

- Absent: the session gets the names ticked by default. This is what a workflow's start, an older web client and any script get.
- Present, the empty array included: the session gets exactly those names. Each must be in the effective list for the item and repository, else the start is refused with a keyed 400 naming the name; duplicates are dropped.
- Whoever may start the session may pick any name in reach, default or not (my call).
- The agent bot may not pick: its start with `env` is refused with the keyed 403 `agent_env_agent_refused`, before anything is created, and without `env` it gets the defaults. Otherwise a prompt-injected session that assigned itself an item could hand a sibling session a variable nobody picked.

`AgentSessionService.Start` stores the resolved names in `loom_sessions.env_names` when it inserts the row, and changes in two more ways:

- The `weaver` MCP server's `env` gains `WEAVER_ENV_FILE=.env`, on every start, whether or not the session has variables. It is the switch that tells `weaver-mcp` it is in an agent session: without it `weaver-mcp` never asks for variables and never writes a file, so a person's own Claude Desktop or CLI is untouched.
- When the session has at least one name, the prompt (`agent_prompt.tmpl`) gains a short section naming them, names only, capped at 50 with "and N more". It says: Weaver's MCP server writes them to `.env` at the root of the worktree when it starts; never print their values, paste them into a comment or commit the file; if `.env` is missing or lacks them, call the weaver MCP tool `write_env_file` and report what it says. Names need no neutralizing: their pattern admits only letters, digits and `_`.

Reading the effective list inside the start has no manager-role check. A failure of that read (a database error) fails the start before anything is created, like the start's other early checks.

### What a session gets (the session route)

`GET /api/v1/user/agent-env`, callable only by a live session's own key:

- The caller must be a `wvk_` user key whose id is the `api_key_id` of a `loom_sessions` row with `ended_at IS NULL`. Anyone else (a JWT, a system key, the bot's `loom memory sync` key, an assistant key, an ended session's key) gets 404 with a keyed error. This is the one route here the bot's key may call.
- It takes the row's `env_names` and resolves each against the effective list as it is now, for the row's work item and repository. It answers `{"variables": [{"name", "value"}], "missing": [names]}`: the resolved names sorted, values decrypted, and the picked names nothing defines any more. The reply carries `Cache-Control: no-store`.
- Resolving at read time means a replaced value, or a narrower owner's new variable of the same name, reaches the session at its next write of the file. A name not in `env_names` never does.
- A session whose repository is gone (`source_repository_id` NULL) resolves against the namespace and project alone.
- The session's key never names a project, item or variable in the request, so it can read no other session's variables and none it was not given.
- A value that fails to decrypt (the encryption key changed) fails the whole request with 500 and a keyed error; the server logs the variable's name and owner, never a value. A partial file that silently lacks one key is worse than no file and a clear message.
- Each read logs one line: the session row's id and the count of variables.
- The route must be mounted where the bot's read+write key passes the middleware (the `/user` group does today).

### `weaver-mcp`: writing the file

One function does the write. It runs in two places: once at startup when `WEAVER_ENV_FILE` is set, and in a new tool.

**At startup.** Before serving stdio, `weaver-mcp` fetches the session route and writes the file, bounded at 10 seconds in total. Whatever happens, it then serves: a failure is printed to stderr and never stops the server. The invariant is that the file is written, or the attempt is over, before the first tool result. A resume relaunches Claude and so `weaver-mcp`, which refreshes the file: a rotated key reaches a paused session on resume.

**The tool `write_env_file`** (kind `local`, in the `agent` set only, no arguments): fetches and writes again and answers with the outcome, the written variables' names and the missing ones, never a value. It is how an agent recovers a `.env` it overwrote (copying `.env.template` over it, say) and how a key rotated mid-session is picked up. Without `WEAVER_ENV_FILE` it refuses.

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

- Not inside a git work tree: write, with no git step. A directory git reports as not a work tree but inside a repository (inside `.git`, a bare repository) is refused, the safer reading.
- The path is tracked (`git ls-files --error-unmatch`): refuse. A tracked `.env` would carry the values into the next commit.
- Ignored (`git check-ignore -q`): write.
- Neither: add the path to the repository's exclude file (the one `git rev-parse --git-path info/exclude` names, which every worktree of the repository shares), then write. The line is the path anchored at the work tree's root (`/.env`, or `/sub/.env` when the working directory is `sub/`, from `git rev-parse --show-prefix`), so no nested `.env` is affected; it is added only when absent and is never removed. That it outlives the session and reaches the main checkout is intended: the file it hides is one Weaver would write there again.
- The temporary file the write renames over the target is named `.env.weaver-*.tmp` and holds every value until the rename, so a write killed in between leaves it behind. It gets the same check: unless git ignores the name, the anchored line `/.env.weaver-*.tmp` goes into the exclude file too, whether or not `.env` itself was already ignored.
- After adding a line, ask `git check-ignore` again, and refuse, file untouched, unless git now ignores each path (a `.gitignore` negation outranks the exclude file).
- `git` missing or failing in a way that leaves the answer unknown: refuse.

Loom's remote-job snapshot lists files with `git ls-files --others --exclude-standard`, so an ignored `.env` does not keep a build job off a remote worker.

**Quoting a value**, fixed here so every parser reads the same thing (values hold no newline):

1. Only `[A-Za-z0-9_./:@%+,=-]`, or empty: written bare.
2. Otherwise, no single quote in it: wrapped in single quotes, unchanged.
3. Otherwise: wrapped in double quotes, with `\`, `"`, `$` and `` ` `` each preceded by a backslash.

These are POSIX shell quotes (bash's `source`, Docker Compose), and not every parser reads them so. Node's dotenv unescapes only `\n` and `\r` in double quotes, so a rule-3 value keeps every added backslash; python-dotenv keeps the backslash before `$` and `` ` `` in double quotes, and in single quotes turns `\\` into `\` and `\'` into `'`, so a rule-2 value holding `\\` loses a backslash. A value of rule 1, or one without a backslash, `"`, `$` or `` ` ``, reads the same in all of them.

**A refusal or failure** (the route's 404 or 500, an unreachable API, a refused path) leaves the file as it was and is reported in the tool's result, or on stderr at startup, in words that name the reason and no value. There is no fallback path: in a repository that tracks `.env`, the agent gets no variables, `write_env_file` says why, and the agent reports that to the person. Untracking the file is the fix, and it is the person's to make.

### Web

Everything here is shown only when the instance has the loom integration, by the signal the dock already uses.

**Settings.** A new tab, **Agent environment**, in `NamespaceSettingsPage` and `ProjectSettingsPage`, shown to those who may manage (the same condition as the Labels tab). Both render one shared manager component given a scope, as `LabelManager` is. The namespace's tab has the switch its Labels tab has (`LabelManagerSwitch`): the namespace itself, or one of its repositories.

```
Agent environment                      [ Namespace ▾ ]   (or a repository)
Variables an agent can be given in its .env file. A session gets the ones
picked when it starts; a repository's settings choose the defaults.

                                                    [ Add variable ]
NAME                VALUE                         UPDATED
ANTHROPIC_API_KEY   ••••••••  Secret              2 days ago   Edit  Delete
FRED_BASE_URL       https://api.stlouisfed.org    5 Dec        Edit  Delete
```

With a repository chosen, the same list shows the repository's own variables (always given by default), and a second section sets its default names:

```
Also given by default to agents on aidan-bailey/finab
[x] ANTHROPIC_API_KEY   Secret   Namespace
[ ] BINANCE_API_KEY     Secret   Namespace
[x] FRED_API_KEY        Secret   Project FIN
[x] OLD_TOKEN                    Not defined anywhere        Remove
                                                    [ Save ]
```

- **Add and Edit** open a Modal: Name, Value, a Secret switch (on by default). While Secret is on the value field is masked, with a show toggle for what is being typed now. Editing a secret shows an empty value field that says leaving it empty keeps the current value. Turning Secret off on an existing secret requires a new value, and the form says so before the save.
- **Delete** confirms in a Modal. Saves show the inline check, not a toast; unsaved edits, the defaults checklist included, use `useDirtyGuard`.
- A note on the tab says what the feature cannot promise: anyone who can talk to an agent that was given a variable can have it read the file.
- The default namespace has no settings page (its labels live on System Settings → Labels), so a System Settings page, **Agent environment**, manages the default namespace's variables and its repositories' with the same switch, for system admins, listed in the admin sidebar and the command palette only while loom is on (amended while planning).

**The Start dialog** gains an Environment section, built from the launch options' `env` and hidden when it is empty:

```
Environment
[x] ANTHROPIC_API_KEY   Secret   Namespace
[ ] BINANCE_API_KEY     Secret   Namespace
[x] DATABASE_URL                 Repository
```

The ticks start at the defaults, follow the repository when the dialog's repository changes, and are sent as the start's `env`. The dialog always sends the field, so what was shown is what the session gets.

### Rollout

- No new server configuration and no Compose change.
- Sessions running when this ships have no picked names and get no file.
- The API and `weaver-mcp` ship together, as the MCP rules already require. An old binary ignores `WEAVER_ENV_FILE`: no file, and the agent's call to `write_env_file` fails, which it reports. A new binary against an old API gets 404 from the route and carries on.
- `RELEASE_NOTES.md` says to redeploy `weaver-mcp` on the loom host. `docs/ARCHITECTURE.md` gains the feature under Loom agent sessions, and `mcp/CLAUDE.md` a rule for the startup write if the work teaches one.

### Tests

- **API, at the handler:** each management route for the three owners with each role; a secret's value absent from every response; the PATCH rules (keep, replace, reveal needs a value, rename clash); the limits; the defaults routes (candidates, a name nothing defines, replace); the agent bot refused on every management and defaults route, as an owner too.
- **Launch:** the options' effective list and its `default` marks across the three owners and each clash order; a start with `env` absent, empty, a subset, a non-default name and a name out of reach; `env_names` on the row; `WEAVER_ENV_FILE` in the MCP env; the prompt section present with names and absent without, and its cap.
- **The session route:** a live session's key, an ended session's key, a JWT, another bot key; only picked names returned; a name defined at two owners; a picked name deleted since (`missing`); a project without a namespace; a session without a repository; an undecryptable value.
- **Database:** the tables' constraints, the delete of an owner's variables with its soft delete, and the lookup by `api_key_id`, as `TestDB_*`.
- **MCP:** the writer against the fake API in temporary directories: each file case, each git case in a real temporary repository and worktree, each quoting rule, a failure leaving the file untouched, no value in any tool result; startup with and without `WEAVER_ENV_FILE`.
- **E2E:** the settings tabs for a namespace, a project and a repository, and the admin page for the default namespace: add a secret and a plain variable, reload, see the secret masked and its value in no response, edit, delete; a repository's defaults ticked and saved. The E2E stack runs a loom stub (`loom-stub`), so the Start dialog's Environment section is tested end to end too: the defaults ticked, the picks sent, `WEAVER_ENV_FILE` in what loom received, and the minted key reading exactly the picked variables from the session route (amended while planning; the first version said the stack had no loom).

## Decided by the owner

- Secrets and plain variables both, delivered as a `.env` file.
- Ownership: namespace, project or repository.
- A picker at launch, with defaults set per repository, opt-in for variables the repository does not own.
- Delivery: `weaver-mcp` writes the file.

## My calls (for the owner to check)

1. On a name clash the repository's value wins, then the project's, then the namespace's; names are case-sensitive.
2. Defaults and picks are names: a repository opts into `ANTHROPIC_API_KEY`, and whichever owner in reach defines it supplies the value.
3. A start without picks (a workflow's, a script's) gets the repository's defaults.
4. Whoever may start an agent may pick any variable in reach, default or not, and sees the names, never the values.
5. A session's picks are fixed at start; values are read fresh each time the file is written, so a rotated key arrives on resume or through `write_env_file`.
6. Only namespace owners and admins manage a namespace's and a repository's variables and a repository's defaults; project owners and admins manage a project's.
7. Every value is encrypted at rest; `secret` decides only whether Weaver shows it again. A secret can be made plain only by entering a new value.
8. Values are single-line, at most 8 KiB; at most 100 variables per owner.
9. Deleting a project or repository deletes its variables for good.
10. The writer owns one marked block in `.env` and leaves the rest of the file alone.
11. A repository that tracks `.env` gets no variables, and the agent is told why; there is no fallback file.
12. An unignored `.env` is hidden by one `/.env` line in the repository's shared exclude file, which stays after the session.
13. A `write_env_file` tool lets the agent rewrite the file; it returns names only.
14. The prompt lists the session's variable names and tells the agent not to print or commit the values.
15. The agent bot can never list or change variables or defaults through the management routes, whatever its role; a person's own API key can.
16. No `.env` paste import, description field or value history in this version.

## Left to the builder

File, type and component names; the SQL; the error keys' exact names; where the prompt section sits in the template; how the startup fetch is bounded so long as the invariant holds; whether the effective list is computed in SQL or in Go; the layout details of the tab and the dialog section within the existing conventions.
