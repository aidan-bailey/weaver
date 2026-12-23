# api/cmd/server

The HTTP API's binary: `main.go` wires repositories, services and handlers, `router.go` (`newRouter`) registers every route and its middleware, and `agent_routes.go` lists which routes an agent user's API key reaches.

## Rules when modifying this package

- **Classify every route in `agentOpenRoutes` or `agentClosedRoutes` (`api/cmd/server/agent_routes.go`), and close it unless an agent needs it to work items.** An agent user's key reaches the open ones with a member's rights, and the route groups mix what an agent needs with what it must not reach. **Enforced** by `TestRouter_EveryRouteClassifiedForAgents` for being in one list and `TestAgentRoutes_OpenListIsTheDesigns` for the count of open ones; **Convention** for which list — an agent that reaches a route it shouldn't, with no error; guide: [`docs/claude/agent-users.md`](../../../docs/claude/agent-users.md).
- **Before opening a route to agents, read its service for what a member can do there: call `requirePerson` for an act a switch covers, refuse an agent as a user id it takes, and mark a user it names.** The gate asks only about the route. **Convention** — an agent does on this route what a wall refuses on another.
- **Give a route that authenticates a key outside `middleware.Auth` its own check of the caller's kind, as `GitService.Open` does.** The route list's gate runs inside `middleware.Auth` alone, and listing such a route as closed refuses nothing. **Enforced** for a git push by `TestGit_AgentKey_FetchesAndCannotPush`; **Convention** for a new route — an agent's key that works where the list says closed.
