# Adding an event: API → NATS JetStream → worker

**Symptom:** a notification, email or search-index update never happens, with no error in the API's log or the worker's.

**Cause:** an event is three edits in three places, joined only by a string. A service calls `Publish("<name>", evt)`; the worker's `Dispatcher` (`api/internal/workers/dispatcher.go`) subscribes each registered `Task` to `weaver.<Task.Name()>`. Nothing at compile time links the publisher's string to `Name()`, so a typo or a forgotten registration drops every such event silently.

**Rule:** add all three edits in one commit, with a test that the task's `Name()` is the string the service publishes.

## Procedure

1. **Publish from the service.** The service holds a `service.EventPublisher`, set through `SetPublisher` (wired in `api/cmd/server/main.go`). Call `Publish("<name>", evt)` where the existing calls do (`api/internal/service/workitem.go` is a model), and log a publish error rather than failing the request, as they do.
2. **Write the task** in `api/internal/workers/`: a type whose `Name()` returns the same `<name>` and whose `Execute(ctx, data)` decodes the payload. Model: `api/internal/workers/notification_new_item.go`.
3. **Make `Execute` safe to repeat.** The dispatcher acks manually, with a 30 s ack wait and at most 3 deliveries, and naks a task that returns an error. Do the checks that can fail before any side effect (an email sent, a row written), and make the side effect idempotent where it can't be ordered first.
4. **Register it** with `dispatcher.Register(...)` in `api/cmd/worker/main.go`.
5. **Test the task** in `api/internal/workers/` with in-package mocks, as `api/internal/workers/dispatcher_test.go` does, and assert its `Name()` equals the service's string, both written as one shared constant where you can.
6. **Run it end to end in dev:** `make dev` starts NATS and the worker; trigger the action and check its effect (Mailpit at `:8025` for email). The worker logs `task execution failed` on an error; a successful run logs only at debug level.

## Periodic tasks

A job on a timer is a `PeriodicTask`, run by the `Scheduler` rather than subscribed by the dispatcher; the existing ones are `stats.summarize`, `sla.monitor`, `oncall.rotation`, `token.cleanup` and `repository.refresh`. Add it with `scheduler.Add(workers.PeriodicTask{...})` beside them in `api/cmd/worker/main.go`.

## Traps

- **No NATS, no events, no errors.** With `NATS_URL` unset or unreachable the server falls back to `workers.NoopPublisher`, and every API call still succeeds. When events "don't fire" in dev, check NATS (`:4222`, monitor `:8222`) and that the worker is running before reading code.
- **Semantic-search indexing is gated.** The `embed.index` / `embed.delete` events (`api/internal/service/embed_publish.go`) are published only while the semantic-search system setting is on, read through `FeatureFlagCache` with a 60 s TTL: a toggled setting takes up to a minute to bite.

## What the gates won't tell you

`make test-api` passes with a misspelt event name or a missing `Register` call: only the end-to-end run in step 6, or a test that pins the shared name, catches it.
