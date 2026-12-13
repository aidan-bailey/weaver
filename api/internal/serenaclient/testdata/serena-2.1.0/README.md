# Serena 2.1.0 recordings

The `*.json` files here are Serena's real answers, recorded on 2026-12-13 from
`serena-agent==2.1.0` run natively over the three small repositories under `repos/`, one each in
Go (gopls), TypeScript (Serena's typescript-language-server 5.1.3 with TypeScript 5.9.3) and
Python (Pyright). Each file is `{"tool", "arguments", "isError", "text"}`: the tool called, the
arguments sent, whether the call ended in an error, and the text Serena answered with. The
parser's tests (`../../parse_test.go`) read them. Their names start with the language of the
repository they were recorded from (`go-`, `typescript-`, `python-`).

`go-find-too-long` and `go-references-too-long` were recorded with a small `max_answer_chars`
(300 and 200) to get Serena's "The answer is too long" text. They are parser fixtures only: the
client always sends `max_answer_chars: 1000000`.

`config/` holds the exact files Serena ran with: `serena_config.yml`, the context file
`weaver-context.yml`, and one `project-<language>.yml` per repository (the per-language Serena
`project.yml`).

`repos/go` is test data, never built: Go tooling skips every `testdata` directory.

## Re-recording

1. Put `config/serena_config.yml` in a scratch directory used as `SERENA_HOME`, and copy a
   scratch copy of the repository to record from (so Serena's `.serena` caches stay out of
   this tree) with the matching `config/project-X.yml` as its `.serena/project.yml`.
2. Start Serena on it:

   ```sh
   SERENA_HOME=<scratch home> serena start-mcp-server --transport streamable-http \
     --host 127.0.0.1 --port <p> --project <scratch copy of repos/X> \
     --context config/weaver-context.yml
   ```

3. Record, from `api/`, the fixtures of that language:

   ```sh
   SERENA_RECORD_URL=http://127.0.0.1:<p>/mcp SERENA_RECORD_PREFIX=<go-|typescript-|python-> \
     go test ./internal/serenaclient/ -run TestRecordFixtures
   ```

   It calls each matching fixture's tool with the fixture's own `arguments` and rewrites the file.
   The `*-outside-root` and `*-missing-path` fixtures hold the scratch project's path in their
   text: the parser strips none of it except the checkout's, so a re-recorded one differs there
   and that is expected.
4. `git diff` the fixtures, then run the parser's tests.
