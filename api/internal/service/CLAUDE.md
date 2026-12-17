# api/internal/service

The business rules and RBAC between `handler` and `repository`: each service declares the repository interfaces it consumes, and a service that performs an automated action records it to the server activity log through `recordActivity` (`api/internal/service/server_log_recorder.go`).

## Rules when modifying this package

- **Record a new automated action (a transition action, a session step, an assistant run, a retry) through `recordActivity` in the service that performs it, once per outcome, with identifiers, names from fixed sets and error keys and no text, and let `serverlog.Resolver` find the namespace.** An action that does not call it leaves no entry and nothing fails; one that records twice reads as two events, and one that sets its own namespace can show another namespace's admins an entry, and one that carries a message or prompt stores text the log must not hold. **Convention** — an action missing from the Logs page, doubled, or leaking text; guide: [`docs/claude/adding-a-server-log-capture-point.md`](../../../docs/claude/adding-a-server-log-capture-point.md).
