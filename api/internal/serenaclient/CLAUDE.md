# api/internal/serenaclient

The client the API reads code symbols from Serena through (`/repos/<id>/mcp` on the `serena` service, MCP over HTTP), and the parser that turns Serena's text answers into `model.CodeSymbol*` types. `parse.go` reads the text; `client.go` opens one MCP session per call and applies the caps, `recorder.go` records what the supervisor answered; `slot.go` allows one call in flight per repository; `errors.go` holds the errors a query ends in; `testdata/serena-<version>/` holds Serena's recorded answers, the three repositories they came from and the configuration they ran with.

## Rules when modifying this package

- **Parse Serena's text only in `parse.go`, against the fixtures in `testdata/serena-<version>/`, and re-record them (`TestRecordFixtures`) with every Serena pin in `docker/Dockerfile.serena`.** Serena's answers are text written for a model, and they change between releases. **Enforced** for 2.1.0's format by `TestParseSymbols_GoOverview` and its neighbours. **Convention** for a bump, whose silent failure is wrong lines or names served as data.

- **Send each tool exactly the arguments a fixture records, `max_answer_chars` included, and keep the overview's `name_path_pattern: "/"` with `substring_matching: true`.** The `/` match-all is undocumented Serena behaviour, and an argument the fixtures do not record is one whose answer the parser was never tested on. **Enforced** by `TestClient_SendsFixtureArguments`.

- **Keep a call's tool call on its own context (`context.Background()` bounded by `HoldBound`), holding the repository's slot until Serena answers; close the session only after that.** Serena runs a repository's tool calls on one thread and a client that gives up does not stop its call, so freeing the slot at the deadline queues the next call behind work nobody waits for, and closing the session early cuts a call still running. **Enforced** by `TestClient_HoldGivesWarming` and `TestClient_HoldBound`.

- **Give the `http.Client` under the MCP client `CheckRedirect` returning `http.ErrUseLastResponse`.** The recorder sets the bearer token on every request, so a followed redirect would send `SERENA_TOKEN` to another host. **Enforced** by `TestClient_RedirectKeepsTheToken`.

- **Reach the Serena supervisor from API code only through `service.RepoCodeSymbols`, satisfied by `serenaclient.Client`.** That interface sits behind the service's visibility rule, the code-intelligence switch and the mirror checks, so no route can answer for a repository the caller cannot read. **Convention** — a route that calls the client directly answers for a repository the caller cannot read, and nothing fails.
