# api/internal/workers

The worker side of the event flow: the NATS JetStream `Dispatcher` (`api/internal/workers/dispatcher.go`), the `Scheduler` for `PeriodicTask`s, the `Task` handlers `api/cmd/worker` registers, and `NoopPublisher`, the server's fallback when `NATS_URL` is unset.

## Rules when modifying this package

- **Name a `Task` exactly as the service publishes it, and register it.** `Name()` returns the `<name>` of the service's `Publish("<name>", evt)`, and `dispatcher.Register(...)` in `api/cmd/worker/main.go` subscribes it to `weaver.<name>`. Nothing at compile time links the two strings, so a typo or a missing registration drops every such event with no error on either side. **Convention** — guide: [`docs/claude/adding-an-event.md`](../../../docs/claude/adding-an-event.md).
- **Make every `Task.Execute` safe to run again, and fail before its side effects, not after.** The dispatcher acks manually with a 30 s ack wait and up to 3 deliveries, and naks a task that returns an error, so a task that errors after sending an email, or runs past 30 s, runs again. **Convention** — duplicate emails and notifications.
- **When an event "doesn't fire" in dev, check NATS and the worker before the code.** With `NATS_URL` unset or unreachable the server publishes to `workers.NoopPublisher` (`api/cmd/server/main.go`), and every API call still succeeds. **Convention** — hours spent debugging a handler that never received anything.
