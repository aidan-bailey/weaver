# mcp

The separate Go module `github.com/aidan-bailey/weaver/mcp`: a stdio MCP server whose tools (`mcp/tools.go`) call a running Weaver instance over its HTTP API, configured by `WEAVER_URL` and `WEAVER_API_KEY` or by the `login` tool's saved credentials (`mcp/auth.go`). `mcpb/` packages it for Claude Desktop (`make build-mcpb`).

## Rules when modifying this package

- **Resolve a work item's client with `getClientForDisplayID`, and when it returns a non-empty `prompt`, return that prompt as the tool's result before doing anything else.** The same display ID can exist in several namespaces; the prompt asks the user to pick one with `set_namespace`. **Convention** — a tool that reads or edits the item in the wrong namespace.
- **Test a tool handler at its own entry point: an `httptest` server standing in for the API, `WEAVER_URL` and `WEAVER_API_KEY` set with `t.Setenv`, and `activeNamespace` pinned so `getClientForDisplayID` resolves without a search round trip.** `useServer` in `mcp/tools_test.go` does all three; a test of the client alone skips the tool's argument parsing and result shaping. **Convention** — a tool test that passes while the tool fails against a real server.
- **Never run a test that touches `activeNamespace` in parallel.** It is package state for the whole MCP session, so a parallel test sees another's namespace. **Enforced** by `t.Setenv`, which panics in a test that called `t.Parallel`, for every test that uses `useServer`.
- **Change a tool only alongside the API it calls: build against the endpoint as the API serves it, and run `make test-mcp` with `make test-api`.** The server is a client of the API and breaks at runtime, not compile time, when a field or route moves. **Convention** — a tool that fails for every user after a release.
