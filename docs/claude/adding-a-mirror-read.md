# Adding a git read to the mirror's reader

**Symptom:** a refused option still reaches git (for example, `git diff --end-of-options --no-index a b` compares two files outside the mirror), or a read of a large repository uses hundreds of MiB while its answer keeps one.

**Cause:** `--end-of-options` ends option parsing only for git's option parser. `git diff` scans its arguments for `--no-index` before it parses any, and stops only at `--` or its first non-dash argument. And a parser that reads every line of git's output before applying its limits holds all of it: each line of a split costs a 16-byte string header however short it is, so 8 MiB of one-character lines costs over 100 MiB, at up to 8 reads at once (`readRunner`'s slots).

**Rule:** before adding a subcommand to `readAllowed` (`api/internal/vcs/gitmirror/reader.go`), probe each option that writes, fetches or reads a file against the pinned git (`git diff -O /nonexistent` fails reading the file; `git rev-list -O /nonexistent HEAD` succeeds, so rev-list never reads one). Put each option that does in `readRefusedOptions`, with a row in `TestReadRunner_RefusesOutputOption`. Parse output under the limits as you read it, keeping only what the answer returns: `splitPatch` (`api/internal/vcs/gitmirror/reader_diff.go`) counts each file first and keeps its lines only when the limits let it.

## Measuring what a parse allocates

`TestReader_Diff_ParseMemoryIsBounded` measures `runtime.MemStats.TotalAlloc` around one `splitPatch` call. Build the input before the first `ReadMemStats`. And expect the race detector, which `make test-api` runs with, to change the answer: it makes `sync.Pool` drop some of what is put back, so anything pooled allocates again (a `regexp` match allocates its backtracker state on most calls under `-race`). `hunkCounts` reads hunk headers by hand for that reason. To see who allocates, profile the test itself, for example with `-memprofilerate=1 -memprofile /tmp/<dir>/mem.out -o /tmp/<dir>/pkg.test`, then `go tool pprof -sample_index=alloc_space -top` on the two files.

## What the gates won't tell you

`TestReader_RejectsUnlistedSubcommands` only checks that a subcommand is listed. Nothing checks that an option you didn't refuse is safe, or that a refused option is matched where git looks for it; only probing git shows that. Parse memory shows in no test that doesn't measure it, and only at sizes the fixtures never reach.
