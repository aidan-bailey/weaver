# api/internal/workers

The worker side of the event flow: the NATS JetStream `Dispatcher` (`api/internal/workers/dispatcher.go`), the `Scheduler` for `PeriodicTask`s, the `Task` handlers `api/cmd/worker` registers, and `NoopPublisher`, the server's fallback when `NATS_URL` is unset.

## Rules when modifying this package

- **Name a `Task` exactly as the service publishes it, and register it.** `Name()` returns the `<name>` of the service's `Publish("<name>", evt)`, and `dispatcher.Register(...)` in `api/cmd/worker/main.go` subscribes it to `weaver.<name>`. Nothing at compile time links the two strings, so a typo or a missing registration drops every such event with no error on either side. **Convention** — guide: [`docs/claude/adding-an-event.md`](../../../docs/claude/adding-an-event.md).
- **Make every `Task.Execute` safe to run again, and fail before its side effects, not after.** The dispatcher acks manually with a 30 s ack wait and up to 3 deliveries, and naks a task that returns an error, so a task that errors after sending an email, or runs past 30 s, runs again. **Convention** — duplicate emails and notifications.
- **Run `git` only through `api/internal/vcs/gitmirror`, and keep its runner's subcommand allow-list (`allowedSubcommands`) free of anything that writes to a remote.** Weaver promises never to write to an upstream, and a mirror that can push breaks that silently. **Enforced** by `TestRunner_RejectsUnlistedSubcommands` (`api/internal/vcs/gitmirror/runner_test.go`).
- **Never block a `PeriodicTask`'s `Fn` on slow work: start it in the background and return.** `Scheduler.execute` runs `Fn` synchronously and drops ticks while it runs, so a slow `Fn` delays its own task's next run. **Convention**: `workers.MirrorTask.Run` hands fetches to a pool for this reason.
- **When an event "doesn't fire" in dev, check NATS and the worker before the code.** With `NATS_URL` unset or unreachable the server publishes to `workers.NoopPublisher` (`api/cmd/server/main.go`), and every API call still succeeds. **Convention** — hours spent debugging a handler that never received anything.
