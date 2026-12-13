# api/internal/serenaclient

The client the API reads code symbols from Serena through (`/repos/<id>/mcp` on the `serena` service, MCP over HTTP), and the parser that turns Serena's text answers into `model.CodeSymbol*` types. `parse.go` reads the text; `errors.go` holds the errors a query ends in; `testdata/serena-<version>/` holds Serena's recorded answers, the three repositories they came from and the configuration they ran with.

## Rules when modifying this package

- **Parse Serena's text only in `parse.go`, against the fixtures in `testdata/serena-<version>/`, and re-record them (`TestRecordFixtures`) with every Serena pin in `docker/Dockerfile.serena`.** Serena's answers are text written for a model, and they change between releases. **Enforced** for 2.1.0's format by `TestParseSymbols_GoOverview` and its neighbours. **Convention** for a bump, whose silent failure is wrong lines or names served as data.
